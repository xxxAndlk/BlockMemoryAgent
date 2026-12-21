package bot

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/prompts"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// domainRole 构造 domain 的角色定义——Bot 的复制来源（「domain 复制做实事」）。
// 刻意带上派发工具与编排者提示词：Bot 是它的副本，但这两样不能被继承。
func domainRole() *types.RoleDefinition {
	return &types.RoleDefinition{
		ID:           "domain",
		Name:         "DomainAgent",
		Type:         enums.RoleTypeDomain,
		SystemPrompt: prompts.DomainAgent,
		Tools:        []string{"call_sub_agent", "call_sub_agents", "ReadFile", "WriteFile", "RunCommand", "ask_user"},
		ModelConfig:  types.AgentModelConfig{ModelRef: "ark-glm-5.3-flash", Thinking: "high", Temperature: 0},
	}
}

var someTools = ToolCatalogFunc(func(name string) bool {
	switch name {
	case "ReadFile", "WriteFile", "RunCommand", "ListDir":
		return true
	}
	return false
})

func validSpec() BotSpec {
	return BotSpec{
		ID: "bot_x", Owner: "u1", Name: "代码助手·老王",
		Duties: "写实现，改完自己验证。", Description: "写实现的人",
		Persona: "说话简短。", Tools: []string{"ReadFile", "WriteFile"}, Enabled: true,
	}
}

// ---- Validate ----

