// tickets_test.go 工单只读端点测试。
//
// 不连库：handler 的查询函数可注入，这里只覆盖 HTTP 层语义——
// 参数解析（group/status 多值/limit 截断）、404 映射、事件流/attempt 的降级返回。
// SQL 真伪由 store 包的 tickets 测试覆盖。
package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/blockmemory/agent/backend/internal/store"
)

// fakeTicketStore 记录最后一次筛选条件，返回固定行。
type fakeTicketStore struct {
	gotFilter  store.ListTicketsFilter
	rows       []store.TicketRow
	events     []store.TicketEventRow
	attempts   []store.TicketAttemptRow
	eventsErr  error
	attemptsEr error
	getErr     error
	called     bool
}

func (f *fakeTicketStore) list(ctx context.Context, db *sql.DB, filter store.ListTicketsFilter) ([]store.TicketRow, error) {
	f.called = true
	f.gotFilter = filter
	return f.rows, nil
}

func (f *fakeTicketStore) get(ctx context.Context, db *sql.DB, id string) (*store.TicketRow, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return &store.TicketRow{ID: id, Title: "t"}, nil
}

func (f *fakeTicketStore) eventsFn(ctx context.Context, db *sql.DB, id string, afterSeq int64, limit int) ([]store.TicketEventRow, error) {
	return f.events, f.eventsErr
}

func (f *fakeTicketStore) attemptsFn(ctx context.Context, db *sql.DB, id string) ([]store.TicketAttemptRow, error) {
	return f.attempts, f.attemptsEr
}

func newTicketRouter(f *fakeTicketStore) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &TicketHandler{
		DB:           &sql.DB{}, // 非 nil 即视为已接线；查询函数全部注入，不会真用
		Owner:        "u1",
		ListTickets:  f.list,
		GetTicket:    f.get,
		ListEvents:   f.eventsFn,
		ListAttempts: f.attemptsFn,
	}
	h.RegisterRoutes(r.Group("/api"))
	return r
}

func TestTicketListParsesFilters(t *testing.T) {
	f := &fakeTicketStore{rows: []store.TicketRow{{ID: "t1"}}}
	r := newTicketRouter(f)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet,
		"/api/tickets?group=g1&bot=bot_a&session=s1&status=pending_acceptance,running&limit=9999&waiting_on=human", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !f.called {
		t.Fatal("list 未被调用")
	}
	got := f.gotFilter
	if got.Owner != "u1" || got.GroupID != "g1" || got.BotID != "bot_a" || got.SessionID != "s1" || got.WaitingOn != "human" {
		t.Fatalf("筛选字段解析错误: %+v", got)
	}
	if len(got.Statuses) != 2 || got.Statuses[0] != "pending_acceptance" || got.Statuses[1] != "running" {
		t.Fatalf("status 多值解析错误: %v", got.Statuses)
	}
	// limit 超过 200 被截断（防止一次拉全库把页面拖死）。
	if got.Limit != 200 {
		t.Fatalf("limit 应截断到 200，实际 %d", got.Limit)
	}

	var resp struct {
		Tickets []store.TicketRow `json:"tickets"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应解析失败: %v", err)
	}
	if len(resp.Tickets) != 1 || resp.Tickets[0].ID != "t1" {
		t.Fatalf("响应工单错误: %+v", resp.Tickets)
	}
}

func TestTicketListEmptyReturnsArray(t *testing.T) {
	f := &fakeTicketStore{}
	r := newTicketRouter(f)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tickets", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	// 前端 v-for 遇到 null 会报错；空列表必须序列化成 []，不能是 null。
	var resp map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应解析失败: %v", err)
	}
	if string(resp["tickets"]) != "[]" {
		t.Fatalf("空列表应为 []，实际 %s", resp["tickets"])
	}
}

func TestTicketGetNotFound(t *testing.T) {
	f := &fakeTicketStore{getErr: store.ErrTicketNotFound}
	r := newTicketRouter(f)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tickets/t404", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("不存在工单应 404，实际 %d", w.Code)
	}
}

func TestTicketGetDegradesHistoryErrors(t *testing.T) {
	f := &fakeTicketStore{
		getErr:     nil,
		eventsErr:  context.DeadlineExceeded,
		attemptsEr: context.Canceled,
	}
	r := newTicketRouter(f)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tickets/t1?after_seq=7", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("历史读取失败不应阻断详情，实际 %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Ticket        store.TicketRow          `json:"ticket"`
		Events        []store.TicketEventRow   `json:"events"`
		Attempts      []store.TicketAttemptRow `json:"attempts"`
		EventsError   string                   `json:"events_error"`
		AttemptsError string                   `json:"attempts_error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应解析失败: %v", err)
	}
	if resp.Ticket.ID != "t1" {
		t.Fatalf("主体工单应在响应里: %+v", resp.Ticket)
	}
	if resp.EventsError == "" || resp.AttemptsError == "" {
		t.Fatalf("降级原因应透出: %+v", resp)
	}
	if string(mustRaw(t, w.Body.Bytes(), "events")) != "[]" {
		t.Fatalf("事件读取失败时 events 应为 []")
	}
}

func mustRaw(t *testing.T, body []byte, key string) json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("响应解析失败: %v", err)
	}
	return m[key]
}

