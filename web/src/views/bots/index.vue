<script setup lang="ts">
// 花名册页（通讯录式）：左列联系人（搜索 / 新建 / 分组：我的 Bot、预置 Bot），右侧联系人名片。
// 点「编辑」弹出 BotEditorDialog；预置 Bot 可「复制为新建」。
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { listBots, archiveBot, reloadBots, type BotSpec } from '@/api/bots'
import { listModels, type ModelEntryView } from '@/api/models'
import type { BotGroup } from '@/api/groups'
import { listGroups } from '@/api/groups'
import BotAvatar from '@/components/BotAvatar.vue'
import BotEditorDialog from '@/components/BotEditorDialog.vue'

const router = useRouter()
const bots = ref<BotSpec[]>([])
const models = ref<ModelEntryView[]>([])
const groups = ref<BotGroup[]>([])
const loading = ref(false)
const keyword = ref('')
const selectedId = ref('')
const editorVisible = ref(false)
const editing = ref<BotSpec | null>(null)
const template = ref<BotSpec | null>(null)

const mine = computed(() => bots.value.filter((b) => !b.builtin))
const builtin = computed(() => bots.value.filter((b) => b.builtin))
const filtered = (arr: BotSpec[]) => {
  const k = keyword.value.trim()
  return k ? arr.filter((b) => b.name.includes(k) || (b.description || '').includes(k) || (b.duties || '').includes(k)) : arr
}
const current = computed(() => bots.value.find((b) => b.id === selectedId.value) || null)
const groupsOf = (bot: BotSpec) => groups.value.filter((g) => !g.archived && g.router_bot_id === bot.id)

