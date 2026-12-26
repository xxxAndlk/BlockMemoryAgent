<script setup lang="ts">
// 路由入口页 —— 三栏多任务工作台（2026-12-26）。
//
// 设计依据（联网调研 Manus / Devin Agent Command Center / Cursor Agents Window / AYDesign 多 Agent UX 指南）：
//   1. Parent surface primacy（父级界面主导）：中间只放「路由和用户」的对话，不把子任务大卡片铺满顶部挤压对话。
//   2. 左侧任务栏（Manus / Devin Sidebar 范式）：按状态分「进行中 / 待你处理 / 最近会话」分组列会话，
//      每个会话下挂它名下的活跃/待验收子单，点哪条看哪条；可折叠、可搜索。
//   3. 右侧实时进度栏（AYDesign Shared Scratchpad 侧边栏）：当前会话各 Bot 任务的实时状态/耗时
//      与验收、详情入口 + 其它会话正在跑的任务；不占对话纵向空间。
//   4. 底部任务坞 Working Dock（Manus 底部工作胶囊）：输入框正上方常驻「路由正在做什么 + 实时计时 +
//      正在干活的 Bot 迷你条」，滚动历史时也看得见。
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { createSession, streamSession, sendMessage, getSession, listSessions } from '@/api/session'
import { listSessionEvents, type StoredSessionEvent } from '@/api/history'
import { commandTicket, listTickets, type TicketRow } from '@/api/tickets'
import { listBots, type BotSpec } from '@/api/bots'
import type { Session, SessionEvent, SessionSummary } from '@/types'
import { ticketStatusMeta } from '@/utils/ticket'
import { useRouterTurns } from '@/composables/useRouterTurns'
import TicketDetail from '@/components/TicketDetail.vue'
import FlowTimelineDialog from './FlowTimelineDialog.vue'
import { getProjectGroupBySession, type ProjectGroupOverview } from '@/api/projectGroups'
import RouterTurn from './RouterTurn.vue'

const router = useRouter()
const route = useRoute()
const { recentTurns } = useRouterTurns()

const text = ref('')
const submitting = ref(false)
const inputRef = ref<HTMLTextAreaElement | null>(null)
const appendToBusy = ref(false)

function toSessionEvent(e: StoredSessionEvent): SessionEvent {
  let detail: unknown = undefined
  if (e.detail_json) {
    try { detail = JSON.parse(e.detail_json) } catch { detail = undefined }
  }
  return {
    type: e.type,
    agent: e.agent,
    message: e.message,
    kind: e.kind,
    tool: e.tool,
    success: e.success,
    timestamp: e.timestamp,
    detail,
    detail_json: e.detail_json,
  } as unknown as SessionEvent
}

const ACTIVE_KEY = 'bma:router-active-session'
const LEFT_COLLAPSED_KEY = 'bma:router-left-collapsed'
const RIGHT_OPEN_KEY = 'bma:router-right-open'

const activeSessionId = ref('')
const activeGoal = ref('')
const events = ref<SessionEvent[]>([])
const sessionStatus = ref('')
const liveStreaming = ref('')
const sessionInterrupted = ref(false)
let closeStream: (() => void) | null = null

const nowMs = ref(Date.now())
let clockTimer: ReturnType<typeof setInterval> | null = null

// 栏开关状态（记忆用户偏好）
const leftCollapsed = ref(false)
const rightOpen = ref(true)
try {
  leftCollapsed.value = localStorage.getItem(LEFT_COLLAPSED_KEY) === '1'
  const r = localStorage.getItem(RIGHT_OPEN_KEY)
  if (r !== null) rightOpen.value = r === '1'
} catch { /* ignore */ }

function toggleLeft() {
  leftCollapsed.value = !leftCollapsed.value
  try { localStorage.setItem(LEFT_COLLAPSED_KEY, leftCollapsed.value ? '1' : '0') } catch { /* ignore */ }
}
function expandLeft() {
  leftCollapsed.value = false
  try { localStorage.setItem(LEFT_COLLAPSED_KEY, '0') } catch { /* ignore */ }
}
function toggleRight() {
  rightOpen.value = !rightOpen.value
  try { localStorage.setItem(RIGHT_OPEN_KEY, rightOpen.value ? '1' : '0') } catch { /* ignore */ }
}

// 窄屏左侧抽屉
const mobileLeftOpen = ref(false)

// ---------------------------------------------------------------------------
// 数据：会话 + 工单 + Bot
// ---------------------------------------------------------------------------
const routerSessions = ref<SessionSummary[]>([])
const allTickets = ref<TicketRow[]>([])
const bots = ref<BotSpec[]>([])
const ticketStatusMap = ref<Record<string, string>>({})
const ticketReportBotNames = ref<Record<string, string>>({})
const workerBotNames = ref<Record<string, string>>({})
const searchQuery = ref('')

const RUNNING_ST = new Set(['running', 'assigned', 'discussing'])
const WAIT_HUMAN_ST = new Set(['pending_acceptance', 'waiting_human'])

function isRouterSession(s: SessionSummary): boolean {
  return (s.kind || '') === 'router_home' || (s.kind || '') === 'superagent_home'
}

function shortTitle(s?: string, max = 24): string {
  const t = (s || '').replace(/\s+/g, ' ').trim()
  return t.length > max ? t.slice(0, max) + '…' : t || '未命名任务'
}
function sessionTitle(s: SessionSummary, max = 26): string {
  return shortTitle(s.title || s.goal || '', max)
}

const botNameById = computed(() => {
  const m: Record<string, string> = {}
  for (const b of bots.value) m[b.id] = b.name
  return m
})
const sessionTitleById = computed(() => {
  const m: Record<string, string> = {}
  for (const s of routerSessions.value) m[s.id] = sessionTitle(s, 20)
  return m
})
/** 工单 ID → 执行 Bot 显示名（归档 Bot 也能从报告卡拿到真名）。 */
const ticketBotNames = computed(() => {
  const m: Record<string, string> = { ...ticketReportBotNames.value }
  for (const t of allTickets.value) {
    const nm = botNameById.value[t.bot_id] || workerBotNames.value[t.bot_id] || ticketReportBotNames.value[t.id]
    if (nm) m[t.id] = nm
  }
  return m
})

