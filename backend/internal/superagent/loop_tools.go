package superagent

// loop_tools.go 纯净循环专用工具：review_ticket / retire_worker / finish_loop。

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

func freshMandateOrEmpty(loopSessionID string) string {
	return freshMandateForPurpose(loopSessionID, "")
}

func freshMandateForPurpose(loopSessionID, purpose string) string {
	if strings.TrimSpace(loopSessionID) == "" {
		return ""
	}
	if strings.TrimSpace(purpose) == "acceptance" {
		return AcceptanceMandate(loopSessionID)
	}
	return FreshLoopMandate(loopSessionID)
}

func shortLoopRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if max <= 0 || len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}

func (d *TicketToolDeps) freshDefaultWorkDir(ctx context.Context, loopSid string) string {
	if loopSid == "" || d == nil || d.FreshLoopDefaultWorkDir == nil {
		return ""
	}
	return strings.TrimSpace(d.FreshLoopDefaultWorkDir(ctx, loopSid))
}

func (d *TicketToolDeps) freshDispatchableRole(ctx context.Context, botID string) (string, bool) {
	if d.BotLookup == nil {
		return botID, false
	}
	row, ok, err := d.BotLookup(ctx, botID)
	if err != nil || !ok || !row.Enabled || row.Archived {
		return "", false
	}
	if d.BotDispatchable != nil {
		if _, ok := d.BotDispatchable(ctx, botID); !ok {
			return "", false
		}
	}
	return botID, true
}

// freshBotAssignable 纯净循环派工硬门：只允许「在役、未退役、且从未承接过本循环其它
// 非取消工单」的 Bot。即使某张旧单还是 assigned/running（迟到状态），也不允许复用。
func (d *TicketToolDeps) freshBotAssignable(ctx context.Context, loopSid, botID string) (string, bool) {
	if _, ok := d.freshDispatchableRole(ctx, botID); !ok {
		return fmt.Sprintf("Bot %s 不在役或已退役（纯净循环禁止复用上一轮 Bot）。请用 create_worker 新建一个全新的 Bot（不传 bot_id）。", botID), false
	}
	rows, err := store.ListTickets(ctx, d.Core.db, store.ListTicketsFilter{
		Owner: d.Owner, SessionID: loopSid, Limit: 200,
	})
	if err != nil {
		return fmt.Sprintf("校验 Bot %s 是否已被使用失败：%v。请新建 Bot 或稍后重试。", botID, err), false
	}
	for _, r := range rows {
		if r.BotID != botID || r.Status == string(ticket.StatusCancelled) {
			continue
		}
		return fmt.Sprintf("Bot %s 已经承接过本轮循环的工单（%s，当前状态 %s）。纯净循环要求一个 Bot 只跑一轮，不能复用。请用 create_worker 新建一个全新 Bot。", botID, r.ID, r.Status), false
	}
	return "", true
}

// --- review_ticket --------------------------------------------------------

type reviewTicketTool struct{ deps *TicketToolDeps }

func (t *reviewTicketTool) Name() string      { return "review_ticket" }
func (t *reviewTicketTool) Aliases() []string { return []string{"accept_ticket"} }

func (t *reviewTicketTool) Description() string {
	return "对「待验收（pending_acceptance）」工单做验收裁决（项目负责人 Lead 或纯净循环路由使用）。" +
		"参数：ticket_id=工单 id；pass=是否通过（true/false）；note=验收结论（通过简述验证依据，不通过写清失败点与下一步修改要求）。" +
		"项目群模式：pass=true → done；pass=false → 工单回 ready 且保留原专家 Bot（复用原 Bot 返工，记住改法）。" +
		"纯净循环模式：pass=false 退回并退役旧 Bot，下次 assign 给全新 Bot。" +
		"非授权角色调用会被拒绝（普通会话仍由用户 /accept 或 /return 验收）。"
}

func (t *reviewTicketTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"ticket_id": {Type: "string", Description: "待验收工单 id（tk_ 开头）"},
			"pass":      {Type: "boolean", Description: "验收是否通过"},
			"note":      {Type: "string", Description: "验收结论或退回原因"},
			"force":     {Type: "boolean", Description: "验收员仍在核验时是否强制立即裁决（默认 false，正常不传）"},
		},
		Required: []string{"ticket_id", "pass"},
	}
}

