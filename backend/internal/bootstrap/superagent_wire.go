// superagent_wire.go SuperAgent（Bot 模式）在 bootstrap 里的装配点。
//
// **为什么单独一个文件**：主 bootstrap.go 已经很重（2000+ 行），工单工具的接线
// 有它自己的决策（依赖注入顺序、Bot 名录适配、派发触发时机），混进主流程会
// 让后来者难以分辨"哪些是既有装配、哪些是 Bot 模式新增"。
//
// 依赖方向：bootstrap（适配层）同时 import superagent 与 domain/tool，
// 把前者的工具实例注册进后者的 Registry。superagent 自己不认识 tool.Registry，
// tool 也不认识 superagent——单向依赖（superagent → domain/tool），没有环。
package bootstrap

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/domain/role"
	"github.com/blockmemory/agent/backend/internal/domain/subagent"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/model"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/superagent"
	"github.com/blockmemory/agent/backend/internal/team"
	"github.com/blockmemory/agent/backend/internal/ticket"
	"github.com/blockmemory/agent/backend/pkg/textutil"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// superagentWiring SuperAgent 装配产物，供 App 暴露与控制面使用。
type superagentWiring struct {
	Core     *superagent.Core
	Executor *superagent.Executor
	Gate     *superagent.Gate
	// Deps 工单工具依赖（末尾补 AnswerWorker 时用）。
	Deps *superagent.TicketToolDeps
	// Tickets 已注册进 Registry 的工单工具（供自检/测试断言工具面）。
	Tickets []tool.Tool
	// Workers 已注册的 Worker 管理工具（S1：create_worker）。
	Workers []tool.Tool
	// Groups 协作群工具（S4/S5：create_group）。
	Groups []tool.Tool
	// Reports 回话工具（S4：report_to_user）。
	Reports []tool.Tool
	// GroupDeps / ReportDeps 留给 wireSuperagentRuntime 补会话依赖。
	GroupDeps  *superagent.GroupToolDeps
	ReportDeps *superagent.ReportToolDeps
	// WorkerDeps create_worker 的依赖（纯净循环模式补守卫闭包用）。
	WorkerDeps *superagent.WorkerToolDeps
	// TicketFinishHook 在 Executor.FinishAttemptByStatus 落完工单状态后触发（纯净循环自动退役用）。
	TicketFinishHook func(ctx context.Context, ticketID string)
}

// createCollabGroup 建一个协作群并拉成员（create_group 的实体）。
//
// 与旧的 /api/groups/ensure 的差别：**不预拉全部 Bot、不要求工作目录、不建会话**。
// 它是一个房间，不是一个项目。
func createCollabGroup(ctx context.Context, db *sql.DB, owner string, d superagent.GroupDraft) (string, error) {
	// 群名不截断：它出现在侧栏与群页标题上，截断会让用户认不出。
	id := "g-" + shortGroupID()
	row := store.BotGroupRow{
		ID: id, Owner: owner, Name: d.Name,
		WorkDir: d.WorkDir, Description: d.Reason,
		RouterBotID: bot.RouterRoleID,
	}
	if d.WorkDir != "" {
		row.ProjectKey = store.ProjectKeyForDir(d.WorkDir)
	}
	if err := store.InsertBotGroup(ctx, db, row); err != nil {
		return "", err
	}
	for _, bid := range d.BotIDs {
		// 成员写入失败不回滚群：群已建好，少一个人比整次失败轻。
		// 但要回错误让模型知道——它可以选择补人或换人。
		if err := store.AddGroupMember(ctx, db, id, bid, owner, "member"); err != nil {
			return "", fmt.Errorf("拉成员 %s 进群失败: %w", bid, err)
		}
	}
	log.Printf("[bootstrap] create_group: %s（%s）成员 %d 人", id, d.Name, len(d.BotIDs))
	return id, nil
}

