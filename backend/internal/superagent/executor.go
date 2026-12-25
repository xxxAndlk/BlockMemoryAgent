package superagent

// executor.go 把工单变成一次 Worker 调用。
//
// 职责边界（刻意收窄）：
//   - 建 attempt 行 → 派工 → 回填 agent_id → 等终态；
//   - **不判定"做得对不对"**：完成即 pending_acceptance，验收由人在工单线程
//     /accept 或 /return 决定。自动验收（模型评委 + 程序校验）留到 Phase 5，
//     那需要注意力漏斗与验收基础设施先就位。
//
// 为什么不像旧模式那样"跑完直接 done"：旧模式里子 Agent 自己说完成就算完成，
// 于是"完成"既当过程又当结论。工单把这两件事拆开——**执行完成 ≠ 验收入账**，
// 中间必须有一次显式判定，否则错误产物会被当成成果往下游传。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/team"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// Dispatcher 受控派发入口（subagent.Dispatcher 实现）。
//
// 只要这一个方法，不要整个 *Dispatcher——executor 不该看见派发内核的
// 其余能力（批量派发、worktree、复用等），收窄接口才能让"它只能干这些"可验证。
//
// 走 DispatchWorkerTask 而不是 DispatchBoundTask（2026-12-02）：后者是 C-03 给固定
// 叶角色的入口，带允许名单与「按 domain 类型生效」的编排续作（同名查重/依赖门/热驻），
// Bot 的工单会被它们拒掉。接口上就只暴露工单入口，接错都接不了。
type Dispatcher interface {
	team.WorkerTaskDispatcher
}

// Executor 工单执行器。
type Executor struct {
	core *Core
	disp Dispatcher
	// roster 用于把 BotID 解析成 BotSpec（拿 RoleID/人设/工具面）。
	roster bot.Roster
	// now 可注入，便于测试确定时间。
	now func() time.Time
	// usage 取会话累计 token 用量（bootstrap 接 ReactService.TeamTokenUsage）。
	// nil 时预算记账跳过（老测试路径），不假装有数据。
	usage func(sessionID string) (in, out int64)
	// baseline 每次尝试开跑时的会话累计用量，完成时求差即本次尝试消耗。
	// 进程重启后丢失基线：此时宁可记 0，也不把整段会话历史算进这一单。
	baselineMu sync.Mutex
	baseline   map[string]int64
	// ProjectGroupBriefFn 项目群任务的简报与群规注入（bootstrap 提供：项目目标、成员表、最近群聊、HANDOFF）。
	ProjectGroupBriefFn func(ctx context.Context, tk *store.TicketRow) string
	// ProjectGroupFinishHook 项目群工单终态回调（推给群聊 @ Lead 验收/查看失败，不退役 Bot）。
	ProjectGroupFinishHook func(ctx context.Context, tk *store.TicketRow, status, summary, errText string)
	// ProjectGroupMountScopeFn 给项目群专家 scope 预挂浏览器插件工具（scope 传槽键/实例 ID）。
	ProjectGroupMountScopeFn func(scope string)
}

// ExecutorOption 可选配置。
type ExecutorOption func(*Executor)

// WithTokenUsage 注入会话累计用量读取器（预算记账用；nil = 不记账）。
func WithTokenUsage(fn func(sessionID string) (in, out int64)) ExecutorOption {
	return func(e *Executor) {
		if fn != nil {
			e.usage = fn
		}
	}
}

// WithClock 注入时钟（测试用）。
func WithClock(fn func() time.Time) ExecutorOption {
	return func(e *Executor) {
		if fn != nil {
			e.now = fn
		}
	}
}

// NewExecutor 构造执行器。roster 可为 nil（此时只按 RoleID 派发，不做 Bot 解析）。
func NewExecutor(core *Core, disp Dispatcher, roster bot.Roster, opts ...ExecutorOption) *Executor {
	e := &Executor{core: core, disp: disp, roster: roster, now: time.Now,
		baseline: make(map[string]int64)}
	for _, o := range opts {
		o(e)
	}
	return e
}

// SetTokenUsage 装配期注入会话累计用量读取器（在 agent 服务构造之后调用，
// 因此与 WithTokenUsage 并存：选项用于测试，setter 用于生产接线）。
func (e *Executor) SetTokenUsage(fn func(sessionID string) (in, out int64)) {
	if e == nil || fn == nil {
		return
	}
	e.usage = fn
}

// ErrExecutorNotReady 执行器未接线。
var ErrExecutorNotReady = errors.New("superagent executor: not ready")

// ErrBotUnavailable Bot 不存在 / 已停用。
var ErrBotUnavailable = errors.New("superagent executor: bot unavailable")

