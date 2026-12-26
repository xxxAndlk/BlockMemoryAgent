package model

// 本文件定义 ModelFactory：按角色缓存 LLMClient 实例，
// 提供 LLMClient/TemperatureAware 接口，
// 同时暴露底层 blades.ModelProvider 供工具循环路径使用。

import (
	"context" // 上下文传递
	"errors"  // 删除模型的哨兵错误
	"fmt"     // 错误格式化
	"log"     // 启动期模型解析报告（LogStartupResolution）
	"sort"    // 实例覆盖清单排序（展示稳定）
	"strings" // 失败角色列表拼接
	"sync"    // 读写锁，保护 models 缓存
	"time"    // 探测超时

	"github.com/blockmemory/agent/backend/internal/logger" // logger 提供 ctx 携带的会话级日志器（轻量调用写 session_logs）
	"github.com/blockmemory/agent/backend/pkg/config"      // RoleConfigFile 角色配置
	"github.com/blockmemory/agent/backend/pkg/types"       // AgentModelConfig 类型
	"github.com/go-kratos/blades"                          // blades.ModelProvider 类型引用
)

// LLMClient 大模型客户端接口（与 graph 包兼容）。
// 设计意图：解耦 graph 层与具体 provider 实现，便于测试与替换。
type LLMClient interface {
	// Generate 执行单轮文本生成。
	Generate(ctx context.Context, prompt string) (string, error)
}

// TemperatureAware 可选接口：支持 per-call temperature 覆盖。
// BladesClient 实现此接口。
type TemperatureAware interface {
	// GenerateWithOptions 按指定温度生成文本。
	GenerateWithOptions(ctx context.Context, prompt string, temperature float64) (string, error)
}

// UsageAware 可选接口：返回 token 用量的生成调用。
// BladesClient 实现此接口；仅需要真实 token 计量的路径（blades 工具循环的 mock 退化路径）使用。
// 设计意图（P0-4）：不破坏 LLMClient.Generate 的两返回值签名，需要用量的调用方类型断言到本接口。
type UsageAware interface {
	// GenerateWithUsage 执行生成并返回 token 用量。
	GenerateWithUsage(ctx context.Context, prompt string) (text string, usage blades.TokenUsage, err error)
}

// GenerateWithTemperature 工具函数：若客户端实现 TemperatureAware
// 则用 per-call 温度，否则退回到 Generate。
//
// 设计意图：让调用方无需关心底层是否支持温度覆盖，统一入口。
// 参数：
//   - ctx: 上下文
//   - c: LLMClient 实例
//   - prompt: 提示词
//   - temperature: 期望温度
//
// 返回：
//   - string: 模型回复
//   - error: 调用错误
//
// 并发安全：无共享状态。
func GenerateWithTemperature(ctx context.Context, c LLMClient, prompt string, temperature float64) (string, error) {
	// 类型断言：判断是否支持温度覆盖
	if t, ok := c.(TemperatureAware); ok {
		// 支持则按指定温度调用
		return t.GenerateWithOptions(ctx, prompt, temperature)
	}
	// 不支持则忽略温度，走默认 Generate
	return c.Generate(ctx, prompt)
}

// cachedClient 缓存条目：客户端 + 构造时使用的生效配置。
// cfg 用于热更新比对：models.json 变更后重算生效配置，变化才失效重建。
// roleID/thinkingOverride 记录构造来源：会话级思考强度覆盖走组合缓存键
// （roleID+thinkingCacheKeySep+thinking），热更新比对时按 roleID 重算再套 override，
// 避免组合键无法反解角色。
type cachedClient struct {
	client           LLMClient
	cfg              types.AgentModelConfig
	roleID           string
	thinkingOverride string
}

// thinkingCacheKeySep 组合缓存键分隔符（不可出现在 roleID/thinking 字面量中）。
const thinkingCacheKeySep = "\x1f"

// agentOverride 实例级模型覆盖条目：只活在本进程内存，实例终结即回收，永不落盘。
type agentOverride struct {
	roleID  string                 // 设置时的角色 ID（展示/审计用）
	modelID string                 // 注册表条目 ID
	cfg     types.AgentModelConfig // 构造客户端时使用的生效配置
	client  LLMClient              // 覆盖专用客户端（不参与角色缓存）
}

// AgentOverrideInfo 实例级覆盖摘要（展示用，不含 api_key）。
type AgentOverrideInfo struct {
	AgentID  string // 被覆盖的 Agent 实例 ID
	RoleID   string // 设置时的角色 ID
	ModelID  string // 注册表条目 ID
	Model    string // 生效模型名
	Thinking string // 生效思考档位
}

// ModelRegistry 是 ModelFactory 需要的注册表能力（文件 RegistryStore 或数据库
// ModelRegistryStore 都实现）。抽成接口后，持久化后端可以替换而不改工厂。
type ModelRegistry interface {
	Models() []types.ModelEntry
	ModelByID(id string) (types.ModelEntry, bool)
	Binding(roleID string) (config.RoleBinding, bool)
	Bindings() map[string]config.RoleBinding
	SetBinding(roleID, modelID, thinking string) error
	SetBindingWithFallback(roleID, modelID, thinking string, fallback []string) error
	Add(entry types.ModelEntry) error
	Update(entry types.ModelEntry) error
	Delete(id string) error
	MaybeReload() (bool, error)
}

// ErrModelNotFound 删除/查找模型条目不存在（HTTP 层映射 404）。
var ErrModelNotFound = errors.New("model not found")

// ErrLastModel 删除后模型注册表将为空，拒绝删除（HTTP 层映射 409）。
// 这是“至少保留一个可用模型”的硬底线，不是角色引用。
var ErrLastModel = errors.New("不能删除最后一个模型：删除后没有可用模型，请先新增替代模型")

// ModelInUseError 模型仍被实例覆盖等硬引用占用，拒绝删除。
// Users 是人类可读的引用来源（实例覆盖），HTTP 层把它作为 409 的 used_by 返回。
// 角色绑定/Bot model_id 都是软引用，由 DeleteModel 自动解除。
type ModelInUseError struct {
	ID    string
	Users []string
}

func (e *ModelInUseError) Error() string {
	if e == nil {
		return "model in use"
	}
	return fmt.Sprintf("模型 %q 正在被使用，不能删除：%s", e.ID, strings.Join(e.Users, "、"))
}

// ModelFactory 模型工厂，按角色缓存模型实例。
// 设计意图：避免重复构造 provider（连接池/鉴权开销），按角色复用。
type ModelFactory struct {
	mu             sync.RWMutex                      // 读写锁保护 models 并发访问
	models         map[string]cachedClient           // key: roleDefID or "meta" or "domain"
	cfg            *config.RoleConfigFile            // 角色配置，用于解析每个角色的 ModelConfig（只读，运行期不修改）
	dynMu          sync.RWMutex                      // 独立锁保护 dynamicConfigs（resolveConfig 会在 f.mu 写锁内被调用，不可重入）
	dynamicConfigs map[string]types.AgentModelConfig // 运行时动态角色的模型配置（P3-4）

	// registry 模型注册表（数据库或 models.json 文件）：连接参数来源 + 角色绑定 +
	// 热更新。bootstrap 启动期注入；nil 时走纯内联配置（测试桩场景）。
	registry ModelRegistry
	// usageHook 可选：宿主补充模型引用来源（典型是 Bot 名册里未启用的 Bot）。
	// DeleteModel 在没有该钩子时只能看到已注册动态角色，会漏掉禁用中的 Bot。
	usageHook func(modelID string) []string
	// switchMu 串行化 SwitchModel（TUI 与 server 双入口共享同进程工厂）。
	switchMu sync.Mutex
	// detachHook 删除模型前清理“软引用”的钩子（典型是 Bot 的 model_id）。
	// 返回被解除的引用标签用于日志；返回 error 时中止删除，避免留下悬空引用。
	// 角色主模型/实例覆盖仍是硬引用，不会走这里。
	detachHook func(modelID string) ([]string, error)

	// probeHook 切换前的连通性探测钩子；nil 用默认实现（MaxTokens=1 临时客户端
	// + probeLLM，60s 超时）。测试注入 fake 以免真实网络调用。
	probeHook func(ctx context.Context, cfg types.AgentModelConfig) error
	// entryProbeHook 模型配置页"测试连接"的钩子；nil 用真实客户端单次 Generate。
	// 与 probeHook 分开：切换/启动保持 retry 语义，测试按钮要快速返回单次结果。
	entryProbeHook func(ctx context.Context, cfg types.AgentModelConfig) error

	// agentOvMu / agentOverrides：实例级模型覆盖（key: agentID）。独立于角色缓存 models——
	// role_bindings 变更 / invalidateChangedClients / checkRegistryReload 均不触碰覆盖
	// （角色换绑定不影响已覆盖实例）；反向亦隔离（覆盖不改同角色其他实例）。
	agentOvMu      sync.RWMutex
	agentOverrides map[string]agentOverride

	// smartOnce / sm：Bot 智能选模型与故障自动切换健康冷却状态（见 smart_routing.go）。
	smartOnce sync.Once
	sm        *modelSmartState
}

// NewModelFactory 创建模型工厂。
//
// 参数：
//   - cfg: 角色配置文件（meta/domain/fixed_roles）
//
// 返回：
//   - *ModelFactory: 工厂实例（models 缓存为空，按需填充）
//
// 副作用：无（不做网络请求）。
// 并发安全：返回实例可被多协程共享调用。
func NewModelFactory(cfg *config.RoleConfigFile) *ModelFactory {
	// 初始化工厂，创建空缓存与动态配置 map
	return &ModelFactory{
		models:         make(map[string]cachedClient), // 初始化空缓存
		cfg:            cfg,
		dynamicConfigs: make(map[string]types.AgentModelConfig), // 动态角色模型配置
		agentOverrides: make(map[string]agentOverride),          // 实例级覆盖（默认空）
	}
}

// GetModel 获取指定角色的 LLMClient（带缓存）。
//
// 职责：先查缓存（读锁），未命中再构造（写锁 + 双重检查）。
// 参数：
//   - ctx: 上下文（透传给 NewBladesClient）
//   - roleDefID: 角色ID（"meta"/"domain"/固定角色ID/动态角色ID）
//
// 返回：
//   - LLMClient: 该角色的客户端
//   - error: provider 构造失败（含 API Key 缺失）
//
// 副作用：首次调用会构造并缓存客户端。
// 并发安全：读写锁 + 双重检查，保证同角色只构造一次。
func (f *ModelFactory) GetModel(ctx context.Context, roleDefID string) (LLMClient, error) {
	return f.getModel(ctx, roleDefID, "")
}

