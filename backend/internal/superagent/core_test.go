package superagent

// core_test.go Core 的集成测试（真库）。
//
// 跑法：
//   TICKET_TEST_PG_DSN='postgres://blockmemory:blockmemory_dev@localhost:5432/blockmemory?sslmode=disable' \
//   GOTOOLCHAIN=local go test ./internal/superagent/ -run TestCore -v

import (
	"context"
	"database/sql"
	"errors"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

func openCoreTestDB(t *testing.T) *sql.DB {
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
		t.Fatalf("ping: %v", err)
	}
	if err := store.EnsureTicketSchema(context.Background(), db); err != nil {
		db.Close()
		t.Fatalf("ensure schema: %v", err)
	}
	return db
}

// coreTestBotID 测试用 Bot id：**故意不是库里任何真实 Bot**。
//
// 原因：`checkBotConcurrency` 走 `BotMaxParallel`，查不到就跳过校验。如果测试用
// 内置 Bot 的 id，同一台开发机上跑第二遍就会被上一轮没清理的在办工单卡住
//（2026-12-04 实测：「bot bot_code_assistant 并发上限 1 已满（在办 10 张）」）。
// 并发闸本身另有专门用例（会真播种一条 bot 行）。
const coreTestBotID = "bot_test_core_placeholder"

func newCoreTestTicket(t *testing.T, c *Core, status ticket.Status) *store.TicketRow {
	t.Helper()
	tk := ticket.Ticket{
		Owner: "u_core", SessionID: "s_core", Title: "内核测试", Goal: "验证状态机写入",
		Status: status, BotID: coreTestBotID, WorkDir: "/tmp/wd", ProjectKey: "/tmp/repo",
	}
	row, err := c.CreateTicket(context.Background(), tk)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Cleanup(func() {
		db := c.db
		_, _ = db.Exec(`DELETE FROM ticket_events WHERE ticket_id=$1`, row.ID)
		_, _ = db.Exec(`DELETE FROM ticket_attempts WHERE ticket_id=$1`, row.ID)
		_, _ = db.Exec(`DELETE FROM tickets WHERE id=$1`, row.ID)
	})
	return row
}

// TestCoreNotReady 未接线时明确报错，不 panic。
func TestCoreNotReady(t *testing.T) {
	c := NewCore(nil)
	if _, err := c.Transition(context.Background(), TransitionRequest{TicketID: "x", To: ticket.StatusReady, Actor: ticket.ActorCore}); !errors.Is(err, ErrCoreNotReady) {
		t.Errorf("got %v", err)
	}
	if _, err := c.CreateTicket(context.Background(), ticket.Ticket{}); !errors.Is(err, ErrCoreNotReady) {
		t.Errorf("got %v", err)
	}
}

// TestCoreCreateAndAudit 建单必须落 created 审计行。
func TestCoreCreateAndAudit(t *testing.T) {
	c := NewCore(openCoreTestDB(t))
	defer c.db.Close()
	ctx := context.Background()

	row := newCoreTestTicket(t, c, ticket.StatusBacklog)
	if row.Status != string(ticket.StatusBacklog) {
		t.Errorf("初始状态 got %s", row.Status)
	}
	if row.AttemptNo != 1 {
		t.Errorf("首次尝试号应为 1, got %d", row.AttemptNo)
	}
	events, err := c.Events(ctx, row.ID, 0, 100)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	if len(events) != 1 || events[0].Kind != "created" {
		t.Fatalf("应有 1 条 created 审计, got %+v", events)
	}
	if events[0].ToStatus != string(ticket.StatusBacklog) {
		t.Errorf("created 行应记目标状态, got %q", events[0].ToStatus)
	}
}

// TestCoreCreateValidates 建单前校验（不合法不落库）。
func TestCoreCreateValidates(t *testing.T) {
	c := NewCore(openCoreTestDB(t))
	defer c.db.Close()
	ctx := context.Background()

	// 缺 goal
	if _, err := c.CreateTicket(ctx, ticket.Ticket{Title: "只有标题"}); err == nil {
		t.Error("缺 goal 应报错")
	}
	// 深度超限在建单时就拦
	_, err := c.CreateTicket(ctx, ticket.Ticket{
		Title: "深", Goal: "太深", Depth: 9, ParentID: "p1",
	})
	if err == nil {
		t.Error("深度超限应报错")
	}
}

