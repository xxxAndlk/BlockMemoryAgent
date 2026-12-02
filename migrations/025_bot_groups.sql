-- 025_bot_groups.sql 群（SuperAgent 与 Bot 模式，Phase 2 补）
--
-- 背景（2026-12-02 对话定版，用户三条认可）：
--   1. **群 = 项目边界**，不是通知渠道。Router 只能在群成员里挑 Worker，
--      挑不到就说明"该拉人"，而不是偷偷跨界派工——否则群退化成分类标签。
--   2. **同一 work_dir 允许多群**（不要唯一约束）。同一项目同时开"需求/修 bug/
--      重构"三个群是完全合理的，强制复用会让上下文互相污染。建群时只提示已有群。
--   3. **群没有 work_dir 时禁止派工**，不自动 mkdir。自动建目录极易建到错地方
--      （一堆 `~/新项目1`），且 Router 零执行工具，它不该碰文件系统。
--
-- 两张表：
--   bot_groups        —— 群本体（名字、工作目录、项目键、归属 owner）
--   bot_group_members —— 成员（拉/踢）。退群不物理删：left_at 置时间戳保审计，
--                        "谁什么时候被踢的"必须可查（IM 踢人后查不到历史是常态缺陷）。
--
-- 语义要点：
--   1. 两表都带 owner（硬约定）；
--   2. work_dir 普通索引，**不唯一**（见背景 2）；
--   3. 群 archive（软删除）+ 成员 left_at（软退群），都不物理删；
--   4. 被踢的 Bot 手上工单**继续跑完**（用户已定的语义），结果照样回投群——
--      踢人只影响"以后还能不能派给它"，不影响已认领的执行；
--   5. 会话级联不清群：群是比会话更长命的项目容器，删会话不该删群。
--
-- 运行时权威 DDL 在 store.EnsureBotGroupSchema，本文件供 make migrate / 审计参照。

CREATE TABLE IF NOT EXISTS bot_groups (
    id           TEXT PRIMARY KEY,
    owner        TEXT NOT NULL DEFAULT '',
    name         TEXT NOT NULL,
    work_dir     TEXT NOT NULL DEFAULT '',
    project_key  TEXT NOT NULL DEFAULT '',
    description  TEXT NOT NULL DEFAULT '',
    -- 群主/总管 Bot（当前是 bot_router）。空串=未指派，此时群只能人肉派活。
    router_bot_id TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived     BOOLEAN NOT NULL DEFAULT FALSE
);

-- work_dir 允许多群共用：普通索引而非唯一（背景 2）。
CREATE INDEX IF NOT EXISTS idx_bot_groups_work_dir
    ON bot_groups (owner, work_dir) WHERE archived = FALSE;

CREATE INDEX IF NOT EXISTS idx_bot_groups_owner
    ON bot_groups (owner) WHERE archived = FALSE;

CREATE TABLE IF NOT EXISTS bot_group_members (
    group_id   TEXT NOT NULL,
    bot_id     TEXT NOT NULL,
    owner      TEXT NOT NULL DEFAULT '',
    -- 成员角色：member（普通 Worker）/ router（总管）。一个群一个 router。
    member_role TEXT NOT NULL DEFAULT 'member',
    joined_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 退群时间。NULL=在群。踢出不物理删行，"谁什么时候被踢的"必须可查。
    left_at    TIMESTAMPTZ,
    PRIMARY KEY (group_id, bot_id)
);

CREATE INDEX IF NOT EXISTS idx_bot_group_members_bot
    ON bot_group_members (bot_id) WHERE left_at IS NULL;

-- tickets 加群归属（群=项目边界，工单要能说出自己属于哪个群）。
-- CREATE TABLE IF NOT EXISTS 不会给已存在的表加列，故单列 ALTER 显式升级。
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS group_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_tickets_group
    ON tickets (group_id) WHERE archived = FALSE AND group_id <> '';
