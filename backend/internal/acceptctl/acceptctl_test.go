package acceptctl

// acceptctl_test.go 控制面回归测试（WP0：skip / off / stop 围栏 / 代际隔离 / 幂等）。

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testScope() Scope {
	return Scope{SessionID: "sess-1", LogicalTaskID: "lt-1", TaskRevision: 3, WorkDir: "/w/proj"}
}

// TestSkipFencesActiveRun 当前任务链 skip：活跃运行被取消，旧 key 判定失效，
// 新 key 因 skip 拒绝（等价 C09/C10：skip 后当前任务与返工都不再验收）。
func TestSkipFencesActiveRun(t *testing.T) {
	ctx := context.Background()
	c := NewController(NewMemoryStore())
	scope := testScope()

	runCtx, key, ok, reason := c.Begin(ctx, scope, "on", "run-1")
	if !ok {
		t.Fatalf("Begin should pass: %s", reason)
	}
	if valid, why := c.Checkpoint(ctx, key, "on"); !valid {
		t.Fatalf("fresh run must be valid: %s", why)
	}

	ctrl, cancelled, err := c.Skip(ctx, scope, "用户要求不要测试，直接修复", "user")
	if err != nil {
		t.Fatalf("Skip: %v", err)
	}
	if cancelled != 1 {
		t.Fatalf("skip should cancel 1 active run, got %d", cancelled)
	}
	if !ctrl.SkipAcceptance || ctrl.AcceptanceGeneration != key.AcceptanceGeneration+1 {
		t.Fatalf("skip must fence generation: %+v", ctrl)
	}
	// 活跃运行的派生 ctx 被取消（等待循环立即醒来）。
	select {
	case <-runCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("skip must cancel the active run context")
	}
	// 旧 key 只归档。
	if valid, why := c.Checkpoint(ctx, key, "on"); valid || why != "not_active" {
		// 已从活跃表移除 → not_active；若代际先判则 generation_stale 也合法。
		if why != "generation_stale" {
			t.Fatalf("stale key must be rejected, got valid=%t why=%s", valid, why)
		}
	}
	// 同一任务链的新代际运行因 skip 拒绝。
	if _, _, ok, why := c.Begin(ctx, scope, "on", "run-2"); ok || why != "skipped" {
		t.Fatalf("skip must block new runs, got ok=%t why=%s", ok, why)
	}
	// 新任务链（新逻辑任务 ID）不受影响（C11）。
	if _, _, ok, why := c.Begin(ctx, Scope{SessionID: "sess-1", LogicalTaskID: "lt-2", WorkDir: "/w/proj"}, "on", "run-3"); !ok {
		t.Fatalf("new task chain must not inherit skip: %s", why)
	}
}

// TestClearSkip 解除 skip 后允许新验代（C11 用户明确恢复测试）。
func TestClearSkip(t *testing.T) {
	ctx := context.Background()
	c := NewController(NewMemoryStore())
	scope := testScope()
	if _, _, err := c.Skip(ctx, scope, "skip", "user"); err != nil {
		t.Fatalf("Skip: %v", err)
	}
	if _, err := c.ClearSkip(ctx, scope, "user"); err != nil {
		t.Fatalf("ClearSkip: %v", err)
	}
	if _, _, ok, why := c.Begin(ctx, scope, "on", "run-2"); !ok {
		t.Fatalf("after clear skip, run should pass: %s", why)
	}
}

// TestSkipIdempotent 重复 skip 不推进代际、不取消任何东西（§9.1 第 6 条）。
func TestSkipIdempotent(t *testing.T) {
	ctx := context.Background()
	c := NewController(NewMemoryStore())
	scope := testScope()
	ctrl, _, _ := c.Skip(ctx, scope, "same", "user")
	gen := ctrl.AcceptanceGeneration
	ctrl2, cancelled, err := c.Skip(ctx, scope, "same", "user")
	if err != nil {
		t.Fatalf("Skip: %v", err)
	}
	if cancelled != 0 || ctrl2.AcceptanceGeneration != gen {
		t.Fatalf("repeated skip must be idempotent: gen %d -> %d cancelled=%d", gen, ctrl2.AcceptanceGeneration, cancelled)
	}
}

