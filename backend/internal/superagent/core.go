package superagent

// core.go 工单状态机的唯一写入者。
//
// 为什么必须"唯一写入者"：如果每个调用点各自 UPDATE tickets.status，规则就会散落
// 各处，而没有一处能回答"这个工单为什么到了这个状态"。所有迁移都走 Core.Transition，
// 判定用 ticket.Apply（纯函数），落库用 store.TransitionTicket（乐观 CAS），
// 审计行由 store 在同一事务里追加。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// Core 工单状态机写入者。
type Core struct {
	db     *sql.DB
	limits ticket.Limits
	// maxRetry CAS 冲突时的重读重算次数。冲突意味着并发改同一工单，
	// 重读后重算通常一次就成功；给 3 次余量，再多说明真在打架，交上层处理。
	maxRetry int
	// statusObserver 状态变化播报（nil = 不播报）。见 SetStatusObserver。
	statusObserver TicketStatusObserver
}

// CoreOption Core 的可选配置。
type CoreOption func(*Core)

// WithLimits 设置业务上限（提问预算、拆单深度）。
func WithLimits(l ticket.Limits) CoreOption {
	return func(c *Core) { c.limits = l }
}

// WithMaxRetry 设置 CAS 冲突重试次数。
func WithMaxRetry(n int) CoreOption {
	return func(c *Core) {
		if n > 0 {
			c.maxRetry = n
		}
	}
}

// NewCore 构造状态机写入者。
func NewCore(db *sql.DB, opts ...CoreOption) *Core {
	c := &Core{db: db, maxRetry: 3, limits: ticket.Limits{AskBudget: 3, MaxDepth: 3}}
	for _, o := range opts {
		o(c)
	}
	return c
}

// ErrCoreNotReady Core 未接线（缺 db）。
var ErrCoreNotReady = errors.New("superagent core: not ready")

// TransitionRequest 一次迁移请求。
type TransitionRequest struct {
	TicketID string
	To       ticket.Status
	Actor    ticket.ActorType
	// ActorID 发起者标识（Bot ID / "human" / Router ID），进审计。
	ActorID string
	// Note 人读的措辞（如「退回返工：标题要改成…」），进 detail_json。
	Note string
	// Detail 额外结构化载荷（可为 nil）。
	Detail any
	// Outbox 非空时与迁移同事务入队一条群回执（B4）。
	// 入队与状态变更原子：不会出现"状态改了、回执丢了"。
	Outbox *store.OutboxRow
}

// EventTicketStatus 工单状态迁移的播报 kind（值与 server/eventkind.TicketStatus 一致）。
//
// 为什么在 superagent 里再定义一个：superagent 是内层包，不能 import server/eventkind
// （适配层方向），也不能 import agent（agent 反过来 import superagent）。字面量对齐由
// bootstrap 装配处保证——那边两边都能看见。
const EventTicketStatus = "ticket_status"

// TicketStatusEvent 一次工单状态变化（建单与迁移共用；Created=true 时 From 为空）。
//
// 播报出去的只有元数据：标题/状态/接单 Bot/尝试号。工单正文（goal/acceptance）不进
// 事件流——群里的每条状态播报都带一遍正文，会把会话事件表撑爆，也没有人看。
type TicketStatusEvent struct {
	SessionID string
	GroupID   string
	TicketID  string
	Title     string
	From      string
	To        string
	BotID     string
	AttemptNo int
	ActorType string
	ActorID   string
	Note      string
	Created   bool
}

// TicketStatusObserver 状态变化播报回调（nil = 不播报）。
type TicketStatusObserver func(ctx context.Context, ev TicketStatusEvent)

// SetStatusObserver 注入播报回调（bootstrap 接群会话事件流）。
//
// **只播报不改状态**：观察者做的事（写事件、推 SSE）失败都不能影响迁移本身，
// 所以调用处一律 recover + 忽略错误。
func (c *Core) SetStatusObserver(fn TicketStatusObserver) {
	if c == nil {
		return
	}
	c.statusObserver = fn
}

