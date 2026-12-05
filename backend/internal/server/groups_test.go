// groups_test.go 群 HTTP 端点测试。
//
// 用假 store 覆盖 handler 的语义分支（不连库），真库行为由 store 包
// bot_groups_test.go 覆盖。两边的分工：
//   - store 测试：SQL 真的对（同目录多群、踢人不删行、owner 隔离）；
//   - handler 测试：**建群不做复用拦截**、**目录不存在就拒**、踢人语义等
//     HTTP 层判断（这些是用户明确拍板的产品语义，最容易被后来者"顺手优化"掉）。
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"errors"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/blockmemory/agent/backend/internal/store"
)

// fakeGroupStore 内存版 GroupStore。
type fakeGroupStore struct {
	groups  map[string]store.BotGroupRow
	members map[string][]string // groupID -> botID
	lastErr error
}

func newFakeGroupStore() *fakeGroupStore {
	return &fakeGroupStore{
		groups:  map[string]store.BotGroupRow{},
		members: map[string][]string{},
	}
}

func (f *fakeGroupStore) ListBotGroups(ctx context.Context, owner string, includeArchived bool) ([]store.BotGroupRow, error) {
	var out []store.BotGroupRow
	for _, g := range f.groups {
		if g.Owner != owner {
			continue
		}
		if g.Archived && !includeArchived {
			continue
		}
		out = append(out, g)
	}
	return out, nil
}

func (f *fakeGroupStore) ListBotGroupsByWorkDir(ctx context.Context, owner, workDir string) ([]store.BotGroupRow, error) {
	var out []store.BotGroupRow
	for _, g := range f.groups {
		if g.Owner == owner && g.WorkDir == workDir && !g.Archived {
			out = append(out, g)
		}
	}
	return out, nil
}

func (f *fakeGroupStore) GetBotGroup(ctx context.Context, owner, id string) (store.BotGroupRow, bool, error) {
	g, ok := f.groups[id]
	if !ok || g.Owner != owner {
		return store.BotGroupRow{}, false, nil
	}
	return g, true, nil
}

func (f *fakeGroupStore) InsertBotGroup(ctx context.Context, g store.BotGroupRow) error {
	f.groups[g.ID] = g
	return nil
}

func (f *fakeGroupStore) ArchiveBotGroup(ctx context.Context, owner, id string) error {
	g, ok := f.groups[id]
	if ok && g.Owner == owner {
		g.Archived = true
		f.groups[id] = g
	}
	return nil
}

func (f *fakeGroupStore) UpdateBotGroup(ctx context.Context, owner, id string, patch store.BotGroupPatch) error {
	g, ok := f.groups[id]
	if !ok || g.Owner != owner {
		return nil
	}
	if patch.Name != nil {
		g.Name = *patch.Name
	}
	if patch.WorkDir != nil {
		g.WorkDir = *patch.WorkDir
	}
	if patch.Description != nil {
		g.Description = *patch.Description
	}
	f.groups[id] = g
	return nil
}

func (f *fakeGroupStore) ListGroupMembers(ctx context.Context, groupID string) ([]store.BotGroupMemberRow, error) {
	var out []store.BotGroupMemberRow
	for _, b := range f.members[groupID] {
		out = append(out, store.BotGroupMemberRow{GroupID: groupID, BotID: b, MemberRole: "member"})
	}
	return out, nil
}

func (f *fakeGroupStore) AddGroupMember(ctx context.Context, groupID, botID, owner, role string) error {
	for _, b := range f.members[groupID] {
		if b == botID {
			return nil
		}
	}
	f.members[groupID] = append(f.members[groupID], botID)
	return nil
}

func (f *fakeGroupStore) RemoveGroupMember(ctx context.Context, groupID, botID string) error {
	var keep []string
	for _, b := range f.members[groupID] {
		if b != botID {
			keep = append(keep, b)
		}
	}
	f.members[groupID] = keep
	return nil
}

func (f *fakeGroupStore) SetGroupRouter(ctx context.Context, owner, groupID, botID string) error {
	g, ok := f.groups[groupID]
	if ok {
		g.RouterBotID = botID
		f.groups[groupID] = g
	}
	return nil
}

func newGroupTestServer(t *testing.T, fs *fakeGroupStore) (*gin.Engine, *GroupHandler) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &GroupHandler{Store: fs, Owner: "test-owner"}
	h.RegisterRoutes(r)
	return r, h
}

