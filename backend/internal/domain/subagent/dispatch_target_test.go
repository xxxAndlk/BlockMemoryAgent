package subagent

// dispatch_target_test.go 受控派发的目标角色门禁（2026-12-02）。
//
// DispatchBoundTask / DispatchClaimed 是工单执行的唯一入口，它们原本用
// IsOrchestratorRole 拒绝"编排者"。Bot 定为 domain 类型之后，IsOrchestratorRole
// 对 bot:xxx 返回 true——门禁把自己的执行单元挡在外面，工单永远派不出去。
//
// 这个门禁的真实语义是"拒绝会话顶层编排者"，不是"拒绝所有 domain 类型"：
// Bot 虽然承接一整块活（domain），它本身仍是工单的执行单元。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/domain/orchestrator"
	"github.com/blockmemory/agent/backend/internal/domain/role"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/mailbox"
	"github.com/blockmemory/agent/backend/internal/team"
	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/types"
)

func newDispatchTargetRegistry(t *testing.T) *role.Registry {
	t.Helper()
	cfg := &config.RoleConfigFile{
		FixedRoles: []types.RoleDefinition{
			{ID: "bot_router", Name: "总管", Type: enums.RoleTypeMeta,
				SystemPrompt: "你是总管。", Tools: []string{"create_ticket"}, CanBeCalled: false},
			{ID: "scout", Name: "侦察员", Type: enums.RoleTypeFixed,
				SystemPrompt: "你是侦察员。", Tools: []string{"ReadFile"}, CanBeCalled: true},
		},
	}
	reg := role.NewRegistry(cfg)
	// Bot 合成角色的真实形态：domain 类型、Parents 含总管。
	if err := reg.Register(&types.RoleDefinition{
		ID: "bot:bot_code_assistant", Name: "代码助手", Type: enums.RoleTypeDomain,
		SystemPrompt: "你是代码助手。", Tools: []string{"WriteFile"},
		CanBeCalled: true, Parents: []string{"bot_router"},
	}); err != nil {
		t.Fatalf("注册 Bot 角色: %v", err)
	}
	return reg
}

// 门禁必须允许 Bot（domain 类型的工单执行单元）。
func TestDispatchTarget_AllowsBotDomainRole(t *testing.T) {
	reg := newDispatchTargetRegistry(t)
	d := NewDispatcher(reg, nil, nil, nil, nil)

	_, err := d.DispatchBoundTask(context.Background(), team.AutoTaskSpec{
		RoleID: "bot:bot_code_assistant",
		Task:   "改一个字段名",
	})
	// 后续会因为缺少模型/工具等依赖失败，但**不能**是"编排者不允许"这个原因。
	if err != nil && strings.Contains(err.Error(), "executor roles only") {
		t.Fatalf("Bot 是 domain 类型但它是工单执行单元，被'编排者'门禁拒绝了: %v", err)
	}
}

// 真正的编排者仍然必须被拒：总管（meta）不能被当成执行者派活。
func TestDispatchTarget_RejectsRouterMeta(t *testing.T) {
	reg := newDispatchTargetRegistry(t)
	d := NewDispatcher(reg, nil, nil, nil, nil)

	_, err := d.DispatchBoundTask(context.Background(), team.AutoTaskSpec{
		RoleID: "bot_router",
		Task:   "不该被派活",
	})
	if err == nil || !strings.Contains(err.Error(), "executor roles only") {
		t.Fatalf("总管是编排者，必须被门禁拒绝，得到: %v", err)
	}
}

// 自认领入口同样要放行 Bot、拒绝总管。
func TestDispatchTarget_ClaimedSameRule(t *testing.T) {
	reg := newDispatchTargetRegistry(t)

	_, err := NewDispatcher(reg, nil, nil, nil, nil).DispatchClaimed(context.Background(), team.Claim{
		SessionID: "s1", Task: team.TaskContract{TaskID: "t1", RoleID: "bot_router", Task: "x"},
	})
	if err == nil || !strings.Contains(err.Error(), "executor roles only") {
		t.Fatalf("自认领也应拒绝总管，得到: %v", err)
	}
}

// ---- 工单派发入口（DispatchWorkerTask，2026-12-02 D27）----
//
// Bot 是 domain 类型，于是 dispatchOne 里每一条「按 domain 类型生效」的编排续作规则
// 都会落到工单上。它们是为 LLM 编排者设计的：拒绝文案是写给能读懂并改口的调用方看的
// （「请细分命名」「请用 reuse_agent_id」）。工单执行器读不了——被拒一次，这张工单就
// 直接 failed。下面三条逐个钉住。

// workerCtx 按生产形态构造调用方：总管就是会话顶层（agentID == sessionID），
// 它的角色经 sessionRoleFn 解析——不是树上的子节点。
func workerCtx() context.Context {
	return tool.WithSessionID(agent.WithAgentID(context.Background(), "s1"), "s1")
}

func botWorkerSpec(taskID string) team.AutoTaskSpec {
	return team.AutoTaskSpec{
		// 受控入口要求 TaskID/AttemptID 非空做 fence（迟到结果不串单）。
		TaskID: taskID, AttemptID: "att_" + taskID,
		RoleID: "bot:bot_code_assistant", Domain: "代码助手",
		Task: "把 login.go 里的变量名改成 userName", Responsibility: "负责实现与自验",
	}
}

