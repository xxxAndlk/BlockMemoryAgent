package superagent

// testmain_test.go 真库测试的自清理（2026-12-04）。
//
// **为什么需要**：真库用例共用一台开发库。过去用例只清理它"自己知道 id"的行，
// 经工具调用创建的行（create_ticket/assign_ticket 路径）没人清，跑几遍之后
// dev 库里堆了 100+ 张假工单——工单页全是"内核测试/并发单"，而且并发上限计数
// 会被这些残留堵死（实测「并发上限 1 已满（在办 10 张）」）。
//
// 判定口径刻意收窄：只删**测试夹具**——owner 以 `u_` 开头的行（生产 owner 是
// 真实用户 id，不会是这个形状）、以及固定夹具 session。拿不准的行一律不动
//（宁可留残留，也不误删真实工单）。

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"

	_ "github.com/lib/pq"
)

func TestMain(m *testing.M) {
	code := m.Run()
	if dsn := os.Getenv("TICKET_TEST_PG_DSN"); dsn != "" {
		if err := cleanupTicketTestResidue(dsn); err != nil {
			fmt.Fprintf(os.Stderr, "[superagent tests] 残留清理失败: %v\n", err)
		}
	}
	os.Exit(code)
}

func cleanupTicketTestResidue(dsn string) error {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	// 测试夹具用过的 session id（见各 _test.go）。不是这里列的行一律不动。
	fixtureSessions := []string{
		"s1", "s_test", "s_core", "s-gid", "s-origin", "s-nohook", "s-nogroup",
		"ctx-session", "stale-session", "s-group", "sess-real", "s_cmd", "s_amb",
		"s_t", "s_ob", "s_fin", "s_ng", "s_dup", "s_cc1", "s_cc2", "s_boom", "s_ok",
	}
	args := make([]any, 0, len(fixtureSessions))
	for _, s := range fixtureSessions {
		args = append(args, s)
	}
	parts := make([]string, 0, len(args))
	for i := range args {
		parts = append(parts, fmt.Sprintf("$%d", i+1))
	}
	// owner 以 u_ 开头：下划线在 LIKE 里是通配符，用 ESCAPE 让它按字面匹配。
	where := "(owner LIKE 'u\\_%' ESCAPE '\\' OR session_id IN (" +
		strings.Join(parts, ",") + "))"

	for _, q := range []string{
		`DELETE FROM outbox WHERE ` + where,
		`DELETE FROM ticket_attempts WHERE ticket_id IN (SELECT id FROM tickets WHERE ` + where + `)`,
		`DELETE FROM ticket_events WHERE ticket_id IN (SELECT id FROM tickets WHERE ` + where + `)`,
		`DELETE FROM tickets WHERE ` + where,
	} {
		if _, err := db.Exec(q, args...); err != nil {
			return fmt.Errorf("清理: %w", err)
		}
	}
	// 测试播种的群（seedGroup 用固定名"测试群"、群边界用例用"群边界测试"）。
	// 只认这两个名字：真群名字来自用户输入（或模型取名），不会是它们。
	if _, err := db.Exec(`DELETE FROM bot_groups WHERE name IN ('测试群','群边界测试')`); err != nil {
		return fmt.Errorf("清理测试群: %w", err)
	}
	if _, err := db.Exec(`DELETE FROM outbox WHERE id LIKE 'ob_tk_smoke_%' OR ticket_id LIKE 'ob_tk_smoke_%'`); err != nil {
		return fmt.Errorf("清理冒烟回执: %w", err)
	}
	return nil
}
