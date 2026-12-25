// tickets_tool.go 把工单能力暴露成 Router 可调用的工具。
//
// **为什么在 superagent 包内实现**：工具要开单/派工，天然需要 Core（唯一写入者）
// 与状态机。若放到 internal/domain/tool，就得反向 import superagent——违反依赖规则
// （domain 不得 import 上层控制面）。这里作为 Tool 接口的适配器实现，由 bootstrap
// 注册进 Registry，依赖方向 correct：superagent → domain/tool（单向）。
//
// **这一层只做三件事**：参数校验 → 拼 Ticket → 交给 Core。状态迁移一律经
// Core.Transition（内部走 ticket.Apply 的 12×12 表），工具**绝不**自己 UPDATE 状态。
// 边界：工具不能指定 owner/session_id（从执行上下文取），不能让 Bot 自己派工
// （机器层的发起方限制已挡，这里再挡一次入参）。
package superagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// TicketToolDeps 工单工具的共享依赖。
//
// BotLookup 用窄接口而非 *bot.Store：工具只需要"这个 Bot 存在吗"，
// 不需要能列举/改 Bot。窄接口让"工具只能干这些"这件事在类型上就成立。
// nil 时跳过存在性校验（**仅用于单测**——生产必须接线）。
type TicketToolDeps struct {
	Core *Core
	// SessionID 显式绑定的会话（单测/单会话场景）。
	// **生产为进程级单例 registry，必须留空**，让会话从 ctx 取——否则所有会话的
	// 工单都会落到同一个快照 ID 上（跨会话串账）。
	SessionID string
	Owner     string
	BotLookup func(ctx context.Context, botID string) (store.BotRow, bool, error)
	// BotList 列举 Bot（list_bots 工具用）。nil 时该工具拒绝并提示未接线。
	BotList func(ctx context.Context) ([]store.BotRow, error)
	// Dispatch 真正把 Worker 拉起来（assign_ticket 标完 assigned 后调用）。
	// nil 时只标状态不派工——单测可用，生产必须接线，否则工单永远停在 assigned。
	Dispatch func(ctx context.Context, ticketID string) error
	// IsGroupMember 判断 Bot 是否在群（派工边界）。
	//
	// **群=项目边界**：Router 只能把活派给群成员，群外一律拒绝并提示"该拉人"。
	// 少了这道闸门，群就只是分类标签——用户以为"踢出群"有效，其实无效。
	// nil 时跳过校验（兼容不挂群的老路径；生产装配必须接上）。
	IsGroupMember func(ctx context.Context, botID string) (bool, error)
	// GroupID 建单时的默认群归属（从 ctx 取不到群时用它）。
	// 与 SessionID 同口径：生产为进程级单例，优先 ctx。
	GroupID string
	// AnswerWorker 把用户答复真投给正在等答复的 Worker（answer_ticket 用）。
	// 只改状态不投递 = Worker 永远收不到答案；nil 时工具明确报错而不是假装成功。
	AnswerWorker func(ctx context.Context, tk *store.TicketRow, answer string) error
	// IsFreshLoopSession 判定会话是否为「纯净循环」会话（一 Bot 一轮、禁止跨轮复用）。
	IsFreshLoopSession FreshLoopSessionChecker
	// FreshLoopRetire 退役一个纯净循环 Bot（归档名册、注销角色/模型、清运行时与记忆）。
	FreshLoopRetire func(ctx context.Context, botID, reason string) error
	// FreshLoopDefaultWorkDir 纯净循环会话的默认项目目录（工单没传 work_dir 时补齐）。
	FreshLoopDefaultWorkDir func(ctx context.Context, sessionID string) string
	// LoopFinished 标记纯净循环会话目标已完成（finish_loop 调用，停止循环看门狗）。
	LoopFinished func(ctx context.Context, sessionID, summary string) error
	// BotDispatchable 预检：这个 Bot 现在真的能派工吗（运行时角色存在）。
	//
	// 2026-12-07 修：assign_ticket 以前先把工单推到 assigned 再去派发，派发失败时
	// 工单已被“认领”过、又被 finisher 打回 failed——一次“Bot 缺少运行时角色”的
	// 永久性错误就这样污染了整个工单状态，模型只能 reroll→assign→再失败，5 次后
	// 被 loop guard 终止（用户看到的就是“排了十几分钟最后还是正在安排…”）。
	//
	// 有了这个预检，只能在“还没改任何状态”时就拒掉，工单留在 ready，
	// 模型换一个 Bot 重试即可。nil = 跳过预检（单测/老路径）。
	BotDispatchable func(ctx context.Context, botID string) (reason string, ok bool)
	// ProjectGroupLeadLookup 查某项目群的 Lead Bot ID（供 Lead 调用工单工具时鉴权）。
	ProjectGroupLeadLookup func(ctx context.Context, groupID string) (string, error)
	// IsProjectGroupSession 判断会话是否为「项目群自治」会话。
	IsProjectGroupSession ProjectGroupSessionChecker
	// ProjectGroupSessionForGroup 按群 ID 取绑定的会话 ID（防跨会话热驻串账）。
	ProjectGroupSessionForGroup func(ctx context.Context, groupID string) string
	// ProjectGroupSessionGroup 取项目群会话绑定的群 ID。
	ProjectGroupSessionGroup func(ctx context.Context, sessionID string) string
	// ProjectGroupDefaultWorkDir 项目群会话默认工作目录。
	ProjectGroupDefaultWorkDir func(ctx context.Context, sessionID string) string
	// ProjectGroupDefaultLead 取项目群会话默认 Lead Bot id（create_ticket 写 mandate 用）。
	ProjectGroupDefaultLead func(ctx context.Context, sessionID string) string
	// IsGroupMemberByID 按显式 groupID 判断成员关系（项目群专用）。
	IsGroupMemberByID func(ctx context.Context, groupID, botID string) (bool, error)
	// GroupPostHook 工单状态变化时向项目群发一条系统/工单消息（可空）。
	GroupPostHook func(ctx context.Context, ticketID, fromStatus, toStatus, note string)
}

// NewTicketToolDeps 组装依赖。
func NewTicketToolDeps(core *Core, sessionID string, lookup func(context.Context, string) (store.BotRow, bool, error)) *TicketToolDeps {
	return &TicketToolDeps{Core: core, SessionID: sessionID, BotLookup: lookup}
}

// argString 取字符串参数（去空白）。缺失返回空串——由调用方决定是否必填。
func argString(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

// argInt 取整数参数（JSON 解出来的数字多为 float64）。缺失或非法返回 def。
func argInt(args map[string]any, key string, def int) int {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	}
	return def
}

