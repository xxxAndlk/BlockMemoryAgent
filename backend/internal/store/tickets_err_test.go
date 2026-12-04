package store

// tickets_err_test.go 尝试重复的判错（真库）。
//
// 判错的代价：Executor 的"重复派工 fence"会把唯一约束错误当成普通错误返回，
// 上层只能看到一句 pq 原始报错；更要紧的是**判不出来的原因曾经是中文 locale**——
// 本机 Postgres 报「重复键违反唯一约束」，按 "duplicate key" 子串匹配直接漏判。
// 这里断言按 SQLSTATE 判定（语言无关）。

import (
	"context"
	"errors"
	"testing"

	"github.com/blockmemory/agent/backend/internal/ticket"
)

func TestInsertTicketAttemptDuplicateMapsSentinel(t *testing.T) {
	db := openTicketTestDB(t)
	if db == nil {
		t.Skip("TICKET_TEST_PG_DSN 未设置")
	}
	ctx := context.Background()
	if err := EnsureTicketSchema(ctx, db); err != nil {
		t.Fatalf("schema: %v", err)
	}
	owner := "u_dup_" + ticket.NewID()
	ticketID := ticket.NewID()
	if err := InsertTicket(ctx, db, TicketRow{
		ID: ticketID, Owner: owner, SessionID: "s_dup", Title: "重复尝试", Goal: "目标",
		Status: "running", WorkDir: "/tmp/wd", ProjectKey: "/tmp/repo",
	}); err != nil {
		t.Fatalf("建单: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM ticket_attempts WHERE ticket_id=$1`, ticketID)
		_, _ = db.Exec(`DELETE FROM ticket_events WHERE ticket_id=$1`, ticketID)
		_, _ = db.Exec(`DELETE FROM tickets WHERE id=$1`, ticketID)
	})
	attemptID := ticketID + "-a1"
	att := TicketAttemptRow{ID: attemptID, TicketID: ticketID, AttemptNo: 1, Status: "dispatched"}
	if err := InsertTicketAttempt(ctx, db, att); err != nil {
		t.Fatalf("首次插入: %v", err)
	}
	err := InsertTicketAttempt(ctx, db, att)
	if !errors.Is(err, ErrTicketAttemptExists) {
		t.Fatalf("重复插入应返回 ErrTicketAttemptExists（不依赖 Postgres 错误文案语言），got %v", err)
	}
}
