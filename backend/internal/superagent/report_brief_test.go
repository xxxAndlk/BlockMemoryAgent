package superagent

// report_brief_test.go 报告卡的结构化抽取（S2，2026-12-06）。
//
// 这一层是**宽松解析**：抽不到就用回落值，绝不因为格式不对而丢掉整条回执。
// 测试因此同时锁住两件事——约定格式能抽对，非约定格式不崩。

import (
	"strings"
	"testing"
)

func TestReportBrief_ConventionPrefix(t *testing.T) {
	cases := map[string]string{
		"结论：登录接口现在每分钟最多 10 次，超了返 429。\n读了 4 个文件": "登录接口现在每分钟最多 10 次，超了返 429。",
		"结论: 已修好":                    "已修好",
		"结论 一句话":                     "一句话",
		"总结：全部通过":                    "全部通过",
		"摘要: 改了限流":                   "改了限流",
	}
	for in, want := range cases {
		if got := reportBrief(in, "标题"); got != want {
			t.Errorf("reportBrief(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestReportBrief_FallbackToFirstLine 没有约定前缀时取正文第一行（通常就是结论句）。
func TestReportBrief_FallbackToFirstLine(t *testing.T) {
	got := reportBrief("登录接口加好了限流，测试全绿。\n后续说明…", "标题")
	if got != "登录接口加好了限流，测试全绿。" {
		t.Errorf("应回落到首行，got %q", got)
	}
}

// TestReportBrief_SkipsMarkdownNoise Markdown 标题符不是结论，不能当一句话展示。
func TestReportBrief_SkipsMarkdownNoise(t *testing.T) {
	got := reportBrief("# 交付报告\n\n结论：改完了", "标题")
	if got != "改完了" {
		t.Errorf("应跳过 Markdown 标题取到结论，got %q", got)
	}
	// 纯噪声（只有标题与分隔线）：退到标题。
	got = reportBrief("# 交付\n---", "原工单标题")
	if got != "原工单标题" {
		t.Errorf("全是噪声时应退回标题，got %q", got)
	}
}

// TestReportBrief_EmptyFallsBack 空报告退回标题（回执不能没有一句话）。
func TestReportBrief_EmptyFallsBack(t *testing.T) {
	for _, in := range []string{"", "   ", "\n\n"} {
		if got := reportBrief(in, "退款对账"); got != "退款对账" {
			t.Errorf("空报告应退回标题，got %q", got)
		}
	}
}

// TestReportBrief_Truncates 超长结论按 rune 截断（中文不能按字节切）。
func TestReportBrief_Truncates(t *testing.T) {
	long := "结论：" + strings.Repeat("很长的结论", 40)
	got := reportBrief(long, "标题")
	if !strings.HasSuffix(got, "…") {
		t.Errorf("超长结论应带省略号，got 尾部 %q", got[max(0, len(got)-10):])
	}
	r := []rune(got)
	// 120 runes + 省略号
	if len(r) > 122 {
		t.Errorf("截断后应 ≤122 runes，got %d", len(r))
	}
}

func TestReportMeta_FullLine(t *testing.T) {
	m := reportMeta("结论：好了\n读了 4 个文件 · 改了 2 个 · 跑了测试 · 用时 4 分钟")
	if m == nil {
		t.Fatal("应抽出元信息")
	}
	if m["read"] != 4 {
		t.Errorf("read 应为 4, got %v", m["read"])
	}
	if m["changed"] != 2 {
		t.Errorf("changed 应为 2, got %v", m["changed"])
	}
	if m["tested"] != true {
		t.Errorf("tested 应为 true, got %v", m["tested"])
	}
	if m["minutes"] != 4 {
		t.Errorf("minutes 应为 4, got %v", m["minutes"])
	}
}

// TestReportMeta_LooseFormats 各种写法都要认（Worker 不会严格照格式写）。
func TestReportMeta_LooseFormats(t *testing.T) {
	cases := []map[string]any{
		reportMeta("读了4个文件，改了3个"),
		reportMeta("read 5 files, edited 2"),
		reportMeta("耗时 12 分钟，跑了测试"),
	}
	if cases[0] == nil || cases[0]["read"] != 4 || cases[0]["changed"] != 3 {
		t.Errorf("紧凑中文写法应认出: %v", cases[0])
	}
	if cases[1] == nil || cases[1]["read"] != 5 {
		t.Errorf("英文写法应认出 read: %v", cases[1])
	}
	if cases[2] == nil || cases[2]["minutes"] != 12 || cases[2]["tested"] != true {
		t.Errorf("应认出耗时与测试: %v", cases[2])
	}
}

// TestReportMeta_Empty 抽不到就返回 nil（前端据此不显示那行，而不是显示 0）。
func TestReportMeta_Empty(t *testing.T) {
	for _, in := range []string{"", "结论：好了", "什么都没做"} {
		if m := reportMeta(in); m != nil {
			t.Errorf("%q 不该抽出元信息，got %v", in, m)
		}
	}
}

// TestTruncateRunes 中文按字符截断，不截出半个字。
func TestTruncateRunes(t *testing.T) {
	if got := truncateRunes("中文五个字", 3); got != "中文五…" {
		t.Errorf("got %q", got)
	}
	if got := truncateRunes("短", 10); got != "短" {
		t.Errorf("短串不该加省略号，got %q", got)
	}
	if got := truncateRunes("任意", 0); got != "任意" {
		t.Errorf("max<=0 应原样返回，got %q", got)
	}
}
