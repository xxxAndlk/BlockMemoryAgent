package superagent

// gate_exec_test.go 控制命令执行器（B5）的真库用例。
//
// 这些命令必须在**状态机层**验证，而不是只验 Route 的分流：用户说 /accept 之后
// 工单到底到没到 done，是这批的核心断言（此前没有任何路径能到 done）。

import (
	"context"
	"errors"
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

// 退回返工必须**自动重派**：只把单退到 ready，没有任何人（尤其没有模型轮次）
// 会再 assign，工单就停在"已退回、没人管"（2026-12-04 真跑实证：attempt 2 的
// ready 单挂了 120 秒）。接单 Bot 已经记在 tickets.bot_id 上，重派是确定性续跑。
func TestGateReturnRedispatch(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_ret_" + randomSuffix(t)
	groupID := "g_ret_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM ticket_attempts WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	// 待验收的单（带接单 Bot）
	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_ret", GroupID: groupID,
		Title: "统计文件", Goal: "数 .go", Status: ticket.StatusPendingAcceptance, BotID: "bot_x",
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	var gotTicket, gotSeed string
	gate := NewGate()
	gate.Redispatch = func(_ context.Context, ticketID, seed string) error {
		gotTicket, gotSeed = ticketID, seed
		return nil
	}
	res := gate.ExecuteCommand(ctx, core, owner, groupID, "/return "+row.ID+" 结果没贴全")
	if !res.Handled || res.Err != nil {
		t.Fatalf("/return: %+v", res)
	}
	if gotTicket != row.ID {
		t.Errorf("应重派 %s，实际 %q", row.ID, gotTicket)
	}
	if !strings.Contains(gotSeed, "结果没贴全") {
		t.Errorf("重派种子应带退回理由（Worker 要知道重做什么），got %q", gotSeed)
	}
	after, err := core.Get(ctx, row.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if after.Status != string(ticket.StatusReady) {
		t.Errorf("退回后状态应为 ready（等重派接手），got %s", after.Status)
	}
	if after.AttemptNo != row.AttemptNo+1 {
		t.Errorf("退回应 attempt+1，got %d → %d", row.AttemptNo, after.AttemptNo)
	}
	if !strings.Contains(res.Reply, "已重新派给") {
		t.Errorf("回复应说明已重派，got %q", res.Reply)
	}
}

// 重派失败不回滚 ready（ready 是事实），但要在回复里说清楚——否则用户以为
// 退回后 Bot 正在重做，实际上单子躺着没人动。
func TestGateReturnRedispatchFailureKeepsReady(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_rf_" + randomSuffix(t)
	groupID := "g_rf_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})
	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_rf", GroupID: groupID,
		Title: "统计文件", Goal: "数 .go", Status: ticket.StatusPendingAcceptance, BotID: "bot_x",
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	gate := NewGate()
	gate.Redispatch = func(context.Context, string, string) error {
		return errors.New("派发通道不可用")
	}
	res := gate.ExecuteCommand(ctx, core, owner, groupID, "/return "+row.ID+" 重做")
	if !res.Handled {
		t.Fatalf("/return 应被消费: %+v", res)
	}
	if !strings.Contains(res.Reply, "重新派发失败") {
		t.Errorf("回复应说明重派失败，got %q", res.Reply)
	}
	after, _ := core.Get(ctx, row.ID)
	if after.Status != string(ticket.StatusReady) {
		t.Errorf("重派失败也应停在 ready（不回到 pending_acceptance），got %s", after.Status)
	}

	// 没有接单 Bot：不调重派，回复说明停在待派发。
	row2, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_rf", GroupID: groupID,
		Title: "没人接", Goal: "x", Status: ticket.StatusPendingAcceptance,
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	called := false
	gate.Redispatch = func(context.Context, string, string) error { called = true; return nil }
	res = gate.ExecuteCommand(ctx, core, owner, groupID, "/return "+row2.ID)
	if called {
		t.Error("没有接单 Bot 时不该调重派")
	}
	if !strings.Contains(res.Reply, "待派发") {
		t.Errorf("回复应说明停在待派发，got %q", res.Reply)
	}
}

// 讨论模式开关（D3）：/discuss 把单推到 discussing（Worker 从此只能只读+协作），
// /resume 推回 running，两次都要通知 Worker（否则它只能靠下一轮系统提示猜）。
func TestGateDiscussResume(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_ds_" + randomSuffix(t)
	groupID := "g_ds_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})
	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_ds", GroupID: groupID,
		Title: "讨论", Goal: "改标题", Status: ticket.StatusRunning, BotID: "bot_x",
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}

	var notices []string
	gate := NewGate()
	gate.NotifyWorker = func(_ context.Context, ticketID, text string) error {
		if ticketID != row.ID {
			t.Errorf("通知应发到这张单，got %q", ticketID)
		}
		notices = append(notices, text)
		return nil
	}

	res := gate.ExecuteCommand(ctx, core, owner, groupID, "/discuss")
	if !res.Handled || res.Err != nil {
		t.Fatalf("/discuss: %+v", res)
	}
	after, _ := core.Get(ctx, row.ID)
	if after.Status != string(ticket.StatusDiscussing) {
		t.Errorf("/discuss 后应 discussing，got %s", after.Status)
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "讨论") {
		t.Errorf("应通知 Worker 进入讨论，got %v", notices)
	}

	res = gate.ExecuteCommand(ctx, core, owner, groupID, "/resume")
	if !res.Handled || res.Err != nil {
		t.Fatalf("/resume: %+v", res)
	}
	after, _ = core.Get(ctx, row.ID)
	if after.Status != string(ticket.StatusRunning) {
		t.Errorf("/resume 后应 running，got %s", after.Status)
	}
	if len(notices) != 2 || !strings.Contains(notices[1], "继续") {
		t.Errorf("应通知 Worker 恢复执行，got %v", notices)
	}

	// 不是 running/discussing 的单不能开讨论（状态机自己会拒，命令层要把原因回给用户）
	pend, _ := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_ds", GroupID: groupID,
		Title: "待验收", Goal: "x", Status: ticket.StatusPendingAcceptance,
	})
	res = gate.ExecuteCommand(ctx, core, owner, groupID, "/discuss "+pend.ID)
	if res.Err == nil {
		t.Error("待验收的单不该能进讨论模式")
	}
	if !strings.Contains(res.Reply, "未执行") {
		t.Errorf("拒绝原因应回给用户，got %q", res.Reply)
	}

	// 通知失败不撤销状态（状态是事实），但要在回复里说清楚
	row2, _ := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_ds", GroupID: groupID,
		Title: "通知失败", Goal: "x", Status: ticket.StatusRunning,
	})
	gate.NotifyWorker = func(context.Context, string, string) error { return errors.New("投递通道不可用") }
	res = gate.ExecuteCommand(ctx, core, owner, groupID, "/discuss "+row2.ID)
	if res.Err != nil {
		t.Fatalf("通知失败不该让命令本身报错: %+v", res)
	}
	if !strings.Contains(res.Reply, "通知 Worker 失败") {
		t.Errorf("回复应说明通知失败，got %q", res.Reply)
	}
	if cur, _ := core.Get(ctx, row2.ID); cur.Status != string(ticket.StatusDiscussing) {
		t.Errorf("通知失败也应停在 discussing，got %s", cur.Status)
	}
}

