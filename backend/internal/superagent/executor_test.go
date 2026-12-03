package superagent

// executor_test.go 执行器测试。
//
// 两类：真库测试（跑完整状态机与 attempt 落库）与纯函数测试（拼种子、截断）。
// 跑法同 core_test.go：设 TICKET_TEST_PG_DSN。

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/team"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// fakeDispatcher 记录收到的 AutoTaskSpec，可配置返回错误。
type fakeDispatcher struct {
	mu    sync.Mutex
	specs []team.AutoTaskSpec
	err   error
	// agentID 返回值，默认 "agent_fake"
	agentID string
}

func (f *fakeDispatcher) DispatchWorkerTask(_ context.Context, spec team.AutoTaskSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.specs = append(f.specs, spec)
	if f.err != nil {
		return "", f.err
	}
	id := f.agentID
	if id == "" {
		id = "agent_fake"
	}
	return id, nil
}

func (f *fakeDispatcher) last() (team.AutoTaskSpec, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.specs) == 0 {
		return team.AutoTaskSpec{}, false
	}
	return f.specs[len(f.specs)-1], true
}

func (f *fakeDispatcher) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.specs)
}

// fakeRoster 最小 Bot 名册。
type fakeRoster struct {
	bots map[string]bot.BotSpec
}

func (r *fakeRoster) Get(id string) (*bot.BotSpec, bool) {
	s, ok := r.bots[id]
	if !ok || !s.Enabled {
		return nil, false
	}
	return &s, true
}
func (r *fakeRoster) List() []bot.BotSpec    { return nil }
func (r *fakeRoster) Enabled() []bot.BotSpec { return nil }
func (r *fakeRoster) Reload(context.Context) error {
	return nil
}
func (r *fakeRoster) Put(bot.BotSpec) {}
func (r *fakeRoster) Remove(string)   {}

func newTestExecutor(t *testing.T, roster bot.Roster) (*Executor, *Core, *fakeDispatcher) {
	t.Helper()
	c := NewCore(openCoreTestDB(t))
	t.Cleanup(func() { c.db.Close() })
	d := &fakeDispatcher{}
	var opts []ExecutorOption
	if roster != nil {
		opts = append(opts, func(e *Executor) { e.roster = roster })
	}
	return NewExecutor(c, d, roster, opts...), c, d
}

func makeBotRoster() *fakeRoster {
	return &fakeRoster{bots: map[string]bot.BotSpec{
		"bot_ok": {ID: "bot_ok", Name: "代码小匠",
			Duties: "写实现，改完自己验证。", Description: "写实现的人",
			Tools: []string{"ReadFile", "WriteFile"}, Enabled: true},
		"bot_off": {ID: "bot_off", Name: "停用的",
			Duties: "什么都不做。", Description: "停用的",
			Tools: []string{"ReadFile"}, Enabled: false},
	}}
}

// TestExecutorNotReady 未接线时明确报错。
func TestExecutorNotReady(t *testing.T) {
	e := NewExecutor(nil, nil, nil)
	if _, err := e.Run(context.Background(), RunRequest{TicketID: "x"}); !errors.Is(err, ErrExecutorNotReady) {
		t.Errorf("got %v", err)
	}
	if err := e.FinishAttempt(context.Background(), "t", "a", "", 0, nil); !errors.Is(err, ErrExecutorNotReady) {
		t.Errorf("got %v", err)
	}
}

