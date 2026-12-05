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
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { Session, SessionSummary } from '@/types'
import { listSessions } from '@/api/session'
import { listGroups, ensureGroup, type BotGroup } from '@/api/groups'
import { listBots, type BotSpec } from '@/api/bots'
import { listTickets, type TicketRow } from '@/api/tickets'
import { needsHuman } from '@/utils/ticket'
import GroupAvatar from '@/components/GroupAvatar.vue'
import TicketDrawer from '@/components/TicketDrawer.vue'
import GroupChatPane from './GroupChatPane.vue'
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
const createVisible = ref(false)
const drawerVisible = ref(false)
const activeTicketId = ref('')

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
  if (g) {
    await loadMembersFor(g.id)
    loadTickets()
  }
})

watch(() => route.path, () => { loadSessions() })

const landing = ref(false)
const landingError = ref('')

/**
 * 落地即总管：按进程默认目录 ensure 一个群并直接进它的聊天窗口。
 *
 * 不用"列表里第一个群"——那是历史顺序，跟用户此刻想做的那件事无关。目录是唯一
 * 稳定的锚点：同一个项目永远落在同一个群（ensure 会复用），工单与产物不会被切散。
 */
async function landOnSupervisor() {
  landing.value = true
  landingError.value = ''
  try {
    const res = await ensureGroup()
    await loadGroups()
    router.replace(`/groups/${res.group.id}`)
  } catch (e) {
    landingError.value = e instanceof Error ? e.message : String(e)
  } finally {
    landing.value = false
  }
}

onMounted(async () => {
  await Promise.all([loadGroups(), loadBots()])
  await Promise.all([loadSessions(), loadTickets()])
  // 群头像需要成员：对列表里的群逐个补（量小，串行足够）
  for (const g of groups.value.slice(0, 30)) await loadMembersFor(g.id)
  // 没有 :id 时按默认目录落到总管（不要求用户先建群/选群）
  if (!groupId.value) await landOnSupervisor()
  scheduleTicketRefresh()
})

function openTicket(id: string) {
  activeTicketId.value = id
  drawerVisible.value = true
}
</script>

<template>
  <div class="wb-bleed flex min-h-0 text-ink bg-page">
    <!-- ============ 左列：群列表 ============ -->
    <aside class="w-[292px] shrink-0 wb-list-col border-r border-line">
      <div class="wb-list-col-head">
        <div class="flex items-center gap-2 mb-2">
          <h2 class="text-sm font-semibold flex-1">总管</h2>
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
              <span v-if="g.archived" class="wb-badge shrink-0">已归档</span>
              <span class="ml-auto text-[11px] text-ink-3 shrink-0 tabular-nums">{{ fmtListTime(sessionOfGroup.get(g.id)?.started_at) }}</span>
            </div>
            <div class="text-xs text-ink-3 truncate mt-0.5">{{ previewOf(g) }}</div>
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
        <header class="h-header shrink-0 px-5 flex items-center gap-3 bg-card border-b border-line">
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
              <h3 class="text-sm font-semibold truncate">{{ group.name }}</h3>
              <span class="text-xs text-ink-3 tabular-nums">{{ groupMembers[groupId]?.length || 0 }} 人</span>
              <span v-if="groupSessionSummary?.status === 'running'" class="wb-badge wb-badge-primary">总管在忙</span>
            </div>
            <div class="text-[11px] text-ink-3 font-mono truncate mt-0.5" :title="group.work_dir">{{ group.work_dir || '未指定目录' }}</div>
          </div>
          <el-button v-if="groupSessionSummary" size="small" title="在会话页打开（完整思考链与监控）" @click="router.push({ path: '/session', query: { id: groupSessionSummary.id } })">会话页</el-button>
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
        <GroupChatPane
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
          :tickets="tickets.filter((t) => t.group_id === groupId)"
          @changed="loadGroups(); groupMembers = {}; loadMembersFor(groupId)"
          @open-ticket="openTicket"
        />
      </aside>
    </main>

    <!-- 落地过渡 / ensure 失败：只在没选中群时出现（正常路径会立刻跳走） -->
    <main v-else class="flex-1 flex items-center justify-center bg-page">
      <div v-if="landingError" class="wb-empty">
        <el-icon class="wb-empty-icon"><Warning /></el-icon>
        <div class="wb-empty-title">没能进到总管</div>
        <div class="max-w-sm text-xs leading-relaxed">{{ landingError }}</div>
        <div class="mt-3 flex gap-2">
          <el-button size="small" type="primary" @click="landOnSupervisor">重试</el-button>
          <el-button v-if="groups.length" size="small" @click="router.replace(`/groups/${visibleGroups[0].id}`)">
            从左侧选一个群
          </el-button>
        </div>
      </div>
      <div v-else class="wb-empty">
        <el-icon class="wb-empty-icon"><ChatDotRound /></el-icon>
        <div class="wb-empty-title">{{ landing ? '正在找总管…' : '从左侧选一个群' }}</div>
        <div v-if="landing" class="max-w-xs text-xs">按默认工作目录复用或新建群，稍等一下</div>
      </div>
    </main>

    <CreateGroupDialog v-model:visible="createVisible" @created="loadGroups().then(() => router.push(`/groups/${$event.id}`))" />
    <TicketDrawer v-model:visible="drawerVisible" :ticket-id="activeTicketId" :bots="bots" @changed="loadTickets" />
  </div>
</template>

