package agent

// stop_meta_only_test.go 「只停主 Agent」与级联暂停（2026-10-16 统一停止按钮）：
//   - StopMetaOnly 只取消 Meta 的 run ctx：stopCtx 存活（子 Agent 继续跑）、
//     不武装销毁倒计时、不置软停止标记；
//   - metaStopSeq 按运行代际消费：一次停止只消费一次，陈旧请求不得误停新 run；
//   - 停放落态 PauseMetaOnlyPark → awaiting_clarify + 如实文案；
//   - PauseAgent cascade=true 连带子树（先停后代后停本支路），false 只停本支路。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/blockmemory/agent/backend/internal/acceptctl"
	"github.com/blockmemory/agent/backend/internal/domain/orchestrator"
	"github.com/blockmemory/agent/backend/pkg/enums"
)

// fakePauseMarker 是 SoftStopMarker + MarkPauseNode/ClearPauseNode/IsSoftStop 的记忆实现。
type fakePauseMarker struct {
	marked map[string]bool
	soft   map[string]bool
}

func (f *fakePauseMarker) SetSoftStop(sessionID string)   { f.soft[sessionID] = true }
func (f *fakePauseMarker) ClearSoftStop(sessionID string) { delete(f.soft, sessionID) }
func (f *fakePauseMarker) IsSoftStop(sessionID string) bool {
	return f.soft[sessionID]
}
func (f *fakePauseMarker) MarkPauseNode(id string)  { f.marked[id] = true }
func (f *fakePauseMarker) ClearPauseNode(id string) { delete(f.marked, id) }

// TestReactService_StopMetaOnlyKeepsStopCtxAlive 只停 Meta：本 run 打断、stopCtx 存活、
// 无倒计时、无软停止标记，只登记 metaStopSeq。
func TestReactService_StopMetaOnlyKeepsStopCtxAlive(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	sess := svc.store.createSession("只停主 Agent 测试", "")

	if err := svc.StopMetaOnly(context.Background(), sess.ID); err != nil {
		t.Fatalf("StopMetaOnly: %v", err)
	}
	// Meta 的 run ctx 被取消（本 run 打断）。
	select {
	case <-sess.ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("StopMetaOnly must cancel session ctx (Meta run)")
	}
	// stopCtx 不受影响：在飞子 Agent 继续执行。
	select {
	case <-sess.stopCtx.Done():
		t.Fatal("StopMetaOnly must NOT cancel stopCtx (children keep running)")
	default:
	}
	svc.store.mu.RLock()
	destroyAt, stopTimer, stopSeq := sess.destroyAt, sess.stopTimer, sess.metaStopSeq
	svc.store.mu.RUnlock()
	if destroyAt != nil || stopTimer != nil {
		t.Fatal("StopMetaOnly must not arm destroy countdown")
	}
	if stopSeq != sess.runSeq {
		t.Fatalf("metaStopSeq=%d want runSeq=%d", stopSeq, sess.runSeq)
	}
}

// TestStopMetaOnlyRejections 入参/状态校验：会话不存在 / 非 Running / 全停窗口互斥。
func TestStopMetaOnlyRejections(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	ctx := context.Background()

	if err := svc.StopMetaOnly(ctx, "session-none"); err == nil {
		t.Fatal("unknown session must be rejected")
	}
	// 非 Running（暂停停放态）拒绝——awaiting_clarify 若由子 Agent 提问挂起，
	// cancelFn 解除不了，该态必须走全停。
	sess := svc.store.createSession("停放拒停测试", "")
	svc.pauseSession(sess, nil, PauseIterationLimit)
	if err := svc.StopMetaOnly(ctx, sess.ID); err == nil {
		t.Fatal("non-running session must be rejected")
	}
	// 软停止窗口互斥：destroyAt 非空时拒绝（两套落定分支不得同 run 竞争）。
	sess2 := svc.store.createSession("窗口互斥测试", "")
	deadline := time.Now().Add(time.Minute)
	sess2.destroyAt = &deadline
	if err := svc.StopMetaOnly(ctx, sess2.ID); err == nil {
		t.Fatal("session in soft-stop window must be rejected")
	}
}

