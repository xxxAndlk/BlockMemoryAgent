// bot_groups_test.go 群存储（migration 025）的真库测试。
//
// 跑法：
//
//	TICKET_TEST_PG_DSN='postgres://...' go test ./internal/store/ -run TestBotGroup
//
// 无 DSN 时整组跳过——群的核心语义（"同目录多群""踢人不删行"）全是 SQL 行为，
// 拿假 db 测只能测到参数拼装，测不出真问题。
package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newGroupTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TICKET_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("需要 TICKET_TEST_PG_DSN 指向真库")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("连库: %v", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		t.Fatalf("ping: %v", err)
	}
	if err := EnsureBotGroupSchema(context.Background(), db); err != nil {
		db.Close()
		t.Fatalf("建表: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// cleanupGroups 清掉本用例造的群（按 owner 前缀隔离，不碰别人的数据）。
func cleanupGroups(t *testing.T, db *sql.DB, owner string) {
	t.Helper()
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM bot_group_members WHERE owner = $1`, owner)
		_, _ = db.Exec(`DELETE FROM bot_groups WHERE owner = $1`, owner)
	})
}

func TestBotGroup_CreateAndGet(t *testing.T) {
	db := newGroupTestDB(t)
	ctx := context.Background()
	owner := "test-owner-group-crud"
	cleanupGroups(t, db, owner)

	g := BotGroupRow{
		ID:          "g-1",
		Owner:       owner,
		Name:        "重构项目",
		WorkDir:     `D:\data\project\demo`,
		ProjectKey:  "demo",
		Description: "演示",
	}
	if err := InsertBotGroup(ctx, db, g); err != nil {
		t.Fatalf("建群: %v", err)
	}
	got, ok, err := GetBotGroup(ctx, db, owner, "g-1")
	if err != nil || !ok {
		t.Fatalf("读群: ok=%v err=%v", ok, err)
	}
	if got.Name != "重构项目" || got.WorkDir != `D:\data\project\demo` {
		t.Errorf("字段不符: %+v", got)
	}
	if got.Archived {
		t.Error("新建群不该是 archived")
	}

	// 跨 owner 读不到（多租户隔离）。
	if _, ok, _ := GetBotGroup(ctx, db, "other-owner", "g-1"); ok {
		t.Error("别的 owner 能读到群——owner 隔离失效")
	}
}

// 同一 work_dir 允许多群。
//
// 这是用户否掉"有则复用"的直接结果：同一项目同时开"需求/修 bug/重构"三个群
// 完全合理，强制复用会让上下文互相污染。如果 work_dir 加了唯一约束，这个用例红。
func TestBotGroup_SameWorkDirAllowsMultipleGroups(t *testing.T) {
	db := newGroupTestDB(t)
	ctx := context.Background()
	owner := "test-owner-group-multi"
	cleanupGroups(t, db, owner)

	wd := `D:\data\project\demo`
	for _, g := range []BotGroupRow{
		{ID: "g-req", Owner: owner, Name: "需求", WorkDir: wd},
		{ID: "g-bug", Owner: owner, Name: "修 bug", WorkDir: wd},
		{ID: "g-ref", Owner: owner, Name: "重构", WorkDir: wd},
	} {
		if err := InsertBotGroup(ctx, db, g); err != nil {
			t.Fatalf("建群 %s: %v（同目录必须允许多群）", g.ID, err)
		}
	}

	list, err := ListBotGroups(ctx, db, owner, false)
	if err != nil {
		t.Fatalf("列群: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("同目录建 3 个群却只读到 %d 个", len(list))
	}

	// 按 work_dir 反查也应拿到全部 3 个（建群时"提示已有群"靠它）。
	same, err := ListBotGroupsByWorkDir(ctx, db, owner, wd)
	if err != nil {
		t.Fatalf("按目录查: %v", err)
	}
	if len(same) != 3 {
		t.Errorf("按 work_dir 查到 %d 个，期望 3 个", len(same))
	}
}

func TestBotGroup_Members(t *testing.T) {
	db := newGroupTestDB(t)
	ctx := context.Background()
	owner := "test-owner-group-members"
	cleanupGroups(t, db, owner)

	if err := InsertBotGroup(ctx, db, BotGroupRow{ID: "g-m", Owner: owner, Name: "群"}); err != nil {
		t.Fatalf("建群: %v", err)
	}
	for _, b := range []string{"bot-code", "bot-test"} {
		if err := AddGroupMember(ctx, db, "g-m", b, owner, "member"); err != nil {
			t.Fatalf("拉 %s: %v", b, err)
		}
	}
	// 重复拉同一个不报错（幂等），也不产生第二行。
	if err := AddGroupMember(ctx, db, "g-m", "bot-code", owner, "member"); err != nil {
		t.Fatalf("重复拉人应幂等: %v", err)
	}

	ms, err := ListGroupMembers(ctx, db, "g-m")
	if err != nil {
		t.Fatalf("列成员: %v", err)
	}
	if len(ms) != 2 {
		t.Fatalf("成员 %d 个，期望 2（重复拉人必须幂等）", len(ms))
	}
}

// 踢人不物理删行：left_at 置时间戳，"谁什么时候被踢的"必须可查。
//
// IM 踢人后查不到历史是常态缺陷；这里刻意保留行，就是为了让"这个 Bot 曾经
// 在这个群干过"可以事后追溯（工单审计要对得上）。
func TestBotGroup_RemoveMemberKeepsRow(t *testing.T) {
	db := newGroupTestDB(t)
	ctx := context.Background()
	owner := "test-owner-group-kick"
	cleanupGroups(t, db, owner)

	if err := InsertBotGroup(ctx, db, BotGroupRow{ID: "g-k", Owner: owner, Name: "群"}); err != nil {
		t.Fatalf("建群: %v", err)
	}
	if err := AddGroupMember(ctx, db, "g-k", "bot-x", owner, "member"); err != nil {
		t.Fatalf("拉人: %v", err)
	}
	if err := RemoveGroupMember(ctx, db, "g-k", "bot-x"); err != nil {
		t.Fatalf("踢人: %v", err)
	}

	// 在线成员里没了。
	ms, err := ListGroupMembers(ctx, db, "g-k")
	if err != nil {
		t.Fatalf("列成员: %v", err)
	}
	if len(ms) != 0 {
		t.Errorf("踢完还有 %d 个在线成员", len(ms))
	}

	// 但行还在，left_at 已置。
	var leftAt sql.NullTime
	err = db.QueryRowContext(ctx,
		`SELECT left_at FROM bot_group_members WHERE group_id=$1 AND bot_id=$2`,
		"g-k", "bot-x").Scan(&leftAt)
	if err != nil {
		t.Fatalf("行被物理删了（应只标 left_at）: %v", err)
	}
	if !leftAt.Valid {
		t.Error("left_at 未置时间戳")
	}

	// 重新拉回来：left_at 清空，复用同一行。
	if err := AddGroupMember(ctx, db, "g-k", "bot-x", owner, "member"); err != nil {
		t.Fatalf("重新拉人: %v", err)
	}
	ms, _ = ListGroupMembers(ctx, db, "g-k")
	if len(ms) != 1 {
		t.Errorf("重新拉回后在线成员 %d，期望 1（应复用同一行而非插新行）", len(ms))
	}
}

// IsGroupMember 是派工前的边界校验：Router 只能在群成员里挑 Worker。
func TestBotGroup_IsGroupMember(t *testing.T) {
	db := newGroupTestDB(t)
	ctx := context.Background()
	owner := "test-owner-group-ismember"
	cleanupGroups(t, db, owner)

	if err := InsertBotGroup(ctx, db, BotGroupRow{ID: "g-i", Owner: owner, Name: "群"}); err != nil {
		t.Fatalf("建群: %v", err)
	}
	_ = AddGroupMember(ctx, db, "g-i", "bot-in", owner, "member")

	ok, err := IsGroupMember(ctx, db, "g-i", "bot-in")
	if err != nil || !ok {
		t.Fatalf("在群成员应为 true: ok=%v err=%v", ok, err)
	}
	ok, err = IsGroupMember(ctx, db, "g-i", "bot-out")
	if err != nil {
		t.Fatalf("查非成员: %v", err)
	}
	if ok {
		t.Error("群外 Bot 被判为成员——边界失效，Router 会跨界派工")
	}

	// 踢掉后立刻不是成员（派工闸门要吃到这个变化）。
	_ = RemoveGroupMember(ctx, db, "g-i", "bot-in")
	ok, _ = IsGroupMember(ctx, db, "g-i", "bot-in")
	if ok {
		t.Error("已踢出的 Bot 仍被判为成员")
	}
}

func TestBotGroup_Archive(t *testing.T) {
	db := newGroupTestDB(t)
	ctx := context.Background()
	owner := "test-owner-group-archive"
	cleanupGroups(t, db, owner)

	if err := InsertBotGroup(ctx, db, BotGroupRow{ID: "g-a", Owner: owner, Name: "群"}); err != nil {
		t.Fatalf("建群: %v", err)
	}
	if err := ArchiveBotGroup(ctx, db, owner, "g-a"); err != nil {
		t.Fatalf("归档: %v", err)
	}
	// 默认列群不含归档。
	list, _ := ListBotGroups(ctx, db, owner, false)
	if len(list) != 0 {
		t.Errorf("默认列群含归档项 %d 个", len(list))
	}
	// 显式要归档才看得到（底账 append-only 的读侧约定）。
	list, _ = ListBotGroups(ctx, db, owner, true)
	if len(list) != 1 {
		t.Errorf("含归档列群 %d 个，期望 1", len(list))
	}
}

// TestProjectKeyForDir_MatchesNormalizeProjectKey 项目键必须与记忆层的口径一致。
//
// 为什么重要：project_key 是记忆与决策账本的作用域键（long_term_memory_items）。
// 建群时用 ProjectKeyForDir 造键，查记忆时用 NormalizeProjectKey 造键——两边
// 不一致就是"同一个仓库记两套记忆"，而且症状极隐蔽：记忆写进去了，查不到。
//
// 差异点：NormalizeProjectKey 会转斜杠（Windows 反斜杠 → 正斜杠）、统一小写
// （Windows 路径大小写不敏感）、去尾斜杠；ProjectKeyForDir 原先原样返回。
func TestProjectKeyForDir_MatchesNormalizeProjectKey(t *testing.T) {
	// 造一个带 .git 目录的临时仓库
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	sub := filepath.Join(repo, "src", "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}

	got := ProjectKeyForDir(sub)
	if want := NormalizeProjectKey(repo); got != want {
		t.Errorf("ProjectKeyForDir(子目录) = %q\n期望 NormalizeProjectKey(仓库根) = %q\n"+
			"两者口径不一致会让同一个仓库出现两套记忆", got, want)
	}

	// 大小写变体必须归一到同一个键（Windows 路径不敏感）
	upper := strings.ToUpper(repo)
	if k := ProjectKeyForDir(upper); k != got {
		t.Errorf("大写路径 %q 得到 %q，期望与 %q 相同（Windows 路径大小写不敏感）", upper, k, got)
	}

	// 尾斜杠变体同样归一
	if k := ProjectKeyForDir(repo + string(filepath.Separator)); k != got {
		t.Errorf("带尾斜杠得到 %q，期望 %q", k, got)
	}
}

// 找不到 .git 时回落到目录本身，同样要过规范化。
func TestProjectKeyForDir_NoGitFallsBackNormalized(t *testing.T) {
	dir := t.TempDir() // 无 .git
	got := ProjectKeyForDir(dir)
	if want := NormalizeProjectKey(dir); got != want {
		t.Errorf("无 git 时 got %q, want %q", got, want)
	}
}

// 空入参返回空串（调用方据此判断"没有项目键"）。
func TestProjectKeyForDir_Empty(t *testing.T) {
	if got := ProjectKeyForDir("   "); got != "" {
		t.Errorf("空白入参应返回空串，得到 %q", got)
	}
}
