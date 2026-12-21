/** 工单状态的展示口径（中文标签 + Element Plus tag 类型）。
 *
 * 状态机权威在后端 `internal/ticket`；这里只负责「怎么给人看」。
 * 未列出的状态回退成原始值（后端加了新状态也不会显示空白）。
 */
export interface TicketStatusMeta {
  label: string
  type: 'success' | 'warning' | 'danger' | 'info' | 'primary'
  /** 一句话解释这个状态在等什么。 */
  hint: string
}

const STATUS_META: Record<string, TicketStatusMeta> = {
  backlog: { label: '积压', type: 'info', hint: '放回积压队列，等下一轮调度' },
  open: { label: '待派', type: 'info', hint: '工单已开，尚未派给 Bot' },
  ready: { label: '待派', type: 'info', hint: '依赖已满足，等并发位' },
  assigned: { label: '已派', type: 'primary', hint: '已派给 Bot，等它开工' },
  running: { label: '进行中', type: 'primary', hint: 'Bot 正在执行' },
  pending_acceptance: { label: '待验收', type: 'warning', hint: '执行完成，等人审' },
  done: { label: '已完成', type: 'success', hint: '人审通过' },
  failed: { label: '失败', type: 'danger', hint: '执行失败，可重派或改单' },
  discussing: { label: '讨论中', type: 'info', hint: '你说「先别动手」了，Worker 只讨论不执行' },
  blocked: { label: '阻塞', type: 'warning', hint: '依赖没就绪，等上游完成' },
  awaiting_router: { label: '等路由决策', type: 'warning', hint: 'Worker 触限，等路由定续跑或放弃' },
  waiting_human: { label: '等你答复', type: 'warning', hint: 'Worker 在等你回答问题' },
  stopped: { label: '已停止', type: 'info', hint: '常驻任务被显式停止，可以再启动' },
  cancelled: { label: '已取消', type: 'info', hint: '工单被取消' },
}

export function ticketStatusMeta(status: string): TicketStatusMeta {
  return STATUS_META[status] || { label: status || '未知', type: 'info', hint: '' }
}

/** 终态：不再占用并发位，也不会再自行变化。 */
export function isTerminalTicket(status: string): boolean {
  // stopped 也是终态（S6）：常驻任务被显式停止后不会再自行变化。
  return status === 'done' || status === 'failed' || status === 'cancelled' || status === 'stopped'
}

/** 需要人处理的工单（工作台「等我处理」与群页置顶）。 */
export function needsHuman(status: string): boolean {
  return status === 'pending_acceptance' || status === 'failed'
}

/** 把 token 数写成好读的 k/M。 */
export function formatTokens(n: number): string {
  if (!n) return '0'
  if (n < 1000) return String(n)
  if (n < 1000000) return `${(n / 1000).toFixed(n < 10000 ? 1 : 0)}k`
  return `${(n / 1000000).toFixed(1)}M`
}
