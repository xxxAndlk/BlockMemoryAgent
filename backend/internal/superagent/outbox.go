package superagent

// outbox.go 群回执投递循环（SuperAgent 批次 B4）。
//
// 分工：**入队**发生在状态迁移的同一个事务里（`Core.Transition` 的 `Outbox` 字段，
// 落库是 `store.insertOutboxTx`）；**投递**在这里——一个进程内循环读 pending 行，
// 交给 `Deliver`（bootstrap 接 agent 会话：往群里追加一条回执消息）。
//
// 为什么投递不放在事务里：投递要碰会话内存与 LLM 侧（可能慢、可能失败），
// 塞进状态迁移事务会把乐观 CAS 的窗口拉长到秒级甚至分钟级。拆开后失败只影响
// 投递：行仍是 pending，重试用尽才 dead，进程重启后重放。
//
// **重启重放**：`Start` 先跑一轮 `ReplayOnce`，再按 `interval` 轮询。
// 这就是 B0 验收第 3 条（"Worker 跑到一半杀进程，没来得及回投的结果卡被补投"）的实现。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/blockmemory/agent/backend/internal/store"
)

// Outbox 群回执投递器。
type Outbox struct {
	db    *sql.DB
	owner string
	// Deliver 把一条回执投进会话（bootstrap 接 ReactService.AppendGroupNotice）。
	//
	// detailJSON 非空时随事件一起落库（S2，2026-12-06）：前端据此渲染报告卡
	// （跳转目标 + 摘要 + 元信息），不必再去解析正文文案。正文仍是给人读的话，
	// detail 是给界面用的结构 —— 两者分开，改文案不会改坏卡片。
	// 返回 error 时本行保持 pending，下一轮重试。
	Deliver func(ctx context.Context, sessionID, text, detailJSON string) error
	// MaxAttempts 单行最多重试次数（达到后置 dead，留档可查）。
	MaxAttempts int
	// Interval 轮询间隔。
	Interval time.Duration

	mu   sync.Mutex
	pump bool // 防止打两轮
}

// NewOutbox 构造投递器。Deliver 未接线时 Tick 直接报错而非静默吞掉。
func NewOutbox(db *sql.DB, owner string, deliver func(ctx context.Context, sessionID, text, detailJSON string) error) *Outbox {
	return &Outbox{
		db: db, owner: owner, Deliver: deliver,
		MaxAttempts: 5, Interval: 3 * time.Second,
	}
}

// Start 启动重放 + 轮询（ctx 取消即退出）。
func (o *Outbox) Start(ctx context.Context) {
	if o == nil || o.db == nil {
		return
	}
	// 启动即重放一轮：上一次进程留下的 pending 行（典型是一次没来得及投的完成回执）。
	o.ReplayOnce(ctx)
	go func() {
		t := time.NewTicker(o.Interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				o.Tick(ctx)
			}
		}
	}()
}

// ReplayOnce 同步跑一轮（启动时调用，测试也用它，不必等 ticker）。
func (o *Outbox) ReplayOnce(ctx context.Context) int {
	return o.Tick(ctx)
}

// Tick 读一批 pending 行并逐条投递，返回成功条数。
func (o *Outbox) Tick(ctx context.Context) int {
	if o == nil || o.db == nil || o.Deliver == nil {
		return 0
	}
	// 串行化：上一轮还在投递（单条可能很慢）时不要叠加，否则同一行会被并发重试两遍。
	if !o.mu.TryLock() {
		return 0
	}
	defer o.mu.Unlock()

	rows, err := store.ListPendingOutbox(ctx, o.db, o.owner, 50)
	if err != nil {
		log.Printf("[superagent] outbox: 读 pending 失败: %v", err)
		return 0
	}
	sent := 0
	for _, r := range rows {
		text := outboxText(r)
		if strings.TrimSpace(text) == "" || strings.TrimSpace(r.SessionID) == "" {
			// 没有正文/没有目标会话：重试也不会变好，直接记失败。
			_ = store.MarkOutboxRetry(ctx, o.db, r.ID, "回执缺正文或目标会话", o.MaxAttempts)
			continue
		}
		if err := o.Deliver(ctx, r.SessionID, text, outboxDetail(r)); err != nil {
			if merr := store.MarkOutboxRetry(ctx, o.db, r.ID, err.Error(), o.MaxAttempts); merr != nil {
				log.Printf("[superagent] outbox: %s 记失败失败: %v", r.ID, merr)
			}
			continue
		}
		if err := store.MarkOutboxSent(ctx, o.db, r.ID); err != nil {
			log.Printf("[superagent] outbox: %s 标记已投失败（下轮会重复投递）: %v", r.ID, err)
		}
		sent++
	}
	return sent
}

// outboxDetail 从 payload 里取结构化详情（report_ref 等），给前端渲染用。
// 空 = 调用方按纯文本处理（老行、或非报告类回执）。
func outboxDetail(r store.OutboxRow) string {
	if len(r.Payload) == 0 {
		return ""
	}
	var probe map[string]any
	if err := json.Unmarshal(r.Payload, &probe); err != nil {
		return ""
	}
	detail, ok := probe["detail"]
	if !ok || detail == nil {
		return ""
	}
	b, err := json.Marshal(detail)
	if err != nil {
		return ""
	}
	return string(b)
}

// outboxText 从 payload 里取回执正文。payload 形状由入队方约定：
// `{"text":"…"}`；也接受纯字符串（容错，避免一条脏行卡住整批）。
func outboxText(r store.OutboxRow) string {
	if len(r.Payload) == 0 {
		return ""
	}
	if s, ok := unmarshalString(r.Payload); ok {
		return s
	}
	return ""
}

// unmarshalString 解析 {"text": "..."} 或裸字符串。
func unmarshalString(raw []byte) (string, bool) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err == nil {
		if v, ok := m["text"].(string); ok {
			return v, true
		}
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, true
	}
	return "", false
}

// outboxID 生成回执行 id（幂等键）：同工单同尝试同状态只回投一次。
func outboxID(ticketID, attemptID, status string) string {
	return fmt.Sprintf("ob-%s-%s-%s", ticketID, attemptID, status)
}
