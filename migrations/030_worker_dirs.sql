-- 030_worker_dirs.sql
-- SuperAgent S1（2026-12-06）：Worker 工作目录专用区的落库记录。
--
-- 背景：任务可以没有工作目录（典型「实时监听某个微信群消息」），需要落盘时在
-- <BMA_HOME>/workers/<bot_id>/<project_slug>/ 下按需建目录。本表记录"哪个
-- Worker 在哪个项目上用过哪个目录"，供冷驻重建、归档查询与幂等 create_worker 使用。
--
-- 凡新建表带 owner 列（多租户隔离预留，见 CLAUDE.md 硬约定）。

CREATE TABLE IF NOT EXISTS worker_dirs (
    id          TEXT PRIMARY KEY,
    owner       TEXT NOT NULL DEFAULT '',
    bot_id      TEXT NOT NULL,
    project_key TEXT NOT NULL DEFAULT '',
    work_dir    TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 唯一键是 create_worker 幂等的依据：同一 Worker 在同一项目上重复建目录
-- 必须拿到同一行，而不是建出第二个目录。
CREATE UNIQUE INDEX IF NOT EXISTS uq_worker_dirs_owner_bot_project
    ON worker_dirs (owner, bot_id, project_key);

CREATE INDEX IF NOT EXISTS idx_worker_dirs_owner_bot
    ON worker_dirs (owner, bot_id);