// TestCoreTransitionHappyPath 正常路径 backlog→ready→assigned→running。
func TestCoreTransitionHappyPath(t *testing.T) {
	c := NewCore(openCoreTestDB(t))
	defer c.db.Close()
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusBacklog)

	steps := []struct {
		to    ticket.Status
		actor ticket.ActorType
	}{
		{ticket.StatusReady, ticket.ActorCore},
		{ticket.StatusAssigned, ticket.ActorRouter},
		{ticket.StatusRunning, ticket.ActorBot},
	}
	for _, s := range steps {
		got, err := c.Transition(ctx, TransitionRequest{
			TicketID: row.ID, To: s.to, Actor: s.actor, ActorID: string(s.actor),
		})
		if err != nil {
			t.Fatalf("%s: %v", s.to, err)
		}
		if got.Status != string(s.to) {
			t.Fatalf("状态 got %s want %s", got.Status, s.to)
		}
	}
	// 审计：1 条 created + 3 条 status_changed
	events, err := c.Events(ctx, row.ID, 0, 100)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	if len(events) != 4 {
		t.Fatalf("审计条数 got %d want 4", len(events))
	}
	if events[3].FromStatus != string(ticket.StatusAssigned) || events[3].ToStatus != string(ticket.StatusRunning) {
		t.Errorf("末条审计不符: %+v", events[3])
	}
}

// TestCoreRejectsIllegalTransition 非法迁移不落库、不改状态。
func TestCoreRejectsIllegalTransition(t *testing.T) {
	c := NewCore(openCoreTestDB(t))
	defer c.db.Close()
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusRunning)

	// running→done 必须经 pending_acceptance
	if _, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusDone, Actor: ticket.ActorHuman,
	}); !errors.Is(err, ticket.ErrIllegalTransition) {
		t.Errorf("应 ErrIllegalTransition, got %v", err)
	}
	got, gerr := c.Get(ctx, row.ID)
	if gerr != nil {
		t.Fatalf("get: %v", gerr)
	}
	if got.Status != string(ticket.StatusRunning) {
		t.Errorf("被拒后状态被改: %s", got.Status)
	}
	// 审计不该有 status_changed
	events, err := c.Events(ctx, row.ID, 0, 100)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	for _, ev := range events {
		if ev.Kind == "status_changed" {
			t.Error("被拒的迁移不该留下 status_changed 审计")
		}
	}
}

// TestCoreActorGuard 发起方限制穿透到 Core（不是只在 ticket 层生效）。
func TestCoreActorGuard(t *testing.T) {
	c := NewCore(openCoreTestDB(t))
	defer c.db.Close()
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusReady)

	// Bot 不能自派
	if _, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusAssigned, Actor: ticket.ActorBot,
	}); err == nil {
		t.Error("Bot 自派应被拒")
	}
	// Router 可以
	if _, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusAssigned, Actor: ticket.ActorRouter,
	}); err != nil {
		t.Errorf("Router 派工应允许: %v", err)
	}
}

// TestCoreReturnIncrementsAttempt 退回返工走 Core 也要 attempt_no+1 并清预算。
func TestCoreReturnIncrementsAttempt(t *testing.T) {
	c := NewCore(openCoreTestDB(t))
	defer c.db.Close()
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusPendingAcceptance)

	// 先把提问计数抬高
	if _, err := c.db.Exec(`UPDATE tickets SET ask_count=3, last_error='上次失败' WHERE id=$1`, row.ID); err != nil {
		t.Fatalf("prep: %v", err)
	}
	got, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusReady, Actor: ticket.ActorHuman,
		ActorID: "human", Note: "标题要改成规格书",
	})
	if err != nil {
		t.Fatalf("退回返工: %v", err)
	}
	if got.AttemptNo != 2 {
		t.Errorf("attempt_no 应 → 2, got %d", got.AttemptNo)
	}
	if got.AskCount != 0 {
		t.Errorf("提问计数应清零, got %d", got.AskCount)
	}
	if got.LastError != "" {
		t.Errorf("错误应清空, got %q", got.LastError)
	}
	// 审计里要能看到"第 2 次尝试"
	events, err := c.Events(ctx, row.ID, 0, 100)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	last := events[len(events)-1]
	if last.Detail == nil {
		t.Fatal("退回返工应带 detail")
	}
	if !strings.Contains(string(last.Detail), "第 2 次尝试") {
		t.Errorf("detail 应含尝试号: %s", last.Detail)
	}
	if !strings.Contains(string(last.Detail), "标题要改成规格书") {
		t.Errorf("detail 应含调用方理由: %s", last.Detail)
	}
}

