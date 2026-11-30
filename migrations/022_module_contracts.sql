-- 022_module_contracts.sql 版本化模块契约与阻塞问答（2026-11-24 WP2）
--
-- 背景（doc/BMA模块主责_契约协作与验收控制改造方案_2026-11-24.md §4.2/§4.3/§7）：
-- 原静态契约检查只能证明符号/DOM/脚本文本没发现问题，无法证明请求响应、Cookie、
-- 鉴权、按钮链路一致；Agent 协作问答只存在进程内，重启后已读未答状态可能丢失。
--
-- 三张表：
--   module_contracts        —— 当前契约投影（每会话每契约一行；revision 只递增，不原地覆盖）
--   module_contract_events  —— append-only 事件底账（(session_id, idempotency_key) 唯一）
--   contract_questions      —— 阻塞问答持久化（按消息 ID 配对；重启后可恢复阻塞状态）
--
-- 语义要点：
--   1. 三表都带 owner（硬约定：新建表统一带 owner 列）；
--   2. 契约 revision 不可原地覆盖：变更走 expected_revision CAS，确认/失效都追加事件；
--   3. 旧 revision 的迟到回复只归档（stale_archived），不解决当前问题；
--   4. 阻塞问题未解决时依赖任务保持 blocked_contract，超时升级而不是自动通过；
--   5. 会话显式删除时纳入 sessionScopedTables 级联清单。
--
-- 运行时权威 DDL 在 store.EnsureModuleContractSchema，本文件供 make migrate / 审计参照。

CREATE TABLE IF NOT EXISTS module_contracts (
    session_id     VARCHAR(80) NOT NULL,
    contract_id    VARCHAR(160) NOT NULL,
    owner          VARCHAR(64) NOT NULL DEFAULT '',
    module_id      VARCHAR(160) NOT NULL DEFAULT '',
    revision       BIGINT NOT NULL DEFAULT 1,
    status         VARCHAR(32) NOT NULL DEFAULT 'draft',
    content_hash   VARCHAR(80) NOT NULL DEFAULT '',
    contract       JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by     VARCHAR(120) NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (session_id, contract_id)
);

CREATE INDEX IF NOT EXISTS idx_module_contracts_module
    ON module_contracts (session_id, module_id);

CREATE TABLE IF NOT EXISTS module_contract_events (
    event_id        BIGSERIAL PRIMARY KEY,
    session_id      VARCHAR(80) NOT NULL,
    contract_id     VARCHAR(160) NOT NULL,
    owner           VARCHAR(64) NOT NULL DEFAULT '',
    revision        BIGINT NOT NULL DEFAULT 0,
    kind            VARCHAR(48) NOT NULL,
    payload         TEXT NOT NULL DEFAULT '',
    idempotency_key VARCHAR(240) NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (session_id, idempotency_key)
);

CREATE TABLE IF NOT EXISTS contract_questions (
    session_id        VARCHAR(80) NOT NULL,
    message_id        VARCHAR(80) NOT NULL,
    owner             VARCHAR(64) NOT NULL DEFAULT '',
    contract_id       VARCHAR(160) NOT NULL,
    module_id         VARCHAR(160) NOT NULL DEFAULT '',
    revision          BIGINT NOT NULL DEFAULT 0,
    topic             TEXT NOT NULL DEFAULT '',
    blocking          BOOLEAN NOT NULL DEFAULT FALSE,
    required_at       VARCHAR(40) NOT NULL DEFAULT '',
    state             VARCHAR(32) NOT NULL DEFAULT 'open',
    asked_by          VARCHAR(120) NOT NULL DEFAULT '',
    asked_to          VARCHAR(120) NOT NULL DEFAULT '',
    thread_id         VARCHAR(120) NOT NULL DEFAULT '',
    asked_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_revision BIGINT NOT NULL DEFAULT 0,
    answer            TEXT NOT NULL DEFAULT '',
    escalated_to      VARCHAR(120) NOT NULL DEFAULT '',
    PRIMARY KEY (session_id, message_id)
);

CREATE INDEX IF NOT EXISTS idx_contract_questions_state
    ON contract_questions (session_id, state, asked_at);
