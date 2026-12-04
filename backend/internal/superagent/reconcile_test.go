package superagent

// reconcile_test.go 启动对账：只记审计、不改状态。
//
// 这条纪律很关键：进程被杀时 Worker 可能干了一半。重置 ready 会重跑同一张单
//（覆盖产物、白烧 token），判 failed 又可能冤杀已干完的单。

import (
	"context"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

func TestReconcileOpenTicketsOnlyAnnotates(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_rec_" + randomSuffix(t)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM ticket_attempts WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_rec", Title: "中断的活", Goal: "目标",
		Status: ticket.StatusRunning, BotID: coreTestBotID,
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	if err := store.InsertTicketAttempt(ctx, core.db, store.TicketAttemptRow{
		ID: row.ID + "-a1", TicketID: row.ID, AttemptNo: 1, Status: "dispatched",
	}); err != nil {
		t.Fatalf("attempt: %v", err)
	}

	res := ReconcileOpenTickets(ctx, core.db, owner)
	if res.Scanned != 1 || res.Suspect != 1 {
		t.Fatalf("对账结果 = %+v，期望 scanned=1 suspect=1", res)
	}
	// 状态必须原样
	if got, _ := core.Get(ctx, row.ID); got.Status != string(ticket.StatusRunning) {
		t.Fatalf("对账不得改状态，got %s", got.Status)
	}
	events, err := store.ListTicketEvents(ctx, core.db, row.ID, 0, 50)
	if err != nil {
		t.Fatalf("读事件: %v", err)
	}
	var found bool
	for _, ev := range events {
		if ev.Kind == "runtime_suspect" && strings.Contains(string(ev.Detail), "未改动状态") {
			found = true
		}
	}
	if !found {
		t.Error("应落一条 runtime_suspect 审计（带「未改动状态」说明）")
	}

	// 已收尾的尝试不算 suspect
	if err := store.FinishTicketAttempt(ctx, core.db, row.ID+"-a1", "done", "完成", 0); err != nil {
		t.Fatalf("收尾 attempt: %v", err)
	}
	if res := ReconcileOpenTickets(ctx, core.db, owner); res.Suspect != 0 {
		t.Errorf("attempt 已收尾时不应再报 suspect，got %d", res.Suspect)
	}
}
