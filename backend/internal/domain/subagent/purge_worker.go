package subagent

// purge_worker.go 纯净循环下单个 Bot 实例的运行时回收（一单一 Bot，用完即销毁）。
//
// 与 PurgeSession（会话删除）的区别：这里只清一个子 Agent 实例，绝不动父级（路由）
// 的 pending 计数、ledger、会话级标记——父级路由还要继续派下一轮。

import (
	"log"
)

// HasActiveAgent 该 agentID 当前在本进程 dispatcher 内存中是否仍有执行体（纯净循环看门狗判孤儿单用）。
func (d *Dispatcher) HasActiveAgent(agentID string) bool {
	if d == nil || agentID == "" {
		return false
	}
	if _, ok := d.running.Load(agentID); ok {
		return true
	}
	if v, ok := d.subMeta.Load(agentID); ok {
		_ = v
		return true
	}
	return false
}

// CleanupFinishedWorker 非破坏性清理已交付 Worker 的残留运行时状态：
// 不取消树节点（runSubAgent 收尾 defer 正在把它落 Done），只清内存索引与邮箱。
func (d *Dispatcher) CleanupFinishedWorker(sessionID, agentID, reason string) {
	if d == nil || agentID == "" {
		return
	}
	if d.pool != nil && sessionID != "" {
		if s := d.pool.slot(sessionID, agentID); s != nil {
			d.destroySlot(s, "fresh worker retired")
		}
	}
	d.running.Delete(agentID)
	d.heldTools.Delete(agentID)
	d.purgeAgentMemoryCache(agentID)
	d.clearAgentModel(agentID)
	if d.mailbox != nil {
		d.mailbox.Purge(agentID)
	}
	log.Printf("[subagent] FRESH WORKER CLEANED (non-destructive): session=%s agent=%s reason=%s", sessionID, agentID, reason)
}

// PurgeWorkerInstance 销毁指定 Worker 实例的运行时状态并清空邮箱（强杀，用于清理卡死实例）。
// 幂等：对已回收实例重复调用无副作用。
func (d *Dispatcher) PurgeWorkerInstance(sessionID, agentID, reason string) {
	if d == nil || agentID == "" {
		return
	}
	// 1. 热驻槽：若该实例恰好是热驻槽（正常纯净模式不会进池，防御性处理），先销毁槽。
	if d.pool != nil && sessionID != "" {
		for _, s := range d.pool.slots(sessionID) {
			if s.id == agentID {
				d.destroySlot(s, "fresh worker retired")
			}
		}
		if s := d.pool.slotByID(agentID); s != nil {
			d.destroySlot(s, "fresh worker retired")
		}
	}

	if _, running := d.running.Load(agentID); !running {
		if _, ok := d.subMeta.Load(agentID); !ok {
			// 实例已不在内存跑：只补一次邮箱清理即可，绝不动已完成的历史树节点。
			if d.mailbox != nil {
				d.mailbox.Purge(agentID)
			}
			return
		}
	}
	// 2. 取消仍在跑的执行体（树 Cancel 会触发 cancelFn；subMeta.cancel 兜底）。
	if d.treeFn != nil && sessionID != "" {
		if t := d.treeFn(sessionID); t != nil {
			if node, ok := t.Get(agentID); ok {
				switch node.Status.String() {
				case "running", "paused", "idle":
					t.Cancel(agentID)
				}
			}
		}
	}
	if v, ok := d.subMeta.Load(agentID); ok {
		if meta, _ := v.(*subAgentMeta); meta != nil && meta.cancel != nil {
			meta.cancel()
		}
	}

	// 3. 单节点运行时表清理（不碰 pending / parentSpecs 的路由侧键，避免破坏路由统计）。
	d.running.Delete(agentID)
	d.activity.Delete(agentID)
	d.subMeta.Delete(agentID)
	d.lastWrites.Delete(agentID)
	d.recentActs.Delete(agentID)
	d.heldSkills.Delete(agentID)
	d.heldTools.Delete(agentID)
	d.agentRoles.Delete(agentID)
	d.aggByAgent.Delete(agentID)
	d.continuationStates.Delete(agentID)
	d.pauseRequestMu.Lock()
	delete(d.pauseRequests, agentID)
	d.pauseRequestMu.Unlock()

	d.clearAgentModel(agentID)
	d.purgeAgentMemoryCache(agentID)
	if d.mailbox != nil {
		// 直接 Purge（不发死信回投）：实例已终结，把它的未读邮件回投给路由只会制造噪音。
		d.mailbox.Purge(agentID)
	}
	log.Printf("[subagent] FRESH WORKER RETIRED: session=%s agent=%s reason=%s", sessionID, agentID, reason)
}

// purgeAgentMemoryCache 调用底层记忆流水线的单实例内存缓存清理（若支持）。
func (d *Dispatcher) purgeAgentMemoryCache(agentID string) {
	if d == nil || d.memory == nil || agentID == "" {
		return
	}
	type purger interface{ PurgeAgentRuntimeMemory(string) }
	if p, ok := d.memory.(purger); ok {
		p.PurgeAgentRuntimeMemory(agentID)
	}
}
