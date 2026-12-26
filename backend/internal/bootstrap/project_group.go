package bootstrap

// project_group.go 项目群自治模式运行时（2026-12-26）。
//
// 实现 superagent.GroupChatBackend + superagent.ProjectGroupSetupBackend。
//
// 闭环（对照用户需求逐条落点）：
//  1. 通用专家跨项目复用：名册里找同名专家，找到就复用 bot_id 与既有职责；找不到才创建。
//     每个专家都挂上 group_speak / group_history / escalate_to_router / ticket_discuss 等群工具。
//  2. 项目群沟通而非事事走路由：专家在工单内/外用 group_speak 发消息，共享群历史；
//     被 @ 的 Bot 立即投递邮箱并按「必须回复」唤醒回话轮；未 @ 的 Bot 若正在跑任务收到可选邮箱提示，
//     空闲时不强行唤醒（防刷屏与多想），下次执行时会在种子简报里看到群历史。
//  3. 项目负责人 Lead：指定「项目负责人」Bot 做 Lead，挂载工单管理子集 + 群工具。
//     Lead 在群里自己拆工单、assign_ticket 派给专家；专家交付后系统自动往群里发交付消息并 @ Lead，
//     Lead 自行 review_ticket 验收或派独立验收专家复验，退回返工派回原专家（热驻记忆保留）。
//  4. 预防多想与待确认分流：
//     - 讨论话题回复深度有硬上限，超限自动在群里提示收敛并 @ Lead 拍板；
//     - escalate_to_router 创建 open 问题、把关联工单暂停为 discussing（底层只读硬门），
//       唤醒路由 ask_user 问用户；用户回答或 Lead 调 resolve_question 后恢复受影响工单；
//       其它未暂停工单继续并行执行不受影响。
//  5. 用户极少介入：正常进度群里自转；只有群解决不了或 Lead 宣布完成（project_finish）时才
//     通过路由与用户对齐。

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/domain/role"
	"github.com/blockmemory/agent/backend/internal/domain/subagent"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/model"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/superagent"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// 群工具名常量：注入所有项目群专家与 Lead 的工具面。
var projectGroupCommonTools = []string{"group_speak", "group_history", "escalate_to_router", "ticket_discuss"}

var projectGroupLeadTools = []string{
	"group_speak", "group_history", "escalate_to_router", "resolve_question",
	"project_finish", "ticket_discuss",
	"create_ticket", "assign_ticket", "list_tickets", "get_ticket", "update_ticket",
	"review_ticket", "reroll_ticket", "close_ticket", "ReadFile", "ListDir", "SearchInFiles", "RunCommand",
}

type expertPreset struct {
	Name        string
	Description string
	Duties      string
	Tools       []string
	Thinking    string
}

func standardExpertPresets() []expertPreset {
	baseBuild := []string{"ReadFile", "ListDir", "SearchInFiles", "WriteFile", "EditFile", "RunCommand", "HTTPGet", "ShowArtifact", "load_skill"}
	baseRO := []string{"ReadFile", "ListDir", "SearchInFiles", "RunCommand", "GitDiff", "GitStatus", "HTTPGet", "load_skill"}
	return []expertPreset{
		{
			Name: "项目负责人", Description: "项目群负责人：拆任务、派工单、协调群内讨论、把控质量与验收交付",
			Duties: "你是项目负责人（Lead），对项目总目标的达成与质量负全责。\n" +
				"- 你不亲自写大段业务代码（你的价值在拆任务、定验收标准、协调与裁决），动手由领域专家完成。\n" +
				"- 拆活粒度适中（单张单 1 位专家能端到端做完）。有依赖顺序的单别一口气全派，先派基础再派上层；互不干扰的模块或文件可以并行派不同专家。\n" +
				"- 专家交付报告会自动发到群里并 @ 你：你要么根据交付报告 review_ticket 验收，要么 create_ticket(purpose=acceptance) 建一张验收单派给「测试验收工程师」独立核验后再裁决开发单（验收单交付后同样在群里 @ 你，验收单不用 review_ticket，直接对原开发单 review_ticket）。\n" +
				"- 验收不通过（pass=false）：系统保留原专家并把工单退回 ready，你应立即 assign_ticket 派回原专家返工（它保留之前的上下文记忆）。\n" +
				"- 群里有人 @ 你必须回应（用 group_speak）。遇到大家讨论不出结论、或涉及用户需求取舍的问题：能用 resolve_question 拍板就自己拍板；需要用户决定的用 escalate_to_router 交路由问用户，并用 ticket_discuss(pause) 只暂停相关工单，其它活继续干。\n" +
				"- 所有工单 done 且总目标彻底达成后，调用 project_finish(summary) 宣布项目完成并交付给用户。",
			Tools: projectGroupLeadTools, Thinking: "medium",
		},
		{
			Name: "游戏开发工程师", Description: "通用游戏/前端工程开发：引擎、逻辑、玩法、UI 交互与测试实现",
			Duties: "通用游戏与前端工程师，跨项目复用。\n" +
				"- 按工单目标实现功能并自测（写可自动运行的测试脚本并用 RunCommand 实跑，不要口头声称通过）。\n" +
				"- 主动维护工作目录的 HANDOFF.md（改了哪些文件、接口约定、运行方式），方便其它专家协作。\n" +
				"- 需要与美术/验收同事对齐接口或资源格式时，用 group_speak @ 对方到项目群里沟通，不要闷头猜。",
			Tools: baseBuild, Thinking: "medium",
		},
		{
			Name: "美术工程师", Description: "通用美术/视觉设计：界面风格、配色、绘制/贴图资源与视觉体验打磨",
			Duties: "通用美术与视觉工程师，跨项目复用。\n" +
				"- 负责画面表现、UI 布局、配色、图标/精灵绘制、动画特效表现与视觉一致性。\n" +
				"- 若项目是纯代码绘制的（如 Canvas/SVG 游戏），通过封装绘制模块/样式交付，接口签名先在群里 @ 游戏开发工程师对齐再动手，避免接口不匹配。\n" +
				"- 修改公共文件前先 ReadFile 最新版本并用 EditFile 局部修改，不要整文件覆盖同事刚写的逻辑。",
			Tools: baseBuild, Thinking: "medium",
		},
		{
			Name: "测试验收工程师", Description: "通用 QA/验收：跑自动化测试、真实浏览器试玩/操作、找缺陷与出具验收结论",
			Duties: "通用测试与验收工程师，跨项目复用。\n" +
				"- 按工单验收标准逐项实测：跑测试脚本、用 RunCommand 跑校验，尽量用浏览器工具打开页面实测交互与截图。\n" +
				"- 纯验收任务绝不修改业务代码（只写 tests/ 下的验收脚本或 .bma/reports/ 报告），bug 写清现象/复现步骤/期望/实际/严重程度。\n" +
				"- 验收时限内完成核心核验就交报告，不要无限探索导致超时空转。",
			Tools: appendUniqueStr(baseRO, "WriteFile", "EditFile"), Thinking: "medium",
		},
	}
}

// projectGroupRuntime 项目群自治运行时。
type projectGroupRuntime struct {
	db      *sql.DB
	owner   string
	roster  bot.Roster
	roles   *role.Registry
	mf      *model.ModelFactory
	disp    *subagent.Dispatcher
	svc     *agent.ReactService
	core    *superagent.Core
	w       *superagentWiring
	presets []expertPreset
	toolReg *tool.Registry

	mu           sync.Mutex
	chainDepth   map[int64]int   // threadRoot msgID -> 已回复轮数（防多想硬上限）
	speakingInFl map[string]bool // groupID:botID -> 是否正有一轮群回话在派发（防瞬时连击重复唤醒）
}