func (t *reviewTicketTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	loopSid := t.deps.loopSessionOf(ctx)
	pgSession := false
	if t.deps.IsProjectGroupSession != nil {
		if sid := tool.SessionIDFromContext(ctx); sid != "" && t.deps.IsProjectGroupSession(ctx, sid) {
			pgSession = true
		}
	}
	if loopSid == "" && !pgSession {
		// 可能来自 Lead 热驻槽（其 session_id 仍是项目群会话，上面已覆盖）；再查工单归属后做 Lead 鉴权。
		id0 := argString(args, "ticket_id")
		row0, err0 := t.deps.Core.Get(ctx, id0)
		if err0 != nil || !IsProjectGroupTicket(row0) || !t.deps.isLeadCaller(ctx, row0) {
			return rejectResult(t.Name(), "当前不是项目群/纯净循环会话：普通工单的验收由用户执行 /accept 或 /return。")
		}
	}
	id := argString(args, "ticket_id")
	if id == "" {
		return rejectResult(t.Name(), "ticket_id 不能为空")
	}
	row, err := t.deps.Core.Get(ctx, id)
	if err != nil {
		return rejectResult(t.Name(), fmt.Sprintf("工单 %s 不存在: %v", id, err))
	}
	if IsProjectGroupTicket(row) {
		if !t.deps.isLeadCaller(ctx, row) {
			return rejectResult(t.Name(), "只有本项目群的项目负责人（Lead）或路由可以对这张工单做验收裁决")
		}
		return t.execProjectGroupReview(ctx, row, args)
	}
	if FreshLoopSessionOf(row) != loopSid || !IsFreshLoopTicket(row) {
		return rejectResult(t.Name(), "这张工单不属于当前纯净循环会话，拒绝跨会话验收")
	}
	if IsAcceptanceTicket(row) {
		return rejectResult(t.Name(), "这张是独立验收单，交付后系统已自动归档 done，不需要 review_ticket。请直接读它的验收报告回执，对被核验的开发单调 review_ticket 裁决。")
	}
	if ticket.Status(row.Status) != ticket.StatusPendingAcceptance {
		return rejectResult(t.Name(), fmt.Sprintf("工单当前状态是 %s，只有「待验收」（pending_acceptance）能 review_ticket", ticket.Status(row.Status).Label()))
	}
	pass, _ := args["pass"].(bool)
	force, _ := args["force"].(bool)
	if pass && !force && t.deps.hasRunningVerifierForTicket(ctx, id) {
		return rejectResult(t.Name(), "该开发单已有独立验收单正在核验中：请等验收报告回执再做裁决（验收员若有结论会写明通过/缺陷）。若验收单已卡死/失败不用等，可先 close_ticket 关掉验收单，或传 force=true 强制现在裁决。")
	}
	note := strings.TrimSpace(argString(args, "note"))
	if note == "" {
		if pass {
			note = "路由验收通过"
		} else {
			note = "验收未通过，退回重做"
		}
	}

	if strings.TrimSpace(row.BotID) != "" && t.deps.FreshLoopRetire != nil {
		_ = t.deps.FreshLoopRetire(ctx, row.BotID, "review pass="+strconv.FormatBool(pass))
	}

	if pass {
		updated, err := t.deps.Core.Transition(ctx, TransitionRequest{
			TicketID: id, To: ticket.StatusDone, Actor: ticket.ActorRouter,
			ActorID: RouterRoleID, Note: "纯净循环验收通过：" + note,
			Detail: map[string]any{"review_note": note, "pass": true},
		})
		if err != nil {
			return failResult(t.Name(), err)
		}
		return okJSON(t.Name(), map[string]any{
			"ticket_id": updated.ID, "status": string(updated.Status),
			"retired_bot": row.BotID, "pass": true,
			"next": "这张单已验收完成。继续下一张未完成的工单（create_ticket → create_worker → assign_ticket）；全部目标完成就调 finish_loop。",
		})
	}

	updated, err := t.deps.Core.Transition(ctx, TransitionRequest{
		TicketID: id, To: ticket.StatusReady, Actor: ticket.ActorRouter,
		ActorID: RouterRoleID, Note: "纯净循环验收退回：" + note,
		Detail: map[string]any{"review_note": note, "pass": false},
	})
	if err != nil {
		return failResult(t.Name(), err)
	}
	_ = t.deps.Core.UpdateTicketFields(ctx, id, map[string]any{"bot_id": ""})
	newGoal := updated.Goal + "\n\n【上轮验收未通过·需修复】" + note
	_ = t.deps.Core.UpdateTicketFields(ctx, id, map[string]any{"goal": newGoal})
	return okJSON(t.Name(), map[string]any{
		"ticket_id": updated.ID, "status": string(updated.Status),
		"retired_bot": row.BotID, "pass": false,
		"next": "旧 Bot 已彻底退役清空。现在必须 create_worker 新建一个全新的 Bot，再 assign_ticket 到这张 ready 工单（验收意见已写入工单 goal）。",
	})
}

