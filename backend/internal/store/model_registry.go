package store

// 模型注册表数据库存储（2026-12-20）。
//
// 背景：models.json 时代模型条目、角色主模型绑定、备胎链一起躺在安装目录里，
// 换目录/多实例/容器都会分叉，且文件里是明文 Key。改为 PostgreSQL 后：
//   - 模型条目、角色绑定、备胎链由一个事务内的快照替换，不存在半写状态；
//   - 管理员/后续多租户都能按 owner 隔离（当前单租户 owner 为空串）；
//   - 页面新增/编辑/删除即时落库，不再需要 mtime 热更新。
//
// 表结构（migration 033，运行时 EnsureModelRegistrySchema 幂等建表）：
//   model_entries         模型条目（owner + model_id 唯一）
//   model_role_bindings   角色绑定（owner + role_id 唯一，含 fallback JSONB）
//   model_registry_meta   一次性迁移标记（legacy_imported）
//
// 与 models.json 的关系：只在新库首次启动时**导入一次**（见 bootstrap 的
// importLegacyModelsRegistry），之后文件不再参与读写；保留文件只为不删用户数据。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// EnsureModelRegistrySchema 幂等建模型注册表三张表 + 索引（migration 033）。
func EnsureModelRegistrySchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("ensure model registry schema: db is nil")
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS model_entries (
			owner             TEXT NOT NULL DEFAULT '',
			model_id          TEXT NOT NULL,
			name              TEXT NOT NULL DEFAULT '',
			provider          TEXT NOT NULL,
			model             TEXT NOT NULL,
			api_key           TEXT NOT NULL DEFAULT '',
			base_url          TEXT NOT NULL DEFAULT '',
			context_window    INT NOT NULL DEFAULT 0,
			max_output_tokens INT NOT NULL DEFAULT 0,
			description       TEXT NOT NULL DEFAULT '',
			selectable_roles  JSONB NOT NULL DEFAULT '[]'::jsonb,
			thinking_levels   JSONB NOT NULL DEFAULT '[]'::jsonb,
			created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (owner, model_id)
		)`,
		`CREATE TABLE IF NOT EXISTS model_role_bindings (
			owner      TEXT NOT NULL DEFAULT '',
			role_id    TEXT NOT NULL,
			model_id   TEXT NOT NULL,
			thinking   TEXT NOT NULL DEFAULT '',
			fallback   JSONB NOT NULL DEFAULT '[]'::jsonb,
			applied_at TIMESTAMPTZ,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (owner, role_id)
		)`,
		`CREATE TABLE IF NOT EXISTS model_registry_meta (
			owner      TEXT NOT NULL DEFAULT '',
			key        TEXT NOT NULL,
			value      TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (owner, key)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_model_entries_owner ON model_entries (owner)`,
		`CREATE INDEX IF NOT EXISTS idx_model_role_bindings_owner ON model_role_bindings (owner)`,
	}
	for i, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("ensure model registry schema: stmt #%d: %w", i+1, err)
		}
	}
	return nil
}

// ModelRegistryStore 是 config.RegistryBackend 的 PostgreSQL 实现。
// 单进程内 RegistryStore 持有内存快照；本类型只负责加载/整份落库。
type ModelRegistryStore struct {
	db    *sql.DB
	owner string
}

// NewModelRegistryStore 构造数据库注册表后端；owner 为空串表示单租户全局。
func NewModelRegistryStore(db *sql.DB, owner string) *ModelRegistryStore {
	return &ModelRegistryStore{db: db, owner: owner}
}

// Owner 返回当前后端使用的归属键（日志/排障用）。
func (s *ModelRegistryStore) Owner() string { return s.owner }

// timeoutContext 给存储操作加超时，避免 DB 卡住模型页请求。
func (s *ModelRegistryStore) timeoutContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Second)
}

// Load 读取该 owner 的全部模型条目与角色绑定。
func (s *ModelRegistryStore) Load() (*config.ModelsRegistryFile, error) {
	if s.db == nil {
		return nil, fmt.Errorf("model registry: db is nil")
	}
	ctx, cancel := s.timeoutContext()
	defer cancel()
	file := &config.ModelsRegistryFile{
		Models:       []types.ModelEntry{},
		RoleBindings: map[string]config.RoleBinding{},
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT model_id, name, provider, model, api_key, base_url,
		       context_window, max_output_tokens, description,
		       selectable_roles, thinking_levels
		FROM model_entries WHERE owner = $1 ORDER BY model_id`, s.owner)
	if err != nil {
		return nil, fmt.Errorf("load model entries: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var e types.ModelEntry
		var selectable, thinking []byte
		if err := rows.Scan(&e.ID, &e.Name, &e.Provider, &e.Model, &e.APIKey, &e.BaseURL,
			&e.ContextWindow, &e.MaxOutputTokens, &e.Description, &selectable, &thinking); err != nil {
			return nil, fmt.Errorf("scan model entry: %w", err)
		}
		if len(selectable) > 0 {
			if err := json.Unmarshal(selectable, &e.SelectableRoles); err != nil {
				return nil, fmt.Errorf("decode selectable_roles for %q: %w", e.ID, err)
			}
		}
		if len(thinking) > 0 {
			if err := json.Unmarshal(thinking, &e.ThinkingLevels); err != nil {
				return nil, fmt.Errorf("decode thinking_levels for %q: %w", e.ID, err)
			}
		}
		file.Models = append(file.Models, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate model entries: %w", err)
	}

	brows, err := s.db.QueryContext(ctx, `
		SELECT role_id, model_id, thinking, fallback, applied_at
		FROM model_role_bindings WHERE owner = $1 ORDER BY role_id`, s.owner)
	if err != nil {
		return nil, fmt.Errorf("load model role bindings: %w", err)
	}
	defer brows.Close()
	for brows.Next() {
		var roleID string
		var b config.RoleBinding
		var fallback []byte
		var applied sql.NullTime
		if err := brows.Scan(&roleID, &b.ModelID, &b.Thinking, &fallback, &applied); err != nil {
			return nil, fmt.Errorf("scan model role binding: %w", err)
		}
		if len(fallback) > 0 {
			if err := json.Unmarshal(fallback, &b.Fallback); err != nil {
				return nil, fmt.Errorf("decode fallback for %q: %w", roleID, err)
			}
		}
		if applied.Valid {
			t := applied.Time
			b.AppliedAt = &t
		}
		file.RoleBindings[roleID] = b
	}
	if err := brows.Err(); err != nil {
		return nil, fmt.Errorf("iterate model role bindings: %w", err)
	}
	if err := file.Validate(); err != nil {
		return nil, fmt.Errorf("invalid model registry in database: %w", err)
	}
	return file, nil
}

// Save 在一个事务内替换该 owner 的完整快照。
//
// 模型数量是个位数，整份替换换来的原子性与“删掉的条目不会残留”比逐行 upsert 更值。
func (s *ModelRegistryStore) Save(file *config.ModelsRegistryFile) error {
	if s.db == nil {
		return fmt.Errorf("model registry: db is nil")
	}
	if file == nil {
		file = &config.ModelsRegistryFile{}
	}
	if err := file.Validate(); err != nil {
		return fmt.Errorf("invalid model registry, not saved: %w", err)
	}
	ctx, cancel := s.timeoutContext()
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin model registry tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // commit 成功后回滚是 no-op

	if _, err := tx.ExecContext(ctx, `DELETE FROM model_entries WHERE owner = $1`, s.owner); err != nil {
		return fmt.Errorf("clear model entries: %w", err)
	}
	for _, e := range file.Models {
		selectable, err := json.Marshal(nonNilStrings(e.SelectableRoles))
		if err != nil {
			return fmt.Errorf("encode selectable_roles for %q: %w", e.ID, err)
		}
		thinking, err := json.Marshal(nonNilStrings(e.ThinkingLevels))
		if err != nil {
			return fmt.Errorf("encode thinking_levels for %q: %w", e.ID, err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO model_entries
				(owner, model_id, name, provider, model, api_key, base_url,
				 context_window, max_output_tokens, description, selectable_roles, thinking_levels)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
			s.owner, e.ID, e.Name, e.Provider, e.Model, e.APIKey, e.BaseURL,
			e.ContextWindow, e.MaxOutputTokens, e.Description, string(selectable), string(thinking)); err != nil {
			return fmt.Errorf("insert model entry %q: %w", e.ID, err)
		}
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM model_role_bindings WHERE owner = $1`, s.owner); err != nil {
		return fmt.Errorf("clear model role bindings: %w", err)
	}
	for roleID, b := range file.RoleBindings {
		fallback, err := json.Marshal(nonNilStrings(b.Fallback))
		if err != nil {
			return fmt.Errorf("encode fallback for %q: %w", roleID, err)
		}
		var applied any
		if b.AppliedAt != nil {
			applied = *b.AppliedAt
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO model_role_bindings (owner, role_id, model_id, thinking, fallback, applied_at)
			VALUES ($1,$2,$3,$4,$5,$6)`,
			s.owner, roleID, b.ModelID, b.Thinking, string(fallback), applied); err != nil {
			return fmt.Errorf("insert model role binding %q: %w", roleID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit model registry: %w", err)
	}
	return nil
}

// Reload 数据库后端没有外部写者（单服务进程），无需轮询。
func (s *ModelRegistryStore) Reload() (bool, error) { return false, nil }

// Count 返回该 owner 下的模型条目 + 角色绑定行数（判断是否空库，供一次性导入）。
func (s *ModelRegistryStore) Count() (int, error) {
	if s.db == nil {
		return 0, fmt.Errorf("model registry: db is nil")
	}
	ctx, cancel := s.timeoutContext()
	defer cancel()
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM model_entries WHERE owner = $1)
		     + (SELECT count(*) FROM model_role_bindings WHERE owner = $1)`, s.owner).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count model registry: %w", err)
	}
	return n, nil
}

// LegacyImported 报告 models.json 一次性导入是否已完成。
func (s *ModelRegistryStore) LegacyImported() (bool, error) {
	if s.db == nil {
		return false, fmt.Errorf("model registry: db is nil")
	}
	ctx, cancel := s.timeoutContext()
	defer cancel()
	var one int
	err := s.db.QueryRowContext(ctx, `
		SELECT 1 FROM model_registry_meta
		WHERE owner = $1 AND key = 'legacy_imported'`, s.owner).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read model registry meta: %w", err)
	}
	return true, nil
}

// MarkLegacyImported 记录一次性导入完成（value 存来源路径，便于审计）。
func (s *ModelRegistryStore) MarkLegacyImported(source string) error {
	if s.db == nil {
		return fmt.Errorf("model registry: db is nil")
	}
	ctx, cancel := s.timeoutContext()
	defer cancel()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO model_registry_meta (owner, key, value, updated_at)
		VALUES ($1, 'legacy_imported', $2, now())
		ON CONFLICT (owner, key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`,
		s.owner, source)
	if err != nil {
		return fmt.Errorf("mark legacy models.json imported: %w", err)
	}
	return nil
}

// nonNilStrings 保证 JSONB 列写入 [] 而不是 null（读取侧统一按数组处理）。
func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
