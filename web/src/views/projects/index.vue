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
  <div class="workdir-page">
    <!-- 左：目录列表与统一添加入口 -->
    <main class="directory-column">
      <section class="directory-hero">
        <div class="hero-heading">
          <span class="hero-icon"><el-icon><FolderOpened /></el-icon></span>
          <div class="hero-copy">
            <h1>工作目录</h1>
            <p>按项目组织会话、项目偏好与验收策略，新会话将在所选目录中执行。</p>
          </div>
          <div class="hero-stat"><b>{{ groups.length }}</b><span>个目录</span></div>
          <div class="hero-stat"><b>{{ sessions.length }}</b><span>个会话</span></div>
        </div>
        <div class="directory-add">
          <WorkDirPicker v-model="newDir" placeholder="选择要添加的项目目录" :existing="groups.map((g) => g.dir).filter(Boolean)" />
          <el-button type="primary" class="add-directory-button" :disabled="!newDir.trim()" @click="addDir">
            <el-icon><FolderAdd /></el-icon><span>添加目录</span>
          </el-button>
        </div>
      </section>

      <div class="list-heading">
        <div><h2>全部目录</h2><span>点击卡片，在右侧管理该项目</span></div>
        <span class="list-hint">最近活跃优先</span>
      </div>

      <div v-loading="loading" class="directory-grid">
        <article
          v-for="g in groups"
          :key="g.dir"
          class="directory-card"
          :class="{ selected: selected === g.dir }"
          tabindex="0"
          @click="selected = g.dir"
          @keydown.enter="selected = g.dir"
          @keydown.space.prevent="selected = g.dir"
        >
          <div class="card-topline">
            <span class="directory-icon"><el-icon><FolderOpened /></el-icon></span>
            <span v-if="selected === g.dir" class="selected-badge"><el-icon><CircleCheck /></el-icon>当前目录</span>
            <span v-else-if="g.running" class="running-badge"><i></i>{{ g.running }} 个运行中</span>
          </div>
          <div class="directory-identity">
            <h3>{{ g.dir ? (g.dir.split(/[\\/]+/).filter(Boolean).pop() || g.dir) : '默认目录' }}</h3>
            <p :title="g.dir || '默认目录'">{{ dirLabel(g.dir) }}</p>
          </div>
          <div class="directory-meta">
            <span><el-icon><ChatDotRound /></el-icon>{{ g.total }} 个会话</span>
            <span><el-icon><Clock /></el-icon>{{ fmtTime(g.lastActive) }}</span>
          </div>
          <div class="directory-actions">
            <el-button type="primary" @click.stop="startSession(g.dir)">
              <el-icon><Promotion /></el-icon><span>发起新会话</span>
            </el-button>
            <el-button text @click.stop="viewSessions(g.dir)">查看会话<el-icon class="ml-1"><ArrowRight /></el-icon></el-button>
            <el-button v-if="g.dir" text class="remove-button" title="仅从列表移除，不删除磁盘目录与会话" @click.stop="removeDir(g.dir)">
              <el-icon><Delete /></el-icon>
            </el-button>
          </div>
        </article>
        <div v-if="!loading && !groups.length" class="directory-empty">
          <span><el-icon><FolderAdd /></el-icon></span>
          <h3>还没有工作目录</h3>
          <p>从上方选择一个项目目录，开始组织你的 Agent 会话。</p>
        </div>
      </div>
    </main>

    <!-- 右：当前目录的项目偏好与验收策略 -->
    <aside class="settings-column">
      <section class="settings-panel preferences-panel">
        <header class="settings-header">
          <div class="settings-title">
            <span class="settings-icon"><el-icon><Document /></el-icon></span>
            <div><h2>项目偏好</h2><p :title="prefPath || dirLabel(selected)">{{ prefPath || dirLabel(selected) }}</p></div>
          </div>
          <div class="settings-actions">
            <span v-if="prefDirty" class="dirty-indicator"><i></i>未保存</span>
            <el-button class="icon-button" text :loading="prefLoading" title="重新加载" @click="loadPrefs"><el-icon><Refresh /></el-icon></el-button>
            <el-button type="primary" :loading="prefSaving" :disabled="!prefDirty" @click="savePrefs">保存</el-button>
          </div>
        </header>
        <div class="preferences-editor">
          <el-input
            v-model="prefContent"
            type="textarea"
            spellcheck="false"
            class="prefs-editor"
            placeholder="「项目约定」人工维护；「项目经验」会话结束自动沉淀，注入每个 Agent 上下文。"
            @input="prefDirty = true"
          />
        </div>
        <footer class="settings-note">保存后于下次派发生效；自动沉淀的内容不会覆盖人工约定。</footer>
      </section>

      <section v-loading="testerLoading" class="settings-panel tester-panel">
        <header class="tester-heading">
          <span class="settings-icon"><el-icon><MagicStick /></el-icon></span>
          <div><h2>测试助手</h2><p>按当前工作目录设置任务完成后的验收策略。</p></div>
        </header>
        <el-radio-group v-model="testerMode" class="tester-mode-group">
          <el-radio-button value="off">关闭</el-radio-button>
          <el-radio-button value="auto">智能验收</el-radio-button>
          <el-radio-button value="on">总是验收</el-radio-button>
        </el-radio-group>
        <p class="mode-description">
          {{ testerMode === 'off' ? '任务完成后不自动执行验收。' : testerMode === 'auto' ? '根据下方描述，由模型判断是否需要验收。' : '每次任务完成后都自动执行验收。' }}
        </p>
        <el-input
          v-if="testerMode === 'auto'"
          v-model="testerPrompt"
          type="textarea"
          :rows="3"
          spellcheck="false"
          class="tester-prompt"
          placeholder="例如：涉及前端页面交付、需要真机点击验证的任务"
        />
        <div class="tester-footer">
          <label>最大复验轮次</label>
          <el-input-number v-model="testerRounds" :min="1" :max="5" controls-position="right" />
          <el-button type="primary" :loading="testerSaving" @click="saveTester">保存设置</el-button>
        </div>
      </section>
    </aside>
  </div>
