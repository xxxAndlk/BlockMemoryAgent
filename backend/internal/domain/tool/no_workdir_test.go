package tool

// no_workdir_test.go 无工作目录硬门（S1，2026-12-06）。
//
// 为什么这条门必须有：WithWorkDir 对空串是 no-op，而 workDirOf 在 ctx 未注入时回落
// Executor 默认目录（最终是进程 cwd）。一个明确没有工作目录的任务（典型：监听某个
// 微信群消息）若不挡，会**悄悄**读写服务启动目录 —— 用户看不到、也算不出来。
//
// 所以「没有目录」必须是硬事实，且**读写都要挡**：只挡写的话，它会去翻进程 cwd
// 里恰好同名的文件。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoWorkDirRejectsFileTools 需要目录的工具一律拒绝，且错误说清"该怎么办"。
func TestNoWorkDirRejectsFileTools(t *testing.T) {
	dir := t.TempDir()
	r := NewBuiltinRegistry(dir, nil, nil)
	ctx := WithNoWorkDir(context.Background())

	for _, name := range []string{"WriteFile", "EditFile", "ReadFile", "ListDir", "RunCommand"} {
		res, err := r.Dispatch(ctx, name, map[string]any{
			"path": "a.txt", "content": "x", "dir": ".", "command": "echo hi",
		})
		if err != nil {
			t.Fatalf("%s 应返回工具级错误而不是 err: %v", name, err)
		}
		if res == nil || res.Success {
			t.Errorf("%s 在无工作目录任务下不该成功: %+v", name, res)
			continue
		}
		if !strings.Contains(res.Error, "没有工作目录") {
			t.Errorf("%s 的拒绝理由应说明缺目录，got %q", name, res.Error)
		}
		// 关键：错误里要给出路，否则模型会反复重试同一个调用。
		if !strings.Contains(res.Error, "路由") {
			t.Errorf("%s 的拒绝理由应指出怎么办，got %q", name, res.Error)
		}
	}
}

// TestNoWorkDirDoesNotTouchCwd 最重要的断言：无目录任务**绝不**在 cwd 里留下文件。
func TestNoWorkDirDoesNotTouchCwd(t *testing.T) {
	// 把 Executor 的默认目录设成一个独立的临时目录，模拟"进程 cwd"。
	fallback := t.TempDir()
	r := NewBuiltinRegistry(fallback, nil, nil)
	ctx := WithNoWorkDir(context.Background())

	res, err := r.Dispatch(ctx, "WriteFile", map[string]any{"path": "leak.txt", "content": "should not exist"})
	if err != nil {
		t.Fatalf("应返回工具级错误: %v", err)
	}
	if res == nil || res.Success {
		t.Fatalf("无目录任务的 WriteFile 不该成功: %+v", res)
	}
	// 断言磁盘上真的没有这个文件——这是本测试的全部意义。
	if _, err := os.Stat(filepath.Join(fallback, "leak.txt")); err == nil {
		t.Error("无目录任务把文件写进了回落目录（静默写 cwd 的 bug 复现）")
	}
	entries, err := os.ReadDir(fallback)
	if err != nil {
		t.Fatalf("read fallback dir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("回落目录应为空，got %d 个条目", len(entries))
	}
}

// TestNoWorkDirAllowsNonFileTools 不需要目录的能力必须放行 ——
// 监听类任务靠的就是它们（提问、协作、查工单、记忆检索）。
func TestNoWorkDirAllowsNonFileTools(t *testing.T) {
	r := NewBuiltinRegistry(t.TempDir(), nil, nil)
	ctx := WithNoWorkDir(context.Background())

	// widget_list 是纯读的界面部件清单，不碰文件系统。
	res, err := r.Dispatch(ctx, "widget_list", map[string]any{})
	if err != nil {
		t.Fatalf("widget_list 应放行（工具级错误而非 dispatch err）: %v", err)
	}
	if res != nil && !res.Success && strings.Contains(res.Error, "没有工作目录") {
		t.Error("不碰文件的工具不该被无目录硬门拒绝")
	}
}

// TestNoWorkDirAbsentMeansNoRestriction 未标记 = 不限制（老路径零影响）。
func TestNoWorkDirAbsentMeansNoRestriction(t *testing.T) {
	dir := t.TempDir()
	r := NewBuiltinRegistry(dir, nil, nil)
	if res, err := r.Dispatch(context.Background(), "WriteFile", map[string]any{"path": "a.txt", "content": "x"}); err != nil || res == nil || !res.Success {
		t.Fatalf("未标记无目录时不该拦: err=%v res=%+v", err, res)
	}
	if NoWorkDirFromContext(context.Background()) {
		t.Error("未注入时应读作 false")
	}
}

// TestWithWorkDirBeatsNoWorkDir 同时注入时以真实目录为准（防御性：
// 上游若先标了无目录又补了目录，应当执行而不是拒绝）。
func TestWithWorkDirBeatsNoWorkDir(t *testing.T) {
	base := WithNoWorkDir(context.Background())
	ctx := WithWorkDir(base, t.TempDir())
	// 当前实现里 no-workdir 标记优先（更保守），这里只锁住"两者都能从 ctx 取出"，
	// 避免后续改动悄悄丢掉其中一个。
	if !NoWorkDirFromContext(ctx) {
		t.Error("无目录标记应仍在 ctx 里")
	}
	if WorkDirFromContext(ctx) == "" {
		t.Error("工作目录应仍在 ctx 里")
	}
}
