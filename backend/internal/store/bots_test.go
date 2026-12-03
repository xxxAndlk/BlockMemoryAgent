package store

// bots_test.go bots 表的真库测试。
//
// 跑法（PG 未起时自动 skip）：
//   BOT_TEST_PG_DSN='postgres://blockmemory:blockmemory_dev@localhost:5432/blockmemory?sslmode=disable' \
//   GOTOOLCHAIN=local go test ./internal/store/ -run TestBots -v

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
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

// uniqueBotSeq 让同一测试里连续生成的 ID 必不相同。
//
// 只靠微秒时间戳不够：Windows 上 time.Now() 的粒度是 100ns 量级，连续两次调用
// 可能拿到同一微秒——2026-12-02 实证，两行撞 ID 后第二行被 ON CONFLICT DO NOTHING
// 吞掉，测试表现成「少了一行」，排查时完全看不出原因。
var uniqueBotSeq int64

// uniqueBotID 避免并发/重跑时互相干扰。
func uniqueBotID(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("bot_test_%s_%s_%d", t.Name(), time.Now().Format("150405.000000"), atomic.AddInt64(&uniqueBotSeq, 1))
}

func TestBotsUpsertGetList(t *testing.T) {
	db := openBotTestDB(t)
	defer db.Close()
	ctx := context.Background()
	id := uniqueBotID(t)
	owner := "u_test_" + t.Name()

	row := BotRow{
		ID: id, Owner: owner, Name: "杂事助手", Avatar: "chore",
		Persona: "先问清", Duties: "处理零碎事务，做完自己核对一遍。", Description: "处理零碎事务",
		Tools: `["ReadFile","WriteFile"]`, Skills: `["cleanup"]`,
		ModelID: "ark-deepseek-v4-flash", Thinking: "medium", Temperature: 0.4, WallClockMin: 20,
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
	// 职责与模型四件套原样往返；时限 0 是合法值，这里验证非零值不被 defaultInt 吞掉。
	if got.Duties != row.Duties || got.ModelID != row.ModelID || got.Thinking != "medium" ||
		got.Temperature != 0.4 || got.WallClockMin != 20 {
		t.Errorf("职责/模型/时限往返不符: %+v", got)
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
		{ID: prefix + "z_custom", Owner: owner, Name: "甲自定义", Enabled: true},
		{ID: prefix + "a_builtin", Owner: owner, Name: "乙内置", Builtin: true, Enabled: true},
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

// insertLegacyBuiltinRow 直接用 SQL 造一行「2026-12-02 之前播种」的旧格式内置行：
// 只有 role_id，职责/工具/模型都是空的（那几列当时还不存在）。
func insertLegacyBuiltinRow(t *testing.T, db *sql.DB, id, owner string) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), `
		INSERT INTO bots (id, owner, name, role_id, tools, skills, builtin, enabled)
		VALUES ($1, $2, '旧格式内置', 'scout', '[]'::jsonb, '[]'::jsonb, TRUE, TRUE)
		ON CONFLICT (id) DO NOTHING`, id, owner)
	if err != nil {
		t.Fatalf("造旧格式行: %v", err)
	}
}

