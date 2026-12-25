package superagent

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
)

// GroupChatBackend 群聊工具的运行时后端（由 bootstrap 项目群运行时实现）。
type GroupChatBackend interface {
	// Speak 在指定群发一条消息并按 @ 规则触发投递与唤醒。
	Speak(ctx context.Context, in GroupSpeakInput) (*store.ProjectChatMessageRow, error)
	// History 读取群最近 limit 条消息（正序）。
	History(ctx context.Context, groupID string, limit int) ([]store.ProjectChatMessageRow, error)
	// Escalate 把群内解决不了的问题升级给路由（由路由问用户或拍板）。
	Escalate(ctx context.Context, groupID, fromBotID, question, reason string, pauseTicketIDs []string) (string, error)
	// FinishProject 宣布项目目标达成（仅 Lead 可调），写群公告并通知路由向用户交付总结。
	FinishProject(ctx context.Context, groupID, summary string) error
	// ResolveQuestion 确认一个未确认问题，并把因此暂停的工单恢复执行（Lead 或路由可调）。
	ResolveQuestion(ctx context.Context, questionID, resolution string) error
	// ResolveGroupForCtx 解析当前工具调用上下文所属的项目群 ID。
	ResolveGroupForCtx(ctx context.Context, explicitGroupID string) string
	// MembersOf 返回群成员列表（id -> name）。
	MembersOf(ctx context.Context, groupID string) ([]BotMemberInfo, error)
}

// GroupSpeakInput 一次群发言。
type GroupSpeakInput struct {
	GroupID     string
	SenderBotID string // 空 = 用户本人或系统
	SenderName  string
	SenderRole  string // user / lead / member / router / system
	Text        string
	// Mentions 被 @ 的目标：可以是 bot_id、Bot 名字，或 "@全体成员"/"all"。
	Mentions   []string
	MentionAll bool
	Kind       string
	TicketID   string
	ReplyToID  int64
	// Depth 讨论链深度（系统投递时递增，防止多 Bot 无限互 @）。
	Depth int
}

// BotMemberInfo 群成员展示信息。
type BotMemberInfo struct {
	BotID string `json:"bot_id"`
	Name  string `json:"name"`
	Role  string `json:"role"` // lead / member
}

// GroupChatToolDeps 群聊工具依赖。
type GroupChatToolDeps struct {
	Backend GroupChatBackend
}

// GroupChatTools 返回项目群沟通工具集：group_speak / group_history / escalate_to_router / project_finish。
func GroupChatTools(d *GroupChatToolDeps) []tool.Tool {
	return []tool.Tool{
		&groupSpeakTool{deps: d},
		&groupHistoryTool{deps: d},
		&escalateToRouterTool{deps: d},
		&projectFinishTool{deps: d},
		&resolveQuestionTool{deps: d},
	}
}

// ProjectGroupExtraTools 项目群自治专用、不进入普通路由 TicketTools 列表的工具（ticket_discuss）。
func ProjectGroupExtraTools(d *TicketToolDeps) []tool.Tool {
	return []tool.Tool{&ticketDiscussTool{deps: d}}
}

// --- group_speak ----------------------------------------------------------

type groupSpeakTool struct{ deps *GroupChatToolDeps }

func (t *groupSpeakTool) Name() string { return "group_speak" }
func (t *groupSpeakTool) Aliases() []string {
	return []string{"speak_in_group", "group_chat"}
}

func (t *groupSpeakTool) Description() string {
	return "在所属项目群里发一条消息（像微信群发言一样，群里所有成员都能在历史里看到）。" +
		"参数：text=要说的话（说人话、简洁有结论）；mentions=要 @ 的人名或 bot_id 数组（可空，被 @ 的人**必须回复**）；" +
		"mention_all=true 表示 @全体成员（所有成员都必须回复）；reply_to_id=回复哪条消息 id（可空）；" +
		"ticket_id=关联的工单 id（可空，会在群里显示成工单卡）。" +
		"纪律：被 @ 你的消息你必须用本工具回复；没 @ 你的消息与你相关时才回复，无关不要刷屏；问进度/要结论用 @，不要发无意义寒暄。"
}

