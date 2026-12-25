package bootstrap

// fresh_loop.go 纯净循环模式（fresh-episode loop）的运行时装配与循环看门狗。
//
// 职责边界：只管开启了 FreshLoop 的会话（agentSvc.IsFreshLoopSession）；其他会话完全不受影响。
// 闭环：create_worker（全新 Bot）→ assign_ticket（预检从未接过本循环其它单）→ Executor
// 带 WithFreshLoopWorker 派发（禁热驻、禁跨任务记忆）→ 完成回调落 pending_acceptance 后
// 立即退役 Bot（名册归档 + 角色/模型注销 + 邮箱与 Redis 热层清空）→ 路由 review_ticket
// 验收 → 下一单（新 Bot）→ finish_loop 终止；看门狗兜底处理停滞与漏唤醒。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/domain/role"
	"github.com/blockmemory/agent/backend/internal/domain/subagent"
	"github.com/blockmemory/agent/backend/internal/model"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/superagent"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

type freshLoopRuntimeDeps struct {
	db       *sql.DB
	owner    string
	roster   bot.Roster
	roles    *role.Registry
	mf       *model.ModelFactory
	disp     *subagent.Dispatcher
	svc      *agent.ReactService
	agentMsg *store.AgentMsgRedisStore
	core     *superagent.Core
	w        *superagentWiring

	mu           sync.Mutex
	retired      map[string]bool
	kickCooldown map[string]time.Time
	loopDone     map[string]bool
}

func registerFreshLoopRuntime(
	ctx context.Context,
	db *sql.DB,
	owner string,
	roster bot.Roster,
	roleRegistry *role.Registry,
	modelFactory *model.ModelFactory,
	disp *subagent.Dispatcher,
	svc *agent.ReactService,
	agentMsg *store.AgentMsgRedisStore,
	w *superagentWiring,
) *freshLoopRuntimeDeps {
	if db == nil || svc == nil || w == nil || w.Core == nil || w.Deps == nil {
		return nil
	}
	rt := &freshLoopRuntimeDeps{
		db: db, owner: owner, roster: roster, roles: roleRegistry, mf: modelFactory,
		disp: disp, svc: svc, agentMsg: agentMsg, core: w.Core, w: w,
		retired: make(map[string]bool), kickCooldown: make(map[string]time.Time), loopDone: make(map[string]bool),
	}

	isFresh := func(c context.Context, sid string) bool {
		return svc.IsFreshLoopSession(c, sid)
	}
	w.Deps.IsFreshLoopSession = isFresh
	w.Deps.FreshLoopDefaultWorkDir = func(c context.Context, sid string) string {
		return rt.sessionWorkDir(sid)
	}
	w.Deps.FreshLoopRetire = func(c context.Context, botID, reason string) error {
		return rt.retireBot(c, botID, reason, false)
	}
	w.Deps.LoopFinished = func(c context.Context, sid, summary string) error {
		rt.mu.Lock()
		rt.loopDone[sid] = true
		rt.mu.Unlock()
		if err := svc.FinishFreshLoopSession(c, sid); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"brief": "纯净循环全部目标已达成", "tone": "normal", "loop_finished": true,
		})
		_ = svc.AppendRouterReply(c, sid, "【循环完成】"+truncateForWire(summary, 280), string(detail))
		// finish_loop 由路由在自己的轮次里调用，直接返回工具结果让路由当轮结束即可；
		// 若路由结束后又收到迟到的工单回执，尾部块会告诉它「循环已完成，不要再派新单」。
		return nil
	}

	// create_worker 侧的纯净守卫（禁止 bot_id 复用/同名复用/私有目录）。
	if w.WorkerDeps != nil {
		w.WorkerDeps.IsFreshLoopSession = isFresh
		w.WorkerDeps.FreshLoopWorkDir = func(c context.Context, sid string) string {
			return rt.sessionWorkDir(sid)
		}
	}

	// 交付后自动退役：挂在 superagent_wire 完成回调尾部（此时工单已落 pending_acceptance/failed）。
	w.TicketFinishHook = func(c context.Context, ticketID string) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(c), 30*time.Second)
		defer cancel()
		tk, err := w.Core.Get(cctx, ticketID)
		if err != nil || !superagent.IsFreshLoopTicket(tk) {
			return
		}
		if superagent.IsAcceptanceTicket(tk) && ticket.Status(tk.Status) == ticket.StatusPendingAcceptance {
			_, terr := w.Core.Transition(cctx, superagent.TransitionRequest{
				TicketID: ticketID, To: ticket.StatusDone, Actor: ticket.ActorRouter,
				ActorID: "fresh_loop_acceptor_auto", Note: "独立验收单交付报告已归档（路由按报告裁决开发单，不对验收单再验收）",
			})
			if terr != nil {
				log.Printf("[fresh-loop] auto-done acceptance ticket %s failed: %v", ticketID, terr)
			} else {
				log.Printf("[fresh-loop] acceptance ticket %s auto-done, waiting router verdict on dev ticket", ticketID)
			}
		}
		botID := strings.TrimSpace(tk.BotID)
		if botID == "" {
			if attempts, _ := store.ListTicketAttempts(cctx, db, tk.ID); len(attempts) > 0 {
				botID = attempts[0].BotID
			}
		}
		if botID != "" {
			// 非破坏性清理：子 Agent goroutine 此刻正在收尾落 tree.Done，不取消树节点。
			if rerr := rt.retireBot(cctx, botID, "ticket "+ticketID+" delivered status="+tk.Status, true); rerr != nil {
				log.Printf("[fresh-loop] [WARN] 交付自动退役 Bot %s 失败: %v", botID, rerr)
			}
		}
	}

	svc.SetFreshLoopBlockProvider(func(c context.Context, sid string) string {
		return rt.loopStatusBlock(c, sid)
	})

	go rt.runWatchdog(ctx)
	log.Printf("[bootstrap] 纯净循环模式已接线（用完即退役 + 角色/模型/邮箱/热缓存清空 + review_ticket/finish_loop + 15s 看门狗）")
	return rt
}

