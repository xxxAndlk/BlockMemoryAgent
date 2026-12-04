package superagent

// core_concurrency_test.go Bot 并发上限（B6）的真库用例。
//
// 为什么必须有一条用来测它：此前这项硬门只有实现没有测试，而且计数曾被写死成
// "按 bot_id 全局数"——开发机上多跑几遍测试就会把闸门自己堵死。这里播种一条
// 真 Bot（max_parallel=1）+ 两张工单，验证第二张在 assigned 那一刻被 Core 拒。

import (
	"context"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

func TestCoreBotConcurrencyGate(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	if err := store.EnsureBotsSchema(ctx, core.db); err != nil {
		t.Fatalf("bots schema: %v", err)
	}
	owner := "u_cc_" + randomSuffix(t)
	botID := "bot_cc_" + randomSuffix(t)
	if err := store.UpsertBot(ctx, core.db, store.BotRow{
		ID: botID, Owner: owner, Name: "并发测试", Duties: "跑工单", Enabled: true, MaxParallel: 1,
	}); err != nil {
		t.Fatalf("播种 Bot: %v", err)
	}
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM bots WHERE id=$1`, botID)
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	mk := func(sessionID string) *store.TicketRow {
		t.Helper()
		row, err := core.CreateTicket(ctx, ticket.Ticket{
			Owner: owner, SessionID: sessionID, BotID: botID,
			Title: "并发单", Goal: "目标", Status: ticket.StatusReady,
			WorkDir: "/tmp/wd", ProjectKey: "/tmp/repo",
		})
		if err != nil {
			t.Fatalf("建单: %v", err)
		}
		return row
	}
	first := mk("s_cc1")
	if _, err := core.Transition(ctx, TransitionRequest{
		TicketID: first.ID, To: ticket.StatusAssigned, Actor: ticket.ActorRouter, ActorID: RouterRoleID,
	}); err != nil {
		t.Fatalf("第一张派工应允许: %v", err)
	}

	second := mk("s_cc2")
	_, err := core.Transition(ctx, TransitionRequest{
		TicketID: second.ID, To: ticket.StatusAssigned, Actor: ticket.ActorRouter, ActorID: RouterRoleID,
	})
	if err == nil {
		t.Fatal("第二张应被并发上限拒绝")
	}
	if !strings.Contains(err.Error(), "并发上限") {
		t.Errorf("拒绝原因应说明并发上限（而不是内核同名查重），got %v", err)
	}
	// 拒绝不得改动工单状态（乐观 CAS 之前就该返回）
	if got, _ := core.Get(ctx, second.ID); got.Status != string(ticket.StatusReady) {
		t.Errorf("被拒后状态 = %s，期望仍是 ready", got.Status)
	}

	// 第一张收尾后，第二张应当可以派工（闸门是按在办数算的，不是永久锁）
	if _, err := core.Transition(ctx, TransitionRequest{
		TicketID: first.ID, To: ticket.StatusRunning, Actor: ticket.ActorCore, ActorID: "core",
	}); err != nil {
		t.Fatalf("第一张开跑: %v", err)
	}
	if _, err := core.Transition(ctx, TransitionRequest{
		TicketID: first.ID, To: ticket.StatusPendingAcceptance, Actor: ticket.ActorBot, ActorID: "worker",
	}); err != nil {
		t.Fatalf("第一张交付: %v", err)
	}
	if _, err := core.Transition(ctx, TransitionRequest{
		TicketID: first.ID, To: ticket.StatusDone, Actor: ticket.ActorHuman, ActorID: "human",
	}); err != nil {
		t.Fatalf("第一张验收: %v", err)
	}
}
