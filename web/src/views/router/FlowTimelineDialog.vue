<script setup lang="ts">
// 执行流程时间线弹窗（2026-12-26）。
//
// 用户诉求：「把保卫萝卜这个任务完整执行流程给我看，什么时候发消息、发给谁的、怎么做的」。
//
// 数据来源全部是真底账，不编造任何内容：
//   - 会话事件流：user_message（你→路由）、tool_result(create_worker)（建 Bot 的返回，带 Bot 中文名）、
//     router_reply（路由→你的话）、ticket_result（Worker→路由的交付/失败回执）；
//   - 每张工单的 ticket_events / ticket_attempts（getTicket 并行拉取）：精确的派工（assigned）、
//     开跑（running）、交付（pending_acceptance）、裁决（done/ready/failed）时间与 note。
//
// 合并口径：把同一个工单的同一动作（assigned→running、交付回执、一次裁决）合成一条通信记录，
// 避免把一次交付拆成五六条重复状态行；所有条目按时间正序排列，明确标出【发送方 → 接收方】。
import { computed, ref, watch } from 'vue'
import { getTicket, type TicketEventRow, type TicketRow } from '@/api/tickets'
import type { SessionEvent } from '@/types'

const props = defineProps<{
  modelValue: boolean
  sessionId: string
  sessionGoal?: string
  events: SessionEvent[]
  tickets: TicketRow[]
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', v: boolean): void
  (e: 'open-ticket', ticketId: string): void
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (v: boolean) => emit('update:modelValue', v),
})

type FlowKind = 'user' | 'create_bot' | 'assign' | 'router_reply' | 'deliver' | 'fail' | 'verdict' | 'finish'

interface FlowItem {
  key: string
  time: string
  ts: number
  kind: FlowKind
  from: string
  to: string
  title: string
  detail?: string
  ticketId?: string
  tone: 'blue' | 'cyan' | 'green' | 'amber' | 'red' | 'violet' | 'gray'
}

const loading = ref(false)
const items = ref<FlowItem[]>([])
const botNameMap = ref<Record<string, string>>({})
const filter = ref<'all' | FlowKind>('all')