// requireCore 所有工具的第一行：Core 未接线时给出可读错误，
// 而不是让 nil 指针 panic 到 ReAct 循环里。
func requireCore(d *TicketToolDeps) error {
	if d == nil || d.Core == nil {
		return ErrCoreNotReady
	}
	return nil
}

// --- create_ticket -------------------------------------------------------

type createTicketTool struct{ deps *TicketToolDeps }

func (t *createTicketTool) Name() string      { return "create_ticket" }
func (t *createTicketTool) Aliases() []string { return []string{"create_work_ticket"} }

func (t *createTicketTool) Description() string {
	return "开一张工单：把一个完整的任务交给一个 Bot 端到端做完。" +
		"参数：title=一句话标题（让人不点开就知道是什么事）；goal=完整目标（现状+期望）；" +
		"acceptance=可验证的验收判据（可空，不许编）；bot_id=接单的 Bot（可空，稍后 assign_ticket）；" +
		"work_dir=工作目录；project_key=git 仓库根；risk=low|medium|high（不可逆动作填 high，会要求人审）；" +
		"priority=排队优先级（0 起，越大越先派）。只建单不派工，派工用 assign_ticket。"
}

func (t *createTicketTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"title":       {Type: "string", Description: "一句话标题：能让人不点开就知道是什么事"},
			"goal":        {Type: "string", Description: "完整目标：写清现状与期望，让接单的 Bot 不用再猜"},
			"acceptance":  {Type: "string", Description: "可验证的验收判据（如「连发 10 次返回 429」）；说不清就留空"},
			"bot_id":      {Type: "string", Description: "接单 Bot 的 id（可空，稍后派工）"},
			"work_dir":    {Type: "string", Description: "工作目录（写边界 + 活动范围）"},
			"purpose":     {Type: "string", Description: "工单用途（纯净循环用）：留空=开发/执行单；acceptance=独立验收单（交付后系统自动归档，不触发再验收）"},
			"project_key": {Type: "string", Description: "git 仓库根（记忆/决策作用域）"},
			"risk":        {Type: "string", Description: "风险等级 low|medium|high；删数据/改线上/动范围外文件填 high（空=low）"},
			"priority":    {Type: "integer", Description: "排队优先级，越大越先派（空=0）"},
		},
		Required: []string{"title", "goal"},
	}
}

func (t *createTicketTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	title := argString(args, "title")
	goal := argString(args, "goal")
	// 校验放在任何 IO 之前：参数问题立刻返回，不打数据库。
	if title == "" {
		return rejectResult(t.Name(), "title 不能为空：用一句话说清这张工单要做什么")
	}
	if goal == "" {
		return rejectResult(t.Name(), "goal 不能为空：写清现状与期望，接单的 Bot 需要据此开工")
	}
	botID := argString(args, "bot_id")
	loopSid := t.deps.loopSessionOf(ctx)
	pgSid := ""
	if t.deps.IsProjectGroupSession != nil {
		if sid := tool.SessionIDFromContext(ctx); sid != "" && t.deps.IsProjectGroupSession(ctx, sid) {
			pgSid = sid
		}
	}
	if loopSid != "" && botID != "" {
		if msg, ok := t.deps.freshBotAssignable(ctx, loopSid, botID); !ok {
			return rejectResult(t.Name(), msg)
		}
	}
	if botID != "" {
		if err := t.deps.checkBot(ctx, botID); err != nil {
			return rejectResult(t.Name(), err.Error())
		}
	}

	// 来源：有群就是群；没群（私聊/定时等）由调用方在 ctx 里标明，缺省留空待判定。
	origin := "group"
	gid := t.deps.groupOf(ctx)
	if pgSid != "" {
		// 项目群会话：即便工具调用上下文没带 group_id（如跨会话热驻槽执行），也归属到该会话的项目群。
		if d, ok := t.deps.pgGroupOfSession(ctx, pgSid); ok && d != "" {
			gid = d
		} else if gid == "" {
			// 兜底从 mandate / room 查
		}
	}
	if gid == "" {
		origin = ""
	}
	risk := argString(args, "risk")
	leadID := ""
	if pgSid != "" && t.deps.ProjectGroupDefaultLead != nil {
		leadID = t.deps.ProjectGroupDefaultLead(ctx, pgSid)
	}
	mandate := freshMandateForPurpose(loopSid, argString(args, "purpose"))
	if pgSid != "" {
		mandate = ProjectGroupMandate(leadID, strings.TrimSpace(argString(args, "purpose")) == "acceptance")
	}
	wd := orDefault(argString(args, "work_dir"), t.deps.freshDefaultWorkDir(ctx, loopSid))
	if wd == "" && pgSid != "" && t.deps.ProjectGroupDefaultWorkDir != nil {
		wd = t.deps.ProjectGroupDefaultWorkDir(ctx, pgSid)
	}
	// 会话归属：项目群模式下若上下文 session_id 与群绑定会话不一致（如 Lead 跨会话复用热驻槽），
	// 一律对齐到项目群绑定的路由会话，保证工单列表与回执都归到同一个项目会话下。
	tkSid := t.deps.sessionOf(ctx)
	if gid != "" && t.deps.ProjectGroupSessionForGroup != nil {
		if boundSid := strings.TrimSpace(t.deps.ProjectGroupSessionForGroup(ctx, gid)); boundSid != "" {
			tkSid = boundSid
		}
	}
	tk := ticket.Ticket{
		Owner:      t.deps.Owner,
		SessionID:  tkSid,
		GroupID:    gid,
		Title:      title,
		Goal:       goal,
		Acceptance: argString(args, "acceptance"),
		Status:     ticket.StatusBacklog,
		BotID:      botID,
		WorkDir:    wd,
		ProjectKey: argString(args, "project_key"),
		Origin:     origin,
		Mandate:    mandate,
		Risk:       risk,
		Priority:   argInt(args, "priority", 0),
	}
	row, err := t.deps.Core.CreateTicket(ctx, tk)
	if err != nil {
		return failResult(t.Name(), err)
	}
	return okJSON(t.Name(), map[string]any{
		"ticket_id": row.ID,
		"status":    string(row.Status),
		"title":     row.Title,
		"bot_id":    row.BotID,
	})
}

// --- assign_ticket -------------------------------------------------------

type assignTicketTool struct{ deps *TicketToolDeps }

