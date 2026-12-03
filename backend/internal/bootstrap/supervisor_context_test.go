package bootstrap

// supervisor_context_test.go 总管上下文装配的纯函数部分（不依赖 PG）。
//
// 名册/工单索引的真实装配需要数据库（后面另有真库测试覆盖业务语义），
// 这里只锁住两个容易回退的性质：无群零注入、文本截断按 rune 不切坏中文。

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestSupervisorContextBlockNoGroup 未挂群 → 零注入（不必查库）。
func TestSupervisorContextBlockNoGroup(t *testing.T) {
	if blk := supervisorContextBlock(context.Background(), nil, "", ""); blk != "" {
		t.Fatalf("无群应零注入: %q", blk)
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
