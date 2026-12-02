package store

// tickets_test.go 工单三表的真库测试。
//
// 跑法（PG 未起时自动 skip）：
//   TICKET_TEST_PG_DSN='postgres://blockmemory:blockmemory_dev@localhost:5432/blockmemory?sslmode=disable' \
//   GOTOOLCHAIN=local go test ./internal/store/ -run TestTickets -v

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

func openTicketTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TICKET_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("TICKET_TEST_PG_DSN 未设置，跳过真库测试")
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
	if err := EnsureTicketSchema(context.Background(), db); err != nil {
		db.Close()
		t.Fatalf("ensure schema: %v", err)
	}
	return db
}

func newTestTicket(t *testing.T, db *sql.DB, status string) TicketRow {
	t.Helper()
	row := TicketRow{
		ID:    "tk_test_" + t.Name() + "_" + time.Now().Format("150405.000000000"),
		Owner: "u_test", SessionID: "s_test", Title: "标题", Goal: "目标",
		Status: status, BotID: "bot_code_assistant", WorkDir: "/tmp/wd", ProjectKey: "/tmp/repo",
	}
	if err := InsertTicket(context.Background(), db, row); err != nil {
		t.Fatalf("insert ticket: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM ticket_events WHERE ticket_id=$1`, row.ID)
		_, _ = db.Exec(`DELETE FROM ticket_attempts WHERE ticket_id=$1`, row.ID)
		_, _ = db.Exec(`DELETE FROM tickets WHERE id=$1`, row.ID)
	})
	return row
}

func TestTicketsSchemaIdempotent(t *testing.T) {
	db := openTicketTestDB(t)
	defer db.Close()
	for i := 0; i < 2; i++ {
		if err := EnsureTicketSchema(context.Background(), db); err != nil {
			t.Fatalf("第 %d 次 ensure: %v", i+1, err)
		}
	}
}

