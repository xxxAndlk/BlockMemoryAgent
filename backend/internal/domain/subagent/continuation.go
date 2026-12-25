package subagent

// continuation.go B-11 执行连续性（首版）：
//   - 系统触限（context_threshold/iteration_limit）生成检查点；
//   - 进程内同 Agent ID 自动续跑，父子等待不升级为整会话人工暂停；
//   - 任务级累计续跑次数、无进展、总墙钟、Team token 熔断；
//   - 同任务防重派守卫（可恢复节点存在时拒绝新建实例）。
//
// 明确不做：用户暂停/审批/澄清/权限/硬预算/不确定副作用不自动恢复；
// 不伪造用户“继续”；不重置 Team 预算与原始总截止时间。跨进程恢复默认关闭。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/blockmemory/agent/backend/internal/agent"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/blockmemory/agent/backend/internal/board"
	"github.com/blockmemory/agent/backend/internal/domain/orchestrator"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/mailbox"
	"github.com/blockmemory/agent/backend/internal/team"
)

// 自动续跑模式。
const (
	AutoResumeOff     = "off"
	AutoResumeShadow  = "shadow"
	AutoResumeEnforce = "enforce"
)

// ErrResumableTaskExists 同任务已有可恢复实例，拒绝新建（B-11 防重派）。
var ErrResumableTaskExists = fmt.Errorf("resumable task already exists")

// WithAutoDispatchRoles 设置 C-03 自动调度允许的角色（固定叶角色，冷启动）。
func (d *Dispatcher) WithAutoDispatchRoles(roles []string) *Dispatcher {
	d.autoDispatchRoles = map[string]bool{}
	for _, r := range roles {
		if r = strings.TrimSpace(r); r != "" {
			d.autoDispatchRoles[r] = true
		}
	}
	return d
}

// isControlledDispatchTarget 判定角色能否作为受控派发（工单执行）的目标。
//
// 这道门禁真正要拒绝的是**会话顶层编排者**，不是"所有编排者类型"：
//   - Meta 类型：旧 meta 与总管 `bot_router`，由用户/网关驱动，不该被当成执行者派活；
//   - 合成的 domain 角色（ID 恰为 "domain"）：会话顶层直跑形态。
//
// Bot 的合成角色（`bot:<id>`）**虽然是 domain 类型**，却是工单的执行单元——
// 2026-12-02 把 Bot 定为 domain（D26）之后，原先按 IsOrchestratorRole 判定的门禁
// 会把自己的执行单元挡在门外，工单永远派不出去。
//
// 叶子角色（fixed/dynamic）照旧放行。
func (d *Dispatcher) isControlledDispatchTarget(roleID string) bool {
	if roleID == "" {
		return false
	}
	if d.registry == nil {
		// 无注册表时没有类型信息，只能按 ID 保守拒绝两个内置顶层角色。
		return roleID != "meta" && roleID != "domain" // rolid-ok: nil registry 时的兜底
	}
	return !d.registry.IsSessionTopOrchestrator(roleID)
}

// DispatchWorkerTask Bot 模式工单派发入口（2026-12-02，D27）。
//
// 与 DispatchBoundTask 共用 dispatchOne 主链：权限门（CanCall）、工具硬门、并发池、
// 树登记、台账、attempt 终态回写，一样不少。差别只有一类——**不做「按 domain 类型
// 生效」的编排续作**。Bot 是 domain 类型（D26），下面这些规则本来会落到每一张工单上，
// 而它们全是写给 LLM 编排者看的（拒绝文案在教调用方怎么改口），工单执行器读不了，
// 被拒一次这张工单就 failed：
//
//   - 允许名单 autoDispatchRoles：C-03 给固定叶角色冷启动用的，按角色 ID 枚举；
//     Bot 的运行时角色 ID 是 bot:<id>，名单里永远没有它（线上配置
//     auto_dispatch_roles: [code_assistant, test_assistant, scout] 下任何 Bot 都派不出去）。
//   - 依赖门 / 同父同名活跃查重 / 热驻槽复用守卫 / 热驻派发：见 dispatchOne 里的
//     isWorker 分支。并发上限的权威在工单侧（Bot.max_parallel），不在同名查重；
//     热驻槽沿上一单的会话续作，与一单一隔离相悖，且不处理工单绑定。
//
// 旧调用方（ReadyScheduler 的 C-03 路径）走 DispatchBoundTask，行为不变。
func (d *Dispatcher) DispatchWorkerTask(ctx context.Context, spec team.AutoTaskSpec) (string, error) {
	return d.dispatchBound(ctx, spec, true)
}

// DispatchBoundTask C-03 受控自动派发入口：只接受冻结任务契约 + task/attempt 绑定，
// 不走调用方临时提权；沿用 dispatchOne 的权限/预算/并发/树/台账。
func (d *Dispatcher) DispatchBoundTask(ctx context.Context, spec team.AutoTaskSpec) (string, error) {
	return d.dispatchBound(ctx, spec, false)
}

