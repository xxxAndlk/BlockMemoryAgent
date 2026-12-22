<script setup lang="ts">
// 模型配置模块（2026-12-22 收敛为 Bot 视角）：模型清单 / 测试连接 / 给 Bot 指定模型。
//
// 现在的产品语义只有 Bot：模型页不再暴露“角色绑定/可切换角色”。模型清单负责
// 连接与删除；Bot 分配负责每个 Worker 用哪个模型。Bot 不单独指定时跟随路由默认，
// 模型被删时相关 Bot 自动回到“自动（跟随默认）”。角色的内部绑定仍保留在数据层，
// 供路由/domain 解析使用，但不在界面出现。
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  addModel,
  deleteModel,
  listModels,
  testModel,
  updateModel,
  type AddModelRequest,
  type ModelCatalog,
  type ModelEntryView,
  type ModelTestResult,
} from '@/api/models'
import { BOT_MODEL_AUTO, listBots, updateBotModel, type BotSpec } from '@/api/bots'
import ModelConfigDialog from '@/components/ModelConfigDialog.vue'

type Tab = 'models' | 'bots'
type BotDraft = { model_id: string; thinking: string }

const DEFAULT_THINKING = ['off', 'low', 'medium', 'high']
const ERROR_KIND_LABEL: Record<string, string> = {
  auth: '鉴权失败',
  subscription: '订阅/额度不可用',
  model_missing: '模型不存在',
  rate_limit: '限流/额度耗尽',
  timeout: '连接超时',
  canceled: '调用已取消',
  network: '网络不可达',
  context: '上下文超限',
  config: '配置不完整',
  unknown: '未分类错误',
}

const loading = ref(false)
const loadError = ref('')
const activeTab = ref<Tab>('bots')
const catalog = ref<ModelCatalog | null>(null)
const bots = ref<BotSpec[]>([])

const testResults = reactive<Record<string, ModelTestResult>>({})
const testing = reactive<Record<string, boolean>>({})
const testingAll = ref(false)
const testProgress = ref({ done: 0, total: 0 })

const botDrafts = reactive<Record<string, BotDraft>>({})
const botBusy = reactive<Record<string, boolean>>({})
const botErrors = reactive<Record<string, string>>({})

const modelDialogVisible = ref(false)
const editingModel = ref<ModelEntryView | null>(null)
const modelSaving = ref(false)

const models = computed(() => catalog.value?.models ?? [])
const enabledBots = computed(() => bots.value.filter((b) => b.enabled))
const explicitBots = computed(() => enabledBots.value.filter((b) => b.model_id && b.model_id !== BOT_MODEL_AUTO).length)
const autoBots = computed(() => enabledBots.value.length - explicitBots.value)
const failureResults = computed(() => Object.values(testResults).filter((r) => !r.ok))

function syncBotDrafts() {
  for (const b of bots.value) {
    botDrafts[b.id] = { model_id: b.model_id || BOT_MODEL_AUTO, thinking: b.thinking || '' }
  }
}

