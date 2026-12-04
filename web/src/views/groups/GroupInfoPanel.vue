<script setup lang="ts">
// GroupInfoPanel.vue 群信息侧栏（微信群右上角「···」展开的那块）：
// 群说明 / 目录 / 本群工单 / 成员九宫格（拉人、踢人）/ 换总管 / 归档。
import { computed, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  addGroupMember, removeGroupMember, setGroupRouter, archiveGroup, updateGroup, autoNameGroup,
  type BotGroup,
} from '@/api/groups'
import type { BotSpec } from '@/api/bots'
import type { TicketRow } from '@/api/tickets'
import { needsHuman, isTerminalTicket, ticketStatusMeta } from '@/utils/ticket'
import BotAvatar from '@/components/BotAvatar.vue'

const props = defineProps<{
  group: BotGroup
  /** 已解析成 Bot 的群成员（父级用 /members 接口对过名册） */
  members: BotSpec[]
  bots: BotSpec[]
  tickets: TicketRow[]
}>()
const emit = defineEmits<{ changed: []; 'open-ticket': [id: string]; 'manage-bot': [bot: BotSpec] }>()

const memberBots = computed(() => props.members)
const nonMembers = computed(() => props.bots.filter((b) => b.enabled && !props.members.some((m) => m.id === b.id)))

const adding = ref(false)
const addId = ref('')
const routerId = ref(props.group.router_bot_id || '')
const tab = ref<'members' | 'tickets'>('members')

const humanCount = computed(() => props.tickets.filter((t) => needsHuman(t.status)).length)
const runningCount = computed(() => props.tickets.filter((t) => ['assigned', 'running', 'discussing', 'awaiting_router'].includes(t.status)).length)
const ticketFilter = ref<'all' | 'human' | 'running' | 'closed'>('all')
const shownTickets = computed(() => {
  const arr = [...props.tickets].sort((a, b) => (a.created_at < b.created_at ? 1 : -1))
  if (ticketFilter.value === 'human') return arr.filter((t) => needsHuman(t.status))
  if (ticketFilter.value === 'running') return arr.filter((t) => ['assigned', 'running', 'discussing', 'awaiting_router'].includes(t.status))
  if (ticketFilter.value === 'closed') return arr.filter((t) => isTerminalTicket(t.status) || t.status === 'done')
  return arr
})

