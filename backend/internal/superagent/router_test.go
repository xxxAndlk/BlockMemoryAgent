package superagent

// router_test.go Router 的边界测试。
//
// 这里最重要的不是"提示词写得对不对"（那要靠实跑评估），
// 而是**结构性断言**：Router 的工具面里不能出现任何执行工具。
// 提示词是软约束，模型可以不遵守；工具面是硬约束，注册表层面就拦住了。

import (
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/pkg/enums"
)

// execToolPrefixes 执行类工具的特征前缀/关键词。
//
// 用特征而非常量清单：工具会不断新增（插件一启就多几十个），
// 常量清单必然滞后，而"名字里带 Write/Run/Exec"这类特征更耐久。
var execToolPatterns = []string{
	"write", "edit", "run", "exec", "shell", "command", "delete", "remove",
	"http", "fetch", "browse", "navigate", "click", "type", "screenshot",
	"image", "video", "audio", "generate", "deploy", "commit", "push",
	"install", "mount", "create_file", "patch",
}

// TestRouterToolsHaveNoExecutors Router 工具面必须干净。
//
// 这条测试是 D1「Router 轻量、代码约束不干活」的可执行表达。
// 它失败只有一个原因：有人往 RouterTools 里加了执行工具。
func TestRouterToolsHaveNoExecutors(t *testing.T) {
	for _, tool := range RouterTools {
		low := strings.ToLower(tool)
		for _, bad := range execToolPatterns {
			if strings.Contains(low, bad) {
				t.Errorf("Router 工具面出现了执行类工具 %q（命中特征 %q）——"+
					"Router 不干活，执行必须经工单落到 Bot 手上", tool, bad)
			}
		}
	}
}

// TestRouterToolsExplicitlySafe 白名单正向清单：12 个，且都在。
func TestRouterToolsExplicitlySafe(t *testing.T) {
	want := []string{
		"create_ticket", "split_ticket", "update_ticket",
		"assign_ticket", "reroll_ticket",
		"ask_user", "answer_ticket", "forward_ticket",
		"list_tickets", "get_ticket", "list_bots", "send_message",
	}
	if len(RouterTools) != len(want) {
		t.Errorf("工具面数量应为 %d, got %d: %v", len(want), len(RouterTools), RouterTools)
	}
	for _, w := range want {
		if !IsRouterTool(w) {
			t.Errorf("缺工具 %q", w)
		}
	}
}

// TestRouterToolSetConsistent 集合与切片一致（防止改了切片忘了集合）。
func TestRouterToolSetConsistent(t *testing.T) {
	if len(RouterToolSet) != len(RouterTools) {
		t.Errorf("集合大小 %d != 切片长度 %d（是否有重复项？）",
			len(RouterToolSet), len(RouterTools))
	}
	for _, tool := range RouterTools {
		if !RouterToolSet[tool] {
			t.Errorf("%q 在切片里但不在集合里", tool)
		}
	}
	if IsRouterTool("definitely_not_a_router_tool") {
		t.Error("未知工具不该返回 true")
	}
}

// TestRouterDefinition Router 角色定义的关键属性。
func TestRouterDefinition(t *testing.T) {
	rd := RouterDefinition()
	if rd == nil {
		t.Fatal("nil")
	}
	if rd.ID != RouterRoleID {
		t.Errorf("ID got %q", rd.ID)
	}
	// Type 必须是 Dynamic：Domain/Meta 会被 IsOrchestratorRole 判为编排者，
	// 从而绕过 DispatchBoundTask 的执行角色门禁。
	if rd.Type != enums.RoleTypeDynamic {
		t.Errorf("Type 应为 Dynamic, got %q（Domain/Meta 会被当成编排者）", rd.Type)
	}
	// Router 是入口，不被任何角色派发调用
	if rd.CanBeCalled {
		t.Error("Router 不该可被调用")
	}
	if strings.TrimSpace(rd.SystemPrompt) == "" {
		t.Error("缺系统提示词")
	}
	if len(rd.Tools) != len(RouterTools) {
		t.Errorf("定义里的工具面应等于 RouterTools")
	}
	// 定义里的工具面必须是拷贝，不能共享底层数组（否则外部改一处污染两处）
	if len(rd.Tools) > 0 {
		rd.Tools[0] = "WriteFile"
		if RouterTools[0] == "WriteFile" {
			t.Error("Tools 与 RouterTools 共享底层数组，改一处会污染全局")
		}
	}
}

