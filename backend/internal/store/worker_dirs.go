package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"
)

// worker_dirs 表：Worker 工作目录专用区的落库记录（S1，2026-12-06）。
//
// 为什么不只靠文件系统：
//   - Worker 冷驻重建时要找回**同一个**目录（否则同一个 Worker 的上下文与产物会
//     分叉到两个路径下，历史报告里的路径全部失效）；
//   - 归档/删除 Worker 时要能查"这个人有哪些目录"，而不是全盘扫 workers 区；
//   - (owner, bot_id, project_key) 唯一保证重复 create_worker 幂等 —— 同一个
//     Worker 在同一个项目上建两次目录必须拿到同一条记录。
//
// 凡新建表带 owner 列（多租户隔离预留，见 CLAUDE.md 硬约定）。

// WorkerDirRow 一条 Worker 目录记录。
type WorkerDirRow struct {
	ID         string `json:"id"`
	Owner      string `json:"owner"`
	BotID      string `json:"bot_id"`
	ProjectKey string `json:"project_key"`
	WorkDir    string `json:"work_dir"`
	CreatedAt  string `json:"created_at"`
}

// EnsureWorkerDirsSchema 幂等建 worker_dirs 表 + 索引（migration 030）。
func EnsureWorkerDirsSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("store: db is nil")
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS worker_dirs (
			id          TEXT PRIMARY KEY,
			owner       TEXT NOT NULL DEFAULT '',
			bot_id      TEXT NOT NULL,
			project_key TEXT NOT NULL DEFAULT '',
			work_dir    TEXT NOT NULL,
			created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
		)`,
		// 唯一键是 create_worker 幂等的依据：同一 Worker 在同一项目上重复建目录，
		// 走 ON CONFLICT 拿回已有行，而不是建出第二个目录。
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_worker_dirs_owner_bot_project
			ON worker_dirs (owner, bot_id, project_key)`,
		`CREATE INDEX IF NOT EXISTS idx_worker_dirs_owner_bot
			ON worker_dirs (owner, bot_id)`,
	}
	for i, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("ensure worker_dirs schema: stmt %d: %w", i, err)
		}
	}
	return nil
}

// UpsertWorkerDir 登记一个 Worker 目录；已存在同 (owner, bot_id, project_key) 时
// 返回既有行（幂等）。
//
// 返回的 row.Reused 语义不在这里表达——由调用方比较传入 work_dir 与返回 work_dir
// 是否相同来判断"是不是新建的"，这样 store 层保持纯 CRUD。
func UpsertWorkerDir(ctx context.Context, db *sql.DB, row WorkerDirRow) (*WorkerDirRow, error) {
	if db == nil {
		return nil, fmt.Errorf("store: db is nil")
	}
	if row.BotID == "" {
		return nil, fmt.Errorf("upsert worker dir: bot_id is required")
	}
	if row.WorkDir == "" {
		return nil, fmt.Errorf("upsert worker dir: work_dir is required")
	}
	if row.ID == "" {
		row.ID = newWorkerDirID()
	}
	// ON CONFLICT DO UPDATE 而非 DO NOTHING：目录已经按同一规则算出来了，
	// 允许它跟着配置漂移（比如 workers_root 换了位置），但要落库同步。
	// 唯一键上不冲突时就是插入。
	const q = `
		INSERT INTO worker_dirs (id, owner, bot_id, project_key, work_dir)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (owner, bot_id, project_key) DO UPDATE
			SET work_dir = EXCLUDED.work_dir
		RETURNING id, owner, bot_id, project_key, work_dir, created_at::text`
	var out WorkerDirRow
	err := db.QueryRowContext(ctx, q, row.ID, row.Owner, row.BotID, row.ProjectKey, row.WorkDir).
		Scan(&out.ID, &out.Owner, &out.BotID, &out.ProjectKey, &out.WorkDir, &out.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("upsert worker dir %s/%s: %w", row.BotID, row.ProjectKey, err)
	}
	return &out, nil
}

// GetWorkerDir 精确取一条 Worker 目录记录；不存在返回 (nil, nil)。
func GetWorkerDir(ctx context.Context, db *sql.DB, owner, botID, projectKey string) (*WorkerDirRow, error) {
	if db == nil {
		return nil, fmt.Errorf("store: db is nil")
	}
	const q = `
		SELECT id, owner, bot_id, project_key, work_dir, created_at::text
		FROM worker_dirs
		WHERE owner = $1 AND bot_id = $2 AND project_key = $3`
	var out WorkerDirRow
	err := db.QueryRowContext(ctx, q, owner, botID, projectKey).
		Scan(&out.ID, &out.Owner, &out.BotID, &out.ProjectKey, &out.WorkDir, &out.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get worker dir %s/%s: %w", botID, projectKey, err)
	}
	return &out, nil
}

// ListWorkerDirs 列一个 Worker（或 owner 下全部 Worker）的目录。
func ListWorkerDirs(ctx context.Context, db *sql.DB, owner, botID string) ([]WorkerDirRow, error) {
	if db == nil {
		return nil, fmt.Errorf("store: db is nil")
	}
	args := []any{owner}
	q := `SELECT id, owner, bot_id, project_key, work_dir, created_at::text
		FROM worker_dirs WHERE owner = $1`
	if botID != "" {
		args = append(args, botID)
		q += fmt.Sprintf(" AND bot_id = $%d", len(args))
	}
	q += " ORDER BY created_at DESC"
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list worker dirs: %w", err)
	}
	defer rows.Close()
	var out []WorkerDirRow
	for rows.Next() {
		var r WorkerDirRow
		if err := rows.Scan(&r.ID, &r.Owner, &r.BotID, &r.ProjectKey, &r.WorkDir, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan worker dir: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteWorkerDir 删一条记录（**不删目录**：目录里有用户产物，
// 物理删除只发生在用户显式删除会话时的七表级联，这里不碰）。
func DeleteWorkerDir(ctx context.Context, db *sql.DB, id string) error {
	if db == nil {
		return fmt.Errorf("store: db is nil")
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM worker_dirs WHERE id = $1`, id); err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) {
			return fmt.Errorf("delete worker dir %s: sqlstate %s: %w", id, pqErr.Code, err)
		}
		return fmt.Errorf("delete worker dir %s: %w", id, err)
	}
	return nil
}

// newWorkerDirID 生成 Worker 目录记录 ID（wd-<16 hex>）。
func newWorkerDirID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("wd-%d", time.Now().UnixNano())
	}
	return "wd-" + hex.EncodeToString(b[:])
}
