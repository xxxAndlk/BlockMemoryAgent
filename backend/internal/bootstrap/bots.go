package bootstrap

// bots.go Bot 名册装配（SuperAgent 与 Bot 模式重构，Phase 1）。
//
// 为什么适配器在这里而不是 internal/bot：bot 包是中立层，不得 import store
//（依赖规则见 docs/superpowers/plans/dependency-rules.md）。bootstrap 同时能看见
// 两者，是放桥接层的位置。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/domain/role"
	"github.com/blockmemory/agent/backend/internal/model"
	"github.com/blockmemory/agent/backend/internal/store"
)

// botStoreAdapter 把 store 层的函数式 API 适配成 bot 包需要的接口。
type botStoreAdapter struct {
	db *sql.DB
}

// List 实现 bot.Store。
func (a *botStoreAdapter) List(ctx context.Context, owner string) ([]bot.BotSpec, error) {
	rows, err := store.ListBots(ctx, a.db, owner)
	if err != nil {
		return nil, err
	}
	out := make([]bot.BotSpec, 0, len(rows))
	for _, r := range rows {
		spec, err := botRowToSpec(r)
		if err != nil {
			// 单行损坏不应让整个名册装载失败（否则一个坏 JSON 会锁死启动）。
			continue
		}
		out = append(out, spec)
	}
	return out, nil
}

// GetBot 实现 server.BotStore（HTTP 层取单行）。
func (a *botStoreAdapter) GetBot(ctx context.Context, botID string) (*store.BotRow, bool, error) {
	return store.GetBot(ctx, a.db, botID)
}

// ListBots 实现 server.BotStore。
func (a *botStoreAdapter) ListBots(ctx context.Context, owner string) ([]store.BotRow, error) {
	return store.ListBots(ctx, a.db, owner)
}

// UpsertBot 实现 server.BotStore。
func (a *botStoreAdapter) UpsertBot(ctx context.Context, row store.BotRow) error {
	return store.UpsertBot(ctx, a.db, row)
}

// ArchiveBot 实现 server.BotStore。
func (a *botStoreAdapter) ArchiveBot(ctx context.Context, botID string) error {
	return store.ArchiveBot(ctx, a.db, botID)
}

// BotExists 实现 bot.SeedStore。
func (a *botStoreAdapter) BotExists(ctx context.Context, botID string) (bool, error) {
	return store.BotExists(ctx, a.db, botID)
}

// InsertBotIfAbsent 实现 bot.SeedStore。
func (a *botStoreAdapter) InsertBotIfAbsent(ctx context.Context, spec bot.BotSpec) (bool, error) {
	return store.InsertBotIfAbsent(ctx, a.db, botSpecToRow(spec))
}

// FillBotGaps 实现 bot.SeedStore：只补空字段，返回补了哪些。
func (a *botStoreAdapter) FillBotGaps(ctx context.Context, spec bot.BotSpec) ([]string, error) {
	return store.FillBotGaps(ctx, a.db, botSpecToRow(spec))
}

// botRowToSpec store 行 → 规格。
//
// 旧格式行（有 role_id / custom_post 的）在这里只是「读进来」：role_id 不再映射成
// 任何字段，custom_post 的职责由 store.BackfillLegacyCustomPosts 一次性搬进 duties。
// 因此这里不需要知道退役列存在。
func botRowToSpec(r store.BotRow) (bot.BotSpec, error) {
	spec := bot.BotSpec{
		ID:           r.ID,
		Owner:        r.Owner,
		Name:         r.Name,
		Avatar:       r.Avatar,
		Persona:      r.Persona,
		Duties:       r.Duties,
		Description:  r.Description,
		ModelID:      r.ModelID,
		Thinking:     r.Thinking,
		Temperature:  r.Temperature,
		WallClockMin: r.WallClockMin,
		MaxParallel:  r.MaxParallel,
		AskBudget:    r.AskBudget,
		Builtin:      r.Builtin,
		Enabled:      r.Enabled,
	}
	if s := trimJSON(r.Tools); s != "" {
		if err := json.Unmarshal([]byte(s), &spec.Tools); err != nil {
			return spec, fmt.Errorf("bot %s: decode tools: %w", r.ID, err)
		}
	}
	if s := trimJSON(r.Skills); s != "" {
		if err := json.Unmarshal([]byte(s), &spec.Skills); err != nil {
			return spec, fmt.Errorf("bot %s: decode skills: %w", r.ID, err)
		}
	}
	return spec, nil
}

