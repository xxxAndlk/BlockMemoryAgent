<script setup lang="ts">
import { ref, watch, nextTick, computed } from 'vue'
import type { AgentNode, SessionEvent, ClarifyPending } from '@/types'
import { groupEventsToTurns, settleTurnsBySessionStatus } from '../utils/turns'
import { attachMailsToTurns } from '../utils/mails'
import { useChatScroll } from '@/composables/useChatScroll'
import type { AgentMailItem } from '@/api/session'
import UserBubble from './UserBubble.vue'
import AssistantTurn from './AssistantTurn.vue'

const props = defineProps<{
  events: SessionEvent[]
  verbose?: boolean
  clarify?: ClarifyPending | null
  /** 问题②确认条（任务 140）：澄清答复已提交，底部展示「已收到，正在思考中…」 */
  clarifyAck?: boolean
  /** 批量问答逐题草稿（任务 140，下标对齐 clarify.questions；单题态为空数组） */
  clarifyDrafts?: string[]
  sessionId: string
  /** 会话标题 = 首条用户消息（goal）：存量会话事件流里缺 user_message 事件时据此合成首条用户气泡 */
  firstGoal?: string
  /** 会话状态：终态兜底收口最后一个回合（事件流缺终结文案时不至于永久转圈） */
  sessionStatus?: string
  liveStreaming: string
  liveThinking: string
  /** 接替回合的流式文本快照（key=接替用 user_message 事件时间戳），见 groupEventsToTurns。 */
  priorReplies?: Record<string, string>
  /** 会话内全部 Agent 实例：透传给回合，用于子 Agent 列表的实时状态 */
  agents?: AgentNode[]
  /** 会话级邮件留痕（全部 Agent 的收发）：按时间挂到回合上渲染，双向都显示 */
  mails?: AgentMailItem[]
}>()

// 澄清选项提交成功 → 透传给父级（index.vue 置 running + ack，不再全量重载）
const emit = defineEmits<{
  (e: 'submit-clarify'): void
  (e: 'update-clarify-drafts', drafts: string[]): void
}>()

const containerRef = ref<HTMLElement | null>(null)
const contentRef = ref<HTMLElement | null>(null)
const {
  onScroll,
  followContent,
  scrollToBottom,
} = useChatScroll(containerRef, contentRef)

// F9 修复：原 groupEventsToTurns(events) 在模板内直接调用，
// 每次 patch 都重新 O(n) 分组。改 computed 仅在 events 变化时重算。
const turns = computed(() => {
  const ts = settleTurnsBySessionStatus(
    groupEventsToTurns(props.events, props.priorReplies),
    props.sessionStatus,
  )
  // 存量会话兜底：2026-09-26 之前创建的会话，首条消息只写进了 goal（标题）没落
  // user_message 事件——首回合由兜底路径开启、userMessage 恒空，用户气泡从不显示。
  // goal 即首条用户消息，据此合成。新会话后端已补真事件（真事件先于兜底开启回合），
  // 此分支不会命中，不存在双气泡。
  if (ts.length > 0 && !ts[0].userMessage && props.firstGoal) {
    ts[0].userMessage = {
      type: 'user_message',
      agent: 'User',
      message: props.firstGoal,
      timestamp: ts[0].startedAt,
      success: true,
    }
  }
  // 邮件留痕不在事件流里：按时间挂到回合上（主对话栏双向都收——"我发了什么"和
  // "谁回了我什么"同等重要；子 Agent 面板只收外发，入站已有注入气泡）
  attachMailsToTurns(ts, props.mails || [], () => true)
  return ts
})

// 回合增长、同回合事件增长、流式正文/思考都走同一跟随入口；ResizeObserver 再覆盖
// Markdown、图片、折叠卡展开等纯布局高度变化。用户上翻后 followContent 不会强拉。
watch(turns, () => {
  void nextTick(followContent)
})
watch(
  [() => props.liveStreaming, () => props.liveThinking, () => props.clarifyAck],
  () => void nextTick(followContent),
)

// 暴露给父组件：发送消息等明确意图可强制跳到底部，普通内容更新仍只跟随贴底用户。
defineExpose({ scrollToBottom })
</script>

<template>
  <!-- 消息区内边距对齐设计稿 B 屏：内容左边界 x=560（舞台左沿 472 + 88），
       所以卡片内左右各 20px；首条消息距顶 90-12=78 中的一部分由这里给。 -->
  <div ref="containerRef"
       class="chat-scroll flex-1 overflow-y-auto px-5 py-4 min-h-0"
       @scroll="onScroll">
    <div v-if="events.length === 0" ref="contentRef"
         class="h-full flex flex-col items-center justify-center text-ink-2 text-[13.5px] gap-3">
      <el-icon class="text-4xl text-ink-3"><ChatLineRound /></el-icon>
      <div>说点什么，我来安排。</div>
    </div>
    <div v-else ref="contentRef">
      <div v-for="(turn, ti) in turns" :key="turn.id">
        <!-- 首条用户消息 = 会话 goal，已常驻在顶栏胶囊里（设计稿 B/C 屏就是这个形态），
             列表里再渲染一遍就是同一句话出现两次。ti===0 跳过。 -->
        <UserBubble v-if="turn.userMessage && ti > 0" :event="turn.userMessage" :session-id="sessionId" />
        <AssistantTurn :turn="turn" :verbose="verbose" :clarify="clarify"
                       :clarify-drafts="clarifyDrafts" :session-id="sessionId" :agents="agents"
                       :mail-self-id="sessionId"
                       :live-streaming="ti === turns.length - 1 ? liveStreaming : ''"
                       :live-thinking="ti === turns.length - 1 ? liveThinking : ''"
                       @submit-clarify="emit('submit-clarify')"
                       @update-clarify-drafts="(d: string[]) => emit('update-clarify-drafts', d)" />
      </div>
      <!-- 问题②确认条：澄清答复已提交，Agent 正在恢复执行（首个真实事件到达后由父级清除） -->
      <div v-if="clarifyAck" class="flex justify-center py-1.5">
        <span class="text-[11px] text-ink-2 flex items-center gap-1.5">
          <el-icon class="is-loading"><Loading /></el-icon>
          已收到答复，正在思考中…
        </span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.chat-scroll {
  /* 跟随与历史锚点由 useChatScroll 显式管理，禁用浏览器自动锚定和平滑动画的二次干预。 */
  overflow-anchor: none;
  scroll-behavior: auto;
}
</style>
