// Package bootstrap 集中管理后端依赖装配逻辑。
//
// 此前该逻辑分散在 backend/main.go、backend/cmd/tui/main.go 与
// internal/testserver 中；本包统一构建一个 App 实例，其导出字段是
// HTTP/TUI/测试入口需要消费的稳定接口，而 graph/runtime registry 等
// 内部细节保持未导出，防止上层依赖 bootstrap 内部实现。
package bootstrap

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/blockmemory/agent/backend/internal/acceptctl" // 验收控制面（WP0）
	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/board"
	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/config"
	"github.com/blockmemory/agent/backend/internal/dag"
	"github.com/blockmemory/agent/backend/internal/domain/checkpoint"
	"github.com/blockmemory/agent/backend/internal/domain/edit"
	"github.com/blockmemory/agent/backend/internal/domain/memory"
	"github.com/blockmemory/agent/backend/internal/domain/role"
	"github.com/blockmemory/agent/backend/internal/domain/subagent"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/embed"
	"github.com/blockmemory/agent/backend/internal/flow"
	"github.com/blockmemory/agent/backend/internal/goal"
	"github.com/blockmemory/agent/backend/internal/logger"
	"github.com/blockmemory/agent/backend/internal/mailbox"
	"github.com/blockmemory/agent/backend/internal/model"
	"github.com/blockmemory/agent/backend/internal/plugins"
	"github.com/blockmemory/agent/backend/internal/plugins/mcpbridge"
	"github.com/blockmemory/agent/backend/internal/project"
	"github.com/blockmemory/agent/backend/internal/retriever"
	"github.com/blockmemory/agent/backend/internal/runtime"
	"github.com/blockmemory/agent/backend/internal/server"
	"github.com/blockmemory/agent/backend/internal/skill"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/superagent"
	"github.com/blockmemory/agent/backend/internal/team"
	ticketpkg "github.com/blockmemory/agent/backend/internal/ticket"
	"github.com/blockmemory/agent/backend/internal/userprofile"
	"github.com/blockmemory/agent/backend/internal/widgets"
	"github.com/blockmemory/agent/backend/internal/workflow"
	pkgconfig "github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/prompts"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// ConfigPaths 汇总启动后端所需的文件系统路径。
//
// 其中 ConfigPath、RolePath、EnvPath 为必填项；SoulPath 与 SkillPath 为
// 可选项：SoulPath 为空时回退到空 Persona，SkillPath 为空时回退到内置
// 技能池。
type ConfigPaths struct {
	ConfigPath  string // 主配置文件路径（如 config/config.yaml）
	RolePath    string // 角色配置文件路径（如 config/roles.yaml）
	EnvPath     string // 环境变量文件路径（如 backend/.env）
	SoulPath    string // 人格文件路径（如 config/soul.md），可为空
	ProfilePath string // 用户画像文件路径（如 config/user_profile.md，TODO #28），可为空
	SkillPath   string // 技能文件路径（如 config/skills.yaml），可为空
	// LogWriter 是会话结构化日志的可选输出目标；为 nil 时日志写入 os.Stderr。
	LogWriter io.Writer
}

// App 是 bootstrap.Build 的返回结果。
//
// 导出字段是 HTTP/TUI/测试调用方需要的对外接口；内部装配细节保持未导出，
// 避免上层代码直接依赖 bootstrap 的内部实现。
//
// 在 ReAct 重构过程中，旧的 graph 相关字段已被移除；Runtime 字段保留，
// 用于兼容 soul/skills/watchdog 等 API。
type App struct {
	Agent               agent.Agent             // ReAct Agent 服务，负责会话执行逻辑
	Server              *server.SessionManager  // HTTP 会话管理器，处理 /api/sessions/* 请求
	DAGHandler          *server.DAGHandler      // DAG HTTP 处理器
	WorkflowEngine      *workflow.Engine        // 工作流量产引擎（2026-10-16）
	WorkflowHandler     *server.WorkflowHandler // 工作流 HTTP 处理器（/api/workflow/*）
	BotRoster           bot.Roster              // Bot 名册（内存索引，SuperAgent 模式 Phase 1）
	BotHandler          *server.BotHandler      // Bot HTTP 处理器（/api/bots/*）
	ProjectChatAPI      *server.ProjectChatAPI
	GroupHandler        *server.GroupHandler          // 群 HTTP 处理器（/api/groups/*，项目边界）
	TicketHandler       *server.TicketHandler         // 工单只读处理器（/api/tickets/*）
	FlowEngine          *flow.Engine                  // 可视化编排引擎（2026-10-18）
	FlowHandler         *server.FlowHandler           // 可视化编排 HTTP 处理器（/api/flow/*）
	GoalManager         *goal.Manager                 // 指令模式管理器（goal 目标 / loop 循环，2026-10-18）
	DirectiveHandler    *server.DirectiveHandler      // 指令模式 HTTP 处理器（/api/sessions/:id/directive）
	Runtime             *runtime.Runtime              // 运行时聚合器（人格、skill、watchdog 等）
	Postgres            *store.PostgresStore          // PostgreSQL 持久化存储
	Redis               *store.RedisStore             // Redis 缓存/消息存储
	ModelFactory        *model.ModelFactory           // 模型工厂，管理各角色模型连接
	Embedder            embed.Embedder                // 向量嵌入器，用于记忆检索
	Config              *config.Config                // 应用运行时配置
	RoleConfig          *pkgconfig.RoleConfigFile     // 角色配置对象
	DAGScheduler        *dag.Scheduler                // DAG 调度器；DAG 关闭时为 nil
	AutoDispatch        *team.ReadyScheduler          // C-03 依赖就绪自动调度；关闭时为 nil
	AttemptStore        team.AttemptStore             // C-03 派发 attempt 存储（关闭时也为 nil）
	SelfClaim           *team.ClaimService            // C-06 自认领服务（默认关闭）
	SelfClaimStore      team.ClaimStore               // C-06 三表存储
	SelfClaimSupervisor *team.WorkerSupervisor        // C-06 Worker 控制面
	Promotion           *agent.MemoryPromotionService // C-05 团队经验候选/晋升（默认 shadow）
	// LogicalTask 逻辑任务管理器（Harness 根治 WP1，2026-11-18）：HTTP 查询/接受端点用。
	LogicalTask *team.TaskManager
	// AcceptanceControl 验收控制面（2026-11-24 WP0）：skip/off/停止围栏与代际隔离。
	// 同一实例注入 ReactService、AcceptanceManager 与 APIHandler（单一权威）。
	AcceptanceControl *acceptctl.Controller
	// ActionPipeline Action 事务管线（WP2）：审计面板与测试用。
	ActionPipeline *tool.ActionPipeline
	Logger         *logger.Logger   // 结构化会话日志器
	Plugins        *plugins.Manager // 插件管理器（热插拔插件，设计文档《插件系统设计 v2》）
	Widgets        *widgets.Manager // 界面部件管理器（widgets/ 目录包，Widget 机制）
	WorkDir        string           // 进程默认工作目录（work_dir 参数为空时各工作目录级配置的回落目录）
	// SkillsDir 经验技能目录（config/skills_learned/，与 evolver 落库同口径）：
	// DELETE /api/skills/learned/:name 删文件前做目录内安全校验用。
	SkillsDir string

	// SkillConsolidation 经验技能库整理（C 库存治理）：POST /api/skills/consolidate 手动触发，
	// 忽略阈值直接整理；返回人类可读摘要。nil 时端点返回 503。
	SkillConsolidation func(ctx context.Context) (string, error)

	// SkillReforge 存量薄技能重铸（薄技能治理）：POST /api/skills/learned/:name/reforge，
	// decision 模型按当前产出契约重写正文（结构门+评分不过则旧内容保留）。nil 时端点返回 503。
	SkillReforge func(ctx context.Context, name string) (string, error)

	// MemoryConsolidation 块记忆库整理（2026-10-13，对齐技能库库存治理）：
	// POST /api/memory/consolidate 手动触发，忽略阈值直接整理；返回人类可读摘要。
	// nil 时端点返回 503。
	MemoryConsolidation func(ctx context.Context) (string, error)

	// RoleEvolution 角色自进化准则存储（role_evolution_prompts 表）；与 RoleRegistry
	// 一并供 server 层角色演化端点接线（apiHandler.SetRoleEvolution，见 router.go apiHandlerOf）。
	RoleEvolution *store.RoleEvolutionStore
	// RoleRegistry 角色注册表（固定+动态合成角色），供演化准则按角色展示/编辑。
	RoleRegistry *role.Registry

	// ExternalAgentList/ExternalAgentReload 外部 Agent 管理面闭包（2026-10 CallExternalAgent）：
	// GET /api/external-agents 清单与 POST /api/external-agents/reload 热更新；未装配时端点 503。
	ExternalAgentList   func() []tool.ExternalAgentDef
	ExternalAgentReload func() ([]tool.ExternalAgentDef, error)

	// cleanup 保存 App 关闭时需要按逆序释放的资源。
	cleanup []func() error
}