func (t *groupSpeakTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"text":        {Type: "string", Description: "发言内容（简明扼要）"},
			"mentions":    {Type: "array", Items: &jsonschema.Schema{Type: "string"}, Description: "被 @ 的群成员名字或 bot_id（可空）"},
			"mention_all": {Type: "boolean", Description: "是否 @全体成员（所有成员必须回复）"},
			"reply_to_id": {Type: "integer", Description: "回复的群消息 id（可空）"},
			"ticket_id":   {Type: "string", Description: "关联工单 id（可空）"},
			"group_id":    {Type: "string", Description: "群 id（通常留空自动取当前群）"},
		},
		Required: []string{"text"},
	}
}

func (t *groupSpeakTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if t.deps == nil || t.deps.Backend == nil {
		return failResult(t.Name(), fmt.Errorf("项目群后端未接线"))
	}
	text := strings.TrimSpace(argString(args, "text"))
	if text == "" {
		return rejectResult(t.Name(), "text 不能为空：发言要有实际内容")
	}
	b := t.deps.Backend
	gid := b.ResolveGroupForCtx(ctx, argString(args, "group_id"))
	if gid == "" {
		return rejectResult(t.Name(), "当前不在项目群内，无法发群消息（请先关联项目群）")
	}
	// 识别发送者身份：运行时角色 bot:<id> 代表专家 Bot 本人；bot_router/meta 代表路由；其余为顶层。
	rid := tool.RoleIDFromContext(ctx)
	botID := ""
	name := "我"
	role := "member"
	if strings.HasPrefix(rid, "bot:") {
		botID = strings.TrimPrefix(rid, "bot:")
		if rows, err := b.MembersOf(ctx, gid); err == nil {
			for _, m := range rows {
				if m.BotID == botID {
					name = m.Name
					role = m.Role
					break
				}
			}
		}
		if name == "我" {
			name = botID
		}
	} else if rid == RouterRoleID || rid == "bot_router" || rid == "meta" {
		role = "router"
		name = "路由"
	}

	mentions := argStringSlice(args, "mentions")
	mentionAll := argBool(args, "mention_all")
	// 防「收到你的收到」无限回声链：纯确认/收到类发言（短且无问题、无新指令）自动不再 @ 别人。
	if IsPureAckSpeech(text) {
		mentions = nil
		mentionAll = false
	}
	in := GroupSpeakInput{
		GroupID:     gid,
		SenderBotID: botID,
		SenderName:  name,
		SenderRole:  role,
		Text:        text,
		Mentions:    mentions,
		MentionAll:  mentionAll,
		Kind:        "text",
		TicketID:    argString(args, "ticket_id"),
		ReplyToID:   int64(argInt(args, "reply_to_id", 0)),
	}
	m, err := b.Speak(ctx, in)
	if err != nil {
		return failResult(t.Name(), err)
	}
	return okJSON(t.Name(), map[string]any{
		"message_id": m.ID, "group_id": gid, "mention_all": m.MentionAll,
		"tip": "消息已发到群里。若你 @ 了别人，他们会收到通知并回复；他们的回复会出现在群里。若你还在执行中，请继续干你手上的活（别死等，除非你已经 ticket_discuss 暂停）。",
	})
}

// --- group_history --------------------------------------------------------

type groupHistoryTool struct{ deps *GroupChatToolDeps }

func (t *groupHistoryTool) Name() string      { return "group_history" }
func (t *groupHistoryTool) Aliases() []string { return []string{"read_group"} }

func (t *groupHistoryTool) Description() string {
	return "读取项目群最近的聊天记录（正序，含发言人、是否 @ 你/全体成员、关联工单）。参数：limit=条数（默认 20，最多 50）。"
}

func (t *groupHistoryTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"limit": {Type: "integer", Description: "条数（默认 20，最多 50）"},
		},
	}
}

