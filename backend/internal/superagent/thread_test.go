package superagent

// thread_test.go @ Bot 寻址与工单线程视图（批次 D1/D2）的真库用例。
//
// 寻址的失败模式都是"投给了错的人"而不是"报错"：把「@测试助手小号」的消息投给
// 「测试助手」、或者在两张在办单里挑了已经验收的那张。这类错误没有异常，只能靠
// "谁收到了"来断言，所以这里直接验解析结果。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

func seedMemberBot(t *testing.T, core *Core, owner, groupID, botID, name string, enabled bool) {
	t.Helper()
	if err := store.EnsureBotsSchema(context.Background(), core.db); err != nil {
		t.Fatalf("bots schema: %v", err)
	}
	if err := store.UpsertBot(context.Background(), core.db, store.BotRow{
		ID: botID, Owner: owner, Name: name, Duties: "执行", Enabled: enabled, MaxParallel: 1,
	}); err != nil {
		t.Fatalf("播种 Bot %s: %v", botID, err)
	}
	if err := store.AddGroupMember(context.Background(), core.db, groupID, botID, owner, ""); err != nil {
		t.Fatalf("拉进群 %s: %v", botID, err)
	}
}

func TestResolveMention(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_mn_" + randomSuffix(t)
	groupID := "g_mn_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	botA := "bot_mn_a_" + randomSuffix(t)
	botB := "bot_mn_ab_" + randomSuffix(t) // 名字是 A 的超集，用来验最长优先
	seedMemberBot(t, core, owner, groupID, botA, "测试助手", true)
	seedMemberBot(t, core, owner, groupID, botB, "测试助手小号", true)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM bot_group_members WHERE group_id=$1`, groupID)
		_, _ = core.db.Exec(`DELETE FROM bots WHERE owner=$1`, owner)
		_, _ = core.db.Exec(`DELETE FROM bot_groups WHERE id=$1`, groupID)
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	mk := func(botID string, status ticket.Status, title string) *store.TicketRow {
		t.Helper()
		row, err := core.CreateTicket(ctx, ticket.Ticket{
			Owner: owner, SessionID: "s_mn", GroupID: groupID, BotID: botID,
			Title: title, Goal: "x", Status: status,
		})
		if err != nil {
			t.Fatalf("建单 %s: %v", title, err)
		}
		return row
	}

	// 1) 不是 @ 消息：返回 nil（调用方继续走模型）
	if res, err := ResolveMention(ctx, core, owner, groupID, "帮我看下这张单"); err != nil || res != nil {
		t.Fatalf("非 @ 消息不该被寻址: res=%+v err=%v", res, err)
	}

	// 2) 名字超集优先：@测试助手小号 必须投给小号，不能投给「测试助手」
	res, err := ResolveMention(ctx, core, owner, groupID, "@测试助手小号 结果不对")
	if err != nil {
		t.Fatalf("解析: %v", err)
	}
	if res.BotID != botB || res.BotName != "测试助手小号" {
		t.Fatalf("最长名字优先失败: %+v", res)
	}
	if res.Body != "结果不对" {
		t.Errorf("正文应剥掉 @ 前缀，got %q", res.Body)
	}

	// 3) 名字后面接着别的字（@测试助手啊啊）不算命中 → 候选名单
	if _, err := ResolveMention(ctx, core, owner, groupID, "@测试助手啊啊 在吗"); !errors.Is(err, ErrBotNotInGroup) {
		t.Fatalf("名字边界判定失效: %v", err)
	} else {
		res, _ = ResolveMention(ctx, core, owner, groupID, "@不存在 在吗")
		if res == nil || len(res.Candidates) != 2 {
			t.Errorf("解析失败要回候选名单，got %+v", res)
		}
	}

	// 4) 无在办单：Bot 在群里但没活 → 空 TicketID（不是错误）
	res, err = ResolveMention(ctx, core, owner, groupID, "@测试助手 加油")
	if err != nil {
		t.Fatalf("解析: %v", err)
	}
	if res.TicketID != "" {
		t.Errorf("没有在办单时不该挑一张出来: %+v", res)
	}

	// 5) 多张在办单：running 才是"此刻的对话现场"（不是最先建的那张）
	mkStale := mk(botA, ticket.StatusPendingAcceptance, "待验收的单")
	mkRunning := mk(botA, ticket.StatusRunning, "正在跑的单")
	mk(botA, ticket.StatusDone, "已完成的单")
	res, err = ResolveMention(ctx, core, owner, groupID, "@测试助手 数字不对，重数")
	if err != nil {
		t.Fatalf("解析: %v", err)
	}
	if res.TicketID != mkRunning.ID {
		t.Errorf("多张在办单应挑 running 那张（%s），实际 %s（stale=%s）",
			mkRunning.ID, res.TicketID, mkStale.ID)
	}

	// 6) 停用的 Bot 不算成员（禁用后 @ 它应当解析失败）
	if err := store.UpsertBot(ctx, core.db, store.BotRow{
		ID: botB, Owner: owner, Name: "测试助手小号", Duties: "执行", Enabled: false, MaxParallel: 1,
	}); err != nil {
		t.Fatalf("停用 Bot: %v", err)
	}
	if _, err := ResolveMention(ctx, core, owner, groupID, "@测试助手小号 在吗"); !errors.Is(err, ErrBotNotInGroup) {
		t.Fatalf("已停用的 Bot 不该被寻址，got %v", err)
	}
}

// 线程视图要给出"可投递的执行者"：最近一次尝试的 agent_id（空 = 还没跑过）。
func TestThreadViewAgentID(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_tv_" + randomSuffix(t)
	groupID := "g_tv_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_attempts WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})
	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_tv", GroupID: groupID, Title: "线程", Goal: "x",
		Status: ticket.StatusRunning, BotID: "bot_tv",
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}

	// 没跑过 → 没有执行者
	snap, err := ThreadView(ctx, core, row.ID)
	if err != nil {
		t.Fatalf("ThreadView: %v", err)
	}
	if snap.AgentID != "" || snap.Directable {
		t.Errorf("还没跑过的单不该有可投递 agent: %+v", snap)
	}

	// 两次尝试：取最近一次（attempt_no 大的那个）
	for _, a := range []struct {
		id  string
		no  int
		aID string
	}{{row.ID + "-a1", 1, "s_tv/bot:bot_tv-1"}, {row.ID + "-a2", 2, "s_tv/bot:bot_tv-2"}} {
		if err := store.InsertTicketAttempt(ctx, core.db, store.TicketAttemptRow{
			ID: a.id, TicketID: row.ID, AttemptNo: a.no, BotID: "bot_tv", Status: "done",
		}); err != nil {
			t.Fatalf("插尝试: %v", err)
		}
		if err := store.AttachAttemptAgent(ctx, core.db, a.id, a.aID); err != nil {
			t.Fatalf("绑 agent: %v", err)
		}
	}
	snap, err = ThreadView(ctx, core, row.ID)
	if err != nil {
		t.Fatalf("ThreadView: %v", err)
	}
	if snap.AgentID != "s_tv/bot:bot_tv-2" {
		t.Errorf("应取最近一次尝试的 agent（-2），got %q", snap.AgentID)
	}
	if len(snap.Attempts) != 2 {
		t.Errorf("尝试链应完整返回，got %d", len(snap.Attempts))
	}
	if !snap.Directable {
		t.Error("有执行者就可投递")
	}
}

// 空 text / 只有 @：不当成寻址（否则用户想打个 @ 就被当成命令吃掉）。
func TestResolveMentionBareAt(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	for _, text := range []string{"@", "@ 你好", ""} {
		res, err := ResolveMention(context.Background(), core, "u_x", "g_x", text)
		if res != nil || err != nil {
			t.Errorf("%q 不该被当成 @ 寻址: res=%+v err=%v", text, res, err)
		}
	}
	_ = strings.TrimSpace // 保持 imports 稳定
}