// Close 按 Build 构造的逆序释放所有资源。
//
// 返回值：若任一清理函数报错，返回第一个错误；否则返回 nil。
func (a *App) Close() error {
	var firstErr error
	// 逆序遍历 cleanup 切片，确保后构造的资源先释放。
	for i := len(a.cleanup) - 1; i >= 0; i-- {
		// 执行第 i 个清理函数；只在首次遇到错误时记录，后续错误被忽略。
		if err := a.cleanup[i](); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Build 按与原 main.go/testserver 一致的初始化顺序装配后端：
// env -> config -> stores -> models -> agent -> session manager。
//
// ReAct 引擎是当前的默认执行路径。返回的 App 拥有其构造出的全部资源，
// 调用方在关闭时必须调用 App.Close。
//
// 参数：
//   - ctx: 用于底层初始化（如数据库连接、模型预热）的上下文。
//   - paths: 启动所需的文件路径集合。
//
// 返回：装配完成的 *App，或初始化过程中的错误。
func Build(ctx context.Context, paths ConfigPaths) (*App, error) {
	// 第一步：校验必填路径是否存在且可访问。
	if err := validatePaths(paths); err != nil {
		return nil, err
	}

	// 第二步：加载 .env 文件，将环境变量注入进程。
	if err := config.LoadEnvFile(paths.EnvPath); err != nil {
		return nil, fmt.Errorf("load env file %s: %w", paths.EnvPath, err)
	}

	// 第三步：加载主配置文件。
	cfg, err := config.Load(paths.ConfigPath)
	if err != nil {
		return nil, fmt.Errorf("load config %s: %w", paths.ConfigPath, err)
	}

	// 第四步：加载角色配置文件。
	roleCfg, err := pkgconfig.LoadRoleConfig(paths.RolePath)
	if err != nil {
		return nil, fmt.Errorf("load roles %s: %w", paths.RolePath, err)
	}
	// 提示词版本钉（TODO #15 T15）：一行日志对照"线上跑的是哪一版内置提示词"，
	// 提示词改动/计量实验（#15）前后归因用；bump 时机见 pkg/prompts.Version 注释。
	log.Printf("[bootstrap] prompts version: %s (built-in roles=%d)", prompts.Version, len(roleCfg.FixedRoles))

	// 第五步：连接 PostgreSQL 并配置向量维度、记忆检索 token 上限。
	pgStore, err := store.NewPostgresStore(ctx, cfg.Postgres.DSN)
	if err != nil {
		return nil, fmt.Errorf("connect postgres with DSN from %s: %w", paths.ConfigPath, err)
	}
	pgStore.SetEmbeddingDim(cfg.PgVector.Dimensions)
	pgStore.SetSearchBlockMemoryMaxTokens(cfg.Agent.SearchBlockMemoryMaxTokens)

	// 第六步：构造 embedder；失败时关闭已连接的 pgStore。
	embedder, err := embed.NewEmbedder(roleCfg.Embed, cfg.PgVector.Dimensions)
	if err != nil {
		pgStore.Close()
		return nil, fmt.Errorf("create embedder: %w", err)
	}
	pgStore.SetEmbedder(embedder)

	// embed 端点起动探活（仅告警不阻断）：local/openai provider 依赖外部服务
	// （ollama 等），服务未起时全程块记忆/技能库/黑板召回静默降级——2026-09-07
	// 实证 ollama 未运行，整个会话外脑失效仅剩周期性 WARN。起动时大声报一次。
	// 窗口 30s（2026-09-08 实测 bge-m3 冷态首呼 ~4s，机器忙时超 5s 误报降级）；
	// 仅起动一次性探测，运行期仍走短超时+熔断（任务 117）不受影响。
	probeCtx, probeCancel := context.WithTimeout(ctx, 30*time.Second)
	defer probeCancel()
	if _, err := embedder.Embed(probeCtx, "bootstrap health probe"); err != nil {
		log.Printf("[bootstrap] WARN embed 端点探活失败（记忆召回/技能库/黑板语义匹配将持续降级）: %v", err)
	}

	// 第七步：确保所需数据库 schema 已就绪。
	if err := ensureSchemas(ctx, pgStore, cfg.PgVector.Dimensions); err != nil {
		pgStore.Close()
		return nil, err
	}
	// 角色自进化准则存储（role_evolution_prompts 表，schema 已在上方 ensure）：
	// 每角色一条自维护行为准则，注入系统提示词尾部。pg 不可用时保持 nil，
	// 下游 provider / 工具 hook / server 端点全部按 nil 降级。
	var roleEvolutionStore *store.RoleEvolutionStore
	if pgStore != nil {
		roleEvolutionStore = store.NewRoleEvolutionStore(pgStore.DB())
	}

	// 第八步：连接 Redis；失败时关闭 pgStore。
	redisStore, err := store.NewRedisStore(ctx, cfg.Redis.Addr, cfg.Redis.Password, cfg.Redis.DB)
	if err != nil {
		pgStore.Close()
		return nil, fmt.Errorf("connect redis with addr from %s: %w", paths.ConfigPath, err)
	}

	// 第九步：创建结构化会话日志器。
	sessionLogger := logger.NewWithConfig(cfg.Logging, pgStore, paths.LogWriter)
	// 同步注入存储层，让反序列化失败等错误日志以 [ERRO] 级别输出。
	pgStore.SetLogger(sessionLogger)

	// 第十步：创建模型工厂（启动期只做静态解析，不做连通性校验）。
	//
	// 2026-10-28 起启动不再校验模型连接：模型只是可替换的运行时依赖，单个模型
	// 不可用不该阻断服务启动（应用内模型页可随时切换到其他模型）。启动期改成：
	//   - 注册表损坏 / 预热失败 → 仅告警，继续启动（模型页可修复/重绑）；
	//   - 静态打印每个角色的生效模型与 Key 有无（LogStartupResolution，零网络请求）；
	//   - 连通性探测只在显式开 `agent.verify_llm_on_startup: true` 时可选出，且仍只告警。
	// 容器/基础设施自检见第十六步半插件装配后的 docker 依赖自检。
	modelFactory := model.NewModelFactory(roleCfg)
	// 注入模型注册表（config/models.json，与 roles.yaml 同目录）：连接参数来源 +
	// 角色绑定（上次运行期切换的持久化结果）+ mtime 热更新。
	// 必须先于 WarmUp：启动预热针对绑定后的模型。
	modelsJSONPath := filepath.Join(filepath.Dir(paths.RolePath), "models.json")
	var registry *pkgconfig.RegistryStore
	if pgStore != nil {
		// 模型注册表落库（2026-12-20）：模型条目 + 角色绑定/备胎链统一进 PostgreSQL，
		// 不再把明文 Key 与运行时切换结果留在安装目录。首次启动把旧 models.json
		// 导入一次并打标，之后文件只作为历史备份，不再读写。
		dbModels := store.NewModelRegistryStore(pgStore.DB(), botOwner)
		importLegacyModelsRegistry(ctx, dbModels, modelsJSONPath)
		registry, err = pkgconfig.NewRegistryStoreWithBackend(dbModels)
		if err != nil {
			log.Printf("[bootstrap] [WARN] 数据库模型注册表读取失败（改用空注册表继续，模型页写入仍落库）: %v", err)
			registry = pkgconfig.NewEmptyRegistryStoreWithBackend(dbModels)
		}
	} else {
		// 无 PG 的测试/降级路径保留文件注册表（严格启动下正常部署不会走到这里）。
		registry, err = pkgconfig.NewRegistryStore(modelsJSONPath)
		if err != nil {
			log.Printf("[bootstrap] [WARN] 模型注册表 %s 读取失败（改用空注册表继续，模型页新增/切换会重写该文件）: %v",
				modelsJSONPath, err)
			registry = pkgconfig.NewEmptyRegistryStore(modelsJSONPath)
		}
	}
	modelFactory.SetRegistry(registry)
	for _, warn := range registryStartupWarnings(registry) {
		log.Printf("[bootstrap] [WARN] 模型绑定跳过: %s", warn)
	}
	// 启动即打印轻量模型解析结果（来源 direct / fallback-domain / binding），排查配置加载漂移：
	// 2026-08-10 事故 roles.yaml 配 deepseek-v4-flash 但运行时 provider=glm-5.2（domain 回退），
	// 会话期生效配置与磁盘现值不一致（配置晚于会话加载 / CWD 路径漂移），启动日志当场暴露。
	if lmCfg, lmSource := modelFactory.LightweightResolution(); lmSource == "direct" {
		log.Printf("[bootstrap] lightweight model resolution: model=%q provider=%q base_url=%q source=direct (roles.yaml lightweight_model 段)",
			lmCfg.Model, lmCfg.Provider, lmCfg.BaseURL)
	} else {
		log.Printf("[bootstrap] lightweight model resolution: source=%s model=%q provider=%q", lmSource, lmCfg.Model, lmCfg.Provider)
	}
	// WarmUp 只构造客户端（缓存/连接池），不做真实调用；失败仅告警（多为 model_ref/
	// 配置问题），不阻断启动。
	if err := modelFactory.WarmUp(ctx); err != nil {
		log.Printf("[bootstrap] [WARN] 模型预热失败（启动继续，可在模型页切换/修复后使用）: %v", err)
	}
	modelFactory.LogStartupResolution()
	// 可选连通性探测（默认关闭）：显式开启时也只告警不阻断——模型可随时切换。
	if cfg.Agent.VerifyLLMOnStartup {
		probeCtx, probeCancel := context.WithTimeout(ctx, 150*time.Second)
		if err := modelFactory.VerifyConnectivity(probeCtx); err != nil {
			log.Printf("[bootstrap] [WARN] LLM 连通性探测未通过（启动继续，可在模型页切换模型）: %v", err)
		} else {
			log.Printf("[bootstrap] LLM 连通性探测通过")
		}
		probeCancel()
	}

	// 第十一步：加载技能池 + 扫描主流 Agent 工具约定目录（技能渐进披露）。
	// skills.yaml（工具别名技能）与 <cwd>/{.claude,.codex,.agents,.cursor,.gemini,.agent}/skills/
	// 的 SKILL.md 合并进同一池；两路均为空时回退内置池，保证开箱可用。
	// 约定目录按**进程 cwd** 扫（项目约定，与默认工作目录解耦）。
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	// 进程默认工作目录：新会话未选 work_dir 时的回落根（config agent.default_workdir，
	// 相对路径按安装目录 BMA_HOME 解析；未配置=旧行为回落 cwd）。它是新会话的落盘根，
	// 启动期就 MkdirAll——建不出属启动硬失败，不能拖到首次写文件才暴露。
	workDir, err := resolveDefaultWorkDir(cfg.Agent.DefaultWorkDir)
	if err != nil {
		closeStores(pgStore, redisStore)
		return nil, err
	}
	if workDir == "" {
		workDir = cwd
	} else {
		log.Printf("[bootstrap] default session workdir: %s (config agent.default_workdir=%s)", workDir, cfg.Agent.DefaultWorkDir)
	}
	// Worker 目录专用区（S1，2026-12-06）：无目录/需落盘的 Worker 在
	// <workers_root>/<bot_id>/<project_slug> 下建目录。空配置回落 BMA_HOME/workers
	// （**不回落 cwd**：专用区必须在安装目录下，否则换个启动目录就找不回目录）。
	// 建不出属启动硬失败，与 default_workdir 同口径。
	workersRoot, err := resolveWorkersRoot(cfg.Agent.WorkersRoot)
	if err != nil {
		closeStores(pgStore, redisStore)
		return nil, err
	}
	log.Printf("[bootstrap] workers root: %s (config agent.workers_root=%q)", workersRoot, cfg.Agent.WorkersRoot)
	var skillPool *skill.Pool
	if paths.SkillPath == "" {
		skillPool = skill.NewPool()
	} else {
		skillPool, err = skill.LoadFromYAML(paths.SkillPath)
		if err != nil {
			closeStores(pgStore, redisStore)
			return nil, fmt.Errorf("load skills %s: %w", paths.SkillPath, err)
		}
	}
	if loaded, skipped := skillPool.LoadFromDir(cwd); loaded > 0 {
		log.Printf("[bootstrap] skill dir scan: loaded=%d skipped=%v root=%s", loaded, skipped, cwd)
	} else if len(skipped) > 0 {
		log.Printf("[bootstrap] skill dir scan: 0 loaded, skipped=%v", skipped)
	}
	if len(skillPool.All()) == 0 {
		skillPool = skill.BuiltinPool()
	}
	// 自进化技能库（2026-09-02 设计 §6.5/§9）：config/skills_learned/ 的 SKILL.md 与
	// learned_skills PG 互相修复（孤儿补注册/文件缺失标禁用），enabled 注册进共享技能池。
	// 纯净目录零行为（无文件无 PG 记录）。
	reconcileLearnedSkills(ctx, pgStore.LearnedSkills, filepath.Join(filepath.Dir(paths.ConfigPath), "skills_learned"), skillPool)

	// 第十二步：创建共享邮箱，供 Runtime（遗留 API 兼容）与 ReAct 子 Agent 调度器共同使用。
	sharedMailbox := mailbox.New()

	// 第十三步：构造运行时，注入共享邮箱与技能池。
	rt, err := runtime.New(paths.SoulPath, skillPool, runtime.WithMailbox(sharedMailbox))
	if err != nil {
		closeStores(pgStore, redisStore)
		return nil, fmt.Errorf("init runtime: %w", err)
	}
	rt.SetAgentConfig(&cfg.Agent)

	// 第十四步：装配 ReAct 引擎依赖。
	// workDir 已在第十一步取得 = 进程默认工作目录（agent.default_workdir，未配置回落 cwd）：
	// 作为 Executor 的兜底沙箱根，会话自身 work_dir 经 ctx 注入**优先**（sandbox.go workDirOf）——
	// 选了目录的会话照旧直接在用户项目目录内读写，默认目录只兜未选目录的新会话。
	// guards 仅挡 VCS/IDE/构建产物目录；sandbox.go 拦截路径逃逸 workDirOf(ctx)。
	roleRegistry := role.NewRegistry(roleCfg)
	toolRegistry := tool.NewBuiltinRegistry(workDir, &cfg.Agent, nil) // 内置工具注册表
	// 总管的白名单硬门**不看 role_tool_gate_enabled**（2026-12-02，批次 A3）。
	// 那个开关的代码默认值是 false，生产靠 config.yaml 显式打开；一旦有人换配置或
	// 改回默认，总管就只剩 Schema 软过滤——提示词是软约束，模型幻觉出 WriteFile
	// 照样能执行。"总管没有手"是结构性约束（D1/D14），不该靠"记得把开关打开"。
	// 显式声明而非跟随开关：这份白名单就是 superagent.RouterTools（有对拍测试守护）。
	toolRegistry.SetEnforcedRoleTools(map[string][]string{
		superagent.RouterRoleID: superagent.RouterTools,
	})
	// 把 yaml 中的 tool_sandbox_* 配置真正注入 Executor；否则 SafetyConfig 是死配置，
	// Executor 永远跑 DefaultSandboxConfig（默认禁写工作目录外、保留命令黑名单）。
	// C2 技能携带工具：把经验技能目录并入沙箱允许读前缀——agent 执行 scripts/ 前常先用
	// ReadFile 看脚本，skills_learned 在工作目录之外会被 resolvePathWithSandbox 拦截；
	// 与 tool_sandbox_allowed_paths 同机制放行（读+执行，RunCommand 本身不做路径校验只过黑名单）。
	sandboxCfg := cfg.Agent.SafetyConfig
	sandboxCfg.ToolSandboxAllowedPaths = append(append([]string{}, sandboxCfg.ToolSandboxAllowedPaths...),
		filepath.Join(filepath.Dir(paths.ConfigPath), "skills_learned"))
	toolRegistry.SetSandboxConfig(&sandboxCfg)
	// 全信任模式（tool_approval_disabled，默认 false）：true 时关闭全部破坏性操作审批
	// ——WriteFile/EditFile 生产写入、RunCommand 危险命令模式、插件 Destructive 工具
	// （computer_use 全工具自标 destructive）不再推「需确认」，直接执行。仅关闭确认链，
	// 命令黑名单与写路径沙箱不受影响（见 SafetyConfig.ToolApprovalDisabled 注释）。
	toolRegistry.SetApprovalDisabled(cfg.Agent.ToolApprovalDisabled)
	// --- Harness 根治装配（2026-11-18，合同事务 + 语义编辑根治；原计划文档已删）---
	//
	// 两个独立组件，各自受配置开关控制、可独立回退：
	//   logicalTaskMgr  逻辑任务合同（WP1）：默认 shadow（只观测不注入/不授权）；
	//   actionPipeline  Action 事务管线（WP2）：默认 off（零行为）。
	// 两者都依赖 PG 事件表（EnsureLogicalTaskSchema 已随 ensureSchemas 建好）。
	logicalTaskMgr := team.NewTaskManager(
		store.NewPGLogicalTaskStore(pgStore.DB()),
		cfg.Agent.LogicalTaskMode,
	)
	// 观测落点：任务划分/继承/接受/否决一律打日志（shadow 对拍与审计依据）。
	logicalTaskMgr.SetObservationSink(func(obs team.Observation) {
		log.Printf("[logical-task] %s session=%s task=%s rev=%d hash=%s actor=%s reason=%s",
			obs.Action, obs.SessionID, obs.TaskID, obs.Revision, shortHashForLog(obs.ContentHash), obs.Actor, obs.Reason)
	})
	// Shadow Git/内容寻址检查点目录（WP2 §6.4）：落 BMA 数据目录，绝不写用户 .git 或工作区。
	checkpointDir := cfg.Agent.CheckpointDir
	if checkpointDir == "" {
		checkpointDir = filepath.Join(workDir, ".bma", "checkpoints")
	}
	checkpointStore := checkpoint.NewStore(checkpointDir, checkpoint.WithMaxFiles(cfg.Agent.CheckpointMaxFiles))
	actionPipeline := tool.NewActionPipeline(tool.ActionPipelineConfig{
		Mode:   cfg.Agent.ActionTransactionMode,
		Store:  checkpointStore,
		Events: actionEventSinkAdapter{inner: store.NewPGActionEventStore(pgStore.DB())},
		// 验收规则与检查点内部文件对执行角色永久 deny（I-VERIFY-2）：
		// 这里只管 harness 强制逻辑只读，不冒充操作系统 ACL；RunCommand 事后 diff 同样覆盖。
		Protected: []string{".bma/verification", ".bma/checkpoints"},
		// 合同系统 enforce 时"必须有合同"：合同加载失败不得回落成 legacy 全放行
		// （2026-11-19 验收 P1-3 fail-closed 要求）。
		RequireContract: cfg.Agent.LogicalTaskMode == team.LogicalTaskModeEnforce,
	})
	toolRegistry.SetActionPipeline(actionPipeline)
	log.Printf("[bootstrap] harness: logical_task_mode=%s action_transaction_mode=%s checkpoint=%s",
		cfg.Agent.LogicalTaskMode, cfg.Agent.ActionTransactionMode, checkpointStore.Dir())

	// 语义 PatchPlan（WP4 §8.3）：按 agent.semantic_edit_mode 接到 EditFile。
	// off（默认）= 零行为；shadow = 只做影子定位并报告偏差；enforce = 必须命中唯一
	// 语义目标（worker 不可用/目标歧义/指纹过期 fail closed，不回退字面替换）。
	configureSemanticEdit(toolRegistry, cfg.Agent.SemanticEditMode, cfg.Agent.SemanticWorkerPath)

	// 注入角色级写路径解析器（Layer 4）：roleID -> 该角色 Sandbox.AllowedWritePaths。
	// 角色未配 sandbox.allowed_write_paths 时返 nil，enforceRoleWritePath 跳过，现有写行为不变。
	toolRegistry.SetRoleWritePathResolver(func(roleID string) []string {
		rd := roleRegistry.Get(roleID)
		if rd == nil || rd.Sandbox == nil {
			return nil
		}
		return rd.Sandbox.AllowedWritePaths
	})
	// 角色工具白名单硬门（TODO 第15项 T13 起默认开启，config: role_tool_gate_enabled）：
	// 开启后 Dispatch 执行前按角色白名单硬校验，堵住 Schema 软过滤缺口（LLM 幻觉/提示
	// 注入出白名单外工具名此前仍会执行）。闭包直接复用 roleRegistry.Get（meta/domain
	// 合成角色与 roles.yaml 覆盖列表同源，无需额外映射）；各 ReAct Agent 均经
	// WithRoleID 自带角色 ID，verifyloop.ExecuteChild 等程序化路径同样覆盖。
	// 白名单 = 角色静态 tools ∪ 该角色可见的插件工具（T13 并集）：roleDef.Tools 只覆盖
	// 静态基础工具，插件工具经（角色可见 ∧ 运行期挂载）进入 Schema 软过滤集——硬门若
	// 不并集会把 web_search 等已可见插件工具误拦在执行层。挂载集按 scope 运行期动态
	// 变化（tool_mount/tools_hint/plugin_install 自动挂载），此处按可见性天花板放行；
	// 未挂载工具本就不进 Schema，LLM 无从合法调用。插件可见性回调在下方 plugins.Manager
	// 构建后才接线（pluginVis 间变量延迟取值，接线前闭包只按静态白名单裁决）。
	// heldToolGrantFn 派发级工具授权查询（二期）：按 ctx scope（agentID）查 dispatcher
	// 的 heldTools 覆盖——only=仅授权集、extend=角色并集再并授权集；下方 NewDispatcher
	// 后接线（同 pluginVis 的延迟取值模式），接线前按无授权处理（现状行为）。
	var pluginVis tool.PluginVisibilityFunc
	var heldToolGrantFn func(scope string) ([]string, string, bool)
	if cfg.Agent.RoleToolGateEnabled {
		toolRegistry.SetRoleToolGateResolver(func(roleID, scope string) []string {
			rd := roleRegistry.Get(roleID)
			if rd == nil {
				return nil
			}
			var base []string
			if pluginVis == nil {
				base = rd.Tools
			} else {
				merged := make([]string, 0, len(rd.Tools)+8)
				merged = append(merged, rd.Tools...)
				seen := make(map[string]bool, len(rd.Tools))
				for _, name := range rd.Tools {
					seen[name] = true
				}
				for _, name := range toolRegistry.ToolNames() {
					if seen[name] {
						continue
					}
					if owned, visible := pluginVis(roleID, name); owned && visible {
						merged = append(merged, name)
					}
				}
				base = merged
			}
			// 派发级授权覆盖（二期）：该 scope 携带授权时按模式裁决——only 收窄为
			// 仅授权集，extend 在现状并集上再并授权集；授权已在派发时校验 ⊆ 父可分配集
			// ∩ 子角色插件可见性天花板，此处直接信任。
			if heldToolGrantFn != nil {
				if grants, mode, ok := heldToolGrantFn(scope); ok && len(grants) > 0 {
					if mode == subagent.ToolGrantModeOnly {
						return grants
					}
					// extend：基线为空=角色全量暴露，并集仍是全量（授权插件工具经挂载放行）。
					if len(base) == 0 {
						return base
					}
					seen := make(map[string]bool, len(base))
					for _, name := range base {
						seen[name] = true
					}
					out := append([]string{}, base...)
					for _, name := range grants {
						if !seen[name] {
							out = append(out, name)
						}
					}
					return out
				}
			}
			return base
		})
	}
	// 注入 LLM 领域分区器：RefreshProjectDoc 工具（MetaAgent 侧）与 EnsureProjectDoc（首 session）
	// 均调轻量模型读文件样本按职责/实体分区（如"游戏运行时""炮塔实体"）；失败/超限回退启发式依赖图兜底，永不留空标注。
	cls := &llmDomainClassifier{factory: modelFactory}
	toolRegistry.SetDomainClassifier(cls)
	memoryPipeline := memory.NewPipeline(memory.NewPostgresEventStore(pgStore.DB())).
		WithSummarizer(newEventSummarizer(modelFactory)).
		WithSummarizeTimeout(time.Duration(cfg.Agent.SummarizeTimeoutSec)*time.Second). // 思考型模型摘要需 60-180s，旧 5s 硬编码致摘要全挂
		WithCompression(cfg.Agent.SummarizeKeepRecent).                                 // 记忆流水线（保留段长度；触发仅由 token 阈值驱动，summarize_every 步频扳机已退役）
		WithContextBudget(cfg.Agent.ContextTokenBudget, cfg.Agent.TokenBudgetPerRole).  // 上下文 token 阈值触发压缩（默认 150K，保留近 10 旧压成摘要块）
		WithTokenEstimator(agent.EstimateMessagesTokens).                               // 注入消息 token 估算器，避免 domain/memory 反向依赖 model
		WithHistorySummarizer(newHistorySummarizer(modelFactory)).                      // 层级压缩：中段压成结构化压缩包，超限合并最老一半
		WithMaxBundles(cfg.Agent.SummarizeMaxBundles).
		WithFileMapProvider(toolRegistry.FileMapText) // 任务级文件小地图：触碰文件符号轮廓尾部常驻注入，压缩压不掉

	// mailbox 留痕（编排页 Agent 间交互留痕）：每封邮件收发双方各写一条 agent_events
	// （type=mailbox），随会话删除一并清理；写失败仅记日志，不影响投递。
	sharedMailbox.WithTrace(func(msg *mailbox.Message) {
		// 异步落库：钩子在 Send 的调用方 goroutine 上同步执行，而 Pipeline.Write 是同步
		// PG INSERT（各自 5s 超时）——同步写会让每封邮件（notify/墙钟预警/用户直连注入）
		// 阻塞发送方最多 2×5s，含 HTTP 请求 goroutine。留痕是观测数据，丢一条不影响主流程。
		writeRow := func(agentID string) {
			if agentID == "" || agentID == "*" {
				return
			}
			if err := memoryPipeline.Write(agentID, agent.MemoryEvent{
				Type:     "mailbox",
				AgentID:  agentID,
				Role:     msg.From,
				Content:  msg.Subject + "\n" + msg.Body,
				ToolName: string(msg.Type),
				Input:    msg.To,
				Occurred: msg.CreatedAt,
			}); err != nil {
				log.Printf("[mailbox] trace write failed: agent=%s err=%v", agentID, err)
			}
		}
		// 交给独立 goroutine：Send 的调用方立即返回，不被 PG 写阻塞
		// （mailbox 侧已传值拷贝，msg 归本闭包独占，跨 goroutine 使用安全）。
		go func() {
			writeRow(msg.To)
			// user/dispatcher 是系统侧发送者（非 Agent），不作为发送方行落库。
			if msg.From != "user" && msg.From != "dispatcher" {
				writeRow(msg.From)
			}
		}()
	})

	// mailbox 持久化（2026-09-28 P0）：Send 同步双写 mailbox_messages（崩溃丢失窗口
	// 压到最小；PG 抖动 fail-open 仅日志）；Drain/Purge 状态翻转异步批量落库。
	mailboxStore := store.NewMailboxStore(pgStore.DB())
	sharedMailbox.WithPersist(func(msg *mailbox.Message) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := mailboxStore.Save(ctx, mailboxMessageToRow(msg)); err != nil {
			log.Printf("[mailbox] persist failed: id=%s err=%v", msg.ID, err)
		}
	})
	sharedMailbox.WithReadMarker(func(ids []string) {
		// 已读标记异步：读侧已消费注入，落库慢不阻塞 ReAct 主循环；崩溃重投一次
		// 由注入侧幂等消化（Drain 再翻已读是空操作）。
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := mailboxStore.MarkRead(ctx, ids, time.Now()); err != nil {
				log.Printf("[mailbox] mark read failed: ids=%d err=%v", len(ids), err)
			}
		}()
	})
	sharedMailbox.WithDeadMarker(func(ids []string) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := mailboxStore.MarkDead(ctx, ids); err != nil {
				log.Printf("[mailbox] mark dead failed: ids=%d err=%v", len(ids), err)
			}
		}()
	})

	// 第十五步：创建子 Agent 调度器，并注册工具调用能力。
	// 超时与循环参数从 cfg.Agent 派生（负数表示不限制，由 loopConfig 归一为 0）。
	reactCfg := agent.ReactRuntimeConfig{
		MaxIterations:               cfg.Agent.ToolCallMaxRounds,
		LLMTimeoutSec:               cfg.Agent.ReactLLMTimeoutSec,
		RetryCount:                  cfg.Agent.RetryCount,
		RetryBackoffMs:              cfg.Agent.RetryBackoffMs,
		HistoryMaxMessages:          cfg.Agent.HistoryMaxMessages,
		ToolOutputHistoryMaxRunes:   cfg.Agent.ToolOutputHistoryMaxRunes,
		TokenBudgetPerGoal:          cfg.Agent.TokenBudgetPerGoal,
		TokenBudgetPerRole:          cfg.Agent.TokenBudgetPerRole,
		ContextTokenBudget:          cfg.Agent.ContextTokenBudget,
		SessionMaxWallClockMin:      cfg.Agent.SessionMaxWallClockMin,
		ToolResultDumpRunes:         cfg.Agent.ToolResultDumpRunes,
		ToolResultDigestRunes:       cfg.Agent.ToolResultDigestRunes,
		StaleToolEvictRounds:        cfg.Agent.StaleToolEvictRounds,
		AgentsMDMaxRunes:            cfg.Agent.AgentsMDMaxRunes,
		ToolParallelEnabled:         cfg.Agent.ToolParallelEnabled,
		ToolParallelMaxConcurrency:  cfg.Agent.ToolParallelMaxConcurrency,
		LogicalTaskContractMaxRunes: cfg.Agent.LogicalTaskContractMaxRunes,
	}
	// 工具图片长边降采样（TODO 第9项④）：agent 包级旋钮，全部工具图片唯一汇流点
	// （toolRegistryAdapter.Dispatch）读取；<=0 关闭。进程生命周期内不变。
	agent.SetImageMaxEdge(cfg.Agent.ImageMaxEdge)
	subAgentTimeout := time.Duration(cfg.Agent.SubAgentTimeoutMin) * time.Minute
	if subAgentTimeout < 0 {
		subAgentTimeout = 0 // 负数表示不限制
	}
	subAgentDispatcher := subagent.NewDispatcher(roleRegistry, &reactModelFactory{modelFactory}, toolRegistry, sharedMailbox, memoryPipeline)
	// 派发级工具授权查询接入执行硬门（二期）：闭包按 ctx scope 查 heldTools 覆盖。
	heldToolGrantFn = subAgentDispatcher.HeldToolGrant
	// 心跳检活：叶子 Agent 超过该时长无 generateOnce/工具派发判定假死，巡检主动 cancel+notify 父，
	// 比等满 sub_agent_timeout（60min）早暴露第二次 session 卡死（LLM 流式挂起等）。<=0 关闭。
	subAgentHeartbeat := time.Duration(cfg.Agent.SubAgentHeartbeatTimeoutMin) * time.Minute
	subAgentDispatcher.WithTimeout(subAgentTimeout).WithHeartbeatTimeout(subAgentHeartbeat).WithLoopConfigByRole(reactCfg.LoopConfigByRole).WithBlockMemorySearcher(pgStore)
	// DomainAgent 心跳（TODO #25-3 防误杀版）：默认 2× 叶子；等子/等回信靠后代活动冒泡保活。
	subAgentDispatcher.WithDomainHeartbeatTimeout(time.Duration(cfg.Agent.DomainHeartbeatTimeoutMin) * time.Minute)
	// Domain 侦察墙钟（2026-08-21）：domain 无显式 wall_clock_min 时的默认预算 + 中点预警邮件，
	// 兜住侦察阶段失控（实证炮塔领域 1.5h 零交付）。0=关闭。
	subAgentDispatcher.WithDomainReconClock(time.Duration(cfg.Agent.DomainReconWallClockMin) * time.Minute)
	// Paused domain 续跑次数上限：续跑重置 fresh budget，无上限则研磨环路永不绑定；
	// 触顶后强制收口部分返回父 Agent（默认 1，cfg.Agent.PausedDomainMaxResumes 可调）。
	subAgentDispatcher.WithMaxPausedResumes(cfg.Agent.PausedDomainMaxResumes)
	// 派发 task 文本双档上限（TODO #35 放开预算）：soft 软着陆警告 / hard 硬拒。
	subAgentDispatcher.WithTaskRuneLimits(cfg.Agent.TaskMaxRunes, cfg.Agent.TaskMaxRunesHard)
	// AGENTS.md/CLAUDE.md 项目自述注入上限（TODO 第10项⑦）：派发前缀首位注入【项目自述】段；
	// 缺失零开销，<=0 关闭。
	subAgentDispatcher.WithAgentsMDMaxRunes(cfg.Agent.AgentsMDMaxRunes)
	// 上下文清单模式（U-02）：默认 shadow 只审计；enforce 拒派 required 缺失。
	subAgentDispatcher.WithContextManifestMode(cfg.Agent.ContextManifestMode)
	// 执行连续性（B-11）：系统触限同 ID 自动续跑 + 任务级熔断。
	subAgentDispatcher.WithAutoResume(cfg.Agent.AutoResumeMode, cfg.Agent.AutoResumeMaxPerTask, cfg.Agent.AutoResumeNoProgressLimit)
	// 验收强制模式（B-03）：默认 shadow；enforce 只阻断 C-03 绑定任务。
	subAgentDispatcher.WithVerificationPolicyMode(cfg.Agent.VerificationPolicyMode)
	// worktree 隔离派发开关（TODO 第9项⑤/#10项⑤）：允许 call_sub_agent worktree=true
	// 派发到 git worktree 副本（主目录零写入，patch 交付经 merge_worktree 合并门）。
	if cfg.Agent.WorktreeEnabled != nil {
		subAgentDispatcher.WithWorktreeEnabled(*cfg.Agent.WorktreeEnabled)
	}
	// 叶子助手 kind=error 失败自动重派（TODO #23）：默认 1 次，同任务同前缀重跑。
	subAgentDispatcher.WithDispatchRetryCount(cfg.Agent.DispatchRetryCount)
	// 派发执行模式引擎参数（TODO #29 三引擎）：reflection 自检轮数 / plan_execute 最大步数。
	subAgentDispatcher.WithEngineConfig(cfg.Agent.ReflectionMaxRounds, cfg.Agent.PlanExecuteMaxSteps)
	// 引擎辅助 LLM（自检 judge/规划）单次调用超时：该路径无 CallLLM 包装，
	// 无独立超时时 provider 重试 × judge 重试叠加可烧 ~70 分钟（2026-08-19 引擎 Agent 事故）。
	if cfg.Agent.EngineLLMTimeoutSec > 0 {
		subAgentDispatcher.WithEngineLLMTimeout(time.Duration(cfg.Agent.EngineLLMTimeoutSec) * time.Second)
	}
	// 校验 judge 角色（TODO #43 交叉模型）：reflection/rubric 校验取该角色 provider 作评审
	// （与被审角色不同模型）；取不到 dispatcher 回退同角色（测试场景不破）。
	subAgentDispatcher.WithJudgeRole(cfg.Agent.JudgeRole)
	// 块记忆写入闭环：默认开启（applyFeatureTogglesDefaults 兜底为 true）；
	// 显式 block_memory_write_enabled: false 时 Dispatcher 内部跳过沉淀。
	subAgentDispatcher.WithBlockMemorySaver(&blockMemorySaver{pg: pgStore}, cfg.Agent.BlockMemoryWriteEnabled == nil || *cfg.Agent.BlockMemoryWriteEnabled)
	// 事实提取：子 Agent 完成后用轻量模型提取 1-5 条关键事实，每条单独落 KnowledgeRecord，
	// 替代原始 result.Text 整段落库。提取失败自动回退原始保存（saveBlockMemory 内部处理）。
	subAgentDispatcher.WithFactExtractor(&llmFactExtractor{factory: modelFactory, maxFacts: cfg.Agent.BlockMemoryFactsMax})
	// 决策层（TODO #23）：类型化决策 + 置信度分级 + 影子先行。六个切入点（任务意图分诊/
	// 失败处置路由/派发门灰区/摄取打分/沉淀省流/档位建议）只做灰区判断与建议，硬规则
	// 一律留确定性代码；provider 故障 fail-open 回退现状行为。影子行落 agent_events
	// type=decision_shadow（零 DDL），对拍达标才逐点切 enforce。
	decisionLayer := newDecisionLayer(cfg, modelFactory, memoryPipeline)
	subAgentDispatcher.WithDecisionLayer(decisionLayer)
	// 失败打捞（TODO #20 第二层）：子 Agent 失败（超时/被杀/循环守卫终止）时用轻量模型
	// 提取"已读文件清单+已得结论+卡点"摘要，写共享槽位供同域重派带前序摘要 + 追加进父 mailbox。
	// 超时配置化（TODO #33）：思考型模型首 token 数十秒，旧 5s 硬编码致打捞全超时降级。
	subAgentDispatcher.WithSalvageExtractor(&llmSalvageExtractor{factory: modelFactory}).
		WithSalvageTimeout(time.Duration(cfg.Agent.SalvageLLMTimeoutSec) * time.Second)
	// 全局派发总数上限：单 session 所有角色派发合计超限拒绝；用户新消息重置。
	subAgentDispatcher.WithMaxTotalDispatches(cfg.Agent.MaxTotalDispatches)
	// 协作问答配对：request/reply 机制配对 + 超时升级（patrol sweep）。
	subAgentDispatcher.WithPeerRequestTimeout(time.Duration(cfg.Agent.PeerRequestTimeoutMin) * time.Minute)
	// 子 Agent 全局并发池：同时在跑总数上限，超额 FIFO 排队（排队不计墙钟）。
	subAgentDispatcher.WithConcurrencyLimit(cfg.Agent.MaxConcurrentSubAgents)
	// Spec 强制：开启时 call_sub_agent 前必须先 WriteSpec(goal, acceptance, ...)，
	// dispatcher 校验 parentID:spec 存在且新鲜，缺失则拒绝派发。config 层默认 true，
	// config.yaml 可显式关闭；applyDefaults 保证非 nil，else 分支为防御。
	subAgentDispatcher.WithSpecEnforcement(cfg.Agent.SpecEnforcementEnabled == nil || *cfg.Agent.SpecEnforcementEnabled)
	// 计划确认（plan_confirm.go）：下级中大型任务动手前 submit_plan 给上级确认
	// （顶层 Meta 给用户，复用 ask_user 澄清链路），批准后才执行；驳回按意见修订重提。
	// config 层默认 true / 600s / 3 次，config.yaml 可显式调整或关闭（关闭时直通不阻塞）。
	subAgentDispatcher.WithPlanConfirmation(
		cfg.Agent.PlanConfirmationEnabled == nil || *cfg.Agent.PlanConfirmationEnabled,
		time.Duration(cfg.Agent.PlanConfirmTimeoutSec)*time.Second,
		cfg.Agent.PlanMaxRevisions,
	)
	subAgentDispatcher.WithPlanApprovalPolicy(cfg.Agent.PlanApprovalPolicy == "fail-closed")
	// 波聚合整合纪要（集群档提速 C-3a）：call_sub_agents 同波 domain 项 ≥2 时，
	// 完成回传汇成一条【整合纪要】单条送达父邮箱（轻量模型按领域归并，失败回退
	// 逐领域拼接），省父 Agent "收到，继续等" 空转轮。config 默认 true，可显式关闭。
	subAgentDispatcher.WithBatchDigest(cfg.Agent.BatchDigestEnabled == nil || *cfg.Agent.BatchDigestEnabled)
	subAgentDispatcher.WithSummaryMerger(&llmDigestMerger{factory: modelFactory})
	// 压缩生命周期钩子（TODO #20②+#21，compaction_hooks.go）：压缩前账本/名册/未读
	// 快照随压缩事件落底账 + 压缩后热改动重读回灌（≤5 文件、>5K tokens 只回路径、
	// 项目自述从盘重注入）。Pipeline 实例复用后挂（dispatcher 已就绪）。
	memoryPipeline.WithCompactionHooks(newCompactionSnapshot(subAgentDispatcher, sharedMailbox), newHotReinjectProvider(workDir))
	// 共享记忆/spec：文件后端落盘到 <workDir>/.bma/shared/<hex(agentID)>__<slot>.md。
	// 主线程 Agent（meta/domain）持可写实例写关键上下文与 spec，
	// 子 Agent 派发时经 Dispatcher 的只读视图读取并注入任务前。
	// 文件 MD 格式：frontmatter 含 agent/slot/files mtime（+ spec 的 goal/acceptance/constraints），
	// body 为人读文本。进程重启后文件保留（当前会话不主动恢复，避免旧 spec 复用）。
	sharedKV := tool.NewFileSharedMemoryStore(workDir)
	subAgentDispatcher.WithSharedMemory(sharedKV)
	// 注入会话级日志器：使子 Agent LLM I/O（完整 prompt/response）写入 session_logs，
	// 与 MetaAgent 共用同一 sessionLogger 基础实例，子 Agent 运行时按 ctx 派生 session-scoped 视图。
	subAgentDispatcher.WithLogger(sessionLogger)
	// 把同一 sharedKV 注入工具注册表，使 WriteSharedMemory/WriteSpec 工具能写入；
	// MetaAgent 在派发复杂任务前调用 WriteSharedMemory 写入关键上下文，
	// 子 Agent 经 dispatcher.injectKVMemory 自动读取。
	toolRegistry.SetSharedMemory(sharedKV)
	subAgentDispatcher.RegisterCallTool(toolRegistry)
	// 注册 send_message 工具：支持任意 Agent 向另一个 Agent 实例邮箱投递消息，
	// 是多 Agent 协作验证闭环（代码 Agent <-> 测试 Agent 互问互答）的基础原语。
	subAgentDispatcher.RegisterMessagingTool(toolRegistry)
	// 注册 cancel_agent 工具（TODO #25 控制面）：MetaAgent/DomainAgent 主动取消跑偏子 Agent。
	subAgentDispatcher.RegisterControlTool(toolRegistry)
	// 注册 submit_plan / review_plan 工具（计划确认机制）：下级中大型任务先出计划给上级
	// 确认；角色可见性由 role.Registry meta/domain 内置白名单 + roles.yaml 覆盖控制。
	subAgentDispatcher.RegisterPlanTools(toolRegistry)
	// 注册 list_skills / load_skill 工具（技能渐进披露）：meta/domain 及叶子角色白名单
	// 含这两个工具；范围判定（meta=全池，其他=持有集）由 Dispatcher 的 heldSkills 权威管理。
	subAgentDispatcher.RegisterSkillTools(toolRegistry)
	// 注册 expand_memory 工具（TODO #22④ 展开式召回）：压缩摘要点派只读展开器取回细节，
	// 摘要链回调接 memory.Pipeline.Bundles（leaf→condensed 包链）。
	subAgentDispatcher.RegisterExpandTool(toolRegistry)
	subAgentDispatcher.WithExpandChain(memoryPipeline.Bundles)
	// 技能池注入：call_sub_agent 的 skills 参数校验（⊆ 父持有集）、子 Agent
	// 【可用技能】提示块渲染与 load_skill/list_skills 的池查询共用同一池。
	subAgentDispatcher.WithSkillPool(skillPool)
	// 注册 create_role / list_roles 工具：让 MetaAgent 运行时注册动态角色。
	// 仅 MetaAgent 的 Tools 白名单含这两个工具（registry.go meta 角色 Tools 字段），
	// 其他角色看不到它们。Registry 持 closure 引用，Execute 直接读写 dynamic 层。
	roleRegistry.RegisterTools(toolRegistry)
	// 注册 list_models / set_role_model 工具：MetaAgent 按模型条目描述为下层角色
	// （domain + 固定角色）换档；写路径委托 ModelFactory.SwitchModel（校验/探活/持久化）。
	// 仅 MetaAgent 的 Tools 白名单含这两个工具（registry.go meta 角色 Tools + roles.yaml）。
	role.RegisterModelTools(toolRegistry, modelFactory)
	// 崩溃恢复重投时重建 pending 问答注册表（未读 request 的 deadline 顺延一个周期）。
	sharedMailbox.WithRestoreHandler(func(msg *mailbox.Message) {
		subAgentDispatcher.RegisterRestoredPending(msg)
	})

	// 第十六步：创建 ReAct Agent 服务。
	agentSvc := agent.NewReactService(roleRegistry, modelFactory, toolRegistry, sharedMailbox, memoryPipeline, pgStore)
	// 分档上下文引擎（TODO #22①）：按会话档位选引擎——fast=纯裁剪（零 LLM）/daily=现状
	// safeguard/cluster=LCM 摘要 DAG；QuarantineEngine 失败隔离降级 daily 并落
	// engine_quarantine 留痕。gear 读取走 SessionGear（agentID 前缀即 sessionID）。
	{
		fastEng := memory.NewFastTrimEngine(memoryPipeline)
		dailyEng := memory.NewSafeguardEngine(memoryPipeline)
		clusterEng := memory.NewDAGEngine(memoryPipeline)
		engineFor := func(agentID string) memory.ContextEngine {
			sid := agentID
			if i := strings.Index(agentID, "/"); i > 0 {
				sid = agentID[:i]
			}
			switch agentSvc.SessionGear(sid) {
			case tool.GearFast:
				return fastEng
			case tool.GearCluster:
				return clusterEng
			default:
				return dailyEng
			}
		}
		quarantine := memory.NewQuarantineEngine(memoryPipeline, engineFor, dailyEng)
		memoryPipeline.WithContextEngine(quarantine)
		subAgentDispatcher.WithEngineHooks(quarantine.PrepareSubagentSpawn, quarantine.OnSubagentEnded)
	}
	// 会话终态 Webhook 通知（TODO #18-5 T32）：webhook_url 空=关闭（NewNotifier 返 nil）。
	notifier := agent.NewNotifier(cfg.Notify.WebhookURL, cfg.Notify.WebhookEvents)
	agentSvc.SetNotifier(notifier)
	// 工作流量产引擎（2026-10-16，开发文档 §2）：装配在 RegisterCallTool 之后（依赖
	// Dispatcher/ReactService/工具注册表已成型的部件）；三工具进 meta 白名单（role 注册表
	// + roles.yaml 两处已同步）。
	workflowEngine := buildWorkflowEngine(cfg, pgStore, toolRegistry, modelFactory, embedder, subAgentDispatcher, agentSvc, notifier, sessionLogger)
	workflow.RegisterWorkflowTools(toolRegistry, workflowEngine)
	// MetaAgent 技能目录块（【可用技能】进 meta 系统提示；Meta 持全集可 load_skill
	// 取全文，也可派发时经 skills 参数下放任意技能）。经验技能（learned）目录收敛：
	// 系统提示只列常用 top-N（config skills.meta_catalog_top），其余经 list_skills 检索。
	agentSvc.SetSkillCatalog(skillPool)
	agentSvc.SetSkillCatalogSource(func() ([]agent.SkillRecallHint, int) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		top, err := pgStore.LearnedSkills.TopEnabled(ctx, cfg.Skills.MetaCatalogTop)
		if err != nil {
			return nil, 0
		}
		total, err := pgStore.LearnedSkills.CountEnabled(ctx)
		if err != nil {
			total = len(top)
		}
		out := make([]agent.SkillRecallHint, 0, len(top))
		for _, h := range top {
			out = append(out, agent.SkillRecallHint{Name: h.Name, Title: h.Title})
		}
		return out, total
	})
	// 指定技能使用权重提升（技能选择器）：用户在新会话/会话内勾选 learned 技能时
	// use_count+1（提升 meta【经验技能】top-N 排序并刷新 last_used_at，避免被冷淘汰）。
	// 非 learned 技能（yaml/dir/bundle/builtin）无计数，UPDATE 零行、无副作用。
	// 异步执行：建会话/切技能是用户交互路径，不被数据库抖动拖慢（失败只记日志）。
	agentSvc.SetSkillUsageBumper(func(names []string) {
		go func() {
			for _, name := range names {
				if err := pgStore.LearnedSkills.IncrementUseCount(context.Background(), name); err != nil {
					log.Printf("[bootstrap] bump skill usage failed: skill=%s err=%v", name, err)
				}
			}
		}()
	})
	// 注入用户视频附件处理参数（Alt+V 粘贴视频）：默认 native——≤ native_max_mb 的
	// mp4/avi/mov 整个直传，openai-chat 兼容端点映射 video_url 供 Ark/GLM 视频理解
	// 模型原生消费（已对照火山文档 82379/1895586）；webm/mkv/超限视频回落抽帧，
	// ffmpeg 缺失再降级元数据。显式 mode: frames 关闭直传、全部抽帧（anthropic 等
	// 无视频 API 的 provider 组合需显式关）。零值字段由 agent 层 DefaultVideoOptions 兜底。
	agentSvc.VideoOpts = agent.VideoOptions{
		FFmpegBin:         cfg.Agent.Video.FFmpegBin,
		FFprobeBin:        cfg.Agent.Video.FFprobeBin,
		MaxVideoBytes:     cfg.Agent.Video.MaxVideoMB << 20,
		FrameCount:        cfg.Agent.Video.FrameCount,
		FrameMaxPixels:    cfg.Agent.Video.FrameMaxPixels,
		ExtractTimeoutSec: cfg.Agent.Video.ExtractTimeoutSec,
	}
	if cfg.Agent.Video.Mode != "frames" { // native 为默认（含未配置），frames 为显式退出
		nativeMax := cfg.Agent.Video.NativeMaxMB << 20
		if nativeMax <= 0 {
			nativeMax = 32 << 20
		}
		agentSvc.VideoOpts.NativeMaxBytes = nativeMax
	}
	// 任务128：ReadMedia 视频解析器——复用上传链路的 ResolveVideos 抽帧，但强制
	// NativeMaxBytes=0：native 整传产生的 video/* DataPart 在 anthropic-compat
	// 端点（domain 当前走 glm anthropic 兼容层）会被静默丢弃，抽出的 jpeg 帧
	// 全 provider 可见。native 直传语义保留给上传链路不变。
	toolRegistry.SetMediaResolver(func(ctx context.Context, path string) ([]tool.ResultImage, []string) {
		opts := agentSvc.VideoOpts
		opts.NativeMaxBytes = 0
		mime, _ := agent.VideoMIMEByExt(strings.ToLower(filepath.Ext(path)))
		return agent.ResolveVideos(ctx, []agent.WireVideo{{Path: path, MIMEType: mime}}, opts, 0)
	})
	// 串联权威 workDir：bootstrap 持有的 os.Getwd() 结果注入 session store，
	// 消除 newReactSessionStore 内不再自取 cwd 的双源漂移。
	agentSvc.SetWorkDir(workDir)
	// 注入 LLM 领域分区器：首 session 缺失 PROJECT.md 时 EnsureProjectDoc 调 cls.Partition
	// 读文件按职责分区生成；后续 session 幂等跳过（文件已存在）。
	agentSvc.SetDomainClassifier(cls)
	agentSvc.SetLogger(sessionLogger)
	agentSvc.SetRuntimeConfig(reactCfg)
	// 逻辑任务合同（Harness 根治 WP1）：创建/修订当前任务、维护不变量与验收规则。
	// mode=shadow 只建不注入（对拍）；enforce 才注入上下文并参与 Action 授权。
	agentSvc.SetTaskManager(logicalTaskMgr)
	// 注入 Agent 树持久化层：Register/Finish/Cancel 后 best-effort 写入 PG,
	// 服务重启后 TreeFor lazy init 调 LoadFromStore 恢复历史节点(元数据恢复)。
	agentSvc.SetTreeStore(store.NewPostgresTreeStore(pgStore.DB()))
	// 注入任务看板（TODO #22 执行计划）：write_plan 写板、派发依赖门、TUI 面板真相源。
	// 看板按 sessionID 惰性创建（write_plan 首次调用 GetOrCreate）。
	// 看板持久化（2026-09-28 P1）：整板快照写穿 session_boards，重启惰性恢复。
	rt.Boards.WithStore(boardStoreAdapter{st: store.NewBoardStore(pgStore.DB())})
	agentSvc.SetBoard(rt.Boards.Get)
	// 会话决策账本（2026-10-22 上下文事故修复）：用户指令/路线/参考基准/否决落 PG，
	// 每轮固定注入、不参与压缩。未接 PG 时服务内部降级为纯内存账本。
	agentSvc.SetDecisionStore(pgStore.Decisions)
	// 看板移除器（会话硬删除路径）：DeleteSession 清掉该会话看板，防残留串台到同名新会话。
	agentSvc.SetBoardRemover(rt.Boards.Remove)
	// 用户输入自动提示词补全（TODO #36 Phase 0 规则版 + #39 四层管线）：命中续跑/控制/
	// 诊断意图时 sendMessage 附加【系统补全】段（意图标签 + 看板/树失败任务绑定），
	// 只增不改原文。L2 仲裁（#39）仅灰区触发：句首弱词/句中弱信号的短输入调轻量模型四分类，
	// 超时/失败/低置信一律普通任务直通，绝不阻塞用户输入。
	agentSvc.SetPromptEnhance(cfg.Agent.PromptEnhance == nil || *cfg.Agent.PromptEnhance)
	agentSvc.SetPromptEnhanceLLM(
		cfg.Agent.PromptEnhanceLLM == nil || *cfg.Agent.PromptEnhanceLLM,
		newIntentArbiter(modelFactory),
		time.Duration(cfg.Agent.PromptEnhanceLLMTimeoutSec)*time.Second,
		cfg.Agent.PromptEnhanceMaxInputRunes,
	)
	// 决策层（TODO #23）：sendMessageFull 意图分诊切入点 + gear 档位建议切入点。
	// 与 SetPromptEnhanceLLM 同位注入（消费侧照 WithFactExtractor 模式）。
	agentSvc.SetDecisionLayer(decisionLayer)
	// 派发依赖门/回写用 GetRestored（2026-09-29 终审修复）：重启后 meta 重放 write_plan 之前，
	// 内存无看板时从持久层惰性恢复，依赖门不静默放行；上面 agentSvc.SetBoard 仍用 Get
	// （wrapMetaMemory 每轮调用，恢复语义会对无看板会话每轮打一次 PG，不可接受）。
	subAgentDispatcher.WithBoard(rt.Boards.GetRestored, func(sid, goal string) *board.TaskBoard {
		return rt.Boards.GetOrCreate(sid, goal)
	})
	subAgentDispatcher.RegisterPlanTool(toolRegistry)
	// 注入共享记忆 KV：话题切换时把旧 Agent 树摘要写入 `topic:{id}:summary`,
	// 供新话题 MetaAgent 召回(召回注入侧步骤 4 part C 未做,摘要已落 KV)。
	agentSvc.SetSharedMemoryStore(sharedKV)
	// 注入破坏性操作审批钩子：命中生产边界/危险命令模式时
	// 工具调用暂停会话推「需确认」事件，用户答复经 sendMessage/answerClarify 路由回放行。
	// approvalHook 非 nil 仅影响命中边界的调用，常规编码流零阻塞。
	// 等待用户答复期间的心跳保活：审批/提问阻塞时周期性刷新子 Agent 活动时间，
	// 防"等用户操作"被巡检误判假死（等多久都不杀，直到用户答复或会话取消）。
	agentSvc.SetActivityPinger(subAgentDispatcher.PingActivity)
	toolRegistry.SetApprovalHook(agentSvc.ApprovalHook())
	// 默认信任模式（TODO 第10⑥）：config agent.trust_mode 注入，新建会话取为初始档；
	// 会话内可经 HTTP/TUI 随时切换（下一工具调用生效）。非法值 fail-fast 拒绝启动。
	if err := agentSvc.SetDefaultTrustMode(cfg.Agent.TrustMode); err != nil {
		return nil, fmt.Errorf("invalid agent.trust_mode: %w", err)
	}
	// B-01 启动预检报告：明确打印实际生效的安全组合（shared/production 已由
	// applySafetyDefaults 拒绝 full-auto；此处只报告，不重复裁决）。
	log.Printf("[bootstrap] security profile=%s trust_mode=%s tool_approval_disabled=%v allow_full_auto_in_shared=%v",
		cfg.Agent.SecurityProfile, cfg.Agent.TrustMode, cfg.Agent.ToolApprovalDisabled, cfg.Agent.AllowFullAutoInShared)
	// 会话累计 token 预算（B-04/B-10）：ReactService 在 token_usage 事件累加，
	// Dispatcher 派发前查闸；0=关闭。
	agentSvc.SetTeamTokenBudget(cfg.Agent.TeamTokenBudget)
	// 主 Agent 执行连续性（B-11）：自身触限时系统自动续跑（子 Agent 由 Dispatcher 同配置驱动）。
	agentSvc.SetAutoResume(cfg.Agent.AutoResumeMode, cfg.Agent.AutoResumeMaxPerTask, cfg.Agent.AutoResumeNoProgressLimit)
	agentSvc.SetAutoResumeBudget(subAgentDispatcher.TryConsumeAutoResume)
	agentSvc.SetAutoResumeDeadline(subAgentDispatcher.ContinuationDeadline)
	agentSvc.SetAutoResumeSeedDeadline(subAgentDispatcher.SetContinuationDeadline)
	subAgentDispatcher.WithTeamBudgetCheck(agentSvc.TeamBudgetExceeded)
	// 默认执行档位（TODO #14 三档全手动）：config agent.default_gear 注入（现为 daily），同上。
	if err := agentSvc.SetDefaultGear(cfg.Agent.DefaultGear); err != nil {
		return nil, fmt.Errorf("invalid agent.default_gear: %w", err)
	}
	// 外部知识库检索（热路径 a）：search_knowledge 工具 → retriever 混合检索。
	// 混合检索后端 = KnowledgeStore（直接满足 HybridSearchBackend：SearchByType + SearchKeywords）。
	// 嵌入用全局 embedder（roles.yaml embed 段；当前 pseudo，真实 embed 激活后自动升级）。
	kbRetriever := retriever.NewGlobalKnowledgeRetriever(embedder)
	kbRetriever.SetHybridBackend(pgStore.Knowledge)
	toolRegistry.SetKnowledgeSearchHook(func(ctx context.Context, query string, topK int) (string, error) {
		hits, err := kbRetriever.SearchHybrid(ctx, query, enums.KnowledgeTypeExternalKB, topK)
		if err != nil {
			return "", err
		}
		if len(hits) == 0 {
			return "外部知识库未命中。", nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "外部知识库命中 %d 条：", len(hits))
		for i, rec := range hits {
			src, _ := rec.Meta["source"].(string)
			doc, _ := rec.Meta["doc"].(string)
			b.WriteString("\n--- ")
			fmt.Fprintf(&b, "[%d] %s", i+1, src)
			if doc != "" {
				b.WriteString(" (文档: ")
				b.WriteString(doc)
				b.WriteString(")")
			}
			b.WriteString(" ---\n")
			b.WriteString(truncateForPrompt(rec.Content, 600))
		}
		return b.String(), nil
	})
	// 角色自进化准则写入钩子（update_evolution_prompt 工具）：按角色 upsert 准则
	// （全量替换语义），并把变更摘要追加进 evolution_log 审计流水（记忆中心时间线可见）。
	toolRegistry.SetEvolutionPromptHook(func(ctx context.Context, roleID, content, sessionID string) error {
		if roleEvolutionStore == nil {
			return fmt.Errorf("演化准则存储未启用")
		}
		if err := roleEvolutionStore.Upsert(ctx, &store.RoleEvolutionPrompt{RoleID: roleID, Content: content, SourceSession: sessionID}); err != nil {
			return err
		}
		if pgStore != nil && pgStore.LearnedSkills != nil {
			_ = pgStore.LearnedSkills.AppendEvolutionLog(context.Background(), "role_evolution", roleID, truncateForPrompt(content, 120), sessionID)
		}
		return nil
	})
	// 块记忆检索钩子（search_block_memory 工具）：跨 session 语义召回全局块记忆沉淀
	// （excludeSessionID 传空 = 不排除任何会话）。每条结果包 <untrusted_data> 围栏
	// （防注入纪律，同 dispatcher renderRecalledMemory），内容截 600 runes，
	// 附来源会话与沉淀时间供溯源。
	toolRegistry.SetBlockMemorySearchHook(func(ctx context.Context, query string) (string, error) {
		if pgStore == nil || pgStore.Knowledge == nil {
			return "", fmt.Errorf("块记忆存储未启用")
		}
		hits, err := pgStore.Knowledge.SearchBlockMemoryCrossSession(ctx, "", query, 5)
		if err != nil {
			return "", err
		}
		if len(hits) == 0 {
			return "没有检索到相关块记忆。", nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "块记忆命中 %d 条（历史任务沉淀，仅作背景参考）：", len(hits))
		for i, rec := range hits {
			src := strFromMeta(rec.Meta, "session_id")
			if src == "" {
				src = "unknown"
			}
			fmt.Fprintf(&b, "\n--- [%d] 来源会话: %s · 沉淀时间: %s ---\n", i+1, src, rec.CreatedAt.Format("2006-01-02 15:04"))
			b.WriteString(tool.WrapUntrusted("block-memory", truncateForPrompt(rec.Content, 600)))
		}
		return b.String(), nil
	})
	// 注入 ask_user 工具钩子（TODO #24 人在回路）：meta/domain Agent 主动提问时
	// 置 PendingClarify + 暂停会话 + 阻塞等答复，答复作为工具结果带回 ReAct 循环。
	// 默认超时从 config.AskUserTimeoutSec 注入（0=不限），单次调用 timeout_sec 可覆盖。
	toolRegistry.SetAskUserHook(agentSvc.AskUserHook())
	// 批量模式钩子（任务 140）：questions>1 时整组一次挂出（同屏分页、统一提交）。
	toolRegistry.SetAskUserBatchHook(agentSvc.AskUserBatchHook())
	toolRegistry.SetAskUserTimeoutDefault(cfg.Agent.AskUserTimeoutSec)
	// 注入 escalate_gear 工具钩子（TODO #14 T7 档位升级）：快速档 chat 角色接工程任务时
	// 推确认卡，用户确认后切集群档并以种子消息重启（与 ask_user 共用会话暂停/恢复通道）。
	toolRegistry.SetEscalateGearHook(agentSvc.EscalateGearHook())
	// 注入子 Agent 实时事件转发器：子 Agent token 用量/流式增量按 sessionID 路由回会话 service，
	// 使 TUI/Web 看到所有 Agent（含子 Agent）的累计 token。
	subAgentDispatcher.WithLiveEvents(agentSvc.ForwardLiveEvent)
	// 人格加载器（soul.Loader）仅注入 MetaAgent：编排者人格（"多 Agent 编排助手"）
	// 首行即身份定义，子 Agent 若共享会与角色提示词（叶子=执行者/领域=领域负责人）
	// 冲突，thinking 模型据此在"等待兄弟回传"叙事里空转（实证 2026-08-13）。
	// 子 Agent 身份由 roles.yaml 角色提示词定义，不再下发人格。
	agentSvc.SetPersonaInjector(rt.Soul)
	// 用户画像（TODO #28 第四层记忆）：单文件 user_profile.md，人可编辑 + 程序结构化追加。
	// 注入仅 MetaAgent（metaPersona 组合人格+画像+项目偏好），子 Agent 不下发用户画像
	// （防上下文膨胀/偏好泄露；项目偏好例外，见下）。
	// 双路写入：remember_preference 工具（用户显式陈述，立即生效）+ 会话完成轻量模型提取。
	// Merge 整理（2026-09-02 期 1）：提取增量经轻量模型去重/冲突归档进偏好/技术栈/沟通风格小节。
	// 长期记忆生命周期（2026-10-24 撤回与污染修复）：items/events 权威在 PG，
	// 注入只读 status=active 的有效视图，用户明确撤回在**当轮**生效。
	// PG 不可用时退化为内存实现（撤回语义仍可验证，重启后从 Markdown 重新导入）。
	var memoryLifecycle *agent.MemoryLifecycle
	{
		var repo store.MemoryRepo
		if pgStore != nil && pgStore.DB() != nil {
			if err := store.EnsureLongTermMemorySchema(ctx, pgStore.DB()); err != nil {
				closeStores(pgStore, redisStore)
				return nil, fmt.Errorf("ensure long-term memory schema: %w", err)
			}
			repo = store.NewLongTermMemoryStore(pgStore.DB())
		} else {
			repo = store.NewMemoryLongTermStore()
		}
		memoryLifecycle = agent.NewMemoryLifecycle(repo, cfg.Memory.RetractionMode)
		if mm := newMemoryMatcher(modelFactory); mm != nil {
			memoryLifecycle.SetMatcher(mm)
		}
		agentSvc.SetMemoryLifecycle(memoryLifecycle)
		// U-02：把有效长期记忆以结构化条目提供给 Dispatcher 构建 TaskContextManifest。
		// 与 EffectiveBlock 同源（只读 active 视图），不再让审计层解析渲染后的 Markdown。
		subAgentDispatcher.WithMemoryContextItems(func(ctx context.Context) []subagent.MemoryContextItem {
			if memoryLifecycle == nil || !memoryLifecycle.Enabled() {
				return nil
			}
			pk := store.NormalizeProjectKey(tool.WorkDirFromContext(ctx))
			items := memoryLifecycle.EffectiveItems(ctx, "", pk)
			out := make([]subagent.MemoryContextItem, 0, len(items))
			for _, it := range items {
				out = append(out, subagent.MemoryContextItem{
					ID: it.ID, Owner: it.Owner, Scope: it.Scope, ProjectKey: it.ProjectKey,
					MemoryKey: it.MemoryKey, Content: it.Content, ContentHash: it.ContentHash,
					Origin: it.Origin, Verification: it.Verification, Revision: it.Revision,
				})
			}
			return out
		})
		if n, err := memoryLifecycle.QuarantineLegacyUnverified(ctx, ""); err != nil {
			log.Printf("[bootstrap] quarantine legacy memory completed with errors: %v", err)
		} else if n > 0 {
			log.Printf("[bootstrap] quarantined %d unverified legacy memory item(s)", n)
		}
	}
	var profileStore *userprofile.Store
	if paths.ProfilePath != "" {
		profileStore = userprofile.NewStore(paths.ProfilePath)
		if err := profileStore.Load(); err != nil {
			closeStores(pgStore, redisStore)
			return nil, fmt.Errorf("load user profile %s: %w", paths.ProfilePath, err)
		}
		agentSvc.SetUserProfileStore(profileStore)
		agentSvc.SetProfileExtractor(func(ctx context.Context, text string) ([]string, error) {
			return extractProfilePreferences(ctx, modelFactory, text)
		})
		agentSvc.SetPrefMerger(func(ctx context.Context, view userprofile.MergeView, archive, rejected, increments []string) (userprofile.MergePlan, error) {
			return mergePreferences(ctx, modelFactory, view, archive, rejected, increments)
		})
		toolRegistry.SetUserProfileHook(func(ctx context.Context, text string) error {
			// 记忆出处（2026-10-23）：附带来源会话短标签，便于回溯这条偏好的来龙去脉。
			if err := profileStore.AppendWithSource("偏好", text, userprofile.SessionSource(tool.SessionIDFromContext(ctx))); err != nil {
				return err
			}
			// 结构化条目（2026-10-24）：显式偏好同时写 items，才具备稳定 ID/可撤回/防复活。
			// 激活前过防复活检查：命中已撤回的旧结论则落 candidate（不进入注入视图）。
			if memoryLifecycle != nil {
				writeExplicitMemoryItem(ctx, memoryLifecycle, store.MemoryScopeUser, "",
					store.MemoryOriginExplicitTool, text)
			}
			return nil
		})
		// SessionEvolver（2026-09-02 设计 §6.1）：会话结束一次轻量模型调用产出三类沉淀。
		// 未接线 ProfilePath 时不进化（画像是一切偏好的宿主）。
		agentSvc.SetEvolver(func(ctx context.Context, in agent.EvolveInput) (*agent.EvolveOutput, error) {
			return evolveSessionLLM(ctx, modelFactory, in)
		})
		// 长期记忆写入模式（2026-10-24 P0）：默认 shadow——候选只进 evolution_log，
		// 不改 user_profile.md / 项目偏好 / 经验技能；确保“一次性任务指令不晋升长期记忆”。
		agentSvc.SetMemoryWriteMode(cfg.Memory.WriteMode)
		// 旧 Markdown 记忆 -> 结构化条目（幂等，仅作用域为空时导入一次）：
		// 归档小节只导入为 tombstone、自动行标 legacy_import、人工行可 active。
		importMemoryFromMarkdown(memoryLifecycle, paths.ProfilePath, store.MemoryScopeUser, "")
		skillSink := newLearnedSkillSink(pgStore.LearnedSkills,
			filepath.Join(filepath.Dir(paths.ConfigPath), "skills_learned"), skillPool, cfg.Skills.MaxCount,
			cfg.Skills.EvictColdDays, cfg.Skills.EvictIdleDays, cfg.Skills.EvictIdleMaxUse, modelFactory)
		agentSvc.SetSkillSink(skillSink.persist)
		agentSvc.SetEvolutionLogger(func(ctx context.Context, sessionID, kind, target, summary string) error {
			return pgStore.LearnedSkills.AppendEvolutionLog(ctx, kind, target, summary, sessionID)
		})
	}
	// 手动提炼块记忆（/提炼 指令 → ReactService → 此回调）：复用与子 Agent 沉淀同款的
	// llmFactExtractor（轻量模型提取事实）+ blockMemorySaver（embed + ≥0.85 近邻去重 + 落库），
	// 每条事实单独成记录（KnowledgeType=block_memory，meta 标 source=manual_distill + session_id）。
	// pg 不可用直接报错；单条落库失败仅记日志跳过，不影响其余事实。
	agentSvc.SetBlockMemoryDistiller(func(ctx context.Context, sessionID, text string) (int, error) {
		if pgStore == nil || pgStore.Knowledge == nil {
			return 0, fmt.Errorf("块记忆存储未启用")
		}
		extractor := &llmFactExtractor{factory: modelFactory, maxFacts: cfg.Agent.BlockMemoryFactsMax}
		saver := &blockMemorySaver{pg: pgStore}
		facts, err := extractor.Extract(ctx, text, "手动提炼会话沉淀（/提炼 指令）", "meta")
		if err != nil {
			return 0, fmt.Errorf("事实提取: %w", err)
		}
		saved := 0
		for i, f := range facts {
			f = strings.TrimSpace(f)
			if f == "" {
				continue
			}
			rec := &types.KnowledgeRecord{
				KnowledgeType: enums.KnowledgeTypeBlockMemory,
				Content:       f,
				Meta: map[string]any{
					"goal":        "手动提炼会话沉淀（/提炼 指令）",
					"domain":      "meta",
					"session_id":  sessionID,
					"source":      "manual_distill",
					"fact_index":  i,
					"outcome":     "success",
					"reuse_count": 0,
				},
				CreatedAt: time.Now(),
			}
			if err := saver.Save(ctx, rec); err != nil {
				log.Printf("[distill] block memory save failed (skip one): %v", err)
				continue
			}
			saved++
		}
		return saved, nil
	})
	// 项目偏好（2026-09-02 设计 §5）：per workDir .bma/project_preferences.md。
	// 首次写入才创建文件（Load 容忍缺失，零注入直到有内容）；
	// MetaAgent 经 persona 链【项目偏好】段注入，子 Agent 经 Dispatcher 前缀注入（执行层工艺）。
	// S2：构造只传 workDir 根，读写经 ctx 会话目录解析（未注入回落构造目录）。
	projectPrefsStore := userprofile.NewProjectStore(workDir)
	if err := projectPrefsStore.Load(context.Background()); err != nil {
		log.Printf("[bootstrap] load project preferences failed (non-fatal): %v", err)
	} else {
		agentSvc.SetProjectPreferencesStore(projectPrefsStore)
		importMemoryFromMarkdown(memoryLifecycle, filepath.Join(workDir, ".bma", "project_preferences.md"),
			store.MemoryScopeProject, workDir)
		subAgentDispatcher.WithProjectPreferences(func(ctx context.Context) string {
			if memoryLifecycle != nil && memoryLifecycle.Enabled() {
				pk := store.NormalizeProjectKey(tool.WorkDirFromContext(ctx))
				if pk != "" {
					current := projectPrefsStore.Current(ctx)
					if _, reason := memoryLifecycle.ImportMarkdown(ctx, "", store.MemoryScopeProject, pk, current.Content); reason != "" && reason != "already imported" && reason != "no importable lines" {
						log.Printf("[memory-lifecycle] import subagent project preferences failed: %s", reason)
					}
				}
				// 有效视图为空也必须返回空，禁止已撤回内容经 Markdown 回退复活。
				return memoryLifecycle.EffectiveBlock(ctx, "", pk, 2400)
			}
			return userprofile.StripSection(projectPrefsStore.Current(ctx).Content, projectPrefsStore.ArchiveSection())
		})
		toolRegistry.SetProjectPreferenceHook(func(ctx context.Context, text string) error {
			if err := projectPrefsStore.Append(ctx, "项目约定", text); err != nil {
				return err
			}
			if memoryLifecycle != nil {
				writeExplicitMemoryItem(ctx, memoryLifecycle, store.MemoryScopeProject,
					store.NormalizeProjectKey(tool.WorkDirFromContext(ctx)), store.MemoryOriginHuman, text)
			}
			return nil
		})
	}
	// 经验技能召回（设计 §6.5）：MetaAgent 新任务 goal 与子 Agent 派发 task 均做向量
	// 预筛 top-3（相似度阈值过滤），命中只注一行提示；load_skill 计数 use_count。
	skillRecallFn := func(ctx context.Context, text string) []agent.SkillRecallHint {
		emb, err := pgStore.LearnedSkills.Embed(ctx, text)
		if err != nil {
			return nil
		}
		hits, err := pgStore.LearnedSkills.SearchSkills(ctx, emb, 3, skillRecallDistance)
		if err != nil {
			return nil
		}
		var out []agent.SkillRecallHint
		for _, h := range hits {
			out = append(out, agent.SkillRecallHint{Name: h.Name, Title: h.Title})
		}
		return out
	}
	agentSvc.SetSkillRecall(skillRecallFn)
	subAgentDispatcher.WithSkillRecall(func(ctx context.Context, task string) []subagent.SkillHint {
		hints := skillRecallFn(ctx, task)
		out := make([]subagent.SkillHint, 0, len(hints))
		for _, h := range hints {
			out = append(out, subagent.SkillHint{Name: h.Name, Title: h.Title})
		}
		return out
	})
	subAgentDispatcher.WithSkillUseCounter(func(name string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return pgStore.LearnedSkills.IncrementUseCount(ctx, name)
	})
	// 注入权威 Agent 树访问器：Dispatcher 派发时 Register/Finish/SetCancel，
	// HTTP API 的 /tree 与 /agents/{aid}/cancel 端点通过 ReactService.TreeFor 读取。
	subAgentDispatcher.WithTree(agentSvc.TreeFor)
	// 注入 Paused DomainAgent 消息历史持久化层：domain 触达 token 上限时
	// SaveMessages 落库 agent_messages，用户"继续"时 ResumePaused 从该表
	// LoadMessages 重建 domain Agent 续跑。缺失会导致暂停后无法恢复
	// （ResumePaused 前置校验 msgStore == nil 直接失败）。
	subAgentDispatcher.WithMessagesStore(agent.NewPostgresMessagesStore(pgStore.DB()))
	// 编排页（Agent 树图 + 单 Agent 对话页）接线：消息热层 + 用户直连通道。
	agentSvc.SetAgentMsgCache(redisStore.AgentMsg)
	subAgentDispatcher.WithMessageLogger(agent.NewMessageLogger(redisStore.AgentMsg))
	// 注入未决子 Agent 检查器，开启父会话终结保护：
	// 父 Agent 给出终答前若有未决子 Agent，阻塞等待其完成，防止迟到 mailbox 消息丢失。
	agentSvc.SetPendingChildrenChecker(subAgentDispatcher)
	// 注入 Paused 子 Agent 检查器：MetaAgent 无限 budget 不会因自身 token 暂停，
	// 靠此检查在 wait loop 检测 Paused 子 DomainAgent（触达 token 上限）后主动暂停会话，
	// 置 PausedOnChild 态等用户"继续"恢复该 domain。
	agentSvc.SetPausedChildChecker(subAgentDispatcher)
	// 注入 Paused DomainAgent 恢复器：sendMessage 在 PausedOnChild 态优先恢复 earliest paused domain，
	// 从 agent_messages 加载历史用 fresh budget 续跑（各 Agent 独立上下文）。
	agentSvc.SetPausedDomainResumer(subAgentDispatcher)
	// 注入用户直连写通道（编排页对话面板）：waiting 注入唤醒 / 终态复活重跑。
	agentSvc.SetAgentMessenger(subAgentDispatcher)
	// 交付验收闭环（测试助手大改 2026-09-12）：
	// 1) 用户对话页系统消息回调（验收进度通告）接线到 ReactService 的 addEvent 包装；
	// 2) 验收管理器挂 Dispatcher（派发 test_assistant / 复活责任节点 / 抄送邮箱），
	//    auto 模式命中判定用轻量模型（CallLightweightWithRetry）；
	// 3) 注入 ReactService，runSession/resumeSession 终答提交前经 RunWrap 触发
	//    （.bma/tester.yaml 默认 off，未开启时原样交付零行为变化）。
	subAgentDispatcher.WithUserNotify(agentSvc.NotifyUserSystemMessage)
	// 「挂起等子」唤醒接线：子 Agent 完成（trackChildDone）回调唤醒 awaiting_child 会话续跑整合。
	subAgentDispatcher.WithChildDoneNotify(agentSvc.WakeOnChildDone)
	// 邮箱请求死信修复：submit_plan 审批请求 / send_message request/escalate 到达
	// 挂起（awaiting_child）会话时翻态续跑 drain 邮箱——poke 只够 waitForChildren
	// 轮询，够不到挂起会话（否则每子白等 plan_confirm_timeout 才 fail-open）。
	subAgentDispatcher.WithSessionWake(agentSvc.WakeSuspended)
	// 模块主责/横向拆分门禁（2026-11-24 WP1）：默认 shadow（只记录本应拒绝的派发），
	// enforce 下同模块多垂直主责/横向拆分缺集成主责/依赖无契约直接拒派。
	subAgentDispatcher.WithModuleResponsibilityGate(cfg.Agent.ModuleResponsibilityGate)
	// 版本化模块契约与阻塞问答（2026-11-24 WP2）：send_message 带 contract 元数据时
	// 持久化问题状态；存在未解决阻塞问题时按 contract_verification_mode 阻止独立验收。
	var contractStore team.ModuleContractStore = team.NewMemoryContractStore()
	if pgStore != nil && pgStore.DB() != nil {
		contractStore = store.NewPGModuleContractStore(pgStore.DB())
	}
	contractSvc := team.NewContractService(contractStore)
	subAgentDispatcher.WithContractService(contractSvc)
	subAgentDispatcher.WithContractQuestionGate(cfg.Agent.ContractVerificationMode)
	// 验收控制面（2026-11-24 WP0）：skip/off/停止围栏与代际隔离的单一权威。
	// 装配顺序：同一实例注入 ReactService（停止/新消息入口）、AcceptanceManager（每个
	// 验收时点判定）、APIHandler（tester-config 保存 off 即时取消）。PG 存储失败时
	// 回落内存（进程内仍有效，但重启会丢——日志明确告警）。
	acceptCtlStore := acceptctl.Store(acceptctl.NewMemoryStore())
	if pgStore != nil && pgStore.DB() != nil {
		acceptCtlStore = acceptctl.NewPGStore(pgStore.DB())
	}
	acceptCtl := acceptctl.NewController(acceptCtlStore)
	acceptCtl.SetObserver(func(sessionID, kind, detail string) {
		// 控制面事件落会话系统事件流（用户可见「验收已跳过/已围栏」，不靠日志排查）。
		agentSvc.NotifyUserSystemMessage(sessionID, "【验收控制】"+detail)
		_ = kind
	})
	agentSvc.SetAcceptanceController(acceptCtl)
	agentSvc.SetAcceptanceRunner(subagent.NewAcceptanceManager(subAgentDispatcher, modelFactory.CallLightweightWithRetry).WithAcceptanceControl(acceptCtl))
	// DomainAgent 热驻留（Domain 热驻 + 复用权重）：开启后 domain 任务完成/用户停止转
	// Idle 热驻（goroutine park 等复用，call_sub_agent(reuse_agent_id=X) 唤醒），
	// 加权 TTL 在用户下一条消息后武装。关闭（默认）时所有热驻路径零变化。
	subAgentDispatcher.WithDomainHotResident(subagent.DomainHotConfig{
		Enabled:        cfg.Agent.DomainHotResidentEnabled,
		BaseTTL:        time.Duration(cfg.Agent.DomainIdleBaseTTLMin) * time.Minute,
		ExtendPerReuse: time.Duration(cfg.Agent.DomainIdleExtendOnReuseMin) * time.Minute,
		MaxTTL:         time.Duration(cfg.Agent.DomainIdleMaxTTLMin) * time.Minute,
		MaxPerSession:  cfg.Agent.DomainIdleMaxPerSession,
		TaskQueueLen:   cfg.Agent.DomainIdleTaskQueueLen,
	})
	// 同群 Worker 互通（S5，2026-12-06）：Worker 之间没有父子关系，靠"在同一个
	// 协作群"互相可见。查询失败按"没有同群"处理（保守，不放开越界发送）。
	subAgentDispatcher.WithWorkerGroupPeers(func(ctx context.Context, agentID string) []string {
		peers, err := store.SharedGroupAgentPeers(ctx, pgStore.DB(), agentID)
		if err != nil {
			log.Printf("[subagent] [WARN] 查同群 Worker 失败（按无同群处理）agent=%s: %v", agentID, err)
			return nil
		}
		return peers
	})
	// 工单 Worker 热驻（S3，2026-12-06）：默认关。开启后同一 (bot_id, project_key)
	// 复用同一 Worker 实例，上下文跨任务累积；关闭即回到一单一隔离。
	subAgentDispatcher.WithWorkerHotResident(cfg.Agent.WorkerHotResident)
	if cfg.Agent.WorkerHotResident && !cfg.Agent.DomainHotResidentEnabled {
		log.Printf("[bootstrap] [WARN] agent.worker_hot_resident=true 但 domain_hot_resident_enabled=false：热驻池未建，Worker 仍按一单一隔离跑")
	}
	if cfg.Agent.DomainHotResidentEnabled && (cfg.Agent.DomainReuseRosterInject == nil || *cfg.Agent.DomainReuseRosterInject) {
		// 空闲领域清单注入：MetaAgent 每轮见【空闲领域Agent】段，自主判定强相关复用 vs 弱相关新建。
		agentSvc.SetIdleRosterProvider(subAgentDispatcher)
	}
	// 任务台账注入（2026-08-28 旧需求重派事故根治）：MetaAgent 每轮见【任务台账】段——
	// 派发任务的机器权威状态（完成/失败+原因/进行中），完成项禁止重新派发查询，防旧需求返工。
	agentSvc.SetTaskLedgerProvider(subAgentDispatcher.TaskLedgerBrief)
	// 记忆索引槽（TODO #20③+#22③，memory_index.go）：会话启动注入一行式沉淀索引
	// （行数/runes 双配额 + 超限重写指令），untrusted 围栏行结构性丢弃（信任分层）。
	agentSvc.SetMemoryIndexProvider(newMemoryIndexProvider(pgStore.Knowledge, cfg.Agent.MemoryIndexMaxLines, cfg.Agent.MemoryIndexMaxRunes))
	// 角色自进化准则注入（role_evolution_prompts）：MetaAgent 系统提示与子 Agent 派发前缀
	// 追加该角色积累的行为准则；同一闭包供 ReactService 与 Dispatcher 两侧消费。
	// 未写入过准则的角色返回空串（零注入）；5s 超时 best-effort，读失败按无准则处理。
	evolutionPromptOf := func(roleID string) string {
		if roleEvolutionStore == nil {
			return ""
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		rec, err := roleEvolutionStore.Get(ctx, roleID)
		if err != nil || rec == nil {
			return ""
		}
		return rec.Content
	}
	agentSvc.SetEvolutionPromptProvider(evolutionPromptOf)
	subAgentDispatcher.WithEvolutionPromptProvider(evolutionPromptOf)
	agentSvc.SetIdleTTLArmer(subAgentDispatcher)
	// 活动证据展示面（TODO 第10项②）：ListAgents 填充各节点 ActivityKind/LastActivityAgo，
	// TUI/Web 渲染 "in <tool> · active Xs ago" 让假死可见。
	agentSvc.SetActivityEvidenceProvider(subAgentDispatcher)
	// 热驻模式下挂起恢复走全树唤醒（ResumeSessionAgents）；旧 resumePausedDomain
	// 仅在热驻关闭或进程重启槽丢失时兜底。
	if cfg.Agent.DomainHotResidentEnabled {
		agentSvc.SetSessionAgentWaker(subAgentDispatcher)
		agentSvc.SetHotResident(true)
	}
	// 软停止（TODO #37）：会话 Stop 先标记再触发子 Agent cancel，dispatcher 收尾分支
	// 把 domain 落 Paused（存 history 可续跑）、叶子部分回灌；倒计时到期硬销毁。
	agentSvc.SetSoftStopMarker(subAgentDispatcher)
	agentSvc.SetStopCountdown(time.Duration(cfg.Agent.StopDestroyCountdownSec) * time.Second)
	// 默认恢复历史会话：从 session_history 恢复最近 50 个会话到内存，
	// 保证重启后长任务上下文可见；显式 restore_sessions: false 关闭。
	// 恢复失败仅记录日志，不阻断启动。
	if cfg.Agent.RestoreSessions == nil || *cfg.Agent.RestoreSessions {
		agentSvc.RestoreSessions(ctx, 50)
	}

	// 第十六步半：插件系统（设计文档《插件系统设计 v2》）。
	// 热插拔插件：MCP 桥（web_search / computer_use 等）+ bundle 外部插件包。
	// plugins.yaml 与 config.yaml 同目录；plugins.d/ 亦与配置同目录（外部插件包目录）。
	// 装配：manager → 注入 mcp 工厂 → Load（异步预热）→ 注入角色可见性回调。
	// Load 开异步预热（WithAsyncEnable）：实例表同步建好即返回，enabled 插件的
	// enable（docker 容器拉起/MCP 握手，可能耗时几十秒）在后台并行执行，不拖慢
	// CLI 启动；单个插件失败仅记日志，预热完成打汇总日志。Load/Reload 配置损坏
	// 不阻断启动（插件系统为可选能力，仅记录）。
	pluginManager := plugins.NewManager(toolRegistry,
		plugins.WithLogger(slog.Default()),
		plugins.WithConfigDir(filepath.Dir(paths.ConfigPath)),
		plugins.WithBundlesDir(filepath.Join(filepath.Dir(paths.ConfigPath), "plugins.d")),
		plugins.WithSkillPool(skillPool),
		plugins.WithWorkDir(workDir),
		plugins.WithAsyncEnable(true),
		plugins.WithMCPFactory(func(id string, settings map[string]any, deps plugins.Deps) (plugins.Plugin, error) {
			return mcpbridge.NewFromSettings(id, settings, deps)
		}),
	)
	// Docker 残留回收（2026-10-28）：在 Load 之前同步跑——插件预热会并行创建 keeper，
	// 先清掉上次遗留的已停止 bma-plugin-* 容器与悬空镜像，避免启动一次攒一堆。
	// 运行中的 keeper（可能被另一个 BMA 实例（tui + server 多开）使用）不动。
	// 失败/无 docker 均不阻断启动。
	{
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		res := pluginManager.CleanupDocker(cleanCtx, false)
		cleanCancel()
		if len(res.RemovedContainers) > 0 || res.PrunedImages > 0 || len(res.Errors) > 0 {
			log.Printf("[bootstrap] docker 残留清理: removed=%v pruned_images=%d reclaimed=%q errors=%v",
				res.RemovedContainers, res.PrunedImages, res.Reclaimed, res.Errors)
		}
	}
	if err := pluginManager.Load(ctx); err != nil {
		log.Printf("[bootstrap] plugins load failed (non-fatal): %v", err)
	}
	// Docker 依赖自检（2026-10-28）：启动不再校验模型连通性，改为校验容器——
	// docker 可用性 / 启用插件的镜像是否就绪 / bma 项目容器是否在跑，全部只告警不阻断
	//（媒体插件不可用时其余功能照常）。异步等预热完成后再报，避免预热窗口误报。
	go func() {
		pluginManager.WaitWarmup()
		checkCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		rep := pluginManager.DockerReport(checkCtx)
		if !rep.Healthy() {
			log.Printf("[bootstrap] [WARN] docker 依赖自检未全通过（启动继续，可在插件页重载/重建镜像）: %s", rep.Summary())
			return
		}
		log.Printf("[bootstrap] docker 依赖自检通过: %s", rep.Summary())
	}()

	// 外部 Agent 注册表（CallExternalAgent 数据源）：external_agents.yaml 与 config.yaml
	// 同目录；缺文件返回空配置（零行为变化），解析失败仅记日志不阻断启动（同 plugins 惯例）。
	extAgentCfgPath := externalAgentConfigPath(paths.ConfigPath)
	if extCfg, err := config.LoadExternalAgentsConfig(extAgentCfgPath); err != nil {
		log.Printf("[bootstrap] external agents load failed (non-fatal): %v", err)
	} else {
		toolRegistry.SetExternalAgentDefs(externalAgentDefsFromConfig(extCfg))
	}
	// reload 闭包：POST /api/external-agents/reload 重读 yaml 并整表热更新（Schema 描述下轮生效）。
	reloadExternalAgents := func() ([]tool.ExternalAgentDef, error) {
		extCfg, err := config.LoadExternalAgentsConfig(extAgentCfgPath)
		if err != nil {
			return nil, err
		}
		defs := externalAgentDefsFromConfig(extCfg)
		toolRegistry.SetExternalAgentDefs(defs)
		return defs, nil
	}
	// 角色可见性：meta/domain/动态角色按 Manifest.Roles 判定插件工具是否可见（§4.3）。
	// 惰性回调（会话/调用期求值），预热窗口内未就绪的插件工具自然不可见，与降级语义一致。
	agentSvc.SetPluginVisibility(pluginManager.ToolVisibility)
	// 顶层必备插件工具（plugins.yaml settings.top_level）：fast/daily 会话启动时预挂到
	// 顶层 Agent scope（agent 包据此调 tool.Registry.MountPreApprovedForScope），
	// 使顶层对接用户直接具备联网搜索等能力；子 Agent 不预挂。
	// 预热窗口内先 WaitWarmup 等首批插件就绪再取名清单：MCP 工具名只有连接后
	// ListTools 才可知（配置/manifest 无静态声明），不等待会让窗口内新建的会话
	// 整个生命周期缺席预挂工具——等待语义对齐旧同步 Load（只是从启动期移到首个会话期）。
	agentSvc.SetTopLevelToolsProvider(func() []string {
		pluginManager.WaitWarmup()
		return pluginManager.TopLevelTools()
	})
	// 会话级指定插件解析器（KIMI 式插件选择）：把用户勾选的插件 ID 解析为
	// 展示名 + 已注册工具名（带 <pluginID>__ 前缀）；仅 enabled 且 running 的插件
	// 有效，其余（不存在/未启用/未运行/预热中）归入 invalid 由调用方处理。
	// 惰性求值（勾选/起跑期调用），同样先 WaitWarmup 等首批插件就绪再判定。
	agentSvc.SetPluginToolsResolver(func(ids []string) (valid []agent.PinnedPluginInfo, invalid []string) {
		pluginManager.WaitWarmup()
		infos := make(map[string]plugins.Info, len(ids))
		for _, info := range pluginManager.List() {
			infos[info.ID] = info
		}
		for _, id := range ids {
			info, ok := infos[id]
			if !ok || !info.Enabled || info.State != plugins.StateRunning || len(info.Tools) == 0 {
				invalid = append(invalid, id)
				continue
			}
			name := info.Name
			if name == "" {
				name = info.ID
			}
			valid = append(valid, agent.PinnedPluginInfo{ID: info.ID, Name: name, Tools: info.Tools})
		}
		return valid, invalid
	})
	subAgentDispatcher.WithPluginVisibility(pluginManager.ToolVisibility)
	// 会话档位只读回调（TODO #14 T22）：热驻槽 enterIdle 固化档位 + 隐式复用档位守卫。
	subAgentDispatcher.WithSessionGearResolver(agentSvc.SessionGear)
	// 顶层会话角色解析（A-01）：fast→doc_assistant / daily→domain / cluster→meta，
	// 权限、可授工具与心跳分类不再把顶层一律当成 meta。
	subAgentDispatcher.WithSessionRoleResolver(agentSvc.TopLevelRoleID)
	// 领域注册表派发匹配（TODO #17 T24）：档案快照 + 记忆链两个只读回调，
	// 派发侧按名字/别名/路径匹配命中后注入冷复活种子；store 与 dispatcher 解耦。
	subAgentDispatcher.SetDomainProfileHook(func(ctx context.Context) []*subagent.DomainProfile {
		recs, err := pgStore.Knowledge.ListDomainProfiles(ctx)
		if err != nil {
			log.Printf("[bootstrap] list domain profiles failed (non-fatal): %v", err)
			return nil
		}
		out := make([]*subagent.DomainProfile, 0, len(recs))
		for _, r := range recs {
			p := &subagent.DomainProfile{
				Domain:      strFromMeta(r.Meta, "domain"),
				DisplayName: strFromMeta(r.Meta, "display_name"),
				Subproject:  strFromMeta(r.Meta, "subproject"),
				Summary:     r.Content,
				Aliases:     strSliceFromMeta(r.Meta, "aliases"),
				Files:       strSliceFromMeta(r.Meta, "files"),
			}
			if p.Domain == "" {
				continue
			}
			if p.DisplayName == "" {
				p.DisplayName = p.Domain
			}
			out = append(out, p)
		}
		return out
	})
	subAgentDispatcher.SetDomainMemoryHook(func(ctx context.Context, domain string, n int) []string {
		recs, err := pgStore.Knowledge.QueryBlockMemoryByDomain(ctx, domain, n)
		if err != nil {
			log.Printf("[bootstrap] query block memory by domain failed (non-fatal): %v", err)
			return nil
		}
		out := make([]string, 0, len(recs))
		for _, r := range recs {
			out = append(out, r.Content)
		}
		return out
	})
	// 档案增量写入（TODO #17 T25）：块记忆收尾旁路把 files_modified 并进档案文件清单。
	subAgentDispatcher.SetDomainProfileSink(func(ctx context.Context, up subagent.DomainProfileUpdate) {
		if err := pgStore.Knowledge.UpsertDomainProfile(ctx, store.DomainProfileUpsert{
			Domain:  up.Domain,
			Files:   up.Files,
			Summary: up.Summary,
			Source:  "block_memory",
		}); err != nil {
			log.Printf("[bootstrap] upsert domain profile failed (non-fatal): domain=%s err=%v", up.Domain, err)
		}
	})
	// PROJECT.md 领域分区种子导入（TODO #17 T26）：Ensure/RefreshProjectDoc 成功后把
	// 解析出的领域分区预先登记进领域注册表（source=project_md，冷启动种子）。
	project.SetDomainSeedHook(func(ctx context.Context, workDir string, seeds []project.DomainSeed) {
		for _, s := range seeds {
			if err := pgStore.Knowledge.UpsertDomainProfile(ctx, store.DomainProfileUpsert{
				Domain:      s.Name,
				DisplayName: s.Name,
				Files:       s.Files,
				Summary:     s.Purpose,
				Fingerprint: strings.TrimSpace(s.Name + "：" + s.Purpose),
				Source:      "project_md",
			}); err != nil {
				log.Printf("[bootstrap] seed domain profile failed (non-fatal): domain=%s err=%v", s.Name, err)
			}
		}
	})
	// 角色工具硬门的插件并集（T13）：上方 gate 闭包经 pluginVis 延迟取值。
	pluginVis = pluginManager.ToolVisibility
	// 挂载天花板（TODO #52）：tool.Registry 同一回调校验 tool_mount/派发 tools_hint
	// 是否越界（工具包不反向依赖 plugins，经同一函数值注入）。
	toolRegistry.SetPluginVisibility(pluginManager.ToolVisibility)
	// 插件管理工具组（TODO #51 Agent 自安装闭环）：plugin_search/install/enable/disable/list
	// 经适配器注入 tool.Registry（tool 包不反向依赖 plugins）。
	toolRegistry.SetPluginManager(plugins.NewToolManagerAdapter(pluginManager))

	// 第十七步：创建 HTTP SessionManager 并注入依赖。
	sessionMgr := server.NewSessionManager(agentSvc)
	sessionMgr.SetLogger(sessionLogger)
	sessionMgr.SetPostgresStore(pgStore)
	sessionMgr.SetModelFactory(modelFactory)
	// 历史账本（/api/history/turns）：轮次投影是纯读 SQL，直接接 SessionStore，
	// 不绕 Agent 门面（门面只认内存会话表，读不到已结束会话的轮次边界）。
	sessionMgr.SetHistoryTurnStore(pgStore.Session)

	// 定时任务定义文件化：定义唯一活源为 schedules/<id>.yaml（与配置同目录，
	// 推导方式同上方 plugins.d），PG dag_jobs 退化为运行态载体；FileStore
	// 包装 pgStore 完成定义/运行态拆分，对 Scheduler/Handler/hook 接口不变。
	schedulesDir := filepath.Join(filepath.Dir(paths.ConfigPath), "schedules")
	dagStore, err := dag.NewFileStore(pgStore, schedulesDir)
	if err != nil {
		return nil, fmt.Errorf("init dag file store %s: %w", schedulesDir, err)
	}
	dagStore.SetLogger(sessionLogger)

	// 界面部件（Widget）：widgets/<id>/ 目录包（与 schedules/ 同目录推导），文件即
	// 唯一事实源，Manager 按 mtime 增量热载。注入：HTTP 管理面（App.Widgets →
	// router.go SetWidgetManager）、ShowArtifact kind=widget 的存在/启用校验、
	// widget_save 工具（保存成功后推 __reload__ 热刷新已打开的卡片）。
	widgetsDir := filepath.Join(filepath.Dir(paths.ConfigPath), "widgets")
	widgetMgr, err := widgets.NewManager(widgetsDir)
	if err != nil {
		return nil, fmt.Errorf("init widgets manager %s: %w", widgetsDir, err)
	}
	widgetMgr.SetLogger(sessionLogger)
	toolRegistry.SetWidgetLookup(func(id string) (string, bool, bool) {
		info, ok := widgetMgr.Get(id)
		if !ok {
			return "", false, false
		}
		return info.Name, info.Enabled, true
	})
	toolRegistry.SetWidgetManager(widgetMgr, agentSvc.PushWidgetData)
	// owner 归属（TODO #18-8 多租户预留）：widget_save 落盘 Manifest.owner。
	// 运行态会话内存当前不维护 user_id（owner 列仅落在 events/messages 等持久层），
	// 会话 owner 来源接线后在此替换；返回空串时 owner 字段留空（不阻断保存）。
	toolRegistry.SetWidgetOwnerResolver(func(sessionID string) string {
		return "" // TODO(#18-8): 会话 owner 来源接线后返回 s.Owner
	})
	// 连接器调度器（2026-10-17 Widget「连接器」）：api/mcp 连接器按 interval_sec 定时
	// 执行，结果经 BroadcastWidgetData 广播到打开部件的会话（widget_data 瞬时通道，
	// 与 POST /widgets/push 同款出口；push 语义不变，只是新调用方）。mcp 工具调用经
	// toolRegistry.Dispatch（ctx 注入主工作目录，与工作流量产程序化调用同口径）。
	// 生命周期跟 startDataMaintenance 同款装配：goroutine + ctx 取消，cleanup 里停。
	connectorSchedCtx, connectorSchedCancel := context.WithCancel(context.Background())
	connectorSched := widgets.NewConnectorScheduler(widgetMgr, agentSvc.BroadcastWidgetData)
	connectorSched.SetMCPToolCaller(connectorToolCaller{reg: toolRegistry, workDir: workDir})
	go connectorSched.RunConnectors(connectorSchedCtx)
	// 存量迁移（幂等）：PG 里有定义但磁盘无文件的 dag_jobs 行导出为 YAML，
	// 文件已存在则跳过；导出后 PG 行保留作运行态。失败不阻断启动。
	if n, err := dagStore.Migrate(ctx); err != nil {
		log.Printf("[bootstrap] dag schedules migrate failed (non-fatal): %v", err)
	} else if n > 0 {
		log.Printf("[bootstrap] dag schedules migrated: %d 条存量任务已导出到 %s", n, schedulesDir)
	}

	// 第十八步：若 DAG 功能开启，创建并启动 DAG 调度器。
	var dagScheduler *dag.Scheduler
	if cfg.Agent.DAGEnabled {
		dagScheduler = dag.NewScheduler(dagStore, sessionMgr, 10*time.Second)
		dagScheduler.SetLogger(sessionLogger)
		dagScheduler.Start(ctx)
	}

	// 第十九步：创建 DAG HTTP 处理器。
	dagHandler := server.NewDAGHandler(dagStore, dagScheduler)

	// 第十九步附：启动工作流引擎（重启恢复 running runs / running unit 标回 pending）+
	// 创建 HTTP 处理器（2026-10-16）。
	workflowEngine.Start(ctx)
	workflowHandler := server.NewWorkflowHandler(workflowEngine)
	workflowHandler.SetSessionWorkDirProvider(agentSvc)

	// 第十九步附a：Bot 名册（SuperAgent 与 Bot 模式重构 Phase 1，2026-12-01）。
	// 播种 8 个内置 Bot；失败只告警不阻断（名册缺失只影响派工，不影响已有会话）。
	botRoster, botStore, botErr := buildBotRoster(ctx, pgStore, roleRegistry, &botToolCatalog{reg: toolRegistry}, botOwner, modelFactory)
	var botHandler *server.BotHandler
	if botErr != nil {
		log.Printf("[bootstrap] [WARN] Bot 名册装配失败（派工能力缺失，其余功能不受影响）: %v", botErr)
	} else {
		botHandler = server.NewBotHandler(botStore)
		botHandler.RuntimeModels = func(ctx context.Context) map[string]map[string]any {
			out := map[string]map[string]any{}
			if modelFactory == nil || botStore == nil {
				return out
			}
			rows, err := botStore.ListBots(ctx, botOwner)
			if err != nil {
				return out
			}
			specs := make(map[string]model.BotProfile, len(rows))
			ids := make([]string, 0, len(rows))
			for _, r := range rows {
				sp := model.BotProfile{BotID: r.ID, Name: r.Name, Duties: r.Duties, Auto: r.ModelID == "" || r.ModelID == bot.ModelAuto}
				specs[r.ID] = sp
				ids = append(ids, r.ID)
			}
			for bid, rm := range modelFactory.BotRuntimeModels(ids, specs) {
				out[bid] = map[string]any{
					"model_id": rm.ModelID, "model_name": rm.ModelName, "model_label": rm.ModelLabel,
					"selected_label": rm.SelectedLabel, "fallback_used": rm.FallbackUsed,
					"in_cooldown": rm.InCooldown, "mode": rm.Mode,
				}
			}
			return out
		}
		botHandler.Roster = botRoster
		botHandler.Catalog = &botToolCatalog{reg: toolRegistry}
		botHandler.Owner = botOwner
		// Bot 规格变更（尤其 model_id）后重新合成运行时角色 + 同步 dynamicConfigs。
		// 模型页/花名册保存后立即生效，不必重启；permissive catalog 只用于容忍存量
		// Bot 引用已下线工具的情况（花名册编辑页的全量 Update 仍会严格校验）。
		botHandler.SyncRole = func(_ context.Context, spec bot.BotSpec) error {
			base := roleRegistry.Get(bot.BaseRoleID)
			if base == nil {
				return fmt.Errorf("基础角色 %q 不存在", bot.BaseRoleID)
			}
			def, rerr := spec.RoleFor(base, &botToolCatalog{reg: toolRegistry})
			if rerr != nil {
				return rerr
			}
			if roleRegistry.Get(def.ID) == nil {
				if rerr := roleRegistry.Register(def); rerr != nil {
					return rerr
				}
			} else if rerr := roleRegistry.Replace(def); rerr != nil {
				return rerr
			}
			if modelFactory != nil {
				modelFactory.RegisterDynamicModelConfig(def.ID, def.ModelConfig)
			}
			return nil
		}
		// 模型页只改 model_id：不重建工具面，避免把历史工具名已下线的 Bot
		// 重新注册成可派工状态；角色不存在时明确要求先修工具面。
		botHandler.SyncModel = func(_ context.Context, spec bot.BotSpec) error {
			base := roleRegistry.Get(bot.BaseRoleID)
			if base == nil {
				return fmt.Errorf("基础角色 %q 不存在", bot.BaseRoleID)
			}
			existing := roleRegistry.Get(spec.RuntimeRoleID())
			if existing == nil {
				// 角色缺失（启动注册漏了/被清理）：按严格工具目录补注册；工具面
				// 真有坏名字就明确失败，让用户去花名册修，而不是静默注册坏角色。
				def, rerr := spec.RoleFor(base, &botToolCatalog{reg: toolRegistry})
				if rerr != nil {
					return rerr
				}
				if rerr := roleRegistry.Register(def); rerr != nil {
					return rerr
				}
				if modelFactory != nil {
					modelFactory.RegisterDynamicModelConfig(def.ID, def.ModelConfig)
				}
				return nil
			}
			// 角色已存在：只替换 ModelConfig，不重建工具面（容忍历史坏工具名）。
			def, rerr := spec.RoleFor(base, bot.ToolCatalogFunc(func(string) bool { return true }))
			if rerr != nil {
				return rerr
			}
			copyDef := *existing
			copyDef.ModelConfig = def.ModelConfig
			if rerr := roleRegistry.Replace(&copyDef); rerr != nil {
				return rerr
			}
			if modelFactory != nil {
				modelFactory.RegisterDynamicModelConfig(copyDef.ID, copyDef.ModelConfig)
			}
			return nil
		}
		// 删除模型时 Bot 的 model_id 不阻塞：清成“自动跟随 domain”，下一次派发重新取模型。
		// 这一步必须在 registry.Delete 之前完成；写库失败则中止删除（由 ModelFactory 处理）。
		if modelFactory != nil {
			modelFactory.SetModelDetachHook(func(modelID string) ([]string, error) {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				var detached []string
				for _, spec := range botRoster.List() {
					if spec.ModelID != modelID {
						continue
					}
					spec.ModelID = bot.ModelAuto
					if err := botStore.UpsertBot(ctx, botSpecToRow(spec)); err != nil {
						return detached, fmt.Errorf("Bot %s（%s）写库失败: %w", spec.Name, spec.ID, err)
					}
					botRoster.Put(spec)
					if err := botHandler.SyncModel(ctx, spec); err != nil {
						// 角色同步失败不回滚删除：Bot 已指向“自动”，下一次派发/重启会重新解析。
						log.Printf("[bootstrap] [WARN] 模型 %s 删除时同步 Bot %s 失败（已改为跟随 domain）: %v",
							modelID, spec.ID, err)
					}
					detached = append(detached, fmt.Sprintf("Bot %s（%s）", spec.Name, spec.ID))
				}
				return detached, nil
			})
		}
		log.Printf("[bootstrap] bot roster: %d 个 Bot（启用 %d）",
			len(botRoster.List()), len(botRoster.Enabled()))
	}

	// 第十九步附a2：群（Bot 模式，2026-12-02 → S7 降级，2026-12-06）。
	//
	// 群从"项目边界 + 入口"降级为**协作房间**：它是多 Worker 一起干活时用
	// create_group 拉的房间，不再是建会话/建工单的前置。所以这里不再注入
	// DefaultWorkDir / EnabledBotIDs（那是给已删除的 ensure 入口用的），也不预拉人。
	var groupHandler *server.GroupHandler
	var projectChatAPI *server.ProjectChatAPI
	if pgStore != nil {
		groupHandler = &server.GroupHandler{
			Store: &groupStoreAdapter{db: pgStore.DB()},
			Owner: botOwner,
		}
		if botStore != nil {
			// 拉人进群前校验 Bot 存在（避免群成员指向不存在的 Bot）。
			groupHandler.BotExists = func(ctx context.Context, botID string) (bool, error) {
				_, ok, err := botStore.GetBot(ctx, botID)
				return ok, err
			}
		}
		// 群名自动生成（2026-12-04）：轻量模型读懂群里的需求后起名，返回「××工作群」。
		// 会话创建时也会异步自动命名（占位名才覆盖），这里是用户点「重新取名」的手动入口。
		if agentSvc != nil {
			groupHandler.AutoNameFn = func(ctx context.Context, groupID, seed string) (string, error) {
				return agentSvc.AutoNameGroup(ctx, groupID, seed)
			}
		}
	}

	// 第十九步附a3：工单只读端点（2026-12-04，批次 C1）。
	// 列表与详情给群页/工单页；写入口仍在 superagent.Core，HTTP 不开口子。
	var ticketHandler *server.TicketHandler
	if pgStore != nil {
		ticketHandler = &server.TicketHandler{DB: pgStore.DB(), Owner: botOwner}
	}

	// 第十九步附b：SuperAgent 工单控制面（Bot 模式 Phase 2，2026-12-02）。
	// 把 10 个工单工具注册进 Registry 并接线 Core/Executor。
	// 失败只告警不阻断：工单能力缺失只影响 Bot 模式，既有会话与 AgentTeam 路径不受影响。
	//
	// **必须在 role_tool_gate 之前完成注册**（gate 的 resolver 是延迟取值，注册表
	// 先于首次 Dispatch 齐备即可）；roles.yaml 里 bot_router 的白名单已含这些工具名，
	// 注册晚一步 Router 首调就报"未知工具"。
	superWiring := wireSuperAgent(pgStore, botRoster, subAgentDispatcher, toolRegistry, roleRegistry, modelFactory, botOwner, workersRoot)
	if superWiring == nil {
		log.Printf("[bootstrap] [WARN] SuperAgent 装配跳过（工单能力不可用，其余功能不受影响）")
	} else if inject, reason := shouldInjectSupervisor(
		cfg.Agent.BotModeEnabled, superWiring != nil, roleRegistry.Get(bot.RouterRoleID) != nil,
	); !inject {
		log.Printf("[bootstrap] supervisor 入口未启用: %s", reason)
	} else if err := agentSvc.SetSupervisorRole(bot.RouterRoleID); err != nil {
		// 注入失败只告警并保持旧档位映射——宁可走旧路径，也不让所有会话起不来。
		log.Printf("[bootstrap] [WARN] 总管入口未生效（会话仍按档位映射解析顶层角色）: %v", err)
	} else {
		log.Printf("[bootstrap] supervisor: %s（工单 %d 个工具已就绪）",
			reason, len(superWiring.Tickets))
	}

	// 群信息与总管入口上下文（批次 B1/B2）：与工单工具是否注册成功无关——
	// 建群/建会话/看【名册与工单索引】这些事不该因为工具注册失败而全部失效。
	if pgStore != nil && pgStore.DB() != nil {
		agentSvc.SetGroupInfoProvider(func(ctx context.Context, groupID string) (string, bool, error) {
			g, ok, err := store.GetBotGroup(ctx, pgStore.DB(), botOwner, groupID)
			if err != nil || !ok {
				return "", ok, err
			}
			return g.WorkDir, true, nil
		})
		agentSvc.SetSupervisorBlockProvider(func(ctx context.Context, sessionID, groupID string) string {
			return supervisorContextBlockMode(ctx, pgStore.DB(), botOwner, groupID, agentSvc.IsFreshLoopSession(ctx, sessionID))
		})
	}

	// 工单回执与控制命令（批次 B4/B5，2026-12-04）。
	//
	// 三条接线都放在这里而不是 wireSuperAgent：它们要 agent 服务（会话侧投递与
	// 命令拦截），而 agent 服务必须在工具注册之后才构造。wireSuperAgent 里留了
	// Deps/Wiring 引用，这里补完最后一段。
	if superWiring != nil && pgStore != nil && pgStore.DB() != nil {
		wireSuperagentRuntime(ctx, pgStore.DB(), botOwner, superWiring, agentSvc)

		// 僵尸执行单回收（2026-12-25）：上次进程重启留下的 running/assigned 单，
		// 其 Worker 已不在本进程内存（此前只记审计不改状态，导致路由永远卡在 awaiting_child）。
		if subAgentDispatcher != nil {
			go func() {
				select {
				case <-ctx.Done():
					return
				case <-time.After(4 * time.Second):
				}
				reconcileZombieTickets(ctx, pgStore.DB(), botOwner, subAgentDispatcher, superWiring.Core, agentSvc)
			}()
		}
		// 纯净循环（一 Bot 一轮、用完即退役清空记忆、路由自动验收循环）：对开启
		// fresh_loop 的会话生效，普通会话零影响。
		registerFreshLoopRuntime(ctx, pgStore.DB(), botOwner, botRoster, roleRegistry,
			modelFactory, subAgentDispatcher, agentSvc, redisStore.AgentMsg, superWiring)
		// 项目群自治模式（可复用专家 + 微信群式 @ 协作 + Lead 验收闭环）。
		if pgRT := registerProjectGroupRuntime(ctx, pgStore.DB(), botOwner, botRoster, roleRegistry,
			modelFactory, subAgentDispatcher, agentSvc, toolRegistry, superWiring); pgRT != nil {
			projectChatAPI = &server.ProjectChatAPI{DB: pgStore.DB(), Owner: botOwner, Speaker: pgRT}
		}
		// 验收/退回/取消的 HTTP 入口：翻译成与群里一模一样的控制命令，交同一个
		// Gate 执行器——HTTP 层不直接改状态（否则绕过状态机、审计与并发闸）。
		if ticketHandler != nil {
			// 线程内发言（D1）：与群内 @Bot 走同一条投递实现（装配层已接好）。
			ticketHandler.ThreadMessage = func(ctx context.Context, ticketID, content string) (bool, string, error) {
				return agentSvc.PostTicketThread(ctx, ticketID, content)
			}
			ticketHandler.Command = func(ctx context.Context, ticketID, command, note string) (string, error) {
				if command == "retry" {
					tk, err := superWiring.Core.Get(ctx, ticketID)
					if err != nil {
						return "工单不存在", err
					}
					bid := strings.TrimSpace(tk.BotID)
					// 已归档 Bot 不能直接重派（名册已注销）：退回 ready 并清 bot_id，唤醒路由派新 Bot。
					botAlive := false
					if bid != "" {
						if _, ok := botRoster.Get(bid); ok {
							botAlive = true
						}
					}
					fields := map[string]any{}
					if !botAlive || superagent.IsFreshLoopTicket(tk) {
						fields["bot_id"] = ""
					}
					if _, err := superWiring.Core.Transition(ctx, superagent.TransitionRequest{
						TicketID: ticketID, To: ticketpkg.StatusReady, Actor: ticketpkg.ActorHuman, ActorID: "user",
						Note: "用户点击重新派活（" + strings.TrimSpace(note) + "）",
					}); err != nil {
						return "重派失败（仅失败或已停止工单可重派）：" + err.Error(), err
					}
					if len(fields) > 0 {
						_ = superWiring.Core.UpdateTicketFields(ctx, ticketID, fields)
					}
					_ = store.SetTicketLastError(ctx, pgStore.DB(), ticketID, "")
					if _, cleared := fields["bot_id"]; cleared {
						agentSvc.WakeSuspended(tk.SessionID, "【系统·用户要求重试】工单 "+ticketID+" 已退回待派，请立即分配/新建执行 Bot 并派工（纯净循环必须新建 Bot）。")
						return "原执行者已退役或不可用，已通知路由重新安排 Worker", nil
					}
					if _, runErr := superWiring.Executor.Run(ctx, superagent.RunRequest{TicketID: ticketID, SeedGoal: note}); runErr != nil {
						return "重派失败：" + runErr.Error(), runErr
					}
					return "已重新派给原 Worker 执行", nil
				}
				text := "/" + command
				if ticketID != "" {
					text += " " + ticketID
				}
				if note != "" {
					text += " " + note
				}
				res := superWiring.Gate.ExecuteCommand(ctx, superWiring.Core, botOwner, "", text)
				return res.Reply, res.Err
			}
		}
	}

	// 第十九步附二：可视化编排引擎（2026-10-18，扣子/Dify 式节点图）+ HTTP 处理器。
	var flowEngine *flow.Engine
	var flowHandler *server.FlowHandler
	if fe := buildFlowEngine(cfg, pgStore, toolRegistry, modelFactory, sessionLogger); fe != nil {
		flowEngine = fe
		flowEngine.Start(ctx)
		flowHandler = server.NewFlowHandler(flowEngine)
		flowHandler.SetSessionWorkDirProvider(agentSvc)
	}

	// 第十九步附三：会话指令模式（goal 目标 / loop 循环，2026-10-18）管理器 + HTTP 处理器。
	// 存储不可用时 goalManager=nil：端点 503、schedule_followup 未接线、会话行为不变。
	goalManager := buildGoalManager(cfg, pgStore, modelFactory, toolRegistry, agentSvc, sessionLogger)
	var directiveHandler *server.DirectiveHandler
	if goalManager != nil {
		goalManager.Start(ctx)
		directiveHandler = server.NewDirectiveHandler(goalManager)
	}

	// schedule_task 工具接线（2026-09-27）：MetaAgent 创建/更新定时任务的入口。
	// cron 合法性在此校验（标准 5 段或 Ns/Nm/Nh 相对间隔），upsert 走 dag.Store；
	// 调度器未启用（dag_enabled=false）时返回明确错误。
	toolRegistry.SetScheduleTaskHook(func(ctx context.Context, spec tool.ScheduleTaskSpec) (string, error) {
		if dagScheduler == nil {
			return "", fmt.Errorf("DAG 调度未启用（config dag_enabled=false），无法创建定时任务")
		}
		var nextFire time.Time
		if spec.Cron != "" {
			if sched, err := dag.ParseCron(spec.Cron); err == nil {
				nextFire = sched.Next(time.Now())
			} else if iv, err2 := dag.ParseInterval(spec.Cron); err2 == nil {
				nextFire = time.Now().Add(iv)
			} else {
				return "", fmt.Errorf("调度规则非法: %s（支持标准 5 段 cron 如 0 9 * * *，或相对间隔 30m/24h）", spec.Cron)
			}
		}
		now := time.Now()
		if spec.ID == "" {
			// 新建：单节点 DAG，节点 id 固定 main。
			d := &types.DAG{
				ID:      fmt.Sprintf("dag-%d", now.UnixMilli()),
				Name:    spec.Name,
				Cron:    spec.Cron,
				Enabled: spec.Enabled,
				Tasks: []*types.Task{{
					ID: "main", Goal: spec.Goal, Status: types.TaskStatusPending,
				}},
				CreatedAt: now,
				UpdatedAt: now,
			}
			if err := dagStore.SaveDAG(ctx, d); err != nil {
				return "", err
			}
			return scheduleTaskSummary("已创建定时任务", d.ID, spec, nextFire), nil
		}
		// 更新：只改名称/调度/启用；goal 仅对单节点任务可改（多节点请到页面编辑）。
		d, err := dagStore.GetDAG(ctx, spec.ID)
		if err != nil {
			return "", fmt.Errorf("任务不存在: %s", spec.ID)
		}
		d.Name, d.Cron, d.Enabled = spec.Name, spec.Cron, spec.Enabled
		if len(d.Tasks) == 1 {
			d.Tasks[0].Goal = spec.Goal
		} else {
			return "", fmt.Errorf("任务 %s 有 %d 个节点，多节点任务请到「定时任务」页面编辑", spec.ID, len(d.Tasks))
		}
		d.UpdatedAt = now
		if err := dagStore.SaveDAG(ctx, d); err != nil {
			return "", err
		}
		return scheduleTaskSummary("已更新定时任务", d.ID, spec, nextFire), nil
	})

	// 经验技能库整理器（C 库存治理）：每日随数据维护 tick 自动跑（达阈值才动手），
	// 也可经 POST /api/skills/consolidate 手动触发（忽略阈值）。
	skillCons := newSkillConsolidator(pgStore.LearnedSkills, skillPool, modelFactory, cfg.Skills.ConsolidateThreshold,
		cfg.Skills.MaxCount, cfg.Skills.EvictColdDays, cfg.Skills.EvictIdleDays, cfg.Skills.EvictIdleMaxUse)

	// 块记忆库整理器（2026-10-13）：同范式——每日 tick 达阈值自动跑（近重复合并 +
	// 零访问归档，消灭"沉淀索引超限无人整理"死结），POST /api/memory/consolidate 手动。
	// 轻量模型整理；审计写 evolution_log（复用技能库的审计表写入器）。
	memCons := newMemoryConsolidator(pgStore.Knowledge, pgStore.LearnedSkills, modelFactory, cfg.BlockMemory.ConsolidateThreshold)

	// 第十九步附：C-03 依赖就绪自动调度（默认关闭）。
	var autoDispatcher *team.ReadyScheduler
	var autoDispatchCancel context.CancelFunc
	var autoAttemptStore team.AttemptStore
	if cfg.Agent.AutoDispatchEnabled {
		// 方案硬要求：开启自动调度时 Manifest 与验收策略必须 enforce，否则 fail-fast。
		if cfg.Agent.ContextManifestMode != "enforce" || cfg.Agent.VerificationPolicyMode != "enforce" {
			connectorSchedCancel()
			return nil, fmt.Errorf("auto_dispatch requires context_manifest_mode=enforce and verification_policy_mode=enforce (got %q/%q)",
				cfg.Agent.ContextManifestMode, cfg.Agent.VerificationPolicyMode)
		}
		// 持久防重必须真库：建表失败直接拒启，不能退回内存假装持久。
		if pgStore == nil || pgStore.DB() == nil {
			connectorSchedCancel()
			return nil, fmt.Errorf("auto_dispatch requires PostgreSQL for durable attempt fencing")
		}
		if err := store.EnsureDispatchAttemptsSchema(pgStore.DB()); err != nil {
			connectorSchedCancel()
			return nil, fmt.Errorf("auto dispatch schema: %w", err)
		}
		var attStore team.AttemptStore = store.NewPostgresAttemptStore(pgStore.DB())
		autoAttemptStore = attStore
		subAgentDispatcher.WithAutoDispatchRoles(cfg.Agent.AutoDispatchRoles)
		subAgentDispatcher.WithAttemptFinisher(func(ctx context.Context, attemptID, status, resultID, errText string) {
			if err := autoAttemptStore.MarkTerminal(ctx, attemptID, status, resultID, errText); err != nil {
				log.Printf("[bootstrap] mark attempt terminal failed: %s err=%v", attemptID, err)
			}
		})
		// B-11 跨进程：先把上次进程的 reserved/running 标 interrupted。
		// 默认不自动重放；resume_interrupted=true 时由调度器建新 attempt_no。
		if n, err := attStore.MarkInterrupted(context.Background()); err != nil {
			log.Printf("[bootstrap] mark interrupted attempts failed (non-fatal): %v", err)
		} else if n > 0 {
			log.Printf("[bootstrap] marked %d dispatch attempt(s) interrupted (resume_interrupted=%v)", n, cfg.Agent.ResumeInterrupted)
		}
		autoDispatcher = team.NewReadyScheduler(rt.Boards.GetRestored, rt.Boards.Sessions, attStore, subAgentDispatcher, cfg.Agent.AutoDispatchRoles)
		autoDispatcher.Rescan = time.Duration(cfg.Agent.AutoDispatchRescanSec) * time.Second
		autoDispatcher.FailurePolicy = cfg.Agent.AutoDispatchFailurePolicy
		autoDispatcher.ResumeInterrupted = cfg.Agent.ResumeInterrupted
		autoDispatcher.MaxAttempts = cfg.Agent.AutoDispatchMaxAttempts
		autoDispatcher.Context = func(sid string) context.Context {
			c := tool.WithSessionID(agent.WithAgentID(context.Background(), sid), sid)
			return tool.WithWorkDir(c, workDir)
		}
		subAgentDispatcher.WithReadyTrigger(func(sid string) {
			if sid != "" {
				_ = autoDispatcher.Reconcile(context.Background(), sid)
			}
		})
		schedCtx, cancel := context.WithCancel(context.Background())
		autoDispatchCancel = cancel
		// 启动恢复：先对账恢复的看板，再开放定时扫描。
		go func() {
			for _, sid := range rt.Boards.Sessions() {
				if err := autoDispatcher.Reconcile(schedCtx, sid); err != nil {
					log.Printf("[bootstrap] startup reconcile %s failed: %v", sid, err)
				}
			}
		}()
		autoDispatcher.Start(schedCtx)
		log.Printf("[bootstrap] auto dispatch enabled: roles=%v rescan=%ds max_attempts=%d", cfg.Agent.AutoDispatchRoles, cfg.Agent.AutoDispatchRescanSec, cfg.Agent.AutoDispatchMaxAttempts)
	}

	// 第十九步附一：C-06 自认领（默认关闭）。
	var selfClaimSvc *team.ClaimService
	var selfClaimStore team.ClaimStore
	var selfClaimSup *team.WorkerSupervisor
	var selfClaimCancel context.CancelFunc
	if cfg.Agent.SelfClaimEnabled {
		if pgStore != nil && pgStore.DB() != nil {
			if err := store.EnsureTeamTaskSchema(context.Background(), pgStore.DB()); err != nil {
				log.Printf("[bootstrap] self claim schema failed (fallback memory): %v", err)
				selfClaimStore = team.NewMemoryClaimStore()
			} else {
				selfClaimStore = store.NewTeamTaskStore(pgStore.DB())
			}
		} else {
			selfClaimStore = team.NewMemoryClaimStore()
		}
		allowed := map[string]bool{}
		for _, r := range cfg.Agent.SelfClaimRoles {
			allowed[strings.TrimSpace(r)] = true
		}
		selfClaimSvc = &team.ClaimService{Store: selfClaimStore, AllowedRoles: allowed}
		subAgentDispatcher.WithAutoDispatchRoles(cfg.Agent.SelfClaimRoles)
		supCtx, cancel := context.WithCancel(context.Background())
		selfClaimCancel = cancel
		selfClaimSup = team.NewWorkerSupervisor(selfClaimSvc, subAgentDispatcher,
			func() []string {
				sids, err := selfClaimStore.ListSessions(context.Background())
				if err != nil {
					log.Printf("[bootstrap] self claim list sessions: %v", err)
					return nil
				}
				return sids
			}, cfg.Agent.SelfClaimRoles)
		selfClaimSup.WorkersPerRole = cfg.Agent.SelfClaimWorkersPerRole
		selfClaimSup.Lease = time.Duration(cfg.Agent.SelfClaimLeaseSec) * time.Second
		selfClaimSup.HeartbeatInterval = time.Duration(cfg.Agent.SelfClaimHeartbeatSec) * time.Second
		selfClaimSup.Context = func(sid string) context.Context {
			c := tool.WithSessionID(agent.WithAgentID(context.Background(), sid), sid)
			return tool.WithWorkDir(c, workDir)
		}
		subAgentDispatcher.WithClaimFinisher(func(ctx context.Context, b team.ClaimBinding, status, summary, resultID string) {
			selfClaimSup.FinishClaim(ctx, b, status, summary, resultID)
		})
		selfClaimSup.Start(supCtx)
		log.Printf("[bootstrap] self claim enabled: roles=%v lease=%ds heartbeat=%ds workers/role=%d",
			cfg.Agent.SelfClaimRoles, cfg.Agent.SelfClaimLeaseSec, cfg.Agent.SelfClaimHeartbeatSec, cfg.Agent.SelfClaimWorkersPerRole)
	}

	// 第十九步附二：C-05 团队经验晋升服务（默认 shadow，不自动激活）。
	promotionSvc := agent.NewMemoryPromotionService(memoryLifecycle, agent.PromotionConfig{
		Mode: cfg.Memory.PromotionMode, AutoActivate: cfg.Memory.AutoActivate,
		MinEvalTasks: cfg.Memory.MinEvalTasks, MinEvalRepeats: cfg.Memory.MinEvalRepeats,
	})
	// C-05 同预算 eval：配置了评测任务才接线真实轻量模型 runner；未配置时禁止自动晋升。
	if len(cfg.Memory.EvalTasks) > 0 && modelFactory != nil {
		tasks := make([]agent.EvalTask, 0, len(cfg.Memory.EvalTasks))
		for i, prompt := range cfg.Memory.EvalTasks {
			if strings.TrimSpace(prompt) == "" {
				continue
			}
			tasks = append(tasks, agent.EvalTask{ID: fmt.Sprintf("eval-%d", i+1), Prompt: prompt})
		}
		if len(tasks) > 0 {
			promotionSvc.Evaluator = &agent.LLMCandidateEvaluator{
				Tasks: tasks, Repeats: cfg.Memory.MinEvalRepeats, MinTasks: cfg.Memory.MinEvalTasks,
				Call: func(ctx context.Context, prompt string) (string, error) {
					return modelFactory.CallLightweightWithRetry(ctx, prompt)
				},
			}
		}
	}
	// 绑定任务成功 + B-03 报告 passed → 团队经验候选（默认 shadow）。
	subAgentDispatcher.WithTeamCandidateSink(func(ctx context.Context, c subagent.TeamCandidateInput) {
		if cfg.Memory.PromotionMode == "off" {
			return
		}
		if _, err := promotionSvc.SubmitTeamCandidate(ctx, agent.TeamCandidate{
			ProjectKey: c.ProjectKey, RoleID: c.RoleID, TaskType: c.TaskType, Content: c.Content,
			SourceSession: c.SourceSession, SourceTask: c.SourceTask, SourceAttempt: c.SourceAttempt,
			SourceResultID: c.SourceResultID, SourceVerificationReportID: c.SourceVerificationReportID,
			SpecVersion: c.SpecVersion, ContextManifestHash: c.ContextManifestHash,
			SourceStatus: c.SourceStatus, VerificationStatus: c.VerificationStatus,
		}); err != nil {
			log.Printf("[bootstrap] team candidate submit skipped: %v", err)
		}
	})

	// 第二十步：组装 App 实例。
	app := &App{
		Agent:             agentSvc,
		Server:            sessionMgr,
		DAGHandler:        dagHandler,
		WorkflowEngine:    workflowEngine,
		WorkflowHandler:   workflowHandler,
		BotRoster:         botRoster,
		BotHandler:        botHandler,
		GroupHandler:      groupHandler,
		ProjectChatAPI:    projectChatAPI,
		TicketHandler:     ticketHandler,
		FlowEngine:        flowEngine,
		FlowHandler:       flowHandler,
		GoalManager:       goalManager,
		DirectiveHandler:  directiveHandler,
		AcceptanceControl: acceptCtl,
		Runtime:           rt,
		Postgres:          pgStore,
		Redis:             redisStore,
		ModelFactory:      modelFactory,
		Embedder:          embedder,
		Config:            cfg,
		RoleConfig:        roleCfg,
		DAGScheduler:      dagScheduler,
		Logger:            sessionLogger,
		Plugins:           pluginManager,
		Widgets:           widgetMgr,
		WorkDir:           workDir,
		SkillsDir:         filepath.Join(filepath.Dir(paths.ConfigPath), "skills_learned"),

		SkillConsolidation: func(ctx context.Context) (string, error) {
			return skillCons.Run(ctx, true)
		},

		SkillReforge: func(ctx context.Context, name string) (string, error) {
			return reforgeLearnedSkill(ctx, pgStore.LearnedSkills, skillPool, modelFactory, name)
		},

		MemoryConsolidation: func(ctx context.Context) (string, error) {
			return memCons.Run(ctx, true)
		},

		RoleEvolution: roleEvolutionStore, // 角色自进化准则存储
		RoleRegistry:  roleRegistry,       // 角色注册表（server 演化端点用）

		ExternalAgentList:   func() []tool.ExternalAgentDef { return toolRegistry.ExternalAgentDefs() },
		ExternalAgentReload: reloadExternalAgents,
	}

	// 第二十一步：注册关闭时释放资源的回调，按依赖顺序排列（外层 Close 会逆序调用）。
	// 数据生命周期维护（TODO #18-2 T29）：启动即跑一遍 + 每 24h 重复（陈旧知识归档/
	// 日志与工具输出按保留期清理）；停在知识归档之后（归档走 PG）。
	// onDaily 附加技能库整理（含轻量模型调用，异步、达阈值才跑，失败仅记日志）。
	stopMaintenance := startDataMaintenance(cfg, workDir, pgStore.Knowledge, func() {
		ctx, cancel := context.WithTimeout(context.Background(), skillConsolidateTimeout+30*time.Second)
		defer cancel()
		if _, err := skillCons.Run(ctx, false); err != nil {
			log.Printf("[skill-consolidate] daily run failed (non-fatal): %v", err)
		}
		// 块记忆库整理（2026-10-13）：同上，达阈值才跑，失败仅记日志。
		mctx, mcancel := context.WithTimeout(context.Background(), memoryConsolidateTimeout+30*time.Second)
		defer mcancel()
		if _, err := memCons.Run(mctx, false); err != nil {
			log.Printf("[memory-consolidate] daily run failed (non-fatal): %v", err)
		}
	})
	app.AutoDispatch = autoDispatcher
	app.AttemptStore = autoAttemptStore
	app.SelfClaim = selfClaimSvc
	app.SelfClaimStore = selfClaimStore
	app.SelfClaimSupervisor = selfClaimSup
	app.Promotion = promotionSvc
	app.cleanup = []func() error{
		func() error {
			// 先停全部插件（MCP 子进程/HTTP 连接），再关 DAG 调度器。
			stopCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = pluginManager.StopAll(stopCtx)
			return nil
		},
		func() error { stopMaintenance(); return nil }, // 停数据维护定时器
		func() error {
			if autoDispatchCancel != nil {
				autoDispatchCancel()
			}
			return nil
		}, // 停 C-03 自动调度（goroutine + ctx 取消）
		func() error {
			if selfClaimSup != nil {
				selfClaimSup.Stop()
			}
			if selfClaimCancel != nil {
				selfClaimCancel()
			}
			return nil
		}, // 停 C-06 自认领 Worker
		func() error { connectorSchedCancel(); return nil }, // 停连接器调度器（goroutine + ctx 取消）
		func() error {
			// 先停止 DAG 调度器，避免在数据库关闭后还在调度任务。
			if dagScheduler != nil {
				dagScheduler.Stop()
			}
			return nil
		},
		func() error {
			// 停止工作流引擎（在途调度与生成调用取消、等 goroutine 退出），
			// 先于存储关闭；running 的 run/unit 留在表里，下次启动恢复续跑。
			if workflowEngine != nil {
				workflowEngine.Stop()
			}
			return nil
		},
		func() error {
			// 停止可视化编排引擎（同纪律：running 的 run/node_run 留在表里下次恢复）。
			if flowEngine != nil {
				flowEngine.Stop()
			}
			return nil
		},
		func() error {
			// 停止指令模式调度循环（到期提醒不再扫描；未触发提醒留在表里，重启续跑）。
			if goalManager != nil {
				goalManager.Stop()
			}
			return nil
		},
		func() error { redisStore.Close(); return nil }, // 关闭 Redis 连接
		func() error { pgStore.Close(); return nil },    // 最后关闭 PostgreSQL 连接
		// 会话优雅停机：把 Running 会话标记"因服务重启中断"并落库（历史/事件 + 中断事件），
		// 再取消全部会话上下文。App.Close 逆序执行 cleanup（见上方 Close 实现），本条
		// 位于列表末位故最先执行——必须先于 pgStore.Close 落库。硬崩溃/断电场景由
		// 启动恢复逻辑依据库中遗留的 running 状态兜底标记。
		func() error {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return app.Agent.Shutdown(shutdownCtx)
		},
	}

	return app, nil
}