func (rt *freshLoopRuntimeDeps) sessionWorkDir(sid string) string {
	if wd := strings.TrimSpace(rt.svc.SessionWorkDir(sid)); wd != "" {
		return wd
	}
	return strings.TrimSpace(rt.svc.DefaultWorkDir())
}

// retireBot 退役一个 Bot：注销运行时角色/模型/名册、清实例内存与 Redis 热层缓存、归档 DB 名册行。
// gentle=true 时只清残留运行时索引、不强杀正在收尾的 goroutine（交付自动退役场景）。
func (rt *freshLoopRuntimeDeps) retireBot(ctx context.Context, botID, reason string, gentle bool) error {
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return nil
	}
	rt.mu.Lock()
	if rt.retired[botID] {
		rt.mu.Unlock()
		return nil
	}
	rt.retired[botID] = true
	rt.mu.Unlock()

	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()

	roleID := bot.BotSpec{ID: botID}.RuntimeRoleID()
	agentIDs := rt.agentIDsOfBot(cctx, botID)
	sessionID := rt.sessionIDOfBot(cctx, botID)

	if rt.disp != nil {
		for _, aid := range agentIDs {
			if gentle {
				rt.disp.CleanupFinishedWorker(sessionID, aid, reason)
			} else {
				rt.disp.PurgeWorkerInstance(sessionID, aid, reason)
			}
		}
	}
	if rt.agentMsg != nil {
		for _, aid := range agentIDs {
			if err := rt.agentMsg.ClearMsg(cctx, aid); err != nil {
				log.Printf("[fresh-loop] [WARN] clear redis msgs agent=%s: %v", aid, err)
			}
		}
	}
	if rt.roles != nil {
		if err := rt.roles.Unregister(roleID); err != nil && !errors.Is(err, role.ErrRoleNotFound) {
			log.Printf("[fresh-loop] unregister role %s: %v", roleID, err)
		}
	}
	if rt.mf != nil {
		rt.mf.UnregisterDynamicModelConfig(roleID)
	}
	if rt.roster != nil {
		rt.roster.Remove(botID)
	}
	// 归档 bots 行：幂等（已归档不再报错）。
	_, err := rt.db.ExecContext(cctx,
		`UPDATE bots SET archived = TRUE, enabled = FALSE, updated_at = now() WHERE id = $1`, botID)
	if err != nil {
		rt.mu.Lock()
		delete(rt.retired, botID)
		rt.mu.Unlock()
		return fmt.Errorf("archive bot row %s: %w", botID, err)
	}
	log.Printf("[fresh-loop] BOT RETIRED & WIPED: bot_id=%s role=%s instances=%d gentle=%v reason=%s",
		botID, roleID, len(agentIDs), gentle, reason)
	return nil
}

