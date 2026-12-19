package superagent

// report_artifacts_test.go 报告卡工件（2026-12-19）。
//
// 守两条契约：
//   1. 回执 detail 里带 artifacts，且是展示前收口过的（去空路径/去重/去 Data/截断）；
//   2. 没有工件时**不写**该字段——前端按字段缺失回退到无产物卡，不渲染空块。

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
)

func TestCapReportArtifacts(t *testing.T) {
	in := []tool.Artifact{
		{Kind: "image", Path: "a.png", Title: "A 旧"},
		{Kind: "image", Path: "  "}, // 空路径丢弃
		{Kind: "video", Path: "b.mp4"},
		{Kind: "widget", Path: "a.png", Title: "A 新", Data: "{}"},
		{Kind: "image", Path: "c.png"},
		{Kind: "image", Path: "d.png"},
		{Kind: "image", Path: "e.png"},
	}
	got := capReportArtifacts(in, 4)
	if len(got) != 4 {
		t.Fatalf("应截到 4 个，got %d: %+v", len(got), got)
	}
	// 按路径去重且后一次覆盖前一次（a.png 的标题应为「A 新」）。
	var a *tool.Artifact
	for i := range got {
		if got[i].Path == "a.png" {
			a = &got[i]
		}
	}
	if a == nil || a.Title != "A 新" {
		t.Fatalf("同路径应以后一次为准，got %+v", got)
	}
	if a.Data != "" {
		t.Errorf("回执不该携带 widget 初始 Data（体积大且卡片不消费），got %q", a.Data)
	}
	// 超限丢最旧：b.mp4 应被挤出，保留 c/d/e + a。
	paths := map[string]bool{}
	for _, x := range got {
		paths[x.Path] = true
	}
	if paths["b.mp4"] {
		t.Errorf("超限应丢最旧（b.mp4），got %+v", got)
	}
	if !paths["c.png"] || !paths["d.png"] || !paths["e.png"] || !paths["a.png"] {
		t.Errorf("最新 4 个应保留，got %+v", got)
	}
}

func TestCapReportArtifacts_Empty(t *testing.T) {
	if got := capReportArtifacts(nil, 4); got != nil {
		t.Fatalf("空输入应返回 nil（调用方据此不写字段），got %+v", got)
	}
	if got := capReportArtifacts([]tool.Artifact{{Path: ""}, {Path: "  "}}, 4); got != nil {
		t.Fatalf("全是空路径应返回 nil，got %+v", got)
	}
}

// TestNoticeForIncludesArtifacts 回执 payload 的 detail 里带展示用工件。
func TestNoticeForIncludesArtifacts(t *testing.T) {
	e := &Executor{core: &Core{db: &sql.DB{}}}
	tk := &store.TicketRow{ID: "tk1", Owner: "u1", SessionID: "s1", Title: "出图", BotID: "bot_x"}
	notice := e.noticeFor(tk, "done", "结论：出好了", "", "tk1-a1", capReportArtifacts([]tool.Artifact{
		{Kind: "image", Path: ".bma/images/a.png", Title: "效果图"},
	}, 4))
	if notice == nil {
		t.Fatal("回执不应为空")
	}
	var payload struct {
		Detail struct {
			Artifacts []tool.Artifact `json:"artifacts"`
		} `json:"detail"`
	}
	if err := json.Unmarshal(notice.Payload, &payload); err != nil {
		t.Fatalf("payload 解析失败: %v", err)
	}
	if len(payload.Detail.Artifacts) != 1 || payload.Detail.Artifacts[0].Path != ".bma/images/a.png" {
		t.Fatalf("detail.artifacts 不对: %+v", payload.Detail.Artifacts)
	}
}

func TestNoticeForNoArtifactsOmitsField(t *testing.T) {
	e := &Executor{core: &Core{db: &sql.DB{}}}
	tk := &store.TicketRow{ID: "tk1", Owner: "u1", SessionID: "s1", Title: "跑测试"}
	notice := e.noticeFor(tk, "done", "结论：通过", "", "tk1-a1", nil)
	if notice == nil {
		t.Fatal("回执不应为空")
	}
	var payload map[string]any
	if err := json.Unmarshal(notice.Payload, &payload); err != nil {
		t.Fatalf("payload 解析失败: %v", err)
	}
	detail, _ := payload["detail"].(map[string]any)
	if _, ok := detail["artifacts"]; ok {
		t.Errorf("无工件时不该写 detail.artifacts，got %+v", detail)
	}
}

// TestOutboxDetailCarriesArtifacts 投递侧从 payload 取 detail 时 artifacts 不能丢。
// 前端读的是 session_events.detail_json，若 outboxDetail 漏字段，前面链路全白做。
func TestOutboxDetailCarriesArtifacts(t *testing.T) {
	payload := []byte(`{"text":"【工单完成·待验收】出图","detail":{"ticket_id":"tk1","artifacts":[{"kind":"image","path":".bma/images/a.png","title":"效果图"}]}}`)
	got := outboxDetail(store.OutboxRow{Payload: payload})
	if !strings.Contains(got, `"artifacts"`) || !strings.Contains(got, ".bma/images/a.png") {
		t.Fatalf("outbox detail 应透传 artifacts，got %s", got)
	}
}
