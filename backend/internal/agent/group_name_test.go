package agent

import "testing"

// cleanGroupName 是命名链路里唯一可离线验证的一环：模型给的各种不守约定输出都要救回可用群名。
func TestCleanGroupName(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"登录接口加限流", "登录接口加限流工作群"},
		{"群名：首页白屏排查", "首页白屏排查工作群"},   // 前缀剥掉
		{"「PDF 页数统计脚本」。", "PDF页数统计脚本工作群"}, // 引号+结尾标点
		{"登录接口加限流工作群", "登录接口加限流工作群"}, // 模型自带后缀不重复
		{"  多行输出\n解释一行", "多行输出工作群"},     // 只取首行
		{"", ""},                        // 空 → 不改名
		{"未命名工作群", ""},                // 占位名 → 不改名
		{"这是一个非常长的群名字超过了十二个字的限制", "这是一个非常长的群名字超工作群"}, // 截到 12 字 + 后缀
	}
	for _, c := range cases {
		if got := cleanGroupName(c.in); got != c.want {
			t.Errorf("cleanGroupName(%q)=%q，期望 %q", c.in, got, c.want)
		}
	}
}
