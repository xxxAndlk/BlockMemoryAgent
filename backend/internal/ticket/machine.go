package ticket

// machine.go 工单状态机（唯一权威）。
//
// 设计取舍：**表驱动 + 纯函数**，不做成有状态的对象。
// 理由：状态迁移的合法性判断与"谁的工单、现在什么状态"完全由入参决定，
// 做成对象就必须持有锁、必须让 core 与 store 共享同一实例，反而多一层耦合和竞态面。
// 表驱动还有个直接好处——单测可以穷举全部 12×12 组合，一条不漏。

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// transition 一条合法迁移。
type transition struct {
	from Status
	to   Status
	// actors 允许发起这条迁移的发起方。空 = 不限（Core 内部触发的都放行）。
	actors []ActorType
	// why 人类可读的触发条件，写进错误信息与审计说明。
	why string
}

// transitions 状态迁移表。**与计划 §5.3 逐条对应**；新增边必须同时改这里与文档。
var transitions = []transition{
	// 入口
	{StatusBacklog, StatusReady, nil, "依赖满足 / 预算与并发许可"},
	{StatusReady, StatusAssigned, []ActorType{ActorRouter, ActorCore}, "派工"},

	// 执行
	{StatusAssigned, StatusRunning, []ActorType{ActorBot, ActorCore, ActorSystem}, "Worker 启动"},
	{StatusAssigned, StatusFailed, []ActorType{ActorCore, ActorSystem}, "派工中断/执行体丢失"},
	{StatusRunning, StatusDiscussing, []ActorType{ActorHuman, ActorRouter, ActorBot}, "用户要求先讨论"},
	{StatusDiscussing, StatusRunning, []ActorType{ActorHuman, ActorRouter, ActorBot}, "用户说继续"},
	{StatusRunning, StatusWaitingHuman, []ActorType{ActorBot}, "Worker 提问（有预算）"},
	{StatusWaitingHuman, StatusRunning, []ActorType{ActorHuman, ActorSystem}, "答复落地"},
	{StatusRunning, StatusAwaitingRouter, []ActorType{ActorBot}, "Worker 触限"},
	{StatusAwaitingRouter, StatusRunning, []ActorType{ActorRouter}, "总管决定续跑"},

	// 交付与验收
	{StatusRunning, StatusPendingAcceptance, []ActorType{ActorBot}, "Worker 交付"},
	{StatusPendingAcceptance, StatusDone, []ActorType{ActorHuman, ActorRouter, ActorSystem}, "验收通过"},
	// 退回返工：**直接回 ready**（计划 §5.3），不是中间态；attempt_no 由 Apply 递增。
	{StatusPendingAcceptance, StatusReady, []ActorType{ActorHuman, ActorRouter}, "验收不通过，退回返工"},

	// 失败与阻塞
	{StatusRunning, StatusFailed, []ActorType{ActorBot, ActorRouter, ActorCore, ActorSystem}, "不可重试失败 / 熔断"},
	{StatusWaitingHuman, StatusFailed, []ActorType{ActorCore, ActorSystem}, "等待超时且不可逆"},
	{StatusAwaitingRouter, StatusFailed, []ActorType{ActorRouter}, "总管放弃"},
	{StatusRunning, StatusBlocked, []ActorType{ActorBot, ActorRouter, ActorCore}, "依赖未就绪"},
	{StatusBlocked, StatusReady, []ActorType{ActorCore, ActorRouter, ActorSystem}, "依赖恢复"},
	{StatusBacklog, StatusBlocked, []ActorType{ActorCore, ActorRouter}, "发现依赖缺失"},

	// 常驻任务的停止与复活（S6，2026-12-06）。
	//
	// 常驻任务（ticket_kind=resident）不挂完成回调、不进 pending_acceptance——
	// 它的"跑着"就是 running。停止必须是**显式动作**（不设超时自动停：否则
	// "监听微信群"会在没人注意时悄悄死掉）。
	//
	// 复活走 stopped → running 而不是 stopped → ready：停止不是失败，不需要
	// 重新派工，接着跑就行（attempt_no 不递增——它不是一个新尝试）。
	{StatusRunning, StatusStopped, []ActorType{ActorHuman, ActorRouter}, "用户显式停止常驻任务"},
	{StatusStopped, StatusRunning, []ActorType{ActorHuman, ActorRouter}, "重新启动常驻任务"},

	// 失败后重摇（保留既有语义：failed 不是终止，可被重新排期）
	{StatusFailed, StatusReady, []ActorType{ActorHuman, ActorRouter}, "重摇"},

	// 取消：非终态一律可取消
	{StatusBacklog, StatusCancelled, nil, "取消"},
	{StatusReady, StatusCancelled, nil, "取消"},
	{StatusAssigned, StatusCancelled, nil, "取消"},
	{StatusRunning, StatusCancelled, nil, "取消"},
	{StatusDiscussing, StatusCancelled, nil, "取消"},
	{StatusWaitingHuman, StatusCancelled, nil, "取消"},
	{StatusAwaitingRouter, StatusCancelled, nil, "取消"},
	{StatusPendingAcceptance, StatusCancelled, nil, "取消"},
	{StatusFailed, StatusCancelled, nil, "取消"},
	{StatusBlocked, StatusCancelled, nil, "取消"},
	{StatusStopped, StatusCancelled, nil, "取消"},
}

