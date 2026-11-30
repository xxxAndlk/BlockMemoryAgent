package subagent

// 导入测试与项目依赖包。
import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/board"
	"github.com/blockmemory/agent/backend/internal/domain/role"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/mailbox"
	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/types"
	"github.com/go-kratos/blades"
)

// mockProvider 是一个模拟的模型提供者，每次 Generate 调用都返回固定的 assistant 消息。
type mockProvider struct {
	// text 是 Generate 返回的固定文本内容。
	text string
}

// Generate 实现 agent.ModelProvider 接口，返回包含固定文本的模型响应。
// 参数 ctx 为调用上下文；req 为模型请求，本模拟实现忽略请求内容。
func (m *mockProvider) Generate(ctx context.Context, req *blades.ModelRequest) (*blades.ModelResponse, error) {
	// 直接返回固定 assistant 消息，不依赖输入请求。
	return &blades.ModelResponse{Message: blades.AssistantMessage(m.text)}, nil
}

// Name 返回模拟提供者的名称标识。
func (m *mockProvider) Name() string { return "mock" }

// toolScriptProvider 按序返回预设 blades 消息（耗尽后重复末条），可携带工具调用。
type toolScriptProvider struct {
	responses []*blades.Message
	mu        sync.Mutex
	idx       int
}

func (p *toolScriptProvider) Generate(ctx context.Context, req *blades.ModelRequest) (*blades.ModelResponse, error) {
	p.mu.Lock()
	i := p.idx
	if i < len(p.responses)-1 {
		p.idx++
	}
	msg := p.responses[i]
	p.mu.Unlock()
	return &blades.ModelResponse{Message: msg}, nil
}

func (p *toolScriptProvider) Name() string { return "mock" }

// changeProvider 构造"首轮写文件、次轮终答"的脚本化 provider。
// 块记忆沉淀触发门（2026-09-16）要求任务有实际改动（文件写入或非只读工具），
// 纯文本终答的子任务不再沉淀；块记忆相关用例用它模拟"真正改了文件的子任务"。
func changeProvider(text string) *toolScriptProvider {
	req, _ := json.Marshal(map[string]any{"path": "note.txt", "content": "x"})
	return &toolScriptProvider{responses: []*blades.Message{
		{Role: blades.RoleAssistant, Parts: []blades.Part{blades.ToolPart{Name: "WriteFile", Request: string(req)}}},
		blades.AssistantMessage(text),
	}}
}

// mockModelFactory 是一个模拟的模型工厂，总是返回同一个 provider。
type mockModelFactory struct {
	// provider 是工厂内部持有的固定提供者实例。
	provider agent.ModelProvider
}

// GetBladesProvider 实现 ModelProviderFactory 接口，忽略 roleID 并返回固定提供者。
func (f *mockModelFactory) GetBladesProvider(ctx context.Context, roleID string) (agent.ModelProvider, error) {
	// 无论请求哪个角色，都返回工厂中预设的 provider。
	return f.provider, nil
}

// TestDispatcher_RegisterAndCall 验证 Dispatcher 注册 call_sub_agent 工具后，
// 可以通过工具调度成功创建并运行子 Agent，最终收到子 Agent 完成的邮箱通知。
func TestDispatcher_RegisterAndCall(t *testing.T) {
	// 构造角色配置：包含 MetaAgent、DomainAgent 与一个可调用的固定角色 code_assistant。
	cfg := &config.RoleConfigFile{
		MetaAgent: config.MetaAgentConfig{
			SystemPrompt: "meta",
			ModelConfig:  types.AgentModelConfig{Provider: "mock"},
		},
		DomainAgent: config.DomainAgentConfig{
			ModelConfig: types.AgentModelConfig{Provider: "mock"},
		},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
		},
	}
	// 创建角色注册表、工具注册表与邮箱。
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	// 创建 Dispatcher 并将 call_sub_agent 工具注册到工具注册表。
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "done"}}, toolsReg, mb, agent.NopMemoryPipeline{})
	d.RegisterCallTool(toolsReg)

	// 构造携带父 Agent ID 的上下文，模拟 meta 代理调用子代理。
	ctx := agent.WithAgentID(context.Background(), "meta")
	// 调度 call_sub_agent 工具，请求 code_assistant 角色执行任务。
	// verify_kind=none：本测试验证调度/邮箱机制，与校验分层无关。
	res, err := toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
		"role_id":     "code_assistant",
		"task":        "write tests",
		"verify_kind": "none",
	})
	// 校验调度未返回错误。
	if err != nil {
		t.Fatalf("dispatch failed: %v", err)
	}
	// 校验工具调用成功。
	if !res.Success {
		t.Fatalf("expected success, got error: %s", res.Error)
	}
	// 校验返回的子 Agent ID 非空。
	if res.Output == "" {
		t.Fatal("expected non-empty sub-agent id")
	}

	// 等待异步运行的子 Agent 完成，并通过邮箱向父 Agent 投递摘要。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		//  drain 父 Agent "meta" 邮箱中的消息。
		msgs := mb.Drain("meta")
		// 若收到消息，校验第一条消息正文为 "done"。
		if len(msgs) > 0 {
			if !strings.HasPrefix(msgs[0].Body, "done") {
				t.Fatalf("expected summary 'done', got %q", msgs[0].Body)
			}
			// 校验通过，结束测试。
			return
		}
		// 未收到消息则短暂等待后重试。
		time.Sleep(10 * time.Millisecond)
	}
	// 超过截止时间仍未收到消息，测试失败。
	t.Fatal("timed out waiting for sub-agent mailbox message")
}

// TestDispatcher_CannotCallUncallable 验证当固定角色未声明 CanBeCalled 时，
// Dispatcher 应拒绝调用并返回失败结果。
func TestDispatcher_CannotCallUncallable(t *testing.T) {
	// 构造一个固定角色 code_assistant，但显式设置为不可调用。
	cfg := &config.RoleConfigFile{
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: false},
		},
	}
	// 创建依赖对象，邮箱与记忆管道在此测试中不需要实际功能。
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "done"}}, toolsReg, nil, nil)
	// 注册 call_sub_agent 工具。
	d.RegisterCallTool(toolsReg)

	// 构造携带父 Agent ID 的上下文。
	ctx := agent.WithAgentID(context.Background(), "meta")
	// 尝试调用不可调用的角色。
	res, err := toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
		"role_id": "code_assistant",
		"task":    "write tests",
	})
	// 期望 err 非 nil 或 res.Success 为 false，否则说明权限校验失效。
	if err == nil && res.Success {
		t.Fatal("expected failure for non-callable role")
	}
}

// mockBlockMemorySearcher 是一个模拟的块记忆检索器，返回固定记录或错误。
type mockBlockMemorySearcher struct {
	// recs 是 SearchBlockMemoryByGoal 返回的固定记录切片。
	recs []*types.KnowledgeRecord
	// err 是 SearchBlockMemoryByGoal 返回的固定错误。
	err error
	// lastSession 记录最近一次调用传入的 sessionID，测试可断言过滤行为。
	lastSession string
	// lastGoal 记录最近一次调用传入的检索目标文本，测试可断言 query 透传。
	lastGoal string
	// bumpCalls 记录 BumpReuse 被调用的次数（reuseBumper 可选接口）。
	bumpCalls int
	// crossRecs 是 SearchBlockMemoryCrossSession 返回的固定记录切片。
	crossRecs []*types.KnowledgeRecord
	// crossErr 是 SearchBlockMemoryCrossSession 返回的固定错误。
	crossErr error
	// lastCrossSession / lastCrossTopK 记录补位调用入参，供断言。
	lastCrossSession string
	lastCrossTopK    int
	crossCalls       int
}

// SearchBlockMemoryCrossSession 实现 CrossSessionSearcher 可选接口，记录入参并返回预设结果。
func (m *mockBlockMemorySearcher) SearchBlockMemoryCrossSession(ctx context.Context, excludeSessionID, goal string, topK int) ([]*types.KnowledgeRecord, error) {
	m.crossCalls++
	m.lastCrossSession = excludeSessionID
	m.lastCrossTopK = topK
	return m.crossRecs, m.crossErr
}

// SearchBlockMemoryByGoal 实现 BlockMemorySearcher 接口，忽略查询并返回预设结果。
func (m *mockBlockMemorySearcher) SearchBlockMemoryByGoal(ctx context.Context, sessionID, goal string, topK int) ([]*types.KnowledgeRecord, error) {
	m.lastSession = sessionID
	m.lastGoal = goal
	return m.recs, m.err
}

// injectRecalledMemory 测试 helper：不带 scope 走 injectScopedRecall 的回退路径
// （纯语义 SearchBlockMemoryByGoal）。原生产 wrapper 已删，仅测试使用。
func (d *Dispatcher) injectRecalledMemory(ctx context.Context, query, task string) (string, []*types.KnowledgeRecord) {
	return d.injectScopedRecall(ctx, "", "", query, task)
}

// BumpReuse 实现 reuseBumper 可选接口，记录调用次数供断言。
func (m *mockBlockMemorySearcher) BumpReuse(ctx context.Context, id int64) error {
	m.bumpCalls++
	return nil
}

// TestInjectRecalledMemory 验证块记忆召回注入的三种情形：
// 命中时拼接【相关记忆】前缀、无命中与未配置检索器时任务原样返回。
func TestInjectRecalledMemory(t *testing.T) {
	// 情形一：命中两条成功记忆，任务前应拼入成功经验段与【当前任务】分隔。
	mock := &mockBlockMemorySearcher{recs: []*types.KnowledgeRecord{
		{Content: "记忆一"},
		{Content: "记忆二"},
	}}
	d := NewDispatcher(nil, nil, nil, nil, nil).
		WithBlockMemorySearcher(mock)
	// 注入 sessionID 到 ctx，验证召回侧按 session 过滤。
	ctx := tool.WithSessionID(context.Background(), "session-42")
	got, recs := d.injectRecalledMemory(ctx, "查询任务", "原始任务")
	// 2026-09-20 注入防线：召回记录包 untrusted 围栏（LLM 生成内容不可信）。
	f1 := tool.WrapUntrusted("block-memory", "记忆一")
	f2 := tool.WrapUntrusted("block-memory", "记忆二")
	want := blockMemoryRecallHeader + "\n成功经验:\n1. " + f1 + "\n2. " + f2 + "\n\n【当前任务】\n原始任务"
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
	if mock.lastSession != "session-42" {
		t.Fatalf("expected sessionID passed through to searcher, got %q", mock.lastSession)
	}
	if mock.lastGoal != "查询任务" {
		t.Fatalf("expected query passed through to searcher, got %q", mock.lastGoal)
	}
	if len(recs) != 2 {
		t.Fatalf("expected 2 recalled records returned, got %d", len(recs))
	}

	// 情形二：检索无命中，任务原样返回。
	d = NewDispatcher(nil, nil, nil, nil, nil).
		WithBlockMemorySearcher(&mockBlockMemorySearcher{})
	if got, _ := d.injectRecalledMemory(context.Background(), "查询任务", "原始任务"); got != "原始任务" {
		t.Fatalf("expected unchanged task, got %q", got)
	}

	// 情形三：未配置检索器，任务原样返回。
	d = NewDispatcher(nil, nil, nil, nil, nil)
	if got, _ := d.injectRecalledMemory(context.Background(), "查询任务", "原始任务"); got != "原始任务" {
		t.Fatalf("expected unchanged task, got %q", got)
	}
}

