<script setup lang="ts">
// 全部任务（设计图 H 屏，2026-12-21 按图重做）。
//
// 旧版是「左列表 + 右详情」的双栏工作台；设计图要的是**全宽任务表**：
// 一行一单，任务 / Worker / 状态 / 形态 / 工作目录 / 更新时间。
// 详情不丢：点行从右侧抽屉打开 TicketDetail，验收/退回/取消仍在抽屉里操作。
//
// 数据口径：
//   - 工单 GET /api/tickets?limit=200（当前规模足够；超出时按已加载数据展示）
//   - Worker 名从 /api/bots 映射；工单已删除/归档的 Bot 回落显示 bot_id
//   - 「形态」= ticket_kind=resident ? 常驻 : 一次性
//   - 工作目录为空 = 无工作目录（合法状态，不是缺失）
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import type { TicketRow } from '@/api/tickets'
import { listTickets } from '@/api/tickets'
import { listBots, type BotSpec } from '@/api/bots'
import { ticketStatusMeta } from '@/utils/ticket'
import { fmtRelative } from '@/utils/date'
import PageHead from '@/components/PageHead.vue'
import TicketDetail from '@/components/TicketDetail.vue'

const route = useRoute()
const router = useRouter()

const tickets = ref<TicketRow[]>([])
const bots = ref<BotSpec[]>([])
const loading = ref(false)
const keyword = ref('')
const tab = ref<'all' | 'active' | 'pending' | 'done' | 'resident'>('all')
const selectedId = ref<string>((route.query.ticket as string) || '')

const TAB_OPTIONS = [
  { key: 'all', label: '全部' },
  { key: 'active', label: '执行中' },
  { key: 'pending', label: '待验收' },
  { key: 'done', label: '已完成' },
  { key: 'resident', label: '常驻' },
] as const

const ACTIVE = ['open', 'ready', 'assigned', 'running', 'discussing', 'awaiting_router', 'waiting_human', 'blocked']

const botMap = computed(() => new Map(bots.value.map((b) => [b.id, b])))

/** 每个分段的条数（与筛选共用一套口径，避免 tab 数字和列表对不上）。 */
function matchTab(t: TicketRow, key: typeof tab.value): boolean {
  switch (key) {
    case 'active': return ACTIVE.includes(t.status)
    case 'pending': return t.status === 'pending_acceptance'
    case 'done': return t.status === 'done'
    case 'resident': return t.ticket_kind === 'resident'
    default: return true
  }
}

const counts = computed(() => {
  const c: Record<string, number> = { all: tickets.value.length }
  for (const opt of TAB_OPTIONS) {
    if (opt.key === 'all') continue
    c[opt.key] = tickets.value.filter((t) => matchTab(t, opt.key)).length
  }
  return c
})

const shown = computed(() => {
  let arr = [...tickets.value].sort((a, b) => (a.updated_at < b.updated_at ? 1 : -1))
  arr = arr.filter((t) => matchTab(t, tab.value))
  const k = keyword.value.trim().toLowerCase()
  if (k) {
    arr = arr.filter((t) =>
      (t.title || '').toLowerCase().includes(k) ||
      (t.goal || '').toLowerCase().includes(k) ||
      (t.work_dir || '').toLowerCase().includes(k),
    )
  }
  return arr
})

const current = computed(() => tickets.value.find((t) => t.id === selectedId.value) || null)
const drawerOpen = computed({
  get: () => !!selectedId.value,
  set: (v: boolean) => { if (!v) closeDetail() },
})

async function load(silent = false) {
  if (!silent) loading.value = true
  try {
    tickets.value = (await listTickets({ limit: 200 })).tickets || []
  } catch {
    if (!silent) tickets.value = []
  } finally {
    if (!silent) loading.value = false
  }
}

function openDetail(t: TicketRow) {
  selectedId.value = t.id
  void router.replace({ query: { ...route.query, ticket: t.id } })
}

function closeDetail() {
  selectedId.value = ''
  const q = { ...route.query }
  delete q.ticket
  void router.replace({ query: q })
}

function botName(id: string): string {
  return botMap.value.get(id)?.name || (id || '未指派')
}

function dirLabel(dir: string): string {
  return dir || '无工作目录'
}

/** 状态点色：执行中蓝、等人/待验收琥珀、完成绿、失败红、其余灰。 */
function statusDot(status: string): string {
  if (['assigned', 'running', 'discussing'].includes(status)) return 'wb-dot wb-dot-primary animate-pulse'
  if (['pending_acceptance', 'waiting_human', 'awaiting_router', 'blocked', 'ready', 'open'].includes(status)) return 'wb-dot wb-dot-warning'
  if (status === 'done') return 'wb-dot wb-dot-success'
  if (status === 'failed') return 'wb-dot wb-dot-danger'
  return 'wb-dot'
}

function formLabel(t: TicketRow): string {
  return t.ticket_kind === 'resident' ? '常驻' : '一次性'
}

function rowTitle(t: TicketRow): string {
  return t.title || (t.goal || '').split('\n')[0] || '（无标题）'
}

// 有在跑的工单才 6s 轮询；抽屉开着时也轮询（详情里的验收/返回要跟上）。
let timer: ReturnType<typeof setInterval> | null = null
onMounted(async () => {
  await load()
  try { bots.value = (await listBots()).bots || [] } catch { bots.value = [] }
  timer = setInterval(() => {
    if (selectedId.value || tickets.value.some((t) => ['assigned', 'running', 'discussing', 'awaiting_router'].includes(t.status))) {
      void load(true)
    }
  }, 6000)
})
onUnmounted(() => { if (timer) clearInterval(timer) })

