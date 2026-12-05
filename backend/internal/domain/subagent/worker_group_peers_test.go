package subagent

// worker_group_peers_test.go 同群 Worker 互通（S5，2026-12-06）。
//
// 核心事实：Worker 之间**没有父子关系**（都是路由派出来的平级执行者），
// 旧的层级可见性矩阵对它们拿不到任何目标。所以"两个 Worker 一起干活"这件事
// 在 S5 之前根本发生不了——不是权限太严，是矩阵里根本没有它们。

import (
	"context"
	"testing"
)

// TestVisibleTargets_GroupPeersWiden 同群名单并入可见性。
func TestVisibleTargets_GroupPeersWiden(t *testing.T) {
	d, _, _, _ := newIdleTestEnv(t, &scriptProvider{lines: []string{"x"}}, 0)
	// fromID = "s1/bot:backend-1"，同群有前端 Worker 与另一个后端 Worker。
	d.WithWorkerGroupPeers(func(_ context.Context, agentID string) []string {
		if agentID == "s1/bot:backend-1" {
			return []string{"s1/bot:frontend-2", "s1/bot:backend-3"}
		}
		return nil
	})

	got := d.visibleTargets("s1", "s1/bot:backend-1")
	for _, want := range []string{"s1/bot:frontend-2", "s1/bot:backend-3"} {
		if !got[want] {
			t.Errorf("同群 Worker %q 应可见，got %v", want, got)
		}
	}
	// 自己的父段（路由/meta）恒可见。
	if !got["s1"] && !got["s1/bot:backend"] {
		t.Errorf("顶层应始终可见（Worker 要能回告派活方），got %v", got)
	}
}

// TestVisibleTargets_CrossGroupBlocked 不同群不可见。
//
// 这条是 S5 的安全边界：放开互通不能变成"所有 Worker 都能互相发"。
func TestVisibleTargets_CrossGroupBlocked(t *testing.T) {
	d, _, _, _ := newIdleTestEnv(t, &scriptProvider{lines: []string{"x"}}, 0)
	d.WithWorkerGroupPeers(func(_ context.Context, agentID string) []string {
		if agentID == "s1/bot:backend-1" {
			return []string{"s1/bot:frontend-2"} // 只这一个同群
		}
		return nil
	})

	got := d.visibleTargets("s1", "s1/bot:backend-1")
	if got["s1/bot:other-9"] {
		t.Error("不同群的 Worker 不该可见")
	}
}

// TestVisibleTargets_NoProviderKeepsHierarchy 未注入时回到旧的层级规则（零变化）。
func TestVisibleTargets_NoProviderKeepsHierarchy(t *testing.T) {
	d, _, _, _ := newIdleTestEnv(t, &scriptProvider{lines: []string{"x"}}, 0)
	// 不注入 workerGroupPeers。
	got := d.visibleTargets("s1", "s1/domain-1")
	if got == nil {
		t.Fatal("层级路径不该返回 nil（只有顶层 meta 才不限）")
	}
	if !got["s1"] {
		t.Errorf("上级应可见，got %v", got)
	}
}

// TestVisibleTargets_TopLevelUnrestricted meta 顶层不受限（返回 nil）。
func TestVisibleTargets_TopLevelUnrestricted(t *testing.T) {
	d, _, _, _ := newIdleTestEnv(t, &scriptProvider{lines: []string{"x"}}, 0)
	d.WithWorkerGroupPeers(func(context.Context, string) []string { return []string{"whoever"} })
	// 顶层：agentID 没有 '/' 段。
	if got := d.visibleTargets("s1", "s1"); got != nil {
		t.Errorf("顶层应返回 nil（不限），got %v", got)
	}
}

// TestVisibleTargets_EmptyPeersFallsBack 同群查询返回空 = 走层级规则（不意外放开）。
func TestVisibleTargets_EmptyPeersFallsBack(t *testing.T) {
	d, _, _, _ := newIdleTestEnv(t, &scriptProvider{lines: []string{"x"}}, 0)
	d.WithWorkerGroupPeers(func(context.Context, string) []string { return nil })

	got := d.visibleTargets("s1", "s1/bot:backend-1")
	if got == nil {
		t.Fatal("空同群不该退化成\"不限\"")
	}
	if got["s1/bot:random"] {
		t.Error("无同群时不该放开任意目标")
	}
}
