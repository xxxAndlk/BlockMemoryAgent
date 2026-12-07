<script setup lang="ts">
// Worker 对话页（2026-12-07）。
//
// 用户的要求原话：「单独 bot 进入后就和正常对话一样，但是展示这个 bot 的使用任务记录，
// 往上滑的形式展示」。
//
// 所以这页 = **一个聊天窗口**，而聊天记录不是"消息"，是这个 Worker 干过的**任务**
// （工单）。往上滑 = 越往上越早的活，滑到顶自动加载更早的。
//
// 为什么以工单为"对话轮次"而不是 agent_messages：
//   Worker 的每一次执行都是一个子 Agent（agent_id = <session>/bot:<id>-<n>），
//   每次执行的上下文是独立的。把三个不同 attempt 的消息混成一条时间线，看起来
//   像"它记得自己说过什么"，其实不记得——那是三个互不相识的人。工单是这个
//   Worker 唯一真实的"连续履历"，一次任务 = 一轮对话。
//
// 输入框 = 给最新那张单的执行者留言（走后端 ThreadMessage：跑着就邮箱注入，
// 终态就同 ID 复活重跑）。**没有工单时**先建一张，这样"直接跟 Bot 说话"就有落点。
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { listBots, type BotSpec } from '@/api/bots'
import { listTickets, postTicketThread, type TicketRow } from '@/api/tickets'
import { ticketStatusMeta } from '@/utils/ticket'
import BotAvatar from '@/components/BotAvatar.vue'
import TicketDetail from '@/components/TicketDetail.vue'

const route = useRoute()
const router = useRouter()

const botId = computed(() => String(route.query.bot || ''))
const bots = ref<BotSpec[]>([])
const bot = computed(() => bots.value.find((b) => b.id === botId.value) || null)

const tickets = ref<TicketRow[]>([])
const loading = ref(false)
const loadingMore = ref(false)
const error = ref('')
const draft = ref('')
const sending = ref(false)
const scrollRef = ref<HTMLElement | null>(null)

/** 展开的任务（点某轮"深看"时把完整报告与事件流摊开）。 */
const expanded = ref<string>('')

/** 每页条数：一屏大约 4~6 轮，翻页太小会频繁打断阅读。 */
const PAGE = 20
const hasMore = ref(false)

async function load(reset = true) {
  if (!botId.value) return
  if (reset) { loading.value = true; error.value = '' } else { loadingMore.value = true }
  try {
    // 多取一条判定"是否还有更早的"：后端 limit 是精确截断，没有 cursor，
    // 用条数比较即可（同一个 Bot 的工单量级是几十到几百）。
    const res = await listTickets({ bot: botId.value, limit: tickets.value.length + PAGE + 1 })
    const all = res.tickets || []
    hasMore.value = all.length > tickets.value.length + PAGE
    tickets.value = all.slice(0, tickets.value.length + PAGE)
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
    loadingMore.value = false
  }
}

/** 最早的一张 = 数组末尾（后端按 created_at DESC 返回）。 */
const oldest = computed(() => tickets.value[tickets.value.length - 1] || null)
/** 最新的一张 = 正在跑的那轮（输入框投给它）。 */
const newest = computed(() => tickets.value[0] || null)

function shortDir(p: string) {
  const parts = p.replace(/\\/g, '/').split('/').filter(Boolean)
  return parts.slice(-2).join('/') || p
}

function statusClass(s: string) {
  const t = ticketStatusMeta(s).type
  return t === 'success' ? 'wb-dot-success'
    : t === 'warning' ? 'wb-dot-warning'
      : t === 'danger' ? 'wb-dot-danger' : 'wb-dot-primary'
}

/** 往上滑到顶：加载更早的任务（并保持视口不跳）。 */
async function onScroll() {
  const el = scrollRef.value
  if (!el || loadingMore.value || !hasMore.value) return
  if (el.scrollTop > 40) return
  const before = el.scrollHeight
  await load(false)
  await nextTick()
  // 内容往上长了多少，就把滚动位置往下推同样多——否则视口会"跳"到最新那条。
  el.scrollTop = el.scrollHeight - before
}

