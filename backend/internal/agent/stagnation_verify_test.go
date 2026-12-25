package agent

import (
	"testing"
)

func TestVerificationRunCommandResetsStagnation(t *testing.T) {
	a := &ReActAgent{subAgent: true}
	// 连续 35 轮运行测试命令：每次跑测试都是有效验证证据，绝不应触发 ErrLoopExit
	streak := 0
	for r := 1; r <= 35; r++ {
		calls := []ToolCall{{Name: "RunCommand", Input: map[string]any{"command": "node --test tests/sim.test.js"}}}
		results := []ToolResult{{Tool: "RunCommand", Success: true, Output: "# pass 29"}}
		_, next, err := a.stagnationGuard(streak, calls, results, 0, nil)
		if err != nil {
			t.Fatalf("round %d verification RunCommand should not trigger stagnation exit: %v", r, err)
		}
		streak = next
	}

	// 对照：连续纯 ReadFile 探查仍会触发停滞硬杀
	streak = 0
	exitSeen := false
	for r := 1; r <= stagnationExitRounds+1; r++ {
		calls := []ToolCall{{Name: "ReadFile", Input: map[string]any{"path": "x"}}}
		results := []ToolResult{{Tool: "ReadFile", Success: true, Output: "x"}}
		_, next, err := a.stagnationGuard(streak, calls, results, 0, nil)
		streak = next
		if err != nil {
			exitSeen = true
			break
		}
	}
	if !exitSeen {
		t.Fatal("pure ReadFile loop must still trigger stagnation exit")
	}
}