func registerProjectGroupRuntime(
	ctx context.Context,
	db *sql.DB,
	owner string,
	roster bot.Roster,
	roleRegistry *role.Registry,
	modelFactory *model.ModelFactory,
	disp *subagent.Dispatcher,
	svc *agent.ReactService,
	toolRegistry *tool.Registry,
	w *superagentWiring,
) *projectGroupRuntime {
	if db == nil || svc == nil || w == nil || w.Core == nil || w.Deps == nil || toolRegistry == nil {
		return nil
	}
	if err := store.EnsureProjectChatSchema(ctx, db); err != nil {
		log.Printf("[project-group] ensure schema failed: %v", err)
		return nil
	}
	rt := &projectGroupRuntime{
		db: db, owner: owner, roster: roster, roles: roleRegistry, mf: modelFactory,
		disp: disp, svc: svc, core: w.Core, w: w,
		presets:      standardExpertPresets(),
		toolReg:      toolRegistry,
		chainDepth:   make(map[int64]int),
		speakingInFl: make(map[string]bool),
	}

	// 1) 注册群沟通工具 + setup_project_group。
	for _, tl := range superagent.GroupChatTools(&superagent.GroupChatToolDeps{Backend: rt}) {
		toolRegistry.Register(tl)
	}
	for _, tl := range superagent.ProjectGroupExtraTools(w.Deps) {
		toolRegistry.Register(tl)
	}
	toolRegistry.Register(superagent.ProjectGroupSetupTool(rt))
	pgToolExists = func(name string) bool { return toolRegistry.Has(name) }

	// 2) TicketToolDeps 项目群钩子：会话识别、群归属、默认 Lead、默认目录与群边界查询。
	isPG := func(c context.Context, sid string) bool {
		en, _, _ := rt.svc.ProjectGroupSessionInfo(sid)
		return en
	}
	w.Deps.IsProjectGroupSession = isPG
	w.Deps.IsGroupMemberByID = func(c context.Context, groupID, botID string) (bool, error) {
		return store.IsGroupMember(c, rt.db, groupID, botID)
	}
	w.Deps.ProjectGroupSessionGroup = func(c context.Context, sid string) string {
		r, err := store.GetProjectChatRoomBySession(c, rt.db, sid)
		if err != nil || r == nil {
			return ""
		}
		return r.GroupID
	}
	w.Deps.ProjectGroupSessionForGroup = func(c context.Context, gid string) string {
		r, err := store.GetProjectChatRoomByGroup(c, rt.db, gid)
		if err != nil || r == nil {
			return ""
		}
		return r.SessionID
	}
	w.Deps.ProjectGroupDefaultLead = func(c context.Context, sid string) string {
		r, err := store.GetProjectChatRoomBySession(c, rt.db, sid)
		if err != nil || r == nil {
			return ""
		}
		return r.LeadBotID
	}
	w.Deps.ProjectGroupDefaultWorkDir = func(c context.Context, sid string) string {
		r, err := store.GetProjectChatRoomBySession(c, rt.db, sid)
		if err != nil || r == nil {
			return ""
		}
		return r.WorkDir
	}
	w.Deps.ProjectGroupLeadLookup = func(c context.Context, gid string) (string, error) {
		r, err := store.GetProjectChatRoomByGroup(c, rt.db, gid)
		if err != nil || r == nil {
			return "", err
		}
		return r.LeadBotID, nil
	}

	// 3) 项目群工单的种子简报 + 交付/失败时自动在群里 @ Lead。
	w.Executor.ProjectGroupBriefFn = func(c context.Context, tk *store.TicketRow) string {
		return rt.projectBriefForTicket(c, tk)
	}
	w.Executor.ProjectGroupFinishHook = func(c context.Context, tk *store.TicketRow, status, summary, errText string) {
		rt.onTicketFinished(c, tk, status, summary, errText)
	}

	// 3.5) 补齐启动时因群工具/插件异步未就绪而漏注册的运行时角色。
	if roster != nil && roleRegistry != nil {
		_ = registerBotRoles(roster, roleRegistry, &botToolCatalog{reg: toolRegistry}, modelFactory)
		for _, spec := range roster.List() {
			if strings.TrimSpace(spec.Duties) == "" {
				continue
			}
			rt.ensureRoleToolsContainGroup(spec, toolRegistry)
		}
	}

	// 3.6) 派发与群回话时给项目群专家 scope 预挂浏览器实测插件工具（插件工具走 MountForScope 而非静态白名单）。
	w.Executor.ProjectGroupMountScopeFn = func(scope string) {
		rt.mountBrowserTools(scope)
	}

	// 4) 每轮给项目群路由会话注入「项目群纪律与当前群状态」尾部块。
	svc.SetProjectGroupBlockProvider(func(c context.Context, sid string) string {
		return rt.projectGroupBlock(c, sid)
	})

	// 5) 群内工单状态观察（discussing / 派工等信息即时入群，但避免刷屏：只发开工/暂停/恢复通知）。
	w.Core.SetStatusObserver(func(c context.Context, ev superagent.TicketStatusEvent) {
		rt.onTicketStatus(c, ev)
	})

	log.Printf("[project-group] 项目群自治运行时已接线（群工具 + setup_project_group + Lead 验收闭环 + 看门狗）")
	go rt.runWatchdog(ctx)
	return rt
}

// --- 辅助：Bot 与角色注册 -------------------------------------------------

// ensureBotWithTools 确保某名字的 Bot 存在且拥有指定工具面（已存在则合并缺失群工具并注册运行时角色）。
func (rt *projectGroupRuntime) ensureBotWithTools(ctx context.Context, name, desc, duties string, tools []string, thinking string) (string, error) {
	name = strings.TrimSpace(name)
	// 所有项目群专家统一具备群协作工具；若本机有 ui_preview 浏览器插件，顺带挂上实测工具。
	tools = mergeStrings(tools, projectGroupCommonTools)
	// 1. 同名已存在 → 复用并补齐群工具与运行时角色。
	rows, err := store.ListBots(ctx, rt.db, rt.owner)
	if err != nil {
		return "", err
	}
	var existingID string
	for _, r := range rows {
		if strings.TrimSpace(r.Name) == name && !strings.HasPrefix(r.ID, "bot_retired_") {
			existingID = r.ID
			break
		}
	}
	if existingID != "" {
		spec, ok := rt.roster.Get(existingID)
		if ok && spec != nil {
			sp := *spec
			sp.Tools = mergeStrings(sp.Tools, tools)
			if err := rt.registerSpecRole(ctx, sp); err != nil {
				return "", err
			}
			if err := rt.persistBotSpec(ctx, sp); err != nil {
				return "", err
			}
			rt.roster.Put(sp)
		}
		return existingID, nil
	}

	// 2. 不存在 → 新建长期通用 Bot。
	spec := bot.BotSpec{
		ID: "bot_" + randHex8(), Owner: rt.owner, Name: name, Avatar: "domain",
		Description: desc, Duties: duties,
		Tools:    mergeStrings(tools, []string{"send_message", "ReadMedia", "list_skills"}),
		Thinking: thinking, Enabled: true,
	}
	if err := rt.registerSpecRole(ctx, spec); err != nil {
		return "", err
	}
	if err := rt.persistBotSpec(ctx, spec); err != nil {
		return "", err
	}
	rt.roster.Put(spec)
	return spec.ID, nil
}

func (rt *projectGroupRuntime) registerSpecRole(ctx context.Context, spec bot.BotSpec) error {
	if rt.roles == nil {
		return nil
	}
	base := rt.roles.Get(bot.BaseRoleID)
	if base == nil {
		return fmt.Errorf("基础角色 %q 不存在", bot.BaseRoleID)
	}
	// 工具目录 = 注册表存在的工具（含插件工具，插件可见性在运行期硬门另判）。
	d, err := spec.RoleFor(base, bot.ToolCatalogFunc(func(name string) bool {
		return toolRegistryHas(rt, name)
	}))
	if err != nil {
		return err
	}
	// 允许 Bot 的运行时父级：bot_router（Meta 角色）统一派发。
	d.Parents = appendUniqueStr(d.Parents, superagent.RouterRoleID, "bot_router", "meta")
	if rt.roles.Get(d.ID) == nil {
		if err := rt.roles.Register(d); err != nil {
			return err
		}
	} else {
		_ = rt.roles.Replace(d)
	}
	if rt.mf != nil {
		rt.mf.RegisterDynamicModelConfig(d.ID, d.ModelConfig)
		rt.mf.RegisterBotModelProfile(d.ID, model.BotProfile{
			BotID: spec.ID, Name: spec.Name, Duties: spec.Duties,
			Auto: spec.ModelID == "" || spec.ModelID == bot.ModelAuto,
		})
	}
	return nil
}

// 通过工具注册表判断工具是否存在（含插件工具名映射）。
var pgToolExists func(name string) bool

func toolRegistryHas(rt *projectGroupRuntime, name string) bool {
	if pgToolExists != nil {
		return pgToolExists(name)
	}
	return true
}

func (rt *projectGroupRuntime) persistBotSpec(ctx context.Context, spec bot.BotSpec) error {
	row := store.BotSpecToRow(store.BotSpecInput{
		ID: spec.ID, Owner: spec.Owner, Name: spec.Name, Avatar: spec.Avatar,
		Persona: spec.Persona, Duties: spec.Duties, Description: spec.Description,
		Tools: spec.Tools, Skills: spec.Skills, ModelID: spec.ModelID,
		Thinking: spec.Thinking, Temperature: spec.Temperature,
		WallClockMin: spec.WallClockMin, MaxParallel: spec.MaxParallel,
		AskBudget: spec.AskBudget, Builtin: spec.Builtin, Enabled: spec.Enabled,
	})
	return store.UpsertBot(ctx, rt.db, row)
}

// --- GroupChatBackend 实现 ------------------------------------------------

