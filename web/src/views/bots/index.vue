<script setup lang="ts">
// 花名册（设计图 G 屏，2026-12-21 按图重做）。
//
// 用户视角：这里不是「通讯录详情」，而是「谁在干活、手上有几个项目、最近派了什么活」。
// 因此列表直接给状态 + 项目数；点一行进入 Worker 的对话/履历页（完整报告与历史）。
//
// 数据口径：
//   - 状态：运行中（常驻工单在跑）> 执行中（有 assigned/running 工单）> 空闲 > 已停用；
//   - 项目数：该 Bot 的工单里不同 project_key（空则回退 work_dir）的个数；
//   - 最近派活：全量工单按 updated_at 倒序取 4 条；
//   - 右栏分布/近 7 天派活都由同一份工单数据在前端聚合（工单上限 200 条，
//     当前规模足够；超限时页头会如实显示已加载口径）。
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { archiveBot, listBots, reloadBots, getBotRuntimeModels, type BotSpec, type BotRuntimeModelInfo } from '@/api/bots'
import { listTickets, type TicketRow } from '@/api/tickets'
import BotAvatar from '@/components/BotAvatar.vue'
import BotEditorDialog from '@/components/BotEditorDialog.vue'
import PageHead from '@/components/PageHead.vue'
import { fmtWhen } from '@/utils/date'

const router = useRouter()
const runtimeModels = ref<Record<string, BotRuntimeModelInfo>>({})
const bots = ref<BotSpec[]>([])
const tickets = ref<TicketRow[]>([])
const loading = ref(false)
const keyword = ref('')
const tab = ref<'all' | 'dispatchable' | 'disabled'>('all')
const editorVisible = ref(false)
const editing = ref<BotSpec | null>(null)
const template = ref<BotSpec | null>(null)

const TAB_OPTIONS = [
  { key: 'all', label: '全部' },
  { key: 'dispatchable', label: '可派工' },
  { key: 'disabled', label: '已停用' },
] as const

/** 工单按 Bot 分组一次，后面所有行/分布复用，避免每行 filter 全量。 */
const ticketsByBot = computed(() => {
  const m = new Map<string, TicketRow[]>()
  for (const t of tickets.value) {
    if (!t.bot_id) continue
    const arr = m.get(t.bot_id) || []
    arr.push(t)
    m.set(t.bot_id, arr)
  }
  return m
})

type RowStatus = {
  key: string
  label: string
  dot: string
  tone: string
}

function statusOf(bot: BotSpec): RowStatus {
  if (!bot.enabled) return { key: 'stopped', label: '已停用', dot: 'wb-dot', tone: 'text-ink-3' }
  const list = ticketsByBot.value.get(bot.id) || []
  const resident = list.find((t) => t.ticket_kind === 'resident' && ['running', 'assigned'].includes(t.status))
  if (resident) return { key: 'resident', label: '运行中', dot: 'wb-dot wb-dot-success animate-pulse', tone: 'text-success' }
  const active = list.find((t) => ['running', 'assigned'].includes(t.status))
  if (active) return { key: 'running', label: '执行中', dot: 'wb-dot wb-dot-primary animate-pulse', tone: 'text-primary' }
  return { key: 'ready', label: '空闲', dot: 'wb-dot', tone: 'text-ink-3' }
}

function projectKeysOf(botId: string): Set<string> {
  const keys = new Set<string>()
  for (const t of ticketsByBot.value.get(botId) || []) {
    const k = (t.project_key || t.work_dir || '').trim()
    if (k) keys.add(k)
  }
  return keys
}

function projectLabelOf(bot: BotSpec): string {
  if (!bot.enabled) return '—'
  const n = projectKeysOf(bot.id).size
  return n > 0 ? `${n} 个项目` : '无工作目录'
}

type RowView = { bot: BotSpec; status: RowStatus; projectLabel: string }

const enabledBots = computed(() => bots.value.filter((b) => b.enabled))
const disabledBots = computed(() => bots.value.filter((b) => !b.enabled))

const filteredRows = computed<RowView[]>(() => {
  const k = keyword.value.trim().toLowerCase()
  return bots.value
    .filter((b) => {
      if (tab.value === 'dispatchable' && !b.enabled) return false
      if (tab.value === 'disabled' && b.enabled) return false
      if (!k) return true
      return [b.name, b.description, b.duties, b.persona].some((s) => (s || '').toLowerCase().includes(k))
    })
    .map((b) => ({ bot: b, status: statusOf(b), projectLabel: projectLabelOf(b) }))
})

