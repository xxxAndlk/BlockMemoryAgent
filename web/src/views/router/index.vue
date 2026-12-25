<script setup lang="ts">
// 路由入口页 —— 多任务并行工作台（2026-12-25 重做）。
//
// 旧版的三个真实痛点（用户截图实证）：
//   1. 进页面被拽回 3 天前卡在 awaiting_child 的僵尸会话（「最近的AI大事」），
//      刚跑完的新任务反而看不见；
//   2. 只绑定单个 activeSessionId 串行铺轮次，同时跑几件事时看不到全局进度；
//   3. 等待态只有一句「正在安排…」，看不到哪些 Bot 在干、干了多久、卡在哪。
//
// 新版结构：
//   ① 顶栏 + 会话切换条（多个并行会话都能一键切换，不再互相覆盖）；
//   ② 「正在处理 · 待你处理」跨会话并行任务看板（从 tickets 真实状态聚合，
//      不受当前查看哪个会话限制）；
//   ③ 当前会话轮次（RouterTurn）+ 实时等待面板（在跑 Bot 卡、已跑时长、
//      路由正在调的工具/正在说的话）；
//   ④ 底部输入框：当前会话忙时默认「另开并行会话」发送，不阻塞新任务。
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
import RouterTurn from './RouterTurn.vue'

const router = useRouter()
const route = useRoute()
const { recentTurns } = useRouterTurns()

const text = ref('')
const submitting = ref(false)
const inputRef = ref<HTMLTextAreaElement | null>(null)
/** 当前会话正在跑时，是否追加到当前会话（默认 false = 另开并行会话）。 */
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
const activeSessionId = ref('')
const activeGoal = ref('')
const events = ref<SessionEvent[]>([])
const sessionStatus = ref('')
const liveStreaming = ref('')
const sessionInterrupted = ref(false)

let closeStream: (() => void) | null = null

/** 全局时钟（每秒走一次）：驱动「已跑多久」「已等待多久」实时计时。 */
const nowMs = ref(Date.now())
let clockTimer: ReturnType<typeof setInterval> | null = null

// ---------------------------------------------------------------------------
// 会话列表（多会话并行切换）
// ---------------------------------------------------------------------------
const routerSessions = ref<SessionSummary[]>([])

function isRouterSession(s: SessionSummary): boolean {
  return (s.kind || '') === 'router_home' || (s.kind || '') === 'superagent_home'
}

function sessionLabel(s: SessionSummary): string {
  const t = (s.title || s.goal || '').replace(/\s+/g, ' ').trim()
  return t.length > 18 ? t.slice(0, 18) + '…' : t || '未命名会话'
}

async function refreshRouterSessions() {
  try {
    const list = await listSessions(60)
    routerSessions.value = list.filter(isRouterSession).sort((a, b) =>
      String(b.started_at || '').localeCompare(String(a.started_at || '')),
    )
  } catch { /* 网络抖动保持旧值 */ }
}

// ---------------------------------------------------------------------------
// 跨会话全局任务看板
// ---------------------------------------------------------------------------
const allTickets = ref<TicketRow[]>([])
const bots = ref<BotSpec[]>([])
const ticketStatusMap = ref<Record<string, string>>({})
const ticketBotNames = ref<Record<string, string>>({})
const ticketsLoaded = ref(false)

const botNameById = computed(() => {
  const m: Record<string, string> = {}
  for (const b of bots.value) m[b.id] = b.name
  return m
})

const sessionTitleById = computed(() => {
  const m: Record<string, string> = {}
  for (const s of routerSessions.value) m[s.id] = sessionLabel(s)
  return m
})

const ACTIVE_TICKET_STATUSES = new Set(['running', 'assigned', 'ready', 'open', 'backlog', 'waiting_human', 'blocked', 'discussing'])

/** 看板展示的工单：所有进行中/待验收 + 最近 24 小时内失败的单。 */
const boardTickets = computed(() => {
  const out: TicketRow[] = []
  for (const t of allTickets.value) {
    if (t.ticket_kind === 'resident') continue
    if (t.status === 'pending_acceptance' || ACTIVE_TICKET_STATUSES.has(t.status)) {
      out.push(t)
    } else if (t.status === 'failed' || t.status === 'stopped') {
      const ts = Date.parse(t.updated_at || t.created_at || '')
      if (!Number.isNaN(ts) && nowMs.value - ts < 24 * 3600 * 1000) out.push(t)
    }
  }
  const rank = (st: string) => {
    if (st === 'running' || st === 'assigned') return 0
    if (st === 'pending_acceptance' || st === 'waiting_human') return 1
    if (st === 'ready' || st === 'open' || st === 'backlog') return 2
    return 3
  }
  return out.sort((a, b) => {
    const r = rank(a.status) - rank(b.status)
    if (r !== 0) return r
    return String(b.updated_at || '').localeCompare(String(a.updated_at || ''))
  })
})

