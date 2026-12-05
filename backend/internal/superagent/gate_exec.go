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
//   - /discuss /resume      讨论模式开关（D3）：discussing ↔ running。讨论中 Worker
//     只能调只读/协作工具（tool.Registry 的硬门），说继续立刻恢复。
//   - /stop /pause          尚未接线（对会话的控制属于批次 H，这里明确回复"未接线"，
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
	case "discuss":
		return g.cmdDiscuss(ctx, core, owner, groupID, arg, true)
	case "resume":
		return g.cmdDiscuss(ctx, core, owner, groupID, arg, false)
	case "stop":
		// 常驻任务的显式停止（S6，2026-12-06）：running → stopped。
		//
		// **不设超时自动停**：常驻任务的语义是"一直在跑"，自动停会让"监听微信群"
		// 在没人注意时悄悄死掉，而用户以为它还在。停止必须是人的动作。
		//
		// 与 /cancel 的区别：cancel 是"这件事不做了"，stop 是"先停一下，之后
		// 可以再起"（stopped → running 有迁移边，cancel 是终态）。
		return g.cmdTransitionStatusSet(ctx, core, owner, groupID, arg, name,
			ticket.StatusStopped, []ticket.Status{ticket.StatusRunning}, "停止常驻任务", "已停止")
	default:
		// pause：对**会话**的控制还没接线（批次 H）。明确说明，不要让用户
		// 以为命令生效了。
		return CommandResult{Handled: true,
			Reply: fmt.Sprintf("/%s 还没接线（会话级暂停属于后续批次）；工单操作可用："+
				"/accept /return /cancel /discuss /resume /stop /status", name)}
	}
}

