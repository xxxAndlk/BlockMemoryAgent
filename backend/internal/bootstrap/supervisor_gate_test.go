package bootstrap

// supervisor_gate_test.go 总管入口的启用判定（2026-12-02）。
//
// 为什么入口要过一道开关而不是无条件注入：总管只开工单，工单必须落在某个群里
// （群 = 项目边界，绑定工作目录）。而群与 Bot 的界面要到批次 C 才做——无条件接管
// 会让每个新会话都变成总管，用户第一句话就被要求"先建群"，却没有任何地方能建。
// 所以默认关闭，与 superagent 接线/B0 实跑解耦。

import "testing"

func TestShouldInjectSupervisor(t *testing.T) {
	cases := []struct {
		name     string
		enabled  bool
		wiring   bool // superagent 是否接线成功
		router   bool // 注册表里是否有 bot_router
		want     bool
		contains string // want=false 时错误/原因里应出现的片段
	}{
		{"开关关闭（默认）", false, true, true, false, "bot_mode_enabled"},
		{"开关开但 superagent 没接线", true, false, true, false, "工单工具"},
		{"开关开但缺总管角色", true, true, false, false, botRouterRoleIDForTest},
		{"三项齐备", true, true, true, true, ""},
	}
	for _, c := range cases {
		got, reason := shouldInjectSupervisor(c.enabled, c.wiring, c.router)
		if got != c.want {
			t.Errorf("%s: inject=%v, want %v（原因: %s）", c.name, got, c.want, reason)
			continue
		}
		if !c.want {
			if reason == "" {
				t.Errorf("%s: 不注入时必须给出原因（要进启动日志）", c.name)
			} else if c.contains != "" && !contains(reason, c.contains) {
				t.Errorf("%s: 原因 %q 应含 %q", c.name, reason, c.contains)
			}
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