</template>

<style scoped>
.workdir-page { height: 100%; display: flex; gap: 20px; overflow: hidden; color: var(--bma-text); }
.directory-column { flex: 1; min-width: 0; overflow-y: auto; padding: 2px 4px 16px 2px; }
.directory-hero { padding: 22px; border: 1px solid var(--bma-border); border-radius: 14px; background: var(--bma-card); box-shadow: var(--bma-card-shadow); }
.hero-heading { display: flex; align-items: center; gap: 14px; }
.hero-icon { width: 44px; height: 44px; display: grid; place-items: center; flex-shrink: 0; border-radius: 12px; background: var(--bma-primary-soft); color: var(--bma-primary); font-size: 22px; }
.hero-copy { flex: 1; min-width: 0; }
.hero-copy h1 { margin: 0; font-size: 20px; line-height: 1.35; font-weight: 720; letter-spacing: -.02em; }
.hero-copy p { margin: 5px 0 0; color: var(--bma-text-2); font-size: 12px; line-height: 1.55; }
.hero-stat { min-width: 62px; padding-left: 18px; border-left: 1px solid var(--bma-border); text-align: center; }
.hero-stat b { display: block; font-size: 20px; line-height: 1.2; font-weight: 700; }
.hero-stat span { display: block; margin-top: 4px; color: var(--bma-text-3); font-size: 10px; }
.directory-add { display: flex; align-items: stretch; gap: 10px; margin-top: 20px; padding-top: 18px; border-top: 1px solid var(--bma-border); }
.add-directory-button { min-width: 116px; border-radius: 10px; }
.add-directory-button :deep(.el-icon) { margin-right: 6px; }
.list-heading { display: flex; align-items: flex-end; justify-content: space-between; margin: 24px 2px 12px; }
.list-heading > div { display: flex; align-items: baseline; gap: 10px; }
.list-heading h2 { margin: 0; font-size: 14px; font-weight: 700; }
.list-heading span { color: var(--bma-text-3); font-size: 11px; }
.list-hint { flex-shrink: 0; }
.directory-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; min-height: 160px; }
.directory-card { min-width: 0; padding: 16px; border: 1px solid var(--bma-border); border-radius: 12px; background: var(--bma-card); cursor: pointer; transition: border-color .16s ease, box-shadow .16s ease, transform .16s ease; }
.directory-card:hover { border-color: var(--bma-primary); box-shadow: 0 8px 24px rgba(15, 23, 42, .07); transform: translateY(-1px); }
.directory-card:focus-visible { outline: 2px solid var(--bma-primary); outline-offset: 2px; }
.directory-card.selected { border-color: var(--bma-primary); box-shadow: 0 0 0 2px var(--bma-primary-soft); }
.card-topline { height: 34px; display: flex; align-items: flex-start; justify-content: space-between; gap: 8px; }
.directory-icon { width: 34px; height: 34px; display: grid; place-items: center; border-radius: 9px; background: var(--bma-primary-soft); color: var(--bma-primary); font-size: 17px; }
.selected-badge, .running-badge { display: inline-flex; align-items: center; gap: 4px; padding: 3px 7px; border-radius: 6px; font-size: 10px; font-weight: 600; }
.selected-badge { background: var(--bma-primary-soft); color: var(--bma-primary); }
.running-badge { background: #FFF7E8; color: #B45309; }
.running-badge i, .dirty-indicator i { width: 5px; height: 5px; border-radius: 50%; background: currentColor; }
.directory-identity { margin-top: 10px; }
.directory-identity h3 { margin: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 15px; font-weight: 680; }
.directory-identity p { margin: 6px 0 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--bma-text-3); font-size: 10px; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
.directory-meta { display: flex; align-items: center; gap: 16px; margin-top: 14px; color: var(--bma-text-2); font-size: 11px; }
.directory-meta span { display: inline-flex; align-items: center; gap: 5px; }
.directory-meta .el-icon { color: var(--bma-text-3); }
.directory-actions { display: flex; align-items: center; gap: 4px; margin: 16px -4px -6px; padding-top: 12px; border-top: 1px solid var(--bma-border); }
.directory-actions .el-button { min-height: 32px; }
.directory-actions .el-button--primary .el-icon { margin-right: 5px; }
.directory-actions .remove-button { margin-left: auto; color: var(--bma-text-3); }
.directory-actions .remove-button:hover { color: var(--bma-danger); }
.directory-empty { grid-column: 1 / -1; padding: 52px 20px; border: 1px dashed var(--bma-border); border-radius: 12px; text-align: center; }
.directory-empty > span { color: var(--bma-primary); font-size: 28px; }
.directory-empty h3 { margin: 12px 0 0; font-size: 15px; }
.directory-empty p { margin: 7px 0 0; color: var(--bma-text-3); font-size: 12px; }
.settings-column { width: 420px; flex-shrink: 0; display: flex; flex-direction: column; gap: 16px; overflow-y: auto; min-height: 0; padding: 2px 2px 16px; }
.settings-panel { border: 1px solid var(--bma-border); border-radius: 14px; background: var(--bma-card); box-shadow: var(--bma-card-shadow); overflow: hidden; }
.preferences-panel { flex: 1; min-height: 340px; display: flex; flex-direction: column; }
.settings-header { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 16px; border-bottom: 1px solid var(--bma-border); }
.settings-title { min-width: 0; display: flex; align-items: center; gap: 10px; }
.settings-icon { width: 32px; height: 32px; display: grid; place-items: center; flex-shrink: 0; border-radius: 8px; background: var(--bma-primary-soft); color: var(--bma-primary); }
.settings-title h2, .tester-heading h2 { margin: 0; font-size: 14px; font-weight: 700; }
.settings-title p { max-width: 165px; margin: 4px 0 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--bma-text-3); font-size: 9px; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
.settings-actions { display: flex; align-items: center; gap: 4px; flex-shrink: 0; }
.dirty-indicator { display: inline-flex; align-items: center; gap: 4px; margin-right: 3px; color: var(--bma-warning); font-size: 10px; }
.icon-button { width: 30px; padding: 0; }
.preferences-editor { flex: 1; min-height: 0; padding: 12px; }
.prefs-editor { height: 100%; }
.prefs-editor :deep(.el-textarea__inner) { height: 100%; padding: 14px; border-radius: 9px; background: var(--bma-page); color: var(--bma-text); box-shadow: none; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12px; line-height: 1.75; resize: none; }
.prefs-editor :deep(.el-textarea__inner):focus { box-shadow: 0 0 0 1px var(--bma-primary) inset; }
.settings-note { padding: 10px 16px; border-top: 1px solid var(--bma-border); color: var(--bma-text-3); font-size: 10px; line-height: 1.5; }
.tester-panel { flex-shrink: 0; padding: 16px; }
.tester-heading { display: flex; align-items: center; gap: 10px; }
.tester-heading p { margin: 4px 0 0; color: var(--bma-text-3); font-size: 10px; }
.tester-mode-group { width: 100%; display: flex; margin-top: 16px; }
.tester-mode-group :deep(.el-radio-button) { flex: 1; }
.tester-mode-group :deep(.el-radio-button__inner) { width: 100%; min-height: 34px; display: grid; place-items: center; padding: 8px; font-size: 11px; }
.mode-description { margin: 10px 0 0; color: var(--bma-text-2); font-size: 11px; line-height: 1.55; }
.tester-prompt { margin-top: 10px; }
.tester-prompt :deep(.el-textarea__inner) { border-radius: 8px; background: var(--bma-page); font-size: 11px; }
.tester-footer { display: flex; align-items: center; gap: 10px; margin-top: 14px; }
.tester-footer label { flex: 1; color: var(--bma-text-2); font-size: 11px; }
.tester-footer :deep(.el-input-number) { width: 82px; }
@media (max-width: 1500px) {
  .directory-grid { grid-template-columns: 1fr; }
  .settings-column { width: 390px; }
}
@media (max-width: 1100px) {
  .workdir-page { overflow-y: auto; flex-direction: column; }
  .directory-column { overflow: visible; }
  .settings-column { width: 100%; overflow: visible; }
  .hero-stat { display: none; }
}
</style>
