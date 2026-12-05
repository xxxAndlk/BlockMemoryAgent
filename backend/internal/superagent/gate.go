package superagent

// gate.go 消息分流闸门：纯代码、零 LLM。
//
// 为什么不能交给模型分流：分流错了整条消息就投错地方，而且多烧一轮 LLM 才
// 发现错了。这张判定表是确定的——用代码写死，顺序固定，可穷举测试。
//
// 判定顺序（设计文档 §7，顺序本身就是语义，不能打乱）：
//   1. 提问答复          → 回到提问者（Worker 或 Router）
//   2. 控制命令          → 直接执行，不进 LLM
//   3. 工单线程内        → 该工单的 Worker（透传，不解析内容）
//   4. Bot 私聊          → 该 Bot 的私聊上下文
//   5. 其他（大群顶层）  → Router

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// TargetKind 消息去向的类型。
type TargetKind string

const (
	// TargetAskReply 提问答复，回到原提问者。
	TargetAskReply TargetKind = "ask_reply"
	// TargetCommand 控制命令，直接执行。
	TargetCommand TargetKind = "command"
	// TargetTicket 工单线程，投给该工单。
	TargetTicket TargetKind = "ticket"
	// TargetBotChat Bot 私聊。
	TargetBotChat TargetKind = "bot_chat"
	// TargetRouter 大群顶层，交给 Router。
	TargetRouter TargetKind = "router"
)

// InboundMessage 一条进来的用户消息（Gate 只看路由相关的头字段，不看正文语义）。
type InboundMessage struct {
	// SessionID 所在会话（大群）。
	SessionID string
	// AskID 非空 = 这是某张提问卡片的答复。
	AskID string
	// TicketID 非空 = 在某个工单线程里说话。
	TicketID string
	// BotID 非空 = 在某个 Bot 的私聊里说话。
	BotID string
	// Text 原始正文（仅控制命令判定需要）。
	Text string
	// SenderID 发送者（人），用于审计。
	SenderID string
}

// RouteResult 分流结果。
type RouteResult struct {
	Kind TargetKind
	// TicketID / BotID / AskID 目标标识（按 Kind 取用）。
	TicketID string
	BotID    string
	AskID    string
	// Command 解析出的命令名（Kind==TargetCommand 时非空），已去前缀小写。
	Command string
	// CommandArg 命令参数（如 /cancel 的工单号）。
	CommandArg string
	// Why 判定依据（写进审计，排查"为什么这条消息去了那里"）。
	Why string
}

// commands 支持的控制命令。**必须显式登记**——未知的 /xxx 不当命令处理，
// 否则用户随手打个 "/path/to/file" 就被当成命令吞掉。
var commands = map[string]string{
	"stop":    "停止当前工单",
	"cancel":  "取消工单",
	"accept":  "验收通过",
	"return":  "退回返工",
	"discuss": "先讨论（不写文件、不跑命令）",
	"pause":   "暂停",
	"resume":  "继续",
	"status":  "查看状态",
}

// IsCommand 判断是否已登记的控制命令（供测试与文档用）。
func IsCommand(name string) bool {
	_, ok := commands[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

// KnownCommands 返回全部已登记命令（排序输出，供前端提示）。
func KnownCommands() []string {
	out := make([]string, 0, len(commands))
	for k := range commands {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// ParseCommand 解析控制命令。非命令返回 ("", "", false)。
//
// 只认「/」前缀 + 已登记命令名 + 可选单个参数，其余一律不是命令。
func ParseCommand(text string) (name, arg string, ok bool) {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, "/") {
		return "", "", false
	}
	body := strings.TrimPrefix(t, "/")
	if body == "" {
		return "", "", false
	}
	// 命令名到第一个空白为止，其余是参数
	name = body
	if i := strings.IndexAny(body, " \t\r\n"); i >= 0 {
		name = body[:i]
		arg = strings.TrimSpace(body[i+1:])
	}
	name = strings.ToLower(name)
	if _, exists := commands[name]; !exists {
		return "", "", false
	}
	return name, arg, true
}

// Gate 分流闸门。无状态，可并发使用。
type Gate struct {
	// Redispatch 退回返工后的自动重派（`/return` 专用，nil = 只退不派）。
	//
	// 为什么需要它：`/return` 把单退回 ready 后**没有人会再去 assign**——总管
	// 已在这一轮回答完，用户在群里退回的下一跳没有模型轮次接手。实测工单会
	// 停在 ready（attempt+1）直到下次有人说话，等于"退回"这个动作什么也没发生。
	// 接单 Bot 已经记在 tickets.bot_id 上，重派是确定性的续跑而不是路由决策，
	// 所以由命令层直接派（等价于 assign_ticket 的第二步）。
	Redispatch func(ctx context.Context, ticketID, seed string) error
	// NotifyWorker 把一句话投给这张单的执行 Bot（讨论模式开关用，nil = 只改状态）。
	// 走的是与线程发言同一条通道（运行中邮箱注入 / 终态复活），不是直接写消息表。
	NotifyWorker func(ctx context.Context, ticketID, text string) error
}

// NewGate 构造闸门。
func NewGate() *Gate { return &Gate{} }

// Route 决定一条用户消息该去哪。纯函数：不读库、不调模型、不改状态。
func (g *Gate) Route(msg InboundMessage) RouteResult {
	// 1. 提问答复优先级最高：即使它同时带着 TicketID（用户点了卡片又引用了工单），
	//    也必须先回提问者，否则答复会变成"线程里的一句闲聊"，提问者永远等不到。
	if msg.AskID != "" {
		return RouteResult{
			Kind: TargetAskReply, AskID: msg.AskID,
			TicketID: msg.TicketID, BotID: msg.BotID,
			Why: "答复提问卡片（AskID 非空，优先级最高）",
		}
	}

	// 2. 控制命令：直接执行，不进 LLM（省一轮，且保证"停"能立刻停）。
	//    只在没有 AskID 时生效——答复卡片里的 "/stop" 是答复内容，不是命令。
	if name, arg, ok := ParseCommand(msg.Text); ok {
		return RouteResult{
			Kind: TargetCommand, Command: name, CommandArg: arg,
			TicketID: msg.TicketID, BotID: msg.BotID,
			Why: fmt.Sprintf("控制命令 /%s", name),
		}
	}

	// 3. 工单线程内：透传给该工单的 Worker，**不解析内容**。
	//    Worker 在跑就进邮箱（下一轮生效），已终态则按需复活。
	if msg.TicketID != "" {
		return RouteResult{
			Kind: TargetTicket, TicketID: msg.TicketID,
			Why: "工单线程内消息，透传给该工单 Worker",
		}
	}

	// 4. Bot 私聊：走该 Bot 的常驻私聊上下文（只读聊天，落盘要开工单）。
	if msg.BotID != "" {
		return RouteResult{
			Kind: TargetBotChat, BotID: msg.BotID,
			Why: "Bot 私聊消息",
		}
	}

	// 5. 兜底：大群顶层 → Router。
	return RouteResult{
		Kind: TargetRouter,
		Why:  "大群顶层消息，交给 Router 拆分与派发",
	}
}
