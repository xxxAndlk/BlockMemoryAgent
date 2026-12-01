package bot

// seed.go 内置 Bot 播种。
//
// 纪律：只补缺不覆盖。用户改过名字/头像/人设之后，重启不得被种子冲回默认值——
// 这是"用户配置优先"的硬约定（同 config/plugins.yaml 的处理）。因此判定是
// "行不存在才插入"，而不是 upsert。

import (
	"context"
	"fmt"
)

// SeedStore 播种所需的最小存储接口（由 store 层实现）。
type SeedStore interface {
	// BotExists 行是否存在（含已归档——归档过的内置 Bot 不复活，尊重用户删除意图）。
	BotExists(ctx context.Context, botID string) (bool, error)
	// InsertBotIfAbsent 仅当不存在时插入。返回实际插入与否。
	InsertBotIfAbsent(ctx context.Context, spec BotSpec) (bool, error)
}

// SeedResult 播种结果，用于启动日志。
type SeedResult struct {
	Inserted []string // 本次新建的 Bot ID
	Existing []string // 已存在而跳过的 Bot ID
}

// Seed 把 8 个内置 Bot 补进名册。
//
// roleIDs 是配置里实际存在的角色 ID 集合；传 nil 表示不校验（测试/纯内存场景）。
// 校验的意义：roles.yaml 与内置 Bot 定义漂移时（比如有人改了角色 ID），
// 启动期就报错，而不是等 Router 派工到一半才发现"这个人不存在"。
func Seed(ctx context.Context, st SeedStore, owner string, roleIDs func(string) bool) (SeedResult, error) {
	var res SeedResult
	if st == nil {
		return res, fmt.Errorf("bot seed: store is nil")
	}
	for _, spec := range BuiltinSpecs() {
		if roleIDs != nil && !roleIDs(spec.RoleID) {
			return res, fmt.Errorf("bot seed: builtin bot %s references unknown role %q "+
				"(check config/roles.yaml fixed_roles)", spec.ID, spec.RoleID)
		}
		spec.Owner = owner
		exists, err := st.BotExists(ctx, spec.ID)
		if err != nil {
			return res, fmt.Errorf("bot seed: check %s: %w", spec.ID, err)
		}
		if exists {
			res.Existing = append(res.Existing, spec.ID)
			continue
		}
		inserted, err := st.InsertBotIfAbsent(ctx, spec)
		if err != nil {
			return res, fmt.Errorf("bot seed: insert %s: %w", spec.ID, err)
		}
		if inserted {
			res.Inserted = append(res.Inserted, spec.ID)
		} else {
			res.Existing = append(res.Existing, spec.ID)
		}
	}
	return res, nil
}
