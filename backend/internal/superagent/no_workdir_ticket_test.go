package superagent

// no_workdir_ticket_test.go 无目录工单（S1，2026-12-06）。
//
// 背景：S1 之前 `Core.CreateTicket` 有硬约束「群没有目录就不能开单」。它把
// 「实时监听某个微信群消息」这类任务彻底堵死——这类任务本来就不该有目录。
//
// 本文件测的是**建单契约**：无目录能开单、project_key 保持空、群目录约束仍在
// （S7 前保留）。工具层的读写硬门在 internal/domain/tool/no_workdir_test.go。

import (
	"context"
	"os"
	"testing"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// TestCreateTicketNoWorkDir 无目录、无群也能建单（S1 的核心放开项）。
func TestCreateTicketNoWorkDir(t *testing.T) {
	if os.Getenv("TICKET_TEST_PG_DSN") == "" {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库")
	}
	ctx := context.Background()

	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: "u-nwd", Title: "监听微信群", Goal: "实时监听某个微信群消息并上报",
		SessionID: "s-nwd", Status: ticket.StatusBacklog,
	})
	if err != nil {
		t.Fatalf("无目录任务应能建单: %v", err)
	}
	defer func() { _, _ = core.db.ExecContext(ctx, `DELETE FROM tickets WHERE id = $1`, row.ID) }()

	if row.WorkDir != "" {
		t.Errorf("无目录任务的 work_dir 应为空，got %q", row.WorkDir)
	}
	if row.ProjectKey != "" {
		t.Errorf("无目录任务的 project_key 必须为空（上下文键 (bot_id, ∅) 的一半），got %q", row.ProjectKey)
	}
}

// TestCreateTicketGroupWithoutWorkDir 群没有目录时也能开单（旧的硬约束已删）。
func TestCreateTicketGroupWithoutWorkDir(t *testing.T) {
	if os.Getenv("TICKET_TEST_PG_DSN") == "" {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库")
	}
	ctx := context.Background()
	owner := "u-nwd-g"

	// 建一个**没有目录**的群。
	g := store.BotGroupRow{ID: "g-nwd", Owner: owner, Name: "无目录群", WorkDir: ""}
	if err := store.InsertBotGroup(ctx, core.db, g); err != nil {
		t.Fatalf("建无目录群失败: %v", err)
	}
	defer func() { _, _ = core.db.ExecContext(ctx, `DELETE FROM bot_groups WHERE id = $1`, g.ID) }()

	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, Title: "群里的无目录任务", Goal: "只监听不上报",
		SessionID: "s-nwd-g", GroupID: g.ID, Status: ticket.StatusBacklog,
	})
	if err != nil {
		t.Fatalf("群没有目录时不该拒绝建单（S1 已放开）: %v", err)
	}
	defer func() { _, _ = core.db.ExecContext(ctx, `DELETE FROM tickets WHERE id = $1`, row.ID) }()

	if row.WorkDir != "" {
		t.Errorf("群与工单都没目录时 work_dir 应为空，got %q", row.WorkDir)
	}
}

