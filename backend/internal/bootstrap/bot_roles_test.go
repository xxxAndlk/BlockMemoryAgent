package bootstrap

// bot_roles_test.go 装配期注册 bot:* 运行时角色的验收（批次 A1，D27 后改口径）。
//
// 这条链路此前完全没有覆盖：RoleFor 合成逻辑有单测，但**没有人调用它**——
// 名册装载完就结束了，注册表里从来没有 bot:<id> 角色。而 Executor 派工用的
// 目标角色 ID 正是它。这个测试锁住"装配完就能在注册表里查到、且总管调得动"。

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/domain/role"
	"github.com/blockmemory/agent/backend/internal/model"
	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// botRouterRoleIDForTest 与 superagent.RouterRoleID / bot.RouterRoleID 同值。
// 不在测试里 import superagent：那会把 bootstrap 的测试拖上整条 agent 依赖链。
const botRouterRoleIDForTest = "bot_router"

// domainAgentConfigForTest Bot 的复制来源配置。
//
// 注意：`domain` **不在 fixed_roles 里**，它由 RoleConfigFile.DomainAgent 顶层段
// 合成（registry.Get("domain") 走 case 分支组装）。所以夹具必须配这里，
// 往 fixed_roles 里塞一个 domain 是无效的——Get 根本不会读到它。
func domainAgentConfigForTest() config.DomainAgentConfig {
	return config.DomainAgentConfig{
		ModelConfig: types.AgentModelConfig{ModelRef: "ark-base-model", Thinking: "high"},
	}
}

// newBotRoleTestRegistry 造一个只含必要固定角色的注册表：
// domain（Bot 的复制来源）、bot_router（总管、Meta）、scout（叶子）。
//
// 用最小配置而不是读 config/roles.yaml：这里验证装配逻辑，
// 配置本身对不对由 TestBotCallChain_RealRolesYAML 负责。
func newBotRoleTestRegistry() *role.Registry {
	cfg := &config.RoleConfigFile{
		DomainAgent: domainAgentConfigForTest(),
		FixedRoles: []types.RoleDefinition{
			{
				// 叶子助手的 Parents 必须**为空**：Parents 里写的是字面量角色 ID
				// （"meta"/"domain"），而 Bot 的 ID 形如 bot:bot_code_assistant，
				// 永远匹配不上——非空的旧配置会让任何 Bot 都派不动叶子。
				ID: "scout", Name: "侦察员", Type: enums.RoleTypeFixed,
				SystemPrompt: "你是侦察员。", Tools: []string{"ReadFile", "Grep"},
				Parents: []string{}, CanBeCalled: true,
			},
			{
				// Router 必须是 meta 类型：CanCall 规则 3 要求「目标为 domain 时调用方
				// 必须是 meta」。Bot 复制 domain，所以这条不是风格选择。
				ID: botRouterRoleIDForTest, Name: "总管", Type: enums.RoleTypeMeta,
				SystemPrompt: "你是总管。", Tools: []string{"create_ticket"},
				Parents: []string{}, CanBeCalled: false,
			},
		},
	}
	return role.NewRegistry(cfg)
}

// someBot 一个能干活的最小 Bot 规格（预置的与用户新建的都是这个形状）。
func someBot(id, name string, tools ...string) bot.BotSpec {
	return bot.BotSpec{
		ID: id, Name: name, Duties: "做这件事，做到能验证为止。",
		Description: "什么活找他", Tools: tools, Enabled: true,
	}
}

func TestRegisterBotRoles_RegistersRuntimeRoles(t *testing.T) {
	reg := newBotRoleTestRegistry()
	roster := bot.NewRoster("u1", nil)
	roster.Put(someBot("bot_scout", "小侦", "ReadFile"))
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
	// 复制来源是 domain ⇒ 合成结果必须是 domain（Register 只收 dynamic/domain；
	// 值拷贝会带 fixed 的话这里会红）。
	if got.Type != enums.RoleTypeDomain {
		t.Errorf("Type = %q，Bot 必须是 domain 副本", got.Type)
	}
	// 工具面是 Bot 自己的，不是 domain 的（domain 有 call_sub_agent，Bot 不能有）。
	if len(got.Tools) != 1 || got.Tools[0] != "ReadFile" {
		t.Errorf("Tools = %v，应恰为 Bot 自己的工具面", got.Tools)
	}
	// 提示词是 Worker 纪律 + 职责，不是 domain 的原文。
	if !strings.Contains(got.SystemPrompt, "【你的职责】") || strings.Contains(got.SystemPrompt, "call_sub_agent") {
		t.Errorf("SystemPrompt 不对（应是 Worker 纪律+职责，不含派发工具）: %.80s...", got.SystemPrompt)
	}
	// 模型：Bot 没指定 ⇒ 继承 domain 的配置。
	if got.ModelConfig.ModelRef != "ark-base-model" {
		t.Errorf("ModelConfig = %+v，未指定模型时应继承 domain", got.ModelConfig)
	}
	// 权限门：总管的 CanCall 第 4 条规则要求调用方在 Parents 里。
	if !slices.Contains(got.Parents, botRouterRoleIDForTest) {
		t.Errorf("Parents = %v，缺 %s（总管派工会被 CanCall 拒）", got.Parents, botRouterRoleIDForTest)
	}
}

