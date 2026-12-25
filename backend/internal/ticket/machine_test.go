package ticket

import (
	"errors"
	"strings"
	"testing"
)

// TestTransitionTableMatchesPlan 迁移表必须与计划 §5.3 逐条一致。
// 这条测试是"文档与代码不漂移"的锚——加了边却忘了改文档，这里就会红。
func TestTransitionTableMatchesPlan(t *testing.T) {
	want := map[string]bool{
		// 入口
		"backlog->ready":  true,
		"ready->assigned": true,
		// 执行
		"assigned->running":        true,
		"running->discussing":      true,
		"discussing->running":      true,
		"running->waiting_human":   true,
		"waiting_human->running":   true,
		"running->awaiting_router": true,
		"awaiting_router->running": true,
		// 交付
		"running->pending_acceptance": true,
		"pending_acceptance->done":    true,
		"pending_acceptance->ready":   true, // 退回返工
		// 失败阻塞
		"running->failed":         true,
		"assigned->failed":        true, // 派工/执行进程重启丢失，对账回收
		"waiting_human->failed":   true,
		"awaiting_router->failed": true,
		"running->blocked":        true,
		"blocked->ready":          true,
		"backlog->blocked":        true,
		"failed->ready":           true, // 重摇
		// 常驻任务的停止与复活（S6，2026-12-06）：
		// stopped 不进 IsActive、不挂完成回调，只有用户显式停/起才动。
		"running->stopped": true,
		"stopped->running": true,
		// stopped 虽然在 IsTerminal 里（不再占 Worker 槽、不挂回调），
		// 但状态机仍留了一条 stopped→cancelled，供用户彻底取消常驻任务。
		"stopped->cancelled": true,
	}
	// 取消边：全部非终态 → cancelled
	for _, s := range AllStatuses() {
		if s.IsTerminal() {
			continue
		}
		want[string(s)+"->cancelled"] = true
	}

	got := map[string]bool{}
	for _, tr := range transitions {
		got[string(tr.from)+"->"+string(tr.to)] = true
	}

	for k := range want {
		if !got[k] {
			t.Errorf("计划里有但代码缺的迁移: %s", k)
		}
	}
	for k := range got {
		if !want[k] {
			t.Errorf("代码里有但计划没写的迁移: %s", k)
		}
	}
}

// TestTerminalCannotTransit 终态不可再迁。
func TestTerminalCannotTransit(t *testing.T) {
	for _, from := range []Status{StatusDone, StatusCancelled} {
		if !from.IsTerminal() {
			t.Fatalf("%s 应为终态", from)
		}
		for _, to := range AllStatuses() {
			if CanTransit(from, to, ActorHuman) {
				t.Errorf("%s → %s 不该允许（终态）", from, to)
			}
		}
	}
}

// TestNoSelfTransition 不允许原地迁移（会造成无意义审计行与死循环风险）。
func TestNoSelfTransition(t *testing.T) {
	for _, s := range AllStatuses() {
		if CanTransit(s, s, ActorCore) {
			t.Errorf("%s → %s 自迁不该允许", s, s)
		}
	}
}

// TestActorRestrictions 关键边的发起方限制。
func TestActorRestrictions(t *testing.T) {
	cases := []struct {
		from, to Status
		actor    ActorType
		want     bool
		why      string
	}{
		// 派工只能总管/Core 发起，Bot 不能给自己派活
		{StatusReady, StatusAssigned, ActorRouter, true, "总管派工"},
		{StatusReady, StatusAssigned, ActorBot, false, "Bot 不能自派"},
		{StatusReady, StatusAssigned, ActorHuman, false, "用户不直接改状态"},
		// 提问只能 Worker 发起（用户不可能"让工单进入等自己"）
		{StatusRunning, StatusWaitingHuman, ActorBot, true, "Worker 提问"},
		{StatusRunning, StatusWaitingHuman, ActorHuman, false, "用户不能把工单置为等自己"},
		// 答复只能人/系统落地（Bot 不能自答）
		{StatusWaitingHuman, StatusRunning, ActorHuman, true, "人答复"},
		{StatusWaitingHuman, StatusRunning, ActorBot, false, "Bot 不能自答"},
		// 触限上报与续跑决策分属两侧
		{StatusRunning, StatusAwaitingRouter, ActorBot, true, "Worker 触限上报"},
		{StatusRunning, StatusAwaitingRouter, ActorRouter, false, "总管不能替 Worker 上报触限"},
		{StatusAwaitingRouter, StatusRunning, ActorRouter, true, "总管决定续跑"},
		{StatusAwaitingRouter, StatusRunning, ActorBot, false, "Bot 不能自行续跑"},
		// 验收只能人/总管做
		{StatusPendingAcceptance, StatusDone, ActorHuman, true, "人验收"},
		{StatusPendingAcceptance, StatusDone, ActorBot, false, "Bot 不能自验收"},
		// 取消不限发起方
		{StatusRunning, StatusCancelled, ActorHuman, true, "人取消"},
		{StatusRunning, StatusCancelled, ActorBot, true, "Bot 可取消（失败路径）"},
	}
	for _, c := range cases {
		if got := CanTransit(c.from, c.to, c.actor); got != c.want {
			t.Errorf("%s→%s actor=%s: got %v want %v (%s)",
				c.from, c.to, c.actor, got, c.want, c.why)
		}
	}
}

