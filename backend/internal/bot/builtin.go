package bot

import "strings"

// builtin.go 预置 Bot（D7 → D27 改定：预置 8 个 = 自带职责/工具/模型的普通 Bot）。
//
// 以前预置 Bot 只是「指向 roles.yaml 里某个固定角色」的化身；现在它们和用户新建的
// Bot 是同一种行，只不过出厂时带好了职责、工具面和模型。用户可以在界面上改职责、
// 增删工具、换模型——`builtin` 只表示「启动时补缺」与「不物理删除」。
//
// 值的来源（都跑过真实任务，不是凭空配的）：
//   - 工具面：原 roles.yaml 八个固定角色的白名单。只做了三处与「Bot 接整张工单」
//     直接相关的调整——去掉 send_message（一单一隔离，没有兄弟域与上级可发，用户也
//     没有邮箱）、update_evolution_prompt（旧叶子的自进化机制）、escalate_gear
//     （会话顶层专用，子 Agent 调用只会被拒）。
//   - 模型与思考强度：原角色的 model_config。
//   - 时限：原角色的缺省墙钟（侦察 5 分钟、速修 10 分钟）。其余留 0 用全局默认——
//     以前评审/测试类角色靠 spec_exempt 只给 5 分钟，那是「一张规格已写死的小单」
//     的口径，接整张工单不够用。
//   - 职责：原内置提示词里的岗位纪律，压成「做什么 / 做到什么程度 / 不碰什么」。
//     通用的工作方式（怎么侦察、怎么验证、怎么汇报）在 prompts.BotWorker 里，这里不重复。
//
// 另给五个「自己动手」的岗位加上 ask_user：以前它们靠 send_message 问上级，现在没有
// 上级，路线级分叉只能问用户。是否真问、问什么由 Worker 纪律里的三连问门禁约束
// （ask_budget 字段已预留，额度硬约束待提问机制批次落地）。

// 内置 Bot ID 常量。供装配、前端快捷入口与测试引用。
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

// builtinBotDef 预置 Bot 的出厂定义。
type builtinBotDef struct {
	ID           string
	Name         string
	Avatar       string
	Duties       string
	Description  string
	Persona      string
	Tools        []string
	ModelID      string
	Thinking     string
	Temperature  float64
	WallClockMin int
}

// 原固定角色的三档工具面（去掉了 send_message / update_evolution_prompt / escalate_gear）。
var (
	toolsReadOnly = []string{"ReadFile", "ListDir", "SearchInFiles"}
	toolsReview   = []string{"ReadFile", "ListDir", "SearchInFiles", "GitDiff", "GitStatus", "GitLog", "GitBlame", "HTTPGet", "load_skill"}
	toolsLight    = []string{"ReadFile", "ShowArtifact", "WriteFile", "EditFile", "RestoreFile", "ListDir", "RunCommand", "SearchInFiles", "GitDiff", "GitStatus", "load_skill"}
	toolsBuild    = []string{"ReadFile", "ShowArtifact", "WriteFile", "EditFile", "RestoreFile", "ListDir", "RunCommand", "SearchInFiles", "HTTPGet", "HTTPPost", "GitDiff", "GitStatus", "GitLog", "GitBlame", "load_skill"}
)

// workerBaseTools 每个 Worker 都应该有的协作工具（S5，2026-12-06）。
//
// send_message 加回来的依据：以前去掉它是因为"一单一隔离，没有兄弟域与上级可发"。
// Worker 长驻（S3）+ 协作群（S5）之后那个前提不成立了——同一个群里可能有几个
// Worker 一起干一件事，它们需要互通进度、对齐接口、互相催。
//
// **可见性仍受硬约束**：能不能发给某个人由 visibleTargets 判定（同群 + 上级），
// 不是"有这个工具就能发给任何人"。所以放开工具不等于放开权限。
var workerBaseTools = []string{"send_message"}

// withTools 在一组工具后追加，返回新切片（不动原切片）。
func withTools(base []string, more ...string) []string {
	out := make([]string, 0, len(base)+len(more))
	out = append(out, base...)
	out = append(out, more...)
	return out
}

// workerTools 执行型 Worker 的工具面 = 通用构建工具 + 协作工具 + 岗位特有项。
//
// 单独一个函数而不是把两个切片展开进同一个调用：
// Go 不允许 `withTools(a, b..., "x")` 这种混写。套两层 withTools 读起来也更清楚
// ——"基础工具"、"每个 Worker 都有的协作工具"、"这个岗位特有的" 三层分明。
func workerTools(extra ...string) []string {
	return withTools(withTools(toolsBuild, workerBaseTools...), extra...)
}

