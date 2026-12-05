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
func reportBrief(summary, fallbackTitle string) string {
	for _, line := range strings.Split(summary, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		for _, p := range briefPrefixes {
			if strings.HasPrefix(line, p) {
				if s := strings.TrimSpace(strings.TrimPrefix(line, p)); s != "" {
					return truncateRunes(s, 120)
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
		return truncateRunes(line, 120)
	}
	return truncateRunes(strings.TrimSpace(fallbackTitle), 120)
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