func (t *assignTicketTool) Name() string      { return "assign_ticket" }
func (t *assignTicketTool) Aliases() []string { return []string{"dispatch_ticket"} }

func (t *assignTicketTool) Description() string {
	return "把工单派给一个 Bot 并开始执行（backlog→assigned）。" +
		"参数：ticket_id=工单 id；bot_id=接单 Bot 的 id。" +
		"一张工单只能交给一个 Bot 端到端做完，不要中途换人。"
}

func (t *assignTicketTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"ticket_id": {Type: "string", Description: "工单 id（tk_ 开头）"},
			"bot_id":    {Type: "string", Description: "接单 Bot 的 id"},
		},
		Required: []string{"ticket_id", "bot_id"},
	}
}

func (t *assignTicketTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	ticketID := argString(args, "ticket_id")
	botID := argString(args, "bot_id")
	if ticketID == "" {
		return rejectResult(t.Name(), "ticket_id 不能为空")
	}
	if botID == "" {
		return rejectResult(t.Name(), "bot_id 不能为空：工单必须交给一个具体的 Bot")
	}
	// 先验 Bot 存在再动状态：反过来会留下"已 assigned 但指向空身份"的工单。
	loopSid := t.deps.loopSessionOf(ctx)
	if loopSid != "" {
		// 跨会话派工拦截 + 纯净循环串行闸：同一时刻只跑 1 张纯净工单，杜绝多个
		// 互无记忆的 Bot 并发改同一目录文件互相踩盘。
		if beforeRow, err := t.deps.Core.Get(ctx, ticketID); err == nil && IsFreshLoopTicket(beforeRow) && FreshLoopSessionOf(beforeRow) != loopSid {
			return rejectResult(t.Name(), "这张工单不属于当前纯净循环会话，禁止跨会话派工")
		}
		if rows, err := store.ListTickets(ctx, t.deps.Core.db, store.ListTicketsFilter{
			Owner: t.deps.Owner, SessionID: loopSid, Limit: 200,
		}); err == nil {
			for _, r := range rows {
				if r.ID == ticketID || !IsFreshLoopTicket(&r) {
					continue
				}
				if st := ticket.Status(r.Status); st == ticket.StatusRunning || st == ticket.StatusAssigned {
					return rejectResult(t.Name(), fmt.Sprintf("纯净循环串行接力：工单 %s 正在执行中。请等它交付回执并 review_ticket 验收后再派下一张（不要并发派多个互无记忆的 Bot 改同一目录）。", r.ID))
				}
			}
		}
		if msg, ok := t.deps.freshBotAssignable(ctx, loopSid, botID); !ok {
			return rejectResult(t.Name(), msg)
		}
	}
	if err := t.deps.checkBot(ctx, botID); err != nil {
		return rejectResult(t.Name(), err.Error())
	}
	// 群边界：先验成员再动状态（"认领了才发现不行"会留下脏状态）。
	// 但项目群里 Lead 可能跨 ctx 会话派本群单：按工单自身的 group_id 校验成员归属。
	if err := t.deps.checkTicketGroupMember(ctx, ticketID, botID); err != nil {
		return rejectResult(t.Name(), err.Error())
	}
	actorID := RouterRoleID
	if cb := callerBotID(ctx); cb != "" {
		actorID = cb
	}
	// 派工是**两步**：backlog → ready → assigned。
	// 状态机里没有 backlog → assigned 这条边（backlog 语义是"已建未就绪"，
	// 依赖/预算未定；ready 才是"可派发"）。直接跳会报 illegal transition。
	// 若工单已经在 ready（比如被返工退回 ready），第一步会因 src==dst 被跳过。
	row, err := t.deps.Core.Get(ctx, ticketID)
	if err != nil {
		return rejectResult(t.Name(), fmt.Sprintf("工单 %s 不存在: %v", ticketID, err))
	}
	// 前置状态守卫（2026-12-07）：先把“这个状态能不能派工”说清楚。
	//
	// 不写这道守卫时，路由在 pending_acceptance 上会先被 UpdateTicketFields 改写
	// bot_id（脏写）、再撞 illegal transition；模型拿到一句千篇一律的错误，就换一个
	// bot 重试，再 reroll 再试——2026-12-07 实测同一张单空转 20 多轮。
	// 这里直接回“它是什么状态、下一步只能做什么”，模型不用猜。
	if msg, ok := assignBlockedReason(ticket.Status(row.Status)); ok {
		return rejectResult(t.Name(), msg)
	}
	// 预检：这个 Bot 真能派工吗。**必须放在任何状态写入之前**——
	// 否则一次永久性失败（角色缺失）会把工单从 ready 推到 assigned→failed，
	// 模型从此只能 reroll 重来（2026-12-07 实测就是这样转死的）。
	//
	// 这里的拒绝用 **execution_failed** 而不是 validation_rejected：
	// “这个 Bot 跑不了”靠改参数永远修不好，也不该计入连续校验拒绝计数——
	// 否则模型每试一个 Bot 就累一次，5 次后 loop guard 直接强退整个任务
	// （2026-12-07 二次事故：预检本身工作正常，但把任务一步步数死了）。
	if t.deps.BotDispatchable != nil {
		if reason, ok := t.deps.BotDispatchable(ctx, botID); !ok {
			return &tool.Result{Tool: t.Name(), Success: false, Error: reason, Category: "execution_failed"}
		}
	}
	if row.Status == string(ticket.StatusBacklog) {
		if row, err = t.deps.Core.Transition(ctx, TransitionRequest{
			TicketID: ticketID,
			To:       ticket.StatusReady,
			Actor:    ticket.ActorRouter,
			ActorID:  RouterRoleID,
			Note:     "就绪，准备派工",
		}); err != nil {
			return failResult(t.Name(), err)
		}
	}
	// **先把 bot_id 落到列上**再迁移：assigned 是"认领完成"的事实，执行器读的是
	// tickets.bot_id（不是审计 detail）。少了这一笔，派发会拿空 role 撞权限门。
	if err := t.deps.Core.UpdateTicketFields(ctx, ticketID, map[string]any{"bot_id": botID}); err != nil {
		return failResult(t.Name(), fmt.Errorf("记接单 Bot 失败: %w", err))
	}
	row, err = t.deps.Core.Transition(ctx, TransitionRequest{
		TicketID: ticketID,
		To:       ticket.StatusAssigned,
		Actor:    ticket.ActorRouter,
		ActorID:  actorID,
		Note:     "派给 " + botID,
		Detail:   map[string]any{"bot_id": botID},
	})
	if err != nil {
		return failResult(t.Name(), err)
	}
	// 标完 assigned 必须真把 Worker 拉起来：只标状态会让工单永远停在 assigned
	//（既没跑也没人管，看板上显示"已派工"却没有执行者）。
	dispatched := false
	if t.deps.Dispatch != nil {
		if err := t.deps.Dispatch(ctx, row.ID); err != nil {
			// 派发失败不回滚状态：assigned 是事实（已认领），失败原因落 last_error，
			// 由人决定重摇还是换 Bot。回滚会让"谁认领过"这段审计消失。
			_ = t.deps.Core.SetLastError(ctx, row.ID, "派发失败: "+err.Error())
			// **必须返回 Success=false**（2026-12-07 修）。
			//
			// 此前这里返回 okJSON（Success=true），只把 dispatched=false 和
			// dispatch_error 塞在载荷里。模型的反应是“派工成功了”（工具没报错），
			// 然后下一轮 get_ticket 看到 failed，就 reroll_ticket 回 ready 再 assign
			// ——2026-12-07 日志实测这么空转了 10 轮（assign→failed→reroll→assign…），
			// 烧掉 1.7 万 token。
			//
			// 失败要失败得明显，并且把“这个错别重试”写进去。
			return dispatchFailResult(t.Name(), err)
		}
		dispatched = true
	}
	return okJSON(t.Name(), map[string]any{
		"ticket_id":  row.ID,
		"status":     string(row.Status),
		"bot_id":     row.BotID,
		"attempt_no": row.AttemptNo,
		"dispatched": dispatched,
	})
}