async function loadAll() {
  loading.value = true
  loadError.value = ''
  try {
    const [cat, botRes] = await Promise.all([
      listModels(),
      listBots().catch(() => ({ bots: [] as BotSpec[], count: 0 })),
    ])
    catalog.value = cat
    bots.value = botRes.bots || []
    const liveIDs = new Set(cat.models.map((m) => m.id))
    for (const id of Object.keys(testResults)) {
      if (!liveIDs.has(id)) delete testResults[id]
    }
    syncBotDrafts()
  } catch (e) {
    loadError.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

function thinkingOptions(modelId?: string): string[] {
  const entry = models.value.find((m) => m.id === modelId)
  const declared = (entry?.thinking_levels || []).filter((t) => DEFAULT_THINKING.includes(t))
  return declared.length ? declared : DEFAULT_THINKING
}
function botUsersOf(modelId: string): string[] {
  return bots.value.filter((b) => b.model_id === modelId).map((b) => b.name)
}
function fmtTokens(n?: number): string {
  if (!n) return '默认'
  if (n >= 1000000) return `${Math.round(n / 100000) / 10}M`
  if (n >= 1000) return `${Math.round(n / 1024)}K`
  return String(n)
}
function resultLabel(r: ModelTestResult): string {
  if (r.ok) return `可用 · ${r.latency_ms}ms`
  return ERROR_KIND_LABEL[r.error_kind || 'unknown'] || '不可用'
}

async function runTest(modelId: string) {
  if (!modelId || testing[modelId]) return
  testing[modelId] = true
  try {
    testResults[modelId] = await testModel(modelId)
  } catch (e) {
    testResults[modelId] = {
      model_id: modelId,
      ok: false,
      latency_ms: 0,
      error: e instanceof Error ? e.message : String(e),
      error_kind: 'unknown',
      hint: '接口请求失败：确认后端已启动，或查看服务日志。',
    }
  } finally {
    testing[modelId] = false
  }
}

async function runTestAll() {
  if (testingAll.value || !models.value.length) return
  testingAll.value = true
  testProgress.value = { done: 0, total: models.value.length }
  for (const m of models.value) {
    await runTest(m.id)
    testProgress.value.done++
  }
  testingAll.value = false
  const failed = failureResults.value.length
  if (failed) ElMessage.warning(`${failed} 个模型不可用，详见顶部失败清单`)
  else ElMessage.success('全部模型连接正常')
}

async function onSaveBot(bot: BotSpec) {
  const draft = botDrafts[bot.id]
  if (!draft || botBusy[bot.id]) return
  botBusy[bot.id] = true
  botErrors[bot.id] = ''
  try {
    const res = await updateBotModel(bot, draft.model_id, draft.thinking)
    const idx = bots.value.findIndex((b) => b.id === bot.id)
    if (idx >= 0) bots.value[idx] = res.bot
    ElMessage.success(`${bot.name} 的模型已更新`)
  } catch (e) {
    botErrors[bot.id] = e instanceof Error ? e.message : String(e)
    ElMessage.error(`${bot.name} 保存失败：${botErrors[bot.id]}`)
  } finally {
    botBusy[bot.id] = false
  }
}

function openAddModel() {
  editingModel.value = null
  modelDialogVisible.value = true
}
function openEditModel(m: ModelEntryView) {
  editingModel.value = m
  modelDialogVisible.value = true
}
async function onDeleteModel(m: ModelEntryView) {
  try {
    await ElMessageBox.confirm(
      `确认删除模型 ${m.id}？删除后无法恢复。实例覆盖或最后一条模型仍会拒绝；` +
      `Bot 引用会自动改为「自动（跟随默认）」，下次派发生效。`,
      '删除模型',
      { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  try {
    const affectedBots = botUsersOf(m.id)
    await deleteModel(m.id)
    delete testResults[m.id]
    ElMessage.success(affectedBots.length
      ? `已删除 ${m.id}；${affectedBots.length} 个 Bot 已改为自动跟随默认`
      : `已删除 ${m.id}`)
    await loadAll()
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : String(e))
  }
}

async function onSaveModel(req: AddModelRequest) {
  modelSaving.value = true
  try {
    if (editingModel.value) {
      await updateModel(editingModel.value.id, req)
      delete testResults[editingModel.value.id]
      ElMessage.success(`已保存 ${editingModel.value.id}（下一次调用生效）`)
    } else {
      const res = await addModel(req)
      ElMessage.success(`已新增 ${res.id}`)
    }
    modelDialogVisible.value = false
    await loadAll()
  } catch (e) {
    ElMessage.error('保存模型失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    modelSaving.value = false
  }
}

onMounted(loadAll)
</script>

<template>
  <div class="text-ink">
    <div class="max-w-6xl space-y-4">
      <!-- 概览头 -->
      <div class="bg-card border border-line rounded-card p-5">
        <div class="flex items-start justify-between gap-4 flex-wrap">
          <div class="min-w-0">
            <h2 class="text-base font-semibold tracking-tight">模型配置</h2>
            <p class="text-xs text-ink-3 mt-1 leading-5">
              测连接 → 给每个 Bot 指定模型。模型不可用时先看这里，不用改配置文件。
              Bot 未单独指定时跟随路由默认；模型删除时相关 Bot 自动回到「自动（跟随默认）」，下次派发重新取模型。
              模型与分配已存入数据库（PostgreSQL）；旧 <span class="font-mono">models.json</span> 只在升级后首次启动导入一次。
            </p>
          </div>
          <div class="flex items-center gap-2 shrink-0">
            <el-button size="small" :loading="testingAll" :disabled="!models.length" @click="runTestAll">
              {{ testingAll ? `测试中 ${testProgress.done}/${testProgress.total}` : '测试全部' }}
            </el-button>
            <el-button size="small" type="primary" @click="openAddModel">＋ 新增模型</el-button>
          </div>
        </div>
        <div class="flex items-center gap-4 mt-3 text-xs text-ink-2 flex-wrap">
          <span>模型 <b class="text-ink">{{ models.length }}</b></span>
          <span>Bot <b class="text-ink">{{ enabledBots.length }}</b></span>
          <span>单独指定 <b class="text-ink">{{ explicitBots }}</b></span>
          <span>跟随默认 <b class="text-ink">{{ autoBots }}</b></span>
          <span v-if="failureResults.length" class="text-danger">最近测试失败 <b>{{ failureResults.length }}</b></span>
        </div>
      </div>

      <div v-if="loadError" class="bg-danger-soft border border-danger rounded-card px-4 py-3 text-xs text-danger">
        模型目录加载失败：{{ loadError }}
        <el-button link type="primary" size="small" class="ml-2" @click="loadAll">重试</el-button>
      </div>

      <!-- 失败清单：比表格里的一个红点更能告诉用户"该改哪里" -->
      <div v-if="failureResults.length" class="bg-danger-soft border border-danger rounded-card p-4">
        <div class="text-sm font-semibold text-danger mb-2">最近一次测试失败</div>
        <div class="space-y-2">
          <div v-for="r in failureResults" :key="r.model_id" class="text-xs leading-5">
            <span class="font-mono text-danger">{{ r.model_id }}</span>
            <span class="ml-2 text-ink-2">{{ ERROR_KIND_LABEL[r.error_kind || 'unknown'] || '不可用' }}</span>
            <div class="text-ink-2 break-all">{{ r.error }}</div>
            <div v-if="r.hint" class="text-amber-600 dark:text-amber-400">{{ r.hint }}</div>
          </div>
        </div>
      </div>

      <el-tabs v-model="activeTab" class="model-tabs">
        <!-- 模型清单 -->
        <el-tab-pane label="模型清单" name="models">
          <div class="bg-card border border-line rounded-card overflow-hidden">
            <div class="overflow-x-auto">
              <div class="min-w-[900px]">
                <div class="model-grid model-grid-head">
                  <span>模型</span><span>连接</span><span>端点</span><span>能力</span><span>使用 Bot</span><span>状态</span><span>操作</span>
                </div>
                <div v-for="m in models" :key="m.id" class="model-grid model-grid-row">
                  <div class="min-w-0">
                    <div class="text-sm font-medium truncate">{{ m.name || m.id }}</div>
                    <div class="text-[11px] text-ink-3 font-mono truncate">{{ m.id }}</div>
                  </div>
                  <div class="min-w-0 text-xs">
                    <div class="truncate">{{ m.provider }}</div>
                    <div class="text-ink-3 font-mono truncate">{{ m.model }}</div>
                  </div>
                  <div class="min-w-0 text-[11px] text-ink-3 font-mono truncate" :title="m.base_url">{{ m.base_url || '默认端点' }}</div>
                  <div class="text-[11px] text-ink-3 leading-5">
                    <div>上下文 {{ fmtTokens(m.context_window) }}</div>
                    <div>输出 {{ fmtTokens(m.max_output_tokens) }}</div>
                  </div>
                  <div class="text-[11px] leading-5">
                    <div v-if="botUsersOf(m.id).length" class="text-ink-2">{{ botUsersOf(m.id).join('、') }}</div>
                    <div v-else class="text-ink-3">未被 Bot 使用</div>
                  </div>
                  <div>
                    <el-tag v-if="testing[m.id]" size="small" type="info">测试中…</el-tag>
                    <el-tooltip v-else-if="testResults[m.id]" :content="testResults[m.id].error || resultLabel(testResults[m.id])" placement="top">
                      <el-tag size="small" :type="testResults[m.id].ok ? 'success' : 'danger'">{{ resultLabel(testResults[m.id]) }}</el-tag>
                    </el-tooltip>
                    <el-tag v-else size="small" type="info">未检测</el-tag>
                  </div>
                  <div class="flex items-center gap-1">
                    <el-button link type="primary" size="small" :loading="testing[m.id]" @click="runTest(m.id)">测试</el-button>
                    <el-button link size="small" @click="openEditModel(m)">编辑</el-button>
                    <el-button link type="danger" size="small" @click="onDeleteModel(m)">删除</el-button>
                  </div>
                </div>
                <div v-if="!models.length && !loading" class="py-10 text-center text-sm text-ink-3">
                  模型注册表为空。点右上角「＋ 新增模型」配置第一个模型，然后到「Bot 分配」给 Bot 选模型。
                </div>
              </div>
            </div>
            <div class="px-4 py-2 text-[11px] text-ink-3 border-t border-line">
              「测试」只做一次最小调用（约 20s 超时），不写绑定；测试全部会逐个跑，慢是正常的。
            </div>
          </div>
        </el-tab-pane>

        <!-- Bot / Worker 模型 -->
        <el-tab-pane label="Bot 分配" name="bots">
          <div class="bg-card border border-line rounded-card p-4">
            <p class="text-xs text-ink-3 leading-5 mb-3">
              这里改的是每个 Bot 自己的模型。选「自动（跟随默认）」=继承路由默认；
              模型被删除时相关 Bot 会自动回到这一档，下次派发由路由重新取模型。
              模型坏掉导致 Worker 派工失败时，先在这里把它切到可用模型。
            </p>
            <div v-for="b in enabledBots" :key="b.id" class="bot-row">
              <div class="min-w-0">
                <div class="text-sm font-medium truncate">{{ b.name }}</div>
                <div class="text-[11px] text-ink-3 font-mono truncate">{{ b.id }}<span v-if="b.builtin" class="ml-1">· 预置</span></div>
              </div>
              <el-select v-model="botDrafts[b.id].model_id" size="small" filterable clearable class="bot-model-select"
                         :disabled="!!botBusy[b.id]" placeholder="跟随默认"
                         @clear="botDrafts[b.id].model_id = BOT_MODEL_AUTO">
                <el-option :value="BOT_MODEL_AUTO" label="自动（跟随默认）" />
                <el-option v-for="m in models" :key="m.id" :value="m.id" :label="`${m.id} · ${m.provider}/${m.model}`" />
              </el-select>
              <el-select v-model="botDrafts[b.id].thinking" size="small" class="bot-thinking-select" :disabled="!!botBusy[b.id]" placeholder="跟随">
                <el-option value="" label="跟随" />
                <el-option v-for="t in thinkingOptions(botDrafts[b.id].model_id)" :key="t" :value="t" :label="t" />
              </el-select>
              <el-button size="small" :loading="botBusy[b.id]" @click="onSaveBot(b)">保存</el-button>
              <div v-if="botErrors[b.id]" class="bot-error">{{ botErrors[b.id] }}</div>
            </div>
            <div v-if="!enabledBots.length && !loading" class="py-8 text-center text-sm text-ink-3">
              没有启用中的 Bot。先到「花名册」创建或启用一个 Worker。
            </div>
          </div>
        </el-tab-pane>
      </el-tabs>
    </div>

    <ModelConfigDialog
      v-model:visible="modelDialogVisible"
      :model="editingModel"
      :saving="modelSaving"
      @save="onSaveModel"
    />
  </div>
</template>

<style scoped>
.model-tabs :deep(.el-tabs__header) { margin-bottom: 12px; }
.model-grid {
  display: grid;
  grid-template-columns: minmax(150px, 1.4fr) minmax(120px, 1fr) minmax(150px, 1.2fr) 92px minmax(110px, 0.9fr) 118px 108px;
  gap: 12px;
  align-items: center;
  padding: 9px 16px;
}
.model-grid-head {
  font-size: 11px;
  color: var(--bma-text-3);
  border-bottom: 1px solid var(--bma-border);
  background: var(--bma-sunken);
}
.model-grid-row { border-bottom: 1px solid var(--bma-border); }
.model-grid-row:last-child { border-bottom: none; }
.model-grid-row:hover { background: var(--bma-hover); }
.bot-row {
  display: grid;
  grid-template-columns: minmax(170px, 1.4fr) minmax(180px, 1.3fr) 100px auto;
  gap: 10px;
  align-items: center;
  padding: 10px 0;
  border-bottom: 1px solid var(--bma-border);
}
.bot-row:last-child { border-bottom: none; }
.bot-model-select { width: 100%; }
.bot-thinking-select { width: 100%; }
.bot-error { grid-column: 1 / -1; color: var(--bma-danger); font-size: 11px; word-break: break-all; }
@media (max-width: 760px) {
  .bot-row { grid-template-columns: 1fr; }
}
</style>