async function send() {
  const content = draft.value.trim()
  if (!content || sending.value) return
  if (!newest.value) {
    ElMessage.warning('这个 Worker 还没接过活，先去「路由」页给它派一件事')
    return
  }
  sending.value = true
  try {
    const res = await postTicketThread(newest.value.id, content)
    draft.value = ''
    ElMessage.success(res.queued ? '已投递，它下一轮会看到' : '已发往该 Worker')
    await load(true)
    await nextTick()
    scrollToLatest()
  } catch (e) {
    // 失败保留草稿：不该因为一次投递失败就让用户重打一遍。
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    sending.value = false
  }
}

function scrollToLatest() {
  const el = scrollRef.value
  if (el) el.scrollTop = 0
}

function toggleExpand(id: string) {
  expanded.value = expanded.value === id ? '' : id
}

/** 时间：同一天只显示时分，跨天显示月日。 */
function whenLabel(iso: string) {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const now = new Date()
  const sameDay = d.toDateString() === now.toDateString()
  const hm = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
  return sameDay ? hm : `${d.getMonth() + 1}月${d.getDate()}日 ${hm}`
}

watch(botId, () => { tickets.value = []; expanded.value = ''; load(true) })

onMounted(async () => {
  try {
    bots.value = (await listBots()).bots || []
  } catch { /* 名册不可达：页面仍能显示任务，只是没有名字头像 */ }
  await load(true)
  await nextTick()
  scrollToLatest()
})
</script>

