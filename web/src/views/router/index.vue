<script setup lang="ts">
// 路由入口页（设计图 A 屏，S4 落点，2026-12-06）。
//
// **这是用户唯一的入口**：说需求 → 路由拆活/找人 → 回一句话结论。
//
// 页面有两种形态（2026-12-06 用户定调）：
//
//   ① 空闲态 —— 只有路由徽标 + 输入框（设计稿 A 屏原样）。
//      「不显示历史」：历史是账本，去 /history 按天翻，不摆在入口上。
//
//   ② 工作态 —— 一旦发过话，就在下面显示**最近 N 轮**（N 可在设置页配，跨天不重置）。
//      每轮 = 我说的那句 + 路由的回执。回传完成后页面不动、不清空；
//      再发一条新命令时，旧轮次被挤出视图（数据一条不删，历史页照样能翻到）。
//
// 为什么不是"实时全量对话"：那是 /session 的职责（含思考链/工具调用/监控）。
// 路由页只留两端——路由是工作台，不是日志。
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { createSession, streamSession, sendMessage, getSession, listSessions } from '@/api/session'
import { listSessionEvents, type StoredSessionEvent } from '@/api/history'
import { getTicket } from '@/api/tickets'
import type { Session, SessionEvent } from '@/types'
import { useRouterTurns } from '@/composables/useRouterTurns'
import RouterTurn from './RouterTurn.vue'

const router = useRouter()
const route = useRoute()
const { recentTurns } = useRouterTurns()

const text = ref('')
const submitting = ref(false)
const inputRef = ref<HTMLTextAreaElement | null>(null)

/** 底账事件 → 前端 SessionEvent。两者字段基本同名，只补 detail 的 JSON 解析：
 *  底账存的是 detail_json 字符串，而 reportFromEvent 等解析器读的是对象。 */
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
  } as SessionEvent
}

/** 记住工作台绑定的会话：刷新/切页回来要能接着看，不能一切就没了。
 *  会话本身在库里（路由页不删任何数据），这里只存"我看的是哪一个"。 */
const ACTIVE_KEY = 'bma:router-active-session'

/** 当前会话（= 工作台绑定的那个会话，跨天沿用；只有用户显式开新会话才清）。 */
const activeSessionId = ref('')
const activeGoal = ref('')
const events = ref<SessionEvent[]>([])
const sessionStatus = ref('')
const liveStreaming = ref('')
/** 会话是否因进程重启而中断（提问通道已失效，答案提交不回去）。 */
const sessionInterrupted = ref(false)

let closeStream: (() => void) | null = null

/**
 * 状态兜底轮询（2026-12-07）。
 *
 * 事故：任务被 loop guard 强退成 error，但 SSE 那条连接已经关了、也没带回
 * finalStatus，前端 sessionStatus 一直停在 running → 页面永远显示「正在安排…」，
 * 十几分钟不动，用户以为卡死。
 *
 * 这里在「本地认为还在跑」时每 5 秒核一次真实状态。拿到终态就更新并停表。
 * 不是替代 SSE：SSE 正常时它只是冗余确认（一次轻量 GET）。
 */
let statusTimer: ReturnType<typeof setInterval> | null = null
function startStatusPoll(sessionId: string) {
  stopStatusPoll()
  statusTimer = setInterval(async () => {
    if (!running.value || !sessionId) { stopStatusPoll(); return }
    try {
      const sess = await getSession(sessionId)
      const st = sess.status || ''
      if (st && st !== sessionStatus.value) {
        sessionStatus.value = st
        // 终态：顺带把事件补齐（失败退出的事件只在底账里，内存可能不全）
        if (!running.value) {
          stopStatusPoll()
          try {
            const bak = await listSessionEvents(sessionId)
            if (bak.events.length > events.value.length) {
              events.value = bak.events.map(toSessionEvent)
            }
          } catch { /* 底账不可达就保持现有事件 */ }
          // 终态后工单状态往往是 pending_acceptance / failed，那正是报告卡与
          // 验收按钮首次出现的时刻——必须重拉一次，否则状态行还停在「执行中」。
          void refreshTicketStatuses()
        }
      }
    } catch { /* 查询失败：下个周期再试 */ }
  }, 5000)
}
function stopStatusPoll() {
  if (statusTimer) { clearInterval(statusTimer); statusTimer = null }
}