// TestExecutorRunHappyPath 从 ready 开跑：自动推到 assigned→running，落 attempt。
func TestExecutorRunHappyPath(t *testing.T) {
	e, c, d := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusReady)
	if _, err := c.db.Exec(`UPDATE tickets SET bot_id=$1 WHERE id=$2`, "bot_ok", row.ID); err != nil {
		t.Fatalf("prep: %v", err)
	}

	res, err := e.Run(ctx, RunRequest{TicketID: row.ID, SeedGoal: "注意用中文"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Status != ticket.StatusRunning {
		t.Errorf("派工后应为 running, got %s", res.Status)
	}
	if res.AttemptNo != 1 || res.AttemptID != row.ID+"-a1" {
		t.Errorf("attempt 不符: %+v", res)
	}
	if d.count() != 1 {
		t.Fatalf("应派工 1 次, got %d", d.count())
	}

	spec, _ := d.last()
	// 关键契约：四个 Bot 模式字段必须传到执行侧
	if spec.WorkDir != row.WorkDir {
		t.Errorf("WorkDir got %q want %q", spec.WorkDir, row.WorkDir)
	}
	if spec.ProjectKey != row.ProjectKey {
		t.Errorf("ProjectKey got %q", spec.ProjectKey)
	}
	if spec.BotID != "bot_ok" {
		t.Errorf("BotID got %q", spec.BotID)
	}
	if spec.RoleID != "bot:bot_ok" {
		t.Errorf("RoleID 应为 Bot 运行期角色, got %q", spec.RoleID)
	}
	// 职责边界取 Bot 的职责（duties），不是工单标题。
	// 为什么：工单标题是「这一次要做什么」（会变），duties 是「这个人干什么、不碰什么」
	// （不变）。内核把它注入子 Agent 头部做长循环里的角色漂移护栏——注入一个一次性
	// 标题，跑十轮之后模型只会记得那一次的话术。
	if !strings.Contains(spec.Responsibility, "改完自己验证") {
		t.Errorf("Responsibility 应取 Bot 职责, got %q", spec.Responsibility)
	}
	if spec.Responsibility == "验证状态机写入" {
		t.Error("Responsibility 不该只是工单标题")
	}
	if !strings.Contains(spec.Task, "验证状态机写入") {
		t.Errorf("种子应含工单目标: %q", spec.Task)
	}
	if !strings.Contains(spec.Task, "注意用中文") {
		t.Errorf("种子应含补充要求: %q", spec.Task)
	}
	// fence 用的 task/attempt 必须非空
	if spec.TaskID != row.ID || spec.AttemptID != res.AttemptID {
		t.Errorf("绑定标识不符: task=%q attempt=%q", spec.TaskID, spec.AttemptID)
	}

	// attempt 行应已绑定 agent
	attempts, err := store.ListTicketAttempts(ctx, c.db, row.ID)
	if err != nil {
		t.Fatalf("attempts: %v", err)
	}
	if len(attempts) != 1 || attempts[0].AgentID != "agent_fake" || attempts[0].Status != "running" {
		t.Errorf("attempt 行不符: %+v", attempts)
	}
}

// TestExecutorRunFromAssigned 已在 assigned 时不重复推 assigned。
func TestExecutorRunFromAssigned(t *testing.T) {
	e, c, d := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusReady)
	if _, err := c.db.Exec(`UPDATE tickets SET bot_id=$1 WHERE id=$2`, "bot_ok", row.ID); err != nil {
		t.Fatalf("prep: %v", err)
	}
	if _, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusAssigned, Actor: ticket.ActorRouter,
	}); err != nil {
		t.Fatalf("assign: %v", err)
	}
	if _, err := e.Run(ctx, RunRequest{TicketID: row.ID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if d.count() != 1 {
		t.Errorf("应派工 1 次, got %d", d.count())
	}
	got, gerr := c.Get(ctx, row.ID)
	if gerr != nil {
		t.Fatalf("get: %v", gerr)
	}
	if got.Status != string(ticket.StatusRunning) {
		t.Errorf("got %s", got.Status)
	}
}

// TestExecutorRejectsWrongStatus 终态或未就绪的工单不能跑。
func TestExecutorRejectsWrongStatus(t *testing.T) {
	e, c, _ := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()

	for _, st := range []ticket.Status{ticket.StatusBacklog, ticket.StatusDone,
		ticket.StatusPendingAcceptance, ticket.StatusCancelled} {
		row := newCoreTestTicket(t, c, st)
		if _, err := e.Run(ctx, RunRequest{TicketID: row.ID}); err == nil {
			t.Errorf("状态 %s 不该允许执行", st)
		}
	}
}

// TestExecutorBotUnavailable Bot 不存在或停用时不派工。
func TestExecutorBotUnavailable(t *testing.T) {
	e, c, d := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()

	for _, bid := range []string{"bot_off", "bot_missing"} {
		row := newCoreTestTicket(t, c, ticket.StatusReady)
		if _, err := c.db.Exec(`UPDATE tickets SET bot_id=$1 WHERE id=$2`, bid, row.ID); err != nil {
			t.Fatalf("prep: %v", err)
		}
		_, err := e.Run(ctx, RunRequest{TicketID: row.ID})
		if !errors.Is(err, ErrBotUnavailable) {
			t.Errorf("bot %s 应 ErrBotUnavailable, got %v", bid, err)
		}
	}
	if d.count() != 0 {
		t.Errorf("不该派工, got %d 次", d.count())
	}
}

// TestExecutorNoRosterWithBotID 挂了 BotID 但没接线名册 → 明确报错（不放行按角色派）。
func TestExecutorNoRosterWithBotID(t *testing.T) {
	e, c, _ := newTestExecutor(t, nil)
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusReady)
	if _, err := c.db.Exec(`UPDATE tickets SET bot_id=$1 WHERE id=$2`, "bot_ok", row.ID); err != nil {
		t.Fatalf("prep: %v", err)
	}
	if _, err := e.Run(ctx, RunRequest{TicketID: row.ID}); !errors.Is(err, ErrBotUnavailable) {
		t.Errorf("got %v", err)
	}
}

