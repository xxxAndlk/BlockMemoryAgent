package tool

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
)

type guiFakeTool struct {
	mu      sync.Mutex
	name    string
	outputs []string
	calls   int
}

func (f *guiFakeTool) Name() string      { return f.name }
func (f *guiFakeTool) Aliases() []string { return nil }
func (f *guiFakeTool) Execute(context.Context, map[string]any) *Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	output := "ok"
	if len(f.outputs) > 0 {
		index := f.calls
		if index >= len(f.outputs) {
			index = len(f.outputs) - 1
		}
		output = f.outputs[index]
	}
	f.calls++
	return &Result{Tool: f.name, Success: true, Output: output}
}
func (f *guiFakeTool) Description() string             { return f.name }
func (f *guiFakeTool) InputSchema() *jsonschema.Schema { return nil }
func (f *guiFakeTool) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func guiTestContext() context.Context {
	return WithRoleID(WithAgentID(context.Background(), "gui-test"), "test_assistant")
}

func TestGUIRouterRejectsDesktopBrowserWhenPlaywrightAvailable(t *testing.T) {
	r := NewBuiltinRegistry(t.TempDir(), nil, nil)
	r.SetPluginVisibility(func(roleID, name string) (bool, bool) {
		return strings.Contains(name, "__"), roleID == "test_assistant"
	})
	r.Register(&guiFakeTool{name: "ui_preview__browser_snapshot"})
	desktop := &guiFakeTool{name: "host_computer_use__browser_navigate"}
	r.Register(desktop)

	result, err := r.Dispatch(guiTestContext(), desktop.name, map[string]any{"url": "https://example.com"})
	if err != nil {
		t.Fatalf("路由拒绝应作为工具结果回灌: %v", err)
	}
	if result.Success || !strings.Contains(result.Error, "ui_preview") {
		t.Fatalf("应引导到语义浏览器: %+v", result)
	}
	if desktop.callCount() != 0 {
		t.Fatal("错误通道不得产生真实桌面副作用")
	}
}

func TestGUIRouterBlocksConsecutiveAndUnchangedNavigation(t *testing.T) {
	r := NewBuiltinRegistry(t.TempDir(), nil, nil)
	nav := &guiFakeTool{name: "ui_preview__browser_navigate", outputs: []string{"page stable"}}
	snapshot := &guiFakeTool{name: "ui_preview__browser_snapshot", outputs: []string{"page stable"}}
	r.Register(nav)
	r.Register(snapshot)

	first, err := r.Dispatch(guiTestContext(), nav.name, map[string]any{"url": "https://example.com/a"})
	if err != nil || !first.Success {
		t.Fatalf("首次导航应允许: result=%+v err=%v", first, err)
	}
	second, err := r.Dispatch(guiTestContext(), nav.name, map[string]any{"url": "https://example.com/b"})
	if err != nil || second.Success || !strings.Contains(second.Error, "连续导航") {
		t.Fatalf("连续输入不同 URL 也应拦截: result=%+v err=%v", second, err)
	}
	if _, err := r.Dispatch(guiTestContext(), snapshot.name, nil); err != nil {
		t.Fatalf("中间观察应允许: %v", err)
	}
	third, err := r.Dispatch(guiTestContext(), nav.name, map[string]any{"url": "https://example.com/a"})
	if err != nil || third.Success || !strings.Contains(third.Error, "重复导航") {
		t.Fatalf("无状态变化的同 URL 导航应拦截: result=%+v err=%v", third, err)
	}
	if nav.callCount() != 1 {
		t.Fatalf("被拦截的导航不得执行，calls=%d", nav.callCount())
	}
}

func TestGUINoVisibleChangeHardStops(t *testing.T) {
	r := NewBuiltinRegistry(t.TempDir(), nil, nil)
	click := &guiFakeTool{name: "ui_preview__browser_click", outputs: []string{"effect=no_visible_change"}}
	r.Register(click)

	for i := 1; i <= 3; i++ {
		result, err := r.Dispatch(guiTestContext(), click.name, map[string]any{"ref": "e1"})
		if i < 3 {
			if err != nil {
				t.Fatalf("第 %d 次应先预警而非提前终止: %v", i, err)
			}
			if i == 2 && !strings.Contains(result.Output, "停滞预警") {
				t.Fatalf("第 2 次无进展应预警: %+v", result)
			}
			continue
		}
		if !errors.Is(err, ErrLoopExit) || result.Success || !strings.Contains(result.Error, "硬熔断") {
			t.Fatalf("第 3 次无进展应硬熔断: result=%+v err=%v", result, err)
		}
	}

	// 用户新消息开启新回合，旧计数不污染下一次明确续跑。
	r.ResetReadHistory("gui-test")
	result, err := r.Dispatch(guiTestContext(), click.name, map[string]any{"ref": "e1"})
	if err != nil || !result.Success {
		t.Fatalf("新回合不应继承旧熔断计数: result=%+v err=%v", result, err)
	}
}

