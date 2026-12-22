package model

// factory_model_config_test.go 覆盖模型配置模块的后端能力：
//   - 备胎链保存（主模型故障时也能保存，不探测）
//   - 换主模型不丢备胎（2026-12-19 修复）
//   - 备胎校验（自身/不存在/无 key/超上限）
//   - 测试连接（成功/失败分类/缺 key）

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/types"
)

func addModelEntry(t *testing.T, f *ModelFactory, entry types.ModelEntry) {
	t.Helper()
	if err := f.registry.Add(entry); err != nil {
		t.Fatalf("add registry entry %s: %v", entry.ID, err)
	}
}

func TestSetRoleFallbackPersistsAndSurvivesSwitch(t *testing.T) {
	f, _, _ := newSwitchTestFactory(t)
	addModelEntry(t, f, types.ModelEntry{ID: "third", Provider: "openai", Model: "third-model", APIKey: "k-third"})

	// 先给 meta 建立主绑定（meta 初始是内联配置，没有 ModelID，不能直接挂备胎）。
	f.probeHook = func(ctx context.Context, cfg types.AgentModelConfig) error { return nil }
	if _, err := f.SwitchModel(context.Background(), "meta", "glm-flash", "high"); err != nil {
		t.Fatalf("switch meta: %v", err)
	}
	if err := f.SetRoleFallback(context.Background(), "meta", []string{"deepseek", "third"}); err != nil {
		t.Fatalf("SetRoleFallback: %v", err)
	}
	st, err := f.CurrentModelInfo("meta")
	if err != nil {
		t.Fatalf("CurrentModelInfo: %v", err)
	}
	if !st.Bound || st.ModelID != "glm-flash" || len(st.Fallback) != 2 || st.Fallback[0] != "deepseek" || st.Fallback[1] != "third" {
		t.Fatalf("备胎保存错误: %+v", st)
	}
	if chain := f.fallbackChainFor("meta"); len(chain) != 2 || chain[0] != "deepseek" {
		t.Fatalf("provider 解析应读到备胎链: %v", chain)
	}

	// 换主模型：备胎必须还在（SetBinding 不再重建丢字段）。
	if _, err := f.SwitchModel(context.Background(), "meta", "third", "low"); err != nil {
		t.Fatalf("switch to third: %v", err)
	}
	st, _ = f.CurrentModelInfo("meta")
	if st.ModelID != "third" || len(st.Fallback) != 1 || st.Fallback[0] != "deepseek" {
		t.Fatalf("换主模型后备胎应保留且摘掉新主模型: %+v", st)
	}
}

func TestSetRoleFallbackCreatesBindingForModelRefRole(t *testing.T) {
	f, _, _ := newSwitchTestFactory(t)
	// ref_role 当前只有 model_ref，没有运行时绑定；保存备胎应补一条绑定。
	if err := f.SetRoleFallback(context.Background(), "ref_role", []string{"deepseek"}); err != nil {
		t.Fatalf("SetRoleFallback ref_role: %v", err)
	}
	st, err := f.CurrentModelInfo("ref_role")
	if err != nil {
		t.Fatalf("CurrentModelInfo: %v", err)
	}
	if !st.Bound || st.ModelID != "glm-flash" || len(st.Fallback) != 1 || st.Fallback[0] != "deepseek" {
		t.Fatalf("model_ref 角色备胎落点错误: %+v", st)
	}
}

func TestSetRoleFallbackValidation(t *testing.T) {
	f, _, _ := newSwitchTestFactory(t)
	addModelEntry(t, f, types.ModelEntry{ID: "nokey", Provider: "openai", Model: "nokey", APIKey: ""})
	addModelEntry(t, f, types.ModelEntry{ID: "restricted", Provider: "openai", Model: "r", APIKey: "k", SelectableRoles: []string{"domain"}})
	f.probeHook = func(ctx context.Context, cfg types.AgentModelConfig) error { return nil }
	if _, err := f.SwitchModel(context.Background(), "meta", "glm-flash", ""); err != nil {
		t.Fatalf("switch meta: %v", err)
	}

	cases := []struct {
		name string
		ids  []string
		want string
	}{
		{"self", []string{"glm-flash"}, "相同"},
		{"unknown", []string{"gone"}, "不在模型注册表"},
		{"no key", []string{"nokey"}, "未配置 api_key"},
		{"restricted", []string{"restricted"}, "仅限角色"},
		{"too many", []string{"deepseek", "third", "nokey", "restricted"}, "最多"},
	}
	// 补一个合法条目供超限用例凑数。
	addModelEntry(t, f, types.ModelEntry{ID: "third", Provider: "openai", Model: "third", APIKey: "k3"})
	for _, c := range cases {
		err := f.SetRoleFallback(context.Background(), "meta", c.ids)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err=%v, want contains %q", c.name, err, c.want)
		}
	}
}