// TestDuplicateBeginRejected 同一任务链重复申请（重复终答钩子）被拒，不重复派发。
func TestDuplicateBeginRejected(t *testing.T) {
	ctx := context.Background()
	c := NewController(NewMemoryStore())
	scope := testScope()
	_, _, ok, _ := c.Begin(ctx, scope, "on", "run-1")
	if !ok {
		t.Fatal("first begin must pass")
	}
	if _, _, ok2, why := c.Begin(ctx, scope, "on", "run-2"); ok2 || why != "running" {
		t.Fatalf("second begin must be rejected, got ok=%t why=%s", ok2, why)
	}
}

// TestWorkDirModeOffCancels 关闭测试助手：活跃验收立即取消并推进代际（C06），
// 重开的运行仍被拒（mode=off 在 checkpoint 里即时生效）。
func TestWorkDirModeOffCancels(t *testing.T) {
	ctx := context.Background()
	c := NewController(NewMemoryStore())
	scope := testScope()
	runCtx, key, ok, _ := c.Begin(ctx, scope, "on", "run-1")
	if !ok {
		t.Fatal("begin must pass")
	}
	cancelled, err := c.SetWorkDirMode(ctx, scope.WorkDir, "off")
	if err != nil {
		t.Fatalf("SetWorkDirMode: %v", err)
	}
	if cancelled != 1 {
		t.Fatalf("off should cancel 1 run, got %d", cancelled)
	}
	select {
	case <-runCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("off must cancel active run context")
	}
	if valid, why := c.Checkpoint(ctx, key, "off"); valid {
		t.Fatalf("off must invalidate checkpoint: %s", why)
	}
	// 记录已落盘（重启后依然 disabled）。
	ctrl, err := c.store.Load(ctx, scope.SessionID, scope.LogicalTaskID)
	if err != nil || ctrl == nil {
		t.Fatalf("control must persist: %v", err)
	}
	if ctrl.TesterModeSnapshot != "off" || ctrl.State != StateDisabled {
		t.Fatalf("control must be disabled, got %+v", ctrl)
	}
}

// TestStopFenceIdempotent 停止围栏幂等：第一次取消活跃运行并推进代际，第二次 no-op。
func TestStopFenceIdempotent(t *testing.T) {
	ctx := context.Background()
	c := NewController(NewMemoryStore())
	scope := testScope()
	runCtx, _, ok, _ := c.Begin(ctx, scope, "on", "run-1")
	if !ok {
		t.Fatal("begin must pass")
	}
	if n := c.FenceSession(ctx, scope.SessionID, "stop_all"); n != 1 {
		t.Fatalf("fence should cancel 1 run, got %d", n)
	}
	select {
	case <-runCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("stop must cancel active acceptance run")
	}
	if n := c.FenceSession(ctx, scope.SessionID, "stop_all"); n != 0 {
		t.Fatalf("repeated fence must be idempotent, got %d", n)
	}
	if c.ActiveRuns(scope.SessionID) != 0 {
		t.Fatal("no active run should remain")
	}
}

// TestGenerationIsolation 推进代际后旧 key 的 checkpoint 判定 generation_stale，
// 迟到回调只归档不改变当前状态（C04/C13）。
func TestGenerationIsolation(t *testing.T) {
	ctx := context.Background()
	c := NewController(NewMemoryStore())
	scope := testScope()
	_, key, ok, _ := c.Begin(ctx, scope, "on", "run-1")
	if !ok {
		t.Fatal("begin must pass")
	}
	// 直接推进代际（模拟 off/skip 之外的围栏来源）。
	ctrl := c.Control(ctx, scope)
	ctrl.AcceptanceGeneration++
	c.mu.Lock()
	c.cache[scope.TaskKey()] = ctrl
	_ = c.saveLocked(ctx, ctrl)
	c.mu.Unlock()

	if valid, why := c.Checkpoint(ctx, key, "on"); valid || why != "generation_stale" {
		t.Fatalf("old generation must be rejected: valid=%t why=%s", valid, why)
	}
	c.Finish(ctx, key, StatePassed, "late")
	evs, _ := c.Events(ctx, scope.SessionID, scope.LogicalTaskID)
	var sawStale bool
	for _, ev := range evs {
		if ev.Kind == RunEventStaleArchived && ev.RunID == key.RunID {
			sawStale = true
		}
	}
	if !sawStale {
		t.Fatalf("late callback must be archived in ledger: %+v", evs)
	}
}