// TestCoreAskBudget 提问预算耗尽时拒绝进 waiting_human。
func TestCoreAskBudget(t *testing.T) {
	c := NewCore(openCoreTestDB(t), WithLimits(ticket.Limits{AskBudget: 2, MaxDepth: 3}))
	defer c.db.Close()
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusRunning)

	// 预算内
	if _, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusWaitingHuman, Actor: ticket.ActorBot,
	}); err != nil {
		t.Fatalf("首次提问应允许: %v", err)
	}
	// 人工答复后回到 running，并把计数推到上限
	if _, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusRunning, Actor: ticket.ActorHuman, ActorID: "human",
	}); err != nil {
		t.Fatalf("答复: %v", err)
	}
	if _, err := c.db.Exec(`UPDATE tickets SET ask_count=2 WHERE id=$1`, row.ID); err != nil {
		t.Fatalf("prep: %v", err)
	}
	// 超预算应拒
	_, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusWaitingHuman, Actor: ticket.ActorBot,
	})
	if err == nil {
		t.Fatal("预算耗尽应拒绝")
	}
	if !strings.Contains(err.Error(), "ask budget") {
		t.Errorf("错误应说明预算: %v", err)
	}
	// 改走 awaiting_router 应允许（这是预设计的逃生通道）
	if _, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusAwaitingRouter, Actor: ticket.ActorBot,
	}); err != nil {
		t.Errorf("触限上报应允许: %v", err)
	}
}

// TestCoreGetMissing 不存在的工单。
func TestCoreGetMissing(t *testing.T) {
	c := NewCore(openCoreTestDB(t))
	defer c.db.Close()
	if _, err := c.Get(context.Background(), "tk_definitely_missing"); !errors.Is(err, store.ErrTicketNotFound) {
		t.Errorf("got %v", err)
	}
	if _, err := c.Transition(context.Background(), TransitionRequest{
		TicketID: "tk_definitely_missing", To: ticket.StatusReady, Actor: ticket.ActorCore,
	}); !errors.Is(err, store.ErrTicketNotFound) {
		t.Errorf("got %v", err)
	}
}

// TestCoreConcurrentTransition 并发迁移同一工单：只能有一个成功，
// 其余收到非法迁移或冲突错误——**绝不能两个都成功**（否则状态会倒退）。
func TestCoreConcurrentTransition(t *testing.T) {
	db := openCoreTestDB(t)
	c := NewCore(db)
	defer db.Close()
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusReady)

	const n = 6
	var wg sync.WaitGroup
	errCh := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// 六个 goroutine 都想把它推到 assigned
			_, err := c.Transition(ctx, TransitionRequest{
				TicketID: row.ID, To: ticket.StatusAssigned, Actor: ticket.ActorRouter, ActorID: "router",
			})
			errCh <- err
		}()
	}
	wg.Wait()
	close(errCh)

	success := 0
	for err := range errCh {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Errorf("并发派工应恰好 1 次成功, got %d", success)
	}
	got, err := c.Get(ctx, row.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != string(ticket.StatusAssigned) {
		t.Errorf("最终状态 got %s", got.Status)
	}
	// 审计里 status_changed 也应恰好 1 条
	events, err := c.Events(ctx, row.ID, 0, 100)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	changed := 0
	for _, ev := range events {
		if ev.Kind == "status_changed" {
			changed++
		}
	}
	if changed != 1 {
		t.Errorf("status_changed 审计应恰好 1 条, got %d", changed)
	}
}

