package store

// bots.go Bot 名册存储（SuperAgent 与 Bot 模式重构，migration 023）。
//
// 与 learned_skills 一样，运行时权威 DDL 在这里，migrations/023_bots.sql 供
// make migrate 与审计参照；两者必须保持一致（改一处忘另一处是老库升级的经典坑）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// BotRow bots 表一行。字段与 store 层一一对应，业务侧语义由 internal/bot.BotSpec 承载。
type BotRow struct {
	ID          string    `json:"id"`
	Owner       string    `json:"owner"`
	Name        string    `json:"name"`
	Avatar      string    `json:"avatar"`
	Persona     string    `json:"persona"`
	Description string    `json:"description"`
	RoleID      string    `json:"role_id"`
	CustomPost  string    `json:"custom_post"` // 原始 JSONB 文本，空串表示 NULL
	Tools       string    `json:"tools"`       // JSONB 数组文本
	ModelID     string    `json:"model_id"`
	Skills      string    `json:"skills"` // JSONB 数组文本
	MaxParallel int       `json:"max_parallel"`
	AskBudget   int       `json:"ask_budget"`
	Builtin     bool      `json:"builtin"`
	Enabled     bool      `json:"enabled"`
	Archived    bool      `json:"archived"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// EnsureBotsSchema 幂等建 bots 表（migration 023）。
func EnsureBotsSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("ensure bots schema: db is nil")
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS bots (
			id           TEXT PRIMARY KEY,
			owner        TEXT NOT NULL DEFAULT '',
			name         TEXT NOT NULL,
			avatar       TEXT NOT NULL DEFAULT '',
			persona      TEXT NOT NULL DEFAULT '',
			description  TEXT NOT NULL DEFAULT '',
			role_id      TEXT NOT NULL DEFAULT '',
			custom_post  JSONB,
			tools        JSONB NOT NULL DEFAULT '[]'::jsonb,
			model_id     TEXT NOT NULL DEFAULT '',
			skills       JSONB NOT NULL DEFAULT '[]'::jsonb,
			max_parallel INT NOT NULL DEFAULT 1,
			ask_budget   INT NOT NULL DEFAULT 3,
			builtin      BOOLEAN NOT NULL DEFAULT FALSE,
			enabled      BOOLEAN NOT NULL DEFAULT TRUE,
			archived     BOOLEAN NOT NULL DEFAULT FALSE,
			created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
		)`,
		// 老库补列：CREATE TABLE IF NOT EXISTS 对存量表是空操作，新增列必须显式 ADD。
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS custom_post JSONB`,
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS max_parallel INT NOT NULL DEFAULT 1`,
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS ask_budget INT NOT NULL DEFAULT 3`,
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS builtin BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS archived BOOLEAN NOT NULL DEFAULT FALSE`,
		`CREATE INDEX IF NOT EXISTS idx_bots_owner ON bots (owner) WHERE archived = FALSE`,
		`CREATE INDEX IF NOT EXISTS idx_bots_builtin ON bots (builtin) WHERE archived = FALSE`,
	}
	for i, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("ensure bots schema: stmt #%d: %w", i+1, err)
		}
	}
	return nil
}

// UpsertBot 写入或更新一行 Bot。archived 不参与更新（归档走 ArchiveBot）。
func UpsertBot(ctx context.Context, db *sql.DB, row BotRow) error {
	if db == nil {
		return fmt.Errorf("upsert bot: db is nil")
	}
	if row.ID == "" {
		return fmt.Errorf("upsert bot: id is required")
	}
	var customPost any
	if row.CustomPost != "" {
		customPost = row.CustomPost
	}
	_, err := db.ExecContext(ctx, `
INSERT INTO bots (id, owner, name, avatar, persona, description, role_id, custom_post,
                  tools, model_id, skills, max_parallel, ask_budget, builtin, enabled, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15, now())
ON CONFLICT (id) DO UPDATE SET
    owner        = EXCLUDED.owner,
    name         = EXCLUDED.name,
    avatar       = EXCLUDED.avatar,
    persona      = EXCLUDED.persona,
    description  = EXCLUDED.description,
    role_id      = EXCLUDED.role_id,
    custom_post  = EXCLUDED.custom_post,
    tools        = EXCLUDED.tools,
    model_id     = EXCLUDED.model_id,
    skills       = EXCLUDED.skills,
    max_parallel = EXCLUDED.max_parallel,
    ask_budget   = EXCLUDED.ask_budget,
    builtin      = EXCLUDED.builtin,
    enabled      = EXCLUDED.enabled,
    updated_at   = now()`,
		row.ID, row.Owner, row.Name, row.Avatar, row.Persona, row.Description, row.RoleID,
		customPost, defaultJSONArray(row.Tools), row.ModelID, defaultJSONArray(row.Skills),
		defaultInt(row.MaxParallel, 1), defaultInt(row.AskBudget, 3), row.Builtin, row.Enabled)
	if err != nil {
		return fmt.Errorf("upsert bot %s: %w", row.ID, err)
	}
	return nil
}

