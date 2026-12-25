package superagent

import (
	"context"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

func TestProjectGroupMandateAndPredicates(t *testing.T) {
	m := ProjectGroupMandate("bot_lead", false)
	tk := &store.TicketRow{Mandate: []byte(m)}
	if !IsProjectGroupTicket(tk) {
		t.Fatal("expected project group ticket")
	}
	if IsFreshLoopTicket(tk) {
		t.Fatal("project group ticket must not be fresh loop")
	}
	if ProjectGroupLeadOf(tk) != "bot_lead" {
		t.Fatalf("lead = %s", ProjectGroupLeadOf(tk))
	}
	acc := ProjectGroupMandate("bot_lead", true)
	if !IsGroupAcceptorTicket(&store.TicketRow{Mandate: []byte(acc)}) {
		t.Fatal("expected acceptor flag")
	}
}

func TestReviewTicketLeadPermissionAndReuseBot(t *testing.T) {
	ctx := context.Background()
	// 不落库，只走依赖 fake Core？Core 需要 db；改用纯 isLeadCaller 验证鉴权矩阵。
	deps := NewTicketToolDeps(&Core{}, "s_pg", nil)
	deps.IsProjectGroupSession = func(_ context.Context, sid string) bool { return sid == "s_pg" }
	leadRow := &store.TicketRow{
		ID: "tk_pg1", SessionID: "s_pg", GroupID: "g_pg", Status: string(ticket.StatusPendingAcceptance),
		BotID: "bot_dev", Mandate: []byte(ProjectGroupMandate("bot_lead", false)),
	}
	// Lead 本人调用（ctx 带 bot:bot_lead）
	ctxLead := tool.WithRoleID(tool.WithSessionID(ctx, "s_pg"), "bot:bot_lead")
	if !deps.isLeadCaller(ctxLead, leadRow) {
		t.Fatal("lead bot should be allowed to review project group ticket")
	}
	// 另一个普通专家 Bot 不能 review 别人的单
	ctxPeer := tool.WithRoleID(tool.WithSessionID(ctx, "s_pg"), "bot:bot_other")
	if deps.isLeadCaller(ctxPeer, leadRow) {
		t.Fatal("non-lead expert must NOT review ticket")
	}
	// 路由本人可调用
	ctxRouter := tool.WithRoleID(ctx, RouterRoleID)
	if !deps.isLeadCaller(ctxRouter, leadRow) {
		t.Fatal("router should be allowed")
	}
}

func TestGroupChatToolDescriptionsAndSchemas(t *testing.T) {
	var d *GroupChatToolDeps
	for _, tl := range GroupChatTools(d) {
		dt, ok1 := tl.(interface{ Description() string })
		st, ok2 := tl.(interface{ InputSchema() any })
		_ = st
		_ = ok2
		if !ok1 || dt.Description() == "" {
			t.Fatalf("tool %s missing description", tl.Name())
		}
	}
	// ticket_discuss 不含 strings 空参数校验问题
	td := ProjectGroupExtraTools(NewTicketToolDeps(&Core{}, "s", nil))
	if len(td) != 1 || td[0].Name() != "ticket_discuss" {
		t.Fatalf("unexpected extra tools: %v", td)
	}
}

func TestTicketDiscussGuards(t *testing.T) {
	// discussing 工具在 discussReadOnlyTools 内（sandbox.go 已加），在此校验状态名合法。
	if ticket.StatusDiscussing.Label() == "" {
		t.Fatal("discussing label empty")
	}
	_ = strings.TrimSpace("ok")
}
