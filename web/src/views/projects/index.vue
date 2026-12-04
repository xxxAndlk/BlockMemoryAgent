<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import type { SessionSummary } from '@/types'
import { listSessions } from '@/api/session'
import { getProjectPreferences, saveProjectPreferences } from '@/api/preferences'
import { getTesterConfig, saveTesterConfig } from '@/api/tester'
import { useWorkDir } from '@/composables/useWorkDir'
import WorkDirPicker from '@/components/WorkDirPicker.vue'
import { normDir, isWorkDirRemoved, removeWorkDir, restoreWorkDir } from '@/utils/dir'

const DEFAULT_DIR = '' // 空 work_dir = 后端默认目录
const DIRS_KEY = 'bma:workdirs'

const router = useRouter()
const { setWorkDir } = useWorkDir()

const sessions = ref<SessionSummary[]>([])
const loading = ref(false)

// 手工添加的目录（无会话也能出现在列表）
const customDirs = ref<string[]>(JSON.parse(localStorage.getItem(DIRS_KEY) || '[]'))
const newDir = ref('')

const selected = ref<string>(DEFAULT_DIR)

// 项目偏好编辑器状态
const prefContent = ref('')
const prefPath = ref('')
const prefLoading = ref(false)
const prefSaving = ref(false)
const prefDirty = ref(false)

// 测试助手（验收）配置状态
const testerMode = ref<'off' | 'auto' | 'on'>('off')
const testerPrompt = ref('')
const testerRounds = ref(2)
const testerLoading = ref(false)
const testerSaving = ref(false)

interface DirGroup {
  dir: string
  total: number
  running: number
  lastActive: string
}

const groups = computed<DirGroup[]>(() => {
  const map = new Map<string, DirGroup>()
  for (const s of sessions.value) {
    const dir = s.work_dir || DEFAULT_DIR
    // 归一化键：会话目录现在可改、且多会话可共用，`C:\a` 与 `c:\a\` 必须落同一张卡。
    const key = normDir(dir)
    const g = map.get(key) || { dir, total: 0, running: 0, lastActive: '' }
    g.total++
    if (s.status === 'running') g.running++
    if (s.started_at && s.started_at > g.lastActive) g.lastActive = s.started_at
    map.set(key, g)
  }
  for (const d of customDirs.value) {
    const key = normDir(d)
    if (!map.has(key)) map.set(key, { dir: d, total: 0, running: 0, lastActive: '' })
  }
  // 已移除的目录不列出（磁盘与会话不动，重新添加即恢复；其会话仍可在会话页/历史页打开）。
  for (const key of [...map.keys()]) {
    if (isWorkDirRemoved(map.get(key)!.dir)) map.delete(key)
  }
  return [...map.values()].sort((a, b) => b.lastActive.localeCompare(a.lastActive))
})

function dirLabel(dir: string) {
  return dir || '默认目录'
}