// builtinBotDefs 8 个预置 Bot。
//
// description 是总管选人的主要依据，所以写的是「什么活找他」而不是职位名；
// duties 是 Bot 自己看的，写的是做什么、做到什么程度、不碰什么。
var builtinBotDefs = []builtinBotDef{
	{
		ID:     BotScout,
		Name:   "侦察兵",
		Avatar: "scout",
		Duties: "只做只读摸底：定位文件、函数、符号与行号，回答一个具体问题。\n" +
			"- 结论是「文件路径:行号 + 一句话结论」；证据行 ≤5 行，不贴大段原文。\n" +
			"- 不写文件、不跑命令。\n" +
			"- 问题没答出来就报告「未找到 + 你查过的位置」，不臆测；找到即答，不追求穷尽。",
		Description: "先去摸底再动手的探索者：查代码结构、找文件在哪、读文档、定位问题根因。" +
			"任务里带「先看看/调研/摸清/在哪/为什么会」时优先找他。不改文件。",
		Persona:      "你先看再答，不确定就继续查。",
		Tools:        toolsReadOnly,
		ModelID:      "ark-deepseek-v4-flash",
		Thinking:     "low",
		Temperature:  0,
		WallClockMin: 5,
	},
	{
		ID:     BotLight,
		Name:   "轻骑",
		Avatar: "light",
		Duties: "小活快手：单点小修——改一个字段名、补一行日志、跑一次格式化、单文件小修改。\n" +
			"边查边改一竿到底。\n" +
			"- 任务若是多文件或需要设计，说明范围超了，不要硬做。\n" +
			"- 改完用最直接的现成命令验证一次。",
		Description: "小活快手：改一个字段名、补一行日志、跑一次格式化、单文件小修改。" +
			"任务明确且只碰一两个文件时找他，比找重装角色快得多。",
		Persona:      "你的活是单点改动，快进快出。",
		Tools:        toolsLight,
		ModelID:      "ark-deepseek-v4-flash",
		Thinking:     "low",
		Temperature:  0,
		WallClockMin: 10,
	},
	{
		ID:     BotCodeAssistant,
		Name:   "代码助手",
		Avatar: "code",
		Duties: "写实现：新增功能、改业务逻辑、重构、修 bug、写脚本。\n" +
			"- 改完自己验证：能跑测试就跑测试，跑不了至少编译或执行一次。\n" +
			"- 汇报时说明改了哪些文件、验证了什么、哪些没验证。\n" +
			"- 只碰工单指定的模块；配置、CI、部署不在职责内。",
		Description: "写实现的人：新增功能、改业务逻辑、重构、修 bug、写脚本。" +
			"任务里带「实现/开发/加上/重构/修一下」时找他。会自己跑测试验证。",
		Persona:     "改完要自己验证过再交付。",
		Tools:       workerTools("ask_user"),
		ModelID:     "ark-deepseek-v4-flash",
		Thinking:    "medium",
		Temperature: 0.4,
	},
	{
		ID:     BotUIAssistant,
		Name:   "界面助手",
		Avatar: "ui",
		Duties: "做界面：Vue/React 组件、页面布局、样式、交互、前端构建。\n" +
			"- 先看现有组件与样式约定再动手，不引入新的 UI 库。\n" +
			"- 视觉效果本身是验收对象时必须截图看图迭代；改完确认能构建通过。",
		Description: "做界面的人：Vue/React 组件、页面布局、样式、交互、前端构建。" +
			"涉及 .vue/.tsx/.css 或「长得不好看/排版/交互」时找他。",
		Persona:     "先看现有组件与样式约定再动手。",
		Tools:       workerTools("ask_user"),
		ModelID:     "ark-deepseek-v4.1-flash",
		Thinking:    "low",
		Temperature: 0.7,
	},
	{
		ID:     BotPromptRev,
		Name:   "提示词评审",
		Avatar: "prompt",
		Duties: "审提示词：检查系统提示词、角色设定、工具描述的清晰度、歧义、与工具面的匹配度。\n" +
			"- 指出具体哪一句会导致什么误行为，并给改写建议；不要泛泛说「不清晰」。\n" +
			"- 除非工单要求，不直接改文件；要改就给出可直接替换的改写稿。",
		Description: "审提示词的人：检查系统提示词/角色设定/工具描述的清晰度、歧义、" +
			"与工具面的匹配度。改 pkg/prompts 或角色人设前可以找他评。",
		Persona:     "每条意见都指到具体那一句。",
		Tools:       workerTools(),
		ModelID:     "ark-deepseek-v4-flash",
		Thinking:    "low",
		Temperature: 0.2,
	},
	{
		ID:     BotCodeReviewer,
		Name:   "代码评审",
		Avatar: "review",
		Duties: "挑毛病：审已有代码的正确性、边界条件、并发安全、错误处理、与项目约定的一致性。\n" +
			"- 每条问题给出位置（文件:行号）与具体后果。\n" +
			"- 区分「会出错」与「风格建议」，不要混在一起。\n" +
			"- 只读不改。",
		Description: "挑毛病的人：审已有代码的正确性、边界条件、并发安全、错误处理、" +
			"与项目约定的一致性。任务里带「审查/看看有没有问题/review」时找他。只读不改。",
		Persona:     "每条问题都给位置和后果。",
		Tools:       toolsReview,
		ModelID:     "ark-deepseek-v4-flash",
		Thinking:    "low",
		Temperature: 0.2,
	},
	{
		ID:     BotTestAssistant,
		Name:   "测试助手",
		Avatar: "test",
		Duties: "写测试：补单元测试、集成测试、造 fixture、复现失败用例。\n" +
			"- 测试要能真的失败：先确认断言在实现缺失时会红，再交付。\n" +
			"- 说明覆盖了什么、没覆盖什么。",
		Description: "写测试的人：补单元测试、集成测试、造 fixture、复现失败用例。" +
			"任务里带「加测试/覆盖一下/复现/验证」时找他。",
		Persona:     "先让测试红，再让它绿。",
		Tools:       workerTools("tool_catalog", "tool_mount", "ask_user"),
		ModelID:     "ark-deepseek-v4-flash",
		Thinking:    "medium",
		Temperature: 0,
	},
	{
		ID:     BotDocAssistant,
		Name:   "文档助手",
		Avatar: "doc",
		Duties: "写文档：README、设计文档、注释、变更记录、使用说明。\n" +
			"- 沿用仓库既有文档的章节结构与语气。\n" +
			"- 写清「为什么」，不要只罗列改动；以表格为主体，不写逐条散文。",
		Description: "写文档的人：README、设计文档、注释、变更记录、使用说明。" +
			"任务里带「写文档/说明一下/补注释/更新变更」时找他。",
		Persona:     "沿用仓库既有文档的章节结构与语气。",
		Tools:       workerTools("ask_user"),
		ModelID:     "ark-deepseek-v4-flash",
		Thinking:    "off",
		Temperature: 0.5,
	},
}

