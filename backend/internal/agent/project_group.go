package agent

// project_group.go 会话级「项目群自治」模式标记（2026-12-26）。
//
// 与纯净循环（fresh_loop）的区别：
//   - 纯净循环：一 Bot 一轮用完退役，会话 nonInteractive=true，绝不问用户；
//   - 项目群自治：通用领域专家跨任务复用，在项目群里按微信群规则协作（@必回/选择性回复），
//     有项目负责人（Lead）做派工与验收裁决；用户只对路由交代目标与极少的关键拍板。
//   - 顶层入口同样是 bot_router（kind=router_home），但路由只负责建群拉人任命 Lead，
//     之后退到观察位；收到群里的 escalate_to_router 升级时，路由可以调 ask_user 问用户，
//     再把答复投回项目群（因此 nonInteractive=false）。

import (
	"context"
	"fmt"
	"time"

	"github.com/blockmemory/agent/backend/pkg/enums"
)

type projectGroupState struct {
	Enabled   bool
	GroupID   string
	LeadBotID string
}

func (s *reactInternalSession) currentProjectGroup() projectGroupState {
	if v := s.projectGroupState.Load(); v != nil {
		if st, ok := v.(projectGroupState); ok {
			return st
		}
	}
	return projectGroupState{}
}

func (s *reactInternalSession) setProjectGroup(st projectGroupState) {
	s.projectGroupState.Store(st)
}

func projectGroupFromMetaMemory(meta []map[string]any) projectGroupState {
	for _, m := range meta {
		if m == nil {
			continue
		}
		raw, ok := m["project_group"]
		if !ok {
			continue
		}
		switch v := raw.(type) {
		case map[string]any:
			en, _ := v["enabled"].(bool)
			gid, _ := v["group_id"].(string)
			lead, _ := v["lead_bot_id"].(string)
			return projectGroupState{Enabled: en, GroupID: gid, LeadBotID: lead}
		case bool:
			return projectGroupState{Enabled: v}
		}
	}
	return projectGroupState{}
}

// SetProjectGroupMode 开启会话的项目群自治模式并持久化（可回填 group_id / lead_bot_id）。
func (s *ReactService) SetProjectGroupMode(ctx context.Context, sessionID string, enabled bool, groupID, leadBotID string) error {
	s.store.mu.RLock()
	sess := s.store.sessions[sessionID]
	s.store.mu.RUnlock()
	if sess == nil {
		sess = s.store.restoreOneSession(ctx, sessionID)
	}
	if sess == nil {
		return fmt.Errorf("project group: session %s not found", sessionID)
	}
	s.store.mu.Lock()
	st := sess.currentProjectGroup()
	st.Enabled = enabled
	if groupID != "" {
		st.GroupID = groupID
	}
	if leadBotID != "" {
		st.LeadBotID = leadBotID
	}
	if enabled {
		sess.kind = KindRouterHome
		sess.nonInteractive = false
	}
	sess.setProjectGroup(st)
	s.store.mu.Unlock()
	s.store.persistHistory(sess)
	return nil
}

// ProjectGroupSessionInfo 返回 (是否开启, group_id, lead_bot_id)。
func (s *ReactService) ProjectGroupSessionInfo(sessionID string) (bool, string, string) {
	if s == nil || sessionID == "" {
		return false, "", ""
	}
	s.store.mu.RLock()
	sess := s.store.sessions[sessionID]
	s.store.mu.RUnlock()
	if sess == nil {
		return false, "", ""
	}
	st := sess.currentProjectGroup()
	return st.Enabled, st.GroupID, st.LeadBotID
}

// ProjectGroupInfoForPrompt 供群工具解析当前会话绑定的项目群与 Lead（ctx 无群 id 时兜底）。
func (s *ReactService) ProjectGroupInfoForPrompt(ctx context.Context, sessionID string) (string, string, string) {
	en, gid, lead := s.ProjectGroupSessionInfo(sessionID)
	if !en {
		return "", "", ""
	}
	return gid, lead, ""
}

// WakeProjectGroupRouter 唤醒项目群对应的路由会话处理升级求助/用户转达。
func (s *ReactService) WakeProjectGroupRouter(sessionID, wakeInput string) bool {
	session := s.store.getSession(sessionID)
	if session == nil {
		return false
	}
	s.store.mu.Lock()
	switch session.Status {
	case enums.SessionStatusRunning:
		s.store.mu.Unlock()
		return false
	default:
		session.Status = enums.SessionStatusRunning
		session.EndedAt = nil
		session.wakeInput = wakeInput
		session.nonInteractive = false
		restartSessionContext(session)
		s.store.mu.Unlock()
		s.store.persistHistory(session)
		s.store.persistEvents(session)
		go s.resumeSession(session)
		return true
	}
}

// SetProjectGroupBlockProvider 注入项目群会话每轮尾部状态块。
func (s *ReactService) SetProjectGroupBlockProvider(fn func(ctx context.Context, sessionID string) string) {
	s.projectGroupBlockFn = fn
}

// AppendProjectChatEvent 往会话事件流追加一条 project_chat 实时事件（供前端群聊流即时刷新，不进模型消息体）。
func (s *ReactService) AppendProjectChatEvent(ctx context.Context, sessionID, text, detailJSON string) error {
	if sessionID == "" {
		return fmt.Errorf("missing session id")
	}
	if s.store.getSession(sessionID) == nil {
		if s.store.restoreOneSession(ctx, sessionID) == nil {
			return fmt.Errorf("session %s not found", sessionID)
		}
	}
	s.store.mu.RLock()
	session := s.store.sessions[sessionID]
	s.store.mu.RUnlock()
	if session == nil {
		return fmt.Errorf("session %s vanished", sessionID)
	}
	s.store.addEventDetail(session, "project_chat", "群聊", text, "project_chat", "", "", "", "", false, detailJSON)
	return nil
}

// WorkDirOfSession 读取会话生效工作目录。
// MarkProjectGroupCompleted 项目群 project_finish 后把关联的路由壳会话标为已完成并持久化，
// 避免左栏一直停在「中断/等待子任务」状态。
func (s *ReactService) MarkProjectGroupCompleted(ctx context.Context, sessionID string) {
	if s == nil || sessionID == "" {
		return
	}
	if s.store.getSession(sessionID) == nil {
		_ = s.store.restoreOneSession(ctx, sessionID)
	}
	s.store.mu.Lock()
	sess := s.store.sessions[sessionID]
	if sess == nil {
		s.store.mu.Unlock()
		return
	}
	now := time.Now()
	sess.Status = enums.SessionStatusCompleted
	sess.EndedAt = &now
	s.store.mu.Unlock()
	s.store.persistHistory(sess)
}

func (s *ReactService) WorkDirOfSession(sessionID string) string {
	if s == nil || sessionID == "" {
		return ""
	}
	s.store.mu.RLock()
	sess := s.store.sessions[sessionID]
	s.store.mu.RUnlock()
	if sess != nil {
		if wd := sess.currentWorkDir(); wd != "" {
			return wd
		}
	}
	return ""
}
