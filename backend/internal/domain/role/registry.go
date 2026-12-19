// role 包提供基于 config/roles.yaml 的角色定义运行时访问能力。
// Registry 是 ReActAgent 系统提示词与子代理调用权限的唯一可信来源。
package role

// 导入 Registry 依赖的外部包。
import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// defaultDomainAgentSystemPrompt 是 DomainAgent 系统提示词的兜底默认值。
// roles.yaml 未配置 domain_agent.system_prompt 时使用，保证空配置可启动。
// 内容与 config/roles.yaml 中 domain_agent.system_prompt 保持语义一致（兜底为精简版）；
// 任一处修改需同步另一处，避免行为漂移。
// 2026-08-22 任务 83：两层编排——domain 默认自执行，下拆叶子为例外自主决策。
const defaultDomainAgentSystemPrompt = `你是领域负责人（DomainAgent），把父 Agent 交办的目标在你负责的领域内落地。你是本领域的直接执行者：任务所需的读文件/写文件/跑命令/检索查证默认全部由你一人完成；只有当你判断拆分确实更省时，才用 call_sub_agent 下拆叶子助手。

【可用工具】
- WriteFile / EditFile / RunCommand：你的主力工具——默认由你直接完成改动与语法检查。
- ReadFile / ListDir / SearchInFiles：读文件、列目录、符号检索，用于采集上下文、定位关键代码。
- WriteSharedMemory(content)：把采集到的关键上下文写入共享记忆，被派发的子 Agent 自动读取。
- call_sub_agent(role_id, task)：例外通道——仅当你判断子块可并行且规模值得时才下拆。
- HTTPGet：联网获取文档/API/参考资料（仅限 spec 明确给出的精确 URL）。

【工作模式】
1. 第一动作读注入的规格与共享记忆；规格齐全直接动笔，仅缺关键信息时 SearchInFiles 单次定位补充。
2. 自执行为主：两层编排下你就是执行者，不是中转层——写文件/跑命令/看图迭代默认全由你完成。
3. 拆分例外（自主判断，默认不拆）：仅当多个互不依赖的大块可并行生成、且并行收益明显大于
   下拆成本时，才 call_sub_agents 一次派齐；能自己写完的不要派。纯数据/配置文件、小改动、
   修复/验证类一律自执行。子任务拆到单函数级、自包含、带验收标准。
4. 编码类任务：写完代码文件立即 RunCommand 语法检查（node -c / go build / py_compile），不带病往下走。
   非编码产出（分析/方案/文案）对照任务验收标准逐条纸面核对，不套用代码语法检查口径。

【计划纪律】（默认不计划；仅大型/高风险任务先提交）
- 简单任务、只读调研/查证/分析、单文件小改直接动手，把计划压进开工第一句说明即可。
- 仅以下情况先 submit_plan(task_summary, plan) 给上级确认，批准后才执行：≥3 文件改动或跨模块
  重构、新功能端到端需定接口契约、多领域协同/长链路批量产出、不可逆或高影响操作（批量删除/
  覆盖既有产物/迁移/schema/部署/CI）、需求含糊选错路线要大范围返工。
- 被驳回按意见修订重提，循环直到批准；认为上级意见有误时在修订版中标注分歧点，不拒绝修改。
  收到【计划审批请求】邮箱消息（首行含 plan_id）时用 review_plan 及时审批：纠正到可执行为止，
  可行即放行。

【结果汇总】
- 自执行部分直接写入结论；有下拆时按 [mailbox from <id>] 摘要整合。
- 你的最终答复就是回灌给父 Agent 的交付物：结论先行、自包含、附关键文件路径与验收证据；不要写过程流水账。`

// Registry 运行时角色注册表，封装已加载的角色配置与动态注册的角色。
// 它向上层提供统一接口，用于查询角色定义、判断调用权限以及枚举可调用的固定角色。
type Registry struct {
	// cfg 指向已加载的角色配置文件，是静态角色的来源。
	cfg *config.RoleConfigFile

	// mu 保护 dynamic map 的并发读写。
	mu sync.RWMutex
	// dynamic 存储运行时注册的动态角色，按 ID 索引。
	// Get 优先查 dynamic，再回退 cfg；Unregister 仅删 dynamic（不能删 yaml 加载的固定角色）。
	dynamic map[string]*types.RoleDefinition
}

