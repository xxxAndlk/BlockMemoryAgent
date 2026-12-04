<script setup lang="ts">
// GroupChatPane.vue 群聊窗口（微信群式）：消息流 + 输入框。
//
// 与会话页（/session）的区别：这里是"群聊视角"——
//   - 用户气泡靠右，总管 / Bot 发言靠左带头像与名字；只有**推理**折叠成「思考」，发言一律按正文展示；
//   - 工单工具调用直接渲染成工单卡（状态来自 REST 轮询，按 ticket_id 对上）；
//   - 其他工具调用折叠进「过程」，默认不展开；子 Agent 派发显示为一行系统提示。
// 事件分类复用会话页的 turns.ts，口径一致（三档：推理 / 发言 / 调试）。
import { computed, nextTick, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { Session, SessionEvent, ClarifyPending } from '@/types'
import { createSession, getSession, sendMessage, stopSession } from '@/api/session'
import type { SessionSummary } from '@/types'
import { autoNameGroup, type BotGroup } from '@/api/groups'
import type { BotSpec } from '@/api/bots'
import type { TicketRow } from '@/api/tickets'
import { useSessionStream } from '@/composables/useSessionStream'
import { useChatScroll } from '@/composables/useChatScroll'
import { groupEventsToTurns, settleTurnsBySessionStatus, toolHeadline, type Turn, type ToolCallGroup } from '@/views/session/chat/utils/turns'
import { submitClarify } from '@/views/session/chat/utils/clarifySubmit'
import { renderMd } from '@/utils/markdown'
import { ticketStatusMeta } from '@/utils/ticket'

import BotAvatar from '@/components/BotAvatar.vue'

const props = defineProps<{
  group: BotGroup
  bots: BotSpec[]
  tickets: TicketRow[]
  /** 本群已有的群会话（kind=superagent_home），没有则 null：首次发言时新建 */
  sessionSummary: SessionSummary | null
}>()
const emit = defineEmits<{
  'session-created': [s: Session]
  /** 一个回合收口（终态或挂起）：父级据此刷新工单与会话列表 */
  settled: []
  'open-session': []
  'open-ticket': [id: string]
  /** 群名按第一条消息自动生成并已落库：父级刷新列表与标题 */
  'group-renamed': [name: string]
  /** 收到工单状态类事件（ticket_status / ticket_result / ticket_notice）：
   *  父级立即重拉工单，不必等 6 秒轮询（事件档是即时刷新的来源，轮询只是兜底）。 */
  'tickets-changed': []
}>()

const session = ref<Session | null>(null)
const events = ref<SessionEvent[]>([])
const liveStreaming = ref('')
const liveThinking = ref('')
const clarify = ref<ClarifyPending | null>(null)
const clarifyAck = ref(false)
const loadingSession = ref(false)
const sending = ref(false)
const draft = ref('')
const textareaRef = ref<HTMLTextAreaElement | null>(null)

const stream = useSessionStream()
const containerRef = ref<HTMLElement | null>(null)
const contentRef = ref<HTMLElement | null>(null)
const { onScroll, followContent, scrollToBottom } = useChatScroll(containerRef, contentRef)

// ---- 会话装载与 SSE ----
async function openSession(id: string) {
  loadingSession.value = true
  try {
    const s = await getSession(id)
    session.value = s
    events.value = [...(s.events || [])]
    startStream(s)
  } catch (e) {
    ElMessage.error('群会话加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loadingSession.value = false
  }
}

function startStream(s: Session) {
  stream.startStream(s.id, {
    onSnapshot(snap) {
      session.value = snap
      events.value = [...(snap.events || [])]
      liveStreaming.value = snap.streaming_text || ''
      liveThinking.value = snap.thinking_text || ''
      clarifyAck.value = false
      if (snap.status !== 'awaiting_clarify') clarify.value = null
    },
    onLive(d) {
      liveStreaming.value = d.streaming_text || ''
      liveThinking.value = d.thinking_text || ''
    },
    onEvent(ev) {
      if ((ev as any).type === 'session_status') {
        const st = (ev as any).status as Session['status']
        if (session.value) session.value = { ...session.value, status: st }
        if (st !== 'awaiting_clarify') clarify.value = null
        if (st === 'running' || st === 'awaiting_clarify') sending.value = false
        return
      }
      if ((ev as any).type === 'awaiting_clarify') {
        const qid = (ev as any).question_id || ''
        const qs = ((ev as any).questions || []) as ClarifyPending['questions']
        if (!qid && !(ev as any).question && !(qs || []).length) {
          clarify.value = null
          return
        }
        clarify.value = {
          options: (ev as any).options || [],
          multiSelect: !!(ev as any).multi_select,
          questionId: qid,
          detail: (ev as any).detail || '',
          questions: qs && qs.length > 1 ? qs : undefined,
          timeoutSec: typeof (ev as any).timeout_sec === 'number' ? (ev as any).timeout_sec : undefined,
        }
        clarifyAck.value = false
        if (session.value) session.value = { ...session.value, status: 'awaiting_clarify' }
        return
      }
      // 工单状态类事件：立刻通知父级重拉（后端每次迁移/建单都会发一条）。
      if (['ticket_status', 'ticket_result', 'ticket_notice'].includes(String((ev as any).kind || ''))) {
        emit('tickets-changed')
      }
      if ((ev as any).type === 'tool_call' || (ev as any).type === 'user_message' || (ev as any).kind === 'assistant_text') {
        liveStreaming.value = ''
        liveThinking.value = ''
      }
      events.value.push(ev)
    },
    onDone(finalStatus?: string) {
      liveStreaming.value = ''
      liveThinking.value = ''
      clarifyAck.value = false
      sending.value = false
      if (session.value) session.value = { ...session.value, status: (finalStatus as Session['status']) || 'completed' }
      emit('settled')
      getSession(s.id).then((fresh) => {
        if (session.value?.id !== s.id) return
        session.value = fresh
        events.value = [...(fresh.events || [])]
      }).catch(() => { /* 对账失败不打扰 */ })
    },
  })
}

watch(
  () => props.sessionSummary?.id,
  (id) => {
    stream.close()
    if (id) openSession(id)
    else {
      session.value = null
      events.value = []
    }
  },
  { immediate: true },
)

// ---- 回合与展示 ----
const turns = computed<Turn[]>(() =>
  settleTurnsBySessionStatus(groupEventsToTurns(events.value), session.value?.status),
)
const running = computed(() => session.value?.status === 'running' || session.value?.status === 'awaiting_child')
const routerBot = computed(() => props.bots.find((b) => b.id === props.group.router_bot_id) || null)

function speakerOf(agent?: string): { name: string; avatar?: string; color?: string } {
  const a = (agent || '').trim()
  // 顶层 Agent 的事件带的是角色名（MetaAgent / DomainAgent / bot_router），在群里都显示成总管
  if (!a || /^(meta|Meta|MetaAgent|DomainAgent|bot_router)$/i.test(a) || a === session.value?.id) {
    return { name: routerBot.value?.name || '总管', avatar: routerBot.value?.avatar }
  }
  const b = props.bots.find((x) => x.id === a || x.name === a)
  if (b) return { name: b.name, avatar: b.avatar }
  return { name: a }
}

/** 总管/子 Agent 的发言可能带【展示名】前缀，气泡上方已经显示了名字，这里剥掉。 */
function speechText(ev: SessionEvent): string {
  return (ev.message || '').replace(/^【[^】]{1,24}】\s*/, '')
}

const TICKET_TOOLS = new Set(['create_ticket', 'assign_ticket', 'update_ticket', 'reroll_ticket', 'split_ticket', 'get_ticket', 'forward_ticket', 'answer_ticket'])
const DISPATCH_TOOLS = new Set(['call_sub_agent', 'call_sub_agents', 'map_sub_agents'])

function parseJSON(s?: string): Record<string, unknown> {
  if (!s) return {}
  try { return JSON.parse(s) } catch { return {} }
}

interface TicketCard { id: string; title: string; status: string; botId: string; live: boolean }
/** 从工单工具调用的参数/结果里拼出一张卡；结果里带 ticket_id 时状态按 REST 列表实时对上。 */
function ticketCardOf(g: ToolCallGroup): TicketCard | null {
  const args = parseJSON(g.call?.tool_args || g.call?.detail_json)
  const out = parseJSON(g.result?.tool_output)
  const id = String(out.ticket_id || args.ticket_id || '')
  const live = props.tickets.find((t) => t.id === id) || (id ? undefined : props.tickets.find((t) => t.title === String(args.title || '')))
  const title = String(args.title || live?.title || out.title || '工单')
  const status = String(out.status || live?.status || (g.tool === 'create_ticket' ? 'open' : g.tool === 'assign_ticket' ? 'assigned' : ''))
  return { id: id || live?.id || '', title, status, botId: String(args.bot_id || live?.bot_id || out.bot_id || ''), live: !!live }
}

function botName(id: string): string {
  if (!id) return '未指派'
  return props.bots.find((b) => b.id === id)?.name || id
}

/** 非工单、非派发的工具步骤：折叠进「过程」。 */
function processTools(turn: Turn): ToolCallGroup[] {
  return turn.toolCalls.filter((g) => !TICKET_TOOLS.has(g.tool) && !DISPATCH_TOOLS.has(g.tool))
}
function dispatches(turn: Turn): { name: string; task: string }[] {
  return turn.subAgents.map((s) => ({ name: s.name, task: s.task }))
}

// 澄清选项交互：点选项=选中，「发送答复」提交；也可直接打字。
const selected = ref<string[]>([])
const clarifyText = ref('')
const clarifyAnswers = ref<string[]>([])
const clarifySending = ref(false)
watch(clarify, () => { selected.value = []; clarifyText.value = ''; clarifyAnswers.value = [] })

function toggleOption(id: string) {
  if (!clarify.value) return
  if (clarify.value.multiSelect) {
    const i = selected.value.indexOf(id)
    if (i >= 0) selected.value.splice(i, 1)
    else selected.value.push(id)
  } else selected.value = [id]
}

function optionLabel(id: string): string {
  return clarify.value?.options.find((o) => o.id === id)?.label || id
}

async function submitClarifyAnswer() {
  if (!session.value || !clarify.value) return
  const qs = clarify.value.questions || []
  let payload: { answer?: string; answers?: string[] }
  if (qs.length > 1) {
    const answers = qs.map((_q, i) => (clarifyAnswers.value[i] || '').trim())
    if (answers.some((a) => !a)) { ElMessage.warning('每道题都先填一下，不确定的写"不确定"'); return }
    payload = { answers }
  } else {
    const picked = selected.value.map(optionLabel)
    const text = clarifyText.value.trim()
    const answer = [...picked, text].filter(Boolean).join('；')
    if (!answer) { ElMessage.warning('先选一个选项或直接输入答复'); return }
    payload = { answer }
  }
  clarifySending.value = true
  try {
    await submitClarify(session.value.id, payload, { aborted: () => false })
    clarifyAck.value = true
    if (session.value) session.value = { ...session.value, status: 'running' }
    reconnectStream()
    sending.value = true
  } catch (e) {
    ElMessage.error('答复提交失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    clarifySending.value = false
  }
}

// ---- 发送 ----
async function send() {
  const text = draft.value.trim()
  if (!text || sending.value) return
  // 本群还没有任何用户消息 = 这是第一条：发完按它命名群（「<那句>工作群」）。
  const firstMessage = !events.value.some((e) => ((e as any).kind || (e as any).type) === 'user_message')
  sending.value = true
  try {
    if (session.value) {
      await sendMessage(session.value.id, text)
      // 会话已结束后 SSE 连接早已收口（done 即断），续跑必须重连，否则新回合的事件没人听，
      // 界面永远停在「正在输入…」（2026-12-04 实证）。
      reconnectStream()
    } else {
      const s = await createSession(text, undefined, props.group.work_dir || undefined, 'daily', undefined, undefined, undefined, null, undefined, undefined, 'superagent_home', props.group.id)
      session.value = s
      events.value = [...(s.events || [])]
      startStream(s)
      emit('session-created', s)
    }
    draft.value = ''
    await nextTick()
    resizeInput()
    if (session.value) session.value = { ...session.value, status: 'running' }
    if (firstMessage) void nameGroupFromMessage(text)
  } catch (e) {
    ElMessage.error('发送失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    sending.value = false
  }
}

/** 按群里第一句话起群名：交给后端轻量模型读懂语义后取名（「××工作群」），
 *  这里不再拿首句截几个字——截出来的既不是项目也不是动作。
 *  后端只覆盖占位名（「未命名工作群」），命名失败静默，聊天照常。 */
async function nameGroupFromMessage(text: string) {
  try {
    const res = await autoNameGroup(props.group.id, text)
    if (res?.name) emit('group-renamed', res.name)
  } catch {
    /* 起名失败不影响这次对话，群名保持占位名，用户可在群信息里改名或重新取名 */
  }
}

// 重连 SSE：done 帧到达后服务端与前端都会收连接，续跑/答复前必须重新订阅。
function reconnectStream() {
  if (!session.value) return
  stream.close()
  startStream({ ...session.value })
}

async function stop() {
  if (!session.value) return
  try {
    await stopSession(session.value.id)
    if (session.value) session.value = { ...session.value, status: 'completed' }
  } catch (e) {
    ElMessage.error('停止失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

function onKeydown(e: KeyboardEvent) {
  if (e.key !== 'Enter' || e.shiftKey) return
  if (e.isComposing) return
  e.preventDefault()
  void send()
}

const inputRows = ref(1)
function resizeInput() {
  const el = textareaRef.value
  if (!el) return
  el.style.height = 'auto'
  const line = 22
  const rows = Math.min(6, Math.max(1, Math.floor((el.scrollHeight + 2) / line)))
  inputRows.value = rows
  el.style.height = `${rows * line + 12}px`
}
watch(draft, () => nextTick(resizeInput))

const liveHtml = computed(() => renderMd(liveStreaming.value) + '<span class="live-cursor">▍</span>')
const canSend = computed(() => !!draft.value.trim() && !sending.value)
const awaitingClarify = computed(() => session.value?.status === 'awaiting_clarify' && !!clarify.value)

watch(turns, () => { void nextTick(followContent) })
watch([liveStreaming, liveThinking, clarifyAck], () => { void nextTick(followContent) })
watch(() => props.sessionSummary?.id, () => { void nextTick(scrollToBottom) })
</script>

<template>
  <div class="flex-1 flex flex-col min-h-0 min-w-0 bg-page">
    <!-- 消息区 -->
    <div ref="containerRef" class="flex-1 overflow-y-auto min-h-0 px-5 py-4 chat-scroll" @scroll="onScroll">
      <div ref="contentRef">
        <div v-if="!turns.length" class="h-full flex flex-col items-center justify-center text-ink-3 text-sm gap-2 py-20">
          <div class="text-ink-2 text-base">在群里说一句要做什么</div>
          <div class="text-xs max-w-md text-center leading-relaxed">
            总管会据此开工单、派给群成员；Bot 做完后结果回到这里等你验收。
            <template v-if="!sessionSummary">这是本群第一条消息，会自动建立本群的群会话。</template>
          </div>
        </div>

        <div v-for="turn in turns" :key="turn.id" class="space-y-3">
          <!-- 用户气泡（右） -->
          <div v-if="turn.userMessage" class="flex justify-end items-start gap-2">
            <div class="bubble-mine max-w-[68%] whitespace-pre-wrap break-words text-sm">{{ turn.userMessage.message }}</div>
            <BotAvatar name="我" :size="32" class="mt-0.5" />
          </div>

          <!-- 过程（折叠）：非工单/派发的工具调用 -->
          <details v-if="processTools(turn).length" class="ml-[42px]">
            <summary class="cursor-pointer select-none text-xs text-ink-3 hover:text-ink-2 inline-flex items-center gap-1">
              <el-icon><ArrowRight /></el-icon>
              过程 · {{ processTools(turn).length }} 个操作
            </summary>
            <div class="mt-1.5 space-y-1 text-xs text-ink-2">
              <div v-for="g in processTools(turn)" :key="g.id" class="flex gap-2">
                <span class="font-mono text-ink-3 shrink-0">{{ g.tool }}</span>
                <span class="truncate" :title="toolHeadline(g)">{{ toolHeadline(g) }}</span>
                <el-icon v-if="!g.success && !g.pending" class="text-danger"><CircleClose /></el-icon>
              </div>
            </div>
          </details>

          <!-- 思考（折叠） -->
          <details v-if="turn.thinkChain.length" class="ml-[42px]">
            <summary class="cursor-pointer select-none text-xs text-ink-3 hover:text-ink-2 inline-flex items-center gap-1">
              <el-icon><ArrowRight /></el-icon>
              思考了 {{ turn.thinkChain.length }} 段
            </summary>
            <div class="mt-1.5 space-y-2 text-xs text-ink-2 leading-relaxed">
              <div v-for="(t, i) in turn.thinkChain" :key="i" class="whitespace-pre-wrap break-words">{{ t.message }}</div>
            </div>
          </details>

          <!-- 派发提示（系统行） -->
          <div v-for="(d, i) in dispatches(turn)" :key="'dispatch-' + i" class="flex justify-center">
            <span class="sys-chip">派给了 {{ d.name }}：{{ d.task }}</span>
          </div>

          <!-- 工单卡（按工具调用顺序） -->
          <div v-for="g in turn.toolCalls.filter((x) => TICKET_TOOLS.has(x.tool))" :key="'tc-' + g.id" class="flex justify-center">
            <template v-if="ticketCardOf(g)">
              <button
                type="button"
                class="ticket-card text-left"
                :class="{ 'ticket-card-live': ticketCardOf(g)!.live }"
                @click="ticketCardOf(g)!.id && emit('open-ticket', ticketCardOf(g)!.id)"
              >
                <div class="flex items-center gap-2">
                  <el-tag size="small" round effect="light" :type="ticketStatusMeta(ticketCardOf(g)!.status).type">
                    {{ ticketStatusMeta(ticketCardOf(g)!.status).label }}
                  </el-tag>
                  <span class="text-[11px] text-ink-3">{{ g.tool === 'create_ticket' ? '开了工单' : g.tool === 'assign_ticket' ? '派了工单' : '更新了工单' }}</span>
                </div>
                <div class="mt-1.5 text-sm font-medium text-ink truncate">{{ ticketCardOf(g)!.title }}</div>
                <div class="mt-1 text-[11px] text-ink-2 flex items-center gap-1">
                  <span>给 {{ botName(ticketCardOf(g)!.botId) }}</span>
                  <span v-if="!ticketCardOf(g)!.live" class="text-ink-3">· 等待状态同步</span>
                </div>
              </button>
            </template>
          </div>

          <!-- 发言（左）：中间正文 + 最终答复，按时间顺序 -->
          <template v-for="(n, i) in turn.narrations" :key="'n-' + i">
            <div v-if="(n.message || '').trim()" class="flex items-start gap-2.5">
              <BotAvatar :name="speakerOf(n.agent).name" :avatar="speakerOf(n.agent).avatar" :size="32" class="mt-0.5" />
              <div class="max-w-[72%] min-w-0">
                <div class="text-[11px] text-ink-3 mb-1">{{ speakerOf(n.agent).name }}</div>
                <div class="bubble md-article" v-html="renderMd(speechText(n))"></div>
              </div>
            </div>
          </template>

          <div v-if="(turn.finalText || turn.finalAnswer?.message || '').trim()" class="flex items-start gap-2.5">
            <BotAvatar :name="speakerOf(turn.finalAnswer?.agent).name" :avatar="speakerOf(turn.finalAnswer?.agent).avatar" :size="32" class="mt-0.5" />
            <div class="max-w-[72%] min-w-0">
              <div class="text-[11px] text-ink-3 mb-1">{{ speakerOf(turn.finalAnswer?.agent).name }}</div>
              <div class="bubble md-article" v-html="renderMd(turn.finalText || turn.finalAnswer?.message || '')"></div>
            </div>
          </div>

          <!-- 错误（系统行） -->
          <div v-for="(e, i) in turn.errors" :key="'err-' + i" class="flex justify-center">
            <span class="sys-chip sys-chip-error">{{ e.message || '出错了' }}</span>
          </div>
        </div>

        <!-- 流式正文 / 正在输入 -->
        <div v-if="running" class="mt-3 flex items-start gap-2.5">
          <BotAvatar :name="routerBot?.name || '总管'" :avatar="routerBot?.avatar" :size="32" class="mt-0.5" />
          <div class="max-w-[72%] min-w-0">
            <div class="text-[11px] text-ink-3 mb-1">{{ routerBot?.name || '总管' }}</div>
            <div v-if="liveStreaming" class="bubble md-article" v-html="liveHtml"></div>
            <div v-else class="bubble typing">
              <span class="text-xs text-ink-3">{{ liveThinking ? '正在思考…' : '正在输入…' }}</span>
            </div>
          </div>
        </div>

        <!-- 澄清卡（会话页同源：SSE awaiting_clarify 帧） -->
        <div v-if="awaitingClarify && clarify" class="mt-3 flex items-start gap-2.5">
          <BotAvatar :name="routerBot?.name || '总管'" :avatar="routerBot?.avatar" :size="32" class="mt-0.5" />
          <div class="clarify-card">
            <div class="text-sm font-medium text-ink">
              {{ (turns[turns.length - 1]?.clarifyQuestion?.message || '').replace(/^Agent 提问[:：]\s*/, '') || clarify.detail || '请选择' }}
            </div>
            <div v-if="clarify.detail && clarify.questions?.length" class="mt-2 text-xs text-ink-2 whitespace-pre-wrap">{{ clarify.detail }}</div>

            <template v-if="(clarify.questions || []).length > 1">
              <div v-for="(q, i) in clarify.questions" :key="i" class="mt-3">
                <div class="text-xs text-ink-2 mb-1">{{ i + 1 }}. {{ q.question }}</div>
                <el-input v-model="clarifyAnswers[i]" size="small" placeholder="你的答复" />
              </div>
            </template>
            <template v-else>
              <div v-if="clarify.options.length" class="mt-3 flex flex-wrap gap-2">
                <button
                  v-for="o in clarify.options"
                  :key="o.id"
                  type="button"
                  class="opt"
                  :class="{ 'opt-on': selected.includes(o.id) }"
                  :title="o.description"
                  @click="toggleOption(o.id)"
                >
                  {{ o.label }}
                </button>
              </div>
              <el-input v-model="clarifyText" size="small" class="mt-3" placeholder="也可以直接输入答复" @keydown.enter.prevent="submitClarifyAnswer" />
            </template>

            <div class="mt-3 flex items-center gap-2">
              <el-button size="small" type="primary" :loading="clarifySending" @click="submitClarifyAnswer">发送答复</el-button>
              <span v-if="clarify.timeoutSec" class="text-[11px] text-ink-3">剩余 {{ clarify.timeoutSec }}s</span>
            </div>
          </div>
        </div>
        <div v-if="clarifyAck" class="flex justify-center py-1">
          <span class="sys-chip">已收到答复，正在继续…</span>
        </div>
      </div>
    </div>

    <!-- 输入区：整块是一个输入框（细边框 + 凹陷底），底部一行提示与动作 -->
    <div class="shrink-0 border-t border-line bg-card px-4 py-3">
      <div class="rounded border border-line bg-sunken focus-within:border-primary transition-colors px-3 py-2">
        <textarea
          ref="textareaRef"
          v-model="draft"
          class="w-full resize-none bg-transparent text-sm text-ink placeholder:text-ink-3 outline-none leading-[22px]"
          :style="{ height: inputRows * 22 + 12 + 'px' }"
          placeholder="在群里说一句要做什么…（Enter 发送，Shift+Enter 换行）"
          :disabled="awaitingClarify"
          @keydown="onKeydown"
        />
        <div class="flex items-center justify-between mt-1">
          <div class="text-[11px] text-ink-3 truncate">
            <template v-if="awaitingClarify">总管在等你答复上面的提问</template>
            <template v-else-if="running">总管正在处理，再发一句会作为补充说明注入</template>
            <template v-else>工作目录：<span class="font-mono">{{ group.work_dir || '未指定' }}</span></template>
          </div>
          <div class="flex items-center gap-2 shrink-0">
            <el-button v-if="running" size="small" @click="stop">停止</el-button>
            <el-button size="small" type="primary" :disabled="!canSend" :loading="sending" @click="send">
              发送<el-icon class="ml-1"><Promotion /></el-icon>
            </el-button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* 消息区滚动：流式追加时不要锚定到旧位置 */
.chat-scroll { overflow-anchor: none; scroll-behavior: auto; }

/* 气泡：1px 细边框 + 无阴影 + 8px 圆角；「我的」用强调色实底 */
.bubble {
  background: var(--bma-card);
  border: 1px solid var(--bma-border);
  border-radius: var(--bma-radius);
  padding: 8px 12px;
  font-size: 13.5px;
  line-height: 1.65;
  color: var(--bma-text);
  word-break: break-word;
}
.bubble-mine {
  background: var(--bma-primary);
  color: #fff;
  border-radius: var(--bma-radius);
  padding: 8px 12px;
  font-size: 13.5px;
  line-height: 1.65;
}
.bubble :deep(p) { margin: 0.4em 0; }
.bubble :deep(p:first-child) { margin-top: 0; }
.bubble :deep(p:last-child) { margin-bottom: 0; }
.bubble :deep(pre) { margin: 0.5em 0; padding: 8px 10px; border-radius: var(--bma-radius-sm); background: var(--bma-sunken); border: 1px solid var(--bma-border); font-size: 12px; overflow-x: auto; }
.bubble :deep(code) { font-size: 12px; }
.bubble :deep(ul), .bubble :deep(ol) { padding-left: 1.3em; }
.bubble :deep(table) { border-collapse: collapse; font-size: 12px; margin: 0.5em 0; }
.bubble :deep(th), .bubble :deep(td) { border: 1px solid var(--bma-border); padding: 3px 6px; }
.bubble :deep(a) { color: var(--bma-primary); text-decoration: underline; }
.bubble :deep(img) { max-width: 100%; border-radius: var(--bma-radius-sm); }

.bubble.typing { padding: 8px 12px; }
.typing span { display: inline-flex; gap: 3px; align-items: center; }
.typing span::before { content: ''; width: 6px; height: 6px; border-radius: 50%; background: var(--bma-text-3); animation: im-blink 1.2s infinite; }
@keyframes im-blink { 0%, 80%, 100% { opacity: .2 } 40% { opacity: 1 } }
:deep(.live-cursor) { color: var(--bma-primary); animation: im-blink 1s infinite; }

/* 系统行：纯文字 + 极浅底，不抢消息的注意力 */
.sys-chip {
  display: inline-block;
  max-width: 80%;
  font-size: 11.5px;
  color: var(--bma-text-3);
  background: var(--bma-sunken);
  border-radius: var(--bma-radius-sm);
  padding: 2px 8px;
  text-align: center;
  line-height: 1.7;
}
.sys-chip-error { color: var(--bma-danger); background: var(--bma-danger-soft); }

/* 工单卡：左侧 2px 状态指示条代替整块阴影；可点开详情 */
.ticket-card {
  width: min(440px, 90%);
  background: var(--bma-card);
  border: 1px solid var(--bma-border);
  border-left: 2px solid var(--bma-border-strong);
  border-radius: var(--bma-radius);
  padding: 10px 12px;
  transition: border-color .12s, background-color .12s;
}
.ticket-card-live { border-left-color: var(--bma-primary); }
.ticket-card:hover { border-color: var(--bma-primary); background: var(--bma-hover); }

/* 澄清卡 */
.clarify-card {
  flex: 1;
  max-width: 72%;
  background: var(--bma-card);
  border: 1px solid var(--bma-border);
  border-radius: var(--bma-radius);
  padding: 12px;
}

/* 澄清选项：与全局 .wb-chip 同一套语言 */
.opt {
  border: 1px solid var(--bma-border);
  background: var(--bma-card);
  color: var(--bma-text-2);
  border-radius: 999px;
  padding: 4px 12px;
  font-size: 12.5px;
  cursor: pointer;
  transition: border-color .12s, background-color .12s, color .12s;
}
.opt:hover { border-color: var(--bma-border-strong); color: var(--bma-text); }
.opt-on, .opt-on:hover { border-color: var(--bma-primary); background: var(--bma-primary-soft); color: var(--bma-primary); }

summary::-webkit-details-marker { display: none; }
details[open] > summary .el-icon { transform: rotate(90deg); }
summary .el-icon { transition: transform .15s; }
</style>