// TestDetectSkipAcceptance 控制短语识别：明确 skip 命中、局部否定不误伤。
func TestDetectSkipAcceptance(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"不要测试了，开始修复", true},
		{"跳过验收，直接改", true},
		{"别再测了", true},
		{"不用再做测试了", true},
		{"关掉验收，先修 bug", true},
		{"不要测试环境的数据", false}, // 局部否定，不是验收控制
		{"不要跳过测试", false},    // 反否决
		{"继续测试", false},
		{"", false},
	}
	for _, tc := range cases {
		got, _ := DetectSkipAcceptance(tc.text)
		if got != tc.want {
			t.Errorf("DetectSkipAcceptance(%q)=%v, want %v", tc.text, got, tc.want)
		}
	}
}

// TestObserverReceivesControlEvents 控制事件经 observer 可见（UI/诊断接线）。
func TestObserverReceivesControlEvents(t *testing.T) {
	ctx := context.Background()
	c := NewController(NewMemoryStore())
	var got atomic.Int32
	c.SetObserver(func(sessionID, kind, detail string) {
		if sessionID == "sess-1" {
			got.Add(1)
		}
	})
	if _, _, err := c.Skip(ctx, testScope(), "skip", "user"); err != nil {
		t.Fatalf("Skip: %v", err)
	}
	if got.Load() == 0 {
		t.Fatal("observer must receive skip event")
	}
}

// TestNormalizeWorkDir 工作目录归一化（Windows 大小写不敏感）。
func TestNormalizeWorkDir(t *testing.T) {
	a := NormalizeWorkDir(`D:\W\Proj\`)
	b := NormalizeWorkDir(`d:/w/proj`)
	if a == "" || b == "" || a != b {
		t.Fatalf("workdir normalize mismatch: %q vs %q", a, b)
	}
	if !strings.HasPrefix(a, "d:") && !strings.HasPrefix(a, "/") {
		t.Fatalf("unexpected normalized dir: %q", a)
	}
}

// TestWorkDirModeOffIdempotentAcrossRestart 重复 off 不推进代际、不追加事件；
// 跨重启后内存 mode 丢失，也必须以持久化 disabled 投影判重。
func TestWorkDirModeOffIdempotentAcrossRestart(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	c := NewController(store)
	scope := testScope()
	if _, _, ok, why := c.Begin(ctx, scope, "on", "run-off"); !ok {
		t.Fatalf("Begin: %s", why)
	}
	if _, err := c.SetWorkDirMode(ctx, scope.WorkDir, "off"); err != nil {
		t.Fatal(err)
	}
	first := c.Control(ctx, scope).AcceptanceGeneration
	eventsBefore, err := c.Events(ctx, scope.SessionID, scope.LogicalTaskID)
	if err != nil {
		t.Fatal(err)
	}

	// 同一进程重复 off。
	if cancelled, err := c.SetWorkDirMode(ctx, scope.WorkDir, "off"); err != nil || cancelled != 0 {
		t.Fatalf("重复 off 应无副作用: cancelled=%d err=%v", cancelled, err)
	}
	// 模拟进程重启：共享持久化 store，但 modes/cache/active 全部重建。
	restarted := NewController(store)
	if cancelled, err := restarted.SetWorkDirMode(ctx, scope.WorkDir, "off"); err != nil || cancelled != 0 {
		t.Fatalf("重启后重复 off 应无副作用: cancelled=%d err=%v", cancelled, err)
	}
	second := restarted.Control(ctx, scope).AcceptanceGeneration
	if first != second {
		t.Fatalf("重复 off 不得推进代际: %d -> %d", first, second)
	}
	eventsAfter, err := restarted.Events(ctx, scope.SessionID, scope.LogicalTaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(eventsAfter) != len(eventsBefore) {
		t.Fatalf("重复 off 不得追加事件: %d -> %d", len(eventsBefore), len(eventsAfter))
	}
}