// connectorToolCaller 把 toolRegistry.Dispatch 适配成 widgets.MCPToolCaller
// （连接器 mcp 型的工具调用通道）：ctx 注入进程主工作目录（与程序化调用同口径），
// 成功取 Result.Output，失败带 Error 明细（调度器记日志后跳过本次）。
type connectorToolCaller struct {
	reg     *tool.Registry
	workDir string
}

// CallTool 实现 widgets.MCPToolCaller。
func (c connectorToolCaller) CallTool(ctx context.Context, name string, args map[string]any) (string, error) {
	res, err := c.reg.Dispatch(tool.WithWorkDir(ctx, c.workDir), name, args)
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", fmt.Errorf("工具 %s 无返回", name)
	}
	if !res.Success {
		return "", fmt.Errorf("%s", res.Error)
	}
	return res.Output, nil
}

// validatePaths 校验启动所需的文件路径。
//
// 必填项 ConfigPath、RolePath、EnvPath 必须非空且文件存在；
// SoulPath 与 SkillPath 可选：若提供则必须存在。
func validatePaths(paths ConfigPaths) error {
	// 遍历必填项，检查路径是否非空且文件可访问。
	for path, name := range map[string]string{
		paths.ConfigPath: "config file",
		paths.RolePath:   "roles file",
		paths.EnvPath:    "env file",
	} {
		// 路径为空时直接返回错误。
		if path == "" {
			return fmt.Errorf("%s path is required", name)
		}
		// 文件不存在或无法访问时返回错误。
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("%s not found: %s", name, path)
		}
	}
	// SoulPath 与 SkillPath 可选：空值时 runtime.New 使用空 Persona，skill 使用 BuiltinPool。
	if paths.SoulPath != "" {
		// 若提供了 soul 文件，则校验其存在性。
		if _, err := os.Stat(paths.SoulPath); err != nil {
			return fmt.Errorf("soul file not found: %s", paths.SoulPath)
		}
	}
	if paths.SkillPath != "" {
		// 若提供了 skills 文件，则校验其存在性。
		if _, err := os.Stat(paths.SkillPath); err != nil {
			return fmt.Errorf("skills file not found: %s", paths.SkillPath)
		}
	}
	return nil
}