// TestExecutorDispatchFailure 派工失败 → failed + last_error + attempt 标 failed。
func TestExecutorDispatchFailure(t *testing.T) {
	e, c, d := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()
	d.err = errors.New("executor roles only")
	row := newCoreTestTicket(t, c, ticket.StatusReady)
	if _, err := c.db.Exec(`UPDATE tickets SET bot_id=$1 WHERE id=$2`, "bot_ok", row.ID); err != nil {
		t.Fatalf("prep: %v", err)
	}

	res, err := e.Run(ctx, RunRequest{TicketID: row.ID})
	if err == nil {
		t.Fatal("派工失败应回错误")
	}
	if res.Status != ticket.StatusFailed {
		t.Errorf("应 failed, got %s", res.Status)
	}
	got, gerr := c.Get(ctx, row.ID)
	if gerr != nil {
		t.Fatalf("get: %v", gerr)
	}
	if got.Status != string(ticket.StatusFailed) {
		t.Errorf("工单应 failed, got %s", got.Status)
	}
	if !strings.Contains(got.LastError, "executor roles only") {
		t.Errorf("last_error 应记录原因, got %q", got.LastError)
	}
	attempts, aerr := store.ListTicketAttempts(ctx, c.db, row.ID)
	if aerr != nil {
		t.Fatalf("attempts: %v", aerr)
	}
	if len(attempts) != 1 || attempts[0].Status != "failed" {
		t.Errorf("attempt 应标 failed: %+v", attempts)
	}
	// 不自动重试：只该有一次派工
	if d.count() != 1 {
		t.Errorf("不该自动重试, got %d 次派工", d.count())
	}
}

