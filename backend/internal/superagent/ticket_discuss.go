package superagent

import (
	"context"
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// ticketDiscussTool ticket_discuss：把某张受未确认问题影响的工单切入「讨论中」暂停执行，
// 或在问题确认后恢复执行（discussing → running）。
//
// 语义：
//   - 讨论中（discussing）：内核工具硬门只许只读 + 协作沟通（group_speak / send_message / get_ticket 等），
//     写文件、执行命令一律被拒——Bot 不会边聊边乱改代码；
//   - 同群其它 running / ready 工单完全不受影响，继续并行推进；
//   - resume 时通过 AnswerWorker 把确认结论投递给正在等消息的执行 Bot 邮箱。
type ticketDiscussTool struct{ deps *TicketToolDeps }

func (t *ticketDiscussTool) Name() string      { return "ticket_discuss" }
func (t *ticketDiscussTool) Aliases() []string { return nil }

func (t *ticketDiscussTool) Description() string {
	return "暂停或恢复一张工单进行讨论（用于「有未确认问题先暂停该问题、其他任务照常推进」）。\n" +
		"参数：ticket_id=工单 id；action=pause（暂停进入讨论态，只许只读和群里沟通）或 resume（确认结论后恢复执行）；" +
		"reason=暂停原因或恢复结论（会同步发到群里并投递给执行 Bot）。"
}

func (t *ticketDiscussTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"ticket_id": {Type: "string", Description: "工单 id（tk_ 开头）"},
			"action":    {Type: "string", Enum: []any{"pause", "resume"}, Description: "pause=暂停讨论 / resume=确认后恢复"},
			"reason":    {Type: "string", Description: "暂停的问题或恢复的确认结论"},
		},
		Required: []string{"ticket_id", "action"},
	}
}

func (t *ticketDiscussTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	id := argString(args, "ticket_id")
	action := argString(args, "action")
	reason := argString(args, "reason")
	if id == "" {
		return rejectResult(t.Name(), "ticket_id 不能为空")
	}
	tk, err := t.deps.Core.Get(ctx, id)
	if err != nil {
		return rejectResult(t.Name(), fmt.Sprintf("工单 %s 不存在: %v", id, err))
	}
	// 鉴权：Lead、路由本人，或该工单当前执行者本人可发起暂停；恢复限 Lead/路由/执行者。
	cb := callerBotID(ctx)
	isExec := cb != "" && cb == tk.BotID
	if !t.deps.isLeadCaller(ctx, tk) && !isExec {
		return rejectResult(t.Name(), "只有项目负责人（Lead）、路由或该工单当前执行者本人可以暂停/恢复这张工单")
	}
	st := ticket.Status(tk.Status)

	switch action {
	case "pause":
		if st != ticket.StatusRunning && st != ticket.StatusAssigned {
			return rejectResult(t.Name(), fmt.Sprintf("工单当前状态 %s 不需要暂停讨论（只有正在执行的工单可暂停）", st.Label()))
		}
		if reason == "" {
			reason = "存在待确认问题，先暂停动手，在群内讨论清楚"
		}
		row, terr := t.deps.Core.Transition(ctx, TransitionRequest{
			TicketID: id, To: ticket.StatusDiscussing, Actor: ticket.ActorBot,
			ActorID: actorIDOf(ctx), Note: "暂停待讨论：" + reason,
		})
		if terr != nil {
			return failResult(t.Name(), terr)
		}
		// 通知在跑执行者暂停改动、到群里讨论（邮箱注入，下一轮 drain 必见）。
		if t.deps.AnswerWorker != nil && tk.BotID != "" {
			_ = t.deps.AnswerWorker(ctx, row, "【讨论暂停通知】本工单因未确认问题已切入「讨论中」状态：暂停一切文件写入与命令执行，请立即用 group_speak 在项目群里说明你的疑问或方案（@ 相关负责人或全体成员）。"+reason)
		}
		return okJSON(t.Name(), map[string]any{
			"ticket_id": id, "status": string(row.Status),
			"next": "该工单已进入讨论态（只读硬门已生效），同群其他任务照常推进。请在群里用 group_speak 发起讨论确认，确认后用 ticket_discuss(action=resume) 恢复本单。",
		})
	case "resume":
		if st != ticket.StatusDiscussing {
			return rejectResult(t.Name(), fmt.Sprintf("工单当前状态 %s 不在讨论中，无需 resume", st.Label()))
		}
		row, terr := t.deps.Core.Transition(ctx, TransitionRequest{
			TicketID: id, To: ticket.StatusRunning, Actor: ticket.ActorRouter,
			ActorID: actorIDOf(ctx), Note: "讨论结论已确认，恢复执行：" + reason,
		})
		if terr != nil {
			return failResult(t.Name(), terr)
		}
		if t.deps.AnswerWorker != nil {
			_ = t.deps.AnswerWorker(ctx, row, "【讨论结论·恢复执行】群内讨论已结束，结论如下，请继续完成本工单：\n"+reason)
		}
		return okJSON(t.Name(), map[string]any{
			"ticket_id": id, "status": string(row.Status),
			"next": "工单已恢复执行，结论已投递给执行 Bot。",
		})
	default:
		return rejectResult(t.Name(), "action 只能是 pause 或 resume")
	}
}

// 供 bootstrap 装配时按工单查 attempt 使用的辅助
var _ = store.ListTicketsFilter{}