// actionEventSinkAdapter 把 store.PGActionEventStore 适配成 tool.ActionEventSink：
// 两个包各自定义同形事件类型（store 是基础设施层，tool 是领域层，避免双向依赖），
// 由 bootstrap 做唯一一处显式转换——转换点集中，缺失字段编译期即可发现。
type actionEventSinkAdapter struct {
	inner *store.PGActionEventStore
}

// Append 实现 tool.ActionEventSink。
func (a actionEventSinkAdapter) Append(ctx context.Context, ev tool.ActionEvent) error {
	if a.inner == nil {
		return nil
	}
	return a.inner.Append(ctx, store.ActionEvent{
		ActionID:         ev.ActionID,
		SessionID:        ev.SessionID,
		LogicalTaskID:    ev.LogicalTaskID,
		ContractRevision: ev.ContractRevision,
		Seq:              ev.Seq,
		Phase:            ev.Phase,
		Tool:             ev.Tool,
		RequestRef:       ev.RequestRef,
		BeforeCheckpoint: ev.BeforeCheckpoint,
		AfterCheckpoint:  ev.AfterCheckpoint,
		MutationRef:      ev.MutationRef,
		ErrorCategory:    ev.ErrorCategory,
		Payload:          ev.Payload,
		CreatedAt:        ev.CreatedAt,
	})
}

