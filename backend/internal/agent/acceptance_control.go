package agent

// acceptance_control.go 验收控制面的会话侧接线（2026-11-24 WP0）。
//
// 分工：
//   - acceptctl.Controller（领域包）负责持久化控制记录、代际围栏、活跃运行登记；
//   - 本文件负责把会话事实（逻辑任务 ID/revision、工作目录、用户原话）翻译成控制面
//     作用域，并在停止/新消息等入口调用控制面；
//   - subagent.AcceptanceManager 在验收每个阶段查询控制面，失效即归档（不返工不复验）。
//
// 三条硬纪律（方案 §9）：
//  1. 控制是控制面事实：不依赖 LLM、不依赖记忆、不依赖 Agent 配合；
//  2. skip 绑定任务链（LogicalTaskID），对当前任务链及其返工都有效；
//  3. 旧代际不得复活：任何已停止/跳过/过期验收只能归档。

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/blockmemory/agent/backend/internal/acceptctl"
	"github.com/blockmemory/agent/backend/internal/domain/orchestrator"
	"github.com/blockmemory/agent/backend/internal/server/eventkind"
	"github.com/blockmemory/agent/backend/pkg/enums"
)

// SetAcceptanceController 注入验收控制面（bootstrap 装配；nil=保持历史三态开关语义）。
func (s *ReactService) SetAcceptanceController(ctl *acceptctl.Controller) {
	if s == nil {
		return
	}
	s.acceptanceCtl = ctl
}

// AcceptanceController 返回已注入的控制面（HTTP 查询端点/测试用）。
func (s *ReactService) AcceptanceController() *acceptctl.Controller {
	if s == nil {
		return nil
	}
	return s.acceptanceCtl
}

// acceptanceScopeOf 把会话事实翻译成控制面作用域：
// 有逻辑任务合同时用其 ID/revision（skip/代际跟随任务链），否则回落 legacy 任务链。
func (s *ReactService) acceptanceScopeOf(session *reactInternalSession, workDir, goal string) AcceptanceScope {
	scope := AcceptanceScope{WorkDir: workDir, Goal: goal}
	if session == nil {
		return scope
	}
	scope.SessionID = session.ID
	if c := s.currentLogicalTask(session); c != nil {
		scope.LogicalTaskID = c.LogicalTaskID
		scope.TaskRevision = uint64(c.Revision)
	}
	if strings.TrimSpace(scope.LogicalTaskID) == "" {
		scope.LogicalTaskID = acceptctl.LegacyTaskID
	}
	return scope
}

// acceptanceCtlScope 把 AcceptanceScope 转成控制面作用域（归一化）。
func acceptanceCtlScope(scope AcceptanceScope) acceptctl.Scope {
	lt := strings.TrimSpace(scope.LogicalTaskID)
	if lt == "" {
		lt = acceptctl.LegacyTaskID
	}
	return acceptctl.Scope{
		SessionID:     scope.SessionID,
		LogicalTaskID: lt,
		TaskRevision:  scope.TaskRevision,
		WorkDir:       scope.WorkDir,
	}.Normalize()
}