// TestInjectRecalledMemory_PurePrefixMode 验证 task="" 时返回纯前缀（不含【当前任务】）。
// 对应 ui_assistant-5 任务丢失事故：双前缀注入嵌套【当前任务】使模型把 KV 内容当任务主体。
func TestInjectRecalledMemory_PurePrefixMode(t *testing.T) {
	mock := &mockBlockMemorySearcher{recs: []*types.KnowledgeRecord{{Content: "记忆一"}}}
	d := NewDispatcher(nil, nil, nil, nil, nil).WithBlockMemorySearcher(mock)
	got, _ := d.injectRecalledMemory(context.Background(), "查询任务", "")
	if strings.Contains(got, "【当前任务】") {
		t.Fatalf("pure prefix mode should not include 【当前任务】 marker, got: %q", got)
	}
	if !strings.Contains(got, "【相关记忆】") {
		t.Fatalf("expected 【相关记忆】 prefix, got: %q", got)
	}
	if mock.lastGoal != "查询任务" {
		t.Fatalf("expected query used for search, got %q", mock.lastGoal)
	}
}

// TestInjectRecalledMemory_OutcomeSections 验证价值排序与分段渲染：
// outcome=success 进【成功经验】段优先，partial/fail 进【避坑经验】段降权，失败记忆不丢。
func TestInjectRecalledMemory_OutcomeSections(t *testing.T) {
	mock := &mockBlockMemorySearcher{recs: []*types.KnowledgeRecord{
		{Content: "上次这么改失败了", Meta: map[string]any{"outcome": "fail"}},
		{Content: "成功实现", Meta: map[string]any{"outcome": "success"}},
		{Content: "部分完成", Meta: map[string]any{"outcome": "partial"}},
	}}
	d := NewDispatcher(nil, nil, nil, nil, nil).WithBlockMemorySearcher(mock)
	got, _ := d.injectRecalledMemory(context.Background(), "查询任务", "")
	// 2026-09-20 注入防线：召回记录包 untrusted 围栏。
	fs := tool.WrapUntrusted("block-memory", "成功实现")
	fp1 := tool.WrapUntrusted("block-memory", "部分完成")
	fp2 := tool.WrapUntrusted("block-memory", "上次这么改失败了")
	want := blockMemoryRecallHeader + "\n成功经验:\n1. " + fs + "\n避坑经验:\n1. " + fp1 + "\n2. " + fp2
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

// TestInjectRecalledMemory_ReuseCountSort 验证同 outcome 内按 reuse_count 降序。
// 缺 outcome 的历史记录按 success 处理（向后兼容旧数据）。
func TestInjectRecalledMemory_ReuseCountSort(t *testing.T) {
	mock := &mockBlockMemorySearcher{recs: []*types.KnowledgeRecord{
		{Content: "未被复用", Meta: map[string]any{"outcome": "success"}},
		{Content: "复用多次", Meta: map[string]any{"outcome": "success", "reuse_count": 5}},
		{Content: "旧数据无字段"},
	}}
	d := NewDispatcher(nil, nil, nil, nil, nil).WithBlockMemorySearcher(mock)
	got, _ := d.injectRecalledMemory(context.Background(), "查询任务", "")
	pos := func(s string) int { return strings.Index(got, s) }
	if pos("复用多次") < 0 || pos("未被复用") < 0 || pos("旧数据无字段") < 0 {
		t.Fatalf("all records should be present, got: %q", got)
	}
	if !(pos("复用多次") < pos("未被复用") && pos("未被复用") < pos("旧数据无字段")) {
		t.Fatalf("expected reuse_count desc order within success, got: %q", got)
	}
}

// TestInjectRecalledMemory_BumpsReuse 验证召回命中后 best-effort 递增 reuse_count。
func TestInjectRecalledMemory_BumpsReuse(t *testing.T) {
	mock := &mockBlockMemorySearcher{recs: []*types.KnowledgeRecord{
		{ID: 1, Content: "记忆一"},
		{ID: 2, Content: "记忆二"},
		{ID: 0, Content: "未落库记录（无 ID，跳过）"},
	}}
	d := NewDispatcher(nil, nil, nil, nil, nil).WithBlockMemorySearcher(mock)
	d.injectRecalledMemory(context.Background(), "查询任务", "")
	if mock.bumpCalls != 2 {
		t.Fatalf("expected 2 bumps (ids 1,2), got %d", mock.bumpCalls)
	}
}

// TestInjectRecalledMemory_CrossSessionSupplement 验证跨 session 补位：
// session 内命中不足 topK 时召回历史沉淀补齐，excludeSessionID 透传当前 session、
// 补位额度为剩余槽位，合并结果统一走渲染与 reuse 递增。
func TestInjectRecalledMemory_CrossSessionSupplement(t *testing.T) {
	mock := &mockBlockMemorySearcher{
		recs:      []*types.KnowledgeRecord{{ID: 1, Content: "本session记忆"}},
		crossRecs: []*types.KnowledgeRecord{{ID: 2, Content: "历史session记忆"}},
	}
	d := NewDispatcher(nil, nil, nil, nil, nil).WithBlockMemorySearcher(mock)
	ctx := tool.WithSessionID(context.Background(), "session-99")
	got, recs := d.injectRecalledMemory(ctx, "查询任务", "原始任务")
	if len(recs) != 2 {
		t.Fatalf("expected 2 records (1 session + 1 cross-session), got %d", len(recs))
	}
	if mock.crossCalls != 1 {
		t.Fatalf("expected 1 cross-session call, got %d", mock.crossCalls)
	}
	if mock.lastCrossSession != "session-99" {
		t.Fatalf("expected excludeSessionID=session-99, got %q", mock.lastCrossSession)
	}
	if mock.lastCrossTopK != blockMemoryRecallTopK-1 {
		t.Fatalf("expected supplement topK=%d (remaining slots), got %d", blockMemoryRecallTopK-1, mock.lastCrossTopK)
	}
	if !strings.Contains(got, "历史session记忆") {
		t.Fatalf("expected cross-session record rendered, got: %q", got)
	}
	// 合并后统一 bump reuse。
	if mock.bumpCalls != 2 {
		t.Fatalf("expected 2 bumps (session + cross-session), got %d", mock.bumpCalls)
	}
}

// TestInjectRecalledMemory_CrossSessionSkippedWhenFull 验证 session 内命中已满 topK 时
// 不触发跨 session 补位（补位只补空槽，不挤占 session 内命中）。
func TestInjectRecalledMemory_CrossSessionSkippedWhenFull(t *testing.T) {
	mock := &mockBlockMemorySearcher{
		recs: []*types.KnowledgeRecord{{Content: "一"}, {Content: "二"}, {Content: "三"}},
	}
	d := NewDispatcher(nil, nil, nil, nil, nil).WithBlockMemorySearcher(mock)
	d.injectRecalledMemory(context.Background(), "查询任务", "")
	if mock.crossCalls != 0 {
		t.Fatalf("expected no cross-session call when session hits fill topK, got %d", mock.crossCalls)
	}
}

// TestAssembleTaskWithDualPrefixes_NoNestedMarker 验证 shared memory + block memory 双前缀
// 拼装后只含一个【当前任务】标记，原始任务位于末尾。回归 ui_assistant-5 嵌套事故。
func TestAssembleTaskWithDualPrefixes_NoNestedMarker(t *testing.T) {
	kv := newTestKVMemory(true)
	_ = kv.Set(context.Background(), "meta:shared", "KV 内容")
	mock := &mockBlockMemorySearcher{recs: []*types.KnowledgeRecord{{Content: "记忆一"}}}
	d := NewDispatcher(nil, nil, nil, nil, nil).
		WithSharedMemory(kv).
		WithBlockMemorySearcher(mock)

	// 模拟 runSubAgentOnce 中的拼装逻辑（直接调用两函数的纯前缀模式）。
	var prefixes []string
	if p := d.buildSharedPrefix(context.Background(), "meta", ""); p != "" {
		prefixes = append(prefixes, p)
	}
	if p, _ := d.injectRecalledMemory(context.Background(), "查询任务", ""); p != "" {
		prefixes = append(prefixes, p)
	}
	task := strings.Join(prefixes, "\n\n") + "\n\n【当前任务】\n" + "原任务"

	// 应只出现一次【当前任务】。
	if c := strings.Count(task, "【当前任务】"); c != 1 {
		t.Fatalf("expected exactly 1 【当前任务】 marker, got %d: %q", c, task)
	}
	// 原任务应位于末尾，共享记忆与相关记忆在其前。
	if !strings.HasPrefix(task, "【共享记忆】") {
		t.Fatalf("expected shared memory prefix at start, got: %q", task)
	}
	if !strings.Contains(task, "【相关记忆】") {
		t.Fatalf("expected block-memory prefix, got: %q", task)
	}
	if !strings.HasSuffix(task, "原任务") {
		t.Fatalf("expected original task at end, got: %q", task)
	}
}

// TestRoleIDFromAgentID 验证从 Agent 句柄还原角色 ID：
// 子 Agent 句柄去序号；顶层会话 ID（session-N）恒还原为 meta；
// 角色 ID 含连字符时必须保留完整角色名（仅去掉末尾序号）。
func TestRoleIDFromAgentID(t *testing.T) {
	cases := map[string]string{
		"session-1":                  "meta",
		"session-42":                 "meta",
		"meta":                       "meta",
		"session-1/code_assistant-3": "code_assistant",
		"session-2/domain-1":         "domain",
		"session-2/domain-1/code-4":  "code",
		"session-2/my_role-7":        "my_role",
		// 含连字符角色 ID：必须按最后一个 '-' 截断序号，保留完整角色名。
		"session-3/code-assistant-5":           "code-assistant",
		"session-3/search-agent-12":            "search-agent",
		"session-3/domain-1/code-review-bot-2": "code-review-bot",
		"session-3/search-agent-1/worker-9":    "worker",
	}
	for in, want := range cases {
		if got := roleIDFromAgentID(in); got != want {
			t.Fatalf("roleIDFromAgentID(%q) = %q, want %q", in, got, want)
		}
	}
}

// mockBlockMemorySaver 是一个模拟的块记忆写入器，记录每次 Save 调用并可返回预设错误。
type mockBlockMemorySaver struct {
	// mu 保护 recs，Save 在子 Agent goroutine 中执行，断言在测试 goroutine 中执行。
	mu sync.Mutex
	// recs 依次记录每次 Save 收到的知识记录。
	recs []*types.KnowledgeRecord
	// err 是 Save 返回的预设错误。
	err error
}

// Save 实现 BlockMemorySaver 接口，记录写入内容并返回预设错误。
func (m *mockBlockMemorySaver) Save(ctx context.Context, rec *types.KnowledgeRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recs = append(m.recs, rec)
	return m.err
}

// savedCount 返回已记录的写入条数（线程安全）。
func (m *mockBlockMemorySaver) savedCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.recs)
}

// lastSaved 返回最后一条写入记录；无写入时返回 nil。
func (m *mockBlockMemorySaver) lastSaved() *types.KnowledgeRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.recs) == 0 {
		return nil
	}
	return m.recs[len(m.recs)-1]
}

// blockingSaver 是一个阻塞式块记忆写入器：Save 进入后先关闭 entered 通知调用方，
// 再阻塞直至 release 被关闭，用于精确控制 runSubAgent 的执行时序。
type blockingSaver struct {
	// entered 在 Save 首次被调用时关闭（一次性信号）。
	entered chan struct{}
	// release 关闭后 Save 才返回。
	release chan struct{}
}

// Save 实现 BlockMemorySaver 接口，阻塞至 release 通道关闭。
func (m *blockingSaver) Save(ctx context.Context, rec *types.KnowledgeRecord) error {
	close(m.entered)
	<-m.release
	return nil
}