// --- get_ticket ----------------------------------------------------------

type getTicketTool struct{ deps *TicketToolDeps }

func (t *getTicketTool) Name() string      { return "get_ticket" }
func (t *getTicketTool) Aliases() []string { return nil }

func (t *getTicketTool) Description() string {
	return "查一张工单的当前状态与详情。参数：ticket_id=工单 id；" +
		"include_events=true 时附带最近的流转审计（谁在什么时候把它推到了什么状态）。"
}

func (t *getTicketTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"ticket_id":      {Type: "string", Description: "工单 id"},
			"include_events": {Type: "boolean", Description: "是否附带流转审计"},
		},
		Required: []string{"ticket_id"},
	}
}

func (t *getTicketTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	id := argString(args, "ticket_id")
	if id == "" {
		return rejectResult(t.Name(), "ticket_id 不能为空")
	}
	row, err := t.deps.Core.Get(ctx, id)
	if err != nil {
		// 查无此物：明确带上查的 ID，便于模型自我纠正（不是"执行失败"）。
		return rejectResult(t.Name(), fmt.Sprintf("没有找到工单 %s: %v", id, err))
	}
	out := map[string]any{
		"ticket_id":   row.ID,
		"title":       row.Title,
		"goal":        row.Goal,
		"acceptance":  row.Acceptance,
		"status":      string(row.Status),
		"bot_id":      row.BotID,
		"work_dir":    row.WorkDir,
		"project_key": row.ProjectKey,
		"attempt_no":  row.AttemptNo,
		"last_error":  row.LastError,
	}
	if b, ok := args["include_events"].(bool); ok && b {
		evs, err := t.deps.Core.Events(ctx, id, 0, 50)
		if err == nil {
			out["events"] = evs
		}
	}
	return okJSON(t.Name(), out)
}

// --- list_tickets --------------------------------------------------------

type listTicketsTool struct{ deps *TicketToolDeps }

func (t *listTicketsTool) Name() string      { return "list_tickets" }
func (t *listTicketsTool) Aliases() []string { return nil }

func (t *listTicketsTool) Description() string {
	return "列出工单（默认只看当前会话，按状态/机器人过滤）。" +
		"参数：status=按状态过滤；bot_id=按接单 Bot 过滤；group_id=按群过滤（Lead 查本群工单可传）；limit=条数（默认 20，上限 100）。"
}

func (t *listTicketsTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"status":   {Type: "string", Description: "按状态过滤（backlog/ready/assigned/running/…）"},
			"bot_id":   {Type: "string", Description: "按接单 Bot 过滤"},
			"group_id": {Type: "string", Description: "按项目群 id 过滤（可空）"},
			"limit":    {Type: "integer", Description: "条数，默认 20，上限 100"},
		},
	}
}

func (t *listTicketsTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	// 上限 100：一次调用把整库拉进上下文会撑爆窗口。
	limit := argInt(args, "limit", 20)
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	f := store.ListTicketsFilter{
		SessionID: t.deps.sessionOf(ctx),
		BotID:     argString(args, "bot_id"),
		Limit:     limit,
	}
	if gid := strings.TrimSpace(argString(args, "group_id")); gid != "" {
		f.GroupID = gid
		f.SessionID = ""
	} else if gid := tool.GroupIDFromContext(ctx); gid != "" {
		f.GroupID = gid
	}
	if st := argString(args, "status"); st != "" {
		f.Statuses = []string{st}
	}
	rows, err := t.deps.Core.List(ctx, f)
	if err != nil {
		return failResult(t.Name(), err)
	}
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		items = append(items, map[string]any{
			"ticket_id":  r.ID,
			"title":      r.Title,
			"status":     string(r.Status),
			"bot_id":     r.BotID,
			"attempt_no": r.AttemptNo,
			"last_error": r.LastError,
		})
	}
	return okJSON(t.Name(), map[string]any{"count": len(items), "tickets": items, "limit": limit})
}

// --- reroll_ticket -------------------------------------------------------

type rerollTicketTool struct{ deps *TicketToolDeps }

func (t *rerollTicketTool) Name() string      { return "reroll_ticket" }
func (t *rerollTicketTool) Aliases() []string { return []string{"retry_ticket"} }

func (t *rerollTicketTool) Description() string {
	return "重开一张失败的工单（failed→ready，尝试次数 +1，旧尝试留档不删）。" +
		"参数：ticket_id=工单 id；note=为什么重摇（写进审计，便于以后看配方哪错了）。" +
		"只在用户明确要求重试、或失败原因已排除后调用——盲目重摇会重复烧一遍 token。"
}

func (t *rerollTicketTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"ticket_id": {Type: "string", Description: "工单 id"},
			"note":      {Type: "string", Description: "重摇原因（进审计）"},
		},
		Required: []string{"ticket_id"},
	}
}