// 外部改 URL（前进/后退）时同步抽屉；不存在的 id 自动清掉。
watch(() => route.query.ticket, (v) => {
  const id = typeof v === 'string' ? v : ''
  if (id !== selectedId.value) selectedId.value = id
})
watch(tickets, () => {
  if (selectedId.value && !tickets.value.some((t) => t.id === selectedId.value)) {
    // 刚删掉/刚加载完时不在列表里：保留 id 让用户看到空态，不静默跳走
  }
})

function onDetailChanged() {
  void load(true)
  ElMessage.success('任务状态已更新')
}
</script>

<template>
  <div class="wb-bleed min-h-0 overflow-y-auto bg-page p-5 text-ink">
    <PageHead
      title="全部任务"
      desc="一次性任务 + 常驻任务 · 状态由 Worker 回执驱动"
    >
      <template #actions>
        <button type="button" class="wb-btn-ghost" :disabled="loading" @click="load()">
          <el-icon :class="{ 'animate-spin': loading }"><Refresh /></el-icon>
          刷新
        </button>
      </template>
    </PageHead>

    <!-- 工具条：搜索 + 分段 + 总数 -->
    <div class="mb-3 flex flex-wrap items-center gap-3">
      <div class="w-[300px] max-w-full">
        <el-input v-model="keyword" clearable placeholder="搜标题 / 目标 / 目录">
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
      </div>
      <div class="wb-seg">
        <button
          v-for="o in TAB_OPTIONS"
          :key="o.key"
          type="button"
          class="wb-seg-item"
          :class="{ 'wb-seg-item-on': tab === o.key }"
          @click="tab = o.key"
        >
          {{ o.label }}
          <span v-if="counts[o.key]" class="wb-seg-count">{{ counts[o.key] }}</span>
        </button>
      </div>
      <div class="ml-auto text-xs text-ink-3 tabular-nums">共 {{ shown.length }} 个任务</div>
    </div>

    <section class="wb-panel overflow-hidden" v-loading="loading">
      <div class="overflow-x-auto">
        <table class="wb-table min-w-[980px]">
          <colgroup>
            <col style="width: 34%" />
            <col style="width: 16%" />
            <col style="width: 14%" />
            <col style="width: 9%" />
            <col style="width: 17%" />
            <col style="width: 10%" />
          </colgroup>
          <thead>
            <tr>
              <th>任务</th>
              <th>Worker</th>
              <th>状态</th>
              <th>形态</th>
              <th>工作目录</th>
              <th class="text-right">更新</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="t in shown" :key="t.id" class="cursor-pointer" @click="openDetail(t)">
              <td>
                <div class="truncate font-medium text-ink" :title="rowTitle(t)">{{ rowTitle(t) }}</div>
                <div v-if="t.group_id" class="mt-0.5 truncate text-[11px] text-ink-3">{{ t.group_id }}</div>
              </td>
              <td>
                <span class="flex min-w-0 items-center gap-2">
                  <span class="flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-primary-soft text-primary">
                    <el-icon class="text-[11px]"><User /></el-icon>
                  </span>
                  <span class="truncate text-[12.5px]">{{ botName(t.bot_id) }}</span>
                </span>
              </td>
              <td>
                <span class="flex items-center gap-2 whitespace-nowrap">
                  <span :class="statusDot(t.status)" />
                  <span class="text-[12.5px]">{{ ticketStatusMeta(t.status).label }}</span>
                </span>
              </td>
              <td>
                <span
                  class="wb-badge"
                  :class="t.ticket_kind === 'resident' ? 'wb-badge-success' : ''"
                >{{ formLabel(t) }}</span>
              </td>
              <td class="wb-table-mono truncate" :title="dirLabel(t.work_dir)">
                <span :class="{ 'wb-table-muted': !t.work_dir }">{{ dirLabel(t.work_dir) }}</span>
              </td>
              <td class="text-right text-[11.5px] text-ink-3 whitespace-nowrap">{{ fmtRelative(t.updated_at || t.created_at) }}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <div v-if="!loading && !shown.length" class="wb-empty">
        <el-icon class="wb-empty-icon"><Tickets /></el-icon>
        <div class="wb-empty-title">{{ keyword || tab !== 'all' ? '没有匹配的任务' : '还没有任务' }}</div>
        <div>{{ keyword || tab !== 'all' ? '换个关键词或分段试试' : '去路由页说一句要做什么，它会派给合适的 Worker' }}</div>
        <button v-if="!keyword && tab === 'all'" type="button" class="wb-btn-grad mt-2" @click="router.push('/router')">
          去路由页
        </button>
      </div>
    </section>

    <div class="wb-note mt-3">
      <el-icon class="shrink-0"><InfoFilled /></el-icon>
      <span>任务状态只在 Worker 页与这里展示；主界面不出状态气泡，只驱动一行任务小字。</span>
      <span class="ml-auto shrink-0 text-[11px] text-ink-3">已完成 ≠ 验收，待验收需在详情里通过</span>
    </div>

    <!-- 详情抽屉：保留验收 / 退回 / 取消 / 讨论，不把旧功能丢掉 -->
    <el-drawer v-model="drawerOpen" size="620px" :title="current ? rowTitle(current) : '任务详情'">
      <div class="p-5">
        <TicketDetail v-if="current" :ticket-id="current.id" :bots="bots" @changed="onDetailChanged" />
        <div v-else class="wb-empty">这张任务不在当前列表里（可能已被删除）</div>
      </div>
    </el-drawer>
  </div>
</template>