// TestCreateTicketGroupDirNoLongerBounds 群目录**不再是写边界**（S7，2026-12-06）。
//
// 旧口径要求工单目录必须在群目录内 —— 那时群是"项目边界"。新架构里群是
// "协作房间"：几个 Worker 可能分别在自己的项目目录里干活（一个改后端、一个改前端），
// 把它们硬塞进同一个目录正是协作场景最不需要的约束。
//
// 保留的只有"未指定目录时按群目录补"这一条便利（下面第三段验）。
func TestCreateTicketGroupDirNoLongerBounds(t *testing.T) {
	if os.Getenv("TICKET_TEST_PG_DSN") == "" {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库")
	}
	ctx := context.Background()
	owner := "u-nwd-b"
	groupDir := t.TempDir()

	g := store.BotGroupRow{ID: "g-nwd-b", Owner: owner, Name: "有目录群", WorkDir: groupDir}
	if err := store.InsertBotGroup(ctx, core.db, g); err != nil {
		t.Fatalf("建群失败: %v", err)
	}
	defer func() { _, _ = core.db.ExecContext(ctx, `DELETE FROM bot_groups WHERE id = $1`, g.ID) }()

	// 群目录之外的目录：现在**允许**（协作场景里两个 Worker 各有各的项目目录）。
	outside := t.TempDir()
	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, Title: "另一个项目", Goal: "在别的目录干活",
		SessionID: "s-nwd-b", GroupID: g.ID, WorkDir: outside,
		Status: ticket.StatusBacklog,
	})
	if err != nil {
		t.Fatalf("群目录不再限制工单目录（S7）：%v", err)
	}
	defer func() { _, _ = core.db.ExecContext(ctx, `DELETE FROM tickets WHERE id = $1`, row.ID) }()
	if row.WorkDir != outside {
		t.Errorf("work_dir 应按传入值落地，want %q got %q", outside, row.WorkDir)
	}

	// 群内目录：正常。顺便验证「工单没给目录时按群目录补」。
	row, err = core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, Title: "群内", Goal: "写在群里",
		SessionID: "s-nwd-b", GroupID: g.ID, Status: ticket.StatusBacklog,
	})
	if err != nil {
		t.Fatalf("群内建单应成功: %v", err)
	}
	defer func() { _, _ = core.db.ExecContext(ctx, `DELETE FROM tickets WHERE id = $1`, row.ID) }()
	if row.WorkDir != groupDir {
		t.Errorf("未指定目录时应按群目录补，want %q got %q", groupDir, row.WorkDir)
	}
	if row.ProjectKey == "" {
		t.Error("有目录时 project_key 应被推导出来")
	}
}

// TestWorkerDirStoreRoundTrip worker_dirs 表的读写与幂等（真库）。
func TestWorkerDirStoreRoundTrip(t *testing.T) {
	if os.Getenv("TICKET_TEST_PG_DSN") == "" {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库")
	}
	ctx := context.Background()
	owner := "u-wd"
	// 测试库可能是老库（本次新增的表还没建）：显式幂等建一次。
	if err := store.EnsureWorkerDirsSchema(ctx, core.db); err != nil {
		t.Fatalf("建 worker_dirs 表失败: %v", err)
	}

	first, err := store.UpsertWorkerDir(ctx, core.db, store.WorkerDirRow{
		Owner: owner, BotID: "bot_x", ProjectKey: "p1", WorkDir: "/tmp/a",
	})
	if err != nil {
		t.Fatalf("首次登记失败: %v", err)
	}
	defer func() { _, _ = core.db.ExecContext(ctx, `DELETE FROM worker_dirs WHERE owner = $1`, owner) }()

	// 同 (owner, bot_id, project_key) 再来一次：拿到同一行（幂等）。
	second, err := store.UpsertWorkerDir(ctx, core.db, store.WorkerDirRow{
		Owner: owner, BotID: "bot_x", ProjectKey: "p1", WorkDir: "/tmp/a",
	})
	if err != nil {
		t.Fatalf("重复登记失败: %v", err)
	}
	if first.ID != second.ID {
		t.Errorf("同键重复登记应拿到同一行: %s vs %s", first.ID, second.ID)
	}

	got, err := store.GetWorkerDir(ctx, core.db, owner, "bot_x", "p1")
	if err != nil || got == nil {
		t.Fatalf("应能按三元组取回: err=%v got=%+v", err, got)
	}
	if got.WorkDir != "/tmp/a" {
		t.Errorf("work_dir 应为 /tmp/a, got %q", got.WorkDir)
	}

	list, err := store.ListWorkerDirs(ctx, core.db, owner, "bot_x")
	if err != nil {
		t.Fatalf("列举失败: %v", err)
	}
	if len(list) != 1 {
		t.Errorf("应只有 1 条，got %d", len(list))
	}
}