// shortGroupID 生成 12 位十六进制群 ID（与 server 包的 newGroupID 同规则）。
func shortGroupID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// wireSuperAgent 装配 SuperAgent 的工单控制面并把工具注册进 Registry。
//
// 失败**不阻断启动**：与 Bot 名册同口径——工单能力缺失只影响 Bot 模式，
// 不影响既有会话、页面与 AgentTeam 路径。失败时返回 nil 并告警。
//
// **注册顺序有意义**：工具必须在 `role_tool_gate` 生效前注册好，否则 Router
// 第一次调 create_ticket 会撞"工具不存在"；role_tool_gate 是按角色白名单静态
// 校验的，白名单里已有这 12 个名字（roles.yaml），注册晚一步就报未知工具。
func wireSuperAgent(
	pgStore *store.PostgresStore,
	roster bot.Roster,
	disp *subagent.Dispatcher,
	toolRegistry *tool.Registry,
	roleRegistry *role.Registry,
	modelFactory *model.ModelFactory,
	owner string,
	workersRoot string,
) *superagentWiring {
	if pgStore == nil || toolRegistry == nil {
		return nil
	}
	core := superagent.NewCore(pgStore.DB())
	// 预算记账（B6 只累计，硬闸在批次 I）：基线在开跑时打点、完成时求差。
	// 用量读取器由 bootstrap 在装配末尾注入（agent 服务此时还没构造好）。
	exec := superagent.NewExecutor(core, disp, roster)

	// B3 完成回调：子 Agent 终态出口把工单推到 pending_acceptance / failed。
	//
	// 接在 dispatcher 而不是 net/http 请求上：Worker 是异步跑的（基线上 M 档
	// 11–15 分钟），HTTP 早返回了，只有内核的终态出口知道"真的干完了"。
	// ctx 用 WithoutCancel——完成常发生在会话取消/超时之后，落库不能被取消带走。
	// wPtr 占位：构造 superagentWiring 后回填，让完成回调能拿到运行时注册的 Hook。
	wPtr := new(*superagentWiring)
	disp.WithTicketFinisher(func(ctx context.Context, b team.TaskBinding, status, summary, errText string, artifacts []tool.Artifact) {
		if err := exec.FinishAttemptByStatus(context.WithoutCancel(ctx), b, status, summary, errText, artifacts...); err != nil {
			log.Printf("[bootstrap] ticket finish failed: ticket=%s attempt=%s status=%s err=%v",
				b.TaskID, b.AttemptID, status, err)
		}
		// 纯净循环钩子：工单落完状态后立即退役本轮 Bot（闭包延迟读 wiring 字段，避免初始化环）。
		if wPtr != nil && *wPtr != nil && (*wPtr).TicketFinishHook != nil {
			(*wPtr).TicketFinishHook(context.WithoutCancel(ctx), b.TaskID)
		}
	})

	deps := superagent.NewTicketToolDeps(core, "", nil)
	// Bot 名录适配：list_bots 要能列出可派工的 Bot。
	// **有群 ctx 时只列群成员**（batch B2）：把群外 Bot 列给模型看，等于故意让它在
	// 名单外挑人——挑中了还要被 IsGroupMember 拒一次，白烧一轮。群外名单由群页管理。
	deps.BotList = func(ctx context.Context) ([]store.BotRow, error) {
		if gid := tool.GroupIDFromContext(ctx); gid != "" {
			return listGroupMemberBots(ctx, pgStore.DB(), owner, gid)
		}
		return store.ListBots(ctx, pgStore.DB(), owner)
	}
	deps.BotLookup = func(ctx context.Context, botID string) (store.BotRow, bool, error) {
		b, ok := lookupBotRow(ctx, pgStore.DB(), botID)
		return b, ok, nil
	}
	// 群边界：派工只能派给群成员（群=项目边界）。
	//
	// 取群的方式：ctx（派发时按当前群注入）优先，回退空。空群=不做校验
	//（老路径兼容）——**生产路径上 Router 一定带群**，因为 Router 只在群里跑。
	deps.IsGroupMember = func(ctx context.Context, botID string) (bool, error) {
		gid := tool.GroupIDFromContext(ctx)
		if gid == "" {
			gid = deps.GroupID
		}
		if gid == "" {
			return true, nil // 未挂群：不做边界校验（老路径）
		}
		return store.IsGroupMember(ctx, pgStore.DB(), gid, botID)
	}

	// 派工预检（2026-12-07）：assigned 之前先确认这个 Bot 真能跑。
	//
	// 判据与 Dispatcher 派发时的权限门一致：角色注册表里必须有 bot:<id>
	// （DispatchBoundTask 就是拿这个 ID 去 registry.Get，拿不到就报 unknown role）。
	// 提前一步拦下，工单就不会被一次永久性错误污染成 failed。
	deps.BotDispatchable = func(ctx context.Context, botID string) (string, bool) {
		if roleRegistry == nil {
			return "", true // 未接线：不拦（不能因为装配缺失就阻断所有派工）
		}
		roleID := bot.BotSpec{ID: botID}.RuntimeRoleID()
		if roleRegistry.Get(roleID) == nil {
			// 把“哪些能派”直接算出来告诉模型——否则它会凭空造工具名、造 Bot。
			// 2026-12-07 实测：模型编出 SearchWeb / http_get 这种不存在的工具名，
			// 造出的 Bot 注册失败，然后不停换名字重试。
			var usable []string
			if roster != nil {
				for _, s := range roster.List() {
					if s.Enabled && roleRegistry.Get(s.RuntimeRoleID()) != nil {
						usable = append(usable, s.ID+"("+s.Name+")")
					}
				}
			}
			hint := "现在能派的 Bot 没列出"
			if len(usable) > 0 {
				hint = "现在能派工的 Bot：" + strings.Join(usable, "、")
			} else {
				hint = "当前没有任何已注册运行时角色的 Bot——先用 create_worker 造一个（工具名必须是真实存在的，如 ReadFile/SearchInFiles/RunCommand/HTTPGet）"
			}
			return fmt.Sprintf("Bot %s 没有可执行的运行时角色（%s 不在角色注册表里），派了也跑不了。"+
				"这张工单状态未变，仍是可派发。%s。"+
				"不要再试同一个 Bot——直接换一个或新建一个。", botID, roleID, hint), false
		}
		return "", true
	}

	// 派工触发器：assign_ticket 标完 assigned 后必须真把 Worker 拉起来，
	// 否则工单永远停在 assigned（既没跑也没人管）。这里用 Executor.Run，
	// 它自己会补 assigned 审计并异步派发（Run 派完即返回 running，不等结果）。
	deps.Dispatch = func(ctx context.Context, ticketID string) error {
		if exec == nil {
			return fmt.Errorf("executor 未接线")
		}
		_, err := exec.Run(ctx, superagent.RunRequest{TicketID: ticketID})
		return err
	}

	// 答复投递（B5）：answer_ticket 不能只改状态——Worker 在 ask_user 里阻塞，
	// 不投递就等于用户答了没人听见。bootstrap 末尾接 agent 的 MessageAgent。
	// （此处先占位为 nil，末尾 Wire 阶段再补：handler 需要 agentSvc。）

	tickets := superagent.TicketTools(deps)
	for _, tl := range tickets {
		toolRegistry.Register(tl)
	}
	log.Printf("[bootstrap] superagent: 注册 %d 个工单工具（core+executor 接线完成）", len(tickets))

	// Worker 管理工具（S1）：create_worker 在专用区造人 + 建目录。
	//
	// 名字册写入走的是"内存 roster 同步 + DB upsert"两步：只写 DB 不会让新 Worker
	// 立刻能接单（Router 的 list_bots 读 roster），只写内存重启就丢。
	workerDeps := &superagent.WorkerToolDeps{
		Owner:       owner,
		WorkersRoot: workersRoot,
		BotLookup: func(ctx context.Context, botID string) (store.BotRow, bool, error) {
			b, ok := lookupBotRow(ctx, pgStore.DB(), botID)
			return b, ok, nil
		},
		// 同名复用：防止重试把同一个 Worker 建出好几份。只在"没指定 bot_id +
		// 给了 name"时调用。Bot 量级是几十条，全量 ListBots 后再对比名字足够快。
		BotFindByName: func(ctx context.Context, name string) (store.BotRow, bool, error) {
			rows, err := store.ListBots(ctx, pgStore.DB(), owner)
			if err != nil {
				return store.BotRow{}, false, err
			}
			n := strings.TrimSpace(name)
			for _, r := range rows {
				if strings.TrimSpace(r.Name) == n {
					return r, true, nil
				}
			}
			return store.BotRow{}, false, nil
		},
		BotCreate: func(ctx context.Context, spec bot.BotSpec) error {
			// **先合成运行时角色，再落库**（2026-12-07 修）。
			//
			// 原先的顺序是 UpsertBot → roster.Put → RoleFor。RoleFor 会校验
			// “tools 里每个名字都真实存在”，失败时返回错误——但此时 Bot 已经
			// 写进库了：一个注定派不了工的脏 Bot 就留在名册里。
			//
			// 用户实测的后果链：模型编了不存在的工具名（SearchWeb）→ Bot 落到名册
			// → list_bots 看得见 → assign_ticket 被预检拒 → 模型换个编出来的名字
			// 再 create_worker → 又一张脏 Bot…直到 loop guard 强退任务。
			//
			// 校验前置后，create_worker 当场失败并说清“哪些工具名不存在”，
			// 库和名册都不会被污染。
			var def *types.RoleDefinition
			if roleRegistry != nil {
				base := roleRegistry.Get(bot.BaseRoleID)
				if base == nil {
					return fmt.Errorf("基础角色 %q 不存在（Bot 是它的副本，缺了就没有来源）", bot.BaseRoleID)
				}
				var cat bot.ToolCatalog = bot.ToolCatalogFunc(func(name string) bool {
					return toolRegistry != nil && toolRegistry.Has(name)
				})
				d, rerr := spec.RoleFor(base, cat)
				if rerr != nil {
					return fmt.Errorf("合成 Bot 运行时角色失败（这个 Worker 派不了工）: %w", rerr)
				}
				def = d
			}
			row := store.BotSpecToRow(store.BotSpecInput{
				ID: spec.ID, Owner: spec.Owner, Name: spec.Name, Avatar: spec.Avatar,
				Persona: spec.Persona, Duties: spec.Duties, Description: spec.Description,
				Tools: spec.Tools, Skills: spec.Skills, ModelID: spec.ModelID,
				Thinking: spec.Thinking, Temperature: spec.Temperature,
				WallClockMin: spec.WallClockMin, MaxParallel: spec.MaxParallel,
				AskBudget: spec.AskBudget, Builtin: spec.Builtin, Enabled: spec.Enabled,
			})
			if err := store.UpsertBot(ctx, pgStore.DB(), row); err != nil {
				return err
			}
			// 名册热更新：不 Put 的话这个 Worker 在重启前都接不到单
			// （Router 的 list_bots 读 roster，Executor 的 roster.Get 也读它）。
			if roster != nil {
				roster.Put(spec)
			}
			// 运行时角色必须当场注册（2026-12-07 修）：Bot 的派工目标角色 ID 是
			// bot:<BotID>，必须在 role.Registry 里存在，否则 DispatchBoundTask 报
			// 「unknown role: bot_xxx」——派工必失败，工单直接落到 failed。
			//
			// 此前只有启动时的 buildBotRoster → registerBotRoles 会注册，运行时新建的
			// Bot 要等下一次重启才生效。用户看到的现象就是：新建 Worker → 派工 → 失败
			// （unknown role）→ reroll → 再失败，空转十几轮。
			if def != nil {
				if roleRegistry.Get(def.ID) == nil {
					if rerr := roleRegistry.Register(def); rerr != nil {
						return fmt.Errorf("注册 Bot 运行时角色失败（这个 Worker 派不了工）: %w", rerr)
					}
				}
				// Bot 的 model_id 保存在合成角色的 ModelConfig；必须同步到 ModelFactory
				// 的 dynamicConfigs，否则派工仍按 domain 模型跑（2026-12-19 修复）。
				if modelFactory != nil {
					modelFactory.RegisterDynamicModelConfig(def.ID, def.ModelConfig)
					modelFactory.RegisterBotModelProfile(def.ID, model.BotProfile{
						BotID: spec.ID, Name: spec.Name, Duties: spec.Duties,
						Auto: spec.ModelID == "" || spec.ModelID == bot.ModelAuto,
					})
				}
			}
			return nil
		},
		DirUpsert: func(ctx context.Context, row store.WorkerDirRow) (*store.WorkerDirRow, error) {
			return store.UpsertWorkerDir(ctx, pgStore.DB(), row)
		},
	}
	workers := superagent.WorkerTools(workerDeps)
	for _, tl := range workers {
		toolRegistry.Register(tl)
	}
	log.Printf("[bootstrap] superagent: 注册 %d 个 Worker 管理工具（workers_root=%s）", len(workers), workersRoot)

	// 协作群工具（S4/S5）：create_group 拉一个房间，让几个 Worker 能互相通气。
	// 群从"项目边界"降级为"协作房间"——建群不再要求目录，也不再是全量拉人。
	groupDeps := &superagent.GroupToolDeps{
		Owner: owner,
		CreateGroup: func(ctx context.Context, d superagent.GroupDraft) (string, error) {
			return createCollabGroup(ctx, pgStore.DB(), owner, d)
		},
		AppendRoomNote: func(ctx context.Context, groupID, text string) error {
			return fmt.Errorf("room note 未接线") // 占位：由 wireSuperagentRuntime 补
		},
	}
	groups := superagent.GroupTools(groupDeps)
	for _, tl := range groups {
		toolRegistry.Register(tl)
	}

	// 回话工具（S4）：report_to_user 是路由对用户说话的**唯一出口**。
	// Append 在静态装配阶段拿不到 agent 服务，由 wireSuperagentRuntime 补。
	reportDeps := &superagent.ReportToolDeps{}
	reports := superagent.ReportTools(reportDeps)
	for _, tl := range reports {
		toolRegistry.Register(tl)
	}
	log.Printf("[bootstrap] superagent: 注册 %d 个协作群 + %d 个回话工具", len(groups), len(reports))

	w := &superagentWiring{
		Core: core, Executor: exec, Gate: superagent.NewGate(),
		Deps: deps, Tickets: tickets, Workers: workers,
		Groups: groups, Reports: reports,
		// 这两份依赖留给 wireSuperagentRuntime 补（它们要 agent 服务）。
		GroupDeps:  groupDeps,
		ReportDeps: reportDeps,
		WorkerDeps: workerDeps,
	}
	*wPtr = w
	return w
}