// RunRequest 一次执行请求。
type RunRequest struct {
	TicketID string
	// SeedGoal 追加给 Worker 的种子（如复查意见、用户补充说明）。
	// 为空时只用工单 Goal。
	SeedGoal string
	// Acceptance 验收标准（空则用工单自带）。
	Acceptance []string
}

// RunResult 一次执行的结果。
type RunResult struct {
	TicketID  string
	AttemptID string
	AttemptNo int
	AgentID   string
	// Status 执行后的工单状态（实现上只会是 pending_acceptance 或 failed）。
	Status ticket.Status
}

// Run 执行一次工单尝试。
//
// 调用前提：工单已是 assigned 或 ready。ready 会先自行推到 assigned，
// 保证"派工"这一步在审计里可见（谁派的、什么时候）。
//
// 失败语义：**派工失败与执行失败都只落到 failed，不自动重试**。
// 重摇是人工决定（failed → ready 且 attempt_no+1），因为盲目重试会把
// 同一个错误烧 N 遍 token——基线数据显示单次调用上下文 4.5–8.8 万 token。
func (e *Executor) Run(ctx context.Context, req RunRequest) (*RunResult, error) {
	if e == nil || e.core == nil || e.disp == nil {
		return nil, ErrExecutorNotReady
	}
	if strings.TrimSpace(req.TicketID) == "" {
		return nil, fmt.Errorf("executor: ticket_id is required")
	}

	tk, err := e.core.Get(ctx, req.TicketID)
	if err != nil {
		return nil, err
	}
	status := ticket.Status(tk.Status)

	// 允许从 ready 直接开跑（把 assigned 作为派工审计显式落一笔）。
	if status == ticket.StatusReady {
		tk, err = e.core.Transition(ctx, TransitionRequest{
			TicketID: tk.ID, To: ticket.StatusAssigned, Actor: ticket.ActorRouter,
			ActorID: "executor", Note: "执行器接手派工",
		})
		if err != nil {
			return nil, fmt.Errorf("executor: assign: %w", err)
		}
		status = ticket.Status(tk.Status)
	}
	if status != ticket.StatusAssigned && status != ticket.StatusRunning {
		return nil, fmt.Errorf("executor: ticket %s in status %s, cannot run", tk.ID, status)
	}

	// 解析 Bot → 角色岗位。BotID 为空**是错的**：工单必须指名一个 Bot
	//（D27），空身份派出去只会撞权限门（"role \"\" not allowed"），
	// 报一句看不懂的内核错误。这里提前给出可读原因。
	roleID := ""
	var spec *bot.BotSpec
	bid := strings.TrimSpace(tk.BotID)
	if bid == "" {
		return nil, fmt.Errorf("%w: 工单 %s 没有执行 Bot（先用 assign_ticket 指定）", ErrBotUnavailable, tk.ID)
	}
	if e.roster == nil {
		return nil, fmt.Errorf("%w: no roster wired (bot_id=%s)", ErrBotUnavailable, bid)
	}
	s, ok := e.roster.Get(bid)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrBotUnavailable, bid)
	}
	spec, roleID = s, s.RuntimeRoleID()

	attemptNo := ticket.Ticket{AttemptNo: tk.AttemptNo}.EffectiveAttemptNo()
	attemptID := fmt.Sprintf("%s-a%d", tk.ID, attemptNo)

	// 建 attempt 行（UNIQUE(ticket_id, attempt_no) 兜底：重复派工会被库拦住）。
	if err := store.InsertTicketAttempt(ctx, e.core.db, store.TicketAttemptRow{
		ID: attemptID, TicketID: tk.ID, AttemptNo: attemptNo,
		BotID: tk.BotID, SeedGoal: req.SeedGoal, Status: "dispatched",
	}); err != nil {
		// store 已按 SQLSTATE 23505 映射成 ErrTicketAttemptExists（repo 返回的是
		// %w 包裹，errors.Is 可判）；这里不再看错误文案——Postgres 可能是中文 locale。
		if errors.Is(err, store.ErrTicketAttemptExists) {
			return nil, fmt.Errorf("%w: attempt %s", store.ErrTicketAttemptExists, attemptID)
		}
		return nil, fmt.Errorf("executor: create attempt: %w", err)
	}

	// 推到 running（派工审计与状态迁移分开落，便于区分"派了"与"跑起来了"）。
	if status == ticket.StatusAssigned {
		if _, err := e.core.Transition(ctx, TransitionRequest{
			TicketID: tk.ID, To: ticket.StatusRunning, Actor: ticket.ActorBot,
			ActorID: tk.BotID, Note: fmt.Sprintf("第 %d 次尝试开始", attemptNo),
			Detail: map[string]any{"attempt_id": attemptID},
		}); err != nil {
			_ = store.FinishTicketAttempt(ctx, e.core.db, attemptID, "failed", "开跑失败: "+err.Error(), 0)
			return nil, fmt.Errorf("executor: start: %w", err)
		}
	}

	acceptance := req.Acceptance
	if len(acceptance) == 0 && tk.Acceptance != "" {
		acceptance = []string{tk.Acceptance}
	}
	seed := buildSeedGoal(tk.Goal, req.SeedGoal)
	// 职责边界取 Bot 的职责（D27），不是工单标题。
	//
	// 两者是不同东西：标题是「这一次做什么」（每单都变），duties 是「这个人干什么、
	// 做到什么程度、不碰什么」（不变）。内核把它注入子 Agent 头部，用来在长循环里
	// 防角色漂移——注入一个一次性标题，跑十轮之后模型只记得那一次的话术。
	// 没有 Bot（老路径按角色派发）时退回标题，语义与改动前一致。
	responsibility := tk.Title
	if spec != nil {
		if d := strings.TrimSpace(spec.Duties); d != "" {
			responsibility = d
		}
	}

	// 讨论模式读取器（D3）：Worker 每次调工具前实时查这张单的状态。讨论中只许
	// 只读+协作（硬门在 tool.Registry），说「继续」立刻恢复——不需要重启 Agent。
	// 查询失败读作 false（查询抖一下不该把执行冻住）。
	ctx = tool.WithDiscussGuard(ctx, func() bool {
		row, err := store.GetTicket(context.WithoutCancel(ctx), e.core.db, tk.ID)
		return err == nil && row != nil && row.Status == string(ticket.StatusDiscussing)
	})

	// Worker 长驻复用键（S3，2026-12-06）：(bot_id, project_key) 唯一。
	//
	// 无目录任务的 project_key 是空串 —— 那是一个**真实的键**（"这个人手上不带目录的
	// 那摊活"），不是"没有键"：监听某群消息的 Worker 同样需要记得自己监听哪个群。
	// 所以空 project_key 也编码进键里，用 ∅ 占位（不能用空串 —— 那会让
	// WithWorkerSlotKey 当成"没设"而丢掉长驻）。
	seedGoalSuffix := ""
	if IsFreshLoopTicket(tk) {
		// 纯净循环 Worker：禁热驻槽复用 + 禁跨任务记忆注入（dispatcher 消费此标记）。
		ctx = tool.WithFreshLoopWorker(ctx, true)
		// 用显式交接文档替代跨轮记忆：下一轮全新 Bot 只读盘上代码 + HANDOFF.md 就能接手。
		seedGoalSuffix = "\n\n【纯净循环·交接协议（硬约束）】\n" +
			"你是一个全新的执行者，没有任何前序对话记忆；项目的共享成果全部在当前工作目录的文件里。\n" +
			"- 开工：先看工作目录下的 HANDOFF.md（存在则读）与目录结构，快速定位现状，不要推倒重来，不要从零重做已完成的部分。\n" +
			"- 交付前必须更新工作目录下的 HANDOFF.md：写清已实现模块与文件清单、运行/预览方式、已跑过的验证命令与结果、未完成的缺口与下一轮建议。这是下一轮全新 Bot 唯一的记忆载体（除工单验收意见外）。\n" +
			"- 全程无人值守：不要调用 ask_user 等人工审批，自行按最常见工程约定决策并继续做完。\n" +
			"- 视觉/游戏验收：本机 ui_preview 浏览器工具已预挂可用（直接调 ui_preview__browser_navigate 即可，工具桥会自动把 Windows file:///D:/... 路径换算成容器 /workspace 路径）；打开后可用 ui_preview__browser_take_screenshot 截图、ui_preview__browser_console_messages 读控制台报错。\n" +
			"- 命令行环境：RunCommand 在 Windows 下由 Git Bash 执行（用 Unix 语法和正斜杠路径，不要写 PowerShell 的 2>$null / Get-ChildItem）。系统会拦截前台常驻服务器（python -m http.server 等），不要前台跑它；本游戏是纯静态文件，直接用浏览器打开 index.html 即可。"
	} else if IsProjectGroupTicket(tk) {
		// 项目群自治：通用专家跨工单复用（同专家+同项目目录 = 同一热驻实例，记忆连续）。
		ctx = tool.WithProjectGroupWorker(ctx, true)
		// 槽键按工作目录（不往祖先 .git 爬）：同一项目目录内的工单与群回话共用同一热驻实例。
		key := ProjectGroupSlotKey(tk.BotID, tk.WorkDir)
		ctx = tool.WithWorkerSlotKey(ctx, key)
		seedGoalSuffix = e.projectGroupSeedSuffix(tk)
	} else if r, ok := e.disp.(team.WorkerHotResidentReporter); ok && r.WorkerHotResidentEnabled() {
		key := tk.BotID + "@" + projectKeyPart(tk.ProjectKey)
		ctx = tool.WithWorkerSlotKey(ctx, key)
	}

	if IsAcceptanceTicket(tk) {
		ctx = tool.WithFreshLoopWorker(ctx, true)
		seedGoalSuffix = "\n\n【纯净循环·独立验收员硬纪律（只读核验）】\n" +
			"你是独立验收员，职责只有「运行验证 + 如实报告」，**严禁修改或重写任何业务代码文件**（不要用 WriteFile/EditFile 改 js/、index.html 等产物）。\n" +
			"- 你可以写自己的临时测试脚本（如 tests/verify_*.js）和验收报告（如 .bma/reports/<本工单号>-acceptance.md），用 node 跑测试，用 ui_preview__browser_*（已预挂）打开游戏截图/读控制台报错。\n" +
			"- 写报告/测试脚本是你被明确授权的产出动作；建议核验到一半先落一次报告草稿，最后更新终稿，再交终答。\n" +
			"- 发现 bug 不要自己修（下一轮开发 Bot 会修），写进终答报告：每条 bug 包含【现象/复现步骤/期望行为/实际行为/严重程度】，以及哪些验收项通过、哪些不通过。\n" +
			"- 时限紧：最多花 8-10 分钟核验，跑完核心自测和浏览器冒烟就立即交报告，不要无限深挖。\n"
	}

	if tk.GroupID != "" {
		ctx = tool.WithGroupID(ctx, tk.GroupID)
	}
	if tk.SessionID != "" {
		// 受控派发的父身份固定为该项目路由顶层（Meta 角色），保证 CanCall 通过；
		// Lead Bot 只是业务上的派工发起者，工具上下文里的 AgentID 不可作为 Meta 派发者。
		ctx = tool.WithAgentID(ctx, tk.SessionID)
	}
	agentID, derr := e.disp.DispatchWorkerTask(ctx, team.AutoTaskSpec{
		SessionID: tk.SessionID,
		// TaskID/AttemptID 用 ticket 维度：受控入口要求两者非空做 fence。
		TaskID: tk.ID, AttemptID: attemptID,
		RoleID: roleID, Domain: botDisplayName(spec, tk.BotID),
		Task: seed + seedGoalSuffix, Responsibility: responsibility,
		Mode: "execute", Acceptance: acceptance,
		// Bot 模式四字段（本批扩展的正是它们）
		WorkDir: tk.WorkDir, ProjectKey: tk.ProjectKey,
		BotID: tk.BotID, ParentTicketID: tk.ParentID,
		// 单次尝试时限取 Bot 声明（侦察类 5 分钟 / 速修类 10 分钟）：以前挂在
		// 固定角色的 spec_exempt 上，Bot 不再映射角色后必须显式传，否则配置存了
		// 却不生效（2026-12-04 补齐）。
		WallClockMin: specWallClock(spec),
	})

	if derr != nil {
		msg := derr.Error()
		_ = store.FinishTicketAttempt(ctx, e.core.db, attemptID, "failed", msg, 0)
		_ = store.SetTicketLastError(ctx, e.core.db, tk.ID, msg)
		// 派工失败 → failed（不自动重试，见函数注释）
		if _, terr := e.core.Transition(ctx, TransitionRequest{
			TicketID: tk.ID, To: ticket.StatusFailed, Actor: ticket.ActorBot,
			ActorID: tk.BotID, Note: "派工失败: " + msg,
		}); terr != nil {
			log.Printf("[superagent] executor: ticket=%s dispatch failed and transition failed: %v", tk.ID, terr)
		}
		return &RunResult{TicketID: tk.ID, AttemptID: attemptID, AttemptNo: attemptNo,
			Status: ticket.StatusFailed}, derr
	}

	// 预算基线：此刻会话累计用量作为本次尝试的起点，完成时求差。
	e.markUsageBaseline(tk.SessionID, attemptID)

	if IsProjectGroupTicket(tk) && e.ProjectGroupMountScopeFn != nil {
		e.ProjectGroupMountScopeFn(agentID)
		e.ProjectGroupMountScopeFn(ProjectGroupSlotKey(tk.BotID, tk.WorkDir))
	}

	// 回填 agent 绑定（失败不致命：attempt 已存在，只是缺 agent_id）。
	if err := store.AttachAttemptAgent(ctx, e.core.db, attemptID, agentID); err != nil {
		log.Printf("[superagent] executor: ticket=%s attach agent %s: %v", tk.ID, agentID, err)
	}

	// 注意：这里**不等 Worker 跑完**。派工是异步的，Worker 在后台跑，
	// 完成经 completion hook 回到 Core 把工单推到 pending_acceptance。
	// 同步等待会把 HTTP 请求挂住几分钟（基线：M 档 11–15 分钟）。
	return &RunResult{TicketID: tk.ID, AttemptID: attemptID, AttemptNo: attemptNo,
		AgentID: agentID, Status: ticket.StatusRunning}, nil
}

