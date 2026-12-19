package model

// factory_model_config_test.go 覆盖模型配置模块的后端能力：
//   - 备胎链保存（主模型故障时也能保存，不探测）
//   - 换主模型不丢备胎（2026-12-19 修复）
//   - 备胎校验（自身/不存在/无 key/超上限）
//   - 测试连接（成功/失败分类/缺 key）

import (
	"context"
	"errors"
	"strings"
	"testing"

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
