// groups.go 群 HTTP 端点（挂 /api/groups/*）。
//
// 端面：
//   - GET    /api/groups                    — 列群（?include_archived=1 含归档）
//   - POST   /api/groups                    — 建群（自选工作目录与群名）
//   - POST   /api/groups/ensure             — 按目录"确保有群"（总管直聊入口用，见 Ensure）
//   - GET    /api/groups/:id                — 读群
//   - PUT    /api/groups/:id                — 改名/改描述/换工作目录
//   - DELETE /api/groups/:id                — 归档（软删除，群比会话长命）
//   - GET    /api/groups/:id/members        — 在线成员
//   - POST   /api/groups/:id/members        — 拉 Bot 进群
//   - DELETE /api/groups/:id/members/:bot   — 踢 Bot 出群（只标 left_at）
//   - POST   /api/groups/:id/router         — 指定群总管 Bot
//   - POST   /api/groups/:id/auto-name      — 让轻量模型按群里的需求重新取名（「××工作群」）
//
// **三条已定语义（2026-12-02 用户认可）在这里的落点**：
//  1. 建群不做"复用"拦截：同一 work_dir 允许多群，响应里附 existing 提示已有群；
//  2. 工作目录**必须是已存在目录**（不自动 mkdir）——自动建目录极易建到错地方；
//  3. 踢人不物理删、不影响该 Bot 已认领的工单。
//
// 全部端点走 AuthMiddleware（与 bots 同组）；Store 未接线时 503。

package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/blockmemory/agent/backend/internal/store"
)

// GroupStore 群持久化接口（*sql.DB 之上的一层，便于测试注入）。
type GroupStore interface {
	ListBotGroups(ctx context.Context, owner string, includeArchived bool) ([]store.BotGroupRow, error)
	ListBotGroupsByWorkDir(ctx context.Context, owner, workDir string) ([]store.BotGroupRow, error)
	GetBotGroup(ctx context.Context, owner, id string) (store.BotGroupRow, bool, error)
	InsertBotGroup(ctx context.Context, g store.BotGroupRow) error
	ArchiveBotGroup(ctx context.Context, owner, id string) error
	UpdateBotGroup(ctx context.Context, owner, id string, patch store.BotGroupPatch) error
	ListGroupMembers(ctx context.Context, groupID string) ([]store.BotGroupMemberRow, error)
	AddGroupMember(ctx context.Context, groupID, botID, owner, role string) error
	RemoveGroupMember(ctx context.Context, groupID, botID string) error
	SetGroupRouter(ctx context.Context, owner, groupID, botID string) error
}

// groupNamePlaceholder 建群留空时落的占位名（与 agent.groupNamePlaceholder 必须一致：
// 自动命名只覆盖它）。放在这里是因为建群与 ensure 都要落它。
const groupNamePlaceholder = "未命名工作群"

// GroupHandler 群端点处理器。
type GroupHandler struct {
	Store GroupStore
	Owner string
	// DefaultWorkDir 进程默认工作目录（bootstrap 注入）。Ensure 没传目录时用它——
	// 「进来就能对总管说话」不该先逼用户选目录。
	DefaultWorkDir string
	// DefaultRouterBotID 建群时落的总管（bootstrap 注入 bot_router）。仅用于展示与
	// 群信息面板的回显；会话顶层角色由 agent 的 SupervisorRole 决定，与这列无关。
	DefaultRouterBotID string
	// EnabledBotIDs 列启用中的 Bot（ensure 自动建群时全量拉进群）。nil = 不自动拉人
	// （测试路径 / 名册未接线）。
	EnabledBotIDs func(ctx context.Context) ([]string, error)
	// BotExists 校验 Bot 存在（拉人进群前），nil 时跳过校验（测试路径）。
	BotExists func(ctx context.Context, botID string) (bool, error)
	// AutoNameFn 让轻量模型按需求文本重新给群取名并落库（返回新名）。
	// nil 时端点 503（模型/存储未接线）；失败返回 error 由 handler 转 400。
	AutoNameFn func(ctx context.Context, groupID, seed string) (string, error)
}