// notifyStatus 尽力播报一次状态变化（观察者 panic 也不外溢）。
func (c *Core) notifyStatus(ctx context.Context, ev TicketStatusEvent) {
	if c == nil || c.statusObserver == nil {
		return
	}
	if ev.SessionID == "" {
		return // 没有会话就没有地方播（私聊工单/纯 API 建单）
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[superagent] status observer panic: ticket=%s %v", ev.TicketID, r)
		}
	}()
	c.statusObserver(ctx, ev)
}

// Transition 执行一次状态迁移。判定 → CAS 落库 → 冲突重读重算。
//
// **不在这里做业务动作**（发消息、派工单、写记忆）——那些是调用方的事。
// Core 只保证"状态从 A 到 B 是合法的，且审计行一定落下"。
func (c *Core) Transition(ctx context.Context, req TransitionRequest) (*store.TicketRow, error) {
	if c == nil || c.db == nil {
		return nil, ErrCoreNotReady
	}
	if req.TicketID == "" {
		return nil, fmt.Errorf("transition: ticket_id is required")
	}
	if req.Actor == "" {
		return nil, fmt.Errorf("transition: actor is required")
	}

	var lastErr error
	for attempt := 0; attempt < c.maxRetry; attempt++ {
		row, err := store.GetTicket(ctx, c.db, req.TicketID)
		if err != nil {
			return nil, err // 含 ErrTicketNotFound
		}
		cur := ticket.Ticket{
			ID: row.ID, Title: row.Title, Goal: row.Goal, Status: ticket.Status(row.Status),
			AttemptNo: row.AttemptNo, AskCount: row.AskCount, Depth: row.Depth,
			ParentID: row.ParentID, LastError: row.LastError,
		}
		next, out, err := ticket.Apply(cur, req.To, req.Actor, c.limits)
		if err != nil {
			// 非法迁移 / 预算耗尽 / 深度超限：都是确定性的，重试没用。
			return row, err
		}
		if err := c.checkBotConcurrency(ctx, row, req); err != nil {
			// 并发上限也属于确定性拒绝：重读重试只会重复从库里数一遍，不会变空。
			return row, err
		}

		detail := req.Detail
		if out.Note != "" {
			// 状态机算出的副作用备注（如「第 3 次尝试」）单独存一个键。
			// 调用方的措辞由 store 层的 note 通道处理，不在这里重复塞。
			detail = mergeDetail(detail, out.Note)
		}

		err = store.TransitionTicket(ctx, c.db, store.TransitionInput{
			TicketID: req.TicketID, ExpectedStatus: row.Status, To: string(next.Status),
			ActorType: string(req.Actor), ActorID: req.ActorID,
			AttemptNo: next.AttemptNo, AskCount: next.AskCount, LastError: next.LastError,
			Note: req.Note, Detail: detail, Outbox: req.Outbox,
		})
		if err == nil {
			row2, gerr := store.GetTicket(ctx, c.db, req.TicketID)
			if gerr != nil {
				return nil, gerr
			}
			c.notifyStatus(ctx, TicketStatusEvent{
				SessionID: row2.SessionID, GroupID: row2.GroupID, TicketID: row2.ID,
				Title: row2.Title, From: row.Status, To: row2.Status, BotID: row2.BotID,
				AttemptNo: row2.AttemptNo, ActorType: string(req.Actor), ActorID: req.ActorID,
				Note: req.Note,
			})
			return row2, nil
		}
		if !errors.Is(err, store.ErrTicketConflict) {
			return nil, err
		}
		// 并发改动：重读后重算。重算会重新跑 ticket.Apply，
		// 所以这里**不是**盲目重放同一个请求——若期间状态已变成不允许迁移，
		// 下一轮 Apply 会直接报非法迁移，正是我们想要的。
		lastErr = err
	}
	return nil, fmt.Errorf("transition %s → %s: %d 次并发冲突后放弃: %w",
		req.TicketID, req.To, c.maxRetry, lastErr)
}

// mergeDetail 把状态机算出的副作用备注并进 detail。
func mergeDetail(detail any, applyNote string) any {
	m := map[string]any{"apply_note": applyNote}
	if detail != nil {
		m["detail"] = detail
	}
	return m
}