func (t *rerollTicketTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	id := argString(args, "ticket_id")
	if id == "" {
		return rejectResult(t.Name(), "ticket_id 不能为空")
	}
	before, _ := t.deps.Core.Get(ctx, id)
	if IsProjectGroupTicket(before) {
		if !t.deps.isLeadCaller(ctx, before) {
			return rejectResult(t.Name(), "只有本项目群的项目负责人（Lead）或路由可以重摇项目群工单")
		}
		row, err := t.deps.Core.Transition(ctx, TransitionRequest{
			TicketID: id, To: ticket.StatusReady, Actor: ticket.ActorRouter,
			ActorID: actorIDOf(ctx), Note: orDefault(argString(args, "note"), "Lead 重摇"),
		})
		if err != nil {
			return failResult(t.Name(), err)
		}
		_ = t.deps.Core.UpdateTicketFields(ctx, id, map[string]any{"bot_id": before.BotID})
		return okJSON(t.Name(), map[string]any{
			"ticket_id": row.ID, "status": string(row.Status), "attempt_no": row.AttemptNo,
			"bot_id": before.BotID, "next": "请用 assign_ticket 把这张 ready 单派回原专家 bot_id=" + before.BotID + " 继续处理（专家记忆保留）。",
		})
	}
	if IsFreshLoopTicket(before) && strings.TrimSpace(before.BotID) != "" && t.deps.FreshLoopRetire != nil {
		if rerr := t.deps.FreshLoopRetire(ctx, before.BotID, "reroll before retry: "+argString(args, "note")); rerr != nil {
			return failResult(t.Name(), fmt.Errorf("重摇前退役原 Bot 失败: %w", rerr))
		}
	}
	row, err := t.deps.Core.Transition(ctx, TransitionRequest{
		TicketID: id,
		To:       ticket.StatusReady,
		Actor:    ticket.ActorRouter,
		ActorID:  RouterRoleID,
		Note:     orDefault(argString(args, "note"), "重摇"),
	})
	if err != nil {
		return failResult(t.Name(), err)
	}
	if IsFreshLoopTicket(row) {
		_ = t.deps.Core.UpdateTicketFields(ctx, id, map[string]any{"bot_id": ""})
	}
	return okJSON(t.Name(), map[string]any{
		"ticket_id":  row.ID,
		"status":     string(row.Status),
		"attempt_no": row.AttemptNo,
	})
}

// --- update_ticket -------------------------------------------------------

type updateTicketTool struct{ deps *TicketToolDeps }

func (t *updateTicketTool) Name() string      { return "update_ticket" }
func (t *updateTicketTool) Aliases() []string { return nil }

func (t *updateTicketTool) Description() string {
	return "补充/修正工单的 title、goal、acceptance、work_dir、project_key（只改传入的字段）。" +
		"不派工、不改状态——改状态请用 assign_ticket/reroll_ticket。"
}

func (t *updateTicketTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"ticket_id":   {Type: "string", Description: "工单 id"},
			"title":       {Type: "string", Description: "新的标题"},
			"goal":        {Type: "string", Description: "新的目标"},
			"acceptance":  {Type: "string", Description: "新的验收判据"},
			"work_dir":    {Type: "string", Description: "新的工作目录"},
			"project_key": {Type: "string", Description: "新的 git 仓库根"},
		},
		Required: []string{"ticket_id"},
	}
}

func (t *updateTicketTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	id := argString(args, "ticket_id")
	if id == "" {
		return rejectResult(t.Name(), "ticket_id 不能为空")
	}
	patch := map[string]any{}
	for _, k := range []string{"title", "goal", "acceptance", "work_dir", "project_key"} {
		if v := argString(args, k); v != "" {
			patch[k] = v
		}
	}
	if len(patch) == 0 {
		return rejectResult(t.Name(), "没有任何要更新的字段：至少给 title/goal/acceptance/work_dir/project_key 之一")
	}
	if err := t.deps.Core.UpdateTicketFields(ctx, id, patch); err != nil {
		return failResult(t.Name(), err)
	}
	row, err := t.deps.Core.Get(ctx, id)
	if err != nil {
		return failResult(t.Name(), err)
	}
	return okJSON(t.Name(), map[string]any{
		"ticket_id": row.ID, "status": string(row.Status), "updated": patch,
	})
}

// --- split_ticket --------------------------------------------------------

type splitTicketTool struct{ deps *TicketToolDeps }

func (t *splitTicketTool) Name() string      { return "split_ticket" }
func (t *splitTicketTool) Aliases() []string { return []string{"create_subticket"} }

func (t *splitTicketTool) Description() string {
	return "把大任务拆成子工单：新建一张挂在父工单下的工单（depth+1，超过最大深度会被拒）。" +
		"参数：parent_ticket_id=父工单；title/goal/acceptance/bot_id/work_dir 同 create_ticket。" +
		"注意：一张工单仍只交给一个 Bot——拆单是为了并行/分工，不是为了中途换人。"
}

func (t *splitTicketTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"parent_ticket_id": {Type: "string", Description: "父工单 id"},
			"title":            {Type: "string", Description: "子工单标题"},
			"goal":             {Type: "string", Description: "子工单目标"},
			"acceptance":       {Type: "string", Description: "验收判据（可空）"},
			"bot_id":           {Type: "string", Description: "接单 Bot（可空）"},
			"work_dir":         {Type: "string", Description: "工作目录（默认继承父工单）"},
		},
		Required: []string{"parent_ticket_id", "title", "goal"},
	}
}

func (t *splitTicketTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	parentID := argString(args, "parent_ticket_id")
	title := argString(args, "title")
	goal := argString(args, "goal")
	if parentID == "" {
		return rejectResult(t.Name(), "parent_ticket_id 不能为空")
	}
	if title == "" {
		return rejectResult(t.Name(), "title 不能为空")
	}
	if goal == "" {
		return rejectResult(t.Name(), "goal 不能为空")
	}
	parent, err := t.deps.Core.Get(ctx, parentID)
	if err != nil {
		return rejectResult(t.Name(), fmt.Sprintf("父工单 %s 不存在: %v", parentID, err))
	}
	workDir := orDefault(argString(args, "work_dir"), parent.WorkDir)
	tk := ticket.Ticket{
		Owner:      t.deps.Owner,
		SessionID:  t.deps.sessionOf(ctx),
		GroupID:    t.deps.groupOf(ctx),
		Title:      title,
		Goal:       goal,
		Acceptance: argString(args, "acceptance"),
		Status:     ticket.StatusBacklog,
		BotID:      argString(args, "bot_id"),
		WorkDir:    workDir,
		ProjectKey: parent.ProjectKey,
		ParentID:   parentID,
		Depth:      parent.Depth + 1,
	}
	if tk.BotID != "" {
		if err := t.deps.checkBot(ctx, tk.BotID); err != nil {
			return rejectResult(t.Name(), err.Error())
		}
	}
	row, err := t.deps.Core.CreateTicket(ctx, tk)
	if err != nil {
		return failResult(t.Name(), err)
	}
	return okJSON(t.Name(), map[string]any{
		"ticket_id": row.ID, "parent_id": parentID, "depth": row.Depth, "status": string(row.Status),
	})
}

