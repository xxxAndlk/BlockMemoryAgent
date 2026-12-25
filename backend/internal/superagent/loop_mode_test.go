package superagent

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
	_ "github.com/lib/pq"
)

func TestFreshLoopMandateRoundTrip(t *testing.T) {
	m := FreshLoopMandate("sess-1")
	var decoded map[string]string
	if err := json.Unmarshal([]byte(m), &decoded); err != nil {
		t.Fatalf("unmarshal mandate: %v", err)
	}
	row := &store.TicketRow{Mandate: []byte(m), SessionID: "other"}
	if !IsFreshLoopTicket(row) {
		t.Fatal("fresh mandate should be recognized")
	}
	if FreshLoopSessionOf(row) != "sess-1" {
		t.Fatalf("loop session = %q, want sess-1", FreshLoopSessionOf(row))
	}
	if IsFreshLoopTicket(&store.TicketRow{Mandate: []byte("{}")}) {
		t.Fatal("empty mandate must not be fresh loop")
	}
}

// TestCreateWorkerFreshLoopNoReuse 纯内存验证 create_worker 在纯净循环下：
// 禁 bot_id 复用、同名不触发 BotFindByName 而强制新建、共享项目目录而非私有目录。
func TestCreateWorkerFreshLoopNoReuse(t *testing.T) {
	created := []bot.BotSpec{}
	findByNameCalls := 0
	wd := t.TempDir()
	deps := &WorkerToolDeps{
		Owner: "u1",
		IsFreshLoopSession: func(_ context.Context, sid string) bool {
			return sid == "loop-sess"
		},
		FreshLoopWorkDir: func(_ context.Context, _ string) string { return wd },
		BotFindByName: func(_ context.Context, name string) (store.BotRow, bool, error) {
			findByNameCalls++
			return store.BotRow{ID: "bot_existing", Name: name}, true, nil
		},
		BotCreate: func(_ context.Context, spec bot.BotSpec) error {
			created = append(created, spec)
			return nil
		},
	}
	tl := &createWorkerTool{deps: deps}
	ctx := tool.WithSessionID(context.Background(), "loop-sess")

	// 1. 传 bot_id 直接拒绝，且不落库
	res := tl.Execute(ctx, map[string]any{"bot_id": "bot_existing", "name": "X", "duties": "写代码"})
	if res.Success || !strings.Contains(res.Error, "禁止通过 bot_id 复用") {
		t.Fatalf("bot_id reuse should be rejected in fresh loop, got %+v", res)
	}
	if len(created) != 0 {
		t.Fatal("rejected reuse must not create any bot")
	}

	// 2. 同名两次也建两个不同 bot_id，findByName 不被调用；work_dir 恒为共享项目目录。
	r1 := tl.Execute(ctx, map[string]any{"name": "前端工程师", "duties": "做塔防地图", "needs_workdir": true, "project_slug": "proj"})
	r2 := tl.Execute(ctx, map[string]any{"name": "前端工程师", "duties": "做炮塔", "needs_workdir": true, "project_slug": "proj"})
	if !r1.Success || !r2.Success {
		t.Fatalf("create worker failed: %+v / %+v", r1, r2)
	}
	if findByNameCalls != 0 {
		t.Fatalf("BotFindByName must not be called in fresh loop, called %d times", findByNameCalls)
	}
	if len(created) != 2 || created[0].ID == created[1].ID {
		t.Fatalf("expected 2 distinct bot ids, got %+v", created)
	}
	for _, c := range created {
		if c.ModelID != bot.ModelAuto {
			t.Errorf("default model_id = %q, want %q", c.ModelID, bot.ModelAuto)
		}
		hasSendMsg := false
		for _, tn := range c.Tools {
			if tn == "send_message" {
				hasSendMsg = true
			}
		}
		if !hasSendMsg {
			t.Errorf("send_message must be forced into worker tools: %v", c.Tools)
		}
	}
	var out1 map[string]any
	if err := json.Unmarshal([]byte(r1.Output), &out1); err != nil {
		t.Fatalf("parse output: %v", err)
	}
	if out1["work_dir"] != wd {
		t.Errorf("fresh worker work_dir = %v, want shared %q", out1["work_dir"], wd)
	}
	if out1["reused"] != false {
		t.Errorf("reused flag must be false, got %v", out1["reused"])
	}

	// 3. 非纯净会话保持同名复用旧行为（回归保护）。
	ctxNormal := tool.WithSessionID(context.Background(), "normal-sess")
	r3 := tl.Execute(ctxNormal, map[string]any{"name": "前端工程师", "duties": "普通会话"})
	if !r3.Success || findByNameCalls != 1 {
		t.Fatalf("normal session should keep name-reuse behavior: %+v findCalls=%d", r3, findByNameCalls)
	}
}

