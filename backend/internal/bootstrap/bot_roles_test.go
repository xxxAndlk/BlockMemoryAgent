package bootstrap

// bot_roles_test.go 装配期注册 bot:* 运行时角色的验收（批次 A1）。
//
// 这条链路此前完全没有覆盖：RoleFor 合成逻辑有单测，但**没有人调用它**——
// 名册装载完就结束了，注册表里从来没有 bot:<id> 角色。而 Executor 派工用的
// 目标角色 ID 正是它。这个测试锁住"装配完就能在注册表里查到、且总管调得动"。

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
				// 叶子助手的 Parents 必须**为空**：Parents 里写的是字面量角色 ID
				// （"meta"/"domain"），而 Bot 的 ID 形如 bot:bot_code_assistant，
				// 永远匹配不上——非空的旧配置会让任何 Bot 都派不动叶子。
				Parents: []string{}, CanBeCalled: true,
			},
			{
				// Router 必须是 meta 类型：CanCall 规则 3 要求「目标为 domain 时调用方
				// 必须是 meta」。Bot 合成后是 domain，所以这条不是风格选择。
				ID: botRouterRoleIDForTest, Name: "总管", Type: enums.RoleTypeMeta,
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

// TestBotCallChain_RouterToBot 总管派得动 Bot、Bot 派得动叶子、Bot 之间派不动。
// 这是 Bot 定为 domain 类型之后整条权限链的验收（2026-12-02）。
//
// 四件事必须同时成立，缺一条派工都会在某个环节静默失败：
//  1. Router(Meta) → Bot(Domain)：允许。前提是 Router 真的是 Meta 类型——
//     CanCall 规则 3 写明「目标为 domain 时调用方必须是 meta」，写 fixed 就拒绝。
//  2. 旧 meta → Bot：**拒绝**。Bot 的 Parents 是 [bot_router]，旧 meta 不在其中。
//     这正是"旧 meta 暂时弃用"在权限层的样子。
//  3. Bot(Domain) → Bot(Domain)：拒绝。内核硬规则，防同级乱派。
//  4. Bot(Domain) → scout(Fixed)：允许。scout 的 Parents 为空（不限制编排者）。
//
// 第 4 条是"小角色怎么用"的答案：它们不是 Bot，是被 Bot 派出去的叶子。
func TestBotCallChain_RouterToBot(t *testing.T) {
	reg := newBotRoleTestRegistry()

	// 把侦察员与一个内置岗位 Bot 注册进同一个注册表。
	codeBase := &types.RoleDefinition{
		ID: "code_assistant", Name: "代码助手", Type: enums.RoleTypeFixed,
		SystemPrompt: "你是代码助手。", Tools: []string{"WriteFile", "ReadFile"},
		CanBeCalled: true,
	}
	if err := reg.Register(codeBase); err != nil {
		// fixed 类型不能被 Register 接受——这也正说明 Bot 合成必须脱掉 fixed。
		t.Logf("（预期）直接注册 fixed 角色被拒: %v", err)
	}
	botSpec := bot.BotSpec{
		ID: "bot_code_assistant", RoleID: "code_assistant", Name: "代码助手",
		Persona: "你负责代码改动。",
	}
	rd, err := botSpec.RoleFor(codeBase, nil)
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	if err := reg.Register(rd); err != nil {
		t.Fatalf("注册 %s 失败（合成类型必须可注册）: %v", rd.ID, err)
	}

	botID := rd.ID

	// 1. Router(Meta) → Bot(Domain)
	if !reg.CanCall(botRouterRoleIDForTest, botID) {
		t.Fatalf("总管派不动 %s：CanCall 拒绝。检查 Router 是否为 meta 类型、Bot 的 Parents 是否含总管", botID)
	}
	// 2. 旧 meta → Bot 必须被拒（Bot 的 Parents 只有 bot_router）
	if reg.CanCall("meta", botID) {
		t.Error("旧 meta 不该派得动 Bot——Bot 的 Parents 应只有 bot_router（旧 meta 弃用）")
	}
	// 4. Bot(Domain) → scout(Fixed)：scout 的 Parents 为空 = 不限制编排者。
	//    这一条是"小角色怎么用"的答案：它们不是 Bot，是被 Bot 派出去做侦察/小改的叶子。
	if !reg.CanCall(botID, "scout") {
		t.Fatal("Bot 派不动 scout。Parents 里写的是字面量角色 ID，Bot 的 ID 是 bot:xxx，" +
			"永远匹配不上——叶子助手的 Parents 必须为空（不限制编排者）")
	}
}

// TestBotCallChain_BotCannotCallBot 两个 Bot 之间派不动（Domain→Domain 被内核拒绝）。
// 单独成测：如果这条被放开，Bot 就能互派成环，绕过工单的状态机与预算。
func TestBotCallChain_BotCannotCallBot(t *testing.T) {
	reg := newBotRoleTestRegistry()

	base := &types.RoleDefinition{
		ID: "code_assistant", Name: "代码助手", Type: enums.RoleTypeFixed,
		SystemPrompt: "你是代码助手。", Tools: []string{"WriteFile"},
		CanBeCalled: true,
	}
	a, err := (bot.BotSpec{ID: "bot_a", RoleID: "code_assistant", Name: "甲"}).RoleFor(base, nil)
	if err != nil {
		t.Fatalf("RoleFor A: %v", err)
	}
	bSpec := bot.BotSpec{ID: "bot_b", RoleID: "code_assistant", Name: "乙"}
	bRd, err := bSpec.RoleFor(base, nil)
	if err != nil {
		t.Fatalf("RoleFor B: %v", err)
	}
	// 两个 Bot 的 ID 必须不同才能各自注册；RoleFor 用 BotID 造 ID，这里直接改 b 的 ID。
	bRd.ID = "bot:bot_b"
	if err := reg.Register(a); err != nil {
		t.Fatalf("注册 A: %v", err)
	}
	if err := reg.Register(bRd); err != nil {
		t.Fatalf("注册 B: %v", err)
	}
	if reg.CanCall(a.ID, bRd.ID) {
		t.Fatal("Domain→Domain 必须被拒：Bot 互派能绕开工单状态机与预算")
	}
}

// TestBotCallChain_RealRolesYAML 用**真实 config/roles.yaml** 验一次派工权限链。
//
// 上面的 TestBotCallChain_RouterToBot 用的是自造夹具（Router 直接写 Type: meta），
// 它验证的是「RoleFor 合成 + CanCall 机制」自洽，但**看不到 yaml**：
// 有人把 yaml 里 bot_router 的 type 改回 fixed，那个测试照样绿。
// 反过来 superagent 的 TestRolesYAMLRouterRoleShape 只看 yaml、不碰 Bot 合成。
//
// 这条把两层接起来：yaml 里读出来的议长 + RoleFor 合成出来的 Bot，真跑一遍 CanCall。
// 这才是"总管派得动 Bot"在生产装配里的样子。
func TestBotCallChain_RealRolesYAML(t *testing.T) {
	cfg, err := config.LoadRoleConfig(repoRolesYAMLForTest(t))
	if err != nil {
		t.Fatalf("加载 roles.yaml: %v", err)
	}
	reg := role.NewRegistry(cfg)

	router := cfg.GetFixedRole(botRouterRoleIDForTest)
	if router == nil {
		t.Fatalf("roles.yaml 里没有 %s", botRouterRoleIDForTest)
	}
	if router.Type != enums.RoleTypeMeta {
		t.Fatalf("yaml 里 %s 的 type = %q，必须为 meta——CanCall 规则 3 要求 domain 目标的调用方是 meta",
			botRouterRoleIDForTest, router.Type)
	}

	// 取一个内置岗位（code_assistant）作为 Bot 的基础角色，按真实路径合成。
	base := cfg.GetFixedRole("code_assistant")
	if base == nil {
		t.Fatalf("roles.yaml 里没有 code_assistant")
	}
	rd, err := (bot.BotSpec{ID: "bot_code_assistant", RoleID: "code_assistant", Name: "代码助手"}).
		RoleFor(base, nil)
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	if rd.Type != enums.RoleTypeDomain {
		t.Fatalf("合成 Bot 的 type = %q，必须为 domain", rd.Type)
	}
	if err := reg.Register(rd); err != nil {
		t.Fatalf("注册 %s: %v", rd.ID, err)
	}

	if !reg.CanCall(botRouterRoleIDForTest, rd.ID) {
		t.Fatal("用真实 roles.yaml 装配后，总管派不动 Bot——" +
			"检查 yaml 里 bot_router 的 type（必须 meta）与 Bot 合成后的 Parents（必须含 bot_router）")
	}

	// 叶子助手：yaml 里 Parents 必须为空，否则 Bot 派不动它（字面量 ID 匹配不上 bot:xxx）。
	for _, leaf := range []string{"scout", "light"} {
		leafDef := cfg.GetFixedRole(leaf)
		if leafDef == nil {
			t.Fatalf("roles.yaml 里没有叶子角色 %q", leaf)
		}
		if len(leafDef.Parents) != 0 {
			t.Errorf("叶子 %q 的 Parents = %v，必须为空：里面写的是字面量角色 ID，"+
				"Bot 的 ID 是 bot:xxx 永远匹配不上，非空会让 Bot 派不动叶子", leaf, leafDef.Parents)
		}
		if !reg.CanCall(rd.ID, leaf) {
			t.Errorf("Bot 派不动叶子 %q", leaf)
		}
	}
}

// repoRolesYAMLForTest 定位仓库根下的 config/roles.yaml（找不到直接 Fatal，不 Skip）。
// Skip 会让这条安全断言变成永远绿。
func repoRolesYAMLForTest(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller 失败，无法定位 roles.yaml")
	}
	root := filepath.Join(filepath.Dir(thisFile), "..", "..", "..")
	p := filepath.Join(root, "config", "roles.yaml")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("找不到 %s（仓库布局变了要同步改这里）: %v", p, err)
	}
	return p
}