// 不带参数的 /discuss 候选集是**运行中**的单（不是待验收的单）。
//
// 真跑很容易踩：群里说 `/discuss` 却得到"本群没有待验收的工单"——两个命令的操作
// 对象根本不同，沿用同一个候选集等于让用户按提示去做另一件事。
func TestGateDiscussNoArgUsesRunningSet(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_dn_" + randomSuffix(t)
	groupID := "g_dn_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})
	running, _ := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_dn", GroupID: groupID,
		Title: "在跑", Goal: "x", Status: ticket.StatusRunning,
	})
	gate := NewGate()
	gate.NotifyWorker = func(context.Context, string, string) error { return nil }

	// 只有一张在跑的单 → 不带参数直接作用在它身上
	res := gate.ExecuteCommand(ctx, core, owner, groupID, "/discuss")
	if res.Err != nil {
		t.Fatalf("/discuss 应命中在跑的单: %+v", res)
	}
	if cur, _ := core.Get(ctx, running.ID); cur.Status != string(ticket.StatusDiscussing) {
		t.Errorf("应把在跑的单推进 discussing，got %s", cur.Status)
	}
	// 已在讨论中 → 不带参数再 /discuss 会说"没有符合条件的工单"（候选集是 running）
	res = gate.ExecuteCommand(ctx, core, owner, groupID, "/discuss")
	if !res.Handled {
		t.Error("命令应被消费（不能落回模型）")
	}
	if !strings.Contains(res.Reply, ticket.StatusRunning.Label()) {
		t.Errorf("提示应说明候选集是「%s」，got %q", ticket.StatusRunning.Label(), res.Reply)
	}
	// /resume 不带参数：候选集是 discussing
	if res = gate.ExecuteCommand(ctx, core, owner, groupID, "/resume"); res.Err != nil {
		t.Fatalf("/resume 应命中讨论中的单: %+v", res)
	}
	if cur, _ := core.Get(ctx, running.ID); cur.Status != string(ticket.StatusRunning) {
		t.Errorf("应回到 running，got %s", cur.Status)
	}
}

