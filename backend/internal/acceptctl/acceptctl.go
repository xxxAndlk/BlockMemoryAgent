// Package acceptctl 交付验收控制面（2026-11-24 控制闭环改造 WP0）。
//
// 背景（doc/BMA模块主责_契约协作与验收控制改造方案_2026-11-24.md §9）：
// 事故会话里用户关闭测试助手、勾选停止全部子 Agent、要求 "不要测试了直接修复"，
// 旧验收仍被派发、旧 tester 仍被唤醒、终答钩子仍再次启动验收。根因不是单点 Bug，
// 而是验收运行态缺少"谁有权继续/旧代际是否作废"的运行时事实。
//
// 本包只做纯状态与判定，不依赖 agent/subagent/server（避免包依赖倒置）：
//   - Control：会话 + 逻辑任务链 + 任务 revision 级的验收控制记录（持久化投影）；
//   - RunKey：一次验收运行的完整身份（派发/等待/回调/返工/复验都只认当前有效 key）；
//   - Controller：代际围栏（generation fencing）、任务链 skip、工作目录 off 即时取消、
//     停止围栏与活跃运行登记。
//
// 三条硬纪律：
//  1. 控制是控制面事实：不依赖 LLM 理解、不依赖记忆召回、不依赖 Agent 配合；
//  2. 旧代际不得复活：generation 一旦推进，旧 key 只能归档；
//  3. 幂等：重复停止/重复 off/重复 skip 不扩大副作用（无活跃运行时不再推进代际）。
package acceptctl

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// 控制记录状态（§4.4 State）。取值只为可观测性，控制判定只认 SkipAcceptance /
// AcceptanceGeneration / mode 快照三件事。
const (
	StateIdle        = "idle"
	StateDispatching = "dispatching"
	StateRunning     = "running"
	StateEvaluating  = "evaluating"
	StatePassed      = "passed"
	StateFailed      = "failed"
	StateSkipped     = "skipped"
	StateDisabled    = "disabled"
	StateStale       = "stale"
	StateCancelled   = "cancelled"
)

// 运行事件类型（append-only 底账，§4.6）。
const (
	RunEventDispatched    = "acceptance.run.dispatched"
	RunEventCancelled     = "acceptance.run.cancelled"
	RunEventCompleted     = "acceptance.run.completed"
	RunEventStaleArchived = "acceptance.run.stale_archived"
	RunEventRework        = "acceptance.run.rework_requested"
	RunEventSkipSet       = "acceptance.control.skip_set"
	RunEventSkipCleared   = "acceptance.control.skip_cleared"
	RunEventModeChanged   = "acceptance.control.mode_changed"
	RunEventGeneration    = "acceptance.control.generation_fenced"
	RunEventSessionStop   = "session.stop.fenced"
)

// Control 会话级验收控制记录（每会话每逻辑任务一行，状态只 UPDATE 不物理删）。
//
// LogicalTaskID 是"任务链"标识：同一任务链的 revision 递增不会产生新行，因此 skip
// 与代际围栏天然覆盖该任务链及其返工（§9.4 要求"不只绑定一次 runSeq"）。
type Control struct {
	// Owner 归属用户（硬约定：新建表统一带 owner 列；当前单租户留空=不限制）。
	Owner string `json:"owner"`
	// SessionID 会话 ID。
	SessionID string `json:"session_id"`
	// LogicalTaskID 逻辑任务链 ID（无合同会话回退 "legacy"）。
	LogicalTaskID string `json:"logical_task_id"`
	// TaskRevision 最近一次观察到的任务 revision（仅记录，不参与围栏判定）。
	TaskRevision uint64 `json:"task_revision"`
	// WorkDir 该任务的工作目录（off 即时取消按此匹配）。
	WorkDir string `json:"work_dir"`
	// AcceptanceGeneration 验收代际：skip/off/stop 推进，旧代际运行只归档。
	AcceptanceGeneration uint64 `json:"acceptance_generation"`
	// SkipAcceptance 当前任务链是否跳过验收（用户明确"不要测试，直接修复"）。
	SkipAcceptance bool `json:"skip_acceptance"`
	// SkipReason 跳过原因（用户原话或控制面原因）。
	SkipReason string `json:"skip_reason"`
	// SkipRequestedBy 跳过请求来源（user / api / control）。
	SkipRequestedBy string `json:"skip_requested_by"`
	// TesterModeSnapshot 最近一次生效的测试助手模式（off/auto/on）。
	TesterModeSnapshot string `json:"tester_mode_snapshot"`
	// State 最近一次运行状态（可观测性）。
	State string `json:"state"`
	// LastRunID / LastRunAt 最近一次验收运行标识与时间。
	LastRunID string    `json:"last_run_id"`
	LastRunAt time.Time `json:"last_run_at"`
	// Note 最近一次控制动作说明（诊断入口）。
	Note string `json:"note"`
	// UpdatedAt 最近更新时间。
	UpdatedAt time.Time `json:"updated_at"`
}

// RunKey 一次验收运行的完整身份（§4.4 AcceptanceRunKey）。
//
// 派发、运行、等待完成、回调、返工、复验与事件底账全部携带该 key；任何阶段只认
// 当前有效 key，generation 不匹配即视为旧代际（只归档，不得返工/复验/唤醒）。
type RunKey struct {
	SessionID            string `json:"session_id"`
	LogicalTaskID        string `json:"logical_task_id"`
	TaskRevision         uint64 `json:"task_revision"`
	AcceptanceGeneration uint64 `json:"acceptance_generation"`
	RunID                string `json:"run_id"`
}