func (rt *freshLoopRuntimeDeps) agentIDsOfBot(ctx context.Context, botID string) []string {
	rows, err := rt.db.QueryContext(ctx,
		`SELECT agent_id FROM ticket_attempts WHERE bot_id = $1 AND agent_id <> '' ORDER BY started_at DESC`, botID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if rows.Scan(&s) == nil && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (rt *freshLoopRuntimeDeps) sessionIDOfBot(ctx context.Context, botID string) string {
	var s string
	_ = rt.db.QueryRowContext(ctx,
		`SELECT session_id FROM tickets WHERE bot_id = $1 ORDER BY created_at DESC LIMIT 1`, botID).Scan(&s)
	return s
}

// loopStatusBlock 纯净循环每轮尾部状态块：路由始终知道「当前不能停、下一步做什么、
// 哪些 Bot 已退役不可再用」，避免压缩或长历史让它退回「等用户 /accept」的旧提示。
func (rt *freshLoopRuntimeDeps) loopStatusBlock(ctx context.Context, sid string) string {
	en, fin := rt.svc.FreshLoopStatus(ctx, sid)
	if !en {
		return ""
	}
	if fin {
		return "【纯净循环·已完成】本轮纯净循环已通过 finish_loop 正式结束。不要再新建或派发任何工单；如有迟到回执，直接用一句简短 report_to_user 告知结果已并入总结即可（若已有 finish_loop 总结则无需重复发报告）。"
	}
	rows, err := store.ListTickets(ctx, rt.db, store.ListTicketsFilter{
		Owner: rt.owner, SessionID: sid, Limit: 100,
	})
	if err != nil {
		return ""
	}
	counts := map[string]int{}
	var pendingAccept, running, readyFailed []string
	for _, r := range rows {
		if !superagent.IsFreshLoopTicket(&r) {
			continue
		}
		st := ticket.Status(r.Status)
		counts[string(st)]++
		switch st {
		case ticket.StatusPendingAcceptance:
			if superagent.IsAcceptanceTicket(&r) {
				continue
			}
			pendingAccept = append(pendingAccept, r.ID+"《"+shortLoopTitle(r.Title)+"》")
		case ticket.StatusRunning, ticket.StatusAssigned:
			if superagent.IsAcceptanceTicket(&r) {
				running = append(running, r.ID+"[验收中]（bot="+r.BotID+"）")
			} else {
				running = append(running, r.ID+"（bot="+r.BotID+"）")
			}
		case ticket.StatusReady, ticket.StatusFailed, ticket.StatusBacklog:
			readyFailed = append(readyFailed, r.ID+"["+st.Label()+"]《"+shortLoopTitle(r.Title)+"》")
		}
	}
	var b strings.Builder
	b.WriteString("【纯净循环·进行中和硬纪律】\n")
	fmt.Fprintf(&b, "工单统计：待验收 %d｜执行中 %d｜待派发/失败 %d｜已完成 done %d。\n",
		counts[string(ticket.StatusPendingAcceptance)], counts[string(ticket.StatusRunning)]+counts[string(ticket.StatusAssigned)],
		counts[string(ticket.StatusReady)]+counts[string(ticket.StatusFailed)]+counts[string(ticket.StatusBacklog)], counts[string(ticket.StatusDone)])
	b.WriteString("1. 闭环规则：任务给路由 → 路由派给对口 Bot（create_worker 不传 bot_id 造全新 Bot，禁止用内置预置 Bot 或旧 Bot）→ Bot 干活交付（交付后系统自动退役该 Bot）→ 回执到路由 → 路由验收（开发单用 review_ticket；派独立验收单时 create_ticket 传 purpose=acceptance 并在 goal 写清核验哪张原单——验收单交付后自动归档 done，报告供你 review 原开发单，绝不为验收单再派验收员）→ 全部目标达成调 finish_loop。\n")
	b.WriteString("   验收节奏：开发单回执到了若决定派验收员，先 create_worker + create_ticket(purpose=acceptance)，在验收单交付回执到来之前，开发单保持待验收是正常的——安静等验收报告，不要提前 review_ticket 开发单。\n")
	b.WriteString("2. **绝对不能复用上一轮 Bot，也绝对不能只开单就结束等待人工 /accept**——纯净循环里验收由你用 review_ticket 完成。\n")
	if len(pendingAccept) > 0 {
		fmt.Fprintf(&b, "【下一步】有 %d 张待验收工单：%s。请立即验收（review_ticket）或派一个全新验收 Bot 去独立核验产物后再裁决。\n",
			len(pendingAccept), strings.Join(pendingAccept, "、"))
	} else if len(running) > 0 {
		fmt.Fprintf(&b, "【下一步】当前正在执行的工单：%s。Worker 跑完会自动回执给你，不要重复派同一单。\n", strings.Join(running, "、"))
	} else if len(readyFailed) > 0 {
		fmt.Fprintf(&b, "【下一步】以下工单可派工但未执行：%s。请立即 create_worker 造全新 Bot 并 assign_ticket（failed 先 reroll_ticket 回 ready）。\n", strings.Join(readyFailed, "、"))
	} else {
		b.WriteString("【下一步】当前没有未闭环工单。如果总目标还有未完成的部分，立即开下一张工单并派全新 Bot；如果总目标已彻底完成且经过验证，调用 finish_loop。\n")
	}
	return b.String()
}

func shortLoopTitle(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 20 {
		return string(r[:20])
	}
	return string(r)
}

// runWatchdog 纯净循环看门狗：兜底处理路由回执唤醒丢失、模型停在不闭环的位置等情况。
// WakeSuspended 本身对 running/awaiting_clarify 返回 false（不会打断在跑的一轮），
// 所以看门狗只会在路由「停下来没干活」时推它一把。
func (rt *freshLoopRuntimeDeps) runWatchdog(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			rt.watchdogTick(ctx)
		}
	}
}