// BuiltinSpecs 返回 8 个预置 Bot 的规格（owner 由调用方填）。
// 每次调用返回新切片与新工具面，调用方改动不会污染出厂定义。
func BuiltinSpecs() []BotSpec {
	out := make([]BotSpec, 0, len(builtinBotDefs))
	for _, def := range builtinBotDefs {
		out = append(out, def.spec())
	}
	return out
}

// BuiltinSpec 按 ID（或展示名）取一个预置 Bot 的规格；第二个返回值表示是否找到。
// 「复制一个预置 Bot 来改」时用它取模板。
func BuiltinSpec(idOrName string) (BotSpec, bool) {
	idOrName = strings.TrimSpace(idOrName)
	for _, def := range builtinBotDefs {
		if def.ID == idOrName || def.Name == idOrName {
			return def.spec(), true
		}
	}
	return BotSpec{}, false
}

func (d builtinBotDef) spec() BotSpec {
	return BotSpec{
		ID:           d.ID,
		Name:         d.Name,
		Avatar:       d.Avatar,
		Duties:       d.Duties,
		Description:  d.Description,
		Persona:      d.Persona,
		Tools:        append([]string(nil), d.Tools...),
		ModelID:      d.ModelID,
		Thinking:     d.Thinking,
		Temperature:  d.Temperature,
		WallClockMin: d.WallClockMin,
		MaxParallel:  1, // D11：同 Bot 多工单默认串行
		AskBudget:    3,
		Builtin:      true,
		Enabled:      true,
	}
}