// Scope 验收运行的作用域输入（由 agent 层按当前逻辑任务构造）。
type Scope struct {
	SessionID     string
	LogicalTaskID string
	TaskRevision  uint64
	WorkDir       string
}

// LegacyTaskID 无逻辑任务合同的旧会话使用的任务链 ID。
// 全会话共用一个"任务链"，skip 语义等同整会话；新合同任务（新 ID）不受影响。
const LegacyTaskID = "legacy"

// Normalize 归一化 scope：空任务 ID 回落 legacy，工作目录清理为绝对风格路径。
func (s Scope) Normalize() Scope {
	if strings.TrimSpace(s.LogicalTaskID) == "" {
		s.LogicalTaskID = LegacyTaskID
	}
	s.LogicalTaskID = strings.TrimSpace(s.LogicalTaskID)
	s.WorkDir = NormalizeWorkDir(s.WorkDir)
	return s
}

// NormalizeWorkDir 归一化工作目录（清理冗余分隔符；Windows 下大小写不敏感）。
func NormalizeWorkDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	d := filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		d = strings.ToLower(d)
	}
	return d
}

// RunKey 由 scope + 当前代际 + runID 构造。
func (c *Control) RunKey(taskRevision uint64, runID string) RunKey {
	key := RunKey{LogicalTaskID: LegacyTaskID, RunID: runID}
	if c != nil {
		key.SessionID = c.SessionID
		key.LogicalTaskID = c.LogicalTaskID
		key.AcceptanceGeneration = c.AcceptanceGeneration
	}
	key.TaskRevision = taskRevision
	return key
}

// String 稳定字符串（活跃运行登记键/日志用）。
func (k RunKey) String() string {
	return fmt.Sprintf("%s|%s|rev%d|gen%d|%s", k.SessionID, k.LogicalTaskID, k.TaskRevision, k.AcceptanceGeneration, k.RunID)
}

// TaskKey 会话 + 任务链的登记键（同任务链同时只允许一个活跃验收）。
func (s Scope) TaskKey() string { return s.SessionID + "|" + s.LogicalTaskID }

// Store 控制记录与运行事件的持久化接口（内存实现供测试；PG 实现在 store_pg.go）。
type Store interface {
	// Load 读取控制记录；不存在时返回 (nil, nil)。
	Load(ctx context.Context, sessionID, logicalTaskID string) (*Control, error)
	// Save 覆盖写控制记录（按 (session_id, logical_task_id) 主键 upsert）。
	Save(ctx context.Context, c *Control) error
	// ListSession 列出会话内全部控制记录。
	ListSession(ctx context.Context, sessionID string) ([]*Control, error)
	// ListWorkDir 列出工作目录内全部控制记录。
	ListWorkDir(ctx context.Context, workDir string) ([]*Control, error)
	// AppendEvent 追加运行事件（append-only；失败不得阻断控制判定）。
	AppendEvent(ctx context.Context, ev RunEvent) error
	// ListEvents 读取某会话某任务链的事件（诊断/测试用）。
	ListEvents(ctx context.Context, sessionID, logicalTaskID string) ([]RunEvent, error)
}

// RunEvent 验收运行事件（append-only 底账）。
type RunEvent struct {
	ID            int64     `json:"id"`
	SessionID     string    `json:"session_id"`
	LogicalTaskID string    `json:"logical_task_id"`
	TaskRevision  uint64    `json:"task_revision"`
	Generation    uint64    `json:"acceptance_generation"`
	RunID         string    `json:"run_id"`
	Kind          string    `json:"kind"`
	Detail        string    `json:"detail"`
	Owner         string    `json:"owner"`
	CreatedAt     time.Time `json:"created_at"`
}

// NewRunID 生成一次验收运行 ID（进程内唯一即可：前缀 + 16 字节随机)。
func NewRunID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "acc-" + hex.EncodeToString(b)
}

// Controller 验收控制面：控制记录缓存 + 活跃运行登记 + 代际围栏。
//
// 并发模型：单锁保护全部内存状态；持久化调用在锁内完成（控制面动作频率极低——
// 每轮验收若干次，不是每 token 一次），换取"判定与落库同序"的可控性。
type Controller struct {
	mu    sync.Mutex
	store Store
	// modes 工作目录 -> 最近一次生效的测试助手模式（off 时作废该目录全部活跃验收）。
	modes map[string]string
	// active 任务链登记键 -> 活跃运行（同任务链同时只允许一个）。
	active map[string]*activeRun
	// cache 会话|任务链 -> 控制记录（权威在 store，缓存避免每次 checkpoint 读库）。
	cache map[string]*Control
	// now 时钟（测试注入）。
	now func() time.Time
	// obsMu 保护 observer（与主锁分离：控制动作持主锁时也要能通知观察者）。
	obsMu    sync.RWMutex
	observer func(sessionID, kind, detail string)
}

// activeRun 一次活跃验收运行。
type activeRun struct {
	key       RunKey
	cancel    context.CancelFunc
	workDir   string
	startedAt time.Time
}

// NewController 构造控制面。store 为 nil 时退化为纯内存（进程内测试/未接 DB 场景）。
func NewController(store Store) *Controller {
	if store == nil {
		store = NewMemoryStore()
	}
	return &Controller{
		store:  store,
		modes:  make(map[string]string),
		active: make(map[string]*activeRun),
		cache:  make(map[string]*Control),
		now:    time.Now,
	}
}

// SetObserver 注入控制事件观察者（会话系统事件流；nil 清除）。
func (c *Controller) SetObserver(fn func(sessionID, kind, detail string)) {
	if c == nil {
		return
	}
	c.obsMu.Lock()
	c.observer = fn
	c.obsMu.Unlock()
}

