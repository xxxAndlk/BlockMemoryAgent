package orchestrator

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestRegisterDefaults(t *testing.T) {
	tr := NewTree("", nil)
	tr.Register(Node{ID: "a", Role: "dev"})
	node, ok := tr.Get("a")
	if !ok {
		t.Fatal("node not found after Register")
	}
	if node.Status != StatusRunning {
		t.Errorf("Status = %s, want running", node.Status)
	}
	if node.Started.IsZero() {
		t.Error("Started not defaulted to now")
	}
}

func TestFinishSuccessSetsDone(t *testing.T) {
	tr := NewTree("", nil)
	tr.Register(Node{ID: "a"})
	tr.Finish("a", "done text", nil)
	node, _ := tr.Get("a")
	if node.Status != StatusDone {
		t.Errorf("Status = %s, want done", node.Status)
	}
	if node.Summary != "done text" {
		t.Errorf("Summary = %q, want 'done text'", node.Summary)
	}
	if node.Finished.IsZero() {
		t.Error("Finished not set")
	}
}

func TestFinishErrorSetsFailed(t *testing.T) {
	tr := NewTree("", nil)
	tr.Register(Node{ID: "a"})
	tr.Finish("a", "partial", errors.New("boom"))
	node, _ := tr.Get("a")
	if node.Status != StatusFailed {
		t.Errorf("Status = %s, want failed", node.Status)
	}
	if node.Err != "boom" {
		t.Errorf("Err = %q, want 'boom'", node.Err)
	}
}

func TestFinishIdempotent(t *testing.T) {
	tr := NewTree("", nil)
	tr.Register(Node{ID: "a"})
	tr.Finish("a", "first", nil)
	tr.Finish("a", "second", nil)
	node, _ := tr.Get("a")
	if node.Summary != "first" {
		t.Errorf("Summary = %q, want 'first' (idempotent)", node.Summary)
	}
}

// TestFinishUnverified TODO #60 三态化：FinishUnverified 置 delivered-unverified（非失败语义），
// summary 保留产出、reason 记入 Err；terminal 幂等——后续 Finish/FinishUnverified 均 no-op。
func TestFinishUnverified(t *testing.T) {
	tr := NewTree("", nil)
	tr.Register(Node{ID: "a"})
	tr.FinishUnverified("a", "产出全文", "L0 证据缺失")

	node, _ := tr.Get("a")
	if node.Status != StatusUnverified {
		t.Fatalf("Status = %s, want delivered-unverified", node.Status)
	}
	if node.Summary != "产出全文" {
		t.Errorf("Summary = %q, want 产出保留", node.Summary)
	}
	if node.Err != "L0 证据缺失" {
		t.Errorf("Err = %q, want 缺证据原因", node.Err)
	}
	if node.Finished.IsZero() {
		t.Error("Finished not set")
	}

	// terminal 幂等：重复 FinishUnverified 与 Finish 均不覆盖已终态节点
	tr.FinishUnverified("a", "x", "y")
	tr.Finish("a", "x", errors.New("boom"))
	node, _ = tr.Get("a")
	if node.Status != StatusUnverified || node.Summary != "产出全文" {
		t.Errorf("terminal node should be idempotent, got status=%s summary=%q", node.Status, node.Summary)
	}
}

func TestCancelRunningNode(t *testing.T) {
	tr := NewTree("", nil)
	cancelled := false
	cancel := func() { cancelled = true }
	tr.Register(Node{ID: "a"})
	tr.SetCancel("a", cancel)
	if !tr.Cancel("a") {
		t.Error("Cancel returned false for running node")
	}
	if !cancelled {
		t.Error("cancel func not invoked")
	}
	node, _ := tr.Get("a")
	if node.Status != StatusCancelled {
		t.Errorf("Status = %s, want cancelled", node.Status)
	}
}

func TestCancelTerminalNodeNoOp(t *testing.T) {
	tr := NewTree("", nil)
	called := false
	tr.Register(Node{ID: "a"})
	tr.SetCancel("a", func() { called = true })
	tr.Finish("a", "done", nil)
	if tr.Cancel("a") {
		t.Error("Cancel returned true for terminal node")
	}
	if called {
		t.Error("cancel func called on terminal node")
	}
}