// 热重载重复调用不该报错，也不该劣化定义（Register 对同名会返回 ErrRoleAlreadyExists）。
func TestRegisterBotRoles_Idempotent(t *testing.T) {
	reg := newBotRoleTestRegistry()
	roster := bot.NewRoster("u1", nil)
	roster.Put(someBot("bot_scout", "小侦", "ReadFile"))
	catalog := bot.ToolCatalogFunc(func(string) bool { return true })

	for i := 0; i < 3; i++ {
		if err := registerBotRoles(roster, reg, catalog); err != nil {
			t.Fatalf("第 %d 次注册失败（重复注册应幂等）: %v", i+1, err)
		}
	}
	if got := reg.Get("bot:bot_scout"); got == nil {
		t.Fatal("注册后查不到")
	}
}

// 单个 Bot 配置有问题不该连累其他 Bot：报错要点名，但能注册的照样注册。
//
// 现实场景：管理员给某个 Bot 勾了一个已被删掉的工具。若整体失败，
// 其余 Bot 全部派不了工，故障面被放大。
func TestRegisterBotRoles_PartialFailureStillRegistersOthers(t *testing.T) {
	reg := newBotRoleTestRegistry()
	roster := bot.NewRoster("u1", nil)
	roster.Put(someBot("bot_ok", "好的", "ReadFile"))
	roster.Put(someBot("bot_bad", "坏的", "NoSuchTool"))
	catalog := bot.ToolCatalogFunc(func(name string) bool { return name != "NoSuchTool" })

	err := registerBotRoles(roster, reg, catalog)
	if err == nil {
		t.Fatal("有 Bot 配置非法时应返回错误（否则问题被静默吞掉）")
	}
	if !strings.Contains(err.Error(), "bot_bad") || !strings.Contains(err.Error(), "NoSuchTool") {
		t.Errorf("错误应点名 Bot 与非法工具, got %v", err)
	}
	if reg.Get("bot:bot_ok") == nil {
		t.Error("合法 Bot 没被注册——单个坏配置连累了全部")
	}
	if reg.Get("bot:bot_bad") != nil {
		t.Error("非法 Bot 竟然注册成功了（工具目录校验失效）")
	}
}

// 复制来源不存在（配置漂移）时点名报错，而不是静默跳过。
// D27 之后来源恒为 domain，所以这里缺的是 domain 本身——这是整条 Bot 派工的前提。
func TestRegisterBotRoles_MissingBaseRoleNamed(t *testing.T) {
	// cfg 为 nil 时 Get("domain") 返回 nil（内置合成角色需要 DomainAgent 段）。
	// 用 nil 而不是「少配一段」来模拟来源缺失：DomainAgent 零值仍然会合成出一个
	// 角色（只是模型配置为空），所以「少配」在注册表层根本表达不出缺失。
	reg := role.NewRegistry(nil)
	roster := bot.NewRoster("u1", nil)
	roster.Put(someBot("bot_x", "X", "ReadFile"))

	err := registerBotRoles(roster, reg, bot.ToolCatalogFunc(func(string) bool { return true }))
	if err == nil {
		t.Fatal("缺 domain 来源时应报错")
	}
	if !strings.Contains(err.Error(), bot.BaseRoleID) {
		t.Errorf("错误应点名 %q, got %v", bot.BaseRoleID, err)
	}
	if reg.Get("bot:bot_x") != nil {
		t.Error("来源缺失却注册成功了")
	}
}