// --- answer_ticket -------------------------------------------------------

type answerTicketTool struct{ deps *TicketToolDeps }

func (t *answerTicketTool) Name() string      { return "answer_ticket" }
func (t *answerTicketTool) Aliases() []string { return []string{"reply_ticket"} }

func (t *answerTicketTool) Description() string {
	return "答复工单里 Worker 的提问（waiting_human→running，Worker 继续干活）。" +
		"参数：ticket_id=工单 id；answer=答复正文。" +
		"只在用户已经明确答复之后调用——不要替用户编答案。"
}

func (t *answerTicketTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"ticket_id": {Type: "string", Description: "工单 id"},
			"answer":    {Type: "string", Description: "答复正文"},
		},
		Required: []string{"ticket_id", "answer"},
	}
}

func (t *answerTicketTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	id := argString(args, "ticket_id")
	answer := argString(args, "answer")
	if id == "" {
		return rejectResult(t.Name(), "ticket_id 不能为空")
	}
	if answer == "" {
		return rejectResult(t.Name(), "answer 不能为空")
	}
	row, err := t.deps.Core.Get(ctx, id)
	if err != nil {
		return rejectResult(t.Name(), fmt.Sprintf("工单 %s 不存在: %v", id, err))
	}
	if t.deps.AnswerWorker == nil {
		return failResult(t.Name(), fmt.Errorf("答复投递未接线（Worker 收不到答案）"))
	}
	status := ticket.Status(row.Status)
	// 状态语义：waiting_human 才需要先回到 running；running/discussing 说明 Worker
	// 正在等这次答复（ask_user 阻塞中），只投递不改状态（running→running 是非法边）。
	switch status {
	case ticket.StatusWaitingHuman:
		if _, err := t.deps.Core.Transition(ctx, TransitionRequest{
			TicketID: id, To: ticket.StatusRunning, Actor: ticket.ActorHuman,
			ActorID: "human", Note: "答复提问", Detail: map[string]any{"answer": answer},
		}); err != nil {
			return failResult(t.Name(), err)
		}
	case ticket.StatusRunning, ticket.StatusDiscussing:
		// 不需要迁移
	default:
		return rejectResult(t.Name(), fmt.Sprintf("工单当前状态 %s，不在等答复", status.Label()))
	}
	// 投递失败不回滚状态（状态是对的，只是这一轮没送到）：让调用方看到错误，
	// 用户可以再答一次（MessageAgent 对运行中/终态都能处理）。
	if err := t.deps.AnswerWorker(ctx, row, answer); err != nil {
		return failResult(t.Name(), fmt.Errorf("答复已记录但投递失败: %w", err))
	}
	updated, _ := t.deps.Core.Get(ctx, id)
	if updated == nil {
		updated = row
	}
	return okJSON(t.Name(), map[string]any{"ticket_id": updated.ID, "status": string(updated.Status), "delivered": true})
}

// --- forward_ticket ------------------------------------------------------

type forwardTicketTool struct{ deps *TicketToolDeps }

func (t *forwardTicketTool) Name() string      { return "forward_ticket" }
func (t *forwardTicketTool) Aliases() []string { return []string{"escalate_ticket"} }

func (t *forwardTicketTool) Description() string {
	return "把待验收的工单转交人工验收（pending_acceptance→done 需人来定，这里只做标记）。" +
		"参数：ticket_id=工单 id；to=转交对象（human）；note=说明。" +
		"注意：验收通过与否是人的判断，Router 不得自行 done。"
}

func (t *forwardTicketTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"ticket_id": {Type: "string", Description: "工单 id"},
			"note":      {Type: "string", Description: "转交说明"},
		},
		Required: []string{"ticket_id"},
	}
}

func (t *forwardTicketTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	id := argString(args, "ticket_id")
	if id == "" {
		return rejectResult(t.Name(), "ticket_id 不能为空")
	}
	row, err := t.deps.Core.Get(ctx, id)
	if err != nil {
		return rejectResult(t.Name(), fmt.Sprintf("工单 %s 不存在: %v", id, err))
	}
	// 转交是"提醒人来验收"，不改状态——验收动作本身必须由人触发。
	if err := t.deps.Core.AppendEvent(ctx, store.TicketEventRow{
		TicketID:  id,
		Owner:     t.deps.Owner,
		Kind:      "forwarded",
		ActorType: string(ticket.ActorRouter),
		ActorID:   RouterRoleID,
		Detail:    json.RawMessage(mustJSON(map[string]any{"note": orDefault(argString(args, "note"), "转交人工验收")})),
	}); err != nil {
		return failResult(t.Name(), err)
	}
	return okJSON(t.Name(), map[string]any{
		"ticket_id": row.ID, "status": string(row.Status), "forwarded_to": "human",
	})
}

// --- close_ticket --------------------------------------------------------

type closeTicketTool struct{ deps *TicketToolDeps }

func (t *closeTicketTool) Name() string      { return "close_ticket" }
func (t *closeTicketTool) Aliases() []string { return []string{"drop_ticket"} }

func (t *closeTicketTool) Description() string {
	return "关掉一张不再需要的工单（非终态 → cancelled，审计留痕，不物理删）。" +
		"参数：ticket_id=工单 id；note=为什么关（写进审计）。" +
		"用于重复开的单、用户明确不要了的单。**不要用它关掉待验收的单**——" +
		"那是验收（/accept 或 /return）的事，关掉会让成果丢失。"
}

func (t *closeTicketTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"ticket_id": {Type: "string", Description: "工单 id"},
			"note":      {Type: "string", Description: "关闭原因（进审计）"},
		},
		Required: []string{"ticket_id"},
	}
}

