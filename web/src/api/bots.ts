import { fetchJson } from './client'

/** Bot 规格（与后端 bot.BotSpec 对齐）。 */
export interface BotSpec {
  id: string
  owner: string
  name: string
  avatar: string
  /** 职责（必填）：做什么、做到什么程度、不碰什么。这是 Bot 与 Bot 唯一的差别。 */
  duties: string
  /** 一句话：什么活找他。总管据此选人。 */
  description: string
  /** 人设（可选）：说话风格与关注点，与能力分开。 */
  persona: string
  /** 工具面 = 权限边界（逐个过工具目录校验，不得含派发类工具）。 */
  tools: string[]
  skills: string[]
  /** 模型注册表条目 ID；空或 BOT_MODEL_AUTO = 继承 domain 的模型配置。 */
  model_id: string
  thinking: string
  temperature: number
  wall_clock_min: number
  max_parallel: number
  ask_budget: number
  builtin: boolean
  enabled: boolean
}

/** 新建/编辑请求体（编辑时 id 必填；空字段由后端沿用旧值）。 */
export interface BotPayload {
  id?: string
  name: string
  avatar?: string
  duties: string
  description?: string
  persona?: string
  tools?: string[]
  skills?: string[]
  model_id?: string
  thinking?: string
  temperature?: number
  wall_clock_min?: number
  max_parallel?: number
  ask_budget?: number
  enabled?: boolean
}

export interface BotCatalog {
  tools: string[]
  /** 8 个预置 Bot：它们是模板不是类型，复制来改即可。 */
  templates: BotSpec[]
  default_tools: string[]
  note?: string
}

/** 显式“自动跟随 domain”。不能与空串混用：内置 Bot 播种会回填空的 model_id。 */
export const BOT_MODEL_AUTO = '__auto__'

export function listBots(): Promise<{ bots: BotSpec[]; count: number }> {
  return fetchJson('/bots')
}

export function getBotCatalog(): Promise<BotCatalog> {
  return fetchJson('/bots/catalog')
}

export function createBot(req: BotPayload): Promise<{ bot: BotSpec }> {
  return fetchJson('/bots', { method: 'POST', body: JSON.stringify(req) })
}

export function updateBot(id: string, req: BotPayload): Promise<{ bot: BotSpec }> {
  return fetchJson(`/bots/${id}`, { method: 'PUT', body: JSON.stringify(req) })
}

/** 归档 Bot（软删除，历史工单的归属靠 bot id 不变）。 */
export function archiveBot(id: string): Promise<{ archived: string }> {
  return fetchJson(`/bots/${id}`, { method: 'DELETE' })
}

export function reloadBots(): Promise<{ count: number }> {
  return fetchJson('/bots/reload', { method: 'POST' })
}

/** 只改 Bot 的模型/思考档（专用端点，不重校验历史工具目录）。
 *  模型配置页用它把 Worker 从失效模型上切走；BOT_MODEL_AUTO = 继承 domain。 */
export function updateBotModel(bot: BotSpec, modelId: string, thinking = ''): Promise<{ bot: BotSpec }> {
  return fetchJson(`/bots/${bot.id}/model`, {
    method: 'PUT',
    body: JSON.stringify({ model_id: modelId, thinking }),
  })
}

export interface BotRuntimeModelInfo {
  model_id: string
  model_name: string
  model_label: string
  selected_label: string
  fallback_used: boolean
  in_cooldown: boolean
  mode: string
}

export function getBotRuntimeModels(): Promise<{ models: Record<string, BotRuntimeModelInfo> }> {
  return fetchJson('/bots/runtime-models')
}