// newWriteTestEnv 构造可派发 code_assistant 子 Agent 的测试环境：
// 返回工具注册表与邮箱，并把 saver/enabled 注入 Dispatcher 的块记忆写入闭环。
func newWriteTestEnv(t *testing.T, saver BlockMemorySaver, enabled bool) (*tool.Registry, *mailbox.Mailbox) {
	t.Helper()
	cfg := &config.RoleConfigFile{
		MetaAgent: config.MetaAgentConfig{
			SystemPrompt: "meta",
			ModelConfig:  types.AgentModelConfig{Provider: "mock"},
		},
		DomainAgent: config.DomainAgentConfig{
			ModelConfig: types.AgentModelConfig{Provider: "mock"},
		},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	d := NewDispatcher(reg, &mockModelFactory{provider: changeProvider("done")}, toolsReg, mb, agent.NopMemoryPipeline{})
	d.WithBlockMemorySaver(saver, enabled)
	d.RegisterCallTool(toolsReg)
	return toolsReg, mb
}

// dispatchCodeAssistant 以 meta 身份派发一个 code_assistant 子 Agent，返回其句柄。
// verify_kind=none：本 helper 的服务对象是块记忆/计数等机制测试，与校验分层（TODO #43）无关，
// 显式关校验防 L0 缺证据重试轮消耗脚本化 mock 的 FIFO 回复。
func dispatchCodeAssistant(t *testing.T, toolsReg *tool.Registry) string {
	t.Helper()
	res, err := toolsReg.Dispatch(agent.WithAgentID(context.Background(), "meta"), "call_sub_agent", map[string]any{
		"role_id":     "code_assistant",
		"task":        "write tests",
		"verify_kind": "none",
	})
	if err != nil {
		t.Fatalf("dispatch failed: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected success, got error: %s", res.Error)
	}
	return subAgentIDOf(res)
}

// subAgentIDOf 从派发结果里取子 Agent ID。Output 形如 "<subID>"，软警告
// （task 超长 / domain 非中文领域名）会以"。警告: …"追加、接管会以"（已接管…）"追加——
// 直接拿整个 Output 当 ID 用，会在警告一触发时静默失配（2026-09-12 实证：
// 热驻复用守卫相关用例集体"timed out waiting for tree idle"）。
func subAgentIDOf(res *tool.Result) string {
	if res == nil {
		return ""
	}
	id := res.Output
	if i := strings.IndexAny(id, "。（"); i > 0 {
		id = id[:i]
	}
	return strings.TrimSpace(id)
}

// waitForCond 轮询等待条件满足，超时则测试失败。
func waitForCond(t *testing.T, name string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", name)
}

// TestRunSubAgent_SavesBlockMemory 验证块记忆写入闭环：
// 开关开启时子 Agent 成功完成后结果摘要被沉淀到块记忆知识库；
// 开关关闭时不写入；写入失败时父 Agent 仍能收到完成通知。
func TestRunSubAgent_SavesBlockMemory(t *testing.T) {
	// 情形一：开关开启，子 Agent 成功后写入一条 block_memory 记录，
	// 内容应包含目标与结果摘要，Meta 携带 goal/domain 标签。
	saver := &mockBlockMemorySaver{}
	toolsReg, _ := newWriteTestEnv(t, saver, true)
	dispatchCodeAssistant(t, toolsReg)
	waitForCond(t, "block memory save", func() bool { return saver.savedCount() > 0 })
	rec := saver.lastSaved()
	if rec.KnowledgeType != enums.KnowledgeTypeBlockMemory {
		t.Fatalf("expected knowledge type %q, got %q", enums.KnowledgeTypeBlockMemory, rec.KnowledgeType)
	}
	if !strings.Contains(rec.Content, "write tests") || !strings.Contains(rec.Content, "done") {
		t.Fatalf("expected content to contain goal and result, got %q", rec.Content)
	}
	if rec.Meta["goal"] != "write tests" {
		t.Fatalf("expected meta goal=write tests, got %v", rec.Meta["goal"])
	}
	if rec.Meta["domain"] != "code_assistant" {
		t.Fatalf("expected meta domain=code_assistant, got %v", rec.Meta["domain"])
	}

	// 情形二：开关关闭，子 Agent 完成后不应产生任何写入。
	saver2 := &mockBlockMemorySaver{}
	toolsReg2, mb2 := newWriteTestEnv(t, saver2, false)
	dispatchCodeAssistant(t, toolsReg2)
	// 先等父邮箱收到完成通知，确保 runSubAgent 已走完成功路径。
	waitForCond(t, "parent notify", func() bool { return len(mb2.Drain("meta")) > 0 })
	if saver2.savedCount() != 0 {
		t.Fatalf("expected no block memory save when disabled, got %d", saver2.savedCount())
	}

	// 情形三：写入失败仅记日志，不影响主流程——父 Agent 仍应收到完成通知。
	saver3 := &mockBlockMemorySaver{err: errors.New("db down")}
	toolsReg3, mb3 := newWriteTestEnv(t, saver3, true)
	dispatchCodeAssistant(t, toolsReg3)
	waitForCond(t, "block memory save attempt", func() bool { return saver3.savedCount() > 0 })
	waitForCond(t, "parent notify after save failure", func() bool { return len(mb3.Drain("meta")) > 0 })
}

// mockFactExtractor 是测试用 FactExtractor，返回预设事实或错误。
type mockFactExtractor struct {
	facts []string
	err   error
	calls int
}

func (m *mockFactExtractor) Extract(ctx context.Context, text, goal, roleID string) ([]string, error) {
	m.calls++
	return m.facts, m.err
}

// TestRunSubAgent_FactExtraction 验证注入 FactExtractor 时,
// 子 Agent 完成后调用 Extract 并把每条事实作为独立 KnowledgeRecord 落库；
// 提取失败（err）与提取为空（模型判定无可复用信息）均零写入（2026-09-16 政策）。
func TestRunSubAgent_FactExtraction(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
		},
	}
	reg := role.NewRegistry(cfg)

	// 情形一：提取成功，每条事实独立落库。
	saver := &mockBlockMemorySaver{}
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	d := NewDispatcher(reg, &mockModelFactory{provider: changeProvider("done")}, toolsReg, mb, agent.NopMemoryPipeline{})
	d.WithBlockMemorySaver(saver, true)
	d.WithFactExtractor(&mockFactExtractor{facts: []string{"事实一", "事实二"}})
	d.RegisterCallTool(toolsReg)

	dispatchCodeAssistant(t, toolsReg)
	waitForCond(t, "fact saves", func() bool { return saver.savedCount() >= 2 })

	if saver.savedCount() != 2 {
		t.Fatalf("expected 2 fact records, got %d", saver.savedCount())
	}
	rec0 := saver.recs[0]
	if rec0.Content != "事实一" {
		t.Errorf("rec[0].Content = %q, want '事实一'", rec0.Content)
	}
	if rec0.Meta["source"] != "fact_extraction" {
		t.Errorf("rec[0].Meta[source] = %v, want fact_extraction", rec0.Meta["source"])
	}
	if rec0.Meta["fact_index"] != 0 {
		t.Errorf("rec[0].Meta[fact_index] = %v, want 0", rec0.Meta["fact_index"])
	}
	rec1 := saver.recs[1]
	if rec1.Content != "事实二" {
		t.Errorf("rec[1].Content = %q, want '事实二'", rec1.Content)
	}
	if rec1.Meta["fact_index"] != 1 {
		t.Errorf("rec[1].Meta[fact_index] = %v, want 1", rec1.Meta["fact_index"])
	}

	// 情形二：提取失败（err）不再回退原文沉淀（2026-09-16 政策：原文多为本次状态
	// 快照，是存量噪声主要来源）——应零写入，仅日志。
	saver2 := &mockBlockMemorySaver{}
	toolsReg2 := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb2 := mailbox.New()
	d2 := NewDispatcher(reg, &mockModelFactory{provider: changeProvider("done")}, toolsReg2, mb2, agent.NopMemoryPipeline{})
	d2.WithBlockMemorySaver(saver2, true)
	d2.WithFactExtractor(&mockFactExtractor{err: errors.New("llm down")})
	d2.RegisterCallTool(toolsReg2)

	dispatchCodeAssistant(t, toolsReg2)
	waitForCond(t, "parent notify", func() bool { return len(mb2.Drain("meta")) > 0 })
	if saver2.savedCount() != 0 {
		t.Fatalf("expected no sediment on extract failure, got %d records", saver2.savedCount())
	}

	// 情形三：提取返回空切片（模型判定无可复用信息）同样零写入。
	saver3 := &mockBlockMemorySaver{}
	toolsReg3 := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb3 := mailbox.New()
	d3 := NewDispatcher(reg, &mockModelFactory{provider: changeProvider("done")}, toolsReg3, mb3, agent.NopMemoryPipeline{})
	d3.WithBlockMemorySaver(saver3, true)
	d3.WithFactExtractor(&mockFactExtractor{facts: []string{}})
	d3.RegisterCallTool(toolsReg3)

	dispatchCodeAssistant(t, toolsReg3)
	waitForCond(t, "parent notify empty", func() bool { return len(mb3.Drain("meta")) > 0 })
	if saver3.savedCount() != 0 {
		t.Fatalf("expected no sediment on empty facts, got %d records", saver3.savedCount())
	}
}

// TestRunSubAgent_PurgesMailbox 验证子 Agent 结束后其收件箱被 Purge 清理：
// 利用阻塞式 saver 将 runSubAgent 停在"Run 已结束、defer 未执行"的时刻，
// 此时投递的未读消息必须随 defer 中的 Purge 一并被清除。
func TestRunSubAgent_PurgesMailbox(t *testing.T) {
	saver := &blockingSaver{entered: make(chan struct{}), release: make(chan struct{})}
	toolsReg, mb := newWriteTestEnv(t, saver, true)
	subAgentID := dispatchCodeAssistant(t, toolsReg)

	// 等待 Save 被调用：此时子 Agent Run 已成功结束，不会再 Drain 自己的收件箱，
	// 而 runSubAgent 尚未返回（defer 中的 Purge 尚未执行）。
	select {
	case <-saver.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for block memory save")
	}

	// 向子 Agent 收件箱投递一条未读消息。
	_, _ = mb.Send(&mailbox.Message{From: "meta", To: subAgentID, Type: mailbox.MsgInfo, Subject: "late"})
	if mb.Count(subAgentID) != 1 {
		t.Fatalf("expected 1 unread message before purge, got %d", mb.Count(subAgentID))
	}

	// 放行 Save，runSubAgent 返回并触发 defer 中的 Purge。
	close(saver.release)
	// Purge 删除整个 inbox 键，该未读消息随之被清理；若未调用 Purge，消息将残留导致超时。
	waitForCond(t, "mailbox purge", func() bool { return mb.Count(subAgentID) == 0 })
}

// TestSendMessageTool 验证 send_message 工具能向目标 Agent 邮箱投递消息，
// 消息携带 ReplyTo=发送方 与调用方指定的 message_type/thread_id。
func TestSendMessageTool(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "x"}}, toolsReg, mb, agent.NopMemoryPipeline{})
	d.RegisterMessagingTool(toolsReg)

	// 以 caller=meta 身份执行 send_message。
	res, err := toolsReg.Dispatch(agent.WithAgentID(context.Background(), "meta"), "send_message", map[string]any{
		"to_agent_id":  "session-1/test_assistant-2",
		"subject":      "please verify",
		"body":         "run go test ./...",
		"message_type": "request",
		"thread_id":    "verify-1",
	})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected success, got error: %s", res.Error)
	}

	// 校验目标收件箱收到消息，字段保留完整。
	msgs := mb.Drain("session-1/test_assistant-2")
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message in target inbox, got %d", len(msgs))
	}
	m := msgs[0]
	if m.From != "meta" {
		t.Fatalf("From mismatch: got %q", m.From)
	}
	// 2026-09-28 配对机制：ReplyTo 改为承载"被回答消息的 id"（reply 经 reply_to 填），
	// 不再误填发送方 id——新 request 的 ReplyTo 应为空。
	if m.ReplyTo != "" {
		t.Fatalf("ReplyTo mismatch: got %q", m.ReplyTo)
	}
	if m.ThreadID != "verify-1" {
		t.Fatalf("ThreadID mismatch: got %q", m.ThreadID)
	}
	if m.Type != mailbox.MsgRequest {
		t.Fatalf("Type mismatch: got %q", m.Type)
	}
}