/**
 * 本轮工单的**最新**状态（设计稿 B/C 屏那条状态行要它）。
 *
 * 为什么不能只靠事件流里的 ticket_status：
 *   事件里每条迁移都在（open→ready→assigned→running→pending_acceptance），
 *   取最后一条看似够了。但有两个缺口：
 *     ① /accept 往往发生在**下一轮**（用户看完报告再点），那一轮的会话已经结算，
 *        状态迁移事件不一定再推给这个会话；
 *     ② Worker 跑的过程中事件可能成批落下，最后一次到的是 running，
 *        而工单实际已经 pending_acceptance 了。
 *
 * 所以：事件流先给一个初始值，再按 ticket_id 拉一次真实状态盖上去；
 * 只在“事件里出现过工单”时才拉，不盲目扫全库。
 */
const ticketStatusMap = ref<Record<string, string>>({})

/** 本会话事件里出现过的 ticket_id（去重）。 */
const turnTicketIds = computed(() => {
  const ids = new Set<string>()
  for (const ev of events.value) {
    if ((ev.kind || '') !== 'ticket_status' || !ev.detail_json) continue
    // detail_json 在 SessionEvent 上是字符串（底账原样），在 toSessionEvent
    // 里已经解析成 detail 对象——两处都试，优先级给已解析的那个。
    let d: any = (ev as unknown as { detail?: unknown }).detail
    if (!d) {
      try {
        d = typeof ev.detail_json === 'string' ? JSON.parse(ev.detail_json) : ev.detail_json
      } catch {
        continue
      }
    }
    const id = String(d?.ticket_id || '')
    if (id) ids.add(id)
  }
  return [...ids]
})

/** 拉一次真实状态（并行），结果合并进 ticketStatusMap。失败不影响展示。 */
async function refreshTicketStatuses() {
  const ids = turnTicketIds.value
  if (!ids.length) return
  const results = await Promise.allSettled(ids.map((id) => getTicket(id)))
  const next = { ...ticketStatusMap.value }
  results.forEach((r, i) => {
    if (r.status === 'fulfilled' && r.value?.ticket?.status) {
      next[ids[i]] = String(r.value.ticket.status)
    }
  })
  ticketStatusMap.value = next
}

/** 事件驱动刷新工单状态的防抖器。
 *
 *  一次执行会连发 5 条 ticket_status（backlog→ready→assigned→running→
 *  pending_acceptance），逐条拉接口就是 5 次请求。合并成 600ms 一次。
 *  为什么还要事件驱动（不能只靠终态拉）：Router 跑的时候会话一直是 running，
 *  迟迟不到终态，状态行就会一停在「进行中」。 */
let ticketRefreshTimer: ReturnType<typeof setTimeout> | null = null
function scheduleTicketRefresh() {
  if (ticketRefreshTimer) clearTimeout(ticketRefreshTimer)
  ticketRefreshTimer = setTimeout(() => {
    ticketRefreshTimer = null
    void refreshTicketStatuses()
  }, 600)
}

/** 按 type=user_message 切分轮次（与对话页 groupEventsToTurns 同一口径：
 *  一条用户消息开启一轮，直到下一条用户消息）。 */
interface RawTurn {
  /** 该轮在 events 数组里的起始下标（后端 Event 无 seq 字段，用下标当稳定键）。 */
  startIndex: number
  events: SessionEvent[]
}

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

/** 最近 N 轮（N=0 表示不限）。跨天不重置——这是同一个会话的最后 N 轮。 */
const visibleTurns = computed(() => {
  const n = recentTurns.value
  if (n <= 0) return allTurns.value
  return allTurns.value.slice(-n)
})