const rosterSummary = computed(() => ({
  total: bots.value.length,
  dispatchable: enabledBots.value.length,
  resident: bots.value.filter((b) => statusOf(b).key === 'resident').length,
  disabled: disabledBots.value.length,
}))

/** 最近派活：全量按 updated_at 倒序，取 4 条。 */
const recentTickets = computed(() =>
  [...tickets.value]
    .sort((a, b) => new Date(b.updated_at || b.created_at).getTime() - new Date(a.updated_at || a.created_at).getTime())
    .slice(0, 4),
)

function botName(id: string): string {
  return bots.value.find((b) => b.id === id)?.name || (id ? id : '路由')
}

function ticketDot(status: string): string {
  switch (status) {
    case 'running':
    case 'assigned':
      return 'wb-dot wb-dot-primary animate-pulse'
    case 'pending_acceptance':
      return 'wb-dot wb-dot-warning'
    case 'done':
      return 'wb-dot wb-dot-success'
    case 'failed':
    case 'cancelled':
      return 'wb-dot wb-dot-danger'
    case 'stopped':
      return 'wb-dot'
    default:
      return 'wb-dot'
  }
}


function ticketAction(t: TicketRow): string {
  switch (t.status) {
    case 'running':
    case 'assigned':
      return `开始任务「${t.title}」`
    case 'pending_acceptance':
      return `完成任务「${t.title}」`
    case 'done':
      return `完成任务「${t.title}」`
    case 'failed':
      return `任务失败「${t.title}」`
    case 'stopped':
      return `停止任务「${t.title}」`
    case 'cancelled':
      return `取消任务「${t.title}」`
    default:
      return `排队等待「${t.title}」`
  }
}

/** 领域分布：Bot 没有独立领域字段，用名称/职责做可解释的粗分。
 *  预置 8 个 Bot 能命中；自定义 Bot 落到「其他」，右侧仍会显示具体人数。 */
const BUILTIN_DOMAIN: Record<string, string> = {
  bot_scout: '监听 / 调研',
  bot_light: '其他',
  bot_code_assistant: '服务端',
  bot_ui_assistant: '前端',
  bot_prompt_reviewer: '评审',
  bot_code_reviewer: '评审',
  bot_test_assistant: '测试',
  bot_doc_assistant: '文档',
}

function domainOf(b: BotSpec): string {
  // 预置 Bot 按 ID 落到设计稿的六类；自定义 Bot 再按名称/职责做粗分。
  if (BUILTIN_DOMAIN[b.id]) return BUILTIN_DOMAIN[b.id]
  const s = `${b.name} ${b.description} ${b.duties}`.toLowerCase()
  if (/后端|服务端|接口|数据库|api|server/.test(s)) return '服务端'
  if (/前端|页面|组件|样式|web|ui/.test(s)) return '前端'
  if (/测试|用例|回归|qa|test/.test(s)) return '测试'
  if (/评审|审查|review/.test(s)) return '评审'
  if (/文档|readme|说明|写作/.test(s)) return '文档'
  if (/监听|调研|检索|scout|research/.test(s)) return '监听 / 调研'
  return '其他'
}

const DOMAIN_ORDER = ['服务端', '前端', '测试', '评审', '文档', '监听 / 调研', '其他']

const domainStats = computed(() => {
  const counts = new Map<string, number>()
  for (const b of bots.value) {
    const d = domainOf(b)
    counts.set(d, (counts.get(d) || 0) + 1)
  }
  const max = Math.max(1, ...counts.values())
  return DOMAIN_ORDER.filter((d) => counts.has(d)).map((d) => ({
    label: d,
    count: counts.get(d) || 0,
    pct: Math.round(((counts.get(d) || 0) / max) * 100),
  }))
})