// TestSendMessageTool_WakesSuspendedTarget request/escalate 消息应触发挂起会话
// 唤醒回调（邮箱死信修复：挂起会话不 drain 邮箱）；info 单向通知不唤醒。
func TestSendMessageTool_WakesSuspendedTarget(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "x"}}, toolsReg, mb, agent.NopMemoryPipeline{})
	d.RegisterMessagingTool(toolsReg)

	type wakeCall struct{ parentID, hint string }
	wake := make(chan wakeCall, 4)
	d.WithSessionWake(func(parentID, hint string) bool {
		wake <- wakeCall{parentID, hint}
		return true
	})
	ctx := agent.WithAgentID(context.Background(), "session-1/domain-1")
	send := func(args map[string]any) {
		t.Helper()
		res, err := toolsReg.Dispatch(ctx, "send_message", args)
		if err != nil || !res.Success {
			t.Fatalf("send_message failed: err=%v res=%+v", err, res)
		}
	}

	send(map[string]any{"to_agent_id": "session-1", "subject": "help", "body": "b", "message_type": "request"})
	select {
	case c := <-wake:
		if c.parentID != "session-1" || !strings.Contains(c.hint, "询问") {
			t.Fatalf("request wake unexpected: %+v", c)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("request message should wake suspended target")
	}

	send(map[string]any{"to_agent_id": "session-1", "subject": "stuck", "body": "b", "message_type": "escalate"})
	select {
	case c := <-wake:
		if !strings.Contains(c.hint, "升级") {
			t.Fatalf("escalate wake hint unexpected: %+v", c)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("escalate message should wake suspended target")
	}

	send(map[string]any{"to_agent_id": "session-1", "subject": "fyi", "body": "b", "message_type": "info"})
	select {
	case c := <-wake:
		t.Fatalf("info should not wake target, got %+v", c)
	case <-time.After(200 * time.Millisecond):
	}
}

// TestSendMessageTool_MissingArgs 验证 send_message 工具在缺少必填参数时返回错误。
func TestSendMessageTool_MissingArgs(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "x"}}, toolsReg, mb, agent.NopMemoryPipeline{})
	d.RegisterMessagingTool(toolsReg)

	// 缺少 subject。
	res, _ := toolsReg.Dispatch(agent.WithAgentID(context.Background(), "meta"), "send_message", map[string]any{
		"to_agent_id": "x",
	})
	if res.Success {
		t.Fatal("expected error when subject missing")
	}
	if !strings.Contains(res.Error, "to_agent_id and subject are required") {
		t.Fatalf("unexpected error: %s", res.Error)
	}
}

// TestRoleIDForAgent_TopLevelSessionRole A-01：顶层会话角色由会话实际档位解析，
// 不再对所有无 '/' 的 ID 固定返回 meta；显式登记与子 Agent 句柄解析仍生效。
func TestRoleIDForAgent_TopLevelSessionRole(t *testing.T) {
	d := NewDispatcher(nil, nil, nil, nil, nil)
	d.WithSessionRoleResolver(func(sessionID string) string {
		if sessionID == "sess-daily" {
			return "domain"
		}
		return ""
	})

	if got := d.roleIDForAgent("sess-daily"); got != "domain" {
		t.Fatalf("daily 顶层应为 domain, got %q", got)
	}
	if got := d.roleIDForAgent("sess-unknown"); got != "meta" {
		t.Fatalf("未解析顶层应回落 meta, got %q", got)
	}
	d.noteAgentRole("sess-daily/leaf-1", "code_assistant")
	if got := d.roleIDForAgent("sess-daily/leaf-1"); got != "code_assistant" {
		t.Fatalf("显式登记角色优先, got %q", got)
	}
	// 带连字符的动态角色 ID 按末个 '-' 之前的完整段解析。
	if got := d.roleIDForAgent("sess-daily/doc-reviewer-7"); got != "doc-reviewer" {
		t.Fatalf("连字符角色解析错误, got %q", got)
	}
}

// TestRegistry_CanCall_TargetParents 验证 A-02 语义：Parents 描述目标角色的
// 允许直接父角色集合，不再被解释成"叶子可调用的平级角色"。
func TestRegistry_CanCall_TargetParents(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles: []types.RoleDefinition{
			{ID: "scout", Type: enums.RoleTypeFixed, CanBeCalled: true, Parents: []string{"meta", "domain"}},
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true},
			{ID: "domain_only", Type: enums.RoleTypeFixed, CanBeCalled: true, Parents: []string{"domain"}},
		},
	}
	reg := role.NewRegistry(cfg)

	// 目标 Parents 含 meta 与 domain：两者均可调用。
	if !reg.CanCall("meta", "scout") || !reg.CanCall("domain", "scout") {
		t.Fatal("meta/domain should call role whose parents whitelist allows both")
	}
	// 空 Parents：任意编排者可调用。
	if !reg.CanCall("meta", "code_assistant") || !reg.CanCall("domain", "code_assistant") {
		t.Fatal("orchestrators should call role with empty parents")
	}
	// 目标 Parents 仅 domain：meta 被拒。
	if reg.CanCall("meta", "domain_only") || !reg.CanCall("domain", "domain_only") {
		t.Fatal("target parents whitelist must be enforced")
	}
	// 叶子不派发：父级声明不被反向解释。
	if reg.CanCall("code_assistant", "scout") || reg.CanCall("scout", "code_assistant") {
		t.Fatal("fixed leaf roles must not dispatch")
	}
}

// TestDispatcher_PendingChildren 验证父会话终结保护的未决子 Agent 计数：
// 派发时递增、子 Agent 结束时递减，并发出完成信号唤醒 WaitForAnyChild。
func TestDispatcher_PendingChildren(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	// 阻塞式 provider：使子 Agent Run 不立即返回，保证计数窗口可观测。
	saver := &blockingSaver{entered: make(chan struct{}), release: make(chan struct{})}
	d := NewDispatcher(reg, &mockModelFactory{provider: changeProvider("ok")}, toolsReg, mb, agent.NopMemoryPipeline{})
	d.WithBlockMemorySaver(saver, true)
	d.RegisterCallTool(toolsReg)

	if d.PendingChildren("meta") != 0 {
		t.Fatal("initial pending should be 0")
	}

	// 派发一个子 Agent，但用 saver 阻塞在 runSubAgent 末尾，使计数保持 > 0。
	dispatchCodeAssistant(t, toolsReg)

	// 等待 saver 被触发：此时子 Agent 已完成 Run，但 runSubAgent 仍阻塞在 saveBlockMemory。
	select {
	case <-saver.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("saver not entered")
	}

	// 子 Agent Run 已结束，但 runSubAgent 未返回（defer trackChildDone 未执行），计数应为 1。
	if got := d.PendingChildren("meta"); got != 1 {
		t.Fatalf("expected 1 pending child, got %d", got)
	}

	// 在另一 goroutine 中等待任一子 Agent 完成。
	waitDone := make(chan bool, 1)
	go func() { waitDone <- d.WaitForAnyChild("meta", 2*time.Second) }()

	// 放行 saver，runSubAgent 返回，defer trackChildDone 递减计数并发出信号。
	close(saver.release)

	select {
	case ok := <-waitDone:
		if !ok {
			t.Fatal("WaitForAnyChild should return true after child done")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("WaitForAnyChild did not return after child completed")
	}

	// 最终计数应归 0。
	waitForCond(t, "pending to reach 0", func() bool { return d.PendingChildren("meta") == 0 })
}

// TestDispatcher_MaxTotalDispatches 验证全局派发总数上限：
// 同一 session 内所有角色派发合计超过 maxTotalDispatches 时被拒绝；
// ResetDispatchCounts（用户新消息）后计数清零可继续派发。
func TestDispatcher_MaxTotalDispatches(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
			{ID: "test_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "test"},
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "ok"}}, toolsReg, mb, agent.NopMemoryPipeline{})
	// 设置总数上限为 2：跨角色合计第 3 次派发应被拒绝。
	d.WithMaxTotalDispatches(2)
	d.RegisterCallTool(toolsReg)

	// 以 meta 身份（顶层，agentID 即 sessionID）派发：限额按 session 合计，与角色对无关。
	ctx := agent.WithAgentID(context.Background(), "session-1")
	targets := []string{"code_assistant", "test_assistant"}
	for i, roleID := range targets {
		res, err := toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
			"role_id": roleID,
			"task":    "job",
		})
		if err != nil {
			t.Fatalf("dispatch %d: %v", i, err)
		}
		if !res.Success {
			t.Fatalf("dispatch %d should succeed: %s", i, res.Error)
		}
	}
	// 第 3 次（不同角色）应被总数限额拒绝。
	res, _ := toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
		"role_id": "code_assistant",
		"task":    "job",
	})
	if res.Success {
		t.Fatal("3rd dispatch should be rejected by dispatch total limit")
	}
	if !strings.Contains(res.Error, "dispatch total limit reached") {
		t.Fatalf("unexpected error: %s", res.Error)
	}

	// 用户新消息触发重置后，可继续派发。
	d.ResetDispatchCounts("session-1")
	res, _ = toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
		"role_id": "code_assistant",
		"task":    "job",
	})
	if !res.Success {
		t.Fatalf("dispatch after reset should succeed: %s", res.Error)
	}
}

// TestDispatcher_KVMemoryInjection 验证 KV 共享记忆注入：子 Agent 派发时读取主 Agent
// 写入的共享记忆并拼到任务前，使被询问协程能看到主 Agent 的关键上下文。
func TestDispatcher_KVMemoryInjection(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "done"}}, toolsReg, mb, agent.NopMemoryPipeline{})

	// 主 Agent 写入共享记忆（可写实例）。
	kv := newTestKVMemory(true)
	_ = kv.Set(context.Background(), "meta:shared", "project uses Go 1.25")
	// Dispatcher 注入共享记忆后端。
	d.WithSharedMemory(kv)

	// 验证只读实例拒绝写入。
	if err := newTestKVMemory(false).Set(context.Background(), "k", "v"); err == nil {
		t.Fatal("read-only KV should reject Set")
	}

	// ExecuteChild 注入共享记忆后执行子 Agent，不 panic 即通过。
	_, err := d.ExecuteChild(context.Background(), "meta", "code_assistant", "write a function")
	if err != nil {
		t.Fatalf("ExecuteChild: %v", err)
	}
}

// testKVMemory 是测试用的 SharedMemoryStore 实现，支持可写/只读。
type testKVMemory struct {
	items    map[string]string
	writable bool
}

func newTestKVMemory(writable bool) *testKVMemory {
	return &testKVMemory{items: make(map[string]string), writable: writable}
}

func (m *testKVMemory) Get(ctx context.Context, key string) (string, error) {
	return m.items[key], nil
}

func (m *testKVMemory) Set(ctx context.Context, key, value string) error {
	if !m.writable {
		return errors.New("read-only")
	}
	m.items[key] = value
	return nil
}

func (m *testKVMemory) Delete(ctx context.Context, key string) error {
	if !m.writable {
		return errors.New("read-only")
	}
	delete(m.items, key)
	return nil
}

