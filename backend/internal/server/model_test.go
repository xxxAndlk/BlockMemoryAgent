package server

// model_test.go 覆盖模型动态切换 API：httptest 走与生产同构的路由注册，
// 验证 GET /api/models 目录（响应不含 api_key）+ POST /api/models/switch 切换
// + POST /api/models 新增条目（含非法输入 400）。
// ModelManager 由 ReactService 实现并通过类型断言注入，此处用最小桩模拟。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin" // Gin Web 框架（测试路由）

	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/model"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// modelManagerStub 最小 ModelManager 桩：记录切换/新增调用，返回固定目录。
type modelManagerStub struct {
	switched     []string
	switchErr    error
	added        []types.ModelEntry
	addErr       error
	updated      []types.ModelEntry
	applied      []string
	applyErr     error
	applyResults []model.RoleApplyResult
	models       []agent.ModelEntryView
	roles        []agent.RoleModelStatus
	tested       []string
	testResult   model.ModelTestResult
	fallbackRole string
	fallbackIDs  []string
	fallbackErr  error
	deleted      []string
	deleteErr    error
}

func (m *modelManagerStub) ListModels(ctx context.Context) (*agent.ModelCatalog, error) {
	return &agent.ModelCatalog{Models: m.models, Roles: m.roles}, nil
}

func (m *modelManagerStub) SwitchModel(ctx context.Context, roleID, modelID, thinking string) (types.AgentModelConfig, error) {
	if m.switchErr != nil {
		return types.AgentModelConfig{}, m.switchErr
	}
	m.switched = append(m.switched, roleID+"→"+modelID+"→"+thinking)
	return types.AgentModelConfig{Provider: "openai", Model: "glm-5.3-flash"}, nil
}

func (m *modelManagerStub) AddModelEntry(entry types.ModelEntry) error {
	if m.addErr != nil {
		return m.addErr
	}
	m.added = append(m.added, entry)
	return nil
}

func (m *modelManagerStub) DeleteModelEntry(id string) error {
	if m.deleteErr != nil {
		return m.deleteErr
	}
	m.deleted = append(m.deleted, id)
	return nil
}

func (m *modelManagerStub) UpdateModelEntry(entry types.ModelEntry) error {
	if m.addErr != nil {
		return m.addErr
	}
	m.updated = append(m.updated, entry)
	return nil
}

func (m *modelManagerStub) ApplyModelToAllRoles(ctx context.Context, modelID, thinking string) ([]model.RoleApplyResult, error) {
	if m.applyErr != nil {
		return nil, m.applyErr
	}
	m.applied = append(m.applied, modelID+"→"+thinking)
	return m.applyResults, nil
}

func (m *modelManagerStub) TestModel(ctx context.Context, modelID, roleID string) model.ModelTestResult {
	m.tested = append(m.tested, modelID+"@"+roleID)
	res := m.testResult
	res.ModelID, res.RoleID = modelID, roleID
	return res
}

func (m *modelManagerStub) SetRoleFallback(ctx context.Context, roleID string, fallback []string) error {
	if m.fallbackErr != nil {
		return m.fallbackErr
	}
	m.fallbackRole = roleID
	m.fallbackIDs = append([]string(nil), fallback...)
	return nil
}

func newModelTestRouter(h *APIHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(GinAuthMiddleware("", nil))
	r.GET("/api/models", h.ListModelsHandler)
	r.POST("/api/models/switch", h.SwitchModelHandler)
	r.POST("/api/models", h.AddModelHandler)
	r.PUT("/api/models/:id", h.UpdateModelHandler)
	r.DELETE("/api/models/:id", h.DeleteModelHandler)
	r.POST("/api/models/apply-all", h.ApplyModelToAllHandler)
	r.POST("/api/models/test", h.TestModelHandler)
	r.POST("/api/models/fallback", h.SetRoleFallbackHandler)
	return r
}

