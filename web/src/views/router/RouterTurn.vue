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
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import type { SessionEvent } from '@/types'
import { reportFromEvent, type TicketReport } from '@/views/session/chat/utils/turns'

const props = defineProps<{
  turn: SessionEvent[]
  /** 该轮在事件数组的起始下标（后端 Event 无 seq 字段）：点「查看完整对话」时作锚点。 */
  startIndex?: number
  /** 所属会话 ID（跳 Worker 详情页时带上，便于回跳）。 */
  sessionId?: string
}>()

const emit = defineEmits<{ (e: 'open-session', index: number): void }>()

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

        <!-- 有回执：一句话结论 + （有票时）前往详细报告 -->
        <div v-if="report" class="wb-glow">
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

        <!-- 没回执：还在跑（显示最后一句中间正文，让用户看见它在动） -->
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