func (d *Dispatcher) dispatchBound(ctx context.Context, spec team.AutoTaskSpec, worker bool) (string, error) {
	roleID := strings.TrimSpace(spec.RoleID)
	// 只允许执行型角色：**会话顶层编排者**不参与受控自动派发。
	// 2026-12-01：从 ID 白名单改为按类型判定——Bot 模式的顶层编排角色 ID 任意命名，
	// 旧的 ID 比较会让它绕过本门禁被自动派发成终端执行者。
	// 2026-12-02（D26）：Bot 定为 domain 类型后不能再用 IsOrchestratorRole——那会把
	// 工单的执行单元自己挡在门外。改用 Registry.IsSessionTopOrchestrator
	// （会话顶层：Meta 类型 + 内置合成的 domain，Bot 不在其中）。
	if !d.isControlledDispatchTarget(roleID) {
		return "", fmt.Errorf("auto dispatch: role %q not allowed (executor roles only)", roleID)
	}
	// 允许名单只约束 C-03 的固定叶角色冷启动（见 DispatchWorkerTask）。
	if !worker && len(d.autoDispatchRoles) > 0 && !d.autoDispatchRoles[roleID] {
		return "", fmt.Errorf("auto dispatch: role %q not in allowed set", roleID)
	}
	// Bot 模式（2026-12-02）：WorkDir 非空时注入 ctx，让本次尝试在工单自己的工作目录里执行。
	// 只在非空时注入——空值保持既有行为（回落 Dispatcher 默认目录），
	// 这样扩展不会改变 C-03/C-06 现有调用方的语义。
	//
	// 无目录任务（S1，2026-12-06）：**工单派发（worker=true）且目录为空**与
	// “没设目录”是两回事——前者是用户明确要一个不碰文件的任务（监昕类），
	// 不能静默回落到进程 cwd。用 WithNoWorkDir 显式标记，Registry 据此拒掉
	// 一切解析路径/起子进程的工具。C-03 固定叶角色（worker=false）不受影响：
	// 它们仍走旧语义（空目录 = 回落默认目录）。
	if wd := strings.TrimSpace(spec.WorkDir); wd != "" {
		ctx = tool.WithWorkDir(ctx, wd)
	} else if worker {
		ctx = tool.WithNoWorkDir(ctx)
	}
	binding := &team.TaskBinding{
		SessionID: spec.SessionID, PlanVersion: spec.PlanVersion,
		TaskID: spec.TaskID, AttemptID: spec.AttemptID, Risk: spec.Risk, Acceptance: spec.Acceptance,
		// Bot 模式：BotID 进绑定，供 attempt 终态回写时落到正确的 Bot 账上。
		// ProjectKey 同样透传，结算时按它选记忆作用域。
		BotID: spec.BotID, ProjectKey: spec.ProjectKey, ParentTicketID: spec.ParentTicketID,
		// 工单入口（DispatchWorkerTask，worker=true）标记来源，供终态回写路由到
		// 工单执行器；C-03 受控派发（worker=false）保持 false。
		TicketDispatch: worker,
	}
	ctx = withTaskBinding(ctx, *binding)
	// Bot 自己声明的默认时限（以前挂在固定角色的 spec_exempt 上）。
	var wallClock time.Duration
	if worker && spec.WallClockMin > 0 {
		wallClock = time.Duration(spec.WallClockMin) * time.Minute
	}
	// Worker 长驻槽键（S3）：执行器按 (bot_id, project_key) 算好放在 ctx 里。
	//
	// 与 reuse_agent_id 的区别很重要：那个是"唤醒一个**已存在**的槽"（槽不在就报
	// not found），这里是"按这个键**新建或命中**槽"。Worker 第一次派活时槽压根
	// 不存在，用 reuse 语义会直接被拒。所以另走 opts.slotKey。
	slotKey := ""
	// 纯净循环 Worker 永不复用热驻槽：一单一新实例，跑完即退役。
	if worker && !tool.FreshLoopWorkerFromContext(ctx) {
		slotKey = tool.WorkerSlotKeyFromContext(ctx)
		// Worker 热驻槽未开启全局开关时，纯群自治工单仍按项目要求走热驻（见下）。
	}
	// projectGroup 工单允许按工单 ctx 强制启用热驻（即便全局 worker_hot_resident=false），
	// 以便通用专家在同一项目内连续接力多张单而不丢失项目上下文。
	if worker && tool.ProjectGroupWorkerFromContext(ctx) {
		if slotKey == "" {
			slotKey = tool.WorkerSlotKeyFromContext(ctx)
		}
	}
	id, res := d.dispatchOne(ctx, roleID, spec.Domain, spec.Task, spec.Responsibility,
		spec.Mode, spec.VerifyKind, spec.ToolsHint, spec.SkillsHint, nil, "", wallClock, "", "",
		&dispatchOpts{binding: binding, worker: worker, slotKey: slotKey})
	if res != nil {
		return "", fmt.Errorf("%s", res.Error)
	}
	return id, nil
}

// WithTicketFinisher 注入工单执行终态回写（B3，Bot 模式）。
//
// 与 WithAttemptFinisher 分开：那条写的是 C-03 的 dispatch_attempts 行，
// 这条写的是 SuperAgent 的 ticket_attempts 行 + 工单状态。两者由
// TaskBinding.TicketDispatch 分流，互不干扰。
func (d *Dispatcher) WithTicketFinisher(fn func(ctx context.Context, b team.TaskBinding, status, summary, errText string, artifacts []tool.Artifact)) *Dispatcher {
	d.ticketFinish = fn
	return d
}

