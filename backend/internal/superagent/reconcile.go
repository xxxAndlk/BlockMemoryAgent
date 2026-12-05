package superagent

// reconcile.go 启动时的会话树 ↔ 工单最小对账（B5）。
//
// **为什么不改状态**：进程被杀时 Worker 可能正跑到一半。重置成 ready 会让同一
// 张单跑第二遍（产物被覆盖、token 白烧），重置成 failed 又可能把一个实际上已经
// 干完的单判死。所以这里只做**只读核对 + 落一条审计**，把"重启后没收尾的工单"
// 显式记进事件流，让人（或总管下一轮）据此决定 reroll 还是继续等。
//
// 真正的不丢机制在别处：工单状态与 attempt 行本来就是落库的；回执由 outbox 重放
//（见 outbox.go）。对账只补"可观测性"这一块。

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"strings"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

// ticketKindOrOnce 空值按 once（存量行与老调用方零影响）。
func ticketKindOrOnce(k string) string {
	if strings.TrimSpace(k) == "" {
		return string("once")
	}
	return k
}

// ReconcileResult 对账结果（供启动日志与自检展示）。
type ReconcileResult struct {
	// Resident 需要重新拉起的常驻任务（S6）：running 态 + ticket_kind=resident。
	// 调用方拿它去 Run 一遍（幂等键 (ticket_id, attempt_no) 防重复起）。
	Resident []string
	// Scanned 扫到的在办工单数（assigned/running/discussing/awaiting_router）。
	Scanned int
	// Suspect 找到了 attempt 但没见收尾记录的工单数（已落审计）。
	Suspect int
}

// ReconcileOpenTickets 启动时跑一次最小对账：把"重启后仍在执行态"的工单记一笔审计。
//
// 幂等：同一张单每次重启都会记一条 `runtime_suspect`，这是**期望行为**——
// 它就是"这一轮启动时它还挂着"的时间线，不是重复噪音（一次重启一条）。
func ReconcileOpenTickets(ctx context.Context, db *sql.DB, owner string) ReconcileResult {
	var res ReconcileResult
	if db == nil {
		return res
	}
	rows, err := store.ListTickets(ctx, db, store.ListTicketsFilter{
		Owner: owner, Limit: 200,
		Statuses: []string{
			string(ticket.StatusAssigned), string(ticket.StatusRunning),
			string(ticket.StatusDiscussing), string(ticket.StatusAwaitingRouter),
		},
	})
	if err != nil {
		log.Printf("[superagent] 对账：列在办工单失败: %v", err)
		return res
	}
	res.Scanned = len(rows)
	for _, row := range rows {
		attempts, err := store.ListTicketAttempts(ctx, db, row.ID)
		if err != nil {
			log.Printf("[superagent] 对账：读 attempt 失败 ticket=%s: %v", row.ID, err)
			continue
		}
		unfinished := false
		for _, a := range attempts {
			if a.Status == "dispatched" || a.Status == "running" {
				unfinished = true
				break
			}
		}
		if !unfinished {
			continue
		}
		// **常驻任务是这条规律的例外**（S6，2026-12-06）：一次性任务随进程中断
		// 就是断了（重跑会覆盖产物，留给人工处置是对的），但常驻任务不该因为
		// 重启就悄悄死掉——用户以为"它一直在监听"，实际早停了，这比报错更糟。
		//
		// 恢复动作由调用方注入（reconcile 不 import 派发层，依赖规则），这里只
		// 把它标出来。幂等键是 (ticket_id, attempt_no)：重启重放不重复起。
		if row.TicketKind == string(ticket.KindResident) && row.Status == string(ticket.StatusRunning) {
			res.Resident = append(res.Resident, row.ID)
		}
		res.Suspect++
		detail, _ := json.Marshal(map[string]any{
			"attempt_no": row.AttemptNo, "status": row.Status,
			"note": "服务启动时该工单仍在执行态（可能随上次进程中断），未改动状态，等待人工处置",
		})
		if err := store.AppendTicketEvent(ctx, db, store.TicketEventRow{
			TicketID: row.ID, Owner: row.Owner, Kind: "runtime_suspect",
			FromStatus: row.Status, ToStatus: row.Status,
			ActorType: string(ticket.ActorSystem), ActorID: "reconcile",
			Detail: detail,
		}); err != nil {
			log.Printf("[superagent] 对账：落审计失败 ticket=%s: %v", row.ID, err)
		}
	}
	if res.Scanned > 0 {
		log.Printf("[superagent] 启动对账：在办工单 %d 张，其中 %d 张执行中状态可能已中断（只记审计，不改状态）",
			res.Scanned, res.Suspect)
	}
	return res
}
