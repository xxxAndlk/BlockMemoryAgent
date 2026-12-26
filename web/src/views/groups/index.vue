<script setup lang="ts">
// 总管直聊页（微信群式）：左列群列表（头像 / 名字 / 最后一条 / 时间），右侧当前群的聊天窗口，
// 右上角「···」展开群信息侧栏（成员 / 工单 / 总管 / 归档）。
//
// **落地即总管**（2026-12-05 用户定版）：进页面直接对总管说话——没有 :id 时按进程默认目录
// 调 /api/groups/ensure 拿到"这个目录的群"（已有就复用、没有就建并拉全量 Bot），然后直接进
// 聊天窗口。群只是底下的账本单位，用户不需要先知道它的存在：说需求 → 总管自己找 Worker
// 或复用已有工单。左列群列表是"别的都排后面"的那部分（历史项目），不是入口门槛。
//
// 路由：/groups（未选中群）与 /groups/:id（选中）共用本页，选中态可分享、刷新可恢复。
// 群会话（kind=superagent_home）是本群唯一的"聊天记录"：首次发言时自动建立，之后续发。
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { Session, SessionSummary } from '@/types'
import { listSessions } from '@/api/session'
import { listGroups, type BotGroup } from '@/api/groups'
import { listBots, type BotSpec } from '@/api/bots'
import { listTickets, type TicketRow } from '@/api/tickets'
import { needsHuman } from '@/utils/ticket'
import GroupAvatar from '@/components/GroupAvatar.vue'
import TicketDrawer from '@/components/TicketDrawer.vue'
import GroupChatPane from './GroupChatPane.vue'
import ProjectGroupPane from './ProjectGroupPane.vue'
import { listProjectGroupRooms, getProjectGroupByGroup, type ProjectGroupRoomSummary, type ProjectGroupOverview } from '@/api/projectGroups'
import GroupInfoPanel from './GroupInfoPanel.vue'
import CreateGroupDialog from './CreateGroupDialog.vue'

const route = useRoute()
const router = useRouter()

const groups = ref<BotGroup[]>([])
const bots = ref<BotSpec[]>([])
const sessions = ref<SessionSummary[]>([])
const tickets = ref<TicketRow[]>([])
const loading = ref(false)
const showArchived = ref(false)
const keyword = ref('')
const panelOpen = ref(false)
const pgView = ref<'chat' | 'board'>('chat')
const createVisible = ref(false)
const drawerVisible = ref(false)
const activeTicketId = ref('')

// 项目自治群：group_id → 群摘要（左栏最新消息预览）与当前选中群档案
const projectRooms = ref<Record<string, ProjectGroupRoomSummary>>({})
const pgOverview = ref<ProjectGroupOverview | null>(null)
const isProjectGroup = computed(() => !!pgOverview.value?.room)
const pgOpenQuestions = computed(() => (pgOverview.value?.questions || []).filter((q) => q.status === 'open').length)
const pgTickets = computed(() => pgOverview.value?.tickets || tickets.value.filter((t) => t.group_id === groupId.value))

async function loadProjectRooms() {
  try {
    const r = await listProjectGroupRooms()
    const m: Record<string, ProjectGroupRoomSummary> = {}
    for (const item of r.rooms || []) m[item.group_id] = item
    projectRooms.value = m
  } catch { /* ignore */ }
}

async function probeCurrentGroup(gid: string) {
  pgOverview.value = null
  if (!gid) return
  try {
    const d = await getProjectGroupByGroup(gid)
    if (gid === groupId.value && d.room) pgOverview.value = d
  } catch { /* 普通群或不存在，走普通群视图 */ }
}

function onProjectGroupLoaded(d: ProjectGroupOverview) {
  pgOverview.value = d
  if (d.group && typeof d.group.name === 'string') onGroupRenamed(d.group.name)
  const ms = (d.members || []).map((m) => botMap.value.get(m.bot_id) || ({ id: m.bot_id, name: m.name } as BotSpec))
  groupMembers.value = { ...groupMembers.value, [d.room!.group_id]: ms }
}

const groupId = computed(() => String(route.params.id || ''))

/** 群名跟着第一条消息走：就地改本地对象（标题立即变），再拉一次列表校准。 */
function onGroupRenamed(name: string) {
  const g = groups.value.find((x) => x.id === groupId.value)
  if (g) g.name = name
}
const group = computed(() => groups.value.find((g) => g.id === groupId.value) || null)

const botMap = computed(() => new Map(bots.value.map((b) => [b.id, b])))

