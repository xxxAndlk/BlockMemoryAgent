<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  listPlugins, enablePlugin, disablePlugin, reloadPlugins,
  fetchDockerReport, cleanupDocker, startDocker,
  type PluginInfo, type DockerReport,
} from '@/api/plugins'
import PageHead from '@/components/PageHead.vue'

const router = useRouter()
const plugins = ref<PluginInfo[]>([])
const loading = ref(false)
const mutating = ref<string | null>(null)
const keyword = ref('')
const tab = ref<'all' | 'enabled' | 'disabled' | 'auth'>('all')
const selectedId = ref('')

const TAB_OPTIONS = [
  { key: 'all', label: '全部' },
  { key: 'enabled', label: '已启用' },
  { key: 'disabled', label: '未启用' },
  { key: 'auth', label: '需授权' },
] as const

function needsAuth(p: PluginInfo): boolean {
  return !!p.missing_env?.length || !!p.last_error
}

function matchTab(p: PluginInfo, key: typeof tab.value): boolean {
  if (key === 'enabled') return p.enabled
  if (key === 'disabled') return !p.enabled
  if (key === 'auth') return p.enabled && needsAuth(p)
  return true
}

const counts = computed(() => {
  const c: Record<string, number> = { all: plugins.value.length }
  for (const o of TAB_OPTIONS) {
    if (o.key === 'all') continue
    c[o.key] = plugins.value.filter((p) => matchTab(p, o.key)).length
  }
  return c
})

const shown = computed(() => {
  const k = keyword.value.trim().toLowerCase()
  return plugins.value.filter((p) => {
    if (!matchTab(p, tab.value)) return false
    if (!k) return true
    return `${p.id} ${p.name || ''} ${p.description || ''}`.toLowerCase().includes(k)
  })
})

const current = computed(() => plugins.value.find((p) => p.id === selectedId.value) || null)

function openPlugin(p: PluginInfo) {
  selectedId.value = p.id
}

function sourceLabel(p: PluginInfo): string {
  return kindBadge(p).label
}

function statusLabel(p: PluginInfo): string {
  if (!p.enabled) return '已停用'
  if (needsAuth(p)) return '需授权'
  if (p.state === 'running' || p.state === 'enabled') return '就绪'
  return p.state || '已启用'
}
// docker 依赖自检（镜像/容器状态）+ 清理状态（2026-10-28）。
const docker = ref<DockerReport | null>(null)
const cleaning = ref(false)
// startingDocker：正在拉起 Docker Desktop（引擎没开时用户手动重试）。
const startingDocker = ref(false)