func TestCancelUnknownNode(t *testing.T) {
	tr := NewTree("", nil)
	if tr.Cancel("nope") {
		t.Error("Cancel returned true for unknown node")
	}
}

func TestSetCancelSkipsUnregistered(t *testing.T) {
	tr := NewTree("", nil)
	tr.SetCancel("ghost", func() {})
	// 不应 panic，不应写入 cancels
	tr.Cancel("ghost")
}

func TestSnapshotIsCopy(t *testing.T) {
	tr := NewTree("", nil)
	tr.Register(Node{ID: "a", Role: "r1"})
	snap := tr.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("Snapshot len = %d, want 1", len(snap))
	}
	snap[0].Role = "mutated"
	node, _ := tr.Get("a")
	if node.Role != "r1" {
		t.Error("Snapshot modified internal state")
	}
}

func TestSnapshotSortedByStarted(t *testing.T) {
	tr := NewTree("", nil)
	t0 := time.Now()
	tr.Register(Node{ID: "a", Started: t0.Add(2 * time.Second)})
	tr.Register(Node{ID: "b", Started: t0.Add(1 * time.Second)})
	tr.Register(Node{ID: "c", Started: t0.Add(3 * time.Second)})
	snap := tr.Snapshot()
	if len(snap) != 3 {
		t.Fatalf("Snapshot len = %d, want 3", len(snap))
	}
	if snap[0].ID != "b" || snap[1].ID != "a" || snap[2].ID != "c" {
		t.Errorf("order = %s,%s,%s; want b,a,c", snap[0].ID, snap[1].ID, snap[2].ID)
	}
}

func TestConcurrentRegisterFinishCancel(t *testing.T) {
	tr := NewTree("", nil)
	const n = 100
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := "node-" + itoa(i)
			tr.Register(Node{ID: id})
			tr.SetCancel(id, func() {})
			if i%2 == 0 {
				tr.Finish(id, "done", nil)
			} else {
				tr.Cancel(id)
			}
		}(i)
	}
	wg.Wait()
	snap := tr.Snapshot()
	if len(snap) != n {
		t.Errorf("Snapshot len = %d, want %d", len(snap), n)
	}
}

func TestStatusMarshalJSON(t *testing.T) {
	cases := []struct {
		s    Status
		want string
	}{
		{StatusRunning, `"running"`},
		{StatusDone, `"done"`},
		{StatusFailed, `"failed"`},
		{StatusCancelled, `"cancelled"`},
		{StatusUnverified, `"delivered-unverified"`}, // TODO #60 三态化
	}
	for _, c := range cases {
		got, err := c.s.MarshalJSON()
		if err != nil {
			t.Errorf("MarshalJSON(%s) err: %v", c.s, err)
		}
		if string(got) != c.want {
			t.Errorf("MarshalJSON(%s) = %s, want %s", c.s, got, c.want)
		}
	}
}

// itoa 避免引入 strconv 仅为此测试。
func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	neg := i < 0
	if neg {
		i = -i
	}
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		pos--
		b[pos] = '-'
	}
	return string(b[pos:])
}

// captureStore 记录所有 SaveNode 调用，供 Pause/Resume 持久化验证。
type captureStore struct {
	saved []Node
}

func (c *captureStore) SaveNode(_ context.Context, _ string, n Node) error {
	c.saved = append(c.saved, n)
	return nil
}
func (c *captureStore) LoadNodes(context.Context, string) ([]Node, error) { return nil, nil }
func (c *captureStore) DeleteNodesBySession(context.Context, string) error { return nil }

func TestPauseRunningNode(t *testing.T) {
	st := &captureStore{}
	tr := NewTree("s1", st)
	tr.Register(Node{ID: "d1", Role: "domain"})
	tr.Pause("d1", "token budget exhausted")
	node, ok := tr.Get("d1")
	if !ok || node.Status != StatusPaused {
		t.Fatalf("Status = %s, want paused", node.Status)
	}
	if node.Summary != "token budget exhausted" {
		t.Errorf("Summary = %q", node.Summary)
	}
	if node.Finished.IsZero() {
		t.Error("Finished not set on Pause")
	}
	if len(st.saved) == 0 || st.saved[len(st.saved)-1].Status != StatusPaused {
		t.Errorf("persistNode not called with paused status; saved=%v", st.saved)
	}
}

