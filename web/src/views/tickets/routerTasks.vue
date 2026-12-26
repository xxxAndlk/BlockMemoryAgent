<script setup lang="ts">
// 路由任务（2026-12-26 任务分层）：「任务」专指用户交给路由的一件事（路由会话）。
// 细分两类：
//   - 协作群任务：项目群自治模式下由某个协作群承接的任务（可跳协作群、看群任务进度）；
//   - 单独 Bot 任务：非群自治的路由会话（由路由自己干或派给单个/少量 Worker 执行）。
// 子任务（工单）是路由/Lead 拆出来派给具体专家执行的细单，在「子任务」页查看与验收。
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { listSessions } from '@/api/session'
import { listTickets, type TicketRow } from '@/api/tickets'
import { listGroups, type BotGroup } from '@/api/groups'
import { listProjectGroupRooms, type ProjectGroupRoomSummary } from '@/api/projectGroups'
import { ticketStatusMeta } from '@/utils/ticket'
import { fmtRelative } from '@/utils/date'
import type { SessionSummary } from '@/types'
import PageHead from '@/components/PageHead.vue'

const router = useRouter()
const sessions = ref<SessionSummary[]>([])
const tickets = ref<TicketRow[]>([])
const groups = ref<BotGroup[]>([])
const pgRooms = ref<ProjectGroupRoomSummary[]>([])
const loading = ref(false)
const keyword = ref('')
const kindFilter = ref<'all' | 'group' | 'bot'>('all')
const expandedId = ref('')

let timer: ReturnType<typeof setInterval> | null = null

async function load(silent = false) {
  if (!silent) loading.value = true
  try {
    const [ss, ts, gs, pr] = await Promise.all([
      listSessions(500).catch(() => [] as SessionSummary[]),
      listTickets({ limit: 300 }).then((r) => r.tickets || []).catch(() => [] as TicketRow[]),
      listGroups(false).then((r) => r.groups || []).catch(() => [] as BotGroup[]),
      listProjectGroupRooms().then((r) => r.rooms || []).catch(() => [] as ProjectGroupRoomSummary[]),
    ])
    sessions.value = ss
    tickets.value = ts
    groups.value = gs
    pgRooms.value = pr
  } finally {
    if (!silent) loading.value = false
  }
}

onMounted(() => {
  void load()
  timer = setInterval(() => { void load(true) }, 8000)
})
onUnmounted(() => { if (timer) clearInterval(timer) })

interface RouterTaskItem {
  id: string
  title: string
  status: string
  startedAt: string
  updatedAt: string
  kind: 'group' | 'bot'
  groupId: string
  groupName: string
  roomStatus: string
  workDir: string
  subTickets: TicketRow[]
  doneCount: number
  runningCount: number
}

const items = computed<RouterTaskItem[]>(() => {
  const pgBySession = new Map<string, ProjectGroupRoomSummary>()
  for (const r of pgRooms.value) if (r.session_id) pgBySession.set(r.session_id, r)
  const groupMap = new Map(groups.value.map((g) => [g.id, g]))
  const out: RouterTaskItem[] = []
  for (const s of sessions.value) {
    if (s.kind && s.kind !== 'router_home' && s.kind !== 'superagent_home') continue
    const pr = pgBySession.get(s.id)
    // 所属群（旧群会话或挂载群的会话）
    const gid = pr?.group_id || s.group_id || ''
    const kind: 'group' | 'bot' = (pr || (s.group_id && s.kind === 'superagent_home')) ? 'group' : 'bot'
    const subs = tickets.value.filter((t) => t.session_id === s.id || (gid && t.group_id === gid))
    const groupName = pr?.name || (gid ? groupMap.get(gid)?.name || '' : '')
    out.push({
      id: s.id,
      title: s.title || s.goal || '未命名任务',
      status: pr?.room_status === 'completed' ? 'completed' : s.status,
      startedAt: s.started_at,
      updatedAt: subs.reduce((max, t) => (t.updated_at > max ? t.updated_at : max), s.started_at),
      kind,
      groupId: gid,
      groupName,
      roomStatus: pr?.room_status || '',
      workDir: s.work_dir || '',
      subTickets: subs,
      doneCount: subs.filter((t) => t.status === 'done').length,
      runningCount: subs.filter((t) => ['running', 'assigned', 'discussing'].includes(t.status)).length,
    })
  }
  out.sort((a, b) => (a.startedAt < b.startedAt ? 1 : -1))
  return out
})

const filtered = computed(() => {
  const k = keyword.value.trim().toLowerCase()
  return items.value.filter((it) => {
    if (kindFilter.value !== 'all' && it.kind !== kindFilter.value) return false
    if (!k) return true
    return it.title.toLowerCase().includes(k) || it.groupName.toLowerCase().includes(k) || it.workDir.toLowerCase().includes(k)
  })
})

const groupCount = computed(() => items.value.filter((i) => i.kind === 'group').length)
const botCount = computed(() => items.value.filter((i) => i.kind === 'bot').length)

function statusText(st: string): string {
  if (st === 'completed') return '已完成'
  if (st === 'running') return '执行中'
  if (st === 'awaiting_child') return '协作中'
  if (st === 'awaiting_clarify') return '待你回答'
  if (st === 'error') return '已中断'
  return st || '未知'
}
</script>

