<script setup lang="ts">
// TicketDrawer.vue 工单详情抽屉：状态 + 契约 + 结果 + 事件流 + attempt 时间线。
// 群页与工单页共用——一份详情逻辑只维护一处。
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  getTicket,
  type TicketRow,
  type TicketEventRow,
  type TicketAttemptRow,
} from '@/api/tickets'
import { ticketStatusMeta, formatTokens } from '@/utils/ticket'

const props = defineProps<{
  visible: boolean
  ticketId: string
}>()
const emit = defineEmits<{ 'update:visible': [boolean] }>()

const ticket = ref<TicketRow | null>(null)
const events = ref<TicketEventRow[]>([])
const attempts = ref<TicketAttemptRow[]>([])
const loading = ref(false)
const error = ref('')

const statusMeta = computed(() => ticketStatusMeta(ticket.value?.status || ''))

async function load() {
  if (!props.ticketId) return
  loading.value = true
  error.value = ''
  try {
    const res = await getTicket(props.ticketId)
    ticket.value = res.ticket
    events.value = res.events || []
    attempts.value = res.attempts || []
    if (res.events_error || res.attempts_error) {
      ElMessage.warning('工单历史读取不完整：' + (res.events_error || res.attempts_error))
    }
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
    ticket.value = null
  } finally {
    loading.value = false
  }
}

watch(
  () => [props.visible, props.ticketId],
  ([visible]) => {
    if (visible) load()
  },
)

function onVisibleChange(v: boolean) {
  emit('update:visible', v)
}

function fmtTime(s?: string): string {
  if (!s) return '-'
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return s
  return d.toLocaleString()
}

/** 事件 kind 的中文口径（未知回退原始值）。 */
const EVENT_KIND_LABEL: Record<string, string> = {
  create: '开单',
  transition: '状态变更',
  assign: '派工',
  attempt: '执行',
  result: '回传结果',
  accept: '验收通过',
  reject: '验收驳回',
  cancel: '取消',
  error: '异常',
}
function eventLabel(kind: string): string {
  return EVENT_KIND_LABEL[kind] || kind
}

/** 事件 detail 摘要（JSON 原样展示，长串截断只影响展示不影响数据）。 */
function detailText(detail: unknown): string {
  if (detail === null || detail === undefined || detail === '') return ''
  try {
    const s = typeof detail === 'string' ? detail : JSON.stringify(detail)
    return s.length > 320 ? s.slice(0, 320) + '…' : s
  } catch {
    return String(detail)
  }
}
</script>

