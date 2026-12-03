// tickets.go 工单只读端点（挂 /api/tickets/*）。
//
// 端面：
//   - GET /api/tickets          — 列工单（?group=&bot=&session=&status=&waiting_on=&limit=）
//   - GET /api/tickets/:id      — 读单张（附事件流与 attempt 历史）
//
// **只读是刻意的**：工单状态的写入口全部在 superagent.Core（状态机 + 账本 + 并发闸），
// HTTP 层再开一个「改状态」的写口子，等于绕过状态机与审计。用户在群里的操作（接受/驳回/
// 取消）走的是 Gate 控制命令（批次 B5），不是这里。
//
// 列表在群页与工单页共用：群页按 group 过滤，工单页可跨群看。
// Store 未接线（无 DB）时 503，与 groups/bots 同口径。

package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/blockmemory/agent/backend/internal/store"
)

// TicketHandler 工单只读端点处理器。
type TicketHandler struct {
	DB    *sql.DB
	Owner string

	// ListTickets / GetTicket 可在测试中替换（默认走 store 直连 DB）。
	ListTickets  func(ctx context.Context, db *sql.DB, f store.ListTicketsFilter) ([]store.TicketRow, error)
	GetTicket    func(ctx context.Context, db *sql.DB, id string) (*store.TicketRow, error)
	ListEvents   func(ctx context.Context, db *sql.DB, id string, afterSeq int64, limit int) ([]store.TicketEventRow, error)
	ListAttempts func(ctx context.Context, db *sql.DB, id string) ([]store.TicketAttemptRow, error)
}

// RegisterRoutes 注册 /tickets/* 路由（挂在 /api 鉴权组下）。
func (h *TicketHandler) RegisterRoutes(rg gin.IRouter) {
	rg.GET("/tickets", h.List)
	rg.GET("/tickets/:id", h.Get)
}

func (h *TicketHandler) guard(c *gin.Context) bool {
	if h.DB == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "ticket store disabled"})
		return false
	}
	return true
}

// List GET /api/tickets —— 列工单。
//
// status 支持逗号分隔多值（如 `pending_acceptance,assigned`），供「等我处理」与
// 「在跑」两类筛选复用一次请求。
func (h *TicketHandler) List(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	f := store.ListTicketsFilter{
		Owner:      h.Owner,
		GroupID:    strings.TrimSpace(c.Query("group")),
		BotID:      strings.TrimSpace(c.Query("bot")),
		SessionID:  strings.TrimSpace(c.Query("session")),
		ProjectKey: strings.TrimSpace(c.Query("project_key")),
		ThreadID:   strings.TrimSpace(c.Query("thread")),
		WaitingOn:  strings.TrimSpace(c.Query("waiting_on")),
	}
	if raw := strings.TrimSpace(c.Query("status")); raw != "" {
		for _, s := range strings.Split(raw, ",") {
			if s = strings.TrimSpace(s); s != "" {
				f.Statuses = append(f.Statuses, s)
			}
			// 上限防御：状态枚举只有 7 个，超出的值不影响查询（SQL 里不会命中）。
			if len(f.Statuses) >= 7 {
				break
			}
		}
	}
	if raw := c.Query("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			if n > 200 {
				n = 200
			}
			f.Limit = n
		}
	}

	list := h.ListTickets
	if list == nil {
		list = store.ListTickets
	}
	rows, err := list(c.Request.Context(), h.DB, f)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if rows == nil {
		rows = []store.TicketRow{}
	}
	c.JSON(http.StatusOK, gin.H{"tickets": rows})
}

// Get GET /api/tickets/:id —— 读单张工单 + 事件流 + attempt 历史。
//
// 三块一次返回：工单详情页要同时画状态时间线、attempt 时间线与结果摘要，
// 分三次请求既慢又会出现「状态已变但事件还是旧的」的错位。
func (h *TicketHandler) Get(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	get := h.GetTicket
	if get == nil {
		get = store.GetTicket
	}
	row, err := get(c.Request.Context(), h.DB, c.Param("id"))
	if err != nil {
		if errors.Is(err, store.ErrTicketNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "工单不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var afterSeq int64
	if raw := c.Query("after_seq"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			afterSeq = n
		}
	}
	listEvents := h.ListEvents
	if listEvents == nil {
		listEvents = store.ListTicketEvents
	}
	lstAttempts := h.ListAttempts
	if lstAttempts == nil {
		lstAttempts = store.ListTicketAttempts
	}
	events, eventErr := listEvents(c.Request.Context(), h.DB, row.ID, afterSeq, 200)
	attempts, attemptErr := lstAttempts(c.Request.Context(), h.DB, row.ID)
	// 事件/attempt 读取失败不阻断详情：状态与契约是主体，历史缺失只降级展示。
	resp := gin.H{"ticket": row, "events": events, "attempts": attempts}
	if eventErr != nil {
		resp["events_error"] = eventErr.Error()
	}
	if attemptErr != nil {
		resp["attempts_error"] = attemptErr.Error()
	}
	if events == nil {
		resp["events"] = []store.TicketEventRow{}
	}
	if attempts == nil {
		resp["attempts"] = []store.TicketAttemptRow{}
	}
	c.JSON(http.StatusOK, resp)
}