// FinishAttempt 收尾一次尝试并推动工单到待验收/失败。
//
// 由 Worker 完成回调调用（装配期接 subagent 的完成通知）。
// 这是**唯一**把工单从 running 推向 pending_acceptance 的地方。
func (e *Executor) FinishAttempt(ctx context.Context, ticketID, attemptID, summary string, spentTokens int64, runErr error) error {
	if e == nil || e.core == nil {
		return ErrExecutorNotReady
	}
	if runErr != nil {
		msg := runErr.Error()
		_ = store.FinishTicketAttempt(ctx, e.core.db, attemptID, "failed", msg, spentTokens)
		_ = store.SetTicketLastError(ctx, e.core.db, ticketID, msg)
		if spentTokens > 0 {
			_ = store.AddTicketSpent(ctx, e.core.db, ticketID, spentTokens)
		}
		_, terr := e.core.Transition(ctx, TransitionRequest{
			TicketID: ticketID, To: ticket.StatusFailed, Actor: ticket.ActorBot,
			ActorID: "worker", Note: "执行失败: " + msg,
			Detail: map[string]any{"attempt_id": attemptID},
		})
		return terr
	}

	if err := store.FinishTicketAttempt(ctx, e.core.db, attemptID, "done", summary, spentTokens); err != nil {
		return fmt.Errorf("executor: finish attempt: %w", err)
	}
	if spentTokens > 0 {
		_ = store.AddTicketSpent(ctx, e.core.db, ticketID, spentTokens)
	}
	// 完成 → 待验收（**不是** done：执行完成不等于验收入账）
	_, err := e.core.Transition(ctx, TransitionRequest{
		TicketID: ticketID, To: ticket.StatusPendingAcceptance, Actor: ticket.ActorBot,
		ActorID: "worker", Note: "执行完成，等待验收",
		Detail: map[string]any{"attempt_id": attemptID, "summary": truncate(summary, 500)},
	})
	return err
}

