package model

// smart_routing.go Bot 智能选模型 + 故障自动切换备选模型（2026-12-26）。
//
// 目标语义：
//  1. Bot 未显式指定模型（auto）时，按岗位性质（负责人/规划、开发/代码、美术/视觉、轻量整理）
//     对模型注册表条目做适配打分，挑「最适合且健康」的条目作为主模型；平局回落 domain 默认。
//  2. 无论是显式绑定还是智能选用的主模型不可用（401/403 凭证吊销、订阅失效、429 限流、超时/5xx），
//     自动切入备选链：先用手工配置的 fallback，动态 Bot 角色未配足时自动用注册表其它健康条目补足。
//  3. 故障条目进入冷却（凭证失效 10 分钟、限流 1 分钟、网络/5xx 30 秒），冷却期间主模型档直接跳过，
//     不再每次 LLM 调用都拿坏 Key 重试白烧 30 秒；冷却到期后半开试探一次，恢复即自动切回。
//  4. 记录每个角色最近一次实际命中的模型条目与实际模型名，供前端在 Bot 名字后展示「当前模型」。

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/blockmemory/agent/backend/pkg/types"
)

// BotProfile 用于智能选用模型的 Bot 岗位画像。
type BotProfile struct {
	BotID  string
	Name   string
	Duties string
	Auto   bool // true = 未单独绑定模型（跟随/智能选用），false = 用户显式绑定了 model_id
}

type entryHealthState struct {
	FailCount    int       `json:"fail_count"`
	CooldownTill time.Time `json:"cooldown_till"`
	LastError    string    `json:"last_error,omitempty"`
	LastStatus   string    `json:"status"` // healthy / cooldown
}

// BotRuntimeModel 供前端展示的 Bot 当前生效模型视图。
type BotRuntimeModel struct {
	ModelID       string `json:"model_id"`       // 当前生效条目 ID（空=内联配置）
	ModelName     string `json:"model_name"`     // 底层模型名（如 deepseek-v4.1-flash）
	ModelLabel    string `json:"model_label"`    // 展示名（条目 Name 或 Model）
	SelectedLabel string `json:"selected_label"` // 计划/首选条目展示名
	FallbackUsed  bool   `json:"fallback_used"`  // 是否因故障降级到了备胎
	InCooldown    bool   `json:"in_cooldown"`    // 首选条目是否处于冷却
	Mode          string `json:"mode"`           // auto（智能选用）/ custom（指定）/ inherited（跟随默认）
	LastError     string `json:"last_error,omitempty"`
}

type modelSmartState struct {
	mu     sync.RWMutex
	health map[string]entryHealthState
	// rolePreferred[roleID] 该角色解析时的首选条目 ID（用于统计降级/展示首选）
	rolePreferred map[string]string
	// roleActive[roleID] 最近一次 LLM 成功返回的条目 ID
	roleActive map[string]string
	profiles   map[string]BotProfile // key: roleID（如 bot_xxx）
}

func (f *ModelFactory) smart() *modelSmartState {
	f.smartOnce.Do(func() {
		f.sm = &modelSmartState{
			health:        make(map[string]entryHealthState),
			rolePreferred: make(map[string]string),
			roleActive:    make(map[string]string),
			profiles:      make(map[string]BotProfile),
		}
	})
	return f.sm
}

// RegisterBotModelProfile 注册 Bot 岗位的模型选用画像（bootstrap 注册 Bot 角色时调用）。
func (f *ModelFactory) RegisterBotModelProfile(roleID string, p BotProfile) {
	st := f.smart()
	st.mu.Lock()
	st.profiles[roleID] = p
	st.mu.Unlock()
}

// UnregisterBotModelProfile 注销岗位画像。
func (f *ModelFactory) UnregisterBotModelProfile(roleID string) {
	st := f.smart()
	st.mu.Lock()
	delete(st.profiles, roleID)
	st.mu.Unlock()
}

// cooldownDurationForError 按错误性质决定冷却时长：0 表示不该冷却（如 ctx 取消）。
func cooldownDurationForError(errText string) time.Duration {
	low := strings.ToLower(errText)
	switch {
	case strings.Contains(low, "context canceled") || strings.Contains(low, "context deadline exceeded") && !strings.Contains(low, "api"):
		return 0
	case strings.Contains(low, "forbidden_api_key"), strings.Contains(low, "api key revoked"),
		strings.Contains(low, "invalid_api_key"), strings.Contains(low, "invalid subscription"),
		strings.Contains(low, "invalidsubscription"), strings.Contains(low, "unauthorized"), strings.Contains(low, " 401"):
		return 10 * time.Minute
	case strings.Contains(low, "403"), strings.Contains(low, "401"), strings.Contains(low, "no access right"):
		return 5 * time.Minute
	case strings.Contains(low, "429"), strings.Contains(low, "rate limit"), strings.Contains(low, "quota"):
		return 60 * time.Second
	case strings.Contains(low, "model not found"), strings.Contains(low, "does not exist"):
		return 10 * time.Minute
	default:
		return 30 * time.Second
	}
}

