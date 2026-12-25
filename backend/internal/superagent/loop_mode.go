package superagent

// loop_mode.go 「纯净循环模式」（fresh-episode loop）的领域约定与判定。
//
// 用户要求的多 Bot 闭环：
//   任务给路由 → 路由开单派给对口 Bot（无对口则新建）→ Bot 干活交付 → 退役本轮 Bot
//   （连名册与记忆一起清掉）→ 回路由验收 → 下一张单继续，直到总目标完成。
//   严禁复用不同轮次的 Bot，严禁跨轮次记忆继承。
//
// 为什么不用新表/新列：tickets.mandate 是既有 JSONB（开工时写入，默认 {}），
// 在它里面写 {"loop_mode":"fresh","loop_session":"<router_session_id>"} 即可——
// 零迁移、随工单落库、重启后可恢复。
//
// 隔离边界：
//   - 本模式只对纯净循环会话（经 FreshLoopSessionChecker 判定）生效；
//   - 普通会话 / 普通工单的选 Bot、验收（人工 /accept /return）、记忆注入完全不变。

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
)

const (
	// FreshLoopMandateKey mandate JSON 里的标记键。
	FreshLoopMandateKey = "loop_mode"
	// FreshLoopModeValue 纯净循环模式的取值。
	FreshLoopModeValue = "fresh"
	// FreshLoopSessionKey 纯净循环所属路由会话 id 的键。
	FreshLoopSessionKey = "loop_session"
	// FreshLoopAcceptorKey mandate 里标记验收职责单的键（"true" = 独立验收单）。
	FreshLoopAcceptorKey = "loop_acceptor"
)

// FreshLoopSessionChecker 判断某个会话是否为纯净循环会话（bootstrap 注入，通常查 DB 标记或内存会话标记）。
type FreshLoopSessionChecker func(ctx context.Context, sessionID string) bool

// FreshLoopMandate 构造纯净循环工单的 mandate JSON 文本。
func FreshLoopMandate(loopSessionID string) string {
	b, _ := json.Marshal(map[string]string{
		FreshLoopMandateKey: FreshLoopModeValue,
		FreshLoopSessionKey: strings.TrimSpace(loopSessionID),
	})
	return string(b)
}

// IsFreshLoopTicket 判断工单是否属于纯净循环。
func IsFreshLoopTicket(tk *store.TicketRow) bool {
	if tk == nil || len(tk.Mandate) == 0 {
		return false
	}
	var m map[string]string
	if err := json.Unmarshal(tk.Mandate, &m); err != nil {
		return false
	}
	return strings.TrimSpace(m[FreshLoopMandateKey]) == FreshLoopModeValue
}

// FreshLoopSessionOf 取纯净循环所属的路由会话 id（兜底退回 ticket.SessionID）。
func FreshLoopSessionOf(tk *store.TicketRow) string {
	if tk == nil {
		return ""
	}
	var m map[string]string
	if err := json.Unmarshal(tk.Mandate, &m); err == nil {
		if s := strings.TrimSpace(m[FreshLoopSessionKey]); s != "" {
			return s
		}
	}
	return tk.SessionID
}

// loopSessionOf 返回本工具上下文里处于纯净循环的路由会话 id；非纯净会话恒返回空串。
func (d *TicketToolDeps) loopSessionOf(ctx context.Context) string {
	if d == nil || d.IsFreshLoopSession == nil {
		return ""
	}
	sid := tool.SessionIDFromContext(ctx)
	if sid == "" || !d.IsFreshLoopSession(ctx, sid) {
		return ""
	}
	return sid
}

// IsAcceptanceTicket 判断纯净循环工单是否为「独立验收单」（核验另一张开发单，结论供路由 review 原单）。
func IsAcceptanceTicket(tk *store.TicketRow) bool {
	if tk == nil || len(tk.Mandate) == 0 {
		return false
	}
	var m map[string]string
	if err := json.Unmarshal(tk.Mandate, &m); err != nil {
		return false
	}
	return strings.TrimSpace(m[FreshLoopAcceptorKey]) == "true"
}

// AcceptanceMandate 带验收单标记的 mandate。
func AcceptanceMandate(loopSessionID string) string {
	b, _ := json.Marshal(map[string]string{
		FreshLoopMandateKey:  FreshLoopModeValue,
		FreshLoopSessionKey:  strings.TrimSpace(loopSessionID),
		FreshLoopAcceptorKey: "true",
	})
	return string(b)
}
