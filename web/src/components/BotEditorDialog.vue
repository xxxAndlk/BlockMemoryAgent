<script setup lang="ts">
// BotEditorDialog.vue 新建/编辑 Bot（花名册页用）。
//
// 产品口径（与后端 bot 包一致）：Bot 不选类型，只写职责；工具面 = 权限边界，
// 不得含派发类工具（Bot 不派兵）。预置 Bot 是模板不是类型：可以拿它们的定义填进新建表单。
import { computed, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  BOT_MODEL_AUTO,
  getBotCatalog,
  createBot,
  updateBot,
  type BotSpec,
  type BotPayload,
  type BotCatalog,
} from '@/api/bots'
import { listModels, type ModelEntryView } from '@/api/models'
import BotAvatar from '@/components/BotAvatar.vue'

const props = defineProps<{
  /** 编辑对象；null = 新建 */
  bot: BotSpec | null
  /** 新建时的模板（复制为新建） */
  template?: BotSpec | null
}>()
const visible = defineModel<boolean>('visible', { default: false })
const emit = defineEmits<{ saved: [] }>()

const catalog = ref<BotCatalog>({ tools: [], templates: [], default_tools: [] })
const models = ref<ModelEntryView[]>([])
const saving = ref(false)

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

const isEdit = computed(() => !!props.bot)
const editingBuiltin = computed(() => !!props.bot?.builtin)
const title = computed(() => (isEdit.value ? '编辑 Bot' : props.template ? `复制「${props.template.name}」为新建` : '新建 Bot'))

const DISPATCH_TOOLS = new Set(['call_sub_agent', 'call_sub_agents', 'map_sub_agents'])
const toolOptions = computed(() => catalog.value.tools.filter((t) => !DISPATCH_TOOLS.has(t)))

function fillFrom(src: BotSpec) {
  form.name = src.name
  form.description = src.description
  form.duties = src.duties
  form.persona = src.persona
  form.tools = [...src.tools]
  form.skills = [...src.skills]
  form.model_id = src.model_id || BOT_MODEL_AUTO
  form.thinking = src.thinking
  form.temperature = src.temperature
  form.wall_clock_min = src.wall_clock_min
  form.max_parallel = src.max_parallel
  form.ask_budget = src.ask_budget
  form.enabled = src.enabled
}

watch(visible, async (v) => {
  if (!v) return
  if (!catalog.value.tools.length && !catalog.value.default_tools.length) {
    try { catalog.value = await getBotCatalog() } catch { /* 目录不可用：工具面仍可手输 */ }
  }
  if (!models.value.length) {
    try { models.value = (await listModels()).models || [] } catch { models.value = [] }
  }
  if (props.bot) fillFrom(props.bot)
  else if (props.template) fillFrom({ ...props.template, name: `${props.template.name} 副本` })
  else {
    form.name = ''
    form.description = ''
    form.duties = ''
    form.persona = ''
    form.tools = [...(catalog.value.default_tools || [])]
    form.skills = []
    form.model_id = BOT_MODEL_AUTO
    form.thinking = ''
    form.temperature = 0
    form.wall_clock_min = 0
    form.max_parallel = 0
    form.ask_budget = 0
    form.enabled = true
  }
})

async function save() {
  if (!form.name.trim()) { ElMessage.warning('Bot 名称不能为空'); return }
  if (!form.duties.trim()) { ElMessage.warning('职责必填：写清做什么、做到什么程度、不碰什么'); return }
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
    if (props.bot) await updateBot(props.bot.id, payload)
    else await createBot(payload)
    ElMessage.success(props.bot ? '已保存' : '已新建 Bot')
    visible.value = false
    emit('saved')
  } catch (e) {
    ElMessage.error('保存失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    saving.value = false
  }
}

const thinkingOptions = [
  { value: '', label: '跟随模型/角色默认' },
  { value: 'off', label: 'off · 关闭显式思考' },
  { value: 'low', label: 'low' },
  { value: 'medium', label: 'medium' },
  { value: 'high', label: 'high' },
]
</script>

<template>
  <el-dialog v-model="visible" :title="title" width="680px" :close-on-click-modal="false" append-to-body>
    <div class="space-y-3 max-h-[62vh] overflow-y-auto pr-1">
      <div class="flex items-center gap-3">
        <BotAvatar :name="form.name || '?'" :size="44" />
        <div class="flex-1">
          <el-input v-model="form.name" placeholder="名称 *（展示名，如「前端工程师」）" />
        </div>
      </div>
      <div>
        <label class="text-xs text-ink-2">一句话介绍（总管选人看这句）</label>
        <el-input v-model="form.description" placeholder="什么活找他" />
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
          <el-select v-model="form.model_id" class="!w-full" clearable placeholder="跟随 domain"
                     @clear="form.model_id = BOT_MODEL_AUTO">
            <el-option :value="BOT_MODEL_AUTO" label="自动（跟随 domain）" />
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
          <el-input-number v-model="form.max_parallel" :min="0" :step="1" controls-position="right" class="!w-full" />
        </div>
        <div>
          <label class="text-xs text-ink-2">单件时限（分钟）</label>
          <el-input-number v-model="form.wall_clock_min" :min="0" :step="5" controls-position="right" class="!w-full" />
        </div>
        <div>
          <label class="text-xs text-ink-2">提问额度</label>
          <el-input-number v-model="form.ask_budget" :min="0" :step="1" controls-position="right" class="!w-full" />
        </div>
        <div>
          <label class="text-xs text-ink-2">温度</label>
          <el-input-number v-model="form.temperature" :min="0" :max="2" :step="0.1" controls-position="right" class="!w-full" />
        </div>
      </div>
      <div class="flex items-center gap-2">
        <el-switch v-model="form.enabled" :disabled="editingBuiltin" />
        <span class="text-xs text-ink-2">启用（停用后不再参与派工；预置 Bot 不可停用）</span>
      </div>
    </div>
    <template #footer>
      <el-button @click="visible = false">取消</el-button>
      <el-button type="primary" :loading="saving" @click="save">保存</el-button>
    </template>
  </el-dialog>
</template>
