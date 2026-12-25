package superagent

// router.go Router：轻量、不干活的入口。
//
// Router 的职责只有一个：把大群顶层的用户消息**变成工单**（或转给已有工单）。
// 它自己不动手执行——没有执行工具（WriteFile/RunCommand 等），工具面只有
// 工单与消息类。这条边界不靠提示词自觉，靠两重硬约束：
//   1. role.Registry 里注册的工具白名单（role_tool_gate 默认开启，白名单外直接拦）；
//   2. 本包 RouterTools 的静态断言测试（改工具面会红）。
//
// 为什么不交给模型判断"该不该自己干"：基线数据显示单次调用上下文 4.5–8.8 万
// token、峰值 20.5 万，而"1+1 等于几"花了 2.6 万。每一次让 Router 多调一个工具、
// 多读一个文件，都是在固定开销上再加一层。工具面收窄是**成本控制**，不是洁癖。

import (
	"fmt"
	"strings"

	"github.com/blockmemory/agent/backend/pkg/prompts"
)

// RouterRoleID Router 的角色 ID。
//
// 用专名而非复用 meta：Router 是"不干活的入口"，meta 是"能编排也会干活"，
// 两者的工具面与成本profile 完全不同。共用 ID 会让白名单互相污染。
const RouterRoleID = "bot_router"

// RouterTools Router 的工具白名单（16 个，S4，2026-12-06）。
//
// 分六组，全部是"工单 / 名册 / 协作 / 回话"类，**没有一个能执行**：
//   - 开单：create_ticket / split_ticket / update_ticket
//   - 派工：assign_ticket / reroll_ticket
//   - 造人：create_worker（S1：在专用区建 Worker + 目录）
//   - 协作：create_group（S4：多个 Worker 一起干时才建群）
//   - 问答：ask_user / answer_ticket / forward_ticket / close_ticket
//   - 查询与回话：list_tickets / get_ticket / list_bots / send_message / report_to_user
//
// 刻意不含：WriteFile/EditFile/ReadFile/RunCommand/HTTPGet/浏览器/生图生视频。
//
// 三个"为什么算不干活"的：
//   - create_worker 建的是**名册行与空目录**，不写业务文件、不起进程；
//   - create_group 建的是**协作房间**，不改任何人的工具面；
//   - report_to_user 只是往会话里**说一句话**（+ 一个跳转目标），不产出任何东西。
//
// 真正干活的是被造出来的 Worker（它有独立的工具面与工单账本）。
var RouterTools = []string{
	"create_ticket",
	"split_ticket",
	"update_ticket",
	"assign_ticket",
	"reroll_ticket",
	"ask_user",
	"answer_ticket",
	"forward_ticket",
	"close_ticket",
	"create_worker",
	"create_group",
	"report_to_user",
	"list_tickets",
	"get_ticket",
	"list_bots",
	"send_message",
	// 纯净循环工具（仅在纯净循环会话生效；普通会话由工具自身硬门拒绝）：
	// review_ticket（路由验收裁决）/ retire_worker（清理 Bot）/ finish_loop（结束循环）。
	"review_ticket",
	"retire_worker",
	"finish_loop",
	// 项目群自治：建群入口、群沟通与升级仲裁（普通路由会话只在需要时用）。
	"setup_project_group", "group_speak", "group_history", "escalate_to_router", "resolve_question", "project_finish",
}

// RouterToolSet 便于 O(1) 判断。
var RouterToolSet = func() map[string]bool {
	m := make(map[string]bool, len(RouterTools))
	for _, t := range RouterTools {
		m[t] = true
	}
	return m
}()

// IsRouterTool 是否属于 Router 工具面。
func IsRouterTool(name string) bool { return RouterToolSet[name] }

