import { fetchJson } from './client'

/** 历史账本的一轮（与后端 store.HistoryTurn 对齐）。 */
export interface HistoryTurn {
  session_id: string
  /** 该轮起始 user_message 事件的 seq：点进去后用它定位到那条消息。 */
  event_seq: number
  /** 用户这句话的时间（历史页按它分天）。 */
  timestamp: string
  user_text: string
  /** 该轮的回执摘要（router_reply 优先，其次 ticket_result）；空 = 该轮没出结果。 */
  reply: string
  status: string
  session_title: string
  session_kind: string
  work_dir: string
}

export interface HistoryTurnsResponse {
  turns: HistoryTurn[]
  /** 窗口内总轮次（不受 limit 影响）。 */
  total: number
  days: number
  limit: number
}

/** 会话历史列表的一行（GET /api/history/sessions，设计图 R）。 */
export interface HistorySession {
  session_id: string
  goal: string
  title: string
  work_dir: string
  status: string
  kind: string
  group_id: string
  bot_id: string
  task_count: number
  tokens: number
  created_at: string
}

export interface HistorySessionsResponse {
  sessions: HistorySession[]
  total: number
  days: number
  limit: number
}

/** 会话视图（设计图 R 默认）：按会话聚合任务数与 Token，不是按轮次。 */
export function listHistorySessions(opts: { days?: number; limit?: number; q?: string } = {}): Promise<HistorySessionsResponse> {
  const qs = new URLSearchParams()
  if (opts.days) qs.set('days', String(opts.days))
  if (opts.limit) qs.set('limit', String(opts.limit))
  if (opts.q) qs.set('q', opts.q)
  const suffix = qs.toString() ? `?${qs}` : ''
  return fetchJson<HistorySessionsResponse>(`/history/sessions${suffix}`)
}

/** 历史账本按轮次取（历史页「按天 → 按每次用户发送」）。
 *  days=只看最近几天；limit=最多几轮；q=对用户原话做关键词过滤。 */
export function listHistoryTurns(opts: { days?: number; limit?: number; q?: string } = {}): Promise<HistoryTurnsResponse> {
  const qs = new URLSearchParams()
  if (opts.days) qs.set('days', String(opts.days))
  if (opts.limit) qs.set('limit', String(opts.limit))
  if (opts.q) qs.set('q', opts.q)
  const suffix = qs.toString() ? `?${qs}` : ''
  return fetchJson<HistoryTurnsResponse>(`/history/turns${suffix}`)
}

/** 一轮归属的「天」（本地时区，YYYY-MM-DD）。
 *  用本地时区而不是 UTC：用户在晚上 11 点说的话应该算"今天"，
 *  按 UTC 会跳到昨天（东八区差 8 小时，20:00 之后全错）。 */
export function turnDay(t: HistoryTurn): string {
  const d = new Date(t.timestamp)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

/** 一天的展示标签：「今天」「昨天」「12月5日 周五」「2025年12月5日」。 */
export function dayLabel(day: string): string {
  const [y, m, d] = day.split('-').map(Number)
  const target = new Date(y, m - 1, d)
  const today = new Date()
  today.setHours(0, 0, 0, 0)
  const diffDays = Math.round((today.getTime() - target.getTime()) / 86400000)

  if (diffDays === 0) return '今天'
  if (diffDays === 1) return '昨天'
  const weekday = ['周日', '周一', '周二', '周三', '周四', '周五', '周六'][target.getDay()]
  if (y === today.getFullYear()) return `${m}月${d}日 ${weekday}`
  return `${y}年${m}月${d}日`
}

/** 按天分组（保持后端给的倒序：天倒序、天内轮次倒序）。 */
export function groupTurnsByDay(turns: HistoryTurn[]): { day: string; label: string; turns: HistoryTurn[] }[] {
  const map = new Map<string, HistoryTurn[]>()
  for (const t of turns) {
    const day = turnDay(t)
    const arr = map.get(day)
    if (arr) arr.push(t)
    else map.set(day, [t])
  }
  return [...map.entries()].map(([day, list]) => ({ day, label: dayLabel(day), turns: list }))
}

/** 底账里的一条会话事件（后端 store.SessionEventRecord 的 JSON 形状）。 */
export interface StoredSessionEvent {
  type: string
  agent: string
  message: string
  kind: string
  tool: string
  tool_path: string
  tool_output: string
  tool_error: string
  success: boolean
  timestamp: string
  prompt: string
  input_tokens: number
  output_tokens: number
  detail_json?: string
}

export interface SessionEventsResponse {
  session_id: string
  events: StoredSessionEvent[]
  total: number
}

/**
 * 直接从底账读某会话的完整事件流水。
 *
 * 为什么不用 `GET /api/sessions/:id`：那个端点的事件来自**内存会话对象**。
 * 进程重启后内存会话是从 `session_history` 重建的，只带 3 条
 * （会话启动 / 用户消息 / “运行中断”），完整轨迹仍在 `session_events` 表里
 * ——用户会以为"我刚发的那条不见了"，其实一直在库里（2026-12-07 实证）。
 */
export function listSessionEvents(sessionId: string): Promise<SessionEventsResponse> {
  return fetchJson<SessionEventsResponse>(`/history/sessions/${encodeURIComponent(sessionId)}/events`)
}
