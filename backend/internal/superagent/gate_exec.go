package superagent

// gate_exec.go 控制命令执行器（SuperAgent 批次 B5）。
//
// 为什么单独一层：`gate.go` 的 `Route` 是**纯函数**（不读库、不调模型、不改状态），
// 它只负责"这条消息该去哪"；命令真正落地必须碰状态机。把两者混在一起，
// Route 就不再可穷举测试了。
//
// 语义（用户在群里的操作全走这里，不经模型）：
//   - /accept <id>          pending_acceptance → done（人验收；模型不许自己 done）
//   - /return <id> 原因     pending_acceptance → ready（退回返工，attempt_no+1）
//   - /cancel <id>          非终态 → cancelled
//   - /status [id]          只读：列状态（不带 id 时列本群在办的几张）
//   - /stop /pause /resume  尚未接线（对会话的控制属于批次 D/H，这里明确回复"未接线"，
//     而不是假装处理了）
//
// 没有 id 时：`/accept` `/return` `/cancel` 作用在**本群唯一在办工单**上；
// 有多张时列出候选让用户带 id 再来一次——绝不猜（猜错会把别人的活验收了）。

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"unicode"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// CommandResult 一次控制命令的处理结果。
type CommandResult struct {
	// Handled true 表示这条消息是控制命令，**不要**再进模型。
	Handled bool
	// Reply 回给用户的一句话（会被投进群里）。
	Reply string
	// Err 执行失败（Handled 仍为 true：命令已消费，报错给用户看）。
	Err error
}

// ExecuteCommand 执行一条控制命令。非命令返回 Handled=false（调用方继续走模型）。
//
// owner 把可见范围收在本租户；groupID 限定"没带 id 时"的候选集合。
func (g *Gate) ExecuteCommand(ctx context.Context, core *Core, owner, groupID, text string) CommandResult {
	name, arg, ok := ParseCommand(text)
	if !ok {
		return CommandResult{}
	}
	if core == nil || core.db == nil {
		return CommandResult{Handled: true, Reply: "工单服务未就绪，命令未执行", Err: ErrCoreNotReady}
	}
	switch name {
	case "status":
		return g.cmdStatus(ctx, core, owner, groupID, arg)
	case "accept":
		return g.cmdTransition(ctx, core, owner, groupID, arg, name, ticket.StatusDone, "验收通过", "已验收")
	case "return":
		return g.cmdReturn(ctx, core, owner, groupID, arg)
	case "cancel":
		return g.cmdTransition(ctx, core, owner, groupID, arg, name, ticket.StatusCancelled, "取消工单", "已取消")
	default:
		// stop/pause/resume：对**会话**的控制还没接线（批次 D/H）。明确说明，
		// 不要让用户以为命令生效了。
		return CommandResult{Handled: true,
			Reply: fmt.Sprintf("/%s 还没接线（会话控制属于后续批次）；工单操作可用：/accept /return /cancel /status", name)}
	}
}

// cmdTransition 解析目标工单并迁移状态。
func (g *Gate) cmdTransition(ctx context.Context, core *Core, owner, groupID, arg, name string,
	to ticket.Status, note, doneText string) CommandResult {
	ref, extra := splitRefNote(arg)
	id, reply, rerr := resolveTicketRef(ctx, core, owner, groupID, ref)
	if id == "" {
		return CommandResult{Handled: true, Reply: reply, Err: rerr}
	}
	if extra != "" {
		// 用户附带的说明（如「标题太宽」）进审计：退回理由将来是配方演化的输入。
		note = note + "：" + extra
	}
	row, err := core.Transition(ctx, TransitionRequest{
		TicketID: id, To: to, Actor: ticket.ActorHuman, ActorID: "human", Note: note,
	})
	if err != nil {
		return CommandResult{Handled: true,
			Reply: fmt.Sprintf("/%s %s 未执行：%v", name, shortTicketID(id), err), Err: err}
	}
	return CommandResult{Handled: true,
		Reply: fmt.Sprintf("%s：%s（%s，当前 %s）", doneText, ticketTitle(row), shortTicketID(row.ID),
			ticket.Status(row.Status).Label())}
}