// TestBotToolFace_NoDispatchTools Bot 的工具面不得出现派发类工具。
//
// 为什么这是硬约束：工单是**唯一执行单元**（D1/D14）。Router 拆活、开工单、
// 派给 Bot；Bot 自己干完、回执、等验收。如果 Bot 也能派子 Agent，活就会在
// Bot 内部无限嵌套——工单状态机看不到中间层，预算 spent_estimate 统计不到，
// 验收也只验最后回执，整条账本就断了。
//
// 这条同时解释「其他小角色怎么用」：scout/light 不是 Bot 的下属，它们**自己也是
// Bot**（8 个内置名册成员），由 Router 按任务描述选中、直接开工单。Bot 之间平级，
// 靠工单解耦，不靠调用链。
//
// 用真实 roles.yaml 检查：内置岗位的工具面全部来自 yaml，改 yaml 就该被发现。
func TestBotToolFace_NoDispatchTools(t *testing.T) {
	cfg, err := config.LoadRoleConfig(repoRolesYAMLForTest(t))
	if err != nil {
		t.Fatalf("加载 roles.yaml: %v", err)
	}
	dispatchTools := []string{
		"call_sub_agent", "call_sub_agents", "map_sub_agents",
		"WriteSpec", "WriteSharedMemory", // 派发的前置（spec 强制），Bot 也不该有
	}
	checked := 0
	for i := range cfg.FixedRoles {
		r := &cfg.FixedRoles[i]
		if r.ID == botRouterRoleIDForTest {
			continue // Router 不派 Agent，它开工单；单独由 superagent 的 yaml 测试守护
		}
		checked++
		for _, banned := range dispatchTools {
			if slices.Contains(r.Tools, banned) {
				t.Errorf("岗位 %q 的工具面含派发类工具 %q——Bot 是 Worker 不是编排者，"+
					"Bot 内派兵会让工单状态机与预算统计看不到中间层", r.ID, banned)
			}
		}
	}
	if checked != 8 {
		t.Fatalf("只检查了 %d 个内置岗位，期望 8 个（roles.yaml 的 fixed_roles 变了要同步）", checked)
	}
}