// Clock 注入时钟（测试用）。
func (c *Controller) Clock(fn func() time.Time) {
	if c == nil || fn == nil {
		return
	}
	c.mu.Lock()
	c.now = fn
	c.mu.Unlock()
}

func (c *Controller) notify(sessionID, kind, detail string) {
	if c == nil || sessionID == "" {
		return
	}
	c.obsMu.RLock()
	obs := c.observer
	c.obsMu.RUnlock()
	if obs != nil {
		obs(sessionID, kind, detail)
	}
}

// loadLocked 取控制记录（缓存优先；缺失时建默认记录但**不落库**——只有真正发生的
// 控制动作才写行，避免每轮终答都为纯观测任务写一行）。
func (c *Controller) loadLocked(ctx context.Context, scope Scope) *Control {
	key := scope.TaskKey()
	if ctrl, ok := c.cache[key]; ok && ctrl != nil {
		// 观察到的 revision/workdir 刷新（不影响围栏）。
		if scope.TaskRevision > ctrl.TaskRevision {
			ctrl.TaskRevision = scope.TaskRevision
		}
		if scope.WorkDir != "" {
			ctrl.WorkDir = scope.WorkDir
		}
		return ctrl
	}
	ctrl, err := c.store.Load(ctx, scope.SessionID, scope.LogicalTaskID)
	if err != nil {
		// 存储故障不当通过（fail closed 由调用方判定：返回空控制记录→仍可 skip/enforce）。
		ctrl = nil
	}
	if ctrl == nil {
		ctrl = &Control{
			SessionID:            scope.SessionID,
			LogicalTaskID:        scope.LogicalTaskID,
			TaskRevision:         scope.TaskRevision,
			WorkDir:              scope.WorkDir,
			AcceptanceGeneration: 1,
			State:                StateIdle,
			UpdatedAt:            c.now(),
		}
	} else {
		if ctrl.AcceptanceGeneration == 0 {
			ctrl.AcceptanceGeneration = 1
		}
		if scope.TaskRevision > ctrl.TaskRevision {
			ctrl.TaskRevision = scope.TaskRevision
		}
		if scope.WorkDir != "" {
			ctrl.WorkDir = scope.WorkDir
		}
		if ctrl.State == "" {
			ctrl.State = StateIdle
		}
	}
	c.cache[key] = ctrl
	return ctrl
}

// saveLocked 落库控制记录（失败只记录到 Note，不回滚内存判定——控制面宁可继续
// 阻止旧工作，也不因为 DB 抖动而放行）。
func (c *Controller) saveLocked(ctx context.Context, ctrl *Control) error {
	ctrl.UpdatedAt = c.now()
	if err := c.store.Save(ctx, ctrl); err != nil {
		ctrl.Note = strings.TrimSpace(ctrl.Note + "（落库失败：" + err.Error() + "）")
		return err
	}
	return nil
}

func (c *Controller) appendEvent(ctx context.Context, key RunKey, kind, detail string) {
	ev := RunEvent{
		SessionID:     key.SessionID,
		LogicalTaskID: key.LogicalTaskID,
		TaskRevision:  key.TaskRevision,
		Generation:    key.AcceptanceGeneration,
		RunID:         key.RunID,
		Kind:          kind,
		Detail:        detail,
	}
	// append-only 底账失败不得阻断控制判定（与 session_events best-effort 同口径）。
	_ = c.store.AppendEvent(ctx, ev)
}

// Control 读取（不落库）当前任务链控制记录；scope 归一化后按 (会话, 任务链) 定位。
func (c *Controller) Control(ctx context.Context, scope Scope) *Control {
	if c == nil {
		return &Control{AcceptanceGeneration: 1, State: StateIdle}
	}
	scope = scope.Normalize()
	c.mu.Lock()
	ctrl := c.loadLocked(ctx, scope)
	c.mu.Unlock()
	// 返回副本，防止调用方改到缓存对象。
	cp := *ctrl
	return &cp
}