/** 被挡在视图外的轮次数（提示"更早的 N 轮去历史页看"）。 */
const hiddenCount = computed(() => Math.max(0, allTurns.value.length - visibleTurns.value.length))

const hasWork = computed(() => allTurns.value.length > 0)
const running = computed(() => sessionStatus.value === 'running' || sessionStatus.value === 'awaiting_clarify' || sessionStatus.value === 'awaiting_child')
const canSubmit = computed(() => text.value.trim() !== '' && !submitting.value)

/** 接上某个会话的事件流（工作态用；空闲态不需要）。 */
function attachStream(sessionId: string) {
  closeStream?.()
  startStatusPoll(sessionId)
  closeStream = streamSession(
    sessionId,
    (ev: SessionEvent) => {
      if ((ev as unknown as Session)?.events) {
        // 快照：整包替换（恢复历史会话时的事件全量）
        const snap = ev as unknown as Session
        events.value = snap.events || []
        sessionStatus.value = snap.status || ''
        if (snap.goal) activeGoal.value = snap.goal
        return
      }
      events.value = mergeEvent(events.value, ev)
      if (ev.type === 'agent_done') sessionStatus.value = 'completed'
      // 工单状态是另一张表，事件里只有“迁移历史”，最新值要单独拉一次。
      // 不拉的话会出现这种不一致：Worker 已经干完（卡片/回执都出来了），
      // 状态行还写着「进行中」（2026-12-07 实测）。
      const k = ev.kind || ev.type || ''
      if (k === 'ticket_status' || k === 'ticket_result') scheduleTicketRefresh()
    },
    (finalStatus) => { if (finalStatus) sessionStatus.value = finalStatus },
    () => { /* 断线由 streamSession 内部重连；这里不做处理 */ },
    (d) => { liveStreaming.value = d.streaming_text || '' },
  )
}

/** 事件指纹：后端 Event 没有 seq，用 (type|timestamp|message) 三元组做幂等键。
 *  SSE 断线重连会重放同一批事件，不去重会让同一句话出现两次。 */
function eventKey(ev: SessionEvent): string {
  return `${ev.type}|${ev.timestamp}|${ev.message}`
}

/** 事件合并：按指纹幂等（命中则原位替换，不追加）。 */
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

/** 发送：首次 → 建会话；已有会话 → 追加一条消息（同一会话内的下一轮）。 */
async function submit() {
  const goal = text.value.trim()
  if (!goal || submitting.value) return
  submitting.value = true
  try {
    if (!activeSessionId.value) {
      // 首次：建路由会话。建完**不跳转**——用户要求"回传完成后页面保持不动"。
      const sess = await createSession(
        goal, undefined, undefined, undefined, undefined, undefined, undefined, undefined,
        undefined, undefined, 'router_home',
      )
      activeSessionId.value = sess.id
      activeGoal.value = goal
      events.value = sess.events || []
      sessionStatus.value = sess.status || 'running'
      try { localStorage.setItem(ACTIVE_KEY, sess.id) } catch { /* 隐私模式 */ }
      attachStream(sess.id)
    } else {
      // 后续：往同一会话追加消息 = 又一次派活（不是"换个话题重开"）
      await sendMessage(activeSessionId.value, goal)
      sessionStatus.value = 'running'
      // 兜底再写一遍：以前只在 createSession 分支写，于是「后端重启前建的会话」
      // 刷新后找不到记忆点，页面退回空闲态——用户看到的就是“发出任务了但没展示”。
      try { localStorage.setItem(ACTIVE_KEY, activeSessionId.value) } catch { /* 隐私模式 */ }
    }
    text.value = ''
    await nextTick()
    // 视图保持不动；滚动由模板里的 ref 处理
    scrollToBottom()
  } catch (e) {
    // 失败保留草稿：用户不该因为一次网络抖动重打一遍。
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    submitting.value = false
  }
}

