package superagent

// thread.go 工单线程（批次 D1/D2 的最小面）。
//
// 线程 = 工单。这不是新概念：`tickets.thread_id` 从第一批起就等于工单 ID
// （`Core.CreateTicket` 里 `threadID = t.ID`），`ticket_attempts.agent_id` 记着
// 每次尝试由哪个 Agent 实例执行。本文件只做两件事：
//
//  1. **把工单还原成"可对话的对象"**：查询尝试链，拿到当前/最近一次执行者的
//     agent_id —— 用户想插话时，要投递的目标就是它。
//  2. **@ Bot 寻址**：群里一句「@测试助手 你的结论不对」，先按群成员名解析出 Bot，
//     再找它在这个群里的在办工单。解析**只认群成员且只认完全匹配的前缀**：
//     认错人比不认更糟（消息会投给别人的工单，两边都懵）。
//
// 为什么不做"消息表加 thread_id"：`agent_messages` 已经按 agent_id 归集，
// agent_id 又由 ticket_attempts 索引回工单——再加一列是同一件事的第三份记账。
// 前端拿 agent_id 走既有的 `/api/sessions/{sid}/agents/{aid}/messages` 即可。

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// ThreadSnapshot 一个工单的线程视图（不含消息正文，正文走既有 agent 消息端点）。
type ThreadSnapshot struct {
	Ticket   *store.TicketRow         `json:"ticket"`
	Attempts []store.TicketAttemptRow `json:"attempts"`
	// AgentID 当前可投递的执行者（最近一次尝试的 agent_id；空 = 还没跑过）。
	AgentID string `json:"agent_id"`
	// Directable 该执行者此刻能不能收消息（running / 可复活）。
	Directable bool `json:"directable"`
}

// ThreadView 读工单线程视图。
func ThreadView(ctx context.Context, core *Core, ticketID string) (*ThreadSnapshot, error) {
	if core == nil || core.db == nil {
		return nil, ErrCoreNotReady
	}
	row, err := core.Get(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	return threadViewOf(ctx, core.db, row)
}

func threadViewOf(ctx context.Context, db *sql.DB, row *store.TicketRow) (*ThreadSnapshot, error) {
	attempts, err := store.ListTicketAttempts(ctx, db, row.ID)
	if err != nil {
		return nil, err
	}
	snap := &ThreadSnapshot{Ticket: row, Attempts: attempts}
	// 最近一次尝试（ListTicketAttempts 已按 attempt_no 倒序）。
	for _, a := range attempts {
		if strings.TrimSpace(a.AgentID) != "" {
			snap.AgentID = a.AgentID
			break
		}
	}
	// 可投递性：有执行者就试（running 走邮箱注入，终态走同 ID 复活重跑）。
	// 这里只是给 UI 一个提示，不做权威判定——真正能不能投由 MessageAgent 回话。
	snap.Directable = snap.AgentID != ""
	return snap, nil
}

// MentionResult @ Bot 的解析结果。
type MentionResult struct {
	BotID   string `json:"bot_id"`
	BotName string `json:"bot_name"`
	// Body 去掉 @ 前缀之后的内容（用户真正想让 Bot 看到的话）。
	Body string `json:"body"`
	// TicketID 该 Bot 在这个群里的在办工单（空 = 没有在办单，无可投递目标）。
	TicketID     string `json:"ticket_id"`
	TicketStatus string `json:"ticket_status"`
	// Candidates 解析失败时供提示用（群内可选 Bot 名）。
	Candidates []string `json:"candidates,omitempty"`
}

// ErrBotNotInGroup 群成员里没有这个名字。
var ErrBotNotInGroup = fmt.Errorf("bot not in group")

// mentionActiveStatuses 「@ 它」值得投递的状态。
//
// 只投"还在跑/等答复/等验收"的单：done 之后的单再投就是让 Worker 重跑一遍，
// 用户没这个意思（想改就 /return）。failed 的单同理留给 reroll。
var mentionActiveStatuses = map[ticket.Status]bool{
	ticket.StatusAssigned:          true,
	ticket.StatusRunning:           true,
	ticket.StatusDiscussing:        true,
	ticket.StatusWaitingHuman:      true,
	ticket.StatusAwaitingRouter:    true,
	ticket.StatusPendingAcceptance: true,
}

// ResolveMention 解析一条群消息里的 @ Bot 寻址。
//
// 语义：
//   - 消息必须以 `@名字` 开头（名字后面跟空白/标点/行尾才算命中，`@测试助手2` 不会
//     被当成 `@测试助手`）；
//   - 名字在**群成员里**做最长前缀匹配（Bot 名可能互相包含，如「测试助手」与
//     「测试助手小号」——长名字优先，避免把后者的消息投给前者）；
//   - 命中后找它在本群的在办工单：优先级 running > waiting_human > pending_acceptance
//     > assigned（同时有多张时，正在跑的那张才是"此刻的对话现场"）；
//   - 没命中返回 ErrBotNotInGroup + Candidates（调用方据此提示"可用的是谁"）。
//
// 找不到工单**不算错误**：Bot 在群里但没活干，是正常状态（返回空 TicketID）。
func ResolveMention(ctx context.Context, core *Core, owner, groupID, text string) (*MentionResult, error) {
	if core == nil || core.db == nil {
		return nil, ErrCoreNotReady
	}
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "@") {
		return nil, nil // 不是 @ 消息：调用方继续走模型
	}
	name, body := splitMention(text)
	if name == "" {
		return nil, nil
	}

	members, err := store.ListGroupMembers(ctx, core.db, groupID)
	if err != nil {
		return nil, fmt.Errorf("resolve mention: list members: %w", err)
	}
	names := make([]string, 0, len(members))
	type cand struct {
		b        *store.BotRow
		name     string
		priority int // 名字长度（长名字优先）
	}
	best := []cand{}
	for _, m := range members {
		b, ok, berr := store.GetBot(ctx, core.db, m.BotID)
		if berr != nil || !ok || b == nil {
			continue
		}
		bn := strings.TrimSpace(b.Name)
		if bn == "" || !b.Enabled {
			continue
		}
		names = append(names, bn)
		if strings.HasPrefix(name, bn) {
			best = append(best, cand{b: b, name: bn, priority: len([]rune(bn))})
		}
	}
	sort.SliceStable(best, func(i, j int) bool { return best[i].priority > best[j].priority })

	// 名字必须"整段"匹配：`@测试助手小号` 命中「测试助手小号」而不是「测试助手」。
	// 最长优先已经把这种情况排好了——只要最长那条的后一个字符是分隔符就算命中；
	// 若最长那条后面还接着字（`@测试助手啊啊`），就不能用它。
	var hit *store.BotRow
	var hitName string
	for _, c := range best {
		rest := strings.TrimPrefix(name, c.name)
		if rest == "" || isMentionBoundary(rest) {
			hit, hitName = c.b, c.name
			break
		}
	}
	if hit == nil {
		sort.Strings(names)
		return &MentionResult{Candidates: names}, ErrBotNotInGroup
	}

	res := &MentionResult{BotID: hit.ID, BotName: hitName, Body: strings.TrimSpace(body)}
	rows, lerr := store.ListTickets(ctx, core.db, store.ListTicketsFilter{
		Owner: owner, GroupID: groupID, BotID: hit.ID, Limit: 50,
	})
	if lerr != nil {
		return nil, fmt.Errorf("resolve mention: list tickets: %w", lerr)
	}
	res.TicketID, res.TicketStatus = pickMentionTicket(rows)
	return res, nil
}