func TestGUIHumanGatePauseAndSnapshotResume(t *testing.T) {
	r := NewBuiltinRegistry(t.TempDir(), nil, nil)
	snapshot := &guiFakeTool{name: "ui_preview__browser_snapshot", outputs: []string{
		"CAPTCHA: verify you are human",
		"Dashboard ready; button Save ref=e2",
	}}
	click := &guiFakeTool{name: "ui_preview__browser_click", outputs: []string{"saved"}}
	r.Register(snapshot)
	r.Register(click)

	asked := make(chan struct{})
	resume := make(chan struct{})
	var once sync.Once
	r.SetAskUserHook(func(ctx context.Context, question string, opts AskUserOptions) (string, error) {
		if !strings.Contains(question, "人工") || len(opts.Options) != 2 {
			t.Fatalf("人工接管问题/选项不完整: %q %+v", question, opts)
		}
		once.Do(func() { close(asked) })
		select {
		case <-resume:
			return "已完成，继续", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})

	type callResult struct {
		result *Result
		err    error
	}
	finished := make(chan callResult, 1)
	go func() {
		result, err := r.Dispatch(guiTestContext(), snapshot.name, nil)
		finished <- callResult{result: result, err: err}
	}()
	select {
	case <-asked:
	case <-time.After(2 * time.Second):
		t.Fatal("检测验证页后应进入人工接管")
	}

	// 提问尚未答复时，其他 GUI 动作不得继续执行。
	blocked, err := r.Dispatch(guiTestContext(), click.name, map[string]any{"ref": "e1"})
	if err != nil || blocked.Success || !strings.Contains(blocked.Error, "人工接管") {
		t.Fatalf("waiting_human 必须拒绝后续动作: result=%+v err=%v", blocked, err)
	}
	close(resume)
	var first callResult
	select {
	case first = <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("人工完成后应恢复原工具调用")
	}
	if first.err != nil || !strings.Contains(first.result.Output, "人工接管完成") {
		t.Fatalf("人工接管结果未回灌: result=%+v err=%v", first.result, first.err)
	}

	// 用户答复后仍不能直接用旧 ref；必须重新 snapshot。
	blocked, err = r.Dispatch(guiTestContext(), click.name, map[string]any{"ref": "e1"})
	if err != nil || blocked.Success || !strings.Contains(blocked.Error, "尚未确认") {
		t.Fatalf("恢复后旧元素操作应拒绝: result=%+v err=%v", blocked, err)
	}
	observed, err := r.Dispatch(guiTestContext(), snapshot.name, nil)
	if err != nil || !observed.Success {
		t.Fatalf("重新快照应允许: result=%+v err=%v", observed, err)
	}
	clicked, err := r.Dispatch(guiTestContext(), click.name, map[string]any{"ref": "e2"})
	if err != nil || !clicked.Success {
		t.Fatalf("新快照后的语义点击应允许: result=%+v err=%v", clicked, err)
	}
	if click.callCount() != 1 {
		t.Fatalf("只有最后一次新 ref 点击应真正执行，calls=%d", click.callCount())
	}
}

func TestGUIHumanGateWithoutHookFailsClosed(t *testing.T) {
	r := NewBuiltinRegistry(t.TempDir(), nil, nil)
	r.Register(&guiFakeTool{name: "ui_preview__browser_snapshot", outputs: []string{"请先登录"}})
	result, err := r.Dispatch(guiTestContext(), "ui_preview__browser_snapshot", nil)
	if !errors.Is(err, ErrLoopExit) || result.Success || !strings.Contains(result.Error, "人工接管") {
		t.Fatalf("无人工通道时必须停止而不是继续循环: result=%+v err=%v", result, err)
	}
}