// CreateTicket 新建工单（初始状态 backlog 或 ready）。
//
// 只做两件事：收敛初始状态、落审计行。业务字段由调用方填。
func (c *Core) CreateTicket(ctx context.Context, t ticket.Ticket) (*store.TicketRow, error) {
	if c == nil || c.db == nil {
		return nil, ErrCoreNotReady
	}
	if t.ID == "" {
		t.ID = ticket.NewID()
	}
	if t.Status == "" {
		t.Status = ticket.StatusBacklog
	}
	if err := t.Validate(); err != nil {
		return nil, err
	}
	// 拆单深度上限在建单时就拦，避免建出来再迁移才发现超限
	if c.limits.MaxDepth > 0 && t.Depth > c.limits.MaxDepth {
		return nil, fmt.Errorf("create ticket: depth %d exceeds limit %d", t.Depth, c.limits.MaxDepth)
	}

	// 线程号默认等于工单 ID：线程就是工单，消息按它归集。
	threadID := t.ThreadID
	if threadID == "" {
		threadID = t.ID
	}
	// 群目录约束（batch B6，计划 D24 → S1 改定，2026-12-06）。
	//
	// 旧口径：工单必挂一个**有目录**的群，工单目录必须在群目录内。这条把「监昕某个
	// 微信群消息」这类任务彻底堵死——它们本来就不该有目录，也谈不上挂在哪个项目下。
	//
	// 新口径（SuperAgent 架构）：
	//   - 群 → 可选的**协作房间**，不再是建单前置。`group_id` 为空直接放行。
	//   - 群目录只在**群目录非空且工单目录也非空**时当写边界用（保留 S7 前的存量约束，
	//     确保已有群项目的产物仍不会跑到外面）。
	//   - 群没有目录 → 不再报错，工单目录照建单传入（可能为空）。
	//   - 工单目录为空 → 合法（无目录任务），ProjectKey 保持空串（上下文键 (bot_id, ∅)）。
	if gid := strings.TrimSpace(t.GroupID); gid != "" {
		g, ok, err := store.GetBotGroup(ctx, c.db, t.Owner, gid)
		if err != nil {
			return nil, fmt.Errorf("create ticket: get group %s: %w", gid, err)
		}
		if !ok {
			return nil, fmt.Errorf("create ticket: group %s not found（工单必须挂到一个存在的群）", gid)
		}
		groupDir := strings.TrimSpace(g.WorkDir)
		// 工单未指定目录时按群目录补——群有目录说明这是个项目型的群，
		// 新单默认落在项目里是用户预期。群也没目录就留空。
		if strings.TrimSpace(t.WorkDir) == "" && groupDir != "" {
			t.WorkDir = groupDir
		}
		// 写边界只在两个目录都非空时校验：无目录任务不该被“群目录”无故绑定上。
		if groupDir != "" && strings.TrimSpace(t.WorkDir) != "" {
			if inside, err := withinDir(groupDir, t.WorkDir); err != nil || !inside {
				if err != nil {
					return nil, fmt.Errorf("create ticket: work_dir %q: %w", t.WorkDir, err)
				}
				return nil, fmt.Errorf("create ticket: work_dir %q 不在群目录 %q 内", t.WorkDir, groupDir)
			}
		}
	}
	// ProjectKey 缺省推导：有目录而调用方没给时，按目录算（旧行为）；
	// 无目录任务保持空串——它是 (bot_id, ∅) 这个上下文键的一半，不能填值。
	if strings.TrimSpace(t.ProjectKey) == "" && strings.TrimSpace(t.WorkDir) != "" {
		t.ProjectKey = store.ProjectKeyForDir(t.WorkDir)
	}
	row := store.TicketRow{
		ID: t.ID, Owner: t.Owner, SessionID: t.SessionID, GroupID: t.GroupID,
		Title: t.Title, Goal: t.Goal,
		Acceptance: t.Acceptance, Status: string(t.Status),
		TicketKind: ticketKindOrOnce(t.Kind), BotID: t.BotID,
		WorkDir: t.WorkDir, ProjectKey: t.ProjectKey, ParentID: t.ParentID, Depth: t.Depth,
		AttemptNo: t.EffectiveAttemptNo(), AskCount: t.AskCount,
		ThreadID: threadID, Origin: t.Origin, SourceRef: t.SourceRef,
		Risk: t.Risk, Priority: t.Priority, BudgetTokens: t.BudgetTokens,
		DeadlineAt: t.DeadlineAt, Mandate: mandateJSON(t.Mandate), ContractID: t.ContractID,
	}
	if err := store.InsertTicket(ctx, c.db, row); err != nil {
		return nil, err
	}
	// 建单审计：from_status 空 = 无前态
	if err := store.AppendTicketEvent(ctx, c.db, store.TicketEventRow{
		TicketID: t.ID, Owner: t.Owner, Kind: "created",
		ToStatus: string(t.Status), ActorType: string(ticket.ActorCore), ActorID: "core",
	}); err != nil {
		// 审计失败不回滚建单：工单本身已落库，丢一条 created 行不影响正确性，
		// 但要让调用方知道（记日志的责任在上层，这里只回错误）。
		return nil, fmt.Errorf("create ticket %s: created but audit failed: %w", t.ID, err)
	}
	row2, err := store.GetTicket(ctx, c.db, t.ID)
	if err != nil {
		return nil, err
	}
	// 建单也播报一次（前态为空、"开了"这条同样要让群页看见——否则工单卡
	// 只能等下一次 6 秒轮询才出现）。
	c.notifyStatus(ctx, TicketStatusEvent{
		SessionID: row2.SessionID, GroupID: row2.GroupID, TicketID: row2.ID,
		Title: row2.Title, To: row2.Status, BotID: row2.BotID,
		AttemptNo: row2.AttemptNo, ActorType: string(ticket.ActorCore), ActorID: "core",
		Created: true,
	})
	return row2, nil
}