<template>
  <div class="wb-bleed min-h-0 overflow-y-auto bg-page p-5 text-ink">
    <PageHead
      title="路由任务"
      desc="你交给路由的一件事 = 一个任务。由协作群承接的是「协作群任务」，由路由自己或单个 Bot 完成的是「单独 Bot 任务」。"
    >
      <template #actions>
        <el-button size="small" type="primary" @click="router.push('/router?new=1')">+ 新任务</el-button>
        <button type="button" class="wb-btn-ghost" :disabled="loading" @click="load()">
          <el-icon :class="{ 'animate-spin': loading }"><Refresh /></el-icon>刷新
        </button>
      </template>
    </PageHead>

    <div class="mb-3 flex flex-wrap items-center gap-3">
      <div class="w-[300px] max-w-full">
        <el-input v-model="keyword" clearable placeholder="搜任务目标 / 协作群 / 目录">
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
      </div>
      <div class="wb-seg">
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': kindFilter === 'all' }" @click="kindFilter = 'all'">全部 <span class="wb-seg-count">{{ items.length }}</span></button>
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': kindFilter === 'group' }" @click="kindFilter = 'group'">协作群任务 <span class="wb-seg-count">{{ groupCount }}</span></button>
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': kindFilter === 'bot' }" @click="kindFilter = 'bot'">单独 Bot 任务 <span class="wb-seg-count">{{ botCount }}</span></button>
      </div>
      <div class="ml-auto flex items-center gap-3 text-xs text-ink-3">
        <router-link to="/tickets" class="text-primary hover:underline">去看细分的子任务（工单）›</router-link>
        <span>共 {{ filtered.length }} 个任务</span>
      </div>
    </div>

    <section class="wb-panel overflow-hidden" v-loading="loading">
      <table class="wb-table min-w-[980px]">
        <thead>
          <tr>
            <th style="width: 32%">路由任务</th>
            <th style="width: 14%">类型</th>
            <th style="width: 18%">所属协作群 / 执行者</th>
            <th style="width: 14%">子任务进度</th>
            <th style="width: 12%">状态</th>
            <th style="width: 10%" class="text-right">操作</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="it in filtered" :key="it.id">
            <tr class="cursor-pointer" @click="expandedId = expandedId === it.id ? '' : it.id">
              <td>
                <div class="truncate font-medium text-ink" :title="it.title">{{ it.title }}</div>
                <div class="mt-0.5 text-[11px] text-ink-3 truncate">{{ it.workDir || '无固定工作目录' }} · {{ fmtRelative(it.startedAt) }}</div>
              </td>
              <td>
                <span v-if="it.kind === 'group'" class="wb-badge wb-badge-primary">协作群任务</span>
                <span v-else class="wb-badge">单独 Bot 任务</span>
              </td>
              <td>
                <router-link
                  v-if="it.kind === 'group' && it.groupId"
                  :to="`/groups/${it.groupId}`"
                  class="text-primary hover:underline text-[12.5px]"
                  @click.stop
                >{{ it.groupName || '查看协作群' }} ›</router-link>
                <span v-else class="text-[12.5px] text-ink-2">{{ it.subTickets[0]?.bot_id ? '单独 Bot 执行' : '路由直接处理' }}</span>
              </td>
              <td>
                <div class="text-[12px] text-ink-2 tabular-nums">{{ it.doneCount }}/{{ it.subTickets.length }} 完成</div>
                <div class="mt-1 h-1.5 w-24 rounded bg-sunken overflow-hidden">
                  <div class="h-full bg-emerald-500" :style="{ width: it.subTickets.length ? `${(it.doneCount / it.subTickets.length) * 100}%` : '0%' }" />
                </div>
              </td>
              <td><span class="wb-badge" :class="it.status === 'completed' ? 'wb-badge-success' : (it.status === 'awaiting_clarify' ? 'wb-badge-warning' : '')">{{ statusText(it.status) }}</span></td>
              <td class="text-right text-[12px] text-primary whitespace-nowrap">
                <button type="button" class="hover:underline mr-2" @click.stop="router.push({ path: '/router', query: { session: it.id } })">路由</button>
                <button v-if="it.groupId" type="button" class="hover:underline" @click.stop="router.push(`/groups/${it.groupId}`)">群</button>
              </td>
            </tr>
            <tr v-if="expandedId === it.id" class="bg-sunken/40">
              <td colspan="6" class="!py-3">
                <div class="text-[11.5px] text-ink-3 mb-2">该路由任务下的子任务（派给各专家执行的细单，共 {{ it.subTickets.length }} 张）：</div>
                <div v-if="it.subTickets.length" class="grid grid-cols-1 lg:grid-cols-2 gap-2">
                  <router-link
                    v-for="t in it.subTickets"
                    :key="'sub-' + t.id"
                    :to="{ path: '/tickets', query: { ticket: t.id } }"
                    class="flex items-center gap-2 rounded border border-line bg-card px-3 py-2 hover:border-primary transition-colors"
                  >
                    <span class="text-[12px] text-ink truncate flex-1">{{ t.title }}</span>
                    <span class="text-[11px] text-ink-3">{{ ticketStatusMeta(t.status).label }}</span>
                  </router-link>
                </div>
                <div v-else class="text-[12px] text-ink-3">该任务尚未拆出子任务工单。</div>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
      <div v-if="!loading && !filtered.length" class="wb-empty">没有匹配的任务。去「路由」页说一句要做的事即可开始。</div>
    </section>
  </div>
</template>
