-- 023_bots.sql Bot 名册（SuperAgent 与 Bot 模式重构，Phase 1）
--
-- 背景（doc/设计文档_SuperAgent与Bot模式.md §3.1）：旧模式里"派给谁"靠一次性
-- role_id 字符串，没有人设、没有稳定身份、没有私聊上下文。Bot 是带名字/头像/
-- 人设/岗位的持久执行单元，Router 依据 description 决定派给谁。
--
-- 语义要点：
--   1. 每行带 owner（硬约定：新建表统一带 owner 列，多租户隔离靠它预留）；
--   2. builtin = TRUE 的 8 行由启动 seed（对应 config/roles.yaml 的 8 个固定角色），
--      用户可改人设/头像/描述，但不可删除；删除请求对 builtin 行只置 archived；
--   3. role_id 非空 = 内置岗位（工具面取原角色白名单，Bot 不得越权）；
--      role_id 为空 = 自定义岗位（custom_post，工具面来自 catalog 校验）；
--   4. archived = TRUE 为软删除，查询一律 WHERE archived = FALSE；
--   5. custom_post 结构：{"title":"","prompt":"","tools":[]}。
--
-- 运行时权威 DDL 在 store.EnsureBotsSchema，本文件供 make migrate / 审计参照。

CREATE TABLE IF NOT EXISTS bots (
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
);

CREATE INDEX IF NOT EXISTS idx_bots_owner ON bots (owner) WHERE archived = FALSE;
CREATE INDEX IF NOT EXISTS idx_bots_builtin ON bots (builtin) WHERE archived = FALSE;