// RegisterRoutes 注册 /groups/* 路由（挂在 /api 鉴权组下）。
func (h *GroupHandler) RegisterRoutes(rg gin.IRouter) {
	rg.GET("/groups", h.List)
	rg.POST("/groups", h.Create)
	rg.POST("/groups/ensure", h.Ensure)
	rg.GET("/groups/:id", h.Get)
	rg.PUT("/groups/:id", h.Update)
	rg.DELETE("/groups/:id", h.Delete)
	rg.GET("/groups/:id/members", h.ListMembers)
	rg.POST("/groups/:id/members", h.AddMember)
	rg.DELETE("/groups/:id/members/:bot_id", h.RemoveMember)
	rg.POST("/groups/:id/router", h.SetRouter)
	rg.POST("/groups/:id/auto-name", h.AutoName)
}

func (h *GroupHandler) guard(c *gin.Context) bool {
	if h.Store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "groups store disabled"})
		return false
	}
	return true
}

// List GET /api/groups —— 列群。
func (h *GroupHandler) List(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	includeArchived := c.Query("include_archived") == "1" || c.Query("include_archived") == "true"
	gs, err := h.Store.ListBotGroups(c.Request.Context(), h.Owner, includeArchived)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if gs == nil {
		gs = []store.BotGroupRow{}
	}
	c.JSON(http.StatusOK, gin.H{"groups": gs})
}

// createGroupReq 建群请求。
type createGroupReq struct {
	Name        string `json:"name"`
	WorkDir     string `json:"work_dir"`
	Description string `json:"description"`
	// Bots 建群时直接拉入的 Bot（可选）。
	Bots []string `json:"bots"`
	// RouterBotID 群总管（可选，默认 bot_router）。
	RouterBotID string `json:"router_bot_id"`
}

// Create POST /api/groups —— 建群。
//
// **不做"有则复用"**：同一 work_dir 允许多群（同项目开需求/修 bug/重构三个群是
// 完全合理的）。响应里的 existing 字段只是提示"这个目录已经有 N 个群了"，让人
// 自己决定要不要复用——把选择权交给人，而不是替人做主。
func (h *GroupHandler) Create(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	var req createGroupReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败: " + err.Error()})
		return
	}
	// 群名可以留空：前端按"群里的第一条消息"自动命名为「<那句>工作群」，这里先落一个占位名，
	// 免得列表出现无名群（用户也可以一直不改，占位名同样可读）。
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = groupNamePlaceholder
	}

	// 工作目录：显式给了就必须是已存在目录（**不自动 mkdir**）。
	var workDir string
	if wd := strings.TrimSpace(req.WorkDir); wd != "" {
		abs, err := filepath.Abs(wd)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "工作目录非法: " + err.Error()})
			return
		}
		st, err := os.Stat(abs)
		if err != nil || !st.IsDir() {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "工作目录不存在或不是目录: " + abs,
				"hint":  "请先创建该目录再建群（系统不会替你建目录，避免建到错地方）",
			})
			return
		}
		workDir = abs
	}

	// 提示已有群（不拦截）。
	var existing []store.BotGroupRow
	if workDir != "" {
		existing, _ = h.Store.ListBotGroupsByWorkDir(c.Request.Context(), h.Owner, workDir)
	}

	g := store.BotGroupRow{
		ID:          newGroupID(),
		Owner:       h.Owner,
		Name:        name,
		WorkDir:     workDir,
		Description: strings.TrimSpace(req.Description),
		RouterBotID: strings.TrimSpace(req.RouterBotID),
	}
	// 项目键：有 git 仓库就按仓库根，否则按目录本身（见 store.ProjectKeyForDir）。
	g.ProjectKey = store.ProjectKeyForDir(workDir)

	if err := h.Store.InsertBotGroup(c.Request.Context(), g); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 建群时拉人（失败不回滚群：群建好了，拉人失败可以重试）。
	var addErrs []string
	for _, bid := range req.Bots {
		bid = strings.TrimSpace(bid)
		if bid == "" {
			continue
		}
		if err := h.addMemberChecked(c.Request.Context(), g.ID, bid); err != nil {
			addErrs = append(addErrs, bid+": "+err.Error())
		}
	}

	resp := gin.H{"group": g}
	if len(existing) > 0 {
		resp["existing"] = existing
		resp["hint"] = "该工作目录下已有群，可以复用也可以继续新建（同目录多群是允许的）"
	}
	if len(addErrs) > 0 {
		resp["member_errors"] = addErrs
	}
	c.JSON(http.StatusOK, resp)
}