// TestCanTransitDetail_Reasons 拒绝时必须给出可操作原因（不是光秃秃的 false）。
func TestCanTransitDetail_Reasons(t *testing.T) {
	err := CanTransitDetail(StatusRunning, StatusDone, ActorHuman)
	if err == nil {
		t.Fatal("running→done 应被拒（必须先 pending_acceptance）")
	}
	if !errors.Is(err, ErrIllegalTransition) {
		t.Errorf("应可 errors.Is(ErrIllegalTransition), got %v", err)
	}
	if !strings.Contains(err.Error(), "pending_acceptance") {
		t.Errorf("错误应列出允许的目标，got %v", err)
	}
}

// TestCannotSkipAcceptance 交付必经 pending_acceptance（计划 §8 验收闭环）。
func TestCannotSkipAcceptance(t *testing.T) {
	if CanTransit(StatusRunning, StatusDone, ActorHuman) {
		t.Error("running 不能直接 done——必须经 pending_acceptance")
	}
	if CanTransit(StatusAssigned, StatusDone, ActorHuman) {
		t.Error("assigned 不能直接 done")
	}
}

// TestApply_ReturnIncrementsAttempt 退回返工：尝试号 +1、预算重置、错误清空。
func TestApply_ReturnIncrementsAttempt(t *testing.T) {
	tk := Ticket{ID: "t1", Title: "x", Goal: "y",
		Status: StatusPendingAcceptance, AttemptNo: 2, AskCount: 3, LastError: "上次失败"}

	next, out, err := Apply(tk, StatusReady, ActorHuman, Limits{AskBudget: 3})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if next.Status != StatusReady {
		t.Errorf("状态 got %s", next.Status)
	}
	if next.AttemptNo != 3 {
		t.Errorf("尝试号应 +1 → 3, got %d", next.AttemptNo)
	}
	if !out.ClearAskCount || next.AskCount != 0 {
		t.Errorf("提问预算应重置, got %d", next.AskCount)
	}
	if next.LastError != "" {
		t.Errorf("错误应清空, got %q", next.LastError)
	}
	if !strings.Contains(out.Note, "第 3 次尝试") {
		t.Errorf("备注应含尝试号, got %q", out.Note)
	}
}

// TestApply_RerollIncrementsAttempt 重摇同样算新尝试（产物按 attempt 分目录，不能覆盖）。
func TestApply_RerollIncrementsAttempt(t *testing.T) {
	tk := Ticket{ID: "t1", Title: "x", Goal: "y", Status: StatusFailed, AttemptNo: 1, LastError: "崩了"}
	next, _, err := Apply(tk, StatusReady, ActorRouter, Limits{})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if next.AttemptNo != 2 {
		t.Errorf("重摇应 → 2, got %d", next.AttemptNo)
	}
	if next.LastError != "" {
		t.Errorf("重摇应清错误, got %q", next.LastError)
	}
}

// TestApply_AskBudgetExhausted 预算耗尽时拒绝进入 waiting_human。
// 刻意不硬拒提问本身（那会让 Worker 想问不能问、卡死在原地），
// 而是让这条迁移失败，由上层改走 awaiting_router。
func TestApply_AskBudgetExhausted(t *testing.T) {
	tk := Ticket{ID: "t1", Title: "x", Goal: "y", Status: StatusRunning, AskCount: 3}
	_, _, err := Apply(tk, StatusWaitingHuman, ActorBot, Limits{AskBudget: 3})
	if err == nil {
		t.Fatal("预算耗尽应拒绝进入 waiting_human")
	}
	if !strings.Contains(err.Error(), "ask budget exhausted") {
		t.Errorf("错误应说明预算, got %v", err)
	}
	// 预算内可以
	tk.AskCount = 2
	if _, _, err := Apply(tk, StatusWaitingHuman, ActorBot, Limits{AskBudget: 3}); err != nil {
		t.Errorf("预算内应允许, got %v", err)
	}
	// 0 表示不限
	tk.AskCount = 99
	if _, _, err := Apply(tk, StatusWaitingHuman, ActorBot, Limits{AskBudget: 0}); err != nil {
		t.Errorf("budget=0 应不限, got %v", err)
	}
}

