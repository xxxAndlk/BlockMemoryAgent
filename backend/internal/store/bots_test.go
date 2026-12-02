package store

// bots_test.go bots 表的真库测试。
//
// 跑法（PG 未起时自动 skip）：
//   BOT_TEST_PG_DSN='postgres://blockmemory:blockmemory_dev@localhost:5432/blockmemory?sslmode=disable' \
//   GOTOOLCHAIN=local go test ./internal/store/ -run TestBots -v

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

func openBotTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("BOT_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("BOT_TEST_PG_DSN 未设置，跳过真库测试")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open pg: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		t.Fatalf("ping pg: %v", err)
	}
	if err := EnsureBotsSchema(context.Background(), db); err != nil {
		db.Close()
		t.Fatalf("ensure schema: %v", err)
	}
	return db
}

// uniqueBotID 避免并发/重跑时互相干扰。
func uniqueBotID(t *testing.T) string {
	t.Helper()
	return "bot_test_" + t.Name() + "_" + time.Now().Format("150405.000000")
}

func TestBotsUpsertGetList(t *testing.T) {
	db := openBotTestDB(t)
	defer db.Close()
	ctx := context.Background()
	id := uniqueBotID(t)
	owner := "u_test_" + t.Name()

	row := BotRow{
		ID: id, Owner: owner, Name: "杂事助手", Avatar: "chore",
		Persona: "先问清", Description: "处理零碎事务",
		RoleID:     "", // 自定义岗位
		CustomPost: `{"title":"杂事","prompt":"处理零碎事务","tools":["ReadFile","WriteFile"]}`,
		Tools:      `["ReadFile","WriteFile"]`, Skills: `["cleanup"]`,
		MaxParallel: 2, AskBudget: 5, Builtin: false, Enabled: true,
	}
	if err := UpsertBot(ctx, db, row); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	got, found, err := GetBot(ctx, db, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !found {
		t.Fatal("应能取到")
	}
	if got.Name != "杂事助手" || got.MaxParallel != 2 || got.AskBudget != 5 {
		t.Errorf("字段不符: %+v", got)
	}
	if got.CustomPost == "" {
		t.Error("custom_post 应保留")
	}

	// 幂等 upsert（同 ID 覆盖）
	row.Name = "杂事助手·改"
	if err := UpsertBot(ctx, db, row); err != nil {
		t.Fatalf("upsert again: %v", err)
	}
	got, _, _ = GetBot(ctx, db, id)
	if got.Name != "杂事助手·改" {
		t.Errorf("upsert 应更新, got %q", got.Name)
	}

	list, err := ListBots(ctx, db, owner)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].ID != id {
		t.Errorf("list got %+v", list)
	}

	// 归档后查不到，但行还在（append-only 纪律：不物理删）
	if err := ArchiveBot(ctx, db, id); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if _, found, _ := GetBot(ctx, db, id); found {
		t.Error("归档后不应查到")
	}
	if list, _ := ListBots(ctx, db, owner); len(list) != 0 {
		t.Errorf("归档后列表应为空, got %d", len(list))
	}
	var archived bool
	if err := db.QueryRowContext(ctx, `SELECT archived FROM bots WHERE id=$1`, id).Scan(&archived); err != nil {
		t.Fatalf("查归档行: %v", err)
	}
	if !archived {
		t.Error("行应保留且 archived=true")
	}

	// 清理
	if _, err := db.ExecContext(ctx, `DELETE FROM bots WHERE id=$1`, id); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
}

// TestBotsSchemaIdempotent 重复建表不得报错（每次启动都会跑）。
func TestBotsSchemaIdempotent(t *testing.T) {
	db := openBotTestDB(t)
	defer db.Close()
	for i := 0; i < 2; i++ {
		if err := EnsureBotsSchema(context.Background(), db); err != nil {
			t.Fatalf("第 %d 次 ensure 失败: %v", i+1, err)
		}
	}
}

// TestBotsBuiltinFlagOrdering 列表排序：内置优先。
func TestBotsBuiltinFlagOrdering(t *testing.T) {
	db := openBotTestDB(t)
	defer db.Close()
	ctx := context.Background()
	owner := "u_order_" + t.Name()
	prefix := "bot_ord_" + t.Name() + "_"

	defer func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM bots WHERE owner=$1 AND id LIKE $2`, owner, prefix+"%")
	}()

	for _, r := range []BotRow{
		{ID: prefix + "z_custom", Owner: owner, Name: "甲自定义", RoleID: "scout", Enabled: true},
		{ID: prefix + "a_builtin", Owner: owner, Name: "乙内置", RoleID: "scout", Builtin: true, Enabled: true},
	} {
		if err := UpsertBot(ctx, db, r); err != nil {
			t.Fatalf("upsert: %v", err)
		}
	}
	list, err := ListBots(ctx, db, owner)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d", len(list))
	}
	if !list[0].Builtin {
		t.Errorf("内置应排前, got %+v", list[0])
	}
}