// GetBot 按 ID 取一行。found=false 表示不存在或已归档。
func GetBot(ctx context.Context, db *sql.DB, botID string) (*BotRow, bool, error) {
	if db == nil {
		return nil, false, fmt.Errorf("get bot: db is nil")
	}
	row := db.QueryRowContext(ctx, botSelectSQL+` WHERE id = $1 AND archived = FALSE`, botID)
	out, err := scanBotRow(row)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("get bot %s: %w", botID, err)
	}
	return out, true, nil
}

// ListBots 列出一个 owner 下的全部 Bot（含内置）。
func ListBots(ctx context.Context, db *sql.DB, owner string) ([]BotRow, error) {
	if db == nil {
		return nil, fmt.Errorf("list bots: db is nil")
	}
	rows, err := db.QueryContext(ctx, botSelectSQL+` WHERE archived = FALSE AND owner = $1
        ORDER BY builtin DESC, name ASC`, owner)
	if err != nil {
		return nil, fmt.Errorf("list bots: %w", err)
	}
	defer rows.Close()
	var out []BotRow
	for rows.Next() {
		r, err := scanBotRow(rows)
		if err != nil {
			return nil, fmt.Errorf("list bots: scan: %w", err)
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// ArchiveBot 软删除。内置 Bot 不允许物理删除，统一走归档（底账 append-only 纪律）。
func ArchiveBot(ctx context.Context, db *sql.DB, botID string) error {
	if db == nil {
		return fmt.Errorf("archive bot: db is nil")
	}
	res, err := db.ExecContext(ctx,
		`UPDATE bots SET archived = TRUE, enabled = FALSE, updated_at = now() WHERE id = $1 AND archived = FALSE`, botID)
	if err != nil {
		return fmt.Errorf("archive bot %s: %w", botID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("archive bot %s: not found", botID)
	}
	return nil
}

const botSelectSQL = `SELECT id, owner, name, avatar, persona, description, role_id,
       COALESCE(custom_post::text, ''), COALESCE(tools::text, '[]'), model_id,
       COALESCE(skills::text, '[]'), max_parallel, ask_budget, builtin, enabled, archived,
       created_at, updated_at
FROM bots`

func scanBotRow(s interface{ Scan(...any) error }) (*BotRow, error) {
	var r BotRow
	err := s.Scan(&r.ID, &r.Owner, &r.Name, &r.Avatar, &r.Persona, &r.Description, &r.RoleID,
		&r.CustomPost, &r.Tools, &r.ModelID, &r.Skills, &r.MaxParallel, &r.AskBudget,
		&r.Builtin, &r.Enabled, &r.Archived, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func defaultJSONArray(v string) string {
	if v == "" {
		return "[]"
	}
	var probe []any
	if err := json.Unmarshal([]byte(v), &probe); err != nil {
		return "[]"
	}
	return v
}

func defaultInt(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

// BotExists 行是否存在（**含已归档**）。
// 播种用：归档过的内置 Bot 不复活——用户删掉就是删掉，重启不该把它变回来。
func BotExists(ctx context.Context, db *sql.DB, botID string) (bool, error) {
	if db == nil {
		return false, fmt.Errorf("bot exists: db is nil")
	}
	var one int
	err := db.QueryRowContext(ctx, `SELECT 1 FROM bots WHERE id = $1`, botID).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("bot exists %s: %w", botID, err)
	}
	return true, nil
}

// InsertBotIfAbsent 仅当不存在时插入（ON CONFLICT DO NOTHING）。
// 返回是否真的插入了——并发播种时只有一个调用方能拿到 true。
func InsertBotIfAbsent(ctx context.Context, db *sql.DB, row BotRow) (bool, error) {
	if db == nil {
		return false, fmt.Errorf("insert bot: db is nil")
	}
	if row.ID == "" {
		return false, fmt.Errorf("insert bot: id is required")
	}
	var customPost any
	if row.CustomPost != "" {
		customPost = row.CustomPost
	}
	res, err := db.ExecContext(ctx, `
INSERT INTO bots (id, owner, name, avatar, persona, description, role_id, custom_post,
                  tools, model_id, skills, max_parallel, ask_budget, builtin, enabled)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
ON CONFLICT (id) DO NOTHING`,
		row.ID, row.Owner, row.Name, row.Avatar, row.Persona, row.Description, row.RoleID,
		customPost, defaultJSONArray(row.Tools), row.ModelID, defaultJSONArray(row.Skills),
		defaultInt(row.MaxParallel, 1), defaultInt(row.AskBudget, 3), row.Builtin, row.Enabled)
	if err != nil {
		return false, fmt.Errorf("insert bot %s: %w", row.ID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, nil
	}
	return n > 0, nil
}