/** 每个群的群会话（kind=superagent_home + group_id）：优先运行中的，其次最近开始的。 */
const sessionOfGroup = computed(() => {
  const m = new Map<string, SessionSummary>()
  const mine = sessions.value.filter((s) => s.kind === 'superagent_home' && s.group_id)
  mine.sort((a, b) => (a.started_at < b.started_at ? 1 : -1))
  for (const s of mine) {
    if (!m.has(s.group_id!)) m.set(s.group_id!, s)
    else if (s.status === 'running') m.set(s.group_id!, s)
  }
  return m
})

const visibleGroups = computed(() => {
  const arr = groups.value.filter((g) => (showArchived.value ? true : !g.archived))
  const k = keyword.value.trim()
  return k ? arr.filter((g) => g.name.includes(k) || (g.description || '').includes(k)) : arr
})

/** 群头像要成员，但列表接口不带成员：用群内工单的执行 Bot + 总管先凑，不够就只显示首字。 */
const groupMembers = ref<Record<string, BotSpec[]>>({})

function fmtListTime(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const now = new Date()
  const sameDay = d.toDateString() === now.toDateString()
  return sameDay ? d.toTimeString().slice(0, 5) : `${d.getMonth() + 1}/${d.getDate()}`
}

function previewOf(g: BotGroup): string {
  const pr = projectRooms.value[g.id]
  if (pr) {
    if (pr.open_questions > 0) return `[待确认 ${pr.open_questions}] ${pr.last_message || '群内有待确认问题'}`
    return pr.last_message || (pr.room_status === 'completed' ? '项目已完成' : '项目群已建立')
  }
  const s = sessionOfGroup.value.get(g.id)
  if (!s) return '还没有聊过'
  if (s.status === 'running' || s.status === 'awaiting_child') return '总管正在处理…'
  if (s.status === 'awaiting_clarify') return '总管在等你答复'
  const human = tickets.value.filter((t) => t.group_id === g.id && needsHuman(t.status)).length
  if (human) return `${human} 张工单等你处理`
  return s.goal || '已聊过'
}

async function loadGroups() {
  loading.value = true
  try {
    const res = await listGroups(true)
    groups.value = res.groups || []
  } catch (e) {
    groups.value = []
  } finally {
    loading.value = false
  }
}
async function loadBots() {
  try { bots.value = (await listBots()).bots || [] } catch { bots.value = [] }
}
async function loadSessions() {
  try { sessions.value = (await listSessions(1000)) || [] } catch { sessions.value = [] }
}
async function loadTickets() {
  try { tickets.value = (await listTickets({ limit: 200 })).tickets || [] } catch { tickets.value = [] }
}

async function loadMembersFor(gid: string) {
  if (pgOverview.value?.room?.group_id === gid) {
    const ms = (pgOverview.value.members || []).map((m) => botMap.value.get(m.bot_id) || ({ id: m.bot_id, name: m.name } as BotSpec))
    groupMembers.value = { ...groupMembers.value, [gid]: ms }
    return
  }
  if (!gid || groupMembers.value[gid]) return
  try {
    const { listGroupMembers } = await import('@/api/groups')
    const res = await listGroupMembers(gid)
    groupMembers.value = { ...groupMembers.value, [gid]: (res.members || []).map((m) => botMap.value.get(m.bot_id)).filter(Boolean) as BotSpec[] }
  } catch { /* 头像凑不出来就只显示首字 */ }
}

function select(g: BotGroup) {
  if (g.id === groupId.value) return
  router.push(`/groups/${g.id}`)
}

const groupSessionSummary = computed(() => (group.value ? sessionOfGroup.value.get(group.value.id) || null : null))

function onSessionCreated(s: Session) {
  sessions.value = [{ ...s, kind: 'superagent_home', group_id: group.value?.id } as SessionSummary, ...sessions.value.filter((x) => x.id !== s.id)]
}

let ticketTimer: ReturnType<typeof setInterval> | null = null
function scheduleTicketRefresh() {
  if (ticketTimer) clearInterval(ticketTimer)
  // 20 秒是**兜底**而不是主路径：工单状态由后端 ticket_status 事件即时推送，
  // 这里只防"事件漏了/断线重连后没补"（6 秒轮询以前是唯一来源，纯属浪费）。
  ticketTimer = setInterval(() => {
    if (groupSessionSummary.value?.status === 'running') loadTickets()
  }, 20000)
}

