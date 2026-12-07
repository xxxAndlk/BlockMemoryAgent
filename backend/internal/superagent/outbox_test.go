package superagent

// outbox_test.go 发件箱（B4）：入队与状态迁移同事务、投递失败重试、重启重放。
//
// 这三件事就是"结果卡回到群里"的全部正确性来源：状态变了但没回执 → 用户看不到；
// 回执发了状态没变 → 说的是假话；重启丢回执 → 用户以为活白干了。

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/team"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// 迁移与入队同事务：迁移成功 → 有一行 pending；迁移被拒（非法边）→ 一行都没有。
func TestTransitionEnqueuesOutboxAtomically(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	if err := store.EnsureOutboxSchema(ctx, core.db); err != nil {
		t.Fatalf("outbox schema: %v", err)
	}
	owner := "u_ob_" + randomSuffix(t)
	groupID := "g_ob_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM outbox WHERE owner=$1`, owner)
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_ob", GroupID: groupID,
		Title: "限流", Goal: "目标", Status: ticket.StatusPendingAcceptance,
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	payload, _ := json.Marshal(map[string]string{"text": "【工单完成·待验收】限流"})
	if _, err := core.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusDone, Actor: ticket.ActorHuman, ActorID: "human",
		Outbox: &store.OutboxRow{
			ID: outboxID(row.ID, "a1", "accept"), Owner: owner, SessionID: "s_ob",
			GroupID: groupID, TicketID: row.ID, Kind: "group_notice", Payload: payload,
		},
	}); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	pending, err := store.ListPendingOutbox(ctx, core.db, owner, 10)
	if err != nil {
		t.Fatalf("读 pending: %v", err)
	}
	if len(pending) != 1 {
		t.Fatalf("pending 行数 = %d，期望 1（迁移与入队同事务）", len(pending))
	}
	if !strings.Contains(string(pending[0].Payload), "待验收") {
		t.Errorf("payload 缺正文: %s", pending[0].Payload)
	}

	// 非法迁移：不得留下回执行（否则会"回执说有变化，其实没变"）
	badID := outboxID(row.ID, "a2", "bogus")
	if _, err := core.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusDone, Actor: ticket.ActorHuman, ActorID: "human",
		Outbox: &store.OutboxRow{
			ID: badID, Owner: owner, SessionID: "s_ob", GroupID: groupID,
			TicketID: row.ID, Kind: "group_notice", Payload: payload,
		},
	}); err == nil {
		t.Fatal("done→done 应被状态机拒绝")
	}
	var n int
	if err := core.db.QueryRowContext(ctx, `SELECT count(*) FROM outbox WHERE id=$1`, badID).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Errorf("被拒的迁移留下了回执行（应随事务回滚）")
	}
}

