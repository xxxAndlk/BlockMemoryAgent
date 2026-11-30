package types

// ModelEntry 模型注册表条目：config/models.json `models[]` 中的一套 LLM 连接参数
// （model/api_key/base_url/provider）。设计意图：连接参数与角色解耦——roles.yaml 角色
// 以 model_ref 引用条目，换 key/换端点只改本文件，免重启热更新（mtime 检查）；
// TUI /model 与 Web 选择器的新增模型也落盘到这里。
// 行为参数 temperature/thinking 属角色（roles.yaml），思考强度覆盖存 role_bindings[].thinking；
// MaxOutputTokens 属模型能力元数据（非角色行为），角色侧 max_tokens 显式配置时优先。
type ModelEntry struct {
	// ID 唯一标识，model_ref 与 role_bindings 以此引用。
	ID string `json:"id"`
	// Name 人类可读名称（展示用），空则回退 ID。
	Name string `json:"name,omitempty"`
	// Provider 模型供应方（openai-chat / openai-responses / anthropic / ollama 等）。
	Provider string `json:"provider"`
	// Model 具体模型名，支持 ${ENV} 引用（加载期展开）。
	Model string `json:"model"`
	// APIKey 调用密钥，支持 ${ENV} 引用；允许为空（切换到该条目时拒绝并提示）。
	APIKey string `json:"api_key,omitempty"`
	// BaseURL 自定义端点，支持 ${ENV} 引用。
	BaseURL string `json:"base_url,omitempty"`
	// ContextWindow 该模型声明的上下文窗口 token 数（0=未声明，跟随端点/角色默认）。
	// 这是模型能力元数据，用于界面展示与后续预算规划，不会擅自改变上游真实上限。
	ContextWindow int `json:"context_window,omitempty"`
	// MaxOutputTokens 该模型单次响应最大输出 token 数（0=不设，走 provider 默认）。
	// 角色 model_config.max_tokens 显式配置时优先于本字段；anthropic 协议必填场景由
	// 本字段兜底（providers 缺省回退 4096）。
	MaxOutputTokens int `json:"max_output_tokens,omitempty"`
	// Description 能力/成本描述（人类可读），供 MetaAgent 选模型与 TUI/Web 展示。
	Description string `json:"description,omitempty"`
	// SelectableRoles 切换选用允许的角色白名单（set_role_model / set_agent_model /
	// TUI / Web 选择器按目标角色过滤）。空/缺省 = 全员可用；非空 = 仅列内角色可切换
	// 选用（如 k3 仅 ["meta"]），其余角色不可经切换通道使用；绑定（role_bindings /
	// model_ref）不受限，仍可指向本条目。
	SelectableRoles []string `json:"selectable_roles,omitempty"`
	// ThinkingLevels 该模型可选的思考档位白名单（off/low/medium/high 子集，保持声明
	// 顺序）：参考 DeepSeek Harness 的 per-model 档位自定义——不同模型支持的思考档
	// 不同（有的只有 off/high），界面切换思考强度时按本字段过滤可选项。
	// 空/缺省 = 默认四档（ThinkingOptions 回落 DefaultThinkingLevels）。
	ThinkingLevels []string `json:"thinking_levels,omitempty"`
}

// DefaultThinkingLevels 缺省思考档位（取值与 domain/tool/thinking.go 枚举一致，
// types 不反向依赖 domain 故在此重复声明）：条目未声明 thinking_levels 时的回落。
var DefaultThinkingLevels = []string{"off", "low", "medium", "high"}

// ValidThinkingLevel 报告档位值是否合法（domain/tool/thinking.go 同口径）。
func ValidThinkingLevel(t string) bool {
	switch t {
	case "off", "low", "medium", "high":
		return true
	}
	return false
}

// ThinkingOptions 返回该模型可选择的思考档位：声明了 thinking_levels 用声明值
// （过滤非法档位，保持声明顺序），未声明或声明全非法时回落默认四档。
func (e ModelEntry) ThinkingOptions() []string {
	if len(e.ThinkingLevels) == 0 {
		return DefaultThinkingLevels
	}
	out := make([]string, 0, len(e.ThinkingLevels))
	for _, t := range e.ThinkingLevels {
		if ValidThinkingLevel(t) {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return DefaultThinkingLevels
	}
	return out
}

// DisplayName 展示名：Name 为空回退 ID。
func (e ModelEntry) DisplayName() string {
	if e.Name != "" {
		return e.Name
	}
	return e.ID
}

// SwitchableFor 报告条目对目标角色可否被切换选用（SelectableRoles 空 = 全员可用）。
func (e ModelEntry) SwitchableFor(roleID string) bool {
	if len(e.SelectableRoles) == 0 {
		return true
	}
	for _, r := range e.SelectableRoles {
		if r == roleID {
			return true
		}
	}
	return false
}