// WithClaimFinisher 注入 C-06 自认领终态回写。
func (d *Dispatcher) WithClaimFinisher(fn func(ctx context.Context, b team.ClaimBinding, status, summary, resultID string)) *Dispatcher {
	d.claimFinish = fn
	return d
}

// DispatchClaimed C-06 受控执行入口：认领成功的冻结任务复用 dispatchOne，
// 权限/工具/预算/并发/树/台账全部沿用；claim 不绕过任何既有门。
func (d *Dispatcher) DispatchClaimed(ctx context.Context, claim team.Claim) (string, error) {
	roleID := strings.TrimSpace(claim.Task.RoleID)
	// 口径同 DispatchBoundTask：只拒会话顶层编排者，Bot 是执行单元。
	if !d.isControlledDispatchTarget(roleID) {
		return "", fmt.Errorf("self claim: role %q not allowed (executor roles only)", roleID)
	}
	if len(d.autoDispatchRoles) > 0 && !d.autoDispatchRoles[roleID] {
		return "", fmt.Errorf("self claim: role %q not in allowed set", roleID)
	}
	binding := &team.TaskBinding{
		SessionID: claim.SessionID, PlanVersion: claim.PlanVersion,
		TaskID: claim.TaskID, AttemptID: claim.AttemptID, AttemptNo: claim.AttemptNo,
		WorkerID: claim.WorkerID, SpecVersion: claim.SpecVersion, Risk: claim.Task.Risk,
		Acceptance: claim.Task.Acceptance,
	}
	ctx = withTaskBinding(ctx, *binding)
	id, res := d.dispatchOne(ctx, roleID, claim.Task.Domain, claim.Task.Task, claim.Task.Responsibility,
		claim.Task.Mode, claim.Task.VerifyKind, claim.Task.RequiredTools, nil, nil, "", 0, "", "",
		&dispatchOpts{binding: binding})
	if res != nil {
		return "", fmt.Errorf("%s", res.Error)
	}
	return id, nil
}

// WithAttemptFinisher 注入 C-03 attempt 终态回写。
func (d *Dispatcher) WithAttemptFinisher(fn func(ctx context.Context, attemptID, status, resultID, errText string)) *Dispatcher {
	d.attemptFinish = fn
	return d
}

// finishDispatchAttemptIfNeeded 把 C-03 绑定的 attempt 写成终态（done/unverified/failed）。
// C-06 自认领由 claimFinish 统一收口，这里跳过 WorkerID 非空的任务。
func (d *Dispatcher) finishDispatchAttemptIfNeeded(ctx context.Context, subAgentID, summary string, runErr error, artifacts ...tool.Artifact) {
	d.finishDispatchAttempt(ctx, subAgentID, summary, runErr, false, artifacts...)
}

func (d *Dispatcher) finishDispatchAttemptNow(ctx context.Context, subAgentID, summary string, runErr error, artifacts ...tool.Artifact) {
	d.finishDispatchAttempt(ctx, subAgentID, summary, runErr, true, artifacts...)
}

func (d *Dispatcher) finishDispatchAttempt(ctx context.Context, subAgentID, summary string, runErr error, force bool, artifacts ...tool.Artifact) {
	if d.attemptFinish == nil && d.ticketFinish == nil {
		return
	}
	bnd, ok := taskBindingFromContext(ctx)
	if !ok || bnd.AttemptID == "" || bnd.WorkerID != "" {
		return
	}
	// enforce 下由 runSubAgent 在验收门禁之后统一回写，避免“先 done 后拦截”。
	if !force && d.verificationPolicyMode == "enforce" {
		return
	}
	if errors.Is(runErr, errPaused) || errors.Is(runErr, errPartialReturn) {
		return
	}
	status := "done"
	switch {
	case runErr == nil:
		status = "done"
	case errors.Is(runErr, errUnverified), errors.Is(runErr, errVerifyMissing), errors.Is(runErr, errVisualEvidenceMissing):
		status = "unverified"
	case errors.Is(runErr, context.Canceled):
		status = "failed"
	default:
		status = "failed"
	}
	resultID := fmt.Sprintf("res-%s-%08x", subAgentID, fnvHash32(summary))
	errText := ""
	if runErr != nil {
		errText = runErr.Error()
	}
	// attemptFinish 只写 C-03 的 dispatch_attempts；未接线（auto_dispatch 关闭）时跳过，
	// 但工单回写仍须执行——两者不是同一个开关。
	if d.attemptFinish != nil {
		d.attemptFinish(ctx, bnd.AttemptID, status, resultID, errText)
	}
	// 工单入口（TaskBinding.TicketDispatch）额外回写工单 attempt 与状态：
	// 这是把 running 推到 pending_acceptance 的唯一路径（B3）。
	if d.ticketFinish != nil && bnd.TicketDispatch {
		d.ticketFinish(ctx, bnd, status, summary, errText, artifacts)
	}
}

