-- 028_session_scope.sql 会话归属与用途（SuperAgent 批次 B1，2026-12-04）
--
-- 为什么需要 kind/group_id：总管入口会话不是"又一个普通会话"——它绑定一个群
--（群 = 项目边界），工单工具从会话 ctx 拿群 ID（派工边界与结果回投都按群）。
-- 会话会归档/重建，群与工单不会，所以归属必须落在会话行上，而不是只在内存里。
--
-- 与 internal/store/schema.go 的 ALTER 保持一致（新装库走 schema.go，老库走本文件）。
ALTER TABLE session_history ADD COLUMN IF NOT EXISTS owner TEXT NOT NULL DEFAULT '';
ALTER TABLE session_history ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT '';
ALTER TABLE session_history ADD COLUMN IF NOT EXISTS group_id TEXT NOT NULL DEFAULT '';
ALTER TABLE session_history ADD COLUMN IF NOT EXISTS bot_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_session_history_group
    ON session_history (group_id) WHERE group_id <> '';
