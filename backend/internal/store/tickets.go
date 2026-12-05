package store

// tickets.go 工单三表存储（SuperAgent 与 Bot 模式重构，migration 024）。
//
// 分工：状态**合法性**由 internal/ticket 的表驱动判定；本文件只负责把判定结果
// 原子地落库（投影 + 审计行同事务）。包内不做业务判断——否则规则会散落两处。
//
// 并发正确性靠**乐观 CAS**：更新投影时带 `WHERE status = <读到的状态>`，
// 影响行数为 0 说明期间有人改过，返回 ErrTicketConflict 让调用方重读。
// 这是本仓库既有写法（workflow_units 的行内乐观更新），不用 SELECT FOR UPDATE。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

// ErrTicketNotFound 工单不存在（或已归档）。
var ErrTicketNotFound = errors.New("ticket not found")

// ErrTicketConflict 并发冲突：读取后状态已被他人改动，调用方应重读重试。
var ErrTicketConflict = errors.New("ticket conflict: status changed concurrently")

// ErrTicketAttemptExists 同工单同尝试号已存在（UNIQUE 约束）。
var ErrTicketAttemptExists = errors.New("ticket attempt already exists")

// EnsureTicketSchema 幂等建 tickets / ticket_attempts / ticket_events 三表。
func EnsureTicketSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("ensure ticket schema: db is nil")
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS tickets (
			id           TEXT PRIMARY KEY,
			owner        TEXT NOT NULL DEFAULT '',
			session_id   TEXT NOT NULL DEFAULT '',
			group_id     TEXT NOT NULL DEFAULT '',
			title        TEXT NOT NULL,
			goal         TEXT NOT NULL,
			acceptance   TEXT NOT NULL DEFAULT '',
			status       TEXT NOT NULL,
			ticket_kind  TEXT NOT NULL DEFAULT 'once',
			bot_id       TEXT NOT NULL DEFAULT '',
			work_dir     TEXT NOT NULL DEFAULT '',
			project_key  TEXT NOT NULL DEFAULT '',
			parent_id    TEXT NOT NULL DEFAULT '',
			depth        INT  NOT NULL DEFAULT 0,
			attempt_no   INT  NOT NULL DEFAULT 1,
			ask_count    INT  NOT NULL DEFAULT 0,
			spent_tokens BIGINT NOT NULL DEFAULT 0,
			last_error   TEXT NOT NULL DEFAULT '',
			thread_id    TEXT NOT NULL DEFAULT '',
			origin       TEXT NOT NULL DEFAULT '',
			source_ref   TEXT NOT NULL DEFAULT '',
			waiting_on   TEXT NOT NULL DEFAULT '',
			risk         TEXT NOT NULL DEFAULT 'low',
			priority     INT  NOT NULL DEFAULT 0,
			budget_tokens BIGINT NOT NULL DEFAULT 0,
			deadline_at  TIMESTAMPTZ,
			mandate      JSONB NOT NULL DEFAULT '{}',
			contract_id  TEXT NOT NULL DEFAULT '',
			created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
			archived     BOOLEAN NOT NULL DEFAULT FALSE
		)`,
		// 老库补列
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS project_key TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS parent_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS depth INT NOT NULL DEFAULT 0`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS ask_count INT NOT NULL DEFAULT 0`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS spent_tokens BIGINT NOT NULL DEFAULT 0`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS archived BOOLEAN NOT NULL DEFAULT FALSE`,
		`CREATE INDEX IF NOT EXISTS idx_tickets_session ON tickets (session_id, status) WHERE archived = FALSE`,
		`CREATE INDEX IF NOT EXISTS idx_tickets_bot ON tickets (bot_id) WHERE archived = FALSE`,
		`CREATE INDEX IF NOT EXISTS idx_tickets_project ON tickets (owner, project_key) WHERE archived = FALSE`,

		`CREATE TABLE IF NOT EXISTS ticket_attempts (
			id             TEXT PRIMARY KEY,
			ticket_id      TEXT NOT NULL,
			attempt_no     INT  NOT NULL,
			bot_id         TEXT NOT NULL DEFAULT '',
			agent_id       TEXT NOT NULL DEFAULT '',
			status         TEXT NOT NULL DEFAULT 'dispatched',
			seed_goal      TEXT NOT NULL DEFAULT '',
			result_summary TEXT NOT NULL DEFAULT '',
			spent_tokens   BIGINT NOT NULL DEFAULT 0,
			started_at     TIMESTAMPTZ,
			finished_at    TIMESTAMPTZ,
			UNIQUE (ticket_id, attempt_no)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ticket_attempts_ticket ON ticket_attempts (ticket_id, attempt_no DESC)`,

		`CREATE TABLE IF NOT EXISTS ticket_events (
			id          BIGSERIAL PRIMARY KEY,
			ticket_id   TEXT NOT NULL,
			owner       TEXT NOT NULL DEFAULT '',
			seq         BIGINT NOT NULL,
			kind        TEXT NOT NULL,
			from_status TEXT NOT NULL DEFAULT '',
			to_status   TEXT NOT NULL DEFAULT '',
			actor_type  TEXT NOT NULL DEFAULT '',
			actor_id    TEXT NOT NULL DEFAULT '',
			detail_json JSONB,
			created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
			UNIQUE (ticket_id, seq)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ticket_events_ticket ON ticket_events (ticket_id, seq)`,
		// 老库升级（migration 025）：tickets 补群归属列。
		// **CREATE TABLE IF NOT EXISTS 不会给已存在的表加列**——只改建表语句的话，
		// 新装库有 group_id，老库永远没有，SELECT 里带 group_id 会直接报错。
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS group_id TEXT NOT NULL DEFAULT ''`,

		// 老库升级（migration 026）：工单的来源与契约列。
		// 这些都不是可推导量（见 tickets_test.go 的 TestTicketExtendedColumns 注释），
		// 工单跑起来之后补列会让存量行永远缺这些值。同样必须显式 ALTER。
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS thread_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS origin TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS source_ref TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS waiting_on TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS risk TEXT NOT NULL DEFAULT 'low'`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS priority INT NOT NULL DEFAULT 0`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS budget_tokens BIGINT NOT NULL DEFAULT 0`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS deadline_at TIMESTAMPTZ`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS mandate JSONB NOT NULL DEFAULT '{}'`,
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS contract_id TEXT NOT NULL DEFAULT ''`,
		// S6（2026-12-06）：任务形态。新列叫 ticket_kind 而不是 kind ——
		// ticket_events.kind 已占了这个名字，同名会让两件事在代码里长得一样。
		`ALTER TABLE tickets ADD COLUMN IF NOT EXISTS ticket_kind TEXT NOT NULL DEFAULT 'once'`,
		`CREATE INDEX IF NOT EXISTS idx_tickets_kind ON tickets (ticket_kind) WHERE archived = FALSE`,
		`CREATE INDEX IF NOT EXISTS idx_tickets_thread ON tickets (thread_id) WHERE archived = FALSE AND thread_id <> ''`,
		`CREATE INDEX IF NOT EXISTS idx_tickets_waiting ON tickets (waiting_on) WHERE archived = FALSE AND waiting_on <> ''`,
	}
	for i, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("ensure ticket schema: stmt #%d: %w", i+1, err)
		}
	}
	return nil
}