async function load() {
  loading.value = true
  try { bots.value = (await listBots()).bots || [] } catch (e) {
    ElMessage.error('名册加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
  if (!selectedId.value && bots.value.length) selectedId.value = bots.value[0].id
  if (selectedId.value && !bots.value.some((b) => b.id === selectedId.value)) selectedId.value = bots.value[0]?.id || ''
}
async function loadModels() {
  try { models.value = (await listModels()).models || [] } catch { models.value = [] }
}
async function loadGroups() {
  try { groups.value = (await listGroups()).groups || [] } catch { groups.value = [] }
}

function openCreate() { editing.value = null; template.value = null; editorVisible.value = true }
function openEdit(b: BotSpec) { editing.value = b; template.value = null; editorVisible.value = true }
function copyOf(b: BotSpec) { editing.value = null; template.value = b; editorVisible.value = true }

async function remove(b: BotSpec) {
  try {
    await ElMessageBox.confirm(`归档 Bot「${b.name}」？归档后不再出现在名册里，历史工单的归属不变。`, '归档 Bot', {
      type: 'warning', confirmButtonText: '归档', cancelButtonText: '取消',
    })
  } catch { return }
  try {
    await archiveBot(b.id)
    ElMessage.success('已归档')
    selectedId.value = ''
    await load()
  } catch (e) {
    ElMessage.error('归档失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function handleReload() {
  try {
    const res = await reloadBots()
    ElMessage.success(`名册已重载（${res.count} 个 Bot）`)
    await load()
  } catch (e) {
    ElMessage.error('重载失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

function modelLabel(b: BotSpec): string {
  if (!b.model_id) return '继承 domain 模型'
  const m = models.value.find((x) => x.id === b.model_id)
  return m ? `${m.name || m.model}（${m.provider}）` : b.model_id
}

async function onSaved() {
  await load()
  if (editing.value) selectedId.value = editing.value.id
  else if (bots.value.length && !bots.value.some((b) => b.id === selectedId.value)) selectedId.value = bots.value[bots.value.length - 1].id
}

onMounted(() => { load(); loadModels(); loadGroups() })
</script>

<template>
  <div class="h-full flex min-h-0 text-ink">
    <!-- 左列：联系人 -->
    <aside class="w-[300px] shrink-0 flex flex-col bg-card border-r border-line">
      <div class="px-4 pt-4 pb-2 flex items-center gap-2">
        <h2 class="text-base font-bold flex-1">花名册</h2>
        <el-button circle size="small" type="primary" title="新建 Bot" @click="openCreate"><el-icon><Plus /></el-icon></el-button>
      </div>
      <div class="px-3 pb-2">
        <el-input v-model="keyword" size="small" clearable placeholder="搜索 Bot" class="!w-full">
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
      </div>
      <div class="flex-1 overflow-y-auto min-h-0">
        <div v-if="filtered(mine).length" class="px-4 pt-2 pb-1 text-[11px] text-ink-3">我的 Bot（{{ filtered(mine).length }}）</div>
        <button v-for="b in filtered(mine)" :key="b.id" type="button" class="list-item" :class="{ 'list-item-on': b.id === selectedId }" @click="selectedId = b.id">
          <BotAvatar :name="b.name" :avatar="b.avatar" :size="40" />
          <div class="min-w-0 flex-1">
            <div class="text-sm truncate">{{ b.name }}</div>
            <div class="text-xs text-ink-2 truncate">{{ b.description || b.duties?.slice(0, 30) }}</div>
          </div>
        </button>
        <div v-if="filtered(builtin).length" class="px-4 pt-3 pb-1 text-[11px] text-ink-3">预置 Bot（{{ filtered(builtin).length }}）</div>
        <button v-for="b in filtered(builtin)" :key="b.id" type="button" class="list-item" :class="{ 'list-item-on': b.id === selectedId }" @click="selectedId = b.id">
          <BotAvatar :name="b.name" :avatar="b.avatar" :size="40" />
          <div class="min-w-0 flex-1">
            <div class="text-sm truncate">{{ b.name }}</div>
            <div class="text-xs text-ink-2 truncate">{{ b.description || b.duties?.slice(0, 30) }}</div>
          </div>
        </button>
        <div v-if="!filtered(mine).length && !filtered(builtin).length && !loading" class="px-4 py-10 text-center text-xs text-ink-3">
          没有匹配的 Bot
        </div>
      </div>
      <div class="px-4 py-2 border-t border-line flex items-center justify-between text-[11px] text-ink-3">
        <span>{{ bots.length }} 人</span>
        <el-button text size="small" class="!text-ink-3" @click="handleReload">重载名册</el-button>
      </div>
    </aside>

    <!-- 右侧：名片 -->
    <main class="flex-1 min-w-0 overflow-y-auto bg-page">
      <div v-if="!current" class="h-full flex items-center justify-center text-ink-3 text-sm">
        {{ bots.length ? '从左侧选一个 Bot' : '名册里还没有 Bot，点右上角「+」新建' }}
      </div>
      <div v-else class="max-w-2xl mx-auto px-8 py-8">
        <!-- 名片头 -->
        <div class="rounded-xl bg-card border border-line shadow-card p-6">
          <div class="flex items-start gap-5">
            <BotAvatar :name="current.name" :avatar="current.avatar" :size="72" />
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-2 flex-wrap">
                <h3 class="text-xl font-bold">{{ current.name }}</h3>
                <el-tag v-if="current.builtin" size="small" effect="plain" round>预置</el-tag>
                <el-tag v-if="current.enabled" size="small" effect="plain" round type="success">可派工</el-tag>
                <el-tag v-else size="small" effect="plain" round type="info">已停用</el-tag>
              </div>
              <p class="text-sm text-ink-2 mt-1">{{ current.description || '（没有一句话介绍）' }}</p>
              <p class="text-[11px] text-ink-3 font-mono mt-2">{{ current.id }}</p>
            </div>
            <div class="flex items-center gap-2 shrink-0">
              <el-button text size="small" class="!text-ink-2" @click="copyOf(current)">复制为新建</el-button>
              <el-button size="small" type="primary" plain class="!bg-transparent" @click="openEdit(current)">编辑</el-button>
              <el-dropdown v-if="!current.builtin" trigger="click">
                <el-button text size="small" class="!text-ink-3">···</el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item @click="remove(current)">归档</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </div>

          <div class="mt-5 grid grid-cols-2 gap-x-6 gap-y-2 text-xs">
            <div class="flex items-center gap-1.5"><span class="text-ink-3 w-14 shrink-0">模型</span><span class="truncate" :title="modelLabel(current)">{{ modelLabel(current) }}</span></div>
            <div class="flex items-center gap-1.5"><span class="text-ink-3 w-14 shrink-0">思考强度</span>{{ current.thinking || '跟随默认' }}</div>
            <div class="flex items-center gap-1.5"><span class="text-ink-3 w-14 shrink-0">并发上限</span>{{ current.max_parallel || '默认' }}</div>
            <div class="flex items-center gap-1.5"><span class="text-ink-3 w-14 shrink-0">单件时限</span>{{ current.wall_clock_min ? current.wall_clock_min + ' 分钟' : '全局默认' }}</div>
            <div class="flex items-center gap-1.5"><span class="text-ink-3 w-14 shrink-0">提问额度</span>{{ current.ask_budget || '默认' }}</div>
            <div class="flex items-center gap-1.5"><span class="text-ink-3 w-14 shrink-0">温度</span>{{ current.temperature }}</div>
          </div>
        </div>

        <!-- 职责 -->
        <section class="mt-4 rounded-xl bg-card border border-line p-5">
          <h4 class="text-xs font-bold text-ink-2 mb-2">职责</h4>
          <div class="text-sm leading-relaxed whitespace-pre-wrap break-words">{{ current.duties || '（未填写）' }}</div>
        </section>

        <section v-if="current.persona" class="mt-4 rounded-xl bg-card border border-line p-5">
          <h4 class="text-xs font-bold text-ink-2 mb-2">人设</h4>
          <div class="text-sm leading-relaxed whitespace-pre-wrap break-words text-ink-2">{{ current.persona }}</div>
        </section>

        <!-- 工具面 = 权限边界 -->
        <section class="mt-4 rounded-xl bg-card border border-line p-5">
          <h4 class="text-xs font-bold text-ink-2 mb-2">工具面（{{ current.tools.length }}）<span class="font-normal text-ink-3"> · 勾选即授权，没勾的用不了</span></h4>
          <div v-if="current.tools.length" class="flex flex-wrap gap-1.5">
            <span v-for="t in current.tools" :key="t" class="font-mono text-[11px] rounded-md bg-page border border-line px-2 py-0.5">{{ t }}</span>
          </div>
          <div v-else class="text-xs text-ink-3">空 = 标准动手能力</div>
          <template v-if="current.skills?.length">
            <h4 class="text-xs font-bold text-ink-2 mt-4 mb-2">技能</h4>
            <div class="flex flex-wrap gap-1.5">
              <span v-for="s in current.skills" :key="s" class="text-[11px] rounded-md bg-primary-soft text-primary px-2 py-0.5">{{ s }}</span>
            </div>
          </template>
        </section>

        <!-- 所在群 -->
        <section class="mt-4 rounded-xl bg-card border border-line p-5">
          <h4 class="text-xs font-bold text-ink-2 mb-2">在哪些群当总管</h4>
          <div v-if="!groupsOf(current).length" class="text-xs text-ink-3">没有。去群页的「群信息」里指定。</div>
          <div v-else class="flex flex-wrap gap-2">
            <el-button v-for="g in groupsOf(current)" :key="g.id" size="small" text type="primary" @click="router.push(`/groups/${g.id}`)">{{ g.name }}</el-button>
          </div>
        </section>

        <div v-if="!models.length" class="mt-4 rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-600 dark:text-amber-400">
          模型注册表为空。Bot 的模型留空会继承 domain 的配置；真跑工单前先在会话输入栏的模型选择里新增一个模型。
        </div>
      </div>
    </main>

    <BotEditorDialog v-model:visible="editorVisible" :bot="editing" :template="template" @saved="onSaved" />
  </div>
</template>

<style scoped>
.list-item {
  display: flex; align-items: center; gap: 12px; width: 100%; padding: 9px 14px; text-align: left;
  transition: background .15s;
}
.list-item:hover { background: var(--bma-page); }
.list-item-on, .list-item-on:hover { background: var(--bma-primary-soft); }
</style>
