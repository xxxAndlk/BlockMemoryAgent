package bootstrap

import (
	"github.com/gin-gonic/gin" // Gin Web 框架

	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/server"
)

// NewDefaultRouter 从已装配的 App 构造生产环境 Gin 路由引擎。
// 它把鉴权中间件挂到 /api 分组上，并将所有 API 路由注册到 *gin.Engine。
//
// 参数：
//   - app: 经过 bootstrap.Build 装配完成的应用上下文，包含配置、session manager、runtime 等依赖。
//
// 返回：注册完全部路由的 *gin.Engine，可直接交给 http.Server 使用（gin.Engine 实现 http.Handler）。
func NewDefaultRouter(app *App) *gin.Engine {
	// 取出配置对象，供后续判断认证是否开启。
	cfg := app.Config

	// 生产模式：关闭 Gin 的调试日志与默认路由打印。
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.HandleMethodNotAllowed = true // 未匹配方法返回 405（对齐原 mux 行为）
	// 子 Agent 实例 ID 形如 "session-1/domain-2"（含 "/"），前端经 encodeURIComponent 转义为
	// %2F 放进单段路径参数。gin 默认按解码后的 URL.Path 匹配，%2F 会被当成路径分隔符 →
	// /agents/:aid/* 全 404（编排页对子 Agent 不可用）。开启 RawPath 匹配 + 参数解码，
	// 使 :aid 收得回完整实例 ID（回归护栏：server/routes_agentparam_test.go）。
	router.UseRawPath = true
	router.UnescapePathValues = true

	// authToken 在认证关闭时为空字符串，开启时取自配置；由 GinAuthMiddleware 负责判断是否放行。
	authToken := ""
	if cfg.HTTP.AuthEnabled {
		authToken = cfg.HTTP.AuthToken
	}
	// 公开端点直接注册在无鉴权组（/api/health），因此鉴权中间件无需路径白名单。
	auth := server.GinAuthMiddleware(authToken, nil)

	// sessionMgr 复用 App 中的 SessionManager，负责所有 /api/sessions/* 端点。
	sessionMgr := app.Server

	// 构造通用 APIHandler 并注入业务依赖。
	apiHandler := apiHandlerOf(app)
	apiHandler.SetPluginManager(app.Plugins) // 插件管理器（热插拔插件管理 API）
	apiHandler.SetWidgetManager(app.Widgets) // 界面部件管理器（widgets/ 目录包管理 API）

	// /api 分组：全部业务端点统一经 Bearer Token 鉴权。
	api := router.Group("/api", auth)

	// 健康检查：公开访问（k8s 探针），注册在鉴权分组之外。
	router.GET("/api/health", apiHandler.HealthHandler)

	// 会话端点全集：生产、TUI 本地服务与测试共用同一注册函数。
	server.RegisterSessionRoutes(api, sessionMgr)
	// 会话导出（TODO #18-2 T29）：handler 在 APIHandler（需要 pgStore/工作目录解析），
	// 不进 RegisterSessionRoutes——TUI 本地服务无存储依赖，导出属 Web/备份诉求。
	api.GET("/sessions/:id/export", apiHandler.SessionExportHandler)

	// 注册全局/系统级端点。
	api.GET("/metrics", apiHandler.MetricsHandler)            // 指标聚合（Prometheus 格式）
	api.GET("/status", apiHandler.StatusHandler)              // 服务状态
	api.GET("/soul", apiHandler.SoulHandler)                  // 当前人格正文（设计图 Q 屏）
	api.POST("/soul/reload", apiHandler.SoulReloadHandler)    // 从磁盘热重载 config/soul.md
	api.GET("/metrics/timeline", apiHandler.TimelineHandler)  // 指标时间线
	api.GET("/activity", apiHandler.ActivityHandler)          // 活动日志
	api.GET("/overview", apiHandler.OverviewHandler)          // 首页概览（2026-12-21，设计图 I 屏：会话/任务/Token/通过率）
	api.GET("/capabilities", apiHandler.CapabilitiesHandler)  // 装机能力自检（TODO #18-1 T28，settings 能力面板数据源）
	api.GET("/export/memory", apiHandler.MemoryExportHandler) // 记忆库导出 zip（TODO #18-2 T29：知识/画像/技能包）

	// DAG 相关端点：调度器未启用时各 handler 自行返回 503。
	app.DAGHandler.RegisterRoutes(api)

	// 工作流量产端点（2026-10-16）：引擎未接线时各 handler 自行返回 503。
	if app.WorkflowHandler != nil {
		app.WorkflowHandler.RegisterRoutes(api)
	}

	// 可视化编排端点（2026-10-18）：引擎未接线时各 handler 自行返回 503。
	if app.FlowHandler != nil {
		app.FlowHandler.RegisterRoutes(api)
	}

	// Bot 名册端点（2026-12-01）：名册未接线时各 handler 自行返回 503。
	if app.BotHandler != nil {
		app.BotHandler.RegisterRoutes(api)
	}

	// 群端点（2026-12-02）：群=项目边界，Router 只能派群成员。
	if app.GroupHandler != nil {
		app.GroupHandler.RegisterRoutes(api)
	}

	// 项目群自治：群消息流读取与用户直接在群里发言（@ 规则同 Bot）。
	if app.ProjectChatAPI != nil {
		app.ProjectChatAPI.RegisterProjectChatRoutes(api)
	}

	// 工单只读端点（2026-12-04，批次 C1）：群页工单卡与工单详情页的数据源。
	if app.TicketHandler != nil {
		app.TicketHandler.RegisterRoutes(api)
	}

	// 会话指令模式端点（2026-10-18）：GET/PUT /sessions/:id/directive（goal/loop）。
	if app.DirectiveHandler != nil {
		app.DirectiveHandler.RegisterRoutes(api)
	}

	// 其他业务端点。
	api.POST("/snapshot", apiHandler.SnapshotHandler)            // 快照管理
	api.POST("/memory/search", apiHandler.MemorySearchHandler)   // 记忆检索
	api.GET("/memory/levels", apiHandler.MemoryLevelsHandler)    // 记忆层级
	api.GET("/memory/eval", apiHandler.MemoryEvalHandler)        // 记忆评估
	api.GET("/skills", apiHandler.SkillsHandler)                 // Skill 列表
	api.GET("/files", apiHandler.FilesHandler)                   // 文件列表
	api.GET("/files/content", apiHandler.FileContentHandler)     // 文件内容读取
	api.PUT("/files/content", apiHandler.SaveFileContentHandler) // 在线编辑保存（TODO #26 G，限会话工作区）
	api.GET("/files/raw", apiHandler.FileRawHandler)             // 文件原始字节（图片内联/下载，限工作区）
	api.GET("/files/reveal", apiHandler.FileRevealHandler)       // 在文件夹中显示（TODO #26 C，explorer/open -R/xdg-open，限工作区）
	api.GET("/editors", apiHandler.EditorsHandler)               // 已安装编辑器扫码（TODO #26 F，60s 缓存）
	api.POST("/editors/open", apiHandler.EditorOpenHandler)      // 编辑器/系统默认打开（限工作区/WriteFile 产物路径）
	api.GET("/fs/browse", apiHandler.BrowseFSHandler)            // 目录浏览（前端工作目录选择器）
	api.GET("/fs/tree", apiHandler.FSTreeHandler)                // 会话工作区目录树（TODO #26 E，depth/节点数双上限+黑名单）
	api.POST("/fs/pick-dir", apiHandler.PickDirHandler)          // 系统原生目录选择框（服务端主机）
	api.GET("/profile", apiHandler.ProfileHandler)               // 用户画像查看（TODO #28）
	api.PUT("/profile", apiHandler.SaveProfileHandler)           // 用户画像编辑
	// 长期记忆条目管理（2026-10-24 撤回与污染修复 §9.1）：只改状态、不物理删历史。
	api.GET("/memory/items", apiHandler.ListMemoryItemsHandler)                      // 有效/候选/隔离/替换/撤回条目
	api.GET("/memory/items/:id", apiHandler.GetMemoryItemHandler)                    // 单条详情
	api.GET("/memory/items/:id/events", apiHandler.ListMemoryItemEventsHandler)      // 事件时间线（只追加审计）
	api.POST("/memory/items/:id/retract", apiHandler.RetractMemoryItemHandler)       // 撤回
	api.POST("/memory/items/:id/quarantine", apiHandler.QuarantineMemoryItemHandler) // 隔离（立即不注入）
	api.POST("/memory/items/:id/restore", apiHandler.RestoreMemoryItemHandler)       // 恢复（针对具体条目）
	api.POST("/memory/items/:id/verify", apiHandler.VerifyMemoryCandidateHandler)    // C-05 候选验证（verified，不激活）
	api.POST("/memory/items/:id/promote", apiHandler.PromoteMemoryCandidateHandler)  // C-05 受控晋升（enforce + 人工）
	api.POST("/memory/items/:id/rollback", apiHandler.RollbackMemoryItemHandler)     // C-05 回滚（撤回问题版本+恢复历史版本）
	api.GET("/memory/items/:id/exposure", apiHandler.ExposureMemoryItemHandler)      // C-05 曝光/结果反馈聚合
	api.GET("/team/attempts", apiHandler.ListTeamAttemptsHandler)                    // C-03 自动派发 attempt 列表
	api.POST("/team/reconcile", apiHandler.ReconcileTeamHandler)                     // C-03 手动触发确定性调度
	api.POST("/team/approve", apiHandler.ApproveTeamPlanHandler)                     // C-03 人工批准当前计划版本
	api.POST("/team/self-claim/plan", apiHandler.SelfClaimPlanHandler)               // C-06 冻结自认领计划
	api.GET("/team/self-claim/tasks", apiHandler.SelfClaimTasksHandler)              // C-06 任务投影
	api.POST("/team/self-claim/run", apiHandler.SelfClaimRunHandler)                 // C-06 手动触发认领扫描
	api.GET("/project/preferences", apiHandler.ProjectPreferencesHandler)            // 项目偏好查看（2026-09-02 设计 §5）
	api.PUT("/project/preferences", apiHandler.SaveProjectPreferencesHandler)        // 项目偏好编辑
	api.GET("/project/tester-config", apiHandler.TesterConfigHandler)                // 测试助手验收开关查看（工作目录级）
	api.PUT("/project/tester-config", apiHandler.SaveTesterConfigHandler)            // 测试助手验收开关编辑

	// 自进化技能库 + 进化日志（2026-09-02 设计 §8）。
	api.GET("/skills/learned", apiHandler.ListLearnedSkillsHandler)                  // 技能库列表（含禁用）
	api.GET("/skills/learned/:name", apiHandler.GetLearnedSkillHandler)              // 技能详情 + 文件全文
	api.PUT("/skills/learned/:name", apiHandler.SaveLearnedSkillHandler)             // 手动编辑（重写文件+向量）
	api.DELETE("/skills/learned/:name", apiHandler.DeleteLearnedSkillHandler)        // 手动删除（PG 行 + 文件 + 退池）
	api.POST("/skills/learned/:name/enable", apiHandler.EnableLearnedSkillHandler)   // 启用
	api.POST("/skills/learned/:name/disable", apiHandler.DisableLearnedSkillHandler) // 禁用
	api.POST("/skills/learned/:name/reforge", apiHandler.ReforgeLearnedSkillHandler) // 重铸（decision 模型按契约重写正文）
	api.POST("/skills/consolidate", apiHandler.ConsolidateSkillsHandler)             // 技能库整理（合并/归档，忽略每日阈值）
	api.POST("/memory/consolidate", apiHandler.ConsolidateMemoryHandler)             // 块记忆库整理（近重复合并/零访问归档，忽略每日阈值）
	api.GET("/evolution/log", apiHandler.EvolutionLogHandler)                        // 进化审计流水

	// 角色自进化准则（每个角色一条 ≤300 字行为修正准则；存储装配前未接线时端点 503）。
	api.GET("/roles/evolution-prompts", apiHandler.ListRoleEvolutionPromptsHandler)   // 角色自进化准则列表
	api.PUT("/roles/:id/evolution-prompt", apiHandler.SaveRoleEvolutionPromptHandler) // 角色自进化准则编辑（≤300字）

	// 插件管理 API（设计文档 §5）。
	api.GET("/plugins", apiHandler.ListPluginsHandler)                // 插件列表
	api.GET("/plugins/:id", apiHandler.GetPluginHandler)              // 插件详情
	api.POST("/plugins/:id/enable", apiHandler.EnablePluginHandler)   // 热启用
	api.POST("/plugins/:id/disable", apiHandler.DisablePluginHandler) // 热停用
	api.POST("/plugins/reload", apiHandler.ReloadPluginsHandler)      // 重读配置 + 重扫 plugins.d/
	api.GET("/plugins/docker", apiHandler.DockerPluginsHandler)       // docker 依赖自检（镜像/容器状态）
	api.POST("/plugins/docker/start", apiHandler.StartDockerHandler)  // 拉起 Docker 引擎（插件降级后用户手动重试）
	api.POST("/plugins/cleanup", apiHandler.CleanupPluginsHandler)    // 清理 docker 残留（?all=true 含运行中 keeper）

	// 外部 Agent 注册表（config/external_agents.yaml）：清单 + 热重载。
	// 处理器与 SetExternalAgentProvider 早就接好，但路由此前漏注册——请求会落到 SPA
	// 静态回退返回 index.html，前端报 "Unexpected token '<' ... is not valid JSON"。
	api.GET("/external-agents", apiHandler.ListExternalAgentsHandler)           // 注册表清单（含 disabled，附安装状态）
	api.POST("/external-agents/reload", apiHandler.ReloadExternalAgentsHandler) // 重读 yaml 并热更新工具定义

	// 界面部件（Widget）管理 API：目录包热载 + 卡片文件服务 + 瞬时数据推送 + 错误回报。
	// 静态段 reload/push/report 与 :id 同层注册（与 plugins 段同款，gin 静态优先）。
	api.GET("/widgets", apiHandler.ListWidgetsHandler)                             // 部件列表
	api.GET("/widgets/:id", apiHandler.GetWidgetHandler)                           // 部件详情（Info JSON；webhook 附顶层 hook_url）
	api.POST("/widgets", apiHandler.CreateWidgetHandler)                           // 新建部件（含连接器；webhook 响应带 token + hook_url）
	api.PUT("/widgets/:id/connector", apiHandler.UpdateWidgetConnectorHandler)     // 更新连接器段（可 regen_token 再生 token）
	api.POST("/widgets/:id/poll", apiHandler.PollWidgetHandler)                    // 连接器立即执行一次（api/mcp），同步返回结果
	api.POST("/widgets/:id/enable", apiHandler.EnableWidgetHandler)                // 热启用
	api.POST("/widgets/:id/disable", apiHandler.DisableWidgetHandler)              // 热停用
	api.POST("/widgets/reload", apiHandler.ReloadWidgetsHandler)                   // 重扫 widgets/ 目录
	api.GET("/widgets/:id/files/*path", apiHandler.HandleWidgetFile)               // 部件文件服务（iframe 渲染源；拒发 widget.json 与隐藏文件）
	api.POST("/widgets/push", apiHandler.PushWidgetHandler)                        // 瞬时数据推送（bridge 等进程插件）
	api.POST("/widgets/report", apiHandler.ReportWidgetHandler)                    // 部件渲染错误回报
	api.POST("/widgets/action", apiHandler.WidgetActionHandler)                    // 部件上行操作（卡片内用户交互）
	api.DELETE("/widgets/:id", apiHandler.DeleteWidgetHandler)                     // 软删（目录移入回收站）
	api.GET("/widgets/trash", apiHandler.ListWidgetTrashHandler)                   // 回收站条目列表
	api.POST("/widgets/trash/:name/restore", apiHandler.RestoreWidgetTrashHandler) // 恢复回收站条目

	// webhook 回调端点（2026-10-17 连接器）：注册在无鉴权组——外部系统凭
	// 部件 id + token 直推（token 即凭据），单部件 60s/60 次限流在 handler 内。
	router.POST("/api/widgets/:id/hook/:token", apiHandler.WidgetHookHandler)

	// 模型动态切换 API（TUI 走进程内直调，不经此端点）。
	api.GET("/models", apiHandler.ListModelsHandler)                 // 模型目录：注册表清单 + 各角色当前模型
	api.POST("/models/switch", apiHandler.SwitchModelHandler)        // 切换：{role, model_id, thinking}（含连通性探测）
	api.POST("/models", apiHandler.AddModelHandler)                  // 新增模型条目：{name?, provider, model, api_key, base_url, thinking_levels?...}
	api.PUT("/models/:id", apiHandler.UpdateModelHandler)            // 编辑模型条目（id 不可变；api_key 空=保留旧值）
	api.DELETE("/models/:id", apiHandler.DeleteModelHandler)         // 删除模型条目（仅实例覆盖 409；角色/Bot 自动重绑或跟随）
	api.POST("/models/apply-all", apiHandler.ApplyModelToAllHandler) // 一键全角色绑定同一模型（探测一次 fail-closed）
	api.POST("/models/test", apiHandler.TestModelHandler)            // 测试连接：{model_id, role?}（200 + ok=false 表示模型不可用）
	api.POST("/models/fallback", apiHandler.SetRoleFallbackHandler)  // 保存备胎链：{role, fallback:[]}（不探测主模型）

	return router
}