function syncNamesFromEvents(evs?: SessionEvent[]) {
  const m = { ...ticketReportBotNames.value }
  const w = { ...workerBotNames.value }
  const list = evs || events.value
  for (const e of list) {
    const k = e.kind || ''
    if (k === 'tool_result' && e.tool === 'create_worker') {
      const out = (e as unknown as { tool_output?: string }).tool_output
      let d: any = null
      try { d = out ? (typeof out === 'string' ? JSON.parse(out) : out) : null } catch { d = null }
      if (d?.bot_id && d?.name) w[String(d.bot_id)] = String(d.name)
    }
    if (k === 'ticket_result') {
      let d: any = (e as unknown as { detail?: unknown }).detail
      if (!d) {
        try { d = typeof e.detail_json === 'string' ? JSON.parse(e.detail_json) : e.detail_json } catch { d = null }
      }
      if (d?.ticket_id && d?.bot_name) m[String(d.ticket_id)] = String(d.bot_name)
      if (d?.bot_id && d?.bot_name) w[String(d.bot_id)] = String(d.bot_name)
    }
  }
  ticketReportBotNames.value = m
  workerBotNames.value = w
}

const activeSessionMeta = computed(() =>
  routerSessions.value.find((s) => s.id === activeSessionId.value) || null,
)
const activeDisplayTitle = computed(() => {
  if (!activeSessionId.value) return '新任务'
  if (activeSessionMeta.value) return sessionTitle(activeSessionMeta.value, 40)
  return shortTitle(activeGoal.value, 40)
})

const ticketsBySession = computed(() => {
  const m = new Map<string, TicketRow[]>()
  for (const t of allTickets.value) {
    if (t.ticket_kind === 'resident') continue
    const arr = m.get(t.session_id) || []
    arr.push(t)
    m.set(t.session_id, arr)
  }
  return m
})

function sessionStats(sid: string): { running: number; pending: number; failed: number; done: number } {
  const arr = ticketsBySession.value.get(sid) || []
  let running = 0, pending = 0, failed = 0, done = 0
  for (const t of arr) {
    if (RUNNING_ST.has(t.status)) running++
    else if (WAIT_HUMAN_ST.has(t.status)) pending++
    else if (t.status === 'failed' || t.status === 'stopped') failed++
    else if (t.status === 'done') done++
  }
  return { running, pending, failed, done }
}

function sidebarChildTickets(sid: string): TicketRow[] {
  return (ticketsBySession.value.get(sid) || []).filter((t) => RUNNING_ST.has(t.status) || WAIT_HUMAN_ST.has(t.status)).slice(0, 3)
}

interface SidebarGroup { label: string; tone: string; items: SessionSummary[] }

const sidebarGroups = computed<SidebarGroup[]>(() => {
  const q = searchQuery.value.trim().toLowerCase()
  const list = routerSessions.value.filter((s) => !q || (s.title || '').toLowerCase().includes(q) || (s.goal || '').toLowerCase().includes(q))
  const running: SessionSummary[] = []
  const pending: SessionSummary[] = []
  const recent: SessionSummary[] = []
  for (const s of list) {
    const st = s.status || ''
    const stat = sessionStats(s.id)
    if (st === 'running' || st === 'awaiting_child' || stat.running > 0) running.push(s)
    else if (st === 'awaiting_clarify' || stat.pending > 0) pending.push(s)
    else recent.push(s)
  }
  return [
    { label: '进行中', tone: 'c-run', items: running },
    { label: '待你处理', tone: 'c-warn', items: pending },
    { label: '最近会话', tone: 'text-ink-3', items: recent.slice(0, 15) },
  ]
})

const allRunningCount = computed(() => allTickets.value.filter((t) => t.ticket_kind !== 'resident' && (t.status === 'running' || t.status === 'assigned')).length)
const allPendingCount = computed(() => allTickets.value.filter((t) => t.ticket_kind !== 'resident' && t.status === 'pending_acceptance').length)

const currentTickets = computed(() => {
  const arr = (ticketsBySession.value.get(activeSessionId.value) || []).filter((t) => t.ticket_kind !== 'resident')
  // 按创建时间正序：第 1 步在上面、最后一步在下面，符合阅读顺序。
  return [...arr].sort((a, b) => String(a.created_at || '').localeCompare(String(b.created_at || '')))
})
const currentRunningTickets = computed(() => currentTickets.value.filter((t) => RUNNING_ST.has(t.status)))

const otherRunningTickets = computed(() =>
  allTickets.value.filter((t) => t.ticket_kind !== 'resident' && t.session_id !== activeSessionId.value && ['running', 'assigned'].includes(t.status)).slice(0, 8),
)

function ticketBotName(t: TicketRow): string {
  if (!t.bot_id) return '待分配 Bot'
  return botNameById.value[t.bot_id] || workerBotNames.value[t.bot_id] || ticketReportBotNames.value[t.id] || t.bot_id.slice(0, 10)
}

function fmtDuration(fromIso?: string): string {
  if (!fromIso) return ''
  const ts = Date.parse(fromIso)
  if (Number.isNaN(ts)) return ''
  const sec = Math.max(0, Math.floor((nowMs.value - ts) / 1000))
  if (sec >= 86400) return `${Math.floor(sec / 86400)}天前`
  if (sec >= 3600) return `${Math.floor(sec / 3600)}时${Math.floor((sec % 3600) / 60)}分`
  const m = Math.floor(sec / 60)
  const s = sec % 60
  return m > 0 ? `${m}分${String(s).padStart(2, '0')}秒` : `${s}秒`
}
function fmtClock(ts?: string): string {
  if (!ts) return ''
  const d = new Date(ts)
  if (Number.isNaN(d.getTime())) return ''
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}
function statusDotClass(st: string): string {
  if (st === 'running' || st === 'assigned') return 'bg-cyan-400 dot-live'
  if (st === 'pending_acceptance' || st === 'awaiting_child' || st === 'waiting_human' || st === 'awaiting_clarify') return 'bg-amber-400'
  if (st === 'done' || st === 'completed') return 'bg-emerald-500'
  if (st === 'failed' || st === 'error' || st === 'stopped') return 'bg-rose-500'
  return 'bg-slate-500/60'
}

// ---------------------------------------------------------------------------
// 详情抽屉 & 快捷操作
// ---------------------------------------------------------------------------
const flowOpen = ref(false)
// 项目群自治模式：会话是否绑定/开启了项目群（默认开启新任务的「项目群模式」开关，可在发送前关闭）
const pgModeEnabled = ref(true)
const isProjectGroupSession = ref(false)
const pgRoomStatus = ref('')
const pgGroupId = ref('')
const pgGroupName = ref('')
const pgLeadId = ref('')
const pgMembers = ref<Array<{ bot_id: string; name: string }>>([])
const pgOpenQuestions = ref(0)

