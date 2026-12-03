package bot

// seed.go 预置 Bot 播种与存量行补齐。
//
// 纪律：只补缺不覆盖。用户改过名字/头像/职责/工具之后，重启不得被种子冲回默认值——
// 这是「用户配置优先」的硬约定（同 config/plugins.yaml 的处理）。所以：
//   - 行不存在才插入；
//   - 行已存在时只补**空字段**（FillBotGaps）：2026-12-02 之前播种的内置行只有
//     role_id，没有职责/工具/模型——那几列当时还不存在。补齐之后它们才是能干活的 Bot。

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
	// FillBotGaps 只补空字段：职责、工具面、模型、思考强度、温度、时限。
	// 任何一项在库里已有非空值就不动。返回本次补了哪些字段（空切片表示无需补）。
	FillBotGaps(ctx context.Context, fill BotSpec) ([]string, error)
}

// SeedResult 播种结果，用于启动日志。
type SeedResult struct {
	Inserted   []string            // 本次新建的 Bot ID
	Existing   []string            // 已存在而跳过插入的 Bot ID
	Backfilled map[string][]string // 已存在的行里，本次补齐了空字段的 Bot → 字段名
}

// Seed 把 8 个预置 Bot 补进名册，并给旧格式的存量行补齐空字段。
func Seed(ctx context.Context, st SeedStore, owner string) (SeedResult, error) {
	var res SeedResult
	if st == nil {
		return res, fmt.Errorf("bot seed: store is nil")
	}
	for _, spec := range BuiltinSpecs() {
		spec.Owner = owner
		exists, err := st.BotExists(ctx, spec.ID)
		if err != nil {
			return res, fmt.Errorf("bot seed: check %s: %w", spec.ID, err)
		}
		if !exists {
			inserted, err := st.InsertBotIfAbsent(ctx, spec)
			if err != nil {
				return res, fmt.Errorf("bot seed: insert %s: %w", spec.ID, err)
			}
			if inserted {
				res.Inserted = append(res.Inserted, spec.ID)
			} else {
				res.Existing = append(res.Existing, spec.ID)
			}
			continue
		}
		res.Existing = append(res.Existing, spec.ID)
		// 已存在：只补空字段（用户改过的不动）。
		filled, err := st.FillBotGaps(ctx, spec)
		if err != nil {
			return res, fmt.Errorf("bot seed: backfill %s: %w", spec.ID, err)
		}
		if len(filled) > 0 {
			if res.Backfilled == nil {
				res.Backfilled = map[string][]string{}
			}
			res.Backfilled[spec.ID] = filled
		}
	}
	return res, nil
}
