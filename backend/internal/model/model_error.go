package model

// model_error.go 模型错误分类与连通性测试结果（2026-12-19 模型配置模块）。
//
// 为什么需要分类：模型不可用时，用户看到的往往是一整段上游 JSON（401/429/
// InvalidSubscription/超时），不知道该改 Key、换模型还是等额度。这里把常见失败
// 归一成稳定的 error_kind，模型配置页据此给出可行动的提示；fallback 事件也带
// 同一个分类，便于回放时判断"降级是不是由订阅/限流引起"。

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ModelTestResult 一次模型条目连通性测试的结果（GET/POST 模型配置页）。
// 失败也返回结果（ok=false + error/error_kind/hint），HTTP 层统一 200，
// 避免前端把"模型不可用"当成接口本身坏了。
type ModelTestResult struct {
	ModelID   string    `json:"model_id"`
	RoleID    string    `json:"role_id,omitempty"`
	Provider  string    `json:"provider,omitempty"`
	Model     string    `json:"model,omitempty"`
	OK        bool      `json:"ok"`
	LatencyMS int64     `json:"latency_ms"`
	Error     string    `json:"error,omitempty"`
	ErrorKind string    `json:"error_kind,omitempty"`
	Hint      string    `json:"hint,omitempty"`
	TestedAt  time.Time `json:"tested_at"`
}

// 稳定错误分类（前端/事件 detail 可依赖这些字符串）。
const (
	ModelErrorAuth         = "auth"          // 401/403/密钥无效
	ModelErrorSubscription = "subscription"  // 订阅/套餐不可用（如 ARK InvalidSubscription）
	ModelErrorModelMissing = "model_missing" // 404/模型不存在
	ModelErrorRateLimit    = "rate_limit"    // 429/额度耗尽/限流
	ModelErrorTimeout      = "timeout"       // 超时
	ModelErrorCanceled     = "canceled"      // 调用方取消
	ModelErrorNetwork      = "network"       // 连接拒绝/DNS/网络不通
	ModelErrorContext      = "context"       // 上下文/输出超限
	ModelErrorConfig       = "config"        // 条目配置不完整（缺 key 等）
	ModelErrorUnknown      = "unknown"
)

// ClassifyModelError 把上游/网络错误归一成稳定分类。
// 只做字符串与 sentinel 判断，不依赖具体 provider 类型；未知错误保持 unknown，
// 不猜测（错误分类错了会让用户改错地方，比不分类更糟）。
func ClassifyModelError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ModelErrorTimeout
	}
	if errors.Is(err, context.Canceled) {
		return ModelErrorCanceled
	}
	s := strings.ToLower(err.Error())
	switch {
	// 订阅/套餐类：ARK 的 InvalidSubscription 是 400，不归 auth（换 Key 也未必有用）。
	case strings.Contains(s, "invalid subscription"), strings.Contains(s, "invalid_subscription"),
		strings.Contains(s, "agentplan"), strings.Contains(s, "subscription"):
		return ModelErrorSubscription
	case strings.Contains(s, "401"), strings.Contains(s, "403"),
		strings.Contains(s, "unauthorized"), strings.Contains(s, "invalid api key"),
		strings.Contains(s, "incorrect api key"), strings.Contains(s, "permission denied"):
		return ModelErrorAuth
	case strings.Contains(s, "404"), strings.Contains(s, "model not found"),
		strings.Contains(s, "unknown model"), strings.Contains(s, "does not exist"):
		return ModelErrorModelMissing
	case strings.Contains(s, "context length"), strings.Contains(s, "maximum context"),
		strings.Contains(s, "context window"), strings.Contains(s, "too many tokens"):
		return ModelErrorContext
	case strings.Contains(s, "deadline exceeded"), strings.Contains(s, "timeout"),
		strings.Contains(s, "timed out"):
		return ModelErrorTimeout
	case strings.Contains(s, "429"), strings.Contains(s, "rate limit"),
		strings.Contains(s, "too many requests"), strings.Contains(s, "quota"),
		strings.Contains(s, "insufficient balance"), strings.Contains(s, "insufficient_quota"):
		return ModelErrorRateLimit
	case strings.Contains(s, "connection refused"), strings.Contains(s, "no such host"),
		strings.Contains(s, "dial tcp"), strings.Contains(s, "connect:"),
		strings.Contains(s, "connection reset"), strings.Contains(s, "broken pipe"),
		strings.Contains(s, "network is unreachable"), strings.Contains(s, "eof"):
		return ModelErrorNetwork
	default:
		return ModelErrorUnknown
	}
}

// ModelErrorHint 面向用户的可行动建议（模型配置页与降级事件共用）。
func ModelErrorHint(kind string) string {
	switch kind {
	case ModelErrorAuth:
		return "API Key 无效或无权限：检查模型条目里的密钥，或换一个有权限的 Key。"
	case ModelErrorSubscription:
		return "账号订阅/套餐不可用：这把 Key 没有当前端点的使用权，换 Key 或换服务商。"
	case ModelErrorModelMissing:
		return "模型 ID 不存在或端点不支持：核对模型 ID 与 Base URL 是否匹配。"
	case ModelErrorRateLimit:
		return "触发限流或额度耗尽：稍后再试，或给角色配置一个备胎模型。"
	case ModelErrorTimeout:
		return "连接超时：检查 Base URL / 网络 / 代理；推理模型可适当降低思考档。"
	case ModelErrorCanceled:
		return "调用已取消（不是模型故障）。"
	case ModelErrorNetwork:
		return "无法连接上游：检查 Base URL、网络和代理设置。"
	case ModelErrorContext:
		return "上下文或输出超限：换长上下文模型，或减少输入/输出上限。"
	case ModelErrorConfig:
		return "模型条目配置不完整：补全 API Key / Base URL / 模型 ID。"
	default:
		return "未识别的模型错误：展开错误详情，或测试其他模型确认服务是否正常。"
	}
}
