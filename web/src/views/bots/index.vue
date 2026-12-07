<script setup lang="ts">
// 花名册页（通讯录式）：左列联系人（搜索 / 新建 / 分组：我的 Bot、预置 Bot），右侧联系人名片。
// 点「编辑」弹出 BotEditorDialog；预置 Bot 可「复制为新建」。
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { listBots, archiveBot, reloadBots, type BotSpec } from '@/api/bots'
import { listModels, type ModelEntryView } from '@/api/models'
import type { BotGroup } from '@/api/groups'
import { listGroups } from '@/api/groups'
import BotAvatar from '@/components/BotAvatar.vue'
import BotEditorDialog from '@/components/BotEditorDialog.vue'

const router = useRouter()
const route = useRoute()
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

/** 同名重复的 Bot 名字集合。
 *
 * 2026-12-07：路由曾因 unknown role 反复 create_worker，造出 4 个同名
 * 「AI事件调研助手」。根因已修（同名现在会复用），但存量得能一眼看出重名，
 * 用户才知道该清理哪几个。 */
const dupNames = computed(() => {
  const m = new Map<string, number>()
  for (const b of mine.value) m.set(b.name, (m.get(b.name) || 0) + 1)
  return new Set(Array.from(m.entries()).filter(([, n]) => n > 1).map(([k]) => k))
})
const filtered = (arr: BotSpec[]) => {
  const k = keyword.value.trim()
  return k ? arr.filter((b) => b.name.includes(k) || (b.description || '').includes(k) || (b.duties || '').includes(k)) : arr
}
const current = computed(() => bots.value.find((b) => b.id === selectedId.value) || null)

/** 与当前 Bot 同名的其他副本（不含自己）。用于「同名副本」清理区。 */
const sameNameSiblings = computed(() =>
  current.value
    ? mine.value.filter((b) => b.name === current.value!.name && b.id !== current.value!.id)
    : [],
)
const groupsOf = (bot: BotSpec) => groups.value.filter((g) => !g.archived && g.router_bot_id === bot.id)

