<script setup lang="ts">
// 工单页（双栏）：左列工单列表（状态分段 + 按群筛选 + 搜索），右侧工单详情（TicketDetail）。
// 只读：接受 / 驳回 / 取消走群里的控制命令（Gate，批次 B5），这里不开写入口。
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import type { TicketRow } from '@/api/tickets'
import { listTickets } from '@/api/tickets'
import { listGroups, type BotGroup } from '@/api/groups'
import { listBots, type BotSpec } from '@/api/bots'
import { ticketStatusMeta, needsHuman, isTerminalTicket } from '@/utils/ticket'
import TicketDetail from '@/components/TicketDetail.vue'

const router = useRouter()
const tickets = ref<TicketRow[]>([])
const groups = ref<BotGroup[]>([])
const bots = ref<BotSpec[]>([])
const loading = ref(false)
const seg = ref<'human' | 'active' | 'closed' | 'all'>('human')
const groupFilter = ref('')
const keyword = ref('')
const selectedId = ref('')
const detailRef = ref<InstanceType<typeof TicketDetail> | null>(null)

const groupMap = computed(() => new Map(groups.value.map((g) => [g.id, g])))
const botMap = computed(() => new Map(bots.value.map((b) => [b.id, b])))

const counts = computed(() => ({
  human: tickets.value.filter((t) => needsHuman(t.status)).length,
  active: tickets.value.filter((t) => ['open', 'ready', 'assigned', 'running', 'discussing', 'awaiting_router', 'waiting_human'].includes(t.status)).length,
  closed: tickets.value.filter((t) => isTerminalTicket(t.status)).length,
}))

const shown = computed(() => {
  let arr = [...tickets.value].sort((a, b) => (a.updated_at < b.updated_at ? 1 : -1))
  if (seg.value === 'human') arr = arr.filter((t) => needsHuman(t.status))
  else if (seg.value === 'active') arr = arr.filter((t) => ['open', 'ready', 'assigned', 'running', 'discussing', 'awaiting_router', 'waiting_human'].includes(t.status))
  else if (seg.value === 'closed') arr = arr.filter((t) => isTerminalTicket(t.status))
  if (groupFilter.value) arr = arr.filter((t) => t.group_id === groupFilter.value)
  const k = keyword.value.trim()
  if (k) arr = arr.filter((t) => (t.title || '').includes(k) || (t.goal || '').includes(k))
  return arr
})

const current = computed(() => tickets.value.find((t) => t.id === selectedId.value) || null)

async function load() {
  loading.value = true
  try { tickets.value = (await listTickets({ limit: 200 })).tickets || [] } catch { tickets.value = [] }
  finally { loading.value = false }
  if (selectedId.value && !tickets.value.some((t) => t.id === selectedId.value)) selectedId.value = shown.value[0]?.id || ''
  else if (!selectedId.value && shown.value.length) selectedId.value = shown.value[0].id
}

watch([seg, groupFilter], () => {
  if (!shown.value.some((t) => t.id === selectedId.value)) selectedId.value = shown.value[0]?.id || ''
})

let timer: ReturnType<typeof setInterval> | null = null
onMounted(async () => {
  await load()
  try { groups.value = (await listGroups(true)).groups || [] } catch { groups.value = [] }
  try { bots.value = (await listBots()).bots || [] } catch { bots.value = [] }
  // 有在跑的工单就 6s 轮询一次，没有就不打扰
  timer = setInterval(() => {
    if (tickets.value.some((t) => ['assigned', 'running', 'discussing', 'awaiting_router'].includes(t.status))) load()
  }, 6000)
})
onUnmounted(() => { if (timer) clearInterval(timer) })

