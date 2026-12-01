package role

// 导入测试与角色配置相关的包。
import (
	"context"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// TestRegistry_Get_MetaAndFixed 验证 Registry.Get 对内置角色与固定角色的查询行为。
func TestRegistry_Get_MetaAndFixed(t *testing.T) {
	// 构造一个包含 MetaAgent 与两个固定角色的测试配置。
	cfg := &config.RoleConfigFile{
		MetaAgent: config.MetaAgentConfig{
			SystemPrompt: "meta prompt",
			ModelConfig:  types.AgentModelConfig{Model: "meta-model"},
		},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true},
			{ID: "ui_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, Parents: []string{"code_assistant"}},
		},
	}
	// 使用测试配置创建角色注册表。
	r := NewRegistry(cfg)

	// 查询内置 meta 角色，校验其系统提示词与配置一致。
	meta := r.Get("meta")
	if meta == nil || meta.SystemPrompt != "meta prompt" {
		t.Fatalf("unexpected meta role: %+v", meta)
	}

	// 查询固定角色 code_assistant，校验其 ID 正确。
	code := r.Get("code_assistant")
	if code == nil || code.ID != "code_assistant" {
		t.Fatalf("unexpected code role: %+v", code)
	}

	// 查询不存在的角色，应返回 nil。
	if r.Get("missing") != nil {
		t.Fatal("expected nil for missing role")
	}
}

// TestRegistry_CanCall 验证角色间的调用权限判断逻辑（A-02 语义：Parents 是
// 目标角色的允许直接父角色集合，不是调用方的可调用清单）。
func TestRegistry_CanCall(t *testing.T) {
	// 构造测试配置：code 不限父级、ui 仅允许 code_assistant 作父级（非编排者，永远不可达）、
	// meta_only 仅允许 meta 作父级、private 不可被调用。
	cfg := &config.RoleConfigFile{
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true},
			{ID: "ui_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, Parents: []string{"code_assistant"}},
			{ID: "meta_only", Type: enums.RoleTypeFixed, CanBeCalled: true, Parents: []string{"meta"}},
			{ID: "private", Type: enums.RoleTypeFixed, CanBeCalled: false},
		},
	}
	// 创建角色注册表。
	r := NewRegistry(cfg)

	// 空 Parents = 不限父级：meta/domain 均可调用。
	if !r.CanCall("meta", "code_assistant") {
		t.Error("meta should be able to call callable fixed role with empty parents")
	}
	if !r.CanCall("domain", "code_assistant") {
		t.Error("domain should be able to call callable fixed role with empty parents")
	}
	// 目标 Parents 显式限制父级：只允许 meta 时 domain 被拒。
	if !r.CanCall("meta", "meta_only") {
		t.Error("meta should be able to call role whitelisted for meta")
	}
	if r.CanCall("domain", "meta_only") {
		t.Error("domain should not call role whose parents whitelist excludes it")
	}
	// CanBeCalled=false 即使父级匹配也拒绝。
	if r.CanCall("meta", "private") {
		t.Error("meta should not be able to call non-callable fixed role")
	}
	// 固定角色不承担派发职责，Parent 关系不被反向解释为调用许可。
	if r.CanCall("ui_assistant", "code_assistant") {
		t.Error("fixed role should not dispatch via its own parents list")
	}
	if r.CanCall("code_assistant", "ui_assistant") {
		t.Error("fixed role should not dispatch other roles")
	}
	// 平级/环禁令保持：Meta→Meta、Domain→Domain、Domain→Meta 拒绝。
	if r.CanCall("meta", "meta") || r.CanCall("domain", "domain") || r.CanCall("domain", "meta") {
		t.Error("orchestrator peer/cyclic calls must be rejected")
	}
}

