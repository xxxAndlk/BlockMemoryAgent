package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/store"
)

// botStoreStub BotStore 最小桩：GetBot 返回固定行，UpsertBot 记录落库值。
type botStoreStub struct {
	row     store.BotRow
	updated store.BotRow
}

func (s *botStoreStub) ListBots(context.Context, string) ([]store.BotRow, error) {
	return []store.BotRow{s.row}, nil
}
func (s *botStoreStub) GetBot(context.Context, string) (*store.BotRow, bool, error) {
	r := s.row
	return &r, true, nil
}
func (s *botStoreStub) UpsertBot(_ context.Context, row store.BotRow) error {
	s.updated = row
	return nil
}
func (s *botStoreStub) ArchiveBot(context.Context, string) error { return nil }

// TestBotUpdateModelSyncsRuntimeRole 模型页只改 Bot 模型时：
// 1) 落库 model_id/thinking；2) 调 SyncRole 重新合成角色 + 同步动态模型配置。
// 2026-12-19：不调 SyncRole 的话 Worker 仍用旧模型（改了个寂寞）。
func TestBotUpdateModelSyncsRuntimeRole(t *testing.T) {
	stub := &botStoreStub{row: store.BotRow{
		ID: "bot_x", Owner: "u1", Name: "小侦", Duties: "读文件并汇报。",
		Tools: `["ReadFile"]`, ModelID: "m1", Thinking: "high", Enabled: true,
	}}
	var synced bot.BotSpec
	syncRoleCalled := false
	h := &BotHandler{
		Store: stub,
		SyncRole: func(_ context.Context, spec bot.BotSpec) error {
			syncRoleCalled = true
			return nil
		},
		SyncModel: func(_ context.Context, spec bot.BotSpec) error {
			synced = spec
			return nil
		},
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h.RegisterRoutes(r.Group("/api"))

	req := httptest.NewRequest(http.MethodPut, "/api/bots/bot_x/model",
		strings.NewReader(`{"model_id":"m2","thinking":"low"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if stub.updated.ModelID != "m2" || stub.updated.Thinking != "low" {
		t.Fatalf("落库错误: %+v", stub.updated)
	}
	if synced.ID != "bot_x" || synced.ModelID != "m2" || synced.Thinking != "low" {
		t.Fatalf("SyncModel 未收到新规格: %+v", synced)
	}
	if syncRoleCalled {
		t.Fatal("模型页保存不应重跑完整 SyncRole（会把历史坏工具面的 Bot 重新注册）")
	}
}
