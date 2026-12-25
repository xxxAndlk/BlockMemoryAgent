// supervisor_context.go 总管入口的每轮尾部上下文（批次 B2）。
//
// 两段：【群成员名册】与【工单索引】。
//
// **为什么走尾部 system 块**（与决策账本同槽位，WithDirectiveBlock）：
// 名册与工单索引随执行进度变化，冻结进首轮 system prompt 会变成"派工那一刻的旧快照"，
// 而进入 message 历史又会被窗口压缩裁掉。与决策账本同构——每轮重新装配、不压缩、
// 不裁剪，这样"现在群里有谁、手上还有几张单"永远是当下的。
//
// **为什么必须确定性装配**：工单标题/成员描述都是模型写的自由文本，长度不可预测。
// 这里按段先占预算、整段放不下就跳过，**绝不截断行**——半截的「给登录接口加限…」
// 会被模型当成一个完整标题派出去（CLAUDE.md 同样禁止出现 "(truncated)" 字样）。
package bootstrap

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

const (
	// supervisorBlockMaxRunes 注入块总预算（rune）。名册与索引都是"每轮固定成本"，
	// 不能像工单正文那样随项目规模膨胀。
	supervisorBlockMaxRunes = 1800
	// supervisorRosterMax 名册最多列几个成员（F3：群里 Bot 超过 10 个后派错率上升，
	// 剩下的用 list_bots 查）。
	supervisorRosterMax = 12
	// supervisorTicketMax 工单索引最多列几张（新建在前）。
	supervisorTicketMax = 10
	// supervisorDescRunes Bot 描述截断长度（description 是"一句话擅长什么"，不是简历）。
	supervisorDescRunes = 60
)

// supervisorContextBlock 渲染总管入口每轮注入的两段（群成员名册 + 工单索引）。
//
// groupID 为空时有两条分支（2026-12-07 修）：
//   - 会话挂了群 → 名册 + 该群工单索引（原行为）；
//   - **会话没群但是路由首页（router_home）→ 只出该 owner 的全部在办工单索引**。
//     路由会话本身不挂群（它把活派给 Worker，群只在多人协作时才建），旧代码在
//     groupID=="" 时一律返回空串，导致路由**从来没拿到过【工单索引】**——它只能靠
//     get_ticket 一轮轮猜工单在什么状态，猜错就 assign_ticket，撞上
//     「pending_acceptance 不能派工」再 reroll 重试，同一个任务空转了 20 多轮
//     （2026-12-07 实测日志：11 次 get_ticket + 3 次 assign 全部 illegal transition）。
//
// 查询失败只告警并跳过该段——上下文缺失不该让会话起不来。
func supervisorContextBlock(ctx context.Context, db *sql.DB, owner, groupID string) string {
	return supervisorContextBlockMode(ctx, db, owner, groupID, false)
}

func supervisorContextBlockMode(ctx context.Context, db *sql.DB, owner, groupID string, freshLoop bool) string {
	groupID = strings.TrimSpace(groupID)
	if db == nil {
		return ""
	}

	roster := renderGroupRoster(ctx, db, owner, groupID)
	index := renderTicketIndexMode(ctx, db, owner, groupID, freshLoop)

	parts := make([]string, 0, 2)
	// 预算按“整段先占、放不下整段跳过”的确定性规则装配（不截断行）：
	// 名册优先（选人是派工的前置），其次是工单索引。
	budget := supervisorBlockMaxRunes
	if roster != "" {
		if n := len([]rune(roster)); n <= budget {
			parts = append(parts, roster)
			budget -= n
		}
	}
	if index != "" {
		if n := len([]rune(index)); n <= budget {
			parts = append(parts, index)
		}
	}
	return strings.Join(parts, "\n\n")
}