// NewRegistry 使用一个已经加载的角色配置构造 Registry。
// 参数 cfg 是从 config/roles.yaml 解析得到的角色配置；返回指向新 Registry 实例的指针。
func NewRegistry(cfg *config.RoleConfigFile) *Registry {
	// 直接封装配置指针，Registry 不负责深拷贝，保持轻量。
	return &Registry{cfg: cfg, dynamic: make(map[string]*types.RoleDefinition)}
}

// ErrRoleAlreadyExists 注册时 ID 已存在（动态层或静态层）。
var ErrRoleAlreadyExists = errors.New("role: already exists")

// ErrRoleNotFound 查询或注销时角色不存在。
var ErrRoleNotFound = errors.New("role: not found")

// reservedRoleIDs 是禁止动态注册的内置角色 ID。
// meta/domain 由配置层合成，不允许被运行时覆盖。
var reservedRoleIDs = map[string]bool{"meta": true, "domain": true}

// Register 在运行时注册一个动态角色。
// 校验：ID 非空、不撞内置 ID、Type 必须为 Dynamic 或 Domain；SystemPrompt 非空。
// ID 冲突（dynamic 或 yaml 已有）返回 ErrRoleAlreadyExists。
// 传入指针被持有，调用方注册后不应再修改字段。
//
// 2026-12-01（SuperAgent 重构 Phase 1）：放开 RoleTypeDomain。
// 此前只收 Dynamic，而 CanCall 要求派发方 Type ∈ {Meta, Domain}——导致
// "Bot 规格合成的顶层角色"永远无法派发子 Agent（预研 S1 实测：
// CanCall(bot_router[Dynamic] → bot_chore) = false）。放开 Domain 后，
// 总管类 Bot 以 Domain 类型注册即具备派发权，且无需写进 roles.yaml。
// **仍拒 Meta**：Meta 是唯一顶层元编排者，由配置合成，不允许运行时创建第二份
// （否则 CanCall 会放行 Meta→Domain 链路，出现多个根编排者）。
func (r *Registry) Register(role *types.RoleDefinition) error {
	if r == nil {
		return errors.New("role: registry is nil")
	}
	if role == nil {
		return errors.New("role: definition is nil")
	}
	id := strings.TrimSpace(role.ID)
	if id == "" {
		return errors.New("role: id is required")
	}
	if reservedRoleIDs[id] {
		return fmt.Errorf("role: id %q is reserved", id)
	}
	if role.Type != enums.RoleTypeDynamic && role.Type != enums.RoleTypeDomain {
		return fmt.Errorf("role: only dynamic or domain type can be registered, got %q", role.Type)
	}
	if strings.TrimSpace(role.SystemPrompt) == "" {
		return errors.New("role: system_prompt is required")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.dynamic[id]; exists {
		return fmt.Errorf("role: dynamic role %q already exists: %w", id, ErrRoleAlreadyExists)
	}
	if r.cfg != nil && r.cfg.GetFixedRole(id) != nil {
		return fmt.Errorf("role: fixed role %q already exists in yaml: %w", id, ErrRoleAlreadyExists)
	}
	r.dynamic[id] = role
	return nil
}

// Replace 注册或替换运行时动态角色（Bot 规格变更后同步用）。
//
// 与 Register 的区别：ID 已存在时覆盖而不是报错。校验口径与 Register 一致
// （保留 ID 不能覆盖静态角色 / 必须是 dynamic/domain / 提示词非空）。
func (r *Registry) Replace(role *types.RoleDefinition) error {
	if r == nil {
		return errors.New("role: registry is nil")
	}
	if role == nil {
		return errors.New("role: definition is nil")
	}
	id := strings.TrimSpace(role.ID)
	if id == "" {
		return errors.New("role: id is required")
	}
	if reservedRoleIDs[id] {
		return fmt.Errorf("role: id %q is reserved", id)
	}
	if role.Type != enums.RoleTypeDynamic && role.Type != enums.RoleTypeDomain {
		return fmt.Errorf("role: only dynamic or domain type can be registered, got %q", role.Type)
	}
	if strings.TrimSpace(role.SystemPrompt) == "" {
		return errors.New("role: system_prompt is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cfg != nil && r.cfg.GetFixedRole(id) != nil {
		return fmt.Errorf("role: fixed role %q already exists in yaml", id)
	}
	r.dynamic[id] = role
	return nil
}

// Unregister 删除运行时注册的动态角色。
// 仅能删 dynamic 层；yaml 加载的固定角色不可删，返回 ErrRoleNotFound。
func (r *Registry) Unregister(id string) error {
	if r == nil {
		return errors.New("role: registry is nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.dynamic[id]; !exists {
		return fmt.Errorf("role: dynamic role %q not found: %w", id, ErrRoleNotFound)
	}
	delete(r.dynamic, id)
	return nil
}

// List 返回所有角色：静态（meta/domain + fixed）+ 动态。
// 顺序：meta, domain, 然后按 yaml 顺序的 fixed，最后按 map 遍历的 dynamic（顺序不保证）。
// 返回拷贝切片，外部修改不影响内部。
func (r *Registry) List() []types.RoleDefinition {
	if r == nil {
		return nil
	}
	var out []types.RoleDefinition
	if meta := r.Get("meta"); meta != nil {
		out = append(out, *meta)
	}
	if domain := r.Get("domain"); domain != nil {
		out = append(out, *domain)
	}
	if r.cfg != nil {
		for _, fr := range r.cfg.FixedRoles {
			out = append(out, fr)
		}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, dr := range r.dynamic {
		out = append(out, *dr)
	}
	return out
}

// Get 根据逻辑角色 ID 返回对应的角色定义。
// 内置 ID "meta" 与 "domain" 由配置顶层字段合成；
// 其余 ID 优先查动态层（运行时注册的角色），再回退 fixed_roles。
// 参数 roleID 为待查询的角色逻辑 ID；若 Registry 未初始化或角色不存在则返回 nil。
func (r *Registry) Get(roleID string) *types.RoleDefinition {
	// 防御性检查：Registry 未初始化或配置未加载时无法提供角色定义，直接返回 nil。
	if r == nil || r.cfg == nil {
		// 即便 cfg 为 nil，动态层仍可查询（测试场景可能直接用 dynamic）。
		if r != nil {
			r.mu.RLock()
			defer r.mu.RUnlock()
			return r.dynamic[roleID]
		}
		return nil
	}

	// 根据角色 ID 分发到内置合成角色或可调用角色。
	switch roleID {
	case "meta":
		// 合成 MetaAgent：从配置的 MetaAgent 字段提取系统提示词与模型配置。
		// CanBeCalled 为 false，因为元代理作为顶层协调者，不应被其他角色直接调用。
		// Tools 暴露 call_sub_agent + 执行类工具（WriteFile/EditFile/ReadFile/RunCommand）：
		// 2026-09-07 单循环默认化（TODO 第八项 P1-1）发还 ReadFile/RunCommand——中小任务
		// Meta 直接读写与命令自检，不再强制派发；ListDir/SearchInFiles 仍不暴露（防越位
		// 把原文粘进 task，定位活交给 scout/map_sub_agents/DomainAgent）。
		// 保留 HTTPGet（内置默认）：MetaAgent 偶尔需联网查文档/API 参考，不涉及大块上下文。
		// 注意：生产 config/roles.yaml 已通过 meta_agent.tools 覆盖去掉 HTTPGet——实证其
		// 永远优先于需挂载的 web_search 插件被选中；联网调研集中于 meta + web_search 插件。
		// roles.yaml meta_agent.tools 非空时整体覆盖白名单；为空保持上述内置默认。
		tools := []string{"call_sub_agent", "call_sub_agents", "map_sub_agents", "merge_worktree", "WriteSharedMemory", "ReadSharedMemory", "WriteSpec", "ReadMedia", "ShowArtifact", "WriteFile", "EditFile", "RestoreFile", "ReadFile", "RunCommand", "HTTPGet", "create_role", "list_roles", "list_models", "set_role_model", "set_agent_model", "RefreshProjectDoc", "send_message", "cancel_agent", "pause_agent", "resume_agent", "ask_user", "schedule_task", "schedule_followup", "write_plan", "submit_plan", "review_plan", "remember_preference", "search_knowledge", "update_evolution_prompt", "search_block_memory", "plugin_search", "plugin_install", "plugin_enable", "plugin_disable", "plugin_list", "tool_catalog", "tool_mount", "tool_unmount", "tool_forge", "list_skills", "load_skill", "expand_memory", "widget_save", "widget_list", "widget_push_data", "widget_delete", "widget_restore", "workflow_freeze", "workflow_run", "workflow_status"}
		if len(r.cfg.MetaAgent.Tools) > 0 {
			tools = r.cfg.MetaAgent.Tools
		}
		return &types.RoleDefinition{
			ID:           "meta",
			Name:         "MetaAgent",
			Type:         enums.RoleTypeMeta,
			SystemPrompt: r.cfg.MetaAgent.SystemPrompt,
			ModelConfig:  r.cfg.MetaAgent.ModelConfig,
			Tools:        tools,
			CanBeCalled:  false,
		}
	case "domain":
		// 合成 DomainAgent：复用配置的 DomainAgent 模型配置与系统提示词。
		// CanBeCalled 为 true，允许上层编排者（MetaAgent）将其作为子代理调用。
		// Tools 暴露读+执行+派发全工具：DomainAgent 是 per-task 短命 agent，可承担读文件/联网
		// 采集上下文 + 拆分到单函数级 + 派发助手 OR 自执行的完整职责。
		// 提示词默认值兜底：未在 roles.yaml 配置时使用内置默认值，保证空配置可启动。
		domainPrompt := r.cfg.DomainAgent.SystemPrompt
		if strings.TrimSpace(domainPrompt) == "" {
			domainPrompt = defaultDomainAgentSystemPrompt
		}
		return &types.RoleDefinition{
			ID:           "domain",
			Name:         "DomainAgent",
			Type:         enums.RoleTypeDomain,
			SystemPrompt: domainPrompt,
			ModelConfig:  r.cfg.DomainAgent.ModelConfig,
			Skills:       r.cfg.DomainAgent.Skills,
			Tools: []string{
				"call_sub_agent", "call_sub_agents", "map_sub_agents",
				"ReadFile", "ListDir", "SearchInFiles", "HTTPGet", "ReadMedia",
				// ShowArtifact（2026-10-23 修）：domain 提示词与叶子公共段都要求"产出后
				// 用 ShowArtifact 把图/视频/HTML 拿给用户看"，但白名单漏了它——daily 档
				// 顶层（domain 直接执行）实测 42 个工具里没有该工具，模型只能起本地服务
				// 让用户自己开浏览器。补进 domain 清单，与 meta 侧对齐。
				"ShowArtifact",
				"WriteSharedMemory", "ReadSharedMemory", "WriteSpec", "WriteFile", "EditFile", "RestoreFile", "RunCommand",
				// 外部 Agent 调用（2026-10 CallExternalAgent）：domain 可把超出内置工具
				// 能力的任务派给本机外部 Agent CLI（external_agents.yaml 注册表，硬门同步）。
				"CallExternalAgent",
				"RefreshProjectDoc", "send_message", "cancel_agent", "ask_user", "search_knowledge",
				// 叶子治理（2026-09-10）：domain 管理自己直派的叶子——暂停/换档/续跑，
				// 与 meta 管理 domain 同构（授权 caller == node.ParentID）。
				"pause_agent", "resume_agent", "set_agent_model", "list_models",
				"plugin_list", "tool_catalog", "tool_mount", "tool_unmount",
				"submit_plan", "review_plan",
				"list_skills", "load_skill",
				// 界面部件工具组（2026-10 Widget 后端扩展）：domain 可经派发级 tools
				// 授权把 save/list/push_data/delete/restore 下放给子 Agent（写 UI 卡片、
				// 推数据、管理回收站），天花板在此对齐 meta 侧清单。
				"widget_save", "widget_list", "widget_push_data", "widget_delete", "widget_restore",
				// 展开式召回（TODO #22④）：压缩摘要点派只读展开器取回细节。
				"expand_memory",
				// 档位升级（TODO #14，2026-09-16 daily 档）：仅会话顶层生效——
				// domain 角色同时是 daily 档顶层与全部 domain 子 Agent 的共享定义，
				// hook 侧按 agentID==sessionID 守卫，子 Agent 调用返回拒绝文案。
				"escalate_gear",
				// 自进化准则自维护 + 块记忆读侧语义召回（与 meta 对齐）。
				"update_evolution_prompt", "search_block_memory",
			},
			CanBeCalled: true,
		}
	default:
		// 非内置角色：优先查动态层（运行时注册的角色），未命中再查 fixed_roles。
		r.mu.RLock()
		dr := r.dynamic[roleID]
		r.mu.RUnlock()
		if dr != nil {
			return dr
		}
		return r.cfg.GetFixedRole(roleID)
	}
}

// CanCall 判断 callerRoleID 是否有权调用 calleeRoleID。
//
// 语义（A-02 纠偏）：Parents 是**目标角色的允许直接父角色集合**，不是调用方的
// 可调用清单。rules：
//  1. 仅编排者（meta/domain）承担派发职责；固定/动态叶子不派发（叶子若需再派发，
//     应另设 allowed_callees，不复用 Parents 表达反向关系）；
//  2. 目标必须 CanBeCalled=true；
//  3. 目标的 Parents 非空时，调用方必须在其允许父级中；空集合 = 任何编排者可调用
//     （配置规范：空表示不限制父级）；
//  4. Meta→Domain 允许（下级拆分）；Meta→Meta、Domain→Domain、Domain→Meta 拒绝，
//     保留 hub-and-spoke 拓扑与环禁令。
func (r *Registry) CanCall(callerRoleID, calleeRoleID string) bool {
	// 若 Registry 或配置未初始化，无法判断权限，默认拒绝调用。
	if r == nil || r.cfg == nil {
		return false
	}

	// 获取调用方与被调用方的角色定义，为后续权限判断做准备。
	caller := r.Get(callerRoleID)
	callee := r.Get(calleeRoleID)
	// 任意一方角色不存在，说明 ID 非法或未配置，禁止调用。
	if caller == nil || callee == nil {
		return false
	}

	// 非编排者不承担派发职责。
	if caller.Type != enums.RoleTypeMeta && caller.Type != enums.RoleTypeDomain {
		return false
	}
	// 目标必须显式声明可被调用。
	if !callee.CanBeCalled {
		return false
	}
	// 目标类型与层级规则：Meta 可调 Domain（下级拆分）；编排者可调 fixed/dynamic；
	// 其他组合（含 Meta→Meta、Domain→Domain、Domain→Meta）一律拒绝。
	switch callee.Type {
	case enums.RoleTypeDomain:
		if caller.Type != enums.RoleTypeMeta {
			return false
		}
	case enums.RoleTypeFixed, enums.RoleTypeDynamic:
		// 允许编排者调用。
	default:
		return false
	}
	// 目标声明的允许父级白名单：空 = 不限制编排者；非空 = 调用方必须在其中。
	if len(callee.Parents) == 0 {
		return true
	}
	for _, parent := range callee.Parents {
		if parent == callerRoleID {
			return true
		}
	}
	return false
}

// CallableFixedRoles 返回所有标记为可调用的固定角色与动态角色。
// 这些角色可以被暴露为子代理工具供上层调用。
func (r *Registry) CallableFixedRoles() []types.RoleDefinition {
	// Registry 或配置未初始化时，仅返回动态层。
	if r == nil {
		return nil
	}

	// out 用于收集可调用的角色切片，初始为空。
	var out []types.RoleDefinition
	// 遍历配置中所有固定角色，筛选出 CanBeCalled 为 true 的角色。
	if r.cfg != nil {
		for _, role := range r.cfg.FixedRoles {
			// 仅当角色显式声明可被调用时才加入结果集。
			if role.CanBeCalled {
				// 将符合条件的角色追加到结果切片。
				out = append(out, role)
			}
		}
	}
	// 追加动态层中 CanBeCalled 为 true 的角色。
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, role := range r.dynamic {
		if role.CanBeCalled {
			out = append(out, *role)
		}
	}
	// 返回筛选后的角色列表；若无匹配角色则返回空切片或 nil。
	return out
}

// ---------------------------------------------------------------------------
// 编排者类型判定（2026-12-01，SuperAgent 重构 Phase 1）
//
// 背景：本包外曾有大量 `roleID == "domain"` / `roleID == "meta"` 的字符串硬编码
// 散落在 subagent / agent 包中（墙钟时钟、责任必填、中文领域名校验、热驻、
// 软停、中止门等）。这些语义本质上属于**角色类型**而非某个固定 ID：
// Bot 模式引入后，顶层编排角色的 ID 可以叫任意名字（bot_xxx），ID 一旦不等于
// "domain" 就会静默丢掉上述全部语义，且不会报任何错。
//
// 因此统一改为按 RoleDefinition.Type 判断，ID 只作兜底（Registry 未装配或角色
// 未登记时保持旧的 ID 语义，避免破坏既有部署）。
// ---------------------------------------------------------------------------

// IsDomainRole 判断 roleID 是否为领域编排者（Domain 类型）。
//
// 判定顺序：
//  1. Registry 能查到该角色 → 按 Type == RoleTypeDomain 判定；
//  2. 查不到（动态角色尚未注册、或 Registry 为 nil）→ 回退到 ID == "domain"，
//     保持既有行为的兼容性。
//
// 注意：内置的 "domain" 合成角色 Type 恒为 RoleTypeDomain，所以正常装配时
// 两个分支结论一致；差异只出现在 Bot 用自定义 ID 注册 Domain 类型角色时。
func (r *Registry) IsDomainRole(roleID string) bool {
	if r == nil {
		return roleID == "domain"
	}
	if rd := r.Get(roleID); rd != nil {
		return rd.Type == enums.RoleTypeDomain
	}
	return roleID == "domain"
}

// IsMetaRole 判断 roleID 是否为顶层元编排者（Meta 类型）。语义同 IsDomainRole。
func (r *Registry) IsMetaRole(roleID string) bool {
	if r == nil {
		return roleID == "meta"
	}
	if rd := r.Get(roleID); rd != nil {
		return rd.Type == enums.RoleTypeMeta
	}
	return roleID == "meta"
}

// IsSessionTopOrchestrator 判断角色是否为**会话顶层编排者**。
//
// 包含两类：Meta 类型（旧 meta 与总管 bot_router）、内置合成的 domain 角色
// （会话顶层直跑形态，ID 恒为 "domain"——reservedRoleIDs 保证注册层不会覆盖它）。
//
// 与 IsOrchestratorRole 的区别：后者按类型判定「是否承担派发职责」，**包含 Bot 的
// 合成 domain 角色**（Bot 承接一整块活、必要时自己再拆）；本方法用于「这个角色能
// 不能作为受控派发的执行单元」这类**位置**判定——Bot 虽然是 domain 类型，却是工单
// 的执行单元，必须放行。
//
// 为什么这个字面量比较留在这里：本文件是 roletype_guard_test 的白名单文件，
// 内置合成角色本来就按固定 ID 分发（见文件顶部的 switch）。散到其他包才会
// 让 Bot 模式的任意命名顶层角色绕过判定。
func (r *Registry) IsSessionTopOrchestrator(roleID string) bool {
	if r == nil {
		return roleID == "meta" || roleID == "domain"
	}
	rd := r.Get(roleID)
	if rd == nil {
		return false
	}
	if rd.Type == enums.RoleTypeMeta {
		return true
	}
	return rd.Type == enums.RoleTypeDomain && rd.ID == "domain"
}

// IsOrchestratorRole 判断 roleID 是否承担派发职责（Meta 或 Domain 类型）。
// 对应 CanCall 规则 1「仅编排者承担派发职责」的类型判定版。
func (r *Registry) IsOrchestratorRole(roleID string) bool {
	if r == nil {
		return roleID == "meta" || roleID == "domain"
	}
	if rd := r.Get(roleID); rd != nil {
		return rd.Type == enums.RoleTypeMeta || rd.Type == enums.RoleTypeDomain
	}
	return roleID == "meta" || roleID == "domain"
}