// Begin 申请一次验收运行。返回派生 ctx（外部停止/off/skip 会取消它）、运行 key、
// 是否放行，以及拒绝原因（skipped / disabled / running / no_task）。
//
// 同一任务链同时只允许一个活跃验收：重复调用（重复终答钩子）直接拒绝，防重派。
func (c *Controller) Begin(ctx context.Context, scope Scope, mode, runID string) (context.Context, RunKey, bool, string) {
	if c == nil {
		runCtx, cancel := context.WithCancel(ctx)
		_ = cancel // 调用方 Finish 时取消；无控制面时不额外围栏
		return runCtx, RunKey{SessionID: scope.SessionID, LogicalTaskID: scope.Normalize().LogicalTaskID, RunID: runID}, true, ""
	}
	scope = scope.Normalize()
	mode = strings.ToLower(strings.TrimSpace(mode))
	if runID == "" {
		runID = NewRunID()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ctrl := c.loadLocked(ctx, scope)
	ctrl.TesterModeSnapshot = mode
	if ctrl.SkipAcceptance {
		ctrl.State = StateSkipped
		_ = c.saveLocked(ctx, ctrl)
		return nil, ctrl.RunKey(scope.TaskRevision, ""), false, "skipped"
	}
	if mode == "off" {
		ctrl.State = StateDisabled
		_ = c.saveLocked(ctx, ctrl)
		return nil, ctrl.RunKey(scope.TaskRevision, ""), false, "disabled"
	}
	key := scope.TaskKey()
	if a, ok := c.active[key]; ok && a != nil {
		return nil, a.key, false, "running"
	}
	runCtx, cancel := context.WithCancel(ctx)
	runKey := ctrl.RunKey(scope.TaskRevision, runID)
	ctrl.State = StateDispatching
	ctrl.LastRunID = runID
	ctrl.LastRunAt = c.now()
	ctrl.Note = ""
	_ = c.saveLocked(ctx, ctrl)
	c.active[key] = &activeRun{key: runKey, cancel: cancel, workDir: ctrl.WorkDir, startedAt: c.now()}
	c.appendEvent(ctx, runKey, RunEventDispatched, "mode="+mode)
	return runCtx, runKey, true, ""
}

// Checkpoint 在验收每个阶段判定 key 是否仍有效（§5.3 六个时点）。
// mode 由调用方按本轮重新读取的 tester.yaml 传入（off 立即生效，不依赖缓存）。
// 返回 (有效, 原因)：原因取值 generation_stale / skipped / disabled / not_active。
func (c *Controller) Checkpoint(ctx context.Context, key RunKey, mode string) (bool, string) {
	if c == nil {
		return true, ""
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	scope := Scope{SessionID: key.SessionID, LogicalTaskID: key.LogicalTaskID, TaskRevision: key.TaskRevision}
	scope = scope.Normalize()
	c.mu.Lock()
	defer c.mu.Unlock()
	ctrl := c.loadLocked(ctx, scope)
	if ctrl.AcceptanceGeneration != key.AcceptanceGeneration {
		return false, "generation_stale"
	}
	if ctrl.SkipAcceptance {
		return false, "skipped"
	}
	if mode == "off" || ctrl.TesterModeSnapshot == "off" {
		return false, "disabled"
	}
	a, ok := c.active[scope.TaskKey()]
	if !ok || a == nil || a.key.RunID != key.RunID {
		return false, "not_active"
	}
	return true, ""
}

// Stage 更新当前运行的阶段状态（可观测性；key 失效时静默忽略）。
func (c *Controller) Stage(ctx context.Context, key RunKey, state string) {
	if c == nil || state == "" {
		return
	}
	scope := Scope{SessionID: key.SessionID, LogicalTaskID: key.LogicalTaskID, TaskRevision: key.TaskRevision}.Normalize()
	c.mu.Lock()
	defer c.mu.Unlock()
	ctrl := c.loadLocked(ctx, scope)
	if ctrl.AcceptanceGeneration != key.AcceptanceGeneration || ctrl.LastRunID != key.RunID {
		return
	}
	ctrl.State = state
	_ = c.saveLocked(ctx, ctrl)
}

// Finish 结束一次运行：释放登记、取消派生 ctx、落最终状态与事件。
// 若运行已被外部 fence 移除（旧代际），只归档事件，不改当前状态。
func (c *Controller) Finish(ctx context.Context, key RunKey, state, note string) {
	if c == nil {
		return
	}
	scope := Scope{SessionID: key.SessionID, LogicalTaskID: key.LogicalTaskID, TaskRevision: key.TaskRevision}.Normalize()
	c.mu.Lock()
	a := c.active[scope.TaskKey()]
	if a != nil && a.key.RunID == key.RunID && c.loadLocked(ctx, scope).AcceptanceGeneration != key.AcceptanceGeneration {
		// 运行仍在登记表但代际已被围栏推进（防御性：围栏路径应已移除登记项）：
		// 迟到完成只归档，不改变当前任务状态（§9.5）。
		delete(c.active, scope.TaskKey())
		a.cancel()
		c.appendEvent(ctx, key, RunEventStaleArchived, "late_callback state="+state+" "+note)
		c.mu.Unlock()
		return
	}
	if a != nil && a.key.RunID == key.RunID {
		delete(c.active, scope.TaskKey())
		a.cancel()
		ctrl := c.loadLocked(ctx, scope)
		if ctrl.AcceptanceGeneration == key.AcceptanceGeneration {
			ctrl.State = state
			ctrl.Note = note
			ctrl.LastRunID = key.RunID
			_ = c.saveLocked(ctx, ctrl)
		}
		c.appendEvent(ctx, key, RunEventCompleted, "state="+state+" "+note)
		c.mu.Unlock()
		return
	}
	c.appendEvent(ctx, key, RunEventStaleArchived, "late_callback state="+state+" "+note)
	c.mu.Unlock()
}

// Archive 归档一个旧代际运行（迟到回调/停止后完成）：不唤醒、不返工、不复验。
func (c *Controller) Archive(ctx context.Context, key RunKey, detail string) {
	if c == nil {
		return
	}
	c.appendEvent(ctx, key, RunEventStaleArchived, detail)
}

// Skip 在当前任务链上设置 skip：推进代际、取消活跃运行、落状态与事件（幂等）。
// 返回控制记录副本与本次被取消的活跃运行数。
func (c *Controller) Skip(ctx context.Context, scope Scope, reason, by string) (*Control, int, error) {
	if c == nil {
		return &Control{AcceptanceGeneration: 1, SkipAcceptance: true, SkipReason: reason}, 0, nil
	}
	scope = scope.Normalize()
	if by == "" {
		by = "user"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ctrl := c.loadLocked(ctx, scope)
	cancelled := 0
	if a := c.active[scope.TaskKey()]; a != nil {
		delete(c.active, scope.TaskKey())
		if a.cancel != nil {
			a.cancel()
		}
		cancelled = 1
		c.appendEvent(ctx, a.key, RunEventCancelled, "skip_by="+by)
	}
	if ctrl.SkipAcceptance && ctrl.SkipReason == reason && cancelled == 0 {
		// 幂等：重复 skip 不推进代际。
		cp := *ctrl
		return &cp, 0, nil
	}
	ctrl.SkipAcceptance = true
	ctrl.SkipReason = reason
	ctrl.SkipRequestedBy = by
	ctrl.AcceptanceGeneration++
	ctrl.State = StateSkipped
	ctrl.Note = "skip acceptance: " + reason
	key := ctrl.RunKey(scope.TaskRevision, "")
	err := c.saveLocked(ctx, ctrl)
	c.appendEvent(ctx, key, RunEventSkipSet, "by="+by+" reason="+reason+" gen="+fmt.Sprint(ctrl.AcceptanceGeneration))
	c.notify(scope.SessionID, RunEventSkipSet, "验收已跳过（"+by+"）："+reason)
	cp := *ctrl
	return &cp, cancelled, err
}

// ClearSkip 解除当前任务链的 skip（用户明确要求恢复测试）：推进代际，允许新一轮验收。
func (c *Controller) ClearSkip(ctx context.Context, scope Scope, by string) (*Control, error) {
	if c == nil {
		return &Control{AcceptanceGeneration: 1}, nil
	}
	scope = scope.Normalize()
	if by == "" {
		by = "user"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ctrl := c.loadLocked(ctx, scope)
	if !ctrl.SkipAcceptance {
		cp := *ctrl
		return &cp, nil
	}
	ctrl.SkipAcceptance = false
	ctrl.SkipReason = ""
	ctrl.SkipRequestedBy = ""
	ctrl.AcceptanceGeneration++
	ctrl.State = StateIdle
	ctrl.Note = "skip cleared by " + by
	key := ctrl.RunKey(scope.TaskRevision, "")
	err := c.saveLocked(ctx, ctrl)
	c.appendEvent(ctx, key, RunEventSkipCleared, "by="+by)
	c.notify(scope.SessionID, RunEventSkipCleared, "验收跳过已解除（"+by+"），后续任务恢复验收")
	cp := *ctrl
	return &cp, err
}

// SetWorkDirMode 记录工作目录生效模式；mode=off 时立即作废该目录内全部活跃验收
// （推进代际 + 取消运行 + 状态落 disabled），并返回被取消的运行数。
// 相同模式重复设置是幂等控制：不重复推进代际、落库或写事件。跨重启后内存 mode
// 为空时，也以持久化 off+disabled 记录判重，避免首次重复 off 再制造新代际。
func (c *Controller) SetWorkDirMode(ctx context.Context, workDir, mode string) (int, error) {
	if c == nil {
		return 0, nil
	}
	wd := NormalizeWorkDir(workDir)
	mode = strings.ToLower(strings.TrimSpace(mode))
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.modes[wd] == mode {
		return 0, nil
	}
	c.modes[wd] = mode
	if mode != "off" {
		return 0, nil
	}
	var cancelKeys []RunKey
	for tk, a := range c.active {
		if a != nil && a.workDir == wd {
			cancelKeys = append(cancelKeys, a.key)
			if a.cancel != nil {
				a.cancel()
			}
			delete(c.active, tk)
		}
	}
	cancelled := len(cancelKeys)
	list, err := c.store.ListWorkDir(ctx, wd)
	if err != nil {
		err = fmt.Errorf("list workdir controls: %w", err)
	}
	changed := make([]*Control, 0, len(list))
	for _, ctrl := range list {
		key := Scope{SessionID: ctrl.SessionID, LogicalTaskID: ctrl.LogicalTaskID}.Normalize()
		if ctrl.TesterModeSnapshot == "off" && ctrl.State == StateDisabled {
			c.cache[key.TaskKey()] = ctrl
			continue
		}
		ctrl.TesterModeSnapshot = "off"
		ctrl.State = StateDisabled
		ctrl.AcceptanceGeneration++
		ctrl.Note = "tester mode off (workdir)"
		c.cache[key.TaskKey()] = ctrl
		if e := c.saveLocked(ctx, ctrl); e != nil && err == nil {
			err = e
		}
		changed = append(changed, ctrl)
	}
	for _, k := range cancelKeys {
		c.appendEvent(ctx, k, RunEventCancelled, "tester_mode_off")
		ev := k
		ev.RunID = ""
		c.appendEvent(ctx, ev, RunEventGeneration, "tester_mode_off")
	}
	for _, ctrl := range changed {
		c.notify(ctrl.SessionID, RunEventModeChanged,
			fmt.Sprintf("测试助手已关闭（工作目录生效）：活跃验收已取消 %d 个", cancelled))
	}
	return cancelled, err
}

// Mode 返回工作目录最近一次已知模式（未记录返回空串）。
func (c *Controller) Mode(workDir string) string {
	if c == nil {
		return ""
	}
	wd := NormalizeWorkDir(workDir)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.modes[wd]
}

// RegisterMode 记录模式但不作废运行（内部/测试用；等价非 off 的 SetWorkDirMode）。
func (c *Controller) RegisterMode(workDir, mode string) {
	_, _ = c.SetWorkDirMode(context.Background(), workDir, mode)
}

// FenceSession 用户停止/会话终止时围栏：作废该会话全部活跃验收并推进代际。
//
// 幂等：没有活跃运行且状态已非进行中时只返回 0，不再反复推进代际（§9.1 第 6 条）。
func (c *Controller) FenceSession(ctx context.Context, sessionID, reason string) int {
	if c == nil || sessionID == "" {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cancelled := 0
	for tk, a := range c.active {
		if a == nil || a.key.SessionID != sessionID {
			continue
		}
		delete(c.active, tk)
		if a.cancel != nil {
			a.cancel()
		}
		cancelled++
		c.appendEvent(ctx, a.key, RunEventCancelled, reason)
	}
	if cancelled > 0 {
		c.notify(sessionID, RunEventSessionStop, fmt.Sprintf("停止已围栏：取消验收运行 %d 个（%s）", cancelled, reason))
	}
	// 进程内缓存 + 持久化记录都推进代际：重启后旧 key 依旧作废。
	connected := map[string]bool{}
	for tk, ctrl := range c.cache {
		if ctrl == nil || ctrl.SessionID != sessionID {
			continue
		}
		connected[tk] = true
		c.fenceControlLocked(ctx, ctrl, reason)
	}
	// store 中尚未进缓存的控制记录（如重启后尚未访问过的任务链）一并围栏。
	list, err := c.store.ListSession(ctx, sessionID)
	if err != nil {
		return cancelled
	}
	for _, ctrl := range list {
		if ctrl == nil {
			continue
		}
		scope := Scope{SessionID: ctrl.SessionID, LogicalTaskID: ctrl.LogicalTaskID}.Normalize()
		tk := scope.TaskKey()
		if connected[tk] {
			continue
		}
		c.cache[tk] = ctrl
		c.fenceControlLocked(ctx, ctrl, reason)
	}
	return cancelled
}

// fenceControlLocked 推进代际并标 disabled/cancelled（仅在确有必要时写库）。
func (c *Controller) fenceControlLocked(ctx context.Context, ctrl *Control, reason string) {
	active := ctrl.State == StateDispatching || ctrl.State == StateRunning || ctrl.State == StateEvaluating
	if !active && ctrl.State != StateIdle {
		return
	}
	ctrl.AcceptanceGeneration++
	ctrl.State = StateCancelled
	ctrl.Note = "session stop: " + reason
	_ = c.saveLocked(ctx, ctrl)
	key := ctrl.RunKey(ctrl.TaskRevision, "")
	c.appendEvent(ctx, key, RunEventSessionStop, reason)
}

// ActiveRuns 返回会话内活跃验收运行数（停止回执/诊断用）。
func (c *Controller) ActiveRuns(sessionID string) int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, a := range c.active {
		if a != nil && a.key.SessionID == sessionID {
			n++
		}
	}
	return n
}

// ActiveWorkDirRuns 返回工作目录内活跃验收运行数。
func (c *Controller) ActiveWorkDirRuns(workDir string) int {
	if c == nil {
		return 0
	}
	wd := NormalizeWorkDir(workDir)
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, a := range c.active {
		if a != nil && a.workDir == wd {
			n++
		}
	}
	return n
}

// ActiveKeys 返回会话内活跃运行的 key 快照（诊断/前端回执用）。
func (c *Controller) ActiveKeys(sessionID string) []RunKey {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []RunKey
	for _, a := range c.active {
		if a != nil && a.key.SessionID == sessionID {
			out = append(out, a.key)
		}
	}
	return out
}

// Events 读取会话+任务链的运行事件（诊断端点/测试用）。
func (c *Controller) Events(ctx context.Context, sessionID, logicalTaskID string) ([]RunEvent, error) {
	if c == nil {
		return nil, nil
	}
	if logicalTaskID == "" {
		logicalTaskID = LegacyTaskID
	}
	return c.store.ListEvents(ctx, sessionID, logicalTaskID)
}

// ---------------------------------------------------------------------------
// 明确控制短语识别（自然语言 → 结构化控制事件）
// ---------------------------------------------------------------------------

var (
	// 否定/停止词 + 测试/验收（后面必须是边界，避免"不要测试环境的数据"误命中）。
	skipAcceptanceRe = regexp.MustCompile(`(?:不要|不用|不必|无需|别|停止|停掉|取消|关掉|关闭)(?:(?:再|继续|做|进行|跑|搞|要)\s*){0,2}(?:测试|验收)(?:了|吧|啦|呀)?(?:$|[，,。；;！!\s])`)
	// "跳过/略过/免掉 测试|验收"。
	skipByPassRe = regexp.MustCompile(`(?:跳过|略过|免掉|省掉)\s*(?:测试|验收)`)
	// "别再测了/不要测了"（省略"试"）。
	skipShortRe = regexp.MustCompile(`(?:不要|不用|别)(?:再)?\s*测(?:了|吧|啦)?(?:$|[，,。；;！!\s])`)
	// 反否决：明确"不要跳过/不要省略测试"不算 skip。
	skipNegatedRe = regexp.MustCompile(`(?:不要|别|不能|不得)\s*(?:跳过|略过|省略|免掉)`)
)

// DetectSkipAcceptance 从用户原话识别"当前任务跳过验收"的明确控制意图。
// 返回 (命中, 命中短语)。识别刻意保守：只有明确的停止/跳过短语才命中，
// "不要测试环境的数据"这类局部否定不命中（否定词后必须紧跟测试/验收并到句边界）。
func DetectSkipAcceptance(text string) (bool, string) {
	t := strings.TrimSpace(text)
	if t == "" {
		return false, ""
	}
	if skipNegatedRe.MatchString(t) {
		return false, ""
	}
	for _, re := range []*regexp.Regexp{skipByPassRe, skipAcceptanceRe, skipShortRe} {
		if m := re.FindString(t); m != "" {
			return true, strings.TrimSpace(m)
		}
	}
	return false, ""
}

// DetectResumeAcceptance 从用户原话识别"恢复验收"的明确意图（解除 skip）。
func DetectResumeAcceptance(text string) (bool, string) {
	re := regexp.MustCompile(`(?:恢复|重新|继续|开始|开启|打开)\s*(?:测试|验收)`)
	if m := re.FindString(text); m != "" {
		return true, strings.TrimSpace(m)
	}
	return false, ""
}

// ---------------------------------------------------------------------------
// MemoryStore：默认内存实现（单元测试 / 未接 DB 的进程内装配）
// ---------------------------------------------------------------------------

// MemoryStore 内存控制记录与事件存储（并发安全）。
type MemoryStore struct {
	mu      sync.Mutex
	records map[string]*Control // 会话|任务链 -> 记录
	events  []RunEvent
	seq     int64
}

// NewMemoryStore 构造内存存储。
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{records: make(map[string]*Control)}
}

func memKey(sessionID, taskID string) string { return sessionID + "|" + taskID }

// Load 读取记录副本。
func (m *MemoryStore) Load(_ context.Context, sessionID, logicalTaskID string) (*Control, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.records[memKey(sessionID, logicalTaskID)]
	if !ok {
		return nil, nil
	}
	cp := *rec
	return &cp, nil
}

// Save 覆盖写记录。
func (m *MemoryStore) Save(_ context.Context, c *Control) error {
	if c == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *c
	if cp.UpdatedAt.IsZero() {
		cp.UpdatedAt = time.Now()
	}
	m.records[memKey(c.SessionID, c.LogicalTaskID)] = &cp
	return nil
}

// ListSession 列出会话记录副本。
func (m *MemoryStore) ListSession(_ context.Context, sessionID string) ([]*Control, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Control, 0, len(m.records))
	for _, rec := range m.records {
		if rec.SessionID != sessionID {
			continue
		}
		cp := *rec
		out = append(out, &cp)
	}
	return out, nil
}

// ListWorkDir 列出工作目录记录副本。
func (m *MemoryStore) ListWorkDir(_ context.Context, workDir string) ([]*Control, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Control, 0, len(m.records))
	for _, rec := range m.records {
		if NormalizeWorkDir(rec.WorkDir) != workDir {
			continue
		}
		cp := *rec
		out = append(out, &cp)
	}
	return out, nil
}

// AppendEvent 追加事件（自增 ID）。
func (m *MemoryStore) AppendEvent(_ context.Context, ev RunEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	ev.ID = m.seq
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now()
	}
	m.events = append(m.events, ev)
	return nil
}