// ResolveGroupForCtx 解析当前调用所在的项目群 ID：
// 顺序 = ctx GroupID（若是项目群）→ 会话绑定的项目群 → 该 Bot 最近活跃的项目群。
func (rt *projectGroupRuntime) ResolveGroupForCtx(ctx context.Context, explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return strings.TrimSpace(explicit)
	}
	if gid := strings.TrimSpace(tool.GroupIDFromContext(ctx)); gid != "" {
		return gid
	}
	sid := tool.SessionIDFromContext(ctx)
	if sid != "" {
		if r, err := store.GetProjectChatRoomBySession(ctx, rt.db, sid); err == nil && r != nil {
			return r.GroupID
		}
	}
	// Lead 热驻槽跨任务时 session_id 可能仍是旧的，但 ctx.GroupID 在 runDomainTaskWithContext 已注入；
	// 若 bot 本人只有一个活跃项目群，兜底查它的成员关系。
	if cb := callerBotIDFromCtx(ctx); cb != "" {
		if g, err := rt.findOnlyActiveGroupForBot(ctx, cb); err == nil {
			return g
		}
	}
	return ""
}

func callerBotIDFromCtx(ctx context.Context) string {
	rid := tool.RoleIDFromContext(ctx)
	if strings.HasPrefix(rid, "bot:") {
		return strings.TrimPrefix(rid, "bot:")
	}
	return ""
}

