<script setup lang="ts">
// Worker 对话页（2026-12-07）。
//
// 用户要的形态（原话）：「单独 bot 用对话形式展示，展示使用记录，进入出现最低端
// 展示 50 条最近消息，可往上拉加载类似微信」。
//
// 所以这页就是**微信**：
//   - 进来直接定位在最底部（最新一条），显示最近 50 条；
//   - 往上滑到顶，加载更早的 50 条，**并把视口钉在原地**（不是跳回顶部）；
//   - 底部输入框发消息。
//
// 数据源 = `GET /api/bots/:id/chat`（agent_messages）。这是真正喂给模型的对话：
// user → assistant → tool → assistant…，就是"聊天记录"本身。
//
// 内容映射（三类 role）：
//   - user      → 右侧绿色气泡（"我"说的）。注意 Worker 的首条 user 是内核注入的
//                 任务书（带【你的领域】前缀），不是用户真说的话，要剥掉外壳只显示
//                 任务目标；
//   - assistant → 左侧气泡。带 tool_calls 的那轮 content 通常是空的，显示成
//                 「调用了 X」的一行提示；
//   - tool      → 折叠成一行「工具结果」，点开看输出。
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { listBots, type BotSpec } from '@/api/bots'
import { getBotChat, listTickets, postTicketThread, type BotChatMessage, type TicketRow } from '@/api/tickets'
import BotAvatar from '@/components/BotAvatar.vue'

const route = useRoute()
const router = useRouter()

const botId = computed(() => String(route.query.bot || ''))
/** 只看某一张工单的轨迹（从工单页「查看对话」进来）。空 = 这个 Worker 的全部历史。 */
const ticketId = computed(() => String(route.query.ticket || ''))
const bots = ref<BotSpec[]>([])
const bot = computed(() => bots.value.find((b) => b.id === botId.value) || null)

const messages = ref<BotChatMessage[]>([])
const newestTicket = ref<TicketRow | null>(null)
const loading = ref(false)
const loadingMore = ref(false)
const hasMore = ref(false)
const nextCursor = ref(0)
const error = ref('')
const draft = ref('')
const sending = ref(false)
const scrollRef = ref<HTMLElement | null>(null)
/** 展开的工具结果（按 message id）。 */
const openTools = ref<Set<number>>(new Set())

const PAGE = 50

