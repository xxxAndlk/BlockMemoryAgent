package agent

// supervisor_scope_test.go 总管入口会话的群作用域（批次 B1）。
//
// 这里只测代码可决定的部分：群解析（workDir 回落 / 群不存在 / kind 与组必填）、
// 快照透出、尾部上下文块（【名册/工单索引】走同一注入槽）。落库往返在真库测试里
//（TICKET_TEST_PG_DSN），本文件不依赖数据库。

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestCreateSessionSuperagentHomeUsesGroupDir 总管入口会话：群解析成功 → WorkDir 回落群目录。
func TestCreateSessionSuperagentHomeUsesGroupDir(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	groupDir := t.TempDir()
	svc.SetGroupInfoProvider(func(_ context.Context, groupID string) (string, bool, error) {
		if groupID != "g1" {
			return "", false, nil
		}
		return groupDir, true, nil
	})

	sess, err := svc.CreateSession(context.Background(), CreateRequest{
		Goal: "在这个群里干活", Kind: KindSuperagentHome, GroupID: "g1",
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.Kind != KindSuperagentHome || sess.GroupID != "g1" {
		t.Fatalf("快照缺群归属: kind=%q group=%q", sess.Kind, sess.GroupID)
	}
	if sess.WorkDir != groupDir {
		t.Fatalf("WorkDir 应回落群目录 %q, got %q", groupDir, sess.WorkDir)
	}
	t.Cleanup(func() { _ = svc.DeleteSession(context.Background(), sess.ID) })
}

// TestCreateSessionSuperagentHomeRequiresGroup 缺 group_id / 群不存在 → 拒绝建会话。
func TestCreateSessionSuperagentHomeRequiresGroup(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	svc.SetGroupInfoProvider(func(_ context.Context, _ string) (string, bool, error) {
		return "", false, nil
	})

	if _, err := svc.CreateSession(context.Background(), CreateRequest{
		Goal: "没有群", Kind: KindSuperagentHome,
	}); err == nil {
		t.Fatal("superagent_home 缺 group_id 必须拒绝")
	}
	_, err := svc.CreateSession(context.Background(), CreateRequest{
		Goal: "群不存在", Kind: KindSuperagentHome, GroupID: "g_missing",
	})
	if err == nil {
		t.Fatal("群不存在必须拒绝")
	}
}

// TestSupervisorBlockOnlyForGroupSessions 尾部上下文只对挂了群的会话注入。
func TestSupervisorBlockOnlyForGroupSessions(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	var gotSession, gotGroup string
	svc.SetSupervisorBlockProvider(func(_ context.Context, sessionID, groupID string) string {
		gotSession, gotGroup = sessionID, groupID
		return "【群成员名册】\n- 代码小匠"
	})

	// 未挂群：零注入，且 provider 不被调用。
	plain := svc.store.createSession("普通会话", "")
	if blk := svc.supervisorBlock(plain); blk != "" {
		t.Fatalf("普通会话不应注入总管块: %q", blk)
	}
	// 挂群：注入，且 provider 收到正确的会话/群 ID。
	grouped := svc.store.createSession("群会话", "")
	grouped.groupID = "g1"
	blk := svc.supervisorBlock(grouped)
	if !strings.Contains(blk, "群成员名册") {
		t.Fatalf("群会话应注入名册块: %q", blk)
	}
	if gotSession != grouped.ID || gotGroup != "g1" {
		t.Fatalf("provider 入参不符: session=%q group=%q", gotSession, gotGroup)
	}
	// 决策账本槽位：sessionDirectiveBlock 也带上它（与账本/记忆同槽）。
	if dblk := svc.sessionDirectiveBlock(grouped); !strings.Contains(dblk, "群成员名册") {
		t.Fatalf("尾部注入槽应包含总管块: %q", dblk)
	}
}

// TestCreateSessionUnknownKindIgnoredAtAgentLayer kind 枚举由 HTTP 层拦；agent 层只认常量，
// 传入其他值时保持普通会话语义（不阻断建会话）。
func TestCreateSessionUnknownKindIgnoredAtAgentLayer(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	sess, err := svc.CreateSession(context.Background(), CreateRequest{Goal: "普通", Kind: "something_else"})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			t.Skip("mock 会话已取消")
		}
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.GroupID != "" {
		t.Fatalf("无 group_id 不应有群归属: %q", sess.GroupID)
	}
	t.Cleanup(func() { _ = svc.DeleteSession(context.Background(), sess.ID) })
}
