package model

import (
	"context"
	"errors"
	"testing"

	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/types"
	"github.com/go-kratos/blades"
)

type fakeProv struct{ name string }

func (p *fakeProv) Name() string { return p.name }
func (p *fakeProv) Generate(ctx context.Context, req *blades.ModelRequest) (*blades.ModelResponse, error) {
	return nil, errors.New(p.name + " boom")
}
func (p *fakeProv) NewStreaming(ctx context.Context, req *blades.ModelRequest) blades.Generator[*blades.ModelResponse, error] {
	return func(yield func(*blades.ModelResponse, error) bool) { yield(nil, errors.New(p.name+" boom")) }
}

type okProv struct{ name string }

func (p *okProv) Name() string { return p.name }
func (p *okProv) Generate(ctx context.Context, req *blades.ModelRequest) (*blades.ModelResponse, error) {
	return &blades.ModelResponse{}, nil
}
func (p *okProv) NewStreaming(ctx context.Context, req *blades.ModelRequest) blades.Generator[*blades.ModelResponse, error] {
	return func(yield func(*blades.ModelResponse, error) bool) { yield(&blades.ModelResponse{}, nil) }
}

func TestSmartFallbackCooldownAndActiveTracking(t *testing.T) {
	f := NewModelFactory(nil)
	fp := newFallbackProvider("bot_x", &fakeProv{name: "bad-main"}, []string{"backup-a"}, func(rid, eid string) (blades.ModelProvider, error) {
		return &okProv{name: "good-model"}, nil
	}, nil)
	f.wireFallbackTracking(fp, "bot_x", "primary-entry", "")

	// 第一次：主模型失败 → 切备胎成功，记录冷却与当前生效模型
	if _, err := fp.Generate(context.Background(), &blades.ModelRequest{}); err != nil {
		t.Fatalf("expected fallback success, got %v", err)
	}
	if !f.inCooldown("primary-entry") {
		t.Fatalf("primary entry should be in cooldown after failure")
	}
	st := f.smart()
	st.mu.RLock()
	active := st.roleActive["bot_x"]
	st.mu.RUnlock()
	if active != "backup-a" {
		t.Fatalf("expected active backup-a, got %q", active)
	}
	if fp.Name() != "good-model" {
		t.Fatalf("ModelName() should report active provider name, got %q", fp.Name())
	}

	// 凭证吊销错误冷却 >= 5 分钟；普通 429 限流冷却 <= 90 秒
	f.noteEntryFailure("k-auth", errors.New("403 forbidden_api_key: api key revoked"))
	if !f.inCooldown("k-auth") {
		t.Fatal("revoked key should be in cooldown")
	}
}

func TestSmartPrimarySelectionByDuties(t *testing.T) {
	f := NewModelFactory(nil)
	reg := &memRegistry{entries: []types.ModelEntry{
		{ID: "lite-1", Name: "小快模型 lite", Model: "gpt-lite", APIKey: "k1", BaseURL: "https://a/v1", ContextWindow: 16000},
		{ID: "pro-1", Name: "深度推理 pro", Model: "deepseek-pro", APIKey: "k2", BaseURL: "https://b/v1", ContextWindow: 200000},
		{ID: "vis-1", Name: "视觉多模态 gemini", Model: "gemini-pro-vision", APIKey: "k3", BaseURL: "https://c/v1", ContextWindow: 128000},
	}}
	f.SetRegistry(reg)
	f.RegisterBotModelProfile("bot_lead", BotProfile{BotID: "lead", Name: "项目负责人", Auto: true})
	f.RegisterBotModelProfile("bot_art", BotProfile{BotID: "art", Name: "美术工程师", Auto: true})

	e1, ok1 := f.smartPrimaryEntryForRole("bot_lead")
	if !ok1 || e1.ID != "pro-1" {
		t.Fatalf("lead should pick pro-1, got %+v ok=%v", e1, ok1)
	}
	e2, ok2 := f.smartPrimaryEntryForRole("bot_art")
	if !ok2 || e2.ID != "vis-1" {
		t.Fatalf("art should pick vis-1, got %+v ok=%v", e2, ok2)
	}
	// 主模型冷却后自动让位
	f.noteEntryFailure("vis-1", errors.New("403 forbidden_api_key"))
	e2b, ok2b := f.smartPrimaryEntryForRole("bot_art")
	if !ok2b || e2b.ID == "vis-1" {
		t.Fatalf("cooldown vis-1 should not be selected as primary: %+v", e2b)
	}
}

type memRegistry struct {
	entries []types.ModelEntry
}

func (m *memRegistry) Models() []types.ModelEntry { return m.entries }
func (m *memRegistry) ModelByID(id string) (types.ModelEntry, bool) {
	for _, e := range m.entries {
		if e.ID == id {
			return e, true
		}
	}
	return types.ModelEntry{}, false
}
func (m *memRegistry) Binding(roleID string) (config.RoleBinding, bool) {
	return config.RoleBinding{}, false
}
func (m *memRegistry) Bindings() map[string]config.RoleBinding           { return nil }
func (m *memRegistry) SetBinding(roleID, modelID, thinking string) error { return nil }
func (m *memRegistry) SetBindingWithFallback(roleID, modelID, thinking string, fallback []string) error {
	return nil
}
func (m *memRegistry) Add(entry types.ModelEntry) error    { return nil }
func (m *memRegistry) Update(entry types.ModelEntry) error { return nil }
func (m *memRegistry) Delete(id string) error              { return nil }
func (m *memRegistry) MaybeReload() (bool, error)          { return false, nil }
