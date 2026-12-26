package store

// project_chat.go 项目群自治模式的群消息流与群档案（2026-12-26）。
//
// 为什么单独建表而不是复用 session_events：
//   - 一个项目群里发言的是多个长期复用的专家 Bot 与项目负责人（Lead），他们不属于
//     某一条路由会话的 ReAct 历史；混进 session_events 会污染路由的上下文窗口；
//   - 微信式的群聊需要按群单调递增游标分页（前端「往上拉加载更早」），并支持跨会话
//     直接读取（用户打开协作群页或刷新页面都能按群 ID 拉全量）；
//   - 所有表均带 owner 列（CLAUDE.md 硬约定：新表必须预留多租户归属），append-only
//     不物理删行（清理只置 archived=true）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ProjectChatMessageRow 一条群消息。
type ProjectChatMessageRow struct {
	ID          int64           `json:"id"`
	Owner       string          `json:"owner"`
	GroupID     string          `json:"group_id"`
	SenderBotID string          `json:"sender_bot_id"`
	SenderName  string          `json:"sender_name"`
	SenderRole  string          `json:"sender_role"` // user / lead / member / router / system
	Content     string          `json:"content"`
	Mentions    json.RawMessage `json:"mentions"`    // []string：被 @ 的 bot_id（"all" 代表全体）
	MentionAll  bool            `json:"mention_all"` // 是否 @ 全体成员
	Kind        string          `json:"kind"`        // text / ticket / notice / question / decision
	TicketID    string          `json:"ticket_id"`
	ReplyToID   int64           `json:"reply_to_id"`
	ThreadRoot  int64           `json:"thread_root"` // 话题根消息 id（防多想的讨论轮数统计用）
	CreatedAt   time.Time       `json:"created_at"`
}

// ProjectChatRoomRow 一个项目群的档案（与 bot_groups 一对一，存 Lead、会话与工作目录绑定）。
type ProjectChatRoomRow struct {
	GroupID   string    `json:"group_id"`
	Owner     string    `json:"owner"`
	SessionID string    `json:"session_id"` // 关联的路由会话 id
	WorkDir   string    `json:"work_dir"`
	Goal      string    `json:"goal"`
	LeadBotID string    `json:"lead_bot_id"`
	Status    string    `json:"status"` // active / completed / cancelled
	Summary   string    `json:"summary"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ProjectOpenQuestionRow 一个尚未确认的群内问题（暂停受影响任务，其他任务照常推进）。
type ProjectOpenQuestionRow struct {
	ID              string          `json:"id"`
	Owner           string          `json:"owner"`
	GroupID         string          `json:"group_id"`
	AskedByBotID    string          `json:"asked_by_bot_id"`
	Question        string          `json:"question"`
	Scope           string          `json:"scope"`  // group（群内讨论解决）/ router（需用户拍板）
	Status          string          `json:"status"` // open / resolved
	PausedTicketIDs json.RawMessage `json:"paused_ticket_ids"`
	Resolution      string          `json:"resolution"`
	CreatedAt       time.Time       `json:"created_at"`
	ResolvedAt      *time.Time      `json:"resolved_at,omitempty"`
}

// EnsureProjectChatSchema 幂等建项目群相关三表。
func EnsureProjectChatSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("project chat schema: db is nil")
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS project_chat_messages (
			id            BIGSERIAL PRIMARY KEY,
			owner         TEXT NOT NULL DEFAULT '',
			group_id      TEXT NOT NULL,
			sender_bot_id TEXT NOT NULL DEFAULT '',
			sender_name   TEXT NOT NULL DEFAULT '',
			sender_role   TEXT NOT NULL DEFAULT 'member',
			content       TEXT NOT NULL DEFAULT '',
			mentions      JSONB NOT NULL DEFAULT '[]',
			mention_all   BOOLEAN NOT NULL DEFAULT FALSE,
			kind          TEXT NOT NULL DEFAULT 'text',
			ticket_id     TEXT NOT NULL DEFAULT '',
			reply_to_id   BIGINT NOT NULL DEFAULT 0,
			thread_root   BIGINT NOT NULL DEFAULT 0,
			created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			archived      BOOLEAN NOT NULL DEFAULT FALSE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_pcm_group_cursor ON project_chat_messages (group_id, id) WHERE archived = FALSE`,
		`CREATE TABLE IF NOT EXISTS project_chat_rooms (
			group_id    TEXT PRIMARY KEY,
			owner       TEXT NOT NULL DEFAULT '',
			session_id  TEXT NOT NULL DEFAULT '',
			work_dir    TEXT NOT NULL DEFAULT '',
			goal        TEXT NOT NULL DEFAULT '',
			lead_bot_id TEXT NOT NULL DEFAULT '',
			status      TEXT NOT NULL DEFAULT 'active',
			summary     TEXT NOT NULL DEFAULT '',
			created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_pcr_session ON project_chat_rooms (session_id)`,
		`CREATE TABLE IF NOT EXISTS project_chat_questions (
			id                TEXT PRIMARY KEY,
			owner             TEXT NOT NULL DEFAULT '',
			group_id          TEXT NOT NULL,
			asked_by_bot_id   TEXT NOT NULL DEFAULT '',
			question          TEXT NOT NULL DEFAULT '',
			scope             TEXT NOT NULL DEFAULT 'group',
			status            TEXT NOT NULL DEFAULT 'open',
			paused_ticket_ids JSONB NOT NULL DEFAULT '[]',
			resolution        TEXT NOT NULL DEFAULT '',
			created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
			resolved_at       TIMESTAMPTZ
		)`,
		`CREATE INDEX IF NOT EXISTS idx_pcq_group ON project_chat_questions (group_id, status)`,
	}
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("project chat schema: %w", err)
		}
	}
	return nil
}

