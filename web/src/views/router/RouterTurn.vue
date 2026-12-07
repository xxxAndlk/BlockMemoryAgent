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
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import type { SessionEvent } from '@/types'
import { reportFromEvent, type TicketReport } from '@/views/session/chat/utils/turns'
import { submitClarify } from '@/views/session/chat/utils/clarifySubmit'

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
}>()

const emit = defineEmits<{
  (e: 'open-session', index: number): void
  (e: 'clarify-sent'): void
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
const report = computed<TicketReport | null>(() => {
  for (const kind of ['router_reply', 'ticket_result']) {
    // 取该 kind 的最后一条（多张票时以最新那张为准）
    for (let i = props.turn.length - 1; i >= 0; i--) {
      const ev = props.turn[i]
      if ((ev.kind || '') !== kind) continue
      const rep = reportFromEvent(ev, { routerReply: kind === 'router_reply' })
      if (rep) return rep
    }
  }
  return null
})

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
  void router.push({ path: '/workers/detail', query: q })
}

/** 看这轮的完整对话 + 监控（用户明确要求：点历史进完整对话加监控）。 */
function openFull() {
  emit('open-session', props.startIndex ?? 0)
}

const toneClass = computed(() => {
  const t = report.value?.tone
  if (t === 'error') return 'text-danger'
  if (t === 'warning') return 'text-warning'
  return 'text-ink'
})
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

        <!-- 有回执：一句话结论 + （有票时）前往详细报告 -->
        <div v-else-if="report" class="wb-glow">
          <div class="wb-glow-inner px-3 py-2">
            <div class="text-[13.5px] leading-[1.65] whitespace-pre-wrap" :class="toneClass">{{ report.brief }}</div>
            <div class="flex items-center gap-3 mt-1.5">
              <button v-if="report.ticketId" type="button"
                      class="text-[12px] text-primary hover:text-primary-hover transition-colors"
                      @click="openReport(report)">
                前往详细报告 ›
              </button>
              <button type="button"
                      class="text-[12px] text-ink-3 hover:text-ink-2 transition-colors"
                      @click="openFull">
                完整对话与监控 ›
              </button>
            </div>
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
/* 轮次间距：一轮之内紧凑，轮与轮之间留白（视觉上分清"这是两件事"） */
.wb-turn + .wb-turn {
  margin-top: 20px;
  padding-top: 20px;
  border-top: 1px solid var(--bma-border);
}
</style>