func (t *closeTicketTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if err := requireCore(t.deps); err != nil {
		return failResult(t.Name(), err)
	}
	id := argString(args, "ticket_id")
	if id == "" {
		return rejectResult(t.Name(), "ticket_id 不能为空")
	}
	row, err := t.deps.Core.Get(ctx, id)
	if err != nil {
		return rejectResult(t.Name(), fmt.Sprintf("工单 %s 不存在: %v", id, err))
	}
	if ticket.Status(row.Status) == ticket.StatusPendingAcceptance {
		return rejectResult(t.Name(), "待验收的工单不能关闭：请让用户 /accept 验收或 /return 退回")
	}
	updated, err := t.deps.Core.Transition(ctx, TransitionRequest{
		TicketID: id, To: ticket.StatusCancelled, Actor: ticket.ActorRouter,
		ActorID: RouterRoleID,
		Note:    orDefault(argString(args, "note"), "关闭工单"),
	})
	if err != nil {
		return failResult(t.Name(), err)
	}
	return okJSON(t.Name(), map[string]any{"ticket_id": updated.ID, "status": string(updated.Status)})
}

// --- list_bots -----------------------------------------------------------

type listBotsTool struct{ deps *TicketToolDeps }

func (t *listBotsTool) Name() string      { return "list_bots" }
func (t *listBotsTool) Aliases() []string { return nil }

func (t *listBotsTool) Description() string {
	return "列出当前可用的 Bot（id / 名称 / 擅长什么）。派工前用它确认 Bot 存在与其能力描述，" +
		"不要凭记忆拼 id。参数：enabled_only=只看已启用的（默认 true）。"
}

func (t *listBotsTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"enabled_only": {Type: "boolean", Description: "只看已启用的 Bot（默认 true）"},
		},
	}
}

func (t *listBotsTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if t.deps == nil || t.deps.BotList == nil {
		return rejectResult(t.Name(), "Bot 名录未接线")
	}
	bots, err := t.deps.BotList(ctx)
	if err != nil {
		return failResult(t.Name(), err)
	}
	onlyEnabled := true
	if v, ok := args["enabled_only"].(bool); ok {
		onlyEnabled = v
	}
	items := make([]map[string]any, 0, len(bots))
	loopSid := t.deps.loopSessionOf(ctx)
	for _, b := range bots {
		if onlyEnabled && !b.Enabled {
			continue
		}
		if loopSid != "" {
			// 纯净循环：只列本循环新建、未退役、运行时可派的新 Bot；内置 Bot 不暴露。
			if b.Builtin {
				continue
			}
			if _, ok := t.deps.freshDispatchableRole(ctx, b.ID); !ok {
				continue
			}
			if msg, ok := t.deps.freshBotAssignable(ctx, loopSid, b.ID); ok {
				_ = msg
			} else {
				continue
			}
		}
		items = append(items, map[string]any{
			"bot_id":      b.ID,
			"name":        b.Name,
			"description": b.Description,
			"builtin":     b.Builtin,
		})
	}
	out := map[string]any{"count": len(items), "bots": items}
	if loopSid != "" {
		out["fresh_loop"] = true
		out["note"] = "纯净循环模式：只能派本轮新建且未承接过工单的 Bot。没有合适的就用 create_worker 新建（禁止传 bot_id 复用）。"
	}
	return okJSON(t.Name(), out)
}

// orDefault 空串回退默认值。
func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// --- 工具集装配 ----------------------------------------------------------

// TicketTools 返回本批实现的工单工具（bootstrap 注册进 Registry 用）。
//
// 只返回本批真正实现的；RouterTools 里另有 split_ticket/update_ticket/
// reroll_ticket/ask_user/answer_ticket/forward_ticket/list_bots/send_message
// 待后续批次。TestTicketToolsMatchRouterWhitelist 会盯住这个缺口。
func TicketTools(d *TicketToolDeps) []tool.Tool {
	return []tool.Tool{
		&createTicketTool{deps: d},
		&assignTicketTool{deps: d},
		&getTicketTool{deps: d},
		&listTicketsTool{deps: d},
		&updateTicketTool{deps: d},
		&splitTicketTool{deps: d},
		&rerollTicketTool{deps: d},
		&answerTicketTool{deps: d},
		&forwardTicketTool{deps: d},
		&closeTicketTool{deps: d},
		&listBotsTool{deps: d},
		&reviewTicketTool{deps: d},
		&retireWorkerTool{deps: d},
		&finishLoopTool{deps: d},
	}
}

func actorIDOf(ctx context.Context) string {
	if cb := callerBotID(ctx); cb != "" {
		return cb
	}
	return RouterRoleID
}

func (d *TicketToolDeps) pgGroupOfSession(ctx context.Context, sid string) (string, bool) {
	if d.ProjectGroupSessionGroup == nil || sid == "" {
		return "", false
	}
	g := strings.TrimSpace(d.ProjectGroupSessionGroup(ctx, sid))
	return g, g != ""
}

// checkBot 校验 Bot 存在。lookup 未接线时跳过（单测路径），
// 生产由 bootstrap 注入 bot.Store 查询。
func (d *TicketToolDeps) checkBot(ctx context.Context, botID string) error {
	if d.BotLookup == nil {
		return nil
	}
	_, ok, err := d.BotLookup(ctx, botID)
	if err != nil {
		return fmt.Errorf("查 Bot %s 失败: %w", botID, err)
	}
	if !ok {
		return fmt.Errorf("没有 id 为 %s 的 Bot：先用 list_bots 查可用的 Bot", botID)
	}
	return nil
}

// **报错必须指引下一步**：模型看到"不在群里"才知道该把 Bot 拉进群，而不是
// 换个 Bot 瞎猜。模糊的"权限不足"会让它反复重试同一个错。
func (d *TicketToolDeps) checkTicketGroupMember(ctx context.Context, ticketID, botID string) error {
	if d.IsGroupMember == nil {
		return nil
	}
	row, err := d.Core.Get(ctx, ticketID)
	if err == nil && row != nil && strings.TrimSpace(row.GroupID) != "" {
		if d.IsGroupMemberByID == nil {
			return d.checkGroupMember(ctx, botID)
		}
		ok, err := d.IsGroupMemberByID(ctx, row.GroupID, botID)
		if err != nil {
			return fmt.Errorf("群成员校验失败: %w", err)
		}
		if !ok {
			return fmt.Errorf("Bot %s 不在本项目群内：只能派给本群成员，或先把该专家拉进群", botID)
		}
		return nil
	}
	return d.checkGroupMember(ctx, botID)
}

func (d *TicketToolDeps) checkGroupMember(ctx context.Context, botID string) error {
	if d.IsGroupMember == nil {
		return nil
	}
	ok, err := d.IsGroupMember(ctx, botID)
	if err != nil {
		return fmt.Errorf("群成员校验失败: %w", err)
	}
	if !ok {
		return fmt.Errorf("Bot %s 不在这个群里：群是项目边界，只能派给群成员。"+
			"先把 %s 拉进群，或改派给群内成员", botID, botID)
	}
	return nil
}

