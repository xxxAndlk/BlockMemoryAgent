<script setup lang="ts">
// TicketDetail.vue 工单详情：状态 + 契约 + 结果 + 事件流 + attempt 时间线。
// 群页（右侧信息栏 / 抽屉）与工单页（右栏）共用——一份详情逻辑只维护一处。
import { computed, ref, watch } from 'vue'
import { getTicket, type TicketRow, type TicketEventRow, type TicketAttemptRow } from '@/api/tickets'
import { ticketStatusMeta, formatTokens } from '@/utils/ticket'
import BotAvatar from '@/components/BotAvatar.vue'

const props = defineProps<{
  ticketId: string
  /** 群成员名册（可选）：用来把执行 Bot 的 id 显示成名字与头像 */
  bots?: { id: string; name: string; avatar?: string }[]
}>()

const ticket = ref<TicketRow | null>(null)
const events = ref<TicketEventRow[]>([])
const attempts = ref<TicketAttemptRow[]>([])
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
    <div v-if="loading" class="text-center text-sm text-ink-2 py-10">加载中…</div>
    <div v-else-if="error" class="rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-xs text-red-500">{{ error }}</div>

    <template v-else-if="ticket">
      <div class="flex items-start gap-1.5 flex-wrap">
        <el-tag size="small" :type="statusMeta.type" effect="light" round>{{ statusMeta.label }}</el-tag>
        <span class="text-[11px] text-ink-3 font-mono">{{ ticket.id }}</span>
      </div>
      <h3 class="text-base font-bold mt-2 break-words leading-snug">{{ ticket.title || '工单详情' }}</h3>
      <p v-if="statusMeta.hint" class="text-xs text-ink-2 mt-1">{{ statusMeta.hint }}</p>
      <div v-if="warn" class="mt-2 text-[11px] text-amber-600 dark:text-amber-400">历史读取不完整：{{ warn }}</div>

      <!-- 执行者 -->
      <div class="mt-3 flex items-center gap-2 rounded-lg bg-page border border-line px-3 py-2">
        <BotAvatar v-if="bot || ticket.bot_id" :name="bot?.name || ticket.bot_id" :avatar="bot?.avatar" :size="28" />
        <div class="min-w-0">
          <div class="text-xs text-ink-2">执行 Bot</div>
          <div class="text-sm font-medium truncate">{{ bot?.name || ticket.bot_id || '未指派' }}</div>
        </div>
        <div class="ml-auto text-right">
          <div class="text-xs text-ink-2">第 {{ ticket.attempt_no }} 次尝试</div>
          <div class="text-[11px] text-ink-3">{{ formatTokens(ticket.spent_tokens) }} tokens</div>
        </div>
      </div>

      <div class="mt-3 grid grid-cols-2 gap-x-4 gap-y-1.5 text-xs">
        <div class="truncate" :title="ticket.work_dir"><span class="text-ink-2">目录：</span><span class="font-mono">{{ ticket.work_dir || '-' }}</span></div>
        <div><span class="text-ink-2">创建：</span>{{ fmtTime(ticket.created_at) }}</div>
        <div><span class="text-ink-2">预算：</span>{{ ticket.budget_tokens ? formatTokens(ticket.budget_tokens) + ' tokens' : '不限' }}</div>
        <div><span class="text-ink-2">优先级：</span>{{ ticket.priority || '默认' }}</div>
        <div v-if="ticket.waiting_on" class="col-span-2"><span class="text-ink-2">在等：</span>{{ ticket.waiting_on }}</div>
        <div v-if="ticket.risk" class="col-span-2"><span class="text-ink-2">风险：</span>{{ ticket.risk }}</div>
      </div>

      <section class="mt-4">
        <h4 class="text-xs font-bold text-ink-2 mb-1">目标</h4>
        <div class="whitespace-pre-wrap break-words rounded-lg bg-page border border-line px-3 py-2 text-xs leading-relaxed">{{ ticket.goal || '-' }}</div>
      </section>
      <section class="mt-3">
        <h4 class="text-xs font-bold text-ink-2 mb-1">验收标准</h4>
        <div class="whitespace-pre-wrap break-words rounded-lg bg-page border border-line px-3 py-2 text-xs leading-relaxed">{{ ticket.acceptance || '-' }}</div>
      </section>
      <section v-if="ticket.last_error" class="mt-3 rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2">
        <h4 class="text-xs font-bold text-red-500 mb-1">最近错误</h4>
        <div class="whitespace-pre-wrap break-words text-xs text-red-500">{{ ticket.last_error }}</div>
      </section>

      <section class="mt-4">
        <h4 class="text-xs font-bold text-ink-2 mb-2">执行记录（{{ attempts.length }}）</h4>
        <div v-if="!attempts.length" class="text-xs text-ink-2">还没有执行记录。</div>
        <div v-for="a in attempts" :key="a.id" class="rounded-lg border border-line px-3 py-2 mb-2 text-xs">
          <div class="flex items-center gap-2 flex-wrap">
            <el-tag size="small" effect="plain" round :type="ATTEMPT_TYPE[a.status] || 'info'">第 {{ a.attempt_no }} 次 · {{ ATTEMPT_LABEL[a.status] || a.status }}</el-tag>
            <span class="text-ink-3">{{ fmtTime(a.started_at) }}<template v-if="a.finished_at"> → {{ fmtTime(a.finished_at) }}</template></span>
          </div>
          <div v-if="a.result_summary" class="mt-2 whitespace-pre-wrap break-words rounded bg-page border border-line px-2 py-1.5">{{ a.result_summary }}</div>
          <div v-if="a.spent_tokens" class="mt-1 text-ink-3">花费 {{ formatTokens(a.spent_tokens) }} tokens</div>
        </div>
      </section>

      <section class="mt-4">
        <h4 class="text-xs font-bold text-ink-2 mb-2">事件流（{{ events.length }}）</h4>
        <div v-if="!events.length" class="text-xs text-ink-2">还没有事件。</div>
        <el-timeline v-else>
          <el-timeline-item v-for="e in events" :key="e.id" :timestamp="fmtTime(e.created_at)" placement="top" size="normal">
            <div class="flex items-center gap-2 flex-wrap text-xs">
              <span class="font-bold">{{ eventLabel(e.kind) }}</span>
              <span v-if="e.from_status || e.to_status" class="text-ink-2 font-mono">{{ e.from_status || '—' }} → {{ e.to_status || '—' }}</span>
              <span v-if="e.actor_type" class="text-ink-3">{{ e.actor_type }}{{ e.actor_id ? ':' + e.actor_id : '' }}</span>
            </div>
            <pre v-if="detailText(e.detail)" class="whitespace-pre-wrap break-words rounded bg-page border border-line px-2 py-1 mt-1 text-[11px] text-ink-2">{{ detailText(e.detail) }}</pre>
          </el-timeline-item>
        </el-timeline>
      </section>
    </template>
  </div>
</template>