// getModel GetModel 的内部实现，附加会话级思考强度覆盖（thinking 非空时生效）。
// 覆盖客户端按 roleID+thinking 组合键独立缓存（同角色不同档位多份客户端）；
// thinking 为空时键即 roleID，与旧行为完全一致。
func (f *ModelFactory) getModel(ctx context.Context, roleDefID, thinking string) (LLMClient, error) {
	// 热更新检查：models.json 变更则失效受影响的缓存条目（含缓存命中场景）。
	f.checkRegistryReload()

	key := roleDefID
	if thinking != "" {
		key = roleDefID + thinkingCacheKeySep + thinking
	}

	// 快路径：读锁查缓存
	f.mu.RLock()
	if m, ok := f.models[key]; ok {
		// 缓存命中，释放读锁并返回
		f.mu.RUnlock()
		return m.client, nil
	}
	// 缓存未命中，释放读锁准备升级写锁
	f.mu.RUnlock()

	// 慢路径：升级为写锁构造
	f.mu.Lock()
	// 函数退出时释放写锁
	defer f.mu.Unlock()

	// 双重检查：防止等待锁期间已被其他协程构造
	if m, ok := f.models[key]; ok {
		return m.client, nil
	}

	// 根据角色ID解析生效的模型配置（含注册表合并）
	modelCfg, err := f.resolveConfig(roleDefID)
	if err != nil {
		return nil, err
	}
	// 会话级思考强度覆盖（非空才覆盖角色解析结果）。
	if thinking != "" {
		modelCfg.Thinking = thinking
	}

	// API Key 缺失直接报错，不再回退 mock
	if modelCfg.APIKey == "" {
		return nil, fmt.Errorf("missing API key for role %s (provider=%s model=%s)", roleDefID, modelCfg.Provider, modelCfg.Model)
	}

	// 构造真实 BladesClient
	client, err := NewBladesClient(ctx, modelCfg)
	if err != nil {
		return nil, fmt.Errorf("create blades client for %s: %w", roleDefID, err)
	}

	// 写入缓存并返回
	f.models[key] = cachedClient{client: client, cfg: modelCfg, roleID: roleDefID, thinkingOverride: thinking}
	return client, nil
}

// SetRegistry 注入模型注册表（config/models.json）。由 bootstrap 启动期调用一次；
// 注入前解析走内联配置（注册表未就绪时 model_ref 无法解析）。
func (f *ModelFactory) SetRegistry(store ModelRegistry) {
	f.registry = store
}

// SetModelUsageHook 注入“模型被谁硬引用”的补充来源（2026-12-20）。
// 只收真正会阻塞删除的引用；Bot 的 model_id 已改为软引用，走 SetModelDetachHook。
func (f *ModelFactory) SetModelUsageHook(fn func(modelID string) []string) {
	f.usageHook = fn
}

// SetModelDetachHook 注入“删除前解除软引用”的钩子（2026-12-22）。
//
// 目前用于 Bot：Bot 的 model_id 删掉后应回到“自动跟随 domain”，而不是阻塞删除。
// 钩子负责把引用方持久化改掉并同步运行时配置；失败则删除中止，避免留下悬空 model_id。
func (f *ModelFactory) SetModelDetachHook(fn func(modelID string) ([]string, error)) {
	f.detachHook = fn
}

// DeleteModel 删除模型条目（2026-12-20；2026-12-22 收敛为 Bot 视角）。
//
// 删除策略把“显式选择”和“可自动回退的引用”分开：
//   - 硬引用（拒绝删除，返回 ModelInUseError）：Agent 实例级覆盖——运行中的
//     实例是用户显式选择，不能静默换；
//   - 角色主模型绑定：软引用。删除前自动重绑到该角色的备胎或注册表里另一条模型；
//     模型页不再暴露角色，不能要求用户去角色页手动切走；
//   - Bot 独立 model_id：软引用。删除前经 detachHook 清成“自动跟随 domain”，
//     Bot 下一次派发由角色继承/路由层重新取模型，不再列成 409；
//   - 备胎链：自动从每个角色的 fallback 中摘掉后继续删除（备胎少一个不会打断主模型）；
//   - roles.yaml 的 model_ref：不阻塞（resolveConfig 对缺失 model_ref 已有“视为未设置、
//     自动跟随 meta/唯一模型”的降级语义），只记日志提醒。
//
// 这样模型页只需要面对 Bot；核心路由/domain 的绑定由删除流程自动续上。
func (f *ModelFactory) DeleteModel(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("模型 id 不能为空")
	}
	f.switchMu.Lock()
	defer f.switchMu.Unlock()
	f.checkRegistryReload()
	if f.registry == nil {
		return fmt.Errorf("模型注册表未启用")
	}
	if _, ok := f.entryByID(id); !ok {
		return fmt.Errorf("%w: %s", ErrModelNotFound, id)
	}
	if f.registry != nil && len(f.registry.Models()) <= 1 {
		return ErrLastModel
	}
	if users := f.modelUsage(id); len(users) > 0 {
		return &ModelInUseError{ID: id, Users: users}
	}
	if detached, err := f.detachRoleBindings(id); err != nil {
		return fmt.Errorf("重绑系统默认模型失败，模型未删除: %w", err)
	} else if len(detached) > 0 {
		log.Printf("[model] 删除 %s：内置角色已自动重绑（%s）", id, strings.Join(detached, "、"))
	}
	if f.detachHook != nil {
		detached, derr := f.detachHook(id)
		if derr != nil {
			return fmt.Errorf("清理 Bot 模型引用失败，模型未删除: %w", derr)
		}
		if len(detached) > 0 {
			log.Printf("[model] 删除 %s：%d 个 Bot 已改为自动跟随 domain（%s）",
				id, len(detached), strings.Join(detached, "、"))
		}
	}
	if err := f.dropFallbackRefs(id); err != nil {
		return fmt.Errorf("清理备胎链失败，模型未删除: %w", err)
	}
	if n := f.staticModelRefCount(id); n > 0 {
		log.Printf("[model] 删除 %s：roles.yaml 仍有 %d 处 model_ref；下次解析不到会自动跟随 meta/唯一模型", id, n)
	}
	if err := f.registry.Delete(id); err != nil {
		return err
	}
	f.invalidateChangedClients()
	return nil
}

// detachRoleBindings 把仍以 modelID 为主模型的内置角色重绑到备胎或另一条模型。
//
// 模型页已不再暴露角色绑定；如果这里继续 409，用户没有界面入口可修。重绑后
// 下一次 LLM 调用使用替代条目，备胎链保留其余有效项。返回被重绑的角色 ID 用于日志。
func (f *ModelFactory) detachRoleBindings(modelID string) ([]string, error) {
	if f.registry == nil {
		return nil, nil
	}
	bindings := f.registry.Bindings()
	roleIDs := make([]string, 0, len(bindings))
	for roleID := range bindings {
		roleIDs = append(roleIDs, roleID)
	}
	sort.Strings(roleIDs)
	var detached []string
	for _, roleID := range roleIDs {
		b := bindings[roleID]
		if b.ModelID != modelID {
			continue
		}
		replacement := ""
		kept := make([]string, 0, len(b.Fallback))
		for _, id := range b.Fallback {
			if id == modelID {
				continue
			}
			if replacement == "" {
				if _, ok := f.entryByID(id); ok {
					replacement = id
					continue
				}
			}
			kept = append(kept, id)
		}
		if replacement == "" {
			for _, entry := range f.registry.Models() {
				if entry.ID != modelID {
					replacement = entry.ID
					break
				}
			}
		}
		if replacement == "" {
			return detached, ErrLastModel
		}
		filtered := kept[:0]
		for _, id := range kept {
			if id != replacement {
				filtered = append(filtered, id)
			}
		}
		if err := f.registry.SetBindingWithFallback(roleID, replacement, b.Thinking, filtered); err != nil {
			return detached, fmt.Errorf("内置角色 %s 重绑失败: %w", roleID, err)
		}
		detached = append(detached, fmt.Sprintf("%s → %s", roleID, replacement))
	}
	// meta 还可能只靠 roles.yaml model_ref 指向该条目、自己没有绑定。删掉后
	// 这里给 meta 补一条显式绑定，否则多模型场景下 meta 没有“跟随 meta”的退路。
	if f.cfg != nil && strings.TrimSpace(f.cfg.MetaAgent.ModelConfig.ModelRef) == modelID {
		if _, bound := f.registry.Binding("meta"); !bound {
			for _, entry := range f.registry.Models() {
				if entry.ID == modelID {
					continue
				}
				if err := f.registry.SetBinding("meta", entry.ID, ""); err != nil {
					return detached, fmt.Errorf("meta 自动绑定替代模型失败: %w", err)
				}
				detached = append(detached, fmt.Sprintf("meta(model_ref) → %s", entry.ID))
				break
			}
		}
	}
	return detached, nil
}

// dropFallbackRefs 从所有角色备胎链中摘掉即将删除的条目。
// 主模型不在此清理（主模型引用已在 modelUsage 里硬拒绝）。
func (f *ModelFactory) dropFallbackRefs(modelID string) error {
	if f.registry == nil {
		return nil
	}
	for roleID, b := range f.registry.Bindings() {
		kept := make([]string, 0, len(b.Fallback))
		changed := false
		for _, id := range b.Fallback {
			if id == modelID {
				changed = true
				continue
			}
			kept = append(kept, id)
		}
		if !changed {
			continue
		}
		if err := f.registry.SetBindingWithFallback(roleID, b.ModelID, b.Thinking, kept); err != nil {
			return fmt.Errorf("角色 %s: %w", roleID, err)
		}
	}
	return nil
}

// staticModelRefCount 统计 roles.yaml 里指向该条目的 model_ref（仅用于删除日志）。
func (f *ModelFactory) staticModelRefCount(modelID string) int {
	if f.cfg == nil {
		return 0
	}
	n := 0
	check := func(cfg types.AgentModelConfig) {
		if cfg.ModelRef == modelID {
			n++
		}
	}
	check(f.cfg.MetaAgent.ModelConfig)
	check(f.cfg.DomainAgent.ModelConfig)
	check(f.cfg.LightweightModel)
	check(f.cfg.DecisionModel)
	for _, role := range f.cfg.FixedRoles {
		check(role.ModelConfig)
	}
	return n
}

// modelUsage 收集模型条目的硬引用来源（稳定排序，便于直接展示）。
// 角色主绑定、备胎链、roles.yaml model_ref 与 Bot 的独立 model_id 由 DeleteModel
// 自动处理，不算硬引用；只剩实例覆盖（以及宿主补充的硬引用）需要用户显式处理。
func (f *ModelFactory) modelUsage(modelID string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(label string) {
		if label == "" || seen[label] {
			return
		}
		seen[label] = true
		out = append(out, label)
	}
	f.agentOvMu.RLock()
	for agentID, ov := range f.agentOverrides {
		if ov.modelID == modelID {
			add(fmt.Sprintf("Agent %s（实例覆盖）", agentID))
		}
	}
	f.agentOvMu.RUnlock()
	if f.usageHook != nil {
		for _, label := range f.usageHook(modelID) {
			add(label)
		}
	}
	sort.Strings(out)
	return out
}

// GetBladesProvider 获取指定角色的底层 blades.ModelProvider（用于工具循环路径）。
//
// 设计意图：工具调用循环需要访问 provider 的扩展能力（如 ToolCall），
// 而非仅 Generate；此方法把底层 provider 暴露出去。
// 参数：
//   - ctx: 上下文
//   - roleDefID: 角色ID
//
// 返回：
//   - blades.ModelProvider: 底层 provider
//   - error: 构造失败或客户端非 BladesClient
//
// 副作用：首次调用会触发 GetModel 的缓存填充。
// 并发安全：底层 provider 线程安全。
func (f *ModelFactory) GetBladesProvider(ctx context.Context, roleDefID string) (blades.ModelProvider, error) {
	// 先取 LLMClient（带缓存）
	client, err := f.GetModel(ctx, roleDefID)
	if err != nil {
		// 构造失败直接返回错误
		return nil, err
	}
	// 类型断言为 BladesClient
	bc, ok := client.(*BladesClient)
	if !ok {
		// 非 BladesClient 无法提供底层 provider
		return nil, fmt.Errorf("blades provider unavailable for %s", roleDefID)
	}
	// 返回底层 provider
	return bc.Provider(), nil
}