function fmtHMS(ts?: string): string {
  if (!ts) return ''
  const d = new Date(ts)
  if (Number.isNaN(d.getTime())) return ''
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}:${String(d.getSeconds()).padStart(2, '0')}`
}

function parseJson(raw: unknown): Record<string, any> | null {
  if (!raw) return null
  if (typeof raw === 'object') return raw as Record<string, any>
  try { return JSON.parse(String(raw)) } catch { return null }
}

function firstLine(s?: string, max = 120): string {
  const t = (s || '').replace(/\*\*/g, '').replace(/\s+/g, ' ').trim()
  return t.length > max ? t.slice(0, max) + '…' : t
}

function eventDetailOf(e: SessionEvent): Record<string, any> | null {
  return parseJson((e as unknown as { detail?: unknown }).detail) || parseJson(e.detail_json)
}

/** 从一张工单的迁移事件 + 会话事件构建通信记录。 */
function buildItems(
  tickets: TicketRow[],
  detailMap: Record<string, { events: TicketEventRow[] }>,
  botNames: Record<string, string>,
): FlowItem[] {
  const out: FlowItem[] = []

  // ① 会话级消息：你的输入、建 Bot 回执、路由对你说的话
  let firstUser = true
  for (const e of props.events) {
    const k = e.kind || e.type || ''
    const ts = Date.parse(e.timestamp || '') || 0
    if (e.type === 'user_message') {
      out.push({
        key: `user-${ts}-${firstUser}`,
        time: fmtHMS(e.timestamp),
        ts,
        kind: 'user',
        from: '你',
        to: '路由（bot_router）',
        title: firstUser ? '发出总任务需求（开启纯净循环）' : '追加一条消息给路由',
        detail: firstLine(e.message, 220),
        tone: 'blue',
      })
      firstUser = false
    } else if (k === 'tool_result' && e.tool === 'create_worker') {
      const d = parseJson((e as unknown as { tool_output?: string }).tool_output)
      if (d?.bot_id) {
        const name = d.name || botNames[d.bot_id] || d.bot_id
        out.push({
          key: `cb-${d.bot_id}`,
          time: fmtHMS(e.timestamp),
          ts,
          kind: 'create_bot',
          from: '路由',
          to: 'Worker 名册（create_worker）',
          title: `新建了一个全新 Bot：「${name}」`,
          detail: `内部编号 ${d.bot_id} · 全新独立上下文，不继承上一个 Bot 的对话记忆；完工后即刻退役。`,
          tone: 'cyan',
        })
      }
    } else if (k === 'router_reply') {
      const d = eventDetailOf(e)
      const brief = (d?.brief || e.message || '').trim()
      if (!brief) continue
      const isDone = d?.loop_finished === true || brief.startsWith('【循环完成】')
      out.push({
        key: `rr-${ts}`,
        time: fmtHMS(e.timestamp),
        ts,
        kind: isDone ? 'finish' : 'router_reply',
        from: '路由',
        to: '你',
        title: isDone ? '向路由汇报：全部目标达成，宣布循环完成（finish_loop）' : '向你汇报进度（report_to_user）',
        detail: firstLine(brief, 260),
        tone: isDone ? 'green' : 'violet',
      })
    }
  }

  // ② 每张工单：派工、交付、失败、验收裁决
  for (const t of tickets) {
    const evs = (detailMap[t.id]?.events || []).slice().sort((a, b) => (a.seq || 0) - (b.seq || 0))
    const bid = t.bot_id || ''
    const title = t.title || t.goal || t.id

    // 按 attempt_no 跟踪每张工单里「上一次失败之后的下一次 assigned」
    let lastFailedTs = ''
    for (const ev of evs) {
      const at = ev.created_at || ''
      const ts = Date.parse(at) || 0
      const to = String(ev.to_status || '')
      const from = String(ev.from_status || '')
      const d = (typeof ev.detail === 'object' && ev.detail ? ev.detail as Record<string, any> : {}) || {}
      const note = String(d.note || (typeof ev.detail === 'string' ? ev.detail : '') || '')
      const actor = String(ev.actor_id || '')
      const bIdFromDetail = d?.detail?.bot_id ? String(d.detail.bot_id) : ''
      const bName = (id: string) => botNames[id] || id || '执行 Bot'

      if (to === 'assigned' && from !== 'assigned') {
        // 找本次指派对应的 bot_id
        const targetBot = bIdFromDetail || bid
        out.push({
          key: `as-${t.id}-${ts}`,
          time: fmtHMS(at), ts,
          kind: 'assign',
          from: actor === 'bot_router' || actor === 'executor' ? '路由' : (actor || '路由'),
          to: `Bot「${bName(targetBot)}」`,
          title: `派工单：「${title}」`,
          detail: note ? `派工说明：${note} · 工作目录：${t.work_dir || '默认目录'}` : `工作目录：${t.work_dir || '默认目录'}`,
          ticketId: t.id, tone: 'cyan',
        })
      } else if (to === 'pending_acceptance' && from === 'running') {
        const bName = botNames[bid] || (bid ? bid.slice(0, 10) : '执行 Bot')
        out.push({
          key: `pa-${t.id}-${ts}`,
          time: fmtHMS(at), ts,
          kind: 'deliver',
          from: `Bot「${bName}」`,
          to: '路由（工单回执 ticket_result）',
          title: `交付工单：「${title}」→ 请求验收`,
          detail: firstLine(String((d.detail && d.detail.summary) || d.summary || note), 260),
          ticketId: t.id, tone: 'amber',
        })
      } else if (to === 'failed' && from !== 'failed') {
        const bName = botNames[bid] || (bid ? bid.slice(0, 10) : '执行者')
        out.push({
          key: `fl-${t.id}-${ts}`,
          time: fmtHMS(at), ts,
          kind: 'fail',
          from: actor === 'worker' ? `Bot「${bName}」` : `系统看门狗（${actor}）`,
          to: '路由',
          title: `回传失败/中断：「${title}」`,
          detail: firstLine(note, 220) + '（该 Bot 随后被退役，不会跨轮复用）',
          ticketId: t.id, tone: 'red',
        })
      } else if (from === 'pending_acceptance' && (to === 'done' || to === 'ready')) {
        out.push({
          key: `vd-${t.id}-${ts}`,
          time: fmtHMS(at), ts,
          kind: 'verdict',
          from: actor === 'bot_router' ? '路由' : (actor || '系统'),
          to: to === 'done' ? '工单账本（标记 done）' : '工单账本（退回 ready 待重派）',
          title: to === 'done' ? `验收裁决：「${title}」通过` : `验收裁决：「${title}」退回返工`,
          detail: firstLine(note, 240),
          ticketId: t.id, tone: to === 'done' ? 'green' : 'red',
        })
      }
      lastFailedTs = at
    }
    void lastFailedTs
  }

  out.sort((a, b) => a.ts - b.ts || a.key.localeCompare(b.key))
  return out
}

async function load() {
  if (!props.sessionId) return
  loading.value = true
  try {
    // 先从会话事件解析所有建 Bot 的中文名（覆盖在跑的、已退役的、建好后没派单的）
    const names: Record<string, string> = {}
    for (const e of props.events) {
      if ((e.kind || '') === 'tool_result' && e.tool === 'create_worker') {
        const d = parseJson((e as unknown as { tool_output?: string }).tool_output)
        if (d?.bot_id && d?.name) names[String(d.bot_id)] = String(d.name)
      }
      if ((e.kind || '') === 'ticket_result') {
        const d = eventDetailOf(e)
        if (d?.bot_id && d?.bot_name) names[String(d.bot_id)] = String(d.bot_name)
      }
    }
    for (const b of botNamesProp.value) names[b.botId] = b.name

    // 从事件里提取过的 bot_id 也尽量带上名字（已归档 Bot 同样覆盖）
    for (const t of props.tickets) {
      if (t.bot_id && !names[t.bot_id]) {
        // 从事件里找它的 bot_name
        for (const e of props.events) {
          if ((e.kind || '') !== 'ticket_result') continue
          const d = eventDetailOf(e)
          if (d?.bot_id === t.bot_id && d?.bot_name) names[t.bot_id] = String(d.bot_name)
        }
      }
    }
    botNameMap.value = names

    const detailMap: Record<string, { events: TicketEventRow[] }> = {}
    await Promise.all(props.tickets.map(async (t) => {
      try {
        const r = await getTicket(t.id)
        detailMap[t.id] = { events: r.events || [] }
      } catch {
        detailMap[t.id] = { events: [] }
      }
    }))
    items.value = buildItems(props.tickets, detailMap, names)
  } finally {
    loading.value = false
  }
}

// 可选的外部 bot 名映射
const botNamesProp = computed<{ botId: string; name: string }[]>(() => {
  return Object.entries(botNameMap.value).map(([botId, name]) => ({ botId, name }))
})

watch(() => [props.modelValue, props.sessionId, props.tickets.length], ([open]) => {
  if (open) void load()
})

const filteredItems = computed(() =>
  filter.value === 'all' ? items.value : items.value.filter((i) => i.kind === filter.value),
)

const filterTabs: { key: 'all' | FlowKind; label: string }[] = [
  { key: 'all', label: '全部记录' },
  { key: 'user', label: '你发的' },
  { key: 'assign', label: '派工' },
  { key: 'deliver', label: '交付回执' },
  { key: 'verdict', label: '验收裁决' },
  { key: 'fail', label: '失败/换将' },
]

const kindBadge: Record<FlowKind, string> = {
  user: '我 → 路由',
  create_bot: '造人',
  assign: '派工',
  router_reply: '路由 → 我',
  deliver: '交付回执',
  fail: '异常',
  verdict: '路由裁决',
  finish: '收工',
}

const dotColor: Record<FlowItem['tone'], string> = {
  blue: 'bg-sky-500',
  cyan: 'bg-cyan-400',
  green: 'bg-emerald-500',
  amber: 'bg-amber-400',
  red: 'bg-rose-500',
  violet: 'bg-violet-500',
  gray: 'bg-slate-400',
}

const tagClass: Record<FlowItem['tone'], string> = {
  blue: 'bg-sky-500/12 text-sky-400 border-sky-500/30',
  cyan: 'bg-cyan-500/12 text-cyan-300 border-cyan-500/30',
  green: 'bg-emerald-500/12 text-emerald-400 border-emerald-500/30',
  amber: 'bg-amber-500/12 text-amber-400 border-amber-500/30',
  red: 'bg-rose-500/12 text-rose-400 border-rose-500/30',
  violet: 'bg-violet-500/12 text-violet-400 border-violet-500/30',
  gray: 'bg-slate-500/10 text-ink-3 border-line',
}
</script>

<template>
  <el-dialog
    v-model="visible"
    width="880px"
    top="5vh"
    append-to-body
    :close-on-click-modal="true"
  >
    <template #header>
      <div class="flex items-center gap-3 pr-6">
        <span class="text-[15px] font-semibold text-ink">完整执行流程与通信记录</span>
        <span v-if="items.length" class="text-[11.5px] text-ink-3">{{ items.length }} 条真实记录 · 按时间先后排列</span>
      </div>
    </template>

    <!-- 规则说明：3 句话讲清这个循环怎么运转 -->
    <div class="mb-3 rounded-card border border-line bg-sunken/50 px-3.5 py-2.5 text-[12px] text-ink-2 leading-[1.65]">
      <div><span class="text-primary font-medium">怎么跑的：</span>你把任务发给<strong>路由</strong> → 路由按需<strong>新建专属 Bot</strong> 并派工单给它 → Bot 干完把报告<strong>回传给路由</strong>（随即退役，记忆清空）→ 路由根据报告或独立验收员的报告做<strong>验收裁决</strong> → 接着派下一个<strong>全新 Bot</strong>，直到全部完成。</div>
      <div class="text-[11.5px] text-ink-3 mt-1">注：所有 Bot 共用同一个代码目录和一份 <code>HANDOFF.md</code> 交接文档接力代码；对话与记忆互不相通。点任意一条右边的「详情」可看该工单完整内容。</div>
    </div>

    <!-- 类型筛选 -->
    <div class="flex items-center gap-1.5 mb-3 flex-wrap">
      <button
        v-for="tb in filterTabs"
        :key="tb.key"
        type="button"
        class="px-2.5 py-1 rounded-full text-[11.5px] border transition-colors"
        :class="filter === tb.key ? 'border-primary bg-primary-soft text-primary' : 'border-line text-ink-2 hover:text-ink'"
        @click="filter = tb.key"
      >
        {{ tb.label }}
      </button>
    </div>

    <div v-if="loading" class="py-12 text-center text-[13px] text-ink-3">正在读取工单迁移审计与通信记录…</div>

    <div v-else class="max-h-[62vh] overflow-y-auto pr-2 relative">
      <div v-for="it in filteredItems" :key="it.key" class="relative pl-6 pb-4 last:pb-1 group">
        <!-- 竖线 -->
        <span class="absolute left-[6px] top-3 bottom-0 w-px bg-line/80 group-last:hidden" />
        <!-- 节点 -->
        <span class="absolute left-0 top-1.5 w-3 h-3 rounded-full ring-4 ring-surface" :class="dotColor[it.tone]" />

        <div class="rounded-card border border-line bg-card/70 px-3.5 py-2.5 hover:border-line-strong transition-colors">
          <div class="flex items-center gap-2 text-[11.5px] text-ink-3">
            <span class="tabular-nums font-mono">{{ it.time }}</span>
            <span class="px-1.5 py-0.5 rounded border text-[10.5px] leading-none" :class="tagClass[it.tone]">{{ kindBadge[it.kind] }}</span>
            <span class="ml-auto" v-if="it.ticketId">
              <button type="button" class="text-primary hover:underline text-[11.5px]" @click="emit('open-ticket', it.ticketId!)">
                工单详情 ›
              </button>
            </span>
          </div>

          <!-- 谁发给谁（用户最关心的核心信息） -->
          <div class="mt-1.5 flex items-center gap-2 flex-wrap text-[12.5px]">
            <span class="px-2 py-0.5 rounded bg-primary-soft/70 text-primary font-medium max-w-[280px] truncate" :title="it.from">{{ it.from }}</span>
            <span class="text-ink-3 font-mono">──消息/指令──▶</span>
            <span class="px-2 py-0.5 rounded bg-sunken text-ink border border-line font-medium max-w-[280px] truncate" :title="it.to">{{ it.to }}</span>
          </div>

          <div class="mt-2 text-[13px] font-medium text-ink leading-[1.5]">{{ it.title }}</div>
          <div v-if="it.detail" class="mt-1 text-[12px] text-ink-2 leading-[1.6] whitespace-pre-wrap break-words">{{ it.detail }}</div>
        </div>
      </div>

      <div v-if="!filteredItems.length" class="py-8 text-center text-[12.5px] text-ink-3">这一类暂无记录</div>
    </div>
  </el-dialog>
</template>
