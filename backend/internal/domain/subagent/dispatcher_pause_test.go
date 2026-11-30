package subagent

// dispatcher_pause_test.go 验证 DomainAgent 触达 token 上限 -> Paused + 持久化 history
// 与叶子助手 -> 部分回灌两条路径，以及 HasPausedChild 检测。
//
// 关键断言：
//   - domain LimitReached：tree.Paused + msgStore.SaveMessages 调用 + 父 pending 不减 + 父 mailbox 不 notify。
//   - assistant LimitReached：tree.Finish Done + 父 notify + 父 pending 减。
//   - HasPausedChild：父有 Paused 子 domain 时返回 true。
//
// 经 call_sub_agent 工具派发（含 trackChildDone 包装器），覆盖 wrapper 的 paused 分支语义。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/domain/orchestrator"
	"github.com/blockmemory/agent/backend/internal/domain/role"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/mailbox"
	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/types"
	"github.com/go-kratos/blades"
)

// tokenUsageProvider 返回带 TokenUsage 的 assistant 文本，使单次调用即超 budget 触发 LimitReached。
type tokenUsageProvider struct {
	text string
}

func (m *tokenUsageProvider) Generate(ctx context.Context, req *blades.ModelRequest) (*blades.ModelResponse, error) {
	msg := blades.AssistantMessage(m.text)
	msg.TokenUsage = blades.TokenUsage{InputTokens: 100, OutputTokens: 100, TotalTokens: 200}
	return &blades.ModelResponse{Message: msg}, nil
}
func (m *tokenUsageProvider) Name() string { return "token-usage-mock" }

// savedMsg 记录一次 SaveMessages 调用参数。
type savedMsg struct {
	agentID   string
	sessionID string
	msgs      []agent.ReactMessage
}

// captureMessagesStore 记录 SaveMessages 调用，LoadMessages 回放缓存的最近一份历史（供 resume 路径测试）。
type captureMessagesStore struct {
	saved []savedMsg
}

func (c *captureMessagesStore) SaveMessages(_ context.Context, agentID, sessionID string, msgs []agent.ReactMessage) error {
	c.saved = append(c.saved, savedMsg{agentID: agentID, sessionID: sessionID, msgs: msgs})
	return nil
}
func (c *captureMessagesStore) LoadMessages(_ context.Context, agentID string) ([]agent.ReactMessage, error) {
	for i := len(c.saved) - 1; i >= 0; i-- {
		if c.saved[i].agentID == agentID {
			return c.saved[i].msgs, nil
		}
	}
	return nil, nil
}

// ArchiveMessages 复活重跑前作废旧快照（TODO #20① 归档语义）：清掉该 agent 的缓存记录（幂等）。
func (c *captureMessagesStore) ArchiveMessages(_ context.Context, agentID string) error {
	kept := c.saved[:0]
	for _, m := range c.saved {
		if m.agentID != agentID {
			kept = append(kept, m)
		}
	}
	c.saved = kept
	return nil
}

// newPauseTestEnv 构造一个带 tree + msgStore + 小 budget 的 Dispatcher 测试环境，
// 并注册 call_sub_agent 工具，使测试可经 Execute（含 trackChildDone 包装器）派发。
func newPauseTestEnv(t *testing.T, provider agent.ModelProvider) (*Dispatcher, *role.Registry, *mailbox.Mailbox, *captureMessagesStore, *orchestrator.Tree, *tool.Registry) {
	t.Helper()
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}, SystemPrompt: "通用领域纪律"},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	d := NewDispatcher(reg, &mockModelFactory{provider: provider}, toolsReg, mb, agent.NopMemoryPipeline{})
	// 小 budget：单次调用（200 token）即超限触发 LimitReached。
	d.WithLoopConfigByRole(func(string) agent.LoopConfig { return agent.LoopConfig{TokenBudget: 10, MaxIterations: 50} })
	msgStore := &captureMessagesStore{}
	d.WithMessagesStore(msgStore)
	tr := orchestrator.NewTree("s1", nil)
	d.WithTree(func(string) *orchestrator.Tree { return tr })
	d.RegisterCallTool(toolsReg)
	return d, reg, mb, msgStore, tr, toolsReg
}

// dispatchCtx 构造带 sessionID + agentID(=meta parentID) 的派发上下文。
func dispatchCtx() context.Context {
	return tool.WithSessionID(agent.WithAgentID(context.Background(), "s1"), "s1")
}

