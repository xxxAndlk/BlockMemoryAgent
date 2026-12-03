<script setup lang="ts">
// 群页（批次 C2）：群是本群所有工单与人力的边界。
//
// 页面分区：
//   1. 群信息（工作目录 / 项目键 / 说明 / 总管）
//   2. 成员（拉人 / 踢人 / 换总管）
//   3. 和总管说话（没有群会话就带 kind+group_id 建，有就续发）
//   4. 工单卡（本群工单，按状态筛选；点开抽屉看契约/结果/事件流）
//
// 群会话复用现有会话页（/session?id=）：群页不重复实现聊天渲染。
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  getGroup,
  listGroupMembers,
  addGroupMember,
  removeGroupMember,
  setGroupRouter,
  archiveGroup,
  type BotGroup,
  type BotGroupMember,
} from '@/api/groups'
import { listBots, type BotSpec } from '@/api/bots'
import { listTickets, type TicketRow } from '@/api/tickets'
import { listSessions, createSession, sendMessage } from '@/api/session'
import { ticketStatusMeta, needsHuman, formatTokens } from '@/utils/ticket'
import TicketDrawer from '@/components/TicketDrawer.vue'

const route = useRoute()
const router = useRouter()
const groupId = computed(() => String(route.params.id || ''))

const group = ref<BotGroup | null>(null)
const members = ref<BotGroupMember[]>([])
const bots = ref<BotSpec[]>([])
const tickets = ref<TicketRow[]>([])
const sessions = ref<{ id: string; status: string }[]>([])
const loading = ref(false)
const ticketLoading = ref(false)

const addBotId = ref('')
const routerBotId = ref('')
const message = ref('')
const sending = ref(false)

const drawerVisible = ref(false)
const activeTicketId = ref('')

const statusFilter = ref<'all' | 'human' | 'active' | 'closed'>('all')

const botMap = computed(() => {
  const m = new Map<string, BotSpec>()
  for (const b of bots.value) m.set(b.id, b)
  return m
})

const memberBots = computed(() => members.value.map((m) => botMap.value.get(m.bot_id)).filter(Boolean) as BotSpec[])
const nonMemberBots = computed(() => bots.value.filter((b) => b.enabled && !members.value.some((m) => m.bot_id === b.id)))
const routerName = computed(() => {
  const id = group.value?.router_bot_id || ''
  if (!id) return '未指定（默认 bot_router）'
  return botMap.value.get(id)?.name || id
})

const groupSession = computed(() =>
  sessions.value.find((s) => s.status === 'running') || sessions.value[0] || null,
)

const filteredTickets = computed(() => {
  const arr = tickets.value
  if (statusFilter.value === 'human') return arr.filter((t) => needsHuman(t.status))
  if (statusFilter.value === 'active') {
    return arr.filter((t) => ['open', 'ready', 'assigned', 'running'].includes(t.status))
  }
  if (statusFilter.value === 'closed') {
    return arr.filter((t) => ['done', 'failed', 'cancelled'].includes(t.status))
  }
  return arr
})

const humanCount = computed(() => tickets.value.filter((t) => needsHuman(t.status)).length)
const activeCount = computed(() => tickets.value.filter((t) => ['open', 'ready', 'assigned', 'running'].includes(t.status)).length)

function botName(id: string): string {
  return botMap.value.get(id)?.name || id || '未指派'
}

