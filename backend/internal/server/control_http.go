package server

import (
	"context"  // 停止回执接口签名 / 验收控制面端点
	"net/http" // HTTP 状态码
	"strings"  // 停止模式/请求 ID 裁剪

	"github.com/gin-gonic/gin" // Gin Web 框架

	"github.com/blockmemory/agent/backend/internal/acceptctl" // 验收控制记录类型
	"github.com/blockmemory/agent/backend/internal/agent"     // Agent 门面与控制命令
)

// HandleSessionClarify 处理 POST /api/sessions/{id}/clarify。
// 职责：接收用户对澄清问题的回答，转发给 Agent 继续会话。
func (m *SessionManager) HandleSessionClarify(c *gin.Context) {
	id := c.Param("id")

	req, err := DecodeBody[struct {
		Answer     string   `json:"answer"`
		Answers    []string `json:"answers"` // 批量逐题答复（任务 140，下标与题目对齐）
		QuestionID string   `json:"question_id"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	if req.Answer == "" && len(req.Answers) == 0 {
		c.String(http.StatusBadRequest, "答复内容不能为空")
		return
	}

	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
		Op: agent.ControlOpClarify,
		Args: map[string]any{
			"answer":      req.Answer,
			"answers":     req.Answers,
			"question_id": req.QuestionID,
		},
	}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}

	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"status":     "running",
	})
}

// HandleSessionInterrupt 处理 POST /api/sessions/{id}/interrupt。
// 职责：向会话发送中断内容，打断当前 Agent 执行。
func (m *SessionManager) HandleSessionInterrupt(c *gin.Context) {
	id := c.Param("id")
	req, err := DecodeBody[struct {
		Content string `json:"content"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	if req.Content == "" {
		c.String(http.StatusBadRequest, "内容不能为空")
		return
	}

	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
		Op:   agent.ControlOpInterrupt,
		Args: map[string]any{"content": req.Content},
	}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}

	c.JSON(http.StatusOK, map[string]any{"session_id": id, "status": "running"})
}

// HandleSessionEnqueue 处理 POST /api/sessions/{id}/enqueue。
// 职责：将用户内容入队，供会话后续处理。
func (m *SessionManager) HandleSessionEnqueue(c *gin.Context) {
	id := c.Param("id")
	req, err := DecodeBody[struct {
		Content string `json:"content"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	if req.Content == "" {
		c.String(http.StatusBadRequest, "内容不能为空")
		return
	}

	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
		Op:   agent.ControlOpEnqueue,
		Args: map[string]any{"content": req.Content},
	}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}

	c.JSON(http.StatusOK, map[string]any{"session_id": id, "status": "running"})
}

// stopReceiptProvider 是停止回执的可选能力接口（*ReactService 实现）。
// 未实现时（测试桩/精简装配）回落旧行为（Control + 固定 200）。
type stopReceiptProvider interface {
	StopWithReceipt(ctx context.Context, sessionID, requestID string, stopChildren bool) (agent.StopReceipt, error)
}

// HandleSessionStop 处理 POST /api/sessions/{id}/stop（TODO #37 软停止）。
// 与 /cancel 的区别：不销毁——停止当前会话全部子任务（domain 落 Paused 可续跑、
// 叶子部分回灌），会话转入 PausedOnChild；倒计时内任意消息续跑，到期未续跑硬销毁。
//
// 请求体（2026-11-24 WP0 §9.1）：
//
//	{"stop_children": bool, "mode": "stop_all|meta_only", "request_id": "..."}
//
// mode 优先于 stop_children（前端统一发 mode，旧调用方可继续用 stop_children）。
// 缺省 stop_children=true（兼容无 body 的存量调用与 TUI 发 `{}`）；false = 只停主 Agent。
//
// 响应改为**实际停止回执**：applied_mode / root_cancelled / agent_count / stopped_count /
// acceptance_count / failed_node_ids / status（applied|partial|noop|failed）。前端必须
// 展示实际结果，不能把弹窗关闭当成停止成功。
func (m *SessionManager) HandleSessionStop(c *gin.Context) {
	id := c.Param("id")
	req, hasBody, err := DecodeBodyOptional[struct {
		StopChildren *bool  `json:"stop_children"`
		Mode         string `json:"mode"`
		RequestID    string `json:"request_id"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	stopChildren := true
	if hasBody && req.StopChildren != nil {
		stopChildren = *req.StopChildren
	}
	if hasBody && strings.TrimSpace(req.Mode) != "" {
		switch strings.TrimSpace(req.Mode) {
		case "stop_all":
			stopChildren = true
		case "meta_only":
			stopChildren = false
		default:
			c.String(http.StatusBadRequest, "mode 只能是 stop_all 或 meta_only")
			return
		}
	}

	if p, ok := m.agent.(stopReceiptProvider); ok {
		receipt, rerr := p.StopWithReceipt(c.Request.Context(), id, strings.TrimSpace(req.RequestID), stopChildren)
		if rerr != nil {
			msg, status := agentErrorStatus(rerr)
			c.String(status, "%s", msg)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"session_id": id,
			"status":     "stopping",
			"receipt":    receipt,
		})
		return
	}

	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
		Op:   agent.ControlOpStop,
		Args: map[string]any{"stop_children": stopChildren},
	}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}

	c.JSON(http.StatusOK, map[string]any{"session_id": id, "status": "stopping"})
}

