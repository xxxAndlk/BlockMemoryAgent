import { fetchJson } from './client'

/** 模型注册表条目视图（与后端 agent.ModelEntryView 对齐，不含 api_key）。 */
export interface ModelEntryView {
  id: string
  name?: string
  provider: string
  model: string
  base_url?: string
  context_window?: number
  max_output_tokens?: number
  description?: string
  /** 切换允许的角色白名单（缺省=全员可用；按目标角色过滤切换候选）。 */
  selectable_roles?: string[]
  /** 该模型可选的思考档位白名单（off/low/medium/high 子集；缺省=默认四档）。 */
  thinking_levels?: string[]
}

/** 单个可切换角色的当前模型状态（与后端 agent.RoleModelStatus 对齐）。 */
export interface RoleModelStatus {
  role_id: string
  provider: string
  model: string
  model_id?: string
  thinking?: string
  bound: boolean
  /** 已配置的备胎链（role_bindings[].fallback，按降级顺序）。 */
  fallback?: string[]
}

/** GET /api/models 响应（与后端 agent.ModelCatalog 对齐）。 */
export interface ModelCatalog {
  models: ModelEntryView[]
  roles: RoleModelStatus[]
}

/** 新增模型条目请求体（POST /api/models；id 缺省由后端从 model 名生成）。 */
export interface AddModelRequest {
  name?: string
  provider: string
  model: string
  api_key?: string
  base_url?: string
  context_window?: number
  max_output_tokens?: number
  description?: string
  selectable_roles?: string[]
  thinking_levels?: string[]
}

/** 编辑模型条目请求体（PUT /api/models/{id}；id 不可变，api_key 留空 = 保留旧值）。 */
export interface UpdateModelRequest extends AddModelRequest {}

/** 一键全局应用的逐角色结果（与后端 model.RoleApplyResult 对齐）。 */
export interface RoleApplyResult {
  role_id: string
  status: 'ok' | 'skipped' | 'error'
  error?: string
}

export function listModels(): Promise<ModelCatalog> {
  return fetchJson('/models')
}

/** 切换角色绑定模型；后端含最长 60s 连通性探测，超时需放宽到 70s。
 *  thinking 空 = 跟随角色 roles.yaml 配置。 */
export function switchModel(
  role: string,
  modelId: string,
  thinking = '',
): Promise<{ status: string; role: string; model_id: string; provider: string; model: string }> {
  return fetchJson('/models/switch', {
    method: 'POST',
    body: JSON.stringify({ role, model_id: modelId, thinking }),
    timeoutMs: 70000,
  })
}

/** 新增模型条目（落 config/models.json，免重启热更新）。 */
export function addModel(req: AddModelRequest): Promise<{ status: string; id: string }> {
  return fetchJson('/models', {
    method: 'POST',
    body: JSON.stringify(req),
    timeoutMs: 15000,
  })
}

/** 编辑模型条目（id 不可变；api_key 留空 = 保留旧值，本通道不清空密钥）。 */
export function updateModel(id: string, req: UpdateModelRequest): Promise<{ status: string; id: string }> {
  return fetchJson(`/models/${encodeURIComponent(id)}`, {
    method: 'PUT',
    body: JSON.stringify(req),
    timeoutMs: 15000,
  })
}

/** 删除模型条目；Bot 自动跟随默认、角色内部绑定自动重绑；仅实例覆盖/最后一条返回 409。 */
export function deleteModel(id: string): Promise<{ status: string; id: string }> {
  return fetchJson(`/models/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    timeoutMs: 15000,
  })
}

/** 一键把全部可切换角色绑定到同一模型（含思考档覆盖）：
 *  后端探测一次 fail-closed（失败全部保持原绑定），逐角色返回 ok/skipped/error；
 *  探测最长 60s，前端超时放宽到 100s。 */
export function applyModelToAll(
  modelId: string,
  thinking = '',
): Promise<{ status: string; model_id: string; thinking: string; results: RoleApplyResult[] }> {
  return fetchJson('/models/apply-all', {
    method: 'POST',
    body: JSON.stringify({ model_id: modelId, thinking }),
    timeoutMs: 100000,
  })
}

/** 一次模型连通性测试结果（POST /models/test；失败也返回 200 + ok=false）。 */
export interface ModelTestResult {
  model_id: string
  role_id?: string
  provider?: string
  model?: string
  ok: boolean
  latency_ms: number
  error?: string
  error_kind?: string
  hint?: string
  tested_at?: string
}

/** 测试模型条目连通性（单次调用，约 20s 超时；不改绑定）。 */
export function testModel(modelId: string, role = ''): Promise<ModelTestResult> {
  return fetchJson('/models/test', {
    method: 'POST',
    body: JSON.stringify({ model_id: modelId, role }),
    timeoutMs: 30000,
  })
}

/** 保存角色的备胎链（不探测主模型；空数组 = 清空）。 */
export function setRoleFallback(
  role: string,
  fallback: string[],
): Promise<{ status: string; role: string; fallback: string[] }> {
  return fetchJson('/models/fallback', {
    method: 'POST',
    body: JSON.stringify({ role, fallback }),
    timeoutMs: 20000,
  })
}