// finishClaimIfNeeded 在 runSubAgentOnce 出口把认领结果写回 ClaimService。
// 暂停/部分返回不终结 claim；真正终态才 Complete/Fail。
func (d *Dispatcher) finishClaimIfNeeded(ctx context.Context, subAgentID, summary string, runErr error) {
	d.finishClaim(ctx, subAgentID, summary, runErr, false)
}

func (d *Dispatcher) finishClaimNow(ctx context.Context, subAgentID, summary string, runErr error) {
	d.finishClaim(ctx, subAgentID, summary, runErr, true)
}

func (d *Dispatcher) finishClaim(ctx context.Context, subAgentID, summary string, runErr error, force bool) {
	if d.claimFinish == nil {
		return
	}
	bnd, ok := taskBindingFromContext(ctx)
	if !ok || bnd.WorkerID == "" {
		return
	}
	// enforce 下由 runSubAgent 在验收门禁之后统一回写。
	if !force && d.verificationPolicyMode == "enforce" {
		return
	}
	if errors.Is(runErr, errPaused) || errors.Is(runErr, errPartialReturn) {
		return
	}
	status := "done"
	switch {
	case runErr == nil:
		status = "done"
	case errors.Is(runErr, errUnverified), errors.Is(runErr, errVerifyMissing), errors.Is(runErr, errVisualEvidenceMissing):
		status = "delivered-unverified"
	case errors.Is(runErr, context.Canceled):
		status = "cancelled"
	default:
		status = "failed"
	}
	resultID := fmt.Sprintf("res-%s-%08x", subAgentID, fnvHash32(summary))
	d.claimFinish(ctx, team.ClaimBinding{
		SessionID: bnd.SessionID, TaskID: bnd.TaskID, AttemptID: bnd.AttemptID,
		WorkerID: bnd.WorkerID, AttemptNo: bnd.AttemptNo, PlanVersion: bnd.PlanVersion,
		SpecVersion: bnd.SpecVersion,
	}, status, summary, resultID)
}

// continuationState 单实例的续跑状态（进程内）。
type continuationState struct {
	mu            sync.Mutex
	cp            team.ContinuationCheckpoint
	binding       *team.TaskBinding // 完整绑定快照：熔断终态仍需 Acceptance/Worker/PlanVersion。
	scheduled     bool
	blocked       bool
	blockedReason string
	seq           int
	deadline      time.Time
	digest        string
	noProgress    int
}

// normalization 默认模式（NewDispatcher 用 shadow，bootstrap 按配置覆盖）。
func normalizeAutoResumeMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case AutoResumeOff:
		return AutoResumeOff
	case AutoResumeEnforce:
		return AutoResumeEnforce
	default:
		return AutoResumeShadow
	}
}

// WithAutoResume 配置自动续跑（B-11）：模式 + 任务级累计次数 + 无进展上限。
func (d *Dispatcher) WithAutoResume(mode string, maxPerTask, noProgressLimit int) *Dispatcher {
	d.autoResumeMode = normalizeAutoResumeMode(mode)
	if maxPerTask > 0 {
		d.autoResumeMaxPerTask = maxPerTask
	}
	if noProgressLimit > 0 {
		d.autoResumeNoProgressLimit = noProgressLimit
	}
	return d
}

// continuationBudget 返回会话级累计续跑计数（root/domain/leaf 共享）。
func (d *Dispatcher) continuationBudget(sessionID string) *atomicCounter {
	v, _ := d.continuationBudgetCnt.LoadOrStore(sessionID, &atomicCounter{})
	return v.(*atomicCounter)
}

type atomicCounter struct {
	mu sync.Mutex
	n  int
}

func (c *atomicCounter) Inc() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	return c.n
}

func (c *atomicCounter) Load() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// TryInc 原子占用一次预算；达到上限返回 ok=false。
func (c *atomicCounter) TryInc(max int) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if max > 0 && c.n >= max {
		return c.n, false
	}
	c.n++
	return c.n, true
}

// TryConsumeAutoResume 供主 Agent 复用同一任务级续跑预算（root/domain/leaf 共享）。
func (d *Dispatcher) TryConsumeAutoResume(sessionID string) (int, bool) {
	if d == nil {
		return 0, true
	}
	return d.continuationBudget(sessionID).TryInc(d.autoResumeMaxPerTask)
}

// SetContinuationDeadline 用根任务原始截止时间预置会话 deadline（首次写入生效）。
func (d *Dispatcher) SetContinuationDeadline(sessionID string, deadline time.Time) {
	if d == nil || sessionID == "" || deadline.IsZero() {
		return
	}
	d.continuationDeadlines.LoadOrStore(sessionID, deadline)
}

// ContinuationDeadline 返回会话首次暂停时确定的原始总截止时间（所有派生节点共享）。
// 首次调用按 d.timeout 建立，后续调用不再延后。
func (d *Dispatcher) ContinuationDeadline(sessionID string) time.Time {
	if d == nil || sessionID == "" {
		return time.Time{}
	}
	budget := d.timeout
	if budget <= 0 {
		budget = 30 * time.Minute
	}
	v, _ := d.continuationDeadlines.LoadOrStore(sessionID, time.Now().Add(budget))
	return v.(time.Time)
}

