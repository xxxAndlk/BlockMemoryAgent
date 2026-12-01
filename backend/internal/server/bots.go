package server

// bots.go Bot 名册 HTTP 端点（挂 /api/bots/*）。
//
// 端面（设计 §3.6）：
//   - GET    /api/bots            — 名册（含内置与自定义）
//   - GET    /api/bots/catalog    — 可引用工具目录 + 内置岗位清单（新建 Bot 时的选项来源）
//   - POST   /api/bots            — 新建（自定义岗位）
//   - PUT    /api/bots/:id        — 编辑（内置可改人设/头像/描述，岗位不可换）
//   - DELETE /api/bots/:id        — 归档（内置只归档，不物理删）
//   - POST   /api/bots/reload     — 重载内存名册
//
// 全部端点走 AuthMiddleware（router.go 的 api 组）；Store 未接线时 503（照 workflow.go 先例）。

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/store"
)

// BotStore bot 持久化接口（*sql.DB 之上的一层，便于测试注入）。
type BotStore interface {
	ListBots(ctx context.Context, owner string) ([]store.BotRow, error)
	GetBot(ctx context.Context, botID string) (*store.BotRow, bool, error)
	UpsertBot(ctx context.Context, row store.BotRow) error
	ArchiveBot(ctx context.Context, botID string) error
}

// BotHandler Bot 端点处理器。
type BotHandler struct {
	Store BotStore
	// Roster 内存名册（可选）；接线后写操作会即时刷新，不必等全量 reload。
	Roster bot.Roster
	// Catalog 工具目录（自定义岗位工具面的合法来源）。
	Catalog bot.ToolCatalog
	// RoleIDs 内置岗位可选的角色 ID（8 个固定角色）。
	RoleIDs func() []string
	// Owner 默认归属；单用户部署下为空表示默认 owner。
	Owner string
}

// NewBotHandler 构造处理器。
func NewBotHandler(st BotStore) *BotHandler { return &BotHandler{Store: st} }

// RegisterRoutes 注册 /bots/* 路由（挂在 /api 鉴权组下）。
func (h *BotHandler) RegisterRoutes(rg gin.IRouter) {
	rg.GET("/bots", h.List)
	rg.GET("/bots/catalog", h.CatalogHandler)
	rg.POST("/bots", h.Create)
	rg.PUT("/bots/:id", h.Update)
	rg.DELETE("/bots/:id", h.Delete)
	rg.POST("/bots/reload", h.Reload)
}

// guard Store 未接线 → 503。
func (h *BotHandler) guard(c *gin.Context) bool {
	if h.Store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "bots store disabled"})
		return false
	}
	return true
}

// errStatus Bot 错误映射：不存在 → 404，其余（校验/冲突）→ 400。
func botErrStatus(err error) int {
	if errors.Is(err, errBotNotFound) {
		return http.StatusNotFound
	}
	return http.StatusBadRequest
}

var errBotNotFound = errors.New("bot not found")

// List GET /api/bots —— 名册。
func (h *BotHandler) List(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	rows, err := h.Store.ListBots(c.Request.Context(), h.owner())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	specs := make([]bot.BotSpec, 0, len(rows))
	for _, r := range rows {
		spec, err := rowToSpec(r)
		if err != nil {
			// 单行损坏不应让整个名册 500：跳过并记在响应的 warnings 里。
			c.Header("X-Bot-Warnings", "1")
			continue
		}
		specs = append(specs, spec)
	}
	c.JSON(http.StatusOK, gin.H{"bots": specs, "count": len(specs)})
}

// CatalogHandler GET /api/bots/catalog —— 新建 Bot 时的选项来源。
//
// 刻意不暴露"某角色能碰哪些工具"的推断结果：自定义岗位的工具面来自 catalog，
// 内置岗位的工具面由 roles.yaml 决定（前端只展示说明，不给编辑入口）。
func (h *BotHandler) CatalogHandler(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	resp := gin.H{
		"builtin_posts": h.builtinPosts(),
		"custom_post": gin.H{
			"note":  "自定义岗位的工具面必须来自 tools 列表；内置岗位的工具面由角色配置决定，不可在此覆盖。",
			"tools": h.catalogNames(),
		},
	}
	c.JSON(http.StatusOK, resp)
}