// FinishAttemptByStatus 按执行内核回写的终态收尾一次工单尝试（B3）。
//
// 与 FinishAttempt 的分工：FinishAttempt 接 error（Run 自己的派工失败路径）；
// 本函数接子 Agent 的终态字符串（done / unverified / failed / cancelled），由 bootstrap
// 经 Dispatcher.WithTicketFinisher 接入——这是让「Worker 干完 → 工单待验收」闭合的那一刀。
//
// 双重 fence：
//   - 工单必须还在执行态（running / discussing / awaiting_router）。已退回返工、已取消、
//     已验收的工单不再接受这次完成——否则迟到的回调会把新一轮尝试或终态改回去；
//   - attempt_id 必须是工单当前尝试号。「旧尝试只标不删」，但旧尝试的完成不许驱动新尝试。
//
// 被 fence 掉时仍然收尾 attempt 行（保留真实执行轨迹），只是不推动工单状态。
//
// artifacts 由 dispatcher 从 ReactResult 透传过来（Worker 的 ShowArtifact 产出），
// 只进回执 detail 供报告卡渲染，不写库、不参与状态判定。变参保持旧调用方零改动。
func (e *Executor) FinishAttemptByStatus(ctx context.Context, b team.TaskBinding, status, summary, errText string, artifacts ...tool.Artifact) error {
	if e == nil || e.core == nil {
		return ErrExecutorNotReady
	}
	ticketID := strings.TrimSpace(b.TaskID)
	attemptID := strings.TrimSpace(b.AttemptID)
	if ticketID == "" || attemptID == "" {
		return fmt.Errorf("executor: finish requires task_id and attempt_id")
	}

	tk, err := e.core.Get(ctx, ticketID)
	if err != nil {
		return err
	}
	cur := ticket.Status(tk.Status)
	executing := cur == ticket.StatusRunning || cur == ticket.StatusDiscussing || cur == ticket.StatusAwaitingRouter
	attemptStatus := attemptStatusFor(status)
	spent := e.takeSpent(tk.SessionID, attemptID)
	if !executing || attemptID != fmt.Sprintf("%s-a%d", ticketID, ticket.Ticket{AttemptNo: tk.AttemptNo}.EffectiveAttemptNo()) {
		// 迟到的完成：只收尾 attempt 行，不碰工单。
		if err := store.FinishTicketAttempt(ctx, e.core.db, attemptID, attemptStatus, summary, spent); err != nil {
			log.Printf("[superagent] executor: ticket=%s attempt=%s stale finish: %v", ticketID, attemptID, err)
		}
		return nil
	}

	if err := store.FinishTicketAttempt(ctx, e.core.db, attemptID, attemptStatus, summary, spent); err != nil {
		// attempt 行缺失（进程重启后丢行等）不阻断状态推进：工单状态才是业务权威。
		log.Printf("[superagent] executor: ticket=%s attempt=%s finish: %v", ticketID, attemptID, err)
	}
	if spent > 0 {
		// 预算记账（批次 B6 只累计；硬闸在批次 I）。失败不阻断状态推进。
		if err := store.AddTicketSpent(ctx, e.core.db, ticketID, spent); err != nil {
			log.Printf("[superagent] executor: ticket=%s add spent %d: %v", ticketID, spent, err)
		}
	}

	detail := map[string]any{"attempt_id": attemptID, "summary": truncate(summary, 500)}
	if spent > 0 {
		detail["spent_tokens"] = spent
	}
	// 常驻任务（S6，2026-12-06）：**不进待验收**。
	//
	// 它没有"交付"这个动作——跑着就是它的正常状态。LLM 轮次自然结束只说明
	// "这一轮说完了"，下一轮由周期唤醒/事件驱动接着跑。把它推到 pending_acceptance
	// 会让用户以为任务结束了，而它其实还在监听。
	//
	// 只有真正的失败才改变状态（failed 需要有人看）；done/cancelled 一律留在 running
	// （cancelled 由显式停止走 /stop 的 running → stopped 边）。
	if tk.TicketKind == string(ticket.KindResident) && (status == "done" || status == "unverified" || status == "cancelled") {
		log.Printf("[superagent] executor: ticket=%s 常驻任务本轮结束（status=%s），保持 running 等待下一轮", ticketID, status)
		return nil
	}

	// 报告卡只展示摘要，先做路径去重/截断，避免把 Worker 整轮中间稿倒进回执。
	notice := e.noticeFor(tk, status, summary, errText, attemptID, capReportArtifacts(artifacts, reportArtifactsMax))
	switch status {
	case "done", "unverified":
		note := "执行完成，等待验收"
		if status == "unverified" {
			detail["unverified"] = true
			note = "执行完成（未通过机器验收），等待人工验收"
		}
		_, terr := e.core.Transition(ctx, TransitionRequest{
			TicketID: ticketID, To: ticket.StatusPendingAcceptance, Actor: ticket.ActorBot,
			ActorID: "worker", Note: note, Detail: detail, Outbox: notice,
		})
		if terr == nil && IsProjectGroupTicket(tk) && e.ProjectGroupFinishHook != nil {
			e.ProjectGroupFinishHook(context.WithoutCancel(ctx), tk, "pending_acceptance", summary, "")
		}
		return terr
	case "cancelled":
		_, terr := e.core.Transition(ctx, TransitionRequest{
			TicketID: ticketID, To: ticket.StatusCancelled, Actor: ticket.ActorBot,
			ActorID: "worker", Note: "执行已取消", Detail: detail, Outbox: notice,
		})
		return terr
	default: // failed
		msg := strings.TrimSpace(errText)
		if msg == "" {
			msg = "执行失败（内核未给出原因）"
		}
		_ = store.SetTicketLastError(ctx, e.core.db, ticketID, msg)
		_, terr := e.core.Transition(ctx, TransitionRequest{
			TicketID: ticketID, To: ticket.StatusFailed, Actor: ticket.ActorBot,
			ActorID: "worker", Note: "执行失败: " + msg, Detail: detail, Outbox: notice,
		})
		if terr == nil && IsProjectGroupTicket(tk) && e.ProjectGroupFinishHook != nil {
			e.ProjectGroupFinishHook(context.WithoutCancel(ctx), tk, "failed", summary, msg)
		}
		return terr
	}
}