// transitionIndex 预建索引，避免每次线性扫描。
var transitionIndex = func() map[Status]map[Status]transition {
	idx := make(map[Status]map[Status]transition, len(transitions))
	for _, tr := range transitions {
		m, ok := idx[tr.from]
		if !ok {
			m = make(map[Status]transition)
			idx[tr.from] = m
		}
		m[tr.to] = tr
	}
	return idx
}()

// ErrIllegalTransition 非法迁移哨兵，便于调用方 errors.Is 判类别。
var ErrIllegalTransition = fmt.Errorf("ticket: illegal transition")

// CanTransit 判断从 from 到 to 在 actor 发起下是否合法。
func CanTransit(from, to Status, actor ActorType) bool {
	targets, ok := transitionIndex[from]
	if !ok {
		return false
	}
	tr, ok := targets[to]
	if !ok {
		return false
	}
	if len(tr.actors) == 0 {
		return true // 不限发起方
	}
	return slices.Contains(tr.actors, actor)
}

// AllowedNext 返回从 from 出发的全部合法目标状态（按名字排序，便于断言与展示）。
func AllowedNext(from Status) []Status {
	targets, ok := transitionIndex[from]
	if !ok {
		return nil
	}
	out := make([]Status, 0, len(targets))
	for to := range targets {
		out = append(out, to)
	}
	slices.Sort(out)
	return out
}

// TransitError 迁移被拒的详细原因。
type TransitError struct {
	From  Status
	To    Status
	Actor ActorType
	// Reason 具体的拒绝理由（未知状态 / 无此边 / 发起方不允许）。
	Reason string
}

// Error 实现 error。
func (e *TransitError) Error() string {
	return fmt.Sprintf("%s: %s → %s (actor=%s): %s", ErrIllegalTransition.Error(), e.From, e.To, e.Actor, e.Reason)
}

// Unwrap 支持 errors.Is(err, ErrIllegalTransition)。
func (e *TransitError) Unwrap() error { return ErrIllegalTransition }

// CanTransitDetail 带原因的版本，供错误信息与调试。
func CanTransitDetail(from, to Status, actor ActorType) error {
	if !from.Valid() {
		return &TransitError{From: from, To: to, Actor: actor, Reason: "unknown from status"}
	}
	if !to.Valid() {
		return &TransitError{From: from, To: to, Actor: actor, Reason: "unknown to status"}
	}
	if from.IsTerminal() {
		return &TransitError{From: from, To: to, Actor: actor, Reason: "terminal status cannot transit"}
	}
	targets, ok := transitionIndex[from]
	if !ok {
		return &TransitError{From: from, To: to, Actor: actor, Reason: "no transitions from this status"}
	}
	tr, ok := targets[to]
	if !ok {
		allowed := make([]string, 0, len(targets))
		for x := range targets {
			allowed = append(allowed, string(x))
		}
		sort.Strings(allowed)
		return &TransitError{From: from, To: to, Actor: actor,
			Reason: "not an allowed edge (allowed: " + strings.Join(allowed, ", ") + ")"}
	}
	if len(tr.actors) == 0 {
		return nil
	}
	if slices.Contains(tr.actors, actor) {
		return nil
	}
	names := make([]string, 0, len(tr.actors))
	for _, a := range tr.actors {
		names = append(names, string(a))
	}
	return &TransitError{From: from, To: to, Actor: actor,
		Reason: "actor not allowed for this edge (allowed: " + strings.Join(names, ", ") + ")"}
}