async function probeProjectGroup(sid: string) {
  if (!sid) { isProjectGroupSession.value = false; pgGroupId.value = ''; return }
  try {
    const r: ProjectGroupOverview = await getProjectGroupBySession(sid)
    if (sid !== activeSessionId.value) return
    if (r.room) {
      isProjectGroupSession.value = true
      pgRoomStatus.value = r.room.status || ''
      pgGroupId.value = r.room.group_id || ''
      pgGroupName.value = r.group?.name || '项目协作群'
      pgLeadId.value = r.room.lead_bot_id || ''
      pgMembers.value = r.members || []
      pgOpenQuestions.value = (r.questions || []).filter((q) => q.status === 'open').length
    }
  } catch { /* ignore */ }
}

function goCollaborationGroup() {
  if (pgGroupId.value) router.push(`/groups/${encodeURIComponent(pgGroupId.value)}`)
}

const drawerTicketId = ref('')
const drawerOpen = computed({
  get: () => !!drawerTicketId.value,
  set: (v: boolean) => { if (!v) drawerTicketId.value = '' },
})
function openTicketDrawer(ticketId: string) { drawerTicketId.value = ticketId }

function goWorkerDetail(ticketId?: string) {
  const tid = ticketId || drawerTicketId.value
  const tk = allTickets.value.find((t) => t.id === tid)
  const q: Record<string, string> = {}
  if (tk?.bot_id) q.bot = tk.bot_id
  if (tid) q.ticket = tid
  drawerTicketId.value = ''
  void router.push({ path: '/workers/detail', query: q })
}

const quickActing = ref('')
async function quickCommand(t: TicketRow, cmd: 'accept' | 'retry' | 'return', note = '') {
  if (quickActing.value) return
  if (cmd === 'return' && !note) { openTicketDrawer(t.id); return }
  quickActing.value = t.id + ':' + cmd
  try {
    await commandTicket(t.id, cmd, note)
    await refreshGlobalTickets()
    if (t.session_id === activeSessionId.value) {
      const bak = await listSessionEvents(activeSessionId.value).catch(() => null)
      if (bak && bak.events.length > events.value.length) {
        events.value = bak.events.map(toSessionEvent)
        syncNamesFromEvents()
      }
    }
    ElMessage.success(cmd === 'accept' ? '已验收通过' : cmd === 'retry' ? '已重新派活' : '已提交')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    quickActing.value = ''
  }
}

// ---------------------------------------------------------------------------
// 轮次与流式
// ---------------------------------------------------------------------------
interface RawTurn { startIndex: number; events: SessionEvent[] }

const allTurns = computed<RawTurn[]>(() => {
  const out: RawTurn[] = []
  let cur: RawTurn | null = null
  for (let i = 0; i < events.value.length; i++) {
    const ev = events.value[i]
    if (ev.type === 'user_message') { cur = { startIndex: i, events: [ev] }; out.push(cur); continue }
    if (cur) cur.events.push(ev)
  }
  return out
})
const visibleTurns = computed(() => {
  const n = recentTurns.value
  return n <= 0 ? allTurns.value : allTurns.value.slice(-n)
})
const hiddenCount = computed(() => Math.max(0, allTurns.value.length - visibleTurns.value.length))
const hasWork = computed(() => allTurns.value.length > 0 || ['running', 'awaiting_child'].includes(sessionStatus.value))
const canSubmit = computed(() => text.value.trim() !== '' && !submitting.value)
const routerBusyTurn = computed(() => sessionStatus.value === 'running' || sessionStatus.value === 'awaiting_clarify')
const isWorking = computed(() => routerBusyTurn.value || sessionStatus.value === 'awaiting_child')

const currentTurnStartedAt = computed(() => {
  for (let i = events.value.length - 1; i >= 0; i--) {
    if (events.value[i].type === 'user_message') return events.value[i].timestamp
  }
  return activeSessionMeta.value?.started_at || events.value[0]?.timestamp || ''
})

const dockPhaseLabel = computed(() => {
  if (sessionStatus.value === 'awaiting_clarify') return '路由在等你回答'
  if (routerBusyTurn.value) {
    const tool = latestToolCall()
    if (tool) return `正在${tool}…`
    return '路由正在思考 / 拆解任务…'
  }
  if (sessionStatus.value === 'awaiting_child') {
    const n = currentRunningTickets.value.length
    return n > 1 ? `${n} 个 Worker 正在并行干活` : n === 1 ? 'Worker 正在执行任务' : '路由在等 Worker 回执'
  }
  return ''
})

function latestToolCall(): string {
  for (let i = events.value.length - 1; i >= 0; i--) {
    const e = events.value[i]
    if ((e.kind || '') === 'tool_call' && e.tool) {
      const map: Record<string, string> = {
        create_ticket: '创建工单', assign_ticket: '派工给 Bot', create_worker: '组建新 Worker',
        review_ticket: '验收工单', report_to_user: '写给你的回话', list_bots: '查看 Bot 名册', get_ticket: '查工单状态',
      }
      return map[e.tool] || `调用 ${e.tool}`
    }
    if (e.kind === 'router_reply' || e.type === 'agent_done') break
  }
  return ''
}

function attachStream(sessionId: string) {
  closeStream?.()
  closeStream = streamSession(
    sessionId,
    (ev: SessionEvent) => {
      if ((ev as unknown as Session)?.events) {
        const snap = ev as unknown as Session
        events.value = snap.events || []
        sessionStatus.value = snap.status || ''
        if (snap.goal) activeGoal.value = snap.goal
        syncNamesFromEvents()
        return
      }
      events.value = mergeEvent(events.value, ev)
      if ((ev.kind || '') === 'ticket_result') syncNamesFromEvents()
      if (ev.type === 'agent_done') sessionStatus.value = 'completed'
      const k = ev.kind || ev.type || ''
      if (k === 'ticket_status' || k === 'ticket_result') scheduleRefresh()
    },
    (finalStatus) => { if (finalStatus) sessionStatus.value = finalStatus },
    () => { /* auto reconnect */ },
    (d) => { liveStreaming.value = d.streaming_text || '' },
  )
}

function eventKey(ev: SessionEvent): string { return `${ev.type}|${ev.timestamp}|${ev.message}` }
function mergeEvent(list: SessionEvent[], ev: SessionEvent): SessionEvent[] {
  const k = eventKey(ev)
  const i = list.findIndex((e) => eventKey(e) === k)
  if (i >= 0) { const n = list.slice(); n[i] = ev; return n }
  return [...list, ev]
}