// 命令端点：HTTP 只翻译成控制命令，不改库。未接线 503；非白名单命令 400；
// 业务拒绝（状态机不认这条边）也走 400，因为它对用户来说是"这不合法"，不是服务故障。
func TestTicketCommandEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &TicketHandler{DB: &sql.DB{}, Owner: "u1"}
	h.RegisterRoutes(r.Group("/api"))

	do := func(body map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/tickets/tk_1/command", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		return w
	}

	// 未接线：503（不退化成直连 SQL 的写口子）
	if w := do(map[string]any{"command": "accept"}); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("未接线 code=%d，期望 503", w.Code)
	}

	var gotTicket, gotCmd, gotNote string
	h.Command = func(_ context.Context, ticketID, command, note string) (string, error) {
		gotTicket, gotCmd, gotNote = ticketID, command, note
		if command == "return" && note == "" {
			return "退回必须说明原因", errors.New("退回必须说明原因")
		}
		return "已验收", nil
	}

	if w := do(map[string]any{"command": "delete"}); w.Code != http.StatusBadRequest {
		t.Fatalf("非白名单命令 code=%d，期望 400", w.Code)
	}
	w := do(map[string]any{"command": "accept"})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "已验收") {
		t.Fatalf("accept code=%d body=%s", w.Code, w.Body.String())
	}
	if gotTicket != "tk_1" || gotCmd != "accept" || gotNote != "" {
		t.Fatalf("参数透传错误: %s/%s/%s", gotTicket, gotCmd, gotNote)
	}
	if w := do(map[string]any{"command": "return"}); w.Code != http.StatusBadRequest {
		t.Fatalf("业务拒绝 code=%d，期望 400", w.Code)
	}
	if gotNote != "" {
		t.Errorf("note 应为空，got %q", gotNote)
	}
}

// 线程内发言（D1）：POST /api/tickets/:id/thread
//
// 三个口径：未接线 503（不给"看起来发出去了"的假象）、空内容 400、
// 业务拒绝（没有执行者/忙碌）409 —— 与 agents/message 的状态码同口径。
func TestTicketThreadEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &TicketHandler{DB: &sql.DB{}, Owner: "u1"}
	h.RegisterRoutes(r.Group("/api"))

	do := func(body map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/tickets/tk_1/thread", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		return w
	}

	if w := do(map[string]any{"content": "hi"}); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("未接线 code=%d，期望 503", w.Code)
	}

	var gotTicket, gotContent string
	h.ThreadMessage = func(_ context.Context, ticketID, content string) (bool, string, error) {
		gotTicket, gotContent = ticketID, content
		if content == "没人在" {
			return false, "", errors.New("工单还没有执行记录，没有可留言的 Bot")
		}
		return true, "s1/bot:bot_x-1", nil
	}

	if w := do(map[string]any{"content": "  "}); w.Code != http.StatusBadRequest {
		t.Fatalf("空内容 code=%d，期望 400", w.Code)
	}

	if w := do(map[string]any{"content": "没人在"}); w.Code != http.StatusConflict {
		t.Fatalf("业务拒绝 code=%d，期望 409", w.Code)
	}

	w := do(map[string]any{"content": " 数字不对，重数 "})
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d，期望 200（%s）", w.Code, w.Body.String())
	}
	if gotTicket != "tk_1" || gotContent != "数字不对，重数" {
		t.Errorf("投递参数不对: ticket=%q content=%q", gotTicket, gotContent)
	}
	var resp struct {
		Queued  bool   `json:"queued"`
		AgentID string `json:"agent_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析: %v", err)
	}
	if !resp.Queued || resp.AgentID != "s1/bot:bot_x-1" {
		t.Errorf("响应应说明 queued 与目标 agent，got %+v", resp)
	}
}

// 讨论模式开关也走 command 端点（D3）：与群里 /discuss /resume 同一条写路径。
func TestTicketCommandEndpointDiscussResume(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &TicketHandler{DB: &sql.DB{}, Owner: "u1"}
	h.RegisterRoutes(r.Group("/api"))

	var gotCmd []string
	h.Command = func(_ context.Context, _, command, _ string) (string, error) {
		gotCmd = append(gotCmd, command)
		return "ok", nil
	}
	for _, cmd := range []string{"discuss", "resume"} {
		raw, _ := json.Marshal(map[string]any{"command": cmd})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/tickets/tk_1/command", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s code=%d，期望 200（%s）", cmd, w.Code, w.Body.String())
		}
	}
	if len(gotCmd) != 2 || gotCmd[0] != "discuss" || gotCmd[1] != "resume" {
		t.Errorf("命令未透传: %v", gotCmd)
	}
}

// retry 白名单放行（失败/中断后重新派活），未知命令仍 400。
func TestTicketCommandEndpointRetry(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &TicketHandler{DB: &sql.DB{}, Owner: "u1"}
	h.RegisterRoutes(r.Group("/api"))
	var got string
	h.Command = func(_ context.Context, _, command, _ string) (string, error) {
		got = command
		return "已重新派活", nil
	}

	for _, tc := range []struct {
		cmd  string
		want int
	}{{"retry", 200}, {"bogus", 400}} {
		raw, _ := json.Marshal(map[string]any{"command": tc.cmd})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/tickets/tk_1/command", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("%s code=%d want %d", tc.cmd, w.Code, tc.want)
		}
	}
	if got != "retry" {
		t.Fatalf("retry 未透传到底层 Command: got %q", got)
	}
}