func waitContinuationNotice(t *testing.T, mb *mailbox.Mailbox, parentID string) *mailbox.Message {
	t.Helper()
	var got *mailbox.Message
	waitForCond(t, "parent continuation decision", func() bool {
		for _, m := range mb.Drain(parentID) {
			if strings.Contains(m.Body, "等待父 Agent 决策") {
				got = m
				return true
			}
		}
		return false
	})
	return got
}

// TestRunSubAgent_DomainLimitReachedPauses 验证 DomainAgent 触达 token 上限（经 Execute 包装器）：
// tree.Paused + msgStore 存 history + 父 pending 不减 + 直接父收到带 checkpoint/run 的决策请求。
func TestRunSubAgent_DomainLimitReachedPauses(t *testing.T) {
	d, _, mb, msgStore, tr, toolsReg := newPauseTestEnv(t, &tokenUsageProvider{text: "domain work"})
	res, err := toolsReg.Dispatch(dispatchCtx(), "call_sub_agent", map[string]any{
		"role_id":        "domain",
		"task":           "实现 config.js",
		"domain":         "配置",
		"responsibility": "负责 config.js",
	})
	if err != nil || !res.Success {
		t.Fatalf("dispatch domain failed: err=%v res=%+v", err, res)
	}
	subID := subAgentIDOf(res)
	waitForCond(t, "domain paused with checkpoint", func() bool {
		n, ok := tr.Get(subID)
		return ok && n.Status == orchestrator.StatusPaused && n.CheckpointID != "" && n.RunID != ""
	})
	if got := d.PendingChildren("s1"); got != 1 {
		t.Errorf("pending after = %d, want 1 (paused must not decrement)", got)
	}
	if len(msgStore.saved) != 1 || msgStore.saved[0].agentID != subID {
		t.Errorf("msgStore.SaveMessages not called with subID=%s, got %+v", subID, msgStore.saved)
	}
	notice := waitContinuationNotice(t, mb, "s1")
	n, _ := tr.Get(subID)
	if !strings.Contains(notice.Body, n.CheckpointID) || !strings.Contains(notice.Body, n.RunID) {
		t.Fatalf("decision notice must carry current checkpoint/run, got %q node=%+v", notice.Body, n)
	}
}

// TestRunSubAgent_AssistantLimitReachedWaitsParentDecision 验证叶子触限同样保持 Paused：
// 控制面不得擅自部分交付或释放 pending，必须由直接父 Meta 决定续跑、放弃或接管。
func TestRunSubAgent_AssistantLimitReachedWaitsParentDecision(t *testing.T) {
	d, _, mb, _, tr, toolsReg := newPauseTestEnv(t, &tokenUsageProvider{text: "partial work"})
	res, err := toolsReg.Dispatch(dispatchCtx(), "call_sub_agent", map[string]any{
		"role_id":     "code_assistant",
		"task":        "write code",
		"verify_kind": "none",
	})
	if err != nil || !res.Success {
		t.Fatalf("dispatch assistant failed: err=%v res=%+v", err, res)
	}
	subID := subAgentIDOf(res)
	waitForCond(t, "assistant paused with checkpoint", func() bool {
		n, ok := tr.Get(subID)
		return ok && n.Status == orchestrator.StatusPaused && n.CheckpointID != ""
	})
	if got := d.PendingChildren("s1"); got != 1 {
		t.Errorf("pending after = %d, want 1 (paused assistant must not decrement)", got)
	}
	notice := waitContinuationNotice(t, mb, "s1")
	if !strings.Contains(notice.Body, subID) {
		t.Fatalf("parent should receive decision request for %s, got %q", subID, notice.Body)
	}
}

