package store

// history_sessions.go — 会话历史表（设计图 R 屏，2026-12-21）。
//
// 与 history_turns.go 的区别：
//   - 轮次视图回答「我哪天说了什么、路由回了什么」；
//   - 会话视图回答「一共开过哪些会话、每个会话多少任务 / Token」。
//
// 数据源全部是底账（session_history）与派生统计：
//   - 任务数：tickets.session_id 计数（包含待验收/已结束）；
//   - Token：session_logs 的 input_tokens + output_tokens 汇总（重启后仍准）。
//
// 不在 session_history 里加冗余列：计数随工单/日志实时变化，查询时聚合；
// 当前规模（单机、百级会话）用相关子查询即可，后续量大再物化。

import (
	"context"
	"fmt"
	"time"
)

// HistorySession 是会话历史列表的一行（设计图 R）。
type HistorySession struct {
	SessionID string    `json:"session_id"`
	Goal      string    `json:"goal"`
	Title     string    `json:"title"`
	WorkDir   string    `json:"work_dir"`
	Status    string    `json:"status"`
	Kind      string    `json:"kind"`
	GroupID   string    `json:"group_id"`
	BotID     string    `json:"bot_id"`
	TaskCount int       `json:"task_count"`
	Tokens    int64     `json:"tokens"`
	CreatedAt time.Time `json:"created_at"`
}

// ListHistorySessions 按会话倒序返回最近 days 天的会话（含任务数/Token 汇总）。
//
// 参数与 ListHistoryTurns 对齐：days<=0 默认 30；limit<=0 默认 200；
// keyword 对 goal/title/work_dir/session_id 做 ILIKE。
func (s *SessionStore) ListHistorySessions(ctx context.Context, days, limit int, keyword string) ([]HistorySession, error) {
	if days <= 0 {
		days = 30
	}
	if limit <= 0 {
		limit = 200
	}
	kw := "%" + keyword + "%"
	rows, err := s.db.QueryContext(ctx, `
		SELECT h.session_id,
		       h.goal,
		       COALESCE(h.title, ''),
		       COALESCE(h.work_dir, ''),
		       COALESCE(h.status, ''),
		       COALESCE(h.kind, ''),
		       COALESCE(h.group_id, ''),
		       COALESCE(h.bot_id, ''),
		       COALESCE((SELECT COUNT(*) FROM tickets t WHERE t.session_id = h.session_id), 0) AS task_count,
		       COALESCE((SELECT SUM(l.input_tokens + l.output_tokens)::bigint
		                   FROM session_logs l WHERE l.session_id = h.session_id), 0) AS tokens,
		       h.created_at
		FROM session_history h
		WHERE h.created_at >= now() - ($1 || ' days')::interval
		  AND ($3 = '%%'
		       OR h.goal ILIKE $3
		       OR h.title ILIKE $3
		       OR h.work_dir ILIKE $3
		       OR h.session_id ILIKE $3)
		ORDER BY h.created_at DESC
		LIMIT $2
	`, days, limit, kw)
	if err != nil {
		return nil, fmt.Errorf("list history sessions: %w", err)
	}
	defer rows.Close()

	out := make([]HistorySession, 0, limit)
	for rows.Next() {
		var r HistorySession
		if err := rows.Scan(&r.SessionID, &r.Goal, &r.Title, &r.WorkDir, &r.Status, &r.Kind,
			&r.GroupID, &r.BotID, &r.TaskCount, &r.Tokens, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan history session: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows: %w", err)
	}
	return out, nil
}

// CountHistorySessions 返回窗口内会话总数（搜索词不影响设计图「共 N 个会话」的显示口径：
// 搜索时前端显示当前结果数即可，这里保持总量）。
func (s *SessionStore) CountHistorySessions(ctx context.Context, days int) (int, error) {
	if days <= 0 {
		days = 30
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM session_history
		WHERE created_at >= now() - ($1 || ' days')::interval
	`, days).Scan(&n); err != nil {
		return 0, fmt.Errorf("count history sessions: %w", err)
	}
	return n, nil
}