/** 显式开新会话：把工作台清空（旧会话仍在历史里，不删）。 */
function startNew() {
  closeStream?.()
  closeStream = null
  activeSessionId.value = ''
  activeGoal.value = ''
  events.value = []
  sessionStatus.value = ''
  liveStreaming.value = ''
  try { localStorage.removeItem(ACTIVE_KEY) } catch { /* 隐私模式忽略 */ }
  void nextTick(() => inputRef.value?.focus())
}

/** 用户回答完提问：会话回到运行态，把状态推开让输入框与进度行正确显示。 */
function onClarifySent() {
  sessionStatus.value = 'running'
}

/** 点「完整对话与监控」：去会话页（带 monitor 视图 + 锚点 seq）。 */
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

/** Enter 发送，Shift+Enter 换行（与对话栏一致，避免两处手感不同）。 */
function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    void submit()
  }
}

/** 从一堆会话里挑最该被看见的那个：running > awaiting_child > awaiting_clarify。
 *  正在干活的最该被看见；只是"可能在等答"的排后面。
 *
 *  fallbackError=true 时（全部会话都已收口/失败、找不到活跃的）：
 *  改为挑最近的 error 会话。理由：用户上一轮就是跑失败了，刷新回来
 *  直接给一个空白页像“我的东西没了”；接上那个失败会话、把失败原因
 *  和过程展示出来，他才知道发生了什么、该怎么重来。 */
function pickFreshest(list: { id: string; kind?: string; status?: string }[], fallbackError = false): string {
  const rank: Record<string, number> = { running: 0, awaiting_child: 1, awaiting_clarify: 2 }
  const cand = list
    .filter((s) => (s.kind || '') === 'router_home' && rank[s.status || ''] !== undefined)
    .sort((a, b) => (rank[a.status || ''] ?? 9) - (rank[b.status || ''] ?? 9))[0]
  if (cand) return cand.id
  if (!fallbackError) return ''
  return list.find((s) => (s.kind || '') === 'router_home' && s.status === 'error')?.id || ''
}

/** 接上一个会话：拉全量 + 底账兜底 + 挂事件流。返回是否成功。 */
async function restoreSession(sessionId: string): Promise<boolean> {
  try {
    const sess = await getSession(sessionId)
    const st = sess.status || ''
    // 恢复范围（2026-12-07 修）：
    //   ① running / awaiting_clarify / awaiting_child —— 活着的工作台，当然恢复；
    //   ② error —— 进程重启会把在等的会话标成 error（文案“因服务重启中断，
    //      可发送消息继续”）。这类也必须恢复，否则用户的场景就是：问了一句、
    //      路由反问了他、他刷新/重启一下，发现整段对话凭空消失。
    //   ③ completed —— **也要恢复**（2026-12-07 改）。原先这里把 completed 排除了，
    //      理由是“轮次已收口，回空闲态开新工作台”。但设计稿 C 屏的完成轮里有
    //      **报告卡 + 验收通过/退回返工**——用户刚拿到报告、还没来得及点验收，
    //      一刷新就整段消失，那张待验收的工单就再也进不了验收流程了。
    //      所以 ACTIVE_KEY 的语义改成“我正在看的那个工作台”，与它是否收口无关；
    //      要开新工作台请显式点「＋ 新会话」。
    const recoverable = st === 'running' || st === 'awaiting_clarify' || st === 'awaiting_child' || st === 'error' || st === 'completed'
    if (!recoverable) return false

    try { localStorage.setItem(ACTIVE_KEY, sess.id) } catch { /* 隐私模式 */ }
    activeSessionId.value = sess.id
    activeGoal.value = sess.goal || ''
    let restored = sess.events || []
    // 重启后内存会话只重建了 3 条（启动/用户消息/运行中断），完整轨迹在底账里。
    // 内存事件比底账少时以后者为准，否则用户会以为"刚才那条不见了"。
    try {
      const bak = await listSessionEvents(sess.id)
      if (bak.events.length > restored.length) {
        restored = bak.events.map(toSessionEvent)
      }
    } catch { /* 底账不可达就用内存的，不禁用工作台 */ }
    events.value = restored
    sessionStatus.value = st
    // 因重启中断的会话：内存里的提问通道已失效，答案提交不回去。
    // 关掉可编辑态，改成一句可操作提示——不能给一个按了没反应的输入框。
    sessionInterrupted.value = st === 'error'
    attachStream(sess.id)
    // 工单状态是另一张表（事件里只有迁移历史），单独拉一次真实值：
    // 设计稿 B/C 屏那条状态行与「验收通过/退回返工」按钮都靠它。
    void refreshTicketStatuses()
    return true
  } catch {
    return false
  }
}