// botSpecToRow 规格 → store 行。
func botSpecToRow(s bot.BotSpec) store.BotRow {
	toolsJSON, _ := json.Marshal(nonNil(s.Tools))
	skillsJSON, _ := json.Marshal(nonNil(s.Skills))
	return store.BotRow{
		ID:           s.ID,
		Owner:        s.Owner,
		Name:         s.Name,
		Avatar:       s.Avatar,
		Persona:      s.Persona,
		Duties:       s.Duties,
		Description:  s.Description,
		Tools:        string(toolsJSON),
		ModelID:      s.ModelID,
		Skills:       string(skillsJSON),
		Thinking:     s.Thinking,
		Temperature:  s.Temperature,
		WallClockMin: s.WallClockMin,
		MaxParallel:  s.EffectiveMaxParallel(),
		AskBudget:    s.EffectiveAskBudget(),
		Builtin:      s.Builtin,
		Enabled:      s.Enabled,
	}
}

func trimJSON(s string) string {
	if len(s) == 0 {
		return ""
	}
	return s
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// buildBotRoster 建名册 + 播种 8 个内置 Bot。
//
// 播种失败**不阻断启动**：Bot 名册缺失只影响派工，不影响已有会话与页面。
// 但会明确告警——把它当"可降级"而非"可忽略"。
func buildBotRoster(ctx context.Context, pgStore *store.PostgresStore, roleReg *role.Registry, catalog bot.ToolCatalog, owner string, modelFactory ...*model.ModelFactory) (bot.Roster, *botStoreAdapter, error) {
	if pgStore == nil {
		return nil, nil, fmt.Errorf("bot roster: pg store is nil")
	}
	adapter := &botStoreAdapter{db: pgStore.DB()}

	// 旧格式的自定义岗位行先把职责从 custom_post 搬进 duties（幂等），再播种补缺。
	// 放在 Seed 之前：否则这些行在 FillBotGaps 眼里仍是「没有职责」，可能被种子逻辑绕过。
	if n, err := store.BackfillLegacyCustomPosts(ctx, adapter.db); err != nil {
		log.Printf("[bootstrap] [WARN] 旧格式 Bot 职责回填失败（这些 Bot 仍缺职责，派工会被拒）: %v", err)
	} else if n > 0 {
		log.Printf("[bootstrap] bot seed: %d 个旧格式 Bot 已回填职责", n)
	}

	res, err := bot.Seed(ctx, adapter, owner)
	if err != nil {
		return nil, nil, fmt.Errorf("bot roster: seed: %w", err)
	}
	if len(res.Inserted) > 0 {
		log.Printf("[bootstrap] bot seed: 新建 %d 个内置 Bot（已有 %d）",
			len(res.Inserted), len(res.Existing))
	}
	for botID, fields := range res.Backfilled {
		log.Printf("[bootstrap] bot seed: %s 补上空字段 %v", botID, fields)
	}

	roster := bot.NewRoster(owner, adapter)
	if err := roster.Reload(ctx); err != nil {
		return nil, nil, fmt.Errorf("bot roster: reload: %w", err)
	}
	// 注册 bot:<id> 运行时角色。**必须在 Reload 之后**：名册这时才完整。
	if err := registerBotRoles(roster, roleReg, catalog, modelFactory...); err != nil {
		// 注册失败不阻断启动：单个 Bot 的岗位配置有问题不该让整个后端起不来。
		// 但要点名是哪些 Bot——否则派工失败时只能看到"角色不存在"这种间接症状。
		log.Printf("[bootstrap] [WARN] Bot 运行时角色注册不完整（这些 Bot 派工会失败）: %v", err)
	}
	return roster, adapter, nil
}

// registerBotRoles 把名册里每个 Bot 合成为运行时角色并注册。
//
// 这是 Executor 派工能成立的前提：派发用的目标角色 ID 是 bot:<BotID>
// （bot.BotSpec.RuntimeRoleID），注册表里没有这个 ID 时 DispatchBoundTask
// 会在权限门上报「角色不存在」。
//
// 逐个注册而不是全体失败：一个 Bot 的工具面引用了不存在的工具，
// 不该让它连累其他 Bot 派不了工。聚合错误一起告警。
func registerBotRoles(roster bot.Roster, roleReg *role.Registry, catalog bot.ToolCatalog, modelFactory ...*model.ModelFactory) error {
	var mf *model.ModelFactory
	if len(modelFactory) > 0 {
		mf = modelFactory[0]
	}
	if roleReg == nil {
		return fmt.Errorf("role registry is nil")
	}
	if roster == nil {
		return fmt.Errorf("bot roster is nil")
	}
	var errs []string
	// 复制来源恒为 domain（「domain 复制做实事」）。它是 CanCall 规则 3 的硬前置，
	// 且 Bot 的模型在没指定时继承它的配置。
	base := roleReg.Get(bot.BaseRoleID)
	if base == nil {
		return fmt.Errorf("基础角色 %q 不存在（Bot 是它的副本，缺了就没有来源）", bot.BaseRoleID)
	}
	for _, spec := range roster.List() {
		def, err := spec.RoleFor(base, catalog)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", spec.ID, err))
			continue
		}
		// 已注册过就替换（Bot 规格可能已变：模型/工具/职责）；否则注册。
		if roleReg.Get(def.ID) != nil {
			if err := roleReg.Replace(def); err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", spec.ID, err))
				continue
			}
		} else if err := roleReg.Register(def); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", spec.ID, err))
			continue
		}
		// Bot 的 model_id 是合成角色的 ModelConfig.ModelRef。不登记到 ModelFactory
		// 的 dynamicConfigs，工厂会按动态角色回退 domain 模型——Bot 页切换模型
		// 看着成功、派工仍用旧模型（2026-12-19 实测的"改了不生效"根因）。
		if mf != nil {
			mf.RegisterDynamicModelConfig(def.ID, def.ModelConfig)
			mf.RegisterBotModelProfile(def.ID, model.BotProfile{
				BotID: spec.ID, Name: spec.Name, Duties: spec.Duties,
				Auto: spec.ModelID == "" || spec.ModelID == bot.ModelAuto,
			})
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%d 个失败: %s", len(errs), strings.Join(errs, "; "))
	}
	return nil
}