// TestExecutorDuplicateAttempt 同工单同尝试号不能重复建（库约束兜底）。
func TestExecutorDuplicateAttempt(t *testing.T) {
	e, c, _ := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusReady)
	if _, err := c.db.Exec(`UPDATE tickets SET bot_id=$1 WHERE id=$2`, "bot_ok", row.ID); err != nil {
		t.Fatalf("prep: %v", err)
	}
	// 预置一条同号 attempt，模拟"上次派工后进程崩了"
	if err := store.InsertTicketAttempt(ctx, c.db, store.TicketAttemptRow{
		ID: row.ID + "-a1", TicketID: row.ID, AttemptNo: 1, BotID: "bot_ok",
	}); err != nil {
		t.Fatalf("prep attempt: %v", err)
	}
	_, err := e.Run(ctx, RunRequest{TicketID: row.ID})
	if !errors.Is(err, store.ErrTicketAttemptExists) {
		t.Errorf("应 ErrTicketAttemptExists, got %v", err)
	}
}

// TestExecutorFinishAttemptSuccess 完成 → pending_acceptance（**不是** done）。
func TestExecutorFinishAttemptSuccess(t *testing.T) {
	e, c, _ := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusRunning)
	attemptID := row.ID + "-a1"
	if err := store.InsertTicketAttempt(ctx, c.db, store.TicketAttemptRow{
		ID: attemptID, TicketID: row.ID, AttemptNo: 1, BotID: "bot_ok",
	}); err != nil {
		t.Fatalf("prep: %v", err)
	}

	if err := e.FinishAttempt(ctx, row.ID, attemptID, "做完了", 1234, nil); err != nil {
		t.Fatalf("FinishAttempt: %v", err)
	}
	got, gerr := c.Get(ctx, row.ID)
	if gerr != nil {
		t.Fatalf("get: %v", gerr)
	}
	// 这条断言是本设计的核心：执行完成 ≠ 验收入账
	if got.Status != string(ticket.StatusPendingAcceptance) {
		t.Errorf("完成应 pending_acceptance, got %s", got.Status)
	}
	if got.SpentTokens != 1234 {
		t.Errorf("token 应累计, got %d", got.SpentTokens)
	}
	attempts, aerr := store.ListTicketAttempts(ctx, c.db, row.ID)
	if aerr != nil {
		t.Fatalf("attempts: %v", aerr)
	}
	if attempts[0].Status != "done" || attempts[0].ResultSummary != "做完了" {
		t.Errorf("attempt 不符: %+v", attempts[0])
	}
	// 验收前不能 done
	if got.Status == string(ticket.StatusDone) {
		t.Error("不该直接 done")
	}
}

// TestExecutorFinishAttemptFailure 执行失败 → failed + last_error。
func TestExecutorFinishAttemptFailure(t *testing.T) {
	e, c, _ := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusRunning)
	attemptID := row.ID + "-a1"
	if err := store.InsertTicketAttempt(ctx, c.db, store.TicketAttemptRow{
		ID: attemptID, TicketID: row.ID, AttemptNo: 1, BotID: "bot_ok",
	}); err != nil {
		t.Fatalf("prep: %v", err)
	}

	err := e.FinishAttempt(ctx, row.ID, attemptID, "", 500, errors.New("模型超时"))
	if err != nil {
		t.Fatalf("FinishAttempt: %v", err)
	}
	got, gerr := c.Get(ctx, row.ID)
	if gerr != nil {
		t.Fatalf("get: %v", gerr)
	}
	if got.Status != string(ticket.StatusFailed) {
		t.Errorf("应 failed, got %s", got.Status)
	}
	if !strings.Contains(got.LastError, "模型超时") {
		t.Errorf("last_error got %q", got.LastError)
	}
	if got.SpentTokens != 500 {
		t.Errorf("失败也要记 token（花掉了就是花掉了）, got %d", got.SpentTokens)
	}
}