// --- retire_worker --------------------------------------------------------

type retireWorkerTool struct{ deps *TicketToolDeps }

func (t *retireWorkerTool) Name() string      { return "retire_worker" }
func (t *retireWorkerTool) Aliases() []string { return nil }

func (t *retireWorkerTool) Description() string {
	return "立即退役并清空一个纯净循环 Bot（归档名册、注销运行时角色与模型缓存、清空邮箱与记忆）。" +
		"参数：bot_id=要退役的 Bot；reason=退役原因。Bot 交付后系统已自动退役，本工具用于手动清理废弃/卡住的 Bot。"
}

func (t *retireWorkerTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"bot_id": {Type: "string", Description: "Bot id"},
			"reason": {Type: "string", Description: "退役原因"},
		},
		Required: []string{"bot_id"},
	}
}

func (t *retireWorkerTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	if t.deps.loopSessionOf(ctx) == "" {
		return rejectResult(t.Name(), "retire_worker 只在纯净循环会话可用")
	}
	botID := argString(args, "bot_id")
	if botID == "" {
		return rejectResult(t.Name(), "bot_id 不能为空")
	}
	if t.deps.FreshLoopRetire == nil {
		return failResult(t.Name(), fmt.Errorf("退役器未接线"))
	}
	if err := t.deps.FreshLoopRetire(ctx, botID, orDefault(argString(args, "reason"), "router explicit retire")); err != nil {
		return failResult(t.Name(), err)
	}
	return okJSON(t.Name(), map[string]any{"bot_id": botID, "retired": true})
}

// --- finish_loop ----------------------------------------------------------

type finishLoopTool struct{ deps *TicketToolDeps }

func (t *finishLoopTool) Name() string      { return "finish_loop" }
func (t *finishLoopTool) Aliases() []string { return nil }

func (t *finishLoopTool) Description() string {
	return "纯净循环总目标已全部达成时调用，正式结束循环并通知用户。" +
		"参数：summary=最终成果总结（文件位置、已实现功能、验收方式）。调用前必须确认所有目标工单均 done 且产物已验证；调用后循环停止自动推进。"
}

func (t *finishLoopTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"summary": {Type: "string", Description: "最终成果总结"},
		},
		Required: []string{"summary"},
	}
}

func (t *finishLoopTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	loopSid := t.deps.loopSessionOf(ctx)
	if loopSid == "" {
		return rejectResult(t.Name(), "finish_loop 只在纯净循环会话可用")
	}
	summary := strings.TrimSpace(argString(args, "summary"))
	if summary == "" {
		return rejectResult(t.Name(), "summary 不能为空：写清交付了什么、在哪里、怎么运行验收")
	}
	rows, err := store.ListTickets(ctx, t.deps.Core.db, store.ListTicketsFilter{
		Owner: t.deps.Owner, SessionID: loopSid, Limit: 200,
	})
	if err == nil {
		var open []string
		for _, r := range rows {
			if !IsFreshLoopTicket(&r) {
				continue
			}
			st := ticket.Status(r.Status)
			// cancelled 视为明确废弃不再做，允许收尾；failed 不算闭环（可重试或用新单覆盖）。
			if st != ticket.StatusDone && st != ticket.StatusCancelled {
				open = append(open, fmt.Sprintf("%s(%s:%s)", r.ID, st.Label(), shortLoopRunes(r.Title, 24)))
			}
		}
		if len(open) > 0 {
			return rejectResult(t.Name(), "还有未闭环的纯净循环工单："+strings.Join(open, "、")+"。先处理完这些工单（或确认废弃后 close_ticket）再 finish_loop。")
		}
	}
	if t.deps.LoopFinished == nil {
		return failResult(t.Name(), fmt.Errorf("finish_loop 未接线"))
	}
	if err := t.deps.LoopFinished(ctx, loopSid, summary); err != nil {
		return failResult(t.Name(), err)
	}
	return okJSON(t.Name(), map[string]any{"finished": true, "session_id": loopSid})
}

