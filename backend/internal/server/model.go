package server

// 模型动态切换 API：GET /api/models（目录）+ POST /api/models/switch（切换）
// + POST /api/models（新增条目）+ PUT/DELETE /api/models/:id。逻辑全部委托 agent.ModelManager
// （ReactService → ModelFactory），本层只做 HTTP 编解码与超时控制；
// TUI 不走此端点（进程内直调同一接口）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/model"
	"github.com/blockmemory/agent/backend/pkg/types"
	"github.com/gin-gonic/gin"
)

// SetModelManager 注入模型管理能力（bootstrap 传 app.Agent，其具体实现实现了该接口）。
func (h *APIHandler) SetModelManager(mgr agent.ModelManager) {
	h.modelMgr = mgr
}

// modelTester / modelFallbackSetter 是 ModelManager 之外的可选能力：旧测试桩
// 不实现也不会被强接口变更打断；模型配置页在能力缺失时得到 501 而不是 500。
type modelTester interface {
	TestModel(ctx context.Context, modelID, roleID string) model.ModelTestResult
}

type modelFallbackSetter interface {
	SetRoleFallback(ctx context.Context, roleID string, fallback []string) error
}

// ListModelsHandler 处理 GET /api/models — 返回模型注册表清单 + 各角色当前模型状态。
// 响应为视图结构，不含 api_key。
func (h *APIHandler) ListModelsHandler(c *gin.Context) {
	if h.modelMgr == nil {
		c.String(http.StatusServiceUnavailable, "model manager not initialized")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	catalog, err := h.modelMgr.ListModels(ctx)
	if err != nil {
		c.String(http.StatusInternalServerError, "%s", err.Error())
		return
	}
	c.JSON(http.StatusOK, catalog)
}

// SwitchModelHandler 处理 POST /api/models/switch — body {role, model_id, thinking}。
// 切换含 60s 连通性探测（fail-closed），handler 超时给 70s 余量。
func (h *APIHandler) SwitchModelHandler(c *gin.Context) {
	if h.modelMgr == nil {
		c.String(http.StatusServiceUnavailable, "model manager not initialized")
		return
	}
	var req struct {
		Role     string `json:"role"`
		ModelID  string `json:"model_id"`
		Thinking string `json:"thinking"`
	}
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		c.String(http.StatusBadRequest, "invalid body: %s", err.Error())
		return
	}
	if req.Role == "" || req.ModelID == "" {
		c.String(http.StatusBadRequest, "role and model_id are required")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 70*time.Second)
	defer cancel()
	cfg, err := h.modelMgr.SwitchModel(ctx, req.Role, req.ModelID, req.Thinking)
	if err != nil {
		c.String(http.StatusBadRequest, "%s", err.Error())
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"status":   "ok",
		"role":     req.Role,
		"model_id": req.ModelID,
		"provider": cfg.Provider,
		"model":    cfg.Model,
	})
}

// AddModelHandler 处理 POST /api/models — 新增模型条目（落数据库 model_entries）。
// body {name?, provider, model, api_key, base_url, max_output_tokens?, description?,
// selectable_roles?, thinking_levels?}；id 缺省由 model 名 slug 化生成，冲突时追加 -2/-3 后缀。
func (h *APIHandler) AddModelHandler(c *gin.Context) {
	if h.modelMgr == nil {
		c.String(http.StatusServiceUnavailable, "model manager not initialized")
		return
	}
	var req struct {
		ID              string   `json:"id"`
		Name            string   `json:"name"`
		Provider        string   `json:"provider"`
		Model           string   `json:"model"`
		APIKey          string   `json:"api_key"`
		BaseURL         string   `json:"base_url"`
		ContextWindow   int      `json:"context_window"`
		MaxOutputTokens int      `json:"max_output_tokens"`
		Description     string   `json:"description"`
		SelectableRoles []string `json:"selectable_roles"`
		ThinkingLevels  []string `json:"thinking_levels"`
	}
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		c.String(http.StatusBadRequest, "invalid body: %s", err.Error())
		return
	}
	if req.Provider == "" || req.Model == "" {
		c.String(http.StatusBadRequest, "provider and model are required")
		return
	}
	id := req.ID
	if id == "" {
		id = h.slugModelID(h.modelMgr, req.Model)
	}
	entry := types.ModelEntry{
		ID:              id,
		Name:            req.Name,
		Provider:        req.Provider,
		Model:           req.Model,
		APIKey:          req.APIKey,
		BaseURL:         req.BaseURL,
		ContextWindow:   req.ContextWindow,
		MaxOutputTokens: req.MaxOutputTokens,
		Description:     req.Description,
		SelectableRoles: req.SelectableRoles,
		ThinkingLevels:  sanitizeThinkingLevels(req.ThinkingLevels),
	}
	if err := h.modelMgr.AddModelEntry(entry); err != nil {
		c.String(http.StatusBadRequest, "%s", err.Error())
		return
	}
	c.JSON(http.StatusOK, map[string]any{"status": "ok", "id": entry.ID})
}

