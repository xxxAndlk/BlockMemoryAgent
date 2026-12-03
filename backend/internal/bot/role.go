package bot

// role.go Bot → 运行时角色定义的合成（关键接缝）。
//
// 为什么需要合成而不是直接复用角色：Bot 与角色是两层——角色回答"这个岗位能碰什么工具"
// （权限，配置在 roles.yaml），Bot 回答"这个人是谁"（名字/头像/人设，用户在 UI 里改）。
// 合成本身不产生新权限：
//   - 内置岗位：工具面**原样沿用**基础角色，只覆盖展示名与人设。
//     这是防提权的关键——否则用户建一个 role_id=code_assistant 的 Bot 并塞进
//     RunCommand，就等于借内置岗位把白名单撕开了。
//   - 自定义岗位：工具面来自 custom_post，但必须逐个过目录校验；
//     任意一个不在目录里就整体拒绝，不做"过滤掉非法项后继续"。

import (
	"fmt"
	"slices"
	"strings"

	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// ToolCatalog 工具目录校验器：判断某个工具名是否允许被自定义岗位引用。
// 由装配期提供（通常是工具注册表 + 角色可见性的交集），保持本包对 domain 层零依赖。
type ToolCatalog interface {
	// HasTool 工具是否存在于可引用目录。
	HasTool(name string) bool
}

// ToolCatalogFunc 把函数适配成 ToolCatalog（便于测试与轻量装配）。
type ToolCatalogFunc func(name string) bool

// HasTool 实现 ToolCatalog。
func (f ToolCatalogFunc) HasTool(name string) bool { return f(name) }

// RoleFor 合成运行时角色定义。
//
//   - base 为内置岗位的基础角色（s.RoleID 对应的固定角色）；自定义岗位传 nil。
//   - catalog 用于校验自定义岗位的工具面；内置岗位不查（沿用原角色白名单）。
//
// 返回的角色可直接交给 role.Registry.Register 注册（ID 见 RuntimeRoleID）。
func (s BotSpec) RoleFor(base *types.RoleDefinition, catalog ToolCatalog) (*types.RoleDefinition, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}

	if !s.IsCustomPost() {
		if base == nil {
			return nil, fmt.Errorf("bot %s: builtin post role %q not found", s.ID, s.RoleID)
		}
		out := *base // 值拷贝，避免改到注册表里的原件
		out.ID = s.RuntimeRoleID()
		out.Name = s.Name
		out.SystemPrompt = appendPersona(base.SystemPrompt, s.Persona)
		// Tools 刻意不动：权限只认基础角色，Bot 不得扩权。
		out.CanBeCalled = true
		out.Parents = withRouterParent(base.Parents)
		// Type 必须是 domain（2026-12-02 定稿，取代 A1 的 dynamic）。
		//
		// 为什么是 domain 而不是 dynamic：Bot 的定义是「执行某一部分的 Worker」，
		// 它在架构里的位置是 Router 的下级、叶子助手（scout/light）的上级。
		// dynamic 是「不可再派发」的语义，而 domain 才是「能承接一整块、必要时
		// 自己再拆」的语义。两者都能过 Register（它只收 dynamic/domain），
		// 但只有 domain 让 CanCall 与 IsDomainRole 的判定符合这个位置。
		//
		// 前提：Router 必须是 **Meta** 类型。CanCall 规则 3 要求「目标为 domain 时
		// 调用方必须是 meta」——Domain→Domain 一律拒绝（这是内核防同级混乱的硬规则）。
		// 所以 roles.yaml 里 bot_router 的 type 是 meta，不是 fixed/domain。
		out.Type = enums.RoleTypeDomain
		return &out, nil
	}

	// 自定义岗位：与内置岗位同为 domain —— 用户在 UI 里自建的是一个"人"，
	// 不是一把工具；它承接的是完整的一块活，语义与内置 Bot 一致。
	// 权限边界不靠类型划，靠工具面（custom_post.Tools 逐个过目录校验）。
	if catalog == nil {
		return nil, fmt.Errorf("bot %s: tool catalog is required for custom post", s.ID)
	}
	missing := make([]string, 0, len(s.CustomPost.Tools))
	for _, name := range s.CustomPost.Tools {
		if !catalog.HasTool(name) {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("bot %s: custom post references unknown tools: %s",
			s.ID, strings.Join(missing, ", "))
	}

	return &types.RoleDefinition{
		ID:           s.RuntimeRoleID(),
		Name:         s.Name,
		Type:         enums.RoleTypeDomain,
		Description:  s.CustomPost.Title,
		SystemPrompt: appendPersona(customPostPrompt(s.CustomPost), s.Persona),
		Tools:        append([]string(nil), s.CustomPost.Tools...),
		Skills:       append([]string(nil), s.Skills...),
		CanBeCalled:  true,
		Parents:      withRouterParent(nil),
	}, nil
}

// RouterRoleID 总管的角色 ID。与 superagent.RouterRoleID 同值——这里不能 import
// superagent（bot 是中立层，superagent 反过来依赖 bot），所以各写一份常量，
// 由 bootstrap 的装配期测试锁住两边一致。
const RouterRoleID = "bot_router"

// withRouterParent 在父级白名单里补上总管，保持其余父级与顺序不变。
//
// 为什么必须补：基础角色（侦察员、速修手等）声明的是 parents: [meta, domain]，
// 里面没有总管。role.Registry.CanCall 的第 4 条规则是「目标 Parents 非空时，
// 调用方必须在其中」——照抄基础角色的 Parents 会让总管的派工在权限门上被拒，
// 而报错文案是「cannot be called by」，很容易误判成工具面问题。
//
// 幂等：已有就不重复追加（RoleFor 可能被反复调用）。
// 保持原顺序并在尾部追加，让日志里的父级列表稳定可读。
func withRouterParent(parents []string) []string {
	if slices.Contains(parents, RouterRoleID) {
		return append([]string(nil), parents...)
	}
	out := make([]string, 0, len(parents)+1)
	out = append(out, parents...)
	out = append(out, RouterRoleID)
	return out
}

// appendPersona 把人设拼到系统提示词尾部。人设为空时原样返回（不产生多余空行）。
func appendPersona(systemPrompt, persona string) string {
	persona = strings.TrimSpace(persona)
	if persona == "" {
		return systemPrompt
	}
	base := strings.TrimRight(systemPrompt, "\n")
	if base == "" {
		return "## 人设\n" + persona
	}
	return base + "\n\n## 人设\n" + persona
}

// customPostPrompt 把自定义岗位的职责说明变成系统提示词主体。
func customPostPrompt(p *CustomPost) string {
	title := strings.TrimSpace(p.Title)
	prompt := strings.TrimSpace(p.Prompt)
	if prompt == "" {
		return "你是「" + title + "」。"
	}
	return "你是「" + title + "」。\n\n" + prompt
}
