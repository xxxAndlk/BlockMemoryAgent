// bot_groups.go 群存储（SuperAgent 与 Bot 模式，migration 025）。
//
// **群是什么**（2026-12-02 用户定版）：群 = **项目边界**，不是通知渠道。
// Router 只能在群成员里挑 Worker，挑不到就说明"该拉人"，而不是偷偷跨界派工——
// 否则群退化成分类标签，形同虚设。这条是整张表的存在理由。
//
// 三个已定语义：
//  1. **同一 work_dir 允许多群**：普通索引而非唯一。同一项目同时开"需求/修 bug/
//     重构"三个群完全合理，强制复用（"有则复用"）会让上下文互相污染。建群时
//     只提示已有群（ListBotGroupsByWorkDir），不做拦截。
//  2. **群没有 work_dir 时禁止派工**：不自动 mkdir。自动建目录极易建到错地方
//     （一堆 `~/新项目1`），且 Router 零执行工具，它不该碰文件系统。
//  3. **踢人不物理删行**：left_at 置时间戳。IM 踢人后查不到历史是常态缺陷，
//     工单审计要对得上"这个 Bot 曾经在这个群干过"。
//
// 与 migrations/025_bot_groups.sql 必须保持一致（改一处忘另一处是老库升级经典坑）。
package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// BotGroupRow bot_groups 表一行。
type BotGroupRow struct {
	ID          string    `json:"id"`
	Owner       string    `json:"owner"`
	Name        string    `json:"name"`
	WorkDir     string    `json:"work_dir"`
	ProjectKey  string    `json:"project_key"`
	Description string    `json:"description"`
	RouterBotID string    `json:"router_bot_id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Archived    bool      `json:"archived"`
}

// BotGroupMemberRow bot_group_members 表一行（在线成员，left_at 为 NULL）。
type BotGroupMemberRow struct {
	GroupID    string    `json:"group_id"`
	BotID      string    `json:"bot_id"`
	Owner      string    `json:"owner"`
	MemberRole string    `json:"member_role"`
	JoinedAt   time.Time `json:"joined_at"`
}

// EnsureBotGroupSchema 建群两表 + 索引（幂等，启动时跑）。
func EnsureBotGroupSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("ensure bot group schema: db is nil")
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS bot_groups (
			id            TEXT PRIMARY KEY,
			owner         TEXT NOT NULL DEFAULT '',
			name          TEXT NOT NULL,
			work_dir      TEXT NOT NULL DEFAULT '',
			project_key   TEXT NOT NULL DEFAULT '',
			description   TEXT NOT NULL DEFAULT '',
			router_bot_id TEXT NOT NULL DEFAULT '',
			created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			archived      BOOLEAN NOT NULL DEFAULT FALSE
		)`,
		// work_dir 普通索引而非唯一：同目录允许多群（见文件头语义 1）。
		`CREATE INDEX IF NOT EXISTS idx_bot_groups_work_dir
			ON bot_groups (owner, work_dir) WHERE archived = FALSE`,
		`CREATE INDEX IF NOT EXISTS idx_bot_groups_owner
			ON bot_groups (owner) WHERE archived = FALSE`,
		`CREATE TABLE IF NOT EXISTS bot_group_members (
			group_id    TEXT NOT NULL,
			bot_id      TEXT NOT NULL,
			owner       TEXT NOT NULL DEFAULT '',
			member_role TEXT NOT NULL DEFAULT 'member',
			joined_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
			left_at     TIMESTAMPTZ,
			PRIMARY KEY (group_id, bot_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_bot_group_members_bot
			ON bot_group_members (bot_id) WHERE left_at IS NULL`,
	}
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("ensure bot group schema: %w", err)
		}
	}
	return nil
}

