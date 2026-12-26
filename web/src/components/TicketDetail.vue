<script setup lang="ts">
// TicketDetail.vue 工单详情：状态 + 契约 + 结果 + 事件流 + attempt 时间线。
// 群页（右侧信息栏 / 抽屉）与工单页（右栏）共用——一份详情逻辑只维护一处。
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { commandTicket, getTicket, postTicketThread, type TicketRow, type TicketEventRow, type TicketAttemptRow, type TicketThread } from '@/api/tickets'
import { ticketStatusMeta, formatTokens } from '@/utils/ticket'
import BotAvatar from '@/components/BotAvatar.vue'
import ResidentPanel from '@/components/ResidentPanel.vue'

const router = useRouter()

const props = defineProps<{
  ticketId: string
  /** 群成员名册（可选）：用来把执行 Bot 的 id 显示成名字与头像 */
  bots?: { id: string; name: string; avatar?: string }[]
}>()

const emit = defineEmits<{ (e: 'changed'): void }>()

const ticket = ref<TicketRow | null>(null)
const events = ref<TicketEventRow[]>([])
const attempts = ref<TicketAttemptRow[]>([])
const thread = ref<TicketThread>({ agent_id: '', directable: false })
const loading = ref(false)
const error = ref('')
const warn = ref('')

const statusMeta = computed(() => ticketStatusMeta(ticket.value?.status || ''))
const bot = computed(() => props.bots?.find((b) => b.id === ticket.value?.bot_id) || null)

async function load() {
  if (!props.ticketId) return
  loading.value = true
  error.value = ''
  warn.value = ''
  try {
    const res = await getTicket(props.ticketId)
    ticket.value = res.ticket
    events.value = res.events || []
    attempts.value = res.attempts || []
    thread.value = res.thread || { agent_id: '', directable: false }
    if (res.events_error || res.attempts_error) warn.value = res.events_error || res.attempts_error || ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
    ticket.value = null
  } finally {
    loading.value = false
  }
}

watch(() => props.ticketId, load, { immediate: true })
defineExpose({ reload: load })

// 验收操作（B5）：accept/return/cancel 都走 /tickets/:id/command —— 与群里
// /accept 同一条写路径（Gate → 状态机），所以页面上点"验收"和群里说话效果一致。
const acting = ref(false)
/** 常驻任务（S6）：展示状态面板而不是验收条——它没有"交付"这个动作。 */
const isResident = computed(() => ticket.value?.ticket_kind === 'resident')
const canAccept = computed(() => ticket.value?.status === 'pending_acceptance' && !isResident.value)
const canCancel = computed(() =>
  ['backlog', 'ready', 'assigned', 'running', 'waiting_human', 'awaiting_router', 'pending_acceptance', 'failed', 'blocked', 'discussing'].includes(
    ticket.value?.status || '',
  ),
)
// 讨论模式开关（D3）：running → discussing（Worker 只能只读+协作），discussing → running。
// 硬门在 tool.Registry，页面按钮只是同一命令的入口（与群里 /discuss /resume 等价）。
const canDiscuss = computed(() => ticket.value?.status === 'running')
const canResume = computed(() => ticket.value?.status === 'discussing')

async function act(command: 'accept' | 'return' | 'cancel' | 'discuss' | 'resume') {
  if (!ticket.value || acting.value) return
  let note = ''
  if (command === 'return') {
    try {
      const res = await ElMessageBox.prompt('退回原因（会进审计，也是下一轮返工的种子）', '退回返工', {
        confirmButtonText: '退回',
        cancelButtonText: '取消',
        inputPlaceholder: '例如：标题太宽、缺验收截图',
      })
      note = (res.value || '').trim()
      if (!note) {
        ElMessage.warning('退回必须写原因')
        return
      }
    } catch {
      return
    }
  }
  acting.value = true
  try {
    const res = await commandTicket(ticket.value.id, command, note)
    ElMessage.success(res.reply || '操作已完成')
    await load()
    emit('changed')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    acting.value = false
  }
}