// mandateJSON 把聚合层的授权快照文本转成 store 层的 JSONB 参数。
//
// 空串返回 nil（落库走默认 '{}'）；非法 JSON 也返回 nil——授权快照宁可缺省，
// 也不能让一条脏字符串把建单整体搞失败（建单失败会连带丢审计行）。
func mandateJSON(s string) json.RawMessage {
	s = strings.TrimSpace(s)
	if s == "" || !json.Valid([]byte(s)) {
		return nil
	}
	return json.RawMessage(s)
}

// Get 读一个工单。
func (c *Core) Get(ctx context.Context, ticketID string) (*store.TicketRow, error) {
	if c == nil || c.db == nil {
		return nil, ErrCoreNotReady
	}
	return store.GetTicket(ctx, c.db, ticketID)
}

// SetLastError 记录最近一次失败原因（不改状态）。
//
// 派发/执行失败时用它留痕：状态不变（assigned 是已发生的事实），但看板与
// get_ticket 能看到"为什么没跑起来"。清空传空串。
func (c *Core) SetLastError(ctx context.Context, ticketID, msg string) error {
	if c == nil || c.db == nil {
		return ErrCoreNotReady
	}
	return store.SetTicketLastError(ctx, c.db, ticketID, msg)
}

// UpdateTicketFields 更新工单元数据（title/goal/acceptance/work_dir/project_key）。
//
// 与 Transition 的分工：这里**不做状态判定**，只改内容。状态变更必须走
// Transition（带 CAS + 审计），别把两者混用——否则会出现"改了 goal 但
// 状态还停在旧尝试"的错位。
func (c *Core) UpdateTicketFields(ctx context.Context, ticketID string, patch map[string]any) error {
	if c == nil || c.db == nil {
		return ErrCoreNotReady
	}
	// 更新目录时同样受群边界约束（batch B6）：只改内容不改状态，但“收窄目录”
	// 也不能收到群外去。其他字段不动群归属，不校验。
	if wd, ok := patch["work_dir"]; ok {
		row, err := store.GetTicket(ctx, c.db, ticketID)
		if err != nil {
			return err
		}
		if gid := strings.TrimSpace(row.GroupID); gid != "" {
			s, _ := wd.(string)
			s = strings.TrimSpace(s)
			if s == "" {
				return fmt.Errorf("update ticket %s: work_dir 不能置空（群内工单必须保留目录）", ticketID)
			}
			g, found, err := store.GetBotGroup(ctx, c.db, row.Owner, gid)
			if err != nil {
				return fmt.Errorf("update ticket: get group %s: %w", gid, err)
			}
			if !found {
				return fmt.Errorf("update ticket %s: group %s not found", ticketID, gid)
			}
			if inside, err := withinDir(g.WorkDir, s); err != nil || !inside {
				return fmt.Errorf("update ticket %s: work_dir %q 不在群目录 %q 内", ticketID, s, g.WorkDir)
			}
		}
	}
	return store.UpdateTicketFields(ctx, c.db, ticketID, patch)
}