// shouldInjectSupervisor 决定是否把会话顶层交给总管（bot_router）。
//
// 返回 (是否注入, 原因)。原因在**两个方向**都有用：注入时进启动日志说明入口生效，
// 不注入时必须能说清为什么——否则"总管没接管"这种事只能靠猜。
//
// 三道条件缺一不可：
//  1. `agent.bot_mode_enabled`：默认 false。群与 Bot 的界面要到批次 C 才做，无条件
//     接管会让每个新会话都变成总管，用户第一句话就被要求"先建群"，却没地方建。
//  2. superagent 接线成功：总管的工具面只有工单工具，没注册时它连第一张单都开不出来。
//  3. 注册表里有 `bot_router`：缺这个角色（roles.yaml 被改坏/删掉）时注入会让每个
//     会话起不来（resolveGearMetaRole 找不到角色就直接报错）。
func shouldInjectSupervisor(botModeEnabled, superagentWired, routerRoleExists bool) (bool, string) {
	switch {
	case !botModeEnabled:
		return false, "agent.bot_mode_enabled=false（Bot 模式入口未启用，会话仍按档位映射顶层角色）"
	case !superagentWired:
		return false, "superagent 未接线（工单工具不可用，总管无工单可开）"
	case !routerRoleExists:
		return false, "注册表里没有 " + bot.RouterRoleID + "（检查 config/roles.yaml）"
	}
	return true, "会话顶层入口 = " + bot.RouterRoleID
}