// Keys 返回当前内存中所有键的快照，实现 SharedMemoryStore.Keys。
func (m *testKVMemory) Keys(ctx context.Context) []string {
	keys := make([]string, 0, len(m.items))
	for k := range m.items {
		keys = append(keys, k)
	}
	return keys
}

// TestBuildSharedPrefix_Layer3StaleDetection 验证 Layer 3：MD frontmatter mtime 不匹配
// （文件被改）时普通共享记忆槽不再丢弃，照常注入并前置【失效警告】行号漂移警告
// （常量值/签名类结论仍可直接采信，防止"跳过注入"导致子 Agent 从零重读）。
// 旧格式（纯字符串）直接用，向后兼容。
func TestBuildSharedPrefix_Layer3StaleDetection(t *testing.T) {
	// 准备临时文件并记录初始 mtime。
	dir := t.TempDir()
	target := filepath.Join(dir, "stale.go")
	if err := os.WriteFile(target, []byte("v1"), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}
	fi, _ := os.Stat(target)
	origMtime := fi.ModTime().Unix()

	// 构造 dispatcher（不需要真实 provider，只测 buildSharedPrefix 纯函数行为）。
	d := &Dispatcher{}

	// Case 1: MD frontmatter mtime 匹配 -> 拼接 body 前缀。
	kv := newTestKVMemory(true)
	md := tool.EncodeSharedMD("meta", "shared", map[string]int64{target: origMtime}, "stale.go is v1")
	_ = kv.Set(context.Background(), "meta:shared", md)
	d.WithSharedMemory(kv)

	got := d.buildSharedPrefix(context.Background(), "meta", "")
	if !strings.Contains(got, "stale.go is v1") {
		t.Fatalf("expected shared content injected, got: %q", got)
	}
	if !strings.Contains(got, "【共享记忆】") {
		t.Fatalf("expected shared memory marker, got: %q", got)
	}

	// Case 2: 文件被改，mtime 不匹配 -> stale 槽位仍注入，前置【失效警告】行。
	if err := os.WriteFile(target, []byte("v2"), 0644); err != nil {
		t.Fatalf("write v2: %v", err)
	}
	newTime := time.Now().Add(5 * time.Second)
	_ = os.Chtimes(target, newTime, newTime)

	got2 := d.buildSharedPrefix(context.Background(), "meta", "")
	if !strings.Contains(got2, "stale.go is v1") {
		t.Fatalf("expected stale shared still injected (with warning), got: %q", got2)
	}
	if !strings.Contains(got2, "【失效警告】") || !strings.Contains(got2, "行号可能漂移") {
		t.Fatalf("expected stale warning line before injected content, got: %q", got2)
	}
	if !strings.Contains(got2, "【共享记忆】") {
		t.Fatalf("expected shared memory prefix retained for stale entry, got: %q", got2)
	}

	// Case 3: 旧格式（纯字符串）-> 直接用，不校验 mtime。
	kvOld := newTestKVMemory(true)
	_ = kvOld.Set(context.Background(), "meta:shared", "legacy plain summary")
	dOld := &Dispatcher{}
	dOld.WithSharedMemory(kvOld)

	got3 := dOld.buildSharedPrefix(context.Background(), "meta", "")
	if !strings.Contains(got3, "legacy plain summary") {
		t.Fatalf("expected legacy content used as-is, got: %q", got3)
	}
}

// TestBuildSharedPrefix_AntiRereadDiscipline 验证共享前缀尾部固定携带反重读纪律行：
// 注入内容视为已验证、禁止为其区间再 ReadFile；无槽位时前缀为空（纪律行不单独出现）。
// 对应日志事故：2026-08-14 塔防 9 叶子重读契约已摘要的共享代码区（合计 3.7 倍行数）。
func TestBuildSharedPrefix_AntiRereadDiscipline(t *testing.T) {
	d := &Dispatcher{}
	kv := newTestKVMemory(true)
	md := tool.EncodeSharedMD("meta", "shared", nil, "shared helper code excerpt")
	_ = kv.Set(context.Background(), "meta:shared", md)
	d.WithSharedMemory(kv)

	got := d.buildSharedPrefix(context.Background(), "meta", "")
	if !strings.Contains(got, "【读取纪律】") {
		t.Fatalf("expected anti-reread discipline note in prefix, got: %q", got)
	}
	if !strings.Contains(got, "视为已验证事实") || !strings.Contains(got, "无需再用 ReadFile") {
		t.Fatalf("discipline note content wrong, got: %q", got)
	}
	// 纪律行必须在共享记忆内容之后（尾部），不能盖住正文。
	if strings.Index(got, "【读取纪律】") < strings.Index(got, "shared helper code excerpt") {
		t.Fatalf("discipline note should come after shared content, got: %q", got)
	}

	// 无槽位时返回空前缀，纪律行不单独出现。
	dEmpty := &Dispatcher{}
	dEmpty.WithSharedMemory(newTestKVMemory(true))
	if p := dEmpty.buildSharedPrefix(context.Background(), "meta", ""); p != "" {
		t.Fatalf("expected empty prefix without slots, got: %q", p)
	}
}

// TestBuildSharedPrefix_NoFilesSkipsStatCheck 验证 Layer 3 边界：frontmatter files 为空时
// 跳过 stat 校验（无 path 需校验），body 直接拼接。
func TestBuildSharedPrefix_NoFilesSkipsStatCheck(t *testing.T) {
	d := &Dispatcher{}
	kv := newTestKVMemory(true)
	md := tool.EncodeSharedMD("meta", "shared", nil, "pure conclusion no files")
	_ = kv.Set(context.Background(), "meta:shared", md)
	d.WithSharedMemory(kv)

	got := d.buildSharedPrefix(context.Background(), "meta", "")
	if !strings.Contains(got, "pure conclusion no files") {
		t.Fatalf("expected content injected when Files empty, got: %q", got)
	}
}

// TestBuildSharedPrefix_RendersSpecAndShared 验证 buildSharedPrefix 同时渲染 spec 槽位与
// 自由槽位：spec 渲染为【任务规范】，自由槽位渲染为【共享记忆】。
// spec 缺失/stale/解析失败时仅返回【共享记忆】段；两者皆空时返回空串。
func TestBuildSharedPrefix_RendersSpecAndShared(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "game.js")
	if err := os.WriteFile(target, []byte("var x = 1"), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}
	fi, _ := os.Stat(target)
	mtime := fi.ModTime().Unix()

	// Case 1: spec + 自由槽位共存 -> 两段前缀都渲染。
	kv := newTestKVMemory(true)
	spec := tool.Spec{
		Goal:        "canvas 宽度改为 1280",
		Acceptance:  []string{"node -c game.js 通过"},
		Constraints: []string{"不碰其他配置"},
		Files:       []string{target},
	}
	md := tool.EncodeSpecMD("meta", spec, map[string]int64{target: mtime})
	_ = kv.Set(context.Background(), "meta:spec", md)
	_ = kv.Set(context.Background(), "meta:shared", "project context summary")

	d := &Dispatcher{}
	d.WithSharedMemory(kv)
	got := d.buildSharedPrefix(context.Background(), "meta", "")
	if !strings.Contains(got, "【任务规范】") {
		t.Fatalf("expected spec prefix marker, got: %q", got)
	}
	if !strings.Contains(got, "canvas 宽度改为 1280") {
		t.Fatalf("expected goal in prefix, got: %q", got)
	}
	if !strings.Contains(got, "node -c game.js 通过") {
		t.Fatalf("expected acceptance in prefix, got: %q", got)
	}
	if !strings.Contains(got, "【共享记忆】") {
		t.Fatalf("expected shared memory marker, got: %q", got)
	}
	if !strings.Contains(got, "project context summary") {
		t.Fatalf("expected shared content in prefix, got: %q", got)
	}

	// Case 2: 缺失 spec -> 仅返回【共享记忆】段。
	d2 := &Dispatcher{}
	kv2 := newTestKVMemory(true)
	_ = kv2.Set(context.Background(), "meta:shared", "only shared")
	d2.WithSharedMemory(kv2)
	got2 := d2.buildSharedPrefix(context.Background(), "meta", "")
	if strings.Contains(got2, "【任务规范】") {
		t.Fatalf("expected no spec marker when missing, got: %q", got2)
	}
	if !strings.Contains(got2, "only shared") {
		t.Fatalf("expected shared content, got: %q", got2)
	}

	// Case 3: 完全无槽位 -> 空串。
	d3 := &Dispatcher{}
	d3.WithSharedMemory(newTestKVMemory(true))
	if got3 := d3.buildSharedPrefix(context.Background(), "meta", ""); got3 != "" {
		t.Fatalf("expected empty when no slots, got: %q", got3)
	}

	// Case 4: spec stale（文件被改 mtime 不匹配）-> 跳过 spec 段。
	newTime := time.Now().Add(5 * time.Second)
	_ = os.Chtimes(target, newTime, newTime)
	got4 := d.buildSharedPrefix(context.Background(), "meta", "")
	if strings.Contains(got4, "【任务规范】") {
		t.Fatalf("expected no spec marker when stale, got: %q", got4)
	}
	if !strings.Contains(got4, "project context summary") {
		t.Fatalf("expected shared content still present, got: %q", got4)
	}
}

