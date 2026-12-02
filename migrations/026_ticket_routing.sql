-- 026_ticket_routing.sql
-- 工单补「来源与契约」列。
--
-- 运行时的权威 DDL 在 backend/internal/store/tickets.go 的 EnsureTicketSchema（幂等 Ensure），
-- 本文件供手工迁移与留档；两处必须保持一致（改一处忘另一处是老库升级的经典坑）。
--
-- 为什么这些列现在就补，而不是"用到再加"：
--   它们都不是可推导量。thread_id 决定消息归到哪条线程；origin / source_ref 决定一张工单
--   从哪来（群 / 私聊 / 定时 / 子工单）；risk 决定要不要人审；budget_tokens 与 deadline_at
--   是预算和超时的判据；mandate 是**开单那一刻的授权快照**——事后补写就失去了
--   "当时授了什么权"的意义；contract_id 关联 workflow 契约。
--   工单一旦跑起来再补列，这些值对存量行永远是空，历史就断档了。

-- 来源与线程
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS thread_id  TEXT NOT NULL DEFAULT '';
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS origin     TEXT NOT NULL DEFAULT '';
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS source_ref TEXT NOT NULL DEFAULT '';

-- 在等谁（human|bot|dependency|budget|router），工作台按它分组
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS waiting_on TEXT NOT NULL DEFAULT '';

-- 排队与人审
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS risk          TEXT NOT NULL DEFAULT 'low';
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS priority      INT  NOT NULL DEFAULT 0;
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS budget_tokens BIGINT NOT NULL DEFAULT 0;
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS deadline_at   TIMESTAMPTZ;

-- 授权快照与契约
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS mandate     JSONB NOT NULL DEFAULT '{}';
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS contract_id TEXT  NOT NULL DEFAULT '';

-- 部分索引：只索引有值的行（绝大多数工单没有独立线程号或非空 waiting_on）
CREATE INDEX IF NOT EXISTS idx_tickets_thread
    ON tickets (thread_id) WHERE archived = FALSE AND thread_id <> '';
CREATE INDEX IF NOT EXISTS idx_tickets_waiting
    ON tickets (waiting_on) WHERE archived = FALSE AND waiting_on <> '';