func (rt *freshLoopRuntimeDeps) watchdogTick(ctx context.Context) {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	// 找出所有仍处于开启状态的纯净循环会话（meta_memory 里有 fresh_loop enabled=true）。
	rows, err := rt.db.QueryContext(cctx, `
SELECT session_id, COALESCE(meta_memory::text, '[]') FROM session_history
WHERE kind = 'router_home' AND meta_memory::text LIKE '%fresh_loop%'
ORDER BY created_at DESC LIMIT 30`)
	if err != nil {
		return
	}
	defer rows.Close()

	type cand struct{ sid, meta string }
	var cands []cand
	for rows.Next() {
		var c cand
		if rows.Scan(&c.sid, &c.meta) == nil {
			cands = append(cands, c)
		}
	}
	for _, c := range cands {
		// 必须真是当前开启且未 finish 的（FreshLoopStatus 走内存/恢复后的精确判断）。
		en, fin := rt.svc.FreshLoopStatus(cctx, c.sid)
		if !en || fin {
			continue
		}
		status, ok := rt.svc.GetSessionStatus(c.sid)
		if ok && status == "running" {
			continue // 路由正在跑一轮，别打断
		}
		// 有正在跑的工单时不踢（Worker 还在干活）。
		tks, err := store.ListTickets(cctx, rt.db, store.ListTicketsFilter{
			Owner: rt.owner, SessionID: c.sid, Limit: 100,
		})
		if err != nil {
			continue
		}
		hasActive, hasPendingReview := false, false
		for _, r := range tks {
			if !superagent.IsFreshLoopTicket(&r) {
				continue
			}
			switch ticket.Status(r.Status) {
			case ticket.StatusRunning, ticket.StatusAssigned:
				// 孤儿单检测：进程重启后内存里已无执行体，但 DB 工单还是 running/assigned。
				// 判据：attempt 最近一次启动时间 > 90s 前，且所有关联 agent 都不在 dispatcher 内存。
				if rt.isOrphanTicket(cctx, &r) {
					log.Printf("[fresh-loop] 孤儿工单 %s（bot=%s）判定进程中断已失联，标记 failed 交路由重接", r.ID, r.BotID)
					if strings.TrimSpace(r.BotID) != "" {
						_ = rt.retireBot(cctx, r.BotID, "orphan ticket after restart "+r.ID, false)
					}
					_, terr := rt.core.Transition(cctx, superagent.TransitionRequest{
						TicketID: r.ID, To: ticket.StatusFailed, Actor: ticket.ActorSystem,
						ActorID: "fresh_loop_watchdog", Note: "执行实例已随进程重启失联（孤儿单自动回收），可 reroll 或新建工单派新 Bot",
					})
					if terr != nil {
						log.Printf("[fresh-loop] [WARN] 孤儿工单 %s 标记 failed 失败: %v", r.ID, terr)
						hasActive = true
					}
					continue
				}
				hasActive = true
			case ticket.StatusPendingAcceptance:
				if !superagent.IsAcceptanceTicket(&r) {
					hasPendingReview = true
				}
			}
		}
		// 只要还有任何一张在跑工单（开发单或验收单）就不催：Worker 交付后 outbox 会自
		// 动唤醒路由；上次实证「验收员在跑但原单 pendingReview」导致看门狗每 40s 催路由
		// 提前 review pass=true，属于误催。现在只在没有任何在跑单时兜底。
		if hasActive {
			continue
		}
		rt.mu.Lock()
		last := rt.kickCooldown[c.sid]
		if time.Since(last) < 40*time.Second {
			rt.mu.Unlock()
			continue
		}
		rt.kickCooldown[c.sid] = time.Now()
		rt.mu.Unlock()

		reason := "纯净循环检查：当前没有在跑工单且循环尚未 finish_loop。"
		if hasPendingReview {
			reason = "纯净循环检查：有工单待验收（pending_acceptance），请立即 review_ticket 或派全新验收 Bot。"
		}
		wake := "【系统·纯净循环看门狗】" + reason +
			" 请阅读尾部【纯净循环·进行中和硬纪律】并立即推进下一步（严禁复用旧 Bot，严禁等待人工 /accept）。" +
			"如果总目标已全部完成，调用 finish_loop 结束循环。"
		if rt.svc.WakeFreshLoop(c.sid, wake) {
			log.Printf("[fresh-loop] watchdog woke session %s (status=%s pendingReview=%v)", c.sid, status, hasPendingReview)
		}
	}
}

// isOrphanTicket 判断执行态工单是否已失去进程内执行体（重启孤儿单）。
func (rt *freshLoopRuntimeDeps) isOrphanTicket(ctx context.Context, tk *store.TicketRow) bool {
	if rt.disp == nil || tk == nil {
		return false
	}
	attempts, err := store.ListTicketAttempts(ctx, rt.db, tk.ID)
	if err != nil || len(attempts) == 0 {
		// 还没建 attempt（刚 assigned 的毫秒级窗口）：不动，宽限保护。
		return false
	}
	a := attempts[0] // ListTicketAttempts 按 attempt_no DESC
	if a.StartedAt == nil || time.Since(*a.StartedAt) < 90*time.Second {
		return false // 启动未满 90s 宽限期，可能是刚起 goroutine 或上下文未绑，保守不动
	}
	for _, att := range attempts {
		if att.AgentID != "" && rt.disp.HasActiveAgent(att.AgentID) {
			return false
		}
	}
	return true
}
