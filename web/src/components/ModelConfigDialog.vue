<script setup lang="ts">
import { computed, reactive, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { AddModelRequest, ModelEntryView, RoleModelStatus } from '@/api/models'

const props = defineProps<{
  visible: boolean
  /** null = 新增；有值 = 编辑，条目 id 不可变。 */
  model: ModelEntryView | null
  roles: RoleModelStatus[]
  saving?: boolean
}>()

const emit = defineEmits<{
  'update:visible': [boolean]
  save: [AddModelRequest]
}>()

const DEFAULT_THINKING_LEVELS = ['off', 'low', 'medium', 'high']
const THINKING_META = [
  { value: 'off', label: 'Off', desc: '关闭显式思考' },
  { value: 'low', label: 'Low', desc: '快速、低成本' },
  { value: 'medium', label: 'Medium', desc: '质量与速度均衡' },
  { value: 'high', label: 'High', desc: '复杂任务深度推理' },
]
const CONTEXT_PRESETS = [
  { label: '32K', value: 32768 },
  { label: '64K', value: 65536 },
  { label: '128K', value: 131072 },
  { label: '200K', value: 200000 },
  { label: '256K', value: 262144 },
  { label: '1M', value: 1000000 },
]
const OUTPUT_PRESETS = [
  { label: '4K', value: 4096 },
  { label: '8K', value: 8192 },
  { label: '16K', value: 16384 },
  { label: '32K', value: 32768 },
  { label: '64K', value: 65536 },
  { label: '128K', value: 131072 },
]

const editing = computed(() => !!props.model)
const form = reactive({
  provider: 'anthropic',
  model: '',
  name: '',
  base_url: '',
  api_key: '',
  context_window: 0,
  max_output_tokens: 0,
  thinking_levels: [] as string[],
  selectable_roles: [] as string[],
  description: '',
})

function resetForm() {
  form.provider = props.model?.provider || 'anthropic'
  form.model = props.model?.model || ''
  form.name = props.model?.name || ''
  form.base_url = props.model?.base_url || ''
  form.api_key = ''
  form.context_window = props.model?.context_window || 0
  form.max_output_tokens = props.model?.max_output_tokens || 0
  form.thinking_levels = props.model?.thinking_levels?.length
    ? [...props.model.thinking_levels]
    : [...DEFAULT_THINKING_LEVELS]
  form.selectable_roles = [...(props.model?.selectable_roles || [])]
  form.description = props.model?.description || ''
}

watch(() => props.visible, (visible) => {
  if (visible) resetForm()
}, { immediate: true })

function onVisibleChange(visible: boolean) {
  emit('update:visible', visible)
}

function toggleThinking(level: string) {
  const index = form.thinking_levels.indexOf(level)
  if (index >= 0) form.thinking_levels.splice(index, 1)
  else form.thinking_levels.push(level)
  form.thinking_levels.sort((a, b) => DEFAULT_THINKING_LEVELS.indexOf(a) - DEFAULT_THINKING_LEVELS.indexOf(b))
}

function onSave() {
  if (!form.provider.trim() || !form.model.trim()) {
    ElMessage.warning('请填写 API 协议和模型 ID')
    return
  }
  emit('save', {
    provider: form.provider.trim(),
    model: form.model.trim(),
    name: form.name.trim(),
    base_url: form.base_url.trim(),
    api_key: form.api_key.trim(),
    context_window: form.context_window || 0,
    max_output_tokens: form.max_output_tokens || 0,
    thinking_levels: [...form.thinking_levels],
    selectable_roles: [...form.selectable_roles],
    description: form.description.trim(),
  })
}
</script>

<template>
  <el-dialog
    :model-value="visible"
    class="model-config-dialog"
    width="720px"
    top="4vh"
    append-to-body
    :close-on-click-modal="false"
    @update:model-value="onVisibleChange"
  >
    <template #header>
      <div class="model-dialog-heading">
        <span class="model-dialog-icon"><el-icon><SetUp /></el-icon></span>
        <div class="model-dialog-copy">
          <div class="model-dialog-title">
            <h2>{{ editing ? '编辑模型' : '添加模型' }}</h2>
            <span v-if="editing" class="model-id-badge">{{ model?.id }}</span>
          </div>
          <p>{{ editing ? '更新连接参数与能力元数据，保存后热生效。' : '配置一个可供会话与角色使用的模型条目。' }}</p>
        </div>
      </div>
    </template>

    <div class="model-form">
      <!-- 连接与鉴权 -->
      <section class="form-section">
        <header class="section-heading">
          <span><el-icon><Connection /></el-icon></span>
          <div><h3>连接与鉴权</h3><p>指定上游协议、模型 ID 和请求地址。</p></div>
        </header>
        <div class="field-grid">
          <label class="field">
            <span class="field-label">API 协议 <b>*</b></span>
            <el-select v-model="form.provider" class="w-full" filterable allow-create default-first-option placeholder="选择或输入协议">
              <el-option value="anthropic" label="Anthropic Messages" />
              <el-option value="openai-chat" label="OpenAI Chat Completions" />
              <el-option value="openai-responses" label="OpenAI Responses" />
              <el-option value="ollama" label="Ollama" />
            </el-select>
          </label>
          <label class="field">
            <span class="field-label">模型 ID <b>*</b></span>
            <el-input v-model="form.model" placeholder="例如 deepseek-v4.1-flash" />
          </label>
        </div>
        <div class="field-grid single-after">
          <label class="field">
            <span class="field-label">显示名称 <small>可选</small></span>
            <el-input v-model="form.name" placeholder="用于界面展示，留空使用条目 ID" />
          </label>
          <div v-if="editing" class="field">
            <span class="field-label">条目 ID</span>
            <div class="immutable-value"><el-icon><Lock /></el-icon>{{ model?.id }}<small>不可修改</small></div>
          </div>
        </div>
        <label class="field field-full">
          <span class="field-label">Base URL <small>支持 ${ENV} 引用</small></span>
          <el-input v-model="form.base_url" placeholder="https://api.example.com/v1">
            <template #prefix><el-icon><Link /></el-icon></template>
          </el-input>
        </label>
        <label class="field field-full">
          <span class="field-label">API Key <small>{{ editing ? '留空保留原密钥' : '密钥或环境变量引用' }}</small></span>
          <el-input v-model="form.api_key" show-password autocomplete="new-password"
                    :placeholder="editing ? '不填写新密钥，当前密钥将保持不变' : '输入 API Key 或 ${ENV}'">
            <template #prefix><el-icon><Lock /></el-icon></template>
          </el-input>
          <span class="field-help">密钥不会经目录接口回显；编辑时留空不会清空已有密钥。</span>
        </label>
      </section>

      <!-- 上下文与输出：参考 DSH 的 contextWindow / maxTokens 信息架构。 -->
      <section class="form-section">
        <header class="section-heading">
          <span><el-icon><DataAnalysis /></el-icon></span>
          <div><h3>上下文与输出</h3><p>声明模型能力，0 表示跟随端点或角色默认。</p></div>
        </header>
        <div class="field-grid">
          <label class="field">
            <span class="field-label">上下文窗口 <small>tokens</small></span>
            <el-input-number v-model="form.context_window" :min="0" :max="100000000" :step="1024" controls-position="right" class="token-input" />
            <span class="field-help">模型单次请求可接收的最大上下文长度。</span>
          </label>
          <label class="field">
            <span class="field-label">最大输出长度 <small>tokens</small></span>
            <el-input-number v-model="form.max_output_tokens" :min="0" :max="1000000" :step="1024" controls-position="right" class="token-input" />
            <span class="field-help">单次响应的最大输出 token 数。</span>
          </label>
        </div>
        <div class="preset-row">
          <span>上下文快捷档</span>
          <div>
            <button v-for="p in CONTEXT_PRESETS" :key="p.value" type="button" class="preset-chip"
                    :class="{ active: form.context_window === p.value }" @click="form.context_window = p.value">{{ p.label }}</button>
          </div>
        </div>
        <div class="preset-row">
          <span>输出快捷档</span>
          <div>
            <button v-for="p in OUTPUT_PRESETS" :key="p.value" type="button" class="preset-chip"
                    :class="{ active: form.max_output_tokens === p.value }" @click="form.max_output_tokens = p.value">{{ p.label }}</button>
          </div>
        </div>
      </section>

      <!-- 思考档：只展示并保存上游真实支持的枚举。 -->
      <section class="form-section">
        <header class="section-heading section-heading-action">
          <span><el-icon><Operation /></el-icon></span>
          <div><h3>思考强度档位</h3><p>勾选后，模型与会话选择器只展示这些档位。</p></div>
          <el-button text type="primary" @click="form.thinking_levels = [...DEFAULT_THINKING_LEVELS]">恢复默认四档</el-button>
        </header>
        <div class="thinking-grid">
          <button v-for="item in THINKING_META" :key="item.value" type="button" class="thinking-option"
                  :class="{ active: form.thinking_levels.includes(item.value) }" @click="toggleThinking(item.value)">
            <span><b>{{ item.label }}</b><small>{{ item.desc }}</small></span>
            <el-icon v-if="form.thinking_levels.includes(item.value)"><CircleCheck /></el-icon>
            <span v-else class="thinking-empty"></span>
          </button>
        </div>
        <p v-if="!form.thinking_levels.length" class="inline-note">当前未勾选，保存后仍按默认四档处理。</p>
      </section>

      <!-- 使用范围与描述 -->
      <section class="form-section">
        <header class="section-heading">
          <span><el-icon><User /></el-icon></span>
          <div><h3>使用范围与说明</h3><p>控制哪些角色可以主动切换到此模型。</p></div>
        </header>
        <label class="field field-full">
          <span class="field-label">可切换角色 <small>不选择 = 全部角色可用</small></span>
          <el-select v-model="form.selectable_roles" class="w-full" multiple filterable collapse-tags collapse-tags-tooltip
                     :max-collapse-tags="4" placeholder="全部角色均可切换使用">
            <el-option v-for="role in roles" :key="role.role_id" :value="role.role_id" :label="role.role_id" />
          </el-select>
        </label>
        <label class="field field-full description-field">
          <span class="field-label">能力与成本说明 <small>可选</small></span>
          <el-input v-model="form.description" type="textarea" :rows="2" maxlength="200" show-word-limit
                    placeholder="例如：低成本快速模型，适合轻量总结；或强推理模型，适合复杂编排。" />
        </label>
      </section>
    </div>

    <template #footer>
      <div class="model-dialog-footer">
        <span class="footer-note"><el-icon><CircleCheck /></el-icon>保存后热生效，无需重启</span>
        <div>
          <el-button :disabled="saving" @click="onVisibleChange(false)">取消</el-button>
          <el-button type="primary" :loading="saving" @click="onSave">{{ editing ? '保存修改' : '添加模型' }}</el-button>
        </div>
      </div>
    </template>
  </el-dialog>
</template>

<style scoped>
.model-form { display: flex; flex-direction: column; gap: 16px; }
.form-section { padding: 16px 18px; border: 1px solid var(--bma-border); border-radius: 12px; background: var(--bma-page); }
.section-heading { display: flex; align-items: center; gap: 10px; margin-bottom: 16px; }
.section-heading > span { width: 30px; height: 30px; display: grid; place-items: center; flex-shrink: 0; border-radius: 8px; background: var(--bma-primary-soft); color: var(--bma-primary); font-size: 15px; }
.section-heading > div { flex: 1; min-width: 0; }
.section-heading h3 { margin: 0; color: var(--bma-text); font-size: 13px; font-weight: 700; }
.section-heading p { margin: 3px 0 0; color: var(--bma-text-3); font-size: 10px; line-height: 1.45; }
.section-heading-action :deep(.el-button) { flex-shrink: 0; font-size: 11px; }
.field-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; }
.field-grid + .field-grid, .field-grid + .field-full, .field-full + .field-full { margin-top: 14px; }
.field { min-width: 0; display: flex; flex-direction: column; }
.field-label { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 7px; color: var(--bma-text-2); font-size: 11px; font-weight: 600; }
.field-label b { margin-right: auto; color: var(--bma-danger); }
.field-label small { color: var(--bma-text-3); font-size: 9px; font-weight: 400; }
.field-help { margin-top: 6px; color: var(--bma-text-3); font-size: 9px; line-height: 1.5; }
.field-full { width: 100%; }
.immutable-value { min-height: 40px; display: flex; align-items: center; gap: 7px; padding: 0 11px; border: 1px solid var(--bma-border); border-radius: 8px; background: var(--bma-card); color: var(--bma-text-2); font-size: 11px; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
.immutable-value small { margin-left: auto; color: var(--bma-text-3); font-family: inherit; font-size: 9px; }
.token-input { width: 100%; }
.preset-row { display: flex; align-items: flex-start; gap: 12px; margin-top: 14px; }
.preset-row > span { width: 70px; flex-shrink: 0; padding-top: 5px; color: var(--bma-text-3); font-size: 10px; }
.preset-row > div { display: flex; flex-wrap: wrap; gap: 6px; }
.preset-chip { min-width: 42px; height: 26px; padding: 0 9px; border: 1px solid var(--bma-border); border-radius: 7px; background: var(--bma-card); color: var(--bma-text-2); font-size: 10px; cursor: pointer; transition: border-color .15s ease, background .15s ease, color .15s ease; }
.preset-chip:hover { border-color: var(--bma-primary); color: var(--bma-primary); }
.preset-chip.active { border-color: var(--bma-primary); background: var(--bma-primary-soft); color: var(--bma-primary); font-weight: 650; }
.preset-chip:focus-visible, .thinking-option:focus-visible { outline: 2px solid var(--bma-primary); outline-offset: 2px; }
.thinking-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px; }
.thinking-option { min-width: 0; min-height: 58px; display: flex; align-items: center; justify-content: space-between; gap: 6px; padding: 10px; border: 1px solid var(--bma-border); border-radius: 9px; background: var(--bma-card); color: var(--bma-text-2); text-align: left; cursor: pointer; }
.thinking-option:hover { border-color: var(--bma-primary); }
.thinking-option.active { border-color: var(--bma-primary); background: var(--bma-primary-soft); color: var(--bma-primary); }
.thinking-option > span:first-child { min-width: 0; display: flex; flex-direction: column; gap: 4px; }
.thinking-option b { color: var(--bma-text); font-size: 11px; }
.thinking-option small { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--bma-text-3); font-size: 8px; }
.thinking-option.active b { color: var(--bma-primary); }
.thinking-option .el-icon { flex-shrink: 0; }
.thinking-empty { width: 14px; height: 14px; flex-shrink: 0; border: 1px solid var(--bma-border); border-radius: 50%; }
.inline-note { margin: 10px 0 0; color: var(--bma-warning); font-size: 10px; }
.description-field { margin-top: 14px; }
.model-dialog-heading { display: flex; align-items: center; gap: 12px; padding-right: 24px; }
.model-dialog-icon { width: 40px; height: 40px; display: grid; place-items: center; flex-shrink: 0; border-radius: 11px; background: var(--bma-primary-soft); color: var(--bma-primary); font-size: 20px; }
.model-dialog-copy { min-width: 0; }
.model-dialog-title { display: flex; align-items: center; gap: 10px; }
.model-dialog-title h2 { margin: 0; color: var(--bma-text); font-size: 18px; font-weight: 720; }
.model-dialog-copy p { margin: 4px 0 0; color: var(--bma-text-3); font-size: 10px; }
.model-id-badge { max-width: 280px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 3px 7px; border-radius: 6px; background: var(--bma-page); color: var(--bma-text-2); font-size: 10px; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
.model-dialog-footer { display: flex; align-items: center; justify-content: space-between; gap: 16px; }
.footer-note { display: inline-flex; align-items: center; gap: 5px; color: var(--bma-text-3); font-size: 10px; }
.footer-note .el-icon { color: var(--bma-success); }
:global(.model-config-dialog) { max-width: calc(100vw - 32px); border-radius: 16px; overflow: hidden; box-shadow: 0 24px 64px rgba(15, 23, 42, .2); }
:global(.model-config-dialog .el-dialog__header) { margin: 0; padding: 20px 24px; border-bottom: 1px solid var(--bma-border); }
:global(.model-config-dialog .el-dialog__body) { max-height: calc(92vh - 154px); overflow-y: auto; padding: 20px 24px; color: var(--bma-text); }
:global(.model-config-dialog .el-dialog__footer) { padding: 14px 24px; border-top: 1px solid var(--bma-border); background: var(--bma-page); }
:global(.model-config-dialog .el-input__wrapper),
:global(.model-config-dialog .el-select__wrapper) { min-height: 40px; border-radius: 8px; }
:global(.model-config-dialog .el-input-number .el-input__wrapper) { padding-left: 12px; }
:global(.model-config-dialog .el-textarea__inner) { border-radius: 8px; font-size: 11px; line-height: 1.6; }
:global(.model-config-dialog .el-dialog__footer .el-button) { min-width: 88px; min-height: 36px; border-radius: 8px; }
@media (max-width: 640px) {
  .field-grid, .thinking-grid { grid-template-columns: 1fr; }
  .single-after { grid-template-columns: 1fr; }
  .model-dialog-footer { align-items: flex-end; }
  .footer-note { display: none; }
}
</style>
