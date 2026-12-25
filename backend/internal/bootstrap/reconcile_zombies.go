package bootstrap

// reconcile_zombies.go 启动对账：把上次进程留下的「僵尸执行单」落成失败终态并唤醒路由。
//
// 背景（2026-12-25 用户实证「最近的AI大事」）：
//   非纯净循环会话此前只跑 ReconcileOpenTickets 记一条 runtime_suspect 审计、不改状态。
//   于是 Worker 随进程重启早就死了，tickets 表却永远停在 running，路由会话永远停在
//   awaiting_child；下次用户点开路由页，恢复逻辑优先挑 awaiting_child，反而把刚跑完的
//   新任务挤掉，页面永远显示「正在做」。
//
// 判据（必须非常保守，绝不误杀刚恢复的实例）：
//   1. 非常驻一次性工单（resident 由既有恢复逻辑处理）；
//   2. 状态 running / assigned；
//   3. 最新 attempt 为 dispatched/running，其 agent_id 在 dispatcher 内存里完全不存在
//      （HasActiveAgent=false：既不在 running 也不在 subMeta）；
//   4. started_at 距今超过 2 分钟宽限期（避免启动恢复过程中抢先判死）。
//
// 命中后：attempt 标 failed、工单 running→failed（assigned 无合法 failed 边则先回 ready 再标失败）、
// 写 Outbox（幂等键 ob-<attemptID>-interrupted，保证回执只投一次，前端报告卡能显示）并唤醒路由。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/domain/subagent"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/internal/superagent"
	"github.com/blockmemory/agent/backend/internal/ticket"
)

const zombieGracePeriod = 2 * time.Minute

func reconcileZombieTickets(
	ctx context.Context,
	db *sql.DB,
	owner string,
	disp *subagent.Dispatcher,
	core *superagent.Core,
	svc *agent.ReactService,
) int {
	if db == nil || disp == nil || core == nil {
		return 0
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()

	rows, err := store.ListTickets(cctx, db, store.ListTicketsFilter{
		Owner: owner, Limit: 300,
		Statuses: []string{string(ticket.StatusRunning), string(ticket.StatusAssigned)},
	})
	if err != nil {
		log.Printf("[reconcile] 查僵尸单失败: %v", err)
		return 0
	}

	reconciled := 0
	affectedSessions := map[string]bool{}
	for _, row := range rows {
		if row.TicketKind == string(ticket.KindResident) {
			continue
		}
		attempts, err := store.ListTicketAttempts(cctx, db, row.ID)
		if err != nil || len(attempts) == 0 {
			continue
		}
		latest := attempts[0]
		if latest.Status != "running" && latest.Status != "dispatched" {
			continue
		}
		if latest.AgentID != "" && disp.HasActiveAgent(latest.AgentID) {
			continue // 本进程还活着，绝不动
		}
		startAt := row.UpdatedAt
		if latest.StartedAt != nil {
			startAt = *latest.StartedAt
		}
		if time.Since(startAt) < zombieGracePeriod {
			continue
		}

		reason := "执行进程已随服务重启中断（Worker 不在当前进程中运行），任务已标记失败；可在详情页点「重新派活」或让路由重新安排"
		if err := store.FinishTicketAttempt(cctx, db, latest.ID, "failed", reason, 0); err != nil {
			log.Printf("[reconcile] 收尾中断 attempt %s 失败: %v", latest.ID, err)
			continue
		}
		_ = store.SetTicketLastError(cctx, db, row.ID, reason)

		// 状态迁移：running → failed；assigned → ready → 无 Bot 时保留 ready，有 Bot 时直接 failed。
		title := strings.TrimSpace(row.Title)
		if title == "" {
			title = row.Goal
		}
		detail := map[string]any{
			"ticket_id": row.ID, "bot_id": row.BotID,
			"attempt_id": latest.ID, "status": "failed",
			"title": title, "brief": "任务中断：上次执行已随服务重启终止，未完成交付",
			"report":      "上次进程在 Worker 执行期间退出，本会话当时一直在等它的回执。原执行者已不存在，不会再有结果送达。\n你可以点「重新派活」让原执行者接着重跑，或直接在下方告诉路由换个人来做。",
			"interrupted": true,
		}
		payload, _ := json.Marshal(map[string]any{
			"text":   fmt.Sprintf("【工单失败·执行中断】%s\n原因：%s", title, reason),
			"detail": detail,
		})
		outboxRow := &store.OutboxRow{
			ID:        "ob-" + latest.ID + "-interrupted",
			Owner:     row.Owner,
			SessionID: row.SessionID,
			GroupID:   row.GroupID,
			TicketID:  row.ID,
			Kind:      "group_notice",
			Payload:   payload,
		}
		if _, err = core.Transition(cctx, superagent.TransitionRequest{
			TicketID: row.ID, To: ticket.StatusFailed, Actor: ticket.ActorSystem, ActorID: "reconcile_zombies",
			Note: "执行随服务重启中断，标记失败", Outbox: outboxRow,
		}); err != nil {
			// assigned→ready 后若没有 Bot 是上面分支；走到这里通常是并发迁移，记日志不阻断。
			log.Printf("[reconcile] →failed ticket=%s: %v", row.ID, err)
			continue
		}
		reconciled++
		affectedSessions[row.SessionID] = true
	}

	if reconciled > 0 {
		log.Printf("[reconcile] 已回收 %d 张僵尸执行单（attempt 标 failed + 回执入队）", reconciled)
	}
	// 唤醒受影响的路由会话：让 Outbox 先投递，再让路由给用户一句人话交代并接着处理未完成事项。
	go func(sids map[string]bool) {
		time.Sleep(5 * time.Second)
		for sid := range sids {
			if strings.TrimSpace(sid) == "" || svc == nil {
				continue
			}
			svc.WakeSuspended(sid, "【系统·中断工单已回收】重启导致中断的执行单已标记失败并附上回执。请检查是否还有未完成的目标：如有未完成且无人在跑的工作，用 reroll_ticket 重开或改派新 Bot 继续（纯净循环会话必须换全新 Bot），并向用户说明结果。")
		}
	}(affectedSessions)
	return reconciled
}