let refreshTimer: ReturnType<typeof setTimeout> | null = null
function scheduleRefresh() {
  if (refreshTimer) clearTimeout(refreshTimer)
  refreshTimer = setTimeout(() => {
    refreshTimer = null
    void refreshGlobalTickets()
    void refreshRouterSessions()
  }, 700)
}

async function refreshRouterSessions() {
  try {
    const list = await listSessions(60)
    routerSessions.value = list.filter(isRouterSession).sort((a, b) =>
      String(b.started_at || '').localeCompare(String(a.started_at || '')),
    )
  } catch { /* keep old */ }
}

async function refreshGlobalTickets() {
  try {
    const [tRes, bRes] = await Promise.all([
      listTickets({ limit: 200 }),
      bots.value.length ? Promise.resolve(null) : listBots().catch(() => null),
    ])
    if (bRes) bots.value = bRes.bots || []
    allTickets.value = tRes.tickets || []
    const nextStatus: Record<string, string> = {}
    for (const t of allTickets.value) nextStatus[t.id] = t.status
    ticketStatusMap.value = nextStatus
  } catch { /* next tick */ }
}

let pollTimer: ReturnType<typeof setInterval> | null = null
function startPolling() {
  pollTimer = setInterval(async () => {
    void refreshGlobalTickets()
    if (activeSessionId.value) {
      try {
        const s = await getSession(activeSessionId.value)
        const st = s.status || ''
        if (st && st !== sessionStatus.value) {
          const wasRunning = sessionStatus.value === 'running'
          sessionStatus.value = st
          if (wasRunning || st !== 'running') {
            try {
              const bak = await listSessionEvents(activeSessionId.value)
              if (bak.events.length > events.value.length) {
                events.value = bak.events.map(toSessionEvent)
                syncNamesFromEvents()
              }
            } catch { /* ignore */ }
          }
        }
      } catch { /* ignore */ }
    }
  }, 5000)
}

async function switchSession(sessionId: string, updateStorage = true) {
  if (!sessionId) return
  closeStream?.()
  activeSessionId.value = sessionId
  sessionStatus.value = ''
  liveStreaming.value = ''
  sessionInterrupted.value = false
  events.value = []
  mobileLeftOpen.value = false
  try {
    const sess = await getSession(sessionId)
    const st = sess.status || ''
    activeGoal.value = sess.goal || ''
    sessionStatus.value = st
    sessionInterrupted.value = st === 'error'
    let restored = sess.events || []
    try {
      const bak = await listSessionEvents(sessionId)
      if (bak.events.length > restored.length) restored = bak.events.map(toSessionEvent)
    } catch { /* ignore */ }
    events.value = restored
    syncNamesFromEvents(restored)
    if (updateStorage) {
      try { localStorage.setItem(ACTIVE_KEY, sessionId) } catch { /* ignore */ }
    }
    attachStream(sessionId)
    void nextTick(scrollToBottom)
  } catch (e) {
    ElMessage.error('加载会话失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

function onSidebarTicketClick(t: TicketRow) {
  if (t.session_id && t.session_id !== activeSessionId.value) {
    void switchSession(t.session_id).then(() => openTicketDrawer(t.id))
  } else {
    openTicketDrawer(t.id)
  }
  mobileLeftOpen.value = false
}


let pgStatusTimer: ReturnType<typeof setInterval> | null = null
watch(activeSessionId, (sid, prev) => {
  if (!sid) return
  isProjectGroupSession.value = false
  pgGroupId.value = ''
  void probeProjectGroup(sid)
  if (pgStatusTimer) { clearInterval(pgStatusTimer); pgStatusTimer = null }
  if (sid) {
    let probes = 0
    pgStatusTimer = setInterval(async () => {
      if (activeSessionId.value !== sid) return
      probes++
      if (!pgGroupId.value && probes <= 40) await probeProjectGroup(sid)
      else if (pgGroupId.value && probes % 4 === 0) await probeProjectGroup(sid)
    }, 15000)
  }
  void prev
}, { immediate: true })

async function submit() {
  const goal = text.value.trim()
  if (!goal || submitting.value) return
  submitting.value = true
  try {
    const openParallel = !activeSessionId.value || (sessionStatus.value === 'running' && !appendToBusy.value)
    if (openParallel) {
      const sess = await createSession(
        goal, undefined, undefined, undefined, undefined, undefined, undefined, undefined,
        undefined, undefined, 'router_home', undefined, undefined, pgModeEnabled.value,
      )
      isProjectGroupSession.value = pgModeEnabled.value
      pgGroupId.value = ''
      activeSessionId.value = sess.id
      activeGoal.value = goal
      events.value = sess.events || []
      sessionStatus.value = sess.status || 'running'
      sessionInterrupted.value = false
      try { localStorage.setItem(ACTIVE_KEY, sess.id) } catch { /* ignore */ }
      attachStream(sess.id)
      void refreshRouterSessions()
      if (goal === text.value.trim()) text.value = ''
      void nextTick(scrollToBottom)

    } else {
      await sendMessage(activeSessionId.value, goal)
      sessionStatus.value = 'running'
      try { localStorage.setItem(ACTIVE_KEY, activeSessionId.value) } catch { /* ignore */ }
      if (goal === text.value.trim()) text.value = ''
      void nextTick(scrollToBottom)
    }
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    submitting.value = false
  }
}

function startNew() {
  closeStream?.()
  closeStream = null
  activeSessionId.value = ''
  activeGoal.value = ''
  events.value = []
  sessionStatus.value = ''
  liveStreaming.value = ''
  sessionInterrupted.value = false
  mobileLeftOpen.value = false
  try { localStorage.removeItem(ACTIVE_KEY) } catch { /* ignore */ }
  void nextTick(() => inputRef.value?.focus())
}

function onClarifySent() {
  sessionStatus.value = 'running'
  setTimeout(() => void refreshGlobalTickets(), 800)
}

function openFull(seq: number) {
  const q: string[] = [`id=${encodeURIComponent(activeSessionId.value)}`, 'view=monitor']
  if (seq > 0) q.push(`from=${seq}`)
  void router.push(`/session?${q.join('&')}`)
}

const scrollRef = ref<HTMLElement | null>(null)
function scrollToBottom() {
  const el = scrollRef.value
  if (el) el.scrollTop = el.scrollHeight
}
watch(() => [allTurns.value.length, events.value.length], () => { void nextTick(scrollToBottom) })

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); void submit() }
}