// TestConsumeMetaOnlyStopByRunSeq 代际消费语义：本 run 消费一次即清；
// 陈旧代际与非法状态不命中。
func TestConsumeMetaOnlyStopByRunSeq(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	sess := svc.store.createSession("代际消费测试", "")

	// 无请求：不消费。
	if svc.consumeMetaOnlyStop(sess, sess.runSeq) {
		t.Fatal("无停止请求不应消费")
	}
	// 发起停止：本 run 消费一次即清。
	if err := svc.StopMetaOnly(context.Background(), sess.ID); err != nil {
		t.Fatalf("StopMetaOnly: %v", err)
	}
	if !svc.consumeMetaOnlyStop(sess, sess.runSeq) {
		t.Fatal("停止请求应被本 run 消费")
	}
	if svc.consumeMetaOnlyStop(sess, sess.runSeq) {
		t.Fatal("一次停止只应消费一次")
	}
	// 陈旧代际（请求属于旧 run）：不命中且标记被清。
	svc.store.mu.Lock()
	sess.metaStopSeq = 5
	svc.store.mu.Unlock()
	if svc.consumeMetaOnlyStop(sess, 3) {
		t.Fatal("代际不符的陈旧请求不得命中")
	}
	svc.store.mu.RLock()
	stale := sess.metaStopSeq
	svc.store.mu.RUnlock()
	if stale != 0 {
		t.Fatalf("陈旧标记应被清: %d", stale)
	}
	// 非法状态（error 终态）不落停放。
	svc.store.mu.Lock()
	sess.metaStopSeq = sess.runSeq
	sess.Status = enums.SessionStatusError
	svc.store.mu.Unlock()
	if svc.consumeMetaOnlyStop(sess, sess.runSeq) {
		t.Fatal("error 终态不得被消费成停放")
	}
}

// TestPauseMetaOnlyParkLanding 停放落态：awaiting_clarify + 如实文案（不得提销毁倒计时）。
func TestPauseMetaOnlyParkLanding(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	sess := svc.store.createSession("停放落态测试", "")

	svc.pauseSession(sess, nil, PauseMetaOnlyPark)
	if sess.Status != enums.SessionStatusAwaitingClarify {
		t.Fatalf("status=%v want awaiting_clarify", sess.Status)
	}
	if !strings.Contains(sess.Result, "已停止主 Agent") {
		t.Fatalf("Result=%q 应含「已停止主 Agent」", sess.Result)
	}
	if strings.Contains(sess.Result, "销毁") {
		t.Fatalf("Result=%q 不得提销毁倒计时（未武装）", sess.Result)
	}
}

// TestPauseSessionClearsLiveText 回归（2026-10-17 用户实证：停止会话后再发送，页面复活
// 上轮回答文字）：停放落定必须与 StreamingText/ThinkingText 清零同窗原子——窗口期里
// SSE tick 能看到停放态但旧正文未清，live 帧会把旧文字重推给前端。
func TestPauseSessionClearsLiveText(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	sess := svc.store.createSession("停放清正文测试", "")
	svc.store.setStreamingText(sess, "上一轮流式正文残留")
	svc.store.setThinkingText(sess, "上一轮思考残留")

	svc.pauseSession(sess, nil, PauseUserStop)

	svc.store.mu.RLock()
	st, th, status := sess.StreamingText, sess.ThinkingText, sess.Status
	svc.store.mu.RUnlock()
	if st != "" || th != "" {
		t.Fatalf("停放必须同窗清空瞬时文本: stream=%q think=%q", st, th)
	}
	if status != enums.SessionStatusAwaitingClarify {
		t.Fatalf("停放态错误: %v", status)
	}
}