func TestValidate(t *testing.T) {
	base := validSpec()
	cases := []struct {
		name    string
		mutate  func(*BotSpec)
		wantErr string // 为空表示合法
	}{
		{"合法", func(*BotSpec) {}, ""},
		{"缺 ID", func(s *BotSpec) { s.ID = "" }, "id is required"},
		{"缺 Name", func(s *BotSpec) { s.Name = " " }, "name is required"},
		{"缺职责", func(s *BotSpec) { s.Duties = " \n" }, "duties is required"},
		{"没有工具", func(s *BotSpec) { s.Tools = nil }, "tools must not be empty"},
		{"工具名有空串", func(s *BotSpec) { s.Tools = []string{"ReadFile", " "} }, "empty name"},
		{"派发工具 call_sub_agent", func(s *BotSpec) { s.Tools = []string{"call_sub_agent"} }, "dispatch tool"},
		{"派发工具 map_sub_agents", func(s *BotSpec) { s.Tools = []string{"map_sub_agents"} }, "dispatch tool"},
		{"思考强度非法", func(s *BotSpec) { s.Thinking = "ultra" }, "thinking must be one of"},
		{"负并发", func(s *BotSpec) { s.MaxParallel = -1 }, "max_parallel"},
		{"负提问额度", func(s *BotSpec) { s.AskBudget = -1 }, "ask_budget"},
		{"负时限", func(s *BotSpec) { s.WallClockMin = -5 }, "wall_clock_min"},
	}
	for _, c := range cases {
		s := base
		c.mutate(&s)
		err := s.Validate()
		if c.wantErr == "" {
			if err != nil {
				t.Errorf("%s: 不该报错, got %v", c.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: err=%v, 应含 %q", c.name, err, c.wantErr)
		}
	}
}

// ---- RoleFor：Bot 是 domain 的副本 ----

// TestRoleFor_CopiesDomain 副本继承 domain 的类型与（未指定时的）模型配置，
// 身份、职责、工具面换成 Bot 自己的。
func TestRoleFor_CopiesDomain(t *testing.T) {
	out, err := validSpec().RoleFor(domainRole(), someTools)
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	if out.Type != enums.RoleTypeDomain {
		t.Errorf("Type = %q，副本必须继承 domain（CanCall 规则 3 的硬前置）", out.Type)
	}
	if out.ID != "bot:bot_x" {
		t.Errorf("ID = %q", out.ID)
	}
	if out.Name != "代码助手·老王" || out.Description != "写实现的人" {
		t.Errorf("身份未换成 Bot 的: Name=%q Description=%q", out.Name, out.Description)
	}
	if !out.CanBeCalled {
		t.Error("Bot 必须可被总管调用")
	}
	// 未指定模型 → 整份继承 domain 的模型配置。
	if out.ModelConfig != domainRole().ModelConfig {
		t.Errorf("未指定模型时应继承 domain 的模型配置, got %+v", out.ModelConfig)
	}
}

// TestRoleFor_DoesNotInheritDomainPowers 是本包最重要的测试：
// domain 是「可下拆的编排者」，它的派发工具与编排提示词不能被副本继承。
// 继承了工具面 = Bot 能绕开工单在内部再派兵；继承了提示词 = 让一个没有
// call_sub_agent 的执行者反复去调它没有的工具。
func TestRoleFor_DoesNotInheritDomainPowers(t *testing.T) {
	out, err := validSpec().RoleFor(domainRole(), someTools)
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	if got := strings.Join(out.Tools, ","); got != "ReadFile,WriteFile" {
		t.Errorf("工具面应恰为 Bot 自己的, got %v", out.Tools)
	}
	for _, banned := range []string{"call_sub_agent", "call_sub_agents"} {
		if strings.Contains(out.SystemPrompt, banned) {
			t.Errorf("系统提示词含 %q：继承了 domain 的编排者口径", banned)
		}
	}
	if out.SystemPrompt == domainRole().SystemPrompt {
		t.Error("系统提示词不该是 domain 的原文")
	}
}

// TestRoleFor_ModelOverride 指定了模型就用 Bot 自己的；只给思考强度则沿用 domain 的模型。
func TestRoleFor_ModelOverride(t *testing.T) {
	s := validSpec()
	s.ModelID, s.Thinking, s.Temperature = "ark-deepseek-v4-flash", "medium", 0.4
	out, err := s.RoleFor(domainRole(), someTools)
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	mc := out.ModelConfig
	if mc.ModelRef != "ark-deepseek-v4-flash" || mc.Thinking != "medium" || mc.Temperature != 0.4 {
		t.Errorf("模型配置应取 Bot 自己的, got %+v", mc)
	}

	s = validSpec()
	s.Thinking = "low" // 只换档位，不换模型
	out, err = s.RoleFor(domainRole(), someTools)
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	if out.ModelConfig.ModelRef != "ark-glm-5.3-flash" || out.ModelConfig.Thinking != "low" {
		t.Errorf("只给思考强度时应沿用 domain 的模型, got %+v", out.ModelConfig)
	}

	// 模型被删后写入的 ModelAuto 与空串同义：继承 domain，而不是把哨兵当 model_ref。
	s = validSpec()
	s.ModelID = ModelAuto
	out, err = s.RoleFor(domainRole(), someTools)
	if err != nil {
		t.Fatalf("RoleFor(ModelAuto): %v", err)
	}
	if out.ModelConfig.ModelRef != "ark-glm-5.3-flash" {
		t.Errorf("ModelAuto 应继承 domain 模型, got %+v", out.ModelConfig)
	}
}

// TestRoleFor_ParentsIncludeRouter 总管是唯一能派活给 Bot 的调用方；幂等。
func TestRoleFor_ParentsIncludeRouter(t *testing.T) {
	out, err := validSpec().RoleFor(domainRole(), someTools)
	if err != nil {
		t.Fatalf("RoleFor: %v", err)
	}
	if len(out.Parents) != 1 || out.Parents[0] != RouterRoleID {
		t.Fatalf("Parents = %v, 期望 [%s]", out.Parents, RouterRoleID)
	}
	// 幂等：已有总管时不重复追加。
	again := withRouterParent(out.Parents)
	if len(again) != 1 {
		t.Errorf("withRouterParent 不幂等: %v", again)
	}
}

// TestRoleFor_Rejects 没有复制来源、来源类型不对、没有目录、工具不在目录里，一律拒绝。
func TestRoleFor_Rejects(t *testing.T) {
	if _, err := validSpec().RoleFor(nil, someTools); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("缺 domain 应拒绝, got %v", err)
	}
	fixed := domainRole()
	fixed.Type = enums.RoleTypeFixed
	if _, err := validSpec().RoleFor(fixed, someTools); err == nil || !strings.Contains(err.Error(), "must be domain type") {
		t.Errorf("来源类型不是 domain 应拒绝, got %v", err)
	}
	if _, err := validSpec().RoleFor(domainRole(), nil); err == nil || !strings.Contains(err.Error(), "catalog is required") {
		t.Errorf("没有目录应拒绝（不能跳过校验放行）, got %v", err)
	}
	s := validSpec()
	s.Tools = []string{"ReadFile", "DeleteEverything"}
	_, err := s.RoleFor(domainRole(), someTools)
	if err == nil || !strings.Contains(err.Error(), "DeleteEverything") {
		t.Errorf("工具不在目录里应整体拒绝并点名, got %v", err)
	}
}

// ---- 提示词拼装 ----

// TestWorkerPrompt 所有 Bot 一条路径：通用纪律 + 职责（必带）+ 人设（可选）。
func TestWorkerPrompt(t *testing.T) {
	got := WorkerPrompt("  写实现。 \n", "")
	if !strings.HasPrefix(got, strings.TrimRight(prompts.BotWorker, "\n")) {
		t.Error("开头应是 Worker 通用纪律")
	}
	if !strings.Contains(got, "【你的职责】\n写实现。") {
		t.Errorf("职责段不对: %q", got[len(got)-40:])
	}
	if strings.Contains(got, "【人设】") {
		t.Error("人设为空时不该出现【人设】段")
	}
	got = WorkerPrompt("写实现。", "  说话简短。  ")
	if !strings.HasSuffix(got, "\n\n【人设】\n说话简短。") {
		t.Errorf("人设段不对（应裁掉首尾空白）: %q", got[len(got)-30:])
	}
}

// TestDefaults 未设置时取默认值：并发 1（D11 串行），提问预算 3。
func TestDefaults(t *testing.T) {
	s := BotSpec{ID: "b", Name: "n"}
	if got := s.EffectiveMaxParallel(); got != 1 {
		t.Errorf("默认并发应为 1, got %d", got)
	}
	if got := s.EffectiveAskBudget(); got != 3 {
		t.Errorf("默认提问预算应为 3, got %d", got)
	}
	s.MaxParallel, s.AskBudget = 4, 7
	if s.EffectiveMaxParallel() != 4 || s.EffectiveAskBudget() != 7 {
		t.Error("显式设置应生效")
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
		{ID: "b1", Name: "甲", Builtin: true, Enabled: true},
		{ID: "b2", Name: "乙", Enabled: true},
		{ID: "b3", Name: "丙", Enabled: false},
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
	if list := r.List(); list[0].ID != "b1" {
		t.Errorf("内置应排前，got %q", list[0].ID)
	}
}

// TestRoster_GetReturnsCopy 取出的规格必须可安全修改，不能污染索引。
func TestRoster_GetReturnsCopy(t *testing.T) {
	r := NewRoster("u1", nil)
	r.Put(BotSpec{ID: "b1", Name: "甲", Enabled: true, Tools: []string{"A"}, Skills: []string{"S"}})

	got, ok := r.Get("b1")
	if !ok {
		t.Fatal("应取到")
	}
	got.Name = "被改"
	got.Tools[0] = "被改"
	got.Skills[0] = "被改"

	again, _ := r.Get("b1")
	if again.Name != "甲" || again.Tools[0] != "A" || again.Skills[0] != "S" {
		t.Errorf("索引被污染：Name=%q Tools=%v Skills=%v", again.Name, again.Tools, again.Skills)
	}
}

// TestRoster_ReloadFailureKeepsOld 装载失败不得把名册清空。
func TestRoster_ReloadFailureKeepsOld(t *testing.T) {
	st := &fakeStore{specs: []BotSpec{{ID: "b1", Name: "甲", Enabled: true}}}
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
	r.Put(BotSpec{ID: "b1", Name: "甲", Enabled: true})
	r.Remove("b1")
	if _, ok := r.Get("b1"); ok {
		t.Error("移除后不应取到")
	}
}

// ---- 预置 Bot ----

// TestBuiltinSpecs 8 个预置 Bot 必须自洽：ID 唯一、职责/选人描述/模型齐全、可用、不派兵。
func TestBuiltinSpecs(t *testing.T) {
	specs := BuiltinSpecs()
	if len(specs) != 8 {
		t.Fatalf("预置 Bot 应为 8 个, got %d", len(specs))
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
		if !s.Builtin || !s.Enabled {
			t.Errorf("%s 应为内置且启用", s.ID)
		}
		if s.Description == "" {
			t.Errorf("%s 缺 description（总管靠它选人）", s.ID)
		}
		if s.ModelID == "" {
			t.Errorf("%s 缺 model_id（预置行应自带跑过真实任务的模型）", s.ID)
		}
		for _, tool := range s.Tools {
			// 这两样在 Bot 的位置上没有对象：用户没有邮箱（Worker 对用户说话要经路由），
			// 升档是会话顶层专用。带着只会让模型去调一个必然被拒的工具。
			//
			// send_message **已从这条禁令移除**（S5，2026-12-06）：Worker 长驻 +
			// 协作群之后，"没有兄弟域可发"的前提不成立了——同一个群里可能有几个
			// Worker 一起干一件事。能不能发给某个人仍由可见性矩阵（同群+上级）硬判定，
			// 所以放开工具不等于放开权限。
			if tool == "escalate_gear" || tool == "update_evolution_prompt" {
				t.Errorf("%s 的工具面带着 %q", s.ID, tool)
			}
		}
	}
}

// TestBuiltinSpec_Lookup 按 ID 或展示名取模板；返回的是副本，改了不污染出厂定义。
func TestBuiltinSpec_Lookup(t *testing.T) {
	byID, ok := BuiltinSpec(BotScout)
	if !ok {
		t.Fatal("按 ID 应取到侦察兵")
	}
	byName, ok := BuiltinSpec("侦察兵")
	if !ok || byName.ID != BotScout {
		t.Fatalf("按展示名应取到同一个, got %+v ok=%v", byName.ID, ok)
	}
	if _, ok := BuiltinSpec("不存在"); ok {
		t.Error("不存在的名字不该取到")
	}
	byID.Tools[0] = "被改"
	byID.Duties = "被改"
	again, _ := BuiltinSpec(BotScout)
	if again.Tools[0] == "被改" || again.Duties == "被改" {
		t.Error("出厂定义被污染")
	}
}

// ---- 播种 ----

// fakeSeedStore 记录播种调用。
type fakeSeedStore struct {
	existing map[string]bool
	inserted []BotSpec
	filled   map[string][]string // BotID → 这次允许补的字段（模拟库里哪些是空的）
	gapsSeen []BotSpec
	errAt    string // "exists" | "insert" | "fill"：在该步返回错误
}

func (f *fakeSeedStore) BotExists(_ context.Context, botID string) (bool, error) {
	if f.errAt == "exists" {
		return false, errors.New("boom")
	}
	return f.existing[botID], nil
}

func (f *fakeSeedStore) InsertBotIfAbsent(_ context.Context, spec BotSpec) (bool, error) {
	if f.errAt == "insert" {
		return false, errors.New("boom")
	}
	f.inserted = append(f.inserted, spec)
	return true, nil
}

func (f *fakeSeedStore) FillBotGaps(_ context.Context, fill BotSpec) ([]string, error) {
	if f.errAt == "fill" {
		return nil, errors.New("boom")
	}
	f.gapsSeen = append(f.gapsSeen, fill)
	return f.filled[fill.ID], nil
}

// TestSeed_InsertsAbsentAndBackfillsExisting 行不存在才插入；已存在的只补空字段；
// 「补了什么」如实上报，供启动日志说明哪些旧格式行被升级了。
func TestSeed_InsertsAbsentAndBackfillsExisting(t *testing.T) {
	st := &fakeSeedStore{
		existing: map[string]bool{BotScout: true, BotLight: true},
		filled:   map[string][]string{BotScout: {"duties", "tools", "model_id"}}, // 轻骑已是新格式，无需补
	}
	res, err := Seed(context.Background(), st, "u1")
	if err != nil {
		t.Fatalf("Seed: %v", err)
	}
	if len(res.Inserted) != 6 || len(res.Existing) != 2 {
		t.Errorf("新建 %d / 已存在 %d, 期望 6 / 2", len(res.Inserted), len(res.Existing))
	}
	for _, s := range st.inserted {
		if s.Owner != "u1" {
			t.Errorf("播种行应带 owner, got %q", s.Owner)
		}
		if s.Duties == "" || len(s.Tools) == 0 {
			t.Errorf("%s 播种行应自带职责与工具面", s.ID)
		}
	}
	// 已存在的两行都去过 FillBotGaps；补了字段的只有侦察兵。
	if len(st.gapsSeen) != 2 {
		t.Fatalf("已存在的行应各补一次空字段, got %d", len(st.gapsSeen))
	}
	if got := res.Backfilled[BotScout]; len(got) != 3 {
		t.Errorf("侦察兵应上报补了 3 个字段, got %v", got)
	}
	if _, ok := res.Backfilled[BotLight]; ok {
		t.Error("轻骑无需补，不该出现在 Backfilled 里")
	}
}

// TestSeed_ErrorsPropagate 任一步失败都要报出来，不能吞掉继续（否则名册缺人却无人知晓）。
func TestSeed_ErrorsPropagate(t *testing.T) {
	for _, at := range []string{"exists", "insert", "fill"} {
		st := &fakeSeedStore{errAt: at, existing: map[string]bool{BotScout: true}}
		if _, err := Seed(context.Background(), st, "u1"); err == nil {
			t.Errorf("%s 步失败应返回错误", at)
		}
	}
	if _, err := Seed(context.Background(), nil, "u1"); err == nil {
		t.Error("store 为 nil 应返回错误")
	}
}