// TestResumePausedRequiresMetaApprovalAndInvalidatesOldCheckpoint 验证：
// 未授权底层入口拒绝；Meta 批准后同 task/attempt 以新 run 续跑；再次触限生成新检查点，
// 旧批准失效；父 Agent 放弃只收口一次。maxPausedResumes 不得限制 Meta 的显式决策。
func TestResumePausedRequiresMetaApprovalAndInvalidatesOldCheckpoint(t *testing.T) {
	d, _, mb, msgStore, tr, toolsReg := newPauseTestEnv(t, &tokenUsageProvider{text: "domain work"})
	d.WithMaxPausedResumes(1)
	res, err := toolsReg.Dispatch(dispatchCtx(), "call_sub_agent", map[string]any{
		"role_id":        "domain",
		"task":           "实现 config.js",
		"domain":         "配置",
		"responsibility": "负责 config.js",
	})
	if err != nil || !res.Success {
		t.Fatalf("dispatch domain failed: err=%v res=%+v", err, res)
	}
	subID := subAgentIDOf(res)
	waitForCond(t, "domain paused with checkpoint", func() bool {
		n, ok := tr.Get(subID)
		return ok && n.Status == orchestrator.StatusPaused && n.CheckpointID != ""
	})
	if len(msgStore.saved) != 1 {
		t.Fatalf("want 1 persisted history, got %d", len(msgStore.saved))
	}
	waitContinuationNotice(t, mb, "s1")
	first, _ := tr.Get(subID)

	if _, err := d.ResumePaused(dispatchCtx(), subID); err == nil || !strings.Contains(err.Error(), "只能由直接父 Agent") {
		t.Fatalf("unapproved ResumePaused must be rejected, got %v", err)
	}
	approved := (&resumeAgentTool{dispatcher: d}).Execute(dispatchCtx(), map[string]any{
		"agent_id": subID, "checkpoint_id": first.CheckpointID, "expected_run_id": first.RunID,
	})
	if !approved.Success || !strings.Contains(approved.Output, "第 1 次续跑") {
		t.Fatalf("Meta approval failed: %+v", approved)
	}
	waitForCond(t, "new checkpoint after approved re-pause", func() bool {
		n, ok := tr.Get(subID)
		return ok && n.Status == orchestrator.StatusPaused && n.CheckpointID != "" && n.CheckpointID != first.CheckpointID
	})
	second, _ := tr.Get(subID)
	if second.TaskID != first.TaskID || second.AttemptID != first.AttemptID {
		t.Fatalf("continuation must keep task/attempt: first=%+v second=%+v", first, second)
	}
	if second.RunID == first.RunID || second.ContinuationSeq != first.ContinuationSeq+1 {
		t.Fatalf("continuation must use a new run and increment seq: first=%+v second=%+v", first, second)
	}
	if got := d.PendingChildren("s1"); got != 1 {
		t.Fatalf("pending after re-pause = %d, want 1", got)
	}
	waitContinuationNotice(t, mb, "s1")

	stale := (&resumeAgentTool{dispatcher: d}).Execute(dispatchCtx(), map[string]any{
		"agent_id": subID, "checkpoint_id": first.CheckpointID, "expected_run_id": first.RunID,
	})
	if stale.Success || !strings.Contains(stale.Error, "stale") {
		t.Fatalf("old checkpoint/run must be rejected, got %+v", stale)
	}
	discarded := (&cancelAgentTool{dispatcher: d}).Execute(dispatchCtx(), map[string]any{
		"agent_id": subID, "checkpoint_id": second.CheckpointID, "expected_run_id": second.RunID,
	})
	if !discarded.Success {
		t.Fatalf("Meta discard failed: %+v", discarded)
	}
	if n, _ := tr.Get(subID); n.Status != orchestrator.StatusCancelled || n.ContinuationDecision != orchestrator.ContinuationDiscarded {
		t.Fatalf("discard should cancel exactly once with audit state, got %+v", n)
	}
	if got := d.PendingChildren("s1"); got != 0 {
		t.Fatalf("pending after discard = %d, want 0", got)
	}
	if again := (&cancelAgentTool{dispatcher: d}).Execute(dispatchCtx(), map[string]any{"agent_id": subID}); again.Success {
		t.Fatalf("terminal child must not be discarded twice: %+v", again)
	}
	drains := mb.Drain("s1")
	if len(drains) != 1 || !strings.Contains(drains[0].Body, "已被上级取消") {
		t.Fatalf("discard should emit exactly one cancel notice, got %+v", drains)
	}
}
func TestDispatcher_HasPausedChild(t *testing.T) {
	d, _, _, _, tr, _ := newPauseTestEnv(t, &tokenUsageProvider{text: "x"})
	parentID := "s1"
	// 无 Paused 子节点 -> false。
	if d.HasPausedChild(parentID) {
		t.Fatal("HasPausedChild should be false with no paused child")
	}
	// 注册一个 Paused domain 子节点。
	tr.Register(orchestrator.Node{ID: "s1/domain-1", ParentID: parentID, Role: "domain", Status: orchestrator.StatusRunning, Started: time.Now()})
	tr.Pause("s1/domain-1", "token budget exhausted")
	if !d.HasPausedChild(parentID) {
		t.Error("HasPausedChild should be true after pausing a domain child")
	}
	// Finish 后不再是 Paused -> false。
	tr.Finish("s1/domain-1", "done", nil)
	if d.HasPausedChild(parentID) {
		t.Error("HasPausedChild should be false after child finishes")
	}
	// 暂停的叶子不算：叶子暂停是父（domain）的自主中转态，不得触发会话 PausedOnChild
	// （否则 meta 直派叶子被暂停时误要求用户"继续"）。
	tr.Register(orchestrator.Node{ID: "s1/code_assistant-1", ParentID: parentID, Role: "code_assistant", Status: orchestrator.StatusRunning, Started: time.Now()})
	tr.Pause("s1/code_assistant-1", "manual pause")
	if d.HasPausedChild(parentID) {
		t.Error("HasPausedChild should ignore paused leaf (non-domain) children")
	}
}

