package store

// model_registry_test.go 模型注册表数据库后端的真库测试。
//
// 跑法（PG 未起时自动 skip）：
//   MODEL_REGISTRY_TEST_PG_DSN='postgres://blockmemory:...@127.0.0.1:55432/blockmemory?sslmode=disable' \
//   GOTOOLCHAIN=local go test ./internal/store/ -run TestModelRegistryStorePG -v

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/types"
	_ "github.com/lib/pq"
)

func TestModelRegistryStorePG(t *testing.T) {
	dsn := os.Getenv("MODEL_REGISTRY_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("MODEL_REGISTRY_TEST_PG_DSN 未设置，跳过真库测试")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open pg: %v", err)
	}
	// 用 Cleanup 而不是 defer：defer 会先于 t.Cleanup 的执行，DB 已关时删除
	// 测试 owner 的清理会静默失败，残留行会污染真库（2026-12-20 实测）。
	t.Cleanup(func() { _ = db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("ping pg: %v", err)
	}
	if err := EnsureModelRegistrySchema(context.Background(), db); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}
	owner := fmt.Sprintf("test-model-registry-%d", time.Now().UnixNano())
	store := NewModelRegistryStore(db, owner)
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM model_entries WHERE owner=$1`, owner)
		_, _ = db.Exec(`DELETE FROM model_role_bindings WHERE owner=$1`, owner)
		_, _ = db.Exec(`DELETE FROM model_registry_meta WHERE owner=$1`, owner)
	})

	src := &config.ModelsRegistryFile{
		Models: []types.ModelEntry{
			{ID: "a", Name: "A", Provider: "openai", Model: "a-model", APIKey: "k-a", BaseURL: "${TEST_BASE_URL}", ContextWindow: 128000, MaxOutputTokens: 4096, SelectableRoles: []string{"meta"}, ThinkingLevels: []string{"low", "high"}},
			{ID: "b", Provider: "openai", Model: "b-model", APIKey: "k-b"},
		},
		RoleBindings: map[string]config.RoleBinding{
			"meta":        {ModelID: "a", Thinking: "high", Fallback: []string{"b"}},
			"lightweight": {ModelID: "b"},
		},
	}
	if err := store.Save(src); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := store.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(got.Models) != 2 || len(got.RoleBindings) != 2 {
		t.Fatalf("load = %+v", got)
	}
	a := got.Models[0]
	if a.ID != "a" || a.Name != "A" || a.BaseURL != "${TEST_BASE_URL}" || a.ContextWindow != 128000 || len(a.SelectableRoles) != 1 || len(a.ThinkingLevels) != 2 {
		t.Fatalf("model a = %+v", a)
	}
	if got.RoleBindings["meta"].Thinking != "high" || len(got.RoleBindings["meta"].Fallback) != 1 || got.RoleBindings["meta"].Fallback[0] != "b" {
		t.Fatalf("meta binding = %+v", got.RoleBindings["meta"])
	}
	if n, err := store.Count(); err != nil || n != 4 {
		t.Fatalf("count = %d, err=%v, want 4", n, err)
	}
	if imported, err := store.LegacyImported(); err != nil || imported {
		t.Fatalf("legacy imported = %v, err=%v", imported, err)
	}
	if err := store.MarkLegacyImported("/tmp/models.json"); err != nil {
		t.Fatalf("mark: %v", err)
	}
	if imported, err := store.LegacyImported(); err != nil || !imported {
		t.Fatalf("legacy imported after mark = %v, err=%v", imported, err)
	}

	// 删除模型 b（同时清掉引用它的绑定），再次保存后必须只剩 a。
	src.Models = src.Models[:1]
	delete(src.RoleBindings, "lightweight")
	src.RoleBindings["meta"] = config.RoleBinding{ModelID: "a", Fallback: nil}
	if err := store.Save(src); err != nil {
		t.Fatalf("save after delete: %v", err)
	}
	got, err = store.Load()
	if err != nil {
		t.Fatalf("load after delete: %v", err)
	}
	if len(got.Models) != 1 || got.Models[0].ID != "a" || len(got.RoleBindings) != 1 {
		t.Fatalf("after delete = %+v", got)
	}
	if got.RoleBindings["meta"].Fallback != nil && len(got.RoleBindings["meta"].Fallback) != 0 {
		t.Fatalf("fallback should be cleared: %+v", got.RoleBindings["meta"])
	}
}
