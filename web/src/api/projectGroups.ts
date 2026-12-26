import { fetchJson } from './client'
import type { TicketRow } from './tickets'

export interface ProjectChatRoom {
  group_id: string
  owner: string
  session_id: string
  work_dir: string
  goal: string
  lead_bot_id: string
  status: string
  summary: string
}

export interface ProjectChatMessage {
  id: number
  group_id: string
  sender_bot_id: string
  sender_name: string
  sender_role: string // user / lead / member / system / router
  content: string
  mentions: string[] | string
  mention_all: boolean
  kind: string // text / ticket / notice / question / decision
  ticket_id: string
  reply_to_id: number
  created_at: string
}

export interface ProjectChatMember {
  bot_id: string
  name: string
  role: string
}

export interface ProjectOpenQuestion {
  id: string
  group_id: string
  question: string
  scope: string
  status: string
  resolution: string
  created_at: string
}

export interface ProjectGroupOverview {
  room: ProjectChatRoom | null
  group?: { name?: string } | null
  messages: ProjectChatMessage[]
  members: ProjectChatMember[]
  questions: ProjectOpenQuestion[]
  tickets: TicketRow[]
}

export function getProjectGroupBySession(sessionId: string): Promise<ProjectGroupOverview> {
  return fetchJson(`/project-groups/session/${encodeURIComponent(sessionId)}`)
}

export function postProjectGroupMessage(groupId: string, content: string, mentions: string[] = [], mentionAll = false): Promise<{ message: ProjectChatMessage }> {
  return fetchJson(`/project-groups/${encodeURIComponent(groupId)}/messages`, {
    method: 'POST',
    body: JSON.stringify({ content, mentions, mention_all: mentionAll }),
  })
}

export function resolveProjectQuestion(questionId: string, resolution: string): Promise<{ ok: boolean }> {
  return fetchJson(`/project-groups/questions/${encodeURIComponent(questionId)}/resolve`, {
    method: 'POST',
    body: JSON.stringify({ resolution }),
  })
}

export function getProjectGroupByGroup(groupId: string): Promise<ProjectGroupOverview> {
  return fetchJson(`/project-groups/${encodeURIComponent(groupId)}/overview`)
}

export interface ProjectGroupRoomSummary {
  group_id: string
  name: string
  work_dir: string
  room_status: string
  session_id: string
  lead_bot_id: string
  summary: string
  last_message: string
  last_at: string
  open_questions: number
}

export function listProjectGroupRooms(): Promise<{ rooms: ProjectGroupRoomSummary[] }> {
  return fetchJson('/project-groups/rooms')
}