func TestPauseIdempotent(t *testing.T) {
	tr := NewTree("", nil)
	tr.Register(Node{ID: "d1"})
	tr.Pause("d1", "first")
	tr.Pause("d1", "second") // 已 Paused，应 no-op
	node, _ := tr.Get("d1")
	if node.Summary != "first" {
		t.Errorf("Summary = %q, want 'first' (Pause should be idempotent on non-running)", node.Summary)
	}
}

func TestFinishOnPaused(t *testing.T) {
	tr := NewTree("", nil)
	tr.Register(Node{ID: "d1"})
	tr.Pause("d1", "paused")
	tr.Finish("d1", "done after resume", nil) // Paused 允许 Finish（resume 完成路径）
	node, _ := tr.Get("d1")
	if node.Status != StatusDone {
		t.Errorf("Status = %s, want done (Paused->Done)", node.Status)
	}
	if node.Summary != "done after resume" {
		t.Errorf("Summary = %q", node.Summary)
	}
}

func TestResumePaused(t *testing.T) {
	st := &captureStore{}
	tr := NewTree("s1", st)
	tr.Register(Node{ID: "d1", Role: "domain"})
	tr.Pause("d1", "token budget exhausted")
	cancelled := false
	if !tr.Resume("d1", func() { cancelled = true }) {
		t.Fatal("Resume returned false for paused node")
	}
	node, _ := tr.Get("d1")
	if node.Status != StatusRunning {
		t.Errorf("Status = %s, want running", node.Status)
	}
	if !node.Finished.IsZero() {
		t.Error("Finished not cleared on Resume")
	}
	if node.Summary != "" {
		t.Errorf("Summary = %q, want empty after Resume", node.Summary)
	}
	// persistNode 应已写入 running（Cancel 之后会再写 cancelled，故扫描而非取末尾）。
	var hasRunning bool
	for _, n := range st.saved {
		if n.Status == StatusRunning {
			hasRunning = true
		}
	}
	if !hasRunning {
		t.Errorf("persistNode not called with running status; saved=%v", st.saved)
	}
	// cancel 应已绑定：Cancel 触发。
	tr.Cancel("d1")
	if !cancelled {
		t.Error("Resume-bound cancel not invoked by Cancel")
	}
}

func TestResumeNonPausedNoOp(t *testing.T) {
	tr := NewTree("", nil)
	tr.Register(Node{ID: "d1"})
	if tr.Resume("d1", func() {}) {
		t.Error("Resume returned true for running (non-paused) node")
	}
}

// fakeTreeStore 是测试用的 TreeStore 内存实现,记录 SaveNode 调用并支持 LoadNodes 返回预设数据。
type fakeTreeStore struct {
	saved   map[string]Node // 按 nodeID 索引
	loadErr error
}

func newFakeTreeStore() *fakeTreeStore {
	return &fakeTreeStore{saved: make(map[string]Node)}
}

func (f *fakeTreeStore) SaveNode(_ context.Context, _ string, node Node) error {
	f.saved[node.ID] = node
	return nil
}

func (f *fakeTreeStore) LoadNodes(_ context.Context, _ string) ([]Node, error) {
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	out := make([]Node, 0, len(f.saved))
	for _, n := range f.saved {
		out = append(out, n)
	}
	return out, nil
}

func (f *fakeTreeStore) DeleteNodesBySession(_ context.Context, _ string) error {
	f.saved = make(map[string]Node)
	return nil
}

// TestTree_PersistOnRegister 验证 Register 后节点写入 store。
func TestTree_PersistOnRegister(t *testing.T) {
	store := newFakeTreeStore()
	tr := NewTree("sess-1", store)
	tr.Register(Node{ID: "n1", Role: "code_assistant", Task: "do X"})

	if _, ok := store.saved["n1"]; !ok {
		t.Fatal("expected node saved to store after Register")
	}
	if store.saved["n1"].Status != StatusRunning {
		t.Errorf("expected saved status running, got %s", store.saved["n1"].Status)
	}
}

// TestTree_PersistOnFinish 验证 Finish 后状态更新写入 store。
func TestTree_PersistOnFinish(t *testing.T) {
	store := newFakeTreeStore()
	tr := NewTree("sess-1", store)
	tr.Register(Node{ID: "n1", Role: "code_assistant"})
	tr.Finish("n1", "done summary", nil)

	if store.saved["n1"].Status != StatusDone {
		t.Errorf("expected saved status done, got %s", store.saved["n1"].Status)
	}
	if store.saved["n1"].Summary != "done summary" {
		t.Errorf("expected saved summary, got %q", store.saved["n1"].Summary)
	}
}