// configureSemanticEdit 按模式装配语义编辑 worker（WP4 §8.3）。
//
// 行为：
//   - off     ：不创建 worker 进程（零开销、零行为）；
//   - shadow  ：创建 worker（惰启动），EditFile 额外跑一遍定位并报告偏差；
//   - enforce ：同 shadow，但语义定位失败时 fail closed（不回退字面替换）。
//
// worker 路径解析顺序（桌面安装布局与仓库开发布局不一样，必须两者都成立）：
//  1. config 的 `agent.semantic_worker_path`（显式配置优先）；
//  2. 环境变量 BMA_SEMANTIC_EDIT_WORKER（桌面外壳/启动器注入，指向 runtime\media\semantic-edit）；
//  3. 仓库开发布局 `tools/semantic-edit/worker.mjs`（相对进程 cwd）。
//
// 路径为空/脚本不存在时只告警：enforce 不会静默降级（每次 EditFile 都会返回可诊断
// 错误），shadow 则退化为“无法对拍”而不是伪造成功。
func configureSemanticEdit(reg *tool.Registry, mode, workerPath string) {
	if reg == nil {
		return
	}
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" || m == tool.SemanticEditOff {
		return
	}
	path := resolveSemanticWorkerPath(workerPath)
	if _, err := os.Stat(path); err != nil {
		log.Printf("[bootstrap] harness: semantic_edit_mode=%s 但 worker 不可用（%s）：%v；"+
			"enforce 下 EditFile 将 fail closed，shadow 下仅记日志", m, path, err)
	}
	worker := edit.NewWorker(edit.WorkerConfig{
		Script:  path,
		NodeBin: strings.TrimSpace(os.Getenv("BMA_NODE_EXE")), // 桌面版随包 Node；空=走 PATH 的 node
	})
	reg.SetSemanticEdit(tool.SemanticEditConfig{Mode: m, Worker: worker})
	log.Printf("[bootstrap] harness: semantic_edit_mode=%s worker=%s", m, path)
}