// TestRouterPromptHardRules 提示词必须含三条硬纪律（防止有人精简掉）。
func TestRouterPromptHardRules(t *testing.T) {
	p := RouterPrompt()
	musts := []string{
		"不干活",     // 干活必须经工单
		"一张工单一个人", // 端到端一个 Bot
		"拆不动就问",   // 含糊先问
		"验收",      // 不许自编验收标准
	}
	for _, m := range musts {
		if !strings.Contains(p, m) {
			t.Errorf("提示词缺硬纪律 %q", m)
		}
	}
	// 不该出现"你来做"这类诱导执行的措辞
	for _, bad := range []string{"你自己", "直接修改", "直接执行"} {
		if strings.Contains(p, bad) {
			t.Errorf("提示词含诱导执行的措辞 %q", bad)
		}
	}
}

// TestRouteDecisionValidate 四类决定的自洽校验。
func TestRouteDecisionValidate(t *testing.T) {
	valid := []RouteDecision{
		{Kind: DecisionCreate, Tickets: []TicketDraft{
			{Title: "加限流", Goal: "给登录接口加限流", BotID: "bot_code"}}},
		{Kind: DecisionAssignExisting, TicketID: "tk_1"},
		{Kind: DecisionClarify, Question: "要改哪个项目？"},
		{Kind: DecisionReplyOnly, Reply: "我在。"},
	}
	for i, d := range valid {
		if err := d.Validate(); err != nil {
			t.Errorf("第 %d 条应合法: %v", i, err)
		}
	}

	invalid := []struct {
		name string
		d    RouteDecision
	}{
		{"create 无草稿", RouteDecision{Kind: DecisionCreate}},
		{"assign 无 ticket", RouteDecision{Kind: DecisionAssignExisting}},
		{"clarify 无问题", RouteDecision{Kind: DecisionClarify}},
		{"reply 无文本", RouteDecision{Kind: DecisionReplyOnly}},
		{"未知 kind", RouteDecision{Kind: "bogus"}},
		{"零值", RouteDecision{}},
	}
	for _, c := range invalid {
		if err := c.d.Validate(); err == nil {
			t.Errorf("%s 应报错", c.name)
		}
	}
}

// TestTicketDraftValidate 草稿必填项。
func TestTicketDraftValidate(t *testing.T) {
	ok := TicketDraft{Title: "标题", Goal: "目标", BotID: "bot_x"}
	if err := ok.Validate(); err != nil {
		t.Fatalf("合法草稿报错: %v", err)
	}
	for _, bad := range []TicketDraft{
		{Goal: "目标", BotID: "bot_x"},              // 缺 title
		{Title: "标题", BotID: "bot_x"},             // 缺 goal
		{Title: "标题", Goal: "目标"},                 // 缺 bot_id（一张工单必须落到一个 Bot）
		{Title: "  ", Goal: "目标", BotID: "bot_x"}, // 空白 title
		{Title: "标题", Goal: "目标", BotID: "  "},    // 空白 bot_id
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v 应报错", bad)
		}
	}
}

// TestRouteDecisionCreateMultiTicket 拆单：多张草稿各自独立校验，错误要定位到第几张。
func TestRouteDecisionCreateMultiTicket(t *testing.T) {
	d := RouteDecision{Kind: DecisionCreate, Tickets: []TicketDraft{
		{Title: "第一件", Goal: "做 A", BotID: "bot_a"},
		{Title: "第二件", Goal: "做 B", BotID: "bot_b"},
	}}
	if err := d.Validate(); err != nil {
		t.Fatalf("两件都应合法: %v", err)
	}
	// 第二张坏掉 → 错误应指出是第 2 张
	d.Tickets[1].BotID = ""
	err := d.Validate()
	if err == nil {
		t.Fatal("应报错")
	}
	if !strings.Contains(err.Error(), "第 2 张") {
		t.Errorf("错误应定位到第几张, got %v", err)
	}
}
