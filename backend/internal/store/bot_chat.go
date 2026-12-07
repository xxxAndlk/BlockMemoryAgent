package store

// bot_chat.go Worker 对话流（2026-12-07）。
//
// 用户要的形态：「单独 bot 用对话形式展示，展示使用记录，进入出现最低端展示 50 条
// 最近消息，可往上拉加载类似微信」。
//
// 数据源 = agent_messages，不是 session_events：
//   - agent_messages 存的是**真正喂给模型的对话**（role/content/tool_calls），
//     一条 user、一条 assistant、一串 tool —— 这就是"聊天记录"本身；
//   - session_events 是观测流（think/token_usage/tool_call 事件），密度高但读起来
//     不是对话（一次工具调用拆成 call + result 两条事件，还混着统计）。
//
// ## 去重是这里最容易错的地方，写清楚
//
// 每次执行（attempt）期间，`SaveMessages` 会**反复保存同一份快照**：跑完一半存一次、
// 跑完再存一次、被 resurrect 时还有一次。快照是 append-only 底账，所以同一
// `(agent_id, seq)` 会有多行；分叉时旧版标 `archived=true`。
//
// 实测（bot_805d40915525 的 tk_e65549df44532eb7-a1）：
//   id 56020..56038 = seq 0..18 全量轨迹，archived=true
//   id 56046..56047 = seq 0..1  精炼终态，archived=false
//   两次保存的 run_id / attempt_id 完全相同 —— 不是两个 run，是同一批的两次快照。
//
// 所以：
//   - 按 `(agent_id, seq)` 去重是**错**的：seq 0/1 会挑到较新的那版（2 条终态），
//     把 17 条过程轨迹丢掉——这恰恰是用户最想看的东西；
//   - 过滤 `archived=false` 是**错**的：同上，只剩 2 条。
//
// 正确做法：**按 attempt 分组，整组取 id 最大的那一批快照**。
// 一批快照的标识 = 它自己的 `(attempt_id, run_id)`；同批会被反复覆盖，不同批才是
// 不同的执行（重摇 / reroll 会换 attempt_id）。这样既不留重复快照，也不丢过程。
//
// 跨任务是一条连续时间线：Worker 干过的所有工单的消息按 id 升序拼起来，就是
// "它跟你说过的话"。上滑加载更早 = 按 id 向前翻页（cursor）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// BotChatMessage 对话流里的一条消息（前端直接渲染）。
type BotChatMessage struct {
	// ID 全局单调递增（agent_messages.id），用作分页 cursor。
	ID int64 `json:"id"`
	// Role user / assistant / tool。
	Role    string `json:"role"`
	Content string `json:"content"`
	// Reasoning 推理文本（assistant 消息可能带，前端默认折叠）。
	Reasoning string `json:"reasoning,omitempty"`
	// ToolCalls 这一轮 assistant 发起的工具调用（JSON 原样透传，前端解析 name/args）。
	ToolCalls json.RawMessage `json:"tool_calls,omitempty"`
	// ToolCallID 仅 tool 角色有：对应哪次调用。
	ToolCallID string `json:"tool_call_id,omitempty"`
	// TaskID 这条消息属于哪张工单——前端用来画"任务分组"的分隔条。
	TaskID string `json:"task_id,omitempty"`
	// AgentID 哪次执行（<session>/bot:<id>-<n>）。同一张单重摇会有不同 agent。
	AgentID string `json:"agent_id,omitempty"`
	// AttemptID 哪一次尝试——与 AgentID 一起唯一确定"一段对话"。
	AttemptID string `json:"attempt_id,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// BotChatPage 一页对话流。
type BotChatPage struct {
	Messages []BotChatMessage `json:"messages"`
	// HasMore 还有更早的吗（cursor 往前翻）。
	HasMore bool `json:"has_more"`
	// NextCursor 继续往前翻时把这个值传回 before 参数（空 = 没有更多）。
	NextCursor int64 `json:"next_cursor,omitempty"`
}

// ListBotChatMessages 取某个 Bot 的对话流（跨所有任务，按时间正序返回）。
//
// 参数：
//   - owner/botID：定位这个 Worker。
//   - before：cursor（agent_messages.id）。0 = 从最新开始取。
//   - limit：本页条数（默认 50，上限 200）。
//
// 返回的 messages 始终按 id **升序**（让人读的顺序），翻页靠 before 往前。
// 前端第一次拿到 50 条后滚到底部；上滑时用返回的 next_cursor 再取 50 条塞到顶部。
// BotChatQuery 查一个 Worker 的对话流。
//
// TicketID 非空时只看这张工单的消息（agent_messages.task_id = 工单 id）。
// 用途：从工单页点「查看对话」进来时，用户想看的是**这张单**的过程，
// 而不是这个 Worker 历史上所有单混在一起——后者在上滑加载时尤其让人迷失。
type BotChatQuery struct {
	Owner    string
	BotID    string
	TicketID string
	Before   int64
	Limit    int
}

func ListBotChatMessages(ctx context.Context, db *sql.DB, q2 BotChatQuery) (*BotChatPage, error) {
	owner, botID, ticketID, before, limit := q2.Owner, q2.BotID, strings.TrimSpace(q2.TicketID), q2.Before, q2.Limit
	if db == nil {
		return nil, fmt.Errorf("list bot chat: db is nil")
	}
	if strings.TrimSpace(botID) == "" {
		return nil, fmt.Errorf("list bot chat: bot_id is required")
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	// agent_id 形如 "<session-id>/bot:<bot_id>-<run>"，用后缀匹配。
	// 必须转义 LIKE 通配符：bot_id 含下划线（bot_805d40915525），
	// 不转义时 `_` 匹配任意单字符，会把 botX805d40915525 也捞进来。
	pattern := "%/bot:" + escapeLike(botID) + `-%`
	exact := "%/bot:" + escapeLike(botID)

	// 子查询 scoped：先按 bot 圈出候选。
	//
	// 关键：agent_id 形如 "<session-id>/bot:<bot_id>-<run>"，用后缀匹配。
	// 必须转义 LIKE 通配符：bot_id 含下划线（bot_805d40915525），
	// 不转义时 `_` 匹配任意单字符，会把 botX805d40915525 也捞进来。
	//
	// 去重语法（这块很容易写错，逐层讲）：
	//
	// agent_messages 是 append-only 底账。一次执行期间 SaveMessages 会反复落同一份
	// 快照：中途暂停存一次、跑完再存一次、被复活时又一次。同一 attempt 可能出现
	// **两批不相容的快照**——实测 tk_e65549df44532eb7-a1：
	//   id 56020..56038 = seq 0..18 全量轨迹（archived=true）
	//   id 56046..56047 = seq 0..1  精炼终态（archived=false）
	// 两批的 run_id/attempt_id 完全一样，所以不能靠它们分组。
	//
	// 选批规则：**每 attempt 取"seq 条数最多"的那批**——那才是完整轨迹。
	// 精炼终态（2 条）是事后摘要，拿它当聊天记录等于把过程全抹了。
	// 批次标识用"该行 id 落在哪个 id 区间"无法可靠切分（两批 id 交错），
	// 所以改成：先用窗口函数算出每批的密度，再挑密度最高的那批。
	//
	// 简化而可靠的近似：**每 (attempt, seq) 取 id 最小的一行**。
	// 理由：同一 attempt 的第一批快照是"跑到哪儿存到哪儿"的第一个版本，
	// 它包含完整的 seq 序列；后来的精炼快照 seq 少、id 大。取最小 id 就选中了
	// 序列最完整的那批。如果两批 seq 数量相同（真·覆盖保存），那取哪个都一样。
	q := `
WITH scoped AS (
    SELECT id, seq, role, content, reasoning, tool_calls, tool_call_id,
           task_id, agent_id, attempt_id, created_at,
           COALESCE(NULLIF(attempt_id, ''), agent_id) AS attempt_key
    FROM agent_messages
    WHERE (agent_id LIKE $1 ESCAPE '\' OR agent_id LIKE $2 ESCAPE '\')
`
	args := []any{pattern, exact}
	if owner != "" {
		q += fmt.Sprintf(`      AND owner = $%d`, len(args)+1)
		args = append(args, owner)
	}
	if ticketID != "" {
		// 只看这张工单的执行轨迹。task_id 就是工单 id（Worker 派发时落的）。
		q += fmt.Sprintf(`      AND task_id = $%d`, len(args)+1)
		args = append(args, ticketID)
	}
	if before > 0 {
		// 先按 id 截断候选（只往更早翻），再在候选里做快照挑选。
		q += fmt.Sprintf(`      AND id < $%d`, len(args)+1)
		args = append(args, before)
	}
	q += `
), per_seq AS (
    SELECT DISTINCT ON (attempt_key, seq)
           id, seq, role, content, reasoning, tool_calls, tool_call_id,
           task_id, agent_id, attempt_id, created_at
    FROM scoped
    ORDER BY attempt_key, seq, id ASC
)
SELECT id, role, content, reasoning, tool_calls::text, tool_call_id,
       task_id, agent_id, attempt_id, created_at
FROM per_seq
ORDER BY id DESC
`
	q += fmt.Sprintf(` LIMIT $%d`, len(args)+1)
	args = append(args, limit+1)

	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list bot chat: %w", err)
	}
	defer rows.Close()

	out := make([]BotChatMessage, 0, limit+1)
	for rows.Next() {
		var m BotChatMessage
		var reasoning, toolCalls sql.NullString
		var createdAt sql.NullTime
		if err := rows.Scan(&m.ID, &m.Role, &m.Content, &reasoning, &toolCalls,
			&m.ToolCallID, &m.TaskID, &m.AgentID, &m.AttemptID, &createdAt); err != nil {
			continue // 单行损坏不拖垮整页
		}
		if reasoning.Valid {
			m.Reasoning = reasoning.String
		}
		if toolCalls.Valid && strings.TrimSpace(toolCalls.String) != "" && toolCalls.String != "[]" {
			m.ToolCalls = json.RawMessage(toolCalls.String)
		}
		if createdAt.Valid {
			m.CreatedAt = createdAt.Time.Format("2006-01-02T15:04:05Z07:00")
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list bot chat: %w", err)
	}

	page := &BotChatPage{Messages: out}
	if len(out) > limit {
		page.HasMore = true
		out = out[:limit]
		page.Messages = out
	}
	// 翻过来成正序：人是从上往下读的，最新在底部（微信同款）。
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	// next_cursor = 本页最旧一条的 id（继续往前翻的边界）。
	if page.HasMore && len(out) > 0 {
		page.NextCursor = out[0].ID
	}
	return page, nil
}

// escapeLike 转义 LIKE 里的通配符（% _ \），让 bot_id 按字面匹配。
//
// 不转义会出真 bug：bot_id 里带下划线（bot_805d40915525）时 `_` 匹配任意单字符，
// 「bot_805d40915525」会连上「botX805d40915525」。
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