// TestPauseAgentCascadePausesDescendants 级联暂停：cascade=true 标记并取消整棵子树
// （先后代后本支路），cascade=false 只动本支路；无关支路不受影响。
func TestPauseAgentCascadePausesDescendants(t *testing.T) {
	newEnv := func(t *testing.T) (*ReactService, *fakePauseMarker, *orchestrator.Tree, string, map[string]bool) {
		t.Helper()
		svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
		sess := svc.store.createSession("级联暂停测试", "")
		marker := &fakePauseMarker{marked: map[string]bool{}, soft: map[string]bool{}}
		svc.SetSoftStopMarker(marker)
		tr := svc.TreeFor(sess.ID)
		cancelled := map[string]bool{}
		reg := func(id, parent, role string) {
			tr.Register(orchestrator.Node{ID: id, ParentID: parent, Role: role, Status: orchestrator.StatusRunning})
			tr.SetCancel(id, func() { cancelled[id] = true })
		}
		root := sess.ID + "/domain-1"
		reg(root, sess.ID, "domain")
		reg(root+"/leaf-1", root, "code_assistant")
		reg(root+"/leaf-1/grand-1", root+"/leaf-1", "code_assistant")
		reg(sess.ID+"/domain-2", sess.ID, "domain")
		return svc, marker, tr, root, cancelled
	}
	ctx := context.Background()

	t.Run("branch_only", func(t *testing.T) {
		svc, marker, _, root, cancelled := newEnv(t)
		if err := svc.PauseAgent(ctx, svc.store.sessionIDs()[0], root, false); err != nil {
			t.Fatalf("PauseAgent(false): %v", err)
		}
		if !marker.marked[root] || !cancelled[root] {
			t.Fatalf("非级联应标记并取消本支路: marked=%v cancelled=%v", marker.marked, cancelled)
		}
		if marker.marked[root+"/leaf-1"] || marker.marked[root+"/leaf-1/grand-1"] {
			t.Fatalf("非级联不得波及后代: %v", marker.marked)
		}
	})

	t.Run("cascade_subtree", func(t *testing.T) {
		svc, marker, _, root, cancelled := newEnv(t)
		if err := svc.PauseAgent(ctx, svc.store.sessionIDs()[0], root, true); err != nil {
			t.Fatalf("PauseAgent(true): %v", err)
		}
		for _, id := range []string{root, root + "/leaf-1", root + "/leaf-1/grand-1"} {
			if !marker.marked[id] || !cancelled[id] {
				t.Fatalf("级联应标记并取消 %s: marked=%v cancelled=%v", id, marker.marked, cancelled)
			}
		}
		if marker.marked[svc.store.sessionIDs()[0]+"/domain-2"] {
			t.Fatalf("无关支路不得受影响: %v", marker.marked)
		}
	})
}

// ---------------------------------------------------------------------------
// 2026-11-24 WP0：停止回执 / 验收控制意图 / 明确续跑判定
// ---------------------------------------------------------------------------

func newAcceptanceCtlForTest() *acceptctl.Controller {
	return acceptctl.NewController(acceptctl.NewMemoryStore())
}

// TestStopWithReceipt_StopAllAndNoop 全停回执：实际进入全树 Stop，取消活跃验收，
// 重复停止返回 noop（不重复制造返工/唤醒）。
func TestStopWithReceipt_StopAllAndNoop(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	ctl := newAcceptanceCtlForTest()
	svc.SetAcceptanceController(ctl)

	sess := svc.store.createSession("全停回执测试", "")
	tr := svc.TreeFor(sess.ID)
	// 真实节点取消会异步落定；这里用 cancel 回调同步落 Cancelled 模拟收尾
	//（回执必须基于停止后核实，而不是停止前快照）。
	domID := sess.ID + "/domain-1"
	tr.Register(orchestrator.Node{ID: domID, ParentID: sess.ID, Role: "domain", Status: orchestrator.StatusRunning})
	tr.SetCancel(domID, func() { tr.Cancel(domID) })
	leafID := domID + "/leaf-1"
	tr.Register(orchestrator.Node{ID: leafID, ParentID: domID, Role: "code_assistant", Status: orchestrator.StatusRunning})
	tr.SetCancel(leafID, func() { tr.Cancel(leafID) })

	// 活跃验收运行：停止必须取消它并推进代际。
	scope := acceptctl.Scope{SessionID: sess.ID, LogicalTaskID: "lt-1", WorkDir: t.TempDir()}.Normalize()
	runCtx, key, ok, why := ctl.Begin(context.Background(), scope, "on", "acc-1")
	if !ok {
		t.Fatalf("Begin: %s", why)
	}

	rec, err := svc.StopWithReceipt(context.Background(), sess.ID, "req-1", true)
	if err != nil {
		t.Fatalf("StopWithReceipt: %v", err)
	}
	if rec.Status != StopStatusApplied || rec.AppliedMode != "stop_all" {
		t.Fatalf("receipt=%+v want applied/stop_all", rec)
	}
	if rec.StoppedCount == 0 || rec.AgentCount == 0 {
		t.Fatalf("回执必须带节点计数: %+v", rec)
	}
	if rec.AcceptanceCount != 1 {
		t.Fatalf("回执应报取消验收 1 个, got %d", rec.AcceptanceCount)
	}
	if rec.Note != "" {
		t.Logf("note: %s", rec.Note)
	}
	select {
	case <-runCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("全停必须取消活跃验收运行 ctx")
	}
	if _, why := ctl.Checkpoint(context.Background(), key, "on"); why == "" {
		t.Fatal("停止后旧验收 key 必须失效")
	}
	// 重复停止：幂等 noop（会话已停止）。
	rec2, err := svc.StopWithReceipt(context.Background(), sess.ID, "req-2", true)
	if err != nil {
		t.Fatalf("repeat StopWithReceipt: %v", err)
	}
	if rec2.Status != StopStatusNoop {
		t.Fatalf("重复停止应为 noop, got %+v", rec2)
	}
}

