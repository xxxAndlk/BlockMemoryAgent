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
	return s.appendGroupEvent(ctx, sessionID, text, "", eventkind.TicketResult, true)
}

// AppendGroupNoticeDetail 追加带结构化详情的工单回执（S2，2026-12-06）。
//
// detailJSON 是给界面渲染报告卡用的（跳转目标 + 一句话 + 元信息），
// 与 text 分开：text 是给人读的话，detail 是给卡片用的结构。
// 改文案不会改坏卡片，改卡片也不必动文案。
func (s *ReactService) AppendGroupNoticeDetail(ctx context.Context, sessionID, text, detailJSON string) error {
	return s.appendGroupEvent(ctx, sessionID, text, detailJSON, eventkind.TicketResult, true)
}

// AppendTicketStatusEvent 追加一条工单状态播报（C2 事件档，`kind=ticket_status`）。
//
// 与回执的区别：回执进 system 角色（总管下一轮要读到"这张单完成了"），状态播报
// **不进消息体**——它只是给 UI 的事件（前端折进调试档）。每迁移一次发一条，
// 若也塞进 session.Messages，总管会被一串"待就绪→就绪→已派工"淹没。
//
// 会话可能已结算不在内存（/accept 发生在回合结束之后）：懒恢复再写，写不进去
// 只告警——状态迁移本身已经落库，UI 少一条播报不算事实丢失。
func (s *ReactService) AppendTicketStatusEvent(ctx context.Context, sessionID, text, detailJSON string) error {
	return s.appendGroupEvent(ctx, sessionID, text, detailJSON, eventkind.TicketStatus, false)
}

// appendGroupEvent 懒恢复会话后追加一条事件（systemText 非空时同时进 system 消息）。
func (s *ReactService) appendGroupEvent(ctx context.Context, sessionID, text, detailJSON, kind string, intoMessages bool) error {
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
	if intoMessages {
		session.Messages = append(session.Messages, Message{
			Role:      string(enums.ChatRoleSystem),
			Content:   "[工单回执] " + text,
			Timestamp: time.Now(),
		})
	}
	s.store.mu.Unlock()

	agentName := "System"
	eventType := eventkind.System
	if kind == eventkind.TicketStatus {
		// 状态播报是调试档事件（stats），不是对白里的 system 消息。
		agentName, eventType = "工单", eventkind.Stats
	}
	if detailJSON != "" {
		s.store.addEventDetail(session, eventType, agentName, text, kind, "", "", "", "", true, detailJSON)
	} else {
		s.store.addEvent(session, eventType, agentName, text, kind, "", "", "", "", true)
	}
	return nil
}
