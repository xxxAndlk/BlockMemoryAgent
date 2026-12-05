package superagent

// resident_test.go 常驻任务（S6，2026-12-06）。
//
// 三条硬性质：
//  1. 常驻任务**不进 pending_acceptance**（它没有"交付"这个动作，跑着就是正常）；
//  2. 停止是**显式动作**（/stop 只认 running 集合；不设超时自动停）；
//  3. 重启自恢复（对账的例外；幂等键防重复起）。

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// TestStatusStopped_IsTerminalButNotActive stopped 的四处同步必须齐。
//
// 漏改 IsActive 的后果最隐蔽：停止的任务继续占着 Bot 的 max_parallel，
// 那个 Bot 再也派不进新单，而且没有任何报错。
func TestStatusStopped_IsTerminalButNotActive(t *testing.T) {
	s := ticket.StatusStopped
	if !s.Valid() {
		t.Error("stopped 必须是合法状态（Valid 漏加 → 状态机拒绝所有相关迁移）")
	}
	if !s.IsTerminal() {
		t.Error("stopped 是终态（停止是显式动作，不自动复活；复活走显式迁移边）")
	}
	if s.IsActive() {
		t.Error("stopped **不占** Worker 槽位——占了会让那个 Bot 再也派不进新单")
	}
	if s.Label() == string(s) {
		t.Error("stopped 需要中文标签（前端与日志都用它）")
	}
}

// TestTransition_RunningStopped 停止与复活的迁移边存在且被允许。
func TestTransition_RunningStopped(t *testing.T) {
	// running → stopped（人/路由显式停止）
	if !ticket.CanTransit(ticket.StatusRunning, ticket.StatusStopped, ticket.ActorHuman) {
		t.Error("running → stopped 必须允许（/stop 的全部意义）")
	}
	// stopped → running（重新启动，不是重新派工：attempt_no 不递增）
	if !ticket.CanTransit(ticket.StatusStopped, ticket.StatusRunning, ticket.ActorHuman) {
		t.Error("stopped → running 必须允许（停一下之后还能再起）")
	}
	// stopped → cancelled（停了再取消也是正当的）
	if !ticket.CanTransit(ticket.StatusStopped, ticket.StatusCancelled, ticket.ActorHuman) {
		t.Error("stopped → cancelled 必须允许")
	}
}

// TestTicketKind_IsResident 空值按 once 处理（存量行零影响）。
func TestTicketKind_IsResident(t *testing.T) {
	cases := []struct {
		kind string
		want bool
	}{
		{"", false},           // 存量行
		{"once", false},       // 显式一次性
		{"resident", true},    // 常驻
		{"  resident  ", true}, // 去空白
		{"RESIDENT", false},   // 大小写不宽容（值域是我们自己定的）
	}
	for _, c := range cases {
		tk := ticket.Ticket{Kind: c.kind}
		if got := tk.IsResident(); got != c.want {
			t.Errorf("IsResident(%q) = %v, want %v", c.kind, got, c.want)
		}
	}
}

// TestTicketKind_ColumnRoundTrip ticket_kind 列真的落库与读回（真库）。
func TestTicketKind_ColumnRoundTrip(t *testing.T) {
	if os.Getenv("TICKET_TEST_PG_DSN") == "" {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库")
	}
	ctx := context.Background()
	owner := "u_rk_" + randomSuffix(t)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	resident, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, Title: "监听微信群", Goal: "持续监听", SessionID: "s_rk",
		Status: ticket.StatusBacklog, Kind: ticket.KindResident,
	})
	if err != nil {
		t.Fatalf("建常驻单失败: %v", err)
	}
	if resident.TicketKind != ticket.KindResident {
		t.Errorf("ticket_kind 应为 resident, got %q", resident.TicketKind)
	}

	// 不传 Kind → 落 once（存量调用方零影响）。
	once, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, Title: "一次性", Goal: "做完就完", SessionID: "s_rk",
		Status: ticket.StatusBacklog,
	})
	if err != nil {
		t.Fatalf("建一次性单失败: %v", err)
	}
	if once.TicketKind != "once" {
		t.Errorf("缺省应为 once, got %q", once.TicketKind)
	}
}

// TestGateStop 显式停止：running → stopped，且只认 running 集合。
func TestGateStop(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_stop_" + randomSuffix(t)
	groupID := "g_stop_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	running, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_stop", GroupID: groupID,
		Title: "在跑的常驻单", Goal: "监听", Status: ticket.StatusRunning,
		Kind: ticket.KindResident,
	})
	if err != nil {
		t.Fatalf("建单失败: %v", err)
	}
	gate := NewGate()
	gate.NotifyWorker = func(context.Context, string, string) error { return nil }

	// 不带参数：唯一在跑的单被停。
	res := gate.ExecuteCommand(ctx, core, owner, groupID, "/stop")
	if res.Err != nil {
		t.Fatalf("/stop 应命中在跑的单: %+v", res)
	}
	cur, _ := core.Get(ctx, running.ID)
	if cur.Status != string(ticket.StatusStopped) {
		t.Fatalf("应变成 stopped，got %s", cur.Status)
	}

	// 再 /stop：候选集是 running，现在没有 → 明确说明（不猜）。
	res = gate.ExecuteCommand(ctx, core, owner, groupID, "/stop")
	if !res.Handled {
		t.Error("命令应被消费（不能落回模型）")
	}
	if !strings.Contains(res.Reply, ticket.StatusRunning.Label()) {
		t.Errorf("提示应说明候选集是「%s」，got %q", ticket.StatusRunning.Label(), res.Reply)
	}
}

// TestReconcileResidentRecovery 对账把常驻 running 单标出来（其余只记审计）。
func TestReconcileResidentRecovery(t *testing.T) {
	if os.Getenv("TICKET_TEST_PG_DSN") == "" {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库")
	}
	ctx := context.Background()
	owner := "u_rec_" + randomSuffix(t)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM ticket_attempts WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	// 常驻 + running（中断后应恢复）
	resident, _ := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, Title: "常驻", Goal: "监听", SessionID: "s_rec",
		Status: ticket.StatusRunning, Kind: ticket.KindResident,
	})
	// 一次性 + running（中断后只记审计，不恢复）
	once, _ := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, Title: "一次性", Goal: "干活", SessionID: "s_rec",
		Status: ticket.StatusRunning,
	})
	// 两张都要有未收尾的 attempt，才会被"unfinished"判定看见。
	for _, id := range []string{resident.ID, once.ID} {
		if err := store.InsertTicketAttempt(ctx, core.db, store.TicketAttemptRow{
			ID: id + "-a1", TicketID: id, AttemptNo: 1, Status: "running", BotID: "bot_x",
		}); err != nil {
			t.Fatalf("插入 attempt: %v", err)
		}
	}

	got := ReconcileOpenTickets(ctx, core.db, owner)
	found := map[string]bool{}
	for _, id := range got.Resident {
		found[id] = true
	}
	if !found[resident.ID] {
		t.Errorf("常驻 running 单应被标为可恢复，got %v", got.Resident)
	}
	if found[once.ID] {
		t.Errorf("一次性单不该被标为可恢复（重跑会覆盖产物），got %v", got.Resident)
	}
	// 一次性那张仍要记审计（不是静默忽略）。
	var n int
	_ = core.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ticket_events WHERE ticket_id=$1 AND kind='runtime_suspect'`, once.ID).Scan(&n)
	if n == 0 {
		t.Error("一次性 running 单应留一条 runtime_suspect 审计")
	}
}