func TestReviewAndFinishRequireFreshSessionWithoutDB(t *testing.T) {
	core := newTestCore(t)
	deps := NewTicketToolDeps(core, "", nil)
	deps.IsFreshLoopSession = func(_ context.Context, sid string) bool { return sid == "loop-1" }
	ctxLoop := tool.WithSessionID(context.Background(), "loop-1")
	ctxNormal := tool.WithSessionID(context.Background(), "normal")

	// 非纯净会话 review_ticket / retire_worker / finish_loop 一律拒绝
	if r := (&reviewTicketTool{deps: deps}).Execute(ctxNormal, map[string]any{"ticket_id": "tk_1", "pass": true}); r.Success {
		t.Fatal("review_ticket must be rejected in non-fresh session")
	}
	if r := (&retireWorkerTool{deps: deps}).Execute(ctxNormal, map[string]any{"bot_id": "b1"}); r.Success {
		t.Fatal("retire_worker must be rejected in non-fresh session")
	}
	if r := (&finishLoopTool{deps: deps}).Execute(ctxNormal, map[string]any{"summary": "done"}); r.Success {
		t.Fatal("finish_loop must be rejected in non-fresh session")
	}
	// 纯净会话缺参数拒绝（nil-db 下先于 DB 校验）
	if r := (&finishLoopTool{deps: deps}).Execute(ctxLoop, map[string]any{"summary": ""}); r.Success {
		t.Fatal("empty summary must be rejected")
	}
}

