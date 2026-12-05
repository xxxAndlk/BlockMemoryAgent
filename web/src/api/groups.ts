import { fetchJson } from './client'

/** 群（与后端 store.BotGroupRow 对齐）。群 = 项目边界：工单工作目录只能落在群目录内。 */
export interface BotGroup {
  id: string
  owner: string
  name: string
  work_dir: string
  project_key: string
  description: string
  router_bot_id: string
  created_at: string
  updated_at: string
  archived: boolean
}

/** 群成员（与后端 store.BotGroupMemberRow 对齐；已退群的行 left_at 非空，接口只返在线成员）。 */
export interface BotGroupMember {
  group_id: string
  bot_id: string
  owner: string
  member_role: string
  joined_at: string
}

export interface CreateGroupRequest {
  name: string
  work_dir?: string
  description?: string
  bots?: string[]
  router_bot_id?: string
}

export interface CreateGroupResponse {
  group: BotGroup
  /** 同一工作目录下已有的群（仅提示，不拦截——同目录多群是允许的）。 */
  existing?: BotGroup[]
  hint?: string
  /** 建群时拉人失败的 Bot（群已建好，可重试）。 */
  member_errors?: string[]
}

export interface UpdateGroupRequest {
  name?: string
  work_dir?: string
  description?: string
}

export function listGroups(includeArchived = false): Promise<{ groups: BotGroup[] }> {
  return fetchJson(`/groups${includeArchived ? '?include_archived=1' : ''}`)
}

export function createGroup(req: CreateGroupRequest): Promise<CreateGroupResponse> {
  return fetchJson('/groups', { method: 'POST', body: JSON.stringify(req) })
}

/**
 * 按工作目录"确保有一个群"（总管直聊入口）。
 *
 * 进来就能对总管说话：目录已有群就复用（reused=true，一个字段不改），没有就建一个
 * 并把启用中的 Bot 全量拉进来。workDir 省略 → 落进程默认工作目录。
 */
export function ensureGroup(workDir?: string): Promise<{ group: BotGroup; reused: boolean; member_errors?: string[] }> {
  return fetchJson('/groups/ensure', {
    method: 'POST',
    body: JSON.stringify(workDir ? { work_dir: workDir } : {}),
  })
}

export function getGroup(id: string): Promise<{ group: BotGroup }> {
  return fetchJson(`/groups/${id}`)
}

export function updateGroup(id: string, req: UpdateGroupRequest): Promise<{ group: BotGroup }> {
  return fetchJson(`/groups/${id}`, { method: 'PUT', body: JSON.stringify(req) })
}

/** 让轻量模型按群里的需求重新取名（返回「××工作群」）；context 可选=首句/最近几条发言。 */
export function autoNameGroup(id: string, context?: string): Promise<{ name: string }> {
  return fetchJson(`/groups/${id}/auto-name`, { method: 'POST', body: JSON.stringify({ context: context || '' }) })
}

/** 归档群（软删除：群比会话长命，底账不物理删）。 */
export function archiveGroup(id: string): Promise<{ archived: string }> {
  return fetchJson(`/groups/${id}`, { method: 'DELETE' })
}

export function listGroupMembers(id: string): Promise<{ members: BotGroupMember[] }> {
  return fetchJson(`/groups/${id}/members`)
}

/** 拉 Bot 进群。 */
export function addGroupMember(id: string, botId: string): Promise<{ members: BotGroupMember[] }> {
  return fetchJson(`/groups/${id}/members`, { method: 'POST', body: JSON.stringify({ bot_id: botId }) })
}

/** 踢 Bot 出群：只决定以后还能不能派给它，已认领的工单继续跑完。 */
export function removeGroupMember(id: string, botId: string): Promise<{ members: BotGroupMember[] }> {
  return fetchJson(`/groups/${id}/members/${botId}`, { method: 'DELETE' })
}

/** 指定群总管（Router 只能在这个群的成员里挑人执行工单）。 */
export function setGroupRouter(id: string, botId: string): Promise<{ router_bot_id: string }> {
  return fetchJson(`/groups/${id}/router`, { method: 'POST', body: JSON.stringify({ bot_id: botId }) })
}
