<script setup lang="ts">
// 工单页（双栏）：左列工单列表（状态分段 + 按群筛选 + 搜索），右侧工单详情（TicketDetail）。
// 只读：接受 / 驳回 / 取消走群里的控制命令（Gate，批次 B5），这里不开写入口。
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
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

/** 进入这个 Worker 的对话页，并且**只看这张单**的轨迹。
 *
 * 2026-12-07 用户报「点击任务不能直接进入对话页」：工单页是左右分栏，
 * 点一下只换右栏内容，没有任何地方能跳到对话。现在双入口：
 *   ① 右侧详情页「执行 Bot」卡片的「查看对话 ›」按钮（主要出口）；
 *   ② 左侧列表项双击（熟练用户快）。
 * 带 ticket 参数是因为用户想看的是“这张单干了什么”，
 * 不带的话会混进这个 Worker 历史上所有单，上滑加载时尤其容易迷失。 */
function openChat(t: TicketRow) {
  if (!t.bot_id) {
    ElMessage.info('这张单还没有执行 Bot，没有对话可看')
    return
  }
  void router.push({ path: '/workers/chat', query: { bot: t.bot_id, ticket: t.id } })
}
</script>

<template>
  <div class="wb-bleed flex min-h-0 text-ink bg-page">
    <!-- ============ 左列：列表 ============ -->
    <aside class="w-[352px] shrink-0 wb-list-col border-r border-line">
      <div class="wb-list-col-head">
        <div class="flex items-center gap-2 mb-2">
          <h2 class="text-sm font-semibold flex-1">工单</h2>
          <button type="button" class="wb-icon-btn" title="刷新" @click="load">
            <el-icon class="text-sm" :class="{ 'animate-spin': loading }"><Refresh /></el-icon>
          </button>
        </div>
        <div class="flex items-center gap-2">
          <el-input v-model="keyword" size="small" clearable placeholder="搜标题 / 目标" class="flex-1 min-w-0">
            <template #prefix><el-icon><Search /></el-icon></template>
          </el-input>
          <el-select v-model="groupFilter" size="small" clearable placeholder="全部群" class="!w-[112px] shrink-0">
            <el-option v-for="g in groups" :key="g.id" :value="g.id" :label="g.name" />
          </el-select>
        </div>
        <!-- 状态分段器 -->
        <div class="wb-seg mt-2 w-full">
          <button v-for="s in (['human', 'active', 'closed', 'all'] as const)" :key="s" type="button" class="wb-seg-item flex-1 text-center" :class="{ 'wb-seg-item-on': seg === s }" @click="seg = s">
            {{ s === 'human' ? '待我处理' : s === 'active' ? '在办' : s === 'closed' ? '已结束' : '全部' }}
            <span v-if="s !== 'all'" class="wb-seg-count">{{ s === 'human' ? counts.human : s === 'active' ? counts.active : counts.closed }}</span>
          </button>
        </div>
      </div>

      <div class="wb-list-col-body">
        <button
          v-for="t in shown"
          :key="t.id"
          type="button"
          class="wb-row wb-row-divided !items-start"
          :class="{ 'wb-row-on': t.id === selectedId }"
          :title="t.bot_id ? '双击进入这个 Worker 的对话' : '这张单还没有执行 Bot'"
          @click="selectedId = t.id"
          @dblclick="openChat(t)"
        >
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
              <el-tag size="small" :type="ticketStatusMeta(t.status).type">{{ ticketStatusMeta(t.status).label }}</el-tag>
              <span class="text-xs text-ink-3 truncate">{{ groupMap.get(t.group_id)?.name || '未挂群' }}</span>
              <span class="ml-auto text-[11px] text-ink-3 shrink-0 tabular-nums">{{ fmtTime(t.updated_at || t.created_at) }}</span>
            </div>
            <div class="text-sm truncate mt-1">{{ t.title || t.goal?.slice(0, 40) }}</div>
            <div class="text-[11px] text-ink-3 truncate mt-0.5">
              {{ botMap.get(t.bot_id)?.name || t.bot_id || '未指派' }}
              <span v-if="t.waiting_on"> · 等 {{ t.waiting_on }}</span>
            </div>
          </div>
        </button>

        <div v-if="!shown.length && !loading" class="wb-empty">
          <template v-if="!tickets.length">
            还没有工单。去群聊里对总管说一句要做什么，它会开单。
            <div class="mt-2"><el-button size="small" @click="router.push('/groups')">去群聊</el-button></div>
          </template>
          <template v-else>这一栏没有工单</template>
        </div>
      </div>

      <div class="wb-list-col-foot">验收 / 退回 / 取消在右侧直接操作，等同在群里发 /accept、/return、/cancel</div>
    </aside>

    <!-- ============ 右侧：详情 ============ -->
    <main class="flex-1 min-w-0 overflow-y-auto bg-page">
      <div v-if="!current" class="h-full flex items-center justify-center">
        <div class="wb-empty">选一张工单看详情</div>
      </div>
      <div v-else class="wb-detail">
        <div class="wb-panel p-6">
          <TicketDetail ref="detailRef" :ticket-id="current.id" :bots="bots" @changed="load" />
        </div>
      </div>
    </main>
  </div>
</template>