// GetBladesProviderForAgent 实例级模型解析：agentID 有覆盖时用覆盖客户端，否则回落
// 角色级 GetBladesProvider。agentID 为空（无实例语义的调用点）直接回落。
//
// 覆盖客户端在 SetAgentModel 时一并构造（探测已通过）；此处只读，无构造开销。
func (f *ModelFactory) GetBladesProviderForAgent(ctx context.Context, roleID, agentID string) (blades.ModelProvider, error) {
	if agentID != "" {
		f.agentOvMu.RLock()
		ov, ok := f.agentOverrides[agentID]
		f.agentOvMu.RUnlock()
		if ok {
			if bc, isBC := ov.client.(*BladesClient); isBC {
				return bc.Provider(), nil
			}
			return nil, fmt.Errorf("blades provider unavailable for agent %s", agentID)
		}
	}
	return f.GetBladesProvider(ctx, roleID)
}

// GetBladesProviderForAgentWithFallback 解析子 Agent/Worker 的 provider，并带上角色
// 备胎链（2026-12-19）。实例级覆盖仍最优先且不走备胎（用户显式选定，出错直报）；
// 无覆盖时按角色当前生效思考档 + role_bindings[].fallback 构造。
//
// observer 用纯字符串参数，供 subagent 包（不依赖 model 包）把降级事件经
// ForwardLiveEvent 写回会话事件流；nil 时只落工厂日志（fallbackProvider 自身日志）。
func (f *ModelFactory) GetBladesProviderForAgentWithFallback(
	ctx context.Context, roleID, agentID string,
	observe func(roleID, from, to, errorKind, errText string),
) (blades.ModelProvider, error) {
	if agentID != "" {
		f.agentOvMu.RLock()
		ov, ok := f.agentOverrides[agentID]
		f.agentOvMu.RUnlock()
		if ok {
			if bc, isBC := ov.client.(*BladesClient); isBC {
				return bc.Provider(), nil
			}
			return nil, fmt.Errorf("blades provider unavailable for agent %s", agentID)
		}
	}
	st, err := f.CurrentModelInfo(roleID)
	if err != nil {
		return nil, err
	}
	var obs FallbackObserver
	if observe != nil {
		obs = func(ev FallbackEvent) {
			observe(ev.RoleID, ev.From, ev.To, ev.ErrorKind, ev.Err)
		}
	}
	return f.GetBladesProviderWithThinking(ctx, roleID, st.Thinking, obs)
}

// GetBladesProviderForEntry 按模型条目 ID 解析 provider（2026-10-19 会话级模型覆盖）：
// 生效配置 = 角色基础配置 + 条目连接参数（同备胎条目构造口径，但不做连通性探测——
// 错误在 LLM 调用现场自然上浮）；客户端按 roleID+entryID+thinking 组合键缓存于 models
// 缓存，随 models.json 热更新统一失效重建。会话覆盖不走备胎链（用户显式选定的模型，
// 出错直接报错，不静默降级）。thinking 非空时覆盖条目生效档（同 getModel 语义）。
func (f *ModelFactory) GetBladesProviderForEntry(ctx context.Context, roleID, entryID, thinking string) (blades.ModelProvider, error) {
	// 热更新检查：条目被删/改则缓存经 invalidateByRecomputeLocked 统一重建。
	f.checkRegistryReload()

	key := roleID + thinkingCacheKeySep + "entry:" + entryID
	if thinking != "" {
		key += thinkingCacheKeySep + thinking
	}

	f.mu.RLock()
	if m, ok := f.models[key]; ok {
		f.mu.RUnlock()
		return m.client.(*BladesClient).Provider(), nil
	}
	f.mu.RUnlock()

	entry, ok := f.entryByID(entryID)
	if !ok {
		return nil, fmt.Errorf("模型条目 %q 不在模型注册表", entryID)
	}
	cfg := applyModelEntry(f.resolveBaseConfig(roleID), entry)
	if thinking != "" {
		cfg.Thinking = thinking
	}
	if cfg.APIKey == "" {
		return nil, fmt.Errorf("missing API key for entry %s (provider=%s model=%s)", entryID, cfg.Provider, cfg.Model)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if m, ok := f.models[key]; ok {
		return m.client.(*BladesClient).Provider(), nil
	}
	client, err := NewBladesClient(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create blades client for entry %s: %w", entryID, err)
	}
	f.models[key] = cachedClient{client: client, cfg: cfg, roleID: roleID, thinkingOverride: thinking}
	return client.Provider(), nil
}

// ModelEntryExists 报告模型条目 ID 是否存在于 models.json 注册表（会话级模型切换
// 校验用；含热更新检查）。registry 未装配时恒 false（调用方按无效处理）。
func (f *ModelFactory) ModelEntryExists(modelID string) bool {
	f.checkRegistryReload()
	_, ok := f.entryByID(modelID)
	return ok
}

// GetBladesProviderWithFallback 带备胎链的 provider 解析（TODO 第15项 T17）。
// 主模型 = GetBladesProvider 现有解析（role_bindings 覆写 > model_ref）；备胎链 =
// models.json role_bindings[roleID].fallback 依序列出的条目 ID。主模型调用出错
// （非 ctx 取消）时降级语义见 fallbackProvider。observe 可空（agent 层注入会话
// 作用域观察者）；绑定未配置 fallback 时原样返回主 provider（零行为变化）。
func (f *ModelFactory) GetBladesProviderWithFallback(ctx context.Context, roleID string, observe FallbackObserver) (blades.ModelProvider, error) {
	return f.getBladesProviderSmart(ctx, roleID, "", observe)
}

func isSwitchableRoleID(f *ModelFactory, roleID string) bool {
	return f.isSwitchableRole(roleID)
}

// getBladesProviderSmart 构造带「健康冷却旋转 + 自动备选链 + 实际模型追踪」的 provider。
func (f *ModelFactory) getBladesProviderSmart(ctx context.Context, roleID, thinking string, observe FallbackObserver) (blades.ModelProvider, error) {
	primaryID := f.effectivePrimaryEntryIDForRole(roleID)
	ids := f.fallbackChainFor(roleID)
	// 主模型条目在冷却中：把第一个未冷却备胎顶到首位（冷却旋转），原主模型排到链尾。
	if primaryID != "" && f.inCooldown(primaryID) && len(ids) > 0 {
		rotated := []string{ids[0]}
		rotated = append(rotated, ids[1:]...)
		rotated = append(rotated, primaryID)
		// 去重：ids 首位可能已等于 primaryID（不该发生）
		uniq := make([]string, 0, len(rotated)+1)
		seen := map[string]bool{ids[0]: true}
		for _, x := range rotated[1:] {
			if x != "" && !seen[x] {
				seen[x] = true
				uniq = append(uniq, x)
			}
		}
		// 新首位 = ids[0]；旧主模型放尾（若 ids 里没包含它）
		_ = rotated
		newPrimary, err := f.providerForEntryWithThinking(roleID, ids[0], thinking)
		if err != nil {
			return nil, err
		}
		// 剩余备胎 = 原 ids[1:] + 旧主模型（排除已在链中的）
		tail := append([]string(nil), ids[1:]...)
		if !containsStr(ids, primaryID) && primaryID != ids[0] {
			tail = append(tail, primaryID)
		}
		fp := newFallbackProvider(roleID, newPrimary, uniqStrList(tail), f.buildFallbackProvider, observe)
		f.wireFallbackTracking(fp, roleID, ids[0], thinking)
		return fp, nil
	}
	var primary blades.ModelProvider
	var err error
	if thinking != "" {
		primary, err = f.providerForEntryWithThinking(roleID, "", thinking)
	} else {
		primary, err = f.GetBladesProvider(ctx, roleID)
	}
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		f.smart().mu.Lock()
		f.sm.rolePreferred[roleID] = primaryID
		f.sm.roleActive[roleID] = primaryID
		f.smart().mu.Unlock()
		return primary, nil
	}
	fp := newFallbackProvider(roleID, primary, ids, f.buildFallbackProvider, observe)
	f.wireFallbackTracking(fp, roleID, primaryID, thinking)
	return fp, nil
}

func containsStr(arr []string, s string) bool {
	for _, x := range arr {
		if x == s {
			return true
		}
	}
	return false
}