// hasRunningVerifierForTicket 判断某开发单是否有正在执行中的独立验收单。
// 用 goal 文本中的原工单号或最近验收单关联判定：约定 goal 写「核验工单 tk_xxx」，同时兼容简单前缀匹配。
func (d *TicketToolDeps) hasRunningVerifierForTicket(ctx context.Context, ticketID string) bool {
	if d == nil || d.Core == nil || d.Core.db == nil || ticketID == "" {
		return false
	}
	rows, err := store.ListTickets(ctx, d.Core.db, store.ListTicketsFilter{
		Limit: 200,
	})
	if err != nil {
		return false
	}
	for _, r := range rows {
		if !IsFreshLoopTicket(&r) || !IsAcceptanceTicket(&r) {
			continue
		}
		st := ticket.Status(r.Status)
		if st != ticket.StatusRunning && st != ticket.StatusAssigned {
			continue
		}
		if strings.Contains(r.Goal, ticketID) {
			return true
		}
	}
	return false
}

// execProjectGroupReview 项目群 Lead 的验收裁决：通过记 done；退回保留原专家 Bot（复用记忆返工）。
func (t *reviewTicketTool) execProjectGroupReview(ctx context.Context, row *store.TicketRow, args map[string]any) *tool.Result {
	if ticket.Status(row.Status) != ticket.StatusPendingAcceptance {
		return rejectResult(t.Name(), fmt.Sprintf("工单当前状态是 %s，只有「待验收」能 review_ticket", ticket.Status(row.Status).Label()))
	}
	pass, _ := args["pass"].(bool)
	note := strings.TrimSpace(argString(args, "note"))
	if note == "" {
		if pass {
			note = "项目负责人验收通过"
		} else {
			note = "验收未通过，退回返工"
		}
	}
	actorID := actorIDOf(ctx)
	if pass {
		updated, err := t.deps.Core.Transition(ctx, TransitionRequest{
			TicketID: row.ID, To: ticket.StatusDone, Actor: ticket.ActorRouter,
			ActorID: actorID, Note: "项目负责人验收通过：" + note,
			Detail: map[string]any{"review_note": note, "pass": true},
		})
		if err != nil {
			return failResult(t.Name(), err)
		}
		return okJSON(t.Name(), map[string]any{
			"ticket_id": updated.ID, "status": string(updated.Status), "pass": true, "bot_id": row.BotID,
			"next": "这张单已验收完成（专家 Bot 保留，不退役）。请在群里 @ 相关成员继续下一步；全部目标达成后调用 project_finish 宣布项目完成。",
		})
	}
	updated, err := t.deps.Core.Transition(ctx, TransitionRequest{
		TicketID: row.ID, To: ticket.StatusReady, Actor: ticket.ActorRouter,
		ActorID: actorID, Note: "项目负责人验收退回：" + note,
		Detail: map[string]any{"review_note": note, "pass": false},
	})
	if err != nil {
		return failResult(t.Name(), err)
	}
	// 复用型专家：保留 bot_id，不把专家洗掉；goal 附上验收意见供下一轮参考。
	_ = t.deps.Core.UpdateTicketFields(ctx, row.ID, map[string]any{"bot_id": row.BotID})
	_ = t.deps.Core.UpdateTicketFields(ctx, row.ID, map[string]any{"goal": updated.Goal + "\n\n【上轮验收未通过·返工要求】" + note})
	return okJSON(t.Name(), map[string]any{
		"ticket_id": updated.ID, "status": string(updated.Status), "pass": false, "bot_id": row.BotID,
		"next": "原专家 Bot 已保留且已退回 ready。请立即在群里说明返工意见并调用 assign_ticket(ticket_id, bot_id=" + row.BotID + ") 派回原专家返工（它记得自己之前怎么做的）。",
	})
}