// TestBotsFillBotGaps 旧格式的内置行只补空字段，已有的值不动；重复执行不再补。
func TestBotsFillBotGaps(t *testing.T) {
	db := openBotTestDB(t)
	defer db.Close()
	ctx := context.Background()
	id := uniqueBotID(t)
	owner := "u_gap_" + t.Name()
	defer func() { _, _ = db.ExecContext(ctx, `DELETE FROM bots WHERE id=$1`, id) }()

	insertLegacyBuiltinRow(t, db, id, owner)
	// 用户改过的名字不能被种子冲回默认值。
	if _, err := db.ExecContext(ctx, `UPDATE bots SET name='我改过的名字', persona='我写的人设' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}

	filled, err := FillBotGaps(ctx, db, BotRow{
		ID: id, Name: "侦察兵", Duties: "只读摸底。", Tools: `["ReadFile","ListDir"]`,
		ModelID: "ark-deepseek-v4-flash", Thinking: "low", Temperature: 0, WallClockMin: 5,
	})
	if err != nil {
		t.Fatalf("FillBotGaps: %v", err)
	}
	// temperature 的补入值是 0（= 没给），不在补齐清单里。
	want := []string{"duties", "tools", "model_id", "thinking", "wall_clock_min"}
	if strings.Join(filled, ",") != strings.Join(want, ",") {
		t.Fatalf("补齐字段 got %v, want %v", filled, want)
	}
	got, found, err := GetBot(ctx, db, id)
	if err != nil || !found {
		t.Fatalf("get: found=%v err=%v", found, err)
	}
	// JSONB 会把数组文本规范化（逗号后加空格），工具面按解析结果比，不比原文。
	var tools []string
	if err := json.Unmarshal([]byte(got.Tools), &tools); err != nil {
		t.Fatalf("tools 不是合法 JSON: %q", got.Tools)
	}
	if got.Duties != "只读摸底。" || strings.Join(tools, ",") != "ReadFile,ListDir" ||
		got.ModelID != "ark-deepseek-v4-flash" || got.Thinking != "low" || got.WallClockMin != 5 {
		t.Errorf("补齐后的行不符: %+v tools=%v", got, tools)
	}
	if got.Name != "我改过的名字" || got.Persona != "我写的人设" {
		t.Errorf("用户改过的身份字段被动了: Name=%q Persona=%q", got.Name, got.Persona)
	}

	// 幂等：都补过了，再来一次什么都不做。
	if again, err := FillBotGaps(ctx, db, BotRow{ID: id, Duties: "别的职责", Tools: `["X"]`, ModelID: "m2"}); err != nil || len(again) != 0 {
		t.Errorf("重复执行应无动作, got %v err=%v", again, err)
	}
	got, _, _ = GetBot(ctx, db, id)
	if got.Duties != "只读摸底。" || got.ModelID != "ark-deepseek-v4-flash" {
		t.Errorf("重复执行覆盖了已有值: %+v", got)
	}

	// 用户自己写了职责：职责不补，其余空的照补。
	other := uniqueBotID(t)
	defer func() { _, _ = db.ExecContext(ctx, `DELETE FROM bots WHERE id=$1`, other) }()
	insertLegacyBuiltinRow(t, db, other, owner)
	if _, err := db.ExecContext(ctx, `UPDATE bots SET duties='我自己写的职责' WHERE id=$1`, other); err != nil {
		t.Fatal(err)
	}
	filled, err = FillBotGaps(ctx, db, BotRow{
		ID: other, Duties: "种子的职责", Tools: `["ReadFile"]`, ModelID: "m1", Thinking: "low", Temperature: 0.2, WallClockMin: 0,
	})
	if err != nil {
		t.Fatalf("FillBotGaps: %v", err)
	}
	want = []string{"tools", "model_id", "thinking", "temperature"} // 时限 0 = 没给，不补
	if strings.Join(filled, ",") != strings.Join(want, ",") {
		t.Errorf("补齐字段 got %v, want %v", filled, want)
	}
	got, _, _ = GetBot(ctx, db, other)
	if got.Duties != "我自己写的职责" {
		t.Errorf("用户写的职责被覆盖: %q", got.Duties)
	}
	if got.Temperature != 0.2 {
		t.Errorf("temperature 应为 0.2, got %v", got.Temperature)
	}
}

// TestBotsFillBotGaps_ModelSetStaysTogether 行上已经有自己的模型时，模型相关的字段
// （思考强度/温度/时限）一律不跟着补——它们是用户选模型时一起定下的。
func TestBotsFillBotGaps_ModelSetStaysTogether(t *testing.T) {
	db := openBotTestDB(t)
	defer db.Close()
	ctx := context.Background()
	id := uniqueBotID(t)
	defer func() { _, _ = db.ExecContext(ctx, `DELETE FROM bots WHERE id=$1`, id) }()

	insertLegacyBuiltinRow(t, db, id, "u_gap2_"+t.Name())
	if _, err := db.ExecContext(ctx, `UPDATE bots SET model_id='用户选的模型' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	filled, err := FillBotGaps(ctx, db, BotRow{
		ID: id, Duties: "职责", Tools: `["ReadFile"]`, ModelID: "m1", Thinking: "high", Temperature: 0.7, WallClockMin: 9,
	})
	if err != nil {
		t.Fatalf("FillBotGaps: %v", err)
	}
	if strings.Join(filled, ",") != "duties,tools" {
		t.Errorf("只该补职责与工具, got %v", filled)
	}
	got, _, _ := GetBot(ctx, db, id)
	if got.ModelID != "用户选的模型" || got.Thinking != "" || got.Temperature != 0 || got.WallClockMin != 0 {
		t.Errorf("模型相关字段被种子动了: %+v", got)
	}
}

// TestBotsBackfillLegacyCustomPosts 旧格式的自定义岗位行：职责取 custom_post.prompt。
func TestBotsBackfillLegacyCustomPosts(t *testing.T) {
	db := openBotTestDB(t)
	defer db.Close()
	ctx := context.Background()
	withPrompt := uniqueBotID(t)
	titleOnly := uniqueBotID(t)
	defer func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM bots WHERE id IN ($1,$2)`, withPrompt, titleOnly)
	}()
	for id, post := range map[string]string{
		withPrompt: `{"title":"杂事","prompt":"处理零碎事务","tools":["ReadFile"]}`,
		titleOnly:  `{"title":"只有标题","tools":["ReadFile"]}`,
	} {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO bots (id, owner, name, custom_post, tools)
			VALUES ($1, 'u_legacy', '旧自定义', $2::jsonb, '["ReadFile"]'::jsonb)
			ON CONFLICT (id) DO NOTHING`, id, post); err != nil {
			t.Fatalf("造旧自定义行: %v", err)
		}
	}
	n, err := BackfillLegacyCustomPosts(ctx, db)
	if err != nil {
		t.Fatalf("BackfillLegacyCustomPosts: %v", err)
	}
	if n < 2 {
		t.Errorf("至少补 2 行, got %d", n)
	}
	a, _, _ := GetBot(ctx, db, withPrompt)
	b, _, _ := GetBot(ctx, db, titleOnly)
	if a.Duties != "处理零碎事务" || b.Duties != "只有标题" {
		t.Errorf("职责回填不对: %q / %q", a.Duties, b.Duties)
	}
	if n, _ := BackfillLegacyCustomPosts(ctx, db); n != 0 {
		t.Errorf("重复执行应无动作, got %d", n)
	}
}
