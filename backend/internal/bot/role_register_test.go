package bot

// role_register_test.go 运行时角色合成的两个硬要求（批次 A1）。
//
// 背景：Executor.Run 派发用的目标角色 ID 是 BotSpec.RuntimeRoleID()（= bot:<id>），
// 而合成这些角色的 RoleFor 长期没有生产调用方——注册表里根本没有 bot:* 角色，
// 用真 Dispatcher 派任何一张工单都会因为「角色不存在」失败（测试是绿的只因为
// executor_test 用的是假 Dispatcher）。

import (
	"testing"

	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// Parents 必须显式含总管：基础角色（侦察员/速修手等）声明的是 parents: [meta, domain]，
// 里面没有 bot_router。CanCall 的第 4 条规则要求「目标 Parents 非空时调用方必须在其中」，
// 所以照抄基础角色的 Parents 会让总管的派工在权限门上被拒。
func TestRoleFor_ParentsIncludeRouter(t *testing.T) {
	base := &types.RoleDefinition{
		ID:          "scout",
		Name:        "侦察员",
		Type:        enums.RoleTypeFixed,
		Tools:       []string{"ReadFile", "Grep"},
		Parents:     []string{"meta", "domain"},
		CanBeCalled: true,
	}
	spec := BotSpec{ID: "bot_scout", Name: "小侦", RoleID: "scout"}

	out, err := spec.RoleFor(base, nil)
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	if out.ID != spec.RuntimeRoleID() {
		t.Fatalf("ID = %q, 期望 %q", out.ID, spec.RuntimeRoleID())
	}
	var hasRouter bool
	for _, p := range out.Parents {
		if p == "bot_router" {
			hasRouter = true
		}
	}
	if !hasRouter {
		t.Errorf("Parents = %v，必须含 bot_router（否则总管派工被 CanCall 第 4 条规则拒绝）", out.Parents)
	}
	// 原有父级不能丢：别的编排者（meta/domain）仍然要能调它。
	if len(out.Parents) < 3 {
		t.Errorf("Parents = %v，基础角色的父级应保留并叠加 bot_router", out.Parents)
	}
	// 权限不扩：工具面必须与基础角色一致。
	if len(out.Tools) != len(base.Tools) {
		t.Errorf("Tools = %v，不得偏离基础角色 %v（Bot 不得扩权）", out.Tools, base.Tools)
	}
}

// 自定义岗位同样要能挂到总管下面（否则自定义 Bot 派不了工）。
func TestRoleFor_CustomPostParentsIncludeRouter(t *testing.T) {
	catalog := ToolCatalogFunc(func(name string) bool { return name == "ReadFile" })
	spec := BotSpec{
		ID: "bot_custom", Name: "小杂", // RoleID 留空 = 自定义岗位
		CustomPost: &CustomPost{Title: "杂事", Tools: []string{"ReadFile"}},
	}
	out, err := spec.RoleFor(nil, catalog)
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	var hasRouter bool
	for _, p := range out.Parents {
		if p == "bot_router" {
			hasRouter = true
		}
	}
	if !hasRouter {
		t.Errorf("自定义岗位 Parents = %v，必须含 bot_router", out.Parents)
	}
}

// 幂等：同一个 Bot 反复合成，结果一致（注册时重复调用不该劣化定义）。
func TestRoleFor_Idempotent(t *testing.T) {
	base := &types.RoleDefinition{
		ID: "scout", Name: "侦察员", Type: enums.RoleTypeFixed,
		Tools: []string{"ReadFile"}, Parents: []string{"meta"}, CanBeCalled: true,
	}
	spec := BotSpec{ID: "bot_scout", Name: "小侦", RoleID: "scout"}
	first, err := spec.RoleFor(base, nil)
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	second, err := spec.RoleFor(base, nil)
	if err != nil {
		t.Fatalf("RoleFor second: %v", err)
	}
	if len(first.Parents) != len(second.Parents) {
		t.Errorf("两次合成 Parents 长度不同：%v vs %v（重复调用把父级叠加了？）",
			first.Parents, second.Parents)
	}
}

// 合成的角色必须能被 role.Registry.Register 接受。
//
// Register 只收 dynamic/domain 类型——内置岗位的 RoleFor 是从固定角色值拷贝来的，
// Type 仍是 fixed，直接拿去注册会被拒（"only dynamic or domain type can be registered"）。
// 这条测试把两类岗位的一致性要求钉住：合成出来的都必须可注册。
//
// 用最小注册表而不是从 yaml 装载：这里要验证的是"合成结果满足 Register 的前置条件"，
// 不是配置本身对不对（那是 TestRolesYamlAllHavePrompt 的事）。
func TestRoleFor_RegistersAsDynamic(t *testing.T) {
	cases := []struct {
		name string
		spec BotSpec
		base *types.RoleDefinition
		cat  ToolCatalog
	}{
		{"内置岗位", BotSpec{ID: "bot_scout", Name: "小侦", RoleID: "scout"},
			&types.RoleDefinition{ID: "scout", Name: "侦察员", Type: enums.RoleTypeFixed,
				SystemPrompt: "你是侦察员。", Tools: []string{"ReadFile"},
				Parents: []string{"meta", "domain"}, CanBeCalled: true}, nil},
		{"自定义岗位", BotSpec{ID: "bot_c", Name: "小杂",
			CustomPost: &CustomPost{Title: "杂事", Tools: []string{"ReadFile"}}},
			nil, ToolCatalogFunc(func(n string) bool { return n == "ReadFile" })},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := c.spec.RoleFor(c.base, c.cat)
			if err != nil {
				t.Fatalf("RoleFor: %v", err)
			}
			if out.Type == enums.RoleTypeFixed {
				t.Fatalf("合成角色 Type = fixed，Register 只收 dynamic/domain（内置岗位值拷贝后须改类型）")
			}
			if len(out.Parents) == 0 || !containsStr(out.Parents, RouterRoleID) {
				t.Errorf("Parents = %v，缺少 %s", out.Parents, RouterRoleID)
			}
			if out.SystemPrompt == "" {
				t.Error("SystemPrompt 为空，Register 会拒")
			}
		})
	}
}

func containsStr(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}
