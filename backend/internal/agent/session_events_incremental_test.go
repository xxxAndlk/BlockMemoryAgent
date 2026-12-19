package agent

// session_events_incremental_test.go 每轮事件持久化（2026-12-19）。
//
// 目标不是"事件表写进去"，而是"只写水位之后的新事件"：重复写是幂等的但会多花
// DB 往返；漏写则崩溃后轨迹断档。这里守筛选/转换两个纯逻辑，DB 写入由
// store.SaveEvents 的 (session_id,seq) 唯一键保证幂等。

import (
	"database/sql"
	"fmt"
	"testing"
	"time"
)

func TestEventsAfterSeq(t *testing.T) {
	events := []internalEvent{
		{Seq: 3, Message: "a"},
		{Seq: 4, Message: "b"},
		{Seq: 5, Message: "c"},
	}
	got := eventsAfterSeq(events, 3)
	if len(got) != 2 || got[0].Seq != 4 || got[1].Seq != 5 {
		t.Fatalf("应只取水位之后的 4/5，got %+v", got)
	}
	if got := eventsAfterSeq(events, 5); got != nil {
		t.Fatalf("水位已到最大应返回 nil（跳过 DB），got %+v", got)
	}
	if got := eventsAfterSeq(nil, 0); got != nil {
		t.Fatalf("空事件应返回 nil，got %+v", got)
	}
}

func TestMaxEventSeq(t *testing.T) {
	events := []internalEvent{{Seq: 2}, {Seq: 9}, {Seq: 1}}
	if got := maxEventSeq(events); got != 9 {
		t.Fatalf("maxEventSeq = %d, want 9", got)
	}
	if got := maxEventSeq(nil); got != 0 {
		t.Fatalf("空列表应返回 0，got %d", got)
	}
}

func TestSessionEventRecords(t *testing.T) {
	ts := time.Now()
	recs := sessionEventRecords("s1", []internalEvent{{
		Seq: 7, Type: "tool_exec", Agent: "Worker", Message: "结果",
		Kind: "tool_result", Tool: "ShowArtifact", ToolOutput: "ok",
		Success: true, Timestamp: ts, DetailJSON: `{"artifacts":[]}`,
	}})
	if len(recs) != 1 {
		t.Fatalf("应转换 1 条，got %d", len(recs))
	}
	r := recs[0]
	if r.SessionID != "s1" || r.Seq != 7 || r.Kind != "tool_result" || r.Tool != "ShowArtifact" {
		t.Fatalf("字段映射不对: %+v", r)
	}
	if !r.Success || !r.Timestamp.Equal(ts) {
		t.Fatalf("success/timestamp 映射不对: %+v", r)
	}
}

func TestPersistEventsIncremental_NoStore(t *testing.T) {
	// 未接线 pgStore 时必须静默返回（测试/无 DB 环境），不能 panic。
	st := &reactSessionStore{}
	st.persistEventsIncremental(&reactInternalSession{
		ID: "s1", Events: []internalEvent{{Seq: 1}},
	})
}

// TestPersistEventsIncremental_PG 真库验证：只追加水位之后的事件，水位推进到最大 seq。
// 门控 BMA_TEST_PG_DSN；用独立 session_id + 清理，不碰测试库既有行。
func TestPersistEventsIncremental_PG(t *testing.T) {
	pg := newPGStoreForRestoreTest(t)
	sid := fmt.Sprintf("session-test-incr-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pg.DB().Exec(`DELETE FROM session_events WHERE session_id=$1`, sid)
	})

	now := time.Now()
	sess := &reactInternalSession{
		ID: sid, eventSeqNext: 2,
		Events: []internalEvent{
			{Seq: 1, Type: "system", Agent: "System", Message: "one", Timestamp: now},
			{Seq: 2, Type: "tool_exec", Agent: "Worker", Message: "two", Kind: "tool_result", Timestamp: now},
		},
	}
	st := &reactSessionStore{pgStore: pg, sessions: map[string]*reactInternalSession{sid: sess}}

	st.persistEventsIncremental(sess)
	if sess.eventSeqPersisted != 2 {
		t.Fatalf("水位应为 2，got %d", sess.eventSeqPersisted)
	}
	if got := countSessionEvents(t, pg.DB(), sid); got != 2 {
		t.Fatalf("首轮应落 2 行，got %d", got)
	}

	// 追加第 3 条：增量应只写 3，不重复写 1/2（唯一键兜底即使重复也不会多行，
	// 这里断言水位与行数同时正确）。
	sess.Events = append(sess.Events, internalEvent{Seq: 3, Type: "tool_exec", Message: "three", Timestamp: now})
	sess.eventSeqNext = 3
	st.persistEventsIncremental(sess)
	if sess.eventSeqPersisted != 3 {
		t.Fatalf("水位应推进到 3，got %d", sess.eventSeqPersisted)
	}
	if got := countSessionEvents(t, pg.DB(), sid); got != 3 {
		t.Fatalf("追加后应 3 行，got %d", got)
	}

	// 已经全部落库：再调一次不应改变行数/水位（空事件直接跳过 DB）。
	st.persistEventsIncremental(sess)
	if got := countSessionEvents(t, pg.DB(), sid); got != 3 {
		t.Fatalf("重复调用不应新增行，got %d", got)
	}
	if sess.eventSeqPersisted != 3 {
		t.Fatalf("水位不应回退，got %d", sess.eventSeqPersisted)
	}
}

func countSessionEvents(t *testing.T, db *sql.DB, sessionID string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM session_events WHERE session_id=$1`, sessionID).Scan(&n); err != nil {
		t.Fatalf("count session_events: %v", err)
	}
	return n
}
