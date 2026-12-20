// overview.go 首页概览数据源（设计图 I 屏，2026-12-21）。
//
// 为什么单独开端点而不是前端拼 /sessions + /metrics/timeline：
//   - 「今日 Token」「一次通过率」需要扫 session_logs / tickets 全表聚合，前端拿
//     会话摘要算不出来；/metrics/timeline 又只统计内存里的会话事件，进程重启后
//     历史全丢（重启后首页图表会假清零）。
//   - 首页是每次打开都看的页面，把聚合放在一条 HTTP 里比拉 1000 条会话再算更省。
//
// 口径（与设计稿 I 屏逐项对应）：
//   - active_sessions：非终态会话（running/awaiting_child/awaiting_clarify/paused_on_child）
//   - sessions.today：created_at 落在本地时区今天的会话数
//   - tasks.running：assigned/running（工单正在执行）
//   - tasks.queue：backlog/open/ready（还没派出去，对应「队列长度」）
//   - pass_rate：第一次尝试（attempt_no<=1）就 done 的工单 / 所有 done+failed 工单
//     —— reroll 过的 done 不计入分子，这样「一次通过率」才名副其实。
//   - 今日预算只是展示参考（config dashboard.daily_token_budget），不参与强制熔断。
package server

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// overviewResponse 首页概览线型（前端 web/src/api/overview.ts 对齐）。
type overviewResponse struct {
	Sessions       overviewSessions `json:"sessions"`
	Tasks          overviewTasks    `json:"tasks"`
	Tokens         overviewTokens   `json:"tokens"`
	PassRate       overviewPassRate `json:"pass_rate"`
	TokenTrend     []overviewPoint  `json:"token_trend"`
	DefaultWorkDir string           `json:"default_work_dir,omitempty"`
	GeneratedAt    string           `json:"generated_at"`
}

type overviewSessions struct {
	Active int `json:"active"`
	Today  int `json:"today"`
	Total  int `json:"total"`
}

type overviewTasks struct {
	Total             int `json:"total"`
	Running           int `json:"running"`
	PendingAcceptance int `json:"pending_acceptance"`
	Queue             int `json:"queue"`
	ResidentRunning   int `json:"resident_running"`
}

type overviewTokens struct {
	Today       int64 `json:"today"`
	Yesterday   int64 `json:"yesterday"`
	DailyBudget int64 `json:"daily_budget"`
}

type overviewPassRate struct {
	Rate       float64 `json:"rate"` // 0~100
	Sample     int     `json:"sample"`
	WindowDays int     `json:"window_days"`
}

type overviewPoint struct {
	Time   string `json:"time"`
	Tokens int64  `json:"tokens"`
}

// OverviewHandler GET /api/overview —— 首页概览。
func (h *APIHandler) OverviewHandler(c *gin.Context) {
	if h.pgStore == nil || h.pgStore.DB() == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "overview store disabled"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	db := h.pgStore.DB()

	var out overviewResponse
	if err := db.QueryRowContext(ctx, `
SELECT
  COUNT(*) FILTER (WHERE status IN ('running','awaiting_child','awaiting_clarify','paused_on_child')),
  COUNT(*) FILTER (WHERE created_at >= date_trunc('day', now())),
  COUNT(*)
FROM session_history`).Scan(&out.Sessions.Active, &out.Sessions.Today, &out.Sessions.Total); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "overview sessions: " + err.Error()})
		return
	}
	// session_history 是**收口时**才落的快照：正在跑的会话通常还没有行。
	// 用内存会话补一次 active/today，否则首页正在干活时数字会显示 0。
	if h.sessionMgr != nil {
		liveActive, liveToday := 0, 0
		now := time.Now()
		for _, s := range h.sessionMgr.ListSessions() {
			switch string(s.Status) {
			case "running", "awaiting_child", "awaiting_clarify", "paused_on_child":
				liveActive++
			}
			if s.StartedAt.In(time.Local).Format("2006-01-02") == now.Format("2006-01-02") {
				liveToday++
			}
		}
		if liveActive > out.Sessions.Active {
			out.Sessions.Active = liveActive
		}
		if liveToday > out.Sessions.Today {
			out.Sessions.Today = liveToday
		}
	}

	if err := db.QueryRowContext(ctx, `
SELECT
  COUNT(*),
  COUNT(*) FILTER (WHERE status IN ('assigned','running')),
  COUNT(*) FILTER (WHERE status = 'pending_acceptance'),
  COUNT(*) FILTER (WHERE status IN ('backlog','open','ready')),
  COUNT(*) FILTER (WHERE ticket_kind = 'resident' AND status = 'running')
FROM tickets WHERE archived = FALSE`).Scan(
		&out.Tasks.Total, &out.Tasks.Running, &out.Tasks.PendingAcceptance,
		&out.Tasks.Queue, &out.Tasks.ResidentRunning,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "overview tasks: " + err.Error()})
		return
	}

	if err := db.QueryRowContext(ctx, `
SELECT
  COALESCE(SUM(input_tokens + output_tokens) FILTER (WHERE created_at >= date_trunc('day', now())), 0),
  COALESCE(SUM(input_tokens + output_tokens) FILTER (
    WHERE created_at >= date_trunc('day', now()) - interval '1 day'
      AND created_at < date_trunc('day', now())), 0)
FROM session_logs`).Scan(&out.Tokens.Today, &out.Tokens.Yesterday); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "overview tokens: " + err.Error()})
		return
	}

	var passed int
	var sample int
	if err := db.QueryRowContext(ctx, `
SELECT
  COUNT(*) FILTER (WHERE status = 'done' AND attempt_no <= 1),
  COUNT(*) FILTER (WHERE status IN ('done','failed'))
FROM tickets WHERE archived = FALSE`).Scan(&passed, &sample); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "overview pass rate: " + err.Error()})
		return
	}
	out.PassRate.Sample = sample
	out.PassRate.WindowDays = 30
	if sample > 0 {
		out.PassRate.Rate = float64(passed) * 100 / float64(sample)
	}

	rows, err := db.QueryContext(ctx, `
SELECT to_char(h, 'HH24:00'), COALESCE(SUM(l.input_tokens + l.output_tokens), 0)
FROM generate_series(
  date_trunc('hour', now()) - interval '11 hours',
  date_trunc('hour', now()),
  interval '1 hour'
) AS h
LEFT JOIN session_logs l ON date_trunc('hour', l.created_at) = h
GROUP BY h ORDER BY h`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "overview token trend: " + err.Error()})
		return
	}
	defer rows.Close()
	for rows.Next() {
		var p overviewPoint
		if err := rows.Scan(&p.Time, &p.Tokens); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "overview token trend scan: " + err.Error()})
			return
		}
		out.TokenTrend = append(out.TokenTrend, p)
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "overview token trend rows: " + err.Error()})
		return
	}

	out.Tokens.DailyBudget = h.dailyTokenBudget
	out.DefaultWorkDir = h.defaultWorkDir
	out.GeneratedAt = time.Now().Format(time.RFC3339)
	c.JSON(http.StatusOK, out)
}
