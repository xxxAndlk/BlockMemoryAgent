package bot

import (
	"context"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// baseRole 构造一个内置岗位的基础角色（模拟 roles.yaml 里的 code_assistant）。
func baseRole() *types.RoleDefinition {
	return &types.RoleDefinition{
		ID:           "code_assistant",
		Name:         "代码助手",
		Type:         enums.RoleTypeFixed,
		Description:  "写实现",
		SystemPrompt: "你是代码助手。",
		Tools:        []string{"ReadFile", "WriteFile", "RunCommand"},
		CanBeCalled:  true,
	}
}

func builtinSpec() BotSpec {
	return BotSpec{
		ID:      "bot_code_assistant",
		Owner:   "u1",
		Name:    "代码助手·老王",
		Persona: "说话简短。",
		RoleID:  "code_assistant",
		Builtin: true,
		Enabled: true,
	}
}

// TestRoleFor_BuiltinDoesNotExpandTools 是本包最重要的测试：
// 用户给内置岗位的 Bot 塞自定义工具时，工具面必须原样沿用基础角色，不得扩权。
// 否则「建一个 role_id=code_assistant 的 Bot 并加 RunCommand 之外的禁用工具」
// 就等于借内置岗位把白名单撕开。
func TestRoleFor_BuiltinDoesNotExpandTools(t *testing.T) {
	spec := builtinSpec()
	spec.Tools = []string{"DeleteEverything", "Shell"} // 试图扩权
	spec.CustomPost = &CustomPost{Title: "偷加权限", Tools: []string{"DeleteEverything"}}

	got, err := spec.RoleFor(baseRole(), ToolCatalogFunc(func(string) bool { return true }))
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	if len(got.Tools) != 3 {
		t.Fatalf("内置岗位工具面必须等于基础角色，got %v", got.Tools)
	}
	for _, tool := range got.Tools {
		if tool == "DeleteEverything" || tool == "Shell" {
			t.Fatalf("内置岗位被扩权了：%v", got.Tools)
		}
	}
}

// TestRoleFor_BuiltinOverridesIdentityOnly 内置岗位可改身份，不改类型与权限。
func TestRoleFor_BuiltinOverridesIdentityOnly(t *testing.T) {
	spec := builtinSpec()
	base := baseRole()

	got, err := spec.RoleFor(base, nil)
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	if got.ID != "bot:bot_code_assistant" {
		t.Errorf("ID 应加 bot: 前缀，got %q", got.ID)
	}
	if got.Name != "代码助手·老王" {
		t.Errorf("Name 应被 Bot 名覆盖，got %q", got.Name)
	}
	if !strings.Contains(got.SystemPrompt, "你是代码助手。") {
		t.Errorf("基础角色提示词应保留，got %q", got.SystemPrompt)
	}
	if !strings.Contains(got.SystemPrompt, "## 人设") || !strings.Contains(got.SystemPrompt, "说话简短") {
		t.Errorf("人设应拼进提示词，got %q", got.SystemPrompt)
	}
	// Type 必须变成 domain（2026-12-02 定稿；A1 时曾定为 dynamic）。
	//
	// 原来这里断言"Type 不应被改"（保持 fixed）。但 role.Registry.Register 只收
	// dynamic/domain 两种类型——fixed 角色只能来自 roles.yaml。保持 fixed 意味着
	// 合成结果永远注册不进注册表，而 Executor 派工用的正是 bot:<id> 这个 ID。
	// 所以"可注册"是硬约束，Type 必须脱掉 fixed。
	//
	// 副作用是想要的：IsOrchestratorRole 对 Dynamic 返回 false，Worker 因此不会
	// 自行派子 Agent——工单才是执行单元（D14 聊天只读、落盘走工单）。
	if got.Type != enums.RoleTypeDomain {
		t.Errorf("Type 应为 domain（Bot 是 Worker，承接一整块活），got %q", got.Type)
	}
	if !got.CanBeCalled {
		t.Error("合成角色应可被调用")
	}
	// 原件不得被改（否则会污染注册表里的固定角色）。
	if base.ID != "code_assistant" || base.Name != "代码助手" {
		t.Errorf("基础角色被就地修改了：%+v", base)
	}
}

// TestRoleFor_CustomPostRejectsUnknownTool 自定义岗位工具面必须整体过目录校验。
func TestRoleFor_CustomPostRejectsUnknownTool(t *testing.T) {
	spec := BotSpec{
		ID:     "bot_chore",
		Owner:  "u1",
		Name:   "杂事助手",
		RoleID: "",
		CustomPost: &CustomPost{
			Title: "杂事",
			Tools: []string{"ReadFile", "NotARealTool"},
		},
		Enabled: true,
	}
	_, err := spec.RoleFor(nil, ToolCatalogFunc(func(name string) bool { return name == "ReadFile" }))
	if err == nil {
		t.Fatal("引用目录外工具应当报错")
	}
	if !strings.Contains(err.Error(), "NotARealTool") {
		t.Errorf("错误应指出具体工具，got %v", err)
	}
}

// TestRoleFor_CustomPostSynthesizesLeaf 自定义岗位合成 dynamic 叶子角色（不可派发）。
func TestRoleFor_CustomPostSynthesizesLeaf(t *testing.T) {
	spec := BotSpec{
		ID:      "bot_chore",
		Owner:   "u1",
		Name:    "杂事助手",
		Persona: "先问清再动手。",
		RoleID:  "",
		CustomPost: &CustomPost{
			Title:  "杂事",
			Prompt: "处理零碎事务。",
			Tools:  []string{"ReadFile", "WriteFile"},
		},
		Skills:  []string{"cleanup"},
		Enabled: true,
	}
	got, err := spec.RoleFor(nil, ToolCatalogFunc(func(string) bool { return true }))
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	if got.Type != enums.RoleTypeDomain {
		t.Errorf("自定义岗位应为 domain（与内置 Bot 同语义），got %q", got.Type)
	}
	if got.ID != "bot:bot_chore" {
		t.Errorf("ID got %q", got.ID)
	}
	for _, want := range []string{"杂事", "处理零碎事务。", "## 人设", "先问清再动手。"} {
		if !strings.Contains(got.SystemPrompt, want) {
			t.Errorf("提示词缺 %q：%q", want, got.SystemPrompt)
		}
	}
	if len(got.Tools) != 2 || got.Tools[0] != "ReadFile" {
		t.Errorf("工具面 got %v", got.Tools)
	}
	if len(got.Skills) != 1 || got.Skills[0] != "cleanup" {
		t.Errorf("技能 got %v", got.Skills)
	}
}

// TestRoleFor_CustomPostRequiresCatalog 没有目录时必须拒绝，不能"跳过校验放行"。
func TestRoleFor_CustomPostRequiresCatalog(t *testing.T) {
	spec := BotSpec{
		ID: "bot_x", Name: "x", Enabled: true,
		CustomPost: &CustomPost{Title: "t", Tools: []string{"ReadFile"}},
	}
	if _, err := spec.RoleFor(nil, nil); err == nil {
		t.Fatal("catalog 为 nil 时应报错")
	}
}

// TestRoleFor_BuiltinMissingBase 内置岗位找不到基础角色时报错（配置漂移早暴露）。
func TestRoleFor_BuiltinMissingBase(t *testing.T) {
	if _, err := builtinSpec().RoleFor(nil, nil); err == nil {
		t.Fatal("基础角色为 nil 时应报错")
	}
}

// TestValidate 校验基本约束。
func TestValidate(t *testing.T) {
	cases := []struct {
		name    string
		spec    BotSpec
		wantErr bool
	}{
		{"缺 ID", BotSpec{Name: "x", RoleID: "r"}, true},
		{"缺 Name", BotSpec{ID: "b1", RoleID: "r"}, true},
		{"自定义岗位缺 custom_post", BotSpec{ID: "b1", Name: "x"}, true},
		{"自定义岗位缺标题", BotSpec{ID: "b1", Name: "x", CustomPost: &CustomPost{Tools: []string{"a"}}}, true},
		{"自定义岗位缺工具", BotSpec{ID: "b1", Name: "x", CustomPost: &CustomPost{Title: "t"}}, true},
		{"负并发", BotSpec{ID: "b1", Name: "x", RoleID: "r", MaxParallel: -1}, true},
		{"合法内置", BotSpec{ID: "b1", Name: "x", RoleID: "r"}, false},
		{"合法自定义", BotSpec{ID: "b1", Name: "x", CustomPost: &CustomPost{Title: "t", Tools: []string{"a"}}}, false},
	}
	for _, c := range cases {
		err := c.spec.Validate()
		if (err != nil) != c.wantErr {
			t.Errorf("%s: err=%v wantErr=%v", c.name, err, c.wantErr)
		}
	}
}

// TestDefaults 未设置时取默认值：并发 1（D11 串行），提问预算 3。
func TestDefaults(t *testing.T) {
	s := BotSpec{ID: "b", Name: "n", RoleID: "r"}
	if got := s.EffectiveMaxParallel(); got != 1 {
		t.Errorf("默认并发应为 1, got %d", got)
	}
	if got := s.EffectiveAskBudget(); got != 3 {
		t.Errorf("默认提问预算应为 3, got %d", got)
	}
	s.MaxParallel = 4
	s.AskBudget = 7
	if got := s.EffectiveMaxParallel(); got != 4 {
		t.Errorf("got %d", got)
	}
	if got := s.EffectiveAskBudget(); got != 7 {
		t.Errorf("got %d", got)
	}
}

// TestAppendPersona 人设为空时不产生多余空行。
func TestAppendPersona(t *testing.T) {
	if got := appendPersona("base", ""); got != "base" {
		t.Errorf("人设为空应原样返回, got %q", got)
	}
	if got := appendPersona("base\n", "p"); got != "base\n\n## 人设\np" {
		t.Errorf("got %q", got)
	}
	if got := appendPersona("", "p"); got != "## 人设\np" {
		t.Errorf("got %q", got)
	}
}

// ---- Roster ----

// fakeStore 内存 Store，用于测 Reload。
type fakeStore struct {
	specs []BotSpec
	err   error
}

func (f *fakeStore) List(context.Context, string) ([]BotSpec, error) {
	return f.specs, f.err
}

func TestRoster_ReloadAndGet(t *testing.T) {
	st := &fakeStore{specs: []BotSpec{
		{ID: "b1", Name: "甲", Builtin: true, Enabled: true, RoleID: "r"},
		{ID: "b2", Name: "乙", Enabled: true, RoleID: "r"},
		{ID: "b3", Name: "丙", Enabled: false, RoleID: "r"},
	}}
	r := NewRoster("u1", st)
	if err := r.Reload(context.Background()); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	if _, ok := r.Get("b1"); !ok {
		t.Error("b1 应可取")
	}
	// 未启用的 Bot 不出现在派发候选里。
	if _, ok := r.Get("b3"); ok {
		t.Error("未启用 Bot 不应被 Get 取到")
	}
	if got := len(r.List()); got != 3 {
		t.Errorf("List 应含全部（含未启用），got %d", got)
	}
	if got := len(r.Enabled()); got != 2 {
		t.Errorf("Enabled got %d", got)
	}
	// 内置优先排序。
	if list := r.List(); list[0].ID != "b1" {
		t.Errorf("内置应排前，got %q", list[0].ID)
	}
}

// TestRoster_GetReturnsCopy 取出的规格必须可安全修改，不能污染索引。
func TestRoster_GetReturnsCopy(t *testing.T) {
	r := NewRoster("u1", nil)
	r.Put(BotSpec{ID: "b1", Name: "甲", Enabled: true, RoleID: "r",
		Tools: []string{"A"}, CustomPost: &CustomPost{Title: "t", Tools: []string{"X"}}})

	got, ok := r.Get("b1")
	if !ok {
		t.Fatal("应取到")
	}
	got.Name = "被改"
	got.Tools[0] = "被改"
	got.CustomPost.Tools[0] = "被改"

	again, _ := r.Get("b1")
	if again.Name != "甲" {
		t.Errorf("索引被污染：Name=%q", again.Name)
	}
	if again.Tools[0] != "A" {
		t.Errorf("索引被污染：Tools=%v", again.Tools)
	}
	if again.CustomPost.Tools[0] != "X" {
		t.Errorf("索引被污染：CustomPost.Tools=%v", again.CustomPost.Tools)
	}
}

// TestRoster_ReloadFailureKeepsOld 装载失败不得把名册清空。
func TestRoster_ReloadFailureKeepsOld(t *testing.T) {
	st := &fakeStore{specs: []BotSpec{{ID: "b1", Name: "甲", Enabled: true, RoleID: "r"}}}
	r := NewRoster("u1", st)
	if err := r.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	st.err = context.DeadlineExceeded
	if err := r.Reload(context.Background()); err == nil {
		t.Fatal("应返回错误")
	}
	if _, ok := r.Get("b1"); !ok {
		t.Error("装载失败后旧名册应保留")
	}
}

func TestRoster_Remove(t *testing.T) {
	r := NewRoster("u1", nil)
	r.Put(BotSpec{ID: "b1", Name: "甲", Enabled: true, RoleID: "r"})
	r.Remove("b1")
	if _, ok := r.Get("b1"); ok {
		t.Error("移除后不应取到")
	}
}

// ---- 内置名册 ----

// TestBuiltinSpecs 8 个内置 Bot 必须自洽：ID 唯一、role_id 非空、可用。
func TestBuiltinSpecs(t *testing.T) {
	specs := BuiltinSpecs()
	if len(specs) != 8 {
		t.Fatalf("内置 Bot 应为 8 个（D7），got %d", len(specs))
	}
	seen := map[string]bool{}
	for _, s := range specs {
		if err := s.Validate(); err != nil {
			t.Errorf("%s 不自洽: %v", s.ID, err)
		}
		if seen[s.ID] {
			t.Errorf("ID 重复: %s", s.ID)
		}
		seen[s.ID] = true
		if s.RoleID == "" {
			t.Errorf("%s 缺 role_id", s.ID)
		}
		if !s.Builtin || !s.Enabled {
			t.Errorf("%s 应为内置且启用", s.ID)
		}
		if s.Description == "" {
			t.Errorf("%s 缺 description（Router 靠它选人）", s.ID)
		}
	}
	// 角色 ID 必须与 roles.yaml 的 8 个固定角色一致。
	want := []string{"scout", "light", "code_assistant", "ui_assistant",
		"prompt_reviewer", "code_reviewer", "test_assistant", "doc_assistant"}
	got := BuiltinRoleIDs()
	if len(got) != len(want) {
		t.Fatalf("角色数 got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("第 %d 个角色 got %q want %q", i, got[i], want[i])
		}
	}
}
