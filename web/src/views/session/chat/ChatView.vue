<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Session, SessionEvent, AgentNode, ClarifyPending, WireImage, SessionGear, SessionThinking, TrustMode, SessionDirectiveSpec } from '@/types'
import type { AgentMailItem } from '@/api/session'
import ChatHeader from './components/ChatHeader.vue'
import MessageList from './components/MessageList.vue'
import ChatInput from './components/ChatInput.vue'
import AgentChatPanel from '../orch/AgentChatPanel.vue'
import { latestEventPhrase } from './utils/eventStyles'

const props = defineProps<{
  session: Session | null
  events: SessionEvent[]
  agents: AgentNode[]
  /** 选中的非 meta Agent（?agent=）：有值时消息区+输入框换成该 Agent 的对话面板；
   *  未选中/选中 MetaAgent 时为 null，维持主会话对话（渲染逻辑不变） */
  agent?: AgentNode | null
  clarify: ClarifyPending | null
  /** 问题②确认条：澄清答复已提交，MessageList 底部展示「已收到，正在思考中…」 */
  clarifyAck?: boolean
  /** 批量问答逐题草稿（任务 140，下标对齐 clarify.questions；单题态为空数组） */
  clarifyDrafts?: string[]
  sending: boolean
  inputTokens: number
  outputTokens: number
  liveStreaming: string
  liveThinking: string
  /** 接替回合的流式文本快照（key=接替用 user_message 事件时间戳），透传 MessageList → groupEventsToTurns */
  priorReplies?: Record<string, string>
  /** 会话级邮件留痕（全部 Agent 收发）：对话栏里把"上级 ↔ 下级"的往来显示出来 */
  mails?: AgentMailItem[]
  /** 是否已绑定会话（有 activeSession）：决定底部栏标签是本会话目录还是新会话默认目录 */
  sessionBound?: boolean
  /** 本会话工作目录（无会话时为新会话默认目录），底部栏展示 + 更改入口 */
  workDir?: string
  /** 工作目录保存中（按钮转圈） */
  workDirSaving?: boolean
  /** 已有工作目录（多会话共用同目录的快捷入口） */
  knownDirs?: string[]
}>()

const emit = defineEmits<{
  submit: [content: string, images: WireImage[], files: File[], gear: SessionGear, thinking: SessionThinking, plugins: string[], skills: string[], directive: SessionDirectiveSpec | null, model: string]
  /** 停止（发送区红色按钮；弹窗与接口调用在会话页 index.vue 处理） */
  stop: []
  'new-session': []
  'clarify-submitted': []
  'update-clarify-drafts': [drafts: string[]]
  'update-workdir': [dir: string]
  /** 会话级热设置（档位/思考/信任/模型）切换成功，回写会话快照（防组件重挂弹回旧值） */
  'session-updated': [patch: { gear?: SessionGear; thinking?: SessionThinking; trust_mode?: TrustMode; model?: string }]
  refresh: []
  'open-monitor': []
}>()

/** 运行中（发送区按钮切换为「停止」）：软停止倒计时窗口内不算运行中（按钮回「发送」=续跑）。 */
const chatRunning = computed(() => props.session?.status === 'running' && !props.session?.destroy_at)

// 常驻最新状态行（TODO #15 翻译层① T10）：运行中在消息区下方展示最近事件的
// 人话短语（"正在执行工具操作"），比"运行中"标签更可感知。流式思考优先展示。
const latestStatus = computed(() => {
  if (props.liveThinking) return '正在思考…'
  return latestEventPhrase(props.events)
})

const showStatusLine = computed(() =>
  (props.session?.status === 'running' || props.session?.status === 'awaiting_child') && !!latestStatus.value,
)

const messageListRef = ref<InstanceType<typeof MessageList> | null>(null)
// 发送是用户明确的"去看最新回合"意图，即使用户之前在上翻，也应先回到最新位置。
// 普通 SSE/轮询更新不走这里，仍由 MessageList 判断用户是否贴底。
watch(() => props.sending, (value, previous) => {
  if (value && !previous) messageListRef.value?.scrollToBottom()
})
</script>

<template>
  <!-- 对话页按设计稿 B/C 屏：内容装在居中的「舞台」卡片里（728px 宽 + 左右渐变轨），
       而不是铺满整个内容区——宽屏下文字不横跨 1400px。 -->
  <div class="flex-1 flex flex-col bg-page overflow-hidden min-w-0 min-h-0">
    <ChatHeader :session="session" :agents="agents" :clarify-active="!!clarify"
                @open-monitor="emit('open-monitor')" />
    <!-- 选中非 meta Agent：消息区+输入框换成该 Agent 的对话面板（多人对话 + 三态发送框） -->
    <AgentChatPanel v-if="agent" class="flex-1 min-h-0"
                    :session-id="session?.id || ''" :agent="agent" :agents="agents"
                    @refresh="emit('refresh')" />
    <template v-else>
      <!-- 舞台外层负责滚动，内层是 728px 卡片 -->
      <div class="chat-stage-scroll flex-1 min-h-0 overflow-y-auto">
        <div class="wb-stage h-full flex flex-col">
          <!-- 舞台的四层装饰（设计稿：内部 36px 水平网格从上往下渐隐 + 四角括线 +
               左右竖轨 + 中央光束）。全部 pointer-events:none，不影响交互。 -->
          <span class="wb-stage-grid" />
          <span class="wb-stage-corner wb-stage-corner-tl" />
          <span class="wb-stage-corner wb-stage-corner-tr" />
          <span class="wb-stage-corner wb-stage-corner-bl" />
          <span class="wb-stage-corner wb-stage-corner-br" />
          <span class="wb-stage-rail-right" />
          <MessageList ref="messageListRef" :events="events" :verbose="false" :clarify="clarify" :agents="agents"
                   :clarify-ack="clarifyAck" :clarify-drafts="clarifyDrafts"
                   :session-id="session?.id || ''"
                   :first-goal="session?.goal || ''"
                   :session-status="session?.status"
                   :live-streaming="liveStreaming" :live-thinking="liveThinking"
                   :prior-replies="priorReplies" :mails="mails"
                   @submit-clarify="emit('clarify-submitted')"
                   @update-clarify-drafts="(d: string[]) => emit('update-clarify-drafts', d)" />
          <!-- 常驻最新状态行（T10）：运行中展示最近事件的人话短语 -->
          <div v-if="showStatusLine"
               class="px-5 py-1 text-xs text-ink-3 border-t border-line truncate shrink-0">
            {{ latestStatus }}
          </div>
        </div>
      </div>
      <ChatInput :loading="sending"
                 :session="session"
                 :session-active="session?.status === 'running' || session?.status === 'awaiting_clarify' || session?.status === 'awaiting_child'"
                 :inject-hint="session?.status === 'running'"
                 :running="chatRunning"
                 :clarify-active="!!clarify"
                 :input-tokens="inputTokens"
                 :output-tokens="outputTokens"
                 :session-bound="sessionBound"
                 :work-dir="workDir || ''"
                 :work-dir-saving="workDirSaving"
                 :known-dirs="knownDirs"
                 @submit="(c: string, i: WireImage[], f: File[], g: SessionGear, t: SessionThinking, p: string[], sk: string[], d: SessionDirectiveSpec | null, m: string) => emit('submit', c, i, f, g, t, p, sk, d, m)"
                 @new-session="emit('new-session')"
                 @update-workdir="(d: string) => emit('update-workdir', d)"
                 @session-updated="(p) => emit('session-updated', p)"
                 @stop="emit('stop')" />
    </template>
  </div>
</template>