// attemptStatusFor 把内核终态映回 ticket_attempts.status（保留 unverified/cancelled 的区别，便于审计）。
func attemptStatusFor(status string) string {
	switch status {
	case "done", "unverified", "cancelled":
		return status
	default:
		return "failed"
	}
}

// projectKeyPart 把 project_key 编码进复用键。空（无目录任务）用 ∅ 占位——
// 它必须区别于"没设"（那是配置漏了），见调用处注释。
func projectKeyPart(pk string) string {
	if strings.TrimSpace(pk) == "" {
		return "∅"
	}
	return pk
}

// buildSeedGoal 拼 Worker 的种子目标。
//
// 返工时把上轮结果与用户意见一起给进去，否则 Worker 会从零开始重做一遍，
// 拿不到"哪里不对"的信息——那等于把返工退化成重摇。
func buildSeedGoal(goal, seed string) string {
	goal = strings.TrimSpace(goal)
	seed = strings.TrimSpace(seed)
	if seed == "" {
		return goal
	}
	return goal + "\n\n---\n补充要求（本次尝试必须满足）：\n" + seed
}

// botDisplayName Bot 展示名，回退到 BotID，再回退到角色名。
func botDisplayName(spec *bot.BotSpec, botID string) string {
	if spec != nil && strings.TrimSpace(spec.Name) != "" {
		return spec.Name
	}
	if strings.TrimSpace(botID) != "" {
		return botID
	}
	return "执行者"
}

