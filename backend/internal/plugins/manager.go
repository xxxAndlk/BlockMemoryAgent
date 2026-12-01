package plugins

// manager.go 实现插件管理器（设计文档 §4）：
//   - 注册表 map[string]*instance（RWMutex），instance 记录插件 + 状态机；
//   - Enable：Init → Start → 注册工具；失败回滚（已注册工具摘除）；
//   - Disable：先 Unregister 全部工具，再 Stop；
//   - 断线降级：mcp 桥经生命周期回调把状态置 degraded + 自动摘除，重连成功恢复；
//   - Reload：重读 plugins.yaml + 重扫 plugins.d/，差异应用（仿 soul.Loader.Reload）。

import (
	"context"     // 生命周期上下文
	"fmt"         // 错误包装
	"log/slog"    // 结构化日志
	"reflect"     // 配置差异比对
	"sort"        // TopLevelTools 稳定排序
	"strings"     // 错误文案拼接
	"sync"        // 注册表锁
	"time"        // 后台拉起 Docker 的等待窗口

	"github.com/blockmemory/agent/backend/internal/config"  // 插件配置
	"github.com/blockmemory/agent/backend/internal/domain/tool" // 工具挂载目标
	"github.com/blockmemory/agent/backend/internal/plugins/bundle" // bundle 目录包展开
	"github.com/blockmemory/agent/backend/internal/skill" // bundle skill 注入
	"github.com/blockmemory/agent/backend/pkg/types" // Skill 类型
)

// MCPFactory 构造 mcp kind 插件实例。
// 由 bootstrap 注入 mcpbridge.NewFromSettings（plugins 包不直接依赖 MCP SDK）；
// 测试可注入 fake 工厂。
type MCPFactory func(id string, settings map[string]any, deps Deps) (Plugin, error)

// Option 配置 Manager。
type Option func(*Manager)

// WithLogger 注入结构化日志器。
func WithLogger(l *slog.Logger) Option { return func(m *Manager) { m.logger = l } }

// WithConfigDir 设置 plugins.yaml 所在目录（与 config.yaml 同目录惯例）。
func WithConfigDir(dir string) Option { return func(m *Manager) { m.configDir = dir } }

// WithBundlesDir 设置 plugins.d/ 目录（外部插件包扫描目录）。
func WithBundlesDir(dir string) Option { return func(m *Manager) { m.bundlesDir = dir } }

// WithSkillPool 注入 skill 池（bundle 插件包的 SKILL.md 条目注入目标）。
func WithSkillPool(p *skill.Pool) Option { return func(m *Manager) { m.skillPool = p } }

// WithWorkDir 设置 Agent 工作目录（透传 Deps）。
func WithWorkDir(dir string) Option { return func(m *Manager) { m.workDir = dir } }

// WithMCPFactory 注入 mcp kind 插件工厂。
func WithMCPFactory(f MCPFactory) Option { return func(m *Manager) { m.mcpFactory = f } }

// WithConfig 直接注入配置（测试用；跳过文件加载）。
func WithConfig(cfg *config.PluginsConfig) Option { return func(m *Manager) { m.cfg = cfg } }

// WithAsyncEnable 开启异步预热：Load 时实例表（loadDesired+createInstance，
// 纯内存操作）仍同步建好，enable 阶段放后台 goroutine 并行执行，Load 立即返回
//（CLI 启动不被 docker/stdio/http 握手拖慢）。Reload 不受此开关影响，保持同步。
func WithAsyncEnable(on bool) Option { return func(m *Manager) { m.asyncEnable = on } }

// instance 是单个插件的运行时记录。
type instance struct {
	id       string
	plugin   Plugin
	manifest Manifest
	config   config.PluginConfig

	lock  sync.Mutex // 串行化 Enable/Disable/生命周期回调对同一实例的操作
	state State
	tools []tool.Tool
	lastErr string

	cancel context.CancelFunc // Enable 时创建的生命周期 ctx（Disable 时取消，桥重连循环据此退出）
}