// TestFreshLoopFullCyclePG 真库闭环测试：设 TICKET_TEST_PG_DSN 指向临时库时运行。
func TestFreshLoopFullCyclePG(t *testing.T) {
	dsn := os.Getenv("TICKET_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("TICKET_TEST_PG_DSN 未设置，跳过真库纯净循环测试")
	}
	ctx := context.Background()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_ = store.EnsureOutboxSchema(ctx, db)
	if err := store.EnsureTicketSchema(ctx, db); err != nil {
		t.Fatalf("ensure ticket schema: %v", err)
	}
	if err := store.EnsureBotsSchema(ctx, db); err != nil {
		t.Fatalf("ensure bots schema: %v", err)
	}

	owner := "fresh_test_owner"
	loopSid := fmt.Sprintf("sess_fresh_%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM tickets WHERE session_id=$1`, loopSid)
		_, _ = db.Exec(`DELETE FROM bots WHERE id LIKE 'bot_%' AND created_at > now() - interval '1 hour' AND name IN ('地图开发', '地图修复')`)
	})

	core := NewCore(db)
	var dispatchedBots []string
	deps := NewTicketToolDeps(core, loopSid, func(ctx context.Context, botID string) (store.BotRow, bool, error) {
		b, ok, err := store.GetBot(ctx, db, botID)
		if b == nil {
			return store.BotRow{}, ok, err
		}
		return *b, ok, err
	})
	deps.Owner = owner
	deps.IsFreshLoopSession = func(_ context.Context, sid string) bool { return sid == loopSid }
	deps.FreshLoopDefaultWorkDir = func(_ context.Context, _ string) string { return t.TempDir() }
	dispatchedRole := map[string]bool{}
	deps.BotDispatchable = func(_ context.Context, botID string) (string, bool) {
		if dispatchedRole["bot:"+botID] {
			return "", true
		}
		return "role gone", false
	}
	deps.FreshLoopRetire = func(c context.Context, botID, _ string) error {
		dispatchedRole["bot:"+botID] = false
		_, err := db.ExecContext(c, `UPDATE bots SET archived=TRUE, enabled=FALSE WHERE id=$1`, botID)
		return err
	}
	deps.Dispatch = func(_ context.Context, ticketID string) error {
		tk, err := core.Get(context.Background(), ticketID)
		if err != nil {
			return err
		}
		dispatchedBots = append(dispatchedBots, tk.BotID)
		return nil
	}
	finishedFlag := false
	deps.LoopFinished = func(_ context.Context, _ string, _ string) error {
		finishedFlag = true
		return nil
	}

	botCreate := func(c context.Context, spec bot.BotSpec) error {
		row := store.BotRow{ID: spec.ID, Owner: owner, Name: spec.Name, Duties: spec.Duties,
			Tools: `["ReadFile"]`, Enabled: true, ModelID: spec.ModelID}
		if err := store.UpsertBot(c, db, row); err != nil {
			return err
		}
		dispatchedRole["bot:"+spec.ID] = true
		return nil
	}
	wdeps := &WorkerToolDeps{
		Owner: owner, IsFreshLoopSession: deps.IsFreshLoopSession,
		FreshLoopWorkDir: deps.FreshLoopDefaultWorkDir, BotCreate: botCreate,
	}

	ctxExec := tool.WithSessionID(context.Background(), loopSid)

	// 0. 内置 Bot 不能出现在纯净循环 list_bots
	_ = store.UpsertBot(ctx, db, store.BotRow{ID: "bot_builtin_x", Owner: owner, Name: "内置", Tools: `["ReadFile"]`, Enabled: true, Builtin: true})
	deps.BotList = func(c context.Context) ([]store.BotRow, error) { return store.ListBots(c, db, owner) }

	// 1. 开单 + 造人 + 派工
	rCreate := (&createTicketTool{deps: deps}).Execute(ctxExec, map[string]any{"title": "做地图", "goal": "实现地图网格", "acceptance": "网格可渲染"})
	if !rCreate.Success {
		t.Fatalf("create ticket failed: %+v", rCreate)
	}
	tkID := mapString(t, rCreate.Output, "ticket_id")

	rWorker1 := (&createWorkerTool{deps: wdeps}).Execute(ctxExec, map[string]any{"name": "地图开发", "duties": "写地图渲染代码"})
	if !rWorker1.Success {
		t.Fatalf("create worker failed: %+v", rWorker1)
	}
	bot1 := mapString(t, rWorker1.Output, "bot_id")

	// 2. 在役但已被本循环其它单占用时不能复用——这里先验正常派工
	rAssign1 := (&assignTicketTool{deps: deps}).Execute(ctxExec, map[string]any{"ticket_id": tkID, "bot_id": bot1})
	if !rAssign1.Success {
		t.Fatalf("assign failed: %+v", rAssign1)
	}
	// 串行闸：有 running 工单时派第二张单被拒（报串行接力）。
	tk2, err := core.CreateTicket(ctx, ticket.Ticket{Owner: owner, SessionID: loopSid, Title: "做炮塔", Goal: "炮塔逻辑",
		Status: ticket.StatusBacklog, Mandate: FreshLoopMandate(loopSid)})
	if err != nil {
		t.Fatal(err)
	}
	rSerial := (&assignTicketTool{deps: deps}).Execute(ctxExec, map[string]any{"ticket_id": tk2.ID, "bot_id": "bot_unassigned_for_serial_test"})
	if rSerial.Success || !strings.Contains(rSerial.Error, "串行接力") {
		t.Fatalf("serial gate should block second concurrent ticket: %+v", rSerial)
	}
	// 推进第一张到 pending_acceptance（串行闸放行），再测 bot1 被「只跑一轮」硬门拒绝
	_, _ = core.Transition(ctx, TransitionRequest{TicketID: tkID, To: ticket.StatusRunning, Actor: ticket.ActorBot})
	_, _ = core.Transition(ctx, TransitionRequest{TicketID: tkID, To: ticket.StatusPendingAcceptance, Actor: ticket.ActorBot})
	rAssignBot1Again := (&assignTicketTool{deps: deps}).Execute(ctxExec, map[string]any{"ticket_id": tk2.ID, "bot_id": bot1})
	if rAssignBot1Again.Success || !strings.Contains(rAssignBot1Again.Error, "只跑一轮") {
		t.Fatalf("reusing bot1 on second ticket must fail with one-episode rule, got %+v", rAssignBot1Again)
	}
	// list_bots 此刻不应包含已接过单的 bot1，也不含内置 bot_builtin_x
	rList := (&listBotsTool{deps: deps}).Execute(ctxExec, map[string]any{})
	if !rList.Success || strings.Contains(rList.Output, bot1) || strings.Contains(rList.Output, "bot_builtin_x") {
		t.Fatalf("list_bots leaked used/builtin bot: %s", rList.Output)
	}

	// 模拟 bot1 交付后退役（已在上面推进到 pending_acceptance）
	_ = deps.FreshLoopRetire(ctx, bot1, "test deliver")
	dispatchedRole["bot:"+bot1] = false

	// 3. 路由验收退回 → ready、bot_id 清空、goal 含修改意见
	rReviewFail := (&reviewTicketTool{deps: deps}).Execute(ctxExec, map[string]any{
		"ticket_id": tkID, "pass": false, "note": "缺少萝卜图标绘制",
	})
	if !rReviewFail.Success {
		t.Fatalf("review pass=false failed: %+v", rReviewFail)
	}
	afterFail, _ := core.Get(ctx, tkID)
	if afterFail.Status != string(ticket.StatusReady) || afterFail.BotID != "" || !strings.Contains(afterFail.Goal, "缺少萝卜图标绘制") {
		t.Fatalf("after reject: status=%s bot=%s goal=%s", afterFail.Status, afterFail.BotID, afterFail.Goal)
	}
	// 不能 finish_loop（还有未闭环工单）
	if rFinEarly := (&finishLoopTool{deps: deps}).Execute(ctxExec, map[string]any{"summary": "做完了"}); rFinEarly.Success {
		t.Fatal("finish_loop must be rejected while tickets are not done")
	}

	// 4. 新 Bot2 接手返工并验收通过
	rWorker2 := (&createWorkerTool{deps: wdeps}).Execute(ctxExec, map[string]any{"name": "地图修复", "duties": "补萝卜图标"})
	bot2 := mapString(t, rWorker2.Output, "bot_id")
	if bot2 == bot1 {
		t.Fatal("bot2 must differ from bot1")
	}
	if r := (&assignTicketTool{deps: deps}).Execute(ctxExec, map[string]any{"ticket_id": tkID, "bot_id": bot2}); !r.Success {
		t.Fatalf("assign bot2 failed: %+v", r)
	}
	_, _ = core.Transition(ctx, TransitionRequest{TicketID: tkID, To: ticket.StatusRunning, Actor: ticket.ActorBot})
	_, _ = core.Transition(ctx, TransitionRequest{TicketID: tkID, To: ticket.StatusPendingAcceptance, Actor: ticket.ActorBot})
	_ = deps.FreshLoopRetire(ctx, bot2, "test deliver")
	rReviewPass := (&reviewTicketTool{deps: deps}).Execute(ctxExec, map[string]any{"ticket_id": tkID, "pass": true, "note": "已确认萝卜渲染"})
	if !rReviewPass.Success {
		t.Fatalf("review pass=true failed: %+v", rReviewPass)
	}
	doneRow, _ := core.Get(ctx, tkID)
	if doneRow.Status != string(ticket.StatusDone) {
		t.Fatalf("ticket should be done, got %s", doneRow.Status)
	}

	// 处理掉第二张测试单（close 后 finish_loop 应放行）
	_, _ = core.Transition(ctx, TransitionRequest{TicketID: tk2.ID, To: ticket.StatusCancelled, Actor: ticket.ActorRouter})
	if rFin := (&finishLoopTool{deps: deps}).Execute(ctxExec, map[string]any{"summary": "两张单全部闭环"}); !rFin.Success {
		t.Fatalf("finish_loop failed: %+v", rFin)
	}
	if !finishedFlag || len(dispatchedBots) != 2 {
		t.Fatalf("loop finished=%v dispatchedBots=%v", finishedFlag, dispatchedBots)
	}
}

func mapString(t *testing.T, raw string, key string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("parse tool output %q: %v", raw, err)
	}
	s, _ := m[key].(string)
	return s
}