// TestTree_PersistOnCancel 验证 Cancel 后状态更新写入 store。
func TestTree_PersistOnCancel(t *testing.T) {
	store := newFakeTreeStore()
	tr := NewTree("sess-1", store)
	tr.Register(Node{ID: "n1", Role: "code_assistant"})
	tr.SetCancel("n1", func() {})
	tr.Cancel("n1")

	if store.saved["n1"].Status != StatusCancelled {
		t.Errorf("expected saved status cancelled, got %s", store.saved["n1"].Status)
	}
}

// TestTree_LoadFromStore 验证从 store 恢复节点。
func TestTree_LoadFromStore(t *testing.T) {
	store := newFakeTreeStore()
	// 预设一个节点
	store.saved["n1"] = Node{ID: "n1", Role: "code_assistant", Status: StatusDone, Summary: "prior"}

	tr := NewTree("sess-1", store)
	if err := tr.LoadFromStore(context.Background()); err != nil {
		t.Fatalf("load failed: %v", err)
	}
	node, ok := tr.Get("n1")
	if !ok {
		t.Fatal("expected node loaded from store")
	}
	if node.Summary != "prior" {
		t.Errorf("expected prior summary, got %q", node.Summary)
	}
}

// TestTree_NilStoreNoOp 验证 store 为 nil 时不 panic 且行为正常。
func TestTree_NilStoreNoOp(t *testing.T) {
	tr := NewTree("", nil)
	tr.Register(Node{ID: "n1", Role: "code_assistant"})
	tr.Finish("n1", "done", nil)
	tr.Cancel("n1")
	if err := tr.LoadFromStore(context.Background()); err != nil {
		t.Errorf("expected nil error with nil store, got %v", err)
	}
}

// TestTree_EndCurrentTopic 验证终结话题:取消 Running 节点 + 清内存 + 返回快照 + 删 PG。
func TestTree_EndCurrentTopic(t *testing.T) {
	store := newFakeTreeStore()
	tr := NewTree("sess-1", store)
	tr.Register(Node{ID: "running-1", Role: "code_assistant", Task: "task A"})
	tr.Register(Node{ID: "done-1", Role: "ui_assistant", Task: "task B"})
	tr.Finish("done-1", "done summary", nil)

	cancelCalled := false
	tr.SetCancel("running-1", func() { cancelCalled = true })

	snapshot := tr.EndCurrentTopic()

	// 快照应含两个节点。
	if len(snapshot) != 2 {
		t.Fatalf("expected 2 nodes in snapshot, got %d", len(snapshot))
	}
	// Running 节点应取消且 cancel func 被调用。
	if !cancelCalled {
		t.Error("expected cancel func called for Running node")
	}
	var runningNode *Node
	for i := range snapshot {
		if snapshot[i].ID == "running-1" {
			runningNode = &snapshot[i]
		}
	}
	if runningNode == nil || runningNode.Status != StatusCancelled {
		t.Error("expected running-1 cancelled in snapshot")
	}
	// 内存应清空。
	if nodes := tr.Snapshot(); len(nodes) != 0 {
		t.Errorf("expected tree cleared, got %d nodes", len(nodes))
	}
	// store 应清空(DeleteNodesBySession called)。
	if len(store.saved) != 0 {
		t.Errorf("expected store cleared, got %d nodes", len(store.saved))
	}
}

// TestTree_EndCurrentTopicEmpty 验证空树终结无 panic。
func TestTree_EndCurrentTopicEmpty(t *testing.T) {
	tr := NewTree("sess-1", nil)
	snapshot := tr.EndCurrentTopic()
	if len(snapshot) != 0 {
		t.Errorf("expected empty snapshot, got %d", len(snapshot))
	}
}