function pickDefaultSession(list: SessionSummary[]): string {
  const now = Date.now()
  const b: Record<string, SessionSummary[]> = { 0: [], 1: [], 2: [], 3: [], 4: [] }
  for (const s of list) {
    const st = s.status || ''
    const ts = Date.parse(s.started_at || '') || 0
    if (st === 'running') b[0].push(s)
    else if (st === 'awaiting_clarify') b[1].push(s)
    else if (st === 'awaiting_child' && now - ts < 30 * 60 * 1000) b[2].push(s)
    else if (st === 'completed') b[3].push(s)
    else b[4].push(s)
  }
  for (const k of [0, 1, 2, 3, 4]) if (b[k].length) return b[k][0].id
  return ''
}

onMounted(async () => {
  clockTimer = setInterval(() => { nowMs.value = Date.now() }, 1000)
  await Promise.all([refreshGlobalTickets(), refreshRouterSessions()])
  void nextTick(() => inputRef.value?.focus())
  startPolling()

  if (String(route.query.session || '')) {
    await switchSession(String(route.query.session))
    return
  }
  if (String(route.query.new || '') === '1') {
    startNew()
    void router.replace({ path: '/router' })
    return
  }
  let saved = ''
  try { saved = localStorage.getItem(ACTIVE_KEY) || '' } catch { saved = '' }
  if (saved) {
    try {
      const sess = await getSession(saved)
      const st = sess.status || ''
      if (st === 'awaiting_child' || st === 'error') {
        const better = pickDefaultSession(routerSessions.value)
        if (better && better !== saved) { await switchSession(better); return }
      }
      await switchSession(saved, false)
      return
    } catch { /* fallthrough */ }
  }
  const pick = pickDefaultSession(routerSessions.value)
  if (pick) await switchSession(pick)
})

onUnmounted(() => {
  closeStream?.()
  if (clockTimer) clearInterval(clockTimer)
  if (pollTimer) clearInterval(pollTimer)
  if (refreshTimer) clearTimeout(refreshTimer)
})
</script>

