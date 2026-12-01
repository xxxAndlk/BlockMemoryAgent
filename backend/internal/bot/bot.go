// Package bot 定义 Bot 名册与岗位合成（SuperAgent 与 Bot 模式重构，Phase 1）。
//
// 定位：中立层。只依赖 pkg/* 与同层 store/logger，**不得** import
// internal/agent、internal/domain/*、internal/server、internal/bootstrap
//（依赖方向见 docs/superpowers/plans/dependency-rules.md）。
//
// 本包不做执行、不碰工单状态机——那些属于 internal/superagent。这里只回答两件事：
//   1. 有哪些 Bot（Roster/Store）；
//   2. 某个 Bot 应当以什么角色身份执行（RoleFor 合成 types.RoleDefinition）。
package bot

import (
	"fmt"
	"strings"
)

// CustomPost 自定义岗位：职责说明 + 从 catalog 挑选的工具面。
type CustomPost struct {
	Title  string   `json:"title"`  // 岗位名，如「杂事助手」
	Prompt string   `json:"prompt"` // 职责说明，注入系统提示词
	Tools  []string `json:"tools"`  // 从 catalog 挑选的工具名
}

// BotSpec Bot 的完整定义（对应 bots 表一行）。
type BotSpec struct {
	ID          string       `json:"id"`          // bot_<随机>，稳定不变
	Owner       string       `json:"owner"`       // 归属用户（多租户预留）
	Name        string       `json:"name"`        // 展示名，用户可改
	Avatar      string       `json:"avatar"`      // 头像标识（内置图标名或上传路径）
	Persona     string       `json:"persona"`     // 人设，拼进系统提示词
	Description string       `json:"description"` // 一句话说明，Router 据此决定派给谁
	RoleID      string       `json:"role_id"`     // 内置岗位的角色 ID；空 = 用 CustomPost
	CustomPost  *CustomPost  `json:"custom_post,omitempty"`
	Tools       []string     `json:"tools"` // 仅自定义岗位生效；内置岗位取角色白名单
	ModelID     string       `json:"model_id"`
	Skills      []string     `json:"skills"`
	MaxParallel int          `json:"max_parallel"`
	AskBudget   int          `json:"ask_budget"`
	Builtin     bool         `json:"builtin"`
	Enabled     bool         `json:"enabled"`
}

// IsCustomPost 是否使用自定义岗位（role_id 为空）。
func (s BotSpec) IsCustomPost() bool { return strings.TrimSpace(s.RoleID) == "" }

// Validate 校验规格自身一致性。不做目录校验（那需要工具注册表，属于装配期）。
func (s BotSpec) Validate() error {
	if strings.TrimSpace(s.ID) == "" {
		return fmt.Errorf("bot: id is required")
	}
	if strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("bot %s: name is required", s.ID)
	}
	if s.IsCustomPost() {
		if s.CustomPost == nil {
			return fmt.Errorf("bot %s: custom_post is required when role_id is empty", s.ID)
		}
		if strings.TrimSpace(s.CustomPost.Title) == "" {
			return fmt.Errorf("bot %s: custom_post.title is required", s.ID)
		}
		if len(s.CustomPost.Tools) == 0 {
			return fmt.Errorf("bot %s: custom_post.tools must not be empty", s.ID)
		}
	}
	if s.MaxParallel < 0 {
		return fmt.Errorf("bot %s: max_parallel must be >= 0", s.ID)
	}
	if s.AskBudget < 0 {
		return fmt.Errorf("bot %s: ask_budget must be >= 0", s.ID)
	}
	return nil
}

// EffectiveMaxParallel 并发上限，未设置时为 1（同 Bot 多工单默认串行，D11）。
func (s BotSpec) EffectiveMaxParallel() int {
	if s.MaxParallel <= 0 {
		return 1
	}
	return s.MaxParallel
}

// EffectiveAskBudget 单工单提问预算，未设置时为 3。
func (s BotSpec) EffectiveAskBudget() int {
	if s.AskBudget <= 0 {
		return 3
	}
	return s.AskBudget
}

// RuntimeRoleID 合成角色的注册 ID。加 bot: 前缀避免与固定角色/动态角色撞名。
func (s BotSpec) RuntimeRoleID() string {
	return "bot:" + s.ID
}