// TestBotCallChain_RouterToBot 总管派得动 Bot、Bot 派得动叶子、旧 meta 派不动 Bot。
// 这是 Bot 复制 domain 之后整条权限链的验收（2026-12-02）。
//
// 三件事必须同时成立，缺一条派工都会在某个环节静默失败：
//  1. Router(Meta) → Bot(Domain)：允许。前提是 Router 真的是 Meta 类型——
//     CanCall 规则 3 写明「目标为 domain 时调用方必须是 meta」，写 fixed 就拒绝。
//  2. 旧 meta → Bot：**拒绝**。Bot 的 Parents 是 [bot_router]，旧 meta 不在其中。
//     这正是"旧 meta 暂时弃用"在权限层的样子。
//  3. Bot(Domain) → scout(Fixed)：允许。scout 的 Parents 为空（不限制编排者）。
//     这一条是"小角色怎么用"的答案：它们不是 Bot，是被 Bot 派出去做侦察的叶子。
func TestBotCallChain_RouterToBot(t *testing.T) {
	reg := newBotRoleTestRegistry()

	rd, err := someBot("bot_code_assistant", "代码助手", "ReadFile").RoleFor(
		reg.Get(bot.BaseRoleID), bot.ToolCatalogFunc(func(string) bool { return true }))
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	if err := reg.Register(rd); err != nil {
		t.Fatalf("注册 %s 失败（合成类型必须可注册）: %v", rd.ID, err)
	}

	// 1. Router(Meta) → Bot(Domain)
	if !reg.CanCall(botRouterRoleIDForTest, rd.ID) {
		t.Fatalf("总管派不动 %s：CanCall 拒绝。检查 Router 是否为 meta 类型、Bot 的 Parents 是否含总管", rd.ID)
	}
	// 2. 旧 meta → Bot 必须被拒（Bot 的 Parents 只有 bot_router）
	if reg.CanCall("meta", rd.ID) {
		t.Error("旧 meta 不该派得动 Bot——Bot 的 Parents 应只有 bot_router（旧 meta 弃用）")
	}
	// 3. Bot(Domain) → scout(Fixed)
	if !reg.CanCall(rd.ID, "scout") {
		t.Fatal("Bot 派不动 scout。Parents 里写的是字面量角色 ID，Bot 的 ID 是 bot:xxx，" +
			"永远匹配不上——叶子助手的 Parents 必须为空（不限制编排者）")
	}
}

// TestBotCallChain_BotCannotCallBot 两个 Bot 之间派不动（Domain→Domain 被内核拒绝）。
// 单独成测：如果这条被放开，Bot 就能互派成环，绕过工单的状态机与预算。
func TestBotCallChain_BotCannotCallBot(t *testing.T) {
	reg := newBotRoleTestRegistry()
	catalog := bot.ToolCatalogFunc(func(string) bool { return true })
	base := reg.Get(bot.BaseRoleID)

	a, err := someBot("bot_a", "甲", "ReadFile").RoleFor(base, catalog)
	if err != nil {
		t.Fatalf("RoleFor A: %v", err)
	}
	b, err := someBot("bot_b", "乙", "ReadFile").RoleFor(base, catalog)
	if err != nil {
		t.Fatalf("RoleFor B: %v", err)
	}
	for _, rd := range []*types.RoleDefinition{a, b} {
		if err := reg.Register(rd); err != nil {
			t.Fatalf("注册 %s: %v", rd.ID, err)
		}
	}
	if reg.CanCall(a.ID, b.ID) {
		t.Fatal("Domain→Domain 必须被拒：Bot 互派能绕开工单状态机与预算")
	}
}

// TestBotCallChain_RealRolesYAML 用**真实 config/roles.yaml** 验一次派工权限链。
//
// 上面的 TestBotCallChain_RouterToBot 用的是自造夹具（域名角色直接写 Type），
// 它验证的是「RoleFor 合成 + CanCall 机制」自洽，但**看不到 yaml**：
// 有人把 yaml 里 bot_router 的 type 改回 fixed，那个测试照样绿。
// 反过来 superagent 的 TestRolesYAMLRouterRoleShape 只看 yaml、不碰 Bot 合成。
//
// 这条把两层接起来：yaml 里读出来的总管 + RoleFor 合成出来的 Bot，真跑一遍 CanCall。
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

	// domain 由 roles.yaml 的顶层 domain_agent 段合成，不在 fixed_roles 里。
	base := reg.Get(bot.BaseRoleID)
	if base == nil {
		t.Fatalf("roles.yaml 合成不出 %q——Bot 是它的副本，缺了就没有复制来源", bot.BaseRoleID)
	}
	rd, err := someBot("bot_code_assistant", "代码助手", "ReadFile").RoleFor(
		base, bot.ToolCatalogFunc(func(string) bool { return true }))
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

