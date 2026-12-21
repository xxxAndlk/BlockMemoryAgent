import { fetchJson } from './client'
import type { HealthStatus } from '@/types'

export interface HealthResponse {
  postgres: HealthStatus
  redis: HealthStatus
  llm: HealthStatus
  /** 构建信息（GET /api/health 新增）：版本/提交/构建时间/Go 版本。 */
  build?: { version?: string; commit?: string; built_at?: string; go?: string }
  pid?: number
  uptime_sec?: number
}

export interface StatusResponse {
  program: string
  mode: string
  soul: string
  llm_provider: string
  llm_model: string
  version: string
}

export function getHealth(): Promise<HealthResponse> {
  return fetchJson('/health')
}

export function getStatus(): Promise<StatusResponse> {
  return fetchJson('/status')
}

// ---- 装机能力自检（TODO #18-1 T28）----

export interface CapabilityItem {
  /** 能力名：llm / postgres / redis / embed / plugins / workdir */
  name: string
  ok: boolean
  detail?: string
  /** 缺失的环境变量或配置键 */
  missing?: string[]
  /** ok=false 时的可行动修复提示 */
  hint?: string
}

export interface CapabilitiesResponse {
  items: CapabilityItem[]
  all_ok: boolean
  /** 新会话未选工作目录时的默认落盘根（服务端进程默认工作目录，如 D:\WebApp\bma\workspace） */
  default_work_dir?: string
}

/** 六类能力逐项自检（LLM/PG/Redis/嵌入/插件/工作目录），settings 能力面板数据源。 */
export function getCapabilities(): Promise<CapabilitiesResponse> {
  return fetchJson('/capabilities')
}
