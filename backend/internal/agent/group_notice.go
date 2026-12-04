package agent

// group_notice.go 群回执直投入口（SuperAgent 批次 B4）。
//
// 谁调用：`superagent.Outbox.Deliver`（bootstrap 接线）。发件箱保证"状态改了就有
// 一条回执待投"；这里负责把那条回执真的变成群聊里的一条消息。
//
// 两个落点：
//  1. `session.Messages` 追加一条 **system** 消息 —— 总管下一轮就能看到"这张单已经
//     验收/失败了"，不会重复派活；放进 user 角色会污染用户发言记录。
//  2. 事件流追加 `kind=ticket_result` —— 群页靠事件渲染，刷新后仍在（事件按 seq 落库）。
//
// 会话可能不在内存（进程刚重启、群会话被淘汰）：先懒恢复，恢复不了就报错让发件箱
// 重试（做到"重启后补投"而不是静默丢消息）。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/internal/server/eventkind"
)

// AppendGroupNotice 往会话里追加一条工单回执（Outbox.Deliver 的实体）。
func (s *ReactService) AppendGroupNotice(ctx context.Context, sessionID, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("append group notice: empty text")
	}
	if sessionID == "" {
		return fmt.Errorf("append group notice: missing session id")
	}
	// 不在内存：先恢复（老会话续聊同款路径）。
	if s.store.getSession(sessionID) == nil {
		if restored := s.store.restoreOneSession(ctx, sessionID); restored == nil {
			return fmt.Errorf("append group notice: session %s not found", sessionID)
		}
	}
	s.store.mu.Lock()
	session := s.store.sessions[sessionID]
	if session == nil {
		s.store.mu.Unlock()
		return fmt.Errorf("append group notice: session %s vanished", sessionID)
	}
	// 回执进 system 角色：下一轮 LLM 读到的是"事实"，不是用户新指令。
	session.Messages = append(session.Messages, Message{
		Role:      string(enums.ChatRoleSystem),
		Content:   "[工单回执] " + text,
		Timestamp: time.Now(),
	})
	s.store.mu.Unlock()

	s.store.addEvent(session, eventkind.System, "System", text, eventkind.TicketResult, "", "", "", "", true)
	return nil
}
