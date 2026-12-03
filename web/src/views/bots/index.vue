<script setup lang="ts">
// Bot 花名册页（批次 C3）：查看/新建/编辑/归档 Bot。
//
// 产品口径（与后端 bot 包一致）：
// - Bot 不选类型，只写职责；工具面 = 权限边界，不得含派发类工具（Bot 不派兵）。
// - 8 个内置 Bot 是模板不是类型：可以拿它们的定义填进新建表单，建出来是普通 Bot。
// - 模型留空 = 继承 domain 的模型配置；模型注册表为空时页头提示先配模型。
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  listBots,
  getBotCatalog,
  createBot,
  updateBot,
  archiveBot,
  reloadBots,
  type BotSpec,
  type BotPayload,
  type BotCatalog,
} from '@/api/bots'
import { listModels, type ModelEntryView } from '@/api/models'

const bots = ref<BotSpec[]>([])
const catalog = ref<BotCatalog>({ tools: [], templates: [], default_tools: [] })
const models = ref<ModelEntryView[]>([])
const loading = ref(false)
const saving = ref(false)

const dialogVisible = ref(false)
const editingId = ref('') // 空 = 新建
const form = reactive({
  name: '',
  description: '',
  duties: '',
  persona: '',
  tools: [] as string[],
  skills: [] as string[],
  model_id: '',
  thinking: '',
  temperature: 0,
  wall_clock_min: 0,
  max_parallel: 0,
  ask_budget: 0,
  enabled: true,
})

const editingBuiltin = computed(() => {
  const cur = bots.value.find((b) => b.id === editingId.value)
  return !!cur?.builtin
})

/** 工单执行工具目录：去掉派发类（Bot 内部再派兵会让状态机与验收看不到中间层）。 */
const DISPATCH_TOOLS = new Set(['call_sub_agent', 'call_sub_agents', 'map_sub_agents'])
const toolOptions = computed(() => catalog.value.tools.filter((t) => !DISPATCH_TOOLS.has(t)))

