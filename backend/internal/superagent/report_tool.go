// report_tool.go report_to_user：路由对用户说话的**唯一出口**（S4，2026-12-06）。
//
// 为什么必须单独一个工具，而不是让路由"正常回一句"：
//
// 主界面的形态已经定了——路由给一句话结论，Worker 的完整报告在 Worker 页，中间
// 用一张跳转卡连着。路由如果只是"正常回复"，那句话就只是普通 assistant 文本，
// 前端无法把它和跳转目标绑起来（用户点不了"前往详细报告"）。
//
// 更关键的是**约束**：如果路由可以随便长篇回复，它就会把 Worker 报告转述一遍，
// 主界面又变回"两个 Agent 抢着说话"。这个工具的参数设计迫使它只给一句话：
// brief 有长度上限且**不截断**（超了返回校验错误让它重写，见下）。
//
// brief 超长为什么报错而不是截断：截断会产生半句话（"登录接口现在每分钟最多 10
// 次，超了返…"），而模型看到"成功了"就不会再改。报错让它在同一轮里重写，代价
// 是一次工具调用，换来的是用户看到完整的话。
package superagent

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
)

// briefMaxRunes 一句话结论的长度上限（rune）。
//
// 120 个字符大约是"手机上两行"的量。超过它就不是"一句话"了——那是报告，该去
// Worker 页写。
const briefMaxRunes = 120

// ReportToolDeps report_to_user 的依赖。
type ReportToolDeps struct {
	// Append 往会话里追加一条路由发言（bootstrap 接 ReactService）。
	// detailJSON 是给前端渲染跳转卡的结构，与 text 分开。
	Append func(ctx context.Context, sessionID, text, detailJSON string) error
	// SessionID 显式绑定的会话（单测用）。生产留空，从 ctx 取。
	SessionID string
}

// normalizeReportTone 归一化语气；未知值退 normal（不让模型的自造词进 detail）。
func normalizeReportTone(tone string) string {
	switch strings.TrimSpace(tone) {
	case "warning", "error":
		return tone
	default:
		return "normal"
	}
}

// --- report_to_user ------------------------------------------------------

type reportToUserTool struct{ deps *ReportToolDeps }

func (t *reportToUserTool) Name() string      { return "report_to_user" }
func (t *reportToUserTool) Aliases() []string { return []string{"report"} }

func (t *reportToUserTool) Description() string {
	return "对用户说一句话。这是你把结果告诉用户的**唯一**方式——不要用普通回复转述报告。" +
		"参数：brief=一句话结论（≤120 字，说清\"做完后是什么样\"，不复述过程）；" +
		"ticket_id=这句话对应的工单（前端据此渲染「前往详细报告 ›」按钮；没有就留空）；" +
		"tone=normal|warning|error（默认 normal）。" +
		"Worker 的完整报告不要在这里转述——用户点按钮就能看到。"
}

func (t *reportToUserTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"brief":     {Type: "string", Description: "一句话结论（≤120 字），说清做完后是什么样，不复述过程"},
			"ticket_id": {Type: "string", Description: "对应工单 id（可空；有值时界面显示「前往详细报告」）"},
			"tone":      {Type: "string", Description: "语气 normal|warning|error（默认 normal）"},
		},
		Required: []string{"brief"},
	}
}

func (t *reportToUserTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if t.deps == nil || t.deps.Append == nil {
		return failResult(t.Name(), fmt.Errorf("report_to_user 未接线"))
	}
	brief := argString(args, "brief")
	if brief == "" {
		return rejectResult(t.Name(), "brief 不能为空：用一句话说清结果，用户只看这一句")
	}
	// 不截断、报错让它重写：截断会产生半句话，而模型看到"成功了"就不会再改。
	if n := len([]rune(brief)); n > briefMaxRunes {
		return rejectResult(t.Name(), fmt.Sprintf(
			"brief 有 %d 个字，超过 %d 字上限。这不是一句话了——把结论压到一句（细节留在 Worker 报告里，用户点按钮就能看到）",
			n, briefMaxRunes))
	}
	sid := t.deps.SessionID
	if sid == "" {
		sid = tool.SessionIDFromContext(ctx)
	}
	if sid == "" {
		return failResult(t.Name(), fmt.Errorf("report_to_user: 没有会话上下文，无法投递"))
	}

	tone := normalizeReportTone(argString(args, "tone"))
	ticketID := argString(args, "ticket_id")

	detail := map[string]any{"brief": brief, "tone": tone}
	if ticketID != "" {
		detail["ticket_id"] = ticketID
	}
	// 正文只放那句话本身：前端按 detail 渲染卡片，正文是兜底（老客户端/纯文本）。
	if err := t.deps.Append(ctx, sid, brief, string(mustJSON(detail))); err != nil {
		return failResult(t.Name(), fmt.Errorf("report_to_user: %w", err))
	}
	return okJSON(t.Name(), map[string]any{
		"delivered": true,
		"brief":     brief,
		"chars":     len([]rune(brief)),
	})
}

// ReportTools 返回本批的回话工具。
func ReportTools(d *ReportToolDeps) []tool.Tool {
	return []tool.Tool{&reportToUserTool{deps: d}}
}
