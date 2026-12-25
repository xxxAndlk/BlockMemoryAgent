<script setup lang="ts">
// RouterTurn.vue — 路由页的一轮（「我发了一句 → 路由回了我什么」）。
//
// 与对话页 MessageList 的分工（2026-12-06 用户定调）：
//   - 对话页：完整过程（思考链、工具调用、子 Agent 派发、监控）——**点进来才看**；
//   - 路由页：只要两端。我说的那句话 + 路由给的结论/派单结果。
//     路由是工作台，不是日志；过程细节留在 Worker 页与会话页。
//
// 所以这里刻意不 import AssistantTurn / ThinkChain：
// 只渲染用户胶囊 + 路由结论卡（有 ticket 时带「前往详细报告」）。
import { computed, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import type { ArtifactRef, SessionEvent } from '@/types'
import { reportFromEvent, type TicketReport } from '@/views/session/chat/utils/turns'
import { submitClarify } from '@/views/session/chat/utils/clarifySubmit'
import { commandTicket } from '@/api/tickets'
import { workspaceUrl } from '@/api/session'
import { ticketStatusMeta } from '@/utils/ticket'

const props = defineProps<{
  turn: SessionEvent[]
  /** 该轮在事件数组的起始下标（后端 Event 无 seq 字段）：点「查看完整对话」时作锚点。 */
  startIndex?: number
  /** 所属会话 ID（跳 Worker 详情页时带上，便于回跳）。 */
  sessionId?: string
  /** 会话因进程重启中断：提问通道已失效，问答卡改成只读提示。 */
  interrupted?: boolean
  /** 会话当前状态（running / awaiting_clarify / error / completed…）。
   *  失败退出时事件流里没有任何「回执」类事件，只靠事件判断会让页面永远停在
   *  「正在安排…」（2026-12-07 用户实证：排了十几分钟一直是这句话，其实任务
   *  早在 loop guard 那里被强退成 error 了）。 */
  sessionStatus?: string
  /** 工单 ID → 执行 Bot 名称映射（报告卡没写 bot_name 时兜底）。 */
  ticketBotNames?: Record<string, string>
  /** 本轮最新工单状态（由父级按 ticket_id 从 agents/tickets 接口拉的），
   *  用于设计稿 B/C 屏那条「● 登录接口加限流　　执行中」状态行。
   *  事件流里的 ticket_status 已够用时可省略。 */
  ticketStatusMap?: Record<string, string>
}>()

const emit = defineEmits<{
  (e: 'open-session', index: number): void
  (e: 'clarify-sent'): void
  (e: 'refresh-tickets'): void
}>()

const router = useRouter()

/** 用户那句话。 */
const userText = computed(() => {
  const ev = props.turn.find((e) => e.type === 'user_message')
  return (ev?.message || '').trim()
})

const userTs = computed(() => {
  const ev = props.turn.find((e) => e.type === 'user_message')
  return fmtTime(ev?.timestamp)
})

/** 路由的结论：优先 router_reply，其次 ticket_result。都没有 = 还在跑。 */
/**
 * 路由在这一轮里说过的每一句话（设计稿 C 屏是两个气泡：“派给…了” + “做完了。”）。
 *
 * 此前只取“最后一条回执”渲染一句，于是多轮对话被压成一句，看起来就“回复太简陋”。
 * 现在按事件顺序全部取出，一句一个气泡。
 */
const replies = computed<TicketReport[]>(() => {
  const out: TicketReport[] = []
  for (const ev of props.turn) {
    const kind = ev.kind || ''
    // router_reply = 路由对用户说的话（S4 起是主渠道）。
    // ticket_result 在**没有 router_reply 时**充当一句回话（旧会话/路由没发言的兼容）。
    if (kind !== 'router_reply') continue
    const rep = reportFromEvent(ev, { routerReply: true })
    if (rep) out.push(rep)
  }
  if (!out.length) {
    // 兼容：老会话只有 ticket_result，没有 router_reply。
    for (const ev of props.turn) {
      if ((ev.kind || '') !== 'ticket_result') continue
      const rep = reportFromEvent(ev)
      if (rep) out.push(rep)
    }
  }
  return out
})

/**
 * 报告卡（设计稿 C 屏那张带正文细节的卡）：只从 `ticket_result` 取。
 *
 * 与路由发言分开取的原因：两者的信息量不同。router_reply 只有一句话（路由的
 * 判断），卡片的正文细节/元信息只在 Worker 回执（ticket_result）的 detail 里。
 * 合成一个对象会让 router_reply 渲染出一张空卡（2026-12-07 实测就是这个症状）。
 */
const reportCards = computed<TicketReport[]>(() => {
  const out: TicketReport[] = []
  const seen = new Set<string>()
  for (let i = props.turn.length - 1; i >= 0; i--) {
    const ev = props.turn[i]
    if ((ev.kind || '') !== 'ticket_result') continue
    const rep = reportFromEvent(ev)
    if (!rep?.ticketId || seen.has(rep.ticketId)) continue
    seen.add(rep.ticketId)
    out.push(rep)
  }
  return out.reverse()
})

/** 只要有任何一句话/一张卡，就算这一轮已经有了回执。 */
const report = computed<TicketReport | null>(() => replies.value[0] || reportCards.value[0] || null)

/** 仍在处理的迹象：有 assistant_text / tool_call 但还没有回执。 */
const inFlight = computed(() => !report.value && props.turn.some((e) => e.kind === 'tool_call' || e.kind === 'assistant_text'))

/**
 * 这一轮已经失败退出了（2026-12-07 修）。
 *
 * 失败退出时事件流里**一条回执类事件都没有**（没有 router_reply / ticket_result /
 * clarify），于是 `report` 和 `clarifyQuestion` 都是空，模板落到「正在安排…」。
 * 用户看到的就是"排了十几分钟还是这句话"——其实任务早已被 loop guard 强退。
 *
 * 判据：会话状态是 error / failed / cancelled，且这一轮没有回执。
 * 错误正文从最后一条带 tool_error 或 system 的事件里取（loop guard 会把
 * 「已连续 N 次被校验拒绝…」写在那儿）。
 */
const failed = computed(() => {
  if (report.value || clarifyQuestion.value) return false
  const st = (props.sessionStatus || '').toLowerCase()
  if (!['error', 'failed', 'cancelled', 'aborted'].includes(st)) return false
  return true
})

/** 失败原因（尽量摘出可读的那句）。 */
const failReason = computed(() => {
  for (let i = props.turn.length - 1; i >= 0; i--) {
    const ev = props.turn[i]
    const text = [ev.tool_error, ev.message].filter(Boolean).join(' ').trim()
    if (!text) continue
    // loop guard 的文案很长（带"原始校验错误"），只取第一句作为标题
    let firstLine = text.split(/\r?\n/)[0]
    // 剥掉内部错误前缀：`loop guard: force exit:` 是代码里的哨兵错误，
    // 不该出现在给用户看的句子里（用户看到英文会以为系统坏了）。
    .replace(/^loop guard:\s*force exit[:：]\s*/i, '')
    firstLine = firstLine.trim()
    if (firstLine.length > 4) return firstLine
  }
  return '任务中断了，没有留下原因'
})

/**
 * 等用户回答的提问（2026-12-07 修）：
 *   路由调了 ask_user 后会话状态是 awaiting_clarify，事件流里是
 *   clarify_detail（长上下文）+ clarify（问题本身）两条。
 *   此前 RouterTurn 只认 router_reply / ticket_result，于是提问被当成
 *   "还在跑"，页面永远停在「正在安排…」——用户实证：一条"看看最近的AI大事"
 *   卡了半天，其实路由早在等一个回答。
 */
const clarifyQuestion = computed(() => {
  if (report.value) return null
  for (let i = props.turn.length - 1; i >= 0; i--) {
    const ev = props.turn[i]
    if ((ev.type === 'clarify' || ev.kind === 'clarify') && ev.agent !== 'User') return ev
  }
  return null
})

/** 提问的长上下文（如「为什么需要你确认」的那段说明）。 */
const clarifyDetail = computed(() => {
  const arr = props.turn.filter((e) => e.kind === 'clarify_detail' && (e.message || '').trim())
  return arr[arr.length - 1]?.message || ''
})

/** 问题正文：剥掉后端 "Agent 提问: " 前缀。 */
const questionText = computed(() => (clarifyQuestion.value?.message || '').replace(/^Agent 提问[:：]\s*/, ''))

const answerDraft = ref('')
const answerSubmitting = ref(false)

async function submitAnswer() {
  const ans = answerDraft.value.trim()
  if (!ans || answerSubmitting.value || !props.sessionId) return
  answerSubmitting.value = true
  try {
    await submitClarify(props.sessionId, { answer: ans })
    answerDraft.value = ''
    emit('clarify-sent')
  } catch (e) {
    // 失败保留草稿：网络抖一下不该让用户重打
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    answerSubmitting.value = false
  }
}

/** 中间正文（模型「口播一句→调工具」那段）：没有回执时作为唯一的可读进展。 */
const interim = computed(() => {
  if (report.value) return ''
  const arr = props.turn.filter((e) => e.kind === 'assistant_text' && (e.message || '').trim())
  return (arr[arr.length - 1]?.message || '').trim()
})

/**
 * 任务状态行（设计稿 B/C 屏那条「● 登录接口加限流　　执行中」）
 *
 * 数据源两层：
 *   ① 事件流里的 `ticket_status`（detail 带 ticket_id/title/from/to）；
 *   ② 父级拉的最新状态（`ticketStatusMap`，覆盖事件里的旧值）。
 * 取**该轮最后一个 ticket_id 已知状态**的那张单作为这轮的主任务。
 *
 * 注：设计稿把它放在回执气泡**下面**，而不是里面——它是任务本身的状态，
 * 不是路由说的话。
 */
interface TaskLine {
  ticketId: string
  title: string
  status: string
  label: string
  tone: 'running' | 'done' | 'wait' | 'fail'
}

const taskLines = computed<TaskLine[]>(() => {
  const seen = new Map<string, TaskLine>()
  for (const ev of props.turn) {
    if ((ev.kind || '') !== 'ticket_status') continue
    // 两种形态都要认：底账原样落下时是 detail_json 字符串，
    // 经 toSessionEvent 转过后是解析好的 detail 对象。
    let d: any = (ev as unknown as { detail?: unknown }).detail
    if (!d) {
      if (!ev.detail_json) continue
      try {
        d = typeof ev.detail_json === 'string' ? JSON.parse(ev.detail_json) : ev.detail_json
      } catch {
        continue
      }
    }
    const id = String(d?.ticket_id || '')
    if (!id) continue
    // 后出现的迁移覆盖前面的：同 id 取最新一次状态。
    const st = String(d?.to || d?.status || '')
    const meta = ticketStatusMeta(st)
    seen.set(id, {
      ticketId: id,
      title: String(d?.title || '').trim() || '未命名任务',
      status: st,
      label: meta.label,
      tone: toneOfStatus(st),
    })
  }
  // 父级拉到的最新状态胜出（事件可能还停在 assigned，实际已经 done）。
  if (props.ticketStatusMap) {
    for (const [id, st] of Object.entries(props.ticketStatusMap)) {
      const cur = seen.get(id)
      if (!cur || !st) continue
      const meta = ticketStatusMeta(st)
      seen.set(id, { ...cur, status: st, label: meta.label, tone: toneOfStatus(st) })
    }
  }
  return [...seen.values()]
})

function toneOfStatus(st: string): TaskLine['tone'] {
  if (st === 'done') return 'done'
  if (st === 'failed' || st === 'cancelled') return 'fail'
  if (st === 'pending_acceptance' || st === 'waiting_human' || st === 'blocked' || st === 'awaiting_router') return 'wait'
  return 'running'
}

function artifactTitle(a: ArtifactRef) {
  return a.title || a.path.split('/').pop() || a.kind || '产物'
}

/** 会话内走工作区端点（带 token 的读取路径），否则退回相对路径。 */
function artifactHref(a: ArtifactRef) {
  return props.sessionId ? workspaceUrl(props.sessionId, a.path) : a.path
}



/** 这张报告单能不能验收（设计稿 C 屏那对「验收通过 / 退回返工」按钮）。
 *
 * 只在 `pending_acceptance` 时可操作——这是 /accept 与 /return 的唯一切入点；
 * 其它状态（done / failed）不该再弹按钮误导用户。
 */
const localStatusOverride = reactive<Record<string, string>>({})

function statusOf(rep: TicketReport): string {
  return localStatusOverride[rep.ticketId] || props.ticketStatusMap?.[rep.ticketId] || rep.status || ''
}
function botNameOf(rep: TicketReport): string {
  return rep.botName || props.ticketBotNames?.[rep.ticketId] || '执行 Worker'
}
function linesOf(rep: TicketReport): string[] {
  return (rep.report || '').split(/\r?\n/).map((l) => l.trim()).filter(Boolean)
}
function metaLineOf(rep: TicketReport): string {
  const m = rep.meta
  if (!m) return ''
  const parts: string[] = []
  if (m.read) parts.push(`读了 ${m.read} 个文件`)
  if (m.changed) parts.push(`改了 ${m.changed} 个`)
  if (m.tested) parts.push('跑了测试')
  if (m.minutes) parts.push(`${m.minutes} 分钟`)
  return parts.join(' · ')
}
/** 报告正文里明确说能力缺口/没做成时，不能把「验收通过」摆成唯一显眼按钮误导用户。 */
function looksBlocked(rep: TicketReport): boolean {
  const txt = `${rep.brief || ''}
${rep.report || ''}`
  return /能力缺口|工具面.*无|无法获取|全部未验证|不具备.*工具/.test(txt)
}
function isAcceptable(rep: TicketReport): boolean {
  return !!rep.ticketId && statusOf(rep) === 'pending_acceptance'
}
function isRetryable(rep: TicketReport): boolean {
  const st = statusOf(rep)
  return st === 'failed' || st === 'stopped'
}

const deciding = ref('')

/** 验收：/accept 是**唯一**能让工单进 done 的路径（后端硬约束）。 */
async function decideFor(rep: TicketReport, kind: 'accept' | 'return', presetReason?: string) {
  if (!rep?.ticketId || deciding.value) return
  if (presetReason) returnReason.value = presetReason
  if (kind === 'return' && !returnReason.value.trim()) {
    ElMessage.warning('先说一句要改什么，Worker 才知道往哪改')
    return
  }
  deciding.value = kind
  try {
    await commandTicket(rep.ticketId, kind === 'accept' ? 'accept' : 'return', kind === 'return' ? returnReason.value.trim() : '')
    localStatusOverride[rep.ticketId] = kind === 'accept' ? 'done' : 'ready'
    returnReason.value = ''
    showReturnBox.value = false
    emit('clarify-sent')
    emit('refresh-tickets')
    setTimeout(() => emit('refresh-tickets'), 900)
    ElMessage.success(kind === 'accept' ? '已验收' : '已退回返工')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    deciding.value = ''
  }
}

const returnReason = ref('')
const showReturnBox = ref(false)
const retrying = ref('')

async function retryCard(rep: TicketReport) {
  if (!rep.ticketId || retrying.value) return
  retrying.value = rep.ticketId
  try {
    await commandTicket(rep.ticketId, 'retry', '用户在路由页点击重新派活')
    localStatusOverride[rep.ticketId] = 'assigned'
    ElMessage.success('已提交重新派活')
    emit('refresh-tickets')
    setTimeout(() => emit('refresh-tickets'), 1500)
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    retrying.value = ''
  }
}

function openFullByTicket() {
  openFull()
}



function fmtTime(ts?: string) {
  if (!ts) return ''
  const d = new Date(ts)
  if (Number.isNaN(d.getTime())) return ''
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

/** 点 Worker 卡片：去 Worker 页看该票的详细报告（路由页不展开细节）。 */
function openReport(rep: TicketReport) {
  const q: Record<string, string> = {}
  if (props.sessionId) q.session = props.sessionId
  if (rep.ticketId) q.ticket = rep.ticketId
  if (rep.botId) q.bot = rep.botId
  void router.push({ path: '/workers/detail', query: q })
}

/** 看这轮的完整对话 + 监控（用户明确要求：点历史进完整对话加监控）。 */
function openFull() {
  emit('open-session', props.startIndex ?? 0)
}

/** 语气 → 文字色类。路由自己判的语气（normal/warning/error）按它上色。 */
function toneClassOf(t?: string) {
  if (t === 'error') return 'text-danger'
  if (t === 'warning') return 'text-warning'
  return 'text-ink'
}
</script>

<template>
  <div class="wb-turn">
    <!-- 我：右侧渐变胶囊（设计稿 B 屏顶栏同款形状，缩到对话行里） -->
    <div class="flex justify-end mb-2.5">
      <div class="flex items-center gap-2 max-w-[78%]">
        <span class="text-[11px] text-ink-3 tabular-nums shrink-0">{{ userTs }}</span>
        <span class="wb-bubble-me" :title="userText">{{ userText }}</span>
        <span class="wb-avatar-me" title="我">我</span>
      </div>
    </div>

    <!-- 路由：左侧头像 + 标签 + 结论 -->
    <div class="flex items-start gap-2 mb-1">
      <span class="wb-avatar-router !w-7 !h-7 shrink-0">
        <el-icon class="text-xs"><Compass /></el-icon>
      </span>
      <div class="flex-1 min-w-0">
        <div class="text-[11.5px] text-ink-3 mb-1">路由</div>

        <!-- 等用户回答：提问卡（优先于"正在安排"——路由在等你，不是在干活） -->
        <div v-if="clarifyQuestion" class="wb-glow">
          <div class="wb-glow-inner px-3 py-2.5">
            <div v-if="clarifyDetail" class="text-[12px] text-ink-3 leading-[1.6] whitespace-pre-wrap mb-2">
              {{ clarifyDetail }}
            </div>
            <div class="text-[13.5px] leading-[1.65] text-ink whitespace-pre-wrap">{{ questionText }}</div>
            <!-- 中断态：提问通道已失效，不给一个按了没反应的输入框 -->
            <div v-if="interrupted" class="mt-2.5 flex items-center gap-3">
              <span class="text-[12px] text-warning">服务重启过，这个提问已失效</span>
              <button type="button" class="text-[12px] text-primary hover:text-primary-hover transition-colors"
                      @click="openFull">
                去完整对话继续 ›
              </button>
            </div>
            <div v-else class="mt-2.5 flex items-end gap-2">
              <textarea
                v-model="answerDraft"
                :rows="2"
                placeholder="直接回我一句就行…"
                class="flex-1 px-2.5 py-2 rounded-card border border-line bg-sunken text-[13px] leading-[1.6] text-ink resize-none outline-none placeholder:text-ink-3 focus:border-primary"
                :disabled="answerSubmitting"
                @keydown.enter.exact.prevent="submitAnswer"
              />
              <button type="button" class="wb-btn-grad shrink-0" :disabled="!answerDraft.trim() || answerSubmitting"
                      @click="submitAnswer">
                {{ answerSubmitting ? '发送中…' : '回答' }}
              </button>
            </div>
          </div>
        </div>

        <!-- 有回执：设计稿 C 屏的分层结构
             ① 路由说过的每句话各一个气泡（“派给…了” + “做完了。”）
             ② 任务状态行（● 任务名　　执行中/已完成）
             ③ 报告卡（有正文/元信息才渲染）
             ④ 验收操作（只在待验收时出现） -->
        <div v-else-if="report">
          <!-- ① 第一句路由发言（派活那句） -->
          <div v-if="replies.length" class="mb-1.5">
            <span class="wb-bubble" :class="toneClassOf(replies[0]?.tone)">
              <span class="whitespace-pre-wrap">{{ replies[0]?.brief }}</span>
            </span>
          </div>

          <!-- ② 任务状态行（设计稿 B/C 屏「● 任务名　　执行中/已完成」）
               位置照设计稿：夹在派活回执与完成回执之间——它描述的是「派出去的那件事」
               现在怎么样了，不是路由说的话。 -->
          <div v-for="t in taskLines" :key="t.ticketId" class="wb-task-line" :class="`wb-task-line-${t.tone}`">
            <span class="wb-dot" :class="`wb-dot-${t.tone}`" />
            <span class="flex-1 min-w-0 truncate" :title="t.title">{{ t.title }}</span>
            <span class="text-[11.5px] text-ink-3 shrink-0">{{ t.label }}</span>
          </div>

          <!-- ①续 之后每一句路由发言（设计稿 C 屏的“做完了。”） -->
          <div v-for="(r, i) in replies.slice(1)" :key="`r-${i + 1}`" class="mt-2 mb-1.5">
            <span class="wb-bubble" :class="toneClassOf(r.tone)">
              <span class="whitespace-pre-wrap">{{ r.brief }}</span>
            </span>
          </div>

          <!-- ③ 报告卡（同一轮可能交付多张单，全部列出，每张按真实最新状态渲染） -->
          <div
            v-for="rc in reportCards"
            :key="`card-${rc.ticketId}`"
            class="wb-glow mt-2.5 report-card"
          >
            <div class="wb-glow-inner px-3.5 py-3">
              <div class="flex items-center gap-2 mb-2">
                <span class="wb-avatar-mini">
                  <el-icon class="text-[10px]"><Cpu /></el-icon>
                </span>
                <span class="text-[11.5px] font-semibold text-ink-2 truncate">
                  {{ botNameOf(rc) }}
                </span>
                <span
                  v-if="statusOf(rc)"
                  class="text-[11px] px-1.5 py-0.5 rounded shrink-0"
                  :class="statusOf(rc) === 'done' ? 'bg-emerald-500/10 text-emerald-500'
                    : statusOf(rc) === 'failed' || statusOf(rc) === 'cancelled' ? 'bg-rose-500/10 text-rose-400'
                    : statusOf(rc) === 'pending_acceptance' ? 'bg-amber-500/10 text-amber-400'
                    : 'bg-primary-soft text-primary'"
                >
                  {{ ticketStatusMeta(statusOf(rc)).label }}
                </span>
                <button
                  type="button"
                  class="ml-auto text-[11.5px] text-primary hover:text-primary-hover transition-colors shrink-0"
                  @click="openReport(rc)"
                >
                  详细报告 ›
                </button>
              </div>

              <div v-if="looksBlocked(rc)" class="mb-2 text-[11.5px] bg-amber-500/10 rt-warn rounded px-2 py-1.5 leading-[1.5]">
                这次没有真正完成交付（执行者反馈能力缺口）。建议点「退回换将返工」让路由改派具备对应能力的 Bot，或直接告诉路由换人。
              </div>

              <div class="text-[13px] text-ink font-medium leading-[1.6] mb-1">{{ rc.brief }}</div>
              <div v-if="linesOf(rc).length" class="space-y-1 mt-1.5">
                <div
                  v-for="(line, i) in linesOf(rc).slice(0, 5)"
                  :key="i"
                  class="text-[12.5px] leading-[1.6] text-ink-2 whitespace-pre-wrap break-words"
                >{{ line }}</div>
              </div>

              <div v-if="metaLineOf(rc)" class="text-[11.5px] text-ink-3 mt-2">{{ metaLineOf(rc) }}</div>

              <div v-if="rc.artifacts?.length" class="flex flex-wrap gap-1.5 mt-2">
                <a
                  v-for="(a, i) in rc.artifacts.slice(0, 4)"
                  :key="i"
                  :href="artifactHref(a)"
                  target="_blank"
                  rel="noopener"
                  class="text-[11.5px] px-2 py-1 rounded border border-line text-ink-2 hover:border-primary hover:text-primary transition-colors max-w-[180px] truncate"
                  :title="artifactTitle(a)"
                >
                  {{ artifactTitle(a) }}
                </a>
              </div>

              <div v-if="isAcceptable(rc) && !looksBlocked(rc)" class="mt-2.5">
                <div v-if="showReturnBox" class="mb-2">
                  <textarea
                    v-model="returnReason"
                    :rows="2"
                    placeholder="要改什么？说具体点，Worker 才知道往哪改…"
                    class="w-full px-2.5 py-2 rounded-btn border border-line bg-sunken text-[13px] leading-[1.6] text-ink resize-none outline-none placeholder:text-ink-3 focus:border-primary"
                  />
                </div>
                <div class="flex items-center gap-2">
                  <button type="button" class="wb-btn-grad" :disabled="!!deciding" @click="decideFor(rc, 'accept')">
                    {{ deciding === 'accept' ? '验收中…' : '验收通过' }}
                  </button>
                  <button type="button" class="wb-btn-ghost" :disabled="!!deciding"
                          @click="showReturnBox ? decideFor(rc, 'return') : (showReturnBox = true)">
                    {{ deciding === 'return' ? '退回中…' : '退回返工' }}
                  </button>
                </div>
              </div>

              <div v-else class="flex items-center gap-3 mt-2.5 flex-wrap">
                <button v-if="isAcceptable(rc) && looksBlocked(rc)" type="button" class="wb-btn-ghost !py-1 !px-3 text-xs"
                        :disabled="!!deciding" @click="decideFor(rc, 'return', '上次执行反馈能力缺口未完成，请改派具备对应工具的 Worker 完成')">
                  {{ deciding === 'return' ? '退回中…' : '退回换将返工' }}
                </button>
                <button v-if="isRetryable(rc)" type="button" class="wb-btn-grad !py-1 !px-3 text-xs"
                        :disabled="!!retrying" @click="retryCard(rc)">
                  {{ retrying === rc.ticketId ? '正在重派…' : '重新派活' }}
                </button>
                <button type="button" class="text-[12px] text-primary hover:text-primary-hover transition-colors"
                        @click="openReport(rc)">
                  前往详细报告 ›
                </button>
                <button type="button" class="text-[11.5px] text-ink-3 hover:text-ink-2 transition-colors"
                        @click="openFullByTicket">
                  路由对话与监控 ›
                </button>
              </div>
            </div>
          </div>

          <div v-if="!reportCards.length" class="flex items-center gap-3 mt-1.5">
            <button type="button" class="text-[12px] text-ink-3 hover:text-ink-2 transition-colors" @click="openFullByTicket">
              完整对话与监控 ›
            </button>
          </div>
        </div>

        <!-- 失败退出：不要留一个永远转的「正在安排…」。
             必须排在 inFlight 之前——失败的任务一定有过 tool_call，
             否则 inFlight 恒为 true，这张卡永远看不到（2026-12-07）。 -->
        <div v-else-if="failed" class="rounded-btn border border-danger/30 bg-danger/5 px-3 py-2.5">
          <div class="text-[13px] text-danger leading-[1.6] break-words">{{ failReason }}</div>
          <div class="text-[11.5px] text-ink-3 mt-1.5">
            这一轮已经中断。可以直接在下面重新说一遍需求——不用重复描述，路由会重新安排。
          </div>
          <button
            type="button"
            class="text-[11.5px] text-primary hover:underline mt-1.5"
            @click="emit('open-session', startIndex || 0)"
          >
            看完整过程与监控 ›
          </button>
        </div>

        <!-- 没回执也没提问：还在跑（显示最后一句中间正文，让用户看见它在动） -->
        <div v-else-if="inFlight || interim" class="wb-glow">
          <div class="wb-glow-inner px-3 py-2">
            <div class="flex items-center gap-2 text-[13px] text-ink-2">
              <span class="wb-dot wb-dot-running animate-pulse" />
              <span>{{ interim || '正在安排…' }}</span>
            </div>
          </div>
        </div>

        <div v-else class="text-[13px] text-ink-3">（这一轮没有留下回执）</div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.rt-warn { color: #fbbf24; }
:global(html.light) .rt-warn { color: #b45309; }
/* 轮次间距：一轮之内紧凑，轮与轮之间留白（视觉上分清"这是两件事"） */
.wb-turn + .wb-turn {
  margin-top: 20px;
  padding-top: 20px;
  border-top: 1px solid var(--bma-border);
}
</style>

<style>
/* 非 scoped：浅色模式下让浅色黄/青字自动变深，保证可读性（Trans/portal 内同样生效） */
html.light .rt-warn { color: #b45309 !important; }
html.light .c-warn { color: #b45309 !important; }
html.light .c-run { color: #0891b2 !important; }
html.light .c-err { color: #e11d48 !important; }
</style>