// applyAcceptanceIntent 把用户原话里的明确验收控制短语落成结构化控制事件。
//
// 只识别明确的控制短语（acceptctl.DetectSkipAcceptance / DetectResumeAcceptance），
// 不把"不要测试环境的数据"这类局部否定当控制意图；命中后推进代际并取消活跃验收，
// 同时落系统事件（用户可见"验收已跳过/已恢复"）。识别与执行都是确定性的，
// 绝不只在提示词里告诉模型"别测试"。
func (s *ReactService) applyAcceptanceIntent(ctx context.Context, session *reactInternalSession, text string) {
	if s == nil || s.acceptanceCtl == nil || session == nil {
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	workDir := session.currentWorkDir()
	if workDir == "" {
		workDir = s.workDir()
	}
	scope := s.acceptanceScopeOf(session, workDir, text)
	if ok, phrase := acceptctl.DetectResumeAcceptance(text); ok {
		if _, err := s.acceptanceCtl.ClearSkip(ctx, acceptanceCtlScope(scope), "user"); err != nil {
			log.Printf("[acceptance] clear skip failed: session=%s err=%v", session.ID, err)
		} else {
			s.store.addEvent(session, eventkind.System, "System",
				"验收已恢复（用户明确要求“"+phrase+"”）：后续终答重新按工作目录配置判定是否验收。",
				"", "", "", "", "", true)
		}
		return
	}
	ok, phrase := acceptctl.DetectSkipAcceptance(text)
	if !ok {
		return
	}
	ctrl, cancelled, err := s.acceptanceCtl.Skip(ctx, acceptanceCtlScope(scope), phrase, "user")
	if err != nil {
		log.Printf("[acceptance] skip failed: session=%s err=%v", session.ID, err)
		s.store.addEvent(session, eventkind.System, "System",
			"验收跳过控制未能持久化："+err.Error()+"（运行态仍按内存标记跳过，重启后可能失效）",
			"", "", "", "", "", true)
		return
	}
	msg := "已跳过当前任务的交付验收（原因：“" + phrase + "”）：测试助手不再派发，返工与复验同样继承该跳过。"
	if cancelled > 0 {
		msg += fmt.Sprintf(" 已取消运行中的验收 %d 个。", cancelled)
	}
	if ctrl != nil && ctrl.AcceptanceGeneration > 0 {
		msg += fmt.Sprintf("（验收代际 %d）", ctrl.AcceptanceGeneration)
	}
	s.store.addEvent(session, eventkind.System, "System", msg, "", "", "", "", "", true)
}

// fenceAcceptanceOnStop 停止入口的验收围栏：取消全部活跃验收并推进代际，
// 让"正在退出/刚完成"的旧回调只能归档（§9.1 第 4 条）。返回被取消的运行数。
func (s *ReactService) fenceAcceptanceOnStop(sessionID, reason string) int {
	if s == nil || s.acceptanceCtl == nil || sessionID == "" {
		return 0
	}
	n := s.acceptanceCtl.FenceSession(context.Background(), sessionID, reason)
	if n > 0 {
		log.Printf("[acceptance] FENCED: session=%s cancelled=%d reason=%s", sessionID, n, reason)
	}
	return n
}

// StopReceipt 停止回执（§4.5）：前端必须展示实际结果，不能把弹窗关闭当停止成功。
// partial/failed 必须可见并保留诊断入口。
type StopReceipt struct {
	RequestID       string    `json:"request_id"`
	SessionID       string    `json:"session_id"`
	RequestedMode   string    `json:"requested_mode"` // stop_all / meta_only
	AppliedMode     string    `json:"applied_mode"`   // stop_all / meta_only / none
	RequestedAt     time.Time `json:"requested_at"`
	RootCancelled   bool      `json:"root_cancelled"`
	AgentCount      int       `json:"agent_count"`
	StoppedCount    int       `json:"stopped_count"`
	AcceptanceCount int       `json:"acceptance_count"`
	FailedNodeIDs   []string  `json:"failed_node_ids,omitempty"`
	Status          string    `json:"status"` // applied / partial / failed / noop
	Note            string    `json:"note,omitempty"`
}

// 停止回执状态取值。
const (
	StopStatusApplied = "applied"
	StopStatusPartial = "partial"
	StopStatusFailed  = "failed"
	StopStatusNoop    = "noop"
)

// hasStopAllWork 判断全停是否仍有对象需要处理。主会话状态不是权威：主 Agent
// 暂停/等待/已经结束时，子 Agent 或活跃验收仍可能存在。includePaused=false 用于
// 停止后的重试：Paused 已是停止完成态，只有 Running 与活跃验收代表未收尾工作。
func (s *ReactService) hasStopAllWork(sessionID string, includePaused bool) bool {
	if s == nil {
		return false
	}
	if s.acceptanceCtl != nil && s.acceptanceCtl.ActiveRuns(sessionID) > 0 {
		return true
	}
	if t := s.TreeFor(sessionID); t != nil {
		for _, n := range t.Snapshot() {
			if n.Status == orchestrator.StatusRunning || (includePaused && n.Status == orchestrator.StatusPaused) {
				return true
			}
		}
	}
	return false
}

// StopWithReceipt 执行停止并返回实际结果（§9.1）。
//
// stopChildren=true 走全树 Stop（含活跃验收取消、旧回调代际围栏、销毁倒计时）；
// false 走 StopMetaOnly（子 Agent 继续跑，回执明确 applied_mode=meta_only）。
// 全停幂等的依据是“是否还有工作未停”，不是主会话状态：暂停、等待、停放甚至终态
// 都不能屏蔽仍活跃的子 Agent/验收；partial 后重试也必须继续取消剩余节点。
//
// 回执基于停止后核实：未停下的节点进 partial/failed 并列出 failed_node_ids，
// 禁止把请求已受理或停止前快照当作全部停止完成。
func (s *ReactService) StopWithReceipt(ctx context.Context, sessionID, requestID string, stopChildren bool) (StopReceipt, error) {
	rec := StopReceipt{
		RequestID:   requestID,
		SessionID:   sessionID,
		RequestedAt: time.Now(),
		AppliedMode: "none",
		Status:      StopStatusApplied,
	}
	if requestID == "" {
		rec.RequestID = fmt.Sprintf("stop-%d", rec.RequestedAt.UnixNano())
	}
	if stopChildren {
		rec.RequestedMode = "stop_all"
	} else {
		rec.RequestedMode = "meta_only"
	}

	s.store.mu.Lock()
	session, ok := s.store.sessions[sessionID]
	if !ok {
		s.store.mu.Unlock()
		return rec, ErrSessionNotFound
	}
	status := session.Status
	softStopped := session.softStopped
	cancelFn := session.cancelFn
	s.store.mu.Unlock()

	// 先取实际工作快照，再决定 noop。beforeRunning 含 Running/Paused，供首次全停
	// 和停止后核实使用；runningCount 单独记录仍未收尾的执行节点。
	beforeRunning := map[string]bool{}
	runningCount := 0
	if t := s.TreeFor(sessionID); t != nil {
		nodes := t.Snapshot()
		rec.AgentCount = len(nodes)
		for _, n := range nodes {
			if n.Status == orchestrator.StatusRunning {
				runningCount++
			}
			if n.Status == orchestrator.StatusRunning || n.Status == orchestrator.StatusPaused {
				beforeRunning[n.ID] = true
			}
		}
	}
	acceptanceBefore := 0
	if s.acceptanceCtl != nil {
		acceptanceBefore = s.acceptanceCtl.ActiveRuns(sessionID)
	}

	if !stopChildren {
		if status != enums.SessionStatusRunning || softStopped {
			rec.Status = StopStatusNoop
			rec.Note = "主 Agent 当前不可单独停止（" + string(status) + "）"
			return rec, nil
		}
	} else {
		workRemaining := runningCount > 0 || acceptanceBefore > 0 || (!softStopped && len(beforeRunning) > 0)
		stoppableStatus := status == enums.SessionStatusRunning || status == enums.SessionStatusAwaitingClarify ||
			status == enums.SessionStatusPausedOnChild || status == enums.SessionStatusAwaitingChild
		if (!stoppableStatus && !workRemaining) || (softStopped && !workRemaining) {
			rec.Status = StopStatusNoop
			rec.Note = "全部子 Agent 与验收均已停止，无需重复停止"
			return rec, nil
		}
	}
	rec.RootCancelled = cancelFn != nil
	rec.StoppedCount = len(beforeRunning)

	if stopChildren {
		if err := s.Stop(ctx, sessionID); err != nil {
			if errors.Is(err, ErrSessionNotFound) {
				return rec, err
			}
			if errors.Is(err, ErrInvalidSessionState) {
				// 并发停止/状态刚变化：按 noop 回执（幂等），不制造 500。
				rec.Status = StopStatusNoop
				rec.AppliedMode = "none"
				rec.Note = "会话状态已变化：" + err.Error()
				return rec, nil
			}
			rec.Status = StopStatusFailed
			rec.Note = err.Error()
			return rec, err
		}
		rec.AppliedMode = "stop_all"
		rec.StoppedCount = 0
		remaining, stopped := s.verifyStopSettled(sessionID, beforeRunning)
		rec.StoppedCount = stopped
		if len(remaining) > 0 {
			rec.FailedNodeIDs = remaining
			rec.Status = StopStatusPartial
			rec.Note = fmt.Sprintf("%d 个节点在停止后仍处于运行态（已取消但未收尾），请重试停止或查看节点日志", len(remaining))
		}
		// 停止后重新核实验收：围栏后必须没有活跃运行。
		if s.acceptanceCtl != nil {
			left := s.acceptanceCtl.ActiveRuns(sessionID)
			rec.AcceptanceCount = acceptanceBefore - left
			if left > 0 {
				if rec.Status == StopStatusApplied {
					rec.Status = StopStatusPartial
				}
				rec.Note = strings.TrimSpace(rec.Note + fmt.Sprintf("；停止后仍有 %d 个活跃验收未取消", left))
			}
		}
		if rec.Status == StopStatusApplied {
			rec.Note = "已核实全部运行节点与验收均已停止"
		}
		return rec, nil
	}
	if err := s.StopMetaOnly(ctx, sessionID); err != nil {
		if errors.Is(err, ErrInvalidSessionState) {
			rec.Status = StopStatusNoop
			rec.AppliedMode = "none"
			rec.Note = "会话状态已变化：" + err.Error()
			return rec, nil
		}
		rec.Status = StopStatusFailed
		rec.Note = err.Error()
		return rec, err
	}
	rec.AppliedMode = "meta_only"
	// meta_only 保留子 Agent（含 tester）：不能宣称"全部停止"。回执如实报
	// 当前仍在跑的节点/验收数（回执语义=只停主 Agent）。
	rec.StoppedCount = 0
	if s.acceptanceCtl != nil {
		rec.AcceptanceCount = s.acceptanceCtl.ActiveRuns(sessionID)
	}
	running := 0
	if t := s.TreeFor(sessionID); t != nil {
		for _, n := range t.Snapshot() {
			if n.Status == orchestrator.StatusRunning || n.Status == orchestrator.StatusPaused {
				running++
			}
		}
	}
	rec.Note = fmt.Sprintf("只停止主 Agent：%d 个子 Agent 仍在运行（含 %d 个活跃验收），发送消息可继续",
		running, rec.AcceptanceCount)
	return rec, nil
}

// 停止后核实参数（短轮询：ctx 取消后节点收尾通常在几十毫秒内完成）。
const (
	stopVerifyTimeout = 3 * time.Second
	stopVerifyTick    = 50 * time.Millisecond
)

// verifyStopSettled 在停止入口后核实 beforeRunning 中的节点是否真的不再 Running。
// 返回（仍未停止的节点 ID，已核实停止的节点数）。
func (s *ReactService) verifyStopSettled(sessionID string, beforeRunning map[string]bool) (remaining []string, stopped int) {
	if len(beforeRunning) == 0 {
		return nil, 0
	}
	deadline := time.Now().Add(stopVerifyTimeout)
	for {
		remaining = remaining[:0]
		if t := s.TreeFor(sessionID); t != nil {
			for id := range beforeRunning {
				if n, ok := t.Get(id); !ok || n.Status == orchestrator.StatusRunning {
					remaining = append(remaining, id)
				}
			}
		}
		if len(remaining) == 0 {
			return nil, len(beforeRunning)
		}
		if time.Now().After(deadline) {
			sortStrings(remaining)
			return remaining, len(beforeRunning) - len(remaining)
		}
		time.Sleep(stopVerifyTick)
	}
}

// sortStrings 稳定排序（回执 failed_node_ids 需要可复现）。
func sortStrings(in []string) {
	for i := 1; i < len(in); i++ {
		for j := i; j > 0 && in[j] < in[j-1]; j-- {
			in[j], in[j-1] = in[j-1], in[j]
		}
	}
}

// acceptanceSkipForAPI 显式跳过/恢复当前任务验收（HTTP 端点与自然语言入口共用）。
// skip=true 设跳过并取消活跃验收；false 解除跳过。返回控制记录与本次取消数。
func (s *ReactService) acceptanceSkipForAPI(ctx context.Context, sessionID string, skip bool, reason string) (*acceptctl.Control, int, error) {
	if s == nil || s.acceptanceCtl == nil {
		return nil, 0, fmt.Errorf("%w: 验收控制面未接线", ErrInvalidSessionState)
	}
	s.store.mu.RLock()
	session, ok := s.store.sessions[sessionID]
	var workDir string
	var task *teamTaskRef
	if ok && session != nil {
		workDir = session.currentWorkDir()
		if c := s.currentLogicalTask(session); c != nil {
			task = &teamTaskRef{ID: c.LogicalTaskID, Revision: uint64(c.Revision)}
		}
	}
	s.store.mu.RUnlock()
	if !ok {
		return nil, 0, ErrSessionNotFound
	}
	if workDir == "" {
		workDir = s.workDir()
	}
	scope := acceptctl.Scope{SessionID: sessionID, WorkDir: workDir}
	if task != nil {
		scope.LogicalTaskID = task.ID
		scope.TaskRevision = task.Revision
	}
	scope = scope.Normalize()
	if skip {
		if strings.TrimSpace(reason) == "" {
			reason = "用户显式跳过验收"
		}
		ctrl, cancelled, err := s.acceptanceCtl.Skip(ctx, scope, reason, "api")
		if err == nil && session != nil {
			s.store.addEvent(session, eventkind.System, "System",
				"已跳过当前任务的交付验收（API）：测试助手不再派发，返工与复验同样继承该跳过。",
				"", "", "", "", "", true)
		}
		return ctrl, cancelled, err
	}
	ctrl, err := s.acceptanceCtl.ClearSkip(ctx, scope, "api")
	if err == nil && session != nil {
		s.store.addEvent(session, eventkind.System, "System",
			"验收跳过已解除（API）：后续终答重新按工作目录配置判定是否验收。",
			"", "", "", "", "", true)
	}
	return ctrl, 0, err
}

// teamTaskRef 逻辑任务 ID/revision 的轻量快照（避免在锁内持有合同对象）。
type teamTaskRef struct {
	ID       string
	Revision uint64
}

// AcceptanceControlInfo 返回当前验收控制记录、活跃运行数与运行事件（前端展示用）。
// 未接线控制面时返回 nil + 0（端点仍可轮询）。
func (s *ReactService) AcceptanceControlInfo(ctx context.Context, sessionID string) (*acceptctl.Control, int, []acceptctl.RunEvent, error) {
	if s == nil || s.acceptanceCtl == nil {
		return nil, 0, nil, nil
	}
	s.store.mu.RLock()
	session, ok := s.store.sessions[sessionID]
	var workDir, goal string
	if ok && session != nil {
		workDir = session.currentWorkDir()
		goal = session.Goal
	}
	s.store.mu.RUnlock()
	if !ok {
		return nil, 0, nil, ErrSessionNotFound
	}
	if workDir == "" {
		workDir = s.workDir()
	}
	scope := s.acceptanceScopeOf(session, workDir, goal)
	ctrl := s.acceptanceCtl.Control(ctx, acceptanceCtlScope(scope))
	active := s.acceptanceCtl.ActiveRuns(sessionID)
	events, err := s.acceptanceCtl.Events(ctx, sessionID, acceptanceCtlScope(scope).LogicalTaskID)
	return ctrl, active, events, err
}

// AcceptanceSetSkip 显式设置/解除当前任务验收跳过（HTTP 端点用）。
func (s *ReactService) AcceptanceSetSkip(ctx context.Context, sessionID, reason string, skip bool) (*acceptctl.Control, int, error) {
	return s.acceptanceSkipForAPI(ctx, sessionID, skip, reason)
}

// explicitContinueIntent 判定用户消息是否明确要求“继续已有的全部工作”。
// 只有这类消息才允许全量广播恢复（§9.6）；普通新指令只解开会话挂起、不默认唤醒
// 全部挂起 Agent（否则旧 tester / 旧节点会被新消息带着复活）。
func explicitContinueIntent(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	if t == "" {
		return false
	}
	// 明确“全部”类续跑：继续之前所有工作 / 全部继续 / 把之前的工作都接着做。
	for _, p := range []string{"继续之前所有", "继续所有工作", "全部继续", "所有工作都继续", "接着之前全部", "continue all", "resume all"} {
		if strings.Contains(t, p) {
			return true
		}
	}
	// 无上下文传播的短指令：继续 / 接着做 / 继续修复（只此一句，≤12 字）。
	if len([]rune(t)) <= 12 {
		for _, p := range []string{"继续", "接着", "接着做", "continue"} {
			if strings.HasPrefix(t, p) {
				return true
			}
		}
	}
	return false
}
