<script setup lang="ts">
// 工单列表页（批次 C1/C2）：跨群查看所有工单。
//
// 工单是 Bot 模式唯一的执行单元：状态机与账本都在后端，这一页只读——
// 用户的操作（接受/驳回/取消）走群会话的 Gate 控制命令（B5），不在这里改状态。
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { listTickets, type TicketRow } from '@/api/tickets'
import { listGroups, type BotGroup } from '@/api/groups'
import { listBots, type BotSpec } from '@/api/bots'
import { ticketStatusMeta, needsHuman, formatTokens } from '@/utils/ticket'
import TicketDrawer from '@/components/TicketDrawer.vue'
import { useRouter } from 'vue-router'

const router = useRouter()
const tickets = ref<TicketRow[]>([])
const groups = ref<BotGroup[]>([])
const bots = ref<BotSpec[]>([])
const loading = ref(false)
const drawerVisible = ref(false)
const activeTicketId = ref('')

const filter = reactive({
  group: '',
  bot: '',
  status: '',
})

const statusOptions = [
  { value: '', label: '全部状态' },
  { value: 'pending_acceptance', label: '待验收' },
  { value: 'running,assigned', label: '在跑' },
  { value: 'ready,open', label: '待派' },
  { value: 'done', label: '已完成' },
  { value: 'failed', label: '失败' },
  { value: 'cancelled', label: '已取消' },
]

const botMap = computed(() => {
  const m = new Map<string, string>()
  for (const b of bots.value) m.set(b.id, b.name)
  return m
})
const groupMap = computed(() => {
  const m = new Map<string, string>()
  for (const g of groups.value) m.set(g.id, g.name)
  return m
})

function botName(id: string): string {
  return botMap.value.get(id) || id || '未指派'
}
function groupName(id: string): string {
  return groupMap.value.get(id) || '（非群工单）'
}

async function load() {
  loading.value = true
  try {
    const res = await listTickets({
      group: filter.group || undefined,
      bot: filter.bot || undefined,
      status: filter.status || undefined,
      limit: 200,
    })
    tickets.value = res.tickets || []
  } catch (e) {
    ElMessage.error('工单加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

async function loadOptions() {
  try {
    const [gs, bs] = await Promise.all([listGroups(), listBots()])
    groups.value = gs.groups || []
    bots.value = bs.bots || []
  } catch {
    // 选项加载失败不影响工单列表本身。
  }
}

function openTicket(t: TicketRow) {
  activeTicketId.value = t.id
  drawerVisible.value = true
}

const humanCount = computed(() => tickets.value.filter((t) => needsHuman(t.status)).length)

onMounted(() => {
  loadOptions()
  load()
})
</script>

<template>
  <div class="p-6 h-full overflow-y-auto text-ink">
    <div class="flex items-center justify-between mb-4 gap-3 flex-wrap">
      <div>
        <h2 class="text-lg font-bold text-ink">工单</h2>
        <p class="text-xs text-ink-2 mt-1">
          工单是 Bot 模式唯一的执行单元：从开到验收的每一步都落在账本里。当前待人工处理 {{ humanCount }} 张。
        </p>
      </div>
      <div class="flex items-center gap-2">
        <el-select v-model="filter.group" clearable size="small" class="!w-[180px]" placeholder="全部群" @change="load">
          <el-option v-for="g in groups" :key="g.id" :value="g.id" :label="g.name" />
        </el-select>
        <el-select v-model="filter.bot" clearable size="small" class="!w-[160px]" placeholder="全部 Bot" @change="load">
          <el-option v-for="b in bots" :key="b.id" :value="b.id" :label="b.name" />
        </el-select>
        <el-select v-model="filter.status" size="small" class="!w-[140px]" placeholder="全部状态" @change="load">
          <el-option v-for="o in statusOptions" :key="o.value" :value="o.value" :label="o.label" />
        </el-select>
        <el-button size="small" plain class="!bg-transparent !border-line !text-ink" :loading="loading" @click="load">
          <el-icon class="mr-1"><Refresh /></el-icon> 刷新
        </el-button>
      </div>
    </div>

    <el-table :data="tickets" v-loading="loading" size="small" class="!bg-card !border-line"
              @row-click="openTicket" :row-style="{ cursor: 'pointer' }">
      <template #empty>
        <div class="text-center text-sm text-ink-2 py-8">
          还没有工单。去群页和总管说一句要做什么，它会开单。
          <div class="mt-3">
            <el-button size="small" @click="router.push('/groups')">去群列表</el-button>
          </div>
        </div>
      </template>
      <el-table-column label="状态" width="92">
        <template #default="{ row }">
          <el-tag size="small" :type="ticketStatusMeta(row.status).type" effect="plain">
            {{ ticketStatusMeta(row.status).label }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column prop="title" label="标题" min-width="220">
        <template #default="{ row }">
          <div class="font-bold text-xs truncate">{{ row.title }}</div>
          <div class="text-[11px] text-ink-2 truncate">{{ row.acceptance || row.goal }}</div>
        </template>
      </el-table-column>
      <el-table-column label="群" width="140">
        <template #default="{ row }">
          <span class="text-xs truncate" :title="row.group_id">{{ groupName(row.group_id) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="执行 Bot" width="120">
        <template #default="{ row }">
          <span class="text-xs">{{ botName(row.bot_id) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="尝试" width="64">
        <template #default="{ row }">
          <span class="text-xs">{{ row.attempt_no }}</span>
        </template>
      </el-table-column>
      <el-table-column label="花费" width="84">
        <template #default="{ row }">
          <span class="text-xs">{{ formatTokens(row.spent_tokens) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="创建时间" width="160">
        <template #default="{ row }">
          <span class="text-[11px] text-ink-2">{{ new Date(row.created_at).toLocaleString() }}</span>
        </template>
      </el-table-column>
    </el-table>

    <TicketDrawer v-model:visible="drawerVisible" :ticket-id="activeTicketId" />
  </div>
</template>