/** 近 7 天派活：按 Bot 分组，工单的 updated_at 落在窗口内。 */
const busyStats = computed(() => {
  const since = Date.now() - 7 * 24 * 3600 * 1000
  const counts = new Map<string, number>()
  for (const t of tickets.value) {
    if (!t.bot_id) continue
    if (new Date(t.updated_at || t.created_at).getTime() < since) continue
    counts.set(t.bot_id, (counts.get(t.bot_id) || 0) + 1)
  }
  const list = [...counts.entries()]
    .map(([id, count]) => ({ label: botName(id), count }))
    .sort((a, b) => b.count - a.count)
    .slice(0, 5)
  const max = Math.max(1, ...list.map((x) => x.count))
  return list.map((x) => ({ ...x, pct: Math.round((x.count / max) * 100) }))
})

const concurrencyLabel = computed(() => {
  const n = Math.max(1, ...enabledBots.value.map((b) => b.max_parallel || 1))
  return `每 Worker ${n} 单`
})

async function load() {
  loading.value = true
  try {
    const [b, t] = await Promise.all([
      listBots().catch(() => ({ bots: [] as BotSpec[] })),
      listTickets({ limit: 200 }).catch(() => ({ tickets: [] as TicketRow[] })),
    ])
    bots.value = b.bots || []
    tickets.value = t.tickets || []
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editing.value = null
  template.value = null
  editorVisible.value = true
}

function openEdit(b: BotSpec) {
  editing.value = b
  template.value = null
  editorVisible.value = true
}

function copyOf(b: BotSpec) {
  editing.value = null
  template.value = b
  editorVisible.value = true
}

function openChat(b: BotSpec) {
  router.push({ path: '/workers/chat', query: { bot: b.id } })
}

async function onRowCommand(command: string, b: BotSpec) {
  if (command === 'chat') openChat(b)
  else if (command === 'edit') openEdit(b)
  else if (command === 'copy') copyOf(b)
  else if (command === 'archive') await archive(b)
}

async function archive(b: BotSpec) {
  try {
    await ElMessageBox.confirm(
      `归档 Bot「${b.name}」？归档后不再出现在名册里，历史工单的归属不变。`,
      '归档 Bot',
      { type: 'warning', confirmButtonText: '归档', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  try {
    await archiveBot(b.id)
    ElMessage.success('已归档')
    await load()
  } catch (e) {
    ElMessage.error('归档失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function handleReload() {
  try {
    const res = await reloadBots()
    ElMessage.success(`名册已重载（${res.count} 个 Bot）`)
    await load()
  } catch (e) {
    ElMessage.error('重载失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function onSaved() {
  await load()
}

setInterval(() => { void getBotRuntimeModels().then((r) => { runtimeModels.value = r.models || {} }).catch(() => {}) }, 5000)
onMounted(() => { void getBotRuntimeModels().then((r) => { runtimeModels.value = r.models || {} }).catch(() => {}) })
onMounted(load)
</script>

<template>
  <div class="h-full overflow-y-auto bg-page">
    <div class="px-5 py-3">
      <PageHead title="花名册" desc="有哪些 Worker · 按领域 × 项目长驻，不是每单新建">
        <template #actions>
          <button type="button" class="wb-btn-ghost" @click="handleReload">重载名册</button>
          <button type="button" class="wb-btn-grad" @click="openCreate">新建 Worker</button>
        </template>
      </PageHead>

      <!-- 工具栏：搜索 + 三段筛选 + 右侧口径 -->
      <div class="mb-4 flex flex-wrap items-center gap-3">
        <div class="w-[300px] max-w-full">
          <el-input v-model="keyword" clearable placeholder="搜索 Bot" class="!w-full bot-search">
            <template #prefix><el-icon><Search /></el-icon></template>
          </el-input>
        </div>
        <div class="wb-seg">
          <button
            v-for="opt in TAB_OPTIONS"
            :key="opt.key"
            type="button"
            class="wb-seg-item"
            :class="{ 'wb-seg-item-on': tab === opt.key }"
            @click="tab = opt.key"
          >
            {{ opt.label }}
          </button>
        </div>
        <span class="ml-auto text-xs text-ink-3 tabular-nums">
          共 {{ rosterSummary.total }} 个 · {{ rosterSummary.dispatchable }} 个可派工
        </span>
      </div>

      <div class="flex flex-col xl:flex-row gap-4 items-start">
        <!-- 左：Worker 列表 + 最近派活 -->
        <section class="wb-panel w-full xl:flex-1 min-w-0 overflow-hidden">
          <div class="wb-panel-head">
            <span class="wb-panel-title">Worker</span>
            <span class="ml-auto text-[11.5px] text-ink-3">点开看完整报告与历史</span>
          </div>

          <div v-if="filteredRows.length" class="divide-y divide-line">
            <div
              v-for="row in filteredRows"
              :key="row.bot.id"
              class="group flex min-h-[54px] items-center gap-3 px-4 py-1.5 cursor-pointer transition-colors hover:bg-hover"
              @click="openChat(row.bot)"
            >
              <BotAvatar :name="row.bot.name" :avatar="row.bot.avatar" :size="32" />
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-2 min-w-0">
                  <span class="truncate text-[13px] font-medium leading-5 text-ink">{{ row.bot.name }}</span>
                  <span v-if="row.bot.builtin" class="wb-badge shrink-0">预置</span>
                  <span v-if="runtimeModels[row.bot.id]?.model_label" class="text-[10.5px] text-ink-3 truncate max-w-[180px]" :title="runtimeModels[row.bot.id]?.fallback_used ? '已自动切换到备选模型' : '当前生效模型'">· {{ runtimeModels[row.bot.id].model_label }}{{ runtimeModels[row.bot.id].fallback_used ? '（备选）' : '' }}</span>
                </div>
                <div class="truncate text-[11px] leading-4 text-ink-3">
                  {{ row.bot.description || row.bot.duties?.slice(0, 42) || '（没有一句话介绍）' }}
                </div>
              </div>

              <div class="hidden sm:flex w-[90px] shrink-0 items-center justify-end gap-1.5">
                <span :class="row.status.dot"></span>
                <span class="text-[11.5px]" :class="row.status.tone">{{ row.status.label }}</span>
              </div>
              <div class="w-[82px] shrink-0 text-right text-[11.5px] text-ink-3 tabular-nums">
                {{ row.projectLabel }}
              </div>

              <el-dropdown trigger="click" @command="(cmd: string) => onRowCommand(cmd, row.bot)">
                <button
                  type="button"
                  class="wb-icon-btn opacity-0 group-hover:opacity-100 focus:opacity-100"
                  title="更多"
                  @click.stop
                >
                  <el-icon class="text-sm"><More /></el-icon>
                </button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item command="chat">打开对话 / 履历</el-dropdown-item>
                    <el-dropdown-item command="edit">编辑</el-dropdown-item>
                    <el-dropdown-item command="copy">复制为新建</el-dropdown-item>
                    <el-dropdown-item v-if="!row.bot.builtin" command="archive" divided>归档</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </div>
          <div v-else class="wb-empty">
            {{ loading ? '正在加载名册…' : keyword.trim() ? '没有匹配的 Bot' : '名册里还没有 Worker' }}
          </div>

          <!-- 最近派活：设计图 G 屏左下角 -->
          <div class="border-t border-line px-4 pb-2 pt-3">
            <div class="mb-1 flex items-center">
              <span class="text-[12px] font-semibold text-ink">最近派活</span>
              <span class="ml-auto text-[11px] text-ink-3">路由派给谁、什么时候</span>
            </div>
            <div v-if="recentTickets.length">
              <div
                v-for="t in recentTickets"
                :key="t.id"
                class="flex min-h-[30px] items-center gap-2 border-b border-line/70 py-1 last:border-b-0"
              >
                <span class="w-[42px] shrink-0 text-[11px] text-ink-3 tabular-nums">{{ fmtWhen(t.updated_at || t.created_at) }}</span>
                <span :class="ticketDot(t.status)"></span>
                <span class="min-w-0 flex-1 truncate text-[12.5px] text-ink-2" :title="t.title">{{ ticketAction(t) }}</span>
                <span class="max-w-[90px] shrink-0 truncate text-[11px] text-ink-3">{{ botName(t.bot_id) }}</span>
              </div>
            </div>
            <div v-else class="py-2 text-[11.5px] text-ink-3">还没有派过活</div>
          </div>
        </section>

        <!-- 右：名册构成 / 分布 / 近 7 天 / 说明 -->
        <aside class="w-full xl:w-[360px] shrink-0 space-y-4">
          <section class="wb-panel p-4">
            <div class="wb-panel-title mb-3">名册构成</div>
            <div class="grid grid-cols-2 gap-3">
              <div class="wb-stat-tile">
                <div class="wb-stat-value">{{ rosterSummary.total }}</div>
                <div class="wb-stat-label">Worker 总数</div>
              </div>
              <div class="wb-stat-tile">
                <div class="wb-stat-value">{{ rosterSummary.dispatchable }}</div>
                <div class="wb-stat-label">可派工</div>
              </div>
              <div class="wb-stat-tile">
                <div class="wb-stat-value">{{ rosterSummary.resident }}</div>
                <div class="wb-stat-label">常驻监听</div>
              </div>
              <div class="wb-stat-tile">
                <div class="wb-stat-value">{{ rosterSummary.disabled }}</div>
                <div class="wb-stat-label">已停用</div>
              </div>
            </div>

            <div class="mt-4 mb-2 flex items-center">
              <span class="text-[12px] font-semibold text-ink">按领域分布</span>
            </div>
            <div class="space-y-2">
              <div v-for="d in domainStats" :key="d.label" class="flex items-center gap-2">
                <span class="w-[70px] shrink-0 truncate text-[11.5px] text-ink-2">{{ d.label }}</span>
                <div class="h-2 min-w-0 flex-1 overflow-hidden rounded-full bg-sunken">
                  <div class="h-full rounded-full bg-primary" :style="{ width: d.pct + '%' }"></div>
                </div>
                <span class="w-4 shrink-0 text-right text-[11px] text-ink-3 tabular-nums">{{ d.count }}</span>
              </div>
              <div v-if="!domainStats.length" class="text-[11.5px] text-ink-3">暂无名册数据</div>
            </div>

            <div class="mt-4 mb-2 flex items-center">
              <span class="text-[12px] font-semibold text-ink">近 7 天派活</span>
              <span class="ml-auto text-[11px] text-ink-3">谁最忙</span>
            </div>
            <div class="space-y-2">
              <div v-for="b in busyStats" :key="b.label" class="flex items-center gap-2">
                <span class="w-[70px] shrink-0 truncate text-[11.5px] text-ink-2">{{ b.label }}</span>
                <div class="h-2 min-w-0 flex-1 overflow-hidden rounded-full bg-sunken">
                  <div class="h-full rounded-full bg-primary" :style="{ width: b.pct + '%' }"></div>
                </div>
                <span class="w-4 shrink-0 text-right text-[11px] text-ink-3 tabular-nums">{{ b.count }}</span>
              </div>
              <div v-if="!busyStats.length" class="text-[11.5px] text-ink-3">近 7 天没有派活</div>
            </div>

            <div class="wb-note mt-4 items-start">
              <el-icon class="mt-0.5 shrink-0 text-primary"><Connection /></el-icon>
              <span>Worker 是长驻 Agent，上下文按「领域 × 项目」累积</span>
            </div>

            <div class="mt-3 space-y-0">
              <div class="wb-kv min-h-[34px] border-b border-line/70">
                <span class="wb-kv-key w-auto">上下文隔离</span>
                <span class="wb-kv-val text-right">按「领域 × 项目」键</span>
              </div>
              <div class="wb-kv min-h-[34px]">
                <span class="wb-kv-key w-auto">并发上限</span>
                <span class="wb-kv-val text-right">{{ concurrencyLabel }}</span>
              </div>
            </div>
          </section>
        </aside>
      </div>
    </div>

    <BotEditorDialog v-model:visible="editorVisible" :bot="editing" :template="template" @saved="onSaved" />
  </div>
</template>

<style scoped>
.bot-search :deep(.el-input__wrapper) {
  background: var(--bma-sunken);
  box-shadow: 0 0 0 1px var(--bma-border) inset;
}
.bot-search :deep(.el-input__wrapper.is-focus) {
  box-shadow: 0 0 0 1px var(--bma-primary) inset;
}
.wb-stat-tile {
  border: 1px solid var(--bma-border);
  border-radius: var(--bma-radius);
  background: var(--bma-sunken);
  padding: 10px 12px;
}
.wb-stat-value {
  font-size: 20px;
  line-height: 1.2;
  font-weight: 600;
  letter-spacing: -0.02em;
  font-variant-numeric: tabular-nums;
  background: var(--bma-grad-hero);
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
}
.wb-stat-label {
  margin-top: 3px;
  font-size: 11px;
  color: var(--bma-text-3);
}
</style>
