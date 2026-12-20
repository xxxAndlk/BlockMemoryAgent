<script setup lang="ts">
// 首页（设计图 I 屏，2026-12-21 按图重做）。
//
// 以前首页是「输入框 + 会话列表 + 右侧概览」，更像一个工作台；设计图要的是
// **概览**：四张指标卡 → Token 趋势 + 最近活动 → 右栏会话/运行环境。
// 首页不再承担发任务入口，主操作改为「新建会话」跳路由页。
//
// 数据口径：
//   - 会话/任务/Token/一次通过率来自后端 GET /api/overview（SQL 聚合，重启后仍准）；
//   - 最近活动取工单 updated_at 倒序（Worker 的状态迁移就是首页要讲的事）；
//   - 右侧会话列表仍用 /api/sessions（需要标题/目录/状态），最多取 30 条；
//   - 预算条是 config.dashboard.daily_token_budget 的**展示参考**，不参与熔断。
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { listSessions } from '@/api/session'
import { listBots, type BotSpec } from '@/api/bots'
import { listTickets, type TicketRow } from '@/api/tickets'
import { getOverview, type OverviewResponse } from '@/api/overview'
import { getCapabilities, getHealth, type CapabilitiesResponse, type HealthResponse } from '@/api/health'
import type { SessionSummary } from '@/types'
import PageHead from '@/components/PageHead.vue'
import { fmtRelative, fmtWhen } from '@/utils/date'
import { statusDotClass } from '@/utils/sessionStatus'
import { formatTokens } from '@/utils/tokens'

const router = useRouter()
const overview = ref<OverviewResponse | null>(null)
const sessions = ref<SessionSummary[]>([])
const bots = ref<BotSpec[]>([])
const tickets = ref<TicketRow[]>([])
const health = ref<HealthResponse | null>(null)
const caps = ref<CapabilitiesResponse | null>(null)
const loading = ref(false)

const RUNNING_SESSION_STATUSES = ['running', 'awaiting_child', 'awaiting_clarify', 'paused_on_child']

async function load() {
  loading.value = true
  try {
    const [ov, ss, bb, tt, hh, cc] = await Promise.all([
      getOverview().catch(() => null),
      listSessions(30).catch(() => [] as SessionSummary[]),
      listBots().catch(() => ({ bots: [] as BotSpec[] })),
      listTickets({ limit: 200 }).catch(() => ({ tickets: [] as TicketRow[] })),
      getHealth().catch(() => null),
      getCapabilities().catch(() => null),
    ])
    overview.value = ov
    sessions.value = ss || []
    bots.value = bb.bots || []
    tickets.value = tt.tickets || []
    health.value = hh
    caps.value = cc
  } finally {
    loading.value = false
  }
}

function botName(id: string): string {
  return bots.value.find((b) => b.id === id)?.name || (id ? id : '路由')
}

/** 首页的大数字口径：M / k / 原值（设计稿 1.28M）。 */
function formatBigTokens(n: number | undefined | null): string {
  const v = Number(n || 0)
  if (!Number.isFinite(v)) return '0'
  if (Math.abs(v) >= 1_000_000) return (v / 1_000_000).toFixed(2).replace(/\.00$/, '').replace(/(\.\d)0$/, '$1') + 'M'
  if (Math.abs(v) >= 1_000) return (v / 1_000).toFixed(1).replace(/\.0$/, '') + 'k'
  return String(Math.round(v))
}

const sessionActive = computed(() => {
  if (overview.value) return overview.value.sessions.active
  return sessions.value.filter((s) => RUNNING_SESSION_STATUSES.includes(s.status)).length
})
const sessionsToday = computed(() => overview.value?.sessions.today ?? 0)
const tasksTotal = computed(() => overview.value?.tasks.total ?? tickets.value.length)
const tasksRunning = computed(() => overview.value?.tasks.running ?? 0)
const queueLength = computed(() => overview.value?.tasks.queue ?? 0)
const pendingAcceptance = computed(() => overview.value?.tasks.pending_acceptance ?? 0)
const tokensToday = computed(() => overview.value?.tokens.today ?? 0)
const tokensYesterday = computed(() => overview.value?.tokens.yesterday ?? 0)
const dailyBudget = computed(() => overview.value?.tokens.daily_budget ?? 0)
const passRate = computed(() => overview.value?.pass_rate.rate ?? 0)
const passSample = computed(() => overview.value?.pass_rate.sample ?? 0)