// Ensure POST /api/groups/ensure —— 按工作目录"确保有一个群"（总管直聊入口）。
//
// **这是总管直聊的入口**（2026-12-05 用户反馈）：以前要跟总管说话必须先走
// 群聊 → 建群（选目录、勾 Bot、选总管），入口太深。现在的口径是：
// 进来直接对总管说话，总管自己按目录"复用或新建"一个群——用户不需要知道群的存在。
//
// 语义：
//   - 请求体 `{"work_dir": "..."}` 可省略 → 用进程默认工作目录（DefaultWorkDir）。
//   - 该目录下已有未归档的群 → **复用**（返回 reused=true），不动它一个字段。
//   - 没有 → 建一个占位名的群，并**把启用中的 Bot 全量拉进来**（否则总管第一句话
//     就是"群里没人"）。拉人失败的 Bot 只记 member_errors，群照常建。
//
// 与 Create 的区别是"是否替用户做主"：Create 是用户显式建群（同名同目录也允许再建
// 一个，附 existing 提示）；Ensure 是程序替用户兜底，**必须复用**——否则每说一句话
// 就多一个群，工单与产物会被切散。
func (h *GroupHandler) Ensure(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	var req struct {
		WorkDir string `json:"work_dir"`
		Name    string `json:"name"`
	}
	_ = c.ShouldBindJSON(&req) // 允许空体（用默认目录）

	workDir := strings.TrimSpace(req.WorkDir)
	if workDir == "" {
		workDir = strings.TrimSpace(h.DefaultWorkDir)
	}
	if workDir == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "没有可用的工作目录",
			"hint":  "请求里带 work_dir，或在 config.yaml 配置 agent.default_workdir",
		})
		return
	}
	abs, err := filepath.Abs(workDir)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "工作目录非法: " + err.Error()})
		return
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "工作目录不存在或不是目录: " + abs,
			"hint":  "请先创建该目录（系统不会替你建目录，避免建到错地方）",
		})
		return
	}

	ctx := c.Request.Context()
	existing, err := h.Store.ListBotGroupsByWorkDir(ctx, h.Owner, abs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if len(existing) > 0 {
		// 同目录多群时取**最新**的（ORDER BY created_at DESC）——用户最近在用的那个。
		c.JSON(http.StatusOK, gin.H{"group": existing[0], "reused": true})
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = groupNamePlaceholder // 第一句话之后由轻量模型按语义改名（只覆盖占位名）
	}
	g := store.BotGroupRow{
		ID:          newGroupID(),
		Owner:       h.Owner,
		Name:        name,
		WorkDir:     abs,
		ProjectKey:  store.ProjectKeyForDir(abs),
		RouterBotID: h.DefaultRouterBotID,
	}
	if err := h.Store.InsertBotGroup(ctx, g); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var addErrs []string
	if h.EnabledBotIDs != nil {
		ids, err := h.EnabledBotIDs(ctx)
		if err != nil {
			addErrs = append(addErrs, "列 Bot 失败: "+err.Error())
		}
		for _, bid := range ids {
			if err := h.addMemberChecked(ctx, g.ID, bid); err != nil {
				addErrs = append(addErrs, bid+": "+err.Error())
			}
		}
	}
	resp := gin.H{"group": g, "reused": false}
	if len(addErrs) > 0 {
		resp["member_errors"] = addErrs
	}
	c.JSON(http.StatusOK, resp)
}

// Get GET /api/groups/:id —— 读群。
func (h *GroupHandler) Get(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	g, ok, err := h.Store.GetBotGroup(c.Request.Context(), h.Owner, c.Param("id"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "群不存在"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"group": g})
}

// updateGroupReq 改群请求（字段缺省=不改）。
type updateGroupReq struct {
	Name        *string `json:"name"`
	WorkDir     *string `json:"work_dir"`
	Description *string `json:"description"`
}

// Update PUT /api/groups/:id —— 改群。
func (h *GroupHandler) Update(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	var req updateGroupReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败: " + err.Error()})
		return
	}
	patch := store.BotGroupPatch{Name: req.Name, Description: req.Description}
	if req.WorkDir != nil {
		wd := strings.TrimSpace(*req.WorkDir)
		if wd != "" {
			abs, err := filepath.Abs(wd)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "工作目录非法: " + err.Error()})
				return
			}
			st, err := os.Stat(abs)
			if err != nil || !st.IsDir() {
				c.JSON(http.StatusBadRequest, gin.H{"error": "工作目录不存在或不是目录: " + abs})
				return
			}
			wd = abs
		}
		patch.WorkDir = &wd
		pk := store.ProjectKeyForDir(wd)
		patch.ProjectKey = &pk
	}
	if err := h.Store.UpdateBotGroup(c.Request.Context(), h.Owner, c.Param("id"), patch); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	g, _, _ := h.Store.GetBotGroup(c.Request.Context(), h.Owner, c.Param("id"))
	c.JSON(http.StatusOK, gin.H{"group": g})
}

