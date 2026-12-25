// tickets.go 工单只读端点（挂 /api/tickets/*）。
//
// 端面：
//   - GET /api/tickets          — 列工单（?group=&bot=&session=&status=&waiting_on=&limit=）
//   - GET /api/tickets/:id      — 读单张（附事件流与 attempt 历史）
//   - POST /api/tickets/:id/command — 验收/退回/取消/讨论/继续（**经 Gate 命令执行器**，
//     见下；discuss/resume 是 D3 的讨论模式开关，与群里 `/discuss` `/resume` 同一条路径）
//   - POST /api/tickets/:id/thread  — 给这张单的执行 Bot 留言（D1 线程面；运行中走
//     邮箱注入，终态走同 ID 复活重跑，全部由 agent.MessageAgent 决定）
//
// **为什么 GET 是只读、写口只有 command 一个**：工单状态的唯一写入口是 superagent.Core
// （状态机 + 审计 + 并发闸）。HTTP 层直接 UPDATE 等于绕过它。command 端点自己也不改库，
// 它把请求翻译成与群聊里一模一样的控制命令（`/accept` `/return` `/cancel`），交给
// Gate 执行器——**同一条写路径**，审计里看到的 actor 也一致（human）。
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

	// Command 控制命令执行器（bootstrap 接 Gate.ExecuteCommand）。
	// nil 时 command 端点 503：**不**退化成直连 SQL 的写口子。
	Command func(ctx context.Context, ticketID, command, note string) (reply string, err error)

	// ThreadMessage 线程内发言（bootstrap 接 agent.MessageAgent 的工单路由）。
	// nil 时 thread 端点 503（读侧仍可用：尝试链在 GET /tickets/:id 里）。
	ThreadMessage func(ctx context.Context, ticketID, content string) (queued bool, agentID string, err error)

	// BotChat 读某个 Worker 的对话流（跨所有任务，按时间正序分页）。
	// nil 时 503。可在测试中替换。
	BotChat func(ctx context.Context, db *sql.DB, q store.BotChatQuery) (*store.BotChatPage, error)
}

// RegisterRoutes 注册 /tickets/* 路由（挂在 /api 鉴权组下）。
func (h *TicketHandler) RegisterRoutes(rg gin.IRouter) {
	rg.GET("/tickets", h.List)
	rg.GET("/tickets/:id", h.Get)
	rg.POST("/tickets/:id/command", h.CommandTicket)
	rg.POST("/tickets/:id/thread", h.PostThreadMessage)
	// Worker 对话流（2026-12-07）：花名册点进某个 Bot 的聊天页。
	rg.GET("/bots/:id/chat", h.BotChatMessages)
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

// CommandTicket POST /api/tickets/:id/command —— 验收/退回/取消。
//
// 请求体 `{"command":"accept|return|cancel|discuss|resume|stop","note":"退回原因（return 时可带）"}`。
//
// stop 是常驻任务的显式停止（S6）：running → stopped，之后可再起（stopped → running）。
// 与 cancel 的区别：cancel 是"这件事不做了"（终态），stop 是"先停一下"。
// 失败一律 400（状态机拒绝是用户可读的业务错误，不是服务端 500）。
func (h *TicketHandler) CommandTicket(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	if h.Command == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "工单命令未接线（只读模式）"})
		return
	}
	var req struct {
		Command string `json:"command"`
		Note    string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体不是合法 JSON"})
		return
	}
	cmd := strings.ToLower(strings.TrimSpace(req.Command))
	switch cmd {
	case "accept", "return", "cancel", "discuss", "resume", "stop", "retry":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "command 只支持 accept / return / cancel / discuss / resume / stop / retry"})
		return
	}
	reply, err := h.Command(c.Request.Context(), c.Param("id"), cmd, strings.TrimSpace(req.Note))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": reply})
		return
	}
	c.JSON(http.StatusOK, gin.H{"reply": reply})
}

// PostThreadMessage POST /api/tickets/:id/thread —— 给这张单的执行 Bot 留言。
//
// 请求体 `{"content":"..."}`。语义完全交给 agent.MessageAgent：
//   - Worker 还在跑 → 邮箱注入，下一轮生效（`queued=true`）；
//   - Worker 已终态（done/unverified/failed）→ 同 ID 复活重跑，种子带上这条消息
//     （父 Agent 会收到「复活返工」通知）；
//   - 没有执行者（从没跑过/被淘汰）→ 409，明确告诉调用方没有可投递对象。
//
// 为什么不做"直接写消息表"：Worker 的上下文归 Dispatcher/Tree 管，绕过它们写
// 一条消息既不进 LLM 的下一轮，也会在复活时被覆盖——看着"发出去了"，实际没人读。
func (h *TicketHandler) PostThreadMessage(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	if h.ThreadMessage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "线程通道未接线"})
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体不是合法 JSON"})
		return
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "content 不能为空"})
		return
	}
	queued, agentID, err := h.ThreadMessage(c.Request.Context(), c.Param("id"), content)
	if err != nil {
		// 业务拒绝（工单不存在 / 没有执行者 / 忙碌）一律 409，与 agents/message 同口径。
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "agent_id": agentID})
		return
	}
	c.JSON(http.StatusOK, gin.H{"queued": queued, "agent_id": agentID})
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
	// 线程面（D1）：最近一次尝试的执行者是"插话"的投递目标；前端凭它去拉
	// `/api/sessions/{sid}/agents/{aid}/messages`，不必再猜 agent id。
	threadAgentID := ""
	for _, a := range attempts {
		if strings.TrimSpace(a.AgentID) != "" {
			threadAgentID = a.AgentID
			break
		}
	}
	resp["thread"] = gin.H{"agent_id": threadAgentID, "directable": threadAgentID != ""}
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

// BotChatMessages GET /api/bots/:id/chat?before=&limit=
//
// Worker 对话页的数据源（2026-12-07）。用户要的形态：「单独 bot 用对话形式展示，
// 进入时在最低端展示 50 条最近消息，可往上拉加载，类似微信」。
//
// 返回的 messages 按时间**升序**（人从上往下读，最新在底部）。上滑加载靠
// `next_cursor` 作为 before 再请求一页。
//
// 为什么不复用 GET /api/sessions/:id：
//   - 那是**会话**粒度，一个会话里有多个 Worker（各自 agent_id 不同），混着读会把
//     别的 Worker 的话串到这个人名下；
//   - 会话会随重启被重建/丢失，而 Worker 的对话在 agent_messages 里是持久的。
func (h *TicketHandler) BotChatMessages(c *gin.Context) {
	if h.DB == nil && h.BotChat == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "对话存储未接线"})
		return
	}
	botID := strings.TrimSpace(c.Param("id"))
	if botID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 bot id"})
		return
	}
	var before int64
	if raw := strings.TrimSpace(c.Query("before")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "before 必须是非负整数（上一页返回的 next_cursor）"})
			return
		}
		before = n
	}
	limit := 50
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit 必须是正整数"})
			return
		}
		if n > 200 {
			n = 200
		}
		limit = n
	}

	fn := h.BotChat
	if fn == nil {
		fn = store.ListBotChatMessages
	}
	page, err := fn(c.Request.Context(), h.DB, store.BotChatQuery{
		Owner:    h.Owner,
		BotID:    botID,
		TicketID: strings.TrimSpace(c.Query("ticket")),
		Before:   before,
		Limit:    limit,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"bot_id":      botID,
		"messages":    page.Messages,
		"has_more":    page.HasMore,
		"next_cursor": page.NextCursor,
	})
}