// `/discuss 先别改文件，跟我说说打算怎么做`：整句是**说明**，不是"第一 token 是引用"。
//
// 真跑实证：按 /return 的"引用 + 理由"切法会回"没找到匹配的工单"，而用户其实只是
// 想对正在跑的那张单说句话。所以解析不出引用时把整句当说明，作用在唯一候选上；
// 候选不唯一就不动（不猜）。
func TestGateDiscussFreeTextNote(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_df_" + randomSuffix(t)
	groupID := "g_df_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})
	one, _ := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_df", GroupID: groupID,
		Title: "在跑", Goal: "x", Status: ticket.StatusRunning,
	})
	var got string
	gate := NewGate()
	gate.NotifyWorker = func(_ context.Context, _, text string) error { got = text; return nil }

	res := gate.ExecuteCommand(ctx, core, owner, groupID, "/discuss 先别改文件，跟我说说打算怎么做")
	if res.Err != nil {
		t.Fatalf("/discuss 带自由文本失败: %+v", res)
	}
	if cur, _ := core.Get(ctx, one.ID); cur.Status != string(ticket.StatusDiscussing) {
		t.Errorf("应把在跑的单推进 discussing，got %s", cur.Status)
	}
	if !strings.Contains(got, "先别改文件") {
		t.Errorf("整句应作为说明带给 Worker，got %q", got)
	}

	// 候选不唯一（两张 running）→ 不猜，提示带 id 再来
	if _, err := core.Transition(ctx, TransitionRequest{
		TicketID: one.ID, To: ticket.StatusRunning, Actor: ticket.ActorHuman, ActorID: "human",
	}); err != nil {
		t.Fatalf("恢复 running: %v", err)
	}
	two, _ := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_df", GroupID: groupID,
		Title: "也在跑", Goal: "y", Status: ticket.StatusRunning,
	})
	res = gate.ExecuteCommand(ctx, core, owner, groupID, "/discuss 随便说点什么")
	if res.Err == nil {
		t.Errorf("两张 running 时不该猜: %+v", res)
	}
	for _, id := range []string{one.ID, two.ID} {
		if cur, _ := core.Get(ctx, id); cur.Status != string(ticket.StatusRunning) {
			t.Errorf("不唯一时不该动任何单，%s 变成了 %s", id, cur.Status)
		}
	}
}
