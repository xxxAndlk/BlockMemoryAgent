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

// ensure：按目录"确保有群"——总管直聊入口。
//
// 两个必须守住的语义：
//  1. 该目录已有群 → **复用**（reused=true），一个字段都不改。同目录每说一句话
//     就多一个群的话，工单与产物会被切散。
//  2. 没有 → 建群并全量拉启用中的 Bot。拉人失败不回滚群（记 member_errors）。
func TestEnsureGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	fs := newFakeGroupStore()
	h := &GroupHandler{
		Store: fs, Owner: "test-owner",
		DefaultWorkDir: dir, DefaultRouterBotID: "bot_router",
		EnabledBotIDs: func(context.Context) ([]string, error) { return []string{"bot_a", "bot_b"}, nil },
	}
	r := gin.New()
	h.RegisterRoutes(r)

	// 空体 → 用进程默认目录新建
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/groups/ensure", bytes.NewReader([]byte(`{}`))))
	if w.Code != http.StatusOK {
		t.Fatalf("ensure code=%d body=%s", w.Code, w.Body.String())
	}
	var first struct {
		Group  store.BotGroupRow `json:"group"`
		Reused bool              `json:"reused"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &first)
	if first.Reused {
		t.Error("首次应为新建（reused=false）")
	}
	if first.Group.WorkDir != dir {
		t.Errorf("应落在默认目录 %s，got %s", dir, first.Group.WorkDir)
	}
	if first.Group.Name != "未命名工作群" {
		t.Errorf("应落占位名（之后由模型按语义改名），got %q", first.Group.Name)
	}
	if first.Group.RouterBotID != "bot_router" {
		t.Errorf("应落默认总管 bot_router，got %q", first.Group.RouterBotID)
	}
	if got := fs.members[first.Group.ID]; len(got) != 2 {
		t.Errorf("应把启用中的 Bot 全量拉进群，got %v", got)
	}

	// 目录不存在 → 400（不自动 mkdir）
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/groups/ensure",
		bytes.NewReader([]byte(`{"work_dir":"`+filepath.ToSlash(filepath.Join(dir, "nope"))+`"}`))))
	if w.Code != http.StatusBadRequest {
		t.Errorf("目录不存在应 400，got %d（body=%s）", w.Code, w.Body.String())
	}
	if len(fs.groups) != 1 {
		t.Errorf("目录不存在时不该建群，现有 %d 个", len(fs.groups))
	}

	// 再调一次 → 复用同一个群，不新建
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/groups/ensure", bytes.NewReader([]byte(`{}`))))
	var second struct {
		Group  store.BotGroupRow `json:"group"`
		Reused bool              `json:"reused"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &second)
	if !second.Reused || second.Group.ID != first.Group.ID {
		t.Errorf("同目录应复用 %s，got %s reused=%v", first.Group.ID, second.Group.ID, second.Reused)
	}
	if len(fs.groups) != 1 {
		t.Errorf("同目录不该建第二个群，现有 %d 个", len(fs.groups))
	}
}

// 显式目录的 ensure：与默认目录互不干扰（两个目录各一个群）。
func TestEnsureGroupPerDirectory(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dirA, dirB := t.TempDir(), t.TempDir()
	fs := newFakeGroupStore()
	h := &GroupHandler{Store: fs, Owner: "test-owner", DefaultWorkDir: dirA}
	r := gin.New()
	h.RegisterRoutes(r)

	post := func(body string) string {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/groups/ensure", bytes.NewReader([]byte(body))))
		if w.Code != http.StatusOK {
			t.Fatalf("ensure code=%d body=%s", w.Code, w.Body.String())
		}
		var res struct {
			Group store.BotGroupRow `json:"group"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		return res.Group.ID
	}
	a := post(`{}`)
	b := post(`{"work_dir":"` + filepath.ToSlash(dirB) + `"}`)
	if a == b {
		t.Error("不同目录应各有一个群")
	}
	if len(fs.groups) != 2 {
		t.Errorf("应共 2 个群，got %d", len(fs.groups))
	}
}