// Info 是管理 API 输出的插件视图。
type Info struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version,omitempty"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind"`
	State       State  `json:"state"`
	Enabled     bool   `json:"enabled"`
	Tools       []string `json:"tools,omitempty"`
	URL         string   `json:"url,omitempty"`
	Roles       []string `json:"roles,omitempty"`
	MissingEnv  []string `json:"missing_env,omitempty"`
	LastError   string `json:"last_error,omitempty"`
}

// Manager 是插件注册表 + 状态机。
type Manager struct {
	registry *tool.Registry

	mu        sync.RWMutex
	instances map[string]*instance
	builtins  map[string]Plugin // 程序化注册的 builtin 插件（kind=builtin）
	cfg       *config.PluginsConfig
	bundleSkills map[string][]*types.Skill // 目录名 → 已注入 skill（Reload 差异摘除）

	configDir  string
	bundlesDir string
	skillPool  *skill.Pool
	logger     *slog.Logger
	workDir    string
	mcpFactory MCPFactory

	// asyncEnable 异步预热开关（见 WithAsyncEnable）。
	asyncEnable bool
	// warmupDone 异步预热批次完成信号（close 即完成）；同步模式恒为 nil。
	warmupDone chan struct{}

	// installMu 串行化 Install/回滚（持久化 + 实例变更复合操作，TODO #51）。
	installMu sync.Mutex
	// searchCache 是 Search 的条目缓存（plugin_install 按 ID 解析安装用，TODO #51）。
	searchCacheMu sync.Mutex
	searchCache   map[string]CatalogEntry
}

// NewManager 创建插件管理器。
func NewManager(registry *tool.Registry, opts ...Option) *Manager {
	m := &Manager{
		registry:     registry,
		instances:     make(map[string]*instance),
		builtins:      make(map[string]Plugin),
		bundleSkills:  make(map[string][]*types.Skill),
		searchCache:   make(map[string]CatalogEntry),
		logger:        slog.Default(),
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// RegisterBuiltin 程序化注册 builtin kind 插件（编译进二进制的进程内插件）。
func (m *Manager) RegisterBuiltin(p Plugin) {
	if p == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.builtins[p.Manifest().ID] = p
}

// Load 装载配置 + 扫描 bundles，构造实例表（全部停在 registered 态），
// 并自动 enable 配置 enabled: true 的插件。启动期调用；Reload 复用同一套差异应用。
// 异步预热模式（WithAsyncEnable）下 enable 阶段在后台并行执行，Load 立即返回。
func (m *Manager) Load(ctx context.Context) error {
	desired, err := m.loadDesired()
	if err != nil {
		return err
	}
	m.applyDesired(ctx, desired)
	if m.asyncEnable {
		m.enableDesiredAsync(desired)
	} else {
		m.enableDesired(ctx, desired)
	}
	return nil
}

// Reload 重读 plugins.yaml + 重扫 plugins.d/ 并差异应用（设计文档 §5 管理 API）。
// 保持同步语义：HTTP 热重载返回前差异（含 enable）已全部生效，不受异步预热开关影响。
func (m *Manager) Reload(ctx context.Context) error {
	desired, err := m.loadDesired()
	if err != nil {
		return err
	}
	m.applyDesired(ctx, desired)
	m.enableDesired(ctx, desired)
	return nil
}

// loadDesired 构建期望插件表：yaml 条目 + bundle 展开条目（yaml 覆盖 bundle 派生）。
func (m *Manager) loadDesired() (map[string]config.PluginConfig, error) {
	desired := map[string]config.PluginConfig{}

	// 1. plugins.yaml（或注入的配置）：配置目录非空时每次都重读磁盘
	//（Reload 语义：磁盘改动生效；注入配置仅测试用，不设目录）。
	var cfg *config.PluginsConfig
	if m.configDir != "" {
		var err error
		cfg, err = config.LoadPluginsConfig(configPath(m.configDir))
		if err != nil {
			return nil, err
		}
	} else {
		cfg = m.cfg
	}
	m.mu.Lock()
	m.cfg = cfg
	m.mu.Unlock()
	if cfg != nil {
		for id, pc := range cfg.Plugins {
			desired[id] = pc
		}
	}

	// 1.5 plugins.installed.yaml（plugin_install 工具自动写入，TODO #51）：
	// 仅补 plugins.yaml 未声明的 ID（手工条目优先，installed 是机器写入的补充层）。
	if m.configDir != "" {
		installed, err := loadInstalled(m.configDir)
		if err != nil {
			m.logger.Warn("plugins.installed.yaml 读取失败", "err", err)
		} else {
			for id, pc := range installed.Plugins {
				if _, ok := desired[id]; !ok {
					desired[id] = pc
				}
			}
		}
	}
	// builtin 插件：程序化注册即装载（enabled 缺省 false，需 yaml 显式开启）。
	m.mu.RLock()
	for id := range m.builtins {
		if _, ok := desired[id]; !ok {
			desired[id] = config.PluginConfig{Kind: "builtin"}
		}
	}
	m.mu.RUnlock()

	// 2. plugins.d/ bundle 展开
	if m.bundlesDir != "" {
		bundles, errs := bundle.Scan(m.bundlesDir)
		for _, e := range errs {
			m.logger.Warn("plugins.d 扫描警告", "err", e)
		}
		// 新目录的 skill 先注入（幂等），消失目录的 skill 摘除。
		m.syncBundleSkills(bundles)
		for _, b := range bundles {
			// 目录级启停：plugins.yaml 中 kind=bundle 且键=目录名、enabled=false 时整包禁用。
			if pc, ok := desired[b.Dir]; ok && pc.Kind == "bundle" && !pc.Enabled() {
				continue
			}
			for _, s := range b.Servers {
				id := bundlePluginID(b.Dir, s.Name)
				base := bundleServerSettings(s)
				// yaml 同 ID 条目覆盖 bundle 派生值（如禁用一个 server）。
				if pc, ok := desired[id]; ok {
					merged := mergeSettings(base, pc.Settings)
					pc.Settings = merged
					if pc.Kind == "" {
						pc.Kind = "mcp"
					}
					desired[id] = pc
					continue
				}
				desired[id] = config.PluginConfig{
					Kind:       "mcp",
					EnabledFlag: boolPtr(true), // bundle 插件默认启用
					Settings:   base,
				}
			}
			// bma-plugin.json 展开出的 process 插件：与 .mcp.json 同一注册管线
			//（ID 规则 bundle/<目录>/<id>、yaml 同 ID 覆盖、默认启用均一致）。
			for _, pr := range b.Processes {
				id := bundlePluginID(b.Dir, pr.ID)
				base := bundleProcessSettings(b, pr)
				if pc, ok := desired[id]; ok {
					merged := mergeSettings(base, pc.Settings)
					pc.Settings = merged
					if pc.Kind == "" {
						pc.Kind = string(KindProcess)
					}
					desired[id] = pc
					continue
				}
				desired[id] = config.PluginConfig{
					Kind:       string(KindProcess),
					EnabledFlag: boolPtr(true), // bundle 插件默认启用
					Settings:   base,
				}
			}
		}
	}
	return desired, nil
}

// applyDesired 差异应用：创建/替换/移除实例（纯内存操作，同步完成）；
// enable 阶段由调用方选择同步（enableDesired）或异步并行（enableDesiredAsync）。
func (m *Manager) applyDesired(ctx context.Context, desired map[string]config.PluginConfig) {
	// 第一轮：收集消失的与配置变更的实例（配置 DeepEqual 比对）。
	m.mu.RLock()
	var toRemove, toReplace []string
	for id, inst := range m.instances {
		pc, ok := desired[id]
		if !ok {
			toRemove = append(toRemove, id)
			continue
		}
		if !reflect.DeepEqual(inst.config, pc) {
			toReplace = append(toReplace, id)
		}
	}
	m.mu.RUnlock()

	// 第二轮：停用并移除（含替换旧实例）。
	for _, id := range append(toRemove, toReplace...) {
		if err := m.Disable(ctx, id); err != nil {
			m.logger.Warn("插件移除失败", "plugin", id, "err", err)
		}
		m.mu.Lock()
		delete(m.instances, id)
		m.mu.Unlock()
	}

	// 第三轮：新建 desired 中缺失的实例（含刚被替换移除的）。
	m.mu.RLock()
	var toCreate []struct {
		id string
		pc config.PluginConfig
	}
	for id, pc := range desired {
		if _, ok := m.instances[id]; !ok {
			toCreate = append(toCreate, struct {
				id string
				pc config.PluginConfig
			}{id, pc})
		}
	}
	m.mu.RUnlock()
	for _, c := range toCreate {
		if err := m.createInstance(c.id, c.pc); err != nil {
			m.logger.Error("插件装载失败", "plugin", c.id, "err", err)
			continue
		}
	}
}

// enableDesired 同步串行 enable 期望运行的插件（失败仅记录，不阻断启动/重载）。
func (m *Manager) enableDesired(ctx context.Context, desired map[string]config.PluginConfig) {
	for id, pc := range desired {
		if pc.Enabled() {
			if err := m.Enable(ctx, id); err != nil {
				m.logger.Warn("插件自动启用失败", "plugin", id, "err", err)
			}
		}
	}
}

// enableDesiredAsync 异步并行预热：后台 goroutine 内用 WaitGroup 每插件并行 Enable
//（docker/stdio/http 握手互不阻塞），单个失败仅记日志（与同步路径同语义），
// 全部完成后打一条汇总日志并关闭 warmupDone。
// ctx 派生自 context.Background()：启动流程的 ctx 可能被提前 cancel，
// 插件预热不能跟着死（对齐 Enable 内 lifecycleCtx 的做法，见 Enable）。
func (m *Manager) enableDesiredAsync(desired map[string]config.PluginConfig) {
	done := make(chan struct{})
	m.mu.Lock()
	m.warmupDone = done
	m.mu.Unlock()
	go func() {
		defer close(done)
		ctx := context.Background()
		var wg sync.WaitGroup
		for id, pc := range desired {
			if !pc.Enabled() {
				continue
			}
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				if err := m.Enable(ctx, id); err != nil {
					m.logger.Warn("插件自动启用失败", "plugin", id, "err", err)
				}
			}(id)
		}
		wg.Wait()
		// 汇总：以实例当前状态为准列出就绪/失败清单。
		var ready, failed []string
		for id, pc := range desired {
			if !pc.Enabled() {
				continue
			}
			inst := m.getInstance(id)
			if inst == nil {
				failed = append(failed, id)
				continue
			}
			inst.lock.Lock()
			ok := inst.state == StateRunning
			inst.lock.Unlock()
			if ok {
				ready = append(ready, id)
			} else {
				failed = append(failed, id)
			}
		}
		sort.Strings(ready)
		sort.Strings(failed)
		m.logger.Info("插件异步预热完成", "ready", ready, "failed", failed)
		// 因 Docker 引擎缺失而失败的插件：后台拉起 Docker（最多 3 次尝试），
		// 就绪后自动重新启用——用户不用手动干预，插件能力自己回来。
		m.retryDockerPlugins(failed)
	}()
}

// transportOf 取插件 settings 的 transport（与 mcpbridge.FromSettings 解析一致：
// 缺省 stdio）。plugins 包不能 import mcpbridge（会成环），这里只读原始键。
func transportOf(settings map[string]any) string {
	if settings == nil {
		return "stdio"
	}
	if t, ok := settings["transport"].(string); ok && t != "" {
		return t
	}
	return "stdio"
}

// retryDockerPlugins 后台拉起 Docker 引擎并重新启用依赖它的插件。
//
// 为什么放后台：插件启用发生在启动预热里，预热完成前首个会话要等它才能预挂
// 顶层工具——在这里同步等 Docker 启动会把整个应用起步拖慢（分钟级）。
// 于是启用路径只做**快速探测**（缺引擎即降级），拉起交给本 goroutine。
//
// 用户也可以在插件页点「启动 Docker」（POST /api/plugins/docker/start），
// 那条路径同步等待并立即重载插件。
func (m *Manager) retryDockerPlugins(failed []string) {
	dockerPlugins := make([]string, 0, len(failed))
	for _, id := range failed {
		inst := m.getInstance(id)
		if inst == nil {
			continue
		}
		if transportOf(inst.config.Settings) == "docker" {
			dockerPlugins = append(dockerPlugins, id)
		}
	}
	if len(dockerPlugins) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		m.logger.Info("Docker 引擎缺失，后台尝试拉起", "plugins", dockerPlugins)
		if err := EnsureDockerEngine(ctx, DockerLaunchAttempts); err != nil {
			m.logger.Warn("Docker 引擎仍不可用，相关插件保持降级（可在插件页手动重试）",
				"plugins", dockerPlugins, "err", err)
			return
		}
		for _, id := range dockerPlugins {
			if err := m.Enable(ctx, id); err != nil {
				m.logger.Warn("Docker 就绪后插件仍启用失败", "plugin", id, "err", err)
				continue
			}
			m.logger.Info("Docker 就绪，插件已自动恢复", "plugin", id)
		}
	}()
}

// WaitWarmup 阻塞至启动期异步预热完成；同步模式/未开启预热时立即返回。
// 供顶层必备工具预挂等消费方在预热窗口内等待首批插件就绪（对齐同步 Load 的旧语义）。
func (m *Manager) WaitWarmup() {
	m.mu.RLock()
	done := m.warmupDone
	m.mu.RUnlock()
	if done != nil {
		<-done
	}
}

// createInstance 按配置构造插件实例（registered 态）；失败返回错误。
func (m *Manager) createInstance(id string, pc config.PluginConfig) error {
	var plugin Plugin
	var err error
	deps := Deps{Logger: m.logger, Config: pc.Settings, WorkDir: m.workDir}
	switch pc.Kind {
	case "mcp":
		if m.mcpFactory == nil {
			return fmt.Errorf("插件 %q: kind=mcp 但 mcp 工厂未注入（bootstrap 未装配 mcpbridge）", id)
		}
		plugin, err = m.mcpFactory(id, pc.Settings, deps)
		if err != nil {
			return err
		}
	case "builtin":
		p, ok := m.builtins[id]
		if !ok {
			return fmt.Errorf("插件 %q: 未知 builtin 插件（未程序化注册）", id)
		}
		plugin = p
	case "service":
		// Docker 长驻 HTTP 服务（无工具注入），plugins 包内直接构造，无需工厂。
		plugin = newServicePlugin(id, pc.Settings, m.logger)
	case "process":
		// 宿主机长驻进程（无工具注入），plugins 包内直接构造，无需工厂。
		plugin = newProcessPlugin(id, pc.Settings, m.logger)
	default:
		return fmt.Errorf("插件 %q: 未知 kind %q（支持 builtin/mcp/bundle/service/process）", id, pc.Kind)
	}
	inst := &instance{
		id:       id,
		plugin:   plugin,
		manifest: plugin.Manifest(),
		config:   pc,
		state:    StateRegistered,
	}
	m.mu.Lock()
	m.instances[id] = inst
	m.mu.Unlock()
	return nil
}

// Enable 启用插件：环境检查 → Init → Start → 注册工具；任一步失败回滚。
// 幂等：running 状态直接返回 nil。
func (m *Manager) Enable(ctx context.Context, id string) error {
	inst := m.getInstance(id)
	if inst == nil {
		return fmt.Errorf("插件 %q 不存在", id)
	}
	inst.lock.Lock()
	defer inst.lock.Unlock()
	if inst.state == StateRunning {
		return nil // 幂等
	}
	// RequiresEnv 前置检查：缺失拒绝 enable 并给出原因。
	if missing := inst.manifest.MissingEnv(); len(missing) > 0 {
		inst.lastErr = fmt.Sprintf("缺失环境变量: %s", strings.Join(missing, ", "))
		inst.state = StateRegistered
		return fmt.Errorf("启用插件 %q 失败: %s", id, inst.lastErr)
	}
	if err := inst.plugin.Init(ctx, Deps{Logger: m.logger, Config: inst.config.Settings, WorkDir: m.workDir}); err != nil {
		inst.lastErr = err.Error()
		inst.state = StateRegistered
		return fmt.Errorf("初始化插件 %q 失败: %w", id, err)
	}
	inst.state = StateInitialized
	lifecycleCtx, cancel := context.WithCancel(context.Background())
	if err := inst.plugin.Start(lifecycleCtx); err != nil {
		cancel()
		inst.lastErr = err.Error()
		inst.state = StateRegistered
		return fmt.Errorf("启动插件 %q 失败: %w", id, err)
	}
	// 注册工具：冲突预检 + 失败回滚（注册语义全有或全无）。
	// MCP 插件工具本地名统一带 "<插件ID>__" 前缀（mcpbridge wrapTool），跨插件
	// 不重名，此预检兜底"插件工具撞内置工具名"等残余场景。
	tools := inst.plugin.Tools()
	for i, t := range tools {
		if m.registry.Has(t.Name()) {
			for j := 0; j < i; j++ {
				m.registry.Unregister(tools[j].Name())
			}
			cancel()
			_ = inst.plugin.Stop(ctx)
			inst.lastErr = fmt.Sprintf("工具名冲突: %q 已被其他工具占用", t.Name())
			inst.state = StateRegistered
			return fmt.Errorf("注册插件 %q 工具失败: %s", id, inst.lastErr)
		}
	}
	for _, t := range tools {
		m.registry.Register(t)
	}
	inst.tools = tools
	inst.cancel = cancel
	inst.state = StateRunning
	inst.lastErr = ""
	m.logger.Info("插件已启用", "plugin", id, "tools", len(tools))
	return nil
}

// Disable 停用插件：先 Unregister 全部工具，再 Stop。幂等。
func (m *Manager) Disable(ctx context.Context, id string) error {
	inst := m.getInstance(id)
	if inst == nil {
		return fmt.Errorf("插件 %q 不存在", id)
	}
	inst.lock.Lock()
	defer inst.lock.Unlock()
	if inst.state == StateStopped {
		return nil // 幂等
	}
	for _, t := range inst.tools {
		m.registry.Unregister(t.Name())
	}
	inst.tools = nil
	if inst.cancel != nil {
		inst.cancel()
		inst.cancel = nil
	}
	if err := inst.plugin.Stop(ctx); err != nil {
		m.logger.Warn("插件停止失败", "plugin", id, "err", err)
	}
	inst.state = StateStopped
	inst.lastErr = ""
	m.logger.Info("插件已停用", "plugin", id)
	return nil
}

// onBridgeUp 是 mcp 桥重连成功的回调：重新注册工具并恢复 running。
func (m *Manager) onBridgeUp(id string, tools []tool.Tool) {
	inst := m.getInstance(id)
	if inst == nil {
		return
	}
	inst.lock.Lock()
	defer inst.lock.Unlock()
	if inst.state != StateRunning && inst.state != StateDegraded {
		return // 已被 Disable，忽略迟到的回调
	}
	for _, t := range tools {
		if m.registry.Has(t.Name()) {
			m.logger.Warn("插件重连工具冲突，跳过", "plugin", id, "tool", t.Name())
			continue
		}
		m.registry.Register(t)
	}
	inst.tools = tools
	inst.state = StateRunning
	inst.lastErr = ""
}

// onBridgeDown 是 mcp 桥断线回调：自动摘除工具并置 degraded。
func (m *Manager) onBridgeDown(id string, err error) {
	inst := m.getInstance(id)
	if inst == nil {
		return
	}
	inst.lock.Lock()
	defer inst.lock.Unlock()
	if inst.state != StateRunning && inst.state != StateDegraded {
		return
	}
	for _, t := range inst.tools {
		m.registry.Unregister(t.Name())
	}
	inst.tools = nil
	inst.state = StateDegraded
	inst.lastErr = err.Error()
	m.logger.Warn("插件已降级", "plugin", id, "err", err)
}

// List 返回全部插件的信息视图（按 ID 字典序稳定输出）。
func (m *Manager) List() []Info {
	m.mu.RLock()
	ids := make([]string, 0, len(m.instances))
	for id := range m.instances {
		ids = append(ids, id)
	}
	m.mu.RUnlock()
	sortStrings(ids)
	out := make([]Info, 0, len(ids))
	for _, id := range ids {
		if info, ok := m.Get(id); ok {
			out = append(out, info)
		}
	}
	return out
}

// Get 返回单个插件的信息视图。
func (m *Manager) Get(id string) (Info, bool) {
	inst := m.getInstance(id)
	if inst == nil {
		return Info{}, false
	}
	inst.lock.Lock()
	defer inst.lock.Unlock()
	tools := make([]string, 0, len(inst.tools))
	for _, t := range inst.tools {
		tools = append(tools, t.Name())
	}
	manifest := inst.manifest
	return Info{
		ID:          inst.id,
		Name:        manifest.Name,
		Version:     manifest.Version,
		Description: manifest.Description,
		Kind:        string(manifest.Kind),
		State:       inst.state,
		Enabled:     inst.config.Enabled(),
		Tools:       tools,
		URL:         manifest.URL,
		Roles:       manifest.Roles,
		MissingEnv:  manifest.MissingEnv(),
		LastError:   inst.lastErr,
	}, true
}

// ToolVisibility 判定插件工具对指定角色的可见性（设计文档 §4.3 动态可见集）。
// 返回 (owned, visible)：owned=true 表示该工具由插件注册（非内置工具）；
// visible 表示 Manifest.Roles 是否允许该角色（running 态才可见）。
// 非插件工具返回 (false, false)——白名单语义由 adapter 自行保持。
func (m *Manager) ToolVisibility(roleID, toolName string) (owned, visible bool) {
	inst := m.getInstanceByTool(toolName)
	if inst == nil {
		return false, false
	}
	inst.lock.Lock()
	defer inst.lock.Unlock()
	if inst.state != StateRunning {
		return true, false // 已停用/降级的插件工具不可见
	}
	return true, inst.manifest.VisibleForRole(roleID)
}

// TopLevelTools 返回全部「顶层必备」插件的工具名（Manifest.TopLevel ∧ enabled ∧ running）。
// 快速/日常档会话启动时把这些工具预挂到顶层 Agent 的 scope（见 agent 包会话装配点），
// 使顶层对接用户时直接具备联网搜索等能力，不必先 tool_catalog 再 tool_mount。
// 插件停用/降级时其工具自然缺席（下次会话启动不再预挂）；排序保证输出稳定。
func (m *Manager) TopLevelTools() []string {
	m.mu.RLock()
	insts := make([]*instance, 0, len(m.instances))
	for _, inst := range m.instances {
		insts = append(insts, inst)
	}
	m.mu.RUnlock()
	var out []string
	for _, inst := range insts {
		inst.lock.Lock()
		if inst.manifest.TopLevel && inst.state == StateRunning && inst.config.Enabled() {
			for _, t := range inst.tools {
				out = append(out, t.Name())
			}
		}
		inst.lock.Unlock()
	}
	sort.Strings(out)
	return out
}

// StopAll 停用全部插件（App.Close 时调用）。
func (m *Manager) StopAll(ctx context.Context) error {
	m.mu.RLock()
	ids := make([]string, 0, len(m.instances))
	for id := range m.instances {
		ids = append(ids, id)
	}
	m.mu.RUnlock()
	for _, id := range ids {
		if err := m.Disable(ctx, id); err != nil {
			m.logger.Warn("关闭插件失败", "plugin", id, "err", err)
		}
	}
	return nil
}

// getInstance 取实例（仅 RLock 保护 map 本身）。
func (m *Manager) getInstance(id string) *instance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.instances[id]
}

// getInstanceByTool 按工具名找持有它的插件实例（RLock 保护 map 遍历）。
func (m *Manager) getInstanceByTool(toolName string) *instance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, inst := range m.instances {
		for _, t := range inst.tools {
			if t.Name() == toolName {
				return inst
			}
		}
	}
	return nil
}

// syncBundleSkills 注册新目录 skill、摘除消失目录 skill（幂等）。
func (m *Manager) syncBundleSkills(bundles []*bundle.Bundle) {
	if m.skillPool == nil {
		return
	}
	current := make(map[string]bool, len(bundles))
	for _, b := range bundles {
		current[b.Dir] = true
		for _, s := range b.Skills {
			if s != nil && s.SkillID != "" {
				m.skillPool.Register(s)
			}
		}
	}
	m.mu.Lock()
	for dir, skills := range m.bundleSkills {
		if !current[dir] {
			for _, s := range skills {
				if s != nil {
					m.skillPool.Remove(s.SkillID)
				}
			}
			delete(m.bundleSkills, dir)
		}
	}
	for _, b := range bundles {
		if len(b.Skills) > 0 {
			m.bundleSkills[b.Dir] = b.Skills
		}
	}
	m.mu.Unlock()
}

// ---- 小工具 ----

// configPath 从配置目录推导 plugins.yaml 路径。
func configPath(dir string) string {
	if dir == "" {
		return ""
	}
	if dir[len(dir)-1] == '/' || dir[len(dir)-1] == '\\' {
		dir = dir[:len(dir)-1]
	}
	return dir + "/plugins.yaml"
}

// bundlePluginID bundle 展开插件的稳定 ID：bundle/<目录>/<server>。
func bundlePluginID(dir, server string) string {
	return "bundle/" + dir + "/" + server
}

// bundleServerSettings 把 bundle 的 MCP server 描述转成插件 settings。
func bundleServerSettings(s bundle.MCPServer) map[string]any {
	settings := map[string]any{"transport": "stdio"}
	if s.URL != "" {
		settings["transport"] = "http"
		settings["url"] = s.URL
	}
	if s.Command != "" {
		settings["command"] = s.Command
	}
	if len(s.Args) > 0 {
		args := make([]any, 0, len(s.Args))
		for _, a := range s.Args {
			args = append(args, a)
		}
		settings["args"] = args
	}
	if len(s.Env) > 0 {
		env := make(map[string]any, len(s.Env))
		for k, v := range s.Env {
			env[k] = v
		}
		settings["env"] = env
	}
	return settings
}

// bundleProcessSettings 把 bma-plugin.json 的 process 条目转成插件 settings：
// 原样透传条目 settings（${PLUGIN_DIR} 已在 bundle 包解析期展开），
// 并注入 bundle 元数据（name/version/description）供实例展示名使用——
// 条目 settings 已显式声明的同名键优先，不覆盖。
func bundleProcessSettings(b *bundle.Bundle, p bundle.ProcessPlugin) map[string]any {
	settings := make(map[string]any, len(p.Settings)+3)
	for k, v := range p.Settings {
		settings[k] = v
	}
	if _, ok := settings["name"]; !ok {
		settings["name"] = b.Name
	}
	if _, ok := settings["version"]; !ok && b.Version != "" {
		settings["version"] = b.Version
	}
	if _, ok := settings["description"]; !ok && b.Description != "" {
		settings["description"] = b.Description
	}
	return settings
}

// mergeSettings 深度合并 base 与 override（override 优先），返回新 map。
func mergeSettings(base, override map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		if bm, ok := out[k].(map[string]any); ok {
			if om, ok := v.(map[string]any); ok {
				out[k] = mergeSettings(bm, om)
				continue
			}
		}
		out[k] = v
	}
	return out
}

func boolPtr(b bool) *bool { return &b }

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