// HandleSessionCancel 处理 POST /api/sessions/{id}/cancel。
// 职责：取消会话当前任务。
func (m *SessionManager) HandleSessionCancel(c *gin.Context) {
	id := c.Param("id")

	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{Op: agent.ControlOpCancel}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}

	c.JSON(http.StatusOK, map[string]any{"session_id": id, "status": "error"})
}

// ---------------------------------------------------------------------------
// 验收控制面端点（2026-11-24 WP0 §9，原 acceptance_http.go 合并至此：
// 新建文件不被 LSP 索引，合并到既有 handler 文件保持单一可见性）
// ---------------------------------------------------------------------------

// acceptance_http.go 验收控制面端点（2026-11-24 WP0 §9）。
//
// 三条端点：
//   - GET  /api/sessions/{id}/acceptance          当前控制记录 + 活跃运行 + 事件
//   - POST /api/sessions/{id}/acceptance/skip     显式跳过当前任务链验收
//   - POST /api/sessions/{id}/acceptance/resume   解除跳过（恢复验收）
//
// 设计要点：控制判定由 acceptctl.Controller 与 subagent.AcceptanceManager 执行，
// 本文件只做 HTTP 翻译与可见性（skip/off/代际状态必须对用户可查，不能只在日志里）。

// acceptanceCtlProvider 是验收控制面的可选能力接口（*agent.ReactService 实现）。
type acceptanceCtlProvider interface {
	AcceptanceControlInfo(ctx context.Context, sessionID string) (*acceptctl.Control, int, []acceptctl.RunEvent, error)
	AcceptanceSetSkip(ctx context.Context, sessionID, reason string, skip bool) (*acceptctl.Control, int, error)
}

func (m *SessionManager) acceptanceCtl() (acceptanceCtlProvider, bool) {
	p, ok := m.agent.(acceptanceCtlProvider)
	return p, ok
}

// HandleAcceptanceControl 处理 GET /api/sessions/{id}/acceptance。
func (m *SessionManager) HandleAcceptanceControl(c *gin.Context) {
	id := c.Param("id")
	p, ok := m.acceptanceCtl()
	if !ok {
		c.JSON(http.StatusOK, gin.H{
			"session_id": id,
			"enabled":    false,
			"note":       "验收控制面未接线（agent 未实现 AcceptanceControlInfo）",
		})
		return
	}
	ctrl, active, events, err := p.AcceptanceControlInfo(c.Request.Context(), id)
	if err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	resp := gin.H{
		"session_id": id,
		"enabled":    true,
		"active":     active,
	}
	if ctrl != nil {
		resp["control"] = ctrl
	}
	// 事件只回最近 50 条（诊断入口，不刷屏）。
	if len(events) > 50 {
		events = events[len(events)-50:]
	}
	resp["events"] = events
	c.JSON(http.StatusOK, resp)
}

// HandleAcceptanceSkip 处理 POST /api/sessions/{id}/acceptance/skip。
// body: {"reason": "..."}（可空：默认“用户显式跳过验收”）。
func (m *SessionManager) HandleAcceptanceSkip(c *gin.Context) {
	m.handleAcceptanceToggle(c, true)
}

// HandleAcceptanceResume 处理 POST /api/sessions/{id}/acceptance/resume（解除 skip）。
func (m *SessionManager) HandleAcceptanceResume(c *gin.Context) {
	m.handleAcceptanceToggle(c, false)
}

func (m *SessionManager) handleAcceptanceToggle(c *gin.Context, skip bool) {
	id := c.Param("id")
	p, ok := m.acceptanceCtl()
	if !ok {
		c.String(http.StatusServiceUnavailable, "验收控制面未接线")
		return
	}
	req, _, err := DecodeBodyOptional[struct {
		Reason string `json:"reason"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	ctrl, cancelled, serr := p.AcceptanceSetSkip(c.Request.Context(), id, strings.TrimSpace(req.Reason), skip)
	if serr != nil {
		msg, status := agentErrorStatus(serr)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"session_id":            id,
		"skip_acceptance":       skip,
		"cancelled_runs":        cancelled,
		"control":               ctrl,
		"acceptance_generation": generationOf(ctrl),
	})
}

func generationOf(ctrl *acceptctl.Control) uint64 {
	if ctrl == nil {
		return 0
	}
	return ctrl.AcceptanceGeneration
}

// 保障 server 包对 agent.AcceptanceScope 的引用不被优化掉（该类型是控制面作用域契约，
// 端点/停止回执都依赖它；显式引用便于静态检查与文档导航）。
var _ = agent.AcceptanceScope{}