// 线程内发言（D1）：投给这张单最近一次的执行 Bot。
// 运行中后端会直接进邮箱（下一轮生效）；已终态会复活它重跑一遍。
const threadText = ref('')
const sendingThread = ref(false)
async function sendThread() {
  const content = threadText.value.trim()
  if (!content || !ticket.value || sendingThread.value) return
  sendingThread.value = true
  try {
    const res = await postTicketThread(ticket.value.id, content)
    ElMessage.success(res.queued ? '它正在跑，消息已进邮箱（下一轮生效）' : 'Bot 已复活重跑')
    threadText.value = ''
    await load()
    emit('changed')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    sendingThread.value = false
  }
}

function fmtTime(s?: string): string {
  if (!s) return '-'
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return s
  return d.toLocaleString()
}

const EVENT_KIND_LABEL: Record<string, string> = {
  create: '开单',
  transition: '状态变更',
  assign: '派工',
  attempt: '执行',
  result: '回传结果',
  accept: '验收通过',
  reject: '驳回',
  cancel: '取消',
  error: '异常',
}
function eventLabel(kind: string): string {
  return EVENT_KIND_LABEL[kind] || kind
}
function detailText(detail: unknown): string {
  if (detail === null || detail === undefined || detail === '') return ''
  try {
    const s = typeof detail === 'string' ? detail : JSON.stringify(detail)
    return s.length > 320 ? s.slice(0, 320) + '…' : s
  } catch {
    return String(detail)
  }
}
const ATTEMPT_TYPE: Record<string, 'success' | 'warning' | 'info' | 'danger'> = {
  done: 'success',
  unverified: 'warning',
  failed: 'danger',
}
const ATTEMPT_LABEL: Record<string, string> = { done: '完成', unverified: '完成（未经机器验证）', failed: '失败', running: '进行中', cancelled: '已取消' }
</script>