// TestExecutorFinishAttemptByStatus 内核终态（B3）映射：done/unverified → 待验收，failed → 失败。
func TestExecutorFinishAttemptByStatus(t *testing.T) {
	e, c, _ := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()

	// done → pending_acceptance
	row := newCoreTestTicket(t, c, ticket.StatusRunning)
	attemptID := row.ID + "-a1"
	if err := store.InsertTicketAttempt(ctx, c.db, store.TicketAttemptRow{
		ID: attemptID, TicketID: row.ID, AttemptNo: 1, BotID: "bot_ok",
	}); err != nil {
		t.Fatalf("prep: %v", err)
	}
	b := team.TaskBinding{TaskID: row.ID, AttemptID: attemptID, BotID: "bot_ok", TicketDispatch: true}
	if err := e.FinishAttemptByStatus(ctx, b, "done", "做完了", ""); err != nil {
		t.Fatalf("finish done: %v", err)
	}
	got, err := c.Get(ctx, row.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != string(ticket.StatusPendingAcceptance) {
		t.Errorf("done 应 pending_acceptance, got %s", got.Status)
	}

	// unverified 也进待验收（执行完成 ≠ 机器验收通过，但要交给人看）
	row2 := newCoreTestTicket(t, c, ticket.StatusRunning)
	attemptID2 := row2.ID + "-a1"
	if err := store.InsertTicketAttempt(ctx, c.db, store.TicketAttemptRow{
		ID: attemptID2, TicketID: row2.ID, AttemptNo: 1, BotID: "bot_ok",
	}); err != nil {
		t.Fatalf("prep2: %v", err)
	}
	b2 := team.TaskBinding{TaskID: row2.ID, AttemptID: attemptID2, TicketDispatch: true}
	if err := e.FinishAttemptByStatus(ctx, b2, "unverified", "没跑测试", ""); err != nil {
		t.Fatalf("finish unverified: %v", err)
	}
	got2, _ := c.Get(ctx, row2.ID)
	if got2.Status != string(ticket.StatusPendingAcceptance) {
		t.Errorf("unverified 应 pending_acceptance, got %s", got2.Status)
	}

	// failed → failed + last_error
	row3 := newCoreTestTicket(t, c, ticket.StatusRunning)
	attemptID3 := row3.ID + "-a1"
	if err := store.InsertTicketAttempt(ctx, c.db, store.TicketAttemptRow{
		ID: attemptID3, TicketID: row3.ID, AttemptNo: 1, BotID: "bot_ok",
	}); err != nil {
		t.Fatalf("prep3: %v", err)
	}
	b3 := team.TaskBinding{TaskID: row3.ID, AttemptID: attemptID3, TicketDispatch: true}
	if err := e.FinishAttemptByStatus(ctx, b3, "failed", "", "模型调用失败"); err != nil {
		t.Fatalf("finish failed: %v", err)
	}
	got3, _ := c.Get(ctx, row3.ID)
	if got3.Status != string(ticket.StatusFailed) || !strings.Contains(got3.LastError, "模型调用失败") {
		t.Errorf("failed 映射不符: status=%s last_error=%q", got3.Status, got3.LastError)
	}
}

// TestExecutorFinishAttemptByStatusStale 旧尝试或已退出执行态的工单不接受迟到完成。
func TestExecutorFinishAttemptByStatusStale(t *testing.T) {
	e, c, _ := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusRunning)
	attemptID := row.ID + "-a1"
	if err := store.InsertTicketAttempt(ctx, c.db, store.TicketAttemptRow{
		ID: attemptID, TicketID: row.ID, AttemptNo: 1, BotID: "bot_ok",
	}); err != nil {
		t.Fatalf("prep: %v", err)
	}
	// 旧尝试号：不推动状态。
	stale := team.TaskBinding{TaskID: row.ID, AttemptID: row.ID + "-a0", TicketDispatch: true}
	if err := e.FinishAttemptByStatus(ctx, stale, "done", "旧尝试", ""); err != nil {
		t.Fatalf("stale finish: %v", err)
	}
	got, _ := c.Get(ctx, row.ID)
	if got.Status != string(ticket.StatusRunning) {
		t.Errorf("旧尝试不应推动工单, got %s", got.Status)
	}
	// 已退回返工（ready）后迟到的完成：不再推回待验收。
	if _, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusFailed, Actor: ticket.ActorBot, ActorID: "worker",
	}); err != nil {
		t.Fatalf("prep fail: %v", err)
	}
	if _, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusReady, Actor: ticket.ActorRouter, ActorID: "router",
	}); err != nil {
		t.Fatalf("prep ready: %v", err)
	}
	cur := team.TaskBinding{TaskID: row.ID, AttemptID: attemptID, TicketDispatch: true}
	if err := e.FinishAttemptByStatus(ctx, cur, "done", "迟到", ""); err != nil {
		t.Fatalf("late finish: %v", err)
	}
	got2, _ := c.Get(ctx, row.ID)
	if got2.Status != string(ticket.StatusReady) {
		t.Errorf("退工后迟到完成不应改变工单, got %s", got2.Status)
	}
}

