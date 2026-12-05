package subagent

// worker_resident_test.go Worker 长驻槽（S3，2026-12-06）。
//
// 三条硬性质，各自对应一个真实的坏结果：
//  1. 开关关 = 一单一隔离（两次派发不同槽）—— 回退路径必须可靠；
//  2. 开关开 = 同键复用（两次派发同一槽）—— 这就是"长驻"的定义；
//  3. 换 project_key = 换槽 —— 否则两个项目的上下文串在一起。
//
// 测的是**槽的身份**，不是模型输出：复用与否在池里是可判定的客观事实。

import (
	"testing"
	"time"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/team"
)

// workerRoleID 测试用的 Bot 运行时角色 ID。
//
// 为什么不能用 "domain"：那个是**会话顶层编排者**，isControlledDispatchTarget
// 会把它挡在受控派发之外（顶层不参与自动派工）。真实 Worker 跑的是
// bot:<id> 这种副本角色，测试必须用同一形态，否则测的就不是 Worker 路径。
const workerRoleID = "bot:resident-test"

// newWorkerResidentEnv 开启热驻 + Worker 长驻的测试环境。
func newWorkerResidentEnv(t *testing.T, workerHot bool) (*Dispatcher, *tool.Registry) {
	t.Helper()
	d, _, _, toolsReg := newIdleTestEnv(t, &scriptProvider{lines: []string{"done", "done", "done", "done"}}, time.Hour)
	// 注册一个 domain 类型的副本角色（Bot 的运行时形态）并允许 router 调用。
	base := d.registry.Get("domain")
	if base == nil {
		t.Fatal("测试环境缺 domain 基础角色")
	}
	clone := *base
	clone.ID = workerRoleID
	clone.CanBeCalled = true
	clone.Parents = nil // 不限制调用方：受控入口已经做过目标校验
	clone.Tools = append([]string(nil), base.Tools...)
	d.registry.Register(&clone)
	d.WithWorkerHotResident(workerHot)
	return d, toolsReg
}

// dispatchWorker 用 DispatchWorkerTask 派一张"工单"，slotKey 模拟执行器算出的槽键。
func dispatchWorker(t *testing.T, d *Dispatcher, slotKey, task string) string {
	t.Helper()
	ctx := dispatchCtx()
	if slotKey != "" {
		ctx = tool.WithWorkerSlotKey(ctx, slotKey)
	}
	id, err := d.DispatchWorkerTask(ctx, workerSpec(task))
	if err != nil {
		t.Fatalf("DispatchWorkerTask(%q): %v", slotKey, err)
	}
	return id
}

// TestWorkerResident_DisabledMeansIsolated 开关关：两次派发是两个不同的实例。
//
// 这是回退路径的锁：worker_hot_resident=false 时必须回到一单一隔离。
func TestWorkerResident_DisabledMeansIsolated(t *testing.T) {
	d, _ := newWorkerResidentEnv(t, false)
	key := "bot_backend@d:/proj/api"

	id1 := dispatchWorker(t, d, key, "第一单")
	waitForCond(t, "first idle", func() bool { return slotIdleOrGone(d, key) })

	id2 := dispatchWorker(t, d, key, "第二单")
	if id1 == id2 {
		t.Errorf("开关关闭时不该复用槽：两次都是 %s", id1)
	}
}

// TestWorkerResident_EnabledReusesSlot 开关开：同一个键两次派发命中同一个槽。
//
// 这是"长驻"的定义——上下文跨任务累积靠的就是同一个 Agent 实例。
func TestWorkerResident_EnabledReusesSlot(t *testing.T) {
	d, _ := newWorkerResidentEnv(t, true)
	key := "bot_backend@d:/proj/api"

	id1 := dispatchWorker(t, d, key, "第一单")
	waitForCond(t, "first idle", func() bool { return slotIdleOrGone(d, key) })

	// 第一单跑完后槽应该还在（Idle 热存），且 ID 就是槽键本身。
	if s := d.pool.slotByID(key); s == nil {
		t.Fatalf("第一单完成后槽应在池里（Idle 热存），key=%s id1=%s", key, id1)
	}
	if id1 != key {
		t.Errorf("Worker 槽 ID 应等于槽键（否则后续派发命不中），got %q want %q", id1, key)
	}

	id2 := dispatchWorker(t, d, key, "第二单")
	if id2 != id1 {
		t.Errorf("开关开启时同键应复用同一槽：%s vs %s", id1, id2)
	}
}