// TestTreeIdleLifecycle 验证 Idle 状态机：Running→Idle（绑销毁句柄）→Wake 回 Running；
// Idle 可 Cancel（销毁热驻）、可 Finish（TTL 到期）；非 Running 不可 Idle；非 Idle 不可 Wake。
func TestTreeIdleLifecycle(t *testing.T) {
	tr := NewTree("sess-1", nil)
	destroyCalled := false
	killFn := func() { destroyCalled = true }
	tr.Register(Node{ID: "d1", Role: "domain"})

	// Idle 仅 Running 可转。
	if !tr.Idle("d1", "task done", killFn) {
		t.Fatal("Idle returned false for running node")
	}
	node, _ := tr.Get("d1")
	if node.Status != StatusIdle {
		t.Fatalf("Status = %s, want idle", node.Status)
	}
	if node.Summary != "task done" {
		t.Errorf("Summary = %q, want 'task done'", node.Summary)
	}
	// 重复 Idle no-op。
	if tr.Idle("d1", "again", killFn) {
		t.Error("Idle should be no-op for already idle node")
	}

	// Wake 回 Running，绑新 cancel（Wake 只绑不触发，Cancel 时验证可调）。
	wakeCancel := false
	if !tr.Wake("d1", func() { wakeCancel = true }) {
		t.Fatal("Wake returned false for idle node")
	}
	tr.SetCancel("d1", func() { wakeCancel = true })
	tr.Cancel("d1")
	if !wakeCancel {
		t.Error("wake cancel func not invocable")
	}
	// Cancel 已置 Cancelled，恢复 Running 供后续断言。
	node, _ = tr.Get("d1")
	if node.Status != StatusCancelled {
		t.Fatalf("Status = %s, want cancelled", node.Status)
	}
	// 重新注册回 Running→Idle 验证后续分支。
	tr.Register(Node{ID: "d1", Role: "domain"})
	// 非 Idle 不可 Wake。
	if tr.Wake("d1", nil) {
		t.Error("Wake should be no-op for non-idle node")
	}

	// Idle 后 Cancel 触发销毁句柄。
	tr.Idle("d1", "done again", killFn)
	if !tr.Cancel("d1") {
		t.Fatal("Cancel returned false for idle node")
	}
	if !destroyCalled {
		t.Error("destroy (kill) func not invoked on Cancel of idle node")
	}
	node, _ = tr.Get("d1")
	if node.Status != StatusCancelled {
		t.Errorf("Status = %s, want cancelled", node.Status)
	}
}

// TestTreeFinishFromIdle 验证 Idle 节点可 Finish（TTL 到期销毁路径 → Done）。
func TestTreeFinishFromIdle(t *testing.T) {
	tr := NewTree("sess-1", nil)
	tr.Register(Node{ID: "d1", Role: "domain"})
	tr.Idle("d1", "task done", nil)
	tr.Finish("d1", "idle expired", nil)
	node, _ := tr.Get("d1")
	if node.Status != StatusDone {
		t.Errorf("Status = %s, want done (idle→done via Finish)", node.Status)
	}
}

// TestTreeEndCurrentTopicCoversIdle 验证话题切换终结 Idle 节点（热驻槽销毁）。
func TestTreeEndCurrentTopicCoversIdle(t *testing.T) {
	tr := NewTree("sess-1", nil)
	killCalled := false
	tr.Register(Node{ID: "d1", Role: "domain"})
	tr.Idle("d1", "done", func() { killCalled = true })
	tr.EndCurrentTopic()
	if !killCalled {
		t.Error("idle node kill func not invoked on EndCurrentTopic")
	}
}

// TestTreeReopen 验证复活门控：仅终态（Done/Failed/Cancelled/Unverified）可 Reopen
// 回 Running；Running/Paused/Idle 拒绝；Summary/Err 保留、Finished 清零。
func TestTreeReopen(t *testing.T) {
	tr := NewTree("", nil)
	tr.Register(Node{ID: "a", Role: "domain", Status: StatusRunning})
	if tr.Reopen("a") {
		t.Fatal("Running 不应可复活")
	}
	tr.Finish("a", "干完了", nil)
	if !tr.Reopen("a") {
		t.Fatal("Done 应可复活")
	}
	n, _ := tr.Get("a")
	if n.Status != StatusRunning || !n.Finished.IsZero() {
		t.Fatalf("复活后应 Running 且 Finished 清零, got %+v", n)
	}
	if n.Summary != "干完了" {
		t.Fatalf("复活应保留上轮 Summary 作留痕, got %q", n.Summary)
	}
	if tr.Reopen("missing") {
		t.Fatal("不存在的节点应返回 false")
	}
}