async function addMember() {
  if (!addId.value) return
  adding.value = true
  try {
    await addGroupMember(props.group.id, addId.value)
    addId.value = ''
    ElMessage.success('已拉入群')
    emit('changed')
  } catch (e) {
    ElMessage.error('拉人失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    adding.value = false
  }
}

// 让模型读懂群里的需求重新取名（「××工作群」）。种子交给后端：它回落到本群最近的会话 goal。
const naming = ref(false)
async function autoName() {
  naming.value = true
  try {
    const res = await autoNameGroup(props.group.id)
    if (res?.name) {
      ElMessage.success('群名已更新：' + res.name)
      emit('changed')
    }
  } catch (e) {
    ElMessage.error('取名失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    naming.value = false
  }
}

// 手动改名：自动命名只发生在群里第一条消息，之后用户说了算。
async function rename() {
  try {
    const { value } = await ElMessageBox.prompt('群名（用户靠它认这个群在做什么）', '改群名', {
      inputValue: props.group.name,
      inputPattern: /^.{1,40}$/,
      inputErrorMessage: '1-40 个字',
      confirmButtonText: '保存',
    })
    const name = (value || '').trim()
    if (!name || name === props.group.name) return
    await updateGroup(props.group.id, { name })
    emit('changed')
  } catch (e) {
    if (e !== 'cancel' && e !== 'close') ElMessage.error('改名失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function kick(b: BotSpec) {
  try {
    await ElMessageBox.confirm(`把「${b.name}」移出群？它已认领的工单会继续跑完。`, '移出群', {
      type: 'warning', confirmButtonText: '移出', cancelButtonText: '取消',
    })
  } catch { return }
  try {
    await removeGroupMember(props.group.id, b.id)
    ElMessage.success('已移出')
    emit('changed')
  } catch (e) {
    ElMessage.error('移出失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function changeRouter() {
  if (!routerId.value) return
  try {
    await setGroupRouter(props.group.id, routerId.value)
    ElMessage.success('群总管已更换')
    emit('changed')
  } catch (e) {
    ElMessage.error('指定失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function archive() {
  try {
    await ElMessageBox.confirm(`归档群「${props.group.name}」？归档只影响以后：已有工单与会话记录都保留。`, '归档群', {
      type: 'warning', confirmButtonText: '归档', cancelButtonText: '取消',
    })
  } catch { return }
  try {
    await archiveGroup(props.group.id)
    ElMessage.success('已归档')
    emit('changed')
  } catch (e) {
    ElMessage.error('归档失败：' + (e instanceof Error ? e.message : String(e)))
  }
}
</script>

<template>
  <div class="h-full flex flex-col text-ink">
    <div class="px-4 pt-4 pb-3 border-b border-line">
      <div class="flex items-center gap-1.5">
        <h3 class="text-sm font-bold truncate">{{ group.name }}</h3>
        <button type="button" class="text-[11px] text-ink-3 hover:text-primary shrink-0" title="改群名" @click="rename">改名</button>
        <button type="button" class="text-[11px] text-ink-3 hover:text-primary shrink-0 disabled:opacity-50" title="让模型按群里的需求重新取名" :disabled="naming" @click="autoName">{{ naming ? '取名中…' : '重新取名' }}</button>
      </div>
      <p class="text-xs text-ink-2 mt-1 leading-relaxed">{{ group.description || '暂无群说明' }}</p>
      <div class="mt-2 text-[11px] text-ink-3 font-mono break-all" :title="group.work_dir">{{ group.work_dir || '未指定目录' }}</div>
    </div>

    <div class="px-4 pt-3 flex items-center gap-1 text-xs">
      <button type="button" class="tab" :class="{ 'tab-on': tab === 'members' }" @click="tab = 'members'">成员 {{ memberBots.length }}</button>
      <button type="button" class="tab" :class="{ 'tab-on': tab === 'tickets' }" @click="tab = 'tickets'">
        工单 {{ tickets.length }}<span v-if="humanCount" class="ml-1 badge">{{ humanCount }}</span>
      </button>
    </div>

    <!-- 成员 -->
    <div v-if="tab === 'members'" class="flex-1 overflow-y-auto px-4 py-3">
      <div class="grid grid-cols-4 gap-y-3 gap-x-1">
        <div v-for="b in memberBots" :key="b.id" class="flex flex-col items-center gap-1 group/member">
          <div class="relative">
            <BotAvatar :name="b.name" :avatar="b.avatar" :size="44" />
            <button
              type="button"
              class="kick"
              title="移出群"
              @click="kick(b)"
            >−</button>
          </div>
          <div class="text-[11px] text-ink truncate w-full text-center" :title="b.name">{{ b.name }}</div>
          <div v-if="group.router_bot_id === b.id" class="text-[10px] text-primary -mt-1">总管</div>
        </div>
        <div class="flex flex-col items-center gap-1">
          <el-popover placement="bottom" width="240" trigger="click">
            <template #reference>
              <button type="button" class="add-tile" title="拉 Bot 进群"><el-icon><Plus /></el-icon></button>
            </template>
            <div class="text-xs text-ink-2 mb-2">拉 Bot 进群</div>
            <el-select v-model="addId" size="small" filterable class="!w-full" placeholder="选择 Bot">
              <el-option v-for="b in nonMembers" :key="b.id" :value="b.id" :label="b.name" />
            </el-select>
            <el-button size="small" type="primary" class="mt-2 w-full" :disabled="!addId" :loading="adding" @click="addMember">拉入</el-button>
          </el-popover>
          <div class="text-[11px] text-ink-3">添加</div>
        </div>
      </div>

      <div class="mt-4">
        <div class="text-xs text-ink-2 mb-1.5">群总管</div>
        <el-select v-model="routerId" size="small" filterable class="!w-full" placeholder="默认使用系统总管" clearable>
          <el-option v-for="b in memberBots" :key="b.id" :value="b.id" :label="b.name" />
        </el-select>
        <div class="flex items-center justify-between mt-1.5">
          <span class="text-[11px] text-ink-3">接你的话、开单、派工的人</span>
          <el-button v-if="routerId !== (group.router_bot_id || '')" size="small" text type="primary" @click="changeRouter">保存</el-button>
        </div>
      </div>

      <div class="mt-4">
        <div class="text-xs text-ink-2 mb-1.5">成员简介</div>
        <div class="space-y-1.5">
          <div v-for="b in memberBots" :key="'d-' + b.id" class="flex items-start gap-2 text-xs cursor-pointer rounded px-1 py-0.5 hover:bg-page" @click="emit('manage-bot', b)">
            <BotAvatar :name="b.name" :avatar="b.avatar" :size="18" class="mt-0.5" />
            <div class="min-w-0">
              <span class="font-medium">{{ b.name }}</span>
              <span class="text-ink-3"> · {{ b.description || '（无介绍）' }}</span>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 工单 -->
    <div v-else class="flex-1 overflow-y-auto px-4 py-3">
      <div class="flex items-center gap-1 text-[11px] mb-2 flex-wrap">
        <button v-for="f in (['all', 'human', 'running', 'closed'] as const)" :key="f" type="button" class="chip" :class="{ 'chip-on': ticketFilter === f }" @click="ticketFilter = f">
          {{ f === 'all' ? `全部 ${tickets.length}` : f === 'human' ? `待处理 ${humanCount}` : f === 'running' ? `在跑 ${runningCount}` : '已结束' }}
        </button>
      </div>
      <div v-if="!shownTickets.length" class="text-xs text-ink-3 py-6 text-center">还没有工单</div>
      <button
        v-for="t in shownTickets"
        :key="t.id"
        type="button"
        class="w-full text-left rounded-lg border border-line bg-page px-3 py-2 mb-2 hover:border-primary transition-colors"
        @click="emit('open-ticket', t.id)"
      >
        <div class="flex items-center gap-2">
          <el-tag size="small" round effect="light" :type="ticketStatusMeta(t.status).type">{{ ticketStatusMeta(t.status).label }}</el-tag>
          <span class="text-[11px] text-ink-3 ml-auto">{{ new Date(t.created_at).toLocaleDateString() }}</span>
        </div>
        <div class="text-xs font-medium mt-1 truncate">{{ t.title }}</div>
      </button>
    </div>

    <div class="px-4 py-3 border-t border-line flex items-center justify-between">
      <el-button text size="small" type="danger" @click="archive">归档群</el-button>
    </div>
  </div>
</template>

<style scoped>
.tab { padding: 4px 8px; border-radius: 6px; color: var(--bma-text-2); }
.tab-on { background: var(--bma-primary-soft); color: var(--bma-primary); font-weight: 500; }
.badge { display: inline-block; min-width: 16px; padding: 0 4px; border-radius: 8px; background: var(--bma-warning); color: #fff; font-size: 10px; line-height: 16px; text-align: center; }
.kick {
  position: absolute; top: -4px; right: -4px; width: 18px; height: 18px; border-radius: 50%;
  background: var(--bma-danger); color: #fff; font-size: 13px; line-height: 16px; text-align: center;
  border: 2px solid var(--bma-card); opacity: 0; transition: opacity .15s; cursor: pointer;
}
.group\/member:hover .kick { opacity: 1; }
.add-tile {
  width: 44px; height: 44px; border-radius: 10px; border: 1px dashed var(--bma-text-3);
  color: var(--bma-text-3); display: inline-flex; align-items: center; justify-content: center; cursor: pointer;
}
.add-tile:hover { border-color: var(--bma-primary); color: var(--bma-primary); }
.chip { padding: 2px 8px; border-radius: 999px; color: var(--bma-text-2); }
.chip-on { background: var(--bma-primary-soft); color: var(--bma-primary); }
</style>