// ListEvents 读取会话+任务链事件。
func (m *MemoryStore) ListEvents(_ context.Context, sessionID, logicalTaskID string) ([]RunEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []RunEvent
	for _, ev := range m.events {
		if ev.SessionID != sessionID || ev.LogicalTaskID != logicalTaskID {
			continue
		}
		out = append(out, ev)
	}
	return out, nil
}

// AllEvents 读取全部事件（测试/诊断用）。
func (m *MemoryStore) AllEvents() []RunEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RunEvent, len(m.events))
	copy(out, m.events)
	return out
}

// ---------------------------------------------------------------------------
// PGStore：PostgreSQL 实现（原 store_pg.go 合并至此：新建文件不被 LSP 索引）
// ---------------------------------------------------------------------------

// store_pg.go 控制面 PostgreSQL 实现。
//
// 两张表（migrations/021_acceptance_control.sql 供审计参照，运行时权威 DDL 在此）：
//   acceptance_controls     —— 当前控制投影（每会话每任务链一行，状态只 UPDATE）
//   acceptance_run_events   —— append-only 运行事件底账
//
// 硬约定：两表都带 owner 列（多租户预留）；会话显式删除时纳入 sessionScopedTables
// 级联清单；事件只追加，投影可由事件重建。

// EnsureAcceptanceControlSchema 幂等建控制记录两表。
func EnsureAcceptanceControlSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return nil
	}
	_, err := db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS acceptance_controls (
    session_id            VARCHAR(80) NOT NULL,
    logical_task_id       VARCHAR(160) NOT NULL,
    owner                 VARCHAR(64) NOT NULL DEFAULT '',
    work_dir              TEXT NOT NULL DEFAULT '',
    task_revision         BIGINT NOT NULL DEFAULT 0,
    acceptance_generation BIGINT NOT NULL DEFAULT 0,
    skip_acceptance       BOOLEAN NOT NULL DEFAULT FALSE,
    skip_reason           TEXT NOT NULL DEFAULT '',
    skip_requested_by     VARCHAR(80) NOT NULL DEFAULT '',
    tester_mode_snapshot  VARCHAR(16) NOT NULL DEFAULT '',
    state                 VARCHAR(32) NOT NULL DEFAULT 'idle',
    last_run_id           VARCHAR(80) NOT NULL DEFAULT '',
    last_run_at           TIMESTAMPTZ,
    note                  TEXT NOT NULL DEFAULT '',
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (session_id, logical_task_id)
);
CREATE INDEX IF NOT EXISTS idx_acceptance_controls_owner
    ON acceptance_controls (owner, session_id);
