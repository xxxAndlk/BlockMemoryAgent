import { fetchJson } from './client'

/** 工单状态（与后端 ticket 状态机一致）。 */
export type TicketStatus =
  | 'open'
  | 'ready'
  | 'assigned'
  | 'running'
  | 'pending_acceptance'
  | 'done'
  | 'failed'
  | 'stopped'
  | 'cancelled'

/** 工单（与后端 store.TicketRow 对齐）。 */
export interface TicketRow {
  id: string
  owner: string
  session_id: string
  /** 所属群（项目边界）。 */
  group_id: string
  title: string
  goal: string
  acceptance: string
  status: TicketStatus | string
  /** 任务形态（S6）：once（默认）| resident（常驻，持续跑、显式停止）。 */
  ticket_kind?: string
  bot_id: string
  work_dir: string
  project_key: string
  parent_id: string
  depth: number
  attempt_no: number
  ask_count: number
  spent_tokens: number
  last_error: string
  thread_id?: string
  origin?: string
  source_ref?: string
  /** 在等谁：human|bot|dependency|budget|router。 */
  waiting_on?: string
  risk?: string
  priority: number
  budget_tokens: number
  deadline_at?: string
  created_at: string
  updated_at: string
}

export interface TicketEventRow {
  id: number
  ticket_id: string
  owner: string
  seq: number
  kind: string
  from_status: string
  to_status: string
  actor_type: string
  actor_id: string
  detail?: unknown
  created_at: string
}

export interface TicketAttemptRow {
  id: string
  ticket_id: string
  attempt_no: number
  bot_id: string
  agent_id: string
  status: string
  seed_goal: string
  result_summary: string
  spent_tokens: number
  started_at?: string
  finished_at?: string
}

export interface ListTicketsQuery {
  group?: string
  bot?: string
  session?: string
  project_key?: string
  thread?: string
  waiting_on?: string
  /** 逗号分隔多值，如 `pending_acceptance,assigned`。 */
  status?: string
  limit?: number
}

function queryString(q: ListTicketsQuery): string {
  const parts: string[] = []
  const add = (k: string, v?: string | number) => {
    if (v === undefined || v === null || v === '') return
    parts.push(`${encodeURIComponent(k)}=${encodeURIComponent(String(v))}`)
  }
  add('group', q.group)
  add('bot', q.bot)
  add('session', q.session)
  add('project_key', q.project_key)
  add('thread', q.thread)
  add('waiting_on', q.waiting_on)
  add('status', q.status)
  add('limit', q.limit)
  return parts.length ? `?${parts.join('&')}` : ''
}

export function listTickets(q: ListTicketsQuery = {}): Promise<{ tickets: TicketRow[] }> {
  return fetchJson(`/tickets${queryString(q)}`)
}

/** 验收/退回/取消：走 Gate 控制命令（与群里 /accept 同一条写路径），HTTP 层不改库。 */
export function commandTicket(
  id: string,
  /** accept/return/cancel 是验收线；retry 是失败/中断后重新派活。 */
  command: 'accept' | 'return' | 'cancel' | 'discuss' | 'resume' | 'stop' | 'retry',
  note?: string,
): Promise<{ reply: string }> {
  return fetchJson(`/tickets/${id}/command`, { method: 'POST', body: JSON.stringify({ command, note: note || '' }) })
}

/** 线程面（D1）：最近一次执行者可投递的 agent id（空 = 还没跑过）。 */
export interface TicketThread {
  agent_id: string
  directable: boolean
}

/**
 * 线程内发言（D1）：给这张单的执行 Bot 留一句话。
 *
 * 后端语义不在前端猜测：运行中 → 邮箱注入（下一轮生效，queued=true）；
 * 终态 → 同 ID 复活重跑；没有执行者 → 409。
 */
export function postTicketThread(
  id: string,
  content: string,
): Promise<{ queued: boolean; agent_id: string }> {
  return fetchJson(`/tickets/${id}/thread`, { method: 'POST', body: JSON.stringify({ content }) })
}

export function getTicket(
  id: string,
  afterSeq = 0,
): Promise<{
  ticket: TicketRow
  events: TicketEventRow[]
  attempts: TicketAttemptRow[]
  thread?: TicketThread
  events_error?: string
  attempts_error?: string
}> {
  return fetchJson(`/tickets/${id}${afterSeq > 0 ? `?after_seq=${afterSeq}` : ''}`)
}

/** Worker 对话流里的一条消息（后端 store.BotChatMessage）。 */
export interface BotChatMessage {
  id: number
  role: 'user' | 'assistant' | 'tool' | string
  content: string
  reasoning?: string
  /** assistant 发起的工具调用（JSON 数组：{id,function:{name,arguments}}）。 */
  tool_calls?: unknown[]
  tool_call_id?: string
  /** 属于哪张工单——前端用它画任务分组分隔条。 */
  task_id?: string
  agent_id?: string
  attempt_id?: string
  created_at?: string
}

export interface BotChatPage {
  bot_id: string
  messages: BotChatMessage[]
  has_more: boolean
  next_cursor: number
}

/**
 * 读某个 Worker 的对话流（跨所有任务，按时间正序返回）。
 *
 * 进页面时取最近 50 条（后端默认），滚到底部；上滑时把上一页的 next_cursor
 * 作为 before 再取一页，塞到列表顶部（微信同款）。
 */
export function getBotChat(
  botId: string,
  opts: { before?: number; limit?: number; ticket?: string } = {},
): Promise<BotChatPage> {
  const parts: string[] = []
  if (opts.before) parts.push(`before=${opts.before}`)
  if (opts.limit) parts.push(`limit=${opts.limit}`)
  // ticket：只看这张单的轨迹（从工单页「查看对话」进来）
  if (opts.ticket) parts.push(`ticket=${encodeURIComponent(opts.ticket)}`)
  const qs = parts.length ? `?${parts.join('&')}` : ''
  return fetchJson(`/bots/${encodeURIComponent(botId)}/chat${qs}`)
}
