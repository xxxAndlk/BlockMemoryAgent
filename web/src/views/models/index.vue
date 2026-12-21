<script setup lang="ts">
// 模型配置模块（2026-12-19）：模型清单 / 测试连接 / 角色主模型 + 备胎链 / Bot 模型。
//
// 为什么单独一页：此前的模型配置藏在对话栏右下弹层里，模型坏掉时用户第一反应是
// “没法换了”——看不到每个模型的真实连通状态，也没有地方配置降级。这里把
// 1) 测试连接（错误分类 + 可行动提示）
// 2) 角色主模型切换（含探测）
// 3) 角色备胎链（主模型故障时自动降级，保存不依赖主模型可用）
// 4) Worker/Bot 自己的 model_id（它优先于角色绑定，最容易漏）
// 放在同一屏里。
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  addModel,
  deleteModel,
  listModels,
  setRoleFallback,
  switchModel,
  testModel,
  updateModel,
  type AddModelRequest,
  type ModelCatalog,
  type ModelEntryView,
  type ModelTestResult,
  type RoleModelStatus,
} from '@/api/models'
import { BOT_MODEL_AUTO, listBots, updateBotModel, type BotSpec } from '@/api/bots'
import ModelConfigDialog from '@/components/ModelConfigDialog.vue'

type Tab = 'models' | 'roles' | 'bots'
type RoleDraft = { model_id: string; thinking: string; fallback: string[] }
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
const activeTab = ref<Tab>('models')
const catalog = ref<ModelCatalog | null>(null)
const bots = ref<BotSpec[]>([])

const testResults = reactive<Record<string, ModelTestResult>>({})
const testing = reactive<Record<string, boolean>>({})
const testingAll = ref(false)
const testProgress = ref({ done: 0, total: 0 })

const roleDrafts = reactive<Record<string, RoleDraft>>({})
const roleBusy = reactive<Record<string, boolean>>({})
const roleErrors = reactive<Record<string, string>>({})
const botDrafts = reactive<Record<string, BotDraft>>({})
const botBusy = reactive<Record<string, boolean>>({})
const botErrors = reactive<Record<string, string>>({})

const modelDialogVisible = ref(false)
const editingModel = ref<ModelEntryView | null>(null)
const modelSaving = ref(false)

const models = computed(() => catalog.value?.models ?? [])
const roles = computed(() => catalog.value?.roles ?? [])
const enabledBots = computed(() => bots.value.filter((b) => b.enabled))
const failureResults = computed(() => Object.values(testResults).filter((r) => !r.ok))
const fallbackRoleCount = computed(() => roles.value.filter((r) => (r.fallback?.length ?? 0) > 0).length)