const runningTickets = computed(() => boardTickets.value.filter((t) => ['running', 'assigned'].includes(t.status)))
const pendingTickets = computed(() => boardTickets.value.filter((t) => t.status === 'pending_acceptance' || t.status === 'waiting_human'))
const failedTickets = computed(() => boardTickets.value.filter((t) => ['failed', 'stopped'].includes(t.status)))
/** 除当前查看会话外，仍在运行或等你回答的路由会话（避免你的任务在别的会话里却看不见）。 */
const otherBusySessions = computed(() =>
  routerSessions.value.filter((s) => s.id !== activeSessionId.value && ['running', 'awaiting_clarify', 'awaiting_child'].includes(s.status || '')),
)

/** 当前会话名下正在执行中的工单（等待面板用）。 */
const currentSessionActiveTickets = computed(() =>
  boardTickets.value.filter((t) => t.session_id === activeSessionId.value && ['running', 'assigned', 'ready'].includes(t.status)),
)

function botLabelForTicket(t: TicketRow): string {
  if (!t.bot_id) return '待分配 Bot'
  return botNameById.value[t.bot_id] || ticketBotNames.value[t.id] || t.bot_id.slice(0, 10)
}

function fmtElapsed(fromIso?: string): string {
  if (!fromIso) return ''
  const ts = Date.parse(fromIso)
  if (Number.isNaN(ts)) return ''
  let sec = Math.max(0, Math.floor((nowMs.value - ts) / 1000))
  if (sec >= 86400) {
    const d = Math.floor(sec / 86400)
    const h = Math.floor((sec % 86400) / 3600)
    return `已 ${d}天${h}小时`
  }
  const m = Math.floor(sec / 60)
  const s = sec % 60
  return m > 0 ? `${m}分${String(s).padStart(2, '0')}秒` : `${s}秒`
}



async function refreshGlobalTickets() {
  try {
    const [tRes, bRes] = await Promise.all([
      listTickets({ limit: 200 }),
      bots.value.length ? Promise.resolve(null) : listBots().catch(() => null),
    ])
    if (bRes) bots.value = bRes.bots || []
    allTickets.value = tRes.tickets || []
    ticketsLoaded.value = true
    const nextStatus: Record<string, string> = { ...ticketStatusMap.value }
    const nextNames: Record<string, string> = { ...ticketBotNames.value }
    for (const t of allTickets.value) {
      nextStatus[t.id] = t.status
      if (t.bot_id) nextNames[t.bot_id] = botNameById.value[t.bot_id] || nextNames[t.bot_id] || ''
    }
    ticketStatusMap.value = nextStatus
    ticketBotNames.value = nextNames
  } catch { /* 下次周期再试 */ }
}

// 每 5 秒兜底轮询全局工单与会话状态（SSE 只覆盖当前查看会话）。
let pollTimer: ReturnType<typeof setInterval> | null = null
function startPolling() {
  if (pollTimer) return
  pollTimer = setInterval(async () => {
    void refreshGlobalTickets()
    if (activeSessionId.value && (running.value || sessionStatus.value === 'completed')) {
      try {
        const s = await getSession(activeSessionId.value)
        const st = s.status || ''
        if (st && st !== sessionStatus.value) {
          sessionStatus.value = st
          if (st !== 'running') {
            try {
              const bak = await listSessionEvents(activeSessionId.value)
              if (bak.events.length > events.value.length) events.value = bak.events.map(toSessionEvent)
            } catch { /* ignore */ }
          }
        }
      } catch { /* ignore */ }
    }
  }, 5000)
}

// 事件流工单变更防抖刷新
let ticketRefreshTimer: ReturnType<typeof setTimeout> | null = null
function scheduleTicketRefresh() {
  if (ticketRefreshTimer) clearTimeout(ticketRefreshTimer)
  ticketRefreshTimer = setTimeout(() => {
    ticketRefreshTimer = null
    void refreshGlobalTickets()
    void refreshRouterSessions()
  }, 600)
}

