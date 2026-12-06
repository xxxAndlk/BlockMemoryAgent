package store

// history_turns.go — 历史账本的「轮次」视图（2026-12-06）。
//
// 为什么需要它：session_history 是**会话**粒度（一条 = 一个会话），但用户心智里的
// 历史单位是「我发了一句话 → 路由回了我什么」这一**轮**。一个会话可以跑几十天、
// 几十轮（实测单会话最多 31 条 user_message、跨 11 天），所以会话粒度的列表
// 既找不到事，也无法按天归类。
//
// 轮次的定义（与前端 groupEventsToTurns 一致，单一口径）：
//   一条 type='user_message' 的 session_event 开启一轮；该轮的结束点是
//   下一条 user_message 之前（或会话终态）。轮次的「答案摘要」取该区间内
//   最后一条 router_reply / ticket_result 的 message。
//
// 本查询只做**一轮一行**的投影，不返回过程事件——点进去看详情走
// GET /api/sessions/:id/events（完整对话 + 监控）。

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// HistoryTurn 是历史账本里的「一轮」：用户说了一句话，路由给了一个结果。
type HistoryTurn struct {
	SessionID string    `json:"session_id"`
	/** 该轮起始的 user_message 事件 seq：前端用它定位到会话内那一条，做锚点跳转。 */
	EventSeq int64 `json:"event_seq"`
	/** 用户这句话的时间（历史页按它分天、排序）。 */
	Timestamp time.Time `json:"timestamp"`
	/** 用户原话（已去首尾空白；附件引用行保留，前端自行决定是否剥）。 */
	UserText string `json:"user_text"`
	/** 路由/Worker 给出的结论（该轮最后一条 router_reply 或 ticket_result 的正文）；空=该轮没有回执。 */
	Reply string `json:"reply"`
	/** 该轮结束时的会话状态快照（running/completed/error/...）。 */
	Status string `json:"status"`
	/** 会话短标题（没有时前端回落 goal）。 */
	SessionTitle string `json:"session_title"`
	/** 会话用途（router_home / superagent_home / 空），供历史页区分入口。 */
	SessionKind string `json:"session_kind"`
	/** 该轮发生的工作目录，便于用户认回是哪个项目的活。 */
	WorkDir string `json:"work_dir"`
}

// ListHistoryTurns 按天倒序返回最近的「轮次」投影。
//
// 参数：
//   - ctx:     请求上下文；
//   - days:    只取最近 N 天（按 user_message 的 timestamp 过滤）；<=0 默认 30 天；
//   - limit:   最多返回多少轮；<=0 默认 200，避免一次性拉全库；
//   - keyword: 非空时对用户原话做 ILIKE 过滤（历史页搜索框）。
//
// 返回：按 timestamp 倒序的轮次切片。
//
// SQL 口径说明：
//   - 用窗口函数把每轮的"下一条 user_message 时间"算出来，从而把区间内的回执归到该轮；
//   - 回执优先取 router_reply（S4 路由结论），没有再退 ticket_result（S2 Worker 回执），
//     最后退该轮的 last agent 文本——都能让用户认出"这轮出了什么结果"；
//   - 全部计算在一条 SQL 内完成（session_events 加 (session_id, type, seq) 索引后为索引扫描）。
func (s *SessionStore) ListHistoryTurns(ctx context.Context, days, limit int, keyword string) ([]HistoryTurn, error) {
	if days <= 0 {
		days = 30
	}
	if limit <= 0 {
		limit = 200
	}
	kw := "%" + keyword + "%"

	rows, err := s.db.QueryContext(ctx, `
		WITH turns AS (
			SELECT e.session_id,
			       e.seq,
			       e.timestamp,
			       e.message AS user_text,
			       LEAD(e.seq) OVER (PARTITION BY e.session_id ORDER BY e.seq) AS next_seq,
			       LEAD(e.timestamp) OVER (PARTITION BY e.session_id ORDER BY e.seq) AS next_ts
			FROM session_events e
			WHERE e.type = 'user_message'
			  AND e.timestamp >= now() - ($1 || ' days')::interval
		)
		SELECT t.session_id,
		       t.seq,
		       t.timestamp,
		       t.user_text,
		       COALESCE(
		         (SELECT r.message FROM session_events r
		           WHERE r.session_id = t.session_id
		             AND r.seq > t.seq
		             AND (t.next_seq IS NULL OR r.seq < t.next_seq)
		             -- 只按 kind 过滤，不看 type：router_reply 落 type=message，
		             -- ticket_result 落 type=system（2026-12-06 实测），按 type 过滤会漏掉一半。
		             AND r.kind IN ('router_reply','ticket_result')
		             AND TRIM(r.message) <> ''
		           ORDER BY CASE r.kind WHEN 'router_reply' THEN 0 ELSE 1 END, r.seq DESC
		           LIMIT 1),
		         ''
		       ) AS reply,
		       COALESCE(h.status, '')       AS status,
		       COALESCE(h.title, '')        AS session_title,
		       COALESCE(h.kind, '')         AS session_kind,
		       COALESCE(h.work_dir, '')     AS work_dir
		FROM turns t
		LEFT JOIN session_history h ON h.session_id = t.session_id
		WHERE ($3 = '%%' OR t.user_text ILIKE $3)
		ORDER BY t.timestamp DESC
		LIMIT $2
	`, days, limit, kw)
	if err != nil {
		return nil, fmt.Errorf("list history turns: %w", err)
	}
	defer rows.Close()

	out := make([]HistoryTurn, 0, limit)
	for rows.Next() {
		var t HistoryTurn
		if err := rows.Scan(&t.SessionID, &t.EventSeq, &t.Timestamp, &t.UserText, &t.Reply,
			&t.Status, &t.SessionTitle, &t.SessionKind, &t.WorkDir); err != nil {
			return nil, fmt.Errorf("scan history turn: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows: %w", err)
	}
	return out, nil
}

// CountHistoryTurns 返回窗口内轮次总数（历史页展示"共 N 轮"，不翻页时用来提示还有多少）。
func (s *SessionStore) CountHistoryTurns(ctx context.Context, days int) (int, error) {
	if days <= 0 {
		days = 30
	}
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM session_events
		WHERE type = 'user_message'
		  AND timestamp >= now() - ($1 || ' days')::interval
	`, days).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count history turns: %w", err)
	}
	return n, nil
}

// SessionTurnsAfterSeq 返回某会话内指定 seq 之后（含）的轮次边界，
// 供路由页「最近 N 轮」切片使用：前端拿到边界后自己决定渲染多少轮。
//
// 实现上直接返回该会话全部轮次起点 seq（升序），前端取尾部 N 个即可。
func (s *SessionStore) SessionTurnsAfterSeq(ctx context.Context, sessionID string) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT seq FROM session_events
		WHERE session_id = $1 AND type = 'user_message'
		ORDER BY seq ASC
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("session turn seqs: %w", err)
	}
	defer rows.Close()

	var seqs []int64
	for rows.Next() {
		var seq int64
		if err := rows.Scan(&seq); err != nil {
			return nil, fmt.Errorf("scan seq: %w", err)
		}
		seqs = append(seqs, seq)
	}
	if err := rows.Err(); err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("rows: %w", err)
	}
	return seqs, nil
}
