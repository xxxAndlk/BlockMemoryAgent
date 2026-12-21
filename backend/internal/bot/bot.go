package bot

import (
	"fmt"
	"strings"
)

// BotSpec 一个 Bot：domain 类型 + 一份给定的职责（D27，2026-12-02）。
//
// Bot 不是「某个角色的化身」。预置的 8 个和用户新建的是同一种行，只有数据不同；
// 合成出来的运行时角色恒为 domain 类型，由 RoleFor 写死——这里没有 type 字段，
// 也没有 role_id：建 Bot 不选类型，只给职责。
//
// 字段分三组：
//   - 身份（界面上看到的）：Name / Avatar / Persona；
//   - 职责（决定它干什么）：Duties 给 Bot 自己看，Description 给总管看（选人依据）；
//   - 能力（决定它能干什么）：Tools / Skills / 模型 / 时限 / 并发 / 提问额度。
type BotSpec struct {
	ID     string `json:"id"`     // bot_<随机>，稳定不变
	Owner  string `json:"owner"`  // 归属用户（多租户预留）
	Name   string `json:"name"`   // 展示名，用户可改
	Avatar string `json:"avatar"` // 头像标识（内置图标名或上传路径）
	// Duties 给定的职责（必填）：做什么、做到什么程度、不碰什么。
	// 拼进系统提示词，是这个 Bot 与别的 Bot 唯一的差别；派发时也作为职责边界
	// 注入子 Agent 头部（内核用它防长循环里角色漂移）。
	Duties      string `json:"duties"`
	Description string `json:"description"` // 一句话：什么活找他。总管据此选人
	// Persona 人设，可选。只是说话风格与关注点，与能力分开——改它不该影响能干什么。
	Persona string `json:"persona"`
	// Tools 显式工具面。运行时只认这一份：逐个过目录校验，且不得含派发类工具。
	Tools  []string `json:"tools"`
	Skills []string `json:"skills"`
	// ModelID 模型注册表条目 ID。空或 ModelAuto = 继承 domain 的模型配置。
	ModelID string `json:"model_id"`
	// Thinking 思考强度 off|low|medium|high。空 = 设了 model_id 时用模型默认，否则继承 domain。
	Thinking string `json:"thinking"`
	// Temperature 采样温度，语义同 types.AgentModelConfig：0 = 基本确定（是合法值，不是「未设」）。
	Temperature float64 `json:"temperature"`
	// WallClockMin 每单默认时限（分钟）。0 = 全局默认。内核取它与全局默认的较小值。
	WallClockMin int  `json:"wall_clock_min"`
	MaxParallel  int  `json:"max_parallel"`
	AskBudget    int  `json:"ask_budget"`
	Builtin      bool `json:"builtin"`
	Enabled      bool `json:"enabled"`
}

// dispatchTools Bot 不得持有的派发类工具（D26「Bot 不派兵」）。
//
// 工单是唯一执行单元：Bot 内部再派兵，工单状态机、预算统计与验收都看不到中间层，
// 整条账本断掉。拆活是总管的职责（split_ticket + 多张工单）。
var dispatchTools = map[string]bool{
	"call_sub_agent":  true,
	"call_sub_agents": true,
	"map_sub_agents":  true,
}

// ForbiddenTool 工具是否为 Bot 不得持有的派发类工具。server 层提前拒绝时复用同一判据。
func ForbiddenTool(name string) bool { return dispatchTools[strings.TrimSpace(name)] }

var thinkingLevels = map[string]bool{"off": true, "low": true, "medium": true, "high": true}