// --- Result 构造小工具（本包内复用，避免每处手拼 tool.Result）---------------

// okJSON 成功结果：输出结构化 JSON，便于模型稳定解析 ticket_id。
func okJSON(name string, v map[string]any) *tool.Result {
	b, err := json.Marshal(v)
	if err != nil {
		return failResult(name, err)
	}
	return &tool.Result{Tool: name, Success: true, Output: string(b)}
}

// assignBlockedReason 判断某个状态现在能不能派工；不能就给出「下一步只能做什么」。
//
// 这是状态机的硬事实，不是建议：这些状态下 status→assigned 在 transitions 表里
// 根本不存在，调用必然失败。提前返回可读理由，比让模型撞 "illegal transition"
// 后反复换 bot 重试省下十几轮 token（2026-12-07 实测）。
func assignBlockedReason(st ticket.Status) (string, bool) {
	switch st {
	case ticket.StatusPendingAcceptance:
		return "这张单已经做完了，在等用户验收（/accept 收下、/return 退回）。" +
			"不要重派：要重做请先 reroll_ticket 回 ready，或等用户退回后系统自动重派。", true
	case ticket.StatusRunning, ticket.StatusAssigned:
		return "这张单正在跑（已有人接），**不要重派**：重派会让两个 Worker 双跑烧两份钱。" +
			"要看进度用 get_ticket / list_tickets。", true
	case ticket.StatusDone:
		return "这张单已经验收完成，不需要再派。新需求请另开一张。", true
	case ticket.StatusCancelled:
		return "这张单已取消，不能再派。新需求请另开一张。", true
	case ticket.StatusWaitingHuman:
		return "这张单在等用户回答 Worker 的提问，答完会自动继续，不用重派。", true
	case ticket.StatusAwaitingRouter:
		return "这张单的 Worker 触限了，在等你决定续跑（不是重派）。", true
	case ticket.StatusDiscussing:
		return "这张单在讨论中（用户要求先聊）。要开工请用 /resume 恢复。", true
	case ticket.StatusStopped:
		return "这是已停止的常驻任务，重派不会恢复它。要恢复请重启它。", true
	case ticket.StatusBlocked:
		return "这张单阻塞在依赖上，先解决依赖（依赖就绪后会自动回 ready）。", true
	case ticket.StatusFailed:
		// 2026-12-07 事故：模型对同一张单反复 reroll→assign→failed，转 10 轮。
		// 提示必须说“重试上限”和“什么时候该放弃这张单”，否则它会把 reroll 当万能药。
		// 真实原因常常不在工单本身，而在“派给了一个跑不了的 Bot”——那 reroll 多少次都没用。
		return "这张单上次执行失败了。**先判断原因再决定**：" +
			"① 如果是 Bot 跑不了（unknown role / 工具缺失），reroll 没用——换一个 Bot 重派；" +
			"② 如果确实是执行出错（代码/环境问题），先 reroll_ticket 摇回 ready 再 assign，" +
			"但同一张单 reroll 超过 2 次仍失败就不要再试了，改为新建一张并把已知限制写进 task。", true
	}
	return "", false
}

// dispatchFailResult 派发阶段失败的返回。
//
// Category 的选择很关键——它决定了“会不会被算进连续校验拒绝”从而触发 loop guard：
//
//   - 永久性错误（unknown role、Bot 不存在）→ **execution_failed**，**不是**
//     validation_rejected。
//     2026-12-07 踩过这个坑：当时标成 validation_rejected 想着“让模型知道不能重试”，
//     结果它计入连续校验拒绝计数，5 次后 loop guard 把整个任务强退——
//     用户看到的是“卡了十几分钟最后变 error”。而这类错误靠改参数/换轮次永远修不好，
//     既不会自愈，也不应该“累计计数”：它只该被说清楚。
//   - 其他（连接失败等临时故障）→ 默认 execution_failed，可重试。
func dispatchFailResult(name string, err error) *tool.Result {
	msg := err.Error()
	if strings.Contains(msg, "unknown role") || strings.Contains(msg, "角色不存在") {
		return &tool.Result{
			Tool: name, Success: false,
			Error: "这个 Bot 没有可执行的运行时角色（" + msg + "），派了也跑不了。" +
				"**不要 reroll 重试**（重派多少次都一样）：换一个现有 Bot（list_bots 查），" +
				"或用 create_worker 重新造一个（新建时会同时注册角色）。",
			// 刻意不标 validation_rejected：那个类目会计入连续拒绝计数，
			// 攒到 5 次 loop guard 会强退整个任务（2026-12-07 事故）。
			Category: "execution_failed",
		}
	}
	return &tool.Result{Tool: name, Success: false, Error: "派发失败: " + msg}
}

// rejectResult 参数/前置校验拒绝。
// Category=validation_rejected：不计入"执行失败"连杀计数——模型改参数重试即可恢复。
func rejectResult(name, msg string) *tool.Result {
	return &tool.Result{
		Tool: name, Success: false, Error: msg,
		Category: "validation_rejected",
	}
}

// failResult 执行期失败（DB 错误、状态机拒绝等），按默认 execution_failed 计。
func failResult(name string, err error) *tool.Result {
	return &tool.Result{Tool: name, Success: false, Error: err.Error()}
}

// mustJSON 把值序列化成 JSON；失败退化成 null（仅供审计载荷，不值得中断主流程）。
func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("null")
	}
	return b
}

// sessionOf 决定工单归属的会话。
//
// 优先 ctx（Dispatch 时注入，见 registry 的 WithSessionID），回退显式绑定值。
// 顺序不能反：registry 是进程级单例，若显式值优先，所有会话的工单会串到一起。
func (d *TicketToolDeps) sessionOf(ctx context.Context) string {
	if sid := tool.SessionIDFromContext(ctx); sid != "" {
		return sid
	}
	return d.SessionID
}

// groupOf 决定工单的群归属。
//
// 与 sessionOf 同口径：ctx 优先（派发时按当前群注入），回退显式绑定。
// 空串=未挂群（老路径兼容）——此时派工不做群边界校验。
func (d *TicketToolDeps) groupOf(ctx context.Context) string {
	if gid := tool.GroupIDFromContext(ctx); gid != "" {
		return gid
	}
	return d.GroupID
}

// checkGroupMember 校验 Bot 在群里（派工边界）。未接线时跳过。
