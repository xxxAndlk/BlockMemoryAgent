import { ref } from 'vue'
import type { SessionSummary } from '@/types'
import { listSessions } from '@/api/session'

export function useSessionList() {
  const sessions = ref<SessionSummary[]>([])

  async function loadSessions() {
    try {
      // 与侧栏目录树同口径拉满 1000：目录聚合要覆盖全部工作目录，
      // 默认 200 条截断会让"只在老会话里出现过的目录"从新会话目录卡片里消失。
      sessions.value = (await listSessions(1000)) || []
    } catch {
      sessions.value = []
    }
  }

  return { sessions, loadSessions }
}