func (t *groupHistoryTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if t.deps == nil || t.deps.Backend == nil {
		return failResult(t.Name(), fmt.Errorf("项目群后端未接线"))
	}
	gid := t.deps.Backend.ResolveGroupForCtx(ctx, "")
	if gid == "" {
		return rejectResult(t.Name(), "当前不在项目群内")
	}
	limit := argInt(args, "limit", 20)
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	rows, err := t.deps.Backend.History(ctx, gid, limit)
	if err != nil {
		return failResult(t.Name(), err)
	}
	lines := make([]string, 0, len(rows))
	for _, r := range rows {
		at := ""
		if r.MentionAll {
			at = "@全体成员 "
		}
		tag := ""
		if r.TicketID != "" {
			tag = " [" + r.TicketID + "]"
		}
		lines = append(lines, fmt.Sprintf("#%d %s：%s%s%s", r.ID, r.SenderName, at, r.Content, tag))
	}
	return okJSON(t.Name(), map[string]any{"count": len(lines), "messages": strings.Join(lines, "\n")})
}

// --- escalate_to_router ---------------------------------------------------

type escalateToRouterTool struct{ deps *GroupChatToolDeps }

func (t *escalateToRouterTool) Name() string      { return "escalate_to_router" }
func (t *escalateToRouterTool) Aliases() []string { return nil }

func (t *escalateToRouterTool) Description() string {
	return "当问题在项目群里讨论后仍无法确认、或涉及用户需求取舍/预算/范围变更时，把问题升级给路由（路由会询问用户或给出仲裁）。" +
		"参数：question=需要确认的问题（写清选项/利弊，方便用户快速拍板）；reason=为什么群里解决不了（可空）；" +
		"pause_ticket_ids=受这个问题影响、需要暂停等待确认的本群工单 id 数组（可空；只暂停这些单，其它工单照常推进）。"
}

func (t *escalateToRouterTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"question":         {Type: "string", Description: "需要用户/路由确认的问题（尽量给 2-3 个候选方案）"},
			"reason":           {Type: "string", Description: "群内讨论过的方案与分歧点"},
			"pause_ticket_ids": {Type: "array", Items: &jsonschema.Schema{Type: "string"}, Description: "需要暂停的相关工单 id 数组"},
		},
		Required: []string{"question"},
	}
}

func (t *escalateToRouterTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if t.deps == nil || t.deps.Backend == nil {
		return failResult(t.Name(), fmt.Errorf("项目群后端未接线"))
	}
	gid := t.deps.Backend.ResolveGroupForCtx(ctx, "")
	q := strings.TrimSpace(argString(args, "question"))
	if q == "" {
		return rejectResult(t.Name(), "question 不能为空：把需要确认的问题和候选选项写清楚")
	}
	rid := tool.RoleIDFromContext(ctx)
	botID := strings.TrimPrefix(rid, "bot:")
	if rid == RouterRoleID || rid == "meta" || rid == "bot_router" {
		botID = ""
	}
	qid, err := t.deps.Backend.Escalate(ctx, gid, botID, q, argString(args, "reason"), argStringSlice(args, "pause_ticket_ids"))
	if err != nil {
		return failResult(t.Name(), err)
	}
	return okJSON(t.Name(), map[string]any{
		"question_id": qid, "status": "escalated_to_router",
		"next": "问题已交给路由去问用户。受影响的工单若已暂停讨论（或刚被暂停），不要继续改动它们；可以先推进其它不受影响的任务，等用户在群里或路由会话给出答复。",
	})
}

// --- project_finish -------------------------------------------------------

type projectFinishTool struct{ deps *GroupChatToolDeps }

func (t *projectFinishTool) Name() string      { return "project_finish" }
func (t *projectFinishTool) Aliases() []string { return nil }

func (t *projectFinishTool) Description() string {
	return "【仅项目负责人 Lead 调用】确认项目所有工单已验收通过（done）且总目标达成后，宣布项目群完成并通知用户交付总结。" +
		"参数：summary=给用户的最终交付总结（怎么运行/玩、验收结论、关键产出文件路径）。"
}