// TestRegistry_RegisterDynamic 验证运行时注册动态角色并立即被 Get/CanCall/CallableFixedRoles 发现。
func TestRegistry_RegisterDynamic(t *testing.T) {
	cfg := &config.RoleConfigFile{
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true},
		},
	}
	r := NewRegistry(cfg)

	// 初始状态只有 1 个固定角色可调用。
	if got := len(r.CallableFixedRoles()); got != 1 {
		t.Fatalf("expected 1 callable role, got %d", got)
	}

	// 注册一个动态角色。
	dyn := &types.RoleDefinition{
		ID:           "doc_reviewer",
		Name:         "Doc Reviewer",
		Type:         enums.RoleTypeDynamic,
		SystemPrompt: "review docs",
		CanBeCalled:  true,
	}
	if err := r.Register(dyn); err != nil {
		t.Fatalf("register failed: %v", err)
	}

	// Get 应能找到动态角色。
	got := r.Get("doc_reviewer")
	if got == nil || got.Name != "Doc Reviewer" {
		t.Fatalf("dynamic role not found: %+v", got)
	}

	// CanCall：meta 应可调用动态角色。
	if !r.CanCall("meta", "doc_reviewer") {
		t.Error("meta should be able to call callable dynamic role")
	}

	// CallableFixedRoles 应包含动态角色。
	callable := r.CallableFixedRoles()
	found := false
	for _, c := range callable {
		if c.ID == "doc_reviewer" {
			found = true
		}
	}
	if !found {
		t.Error("dynamic role missing from CallableFixedRoles")
	}

	// List 应包含 meta + domain + 1 fixed + 1 dynamic。
	if got := len(r.List()); got != 4 {
		t.Errorf("expected 4 roles in List, got %d", got)
	}
}

// TestRegistry_RegisterValidation 验证 Register 的参数校验。
func TestRegistry_RegisterValidation(t *testing.T) {
	r := NewRegistry(&config.RoleConfigFile{})

	cases := []struct {
		name string
		role *types.RoleDefinition
		want string
	}{
		{
			name: "empty id",
			role: &types.RoleDefinition{ID: "", Name: "X", Type: enums.RoleTypeDynamic, SystemPrompt: "p"},
			want: "id is required",
		},
		{
			name: "reserved meta",
			role: &types.RoleDefinition{ID: "meta", Name: "X", Type: enums.RoleTypeDynamic, SystemPrompt: "p"},
			want: "reserved",
		},
		{
			name: "reserved domain",
			role: &types.RoleDefinition{ID: "domain", Name: "X", Type: enums.RoleTypeDynamic, SystemPrompt: "p"},
			want: "reserved",
		},
		{
			name: "wrong type fixed",
			role: &types.RoleDefinition{ID: "r1", Name: "X", Type: enums.RoleTypeFixed, SystemPrompt: "p"},
			want: "only dynamic or domain type",
		},
		{
			// 2026-12-01 SuperAgent 重构：Meta 仍禁止运行时注册（唯一顶层元编排者）。
			name: "wrong type meta",
			role: &types.RoleDefinition{ID: "r3", Name: "X", Type: enums.RoleTypeMeta, SystemPrompt: "p"},
			want: "only dynamic or domain type",
		},
		{
			name: "empty prompt",
			role: &types.RoleDefinition{ID: "r2", Name: "X", Type: enums.RoleTypeDynamic, SystemPrompt: "  "},
			want: "system_prompt is required",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := r.Register(c.role)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("expected error %q, got %v", c.want, err)
			}
		})
	}
}