async function load() {
  loading.value = true
  try {
    sessions.value = await listSessions()
  } catch (e) {
    ElMessage.error('会话列表加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

function addDir() {
  const d = newDir.value.trim()
  if (!d) return
  restoreWorkDir(d)
  // 归一化去重：与已有手工目录/会话目录同址时不重复入表（否则分组会出现两张同址卡）。
  if (!customDirs.value.some((x) => normDir(x) === normDir(d))) {
    customDirs.value = [...customDirs.value, d]
    localStorage.setItem(DIRS_KEY, JSON.stringify(customDirs.value))
  }
  selected.value = d
  newDir.value = ''
}

/** 从列表移除（本地记忆；磁盘目录与会话一概不动，重新添加即恢复）。 */
function removeDir(dir: string) {
  customDirs.value = customDirs.value.filter((d) => normDir(d) !== normDir(dir))
  localStorage.setItem(DIRS_KEY, JSON.stringify(customDirs.value))
  removeWorkDir(dir)
  if (selected.value === dir) selected.value = DEFAULT_DIR
  ElMessage.success('已从列表移除「' + dir + '」（目录与会话未删除，重新添加该目录即恢复）')
}

// 发起新会话：固化工作目录并跳入会话页（容器读 ?work_dir= 预填；?new=1 让它清空重来，
// 否则无 id 的入口会被会话页当成"恢复上次会话"，点了像没反应）
function startSession(dir: string) {
  setWorkDir(dir)
  router.push({ path: '/session', query: dir ? { work_dir: dir, new: '1' } : { new: '1' } })
}

function viewSessions(dir: string) {
  router.push({ path: '/history', query: dir ? { work_dir: dir } : {} })
}

async function loadPrefs() {
  prefLoading.value = true
  try {
    const res = await getProjectPreferences(selected.value || undefined)
    prefContent.value = res.content || ''
    prefPath.value = res.path || ''
    prefDirty.value = false
  } catch (e) {
    ElMessage.error('项目偏好加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    prefLoading.value = false
  }
}

async function savePrefs() {
  prefSaving.value = true
  try {
    await saveProjectPreferences(prefContent.value, selected.value || undefined)
    prefDirty.value = false
    ElMessage.success('项目偏好已保存')
  } catch (e) {
    ElMessage.error('保存失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    prefSaving.value = false
  }
}

async function loadTester() {
  testerLoading.value = true
  try {
    const res = await getTesterConfig(selected.value || undefined)
    testerMode.value = res.mode || 'off'
    testerPrompt.value = res.auto_prompt || ''
    testerRounds.value = res.max_rounds || 2
  } catch (e) {
    ElMessage.error('测试助手配置加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    testerLoading.value = false
  }
}

async function saveTester() {
  testerSaving.value = true
  try {
    await saveTesterConfig(
      { mode: testerMode.value, auto_prompt: testerPrompt.value, max_rounds: testerRounds.value },
      selected.value || undefined,
    )
    ElMessage.success('测试助手配置已保存')
  } catch (e) {
    ElMessage.error('保存失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    testerSaving.value = false
  }
}

watch(selected, () => {
  loadPrefs()
  loadTester()
})
onMounted(async () => {
  await load()
  if (groups.value.length && !groups.value.some((g) => g.dir === selected.value)) {
    selected.value = groups.value[0].dir
  }
  await loadPrefs()
  await loadTester()
})

function fmtTime(iso: string) {
  return iso
    ? new Date(iso).toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
    : '—'
}
</script>

<template>
  <div class="wb-bleed flex min-h-0 bg-page text-ink">
    <!-- ============ 左：目录列表 ============ -->
    <aside class="w-[320px] shrink-0 wb-list-col border-r border-line">
      <div class="wb-list-col-head">
        <div class="flex items-center gap-2 mb-2">
          <h2 class="text-sm font-semibold flex-1">工作目录</h2>
          <span class="wb-badge tabular-nums">{{ groups.length }}</span>
        </div>
        <!-- 目录选择器本身较高，窄列里与按钮上下排布比挤在一行更稳 -->
        <WorkDirPicker v-model="newDir" placeholder="选择要添加的项目目录" :existing="groups.map((g) => g.dir).filter(Boolean)" />
        <el-button size="small" type="primary" class="w-full mt-2" :disabled="!newDir.trim()" @click="addDir">
          <el-icon class="mr-1"><FolderAdd /></el-icon>添加目录
        </el-button>
      </div>

      <div v-loading="loading" class="wb-list-col-body">
        <div
          v-for="g in groups"
          :key="g.dir"
          class="wb-row wb-row-divided !items-start cursor-pointer"
          :class="{ 'wb-row-on': selected === g.dir }"
          tabindex="0"
          @click="selected = g.dir"
          @keydown.enter="selected = g.dir"
          @keydown.space.prevent="selected = g.dir"
        >
          <span class="w-7 h-7 rounded-sm bg-sunken text-ink-2 flex items-center justify-center shrink-0 mt-0.5">
            <el-icon class="text-sm"><FolderOpened /></el-icon>
          </span>
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
              <span class="text-sm font-medium truncate">
                {{ g.dir ? (g.dir.split(/[\\/]+/).filter(Boolean).pop() || g.dir) : '默认目录' }}
              </span>
              <span v-if="g.running" class="wb-badge wb-badge-warning shrink-0">{{ g.running }} 运行中</span>
            </div>
            <div class="text-[11px] text-ink-3 font-mono truncate mt-0.5" :title="dirLabel(g.dir)">{{ dirLabel(g.dir) }}</div>
            <div class="flex items-center gap-3 mt-1.5 text-[11px] text-ink-3 tabular-nums">
              <span>{{ g.total }} 个会话</span>
              <span>{{ fmtTime(g.lastActive) }}</span>
            </div>
          </div>
        </div>

        <div v-if="!loading && !groups.length" class="wb-empty">
          <el-icon class="wb-empty-icon"><FolderAdd /></el-icon>
          <div class="wb-empty-title">还没有工作目录</div>
          <div>从上方选择一个项目目录，开始组织你的 Agent 会话</div>
        </div>
      </div>

      <div class="wb-list-col-foot">点击目录，在右侧管理该项目</div>
    </aside>

    <!-- ============ 右：当前目录的项目偏好与验收策略 ============ -->
    <main class="flex-1 min-w-0 overflow-y-auto bg-page">
      <div class="wb-detail !max-w-none">
        <!-- 当前目录头 -->
        <header class="flex items-start gap-3 pb-4 border-b border-line">
          <div class="min-w-0 flex-1">
            <h3 class="text-lg font-semibold tracking-tight truncate">
              {{ selected ? (selected.split(/[\\/]+/).filter(Boolean).pop() || selected) : '默认目录' }}
            </h3>
            <div class="text-xs text-ink-3 font-mono truncate mt-0.5" :title="dirLabel(selected)">{{ dirLabel(selected) }}</div>
          </div>
          <div class="flex items-center gap-1.5 shrink-0">
            <el-button size="small" type="primary" @click="startSession(selected)">
              <el-icon class="mr-1"><Promotion /></el-icon>发起新会话
            </el-button>
            <el-button size="small" @click="viewSessions(selected)">查看会话</el-button>
            <el-button v-if="selected" size="small" title="仅从列表移除，不删除磁盘目录与会话" @click="removeDir(selected)">移除</el-button>
          </div>
        </header>

        <!-- 项目偏好 -->
        <section class="wb-section mt-5">
          <div class="flex items-center gap-2 mb-2">
            <div class="wb-section-title !mb-0 flex-1">
              项目偏好
              <span class="font-normal normal-case text-ink-3"> · 保存后于下次派发生效</span>
            </div>
            <span v-if="prefDirty" class="wb-badge wb-badge-warning">未保存</span>
            <button type="button" class="wb-icon-btn" :disabled="prefLoading" title="重新加载" @click="loadPrefs">
              <el-icon class="text-sm" :class="{ 'animate-spin': prefLoading }"><Refresh /></el-icon>
            </button>
            <el-button size="small" type="primary" :loading="prefSaving" :disabled="!prefDirty" @click="savePrefs">保存</el-button>
          </div>
          <div class="wb-panel p-1">
            <el-input
              v-model="prefContent"
              type="textarea"
              :rows="14"
              spellcheck="false"
              class="prefs-editor"
              placeholder="「项目约定」人工维护；「项目经验」会话结束自动沉淀，注入每个 Agent 上下文。"
              @input="prefDirty = true"
            />
          </div>
          <div v-if="prefPath" class="mt-1.5 text-[11px] text-ink-3 font-mono truncate" :title="prefPath">{{ prefPath }}</div>
          <div class="mt-1 text-[11px] text-ink-3">自动沉淀的内容不会覆盖人工约定。</div>
        </section>

        <!-- 测试助手 -->
        <section v-loading="testerLoading" class="wb-section">
          <div class="wb-section-title">测试助手<span class="font-normal normal-case text-ink-3"> · 任务完成后的验收策略</span></div>
          <div class="wb-panel p-4">
            <el-radio-group v-model="testerMode" class="!flex w-full">
              <el-radio-button value="off" class="!flex-1">关闭</el-radio-button>
              <el-radio-button value="auto" class="!flex-1">智能验收</el-radio-button>
              <el-radio-button value="on" class="!flex-1">总是验收</el-radio-button>
            </el-radio-group>
            <p class="text-xs text-ink-2 mt-3 leading-relaxed">
              {{ testerMode === 'off' ? '任务完成后不自动执行验收。' : testerMode === 'auto' ? '根据下方描述，由模型判断是否需要验收。' : '每次任务完成后都自动执行验收。' }}
            </p>
            <el-input
              v-if="testerMode === 'auto'"
              v-model="testerPrompt"
              type="textarea"
              :rows="3"
              spellcheck="false"
              class="mt-3"
              placeholder="例如：涉及前端页面交付、需要真机点击验证的任务"
            />
            <div class="flex items-center gap-3 mt-4">
              <span class="flex-1 text-xs text-ink-2">最大复验轮次</span>
              <el-input-number v-model="testerRounds" :min="1" :max="5" size="small" controls-position="right" />
              <el-button size="small" type="primary" :loading="testerSaving" @click="saveTester">保存设置</el-button>
            </div>
          </div>
        </section>
      </div>
    </main>
  </div>
</template>

<style scoped>
/* 偏好编辑器：面板内嵌，去掉输入框自己的边框，铺满可用高度 */
.prefs-editor :deep(.el-textarea__inner) {
  border: none;
  background: transparent;
  padding: 12px 14px;
  font-family: var(--bma-font-mono);
  font-size: 12.5px;
  line-height: 1.75;
  resize: none;
}
.prefs-editor :deep(.el-textarea__inner:hover),
.prefs-editor :deep(.el-textarea__inner:focus) {
  box-shadow: none;
}
</style>

