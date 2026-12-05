package store

// bots.go Bot 名册存储（SuperAgent 与 Bot 模式重构，migration 023 / 027）。
//
// 与 learned_skills 一样，运行时权威 DDL 在这里，migrations/023_bots.sql 与
// 027_bot_duties.sql 供 make migrate 与审计参照；两者必须保持一致
// （改一处忘另一处是老库升级的经典坑）。
//
// 2026-12-02（D27）：Bot = domain 类型 + 一份给定的职责。role_id / custom_post 两列退役
// ——留在表里只为与 023 的建表语句一致，本文件不读不写，老行上的值留作历史。
// 新增 duties / thinking / temperature / wall_clock_min。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// BotRow bots 表一行。字段与 store 层一一对应，业务侧语义由 internal/bot.BotSpec 承载。
type BotRow struct {
	ID           string    `json:"id"`
	Owner        string    `json:"owner"`
	Name         string    `json:"name"`
	Avatar       string    `json:"avatar"`
	Persona      string    `json:"persona"`
	Duties       string    `json:"duties"`
	Description  string    `json:"description"`
	Tools        string    `json:"tools"`  // JSONB 数组文本
	Skills       string    `json:"skills"` // JSONB 数组文本
	ModelID      string    `json:"model_id"`
	Thinking     string    `json:"thinking"`
	Temperature  float64   `json:"temperature"`
	WallClockMin int       `json:"wall_clock_min"`
	MaxParallel  int       `json:"max_parallel"`
	AskBudget    int       `json:"ask_budget"`
	Builtin      bool      `json:"builtin"`
	Enabled      bool      `json:"enabled"`
	Archived     bool      `json:"archived"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// EnsureBotsSchema 幂等建 bots 表（migration 023 + 027）。
func EnsureBotsSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("ensure bots schema: db is nil")
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS bots (
			id            TEXT PRIMARY KEY,
			owner         TEXT NOT NULL DEFAULT '',
			name          TEXT NOT NULL,
			avatar        TEXT NOT NULL DEFAULT '',
			persona       TEXT NOT NULL DEFAULT '',
			description   TEXT NOT NULL DEFAULT '',
			role_id       TEXT NOT NULL DEFAULT '',
			custom_post   JSONB,
			tools         JSONB NOT NULL DEFAULT '[]'::jsonb,
			model_id      TEXT NOT NULL DEFAULT '',
			skills        JSONB NOT NULL DEFAULT '[]'::jsonb,
			max_parallel  INT NOT NULL DEFAULT 1,
			ask_budget    INT NOT NULL DEFAULT 3,
			builtin       BOOLEAN NOT NULL DEFAULT FALSE,
			enabled       BOOLEAN NOT NULL DEFAULT TRUE,
			archived      BOOLEAN NOT NULL DEFAULT FALSE,
			created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			duties        TEXT NOT NULL DEFAULT '',
			thinking      TEXT NOT NULL DEFAULT '',
			temperature   REAL NOT NULL DEFAULT 0,
			wall_clock_min INT NOT NULL DEFAULT 0
		)`,
		// 老库补列：CREATE TABLE IF NOT EXISTS 对存量表是空操作，新增列必须显式 ADD。
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS custom_post JSONB`,
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS max_parallel INT NOT NULL DEFAULT 1`,
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS ask_budget INT NOT NULL DEFAULT 3`,
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS builtin BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS archived BOOLEAN NOT NULL DEFAULT FALSE`,
		// 027：职责 / 思考强度 / 温度 / 时限
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS duties TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS thinking TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS temperature REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE bots ADD COLUMN IF NOT EXISTS wall_clock_min INT NOT NULL DEFAULT 0`,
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

// botInsertColumns 写入用列清单（UpsertBot 与 InsertBotIfAbsent 共用，防两处漂移）。
// 不含 role_id / custom_post：退役列，插入时走默认值，更新时不碰。
const (
	botInsertColumns = `id, owner, name, avatar, persona, duties, description,
                    tools, skills, model_id, thinking, temperature, wall_clock_min,
                    max_parallel, ask_budget, builtin, enabled`
	botInsertArgs = `$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17`
)

// botWriteArgs 行 → 写参数（与 botInsertColumns 一一对应）。
func botWriteArgs(r BotRow) []any {
	return []any{
		r.ID, r.Owner, r.Name, r.Avatar, r.Persona, r.Duties, r.Description,
		defaultJSONArray(r.Tools), defaultJSONArray(r.Skills), r.ModelID, r.Thinking,
		r.Temperature, defaultWallClock(r.WallClockMin),
		defaultInt(r.MaxParallel, 1), defaultInt(r.AskBudget, 3), r.Builtin, r.Enabled,
	}
}

// UpsertBot 写入或更新一行 Bot。archived 不参与更新（归档走 ArchiveBot）。
func UpsertBot(ctx context.Context, db *sql.DB, row BotRow) error {
	if db == nil {
		return fmt.Errorf("upsert bot: db is nil")
	}
	if row.ID == "" {
		return fmt.Errorf("upsert bot: id is required")
	}
	_, err := db.ExecContext(ctx, `
	INSERT INTO bots (`+botInsertColumns+`, updated_at)
	VALUES (`+botInsertArgs+`, now())
	ON CONFLICT (id) DO UPDATE SET
		owner          = EXCLUDED.owner,
		name           = EXCLUDED.name,
		avatar         = EXCLUDED.avatar,
		persona        = EXCLUDED.persona,
		duties         = EXCLUDED.duties,
		description    = EXCLUDED.description,
		tools          = EXCLUDED.tools,
		skills         = EXCLUDED.skills,
		model_id       = EXCLUDED.model_id,
		thinking       = EXCLUDED.thinking,
		temperature    = EXCLUDED.temperature,
		wall_clock_min = EXCLUDED.wall_clock_min,
		max_parallel   = EXCLUDED.max_parallel,
		ask_budget     = EXCLUDED.ask_budget,
		builtin        = EXCLUDED.builtin,
		enabled        = EXCLUDED.enabled,
		updated_at     = now()`, botWriteArgs(row)...)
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

// BotMaxParallel 取某 Bot 的并发上限（bots.max_parallel）。
// found=false 时不判（Bot 未接线/已归档/内置不存在）：并发门禁只对真库里的 Bot 生效，
// 不能让“查不到这一行”变成拒绝派工的理由。0 未归一化，由调用方按 EffectiveMaxParallel 语义处理。
func BotMaxParallel(ctx context.Context, db *sql.DB, botID string) (max int, found bool, err error) {
	if db == nil {
		return 0, false, fmt.Errorf("bot max parallel: db is nil")
	}
	err = db.QueryRowContext(ctx, `SELECT max_parallel FROM bots WHERE id = $1 AND archived = FALSE`, botID).Scan(&max)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("bot max parallel %s: %w", botID, err)
	}
	return max, true, nil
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

const botSelectSQL = `SELECT id, owner, name, avatar, persona, duties, description,
       COALESCE(tools::text, '[]'), COALESCE(skills::text, '[]'), model_id, thinking,
       temperature, wall_clock_min, max_parallel, ask_budget, builtin, enabled, archived,
       created_at, updated_at
FROM bots`

func scanBotRow(s interface{ Scan(...any) error }) (*BotRow, error) {
	var r BotRow
	err := s.Scan(&r.ID, &r.Owner, &r.Name, &r.Avatar, &r.Persona, &r.Duties, &r.Description,
		&r.Tools, &r.Skills, &r.ModelID, &r.Thinking, &r.Temperature, &r.WallClockMin,
		&r.MaxParallel, &r.AskBudget, &r.Builtin, &r.Enabled, &r.Archived, &r.CreatedAt, &r.UpdatedAt)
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

// isEmptyJSONArray JSONB 数组文本是否为空（NULL、空串、[]、null 都算空）。
func isEmptyJSONArray(v string) bool {
	switch strings.TrimSpace(v) {
	case "", "[]", "null":
		return true
	}
	return false
}

func defaultInt(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

// defaultWallClock 时限 0 是合法值（= 用全局默认），不能走 defaultInt。
func defaultWallClock(v int) int {
	if v < 0 {
		return 0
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
	res, err := db.ExecContext(ctx, `
	INSERT INTO bots (`+botInsertColumns+`)
	VALUES (`+botInsertArgs+`)
	ON CONFLICT (id) DO NOTHING`, botWriteArgs(row)...)
	if err != nil {
		return false, fmt.Errorf("insert bot %s: %w", row.ID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, nil
	}
	return n > 0, nil
}

// botGap 一个可补的空字段：库里怎么算空、补什么值、SQL 里怎么守卫。
//
// 守卫一律写在 SQL 的 CASE WHEN 里（而不是「先读再写」）——读与写之间有人改了配置
// 也不会被覆盖，「只补缺不覆盖」不靠时序碰运气。
type botGap struct {
	field string
	// value 取补入的值；返回 nil 表示这次没给，跳过。
	value func(fill BotRow) any
	// empty 库里这一格是否为空（为空才补）。
	empty func(r BotRow) bool
	// set 返回赋值表达式，n 是本字段参数在 args 里的序号。
	set func(n int) string
	// followsModel 模型相关的字段：只在行上从没有过自己的模型时才跟着补。
	followsModel bool
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

var botGapFields = []botGap{
	{field: "duties",
		value: func(f BotRow) any { return textArg(f.Duties) },
		empty: func(r BotRow) bool { return blank(r.Duties) },
		set: func(n int) string {
			return fmt.Sprintf("duties = CASE WHEN btrim(COALESCE(duties,'')) = '' THEN $%d ELSE duties END", n)
		}},
	{field: "tools",
		value: func(f BotRow) any {
			if isEmptyJSONArray(f.Tools) {
				return nil
			}
			return defaultJSONArray(f.Tools)
		},
		empty: func(r BotRow) bool { return isEmptyJSONArray(r.Tools) },
		set: func(n int) string {
			return fmt.Sprintf("tools = CASE WHEN COALESCE(tools::text,'') IN ('', '[]') THEN $%d::jsonb ELSE tools END", n)
		}},
	{field: "model_id",
		value: func(f BotRow) any { return textArg(f.ModelID) },
		empty: func(r BotRow) bool { return blank(r.ModelID) },
		set: func(n int) string {
			return fmt.Sprintf("model_id = CASE WHEN btrim(COALESCE(model_id,'')) = '' THEN $%d ELSE model_id END", n)
		}},
	{field: "thinking", followsModel: true,
		value: func(f BotRow) any { return textArg(f.Thinking) },
		empty: func(r BotRow) bool { return blank(r.Thinking) },
		set: func(n int) string {
			return fmt.Sprintf("thinking = CASE WHEN btrim(COALESCE(thinking,'')) = '' THEN $%d ELSE thinking END", n)
		}},
	{field: "temperature", followsModel: true,
		value: func(f BotRow) any {
			if f.Temperature == 0 {
				return nil
			}
			return f.Temperature
		},
		empty: func(r BotRow) bool { return r.Temperature == 0 },
		set: func(n int) string {
			return fmt.Sprintf("temperature = CASE WHEN temperature = 0 THEN $%d ELSE temperature END", n)
		}},
	{field: "wall_clock_min", followsModel: true,
		value: func(f BotRow) any {
			if f.WallClockMin <= 0 {
				return nil
			}
			return f.WallClockMin
		},
		empty: func(r BotRow) bool { return r.WallClockMin == 0 },
		set: func(n int) string {
			return fmt.Sprintf("wall_clock_min = CASE WHEN wall_clock_min = 0 THEN $%d ELSE wall_clock_min END", n)
		}},
}

// textArg 空白串当「没给」。
func textArg(s string) any {
	if blank(s) {
		return nil
	}
	return s
}

// FillBotGaps 给已存在的 Bot 行补空字段（预置 Bot 播种用，「只补缺不覆盖」）。
//
// 2026-12-02 之前播种的内置行只有 role_id：职责、工具面、模型那几列当时还不存在，
// 补齐之后它们才是能干活的 Bot。逐字段「库里为空才补」；模型相关的字段
// （思考强度 / 温度 / 时限）只在行上从没有过自己的模型时才跟着补，用户设过模型就不动。
//
// 返回本次补了哪些字段（按补之前的库值判断）；无需补时返回空切片。
func FillBotGaps(ctx context.Context, db *sql.DB, fill BotRow) ([]string, error) {
	if db == nil {
		return nil, fmt.Errorf("fill bot gaps: db is nil")
	}
	if fill.ID == "" {
		return nil, fmt.Errorf("fill bot gaps: id is required")
	}
	before, found, err := GetBot(ctx, db, fill.ID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("fill bot gaps: bot %s not found or archived", fill.ID)
	}
	modelUnset := blank(before.ModelID) && !blank(fill.ModelID)
	var sets, filled []string
	args := []any{fill.ID}
	for _, g := range botGapFields {
		val := g.value(fill)
		if val == nil || !g.empty(*before) || (g.followsModel && !modelUnset) {
			continue
		}
		args = append(args, val)
		sets = append(sets, g.set(len(args)))
		filled = append(filled, g.field)
	}
	if len(sets) == 0 {
		return nil, nil
	}
	if _, err := db.ExecContext(ctx, `UPDATE bots SET `+strings.Join(sets, ", ")+`, updated_at = now()
		WHERE id = $1 AND archived = FALSE`, args...); err != nil {
		return nil, fmt.Errorf("fill bot gaps %s: %w", fill.ID, err)
	}
	return filled, nil
}

// BackfillLegacyCustomPosts 旧格式的自定义岗位行（custom_post 非空）补上职责：
// 取 custom_post.prompt，没有就取 title。幂等；返回补了几行。
func BackfillLegacyCustomPosts(ctx context.Context, db *sql.DB) (int64, error) {
	if db == nil {
		return 0, fmt.Errorf("backfill custom posts: db is nil")
	}
	res, err := db.ExecContext(ctx, `
	UPDATE bots SET duties = COALESCE(NULLIF(custom_post->>'prompt',''), custom_post->>'title', duties),
		updated_at = now()
	WHERE custom_post IS NOT NULL AND btrim(COALESCE(duties,'')) = '' AND archived = FALSE`)
	if err != nil {
		return 0, fmt.Errorf("backfill custom posts: %w", err)
	}
	return res.RowsAffected()
}

// BotSpecToRow 把运行时的 BotSpec 落成持久化行（写库前调用）。
//
// 为什么放在 store 包而不是 server：superagent 的 create_worker 也要写 Bot，
// 而它不能 import server（依赖方向：control 面 → store，不经过适配层）。
// 两处共用同一份转换，避免 tools/skills 的 JSON 序列化规则在两处漂移。
func BotSpecToRow(s BotSpecInput) BotRow {
	toolsJSON, _ := json.Marshal(orEmptyStrings(s.Tools))
	skillsJSON, _ := json.Marshal(orEmptyStrings(s.Skills))
	return BotRow{
		ID:           s.ID,
		Owner:        s.Owner,
		Name:         s.Name,
		Avatar:       s.Avatar,
		Persona:      s.Persona,
		Duties:       s.Duties,
		Description:  s.Description,
		Tools:        string(toolsJSON),
		ModelID:      s.ModelID,
		Skills:       string(skillsJSON),
		Thinking:     s.Thinking,
		Temperature:  s.Temperature,
		WallClockMin: s.WallClockMin,
		MaxParallel:  s.MaxParallel,
		AskBudget:    s.AskBudget,
		Builtin:      s.Builtin,
		Enabled:      s.Enabled,
	}
}

// BotSpecInput BotSpec 的字段镜像（store 不 import bot 包：bot 依赖 store 的接口
// 在 roster 里，反向 import 会成环）。字段一一对应，由调用方填。
type BotSpecInput struct {
	ID           string
	Owner        string
	Name         string
	Avatar       string
	Persona      string
	Duties       string
	Description  string
	Tools        []string
	Skills       []string
	ModelID      string
	Thinking     string
	Temperature  float64
	WallClockMin int
	MaxParallel  int
	AskBudget    int
	Builtin      bool
	Enabled      bool
}

// orEmptyStrings nil 切片 → 空切片（JSON 序列化出 [] 而不是 null）。
func orEmptyStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}
