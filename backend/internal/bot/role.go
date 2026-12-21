package bot

// role.go Bot → 运行时角色定义的合成（关键接缝，D27）。
//
// Bot 是 domain 的副本（用户定稿：「domain 复制做实事」）。RoleFor 做的就是一次值拷贝，
// 再改掉几处「这个人是谁、干什么、能碰什么」。为什么是复制而不是另起一套角色：
//   - 类型：domain 类型是 CanCall 规则 3 的硬前置——「目标为 domain 时调用方必须是 meta」。
//     总管是 meta，所以 Bot 只能是 domain。副本天然带着这个类型，不需要再写一遍。
//   - 模型：Bot 没指定模型时继承 domain 的（「模型沿用提前设定好的配置，可一键替换」）。
//   - 沙箱等非提示词配置：domain 上改了，Bot 自动跟随。
//
// 不继承的两处，都是因为 domain 的原值是「可下拆的编排者」口径，Bot 没有这些能力：
//   - SystemPrompt：换成 Worker 通用纪律 + 这个 Bot 的职责 + 人设；
//   - Tools：换成 Bot 自己的工具面。
//
// 不产生新权限：工具面必须逐个过目录校验，任何一个不在目录里就整体拒绝，
// 不做「过滤掉非法项后继续」；派发类工具在 Validate 里已经拒了。

import (
	"fmt"
	"slices"
	"strings"

	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/prompts"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// ToolCatalog 工具目录校验器：判断某个工具名是否允许被 Bot 引用。
// 由装配期提供（通常是工具注册表 + 角色可见性的交集），保持本包对 domain 层零依赖。
type ToolCatalog interface {
	// HasTool 工具是否存在于可引用目录。
	HasTool(name string) bool
}

// ToolCatalogFunc 把函数适配成 ToolCatalog（便于测试与轻量装配）。
type ToolCatalogFunc func(name string) bool

// HasTool 实现 ToolCatalog。
func (f ToolCatalogFunc) HasTool(name string) bool { return f(name) }

// RoleFor 由 domain 角色复制出这个 Bot 的运行时角色。
//
// base 必须是 domain 的角色定义（nil 或类型不对直接拒——没有它合成不出来）；
// catalog 用于校验工具面。返回的角色可直接交给 role.Registry.Register 注册。
func (s BotSpec) RoleFor(base *types.RoleDefinition, catalog ToolCatalog) (*types.RoleDefinition, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if base == nil {
		return nil, fmt.Errorf("bot %s: base role %q not found（Bot 是 domain 的副本，没有它合成不出来）", s.ID, BaseRoleID)
	}
	if base.Type != enums.RoleTypeDomain {
		return nil, fmt.Errorf("bot %s: base role %q must be domain type, got %q", s.ID, base.ID, base.Type)
	}
	if catalog == nil {
		return nil, fmt.Errorf("bot %s: tool catalog is required", s.ID)
	}
	missing := make([]string, 0, len(s.Tools))
	for _, name := range s.Tools {
		if !catalog.HasTool(strings.TrimSpace(name)) {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("bot %s: tools reference unknown tools: %s", s.ID, strings.Join(missing, ", "))
	}

	out := *base // 值拷贝，避免改到注册表里的原件
	out.ID = s.RuntimeRoleID()
	out.Name = s.Name
	out.Description = s.Description
	out.SystemPrompt = WorkerPrompt(s.Duties, s.Persona)
	out.Tools = append([]string(nil), s.Tools...)
	out.Skills = append([]string(nil), s.Skills...)
	out.ModelConfig = botModelConfig(base.ModelConfig, s)
	out.CanBeCalled = true
	out.Parents = withRouterParent(base.Parents)
	// Type 刻意不动：base 是 domain，副本继承。见文件头的「为什么是复制」。
	return &out, nil
}

// WorkerPrompt Bot 的系统提示词：Worker 通用纪律 + 这个 Bot 的职责 + 人设。
//
// 所有 Bot 走同一条拼装路径（预置的与用户新建的没有差别）。
func WorkerPrompt(duties, persona string) string {
	var b strings.Builder
	b.WriteString(strings.TrimRight(prompts.BotWorker, "\n"))
	b.WriteString("\n\n【你的职责】\n")
	b.WriteString(strings.TrimSpace(duties))
	if p := strings.TrimSpace(persona); p != "" {
		b.WriteString("\n\n【人设】\n")
		b.WriteString(p)
	}
	return b.String()
}

// botModelConfig Bot 自己指定了模型就用它的，否则继承 domain 的。
//
// 只给思考强度、不给模型时：沿用 domain 的模型，换掉思考强度——「换个便宜的档位」
// 不必把连接参数再抄一遍。给了模型时是一份全新的配置（温度取 Bot 自己的值）。
func botModelConfig(base types.AgentModelConfig, s BotSpec) types.AgentModelConfig {
	modelID := strings.TrimSpace(s.ModelID)
	if modelID == ModelAuto {
		modelID = ""
	}
	thinking := strings.TrimSpace(s.Thinking)
	if modelID == "" && thinking == "" {
		return base
	}
	out := base
	if modelID != "" {
		out = types.AgentModelConfig{ModelRef: modelID, Temperature: s.Temperature}
	}
	if thinking != "" {
		out.Thinking = thinking
	}
	return out
}

// withRouterParent 在父级白名单里补上总管，保持其余父级与顺序不变。
//
// 为什么必须补：CanCall 的第 4 条规则是「目标 Parents 非空时，调用方必须在其中」。
// domain 的 Parents 是空的，补上总管之后只有总管能派活给 Bot——旧 meta 因此派不动它，
// 这正是「旧 meta 暂时弃用」在权限层的表现。
//
// 幂等：已有就不重复追加（RoleFor 可能被反复调用）。尾部追加，日志里的父级列表稳定。
func withRouterParent(parents []string) []string {
	if slices.Contains(parents, RouterRoleID) {
		return append([]string(nil), parents...)
	}
	out := make([]string, 0, len(parents)+1)
	out = append(out, parents...)
	out = append(out, RouterRoleID)
	return out
}