// UpdateModelHandler 处理 PUT /api/models/{id} — 编辑既有模型条目。
// id 来自路径且不可变（role_bindings / model_ref 以此引用）；api_key 留空 = 保留旧值
// （视图层不下发密钥，空值落盘会把绑定该条目的角色全部打断；本通道不支持清空密钥）。
func (h *APIHandler) UpdateModelHandler(c *gin.Context) {
	if h.modelMgr == nil {
		c.String(http.StatusServiceUnavailable, "model manager not initialized")
		return
	}
	id := c.Param("id")
	if id == "" {
		c.String(http.StatusBadRequest, "model id is required")
		return
	}
	var req struct {
		Name            string   `json:"name"`
		Provider        string   `json:"provider"`
		Model           string   `json:"model"`
		APIKey          string   `json:"api_key"`
		BaseURL         string   `json:"base_url"`
		ContextWindow   int      `json:"context_window"`
		MaxOutputTokens int      `json:"max_output_tokens"`
		Description     string   `json:"description"`
		SelectableRoles []string `json:"selectable_roles"`
		ThinkingLevels  []string `json:"thinking_levels"`
	}
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		c.String(http.StatusBadRequest, "invalid body: %s", err.Error())
		return
	}
	if req.Provider == "" || req.Model == "" {
		c.String(http.StatusBadRequest, "provider and model are required")
		return
	}
	entry := types.ModelEntry{
		ID:              id,
		Name:            req.Name,
		Provider:        req.Provider,
		Model:           req.Model,
		APIKey:          req.APIKey,
		BaseURL:         req.BaseURL,
		ContextWindow:   req.ContextWindow,
		MaxOutputTokens: req.MaxOutputTokens,
		Description:     req.Description,
		SelectableRoles: req.SelectableRoles,
		ThinkingLevels:  sanitizeThinkingLevels(req.ThinkingLevels),
	}
	if err := h.modelMgr.UpdateModelEntry(entry); err != nil {
		c.String(http.StatusBadRequest, "%s", err.Error())
		return
	}
	c.JSON(http.StatusOK, map[string]any{"status": "ok", "id": entry.ID})
}

// DeleteModelHandler 处理 DELETE /api/models/{id} — 删除模型条目（2026-12-20）。
// 仅 Agent 实例覆盖仍是硬引用（409 + used_by）；角色主绑定自动重绑到备胎/另一条
// 模型，Bot 的 model_id 由 detachHook 清成“跟随 domain”，下一次派发重新取模型。
func (h *APIHandler) DeleteModelHandler(c *gin.Context) {
	if h.modelMgr == nil {
		c.String(http.StatusServiceUnavailable, "model manager not initialized")
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		c.String(http.StatusBadRequest, "model id is required")
		return
	}
	if err := h.modelMgr.DeleteModelEntry(id); err != nil {
		var inUse *model.ModelInUseError
		switch {
		case errors.As(err, &inUse):
			c.JSON(http.StatusConflict, gin.H{
				"message": err.Error(),
				"error":   err.Error(),
				"used_by": inUse.Users,
			})
		case errors.Is(err, model.ErrModelNotFound):
			c.JSON(http.StatusNotFound, gin.H{"message": err.Error(), "error": err.Error()})
		case errors.Is(err, model.ErrLastModel):
			c.JSON(http.StatusConflict, gin.H{"message": err.Error(), "error": err.Error()})
		default:
			c.String(http.StatusInternalServerError, "%s", err.Error())
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "id": id})
}