async function load() {
  loading.value = true
  try {
    const [res, cat] = await Promise.all([listBots(), getBotCatalog()])
    bots.value = res.bots || []
    catalog.value = cat
  } catch (e) {
    ElMessage.error('Bot 名册加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

async function loadModels() {
  try {
    const res = await listModels()
    models.value = res.models || []
  } catch {
    // 模型注册表不可用不阻断 Bot 编辑：留空继承 domain 即可。
    models.value = []
  }
}

function resetForm() {
  form.name = ''
  form.description = ''
  form.duties = ''
  form.persona = ''
  form.tools = [...(catalog.value.default_tools || [])]
  form.skills = []
  form.model_id = ''
  form.thinking = ''
  form.temperature = 0
  form.wall_clock_min = 0
  form.max_parallel = 0
  form.ask_budget = 0
  form.enabled = true
}

function openCreate(template?: BotSpec) {
  editingId.value = ''
  resetForm()
  if (template) {
    form.name = template.name
    form.description = template.description
    form.duties = template.duties
    form.persona = template.persona
    form.tools = [...template.tools]
    form.skills = [...template.skills]
    form.model_id = template.model_id
    form.thinking = template.thinking
    form.temperature = template.temperature
    form.wall_clock_min = template.wall_clock_min
    form.max_parallel = template.max_parallel
    form.ask_budget = template.ask_budget
  }
  dialogVisible.value = true
}

function openEdit(b: BotSpec) {
  editingId.value = b.id
  form.name = b.name
  form.description = b.description
  form.duties = b.duties
  form.persona = b.persona
  form.tools = [...b.tools]
  form.skills = [...b.skills]
  form.model_id = b.model_id
  form.thinking = b.thinking
  form.temperature = b.temperature
  form.wall_clock_min = b.wall_clock_min
  form.max_parallel = b.max_parallel
  form.ask_budget = b.ask_budget
  form.enabled = b.enabled
  dialogVisible.value = true
}

async function save() {
  if (!form.name.trim()) {
    ElMessage.warning('Bot 名称不能为空')
    return
  }
  if (!form.duties.trim()) {
    ElMessage.warning('职责必填：写清做什么、做到什么程度、不碰什么')
    return
  }
  const payload: BotPayload = {
    name: form.name.trim(),
    description: form.description.trim(),
    duties: form.duties,
    persona: form.persona,
    tools: form.tools,
    skills: form.skills,
    model_id: form.model_id,
    thinking: form.thinking,
    temperature: form.temperature,
    wall_clock_min: form.wall_clock_min,
    max_parallel: form.max_parallel,
    ask_budget: form.ask_budget,
    enabled: form.enabled,
  }
  saving.value = true
  try {
    if (editingId.value) await updateBot(editingId.value, payload)
    else await createBot(payload)
    ElMessage.success(editingId.value ? '已保存' : '已新建 Bot')
    dialogVisible.value = false
    await load()
  } catch (e) {
    ElMessage.error('保存失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    saving.value = false
  }
}

async function remove(b: BotSpec) {
  try {
    await ElMessageBox.confirm(
      `归档 Bot「${b.name}」？归档后不再出现在名册里，历史工单的归属不变。`,
      '归档 Bot',
      { type: 'warning', confirmButtonText: '归档', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  try {
    await archiveBot(b.id)
    ElMessage.success('已归档')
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

const thinkingOptions = [
  { value: '', label: '跟随模型/角色默认' },
  { value: 'off', label: 'off · 关闭显式思考' },
  { value: 'low', label: 'low' },
  { value: 'medium', label: 'medium' },
  { value: 'high', label: 'high' },
]

onMounted(() => {
  load()
  loadModels()
})
</script>

<template>
  <div class="p-6 h-full overflow-y-auto text-ink">
    <div class="flex items-center justify-between mb-4 gap-3 flex-wrap">
      <div>
        <h2 class="text-lg font-bold text-ink">Bot 花名册</h2>
        <p class="text-xs text-ink-2 mt-1">
          群里的"人"。每个 Bot 只写职责与工具面——没有岗位类型，工具面就是它的权限边界。
        </p>
      </div>
      <div class="flex items-center gap-2">
        <el-button plain class="!bg-transparent !border-line !text-ink" :loading="loading" @click="handleReload">
          <el-icon class="mr-1"><Refresh /></el-icon> 重载名册
        </el-button>
        <el-button type="primary" @click="openCreate()">
          <el-icon class="mr-1"><Plus /></el-icon> 新建 Bot
        </el-button>
      </div>
    </div>

    <!-- 没有模型时提示：Bot 可以留空继承，但第一次真跑之前得有模型 -->
    <div v-if="!models.length" class="mb-4 rounded border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-[11px] text-amber-600 dark:text-amber-400">
      模型注册表为空。Bot 的模型留空会继承 domain 的配置；真跑工单前请先在会话输入栏的模型选择里新增一个模型。
    </div>

    <div class="grid gap-4 md:grid-cols-2 xl:grid-cols-3 items-stretch">
      <el-card v-for="b in bots" :key="b.id" class="!border-line !bg-card bot-card" shadow="never">
        <div class="flex items-start gap-3">
          <div class="w-9 h-9 rounded-lg bg-page border border-line flex items-center justify-center text-sm font-bold shrink-0">
            {{ (b.avatar && !b.avatar.startsWith('http') && !b.avatar.includes('/') ? b.avatar.slice(0, 2) : b.name.slice(0, 2)) }}
          </div>
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2 flex-wrap">
              <span class="font-bold text-ink truncate">{{ b.name }}</span>
              <el-tag v-if="b.builtin" size="small" effect="plain" type="info">内置模板</el-tag>
              <el-tag size="small" :type="b.enabled ? 'success' : 'info'" effect="plain">
                {{ b.enabled ? '启用' : '停用' }}
              </el-tag>
            </div>
            <p v-if="b.description" class="text-xs text-ink-2 mt-0.5 line-clamp-2">{{ b.description }}</p>
            <p class="text-[11px] text-ink-2 mt-1 font-mono">{{ b.id }}</p>
          </div>
          <el-dropdown trigger="click" class="shrink-0">
            <el-button text>···</el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item @click="openEdit(b)">编辑</el-dropdown-item>
                <el-dropdown-item @click="openCreate(b)">复制为新建</el-dropdown-item>
                <el-dropdown-item v-if="!b.builtin" divided @click="remove(b)">归档</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>

        <div class="mt-3 rounded bg-page border border-line px-2.5 py-2 text-xs whitespace-pre-wrap break-words">{{ b.duties }}</div>

        <div class="mt-3 grid grid-cols-2 gap-x-3 gap-y-1 text-[11px] text-ink-2">
          <div class="truncate" :title="modelLabel(b)">模型：{{ modelLabel(b) }}</div>
          <div>并发：{{ b.max_parallel || '默认' }}</div>
          <div>时限：{{ b.wall_clock_min ? b.wall_clock_min + ' 分钟' : '全局默认' }}</div>
          <div>提问额度：{{ b.ask_budget || '默认' }}</div>
          <div class="col-span-2 truncate" :title="b.tools.join(', ')">工具面：{{ b.tools.length ? b.tools.join('、') : '（空）' }}</div>
        </div>
      </el-card>
    </div>

    <div v-if="!loading && !bots.length" class="text-center text-sm text-ink-2 py-16">
      <p>名册里还没有 Bot。</p>
      <p class="mt-2">可以点「新建 Bot」从空白开始，也可以复制一个内置模板来改。</p>
      <div v-if="catalog.templates.length" class="mt-4 flex flex-wrap gap-2 justify-center">
        <el-button v-for="t in catalog.templates" :key="t.id" size="small" plain @click="openCreate(t)">
          复制「{{ t.name }}」
        </el-button>
      </div>
    </div>

    <!-- 新建/编辑 -->
    <el-dialog
      :model-value="dialogVisible"
      :title="editingId ? '编辑 Bot' : '新建 Bot'"
      width="680px"
      :close-on-click-modal="false"
      @update:model-value="dialogVisible = $event"
    >
      <div class="space-y-3 max-h-[62vh] overflow-y-auto pr-1">
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="text-xs text-ink-2">名称 *</label>
            <el-input v-model="form.name" placeholder="展示名，如「前端工程师」" />
          </div>
          <div>
            <label class="text-xs text-ink-2">一句话介绍（总管选人看这句）</label>
            <el-input v-model="form.description" placeholder="什么活找他" />
          </div>
        </div>

        <div>
          <label class="text-xs text-ink-2">职责 *（做什么、做到什么程度、不碰什么）</label>
          <el-input v-model="form.duties" type="textarea" :rows="5" placeholder="例：只改 web/src 下的页面与组件；不动后端接口；改完自测构建通过…" />
        </div>

        <div>
          <label class="text-xs text-ink-2">人设（可选，只影响说话风格，不影响能力）</label>
          <el-input v-model="form.persona" type="textarea" :rows="3" placeholder="例：说话直接、先给结论再解释…" />
        </div>

        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="text-xs text-ink-2">模型</label>
            <el-select v-model="form.model_id" class="!w-full" clearable placeholder="留空 = 继承 domain">
              <el-option v-for="m in models" :key="m.id" :value="m.id" :label="`${m.name || m.model}（${m.provider}）`" />
            </el-select>
          </div>
          <div>
            <label class="text-xs text-ink-2">思考强度</label>
            <el-select v-model="form.thinking" class="!w-full">
              <el-option v-for="o in thinkingOptions" :key="o.value" :value="o.value" :label="o.label" />
            </el-select>
          </div>
        </div>

        <div>
          <label class="text-xs text-ink-2">工具面（勾选即授权；派发类工具已屏蔽）</label>
          <el-select v-model="form.tools" multiple filterable allow-create default-first-option class="!w-full" placeholder="不选 = 标准动手能力">
            <el-option v-for="t in toolOptions" :key="t" :value="t" :label="t" />
          </el-select>
        </div>

        <div>
          <label class="text-xs text-ink-2">技能（可选，输入后回车新增）</label>
          <el-select v-model="form.skills" multiple filterable allow-create default-first-option class="!w-full" placeholder="技能名" />
        </div>

        <div class="grid grid-cols-4 gap-3">
          <div>
            <label class="text-xs text-ink-2">并发上限</label>
            <el-input-number v-model="form.max_parallel" :min="0" :step="1" controls-position="right" class="!w-full" placeholder="0=默认" />
          </div>
          <div>
            <label class="text-xs text-ink-2">单件时限（分钟）</label>
            <el-input-number v-model="form.wall_clock_min" :min="0" :step="5" controls-position="right" class="!w-full" placeholder="0=默认" />
          </div>
          <div>
            <label class="text-xs text-ink-2">提问额度</label>
            <el-input-number v-model="form.ask_budget" :min="0" :step="1" controls-position="right" class="!w-full" placeholder="0=默认" />
          </div>
          <div>
            <label class="text-xs text-ink-2">温度</label>
            <el-input-number v-model="form.temperature" :min="0" :max="2" :step="0.1" controls-position="right" class="!w-full" />
          </div>
        </div>

        <div class="flex items-center gap-2">
          <el-switch v-model="form.enabled" :disabled="editingBuiltin" />
          <span class="text-xs text-ink-2">启用（停用后不再参与派工；内置模板不可停用/归档）</span>
        </div>
      </div>

      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="save">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.line-clamp-2 {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.line-clamp-4 {
  display: -webkit-box;
  -webkit-line-clamp: 4;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.bot-card {
  transition: box-shadow 0.15s ease, border-color 0.15s ease;
}
.bot-card:hover {
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.08);
  border-color: var(--bma-primary, #409eff) !important;
}
</style>
