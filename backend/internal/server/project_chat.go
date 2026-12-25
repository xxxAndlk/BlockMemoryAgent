package server

// project_chat.go 项目群自治模式 HTTP 端点（2026-12-26）。
//
// 挂在 /api 鉴权组下（与 /groups 同一前缀风格，路径用 /project-groups 避免与群管理冲突）：
//   - GET  /api/project-groups/session/:sid — 读某会话关联的项目群档案、成员、群消息、未确认问题与工单
//   - GET  /api/project-groups/:gid/messages — 拉某群最近 N 条消息（支持 after_id 增量）
//   - POST /api/project-groups/:gid/messages — 用户直接在项目群里发言（@ 规则与 Bot 发言完全一致）
//   - POST /api/project-groups/questions/:qid/resolve — 用户直接确认某个未确认问题并恢复暂停工单

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/superagent"
)

// ProjectChatSpeaker 由 bootstrap 项目群运行时实现。
type ProjectChatSpeaker interface {
	Speak(ctx context.Context, in superagent.GroupSpeakInput) (*store.ProjectChatMessageRow, error)
	ResolveQuestion(ctx context.Context, questionID, resolution string) error
	MembersOf(ctx context.Context, groupID string) ([]superagent.BotMemberInfo, error)
}

// ProjectChatAPI 项目群 HTTP 处理器。
type ProjectChatAPI struct {
	DB      *sql.DB
	Owner   string
	Speaker ProjectChatSpeaker
}

// RegisterProjectChatRoutes 注册 /project-groups/* 路由。
func (api *ProjectChatAPI) RegisterProjectChatRoutes(rg gin.IRouter) {
	if api == nil || api.DB == nil {
		return
	}
	rg.GET("/project-groups/session/:sid", api.BySession)
	rg.GET("/project-groups/:gid/messages", api.ListMessages)
	rg.POST("/project-groups/:gid/messages", api.PostMessage)
	rg.POST("/project-groups/questions/:qid/resolve", api.ResolveQuestion)
}

func (api *ProjectChatAPI) BySession(c *gin.Context) {
	sid := strings.TrimSpace(c.Param("sid"))
	rooms, err := store.ListProjectChatRoomsBySession(c.Request.Context(), api.DB, sid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if len(rooms) == 0 {
		c.JSON(http.StatusOK, gin.H{"room": nil, "messages": []any{}, "members": []any{}, "questions": []any{}, "tickets": []any{}})
		return
	}
	r := rooms[0]
	msgs, _ := store.ListProjectChatMessages(c.Request.Context(), api.DB, r.GroupID, 0, 0, 200)
	qs, _ := store.ListProjectOpenQuestions(c.Request.Context(), api.DB, r.GroupID, false, 30)
	tks, _ := store.ListTickets(c.Request.Context(), api.DB, store.ListTicketsFilter{GroupID: r.GroupID, Limit: 100})
	var members any = []superagent.BotMemberInfo{}
	if api.Speaker != nil {
		if ms, err := api.Speaker.MembersOf(c.Request.Context(), r.GroupID); err == nil {
			members = ms
		}
	}
	var g *store.BotGroupRow
	if grow, ok, err := store.GetBotGroup(c.Request.Context(), api.DB, api.Owner, r.GroupID); err == nil && ok {
		g = &grow
	}
	c.JSON(http.StatusOK, gin.H{
		"room": r, "group": g, "messages": msgs, "members": members,
		"questions": qs, "tickets": tks,
	})
}

func (api *ProjectChatAPI) ListMessages(c *gin.Context) {
	gid := strings.TrimSpace(c.Param("gid"))
	after, _ := strconv.ParseInt(c.Query("after_id"), 10, 64)
	msgs, err := store.ListProjectChatMessages(c.Request.Context(), api.DB, gid, after, 0, 200)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"messages": msgs})
}

func (api *ProjectChatAPI) PostMessage(c *gin.Context) {
	gid := strings.TrimSpace(c.Param("gid"))
	if api.Speaker == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "项目群运行时尚未就绪"})
		return
	}
	var req struct {
		Content    string   `json:"content"`
		Mentions   []string `json:"mentions"`
		MentionAll bool     `json:"mention_all"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Content) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "content 不能为空"})
		return
	}
	m, err := api.SpeakInRoom(c.Request.Context(), gid, req.Content, req.Mentions, req.MentionAll)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": m})
}

// SpeakInRoom 供 HTTP 层以用户身份发言。
func (api *ProjectChatAPI) SpeakInRoom(ctx context.Context, gid, content string, mentions []string, mentionAll bool) (*store.ProjectChatMessageRow, error) {
	return api.Speaker.Speak(ctx, superagent.GroupSpeakInput{
		GroupID: gid, SenderBotID: "", SenderName: "用户（我）", SenderRole: "user",
		Text: content, Mentions: mentions, MentionAll: mentionAll, Kind: "text",
	})
}

func (api *ProjectChatAPI) ResolveQuestion(c *gin.Context) {
	qid := strings.TrimSpace(c.Param("qid"))
	var req struct {
		Resolution string `json:"resolution"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Resolution) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "resolution 不能为空"})
		return
	}
	if api.Speaker == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "项目群运行时尚未就绪"})
		return
	}
	if err := api.Speaker.ResolveQuestion(c.Request.Context(), qid, req.Resolution); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
