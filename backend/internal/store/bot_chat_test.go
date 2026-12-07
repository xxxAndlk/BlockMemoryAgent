// bot_chat_test.go Worker 对话流（store/bot_chat.go）的真库测试。
//
// 跑法：
//
//	TICKET_TEST_PG_DSN='postgres://...' go test ./internal/store/ -run TestBotChat
//
// 为什么必须真库：这里的核心是**一段很容易写错的去重 SQL**（append-only 底账下，
// 同一次执行会被保存多份快照）。用假 db 只能测到参数拼装，测不出"过程轨迹被
// 精炼终态挤掉"这类真问题——那恰恰是本次要防的回归。
package store

import (
	"context"
	"database/sql"
	"os"
	"testing"
)

func newBotChatTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TICKET_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("需要 TICKET_TEST_PG_DSN 指向真库")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("连库: %v", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		t.Fatalf("ping: %v", err)
	}
	if err := EnsureAgentMessagesSchema(context.Background(), db); err != nil {
		db.Close()
		t.Fatalf("建表: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func insertAgentMsg(t *testing.T, db *sql.DB, agentID string, seq int, role, content, attemptID string, archived bool) int64 {
	t.Helper()
	var id int64
	err := db.QueryRow(`
		INSERT INTO agent_messages (session_id, agent_id, seq, role, content, tool_calls, task_id, attempt_id, owner, archived)
		VALUES ('sess', $1, $2, $3, $4, '[]', 'tk_x', $5, '', $6) RETURNING id`,
		agentID, seq, role, content, attemptID, archived).Scan(&id)
	if err != nil {
		t.Fatalf("插消息: %v", err)
	}
	return id
}

// TestBotChatKeepsFullTrajectory 这是本次修复的回归测试。
//
// 事故形状：一次执行期间 SaveMessages 反复落快照——
//
//	id A..A+18  = seq 0..18 全量轨迹（跑完后归档 archived=true）
//	id B..B+1   = seq 0..1  精炼终态（archived=false）
//
// 两批的 attempt_id 相同。早先的实现按 (agent_id, seq) 取 id 最大的一行，
// 于是 seq 0/1 挑了精炼版、seq 2..18 挑了轨迹版，而且先把 archived=false 的
// 行过滤掉 → 最终只剩 2 条，17 条过程轨迹消失。
//
// 正确行为：保留完整轨迹（19 条），从 seq 0 开始，且不重复。
func TestBotChatKeepsFullTrajectory(t *testing.T) {
	db := newBotChatTestDB(t)
	ctx := context.Background()
	botID := "bot_chat_regress"
	agentID := "sess-1/bot:" + botID + "-1"
	t.Cleanup(func() {
		db.Exec(`DELETE FROM agent_messages WHERE agent_id LIKE $1`, "%/bot:"+botID+"-%")
	})

	// 批一：完整轨迹 seq 0..18（模拟跑完归档）
	for i := 0; i <= 18; i++ {
		role := "assistant"
		content := "step"
		if i == 0 {
			role, content = "user", "任务目标"
		} else if i%3 == 0 {
			role, content = "tool", `{"tool":"ReadFile","success":true,"output":"x"}`
		}
		insertAgentMsg(t, db, agentID, i, role, content, "tk_x-a1", true)
	}
	// 批二：精炼终态 seq 0..1（未归档）
	insertAgentMsg(t, db, agentID, 0, "user", "任务目标", "tk_x-a1", false)
	insertAgentMsg(t, db, agentID, 1, "assistant", "最终结论", "tk_x-a1", false)

	page, err := ListBotChatMessages(ctx, db, BotChatQuery{BotID: botID, Limit: 50})
	if err != nil {
		t.Fatalf("ListBotChatMessages: %v", err)
	}
	if len(page.Messages) != 19 {
		t.Fatalf("消息数 = %d，期望 19（完整轨迹 0..18）；"+
			"若为 2 说明精炼终态把过程轨迹挤掉了", len(page.Messages))
	}
	if page.Messages[0].Role != "user" {
		t.Errorf("首条 role = %q，期望 user（对话应从任务目标开始，不能缺 seq 0）",
			page.Messages[0].Role)
	}
	// 每条消息的 id 必须唯一（id 是主键，重复意味着同一行被选了两次）。
	// 注意不能用 (role,content) 判重：测试数据里很多轮都是 "step"，内容本来就相同。
	seen := map[int64]bool{}
	for _, m := range page.Messages {
		if seen[m.ID] {
			t.Errorf("同一行被返回两次 id=%d（seq 去重未生效）", m.ID)
		}
		seen[m.ID] = true
	}
}

// TestBotChatPagination 上滑加载：before 往前翻，且不重不漏。
func TestBotChatPagination(t *testing.T) {
	db := newBotChatTestDB(t)
	ctx := context.Background()
	botID := "bot_chat_page"
	agentID := "sess-2/bot:" + botID + "-1"
	t.Cleanup(func() {
		db.Exec(`DELETE FROM agent_messages WHERE agent_id LIKE $1`, "%/bot:"+botID+"-%")
	})
	for i := 0; i < 12; i++ {
		insertAgentMsg(t, db, agentID, i, "assistant", "msg", "tk_y-a1", false)
	}

	p1, err := ListBotChatMessages(ctx, db, BotChatQuery{BotID: botID, Limit: 5})
	if err != nil {
		t.Fatalf("第一页: %v", err)
	}
	if len(p1.Messages) != 5 || !p1.HasMore || p1.NextCursor == 0 {
		t.Fatalf("第一页 = %d 条 hasMore=%v cursor=%d，期望 5/true/非0",
			len(p1.Messages), p1.HasMore, p1.NextCursor)
	}

	p2, err := ListBotChatMessages(ctx, db, BotChatQuery{BotID: botID, Before: p1.NextCursor, Limit: 5})
	if err != nil {
		t.Fatalf("第二页: %v", err)
	}
	// 两页的 id 不能重叠（否则上滑会看到重复消息）
	inP1 := map[int64]bool{}
	for _, m := range p1.Messages {
		inP1[m.ID] = true
	}
	for _, m := range p2.Messages {
		if inP1[m.ID] {
			t.Errorf("第二页与第一页重复 id=%d（cursor 语义错）", m.ID)
		}
	}
	// 第二页的消息都应该比第一页最早那条更早
	if len(p2.Messages) > 0 && len(p1.Messages) > 0 {
		if p2.Messages[len(p2.Messages)-1].ID >= p1.Messages[0].ID {
			t.Errorf("第二页最新 id=%d 应小于第一页最早 id=%d",
				p2.Messages[len(p2.Messages)-1].ID, p1.Messages[0].ID)
		}
	}
}

// TestBotChatEscapesLikeWildcard bot_id 里的下划线必须按字面匹配。
//
// 不转义时 `_` 是 LIKE 通配符：查 bot_abc 会连上 botXabc 的消息。
func TestBotChatEscapesLikeWildcard(t *testing.T) {
	db := newBotChatTestDB(t)
	ctx := context.Background()
	want := "bot_esc"
	other := "botXesc" // 用 X 代替下划线位置
	t.Cleanup(func() {
		db.Exec(`DELETE FROM agent_messages WHERE agent_id LIKE $1 OR agent_id LIKE $2`,
			"%/bot:"+want+"-%", "%/bot:"+other+"-%")
	})
	insertAgentMsg(t, db, "s1/bot:"+want+"-1", 0, "assistant", "属于 bot_esc", "t-a1", false)
	insertAgentMsg(t, db, "s1/bot:"+other+"-1", 0, "assistant", "属于 botXesc", "t-a1", false)

	page, err := ListBotChatMessages(ctx, db, BotChatQuery{BotID: want, Limit: 50})
	if err != nil {
		t.Fatalf("ListBotChatMessages: %v", err)
	}
	if len(page.Messages) != 1 {
		t.Fatalf("消息数 = %d，期望 1（下划线被当成通配符了）", len(page.Messages))
	}
	if page.Messages[0].Content != "属于 bot_esc" {
		t.Errorf("内容 = %q，捞到了别的 Bot 的消息", page.Messages[0].Content)
	}
}

// insertAgentMsgWithTask 与 insertAgentMsg 相同，但可指定 task_id（=工单 id）。
func insertAgentMsgWithTask(t *testing.T, db *sql.DB, agentID string, seq int, role, content, attemptID, taskID string) {
	t.Helper()
	_, err := db.Exec(`
		INSERT INTO agent_messages (session_id, agent_id, seq, role, content, tool_calls, task_id, attempt_id, owner, archived)
		VALUES ('sess', $1, $2, $3, $4, '[]', $5, $6, '', true)`,
		agentID, seq, role, content, taskID, attemptID)
	if err != nil {
		t.Fatalf("插消息: %v", err)
	}
}

// TestBotChatFiltersByTicket 从工单页「查看对话」进来时必须只看那一张单。
//
// 不带过滤时同一个 Worker 的历史会全部串在一起（上滑加载尤其让人迷失），
// 而用户点的是「这张单干了什么」。这是 2026-12-07 用户报
// 「点击任务不能直接进入对话页」的配套修复。
func TestBotChatFiltersByTicket(t *testing.T) {
	db := newBotChatTestDB(t)
	ctx := context.Background()
	botID := "bot_chat_filter"
	agentID := "sess-2/bot:" + botID + "-1"
	t.Cleanup(func() {
		db.Exec(`DELETE FROM agent_messages WHERE agent_id LIKE $1`, "%/bot:"+botID+"-%")
	})

	// 同一 Worker 的两张单，各自 3 条
	for _, tk := range []string{"tk_aaa-a1", "tk_bbb-a1"} {
		for i := 0; i < 3; i++ {
			insertAgentMsgWithTask(t, db, agentID, i, "assistant", tk+"-step", tk, tk)
		}
	}

	all, err := ListBotChatMessages(ctx, db, BotChatQuery{BotID: botID, Limit: 50})
	if err != nil {
		t.Fatalf("无过滤查询: %v", err)
	}
	if len(all.Messages) != 6 {
		t.Fatalf("无过滤应返回 6 条（两张单），实际 %d", len(all.Messages))
	}

	one, err := ListBotChatMessages(ctx, db, BotChatQuery{BotID: botID, TicketID: "tk_aaa-a1", Limit: 50})
	if err != nil {
		t.Fatalf("带过滤查询: %v", err)
	}
	if len(one.Messages) != 3 {
		t.Fatalf("过滤后应只返回 3 条，实际 %d", len(one.Messages))
	}
	for _, m := range one.Messages {
		if m.TaskID != "tk_aaa-a1" {
			t.Errorf("混入了别的工单消息: task_id=%q", m.TaskID)
		}
	}
}
