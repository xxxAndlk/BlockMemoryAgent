package superagent

// report_tool_test.go report_to_user（S4，2026-12-06）。
//
// 这个工具的核心设计是"参数即约束"——brief 长度上限**不截断而是报错**，
// 因为截断会产生半句话，而模型看到"成功了"就不会再改。测试锁住这一点。

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// newReportDeps 记录投递的测试依赖。
func newReportDeps(t *testing.T) (*ReportToolDeps, *[]string, *[]string) {
	t.Helper()
	var texts, details []string
	return &ReportToolDeps{
		SessionID: "s1",
		Append: func(_ context.Context, _ string, text, detailJSON string) error {
			texts = append(texts, text)
			details = append(details, detailJSON)
			return nil
		},
	}, &texts, &details
}

// TestReportToUser_AppendsBrief 正常路径：一句话 + detail 一起投出去。
func TestReportToUser_AppendsBrief(t *testing.T) {
	deps, texts, details := newReportDeps(t)
	res := (&reportToUserTool{deps: deps}).Execute(context.Background(), map[string]any{
		"brief":     "登录接口现在每分钟最多 10 次，超了返 429。",
		"ticket_id": "tk_1",
	})
	if !res.Success {
		t.Fatalf("应成功: %s", res.Error)
	}
	if len(*texts) != 1 || !strings.Contains((*texts)[0], "每分钟最多 10 次") {
		t.Errorf("正文应是一句话结论，got %v", *texts)
	}
	// detail 要带跳转目标（前端据此渲染「前往详细报告」）。
	if len(*details) != 1 || !strings.Contains((*details)[0], "tk_1") {
		t.Errorf("detail 应含 ticket_id，got %v", *details)
	}
}

// TestReportToUser_TooLongIsErrorNotTruncate 超长**报错让模型重写**，不截断。
//
// 这是本工具最重要的一条：截断会产生半句话（"…超了返…"），而模型看到"成功了"
// 就不会再改——用户最终看到一句没说完的话。
func TestReportToUser_TooLongIsErrorNotTruncate(t *testing.T) {
	deps, texts, _ := newReportDeps(t)
	long := strings.Repeat("很长的结论", 40) // 200 runes
	res := (&reportToUserTool{deps: deps}).Execute(context.Background(), map[string]any{"brief": long})
	if res.Success {
		t.Fatal("超长 brief 不该成功（应让模型重写）")
	}
	if !strings.Contains(res.Error, "超过") || !strings.Contains(res.Error, "一句话") {
		t.Errorf("错误应说明超限并要求压成一句，got %q", res.Error)
	}
	if len(*texts) != 0 {
		t.Errorf("拒绝时不该投递任何内容，got %v", *texts)
	}
}

// TestReportToUser_EmptyBriefRejected 空 brief 拒绝（用户看不到任何东西等于没说）。
func TestReportToUser_EmptyBriefRejected(t *testing.T) {
	deps, texts, _ := newReportDeps(t)
	for _, in := range []string{"", "   "} {
		res := (&reportToUserTool{deps: deps}).Execute(context.Background(), map[string]any{"brief": in})
		if res.Success {
			t.Errorf("%q 应被拒", in)
		}
	}
	if len(*texts) != 0 {
		t.Error("拒绝时不该投递")
	}
}

// TestReportToUser_ToneNormalized 未知语气归一化成 normal（不让模型自造词进 detail）。
func TestReportToUser_ToneNormalized(t *testing.T) {
	cases := map[string]string{
		"warning": "warning", "error": "error", "normal": "normal",
		"": "normal", "URGENT": "normal", "警告": "normal",
	}
	for in, want := range cases {
		if got := normalizeReportTone(in); got != want {
			t.Errorf("normalizeReportTone(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestReportToUser_NoSessionFails 没有会话上下文时明确失败（不假装投递成功）。
func TestReportToUser_NoSessionFails(t *testing.T) {
	var called bool
	deps := &ReportToolDeps{
		Append: func(context.Context, string, string, string) error { called = true; return nil },
	}
	res := (&reportToUserTool{deps: deps}).Execute(context.Background(), map[string]any{"brief": "一句"})
	if res.Success {
		t.Error("无会话上下文应失败")
	}
	if called {
		t.Error("不该调用投递")
	}
}

// TestReportToUser_AppendErrorSurfaces 投递失败要冒泡（路由得知道自己没说出来）。
func TestReportToUser_AppendErrorSurfaces(t *testing.T) {
	deps := &ReportToolDeps{
		SessionID: "s1",
		Append:    func(context.Context, string, string, string) error { return errors.New("会话不在内存") },
	}
	res := (&reportToUserTool{deps: deps}).Execute(context.Background(), map[string]any{"brief": "一句"})
	if res.Success {
		t.Error("投递失败应冒泡给模型")
	}
	if !strings.Contains(res.Error, "会话不在内存") {
		t.Errorf("错误应保留原因，got %q", res.Error)
	}
}

// TestReportToUser_NoTicketOK 没有 ticket_id 也允许（纯回话，不渲染跳转按钮）。
func TestReportToUser_NoTicketOK(t *testing.T) {
	deps, texts, details := newReportDeps(t)
	res := (&reportToUserTool{deps: deps}).Execute(context.Background(), map[string]any{
		"brief": "已经安排好了，等结果。",
	})
	if !res.Success {
		t.Fatalf("纯回话应成功: %s", res.Error)
	}
	if len(*texts) != 1 {
		t.Fatal("应投递一句话")
	}
	if strings.Contains((*details)[0], "ticket_id") {
		t.Errorf("没有 ticket_id 时不该编一个: %s", (*details)[0])
	}
}

// TestReportTools_Registered 工具集与 RouterTools 对拍。
func TestReportTools_Registered(t *testing.T) {
	tools := ReportTools(&ReportToolDeps{})
	if len(tools) != 1 || tools[0].Name() != "report_to_user" {
		t.Fatalf("ReportTools 应只含 report_to_user，got %v", tools)
	}
	if !IsRouterTool("report_to_user") {
		t.Error("report_to_user 必须在 RouterTools 白名单里")
	}
	if !IsRouterTool("create_group") {
		t.Error("create_group 必须在 RouterTools 白名单里")
	}
	if d, ok := tools[0].(interface{ Description() string }); !ok || !strings.Contains(d.Description(), "唯一") {
		t.Error("Description 应点明这是对用户说话的唯一出口")
	}
}