func (rt *projectGroupRuntime) findOnlyActiveGroupForBot(ctx context.Context, botID string) (string, error) {
	rows, err := rt.db.QueryContext(ctx, `SELECT gm.group_id FROM bot_group_members gm JOIN project_chat_rooms r ON r.group_id=gm.group_id WHERE gm.bot_id=$1 AND gm.left_at IS NULL AND r.status='active' ORDER BY r.updated_at DESC LIMIT 2`, botID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 1 {
		return ids[0], nil
	}
	return "", nil
}

func (rt *projectGroupRuntime) MembersOf(ctx context.Context, groupID string) ([]superagent.BotMemberInfo, error) {
	rows, err := store.ListGroupMembers(ctx, rt.db, groupID)
	if err != nil {
		return nil, err
	}
	out := []superagent.BotMemberInfo{}
	for _, m := range rows {
		b, ok, _ := store.GetBot(ctx, rt.db, m.BotID)
		if !ok || b == nil {
			continue
		}
		roleStr := "member"
		if m.MemberRole == "lead" || b.ID == rt.roomLead(ctx, groupID) {
			roleStr = "lead"
		}
		out = append(out, superagent.BotMemberInfo{BotID: b.ID, Name: b.Name, Role: roleStr})
	}
	return out, nil
}

func (rt *projectGroupRuntime) roomLead(ctx context.Context, groupID string) string {
	r, _ := store.GetProjectChatRoomByGroup(ctx, rt.db, groupID)
	if r == nil {
		return ""
	}
	return r.LeadBotID
}

func (rt *projectGroupRuntime) History(ctx context.Context, groupID string, limit int) ([]store.ProjectChatMessageRow, error) {
	return store.ListProjectChatMessages(ctx, rt.db, groupID, 0, 0, limit)
}

// Speak 写入群消息并执行 @ 分发与群流通知。
func (rt *projectGroupRuntime) Speak(ctx context.Context, in superagent.GroupSpeakInput) (*store.ProjectChatMessageRow, error) {
	if strings.TrimSpace(in.GroupID) == "" {
		return nil, fmt.Errorf("group_id 不能为空")
	}
	// 解析 mentions（名字 / bot_id / "@全体成员"）到 bot_id。
	members, err := rt.MembersOf(ctx, in.GroupID)
	if err != nil {
		return nil, err
	}
	mentionSet := map[string]bool{}
	mentionAll := in.MentionAll
	for _, m := range in.Mentions {
		s := strings.TrimSpace(m)
		if s == "" {
			continue
		}
		if s == "all" || s == "@all" || s == "@全体成员" || s == "@所有人" || s == "全体成员" || s == "所有人" {
			mentionAll = true
			continue
		}
		matched := resolveMemberName(members, s)
		for _, id := range matched {
			mentionSet[id] = true
		}
	}
	// 文本内嵌的 @名字 解析（仅针对真人/Bot 发言；系统播报文案里出现 @某人 只是描述，不触发唤醒）。
	var textMentions []string
	if in.SenderRole != "system" {
		textMentions = extractAtTokens(in.Text)
	}
	for _, s := range textMentions {
		if s == "全体成员" || s == "所有人" || s == "all" {
			mentionAll = true
			continue
		}
		for _, id := range resolveMemberName(members, s) {
			mentionSet[id] = true
		}
	}
	ids := []string{}
	for id := range mentionSet {
		// 自己 @ 自己无意义
		if id != in.SenderBotID {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 && !mentionAll {
		in.MentionAll = false
	}
	mentionsJSON, _ := json.Marshal(ids)
	// 发言幂等：同一 Bot 最近 5 条发言里已有前 60 字完全相同的消息，视为重复回声，直接返回旧消息不再落库/唤醒。
	if in.SenderBotID != "" && (in.SenderRole == "member" || in.SenderRole == "lead") {
		recent, _ := rt.History(ctx, in.GroupID, 12)
		prefix := []rune(in.Text)
		if len(prefix) > 60 {
			prefix = prefix[:60]
		}
		checked := 0
		for i := len(recent) - 1; i >= 0 && checked < 5; i-- {
			r := recent[i]
			if r.SenderBotID != in.SenderBotID || r.SenderRole != in.SenderRole {
				continue
			}
			checked++
			rp := []rune(r.Content)
			if len(rp) > 60 {
				rp = rp[:60]
			}
			if string(rp) == string(prefix) && time.Since(r.CreatedAt) < 3*time.Minute {
				return &r, nil
			}
		}
	}
	m := &store.ProjectChatMessageRow{
		Owner: rt.owner, GroupID: in.GroupID,
		SenderBotID: in.SenderBotID, SenderName: orDefaultStr(in.SenderName, "系统"), SenderRole: orDefaultStr(in.SenderRole, "member"),
		Content: in.Text, Mentions: mentionsJSON, MentionAll: mentionAll,
		Kind: orDefaultStr(in.Kind, "text"), TicketID: in.TicketID, ReplyToID: in.ReplyToID,
	}
	if err := store.InsertProjectChatMessage(ctx, rt.db, m); err != nil {
		return nil, err
	}

	// 同步往关联路由会话发一条 project_chat 实时事件（供 SSE 实时刷新前端群聊流，不进模型消息体避免刷屏）。
	rt.forwardChatEvent(ctx, m)

	// 用户/路由发言不算 Bot 讨论链深度；Bot 发言则计算话题链轮数（防多想）。
	if in.SenderRole == "member" || in.SenderRole == "lead" {
		root := m.ID
		if m.ReplyToID > 0 {
			root = m.ReplyToID
		}
		round := rt.bumpChain(root)
		// 单个话题链超过 8 轮且仍在互 @ → 自动降级为系统提示，提醒收敛或交 Lead 拍板，停止继续扩散唤醒链。
		if round >= 8 {
			go rt.postSystemNotice(context.Background(), in.GroupID,
				fmt.Sprintf("讨论话题 #%d 已进行 %d 轮，为避免无限空转请负责人拍板收敛；若确需用户取舍请用 escalate_to_router。", root, round))
			if leadID := rt.roomLead(context.Background(), in.GroupID); leadID != "" && leadID != in.SenderBotID {
				go rt.deliverToBot(context.Background(), in.GroupID, leadID, m, true)
			}
			return m, nil
		}
	}

	// 异步分发（不阻塞 group_speak 工具返回）。
	go rt.dispatchMentions(context.WithoutCancel(ctx), in.GroupID, m, ids, mentionAll)
	return m, nil
}

func (rt *projectGroupRuntime) bumpChain(root int64) int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.chainDepth[root]++
	return rt.chainDepth[root]
}

func (rt *projectGroupRuntime) forwardChatEvent(ctx context.Context, m *store.ProjectChatMessageRow) {
	r, err := store.GetProjectChatRoomByGroup(ctx, rt.db, m.GroupID)
	if err != nil || r == nil || r.SessionID == "" {
		return
	}
	detail, _ := json.Marshal(map[string]any{
		"message_id": m.ID, "group_id": m.GroupID,
		"sender_bot_id": m.SenderBotID, "sender_name": m.SenderName, "sender_role": m.SenderRole,
		"content": m.Content, "mentions": m.Mentions, "mention_all": m.MentionAll,
		"kind": m.Kind, "ticket_id": m.TicketID, "reply_to_id": m.ReplyToID,
		"created_at": m.CreatedAt.Format(time.RFC3339),
	})
	_ = rt.svc.AppendProjectChatEvent(ctx, r.SessionID, m.SenderName+": "+firstRunes(m.Content, 80), string(detail))
}

// dispatchMentions 投递规则（核心微信群语义）：
//   - mention_all：除发送者外的所有群成员全部投递 required=true 并唤醒回话；
//   - 被显式 @ 的成员：投递 required=true（必须回复）并唤醒回话；
//   - 未被 @ 的成员：如果在跑工单则投一封可选邮箱消息（下一轮 drain 看到，觉得相关才回），空闲则不唤醒。
func (rt *projectGroupRuntime) dispatchMentions(ctx context.Context, groupID string, m *store.ProjectChatMessageRow, mentionIDs []string, mentionAll bool) {
	mentioned := map[string]bool{}
	for _, id := range mentionIDs {
		mentioned[id] = true
	}
	members, err := rt.MembersOf(ctx, groupID)
	if err != nil {
		return
	}
	for _, mem := range members {
		if mem.BotID == m.SenderBotID {
			continue
		}
		if mentionAll || mentioned[mem.BotID] {
			rt.deliverToBot(ctx, groupID, mem.BotID, m, true)
		} else {
			// 未 @ 的也看得见：投递可选邮箱提示（运行中的实例下一轮 drain 会看到并选择性回复；
			// 空闲实例只在槽忙时收到，不强制唤醒）。
			rt.notifyOptionalGroupMessage(ctx, groupID, mem.BotID, m)
		}
	}
}

// deliverToBot 给某成员投递「必须回复」群消息：
//  1. 正在跑任务（dispatch.running / 工单 running 的最近 attempt）：邮箱 MsgRequest + poke，下一轮 drain 必见；
//  2. 热驻槽空闲：唤醒热驻槽处理群消息回话轮；
//  3. 槽不存在或刚启动失败：派发一个独立热驻回话轮（DispatchGroupTurn，不绑定工单）。
func (rt *projectGroupRuntime) deliverToBot(ctx context.Context, groupID, targetBotID string, m *store.ProjectChatMessageRow, required bool) {
	if rt.disp == nil {
		return
	}
	// 防止同一目标在极短时间窗内被多条消息重复拉起多个回话任务：串行合并投递。
	key := groupID + ":" + targetBotID
	rt.mu.Lock()
	inFlight := rt.speakingInFl[key]
	rt.speakingInFl[key] = true
	rt.mu.Unlock()
	if inFlight {
		// 仍投一封邮箱，确保正在跑的那轮回话能看到新消息；不再另起回话轮。
		rt.injectMail(groupID, targetBotID, m, required)
		return
	}
	defer func() {
		rt.mu.Lock()
		delete(rt.speakingInFl, key)
		rt.mu.Unlock()
	}()

	r, err := store.GetProjectChatRoomByGroup(ctx, rt.db, groupID)
	if err != nil || r == nil {
		return
	}
	members, _ := rt.MembersOf(ctx, groupID)
	memName := botNameFromMembers(members, targetBotID)
	hist, _ := rt.History(ctx, groupID, 12)
	histText := formatGroupHistory(hist, targetBotID)
	prompt := buildGroupReplyPrompt(r, groupID, memName, targetBotID, m, histText, required)

	// ① 正在执行中（在 d.running 里）：邮箱注入即可，下一轮 drain 看到。
	//    通过槽状态判断（槽键 = botID@projectKey）。
	slotKey := rt.slotKeyForBot(groupID, targetBotID, r.WorkDir)
	slotState := rt.disp.SlotStatusByKey(slotKey)
	// 若工单模式正在跑但槽键不同（例如第一次未用槽时）：兜底检查它是否有 running 工单，有则投邮箱。
	if slotState == "running" {
		rt.injectMail(groupID, targetBotID, m, required)
		return
	}
	// 如果该 Bot 有正在 running 的工单（非热驻槽路径或尚未入槽），也优先走邮箱注入（避免双实例同时写盘）。
	if rt.botHasRunningTicket(ctx, groupID, targetBotID) {
		rt.injectMail(groupID, targetBotID, m, required)
		return
	}

	// ② 槽空闲：先投邮箱再唤醒槽去读邮箱，或直接把任务文本交给空闲槽。
	rt.injectMail(groupID, targetBotID, m, required)
	if slotState == "idle" {
		woken, werr := rt.disp.WakeHotSlotByKeyForGroup(ctx, slotKey, r.SessionID, groupID, r.WorkDir, prompt)
		if werr == nil && woken {
			return
		}
		// busy / 树状态失步：不直接丢弃，落到下面 DispatchGroupTurn 尝试入队或冷回话兜底。
	}

	// ③ 没有槽（专家第一次被 @ 或槽被 TTL 回收）：起一个非工单热驻回话轮。
	spec, ok := rt.roster.Get(targetBotID)
	roleID := ""
	if ok {
		roleID = spec.RuntimeRoleID()
	}
	if roleID == "" || rt.roles.Get(roleID) == nil {
		roleID = "bot:" + targetBotID
	}
	rt.mountBrowserTools(slotKey)
	_, err = rt.disp.DispatchGroupTurn(ctx, roleID, orDefaultStr(memName, targetBotID), prompt, slotKey, r.SessionID, r.WorkDir, groupID, 8)
	rt.mountBrowserTools(slotKey)
	if err != nil {
		log.Printf("[project-group] DispatchGroupTurn bot=%s group=%s slot 复用失败(%v)，尝试一次性冷回话兜底", targetBotID, groupID, err)
		// 兜底：不绑槽键冷起一个独立回话 Agent（仍带 bot:<id> 角色与邮箱），保证被 @ 必回。
		_, cerr := rt.disp.DispatchGroupTurn(ctx, roleID, orDefaultStr(memName, targetBotID), prompt, "", r.SessionID, r.WorkDir, groupID, 8)
		if cerr != nil {
			log.Printf("[project-group] 冷回话兜底也失败 bot=%s: %v（邮件已入邮箱）", targetBotID, cerr)
		}
	}
}

func (rt *projectGroupRuntime) injectMail(groupID, botID string, m *store.ProjectChatMessageRow, required bool) {
	// 热驻槽里的 agent.name = 槽键（botID@projectKey），必须也投递到这个地址才能被槽内循环 drain 到。
	slotKey := rt.slotKeyForBot(groupID, botID, "")
	subject := fmt.Sprintf("项目群消息：%s", firstRunes(m.Content, 30))
	body := fmt.Sprintf("项目群成员 %s（#%d）%s：\n%s\n\n回复方式：请用 group_speak(text=..., mentions=[%s]) 发回项目群里（不要用 send_message 回复 group-room）。",
		m.SenderName, m.ID, map[bool]string{true: "@了你，必须回复", false: "发了一条消息（未 @ 你）"}[required], m.Content, m.SenderName)
	ids := append(rt.dispAgentIDsForBot(botID), slotKey)
	seen := map[string]bool{}
	for _, aid := range ids {
		if seen[aid] {
			continue
		}
		seen[aid] = true
		_ = rt.disp.InjectGroupMessage(aid, m.SenderName, subject, body, required)
	}
}

func (rt *projectGroupRuntime) notifyOptionalGroupMessage(ctx context.Context, groupID, targetBotID string, m *store.ProjectChatMessageRow) {
	// 未 @ 的成员：
	//   - 若正在执行工单/循环 → 邮箱轻提示（下一轮 drain 选择性回复）；
	//   - 若空闲 → 不主动唤醒（防刷屏/多想），群历史会在它下次被派活时通过简报呈现。
	if rt.botHasRunningTicket(ctx, groupID, targetBotID) {
		rt.injectMail(groupID, targetBotID, m, false)
	}
}

// dispAgentIDsForBot 找出该 Bot 当前在内存中可 drain 邮箱的实例 agent_id。
// 优先热驻槽 ID（botID@projectKey）；若有正在跑的工单 attempt.agent_id 也一并注入。
func (rt *projectGroupRuntime) dispAgentIDsForBot(botID string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	// 查运行中工单最近 attempt 的 agent_id
	rows, err := store.ListTickets(context.Background(), rt.db, store.ListTicketsFilter{Limit: 200})
	if err == nil {
		for _, tk := range rows {
			if tk.BotID != botID {
				continue
			}
			if st := ticket.Status(tk.Status); st != ticket.StatusRunning && st != ticket.StatusDiscussing {
				continue
			}
			atts, _ := store.ListTicketAttempts(context.Background(), rt.db, tk.ID)
			if len(atts) > 0 && atts[0].AgentID != "" {
				add(atts[0].AgentID)
			}
		}
	}
	return out
}

func (rt *projectGroupRuntime) botHasRunningTicket(ctx context.Context, groupID, botID string) bool {
	rows, err := store.ListTickets(ctx, rt.db, store.ListTicketsFilter{GroupID: groupID, BotID: botID, Limit: 20})
	if err != nil {
		return false
	}
	for _, r := range rows {
		if st := ticket.Status(r.Status); st == ticket.StatusRunning || st == ticket.StatusAssigned {
			return true
		}
	}
	return false
}

func (rt *projectGroupRuntime) slotKeyForBot(groupID, botID, workDir string) string {
	wd := workDir
	if room, err := store.GetProjectChatRoomByGroup(context.Background(), rt.db, groupID); err == nil && room != nil && room.WorkDir != "" {
		wd = room.WorkDir
	}
	return superagent.ProjectGroupSlotKey(botID, wd)
}

// --- Escalate / ResolveQuestion / FinishProject ---------------------------

// Escalate 群聊解决不了的问题交路由问用户：
//  1. 写 open 问题记录并暂停受影响工单（discussing，其它单不动）；
//  2. 在群里发系统通知告知问题与暂停范围；
//  3. 唤醒路由会话（非无人值守，可用 ask_user 问用户）；
//  4. 用户直接在项目群回复消息时，路由或 Lead 会把结论写回并调 resolve_question 恢复工单。
func (rt *projectGroupRuntime) Escalate(ctx context.Context, groupID, fromBotID, question, reason string, pauseTicketIDs []string) (string, error) {
	room, err := store.GetProjectChatRoomByGroup(ctx, rt.db, groupID)
	if err != nil || room == nil {
		return "", fmt.Errorf("项目群不存在: %s", groupID)
	}
	qid := "q_" + randHex8()
	paused := []string{}
	for _, tid := range pauseTicketIDs {
		tk, err := rt.core.Get(ctx, tid)
		if err != nil || tk == nil || tk.GroupID != groupID {
			continue
		}
		if st := ticket.Status(tk.Status); st == ticket.StatusRunning || st == ticket.StatusAssigned {
			_, terr := rt.core.Transition(ctx, superagent.TransitionRequest{
				TicketID: tid, To: ticket.StatusDiscussing, Actor: ticket.ActorRouter,
				ActorID: "project_group", Note: "因待用户确认问题暂停讨论：" + firstRunes(question, 120),
			})
			if terr == nil {
				paused = append(paused, tid)
			}
		}
	}
	pausedJSON, _ := json.Marshal(paused)
	if err := store.InsertProjectOpenQuestion(ctx, rt.db, store.ProjectOpenQuestionRow{
		ID: qid, Owner: rt.owner, GroupID: groupID, AskedByBotID: fromBotID,
		Question: question + firstNonEmpty("\n补充说明：", reason, ""), Scope: "router", PausedTicketIDs: pausedJSON,
	}); err != nil {
		return "", err
	}

	notice := fmt.Sprintf("【待确认问题 %s】已升级给路由向用户提问：%s\n", qid, question)
	if len(paused) > 0 {
		notice += fmt.Sprintf("已暂停受影响工单：%s（讨论中只读，不会乱改代码）；其它工单照常推进。\n", strings.Join(paused, "、"))
	} else {
		notice += "未暂停其它工单，可继续推进的任务照常进行。\n"
	}
	notice += "用户答复后：Lead 或路由调用 resolve_question(question_id, resolution) 确认并自动恢复暂停工单。"
	_, _ = rt.Speak(ctx, superagent.GroupSpeakInput{
		GroupID: groupID, SenderBotID: "", SenderName: "系统提示", SenderRole: "system",
		Text: notice, Kind: "question",
	})

	// 往路由会话写一条升级消息（system 消息供路由 LLM 读到 + 事件展示），并唤醒路由问用户。
	wakeInput := fmt.Sprintf("【项目群升级求助】群 %s 里有一个问题讨论后无法确认，需要你向用户确认：\n问题 ID：%s\n问题内容：%s\n%s\n\n请立即使用 ask_user 向用户提问（把选项讲清楚）。拿到用户答复后：\n1. 调用 resolve_question(question_id=%q, resolution=用户结论) 恢复暂停工单；\n2. 再用 group_speak(group_id=%q, text=结论) 把结论同步到项目群。", groupID, qid, question, reason, qid, groupID)
	// 用路由唤醒接口（支持 completed → running）
	if !rt.svc.WakeProjectGroupRouter(room.SessionID, wakeInput) {
		// 正在 running 的路由会把 wakeInput 存不下：兜底直接 append system 消息进路由会话供下轮读到。
		_ = rt.svc.AppendGroupNotice(ctx, room.SessionID, wakeInput)
	}
	return qid, nil
}

// ResolveQuestion 确认问题并恢复暂停工单。
func (rt *projectGroupRuntime) ResolveQuestion(ctx context.Context, questionID, resolution string) error {
	if strings.TrimSpace(questionID) == "" || strings.TrimSpace(resolution) == "" {
		return fmt.Errorf("question_id 和 resolution 不能为空")
	}
	var qid, gid string
	var pausedRaw []byte
	err := rt.db.QueryRowContext(ctx, `SELECT id, group_id, paused_ticket_ids FROM project_chat_questions WHERE id=$1 AND status='open'`, questionID).Scan(&qid, &gid, &pausedRaw)
	if err != nil {
		return fmt.Errorf("未找到处于未确认状态的问题 %s（可能已被解决）", questionID)
	}
	if err := store.ResolveProjectOpenQuestion(ctx, rt.db, qid, resolution); err != nil {
		return err
	}
	var pausedIDs []string
	_ = json.Unmarshal(pausedRaw, &pausedIDs)
	resumed := []string{}
	for _, tid := range pausedIDs {
		tk, err := rt.core.Get(ctx, tid)
		if err != nil || tk == nil || ticket.Status(tk.Status) != ticket.StatusDiscussing {
			continue
		}
		// discussing → running（既有状态机边）
		_, terr := rt.core.Transition(ctx, superagent.TransitionRequest{
			TicketID: tid, To: ticket.StatusRunning, Actor: ticket.ActorRouter,
			ActorID: "project_group_resolve", Note: "问题已确认，恢复执行：" + firstRunes(resolution, 150),
		})
		if terr == nil {
			resumed = append(resumed, tid)
		}
	}
	_, _ = rt.Speak(ctx, superagent.GroupSpeakInput{
		GroupID: gid, SenderBotID: "", SenderName: "系统提示", SenderRole: "system",
		Text: fmt.Sprintf("【问题已确认 %s】结论：%s\n已恢复工单：%s", qid, resolution, strings.Join(resumed, "、")),
		Kind: "decision",
	})
	return nil
}

// FinishProject Lead 宣布项目完成。
func (rt *projectGroupRuntime) FinishProject(ctx context.Context, groupID, summary string) error {
	room, err := store.GetProjectChatRoomByGroup(ctx, rt.db, groupID)
	if err != nil || room == nil {
		return fmt.Errorf("项目群不存在")
	}
	if room.Status == "completed" {
		return fmt.Errorf("该项目群已宣布过完成，不要重复 project_finish")
	}
	// 硬校验：还有 running / pending_acceptance 的非验收单时不允许提前收工。
	tks, err := store.ListTickets(ctx, rt.db, store.ListTicketsFilter{GroupID: groupID, Limit: 200})
	if err == nil {
		var unfinished []string
		for _, t := range tks {
			if ticket.Status(t.Status) == ticket.StatusDone || ticket.Status(t.Status) == ticket.StatusCancelled {
				continue
			}
			// 项目群允许非验收的 done 单未清空时报错；对验收单要求也 done 更干净。
			unfinished = append(unfinished, t.ID+"("+t.Status+")")
		}
		if len(unfinished) > 0 {
			return fmt.Errorf("还有未完成或未验收的工单，不能 project_finish：%s。请先 review_ticket 验收或处理掉它们。", strings.Join(unfinished, "、"))
		}
	}
	_ = store.UpdateProjectChatRoomStatus(ctx, rt.db, groupID, "completed", summary)
	if err := rt.svc.SetProjectGroupMode(ctx, room.SessionID, true, groupID, room.LeadBotID); err == nil {
		// 保持群可读；状态在表里为 completed。
	}
	// 群里发最终公告。
	_, _ = rt.Speak(ctx, superagent.GroupSpeakInput{
		GroupID: groupID, SenderBotID: room.LeadBotID, SenderName: "项目负责人", SenderRole: "lead",
		Text: "【项目完成】\n" + summary, Kind: "notice",
	})
	// 通知用户（写路由会话 assistant 气泡 + 事件）。
	detail, _ := json.Marshal(map[string]any{
		"brief": firstRunes(summary, 120), "tone": "normal", "group_id": groupID, "project_finished": true,
	})
	_ = rt.svc.AppendRouterReply(ctx, room.SessionID, "【项目完成·负责人交付】\n"+summary, string(detail))
	rt.svc.MarkProjectGroupCompleted(ctx, room.SessionID)
	return nil
}

// --- Setup：建群、配专家、任命 Lead、启动拆活 -------------------------------

func (rt *projectGroupRuntime) Setup(ctx context.Context, sessionID, name, goal, workDir string, expertRoles []string, extraPrompt string) (string, string, error) {
	if strings.TrimSpace(workDir) == "" {
		workDir = rt.svc.WorkDirOfSession(sessionID)
	}
	if strings.TrimSpace(workDir) == "" {
		return "", "", fmt.Errorf("请提供项目共享工作目录 work_dir（绝对路径）")
	}
	// 已存在本 Session 关联的活跃群 → 直接复用不重复建群。
	if r, err := store.GetProjectChatRoomBySession(ctx, rt.db, sessionID); err == nil && r != nil && r.Status == "active" {
		return r.GroupID, r.LeadBotID, nil
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", "", fmt.Errorf("创建工作目录失败: %w", err)
	}

	// 1. 确定 Lead 与专家岗位列表。
	leadID, err := rt.ensureBotWithTools(ctx, "项目负责人", rt.presets[0].Description, rt.presets[0].Duties, rt.presets[0].Tools, rt.presets[0].Thinking)
	if err != nil {
		return "", "", fmt.Errorf("创建项目负责人失败: %w", err)
	}
	wantRoles := expertRoles
	if len(wantRoles) == 0 {
		wantRoles = []string{"游戏开发工程师", "美术工程师", "测试验收工程师"}
	}
	var expertIDs []string
	var memberNames []string
	memberNames = append(memberNames, "项目负责人")
	for _, roleName := range wantRoles {
		roleName = strings.TrimSpace(roleName)
		if roleName == "" || roleName == "项目负责人" {
			continue
		}
		preset := matchPreset(rt.presets, roleName)
		// 未命中预置岗位时按自定义专家名通用构建工具集创建（可复用！）。
		pTools := preset.Tools
		if len(pTools) == 0 {
			pTools = []string{"ReadFile", "ListDir", "SearchInFiles", "WriteFile", "EditFile", "RunCommand", "HTTPGet", "load_skill"}
		}
		bid, berr := rt.ensureBotWithTools(ctx, roleName, orDefaultStr(preset.Description, roleName), orDefaultStr(preset.Duties, roleName+"，按职责高质量交付并维护 HANDOFF.md"), pTools, "medium")
		if berr != nil {
			return "", "", fmt.Errorf("准备专家 %s 失败: %w", roleName, berr)
		}
		expertIDs = append(expertIDs, bid)
		memberNames = append(memberNames, roleName)
	}

	// 2. 建 bot_groups 群行 + 拉人（Lead 角色 member_role='lead'）。
	groupID := "g-" + randHex8()
	grow := store.BotGroupRow{
		ID: groupID, Owner: rt.owner, Name: name, WorkDir: workDir,
		ProjectKey:  store.ProjectKeyForDir(workDir),
		Description: goal, RouterBotID: bot.RouterRoleID,
	}
	if err := store.InsertBotGroup(ctx, rt.db, grow); err != nil {
		return "", "", fmt.Errorf("建群失败: %w", err)
	}
	if err := store.AddGroupMember(ctx, rt.db, groupID, leadID, rt.owner, "lead"); err != nil {
		return "", "", err
	}
	for _, bid := range expertIDs {
		_ = store.AddGroupMember(ctx, rt.db, groupID, bid, rt.owner, "member")
	}
	if err := store.UpsertProjectChatRoom(ctx, rt.db, store.ProjectChatRoomRow{
		GroupID: groupID, Owner: rt.owner, SessionID: sessionID, WorkDir: workDir,
		Goal: goal, LeadBotID: leadID, Status: "active",
	}); err != nil {
		return "", "", err
	}
	_ = rt.svc.SetProjectGroupMode(ctx, sessionID, true, groupID, leadID)
	_ = store.UpdateSessionGroupID(ctx, rt.db, sessionID, groupID)

	// 3. 群公告（所有人可见，@ 全体成员用于项目启动说明？不，启动只唤醒 Lead 拆活，避免一上来全员空转）。
	mems, _ := rt.MembersOf(ctx, groupID)
	memberLines := []string{}
	for _, m := range mems {
		memberLines = append(memberLines, fmt.Sprintf("- %s（%s）id=%s", m.Name, map[bool]string{true: "项目负责人 Lead", false: "领域专家"}[m.Role == "lead"], m.BotID))
	}
	announce := fmt.Sprintf("【建群公告】项目群「%s」已建立。\n项目目标：%s\n共享工作目录：%s（所有专家共用此目录，请用 EditFile 增量编辑避免覆盖）\n群成员：\n%s\n协作规则：有事在群里 @ 相关人（被 @ 必须回）；Lead 负责拆单派工与验收裁决；未确认问题先群里讨论，讨论不了 escalate_to_router 交路由问用户。", name, goal, workDir, strings.Join(memberLines, "\n"))
	_, _ = rt.Speak(ctx, superagent.GroupSpeakInput{
		GroupID: groupID, SenderBotID: "", SenderName: "系统", SenderRole: "system",
		Text: announce, Kind: "notice",
	})

	// 4. 唤醒 Lead 让它在项目群里开工拆活（作为 Lead 的专属建群回话任务）。
	go func() {
		cctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		time.Sleep(300 * time.Millisecond)
		rt.kickLeadStart(cctx, groupID, sessionID, workDir, goal, extraPrompt)
	}()
	return groupID, leadID, nil
}

func (rt *projectGroupRuntime) kickLeadStart(ctx context.Context, groupID, sessionID, workDir, goal, extraPrompt string) {
	// 先确保 Lead 的工具面是最新的（含 create_ticket / assign_ticket / review_ticket 等）
	spec, _ := rt.roster.Get(rt.roomLead(ctx, groupID))
	leadID := rt.roomLead(ctx, groupID)
	roleID := "bot:" + leadID
	if spec.ID != "" {
		roleID = spec.RuntimeRoleID()
	}
	slotKey := rt.slotKeyForBot(groupID, leadID, workDir)
	task := fmt.Sprintf(`【项目负责人开工指令】你被任命为项目群「%s」的项目负责人（Lead）。
项目目标：%s
共享工作目录：%s
%s

请你按以下步骤在项目群里自主推进（不用向用户逐条汇报，群里自转）：
1. 先在工作目录看一圈现状（全新项目则规划从零起步架构）。
2. 用 create_ticket 拆出第一批工单（每张单指定 work_dir=%s；若有目的写 purpose=acceptance 表示独立验收单，否则不用传 purpose；建议先拆 2-4 张互不踩踏的任务，派给对应领域专家 bot_id 或稍后 assign_ticket）。注意：只拆当前阶段能并行/接力推进的任务，不要一次拆死无法并行的大量细单；可以随着进度分阶段滚动拆单。
3. 用 assign_ticket(ticket_id, bot_id) 把工单派给群里合适的专家（bot_id 见群公告，或用 list_bots 查看群内 Bot）。
4. 用 group_speak 在群里发一条开工说明（把派单安排讲清楚，方便大家看到自己的分工）。

补充背景：%s`,
		groupID, goal, workDir, "", workDir, orDefaultStr(extraPrompt, "无"))
	rt.mountBrowserTools(slotKey)
	_, err := rt.disp.DispatchGroupTurn(ctx, roleID, "项目负责人", task, slotKey, sessionID, workDir, groupID, 15)
	if err != nil {
		log.Printf("[project-group] kickLeadStart failed group=%s: %v", groupID, err)
	}
}

// --- 交付回执与状态流转联动 -----------------------------------------------

func (rt *projectGroupRuntime) onTicketFinished(ctx context.Context, tk *store.TicketRow, status, summary, errText string) {
	if tk == nil || tk.GroupID == "" {
		return
	}
	leadID := rt.roomLead(ctx, tk.GroupID)
	botName := tk.BotID
	if b, ok, _ := store.GetBot(ctx, rt.db, tk.BotID); ok && b != nil {
		botName = b.Name
	}
	var content string
	if status == "failed" {
		content = fmt.Sprintf("【工单失败 %s】「%s」（负责人 @%s）执行失败：%s\n请 Lead 评估原因：在原群 @ 该专家调整方案返工，或换一位专家接手，或拆小重派。", tk.ID, tk.Title, botName, firstRunes(errText, 400))
	} else {
		summaryBody := strings.TrimSpace(summary)
		if len([]rune(summaryBody)) > 900 {
			summaryBody = string([]rune(summaryBody)[:900]) + "…"
		}
		if IsGroupAcceptorTicketHelper(tk) {
			content = fmt.Sprintf("【独立验收报告已交 %s】「%s」由 %s 交付：\n%s\n\n@%s（Lead）请阅读上述验收结论，对原开发单执行 review_ticket（通过或退回返工）完成闭环。",
				tk.ID, tk.Title, botName, summaryBody, leadID)
		} else {
			content = fmt.Sprintf("【交付待验收 %s】「%s」由 %s 完成并交付：\n%s\n\n@%s（Lead）请处理：可直接 review_ticket 验收，或 create_ticket(purpose=acceptance) 派测试验收工程师独立核验后再裁决。",
				tk.ID, tk.Title, botName, summaryBody, leadID)
		}
	}
	mentions := []string{leadID}
	_, err := rt.Speak(ctx, superagent.GroupSpeakInput{
		GroupID: tk.GroupID, SenderBotID: "", SenderName: botName + "（系统代发）", SenderRole: "member",
		Text: content, Mentions: mentions, Kind: "ticket", TicketID: tk.ID,
	})
	if err != nil {
		log.Printf("[project-group] post ticket result to chat failed: %v", err)
	}
}

func IsGroupAcceptorTicketHelper(tk *store.TicketRow) bool {
	return superagent.IsGroupAcceptorTicket(tk)
}

// onTicketStatus 关键状态迁移同步进群（建单不刷屏，派工发简洁行、暂停/恢复发提示）。
func (rt *projectGroupRuntime) onTicketStatus(ctx context.Context, ev superagent.TicketStatusEvent) {
	if ev.SessionID == "" || !rt.isSessionProjectGroup(ctx, ev.SessionID) {
		return
	}
	r, err := store.GetProjectChatRoomBySession(ctx, rt.db, ev.SessionID)
	if err != nil || r == nil {
		return
	}
	switch ticket.Status(ev.To) {
	case ticket.StatusAssigned:
		bName := ev.BotID
		if b, ok, _ := store.GetBot(ctx, rt.db, ev.BotID); ok && b != nil {
			bName = b.Name
		}
		// 已在群里有文本就不用系统刷？发一条简短派工记录，方便用户直观看到谁在干什么。
		_, _ = rt.Speak(ctx, superagent.GroupSpeakInput{
			GroupID: r.GroupID, SenderBotID: "", SenderName: "工单播报", SenderRole: "system",
			Text: fmt.Sprintf("派工：%s（%s）已派给 %s，开工。", ev.Title, ev.TicketID, bName),
			Kind: "ticket", TicketID: ev.TicketID,
		})
	case ticket.StatusDiscussing:
		_, _ = rt.Speak(ctx, superagent.GroupSpeakInput{
			GroupID: r.GroupID, SenderBotID: "", SenderName: "系统提示", SenderRole: "system",
			Text: fmt.Sprintf("⏸ 工单「%s」（%s）已暂停进入讨论态（只读保护），仅处理与该问题相关的讨论；其它工单不受影响。", ev.Title, ev.TicketID),
			Kind: "notice", TicketID: ev.TicketID,
		})
	}
}

func (rt *projectGroupRuntime) isSessionProjectGroup(ctx context.Context, sid string) bool {
	en, _, _ := rt.svc.ProjectGroupSessionInfo(sid)
	return en
}

// projectBriefForTicket 专家工单种子中的项目简报：目标 + 群成员 + 最近群聊摘要。
func (rt *projectGroupRuntime) projectBriefForTicket(ctx context.Context, tk *store.TicketRow) string {
	if tk == nil || tk.GroupID == "" {
		return ""
	}
	r, err := store.GetProjectChatRoomByGroup(ctx, rt.db, tk.GroupID)
	if err != nil || r == nil {
		return ""
	}
	members, _ := rt.MembersOf(ctx, tk.GroupID)
	var b strings.Builder
	fmt.Fprintf(&b, "【项目简报】所属项目群：%s｜共享目录：%s\n项目总目标：%s\n", tk.GroupID, r.WorkDir, r.Goal)
	if r.LeadBotID != "" {
		b.WriteString("项目负责人（Lead）bot_id：" + r.LeadBotID + "（有问题可 group_speak @ 它）\n")
	}
	ml := []string{}
	for _, m := range members {
		ml = append(ml, m.Name)
	}
	b.WriteString("群内专家成员：" + strings.Join(ml, "、") + "（group_speak mentions 可直接传名字）\n")
	hist, _ := rt.History(ctx, tk.GroupID, 8)
	if len(hist) > 0 {
		b.WriteString("最近群聊摘要（含同事刚对齐的接口/约定）：\n")
		b.WriteString(formatGroupHistory(hist, tk.BotID))
	}
	return b.String()
}

// projectGroupBlock 项目群路由会话尾部状态块（注入给路由模型）。
func (rt *projectGroupRuntime) projectGroupBlock(ctx context.Context, sid string) string {
	en, _, _ := rt.svc.ProjectGroupSessionInfo(sid)
	if !en {
		return ""
	}
	r, err := store.GetProjectChatRoomBySession(ctx, rt.db, sid)
	if err != nil || r == nil {
		return "【项目群自治模式·待建群】用户已开启项目群模式。你的第一步：理解用户目标，调用 setup_project_group(name, goal, work_dir, expert_roles) 拉好项目群、任命项目负责人（Lead）和通用专家（如 游戏开发工程师、美术工程师、测试验收工程师），然后 report_to_user 一句话告诉用户已交给项目群推进。之后不要自己逐张派单验收，由项目群自治完成。"
	}
	tks, _ := store.ListTickets(ctx, rt.db, store.ListTicketsFilter{GroupID: r.GroupID, Limit: 100})
	counts := map[string]int{}
	for _, t := range tks {
		counts[t.Status]++
	}
	qs, _ := store.ListProjectOpenQuestions(ctx, rt.db, r.GroupID, true, 10)
	return fmt.Sprintf(`【项目群自治·当前状态与你的职责边界】
项目群：%s（群 id=%s，状态 %s）｜项目负责人 Lead bot_id=%s｜共享目录：%s
工单统计：done %d｜running/assigned %d｜pending_acceptance %d｜discussing(暂停讨论) %d｜ready/backlog %d｜failed %d｜未确认问题 open %d 个
你的角色：路由 = 用户与项目群之间的联络人。干活由群里的项目负责人 Lead 与专家自行组织（他们会在群里派工、讨论、验收、返工）。
你需要做的只有：
1. 用户在对话里发新消息时：用 group_speak(group_id=%q, text=转达用户的原话/整理后的需求, mentions=[Lead名字或bot_id]) 转达到项目群，并 group_speak 回复或 report_to_user 告诉用户已转达。若用户明确说「暂停/停止」，先转告 Lead。
2. 收到「项目群升级求助」唤醒时：用 ask_user 向用户确认问题（不要自己瞎猜）；拿到用户结论后立即调 resolve_question(question_id, resolution=结论)，再 group_speak(group_id=%q, text=结论) 发回群里。
3. 禁止你自己用 assign_ticket / review_ticket 越俎代庖管理项目群内部工单（除非用户明确要求），也不要 create_worker 大量造人。`,
		r.GroupID, r.GroupID, r.Status, r.LeadBotID, r.WorkDir,
		counts["done"], counts["running"]+counts["assigned"], counts["pending_acceptance"], counts["discussing"], counts["ready"]+counts["backlog"], counts["failed"], len(qs),
		r.GroupID, r.GroupID)
}

// 看门狗：每 20s 检查一次活跃项目群，处理「全员卡死/工单 pending_acceptance 没人验收/Lead 从未启动」的兜底唤醒。
func (rt *projectGroupRuntime) runWatchdog(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	lastKick := map[string]time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			rows, err := rt.db.QueryContext(ctx, `SELECT group_id FROM project_chat_rooms WHERE status='active'`)
			if err != nil {
				continue
			}
			var gids []string
			for rows.Next() {
				var g string
				if rows.Scan(&g) == nil {
					gids = append(gids, g)
				}
			}
			rows.Close()
			for _, gid := range gids {
				rt.mu.Lock()
				if time.Since(lastKick[gid]) < 90*time.Second {
					rt.mu.Unlock()
					continue
				}
				rt.mu.Unlock()
				rt.watchdogGroup(ctx, gid, lastKick)
			}
		}
	}
}