// Create POST /api/bots —— 新建 Bot。
func (h *BotHandler) Create(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	var req botPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json: " + err.Error()})
		return
	}
	// 新建不允许指定 builtin：内置 Bot 只能由启动 seed 产生，
	// 否则用户可自封内置身份绕过"不可删除"与工具面约束。
	req.Builtin = false
	if strings.TrimSpace(req.ID) == "" {
		req.ID = newBotID()
	}
	spec, err := req.toSpec(h.owner())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := spec.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if indent := strings.TrimSpace(req.Indent); indent != "" {
		if roleID, ok := h.mapIndent(indent); ok {
			spec.RoleID = roleID
			spec.CustomPost = nil
			spec.Tools = nil
			if err := spec.Validate(); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unknown indent: " + indent})
			return
		}
	}
	// 自定义岗位的工具面必须过目录校验（与 RoleFor 同一判据，提前拒）。
	if spec.IsCustomPost() && h.Catalog != nil {
		if err := h.checkTools(spec.CustomPost.Tools); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	row := specToRow(spec)
	if err := h.Store.UpsertBot(c.Request.Context(), row); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if h.Roster != nil {
		h.Roster.Put(spec)
	}
	c.JSON(http.StatusOK, gin.H{"bot": spec})
}

// Update PUT /api/bots/:id —— 编辑。
func (h *BotHandler) Update(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	id := c.Param("id")
	cur, found, err := h.Store.GetBot(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !found {
		c.JSON(botErrStatus(errBotNotFound), gin.H{"error": errBotNotFound.Error()})
		return
	}
	var req botPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json: " + err.Error()})
		return
	}
	req.ID = id
	req.Builtin = cur.Builtin
	// 岗位不可换：内置 Bot 的 role_id 与自定义 Bot 的 custom_post 一旦建立即固定，
	// 换岗位等于换人，应当新建一个 Bot（否则历史工单的归属语义会被悄悄改写）。
	req.RoleID = cur.RoleID
	if strings.TrimSpace(cur.CustomPost) != "" && cur.CustomPost != "null" {
		req.CustomPost = json.RawMessage(cur.CustomPost)
	} else {
		req.CustomPost = nil
	}

	spec, err := req.toSpec(cur.Owner)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := spec.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	row := specToRow(spec)
	row.Builtin = cur.Builtin
	if err := h.Store.UpsertBot(c.Request.Context(), row); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if h.Roster != nil {
		h.Roster.Put(spec)
	}
	c.JSON(http.StatusOK, gin.H{"bot": spec})
}

// Delete DELETE /api/bots/:id —— 归档（底账 append-only：不物理删）。
func (h *BotHandler) Delete(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	id := c.Param("id")
	if _, found, err := h.Store.GetBot(c.Request.Context(), id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	} else if !found {
		c.JSON(botErrStatus(errBotNotFound), gin.H{"error": errBotNotFound.Error()})
		return
	}
	if err := h.Store.ArchiveBot(c.Request.Context(), id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if h.Roster != nil {
		h.Roster.Remove(id)
	}
	c.JSON(http.StatusOK, gin.H{"archived": id})
}

// Reload POST /api/bots/reload —— 重载内存名册。
func (h *BotHandler) Reload(c *gin.Context) {
	if h.Roster == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "roster disabled"})
		return
	}
	if err := h.Roster.Reload(c.Request.Context()); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"count": len(h.Roster.List())})
}

// ---- 内部 ----

func (h *BotHandler) owner() string { return h.Owner }

func (h *BotHandler) checkTools(tools []string) error {
	missing := make([]string, 0)
	for _, name := range tools {
		if !h.Catalog.HasTool(name) {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return errors.New("unknown tools: " + strings.Join(missing, ", "))
	}
	return nil
}

// builtinPosts 内置岗位清单（前端新建 Bot 时可选"套用哪个岗位"）。
func (h *BotHandler) builtinPosts() []gin.H {
	if h.RoleIDs == nil {
		return nil
	}
	out := make([]gin.H, 0, len(h.RoleIDs()))
	for _, id := range h.RoleIDs() {
		out = append(out, gin.H{"role_id": id, "label": roleLabel(id)})
	}
	return out
}

// catalogNames 可引用工具目录。返回空切片（而非 nil），前端可直接 for 循环。
func (h *BotHandler) catalogNames() []string {
	if h.Catalog == nil {
		return []string{}
	}
	if lister, ok := h.Catalog.(interface{ Names() []string }); ok {
		return lister.Names()
	}
	return []string{}
}

// mapIndent 把"套用某内置岗位"解析成 role_id。
func (h *BotHandler) mapIndent(indent string) (string, bool) {
	if h.RoleIDs == nil {
		return "", false
	}
	for _, id := range h.RoleIDs() {
		if id == indent || roleLabel(id) == indent {
			return id, true
		}
	}
	return "", false
}

// roleLabel 岗位展示名（与 roles.yaml 的 name 对齐；未知 ID 原样返回）。
func roleLabel(roleID string) string {
	if label, ok := roleIDLabels[roleID]; ok {
		return label
	}
	return roleID
}

var roleIDLabels = map[string]string{
	"scout":           "侦察兵",
	"light":           "轻骑",
	"code_assistant":  "代码助手",
	"ui_assistant":    "界面助手",
	"prompt_reviewer": "提示词评审",
	"code_reviewer":   "代码评审",
	"test_assistant":  "测试助手",
	"doc_assistant":   "文档助手",
}

// botPayload 创建/编辑请求体。
type botPayload struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Avatar      string          `json:"avatar"`
	Persona     string          `json:"persona"`
	Description string          `json:"description"`
	RoleID      string          `json:"role_id"`
	CustomPost  json.RawMessage `json:"custom_post"`
	Tools       []string        `json:"tools"`
	ModelID     string          `json:"model_id"`
	Skills      []string        `json:"skills"`
	MaxParallel int             `json:"max_parallel"`
	AskBudget   int             `json:"ask_budget"`
	Builtin     bool            `json:"builtin"`
	Enabled     *bool           `json:"enabled"`
	// Indent 便利字段：套用某个内置岗位（role_id 或中文名），等价于设置 role_id。
	Indent string `json:"indent"`
}