// TestBuiltinBotToolFace_NoDispatchTools Bot 的工具面不得出现派发类工具。
//
// 为什么这是硬约束：工单是**唯一执行单元**（D1/D14）。Router 拆活、开工单、
// 派给 Bot；Bot 自己干完、回执、等验收。如果 Bot 也能派子 Agent，活就会在
// Bot 内部无限嵌套——工单状态机看不到中间层，预算 spent_estimate 统计不到，
// 验收也只验最后回执，整条账本就断了。
//
// 检查对象是 **bot.BuiltinSpecs()** 而不是 roles.yaml：D27 之后 8 个预置 Bot
// 不再引用任何固定角色，它们的工具面在 Go 常量里；yaml 里那 8 个旧角色已废弃，
// 它们还能不能派兵与 Bot 无关（旧路径的安全约束由 roles.yaml 自己的测试守护）。
//
// 这条同时解释「其他小角色怎么用」：scout/light 不是 Bot 的下属，它们**自己也是
// Bot**（8 个内置名册成员），由 Router 按任务描述选中、直接开工单。Bot 之间平级，
// 靠工单解耦，不靠调用链。
func TestBuiltinBotToolFace_NoDispatchTools(t *testing.T) {
	dispatchTools := []string{
		"call_sub_agent", "call_sub_agents", "map_sub_agents",
		"WriteSpec", "WriteSharedMemory", // 派发的前置（spec 强制），Bot 也不该有
		// 这两样在 Bot 的位置上没有对象：用户没有邮箱（对用户说话要经路由）、
		// 升档是会话顶层专用。带着只会让模型去调一个必然被拒的工具。
		//
		// send_message **已从这条禁令移除**（S5，2026-12-06）：Worker 长驻 +
		// 协作群之后，"没有兄弟域可发"的前提不成立了。能不能发给某个人仍由
		// 可见性矩阵（同群 + 上级）硬判定 —— 放开工具不等于放开权限。
		"escalate_gear", "update_evolution_prompt",
	}
	specs := bot.BuiltinSpecs()
	if len(specs) != 8 {
		t.Fatalf("预置 Bot 应为 8 个, got %d", len(specs))
	}
	for _, s := range specs {
		for _, banned := range dispatchTools {
			if slices.Contains(s.Tools, banned) {
				t.Errorf("预置 Bot %q（%s）的工具面含 %q——Bot 是 Worker 不是编排者，"+
					"Bot 内派兵会让工单状态机与预算统计看不到中间层", s.ID, s.Name, banned)
			}
		}
	}
}

// TestDeprecatedFixedRolesNotUsedByBots 8 个旧固定角色已废弃：Bot 侧不再引用它们。
//
// 这是"暂时全部废弃"在代码层的断言——它们还在 roles.yaml 里（旧 meta/domain 路径
// 仍会用，批次 K 一起删），但没有任何 Bot 的定义依赖它们：
//   - 预置 Bot 的 ID 是 bot_*，复制来源只有 domain；
//   - registerBotRoles 只读 BaseRoleID。
//
// 一旦有人把某个预置 Bot「顺手」接回某个旧角色，这条会红。
func TestDeprecatedFixedRolesNotUsedByBots(t *testing.T) {
	deprecated := []string{
		"scout", "light", "code_assistant", "ui_assistant",
		"prompt_reviewer", "code_reviewer", "test_assistant", "doc_assistant",
	}
	cfg, err := config.LoadRoleConfig(repoRolesYAMLForTest(t))
	if err != nil {
		t.Fatalf("加载 roles.yaml: %v", err)
	}
	for _, id := range deprecated {
		if cfg.GetFixedRole(id) == nil {
			t.Logf("（已删除）%q 不在 roles.yaml 里了", id) // 批次 K 删除后这里是正常状态
			continue
		}
		for _, s := range bot.BuiltinSpecs() {
			// 预置 Bot 的 ID 形如 bot_code_assistant，旧角色 ID 是 code_assistant。
			// 名字像不代表有关系：Bot 不持有任何角色 ID 字段。
			if s.RuntimeRoleID() == id {
				t.Errorf("预置 Bot %q 的运行时角色 ID 与旧固定角色同名 %q", s.ID, id)
			}
		}
	}
	if base := role.NewRegistry(cfg).Get(bot.BaseRoleID); base == nil {
		t.Fatal("roles.yaml 里必须有 domain_agent 段——它是所有 Bot 的复制来源")
	}
}

