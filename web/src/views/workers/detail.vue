<script setup lang="ts">
// Worker 详情页（S2，2026-12-06）。
//
// 这是「主界面只显示路由一句话」的另一半：Worker 的完整报告、过程、对话、历史都在这里。
// 进入方式：报告卡的「前往详细报告 ›」，或侧栏「花名册 → 点某个人」。
//
// 三块内容按设计图 D 屏（Worker详情）与 F 屏（常驻任务）：
//   1. 头：头像 / 名字 / 领域 / 项目切换
//   2. 当前任务：完整报告（Markdown）+ 跟它说话
//   3. 历史任务
//
// 为什么不做「一个 Worker 一个独立对话页」：Worker 的作用域是 (bot_id, project_key)，
// 一个 Worker 在不同项目上有不同上下文与报告。所以项目切换是页面级的状态，
// 不是导航层级。
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { listBots, type BotSpec } from '@/api/bots'
import { getTicket, listTickets, type TicketRow } from '@/api/tickets'
import { ticketStatusMeta } from '@/utils/ticket'
import BotAvatar from '@/components/BotAvatar.vue'
import TicketDetail from '@/components/TicketDetail.vue'

const route = useRoute()
const router = useRouter()

const botId = computed(() => String(route.query.bot || ''))
const ticketId = computed(() => String(route.query.ticket || ''))

const bots = ref<BotSpec[]>([])
const bot = computed(() => bots.value.find((b) => b.id === displayBotId.value) || null)
const tickets = ref<TicketRow[]>([])
const loading = ref(false)
const error = ref('')

/** 当前选中的项目（= project_key）。空串表示「无工作目录」的那一组。 */
const projectKey = ref('')

const directTicket = ref<TicketRow | null>(null)
const displayBotId = computed(() => botId.value || directTicket.value?.bot_id || '')

const activeTicket = computed(() =>
  tickets.value.find((t) => t.id === ticketId.value)
  || (directTicket.value && directTicket.value.id === ticketId.value ? directTicket.value : null)
  || tickets.value.find((t) => t.status === 'running')
  || null,
)

/** 这个 Worker 涉及的项目（去重；空 project_key 用 ∅ 展示）。 */
const projects = computed(() => {
  const seen = new Map<string, number>()
  for (const t of tickets.value) {
    const k = t.project_key || ''
    seen.set(k, (seen.get(k) || 0) + 1)
  }
  return Array.from(seen.entries()).map(([key, count]) => ({
    key,
    label: key ? shortDir(key) : '无工作目录',
    count,
  }))
})

/** 项目路径太长：只显示末两段（D:\proj\api → proj/api）。 */
function shortDir(p: string) {
  const parts = p.replace(/\\/g, '/').split('/').filter(Boolean)
  return parts.slice(-2).join('/') || p
}

/** 按项目过滤后的任务（空 projectKey 是真实分组，不是"全部"）。 */
const filteredTickets = computed(() =>
  tickets.value.filter((t) => (t.project_key || '') === projectKey.value),
)

const history = computed(() => filteredTickets.value.filter((t) => t.id !== activeTicket.value?.id))