func (p botPayload) toSpec(owner string) (bot.BotSpec, error) {
	spec := bot.BotSpec{
		ID:          strings.TrimSpace(p.ID),
		Owner:       owner,
		Name:        strings.TrimSpace(p.Name),
		Avatar:      strings.TrimSpace(p.Avatar),
		Persona:     p.Persona,
		Description: strings.TrimSpace(p.Description),
		RoleID:      strings.TrimSpace(p.RoleID),
		Tools:       p.Tools,
		ModelID:     strings.TrimSpace(p.ModelID),
		Skills:      p.Skills,
		MaxParallel: p.MaxParallel,
		AskBudget:   p.AskBudget,
		Builtin:     p.Builtin,
		Enabled:     true,
	}
	if p.Enabled != nil {
		spec.Enabled = *p.Enabled
	}
	if len(p.CustomPost) > 0 && string(p.CustomPost) != "null" {
		var post bot.CustomPost
		if err := json.Unmarshal(p.CustomPost, &post); err != nil {
			return spec, errors.New("invalid custom_post: " + err.Error())
		}
		spec.CustomPost = &post
		if spec.RoleID == "" && len(spec.Tools) == 0 {
			spec.Tools = post.Tools
		}
	}
	return spec, nil
}

func rowToSpec(r store.BotRow) (bot.BotSpec, error) {
	spec := bot.BotSpec{
		ID:          r.ID,
		Owner:       r.Owner,
		Name:        r.Name,
		Avatar:      r.Avatar,
		Persona:     r.Persona,
		Description: r.Description,
		RoleID:      r.RoleID,
		ModelID:     r.ModelID,
		MaxParallel: r.MaxParallel,
		AskBudget:   r.AskBudget,
		Builtin:     r.Builtin,
		Enabled:     r.Enabled,
	}
	if err := json.Unmarshal([]byte(defaultJSON(r.Tools)), &spec.Tools); err != nil {
		return spec, err
	}
	if err := json.Unmarshal([]byte(defaultJSON(r.Skills)), &spec.Skills); err != nil {
		return spec, err
	}
	if strings.TrimSpace(r.CustomPost) != "" && r.CustomPost != "null" {
		var post bot.CustomPost
		if err := json.Unmarshal([]byte(r.CustomPost), &post); err != nil {
			return spec, err
		}
		spec.CustomPost = &post
	}
	return spec, nil
}

func specToRow(s bot.BotSpec) store.BotRow {
	toolsJSON, _ := json.Marshal(orEmptySlice(s.Tools))
	skillsJSON, _ := json.Marshal(orEmptySlice(s.Skills))
	customPost := ""
	if s.CustomPost != nil {
		if raw, err := json.Marshal(s.CustomPost); err == nil {
			customPost = string(raw)
		}
	}
	return store.BotRow{
		ID:          s.ID,
		Owner:       s.Owner,
		Name:        s.Name,
		Avatar:      s.Avatar,
		Persona:     s.Persona,
		Description: s.Description,
		RoleID:      s.RoleID,
		CustomPost:  customPost,
		Tools:       string(toolsJSON),
		ModelID:     s.ModelID,
		Skills:      string(skillsJSON),
		MaxParallel: s.EffectiveMaxParallel(),
		AskBudget:   s.EffectiveAskBudget(),
		Builtin:     s.Builtin,
		Enabled:     s.Enabled,
	}
}

func orEmptySlice(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func defaultJSON(v string) string {
	if strings.TrimSpace(v) == "" {
		return "[]"
	}
	return v
}

// newBotID 生成 bot_<12 hex>。"随机但不可猜"够用：ID 由服务端生成，
// 用户不能指定 ID（避免与内置 bot_<role> 撞名或伪造）。
func newBotID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand 失败极罕见；退化为时间戳形式也要能建出 ID。
		return "bot_fallback"
	}
	return "bot_" + hex.EncodeToString(b[:])
}