// apiHandlerOf 构造注入了 bootstrap 依赖的 APIHandler。
// 每次调用返回新实例（字段注入为只读配置，无共享可变状态）。
// 参数 app：装配完成的应用上下文。
// 返回值：*server.APIHandler。
func apiHandlerOf(app *App) *server.APIHandler {
	h := server.NewAPIHandler(nil)
	h.SetSessionManager(app.Server)                              // 会话管理能力
	h.SetRuntime(app.Runtime)                                    // 运行时上下文（人格、skill、watchdog 等）
	h.SetStores(app.Postgres, app.Redis)                         // 持久化与缓存存储
	h.SetRoleConfig(app.RoleConfig)                              // 角色配置
	h.SetModelFactory(app.ModelFactory)                          // 模型工厂
	h.SetDefaultWorkDir(app.WorkDir)                             // 进程默认工作目录（work_dir 为空时的回落目录）
	h.SetDailyTokenBudget(app.Config.Dashboard.DailyTokenBudget) // 首页今日 Token 预算参考（<=0 隐藏）
	h.SetAcceptanceControl(app.AcceptanceControl)                // 验收控制面（WP0：tester-config off 即时取消活跃验收）
	if mgr, ok := app.Agent.(agent.ModelManager); ok {
		h.SetModelManager(mgr) // 模型动态切换（ReactService 实现；测试桩缺该能力时跳过）
	}
	if app.Postgres != nil {
		h.SetLearnedSkills(app.Postgres.LearnedSkills)          // 自进化技能库存储
		h.SetLearnedSkillsDir(app.SkillsDir)                    // 技能目录：DELETE 删文件安全校验（与 evolver 落库同口径）
		h.SetRoleEvolution(app.RoleEvolution, app.RoleRegistry) // 角色自进化准则存储（≤300字/角色，AI 自维护）
	}
	h.SetSkillConsolidation(app.SkillConsolidation)   // 技能库整理（C 库存治理，未装配时端点 503）
	h.SetSkillReforge(app.SkillReforge)               // 技能重铸（薄技能治理，未装配时端点 503）
	h.SetMemoryConsolidation(app.MemoryConsolidation) // 块记忆库整理（2026-10-13，未装配时端点 503）
	if lc, ok := app.Agent.(interface{ MemoryLifecycle() *agent.MemoryLifecycle }); ok {
		h.SetMemoryLifecycle(lc.MemoryLifecycle()) // 长期记忆条目管理（未装配时端点 503）
	}
	h.SetMemoryPromotion(app.Promotion)                                        // C-05 团队经验候选 verify/promote/rollback（未装配时 503）
	h.SetTeamDispatch(app.AttemptStore, app.AutoDispatch)                      // C-03 自动调度 attempts/reconcile（未启用时 503）
	h.SetSelfClaim(app.SelfClaim, app.SelfClaimStore, app.SelfClaimSupervisor) // C-06 自认领（默认关闭）
	h.SetExternalAgentProvider(app.ExternalAgentList, app.ExternalAgentReload) // 外部 Agent 管理面（未装配时端点 503）
	return h
}
