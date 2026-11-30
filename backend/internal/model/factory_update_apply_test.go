package model

// factory_update_apply_test.go 覆盖模型条目编辑（UpdateModel）与一键全角色应用
// （ApplyModelToAllRoles）：编辑保留 api_key、未知 id 拒绝、批量探测一次 fail-closed、
// selectable_roles 白名单外角色记 skipped、绑定逐角色落盘。

import (
	"context"
	"errors"
	"testing"

	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/types"
)

func TestUpdateModelPreservesAPIKey(t *testing.T) {
	f, store, regPath := newSwitchTestFactory(t)
	// api_key 留空 = 保留旧值；其余字段整体替换。
	if err := f.UpdateModel(types.ModelEntry{
		ID: "glm-flash", Provider: "openai-chat", Model: "glm-5.3", BaseURL: "http://b2",
		Name: "GLM 新", ContextWindow: 262144, MaxOutputTokens: 16384,
		ThinkingLevels: []string{"off", "high"},
	}); err != nil {
		t.Fatalf("UpdateModel: %v", err)
	}
	e, ok := store.ModelByID("glm-flash")
	if !ok {
		t.Fatalf("条目应存在")
	}
	if e.APIKey != "k-glm" {
		t.Fatalf("api_key 应保留旧值，got %q", e.APIKey)
	}
	if e.Provider != "openai-chat" || e.Model != "glm-5.3" || e.BaseURL != "http://b2" || e.Name != "GLM 新" {
		t.Fatalf("编辑字段未生效: %+v", e)
	}
	if e.ContextWindow != 262144 || e.MaxOutputTokens != 16384 {
		t.Fatalf("上下文/输出能力元数据未生效: %+v", e)
	}
	if len(e.ThinkingLevels) != 2 || e.ThinkingLevels[0] != "off" || e.ThinkingLevels[1] != "high" {
		t.Fatalf("thinking_levels 未落盘: %v", e.ThinkingLevels)
	}
	// 落盘验证（重启后仍是新值）。
	disk, err := config.LoadModelsRegistry(regPath)
	if err != nil || disk == nil {
		t.Fatalf("reload: %v", err)
	}
	if disk.Models[0].Model != "glm-5.3" || disk.Models[0].APIKey != "k-glm" ||
		disk.Models[0].ContextWindow != 262144 || disk.Models[0].MaxOutputTokens != 16384 {
		t.Fatalf("落盘内容错误: %+v", disk.Models[0])
	}

	// 显式给新 key 时替换。
	if err := f.UpdateModel(types.ModelEntry{ID: "glm-flash", Provider: "openai-chat", Model: "glm-5.3", APIKey: "k-new"}); err != nil {
		t.Fatalf("UpdateModel with key: %v", err)
	}
	e, _ = store.ModelByID("glm-flash")
	if e.APIKey != "k-new" {
		t.Fatalf("api_key 应替换为新值，got %q", e.APIKey)
	}

	// 未知 id 拒绝。
	if err := f.UpdateModel(types.ModelEntry{ID: "none", Provider: "p", Model: "m"}); err == nil {
		t.Fatalf("未知 id 应报错")
	}
	// 缺 provider/model 拒绝。
	if err := f.UpdateModel(types.ModelEntry{ID: "glm-flash", Model: "m"}); err == nil {
		t.Fatalf("缺 provider 应报错")
	}
}