// TestStopWithReceipt_MetaOnly 只停主 Agent：回执如实报 meta_only，子 Agent 不受影响。
func TestStopWithReceipt_MetaOnly(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	sess := svc.store.createSession("只停回执测试", "")
	rec, err := svc.StopWithReceipt(context.Background(), sess.ID, "req-meta", false)
	if err != nil {
		t.Fatalf("StopWithReceipt(meta_only): %v", err)
	}
	if rec.AppliedMode != "meta_only" || rec.RequestedMode != "meta_only" {
		t.Fatalf("回执模式不符: %+v", rec)
	}
	select {
	case <-sess.stopCtx.Done():
		t.Fatal("meta_only 不得取消 stopCtx（子 Agent 继续跑）")
	default:
	}
}

// TestApplyAcceptanceIntent_SkipAndResume 明确控制短语落成结构化控制：
// “不要测试了，直接修复” → skip + 取消活跃验收；“恢复验收” → 解除 skip。
func TestApplyAcceptanceIntent_SkipAndResume(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	ctl := newAcceptanceCtlForTest()
	svc.SetAcceptanceController(ctl)
	sess := svc.store.createSession("验收意图测试", "")
	wd := t.TempDir()

	scope := acceptctl.Scope{SessionID: sess.ID, LogicalTaskID: acceptctl.LegacyTaskID, WorkDir: wd}
	_, _, ok, why := ctl.Begin(context.Background(), scope, "on", "acc-1")
	if !ok {
		t.Fatalf("Begin: %s", why)
	}
	svc.applyAcceptanceIntent(context.Background(), sess, "不要测试了，直接修复这个 bug")
	ctrl := ctl.Control(context.Background(), scope)
	if !ctrl.SkipAcceptance {
		t.Fatalf("明确 skip 短语必须落成 SkipAcceptance: %+v", ctrl)
	}
	if ctl.ActiveRuns(sess.ID) != 0 {
		t.Fatal("skip 必须取消活跃验收")
	}
	svc.applyAcceptanceIntent(context.Background(), sess, "恢复验收，继续按流程测试")
	ctrl = ctl.Control(context.Background(), scope)
	if ctrl.SkipAcceptance {
		t.Fatalf("“恢复验收”必须解除 skip: %+v", ctrl)
	}
	// 局部否定不误伤（“不要测试环境的数据”不是验收控制）。
	svc.applyAcceptanceIntent(context.Background(), sess, "不要测试环境的数据，用生产库")
	ctrl = ctl.Control(context.Background(), scope)
	if ctrl.SkipAcceptance {
		t.Fatalf("局部否定不得落成 skip: %+v", ctrl)
	}
}

// TestExplicitContinueIntent 只有明确续跑指令才允许全量恢复挂起 Agent。
func TestExplicitContinueIntent(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"继续", true},
		{"继续修复", true},
		{"继续之前所有工作", true},
		{"全部继续", true},
		{"把登录页改成蓝色", false},
		{"重新做一个页面", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := explicitContinueIntent(tc.text); got != tc.want {
			t.Errorf("explicitContinueIntent(%q)=%v want %v", tc.text, got, tc.want)
		}
	}
}