func (t *projectFinishTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"summary": {Type: "string", Description: "最终交付总结"},
		},
		Required: []string{"summary"},
	}
}

func (t *projectFinishTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if t.deps == nil || t.deps.Backend == nil {
		return failResult(t.Name(), fmt.Errorf("项目群后端未接线"))
	}
	gid := t.deps.Backend.ResolveGroupForCtx(ctx, "")
	if gid == "" {
		return rejectResult(t.Name(), "当前不在项目群内")
	}
	summary := strings.TrimSpace(argString(args, "summary"))
	if summary == "" {
		return rejectResult(t.Name(), "summary 不能为空：写清最终交付物、运行方式和验收结论")
	}
	err := t.deps.Backend.FinishProject(ctx, gid, summary)
	if err != nil {
		return rejectResult(t.Name(), err.Error())
	}
	return okJSON(t.Name(), map[string]any{"status": "completed", "message": "项目已完成，总结已由系统自动发到群里并通知用户。请立即结束本轮，不要再调 group_speak 重复发送总结。"})
}

// --- resolve_question -----------------------------------------------------

type resolveQuestionTool struct{ deps *GroupChatToolDeps }

func (t *resolveQuestionTool) Name() string      { return "resolve_question" }
func (t *resolveQuestionTool) Aliases() []string { return nil }

func (t *resolveQuestionTool) Description() string {
	return "确认一个未确认问题并恢复相关工单执行。参数：question_id=问题 id（升级给路由的问题返回里有）；resolution=确认的结论。" +
		"系统会自动把该问题关联的「讨论中/暂停」工单切回执行中并通知执行者，同时把结论发到群里。"
}

func (t *resolveQuestionTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"question_id": {Type: "string", Description: "未确认问题 id（q_ 开头）"},
			"resolution":  {Type: "string", Description: "最终确认的结论"},
		},
		Required: []string{"question_id", "resolution"},
	}
}

func (t *resolveQuestionTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if t.deps == nil || t.deps.Backend == nil {
		return failResult(t.Name(), fmt.Errorf("项目群后端未接线"))
	}
	qid := strings.TrimSpace(argString(args, "question_id"))
	res := strings.TrimSpace(argString(args, "resolution"))
	if qid == "" || res == "" {
		return rejectResult(t.Name(), "question_id 和 resolution 都不能为空")
	}
	if err := t.deps.Backend.ResolveQuestion(ctx, qid, res); err != nil {
		return rejectResult(t.Name(), err.Error())
	}
	return okJSON(t.Name(), map[string]any{"resolved": true, "question_id": qid})
}

// IsPureAckSpeech 判断一段群发言是否是纯确认/收到/寒暄（不含新问题或新任务）。
// 用于切断「A：收到 → B：收到，加油 → A：谢谢 → …」这种典型微信回声链。
func IsPureAckSpeech(text string) bool {
	t := strings.TrimSpace(text)
	runes := []rune(t)
	if len(runes) == 0 || len(runes) > 90 {
		return false
	}
	if strings.ContainsAny(t, "?？") {
		return false
	}
	// 含明确新指令/行动要求的词则不视为纯确认
	for _, kw := range []string{"请", "立即", "马上", "现在", "修复", "改", "派", "开工", "交付", "核验", "验收标准", "注意", "必须", "bug", "缺陷"} {
		if strings.Contains(strings.ToLower(t), strings.ToLower(kw)) {
			// 「收到，我去修」「好的我按此改」这类带行动承诺的可以回，但若只是「收到按此执行」就不该再叫醒别人
			if strings.HasPrefix(t, "收到") || strings.HasPrefix(t, "好的") || strings.HasPrefix(t, "明白") || strings.HasPrefix(t, "确认") {
				// 继续往下检查是否只是表态
				continue
			}
			return false
		}
	}
	ackStarts := []string{"收到", "好的", "好", "明白", "确认收到", "同意", "没问题", "辛苦了", "谢谢", "感谢", "ok", "OK", "OKK", "了解"}
	for _, p := range ackStarts {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}
