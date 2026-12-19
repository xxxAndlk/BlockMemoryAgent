package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/model"
	"github.com/blockmemory/agent/backend/internal/server/eventkind"
)

// TestFallbackObserverWritesStructuredEvent 降级事件必须带 kind=model_fallback 与
// 可回放的 detail（role/from/to/attempt/error/error_kind），不能只是一句 System 文本。
func TestFallbackObserverWritesStructuredEvent(t *testing.T) {
	st := newReactSessionStore(nil)
	sess := &reactInternalSession{ID: "s-fallback"}
	st.mu.Lock()
	st.sessions[sess.ID] = sess
	st.mu.Unlock()
	svc := &ReactService{store: st}

	svc.fallbackObserver(sess.ID)(model.FallbackEvent{
		RoleID: "meta", From: "primary", To: "backup", Attempt: 1,
		Err: `400 {"error":{"code":"InvalidSubscription"}}`, ErrorKind: model.ModelErrorSubscription,
	})

	var found bool
	for _, ev := range sess.Events {
		if ev.Kind != eventkind.ModelFallback {
			continue
		}
		found = true
		var detail map[string]any
		if err := json.Unmarshal([]byte(ev.DetailJSON), &detail); err != nil {
			t.Fatalf("detail_json 不是合法 JSON: %v (%s)", err, ev.DetailJSON)
		}
		if detail["role_id"] != "meta" || detail["from"] != "primary" || detail["to"] != "backup" {
			t.Fatalf("detail 字段错误: %+v", detail)
		}
		if detail["error_kind"] != model.ModelErrorSubscription {
			t.Fatalf("error_kind = %v", detail["error_kind"])
		}
		if ev.Message == "" || ev.Agent != "System" {
			t.Fatalf("事件展示字段错误: %+v", ev)
		}
	}
	if !found {
		t.Fatalf("未找到 kind=%s 的事件: %+v", eventkind.ModelFallback, sess.Events)
	}
}

// TestHandleLiveEventModelFallback 验证 Dispatcher 注入的降级 LiveEvent 落成
// kind=model_fallback 的系统事件，Detail 原样保留。
func TestHandleLiveEventModelFallback(t *testing.T) {
	st := newReactSessionStore(nil)
	sess := &reactInternalSession{ID: "s-worker-fallback"}
	st.mu.Lock()
	st.sessions[sess.ID] = sess
	st.mu.Unlock()
	svc := &ReactService{store: st}

	svc.handleLiveEvent(sess, LiveEvent{
		Kind: LiveEventModelFallback, Agent: "domain", AgentID: "s/domain-1",
		Text:  "模型降级: primary → backup（主模型出错，已自动切换备胎）",
		Error: "connection refused", Detail: `{"role_id":"domain","from":"primary","to":"backup","error_kind":"network"}`,
	})
	var found bool
	for _, ev := range sess.Events {
		if ev.Kind != eventkind.ModelFallback {
			continue
		}
		found = true
		if ev.Agent != "System" || !strings.Contains(ev.Message, "primary") || ev.DetailJSON == "" {
			t.Fatalf("事件字段错误: %+v", ev)
		}
	}
	if !found {
		t.Fatalf("未找到 model_fallback 事件: %+v", sess.Events)
	}
}