// Router 的角色定义**不在这里** —— 它在 config/roles.yaml 的 fixed_roles 里
// （id: bot_router，type: fixed，can_be_called: false，tools: 12 个工单/消息类工具）。
//
// 这里曾经有一个 RouterDefinition() 返回合成定义（type: dynamic），但**没有任何
// 生产调用方**：bootstrap 走的是 LoadRoleConfig → role.Registry，读的就是 yaml。
// 保留它只会制造一个与真实配置并存的复制品，而且类型已经和 yaml 漂移了
// （代码 dynamic / 配置 fixed）——有人照着它改逻辑就会得到与运行时不同的结论。
// 现在两份清单的一致性由 router_yaml_test.go 对拍守护。
//
// RouterRoleID 仍然是本包唯一的权威常量，bootstrap 与 yaml 都以它为准。

// RouterPrompt 返回 Router 的系统提示词。
//
// **单一来源在 pkg/prompts.BotRouter**：roles.yaml 的角色必须能在 pkg/prompts
// 登记到常量（启动期 fail-fast 校验），提示词文本不进 YAML。这里只做转发，
// 避免同一段话在两处维护后漂移。
func RouterPrompt() string { return prompts.BotRouter }

// RouteDecision Router 的判定结果（供 core/outbox 消费）。
type RouteDecision struct {
	// Kind 决定动作：create / assign_existing / clarify / reply_only
	Kind RouteDecisionKind
	// Tickets 要创建的工单（Kind=create 或 split 时）。
	Tickets []TicketDraft
	// TicketID 目标工单（Kind=assign_existing 时）。
	TicketID string
	// BotID 派给谁。
	BotID string
	// Question 要问用户的问题（Kind=clarify 时）。
	Question string
	// Reply 直接回给用户的文本（Kind=reply_only 时）。
	Reply string
}

// RouteDecisionKind Router 可做出的四类决定。
type RouteDecisionKind string

const (
	// DecisionCreate 新建工单并派工。
	DecisionCreate RouteDecisionKind = "create"
	// DecisionAssignExisting 把消息转给某个已有工单（透传，不新建）。
	DecisionAssignExisting RouteDecisionKind = "assign_existing"
	// DecisionClarify 先问清楚再拆。
	DecisionClarify RouteDecisionKind = "clarify"
	// DecisionReplyOnly 只需要回一句话，不涉及工单。
	DecisionReplyOnly RouteDecisionKind = "reply_only"
)

// TicketDraft Router 要创建的工单草稿（尚未落库，缺 ID/状态）。
type TicketDraft struct {
	Title      string
	Goal       string
	Acceptance string
	BotID      string
	WorkDir    string
	ProjectKey string
}

// Validate 草稿自洽校验。
func (d TicketDraft) Validate() error {
	if strings.TrimSpace(d.Title) == "" {
		return fmt.Errorf("ticket draft: title is required")
	}
	if strings.TrimSpace(d.Goal) == "" {
		return fmt.Errorf("ticket draft: goal is required")
	}
	if strings.TrimSpace(d.BotID) == "" {
		return fmt.Errorf("ticket draft: bot_id is required（一张工单必须落到一个 Bot）")
	}
	return nil
}

// Validate 判定结果自洽校验。
//
// 只校验"结构自洽"，不校验业务合理性（那需要查 Bot 名册与工单表，属调用方）。
func (d RouteDecision) Validate() error {
	switch d.Kind {
	case DecisionCreate:
		if len(d.Tickets) == 0 {
			return fmt.Errorf("route decision: create 需要至少一张工单草稿")
		}
		for i, t := range d.Tickets {
			if err := t.Validate(); err != nil {
				return fmt.Errorf("route decision: 第 %d 张草稿: %w", i+1, err)
			}
		}
	case DecisionAssignExisting:
		if strings.TrimSpace(d.TicketID) == "" {
			return fmt.Errorf("route decision: assign_existing 需要 ticket_id")
		}
	case DecisionClarify:
		if strings.TrimSpace(d.Question) == "" {
			return fmt.Errorf("route decision: clarify 需要 question")
		}
	case DecisionReplyOnly:
		if strings.TrimSpace(d.Reply) == "" {
			return fmt.Errorf("route decision: reply_only 需要 reply 文本")
		}
	default:
		return fmt.Errorf("route decision: 未知 kind %q", d.Kind)
	}
	return nil
}