const tokenDelta = computed(() => {
  // 刚过零点时今天还没消耗，显示 -100% 只会吓人；直接说“今日暂无消耗”。
  if (!tokensYesterday.value) return ''
  if (!tokensToday.value) return '今日暂无消耗'
  const pct = ((tokensToday.value - tokensYesterday.value) / tokensYesterday.value) * 100
  const sign = pct >= 0 ? '+' : ''
  return `较昨日 ${sign}${pct.toFixed(0)}%`
})
const tokenDeltaTone = computed(() => {
  if (!tokensYesterday.value || !tokensToday.value) return 'text-ink-3'
  return tokensToday.value <= tokensYesterday.value ? 'text-success' : 'text-warning'
})

const budgetPct = computed(() => {
  if (!dailyBudget.value || dailyBudget.value < 0) return 0
  return Math.max(0, Math.min(100, Math.round((tokensToday.value / dailyBudget.value) * 100)))
})
const budgetRemaining = computed(() => Math.max(0, dailyBudget.value - tokensToday.value))

const trend = computed(() => overview.value?.token_trend || [])
const trendMax = computed(() => Math.max(1, ...trend.value.map((p) => p.tokens)))
const peakIndex = computed(() => {
  let idx = -1
  let max = -1
  trend.value.forEach((p, i) => {
    if (p.tokens > max) { max = p.tokens; idx = i }
  })
  return idx
})
const trendTotal = computed(() => trend.value.reduce((n, p) => n + p.tokens, 0))
const peakText = computed(() => {
  if (peakIndex.value < 0 || trendTotal.value === 0) return '暂无趋势数据'
  const p = trend.value[peakIndex.value]
  return `峰值 ${p.time} · ${formatTokens(p.tokens)} tokens`
})

/** 工单状态 → 首页活动流的展示（状态点 + 一句话 + 右侧尾巴）。 */
function activityOf(t: TicketRow) {
  const bot = botName(t.bot_id)
  switch (t.status) {
    case 'running':
    case 'assigned':
      return { dot: 'wb-dot wb-dot-primary animate-pulse', text: `${bot} 开始任务「${t.title}」`, tail: '执行中', tone: 'text-primary' }
    case 'pending_acceptance':
      return { dot: 'wb-dot wb-dot-warning', text: `${bot} 完成任务「${t.title}」`, tail: '待验收', tone: 'text-warning' }
    case 'done':
      return { dot: 'wb-dot wb-dot-success', text: `${bot} 完成任务「${t.title}」`, tail: '已完成', tone: 'text-success' }
    case 'failed':
      return { dot: 'wb-dot wb-dot-danger', text: `${bot} 任务失败「${t.title}」`, tail: '失败', tone: 'text-danger' }
    case 'stopped':
      return { dot: 'wb-dot', text: `${bot} 停止任务「${t.title}」`, tail: '已停止', tone: 'text-ink-3' }
    case 'cancelled':
      return { dot: 'wb-dot wb-dot-danger', text: `${bot} 取消任务「${t.title}」`, tail: '已取消', tone: 'text-ink-3' }
    default:
      return { dot: 'wb-dot', text: `${bot} 等待派发「${t.title}」`, tail: '待派', tone: 'text-ink-3' }
  }
}

const recentActivities = computed(() =>
  [...tickets.value]
    .sort((a, b) => new Date(b.updated_at || b.created_at).getTime() - new Date(a.updated_at || a.created_at).getTime())
    .slice(0, 8)
    .map((t) => ({ t, ...activityOf(t) })),
)

const recentSessions = computed(() =>
  [...sessions.value]
    .sort((a, b) => new Date(b.started_at).getTime() - new Date(a.started_at).getTime())
    .slice(0, 8),
)

const defaultWorkDir = computed(() => overview.value?.default_work_dir || caps.value?.default_work_dir || '进程默认目录')
const backendOnline = computed(() => !!health.value?.postgres?.online)
const backendLatency = computed(() => health.value?.postgres?.latency_ms)
const backendDetail = computed(() => {
  if (!health.value) return '未知'
  if (!backendOnline.value) return '离线'
  return `在线${backendLatency.value != null ? ` · ${backendLatency.value}ms` : ''}`
})

function openSession(id: string) {
  router.push({ path: '/session', query: { id } })
}
function newSession() {
  // 新建会话的入口仍是路由页：清空当前工作台，回到输入态（Router 读 ?new=1）。
  router.push({ path: '/router', query: { new: '1' } })
}
onMounted(load)
</script>