// pickMentionTicket 在多张在办单里挑"此刻的对话现场"。
func pickMentionTicket(rows []store.TicketRow) (string, string) {
	rank := func(st string) int {
		switch ticket.Status(st) {
		case ticket.StatusRunning:
			return 0
		case ticket.StatusWaitingHuman:
			return 1
			// 讨论中也是"正在跟人说话"的状态，排在等答复之后、待验收之前。
		case ticket.StatusDiscussing:
			return 2
		case ticket.StatusAwaitingRouter:
			return 3
		case ticket.StatusPendingAcceptance:
			return 4
		case ticket.StatusAssigned:
			return 5
		default:
			return 9
		}
	}
	bestIdx, bestRank := -1, 99
	for i, r := range rows {
		if !mentionActiveStatuses[ticket.Status(r.Status)] {
			continue
		}
		if k := rank(r.Status); k < bestRank {
			bestIdx, bestRank = i, k
		}
	}
	if bestIdx < 0 {
		return "", ""
	}
	return rows[bestIdx].ID, rows[bestIdx].Status
}

// splitMention 拆 `@名字 正文`。名字到第一个空白或标点为止——Bot 名里不会有空白，
// 但可能有括号/标点，所以只在"空白或中英文标点"处断开。
func splitMention(text string) (name, body string) {
	rest := strings.TrimPrefix(text, "@")
	for i, r := range rest {
		if unicode.IsSpace(r) || isMentionPunct(r) {
			return strings.TrimSpace(rest[:i]), strings.TrimSpace(rest[i:])
		}
	}
	return strings.TrimSpace(rest), ""
}

// isMentionPunct 名字边界标点（中英文各一套，够用即可；不做全量 Unicode 标点表）。
func isMentionPunct(r rune) bool {
	switch r {
	case ',', '.', ':', ';', '!', '?', '，', '。', '：', '；', '！', '？', '、', '*':
		return true
	}
	return false
}

// isMentionBoundary rest 的首字符是否为名字边界（空白/标点/结尾）。
func isMentionBoundary(rest string) bool {
	for _, r := range rest {
		return unicode.IsSpace(r) || isMentionPunct(r)
	}
	return true
}