async function loadGroup() {
  loading.value = true
  try {
    const res = await getGroup(groupId.value)
    group.value = res.group
    routerBotId.value = res.group.router_bot_id || ''
  } catch (e) {
    ElMessage.error('群信息加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

async function loadMembers() {
  if (!groupId.value) return
  try {
    const res = await listGroupMembers(groupId.value)
    members.value = res.members || []
  } catch (e) {
    ElMessage.error('成员加载失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function loadBots() {
  try {
    const res = await listBots()
    bots.value = res.bots || []
  } catch {
    bots.value = []
  }
}

async function loadTickets() {
  if (!groupId.value) return
  ticketLoading.value = true
  try {
    const res = await listTickets({ group: groupId.value, limit: 200 })
    tickets.value = res.tickets || []
  } catch (e) {
    ElMessage.error('工单加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    ticketLoading.value = false
  }
}

async function loadSessions() {
  try {
    const all = await listSessions(1000)
    sessions.value = all.filter((s) => s.kind === 'superagent_home' && s.group_id === groupId.value)
  } catch {
    sessions.value = []
  }
}

async function addMember() {
  const id = addBotId.value
  if (!id) return
  try {
    const res = await addGroupMember(groupId.value, id)
    members.value = res.members || []
    addBotId.value = ''
    ElMessage.success('已拉入')
  } catch (e) {
    ElMessage.error('拉人失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function kick(bot: BotSpec) {
  try {
    await removeGroupMember(groupId.value, bot.id)
    ElMessage.success(`已把「${bot.name}」移出群（它已认领的工单会继续跑完）`)
    await loadMembers()
  } catch (e) {
    ElMessage.error('移出失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function changeRouter() {
  if (!routerBotId.value) {
    ElMessage.warning('先选择一个群总管')
    return
  }
  try {
    await setGroupRouter(groupId.value, routerBotId.value)
    ElMessage.success('群总管已指定')
    await loadGroup()
  } catch (e) {
    ElMessage.error('指定失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function speak() {
  const text = message.value.trim()
  if (!text) return
  sending.value = true
  try {
    const cur = groupSession.value
    if (cur) {
      await sendMessage(cur.id, text)
      message.value = ''
      router.push({ path: '/session', query: { id: cur.id } })
      return
    }
    const s = await createSession(
      text,
      undefined,
      group.value?.work_dir || undefined,
      'daily',
      undefined,
      undefined,
      undefined,
      null,
      undefined,
      undefined,
      'superagent_home',
      groupId.value,
    )
    message.value = ''
    router.push({ path: '/session', query: { id: s.id } })
  } catch (e) {
    ElMessage.error('发送失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    sending.value = false
  }
}

function openTicket(t: TicketRow) {
  activeTicketId.value = t.id
  drawerVisible.value = true
}

async function archive() {
  try {
    await ElMessageBox.confirm(
      `归档群「${group.value?.name || ''}」？归档只影响以后：已有工单与会话记录都保留。`,
      '归档群',
      { type: 'warning', confirmButtonText: '归档', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  try {
    await archiveGroup(groupId.value)
    ElMessage.success('已归档')
    router.push('/groups')
  } catch (e) {
    ElMessage.error('归档失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

// 切群时全部重载（页面可能被 /groups/:id 复用）。
watch(groupId, () => {
  if (!groupId.value) return
  loadGroup()
  loadMembers()
  loadTickets()
  loadSessions()
})

onMounted(() => {
  loadGroup()
  loadMembers()
  loadBots()
  loadTickets()
  loadSessions()
})
</script>

<template>
  <div class="p-6 h-full overflow-y-auto text-ink">
    <div class="flex items-center gap-3 mb-4 flex-wrap">
      <el-button text @click="router.push('/groups')">
        <el-icon class="mr-1"><ArrowLeft /></el-icon> 群列表
      </el-button>
      <div class="min-w-0 flex-1">
        <div class="flex items-center gap-2 flex-wrap">
          <h2 class="text-lg font-bold text-ink truncate">{{ group?.name || '群' }}</h2>
          <el-tag v-if="group?.archived" size="small" effect="plain" type="info">已归档</el-tag>
        </div>
        <p class="text-[11px] text-ink-2 font-mono break-all mt-0.5">{{ group?.work_dir || '未指定工作目录' }}</p>
      </div>
      <el-button v-if="group" plain type="danger" class="!bg-transparent" @click="archive">归档群</el-button>
      <el-button plain class="!bg-transparent !border-line !text-ink" :loading="loading" @click="loadGroup">
        <el-icon class="mr-1"><Refresh /></el-icon> 刷新
      </el-button>
    </div>

    <div class="grid gap-4 lg:grid-cols-3 mb-4">
      <el-card class="!border-line !bg-card lg:col-span-2" shadow="never">
        <div class="flex items-start justify-between gap-3 flex-wrap">
          <div class="min-w-0">
            <p class="text-xs text-ink-2">{{ group?.description || '暂无说明' }}</p>
            <p class="text-[11px] text-ink-2 mt-2">项目键：<span class="font-mono">{{ group?.project_key || '-' }}</span></p>
            <p class="text-[11px] text-ink-2 mt-0.5">群 ID：<span class="font-mono">{{ groupId }}</span></p>
          </div>
          <div class="text-[11px] text-ink-2">
            创建：{{ group ? new Date(group.created_at).toLocaleString() : '-' }}
          </div>
        </div>

        <!-- 和总管说话 -->
        <div class="mt-4">
          <label class="text-xs text-ink-2">对群总管说</label>
          <div class="flex gap-2 mt-1 items-end">
            <el-input
              v-model="message"
              type="textarea"
              :rows="2"
              resize="none"
              placeholder="例：把首页的加载状态补上，前端小张做，做完我要看效果图"
              @keydown.enter.exact.prevent="speak"
            />
            <el-button type="primary" :loading="sending" @click="speak">发送</el-button>
          </div>
          <p class="text-[11px] text-ink-2 mt-1">
            <template v-if="groupSession">
              本群已有群会话（{{ groupSession.id }}）；发送后跳到会话页继续看过程。
            </template>
            <template v-else>
              发送会以本群为边界新建总管会话（kind=superagent_home），工作目录默认取群目录。
            </template>
          </p>
        </div>
      </el-card>

      <!-- 成员 -->
      <el-card class="!border-line !bg-card" shadow="never">
        <div class="flex items-center justify-between mb-2">
          <h3 class="text-sm font-bold">群成员（{{ memberBots.length }}）</h3>
          <span class="text-[11px] text-ink-2">总管：{{ routerName }}</span>
        </div>

        <div v-if="!memberBots.length" class="text-xs text-ink-2 py-2">群里还没有 Bot，先拉人。</div>
        <div class="space-y-1.5">
          <div v-for="b in memberBots" :key="b.id" class="flex items-center gap-2 rounded border border-line bg-page px-2 py-1.5">
            <span class="text-xs font-bold truncate">{{ b.name }}</span>
            <el-tag v-if="group?.router_bot_id === b.id" size="small" effect="plain">总管</el-tag>
            <span class="text-[11px] text-ink-2 truncate flex-1">{{ b.description }}</span>
            <el-button text size="small" type="danger" @click="kick(b)">移出</el-button>
          </div>
        </div>

        <div class="mt-3 flex gap-2">
          <el-select v-model="addBotId" size="small" filterable class="flex-1" placeholder="选择要拉入的 Bot">
            <el-option v-for="b in nonMemberBots" :key="b.id" :value="b.id" :label="b.name" />
          </el-select>
          <el-button size="small" :disabled="!addBotId" @click="addMember">拉入</el-button>
        </div>

        <div class="mt-3 pt-2 border-t border-line flex gap-2">
          <el-select v-model="routerBotId" size="small" filterable class="flex-1" placeholder="指定群总管">
            <el-option v-for="b in memberBots" :key="b.id" :value="b.id" :label="b.name" />
          </el-select>
          <el-button size="small" :disabled="!routerBotId" @click="changeRouter">指定</el-button>
        </div>

        <p class="text-[11px] text-ink-2 mt-2">
          移出成员不影响它已认领的工单；总管只能在本群成员里挑人派工。
        </p>
      </el-card>
    </div>

    <!-- 工单 -->
    <el-card class="!border-line !bg-card" shadow="never">
      <div class="flex items-center justify-between mb-3 gap-2 flex-wrap">
        <div class="flex items-center gap-2">
          <h3 class="text-sm font-bold">群工单</h3>
          <el-radio-group v-model="statusFilter" size="small">
            <el-radio-button value="all">全部（{{ tickets.length }}）</el-radio-button>
            <el-radio-button value="human">待处理（{{ humanCount }}）</el-radio-button>
            <el-radio-button value="active">在跑（{{ activeCount }}）</el-radio-button>
            <el-radio-button value="closed">已结束</el-radio-button>
          </el-radio-group>
        </div>
        <el-button size="small" plain class="!bg-transparent !border-line !text-ink" :loading="ticketLoading" @click="loadTickets">
          刷新
        </el-button>
      </div>

      <div v-if="!filteredTickets.length && !ticketLoading" class="text-center text-xs text-ink-2 py-8">
        还没有工单。和总管说一句要做什么，它会开单并派给群成员。
      </div>

      <div class="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
        <div
          v-for="t in filteredTickets"
          :key="t.id"
          class="rounded border border-line bg-page px-3 py-2.5 cursor-pointer hover:border-[var(--bma-primary)] transition-colors"
          @click="openTicket(t)"
        >
          <div class="flex items-center gap-2 flex-wrap">
            <el-tag size="small" :type="ticketStatusMeta(t.status).type" effect="plain">
              {{ ticketStatusMeta(t.status).label }}
            </el-tag>
            <span class="text-[11px] text-ink-2 truncate">{{ botName(t.bot_id) }}</span>
            <span class="text-[11px] text-ink-2 ml-auto shrink-0">{{ new Date(t.created_at).toLocaleString() }}</span>
          </div>
          <p class="text-xs font-bold mt-1.5 line-clamp-2">{{ t.title }}</p>
          <p class="text-[11px] text-ink-2 mt-1 line-clamp-2">{{ t.acceptance || t.goal }}</p>
          <div class="mt-2 flex items-center gap-3 text-[11px] text-ink-2">
            <span>第 {{ t.attempt_no }} 次</span>
            <span>{{ formatTokens(t.spent_tokens) }} tokens</span>
            <span v-if="t.waiting_on" class="ml-auto">等 {{ t.waiting_on }}</span>
          </div>
        </div>
      </div>
    </el-card>

    <TicketDrawer v-model:visible="drawerVisible" :ticket-id="activeTicketId" />
  </div>
</template>

<style scoped>
.line-clamp-2 {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
</style>
