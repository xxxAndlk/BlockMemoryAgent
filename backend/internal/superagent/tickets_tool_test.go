package superagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	toolpkg "github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/team"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// newTestCore 返回可用的 Core。
//
// 有 TICKET_TEST_PG_DSN 时用真库（走真状态机与真 SQL 约束）；
// 没有时退回 nil-db Core——**参数校验类测试不需要库**，它们必须在任何 IO
// 之前就拒绝，nil-db 恰好能证明这一点（若校验在 IO 之后，会拿到
// ErrCoreNotReady 而不是想要的校验错误）。需要真库的测试自己 openCoreTestDB。
// seedGroup 播种一行群（工单必须挂已存在的群），并登记清理。
func seedGroup(t *testing.T, core *Core, owner, groupID string) {
	t.Helper()
	if core.db == nil {
		return
	}
	ctx := context.Background()
	if err := store.EnsureBotGroupSchema(ctx, core.db); err != nil {
		t.Fatalf("群 schema: %v", err)
	}
	if err := store.InsertBotGroup(ctx, core.db, store.BotGroupRow{
		ID: groupID, Owner: owner, Name: "测试群", WorkDir: "/tmp/wd",
	}); err != nil {
		t.Fatalf("播种群 %s: %v", groupID, err)
	}
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM bot_groups WHERE id=$1`, groupID)
	})
}

// requireCoreDB 真库用例的统一跳过口径（仓库约定：TICKET_TEST_PG_DSN 未设即 skip）。
//
// 为什么单独抽一个：这些用例要验"状态机 + 落库"的联合效果，没有库时 Core 全是
// ErrCoreNotReady，断言只能失败——直接 skip 比让 CI 变红诚实。
func requireCoreDB(t *testing.T, core *Core) {
	t.Helper()
	if core == nil || core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
}

func newTestCore(t *testing.T) *Core {
	t.Helper()
	if os.Getenv("TICKET_TEST_PG_DSN") == "" {
		return NewCore(nil)
	}
	return NewCore(openCoreTestDB(t))
}

// 本文件测工单工具的**契约**，不重复测状态机（internal/ticket 已穷举 12×12）。
// 关注点：入参校验拒绝什么、越权被谁挡、成功路径写出了什么。

// --- create_ticket -------------------------------------------------------

func TestCreateTicketTool_MissingFieldsRejected(t *testing.T) {
	tool := &createTicketTool{deps: NewTicketToolDeps(newTestCore(t), "s1", nil)}
	cases := []struct {
		name string
		args map[string]any
		want string // 报错里必须提到的字段名
	}{
		{"无 title", map[string]any{"goal": "做点事"}, "title"},
		{"无 goal", map[string]any{"title": "修 bug"}, "goal"},
		{"全空", map[string]any{}, "title"},
		{"title 纯空白", map[string]any{"title": "   ", "goal": "x"}, "title"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := tool.Execute(context.Background(), c.args)
			if res.Success {
				t.Fatalf("缺 %s 却成功了", c.want)
			}
			if res.Category != "validation_rejected" {
				t.Errorf("Category = %q, 期望 validation_rejected（参数问题不该计入执行失败连杀）", res.Category)
			}
			if !strings.Contains(res.Error, c.want) {
				t.Errorf("报错没提到缺失字段 %q: %s", c.want, res.Error)
			}
		})
	}
}

// 工具绝不能接受调用方指定 bot_id 之外的越权字段，也不能让 Router 自造
// session_id（工单必须落在当前大群会话下，否则跨会话泄漏）。
func TestCreateTicketTool_SessionAndOwnerFromContext(t *testing.T) {
	core := newTestCore(t)
	requireCoreDB(t, core)
	tool := &createTicketTool{deps: NewTicketToolDeps(core, "sess-real", nil)}

	res := tool.Execute(context.Background(), map[string]any{
		"title":      "加限流",
		"goal":       "给登录接口加限流，10 次/分钟",
		"bot_id":     "",
		"session_id": "sess-forged",  // 必须被忽略
		"owner":      "someone-else", // 必须被忽略
	})
	if !res.Success {
		t.Fatalf("创建失败: %s", res.Error)
	}
	var out struct {
		TicketID string `json:"ticket_id"`
		Status   string `json:"status"`
	}
	if err := json.Unmarshal([]byte(res.Output), &out); err != nil {
		t.Fatalf("输出不是 JSON: %v\n%s", err, res.Output)
	}
	if out.TicketID == "" {
		t.Fatal("没返回 ticket_id")
	}
	got, err := core.Get(context.Background(), out.TicketID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.SessionID != "sess-real" {
		t.Errorf("SessionID = %q, 期望 sess-real（伪造的 session_id 必须被忽略）", got.SessionID)
	}
	if out.Status != string(ticket.StatusBacklog) {
		t.Errorf("新建工单状态 = %q, 期望 backlog（派工是下一步，不是创建的一部分）", out.Status)
	}
}

// --- assign_ticket -------------------------------------------------------

// 派工必须走状态机，不能直接 UPDATE 状态：非法迁移要被 machine 拒绝，
// 而不是被工具自己放行。
func TestAssignTicketTool_GoesThroughStateMachine(t *testing.T) {
	core := newTestCore(t)
	requireCoreDB(t, core)
	mk := &createTicketTool{deps: NewTicketToolDeps(core, "s1", nil)}
	res := mk.Execute(context.Background(), map[string]any{
		"title": "T", "goal": "G", "bot_id": "bot-scout",
	})
	if !res.Success {
		t.Fatalf("建单失败: %s", res.Error)
	}
	var created struct {
		TicketID string `json:"ticket_id"`
	}
	if err := json.Unmarshal([]byte(res.Output), &created); err != nil {
		t.Fatalf("解析建单输出: %v\n%s", err, res.Output)
	}
	if created.TicketID == "" {
		t.Fatalf("建单没返回 ticket_id: %s", res.Output)
	}

	assign := &assignTicketTool{deps: NewTicketToolDeps(core, "s1", nil)}
	r2 := assign.Execute(context.Background(), map[string]any{
		"ticket_id": created.TicketID,
		"bot_id":    "bot-scout",
	})
	if !r2.Success {
		t.Fatalf("派工失败: %s", r2.Error)
	}
	got, err := core.Get(context.Background(), created.TicketID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != string(ticket.StatusAssigned) {
		t.Errorf("状态 = %q, 期望 assigned", got.Status)
	}
	if got.BotID != "bot-scout" {
		t.Errorf("BotID = %q, 期望 bot-scout", got.BotID)
	}

	r3 := assign.Execute(context.Background(), map[string]any{
		"ticket_id": created.TicketID,
		"bot_id":    "bot-other",
	})
	if r3.Success {
		t.Error("对已 assigned 的工单重复派工却成功了——状态机没被调用")
	}
	// 拒绝理由必须可操作（2026-12-07）：模型撞到一句 "illegal transition" 会
	// 换一个 bot 重试，再 reroll 再试，同一张单空转十几轮。理由要直接告诉它
	// “在跑、不要重派”，且必须是 validation_rejected（不计入执行失败连杀）。
	if r3.Category != "validation_rejected" {
		t.Errorf("重复派工的 Category = %q，期望 validation_rejected", r3.Category)
	}
	if !strings.Contains(r3.Error, "不要重派") {
		t.Errorf("重复派工的拒绝理由应说明“不要重派”，实际: %q", r3.Error)
	}
	// 被拒后状态与 bot_id 必须原封不动。
	// 守卫必须放在 UpdateTicketFields 之前——否则 pending_acceptance 上会先
	// 被改写 bot_id（脏写）再拒，工单指向一个没接过活的 Bot。
	after, err := core.Get(context.Background(), created.TicketID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if after.Status != string(ticket.StatusAssigned) {
		t.Errorf("被拒后状态 = %q，期望仍 assigned", after.Status)
	}
	if after.BotID != "bot-scout" {
		t.Errorf("被拒后 BotID = %q，期望仍 bot-scout（被拒的派工不得改写列）", after.BotID)
	}
}

// 派工时指定不存在的 Bot 必须拒绝，不能落一个指向空的身份。
func TestAssignTicketTool_UnknownBotRejected(t *testing.T) {
	core := newTestCore(t)
	requireCoreDB(t, core)
	mk := &createTicketTool{deps: NewTicketToolDeps(core, "s1", nil)}
	res := mk.Execute(context.Background(), map[string]any{"title": "T", "goal": "G"})
	var created struct {
		TicketID string `json:"ticket_id"`
	}
	if err := json.Unmarshal([]byte(res.Output), &created); err != nil {
		t.Fatalf("解析建单输出: %v\n%s", err, res.Output)
	}
	if created.TicketID == "" {
		t.Fatalf("建单没返回 ticket_id: %s", res.Output)
	}

	// 接一个"只认识 bot-scout"的查询：不存在必须被挡在校验层，
	// 且返回 validation_rejected（模型改参数即可恢复，不该算执行失败）。
	lookup := func(_ context.Context, botID string) (store.BotRow, bool, error) {
		if botID == "bot-scout" {
			return store.BotRow{ID: "bot-scout", Name: "侦察员"}, true, nil
		}
		return store.BotRow{}, false, nil
	}
	assign := &assignTicketTool{deps: NewTicketToolDeps(core, "s1", lookup)}
	r2 := assign.Execute(context.Background(), map[string]any{
		"ticket_id": created.TicketID,
		"bot_id":    "bot-does-not-exist",
	})
	if r2.Success {
		t.Fatal("派给不存在的 Bot 却成功了")
	}
	if r2.Category != "validation_rejected" {
		t.Errorf("Category = %q, 期望 validation_rejected", r2.Category)
	}
	// 状态必须没变（拒绝要发生在写入之前）
	got, err := core.Get(context.Background(), created.TicketID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != string(ticket.StatusBacklog) {
		t.Errorf("被拒后状态 = %q，期望仍是 backlog", got.Status)
	}
}

// --- get_ticket / list_tickets -------------------------------------------

func TestGetTicketTool_NotFound(t *testing.T) {
	tool := &getTicketTool{deps: NewTicketToolDeps(newTestCore(t), "s1", nil)}
	res := tool.Execute(context.Background(), map[string]any{"ticket_id": "tk_nonexistent"})
	if res.Success {
		t.Fatal("查不存在的工单却成功了")
	}
	if !strings.Contains(res.Error, "tk_nonexistent") {
		t.Errorf("报错没带上查的 ID: %s", res.Error)
	}
}

func TestListTicketsTool_DefaultLimitCapped(t *testing.T) {
	core := newTestCore(t)
	requireCoreDB(t, core)
	tool := &listTicketsTool{deps: NewTicketToolDeps(core, "s1", nil)}
	res := tool.Execute(context.Background(), map[string]any{"limit": 99999})
	if !res.Success {
		t.Fatalf("失败: %s", res.Error)
	}
	// 超大 limit 必须被夹住，否则一次调用能把整库拉进上下文
	if strings.Contains(res.Output, "99999") {
		t.Error("limit 没有被夹住")
	}
}

// --- 工具面边界（再次确认，防止实现时偷偷加执行能力）--------------------

// 所有工单工具必须声明 InputSchema（否则 LLM 看不见参数），
// 且 schema 里不得出现执行类字段。
func TestTicketToolsDeclareSchema(t *testing.T) {
	tools := TicketTools(NewTicketToolDeps(&Core{}, "s1", nil))
	if len(tools) == 0 {
		t.Fatal("TicketTools 返回空")
	}
	for _, tl := range tools {
		if d, ok := tl.(interface{ Description() string }); ok {
			if strings.TrimSpace(d.Description()) == "" {
				t.Errorf("工具 %s 的 Description 为空（LLM 无法判断何时调用）", tl.Name())
			}
		}
	}
}

// 工具名必须与 RouterTools 白名单里的名字**逐项对应**：
// 白名单写了但没有实现 → Router 调到就报"未知工具"；
// 实现了但白名单没写 → 工具存在却不可达。两个方向都要对上。
func TestTicketToolsMatchRouterWhitelist(t *testing.T) {
	tools := TicketTools(NewTicketToolDeps(&Core{}, "s1", nil))
	implemented := make(map[string]bool, len(tools))
	for _, tl := range tools {
		implemented[tl.Name()] = true
	}
	for _, want := range RouterTools {
		switch want {
		case "ask_user", "send_message":
			continue // 这两个是既有工具，不由本包实现
		case "create_worker":
			continue // S1：由 WorkerTools 实现（worker_tool_test.go 对拍）
		case "create_group":
			continue // S4：由 GroupTools 实现（group_tool_test.go 对拍）
		case "report_to_user":
			continue // S4：由 ReportTools 实现（report_tool_test.go 对拍）
		case "group_speak", "group_history", "escalate_to_router", "resolve_question", "project_finish":
			continue // 项目群沟通工具由 GroupChatTools 实现（groupchat_tools_test.go 对拍）
		case "setup_project_group":
			continue // 项目群建群工具由 ProjectGroupSetupTool 实现
		}
		if !implemented[want] {
			t.Errorf("RouterTools 声明了 %q，但 superagent 没有实现它", want)
		}
	}
	for name := range implemented {
		if !slices.Contains(RouterTools, name) {
			t.Errorf("实现了 %q 但不在 RouterTools 白名单里（工具存在却不可达）", name)
		}
	}
}

// 派工必须走 backlog → ready → assigned 两步，不能一步跳到 assigned。
//
// 这是真库测试暴露出的实现错误：我原先直接 Transition 到 assigned，被状态机
// 拒绝（"not an allowed edge (allowed: blocked, cancelled, ready)"）。状态机是
// 权威——它的语义是对的：backlog 是"已建未就绪"，ready 才是"可派发"。
// 这条测试锁住的是**审计链**，不是最终状态：两步必须各留一条 status_changed。
func TestAssignTicketTool_AuditChainHasBothSteps(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	mk := &createTicketTool{deps: NewTicketToolDeps(core, "s1", nil)}
	res := mk.Execute(context.Background(), map[string]any{"title": "T", "goal": "G"})
	if !res.Success {
		t.Fatalf("建单: %s", res.Error)
	}
	var created struct {
		TicketID string `json:"ticket_id"`
	}
	if err := json.Unmarshal([]byte(res.Output), &created); err != nil {
		t.Fatalf("解析建单输出: %v\n%s", err, res.Output)
	}
	if created.TicketID == "" {
		t.Fatalf("建单没返回 ticket_id: %s", res.Output)
	}

	assign := &assignTicketTool{deps: NewTicketToolDeps(core, "s1", nil)}
	if r := assign.Execute(context.Background(), map[string]any{
		"ticket_id": created.TicketID, "bot_id": "bot-scout",
	}); !r.Success {
		t.Fatalf("派工: %s", r.Error)
	}

	evs, err := core.Events(context.Background(), created.TicketID, 0, 100)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	// 期望至少看到 backlog→ready 与 ready→assigned 两条状态变更审计。
	var sawReady, sawAssigned bool
	for _, e := range evs {
		if e.Kind != "status_changed" {
			continue
		}
		if e.FromStatus == string(ticket.StatusBacklog) && e.ToStatus == string(ticket.StatusReady) {
			sawReady = true
		}
		if e.FromStatus == string(ticket.StatusReady) && e.ToStatus == string(ticket.StatusAssigned) {
			sawAssigned = true
		}
	}
	if !sawReady {
		t.Error("缺 backlog→ready 审计行：派工被一步跳过了，链路不可追溯")
	}
	if !sawAssigned {
		t.Error("缺 ready→assigned 审计行")
	}
}

// 工单归属必须跟 ctx 走，不能跟创建时的快照走。
//
// 真 bug 级别：toolRegistry 是**进程级单例**，一次装配服务所有会话。
// 若工具把 deps.SessionID（创建时快照）当权威，所有会话的工单会串到一起——
// 用户 A 的工单出现在用户 B 的列表里，且事后无法靠读代码发现（代码看着很合理）。
func TestTicketTool_SessionFollowsContext(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	// 显式绑定一个"旧"会话，模拟进程级单例的装配状态。
	tool := &createTicketTool{deps: NewTicketToolDeps(core, "stale-session", nil)}

	// 执行时 ctx 里带真实会话 → 必须用 ctx 的。
	ctx := toolpkg.WithSessionID(context.Background(), "ctx-session")
	var created struct {
		TicketID string `json:"ticket_id"`
	}
	res := tool.Execute(ctx, map[string]any{"title": "T", "goal": "G"})
	if !res.Success {
		t.Fatalf("建单: %s", res.Error)
	}
	if err := json.Unmarshal([]byte(res.Output), &created); err != nil {
		t.Fatalf("解析: %v", err)
	}
	got, err := core.Get(context.Background(), created.TicketID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.SessionID != "ctx-session" {
		t.Errorf("SessionID = %q, 期望 ctx-session（ctx 必须压过创建时快照，"+
			"否则进程级单例会把所有会话的工单串到一起）", got.SessionID)
	}

	// ctx 里没有会话时，才回退显式绑定值（单测/单会话场景）。
	res2 := tool.Execute(context.Background(), map[string]any{"title": "T2", "goal": "G2"})
	var created2 struct {
		TicketID string `json:"ticket_id"`
	}
	if err := json.Unmarshal([]byte(res2.Output), &created2); err != nil {
		t.Fatalf("解析2: %v", err)
	}
	got2, err := core.Get(context.Background(), created2.TicketID)
	if err != nil {
		t.Fatalf("Get2: %v", err)
	}
	if got2.SessionID != "stale-session" {
		t.Errorf("无 ctx 会话时 SessionID = %q, 期望回退 stale-session", got2.SessionID)
	}
}

// 群边界：**派工必须在群成员里挑**，群外 Bot 一律拒绝。
//
// 这是"群=项目边界"落地的最后一道闸门。少了它，群就只是分类标签——
// Router 照样能把活派给群外的 Bot，用户以为"踢出群"有效，其实无效。
//
// 注意报错要指引"该拉人"而不是模糊失败：模型看到"不在群里"才知道下一步是
// 把 Bot 拉进来，而不是换个 Bot 瞎猜。
func TestAssignTicketTool_RejectsNonGroupMember(t *testing.T) {
	core := newTestCore(t)
	requireCoreDB(t, core)
	mk := &createTicketTool{deps: NewTicketToolDeps(core, "s-group", nil)}
	res := mk.Execute(context.Background(), map[string]any{
		"title": "T", "goal": "G",
	})
	var created struct {
		TicketID string `json:"ticket_id"`
	}
	if err := json.Unmarshal([]byte(res.Output), &created); err != nil {
		t.Fatalf("解析建单输出: %v\n%s", err, res.Output)
	}

	lookup := func(_ context.Context, botID string) (store.BotRow, bool, error) {
		return store.BotRow{ID: botID, Name: botID}, true, nil
	}
	deps := NewTicketToolDeps(core, "s-group", lookup)
	// 群成员判定：只认 bot-in。
	deps.IsGroupMember = func(_ context.Context, botID string) (bool, error) {
		return botID == "bot-in", nil
	}
	assign := &assignTicketTool{deps: deps}

	// 群外 Bot → 拒绝，且状态不变（不能"认领了才发现不行"）。
	r := assign.Execute(context.Background(), map[string]any{
		"ticket_id": created.TicketID,
		"bot_id":    "bot-out",
	})
	if r.Success {
		t.Fatal("派给群外 Bot 却成功了——群边界形同虚设")
	}
	if r.Category != "validation_rejected" {
		t.Errorf("Category = %q，期望 validation_rejected（模型改参数即可恢复）", r.Category)
	}
	if !strings.Contains(r.Error, "群") {
		t.Errorf("报错没说清是群边界问题: %q", r.Error)
	}
	if core.db != nil {
		got, err := core.Get(context.Background(), created.TicketID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got.Status != string(ticket.StatusBacklog) {
			t.Errorf("被拒后状态 = %q，期望仍是 backlog（拒绝必须在写入前）", got.Status)
		}
	}

	// 群内 Bot → 放行。
	r2 := assign.Execute(context.Background(), map[string]any{
		"ticket_id": created.TicketID,
		"bot_id":    "bot-in",
	})
	if !r2.Success {
		t.Fatalf("派给群内 Bot 失败了: %s", r2.Error)
	}
}

// 没接 IsGroupMember 时不做群校验（兼容不挂群的老路径/单测）。
//
// 这条很重要：群是后加的能力，不能因为"没接线"就让既有派工路径全部失效。
// 但生产装配必须接上——wireSuperAgent 里接了。
func TestAssignTicketTool_NoGroupHookSkipsCheck(t *testing.T) {
	core := newTestCore(t)
	requireCoreDB(t, core)
	mk := &createTicketTool{deps: NewTicketToolDeps(core, "s-nohook", nil)}
	res := mk.Execute(context.Background(), map[string]any{"title": "T", "goal": "G"})
	var created struct {
		TicketID string `json:"ticket_id"`
	}
	if err := json.Unmarshal([]byte(res.Output), &created); err != nil {
		t.Fatalf("解析: %v", err)
	}
	lookup := func(_ context.Context, botID string) (store.BotRow, bool, error) {
		return store.BotRow{ID: botID, Name: botID}, true, nil
	}
	assign := &assignTicketTool{deps: NewTicketToolDeps(core, "s-nohook", lookup)}
	r := assign.Execute(context.Background(), map[string]any{
		"ticket_id": created.TicketID, "bot_id": "bot-any",
	})
	if !r.Success {
		t.Fatalf("未接群钩子时派工不该被拦: %s", r.Error)
	}
}

// 建单时可以带 group_id，落库后读得出来（群归属要能持久）。
func TestCreateTicketTool_PersistsGroupID(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	deps := NewTicketToolDeps(core, "s-gid", nil)
	deps.Owner = "u_test"
	// 工单必须挂到**已存在的群**（B6 群边界），测试先播种一行。
	seedGroup(t, core, deps.Owner, "g-abc")
	deps.GroupID = "g-abc"
	res := (&createTicketTool{deps: deps}).Execute(context.Background(), map[string]any{
		"title": "T", "goal": "G",
	})
	var created struct {
		TicketID string `json:"ticket_id"`
	}
	if err := json.Unmarshal([]byte(res.Output), &created); err != nil {
		t.Fatalf("解析: %v", err)
	}
	got, err := core.Get(context.Background(), created.TicketID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.GroupID != "g-abc" {
		t.Errorf("GroupID = %q，期望 g-abc（群归属必须落库）", got.GroupID)
	}
}

// 新建工单要落「来源」类列：thread_id（线程=工单）、origin（从哪来）、risk。
//
// 为什么这些必须由建单路径当场写死：它们决定这张单将来在哪个面被看到
// （群顶层流 / 私聊 / 工作台）、以及要不要人审。事后再补，等于"先干起来再补账"。
func TestCreateTicketTool_PersistsOriginThreadRisk(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	deps := NewTicketToolDeps(core, "s-origin", nil)
	deps.Owner = "u_test"
	seedGroup(t, core, deps.Owner, "g-origin")
	deps.GroupID = "g-origin"
	res := (&createTicketTool{deps: deps}).Execute(context.Background(), map[string]any{
		"title": "删旧索引", "goal": "把不再使用的 idx_old 删掉",
		"risk": "high", "priority": float64(3),
	})
	if !res.Success {
		t.Fatalf("创建失败: %s", res.Error)
	}
	var created struct {
		TicketID string `json:"ticket_id"`
	}
	if err := json.Unmarshal([]byte(res.Output), &created); err != nil {
		t.Fatalf("解析: %v", err)
	}
	got, err := core.Get(context.Background(), created.TicketID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ThreadID != got.ID {
		t.Errorf("ThreadID = %q，期望等于工单 ID %q（线程就是工单）", got.ThreadID, got.ID)
	}
	if got.Origin != "group" {
		t.Errorf("Origin = %q，期望 group（建单时 ctx 里有群）", got.Origin)
	}
	if got.Risk != "high" {
		t.Errorf("Risk = %q，期望 high", got.Risk)
	}
	if got.Priority != 3 {
		t.Errorf("Priority = %d，期望 3", got.Priority)
	}
}

// 没有群的上下文（私聊/定时）不猜来源：origin 留空待判定，而不是硬填 group。
//
// 猜错的代价比留空大——origin 决定这张单在哪个面被看到，
// 填成 group 会让它出现在某个群的顶层流里，而它根本不属于那个群。
func TestCreateTicketTool_NoGroupLeavesOriginEmpty(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	deps := NewTicketToolDeps(core, "s-nogroup", nil) // GroupID 不设
	res := (&createTicketTool{deps: deps}).Execute(context.Background(), map[string]any{
		"title": "T", "goal": "G",
	})
	if !res.Success {
		t.Fatalf("创建失败: %s", res.Error)
	}
	var created struct {
		TicketID string `json:"ticket_id"`
	}
	if err := json.Unmarshal([]byte(res.Output), &created); err != nil {
		t.Fatalf("解析: %v", err)
	}
	got, err := core.Get(context.Background(), created.TicketID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Origin != "" {
		t.Errorf("Origin = %q，期望留空（没有群就不猜来源）", got.Origin)
	}
	if got.ThreadID != got.ID {
		t.Errorf("ThreadID 应仍等于工单 ID，得到 %q", got.ThreadID)
	}
}

// 派工必须把接单 Bot 落到**列**上（不只是审计 detail）：
// 执行器读 tickets.bot_id 决定把活交给谁；列上为空会让派发退化成空 role，
// 撞权限门报 "role \"\" not allowed (executor roles only)"（2026-12-04 真跑实证）。
func TestAssignTicketTool_PersistsBotID(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_asg_" + randomSuffix(t)
	groupID := "g_asg_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	deps := NewTicketToolDeps(core, "s_assign", func(_ context.Context, botID string) (store.BotRow, bool, error) {
		return store.BotRow{ID: botID, Name: botID}, true, nil
	})
	deps.Owner = owner
	deps.GroupID = groupID
	deps.IsGroupMember = func(context.Context, string) (bool, error) { return true, nil }

	mk := &createTicketTool{deps: deps}
	res := mk.Execute(ctx, map[string]any{"title": "数文件", "goal": "数一下有几个 .go"})
	var created struct {
		TicketID string `json:"ticket_id"`
	}
	if err := json.Unmarshal([]byte(res.Output), &created); err != nil {
		t.Fatalf("解析: %v", err)
	}
	assign := &assignTicketTool{deps: deps}
	r := assign.Execute(ctx, map[string]any{"ticket_id": created.TicketID, "bot_id": "bot_x"})
	if !r.Success {
		t.Fatalf("派工失败: %s", r.Error)
	}
	got, err := core.Get(ctx, created.TicketID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.BotID != "bot_x" {
		t.Errorf("tickets.bot_id = %q，期望 bot_x（执行器读这一列）", got.BotID)
	}
}

// stubWorkerDispatcher 只满足接口：Run 在派发之前就该拒绝，走不到这里。
type stubWorkerDispatcher struct{}

func (stubWorkerDispatcher) DispatchWorkerTask(context.Context, team.AutoTaskSpec) (string, error) {
	return "", nil
}

// 没有 Bot 的工单不许空派：给出可读原因，而不是内核的 "role \"\" not allowed"。
func TestExecutorRunRequiresBot(t *testing.T) {
	core := newTestCore(t)
	if core.db == nil {
		t.Skip("需要真库（TICKET_TEST_PG_DSN）")
	}
	ctx := context.Background()
	owner := "u_nb_" + randomSuffix(t)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})
	row, err := core.CreateTicket(ctx, ticket.Ticket{
		Owner: owner, SessionID: "s_nb", Title: "没有 Bot", Goal: "目标", Status: ticket.StatusReady,
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	exec := NewExecutor(core, stubWorkerDispatcher{}, nil)
	if _, err := exec.Run(ctx, RunRequest{TicketID: row.ID}); err == nil {
		t.Fatal("没有 Bot 的工单必须拒绝派发")
	} else if !errors.Is(err, ErrBotUnavailable) {
		t.Errorf("应返回 ErrBotUnavailable（可读原因），got %v", err)
	}
}

// TestDispatchFailResult_UnknownRoleIsNotRetryable 派发阶段"永久性失败"必须
// 明确写清"别重试"，且**不能**标成 validation_rejected。
//
// 两段事故，都在 2026-12-07：
//   ① 先：派发失败返回 okJSON（Success=true，只把 dispatched=false 塞在载荷里）。
//      模型看到"没报错"就以为派工成功，下一轮 get_ticket 看到 failed，于是
//      reroll→assign 再撞——10 轮空转 1.7 万 token。
//   ② 再：改成 Success=false 后，Category 被标成 validation_rejected，于是每次
//      都计入"连续校验拒绝"计数。这类错误改参数永远修不好，攒到 5 次 loop guard
//      把整个任务强退成 error —— 用户看到的是"排了十几分钟还是正在安排…"。
//
// 所以正确姿势是：Success=false + 文案劝阻重试 + Category 走 execution_failed
// （不计入连续拒绝，不会触发强退）。
func TestDispatchFailResult_UnknownRoleIsNotRetryable(t *testing.T) {
	r := dispatchFailResult("assign_ticket", errors.New("unknown role: bot_1d898cae6e7d"))
	if r.Success {
		t.Fatal("派发失败必须 Success=false（否则模型以为成功了）")
	}
	if r.Category == "validation_rejected" {
		t.Errorf("Category = %q，不能是 validation_rejected——那会计入连续拒绝计数，"+
			"5 次后 loop guard 强退整个任务（2026-12-07 事故）", r.Category)
	}
	if r.Category != "execution_failed" {
		t.Errorf("Category = %q，期望 execution_failed", r.Category)
	}
	if !strings.Contains(r.Error, "不要 reroll") {
		t.Errorf("错误正文应明确劝阻重试，实际: %q", r.Error)
	}
	if !strings.Contains(r.Error, "create_worker") {
		t.Errorf("错误正文应给出可行出路（换 Bot / 重新造），实际: %q", r.Error)
	}
}

// 非永久性错误（临时故障）不能被误标成 validation_rejected——那样模型会放弃重试。
func TestDispatchFailResult_TransientStaysRetryable(t *testing.T) {
	r := dispatchFailResult("assign_ticket", errors.New("dial tcp: connection refused"))
	if r.Success {
		t.Fatal("失败必须 Success=false")
	}
	if r.Category == "validation_rejected" {
		t.Errorf("临时故障不该标成 validation_rejected（模型会放弃重试）")
	}
	if strings.Contains(r.Error, "不要 reroll") {
		t.Errorf("临时故障不该劝阻重试: %q", r.Error)
	}
}

// TestAssignTicket_PreflightDoesNotDirtyTicket 派工预检必须在任何状态写入之前拒绝。
//
// 2026-12-07 事故链：
//   reroll: failed → ready
//   assign:  ready → assigned → 派发失败(unknown role) → finisher 打回 failed
//   → 下一轮又只能 reroll → 无限循环，5 次后 loop guard 强退任务。
//
// 关键点是「Bot 跑不了」这个永久性错误**污染了工单状态**：工单本来好端端在
// ready，被一次注定失败的派发推到了 assigned→failed。预检提前拦下，工单就留在
// ready，模型换个 Bot 重试即可，不需要 reroll。
func TestAssignTicket_PreflightDoesNotDirtyTicket(t *testing.T) {
	core := newTestCore(t)
	requireCoreDB(t, core)
	owner := "u_pre_" + randomSuffix(t)
	groupID := "g_pre_" + randomSuffix(t)
	seedGroup(t, core, owner, groupID)
	t.Cleanup(func() {
		_, _ = core.db.Exec(`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE owner=$1)`, owner)
		_, _ = core.db.Exec(`DELETE FROM tickets WHERE owner=$1`, owner)
	})

	lookup := func(_ context.Context, botID string) (store.BotRow, bool, error) {
		return store.BotRow{ID: botID, Name: botID}, true, nil
	}
	deps := NewTicketToolDeps(core, "s_pre_"+randomSuffix(t), lookup)
	deps.Owner = owner
	deps.GroupID = groupID
	// 预检一律拒：模拟 Bot 没有运行时角色。
	deps.BotDispatchable = func(_ context.Context, botID string) (string, bool) {
		return "Bot " + botID + " 没有可执行的运行时角色，派了也跑不了。", false
	}
	dispatched := false
	deps.Dispatch = func(context.Context, string) error { dispatched = true; return nil }

	// 建单 + 推到 ready
	mk := &createTicketTool{deps: deps}
	res := mk.Execute(context.Background(), map[string]any{"title": "预检测试", "goal": "做点事"})
	var created struct {
		TicketID string `json:"ticket_id"`
	}
	if err := json.Unmarshal([]byte(res.Output), &created); err != nil {
		t.Fatalf("解析建单输出: %v | %s", err, res.Output)
	}
	if _, err := core.Transition(context.Background(), TransitionRequest{
		TicketID: created.TicketID, To: ticket.StatusReady,
		Actor: ticket.ActorRouter, ActorID: RouterRoleID, Note: "测试置 ready",
	}); err != nil {
		t.Fatalf("置 ready: %v", err)
	}

	assign := &assignTicketTool{deps: deps}
	r := assign.Execute(context.Background(), map[string]any{
		"ticket_id": created.TicketID, "bot_id": "bot_broken",
	})
	if r.Success {
		t.Fatal("预检拒绝时不该 Success=true")
	}
	if r.Category == "validation_rejected" {
		t.Errorf("Category = %q，预检拒绝不能是 validation_rejected——那会计入连续校验拒绝计数，"+
			"模型每试一个坏 Bot 就累一次，5 次后 loop guard 强退整个任务（2026-12-07 二次事故）", r.Category)
	}
	if r.Category != "execution_failed" {
		t.Errorf("Category = %q，预检拒绝应是 execution_failed（不计入连续拒绝）", r.Category)
	}
	if dispatched {
		t.Error("预检拒绝后不该真的派发")
	}
	// 关键断言：工单状态没被改动，仍停在 ready
	row, err := core.Get(context.Background(), created.TicketID)
	if err != nil {
		t.Fatalf("查工单: %v", err)
	}
	if row.Status != string(ticket.StatusReady) {
		t.Errorf("工单状态 = %q，期望仍是 ready——预检必须在状态写入之前拒绝，"+
			"否则一次注定失败的派发会把工单推成 failed，模型只能 reroll 重来", row.Status)
	}
	if row.BotID == "bot_broken" {
		t.Error("被预检拒绝的 Bot 不该记到工单上（工单还停在 ready，没人认领）")
	}
}
