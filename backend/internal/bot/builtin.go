package bot

// builtin.go 内置 Bot 名册（D7：内置 Bot = 现有 8 个固定角色，一一对应）。
//
// 为什么是 8 个而不是更多：这 8 个角色的工具白名单是**实际配置过、跑过真实任务**的
// （config/roles.yaml fixed_roles）。凭空造第 9 个岗位意味着凭空猜一套工具组合，
// 而工具面错配的代价是任务中途卡住。用户要杂事 Bot 就自建自定义岗位（D18），
// 不预装——预装一个没人调过的岗位，只会误导 Router 派错人。
//
// ID 用 bot_<role_id> 形式：稳定、可读、便于排障（日志里一眼看出是哪个岗位）。
// 用户改名字/头像/人设不影响 ID。

import (
	"fmt"
	"strings"
)

// 内置 Bot ID 常量。供超管 Router 装配、前端快捷入口与测试引用。
const (
	BotScout         = "bot_scout"
	BotLight         = "bot_light"
	BotCodeAssistant = "bot_code_assistant"
	BotUIAssistant   = "bot_ui_assistant"
	BotPromptRev     = "bot_prompt_reviewer"
	BotCodeReviewer  = "bot_code_reviewer"
	BotTestAssistant = "bot_test_assistant"
	BotDocAssistant  = "bot_doc_assistant"
)

// builtinBotDef 内置 Bot 模板：只声明"身份"，工具面始终由 role_id 决定。
type builtinBotDef struct {
	ID          string
	RoleID      string
	Name        string
	Avatar      string
	Description string
	Persona     string
}

// builtinBotDefs 8 个内置 Bot。description 是 Router 选人的主要依据，
// 因此写的是"什么活找他"而不是职位名——Router 读的是任务描述与它的匹配度。
var builtinBotDefs = []builtinBotDef{
	{
		ID:     BotScout,
		RoleID: "scout",
		Name:   "侦察兵",
		Avatar: "scout",
		Description: "先去摸底再动手的探索者：查代码结构、找文件在哪、读文档、定位问题根因。" +
			"任务里带「先看看/调研/摸清/在哪/为什么会」时优先找他。不改文件。",
		Persona: "你先看再答，不确定就继续查。报告里给具体路径与行号，不给模糊结论。",
	},
	{
		ID:     BotLight,
		RoleID: "light",
		Name:   "轻骑",
		Avatar: "light",
		Description: "小活快手：改一个字段名、补一行日志、跑一次格式化、单文件小修改。" +
			"任务明确且只碰一两个文件时找他，比找重装角色快得多。",
		Persona: "你的活是单点改动。任务若是多文件或要设计，直接说明范围超了请重新分派，不要硬做。",
	},
	{
		ID:     BotCodeAssistant,
		RoleID: "code_assistant",
		Name:   "代码助手",
		Avatar: "code",
		Description: "写实现的人：新增功能、改业务逻辑、重构、修 bug、写脚本。" +
			"任务里带「实现/开发/加上/重构/修一下」时找他。会自己跑测试验证。",
		Persona: "改完要自己验证：能跑测试就跑测试，跑不了至少编译/执行一次。" +
			"汇报时说明改了哪些文件、验证了什么。",
	},
	{
		ID:     BotUIAssistant,
		RoleID: "ui_assistant",
		Name:   "界面助手",
		Avatar: "ui",
		Description: "做界面的人：Vue/React 组件、页面布局、样式、交互、前端构建。" +
			"涉及 .vue/.tsx/.css 或「长得不好看/排版/交互」时找他。",
		Persona: "先看现有组件与样式约定再动手，不要引入新 UI 库。改完确认能构建通过。",
	},
	{
		ID:     BotPromptRev,
		RoleID: "prompt_reviewer",
		Name:   "提示词评审",
		Avatar: "prompt",
		Description: "审提示词的人：检查系统提示词/角色设定/工具描述的清晰度、歧义、" +
			"与工具面的匹配度。改 pkg/prompts 或角色人设前可以找他评。",
		Persona: "指出具体哪一句会导致什么误行为，并给改写建议。不要泛泛说「不清晰」。",
	},
	{
		ID:     BotCodeReviewer,
		RoleID: "code_reviewer",
		Name:   "代码评审",
		Avatar: "review",
		Description: "挑毛病的人：审已有代码的正确性、边界条件、并发安全、错误处理、" +
			"与项目约定的一致性。任务里带「审查/看看有没有问题/review」时找他。只读不改。",
		Persona: "每条问题给出位置（文件:行号）与具体后果。区分「会出错」与「风格建议」，不要混在一起。",
	},
	{
		ID:     BotTestAssistant,
		RoleID: "test_assistant",
		Name:   "测试助手",
		Avatar: "test",
		Description: "写测试的人：补单元测试、集成测试、造 fixture、复现失败用例。" +
			"任务里带「加测试/覆盖一下/复现/验证」时找他。",
		Persona: "测试要能真的失败：先确认断言在实现缺失时会红，再交付。说明覆盖了什么、没覆盖什么。",
	},
	{
		ID:     BotDocAssistant,
		RoleID: "doc_assistant",
		Name:   "文档助手",
		Avatar: "doc",
		Description: "写文档的人：README、设计文档、注释、变更记录、使用说明。" +
			"任务里带「写文档/说明一下/补注释/更新变更」时找他。",
		Persona: "沿用仓库既有文档的章节结构与语气。写清「为什么」，不要只罗列改动。",
	},
}

// BuiltinSpecs 返回 8 个内置 Bot 的规格（owner / enabled 由调用方填）。
func BuiltinSpecs() []BotSpec {
	out := make([]BotSpec, 0, len(builtinBotDefs))
	for _, def := range builtinBotDefs {
		out = append(out, BotSpec{
			ID:          def.ID,
			Name:        def.Name,
			Avatar:      def.Avatar,
			Persona:     def.Persona,
			Description: def.Description,
			RoleID:      def.RoleID,
			MaxParallel: 1, // D11：同 Bot 多工单默认串行
			AskBudget:   3,
			Builtin:     true,
			Enabled:     true,
		})
	}
	return out
}

// BuiltinRoleIDs 返回内置 Bot 用到的 8 个角色 ID，供装配期校验
// "roles.yaml 是否真的定义了这些角色"——配置漂移时早报错，而不是等派工时才发现。
func BuiltinRoleIDs() []string {
	out := make([]string, 0, len(builtinBotDefs))
	for _, def := range builtinBotDefs {
		out = append(out, def.RoleID)
	}
	return out
}

// ResolveBuiltin 把内置 Bot 的 RoleID 解析成基础角色定义。
// get 由调用方提供（通常是 role.Registry 的查询），保持本包对 domain 层零依赖。
func ResolveBuiltin(spec BotSpec, get func(roleID string) (any, bool)) error {
	if !spec.Builtin {
		return nil
	}
	roleID := strings.TrimSpace(spec.RoleID)
	if roleID == "" {
		return fmt.Errorf("builtin bot %s: role_id is required", spec.ID)
	}
	if get == nil {
		return nil
	}
	if _, ok := get(roleID); !ok {
		return fmt.Errorf("builtin bot %s: role %q not found in roles.yaml", spec.ID, roleID)
	}
	return nil
}