// TicketRow tickets 表一行。
type TicketRow struct {
	ID          string `json:"id"`
	Owner       string `json:"owner"`
	SessionID   string `json:"session_id"`
	GroupID     string `json:"group_id"` // 所属群（项目边界）
	Title       string `json:"title"`
	Goal        string `json:"goal"`
	Acceptance  string `json:"acceptance"`
	Status      string `json:"status"`
	// TicketKind 任务形态（S6，2026-12-06）：once（默认）| resident。
	// 与 TicketEventRow.Kind 是两件事：那个是**事件**类型，这个是这张**单的形态**。
	// 字段名带 Ticket 前缀就是为了不让它们在看代码时长得一样。
	TicketKind  string `json:"ticket_kind"`
	BotID       string `json:"bot_id"`
	WorkDir     string `json:"work_dir"`
	ProjectKey  string `json:"project_key"`
	ParentID    string `json:"parent_id"`
	Depth       int    `json:"depth"`
	AttemptNo   int    `json:"attempt_no"`
	AskCount    int    `json:"ask_count"`
	SpentTokens int64  `json:"spent_tokens"`
	LastError   string `json:"last_error"`

	// 来源与线程：这张工单从哪来、消息归到哪条线程。
	// 开单时写一次，之后不经 UpdateTicketFields 修改（见白名单注释）。
	ThreadID  string `json:"thread_id,omitempty"`
	Origin    string `json:"origin,omitempty"` // group|private_chat|goal|dag|bot_routine|subticket
	SourceRef string `json:"source_ref,omitempty"`

	// 在等谁：human|bot|dependency|budget|router。由 Core 随状态迁移维护。
	WaitingOn string `json:"waiting_on,omitempty"`

	// 排队与预算：派工顺序、人审标记、预算上限、截止时间。
	Risk         string     `json:"risk,omitempty"` // low|medium|high
	Priority     int        `json:"priority"`
	BudgetTokens int64      `json:"budget_tokens"` // 0 = 不限
	DeadlineAt   *time.Time `json:"deadline_at,omitempty"`

	// 授权快照与契约：开单那一刻授了什么权（事后补写就失去意义）。
	Mandate    json.RawMessage `json:"mandate,omitempty"`
	ContractID string          `json:"contract_id,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Archived  bool      `json:"archived"`
}

// TicketAttemptRow ticket_attempts 表一行。
type TicketAttemptRow struct {
	ID            string     `json:"id"`
	TicketID      string     `json:"ticket_id"`
	AttemptNo     int        `json:"attempt_no"`
	BotID         string     `json:"bot_id"`
	AgentID       string     `json:"agent_id"`
	Status        string     `json:"status"`
	SeedGoal      string     `json:"seed_goal"`
	ResultSummary string     `json:"result_summary"`
	SpentTokens   int64      `json:"spent_tokens"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

// TicketEventRow ticket_events 表一行。
type TicketEventRow struct {
	ID         int64           `json:"id"`
	TicketID   string          `json:"ticket_id"`
	Owner      string          `json:"owner"`
	Seq        int64           `json:"seq"`
	Kind       string          `json:"kind"`
	FromStatus string          `json:"from_status"`
	ToStatus   string          `json:"to_status"`
	ActorType  string          `json:"actor_type"`
	ActorID    string          `json:"actor_id"`
	Detail     json.RawMessage `json:"detail,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
}

const ticketSelectSQL = `SELECT id, owner, session_id, group_id, title, goal, acceptance, status,
       ticket_kind, bot_id, work_dir, project_key, parent_id, depth, attempt_no, ask_count,
       spent_tokens, last_error, thread_id, origin, source_ref, waiting_on, risk,
       priority, budget_tokens, deadline_at, mandate, contract_id,
       created_at, updated_at, archived
FROM tickets`

func scanTicketRow(s interface{ Scan(...any) error }) (*TicketRow, error) {
	var r TicketRow
	err := s.Scan(&r.ID, &r.Owner, &r.SessionID, &r.GroupID, &r.Title, &r.Goal, &r.Acceptance, &r.Status,
		&r.TicketKind, &r.BotID, &r.WorkDir, &r.ProjectKey, &r.ParentID, &r.Depth, &r.AttemptNo, &r.AskCount,
		&r.SpentTokens, &r.LastError, &r.ThreadID, &r.Origin, &r.SourceRef, &r.WaitingOn, &r.Risk,
		&r.Priority, &r.BudgetTokens, &r.DeadlineAt, &r.Mandate, &r.ContractID,
		&r.CreatedAt, &r.UpdatedAt, &r.Archived)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// InsertTicket 新建工单。工单已存在返回错误（不静默覆盖）。
func InsertTicket(ctx context.Context, db *sql.DB, row TicketRow) error {
	if db == nil {
		return fmt.Errorf("insert ticket: db is nil")
	}
	if row.ID == "" {
		return fmt.Errorf("insert ticket: id is required")
	}
	attemptNo := row.AttemptNo
	if attemptNo <= 0 {
		attemptNo = 1
	}
	_, err := db.ExecContext(ctx, `
INSERT INTO tickets (id, owner, session_id, group_id, title, goal, acceptance, status,
                     ticket_kind, bot_id,
                     work_dir, project_key, parent_id, depth, attempt_no, ask_count,
                     spent_tokens, last_error, thread_id, origin, source_ref, waiting_on,
                     risk, priority, budget_tokens, deadline_at, mandate, contract_id)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28)`,
		row.ID, row.Owner, row.SessionID, row.GroupID, row.Title, row.Goal, row.Acceptance, row.Status,
		ticketKindOrDefault(row.TicketKind), row.BotID,
		row.WorkDir, row.ProjectKey, row.ParentID, row.Depth, attemptNo,
		row.AskCount, row.SpentTokens, row.LastError,
		row.ThreadID, row.Origin, row.SourceRef, row.WaitingOn,
		riskOrDefault(row.Risk), row.Priority, row.BudgetTokens, row.DeadlineAt,
		mandateOrDefault(row.Mandate), row.ContractID)
	if err != nil {
		return fmt.Errorf("insert ticket %s: %w", row.ID, err)
	}
	return nil
}

// GetTicket 按 ID 取。找不到返回 ErrTicketNotFound。
func GetTicket(ctx context.Context, db *sql.DB, ticketID string) (*TicketRow, error) {
	if db == nil {
		return nil, fmt.Errorf("get ticket: db is nil")
	}
	row := db.QueryRowContext(ctx, ticketSelectSQL+` WHERE id = $1 AND archived = FALSE`, ticketID)
	out, err := scanTicketRow(row)
	if err == sql.ErrNoRows {
		return nil, ErrTicketNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get ticket %s: %w", ticketID, err)
	}
	return out, nil
}

// ListTicketsFilter 列表过滤条件。零值字段不过滤。
type ListTicketsFilter struct {
	Owner      string
	SessionID  string
	BotID      string
	ProjectKey string
	GroupID    string // 群维度：会话重建后仍能列出该群的工单
	ThreadID   string
	WaitingOn  string // 工作台「等我处理」按它分组
	Statuses   []string
	Limit      int
}

// ListTickets 按条件列工单（新建在前）。
func ListTickets(ctx context.Context, db *sql.DB, f ListTicketsFilter) ([]TicketRow, error) {
	if db == nil {
		return nil, fmt.Errorf("list tickets: db is nil")
	}
	q := ticketSelectSQL + ` WHERE archived = FALSE`
	args := []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		q += fmt.Sprintf(cond, len(args))
	}
	if f.Owner != "" {
		add(` AND owner = $%d`, f.Owner)
	}
	if f.SessionID != "" {
		add(` AND session_id = $%d`, f.SessionID)
	}
	if f.BotID != "" {
		add(` AND bot_id = $%d`, f.BotID)
	}
	if f.ProjectKey != "" {
		add(` AND project_key = $%d`, f.ProjectKey)
	}
	if f.GroupID != "" {
		add(` AND group_id = $%d`, f.GroupID)
	}
	if f.ThreadID != "" {
		add(` AND thread_id = $%d`, f.ThreadID)
	}
	if f.WaitingOn != "" {
		add(` AND waiting_on = $%d`, f.WaitingOn)
	}
	if len(f.Statuses) > 0 {
		args = append(args, f.Statuses)
		q += fmt.Sprintf(` AND status = ANY($%d)`, len(args))
	}
	q += ` ORDER BY created_at DESC`
	limit := f.Limit
	if limit <= 0 {
		limit = 200
	}
	args = append(args, limit)
	q += fmt.Sprintf(` LIMIT $%d`, len(args))

	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list tickets: %w", err)
	}
	defer rows.Close()
	var out []TicketRow
	for rows.Next() {
		r, err := scanTicketRow(rows)
		if err != nil {
			return nil, fmt.Errorf("list tickets: scan: %w", err)
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// TransitionInput 一次状态迁移的入参。
type TransitionInput struct {
	TicketID string
	// ExpectedStatus 读到的当前状态（乐观 CAS 依据）。
	ExpectedStatus string
	To             string
	ActorType      string
	ActorID        string
	// AttemptNo / AskCount / LastError 迁移后的值（由 ticket.Apply 算出）。
	AttemptNo int
	AskCount  int
	LastError string
	// Note 审计备注（如「退回返工，第 3 次尝试」）。
	Note string
	// Detail 额外审计载荷（可为 nil）。
	Detail any
	// Outbox 非空时与状态迁移**同事务**入队一条群回执（B4）。
	// 保证不会出现"状态改了、回执丢了"或"回执说的是没发生的状态"。
	Outbox *OutboxRow
}

// TransitionTicket 原子地落一次迁移：更新投影 + 追加审计行。
//
// 投影更新带 `WHERE status = ExpectedStatus` 做乐观 CAS。影响 0 行意味着期间有人改过，
// 返回 ErrTicketConflict，让上层重读后重新判定——**不在这里自动重试**，
// 因为重试需要重新跑状态机判定，那属于 core 的职责。
func TransitionTicket(ctx context.Context, db *sql.DB, in TransitionInput) error {
	if db == nil {
		return fmt.Errorf("transition ticket: db is nil")
	}
	if in.TicketID == "" {
		return fmt.Errorf("transition ticket: ticket_id is required")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("transition ticket: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
UPDATE tickets
   SET status = $1, attempt_no = $2, ask_count = $3, last_error = $4, updated_at = now()
 WHERE id = $5 AND status = $6 AND archived = FALSE`,
		in.To, in.AttemptNo, in.AskCount, in.LastError, in.TicketID, in.ExpectedStatus)
	if err != nil {
		return fmt.Errorf("transition ticket: update: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("transition ticket: rows affected: %w", err)
	}
	if n == 0 {
		// 可能是：不存在 / 已归档 / 状态已被改。区分一下便于调用方决策。
		var cur string
		err := tx.QueryRowContext(ctx,
			`SELECT status FROM tickets WHERE id = $1 AND archived = FALSE`, in.TicketID).Scan(&cur)
		if err == sql.ErrNoRows {
			return ErrTicketNotFound
		}
		if err != nil {
			return fmt.Errorf("transition ticket: recheck: %w", err)
		}
		return fmt.Errorf("%w: expected %q, now %q", ErrTicketConflict, in.ExpectedStatus, cur)
	}

	var detail any
	if in.Detail != nil {
		raw, err := json.Marshal(in.Detail)
		if err != nil {
			return fmt.Errorf("transition ticket: marshal detail: %w", err)
		}
		detail = string(raw)
	}
	if err := appendTicketEventTx(ctx, tx, TicketEventRow{
		TicketID: in.TicketID, Seq: 0, Kind: "status_changed",
		FromStatus: in.ExpectedStatus, ToStatus: in.To,
		ActorType: in.ActorType, ActorID: in.ActorID,
	}, in.Note, detail); err != nil {
		return err
	}
	if in.Outbox != nil {
		if err := insertOutboxTx(ctx, tx, *in.Outbox); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("transition ticket: commit: %w", err)
	}
	return nil
}