func postJSON(t *testing.T, r *gin.Engine, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// TestModelAPICatalogAndSwitch 验证目录 + 切换 + 非法输入。
func TestModelAPICatalogAndSwitch(t *testing.T) {
	mgr := &modelManagerStub{
		models: []agent.ModelEntryView{{ID: "glm-flash", Provider: "openai", Model: "glm-5.3-flash", BaseURL: "http://b"}},
		roles:  []agent.RoleModelStatus{{RoleID: "meta", Provider: "openai", Model: "meta-old", ModelID: "glm-flash", Bound: true}},
	}
	api := NewAPIHandler(nil)
	api.SetModelManager(mgr)
	r := newModelTestRouter(api)

	// 目录：结构与 api_key 不泄漏。
	rec := doJSON(t, r, http.MethodGet, "/api/models")
	if rec.Code != http.StatusOK {
		t.Fatalf("catalog: %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "api_key") {
		t.Fatalf("目录响应不得含 api_key: %s", body)
	}
	var catalog agent.ModelCatalog
	if err := json.Unmarshal(rec.Body.Bytes(), &catalog); err != nil {
		t.Fatalf("catalog json: %v", err)
	}
	if len(catalog.Models) != 1 || catalog.Models[0].ID != "glm-flash" || catalog.Models[0].BaseURL != "http://b" {
		t.Fatalf("models 错误: %+v", catalog.Models)
	}
	if len(catalog.Roles) != 1 || catalog.Roles[0].RoleID != "meta" || !catalog.Roles[0].Bound || catalog.Roles[0].ModelID != "glm-flash" {
		t.Fatalf("roles 错误: %+v", catalog.Roles)
	}

	// 切换（新 body：role/model_id/thinking）。
	rec = postJSON(t, r, "/api/models/switch", `{"role":"meta","model_id":"glm-flash","thinking":"low"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("switch: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Status  string `json:"status"`
		Role    string `json:"role"`
		ModelID string `json:"model_id"`
		Model   string `json:"model"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("switch json: %v", err)
	}
	if resp.Status != "ok" || resp.Role != "meta" || resp.ModelID != "glm-flash" || resp.Model != "glm-5.3-flash" {
		t.Fatalf("switch 结果错误: %+v", resp)
	}
	if len(mgr.switched) != 1 || mgr.switched[0] != "meta→glm-flash→low" {
		t.Fatalf("switched = %v", mgr.switched)
	}

	// 切换失败（如探测失败）→ 400。
	mgr.switchErr = &mockSwitchErr{}
	rec = postJSON(t, r, "/api/models/switch", `{"role":"meta","model_id":"glm-flash","thinking":"low"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("switch error 应 400，got %d", rec.Code)
	}
	mgr.switchErr = nil

	// 非法 body。
	rec = postJSON(t, r, "/api/models/switch", `not-json`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid body 应 400，got %d", rec.Code)
	}
	rec = postJSON(t, r, "/api/models/switch", `{"role":"","model_id":"x"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing role 应 400，got %d", rec.Code)
	}
	rec = postJSON(t, r, "/api/models/switch", `{"role":"meta"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing model_id 应 400，got %d", rec.Code)
	}
}

// TestModelAPIAddModel 验证新增条目：显式 id 直传、缺 provider/model 400、
// 上游错误透传 400。
func TestModelAPIAddModel(t *testing.T) {
	mgr := &modelManagerStub{}
	api := NewAPIHandler(nil)
	api.SetModelManager(mgr)
	r := newModelTestRouter(api)

	// 显式 id。
	rec := postJSON(t, r, "/api/models", `{"id":"kimi","provider":"anthropic","model":"kimi-k3","api_key":"sk-1","base_url":"http://b"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("add: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Status string `json:"status"`
		ID     string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("add json: %v", err)
	}
	if resp.Status != "ok" || resp.ID != "kimi" {
		t.Fatalf("add 结果错误: %+v", resp)
	}
	if len(mgr.added) != 1 || mgr.added[0].ID != "kimi" || mgr.added[0].APIKey != "sk-1" || mgr.added[0].Model != "kimi-k3" {
		t.Fatalf("added = %+v", mgr.added)
	}

	// 缺 provider / model → 400。
	rec = postJSON(t, r, "/api/models", `{"provider":"","model":"m"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing provider 应 400，got %d", rec.Code)
	}
	rec = postJSON(t, r, "/api/models", `{"provider":"openai"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing model 应 400，got %d", rec.Code)
	}
	// 坏 JSON。
	rec = postJSON(t, r, "/api/models", `{bad`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid body 应 400，got %d", rec.Code)
	}
	// 上游错误（如 id 冲突）→ 400。
	mgr.addErr = &mockSwitchErr{}
	rec = postJSON(t, r, "/api/models", `{"id":"kimi","provider":"openai","model":"m"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("add error 应 400，got %d", rec.Code)
	}
}

// mockSwitchErr 满足 error 的固定错误。
type mockSwitchErr struct{}

func (*mockSwitchErr) Error() string { return "probe failed" }

// TestModelAPIUpdateModel 验证编辑条目：id 走路径、thinking_levels 过滤非法值、
// 缺 provider/model 400、上游错误（如 id 不存在）透传 400。
func TestModelAPIUpdateModel(t *testing.T) {
	mgr := &modelManagerStub{}
	api := NewAPIHandler(nil)
	api.SetModelManager(mgr)
	r := newModelTestRouter(api)

	req := httptest.NewRequest(http.MethodPut, "/api/models/glm-flash",
		strings.NewReader(`{"provider":"openai-chat","model":"glm-5.3","base_url":"http://b2","thinking_levels":["off","high","bogus","off"],"description":"d"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body.String())
	}
	if len(mgr.updated) != 1 {
		t.Fatalf("updated = %+v", mgr.updated)
	}
	e := mgr.updated[0]
	if e.ID != "glm-flash" || e.Provider != "openai-chat" || e.Model != "glm-5.3" || e.BaseURL != "http://b2" || e.Description != "d" {
		t.Fatalf("update 字段错误: %+v", e)
	}
	// 非法档位被过滤、重复去重，保持声明顺序。
	if len(e.ThinkingLevels) != 2 || e.ThinkingLevels[0] != "off" || e.ThinkingLevels[1] != "high" {
		t.Fatalf("thinking_levels 过滤错误: %v", e.ThinkingLevels)
	}
	// api_key 留空原样传给工厂（保留旧值的语义在 ModelFactory.UpdateModel 内）。
	if e.APIKey != "" {
		t.Fatalf("api_key 应原样空传: %+v", e.APIKey)
	}

	// 缺 provider → 400。
	req = httptest.NewRequest(http.MethodPut, "/api/models/glm-flash", strings.NewReader(`{"model":"m"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing provider 应 400，got %d", rec.Code)
	}
	// 上游错误（id 不存在）→ 400。
	mgr.addErr = &mockSwitchErr{}
	req = httptest.NewRequest(http.MethodPut, "/api/models/none", strings.NewReader(`{"provider":"p","model":"m"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("update error 应 400，got %d", rec.Code)
	}
}

// TestModelAPIApplyAll 验证一键全局应用：正常返回逐角色结果、非法思考档 400、
// 缺 model_id 400、探测失败（上游错误）400。
func TestModelAPIApplyAll(t *testing.T) {
	mgr := &modelManagerStub{
		applyResults: []model.RoleApplyResult{
			{RoleID: "meta", Status: "ok"},
			{RoleID: "domain", Status: "ok"},
			{RoleID: "k3-only", Status: "skipped", Error: "不在该模型的可选角色白名单"},
		},
	}
	api := NewAPIHandler(nil)
	api.SetModelManager(mgr)
	r := newModelTestRouter(api)

	rec := postJSON(t, r, "/api/models/apply-all", `{"model_id":"glm-flash","thinking":"medium"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("apply-all: %d %s", rec.Code, rec.Body.String())
	}
	if len(mgr.applied) != 1 || mgr.applied[0] != "glm-flash→medium" {
		t.Fatalf("applied = %v", mgr.applied)
	}
	var resp struct {
		Status  string                  `json:"status"`
		Results []model.RoleApplyResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("apply-all json: %v", err)
	}
	if resp.Status != "ok" || len(resp.Results) != 3 || resp.Results[2].Status != "skipped" {
		t.Fatalf("apply-all 结果错误: %+v", resp)
	}

	// 非法思考档 → 400。
	rec = postJSON(t, r, "/api/models/apply-all", `{"model_id":"glm-flash","thinking":"extreme"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid thinking 应 400，got %d", rec.Code)
	}
	// 缺 model_id → 400。
	rec = postJSON(t, r, "/api/models/apply-all", `{"thinking":"low"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing model_id 应 400，got %d", rec.Code)
	}
	// 探测失败（fail-closed）→ 400。
	mgr.applyErr = &mockSwitchErr{}
	rec = postJSON(t, r, "/api/models/apply-all", `{"model_id":"glm-flash"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("apply-all error 应 400，got %d", rec.Code)
	}
}

// TestModelAPIWithoutManager 未注入能力时 503。
func TestModelAPIWithoutManager(t *testing.T) {
	api := NewAPIHandler(nil)
	r := newModelTestRouter(api)
	rec := doJSON(t, r, http.MethodGet, "/api/models")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("无 manager 应 503，got %d", rec.Code)
	}
	rec = postJSON(t, r, "/api/models/switch", `{"role":"meta","model_id":"p"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("无 manager switch 应 503，got %d", rec.Code)
	}
	rec = postJSON(t, r, "/api/models", `{"provider":"p","model":"m"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("无 manager add 应 503，got %d", rec.Code)
	}
}

// TestModelAPITestAndFallback 模型配置模块：测试连接返回分类结果（失败仍 200），
// 备胎保存透传 role/fallback，缺参数 400。
func TestModelAPITestAndFallback(t *testing.T) {
	mgr := &modelManagerStub{
		testResult: model.ModelTestResult{
			OK: false, Error: "InvalidSubscription", ErrorKind: model.ModelErrorSubscription, Hint: "换 Key",
		},
	}
	api := NewAPIHandler(nil)
	api.SetModelManager(mgr)
	r := newModelTestRouter(api)

	rec := postJSON(t, r, "/api/models/test", `{"model_id":"ark-glm","role":"domain"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("test: %d %s", rec.Code, rec.Body.String())
	}
	if len(mgr.tested) != 1 || mgr.tested[0] != "ark-glm@domain" {
		t.Fatalf("tested = %v", mgr.tested)
	}
	var testResp model.ModelTestResult
	if err := json.Unmarshal(rec.Body.Bytes(), &testResp); err != nil {
		t.Fatalf("test json: %v", err)
	}
	if testResp.OK || testResp.ErrorKind != model.ModelErrorSubscription || testResp.ModelID != "ark-glm" {
		t.Fatalf("test 结果错误: %+v", testResp)
	}

	rec = postJSON(t, r, "/api/models/fallback", `{"role":"meta","fallback":["a","b"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("fallback: %d %s", rec.Code, rec.Body.String())
	}
	if mgr.fallbackRole != "meta" || len(mgr.fallbackIDs) != 2 || mgr.fallbackIDs[1] != "b" {
		t.Fatalf("fallback 透传错误: %q %v", mgr.fallbackRole, mgr.fallbackIDs)
	}

	rec = postJSON(t, r, "/api/models/test", `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("缺 model_id 应 400, got %d", rec.Code)
	}
	rec = postJSON(t, r, "/api/models/fallback", `{"fallback":[]}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("缺 role 应 400, got %d", rec.Code)
	}
	mgr.fallbackErr = &mockSwitchErr{}
	rec = postJSON(t, r, "/api/models/fallback", `{"role":"meta","fallback":["a"]}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("fallback 上游错误应 400, got %d", rec.Code)
	}
}

// TestModelAPIDelete 验证删除成功与“仍被引用”的 409（带 used_by）。
func TestModelAPIDelete(t *testing.T) {
	mgr := &modelManagerStub{}
	api := NewAPIHandler(nil)
	api.SetModelManager(mgr)
	r := newModelTestRouter(api)

	rec := doJSON(t, r, http.MethodDelete, "/api/models/unused")
	if rec.Code != http.StatusOK || len(mgr.deleted) != 1 || mgr.deleted[0] != "unused" {
		t.Fatalf("delete unused: code=%d body=%s deleted=%v", rec.Code, rec.Body.String(), mgr.deleted)
	}

	mgr.deleteErr = &model.ModelInUseError{ID: "glm-flash", Users: []string{"Agent sess-1/leaf-1（实例覆盖）"}}
	rec = doJSON(t, r, http.MethodDelete, "/api/models/glm-flash")
	if rec.Code != http.StatusConflict {
		t.Fatalf("delete in use: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "used_by") || !strings.Contains(rec.Body.String(), "实例覆盖") {
		t.Fatalf("409 body missing used_by: %s", rec.Body.String())
	}

	mgr.deleteErr = model.ErrLastModel
	rec = doJSON(t, r, http.MethodDelete, "/api/models/only-model")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "最后一个模型") {
		t.Fatalf("delete last model: code=%d body=%s", rec.Code, rec.Body.String())
	}
}