function syncRoleDrafts() {
  for (const r of roles.value) {
    roleDrafts[r.role_id] = {
      model_id: r.model_id || '',
      thinking: r.bound ? r.thinking || '' : '',
      fallback: [...(r.fallback || [])],
    }
  }
}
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
    syncRoleDrafts()
    syncBotDrafts()
  } catch (e) {
    loadError.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

function modelsForRole(roleId: string): ModelEntryView[] {
  return models.value.filter((m) => !m.selectable_roles?.length || m.selectable_roles.includes(roleId))
}
function thinkingOptions(modelId?: string): string[] {
  const entry = models.value.find((m) => m.id === modelId)
  const declared = (entry?.thinking_levels || []).filter((t) => DEFAULT_THINKING.includes(t))
  return declared.length ? declared : DEFAULT_THINKING
}
function fallbackOptions(roleId: string): ModelEntryView[] {
  const primary = roleDrafts[roleId]?.model_id || ''
  return modelsForRole(roleId).filter((m) => m.id !== primary)
}
function boundRolesOf(modelId: string): string[] {
  return roles.value.filter((r) => r.bound && r.model_id === modelId).map((r) => r.role_id)
}
function followRolesOf(modelId: string): string[] {
  return roles.value.filter((r) => !r.bound && r.model_id === modelId).map((r) => r.role_id)
}
function fallbackRolesOf(modelId: string): string[] {
  return roles.value.filter((r) => (r.fallback || []).includes(modelId)).map((r) => r.role_id)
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

async function runTest(modelId: string, role = '') {
  if (!modelId || testing[modelId]) return
  testing[modelId] = true
  try {
    testResults[modelId] = await testModel(modelId, role)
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
    await runTest(m.id, 'domain')
    testProgress.value.done++
  }
  testingAll.value = false
  const failed = failureResults.value.length
  if (failed) ElMessage.warning(`${failed} 个模型不可用，详见顶部失败清单`)
  else ElMessage.success('全部模型连接正常')
}

async function refreshCatalog() {
  try {
    catalog.value = await listModels()
    syncRoleDrafts()
  } catch (e) {
    ElMessage.error('刷新模型目录失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function onSwitchPrimary(role: RoleModelStatus) {
  const draft = roleDrafts[role.role_id]
  if (!draft?.model_id || roleBusy[role.role_id]) return
  roleBusy[role.role_id] = true
  roleErrors[role.role_id] = ''
  try {
    const resp = await switchModel(role.role_id, draft.model_id, draft.thinking)
    ElMessage.success(`${role.role_id} 已切换为 ${resp.provider}/${resp.model}`)
    await refreshCatalog()
  } catch (e) {
    roleErrors[role.role_id] = e instanceof Error ? e.message : String(e)
    ElMessage.error(`${role.role_id} 切换失败：${roleErrors[role.role_id]}`)
    await refreshCatalog()
  } finally {
    roleBusy[role.role_id] = false
  }
}

async function onSaveFallback(role: RoleModelStatus) {
  const draft = roleDrafts[role.role_id]
  if (!draft || roleBusy[role.role_id]) return
  if (draft.model_id && role.model_id && draft.model_id !== role.model_id) {
    ElMessage.warning('主模型选择还没应用：请先点「应用主模型」，再保存备胎')
    return
  }
  roleBusy[role.role_id] = true
  roleErrors[role.role_id] = ''
  try {
    await setRoleFallback(role.role_id, draft.fallback)
    ElMessage.success(draft.fallback.length ? `已保存 ${draft.fallback.length} 个备胎` : '已清空备胎链')
    await refreshCatalog()
  } catch (e) {
    roleErrors[role.role_id] = e instanceof Error ? e.message : String(e)
    ElMessage.error(`${role.role_id} 备胎保存失败：${roleErrors[role.role_id]}`)
  } finally {
    roleBusy[role.role_id] = false
  }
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
      `确认删除模型 ${m.id}？删除后无法恢复。角色主模型/实例覆盖仍会拒绝并列出引用；` +
      `Bot 引用会自动改为「自动（跟随 domain）」，下次派发生效。`,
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
      ? `已删除 ${m.id}；${affectedBots.length} 个 Bot 已改为自动跟随 domain`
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
      ElMessage.success(`已保存 ${editingModel.value.id}（绑定该条目的角色下一次调用生效）`)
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
              测连接 → 切角色主模型 → 配降级备胎。模型不可用时先看这里，不用改配置文件。
              Worker 自己的 <span class="font-mono">model_id</span> 优先于角色绑定；模型删除时相关 Worker 自动回到「跟随 domain」，下次派发重新取模型。
              模型与绑定已存入数据库（PostgreSQL）；旧 <span class="font-mono">models.json</span> 只在升级后首次启动导入一次。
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
          <span>可切换角色 <b class="text-ink">{{ roles.length }}</b></span>
          <span>已配备胎角色 <b class="text-ink">{{ fallbackRoleCount }}</b></span>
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
                  <span>模型</span><span>连接</span><span>端点</span><span>能力</span><span>绑定</span><span>状态</span><span>操作</span>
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
                    <div v-if="boundRolesOf(m.id).length" class="text-ink-2">绑定：{{ boundRolesOf(m.id).join(', ') }}</div>
                    <div v-if="followRolesOf(m.id).length" class="text-ink-3">跟随：{{ followRolesOf(m.id).join(', ') }}</div>
                    <div v-if="fallbackRolesOf(m.id).length" class="text-ink-3">备：{{ fallbackRolesOf(m.id).join(', ') }}</div>
                    <div v-if="botUsersOf(m.id).length" class="text-ink-3">Bot：{{ botUsersOf(m.id).join(', ') }}</div>
                    <div v-if="!boundRolesOf(m.id).length && !followRolesOf(m.id).length && !fallbackRolesOf(m.id).length && !botUsersOf(m.id).length" class="text-ink-3">未绑定</div>
                  </div>
                  <div>
                    <el-tag v-if="testing[m.id]" size="small" type="info">测试中…</el-tag>
                    <el-tooltip v-else-if="testResults[m.id]" :content="testResults[m.id].error || resultLabel(testResults[m.id])" placement="top">
                      <el-tag size="small" :type="testResults[m.id].ok ? 'success' : 'danger'">{{ resultLabel(testResults[m.id]) }}</el-tag>
                    </el-tooltip>
                    <el-tag v-else size="small" type="info">未检测</el-tag>
                  </div>
                  <div class="flex items-center gap-1">
                    <el-button link type="primary" size="small" :loading="testing[m.id]" @click="runTest(m.id, 'domain')">测试</el-button>
                    <el-button link size="small" @click="openEditModel(m)">编辑</el-button>
                    <el-button link type="danger" size="small" @click="onDeleteModel(m)">删除</el-button>
                  </div>
                </div>
                <div v-if="!models.length && !loading" class="py-10 text-center text-sm text-ink-3">
                  模型注册表为空。点右上角「＋ 新增模型」配置第一个模型；新增后会自动承担未绑定的角色。
                </div>
              </div>
            </div>
            <div class="px-4 py-2 text-[11px] text-ink-3 border-t border-line">
              「测试」只做一次最小调用（约 20s 超时），不写绑定；测试全部会逐个跑，慢是正常的。
            </div>
          </div>
        </el-tab-pane>

        <!-- 角色绑定与备胎 -->
        <el-tab-pane label="角色绑定" name="roles">
          <div class="bg-card border border-line rounded-card p-4 space-y-3">
            <p class="text-xs text-ink-3 leading-5">
              主模型切换会做连通性探测（失败保持原绑定）；备胎链保存不探测主模型——主模型已经坏掉时也能先配好降级。
              会话里手动选过「本会话模型」的，仍以会话选择优先；会话右下角可改回「跟随全局」。
            </p>
            <div v-for="r in roles" :key="r.role_id" class="role-card">
              <div class="flex items-center gap-2 flex-wrap">
                <span class="font-mono text-sm font-medium">{{ r.role_id }}</span>
                <el-tag size="small" :type="r.bound ? 'success' : 'info'">{{ r.bound ? '已绑定' : '跟随/引用' }}</el-tag>
                <span class="text-[11px] text-ink-3">{{ r.provider || '-' }}/{{ r.model || '-' }}</span>
              </div>

              <div class="role-grid mt-2">
                <div>
                  <div class="text-[11px] text-ink-2 mb-1">主模型</div>
                  <el-select v-model="roleDrafts[r.role_id].model_id" size="small" class="w-full" filterable
                             :disabled="!!roleBusy[r.role_id]" placeholder="选择模型">
                    <el-option v-for="m in modelsForRole(r.role_id)" :key="m.id" :value="m.id" :label="`${m.id} · ${m.provider}/${m.model}`" />
                  </el-select>
                </div>
                <div>
                  <div class="text-[11px] text-ink-2 mb-1">思考强度</div>
                  <el-select v-model="roleDrafts[r.role_id].thinking" size="small" class="w-full" :disabled="!!roleBusy[r.role_id]" placeholder="跟随角色默认">
                    <el-option value="" label="跟随角色默认" />
                    <el-option v-for="t in thinkingOptions(roleDrafts[r.role_id].model_id)" :key="t" :value="t" :label="t" />
                  </el-select>
                </div>
                <div class="flex items-end gap-1">
                  <el-button size="small" type="primary" :loading="roleBusy[r.role_id]" :disabled="!roleDrafts[r.role_id].model_id" @click="onSwitchPrimary(r)">
                    应用主模型
                  </el-button>
                  <el-button size="small" :loading="testing[roleDrafts[r.role_id].model_id]" :disabled="!roleDrafts[r.role_id].model_id"
                             @click="runTest(roleDrafts[r.role_id].model_id, r.role_id)">测试</el-button>
                </div>
              </div>

              <div class="mt-2">
                <div class="flex items-center justify-between gap-2 flex-wrap">
                  <div class="text-[11px] text-ink-2">备胎链 <span class="text-ink-3">（按顺序降级，最多 3 个；主模型失败时自动接管）</span></div>
                  <el-button link type="primary" size="small" :loading="roleBusy[r.role_id]" @click="onSaveFallback(r)">保存备胎</el-button>
                </div>
                <el-select v-model="roleDrafts[r.role_id].fallback" multiple filterable collapse-tags collapse-tags-tooltip
                           :multiple-limit="3" size="small" class="w-full mt-1" :disabled="!!roleBusy[r.role_id]"
                           placeholder="不配置 = 主模型故障时直接报错">
                  <el-option v-for="m in fallbackOptions(r.role_id)" :key="m.id" :value="m.id" :label="`${m.id} · ${m.provider}/${m.model}`" />
                </el-select>
                <div v-if="roleDrafts[r.role_id].fallback.length" class="mt-1 text-[11px] text-ink-3">
                  降级顺序：{{ roleDrafts[r.role_id].fallback.join(' → ') }}
                </div>
                <div v-else class="mt-1 text-[11px] text-amber-600 dark:text-amber-400">
                  未配置备胎：主模型不可用时，本角色会直接失败。
                </div>
              </div>
              <div v-if="roleErrors[r.role_id]" class="mt-2 text-[11px] text-danger break-all">{{ roleErrors[r.role_id] }}</div>
            </div>
            <div v-if="!roles.length && !loading" class="py-8 text-center text-sm text-ink-3">模型目录不可用，无法列出可切换角色。</div>
          </div>
        </el-tab-pane>

        <!-- Bot / Worker 模型 -->
        <el-tab-pane label="Bot 模型" name="bots">
          <div class="bg-card border border-line rounded-card p-4">
            <p class="text-xs text-ink-3 leading-5 mb-3">
              这里改的是 Worker 自己的模型，优先级高于角色绑定。选「自动（跟随 domain）」=继承 domain；
              模型被删除时相关 Worker 会自动回到这一档，下次派发由路由/角色重新取模型。
              自动降级继承 domain 的备胎链；模型坏掉导致 Worker 派工失败时，先在这里把它切到可用模型。
            </p>
            <div v-for="b in enabledBots" :key="b.id" class="bot-row">
              <div class="min-w-0">
                <div class="text-sm font-medium truncate">{{ b.name }}</div>
                <div class="text-[11px] text-ink-3 font-mono truncate">{{ b.id }}<span v-if="b.builtin" class="ml-1">· 预置</span></div>
              </div>
              <el-select v-model="botDrafts[b.id].model_id" size="small" filterable clearable class="bot-model-select"
                         :disabled="!!botBusy[b.id]" placeholder="跟随 domain"
                         @clear="botDrafts[b.id].model_id = BOT_MODEL_AUTO">
                <el-option :value="BOT_MODEL_AUTO" label="自动（跟随 domain）" />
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
      :roles="roles"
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
.role-card {
  border: 1px solid var(--bma-border);
  border-radius: 10px;
  padding: 12px;
}
.role-grid {
  display: grid;
  grid-template-columns: minmax(180px, 1.5fr) minmax(120px, 0.8fr) auto;
  gap: 10px;
  align-items: end;
}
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
  .role-grid { grid-template-columns: 1fr; }
  .bot-row { grid-template-columns: 1fr; }
}
</style>
