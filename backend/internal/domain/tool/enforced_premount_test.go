package tool

// enforced_premount_test.go 强制角色不得吃"配置预挂载"（2026-12-04 真跑实证）。
//
// 背景：`plugins.yaml` 的 `settings.top_level: true`（如 web_search）会把插件工具
// 预挂到会话顶层 scope，并对 Schema 与执行硬门**无条件放行**。总管也是顶层角色，
// 于是它拿到了 firecrawl_scrape —— 一个"没有手"的编排者却用两轮去抓非法 URL。
// 白名单是结构约束（D1/D14），配置预挂载不能越过它。

import "testing"

// 预挂载只会发生在已注册工具上；这里直接注册假插件工具。
func TestEnforcedRoleDoesNotGetPreMounted(t *testing.T) {
	r := NewBuiltinRegistry(t.TempDir(), nil, nil)
	r.Register(&fakePluginTool{name: "ReadFile"})
	r.Register(&fakePluginTool{name: "web_search__firecrawl_scrape"})
	r.SetEnforcedRoleTools(map[string][]string{"bot_router": {"create_ticket"}})

	got := r.MountPreApprovedForScope("sess-1", "bot_router", []string{"web_search__firecrawl_scrape"})
	if len(got) != 0 {
		t.Fatalf("强制角色不该拿到预挂载工具，got %v", got)
	}
	if pre := r.PreMountedTools("sess-1"); len(pre) != 0 {
		t.Fatalf("预挂载快照应为空，got %v", pre)
	}

	// 普通角色照旧享有预挂载（不是把功能关掉，只对强制角色生效）。
	got = r.MountPreApprovedForScope("sess-2", "domain", []string{"web_search__firecrawl_scrape"})
	if len(got) != 1 {
		t.Fatalf("普通角色应仍可预挂载，got %v", got)
	}
}
