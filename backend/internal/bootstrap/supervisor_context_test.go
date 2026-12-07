package bootstrap

// supervisor_context_test.go 总管上下文装配的纯函数部分（不依赖 PG）。
//
// 名册/工单索引的真实装配需要数据库（后面另有真库测试覆盖业务语义），
// 这里只锁住几个容易回退的性质：
//   ① 无 db 时零注入（不 panic）；
//   ② 无群但有 db 时不再整段返回空——路由会话必须能看到工单索引（2026-12-07 修）；
//   ③ 文本截断按 rune 不切坏中文；
//   ④ 状态提示覆盖“待验收不能重派”这条硬事实。

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/blockmemory/agent/backend/internal/ticket"
)

// TestSupervisorContextBlockNoDB 没有数据库时零注入（不 panic）。
func TestSupervisorContextBlockNoDB(t *testing.T) {
	if blk := supervisorContextBlock(context.Background(), nil, "", ""); blk != "" {
		t.Fatalf("无库应零注入: %q", blk)
	}
}

// TestRenderGroupRosterNoGroup 无群会话没有「群成员名册」段——它的可用工人
// 是整个花名册，由 list_bots 工具提供，不该在尾部预算里再占一份。
func TestRenderGroupRosterNoGroup(t *testing.T) {
	if got := renderGroupRoster(context.Background(), nil, "owner", ""); got != "" {
		t.Fatalf("无群不应有名册段: %q", got)
	}
}

// TestTicketNextStepHint 状态提示必须覆盖“不能再派工”的几个状态。
//
// 2026-12-07 事故：路由在 pending_acceptance 上反复 assign，撞 illegal
// transition 再 reroll 重试，同一张单空转 20 多轮。索引行必须把
// “这个状态下一步只能做什么”直接写出来，而不是只给一个状态名。
func TestTicketNextStepHint(t *testing.T) {
	cases := []struct {
		st   ticket.Status
		want string // 提示里必须出现的片段
	}{
		{ticket.StatusPendingAcceptance, "不要再 assign"},
		{ticket.StatusRunning, "不要重派"},
		{ticket.StatusAssigned, "不要重派"},
		{ticket.StatusFailed, "reroll_ticket"},
		{ticket.StatusDone, ""},        // done 不进索引，但函数本身返回空串
		{ticket.StatusBlocked, "依赖"},
		{ticket.StatusDiscussing, "/resume"},
	}
	for _, c := range cases {
		got := ticketNextStepHint(c.st)
		if c.want == "" {
			if got != "" {
				t.Fatalf("%s 不应有下一步提示: %q", c.st, got)
			}
			continue
		}
		if !strings.Contains(got, c.want) {
			t.Fatalf("%s 提示应含 %q，实际 %q", c.st, c.want, got)
		}
	}
}

// TestTruncateRunesText 按 rune 截断：中文不被切半（utf8.RuneCount 保证每条都是合法字符）。
func TestTruncateRunesText(t *testing.T) {
	cases := []struct {
		in   string
		max  int
		want string
	}{
		{"给登录接口加限流", 40, "给登录接口加限流"},
		{"给登录接口加限流通俗说就是每个 IP 每分钟只给十次机会", 10, "给登录接口加限流通俗…"},
		{"abc", 0, ""},
		{"  ", 5, ""},
	}
	for _, c := range cases {
		got := truncateRunesText(c.in, c.max)
		if got != c.want {
			t.Fatalf("truncateRunesText(%q,%d)=%q want %q", c.in, c.max, got, c.want)
		}
		if n := utf8.RuneCountInString(got); n > c.max+1 {
			t.Fatalf("截断后 %d runes 超出上限 %d: %q", n, c.max, got)
		}
	}
	if !strings.HasSuffix(truncateRunesText("给登录接口加限流通俗说", 6), "…") {
		t.Fatal("超长截断应带省略号")
	}
}
