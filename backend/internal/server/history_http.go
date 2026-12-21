package server

// history_http.go — 历史账本端点（2026-12-06）。
//
// GET /api/history/turns?days=30&limit=200&q=keyword
//
// 背景：路由是唯一入口，用户的历史天然全在路由会话里。历史页的读法是
// 「按天 → 按每次用户发送（一轮）」，而不是「按会话」——一个会话能跨几十天、
// 几十轮（实测单会话最多 31 条 user_message、跨 11 天），会话粒度列表既找不到事
// 也没法按天归类。
//
// 轮次定义与前端 groupEventsToTurns 同源：一条 type='user_message' 开启一轮。
// 本端点只做一轮一行的投影（用户原话 + 该轮回执摘要 + 状态/目录），
// 点进去看完整对话走既有的 GET /api/sessions/:id（对话 + 监控）。
//
// 为什么不复用 GET /api/sessions：那是会话粒度。会话能给出"有哪些会话"，
// 给不出"哪天我说了什么、路由回了什么"。

import (
	"context"
	"net/http"
	"strconv"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/gin-gonic/gin"
)

// HistoryTurnStore 是 /api/history/turns 所需的最小存储契约。
// 由 *store.SessionStore 实现（store 已提供同名方法）；测试可换假实现。
// 单独抽接口是为了让 handler 可测，且明确"这个端点只读、不碰运行时"。
type HistoryTurnStore interface {
	ListHistoryTurns(ctx context.Context, days, limit int, keyword string) ([]store.HistoryTurn, error)
	CountHistoryTurns(ctx context.Context, days int) (int, error)
	// GetEvents 读某会话的完整事件流水（从底账表，不读内存）。
	// 路由页刷新恢复靠它：重启后内存会话只从 session_history 重建 3 条
	// （启动/用户消息/运行中断提示），完整轨迹仍在 session_events 里。
	GetEvents(ctx context.Context, sessionID string) ([]store.SessionEventRecord, error)
}

const (
	historyTurnsDefaultDays  = 30
	historyTurnsMaxDays      = 3650 // 10 年：实质等于"不限"，但挡住恶意超大 interval
	historyTurnsDefaultLimit = 200
	historyTurnsMaxLimit     = 2000
)

// HistorySessionStore 是 /api/history/sessions 的最小存储契约。
// 单独定义而不是并进 HistoryTurnStore：老测试的 fake 只需实现轮次方法，
// 不需要为了一个新增只读视图补空实现。
type HistorySessionStore interface {
	ListHistorySessions(ctx context.Context, days, limit int, keyword string) ([]store.HistorySession, error)
	CountHistorySessions(ctx context.Context, days int) (int, error)
}

// HandleHistorySessions 处理 GET /api/history/sessions。
//
// 与 /history/turns 的关系：会话视图（设计图 R 默认）与轮次视图共用
// days/limit/q 参数；任务数与 Token 由底账聚合，不接受前端传值。
func (m *SessionManager) HandleHistorySessions(c *gin.Context) {
	if m.historyStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "历史账本未接线（未配置 PostgreSQL 持久化）"})
		return
	}
	st, ok := m.historyStore.(HistorySessionStore)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "会话历史视图未接线"})
		return
	}

	days := historyTurnsDefaultDays
	if q := c.Query("days"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			days = min(n, historyTurnsMaxDays)
		}
	}
	limit := historyTurnsDefaultLimit
	if q := c.Query("limit"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			limit = min(n, historyTurnsMaxLimit)
		}
	}
	keyword := c.Query("q")

	rows, err := st.ListHistorySessions(c.Request.Context(), days, limit, keyword)
	if err != nil {
		m.logError(c.Request.Context(), "list history sessions", err)
		c.String(http.StatusInternalServerError, "%s", err.Error())
		return
	}
	total, err := st.CountHistorySessions(c.Request.Context(), days)
	if err != nil {
		total = len(rows)
	}
	c.JSON(http.StatusOK, gin.H{
		"sessions": rows,
		"total":    total,
		"days":     days,
		"limit":    limit,
	})
}

// HandleHistoryTurns 处理 GET /api/history/turns。
// 职责：按轮次倒序返回历史账本投影，供历史页按天分组渲染。
//
// 查询参数：
//   - days：只取最近 N 天（默认 30，上限 3650）；
//   - limit：最多返回多少轮（默认 200，上限 2000）；
//   - q：对用户原话做关键词过滤（ILIKE，可空）。
//
// 响应：{"turns":[...], "total": N, "days": D, "limit": L}。
// total 是窗口内轮次总数（不受 limit 影响），用于提示历史页"还有多少没显示"。
func (m *SessionManager) HandleHistoryTurns(c *gin.Context) {
	if m.historyStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "历史账本未接线（未配置 PostgreSQL 持久化）"})
		return
	}

	days := historyTurnsDefaultDays
	if q := c.Query("days"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			days = min(n, historyTurnsMaxDays)
		}
	}
	limit := historyTurnsDefaultLimit
	if q := c.Query("limit"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			limit = min(n, historyTurnsMaxLimit)
		}
	}
	keyword := c.Query("q")

	turns, err := m.historyStore.ListHistoryTurns(c.Request.Context(), days, limit, keyword)
	if err != nil {
		m.logError(c.Request.Context(), "list history turns", err)
		c.String(http.StatusInternalServerError, "%s", err.Error())
		return
	}
	total, err := m.historyStore.CountHistoryTurns(c.Request.Context(), days)
	if err != nil {
		// 计数失败不该让主列表挂掉：降级为 len(turns)，前端只少一句"共 N 轮"。
		total = len(turns)
	}

	c.JSON(http.StatusOK, gin.H{
		"turns": turns,
		"total": total,
		"days":  days,
		"limit": limit,
	})
}

// HandleSessionEvents 处理 GET /api/history/sessions/:id/events。
//
// 为什么要单独一个端点（2026-12-07）：
// GET /api/sessions/:id 的事件来自**内存会话对象的 a.Events**；进程重启后那些
// 会话是从 session_history 重建的，只带 3 条（会话启动 / 用户消息 / “运行中断”），
// 完整轨迹（148 条）仍躺在 session_events 底账里。路由页刷新后如果只读内存，
// 用户会以为“我刚才发的那条不见了”——实际上它一直在库里。
//
// 本端点直读底账表，与内存状态无关：会话活着死了都能翻。
func (m *SessionManager) HandleSessionEvents(c *gin.Context) {
	if m.historyStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "会话事件未接线（未配置 PostgreSQL 持久化）"})
		return
	}
	id := c.Param("id")
	if id == "" {
		c.String(http.StatusBadRequest, "缺少会话 id")
		return
	}
	records, err := m.historyStore.GetEvents(c.Request.Context(), id)
	if err != nil {
		m.logError(c.Request.Context(), "get session events", err)
		c.String(http.StatusInternalServerError, "%s", err.Error())
		return
	}
	// 直接透传存储层结构（字段名已带 json tag，前端少一层映射）。
	c.JSON(http.StatusOK, gin.H{"session_id": id, "events": records, "total": len(records)})
}