// TestHasFreshSpec 验证 SpecEnforcementEnabled 校验逻辑。
// spec 存在、新鲜、Goal 非空、Acceptance 非空时返回 true；缺失/内容非法/文件 stale 分别给区分文案。
func TestHasFreshSpec(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "foo.js")
	if err := os.WriteFile(target, []byte("v1"), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}
	fi, _ := os.Stat(target)
	mtime := fi.ModTime().Unix()

	// Case 1: 合法 spec -> true。
	kv := newTestKVMemory(true)
	spec := tool.Spec{Goal: "g", Acceptance: []string{"a"}}
	md := tool.EncodeSpecMD("meta", spec, map[string]int64{target: mtime})
	_ = kv.Set(context.Background(), "meta:spec", md)
	d := &Dispatcher{}
	d.WithSharedMemory(kv)
	ok, reason := d.hasFreshSpec(context.Background(), "meta", "")
	if !ok {
		t.Fatalf("expected hasFreshSpec=true for valid spec, got reason=%q", reason)
	}

	// Case 2: spec 缺失 -> false + missing 文案。
	d2 := &Dispatcher{}
	d2.WithSharedMemory(newTestKVMemory(true))
	ok2, reason2 := d2.hasFreshSpec(context.Background(), "meta", "")
	if ok2 || !strings.Contains(reason2, "missing") {
		t.Fatalf("expected missing reason, ok=%v reason=%q", ok2, reason2)
	}

	// Case 3: Acceptance 空 -> false + invalid 文案。
	spec3 := tool.Spec{Goal: "g"}
	md3 := tool.EncodeSpecMD("meta", spec3, nil)
	kv3 := newTestKVMemory(true)
	_ = kv3.Set(context.Background(), "meta:spec", md3)
	d3 := &Dispatcher{}
	d3.WithSharedMemory(kv3)
	ok3, reason3 := d3.hasFreshSpec(context.Background(), "meta", "")
	if ok3 || !strings.Contains(reason3, "invalid") {
		t.Fatalf("expected invalid reason, ok=%v reason=%q", ok3, reason3)
	}

	// Case 4: 文件被改（mtime 不匹配）-> false + stale 文案 + 失配路径。
	kv4 := newTestKVMemory(true)
	_ = kv4.Set(context.Background(), "meta:spec", tool.EncodeSpecMD("meta", spec, map[string]int64{target: mtime}))
	d4 := &Dispatcher{}
	d4.WithSharedMemory(kv4)
	// 先通过一次再改文件。
	if ok, _ := d4.hasFreshSpec(context.Background(), "meta", ""); !ok {
		t.Fatal("expected fresh before modification")
	}
	newT4 := fi.ModTime().Add(7 * time.Second)
	_ = os.Chtimes(target, newT4, newT4)
	if ok4, reason4 := d4.hasFreshSpec(context.Background(), "meta", ""); ok4 {
		t.Fatal("expected stale=false after file modified")
	} else if !strings.Contains(reason4, "stale") || !strings.Contains(reason4, target) {
		t.Fatalf("stale reason should list mismatched path, got: %q", reason4)
	}

	// Case 5: files 只含持续增长目录（logs/）下文件 -> 豁免 mtime，视为新鲜。
	// 模拟系统日志被持续追加：先记录 mtime 再触摸修改。
	logDir := filepath.Join(dir, "logs", "tui")
	if err := os.MkdirAll(logDir, 0755); err != nil {
		t.Fatalf("mkdir logs: %v", err)
	}
	logFile := filepath.Join(logDir, "2026-08-10.log")
	if err := os.WriteFile(logFile, []byte("line1\n"), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}
	lfi, _ := os.Stat(logFile)
	kv5 := newTestKVMemory(true)
	_ = kv5.Set(context.Background(), "meta:spec", tool.EncodeSpecMD("meta", spec, map[string]int64{logFile: lfi.ModTime().Unix()}))
	d5 := &Dispatcher{}
	d5.WithSharedMemory(kv5)
	// 系统继续写日志（mtime 前移 10s），spec 仍应视为新鲜。
	newTime := lfi.ModTime().Add(10 * time.Second)
	_ = os.Chtimes(logFile, newTime, newTime)
	if ok5, reason5 := d5.hasFreshSpec(context.Background(), "meta", ""); !ok5 {
		t.Fatalf("growing file (logs/) should be exempt from mtime check, reason=%q", reason5)
	}

	// Case 6: logs/ 豁免不波及普通源码：普通文件 stale 仍判 stale（#12 一致性语义不回归）。
	// 独立文件，避免 Case 4 的 Chtimes 污染本用例的初始 mtime。
	target6 := filepath.Join(dir, "foo6.js")
	if err := os.WriteFile(target6, []byte("v1"), 0644); err != nil {
		t.Fatalf("write foo6.js: %v", err)
	}
	fi6, _ := os.Stat(target6)
	kv6 := newTestKVMemory(true)
	_ = kv6.Set(context.Background(), "meta:spec", tool.EncodeSpecMD("meta", spec, map[string]int64{target6: fi6.ModTime().Unix()}))
	d6 := &Dispatcher{}
	d6.WithSharedMemory(kv6)
	d6.WithSpecEnforcement(true)
	// 先通过校验一次。
	if msg, _ := d6.checkSpecBeforeDispatch(context.Background(), "meta", ""); msg != "" {
		t.Fatalf("expected pass before modification, got: %q", msg)
	}
	// 改普通文件 → stale（checkSpecBeforeDispatch 文案区分且列出路径）。
	newTime6 := fi6.ModTime().Add(5 * time.Second)
	_ = os.Chtimes(target6, newTime6, newTime6)
	if msg, _ := d6.checkSpecBeforeDispatch(context.Background(), "meta", ""); msg == "" {
		t.Fatal("expected spec check failure after normal file modified")
	} else if !strings.Contains(msg, "stale") || !strings.Contains(msg, target6) {
		t.Fatalf("stale message should distinguish and list path, got: %q", msg)
	}
}

// captureProvider 捕获最后一次 Generate 收到的请求，用于断言系统提示词与任务文本。
type captureProvider struct {
	lastReq *blades.ModelRequest
}

func (m *captureProvider) Generate(ctx context.Context, req *blades.ModelRequest) (*blades.ModelResponse, error) {
	m.lastReq = req
	return &blades.ModelResponse{Message: blades.AssistantMessage("done")}, nil
}

func (m *captureProvider) Name() string { return "capture" }

// TestDispatcher_DomainResponsibilityInjection 验证 role_id="domain" 且携带
// domain+responsibility 时：身份头注入系统提示词（含原通用领域纪律），
// 任务文本带【你的领域】前缀；固定助手不受影响。
func TestDispatcher_DomainResponsibilityInjection(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent: config.MetaAgentConfig{
			SystemPrompt: "meta",
			ModelConfig:  types.AgentModelConfig{Provider: "mock"},
		},
		DomainAgent: config.DomainAgentConfig{
			ModelConfig:  types.AgentModelConfig{Provider: "mock"},
			SystemPrompt: "通用领域纪律",
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	cp := &captureProvider{}
	d := NewDispatcher(reg, &mockModelFactory{provider: cp}, toolsReg, nil, agent.NopMemoryPipeline{})

	roleDef := reg.Get("domain")
	if roleDef == nil {
		t.Fatal("domain role not registered")
	}
	_, _, err := d.runSubAgentOnce(context.Background(), "meta", "meta/domain-1", *roleDef,
		"实现 config.js 数值表", "配置", "负责 config.js/index.html/css；禁止碰 js/engine 下文件", "", "none")
	if err != nil {
		t.Fatalf("runSubAgentOnce: %v", err)
	}
	if cp.lastReq == nil {
		t.Fatal("provider not called")
	}
	// 系统提示词：身份头 + 职责 + 原通用纪律。
	instr := cp.lastReq.Instruction.Text()
	if !strings.Contains(instr, "你是负责【配置】领域的 DomainAgent") {
		t.Fatalf("system prompt missing identity header: %q", instr)
	}
	if !strings.Contains(instr, "负责 config.js/index.html/css") {
		t.Fatalf("system prompt missing responsibility: %q", instr)
	}
	if !strings.Contains(instr, "通用领域纪律") {
		t.Fatalf("system prompt lost base template: %q", instr)
	}
	// 缓存优化（2026-08-15）：身份头须在通用模板之后（末尾），保证所有领域 Agent
	// 共享 envBlock+通用 prompt 的逐字节一致前缀，DeepSeek/glm 前缀缓存可跨领域复用。
	if strings.Index(instr, "你是负责【配置】领域") < strings.Index(instr, "通用领域纪律") {
		t.Fatalf("identity header must come AFTER base template (prefix-cache sharing): %q", instr)
	}
	// 任务文本：带【你的领域】前缀。
	if len(cp.lastReq.Messages) == 0 {
		t.Fatal("no messages in request")
	}
	first := cp.lastReq.Messages[0].Text()
	if !strings.Contains(first, "【你的领域】配置") {
		t.Fatalf("task missing domain prefix: %q", first)
	}
	if !strings.Contains(first, "实现 config.js 数值表") {
		t.Fatalf("task lost original text: %q", first)
	}
}

// TestDispatcher_DomainResponsibilityRequired 验证 role_id="domain" 但缺 responsibility
// 时被硬拒绝：LLM 经常省略该字段导致 DomainAgent 拿到通用 prompt 无职责边界，
// 此处强制报错让 MetaAgent 在下一轮补填。
func TestDispatcher_DomainResponsibilityRequired(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent: config.MetaAgentConfig{
			SystemPrompt: "meta",
			ModelConfig:  types.AgentModelConfig{Provider: "mock"},
		},
		DomainAgent: config.DomainAgentConfig{
			ModelConfig:  types.AgentModelConfig{Provider: "mock"},
			SystemPrompt: "通用领域纪律",
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "done"}}, toolsReg, nil, agent.NopMemoryPipeline{})
	d.RegisterCallTool(toolsReg)

	ctx := agent.WithAgentID(context.Background(), "meta")
	res, _ := toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
		"role_id": "domain",
		"domain":  "配置",
		"task":    "实现 config.js",
	})
	if res.Success {
		t.Fatal("expected rejection when role_id=domain lacks responsibility")
	}
	if !strings.Contains(res.Error, "responsibility is required") {
		t.Fatalf("unexpected error: %s", res.Error)
	}
}

// ---- TODO #29 派发执行模式：mode 穿透 + 三引擎 dispatch 级验证 ----

// scriptedProvider 按调用顺序返回预设文本；供 mode 引擎穿透测试使用（超出脚本返回尾串）。
type scriptedProvider struct {
	mu      sync.Mutex
	replies []string
	calls   int
}

func (m *scriptedProvider) Generate(ctx context.Context, req *blades.ModelRequest) (*blades.ModelResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	text := "out of script"
	if m.calls < len(m.replies) {
		text = m.replies[m.calls]
	}
	m.calls++
	return &blades.ModelResponse{Message: blades.AssistantMessage(text)}, nil
}

func (m *scriptedProvider) callsCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

// waitMailboxDrain 轮询父邮箱直到收到一条消息，返回其正文。
func waitMailboxDrain(t *testing.T, mb *mailbox.Mailbox, parent string) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if msgs := mb.Drain(parent); len(msgs) > 0 {
			return msgs[0].Body
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for sub-agent mailbox message")
	return ""
}

// TestDispatch_ModeReflection 验证 mode=reflection 穿透到引擎：子 Agent 产出后
// 经自检辅助 LLM 判定通过（额外一次 provider 调用 = 自检调用），结果回传父邮箱。
func TestDispatch_ModeReflection(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	sp := &scriptedProvider{replies: []string{"done", `{"pass": true, "feedback": ""}`}}
	d := NewDispatcher(reg, &mockModelFactory{provider: sp}, toolsReg, mb, agent.NopMemoryPipeline{})
	d.RegisterCallTool(toolsReg)
	d.WithEngineConfig(2, 8)

	ctx := agent.WithAgentID(context.Background(), "meta")
	res, err := toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
		"role_id": "code_assistant",
		"task":    "write tests",
		"mode":    "reflection",
	})
	if err != nil || !res.Success {
		t.Fatalf("dispatch failed: err=%v res=%+v", err, res)
	}
	// reflection 引擎 judge 通过后完成摘要带【校验:通过(L2 rubric)】前缀（TODO #43）。
	if body := waitMailboxDrain(t, mb, "meta"); !strings.HasPrefix(body, "【校验:通过(L2 rubric)】\ndone") {
		t.Fatalf("expected summary 'done', got %q", body)
	}
	// 1 次 ReAct 产出 + 1 次自检辅助调用（证明 reflection 引擎被选中执行）。
	if got := sp.callsCount(); got != 2 {
		t.Fatalf("expected 2 provider calls (1 react + 1 reflect), got %d", got)
	}
}

// TestDispatch_ModePlanExecute 验证 mode=plan_execute 穿透：先规划（辅助调用）再
// 逐步执行（2 步 + 汇总），计划落 board（TUI 可见），最终结果回传父邮箱。
func TestDispatch_ModePlanExecute(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	bm := board.NewManager()
	sp := &scriptedProvider{replies: []string{
		`[{"title": "写配置", "instruction": "写 config.js"}, {"title": "写逻辑", "instruction": "写 game.js"}]`,
		"s1 done", "s2 done", "final",
	}}
	d := NewDispatcher(reg, &mockModelFactory{provider: sp}, toolsReg, mb, agent.NopMemoryPipeline{})
	d.RegisterCallTool(toolsReg)
	d.WithEngineConfig(2, 8)
	d.WithBoard(bm.Get, bm.GetOrCreate)

	ctx := tool.WithSessionID(agent.WithAgentID(context.Background(), "session-1"), "session-1")
	res, err := toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
		"role_id":     "code_assistant",
		"task":        "build a tower defense game",
		"mode":        "plan_execute",
		"verify_kind": "none", // 本测试验证 plan_execute 引擎步数，校验分层无关
	})
	if err != nil || !res.Success {
		t.Fatalf("dispatch failed: err=%v res=%+v", err, res)
	}
	if body := waitMailboxDrain(t, mb, "session-1"); !strings.HasPrefix(body, "final") {
		t.Fatalf("expected summary 'final', got %q", body)
	}
	// 1 次规划 + 2 步 + 1 次汇总 = 4 次 provider 调用。
	if got := sp.callsCount(); got != 4 {
		t.Fatalf("expected 4 provider calls (1 plan + 2 steps + 1 finalize), got %d", got)
	}
	// 计划落板：session-1 看板应含 2 个计划任务。
	b := bm.Get("session-1")
	if b == nil {
		t.Fatal("board not created for session-1")
	}
	if tasks := b.Snapshot().Tasks; len(tasks) != 2 {
		t.Fatalf("expected 2 plan tasks on board, got %d", len(tasks))
	}
}