async function load() {
  loading.value = true
  error.value = ''
  try {
    // 报告卡跳转可能只带 ticket 没带 bot：先用 ticket 接口反查 bot_id。
    let bid = botId.value
    directTicket.value = null
    if (ticketId.value) {
      try {
        const one = await getTicket(ticketId.value)
        directTicket.value = one.ticket || null
        if (!bid) bid = String(one.ticket?.bot_id || '')
      } catch { /* 下面按列表兜底 */ }
    }
    const [b, t] = await Promise.all([
      listBots().catch(() => ({ bots: [] as BotSpec[], count: 0 })),
      bid ? listTickets({ bot: bid, limit: 100 }).catch(() => ({ tickets: [] })) : Promise.resolve({ tickets: [] as TicketRow[] }),
    ])
    bots.value = b.bots || []
    tickets.value = t.tickets || []
    // 首次进入且 URL 带了 ticket：自动切到那张单所在的项目。
    if (!projectKey.value && ticketId.value) {
      const tk = activeTicket.value
      if (tk) projectKey.value = tk.project_key || ''
    }
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

watch([botId, ticketId], load, { immediate: true })

function switchProject(key: string) {
  projectKey.value = key
  // 切项目时清掉 ticket 参数，否则详情会停留在另一个项目的单上。
  router.replace({ path: '/workers/detail', query: { bot: botId.value } })
}

function openTicket(t: TicketRow) {
  router.replace({ path: '/workers/detail', query: { bot: botId.value, ticket: t.id } })
}
</script>

<template>
  <div class="h-full overflow-y-auto">
    <!-- 面包屑：告诉用户"你在哪个人下面" -->
    <div class="px-6 py-2 border-b border-line bg-card/50 text-2xs text-ink-3">
      <span class="hover:text-ink-2 cursor-pointer" @click="router.push('/bots')">花名册</span>
      <span class="mx-1">/</span>
      <span class="text-ink-2">{{ bot?.name || displayBotId || 'Worker' }}</span>
    </div>

    <div v-if="error" class="p-6">
      <el-alert type="error" :title="error" :closable="false" />
    </div>

    <div v-else-if="!botId && !ticketId" class="p-6 text-ink-2 text-sm">
      从「花名册」选一个 Worker，或从对话栏的报告卡点「前往详细报告」。
    </div>

    <div v-else class="p-6 space-y-5 max-w-[1100px]">
      <!-- ===== 头 ===== -->
      <div class="flex items-start gap-4">
        <BotAvatar :name="bot?.name || displayBotId" :avatar="bot?.avatar" :size="48" />
        <div class="min-w-0 flex-1">
          <div class="flex items-center gap-2">
            <h1 class="text-xl font-semibold text-ink truncate">{{ bot?.name || displayBotId }}</h1>
            <span
              v-if="activeTicket && ['running', 'assigned'].includes(activeTicket.status)"
              class="text-2xs px-1.5 py-0.5 rounded bg-primary-soft text-primary shrink-0"
            >
              执行中
            </span>
          </div>
          <div v-if="bot?.duties" class="text-sm text-ink-2 mt-0.5 line-clamp-2" :title="bot.duties">
            {{ bot.duties }}
          </div>
          <!-- 项目切换：同一 Worker 在不同项目上有不同上下文与报告 -->
          <div v-if="projects.length" class="flex items-center gap-1.5 mt-2 flex-wrap">
            <span class="text-2xs text-ink-3">项目</span>
            <button
              v-for="p in projects"
              :key="p.key"
              type="button"
              class="text-2xs px-2 py-0.5 rounded border transition-colors"
              :class="p.key === projectKey
                ? 'border-primary text-primary bg-primary-soft'
                : 'border-line text-ink-2 hover:border-line-strong'"
              @click="switchProject(p.key)"
            >
              {{ p.label }}
              <span class="text-ink-3 ml-0.5">{{ p.count }}</span>
            </button>
          </div>
        </div>
      </div>

      <!-- ===== 当前任务（完整报告 + 跟它说话 + 历史） ===== -->
      <div v-if="activeTicket">
        <TicketDetail :ticket-id="activeTicket.id" :bots="bots" @changed="load" />
      </div>
      <div v-else class="rounded-card border border-line bg-card p-8 text-center text-ink-2 text-sm">
        这个项目下还没有任务。
      </div>

      <!-- ===== 历史任务 ===== -->
      <div v-if="history.length" class="rounded-card border border-line bg-card overflow-hidden">
        <div class="px-4 py-2 border-b border-line text-sm font-medium text-ink">历史任务</div>
        <button
          v-for="t in history"
          :key="t.id"
          type="button"
          class="w-full flex items-center gap-3 px-4 py-2 text-left hover:bg-hover transition-colors border-b border-line last:border-0"
          @click="openTicket(t)"
        >
          <span
            class="w-1.5 h-1.5 rounded-full shrink-0"
            :class="ticketStatusMeta(t.status).type === 'success' ? 'bg-emerald-500'
              : ticketStatusMeta(t.status).type === 'warning' ? 'bg-amber-500'
              : ticketStatusMeta(t.status).type === 'danger' ? 'bg-rose-500' : 'bg-primary'"
          />
          <span class="text-sm text-ink truncate flex-1">{{ t.title }}</span>
          <span class="text-2xs text-ink-3 shrink-0">{{ ticketStatusMeta(t.status).label }}</span>
          <span class="text-2xs text-ink-3 shrink-0 w-16 text-right">{{ (t.created_at || '').slice(5, 10) }}</span>
        </button>
      </div>
    </div>
  </div>
</template>