CREATE INDEX IF NOT EXISTS idx_acceptance_controls_workdir
    ON acceptance_controls (work_dir);

CREATE TABLE IF NOT EXISTS acceptance_run_events (
    id                    BIGSERIAL PRIMARY KEY,
    session_id            VARCHAR(80) NOT NULL,
    logical_task_id       VARCHAR(160) NOT NULL,
    owner                 VARCHAR(64) NOT NULL DEFAULT '',
    task_revision         BIGINT NOT NULL DEFAULT 0,
    acceptance_generation BIGINT NOT NULL DEFAULT 0,
    run_id                VARCHAR(80) NOT NULL DEFAULT '',
    kind                  VARCHAR(48) NOT NULL,
    detail                TEXT NOT NULL DEFAULT '',
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_acceptance_run_events_session
    ON acceptance_run_events (session_id, logical_task_id, id);
`)
	return err
}

// PGStore 控制记录 PostgreSQL 实现。
type PGStore struct {
	db *sql.DB
}

// NewPGStore 构造 PG 存储（db 为 nil 时各方法退化为内存语义的空结果）。
func NewPGStore(db *sql.DB) *PGStore { return &PGStore{db: db} }

// Load 读取控制记录。
func (s *PGStore) Load(ctx context.Context, sessionID, logicalTaskID string) (*Control, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	row := s.db.QueryRowContext(ctx, `
SELECT owner, session_id, logical_task_id, work_dir, task_revision, acceptance_generation,
       skip_acceptance, skip_reason, skip_requested_by, tester_mode_snapshot, state,
       last_run_id, last_run_at, note, updated_at
  FROM acceptance_controls
 WHERE session_id = $1 AND logical_task_id = $2`, sessionID, logicalTaskID)
	var (
		c        Control
		lastRun  sql.NullString
		lastRunA sql.NullTime
	)
	err := row.Scan(&c.Owner, &c.SessionID, &c.LogicalTaskID, &c.WorkDir, &c.TaskRevision,
		&c.AcceptanceGeneration, &c.SkipAcceptance, &c.SkipReason, &c.SkipRequestedBy,
		&c.TesterModeSnapshot, &c.State, &lastRun, &lastRunA, &c.Note, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.LastRunID = lastRun.String
	if lastRunA.Valid {
		c.LastRunAt = lastRunA.Time
	}
	return &c, nil
}

// Save 覆盖写（按 (session_id, logical_task_id) upsert）。
func (s *PGStore) Save(ctx context.Context, c *Control) error {
	if s == nil || s.db == nil || c == nil {
		return nil
	}
	if c.UpdatedAt.IsZero() {
		c.UpdatedAt = time.Now()
	}
	var lastRunAt any
	if !c.LastRunAt.IsZero() {
		lastRunAt = c.LastRunAt
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO acceptance_controls
  (session_id, logical_task_id, owner, work_dir, task_revision, acceptance_generation,
   skip_acceptance, skip_reason, skip_requested_by, tester_mode_snapshot, state,
   last_run_id, last_run_at, note, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
ON CONFLICT (session_id, logical_task_id) DO UPDATE SET
   owner = EXCLUDED.owner,
   work_dir = EXCLUDED.work_dir,
   task_revision = EXCLUDED.task_revision,
   acceptance_generation = EXCLUDED.acceptance_generation,
   skip_acceptance = EXCLUDED.skip_acceptance,
   skip_reason = EXCLUDED.skip_reason,
   skip_requested_by = EXCLUDED.skip_requested_by,
   tester_mode_snapshot = EXCLUDED.tester_mode_snapshot,
   state = EXCLUDED.state,
   last_run_id = EXCLUDED.last_run_id,
   last_run_at = EXCLUDED.last_run_at,
   note = EXCLUDED.note,
   updated_at = EXCLUDED.updated_at`,
		c.SessionID, c.LogicalTaskID, c.Owner, c.WorkDir, c.TaskRevision, c.AcceptanceGeneration,
		c.SkipAcceptance, c.SkipReason, c.SkipRequestedBy, c.TesterModeSnapshot, c.State,
		c.LastRunID, lastRunAt, c.Note, c.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save acceptance control: %w", err)
	}
	return nil
}

