package server

// history_http_test.go — /api/history/turns 的契约测试（2026-12-06）。
// 用假 store 覆盖：参数夹紧、未接线 503、计数失败降级、关键词透传。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/gin-gonic/gin"
)

type fakeTurnStore struct {
	turns     []store.HistoryTurn
	total     int
	listErr   error
	countErr  error
	gotDays   int
	gotLimit  int
	gotKeywrd string
	// 按会话取底账事件（2026-12-07 新增）
	events      []store.SessionEventRecord
	eventsErr   error
	gotEventsID string
	// 会话历史视图（设计图 R，2026-12-21）
	sessions        []store.HistorySession
	sessionTotal    int
	sessionListErr  error
	sessionCountErr error
	gotSessionDays  int
	gotSessionLimit int
	gotSessionKey   string
}

func (f *fakeTurnStore) ListHistoryTurns(_ context.Context, days, limit int, keyword string) ([]store.HistoryTurn, error) {
	f.gotDays, f.gotLimit, f.gotKeywrd = days, limit, keyword
	return f.turns, f.listErr
}

func (f *fakeTurnStore) CountHistoryTurns(_ context.Context, days int) (int, error) {
	return f.total, f.countErr
}

func (f *fakeTurnStore) GetEvents(_ context.Context, sessionID string) ([]store.SessionEventRecord, error) {
	f.gotEventsID = sessionID
	return f.events, f.eventsErr
}

func (f *fakeTurnStore) ListHistorySessions(_ context.Context, days, limit int, keyword string) ([]store.HistorySession, error) {
	f.gotSessionDays, f.gotSessionLimit, f.gotSessionKey = days, limit, keyword
	return f.sessions, f.sessionListErr
}

func (f *fakeTurnStore) CountHistorySessions(_ context.Context, days int) (int, error) {
	return f.sessionTotal, f.sessionCountErr
}

func newHistoryRouter(st HistoryTurnStore) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	m := &SessionManager{historyStore: st}
	r.GET("/history/turns", m.HandleHistoryTurns)
	r.GET("/history/sessions", m.HandleHistorySessions)
	r.GET("/history/sessions/:id/events", m.HandleSessionEvents)
	return r
}

func getTurns(t *testing.T, r *gin.Engine, query string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/history/turns"+query, nil)
	r.ServeHTTP(w, req)
	return w
}

// 未接线（TUI 本地服务没有 PG）必须 503 而不是 500/panic：
// 前端据此显示"无历史账本"而不是报错弹窗。
func TestHistoryTurns_NotWired(t *testing.T) {
	w := getTurns(t, newHistoryRouter(nil), "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d body=%s", w.Code, w.Body.String())
	}
}