func uniqStrList(arr []string) []string {
	out := make([]string, 0, len(arr))
	seen := map[string]bool{}
	for _, x := range arr {
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// providerForEntryWithThinking 构造指定备胎条目（entryID 非空）或主模型（entryID 空）的 provider。
func (f *ModelFactory) providerForEntryWithThinking(roleID, entryID, thinking string) (blades.ModelProvider, error) {
	if entryID == "" {
		if thinking != "" {
			c, err := f.getModel(context.Background(), roleID, thinking)
			if err != nil {
				return nil, err
			}
			bc, ok := c.(*BladesClient)
			if !ok {
				return nil, fmt.Errorf("blades provider unavailable for %s", roleID)
			}
			return bc.Provider(), nil
		}
		return f.GetBladesProvider(context.Background(), roleID)
	}
	return f.buildFallbackProviderWithThinking(roleID, entryID, thinking)
}

func (f *ModelFactory) wireFallbackTracking(fp *fallbackProvider, roleID, primaryID, thinking string) {
	fp.entryIDs = append([]string(nil), fp.ids...)
	if primaryID != "" {
		fp.entryIDs = append([]string{primaryID}, fp.ids...)
	} else {
		fp.entryIDs = append([]string{""}, fp.ids...)
	}
	fp.hooks = &fallbackHooks{
		onFailure: func(idx int, entryID string, err error) {
			f.noteEntryFailure(entryID, err)
		},
		onSuccess: func(idx int, entryID string) {
			f.noteEntrySuccess(entryID)
			st := f.smart()
			st.mu.Lock()
			st.rolePreferred[roleID] = primaryID
			st.roleActive[roleID] = entryID
			st.mu.Unlock()
		},
	}
}

// fallbackChainFor 读 models.json role_bindings[roleID].fallback（热更新感知），
// 过滤空项。注册表未注入或绑定不存在时返回 nil。
//
// 动态角色（典型是 bot_xxx 合成角色）没有自己的绑定/配置页：继承 domain 的备胎链，
// 否则 Worker 继承 domain 主模型后仍然"无降级"——用户只能逐个 Bot 手动切。
// 固定角色（meta/domain/lightweight/fixed_roles）不自动继承，避免把某个模型的
// selectable_roles 白名单绕过到别的角色。
func (f *ModelFactory) fallbackChainFor(roleID string) []string {
	f.checkRegistryReload()
	if f.registry == nil {
		return nil
	}
	if ids := f.ownFallbackChain(roleID); len(ids) > 0 {
		return ids
	}
	// Bot 角色：优先继承 domain 手工备胎链，再自动补足注册表其它健康条目（防坏 Key 卡死）。
	if isBotRoleID(roleID) {
		explicit := f.ownFallbackChain("domain")
		primaryID := f.effectivePrimaryEntryIDForRole(roleID)
		if primaryID == "" {
			primaryID = f.effectivePrimaryEntryIDForRole("domain")
		}
		return f.autoFallbackIDs(roleID, primaryID, explicit)
	}
	// 非 Bot 普通动态角色维持继承 domain 备胎；固定角色不继承。
	if roleID != "domain" && !f.isSwitchableRole(roleID) {
		return f.ownFallbackChain("domain")
	}
	// domain/meta 自身若配了显式链走上面；未配显式链时自动用注册表其它条目兜底。
	if roleID == "domain" || roleID == "meta" {
		primaryID := f.effectivePrimaryEntryIDForRole(roleID)
		return f.autoFallbackIDs(roleID, primaryID, nil)
	}
	return nil
}

// ownFallbackChain 只读该角色自己的绑定，不做继承。
func (f *ModelFactory) ownFallbackChain(roleID string) []string {
	if f.registry == nil {
		return nil
	}
	b, ok := f.registry.Binding(roleID)
	if !ok || len(b.Fallback) == 0 {
		return nil
	}
	out := make([]string, 0, len(b.Fallback))
	for _, id := range b.Fallback {
		if id != "" {
			out = append(out, id)
		}
	}
	return out
}

// GetBladesProviderWithThinking 按会话思考强度解析 provider（2026-09-16 会话级思考强度）：
// thinking 为空时零覆盖，委托 GetBladesProviderWithFallback（现行为）；非空时主 provider
// 按 roleID+thinking 组合键构造缓存，备胎链条目沿用同一 thinking 覆盖（换备胎不改档位）。
func (f *ModelFactory) GetBladesProviderWithThinking(ctx context.Context, roleID, thinking string, observe FallbackObserver) (blades.ModelProvider, error) {
	if thinking == "" {
		return f.GetBladesProviderWithFallback(ctx, roleID, observe)
	}
	return f.getBladesProviderSmart(ctx, roleID, thinking, observe)
}

// buildFallbackProvider 构造单个备胎条目的 provider（惰性调用，构造失败由备胎层
// 永久标记本档不可用）。生效配置 = 角色基础配置 + 条目连接参数（同 SetAgentModel
// 的构造口径，但不做连通性探测——备胎启用时机在故障现场，预探测会拖慢每次解析）。
func (f *ModelFactory) buildFallbackProvider(roleID, entryID string) (blades.ModelProvider, error) {
	// 主模型走 role_bindings[].thinking 覆盖时，备胎沿用同一档位；否则备胎会
	// 按角色角色级默认档运行，同一个会话里两档不一致。
	thinking := ""
	if b, ok := f.bindingFor(roleID); ok {
		thinking = b.Thinking
	}
	return f.buildFallbackProviderWithThinking(roleID, entryID, thinking)
}

// buildFallbackProviderWithThinking 同 buildFallbackProvider，附加会话思考强度覆盖
// （thinking 非空时覆盖条目生效档；空则与 buildFallbackProvider 完全一致）。
func (f *ModelFactory) buildFallbackProviderWithThinking(roleID, entryID, thinking string) (blades.ModelProvider, error) {
	entry, ok := f.entryByID(entryID)
	if !ok {
		return nil, fmt.Errorf("条目 %q 不在模型注册表", entryID)
	}
	cfg := applyModelEntry(f.resolveBaseConfig(roleID), entry)
	if thinking != "" {
		cfg.Thinking = thinking
	}
	if cfg.APIKey == "" {
		return nil, fmt.Errorf("条目 %q 未配置 api_key", entryID)
	}
	client, err := NewBladesClient(context.Background(), cfg)
	if err != nil {
		return nil, err
	}
	return client.Provider(), nil
}

// maxFallbackChain 单个角色可配置的备胎上限。备胎越多，故障时逐一试错越慢；
// 3 个足够覆盖"主模型故障 → 同类备用 → 跨供应商兜底"。
const maxFallbackChain = 3

// ProbeModelEntry 测试单个模型条目的连通性（模型配置页"测试连接"）。
//
// 与 SwitchModel 的探测区别：
//   - 单次调用（不跑 retryGenerate 的 3 轮），20s 总超时——测试按钮要快速给结论；
//   - 失败不返回 error，而是 ModelTestResult{OK:false, ErrorKind, Hint}，让页面
//     区分"模型不可用"与"接口本身坏了"；
//   - 不写绑定、不动缓存、不影响运行中的会话。
//
// roleID 只用于取该角色的行为参数（temperature/max_tokens 等）；空串按 domain。
func (f *ModelFactory) ProbeModelEntry(ctx context.Context, entryID, roleID string) ModelTestResult {
	result := ModelTestResult{ModelID: entryID, RoleID: roleID, TestedAt: time.Now().UTC()}
	if strings.TrimSpace(roleID) == "" {
		roleID = "domain"
		result.RoleID = roleID
	}
	f.checkRegistryReload()
	entry, ok := f.entryByID(entryID)
	if !ok {
		result.Error = fmt.Sprintf("模型条目 %q 不在注册表中", entryID)
		result.ErrorKind = ModelErrorConfig
		result.Hint = ModelErrorHint(result.ErrorKind)
		return result
	}
	result.Provider, result.Model = entry.Provider, entry.Model
	cfg := applyModelEntry(f.resolveBaseConfig(roleID), entry)
	if cfg.APIKey == "" {
		result.Error = fmt.Sprintf("模型条目 %q 未配置 api_key", entryID)
		result.ErrorKind = ModelErrorConfig
		result.Hint = ModelErrorHint(result.ErrorKind)
		return result
	}
	probeCfg := cfg
	probeCfg.MaxTokens = 1
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	start := time.Now()
	var err error
	if f.entryProbeHook != nil {
		err = f.entryProbeHook(probeCtx, probeCfg)
	} else {
		client, cerr := NewBladesClient(probeCtx, probeCfg)
		if cerr != nil {
			err = cerr
		} else {
			_, err = client.Generate(probeCtx, probePrompt)
		}
	}
	result.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		result.Error = err.Error()
		result.ErrorKind = ClassifyModelError(err)
		result.Hint = ModelErrorHint(result.ErrorKind)
		return result
	}
	result.OK = true
	return result
}

// SetRoleFallback 保存角色的备胎链（不探测主模型）。
//
// 为什么单独一条路径而不是复用 SwitchModel：主模型已经坏掉时，SwitchModel 的
// 连通性探测会 fail-closed，用户就永远保存不了备胎——而"主模型坏掉"正是最需要
// 配降级的时候。这里只校验条目存在、角色白名单、API Key 非空，不探测网络；
// 主模型的切换仍走 SwitchModel（含探测）。
//
// 角色尚未有运行时绑定时，用当前生效模型（binding 或 model_ref）补一条绑定，
// 使备胎链有落点；内联配置无 ModelID 时拒绝并提示先建绑定。
func (f *ModelFactory) SetRoleFallback(ctx context.Context, roleID string, fallback []string) error {
	_ = ctx
	roleID = strings.TrimSpace(roleID)
	if roleID == "" {
		return fmt.Errorf("role 不能为空")
	}
	f.switchMu.Lock()
	defer f.switchMu.Unlock()
	if f.registry == nil {
		return fmt.Errorf("模型注册表未启用")
	}
	if !f.isSwitchableRole(roleID) {
		return fmt.Errorf("role %q 不支持模型绑定配置", roleID)
	}
	f.checkRegistryReload()
	modelID, thinking := "", ""
	if b, ok := f.bindingFor(roleID); ok {
		modelID, thinking = b.ModelID, b.Thinking
	} else {
		st, err := f.CurrentModelInfo(roleID)
		if err != nil {
			return fmt.Errorf("角色 %q 当前没有可用的主模型，无法挂备胎: %w", roleID, err)
		}
		modelID, thinking = st.ModelID, st.Thinking
	}
	if modelID == "" {
		return fmt.Errorf("角色 %q 的主模型来自内联配置，无法挂备胎；请先在模型配置页为主模型建立绑定", roleID)
	}
	normalized, err := f.validateFallbackChain(roleID, modelID, fallback)
	if err != nil {
		return err
	}
	if err := f.registry.SetBindingWithFallback(roleID, modelID, thinking, normalized); err != nil {
		return fmt.Errorf("持久化备胎链失败: %w", err)
	}
	f.invalidateChangedClients()
	return nil
}

// validateFallbackChain 校验并归一备胎链：去空/去重/保持顺序，上限 maxFallbackChain；
// 每档必须存在、对该角色可切换、且配置了 API Key（否则故障时必然再失败一档）。
func (f *ModelFactory) validateFallbackChain(roleID, primaryID string, fallback []string) ([]string, error) {
	if len(fallback) > maxFallbackChain {
		return nil, fmt.Errorf("备胎最多 %d 个，当前 %d 个", maxFallbackChain, len(fallback))
	}
	out := make([]string, 0, len(fallback))
	seen := make(map[string]bool, len(fallback))
	for _, raw := range fallback {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if id == primaryID {
			return nil, fmt.Errorf("备胎不能与主模型 %q 相同", primaryID)
		}
		entry, ok := f.entryByID(id)
		if !ok {
			return nil, fmt.Errorf("备胎 %q 不在模型注册表中", id)
		}
		if !entry.SwitchableFor(roleID) {
			return nil, fmt.Errorf("备胎 %q 仅限角色 %v 使用，角色 %q 不可选用", id, entry.SelectableRoles, roleID)
		}
		if entry.APIKey == "" {
			return nil, fmt.Errorf("备胎 %q 未配置 api_key", id)
		}
		out = append(out, id)
	}
	return out, nil
}

// SetAgentModel 为单个 Agent 实例覆盖模型（set_agent_model 工具核心）。
//
// 与 SwitchModel 的区别：只改本实例、不写 role_bindings、不落盘、不影响同角色其他实例
// 与其他角色；覆盖随实例存续，实例终结由调用方 ClearAgentModel 回收（进程重启天然清空）。
//
// 校验口径同 SwitchModel：角色可切换（meta/lightweight 由工具层拦截，此处仅查清单）、
// 条目存在、api_key 非空、连通性探测 fail-closed（失败不落覆盖保持原模型）。
// thinking 空 = 沿用该角色当前生效思考档；max_tokens 从角色侧重算（不继承旧模型条目的
// 输出上限，避免换到小上限模型时带过去超限值触发 400）。
func (f *ModelFactory) SetAgentModel(ctx context.Context, agentID, roleID, modelID, thinking string) (types.AgentModelConfig, error) {
	if strings.TrimSpace(agentID) == "" {
		return types.AgentModelConfig{}, fmt.Errorf("agent_id 不能为空")
	}
	if !f.isSwitchableRole(roleID) {
		return types.AgentModelConfig{}, fmt.Errorf("role %q 不支持动态切换模型", roleID)
	}
	// 热更新检查（与 SwitchModel 同：防设置到刚被删掉的条目）
	f.checkRegistryReload()
	entry, ok := f.entryByID(modelID)
	if !ok {
		return types.AgentModelConfig{}, fmt.Errorf("模型 %q 不在模型注册表中", modelID)
	}
	// 同覆盖短路（同条目同思考档则无操作，避免重复探测）
	if cur, exists := f.agentOverrideOf(agentID); exists && cur.modelID == modelID && cur.cfg.Thinking == resolveThinking(f, roleID, thinking) {
		return cur.cfg, nil
	}
	// 角色不在条目允许表内则拒绝（selectable_roles 白名单）。
	if !entry.SwitchableFor(roleID) {
		return types.AgentModelConfig{}, fmt.Errorf("模型 %q 仅限角色 %v 切换使用，角色 %q 不可选用", modelID, entry.SelectableRoles, roleID)
	}

	// 生效配置 = 角色侧行为参数 + 目标条目连接参数；thinking 沿用当前生效档（未显式指定）
	newCfg := applyModelEntry(f.resolveBaseConfig(roleID), entry)
	if t := resolveThinking(f, roleID, thinking); t != "" {
		newCfg.Thinking = t
	}
	if newCfg.APIKey == "" {
		return types.AgentModelConfig{}, fmt.Errorf("模型 %q 未配置 api_key", modelID)
	}
	// 连通性探测（锁外网络 IO；MaxTokens=1 最小化开销，同 SwitchModel）
	probeCfg := newCfg
	probeCfg.MaxTokens = 1
	probeCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := f.probe(probeCtx, probeCfg); err != nil {
		return types.AgentModelConfig{}, fmt.Errorf("模型 %q 连通性探测失败，未设置实例覆盖: %w", modelID, err)
	}
	client, err := NewBladesClient(ctx, newCfg)
	if err != nil {
		return types.AgentModelConfig{}, fmt.Errorf("create blades client for agent %s: %w", agentID, err)
	}

	f.agentOvMu.Lock()
	if f.agentOverrides == nil {
		f.agentOverrides = make(map[string]agentOverride)
	}
	f.agentOverrides[agentID] = agentOverride{roleID: roleID, modelID: modelID, cfg: newCfg, client: client}
	f.agentOvMu.Unlock()
	return newCfg, nil
}

// resolveThinking 计算实例覆盖的思考档：显式 thinking 优先，空则沿用角色当前生效档
// （含 role_bindings 覆盖），避免静默回退到 roles.yaml 配置。
func resolveThinking(f *ModelFactory, roleID, thinking string) string {
	if strings.TrimSpace(thinking) != "" {
		return thinking
	}
	if cur, err := f.resolveConfig(roleID); err == nil {
		return cur.Thinking
	}
	return ""
}

// ClearAgentModel 回收实例级模型覆盖（节点死亡/取消/槽销毁时调用；无覆盖为 no-op）。
func (f *ModelFactory) ClearAgentModel(agentID string) {
	if agentID == "" {
		return
	}
	f.agentOvMu.Lock()
	delete(f.agentOverrides, agentID)
	f.agentOvMu.Unlock()
}

// ClearAgentModelsByPrefix 按前缀回收实例级覆盖（会话清理兜底：话题切换/会话删除）。
func (f *ModelFactory) ClearAgentModelsByPrefix(prefix string) {
	if prefix == "" {
		return
	}
	f.agentOvMu.Lock()
	for id := range f.agentOverrides {
		if strings.HasPrefix(id, prefix) {
			delete(f.agentOverrides, id)
		}
	}
	f.agentOvMu.Unlock()
}

// agentOverrideOf 读取单个实例覆盖（无则 exists=false）。
func (f *ModelFactory) agentOverrideOf(agentID string) (agentOverride, bool) {
	if agentID == "" {
		return agentOverride{}, false
	}
	f.agentOvMu.RLock()
	ov, ok := f.agentOverrides[agentID]
	f.agentOvMu.RUnlock()
	return ov, ok
}

// AgentOverrides 返回当前实例级覆盖清单（展示用；按 AgentID 排序保证输出稳定）。
func (f *ModelFactory) AgentOverrides() []AgentOverrideInfo {
	f.agentOvMu.RLock()
	out := make([]AgentOverrideInfo, 0, len(f.agentOverrides))
	for id, ov := range f.agentOverrides {
		out = append(out, AgentOverrideInfo{
			AgentID: id, RoleID: ov.roleID, ModelID: ov.modelID,
			Model: ov.cfg.Model, Thinking: ov.cfg.Thinking,
		})
	}
	f.agentOvMu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].AgentID < out[j].AgentID })
	return out
}

