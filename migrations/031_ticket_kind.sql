-- 031_ticket_kind.sql
-- SuperAgent S6（2026-12-06）：工单形态（一次性 / 常驻）。
--
-- 常驻任务（典型「实时监听某个微信群消息」）没有"交付"这个动作：跑着就是它的
-- 正常状态，不挂完成回调、不进 pending_acceptance、重启后自恢复、只能显式停止。
--
-- 列名是 ticket_kind 而不是 kind：ticket_events.kind 已经占了这个名字
-- （status_changed / created / runtime_suspect），同名会让"这张单是什么形态"与
-- "这条事件是什么类型"两件事在代码里长得一样。
--
-- 默认 once：存量行与老调用方零影响。

ALTER TABLE tickets ADD COLUMN IF NOT EXISTS ticket_kind TEXT NOT NULL DEFAULT 'once';

CREATE INDEX IF NOT EXISTS idx_tickets_kind ON tickets (ticket_kind) WHERE archived = FALSE;
