<script setup lang="ts">
// 历史账本（2026-12-06）——「按天 → 按每次用户发送（一轮）」。
//
// 为什么不是"按会话"：一个会话能跑几十天、几十轮（实测单会话最多 31 条用户消息、
// 跨 11 天）。按会话列出来既找不到事，也没法回答"我那天说了什么"。
// 所以读法是两层：
//
//   2026-12-06（今天，2 轮）
//     ├─ 19:29  登录接口加上限流，1分钟10次     → 路由：已派给程序员
//     └─ 20:14  再加个白名单                   → 路由：…
//   2026-12-05（昨天，1 轮）
//     └─ 14:58  把 backend/internal/ticket …    → …
//
// 点一行 → /session?id=<sid>&view=monitor（完整对话 + 监控），用户明确定调。
//
// 数据源是 GET /api/history/turns（一轮一行的 SQL 投影），不是 /api/sessions
// ——后者是会话粒度，给不出轮次边界。
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { listHistoryTurns, groupTurnsByDay, type HistoryTurn } from '@/api/history'
import { statusTagType, statusText } from '@/utils/sessionStatus'

const router = useRouter()

const turns = ref<HistoryTurn[]>([])
const total = ref(0)
const loading = ref(false)
const search = ref('')
const days = ref(30)

/** 展开中的天（默认只展开今天，其余折叠——抖开一屏 200 行没法看）。 */
const expanded = ref<Set<string>>(new Set())

const dayOptions = [
  { value: 7, label: '最近 7 天' },
  { value: 30, label: '最近 30 天' },
  { value: 90, label: '最近 90 天' },
  { value: 365, label: '最近一年' },
]

const groups = computed(() => groupTurnsByDay(turns.value))

async function load() {
  loading.value = true
  try {
    const res = await listHistoryTurns({ days: days.value, limit: 500, q: search.value.trim() })
    turns.value = res.turns || []
    total.value = res.total || 0
    // 默认展开第一个（最新的）那天
    if (groups.value.length && expanded.value.size === 0) {
      expanded.value = new Set([groups.value[0].day])
    }
  } catch (e) {
    ElMessage.error('历史记录加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

/** 搜索防抖：用户打字时不该每次按键都打一次 SQL。 */
let searchTimer: ReturnType<typeof setTimeout> | null = null
watch(search, () => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => { void load() }, 350)
})
watch(days, () => { void load() })

onMounted(load)

function toggle(day: string) {
  const next = new Set(expanded.value)
  if (next.has(day)) next.delete(day)
  else next.add(day)
  expanded.value = next
}

/** 点一轮 → 完整对话 + 监控（用户定调：历史点进去就是看完整过程和监控）。 */
function openTurn(t: HistoryTurn) {
  void router.push({ path: '/session', query: { id: t.session_id, view: 'monitor' } })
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
  <div class="h-full overflow-y-auto text-ink">
    <div class="max-w-3xl">
      <!-- 过滤条：只留「搜索 + 时间范围 + 总数」，不堆状态/目录筛选
           （历史页是找回记录，不是审计台；需要细查用会话页的监控视图） -->
      <div class="bg-card border border-line rounded-card p-3 mb-4 flex items-center gap-3 flex-wrap">
        <el-input v-model="search" size="small" placeholder="搜我说过的话…" class="!w-64">
          <template #prefix><el-icon class="text-ink-3"><Search /></el-icon></template>
        </el-input>
        <el-select v-model="days" size="small" class="!w-32">
          <el-option v-for="o in dayOptions" :key="o.value" :value="o.value" :label="o.label" />
        </el-select>
        <span class="text-xs text-ink-3 ml-auto">
          共 {{ total }} 轮<template v-if="turns.length < total">，显示最近 {{ turns.length }} 轮</template>
        </span>
      </div>

      <div v-loading="loading" class="space-y-3">
        <!-- 空态 -->
        <div v-if="!loading && groups.length === 0" class="bg-card border border-line rounded-card p-10 text-center">
          <el-icon class="text-3xl text-ink-3"><Clock /></el-icon>
          <div class="text-sm text-ink-2 mt-2">{{ search ? '没有匹配的记录' : '还没有历史记录' }}</div>
          <div v-if="!search" class="text-xs text-ink-3 mt-1">去「路由」页说一句要做的事</div>
        </div>

        <!-- 按天分组 -->
        <div v-for="g in groups" :key="g.day" class="bg-card border border-line rounded-card overflow-hidden">
          <!-- 天标题（可点折叠） -->
          <button type="button"
                  class="w-full flex items-center gap-2 px-4 py-2.5 text-left hover:bg-hover transition-colors"
                  @click="toggle(g.day)">
            <el-icon class="text-ink-3 text-xs transition-transform"
                     :class="expanded.has(g.day) ? 'rotate-90' : ''"><ArrowRight /></el-icon>
            <span class="text-[13px] font-semibold text-ink">{{ g.label }}</span>
            <span class="text-[11.5px] text-ink-3">{{ g.day }}</span>
            <span class="text-[11.5px] text-ink-3 ml-auto">{{ g.turns.length }} 轮</span>
          </button>

          <!-- 当天每一轮：时间 + 我说的那句话 + 路由的结论 -->
          <template v-if="expanded.has(g.day)">
            <button v-for="t in g.turns" :key="`${t.session_id}-${t.event_seq}`"
                    type="button"
                    class="w-full text-left px-4 py-2.5 border-t border-line hover:bg-hover transition-colors group"
                    @click="openTurn(t)">
              <div class="flex items-start gap-3">
                <span class="text-[11.5px] text-ink-3 tabular-nums shrink-0 pt-0.5 w-10">{{ hhmm(t.timestamp) }}</span>
                <div class="flex-1 min-w-0">
                  <!-- 用户原话（这是分组的主键：用户发送的时间决定了它属于哪一天） -->
                  <div class="text-[13px] text-ink leading-[1.5] truncate" :title="t.user_text">
                    {{ userLine(t) || '(空)' }}
                  </div>
                  <!-- 路由的结论 -->
                  <div class="text-[11.5px] text-ink-3 truncate mt-0.5 flex items-center gap-1.5" :title="t.reply">
                    <el-icon class="text-[10px] shrink-0"><Compass /></el-icon>
                    <span class="truncate">{{ summary(t) }}</span>
                  </div>
                </div>
                <!-- 状态 + 目录 -->
                <div class="flex items-center gap-2 shrink-0">
                  <span v-if="t.work_dir" class="text-[10.5px] text-ink-3 font-mono max-w-28 truncate hidden sm:inline"
                        :title="t.work_dir">{{ t.work_dir.split(/[\\/]/).pop() }}</span>
                  <el-tag v-if="t.status" size="small" :type="statusTagType(t.status)" effect="plain"
                          class="scale-90">{{ statusText(t.status) }}</el-tag>
                  <el-icon class="text-ink-3 text-xs opacity-0 group-hover:opacity-100 transition-opacity"><ArrowRight /></el-icon>
                </div>
              </div>
            </button>
          </template>
        </div>
      </div>
    </div>
  </div>
</template>