// InsertBotGroup 建群。同一 work_dir 允许多次插入（不做唯一校验）。
func InsertBotGroup(ctx context.Context, db *sql.DB, g BotGroupRow) error {
	if db == nil {
		return fmt.Errorf("insert bot group: db is nil")
	}
	if g.ID == "" || g.Name == "" {
		return fmt.Errorf("insert bot group: id and name required")
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO bot_groups (id, owner, name, work_dir, project_key, description, router_bot_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		g.ID, g.Owner, g.Name, g.WorkDir, g.ProjectKey, g.Description, g.RouterBotID)
	if err != nil {
		return fmt.Errorf("insert bot group %s: %w", g.ID, err)
	}
	return nil
}

// GetBotGroup 按 owner+ID 读一个群（owner 隔离，跨租户读不到）。
func GetBotGroup(ctx context.Context, db *sql.DB, owner, id string) (BotGroupRow, bool, error) {
	if db == nil {
		return BotGroupRow{}, false, fmt.Errorf("get bot group: db is nil")
	}
	var g BotGroupRow
	err := db.QueryRowContext(ctx, `
		SELECT id, owner, name, work_dir, project_key, description, router_bot_id,
		       created_at, updated_at, archived
		FROM bot_groups WHERE id = $1 AND owner = $2`, id, owner).Scan(
		&g.ID, &g.Owner, &g.Name, &g.WorkDir, &g.ProjectKey, &g.Description,
		&g.RouterBotID, &g.CreatedAt, &g.UpdatedAt, &g.Archived)
	if err == sql.ErrNoRows {
		return BotGroupRow{}, false, nil
	}
	if err != nil {
		return BotGroupRow{}, false, fmt.Errorf("get bot group %s: %w", id, err)
	}
	return g, true, nil
}

// ListBotGroups 列群。includeArchived=false 时排除归档（读侧默认口径）。
func ListBotGroups(ctx context.Context, db *sql.DB, owner string, includeArchived bool) ([]BotGroupRow, error) {
	if db == nil {
		return nil, fmt.Errorf("list bot groups: db is nil")
	}
	q := `SELECT id, owner, name, work_dir, project_key, description, router_bot_id,
	             created_at, updated_at, archived
	      FROM bot_groups WHERE owner = $1`
	if !includeArchived {
		q += ` AND archived = FALSE`
	}
	q += ` ORDER BY created_at DESC`
	rows, err := db.QueryContext(ctx, q, owner)
	if err != nil {
		return nil, fmt.Errorf("list bot groups: %w", err)
	}
	defer rows.Close()
	var out []BotGroupRow
	for rows.Next() {
		var g BotGroupRow
		if err := rows.Scan(&g.ID, &g.Owner, &g.Name, &g.WorkDir, &g.ProjectKey,
			&g.Description, &g.RouterBotID, &g.CreatedAt, &g.UpdatedAt, &g.Archived); err != nil {
			return nil, fmt.Errorf("list bot groups scan: %w", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ListBotGroupsByWorkDir 按工作目录反查群。
//
// 用途：建群时"提示已有群"（不做拦截——同目录多群是合法且常见的）。
func ListBotGroupsByWorkDir(ctx context.Context, db *sql.DB, owner, workDir string) ([]BotGroupRow, error) {
	if db == nil {
		return nil, fmt.Errorf("list bot groups by workdir: db is nil")
	}
	rows, err := db.QueryContext(ctx, `
		SELECT id, owner, name, work_dir, project_key, description, router_bot_id,
		       created_at, updated_at, archived
		FROM bot_groups
		WHERE owner = $1 AND work_dir = $2 AND archived = FALSE
		ORDER BY created_at DESC`, owner, workDir)
	if err != nil {
		return nil, fmt.Errorf("list bot groups by workdir: %w", err)
	}
	defer rows.Close()
	var out []BotGroupRow
	for rows.Next() {
		var g BotGroupRow
		if err := rows.Scan(&g.ID, &g.Owner, &g.Name, &g.WorkDir, &g.ProjectKey,
			&g.Description, &g.RouterBotID, &g.CreatedAt, &g.UpdatedAt, &g.Archived); err != nil {
			return nil, fmt.Errorf("list bot groups by workdir scan: %w", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// AddGroupMember 拉 Bot 进群（幂等：重复拉不报错、不产生第二行）。
//
// 曾是成员（left_at 非空）时**复用同一行**并把 left_at 清空——保留 joined_at 之外的
// 干净状态，避免"同一 Bot 在群里出现多条历史行"让成员列表难以判断。
func AddGroupMember(ctx context.Context, db *sql.DB, groupID, botID, owner, role string) error {
	if db == nil {
		return fmt.Errorf("add group member: db is nil")
	}
	if groupID == "" || botID == "" {
		return fmt.Errorf("add group member: group_id and bot_id required")
	}
	if role == "" {
		role = "member"
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO bot_group_members (group_id, bot_id, owner, member_role)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (group_id, bot_id) DO UPDATE
		SET left_at = NULL, member_role = EXCLUDED.member_role, owner = EXCLUDED.owner`,
		groupID, botID, owner, role)
	if err != nil {
		return fmt.Errorf("add group member %s/%s: %w", groupID, botID, err)
	}
	return nil
}

// RemoveGroupMember 踢 Bot 出群：**只标 left_at，不物理删行**（语义 3）。
//
// 注意：踢人**不影响该 Bot 已认领的工单**——那些工单继续跑完，结果照样回投群。
// 踢人只决定"以后还能不能派给它"（用户 2026-12-02 已定）。
func RemoveGroupMember(ctx context.Context, db *sql.DB, groupID, botID string) error {
	if db == nil {
		return fmt.Errorf("remove group member: db is nil")
	}
	_, err := db.ExecContext(ctx, `
		UPDATE bot_group_members SET left_at = now()
		WHERE group_id = $1 AND bot_id = $2 AND left_at IS NULL`, groupID, botID)
	if err != nil {
		return fmt.Errorf("remove group member %s/%s: %w", groupID, botID, err)
	}
	return nil
}

// ListGroupMembers 列群的在线成员（left_at IS NULL）。
func ListGroupMembers(ctx context.Context, db *sql.DB, groupID string) ([]BotGroupMemberRow, error) {
	if db == nil {
		return nil, fmt.Errorf("list group members: db is nil")
	}
	rows, err := db.QueryContext(ctx, `
		SELECT group_id, bot_id, owner, member_role, joined_at
		FROM bot_group_members
		WHERE group_id = $1 AND left_at IS NULL
		ORDER BY joined_at`, groupID)
	if err != nil {
		return nil, fmt.Errorf("list group members: %w", err)
	}
	defer rows.Close()
	var out []BotGroupMemberRow
	for rows.Next() {
		var m BotGroupMemberRow
		if err := rows.Scan(&m.GroupID, &m.BotID, &m.Owner, &m.MemberRole, &m.JoinedAt); err != nil {
			return nil, fmt.Errorf("list group members scan: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// IsGroupMember 判断 Bot 是否在群（派工前的边界校验）。
//
// **这是群成不成立的关键闸门**：Router 说"这活给 code_assistant"时，必须先用它
// 校验；群外成员一律拒绝派工，回"该拉人"。少了这一句，群就只是分类标签。
func IsGroupMember(ctx context.Context, db *sql.DB, groupID, botID string) (bool, error) {
	if db == nil {
		return false, fmt.Errorf("is group member: db is nil")
	}
	var exists bool
	err := db.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM bot_group_members
			WHERE group_id = $1 AND bot_id = $2 AND left_at IS NULL
		)`, groupID, botID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("is group member %s/%s: %w", groupID, botID, err)
	}
	return exists, nil
}

// ArchiveBotGroup 归档群（软删除）。群比会话长命，删会话不连带删群。
func ArchiveBotGroup(ctx context.Context, db *sql.DB, owner, id string) error {
	if db == nil {
		return fmt.Errorf("archive bot group: db is nil")
	}
	_, err := db.ExecContext(ctx, `
		UPDATE bot_groups SET archived = TRUE, updated_at = now()
		WHERE id = $1 AND owner = $2`, id, owner)
	if err != nil {
		return fmt.Errorf("archive bot group %s: %w", id, err)
	}
	return nil
}

// SetGroupRouter 指定群的 Router Bot（一个群一个总管）。
func SetGroupRouter(ctx context.Context, db *sql.DB, owner, groupID, botID string) error {
	if db == nil {
		return fmt.Errorf("set group router: db is nil")
	}
	_, err := db.ExecContext(ctx, `
		UPDATE bot_groups SET router_bot_id = $3, updated_at = now()
		WHERE id = $1 AND owner = $2`, groupID, owner, botID)
	if err != nil {
		return fmt.Errorf("set group router %s: %w", groupID, err)
	}
	return nil
}

// BotGroupPatch 改群的可选字段（nil=不改）。
//
// **列名硬编码在 SQL 里**，不接受调用方传列名——工单那边用列白名单是因为字段来自
// 模型；这里字段来自 HTTP 请求体，同样不能让外部决定 UPDATE 的列。
type BotGroupPatch struct {
	Name        *string
	WorkDir     *string
	ProjectKey  *string
	Description *string
}

// UpdateBotGroup 按 patch 改群（nil 字段不动）。
func UpdateBotGroup(ctx context.Context, db *sql.DB, owner, id string, patch BotGroupPatch) error {
	if db == nil {
		return fmt.Errorf("update bot group: db is nil")
	}
	sets := []string{"updated_at = now()"}
	args := []any{}
	n := 1
	add := func(col string, v any) {
		sets = append(sets, fmt.Sprintf("%s = $%d", col, n))
		args = append(args, v)
		n++
	}
	if patch.Name != nil {
		add("name", *patch.Name)
	}
	if patch.WorkDir != nil {
		add("work_dir", *patch.WorkDir)
	}
	if patch.ProjectKey != nil {
		add("project_key", *patch.ProjectKey)
	}
	if patch.Description != nil {
		add("description", *patch.Description)
	}
	args = append(args, id, owner)
	q := fmt.Sprintf("UPDATE bot_groups SET %s WHERE id = $%d AND owner = $%d",
		strings.Join(sets, ", "), n, n+1)
	if _, err := db.ExecContext(ctx, q, args...); err != nil {
		return fmt.Errorf("update bot group %s: %w", id, err)
	}
	return nil
}

// GetBotGroupByID 按 id 取群（自动命名用：群 id 全局唯一，不需要 owner）。
func GetBotGroupByID(ctx context.Context, db *sql.DB, id string) (BotGroupRow, bool, error) {
	if db == nil {
		return BotGroupRow{}, false, fmt.Errorf("get bot group: db is nil")
	}
	var g BotGroupRow
	err := db.QueryRowContext(ctx, `
		SELECT id, owner, name, work_dir, project_key, description, router_bot_id,
		       created_at, updated_at, archived
		  FROM bot_groups WHERE id = $1`, id).
		Scan(&g.ID, &g.Owner, &g.Name, &g.WorkDir, &g.ProjectKey, &g.Description,
			&g.RouterBotID, &g.CreatedAt, &g.UpdatedAt, &g.Archived)
	if err == sql.ErrNoRows {
		return BotGroupRow{}, false, nil
	}
	if err != nil {
		return BotGroupRow{}, false, fmt.Errorf("get bot group %s: %w", id, err)
	}
	return g, true, nil
}

// RenameBotGroupByID 按 id 改名（轻量模型自动命名落库；群 id 唯一，不需要 owner）。
// 只动 name 与 updated_at，其他列一概不碰。
func RenameBotGroupByID(ctx context.Context, db *sql.DB, id, name string) error {
	if db == nil {
		return fmt.Errorf("rename bot group: db is nil")
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE bot_groups SET name = $1, updated_at = now() WHERE id = $2`, name, id); err != nil {
		return fmt.Errorf("rename bot group %s: %w", id, err)
	}
	return nil
}

// ProjectKeyForDir 由工作目录推导项目键。
//
// **必须与 NormalizeProjectKey 同口径**（转斜杠、统一小写、去尾斜杠）：
// project_key 是记忆与决策账本的作用域键，建群用它造键、查记忆用
// NormalizeProjectKey 造键。两边不一致就是"同一仓库记两套记忆"——
// 记忆写进去了却查不到，症状极隐蔽。
//
// 简化点（后续计划批次 G 按附录 C.3 重做）：只认 .git **目录**，
// linked worktree 的 .git 是文件，目前会回落到 worktree 目录本身而不是主仓库。
//
// **项目 = git 仓库**（用户 2026-12-01 D4）：从目录向上找 .git，命中就用仓库根
// 的绝对路径当键；找不到就当独立目录用自身路径。键只用于记忆/经验归档的分组，
// 不做唯一性约束——同一个键下允许有多个群（同目录多群）。
func ProjectKeyForDir(dir string) string {
	d := strings.TrimSpace(dir)
	if d == "" {
		return ""
	}
	if abs, err := filepath.Abs(d); err == nil {
		d = abs
	}
	// .git 可以是目录（普通仓库），也可以是文件（worktree / submodule）。
	// 旧实现只认目录，worktree 里的项目会一路爬到文件系统根，把整个盘当成
	// 一个"项目"——同一块盘上所有项目共享一个记忆作用域，这正是用户报的
	// "换项目还在引用上一个项目的经验"。文件形态一律按仓库根处理。
	cur := d
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return NormalizeProjectKey(cur)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return NormalizeProjectKey(d)
}