func TestProbeModelEntry(t *testing.T) {
	f, _, _ := newSwitchTestFactory(t)
	// 成功：钩子被调用，结果 OK。
	f.entryProbeHook = func(ctx context.Context, cfg types.AgentModelConfig) error {
		if cfg.Model != "glm-5.3-flash" || cfg.MaxTokens != 1 {
			t.Fatalf("probe cfg = %+v", cfg)
		}
		return nil
	}
	res := f.ProbeModelEntry(context.Background(), "glm-flash", "domain")
	if !res.OK || res.ModelID != "glm-flash" || res.Model != "glm-5.3-flash" || res.Provider != "openai" {
		t.Fatalf("probe success = %+v", res)
	}
	if res.LatencyMS < 0 || res.TestedAt.IsZero() {
		t.Fatalf("probe result missing latency/time: %+v", res)
	}

	// 失败：错误分类 + 提示，不返回 Go error。
	f.entryProbeHook = func(ctx context.Context, cfg types.AgentModelConfig) error {
		return errors.New(`400 {"error":{"code":"InvalidSubscription"}}`)
	}
	res = f.ProbeModelEntry(context.Background(), "glm-flash", "domain")
	if res.OK || res.ErrorKind != ModelErrorSubscription || res.Hint == "" {
		t.Fatalf("probe subscription = %+v", res)
	}

	// 缺条目 / 缺 key：配置类错误，不触网。
	res = f.ProbeModelEntry(context.Background(), "gone", "")
	if res.OK || res.ErrorKind != ModelErrorConfig || res.RoleID != "domain" {
		t.Fatalf("probe missing entry = %+v", res)
	}
	addModelEntry(t, f, types.ModelEntry{ID: "nokey", Provider: "openai", Model: "nokey"})
	res = f.ProbeModelEntry(context.Background(), "nokey", "meta")
	if res.OK || res.ErrorKind != ModelErrorConfig || res.Hint == "" {
		t.Fatalf("probe no key = %+v", res)
	}
}

// TestFallbackChainDynamicRoleInheritsDomain 动态角色（bot_xxx 合成角色）没有自己的
// 绑定/配置页，继承 domain 的备胎链；否则 Worker 继承 domain 主模型后仍无降级。
func TestFallbackChainDynamicRoleInheritsDomain(t *testing.T) {
	f, _, _ := newSwitchTestFactory(t)
	f.probeHook = func(ctx context.Context, cfg types.AgentModelConfig) error { return nil }
	if _, err := f.SwitchModel(context.Background(), "domain", "glm-flash", ""); err != nil {
		t.Fatalf("switch domain: %v", err)
	}
	if err := f.SetRoleFallback(context.Background(), "domain", []string{"deepseek"}); err != nil {
		t.Fatalf("SetRoleFallback domain: %v", err)
	}
	if chain := f.fallbackChainFor("bot_abc"); len(chain) != 1 || chain[0] != "deepseek" {
		t.Fatalf("动态角色应继承 domain 备胎: %v", chain)
	}
	// 固定角色不自动继承（避免绕过 selectable_roles 白名单）。
	f.cfg.FixedRoles = append(f.cfg.FixedRoles, types.RoleDefinition{ID: "fixed_x", Name: "x"})
	if chain := f.fallbackChainFor("fixed_x"); len(chain) != 0 {
		t.Fatalf("固定角色不应继承 domain 备胎: %v", chain)
	}
}