// TestDispatcher_HasPausedChildNilTree 验证 treeFn 为 nil 时不 panic 且返回 false。
func TestDispatcher_HasPausedChildNilTree(t *testing.T) {
	d := NewDispatcher(role.NewRegistry(&config.RoleConfigFile{}), &mockModelFactory{provider: &mockProvider{text: "x"}}, nil, nil, agent.NopMemoryPipeline{})
	if d.HasPausedChild("any") {
		t.Error("HasPausedChild should be false when treeFn is nil")
	}
}

// TestRunSubAgent_ManualPauseRoutesToPausedTree 验证手动单支暂停（TODO 第9⑥/10③ 审计面）：
// MarkPauseNode + StopRunning 触发 domain ctx 取消，isPauseRequested 命中走 Pause 收尾——
// 树节点 Paused（非 Failed/Cancelled）、父 pending 不减、父收一条"已暂停"处置通知、
// 节点暂停标记收尾即清（防残留误分流后续取消）。
func TestRunSubAgent_ManualPauseRoutesToPausedTree(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) }) // 释放悬挂 goroutine，防泄漏
	d, _, mb, _, tr, toolsReg := newPauseTestEnv(t, &ctxAwareHangingProvider{release: release})
	// 覆盖 env 默认的小 budget（10 token 会在悬挂前先触发 LimitReached pause，
	// 抢占手动暂停路径）——本测试只验证手动暂停分流。
	d.WithLoopConfigByRole(func(string) agent.LoopConfig { return agent.LoopConfig{TokenBudget: 1 << 30, MaxIterations: 50} })
	res, err := toolsReg.Dispatch(dispatchCtx(), "call_sub_agent", map[string]any{
		"role_id":        "domain",
		"task":           "悬挂的 domain 任务",
		"domain":         "测试",
		"responsibility": "负责测试",
	})
	if err != nil || !res.Success {
		t.Fatalf("dispatch domain failed: err=%v res=%+v", err, res)
	}
	subID := subAgentIDOf(res)
	// 前提：节点已 Running 且悬挂在 Generate 中。
	waitForCond(t, "domain running", func() bool {
		n, ok := tr.Get(subID)
		return ok && n.Status == orchestrator.StatusRunning
	})

	// 手动暂停：登记标记后触发该支路 cancel（PauseAgent 服务层语义的两步）。
	d.MarkPauseNode(subID)
	if !tr.StopRunning(subID) {
		t.Fatal("StopRunning should succeed on a Running domain node")
	}
	waitForCond(t, "domain paused by manual pause", func() bool {
		n, ok := tr.Get(subID)
		return ok && n.Status == orchestrator.StatusPaused
	})
	// 收尾清标记。
	if d.isPauseRequested(subID) {
		t.Error("pause marker should be cleared after pause finalize")
	}
	// 父 pending 不减（paused 不 trackChildDone）。
	if got := d.PendingChildren("s1"); got != 1 {
		t.Errorf("pending after manual pause = %d, want 1", got)
	}
	// 手动暂停通知父处置（domain 与叶子同路径：父须当轮 resume_agent 或 cancel_agent）。
	drains := mb.Drain("s1")
	if len(drains) != 1 || !strings.Contains(drains[0].Subject, "已暂停") {
		t.Errorf("manual pause should notify parent once with pause subject, got %+v", drains)
	}
}