// 投递成功 → sent；投递失败 → 重试计数，达到上限置 dead（不无限重试烧日志）。
func TestOutboxTickDeliverAndRetry(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	if err := store.EnsureOutboxSchema(ctx, core.db); err != nil {
		t.Fatalf("outbox schema: %v", err)
	}
	owner := "u_ok_" + randomSuffix(t)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM outbox WHERE owner=$1`, owner)
	})
	payload, _ := json.Marshal(map[string]string{"text": "回执正文"})
	if err := store.EnqueueOutbox(ctx, core.db, store.OutboxRow{
		ID: "ob_ok_" + randomSuffix(t), Owner: owner, SessionID: "s_ok",
		Kind: "group_notice", Payload: payload,
	}); err != nil {
		t.Fatalf("入队: %v", err)
	}

	var got []string
	ob := NewOutbox(core.db, owner, func(_ context.Context, sessionID, text, _ string) error {
		got = append(got, sessionID+"|"+text)
		return nil
	})
	if n := ob.Tick(ctx); n != 1 {
		t.Fatalf("成功投递条数 = %d，期望 1", n)
	}
	if len(got) != 1 || got[0] != "s_ok|回执正文" {
		t.Errorf("投递内容 = %v", got)
	}
	if pending, _ := store.ListPendingOutbox(ctx, core.db, owner, 10); len(pending) != 0 {
		t.Errorf("已投递后仍有 pending 行: %d", len(pending))
	}

	// 失败路径：投递一直报错 → 第 MaxAttempts 次后死信
	boomID := "ob_boom_" + randomSuffix(t)
	if err := store.EnqueueOutbox(ctx, core.db, store.OutboxRow{
		ID: boomID, Owner: owner, SessionID: "s_boom", Kind: "group_notice", Payload: payload,
	}); err != nil {
		t.Fatalf("入队: %v", err)
	}
	ob2 := NewOutbox(core.db, owner, func(context.Context, string, string, string) error {
		return errors.New("会话不在内存")
	})
	ob2.MaxAttempts = 2
	ob2.Tick(ctx)
	ob2.Tick(ctx)
	var status string
	var attempts int
	if err := core.db.QueryRowContext(ctx, `SELECT status, attempts FROM outbox WHERE id=$1`, boomID).
		Scan(&status, &attempts); err != nil {
		t.Fatalf("读死信行: %v", err)
	}
	if status != "dead" || attempts < 2 {
		t.Errorf("重试耗尽后应为 dead/attempts>=2，got %s/%d", status, attempts)
	}
}

// Worker 完成 → 工单转待验收 → **同事务**产生一条群回执（B4 的核心链路）。
func TestFinishAttemptByStatusEnqueuesGroupNotice(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	if err := store.EnsureOutboxSchema(ctx, core.db); err != nil {
		t.Fatalf("outbox schema: %v", err)
	}
	owner := "u_fin_" + randomSuffix(t)
	groupID := "g_fin_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM outbox WHERE owner=$1`, owner)
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM ticket_attempts WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_fin", GroupID: groupID, BotID: "bot_x",
		Title: "登录接口加限流", Goal: "目标", Status: ticket.StatusRunning,
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	attemptID := row.ID + "-a1"
	if err := store.InsertTicketAttempt(ctx, core.db, store.TicketAttemptRow{
		ID: attemptID, TicketID: row.ID, AttemptNo: 1, BotID: "bot_x", Status: "dispatched",
	}); err != nil {
		t.Fatalf("attempt: %v", err)
	}

	exec := NewExecutor(core, nil, nil)
	if err := exec.FinishAttemptByStatus(ctx, bindingFor(row.ID, attemptID), "done", "限流已加，返回 429", ""); err != nil {
		t.Fatalf("finish: %v", err)
	}
	got, _ := core.Get(ctx, row.ID)
	if got.Status != string(ticket.StatusPendingAcceptance) {
		t.Fatalf("状态 = %s，期望 pending_acceptance", got.Status)
	}
	pending, err := store.ListPendingOutbox(ctx, core.db, owner, 10)
	if err != nil || len(pending) != 1 {
		t.Fatalf("应产生 1 条群回执，got %d (%v)", len(pending), err)
	}
	var payload struct {
		Text   string `json:"text"`
		Status string `json:"status"`
	}
	_ = json.Unmarshal(pending[0].Payload, &payload)
	if !strings.Contains(payload.Text, "待验收") || !strings.Contains(payload.Text, "/accept") {
		t.Errorf("回执文案缺验收指引: %q", payload.Text)
	}
	if pending[0].SessionID != "s_fin" || pending[0].GroupID != groupID {
		t.Errorf("回执目标不对: session=%q group=%q", pending[0].SessionID, pending[0].GroupID)
	}
}

// 无群工单**也要**产生回执（2026-12-07 改）。
//
// 原先这里断言"无群不产回执"，理由是"群是项目边界，不是通知渠道"。但
// **单 Worker 任务根本不建群**（群只用于多 Worker 协作），于是路由派出去之后
// 再也收不到完成报告：路由页永远停在"已派 X 了，它正在做"，用户看到的就是
// 回复一句就完事。回执的去处本来就该是**发起工单的那个会话**（tk.SessionID），
// 群只是其中一种场景。
//
// 所以这条测试现在守的是新契约：无群照样投递，目标是发起会话。
func TestFinishAttemptNoGroupStillNoticesSession(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_ng_" + randomSuffix(t)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM outbox WHERE owner=$1`, owner)
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})
	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_ng", Title: "无群", Goal: "目标", Status: ticket.StatusRunning,
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	exec := NewExecutor(core, nil, nil)
	if err := exec.FinishAttemptByStatus(ctx, bindingFor(row.ID, row.ID+"-a1"), "failed", "", "boom"); err != nil {
		t.Fatalf("finish: %v", err)
	}
	pending, _ := store.ListPendingOutbox(ctx, core.db, owner, 10)
	if len(pending) != 1 {
		t.Fatalf("无群工单也应产生回执（否则路由收不到完成报告），got %d", len(pending))
	}
	if pending[0].SessionID != "s_ng" {
		t.Errorf("回执应投给发起会话，got %q", pending[0].SessionID)
	}
	if pending[0].GroupID != "" {
		t.Errorf("无群工单的回执不该带群 id，got %q", pending[0].GroupID)
	}
}

// bindingFor 构造"来自工单执行入口"的绑定（TicketDispatch 决定终态路由到工单）。
func bindingFor(ticketID, attemptID string) team.TaskBinding {
	return team.TaskBinding{
		SessionID: "s", TaskID: ticketID, AttemptID: attemptID,
		AttemptNo: 1, TicketDispatch: true,
	}
}