<template>
  <div class="text-ink">
    <div v-if="loading" class="wb-empty">加载中…</div>
    <div v-else-if="error" class="wb-note wb-note-danger">{{ error }}</div>

    <template v-else-if="ticket">
      <!-- 头部：状态 + ID + 标题 -->
      <div class="flex items-center gap-2 flex-wrap">
        <el-tag size="small" :type="statusMeta.type">{{ statusMeta.label }}</el-tag>
        <span class="text-[11px] text-ink-3 font-mono">{{ ticket.id }}</span>
      </div>
      <h3 class="text-lg font-semibold tracking-tight mt-2 break-words leading-snug">{{ ticket.title || '工单详情' }}</h3>
      <p v-if="statusMeta.hint" class="text-xs text-ink-2 mt-1">{{ statusMeta.hint }}</p>
      <!-- 常驻任务：状态面板（在跑多久 / 捕获 / 上报 / 出错），不是验收条。
           常驻任务没有"交付"这个动作，跑着就是它的正常状态。 -->
      <div v-if="isResident" class="mt-3">
        <ResidentPanel :ticket="ticket" @changed="load" />
      </div>

      <!-- 归属联动：所属协作群 / 所属路由任务 -->
      <div v-if="ticket.group_id || ticket.session_id" class="mt-3 flex flex-wrap items-center gap-2 rounded border border-line bg-card px-3 py-2 text-[12px]">
        <span class="text-ink-3">归属：</span>
        <router-link
          v-if="ticket.group_id"
          :to="`/groups/${ticket.group_id}`"
          class="text-primary hover:underline"
          title="前往该子任务所属协作群"
        >协作群 {{ ticket.group_id.slice(0, 12) }} ›</router-link>
        <router-link
          v-if="ticket.session_id"
          :to="{ path: '/router', query: { session: ticket.session_id } }"
          class="text-primary hover:underline"
          title="前往发起该子任务的路由任务"
        >路由任务 ›</router-link>
        <router-link
          v-if="ticket.bot_id"
          :to="{ path: '/workers/chat', query: { bot: ticket.bot_id, ticket: ticket.id } }"
          class="text-ink-2 hover:text-primary ml-auto"
        >执行者对话 ›</router-link>
      </div>

      <!-- 操作条：待验收给"通过/退回"，在跑给"先讨论"，讨论中给"继续"，其余非终态给"取消" -->
      <div v-if="canAccept || canCancel || canDiscuss || canResume" class="mt-3 flex items-center gap-2 flex-wrap">
        <el-button v-if="canAccept" size="small" type="primary" :loading="acting" @click="act('accept')">验收通过</el-button>
        <el-button v-if="canAccept" size="small" :disabled="acting" @click="act('return')">退回返工</el-button>
        <el-button v-if="canDiscuss" size="small" :disabled="acting" @click="act('discuss')">先讨论</el-button>
        <el-button v-if="canResume" size="small" type="primary" :disabled="acting" @click="act('resume')">继续执行</el-button>
        <el-button v-if="canCancel" size="small" :disabled="acting" @click="act('cancel')">取消工单</el-button>
        <span class="text-[11px] text-ink-3">等同于在群里发 /accept、/return、/discuss、/resume、/stop、/cancel</span>
      </div>
      <div v-if="warn" class="wb-note wb-note-warning mt-3">历史读取不完整：{{ warn }}</div>

      <!-- 执行者 -->
      <div class="mt-4 flex items-center gap-2.5 rounded border border-line bg-sunken px-3 py-2.5">
        <BotAvatar v-if="bot || ticket.bot_id" :name="bot?.name || ticket.bot_id" :avatar="bot?.avatar" :size="28" />
        <div class="min-w-0">
          <div class="text-[11px] text-ink-3">执行 Bot</div>
          <div class="text-sm font-medium truncate">{{ bot?.name || ticket.bot_id || '未指派' }}</div>
        </div>
        <div class="ml-auto flex items-center gap-3 shrink-0">
          <div class="text-right">
            <div class="text-xs text-ink-2 tabular-nums">第 {{ ticket.attempt_no }} 次尝试</div>
            <div class="text-[11px] text-ink-3 tabular-nums">{{ formatTokens(ticket.spent_tokens) }} tokens</div>
          </div>
          <!-- 看这个 Worker 的对话（微信式履历流）。
               工单页本身是左右分栏，右侧只换内容不跳转；用户想“进入这个 Bot
               的对话”时，这里给一个明确的出口（2026-12-07 用户报）。 -->
          <button
            v-if="ticket.bot_id"
            type="button"
            class="wb-btn-ghost !h-7 !px-2.5 !text-[11.5px] shrink-0"
            @click="router.push({ path: '/workers/chat', query: { bot: ticket.bot_id, ticket: ticket.id } })"
          >
            查看对话 ›
          </button>
        </div>
      </div>

      <!-- 元信息：键值网格 -->
      <div class="mt-4 grid grid-cols-2 gap-x-6 gap-y-1">
        <div class="wb-kv"><span class="wb-kv-key">目录</span><span class="wb-kv-val font-mono truncate" :title="ticket.work_dir">{{ ticket.work_dir || '-' }}</span></div>
        <div class="wb-kv"><span class="wb-kv-key">创建</span><span class="wb-kv-val tabular-nums">{{ fmtTime(ticket.created_at) }}</span></div>
        <div class="wb-kv"><span class="wb-kv-key">预算</span><span class="wb-kv-val tabular-nums">{{ ticket.budget_tokens ? formatTokens(ticket.budget_tokens) + ' tokens' : '不限' }}</span></div>
        <div class="wb-kv"><span class="wb-kv-key">优先级</span><span class="wb-kv-val">{{ ticket.priority || '默认' }}</span></div>
        <div v-if="ticket.waiting_on" class="wb-kv col-span-2"><span class="wb-kv-key">在等</span><span class="wb-kv-val">{{ ticket.waiting_on }}</span></div>
        <div v-if="ticket.risk" class="wb-kv col-span-2"><span class="wb-kv-key">风险</span><span class="wb-kv-val">{{ ticket.risk }}</span></div>
      </div>

      <section class="wb-section mt-5">
        <div class="wb-section-title">目标</div>
        <div class="whitespace-pre-wrap break-words rounded border border-line bg-sunken px-3 py-2 text-xs leading-relaxed">{{ ticket.goal || '-' }}</div>
      </section>

      <section class="wb-section">
        <div class="wb-section-title">验收标准</div>
        <div class="whitespace-pre-wrap break-words rounded border border-line bg-sunken px-3 py-2 text-xs leading-relaxed">{{ ticket.acceptance || '-' }}</div>
      </section>

      <section v-if="ticket.last_error" class="wb-section">
        <div class="wb-section-title !text-danger">最近错误</div>
        <div class="whitespace-pre-wrap break-words rounded border border-line bg-danger-soft px-3 py-2 text-xs leading-relaxed text-danger">{{ ticket.last_error }}</div>
      </section>

      <section class="wb-section mt-5">
        <div class="wb-section-title">给执行 Bot 留言</div>
        <div v-if="!thread.directable" class="text-xs text-ink-3">这张单还没有执行记录，没有可留言的 Bot。</div>
        <template v-else>
          <div class="text-[11px] text-ink-3 mb-1.5 font-mono truncate" :title="thread.agent_id">执行者 {{ thread.agent_id }}</div>
          <textarea
            v-model="threadText"
            rows="2"
            class="w-full rounded border border-line bg-card px-2.5 py-1.5 text-xs leading-relaxed resize-y focus:outline-none focus:border-primary"
            placeholder="例如：数字不对，重数一遍；或补充一条要求（它正在跑就会在下一轮生效）"
            @keydown.enter.exact.prevent="sendThread"
          />
          <div class="mt-1.5 flex justify-end">
            <el-button size="small" type="primary" :loading="sendingThread" :disabled="!threadText.trim()" @click="sendThread">发出</el-button>
          </div>
        </template>
      </section>

      <section class="wb-section mt-5">
        <div class="wb-section-title">执行记录（{{ attempts.length }}）</div>
        <div v-if="!attempts.length" class="text-xs text-ink-3">还没有执行记录。</div>
        <div v-for="a in attempts" :key="a.id" class="rounded border border-line px-3 py-2.5 mb-2 text-xs">
          <div class="flex items-center gap-2 flex-wrap">
            <el-tag size="small" :type="ATTEMPT_TYPE[a.status] || 'info'">第 {{ a.attempt_no }} 次 · {{ ATTEMPT_LABEL[a.status] || a.status }}</el-tag>
            <span class="text-ink-3 tabular-nums">{{ fmtTime(a.started_at) }}<template v-if="a.finished_at"> → {{ fmtTime(a.finished_at) }}</template></span>
          </div>
          <div v-if="a.result_summary" class="mt-2 whitespace-pre-wrap break-words rounded border border-line bg-sunken px-2.5 py-1.5 leading-relaxed">{{ a.result_summary }}</div>
          <div v-if="a.spent_tokens" class="mt-1.5 text-ink-3 tabular-nums">花费 {{ formatTokens(a.spent_tokens) }} tokens</div>
        </div>
      </section>

      <section class="wb-section mt-5">
        <div class="wb-section-title">事件流（{{ events.length }}）</div>
        <div v-if="!events.length" class="text-xs text-ink-3">还没有事件。</div>
        <el-timeline v-else>
          <el-timeline-item v-for="e in events" :key="e.id" :timestamp="fmtTime(e.created_at)" placement="top" size="normal">
            <div class="flex items-center gap-2 flex-wrap text-xs">
              <span class="font-medium">{{ eventLabel(e.kind) }}</span>
              <span v-if="e.from_status || e.to_status" class="text-ink-2 font-mono">{{ e.from_status || '—' }} → {{ e.to_status || '—' }}</span>
              <span v-if="e.actor_type" class="text-ink-3">{{ e.actor_type }}{{ e.actor_id ? ':' + e.actor_id : '' }}</span>
            </div>
            <pre v-if="detailText(e.detail)" class="whitespace-pre-wrap break-words rounded border border-line bg-sunken px-2.5 py-1.5 mt-1 text-[11px] text-ink-2">{{ detailText(e.detail) }}</pre>
          </el-timeline-item>
        </el-timeline>
      </section>
    </template>
  </div>
</template>
