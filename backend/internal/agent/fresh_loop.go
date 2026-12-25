package agent

// fresh_loop.go 会话级「纯净循环模式」标记（一 Bot 一轮、用完即退役、记忆零继承）。
//
// 存储：reactInternalSession.freshLoopState atomic.Value 存 freshLoopState{Enabled, Finished}；
// 持久化在 session_history.meta_memory 的 `fresh_loop` 键（map[string]any），零迁移。
// 读取方：bootstrap 的超管循环守卫（经 SetFreshLoopSessionHook 或直接调 IsFreshLoopSession）、
// 超管块注入（每轮给路由注入循环纪律）。

import (
	"context"
	"fmt"
	"github.com/blockmemory/agent/backend/pkg/enums"
	"strings"
)

type freshLoopState struct {
	Enabled  bool
	Finished bool
}

func (s *reactInternalSession) currentFreshLoop() freshLoopState {
	if v := s.freshLoopState.Load(); v != nil {
		if st, ok := v.(freshLoopState); ok {
			return st
		}
	}
	return freshLoopState{}
}

func (s *reactInternalSession) setFreshLoop(st freshLoopState) {
	s.freshLoopState.Store(st)
}

func freshLoopFromMetaMemory(meta []map[string]any) freshLoopState {
	for _, m := range meta {
		if m == nil {
			continue
		}
		raw, ok := m["fresh_loop"]
		if !ok {
			continue
		}
		switch v := raw.(type) {
		case map[string]any:
			en, _ := v["enabled"].(bool)
			fin, _ := v["finished"].(bool)
			return freshLoopState{Enabled: en, Finished: fin}
		case bool:
			return freshLoopState{Enabled: v}
		}
	}
	return freshLoopState{}
}

// SetFreshLoopMode 开启或关闭指定会话的纯净循环模式并立即持久化。
// 开启时会话顶层角色解析恒为路由（bot_router），且 ask_user 按无人值守自动决策，保证闭环不中断。
func (s *ReactService) SetFreshLoopMode(ctx context.Context, sessionID string, enabled bool) error {
	s.store.mu.RLock()
	sess := s.store.sessions[sessionID]
	s.store.mu.RUnlock()
	if sess == nil {
		sess = s.store.restoreOneSession(ctx, sessionID)
	}
	if sess == nil {
		return fmt.Errorf("fresh loop: session %s not found", sessionID)
	}
	s.store.mu.Lock()
	st := sess.currentFreshLoop()
	st.Enabled = enabled
	if enabled {
		st.Finished = false
		sess.nonInteractive = true
	}
	sess.setFreshLoop(st)
	s.store.mu.Unlock()
	s.store.persistHistory(sess)
	return nil
}

// IsFreshLoopSession 判断会话是否处于「纯净循环模式」且尚未 finish。
// 会话不在内存时尝试懒恢复（重启后未重新打开会话时，循环守卫仍能正确判定）。
func (s *ReactService) IsFreshLoopSession(ctx context.Context, sessionID string) bool {
	if strings.TrimSpace(sessionID) == "" || s == nil || s.store == nil {
		return false
	}
	s.store.mu.RLock()
	sess := s.store.sessions[sessionID]
	s.store.mu.RUnlock()
	if sess == nil {
		sess = s.store.restoreOneSession(ctx, sessionID)
	}
	if sess == nil {
		return false
	}
	st := sess.currentFreshLoop()
	return st.Enabled && !st.Finished
}

// FinishFreshLoopSession 将纯净循环标记为已完成（finish_loop 工具回调），持久化并保留 Enabled 以便审计。
func (s *ReactService) FinishFreshLoopSession(ctx context.Context, sessionID string) error {
	s.store.mu.RLock()
	sess := s.store.sessions[sessionID]
	s.store.mu.RUnlock()
	if sess == nil {
		sess = s.store.restoreOneSession(ctx, sessionID)
	}
	if sess == nil {
		return nil
	}
	st := sess.currentFreshLoop()
	st.Finished = true
	sess.setFreshLoop(st)
	s.store.persistHistory(sess)
	return nil
}

// FreshLoopStatus 返回 (enabled, finished)。
func (s *ReactService) FreshLoopStatus(ctx context.Context, sessionID string) (bool, bool) {
	s.store.mu.RLock()
	sess := s.store.sessions[sessionID]
	s.store.mu.RUnlock()
	if sess == nil {
		sess = s.store.restoreOneSession(ctx, sessionID)
	}
	if sess == nil {
		return false, false
	}
	st := sess.currentFreshLoop()
	return st.Enabled, st.Finished
}

// WakeFreshLoop 纯净循环专用唤醒：允许从 completed / error（服务重启中断）/ paused /
// awaiting_child 恢复路由循环；仅当会话正处于 running（正在跑一轮路由）时返回 false。
// 这样后端重启把循环会话置为 error 后，看门狗无需人工发消息也能自动把循环拉起来。
func (s *ReactService) WakeFreshLoop(parentID, wakeInput string) bool {
	session := s.store.getSession(parentID)
	if session == nil {
		return false
	}
	s.store.mu.Lock()
	if !session.currentFreshLoop().Enabled || session.currentFreshLoop().Finished {
		s.store.mu.Unlock()
		return false
	}
	switch session.Status {
	case enums.SessionStatusRunning:
		s.store.mu.Unlock()
		return false
	default:
		session.Status = enums.SessionStatusRunning
		session.EndedAt = nil
		session.wakeInput = wakeInput
		session.nonInteractive = true
		restartSessionContext(session)
		s.store.mu.Unlock()
		s.store.persistHistory(session)
		s.store.persistEvents(session)
		go s.resumeSession(session)
		return true
	}
}
