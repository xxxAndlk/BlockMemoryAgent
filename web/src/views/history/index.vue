<script setup lang="ts">
// 会话历史（设计图 R 屏，2026-12-21 按图重做；原「按天 → 按轮次」保留为第二视图）。
//
// 两个视图共用一个时间窗口与搜索词：
//   - 按会话（默认，设计图）：目标 / 工作目录 / 任务数 / Token / 状态 / 时间；
//   - 按轮次（原实现）：按天分组，回答「我那天说了什么、路由回了什么」。
//
// 数据源：
//   - 会话视图 GET /api/history/sessions（session_history + tickets + session_logs 聚合）；
//   - 轮次视图 GET /api/history/turns（一轮一行的 SQL 投影）。
// 点任意一行都落到 /session?id=...&view=monitor（完整对话 + 监控）。
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import {
  listHistoryTurns,
  listHistorySessions,
  groupTurnsByDay,
  type HistoryTurn,
  type HistorySession,
} from '@/api/history'
import { formatTokens } from '@/utils/tokens'
import { statusTagType, statusText } from '@/utils/sessionStatus'
import PageHead from '@/components/PageHead.vue'

const router = useRouter()

const turns = ref<HistoryTurn[]>([])
const sessions = ref<HistorySession[]>([])
const total = ref(0)
const sessionTotal = ref(0)
const loading = ref(false)
const sessionLoading = ref(false)
const search = ref('')
const days = ref(30)
const view = ref<'sessions' | 'turns'>('sessions')

/** 展开中的天（默认只展开今天，其余折叠——抖开一屏 200 行没法看）。 */
const expanded = ref<Set<string>>(new Set())

const dayOptions = [
  { value: 7, label: '最近 7 天' },
  { value: 30, label: '最近 30 天' },
  { value: 90, label: '最近 90 天' },
  { value: 365, label: '最近一年' },
]

const groups = computed(() => groupTurnsByDay(turns.value))