// TestDispatch_ModeValidation 非法 mode 拒绝（单派与批量逐项）。
func TestDispatch_ModeValidation(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "done"}}, toolsReg, mailbox.New(), agent.NopMemoryPipeline{})
	d.RegisterCallTool(toolsReg)

	ctx := agent.WithAgentID(context.Background(), "meta")
	// 单派非法 mode。
	res, err := toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
		"role_id": "code_assistant", "task": "t", "mode": "hyper",
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !strings.Contains(res.Error, "unknown mode") {
		t.Fatalf("expected unknown mode error, got: %s", res.Error)
	}
	// 批量含非法 mode 项。
	res2, _ := toolsReg.Dispatch(ctx, "call_sub_agents", map[string]any{
		"tasks": []any{
			map[string]any{"role_id": "code_assistant", "task": "t", "mode": "hyper"},
		},
	})
	if !strings.Contains(res2.Error, "unknown mode") {
		t.Fatalf("expected unknown mode error in batch, got: %s", res2.Error)
	}
	// 合法 mode 全枚举放行（react/reflection/plan_execute 空串）。
	for _, mode := range []string{"", "react", "reflection", "plan_execute"} {
		args := map[string]any{"role_id": "code_assistant", "task": "t"}
		if mode != "" {
			args["mode"] = mode
		}
		res3, _ := toolsReg.Dispatch(ctx, "call_sub_agent", args)
		if !res3.Success {
			t.Fatalf("mode=%q should pass validation, got: %s", mode, res3.Error)
		}
	}
}

// TestValidateDispatchArgs_TaskSoftLanding task 超长软着陆（TODO #38-3；上限放开 3000/4000 见 TODO #35）：
// <=3000 runes 干净放行；3000-4000 轻微超限放行并附压缩警告（不再硬拒白烧 MetaAgent 往返）；
// >4000 仍硬拒绝（全量规格转贴区间）。
func TestValidateDispatchArgs_TaskSoftLanding(t *testing.T) {
	d := NewDispatcher(nil, nil, nil, nil, agent.NopMemoryPipeline{})
	ok := strings.Repeat("字", 3000)
	if msg, warning := d.validateDispatchArgs("code_assistant", ok, "", "", "", ""); msg != "" || warning != "" {
		t.Fatalf("<=3000 should pass clean: msg=%q warning=%q", msg, warning)
	}
	soft := strings.Repeat("字", 3100)
	msg, warning := d.validateDispatchArgs("code_assistant", soft, "", "", "", "")
	if msg != "" || warning == "" || !strings.Contains(warning, "放行") {
		t.Fatalf("3000-4000 should soft-land with warning: msg=%q warning=%q", msg, warning)
	}
	hard := strings.Repeat("字", 4100)
	msg, warning = d.validateDispatchArgs("code_assistant", hard, "", "", "", "")
	if msg == "" || !strings.Contains(msg, "task too long") || warning != "" {
		t.Fatalf(">4000 should hard reject: msg=%q warning=%q", msg, warning)
	}
}

// TestValidateDispatchArgs_TaskRuneLimitsOverride WithTaskRuneLimits 覆盖默认档位（TODO #35）。
func TestValidateDispatchArgs_TaskRuneLimitsOverride(t *testing.T) {
	d := NewDispatcher(nil, nil, nil, nil, agent.NopMemoryPipeline{}).WithTaskRuneLimits(1000, 1500)
	if msg, _ := d.validateDispatchArgs("code_assistant", strings.Repeat("字", 1000), "", "", "", ""); msg != "" {
		t.Fatalf("<=soft should pass: %q", msg)
	}
	if _, warning := d.validateDispatchArgs("code_assistant", strings.Repeat("字", 1200), "", "", "", ""); warning == "" {
		t.Fatal("soft-hard range should soft-land with warning")
	}
	if msg, _ := d.validateDispatchArgs("code_assistant", strings.Repeat("字", 1600), "", "", "", ""); msg == "" {
		t.Fatal(">hard should reject")
	}
	// 0 值参数回落默认，不改档。
	d2 := NewDispatcher(nil, nil, nil, nil, agent.NopMemoryPipeline{}).WithTaskRuneLimits(0, 0)
	if msg, _ := d2.validateDispatchArgs("code_assistant", strings.Repeat("字", 3000), "", "", "", ""); msg != "" {
		t.Fatalf("zero values should keep defaults: %q", msg)
	}
}

// TestCallSubAgent_TaskSoftLandingSuccess 软着陆穿透到工具结果：
// 3100 runes 派发成功且 Output 含压缩警告；4100 runes 校验拒绝（Category=validation_rejected）。
func TestCallSubAgent_TaskSoftLandingSuccess(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles:  []types.RoleDefinition{{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"}},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "done"}}, toolsReg, mb, agent.NopMemoryPipeline{})
	d.RegisterCallTool(toolsReg)
	ctx := agent.WithAgentID(context.Background(), "meta")

	// 3100 runes：软着陆——派发成功，Output 附警告。
	res, err := toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
		"role_id": "code_assistant",
		"task":    strings.Repeat("字", 3100),
	})
	if err != nil || !res.Success {
		t.Fatalf("3100-rune task should dispatch with warning: success=%v err=%v error=%q", res.Success, err, res.Error)
	}
	if !strings.Contains(res.Output, "警告") {
		t.Fatalf("soft-landed dispatch output should carry warning, got: %q", res.Output)
	}

	// 4100 runes：硬拒。
	res2, err2 := toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
		"role_id": "code_assistant",
		"task":    strings.Repeat("字", 4100),
	})
	if res2.Success || err2 != nil {
		t.Fatalf("4100-rune task should be rejected: success=%v err=%v", res2.Success, err2)
	}
	if !strings.Contains(res2.Error, "task too long") || res2.Category != tool.ResultCategoryValidationRejected {
		t.Fatalf("expected validation rejection with task too long, got: %q category=%q", res2.Error, res2.Category)
	}
}

// TestSaveBlockRecord_FailureCounter 验证块记忆写入失败观测计数：
// 连续失败累加、成功写入重置（计数仅为告警观测，不阻断主流程）。
func TestSaveBlockRecord_FailureCounter(t *testing.T) {
	rec := &types.KnowledgeRecord{Meta: map[string]any{"sub_agent_id": "s1"}}
	ctx := context.Background()

	// 连续失败：计数累加。
	failSaver := &mockBlockMemorySaver{err: errors.New("embedding endpoint 404")}
	d := NewDispatcher(nil, nil, nil, nil, agent.NopMemoryPipeline{}).
		WithBlockMemorySaver(failSaver, true)
	d.saveBlockRecord(ctx, rec, "block memory")
	d.saveBlockRecord(ctx, rec, "block memory")
	if got := d.blockSaveFailures.Load(); got != 2 {
		t.Errorf("failures = %d, want 2", got)
	}

	// 成功写入：计数归零。
	okSaver := &mockBlockMemorySaver{}
	d2 := NewDispatcher(nil, nil, nil, nil, agent.NopMemoryPipeline{}).
		WithBlockMemorySaver(okSaver, true)
	d2.saveBlockRecord(ctx, rec, "block memory")
	if got := d2.blockSaveFailures.Load(); got != 0 {
		t.Errorf("failures after success = %d, want 0", got)
	}

	// 失败后转成功：计数重置。
	d3 := NewDispatcher(nil, nil, nil, nil, agent.NopMemoryPipeline{}).
		WithBlockMemorySaver(failSaver, true)
	d3.saveBlockRecord(ctx, rec, "block memory")
	d3.saveBlockRecord(ctx, rec, "block memory")
	d3.saver = okSaver
	d3.saveBlockRecord(ctx, rec, "block memory")
	if got := d3.blockSaveFailures.Load(); got != 0 {
		t.Errorf("failures after mixed = %d, want 0", got)
	}
}

// TestRenderSpecPrefix_ScopeNote 验证规范前缀带范围锚定说明：
// 子 Agent 看到的是父 Agent 全局目标（常含多领域拆分），必须锚定自己的 task 范围，
// 防止 thinking 模型把"其他 Agent 的职责/进度"当自己的状态空转等待（2026-08-13 实证）。
func TestRenderSpecPrefix_ScopeNote(t *testing.T) {
	got := renderSpecPrefix(specMirror{
		Goal:       "对项目进行三项修改",
		Acceptance: []string{"验收1"},
		Files:      []string{"a.js"},
	})
	if !strings.Contains(got, specPrefixMarker) {
		t.Fatalf("应带【任务规范】前缀，got: %s", got)
	}
	if !strings.Contains(got, "【范围】") || !strings.Contains(got, "父 Agent 的全局背景") {
		t.Fatalf("应带范围锚定说明，got: %s", got)
	}
}

// imageCaptureProvider 捕获最近一次 Generate 请求（含消息列表）的 mock provider。
type imageCaptureProvider struct {
	mu      sync.Mutex
	lastReq *blades.ModelRequest
}

func (p *imageCaptureProvider) Generate(ctx context.Context, req *blades.ModelRequest) (*blades.ModelResponse, error) {
	p.mu.Lock()
	p.lastReq = req
	p.mu.Unlock()
	return &blades.ModelResponse{Message: blades.AssistantMessage("done")}, nil
}

func (p *imageCaptureProvider) Name() string { return "mock-img-capture" }

// TestDispatchOne_PropagatesUserImages 验证用户图片（Alt+V 粘贴）经 ctx 带外
// 穿透到子 Agent：call_sub_agent Execute 的父 ctx 携图时，子 Agent 首轮 LLM
// 请求的首条 user 消息挂 DataPart；无图 ctx 零变化（纯文本）。
func TestDispatchOne_PropagatesUserImages(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	prov := &imageCaptureProvider{}
	d := NewDispatcher(reg, &mockModelFactory{provider: prov}, toolsReg, mb, agent.NopMemoryPipeline{})
	d.RegisterCallTool(toolsReg)

	pngB64 := base64.StdEncoding.EncodeToString([]byte{0x89, 0x50, 0x4E, 0x47})
	imgs := []tool.ResultImage{{MIMEType: "image/png", Data: []byte(pngB64)}}
	ctx := agent.WithUserImages(agent.WithAgentID(context.Background(), "meta"), imgs)

	res, err := toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
		"role_id":     "code_assistant",
		"task":        "按 [image:1] 实现界面",
		"verify_kind": "none",
	})
	if err != nil {
		t.Fatalf("dispatch failed: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected success, got error: %s", res.Error)
	}

	// 等子 Agent 完成（邮箱收到摘要）。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mb.Drain("meta")) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	prov.mu.Lock()
	req := prov.lastReq
	prov.mu.Unlock()
	if req == nil || len(req.Messages) == 0 {
		t.Fatal("未捕获到子 Agent LLM 请求")
	}
	// 首条消息应为带图 user（系统提示词由 provider 层另行注入或不在 req.Messages，
	// 此处只断言存在一条含 DataPart 的 user 消息且文本含任务占位符）。
	found := false
	for _, m := range req.Messages {
		if m.Role != blades.RoleUser {
			continue
		}
		hasImg, hasText := false, false
		for _, part := range m.Parts {
			switch v := part.(type) {
			case blades.DataPart:
				if v.MIMEType == blades.MIMEImagePNG && len(v.Bytes) == 4 {
					hasImg = true
				}
			case blades.TextPart:
				if strings.Contains(v.Text, "[image:1]") {
					hasText = true
				}
			}
		}
		if hasImg && hasText {
			found = true
		}
	}
	if !found {
		t.Fatalf("子 Agent 首轮请求应含带图 user 消息, messages=%+v", req.Messages)
	}
}

