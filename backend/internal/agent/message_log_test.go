package agent

import (
	"fmt"
	"testing"

	"github.com/blockmemory/agent/backend/pkg/types"
)

// fakeMsgLogger 记录 Log/Clear 调用。
type fakeMsgLogger struct {
	logs    []string
	entries []loggedTestMessage
	cleared []string
}

type loggedTestMessage struct {
	agentID string
	seq     int
	msg     ReactMessage
}

func (f *fakeMsgLogger) Log(agentID string, seq int, msg ReactMessage) {
	f.logs = append(f.logs, fmt.Sprintf("%s#%d:%s", agentID, seq, msg.Role))
	f.entries = append(f.entries, loggedTestMessage{agentID: agentID, seq: seq, msg: msg})
}

func (f *fakeMsgLogger) Clear(agentID string) { f.cleared = append(f.cleared, agentID) }

// TestAppendLoggedHotLog 验证 appendLogged：追加同时按 seq 热写；nil logger 零行为不 panic。
func TestAppendLoggedHotLog(t *testing.T) {
	fl := &fakeMsgLogger{}
	a := NewReActAgent("session-1/domain-1", types.RoleDefinition{ID: "domain"}, nil, nil).WithMessageLogger(fl)
	h := a.appendLogged(nil, ReactMessage{Role: "user", Content: "hi"})
	h = a.appendLogged(h, ReactMessage{Role: "assistant", Content: "ok"})
	if len(h) != 2 {
		t.Fatalf("history 长度应 2, got %d", len(h))
	}
	if len(fl.logs) != 2 || fl.logs[0] != "session-1/domain-1#0:user" || fl.logs[1] != "session-1/domain-1#1:assistant" {
		t.Fatalf("热写序列不符: %v", fl.logs)
	}

	a2 := NewReActAgent("x", types.RoleDefinition{ID: "domain"}, nil, nil)
	if got := a2.appendLogged(nil, ReactMessage{Role: "user"}); len(got) != 1 {
		t.Fatal("nil logger 时 append 应正常")
	}
}

func TestAppendLoggedExecutionIdentityAndCanonicalSeq(t *testing.T) {
	fl := &fakeMsgLogger{}
	a := NewReActAgent("session-1/domain-1", types.RoleDefinition{ID: "domain"}, nil, nil).
		WithMessageLogger(fl).
		WithExecutionIdentity("task-1", "attempt-1", "run-2").
		WithMessageLogSeqBase(97) // 完整历史 100 条，压缩视图 3 条。
	view := make([]ReactMessage, 3)
	h := a.appendLogged(view, ReactMessage{Role: "user", Content: "继续"})
	h = a.appendLogged(h, ReactMessage{Role: "assistant", Content: "done"})
	if len(fl.entries) != 2 || fl.entries[0].seq != 100 || fl.entries[1].seq != 101 {
		t.Fatalf("新消息必须接在完整历史 seq=100/101，got %+v", fl.entries)
	}
	for i, entry := range fl.entries {
		if entry.msg.TaskID != "task-1" || entry.msg.AttemptID != "attempt-1" || entry.msg.RunID != "run-2" {
			t.Fatalf("消息 %d 缺执行身份: %+v", i, entry.msg)
		}
	}
	if h[len(h)-1].RunID != "run-2" {
		t.Fatalf("canonical history 也应携带执行身份: %+v", h[len(h)-1])
	}
}

// TestNewMessageLoggerNil 验证 nil Redis store → 返回 nil（调用方判空跳过）。
func TestNewMessageLoggerNil(t *testing.T) {
	if got := NewMessageLogger(nil); got != nil {
		t.Fatalf("nil store 应返回 nil logger, got %v", got)
	}
}