// TestExecutorFullLoop 完整闭环：ready→running→pending_acceptance→done。
func TestExecutorFullLoop(t *testing.T) {
	e, c, _ := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusReady)
	if _, err := c.db.Exec(`UPDATE tickets SET bot_id=$1 WHERE id=$2`, "bot_ok", row.ID); err != nil {
		t.Fatalf("prep: %v", err)
	}

	res, err := e.Run(ctx, RunRequest{TicketID: row.ID})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if err := e.FinishAttempt(ctx, row.ID, res.AttemptID, "交付了", 800, nil); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	// 人验收
	got, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusDone, Actor: ticket.ActorHuman,
		ActorID: "human", Note: "验收通过",
	})
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if got.Status != string(ticket.StatusDone) {
		t.Errorf("应 done, got %s", got.Status)
	}
	// 审计链要完整
	events, eerr := c.Events(ctx, row.ID, 0, 100)
	if eerr != nil {
		t.Fatalf("events: %v", eerr)
	}
	kinds := []string{}
	for _, ev := range events {
		kinds = append(kinds, ev.Kind+":"+ev.FromStatus+"→"+ev.ToStatus)
	}
	joined := strings.Join(kinds, " | ")
	for _, want := range []string{"ready→assigned", "assigned→running", "running→pending_acceptance", "pending_acceptance→done"} {
		if !strings.Contains(joined, want) {
			t.Errorf("审计链缺 %s\n实际: %s", want, joined)
		}
	}
}

// TestExecutorReturnRework 退回返工：attempt_no+1，新尝试号不覆盖旧产物。
func TestExecutorReturnRework(t *testing.T) {
	e, c, _ := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusReady)
	if _, err := c.db.Exec(`UPDATE tickets SET bot_id=$1 WHERE id=$2`, "bot_ok", row.ID); err != nil {
		t.Fatalf("prep: %v", err)
	}

	res1, err := e.Run(ctx, RunRequest{TicketID: row.ID})
	if err != nil {
		t.Fatalf("Run#1: %v", err)
	}
	if err := e.FinishAttempt(ctx, row.ID, res1.AttemptID, "第一版", 100, nil); err != nil {
		t.Fatalf("Finish#1: %v", err)
	}
	// 退回，带意见
	if _, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusReady, Actor: ticket.ActorHuman,
		ActorID: "human", Note: "标题要改成规格书里的措辞",
	}); err != nil {
		t.Fatalf("return: %v", err)
	}
	// 第二次执行
	res2, err := e.Run(ctx, RunRequest{TicketID: row.ID, SeedGoal: "标题要改成规格书里的措辞"})
	if err != nil {
		t.Fatalf("Run#2: %v", err)
	}
	if res2.AttemptNo != 2 || res2.AttemptID != row.ID+"-a2" {
		t.Errorf("返工应开新尝试号: %+v", res2)
	}
	// 旧尝试留档（只标不删）
	attempts, aerr := store.ListTicketAttempts(ctx, c.db, row.ID)
	if aerr != nil {
		t.Fatalf("attempts: %v", aerr)
	}
	if len(attempts) != 2 {
		t.Fatalf("两次尝试都应留档, got %d", len(attempts))
	}
	if attempts[0].AttemptNo != 2 || attempts[1].AttemptNo != 1 {
		t.Errorf("应按尝试号降序: %+v", attempts)
	}
	if attempts[1].ResultSummary != "第一版" {
		t.Errorf("旧尝试结果应保留: %+v", attempts[1])
	}
}

