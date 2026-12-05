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
	// S4：存量 kind 归一成 router_home；群归属仍要保住（群=协作房间，落库不变）。
	if sess.Kind != KindRouterHome || sess.GroupID != "g1" {
		t.Fatalf("快照缺群归属: kind=%q group=%q", sess.Kind, sess.GroupID)
	}
	if sess.WorkDir != groupDir {
		t.Fatalf("WorkDir 应回落群目录 %q, got %q", groupDir, sess.WorkDir)
	}
	t.Cleanup(func() { _ = svc.DeleteSession(context.Background(), sess.ID) })
}

// TestCreateSessionRouterHomeNoGroupRequired router_home **不要求** group_id（S4，2026-12-06）。
//
// 这是 S4 的核心放开项：路由是默认入口，用户第一句话就该能落地，不该先建群。
// 群从"项目边界"降级为"协作房间"之后，它不再是建会话的前置。
func TestCreateSessionRouterHomeNoGroupRequired(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	sess, err := svc.CreateSession(context.Background(), CreateRequest{
		Goal: "帮我把登录接口加限流", Kind: KindRouterHome,
	})
	if err != nil {
		t.Fatalf("router_home 不该要求群: %v", err)
	}
	if sess.Kind != KindRouterHome {
		t.Errorf("kind 应为 %q, got %q", KindRouterHome, sess.Kind)
	}
	if sess.GroupID != "" {
		t.Errorf("没给群时不该自己编一个, got %q", sess.GroupID)
	}
	t.Cleanup(func() { _ = svc.DeleteSession(context.Background(), sess.ID) })
}

// TestCreateSessionSuperagentHomeMigratesToRouterHome 存量 kind 读侧兼容。
//
// 老客户端/老数据还会传 superagent_home。那条路原本要求群；S4 之后它被当成
// router_home 处理，所以**不再要求群**——否则升级后老入口直接崩。
func TestCreateSessionSuperagentHomeMigratesToRouterHome(t *testing.T) {
	svc := newReactServiceForTest(&mockReactModelProvider{}, t.TempDir())
	sess, err := svc.CreateSession(context.Background(), CreateRequest{
		Goal: "老入口进来的", Kind: KindSuperagentHome,
	})
	if err != nil {
		t.Fatalf("存量 kind 应被兼容: %v", err)
	}
	if sess.Kind != KindRouterHome {
		t.Errorf("存量 superagent_home 应归一成 router_home, got %q", sess.Kind)
	}
	t.Cleanup(func() { _ = svc.DeleteSession(context.Background(), sess.ID) })
}

// TestCreateSessionSuperagentHomeRequiresGroup 已由上面两条取代 —— 保留说明：
// 这条测试原本锁"superagent_home 缺 group_id 必须拒绝"。S4 之后 superagent_home
// 被归一成 router_home 且不再要求群，那条断言与新架构冲突，故删除其断言体。
func TestCreateSessionSuperagentHomeRequiresGroup(t *testing.T) {
	t.Skip("S4 已取代：superagent_home 归一成 router_home，不再要求群（见上面两条）")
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