// cmdTransitionStatusSet 与 cmdTransition 相同，但"不带参数时"的候选状态集可指定。
//
// /stop 只认 running（S6）：一张待验收的单不该被"停止"，那是 /accept 或 /return 的事。
// 与 D3 的 /discuss /resume 同一规则——命令不猜目标，也只在它说得通的集合里找。
func (g *Gate) cmdTransitionStatusSet(ctx context.Context, core *Core, owner, groupID, arg, name string,
	to ticket.Status, fallback []ticket.Status, note, doneText string) CommandResult {
	ref, extra := splitRefNote(arg)
	id, reply, rerr := resolveTicketRefIn(ctx, core, owner, groupID, ref, fallback)
	if id == "" {
		return CommandResult{Handled: true, Reply: reply, Err: rerr}
	}
	if extra != "" {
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

// cmdDiscuss 讨论模式开关（D3）：`/discuss` 进讨论、`/resume` 恢复执行。
//
// 为什么这个开关必须落状态机：讨论中禁止写文件是**硬门**（tool.Registry 查这张单
// 的状态），只在提示词里说"先别动手"挡不住长循环里的写操作。状态一变，Worker
// 下一次工具调用就被拒；说「继续」立刻放行。
//
// 同时给 Worker 投一句话（同一通道：运行中邮箱注入，终态复活）：它要知道
// "现在是讨论、别动手"和"讨论结束、可以继续"，否则模型只能靠下一轮的系统提示猜。
func (g *Gate) cmdDiscuss(ctx context.Context, core *Core, owner, groupID, arg string, entering bool) CommandResult {
	name := "resume"
	to, note := ticket.StatusRunning, "用户说继续，恢复执行"
	hint := "已结束讨论：Worker 恢复执行，可以继续写文件与跑命令"
	if entering {
		name, to, note = "discuss", ticket.StatusDiscussing, "用户要求先讨论（只回应，别动手）"
		hint = "已进入讨论模式：Worker 只会回应你的问题，不写文件、不跑命令；说 /resume 恢复执行"
	}
	fallback := []ticket.Status{ticket.StatusRunning}
	if !entering {
		fallback = []ticket.Status{ticket.StatusDiscussing}
	}
	// `/discuss 先别改文件，跟我说说打算怎么做`：这句**整句都是说明**，不是"第一 token
	// 是工单引用"。所以先试着把第一 token 当引用；解析不出来就把整句当说明，作用在
	// 唯一候选的那张单上（真跑实证：按 /return 的"引用+理由"切法会提示"没找到匹配的
	// 工单"，而用户其实只是想对正在跑的那张说句话）。
	ref, extra := splitRefNote(arg)
	id, reply, rerr := resolveTicketRefIn(ctx, core, owner, groupID, ref, fallback)
	if id == "" && arg != "" {
		if sole := soleTicketIn(ctx, core, owner, groupID, fallback); sole != "" {
			id, extra = sole, strings.TrimSpace(arg)
		}
	}
	if id == "" {
		return CommandResult{Handled: true, Reply: reply, Err: rerr}
	}
	if extra != "" {
		note = note + "：" + extra
	}
	row, err := core.Transition(ctx, TransitionRequest{
		TicketID: id, To: to, Actor: ticket.ActorHuman, ActorID: "human", Note: note,
	})
	if err != nil {
		return CommandResult{Handled: true,
			Reply: fmt.Sprintf("/%s %s 未执行：%v", name, shortTicketID(id), err), Err: err}
	}
	out := fmt.Sprintf("%s：%s（%s，当前 %s）", hint, ticketTitle(row), shortTicketID(row.ID),
		ticket.Status(row.Status).Label())
	if g.NotifyWorker != nil {
		msg := "【讨论模式】用户要求先讨论：只回答问题，不要写文件、不要执行命令，等用户说继续。"
		if !entering {
			msg = "【讨论结束】用户说继续：恢复正常执行，可以写文件与跑命令。"
		}
		if extra != "" {
			msg += "用户补充：" + extra
		}
		if nerr := g.NotifyWorker(ctx, row.ID, msg); nerr != nil {
			// 投递失败不撤销状态（状态是事实），把原因说清楚让用户知道 Worker 没收到。
			out += "；但通知 Worker 失败：" + nerr.Error()
		}
	}
	return CommandResult{Handled: true, Reply: out}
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
	return resolveTicketRefIn(ctx, core, owner, groupID, arg, []ticket.Status{ticket.StatusPendingAcceptance})
}

// resolveTicketRefIn 与 resolveTicketRef 相同，但可指定"不带参数时"的候选状态集。
//
// `/discuss` `/resume` 的操作对象是**正在跑**的单，不是待验收的单——沿用同一个
// 候选集会让人在群里说 `/discuss` 得到"本群没有待验收的工单"（真跑很容易踩）。
func resolveTicketRefIn(ctx context.Context, core *Core, owner, groupID, arg string, fallback []ticket.Status) (string, string, error) {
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
	statuses := make([]string, 0, len(fallback))
	for _, st := range fallback {
		statuses = append(statuses, string(st))
	}
	rows, err := core.List(ctx, store.ListTicketsFilter{
		Owner: owner, GroupID: groupID, Limit: 20, Statuses: statuses,
	})
	if err != nil {
		return "", "读工单失败：" + err.Error(), err
	}
	switch len(rows) {
	case 0:
		return "", "本群没有符合条件的工单（" + joinStatusLabels(fallback) + "）；用 /status 看看现在有哪些", nil
	case 1:
		return rows[0].ID, "", nil
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, shortTicketID(r.ID))
	}
	msg := fmt.Sprintf("本群有 %d 张工单符合条件（%s），请指定：<id>（%s）",
		len(rows), joinStatusLabels(fallback), strings.Join(ids, "、"))
	return "", msg, fmt.Errorf("%s", msg)
}

// soleTicketIn 返回候选状态集里唯一的那张单（空 = 不是唯一，交给调用方提示）。
//
// 与 resolveTicketRefIn 的"不猜"原则不冲突：这里是**向用户的说明**（讨论/继续的
// 补充意见）找归属，不是把操作作用到一张猜出来的单上——没找到唯一候选就不动。
func soleTicketIn(ctx context.Context, core *Core, owner, groupID string, statuses []ticket.Status) string {
	if len(statuses) == 0 {
		return ""
	}
	list := make([]string, 0, len(statuses))
	for _, st := range statuses {
		list = append(list, string(st))
	}
	rows, err := core.List(ctx, store.ListTicketsFilter{
		Owner: owner, GroupID: groupID, Limit: 2, Statuses: list,
	})
	if err != nil || len(rows) != 1 {
		return ""
	}
	return rows[0].ID
}

// joinStatusLabels 把状态集渲染成「运行中/讨论中」（用于候选提示）。
func joinStatusLabels(statuses []ticket.Status) string {
	labels := make([]string, 0, len(statuses))
	for _, st := range statuses {
		labels = append(labels, st.Label())
	}
	return strings.Join(labels, "/")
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