// isSwitchableRole 判断角色是否在可动态切换清单内（meta/domain/lightweight + 固定角色）。
func (f *ModelFactory) isSwitchableRole(roleID string) bool {
	for _, r := range f.SwitchableRoles() {
		if r == roleID {
			return true
		}
	}
	return false
}

// RegisterDynamicModelConfig 注册运行时动态角色的模型配置（P3-4）。
// 由 RoleFactory 在创建动态 Domain/Assistant/SubDomain 角色后调用；
// 当 GetModel 遇到非 meta/domain/lightweight/FixedRole 的角色 ID 时，优先使用此处注册的配置，
// 未注册再回退到 DomainAgent 模型。
//
// 参数：
//   - roleDefID: 动态角色 ID
//   - cfg: 该角色的模型配置
//
// 并发安全：内部持锁。
func (f *ModelFactory) RegisterDynamicModelConfig(roleDefID string, cfg types.AgentModelConfig) {
	// 加独立写锁保护 dynamicConfigs（与 f.mu 分离，resolveConfig 在 f.mu 写锁内读取此 map）
	f.dynMu.Lock()
	if f.dynamicConfigs == nil {
		f.dynamicConfigs = make(map[string]types.AgentModelConfig)
	}
	f.dynamicConfigs[roleDefID] = cfg
	f.dynMu.Unlock()

	// 动态角色改模型（Bot 换 model_id）必须让旧客户端缓存失效：否则下一次派工
	// 仍用旧 model_ref，页面显示"已切换"但 Worker 没变。组合键（思考覆盖）也清。
	f.mu.Lock()
	defer f.mu.Unlock()
	for key, c := range f.models {
		if key == roleDefID || c.roleID == roleDefID {
			delete(f.models, key)
		}
	}
}

// UnregisterDynamicModelConfig 注销运行时动态角色的模型配置并清掉模型缓存
// （纯净循环 Worker 退役时调用，确保已退役角色不残留连接配置）。
func (f *ModelFactory) UnregisterDynamicModelConfig(roleDefID string) {
	if f == nil || roleDefID == "" {
		return
	}
	f.dynMu.Lock()
	delete(f.dynamicConfigs, roleDefID)
	f.dynMu.Unlock()

	f.mu.Lock()
	for key, c := range f.models {
		if key == roleDefID || c.roleID == roleDefID {
			delete(f.models, key)
		}
	}
	f.mu.Unlock()
}

// GetMetaModel 获取 MetaAgent 的模型。
// 设计意图：MetaAgent 是图入口节点，使用独立（通常更轻量）的模型配置。
// 并发安全：委托 GetModel。
func (f *ModelFactory) GetMetaModel(ctx context.Context) (LLMClient, error) {
	// "meta" 为 MetaAgent 的固定缓存键
	return f.GetModel(ctx, "meta")
}

// GetDomainModel 获取 DomainAgent 的模型（所有 DomainAgent 共用）。
// 设计意图：DomainAgent 数量可变，统一复用同一模型配置以减少开销。
// 并发安全：委托 GetModel。
func (f *ModelFactory) GetDomainModel(ctx context.Context) (LLMClient, error) {
	// "domain" 为 Domain/SubDomain 共用缓存键
	return f.GetModel(ctx, "domain")
}

// GetLightweightModel 获取轻量模型，用于历史总结/检索 query 改写等低开销任务。
// 设计意图：与主对话模型解耦，可指向更便宜更快的模型，降低高频小任务的成本与延迟。
// 未配置 lightweight_model 时回退到 DomainAgent 模型（见 resolveConfig）。
// 并发安全：委托 GetModel。
func (f *ModelFactory) GetLightweightModel(ctx context.Context) (LLMClient, error) {
	// "lightweight" 为轻量模型固定缓存键
	return f.GetModel(ctx, "lightweight")
}

// resolveConfig 根据角色ID解析生效模型配置（含注册表合并）。
//
// 连接参数（provider/model/api_key/base_url）合并序：
//  1. role_bindings[roleID] 存在且条目可解析 → 取注册表 models[binding.model_id]
//  2. 否则角色配置 model_ref 非空且可解析 → 取注册表 models[model_ref]
//  3. 否则角色自带内联连接字段（roles.yaml 直填，测试夹具场景）→ 直接用
//  4. 否则注册表只有一条模型 → 自动选用（新装机手动加第一条模型即全局可用）
//  5. 否则非 meta 角色 → 跟随 meta（连接参数跟 meta，行为参数仍取本角色）
//  6. 都不可用 → error（提示去模型页新增模型/绑定角色）
//
// 行为参数：temperature/max_tokens 恒取角色配置；thinking = binding.thinking（非空）
// > 角色 thinking。base 为 meta/domain/lightweight/dynamic/fixed/回退各分支的
// 角色侧配置。
//
// 并发安全：registry 内部持锁；f.cfg 只读。
func (f *ModelFactory) resolveConfig(roleDefID string) (types.AgentModelConfig, error) {
	base := f.resolveBaseConfig(roleDefID)
	// 1. 运行时绑定优先（动态切换角色模型，持久化于 models.json role_bindings）。
	// 绑定目标缺失时忽略绑定回落角色自身配置（fail-open，对齐旧 overrides 缺预设
	// 跳过语义；启动期由 bootstrap 记警告）。
	// 0. auto Bot 智能选用：未显式绑定模型的岗位按职责挑最适合且健康的条目。
	if entry, ok := f.smartPrimaryEntryForRole(roleDefID); ok {
		base = applyModelEntry(base, entry)
		if b, okB := f.bindingFor(roleDefID); okB && b.Thinking != "" {
			base.Thinking = b.Thinking
		}
		return base, nil
	}
	if b, ok := f.bindingFor(roleDefID); ok {
		if entry, found := f.entryByID(b.ModelID); found {
			base = applyModelEntry(base, entry)
			if b.Thinking != "" {
				base.Thinking = b.Thinking
			}
			return base, nil
		}
	}
	// 2. 角色引用注册表条目（model_ref）
	if base.ModelRef != "" {
		if entry, found := f.entryByID(base.ModelRef); found {
			return applyModelEntry(base, entry), nil
		}
		// 指向的条目不存在（典型：包内模板换了模型，roles.yaml 的 model_ref 没跟上）：
		// 视为“未设置”继续走下面的自动选用/跟随 meta，而不是当场判死。
	}
	// 3. 角色自带内联连接字段（roles.yaml 直填，测试夹具场景）：已设置就照用。
	if base.Model != "" && base.Provider != "" {
		return base, nil
	}
	// 4. 注册表只有一条模型时自动选用（2026-11-18）：新装机从空注册表手动加一条模型，
	// 不必再去逐个角色绑定；meta 靠这条即可立刻可用。
	if entry, ok := f.soleModelEntry(); ok {
		return applyModelEntry(base, entry), nil
	}
	// 5. 其他角色未设置模型 → 跟随 meta（连接参数跟 meta，行为参数仍是本角色的）。
	// 递归深度恒为 1：meta 分支不会再向下跟随（上面已挡）。
	if roleDefID != "meta" {
		if metaCfg, metaErr := f.resolveConfig("meta"); metaErr == nil {
			base.Provider = metaCfg.Provider
			base.Model = metaCfg.Model
			base.APIKey = metaCfg.APIKey
			base.BaseURL = metaCfg.BaseURL
			if base.MaxTokens <= 0 {
				base.MaxTokens = metaCfg.MaxTokens
			}
			return base, nil
		}
	}
	// 6. 仍不可用：给出可操作错误（模型页新增模型即可）。
	if base.ModelRef != "" {
		return types.AgentModelConfig{}, fmt.Errorf("角色 %q 的 model_ref %q 不在模型注册表中（请在模型页新增该模型或给角色绑定模型）", roleDefID, base.ModelRef)
	}
	if base.Model != "" {
		return types.AgentModelConfig{}, fmt.Errorf("角色 %q 的模型连接受参数不完整（model=%q provider=%q）", roleDefID, base.Model, base.Provider)
	}
	return types.AgentModelConfig{}, fmt.Errorf("角色 %q 未配置模型：模型注册表为空，请先在模型页新增一个模型", roleDefID)
}

