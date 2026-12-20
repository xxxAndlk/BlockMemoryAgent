import { fetchJson } from './client'

/** 首页概览（GET /api/overview，设计图 I 屏）。
 *
 * 数据全部由后端 SQL 聚合：session_history / tickets / session_logs。
 * 与 /metrics/timeline 的区别：重启后仍然有历史（timeline 只扫内存会话事件）。
 */
export interface OverviewSessions {
  active: number
  today: number
  total: number
}

export interface OverviewTasks {
  total: number
  running: number
  pending_acceptance: number
  queue: number
  resident_running: number
}

export interface OverviewTokens {
  today: number
  yesterday: number
  daily_budget: number
}

export interface OverviewPassRate {
  rate: number
  sample: number
  window_days: number
}

export interface OverviewPoint {
  time: string
  tokens: number
}

export interface OverviewResponse {
  sessions: OverviewSessions
  tasks: OverviewTasks
  tokens: OverviewTokens
  pass_rate: OverviewPassRate
  token_trend: OverviewPoint[]
  default_work_dir?: string
  generated_at: string
}

export function getOverview(): Promise<OverviewResponse> {
  return fetchJson('/overview')
}