// TestWorkerResident_DifferentProjectSeparateSlots 换项目 = 换槽。
//
// 同一 Worker 在两个项目上的上下文必须隔离——这是"领域 × 项目"的核心，
// 混在一起会让 A 项目记得的东西污染 B 项目。
func TestWorkerResident_DifferentProjectSeparateSlots(t *testing.T) {
	d, _ := newWorkerResidentEnv(t, true)

	k1 := "bot_backend@d:/proj/api"
	k2 := "bot_backend@d:/proj/web"

	id1 := dispatchWorker(t, d, k1, "API 单")
	waitForCond(t, "api idle", func() bool { return slotIdleOrGone(d, k1) })
	id2 := dispatchWorker(t, d, k2, "Web 单")

	if id1 == id2 {
		t.Errorf("不同项目不该共用槽：%s", id1)
	}
}

// TestWorkerResident_NoDirSharesNoDirSlot 无目录任务共用一个 ∅ 槽（不是每次新建）。
//
// 监听类 Worker 同样需要记得自己监听哪个群——所以"无目录"是**一个上下文**，
// 不是"没有上下文"。
func TestWorkerResident_NoDirSharesNoDirSlot(t *testing.T) {
	d, _ := newWorkerResidentEnv(t, true)
	key := "bot_watch@∅"

	id1 := dispatchWorker(t, d, key, "监听群 A")
	waitForCond(t, "watch idle", func() bool { return slotIdleOrGone(d, key) })
	id2 := dispatchWorker(t, d, key, "监听群 B")

	if id1 != id2 {
		t.Errorf("无目录任务应共用 ∅ 槽：%s vs %s", id1, id2)
	}
}

// TestWorkerResident_EnabledOnlyWhenHotPoolExists 只开 worker 不开热驻池 = 不生效。
//
// 这个组合是配置错误（worker_hot_resident=true 但 domain_hot_resident_enabled=false），
// 必须安全退回一单一隔离，而不是算出一个永远命中不了的键。
func TestWorkerResident_EnabledOnlyWhenHotPoolExists(t *testing.T) {
	// newIdleTestEnv 已开热驻；这里显式关掉池再开 worker，验证两开关的依赖。
	d, _, _, _ := newIdleTestEnv(t, &scriptProvider{lines: []string{"x"}}, time.Hour)
	d.WithDomainHotResident(domainHotConfig{Enabled: false}) // 显式关掉池
	d.WithWorkerHotResident(true)

	if d.WorkerHotResidentEnabled() {
		t.Error("热驻池不存在时 WorkerHotResidentEnabled 必须为 false（否则算出的键永远命不中）")
	}
}

// slotIdleOrGone 槽已回到 idle（或已被 LRU 销毁）——派发完成的判定。
func slotIdleOrGone(d *Dispatcher, id string) bool {
	s := d.pool.slotByID(id)
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == slotIdle
}

// workerSpec 一张最小工单的派发规格。
func workerSpec(task string) team.AutoTaskSpec {
	return team.AutoTaskSpec{
		SessionID: "s1", TaskID: "t-" + task, AttemptID: "t-" + task + "-a1",
		RoleID: workerRoleID, Domain: "验证", Task: task,
		Responsibility: "负责验证", Mode: "execute",
		WorkDir: "/tmp/worker-spec",
	}
}
