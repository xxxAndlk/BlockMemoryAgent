<script setup lang="ts">
// ReportCard：Worker 报告卡（S2，2026-12-06）。
//
// 主界面只显示**路由的一句话**，Worker 的完整报告在这张卡后面。卡的职责是把
// 「去哪看」这件事说清：一句摘要 + 三个元信息 + 一个前往按钮。
//
// 硬约束（与设计图 C/E 屏一致）：
//   - 卡上**不出现** ticket_id / bot_id / attempt_no / 完整文件路径 ——
//     用户关心的是"改了什么、跑没跑通"，不是内部编号；
//   - 点「前往详细报告 ›」才进 Worker 页看全文。
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import type { ArtifactRef } from '@/types'
import { workspaceUrl } from '@/api/session'

const props = defineProps<{
  /** 工单 id（跳转目标，不显示）。空 = 纯回话，不渲染「前往详细报告」。 */
  ticketId?: string
  /** 执行者（显示名字，不显示 id）。 */
  botName: string
  /** 三行摘要（Worker 报告的要点，由后端截取或路由概括）。 */
  summary: string
  /** 状态：running/pending/done/failed，决定色点与文案。 */
  status?: string
  /** 元信息：读了几个文件、改了几个、跑没跑测试、用时。 */
  meta?: { read?: number; changed?: number; tested?: boolean; minutes?: number }
  /** 该次执行的产物（图/视频/文件卡）。 */
  artifacts?: ArtifactRef[]
  /** 目标 Worker 的 bot_id（跳转 Worker 详情页用）。 */
  botId?: string
  /** 语气（路由发言用）：normal|warning|error。 */
  tone?: string
  /** 会话 id：产物链接需要它才能拼出工作区 URL。 */
  sessionId?: string
}>()

const router = useRouter()

const statusMeta = computed(() => {
  switch (props.status) {
    case 'done':
      return { label: '已完成', dot: 'bg-emerald-500', text: 'text-emerald-600' }
    case 'pending':
    case 'pending_acceptance':
      return { label: '待验收', dot: 'bg-amber-500', text: 'text-amber-600' }
    case 'failed':
      return { label: '失败', dot: 'bg-rose-500', text: 'text-rose-600' }
    default:
      return { label: '执行中', dot: 'bg-primary', text: 'text-primary' }
  }
})

/** 元信息拼一行：只在有值时出现，不留「0 个文件」这种噪声。 */
const metaLine = computed(() => {
  const parts: string[] = []
  const m = props.meta || {}
  if (m.read) parts.push(`读了 ${m.read} 个文件`)
  if (m.changed) parts.push(`改了 ${m.changed} 个`)
  if (m.tested) parts.push('跑了测试')
  if (m.minutes) parts.push(`${m.minutes} 分钟`)
  return parts.join(' · ')
})

/** 摘要取前 3 行（超出交给详情页，卡上不滚动）。 */
const summaryLines = computed(() =>
  (props.summary || '')
    .split('\n')
    .map((s) => s.trim())
    .filter(Boolean)
    .slice(0, 3),
)

/** 产物标题：优先 title，其次文件名。 */
function artifactTitle(a: ArtifactRef) {
  return a.title || a.path.split('/').pop() || a.kind || '产物'
}

/** 产物链接：会话内走工作区端点（带 token 的读取路径），否则退回相对路径。 */
function artifactHref(a: ArtifactRef) {
  return props.sessionId ? workspaceUrl(props.sessionId, a.path) : a.path
}

function openDetail() {
  if (!props.ticketId) return
  const q: Record<string, string> = { ticket: props.ticketId }
  if (props.botId) q.bot = props.botId
  router.push({ path: '/workers/detail', query: q })
}

/** 语气 → 左边框色（warning/error 让用户一眼看出这不是"好了"）。 */
const toneBorder = computed(() => {
  if (props.tone === 'error') return 'border-l-2 border-l-rose-500'
  if (props.tone === 'warning') return 'border-l-2 border-l-amber-500'
  return ''
})
</script>

<template>
  <div
    class="rounded-card border border-line bg-card overflow-hidden transition-colors"
    :class="[toneBorder, ticketId ? 'hover:border-line-strong' : '']"
  >
    <!-- 头：执行者 + 状态 + 详细报告入口 -->
    <div class="flex items-center gap-2 px-3.5 pt-2.5 pb-1.5">
      <el-icon class="text-ink-3 text-xs shrink-0"><Cpu /></el-icon>
      <span class="text-xs font-medium text-ink-2 truncate">{{ botName }}</span>
      <span class="flex items-center gap-1 text-2xs shrink-0">
        <span class="w-1.5 h-1.5 rounded-full" :class="statusMeta.dot" />
        <span :class="statusMeta.text">{{ statusMeta.label }}</span>
      </span>
      <button
        v-if="ticketId"
        type="button"
        class="ml-auto shrink-0 text-2xs text-primary hover:text-primary-hover transition-colors"
        @click="openDetail"
      >
        详细报告
      </button>
    </div>

    <!-- 摘要：最多三行，不滚动（全文在详情页） -->
    <div v-if="summaryLines.length" class="px-3.5 pb-2 space-y-0.5">
      <div
        v-for="(line, i) in summaryLines"
        :key="i"
        class="text-sm text-ink leading-relaxed truncate"
        :title="line"
      >
        {{ line }}
      </div>
    </div>

    <!-- 产物（图/视频/文件）：直接给缩略，不让用户再点一次 -->
    <div v-if="artifacts?.length" class="px-3.5 pb-2 flex flex-wrap gap-1.5">
      <a
        v-for="(a, i) in artifacts.slice(0, 4)"
        :key="i"
        :href="artifactHref(a)"
        target="_blank"
        rel="noopener"
        class="text-2xs px-2 py-1 rounded border border-line text-ink-2 hover:border-primary hover:text-primary transition-colors max-w-[180px] truncate"
        :title="artifactTitle(a)"
      >
        {{ artifactTitle(a) }}
      </a>
    </div>

    <!-- 底：元信息 + 前往按钮 -->
    <div class="flex items-center gap-3 px-3.5 py-2 border-t border-line bg-page/40">
      <span v-if="metaLine" class="text-2xs text-ink-3 truncate">{{ metaLine }}</span>
      <button
        v-if="ticketId"
        type="button"
        class="ml-auto shrink-0 text-xs text-primary hover:text-primary-hover transition-colors flex items-center gap-0.5"
        @click="openDetail"
      >
        前往详细报告
        <el-icon class="text-2xs"><ArrowRight /></el-icon>
      </button>
    </div>
  </div>
</template>
