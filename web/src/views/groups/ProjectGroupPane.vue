<script setup lang="ts">
// 项目群聊面板（微信群式实时视图，2026-12-26）。
//
// 让用户在项目群自治模式下直接看见「谁在群里说什么、@ 了谁、谁必须回复、谁交付了工单、
// Lead 怎么裁决」，并且可以自己像微信一样在群里发消息、@ 某个 Bot 问进度，或一键确认未确认问题。
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { TicketRow } from '@/api/tickets'
import {
  getProjectGroupByGroup,
  getProjectGroupBySession,
  postProjectGroupMessage,
  resolveProjectQuestion,
  type ProjectGroupOverview,
} from '@/api/projectGroups'
import { ticketStatusMeta } from '@/utils/ticket'
import { getBotRuntimeModels, type BotRuntimeModelInfo } from '@/api/bots'
import TicketDetail from '@/components/TicketDetail.vue'
import { formatTokens } from '@/utils/ticket'

const props = withDefaults(defineProps<{
  groupId?: string
  sessionId?: string
  tickets?: TicketRow[]
  /** 外部传入当前页签（协作群页可切群聊/任务看板） */
  view?: 'chat' | 'board'
}>(), { groupId: '', sessionId: '', tickets: () => [], view: 'chat' })

const emit = defineEmits<{
  (e: 'open-ticket', id: string): void
  (e: 'loaded', d: ProjectGroupOverview): void
  (e: 'update:view', v: 'chat' | 'board'): void
}>()

const data = ref<ProjectGroupOverview | null>(null)
const loading = ref(false)
const draft = ref('')
const sending = ref(false)
const mentionPick = ref('')
const showMentionMenu = ref(false)
const resolvingId = ref('')
const resolutionDrafts = ref<Record<string, string>>({})
const scroller = ref<HTMLElement | null>(null)
const runtimeModels = ref<Record<string, BotRuntimeModelInfo>>({})
const boardTicketId = ref('')
const boardDrawer = computed({
  get: () => !!boardTicketId.value,
  set: (v: boolean) => { if (!v) boardTicketId.value = '' },
})

async function loadRuntimeModels() {
  try { runtimeModels.value = (await getBotRuntimeModels()).models || {} } catch { /* ignore */ }
}
function modelTag(botId: string): string {
  const rm = runtimeModels.value[botId]
  if (!rm || !rm.model_label) return ''
  return rm.fallback_used ? `${rm.model_label}（备选）` : rm.model_label
}

let timer: ReturnType<typeof setInterval> | null = null

async function load(silent = false) {
  if (!props.groupId && !props.sessionId) return
  if (!silent) loading.value = true
  try {
    const d = props.groupId
      ? await getProjectGroupByGroup(props.groupId)
      : await getProjectGroupBySession(props.sessionId)
    const had = data.value?.messages?.length || 0
    data.value = d
    emit('loaded', d)
    const now = d.messages?.length || 0
    if (!silent || now !== had) scrollBottom()
  } catch {
    // 项目群尚未建好时后端返回 room=null，静默即可
  } finally {
    loading.value = false
  }
}

watch(() => [props.groupId, props.sessionId], () => { data.value = null; void load() }, { immediate: true })

onMounted(() => {
  void loadRuntimeModels()
  timer = setInterval(() => { void load(true); void loadRuntimeModels() }, 2500)
})
onUnmounted(() => {
  if (timer) clearInterval(timer)
})

function scrollBottom() {
  setTimeout(() => {
    if (scroller.value) scroller.value.scrollTop = scroller.value.scrollHeight
  }, 80)
}

const ticketMap = computed(() => {
  const m = new Map<string, TicketRow>()
  for (const t of props.tickets || []) m.set(t.id, t)
  for (const t of data.value?.tickets || []) m.set(t.id, t)
  return m
})

const openQuestions = computed(() => (data.value?.questions || []).filter((q) => q.status === 'open'))
const leadId = computed(() => data.value?.room?.lead_bot_id || '')

// 把正文里的 @名字 高亮显示（简单分段渲染）
interface Seg { text: string; at: boolean }
function contentSegs(content: string): Seg[] {
  const parts = content.split(/(@全体成员|@所有人|@[^\s@，。：；！？、,;:]+)/g)
  return parts.filter((p) => p !== '').map((p) => ({ text: p, at: p.startsWith('@') && p.length > 1 }))
}

function tagCls(type: string): string {
  switch (type) {
    case 'success': return 'bg-emerald-500/15 text-emerald-400'
    case 'warning': return 'bg-amber-500/15 text-amber-400'
    case 'danger': return 'bg-rose-500/15 text-rose-400'
    case 'primary': return 'bg-sky-500/15 text-sky-400'
    default: return 'bg-slate-500/15 text-ink-3'
  }
}