// soleModelEntry 返回注册表里唯一一条模型（恰好 1 条时）；0 条或多条返回 false。
// 语义：新装机手动加的第一条模型自动承担所有未显式绑定的角色（meta 优先）。
func (f *ModelFactory) soleModelEntry() (types.ModelEntry, bool) {
	if f.registry == nil {
		return types.ModelEntry{}, false
	}
	models := f.registry.Models()
	if len(models) != 1 {
		return types.ModelEntry{}, false
	}
	return models[0], true
}

// resolveBaseConfig 解析角色侧基础配置（未合并注册表）：含 model_ref/内联连接字段 +
// 行为参数。registry 为 nil 或无绑定时不做任何注册表访问。
func (f *ModelFactory) resolveBaseConfig(roleDefID string) types.AgentModelConfig {
	switch roleDefID {
	case "meta":
		// MetaAgent 专用配置
		return f.cfg.MetaAgent.ModelConfig
	case "domain":
		// DomainAgent 共用配置
		return f.cfg.DomainAgent.ModelConfig
	case "lightweight":
		// 轻量模型：用于历史总结/检索 query 改写等低开销任务。
		// 未配置时回退到 DomainAgent 配置，保证启动不中断。
		if f.cfg.LightweightModel.Model != "" || f.cfg.LightweightModel.ModelRef != "" {
			return f.cfg.LightweightModel
		}
		return f.cfg.DomainAgent.ModelConfig
	case "decision":
		// 决策层模型槽位（TODO #23）：灰区判断/建议用极小调用面。
		// 未配置 decision_model 时回退 lightweight 解析链——白拿缓存/绑定/热更新/日志。
		if f.cfg.DecisionModel.Model != "" || f.cfg.DecisionModel.ModelRef != "" {
			return f.cfg.DecisionModel
		}
		return f.resolveBaseConfig("lightweight")
	default:
		// 1. 运行时动态角色配置（P3-4）：RoleFactory 创建动态角色后注册到 ModelFactory
		f.dynMu.RLock()
		cfg, ok := f.dynamicConfigs[roleDefID]
		f.dynMu.RUnlock()
		if ok {
			return cfg
		}
		// 2. 查找固定角色配置（roles.yaml 中显式定义的角色）
		if role := f.cfg.GetFixedRole(roleDefID); role != nil {
			return role.ModelConfig
		}
		// 3. 回退到 DomainAgent 配置：动态生成的助手角色默认沿用 Domain 模型
		return f.cfg.DomainAgent.ModelConfig
	}
}

// applyModelEntry 用注册表条目的连接参数覆盖 base 的连接字段（行为参数保留角色侧）。
// 输出上限：角色侧 max_tokens 显式配置（>0）优先；未配置时取条目 max_output_tokens，
// 两者皆无则保持 0（provider 省略/回退端点默认）。调用方（探活）在合并后覆写
// MaxTokens=1，勿把本函数移到探活赋值之后。
func applyModelEntry(base types.AgentModelConfig, e types.ModelEntry) types.AgentModelConfig {
	// 数据库注册表保留 ${ENV} 原文（避免明文 Key 落库），每次构造客户端前解析；
	// 文件注册表加载期已解析，重复解析无副作用。
	e = config.ResolveModelEntryEnv(e)
	base.Provider = e.Provider
	base.Model = e.Model
	base.APIKey = e.APIKey
	base.BaseURL = e.BaseURL
	if base.MaxTokens <= 0 && e.MaxOutputTokens > 0 {
		base.MaxTokens = e.MaxOutputTokens
	}
	return base
}

// bindingFor / entryByID：registry nil 安全的读取封装。
func (f *ModelFactory) bindingFor(roleDefID string) (config.RoleBinding, bool) {
	if f.registry == nil {
		return config.RoleBinding{}, false
	}
	return f.registry.Binding(roleDefID)
}

func (f *ModelFactory) entryByID(id string) (types.ModelEntry, bool) {
	if f.registry == nil {
		return types.ModelEntry{}, false
	}
	return f.registry.ModelByID(id)
}

// checkRegistryReload 热更新检查：models.json mtime 变化则重载，并对缓存中每个角色
// 重算生效配置，配置变化（或解析失败）才删除缓存条目。文件损坏时保留旧数据继续服务。
// 轻量操作：文件未变时仅一次 stat。
func (f *ModelFactory) checkRegistryReload() {
	if f.registry == nil {
		return
	}
	changed, err := f.registry.MaybeReload()
	if err != nil || !changed {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.invalidateByRecomputeLocked()
}

// invalidateByRecomputeLocked 重算缓存中各条目的生效配置，变化（或解析失败）才删除。
// 组合键条目（roleID+thinkingCacheKeySep+thinking）按来源角色 roleID 重算后套回
// thinkingOverride 再比对——否则会话级思考强度客户端会在每次 models.json 触碰时误失效。
// 调用方需持有 f.mu 写锁。
func (f *ModelFactory) invalidateByRecomputeLocked() {
	for key, c := range f.models {
		roleID := c.roleID
		if roleID == "" {
			roleID = key // 兼容非常规写入路径：旧条目键即角色 ID
		}
		newCfg, err := f.resolveConfig(roleID)
		if err == nil && c.thinkingOverride != "" {
			newCfg.Thinking = c.thinkingOverride
		}
		if err != nil || newCfg != c.cfg {
			delete(f.models, key)
		}
	}
}

// WarmUp 预热常用模型（避免首次调用延迟）。
//
// 职责：在启动阶段提前构造 Meta/Domain 模型，避免首个请求承担构造开销。
// 参数：
//   - ctx: 上下文
//
// 返回：
//   - error: 任一预热失败时返回（含定位信息）
//
// 副作用：填充 models 缓存；可能触发底层 HTTP 连接池初始化。
// 并发安全：通过 GetModel 内部锁保证。
func (f *ModelFactory) WarmUp(ctx context.Context) error {
	// 预热 MetaAgent 模型
	if _, err := f.GetMetaModel(ctx); err != nil {
		return fmt.Errorf("warmup meta model: %w", err)
	}
	// 预热 DomainAgent 模型
	if _, err := f.GetDomainModel(ctx); err != nil {
		return fmt.Errorf("warmup domain model: %w", err)
	}
	// 预热轻量模型（历史总结/检索改写用）；未配置时回退 domain 已预热，此处可容错
	if _, err := f.GetLightweightModel(ctx); err != nil {
		return fmt.Errorf("warmup lightweight model: %w", err)
	}
	// 全部预热成功
	return nil
}

// LogStartupResolution 启动期打印每个可切换角色的生效模型（provider/model/思路档 +
// 是否配了 API Key），**不发任何网络请求**。
//
// 背景（2026-10-28）：启动不再做 LLM 连通性硬校验（模型可在应用内随时切换，单个模型
// 不可用不该阻断桌面服务起来）。为了让"哪个模型大概能用"在启动日志里仍可判断，这里
// 只做纯内存解析 + Key 有无的静态报告；真正的可用性由运行期调用/模型页连通性探测暴露。
func (f *ModelFactory) LogStartupResolution() {
	roles := f.SwitchableRoles()
	// 排序保证日志稳定（fixed_roles 顺序在 yaml 里可能被改动）。
	sort.Strings(roles)
	okCount := 0
	for _, roleID := range roles {
		cfg, err := f.resolveConfig(roleID)
		if err != nil {
			log.Printf("[bootstrap] [WARN] 模型解析失败 role=%s（可在模型页重新绑定后使用）: %v", roleID, err)
			continue
		}
		if cfg.Provider == "" || cfg.Model == "" {
			log.Printf("[bootstrap] [WARN] 模型未配置 role=%s（可在模型页选择模型）", roleID)
			continue
		}
		keyState := "missing"
		if cfg.APIKey != "" {
			keyState = "set"
			okCount++
		}
		log.Printf("[bootstrap] model role=%s provider=%s model=%s thinking=%s api_key=%s",
			roleID, cfg.Provider, cfg.Model, cfg.Thinking, keyState)
	}
	log.Printf("[bootstrap] 模型启动校验已跳过（只做静态解析，不做连通性探测）；可直接使用/可切换的角色 %d/%d——不可用的模型请在应用内模型页切换",
		okCount, len(roles))
}

// probePrompt 连通性探测用的最小化提示词（廉价，约 1 token）。
const probePrompt = "ping"

// VerifyConnectivity 启动期对每个已配置模型角色发起一次最小化真实 LLM 调用，验证可连通性。
//
// 职责（P0-1）：
//   - 候选角色 = meta/domain/lightweight + 每个 fixed_roles[].ID
//   - 按 (provider,model,apikey,baseURL) 去重：roles.yaml 多角色常共享同一后端，去重后仅探测一次
//   - APIKey 为空视为未配置，加入失败列表，不允许 Mock/无 key 跳过启动
//   - 每个唯一后端用 probeLLM 探测（3 次重试，短超时）
//   - 两阶段执行：第一阶段串行完成角色遍历/配置解析/去重（纯内存操作）；
//     第二阶段对每个唯一后端并行探测（每后端一个 goroutine），大幅缩短启动时间
//
// 参数：
//   - ctx: 上下文
//
// 返回：
//   - error: 任一角色不可达或未配置时返回聚合错误（列出全部失败角色），全部可达则返回 nil
//
// 副作用：可能触发 GetModel 缓存填充（与 WarmUp 重叠，幂等）。
// 并发安全：第二阶段并行探测中，每个 goroutine 持有独立的探测客户端
// （NewBladesClient 每次调用新建 provider，无共享可变状态），
// 失败结果通过互斥锁保护的 failed slice 汇总。
func (f *ModelFactory) VerifyConnectivity(ctx context.Context) error {
	// 候选角色列表：三个内置角色 + 全部固定角色
	roles := []string{"meta", "domain", "lightweight"}
	// 遍历固定角色配置，追加非空 ID
	for _, fr := range f.cfg.FixedRoles {
		if fr.ID != "" {
			roles = append(roles, fr.ID)
		}
	}

	// 收集所有失败角色的描述
	var failed []string

	// 第一阶段（串行，纯内存操作）：遍历角色、解析配置、按后端去重，
	// 收集每个唯一后端对应的 roleID 与 cfg，留待第二阶段并行探测。
	seen := make(map[string]bool)
	// 待探测的唯一后端列表
	type probeTarget struct {
		roleID string
		cfg    types.AgentModelConfig
	}
	var targets []probeTarget
	// 遍历每个候选角色
	for _, roleID := range roles {
		// 解析该角色的模型配置（含注册表合并；model_ref 缺失即失败）
		cfg, err := f.resolveConfig(roleID)
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", roleID, err))
			continue
		}
		// 严格启动：未配置 API Key 视为不可达，不跳过。
		if cfg.APIKey == "" {
			failed = append(failed, fmt.Sprintf("%s (api_key not configured)", roleID))
			// 跳过本次循环，继续检查下一个角色
			continue
		}
		// 用 \x00 拼接配置字段作为去重 key
		key := cfg.Provider + "\x00" + cfg.Model + "\x00" + cfg.APIKey + "\x00" + cfg.BaseURL
		// 若同一后端已加入待探测列表，则跳过
		if seen[key] {
			continue
		}
		// 标记该后端已收录
		seen[key] = true
		targets = append(targets, probeTarget{roleID: roleID, cfg: cfg})
	}

	// 第二阶段（并行）：对每个唯一后端各起一个 goroutine 执行探测，
	// 探测耗时从"各后端串行累加"降为"最慢单个后端"，缩短启动时间。
	var wg sync.WaitGroup
	// 保护并行追加 failed 的互斥锁
	var mu sync.Mutex
	for _, t := range targets {
		wg.Add(1)
		go func(t probeTarget) {
			defer wg.Done()
			// 构造一个 MaxTokens=1 的临时探测客户端：连通性探测只需模型"能应答"，
			// 用极小输出预算避免推理类模型（如 deepseek-v4-flash）为 "ping" 生成大段
			// reasoning 而拖慢/超时启动校验。正常 LLM 在 ~1s 内返回；错误配置（key/
			// 端点/模型名）通常在 <1s 内返回 4xx，仍能快速失败。
			probeCfg := t.cfg
			probeCfg.MaxTokens = 1
			// 创建临时探测客户端
			probeClient, err := NewBladesClient(ctx, probeCfg)
			if err != nil {
				// 构造失败计入失败列表
				mu.Lock()
				failed = append(failed, fmt.Sprintf("%s (构造失败: %v)", t.roleID, err))
				mu.Unlock()
				return
			}
			// 探测：整体 150s（容纳 3 次重试 ×30s 单次 + 退避 + 慢网关冷启动），单次 30s
			// deepseek-v4-flash 等推理类模型首包冷启动可能 >12s；gemini-flash 经
			// gemini-webapi 网关单呼实测 ~10s（2026-09-08），原 60s 总窗会截断重试链
			probeCtx, cancel := context.WithTimeout(ctx, 150*time.Second)
			// 发起最小化调用验证连通性
			if err := probeLLM(probeCtx, probeClient); err != nil {
				// 探测失败，记录失败原因
				mu.Lock()
				failed = append(failed, fmt.Sprintf("%s (model=%s: %v)", t.roleID, t.cfg.Model, err))
				mu.Unlock()
			}
			// 释放探测上下文
			cancel()
		}(t)
	}
	// 等待全部探测 goroutine 结束
	wg.Wait()

	// 若存在失败角色，返回聚合错误
	if len(failed) > 0 {
		return fmt.Errorf("LLM 连通性校验未通过: %s", strings.Join(failed, "; "))
	}
	// 全部通过
	return nil
}