<template>
  <div class="h-full flex flex-col overflow-hidden">
    <!-- 顶栏（紧凑单行） -->
    <header class="shrink-0 h-12 px-4 flex items-center gap-3 border-b border-line bg-card/40">
      <button type="button" class="w-7 h-7 rounded flex items-center justify-center text-ink-2 hover:text-ink hover:bg-hover transition-colors"
              title="展开 / 收起任务栏" @click="toggleLeft">
        <el-icon class="text-base"><List /></el-icon>
      </button>
      <div class="flex items-baseline gap-2.5 min-w-0">
        <span class="text-[14px] font-semibold text-ink shrink-0">路由工作台</span>
        <span class="text-[12px] text-ink-3 truncate hidden md:inline">把任务交给路由，多件事可同时推进</span>
      </div>
      <div class="ml-auto flex items-center gap-3 text-[12px] shrink-0">
        <button v-if="allRunningCount" type="button" class="c-run hover:underline" @click="expandLeft">
          {{ allRunningCount }} 项进行中
        </button>
        <button v-if="allPendingCount" type="button" class="c-warn hover:underline" @click="expandLeft">{{ allPendingCount }} 项待验收</button>
        <button type="button" class="wb-btn-grad !py-1 !px-3 text-xs" @click="startNew">＋ 新任务</button>
      </div>
    </header>

    <!-- 三栏主体 -->
    <div class="flex-1 min-h-0 flex relative">
      <!-- ① 左侧任务栏（桌面静态） -->
      <aside
        class="shrink-0 border-r border-line bg-card/30 flex-col transition-all duration-200 z-20"
        :class="leftCollapsed ? 'lg:w-0 lg:border-r-0 overflow-hidden lg:flex' : 'lg:w-[272px] lg:flex lg:border-r hidden'"
      >
        <div class="px-3 pt-3 pb-2 flex items-center gap-2">
          <span class="text-[12px] font-semibold text-ink">任务</span>
          <span class="text-[11px] text-ink-3">{{ routerSessions.length }}</span>
          <button type="button" class="ml-auto text-[11.5px] text-primary hover:text-primary-hover" @click="startNew">＋ 新会话</button>
        </div>
        <div class="px-3 pb-2">
          <div class="flex items-center gap-1.5 px-2 py-1 rounded border border-line bg-sunken/60">
            <el-icon class="text-xs text-ink-3"><Search /></el-icon>
            <input v-model="searchQuery" placeholder="搜索任务…" class="w-full bg-transparent text-[12px] text-ink outline-none placeholder:text-ink-3" />
          </div>
        </div>
        <div class="flex-1 min-h-0 overflow-y-auto px-2 pb-3 space-y-3">
          <template v-for="grp in sidebarGroups" :key="grp.label">
            <div v-if="grp.items.length">
              <div class="px-1.5 pb-1 flex items-center gap-1.5 text-[11px] font-medium" :class="grp.tone">
                <span>{{ grp.label }}</span>
                <span class="opacity-75">{{ grp.items.length }}</span>
              </div>
              <div class="space-y-0.5">
                <div
                  v-for="s in grp.items"
                  :key="s.id"
                  class="rounded-btn px-2 py-1.5 cursor-pointer transition-colors"
                  :class="s.id === activeSessionId ? 'bg-primary-soft text-primary' : 'hover:bg-hover/70 text-ink-2'"
                  @click="switchSession(s.id)"
                >
                  <div class="flex items-start gap-2">
                    <span class="w-1.5 h-1.5 rounded-full mt-1.5 shrink-0" :class="statusDotClass(s.status)" />
                    <div class="min-w-0 flex-1">
                      <div class="text-[12.5px] leading-[1.4] truncate" :class="s.id === activeSessionId ? 'text-primary font-medium' : 'text-ink'" :title="s.title || s.goal">
                        {{ sessionTitle(s) }}
                      </div>
                      <div class="flex items-center gap-1.5 mt-0.5 text-[10.5px] text-ink-3">
                        <span v-if="sessionStats(s.id).running" class="c-run">{{ sessionStats(s.id).running }} 项在跑</span>
                        <span v-else-if="sessionStats(s.id).pending" class="c-warn">{{ sessionStats(s.id).pending }} 项待验收</span>
                        <span v-else>{{ s.status === 'completed' ? '已完成' : s.status === 'error' ? '中断' : '等待' }}</span>
                        <span class="ml-auto tabular-nums">{{ fmtClock(s.started_at) }}</span>
                      </div>
                    </div>
                  </div>
                  <!-- 子单小行：点击直达工单详情抽屉 -->
                  <div v-if="sidebarChildTickets(s.id).length" class="mt-1 ml-3.5 space-y-0.5 border-l border-line/70 pl-2">
                    <div
                      v-for="t in sidebarChildTickets(s.id)"
                      :key="t.id"
                      class="flex items-center gap-1.5 text-[11px] py-0.5 px-1 -ml-1 rounded hover:bg-hover/80"
                      @click.stop="onSidebarTicketClick(t)"
                    >
                      <span class="w-1 h-1 rounded-full shrink-0" :class="statusDotClass(t.status)" />
                      <span class="truncate flex-1 text-ink-2">{{ shortTitle(t.title, 14) }}</span>
                      <span class="text-[10px] shrink-0" :class="t.status === 'pending_acceptance' ? 'c-warn' : 'c-run'">
                        {{ t.status === 'pending_acceptance' ? '待验收' : ticketStatusMeta(t.status).label }}
                      </span>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </template>
          <div v-if="!routerSessions.length" class="px-2 py-6 text-center text-[12px] text-ink-3">还没有任务会话</div>
        </div>
      </aside>

      <!-- ② 中间：路由对话流 + 底部 Working Dock + 输入框 -->
      <main class="flex-1 min-w-0 flex flex-col bg-transparent">
        <div class="shrink-0 h-11 px-4 lg:px-6 flex items-center gap-2.5 border-b border-line/60">
          <button type="button" class="lg:hidden text-ink-2" title="任务栏" @click="toggleLeft">
            <el-icon><List /></el-icon>
          </button>
          <span class="wb-avatar-router !w-6 !h-6 shrink-0">
            <el-icon class="text-[11px]"><Compass /></el-icon>
          </span>
          <span class="text-[13px] font-medium text-ink truncate shrink-0 max-w-[200px]" :title="activeGoal || activeDisplayTitle">{{ activeDisplayTitle }}</span>
          <button
            v-if="isProjectGroupSession && pgGroupId"
            type="button"
            class="flex items-center gap-1.5 px-2.5 py-1 rounded-full bg-primary-soft text-primary border border-primary/30 text-[11.5px] hover:bg-primary/20 transition-colors shrink-0 ml-2"
            title="群聊消息与专家协作已移至「协作群」页面，点击前往"
            @click="goCollaborationGroup"
          >
            <el-icon class="text-xs"><ChatLineRound /></el-icon>
            <span class="max-w-[180px] truncate">协作群：{{ pgGroupName }}</span>
            <span>前往 ›</span>
          </button>
          <span
            v-if="activeSessionId"
            class="text-[11px] px-2 py-0.5 rounded-full border border-line text-ink-2 shrink-0 hidden sm:inline-flex items-center gap-1.5"
          >
            <span class="w-1.5 h-1.5 rounded-full" :class="statusDotClass(sessionStatus)" />
            {{ isProjectGroupSession ? (pgRoomStatus === 'completed' ? '项目已完成' : sessionStatus === 'awaiting_clarify' ? '待你回答' : '群自治中') : (sessionStatus === 'running' ? '路由执行中' : sessionStatus === 'awaiting_child' ? '等 Worker 回执' : sessionStatus === 'awaiting_clarify' ? '待你回答' : sessionStatus === 'completed' ? '本轮已完成' : sessionStatus) }}
          </span>
          <div class="ml-auto flex items-center gap-3 shrink-0 text-[11.5px]">
            <button v-if="activeSessionId && currentTickets.length && !rightOpen" type="button" class="text-primary hover:text-primary-hover transition-colors" @click="flowOpen = true">执行流程 ›</button>
            <button v-if="activeSessionId" type="button" class="text-ink-3 hover:text-primary transition-colors" @click="openFull(0)">完整过程 ›</button>
            <button type="button" class="hidden xl:inline-flex items-center gap-1 transition-colors" :class="rightOpen ? 'text-primary' : 'text-ink-3 hover:text-ink'" @click="toggleRight">
              {{ rightOpen ? '收起进度栏' : '展开进度栏' }}
            </button>
          </div>
        </div>

        <!-- 项目群自治会话：标明所属协作群与跳转入口（群聊气泡只在「协作群」页展示） -->
        <div v-if="isProjectGroupSession && activeSessionId" class="shrink-0 px-4 lg:px-8 pt-3 max-w-[860px] w-full mx-auto">
          <div class="rounded-card border border-primary/25 bg-card/80 px-4 py-3 flex items-center gap-3">
            <div class="w-9 h-9 rounded-lg bg-primary/15 text-primary flex items-center justify-center shrink-0">
              <el-icon class="text-lg"><ChatLineRound /></el-icon>
            </div>
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-2 flex-wrap">
                <span class="text-[13px] font-semibold text-ink truncate">{{ pgGroupName || '项目协作群' }}</span>
                <span v-if="pgRoomStatus === 'completed'" class="text-[11px] px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-400">项目已完成</span>
                <span v-else class="text-[11px] px-1.5 py-0.5 rounded bg-primary/15 text-primary">群自治进行中</span>
                <span v-if="pgOpenQuestions > 0" class="text-[11px] px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-400">{{ pgOpenQuestions }} 个问题待确认</span>
              </div>
              <div class="text-[11.5px] text-ink-3 mt-0.5">
                本任务由 {{ pgMembers.length || 4 }} 位专家在项目协作群中直接沟通、派工与验收{{ pgLeadId ? '' : '' }}。群聊记录、专家进度与问题拍板请前往「协作群」查看与参与。
              </div>
            </div>
            <button type="button" class="wb-btn-grad !py-1.5 text-xs shrink-0" @click="goCollaborationGroup">前往协作群 ›</button>
          </div>
        </div>

        <!-- 对话滚动区（限宽 860px 居中） -->
        <div ref="scrollRef" class="flex-1 min-h-0 overflow-y-auto px-4 lg:px-8 py-4">
          <div class="max-w-[860px] mx-auto">
            <div v-if="!hasWork" class="py-16 flex flex-col items-center text-center">
              <div class="wb-avatar-router !w-14 !h-14 mb-4">
                <el-icon class="text-xl"><Compass /></el-icon>
              </div>
              <h1 class="text-[22px] font-semibold text-ink tracking-tight">有什么要我做的？</h1>
              <p class="text-[13px] text-ink-2 mt-2 max-w-[480px] leading-relaxed">
                说需求就行。我来拆活、找人、盯着做完——可以同时安排好几件事，进度在左侧任务栏和右侧进度栏随时看得到。
              </p>
            </div>

            <div v-if="hiddenCount > 0" class="text-[11.5px] text-ink-3 mb-3 flex items-center gap-2">
              <span>更早的 {{ hiddenCount }} 轮</span>
              <button type="button" class="text-primary hover:text-primary-hover" @click="router.push('/history')">去历史记录看 ›</button>
            </div>

            <RouterTurn
              v-for="t in visibleTurns"
              :key="t.startIndex"
              :turn="t.events"
              :start-index="t.startIndex"
              :session-id="activeSessionId"
              :interrupted="sessionInterrupted"
              :session-status="sessionStatus"
              :ticket-status-map="ticketStatusMap"
              :ticket-bot-names="ticketBotNames"
              @open-session="openFull"
              @clarify-sent="onClarifySent"
              @refresh-tickets="refreshGlobalTickets"
            />
          </div>
        </div>

        <!-- 底部：Working Dock + 输入框 -->
        <div class="shrink-0 px-4 lg:px-8 pb-3 pt-1">
          <div class="max-w-[860px] mx-auto space-y-2">
            <div v-if="isWorking" class="rounded-card border border-primary/35 bg-sunken/95 backdrop-blur shadow-lg overflow-hidden">
              <div class="px-3 py-2 flex items-center gap-2.5">
                <span class="wb-dot wb-dot-running animate-pulse shrink-0" />
                <span class="text-[12.5px] font-medium text-ink truncate">{{ dockPhaseLabel }}</span>
                <span class="text-[11.5px] text-ink-3 tabular-nums shrink-0">{{ fmtDuration(currentTurnStartedAt) }}</span>
                <div class="ml-auto flex items-center gap-1.5 shrink-0">
                  <button v-for="t in currentRunningTickets.slice(0, 3)" :key="`dock-${t.id}`" type="button"
                          class="hidden sm:inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] border border-line bg-card/80 text-ink-2 hover:border-primary max-w-[170px]"
                          :title="t.title" @click="openTicketDrawer(t.id)">
                    <span class="w-1 h-1 rounded-full bg-cyan-400 shrink-0" />
                    <span class="truncate">{{ shortTitle(t.title, 10) }}</span>
                  </button>
                  <button type="button" class="text-[11.5px] text-primary hover:text-primary-hover ml-1" @click="openFull(0)">实时过程 ›</button>
                </div>
              </div>
              <div v-if="liveStreaming" class="px-3 pb-2 text-[12px] text-ink-2 line-clamp-2">{{ liveStreaming }}</div>
            </div>

            <div v-if="sessionStatus === 'running' && activeSessionId" class="flex items-center justify-between text-[11.5px] px-1">
              <span class="text-primary/90">当前会话正在忙 —— 直接发送会另开并行会话同时跑</span>
              <label class="inline-flex items-center gap-1.5 cursor-pointer text-ink-3 select-none">
                <input v-model="appendToBusy" type="checkbox" />
                <span>追加进当前会话</span>
              </label>
            </div>

            <div v-if="!isProjectGroupSession" class="flex items-center justify-between text-[11.5px] px-1">
              <label class="inline-flex items-center gap-1.5 cursor-pointer text-ink-2 select-none" title="项目群模式：自动拉项目负责人和可复用的领域专家建群，群里按 @ 规则自治协作，Lead 负责验收；一般不用你盯">
                <input v-model="pgModeEnabled" type="checkbox" />
                <span>项目群自治模式（可复用专家 + 群聊协作 + 负责人验收）</span>
              </label>
              <span v-if="pgModeEnabled" class="text-[10.5px] text-primary">推荐</span>
            </div>
            <div v-else class="text-[11px] text-ink-3 px-1">直接在此发消息 = 与路由对话；专家之间的群聊与进度请点上方「前往协作群」。</div>
            <div class="input-wrap">
              <div class="w-full rounded-card border border-primary bg-sunken overflow-hidden">
                <textarea
                  ref="inputRef"
                  v-model="text"
                  :rows="2"
                  placeholder="说你要做什么…（同时想做多件事，分几条连续发就行）"
                  class="w-full px-3.5 pt-3 pb-1.5 text-[13.5px] leading-[1.6] text-ink bg-transparent resize-none outline-none placeholder:text-ink-3"
                  :disabled="submitting"
                  @keydown="onKeydown"
                />
                <div class="flex items-center justify-between px-2.5 pb-2.5">
                  <span class="text-[11px] text-ink-3 pl-1">Enter 发送 · Shift+Enter 换行</span>
                  <button type="button" class="wb-btn-grad" :disabled="!canSubmit" @click="submit">
                    <el-icon class="text-xs"><Promotion /></el-icon>
                    {{ submitting ? '正在安排…' : (sessionStatus === 'running' && !appendToBusy ? '另开并行任务' : '发送') }}
                  </button>
                </div>
              </div>
            </div>
          </div>
        </div>
      </main>

      <!-- ③ 右侧实时进度栏 -->
      <aside v-if="rightOpen" class="hidden xl:flex xl:w-[308px] shrink-0 flex-col border-l border-line bg-card/30 overflow-hidden">
        <div class="shrink-0 h-11 px-3.5 flex items-center justify-between border-b border-line/60">
          <div class="flex items-center gap-2 text-[12.5px] font-semibold text-ink">
            <span>任务进度</span>
            <span v-if="currentTickets.length" class="text-[11px] font-normal text-ink-3">{{ currentTickets.length }} 单</span>
          </div>
          <button v-if="activeSessionId && currentTickets.length" type="button" class="text-[11px] text-primary hover:text-primary-hover" @click="flowOpen = true">
            执行流程 ›
          </button>
        </div>

        <div class="flex-1 min-h-0 overflow-y-auto px-3 py-3 space-y-4">
          <section>
            <div class="flex items-center justify-between mb-2 px-0.5">
              <span class="text-[11px] font-medium text-ink-3">当前会话任务</span>
              <span class="text-[10.5px] text-ink-3">实时同步</span>
            </div>
            <div v-if="!currentTickets.length" class="text-[12px] text-ink-3 px-2 py-4 text-center rounded-btn border border-dashed border-line/70">
              {{ activeSessionId ? '当前会话还没有派出工单' : '发一句话后，这里会显示每张工单与执行 Bot 的进度' }}
            </div>
            <div v-else class="space-y-2">
              <div
                v-for="(t, idx) in currentTickets"
                :key="t.id"
                class="rounded-card border border-line bg-sunken/50 p-2.5 hover:border-line-strong transition-colors"
              >
                <div class="flex items-start gap-2">
                  <span class="w-1.5 h-1.5 rounded-full mt-1.5 shrink-0" :class="statusDotClass(t.status)" />
                  <div class="min-w-0 flex-1">
                    <div class="flex items-start gap-1.5">
                      <span class="text-[10.5px] font-mono px-1 rounded bg-primary-soft text-primary shrink-0 mt-0.5">{{ idx + 1 }}</span>
                      <div class="text-[12.5px] font-medium text-ink leading-[1.45] flex-1" :title="t.title">{{ shortTitle(t.title, 18) }}</div>
                    </div>
                    <div class="flex items-center gap-2 mt-1 text-[10.5px] text-ink-3">
                      <span class="truncate">{{ ticketBotName(t) }}</span>
                      <span class="ml-auto shrink-0" :class="t.status === 'pending_acceptance' ? 'c-warn' : ['failed', 'stopped'].includes(t.status) ? 'c-err' : 'text-ink-3'">
                        {{ ticketStatusMeta(t.status).label }}
                      </span>
                    </div>
                    <div v-if="['running', 'assigned'].includes(t.status)" class="mt-1.5 h-1 rounded-full bg-primary/10 overflow-hidden">
                      <div class="h-full w-1/2 rounded-full bg-primary animate-pulse" />
                    </div>
                    <div v-if="['running', 'assigned'].includes(t.status)" class="mt-1 text-[10.5px] c-run tabular-nums">
                      本次状态已持续 {{ fmtDuration(t.updated_at) }}
                    </div>
                    <div class="flex items-center gap-2 mt-2">
                      <template v-if="t.status === 'pending_acceptance'">
                        <button type="button" class="wb-btn-grad !py-0.5 !px-2 text-[11px]" :disabled="!!quickActing" @click="quickCommand(t, 'accept')">验收通过</button>
                        <button type="button" class="text-[11px] text-ink-2 hover:text-primary" @click="openTicketDrawer(t.id)">详情 / 退回</button>
                      </template>
                      <template v-else-if="t.status === 'failed' || t.status === 'stopped'">
                        <button type="button" class="wb-btn-ghost !py-0.5 !px-2 text-[11px]" :disabled="!!quickActing" @click="quickCommand(t, 'retry')">重新派活</button>
                        <button type="button" class="text-[11px] text-ink-2 hover:text-primary ml-auto" @click="openTicketDrawer(t.id)">详情 ›</button>
                      </template>
                      <button v-else type="button" class="text-[11px] text-primary hover:text-primary-hover ml-auto" @click="openTicketDrawer(t.id)">详情 ›</button>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </section>

          <section v-if="otherRunningTickets.length">
            <div class="text-[11px] font-medium text-ink-3 mb-2 px-0.5">其它会话正在跑</div>
            <div class="space-y-1.5">
              <button
                v-for="t in otherRunningTickets"
                :key="`or-${t.id}`"
                type="button"
                class="w-full text-left rounded-btn border border-line/60 bg-sunken/30 px-2.5 py-2 hover:border-primary/40 transition-colors"
                @click="switchSession(t.session_id)"
              >
                <div class="flex items-center gap-1.5">
                  <span class="w-1.5 h-1.5 rounded-full bg-cyan-400 dot-live shrink-0" />
                  <span class="text-[11.5px] text-ink truncate">{{ shortTitle(t.title, 16) }}</span>
                </div>
                <div class="text-[10.5px] text-ink-3 mt-0.5 pl-3 truncate">{{ sessionTitleById[t.session_id] || '会话' }} · {{ ticketBotName(t) }}</div>
              </button>
            </div>
          </section>
        </div>
      </aside>
    </div>

    <!-- 执行流程与通信记录弹窗 -->
    <FlowTimelineDialog
      v-model="flowOpen"
      :session-id="activeSessionId"
      :session-goal="activeGoal"
      :events="events"
      :tickets="ticketsBySession.get(activeSessionId) || []"
      @open-ticket="(id) => { flowOpen = false; openTicketDrawer(id) }"
    />

    <!-- 详情抽屉 -->
    <el-drawer v-model="drawerOpen" size="640px" :with-header="false">
      <div v-if="drawerTicketId" class="p-1">
        <div class="flex items-center justify-between mb-4 pb-2 border-b border-line">
          <span class="text-sm font-medium text-ink">任务详情与实时进度</span>
          <div class="flex items-center gap-3">
            <button type="button" class="text-xs text-primary hover:underline" @click="goWorkerDetail(drawerTicketId)">Worker 详情页 ›</button>
            <button type="button" class="text-xs text-ink-3 hover:text-ink" @click="drawerTicketId = ''">关闭</button>
          </div>
        </div>
        <TicketDetail :ticket-id="drawerTicketId" :bots="bots" @changed="refreshGlobalTickets" />
      </div>
    </el-drawer>
  </div>