func (f *ModelFactory) noteEntryFailure(entryID string, err error) {
	if entryID == "" || err == nil {
		return
	}
	d := cooldownDurationForError(err.Error())
	if d <= 0 {
		return
	}
	st := f.smart()
	st.mu.Lock()
	h := st.health[entryID]
	h.FailCount++
	h.CooldownTill = time.Now().Add(d)
	h.LastError = err.Error()
	if len(h.LastError) > 200 {
		h.LastError = h.LastError[:200]
	}
	h.LastStatus = "cooldown"
	st.health[entryID] = h
	st.mu.Unlock()
}

func (f *ModelFactory) noteEntrySuccess(entryID string) {
	if entryID == "" {
		return
	}
	st := f.smart()
	st.mu.Lock()
	h := st.health[entryID]
	h.FailCount = 0
	h.CooldownTill = time.Time{}
	h.LastError = ""
	h.LastStatus = "healthy"
	st.health[entryID] = h
	st.mu.Unlock()
}

func (f *ModelFactory) inCooldown(entryID string) bool {
	if entryID == "" {
		return false
	}
	st := f.smart()
	st.mu.RLock()
	h, ok := st.health[entryID]
	st.mu.RUnlock()
	return ok && time.Now().Before(h.CooldownTill)
}

// entryCoolDownInfo 返回条目冷却状态摘要（只读拷贝，供展示）。
func (f *ModelFactory) entryCoolDownInfo(entryID string) (bool, string) {
	st := f.smart()
	st.mu.RLock()
	defer st.mu.RUnlock()
	h, ok := st.health[entryID]
	if !ok {
		return false, ""
	}
	return time.Now().Before(h.CooldownTill), h.LastError
}

// entryLabelOf 条目友好展示名（Name 优先，其次 Model，再 ID）。
func entryLabelOf(e types.ModelEntry) string {
	if strings.TrimSpace(e.Name) != "" {
		return e.Name
	}
	if strings.TrimSpace(e.Model) != "" {
		return e.Model
	}
	return e.ID
}

// entryConnectionSignature 判断两个条目是否实际上是同一连接（同 base_url+model+key）。
func entryConnectionSignature(e types.ModelEntry) string {
	return e.BaseURL + "|" + e.Model + "|" + e.APIKey
}

