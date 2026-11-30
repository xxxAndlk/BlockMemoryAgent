package agent

import "testing"

func TestStagnationGuardBrowserNoVisibleChangeIsNotProductive(t *testing.T) {
	a := &ReActAgent{subAgent: true}
	calls := []ToolCall{{Name: "ui_preview__browser_click", Input: map[string]any{"ref": "e1"}}}
	_, streak, err := a.stagnationGuard(5, calls, []ToolResult{{
		Tool: calls[0].Name, Success: true, Output: "effect=no_visible_change",
	}}, 0, nil)
	if err != nil {
		t.Fatalf("未达通用守卫上限不应报错: %v", err)
	}
	if streak != 6 {
		t.Fatalf("no_visible_change 不得重置停滞计数，got %d want 6", streak)
	}

	_, streak, err = a.stagnationGuard(5, calls, []ToolResult{{
		Tool: calls[0].Name, Success: true, Output: "clicked; dialog opened",
	}}, 0, nil)
	if err != nil || streak != 0 {
		t.Fatalf("确认真实变化才重置计数: streak=%d err=%v", streak, err)
	}
}
