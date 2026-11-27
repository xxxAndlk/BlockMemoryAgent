package subagent

import (
	"context"
	"sync"
	"testing"

	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/domain/orchestrator"
	"github.com/blockmemory/agent/backend/internal/team"
	"github.com/go-kratos/blades"
)

type hotContinuationProvider struct {
	mu      sync.Mutex
	lastReq *blades.ModelRequest
}

func (p *hotContinuationProvider) Generate(_ context.Context, req *blades.ModelRequest) (*blades.ModelResponse, error) {
	p.mu.Lock()
	p.lastReq = req
	p.mu.Unlock()
	return &blades.ModelResponse{Message: blades.AssistantMessage("续跑完成")}, nil
}

func (p *hotContinuationProvider) Name() string { return "hot-continuation-mock" }

type hotContinuationLog struct {
	agentID string
	seq     int
	msg     agent.ReactMessage
}

type hotContinuationLogger struct {
	mu   sync.Mutex
	logs []hotContinuationLog
}

func (l *hotContinuationLogger) Log(agentID string, seq int, msg agent.ReactMessage) {
	l.mu.Lock()
	l.logs = append(l.logs, hotContinuationLog{agentID: agentID, seq: seq, msg: msg})
	l.mu.Unlock()
}

func (l *hotContinuationLogger) Clear(string) {}

func TestHotDomainContextContinuationBoundsViewAndPreservesCanonicalHistory(t *testing.T) {
	provider := &hotContinuationProvider{}
	d, _, tr, _ := newIdleTestEnv(t, provider, 0)
	logger := &hotContinuationLogger{}
	d.WithMessageLogger(logger)

	const subID = "s1/domain-continuation"
	tr.Register(orchestrator.Node{
		ID: subID, ParentID: "s1", Role: "domain", Domain: "配置",
		Status: orchestrator.StatusRunning, TaskID: "task-1", AttemptID: "attempt-1", RunID: "run-2",
		CheckpointID: "checkpoint-1", PauseCause: string(team.PauseContextThreshold),
		ContinuationDecision: orchestrator.ContinuationStarting,
	})
	full := []agent.ReactMessage{{Role: "user", Content: "原始任务", TaskID: "task-1", AttemptID: "attempt-1", RunID: "run-1"}}
	for i := 0; i < 14; i++ {
		full = append(full, agent.ReactMessage{Role: "assistant", Content: string(rune('a' + i)), TaskID: "task-1", AttemptID: "attempt-1", RunID: "run-1"})
	}
	s := &domainSlot{
		id: subID, sessionID: "s1", parentID: "s1", domain: "配置",
		workDir: t.TempDir(), state: slotRunning, history: append([]agent.ReactMessage(nil), full...),
	}

	result, err := d.runDomainEngine(s, dispatchCtx(), func() {}, "继续", 0)
	if err != nil {
		t.Fatalf("hot continuation failed: %v", err)
	}
	provider.mu.Lock()
	req := provider.lastReq
	provider.mu.Unlock()
	if req == nil {
		t.Fatal("model request was not captured")
	}
	if len(req.Messages) >= len(full)+1 {
		t.Fatalf("context-threshold continuation should bound model view: request=%d full seed=%d", len(req.Messages), len(full))
	}
	if len(result.History) != len(full)+2 {
		t.Fatalf("canonical history length=%d, want %d", len(result.History), len(full)+2)
	}
	for i := range full {
		if result.History[i].Content != full[i].Content {
			t.Fatalf("canonical prefix changed at %d: got %q want %q", i, result.History[i].Content, full[i].Content)
		}
	}
	s.mu.Lock()
	storedLen := len(s.history)
	s.mu.Unlock()
	if storedLen != len(full)+2 {
		t.Fatalf("slot canonical history length=%d, want %d", storedLen, len(full)+2)
	}

	logger.mu.Lock()
	logs := append([]hotContinuationLog(nil), logger.logs...)
	logger.mu.Unlock()
	if len(logs) != 2 {
		t.Fatalf("new message logs=%d, want user+assistant=2: %+v", len(logs), logs)
	}
	for i, entry := range logs {
		wantSeq := len(full) + i
		if entry.seq != wantSeq {
			t.Errorf("log %d seq=%d, want %d", i, entry.seq, wantSeq)
		}
		if entry.agentID != subID || entry.msg.TaskID != "task-1" || entry.msg.AttemptID != "attempt-1" || entry.msg.RunID != "run-2" {
			t.Errorf("log %d has wrong execution identity: %+v", i, entry)
		}
	}
}
