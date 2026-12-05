package tool

// discuss_guard_test.go 讨论模式硬门（D3，2026-12-05）。
//
// 为什么必须是硬门：提示词里写"先讨论别动手"只是软约束，模型在长循环里照样会写
// 文件；而讨论中的写操作会覆盖用户正在评审的产物。所以判据是**工单状态**（读取器
// 每次调用实时查），拦在 Registry.Dispatch 的执行之前。

import (
	"context"
	"strings"
	"testing"
)

func TestDiscussGuardBlocksWrites(t *testing.T) {
	discussing := true
	ctx := WithDiscussGuard(context.Background(), func() bool { return discussing })

	r := NewBuiltinRegistry(t.TempDir(), nil, nil)

	// 写类工具：一律拒绝，且错误要说人话（模型看得懂才会改口）
	for _, name := range []string{"WriteFile", "EditFile", "RunCommand", "HTTPPost"} {
		res, err := r.Dispatch(ctx, name, map[string]any{"path": "a.txt", "content": "x", "command": "echo hi"})
		if err != nil {
			t.Fatalf("%s 应返回工具级错误而不是 err: %v", name, err)
		}
		if res.Success {
			t.Errorf("%s 在讨论模式下不该成功", name)
			continue
		}
		if !strings.Contains(res.Error, "讨论中") {
			t.Errorf("%s 的拒绝理由应说明是讨论模式，got %q", name, res.Error)
		}
	}

	// 只读工具：放行（否则讨论都讨论不了）。
	if res, err := r.Dispatch(ctx, "ListDir", map[string]any{"path": "."}); err != nil || res == nil {
		t.Fatalf("ListDir 应放行: err=%v res=%+v", err, res)
	} else if !res.Success {
		t.Errorf("ListDir 在讨论模式下应可执行，got %q", res.Error)
	}

	// 说「继续」：读取器翻成 false，写类立刻放行（不需要重建 ctx / 重启 Agent）
	discussing = false
	res, err := r.Dispatch(ctx, "WriteFile", map[string]any{"path": "out.txt", "content": "ok"})
	if err != nil || res == nil || !res.Success {
		t.Fatalf("退出讨论后 WriteFile 应放行: err=%v res=%+v", err, res)
	}
}

// 未注入读取器 = 不限制（缺省行为不变，老路径零影响）。
func TestDiscussGuardAbsentMeansNoRestriction(t *testing.T) {
	r := NewBuiltinRegistry(t.TempDir(), nil, nil)
	if res, err := r.Dispatch(context.Background(), "WriteFile", map[string]any{"path": "a.txt", "content": "x"}); err != nil || res == nil || !res.Success {
		t.Fatalf("未注入讨论读取器时不该拦: err=%v res=%+v", err, res)
	}
	if InDiscussMode(context.Background()) {
		t.Error("未注入时应读作 false")
	}
}

// WithDiscussGuard(nil) 原样返回（不引入"永远 false 的读取器"这种隐蔽语义）。
func TestDiscussGuardNilIsNoop(t *testing.T) {
	ctx := context.Background()
	if got := WithDiscussGuard(ctx, nil); got != ctx {
		t.Error("nil 读取器应原样返回 ctx")
	}
}