</template>

<style scoped>
.c-warn { color: #fbbf24; }
.c-run { color: #22d3ee; }
.c-err { color: #fb7185; }
:global(html.light) .c-warn { color: #b45309; }
:global(html.light) .c-run { color: #0891b2; }
:global(html.light) .c-err { color: #e11d48; }
.dot-live {
  animation: dotPulse 1.6s ease-in-out infinite;
}
@keyframes dotPulse {
  0%, 100% { opacity: 1; box-shadow: 0 0 0 0 rgba(34, 227, 255, 0.35); }
  50% { opacity: 0.75; box-shadow: 0 0 0 4px rgba(34, 227, 255, 0); }
}
.input-wrap {
  position: relative;
  border-radius: calc(var(--bma-radius) + 5px);
  box-shadow: 0 0 0 4px var(--bma-input-halo, rgba(34, 227, 255, .06)), 0 0 20px 4px var(--bma-glow-1);
}
.input-wrap::before {
  content: "";
  position: absolute;
  inset: -2px;
  border-radius: calc(var(--bma-radius) + 2px);
  padding: 1.5px;
  background: var(--bma-grad-edge);
  -webkit-mask: linear-gradient(#000 0 0) content-box, linear-gradient(#000 0 0);
  -webkit-mask-composite: xor;
  mask-composite: exclude;
  opacity: 0.75;
  pointer-events: none;
}
</style>
