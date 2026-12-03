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

	"github.com/blockmemory/agent/backend/internal/domain/role"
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