<template>
  <div class="space-y-4">
    <PageHead title="首页" desc="进程概览 · 会话、Token 与最近活动">
      <template #actions>
        <button type="button" class="wb-btn-ghost" :disabled="loading" @click="load">
          {{ loading ? '刷新中…' : '刷新' }}
        </button>
        <button type="button" class="wb-btn-grad" @click="newSession">新建会话</button>
      </template>
    </PageHead>

    <!-- 四张指标卡（设计图 I 屏顶部）：数字 + 右侧增量 + 底部标签 -->
    <section class="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <div class="wb-home-stat">
        <div class="flex items-start justify-between gap-2">
          <div class="wb-home-stat-value">{{ sessionActive }}</div>
          <span class="wb-home-stat-delta text-success">今日 +{{ sessionsToday }}</span>
        </div>
        <div class="wb-home-stat-label">活跃会话</div>
      </div>
      <div class="wb-home-stat">
        <div class="flex items-start justify-between gap-2">
          <div class="wb-home-stat-value">{{ tasksTotal }}</div>
          <span class="wb-home-stat-delta text-info">{{ tasksRunning }} 执行中</span>
        </div>
        <div class="wb-home-stat-label">任务总数</div>
      </div>
      <div class="wb-home-stat">
        <div class="flex items-start justify-between gap-2">
          <div class="wb-home-stat-value">{{ formatBigTokens(tokensToday) }}</div>
          <span class="wb-home-stat-delta" :class="tokenDeltaTone">{{ tokenDelta || '今日' }}</span>
        </div>
        <div class="wb-home-stat-label">今日 Token</div>
      </div>
      <div class="wb-home-stat">
        <div class="flex items-start justify-between gap-2">
          <div class="wb-home-stat-value">{{ passSample ? passRate.toFixed(0) + '%' : '—' }}</div>
          <span class="wb-home-stat-delta text-ink-3">{{ passSample ? '近 30 天' : '暂无样本' }}</span>
        </div>
        <div class="wb-home-stat-label">一次通过率</div>
      </div>
    </section>

    <div class="flex flex-col xl:flex-row gap-4 items-start">
      <!-- 左列：Token 趋势 + 最近活动 -->
      <div class="w-full xl:flex-1 min-w-0 space-y-4">
        <section class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title">Token 趋势</span>
            <span class="wb-panel-sub ml-auto">近 12 小时 · 单位 tokens · k = 千</span>
          </div>
          <div class="px-4 pb-3 pt-4">
            <div class="relative h-[156px]">
              <!-- 背景网格：4 等分，颜色由 token 驱动，深浅主题自动跟随 -->
              <div class="pointer-events-none absolute inset-0 flex flex-col justify-between" aria-hidden="true">
                <span v-for="i in 4" :key="i" class="h-px w-full bg-line/60"></span>
              </div>
              <div class="relative flex h-full items-end gap-1.5">
                <div
                  v-for="(p, i) in trend"
                  :key="p.time + i"
                  class="group relative flex h-full flex-1 flex-col justify-end"
                  :title="`${p.time} · ${formatTokens(p.tokens)} tokens`"
                >
                  <div
                    class="w-full rounded-t-[3px] transition-opacity"
                    :class="trendTotal > 0 && i === peakIndex ? 'bg-primary' : 'bg-line-strong/60 group-hover:bg-line-strong'"
                    :style="{ height: Math.max(3, Math.round((p.tokens / trendMax) * 100)) + '%' }"
                  ></div>
                </div>
                <div v-if="!trend.length" class="flex h-full w-full items-center justify-center text-xs text-ink-3">
                  暂无趋势数据
                </div>
                <div v-else-if="trendTotal === 0" class="pointer-events-none absolute inset-0 flex items-center justify-center text-xs text-ink-3">
                  近 12 小时暂无 Token 消耗
                </div>
              </div>
            </div>
            <!-- 小时标签与峰值/合计说明 -->
            <div class="mt-1 flex items-center justify-between gap-1">
              <span
                v-for="(p, i) in trend"
                :key="'l' + p.time + i"
                class="flex-1 text-center text-[10px] tabular-nums"
                :class="trendTotal > 0 && i === peakIndex ? 'text-primary' : 'text-ink-3'"
              >{{ p.time.slice(0, 2) }}</span>
            </div>
            <div class="mt-2 flex items-center justify-between gap-3 text-[11.5px] text-ink-3">
              <span>{{ peakText }}</span>
              <span class="text-ink-2">合计 {{ formatBigTokens(trendTotal) }}</span>
            </div>
          </div>
        </section>

        <section class="wb-panel overflow-hidden">
          <div class="wb-panel-head">
            <span class="wb-panel-title">最近活动</span>
            <span class="wb-panel-sub ml-auto">实时</span>
          </div>
          <div v-if="recentActivities.length">
            <div
              v-for="a in recentActivities"
              :key="a.t.id"
              class="flex min-h-[30px] items-center gap-2 border-b border-line/70 px-4 py-1 last:border-b-0"
            >
              <span class="w-[42px] shrink-0 text-[11px] text-ink-3 tabular-nums">{{ fmtWhen(a.t.updated_at || a.t.created_at) }}</span>
              <span :class="a.dot"></span>
              <span class="min-w-0 flex-1 truncate text-[12.5px] text-ink-2" :title="a.text">{{ a.text }}</span>
              <span class="shrink-0 text-[11px]" :class="a.tone">{{ a.tail }}</span>
            </div>
          </div>
          <div v-else class="wb-empty">暂无活动</div>
        </section>
      </div>

      <!-- 右列：会话 + 运行环境（设计图 I 屏右栏） -->
      <aside class="w-full xl:w-[380px] shrink-0">
        <section class="wb-panel overflow-hidden">
          <div class="wb-panel-head">
            <span class="wb-panel-title">会话</span>
            <span class="wb-panel-sub ml-auto">{{ sessionActive }} 个活跃</span>
          </div>

          <div v-if="recentSessions.length">
            <button
              v-for="s in recentSessions"
              :key="s.id"
              type="button"
              class="flex w-full items-center gap-2 border-b border-line/70 px-4 py-2 text-left transition-colors hover:bg-hover"
              @click="openSession(s.id)"
            >
              <span :class="statusDotClass(s.status)"></span>
              <span class="min-w-0 flex-1">
                <span class="block truncate text-[12.5px] text-ink">{{ s.title || s.goal }}</span>
                <span class="mt-0.5 block truncate font-mono text-[11px] text-ink-3">{{ s.work_dir || '无工作目录' }}</span>
              </span>
              <span class="shrink-0 text-[11px] text-ink-3">{{ fmtRelative(s.started_at) }}</span>
            </button>
          </div>
          <div v-else class="wb-empty">暂无会话</div>

          <div class="space-y-3 border-t border-line px-4 pb-4 pt-3">
            <div
              class="flex w-full items-center gap-2 rounded-md bg-sunken px-3 py-2"
              title="进程默认目录（新会话未选目录时使用）"
            >
              <el-icon class="text-ink-3"><FolderOpened /></el-icon>
              <span class="shrink-0 text-[11.5px] text-ink-3">进程默认目录</span>
              <span class="ml-auto min-w-0 truncate font-mono text-[11.5px] text-ink-2" :title="defaultWorkDir">{{ defaultWorkDir }}</span>
            </div>

            <div class="wb-kv">
              <span class="wb-kv-key w-auto">后端</span>
              <span class="wb-kv-val flex items-center justify-end gap-1.5 text-right">
                <span :class="backendOnline ? 'wb-dot wb-dot-success' : 'wb-dot wb-dot-danger'"></span>
                <span class="text-ink-2">{{ backendDetail }}</span>
              </span>
            </div>

            <template v-if="dailyBudget > 0">
              <div class="wb-kv">
                <span class="wb-kv-key w-auto">今日预算剩余</span>
                <span class="wb-kv-val text-right tabular-nums">{{ formatBigTokens(budgetRemaining) }} / {{ formatBigTokens(dailyBudget) }}</span>
              </div>
              <div class="h-2 overflow-hidden rounded-full bg-sunken">
                <div class="h-full rounded-full bg-primary" :style="{ width: budgetPct + '%' }"></div>
              </div>
            </template>

            <div class="wb-kv">
              <span class="wb-kv-key w-auto">队列长度</span>
              <span class="wb-kv-val text-right">{{ queueLength }} 个待派</span>
            </div>
            <div class="wb-kv">
              <span class="wb-kv-key w-auto">待验收</span>
              <span class="wb-kv-val text-right">{{ pendingAcceptance }} 个任务</span>
            </div>
          </div>
        </section>
      </aside>
    </div>
  </div>
</template>

<style scoped>
/* 指标卡：1px 边框 + 顶部 44px 渐变短线（设计稿 metricTile） */
.wb-home-stat {
  position: relative;
  min-height: 76px;
  padding: 12px 14px 10px;
  border: 1px solid var(--bma-border);
  border-radius: var(--bma-radius);
  background: var(--bma-card);
  overflow: hidden;
}
.wb-home-stat::before {
  content: "";
  position: absolute;
  top: 0;
  left: 14px;
  width: 44px;
  height: 2px;
  border-radius: 0 0 2px 2px;
  background: var(--bma-grad-btn);
}
.wb-home-stat-value {
  font-size: 22px;
  line-height: 1.2;
  font-weight: 600;
  letter-spacing: -0.02em;
  font-variant-numeric: tabular-nums;
  background: var(--bma-grad-hero);
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
}
.wb-home-stat-delta {
  margin-top: 4px;
  font-size: 11.5px;
  font-weight: 500;
  white-space: nowrap;
}
.wb-home-stat-label {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--bma-text-3);
}
</style>