// renderGroupRoster 渲染【群成员名册】。
//
// 只列**在群成员**（left_at 为 NULL）：派工只能派成员，把全量 Bot 列给模型看是
// 故意让它在名单外挑人——挑中了还要被拒一次，白烧一轮。工具箱里的 list_bots
// 同样按群过滤（见 wireSuperAgent 的 BotList 闭包）。
func renderGroupRoster(ctx context.Context, db *sql.DB, owner, groupID string) string {
	// 无群的会话（路由首页）没有“群成员”概念：它的可用工人是**整个花名册**，
	// 那个列表由 list_bots 工具提供，不用在这里再占预算。
	if strings.TrimSpace(groupID) == "" {
		return ""
	}
	members, err := store.ListGroupMembers(ctx, db, groupID)
	if err != nil {
		log.Printf("[bootstrap] supervisor roster: group=%s err=%v", groupID, err)
		return ""
	}
	lines := make([]string, 0, len(members))
	for _, m := range members {
		if len(lines) >= supervisorRosterMax {
			break
		}
		b, ok, berr := store.GetBot(ctx, db, m.BotID)
		if berr != nil || !ok || b == nil || !b.Enabled {
			continue
		}
		desc := strings.TrimSpace(b.Description)
		if desc == "" {
			desc = strings.TrimSpace(b.Duties)
		}
		desc = truncateRunesText(desc, supervisorDescRunes)
		line := fmt.Sprintf("- %s（bot_id=%s）：%s", strings.TrimSpace(b.Name), b.ID, desc)
		if desc == "" {
			line = fmt.Sprintf("- %s（bot_id=%s）", strings.TrimSpace(b.Name), b.ID)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "【群成员名册】\n（群内暂无可用 Bot：先请用户把 Bot 拉进群，再派工）"
	}
	head := "【群成员名册】\n只从这份名册里挑人；名册外的 Bot 派不出去（群=项目边界）。"
	return head + "\n" + strings.Join(lines, "\n")
}

// renderTicketIndex 渲染【工单索引】。
//
// 按 group_id 查（不是 session_id）：群比会话长命，会话归档/重建后工单还在，
// 模型每轮看到的必须是"这个群的全部在办工单"，否则重建会话就会忘了手上还有几张单。
func renderTicketIndex(ctx context.Context, db *sql.DB, owner, groupID string) string {
	return renderTicketIndexMode(ctx, db, owner, groupID, false)
}

func renderTicketIndexMode(ctx context.Context, db *sql.DB, owner, groupID string, freshLoop bool) string {
	rows, err := store.ListTickets(ctx, db, store.ListTicketsFilter{
		Owner: owner, GroupID: groupID, Limit: 50,
	})
	if err != nil {
		log.Printf("[bootstrap] supervisor tickets: group=%s err=%v", groupID, err)
		return ""
	}
	// 只留在办与待验收的单：done/cancelled 的历史单会把索引撑满，派工判断用不上。
	showing := make([]store.TicketRow, 0, supervisorTicketMax)
	active := 0
	for _, r := range rows {
		st := ticket.Status(r.Status)
		if st == ticket.StatusDone || st == ticket.StatusCancelled {
			continue
		}
		active++
		if len(showing) >= supervisorTicketMax {
			continue
		}
		showing = append(showing, r)
	}
	if active == 0 {
		if strings.TrimSpace(groupID) == "" {
			return "【工单索引】\n（当前没有在办工单：新需求直接开工单）"
		}
		return "【工单索引】\n（本群暂无在办工单）"
	}
	lines := make([]string, 0, len(showing))
	for _, r := range showing {
		bot := strings.TrimSpace(r.BotID)
		if bot == "" {
			bot = "未派"
		}
		st := ticket.Status(r.Status)
		// 状态后附「下一步」：只给状态名不够——模型看到“待验收”仍会反射式 assign，
		// 撞上 illegal transition 后再 reroll 重试（2026-12-07 实测空转 20 轮）。
		// 把“这个状态该做/不该做什么”直接写在索引行里，比让模型自己推可靠。
		hint := ticketNextStepHint(st)
		if freshLoop {
			switch st {
			case ticket.StatusPendingAcceptance:
				hint = "（纯净循环待验收：原 Bot 已退役，**你用 review_ticket 裁决**，不要等人工 /accept）"
			case ticket.StatusReady, ticket.StatusBacklog:
				hint = "（待派：先 create_worker 造全新 Bot，再 assign_ticket）"
			case ticket.StatusFailed:
				hint = "（失败：reroll_ticket 回 ready 后，派全新 Bot）"
			}
		}
		lines = append(lines, fmt.Sprintf("- %s｜%s｜bot=%s｜id=%s%s",
			st.Label(), truncateRunesText(r.Title, 40), bot, r.ID, hint))
	}
	// 无群（路由首页）：索引范围是全 owner（工单不挂群时 group_id 为空，
	// ListTicketsFilter 里空 GroupID = 不加过滤）；表头也相应改口径。
	head := "【工单索引】\n本群在办工单（状态｜标题｜负责 Bot｜工单号）："
	if strings.TrimSpace(groupID) == "" {
		head = "【工单索引】\n在办工单（状态｜标题｜负责 Bot｜工单号）："
	}
	body := head + "\n" + strings.Join(lines, "\n")
	if active > len(showing) {
		body += fmt.Sprintf("\n（另有 %d 张未列出，用 list_tickets 查看）", active-len(showing))
	}
	return body
}

// ticketNextStepHint 返回状态对应的「下一步该做什么」短提示。
//
// 这些提示**不是**让模型自己决定路线的建议，而是状态机的硬事实：
// 待验收的单只能等用户 /accept 或 /return（或你 reroll），再 assign 一定失败；
// failed 的单要 reroll 回 ready 后重新派工；running 的单不能重派（会双跑烧钱）。
func ticketNextStepHint(st ticket.Status) string {
	switch st {
	case ticket.StatusPendingAcceptance:
		return "（已完成待验收：**不要再 assign**，等用户 /accept 或 /return）"
	case ticket.StatusRunning, ticket.StatusAssigned:
		return "（在跑：**不要重派**，会双跑）"
	case ticket.StatusFailed:
		return "（失败：要重做就先 reroll_ticket 回 ready 再 assign）"
	case ticket.StatusBlocked:
		return "（阻塞：先解决依赖）"
	case ticket.StatusWaitingHuman:
		return "（在等用户回答 Worker 的提问）"
	case ticket.StatusAwaitingRouter:
		return "（Worker 触限等你决定续跑）"
	case ticket.StatusDiscussing:
		return "（讨论中：/resume 才恢复执行）"
	case ticket.StatusStopped:
		return "（常驻任务已停：要恢复就重启它）"
	}
	return ""
}

// listGroupMemberBots 列出群内在用（enabled）的 Bot，供 list_bots 工具按群过滤。
func listGroupMemberBots(ctx context.Context, db *sql.DB, owner, groupID string) ([]store.BotRow, error) {
	members, err := store.ListGroupMembers(ctx, db, groupID)
	if err != nil {
		return nil, err
	}
	out := make([]store.BotRow, 0, len(members))
	for _, m := range members {
		b, ok, berr := store.GetBot(ctx, db, m.BotID)
		if berr != nil {
			return nil, berr
		}
		if !ok || b == nil || !b.Enabled {
			continue
		}
		out = append(out, *b)
	}
	return out, nil
}

// truncateRunesText 按 rune 截断，超长时加省略号（与 superagent 的同名逻辑同口径，不跨包依赖）。
func truncateRunesText(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