function fmtTime(t?: string): string {
  if (!t) return ''
  const d = new Date(t)
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}:${String(d.getSeconds()).padStart(2, '0')}`
}

const avatarColors = ['bg-sky-500/20 text-sky-400', 'bg-emerald-500/20 text-emerald-400', 'bg-amber-500/20 text-amber-400', 'bg-violet-500/20 text-violet-400', 'bg-rose-500/20 text-rose-400', 'bg-cyan-500/20 text-cyan-300']
function avatarClass(botId: string): string {
  let h = 0
  for (const ch of botId) h = (h * 31 + ch.charCodeAt(0)) >>> 0
  return avatarColors[h % avatarColors.length]
}

function pickMention(name: string) {
  draft.value += `@${name} `
  showMentionMenu.value = false
}

async function sendGroupMsg() {
  const gid = data.value?.room?.group_id
  if (!gid || !draft.value.trim() || sending.value) return
  sending.value = true
  try {
    await postProjectGroupMessage(gid, draft.value.trim())
    draft.value = ''
    await load(true)
    scrollBottom()
  } catch (e) {
    ElMessage.error('发群消息失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    sending.value = false
  }
}

async function confirmQuestion(qid: string) {
  const res = (resolutionDrafts.value[qid] || '').trim()
  if (!res) {
    ElMessage.warning('先写一句确认结论')
    return
  }
  resolvingId.value = qid
  try {
    await resolveProjectQuestion(qid, res)
    resolutionDrafts.value[qid] = ''
    await load(true)
  } catch (e) {
    ElMessage.error('确认失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    resolvingId.value = ''
  }
}

defineExpose({ reload: load, data })

const allGroupTickets = computed(() => data.value?.tickets?.length ? data.value.tickets : props.tickets)
const stats = computed(() => {
  const list = allGroupTickets.value || []
  const running = list.filter((t) => ['running', 'assigned', 'open', 'ready'].includes(t.status)).length
  const pending = list.filter((t) => t.status === 'pending_acceptance').length
  const done = list.filter((t) => t.status === 'done').length
  const failed = list.filter((t) => ['failed', 'cancelled', 'stopped'].includes(t.status)).length
  const tokens = list.reduce((s, t) => s + (Number(t.spent_tokens) || 0), 0)
  return {
    members: data.value?.members?.length || 0,
    msgs: data.value?.messages?.length || 0,
    tickets: list.length,
    running, pending, done, failed, tokens,
    questions: openQuestions.value.length,
  }
})
const boardCols = computed(() => {
  const list = allGroupTickets.value || []
  const pick = (fn: (t: TicketRow) => boolean) => list.filter(fn)
  return [
    { key: 'ready', label: '待派发', items: pick((t) => ['open', 'ready', 'backlog'].includes(t.status)) },
    { key: 'running', label: '进行中', items: pick((t) => ['assigned', 'running', 'discussing'].includes(t.status)) },
    { key: 'pending', label: '待验收', items: pick((t) => t.status === 'pending_acceptance') },
    { key: 'done', label: '已完成', items: pick((t) => t.status === 'done') },
    { key: 'closed', label: '失败/取消', items: pick((t) => ['failed', 'cancelled', 'stopped'].includes(t.status)) },
  ]
})
function botNameOf(id: string): string {
  return data.value?.members?.find((m) => m.bot_id === id)?.name || id
}
</script>

<template>
  <div class="flex flex-col h-full min-h-0">
    <!-- 未建群时的状态 -->
    <div v-if="!data?.room" class="py-10 text-center text-[12.5px] text-ink-3">
      <div v-if="loading">正在连接项目群…</div>
      <div v-else>项目群还没建起来 —— 切到「路由对话」标签把项目目标告诉路由，路由建好群拉好专家后，这里会实时显示全群对话。</div>
    </div>

    <template v-else>
      <!-- 群信息条 -->
      <div class="shrink-0 px-4 py-2 border-b border-line/60 bg-sunken/40 flex items-center gap-2 flex-wrap text-[11.5px]">
        <span class="font-semibold text-ink text-[13px]">{{ data.group?.name || '项目群' }}</span>
        <span class="text-ink-3">{{ data.members?.length || 0 }} 位成员</span>
        <span v-if="data.room.status === 'completed'" class="px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-400 border border-emerald-500/30">项目已完成</span>
        <div class="ml-auto flex items-center rounded-lg border border-line bg-card p-0.5 text-[11px] shrink-0">
          <button type="button" class="px-2.5 py-0.5 rounded-md transition-colors" :class="view === 'chat' ? 'bg-primary-soft text-primary font-medium' : 'text-ink-3 hover:text-ink'" @click="emit('update:view', 'chat')">群聊</button>
          <button type="button" class="px-2.5 py-0.5 rounded-md transition-colors" :class="view === 'board' ? 'bg-primary-soft text-primary font-medium' : 'text-ink-3 hover:text-ink'" @click="emit('update:view', 'board')">任务看板</button>
        </div>
        <router-link
          v-if="data.room.session_id"
          :to="{ path: '/router', query: { session: data.room.session_id } }"
          class="ml-2 text-primary hover:underline shrink-0"
        >去路由页 ›</router-link>
        <div :class="data.room.session_id ? '' : 'ml-auto'" class="flex items-center gap-1.5 flex-wrap max-w-[55%] justify-end">
          <span
            v-for="m in data.members"
            :key="m.bot_id"
            class="px-1.5 py-0.5 rounded-full text-[10.5px] border"
            :class="m.bot_id === leadId ? 'border-amber-500/40 text-amber-400 bg-amber-500/10' : 'border-line text-ink-3 bg-card/50'"
            :title="m.bot_id === leadId ? '项目负责人 Lead' : '领域专家'"
          >{{ m.bot_id === leadId ? '★ ' : '' }}{{ m.name }}<span v-if="modelTag(m.bot_id)" class="opacity-80 font-normal ml-0.5">· {{ modelTag(m.bot_id) }}</span></span>
        </div>
      </div>

      <!-- 未确认问题横幅（可直接在这里拍板） -->
      <div v-if="openQuestions.length" class="shrink-0 px-4 py-2 space-y-2 bg-amber-500/5 border-b border-amber-500/25">
        <div v-for="q in openQuestions" :key="q.id" class="rounded-card border border-amber-500/30 bg-card/80 p-2.5">
          <div class="flex items-center gap-2 text-[12px] font-medium text-amber-400">
            <span>待确认问题 {{ q.id }}</span>
            <span v-if="q.scope === 'router'" class="text-[10.5px] font-normal text-ink-3">需要拍板；相关工单已暂停，其它工单照常推进</span>
          </div>
          <div class="mt-1 text-[12.5px] text-ink leading-[1.55] whitespace-pre-wrap">{{ q.question }}</div>
          <div class="mt-2 flex items-center gap-2">
            <input
              v-model="resolutionDrafts[q.id]"
              placeholder="写下你的确认结论…"
              class="flex-1 rounded border border-line bg-sunken px-2.5 py-1.5 text-[12px] text-ink outline-none focus:border-primary"
              @keydown.enter="confirmQuestion(q.id)"
            />
            <button type="button" class="wb-btn-grad !py-1.5 !px-3 text-xs" :disabled="resolvingId === q.id" @click="confirmQuestion(q.id)">
              确认并恢复任务
            </button>
          </div>
        </div>
      </div>

      <!-- 统计与任务看板 -->
      <div v-if="view === 'board'" class="flex-1 min-h-0 flex flex-col overflow-hidden">
        <!-- 统计卡片行 -->
        <div class="shrink-0 px-4 py-3 grid grid-cols-2 sm:grid-cols-4 xl:grid-cols-8 gap-2 border-b border-line/60 bg-card/40">
          <div class="rounded-card border border-line bg-card p-2.5"><div class="text-[11px] text-ink-3">成员</div><div class="text-lg font-semibold text-ink tabular-nums">{{ stats.members }}</div></div>
          <div class="rounded-card border border-line bg-card p-2.5"><div class="text-[11px] text-ink-3">群消息</div><div class="text-lg font-semibold text-ink tabular-nums">{{ stats.msgs }}</div></div>
          <div class="rounded-card border border-line bg-card p-2.5"><div class="text-[11px] text-ink-3">子任务总数</div><div class="text-lg font-semibold text-ink tabular-nums">{{ stats.tickets }}</div></div>
          <div class="rounded-card border border-primary/30 bg-primary/5 p-2.5"><div class="text-[11px] text-ink-3">进行中</div><div class="text-lg font-semibold text-primary tabular-nums">{{ stats.running }}</div></div>
          <div class="rounded-card border border-amber-500/30 bg-amber-500/5 p-2.5"><div class="text-[11px] text-ink-3">待验收</div><div class="text-lg font-semibold text-amber-400 tabular-nums">{{ stats.pending }}</div></div>
          <div class="rounded-card border border-emerald-500/30 bg-emerald-500/5 p-2.5"><div class="text-[11px] text-ink-3">已完成</div><div class="text-lg font-semibold text-emerald-400 tabular-nums">{{ stats.done }}</div></div>
          <div class="rounded-card border border-line bg-card p-2.5"><div class="text-[11px] text-ink-3">失败/取消</div><div class="text-lg font-semibold text-rose-400 tabular-nums">{{ stats.failed }}</div></div>
          <div class="rounded-card border border-line bg-card p-2.5"><div class="text-[11px] text-ink-3">累计 Tokens</div><div class="text-lg font-semibold text-ink tabular-nums">{{ formatTokens(stats.tokens) }}</div></div>
        </div>
        <!-- 各成员负责情况 -->
        <div class="shrink-0 px-4 py-2.5 flex flex-wrap items-center gap-2 border-b border-line/50 text-[11.5px]">
          <span class="text-ink-3">成员负载与当前模型：</span>
          <div v-for="m in data.members" :key="'load-'+m.bot_id" class="px-2.5 py-1 rounded-full border border-line bg-card/70 flex items-center gap-1.5">
            <span class="font-medium text-ink">{{ m.name }}</span>
            <span v-if="modelTag(m.bot_id)" class="text-primary">· {{ modelTag(m.bot_id) }}</span>
            <span class="text-ink-3">在办 {{ allGroupTickets.filter(t => t.bot_id === m.bot_id && ['running','assigned','discussing'].includes(t.status)).length }} / 完成 {{ allGroupTickets.filter(t => t.bot_id === m.bot_id && t.status === 'done').length }}</span>
          </div>
        </div>
        <!-- 看板列 -->
        <div class="flex-1 min-h-0 overflow-y-auto p-3 grid grid-cols-2 xl:grid-cols-5 gap-3 items-start">
          <div v-for="col in boardCols" :key="col.key" class="min-w-0 rounded-card border border-line bg-sunken/50 flex flex-col max-h-full">
            <div class="px-3 py-2 border-b border-line/60 flex items-center justify-between text-[12px] font-medium text-ink">
              <span>{{ col.label }}</span>
              <span class="text-[11px] text-ink-3 tabular-nums">{{ col.items.length }}</span>
            </div>
            <div class="p-2 space-y-2 overflow-y-auto">
              <div
                v-for="t in col.items"
                :key="'bd-'+t.id"
                class="rounded-lg border border-line bg-card p-2.5 cursor-pointer hover:border-primary transition-colors"
                @click="boardTicketId = t.id"
              >
                <div class="text-[12px] font-medium text-ink leading-snug line-clamp-2">{{ t.title }}</div>
                <div class="mt-2 flex items-center justify-between text-[10.5px] text-ink-3">
                  <span class="truncate max-w-[130px]">{{ botNameOf(t.bot_id) || '未指派' }}</span>
                  <span class="tabular-nums">{{ formatTokens(t.spent_tokens) }}</span>
                </div>
              </div>
              <div v-if="!col.items.length" class="py-4 text-center text-[11px] text-ink-3">空</div>
            </div>
          </div>
        </div>
      </div>

      <!-- 群消息流 -->
      <div v-else ref="scroller" class="flex-1 min-h-0 overflow-y-auto px-4 py-4 space-y-3.5">
        <div
          v-for="m in data.messages"
          :key="m.id"
          class="group flex gap-2.5"
          :class="m.sender_role === 'user' ? 'flex-row-reverse' : ''"
        >
          <!-- 头像 -->
          <div
            v-if="m.sender_role !== 'system'"
            class="w-8 h-8 rounded-lg flex items-center justify-center text-[12px] font-semibold shrink-0 mt-0.5"
            :class="m.sender_role === 'user' ? 'bg-primary text-white' : avatarClass(m.sender_bot_id)"
          >
            {{ m.sender_role === 'user' ? '我' : m.sender_name.slice(0, 1) }}
          </div>

          <!-- 内容 -->
          <div class="min-w-0 max-w-[80%]" :class="m.sender_role === 'user' ? 'items-end text-right' : ''">
            <div v-if="m.sender_role !== 'system'" class="flex items-center gap-2 text-[11px] text-ink-3 mb-1" :class="m.sender_role === 'user' ? 'justify-end' : ''">
              <span class="font-medium text-ink-2">{{ m.sender_name }}</span>
              <span v-if="m.sender_bot_id && modelTag(m.sender_bot_id)" class="text-[10px] text-ink-3 bg-sunken px-1.5 py-0.5 rounded">{{ modelTag(m.sender_bot_id) }}</span>
              <span v-if="m.sender_bot_id === leadId" class="px-1 py-0 rounded bg-amber-500/15 text-amber-400 text-[10px]">负责人</span>
              <span v-if="m.mention_all" class="px-1 py-0 rounded bg-rose-500/15 text-rose-400 text-[10px]">@全体成员</span>
              <span class="tabular-nums">{{ fmtTime(m.created_at) }}</span>
            </div>

            <!-- 系统提示 -->
            <div v-if="m.sender_role === 'system'" class="mx-auto max-w-full rounded-lg bg-sunken/80 border border-line/60 px-3 py-2 text-[11.5px] text-ink-3 leading-[1.6] whitespace-pre-wrap">
              <div v-for="(s, si) in contentSegs(m.content)" :key="si" :class="s.at ? 'text-primary font-medium' : ''" class="inline">{{ s.text }}</div>
            </div>
            <!-- 用户/Bot 气泡 -->
            <div
              v-else
              class="rounded-2xl px-3.5 py-2.5 text-[13px] leading-[1.65] whitespace-pre-wrap break-words shadow-sm"
              :class="m.sender_role === 'user' ? 'bg-primary text-white rounded-tr-sm' : 'bg-card border border-line text-ink rounded-tl-sm'"
            >
              <template v-for="s in contentSegs(m.content)">
                <span :class="s.at ? (m.sender_role === 'user' ? 'underline font-semibold' : 'text-primary font-medium') : ''">{{ s.text }}</span>
              </template>
            </div>

            <!-- 关联工单卡 -->
            <div v-if="m.ticket_id" class="mt-1.5 rounded-card border border-line bg-card/80 px-3 py-2 text-left cursor-pointer hover:border-primary transition-colors" @click="emit('open-ticket', m.ticket_id)">
              <div class="flex items-center gap-2 text-[11.5px]">
                <span class="font-mono text-ink-3">{{ m.ticket_id.slice(0, 12) }}</span>
                <span v-if="ticketMap.get(m.ticket_id)" class="px-1.5 py-0.5 rounded text-[10.5px]" :class="tagCls(ticketStatusMeta(ticketMap.get(m.ticket_id)!.status).type)">
                  {{ ticketStatusMeta(ticketMap.get(m.ticket_id)!.status).label }}
                </span>
                <span class="ml-auto text-primary">查看详情 ›</span>
              </div>
              <div class="mt-0.5 text-[12px] text-ink truncate">{{ ticketMap.get(m.ticket_id)?.title || '查看工单详情' }}</div>
            </div>
          </div>
        </div>
      </div>

      <!-- 在群里发言（像微信一样 @ 人或 @ 全体） -->
      <div v-if="view !== 'board'" class="shrink-0 border-t border-line px-4 pt-2.5 pb-3 bg-sunken/40 relative">
        <div v-if="showMentionMenu" class="absolute bottom-full mb-1 left-4 rounded-card border border-line bg-card shadow-xl p-1.5 flex flex-wrap gap-1.5 z-20 max-w-[480px]">
          <button type="button" class="px-2 py-1 rounded text-[11.5px] hover:bg-hover text-rose-400" @click="pickMention('全体成员')">@全体成员</button>
          <button
            v-for="mem in data.members"
            :key="mem.bot_id"
            type="button"
            class="px-2 py-1 rounded text-[11.5px] hover:bg-hover text-ink"
            @click="pickMention(mem.name)"
          >@{{ mem.name }}</button>
        </div>
        <textarea
          v-model="draft"
          :rows="2"
          placeholder="在项目群里发言…（输入 @名字 可直接询问某位专家或 Lead 的进度，被 @ 的人必须回复；@全体成员 大家都要回）"
          class="w-full rounded-card border border-line bg-sunken px-3 py-2 text-[13px] text-ink outline-none focus:border-primary resize-none placeholder:text-ink-3"
          @keydown.enter.exact.prevent="sendGroupMsg"
        />
        <div class="mt-1.5 flex items-center justify-between">
          <button type="button" class="text-[11.5px] text-primary hover:underline" @click="showMentionMenu = !showMentionMenu">
            {{ mentionPick ? mentionPick : '＋ 快捷 @ 成员' }}
          </button>
          <button type="button" class="wb-btn-grad !py-1.5 text-xs" :disabled="sending || !draft.trim()" @click="sendGroupMsg">
            {{ sending ? '发送中…' : '发到群里' }}
          </button>
        </div>
      </div>
    </template>

    <el-drawer v-model="boardDrawer" size="620px" title="子任务详情">
      <div class="p-4">
        <TicketDetail v-if="boardTicketId" :ticket-id="boardTicketId" @changed="load(true)" />
      </div>
    </el-drawer>
  </div>
</template>
