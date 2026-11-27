package tool

import (
	"context"
	"strings"
	"testing"
)

type guidedPluginTool struct {
	fakePluginTool
	instructions string
}

func (g *guidedPluginTool) PluginInstructions() string { return g.instructions }

func TestToolMountDisclosesServerInstructionsOnce(t *testing.T) {
	r := NewBuiltinRegistry(t.TempDir(), nil, nil)
	r.SetPluginVisibility(func(_, name string) (bool, bool) {
		return strings.HasPrefix(name, "guided__"), true
	})
	r.Register(&guidedPluginTool{fakePluginTool: fakePluginTool{name: "guided__one"}, instructions: "API first; UIA before coordinates."})
	r.Register(&guidedPluginTool{fakePluginTool: fakePluginTool{name: "guided__two"}, instructions: "API first; UIA before coordinates."})
	ctx := WithRoleID(WithAgentID(context.Background(), "scope-guide"), "meta")

	result := r.DispatchForTest(ctx, "tool_mount", map[string]any{"tools": []any{"guided__one", "guided__two"}})
	if !result.Success || !strings.Contains(result.Output, "API first") {
		t.Fatalf("挂载结果应包含服务端说明: %+v", result)
	}
	if count := strings.Count(result.Output, "API first"); count != 1 {
		t.Fatalf("同插件说明应去重，出现 %d 次", count)
	}
	if strings.Contains(result.Output, "API first; API first") {
		t.Fatal("说明不得重复拼接")
	}
}

func TestToolNameSuggestionsUseRealVisibleNames(t *testing.T) {
	r := NewBuiltinRegistry(t.TempDir(), nil, nil)
	r.SetPluginVisibility(func(roleID, name string) (bool, bool) {
		if strings.HasPrefix(name, "host_computer_use__") {
			return true, roleID == "test_assistant"
		}
		return false, false
	})
	r.Register(&fakePluginTool{name: "host_computer_use__type"})
	r.Register(&fakePluginTool{name: "host_computer_use__key"})
	ctx := WithRoleID(WithAgentID(context.Background(), "scope-suggest"), "test_assistant")

	mounted := r.DispatchForTest(ctx, "tool_mount", map[string]any{"tools": []any{"host_computer_use__type_text"}})
	if !strings.Contains(mounted.Output, "相近可用工具") || !strings.Contains(mounted.Output, "host_computer_use__type") {
		t.Fatalf("挂载错误应建议真实工具名: %+v", mounted)
	}
	_, err := r.Dispatch(ctx, "key_press", nil)
	if err == nil || !strings.Contains(err.Error(), "host_computer_use__key") {
		t.Fatalf("执行错误应建议真实工具名: %v", err)
	}
}