/** 加载第一页（最新 50 条）。 */
async function loadFirst() {
  if (!botId.value) return
  loading.value = true
  error.value = ''
  messages.value = []
  try {
    const page = await getBotChat(botId.value, { limit: PAGE, ticket: ticketId.value })
    messages.value = page.messages || []
    hasMore.value = page.has_more
    nextCursor.value = page.next_cursor || 0
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

/** 上滑加载更早一页，并把视口钉在原地。 */
async function loadOlder() {
  if (loadingMore.value || !hasMore.value || !nextCursor.value) return
  const el = scrollRef.value
  if (!el) return
  loadingMore.value = true
  // 记录加载前的总高度：新内容插到顶部后，用它把 scrollTop 顶下去，
  // 这样用户看到的还是原来那条消息（否则会"跳"到最顶上）。
  const beforeHeight = el.scrollHeight
  const beforeTop = el.scrollTop
  try {
    const page = await getBotChat(botId.value, { before: nextCursor.value, limit: PAGE, ticket: ticketId.value })
    const older = page.messages || []
    if (older.length) messages.value = [...older, ...messages.value]
    hasMore.value = page.has_more
    nextCursor.value = page.next_cursor || 0
    await nextTick()
    el.scrollTop = beforeTop + (el.scrollHeight - beforeHeight)
  } catch (e) {
    ElMessage.error('加载更早的消息失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loadingMore.value = false
  }
}

/** 滚到顶附近就预加载（留 80px 提前量，滑动更顺）。 */
function onScroll() {
  const el = scrollRef.value
  if (!el) return
  if (el.scrollTop < 80) void loadOlder()
}

function scrollToBottom(instant = false) {
  const el = scrollRef.value
  if (!el) return
  const go = () => {
    // 不用 scrollHeight：最后一条常是一大段报告，滚到它**顶部**才能读全。
    // （实测：直接滚到底只会看到报告的尾巴，开头在屏外。）
    //
    // 也不能用 last.offsetTop：它是相对**最近的定位祖先**的，而滚动容器
    // 不一定是定位元素——算出来的值偏大，被 clamp 成最大滚动量（= 又回到屏底）。
    // 用 rect 差值：目标 = 当前滚动量 + (元素顶 - 容器顶)。
    const items = el.querySelectorAll('[data-msg]')
    const last = items[items.length - 1] as HTMLElement | undefined
    let top = el.scrollHeight
    if (last) {
      const elRect = el.getBoundingClientRect()
      const lastRect = last.getBoundingClientRect()
      const atTop = el.scrollTop + (lastRect.top - elRect.top) - 12
      // 最后一条**比可视区还高**时（典型：一整篇报告）滚到它顶部等于把中间段落
      // 全推到屏外，不如滚到底让用户看到结尾（想看从头自己上滑）。
      const tallerThanView = lastRect.height > elRect.height - 24
      top = tallerThanView ? el.scrollHeight : atTop
    }
    if (instant) el.scrollTop = top
    else el.scrollTo({ top, behavior: 'smooth' })
  }
  // 双 rAF：第一帧 DOM 挂上，第二帧字体/段落高度才稳定，否则量到的 rect 偏小。
  requestAnimationFrame(() => requestAnimationFrame(go))
}

/** Worker 首条 user 是内核注入的任务书，剥掉外壳只留任务目标。 */
function displayContent(m: BotChatMessage): string {
  const raw = m.content || ''
  if (m.role !== 'user') return raw
  // 【你的领域】xxx\n<任务>\n\n【上一轮结果】…  —— 只取任务主体
  let text = raw
  const firstBreak = text.indexOf('\n')
  if (text.startsWith('【你的领域】') && firstBreak > 0) text = text.slice(firstBreak + 1)
  // 去掉尾部的"上一轮结果"/"继续"等内核附加段
  for (const marker of ['\n\n【上一轮结果】', '\n\n【已有进展】', '\n\n【当前任务】']) {
    const i = text.indexOf(marker)
    if (i >= 0) text = text.slice(0, i)
  }
  return text.trim()
}

/** tool 消息的 content 是 {"tool":..,"success":..,"output":..}，解析成人话。 */
function toolInfo(m: BotChatMessage): { name: string; ok: boolean; output: string } {
  try {
    const o = JSON.parse(m.content || '{}') as { tool?: string; success?: boolean; output?: string; error?: string }
    return { name: o.tool || '工具', ok: o.success !== false, output: o.output || o.error || '' }
  } catch {
    return { name: '工具', ok: true, output: m.content || '' }
  }
}

/** assistant 的 tool_calls → 工具名列表。 */
function toolCallNames(m: BotChatMessage): string[] {
  const raw = m.tool_calls as { function?: { name?: string } }[] | undefined
  if (!Array.isArray(raw)) return []
  return raw.map((c) => c?.function?.name || '').filter(Boolean)
}

function toggleTool(id: number) {
  const s = new Set(openTools.value)
  if (s.has(id)) s.delete(id)
  else s.add(id)
  openTools.value = s
}

/** 时间分隔：两条消息间隔超过 5 分钟就插一条时间戳（微信同款）。 */
function needTimeSep(i: number): boolean {
  if (i === 0) return true
  const cur = messages.value[i]?.created_at
  const prev = messages.value[i - 1]?.created_at
  if (!cur || !prev) return false
  return new Date(cur).getTime() - new Date(prev).getTime() > 5 * 60 * 1000
}

function timeOf(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const now = new Date()
  const hm = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
  if (d.toDateString() === now.toDateString()) return hm
  return `${d.getMonth() + 1}月${d.getDate()}日 ${hm}`
}

/** 找到这个 Worker 最新的一张可投递工单（输入框要投给它）。 */
async function loadNewestTicket() {
  try {
    const res = await listTickets({ bot: botId.value, limit: 1 })
    newestTicket.value = (res.tickets || [])[0] || null
  } catch { newestTicket.value = null }
}

async function send() {
  const content = draft.value.trim()
  if (!content || sending.value) return
  if (!newestTicket.value) {
    ElMessage.warning('这个 Worker 还没接过活，先去「路由」页给它派一件事')
    return
  }
  sending.value = true
  try {
    const res = await postTicketThread(newestTicket.value.id, content)
    draft.value = ''
    ElMessage.success(res.queued ? '已投递，它下一轮会看到' : '已发往该 Worker')
    await loadFirst()
    await loadNewestTicket()
    await nextTick()
    scrollToBottom()
  } catch (e) {
    // 失败保留草稿：不该因为一次投递失败就让用户重打一遍。
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    sending.value = false
  }
}

watch(botId, async () => {
  messages.value = []
  openTools.value = new Set()
  await loadFirst()
  await loadNewestTicket()
  await nextTick()
  scrollToBottom(true)
})

/** 去掉工单过滤，回到这个 Worker 的完整履历（不离开当前页）。 */
function clearTicketFilter() {
  void router.replace({ path: '/workers/chat', query: { bot: botId.value } })
  messages.value = []
  openTools.value = new Set()
  void loadFirst().then(async () => {
    await nextTick()
    scrollToBottom(true)
  })
}

// ticket 变化（包括从工单页反复点进来）也要重拉：query 变了但组件被复用。
watch(ticketId, () => {
  messages.value = []
  openTools.value = new Set()
  void loadFirst().then(async () => {
    await nextTick()
    scrollToBottom(true)
  })
})

onMounted(async () => {
  try {
    bots.value = (await listBots()).bots || []
  } catch { /* 名册不可达：页面仍能显示对话，只是没有名字头像 */ }
  await loadFirst()
  await loadNewestTicket()
  await nextTick()
  // 进来直接在最底部（最新一条）——微信同款。
  scrollToBottom(true)
})
</script>

<template>
  <div class="wb-bleed flex flex-col h-full min-h-0 bg-page">
    <!-- ===== 头 ===== -->
    <header class="shrink-0 flex items-center gap-3 px-6 py-2.5 border-b border-line bg-card/60">
      <button type="button" class="wb-icon-btn" title="返回花名册" @click="router.push('/bots')">
        <el-icon class="text-sm"><ArrowLeft /></el-icon>
      </button>
      <BotAvatar :name="bot?.name || botId" :avatar="bot?.avatar" :size="32" />
      <div class="min-w-0 flex-1">
        <div class="flex items-center gap-2">
          <h1 class="text-sm font-semibold truncate">{{ bot?.name || botId || 'Worker' }}</h1>
          <span v-if="bot?.builtin" class="wb-badge">预置</span>
          <!-- 从工单页进来：这里只看那张单的轨迹。 */ -->
          <span
            v-if="ticketId"
            class="wb-badge wb-badge-primary shrink-0 cursor-pointer"
            title="只看这张工单的轨迹；点“看全部”回到这个 Worker 的完整履历"
            @click="clearTicketFilter"
          >工单 {{ ticketId.slice(0, 12) }} · 看全部 ›</span>
        </div>
        <div class="text-[11px] text-ink-3 truncate">{{ bot?.duties || '（没有填写职责）' }}</div>
      </div>
      <span v-if="messages.length" class="text-[11px] text-ink-3 shrink-0 tabular-nums">
        {{ messages.length }}{{ hasMore ? '+' : '' }} 条
      </span>
    </header>

    <div v-if="error" class="p-6">
      <el-alert type="error" :title="error" :closable="false" />
    </div>

    <div v-else-if="!botId" class="p-6 text-ink-2 text-sm">
      从「花名册」选一个 Worker。
    </div>

    <template v-else>
      <!-- ===== 消息流 ===== -->
      <div ref="scrollRef" class="flex-1 min-h-0 overflow-y-auto px-6" @scroll.passive="onScroll">
        <div class="max-w-[760px] mx-auto py-4">
          <!-- 顶部：加载更早 -->
          <div class="text-center pb-3">
            <button
              v-if="hasMore"
              type="button"
              class="text-[11px] text-ink-3 hover:text-ink-2 px-3 py-1"
              :disabled="loadingMore"
              @click="loadOlder"
            >
              {{ loadingMore ? '正在加载…' : '往上滑看更早的消息 ↑' }}
            </button>
            <span v-else-if="messages.length" class="text-[11px] text-ink-3">— 这是最早的记录 —</span>
          </div>

          <div v-if="loading" class="text-center text-xs text-ink-3 py-16">加载中…</div>

          <div v-else-if="!messages.length" class="py-16 text-center">
            <div class="text-sm text-ink-2 mb-1">这个 Worker 还没干过活</div>
            <div class="text-xs text-ink-3">去「路由」页说一句需求，它会自己找人办。</div>
          </div>

          <template v-for="(m, i) in messages" :key="m.id">
            <!-- 时间分隔 -->
            <div v-if="needTimeSep(i)" class="text-center text-[11px] text-ink-3 my-3">
              {{ timeOf(m.created_at) }}
            </div>

            <!-- 我（右侧） -->
            <div v-if="m.role === 'user'" data-msg class="flex items-start gap-2.5 justify-end my-2.5">
              <!-- 只用 .wb-bubble-me：叠上 .wb-bubble 会同时拿到 inline-block
                   与 inline-flex 两种 display，且 wb-bubble 的 padding 与 me 版的
                   水平 padding 打架（2026-12-07）。 -->
              <div class="wb-bubble-me !max-w-full">
                <div class="whitespace-pre-wrap break-words text-sm">{{ displayContent(m) }}</div>
              </div>
              <div class="wb-avatar-me shrink-0">我</div>
            </div>

            <!-- Worker（左侧） -->
            <div v-else-if="m.role === 'assistant'" data-msg class="flex items-start gap-2.5 my-2.5">
              <BotAvatar :name="bot?.name || botId" :avatar="bot?.avatar" :size="28" class="shrink-0 mt-0.5" />
              <div class="min-w-0 max-w-[76%]">
                <!-- 这轮调了工具 -->
                <div v-if="toolCallNames(m).length" class="flex flex-wrap gap-1 mb-1">
                  <span
                    v-for="(n, k) in toolCallNames(m)"
                    :key="k"
                    class="wb-tag-mono text-[11px] opacity-80"
                  >{{ n }}</span>
                </div>
                <!-- 正文（有些轮次只有工具调用没有正文） -->
                <div v-if="m.content?.trim()" class="wb-panel p-3 text-sm leading-relaxed">
                  <div class="whitespace-pre-wrap break-words">{{ m.content }}</div>
                </div>
                <!-- 只有工具调用、没正文：给一句轻提示，避免留下空白 -->
                <div v-else-if="toolCallNames(m).length" class="text-[11px] text-ink-3 italic">
                  正在调用工具…
                </div>
              </div>
            </div>

            <!-- 工具结果（折叠） -->
            <div v-else-if="m.role === 'tool'" data-msg class="flex items-start gap-2.5 my-1.5 pl-[38px]">
              <button
                type="button"
                class="text-left w-full max-w-[76%] rounded-btn border border-line/60 bg-sunken/60 px-2.5 py-1.5 hover:border-line-strong transition-colors"
                @click="toggleTool(m.id)"
              >
                <div class="flex items-center gap-1.5 text-[11px]">
                  <span
                    class="w-1.5 h-1.5 rounded-full shrink-0"
                    :class="toolInfo(m).ok ? 'wb-dot-success' : 'wb-dot-danger'"
                  />
                  <span class="text-ink-2">{{ toolInfo(m).name }}</span>
                  <span class="text-ink-3">{{ toolInfo(m).ok ? '成功' : '失败' }}</span>
                  <span class="text-ink-3 ml-auto">{{ openTools.has(m.id) ? '收起' : '看输出' }}</span>
                </div>
                <pre
                  v-if="openTools.has(m.id)"
                  class="mt-1.5 max-h-56 overflow-auto text-[11px] leading-relaxed text-ink-2 whitespace-pre-wrap break-all font-mono"
                >{{ toolInfo(m).output || '（无输出）' }}</pre>
              </button>
            </div>
          </template>

          <div v-if="messages.length" class="h-2" />
        </div>
      </div>

      <!-- ===== 底部输入 ===== -->
      <div class="shrink-0 border-t border-line bg-sunken">
        <div class="max-w-[760px] mx-auto px-6 py-3">
          <div class="flex items-end gap-2">
            <textarea
              v-model="draft"
              rows="2"
              :placeholder="newestTicket ? '跟它说点什么…（回车发送，Shift+回车换行）' : '它还没有可留言的任务——去路由页给它派一件'"
              :disabled="sending || !newestTicket"
              class="flex-1 resize-none rounded-btn border border-line bg-card px-3 py-2 text-sm text-ink placeholder:text-ink-3 focus:outline-none focus:border-primary/60 disabled:opacity-60"
              @keydown.enter.exact.prevent="send"
            />
            <el-button type="primary" :loading="sending" :disabled="!draft.trim() || !newestTicket" @click="send">
              发送
            </el-button>
          </div>
          <div class="text-[11px] text-ink-3 mt-1.5">
            <template v-if="newestTicket">
              消息投给这个 Worker 最新任务的执行者：还在跑就下一轮看到；已结束就带着这句话重跑一次。
            </template>
            <template v-else>
              这个 Worker 还没有进行中的任务，所以无处投递。去「路由」页说一句需求——派给它之后就能直接对话。
            </template>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>