onMounted(async () => {
  await nextTick()
  inputRef.value?.focus()

  // 首页「新建会话」带 ?new=1 进来：显式清空当前工作台，回到空白输入态。
  // 只认一次（replace 掉 query），否则刷新页面会再次清掉刚恢复的会话。
  if (String(route.query.new || '') === '1') {
    startNew()
    void router.replace({ path: '/router' })
    return
  }

  let saved = ''
  try { saved = localStorage.getItem(ACTIVE_KEY) || '' } catch { /* 隐私模式 */ }

  // 先试记忆点。但它可能已经过时（悬着很久的旧 error 会话），
  // 所以 error 态要让位给真正在跑的新会话——否则用户新建任务发出去，
  // 页面却把一周前的 test 会话搬出来，看起来像"发了没反应"。
  if (saved) {
    try {
      const sess = await getSession(saved)
      const st = sess.status || ''
      if (st === 'error') {
        const list = await listSessions(20).catch(() => [])
        const fresher = pickFreshest(list)
        if (fresher && fresher !== saved) {
          if (await restoreSession(fresher)) return
        }
      }
    } catch { /* 记忆点查不到：走下面的兜底 */ }
    if (await restoreSession(saved)) return
  }

  // 没有记忆点 / 记忆点失效（换浏览器、清缓存、会话是重启前建的）时兜底查：
  // 找一个最近仍在跑的 router_home 会话接上。不这么做的话，用户"发了任务
  // 但页面什么都没"就无解了——他得自己去历史页翻。
  try {
    const freshest = pickFreshest(await listSessions(20), true)
    if (freshest) await restoreSession(freshest)
  } catch { /* 列表不可达：保持空闲态 */ }
})

onUnmounted(() => {
  closeStream?.()
  stopStatusPoll()
  if (ticketRefreshTimer) { clearTimeout(ticketRefreshTimer); ticketRefreshTimer = null }
})
</script>