<template>
  <div class="wb-bleed wb-ambient flex flex-col h-full min-h-0">
    <!-- ===== 头：这是谁 ===== -->
    <header class="shrink-0 flex items-center gap-3 px-6 py-3 border-b border-line bg-card/60">
      <button type="button" class="wb-icon-btn" title="返回花名册" @click="router.push('/bots')">
        <el-icon class="text-sm"><ArrowLeft /></el-icon>
      </button>
      <BotAvatar :name="bot?.name || botId" :avatar="bot?.avatar" :size="36" />
      <div class="min-w-0 flex-1">
        <div class="flex items-center gap-2">
          <h1 class="text-sm font-semibold truncate">{{ bot?.name || botId || 'Worker' }}</h1>
          <span v-if="bot?.builtin" class="wb-badge">预置</span>
          <span
            v-if="newest && ['running', 'assigned'].includes(newest.status)"
            class="wb-badge wb-badge-primary"
          >执行中</span>
        </div>
        <div class="text-xs text-ink-3 truncate">{{ bot?.duties || '（没有填写职责）' }}</div>
      </div>
      <div v-if="tickets.length" class="text-[11px] text-ink-3 shrink-0 tabular-nums">
        {{ tickets.length }}{{ hasMore ? '+' : '' }} 次任务
      </div>
    </header>

    <div v-if="error" class="p-6">
      <el-alert type="error" :title="error" :closable="false" />
    </div>

    <div v-else-if="!botId" class="p-6 text-ink-2 text-sm">
      从「花名册」选一个 Worker。
    </div>

    <template v-else>
      <!-- ===== 任务流水：往上滑加载更早 ===== -->
      <!-- flex-col-reverse 让内容少时贴底（像聊天）、内容多时正常滚动；
           但 scrollTop 语义会反（0 = 最底）。所以不用 reverse，改用
           mt-auto 把内容往下推——滚动行为保持直观。 -->
      <div ref="scrollRef" class="flex-1 min-h-0 overflow-y-auto px-6 py-4" @scroll.passive="onScroll">
        <div class="max-w-[860px] mx-auto flex flex-col min-h-full justify-end gap-4">
          <!-- 加载更早 -->
          <div class="text-center">
            <button
              v-if="hasMore"
              type="button"
              class="text-xs text-ink-3 hover:text-ink-2 px-3 py-1"
              :disabled="loadingMore"
              @click="onScroll"
            >
              {{ loadingMore ? '正在加载…' : '往上滑看更早的任务 ↑' }}
            </button>
            <div v-else-if="tickets.length" class="text-[11px] text-ink-3">— 这是最早的记录 —</div>
          </div>

          <div v-if="loading" class="text-center text-xs text-ink-3 py-10">加载中…</div>

          <div v-else-if="!tickets.length" class="wb-empty py-10">
            这个 Worker 还没接过活。去「路由」页说一句需求，它会自己找人办。
          </div>

          <!-- 一轮 = 一张工单 -->
          <article v-for="t in tickets" :key="t.id" class="wb-turn">
            <!-- 用户这一侧：需求 -->
            <div class="flex items-start gap-2.5 justify-end">
              <div class="wb-bubble wb-bubble-me max-w-[75%]">
                <div class="whitespace-pre-wrap break-words">{{ t.goal || t.title }}</div>
                <div class="text-[11px] opacity-70 mt-1 tabular-nums">{{ whenLabel(t.created_at) }}</div>
              </div>
              <div class="wb-avatar-me shrink-0">我</div>
            </div>

            <!-- Worker 这一侧：结果 -->
            <div class="flex items-start gap-2.5 mt-3">
              <BotAvatar :name="bot?.name || botId" :avatar="bot?.avatar" :size="28" class="shrink-0 mt-0.5" />
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-2 flex-wrap">
                  <span class="text-xs text-ink-2">{{ bot?.name || botId }}</span>
                  <span class="inline-flex items-center gap-1 text-[11px] text-ink-3">
                    <span class="w-1.5 h-1.5 rounded-full" :class="statusClass(t.status)" />
                    {{ ticketStatusMeta(t.status).label }}
                  </span>
                  <span v-if="t.project_key" class="text-[11px] text-ink-3 font-mono" :title="t.project_key">
                    {{ shortDir(t.project_key) }}
                  </span>
                  <span v-if="t.spent_tokens" class="text-[11px] text-ink-3 tabular-nums ml-auto">
                    {{ t.spent_tokens }} tok
                  </span>
                </div>

                <!-- 结论：三行以内，说人话 -->
                <div class="wb-panel p-3 mt-1.5 text-sm leading-relaxed">
                  <div
                    v-if="t.last_error && ['failed', 'blocked', 'cancelled', 'stopped'].includes(t.status)"
                    class="text-danger whitespace-pre-wrap break-words"
                  >
                    {{ t.last_error }}
                  </div>
                  <div v-else class="text-ink-2 line-clamp-3">
                    {{ t.acceptance || '（还在跑，没有结论）' }}
                  </div>
                </div>

                <div class="flex items-center gap-3 mt-1.5">
                  <button type="button" class="text-[11px] text-primary hover:underline" @click="toggleExpand(t.id)">
                    {{ expanded === t.id ? '收起' : '看完整报告与过程 ›' }}
                  </button>
                  <button
                    type="button"
                    class="text-[11px] text-ink-3 hover:text-ink-2"
                    @click="router.push(`/workers/detail?bot=${encodeURIComponent(t.bot_id || botId)}&ticket=${encodeURIComponent(t.id)}`)"
                  >
                    在详情页打开
                  </button>
                </div>

                <!-- 摊开：完整报告 + 状态时间线 + 留言 -->
                <div v-if="expanded === t.id" class="mt-2">
                  <TicketDetail :ticket-id="t.id" :bots="bots" @changed="() => load(true)" />
                </div>
              </div>
            </div>
          </article>

          <div v-if="oldest && tickets.length" class="h-1" />
        </div>
      </div>

      <!-- ===== 底部输入：跟这个 Worker 说话 ===== -->
      <div class="shrink-0 border-t border-line bg-sunken">
        <div class="max-w-[860px] mx-auto px-6 py-3">
          <div class="flex items-end gap-2">
            <textarea
              v-model="draft"
              rows="2"
              :placeholder="newest ? '跟它说点什么…（回车发送，Shift+回车换行）' : '这个 Worker 还没接过活'"
              :disabled="sending || !newest"
              class="flex-1 resize-none rounded-btn border border-line bg-card px-3 py-2 text-sm text-ink placeholder:text-ink-3 focus:outline-none focus:border-primary/60"
              @keydown.enter.exact.prevent="send"
            />
            <el-button type="primary" :loading="sending" :disabled="!draft.trim() || !newest" @click="send">
              发送
            </el-button>
          </div>
          <div class="text-[11px] text-ink-3 mt-1.5">
            消息投给这个 Worker 当前任务的执行者：还在跑就下一轮看到；已结束就带着这句话重跑一次。
          </div>
        </div>
      </div>
    </template>
  </div>
</template>