function fmtTime(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString(undefined, { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}
</script>

<template>
  <div class="h-full flex min-h-0 text-ink">
    <!-- 左列：列表 -->
    <aside class="w-[360px] shrink-0 flex flex-col bg-card border-r border-line">
      <div class="px-4 pt-4 pb-2 flex items-center gap-2">
        <h2 class="text-base font-bold flex-1">工单</h2>
        <el-button circle text size="small" class="!text-ink-2" title="刷新" :loading="loading" @click="load"><el-icon><Refresh /></el-icon></el-button>
      </div>
      <div class="px-3 pb-2 flex items-center gap-2">
        <el-input v-model="keyword" size="small" clearable placeholder="搜标题 / 目标" class="flex-1 min-w-0">
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
        <el-select v-model="groupFilter" size="small" clearable placeholder="全部群" class="!w-[120px] shrink-0">
          <el-option v-for="g in groups" :key="g.id" :value="g.id" :label="g.name" />
        </el-select>
      </div>
      <div class="px-3 pb-2 flex items-center gap-1 text-xs">
        <button v-for="s in (['human', 'active', 'closed', 'all'] as const)" :key="s" type="button" class="seg" :class="{ 'seg-on': seg === s }" @click="seg = s">
          {{ s === 'human' ? `待我处理 ${counts.human}` : s === 'active' ? `在办 ${counts.active}` : s === 'closed' ? `已结束 ${counts.closed}` : '全部' }}
        </button>
      </div>
      <div class="flex-1 overflow-y-auto min-h-0">
        <button
          v-for="t in shown"
          :key="t.id"
          type="button"
          class="list-item"
          :class="{ 'list-item-on': t.id === selectedId }"
          @click="selectedId = t.id"
        >
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
              <el-tag size="small" round effect="light" :type="ticketStatusMeta(t.status).type">{{ ticketStatusMeta(t.status).label }}</el-tag>
              <span class="text-xs text-ink-3 truncate">{{ groupMap.get(t.group_id)?.name || '未挂群' }}</span>
              <span class="ml-auto text-[11px] text-ink-3 shrink-0">{{ fmtTime(t.updated_at || t.created_at) }}</span>
            </div>
            <div class="text-sm truncate mt-1">{{ t.title || t.goal?.slice(0, 40) }}</div>
            <div class="text-[11px] text-ink-3 truncate mt-0.5">
              {{ botMap.get(t.bot_id)?.name || t.bot_id || '未指派' }}
              <span v-if="t.waiting_on"> · 等 {{ t.waiting_on }}</span>
            </div>
          </div>
        </button>
        <div v-if="!shown.length && !loading" class="px-4 py-12 text-center text-xs text-ink-3 leading-relaxed">
          <template v-if="!tickets.length">
            还没有工单。去群聊里对总管说一句要做什么，它会开单。
            <div class="mt-3"><el-button size="small" @click="router.push('/groups')">去群聊</el-button></div>
          </template>
          <template v-else>这一栏没有工单</template>
        </div>
      </div>
      <div class="px-4 py-2 border-t border-line text-[11px] text-ink-3">只读视图：接受 / 驳回 / 取消在群聊里对总管说</div>
    </aside>

    <!-- 右侧：详情 -->
    <main class="flex-1 min-w-0 overflow-y-auto bg-page">
      <div v-if="!current" class="h-full flex items-center justify-center text-ink-3 text-sm">选一张工单看详情</div>
      <div v-else class="max-w-2xl mx-auto px-8 py-6">
        <div class="rounded-xl bg-card border border-line shadow-card p-6">
          <TicketDetail ref="detailRef" :ticket-id="current.id" :bots="bots" />
        </div>
      </div>
    </main>
  </div>
</template>

<style scoped>
.list-item {
  display: block; width: 100%; padding: 10px 14px; text-align: left;
  border-bottom: 1px solid color-mix(in srgb, var(--bma-border) 60%, transparent); transition: background .15s;
}
.list-item:hover { background: var(--bma-page); }
.list-item-on, .list-item-on:hover { background: var(--bma-primary-soft); }
.seg { padding: 3px 9px; border-radius: 999px; color: var(--bma-text-2); }
.seg-on { background: var(--bma-primary-soft); color: var(--bma-primary); font-weight: 500; }
</style>