// TestCoreAppendEventAndList 非状态类事件追加与增量读。
func TestCoreAppendEventAndList(t *testing.T) {
	c := NewCore(openCoreTestDB(t))
	defer c.db.Close()
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusRunning)

	// 基准必须在追加**之前**读：建单已落一条 created，把它排除掉才能断言"本轮新增几条"。
	base, err := c.Events(ctx, row.ID, 0, 100)
	if err != nil {
		t.Fatalf("baseline events: %v", err)
	}

	for i := 0; i < 3; i++ {
		if err := c.AppendEvent(ctx, store.TicketEventRow{
			TicketID: row.ID, Kind: "message", ActorType: "bot", ActorID: "bot_x",
		}); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	// 空 kind 必须报错（否则审计行无法分类）
	if err := c.AppendEvent(ctx, store.TicketEventRow{TicketID: row.ID}); err == nil {
		t.Error("空 kind 应报错")
	}
	// 非空 kind 一律可落（不做枚举限制：审计可以记任意类型）
	if err := c.AppendEvent(ctx, store.TicketEventRow{TicketID: row.ID, Kind: "run"}); err != nil {
		t.Errorf("非空 kind 应可追加: %v", err)
	}

	all, err := c.Events(ctx, row.ID, 0, 100)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	if got, want := len(all)-len(base), 4; got != want { // 3 message + 1 run
		t.Errorf("新增事件 got %d want %d", got, want)
	}
	// 增量拉取：从最后一条的 seq 往后应无新行
	lastSeq := all[len(all)-1].Seq
	tail, err := c.Events(ctx, row.ID, lastSeq, 100)
	if err != nil {
		t.Fatalf("增量: %v", err)
	}
	if len(tail) != 0 {
		t.Errorf("末尾之后应无事件, got %d", len(tail))
	}
	// 从第一条之后拉应拿到除首条外的全部
	rest, err := c.Events(ctx, row.ID, all[0].Seq, 100)
	if err != nil {
		t.Fatalf("增量: %v", err)
	}
	if len(rest) != len(all)-1 {
		t.Errorf("增量拉取 got %d want %d", len(rest), len(all)-1)
	}
}

// TestCoreAllowedNext 可达目标透传。
func TestCoreAllowedNext(t *testing.T) {
	c := NewCore(nil)
	next := c.AllowedNext(ticket.StatusRunning)
	if len(next) == 0 {
		t.Error("running 应有可达目标")
	}
	if got := c.AllowedNext(ticket.StatusDone); got != nil {
		t.Errorf("终态应无出边, got %v", got)
	}
}

// TestWithinDir 群边界目录判定（batch B6）：同目录算内；前缀相像的兄弟目录不算。
func TestWithinDir(t *testing.T) {
	base := t.TempDir()
	cases := []struct {
		parent, child string
		want          bool
	}{
		{base, base, true},
		{base, base + string(os.PathSeparator) + "sub", true},
		{base, base + "-other", false}, // 前缀相同但不是子目录（字符串比较的经典误判）
		{base, base + string(os.PathSeparator) + "sub" + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "..", false},
		{"", base, false},
		{base, "", false},
	}
	for _, c := range cases {
		got, err := withinDir(c.parent, c.child)
		if err != nil || got != c.want {
			t.Fatalf("withinDir(%q,%q)=%v,%v want %v", c.parent, c.child, got, err, c.want)
		}
	}
}

