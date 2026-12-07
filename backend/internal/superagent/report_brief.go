package superagent

// report_brief.go 从 Worker 报告里抽出「给人看的一句话 + 元信息」（S2，2026-12-06）。
//
// 背景：主界面只显示路由的一句话，Worker 的完整报告在 Worker 页。这张报告卡需要一个
// **一句话结论**和几个元信息数字，不能让前端去猜正文结构。
//
// 数据来源是 Worker 自己的报告正文（ticket_attempts.result_summary），约定几行：
//
//	结论：登录接口现在每分钟最多 10 次，超了返 429。
//	读了 4 个文件 · 改了 2 个 · 跑了测试 · 4 分钟
//
// 约定写进 prompts.BotWorker（S2 起生效）。为什么不要求严格 JSON：
// Worker 的报告首先给人读，强制 JSON 会让它把正文写成字段填充，可读性下降。
// 这里用宽松解析：抽不到就用回落值，绝不因为格式不对而丢掉整条回执。
//
// S4 之后路由有了 report_to_user 工具，一句话由路由自己写（它更懂用户关心什么），
// 那时 brief 从路由消息来，本文件的 reportBrief 退化成兜底。

import (
	"regexp"
	"strconv"
	"strings"
)

// briefPrefixes 一句话结论的候选前缀（按优先级）。中英文都收，因为 Worker 可能
// 用任一语言写报告。
var briefPrefixes = []string{"结论：", "结论:", "结论 ", "总结：", "总结:", "摘要：", "摘要:"}

// reportBrief 抽一句话结论；抽不到退回标题。
//
// 只取**首行**结论：Worker 容易在结论后追加解释，再往下取会把过程描述也带进来，
// 而主界面上那段应该是路由的判断，不是过程复述。
//
// 出口统一过 stripInlineMarkdown：这句话渲染在路由气泡里，是**纯文本**。
// Worker 常写 `**未找到** —— …` / “ `web/src/views` “，不剥就会看到裸星号和反引号
// （2026-12-07 实测）。
func reportBrief(summary, fallbackTitle string) string {
	// 行首的 Markdown 强调符要先剥再比前缀：`**结论：…**` 否则认不出。
	for _, line := range strings.Split(summary, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		bare := strings.TrimLeft(line, "*_# 　")
		for _, p := range briefPrefixes {
			if strings.HasPrefix(bare, p) {
				if s := strings.TrimSpace(strings.TrimPrefix(bare, p)); s != "" {
					return truncateRunes(stripInlineMarkdown(s), 120)
				}
			}
		}
	}
	// 没有约定前缀：取正文第一行非空内容（通常就是结论句），仍限长。
	for _, line := range strings.Split(summary, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// 跳过纯 Markdown 标题符/分隔符，它们不是结论。
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "===") {
			continue
		}
		if s := stripInlineMarkdown(line); s != "" {
			return truncateRunes(s, 120)
		}
	}
	return truncateRunes(stripInlineMarkdown(strings.TrimSpace(fallbackTitle)), 120)
}

// metaPatterns 元信息的宽松识别：`读了 4 个文件` / `读了4个文件` / `read 4 files`。
var (
	metaReadRe    = regexp.MustCompile(`(?:读了|阅读了|read)\s*(\d+)\s*(?:个)?\s*(?:文件|files?)`)
	metaChangedRe = regexp.MustCompile(`(?:改了|修改了|changed|edited)\s*(\d+)\s*(?:个)?\s*(?:文件|files?)?`)
	metaTestedRe  = regexp.MustCompile(`(?:跑了?测试|测试全绿|测试通过|ran tests?|tests? pass(?:ed)?)`)
	metaMinutesRe = regexp.MustCompile(`(?:用时|耗时|took)\s*(\d+)\s*(?:分钟|min(?:ute)?s?)`)
)