// boundedResumeHistory 构造上下文续跑视图（B-11）：完整 History 仍持久保留，
// 但 context_threshold 恢复时只喂“任务前缀 + 近期尾部”，避免原样重放后立即再触限。
// iteration_limit 不压缩（只开启新迭代切片）。
func boundedResumeHistory(msgs []agent.ReactMessage, cause team.PauseCause) []agent.ReactMessage {
	const maxTokens = 100000
	const minTail = 8
	if cause != team.PauseContextThreshold || len(msgs) <= minTail {
		return msgs
	}
	prefixEnd := 0
	for prefixEnd < len(msgs) && msgs[prefixEnd].Role == "system" {
		prefixEnd++
	}
	firstUser := -1
	for i := prefixEnd; i < len(msgs); i++ {
		if msgs[i].Role == "user" {
			firstUser = i
			break
		}
	}
	if firstUser < 0 {
		return msgs
	}
	prefixEnd = firstUser + 1
	for prefixEnd < len(msgs) && msgs[prefixEnd].Role == "system" {
		prefixEnd++
	}
	tailStart := len(msgs) - minTail
	if tailStart < prefixEnd {
		return msgs
	}
	// 避免从孤立 tool 结果起刀（provider 需要 tool_call 配对）。
	for tailStart < len(msgs) && msgs[tailStart].Role == "tool" {
		tailStart++
	}
	compose := func(start int) []agent.ReactMessage {
		out := make([]agent.ReactMessage, 0, prefixEnd+1+len(msgs)-start)
		out = append(out, msgs[:prefixEnd]...)
		out = append(out, agent.ReactMessage{Role: "system", Content: "【续跑视图】为控制上下文已省略中间历史，完整历史仍持久保留；请基于当前任务与近期进度继续，不要重复已完成步骤。"})
		out = append(out, msgs[start:]...)
		return out
	}
	for tailStart > prefixEnd && agent.EstimateMessagesTokens(compose(tailStart)) > maxTokens {
		tailStart++
		for tailStart < len(msgs) && msgs[tailStart].Role == "tool" {
			tailStart++
		}
	}
	if tailStart <= prefixEnd {
		return msgs
	}
	return compose(tailStart)
}

// mergeContinuationHistory 把压缩续跑产生的新消息接回完整 canonical history。
// resumeView 只供模型读取，绝不能替代持久历史；runHistory 的前缀必须就是该视图。
func mergeContinuationHistory(fullMsgs, resumeView, runHistory []agent.ReactMessage) []agent.ReactMessage {
	if len(runHistory) < len(resumeView) {
		// 防御异常 Agent 实现：宁可返回其实际历史，也不能越界切片或伪造 canonical 前缀。
		return runHistory
	}
	out := make([]agent.ReactMessage, 0, len(fullMsgs)+len(runHistory)-len(resumeView))
	out = append(out, fullMsgs...)
	out = append(out, runHistory[len(resumeView):]...)
	return out
}

// pauseCauseOf 把 ReAct 触限原因映射到中立暂停原因；空值按上下文阈值兼容旧行为。
func pauseCauseOf(result agent.ReactResult) team.PauseCause {
	if result.PauseCause == "iteration_limit" {
		return team.PauseIterationLimit
	}
	return team.PauseContextThreshold
}

// progressDigest 计算确定性进展摘要：成功工具结果数 + 文件修改 + 末条正文 hash。
// 重复文本/重复计划不产生新证据，digest 不变。
func progressDigest(history []agent.ReactMessage) string {
	files := agent.FilesModifiedFromHistory(history)
	// 用成功工具输出的内容 hash 集合，而不是调用次数：重复相同空输出不算新进展。
	seen := map[string]bool{}
	for _, m := range history {
		if m.Role == "tool" && toolResultSuccess(m.Content) {
			seen[team.HashContextContent(m.Content)] = true
		}
	}
	hashes := make([]string, 0, len(seen))
	for h := range seen {
		hashes = append(hashes, h)
	}
	sort.Strings(hashes)
	last := agent.LastAssistantText(history)
	return team.HashContextContent(strings.Join(files, "\x00") + "|" + strings.Join(hashes, "\x00") + "|" + last)
}

func newExecutionRunID(agentID string) string {
	return fmt.Sprintf("%s-run-%d", agentID, time.Now().UnixNano())
}

func initialExecutionIdentity(ctx context.Context, agentID string) (taskID, attemptID, runID string) {
	if b, ok := taskBindingFromContext(ctx); ok {
		taskID, attemptID = b.TaskID, b.AttemptID
	}
	runID = newExecutionRunID(agentID)
	if taskID == "" {
		taskID = "legacy-task:" + runID
	}
	if attemptID == "" {
		attemptID = "legacy-attempt:" + runID
	}
	return taskID, attemptID, runID
}

// executionIdentityFor 从权威树读取当前执行身份。只有旧数据尚未登记身份时才生成
// legacy 三元组；消息日志不得脱离 Tree 自行猜测新 run，否则 UI 与控制面会分叉。
func (d *Dispatcher) executionIdentityFor(ctx context.Context, agentID string) (taskID, attemptID, runID string) {
	taskID, attemptID, runID = initialExecutionIdentity(ctx, agentID)
	sid := tool.SessionIDFromContext(ctx)
	if sid == "" || d.treeFn == nil {
		return taskID, attemptID, runID
	}
	tr := d.treeFn(sid)
	if tr == nil {
		return taskID, attemptID, runID
	}
	n, ok := tr.Get(agentID)
	if !ok || n.RunID == "" {
		return taskID, attemptID, runID
	}
	if n.TaskID != "" {
		taskID = n.TaskID
	}
	if n.AttemptID != "" {
		attemptID = n.AttemptID
	}
	return taskID, attemptID, n.RunID
}