<template>
  <el-drawer
    :model-value="visible"
    size="620px"
    :with-header="false"
    @update:model-value="onVisibleChange"
  >
    <div class="h-full flex flex-col text-ink">
      <div class="px-5 py-4 border-b border-line shrink-0">
        <div class="flex items-start gap-2">
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2 flex-wrap">
              <el-tag size="small" :type="statusMeta.type" effect="plain">{{ statusMeta.label }}</el-tag>
              <span class="text-[11px] text-ink-2 font-mono">{{ ticket?.id || ticketId }}</span>
            </div>
            <h3 class="text-base font-bold mt-1 break-words">{{ ticket?.title || '工单详情' }}</h3>
            <p v-if="statusMeta.hint" class="text-xs text-ink-2 mt-0.5">{{ statusMeta.hint }}</p>
          </div>
          <el-button text @click="onVisibleChange(false)">关闭</el-button>
        </div>
      </div>

      <div class="flex-1 overflow-y-auto px-5 py-4 space-y-4">
        <div v-if="loading" class="text-center text-sm text-ink-2 py-10">加载中…</div>
        <div v-else-if="error" class="rounded border border-red-500/30 bg-red-500/10 px-3 py-2 text-xs text-red-500">
          {{ error }}
        </div>

        <template v-else-if="ticket">
          <!-- 关键字段 -->
          <div class="grid grid-cols-2 gap-x-4 gap-y-2 text-xs">
            <div><span class="text-ink-2">执行 Bot：</span><span class="font-mono">{{ ticket.bot_id || '未指派' }}</span></div>
            <div><span class="text-ink-2">所属群：</span><span class="font-mono">{{ ticket.group_id || '-' }}</span></div>
            <div class="col-span-2"><span class="text-ink-2">工作目录：</span><span class="font-mono break-all">{{ ticket.work_dir || '-' }}</span></div>
            <div><span class="text-ink-2">尝试次数：</span>{{ ticket.attempt_no }}</div>
            <div><span class="text-ink-2">花费：</span>{{ formatTokens(ticket.spent_tokens) }} tokens</div>
            <div><span class="text-ink-2">预算：</span>{{ ticket.budget_tokens ? formatTokens(ticket.budget_tokens) + ' tokens' : '不限' }}</div>
            <div><span class="text-ink-2">优先级：</span>{{ ticket.priority }}</div>
            <div v-if="ticket.waiting_on"><span class="text-ink-2">在等：</span>{{ ticket.waiting_on }}</div>
            <div v-if="ticket.risk"><span class="text-ink-2">风险：</span>{{ ticket.risk }}</div>
            <div><span class="text-ink-2">创建：</span>{{ fmtTime(ticket.created_at) }}</div>
            <div><span class="text-ink-2">更新：</span>{{ fmtTime(ticket.updated_at) }}</div>
          </div>

          <div>
            <h4 class="text-xs font-bold text-ink-2 mb-1">目标</h4>
            <pre class="whitespace-pre-wrap break-words rounded bg-page border border-line px-3 py-2 text-xs leading-relaxed">{{ ticket.goal || '-' }}</pre>
          </div>
          <div>
            <h4 class="text-xs font-bold text-ink-2 mb-1">验收标准</h4>
            <pre class="whitespace-pre-wrap break-words rounded bg-page border border-line px-3 py-2 text-xs leading-relaxed">{{ ticket.acceptance || '-' }}</pre>
          </div>
          <div v-if="ticket.last_error" class="rounded border border-red-500/30 bg-red-500/10 px-3 py-2">
            <h4 class="text-xs font-bold text-red-500 mb-1">最近错误</h4>
            <pre class="whitespace-pre-wrap break-words text-xs text-red-500">{{ ticket.last_error }}</pre>
          </div>

          <!-- attempt 时间线 -->
          <div>
            <h4 class="text-xs font-bold text-ink-2 mb-2">执行记录（{{ attempts.length }}）</h4>
            <div v-if="!attempts.length" class="text-xs text-ink-2">还没有执行记录。</div>
            <div v-for="a in attempts" :key="a.id" class="rounded border border-line px-3 py-2 mb-2 text-xs">
              <div class="flex items-center gap-2 flex-wrap">
                <el-tag size="small" effect="plain" :type="a.status === 'done' ? 'success' : a.status === 'unverified' ? 'warning' : 'info'">
                  第 {{ a.attempt_no }} 次 · {{ a.status }}
                </el-tag>
                <span class="font-mono text-ink-2">{{ a.bot_id }}</span>
                <span class="text-ink-2 ml-auto">{{ fmtTime(a.started_at) }} → {{ fmtTime(a.finished_at) }}</span>
              </div>
              <div v-if="a.result_summary" class="mt-2 whitespace-pre-wrap break-words rounded bg-page border border-line px-2 py-1.5">{{ a.result_summary }}</div>
              <div v-if="a.spent_tokens" class="mt-1 text-ink-2">花费 {{ formatTokens(a.spent_tokens) }} tokens</div>
            </div>
          </div>

          <!-- 事件流 -->
          <div>
            <h4 class="text-xs font-bold text-ink-2 mb-2">事件流（{{ events.length }}）</h4>
            <div v-if="!events.length" class="text-xs text-ink-2">还没有事件。</div>
            <div v-for="e in events" :key="e.id" class="flex gap-2 text-xs mb-2">
              <span class="text-ink-2 font-mono shrink-0">#{{ e.seq }}</span>
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-2 flex-wrap">
                  <span class="font-bold">{{ eventLabel(e.kind) }}</span>
                  <span v-if="e.from_status || e.to_status" class="text-ink-2 font-mono">
                    {{ e.from_status || '—' }} → {{ e.to_status || '—' }}
                  </span>
                  <span v-if="e.actor_type" class="text-ink-2">{{ e.actor_type }}{{ e.actor_id ? ':' + e.actor_id : '' }}</span>
                  <span class="text-ink-2 ml-auto shrink-0">{{ fmtTime(e.created_at) }}</span>
                </div>
                <pre v-if="detailText(e.detail)" class="whitespace-pre-wrap break-words rounded bg-page border border-line px-2 py-1 mt-1 text-[11px] text-ink-2">{{ detailText(e.detail) }}</pre>
              </div>
            </div>
          </div>
        </template>
      </div>
    </div>
  </el-drawer>
</template>