// TestStopWithReceipt_StopAllAfterMetaOnlyPark 回归用户事故：只停主 Agent 后进入
// 停放态，再次勾选停止全部必须取消遗留验收，不能提前 noop 或假报 applied。
func TestStopWithReceipt_StopAllAfterMetaOnlyPark(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	ctl := newAcceptanceCtlForTest()
	svc.SetAcceptanceController(ctl)
	sess := svc.store.createSession("停放后全停", "")
	scope := acceptctl.Scope{SessionID: sess.ID, LogicalTaskID: acceptctl.LegacyTaskID, WorkDir: t.TempDir()}
	runCtx, _, ok, why := ctl.Begin(context.Background(), scope, "on", "acc-parked")
	if !ok {
		t.Fatalf("Begin: %s", why)
	}
	if err := svc.StopMetaOnly(context.Background(), sess.ID); err != nil {
		t.Fatal(err)
	}
	svc.pauseSession(sess, nil, PauseMetaOnlyPark)

	rec, err := svc.StopWithReceipt(context.Background(), sess.ID, "req-parked", true)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != StopStatusApplied || rec.AppliedMode != "stop_all" {
		t.Fatalf("receipt=%+v", rec)
	}
	if ctl.ActiveRuns(sess.ID) != 0 {
		t.Fatalf("全停后仍有活跃验收: %+v", rec)
	}
	select {
	case <-runCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("停放后全停必须取消活跃验收 ctx")
	}
}

// TestStopWithReceipt_StopAllFromSuspendedStates 主会话等待/暂停不是跳过全停的理由。
func TestStopWithReceipt_StopAllFromSuspendedStates(t *testing.T) {
	cases := []struct {
		name string
		kind PauseKind
	}{
		{name: "paused_on_child", kind: PauseOnChild},
		{name: "awaiting_child", kind: PauseChildWait},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
			ctl := newAcceptanceCtlForTest()
			svc.SetAcceptanceController(ctl)
			sess := svc.store.createSession("暂停态全停", "")
			scope := acceptctl.Scope{SessionID: sess.ID, LogicalTaskID: acceptctl.LegacyTaskID, WorkDir: t.TempDir()}
			runCtx, _, ok, why := ctl.Begin(context.Background(), scope, "on", "acc-"+tc.name)
			if !ok {
				t.Fatalf("Begin: %s", why)
			}
			svc.pauseSession(sess, nil, tc.kind)

			rec, err := svc.StopWithReceipt(context.Background(), sess.ID, "req-"+tc.name, true)
			if err != nil {
				t.Fatal(err)
			}
			if rec.Status != StopStatusApplied || rec.AppliedMode != "stop_all" {
				t.Fatalf("receipt=%+v", rec)
			}
			if ctl.ActiveRuns(sess.ID) != 0 {
				t.Fatalf("全停后仍有活跃验收: %+v", rec)
			}
			select {
			case <-runCtx.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("暂停态全停必须取消活跃验收 ctx")
			}
			repeated, err := svc.StopWithReceipt(context.Background(), sess.ID, "req-repeat-"+tc.name, true)
			if err != nil {
				t.Fatal(err)
			}
			if repeated.Status != StopStatusNoop {
				t.Fatalf("停干净后重复停止才应 noop: %+v", repeated)
			}
		})
	}
}

// TestStopWithReceipt_RetryPartialStop 首次节点未收尾时返回 partial；用户重试必须
// 再次取消剩余 Running 节点，不能因 softStopped 标记直接 noop。
func TestStopWithReceipt_RetryPartialStop(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	sess := svc.store.createSession("partial 重试", "")
	tr := svc.TreeFor(sess.ID)
	nodeID := sess.ID + "/domain-stuck"
	tr.Register(orchestrator.Node{ID: nodeID, ParentID: sess.ID, Role: "domain", Status: orchestrator.StatusRunning})
	tr.SetCancel(nodeID, func() {}) // 首次取消不收尾，模拟卡住的执行器。

	first, err := svc.StopWithReceipt(context.Background(), sess.ID, "req-partial", true)
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != StopStatusPartial || len(first.FailedNodeIDs) != 1 || first.FailedNodeIDs[0] != nodeID {
		t.Fatalf("首次应返回 partial 和失败节点: %+v", first)
	}
	tr.SetCancel(nodeID, func() { tr.Cancel(nodeID) })
	second, err := svc.StopWithReceipt(context.Background(), sess.ID, "req-retry", true)
	if err != nil {
		t.Fatal(err)
	}
	if second.Status != StopStatusApplied || len(second.FailedNodeIDs) != 0 || second.StoppedCount != 1 {
		t.Fatalf("重试应完成剩余节点停止: %+v", second)
	}
}
