-- 033_model_registry.sql
-- 模型注册表从 config/models.json 迁移到 PostgreSQL（2026-12-20）。
-- 运行时由 store.EnsureModelRegistrySchema 幂等建表；本文件供 make migrate 与审计参照，
-- 两者必须保持一致。
--
-- 首启导入：model_registry_meta(owner='', key='legacy_imported') 不存在且三表为空时，
-- bootstrap 读取一次旧 models.json 写入这里并打标；此后文件不再参与读写。
-- 凡新建表带 owner 列（多租户隔离预留，见 CLAUDE.md 硬约定）。

CREATE TABLE IF NOT EXISTS model_entries (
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
);

CREATE TABLE IF NOT EXISTS model_role_bindings (
    owner      TEXT NOT NULL DEFAULT '',
    role_id    TEXT NOT NULL,
    model_id   TEXT NOT NULL,
    thinking   TEXT NOT NULL DEFAULT '',
    fallback   JSONB NOT NULL DEFAULT '[]'::jsonb,
    applied_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (owner, role_id)
);

CREATE TABLE IF NOT EXISTS model_registry_meta (
    owner      TEXT NOT NULL DEFAULT '',
    key        TEXT NOT NULL,
    value      TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (owner, key)
);

CREATE INDEX IF NOT EXISTS idx_model_entries_owner ON model_entries (owner);
CREATE INDEX IF NOT EXISTS idx_model_role_bindings_owner ON model_role_bindings (owner);