// reportMeta 抽元信息。返回 nil 表示一个都没抽到（前端据此不显示那行）。
func reportMeta(summary string) map[string]any {
	if strings.TrimSpace(summary) == "" {
		return nil
	}
	out := map[string]any{}
	if m := metaReadRe.FindStringSubmatch(summary); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["read"] = n
		}
	}
	if m := metaChangedRe.FindStringSubmatch(summary); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["changed"] = n
		}
	}
	if metaTestedRe.MatchString(summary) {
		out["tested"] = true
	}
	if m := metaMinutesRe.FindStringSubmatch(summary); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["minutes"] = n
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// truncateRunes 按 rune 截断（中文不能按字节切，否则会截出半个字）。
// 与 truncate 的区别：那个是给日志用的字节级保护，这个是给**展示**用的字符级截断。
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// reportBody 抽出报告卡的「正文细节」：把 summary 里的**结论行与元信息行剥掉**，
// 剩下的按原分行返回（2026-12-07 补，对齐设计稿 C 屏）。
//
// 为什么要单独抽而不是把 summary 整个丢给前端：
//   - 结论行已经由 reportBrief 抽成卡片标题，正文再出现一次就是重复；
//   - 元信息行（"读了 4 个文件 · 改了 2 个"）已由 reportMeta 抽成卡片底部的小字，
//     留在正文里是同一信息第二遍。
//
// 密度上对齐设计稿（C 屏那张卡正文就 3 行、每行一句）：行数封顶 4 行、
// 单行截到 70 字。卡片是**摘要**，全文在“前往详细报告”后面。
// 不封顶的话 Worker 会把证据段整段倒进来，卡片高度翻三倍（实测 285px），
// 而设计稿里它是 158px 的一个轻卡。
func reportBody(summary string) string {
	if strings.TrimSpace(summary) == "" {
		return ""
	}
	// 元信息行特征：整行都是"读了/改了/跑了/用时"这类量词短语拼起来的，
	// 或含 · 分隔的统计串。用宽松判定——宁可多留一行，也不误删真实内容。
	var kept []string
	for _, line := range strings.Split(summary, "\n") {
		raw := strings.TrimSpace(line)
		if raw == "" {
			continue
		}
		// 代码围栏行（``` / ```go）本身不是内容，只是 Markdown 语法标记：
		// 留在卡里就是三行反引号，用户看到以为渲染坏了。
		if strings.HasPrefix(raw, "```") {
			continue
		}
		if isBriefLine(raw) || isMetaOnlyLine(raw) {
			continue
		}
		// 纯节标题（短且以冒号结尾，如“已核查位置：”）在摘要卡里只是噪声：
		// 卡片没有节的概念，下一行就是它的内容。
		if isSectionLabel(raw) {
			continue
		}
		kept = append(kept, truncateRunes(stripInlineMarkdown(raw), reportBodyLineMaxRunes))
		if len(kept) >= reportBodyMaxLines {
			break
		}
	}
	return strings.Join(kept, "\n")
}

const (
	// reportBodyMaxLines 报告卡正文最多几行（设计稿 C 屏是 3 行量级）。
	reportBodyMaxLines = 4
	// reportBodyLineMaxRunes 单行长度上限：超过就进入“摘要”区间了，
	// 路径类长句不截会把卡片撑成一大块。
	reportBodyLineMaxRunes = 70
)

// isSectionLabel 短且以冒号结尾的行（“已核查位置：”/“证据：”）——
// 它只是个节标题，内容是下一行，摘要卡里不需要它。
func isSectionLabel(line string) bool {
	t := strings.TrimSpace(line)
	if !strings.HasSuffix(t, "：") && !strings.HasSuffix(t, ":") {
		return false
	}
	return len([]rune(t)) <= 10
}

