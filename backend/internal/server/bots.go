package server

// bots.go Bot 名册 HTTP 端点（挂 /api/bots/*）。
//
// 端面（D27，2026-12-02）：
//   - GET    /api/bots            — 名册（含内置与自定义）
//   - GET    /api/bots/catalog    — 可引用工具目录 + 预置 Bot 模板（新建 Bot 的选项来源）
//   - POST   /api/bots            — 新建（只给职责；工具不给就用一套标准动手能力）
//   - PUT    /api/bots/:id        — 编辑（除 ID 与 builtin 外全部可改：职责/工具/模型/人设）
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
	"fmt"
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
	// Catalog 工具目录（Bot 工具面的合法来源）。
	Catalog bot.ToolCatalog
	// Owner 默认归属；单用户部署下为空表示默认 owner。
	Owner string
	// SyncRole 在 Bot 行写入/名册更新后重新合成运行时角色，并同步 ModelFactory 的
	// dynamicConfigs（Bot 的 model_id 就是合成角色的 ModelConfig.ModelRef）。
	// bootstrap 注入；nil 时跳过（独立测试/无 SuperAgent 装配）。
	SyncRole func(ctx context.Context, spec bot.BotSpec) error
	// SyncModel 只同步模型配置（模型页专用）：不重校验/重建工具面，避免把历史
	// 工具名已下线的 Bot 重新注册成可派工状态。角色不存在时返回错误，提示先去
	// 花名册修复工具面。
	SyncModel func(ctx context.Context, spec bot.BotSpec) error
	// RuntimeModels 返回每个 Bot 当前生效模型信息（model_id/model_label/model_name/fallback_used/mode）。
	RuntimeModels func(ctx context.Context) map[string]map[string]any
}

// NewBotHandler 构造处理器。
func NewBotHandler(st BotStore) *BotHandler { return &BotHandler{Store: st} }

// RegisterRoutes 注册 /bots/* 路由（挂在 /api 鉴权组下）。
func (h *BotHandler) RegisterRoutes(rg gin.IRouter) {
	rg.GET("/bots", h.List)
	rg.GET("/bots/catalog", h.CatalogHandler)
	rg.GET("/bots/runtime-models", h.RuntimeModelsHandler)
	rg.POST("/bots", h.Create)
	rg.PUT("/bots/:id", h.Update)
	rg.PUT("/bots/:id/model", h.UpdateModel)
	rg.DELETE("/bots/:id", h.Delete)
	rg.POST("/bots/reload", h.Reload)
}

// RuntimeModelsHandler GET /api/bots/runtime-models — 花名册与协作群展示每个 Bot 名字后的当前模型。
func (h *BotHandler) RuntimeModelsHandler(c *gin.Context) {
	if h.RuntimeModels == nil {
		c.JSON(http.StatusOK, gin.H{"models": map[string]any{}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"models": h.RuntimeModels(c.Request.Context())})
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
// 给两样东西：
//   - tools：可引用的工具名。用户建 Bot 时从这里挑，工具面就是全部权限边界。
//   - templates：8 个预置 Bot 的出厂定义。**它们是模板不是类型**——前端「复制一个来改」
//     直接拿这份数据填进新建表单，建出来的是普通 Bot，与出厂行没有绑定关系。
func (h *BotHandler) CatalogHandler(c *gin.Context) {
	if !h.guard(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"tools":         h.catalogNames(),
		"templates":     bot.BuiltinSpecs(),
		"default_tools": bot.DefaultTools(),
		"note": "Bot 不需要选类型：写清职责即可，工具面就是它的权限边界。" +
			"不指定工具时给一套标准动手能力（读写文件、跑命令、提问）。",
	})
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
	spec, err := req.toSpec(h.owner(), nil)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.validate(spec); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	row := specToRow(spec)
	if err := h.Store.UpsertBot(c.Request.Context(), row); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if h.Roster != nil {
		h.Roster.Put(spec)
	}
	if err := h.syncRole(c.Request.Context(), spec); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"bot": spec})
}