// InsertProjectChatMessage 追加一条群消息并回填自增 ID 与创建时间。
func InsertProjectChatMessage(ctx context.Context, db *sql.DB, m *ProjectChatMessageRow) error {
	if db == nil || m == nil {
		return fmt.Errorf("insert project chat message: nil")
	}
	mentions := m.Mentions
	if len(mentions) == 0 {
		mentions = json.RawMessage(`[]`)
	}
	return db.QueryRowContext(ctx, `
INSERT INTO project_chat_messages (owner, group_id, sender_bot_id, sender_name, sender_role, content, mentions, mention_all, kind, ticket_id, reply_to_id, thread_root)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
RETURNING id, created_at`,
		m.Owner, m.GroupID, m.SenderBotID, m.SenderName, m.SenderRole, m.Content, mentions, m.MentionAll,
		orDefaultStr(m.Kind, "text"), m.TicketID, m.ReplyToID, m.ThreadRoot).Scan(&m.ID, &m.CreatedAt)
}

func orDefaultStr(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// ListProjectChatMessages 按游标拉群消息（正序）。
// afterID>0：只取 id > afterID 的增量；beforeID>0：取 id < beforeID 的最近 limit 条（用于上滑翻历史）；
// 两者都 0：取最新 limit 条。返回 slice 一律按 id 升序。
func ListProjectChatMessages(ctx context.Context, db *sql.DB, groupID string, afterID, beforeID int64, limit int) ([]ProjectChatMessageRow, error) {
	if db == nil {
		return nil, fmt.Errorf("list project chat: db is nil")
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var rows *sql.Rows
	var err error
	const cols = `id, owner, group_id, sender_bot_id, sender_name, sender_role, content, mentions, mention_all, kind, ticket_id, reply_to_id, thread_root, created_at`
	switch {
	case afterID > 0:
		rows, err = db.QueryContext(ctx, `SELECT `+cols+` FROM project_chat_messages WHERE group_id=$1 AND archived=FALSE AND id>$2 ORDER BY id ASC LIMIT $3`, groupID, afterID, limit)
	case beforeID > 0:
		rows, err = db.QueryContext(ctx, `SELECT * FROM (SELECT `+cols+` FROM project_chat_messages WHERE group_id=$1 AND archived=FALSE AND id<$2 ORDER BY id DESC LIMIT $3) t ORDER BY id ASC`, groupID, beforeID, limit)
	default:
		rows, err = db.QueryContext(ctx, `SELECT * FROM (SELECT `+cols+` FROM project_chat_messages WHERE group_id=$1 AND archived=FALSE ORDER BY id DESC LIMIT $2) t ORDER BY id ASC`, groupID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProjectChatMessageRow{}
	for rows.Next() {
		var m ProjectChatMessageRow
		if err := rows.Scan(&m.ID, &m.Owner, &m.GroupID, &m.SenderBotID, &m.SenderName, &m.SenderRole, &m.Content,
			&m.Mentions, &m.MentionAll, &m.Kind, &m.TicketID, &m.ReplyToID, &m.ThreadRoot, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// UpsertProjectChatRoom 建或更新项目群档案。
func UpsertProjectChatRoom(ctx context.Context, db *sql.DB, r ProjectChatRoomRow) error {
	_, err := db.ExecContext(ctx, `
INSERT INTO project_chat_rooms (group_id, owner, session_id, work_dir, goal, lead_bot_id, status)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (group_id) DO UPDATE SET
  session_id = CASE WHEN EXCLUDED.session_id <> '' THEN EXCLUDED.session_id ELSE project_chat_rooms.session_id END,
  work_dir = CASE WHEN EXCLUDED.work_dir <> '' THEN EXCLUDED.work_dir ELSE project_chat_rooms.work_dir END,
  goal = CASE WHEN EXCLUDED.goal <> '' THEN EXCLUDED.goal ELSE project_chat_rooms.goal END,
  lead_bot_id = CASE WHEN EXCLUDED.lead_bot_id <> '' THEN EXCLUDED.lead_bot_id ELSE project_chat_rooms.lead_bot_id END,
  status = EXCLUDED.status,
  updated_at = now()`, r.GroupID, r.Owner, r.SessionID, r.WorkDir, r.Goal, r.LeadBotID, orDefaultStr(r.Status, "active"))
	return err
}

// UpdateProjectChatRoomStatus 更新群状态与总结。
func UpdateProjectChatRoomStatus(ctx context.Context, db *sql.DB, groupID, status, summary string) error {
	_, err := db.ExecContext(ctx, `UPDATE project_chat_rooms SET status=$1, summary=$2, updated_at=now() WHERE group_id=$3`, status, summary, groupID)
	return err
}

// SetProjectChatRoomLead 指定项目负责人。
func SetProjectChatRoomLead(ctx context.Context, db *sql.DB, groupID, leadBotID string) error {
	_, err := db.ExecContext(ctx, `UPDATE project_chat_rooms SET lead_bot_id=$1, updated_at=now() WHERE group_id=$2`, leadBotID, groupID)
	return err
}

// GetProjectChatRoomByGroup 按群 ID 查档案。
func GetProjectChatRoomByGroup(ctx context.Context, db *sql.DB, groupID string) (*ProjectChatRoomRow, error) {
	var r ProjectChatRoomRow
	err := db.QueryRowContext(ctx, `SELECT group_id, owner, session_id, work_dir, goal, lead_bot_id, status, summary, created_at, updated_at FROM project_chat_rooms WHERE group_id=$1`, groupID).
		Scan(&r.GroupID, &r.Owner, &r.SessionID, &r.WorkDir, &r.Goal, &r.LeadBotID, &r.Status, &r.Summary, &r.CreatedAt, &r.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// GetProjectChatRoomBySession 按会话 ID 查对应的项目群档案。
func GetProjectChatRoomBySession(ctx context.Context, db *sql.DB, sessionID string) (*ProjectChatRoomRow, error) {
	var r ProjectChatRoomRow
	err := db.QueryRowContext(ctx, `SELECT group_id, owner, session_id, work_dir, goal, lead_bot_id, status, summary, created_at, updated_at FROM project_chat_rooms WHERE session_id=$1 ORDER BY created_at DESC LIMIT 1`, sessionID).
		Scan(&r.GroupID, &r.Owner, &r.SessionID, &r.WorkDir, &r.Goal, &r.LeadBotID, &r.Status, &r.Summary, &r.CreatedAt, &r.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ListProjectChatRoomsBySession 按会话查所有项目群（可含历史多群）。
func ListProjectChatRoomsBySession(ctx context.Context, db *sql.DB, sessionID string) ([]ProjectChatRoomRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT group_id, owner, session_id, work_dir, goal, lead_bot_id, status, summary, created_at, updated_at FROM project_chat_rooms WHERE session_id=$1 ORDER BY created_at DESC LIMIT 10`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProjectChatRoomRow{}
	for rows.Next() {
		var r ProjectChatRoomRow
		if err := rows.Scan(&r.GroupID, &r.Owner, &r.SessionID, &r.WorkDir, &r.Goal, &r.LeadBotID, &r.Status, &r.Summary, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// InsertProjectOpenQuestion 登记一个未确认问题。
func InsertProjectOpenQuestion(ctx context.Context, db *sql.DB, q ProjectOpenQuestionRow) error {
	paused := q.PausedTicketIDs
	if len(paused) == 0 {
		paused = json.RawMessage(`[]`)
	}
	_, err := db.ExecContext(ctx, `INSERT INTO project_chat_questions (id, owner, group_id, asked_by_bot_id, question, scope, paused_ticket_ids) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		q.ID, q.Owner, q.GroupID, q.AskedByBotID, q.Question, orDefaultStr(q.Scope, "group"), paused)
	return err
}

// ResolveProjectOpenQuestion 关闭一个未确认问题。
func ResolveProjectOpenQuestion(ctx context.Context, db *sql.DB, id, resolution string) error {
	_, err := db.ExecContext(ctx, `UPDATE project_chat_questions SET status='resolved', resolution=$1, resolved_at=now() WHERE id=$2 AND status='open'`, resolution, id)
	return err
}

// ListProjectOpenQuestions 列某群的未确认（或全部最近）问题。
func ListProjectOpenQuestions(ctx context.Context, db *sql.DB, groupID string, openOnly bool, limit int) ([]ProjectOpenQuestionRow, error) {
	if limit <= 0 {
		limit = 20
	}
	q := `SELECT id, owner, group_id, asked_by_bot_id, question, scope, status, paused_ticket_ids, resolution, created_at, resolved_at FROM project_chat_questions WHERE group_id=$1`
	if openOnly {
		q += ` AND status='open'`
	}
	q += ` ORDER BY created_at DESC LIMIT $2`
	rows, err := db.QueryContext(ctx, q, groupID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProjectOpenQuestionRow{}
	for rows.Next() {
		var r ProjectOpenQuestionRow
		if err := rows.Scan(&r.ID, &r.Owner, &r.GroupID, &r.AskedByBotID, &r.Question, &r.Scope, &r.Status, &r.PausedTicketIDs, &r.Resolution, &r.CreatedAt, &r.ResolvedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateSessionGroupID 把会话归属的 group_id 更新为建好的项目群（供群页与派工上下文识别）。
func UpdateSessionGroupID(ctx context.Context, db *sql.DB, sessionID, groupID string) error {
	_, err := db.ExecContext(ctx, `UPDATE session_history SET group_id=$1 WHERE session_id=$2`, groupID, sessionID)
	return err
}