// Delete DELETE /api/groups/:id —— 归档群。
func (h *GroupHandler) Delete(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	if err := h.Store.ArchiveBotGroup(c.Request.Context(), h.Owner, c.Param("id")); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"archived": c.Param("id")})
}

// ListMembers GET /api/groups/:id/members —— 在线成员。
// AutoName 让轻量模型读懂群里的需求后重新取名（用户点「重新取名」时调用）。
// 请求体可选 {context}：给了就用它当种子（前端可带首句 + 最近几条），
// 空则回落到本群最近一条会话的 goal。返回 {name}。
func (h *GroupHandler) AutoName(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	if h.AutoNameFn == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "自动命名未接线（模型或存储不可用）"})
		return
	}
	var req struct {
		Context string `json:"context"`
	}
	_ = c.ShouldBindJSON(&req) // 允许空体
	group, ok, err := h.Store.GetBotGroup(c.Request.Context(), h.Owner, c.Param("id"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读群失败: " + err.Error()})
		return
	}
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "群不存在"})
		return
	}
	name, err := h.AutoNameFn(c.Request.Context(), group.ID, strings.TrimSpace(req.Context))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"name": name})
}

func (h *GroupHandler) ListMembers(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	ms, err := h.Store.ListGroupMembers(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if ms == nil {
		ms = []store.BotGroupMemberRow{}
	}
	c.JSON(http.StatusOK, gin.H{"members": ms})
}

// AddMember POST /api/groups/:id/members —— 拉 Bot 进群。
func (h *GroupHandler) AddMember(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	var req struct {
		BotID string `json:"bot_id"`
		Role  string `json:"role"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败: " + err.Error()})
		return
	}
	if err := h.addMemberChecked(c.Request.Context(), c.Param("id"), strings.TrimSpace(req.BotID)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ms, _ := h.Store.ListGroupMembers(c.Request.Context(), c.Param("id"))
	c.JSON(http.StatusOK, gin.H{"members": ms})
}

// addMemberChecked 拉人前校验群与 Bot 都存在。
func (h *GroupHandler) addMemberChecked(ctx context.Context, groupID, botID string) error {
	if botID == "" {
		return errMemberBotRequired
	}
	if _, ok, err := h.Store.GetBotGroup(ctx, h.Owner, groupID); err != nil {
		return err
	} else if !ok {
		return errGroupNotFound
	}
	if h.BotExists != nil {
		ok, err := h.BotExists(ctx, botID)
		if err != nil {
			return err
		}
		if !ok {
			return errBotMissing
		}
	}
	return h.Store.AddGroupMember(ctx, groupID, botID, h.Owner, "member")
}

// RemoveMember DELETE /api/groups/:id/members/:bot_id —— 踢人。
//
// **踢人不影响该 Bot 已认领的工单**：那些工单继续跑完，结果照样回投群。
// 踢人只决定"以后还能不能派给它"（用户已定语义）。
func (h *GroupHandler) RemoveMember(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	if err := h.Store.RemoveGroupMember(c.Request.Context(), c.Param("id"), c.Param("bot_id")); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	ms, _ := h.Store.ListGroupMembers(c.Request.Context(), c.Param("id"))
	c.JSON(http.StatusOK, gin.H{"members": ms})
}

// SetRouter POST /api/groups/:id/router —— 指定群总管。
func (h *GroupHandler) SetRouter(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	var req struct {
		BotID string `json:"bot_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败: " + err.Error()})
		return
	}
	botID := strings.TrimSpace(req.BotID)
	if botID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bot_id 不能为空"})
		return
	}
	if h.BotExists != nil {
		ok, err := h.BotExists(c.Request.Context(), botID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Bot 不存在: " + botID})
			return
		}
	}
	if err := h.Store.SetGroupRouter(c.Request.Context(), h.Owner, c.Param("id"), botID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"router_bot_id": botID})
}

// newGroupID 生成群 ID（g- 前缀 + 12 位十六进制）。
func newGroupID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "g-fallback"
	}
	return "g-" + hex.EncodeToString(b[:])
}

// 群端点的错误（供 addMemberChecked 与测试断言）。
var (
	errGroupNotFound     = errors.New("群不存在")
	errMemberBotRequired = errors.New("bot_id 不能为空")
	errBotMissing        = errors.New("Bot 不存在")
)