// scoreEntryForProfile 按岗位画像给模型条目打分（分高更适合）。仅用于 auto 模式排序。
func scoreEntryForProfile(p BotProfile, e types.ModelEntry) int {
	blob := strings.ToLower(p.Name + " " + p.Duties)
	mblob := strings.ToLower(e.ID + " " + e.Name + " " + e.Model + " " + e.Description)
	score := 0

	// 共性基础分：上下文窗口大优先、有明确输出上限优先
	if e.ContextWindow >= 100000 {
		score += 6
	} else if e.ContextWindow >= 32000 {
		score += 3
	}
	// 深度推理/旗舰加分（非 lite/mini）
	isLite := strings.Contains(mblob, "lite") || strings.Contains(mblob, "mini")
	isFlagship := strings.Contains(mblob, "pro") || strings.Contains(mblob, "plus") || strings.Contains(mblob, "opus") || strings.Contains(mblob, "sonnet") || strings.Contains(mblob, "gpt-4o") || strings.Contains(mblob, "glm-4.6") || strings.Contains(mblob, "k2") || strings.Contains(mblob, "k3")
	if isFlagship {
		score += 8
	}
	if isLite {
		score -= 4
	}

	switch {
	case containsAny(blob, "负责人", "lead", "项目经理", "主管", "规划", "架构"):
		// 需要强推理、长上下文、协调能力：优先 K3 / 推理规划向模型
		if strings.Contains(mblob, "k3") || strings.Contains(mblob, "推理") || strings.Contains(mblob, "规划") {
			score += 40
		}
		if isFlagship {
			score += 10
		}
		if isLite {
			score -= 20
		}
	case containsAny(blob, "美术", "原画", "图标", "插画") || (strings.Contains(blob, "视觉") && !strings.Contains(blob, "开发")):
		if containsAny(mblob, "gemini", "vision", "视觉", "多模态", "美术") {
			score += 40
		} else if strings.Contains(mblob, "deepseek") {
			score += 16
		}
	case containsAny(blob, "前端开发", "ui", "界面设计", "视觉设计") || (strings.Contains(blob, "前端") && !containsAny(blob, "游戏开发", "游戏与前端")):
		if containsAny(mblob, "gemini", "ui", "前端", "视觉") {
			score += 36
		}
		if strings.Contains(mblob, "auto/") || strings.Contains(mblob, "自动选路") {
			score += 24
		} else if strings.Contains(mblob, "deepseek") {
			score += 20
		}
	case containsAny(blob, "测试", "验收", "质量", "qa", "审查"):
		// 与负责人（Kimi）异构交叉验证，避免同模型盲区；优先 Auto 选路池避开坏节点
		if strings.Contains(mblob, "auto/") || strings.Contains(mblob, "自动选路") {
			score += 36
		} else if strings.Contains(mblob, "deepseek") {
			score += 24
		}
		if strings.Contains(mblob, "code") || strings.Contains(mblob, "编码") {
			score += 8
		}
	default:
		// 通用开发/工程师：代码执行力 + 稳定可用性优先（Auto 选路池 > 纯 deepseek > 其它）
		if strings.Contains(mblob, "auto/") || strings.Contains(mblob, "自动选路") {
			score += 34
		} else if strings.Contains(mblob, "deepseek") {
			score += 26
		} else if containsAny(mblob, "code", "coder", "编码") {
			score += 20
		}
		if containsAny(mblob, "k3", "推理") {
			score -= 10 // 避免所有专家挤同一个推理模型，代码活交给代码模型池
		}
	}
	return score
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// isBotRoleID 判断是否合成 Bot 角色（如 bot_xxx）。
func isBotRoleID(roleID string) bool {
	return strings.HasPrefix(roleID, "bot:") || strings.HasPrefix(roleID, "bot_")
}

// entryIDForRolePrimary 找出角色当前主模型对应的注册表条目 ID（无对应条目返回空串）。
func (f *ModelFactory) entryIDForRolePrimary(roleID string) string {
	if b, ok := f.bindingFor(roleID); ok && b.ModelID != "" {
		return b.ModelID
	}
	cfg := f.resolveBaseConfig(roleID)
	if cfg.ModelRef != "" {
		if _, ok := f.entryByID(cfg.ModelRef); ok {
			return cfg.ModelRef
		}
	}
	// 默认角色（如 domain/meta）按其 ModelRef 或绑定；auto Bot 由 smartPrimaryEntryForRole 决定。
	return ""
}

// smartPrimaryEntryForRole 为「auto」模式的 Bot 角色挑选最合适的健康条目（找不到返回空=走默认继承）。
func (f *ModelFactory) smartPrimaryEntryForRole(roleID string) (types.ModelEntry, bool) {
	st := f.smart()
	st.mu.RLock()
	p, ok := st.profiles[roleID]
	st.mu.RUnlock()
	if !ok || !p.Auto || f.registry == nil {
		return types.ModelEntry{}, false
	}
	entries := f.registry.Models()
	if len(entries) <= 1 {
		if len(entries) == 1 {
			return entries[0], true
		}
		return types.ModelEntry{}, false
	}
	type scored struct {
		e types.ModelEntry
		s int
	}
	arr := make([]scored, 0, len(entries))
	for _, e := range entries {
		if f.inCooldown(e.ID) {
			continue
		}
		arr = append(arr, scored{e: e, s: scoreEntryForProfile(p, e)})
	}
	if len(arr) == 0 {
		return types.ModelEntry{}, false
	}
	sort.SliceStable(arr, func(i, j int) bool { return arr[i].s > arr[j].s })

	// 找到默认继承模型（domain/meta 绑定），如果最高分条目与默认模型是同一个连接（同一实际模型），
	// 直接沿用默认继承，避免无意义地换 entry_id；否则用评分最高的那条最适合岗位的条目。
	var domainEntry *types.ModelEntry
	if b, ok := f.bindingFor("domain"); ok {
		if e, found := f.entryByID(b.ModelID); found {
			domainEntry = &e
		}
	}
	best := arr[0].e
	// 仅当岗位画像没有体现出明确区分（所有人最高分都平局）时才随 domain 默认；
	// 若第一名明显胜出（高于 domain 条目的适配分），直接采用岗位最适配的条目。
	domainScore := -100000
	if domainEntry != nil {
		domainScore = scoreEntryForProfile(p, *domainEntry)
	}
	if best.ID == (types.ModelEntry{}).ID {
		return best, false
	}
	if domainEntry != nil && domainScore >= scoreEntryForProfile(p, best) {
		return *domainEntry, true
	}
	return best, true
}

// autoFallbackIDs 为角色自动补足备胎条目 ID（排好序、排除主条目、去重同连接重复项、跳过冷却中的条目）。
func (f *ModelFactory) autoFallbackIDs(roleID, primaryEntryID string, explicit []string) []string {
	f.checkRegistryReload()
	if f.registry == nil {
		return nil
	}
	p, hasProfile := f.profileOf(roleID)
	entries := f.registry.Models()
	// 先排显式配置的 fallback，再排按岗位适配度补足的其它条目
	seen := make(map[string]bool)
	var out []string
	var primarySig string
	if e, ok := f.entryByID(primaryEntryID); ok {
		primarySig = entryConnectionSignature(e)
	}
	addID := func(id string) {
		if id == "" || seen[id] || id == primaryEntryID {
			return
		}
		if f.inCooldown(id) {
			return
		}
		e, ok := f.entryByID(id)
		if !ok || e.APIKey == "" {
			return
		}
		// 允许同连接不同 entry_id 作为备胎吗？若底层 model/base_url 完全相同，换同连接条目救不了凭证错误。
		if primarySig != "" && entryConnectionSignature(e) == primarySig && len(entries) > 1 {
			// 除非显式配置且只有一个条目，否则跳过同连接的无效备胎
			seenExplicit := false
			for _, ex := range explicit {
				if ex == id {
					seenExplicit = true
					break
				}
			}
			if !seenExplicit {
				return
			}
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, id := range explicit {
		addID(id)
	}
	// 自动补足：最多 4 个有效备胎
	if len(out) < 4 {
		type scored struct {
			e types.ModelEntry
			s int
		}
		rest := make([]scored, 0, len(entries))
		for _, e := range entries {
			if seen[e.ID] || e.ID == primaryEntryID {
				continue
			}
			s := 0
			if hasProfile {
				s = scoreEntryForProfile(p, e)
			}
			// 不同供应商/不同底层模型的优先（异构容错）
			if primarySig != "" && entryConnectionSignature(e) != primarySig {
				s += 10
			}
			rest = append(rest, scored{e: e, s: s})
		}
		sort.SliceStable(rest, func(i, j int) bool { return rest[i].s > rest[j].s })
		for _, r := range rest {
			addID(r.e.ID)
			if len(out) >= 4 {
				break
			}
		}
	}
	return out
}

func (f *ModelFactory) profileOf(roleID string) (BotProfile, bool) {
	st := f.smart()
	st.mu.RLock()
	defer st.mu.RUnlock()
	p, ok := st.profiles[roleID]
	return p, ok
}

// effectivePrimaryEntryIDForRole 计算角色真正解析出的主条目 ID（auto Bot 走智能推荐，其余走原绑定）。
func (f *ModelFactory) effectivePrimaryEntryIDForRole(roleID string) string {
	if e, ok := f.smartPrimaryEntryForRole(roleID); ok {
		return e.ID
	}
	return f.entryIDForRolePrimary(roleID)
}

// BotRuntimeModels 批量返回 Bot 名册的运行时模型视图（key = botID）。
func (f *ModelFactory) BotRuntimeModels(botIDs []string, specs map[string]BotProfile) map[string]BotRuntimeModel {
	out := make(map[string]BotRuntimeModel, len(botIDs))
	if f.registry == nil {
		return out
	}
	domainDef := f.entryIDForRolePrimary("domain")
	for _, bid := range botIDs {
		p := specs[bid]
		roleID := "bot:" + bid
		mode := "inherited"
		if p.Auto {
			mode = "auto"
		} else if p.BotID != "" {
			mode = "custom"
		}
		primaryID := f.effectivePrimaryEntryIDForRole(roleID)
		if primaryID == "" {
			primaryID = domainDef
		}
		st := f.smart()
		st.mu.RLock()
		activeID := st.roleActive[roleID]
		st.mu.RUnlock()

		defLabel := "自动（智能选用）"
		if mode == "custom" {
			if e, ok := f.entryByID(primaryID); ok {
				defLabel = entryLabelOf(e)
			}
		} else if mode == "inherited" {
			defLabel = "跟随路由默认"
		}
		inCD, lastErr := f.entryCoolDownInfo(primaryID)
		rm := BotRuntimeModel{
			SelectedLabel: defLabel,
			InCooldown:    inCD,
			Mode:          mode,
			LastError:     lastErr,
		}
		showID := primaryID
		if activeID != "" && activeID != primaryID {
			if _, ok := f.entryByID(activeID); ok {
				showID = activeID
				rm.FallbackUsed = true
			}
		}
		if e, ok := f.entryByID(showID); ok {
			rm.ModelID = e.ID
			rm.ModelName = e.Model
			rm.ModelLabel = entryLabelOf(e)
		} else {
			// 回落 resolveConfig 的模型名
			if cfg, err := f.resolveConfig(roleID); err == nil {
				rm.ModelName = cfg.Model
				rm.ModelLabel = cfg.Model
			}
		}
		out[bid] = rm
	}
	return out
}