// cmdReturn 退回返工 + 自动重派（`pending_acceptance → ready → assigned`）。
//
// 与 cmdTransition 的差别只有一步：退完必须把同一个 Bot 再拉起来。不退而只
// 标 ready 会让工单停在"已退回、没人管"——用户在群里看到的是一条回复，
// 背后什么也没发生（2026-12-04 真跑实证：attempt 2 的 ready 单挂了 120 秒）。
// 重派失败不回滚 ready（ready 是事实），把原因写进回复让用户看到。
func (g *Gate) cmdReturn(ctx context.Context, core *Core, owner, groupID, arg string) CommandResult {
	ref, extra := splitRefNote(arg)
	id, reply, rerr := resolveTicketRef(ctx, core, owner, groupID, ref)
	if id == "" {
		return CommandResult{Handled: true, Reply: reply, Err: rerr}
	}
	note := "退回返工"
	if extra != "" {
		note = note + "：" + extra
	}
	row, err := core.Transition(ctx, TransitionRequest{
		TicketID: id, To: ticket.StatusReady, Actor: ticket.ActorHuman, ActorID: "human", Note: note,
	})
	if err != nil {
		return CommandResult{Handled: true,
			Reply: fmt.Sprintf("/return %s 未执行：%v", shortTicketID(id), err), Err: err}
	}
	head := fmt.Sprintf("已退回返工：%s（%s，第 %d 次尝试）", ticketTitle(row), shortTicketID(row.ID), row.AttemptNo)
	if strings.TrimSpace(row.BotID) == "" || g.Redispatch == nil {
		// 没有接单 Bot / 执行器未接线：只能停在 ready，让用户知道要人工派工。
		return CommandResult{Handled: true, Reply: head + "；没有接单 Bot，工单停在待派发状态"}
	}
	if derr := g.Redispatch(ctx, row.ID, note); derr != nil {
		return CommandResult{Handled: true,
			Reply: fmt.Sprintf("%s；重新派发失败：%v（工单停在待派发，可用 /status 查看）", head, derr), Err: derr}
	}
	return CommandResult{Handled: true, Reply: head + "，已重新派给 " + row.BotID + " 继续做"}
}

// cmdStatus 只读状态查询。
func (g *Gate) cmdStatus(ctx context.Context, core *Core, owner, groupID, arg string) CommandResult {
	if strings.TrimSpace(arg) != "" {
		id, reply, rerr := resolveTicketRef(ctx, core, owner, groupID, arg)
		if id == "" {
			return CommandResult{Handled: true, Reply: reply, Err: rerr}
		}
		row, err := core.Get(ctx, id)
		if err != nil {
			return CommandResult{Handled: true, Reply: "读工单失败：" + err.Error(), Err: err}
		}
		return CommandResult{Handled: true, Reply: describeTicket(row)}
	}
	rows, err := core.List(ctx, store.ListTicketsFilter{
		Owner: owner, GroupID: groupID, Limit: 20,
		Statuses: []string{
			string(ticket.StatusBacklog), string(ticket.StatusReady), string(ticket.StatusAssigned),
			string(ticket.StatusRunning), string(ticket.StatusDiscussing), string(ticket.StatusWaitingHuman),
			string(ticket.StatusAwaitingRouter), string(ticket.StatusPendingAcceptance), string(ticket.StatusFailed),
		},
	})
	if err != nil {
		return CommandResult{Handled: true, Reply: "读工单失败：" + err.Error(), Err: err}
	}
	if len(rows) == 0 {
		return CommandResult{Handled: true, Reply: "本群没有在办工单。"}
	}
	var b strings.Builder
	b.WriteString("本群工单：")
	for i, r := range rows {
		if i >= 10 {
			b.WriteString(fmt.Sprintf("\n…共 %d 张（要看全部请到工单页）", len(rows)))
			break
		}
		b.WriteString(fmt.Sprintf("\n· %s %s — %s", shortTicketID(r.ID),
			ticket.Status(r.Status).Label(), ticketTitle(&r)))
	}
	return CommandResult{Handled: true, Reply: b.String()}
}