func (rt *projectGroupRuntime) watchdogGroup(ctx context.Context, groupID string, lastKick map[string]time.Time) {
	room, err := store.GetProjectChatRoomByGroup(ctx, rt.db, groupID)
	if err != nil || room == nil || room.Status != "active" || room.LeadBotID == "" {
		return
	}
	tks, err := store.ListTickets(ctx, rt.db, store.ListTicketsFilter{GroupID: groupID, Limit: 100})
	if err != nil {
		return
	}
	hasPendingAccept, hasActive, hasActionable, hasDiscussing := false, false, false, false
	for _, t := range tks {
		switch ticket.Status(t.Status) {
		case ticket.StatusRunning, ticket.StatusAssigned:
			hasActive = true
		case ticket.StatusPendingAcceptance:
			// 验收单在跑的除外
			if superagent.IsGroupAcceptorTicket(&t) {
				hasActive = true
			} else {
				hasPendingAccept = true
			}
		case ticket.StatusReady, ticket.StatusFailed, ticket.StatusBacklog:
			hasActionable = true
		case ticket.StatusDiscussing:
			hasDiscussing = true
		}
	}
	qs, _ := store.ListProjectOpenQuestions(ctx, rt.db, groupID, true, 5)
	hasOpenRouterQ := false
	for _, q := range qs {
		if q.Scope == "router" {
			hasOpenRouterQ = true
		}
	}
	// 有在跑工单，或有等用户回答的升级问题 → 不催（避免催促风暴）。
	if hasActive || hasOpenRouterQ {
		return
	}
	if !hasPendingAccept && !hasActionable && !hasDiscussing {
		return
	}
	rt.mu.Lock()
	lastKick[groupID] = time.Now()
	rt.mu.Unlock()

	// 造一条系统提醒并 @ Lead（Lead 在槽里跑完会自动恢复）。
	notice := "【系统巡检提醒】当前群里没有在执行中的工单，但还有未闭环事项："
	if hasPendingAccept {
		notice += "有工单待验收（请 review_ticket 裁决或派验收专家）；"
	}
	if hasActionable {
		notice += "有 ready/backlog/failed 工单未派发（failed 请先 reroll_ticket 再 assign_ticket 派回原专家；ready 直接 assign_ticket）；"
	}
	if hasDiscussing {
		notice += "有 discussing 暂停中的工单（若群内已有结论请 ticket_discuss resume 或用 resolve_question 恢复）；"
	}
	fakeMsg := &store.ProjectChatMessageRow{
		ID: time.Now().UnixMilli(), GroupID: groupID, SenderName: "系统巡检",
		Content: notice + "请立即用工具推进，不要停在文字回复。",
	}
	go rt.deliverToBot(context.Background(), groupID, room.LeadBotID, fakeMsg, true)
}