// newWorkerDispatchEnv 能真跑起子 Agent 的最小环境（与 idle_pool_test 同构）：
// 过了门禁之后 dispatchOne 会在 goroutine 里起子 Agent，依赖给全，收尾路径才不会二次 panic。
func newWorkerDispatchEnv(t *testing.T, reg *role.Registry) *Dispatcher {
	t.Helper()
	d := NewDispatcher(reg, &mockModelFactory{provider: &scriptProvider{lines: []string{"done"}}},
		tool.NewBuiltinRegistry(t.TempDir(), nil, nil), mailbox.New(), agent.NopMemoryPipeline{})
	d.WithLoopConfigByRole(func(string) agent.LoopConfig { return agent.LoopConfig{MaxIterations: 5} })
	tr := orchestrator.NewTree("s1", nil)
	d.WithTree(func(string) *orchestrator.Tree { return tr })
	// 会话顶层 = 总管（bot_router，meta 类型）。
	d.WithSessionRoleResolver(func(string) string { return "bot_router" })
	return d
}

// TestWorkerDispatch_IgnoresLegacyAllowlist 允许名单（config auto_dispatch_roles）是 C-03
// 给固定叶角色冷启动用的，按角色 ID 枚举；Bot 的运行时角色 ID 是 bot:<id>，名单里永远没有它。
// 线上配置 auto_dispatch_roles: [code_assistant, test_assistant, scout] 下，任何 Bot 都派不出去。
func TestWorkerDispatch_IgnoresLegacyAllowlist(t *testing.T) {
	d := newWorkerDispatchEnv(t, newDispatchTargetRegistry(t)).
		WithAutoDispatchRoles([]string{"code_assistant", "test_assistant", "scout"})

	_, err := d.DispatchBoundTask(workerCtx(), botWorkerSpec("tk_a"))
	if err == nil || !strings.Contains(err.Error(), "not in allowed set") {
		t.Fatalf("旧入口应仍受允许名单约束（C-03 行为不变），得到: %v", err)
	}
	if _, err := d.DispatchWorkerTask(workerCtx(), botWorkerSpec("tk_a")); err != nil {
		t.Fatalf("工单入口不该受允许名单约束，得到: %v", err)
	}
}

// TestWorkerDispatch_SkipsSiblingDomainDedupe 同父同名活跃 domain 查重：同名并行会让回灌
// 摘要分不清责任域。Bot 的展示名就是 domain 名，同一个 Bot 并行接两张单
// （max_parallel > 1）会被它拒掉；并发上限的权威在工单侧，不在这里。
func TestWorkerDispatch_SkipsSiblingDomainDedupe(t *testing.T) {
	d := newWorkerDispatchEnv(t, newDispatchTargetRegistry(t))
	d.treeFn("s1").Register(orchestrator.Node{
		ID: "s1/bot-1", ParentID: "s1",
		Role: "bot:bot_code_assistant", Domain: "代码助手", Status: orchestrator.StatusRunning,
	})

	_, err := d.DispatchBoundTask(workerCtx(), botWorkerSpec("tk_a"))
	if err == nil || !strings.Contains(err.Error(), "同名活跃实例") {
		t.Fatalf("旧入口应保留同名查重，得到: %v", err)
	}
	if _, err := d.DispatchWorkerTask(workerCtx(), botWorkerSpec("tk_a")); err != nil {
		t.Fatalf("工单入口不该被同名查重拒绝，得到: %v", err)
	}
}

// TestWorkerDispatch_DoesNotEnterHotPool 热驻槽沿上一单的会话续作，且不处理工单绑定；
// 一单一隔离的 Bot 不进热驻池。对照组先证明这个环境里旧入口确实走热驻。
func TestWorkerDispatch_DoesNotEnterHotPool(t *testing.T) {
	d := newWorkerDispatchEnv(t, newDispatchTargetRegistry(t))
	d.WithDomainHotResident(domainHotConfig{
		Enabled: true, BaseTTL: time.Hour, ExtendPerReuse: time.Hour,
		MaxTTL: time.Hour, MaxPerSession: 4, TaskQueueLen: 4,
	})

	hotID, err := d.DispatchBoundTask(workerCtx(), botWorkerSpec("tk_hot"))
	if err != nil {
		t.Fatalf("对照组：旧入口派发失败: %v", err)
	}
	waitForCond(t, "对照组进入热驻池", func() bool { return d.pool.slot("s1", hotID) != nil })

	isoID, err := d.DispatchWorkerTask(workerCtx(), botWorkerSpec("tk_iso"))
	if err != nil {
		t.Fatalf("工单入口不该被热驻槽复用守卫拒绝: %v", err)
	}
	// 等这一单跑完再断言：真走了热驻的话，槽在收尾前就已经建好。
	waitForCond(t, "工单子 Agent 收尾", func() bool {
		n, ok := d.treeFn("s1").Get(isoID)
		return ok && n.Status != orchestrator.StatusRunning
	})
	if s := d.pool.slot("s1", isoID); s != nil {
		t.Fatal("工单派发进了热驻池，违背一单一隔离")
	}
}
