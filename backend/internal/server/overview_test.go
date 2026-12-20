package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestOverviewHandlerRequiresStore 未接 Postgres 时返回 503（前端会降级为空概览），
// 不要 500——这不是服务端内部错误，而是部署未启用概览数据源。
func TestOverviewHandlerRequiresStore(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAPIHandler(nil)
	r := gin.New()
	r.GET("/api/overview", h.OverviewHandler)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503, body=%s", w.Code, w.Body.String())
	}
}