// TestCoreCreateTicketGroupBoundary 群边界（batch B6）：目录默认取群目录、群外目录拒绝、群不存在拒绝。
func TestCoreCreateTicketGroupBoundary(t *testing.T) {
	c := NewCore(openCoreTestDB(t))
	defer c.db.Close()
	ctx := context.Background()
	if err := store.EnsureBotGroupSchema(ctx, c.db); err != nil {
		t.Fatalf("group schema: %v", err)
	}
	groupDir := t.TempDir()
	groupID := ticket.NewID()
	// Owner 必须与工单 owner 一致：CreateTicket 按 (owner, group_id) 查群，
	// 少了 owner 会得到「group not found」——这不是群不存在，是归属不匹配。
	if err := store.InsertBotGroup(ctx, c.db, store.BotGroupRow{
		ID: groupID, Owner: "u_core", Name: "群边界测试", WorkDir: groupDir,
	}); err != nil {
		t.Fatalf("insert group: %v", err)
	}
	t.Cleanup(func() {
		_, _ = c.db.Exec(`DELETE FROM tickets WHERE group_id=$1`, groupID)
		_, _ = c.db.Exec(`DELETE FROM bot_groups WHERE id=$1`, groupID)
	})

	tk := ticket.Ticket{
		Owner: "u_core", SessionID: "s_core", GroupID: groupID,
		Title: "群里的一张单", Goal: "验证目录边界", Status: ticket.StatusBacklog,
	}
	row, err := c.CreateTicket(ctx, tk)
	if err != nil {
		t.Fatalf("create in group: %v", err)
	}
	if row.WorkDir != groupDir {
		t.Fatalf("WorkDir 应回落群目录 %q, got %q", groupDir, row.WorkDir)
	}

	outside := t.TempDir()
	out := tk
	out.WorkDir = outside
	if _, err := c.CreateTicket(ctx, out); err == nil {
		t.Fatal("群外目录必须拒绝")
	}

	missing := tk
	missing.GroupID = "g_no_such"
	if _, err := c.CreateTicket(ctx, missing); err == nil {
		t.Fatal("群不存在必须拒绝")
	}

	// 更新目录同样受约束。
	if err := c.UpdateTicketFields(ctx, row.ID, map[string]any{"work_dir": outside}); err == nil {
		t.Fatal("更新到群外目录必须拒绝")
	}
	if err := c.UpdateTicketFields(ctx, row.ID, map[string]any{"work_dir": groupDir + string(os.PathSeparator) + "sub"}); err != nil {
		t.Fatalf("群内收窄目录应允许: %v", err)
	}
}

// randomSuffix 生成测试用唯一后缀（owner/群 id 隔离，避免上一轮残留干扰）。
func randomSuffix(t *testing.T) string {
	t.Helper()
	return strings.ToLower(strconv.FormatUint(uint64(time.Now().UnixNano())+uint64(rand.Int63n(1000)), 36))
}

// 状态播报（C2 事件档）：建单与每次迁移都要播一次，带 from/to 与接单 Bot。
//
// 为什么必须测：群页的即时刷新完全依赖它。播报丢了不会报错——工单照常迁移，
// 只是页面要等下一次轮询才更新，属于"静默降级"，线上很难发现。
func TestCoreEmitsStatusEvents(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_ev_" + randomSuffix(t)
	groupID := "g_ev_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	var got []TicketStatusEvent
	core.SetStatusObserver(func(_ context.Context, ev TicketStatusEvent) { got = append(got, ev) })

	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_ev", GroupID: groupID, Title: "播报", Goal: "x",
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	if len(got) != 1 || !got[0].Created || got[0].To != string(ticket.StatusBacklog) {
		t.Fatalf("建单应播一条 created 事件，got %+v", got)
	}
	if got[0].SessionID != "s_ev" || got[0].GroupID != groupID || got[0].Title != "播报" {
		t.Errorf("播报应带会话/群/标题，got %+v", got[0])
	}

	if _, err := core.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusReady, Actor: ticket.ActorRouter, ActorID: "router",
	}); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	last := got[len(got)-1]
	if last.From != string(ticket.StatusBacklog) || last.To != string(ticket.StatusReady) {
		t.Errorf("迁移播报 from/to 不对: %+v", last)
	}

	// 非法迁移不播报（状态没变就没有"变化"可播）。
	before := len(got)
	if _, err := core.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusDone, Actor: ticket.ActorHuman, ActorID: "human",
	}); err == nil {
		t.Fatal("ready → done 应被状态机拒")
	}
	if len(got) != before {
		t.Errorf("被拒的迁移不该播报，多出 %d 条", len(got)-before)
	}
}

// 播报 panic 不能外溢到迁移本身：观察者是 UI 通道，不能让它把业务搞挂。
func TestCoreStatusObserverPanicIsContained(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_pk_" + randomSuffix(t)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})
	core.SetStatusObserver(func(context.Context, TicketStatusEvent) { panic("boom") })
	if _, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_pk", Title: "崩", Goal: "x",
	}); err != nil {
		t.Fatalf("观察者 panic 不该让建单失败: %v", err)
	}
}
