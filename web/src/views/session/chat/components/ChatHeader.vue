<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import type { Session, AgentNode, SessionDirective, SessionReminder } from '@/types'
import { getAcceptanceControl, getSessionDirective, resumeAcceptance, skipAcceptance, type AcceptanceControlState } from '@/api/session'

const props = defineProps<{
  session: Session | null
  agents: AgentNode[]
  /** 有真实待澄清提问（区分 awaiting_clarify 的双语义："待澄清" vs "已停止"停放态）。
   *  2026-10-16 统一停止交互：中断/软停止/终止 三按钮已移除，停止统一走发送区按钮。 */
  clarifyActive?: boolean
}>()

const emit = defineEmits<{ (e: 'open-monitor'): void }>()

// 设计稿 B/C 屏顶栏（y=0..60）只有左右两端的东西：
//   左：路由头像 + 「路由」标签（跟在第一条消息上方，不在这里）
//   右：需求胶囊（渐变底）+ 时间 + 「我」头像
// **没有**大标题、没有状态 tag、没有「对话/监控」按钮。
//
// 这里保留一个极简的顶栏：左侧只放会话状态（失败/运行中）这一个必要信号，
// 右侧是需求胶囊 + 「我」。其余（验收控制、Agent 链、指令徽标、软停止倒计时）
// 收进右侧「⋯」菜单——它们是真功能，但不能按设计稿之前的密度堆在顶栏上。
//
// 2026-12-06 用户要求「全部复刻设计稿」，所以默认折叠；需要时点开。

/** 用户主动"终止"的会话：后端落 error 态 + Result="cancelled by user"（见 service_react.cancel），
 *  但这是预期内的中止，不该和真失败共用红色"失败"——单列"已终止"。 */
const userCancelled = computed(
  () => props.session?.status === 'error' && (props.session?.result || '').includes('cancelled by user'),
)

const statusColor = computed(() => {
  if (!props.session) return 'text-ink-2'
  if (userCancelled.value) return 'text-ink-3'
  switch (props.session.status) {
    case 'running': return props.session.destroy_at ? 'text-warning' : 'text-primary'
    case 'completed': return 'text-success'
    case 'error': return 'text-danger'
    case 'paused_on_child': return 'text-warning'
    case 'awaiting_clarify': return 'text-warning'
    case 'awaiting_child': return 'text-info'
    default: return 'text-ink-2'
  }
})

const statusLabel = computed(() => {
  if (!props.session) return '未连接'
  if (userCancelled.value) return '已终止'
  if (props.session.destroy_at) return '停止中'
  switch (props.session.status) {
    case 'running': return '运行中'
    case 'completed': return '已完成'
    case 'error': return '失败'
    case 'paused_on_child': return '子 Agent 暂停'
    // awaiting_clarify 双语义：有真实提问=待澄清；无（用户停止后的停放态）=已停止。
    case 'awaiting_clarify': return props.clarifyActive ? '待澄清' : '已停止'
    case 'awaiting_child': return '挂起等待子 Agent'
    default: return props.session.status
  }
})

/** 只在"值得说"的状态下显示徽标：已完成/运行中是常态，不必占位。 */
const statusWorthShowing = computed(() =>
  !!props.session && (props.session.status === 'error' || props.session.destroy_at || props.session.status === 'awaiting_clarify'),
)

// ---------------------------------------------------------------------------
// 验收控制面（2026-11-24 WP0 §9.4）：跳过/恢复必须有一等 UI 入口，不能只能靠
// 自然语言或改 YAML。徽标展示 skip/运行中/已关闭，点击可切换。
// ---------------------------------------------------------------------------
const acceptanceCtl = ref<AcceptanceControlState | null>(null)
const acceptanceBusy = ref(false)

async function refreshAcceptance() {
  const id = props.session?.id
  if (!id) { acceptanceCtl.value = null; return }
  try {
    const st = await getAcceptanceControl(id)
    if (props.session?.id === id) acceptanceCtl.value = st
  } catch { /* 未接线/网络失败：不报警，只是不显示徽标 */ }
}

watch(() => props.session?.id, () => { void refreshAcceptance() }, { immediate: true })