// 默认参数：days=30 / limit=200，且响应带 total。
func TestHistoryTurns_Defaults(t *testing.T) {
	st := &fakeTurnStore{turns: []store.HistoryTurn{{SessionID: "s1", EventSeq: 2, UserText: "hi"}}, total: 7}
	w := getTurns(t, newHistoryRouter(st), "")

	if w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", w.Code)
	}
	if st.gotDays != historyTurnsDefaultDays || st.gotLimit != historyTurnsDefaultLimit {
		t.Fatalf("defaults not applied: days=%d limit=%d", st.gotDays, st.gotLimit)
	}
	var body struct {
		Turns []store.HistoryTurn `json:"turns"`
		Total int                 `json:"total"`
		Days  int                 `json:"days"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v body=%s", err, w.Body.String())
	}
	if len(body.Turns) != 1 || body.Total != 7 || body.Days != historyTurnsDefaultDays {
		t.Fatalf("unexpected body: %+v", body)
	}
}

// 越界参数被夹紧（防止 days=99999999 让 interval 溢出、limit 打爆内存）。
func TestHistoryTurns_ClampsParams(t *testing.T) {
	st := &fakeTurnStore{}
	getTurns(t, newHistoryRouter(st), "?days=999999&limit=999999")
	if st.gotDays != historyTurnsMaxDays {
		t.Fatalf("days not clamped: %d", st.gotDays)
	}
	if st.gotLimit != historyTurnsMaxLimit {
		t.Fatalf("limit not clamped: %d", st.gotLimit)
	}
	// 非数字/负数回落默认值（不该 400——前端偶尔会传空串）
	getTurns(t, newHistoryRouter(st), "?days=abc&limit=-5")
	if st.gotDays != historyTurnsDefaultDays || st.gotLimit != historyTurnsDefaultLimit {
		t.Fatalf("invalid params not defaulted: days=%d limit=%d", st.gotDays, st.gotLimit)
	}
}

// 关键词原样透传给 store（过滤在 SQL 里做，handler 不该二次加工）。
func TestHistoryTurns_KeywordPassthrough(t *testing.T) {
	st := &fakeTurnStore{}
	getTurns(t, newHistoryRouter(st), "?q=%E9%99%90%E6%B5%81")
	if st.gotKeywrd != "限流" {
		t.Fatalf("keyword not passed: %q", st.gotKeywrd)
	}
}

// 计数失败降级：列表照常返回，total 退回 len(turns)，不 500。
// 理由：用户要的是列表，"共 N 轮"只是补充信息。
func TestHistoryTurns_CountErrorDegrades(t *testing.T) {
	st := &fakeTurnStore{
		turns:    []store.HistoryTurn{{SessionID: "a"}, {SessionID: "b"}},
		countErr: errors.New("boom"),
	}
	w := getTurns(t, newHistoryRouter(st), "")
	if w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", w.Code)
	}
	var body struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Total != 2 {
		t.Fatalf("total not degraded to len(turns): %d", body.Total)
	}
}

// 列表查询失败必须 500（不能把空列表当成功——用户会以为历史没了）。
func TestHistoryTurns_ListError(t *testing.T) {
	st := &fakeTurnStore{listErr: errors.New("db down")}
	w := getTurns(t, newHistoryRouter(st), "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("want 500, got %d", w.Code)
	}
}

// --- 会话历史视图（设计图 R，2026-12-21）------------------------------------

func TestHistorySessions_NotWired(t *testing.T) {
	r := newHistoryRouter(nil)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/history/sessions", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d", w.Code)
	}
}

func TestHistorySessions_OKAndDefaults(t *testing.T) {
	st := &fakeTurnStore{
		sessions:     []store.HistorySession{{SessionID: "s1", Goal: "目标", TaskCount: 2, Tokens: 1234}},
		sessionTotal: 9,
	}
	r := newHistoryRouter(st)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/history/sessions?q=abc&limit=999999", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	if st.gotSessionDays != historyTurnsDefaultDays || st.gotSessionLimit != historyTurnsMaxLimit || st.gotSessionKey != "abc" {
		t.Fatalf("params: days=%d limit=%d q=%q", st.gotSessionDays, st.gotSessionLimit, st.gotSessionKey)
	}
	var body struct {
		Sessions []store.HistorySession `json:"sessions"`
		Total    int                    `json:"total"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Sessions) != 1 || body.Total != 9 || body.Sessions[0].TaskCount != 2 {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestHistorySessions_CountErrorDegrades(t *testing.T) {
	st := &fakeTurnStore{
		sessions:        []store.HistorySession{{SessionID: "a"}, {SessionID: "b"}},
		sessionCountErr: errors.New("boom"),
	}
	r := newHistoryRouter(st)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/history/sessions", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", w.Code)
	}
	var body struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Total != 2 {
		t.Fatalf("total not degraded: %d", body.Total)
	}
}

// --- 会话底账事件（2026-12-07）--------------------------------------------

// 未接线 → 503（TUI 本地服务无 PG）。
func TestSessionEvents_NotWired(t *testing.T) {
	r := newHistoryRouter(nil)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/history/sessions/s1/events", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d", w.Code)
	}
}

// 正常路径：透传底账事件 + total，并把会话 id 传给存储层。
//
// 这条端点是"用户以为消息丢了"的根治手段：重启后内存会话只重建 3 条，
// 完整轨迹仍在本端点直读的底账表里。
func TestSessionEvents_OK(t *testing.T) {
	st := &fakeTurnStore{events: []store.SessionEventRecord{
		{Seq: 1, Type: "system"},
		{Seq: 2, Type: "user_message", Message: "看看最近的AI大事"},
		{Seq: 3, Type: "clarify"},
	}}
	r := newHistoryRouter(st)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/history/sessions/sess-x/events", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	if st.gotEventsID != "sess-x" {
		t.Fatalf("session id not passed through: %q", st.gotEventsID)
	}
	var body struct {
		SessionID string                     `json:"session_id"`
		Total     int                        `json:"total"`
		Events    []store.SessionEventRecord `json:"events"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.Total != 3 || len(body.Events) != 3 {
		t.Fatalf("want 3 events, got total=%d len=%d", body.Total, len(body.Events))
	}
	if body.Events[2].Type != "clarify" {
		t.Fatalf("事件顺序/内容不对: %+v", body.Events[2])
	}
}

// 存储层失败 → 500（不能静默返回空列表，否则页面显示"这一轮没有回执"）。
func TestSessionEvents_StoreError(t *testing.T) {
	st := &fakeTurnStore{eventsErr: errors.New("db down")}
	r := newHistoryRouter(st)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/history/sessions/s1/events", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("want 500, got %d", w.Code)
	}
}
