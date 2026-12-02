package superagent

import (
	"testing"
)

// TestGateDecisionTable 设计文档 §7 的五级判定表逐条验证。
func TestGateDecisionTable(t *testing.T) {
	g := NewGate()
	cases := []struct {
		name string
		msg  InboundMessage
		want TargetKind
	}{
		{"大群顶层", InboundMessage{SessionID: "s1", Text: "帮我查下天气"}, TargetRouter},
		{"工单线程", InboundMessage{SessionID: "s1", TicketID: "tk_1", Text: "进度如何"}, TargetTicket},
		{"Bot 私聊", InboundMessage{SessionID: "s1", BotID: "bot_a", Text: "在吗"}, TargetBotChat},
		{"提问答复", InboundMessage{SessionID: "s1", AskID: "ask_1", Text: "选 A"}, TargetAskReply},
		{"控制命令", InboundMessage{SessionID: "s1", Text: "/stop"}, TargetCommand},
	}
	for _, c := range cases {
		got := g.Route(c.msg)
		if got.Kind != c.want {
			t.Errorf("%s: got %s want %s", c.name, got.Kind, c.want)
		}
		if got.Why == "" {
			t.Errorf("%s: Why 不能为空（审计要靠它排查「为什么去了那里」）", c.name)
		}
	}
}

// TestGatePriority 判定顺序本身就是语义，打乱就会投错地方。
func TestGatePriority(t *testing.T) {
	g := NewGate()

	// AskID 压过 TicketID：点了提问卡片又引用了工单，必须回提问者，
	// 否则答复变成线程里一句闲聊，提问者永远等不到。
	r := g.Route(InboundMessage{AskID: "ask_1", TicketID: "tk_1", Text: "好的"})
	if r.Kind != TargetAskReply {
		t.Errorf("AskID 应压过 TicketID, got %s", r.Kind)
	}
	// 但目标标识要保留，让上层知道这条答复属于哪个工单上下文
	if r.TicketID != "tk_1" {
		t.Errorf("TicketID 应保留, got %q", r.TicketID)
	}

	// 命令压过工单线程：线程里发 /stop 必须真停，不能当闲聊透传给 Worker
	r = g.Route(InboundMessage{TicketID: "tk_1", Text: "/stop"})
	if r.Kind != TargetCommand {
		t.Errorf("命令应压过 TicketID, got %s", r.Kind)
	}
	if r.TicketID != "tk_1" {
		t.Errorf("命令应带上工单上下文, got %q", r.TicketID)
	}

	// 工单线程压过 Bot 私聊（同时带两者的场景）
	r = g.Route(InboundMessage{TicketID: "tk_1", BotID: "bot_a", Text: "继续"})
	if r.Kind != TargetTicket {
		t.Errorf("TicketID 应压过 BotID, got %s", r.Kind)
	}

	// AskID 压过命令：答复内容里的 "/stop" 是答复，不是命令
	r = g.Route(InboundMessage{AskID: "ask_1", Text: "/stop"})
	if r.Kind != TargetAskReply {
		t.Errorf("AskID 应压过命令, got %s", r.Kind)
	}
}

// TestParseCommand 命令解析：只认已登记命令。
func TestParseCommand(t *testing.T) {
	ok := []struct {
		in       string
		wantName string
		wantArg  string
	}{
		{"/stop", "stop", ""},
		{"/cancel tk_123", "cancel", "tk_123"},
		{"  /accept  ", "accept", ""},
		{"/STOP", "stop", ""},              // 大小写不敏感
		{"/return 理由是要改标题", "return", "理由是要改标题"},
	}
	for _, c := range ok {
		name, arg, isCmd := ParseCommand(c.in)
		if !isCmd {
			t.Errorf("%q 应识别为命令", c.in)
			continue
		}
		if name != c.wantName || arg != c.wantArg {
			t.Errorf("%q → (%q,%q) want (%q,%q)", c.in, name, arg, c.wantName, c.wantArg)
		}
	}

	// 非命令：未知命令不当命令（否则 /path/to/file 会被吞掉）
	notCmd := []string{
		"/unknown", "/path/to/file", "/", "", "普通文本", "//stop", "/123",
	}
	for _, in := range notCmd {
		if _, _, isCmd := ParseCommand(in); isCmd {
			t.Errorf("%q 不该识别为命令", in)
		}
	}
}

// TestCommandRegistry 命令表非空且都能被解析（防止登记了却解析不到）。
func TestCommandRegistry(t *testing.T) {
	cmds := KnownCommands()
	if len(cmds) == 0 {
		t.Fatal("命令表为空")
	}
	for _, c := range cmds {
		if !IsCommand(c) {
			t.Errorf("%q 在表里但 IsCommand 为 false", c)
		}
		if n, _, ok := ParseCommand("/" + c); !ok || n != c {
			t.Errorf("%q 无法解析", c)
		}
	}
	// 排序输出（前端直接渲染）
	for i := 1; i < len(cmds); i++ {
		if cmds[i] < cmds[i-1] {
			t.Errorf("命令未排序: %v", cmds)
			break
		}
	}
	// 已登记但 IsCommand 返回 true 的反向检查
	if IsCommand("definitely_not_a_command") {
		t.Error("未登记命令不该返回 true")
	}
}

// TestGateRouteIsPure 分流必须是纯函数：同一输入多次调用结果相同，且不改动入参。
func TestGateRouteIsPure(t *testing.T) {
	g := NewGate()
	msg := InboundMessage{SessionID: "s1", Text: "/stop tk_1"}
	first := g.Route(msg)
	for i := 0; i < 5; i++ {
		got := g.Route(msg)
		if got != first {
			t.Errorf("第 %d 次结果不同: %+v vs %+v", i, got, first)
		}
	}
	if msg.Text != "/stop tk_1" {
		t.Error("入参被改动")
	}
}

// TestGateAllKindsReachable 每种去向都可达（防止判定表出现死分支）。
func TestGateAllKindsReachable(t *testing.T) {
	g := NewGate()
	seen := map[TargetKind]bool{}
	msgs := []InboundMessage{
		{AskID: "a1"}, {Text: "/stop"}, {TicketID: "t1"}, {BotID: "b1"}, {},
	}
	for _, m := range msgs {
		seen[g.Route(m).Kind] = true
	}
	all := []TargetKind{TargetAskReply, TargetCommand, TargetTicket, TargetBotChat, TargetRouter}
	for _, k := range all {
		if !seen[k] {
			t.Errorf("去向 %s 不可达", k)
		}
	}
}