// recordContinuationCheckpoint 记录一次系统暂停并发出 checkpointed 事件。
// Tree 是 task/run/checkpoint 的权威持久化载体；内存 continuationState 只保留进度与
// 防循环统计。旧数据没有执行身份时才生成兼容 run，正常派发在 Register 时已建立身份。
func (d *Dispatcher) recordContinuationCheckpoint(ctx context.Context, agentID, parentID, sid, ownerKind string, cause team.PauseCause, history []agent.ReactMessage, taskID, attemptID string) *continuationState {
	digest := progressDigest(history)
	runID := ""
	continuationSeq := 0
	if d.treeFn != nil && sid != "" {
		if tr := d.treeFn(sid); tr != nil {
			if n, ok := tr.Get(agentID); ok {
				runID = n.RunID
				continuationSeq = n.ContinuationSeq
				if n.TaskID != "" {
					taskID = n.TaskID
				}
				if n.AttemptID != "" {
					attemptID = n.AttemptID
				}
			}
		}
	}
	if runID == "" {
		runID = newExecutionRunID(agentID)
	}
	v, _ := d.continuationStates.LoadOrStore(agentID, &continuationState{})
	st := v.(*continuationState)
	st.mu.Lock()
	if continuationSeq > st.seq {
		st.seq = continuationSeq
	}
	cp := team.ContinuationCheckpoint{
		SessionID: sid, RunID: runID,
		ParentAgentID: parentID, AgentID: agentID, NodeID: agentID,
		TaskID: taskID, AttemptID: attemptID, OwnerKind: ownerKind, Cause: cause,
		HistoryVersion: int64(len(history)), ProgressDigest: digest,
		ContinuationSeq: st.seq, CreatedAt: time.Now(),
	}
	_ = cp.Normalize()
	// 原始总截止时间按会话共享：root/domain/leaf 首次暂停时建立，之后不再延后。
	if st.deadline.IsZero() {
		st.deadline = d.ContinuationDeadline(sid)
	}
	cp.OriginalDeadline = st.deadline
	if st.digest != "" && st.digest == digest {
		st.noProgress++
	} else {
		st.digest = digest
		st.noProgress = 0
	}
	st.cp = cp
	if b, ok := taskBindingFromContext(ctx); ok {
		bb := b
		st.binding = &bb
	}
	st.blocked = false
	st.blockedReason = ""
	// 新检查点意味着旧 run 已暂停/退出；必须复位 single-flight，旧批准不得跨检查点复用。
	st.scheduled = false
	st.mu.Unlock()
	if d.treeFn != nil && sid != "" {
		if tr := d.treeFn(sid); tr != nil {
			if _, err := tr.SetContinuationRequest(agentID, taskID, attemptID, runID, cp.CheckpointID, string(cause), cp.ContinuationSeq); err != nil {
				log.Printf("[subagent] continuation request persist failed: sub=%s err=%v", agentID, err)
			}
		}
	}
	d.emitContinuation(sid, agentID, "continuation_checkpointed", cp, map[string]any{
		"owner_kind": ownerKind, "history_version": cp.HistoryVersion, "progress_digest": digest,
		"decision": orchestrator.ContinuationPending,
	})
	return st
}

// scheduleContinuation 旧 run 退出后只发布“等待直接父 Agent 决策”。auto_resume
// 配置不再拥有恢复子 Agent 的权限；主 Meta 自身的自动续跑在 agent 包独立实现，不受影响。
func (d *Dispatcher) scheduleContinuation(_ context.Context, sid, agentID string) {
	v, ok := d.continuationStates.Load(agentID)
	if !ok {
		return
	}
	st := v.(*continuationState)
	st.mu.Lock()
	cp := st.cp
	st.mu.Unlock()
	if !team.AutoResumable(cp.Cause) {
		d.blockContinuation(sid, agentID, st, "cause_not_resumable")
		return
	}
	// 无论 off/shadow/enforce 都不得在这里恢复子 Agent。父 Agent 会收到 checkpoint/run，
	// 经 resume_agent 原子批准后才可启动；重复用户消息与重复调度都不会消耗续跑额度。
	d.blockContinuation(sid, agentID, st, "meta_decision_required")
}