<template>
  <div class="h-full overflow-y-auto flex flex-col items-center px-6 py-3">
    <div class="wb-stage wb-stage-a w-full flex-1 max-h-[876px] min-h-0 flex flex-col px-6">
      <span class="wb-stage-top" />
      <span class="wb-stage-grid" />
      <span class="wb-stage-corner wb-stage-corner-tl" />
      <span class="wb-stage-corner wb-stage-corner-tr" />
      <span class="wb-stage-corner wb-stage-corner-bl" />
      <span class="wb-stage-corner wb-stage-corner-br" />
      <span class="wb-stage-rail-right" />

      <!-- ① 空闲态：路由徽标 + 标题（设计稿 A 屏） -->
      <div v-if="!hasWork" class="flex-1 flex flex-col items-center justify-center">
        <div class="w-full max-w-[720px] flex flex-col items-center">
          <div class="router-mark">
            <span class="ring-outer" />
            <span class="ring-dash" />
            <span class="sat sat-cyan" />
            <span class="sat sat-pink" />
            <span class="core">
              <el-icon class="text-[17px]"><Compass /></el-icon>
            </span>
          </div>
          <div class="text-sm font-semibold text-ink mt-3">路由</div>
          <h1 class="hero-title text-2xl font-semibold tracking-tight mt-4 text-center leading-[1.3]">
            有什么要我做的？
          </h1>
          <p class="text-[13.5px] text-ink-2 mt-3 text-center">
            我来拆活、找人、盯着做完；做完给你一句话结论，细节去找对应的 Worker 看。
          </p>
        </div>
      </div>

      <!-- ② 工作态：最近 N 轮 -->
      <div v-else class="flex-1 min-h-0 flex flex-col">
        <!-- 顶行：当前在办的事 + 新会话 -->
        <div class="shrink-0 flex items-center gap-2 py-2.5">
          <span class="text-[11.5px] text-ink-3">当前</span>
          <span class="text-[12.5px] text-ink-2 truncate flex-1" :title="activeGoal">{{ activeGoal }}</span>
          <button type="button"
                  class="text-[11.5px] text-ink-3 hover:text-primary shrink-0 transition-colors"
                  @click="startNew">
            ＋ 新会话
          </button>
        </div>

        <div ref="scrollRef" class="flex-1 min-h-0 overflow-y-auto pr-1">
          <!-- 更早的轮次被折叠：告知去处而不是静默截断 -->
          <div v-if="hiddenCount > 0" class="text-[11.5px] text-ink-3 mb-3 flex items-center gap-2">
            <span>更早的 {{ hiddenCount }} 轮</span>
            <button type="button" class="text-primary hover:text-primary-hover transition-colors"
                    @click="router.push('/history')">
              去历史记录看 ›
            </button>
          </div>

          <RouterTurn v-for="t in visibleTurns" :key="t.startIndex" :turn="t.events" :start-index="t.startIndex" :session-id="activeSessionId"
                      :interrupted="sessionInterrupted"
                      :session-status="sessionStatus"
                      :ticket-status-map="ticketStatusMap"
                      @open-session="openFull" @clarify-sent="onClarifySent" />

          <!-- 流式中的临时行（回执还没落库时让用户看见在动） -->
          <div v-if="running && liveStreaming" class="mt-3 pl-9 text-[13px] text-ink-2 whitespace-pre-wrap">
            {{ liveStreaming }}
          </div>
        </div>
      </div>

      <!-- 输入框（两种形态共用，固定在舞台底部） -->
      <div class="w-full max-w-[720px] mx-auto shrink-0 pb-3"
           :class="hasWork ? 'pt-3' : 'mt-8'">
        <div class="input-wrap">
          <div class="w-full rounded-card border border-primary bg-sunken overflow-hidden">
            <textarea
              ref="inputRef"
              v-model="text"
              :rows="hasWork ? 2 : 4"
              placeholder="说你要做什么…"
              class="w-full px-3.5 pt-3.5 pb-2 text-[13.5px] leading-[1.65] text-ink bg-transparent resize-none outline-none placeholder:text-ink-3"
              :disabled="submitting"
              @keydown="onKeydown"
            />
            <div class="flex items-center justify-end px-2.5 pb-2.5">
              <button type="button" class="wb-btn-grad" :disabled="!canSubmit" @click="submit">
                <el-icon class="text-xs"><Promotion /></el-icon>
                {{ submitting ? '正在安排…' : '发送' }}
              </button>
            </div>
          </div>
        </div>
        <div v-if="!hasWork" class="text-[11.5px] text-ink-3 mt-3 text-center">
          不需要先建群或选项目 —— 没有现成的 Worker 我会自己建一个
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* 路由徽标：整体 108px 见方（外环 r54 → 直径 108），各层用 absolute 居中叠放 */
.router-mark {
  position: relative;
  width: 108px;
  height: 108px;
  display: flex;
  align-items: center;
  justify-content: center;
}
/* 外环：r54 → 108px，1px 强调色 0.3 透明 */
.ring-outer {
  position: absolute;
  inset: 0;
  border-radius: 50%;
  border: 1px solid color-mix(in srgb, var(--bma-primary) 30%, transparent);
}
/* 虚线环：r44 → 88px，渐变描边 dash 3/6。
   border-image 不能做圆角虚线渐变，用 mask 画：padding 1px + 渐变 + mask-composite，
   再用 repeating-conic-gradient 做 dash（conic 才能沿圆周均分）。 */