// ---- 迁移的副作用 ----

// Outcome 一次迁移对工单的改动（由 Core 落库时应用）。
type Outcome struct {
	// AttemptNo 迁移后的尝试号（仅退回返工时递增，其余保持）。
	AttemptNo int
	// ClearAskCount 是否清零提问计数（新 attempt 重置预算）。
	ClearAskCount bool
	// ClearLastError 是否清掉上轮错误（重新就绪时）。
	ClearLastError bool
	// Note 审计备注。
	Note string
}

// Apply 在 t 上执行一次迁移，返回改动后的工单与副作用说明。
//
// 校验顺序刻意如此：先判边（含 actor），再判**业务约束**，最后才改。
// 顺序反了会出现"业务检查通过但边不存在"的怪错误，或者在拒绝前就把字段改了。
func Apply(t Ticket, to Status, actor ActorType, limits Limits) (Ticket, Outcome, error) {
	if err := CanTransitDetail(t.Status, to, actor); err != nil {
		return t, Outcome{}, err
	}

	out := Outcome{AttemptNo: t.EffectiveAttemptNo()}

	// 业务约束 1：退回返工 → 尝试号 +1、提问预算重置、清掉上轮错误。
	// 计划 §5.3「旧尝试只标不删」——旧 attempt 行的留档由 store 负责，这里只算新号。
	if t.Status == StatusPendingAcceptance && to == StatusReady {
		out.AttemptNo = t.EffectiveAttemptNo() + 1
		out.ClearAskCount = true
		out.ClearLastError = true
		out.Note = fmt.Sprintf("退回返工，第 %d 次尝试", out.AttemptNo)
	}

	// 业务约束 2：重摇（failed → ready）同样算新尝试。
	// 不复用同一 attempt 号：产物路径按 attempt 分目录，复用会覆盖上轮产物。
	if t.Status == StatusFailed && to == StatusReady {
		out.AttemptNo = t.EffectiveAttemptNo() + 1
		out.ClearAskCount = true
		out.ClearLastError = true
		out.Note = fmt.Sprintf("重新排期，第 %d 次尝试", out.AttemptNo)
	}

	// 业务约束 3：进入 waiting_human 必须还有提问预算。
	// 预算耗尽时不硬拒（那会让 Worker 卡死在"想问不能问"），而是拒绝这条迁移，
	// 让上层改走 awaiting_router —— 由总管决定放弃还是请人。
	if to == StatusWaitingHuman {
		if limits.AskBudget > 0 && t.AskCount >= limits.AskBudget {
			return t, Outcome{}, &TransitError{
				From: t.Status, To: to, Actor: actor,
				Reason: fmt.Sprintf("ask budget exhausted (%d/%d)", t.AskCount, limits.AskBudget),
			}
		}
	}

	// 业务约束 4：拆单深度上限。
	if limits.MaxDepth > 0 && t.Depth > limits.MaxDepth {
		return t, Outcome{}, &TransitError{
			From: t.Status, To: to, Actor: actor,
			Reason: fmt.Sprintf("ticket depth %d exceeds limit %d", t.Depth, limits.MaxDepth),
		}
	}

	next := t
	next.Status = to
	next.AttemptNo = out.AttemptNo
	if out.ClearAskCount {
		next.AskCount = 0
	}
	if out.ClearLastError {
		next.LastError = ""
	}
	return next, out, nil
}

// Limits 迁移期的业务约束（来自配置 agent.superagent.*）。
type Limits struct {
	// AskBudget 单工单提问预算；0 = 不限。
	AskBudget int
	// MaxDepth 拆单深度上限；0 = 不限。
	MaxDepth int
}