// --- 文本与工具辅助 -------------------------------------------------------

func formatGroupHistory(rows []store.ProjectChatMessageRow, selfBotID string) string {
	var b strings.Builder
	for _, r := range rows {
		mark := ""
		if selfBotID != "" {
			var ms []string
			_ = json.Unmarshal(r.Mentions, &ms)
			for _, id := range ms {
				if id == selfBotID {
					mark = "【@你】"
				}
			}
			if r.MentionAll {
				mark = "【@全体成员】"
			}
		}
		tag := ""
		if r.TicketID != "" {
			tag = "[" + r.TicketID + "] "
		}
		fmt.Fprintf(&b, "#%d %s：%s%s%s\n", r.ID, r.SenderName, mark, tag, r.Content)
	}
	return b.String()
}

func buildGroupReplyPrompt(room *store.ProjectChatRoomRow, groupID, myName, myBotID string, m *store.ProjectChatMessageRow, histText string, required bool) string {
	modeRule := "这条消息【@ 了你】，按微信群规则你【必须回复】（用 group_speak 发回群里）。"
	if required && m.MentionAll {
		modeRule = "这条消息【@ 了全体成员】，你【必须回复】一条群消息（哪怕是确认/补充一句自己的观点，不能沉默不回）。"
	} else if !required {
		modeRule = "这条消息没有 @ 你，你可以选择回复（与你职责相关或有补充价值时）或不回复。"
	}
	return fmt.Sprintf(`【项目群消息通知】你在项目群「%s」（id=%s，共享目录 %s）收到一条群消息。
你的身份：%s（bot_id=%s）

%s

最近群聊记录（正序）：
%s

刚才 @ 你的消息是 #%d，来自 %s：
%s

请处理：
1. 若对方问的是与你职责相关的问题、要你配合改接口/看代码、或请你确认某件事，你可以先快速只读查证一下相关文件（少量即可，不要深入执行长耗时操作；手头若有别的未交工单不要丢下）；
2. 然后【务必调用 group_speak(text=你的回复, reply_to_id=%d)】把回复发到群里（如果确实需要对方接着行动才在 mentions 里传 ["%s"]；**若你的回复只是「收到/同意/确认」这类不需要对方再动作的表态，就不要填 mentions、也不要 @ 任何人**，直接发一句话即可终止这个话题）。不要只输出纯文字终答而不调 group_speak——纯文字终答别人在群里看不到！
3. 如果这暴露了工单内的卡点需要暂停本任务讨论，可配合 ticket_discuss；回完群消息后若无其它工单在手，即可简短结束本轮。`,
		room.GroupID, groupID, room.WorkDir, myName, myBotID, modeRule, histText, m.ID, m.SenderName, m.Content, m.ID, m.SenderName)
}