func TestTicketsInsertGetList(t *testing.T) {
	db := openTicketTestDB(t)
	defer db.Close()
	ctx := context.Background()
	row := newTestTicket(t, db, "ready")

	got, err := GetTicket(ctx, db, row.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Title != "标题" || got.Status != "ready" || got.AttemptNo != 1 {
		t.Errorf("字段不符: %+v", got)
	}
	if got.ProjectKey != "/tmp/repo" {
		t.Errorf("project_key got %q", got.ProjectKey)
	}

	list, err := ListTickets(ctx, db, ListTicketsFilter{SessionID: "s_test", Limit: 100})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	found := false
	for _, x := range list {
		if x.ID == row.ID {
			found = true
		}
	}
	if !found {
		t.Error("列表中应含新工单")
	}

	// 按状态过滤
	ready, err := ListTickets(ctx, db, ListTicketsFilter{SessionID: "s_test", Statuses: []string{"ready"}, Limit: 100})
	if err != nil {
		t.Fatalf("list by status: %v", err)
	}
	for _, x := range ready {
		if x.Status != "ready" {
			t.Errorf("过滤失效: %+v", x)
		}
	}

	// 不存在
	if _, err := GetTicket(ctx, db, "tk_nope"); !errors.Is(err, ErrTicketNotFound) {
		t.Errorf("应返回 ErrTicketNotFound, got %v", err)
	}
}

// TestTicketsTransitionCAS 乐观 CAS：期望状态不符时必须报冲突，且不改库。
func TestTicketsTransitionCAS(t *testing.T) {
	db := openTicketTestDB(t)
	defer db.Close()
	ctx := context.Background()
	row := newTestTicket(t, db, "ready")

	// 正常迁移
	if err := TransitionTicket(ctx, db, TransitionInput{
		TicketID: row.ID, ExpectedStatus: "ready", To: "assigned",
		ActorType: "router", ActorID: "router", AttemptNo: 1, AskCount: 0,
		Note: "派工",
	}); err != nil {
		t.Fatalf("首次迁移: %v", err)
	}
	got, _ := GetTicket(ctx, db, row.ID)
	if got.Status != "assigned" {
		t.Fatalf("状态应为 assigned, got %s", got.Status)
	}

	// 用过期状态再迁一次 → 冲突
	err := TransitionTicket(ctx, db, TransitionInput{
		TicketID: row.ID, ExpectedStatus: "ready", To: "running",
		ActorType: "bot", ActorID: "bot", AttemptNo: 1,
	})
	if !errors.Is(err, ErrTicketConflict) {
		t.Fatalf("应返回 ErrTicketConflict, got %v", err)
	}
	// 冲突时库不得被改
	got2, _ := GetTicket(ctx, db, row.ID)
	if got2.Status != "assigned" {
		t.Errorf("冲突后状态被改: %s", got2.Status)
	}

	// 审计行要有两条：一条 status_changed
	events, err := ListTicketEvents(ctx, db, row.ID, 0, 100)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(events) < 1 {
		t.Fatalf("应有审计行, got %d", len(events))
	}
	if events[0].Kind != "status_changed" || events[0].FromStatus != "ready" || events[0].ToStatus != "assigned" {
		t.Errorf("审计行不符: %+v", events[0])
	}
	if events[0].ActorType != "router" {
		t.Errorf("发起方不符: %+v", events[0])
	}
}

// TestTicketsTransitionNotFound 不存在的工单迁移返回 ErrTicketNotFound。
func TestTicketsTransitionNotFound(t *testing.T) {
	db := openTicketTestDB(t)
	defer db.Close()
	err := TransitionTicket(context.Background(), db, TransitionInput{
		TicketID: "tk_missing", ExpectedStatus: "ready", To: "assigned", AttemptNo: 1,
	})
	if !errors.Is(err, ErrTicketNotFound) {
		t.Errorf("got %v", err)
	}
}

// TestTicketsEventSeqMonotonic seq 必须从 1 开始逐条 +1，永不清零。
func TestTicketsEventSeqMonotonic(t *testing.T) {
	db := openTicketTestDB(t)
	defer db.Close()
	ctx := context.Background()
	row := newTestTicket(t, db, "ready")

	for i := 0; i < 5; i++ {
		if err := AppendTicketEvent(ctx, db, TicketEventRow{
			TicketID: row.ID, Kind: "message", ActorType: "bot", ActorID: "bot_x",
		}); err != nil {
			t.Fatalf("append #%d: %v", i, err)
		}
	}
	events, err := ListTicketEvents(ctx, db, row.ID, 0, 100)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(events) != 5 {
		t.Fatalf("应有 5 条, got %d", len(events))
	}
	for i, ev := range events {
		want := int64(i + 1)
		if ev.Seq != want {
			t.Errorf("第 %d 条 seq=%d want %d", i, ev.Seq, want)
		}
	}
	// 增量拉取
	tail, err := ListTicketEvents(ctx, db, row.ID, 3, 100)
	if err != nil {
		t.Fatalf("增量: %v", err)
	}
	if len(tail) != 2 || tail[0].Seq != 4 {
		t.Errorf("增量拉取不符: %+v", tail)
	}
}

// TestTicketsEventSeqConcurrent 并发追加不得丢事件、不得撞 seq。
// 这是 append-only 底账的核心保证：宁可重试，不可静默丢行。
func TestTicketsEventSeqConcurrent(t *testing.T) {
	db := openTicketTestDB(t)
	defer db.Close()
	ctx := context.Background()
	row := newTestTicket(t, db, "ready")

	const n = 12
	var wg sync.WaitGroup
	// 用 channel 收集结果而不是共享切片：每个 goroutine 只写自己的 channel 消息，
	// 没有任何共享可写状态，从结构上排除竞争（共享切片按索引写入虽安全，但依赖约定）。
	errCh := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errCh <- AppendTicketEvent(ctx, db, TicketEventRow{
				TicketID: row.ID, Kind: "message", ActorType: "bot", ActorID: "bot_c",
			})
		}()
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		if err != nil {
			t.Errorf("并发追加失败: %v", err)
		}
	}
	events, err := ListTicketEvents(ctx, db, row.ID, 0, 100)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(events) != n {
		t.Fatalf("并发追加丢事件：应有 %d 条, got %d", n, len(events))
	}
	seen := map[int64]bool{}
	for _, ev := range events {
		if seen[ev.Seq] {
			t.Errorf("seq 重复: %d", ev.Seq)
		}
		seen[ev.Seq] = true
	}
}

