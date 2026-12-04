package store

// outbox.go 群回执发件箱（SuperAgent 批次 B4，migration 029）。
//
// **为什么需要单独一张表**：工单状态推进与"把结果贴回群里"是两件事，但必须
// 要么都成、要么都不成。如果先改状态再发消息，进程在两步之间被杀，工单就是
// 「待验收」而群里永远收不到回执；如果先发消息再改状态，消息可能描述一个并未
// 发生的状态。所以：状态迁移与入队**同一个事务**（见 TransitionInput.Outbox），
// 真正投递是另一个进程内循环，失败重试，重启后重放 pending 行。
//
// 与 workflow 的落库口径一致：**只追加不改语义**——`status` 只从 pending 走向
// sent/dead，payload 不再改写（重试只累加 attempts 与 last_error）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// OutboxRow outbox 表一行。
type OutboxRow struct {
	ID        string          `json:"id"`
	Owner     string          `json:"owner"`
	SessionID string          `json:"session_id"`
	GroupID   string          `json:"group_id"`
	TicketID  string          `json:"ticket_id"`
	Kind      string          `json:"kind"`    // group_notice（工单回执）；后续可能有别的
	Payload   json.RawMessage `json:"payload"` // {"text":"…","title":"…","status":"…"}
	Status    string          `json:"status"`  // pending / sent / dead
	Attempts  int             `json:"attempts"`
	LastError string          `json:"last_error"`
	CreatedAt time.Time       `json:"created_at"`
	SentAt    *time.Time      `json:"sent_at,omitempty"`
}

// EnsureOutboxSchema 幂等建 outbox 表（启动时跑，与 migration 029 保持一致）。
func EnsureOutboxSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("ensure outbox schema: db is nil")
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS outbox (
			id          TEXT PRIMARY KEY,
			owner       TEXT NOT NULL DEFAULT '',
			session_id  TEXT NOT NULL DEFAULT '',
			group_id    TEXT NOT NULL DEFAULT '',
			ticket_id   TEXT NOT NULL DEFAULT '',
			kind        TEXT NOT NULL,
			payload     JSONB NOT NULL DEFAULT '{}',
			status      TEXT NOT NULL DEFAULT 'pending',
			attempts    INT NOT NULL DEFAULT 0,
			last_error  TEXT NOT NULL DEFAULT '',
			created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
			sent_at     TIMESTAMPTZ
		)`,
		`CREATE INDEX IF NOT EXISTS idx_outbox_pending ON outbox (created_at) WHERE status = 'pending'`,
		`CREATE INDEX IF NOT EXISTS idx_outbox_session ON outbox (session_id)`,
	}
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("ensure outbox schema: %w", err)
		}
	}
	return nil
}

// insertOutboxTx 入队一条发件（调用方持事务）。已存在同 id 的行幂等跳过。
func insertOutboxTx(ctx context.Context, tx *sql.Tx, row OutboxRow) error {
	if tx == nil {
		return fmt.Errorf("insert outbox: tx is nil")
	}
	if strings.TrimSpace(row.ID) == "" {
		return fmt.Errorf("insert outbox: id is required")
	}
	if row.Kind == "" {
		row.Kind = "group_notice"
	}
	payload := row.Payload
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	_, err := tx.ExecContext(ctx, `
INSERT INTO outbox (id, owner, session_id, group_id, ticket_id, kind, payload)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (id) DO NOTHING`,
		row.ID, row.Owner, row.SessionID, row.GroupID, row.TicketID, row.Kind, string(payload))
	if err != nil {
		return fmt.Errorf("insert outbox %s: %w", row.ID, err)
	}
	return nil
}

// EnqueueOutbox 单独入队（不依附状态迁移；测试与补偿路径用）。
func EnqueueOutbox(ctx context.Context, db *sql.DB, row OutboxRow) error {
	if db == nil {
		return fmt.Errorf("enqueue outbox: db is nil")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("enqueue outbox: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertOutboxTx(ctx, tx, row); err != nil {
		return err
	}
	return tx.Commit()
}

// ListPendingOutbox 取待投递行（按入队顺序，带上限）。
func ListPendingOutbox(ctx context.Context, db *sql.DB, owner string, limit int) ([]OutboxRow, error) {
	if db == nil {
		return nil, fmt.Errorf("list outbox: db is nil")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := db.QueryContext(ctx, `
		SELECT id, owner, session_id, group_id, ticket_id, kind, payload, status, attempts, last_error, created_at, sent_at
		  FROM outbox
		 WHERE status = 'pending' AND ($1 = '' OR owner = $1)
		 ORDER BY created_at
		 LIMIT $2`, strings.TrimSpace(owner), limit)
	if err != nil {
		return nil, fmt.Errorf("list outbox: %w", err)
	}
	defer rows.Close()
	out := make([]OutboxRow, 0, limit)
	for rows.Next() {
		var r OutboxRow
		var payload []byte
		if err := rows.Scan(&r.ID, &r.Owner, &r.SessionID, &r.GroupID, &r.TicketID,
			&r.Kind, &payload, &r.Status, &r.Attempts, &r.LastError, &r.CreatedAt, &r.SentAt); err != nil {
			return nil, fmt.Errorf("list outbox: scan: %w", err)
		}
		r.Payload = json.RawMessage(payload)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list outbox: rows: %w", err)
	}
	return out, nil
}

// MarkOutboxSent 标记投递成功。
func MarkOutboxSent(ctx context.Context, db *sql.DB, id string) error {
	if db == nil {
		return fmt.Errorf("mark outbox sent: db is nil")
	}
	if _, err := db.ExecContext(ctx, `
		UPDATE outbox SET status = 'sent', sent_at = now(), attempts = attempts + 1, last_error = ''
		 WHERE id = $1 AND status = 'pending'`, id); err != nil {
		return fmt.Errorf("mark outbox sent %s: %w", id, err)
	}
	return nil
}

// MarkOutboxRetry 记一次失败；attempts 达到 max 后置 dead（不再重试，留档可查）。
func MarkOutboxRetry(ctx context.Context, db *sql.DB, id, errText string, max int) error {
	if db == nil {
		return fmt.Errorf("mark outbox retry: db is nil")
	}
	if max <= 0 {
		max = 5
	}
	if _, err := db.ExecContext(ctx, `
		UPDATE outbox
		   SET attempts = attempts + 1,
		       last_error = $2,
		       status = CASE WHEN attempts + 1 >= $3 THEN 'dead' ELSE 'pending' END
		 WHERE id = $1 AND status = 'pending'`, id, errText, max); err != nil {
		return fmt.Errorf("mark outbox retry %s: %w", id, err)
	}
	return nil
}