func extractAtTokens(text string) []string {
	out := []string{}
	for i := 0; i < len(text); i++ {
		if text[i] != '@' {
			continue
		}
		j := i + 1
		for j < len(text) {
			c := text[j]
			// ASCII 非字母数字下划线则停；UTF-8 多字节字符继续读直到空格或标点。
			if c < 0x80 && !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') && c != '_' && c != '-' {
				break
			}
			// 中文标点边界（「，」「。」「：」「、」「！」等的 UTF-8 首字节 E3/E2）
			if c == 0xEF || c == 0xE3 || c == 0xE2 {
				break
			}
			j++
		}
		if j > i+1 {
			out = append(out, text[i+1:j])
		}
		i = j - 1
	}
	return out
}

func resolveMemberName(members []superagent.BotMemberInfo, s string) []string {
	s = strings.TrimSpace(strings.TrimPrefix(s, "@"))
	if s == "" {
		return nil
	}
	var exact []string
	for _, m := range members {
		if strings.EqualFold(m.BotID, s) || strings.TrimSpace(m.Name) == s {
			exact = append(exact, m.BotID)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	// 容错：忽略「工程师」前缀或后缀的小差异时不做模糊匹配，防错投；只允许包含唯一匹配（长名字优先）。
	var sub []string
	for _, m := range members {
		if strings.Contains(m.Name, s) || strings.Contains(s, m.Name) {
			sub = append(sub, m.BotID)
		}
	}
	if len(sub) == 1 {
		return sub
	}
	return nil
}

func botNameFromMembers(members []superagent.BotMemberInfo, id string) string {
	for _, m := range members {
		if m.BotID == id {
			return m.Name
		}
	}
	return id
}

func mergeStrings(base, extra []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range append(append([]string{}, base...), extra...) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func appendUniqueStr(base []string, more ...string) []string {
	return mergeStrings(base, more)
}

func firstRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func firstNonEmpty(a, b, c string) string {
	if strings.TrimSpace(b) == "" {
		return ""
	}
	return a + b + c
}

func orDefaultStr(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func matchPreset(presets []expertPreset, name string) expertPreset {
	for _, p := range presets {
		if p.Name == name {
			return p
		}
	}
	for _, p := range presets {
		if strings.Contains(name, strings.TrimSuffix(p.Name, "师")) && len(strings.TrimSuffix(p.Name, "师")) >= 2 {
			return p
		}
	}
	return expertPreset{}
}

var _ = errors.New
var _ = filepath.Join

func (rt *projectGroupRuntime) Status(ctx context.Context, sessionID string) string {
	return rt.projectGroupBlock(ctx, sessionID)
}

func (rt *projectGroupRuntime) postSystemNotice(ctx context.Context, groupID, text string) {
	_, _ = rt.Speak(ctx, superagent.GroupSpeakInput{
		GroupID: groupID, SenderBotID: "", SenderName: "系统提示", SenderRole: "system",
		Text: text, Kind: "notice",
	})
}

func randHex8() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ensureRoleToolsContainGroup 确保名册中参与项目群协作的自定义专家运行时角色含群工具
// （不动系统内置预置 Bot 的角色定义，只修项目群创建/补齐的专家与 Lead）。
func (rt *projectGroupRuntime) ensureRoleToolsContainGroup(spec bot.BotSpec, _ *tool.Registry) {
	name := strings.TrimSpace(spec.Name)
	if spec.ID == rt.presetsLeadID() {
		return
	}
	isOurs := false
	for _, p := range rt.presets {
		if p.Name == name {
			isOurs = true
			break
		}
	}
	if !isOurs || rt.roles == nil {
		return
	}
	def := rt.roles.Get(spec.RuntimeRoleID())
	if def == nil {
		_ = rt.registerSpecRole(context.Background(), spec)
		return
	}
	for _, gt := range projectGroupCommonTools {
		def.Tools = appendUniqueStr(def.Tools, gt)
	}
	_ = rt.roles.Replace(def)
}

func (rt *projectGroupRuntime) presetsLeadID() string { return "" }

func (rt *projectGroupRuntime) mountBrowserTools(scope string) {
	if scope == "" {
		return
	}
	// 用已知的工具注册表通过 rt.w 不可直接拿：projectGroupRuntime 存 toolReg 字段。
	if rt.toolReg == nil {
		return
	}
	names := []string{"ui_preview__browser_navigate", "ui_preview__browser_take_screenshot", "ui_preview__browser_console_messages", "ui_preview__browser_evaluate", "ui_preview__browser_click", "ui_preview__browser_snapshot"}
	var present []string
	for _, n := range names {
		if rt.toolReg.Has(n) {
			present = append(present, n)
		}
	}
	if len(present) > 0 {
		rt.toolReg.MountForScope(scope, "", present)
	}
}