// Validate 做不依赖工具目录的结构校验；工具是否真实存在由 RoleFor 拿着目录再查。
func (s BotSpec) Validate() error {
	if strings.TrimSpace(s.ID) == "" {
		return fmt.Errorf("bot: id is required")
	}
	if strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("bot %s: name is required", s.ID)
	}
	if strings.TrimSpace(s.Duties) == "" {
		return fmt.Errorf("bot %s: duties is required（写清做什么、做到什么程度、不碰什么）", s.ID)
	}
	if len(s.Tools) == 0 {
		return fmt.Errorf("bot %s: tools must not be empty（没有工具的 Bot 干不了活）", s.ID)
	}
	for _, name := range s.Tools {
		name = strings.TrimSpace(name)
		if name == "" {
			return fmt.Errorf("bot %s: tools contains an empty name", s.ID)
		}
		if dispatchTools[name] {
			return fmt.Errorf("bot %s: tool %q is a dispatch tool; Bot 不派兵，要拆活请让总管开多张工单", s.ID, name)
		}
	}
	if th := strings.TrimSpace(s.Thinking); th != "" && !thinkingLevels[th] {
		return fmt.Errorf("bot %s: thinking must be one of off|low|medium|high, got %q", s.ID, s.Thinking)
	}
	if s.MaxParallel < 0 {
		return fmt.Errorf("bot %s: max_parallel must be >= 0", s.ID)
	}
	if s.AskBudget < 0 {
		return fmt.Errorf("bot %s: ask_budget must be >= 0", s.ID)
	}
	if s.WallClockMin < 0 {
		return fmt.Errorf("bot %s: wall_clock_min must be >= 0", s.ID)
	}
	return nil
}

// ModelAuto 是“自动跟随 domain”的显式值（不是空串）。
//
// 为什么不用空串：内置 Bot 的播种逻辑 FillBotGaps 会把空 model_id 当成“旧行缺字段”
// 重新填出厂模型；模型被删后重启，空串会把刚删掉的 model_id 复活。写入这个哨兵值
// 既表达“跟随”，也让播种逻辑知道这是用户的显式选择。合成角色时与空串等价。
const ModelAuto = "__auto__"

// EffectiveMaxParallel 并发上限，0 表示默认 1（同一 Bot 多张工单默认串行）。
func (s BotSpec) EffectiveMaxParallel() int {
	if s.MaxParallel <= 0 {
		return 1
	}
	return s.MaxParallel
}

// EffectiveAskBudget 每单提问额度，0 表示默认 3。
func (s BotSpec) EffectiveAskBudget() int {
	if s.AskBudget <= 0 {
		return 3
	}
	return s.AskBudget
}

// defaultTools 新建 Bot 不指定工具时给的「标准动手能力」。
//
// 只给真做事必需的那些：读写文件、列目录、搜索、跑命令、提问、加载技能，
// 以及 **send_message**（向路由上报能力缺口）。
//
// 为什么必须有 send_message（2026-12-07 修）：演示实测里 bot_scout 被派去做
// 「调研最近 AI 大事」，它只有 ReadFile/ListDir/SearchInFiles，没有联网工具。
// 它能察觉到「我没这个能力」，但**没有任何通道能告诉路由**，只能在自己的终答里
// 写一句「我做不了」就收摊——路由看到的是一个“已完成”的工单，用户看到的是一份
// “查不到”的报告，没人知道真正的原因是“路由派错了人”。
//
// 有了 send_message，Worker 就能把缺口上报给路由（bot_router），
// 由路由决定：给 Worker 挂工具、换一个 Bot、还是问用户。
//
// 刻意不含 HTTPGet/HTTPPost（外部内容要先围栏，需要时用户自己加）与任何派发工具。
var defaultTools = []string{
	"ReadFile", "WriteFile", "EditFile", "RestoreFile", "ListDir",
	"SearchInFiles", "RunCommand", "ShowArtifact", "load_skill", "ask_user",
	"send_message",
}

// DefaultTools 默认工具面的副本（调用方改动不污染出厂定义）。
func DefaultTools() []string { return append([]string(nil), defaultTools...) }

// RuntimeRoleID 这个 Bot 在角色注册表里的 ID。
func (s BotSpec) RuntimeRoleID() string {
	return "bot:" + s.ID
}

// RouterRoleID 总管的角色 ID。与 superagent.RouterRoleID 同值——这里不能 import
// superagent（bot 是中立层，superagent 反过来依赖 bot），所以各写一份常量，
// 由 bootstrap 的装配期测试锁住两边一致。
const RouterRoleID = "bot_router"

// BaseRoleID Bot 的复制来源。Bot 是它的副本（「domain 复制做实事」）。
const BaseRoleID = "domain"