// TestRegistry_RegisterDomainType Bot 模式（2026-12-01）：Domain 类型可运行时注册，
// 注册后具备派发权（CanCall 放行）；这是「Bot 规格合成顶层角色」的前提。
func TestRegistry_RegisterDomainType(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles: []types.RoleDefinition{
			{ID: "chore", Type: enums.RoleTypeFixed, CanBeCalled: true},
		},
	}
	r := NewRegistry(cfg)

	// 未注册时 Dynamic 与 Domain 都不具备派发权（Get 不到）。
	if r.CanCall("bot_butler", "chore") {
		t.Fatal("未注册角色不应有派发权")
	}

	butler := &types.RoleDefinition{
		ID: "bot_butler", Name: "总管", Type: enums.RoleTypeDomain,
		SystemPrompt: "只派活不动手", Tools: []string{"ask_user"}, CanBeCalled: false,
	}
	if err := r.Register(butler); err != nil {
		t.Fatalf("Domain 类型应可注册: %v", err)
	}
	if got := r.Get("bot_butler"); got == nil || got.Type != enums.RoleTypeDomain {
		t.Fatalf("注册后应能取到且类型保持 domain, got %+v", got)
	}
	if !r.CanCall("bot_butler", "chore") {
		t.Fatal("Domain 类型总管应可派发固定角色")
	}
	if !r.IsDomainRole("bot_butler") {
		t.Fatal("IsDomainRole 应按类型识别出 bot_butler")
	}
	if r.IsMetaRole("bot_butler") {
		t.Fatal("IsMetaRole 不应把 domain 认成 meta")
	}
	if !r.IsOrchestratorRole("bot_butler") {
		t.Fatal("IsOrchestratorRole 应放行 domain 类型")
	}

	// 对照：Dynamic 类型注册成功但没有派发权（旧行为，确认没被顺手改坏）。
	leafish := &types.RoleDefinition{
		ID: "bot_exec", Name: "执行", Type: enums.RoleTypeDynamic,
		SystemPrompt: "干活", Tools: []string{"ReadFile"}, CanBeCalled: true,
	}
	if err := r.Register(leafish); err != nil {
		t.Fatalf("Dynamic 类型仍应可注册: %v", err)
	}
	if r.CanCall("bot_exec", "chore") {
		t.Fatal("Dynamic 类型不应具备派发权")
	}
	if r.IsDomainRole("bot_exec") {
		t.Fatal("IsDomainRole 不应把 dynamic 认成 domain")
	}
	if r.IsOrchestratorRole("bot_exec") {
		t.Fatal("IsOrchestratorRole 不应放行 dynamic")
	}
}

// TestRegistry_RoleTypeJudgementFallback 确认 Registry 为 nil 或角色未登记时，
// 类型判定方法回退到旧 ID 语义——保证既有部署（只认 meta/domain 两个 ID）行为不变。
func TestRegistry_RoleTypeJudgementFallback(t *testing.T) {
	var nilReg *Registry
	if !nilReg.IsDomainRole("domain") || nilReg.IsDomainRole("something") {
		t.Fatal("nil Registry 应回退 ID 语义")
	}
	if !nilReg.IsMetaRole("meta") || nilReg.IsMetaRole("domain") {
		t.Fatal("nil Registry 应回退 ID 语义")
	}
	if !nilReg.IsOrchestratorRole("meta") || !nilReg.IsOrchestratorRole("domain") || nilReg.IsOrchestratorRole("scout") {
		t.Fatal("nil Registry 应回退 ID 语义")
	}

	// 空配置 Registry：meta/domain 由配置合成，其余 ID 查不到 → 回退 ID 语义。
	empty := NewRegistry(&config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "m"},
		DomainAgent: config.DomainAgentConfig{},
	})
	if !empty.IsDomainRole("domain") {
		t.Fatal("内置 domain 应判定为 domain 类型")
	}
	if empty.IsDomainRole("unknown_role") {
		t.Fatal("未登记角色不应判定为 domain")
	}
}

// TestRegistry_RegisterDuplicate 验证 ID 冲突拒绝。
func TestRegistry_RegisterDuplicate(t *testing.T) {
	cfg := &config.RoleConfigFile{
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true},
		},
	}
	r := NewRegistry(cfg)

	// 第一次注册成功。
	dyn := &types.RoleDefinition{ID: "dyn1", Name: "D1", Type: enums.RoleTypeDynamic, SystemPrompt: "p"}
	if err := r.Register(dyn); err != nil {
		t.Fatalf("first register failed: %v", err)
	}
	// 重复注册同 ID（dynamic 层）失败。
	if err := r.Register(dyn); err == nil {
		t.Error("duplicate dynamic register should fail")
	}
	// 与固定角色 ID 冲突失败。
	dyn2 := &types.RoleDefinition{ID: "code_assistant", Name: "X", Type: enums.RoleTypeDynamic, SystemPrompt: "p"}
	if err := r.Register(dyn2); err == nil {
		t.Error("register colliding with fixed role should fail")
	}
}

