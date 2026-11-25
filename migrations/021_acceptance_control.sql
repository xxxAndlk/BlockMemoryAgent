-- 021_acceptance_control.sql 验收控制面（2026-11-24 WP0 控制闭环）
--
-- 背景（doc/BMA模块主责_契约协作与验收控制改造方案_2026-11-24.md §4.4/§9）：
-- 用户停止、关闭测试助手、要求跳过验收后，旧测试仍可能派发/被唤醒，根因是验收
-- 运行态没有"当前代际是否有效"的持久化事实。控制面把这条事实落库，重启后仍然成立。
--
-- 两张表：
--   acceptance_controls     —— 当前控制投影（每会话每逻辑任务链一行；状态只 UPDATE，不物理删）
--   acceptance_run_events   —— append-only 运行事件底账（派发/取消/完成/旧代际归档/skip/off/停止围栏）
--
-- 语义要点：
--   1. 两表都带 owner（硬约定：新建表统一带 owner 列）；
--   2. skip 绑定逻辑任务链（logical_task_id），对当前任务链及其返工都有效，
--      新独立任务（新 logical_task_id）不继承；
--   3. acceptance_generation 是代际围栏：skip/off/stop 推进，旧 key 的派发/回调/
--      返工/复验只能归档，不得复活；
--   4. 事件只追加；控制投影可由事件重建；
--   5. 会话显式删除时纳入 sessionScopedTables 级联清单。
--
-- 运行时权威 DDL 在 acceptctl.EnsureAcceptanceControlSchema（Go 侧幂等建表），
-- 本文件供 make migrate / 审计参照。

CREATE TABLE IF NOT EXISTS acceptance_controls (
    session_id            VARCHAR(80) NOT NULL,
    logical_task_id       VARCHAR(160) NOT NULL,
    owner                 VARCHAR(64) NOT NULL DEFAULT '',
    work_dir              TEXT NOT NULL DEFAULT '',
    task_revision         BIGINT NOT NULL DEFAULT 0,
    acceptance_generation BIGINT NOT NULL DEFAULT 0,
    skip_acceptance       BOOLEAN NOT NULL DEFAULT FALSE,
    skip_reason           TEXT NOT NULL DEFAULT '',
    skip_requested_by     VARCHAR(80) NOT NULL DEFAULT '',
    tester_mode_snapshot  VARCHAR(16) NOT NULL DEFAULT '',
    state                 VARCHAR(32) NOT NULL DEFAULT 'idle',
    last_run_id           VARCHAR(80) NOT NULL DEFAULT '',
    last_run_at           TIMESTAMPTZ,
    note                  TEXT NOT NULL DEFAULT '',
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (session_id, logical_task_id)
);

CREATE INDEX IF NOT EXISTS idx_acceptance_controls_owner
    ON acceptance_controls (owner, session_id);
CREATE INDEX IF NOT EXISTS idx_acceptance_controls_workdir
    ON acceptance_controls (work_dir);

CREATE TABLE IF NOT EXISTS acceptance_run_events (
    id                    BIGSERIAL PRIMARY KEY,
    session_id            VARCHAR(80) NOT NULL,
    logical_task_id       VARCHAR(160) NOT NULL,
    owner                 VARCHAR(64) NOT NULL DEFAULT '',
    task_revision         BIGINT NOT NULL DEFAULT 0,
    acceptance_generation BIGINT NOT NULL DEFAULT 0,
    run_id                VARCHAR(80) NOT NULL DEFAULT '',
    kind                  VARCHAR(48) NOT NULL,
    detail                TEXT NOT NULL DEFAULT '',
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_acceptance_run_events_session
    ON acceptance_run_events (session_id, logical_task_id, id);