// blockContinuation 标记不可自动续跑并发审计事件。
// 叶子节点同时通知父并释放未决计数，避免父永久等一个不会自动恢复的节点。
func (d *Dispatcher) blockContinuation(sid, agentID string, st *continuationState, reason string) {
	st.mu.Lock()
	cp := st.cp
	var binding *team.TaskBinding
	if st.binding != nil {
		bb := *st.binding
		binding = &bb
	}
	already := st.blocked
	st.blocked = true
	st.scheduled = false
	st.blockedReason = reason
	st.mu.Unlock()
	if already {
		return // 重复调度不得重复告警
	}
	d.emitContinuation(sid, agentID, "continuation_blocked", cp, map[string]any{"reason": reason})
	if cp.ParentAgentID == "" {
		return
	}
	if reason == "meta_decision_required" {
		// 叶子也保持 Paused：是否还有交付价值只能由其直接父 Agent 判断，不能由
		// 控制面偷偷标成 Unverified 并释放计数，否则父会在不知情时收到一份截断交付。
		if d.mailbox != nil {
			body := fmt.Sprintf("【系统通知｜等待父 Agent 决策】子 Agent %s 已触限暂停。\ncheckpoint_id=%s\nrun_id=%s\ntask_id=%s\nattempt_id=%s\n请评估已有进度：仍可交付则调用 resume_agent(agent_id, checkpoint_id, expected_run_id, reason)，无继续价值则 cancel_agent 放弃或自行接管。用户“继续”不会直接恢复该子 Agent。", cp.AgentID, cp.CheckpointID, cp.RunID, cp.TaskID, cp.AttemptID)
			if _, err := d.mailbox.Send(&mailbox.Message{
				From: "dispatcher", To: cp.ParentAgentID, Type: mailbox.MsgInfo,
				Subject: "子 Agent 等待续跑决策: " + cp.AgentID, Body: body,
			}); err != nil {
				log.Printf("[subagent] continuation decision notify failed: to=%s err=%v", cp.ParentAgentID, err)
			}
		}
		return
	}
	if cp.OwnerKind == "leaf" {
		d.blockLeafContinuationWithBinding(cp, binding)
		return
	}
	// 非可恢复原因的 domain 仍须让父知情，保留既有暂停处置出口。
	if d.mailbox != nil {
		if _, err := d.mailbox.Send(&mailbox.Message{
			From: "dispatcher", To: cp.ParentAgentID, Type: mailbox.MsgInfo,
			Subject: "系统自动续跑已停止: " + cp.AgentID,
			Body:    fmt.Sprintf("【系统通知】子 Agent %s 的自动续跑已停止（原因: %s）。节点仍为暂停态，已保留上下文与检查点；请当轮处置：resume_agent 续跑、cancel_agent 放弃，或重新规划。", cp.AgentID, reason),
		}); err != nil {
			log.Printf("[subagent] continuation blocked notify failed: to=%s err=%v", cp.ParentAgentID, err)
		}
	}
}

// blockLeafContinuation 叶子无自动恢复时按未验证交付收口，父可决定返工或接受。
func (d *Dispatcher) blockLeafContinuation(cp team.ContinuationCheckpoint) {
	d.blockLeafContinuationWithBinding(cp, nil)
}

func (d *Dispatcher) blockLeafContinuationWithBinding(cp team.ContinuationCheckpoint, binding *team.TaskBinding) {
	msg := fmt.Sprintf("子 Agent 触限暂停且无法自动续跑（原因: %s）。已保留上下文与检查点，未完成项需人工决定 resume_agent 或重派。", cp.Cause)
	ctx := tool.WithSessionID(context.Background(), cp.SessionID)
	if binding != nil {
		ctx = withTaskBinding(ctx, *binding)
	} else if cp.TaskID != "" {
		ctx = withTaskBinding(ctx, team.TaskBinding{SessionID: cp.SessionID, TaskID: cp.TaskID, AttemptID: cp.AttemptID})
	}
	domain := ""
	if d.treeFn != nil && cp.SessionID != "" {
		if t := d.treeFn(cp.SessionID); t != nil {
			if n, ok := t.Get(cp.NodeID); ok {
				domain = n.Domain
			}
		}
	}
	var history []agent.ReactMessage
	if d.msgStore != nil {
		history, _ = d.msgStore.LoadMessages(ctx, cp.NodeID)
	}
	result := agent.ReactResult{Text: msg, History: history}
	d.refreshVerificationReport(ctx, cp.ParentAgentID, domain, cp.NodeID, result, errVerifyMissing)
	d.boardUpdate(ctx, cp.ParentAgentID, domain, board.TaskUnverified, msg)
	if d.treeFn != nil && cp.SessionID != "" {
		if t := d.treeFn(cp.SessionID); t != nil {
			if n, ok := t.Get(cp.NodeID); ok && n.Status == orchestrator.StatusPaused {
				d.treeFinishStatus(ctx, cp.NodeID, msg, orchestrator.StatusUnverified, msg)
			}
		}
	}
	d.notifyTerminal(cp.NodeID, cp.ParentAgentID, msg, agent.FilesModifiedFromHistory(history))
	d.trackChildDone(cp.ParentAgentID)
	d.finishClaimNow(ctx, cp.NodeID, msg, errVerifyMissing)
	d.finishDispatchAttemptNow(ctx, cp.NodeID, msg, errVerifyMissing, result.Artifacts...)
}

// continuationPending 判断实例是否已有可自动恢复的待续跑。
func (d *Dispatcher) continuationPending(agentID string) bool {
	v, ok := d.continuationStates.Load(agentID)
	if !ok {
		return false
	}
	st := v.(*continuationState)
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.scheduled && !st.blocked
}