// botToolCatalog 把工具注册表适配成 bot.ToolCatalog。
//
// 用接口而不是直接吃 *tool.Registry：bootstrap 本来就依赖 domain/tool，
// 但适配成窄接口后，测试里给一个假注册表就能测，不必拉起整条工具链。
type botToolCatalog struct {
	reg interface {
		Has(name string) bool
		ToolNames() []string
	}
}

// HasTool 实现 bot.ToolCatalog。
func (c *botToolCatalog) HasTool(name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	// 插件工具（形如 ui_preview__browser_navigate）由插件桥异步注册/热插拔：可能晚于名册角色注册，
	// 也可能临时停用重连。只要符合「插件id__工具名」格式即视为合法目录项，
	// 真正的可见性天花板由运行期 pluginVisibility + MountForScope 把关（角色仍看不到未授权插件）。
	if i := strings.Index(name, "__"); i > 0 && i < len(name)-2 {
		return true
	}
	if c == nil || c.reg == nil {
		return false
	}
	return c.reg.Has(name)
}

// Names 实现 server.BotHandler 需要的目录枚举（bot 包不关心顺序）。
func (c *botToolCatalog) Names() []string {
	if c == nil || c.reg == nil {
		return []string{}
	}
	names := c.reg.ToolNames()
	if names == nil {
		return []string{}
	}
	return names
}
