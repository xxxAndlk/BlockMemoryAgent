package bootstrap

// bot_roles_test.go 装配期注册 bot:* 运行时角色的验收（批次 A1）。
//
// 这条链路此前完全没有覆盖：RoleFor 合成逻辑有单测，但**没有人调用它**——
// 名册装载完就结束了，注册表里从来没有 bot:<id> 角色。而 Executor 派工用的
// 目标角色 ID 正是它。这个测试锁住"装配完就能在注册表里查到、且总管调得动"。

import (
	"testing"

	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/domain/role"
	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// newBotRoleTestRegistry 造一个只含必要固定角色的注册表。
//
// 用最小配置而不是读 config/roles.yaml：这里验证装配逻辑，
// 配置本身对不对由配置层测试负责。
func newBotRoleTestRegistry() *role.Registry {
	cfg := &config.RoleConfigFile{
		FixedRoles: []types.RoleDefinition{
			{
				ID: "scout", Name: "侦察员", Type: enums.RoleTypeFixed,
				SystemPrompt: "你是侦察员。", Tools: []string{"ReadFile", "Grep"},
				Parents: []string{"meta", "domain"}, CanBeCalled: true,
			},
			{
				ID: botRouterRoleIDForTest, Name: "总管", Type: enums.RoleTypeFixed,
				SystemPrompt: "你是总管。", Tools: []string{"create_ticket"},
				Parents: []string{}, CanBeCalled: false,
			},
		},
	}
	return role.NewRegistry(cfg)
}

// botRouterRoleIDForTest 与 superagent.RouterRoleID / bot.RouterRoleID 同值。
// 不在测试里 import superagent：那会把 bootstrap 的测试拖上整条 agent 依赖链。
const botRouterRoleIDForTest = "bot_router"

func TestRegisterBotRoles_RegistersRuntimeRoles(t *testing.T) {
	reg := newBotRoleTestRegistry()
	roster := bot.NewRoster("u1", nil)
	roster.Put(bot.BotSpec{
		ID: "bot_scout", Name: "小侦", RoleID: "scout", Enabled: true,
	})
	catalog := bot.ToolCatalogFunc(func(string) bool { return true })

	if err := registerBotRoles(roster, reg, catalog); err != nil {
		t.Fatalf("registerBotRoles: %v", err)
	}

	got := reg.Get("bot:bot_scout")
	if got == nil {
		t.Fatal("注册表里查不到 bot:bot_scout——Executor 派工必然失败（目标角色不存在）")
	}
	if got.Name != "小侦" {
		t.Errorf("Name = %q，期望被 Bot 名覆盖", got.Name)
	}
	if got.Type == enums.RoleTypeFixed {
		t.Errorf("Type = fixed，Register 只收 dynamic/domain")
	}
	// 工具面必须原样沿用基础角色（Bot 不得扩权）。
	if len(got.Tools) != 2 {
		t.Errorf("Tools = %v，应沿用基础角色的 2 个", got.Tools)
	}
	// 权限门：总管的 CanCall 第 4 条规则要求调用方在 Parents 里。
	var hasRouter bool
	for _, p := range got.Parents {
		if p == botRouterRoleIDForTest {
			hasRouter = true
		}
	}
	if !hasRouter {
		t.Errorf("Parents = %v，缺 %s（总管派工会被 CanCall 拒）", got.Parents, botRouterRoleIDForTest)
	}
}

// 热重载重复调用不该报错，也不该劣化定义（Register 对同名会返回 ErrRoleAlreadyExists）。
func TestRegisterBotRoles_Idempotent(t *testing.T) {
	reg := newBotRoleTestRegistry()
	roster := bot.NewRoster("u1", nil)
	roster.Put(bot.BotSpec{ID: "bot_scout", Name: "小侦", RoleID: "scout", Enabled: true})
	catalog := bot.ToolCatalogFunc(func(string) bool { return true })

	for i := 0; i < 3; i++ {
		if err := registerBotRoles(roster, reg, catalog); err != nil {
			t.Fatalf("第 %d 次注册失败（重复注册应幂等）: %v", i+1, err)
		}
	}
	got := reg.Get("bot:bot_scout")
	if got == nil {
		t.Fatal("注册后查不到")
	}
}

// 单个 Bot 配置有问题不该连累其他 Bot：报错要点名，但能注册的照样注册。
//
// 现实场景：管理员给某个自定义岗位勾了一个已被删掉的工具。若整体失败，
// 其余 Bot 全部派不了工，故障面被放大。
func TestRegisterBotRoles_PartialFailureStillRegistersOthers(t *testing.T) {
	reg := newBotRoleTestRegistry()
	roster := bot.NewRoster("u1", nil)
	roster.Put(bot.BotSpec{ID: "bot_ok", Name: "好的", RoleID: "scout", Enabled: true})
	roster.Put(bot.BotSpec{
		ID: "bot_bad", Name: "坏的", Enabled: true, // RoleID 空 = 自定义岗位
		CustomPost: &bot.CustomPost{Title: "杂事", Tools: []string{"NoSuchTool"}},
	})
	catalog := bot.ToolCatalogFunc(func(name string) bool { return name != "NoSuchTool" })

	err := registerBotRoles(roster, reg, catalog)
	if err == nil {
		t.Fatal("有 Bot 配置非法时应返回错误（否则问题被静默吞掉）")
	}
	if reg.Get("bot:bot_ok") == nil {
		t.Error("合法 Bot 没被注册——单个坏配置连累了全部")
	}
	if reg.Get("bot:bot_bad") != nil {
		t.Error("非法岗位竟然注册成功了（工具目录校验失效）")
	}
}

// 基础角色不存在（配置漂移）时点名报错，而不是静默跳过。
func TestRegisterBotRoles_MissingBaseRoleNamed(t *testing.T) {
	reg := newBotRoleTestRegistry()
	roster := bot.NewRoster("u1", nil)
	roster.Put(bot.BotSpec{ID: "bot_x", Name: "X", RoleID: "no_such_role", Enabled: true})

	err := registerBotRoles(roster, reg, bot.ToolCatalogFunc(func(string) bool { return true }))
	if err == nil {
		t.Fatal("基础角色不存在时应报错")
	}
	if reg.Get("bot:bot_x") != nil {
		t.Error("基础角色缺失却注册成功了")
	}
}