// TestSendMessageTool_MislabeledInquiryHint 验证"把问句标成 reply/info"时工具就地提示
// 发送方（2026-09-17 实证：meta 用 reply 发「进度询问」给 domain，对方整段任务零回复）。
// 只提示不拒绝：消息照常投递，Output 末尾追加一条改发 request 的提示。
func TestSendMessageTool_MislabeledInquiryHint(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	mb := mailbox.New()
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "x"}}, toolsReg, mb, agent.NopMemoryPipeline{})
	d.RegisterMessagingTool(toolsReg)
	ctx := agent.WithAgentID(context.Background(), "sess-1")

	// 问句 + reply → 提示改发 request（消息仍然投递成功）。
	res, _ := toolsReg.Dispatch(ctx, "send_message", map[string]any{
		"to_agent_id": "sess-1/domain-1", "subject": "进度询问: engine.js 与测试状态",
		"body": "请简短回复你本人当前进度", "message_type": "reply",
	})
	if !res.Success {
		t.Fatalf("mislabeled inquiry must still be delivered: %s", res.Error)
	}
	if !strings.Contains(res.Output, "message_type=request 重发") {
		t.Fatalf("expected request hint, got: %s", res.Output)
	}

	// 真回复（无问句特征）→ 不提示。
	res, _ = toolsReg.Dispatch(ctx, "send_message", map[string]any{
		"to_agent_id": "sess-1/domain-1", "subject": "计划修改意见",
		"body": "步骤 3 请补充错误处理", "message_type": "reply",
	})
	if strings.Contains(res.Output, "重发") {
		t.Fatalf("plain reply must not be flagged: %s", res.Output)
	}

	// request 类型永不提示。
	res, _ = toolsReg.Dispatch(ctx, "send_message", map[string]any{
		"to_agent_id": "sess-1/domain-1", "subject": "进度询问: engine.js", "message_type": "request",
	})
	if strings.Contains(res.Output, "重发") {
		t.Fatalf("request must not be flagged: %s", res.Output)
	}
}

// TestDispatch_TeamBudgetGate B-04：会话 token 预算达上限后拒绝新增派发。
func TestDispatch_TeamBudgetGate(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{SystemPrompt: "meta", ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "mock"}},
		FixedRoles: []types.RoleDefinition{
			{ID: "code_assistant", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "code"},
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "ok"}}, toolsReg, mailbox.New(), agent.NopMemoryPipeline{})
	d.RegisterCallTool(toolsReg)
	d.WithTeamBudgetCheck(func(sessionID string) bool { return sessionID == "session-1" })

	ctx := agent.WithAgentID(context.Background(), "session-1")
	res, err := toolsReg.Dispatch(ctx, "call_sub_agent", map[string]any{
		"role_id":     "code_assistant",
		"task":        "job",
		"verify_kind": "none",
	})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if res.Success || !strings.Contains(res.Error, "token 预算") {
		t.Fatalf("budget exceeded should reject dispatch, got success=%v err=%q", res.Success, res.Error)
	}
}

// ---------------------------------------------------------------------------
// 2026-11-24 WP1：模块主责/横向拆分门禁（shadow 记录、enforce 拒派）
// ---------------------------------------------------------------------------

func newModuleGateTestDispatcher(t *testing.T, mode string) (*Dispatcher, *tool.Registry) {
	t.Helper()
	cfg := &config.RoleConfigFile{
		MetaAgent: config.MetaAgentConfig{
			SystemPrompt: "meta",
			ModelConfig:  types.AgentModelConfig{Provider: "mock"},
		},
		FixedRoles: []types.RoleDefinition{
			{ID: "layer_stub", Type: enums.RoleTypeFixed, CanBeCalled: true, SystemPrompt: "layer", SpecExempt: true},
		},
	}
	reg := role.NewRegistry(cfg)
	toolsReg := tool.NewBuiltinRegistry(t.TempDir(), nil, nil)
	d := NewDispatcher(reg, &mockModelFactory{provider: &mockProvider{text: "done"}}, toolsReg, mailbox.New(), agent.NopMemoryPipeline{})
	d.RegisterCallTool(toolsReg)
	d.WithModuleResponsibilityGate(mode)
	return d, toolsReg
}

func dispatchWithModule(t *testing.T, toolsReg *tool.Registry, args map[string]any) *tool.Result {
	t.Helper()
	ctx := agent.WithAgentID(context.Background(), "sess-mod/meta")
	ctx = tool.WithSessionID(ctx, "sess-mod")
	base := map[string]any{"role_id": "layer_stub", "task": "做模块的一部分", "verify_kind": "none"}
	for k, v := range args {
		base[k] = v
	}
	res, err := toolsReg.Dispatch(ctx, "call_sub_agent", base)
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	return res
}

// TestModuleGate_ShadowRecordsHorizontalSplit 横向层拆分缺集成主责：
// shadow 放行但记录本应拒绝（含警告回给父 Agent）。
func TestModuleGate_ShadowRecordsHorizontalSplit(t *testing.T) {
	d, toolsReg := newModuleGateTestDispatcher(t, ModuleGateShadow)
	res := dispatchWithModule(t, toolsReg, map[string]any{
		"module_id":           "order-list",
		"responsibility_kind": "horizontal_layer",
	})
	if !res.Success {
		t.Fatalf("shadow 必须放行, got error=%s", res.Error)
	}
	if !strings.Contains(res.Output, "模块主责门禁") || !strings.Contains(res.Output, "integration_owner_agent_id") {
		t.Fatalf("shadow 应回结构化警告, got %q", res.Output)
	}
	rej := d.ModuleRejections("sess-mod")
	if len(rej) == 0 || rej[len(rej)-1].Enforced {
		t.Fatalf("shadow 应记录未强制的拒绝: %+v", rej)
	}
}

// TestModuleGate_EnforceRejectsHorizontalSplit enforce 下同样输入直接拒派。
func TestModuleGate_EnforceRejectsHorizontalSplit(t *testing.T) {
	_, toolsReg := newModuleGateTestDispatcher(t, ModuleGateEnforce)
	res := dispatchWithModule(t, toolsReg, map[string]any{
		"module_id":           "order-list",
		"responsibility_kind": "horizontal_layer",
	})
	if res.Success {
		t.Fatalf("enforce 必须拒派, got %q", res.Output)
	}
	if res.Category != tool.ResultCategoryValidationRejected || !strings.Contains(res.Error, "模块主责门禁拒绝派发") {
		t.Fatalf("拒绝原因不符: %+v", res)
	}
}

// TestModuleGate_EnforceRejectsSecondVerticalOwner 同模块第二个垂直主责被拒：
// 责任分裂的机器门禁依据是 module_id + 职责字段，不是名字里有没有"前端/后端"。
func TestModuleGate_EnforceRejectsSecondVerticalOwner(t *testing.T) {
	d, toolsReg := newModuleGateTestDispatcher(t, ModuleGateEnforce)
	if res := dispatchWithModule(t, toolsReg, map[string]any{
		"module_id": "order-list", "responsibility_kind": "vertical_module",
	}); !res.Success {
		t.Fatalf("首个垂直主责应放行: %s", res.Error)
	}
	if recs := d.ModuleAssignments("sess-mod"); len(recs) != 1 || recs[0].OwnerAgentID == "" {
		t.Fatalf("首个垂直派发必须登记为模块主责: %+v", recs)
	}
	res := dispatchWithModule(t, toolsReg, map[string]any{
		"module_id": "order-list", "responsibility_kind": "vertical_module",
	})
	if res.Success {
		t.Fatalf("第二个垂直主责必须被拒, got %q", res.Output)
	}
	if !strings.Contains(res.Error, "已有垂直主责") {
		t.Fatalf("拒绝原因应指出已有垂直主责: %s", res.Error)
	}
}

// TestModuleGate_EnforceDependencyNeedsContract 依赖模块既无契约也无豁免 → 拒派。
func TestModuleGate_EnforceDependencyNeedsContract(t *testing.T) {
	_, toolsReg := newModuleGateTestDispatcher(t, ModuleGateEnforce)
	// 依赖模块未登记：无法确认契约状态 → 拒绝。
	res := dispatchWithModule(t, toolsReg, map[string]any{
		"module_id":          "order-list",
		"depends_on_modules": []any{"auth"},
	})
	if res.Success || !strings.Contains(res.Error, "依赖模块 auth") {
		t.Fatalf("未声明依赖模块应拒派: %+v", res)
	}
	// 先登记 auth（无契约、无豁免），再派发依赖它的模块 → 仍拒绝。
	if r := dispatchWithModule(t, toolsReg, map[string]any{
		"module_id": "auth", "responsibility_kind": "vertical_module",
	}); !r.Success {
		t.Fatalf("auth 模块本身应可派发: %s", r.Error)
	}
	res = dispatchWithModule(t, toolsReg, map[string]any{
		"module_id":          "order-list",
		"depends_on_modules": []any{"auth"},
	})
	if res.Success || !strings.Contains(res.Error, "contract_id") {
		t.Fatalf("依赖无契约模块必须拒派: %+v", res)
	}
}

// TestModuleGate_HorizontalExceptionAllowed 横向例外（理由+集成主责齐备）放行，
// 且不抢走模块主责（主责仍由垂直派发者持有）。
func TestModuleGate_HorizontalExceptionAllowed(t *testing.T) {
	d, toolsReg := newModuleGateTestDispatcher(t, ModuleGateEnforce)
	if r := dispatchWithModule(t, toolsReg, map[string]any{
		"module_id": "order-list", "responsibility_kind": "vertical_module",
	}); !r.Success {
		t.Fatalf("垂直主责应放行: %s", r.Error)
	}
	res := dispatchWithModule(t, toolsReg, map[string]any{
		"module_id":                  "order-list",
		"responsibility_kind":        "horizontal_layer",
		"split_reason":               "后端接口需独立并行实现",
		"integration_owner_agent_id": "sess-mod/order-list-owner",
	})
	if !res.Success {
		t.Fatalf("横��例外应放行: %s", res.Error)
	}
	recs := d.ModuleAssignments("sess-mod")
	if len(recs) != 1 || recs[0].OwnerAgentID == "" {
		t.Fatalf("横向例外不得剥夺模块主责: %+v", recs)
	}
	if len(recs[0].DispatchedAgentIDs) != 2 {
		t.Fatalf("横向例外的派发应登记参与关系: %+v", recs[0])
	}
}

// TestModuleGate_OffZeroBehavior 门禁关闭：不记录、不改行为。
func TestModuleGate_OffZeroBehavior(t *testing.T) {
	d, toolsReg := newModuleGateTestDispatcher(t, ModuleGateOff)
	res := dispatchWithModule(t, toolsReg, map[string]any{
		"module_id":           "order-list",
		"responsibility_kind": "horizontal_layer",
	})
	if !res.Success {
		t.Fatalf("off 必须放行: %s", res.Error)
	}
	if strings.Contains(res.Output, "模块主责门禁") {
		t.Fatalf("off 不应回门禁警告: %q", res.Output)
	}
	if len(d.ModuleRejections("sess-mod")) != 0 {
		t.Fatalf("off 不应记录拒绝: %+v", d.ModuleRejections("sess-mod"))
	}
}