// resolveTicketRef 把命令参数解析成真实工单 id。
//
// 接受：完整 id、短 id（`tk_xxxx` 前缀）、工单标题片段。不带参数时，本群只有
// 一张"待人处理"的单就直接用它，否则列出候选（**不猜**）。
func resolveTicketRef(ctx context.Context, core *Core, owner, groupID, arg string) (string, string, error) {
	arg = strings.TrimSpace(strings.TrimPrefix(arg, "#"))
	if arg != "" {
		// 1. 直接命中（完整 id）
		if row, err := core.Get(ctx, arg); err == nil && row != nil {
			return row.ID, "", nil
		}
		// 2. 短 id / 标题片段：在可见集合里找唯一匹配
		rows, err := core.List(ctx, store.ListTicketsFilter{Owner: owner, GroupID: groupID, Limit: 50})
		if err != nil {
			return "", "读工单失败：" + err.Error(), err
		}
		lower := strings.ToLower(arg)
		var hits []string
		for _, r := range rows {
			if strings.HasPrefix(strings.ToLower(r.ID), lower) ||
				strings.Contains(strings.ToLower(r.Title), lower) {
				hits = append(hits, r.ID)
			}
		}
		switch len(hits) {
		case 1:
			return hits[0], "", nil
		case 0:
			msg := fmt.Sprintf("没找到匹配 %q 的工单（可用 /status 看本群工单）", arg)
			return "", msg, fmt.Errorf("%s", msg)
		default:
			sort.Strings(hits)
			msg := fmt.Sprintf("%q 命中 %d 张工单，请用完整 id：%s", arg, len(hits),
				strings.Join(shortenIDs(hits), "、"))
			return "", msg, fmt.Errorf("%s", msg)
		}
	}

	// 3. 没带参数：本群"等人工操作"的单唯一就用它
	rows, err := core.List(ctx, store.ListTicketsFilter{
		Owner: owner, GroupID: groupID, Limit: 20,
		Statuses: []string{string(ticket.StatusPendingAcceptance)},
	})
	if err != nil {
		return "", "读工单失败：" + err.Error(), err
	}
	switch len(rows) {
	case 0:
		return "", "本群没有待验收的工单（如果是别的状态，用 /status 看）", nil
	case 1:
		return rows[0].ID, "", nil
	}
	var ids []string
	for _, r := range rows {
		ids = append(ids, shortTicketID(r.ID))
	}
	msg := fmt.Sprintf("本群有 %d 张待验收工单，请指定：/accept <id>（%s）", len(rows), strings.Join(ids, "、"))
	return "", msg, fmt.Errorf("%s", msg)
}

func shortenIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, shortTicketID(id))
	}
	return out
}

// splitRefNote 把命令参数切成「工单引用」与「附带说明」。
//
// 群里一般写 `/return tk_xxx 标题太宽`：第一个 token 是引用，其余是理由。
// 不支持带空格的标题引用——那会让"引用"和"理由"无法区分（宁可让用户用 id）。
func splitRefNote(arg string) (ref, note string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return "", ""
	}
	if i := strings.IndexFunc(arg, unicode.IsSpace); i >= 0 {
		return strings.TrimSpace(arg[:i]), strings.TrimSpace(arg[i+1:])
	}
	return arg, ""
}

func shortTicketID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) <= 12 {
		return id
	}
	return id[:12] + "…"
}

func ticketTitle(row *store.TicketRow) string {
	if row == nil {
		return ""
	}
	if t := strings.TrimSpace(row.Title); t != "" {
		return t
	}
	return truncate(strings.TrimSpace(row.Goal), 60)
}

func describeTicket(row *store.TicketRow) string {
	if row == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("工单 %s — %s", row.ID, ticketTitle(row)))
	b.WriteString(fmt.Sprintf("\n状态：%s（第 %d 次尝试）", ticket.Status(row.Status).Label(), effectiveAttempt(row.AttemptNo)))
	if row.BotID != "" {
		b.WriteString("\n执行者：" + row.BotID)
	}
	if s := strings.TrimSpace(row.LastError); s != "" {
		b.WriteString("\n最近错误：" + truncate(s, 200))
	}
	if next := ticket.AllowedNext(ticket.Status(row.Status)); len(next) > 0 {
		labels := make([]string, 0, len(next))
		for _, s := range next {
			labels = append(labels, s.Label())
		}
		b.WriteString("\n可到：" + strings.Join(labels, "、"))
	}
	return b.String()
}

func effectiveAttempt(n int) int {
	if n <= 0 {
		return 1
	}
	return n
}

// LogCommand 记录一次命令执行（排查"用户说验收了但没生效"这类问题）。
func LogCommand(groupID, text string, res CommandResult) {
	if !res.Handled {
		return
	}
	status := "ok"
	if res.Err != nil {
		status = "err"
	}
	log.Printf("[superagent] gate command group=%s %s: %s", groupID, strings.TrimSpace(text), status)
}