func TestDeleteModelRejectsReferencesAndDeletesUnused(t *testing.T) {
	f, _, _ := newSwitchTestFactory(t)
	addModelEntry(t, f, types.ModelEntry{ID: "unused", Provider: "openai", Model: "unused", APIKey: "k-u"})
	f.probeHook = func(ctx context.Context, cfg types.AgentModelConfig) error { return nil }

	if err := f.DeleteModel("missing"); !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("missing model error = %v, want ErrModelNotFound", err)
	}
	if err := f.DeleteModel("unused"); err != nil {
		t.Fatalf("delete unused: %v", err)
	}
	if _, ok := f.registry.ModelByID("unused"); ok {
		t.Fatal("unused model should be removed")
	}

	// 角色主绑定也是软引用：模型页已不再暴露角色，删除时自动重绑到注册表里另一条模型。
	if _, err := f.SwitchModel(context.Background(), "meta", "glm-flash", ""); err != nil {
		t.Fatalf("switch meta: %v", err)
	}
	if err := f.DeleteModel("glm-flash"); err != nil {
		t.Fatalf("delete role-primary model: %v", err)
	}
	if _, ok := f.registry.ModelByID("glm-flash"); ok {
		t.Fatal("role-primary model should be deleted")
	}
	st, err := f.CurrentModelInfo("meta")
	if err != nil {
		t.Fatalf("meta after role rebind: %v", err)
	}
	if !st.Bound || st.ModelID != "deepseek" {
		t.Fatalf("meta should rebind to remaining model, got %+v", st)
	}

	// 备胎链是软引用：删除时自动从链里摘掉，不阻塞（否则用户要先逐个清备胎）。
	addModelEntry(t, f, types.ModelEntry{ID: "fallback-only", Provider: "openai", Model: "fallback-only", APIKey: "k-f"})
	if err := f.SetRoleFallback(context.Background(), "meta", []string{"fallback-only"}); err != nil {
		t.Fatalf("set fallback: %v", err)
	}
	if err := f.DeleteModel("fallback-only"); err != nil {
		t.Fatalf("delete fallback-only model: %v", err)
	}
	st, _ = f.CurrentModelInfo("meta")
	if len(st.Fallback) != 0 {
		t.Fatalf("deleted model must be removed from fallback chain: %+v", st)
	}

	// Bot 的独立 model_id 是软引用：删除前经 detachHook 清成“自动跟随 domain”，不阻塞。
	addModelEntry(t, f, types.ModelEntry{ID: "bot-only", Provider: "openai", Model: "bot-only", APIKey: "k-b"})
	var detached []string
	f.SetModelDetachHook(func(modelID string) ([]string, error) {
		if modelID == "bot-only" {
			detached = append(detached, "Bot 文本统计专员（bot_805d40915525）")
		}
		return detached, nil
	})
	if err := f.DeleteModel("bot-only"); err != nil {
		t.Fatalf("delete bot-only model: %v", err)
	}
	if len(detached) != 1 {
		t.Fatalf("detach hook should clear bot refs, got %v", detached)
	}
	if _, ok := f.registry.ModelByID("bot-only"); ok {
		t.Fatal("bot-only model should be removed")
	}

	// 清理软引用失败时中止删除：宁可暂时不能删，也不要留下悬空的 bot model_id。
	addModelEntry(t, f, types.ModelEntry{ID: "bot-stuck", Provider: "openai", Model: "bot-stuck", APIKey: "k-s"})
	f.SetModelDetachHook(func(string) ([]string, error) {
		return nil, errors.New("db down")
	})
	if err := f.DeleteModel("bot-stuck"); err == nil || !strings.Contains(err.Error(), "模型未删除") {
		t.Fatalf("detach failure should abort delete, got %v", err)
	}
	if _, ok := f.registry.ModelByID("bot-stuck"); !ok {
		t.Fatal("detach failure should keep model")
	}
}

func TestDeleteModelAllowsStaticModelRef(t *testing.T) {
	f, _, _ := newSwitchTestFactory(t)
	// ref_role 只有 roles.yaml model_ref，没有主绑定；删除后 resolveConfig 应自动
	// 跟随剩余唯一模型（deepseek），而不是让角色因悬空引用失效。
	if err := f.DeleteModel("glm-flash"); err != nil {
		t.Fatalf("delete model_ref-only entry: %v", err)
	}
	if _, ok := f.registry.ModelByID("glm-flash"); ok {
		t.Fatal("glm-flash should be deleted")
	}
	cfg, err := f.resolveConfig("ref_role")
	if err != nil {
		t.Fatalf("resolveConfig(ref_role) after delete: %v", err)
	}
	if cfg.Model != "deepseek-v4" {
		t.Fatalf("ref_role should fall back to remaining sole model, got %+v", cfg)
	}
}

func TestDeleteModelRejectsLastModel(t *testing.T) {
	cfg := &config.RoleConfigFile{
		MetaAgent:   config.MetaAgentConfig{ModelConfig: types.AgentModelConfig{ModelRef: "only-model"}},
		DomainAgent: config.DomainAgentConfig{ModelConfig: types.AgentModelConfig{Provider: "openai", Model: "domain", APIKey: "k"}},
	}
	f := NewModelFactory(cfg)
	store, err := config.NewRegistryStore(filepath.Join(t.TempDir(), "models.json"))
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	if err := store.Add(types.ModelEntry{ID: "only-model", Provider: "openai", Model: "only", APIKey: "k"}); err != nil {
		t.Fatalf("add: %v", err)
	}
	f.SetRegistry(store)
	if err := f.DeleteModel("only-model"); !errors.Is(err, ErrLastModel) {
		t.Fatalf("last model should be protected, got %v", err)
	}
}
