package agent

// ticket_command_test.go 群会话控制命令拦截（B5）与群回执投递（B4）。
//
// 这里只验"接得上、拦得住、投得进"三件事；状态机本身在 superagent 的真库用例里。

import (
	"context"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/server/eventkind"
	"github.com/blockmemory/agent/backend/pkg/enums"
)

// 群会话里的 /accept 交给 hook，不进模型；hook 未接线时照旧当普通文本。
func TestTicketCommandInterceptedForGroupSession(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	var gotGroup, gotText string
	svc.SetTicketCommandHandler(func(_ context.Context, _ string, groupID, text string) (bool, string, error) {
		gotGroup, gotText = groupID, text
		return true, "已验收：tk_x", nil
	})
	sess := svc.store.createSession("群会话", "")
	svc.store.mu.Lock()
	sess.groupID = "g1"
	svc.store.mu.Unlock()

	if err := svc.sendMessage(context.Background(), sess.ID, "/accept tk_x"); err != nil {
		t.Fatalf("sendMessage: %v", err)
	}
	if gotGroup != "g1" || gotText != "/accept tk_x" {
		t.Fatalf("命令没交到 hook: group=%q text=%q", gotGroup, gotText)
	}
	// 命令结果落事件（群页看得到），且不进 LLM（会话没有新增 assistant 消息）
	var sawReply bool
	for _, ev := range sess.Events {
		if ev.Type == eventkind.System && strings.Contains(ev.Message, "已验收") {
			sawReply = true
		}
	}
	if !sawReply {
		t.Error("命令结果应作为 System 事件落进事件流（用户在群里要看得见）")
	}

	// 未登记命令（比如一条路径）不该被吞：hook 返回 handled=false → 落回正常对话
	svc.SetTicketCommandHandler(func(_ context.Context, _ string, _, _ string) (bool, string, error) {
		return false, "", nil
	})
	if err := svc.sendMessage(context.Background(), sess.ID, "/tmp/a.txt 看一下"); err != nil {
		t.Fatalf("未登记命令应正常继续: %v", err)
	}
}

// 普通会话（没挂群）不拦截：/xxx 仍按快捷指令规则处理，不影响既有用法。
func TestTicketCommandIgnoredForPlainSession(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	called := false
	svc.SetTicketCommandHandler(func(context.Context, string, string, string) (bool, string, error) {
		called = true
		return true, "", nil
	})
	sess := svc.store.createSession("普通会话", "")
	if err := svc.sendMessage(context.Background(), sess.ID, "/accept x"); err != nil {
		t.Fatalf("sendMessage: %v", err)
	}
	if called {
		t.Error("普通会话不应走工单命令拦截")
	}
}

// AppendGroupNotice：消息进会话（下一轮总管能看到），事件 kind=ticket_result（群页渲染）。
func TestAppendGroupNotice(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	sess := svc.store.createSession("群会话", "")
	svc.store.mu.Lock()
	sess.groupID = "g1"
	svc.store.mu.Unlock()

	if err := svc.AppendGroupNotice(context.Background(), sess.ID, "【工单完成·待验收】限流"); err != nil {
		t.Fatalf("AppendGroupNotice: %v", err)
	}
	svc.store.mu.RLock()
	var msg, event string
	for _, m := range sess.Messages {
		if strings.Contains(m.Content, "工单完成·待验收") {
			msg = m.Role
		}
	}
	for _, ev := range sess.Events {
		if ev.Kind == eventkind.TicketResult {
			event = ev.Message
		}
	}
	svc.store.mu.RUnlock()
	if msg != string(enums.ChatRoleSystem) {
		t.Errorf("回执应以 system 角色进入上下文（是事实不是用户指令），got %q", msg)
	}
	if !strings.Contains(event, "待验收") {
		t.Error("回执应落 kind=ticket_result 事件（群页靠它渲染）")
	}

	// 不存在的会话：报错而不是静默（发件箱据此重试）
	if err := svc.AppendGroupNotice(context.Background(), "s_missing", "x"); err == nil {
		t.Error("目标会话不存在应报错（发件箱要重试，不能静默丢）")
	}
}