// lookupBotRow 按 ID 从 DB 读一条 Bot（含已停用的，供"存在但停用"给出准确报错）。
func lookupBotRow(ctx context.Context, db *sql.DB, botID string) (store.BotRow, bool) {
	if db == nil || strings.TrimSpace(botID) == "" {
		return store.BotRow{}, false
	}
	row, ok, err := store.GetBot(ctx, db, botID)
	if err != nil || !ok || row == nil {
		return store.BotRow{}, false
	}
	return *row, true
}

// wireSuperagentRuntime 补齐需要 agent 服务的那一段装配（B4 回执 + B5 控制命令）。
//
// 分工：静态装配（工具、Core、Executor、Dispatcher 回调）在 wireSuperAgent 里完成；
// 这里接三条依赖会话的通道——不这么做就得把 agent 服务提前构造，打乱装配顺序。
func wireSuperagentRuntime(
	ctx context.Context,
	db *sql.DB,
	owner string,
	w *superagentWiring,
	svc *agent.ReactService,
) {
	if w == nil || svc == nil || db == nil {
		return
	}

	// 1) 预算记账：按会话累计 token 求差（B6 只累计，硬闸在批次 I）。
	w.Executor.SetTokenUsage(func(sessionID string) (int64, int64) {
		return svc.TeamTokenUsage(sessionID)
	})

	// 1.5) 路由回话（S4，2026-12-06）：report_to_user 是路由对用户说话的**唯一出口**。
	//      它往当前会话追加一条"路由发言"（不是 system 消息——那是给模型读的，
	//      这条是给用户看的），并把 detail（一句话 + 跳转目标 + 语气）一起落库，
	//      前端据此渲染报告卡。
	if w.ReportDeps != nil {
		w.ReportDeps.Append = func(ctx context.Context, sessionID, text, detailJSON string) error {
			return svc.AppendRouterReply(ctx, sessionID, text, detailJSON)
		}
	}
	// 1.6) 协作群的"为什么建这个群"首条消息（S4）：同样是往会话里追加一句说明。
	if w.GroupDeps != nil {
		w.GroupDeps.AppendRoomNote = func(ctx context.Context, groupID, text string) error {
			// 群刚建出来还没有会话：这条说明等第一个会话起来再投（此处只落群描述，
			// 已在 createCollabGroup 里写进 bot_groups.description）。
			// 直接返回 nil 而不是报错：没有会话不是失败，是时序。
			return nil
		}
	}

	// 2) 群回执发件箱（B4）：状态迁移与入队同事务（Executor 里做），这里只管投递。
	//    Deliver 走 AppendGroupNoticeDetail：消息进会话 + 事件流（kind=ticket_result），
	//    并把结构化 detail（报告卡的跳转目标与元信息）一并落库。
	//
	//    投完**还要唤醒路由**（2026-12-07 修）：回执只是“躺在会话里的事实”，
	//    不唤醒的话路由那一轮早已 completed，没人读它、也不会说“做完了”。
	//    症状：路由页永远停在“已派 X 了，它正在做”，用户以为任务没结束。
	//    WakeSuspended 对 running/awaiting_clarify 返回 false，所以不会
	//    打断在跑的一轮；只唤醒 AwaitingChild 与 Completed 的路由会话。
	outbox := superagent.NewOutbox(db, owner, func(ctx context.Context, sessionID, text, detailJSON string) error {
		if err := svc.AppendGroupNoticeDetail(ctx, sessionID, text, detailJSON); err != nil {
			return err
		}
		// 回执正文已进会话，给路由一个“该说句话了”的提示。
		// 标题句从回执首行取（「【工单完成·待验收】xxx」），让路由知道是哪种结果。
		svc.WakeSuspended(sessionID, "【系统·工单回执到达】\n"+text+"\n\n请按你的角色纪律立即处理这张回执（纯净循环会话必须按【纯净循环】纪律验收并推进下一单，不要停）。")
		return nil
	})
	outbox.Start(ctx)
	log.Printf("[bootstrap] superagent: outbox 已启动（群回执重放 + 轮询）")

	// 启动对账（B5）：把"重启后仍在执行态"的工单记一笔审计。**不改状态**——
	// 重置 ready 会重跑同一张单（覆盖产物、白烧 token），判 failed 又可能冤杀。
	recon := superagent.ReconcileOpenTickets(ctx, db, owner)
	// 常驻任务自恢复（S6，2026-12-06）：对账的**例外**。
	//
	// 一次性任务随进程中断就是断了（重跑会覆盖产物，重判 failed 又可能冤杀），
	// 所以只记审计。但常驻任务不该因为重启就悄悄死掉——用户以为"它一直在监听"，
	// 实际早停了，这比报错更糟。
	//
	// 幂等靠 (ticket_id, attempt_no)：Executor.Run 用 attempt_id 做主键，
	// 重复插入会被 UNIQUE 拦住并返回 ErrTicketAttemptExists，这里视作"已经起过了"。
	if len(recon.Resident) > 0 {
		go func(ids []string) {
			for _, id := range ids {
				_, err := w.Executor.Run(context.WithoutCancel(ctx), superagent.RunRequest{
					TicketID: id, SeedGoal: "【常驻任务恢复】服务重启，接着之前的监听/巡检继续。",
				})
				if err != nil && !errors.Is(err, store.ErrTicketAttemptExists) {
					log.Printf("[bootstrap] [WARN] 常驻任务 %s 恢复失败: %v", id, err)
					continue
				}
				log.Printf("[bootstrap] 常驻任务已恢复: %s", id)
			}
		}(recon.Resident)
	}

	// 3) 控制命令（B5）：群会话里的 /accept /return /cancel /status 直接落状态机。
	//    /return 后自动重派同一 Bot：退回的那张单没有模型轮次接手（见 Gate.Redispatch）。
	w.Gate.Redispatch = func(ctx context.Context, ticketID, seed string) error {
		tk, err := w.Core.Get(ctx, ticketID)
		if err != nil {
			return err
		}
		_, err = w.Executor.Run(redispatchCtx(ctx, tk.SessionID), superagent.RunRequest{
			TicketID: ticketID, SeedGoal: seed,
		})
		return err
	}
	svc.SetTicketCommandHandler(func(ctx context.Context, _ string, groupID, text string) (bool, string, error) {
		res := w.Gate.ExecuteCommand(ctx, w.Core, owner, groupID, text)
		superagent.LogCommand(groupID, text, res)
		return res.Handled, res.Reply, res.Err
	})

	// 3.5) 工单状态播报（C2 事件档）：每次迁移/建单落一条 kind=ticket_status。
	//      群页据此即时刷新工单卡与计数，不再只靠 6 秒轮询；播报失败不影响迁移。
	w.Core.SetStatusObserver(func(ctx context.Context, ev superagent.TicketStatusEvent) {
		sessionID := strings.TrimSpace(ev.SessionID)
		if sessionID == "" {
			return
		}
		detail, _ := json.Marshal(map[string]any{
			"ticket_id": ev.TicketID, "title": ev.Title,
			"from": ev.From, "to": ev.To, "bot_id": ev.BotID,
			"attempt_no": ev.AttemptNo, "created": ev.Created,
			"actor_type": ev.ActorType, "actor_id": ev.ActorID,
			"note": truncateForWire(ev.Note, 200),
		})
		text := fmt.Sprintf("工单 %s：%s → %s", shortTicketIDForWire(ev.TicketID),
			statusLabelForWire(ev.From), statusLabelForWire(ev.To))
		if ev.Created {
			text = fmt.Sprintf("工单开了：%s（%s）", ev.Title, shortTicketIDForWire(ev.TicketID))
		}
		// 走 AppendTicketStatusEvent（懒恢复 + 直接落事件），不用 ForwardLiveEvent：
		// 后者要求会话在内存里，而 /accept、/return 多发生在回合结束之后（会话已结算），
		// 那样"验收了"这条播报会被静默丢掉。
		if err := svc.AppendTicketStatusEvent(ctx, sessionID, text, string(detail)); err != nil {
			log.Printf("[bootstrap] ticket status event: ticket=%s err=%v", ev.TicketID, err)
		}
	})

	// 3.6) 线程面（D1/D2，2026-12-05）：把"给某张单的执行 Bot 留言"收成一条路径。
	//      运行中 → 邮箱注入（下一轮生效）；终态 → 同 ID 复活重跑（种子带这条消息）；
	//      没执行者 → 明确报错（从没跑过/已被淘汰，没有可投递对象）。
	threadMessage := func(ctx context.Context, ticketID, content string) (bool, string, error) {
		tk, err := w.Core.Get(ctx, ticketID)
		if err != nil {
			return false, "", err
		}
		agentID, err := store.LastAttemptAgent(ctx, db, ticketID)
		if err != nil {
			return false, "", err
		}
		if agentID == "" {
			// 竞态窗口：工单已经 running，但 dispatch 还没返回、agent_id 还没回填
			// （Executor 的顺序是 建 attempt → 推 running → 派发 → 绑 agent）。此时
			// 一秒钟之内就能绑上，等一小段比直接报"没有执行记录"诚实得多。
			attempts, _ := store.ListTicketAttempts(ctx, db, ticketID)
			if len(attempts) == 0 {
				return false, "", fmt.Errorf("工单 %s 还没有执行记录（先用 assign_ticket 派工）", ticketID)
			}
			for i := 0; i < 15 && agentID == ""; i++ {
				select {
				case <-ctx.Done():
				case <-time.After(200 * time.Millisecond):
				}
				agentID, _ = store.LastAttemptAgent(ctx, db, ticketID)
			}
			if agentID == "" {
				return false, "", fmt.Errorf("工单 %s 的执行 Bot 还在拉起（尝试已建但执行者未就位），稍后再试", ticketID)
			}
		}
		queued, merr := svc.MessageAgent(ctx, tk.SessionID, agentID, content)
		if merr != nil {
			return false, agentID, merr
		}
		return queued, agentID, nil
	}
	svc.SetTicketThreadPoster(threadMessage)
	// 讨论模式开关（D3）要能通知到 Worker：状态变更只是"门"的依据，Worker 还得知道
	// 现在是讨论还是继续，否则它只能靠下一轮系统提示猜。
	w.Gate.NotifyWorker = func(ctx context.Context, ticketID, text string) error {
		_, _, err := threadMessage(ctx, ticketID, text)
		return err
	}

	// 3.7) `@Bot` 寻址（D2）：群消息以 @ 开头时按群成员名解析 → 找它的在办单 →
	//      投进那张单的线程。解析失败把候选名单回给用户（绝不猜人）。
	svc.SetBotMentionHandler(func(ctx context.Context, _ string, groupID, text string) (bool, string, error) {
		res, err := superagent.ResolveMention(ctx, w.Core, owner, groupID, text)
		if res == nil && err == nil {
			return false, "", nil // 不像 @ 寻址：落回正常对话
		}
		if errors.Is(err, superagent.ErrBotNotInGroup) {
			names := strings.Join(res.Candidates, "、")
			if names == "" {
				names = "（群里没有可用的 Bot）"
			}
			return true, "群里没有叫这个名字的 Bot。可用：" + names, nil
		}
		if err != nil {
			return true, "寻址失败：" + err.Error(), err
		}
		if res.TicketID == "" {
			return true, fmt.Sprintf("%s 现在没有在办工单（等它接了活再 @ 它）", res.BotName), nil
		}
		body := res.Body
		if body == "" {
			return true, fmt.Sprintf("%s 的工单 %s 在（%s），要说什么？", res.BotName,
				shortTicketIDForWire(res.TicketID), statusLabelForWire(res.TicketStatus)), nil
		}
		queued, agentID, perr := threadMessage(ctx, res.TicketID, "@我（群内插话）："+body)
		if perr != nil {
			return true, fmt.Sprintf("转给 %s 失败：%v", res.BotName, perr), perr
		}
		mode := "已复活它重跑"
		if queued {
			mode = "它正在跑，消息已进邮箱，下一轮生效"
		}
		log.Printf("[superagent] mention: bot=%s ticket=%s agent=%s queued=%v", res.BotID, res.TicketID, agentID, queued)
		return true, fmt.Sprintf("已转给 %s（工单 %s）：%s", res.BotName,
			shortTicketIDForWire(res.TicketID), mode), nil
	})

	// 4) Worker 提问 → 工单标 waiting_human（B5 过渡；问答面属批次 D）。
	//    找不到工单（普通子 Agent 提问）时静默跳过。
	svc.SetTicketAskNotifier(func(ctx context.Context, _ string, agentID, question string) {
		if agentID == "" {
			return
		}
		row, ok, err := store.FindOpenTicketByAgent(ctx, db, agentID)
		if err != nil || !ok || row == nil {
			return
		}
		if _, err := w.Core.Transition(ctx, superagent.TransitionRequest{
			TicketID: row.ID, To: ticket.StatusWaitingHuman, Actor: ticket.ActorBot,
			ActorID: "worker", Note: "Worker 提问，等待答复",
			Detail: map[string]any{"question": truncateForWire(question, 400)},
		}); err != nil {
			// 提问预算耗尽等确定性拒绝：不改状态（Worker 仍在等答复，超时后自行决策）。
			log.Printf("[bootstrap] ticket ask: ticket=%s → waiting_human 失败: %v", row.ID, err)
		}
	})

	// 5) 答复投递（B5）：answer_ticket 转状态之后还必须把答复真的送到 Worker。
	//    复用编排页那条 MessageAgent（运行中投邮箱、终态复活重跑），语义一致。
	if w.Deps != nil {
		w.Deps.AnswerWorker = func(ctx context.Context, row *store.TicketRow, answer string) error {
			if row == nil {
				return fmt.Errorf("工单为空")
			}
			agentID, err := store.LastAttemptAgent(ctx, db, row.ID)
			if err != nil {
				return err
			}
			if agentID == "" {
				return fmt.Errorf("这张单还没有执行者（先 assign_ticket）")
			}
			delivered, err := svc.MessageAgent(ctx, row.SessionID, agentID, "[工单答复] "+answer)
			if err != nil {
				return err
			}
			if !delivered {
				return fmt.Errorf("答复未送达 Worker（它可能已结束，请重摇）")
			}
			return nil
		}
	}
}