let ticketDebounce: ReturnType<typeof setTimeout> | null = null
/** SSE 里出现工单类事件时重拉工单（300ms 去抖：一轮迁移会连发好几条）。 */
function onTicketsChanged() {
  if (ticketDebounce) return
  ticketDebounce = setTimeout(() => {
    ticketDebounce = null
    loadTickets()
  }, 300)
}

watch(group, async (g) => {
  panelOpen.value = false
  pgView.value = 'chat'
  await probeCurrentGroup(g?.id || '')
  if (g) {
    await loadMembersFor(g.id)
    loadTickets()
  }
})

let pgRoomsTimer: ReturnType<typeof setInterval> | null = null

watch(() => route.path, () => { loadSessions() })

// 群页的空态（S7，2026-12-06）：以前没有 :id 时按默认目录 **ensure** 一个群并
// 直接进去（"落地即总管"）。新架构里路由才是入口（`/groups` 只是协作房间列表），
// 所以不再替用户建群 —— 建群是路由在需要多 Worker 协作时的动作（create_group）。

onMounted(async () => {
  await Promise.all([loadGroups(), loadBots()])
  await Promise.all([loadSessions(), loadTickets()])
  // 群头像需要成员：对列表里的群逐个补（量小，串行足够）
  for (const g of groups.value.slice(0, 30)) await loadMembersFor(g.id)
  // **不再自动建群**（S7）：没有 :id 就停在列表页，让用户选一个房间。
  // 路由页才是"说需求"的地方，群页是"看协作现场"的地方。
  void loadProjectRooms()
  pgRoomsTimer = setInterval(() => {
    void loadProjectRooms()
    if (groupId.value && isProjectGroup.value) void loadTickets()
  }, 15000)
  scheduleTicketRefresh()
})

function goRouterSession(sid: string) {
  router.push({ path: '/router', query: { session: sid } })
}

function openTicket(id: string) {
  activeTicketId.value = id
  drawerVisible.value = true
}

onUnmounted(() => {
  if (pgRoomsTimer) clearInterval(pgRoomsTimer)
})
</script>