const acceptanceBadge = computed(() => {
  const st = acceptanceCtl.value
  if (!st || !st.enabled || !st.control) return null
  const c = st.control
  if (c.skip_acceptance) {
    return { text: '验收已跳过', type: 'warning' as const, title: c.skip_reason || '当前任务链已跳过验收（点击可恢复）' }
  }
  if ((c.state || '') === 'running' || (c.state || '') === 'dispatching' || (st.active || 0) > 0) {
    return { text: `验收运行中${c.acceptance_generation ? ` gen${c.acceptance_generation}` : ''}`, type: 'info' as const, title: '测试助手正在独立复核（点击可跳过当前验收）' }
  }
  if (c.tester_mode_snapshot === 'off') return { text: '验收已关闭', type: 'info' as const, title: '工作目录 tester.yaml mode=off（在项目页关闭）' }
  return null
})

async function toggleAcceptance() {
  const id = props.session?.id
  const st = acceptanceCtl.value
  if (!id || !st?.control || acceptanceBusy.value) return
  acceptanceBusy.value = true
  try {
    if (st.control.skip_acceptance) {
      await resumeAcceptance(id)
      ElMessage.success('已恢复验收：后续终答重新按工作目录配置判定')
    } else {
      await skipAcceptance(id, '用户在会话头显式跳过')
      ElMessage.success('已跳过当前任务链验收：测试助手不再派发（返工与复验同样继承）')
    }
    await refreshAcceptance()
  } catch (e) {
    ElMessage.error('验收控制失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    acceptanceBusy.value = false
  }
}

// 销毁倒计时（任务 21 遗留同步）：软停止后 destroy_at 非空，
// 每秒刷新"销毁 MM:SS"；续跑/到期后后端清空字段，倒计时消失。
const nowTs = ref(Date.now())
let timer: ReturnType<typeof setInterval> | null = null

onMounted(() => {
  timer = setInterval(() => { nowTs.value = Date.now() }, 1000)
})
onUnmounted(() => { if (timer) clearInterval(timer) })

const destroyCountdown = computed(() => {
  const at = props.session?.destroy_at
  if (!at) return ''
  const remain = new Date(at).getTime() - nowTs.value
  if (remain <= 0) return '销毁 00:00'
  const mm = Math.floor(remain / 60000)
  const ss = Math.floor((remain % 60000) / 1000)
  return `销毁 ${String(mm).padStart(2, '0')}:${String(ss).padStart(2, '0')}`
})

const chain = computed(() => {
  if (!props.agents.length) return [] as AgentNode[]
  // 按 type 排序: meta -> domain -> subdomain -> assistant
  const order = ['meta', 'domain', 'subdomain', 'assistant']
  return [...props.agents].sort((a, b) =>
    (order.indexOf(a.type) - order.indexOf(b.type)) || a.name.localeCompare(b.name))
})

// 存活判定（2026-10 用户诉求：续话反复新建子 Agent，顶栏只该看"还活着的"）：
// meta 常驻（回主会话入口）；其余 hot=true（运行中/热驻可唤醒）或 running 才算存活，
// 休眠（已销毁）与终态不再占展示位。hot 缺失的旧后端兜底按 running 算。
function isAlive(a: AgentNode): boolean {
  if (a.type === 'meta' || a.inst_id === 'meta') return true
  if (a.hot === undefined) return a.status === 'running'
  return a.hot || a.status === 'running'
}

const aliveChain = computed(() => chain.value.filter(isAlive))
const aliveCount = computed(
  () => aliveChain.value.filter((a) => a.type !== 'meta' && a.inst_id !== 'meta').length,
)

// 列表弹窗入口的显隐：有存活子 Agent，或当前选中着某个 Agent（可能已死，要留回主会话的路）才显示。
const route = useRoute()
const router = useRouter()
const selectedId = computed(() => (route.query.agent as string) || '')
const showAgentEntry = computed(() => aliveCount.value > 0 || !!selectedId.value)
const agentListVisible = ref(false)

function handleChainClick(a: AgentNode) {
  const q = { ...route.query }
  if (a.type === 'meta' || a.inst_id === 'meta') delete q.agent
  else q.agent = a.inst_id
  void router.replace({ query: q })
  agentListVisible.value = false
}

function nodeColor(type: string) {
  if (type === 'meta') return 'text-primary'
  if (type === 'domain') return 'text-purple-400'
  if (type === 'subdomain') return 'text-fuchsia-400'
  if (type === 'assistant') return 'text-emerald-400'
  return 'text-ink-2'
}

/** 活/死指示：hot 缺失（旧后端）不额外标注；其余按 status+hot 给圆点与文案。 */
const TERMINAL_STATUS = new Set(['done', 'failed', 'error', 'cancelled', 'delivered-unverified'])
interface NodeLiveBadge { dot: string; text: string }

function nodeLiveBadge(a: AgentNode): NodeLiveBadge | null {
  if (a.hot === undefined) return null
  if (a.status === 'running') return { dot: 'bg-success animate-pulse', text: '运行中' }
  if (a.status === 'idle') {
    return a.hot
      ? { dot: 'bg-warning', text: '热驻' } // 可唤醒
      : { dot: 'bg-ink-3', text: '休眠' } // 已销毁，复用时自动冷恢复
  }
  if (TERMINAL_STATUS.has(a.status)) return { dot: 'bg-ink-3', text: '已结束' }
  return null // 未覆盖状态（paused 等）不强行归类
}

/** inst_id → 活/死徽标，模板按 key 取值避免重复计算。 */
const liveBadges = computed(() => {
  const m = new Map<string, NodeLiveBadge>()
  for (const a of chain.value) {
    const b = nodeLiveBadge(a)
    if (b) m.set(a.inst_id, b)
  }
  return m
})

// ── 会话指令徽标（2026-10-18）：绑定会话即 5s 轮询 GET /sessions/:id/directive
//（会话切换/组件卸载清理定时器；directive 为 null 或 mode=normal 时不显示）。 ──
const DIRECTIVE_POLL_MS = 5000
const directive = ref<SessionDirective | null>(null)
const pendingReminders = ref<SessionReminder[]>([])
let directiveTimer: ReturnType<typeof setInterval> | null = null

async function pollDirective() {
  const id = props.session?.id
  if (!id) return
  try {
    const view = await getSessionDirective(id)
    if (props.session?.id !== id) return // 返回期间已切换会话，丢弃
    directive.value = view.directive
    pendingReminders.value = view.pending_reminders || []
  } catch { /* 静默：不打断头部展示，下个周期再试 */ }
}

function stopDirectiveTimer() {
  if (directiveTimer) {
    clearInterval(directiveTimer)
    directiveTimer = null
  }
}

watch(
  () => props.session?.id,
  (id) => {
    stopDirectiveTimer()
    directive.value = null
    pendingReminders.value = []
    if (!id) return
    void pollDirective()
    directiveTimer = setInterval(() => { void pollDirective() }, DIRECTIVE_POLL_MS)
  },
  { immediate: true },
)
onUnmounted(stopDirectiveTimer)

interface DirectiveBadge { type: 'primary' | 'warning' | 'success' | 'danger'; text: string }

const directiveBadge = computed<DirectiveBadge | null>(() => {
  const d = directive.value
  if (!d || d.mode === 'normal') return null
  if (d.status === 'active') {
    if (d.mode === 'goal') return { type: 'primary', text: `目标·第${d.turn_count}轮` }
    const min = d.loop_interval_sec / 60
    return { type: 'warning', text: `循环·每${Number.isInteger(min) ? min : min.toFixed(1)}分钟` }
  }
  if (d.status === 'complete') return { type: 'success', text: '目标达成' }
  if (d.status === 'failed') return { type: 'danger', text: '指令停止·预算' }
  return null // stopped：指令已被用户切回普通等场景停止，不显示
})

const directiveBadgeTitle = computed(() => {
  const d = directive.value
  if (!d) return ''
  let t = `${d.objective}\n${d.last_eval}`
  if (pendingReminders.value.length) t += `\n待触发回查 ${pendingReminders.value.length} 条`
  return t
})

/** 「⋯」菜单的展开态：验收控制、指令徽标、Agent 链都收在这里。 */
const moreOpen = ref(false)
// 「⋯」恒显示：监控面板入口在里面（设计稿的顶栏没有位置放它）。
const hasMore = computed(() => true)
</script>

<template>
  <!-- 设计稿 B/C 屏的顶栏（高 48，与侧栏品牌行对齐）：
       左「路由」，右「需求胶囊 + 我」。
       标题、状态 tag、Agent 链全部收进右侧「⋯」——默认只留设计稿有的东西。 -->
  <div class="h-header shrink-0 flex items-center gap-3 px-5 border-b border-line bg-card">
    <!-- 左：路由标识（与消息区的路由头像同一视觉语言） -->
    <span class="wb-avatar-router !w-6 !h-6">
      <el-icon class="text-xs"><Compass /></el-icon>
    </span>
    <span class="text-[13px] font-semibold text-ink">路由</span>

    <!-- 状态徽标：只在异常/待澄清时出现（正常态不占位） -->
    <el-tag v-if="statusWorthShowing" size="small" effect="plain"
            class="!bg-transparent !border-line scale-90 shrink-0"
            :class="statusColor">{{ statusLabel }}</el-tag>

    <div class="flex-1" />

    <!-- 右：需求胶囊（设计稿 x=903 y=24 w=209 h=30 渐变底）+ 时间 + 「我」头像 -->
    <span v-if="session?.goal" class="wb-bubble-me hidden sm:inline-flex" :title="session.goal">
      {{ session.title || session.goal }}
    </span>
    <span class="wb-avatar-me" title="我">我</span>

    <!-- 「⋯」：验收控制 / 指令徽标 / Agent 链 / 软停止倒计时 -->
    <el-popover v-if="hasMore" v-model:visible="moreOpen" placement="bottom-end" :width="300" trigger="click">
      <template #reference>
        <button type="button" class="wb-icon-btn shrink-0" title="更多">
          <el-icon class="text-sm"><MoreFilled /></el-icon>
        </button>
      </template>
      <div class="flex flex-col gap-2 text-xs">
        <button type="button"
                class="w-full flex items-center justify-between rounded px-2 py-1.5 text-left hover:bg-page"
                @click="emit('open-monitor')">
          <span class="text-ink-2">监控面板</span>
          <span class="text-ink-3">事件流与日志 ›</span>
        </button>
        <div v-if="destroyCountdown" class="text-warning font-mono">{{ destroyCountdown }}</div>
        <button v-if="directiveBadge" type="button"
                class="w-full flex items-center justify-between rounded px-2 py-1.5 text-left hover:bg-page"
                :title="directiveBadgeTitle">
          <span class="text-ink-2">会话指令</span>
          <span :class="statusColor">{{ directiveBadge.text }}</span>
        </button>
        <button v-if="acceptanceBadge" type="button"
                class="w-full flex items-center justify-between rounded px-2 py-1.5 text-left hover:bg-page"
                :title="acceptanceBadge.title" :disabled="acceptanceBusy" @click="toggleAcceptance">
          <span class="text-ink-2">验收</span>
          <span class="text-ink">{{ acceptanceBadge.text }}</span>
        </button>
        <div v-if="showAgentEntry">
          <div class="px-2 pb-1 text-[11px] text-ink-3">存活 Agent（{{ aliveCount }}）</div>
          <div class="max-h-72 overflow-y-auto">
            <button v-for="a in aliveChain" :key="a.inst_id"
                    class="w-full flex items-center gap-1.5 rounded px-2 py-1.5 text-left transition-colors hover:bg-page"
                    :class="a.inst_id === selectedId ? 'ring-1 ring-primary' : ''"
                    @click="handleChainClick(a)">
              <span v-if="liveBadges.get(a.inst_id)"
                    class="shrink-0 inline-block w-1.5 h-1.5 rounded-full"
                    :class="liveBadges.get(a.inst_id)!.dot"></span>
              <span class="flex-1 min-w-0 truncate" :class="nodeColor(a.type)">{{ a.name }}</span>
              <span v-if="liveBadges.get(a.inst_id)" class="shrink-0 text-[10px] text-ink-3">
                {{ liveBadges.get(a.inst_id)!.text }}
              </span>
            </button>
          </div>
        </div>
      </div>
    </el-popover>
  </div>
</template>