async function load() {
  loading.value = true
  try { bots.value = (await listBots()).bots || [] } catch (e) {
    ElMessage.error('名册加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
  // 深链 ?id=bot_xxx：从别处（报告卡/搜索）跳过来时直接选中那个 Bot；
  // 刷新也能保持选中，不至于每次回到列表第一个。
  const want = String(route.query.id || '')
  if (want && bots.value.some((b) => b.id === want)) selectedId.value = want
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

/** 进这个 Worker 的对话页：聊天式地看它干过的活，能直接跟它说话。 */
function openChat(b: BotSpec) {
  router.push({ path: '/workers/chat', query: { bot: b.id } })
}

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

// 选中变化同步到 URL（replace 不污染前进后退栈）。
watch(selectedId, (id) => {
  if (!id) return
  const cur = String(route.query.id || '')
  if (cur === id) return
  router.replace({ path: '/bots', query: { ...route.query, id } })
})

onMounted(() => { load(); loadModels(); loadGroups() })
</script>

<template>
  <div class="wb-bleed flex min-h-0 text-ink bg-page">
    <!-- ============ 左列：联系人 ============ -->
    <aside class="w-[292px] shrink-0 wb-list-col border-r border-line">
      <div class="wb-list-col-head">
        <div class="flex items-center gap-2 mb-2">
          <h2 class="text-sm font-semibold flex-1">花名册</h2>
          <button type="button" class="wb-icon-btn wb-icon-btn-on" title="新建 Bot" @click="openCreate">
            <el-icon class="text-sm"><Plus /></el-icon>
          </button>
        </div>
        <el-input v-model="keyword" size="small" clearable placeholder="搜索 Bot" class="!w-full">
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
      </div>

      <div class="wb-list-col-body">
        <div v-if="filtered(mine).length" class="px-4 pt-2 pb-1 text-[11px] font-medium text-ink-3">
          我的 Bot<span class="wb-seg-count">{{ filtered(mine).length }}</span>
        </div>
        <button v-for="b in filtered(mine)" :key="b.id" type="button" class="wb-row" :class="{ 'wb-row-on': b.id === selectedId }" @click="selectedId = b.id" @dblclick="openChat(b)">
          <BotAvatar :name="b.name" :avatar="b.avatar" :size="32" />
          <div class="min-w-0 flex-1">
            <div class="text-sm truncate flex items-center gap-1.5">
              <span class="truncate">{{ b.name }}</span>
              <span v-if="dupNames.has(b.name)" class="wb-badge wb-badge-warning shrink-0" title="有多个同名 Bot">重名</span>
            </div>
            <div class="text-xs text-ink-3 truncate">{{ b.description || b.duties?.slice(0, 30) }}</div>
          </div>
        </button>

        <div v-if="filtered(builtin).length" class="px-4 pt-3 pb-1 text-[11px] font-medium text-ink-3">
          预置 Bot<span class="wb-seg-count">{{ filtered(builtin).length }}</span>
        </div>
        <button v-for="b in filtered(builtin)" :key="b.id" type="button" class="wb-row" :class="{ 'wb-row-on': b.id === selectedId }" @click="selectedId = b.id" @dblclick="openChat(b)">
          <BotAvatar :name="b.name" :avatar="b.avatar" :size="32" />
          <div class="min-w-0 flex-1">
            <div class="text-sm truncate">{{ b.name }}</div>
            <div class="text-xs text-ink-3 truncate">{{ b.description || b.duties?.slice(0, 30) }}</div>
          </div>
        </button>

        <div v-if="!filtered(mine).length && !filtered(builtin).length && !loading" class="wb-empty">
          没有匹配的 Bot
        </div>
      </div>

      <div class="wb-list-col-foot flex items-center justify-between">
        <span class="tabular-nums">{{ bots.length }} 人</span>
        <button type="button" class="wb-icon-btn !w-auto px-1.5 text-xs" @click="handleReload">重载名册</button>
      </div>
    </aside>

    <!-- ============ 右侧：名片 ============ -->
    <main class="flex-1 min-w-0 overflow-y-auto bg-page">
      <div v-if="!current" class="h-full flex items-center justify-center">
        <div class="wb-empty">
          {{ bots.length ? '从左侧选一个 Bot' : '名册里还没有 Bot，点右上角「+」新建' }}
        </div>
      </div>

      <div v-else class="wb-detail">
        <!-- 名片头 -->
        <header class="flex items-start gap-4">
          <BotAvatar :name="current.name" :avatar="current.avatar" :size="56" />
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2 flex-wrap">
              <h3 class="text-lg font-semibold tracking-tight">{{ current.name }}</h3>
              <span v-if="current.builtin" class="wb-badge">预置</span>
              <span v-if="current.enabled" class="wb-badge wb-badge-success">可派工</span>
              <span v-else class="wb-badge">已停用</span>
            </div>
            <p class="text-sm text-ink-2 mt-1">{{ current.description || '（没有一句话介绍）' }}</p>
            <p class="text-[11px] text-ink-3 font-mono mt-1.5">{{ current.id }}</p>
          </div>
          <div class="flex items-center gap-1.5 shrink-0">
            <el-button size="small" type="primary" @click="openChat(current)">对话</el-button>
            <el-button size="small" @click="copyOf(current)">复制为新建</el-button>
            <el-button size="small" @click="openEdit(current)">编辑</el-button>
            <el-dropdown v-if="!current.builtin" trigger="click">
              <button type="button" class="wb-icon-btn"><el-icon class="text-sm"><More /></el-icon></button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item @click="remove(current)">归档</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
          </div>
        </header>

        <!-- 运行参数：键值网格 -->
        <section class="wb-section mt-6">
          <div class="wb-section-title">运行参数</div>
          <div class="wb-panel p-4 grid grid-cols-2 gap-x-8 gap-y-1">
            <div class="wb-kv"><span class="wb-kv-key">模型</span><span class="wb-kv-val truncate" :title="modelLabel(current)">{{ modelLabel(current) }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">思考强度</span><span class="wb-kv-val">{{ current.thinking || '跟随默认' }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">并发上限</span><span class="wb-kv-val tabular-nums">{{ current.max_parallel || '默认' }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">单件时限</span><span class="wb-kv-val tabular-nums">{{ current.wall_clock_min ? current.wall_clock_min + ' 分钟' : '全局默认' }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">提问额度</span><span class="wb-kv-val tabular-nums">{{ current.ask_budget || '默认' }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">温度</span><span class="wb-kv-val tabular-nums">{{ current.temperature }}</span></div>
          </div>
        </section>

        <!-- 职责 -->
        <section class="wb-section">
          <div class="wb-section-title">职责</div>
          <div class="wb-panel p-4 text-sm leading-relaxed whitespace-pre-wrap break-words">{{ current.duties || '（未填写）' }}</div>
        </section>

        <section v-if="current.persona" class="wb-section">
          <div class="wb-section-title">人设</div>
          <div class="wb-panel p-4 text-sm leading-relaxed whitespace-pre-wrap break-words text-ink-2">{{ current.persona }}</div>
        </section>

        <!-- 工具面 = 权限边界 -->
        <section class="wb-section">
          <div class="wb-section-title">
            工具面（{{ current.tools.length }}）<span class="font-normal normal-case"> · 勾选即授权，没勾的用不了</span>
          </div>
          <div class="wb-panel p-4">
            <div v-if="current.tools.length" class="flex flex-wrap gap-1.5">
              <span v-for="t in current.tools" :key="t" class="wb-tag-mono">{{ t }}</span>
            </div>
            <div v-else class="text-xs text-ink-3">空 = 标准动手能力</div>
            <template v-if="current.skills?.length">
              <div class="wb-divider my-4"></div>
              <div class="wb-section-title">技能</div>
              <div class="flex flex-wrap gap-1.5">
                <span v-for="s in current.skills" :key="s" class="wb-badge wb-badge-primary">{{ s }}</span>
              </div>
            </template>
          </div>
        </section>

        <!-- 所在群 -->
        <section class="wb-section">
          <div class="wb-section-title">在哪些群当总管</div>
          <div class="wb-panel p-4">
            <div v-if="!groupsOf(current).length" class="text-xs text-ink-3">没有。去群页的「群信息」里指定。</div>
            <div v-else class="flex flex-wrap gap-2">
              <el-button v-for="g in groupsOf(current)" :key="g.id" size="small" @click="router.push(`/groups/${g.id}`)">{{ g.name }}</el-button>
            </div>
          </div>
        </section>

        <!-- 同名副本清理（2026-12-07）：路由曾因 unknown role 反复 create_worker，
             留下多个同名 Bot。根因已修，这里帮用户收拾存量。 -->
        <section v-if="sameNameSiblings.length" class="wb-section">
          <div class="wb-section-title">
            同名副本（{{ sameNameSiblings.length }}）
            <span class="font-normal normal-case"> · 同名只需留一个</span>
          </div>
          <div class="wb-panel p-4 space-y-2">
            <div class="text-xs text-ink-3">
              这些 Bot 与当前这个同名，通常是重复创建留下的。留一个就够——没接过活的可以直接归档。
            </div>
            <div v-for="s in sameNameSiblings" :key="s.id" class="flex items-center gap-2">
              <span class="text-[11px] text-ink-3 font-mono flex-1 truncate" :title="s.id">{{ s.id }}</span>
              <el-button size="small" @click="selectedId = s.id">查看</el-button>
              <el-button size="small" type="danger" plain @click="remove(s)">归档</el-button>
            </div>
          </div>
        </section>

        <div v-if="!models.length" class="wb-note wb-note-warning mt-5">
          模型注册表为空。Bot 的模型留空会继承 domain 的配置；真跑工单前先在会话输入栏的模型选择里新增一个模型。
        </div>
      </div>
    </main>

    <BotEditorDialog v-model:visible="editorVisible" :bot="editing" :template="template" @saved="onSaved" />
  </div>
</template>