<template>
  <div class="wb-bleed flex min-h-0 text-ink bg-page">
    <!-- ============ 左列：群列表 ============ -->
    <aside class="w-[292px] shrink-0 wb-list-col border-r border-line">
      <div class="wb-list-col-head">
        <div class="flex items-center gap-2 mb-2">
          <h2 class="text-sm font-semibold flex-1">协作群</h2>
          <button type="button" class="wb-icon-btn" title="发起群聊" @click="createVisible = true">
            <el-icon class="text-sm"><Plus /></el-icon>
          </button>
        </div>
        <el-input v-model="keyword" size="small" clearable placeholder="搜索群" class="!w-full">
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
      </div>

      <div class="wb-list-col-body">
        <button
          v-for="g in visibleGroups"
          :key="g.id"
          type="button"
          class="wb-row"
          :class="{ 'wb-row-on': g.id === groupId }"
          @click="select(g)"
        >
          <GroupAvatar :name="g.name" :members="groupMembers[g.id]" :size="36" />
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-1.5">
              <span class="text-sm font-medium truncate">{{ g.name }}</span>
              <span v-if="projectRooms[g.id]" class="shrink-0 text-[10px] px-1 py-0 rounded" :class="projectRooms[g.id].room_status === 'completed' ? 'bg-emerald-500/15 text-emerald-400' : 'bg-primary/15 text-primary'">{{ projectRooms[g.id].room_status === 'completed' ? '已交付' : '项目群' }}</span>
              <span v-if="g.archived" class="wb-badge shrink-0">已归档</span>
              <span class="ml-auto text-[11px] text-ink-3 shrink-0 tabular-nums">{{ fmtListTime(projectRooms[g.id]?.last_at || sessionOfGroup.get(g.id)?.started_at) }}</span>
            </div>
            <div class="text-xs truncate mt-0.5" :class="(projectRooms[g.id]?.open_questions || 0) > 0 ? 'text-amber-400' : 'text-ink-3'">{{ previewOf(g) }}</div>
          </div>
        </button>
        <div v-if="!visibleGroups.length && !loading" class="wb-empty">
          还没有群。点右上角「+」发起一个。
        </div>
      </div>

      <div class="wb-list-col-foot flex items-center justify-between">
        <span class="tabular-nums">{{ visibleGroups.length }} 个群</span>
        <el-checkbox v-model="showArchived" size="small" label="显示已归档" />
      </div>
    </aside>

    <!-- ============ 右侧：聊天窗口 ============ -->
    <main v-if="group" class="flex-1 flex min-w-0 min-h-0">
      <div class="flex-1 flex flex-col min-w-0 min-h-0">
        <header v-if="!isProjectGroup" class="h-header shrink-0 px-5 flex items-center gap-3 bg-card border-b border-line">
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
              <h3 class="text-sm font-semibold truncate">{{ group.name }}</h3>
              <span class="text-xs text-ink-3 tabular-nums">{{ groupMembers[groupId]?.length || 0 }} 人</span>
              <template v-if="isProjectGroup">
                <span v-if="pgOverview?.room?.status === 'completed'" class="wb-badge wb-badge-success">项目已完成</span>
                <span v-else class="wb-badge wb-badge-primary">项目群自治中</span>
                <span v-if="pgOpenQuestions" class="wb-badge wb-badge-warning">{{ pgOpenQuestions }} 个问题待确认</span>
              </template>
              <span v-else-if="groupSessionSummary?.status === 'running'" class="wb-badge wb-badge-primary">总管在忙</span>
            </div>
            <div class="text-[11px] text-ink-3 font-mono truncate mt-0.5" :title="group.work_dir">{{ group.work_dir || '未指定目录' }}</div>
          </div>

          <el-button
            v-if="isProjectGroup && pgOverview?.room?.session_id"
            size="small"
            title="查看发起本群的「路由」对话记录"
            @click="goRouterSession(pgOverview.room.session_id)"
          >去路由页</el-button>
          <el-button v-else-if="!isProjectGroup && groupSessionSummary" size="small" title="在会话页打开（完整思考链与监控）" @click="router.push({ path: '/session', query: { id: groupSessionSummary.id } })">会话页</el-button>
          <button
            type="button"
            class="wb-icon-btn"
            :class="{ 'wb-icon-btn-on': panelOpen }"
            title="群信息"
            @click="panelOpen = !panelOpen"
          >
            <el-icon class="text-sm"><More /></el-icon>
          </button>
        </header>
        <ProjectGroupPane
          v-if="isProjectGroup"
          :key="'pg-' + groupId"
          :group-id="groupId"
          :tickets="pgTickets"
          v-model:view="pgView"
          @open-ticket="openTicket"
          @loaded="onProjectGroupLoaded"
        />
        <GroupChatPane
          v-else
          :key="groupId"
          :group="group"
          :bots="bots"
          :tickets="tickets.filter((t) => t.group_id === groupId)"
          :session-summary="groupSessionSummary"
          @session-created="onSessionCreated"
          @settled="loadTickets(); loadSessions()"
          @tickets-changed="onTicketsChanged"
          @group-renamed="onGroupRenamed"
          @open-ticket="openTicket"
        />
      </div>
      <aside v-if="panelOpen" class="w-[300px] shrink-0 border-l border-line bg-card overflow-hidden">
        <GroupInfoPanel
          :group="group"
          :members="groupMembers[groupId] || []"
          :bots="bots"
          :tickets="pgTickets"
          @changed="loadGroups(); groupMembers = {}; loadMembersFor(groupId)"
          @open-ticket="openTicket"
        />
      </aside>
    </main>

    <!-- 空态（S7）：群页是**协作房间的列表**，不再自动建群。
         说需求去路由页；这里只在多个 Worker 要一起干活时才建。 -->
    <main v-else class="flex-1 flex items-center justify-center bg-page">
      <div class="wb-empty">
        <el-icon class="wb-empty-icon"><ChatLineRound /></el-icon>
        <div class="wb-empty-title">
          {{ groups.length ? '从左侧选一个协作群' : '还没有协作群' }}
        </div>
        <div class="max-w-xs text-xs leading-relaxed">
          群只在多个 Worker 需要互相通气时才建 —— 由路由在派活时自己拉。
          想说需求，去「路由」页直接说。
        </div>
        <div class="mt-3 flex gap-2">
          <el-button size="small" type="primary" @click="createVisible = true">手动建一个</el-button>
          <el-button v-if="groups.length" size="small" @click="router.replace(`/groups/${visibleGroups[0].id}`)">
            进第一个群
          </el-button>
        </div>
      </div>
    </main>

    <CreateGroupDialog v-model:visible="createVisible" @created="loadGroups().then(() => router.push(`/groups/${$event.id}`))" />
    <TicketDrawer v-model:visible="drawerVisible" :ticket-id="activeTicketId" :bots="bots" @changed="loadTickets" />
  </div>
</template>