async function load() {
  loading.value = true
  try {
    const res = await listPlugins()
    plugins.value = res.plugins || []
  } catch (e) {
    ElMessage.error('插件列表加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

// 热启用/停用：ReAct 每轮重读工具 Schema，下一轮即生效（无需重启）。
async function toggle(p: PluginInfo) {
  mutating.value = p.id
  try {
    const updated = p.enabled ? await disablePlugin(p.id) : await enablePlugin(p.id)
    const idx = plugins.value.findIndex(x => x.id === p.id)
    if (idx >= 0) plugins.value[idx] = updated
    ElMessage.success(`插件 ${p.id} 已${updated.enabled ? '启用' : '停用'}，下一轮对话生效`)
  } catch (e) {
    ElMessage.error('操作失败：' + (e instanceof Error ? e.message : String(e)))
    load()
  } finally {
    mutating.value = null
  }
}

async function handleReload() {
  loading.value = true
  try {
    const res = await reloadPlugins()
    plugins.value = res.plugins || []
    ElMessage.success('插件配置已重载')
  } catch (e) {
    ElMessage.error('重载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

// kind 徽标色系：mcp / service / bundle / process 四种形态一眼区分。
function kindBadge(p: PluginInfo) {
  const map: Record<string, { label: string; cls: string }> = {
    mcp: { label: 'MCP', cls: 'kind-mcp' },
    service: { label: 'Service', cls: 'kind-service' },
    bundle: { label: 'Bundle', cls: 'kind-bundle' },
    process: { label: '进程', cls: 'kind-process' },
  }
  const hit = map[p.kind]
  return hit || { label: p.kind, cls: 'kind-other' }
}

onMounted(() => {
  load()
  loadDocker()
})

// loadDocker 拉取 docker 自检（只读）：docker 不可用/缺镜像/残留容器都只提示不阻塞。
async function loadDocker() {
  try {
    docker.value = await fetchDockerReport()
  } catch {
    // 自检失败不影响插件页主功能（旧版后端/插件管理器未接线）。
    docker.value = null
  }
}

// 容器计数：keeper 每换一个工作目录就多一套，页面上直接可见"有没有攒着"。
function dockerContainerCount(state?: string) {
  const list = docker.value?.containers || []
  return state ? list.filter(c => c.state === state).length : list.length
}

// dockerOk 与后端 DockerReport.Healthy 同口径：无 docker 依赖时 docker 缺失不算问题。
const dockerOk = computed(() => {
  const d = docker.value
  if (!d) return true
  if (!d.available) return !d.required
  return !d.missing_images?.length && !d.stopped_containers?.length
})

// handleCleanup 清理 docker 残留：只删已停止的插件容器 + 悬空镜像（启动时也自动跑这套）。
// 运行中的 keeper 不动（可能被其他 BMA 实例（tui/server 多开）使用）。
async function handleCleanup() {
  const stopped = docker.value?.stopped_containers?.length || 0
  const running = dockerContainerCount('running')
  try {
    await ElMessageBox.confirm(
      `将删除：已停止的 bma-plugin-* 容器（当前 ${stopped} 个）+ 悬空镜像。\n` +
      `运行中的 ${running} 个容器会保留（可能被其他 BMA 实例使用）。`,
      '清理 Docker 残留',
      { confirmButtonText: '清理', cancelButtonText: '取消', type: 'warning' },
    )
  } catch {
    return
  }
  await runCleanup(false)
}

// handleCleanupAll 连运行中的 keeper 一起删（释放内存；会掐断在途 MCP 会话，
// 下一次调用自动重建容器）。仅用于换镜像/确实要释放资源时。
async function handleCleanupAll() {
  const running = dockerContainerCount('running')
  try {
    await ElMessageBox.confirm(
      `将删除全部 bma-plugin-* 容器（含运行中 ${running} 个）与悬空镜像。\n` +
      `运行中的会话会被掐断（下一次工具调用自动重建容器）。`,
      '全部清理（含运行中）',
      { confirmButtonText: '全部清理', cancelButtonText: '取消', type: 'warning' },
    )
  } catch {
    return
  }
  await runCleanup(true)
}

async function runCleanup(all: boolean) {
  cleaning.value = true
  try {
    const res = await cleanupDocker(all)
    docker.value = res.docker
    const removed = res.cleanup?.removed_containers?.length || 0
    const pruned = res.cleanup?.pruned_images || 0
    ElMessage.success(`清理完成：删除容器 ${removed} 个、悬空镜像 ${pruned} 个${res.cleanup?.reclaimed ? `（回收 ${res.cleanup.reclaimed}）` : ''}`)
  } catch (e) {
    ElMessage.error('清理失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    cleaning.value = false
    loadDocker()
  }
}

// handleStartDocker 拉起 Docker 引擎（引擎没开导致容器类插件降级时的重试入口）。
// 后端最多尝试 3 次拉起 Docker Desktop 并等引擎就绪；成功后自动重载插件。
async function handleStartDocker() {
  startingDocker.value = true
  try {
    const res = await startDocker()
    docker.value = res.docker
    if (res.status === 'started') {
      ElMessage.success('Docker 已就绪，容器类插件已重新加载')
      await load()
    } else {
      ElMessage.warning('Docker 仍未就绪：' + (res.error || '未知原因'))
    }
  } catch (e) {
    ElMessage.error('启动 Docker 失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    startingDocker.value = false
  }
}
</script>

<template>
  <div class="wb-bleed min-h-0 overflow-y-auto bg-page p-5 text-ink">
    <PageHead
      title="插件"
      desc="外部能力接入 · 关掉后 Worker 立即不可调用"
    >
      <template #actions>
        <button type="button" class="wb-btn-ghost" @click="router.push('/external-agents')">
          <el-icon><Promotion /></el-icon>外部 Agent
        </button>
        <button type="button" class="wb-btn-ghost" :disabled="loading" @click="handleReload">
          <el-icon :class="{ 'animate-spin': loading }"><Refresh /></el-icon>重载配置
        </button>
      </template>
    </PageHead>

    <!-- Docker 依赖自检条：只提示不阻塞；失败时给「启动 Docker」 -->
    <div v-if="docker" class="mb-3 flex flex-wrap items-center gap-x-3 gap-y-1 rounded-sm border px-3 py-2 text-[11.5px] leading-5"
         :class="dockerOk ? 'border-line bg-card text-ink-2' : 'border-warning/40 bg-warning-soft text-warning'">
      <template v-if="docker.available">
        <span class="font-mono">Docker {{ docker.version }}</span>
        <span class="opacity-40">|</span>
        <span>bma 容器 {{ dockerContainerCount() }} 个（运行 {{ dockerContainerCount('running') }}）</span>
        <span v-if="docker.missing_images?.length">· 缺镜像：<span class="font-mono">{{ docker.missing_images.join('、') }}</span></span>
        <span v-if="docker.stopped_containers?.length">· 残留停止容器 {{ docker.stopped_containers.length }} 个</span>
        <button type="button" class="underline underline-offset-2 hover:opacity-80" @click="handleCleanup">清理残留</button>
        <button v-if="dockerContainerCount('running') > 0" type="button" class="underline underline-offset-2 hover:opacity-80" @click="handleCleanupAll">全部清理（含运行中）</button>
      </template>
      <template v-else>
        <span>Docker 不可达：{{ docker.error }}</span>
        <span v-if="docker.required">；容器类插件（ui_design / ui_preview / computer_use）不可用</span>
        <button type="button" class="ml-auto underline underline-offset-2 hover:opacity-80 disabled:opacity-50"
                :disabled="startingDocker" @click="handleStartDocker">
          {{ startingDocker ? '正在启动 Docker …' : '启动 Docker' }}
        </button>
      </template>
    </div>

    <div class="mb-3 flex flex-wrap items-center gap-3">
      <div class="w-[300px] max-w-full">
        <el-input v-model="keyword" clearable placeholder="搜索插件">
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
      </div>
      <div class="wb-seg">
        <button v-for="o in TAB_OPTIONS" :key="o.key" type="button" class="wb-seg-item"
                :class="{ 'wb-seg-item-on': tab === o.key }" @click="tab = o.key">
          {{ o.label }} <span class="wb-seg-count">{{ counts[o.key] }}</span>
        </button>
      </div>
      <div class="ml-auto text-xs text-ink-3 tabular-nums">共 {{ shown.length }} 个 · {{ counts.enabled }} 个已启用</div>
    </div>

    <section class="wb-panel overflow-hidden" v-loading="loading">
      <div class="overflow-x-auto">
        <table class="wb-table min-w-[900px]">
          <colgroup>
            <col style="width: 27%" />
            <col style="width: 34%" />
            <col style="width: 11%" />
            <col style="width: 12%" />
            <col style="width: 8%" />
            <col style="width: 8%" />
          </colgroup>
          <thead>
            <tr>
              <th>插件</th>
              <th>提供能力</th>
              <th>来源</th>
              <th>状态</th>
              <th class="wb-table-num">工具</th>
              <th class="text-right">启用</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in shown" :key="p.id" class="cursor-pointer" @click="openPlugin(p)">
              <td>
                <div class="flex min-w-0 items-center gap-2.5">
                  <span class="flex h-7 w-7 shrink-0 items-center justify-center rounded-sm bg-primary-soft text-primary">
                    <el-icon class="text-[14px]"><Connection /></el-icon>
                  </span>
                  <span class="min-w-0">
                    <span class="flex items-center gap-1.5">
                      <span class="truncate font-mono text-[12.5px] font-medium" :title="p.id">{{ p.id }}</span>
                      <span v-if="p.version" class="text-[10.5px] text-ink-3">v{{ p.version }}</span>
                    </span>
                    <span class="mt-0.5 block truncate text-[11px] text-ink-3">{{ p.name || p.id }}</span>
                  </span>
                </div>
              </td>
              <td class="text-[12.5px] text-ink-2">
                <span class="line-clamp-2">{{ p.description || '—' }}</span>
              </td>
              <td>
                <span class="wb-badge" :class="p.kind === 'mcp' ? 'wb-badge-primary' : ''">{{ sourceLabel(p) }}</span>
              </td>
              <td>
                <span class="flex items-center gap-1.5 whitespace-nowrap">
                  <span class="wb-dot" :class="!p.enabled ? '' : needsAuth(p) ? 'wb-dot-warning' : 'wb-dot-success'" />
                  <span class="text-[12px]">{{ statusLabel(p) }}</span>
                </span>
              </td>
              <td class="wb-table-num text-[12px] text-ink-2">{{ p.tools?.length || 0 }}</td>
              <td class="text-right" @click.stop>
                <el-switch :model-value="p.enabled" :loading="mutating === p.id" :disabled="mutating === p.id"
                           @change="() => toggle(p)" />
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="!loading && !shown.length" class="wb-empty">
        <el-icon class="wb-empty-icon"><MagicStick /></el-icon>
        <div class="wb-empty-title">{{ keyword || tab !== 'all' ? '没有匹配的插件' : '暂无已注册插件' }}</div>
        <div>{{ keyword || tab !== 'all' ? '换个关键词或分段试试' : '外部插件包放入 config/plugins.d/ 后点击「重载配置」' }}</div>
      </div>
    </section>

    <div v-if="counts.auth" class="wb-note wb-note-warning mt-3">
      <el-icon class="shrink-0"><WarningFilled /></el-icon>
      <span>{{ counts.auth }} 个插件需要重新授权或处于错误状态，点开行看缺失的环境变量与最近错误。</span>
    </div>
    <div class="wb-note mt-3">
      <el-icon class="shrink-0"><InfoFilled /></el-icon>
      <span>插件热插拔：启停下一轮对话生效，无需重启后端；外部插件包放入 config/plugins.d/ 后点「重载配置」。</span>
    </div>

    <!-- 插件详情抽屉：工具清单、可见角色、错误，不占表格列 -->
    <el-drawer :model-value="!!selectedId" size="560px" :title="current?.id || '插件详情'"
               @update:model-value="(v: boolean) => { if (!v) selectedId = '' }">
      <div v-if="current" class="space-y-4 p-5">
        <div class="flex items-start justify-between gap-3">
          <div class="min-w-0">
            <div class="flex flex-wrap items-center gap-2">
              <span class="text-base font-semibold">{{ current.name || current.id }}</span>
              <span class="wb-badge" :class="current.kind === 'mcp' ? 'wb-badge-primary' : ''">{{ sourceLabel(current) }}</span>
              <span class="wb-badge" :class="current.enabled ? (needsAuth(current) ? 'wb-badge-warning' : 'wb-badge-success') : ''">
                {{ statusLabel(current) }}
              </span>
            </div>
            <p class="mt-2 text-[12.5px] leading-5 text-ink-2">{{ current.description || '—' }}</p>
          </div>
          <el-switch :model-value="current.enabled" :loading="mutating === current.id"
                     :disabled="mutating === current.id" @change="() => toggle(current!)" />
        </div>

        <div v-if="current.id === 'host_computer_use'" class="wb-note wb-note-warning">
          该插件直接操作宿主机 GUI（鼠标/键盘/截屏），与沙箱版 computer_use 不要同时启用。
        </div>

        <div class="grid grid-cols-2 gap-3">
          <div class="wb-kv"><span class="wb-kv-key">来源</span><span class="wb-kv-val">{{ current.kind }}</span></div>
          <div class="wb-kv"><span class="wb-kv-key">版本</span><span class="wb-kv-val font-mono">{{ current.version || '—' }}</span></div>
          <div class="wb-kv"><span class="wb-kv-key">工具数</span><span class="wb-kv-val">{{ current.tools?.length || 0 }}</span></div>
          <div class="wb-kv"><span class="wb-kv-key">状态</span><span class="wb-kv-val">{{ current.state || '—' }}</span></div>
        </div>

        <div v-if="current.roles?.length">
          <div class="mb-1.5 text-[11.5px] text-ink-3">可见角色</div>
          <div class="flex flex-wrap gap-1">
            <span v-for="r in current.roles" :key="r" class="wb-badge">{{ r }}</span>
          </div>
        </div>

        <div>
          <div class="mb-1.5 text-[11.5px] text-ink-3">工具（{{ current.tools?.length || 0 }}）</div>
          <div v-if="current.tools?.length" class="flex flex-wrap gap-1">
            <span v-for="t in current.tools" :key="t" class="wb-badge font-mono">{{ t }}</span>
          </div>
          <div v-else class="text-[12px] text-ink-3">无工具</div>
        </div>

        <div v-if="current.url" class="text-[12px]">
          入口：<a :href="current.url" target="_blank" rel="noreferrer" class="text-primary hover:underline">{{ current.url }}</a>
        </div>
        <div v-if="current.missing_env?.length" class="wb-note wb-note-warning">
          <el-icon><WarningFilled /></el-icon>
          缺失环境变量：<span class="font-mono">{{ current.missing_env.join('、') }}</span>
        </div>
        <div v-if="current.last_error" class="wb-note wb-note-danger">
          <el-icon><WarningFilled /></el-icon>
          最近错误：<span class="break-all">{{ current.last_error }}</span>
        </div>
      </div>
    </el-drawer>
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
