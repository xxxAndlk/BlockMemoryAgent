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

// TestReportBodyStripsBriefAndMeta 报告卡正文要剥掉结论行与元信息行。
//
// 设计稿 C 屏的报告卡是三段结构：标题（brief）+ 三行细节 + 底部元信息。
// 三者都从同一份 summary 抽出来，不剥干净就会重复：结论出现两次、
// "读了 4 个文件"既在正文又在小字里。
func TestReportBodyStripsBriefAndMeta(t *testing.T) {
	summary := `结论：登录接口现在每分钟最多 10 次，超了返 429。
改了 internal/auth/login.go：加了 per-IP 计数 + 滑动窗口
新增 config/ratelimit.yaml，默认 10 次/分钟
跑过 go test ./internal/auth/ → 12 passed
读了 4 个文件 · 改了 2 个 · 跑了测试 · 4 分钟`

	got := reportBody(summary)
	for _, want := range []string{"internal/auth/login.go", "ratelimit.yaml", "12 passed"} {
		if !strings.Contains(got, want) {
			t.Errorf("正文应保留 %q，实际:\n%s", want, got)
		}
	}
	for _, banned := range []string{"结论：", "读了 4 个文件"} {
		if strings.Contains(got, banned) {
			t.Errorf("正文不该包含 %q（已抽成标题/元信息），实际:\n%s", banned, got)
		}
	}
}

// TestReportBodyEmptyWhenOnlyBrief 只有一句结论时不硬凑正文（前端不渲染空块）。
func TestReportBodyEmptyWhenOnlyBrief(t *testing.T) {
	if got := reportBody("结论：做完了。"); got != "" {
		t.Errorf("只有结论文本时正文应为空，实际: %q", got)
	}
	if got := reportBody(""); got != "" {
		t.Errorf("空输入应返回空，实际: %q", got)
	}
}

// TestReportBodyKeepsContentLinesWithNumbers 含数字的实质内容行不能被误判成元信息。
//
// 这里是最容易出错的地方：`isMetaOnlyLine` 靠"剥掉元信息片段后还剩几个字"判定，
// 一行真实内容如果恰好含"改了 2 个文件"就可能被整行吃掉。
func TestReportBodyKeepsContentLinesWithNumbers(t *testing.T) {
	summary := `结论：改完了。
把 login.go 里的 token 校验改成常量时间比较，修了 2 个文件里的同类问题`
	got := reportBody(summary)
	if !strings.Contains(got, "token 校验") {
		t.Errorf("含数字的实质内容行被误删了，实际:\n%s", got)
	}
}

// TestReportBodyStripsMarkdown Worker 报告是 Markdown 习惯，卡片是纯文本渲染。
//
// 2026-12-07 实测的原样输出：
//   **结论：递归统计共 2 个 `.md` 文件；工作目录顶层本身为 0 个。**
//   证据（各目录实测内容）：
//   ```
// 结论带了粗体星号、结论又出现一次、代码围栏露出 ``` —— 三处都像渲染坏了。
func TestReportBodyStripsMarkdown(t *testing.T) {
	summary := "**结论：递归统计共 2 个 `.md` 文件；工作目录顶层本身为 0 个。**\n" +
		"证据（各目录实测内容）：\n" +
		"```\n" +
		"workspace\\ — 仅含 .bma（顶层无 .md）\n" +
		"```\n" +
		"- 读到 4 个文件\n"

	got := reportBody(summary)
	if strings.Contains(got, "**") {
		t.Errorf("粗体标记应被剥掉，实际:\n%s", got)
	}
	if strings.Contains(got, "结论：") {
		t.Errorf("结论行应已被抽成卡片标题，不该再出现在正文，实际:\n%s", got)
	}
	if strings.Contains(got, "```") {
		t.Errorf("代码围栏应被丢弃，实际:\n%s", got)
	}
	if strings.Contains(got, "`") {
		t.Errorf("反引号应被剥掉，实际:\n%s", got)
	}
	if !strings.Contains(got, "workspace") {
		t.Errorf("证据行应保留，实际:\n%s", got)
	}
}

// TestReportBodyCapsDensity 卡片是摘要：行数与单行长度都要封顶。
//
// 设计稿 C 屏那张卡是 440×158，正文三行短句。不封顶的话 Worker 会把
// 整段证据倒进来（实测 5 行、285px 高），卡片从"轻卡"变成一堵墙。
func TestReportBodyCapsDensity(t *testing.T) {
	long := strings.Repeat("很长的路径片段", 30)
	summary := "结论：完事了。\n已核查位置：\n" +
		"A：" + long + "\nB：" + long + "\nC：" + long + "\nD：" + long + "\nE：" + long
	got := reportBody(summary)
	lines := strings.Split(got, "\n")
	if len(lines) > reportBodyMaxLines {
		t.Errorf("正文最多 %d 行，实际 %d 行:\n%s", reportBodyMaxLines, len(lines), got)
	}
	for _, l := range lines {
		if n := len([]rune(l)); n > reportBodyLineMaxRunes+1 {
			t.Errorf("单行应截到 %d 字（含省略号），实际 %d 字: %q", reportBodyLineMaxRunes, n, l)
		}
	}
	if strings.Contains(got, "已核查位置") {
		t.Errorf("纯节标题应被跳过，实际:\n%s", got)
	}
}

// TestReportBrief_StripsMarkdown 一句话结论渲染在路由气泡里，是纯文本。
//
// 实测原样：`**未找到** —— 工作目录中不存在 `web/src/views` 路径。`
// 气泡里就是裸星号与反引号，看着像渲染坏了。
func TestReportBrief_StripsMarkdown(t *testing.T) {
	got := reportBrief("**未找到** —— 工作目录中不存在 `web/src/views` 路径。", "标题")
	if strings.Contains(got, "**") || strings.Contains(got, "`") {
		t.Errorf("结论里的 Markdown 标记应被剥掉，实际: %q", got)
	}
	if !strings.Contains(got, "未找到") {
		t.Errorf("正文不该被吃掉，实际: %q", got)
	}
}

// TestReportBrief_BoldPrefixRecognized `**结论：…**` 也要能认成结论行。
func TestReportBrief_BoldPrefixRecognized(t *testing.T) {
	got := reportBrief("**结论：登录接口已加上限流。**\n\n详细过程……", "标题")
	if got != "登录接口已加上限流。" {
		t.Errorf("带粗体的结论行应被正确抽取，实际: %q", got)
	}
}
