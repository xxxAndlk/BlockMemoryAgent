<script setup lang="ts">
// ResidentPanel：常驻任务面板（S6，2026-12-06）。
//
// 常驻任务的展示需求与一次性任务不同：它没有"完成"，用户关心的是
// 「还在跑吗 / 跑了多久 / 捕获了什么 / 有没有上报 / 出过错吗」。
// 所以不是一张工单卡，而是一个状态面板。
//
// 设计约束（与设计图 F 屏一致）：
//   - 状态点呼吸 + 文案，不只靠颜色（色盲可辨）；
//   - 捕获 / 上报 / 出错三个指标分开 —— **捕获 ≠ 上报**，这是常驻任务的
//     核心语义（Worker 看到 20 条，路由只让用户看 2 条）；
//   - 「停止」是 danger 次按钮，不是主按钮（防误点：停止是不打扰用户的默认状态
//     里唯一的破坏性动作）。
import { computed, ref } from 'vue'
import { ElMessageBox } from 'element-plus'
import { commandTicket, type TicketRow } from '@/api/tickets'

const props = defineProps<{
  ticket: TicketRow
  /** 已捕获事件数（来自 ticket_events 里 kind=resident_event 的条数）。 */
  captured?: number
  /** 已上报次数（路由 report_to_user 的次数）。 */
  reported?: number
  /** 出错次数。 */
  errors?: number
  /** 最近事件（时间 + 一句话 + 是否已上报）。 */
  recent?: { at: string; text: string; reported: boolean }[]
}>()

const emit = defineEmits<{ (e: 'changed'): void }>()

const acting = ref(false)

const isRunning = computed(() => props.ticket.status === 'running')
const isStopped = computed(() => props.ticket.status === 'stopped')

/** 已运行时长：从 updated_at 起算（每次状态变化都会刷新它）。 */
const uptime = computed(() => {
  const start = new Date(props.ticket.updated_at || props.ticket.created_at).getTime()
  if (!start) return ''
  const mins = Math.max(0, Math.floor((Date.now() - start) / 60000))
  if (mins < 60) return `${mins} 分钟`
  const h = Math.floor(mins / 60)
  return `${h} 小时 ${mins % 60} 分`
})

/** 无工作目录要说出来 —— 否则用户以为出错了。 */
const noWorkDir = computed(() => !props.ticket.work_dir)

async function stop() {
  try {
    await ElMessageBox.confirm(
      '停止后它不再捕获与上报。可以再点「重新启动」继续。',
      '停止这个常驻任务？',
      { confirmButtonText: '停止', cancelButtonText: '取消', type: 'warning' },
    )
  } catch {
    return // 用户取消
  }
  acting.value = true
  try {
    await commandTicket(props.ticket.id, 'stop')
    emit('changed')
  } catch (e) {
    // 失败不静默：用户以为停了、实际还在跑，是最糟的状态。
    alert(e instanceof Error ? e.message : String(e))
  } finally {
    acting.value = false
  }
}
</script>

<template>
  <div class="rounded-card border border-line bg-card overflow-hidden">
    <!-- 头：状态 + 已运行时长 -->
    <div class="flex items-center gap-2 px-4 py-2.5 border-b border-line">
      <span
        class="w-2 h-2 rounded-full shrink-0"
        :class="isRunning ? 'bg-emerald-500 animate-pulse' : isStopped ? 'bg-ink-3' : 'bg-primary'"
      />
      <span class="text-sm font-medium text-ink">
        {{ isRunning ? '运行中' : isStopped ? '已停止' : ticket.status }}
      </span>
      <span v-if="isRunning" class="ml-auto text-2xs text-ink-3">已运行 {{ uptime }}</span>
    </div>

    <!-- 三个指标：捕获 ≠ 上报，这条区分是常驻任务的核心 -->
    <div class="grid grid-cols-3 gap-2 px-4 py-3">
      <div class="rounded border border-line px-3 py-2">
        <div class="text-lg font-semibold text-ink tabular-nums">{{ captured ?? 0 }}</div>
        <div class="text-2xs text-ink-3">捕获</div>
      </div>
      <div class="rounded border border-line px-3 py-2">
        <div class="text-lg font-semibold text-ink tabular-nums">{{ reported ?? 0 }}</div>
        <div class="text-2xs text-ink-3">上报</div>
      </div>
      <div class="rounded border border-line px-3 py-2">
        <div class="text-lg font-semibold tabular-nums" :class="(errors ?? 0) > 0 ? 'text-rose-600' : 'text-ink'">
          {{ errors ?? 0 }}
        </div>
        <div class="text-2xs text-ink-3">出错</div>
      </div>
    </div>

    <!-- 最近事件：5 行，超出折叠（完整记录去事件流看） -->
    <div v-if="recent?.length" class="px-4 pb-2">
      <div class="text-2xs text-ink-3 mb-1">最近事件</div>
      <div class="space-y-1">
        <div v-for="(e, i) in recent.slice(0, 5)" :key="i" class="flex items-baseline gap-2 text-xs">
          <span class="text-ink-3 tabular-nums shrink-0">{{ e.at }}</span>
          <span class="text-ink-2 truncate flex-1" :title="e.text">{{ e.text }}</span>
          <span class="text-2xs shrink-0" :class="e.reported ? 'text-primary' : 'text-ink-3'">
            {{ e.reported ? '上报' : '未上报' }}
          </span>
        </div>
      </div>
    </div>

    <!-- 无工作目录：显式说明，不让用户以为出错 -->
    <div v-if="noWorkDir" class="mx-4 mb-2 px-3 py-1.5 rounded bg-page text-2xs text-ink-2 flex items-center gap-1.5">
      <el-icon><InfoFilled /></el-icon>
      这个任务不需要工作目录 —— 它只监听，不写文件。
    </div>

    <!-- 动作：停止是 danger 次按钮（防误点） -->
    <div class="flex items-center gap-2 px-4 py-2.5 border-t border-line bg-page/40">
      <button
        v-if="isRunning"
        type="button"
        class="text-xs px-3 py-1 rounded border border-rose-300 text-rose-600 hover:bg-rose-50 transition-colors disabled:opacity-50"
        :disabled="acting"
        @click="stop"
      >
        停止
      </button>
      <span v-else-if="isStopped" class="text-2xs text-ink-3">
        已停止。要接着监听，让路由重新派一张常驻单。
      </span>
      <span class="ml-auto text-2xs text-ink-3">
        事件默认不打扰你，路由决定哪些值得说
      </span>
    </div>
  </div>
</template>