// ApplyModelToAllHandler 处理 POST /api/models/apply-all — 一键把全部可切换角色
// 绑定到同一模型（含思考档覆盖）。探测一次 fail-closed（失败全部保持原绑定）；
// 逐角色返回 ok/skipped/error，前端据实展示部分失败。
// 探测最长 60s，handler 超时给 90s 余量。
func (h *APIHandler) ApplyModelToAllHandler(c *gin.Context) {
	if h.modelMgr == nil {
		c.String(http.StatusServiceUnavailable, "model manager not initialized")
		return
	}
	var req struct {
		ModelID  string `json:"model_id"`
		Thinking string `json:"thinking"`
	}
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		c.String(http.StatusBadRequest, "invalid body: %s", err.Error())
		return
	}
	if req.ModelID == "" {
		c.String(http.StatusBadRequest, "model_id is required")
		return
	}
	thinking := tool.NormalizeThinking(req.Thinking)
	if !tool.ValidThinking(thinking) {
		c.String(http.StatusBadRequest, "invalid thinking: %s", req.Thinking)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	results, err := h.modelMgr.ApplyModelToAllRoles(ctx, req.ModelID, thinking)
	if err != nil {
		c.String(http.StatusBadRequest, "%s", err.Error())
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"status":   "ok",
		"model_id": req.ModelID,
		"thinking": thinking,
		"results":  results,
	})
}

// TestModelHandler 处理 POST /api/models/test — body {model_id, role?}。
// 失败（模型不可用）也返回 200 + ok=false + error_kind/hint，前端据此展示可行动提示；
// 只有缺参数/能力未接线才 4xx/503。
func (h *APIHandler) TestModelHandler(c *gin.Context) {
	if h.modelMgr == nil {
		c.String(http.StatusServiceUnavailable, "model manager not initialized")
		return
	}
	tester, ok := h.modelMgr.(modelTester)
	if !ok {
		c.String(http.StatusNotImplemented, "model tester not implemented")
		return
	}
	var req struct {
		ModelID string `json:"model_id"`
		Role    string `json:"role"`
	}
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		c.String(http.StatusBadRequest, "invalid body: %s", err.Error())
		return
	}
	if strings.TrimSpace(req.ModelID) == "" {
		c.String(http.StatusBadRequest, "model_id is required")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	c.JSON(http.StatusOK, tester.TestModel(ctx, strings.TrimSpace(req.ModelID), strings.TrimSpace(req.Role)))
}

// SetRoleFallbackHandler 处理 POST /api/models/fallback — body {role, fallback: []}。
// 只保存备胎链，不探测主模型（主模型已坏时仍可配置降级）；空数组 = 清空。
func (h *APIHandler) SetRoleFallbackHandler(c *gin.Context) {
	if h.modelMgr == nil {
		c.String(http.StatusServiceUnavailable, "model manager not initialized")
		return
	}
	setter, ok := h.modelMgr.(modelFallbackSetter)
	if !ok {
		c.String(http.StatusNotImplemented, "model fallback setter not implemented")
		return
	}
	var req struct {
		Role     string   `json:"role"`
		Fallback []string `json:"fallback"`
	}
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		c.String(http.StatusBadRequest, "invalid body: %s", err.Error())
		return
	}
	if strings.TrimSpace(req.Role) == "" {
		c.String(http.StatusBadRequest, "role is required")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	if err := setter.SetRoleFallback(ctx, strings.TrimSpace(req.Role), req.Fallback); err != nil {
		c.String(http.StatusBadRequest, "%s", err.Error())
		return
	}
	c.JSON(http.StatusOK, map[string]any{"status": "ok", "role": req.Role, "fallback": req.Fallback})
}

// sanitizeThinkingLevels 过滤非法思考档位（保持声明顺序、去重）；
// 全非法/空输入返回 nil（= 缺省默认四档，见 ModelEntry.ThinkingOptions）。
func sanitizeThinkingLevels(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, t := range in {
		t = tool.NormalizeThinking(t)
		if !types.ValidThinkingLevel(t) || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// slugModelID 由 model 名生成条目 ID（小写、非法字符转 -），冲突追加数字后缀。
// 可用清单来自目录接口（不含 api_key，足以判重）。
func (h *APIHandler) slugModelID(mgr agent.ModelManager, modelName string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(modelName)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = "model"
	}
	// 判重：拉目录；目录不可用则退回直接尝试（Add 会因重复报错）。
	taken := map[string]bool{}
	if catalog, err := mgr.ListModels(context.Background()); err == nil && catalog != nil {
		for _, m := range catalog.Models {
			taken[m.ID] = true
		}
	}
	if !taken[base] {
		return base
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-%d", base, i)
		if !taken[candidate] {
			return candidate
		}
	}
}
