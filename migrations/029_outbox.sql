-- 029_outbox.sql 群回执发件箱（SuperAgent 批次 B4，2026-12-04）
--
-- 为什么单独一张表：工单状态推进与「把结果贴回群里」必须**要么都成、要么都不成**。
-- 先改状态再发消息，进程在两步之间被杀 → 工单「待验收」而群里永远收不到回执；
-- 先发消息再改状态 → 消息可能描述一个并未发生的状态。所以状态迁移与本表插入
-- 同一个事务（store.TransitionTicket 的 Outbox 字段），真正投递另起循环，失败重试。
--
-- 与 internal/store/outbox.go 的 EnsureOutboxSchema 保持一致（改一处忘另一处是老库升级经典坑）。
CREATE TABLE IF NOT EXISTS outbox (
    id          TEXT PRIMARY KEY,
    owner       TEXT NOT NULL DEFAULT '',
    session_id  TEXT NOT NULL DEFAULT '',
    group_id    TEXT NOT NULL DEFAULT '',
    ticket_id   TEXT NOT NULL DEFAULT '',
    kind        TEXT NOT NULL,                -- group_notice（工单回执）；后续可扩别的类别
    payload     JSONB NOT NULL DEFAULT '{}',  -- {"text":"…","ticket_id":"…","status":"…"}
    status      TEXT NOT NULL DEFAULT 'pending', -- pending / sent / dead
    attempts    INT NOT NULL DEFAULT 0,
    last_error  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    sent_at     TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_outbox_pending ON outbox (created_at) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_outbox_session ON outbox (session_id);
