-- 024_tickets.sql 工单（SuperAgent 与 Bot 模式重构，Phase 2）
--
-- 背景（doc/设计文档_SuperAgent与Bot模式.md §3.2–3.4）：旧模式"一件事一个子 Agent
-- 实例"，执行过程随实例消亡；工单把"这件事"变成持久实体，持有工作目录、尝试序列、
-- 验收状态与完整线程。
--
-- 三张表：
--   tickets         —— 当前投影（状态只是投影，真相在 ticket_events）
--   ticket_attempts —— 每次执行一行（返工 / 重摇 → 新 attempt_no，旧行只标不删）
--   ticket_events   —— append-only 审计（(ticket_id, seq) 唯一，seq 永不清零）
--
-- 语义要点：
--   1. 三表都带 owner（硬约定）；
--   2. 状态迁移的唯一写入者是 internal/superagent/core，其他包只能发意图；
--   3. "退回返工"不是独立状态：pending_acceptance → ready 且 attempt_no + 1；
--   4. archived 软删除，查询一律 WHERE archived = FALSE；
--   5. **工单不纳入 sessionScopedTables**（2026-12-02 更正，此前误写为"纳入"）。
--      工单比会话长命：删会话不删工单，工单按 group_id 归属群、按 project_key
--      归属仓库。群的会话可以重建（D23），工单与成员不随之丢失。
--      会话删除的级联清单见 store/session_store.go 的 sessionScopedTables——
--      tickets 有意不在其中。
--
-- 运行时权威 DDL 在 store.EnsureTicketSchema，本文件供 make migrate / 审计参照。

CREATE TABLE IF NOT EXISTS tickets (
    id               TEXT PRIMARY KEY,
    owner            TEXT NOT NULL DEFAULT '',
    session_id       TEXT NOT NULL DEFAULT '',
    title            TEXT NOT NULL,
    goal             TEXT NOT NULL,
    acceptance       TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL,
    bot_id           TEXT NOT NULL DEFAULT '',
    work_dir         TEXT NOT NULL DEFAULT '',
    project_key      TEXT NOT NULL DEFAULT '',
    parent_id        TEXT NOT NULL DEFAULT '',
    depth            INT  NOT NULL DEFAULT 0,
    attempt_no       INT  NOT NULL DEFAULT 1,
    ask_count        INT  NOT NULL DEFAULT 0,
    spent_tokens     BIGINT NOT NULL DEFAULT 0,
    last_error       TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived         BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE INDEX IF NOT EXISTS idx_tickets_session ON tickets (session_id, status) WHERE archived = FALSE;
CREATE INDEX IF NOT EXISTS idx_tickets_bot     ON tickets (bot_id) WHERE archived = FALSE;
CREATE INDEX IF NOT EXISTS idx_tickets_project ON tickets (owner, project_key) WHERE archived = FALSE;

CREATE TABLE IF NOT EXISTS ticket_attempts (
    id             TEXT PRIMARY KEY,
    ticket_id      TEXT NOT NULL,
    attempt_no     INT  NOT NULL,
    bot_id         TEXT NOT NULL DEFAULT '',
    agent_id       TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'dispatched',
    seed_goal      TEXT NOT NULL DEFAULT '',
    result_summary TEXT NOT NULL DEFAULT '',
    spent_tokens   BIGINT NOT NULL DEFAULT 0,
    started_at     TIMESTAMPTZ,
    finished_at    TIMESTAMPTZ,
    UNIQUE (ticket_id, attempt_no)
);

CREATE INDEX IF NOT EXISTS idx_ticket_attempts_ticket ON ticket_attempts (ticket_id, attempt_no DESC);

CREATE TABLE IF NOT EXISTS ticket_events (
    id          BIGSERIAL PRIMARY KEY,
    ticket_id   TEXT NOT NULL,
    owner       TEXT NOT NULL DEFAULT '',
    seq         BIGINT NOT NULL,
    kind        TEXT NOT NULL,
    from_status TEXT NOT NULL DEFAULT '',
    to_status   TEXT NOT NULL DEFAULT '',
    actor_type  TEXT NOT NULL DEFAULT '',
    actor_id    TEXT NOT NULL DEFAULT '',
    detail_json JSONB,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (ticket_id, seq)
);

CREATE INDEX IF NOT EXISTS idx_ticket_events_ticket ON ticket_events (ticket_id, seq);