// TestExecutorAskBudgetCarriesOver 返工后提问预算重置（返工是新尝试，不该继承旧预算）。
func TestExecutorAskBudgetCarriesOver(t *testing.T) {
	e, c, _ := newTestExecutor(t, makeBotRoster())
	ctx := context.Background()
	row := newCoreTestTicket(t, c, ticket.StatusPendingAcceptance)
	if _, err := c.db.Exec(`UPDATE tickets SET ask_count=3 WHERE id=$1`, row.ID); err != nil {
		t.Fatalf("prep: %v", err)
	}
	got, err := c.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusReady, Actor: ticket.ActorHuman,
	})
	if err != nil {
		t.Fatalf("return: %v", err)
	}
	if got.AskCount != 0 {
		t.Errorf("返工应重置提问预算, got %d", got.AskCount)
	}
	// 返工后应能再次开跑（预算重置的用途就在于此）
	if _, err := c.db.Exec(`UPDATE tickets SET bot_id='bot_ok' WHERE id=$1`, row.ID); err != nil {
		t.Fatalf("prep: %v", err)
	}
	if _, err := e.Run(ctx, RunRequest{TicketID: row.ID}); err != nil {
		t.Errorf("预算重置后应能再跑: %v", err)
	}
}

// ---- 纯函数 ----

// TestBuildSeedGoal 种子拼接。
func TestBuildSeedGoal(t *testing.T) {
	if got := buildSeedGoal("做 A", ""); got != "做 A" {
		t.Errorf("无补充时应只有目标, got %q", got)
	}
	got := buildSeedGoal("做 A", "要用中文")
	if !strings.Contains(got, "做 A") || !strings.Contains(got, "要用中文") {
		t.Errorf("got %q", got)
	}
	// 补充要求要有明确分节，否则模型会把两段当一句话读
	if !strings.Contains(got, "补充要求") {
		t.Errorf("应有分节标题, got %q", got)
	}
	if got := buildSeedGoal("  ", "补"); strings.TrimSpace(got) == "" {
		t.Error("空目标也应给出可读种子")
	}
}

// TestTruncate 按 rune 截断，不切坏多字节字符。
func TestTruncate(t *testing.T) {
	if got := truncate("中文abc", 3); got != "中文a…" {
		t.Errorf("got %q", got)
	}
	if got := truncate("短", 10); got != "短" {
		t.Errorf("不超长应原样, got %q", got)
	}
	if got := truncate("任意", 0); got != "" {
		t.Errorf("maxRunes=0 应空, got %q", got)
	}
	// 不能产出非法 UTF-8
	out := truncate(strings.Repeat("汉", 100), 5)
	if !strings.HasPrefix(out, "汉汉汉汉汉") {
		t.Errorf("应保留 5 个完整字符, got %q", out)
	}
}

// TestBotDisplayName 展示名回退链。
func TestBotDisplayName(t *testing.T) {
	if got := botDisplayName(&bot.BotSpec{Name: "小匠"}, "bot_x"); got != "小匠" {
		t.Errorf("got %q", got)
	}
	if got := botDisplayName(&bot.BotSpec{}, "bot_x"); got != "bot_x" {
		t.Errorf("回退 BotID, got %q", got)
	}
	if got := botDisplayName(nil, ""); got != "执行者" {
		t.Errorf("got %q", got)
	}
}