// probeLLM 对已构造的探测客户端发起一次最小化调用（2 次重试，单次 30s），验证可连通性。
// 注：传入的 client 应已用 MaxTokens=1 构造，确保正常 LLM 快速应答。
//
// 参数：
//   - ctx: 上下文
//   - client: LLM 客户端
//
// 返回：nil 表示连通，非 nil 表示失败。
func probeLLM(ctx context.Context, client LLMClient) error {
	// 调用 retryGenerate 进行最多 3 次尝试（含退避）
	_, err, _ := retryGenerate(ctx, client, probePrompt, 30*time.Second)
	return err
}

// CallLightweightWithRetry 用轻量模型生成（带 3 次重试）。
//
// 设计意图（P0-1）：reflectOnResult / summarizeHistoryForGoal 等轻量直连 callers
// 原本绕过 tracker 直调 llm.Generate 无重试；统一收敛到本方法，落实"轻量级总结模型优化"。
// per-attempt 超时 30s，整体取消由 ctx 控制。
//
// 决策固化（TODO #33）：本方法走流式累积（retryStreamGenerate）——方舟 coding 端点
// 对"可能超过 10 分钟的操作"拒绝非流式 POST（2026-08-10 事故：5 组 Generate
// exhausted retries，打捞/摘要/事实提取全挂降级），流式是长任务端点的事实要求；
// 非流式仅作为客户端无流式实现（测试 fake）时的回退。
//
// 参数：
//   - ctx: 上下文
//   - prompt: 提示词
//
// 返回：
//   - string: 模型回复
//   - error: 调用错误
func (f *ModelFactory) CallLightweightWithRetry(ctx context.Context, prompt string) (string, error) {
	// 获取轻量模型客户端
	llm, err := f.GetLightweightModel(ctx)
	if err != nil {
		// 获取失败直接返回错误
		return "", err
	}
	// 流式累积 + 重试，单次超时 30 秒
	start := time.Now()
	resp, meta, err, _ := retryStreamGenerate(ctx, llm, prompt, 30*time.Second)
	// 写 session_logs（同普通调用 schema，Meta.layer=lightweight 可区分）；
	// 补齐评测耗时归因缺口：轻量调用此前不产生 llm_input/llm_output 记录。
	f.logLightweightCall(ctx, prompt, resp, meta, err, time.Since(start))
	return resp, err
}

// CallDecisionWithRetry 用决策层模型生成（带 3 次重试）（TODO #23）。
// 与 CallLightweightWithRetry 同构：流式累积（方舟 coding 端点拒非流式）+ 30s 单次超时；
// 模型槽位走 "decision"（roles.yaml decision_model，未配置回退 lightweight）；
// 调用日志 Meta.layer=decision（logLightweightCall 同款 schema，layer 区分归因）。
//
// 参数：
//   - ctx: 上下文
//   - prompt: 提示词
//
// 返回：
//   - string: 模型回复
//   - error: 调用错误（调用方 fail-open 回退现状行为，决策层故障不阻塞链路）
func (f *ModelFactory) CallDecisionWithRetry(ctx context.Context, prompt string) (string, error) {
	llm, err := f.GetModel(ctx, "decision")
	if err != nil {
		return "", err
	}
	start := time.Now()
	resp, meta, err, _ := retryStreamGenerate(ctx, llm, prompt, 30*time.Second)
	f.logDecisionCall(ctx, prompt, resp, meta, err, time.Since(start))
	return resp, err
}

// logDecisionCall 决策层调用落 session_logs（Meta.layer=decision 可区分归因）。
// ctx 未携带会话 logger（启动期/无会话场景）时跳过，不影响主流程。
func (f *ModelFactory) logDecisionCall(ctx context.Context, prompt, resp string, meta map[string]any, callErr error, dur time.Duration) {
	lg := logger.FromContext(ctx)
	if lg == nil {
		return
	}
	if callErr != nil {
		resp = "[ERROR] " + callErr.Error() + "\n" + resp
	}
	var cacheHit, cacheMiss int
	if meta != nil {
		if v, ok := meta["cache_hit_tokens"].(int64); ok {
			cacheHit = int(v)
		}
		if v, ok := meta["cache_miss_tokens"].(int64); ok {
			cacheMiss = int(v)
		}
	}
	cfg, _ := f.resolveConfig("decision")
	lg.LLMCall(ctx, logger.LLMCallRecord{
		Agent:           "decision",
		Model:           cfg.Model,
		Prompt:          prompt,
		Response:        resp,
		InputTokens:     EstimateTokens(prompt),
		OutputTokens:    EstimateTokens(resp),
		CacheHitTokens:  cacheHit,
		CacheMissTokens: cacheMiss,
		LatencyMs:       int(dur.Milliseconds()),
		Meta:            map[string]any{"layer": "decision"},
	})
}

// logLightweightCall 把一次轻量 LLM 调用写入 session_logs（复用 Logger.LLMCall 路径）。
// ctx 未携带会话 logger（启动期/无会话场景）时跳过，不影响主流程。
// 模型名取 LightweightResolution 的解析结果（与 GetLightweightModel 同一解析逻辑）；
// token 为估算值（轻量链路走流式累积，blades.TokenUsage 未透传），
// 但缓存命中/未命中 token 经流式末块 Metadata 透传（cache_hit/miss_tokens，TODO #40），
// 使轻量调用（事件摘要/打捞/L2 仲裁）纳入缓存命中率统计。
func (f *ModelFactory) logLightweightCall(ctx context.Context, prompt, resp string, meta map[string]any, callErr error, dur time.Duration) {
	lg := logger.FromContext(ctx)
	if lg == nil {
		return
	}
	if callErr != nil {
		resp = "[ERROR] " + callErr.Error() + "\n" + resp
	}
	var cacheHit, cacheMiss int
	if meta != nil {
		if v, ok := meta["cache_hit_tokens"].(int64); ok {
			cacheHit = int(v)
		}
		if v, ok := meta["cache_miss_tokens"].(int64); ok {
			cacheMiss = int(v)
		}
	}
	cfg, _ := f.LightweightResolution()
	lg.LLMCall(ctx, logger.LLMCallRecord{
		Agent:           "lightweight",
		Model:           cfg.Model,
		Prompt:          prompt,
		Response:        resp,
		InputTokens:     EstimateTokens(prompt),
		OutputTokens:    EstimateTokens(resp),
		CacheHitTokens:  cacheHit,
		CacheMissTokens: cacheMiss,
		LatencyMs:       int(dur.Milliseconds()),
		Meta:            map[string]any{"layer": "lightweight"},
	})
}

// LightweightResolution 返回轻量模型解析结果与来源，供启动日志排查配置加载。
// 2026-08-10 事故：roles.yaml 配 lightweight_model.model=deepseek-v4-flash，
// 但运行时重试日志 provider=glm-5.2（=domain 模型）——生效配置与磁盘现值不一致
// （配置晚于会话加载 / CWD 路径漂移），启动时打印解析结果可当场暴露此类漂移。
// 来源："binding"（models.json role_bindings 覆写）/ "direct" / "fallback-domain"。
func (f *ModelFactory) LightweightResolution() (cfg types.AgentModelConfig, source string) {
	if _, ok := f.bindingFor("lightweight"); ok {
		source = "binding"
	} else if f.cfg.LightweightModel.Model != "" || f.cfg.LightweightModel.ModelRef != "" {
		source = "direct"
	} else {
		source = "fallback-domain"
	}
	cfg, _ = f.resolveConfig("lightweight")
	return cfg, source
}

// ModelStatus 角色当前生效模型的状态摘要（目录展示用，不含 api_key）。
type ModelStatus struct {
	Provider string   // 连接供应方
	Model    string   // 模型名
	ModelID  string   // 生效来源条目 ID（绑定或 model_ref）；内联配置为空
	Thinking string   // 生效思考档位（原始值）
	Bound    bool     // 是否存在运行时绑定（role_bindings）
	Fallback []string // 已配置的备胎链（无绑定/未配置为空）
}

// SwitchableRoles 返回可动态切换模型的角色 ID 列表：
// meta / domain / lightweight + 全部 fixed_roles[].id。动态角色不在范围内。
func (f *ModelFactory) SwitchableRoles() []string {
	roles := []string{"meta", "domain", "lightweight"}
	for _, fr := range f.cfg.FixedRoles {
		if fr.ID != "" {
			roles = append(roles, fr.ID)
		}
	}
	return roles
}