async function loadTurns() {
  loading.value = true
  try {
    const res = await listHistoryTurns({ days: days.value, limit: 500, q: search.value.trim() })
    turns.value = res.turns || []
    total.value = res.total || 0
    if (groups.value.length && expanded.value.size === 0) {
      expanded.value = new Set([groups.value[0].day])
    }
  } catch (e) {
    ElMessage.error('轮次历史加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

async function loadSessions() {
  sessionLoading.value = true
  try {
    const res = await listHistorySessions({ days: days.value, limit: 200, q: search.value.trim() })
    sessions.value = res.sessions || []
    sessionTotal.value = res.total || 0
  } catch (e) {
    ElMessage.error('会话历史加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    sessionLoading.value = false
  }
}

/** 搜索防抖：用户打字时不该每次按键都打一次 SQL。 */
let searchTimer: ReturnType<typeof setTimeout> | null = null
watch(search, () => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    void loadTurns()
    void loadSessions()
  }, 350)
})
watch(days, () => {
  void loadTurns()
  void loadSessions()
})

onMounted(() => {
  void loadTurns()
  void loadSessions()
})

function toggle(day: string) {
  const next = new Set(expanded.value)
  if (next.has(day)) next.delete(day)
  else next.add(day)
  expanded.value = next
}

function openSession(id: string) {
  void router.push({ path: '/session', query: { id, view: 'monitor' } })
}

/** 点一轮 → 完整对话 + 监控（与会话视图同一落点）。 */
function openTurn(t: HistoryTurn) {
  openSession(t.session_id)
}

function sessionTitle(x: HistorySession): string {
  const raw = (x.title || x.goal || '').trim().split('\n')[0]
  return raw.length > 70 ? raw.slice(0, 70) + '…' : (raw || x.session_id)
}

function fmtSessionTime(iso: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
}

/** 只显示 HH:MM（天内时间）。 */
function hhmm(ts: string) {
  const d = new Date(ts)
  if (Number.isNaN(d.getTime())) return ''
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

/** 一句话摘要：路由回执的首行（回执本身可能很长）。 */
function summary(t: HistoryTurn) {
  const s = (t.reply || '').trim()
  if (!s) return t.status === 'running' ? '处理中…' : '（无回执）'
  const line = s.split('\n')[0].trim()
  return line.length > 160 ? line.slice(0, 160) + '…' : line
}

/** 用户原话首行（多行消息在列表里只占一行）。 */
function userLine(t: HistoryTurn) {
  const s = (t.user_text || '').trim().split('\n')[0]
  return s.length > 120 ? s.slice(0, 120) + '…' : s
}
</script>

<template>
  <div class="wb-bleed min-h-0 overflow-y-auto bg-page p-5 text-ink">
    <PageHead title="会话历史" desc="每次路由会话的完整记录 · 可回看、检索与续聊">
      <template #actions>
        <button type="button" class="wb-btn-ghost" :disabled="loading || sessionLoading" @click="loadTurns(); loadSessions()">
          <el-icon :class="{ 'animate-spin': loading || sessionLoading }"><Refresh /></el-icon>刷新
        </button>
      </template>
    </PageHead>

    <div class="mb-3 flex flex-wrap items-center gap-3">
      <div class="w-[320px] max-w-full">
        <el-input v-model="search" clearable placeholder="搜索目标 / ID / 目录…">
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
      </div>
      <div class="wb-seg">
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': view === 'sessions' }" @click="view = 'sessions'">按会话</button>
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': view === 'turns' }" @click="view = 'turns'">按轮次</button>
      </div>
      <el-select v-model="days" class="!w-[136px]" size="default">
        <el-option v-for="o in dayOptions" :key="o.value" :value="o.value" :label="o.label" />
      </el-select>
      <div class="ml-auto text-xs text-ink-3 tabular-nums">
        <template v-if="view === 'sessions'">共 {{ sessionTotal }} 个会话 · 显示 {{ sessions.length }}</template>
        <template v-else>共 {{ total }} 轮<template v-if="turns.length < total"> · 显示 {{ turns.length }}</template></template>
      </div>
    </div>

    <!-- 会话视图（设计图 R 默认） -->
    <section v-if="view === 'sessions'" class="wb-panel overflow-hidden" v-loading="sessionLoading">
      <div class="overflow-x-auto">
        <table class="wb-table min-w-[980px]">
          <colgroup>
            <col style="width: 34%" />
            <col style="width: 20%" />
            <col style="width: 8%" />
            <col style="width: 10%" />
            <col style="width: 13%" />
            <col style="width: 15%" />
          </colgroup>
          <thead>
            <tr>
              <th>目标</th>
              <th>工作目录</th>
              <th class="wb-table-num">任务</th>
              <th class="wb-table-num">Token</th>
              <th>状态</th>
              <th class="text-right">时间</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="x in sessions" :key="x.session_id" class="cursor-pointer" @click="openSession(x.session_id)">
              <td>
                <div class="truncate font-medium">{{ sessionTitle(x) }}</div>
                <div class="mt-0.5 truncate font-mono text-[10.5px] text-ink-3">{{ x.session_id }}</div>
              </td>
              <td class="wb-table-mono truncate" :title="x.work_dir || '默认目录'">
                <span :class="{ 'wb-table-muted': !x.work_dir }">{{ x.work_dir || '默认目录' }}</span>
              </td>
              <td class="wb-table-num text-[12px]">{{ x.task_count }}</td>
              <td class="wb-table-num text-[12px]">{{ formatTokens(x.tokens) }}</td>
              <td>
                <el-tag size="small" :type="statusTagType(x.status)" effect="plain">{{ statusText(x.status) }}</el-tag>
              </td>
              <td class="text-right text-[11.5px] text-ink-3 whitespace-nowrap">{{ fmtSessionTime(x.created_at) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="!sessionLoading && !sessions.length" class="wb-empty">
        <el-icon class="wb-empty-icon"><Clock /></el-icon>
        <div class="wb-empty-title">{{ search ? '没有匹配的会话' : '还没有会话历史' }}</div>
        <div>{{ search ? '换个关键词试试' : '去「路由」页说一句要做的事' }}</div>
      </div>
    </section>

    <!-- 轮次视图：保留「按天 → 按用户发送」的底账 -->
    <div v-else class="space-y-3" v-loading="loading">
      <div v-if="!loading && groups.length === 0" class="wb-panel px-4 py-10 text-center">
        <el-icon class="mb-2 text-3xl text-ink-3"><Clock /></el-icon>
        <div class="text-sm text-ink-2">{{ search ? '没有匹配的记录' : '还没有历史记录' }}</div>
        <div v-if="!search" class="mt-1 text-xs text-ink-3">去「路由」页说一句要做的事</div>
      </div>

      <section v-for="g in groups" :key="g.day" class="wb-panel overflow-hidden">
        <button type="button"
                class="flex w-full items-center gap-2 px-4 py-2.5 text-left transition-colors hover:bg-hover"
                @click="toggle(g.day)">
          <el-icon class="text-xs text-ink-3 transition-transform" :class="expanded.has(g.day) ? 'rotate-90' : ''"><ArrowRight /></el-icon>
          <span class="text-[13px] font-semibold">{{ g.label }}</span>
          <span class="text-[11.5px] text-ink-3">{{ g.day }}</span>
          <span class="ml-auto text-[11.5px] text-ink-3">{{ g.turns.length }} 轮</span>
        </button>

        <template v-if="expanded.has(g.day)">
          <button v-for="t in g.turns" :key="`${t.session_id}-${t.event_seq}`" type="button"
                  class="group w-full border-t border-line px-4 py-2.5 text-left transition-colors hover:bg-hover"
                  @click="openTurn(t)">
            <div class="flex items-start gap-3">
              <span class="w-10 shrink-0 pt-0.5 text-[11.5px] tabular-nums text-ink-3">{{ hhmm(t.timestamp) }}</span>
              <div class="min-w-0 flex-1">
                <div class="truncate text-[13px]" :title="t.user_text">{{ userLine(t) || '(空)' }}</div>
                <div class="mt-0.5 flex items-center gap-1.5 truncate text-[11.5px] text-ink-3" :title="t.reply">
                  <el-icon class="shrink-0 text-[10px]"><Compass /></el-icon>
                  <span class="truncate">{{ summary(t) }}</span>
                </div>
              </div>
              <div class="flex shrink-0 items-center gap-2">
                <span v-if="t.work_dir" class="hidden max-w-28 truncate font-mono text-[10.5px] text-ink-3 sm:inline" :title="t.work_dir">{{ t.work_dir.split(/[\\/]/).pop() }}</span>
                <el-tag v-if="t.status" size="small" :type="statusTagType(t.status)" effect="plain" class="scale-90">{{ statusText(t.status) }}</el-tag>
                <el-icon class="text-xs text-ink-3 opacity-0 transition-opacity group-hover:opacity-100"><ArrowRight /></el-icon>
              </div>
            </div>
          </button>
        </template>
      </section>
    </div>
  </div>
</template>