func groupDoJSON(t *testing.T, r *gin.Engine, method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("编码请求: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

// 建群不做"有则复用"拦截：同目录第二次建群照样成功，只在响应里附 existing 提示。
//
// 这是用户 2026-12-02 明确否掉"有则复用"的直接结果：同项目开"需求/修 bug/重构"
// 三个群完全合理，强制复用会让上下文互相污染。后来者容易"顺手加个去重"，
// 这个用例就是为了拦住那种优化。
func TestGroupCreate_SameWorkDirNotBlocked(t *testing.T) {
	fs := newFakeGroupStore()
	r, _ := newGroupTestServer(t, fs)

	dir := t.TempDir()

	w1, _ := groupDoJSON(t, r, http.MethodPost, "/groups", map[string]any{
		"name": "需求", "work_dir": dir,
	})
	if w1.Code != http.StatusOK {
		t.Fatalf("第一次建群 code=%d", w1.Code)
	}

	w2, out2 := groupDoJSON(t, r, http.MethodPost, "/groups", map[string]any{
		"name": "修 bug", "work_dir": dir,
	})
	if w2.Code != http.StatusOK {
		t.Fatalf("同目录第二次建群被拒（code=%d）——必须允许同目录多群", w2.Code)
	}
	if _, ok := out2["existing"]; !ok {
		t.Error("响应缺 existing 提示（应告诉用户该目录已有群，但不拦截）")
	}
	if len(fs.groups) != 2 {
		t.Errorf("建了 %d 个群，期望 2", len(fs.groups))
	}
}

// 目录不存在就拒：不自动 mkdir。
//
// 自动建目录极易建到错地方（一堆 `~/新项目1`），且 Router 零执行工具不该碰文件系统。
func TestGroupCreate_RejectsMissingWorkDir(t *testing.T) {
	fs := newFakeGroupStore()
	r, _ := newGroupTestServer(t, fs)

	missing := filepath.Join(t.TempDir(), "does-not-exist")
	w, out := groupDoJSON(t, r, http.MethodPost, "/groups", map[string]any{
		"name": "群", "work_dir": missing,
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("目录不存在却建群成功（code=%d）", w.Code)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Error("服务端擅自创建了目录——必须由人显式创建")
	}
	if _, ok := out["hint"]; !ok {
		t.Error("应给出提示说明为什么不建目录")
	}
	if len(fs.groups) != 0 {
		t.Errorf("建群失败却落库了 %d 个群", len(fs.groups))
	}
}

// 群名必填。
// 群名可留空（2026-12-04）：前端按群里第一句话让轻量模型取名，建群时只落占位名
// 「未命名工作群」；这里断言 200 且名字是占位名（不是 400 拒绝）。
func TestGroupCreate_EmptyNameFallsBackToPlaceholder(t *testing.T) {
	fs := newFakeGroupStore()
	r, _ := newGroupTestServer(t, fs)
	w, out := groupDoJSON(t, r, http.MethodPost, "/groups", map[string]any{"work_dir": t.TempDir()})
	if w.Code != http.StatusOK {
		t.Fatalf("空群名 code=%d，期望 200", w.Code)
	}
	g := out["group"].(map[string]any)
	if g["name"] != "未命名工作群" {
		t.Errorf("空群名落库 name=%v，期望占位名「未命名工作群」", g["name"])
	}
}

// 拉人/踢人：踢完成员列表里没有它。
func TestGroupMembers_AddThenRemove(t *testing.T) {
	fs := newFakeGroupStore()
	r, _ := newGroupTestServer(t, fs)
	dir := t.TempDir()

	_, out := groupDoJSON(t, r, http.MethodPost, "/groups", map[string]any{"name": "群", "work_dir": dir})
	g := out["group"].(map[string]any)
	gid := g["id"].(string)

	w, _ := groupDoJSON(t, r, http.MethodPost, "/groups/"+gid+"/members", map[string]any{"bot_id": "bot-code"})
	if w.Code != http.StatusOK {
		t.Fatalf("拉人 code=%d", w.Code)
	}
	if len(fs.members[gid]) != 1 {
		t.Fatalf("成员数 = %d，期望 1", len(fs.members[gid]))
	}

	w, _ = groupDoJSON(t, r, http.MethodDelete, "/groups/"+gid+"/members/bot-code", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("踢人 code=%d", w.Code)
	}
	if len(fs.members[gid]) != 0 {
		t.Errorf("踢完还有 %d 个成员", len(fs.members[gid]))
	}
}

// 拉不存在的 Bot 进群要拒（BotExists 接线时）。
func TestGroupMembers_RejectsUnknownBot(t *testing.T) {
	fs := newFakeGroupStore()
	r, h := newGroupTestServer(t, fs)
	h.BotExists = func(ctx context.Context, botID string) (bool, error) {
		return botID == "bot-known", nil
	}
	dir := t.TempDir()
	_, out := groupDoJSON(t, r, http.MethodPost, "/groups", map[string]any{"name": "群", "work_dir": dir})
	gid := out["group"].(map[string]any)["id"].(string)

	w, _ := groupDoJSON(t, r, http.MethodPost, "/groups/"+gid+"/members", map[string]any{"bot_id": "bot-ghost"})
	if w.Code == http.StatusOK {
		t.Error("拉不存在的 Bot 却成功了")
	}
	if len(fs.members[gid]) != 0 {
		t.Error("校验失败却写入了成员")
	}
}

// Store 未接线 → 503（与 bots 同口径）。
func TestGroup_NoStoreReturns503(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &GroupHandler{Owner: "x"}
	h.RegisterRoutes(r)
	w, _ := groupDoJSON(t, r, http.MethodGet, "/groups", nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("无 store 时 code=%d，期望 503", w.Code)
	}
}

// 建群时指定的工作目录会被规范化成绝对路径（调用方给相对路径也能用）。
func TestGroupCreate_NormalizesWorkDir(t *testing.T) {
	fs := newFakeGroupStore()
	r, _ := newGroupTestServer(t, fs)
	dir := t.TempDir()
	rel, err := filepath.Rel(".", dir)
	if err != nil {
		t.Skip("无法构造相对路径")
	}
	_, out := groupDoJSON(t, r, http.MethodPost, "/groups", map[string]any{"name": "群", "work_dir": rel})
	g := out["group"].(map[string]any)
	got := g["work_dir"].(string)
	if !filepath.IsAbs(got) {
		t.Errorf("work_dir = %q，期望绝对路径", got)
	}
}

// 重新取名端点：AutoNameFn 未接线时 503，接线后返回模型名并原样透出错误。
func TestGroupAutoName(t *testing.T) {
	fs := newFakeGroupStore()
	r, _ := newGroupTestServer(t, fs)
	dir := t.TempDir()
	_, out := groupDoJSON(t, r, http.MethodPost, "/groups", map[string]any{"name": "未命名工作群", "work_dir": dir})
	gid := out["group"].(map[string]any)["id"].(string)

	// 未接线 → 503（模型/存储不可用时不假装成功）
	w, _ := groupDoJSON(t, r, http.MethodPost, "/groups/"+gid+"/auto-name", map[string]any{})
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("未接线 code=%d，期望 503", w.Code)
	}

	_, h := newGroupTestServer(t, fs)
	rg := gin.New()
	h.AutoNameFn = func(ctx context.Context, groupID, seed string) (string, error) {
		if seed == "" {
			return "", errors.New("这个群还没有可据以取名的内容")
		}
		return "登录接口加限流工作群", nil
	}
	h.RegisterRoutes(rg)
	w, out = groupDoJSON(t, rg, http.MethodPost, "/groups/"+gid+"/auto-name", map[string]any{"context": "把登录接口加上限流"})
	if w.Code != http.StatusOK || out["name"] != "登录接口加限流工作群" {
		t.Errorf("取名失败 code=%d body=%v", w.Code, out)
	}
	w, out = groupDoJSON(t, rg, http.MethodPost, "/groups/"+gid+"/auto-name", map[string]any{})
	if w.Code != http.StatusBadRequest {
		t.Errorf("无种子 code=%d，期望 400（body=%v）", w.Code, out)
	}
}

// ensure 端点已于 S7 删除（2026-12-06）。
//
// 为什么删：它就是"群=项目边界 + 入口"那套架构的产物——按目录复用或新建群、
// 全量拉启用中的 Bot、"进来就能对总管说话"。新架构里路由是默认入口（不需要群），
// 群是多 Worker 协作时才用 create_group 拉的房间。
//
// 那套语义里**仍然有效**的部分已经搬走：
//   - "同目录复用、不每句话建一个群" → 不再需要（不再按目录建群）；
//   - "拉人失败不回滚群" → create_group 里保留（成员写失败回错误但群留着）；
//   - "目录不存在不自动 mkdir" → S1 的 worker 目录规则沿用（slug 校验 + MkdirAll 失败硬报错）。
//
// 测试随端点一起删而不是留 Skip：留着的 Skip 会让人以为"以后还会回来"。
// 端点删除本身由 TestNoEnsureEndpoint 锁住。
func TestNoEnsureEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &GroupHandler{Store: newFakeGroupStore(), Owner: "test-owner"}
	r := gin.New()
	h.RegisterRoutes(r)

	fs := newFakeGroupStore()
	h.Store = fs
	r = gin.New()
	h.RegisterRoutes(r)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/groups/ensure", bytes.NewReader([]byte(`{}`))))
	// 404 = 路径完全没注册；405 = 路径匹配上了 /groups/:id 但 POST 不在允许方法里
	// （gin 的行为，取决于同级还注册了哪些方法）。两种都说明**这个端点没了**。
	if w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
		t.Errorf("ensure 端点已删除，应 404/405，got %d（body=%s）", w.Code, w.Body.String())
	}
	// 更强的一条：它不该再有任何副作用（旧实现会建群 + 拉人）。
	if len(fs.groups) != 0 {
		t.Errorf("ensure 已删除，不该建出任何群，got %d", len(fs.groups))
	}
}