// checkBotConcurrency Bot 并发上限（batch B6）。
//
// 只在 ready→assigned（真派工）那一步判：已开跑的工单不会因为后来新增的
// 工单被挤掉。Bot 行不存在（未接线/未种子）时不判——不能让“查不到”变成
// 拒绝派工的理由。超额是**拒绝**而不是入队：入队会让工单停在 assigned，
// 而 assigned 已经开始占槽，看起来像“已经派出去但没人跑”。
func (c *Core) checkBotConcurrency(ctx context.Context, row *store.TicketRow, req TransitionRequest) error {
	if row == nil || req.To != ticket.StatusAssigned || ticket.Status(row.Status) != ticket.StatusReady {
		return nil
	}
	botID := strings.TrimSpace(row.BotID)
	if botID == "" {
		return nil
	}
	max, found, err := store.BotMaxParallel(ctx, c.db, botID)
	if err != nil {
		// shadow-first：并发校验是新增硬门，查询故障（含老库没建 bots 表）
		// 先告警放行，不把一个辅助约束变成“工单全派不出去”的单点。
		log.Printf("[superagent] core: bot %s 并发上限查询失败，跳过校验: %v", botID, err)
		return nil
	}
	if !found {
		return nil
	}
	if max <= 0 {
		max = 1 // 与 bot.EffectiveMaxParallel 同语义：0 = 默认 1（同一 Bot 工单串行）
	}
	n, err := store.CountActiveTicketsForBot(ctx, c.db, row.Owner, botID, row.ID)
	if err != nil {
		return err
	}
	if n >= max {
		return fmt.Errorf("ticket: bot %s 并发上限 %d 已满（在办 %d 张）", botID, max, n)
	}
	return nil
}

// withinDir 判断 child 是否在 parent 内（含 parent 本身）。
//
// 两边先转绝对路径再求相对路径：用字符串前缀会在 `D:\\proj` 与 `D:\\proj2` 上误判
// （后者以 parent 为前缀却不属于它）；Windows 大小写不敏感交给 filepath.Rel 处理。
func withinDir(parent, child string) (bool, error) {
	parent = strings.TrimSpace(parent)
	child = strings.TrimSpace(child)
	if parent == "" || child == "" {
		return false, nil
	}
	p, err := filepath.Abs(parent)
	if err != nil {
		return false, fmt.Errorf("abs %q: %w", parent, err)
	}
	c, err := filepath.Abs(child)
	if err != nil {
		return false, fmt.Errorf("abs %q: %w", child, err)
	}
	rel, err := filepath.Rel(p, c)
	if err != nil {
		return false, nil
	}
	if rel == "." {
		return true, nil
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

// List 列出工单。
func (c *Core) List(ctx context.Context, f store.ListTicketsFilter) ([]store.TicketRow, error) {
	if c == nil || c.db == nil {
		return nil, ErrCoreNotReady
	}
	return store.ListTickets(ctx, c.db, f)
}

// AppendEvent 追加一条非状态类审计（消息、提问、尝试等）。
func (c *Core) AppendEvent(ctx context.Context, ev store.TicketEventRow) error {
	if c == nil || c.db == nil {
		return ErrCoreNotReady
	}
	return store.AppendTicketEvent(ctx, c.db, ev)
}

// Events 按 seq 升序读审计（增量可传 afterSeq）。
func (c *Core) Events(ctx context.Context, ticketID string, afterSeq int64, limit int) ([]store.TicketEventRow, error) {
	if c == nil || c.db == nil {
		return nil, ErrCoreNotReady
	}
	return store.ListTicketEvents(ctx, c.db, ticketID, afterSeq, limit)
}

// AllowedNext 某个状态的可达目标（供前端展示可做的操作）。
func (c *Core) AllowedNext(s ticket.Status) []ticket.Status {
	return ticket.AllowedNext(s)
}
