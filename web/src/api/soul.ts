import { fetchJson } from './client'

/** 当前人格（GET /api/soul，设计图 Q 屏）。 */
export interface SoulInfo {
  name: string
  path: string
  content: string
}

export function getSoul(): Promise<SoulInfo> {
  return fetchJson('/soul')
}

/** 从磁盘热重载 config/soul.md（不改文件；编辑仍由用户在安装目录完成）。 */
export function reloadSoul(): Promise<SoulInfo & { ok: boolean }> {
  return fetchJson('/soul/reload', { method: 'POST' })
}