// clearContinuation 终结后清除状态（防止复活/新 attempt 复用旧检查点）。
func (d *Dispatcher) clearContinuation(agentID string) {
	d.continuationStates.Delete(agentID)
}

// findResumableDuplicate 同父同任务的可恢复实例（B-11 防重派）。
// 有 C-03 绑定时按 task_id 匹配，legacy 按 Domain 匹配。
func (d *Dispatcher) findResumableDuplicate(parentID, domain string, binding *team.TaskBinding) (string, bool) {
	if d.treeFn == nil || parentID == "" {
		return "", false
	}
	sid := parentID
	if i := strings.Index(parentID, "/"); i > 0 {
		sid = parentID[:i]
	}
	t := d.treeFn(sid)
	if t == nil {
		return "", false
	}
	for _, n := range t.Snapshot() {
		if n.ParentID != parentID || n.Status != orchestrator.StatusPaused {
			continue
		}
		v, ok := d.continuationStates.Load(n.ID)
		if !ok {
			continue
		}
		st := v.(*continuationState)
		st.mu.Lock()
		cp := st.cp
		pending := st.scheduled || st.cp.Cause != ""
		st.mu.Unlock()
		if !pending {
			continue
		}
		if binding != nil && binding.TaskID != "" {
			if cp.TaskID == binding.TaskID {
				return n.ID, true
			}
			continue
		}
		if strings.TrimSpace(n.Domain) == strings.TrimSpace(domain) {
			return n.ID, true
		}
	}
	return "", false
}

// contDetachedContext 构造续跑用 ctx：保留会话/工作目录/会话停止传播，但不继承已取消的 run ctx。
func contDetachedContext(ctx context.Context, sid, workdir string) context.Context {
	base := tool.StopContextFrom(ctx)
	if base == nil {
		base = context.Background()
	}
	if sid != "" {
		base = tool.WithSessionID(base, sid)
	}
	if workdir != "" {
		base = tool.WithWorkDir(base, workdir)
	}
	return base
}

// emitContinuation 发出续跑审计事件（best-effort；liveFn 未接线时仅日志）。
func (d *Dispatcher) emitContinuation(sid, agentID, action string, cp team.ContinuationCheckpoint, extra map[string]any) {
	detail := map[string]any{
		"action": action, "session_id": sid, "agent_id": agentID,
		"parent_agent_id": cp.ParentAgentID, "node_id": cp.NodeID,
		"task_id": cp.TaskID, "attempt_id": cp.AttemptID,
		"cause": cp.Cause, "checkpoint_id": cp.CheckpointID,
		"continuation_seq": cp.ContinuationSeq, "owner_kind": cp.OwnerKind,
		"original_deadline": cp.OriginalDeadline,
	}
	for k, v := range extra {
		detail[k] = v
	}
	raw, _ := json.Marshal(detail)
	log.Printf("[subagent] %s: sub=%s cause=%s task=%s %s", action, agentID, cp.Cause, cp.TaskID, string(raw))
	if d.liveFn != nil && sid != "" {
		d.liveFn(sid, agent.LiveEvent{
			Kind: agent.LiveEventContinuation, Agent: cp.OwnerKind,
			AgentID: agentID, Detail: string(raw),
		})
	}
}

// DispatchGroupTurn 群聊非工单回话轮（项目群自治，2026-12-26）：
//
// 与 DispatchWorkerTask 的区别：不绑定工单（TaskBinding.TicketDispatch=false），所以
// 结束后不会触发「工单交付回执」，而是作为该专家的一次热驻对话轮执行——执行完转 Idle，
// 群里若需要结论由模型自己在轮内调 group_speak 发言（系统提示已强制要求）。
// 复用同一个 slotKey（bot_id@project_key）：正在执行工单时回话轮会排队在槽后，
// 空闲时立即唤醒。
func (d *Dispatcher) DispatchGroupTurn(ctx context.Context, roleID, displayName, task, slotKey, sessionID, workDir, groupID string, wallClockMin int) (string, error) {
	ctx = tool.WithSessionID(ctx, sessionID)
	if groupID != "" {
		ctx = tool.WithGroupID(ctx, groupID)
	}
	if workDir != "" {
		ctx = tool.WithWorkDir(ctx, workDir)
	}
	ctx = tool.WithProjectGroupWorker(ctx, true)
	ctx = WithGroupTurnSuppressNotify(ctx)
	if slotKey != "" {
		ctx = tool.WithWorkerSlotKey(ctx, slotKey)
	}
	// 父身份固定为路由会话根实例（sessionRoleFn 解析为 bot_router，Meta 角色），满足 CanCall。
	ctx = agent.WithAgentID(ctx, sessionID)
	var wc time.Duration
	if wallClockMin > 0 {
		wc = time.Duration(wallClockMin) * time.Minute
	}
	if wc == 0 {
		wc = 8 * time.Minute
	}
	id, res := d.dispatchOne(ctx, roleID, displayName, task, displayName, "execute", "", nil, nil, nil, "", wc, "", "",
		&dispatchOpts{worker: false, slotKey: slotKey, groupTurn: true})
	if res != nil {
		return "", fmt.Errorf("%s", res.Error)
	}
	return id, nil
}
