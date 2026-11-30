package agent

// session_title_test.go 覆盖会话标题的清洗与兜底逻辑：
// 轻量模型不守约定（引号/书名号/前缀/解释句/多行）时抢救出干净短标题；
// 模型完全不可用时 goal 首行截断兜底；空输入保持空（前端回落 goal）。

import (
	"testing"
	"unicode/utf8"
)

func TestCleanSessionTitle(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"正常短标题", "修复登录接口鉴权", "修复登录接口鉴权"},
		{"首尾空白", "  修复登录接口  \n", "修复登录接口"},
		{"双引号包裹", `"优化模型选择页面"`, "优化模型选择页面"},
		{"中文引号包裹", "“优化模型选择页面”", "优化模型选择页面"},
		{"书名号包裹", "《优化模型选择页面》", "优化模型选择页面"},
		{"标题前缀", "标题：优化模型选择页面", "优化模型选择页面"},
		{"会话标题前缀", "会话标题: 优化模型选择页面", "优化模型选择页面"},
		{"结尾句号", "优化模型选择页面。", "优化模型选择页面"},
		{"多行取首行", "优化模型选择页面\n这是第二行解释", "优化模型选择页面"},
		{"前缀加引号加句号", "标题：“优化模型选择页面。”", "优化模型选择页面"},
		{"markdown 强调", "**优化模型选择页面**", "优化模型选择页面"},
		{"空输入", "   \n  ", ""},
		{"只剩标点", "。", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := cleanSessionTitle(c.in); got != c.want {
				t.Fatalf("cleanSessionTitle(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestCleanSessionTitleTruncates(t *testing.T) {
	long := "这是一个非常非常长的会话标题超过了十六个字符限制需要被截断处理"
	got := cleanSessionTitle(long)
	if n := utf8.RuneCountInString(got); n != sessionTitleMaxRunes {
		t.Fatalf("截断后应为 %d 字符，got %d (%q)", sessionTitleMaxRunes, n, got)
	}
}

func TestFallbackSessionTitle(t *testing.T) {
	if got := fallbackSessionTitle("修复登录接口\n第二行补充说明"); got != "修复登录接口" {
		t.Fatalf("首行截断错误: %q", got)
	}
	if got := fallbackSessionTitle("  \n  "); got != "" {
		t.Fatalf("空 goal 应为空标题: %q", got)
	}
	long := "这是一个用于验证兜底标题截断逻辑的非常非常长的用户任务描述文本"
	got := fallbackSessionTitle(long)
	if n := utf8.RuneCountInString(got); n != 21 { // 20 字符 + 省略号
		t.Fatalf("兜底标题应为 20 字符+省略号，got %d (%q)", n, got)
	}
}