// 报告卡点开详情：本页右侧抽屉直接展示（不跳走、不丢上下文）。
const drawerTicketId = ref('')
const drawerOpen = computed({
  get: () => !!drawerTicketId.value,
  set: (v: boolean) => { if (!v) drawerTicketId.value = '' },
})
function openTicketDrawer(ticketId: string) {
  drawerTicketId.value = ticketId
}
function goWorkerDetail(ticketId?: string) {
  const tid = ticketId || drawerTicketId.value
  const tk = allTickets.value.find((t) => t.id === tid)
  const q: Record<string, string> = {}
  if (tk?.bot_id) q.bot = tk.bot_id
  if (tid) q.ticket = tid
  drawerTicketId.value = ''
  void router.push({ path: '/workers/detail', query: q })
}

// 看板内快捷验收/重派（点了立即刷新，状态不会卡住）
const quickActing = ref('')
async function quickCommand(t: TicketRow, cmd: 'accept' | 'return' | 'retry' | 'cancel', note = '') {
  if (quickActing.value) return
  if (cmd === 'return' && !note) {
    // 需要退回原因 → 打开详情抽屉让用户填
    openTicketDrawer(t.id)
    return
  }
  quickActing.value = t.id + ':' + cmd
  try {
    await commandTicket(t.id, cmd, note)
    await refreshGlobalTickets()
    if (t.session_id === activeSessionId.value) {
      const bak = await listSessionEvents(activeSessionId.value).catch(() => null)
      if (bak && bak.events.length > events.value.length) events.value = bak.events.map(toSessionEvent)
    }
    ElMessage.success(cmd === 'accept' ? '已验收通过' : cmd === 'retry' ? '已重新派活' : cmd === 'cancel' ? '已取消' : '已提交')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    quickActing.value = ''
  }
}

// ---------------------------------------------------------------------------
// 当前会话轮次与流
// ---------------------------------------------------------------------------
interface RawTurn { startIndex: number; events: SessionEvent[] }

const allTurns = computed<RawTurn[]>(() => {
  const out: RawTurn[] = []
  let cur: RawTurn | null = null
  for (let i = 0; i < events.value.length; i++) {
    const ev = events.value[i]
    if (ev.type === 'user_message') {
      cur = { startIndex: i, events: [ev] }
      out.push(cur)
      continue
    }
    if (cur) cur.events.push(ev)
  }
  return out
})

const visibleTurns = computed(() => {
  const n = recentTurns.value
  if (n <= 0) return allTurns.value
  return allTurns.value.slice(-n)
})
const hiddenCount = computed(() => Math.max(0, allTurns.value.length - visibleTurns.value.length))
const hasWork = computed(() => allTurns.value.length > 0 || running.value)
const running = computed(() => ['running', 'awaiting_clarify', 'awaiting_child'].includes(sessionStatus.value))
const canSubmit = computed(() => text.value.trim() !== '' && !submitting.value)

/** 当前会话是否在真正执行一轮（区别于 awaiting_child 在等 Worker）。 */
const routerBusyTurn = computed(() => sessionStatus.value === 'running' || sessionStatus.value === 'awaiting_clarify')

/** 路由正在干什么（等待横幅标题与动态小字）。 */
const livePhaseTitle = computed(() => {
  if (sessionStatus.value === 'awaiting_clarify') return '路由在等你回答一个问题'
  if (sessionStatus.value === 'awaiting_child') {
    const n = currentSessionActiveTickets.value.length || Math.max(1, runningTickets.value.filter((t) => t.session_id === activeSessionId.value).length)
    return n > 1 ? `Worker 正在并行处理 ${n} 项任务` : 'Worker 正在执行任务'
  }
  if (sessionStatus.value === 'running') return allTurns.value.length ? '路由正在安排 / 处理你的需求' : '路由正在启动…'
  return ''
})

const lastRouterActivity = computed(() => {
  for (let i = events.value.length - 1; i >= 0; i--) {
    const e = events.value[i]
    const k = e.kind || e.type || ''
    if (k === 'tool_call' && e.tool) {
      const friendly: Record<string, string> = {
        create_ticket: '正在创建工单…', assign_ticket: '正在把活派给 Bot…', create_worker: '正在组建新 Worker…',
        review_ticket: '正在验收工单…', report_to_user: '正在整理给你的回复…', list_bots: '正在查看谁有空…',
        get_ticket: '正在核对工单状态…',
      }
      return friendly[e.tool] || `正在调用工具 ${e.tool}…`
    }
    if (k === 'assistant_text' && e.message) return e.message
  }
  return liveStreaming.value || '理解需求、拆分任务、匹配合适的 Bot（推理模型思考可能需要十几秒）…'
})