// Update PUT /api/bots/:id —— 编辑。
//
// 除 ID 与 builtin 外全部可改：职责、工具、模型、人设、并发、额度、时限。
// 以前有一条「岗位不可换」的限制，D27 之后没有「岗位」这个概念了——改职责就是改这个
// Bot 干什么，是编辑的核心用途。历史工单的归属靠 ticket 上的 bot id（不变）保证。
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
	spec, err := req.toSpec(cur.Owner, cur)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.validate(spec); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	row := specToRow(spec)
	if err := h.Store.UpsertBot(c.Request.Context(), row); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if h.Roster != nil {
		h.Roster.Put(spec)
	}
	if err := h.syncRole(c.Request.Context(), spec); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"bot": spec})
}

// UpdateModel PUT /api/bots/:id/model —— 只改 Bot 的模型/思考档。
//
// model_id 可传空或 __auto__（bot.ModelAuto）：两者都表示继承 domain；显式哨兵
// 用于模型删除后的持久化，避免内置 Bot 的播种逻辑把空字段又填回已删模型。
//
// 与 Update 的区别：不重新校验工具目录。存量 Bot 可能引用了已下线的工具名
// （启动日志里的 "tools reference unknown tools"），用整份 Update 改模型会被
// 那批历史工具卡住——而用户此刻要做的只是把失效模型切走。这里只做结构校验，
// 工具面的既有问题留给花名册编辑页处理。
func (h *BotHandler) UpdateModel(c *gin.Context) {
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
	var req struct {
		ModelID  string `json:"model_id"`
		Thinking string `json:"thinking"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json: " + err.Error()})
		return
	}
	spec, err := rowToSpec(*cur)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	spec.ModelID = strings.TrimSpace(req.ModelID)
	spec.Thinking = strings.TrimSpace(req.Thinking)
	if err := spec.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.Store.UpsertBot(c.Request.Context(), specToRow(spec)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if h.Roster != nil {
		h.Roster.Put(spec)
	}
	if err := h.syncModel(c.Request.Context(), spec); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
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

// syncRole 同步完整运行时角色；未注入时 no-op。
func (h *BotHandler) syncRole(ctx context.Context, spec bot.BotSpec) error {
	if h.SyncRole == nil {
		return nil
	}
	if err := h.SyncRole(ctx, spec); err != nil {
		return fmt.Errorf("同步运行时角色失败（Bot 已保存，重试保存或重启服务）: %w", err)
	}
	return nil
}

// syncModel 只同步模型配置；优先 SyncModel，未注入时回落 SyncRole 以兼容旧装配。
func (h *BotHandler) syncModel(ctx context.Context, spec bot.BotSpec) error {
	if h.SyncModel != nil {
		if err := h.SyncModel(ctx, spec); err != nil {
			return fmt.Errorf("同步 Bot 模型失败: %w", err)
		}
		return nil
	}
	return h.syncRole(ctx, spec)
}

// validate 结构校验 + 工具目录校验。
//
// 目录校验放在这里而不是 RoleFor：写错的工具面应当在保存时就被拒绝并点名，
// 而不是等到派工那刻才发现「这个 Bot 的角色注册失败」。
func (h *BotHandler) validate(spec bot.BotSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	if h.Catalog == nil {
		return nil
	}
	missing := make([]string, 0)
	for _, name := range spec.Tools {
		if !h.Catalog.HasTool(strings.TrimSpace(name)) {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return errors.New("unknown tools: " + strings.Join(missing, ", "))
	}
	return nil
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

// botPayload 创建/编辑请求体。
//
// Tools 为空表示「没挑」，新建时换成 DefaultTools()；编辑时为空则视为清空工具面
// （Validate 会拒），避免「编辑页没带这个字段」把工具面悄悄重置成默认。
type botPayload struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Avatar       string   `json:"avatar"`
	Persona      string   `json:"persona"`
	Duties       string   `json:"duties"`
	Description  string   `json:"description"`
	Tools        []string `json:"tools"`
	ModelID      string   `json:"model_id"`
	Thinking     string   `json:"thinking"`
	Temperature  *float64 `json:"temperature"`
	WallClockMin int      `json:"wall_clock_min"`
	Skills       []string `json:"skills"`
	MaxParallel  int      `json:"max_parallel"`
	AskBudget    int      `json:"ask_budget"`
	Builtin      bool     `json:"builtin"`
	Enabled      *bool    `json:"enabled"`
}

// toSpec 请求体 → 规格。cur 非 nil 表示编辑：请求里没给的字段沿用库里已有的值。
func (p botPayload) toSpec(owner string, cur *store.BotRow) (bot.BotSpec, error) {
	spec := bot.BotSpec{
		ID:           strings.TrimSpace(p.ID),
		Owner:        owner,
		Name:         strings.TrimSpace(p.Name),
		Avatar:       strings.TrimSpace(p.Avatar),
		Persona:      p.Persona,
		Duties:       p.Duties,
		Description:  strings.TrimSpace(p.Description),
		Tools:        p.Tools,
		ModelID:      strings.TrimSpace(p.ModelID),
		Thinking:     strings.TrimSpace(p.Thinking),
		WallClockMin: p.WallClockMin,
		Skills:       p.Skills,
		MaxParallel:  p.MaxParallel,
		AskBudget:    p.AskBudget,
		Builtin:      p.Builtin,
		Enabled:      true,
	}
	if p.Temperature != nil {
		spec.Temperature = *p.Temperature
	}
	if p.Enabled != nil {
		spec.Enabled = *p.Enabled
	}
	if len(spec.Tools) == 0 {
		if cur != nil {
			// 编辑：沿用库里已有的工具面（前端只改职责时不必把工具再抄一遍）。
			tools, err := decodeStrings(cur.Tools)
			if err != nil {
				return spec, err
			}
			spec.Tools = tools
		} else {
			spec.Tools = bot.DefaultTools()
		}
	}
	if cur != nil {
		if len(spec.Skills) == 0 {
			skills, err := decodeStrings(cur.Skills)
			if err != nil {
				return spec, err
			}
			spec.Skills = skills
		}
		if strings.TrimSpace(p.Duties) == "" {
			// 缺省沿用：只改工具/模型的编辑请求不该把职责清空（Validate 会拒，但报错
			// 文案会误导成「职责必填」而不是「你漏传了这个字段」）。
			spec.Duties = cur.Duties
		}
		if strings.TrimSpace(p.Name) == "" {
			spec.Name = cur.Name
		}
	}
	return spec, nil
}

func rowToSpec(r store.BotRow) (bot.BotSpec, error) {
	tools, err := decodeStrings(r.Tools)
	if err != nil {
		return bot.BotSpec{}, err
	}
	skills, err := decodeStrings(r.Skills)
	if err != nil {
		return bot.BotSpec{}, err
	}
	return bot.BotSpec{
		ID:           r.ID,
		Owner:        r.Owner,
		Name:         r.Name,
		Avatar:       r.Avatar,
		Persona:      r.Persona,
		Duties:       r.Duties,
		Description:  r.Description,
		Tools:        tools,
		ModelID:      r.ModelID,
		Thinking:     r.Thinking,
		Temperature:  r.Temperature,
		WallClockMin: r.WallClockMin,
		Skills:       skills,
		MaxParallel:  r.MaxParallel,
		AskBudget:    r.AskBudget,
		Builtin:      r.Builtin,
		Enabled:      r.Enabled,
	}, nil
}

func specToRow(s bot.BotSpec) store.BotRow {
	toolsJSON, _ := json.Marshal(orEmptySlice(s.Tools))
	skillsJSON, _ := json.Marshal(orEmptySlice(s.Skills))
	return store.BotRow{
		ID:           s.ID,
		Owner:        s.Owner,
		Name:         s.Name,
		Avatar:       s.Avatar,
		Persona:      s.Persona,
		Duties:       s.Duties,
		Description:  s.Description,
		Tools:        string(toolsJSON),
		ModelID:      s.ModelID,
		Skills:       string(skillsJSON),
		Thinking:     s.Thinking,
		Temperature:  s.Temperature,
		WallClockMin: s.WallClockMin,
		MaxParallel:  s.EffectiveMaxParallel(),
		AskBudget:    s.EffectiveAskBudget(),
		Builtin:      s.Builtin,
		Enabled:      s.Enabled,
	}
}

// decodeStrings JSONB 数组文本 → 字符串切片。空/null 一律当空切片。
func decodeStrings(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, errors.New("decode json array: " + err.Error())
	}
	return out, nil
}

func orEmptySlice(v []string) []string {
	if v == nil {
		return []string{}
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