// truncateForWire 截断用于审计载荷的文本（runes，不切坏 UTF-8）。
func truncateForWire(s string, max int) string {
	return textutil.TruncateRunes(s, max, "…")
}

// redispatchCtx 给"非模型轮次里发起的派工"补上父 Agent 身份。
//
// 控制命令（/return）走的是 HTTP 请求 ctx，里面没有 agent/session——派发内核
// 会直接报 "missing parent agent context"（2026-12-04 实测：退回自动重派立刻失败，
// 工单掉进 failed）。会话顶层 Agent 的 ID 就是会话 ID（子 Agent 形如
// `<session>/bot:<id>-N`，前缀即父），所以补这两个值即可，与 workflow 的
// `tool.WithAgentID(ctx, run.SessionID)` 同一口径。
func redispatchCtx(ctx context.Context, sessionID string) context.Context {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ctx
	}
	return tool.WithAgentID(tool.WithSessionID(ctx, sessionID), sessionID)
}

// shortTicketIDForWire 是短 id 的装配层版本（与 superagent.shortTicketID 同口径但不跨包）。
func shortTicketIDForWire(id string) string {
	id = strings.TrimSpace(id)
	if len(id) <= 16 {
		return id
	}
	return id[:16] + "…"
}

// statusLabelForWire 把工单状态转成播报用中文（空串表示"无前态"，如建单）。
func statusLabelForWire(status string) string {
	switch status {
	case "":
		return "新建"
	case "backlog":
		return "待就绪"
	case "ready":
		return "就绪"
	case "assigned":
		return "已派工"
	case "running":
		return "执行中"
	case "discussing":
		return "讨论中"
	case "waiting_human":
		return "等你答复"
	case "awaiting_router":
		return "等总管"
	case "pending_acceptance":
		return "待验收"
	case "done":
		return "已完成"
	case "failed":
		return "失败"
	case "cancelled":
		return "已取消"
	default:
		return status
	}
}