/** 本轮会话开始执行的时间（取最后一条 user_message 时间），用于「本轮已处理 X」计时。 */
const currentTurnStartedAt = computed(() => {
  for (let i = events.value.length - 1; i >= 0; i--) {
    if (events.value[i].type === 'user_message') return events.value[i].timestamp
  }
  return events.value[0]?.timestamp || ''
})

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
        return
      }
      events.value = mergeEvent(events.value, ev)
      if (ev.type === 'agent_done') sessionStatus.value = 'completed'
      const k = ev.kind || ev.type || ''
      if (k === 'ticket_status' || k === 'ticket_result') scheduleTicketRefresh()
    },
    (finalStatus) => { if (finalStatus) sessionStatus.value = finalStatus },
    () => { /* 内部自动重连 */ },
    (d) => { liveStreaming.value = d.streaming_text || '' },
  )
}

function eventKey(ev: SessionEvent): string {
  return `${ev.type}|${ev.timestamp}|${ev.message}`
}

function mergeEvent(list: SessionEvent[], ev: SessionEvent): SessionEvent[] {
  const k = eventKey(ev)
  const i = list.findIndex((e) => eventKey(e) === k)
  if (i >= 0) {
    const next = list.slice()
    next[i] = ev
    return next
  }
  return [...list, ev]
}

async function refreshCurrentEventsFromStore(sid: string) {
  try {
    const bak = await listSessionEvents(sid)
    if (bak.events.length > events.value.length) events.value = bak.events.map(toSessionEvent)
  } catch { /* ignore */ }
}