func TestApplyModelToAllRoles(t *testing.T) {
	f, _, regPath := newSwitchTestFactory(t)
	// k3 条目仅允许 meta：其余角色应记 skipped。
	if err := f.registry.Add(types.ModelEntry{ID: "k3", Provider: "openai", Model: "kimi-k3", APIKey: "k-k3", SelectableRoles: []string{"meta"}}); err != nil {
		t.Fatalf("add k3: %v", err)
	}
	probed := 0
	f.probeHook = func(ctx context.Context, cfg types.AgentModelConfig) error {
		probed++
		if cfg.Model != "glm-5.3-flash" || cfg.MaxTokens != 1 {
			t.Fatalf("probe cfg = %+v", cfg)
		}
		return nil
	}
	results, err := f.ApplyModelToAllRoles(context.Background(), "glm-flash", "medium")
	if err != nil {
		t.Fatalf("ApplyModelToAllRoles: %v", err)
	}
	if probed != 1 {
		t.Fatalf("探测应只做一次，got %d", probed)
	}
	// meta/domain/lightweight/code_assistant/ref_role 全部 ok。
	if len(results) != 5 {
		t.Fatalf("results = %+v", results)
	}
	for _, r := range results {
		if r.Status != "ok" {
			t.Fatalf("角色 %s 应 ok，got %+v", r.RoleID, r)
		}
	}
	disk, err := config.LoadModelsRegistry(regPath)
	if err != nil || disk == nil {
		t.Fatalf("reload: %v", err)
	}
	for _, roleID := range []string{"meta", "domain", "lightweight", "code_assistant", "ref_role"} {
		b, ok := disk.RoleBindings[roleID]
		if !ok || b.ModelID != "glm-flash" || b.Thinking != "medium" {
			t.Fatalf("角色 %s 绑定未落盘: %+v", roleID, disk.RoleBindings)
		}
	}

	// 白名单限制：meta ok，其余 skipped（k3 探测换桩：不再校验 glm 参数）。
	f.probeHook = func(ctx context.Context, cfg types.AgentModelConfig) error { return nil }
	results, err = f.ApplyModelToAllRoles(context.Background(), "k3", "")
	if err != nil {
		t.Fatalf("ApplyModelToAllRoles k3: %v", err)
	}
	okCount, skipped := 0, 0
	for _, r := range results {
		switch r.Status {
		case "ok":
			okCount++
			if r.RoleID != "meta" {
				t.Fatalf("仅 meta 可绑定 k3，got %+v", r)
			}
		case "skipped":
			skipped++
		default:
			t.Fatalf("不应有 error 项: %+v", r)
		}
	}
	if okCount != 1 || skipped != 4 {
		t.Fatalf("ok/skipped 计数错误: ok=%d skipped=%d (%+v)", okCount, skipped, results)
	}
}

func TestApplyModelToAllRolesProbeFailClosed(t *testing.T) {
	f, _, regPath := newSwitchTestFactory(t)
	f.probeHook = func(ctx context.Context, cfg types.AgentModelConfig) error {
		return errors.New("connection refused")
	}
	if _, err := f.ApplyModelToAllRoles(context.Background(), "glm-flash", "high"); err == nil {
		t.Fatalf("探测失败应返回错误")
	}
	disk, err := config.LoadModelsRegistry(regPath)
	if err != nil || disk == nil {
		t.Fatalf("reload: %v", err)
	}
	if len(disk.RoleBindings) != 0 {
		t.Fatalf("fail-closed：不应写入任何绑定: %+v", disk.RoleBindings)
	}
	// 未知条目 / 空 key 条目同样拒绝。
	if _, err := f.ApplyModelToAllRoles(context.Background(), "none", ""); err == nil {
		t.Fatalf("未知条目应报错")
	}
	if err := f.registry.Add(types.ModelEntry{ID: "nokey", Provider: "openai", Model: "m"}); err != nil {
		t.Fatalf("add nokey: %v", err)
	}
	if _, err := f.ApplyModelToAllRoles(context.Background(), "nokey", ""); err == nil {
		t.Fatalf("空 api_key 条目应报错")
	}
}

func TestModelEntryThinkingOptions(t *testing.T) {
	// 未声明 = 默认四档。
	e := types.ModelEntry{}
	got := e.ThinkingOptions()
	if len(got) != 4 || got[0] != "off" || got[3] != "high" {
		t.Fatalf("默认档位错误: %v", got)
	}
	// 声明子集 + 非法值过滤。
	e.ThinkingLevels = []string{"high", "bogus", "off"}
	got = e.ThinkingOptions()
	if len(got) != 2 || got[0] != "high" || got[1] != "off" {
		t.Fatalf("声明档位过滤错误: %v", got)
	}
	// 全非法 = 回落默认。
	e.ThinkingLevels = []string{"bogus"}
	if got = e.ThinkingOptions(); len(got) != 4 {
		t.Fatalf("全非法应回落默认四档: %v", got)
	}
}