// TestRuntimeBotRoleRegistration 运行时新建的 Bot 必须当场能派工。
//
// 2026-12-07 事故：registerBotRoles 只在启动装配时跑一次。create_worker 在
// 运行期新建的 Bot 只写了 DB + roster.Put，没注册 bot:<id> 运行时角色，
// 于是 DispatchBoundTask 报「unknown role」——派工必失败，工单直接 failed。
// 路由的反应是 reroll → assign → failed → reroll，10 轮空转烧掉 1.7 万 token。
//
// 修法：create_worker 的 BotCreate 闭包里当场 RoleFor + Register。
// 这条测试锁住"RoleFor + Register 能成功"这个前提（闭包本身的接线由集成验证覆盖，
// 它需要真 DB）。
func TestRuntimeBotRoleRegistration(t *testing.T) {
	reg := newBotRoleTestRegistry()
	base := reg.Get(bot.BaseRoleID)
	if base == nil {
		t.Fatal("测试注册表缺 domain 基础角色")
	}
	catalog := bot.ToolCatalogFunc(func(string) bool { return true })

	// 模拟 create_worker 新建出来的 Bot（只有 DB/roster 里才有，注册表里没有）。
	spec := bot.BotSpec{
		ID: "bot_runtime_new", Owner: "u1", Name: "新造的", Duties: "统计文本",
		Tools: []string{"ReadFile"}, Enabled: true,
	}

	if got := reg.Get(spec.RuntimeRoleID()); got != nil {
		t.Fatalf("前提不成立：%s 不该一开始就在注册表里", spec.RuntimeRoleID())
	}

	def, err := spec.RoleFor(base, catalog)
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	if err := reg.Register(def); err != nil {
		t.Fatalf("Register: %v", err)
	}

	got := reg.Get(spec.RuntimeRoleID())
	if got == nil {
		t.Fatalf("运行时新建的 Bot 注册后仍查不到 %s——派工会报 unknown role", spec.RuntimeRoleID())
	}
	if got.ID != "bot:bot_runtime_new" {
		t.Errorf("ID = %q", got.ID)
	}
	if !slices.Contains(got.Parents, botRouterRoleIDForTest) {
		t.Errorf("Parents = %v，缺路由（派工会被 CanCall 拒）", got.Parents)
	}
}

// TestRegisterBotRoles_SyncsModelConfig Bot 的 model_id 必须进 ModelFactory 的
// dynamicConfigs——否则合成角色虽然带 ModelConfig，派工时工厂仍按 domain 模型跑，
// 页面“切换成功”但 Worker 不变（2026-12-19 实测根因）。同时锁住热重载 Replace 生效。
func TestRegisterBotRoles_SyncsModelConfig(t *testing.T) {
	reg := newBotRoleTestRegistry()
	roster := bot.NewRoster("u1", nil)
	spec := someBot("bot_scout", "小侦", "ReadFile")
	spec.ModelID = "bot-model-a"
	roster.Put(spec)

	cfg := &config.RoleConfigFile{DomainAgent: domainAgentConfigForTest()}
	mf := model.NewModelFactory(cfg)
	regPath := filepath.Join(t.TempDir(), "models.json")
	store, err := config.NewRegistryStore(regPath)
	if err != nil {
		t.Fatalf("registry store: %v", err)
	}
	for _, id := range []string{"bot-model-a", "bot-model-b"} {
		if err := store.Add(types.ModelEntry{ID: id, Provider: "openai", Model: id + "-x", APIKey: "k"}); err != nil {
			t.Fatalf("add %s: %v", id, err)
		}
	}
	mf.SetRegistry(store)
	catalog := bot.ToolCatalogFunc(func(string) bool { return true })
	if err := registerBotRoles(roster, reg, catalog, mf); err != nil {
		t.Fatalf("registerBotRoles: %v", err)
	}
	st, err := mf.CurrentModelInfo("bot:bot_scout")
	if err != nil {
		t.Fatalf("CurrentModelInfo: %v", err)
	}
	if st.ModelID != "bot-model-a" || st.Model != "bot-model-a-x" {
		t.Fatalf("Bot 模型未进入工厂 dynamicConfigs: %+v", st)
	}

	// 热更新：Bot 换模型后再次注册（等价于 SyncRole）→ 角色与 dynamicConfigs 都换。
	spec.ModelID = "bot-model-b"
	roster.Put(spec)
	if err := registerBotRoles(roster, reg, catalog, mf); err != nil {
		t.Fatalf("registerBotRoles replace: %v", err)
	}
	st, err = mf.CurrentModelInfo("bot:bot_scout")
	if err != nil {
		t.Fatalf("CurrentModelInfo after replace: %v", err)
	}
	if st.ModelID != "bot-model-b" || st.Model != "bot-model-b-x" {
		t.Fatalf("Bot 换模型未生效: %+v", st)
	}
}