// ListSession 列出会话内控制记录。
func (s *PGStore) ListSession(ctx context.Context, sessionID string) ([]*Control, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	return s.query(ctx, `WHERE session_id = $1 ORDER BY updated_at DESC`, sessionID)
}

// ListWorkDir 列出工作目录内控制记录。
func (s *PGStore) ListWorkDir(ctx context.Context, workDir string) ([]*Control, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	return s.query(ctx, `WHERE lower(work_dir) = lower($1) ORDER BY updated_at DESC`, workDir)
}

func (s *PGStore) query(ctx context.Context, where string, arg any) ([]*Control, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT owner, session_id, logical_task_id, work_dir, task_revision, acceptance_generation,
       skip_acceptance, skip_reason, skip_requested_by, tester_mode_snapshot, state,
       last_run_id, last_run_at, note, updated_at
  FROM acceptance_controls `+where, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Control
	for rows.Next() {
		var (
			c        Control
			lastRun  sql.NullString
			lastRunA sql.NullTime
		)
		if err := rows.Scan(&c.Owner, &c.SessionID, &c.LogicalTaskID, &c.WorkDir, &c.TaskRevision,
			&c.AcceptanceGeneration, &c.SkipAcceptance, &c.SkipReason, &c.SkipRequestedBy,
			&c.TesterModeSnapshot, &c.State, &lastRun, &lastRunA, &c.Note, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.LastRunID = lastRun.String
		if lastRunA.Valid {
			c.LastRunAt = lastRunA.Time
		}
		out = append(out, &c)
	}
	return out, rows.Err()
}

// AppendEvent 追加运行事件。
func (s *PGStore) AppendEvent(ctx context.Context, ev RunEvent) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO acceptance_run_events
  (session_id, logical_task_id, owner, task_revision, acceptance_generation, run_id, kind, detail)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		ev.SessionID, ev.LogicalTaskID, ev.Owner, ev.TaskRevision, ev.Generation, ev.RunID, ev.Kind, ev.Detail)
	return err
}

// ListEvents 读取会话+任务链事件。
func (s *PGStore) ListEvents(ctx context.Context, sessionID, logicalTaskID string) ([]RunEvent, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, session_id, logical_task_id, owner, task_revision, acceptance_generation, run_id, kind, detail, created_at
  FROM acceptance_run_events
 WHERE session_id = $1 AND logical_task_id = $2
 ORDER BY id ASC`, sessionID, logicalTaskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunEvent
	for rows.Next() {
		var ev RunEvent
		if err := rows.Scan(&ev.ID, &ev.SessionID, &ev.LogicalTaskID, &ev.Owner, &ev.TaskRevision,
			&ev.Generation, &ev.RunID, &ev.Kind, &ev.Detail, &ev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
