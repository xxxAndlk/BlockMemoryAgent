package superagent

// gate_exec_test.go 控制命令执行器（B5）的真库用例。
//
// 这些命令必须在**状态机层**验证，而不是只验 Route 的分流：用户说 /accept 之后
// 工单到底到没到 done，是这批的核心断言（此前没有任何路径能到 done）。

import (
	"context"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

func TestGateExecuteCommand_AcceptReturnCancelStatus(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	gate := NewGate()
	owner := "u_cmd_" + randomSuffix(t)
	groupID := "g_cmd_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM ticket_attempts WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	mk := func(status ticket.Status) *store.TicketRow {
		t.Helper()
		row, err := core.CreateTicket(ctx, ticket.Ticket{
			Owner: owner, SessionID: "s_cmd", GroupID: groupID,
			Title: "限流接口", Goal: "给登录接口加限流", Status: status,
		})
		if err != nil {
			t.Fatalf("建单: %v", err)
		}
		return row
	}

	// /status 不带参数：只读，列出本群在办
	if res := gate.ExecuteCommand(ctx, core, owner, groupID, "/status"); !res.Handled || res.Err != nil {
		t.Fatalf("/status: %+v", res)
	} else if !strings.Contains(res.Reply, "本群") {
		t.Errorf("/status 回复不像状态列表: %q", res.Reply)
	}

	// /accept：待验收 → done（**这是唯一能到 done 的路径**）
	row := mk(ticket.StatusBacklog)
	for _, step := range []struct {
		to    ticket.Status
		actor ticket.ActorType
	}{
		{ticket.StatusReady, ticket.ActorCore},
		{ticket.StatusAssigned, ticket.ActorCore},
		{ticket.StatusRunning, ticket.ActorCore},
		{ticket.StatusPendingAcceptance, ticket.ActorBot},
	} {
		if _, err := core.Transition(ctx, TransitionRequest{
			TicketID: row.ID, To: step.to, Actor: step.actor, ActorID: "core",
		}); err != nil {
			t.Fatalf("准备到 %s: %v", step.to, err)
		}
	}
	res := gate.ExecuteCommand(ctx, core, owner, groupID, "/accept "+row.ID)
	if res.Err != nil {
		t.Fatalf("/accept: %+v", res)
	}
	got, _ := core.Get(ctx, row.ID)
	if got.Status != string(ticket.StatusDone) {
		t.Errorf("/accept 后状态 = %s，期望 done", got.Status)
	}

	// /return：待验收 → ready，尝试号 +1
	row2 := mk(ticket.StatusBacklog)
	for _, step := range []struct {
		to    ticket.Status
		actor ticket.ActorType
	}{
		{ticket.StatusReady, ticket.ActorCore},
		{ticket.StatusAssigned, ticket.ActorCore},
		{ticket.StatusRunning, ticket.ActorCore},
		{ticket.StatusPendingAcceptance, ticket.ActorBot},
	} {
		if _, err := core.Transition(ctx, TransitionRequest{
			TicketID: row2.ID, To: step.to, Actor: step.actor, ActorID: "core",
		}); err != nil {
			t.Fatalf("准备到 %s: %v", step.to, err)
		}
	}
	res = gate.ExecuteCommand(ctx, core, owner, groupID, "/return "+row2.ID+" 标题太宽")
	if res.Err != nil {
		t.Fatalf("/return: %+v", res)
	}
	got2, _ := core.Get(ctx, row2.ID)
	if got2.Status != string(ticket.StatusReady) || got2.AttemptNo != 2 {
		t.Errorf("/return 后 status=%s attempt=%d，期望 ready/2", got2.Status, got2.AttemptNo)
	}

	// /cancel：ready → cancelled
	res = gate.ExecuteCommand(ctx, core, owner, groupID, "/cancel "+row2.ID)
	if res.Err != nil {
		t.Fatalf("/cancel: %+v", res)
	}
	got3, _ := core.Get(ctx, row2.ID)
	if got3.Status != string(ticket.StatusCancelled) {
		t.Errorf("/cancel 后状态 = %s，期望 cancelled", got3.Status)
	}

	// 未登记命令不当命令处理（否则 /tmp/x 这种路径会被吞）
	if res := gate.ExecuteCommand(ctx, core, owner, groupID, "/tmp/some/path"); res.Handled {
		t.Error("未登记命令应返回 Handled=false")
	}
}

// 不带 id：本群只有一张待验收单时直接用它；多张时列候选而不是猜。
func TestGateExecuteCommand_NoArgAmbiguity(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	gate := NewGate()
	owner := "u_amb_" + randomSuffix(t)
	groupID := "g_amb_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	// 零张：明确说没有
	if res := gate.ExecuteCommand(ctx, core, owner, groupID, "/accept"); res.Err != nil || !strings.Contains(res.Reply, "没有") {
		t.Errorf("零张时回复 = %q", res.Reply)
	}

	// 一张：直接用
	row, _ := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_amb", GroupID: groupID,
		Title: "一张单", Goal: "目标", Status: ticket.StatusPendingAcceptance,
	})
	if res := gate.ExecuteCommand(ctx, core, owner, groupID, "/accept"); res.Err != nil {
		t.Fatalf("单张时 /accept 应直接生效: %+v", res)
	}
	if got, _ := core.Get(ctx, row.ID); got.Status != string(ticket.StatusDone) {
		t.Errorf("单张 /accept 后状态 = %s", got.Status)
	}

	// 两张：拒绝猜（提示带 id）
	_, _ = core.CreateTicket(ctx, ticket.Ticket{Owner: owner, SessionID: "s_amb2", GroupID: groupID, Title: "二", Goal: "目标2", Status: ticket.StatusPendingAcceptance})
	_, _ = core.CreateTicket(ctx, ticket.Ticket{Owner: owner, SessionID: "s_amb3", GroupID: groupID, Title: "三", Goal: "目标3", Status: ticket.StatusPendingAcceptance})
	if res := gate.ExecuteCommand(ctx, core, owner, groupID, "/accept"); !strings.Contains(res.Reply, "请指定") {
		t.Errorf("两张时应当要求指定 id（不猜），reply=%q err=%v", res.Reply, res.Err)
	}
}

// 简短标题/短 id 也能定位工单（群里打字不会粘 20 位 id）。
func TestGateExecuteCommand_ResolveByTitle(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	gate := NewGate()
	owner := "u_t_" + randomSuffix(t)
	groupID := "g_t_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})
	row, _ := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_t", GroupID: groupID,
		Title: "登录接口加限流", Goal: "目标", Status: ticket.StatusPendingAcceptance,
	})
	res := gate.ExecuteCommand(ctx, core, owner, groupID, "/accept 登录接口")
	if res.Err != nil {
		t.Fatalf("按标题定位失败: %+v", res)
	}
	if got, _ := core.Get(ctx, row.ID); got.Status != string(ticket.StatusDone) {
		t.Errorf("按标题 /accept 后状态 = %s", got.Status)
	}
}