/* 虚线环 r44：设计稿是 stroke-dasharray="3 6" 的 1px 渐变环。
   两层 mask 求交要小心——Chrome 的 mask-composite 只在同层多个 mask
   时生效，且默认 composite 是 add 不是 intersect。这里改成：
   ① 用 border 画 1px 圆环并给它渐变（border-image 不支持圆角）；
   ② 干脆退役 mask 方案，用 SVG 语义等价的 conic 破折 + 环形裁剪，
      简化为「圆环 + 遮罩条」两层，只用一个 mask 保证跨浏览器一致。 */
.ring-dash {
  position: absolute;
  width: 88px;
  height: 88px;
  border-radius: 50%;
  background: var(--bma-grad-edge);
  /* 单个 mask = 环形（照旧），dash 用 repeating-conic 叠加在 mask 的渐变里
     ——两层 mask 求交不可靠，改成 mask 里同时表达"环"和"虚线"：
     环靠 radial 的透明区，虚线靠 conic 的重复透明度。 */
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
/* 卫星点：右青（r3 + 外圈光晕）、左粉（r2.5） */
.sat {
  position: absolute;
  border-radius: 50%;
}
.sat-cyan {
  width: 6px;
  height: 6px;
  right: 27px;
  background: var(--bma-primary);
  box-shadow: 0 0 0 4px color-mix(in srgb, var(--bma-primary) 22%, transparent);
}
.sat-cyan::after {
  content: '';
  position: absolute;
  inset: -4px;
  border-radius: 50%;
  background: color-mix(in srgb, var(--bma-primary) 22%, transparent);
}
.sat-pink {
  width: 5px;
  height: 5px;
  left: 27px;
  background: #FF4D9D;
}
/* 内核：r32 → 64px，淡紫底 + 渐变描边 */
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
  box-shadow: 0 0 0 2.5px color-mix(in srgb, var(--bma-primary) 14%, transparent);
}
.core::before {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: 50%;
  padding: 1px;
  background: var(--bma-grad-edge);
  -webkit-mask:
    linear-gradient(#000 0 0) content-box,
    linear-gradient(#000 0 0);
  -webkit-mask-composite: xor;
  mask-composite: exclude;
  opacity: 0.75;
}

/* 标题渐变字（设计稿 gHero）：背景裁字。深浅色都走 primary → 邻近色的渐变 */
.hero-title {
  background: var(--bma-grad-hero);
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
}

/* A 屏舞台比对话舞台宽一档（设计稿 752 vs 728），且不受 chat-max 约束 */
.wb-stage-a {
  max-width: 752px;
}

/* 输入框三层（设计稿 dark x=491/496/494 三个叠的 rect）：
   ③ 最外 rx13 光晕：主色 .08（dark）/.04（light），向外扩 5px
   ② 中间 1.5px 渐变环（gEdge .75），inset -2px
   ① 本体 rx8，内层 1px 主色描边（.95）在模板的 border 上 */
.input-wrap {
  position: relative;
  border-radius: calc(var(--bma-radius) + 5px);
  box-shadow:
    0 0 0 5px var(--bma-input-halo, rgba(34, 227, 255, .08)),
    0 0 24px 6px var(--bma-glow-1);
}
html.light .input-wrap {
  --bma-input-halo: rgba(109, 77, 255, .04);
}
.input-wrap::before {
  content: "";
  position: absolute;
  inset: -2px;
  border-radius: calc(var(--bma-radius) + 2px);
  padding: 1.5px;
  background: var(--bma-grad-edge);
  -webkit-mask:
    linear-gradient(#000 0 0) content-box,
    linear-gradient(#000 0 0);
  -webkit-mask-composite: xor;
  mask-composite: exclude;
  opacity: 0.75;
  pointer-events: none;
}
</style>