// AppendTicketEvent 追加一条非状态类审计（消息、提问、尝试等）。
func AppendTicketEvent(ctx context.Context, db *sql.DB, ev TicketEventRow) error {
	if db == nil {
		return fmt.Errorf("append ticket event: db is nil")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("append ticket event: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var detail any
	if len(ev.Detail) > 0 {
		detail = string(ev.Detail)
	}
	if err := appendTicketEventTx(ctx, tx, ev, "", detail); err != nil {
		return err
	}
	return tx.Commit()
}

// appendTicketEventTx 在事务内分配 seq 并插入。
//
// seq 用 `INSERT ... SELECT COALESCE(MAX(seq),0)+1` 在同一语句内算，
// 配合 UNIQUE (ticket_id, seq)：并发下只有一个能成功，另一个收到唯一键冲突。
// **seq 永不清零**（沿用 session_events 纪律），保证审计行全局单调、可重放。
func appendTicketEventTx(ctx context.Context, tx *sql.Tx, ev TicketEventRow, note string, detail any) error {
	if ev.Kind == "" {
		return fmt.Errorf("append ticket event: kind is required")
	}
	// note 与 detail 合并进 detail_json，避免再开一列（note 只是人读的措辞）。
	payload := detail
	if note != "" {
		m := map[string]any{"note": note}
		if detail != nil {
			if s, ok := detail.(string); ok {
				m["detail"] = json.RawMessage(s)
			}
		}
		if raw, err := json.Marshal(m); err == nil {
			payload = string(raw)
		}
	}
	// seq 分配必须串行化。
	//
	// 为什么不能用"算 MAX(seq)+1 → 冲突就重试"：READ COMMITTED 下并发事务各自读到
	// 同一个 MAX(seq)，算出同一个 seq；后到者撞唯一键后重试，**重新读到的还是旧值**
	// （对方尚未提交或已回滚可见性不同），于是反复算同一个号，5 次打满后放弃 →
	// 静默丢事件。2026-12-02 实测：12 并发只落 8 条。
	//
	// 正确做法是让同一 ticket 的 seq 分配互斥：用事务级 advisory lock
	// （pg_advisory_xact_lock），事务结束自动释放，无需手工 unlock，
	// 崩溃也不会留下悬挂锁。锁粒度是 ticket_id 的哈希，不同工单互不阻塞。
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, ev.TicketID); err != nil {
		return fmt.Errorf("append ticket event %s: acquire seq lock: %w", ev.TicketID, err)
	}

	if _, err := tx.ExecContext(ctx, `
INSERT INTO ticket_events (ticket_id, owner, seq, kind, from_status, to_status, actor_type, actor_id, detail_json)
SELECT $1, $2, COALESCE(MAX(seq), 0) + 1, $3, $4, $5, $6, $7, $8
  FROM ticket_events WHERE ticket_id = $1`,
		ev.TicketID, ev.Owner, ev.Kind, ev.FromStatus, ev.ToStatus, ev.ActorType, ev.ActorID, payload); err != nil {
		return fmt.Errorf("append ticket event %s: %w", ev.TicketID, err)
	}
	return nil
}

// ListTicketEvents 按 seq 升序列出审计行（可指定起始 seq 增量拉取）。
func ListTicketEvents(ctx context.Context, db *sql.DB, ticketID string, afterSeq int64, limit int) ([]TicketEventRow, error) {
	if db == nil {
		return nil, fmt.Errorf("list ticket events: db is nil")
	}
	if limit <= 0 {
		limit = 200
	}
	rows, err := db.QueryContext(ctx, `
SELECT id, ticket_id, owner, seq, kind, from_status, to_status, actor_type, actor_id,
       COALESCE(detail_json::text, ''), created_at
  FROM ticket_events
 WHERE ticket_id = $1 AND seq > $2
 ORDER BY seq ASC
 LIMIT $3`, ticketID, afterSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("list ticket events: %w", err)
	}
	defer rows.Close()
	var out []TicketEventRow
	for rows.Next() {
		var r TicketEventRow
		var detail string
		if err := rows.Scan(&r.ID, &r.TicketID, &r.Owner, &r.Seq, &r.Kind, &r.FromStatus,
			&r.ToStatus, &r.ActorType, &r.ActorID, &detail, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("list ticket events: scan: %w", err)
		}
		if detail != "" {
			r.Detail = json.RawMessage(detail)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CountActiveTicketsForBot 统计某 Bot 正在占槽的工单数（assigned/running/discussing/awaiting_router）。
//
// 并发上限（bots.max_parallel）只能在**派工那一刻**判：已开跑的工单不会因为
// 后来新增的工单被撤回。所以计数的状态集合与 ticket.Status.IsActive 一致。
// excludeTicketID 非空时排除该工单自己（重试/重摇时旧行仍是 assigned 的边界情形）。
func CountActiveTicketsForBot(ctx context.Context, db *sql.DB, owner, botID, excludeTicketID string) (int, error) {
	if db == nil {
		return 0, fmt.Errorf("count active tickets: db is nil")
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return 0, nil
	}
	var n int
	// owner 参与过滤（硬约定：新表都要能按 owner 隔离）。Bot id 目前全局唯一，
	// 加上 owner 只是把多租户隔离提前到位，不改变单租户行为。
	err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM tickets
		 WHERE bot_id = $1 AND archived = FALSE
		   AND ($2 = '' OR owner = $2)
		   AND status IN ('assigned','running','discussing','awaiting_router')
		   AND ($3 = '' OR id <> $3)`, botID, strings.TrimSpace(owner), excludeTicketID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count active tickets for bot %s: %w", botID, err)
	}
	return n, nil
}

// FindOpenTicketByAgent 找出某个 Worker（agent 实例）正在执行的工单。
//
// 用途：Worker 在工单里调 ask_user 时，会话层只知道 agent id（tool.AgentIDFromContext），
// 要把"这张单在等人答复"落到工单状态上，就得先按 agent_id 反查工单。
// 只认未收尾的尝试（finished_at IS NULL），避免问到已完成的旧尝试。
func FindOpenTicketByAgent(ctx context.Context, db *sql.DB, agentID string) (*TicketRow, bool, error) {
	if db == nil || strings.TrimSpace(agentID) == "" {
		return nil, false, nil
	}
	var ticketID string
	err := db.QueryRowContext(ctx, `
		SELECT ticket_id FROM ticket_attempts
		 WHERE agent_id = $1 AND finished_at IS NULL
		 ORDER BY started_at DESC LIMIT 1`, agentID).Scan(&ticketID)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("find ticket by agent %s: %w", agentID, err)
	}
	row, err := GetTicket(ctx, db, ticketID)
	if err != nil {
		return nil, false, err
	}
	return row, true, nil
}

// LastAttemptAgent 取某工单最近一次“有 agent”的尝试的 agent id（答复投递用）。
func LastAttemptAgent(ctx context.Context, db *sql.DB, ticketID string) (string, error) {
	if db == nil {
		return "", fmt.Errorf("last attempt agent: db is nil")
	}
	var agentID string
	err := db.QueryRowContext(ctx, `
		SELECT agent_id FROM ticket_attempts
		 WHERE ticket_id = $1 AND agent_id <> ''
		 ORDER BY attempt_no DESC LIMIT 1`, ticketID).Scan(&agentID)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("last attempt agent %s: %w", ticketID, err)
	}
	return agentID, nil
}

// InsertTicketAttempt 新建一次尝试。同工单同尝试号已存在返回 ErrTicketAttemptExists。
func InsertTicketAttempt(ctx context.Context, db *sql.DB, row TicketAttemptRow) error {
	if db == nil {
		return fmt.Errorf("insert ticket attempt: db is nil")
	}
	if row.ID == "" || row.TicketID == "" {
		return fmt.Errorf("insert ticket attempt: id and ticket_id are required")
	}
	if row.Status == "" {
		row.Status = "dispatched"
	}
	started := row.StartedAt
	if started == nil {
		now := time.Now()
		started = &now
	}
	_, err := db.ExecContext(ctx, `
INSERT INTO ticket_attempts (id, ticket_id, attempt_no, bot_id, agent_id, status,
                             seed_goal, spent_tokens, started_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		row.ID, row.TicketID, row.AttemptNo, row.BotID, row.AgentID, row.Status,
		row.SeedGoal, row.SpentTokens, started)
	if err != nil {
		// 唯一约束按 SQLSTATE 判定，**不看错误文案**：本机 Postgres 可能装着中文
		// locale（报「重复键违反唯一约束」），按 "duplicate key" 子串匹配会漏判，
		// 调用方（Executor 的重复派工 fence）就会把"尝试已存在"当成普通错误。
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return fmt.Errorf("%w: %s", ErrTicketAttemptExists, row.ID)
		}
		return fmt.Errorf("insert ticket attempt %s: %w", row.ID, err)
	}
	return nil
}

// FinishTicketAttempt 收尾一次尝试（旧尝试只标不删，留档供复盘）。
func FinishTicketAttempt(ctx context.Context, db *sql.DB, attemptID, status, summary string, spent int64) error {
	if db == nil {
		return fmt.Errorf("finish ticket attempt: db is nil")
	}
	res, err := db.ExecContext(ctx, `
UPDATE ticket_attempts
   SET status = $1, result_summary = $2, spent_tokens = $3, finished_at = now()
 WHERE id = $4`, status, summary, spent, attemptID)
	if err != nil {
		return fmt.Errorf("finish ticket attempt %s: %w", attemptID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("finish ticket attempt %s: not found", attemptID)
	}
	return nil
}

// AttachAttemptAgent 绑定执行内核里的子 Agent 实例 ID（派发成功后回填）。
func AttachAttemptAgent(ctx context.Context, db *sql.DB, attemptID, agentID string) error {
	if db == nil {
		return fmt.Errorf("attach attempt agent: db is nil")
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE ticket_attempts SET agent_id = $1, status = 'running' WHERE id = $2`,
		agentID, attemptID); err != nil {
		return fmt.Errorf("attach attempt agent %s: %w", attemptID, err)
	}
	return nil
}

// ListTicketAttempts 列某工单的全部尝试（新在前）。
func ListTicketAttempts(ctx context.Context, db *sql.DB, ticketID string) ([]TicketAttemptRow, error) {
	if db == nil {
		return nil, fmt.Errorf("list ticket attempts: db is nil")
	}
	rows, err := db.QueryContext(ctx, `
SELECT id, ticket_id, attempt_no, bot_id, agent_id, status, seed_goal, result_summary,
       spent_tokens, started_at, finished_at
  FROM ticket_attempts WHERE ticket_id = $1
 ORDER BY attempt_no DESC`, ticketID)
	if err != nil {
		return nil, fmt.Errorf("list ticket attempts: %w", err)
	}
	defer rows.Close()
	var out []TicketAttemptRow
	for rows.Next() {
		var r TicketAttemptRow
		if err := rows.Scan(&r.ID, &r.TicketID, &r.AttemptNo, &r.BotID, &r.AgentID, &r.Status,
			&r.SeedGoal, &r.ResultSummary, &r.SpentTokens, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, fmt.Errorf("list ticket attempts: scan: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ArchiveTicket 软删除工单（底账 append-only：不物理删）。
func ArchiveTicket(ctx context.Context, db *sql.DB, ticketID string) error {
	if db == nil {
		return fmt.Errorf("archive ticket: db is nil")
	}
	res, err := db.ExecContext(ctx,
		`UPDATE tickets SET archived = TRUE, updated_at = now() WHERE id = $1 AND archived = FALSE`, ticketID)
	if err != nil {
		return fmt.Errorf("archive ticket %s: %w", ticketID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTicketNotFound
	}
	return nil
}

// AddTicketAskCount 累加提问计数（提问落地时调用）。
func AddTicketAskCount(ctx context.Context, db *sql.DB, ticketID string, delta int) error {
	if db == nil {
		return fmt.Errorf("add ask count: db is nil")
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE tickets SET ask_count = GREATEST(ask_count + $1, 0), updated_at = now() WHERE id = $2`,
		delta, ticketID); err != nil {
		return fmt.Errorf("add ask count %s: %w", ticketID, err)
	}
	return nil
}

// AddTicketSpent 累加 token 消耗（预算熔断的依据）。
func AddTicketSpent(ctx context.Context, db *sql.DB, ticketID string, delta int64) error {
	if db == nil {
		return fmt.Errorf("add spent: db is nil")
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE tickets SET spent_tokens = spent_tokens + $1, updated_at = now() WHERE id = $2`,
		delta, ticketID); err != nil {
		return fmt.Errorf("add spent %s: %w", ticketID, err)
	}
	return nil
}

// SetTicketLastError 记录最近一次失败原因（不改变状态）。
func SetTicketLastError(ctx context.Context, db *sql.DB, ticketID, msg string) error {
	if db == nil {
		return fmt.Errorf("set last error: db is nil")
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE tickets SET last_error = $1, updated_at = now() WHERE id = $2`, msg, ticketID); err != nil {
		return fmt.Errorf("set last error %s: %w", ticketID, err)
	}
	return nil
}

// updateTicketAllowedCols 允许经 UpdateTicketFields 修改的列白名单。
//
// **必须是白名单而非黑名单**：列名会进 SQL 语句拼接（占位符只能绑值、不能绑列名），
// 黑名单漏一个就等于开了 SQL 注入。这里只放"元数据"列——状态、attempt_no、
// ask_count、spent_tokens 一律不走这条路（它们由状态机与执行器维护）。
var updateTicketAllowedCols = map[string]bool{
	// bot_id：接单的 Bot（"谁认领了这张单"）。它不是状态（状态仍走 Transition），
	// 但派工必须读它——**assigned 的行上没有 bot_id，执行器就不知道把活交给谁**
	//（2026-12-04 实测：assign_ticket 审计里写了 bot_id，列上却是空的，派发退化成
	// 空 role → "role \"\" not allowed (executor roles only)"）。
	"bot_id":        true,
	"title":         true,
	"goal":          true,
	"acceptance":    true,
	"work_dir":      true,
	"project_key":   true,
	"priority":      true,
	"budget_tokens": true,
	"deadline_at":   true,
}

// riskOrDefault 风险等级默认 low：空串会让 SQL 落成比 NULL 更难排查的值。
func riskOrDefault(v string) string {
	if strings.TrimSpace(v) == "" {
		return "low"
	}
	return v
}

// mandateOrDefault 授权快照默认 {}：JSONB 列不接受空字节串。
func mandateOrDefault(v json.RawMessage) json.RawMessage {
	if len(v) == 0 {
		return json.RawMessage(`{}`)
	}
	return v
}

// SetTicketGroup 设置工单归属群。
//
// 为什么单独一个函数而不是放进 UpdateTicketFields 的白名单：群归属是**开单时的事实**，
// 事后改会让已发生的派工与成员校验对不上。这里开放给"开单时传 ctx 里的群"
// 这一个调用点，模型侧的工具面里没有它。
func SetTicketGroup(ctx context.Context, db *sql.DB, ticketID, groupID string) error {
	if db == nil {
		return fmt.Errorf("set ticket group: db is nil")
	}
	if strings.TrimSpace(ticketID) == "" {
		return fmt.Errorf("set ticket group: ticket id is required")
	}
	return execTicketUpdate(ctx, db, `UPDATE tickets SET group_id = $1, updated_at = now() WHERE id = $2 AND archived = FALSE`,
		groupID, ticketID)
}

// SetTicketWaitingOn 记录"在等谁"（human|bot|dependency|budget|router）。
//
// 由状态机迁移时统一维护：工作台的「等我处理」分组直接读它，
// 所以不能让模型或工单工具随手改。
func SetTicketWaitingOn(ctx context.Context, db *sql.DB, ticketID, waitingOn string) error {
	if db == nil {
		return fmt.Errorf("set ticket waiting_on: db is nil")
	}
	if strings.TrimSpace(ticketID) == "" {
		return fmt.Errorf("set ticket waiting_on: ticket id is required")
	}
	return execTicketUpdate(ctx, db, `UPDATE tickets SET waiting_on = $1, updated_at = now() WHERE id = $2 AND archived = FALSE`,
		waitingOn, ticketID)
}

// execTicketUpdate 执行一条只影响单张工单的 UPDATE，并区分"没这张单"与执行错误。
func execTicketUpdate(ctx context.Context, db *sql.DB, q string, args ...any) error {
	res, err := db.ExecContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("update ticket: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTicketNotFound
	}
	return nil
}

// UpdateTicketFields 更新工单的元数据字段（不改状态、不碰计数）。
//
// 状态迁移必须走 TransitionTicket（带 CAS + 审计）；这里只用于"用户补充/修正
// 工单内容"，调用方需自行保证不把关键判据改到与既有执行脱节。
func UpdateTicketFields(ctx context.Context, db *sql.DB, ticketID string, patch map[string]any) error {
	if db == nil {
		return fmt.Errorf("update ticket fields: db is nil")
	}
	if strings.TrimSpace(ticketID) == "" {
		return fmt.Errorf("update ticket fields: ticket id is required")
	}
	if len(patch) == 0 {
		return fmt.Errorf("update ticket fields %s: empty patch", ticketID)
	}
	// 固定遍历顺序，让生成的 SQL 稳定（便于日志比对与语句缓存）。
	cols := make([]string, 0, len(patch))
	for col := range patch {
		if !updateTicketAllowedCols[col] {
			return fmt.Errorf("update ticket fields %s: 列 %q 不允许修改", ticketID, col)
		}
		cols = append(cols, col)
	}
	slices.Sort(cols)
	args := make([]any, 0, len(cols)+1)
	sets := make([]string, 0, len(cols))
	for i, col := range cols {
		// 值走占位符；列名已过白名单，拼接安全。
		sets = append(sets, fmt.Sprintf("%s = $%d", col, i+1))
		args = append(args, patch[col])
	}
	args = append(args, ticketID)
	q := fmt.Sprintf(`UPDATE tickets SET %s, updated_at = now() WHERE id = $%d`,
		strings.Join(sets, ", "), len(cols)+1)
	res, err := db.ExecContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("update ticket fields %s: %w", ticketID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTicketNotFound
	}
	return nil
}

// SharedGroupAgentPeers 返回与 agentID **在同一个协作群**里的其他 agent 实例（S5）。
//
// 用途：Worker 之间没有父子关系（它们都是路由派出来的平级执行者），旧的层级
// 可见性矩阵对它们拿不到任何目标——"两个 Worker 一起干活"这件事根本发生不了。
//
// 反查路径（agent → 群 → 群里其他 Worker → 它们各自的 agent）：
//  1. ticket_attempts.agent_id → ticket_id
//  2. tickets.group_id
//  3. 同 group_id 的其他在办工单 → 它们最近一次 attempt 的 agent_id
//
// 只返回**在办**工单的 agent（终态的不算：那个人已经歇了，发消息过去没人看）。
// 同一 agent 去重。查询失败返回空切片 + 错误，调用方按"没有同群"处理（保守）。
func SharedGroupAgentPeers(ctx context.Context, db *sql.DB, agentID string) ([]string, error) {
	if db == nil || strings.TrimSpace(agentID) == "" {
		return nil, nil
	}
	const q = `
		WITH mine AS (
			SELECT t.group_id
			  FROM ticket_attempts a
			  JOIN tickets t ON t.id = a.ticket_id
			 WHERE a.agent_id = $1
			   AND t.group_id <> ''
			   AND t.archived = FALSE
			 ORDER BY a.started_at DESC NULLS LAST
			 LIMIT 1
		)
		SELECT DISTINCT a2.agent_id
		  FROM ticket_attempts a2
		  JOIN tickets t2 ON t2.id = a2.ticket_id
		 WHERE t2.group_id = (SELECT group_id FROM mine)
		   AND t2.archived = FALSE
		   AND t2.status IN ('assigned','running','discussing','awaiting_router','pending_acceptance')
		   AND a2.agent_id <> ''
		   AND a2.agent_id <> $1`
	rows, err := db.QueryContext(ctx, q, agentID)
	if err != nil {
		return nil, fmt.Errorf("shared-group peers for %s: %w", agentID, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan peer: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ticketKindOrDefault 空值按 once（存量行与老调用方零影响）。
func ticketKindOrDefault(k string) string {
	if strings.TrimSpace(k) == "" {
		return "once"
	}
	return k
}
