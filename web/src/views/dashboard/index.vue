<script setup lang="ts">
import { ref, onMounted, computed, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { SessionStatus, SessionSummary } from '@/types'
import { listSessions, createSession, deleteSession, deleteSessions } from '@/api/session'
import { getTimeline, getActivity, type TimelinePoint, type ActivityItem } from '@/api/metrics'
import { statusDotClass, statusText } from '@/utils/sessionStatus'
import { fmtDate } from '@/utils/date'
import { kindIcon, kindTagType } from '@/views/session/chat/utils/eventStyles'
import { useWorkDir } from '@/composables/useWorkDir'
import { knownWorkDirs } from '@/utils/dir'
import { formatTokens } from '@/utils/tokens'
import WorkDirPicker from '@/components/WorkDirPicker.vue'

const router = useRouter()
const goal = ref('')
const { workDir, setWorkDir } = useWorkDir()
const searchSession = ref('')
const sessions = ref<SessionSummary[]>([])
/** 已有工作目录：新会话目录下拉里直接复用，不必每次浏览文件系统。 */
const knownDirs = computed(() => knownWorkDirs(sessions.value))
const loading = ref(false)
const filter = ref('all')
const usingMock = ref(false)

// 列表条数与后端上限（listSessionsMaxLimit=1000）对齐：首页的计数/分页/搜索都是
// 客户端口径，只取默认 200 条会让删掉的会话被更旧的行顶上来——总数看着纹丝不动，
// 用户以为"删除没生效"（2026-09-15 实证）。
const SESSION_LIST_LIMIT = 1000
const listCapped = ref(false)

const timeline = ref<TimelinePoint[]>([])
const activities = ref<ActivityItem[]>([])

onMounted(load)

async function load() {
  loading.value = true
  try {
    const [sessionsRes, timelineRes, activityRes] = await Promise.all([
      listSessions(SESSION_LIST_LIMIT).catch(() => null),
      getTimeline(12).catch(() => null),
      getActivity(8).catch(() => null),
    ])
    if (sessionsRes) {
      // 成功后必须清 mock 标记：否则后端恢复可用仍走"示例数据"分支（删除只改本地、不发请求）。
      sessions.value = sessionsRes
      usingMock.value = false
      listCapped.value = sessionsRes.length >= SESSION_LIST_LIMIT
    } else {
      usingMock.value = true
      sessions.value = mockSessions()
    }
    timeline.value = timelineRes?.points || []
    activities.value = activityRes?.activities || []
  } finally {
    loading.value = false
  }
}

function mockSessions(): SessionSummary[] {
  return [
    { id: 's-1', goal: '生成项目架构设计文档', status: 'running', started_at: new Date(Date.now() - 3600000).toISOString() },
    { id: 's-2', goal: '排查 Redis 连接池告警', status: 'completed', started_at: new Date(Date.now() - 1800000).toISOString() },
    { id: 's-3', goal: '编写 v3 接口测试用例', status: 'completed', started_at: new Date(Date.now() - 7200000).toISOString() },
    { id: 's-4', goal: '重构 Skill 注册逻辑', status: 'error', started_at: new Date(Date.now() - 10800000).toISOString() },
    { id: 's-5', goal: '演练 Chaos 自动回滚', status: 'completed', started_at: new Date(Date.now() - 14400000).toISOString() },
    { id: 's-6', goal: '分析日志异常模式', status: 'running', started_at: new Date(Date.now() - 15000000).toISOString() },
  ]
}

async function runSession() {
  if (!goal.value.trim()) return
  loading.value = true
  try {
    const s = await createSession(goal.value.trim(), undefined, workDir.value || undefined)
    setWorkDir(workDir.value)
    goal.value = ''
    await load()
    if (s?.id) viewSession(s.id)
  } catch (e) {
    ElMessage.error('创建会话失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

// Enter 直接发送；Shift+Enter 换行（默认行为）；中文输入法组词回车不发送
function onGoalKeydown(e: KeyboardEvent) {
  if (e.isComposing || e.keyCode === 229) return
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault()
    runSession()
  }
}

function viewSession(id: string) {
  router.push({ path: '/session', query: { id } })
}

// ---- 删除会话（硬删，不可恢复）----
const selectedIds = ref<string[]>([])
const deleting = ref(false)

function toggleSelect(id: string) {
  const i = selectedIds.value.indexOf(id)
  if (i >= 0) selectedIds.value.splice(i, 1)
  else selectedIds.value.push(id)
}

// 「全选」作用于**当前页**：列表分页后"全选"只对看得见的这 10 条生效，
// 否则一次全选会静默勾中全部会话（搜索/状态页签过滤后也一样），配合"删除选中"极易误删。
// 已选集合跨页保留——"删除选中(N)"仍显示真实总数。
const allSelected = computed(
  () => pagedSessions.value.length > 0 && pagedSessions.value.every((s) => selectedIds.value.includes(s.id)),
)
const someSelected = computed(
  () => !allSelected.value && pagedSessions.value.some((s) => selectedIds.value.includes(s.id)),
)

function toggleSelectAll() {
  if (allSelected.value) {
    const ids = new Set(pagedSessions.value.map((s) => s.id))
    selectedIds.value = selectedIds.value.filter((id) => !ids.has(id))
  } else {
    const merged = new Set(selectedIds.value)
    pagedSessions.value.forEach((s) => merged.add(s.id))
    selectedIds.value = [...merged]
  }
}

async function confirmDelete(ids: string[]) {
  if (ids.length === 0 || deleting.value) return
  try {
    await ElMessageBox.confirm(
      `将永久删除 ${ids.length} 个会话（含历史、事件、日志，不可恢复）。运行中的会话会先被终止。`,
      '删除确认',
      { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消', confirmButtonClass: 'el-button--danger' },
    )
  } catch {
    return // 用户取消
  }
  if (usingMock.value) {
    // 后端不可用（示例数据）：仅本地移除，不发请求。
    sessions.value = sessions.value.filter((s) => !ids.includes(s.id))
    selectedIds.value = []
    ElMessage.success(`已移除 ${ids.length} 个示例会话`)
    return
  }
  deleting.value = true
  try {
    let failed = 0
    if (ids.length === 1) {
      try {
        await deleteSession(ids[0])
      } catch {
        failed = 1
      }
    } else {
      const res = await deleteSessions(ids)
      failed = res.errors.length
    }
    selectedIds.value = []
    await load()
    if (failed > 0) ElMessage.error(`删除完成：${ids.length - failed} 成功，${failed} 失败`)
    else ElMessage.success(`已删除 ${ids.length} 个会话`)
  } catch (e) {
    ElMessage.error('删除失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    deleting.value = false
  }
}

// 状态分档：运行中把"挂起等子/暂停于子"一并算上（对用户都是"还在跑"），
// 待澄清单列（等的是人，不是机器）。旧页签里的"已暂停"从来没统计过（后端无 paused 状态），
// 数字恒为 0，已由"待澄清"取代。
const RUNNING_STATUSES: SessionStatus[] = ['running', 'awaiting_child', 'paused_on_child']
const FILTER_STATUSES: Record<string, SessionStatus[]> = {
  running: RUNNING_STATUSES,
  clarify: ['awaiting_clarify'],
  completed: ['completed'],
  failed: ['error'],
}
const FILTERS = [
  { key: 'all', label: '全部' },
  { key: 'running', label: '运行中' },
  { key: 'clarify', label: '待澄清' },
  { key: 'completed', label: '已完成' },
  { key: 'failed', label: '已失败' },
] as const

const filteredSessions = computed(() => {
  let list = sessions.value
  const q = searchSession.value.trim().toLowerCase()
  if (q) {
    list = list.filter(
      (s) => (s.goal || '').toLowerCase().includes(q) || (s.title || '').toLowerCase().includes(q) || (s.work_dir || '').toLowerCase().includes(q),
    )
  }
  const want = FILTER_STATUSES[filter.value]
  return want ? list.filter((s) => want.includes(s.status)) : list
})

const counts = computed(() => {
  const total = sessions.value.length
  const by = (sts: SessionStatus[]) => sessions.value.filter((s) => sts.includes(s.status)).length
  return {
    all: total,
    running: by(RUNNING_STATUSES),
    clarify: by(['awaiting_clarify']),
    completed: by(['completed']),
    failed: by(['error']),
  }
})

// 会话列表分页：列表按页切片渲染（此前 el-pagination 只绑了 :total、列表渲染全量，
// 点页码只改分页器自身状态，看起来"点了没用"）。
const PAGE_SIZE = 10
const currentPage = ref(1)
const pagedSessions = computed(() => {
  const start = (currentPage.value - 1) * PAGE_SIZE
  return filteredSessions.value.slice(start, start + PAGE_SIZE)
})
const pageCount = computed(() => Math.max(1, Math.ceil(filteredSessions.value.length / PAGE_SIZE)))

// 过滤条件/搜索变化 → 回到第 1 页；数据减少（删除后）→ 把越界的页码收回来，
// 否则会停在一个空页上（"共 N 条会话"却一条都不显示）。
watch([() => filter.value, searchSession], () => { currentPage.value = 1 })
watch(filteredSessions, () => {
  if (currentPage.value > pageCount.value) currentPage.value = pageCount.value
})

// 耗时：运行中算到此刻，已结束算到 ended_at（旧的"进度 35%"是写死的假数据，已删）。
// 注意只存库的历史会话没有真实结束时间——后端用 created_at 占位，差值 ≤0 时留白，
// 别显示成"耗时 0s"。
function fmtElapsed(ms: number) {
  const sec = Math.round(ms / 1000)
  if (sec < 60) return `${sec}s`
  const min = Math.floor(sec / 60)
  if (min < 60) return `${min}m ${sec % 60}s`
  const h = Math.floor(min / 60)
  return `${h}h ${min % 60}m`
}

function sessionDuration(s: SessionSummary) {
  const start = new Date(s.started_at).getTime()
  if (!Number.isFinite(start)) return '—'
  if (s.ended_at) {
    const end = new Date(s.ended_at).getTime()
    if (!Number.isFinite(end) || end <= start) return '—'
    return fmtElapsed(end - start)
  }
  return fmtElapsed(Date.now() - start)
}

const stats = computed(() => {
  const total = sessions.value.length
  const completed = counts.value.completed
  const calls = timeline.value.reduce((n, p) => n + (p.calls || 0), 0)
  const tokens = timeline.value.reduce((n, p) => n + (p.tokens || 0), 0)
  return {
    total,
    rate: total > 0 ? Math.round((completed / total) * 100) : 0,
    running: counts.value.running,
    calls,
    tokens,
  }
})

const trendValues = computed(() => {
  if (!timeline.value.length) return Array(12).fill(0)
  return timeline.value.map(p => p.tokens || p.calls || 0)
})

// 活动流图标：按事件类型取语义色（走 token，深色自动跟随），不再用写死的 Tailwind 色值。
const tagIconColorMap: Record<string, string> = {
  success: 'text-success',
  warning: 'text-warning',
  danger: 'text-danger',
  primary: 'text-primary',
  info: 'text-ink-3',
}

function activityStyle(kind: string) {
  const tag = kindTagType(kind)
  return {
    icon: kindIcon(kind),
    iconClass: tagIconColorMap[tag] || tagIconColorMap.info,
  }
}
</script>

<template>
  <div class="h-full flex gap-5 min-h-0">
    <!-- ============ 左列：命令区 + 会话列表 ============ -->
    <div class="flex-1 flex flex-col gap-4 min-w-0 overflow-y-auto">
      <!-- 后端不可用提示 -->
      <div v-if="usingMock" class="wb-note wb-note-warning">
        <el-icon class="shrink-0"><WarningFilled /></el-icon>
        <span>后端不可用，当前显示为示例数据</span>
      </div>

      <!-- 创建会话：命令区形态（输入框 + 目录 + 运行按钮一行），不再是「表单卡 + 大插画」 -->
      <section class="wb-panel">
        <div class="p-3">
          <el-input
            v-model="goal"
            type="textarea"
            :rows="3"
            resize="none"
            placeholder="输入目标，Agent 会规划并执行（Enter 发送，Shift+Enter 换行）"
            class="goal-input"
            @keydown="onGoalKeydown"
          />
          <div class="flex items-center gap-2 mt-2">
            <div class="flex-1 min-w-0">
              <WorkDirPicker v-model="workDir" placeholder="进程默认目录（可更改）" :existing="knownDirs" />
            </div>
            <el-button type="primary" :loading="loading" :disabled="!goal.trim()" @click="runSession">
              <el-icon class="mr-1"><Promotion /></el-icon>运行
            </el-button>
          </div>
        </div>
      </section>

      <!-- 会话列表 -->
      <section class="wb-panel flex flex-col min-h-[420px]">
        <div class="wb-panel-head">
          <span class="wb-panel-title">会话</span>
          <span class="wb-panel-sub tabular-nums">{{ filteredSessions.length }}</span>
          <div class="ml-auto w-56">
            <el-input v-model="searchSession" size="small" clearable placeholder="搜索目标或目录">
              <template #prefix><el-icon><Search /></el-icon></template>
            </el-input>
          </div>
        </div>

        <!-- 状态筛选（chip）+ 批量操作 -->
        <div class="flex items-center gap-1.5 px-3 py-2 border-b border-line flex-wrap">
          <button
            v-for="f in FILTERS"
            :key="f.key"
            type="button"
            class="wb-chip"
            :class="{ 'wb-chip-on': filter === f.key }"
            @click="filter = f.key"
          >
            {{ f.label }}
            <span class="wb-seg-count tabular-nums">{{ counts[f.key] }}</span>
          </button>

          <div class="ml-auto flex items-center gap-1.5 shrink-0">
            <!-- 本页全选：分页后只勾当前页这 10 条（范围写在按钮上，不再用含义模糊的"全选"）。
                 已选集合跨页保留，"删除选中(N)"显示真实总数。 -->
            <button
              type="button"
              class="wb-chip"
              :class="{ 'wb-chip-on': allSelected }"
              :disabled="pagedSessions.length === 0"
              :title="allSelected ? '取消本页选择的 ' + pagedSessions.length + ' 条' : '选中本页 ' + pagedSessions.length + ' 条'"
              @click="toggleSelectAll"
            >
              <el-icon><Check /></el-icon>
              {{ allSelected ? '取消本页' : '本页全选' }}
              <span v-if="someSelected" class="text-[10px] opacity-70 tabular-nums">
                {{ pagedSessions.filter((s) => selectedIds.includes(s.id)).length }}/{{ pagedSessions.length }}
              </span>
            </button>
            <el-button
              v-if="selectedIds.length > 0"
              size="small"
              type="danger"
              :loading="deleting"
              @click="confirmDelete([...selectedIds])"
            >
              <el-icon class="mr-1"><Delete /></el-icon>删除 ({{ selectedIds.length }})
            </el-button>
          </div>
        </div>

        <!-- 列表不再自带滚动条：分页后每页固定 10 条，滚轮只滚页面本身 -->
        <div class="flex-1">
          <div
            v-for="s in pagedSessions"
            :key="s.id"
            class="wb-row wb-row-divided group cursor-pointer"
            :class="selectedIds.includes(s.id) ? 'bg-active' : ''"
            @click="viewSession(s.id)"
          >
            <span class="shrink-0" @click.stop>
              <el-checkbox
                :model-value="selectedIds.includes(s.id)"
                @change="toggleSelect(s.id)"
              />
            </span>
            <div class="flex-1 min-w-0">
              <div class="flex items-center gap-2 min-w-0">
                <span class="text-sm text-ink truncate" :title="s.goal">{{ s.title || s.goal }}</span>
              </div>
              <div class="flex items-center gap-2 mt-0.5 text-xs text-ink-3 min-w-0">
                <span class="inline-flex items-center gap-1.5 shrink-0">
                  <span :class="statusDotClass(s.status)"></span>
                  {{ statusText(s.status) }}
                </span>
                <span class="shrink-0">·</span>
                <span class="tabular-nums shrink-0">{{ fmtDate(s.started_at) }}</span>
                <span class="shrink-0">·</span>
                <span class="font-mono truncate" :title="s.work_dir || '默认目录'">{{ s.work_dir || '默认目录' }}</span>
              </div>
            </div>

            <!-- 只存库的历史会话没有结束时间（后端用 created_at 占位），此时整格留白而不是写"耗时 —" -->
            <div class="w-20 text-right shrink-0 tabular-nums">
              <div v-if="sessionDuration(s) !== '—'" class="text-xs text-ink-3">
                {{ sessionDuration(s) }}
              </div>
            </div>

            <div class="w-7 flex items-center justify-end shrink-0">
              <button
                type="button"
                class="wb-icon-btn !w-7 !h-7 opacity-0 group-hover:opacity-100 transition-opacity hover:!text-danger"
                :disabled="deleting"
                title="删除会话"
                @click.stop="confirmDelete([s.id])"
              >
                <el-icon class="text-sm"><Delete /></el-icon>
              </button>
            </div>
          </div>

          <div v-if="!pagedSessions.length" class="wb-empty">
            {{ searchSession.trim() ? '没有匹配的会话' : '暂无会话' }}
          </div>
        </div>

        <div class="wb-list-col-foot flex items-center justify-between gap-3 flex-wrap border-t border-line">
          <span>
            共 {{ filteredSessions.length }} 条
            <span v-if="listCapped" class="text-ink-3">（仅显示最近 {{ SESSION_LIST_LIMIT }} 条，更早的未加载）</span>
          </span>
          <el-pagination v-model:current-page="currentPage" small background layout="prev, pager, next"
                         :total="filteredSessions.length" :page-size="PAGE_SIZE" class="!p-0" />
        </div>
      </section>
    </div>

    <!-- ============ 右列：指标 + 趋势 + 活动 ============ -->
    <div class="w-[340px] flex flex-col gap-4 shrink-0 overflow-y-auto">
      <!-- 指标：无边框数字块，靠间距分组 -->
      <section class="wb-panel">
        <div class="wb-panel-head">
          <span class="wb-panel-title">概览</span>
          <button type="button" class="wb-icon-btn ml-auto" title="刷新" @click="load">
            <el-icon class="text-sm"><Refresh /></el-icon>
          </button>
        </div>
        <div class="grid grid-cols-2 gap-x-4 gap-y-5 p-4">
          <div class="wb-metric">
            <div class="wb-metric-label">会话总数</div>
            <div class="wb-metric-value">{{ listCapped ? SESSION_LIST_LIMIT + '+' : stats.total }}</div>
            <div class="wb-metric-foot">运行中 {{ stats.running }} · 待澄清 {{ counts.clarify }}</div>
          </div>
          <div class="wb-metric">
            <div class="wb-metric-label">完成率</div>
            <div class="wb-metric-value">{{ stats.rate }}%</div>
            <div class="wb-metric-foot">已完成 {{ counts.completed }} / {{ stats.total }}</div>
          </div>
          <div class="wb-metric">
            <div class="wb-metric-label">近 12 小时调用</div>
            <div class="wb-metric-value">{{ stats.calls.toLocaleString() }}</div>
            <div class="wb-metric-foot">LLM 请求次数</div>
          </div>
          <div class="wb-metric">
            <div class="wb-metric-label">近 12 小时 Token</div>
            <div class="wb-metric-value">{{ formatTokens(stats.tokens) }}</div>
            <div class="wb-metric-foot">输入 + 输出</div>
          </div>
        </div>
      </section>

      <!-- Token 趋势 -->
      <section class="wb-panel">
        <div class="wb-panel-head">
          <span class="wb-panel-title">Token 趋势</span>
          <span class="wb-panel-sub ml-auto">近 12 小时</span>
        </div>
        <div class="p-4">
          <div class="h-36">
            <svg v-if="trendValues.length > 1" class="w-full h-full text-primary" viewBox="0 0 100 40" preserveAspectRatio="none" fill="none" stroke="currentColor" stroke-width="1.5">
              <path :d="`M0 ${40 - trendValues[0]/40} ${trendValues.slice(1).map((v,i)=>`L${(i+1)*100/(trendValues.length-1)} ${40 - v/40}`).join(' ')}`" />
              <circle v-for="(v,i) in trendValues" :key="i" :cx="i*100/(trendValues.length-1)" :cy="40 - v/40" r="1.2" fill="currentColor" />
            </svg>
            <div v-else class="h-full flex items-center justify-center text-xs text-ink-3">暂无趋势数据</div>
          </div>
          <div class="mt-2 flex items-center justify-between text-[11px] text-ink-3">
            <span>单位 tokens</span>
            <span>k = 千</span>
          </div>
        </div>
      </section>

      <!-- 最近活动 -->
      <section class="wb-panel flex-1">
        <div class="wb-panel-head">
          <span class="wb-panel-title">最近活动</span>
        </div>
        <div class="py-1">
          <div
            v-for="(activity, idx) in activities"
            :key="idx"
            class="flex items-start gap-2.5 px-4 py-2 hover:bg-hover transition-colors"
          >
            <span class="mt-1 shrink-0" :class="activityStyle(activity.kind).iconClass">
              <el-icon class="text-sm"><component :is="activityStyle(activity.kind).icon" /></el-icon>
            </span>
            <div class="flex-1 min-w-0">
              <div class="text-xs text-ink break-words line-clamp-2">
                <span class="text-ink-3 mr-1" v-if="activity.agent">{{ activity.agent }}</span>
                <span class="text-ink-3 mr-1 font-mono">[{{ activity.kind }}]</span>
                {{ activity.content }}
              </div>
            </div>
            <div class="text-[11px] text-ink-3 shrink-0 whitespace-nowrap tabular-nums">{{ activity.time }}</div>
          </div>
          <div v-if="!activities.length" class="wb-empty">暂无活动</div>
        </div>
      </section>
    </div>
  </div>
</template>

<style scoped>
/* 目标输入：去掉内嵌边框（命令区自己就是面板），只留凹陷底 */
.goal-input :deep(.el-textarea__inner) {
  border: none;
  background: var(--bma-sunken);
  padding: 10px 12px;
  font-size: 13px;
  line-height: 1.6;
}
.goal-input :deep(.el-textarea__inner:hover),
.goal-input :deep(.el-textarea__inner:focus) {
  box-shadow: none;
  background: var(--bma-sunken);
}
</style>
