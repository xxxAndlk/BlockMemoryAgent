package bot

// roster.go Bot 名册：内存索引 + 热重载。
//
// 为什么要有内存索引：Router 每一轮都要回答"这件事派给谁"，那是高频读；
// 而 Bot 配置改动是低频写。用一个读写锁保护的 map 挡住数据库，避免每轮 LLM 调用
// 都打一次 PG。Reload 是全量替换（配置量级是几十行，不值得做增量）。

import (
	"context"
	"sort"
	"strings"
	"sync"
)

// Store Bot 持久化接口。由 store 层实现，本包只依赖抽象。
type Store interface {
	List(ctx context.Context, owner string) ([]BotSpec, error)
}

// Roster 内存索引。
type Roster interface {
	// Get 按 ID 取。第二个返回值 false 表示不存在或未启用。
	Get(botID string) (*BotSpec, bool)
	// List 返回全部（含未启用），按内置优先 + 名称排序。
	List() []BotSpec
	// Enabled 只返回启用的。
	Enabled() []BotSpec
	// Reload 从 Store 重新装载。并发安全，可被 API 触发热重载。
	Reload(ctx context.Context) error
	// Put 把单个 Bot 写进索引（新增/编辑后即时生效，不必等全量 Reload）。
	Put(spec BotSpec)
	// Remove 从索引移除（归档后）。内置 Bot 的移除由调用方保证不发生。
	Remove(botID string)
}

// memoryRoster Roster 的默认实现。
type memoryRoster struct {
	mu    sync.RWMutex
	owner string
	store Store
	byID  map[string]BotSpec
}

// NewRoster 创建名册。owner 为空表示单用户部署（默认 owner）。
// store 可为 nil——此时只能靠 Put 填充，便于测试与纯内存场景。
func NewRoster(owner string, st Store) Roster {
	return &memoryRoster{
		owner: owner,
		store: st,
		byID:  make(map[string]BotSpec),
	}
}

// Get 实现 Roster。
func (r *memoryRoster) Get(botID string) (*BotSpec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	spec, ok := r.byID[botID]
	if !ok || !spec.Enabled {
		return nil, false
	}
	cp := spec
	if spec.CustomPost != nil {
		post := *spec.CustomPost
		post.Tools = append([]string(nil), spec.CustomPost.Tools...)
		cp.CustomPost = &post
	}
	cp.Tools = append([]string(nil), spec.Tools...)
	cp.Skills = append([]string(nil), spec.Skills...)
	return &cp, true
}

// List 实现 Roster。
func (r *memoryRoster) List() []BotSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]BotSpec, 0, len(r.byID))
	for _, spec := range r.byID {
		out = append(out, spec)
	}
	sortBots(out)
	return out
}

// Enabled 实现 Roster。
func (r *memoryRoster) Enabled() []BotSpec {
	all := r.List()
	out := make([]BotSpec, 0, len(all))
	for _, spec := range all {
		if spec.Enabled {
			out = append(out, spec)
		}
	}
	return out
}

// Reload 实现 Roster。全量替换：先装载成功再换，避免半途失败把名册清空。
func (r *memoryRoster) Reload(ctx context.Context) error {
	if r.store == nil {
		return nil
	}
	specs, err := r.store.List(ctx, r.owner)
	if err != nil {
		return err
	}
	next := make(map[string]BotSpec, len(specs))
	for _, spec := range specs {
		if strings.TrimSpace(spec.ID) == "" {
			continue
		}
		next[spec.ID] = spec
	}
	r.mu.Lock()
	r.byID = next
	r.mu.Unlock()
	return nil
}

// Put 实现 Roster。
func (r *memoryRoster) Put(spec BotSpec) {
	if strings.TrimSpace(spec.ID) == "" {
		return
	}
	r.mu.Lock()
	r.byID[spec.ID] = spec
	r.mu.Unlock()
}

// Remove 实现 Roster。
func (r *memoryRoster) Remove(botID string) {
	r.mu.Lock()
	delete(r.byID, botID)
	r.mu.Unlock()
}

// sortBots 内置优先，再按名称；名称相同按 ID 保证稳定。
func sortBots(specs []BotSpec) {
	sort.SliceStable(specs, func(i, j int) bool {
		if specs[i].Builtin != specs[j].Builtin {
			return specs[i].Builtin
		}
		if specs[i].Name != specs[j].Name {
			return specs[i].Name < specs[j].Name
		}
		return specs[i].ID < specs[j].ID
	})
}