// TestRegistry_Unregister 验证注销动态角色。
func TestRegistry_Unregister(t *testing.T) {
	r := NewRegistry(&config.RoleConfigFile{})
	dyn := &types.RoleDefinition{ID: "dyn1", Name: "D1", Type: enums.RoleTypeDynamic, SystemPrompt: "p"}
	if err := r.Register(dyn); err != nil {
		t.Fatalf("register failed: %v", err)
	}
	if r.Get("dyn1") == nil {
		t.Fatal("dynamic role not found after register")
	}
	if err := r.Unregister("dyn1"); err != nil {
		t.Fatalf("unregister failed: %v", err)
	}
	if r.Get("dyn1") != nil {
		t.Error("dynamic role should be nil after unregister")
	}
	// 再次注销失败。
	if err := r.Unregister("dyn1"); err == nil {
		t.Error("unregister missing role should fail")
	}
}

// TestRegistry_RegisterTools 验证 RegisterTools 注入后 create_role/list_roles 可被 Dispatch 调用。
func TestRegistry_RegisterTools(t *testing.T) {
	r := NewRegistry(&config.RoleConfigFile{})
	tr := tool.NewBuiltinRegistry("", nil, nil)
	r.RegisterTools(tr)

	// list_roles 应返回 meta + domain（即使 cfg 为空，meta/domain 仍合成）。
	res, _ := tr.Dispatch(context.Background(), "list_roles", map[string]any{})
	if !res.Success {
		t.Fatalf("list_roles failed: %s", res.Error)
	}
	if !strings.Contains(res.Output, "meta") || !strings.Contains(res.Output, "domain") {
		t.Errorf("list_roles output missing meta/domain: %s", res.Output)
	}

	// create_role 注册一个动态角色。
	res, _ = tr.Dispatch(context.Background(), "create_role", map[string]any{
		"id":            "test_role",
		"name":          "Test Role",
		"system_prompt": "test prompt",
		"description":   "test desc",
		"tools":         []any{"ReadFile", "WriteFile"},
	})
	if !res.Success {
		t.Fatalf("create_role failed: %s", res.Error)
	}

	// 验证角色已注册。
	got := r.Get("test_role")
	if got == nil || got.Name != "Test Role" {
		t.Fatalf("role not registered: %+v", got)
	}
	if got.Type != enums.RoleTypeDynamic {
		t.Errorf("expected dynamic type, got %q", got.Type)
	}
	if len(got.Tools) != 2 {
		t.Errorf("expected 2 tools, got %d", len(got.Tools))
	}
}

// TestRegistry_DomainRetainsLeafDispatch 锁定两层编排不变量：
// domain 默认自执行是提示词纪律，机制上仍保留 call_sub_agent 与 domain->fixed 调用权，
// 叶子助手作为可选下拆层存在（2026-08-22 任务 83）。
func TestRegistry_DomainRetainsLeafDispatch(t *testing.T) {
	cfg := &config.RoleConfigFile{
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Name: "代码助手", Type: enums.RoleTypeFixed, CanBeCalled: true},
		},
	}
	r := NewRegistry(cfg)

	d := r.Get("domain")
	if d == nil {
		t.Fatal("domain 角色定义不应为 nil")
	}
	found := false
	for _, name := range d.Tools {
		if name == "call_sub_agent" {
			found = true
		}
	}
	if !found {
		t.Fatal("domain 工具白名单应保留 call_sub_agent（下拆为例外保留能力，不删机制）")
	}
	if !r.CanCall("domain", "code_assistant") {
		t.Fatal("CanCall(domain, code_assistant) 应为 true（叶子保留为可选下拆层）")
	}
}

// TestRegistry_DomainHasShowArtifact 回归 2026-10-23：domain 提示词与叶子公共段都
// 要求"产出图/视频/HTML 后用 ShowArtifact 拿给用户看"，但 domain 工具白名单漏了它——
// daily 档顶层（domain 直接执行）实测 42 个工具里没有该工具，模型只能起本地服务让用户
// 自己开浏览器（2026-10-23 会话实证：查 tool_catalog 无果后改为 HTTPGet/启动服务）。
func TestRegistry_DomainHasShowArtifact(t *testing.T) {
	r := NewRegistry(&config.RoleConfigFile{})
	d := r.Get("domain")
	if d == nil {
		t.Fatal("domain 角色定义不应为 nil")
	}
	for _, name := range d.Tools {
		if name == "ShowArtifact" {
			return
		}
	}
	t.Fatal("domain 工具白名单应包含 ShowArtifact（提示词要求产出后展示给用户）")
}
