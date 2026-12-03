// superagent_wire.go SuperAgent（Bot 模式）在 bootstrap 里的装配点。
//
// **为什么单独一个文件**：主 bootstrap.go 已经很重（2000+ 行），工单工具的接线
// 有它自己的决策（依赖注入顺序、Bot 名录适配、派发触发时机），混进主流程会
// 让后来者难以分辨"哪些是既有装配、哪些是 Bot 模式新增"。
//
// 依赖方向：bootstrap（适配层）同时 import superagent 与 domain/tool，
// 把前者的工具实例注册进后者的 Registry。superagent 自己不认识 tool.Registry，
// tool 也不认识 superagent——单向依赖（superagent → domain/tool），没有环。
package bootstrap

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"

	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/domain/subagent"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/superagent"
	"github.com/blockmemory/agent/backend/internal/team"
)

// superagentWiring SuperAgent 装配产物，供 App 暴露与控制面使用。
type superagentWiring struct {
	Core     *superagent.Core
	Executor *superagent.Executor
	// Tickets 已注册进 Registry 的工单工具（供自检/测试断言工具面）。
	Tickets []tool.Tool
}

// wireSuperAgent 装配 SuperAgent 的工单控制面并把工具注册进 Registry。
//
// 失败**不阻断启动**：与 Bot 名册同口径——工单能力缺失只影响 Bot 模式，
// 不影响既有会话、页面与 AgentTeam 路径。失败时返回 nil 并告警。
//
// **注册顺序有意义**：工具必须在 `role_tool_gate` 生效前注册好，否则 Router
// 第一次调 create_ticket 会撞"工具不存在"；role_tool_gate 是按角色白名单静态
// 校验的，白名单里已有这 12 个名字（roles.yaml），注册晚一步就报未知工具。
func wireSuperAgent(
	pgStore *store.PostgresStore,
	roster bot.Roster,
	disp *subagent.Dispatcher,
	toolRegistry *tool.Registry,
	owner string,
) *superagentWiring {
	if pgStore == nil || toolRegistry == nil {
		return nil
	}
	core := superagent.NewCore(pgStore.DB())
	exec := superagent.NewExecutor(core, disp, roster)

	// B3 完成回调：子 Agent 终态出口把工单推到 pending_acceptance / failed。
	//
	// 接在 dispatcher 而不是 net/http 请求上：Worker 是异步跑的（基线上 M 档
	// 11–15 分钟），HTTP 早返回了，只有内核的终态出口知道"真的干完了"。
	// ctx 用 WithoutCancel——完成常发生在会话取消/超时之后，落库不能被取消带走。
	disp.WithTicketFinisher(func(ctx context.Context, b team.TaskBinding, status, summary, errText string) {
		if err := exec.FinishAttemptByStatus(context.WithoutCancel(ctx), b, status, summary, errText); err != nil {
			log.Printf("[bootstrap] ticket finish failed: ticket=%s attempt=%s status=%s err=%v",
				b.TaskID, b.AttemptID, status, err)
		}
	})

	deps := superagent.NewTicketToolDeps(core, "", nil)
	// Bot 名录适配：list_bots 要能列出可派工的 Bot。
	// **有群 ctx 时只列群成员**（batch B2）：把群外 Bot 列给模型看，等于故意让它在
	// 名单外挑人——挑中了还要被 IsGroupMember 拒一次，白烧一轮。群外名单由群页管理。
	deps.BotList = func(ctx context.Context) ([]store.BotRow, error) {
		if gid := tool.GroupIDFromContext(ctx); gid != "" {
			return listGroupMemberBots(ctx, pgStore.DB(), owner, gid)
		}
		return store.ListBots(ctx, pgStore.DB(), owner)
	}
	deps.BotLookup = func(ctx context.Context, botID string) (store.BotRow, bool, error) {
		b, ok := lookupBotRow(ctx, pgStore.DB(), botID)
		return b, ok, nil
	}
	// 群边界：派工只能派给群成员（群=项目边界）。
	//
	// 取群的方式：ctx（派发时按当前群注入）优先，回退空。空群=不做校验
	//（老路径兼容）——**生产路径上 Router 一定带群**，因为 Router 只在群里跑。
	deps.IsGroupMember = func(ctx context.Context, botID string) (bool, error) {
		gid := tool.GroupIDFromContext(ctx)
		if gid == "" {
			gid = deps.GroupID
		}
		if gid == "" {
			return true, nil // 未挂群：不做边界校验（老路径）
		}
		return store.IsGroupMember(ctx, pgStore.DB(), gid, botID)
	}

	// 派工触发器：assign_ticket 标完 assigned 后必须真把 Worker 拉起来，
	// 否则工单永远停在 assigned（既没跑也没人管）。这里用 Executor.Run，
	// 它自己会补 assigned 审计并异步派发（Run 派完即返回 running，不等结果）。
	deps.Dispatch = func(ctx context.Context, ticketID string) error {
		if exec == nil {
			return fmt.Errorf("executor 未接线")
		}
		_, err := exec.Run(ctx, superagent.RunRequest{TicketID: ticketID})
		return err
	}

	tickets := superagent.TicketTools(deps)
	for _, tl := range tickets {
		toolRegistry.Register(tl)
	}
	log.Printf("[bootstrap] superagent: 注册 %d 个工单工具（core+executor 接线完成）", len(tickets))

	return &superagentWiring{Core: core, Executor: exec, Tickets: tickets}
}

// shouldInjectSupervisor 决定是否把会话顶层交给总管（bot_router）。
//
// 返回 (是否注入, 原因)。原因在**两个方向**都有用：注入时进启动日志说明入口生效，
// 不注入时必须能说清为什么——否则"总管没接管"这种事只能靠猜。
//
// 三道条件缺一不可：
//  1. `agent.bot_mode_enabled`：默认 false。群与 Bot 的界面要到批次 C 才做，无条件
//     接管会让每个新会话都变成总管，用户第一句话就被要求"先建群"，却没地方建。
//  2. superagent 接线成功：总管的工具面只有工单工具，没注册时它连第一张单都开不出来。
//  3. 注册表里有 `bot_router`：缺这个角色（roles.yaml 被改坏/删掉）时注入会让每个
//     会话起不来（resolveGearMetaRole 找不到角色就直接报错）。
func shouldInjectSupervisor(botModeEnabled, superagentWired, routerRoleExists bool) (bool, string) {
	switch {
	case !botModeEnabled:
		return false, "agent.bot_mode_enabled=false（Bot 模式入口未启用，会话仍按档位映射顶层角色）"
	case !superagentWired:
		return false, "superagent 未接线（工单工具不可用，总管无工单可开）"
	case !routerRoleExists:
		return false, "注册表里没有 " + bot.RouterRoleID + "（检查 config/roles.yaml）"
	}
	return true, "会话顶层入口 = " + bot.RouterRoleID
}

// lookupBotRow 按 ID 从 DB 读一条 Bot（含已停用的，供"存在但停用"给出准确报错）。
func lookupBotRow(ctx context.Context, db *sql.DB, botID string) (store.BotRow, bool) {
	if db == nil || strings.TrimSpace(botID) == "" {
		return store.BotRow{}, false
	}
	row, ok, err := store.GetBot(ctx, db, botID)
	if err != nil || !ok || row == nil {
		return store.BotRow{}, false
	}
	return *row, true
}