/** 切到某个已存在的会话。 */
async function switchSession(sessionId: string, updateStorage = true) {
  if (!sessionId) return
  closeStream?.()
  activeSessionId.value = sessionId
  sessionStatus.value = ''
  liveStreaming.value = ''
  sessionInterrupted.value = false
  events.value = []
  try {
    const sess = await getSession(sessionId)
    const st = sess.status || ''
    activeGoal.value = sess.goal || ''
    sessionStatus.value = st
    sessionInterrupted.value = st === 'error'
    let restored = sess.events || []
    if (restored.length < 5 || st !== 'running') {
      try {
        const bak = await listSessionEvents(sessionId)
        if (bak.events.length > restored.length) restored = bak.events.map(toSessionEvent)
      } catch { /* ignore */ }
    }
    events.value = restored
    if (updateStorage) {
      try { localStorage.setItem(ACTIVE_KEY, sessionId) } catch { /* ignore */ }
    }
    attachStream(sessionId)
  } catch (e) {
    ElMessage.error('加载会话失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function submit() {
  const goal = text.value.trim()
  if (!goal || submitting.value) return
  submitting.value = true
  try {
    // 当前会话路由正在处理中且用户没勾选「追加到当前会话」→ 另开独立并行会话，互不阻塞。
    const openParallel = !activeSessionId.value || (sessionStatus.value === 'running' && !appendToBusy.value)
    if (openParallel) {
      const sess = await createSession(
        goal, undefined, undefined, undefined, undefined, undefined, undefined, undefined,
        undefined, undefined, 'router_home',
      )
      activeSessionId.value = sess.id
      activeGoal.value = goal
      events.value = sess.events || []
      sessionStatus.value = sess.status || 'running'
      sessionInterrupted.value = false
      try { localStorage.setItem(ACTIVE_KEY, sess.id) } catch { /* ignore */ }
      attachStream(sess.id)
      void refreshRouterSessions()
      if (goal === text.value.trim()) text.value = ''
      scrollToBottom()
    } else {
      await sendMessage(activeSessionId.value, goal)
      sessionStatus.value = 'running'
      try { localStorage.setItem(ACTIVE_KEY, activeSessionId.value) } catch { /* ignore */ }
      const sent = goal
      if (sent === text.value.trim()) text.value = ''
      scrollToBottom()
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
  try { localStorage.removeItem(ACTIVE_KEY) } catch { /* ignore */ }
  void nextTick(() => inputRef.value?.focus())
}

function onClarifySent() {
  sessionStatus.value = 'running'
  void refreshCurrentEventsFromStore(activeSessionId.value)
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
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    void submit()
  }
}

/**
 * 默认该打开哪个会话（修「进来看到的是 3 天前的僵尸会话而不是刚做的任务」）：
 *   优先级：1) 正在跑一轮的路由（running，按开始时间最新）；
 *           2) 在等用户回答（awaiting_clarify）；
 *           3) 最近 30 分钟内仍在等子任务的会话（awaiting_child，且非陈旧僵尸）；
 *           4) 已完成的最近会话（completed —— 用户刚跑完的任务回来就该看到它）；
 *           5) 最近一个路由会话。
 */
function pickDefaultSession(list: SessionSummary[]): string {
  const now = Date.now()
  const buckets: Record<string, SessionSummary[]> = { 0: [], 1: [], 2: [], 3: [], 4: [] }
  for (const s of list) {
    if (!isRouterSession(s)) continue
    const st = s.status || ''
    const ts = Date.parse(s.started_at || '') || 0
    const ageMs = now - ts
    if (st === 'running') buckets[0].push(s)
    else if (st === 'awaiting_clarify') buckets[1].push(s)
    else if (st === 'awaiting_child' && ageMs < 30 * 60 * 1000) buckets[2].push(s)
    else if (st === 'completed') buckets[3].push(s)
    else buckets[4].push(s)
  }
  for (const k of [0, 1, 2, 3, 4]) {
    if (buckets[k].length) return buckets[k][0].id
  }
  return ''
}

function statusDotClass(st: string) {
  if (st === 'running' || st === 'assigned') return 'bg-cyan-400 animate-pulse'
  if (st === 'pending_acceptance' || st === 'awaiting_child' || st === 'waiting_human') return 'bg-amber-400'
  if (st === 'done' || st === 'completed') return 'bg-emerald-500'
  if (st === 'failed' || st === 'error') return 'bg-rose-500'
  return 'bg-slate-400'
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

  // 先看 localStorage 记忆点是否还值得恢复：
  // 若记忆点是个陈旧会话（如 3 天前 awaiting_child）而列表里有更新鲜的活动/已完成会话，优先展示新鲜的。
  let saved = ''
  try { saved = localStorage.getItem(ACTIVE_KEY) || '' } catch { saved = '' }
  if (saved) {
    try {
      const sess = await getSession(saved)
      const st = sess.status || ''
      const staleAwaiting = st === 'awaiting_child' || st === 'error'
      if (staleAwaiting) {
        const better = pickDefaultSession(routerSessions.value)
        if (better && better !== saved) {
          await switchSession(better)
          return
        }
      }
      await switchSession(saved, false)
      return
    } catch { /* 落到默认挑选 */ }
  }

  const pick = pickDefaultSession(routerSessions.value)
  if (pick) await switchSession(pick)
})

onUnmounted(() => {
  closeStream?.()
  if (clockTimer) clearInterval(clockTimer)
  if (pollTimer) clearInterval(pollTimer)
  if (ticketRefreshTimer) clearTimeout(ticketRefreshTimer)
})
</script>

<template>
  <div class="h-full overflow-y-auto flex flex-col items-center px-4 lg:px-8 py-3">
    <div class="wb-stage wb-stage-wide w-full flex-1 min-h-0 flex flex-col px-5 py-3">
      <span class="wb-stage-top" />
      <span class="wb-stage-grid" />
      <span class="wb-stage-corner wb-stage-corner-tl" />
      <span class="wb-stage-corner wb-stage-corner-tr" />
      <span class="wb-stage-corner wb-stage-corner-bl" />
      <span class="wb-stage-corner wb-stage-corner-br" />
      <span class="wb-stage-rail-right" />

      <!-- 顶栏：标题 + 实时统计 + 新会话 -->
      <div class="shrink-0 flex items-center gap-3 pb-2.5 border-b border-line/60 relative z-10">
        <span class="wb-avatar-router !w-7 !h-7">
          <el-icon class="text-xs"><Compass /></el-icon>
        </span>
        <div class="flex items-baseline gap-2 min-w-0">
          <span class="text-[14px] font-semibold text-ink">路由工作台</span>
          <span class="text-[11.5px] text-ink-3 hidden sm:inline">同时安排几件事也没问题，进度都在这里汇总</span>
        </div>
        <div class="ml-auto flex items-center gap-2.5 text-[11.5px] shrink-0">
          <span v-if="runningTickets.length" class="inline-flex items-center gap-1.5 text-cyan-400">
            <span class="w-1.5 h-1.5 rounded-full bg-cyan-400 animate-pulse" />进行中 {{ runningTickets.length }}
          </span>
          <span v-if="pendingTickets.length" class="text-amber-400">待你验收 {{ pendingTickets.length }}</span>
          <span v-if="failedTickets.length" class="text-rose-400">失败/中断 {{ failedTickets.length }}</span>
          <button type="button" class="wb-btn-ghost !py-1 !px-2.5 text-xs" @click="startNew">＋ 新任务</button>
        </div>
      </div>

      <!-- ① 多会话切换条（并行会话一目了然） -->
      <div v-if="routerSessions.length || activeSessionId" class="shrink-0 flex items-center gap-1.5 py-2 overflow-x-auto relative z-10">
        <span class="text-[11px] text-ink-3 shrink-0 mr-1">会话</span>
        <button
          v-for="s in routerSessions.slice(0, 8)"
          :key="s.id"
          type="button"
          class="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[12px] border transition-colors shrink-0 max-w-[230px]"
          :class="s.id === activeSessionId
            ? 'border-primary bg-primary-soft text-primary'
            : 'border-line/70 text-ink-2 hover:border-line-strong hover:text-ink'"
          :title="(s.title || s.goal || '') + ' · ' + s.status"
          @click="switchSession(s.id)"
        >
          <span class="w-1.5 h-1.5 rounded-full shrink-0" :class="statusDotClass(s.status)" />
          <span class="truncate">{{ sessionLabel(s) }}</span>
        </button>
      </div>

      <!-- 其它正在处理/待你回答的会话提醒 -->
      <div v-if="otherBusySessions.length" class="shrink-0 mb-2 rounded-btn border border-cyan-500/25 bg-cyan-500/5 px-3 py-1.5 flex items-center gap-2 flex-wrap text-[12px] relative z-10">
        <span class="text-cyan-400 shrink-0">●</span>
        <span class="text-ink-2 shrink-0">其它会话还有正在处理的事：</span>
        <button
          v-for="s in otherBusySessions"
          :key="`ob-${s.id}`"
          type="button"
          class="inline-flex items-center gap-1.5 px-2 py-0.5 rounded border border-line/70 bg-card hover:border-primary text-ink-2 max-w-[260px]"
          @click="switchSession(s.id)"
        >
          <span class="w-1.5 h-1.5 rounded-full shrink-0" :class="statusDotClass(s.status)" />
          <span class="truncate">{{ sessionLabel(s) }}</span>
          <span class="text-[10.5px] shrink-0" :class="s.status === 'awaiting_clarify' ? 'text-amber-400' : 'text-cyan-400'">
            {{ s.status === 'awaiting_clarify' ? '待你回答' : '运行中' }}
          </span>
        </button>
      </div>

      <!-- ② 跨会话并行任务看板（有进行中的活、待验收或失败单时显示） -->
      <div v-if="boardTickets.length" class="shrink-0 rounded-card border border-line bg-sunken/40 mb-2.5 relative z-10">
        <div class="flex items-center justify-between px-3 pt-2 pb-1.5">
          <div class="flex items-center gap-3 text-[12px]">
            <span class="font-medium text-ink">正在处理 · 待你处理</span>
            <span class="text-[11px] text-ink-3">跨会话实时同步 · 每 5 秒自动刷新</span>
          </div>
          <button type="button" class="text-[11.5px] text-primary hover:text-primary-hover" @click="router.push('/tickets')">
            全部任务 ›
          </button>
        </div>
        <div class="px-3 pb-2.5 grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-2 max-h-[220px] overflow-y-auto">
          <div
            v-for="t in boardTickets.slice(0, 12)"
            :key="t.id"
            class="rounded-card border px-3 py-2 cursor-pointer transition-colors group"
            :class="t.session_id === activeSessionId
              ? 'border-primary/40 bg-primary-soft/20 hover:border-primary'
              : 'border-line/80 bg-card/60 hover:border-line-strong'"
            @click="openTicketDrawer(t.id)"
          >
            <div class="flex items-center gap-2">
              <span class="w-1.5 h-1.5 rounded-full shrink-0" :class="statusDotClass(t.status)" />
              <span class="text-[12.5px] font-medium text-ink truncate flex-1" :title="t.title">{{ t.title || t.goal }}</span>
              <span class="text-[11px] shrink-0" :class="ticketStatusMeta(t.status).type === 'success' ? 'text-emerald-500' : t.status === 'failed' ? 'text-rose-400' : t.status === 'pending_acceptance' ? 'text-amber-400' : 'text-primary'">
                {{ ticketStatusMeta(t.status).label }}
              </span>
            </div>
            <div class="flex items-center gap-2 mt-1.5 text-[11px] text-ink-3">
              <span class="truncate">{{ botLabelForTicket(t) }}</span>
              <span v-if="t.session_id" class="truncate text-ink-3/80">· {{ sessionTitleById[t.session_id] || '历史会话' }}</span>
              <span v-if="['running', 'assigned'].includes(t.status)" class="ml-auto tabular-nums text-cyan-400/90 shrink-0">{{ fmtElapsed(t.updated_at) }}</span>
            </div>
            <div class="flex items-center gap-2 mt-2" @click.stop>
              <button v-if="t.status === 'pending_acceptance'" type="button" class="wb-btn-grad !py-0.5 !px-2 text-[11px]"
                      :disabled="!!quickActing" @click="quickCommand(t, 'accept')">验收</button>
              <button v-if="t.status === 'pending_acceptance'" type="button" class="text-[11px] text-ink-3 hover:text-ink px-1"
                      @click="openTicketDrawer(t.id)">详情/退回</button>
              <button v-if="t.status === 'failed' || t.status === 'stopped'" type="button" class="wb-btn-ghost !py-0.5 !px-2 text-[11px]"
                      :disabled="!!quickActing" @click="quickCommand(t, 'retry')">重新派活</button>
              <button v-if="t.status !== 'pending_acceptance'" type="button" class="text-[11px] text-primary/90 hover:text-primary ml-auto"
                      @click="openTicketDrawer(t.id)">查看详情 ›</button>
            </div>
          </div>
        </div>
      </div>

      <!-- ③ 主体区：当前会话轮次 + 实时等待态 -->
      <div class="flex-1 min-h-0 flex flex-col relative z-10">
        <!-- 空闲态：只有当前会话还没话但看板有任务时给一行说明；完全无任务时才放大徽标 -->
        <div v-if="!hasWork && !boardTickets.length" class="flex-1 flex flex-col items-center justify-center">
          <div class="w-full max-w-[640px] flex flex-col items-center">
            <div class="router-mark">
              <span class="ring-outer" /><span class="ring-dash" />
              <span class="sat sat-cyan" /><span class="sat sat-pink" />
              <span class="core"><el-icon class="text-[17px]"><Compass /></el-icon></span>
            </div>
            <h1 class="hero-title text-2xl font-semibold tracking-tight mt-4 text-center leading-[1.3]">有什么要我做的？</h1>
            <p class="text-[13.5px] text-ink-2 mt-3 text-center">
              我来拆活、找人、盯着做完；可以同时派几件不同的事，我会并行推进，做完给你结论。
            </p>
          </div>
        </div>

        <div v-else ref="scrollRef" class="flex-1 min-h-0 overflow-y-auto pr-1">
          <!-- 当前查看的会话头（多会话时明确告诉用户现在在看哪一段对话） -->
          <div v-if="activeSessionId" class="flex items-center gap-2 text-[11.5px] text-ink-3 mb-2 px-1">
            <span class="px-1.5 py-0.5 rounded bg-card border border-line/60">正在查看</span>
            <span class="text-ink-2 truncate" :title="activeGoal">{{ activeGoal }}</span>
            <span v-if="!routerSessions.some(s => s.id === activeSessionId)" class="text-ink-3">（不在最近 8 个里）</span>
          </div>

          <div v-if="hiddenCount > 0" class="text-[11.5px] text-ink-3 mb-3 flex items-center gap-2">
            <span>更早的 {{ hiddenCount }} 轮</span>
            <button type="button" class="text-primary hover:text-primary-hover transition-colors" @click="router.push('/history')">去历史记录看 ›</button>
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

          <!-- 实时等待面板（路由在跑 / 在等 Worker 时展示，替代干巴巴的「正在安排…」） -->
          <div v-if="routerBusyTurn || sessionStatus === 'awaiting_child'" class="mt-4 mb-2 rounded-card border border-primary/35 bg-primary-soft/10 overflow-hidden">
            <div class="px-3.5 py-2.5 flex items-center gap-2.5 flex-wrap">
              <span class="wb-dot wb-dot-running animate-pulse" />
              <span class="text-[13px] font-medium text-ink">{{ livePhaseTitle }}</span>
              <span class="text-[11.5px] text-ink-3 tabular-nums">已进行 {{ fmtElapsed(currentTurnStartedAt) }}</span>
              <button type="button" class="ml-auto text-[11.5px] text-primary hover:text-primary-hover" @click="openFull(0)">
                查看完整过程 ›
              </button>
            </div>

            <!-- 在跑 Worker 卡（并行展示几个 Bot 各自在干什么、跑了多久） -->
            <div v-if="currentSessionActiveTickets.length" class="px-3.5 pb-2.5 grid grid-cols-1 md:grid-cols-2 gap-2">
              <div
                v-for="t in currentSessionActiveTickets"
                :key="`live-${t.id}`"
                class="rounded-btn border border-line bg-card/80 px-3 py-2 flex items-center gap-2.5"
              >
                <span class="w-2 h-2 rounded-full bg-cyan-400 animate-ping shrink-0" />
                <div class="min-w-0 flex-1">
                  <div class="text-[12.5px] font-medium text-ink truncate">{{ t.title }}</div>
                  <div class="text-[11px] text-ink-3 mt-0.5">
                    {{ botLabelForTicket(t) }} · 状态更新于 {{ fmtElapsed(t.updated_at) }}前
                  </div>
                </div>
                <button type="button" class="text-[11.5px] text-primary shrink-0 hover:underline" @click="openTicketDrawer(t.id)">详情</button>
              </div>
            </div>

            <!-- 路由本轮正在做的动作（调工具/思考） -->
            <div v-if="!currentSessionActiveTickets.length || routerBusyTurn" class="px-3.5 pb-2.5 text-[12px] text-ink-2 flex items-start gap-2">
              <span class="text-primary shrink-0">→</span>
              <span class="whitespace-pre-wrap break-words">{{ lastRouterActivity }}</span>
            </div>
          </div>

          <!-- 已收口且没有正在跑的任务时：给一个轻量完成提示 -->
          <div v-else-if="sessionStatus === 'completed' && hasWork" class="mt-4 mb-1 flex items-center gap-2 text-[11.5px] text-emerald-500/90 px-1">
            <span>●</span>
            <span>本轮已处理完，进度如上方所示。继续发新需求会接着在这个会话里派活，或点右上角「＋ 新任务」并行开新会话。</span>
          </div>
        </div>
      </div>

      <!-- ④ 输入框（固定在底部） -->
      <div class="w-full max-w-[860px] mx-auto shrink-0 pt-2.5 pb-2 relative z-10">
        <!-- 当前会话正忙时的并行发送提示 -->
        <div v-if="sessionStatus === 'running' && activeSessionId" class="flex items-center justify-between mb-1.5 text-[11.5px] px-1">
          <span class="text-primary/90">当前会话正在处理上一轮 —— 默认另开一个新会话并行处理，两边同时跑</span>
          <label class="inline-flex items-center gap-1.5 cursor-pointer text-ink-3 select-none">
            <input v-model="appendToBusy" type="checkbox" class="accent-current" />
            <span>改为追加进当前会话</span>
          </label>
        </div>
        <div class="input-wrap">
          <div class="w-full rounded-card border border-primary bg-sunken overflow-hidden">
            <textarea
              ref="inputRef"
              v-model="text"
              :rows="hasWork ? 2 : 3"
              placeholder="说你要做什么…（想同时做几件事，可以分几条连续发，会并行推进）"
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

    <!-- 工单详情抽屉：看板点卡片就地看详情/验收/留言，不跳走 -->
    <el-drawer v-model="drawerOpen" size="640px" :with-header="false" class="router-ticket-drawer">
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
.wb-stage-wide {
  max-width: 1220px;
}
.router-mark {
  position: relative;
  width: 108px;
  height: 108px;
  display: flex;
  align-items: center;
  justify-content: center;
}
.ring-outer {
  position: absolute;
  inset: 0;
  border-radius: 50%;
  border: 1px solid color-mix(in srgb, var(--bma-primary) 30%, transparent);
}
.ring-dash {
  position: absolute;
  width: 88px;
  height: 88px;
  border-radius: 50%;
  background: var(--bma-grad-edge);
  -webkit-mask-image:
    radial-gradient(circle at 50% 50%, transparent 43px, #000 43.5px, #000 44px, transparent 44.5px),
    repeating-conic-gradient(from 0deg, #000 0deg 1.4deg, transparent 1.4deg 5deg);
  -webkit-mask-composite: source-in;
  mask-image:
    radial-gradient(circle at 50% 50%, transparent 43px, #000 43.5px, #000 44px, transparent 44.5px),
    repeating-conic-gradient(from 0deg, #000 0deg 1.4deg, transparent 1.4deg 5deg);
  mask-composite: intersect;
  opacity: 0.6;
}
.sat { position: absolute; border-radius: 50%; }
.sat-cyan { width: 6px; height: 6px; right: 27px; background: var(--bma-primary); box-shadow: 0 0 0 4px color-mix(in srgb, var(--bma-primary) 22%, transparent); }
.sat-pink { width: 5px; height: 5px; left: 27px; background: #FF4D9D; }
.core {
  position: relative;
  width: 64px;
  height: 64px;
  border-radius: 50%;
  background: var(--bma-primary-soft);
  color: var(--bma-primary);
  display: flex;
  align-items: center;
  justify-content: center;
}
.hero-title {
  background: var(--bma-grad-hero);
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
}
.input-wrap {
  position: relative;
  border-radius: calc(var(--bma-radius) + 5px);
  box-shadow: 0 0 0 4px var(--bma-input-halo, rgba(34, 227, 255, .06)), 0 0 24px 6px var(--bma-glow-1);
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