// truncate 按 rune 截断（避免切坏多字节字符）。
func truncate(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

// specWallClock Bot 声明的单次尝试时限（分钟）；roster 缺该 Bot 时为 0（用全局默认）。
func specWallClock(spec *bot.BotSpec) int {
	if spec == nil || spec.WallClockMin <= 0 {
		return 0
	}
	return spec.WallClockMin
}

// markUsageBaseline 记录本次尝试开跑时的会话累计用量（完成时求差）。
func (e *Executor) markUsageBaseline(sessionID, attemptID string) {
	if e == nil || e.usage == nil || sessionID == "" || attemptID == "" {
		return
	}
	in, out := e.usage(sessionID)
	e.baselineMu.Lock()
	e.baseline[attemptID] = in + out
	e.baselineMu.Unlock()
}

// takeSpent 取出本次尝试消耗的 token（session 累计 - 基线），并清掉基线。
// 没有基线（进程重启后完成回调、或未注入 usage）时返回 0——宁可少记，
// 也不把整段会话历史算进这一单（那会让预算闸早早误触发）。
func (e *Executor) takeSpent(sessionID, attemptID string) int64 {
	if e == nil || e.usage == nil || sessionID == "" || attemptID == "" {
		return 0
	}
	e.baselineMu.Lock()
	base, ok := e.baseline[attemptID]
	delete(e.baseline, attemptID)
	e.baselineMu.Unlock()
	if !ok {
		return 0
	}
	in, out := e.usage(sessionID)
	delta := (in + out) - base
	if delta <= 0 {
		return 0
	}
	return delta
}

// noticeFor 组装工单回执。
//
// 2026-12-07 修：此前要求 `tk.GroupID != ""` 才发回执。而**单 Worker 任务根本不建群**
// （群只用于多 Worker 协作），于是路由派出去之后就再也收不到完成报告——
// 路由页永远停在「已派 X 了，它正在做」，用户看到的就是一句回复就完事。
// 现在只要求有目标会话（`tk.SessionID`），群回执变成“回执的一种场景”而不是门槛。
//
// 文案刻意短：群聊里一条长消息会挤掉上下文。详细过程在工单详情与 attempt 行里。
func (e *Executor) noticeFor(tk *store.TicketRow, status, summary, errText, attemptID string, artifacts []tool.Artifact) *store.OutboxRow {
	// 项目群自治：交付回执直接发到项目群 @ Lead（由 ProjectGroupFinishHook 处理），
	// 不再往路由会话发件箱塞回执——避免路由被几十条工单回执反复唤醒并塞满上下文。
	if tk != nil && IsProjectGroupTicket(tk) {
		return nil
	}
	if e == nil || tk == nil || strings.TrimSpace(tk.SessionID) == "" {
		return nil
	}
	if e.core == nil || e.core.db == nil {
		return nil
	}
	title := strings.TrimSpace(tk.Title)
	if title == "" {
		title = tk.Goal
	}
	var text string
	switch status {
	case "done", "unverified":
		head := "【工单完成·待验收】" + truncate(title, 80)
		if status == "unverified" {
			head = "【工单完成·待验收（未过机器验收）】" + truncate(title, 80)
		}
		text = head
		if s := strings.TrimSpace(summary); s != "" {
			text += "\n" + truncate(s, 600)
		}
		text += "\n验收：/accept " + tk.ID + " 通过；/return " + tk.ID + " 原因 退回返工"
	case "cancelled":
		text = "【工单已取消】" + truncate(title, 80)
	default:
		text = "【工单失败】" + truncate(title, 80)
		if s := strings.TrimSpace(errText); s != "" {
			text += "\n原因：" + truncate(s, 400)
		}
		text += "\n重摇：/status " + tk.ID + " 查看，或让总管 reroll_ticket"
	}
	// detail 是给界面渲染报告卡的结构（S2，2026-12-06）：给它跳转目标与元信息，
	// 不要让它去解析上面那段给人读的文案。brief = 报告首行（Worker 报告约定的
	// 「结论：…」，缺失时退回标题），meta 从 summary 的固定行前缀里抽。
	//
	// report（2026-12-07 补充）：设计稿 C 屏的报告卡正文是三行细节（改了哪些文件、
	// 新增了什么、测了什么）——此前 detail 只有一句 brief，前端只能渲一句，
	// 与设计稿差一大截。这里是**已剥掉结论行与元信息行之后的正文**，
	// 保持 Worker 自己的分行（前端按行渲染，不自己猜结构）。
	detail := map[string]any{
		"ticket_id":  tk.ID,
		"bot_id":     tk.BotID,
		"attempt_id": attemptID,
		"status":     status,
		"title":      title,
		"brief":      reportBrief(summary, title),
	}
	if name := e.botName(tk.BotID); name != "" {
		detail["bot_name"] = name
	}
	if body := reportBody(summary); body != "" {
		detail["report"] = body
	}
	if m := reportMeta(summary); len(m) > 0 {
		detail["meta"] = m
	}
	// 可视成果（图/视频/音频/HTML）：ReportCard/RouterTurn 据此渲染产物链接。
	// 只带工作区相对路径与标题，不带二进制（与 ShowArtifact 的契约一致）。
	if len(artifacts) > 0 {
		detail["artifacts"] = artifacts
	}
	payload, _ := json.Marshal(map[string]any{
		"text": text, "ticket_id": tk.ID, "title": title,
		"status": status, "attempt_id": attemptID,
		"detail": detail,
	})
	return &store.OutboxRow{
		ID: outboxID(tk.ID, attemptID, status), Owner: tk.Owner,
		SessionID: tk.SessionID, GroupID: tk.GroupID, TicketID: tk.ID,
		Kind: "group_notice", Payload: payload,
	}
}

// projectGroupSeedSuffix 项目群复用型专家的任务注入：项目简报 + 群协作规则 + 验收标准。
func (e *Executor) projectGroupSeedSuffix(tk *store.TicketRow) string {
	var b strings.Builder
	b.WriteString("\n\n【项目群协作·专家任务规则（硬约束）】\n")
	b.WriteString("- 你是一个可被多个项目复用的领域专家，你的职责固定，但本次只为当前项目服务；项目特定的文件、结论、坑都写在工作目录和群里，不要臆测其它项目的旧经验。\n")
	b.WriteString("- 沟通在项目群进行：有任何接口/需求/进度问题或交付说明，优先用 group_speak(text, mentions) 发到项目群（@ 项目负责人或相关同事，被 @ 的人必须回你）。也可以用 group_history 查看群里最近消息。\n")
	b.WriteString("- 遇到无法确认的需求/取舍问题：先 group_speak 在群里问（@ 项目负责人或相关人）；若属于阻断本任务动手的问题，调 ticket_discuss(action=pause, ticket_id=本单号, reason=问题) 把本任务暂停在讨论态（只读讨论），不要边猜边写。群里确认后 Lead 或用 ticket_discuss(action=resume) 恢复。\n")
	b.WriteString("- 交付前务必在工作目录维护/更新项目说明（如 HANDOFF.md 或 README），写清本次改了什么、怎么验证、已知问题；然后给出清晰的终答（系统会自动把报告发回群里请 Lead 验收）。\n")
	b.WriteString("- 全程不要调用 ask_user 直接打扰用户：所有未确认问题走「先群里讨论 → 解决不了 escalate_to_router 给路由问用户」。\n")
	if IsGroupAcceptorTicket(tk) {
		b.WriteString("- 【你是独立验收员】只负责运行测试、核验产物与如实报告，严禁修改业务代码（可在 tests/ 或 .bma/reports/ 下写验收脚本/报告）。结论开头明确写「验收通过」或「验收不通过」并列出缺陷清单。\n")
	}
	if e.ProjectGroupBriefFn != nil {
		if brief := e.ProjectGroupBriefFn(context.Background(), tk); brief != "" {
			b.WriteString("\n" + brief)
		}
	}
	return b.String()
}