// CurrentModelInfo 返回角色当前生效的模型状态（含绑定/model_ref 来源，不含 api_key）。
// 供 StatusHandler 与模型目录展示；unknown roleID 按默认解析链返回（Bound=false）。
func (f *ModelFactory) CurrentModelInfo(roleID string) (ModelStatus, error) {
	f.checkRegistryReload()
	_, bound := f.bindingFor(roleID)
	cfg, err := f.resolveConfig(roleID)
	if err != nil {
		return ModelStatus{}, err
	}
	st := ModelStatus{Provider: cfg.Provider, Model: cfg.Model, Thinking: cfg.Thinking, Bound: bound}
	if b, ok := f.bindingFor(roleID); ok {
		st.ModelID = b.ModelID
		st.Fallback = append([]string(nil), b.Fallback...)
	} else if cfg.ModelRef != "" {
		st.ModelID = cfg.ModelRef
	}
	return st, nil
}

// SwitchModel 把角色切换到指定模型条目并可选覆盖思考强度（运行时动态切换核心入口）。
//
// 流程：串行锁 → 热更新检查 → 校验 → 同绑定短路 → 连通性探测（fail-closed，
// 失败三处全不动）→ 先持久化 models.json role_bindings 再失效客户端缓存。
//
// 行为参数语义：切换只换连接参数（registry 条目），角色的 temperature/max_tokens
// 保留；thinking 非空时作为该角色的持久思考档覆盖（空 = 回落角色配置）。
//
// 生效语义：下一个 LLM 客户端获取点生效——domain/叶子下一次派发、lightweight/judge
// 下一次调用、meta 下一会话（provider 每会话注入一次）；进行中任务不中断。
//
// 返回生效的模型配置；错误时状态不变。
func (f *ModelFactory) SwitchModel(ctx context.Context, roleID, modelID, thinking string) (types.AgentModelConfig, error) {
	f.switchMu.Lock()
	defer f.switchMu.Unlock()

	// 校验角色可切换
	if !f.isSwitchableRole(roleID) {
		return types.AgentModelConfig{}, fmt.Errorf("role %q 不支持动态切换模型", roleID)
	}
	// 热更新检查（switchMu 下，防切换到刚被删掉的条目）
	f.checkRegistryReload()
	// 校验目标条目存在
	entry, ok := f.entryByID(modelID)
	if !ok {
		return types.AgentModelConfig{}, fmt.Errorf("模型 %q 不在模型注册表中", modelID)
	}
	// 同绑定短路（目标模型与思考档均已生效则无操作）
	if b, ok := f.bindingFor(roleID); ok && b.ModelID == modelID && b.Thinking == thinking {
		return f.resolveConfig(roleID)
	}
	// 角色不在条目允许表内则拒绝（selectable_roles 白名单；绑定/model_ref 不受限）。
	if !entry.SwitchableFor(roleID) {
		return types.AgentModelConfig{}, fmt.Errorf("模型 %q 仅限角色 %v 切换使用，角色 %q 不可选用", modelID, entry.SelectableRoles, roleID)
	}

	// 计算切换后的生效配置：角色行为参数 + 目标条目连接参数 + 思考覆盖
	newCfg := applyModelEntry(f.resolveBaseConfig(roleID), entry)
	if thinking != "" {
		newCfg.Thinking = thinking
	}
	if newCfg.APIKey == "" {
		return types.AgentModelConfig{}, fmt.Errorf("模型 %q 未配置 api_key", modelID)
	}
	// 连通性探测（锁外网络 IO；MaxTokens=1 最小化开销，参照启动期 VerifyConnectivity）
	probeCfg := newCfg
	probeCfg.MaxTokens = 1
	probeCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := f.probe(probeCtx, probeCfg); err != nil {
		return types.AgentModelConfig{}, fmt.Errorf("模型 %q 连通性探测失败，保持原模型: %w", modelID, err)
	}

	// 先持久化绑定（失败则内存不动，无半状态）
	if err := f.registry.SetBinding(roleID, modelID, thinking); err != nil {
		return types.AgentModelConfig{}, fmt.Errorf("持久化模型绑定失败，保持原模型: %w", err)
	}

	// 失效缓存：重算所有缓存角色的生效配置，变化才删（覆盖 lightweight-domain 回退边）
	f.invalidateChangedClients()
	return newCfg, nil
}

// AddModel 新增模型条目到注册表并落盘（TUI /model 表单与 Web 新增对话框共用）。
// id 为空时由 model 名 slug 化生成并自动去重（TUI 表单无 id 字段）。
func (f *ModelFactory) AddModel(entry types.ModelEntry) error {
	f.switchMu.Lock()
	defer f.switchMu.Unlock()
	if f.registry == nil {
		return fmt.Errorf("模型注册表未启用")
	}
	if entry.ID == "" {
		entry.ID = f.generateModelID(entry.Model)
	}
	if err := f.registry.Add(entry); err != nil {
		return err
	}
	// 单模型即用（2026-11-18）：meta 尚未绑定且它的 model_ref 也解析不到时，把 meta
	// 自动绑到刚新增的条目（其余角色按“未设置即跟随 meta”解析）。绑定落盘后即使以后
	// 再加第二条模型，meta 也不会因为“唯一模型没了”而重新变成无模型可用。
	if f.metaNeedsAutoBinding() {
		if err := f.registry.SetBinding("meta", entry.ID, ""); err != nil {
			return fmt.Errorf("自动绑定 meta 失败（模型已新增 %s）: %w", entry.ID, err)
		}
	}
	f.invalidateChangedClients()
	return nil
}

// UpdateModel 编辑既有模型条目（Web/TUI 模型编辑对话框）：
// id 不可变（role_bindings / model_ref 以此引用）；api_key 留空 = 保留旧值——
// 视图层（GET /api/models）本就不下发密钥，若把空值落盘会把绑定该条目的角色全部打断。
// 连接参数（provider/model/base_url）变更对既有绑定即时生效（缓存失效后下一次调用解析新值）。
func (f *ModelFactory) UpdateModel(entry types.ModelEntry) error {
	f.switchMu.Lock()
	defer f.switchMu.Unlock()
	if f.registry == nil {
		return fmt.Errorf("模型注册表未启用")
	}
	if entry.ID == "" {
		return fmt.Errorf("模型 id 不能为空")
	}
	old, ok := f.registry.ModelByID(entry.ID)
	if !ok {
		return fmt.Errorf("模型 %q 不在模型注册表中", entry.ID)
	}
	if entry.APIKey == "" {
		entry.APIKey = old.APIKey
	}
	if err := f.registry.Update(entry); err != nil {
		return err
	}
	f.invalidateChangedClients()
	return nil
}

// RoleApplyResult 一键全局应用中单个角色的结果（status: ok / skipped / error）。
type RoleApplyResult struct {
	RoleID string `json:"role_id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// ApplyModelToAllRoles 一键把全部可切换角色绑定到同一模型条目（含思考档覆盖）。
//
// 与逐角色 SwitchModel 的区别：同一模型的连通性探测只做一次（逐角色探测同一端点
// 是纯浪费，8 个角色就是 8 次 60s 上限的等待），探测失败 fail-closed 一个角色都不动；
// 探测通过后逐角色写绑定——selectable_roles 白名单外的角色记 skipped，
// 单角色落盘失败记 error 继续，结果逐项返回，不把部分失败伪装成全成功。
func (f *ModelFactory) ApplyModelToAllRoles(ctx context.Context, modelID, thinking string) ([]RoleApplyResult, error) {
	f.switchMu.Lock()
	defer f.switchMu.Unlock()
	if f.registry == nil {
		return nil, fmt.Errorf("模型注册表未启用")
	}
	f.checkRegistryReload()
	entry, ok := f.entryByID(modelID)
	if !ok {
		return nil, fmt.Errorf("模型 %q 不在模型注册表中", modelID)
	}
	if entry.APIKey == "" {
		return nil, fmt.Errorf("模型 %q 未配置 api_key", modelID)
	}
	// 探测一次（参照 SwitchModel 的 fail-closed 语义；MaxTokens=1 最小化开销）。
	probeCfg := applyModelEntry(f.resolveBaseConfig("domain"), entry)
	if thinking != "" {
		probeCfg.Thinking = thinking
	}
	probeCfg.MaxTokens = 1
	probeCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := f.probe(probeCtx, probeCfg); err != nil {
		return nil, fmt.Errorf("模型 %q 连通性探测失败，全部角色保持原绑定: %w", modelID, err)
	}
	roles := f.SwitchableRoles()
	results := make([]RoleApplyResult, 0, len(roles))
	for _, roleID := range roles {
		if !entry.SwitchableFor(roleID) {
			results = append(results, RoleApplyResult{RoleID: roleID, Status: "skipped", Error: "不在该模型的可选角色白名单"})
			continue
		}
		if err := f.registry.SetBinding(roleID, modelID, thinking); err != nil {
			results = append(results, RoleApplyResult{RoleID: roleID, Status: "error", Error: err.Error()})
			continue
		}
		results = append(results, RoleApplyResult{RoleID: roleID, Status: "ok"})
	}
	f.invalidateChangedClients()
	return results, nil
}

// metaNeedsAutoBinding 报告 meta 是否处于“没有模型可用”状态：无绑定、无内联连接、
// 且 model_ref 解析不到（或未填）。用于新增模型后的自动绑定。
func (f *ModelFactory) metaNeedsAutoBinding() bool {
	if f.registry == nil {
		return false
	}
	if _, ok := f.registry.Binding("meta"); ok {
		return false
	}
	base := f.resolveBaseConfig("meta")
	if base.Model != "" {
		return false
	}
	if base.ModelRef != "" {
		if _, ok := f.entryByID(base.ModelRef); ok {
			return false
		}
	}
	return true
}

// generateModelID 由 model 名生成条目 ID（小写、非法字符转 -），与注册表已有条目
// 冲突时追加 -2/-3 后缀。调用方需持 switchMu（或单线程路径）。
func (f *ModelFactory) generateModelID(modelName string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(modelName)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = "model"
	}
	if _, taken := f.registry.ModelByID(base); !taken {
		return base
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-%d", base, i)
		if _, taken := f.registry.ModelByID(candidate); !taken {
			return candidate
		}
	}
}

// RegistryModels 返回模型注册表清单副本（目录展示用）；registry 未启用返回 nil。
// RegistryModels 返回模型注册表清单副本（目录展示用）；registry 未启用返回 nil。
// 先做一次热更新检查：手改 models.json 后目录接口也要立即看到（否则页面停在旧清单）。
func (f *ModelFactory) RegistryModels() []types.ModelEntry {
	if f.registry == nil {
		return nil
	}
	f.checkRegistryReload()
	return f.registry.Models()
}

// invalidateChangedClients 重算缓存中各角色的生效配置，变化（或解析失败）才删除缓存。
// 调用方需已持有 switchMu 或在单线程切换路径中；内部短持 f.mu 写锁。
func (f *ModelFactory) invalidateChangedClients() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.invalidateByRecomputeLocked()
}

// probe 执行切换前连通性探测；probeHook 非空用注入实现，否则默认临时客户端。
func (f *ModelFactory) probe(ctx context.Context, probeCfg types.AgentModelConfig) error {
	if f.probeHook != nil {
		return f.probeHook(ctx, probeCfg)
	}
	client, err := NewBladesClient(ctx, probeCfg)
	if err != nil {
		return err
	}
	return probeLLM(ctx, client)
}