// TestApply_DepthLimit 拆单深度超限拒绝。
func TestApply_DepthLimit(t *testing.T) {
	tk := Ticket{ID: "t1", Title: "x", Goal: "y", Status: StatusBacklog, Depth: 3, ParentID: "p1"}
	_, _, err := Apply(tk, StatusReady, ActorCore, Limits{MaxDepth: 2})
	if err == nil {
		t.Fatal("深度超限应报错")
	}
	if !strings.Contains(err.Error(), "depth") {
		t.Errorf("错误应提到 depth, got %v", err)
	}
	tk.Depth = 2
	if _, _, err := Apply(tk, StatusReady, ActorCore, Limits{MaxDepth: 2}); err != nil {
		t.Errorf("等于上限应允许, got %v", err)
	}
}

// TestApply_RejectsWithoutMutating 被拒时**不得改动工单**（校验先于写入）。
func TestApply_RejectsWithoutMutating(t *testing.T) {
	tk := Ticket{ID: "t1", Title: "x", Goal: "y",
		Status: StatusRunning, AttemptNo: 5, AskCount: 2, LastError: "keep"}
	before := tk
	if _, _, err := Apply(tk, StatusDone, ActorHuman, Limits{}); err == nil {
		t.Fatal("应被拒")
	}
	if tk != before {
		t.Errorf("被拒后工单被改动了：before=%+v after=%+v", before, tk)
	}
}

// TestIsActive 活跃状态占用 Worker 槽位。
func TestIsActive(t *testing.T) {
	active := []Status{StatusAssigned, StatusRunning, StatusDiscussing, StatusAwaitingRouter}
	for _, s := range AllStatuses() {
		wantActive := false
		for _, a := range active {
			if s == a {
				wantActive = true
			}
		}
		if got := s.IsActive(); got != wantActive {
			t.Errorf("%s.IsActive()=%v want %v", s, got, wantActive)
		}
	}
}

// TestValidate 工单自洽校验。
func TestValidate(t *testing.T) {
	valid := Ticket{ID: "t1", Title: "标题", Goal: "目标", Status: StatusReady}
	if err := valid.Validate(); err != nil {
		t.Fatalf("合法工单报错: %v", err)
	}
	cases := []struct {
		name string
		tk   Ticket
	}{
		{"缺 id", Ticket{Title: "a", Goal: "b", Status: StatusReady}},
		{"缺 title", Ticket{ID: "t", Goal: "b", Status: StatusReady}},
		{"缺 goal", Ticket{ID: "t", Title: "a", Status: StatusReady}},
		{"未知状态", Ticket{ID: "t", Title: "a", Goal: "b", Status: "bogus"}},
		{"有深度无父", Ticket{ID: "t", Title: "a", Goal: "b", Status: StatusReady, Depth: 1}},
		{"负尝试号", Ticket{ID: "t", Title: "a", Goal: "b", Status: StatusReady, AttemptNo: -1}},
		{"负提问数", Ticket{ID: "t", Title: "a", Goal: "b", Status: StatusReady, AskCount: -1}},
	}
	for _, c := range cases {
		if err := c.tk.Validate(); err == nil {
			t.Errorf("%s: 应报错", c.name)
		}
	}
}

// TestEffectiveAttemptNo 未设置时按 1 计（首次执行）。
func TestEffectiveAttemptNo(t *testing.T) {
	if got := (Ticket{}).EffectiveAttemptNo(); got != 1 {
		t.Errorf("got %d", got)
	}
	if got := (Ticket{AttemptNo: 3}).EffectiveAttemptNo(); got != 3 {
		t.Errorf("got %d", got)
	}
}

// TestStatusLabels 每个状态都要有中文名（前端直接渲染，缺了会露出英文 id）。
func TestStatusLabels(t *testing.T) {
	for _, s := range AllStatuses() {
		if s.Label() == string(s) {
			t.Errorf("状态 %s 缺中文标签", s)
		}
	}
}

// TestAllowedNext 列出可达目标，供前端与调试。
func TestAllowedNext(t *testing.T) {
	next := AllowedNext(StatusRunning)
	want := map[Status]bool{StatusDiscussing: true, StatusWaitingHuman: true,
		StatusAwaitingRouter: true, StatusPendingAcceptance: true,
		StatusFailed: true, StatusBlocked: true, StatusCancelled: true,
		// 常驻任务显式停止（S6）：running → stopped 是用户/路由发起的主动动作，
		// 不是失败；复活走 stopped → running，不重新派工。
		StatusStopped: true}
	if len(next) != len(want) {
		t.Fatalf("running 可达目标 %v", next)
	}
	for _, s := range next {
		if !want[s] {
			t.Errorf("多余的边: %s", s)
		}
	}
	if got := AllowedNext(StatusDone); got != nil {
		t.Errorf("终态应无出边, got %v", got)
	}
}