// resolveSemanticWorkerPath 按“配置 → 环境变量（桌面注入）→ 仓库开发布局”解析 worker 路径。
func resolveSemanticWorkerPath(configured string) string {
	if p := strings.TrimSpace(configured); p != "" {
		return p
	}
	if p := strings.TrimSpace(os.Getenv("BMA_SEMANTIC_EDIT_WORKER")); p != "" {
		return p
	}
	return filepath.Join("tools", "semantic-edit", "worker.mjs")
}

// shortHashForLog 日志里只留 hash 前 12 位（可对照、不刷屏）。
func shortHashForLog(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

// botOwner 单租户部署下的默认 owner。与 server.memoryOwner 同一口径（空串），
// 多租户接入时改成从鉴权主体取，届时这里与 memoryOwner 要一起改。
const botOwner = ""

// ensureSchemas 确保业务所需的数据库 schema 与向量维度正确。
//
// 参数：
//   - ctx: 数据库操作的上下文。
//   - pgStore: PostgreSQL 存储对象，提供底层 *sql.DB。
//   - expectedDim: 配置中声明的嵌入向量维度。
func ensureSchemas(ctx context.Context, pgStore *store.PostgresStore, expectedDim int) error {
	// 依次确保各业务表/扩展已创建。
	for name, fn := range map[string]func(context.Context, *sql.DB) error{
		"session_history":        store.EnsureSessionHistorySchema,
		"session_events":         store.EnsureSessionEventsSchema,
		"agent_events":           store.EnsureAgentEventsSchema,
		"agent_messages":         store.EnsureAgentMessagesSchema,
		"agent_compress_states":  store.EnsureCompressStateSchema,
		"session_logs":           store.EnsureSessionLogsSchema,
		"dag":                    store.EnsureDAGSchema,
		"memory":                 store.EnsureInitialMemorySchema,
		"agent_tree":             store.EnsureAgentTreeSchema,
		"model_registry":         store.EnsureModelRegistrySchema,
		"learned_skills":         store.EnsureLearnedSkillsSchema,
		"mailbox_messages":       store.EnsureMailboxSchema,
		"session_boards":         store.EnsureBoardSchema,
		"session_decisions":      store.EnsureSessionDecisionsSchema,
		"role_evolution_prompts": store.EnsureRoleEvolutionSchema,
		"workflow":               store.EnsureWorkflowSchema,
		"logical_tasks":          store.EnsureLogicalTaskSchema,       // Harness 根治 WP1/WP2（2026-11-18）三表
		"acceptance_controls":    store.EnsureAcceptanceControlSchema, // WP0（2026-11-24）控制记录 + 运行事件两表
		"module_contracts":       store.EnsureModuleContractSchema,    // WP2（2026-11-24）契约 + 事件 + 问题三表
		"bots":                   store.EnsureBotsSchema,              // Bot 模式（migration 023）名册
		"tickets":                store.EnsureTicketSchema,            // Bot 模式（migration 024）工单三表
		"bot_groups":             store.EnsureBotGroupSchema,          // Bot 模式（migration 025）群两表
		"worker_dirs":            store.EnsureWorkerDirsSchema,        // SuperAgent S1（migration 030）Worker 目录专用区
		"outbox":                 store.EnsureOutboxSchema,            // Bot 模式（migration 029）群回执发件箱
	} {
		if err := fn(ctx, pgStore.DB()); err != nil {
			return fmt.Errorf("ensure %s schema: %w", name, err)
		}
	}
	// 校验数据库中的 embedding 维度与配置一致。
	if err := store.ValidateEmbeddingDimension(ctx, pgStore.DB(), expectedDim); err != nil {
		return fmt.Errorf("validate embedding dimension: %w", err)
	}
	return nil
}

// closeStores 按 Redis -> PostgreSQL 的顺序关闭存储连接。
// 在 Build 中途出错时用于快速释放已分配资源。
func closeStores(pg *store.PostgresStore, redis *store.RedisStore) {
	redis.Close()
	pg.Close()
}

// reactModelFactory 将 model.ModelFactory 适配为子 Agent 调度器期望的
// 更窄的模型提供者工厂接口。
type reactModelFactory struct {
	inner *model.ModelFactory
}

// GetBladesProvider 委托给内部 ModelFactory 获取指定角色的模型提供者。
//
// 参数：
//   - ctx: 请求上下文。
//   - roleID: 角色标识。
//
// 返回：该角色对应的 agent.ModelProvider，或获取过程中的错误。
func (f *reactModelFactory) GetBladesProvider(ctx context.Context, roleID string) (agent.ModelProvider, error) {
	return f.inner.GetBladesProvider(ctx, roleID)
}

// 以下方法转发实例级覆盖/备胎链能力（Dispatcher 用接口断言发现）。
// 缺任何一个都会让生产路径静默退回 GetBladesProvider：set_agent_model 不生效、
// Worker 主模型故障不降级（2026-12-19 端到端实测踩中）。
func (f *reactModelFactory) GetBladesProviderForAgent(ctx context.Context, roleID, agentID string) (agent.ModelProvider, error) {
	return f.inner.GetBladesProviderForAgent(ctx, roleID, agentID)
}

func (f *reactModelFactory) ClearAgentModel(agentID string) {
	f.inner.ClearAgentModel(agentID)
}

func (f *reactModelFactory) SetAgentModel(ctx context.Context, agentID, roleID, modelID, thinking string) (types.AgentModelConfig, error) {
	return f.inner.SetAgentModel(ctx, agentID, roleID, modelID, thinking)
}

func (f *reactModelFactory) GetBladesProviderForAgentWithFallback(
	ctx context.Context, roleID, agentID string,
	observe func(roleID, from, to, errorKind, errText string),
) (agent.ModelProvider, error) {
	return f.inner.GetBladesProviderForAgentWithFallback(ctx, roleID, agentID, observe)
}

// newIntentArbiter 构造 TODO #39 L2 意图仲裁器：轻量模型对灰区输入四分类
// （none/resume/control/diagnose + confidence）。
// 超时/调用失败/解析失败/低置信一律返回错误 → 上层按 IntentNone 直通（宁漏判不误判：
// 漏判退回无补全的旧行为，误判是 2026-08-11 事故）。
func newIntentArbiter(f *model.ModelFactory) agent.IntentArbiter {
	if f == nil {
		return nil
	}
	return func(ctx context.Context, text string) (agent.IntentKind, error) {
		prompt := "你是用户输入意图分类器。判断输入属于哪一类：\n" +
			"- none: 普通任务/功能描述/一般疑问，不涉及会话控制\n" +
			"- resume: 继续/续跑被中断或失败的任务\n" +
			"- control: 停止/取消/暂停当前任务\n" +
			"- diagnose: 询问失败原因/要求诊断分析\n" +
			"只输出 JSON：{\"intent\": \"none|resume|control|diagnose\", \"confidence\": 0.0-1.0}\n" +
			"输入: " + text
		out, err := f.CallLightweightWithRetry(ctx, prompt)
		if err != nil {
			return agent.IntentNone, err
		}
		var r struct {
			Intent     string  `json:"intent"`
			Confidence float64 `json:"confidence"`
		}
		if err := parseStrictJSON(out, &r); err != nil {
			return agent.IntentNone, fmt.Errorf("parse arbiter json: %w", err)
		}
		// 低置信不入流：0.6 阈值以下按无意图处理（防弱信号噪声带偏）。
		if r.Confidence < 0.6 {
			return agent.IntentNone, fmt.Errorf("low confidence %.2f", r.Confidence)
		}
		switch r.Intent {
		case "resume":
			return agent.IntentResume, nil
		case "control":
			return agent.IntentControl, nil
		case "diagnose":
			return agent.IntentDiagnose, nil
		default:
			return agent.IntentNone, nil
		}
	}
}

// parseStrictJSON 剥 markdown 围栏后严格解析 JSON（模型可能包 ```json 代码块）。
func parseStrictJSON(s string, v any) error {
	s = strings.TrimSpace(s)
	if idx := strings.Index(s, "```"); idx != -1 {
		s = s[idx+3:]
		if end := strings.Index(s, "```"); end != -1 {
			s = s[:end]
		}
	}
	s = strings.TrimPrefix(strings.TrimSpace(s), "json")
	return json.Unmarshal([]byte(strings.TrimSpace(s)), v)
}

// strFromMeta 取知识记录 meta 中的字符串字段（TODO #17 T24 档案快照转换用）。
func strFromMeta(meta map[string]any, key string) string {
	s, _ := meta[key].(string)
	return s
}

// strSliceFromMeta 取 meta 中的字符串数组字段（JSONB 反序列化为 []any，逐项断言）。
func strSliceFromMeta(meta map[string]any, key string) []string {
	raw, ok := meta[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// newEventSummarizer 构造一个 memory.EventSummarizer，把近期事件列表交给轻量模型压成短摘要。
// 失败时返回错误，由 Pipeline 降级为直接 join 原始事件，主流程不受影响。
func newEventSummarizer(f *model.ModelFactory) memory.EventSummarizer {
	if f == nil {
		return nil
	}
	return func(ctx context.Context, events []string) (string, error) {
		// 拼装提示词：要求保留时间顺序与关键事实，丢弃冗余 I/O 细节。
		prompt := "将以下 ReAct Agent 近期事件按时间顺序压成 200 字以内的紧凑摘要，" +
			"保留：调用过哪些工具（工具名+关键参数）、关键产出文件路径、子 Agent 摘要要点。" +
			"丢弃：冗长输出、重复读文件、空响应 nudge。直接输出摘要，不要解释：\n" +
			strings.Join(events, "\n")
		return f.CallLightweightWithRetry(ctx, prompt)
	}
}

// newHistorySummarizer 构造一个 memory.HistorySummarizer，供层级压缩（压缩金字塔）使用：
// merge=false 把新滑出保留段的中段历史压成结构化压缩包；merge=true 把若干旧压缩包
// 合并为一个更粗的包。摘要只保留执行状态（2026-10-24 P1，计划 §5.2）：
// 【执行状态】【产物】【失败与未验证】【文件要点】——
// 用户决策不再由摘要器生成（旧版【已定决策】节会从工具记录里反推出不存在的新目标），
// 权威来源是 session_decisions 指令账本。
// 【文件要点】节保留的原因：压缩丢已读文件内容导致领域 Agent 失忆、反复重读同一文件
// （实测单领域 Agent 两小时 ReadFile 610 次 + SearchInFiles 351 次）。
// 压缩前自盘提醒（TODO #21②，KC v0.41.0 同款）：提示先自盘状态再出包，摘要质量前置增益。
// 看板/台账注入段在压缩视图之外常驻（wrapMetaMemory 尾部注入，压缩不触碰），
// 随摘要天然保留（KC v0.41.0 同款语义，核实项）。
// 失败时返回错误，由 Pipeline 降级为截断式压缩，主流程不受影响。
func newHistorySummarizer(f *model.ModelFactory) memory.HistorySummarizer {
	if f == nil {
		return nil
	}
	return func(ctx context.Context, text string, merge bool) (string, error) {
		return f.CallLightweightWithRetry(ctx, historySummarizerPrompt(text, merge))
	}
}

// 压缩摘要四节结构（2026-10-24 P1，计划 §5.2）：
// 摘要器**不再拥有决策权**——旧版本要求生成【已定决策】"已拍板的结论与用户明确要求"，
// 模型于是从工具记录里反推出"用户要求压缩历史"这类从未存在的目标，写进摘要后每轮
// 全文注入（§2.7 事故形态）。用户决策的唯一权威是 session_decisions（每轮固定注入、
// 不参与压缩）；摘要只负责"执行状态"这类会自然过期的事实。
const (
	summaryStructure = "四节结构：" +
		"【执行状态】已完成的动作、未完成事项、当前阻塞；" +
		"【产物】产出文件路径与用途（有 task_id/hash 就一并保留）；" +
		"【失败与未验证】真实报错原文、尚未证明的假设；" +
		"【文件要点】已读文件的关键事实：路径 + 行号区间 + 函数签名/常量值/结论（此节必须保留，防压缩后失忆重读）。"
	summaryRules = "纪律：只记录发生过的事实，不得发明用户目标/用户决策/验收口径" +
		"（用户决策由服务端指令账本另行权威注入，此处写进去会被当成新指令）。"
	summaryPreamble = "先自盘状态（已完成/未完成/阻塞），然后输出压缩包。"
)

// historySummarizerPrompt 构造压缩包生成提示词（单测可断言"不产生决策"的契约）。
// merge=true 时额外携带当前否决轴：合并旧包不得复活已被用户否决的方案。
func historySummarizerPrompt(text string, merge bool) string {
	var prompt string
	if merge {
		prompt = summaryPreamble + "以下是一个 Agent 会话的若干历史压缩包（按时间从旧到新）。把它们合并为一个压缩包，" +
			"500 字以内，保持" + summaryStructure + summaryRules +
			"保留仍然有效的文件路径与文件要点；已在【已否决】里列出的方案不得写成现行有效结论；" +
			"丢弃已完成的临时步骤。直接输出压缩包，不要解释：\n" + text
	} else {
		prompt = summaryPreamble + "将以下 Agent 对话中段历史压成一个压缩包，500 字以内，" + summaryStructure +
			summaryRules + "直接输出压缩包，不要解释：\n" + text
	}
	return prompt
}

// registryStartupWarnings 检查注册表绑定引用的模型条目是否存在，
// 缺失的返回警告列表（运行期 resolveConfig 对这些绑定 fail-open 回落角色配置）。
// scheduleTaskSummary 生成 schedule_task 工具的人类可读结果摘要。
func scheduleTaskSummary(verb, id string, spec tool.ScheduleTaskSpec, nextFire time.Time) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s: id=%s 名称=%q 状态=%s", verb, id, spec.Name, map[bool]string{true: "启用", false: "停用"}[spec.Enabled])
	if spec.Cron == "" {
		sb.WriteString(" 调度=仅手动触发")
	} else {
		fmt.Fprintf(&sb, " 调度=%s", spec.Cron)
	}
	if !nextFire.IsZero() {
		fmt.Fprintf(&sb, " 下次触发=%s", nextFire.Format("2006-01-02 15:04"))
	}
	sb.WriteString("。用户可在「定时任务」页面查看/暂停/删除/手动触发。")
	return sb.String()
}

// importLegacyModelsRegistry 把旧 config/models.json 一次性导入数据库（2026-12-20）。
//
// 触发条件（三者同时满足）：
//   - model_registry_meta 里没有 legacy_imported 标记；
//   - model_entries + model_role_bindings 为空（老库升级后第一次启动）；
//   - 旧文件存在且能解析。
//
// 导入成功才打标；解析/写入失败不打标，下次启动重试。若导入前数据库已有数据
// （例如上次导入后用户又通过模型页新增），只补标记，绝不覆盖。
func importLegacyModelsRegistry(ctx context.Context, backend *store.ModelRegistryStore, legacyPath string) {
	if backend == nil {
		return
	}
	imported, err := backend.LegacyImported()
	if err != nil {
		log.Printf("[bootstrap] [WARN] 读取模型注册表迁移标记失败（继续尝试导入）: %v", err)
	}
	if imported {
		if _, statErr := os.Stat(legacyPath); statErr == nil {
			log.Printf("[bootstrap] 模型注册表已迁移到数据库，%s 不再读写（修改请用模型配置页）", legacyPath)
		}
		return
	}
	count, err := backend.Count()
	if err != nil {
		log.Printf("[bootstrap] [WARN] 统计数据库模型注册表失败（跳过 models.json 导入）: %v", err)
		return
	}
	if count > 0 {
		if err := backend.MarkLegacyImported("existing-database"); err != nil {
			log.Printf("[bootstrap] [WARN] 写入模型注册表迁移标记失败: %v", err)
		}
		return
	}
	legacy, err := pkgconfig.LoadModelsRegistry(legacyPath)
	if err != nil {
		// 文件损坏不阻断启动，也不打标：用户可能还想手工修好它再迁。
		log.Printf("[bootstrap] [WARN] 旧模型注册表 %s 解析失败（不导入，模型页仍可用）: %v", legacyPath, err)
		return
	}
	if legacy != nil && (len(legacy.Models) > 0 || len(legacy.RoleBindings) > 0) {
		if err := backend.Save(legacy); err != nil {
			log.Printf("[bootstrap] [WARN] 旧模型注册表导入数据库失败（下次启动重试）: %v", err)
			return
		}
		log.Printf("[bootstrap] 旧模型注册表已迁移到数据库：%d 个模型、%d 个角色绑定（%s 保留为历史备份，不再读写）",
			len(legacy.Models), len(legacy.RoleBindings), legacyPath)
	} else {
		log.Printf("[bootstrap] 旧模型注册表为空，跳过导入（后续模型配置直接落库）")
	}
	if err := backend.MarkLegacyImported(legacyPath); err != nil {
		log.Printf("[bootstrap] [WARN] 写入模型注册表迁移标记失败（下次启动可能重新检查）: %v", err)
	}
}

func registryStartupWarnings(reg *pkgconfig.RegistryStore) []string {
	var warns []string
	for roleID, b := range reg.Bindings() {
		if _, ok := reg.ModelByID(b.ModelID); !ok {
			warns = append(warns, fmt.Sprintf("%s (model %q 不存在)", roleID, b.ModelID))
		}
	}
	return warns
}

// blockMemorySaver 将 store.PostgresStore 适配为子 Agent 调度器期望的
// 块记忆写入接口（subagent.BlockMemorySaver）：
// 先用 PostgresStore.Embed 为记录内容生成向量，再委托 SaveKnowledge 落库，
// 保证写入的块记忆带有效 embedding（global_knowledge.embedding 为 VECTOR(N) 列，
// 空向量无法插入），可被后续 SearchBlockMemoryByGoal 语义召回命中。
type blockMemorySaver struct {
	pg *store.PostgresStore
}

// Save 实现 subagent.BlockMemorySaver 接口。
//
// 参数：
//   - ctx: 请求上下文。
//   - rec: 待写入的块记忆记录（Content/Meta/KnowledgeType 已由调用方填充）。
//
// 返回：向量化或落库过程中的错误。
func (s *blockMemorySaver) Save(ctx context.Context, rec *types.KnowledgeRecord) error {
	// 生成与检索侧同源的查询向量（Embed 内部走同一 embedder / PseudoEmbed 回退）。
	emb, err := s.pg.Embed(ctx, rec.Content)
	if err != nil {
		return fmt.Errorf("embed block memory: %w", err)
	}
	rec.Embedding = emb
	// 写入侧近邻去重（D 治理，2026-09-16）：同一结论跨会话反复沉淀时只更新既有记录，
	// 不新增行（此前块记忆零去重，同事实随每个子 Agent 完成重复落库）。
	// 作用域 = 同 task_domain 的未归档块记忆；距离阈值 0.15（相似度 >= 0.85，同一事实的改写）。
	// 查询失败放行照常插入（best-effort，不阻塞沉淀）。
	if rec.KnowledgeType == enums.KnowledgeTypeBlockMemory {
		domain, _ := rec.Meta["task_domain"].(string)
		if dup, err := s.pg.Knowledge.FindSimilarBlockMemory(ctx, emb, domain, blockMemoryDedupDistance); err != nil {
			log.Printf("[block-memory] dedup lookup failed (non-fatal): %v", err)
		} else if dup != nil {
			if err := s.pg.Knowledge.UpdateContentEmbedding(ctx, dup.ID, rec.Content, emb); err != nil {
				return fmt.Errorf("update duplicate block memory: %w", err)
			}
			log.Printf("[block-memory] near-duplicate merged: id=%d domain=%q", dup.ID, domain)
			return nil
		}
	}
	// 复用既有 SaveKnowledge（委托 KnowledgeStore.Save），不新增存储路径。
	return s.pg.SaveKnowledge(ctx, rec)
}

// blockMemoryDedupDistance 块记忆写入去重的 cosine 距离阈值（对应相似度 >= 0.85）：
// 同域内相似度高于此值视为"同一事实的再次沉淀"，更新既有记录而非新增行。
const blockMemoryDedupDistance = 0.15

// mailboxMessageToRow 把 mailbox.Message 转为 store 行（分层纪律：store 不 import mailbox）。
// session_id 从收件人 ID 派生（MetaAgent agentID==sessionID；子 Agent "session/…" 取首段）。
func mailboxMessageToRow(msg *mailbox.Message) store.MailboxMessage {
	return store.MailboxMessage{
		ID:        msg.ID,
		SessionID: sessionIDOfAgentID(msg.To),
		FromAgent: msg.From,
		ToAgent:   msg.To,
		Type:      string(msg.Type),
		Subject:   msg.Subject,
		Body:      msg.Body,
		Payload:   store.MailboxPayloadToJSON(msg.Payload),
		Priority:  msg.Priority,
		ReplyTo:   msg.ReplyTo,
		ThreadID:  msg.ThreadID,
		CreatedAt: msg.CreatedAt,
	}
}

// sessionIDOfAgentID 取 agentID 的会话前缀（"sess/domain-1" → "sess"）。
func sessionIDOfAgentID(agentID string) string {
	if i := strings.IndexByte(agentID, '/'); i > 0 {
		return agentID[:i]
	}
	return agentID
}

// boardStoreAdapter 把 store.BoardStore（[]byte 出入参）适配为 board.Store
// （Snapshot 出入参）——分层纪律：store 不 import board，JSON 编解码在此收口。
type boardStoreAdapter struct {
	st *store.BoardStore
}

func (a boardStoreAdapter) LoadBoard(topicID string) (board.Snapshot, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	goal, raw, found, err := a.st.LoadBoard(ctx, topicID)
	if err != nil || !found {
		return board.Snapshot{}, found, err
	}
	var snap board.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return board.Snapshot{}, false, fmt.Errorf("decode board snapshot %s: %w", topicID, err)
	}
	if snap.Goal == "" {
		snap.Goal = goal
	}
	return snap, true, nil
}

func (a boardStoreAdapter) SaveBoard(snap board.Snapshot) error {
	raw, err := json.Marshal(snap)
	if err != nil {
		return fmt.Errorf("encode board snapshot %s: %w", snap.TopicID, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return a.st.SaveBoard(ctx, snap.TopicID, snap.Goal, raw)
}
