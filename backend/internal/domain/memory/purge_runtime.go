package memory

// purge_runtime.go 只清理指定 agentID 在 Pipeline 进程内存中的事件与压缩缓存。
//
// 边界纪律（底账 append-only）：
//   - **绝不**物理删除 PostgreSQL 的 agent_events / agent_compress_states（那是审计底账）；
//   - 只清内存 map，防止长进程里每轮新 Bot 的内存索引无限累积；
//   - 新轮 Bot 拥有全新的实例 ID，本就不会按旧 agentID 读取；这层清理是纵深防御与内存回收。

// PurgeAgentRuntimeMemory 清理指定 agentID 的进程内存缓存（幂等）。
func (p *Pipeline) PurgeAgentRuntimeMemory(agentID string) {
	if p == nil || agentID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.events, agentID)
	delete(p.compressStates, agentID)
	delete(p.compressLoaded, agentID)
	delete(p.eventsLoaded, agentID)
}