// TestTicketsAttempts 尝试表：唯一约束 + 收尾 + 只标不删。
func TestTicketsAttempts(t *testing.T) {
	db := openTicketTestDB(t)
	defer db.Close()
	ctx := context.Background()
	row := newTestTicket(t, db, "running")

	a1 := TicketAttemptRow{ID: row.ID + "_a1", TicketID: row.ID, AttemptNo: 1,
		BotID: row.BotID, SeedGoal: "原目标"}
	if err := InsertTicketAttempt(ctx, db, a1); err != nil {
		t.Fatalf("insert attempt: %v", err)
	}
	// 同工单同尝试号重复插入应失败
	dup := a1
	dup.ID = row.ID + "_a1_dup"
	if err := InsertTicketAttempt(ctx, db, dup); err == nil {
		t.Error("重复 attempt_no 应报错")
	}

	if err := AttachAttemptAgent(ctx, db, a1.ID, "agent_42"); err != nil {
		t.Fatalf("attach: %v", err)
	}
	if err := FinishTicketAttempt(ctx, db, a1.ID, "done", "做完了", 1234); err != nil {
		t.Fatalf("finish: %v", err)
	}

	list, err := ListTicketAttempts(ctx, db, row.ID)
	if err != nil {
		t.Fatalf("list attempts: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("got %d", len(list))
	}
	got := list[0]
	if got.AgentID != "agent_42" || got.Status != "done" || got.SpentTokens != 1234 {
		t.Errorf("尝试字段不符: %+v", got)
	}
	if got.FinishedAt == nil {
		t.Error("finished_at 应已写")
	}
	// 第二次尝试（返工）
	a2 := TicketAttemptRow{ID: row.ID + "_a2", TicketID: row.ID, AttemptNo: 2, BotID: row.BotID}
	if err := InsertTicketAttempt(ctx, db, a2); err != nil {
		t.Fatalf("第二次尝试: %v", err)
	}
	list, _ = ListTicketAttempts(ctx, db, row.ID)
	if len(list) != 2 {
		t.Errorf("旧尝试应留档（只标不删）, got %d", len(list))
	}
	if list[0].AttemptNo != 2 {
		t.Errorf("应按 attempt_no 降序, got %d", list[0].AttemptNo)
	}
}

// TestTicketsCounters 计数器累加（提问计数、token 消耗）。
func TestTicketsCounters(t *testing.T) {
	db := openTicketTestDB(t)
	defer db.Close()
	ctx := context.Background()
	row := newTestTicket(t, db, "running")

	if err := AddTicketAskCount(ctx, db, row.ID, 2); err != nil {
		t.Fatalf("ask count: %v", err)
	}
	if err := AddTicketSpent(ctx, db, row.ID, 5000); err != nil {
		t.Fatalf("spent: %v", err)
	}
	got, _ := GetTicket(ctx, db, row.ID)
	if got.AskCount != 2 {
		t.Errorf("ask_count got %d", got.AskCount)
	}
	if got.SpentTokens != 5000 {
		t.Errorf("spent got %d", got.SpentTokens)
	}
	// 负数不应把计数压到 < 0
	if err := AddTicketAskCount(ctx, db, row.ID, -10); err != nil {
		t.Fatalf("负数: %v", err)
	}
	got, _ = GetTicket(ctx, db, row.ID)
	if got.AskCount != 0 {
		t.Errorf("应夹到 0, got %d", got.AskCount)
	}
}

// TestTicketsArchive 归档后查不到，行仍在（append-only）。
func TestTicketsArchive(t *testing.T) {
	db := openTicketTestDB(t)
	defer db.Close()
	ctx := context.Background()
	row := newTestTicket(t, db, "done")

	if err := ArchiveTicket(ctx, db, row.ID); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if _, err := GetTicket(ctx, db, row.ID); !errors.Is(err, ErrTicketNotFound) {
		t.Errorf("归档后应查不到, got %v", err)
	}
	var archived bool
	if err := db.QueryRow(`SELECT archived FROM tickets WHERE id=$1`, row.ID).Scan(&archived); err != nil {
		t.Fatalf("行应保留: %v", err)
	}
	if !archived {
		t.Error("archived 应为 true")
	}
	if err := ArchiveTicket(ctx, db, row.ID); !errors.Is(err, ErrTicketNotFound) {
		t.Errorf("重复归档应 ErrTicketNotFound, got %v", err)
	}
}

// TestTicketExtendedColumns 工单表补齐的「来源与契约」列：开单时写入、能读回。
//
// 为什么这些列必须现在补（而不是"用到再说"）：它们都不是可推导量——
// thread_id 决定消息归到哪条线程；origin/source_ref 决定一张工单从哪来
// （群 / 私聊 / 定时 / 子工单）；risk 决定要不要人审；budget_tokens 与
// deadline_at 是预算和超时的判据；mandate 是**开单那一刻的授权快照**
// （事后补写就失去了"当时授了什么权"的意义）；contract_id 关联 workflow 契约。
// 工单一旦跑起来再补列，这些值对存量行永远是空，历史就断档了。
//
// 三类列的可写性不同，测试按类分开断言：
//   - 开单时写一次：thread_id / origin / source_ref / risk / mandate / contract_id
//   - 可打补丁（计划字段）：priority / budget_tokens / deadline_at
//   - 只能由 Core 维护：waiting_on（随状态迁移变）
func TestTicketExtendedColumns(t *testing.T) {
	db := openTicketTestDB(t)
	ctx := context.Background()
	deadline := time.Now().Add(2 * time.Hour).Truncate(time.Second)

	row := TicketRow{
		ID: "tk_ext_" + time.Now().Format("150405.000000000"), Owner: "u_test",
		SessionID: "s_test", Title: "标题", Goal: "目标", Status: "ready",
		BotID: "bot_code_assistant", WorkDir: "/tmp/wd", ProjectKey: "/tmp/repo",
		ThreadID: "th_1", Origin: "group", SourceRef: "evt_123", Risk: "high",
		Mandate:    json.RawMessage(`{"tools":["WriteFile"],"trust":"approve"}`),
		ContractID: "ct_1",
	}
	if err := InsertTicket(ctx, db, row); err != nil {
		t.Fatalf("insert ticket with extended columns: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM ticket_attempts WHERE ticket_id=$1`, row.ID)
		_, _ = db.Exec(`DELETE FROM ticket_events WHERE ticket_id=$1`, row.ID)
		_, _ = db.Exec(`DELETE FROM tickets WHERE id=$1`, row.ID)
	})

	got, err := GetTicket(ctx, db, row.ID)
	if err != nil {
		t.Fatalf("get ticket: %v", err)
	}
	for _, c := range []struct{ name, got, want string }{
		{"thread_id", got.ThreadID, "th_1"},
		{"origin", got.Origin, "group"},
		{"source_ref", got.SourceRef, "evt_123"},
		{"risk", got.Risk, "high"},
		{"contract_id", got.ContractID, "ct_1"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	// mandate 是 JSONB：比对语义而非字节（PG 会重排空白与键序）。
	var mandate map[string]any
	if err := json.Unmarshal(got.Mandate, &mandate); err != nil {
		t.Fatalf("mandate 不是合法 JSON: %v (%s)", err, got.Mandate)
	}
	if mandate["trust"] != "approve" {
		t.Errorf("mandate.trust = %v, want approve", mandate["trust"])
	}

	// 计划字段：可在建单后调整（优先级、预算、截止时间）。
	if err := UpdateTicketFields(ctx, db, row.ID, map[string]any{
		"priority": 7, "budget_tokens": int64(120000), "deadline_at": deadline,
	}); err != nil {
		t.Fatalf("update planning fields: %v", err)
	}
	got, err = GetTicket(ctx, db, row.ID)
	if err != nil {
		t.Fatalf("re-get ticket: %v", err)
	}
	if got.Priority != 7 || got.BudgetTokens != 120000 {
		t.Errorf("priority=%d budget=%d, want 7 / 120000", got.Priority, got.BudgetTokens)
	}
	if got.DeadlineAt == nil || !got.DeadlineAt.Equal(deadline) {
		t.Errorf("deadline_at = %v, want %v", got.DeadlineAt, deadline)
	}

	// waiting_on 由 Core 随状态迁移维护，不走通用补丁。
	if err := SetTicketWaitingOn(ctx, db, row.ID, "human"); err != nil {
		t.Fatalf("set waiting_on: %v", err)
	}
	if got, _ = GetTicket(ctx, db, row.ID); got.WaitingOn != "human" {
		t.Errorf("waiting_on = %q, want human", got.WaitingOn)
	}
}

// TestTicketExtendedColumns_Defaults 不写这些列时必须是干净的默认值，不是脏值。
func TestTicketExtendedColumns_Defaults(t *testing.T) {
	db := openTicketTestDB(t)
	row := newTestTicket(t, db, "backlog")
	got, err := GetTicket(context.Background(), db, row.ID)
	if err != nil {
		t.Fatalf("get plain ticket: %v", err)
	}
	if got.Origin != "" {
		t.Errorf("默认 origin = %q，期望空（来源必须显式标注，不猜）", got.Origin)
	}
	if got.Risk != "low" {
		t.Errorf("默认 risk = %q，期望 low", got.Risk)
	}
	if got.Priority != 0 || got.BudgetTokens != 0 || got.ContractID != "" || got.ThreadID != "" {
		t.Errorf("默认应为零值，得到 priority=%d budget=%d contract=%q thread=%q",
			got.Priority, got.BudgetTokens, got.ContractID, got.ThreadID)
	}
	if got.DeadlineAt != nil {
		t.Errorf("deadline_at 默认应为 NULL，得到 %v", got.DeadlineAt)
	}
	if string(got.Mandate) != "{}" {
		t.Errorf("mandate 默认应为 {}，得到 %s", got.Mandate)
	}
}

// TestTicketExtendedColumns_StatusNotPatchable 状态、计数与来源列不得经通用补丁改。
//
// status / attempt_no / ask_count / spent_tokens 由状态机与执行器维护：绕过去改
// spent_tokens 就能把预算闸门关掉，改 status 就绕过了 ticket.Apply 的迁移校验与审计行。
// group_id / origin / mandate 是"开单时的事实"：事后改会让已发生的派工、成员校验与
// 授权快照对不上。
func TestTicketExtendedColumns_StatusNotPatchable(t *testing.T) {
	db := openTicketTestDB(t)
	ctx := context.Background()
	row := newTestTicket(t, db, "ready")
	for _, col := range []string{
		"status", "attempt_no", "ask_count", "spent_tokens",
		"group_id", "origin", "mandate", "waiting_on", "thread_id",
	} {
		err := UpdateTicketFields(ctx, db, row.ID, map[string]any{col: "x"})
		if err == nil {
			t.Errorf("列 %q 竟然允许经 UpdateTicketFields 修改（应由开单方或状态机维护）", col)
		}
	}
}

// TestTicketExtendedColumns_ListByGroup 群维度的工单检索：会话重建后仍要能按群列出。
func TestTicketExtendedColumns_ListByGroup(t *testing.T) {
	db := openTicketTestDB(t)
	ctx := context.Background()
	row := newTestTicket(t, db, "running")
	gid := "grp_" + row.ID
	if err := SetTicketGroup(ctx, db, row.ID, gid); err != nil {
		t.Fatalf("set group_id: %v", err)
	}
	rows, err := ListTickets(ctx, db, ListTicketsFilter{GroupID: gid})
	if err != nil {
		t.Fatalf("list by group: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != row.ID {
		t.Fatalf("按群列出得到 %d 行, 期望恰好 1 行 %s", len(rows), row.ID)
	}
	if other, err := ListTickets(ctx, db, ListTicketsFilter{GroupID: "grp_nope"}); err != nil {
		t.Fatalf("list other group: %v", err)
	} else if len(other) != 0 {
		t.Errorf("不存在的群应返回 0 行，得到 %d", len(other))
	}
}