// isBriefLine 这一行是不是 reportBrief 抽走的那个结论行。
//
// 先剥行首的 Markdown 强调/标题符再比：Worker 常写成 `**结论：…**`，
// 不剥的话 isBriefLine 认不出，结论会**第二次**出现在卡片正文里
// （2026-12-07 实测：卡片第二行就是“**结论：递归统计共 2 个…**”）。
func isBriefLine(line string) bool {
	n := strings.TrimLeft(strings.TrimSpace(line), "*_# 　")
	for _, p := range briefPrefixes {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

// stripInlineMarkdown 剥掉行内 Markdown 标记，让卡片按纯文本渲染。
//
// 报告卡的正文是**纯文本**呈现的（设计稿里是干净的几行字），不支持渲染
// Markdown 语法。Worker 报告却是 Markdown 习惯（粗体/反引号/列表符），
// 不剥就会看到 `**结论：…**` 和 “ `login.go` “ 这种裸标记。
//
// 只剥“一定不是文件名/代码”的标记：双星、双下划线、反引号、行首列表符。
// 单个下划线、星号不动——它们可能属于真实内容。
func stripInlineMarkdown(line string) string {
	out := line
	out = strings.ReplaceAll(out, "**", "")
	out = strings.ReplaceAll(out, "__", "")
	out = strings.ReplaceAll(out, "`", "")
	// 行首列表符：`- ` / `* ` / `+ ` / `1. `
	if t := strings.TrimLeft(out, " "); t != "" {
		for _, pre := range []string{"- ", "* ", "+ "} {
			if strings.HasPrefix(t, pre) {
				out = t[len(pre):]
				break
			}
		}
		if n := leadingOrderedMarker(t); n > 0 {
			out = t[n:]
		}
	}
	return strings.TrimSpace(out)
}

// leadingOrderedMarker 识别 `1. ` / `12) ` 这类有序列表前缀，返回其字节长度（无则 0）。
func leadingOrderedMarker(s string) int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i >= len(s) {
		return 0
	}
	if s[i] != '.' && s[i] != ')' {
		return 0
	}
	if i+1 < len(s) && s[i+1] == ' ' {
		return i + 2
	}
	return 0
}

// isMetaOnlyLine 整行是否只是元信息统计（没有任何实质内容）。
//
// 判据：去掉元信息片段、裸数字+单位、分隔符之后，几乎不剩实质字符。
// 「几乎」允许 ≤2 个字（应对“· ”这类残留），但不允许整句真实内容溜过去——
// 一行里只要还有实义词（如“token 校验”）就返回 false，它属于正文。
func isMetaOnlyLine(line string) bool {
	hit := false
	rest := line
	for _, re := range []*regexp.Regexp{metaReadRe, metaChangedRe, metaTestedRe, metaMinutesRe, bareNumberUnitRe} {
		if loc := re.FindStringIndex(rest); loc != nil {
			hit = true
			rest = rest[:loc[0]] + rest[loc[1]:]
		}
	}
	if !hit {
		return false
	}
	// 剥掉分隔符与空白，看还剩多少实质字符。
	rest = strings.NewReplacer("·", "", "|", "", "、", "", "，", "", ",", "", " ", "", "\t", "").Replace(rest)
	return len([]rune(rest)) <= 2
}

// bareNumberUnitRe 裸的“4 分钟”/“2 个”/“12 passed”这类元信息碎片。
//
// 为什么需要它：Worker 写元信息时不一定带“用时/读了”前缀，
// 比如“读了 4 个文件 · 改了 2 个 · 跑了测试 · 4 分钟”——最后那段
// 没有任何前缀，只有 metaMinutesRe 拦不住它，于是元信息行就判不掉了。
var bareNumberUnitRe = regexp.MustCompile(`\d+\s*(?:分钟|分钟|秒|个|次|行|files?|min(?:ute)?s?|sec(?:ond)?s?|passed)`)

// botName 取 Bot 的展示名（报告卡的署名行）。roster 未接线或 Bot 已删时返回空，
// 前端回落显示 bot_id 或不显示署名——不因为查不到名字而丢掉整张卡。
func (e *Executor) botName(botID string) string {
	if e == nil || e.roster == nil || strings.TrimSpace(botID) == "" {
		return ""
	}
	spec, ok := e.roster.Get(botID)
	if !ok || spec == nil {
		return ""
	}
	return strings.TrimSpace(spec.Name)
}
