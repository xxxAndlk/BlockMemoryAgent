<script setup lang="ts">
// 工作目录（设计图 J 屏，2026-12-21 按图重做）。
//
// 设计图把目录分成三类：项目目录 / 专用区 / 无工作目录。当前实现里：
//   - 项目目录：有会话的 work_dir；
//   - 专用区：用户手动加入列表、还没有会话的目录；
//   - 无工作目录：工单允许不带目录（常驻监听类），这里不虚构一个可编辑目录。
//
// 旧版的功能一个不丢：目录列表、添加/移除、项目偏好、验收策略（测试助手）、
// 发起新会话、查看会话。版式改成「左目录 + 右下详情 + 右验收/偏好」。
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import type { SessionSummary } from '@/types'
import { listSessions } from '@/api/session'
import { listTickets, type TicketRow } from '@/api/tickets'
import { listBots, type BotSpec } from '@/api/bots'
import { getProjectPreferences, saveProjectPreferences } from '@/api/preferences'
import { getTesterConfig, saveTesterConfig } from '@/api/tester'
import { useWorkDir } from '@/composables/useWorkDir'
import WorkDirPicker from '@/components/WorkDirPicker.vue'
import PageHead from '@/components/PageHead.vue'
import { fmtRelative } from '@/utils/date'
import { normDir, isWorkDirRemoved, removeWorkDir, restoreWorkDir } from '@/utils/dir'

const DEFAULT_DIR = '' // 空 work_dir = 后端默认目录
const DIRS_KEY = 'bma:workdirs'

const router = useRouter()
const { setWorkDir } = useWorkDir()

const sessions = ref<SessionSummary[]>([])
const tickets = ref<TicketRow[]>([])
const bots = ref<BotSpec[]>([])
const loading = ref(false)

// 手工添加的目录（无会话也能出现在列表）
const customDirs = ref<string[]>(JSON.parse(localStorage.getItem(DIRS_KEY) || '[]'))
const newDir = ref('')
const selected = ref<string>(DEFAULT_DIR)
const tab = ref<'all' | 'project' | 'private'>('all')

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
  kind: '项目目录' | '专用区' | '默认目录'
  total: number
  running: number
  lastActive: string
  workers: string[]
  tickets: number
}

const botMap = computed(() => new Map(bots.value.map((b) => [b.id, b])))

function workerNamesFor(dir: string): string[] {
  const key = normDir(dir)
  const ids = new Set<string>()
  for (const t of tickets.value) {
    if (normDir(t.work_dir || '') !== key) continue
    if (t.bot_id) ids.add(t.bot_id)
  }
  return [...ids].map((id) => botMap.value.get(id)?.name || id)
}

function ticketCountFor(dir: string): number {
  const key = normDir(dir)
  return tickets.value.filter((t) => normDir(t.work_dir || '') === key).length
}

function isCustom(dir: string): boolean {
  return customDirs.value.some((d) => normDir(d) === normDir(dir))
}

const groups = computed<DirGroup[]>(() => {
  const map = new Map<string, DirGroup>()
  for (const s of sessions.value) {
    const dir = s.work_dir || DEFAULT_DIR
    const key = normDir(dir)
    const g = map.get(key) || {
      dir,
      kind: isCustom(dir) ? '专用区' as const : (dir ? '项目目录' as const : '默认目录' as const),
      total: 0,
      running: 0,
      lastActive: '',
      workers: workerNamesFor(dir),
      tickets: ticketCountFor(dir),
    }
    g.total++
    if (['running', 'awaiting_child', 'awaiting_clarify', 'paused_on_child'].includes(s.status)) g.running++
    if (s.started_at && s.started_at > g.lastActive) g.lastActive = s.started_at
    map.set(key, g)
  }
  for (const d of customDirs.value) {
    const key = normDir(d)
    if (!map.has(key)) {
      map.set(key, {
        dir: d,
        kind: '专用区',
        total: 0,
        running: 0,
        lastActive: '',
        workers: workerNamesFor(d),
        tickets: ticketCountFor(d),
      })
    }
  }
  // 已移除的目录不列出（磁盘与会话不动，重新添加即恢复）
  for (const key of [...map.keys()]) {
    if (isWorkDirRemoved(map.get(key)!.dir)) map.delete(key)
  }
  return [...map.values()].sort((a, b) => b.lastActive.localeCompare(a.lastActive))
})

const shown = computed(() => {
  if (tab.value === 'project') return groups.value.filter((g) => g.kind !== '专用区')
  if (tab.value === 'private') return groups.value.filter((g) => g.kind === '专用区')
  return groups.value
})

const current = computed(() => groups.value.find((g) => normDir(g.dir) === normDir(selected.value)) || groups.value[0] || null)

const projectTabCount = computed(() => groups.value.filter((g) => g.kind !== '专用区').length)
const privateTabCount = computed(() => groups.value.filter((g) => g.kind === '专用区').length)

function dirLabel(dir: string) {
  return dir || '后端默认目录'
}

function kindClass(kind: DirGroup['kind']) {
  if (kind === '专用区') return 'wb-badge-warning'
  if (kind === '默认目录') return 'wb-badge-info'
  return 'wb-badge-primary'
}

async function load() {
  loading.value = true
  try {
    const [ss, tt, bb] = await Promise.allSettled([
      listSessions(),
      listTickets({ limit: 200 }),
      listBots(),
    ])
    sessions.value = ss.status === 'fulfilled' ? ss.value || [] : []
    tickets.value = tt.status === 'fulfilled' ? tt.value.tickets || [] : []
    bots.value = bb.status === 'fulfilled' ? bb.value.bots || [] : []
  } catch (e) {
    ElMessage.error('工作目录加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

function addDir() {
  const d = newDir.value.trim()
  if (!d) return
  restoreWorkDir(d)
  if (!customDirs.value.some((x) => normDir(x) === normDir(d))) {
    customDirs.value = [...customDirs.value, d]
    localStorage.setItem(DIRS_KEY, JSON.stringify(customDirs.value))
  }
  selected.value = d
  newDir.value = ''
  ElMessage.success('已添加目录：' + d)
}

/** 从列表移除（本地记忆；磁盘目录与会话一概不动，重新添加即恢复）。 */
function removeDir(dir: string) {
  customDirs.value = customDirs.value.filter((d) => normDir(d) !== normDir(dir))
  localStorage.setItem(DIRS_KEY, JSON.stringify(customDirs.value))
  removeWorkDir(dir)
  if (normDir(selected.value) === normDir(dir)) selected.value = DEFAULT_DIR
  ElMessage.success('已从列表移除「' + (dir || '默认目录') + '」（目录与会话未删除）')
}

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
    ElMessage.success('项目偏好已保存，下次派发生效')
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
    ElMessage.error('验收策略加载失败：' + (e instanceof Error ? e.message : String(e)))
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
    ElMessage.success('验收策略已保存')
  } catch (e) {
    ElMessage.error('保存失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    testerSaving.value = false
  }
}

watch(selected, () => {
  void loadPrefs()
  void loadTester()
})

watch(tab, () => {
  if (!shown.value.some((g) => normDir(g.dir) === normDir(selected.value))) {
    selected.value = shown.value[0]?.dir ?? DEFAULT_DIR
  }
})

onMounted(async () => {
  await load()
  if (groups.value.length && !groups.value.some((g) => normDir(g.dir) === normDir(selected.value))) {
    selected.value = groups.value[0].dir
  }
  await loadPrefs()
  await loadTester()
})
</script>

<template>
  <div class="wb-bleed min-h-0 overflow-y-auto bg-page p-5 text-ink">
    <PageHead
      title="工作目录"
      desc="三类目录：项目目录 / 专用区 / 无工作目录 · 保存后于下次派发生效"
    >
      <template #actions>
        <button type="button" class="wb-btn-ghost" :disabled="loading" @click="load">
          <el-icon :class="{ 'animate-spin': loading }"><Refresh /></el-icon>
          重新加载
        </button>
      </template>
    </PageHead>

    <!-- 工具条：选目录 + 加入；右侧计数 -->
    <div class="mb-3 flex flex-wrap items-center gap-3">
      <div class="w-[340px] max-w-full">
        <WorkDirPicker v-model="newDir" placeholder="选择要添加的项目目录" :existing="groups.map((g) => g.dir).filter(Boolean)" />
      </div>
      <button type="button" class="wb-btn-grad" :disabled="!newDir.trim()" @click="addDir">
        <el-icon><FolderAdd /></el-icon>
        添加目录
      </button>
      <div class="wb-seg ml-2">
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': tab === 'all' }" @click="tab = 'all'">
          全部 <span class="wb-seg-count">{{ groups.length }}</span>
        </button>
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': tab === 'project' }" @click="tab = 'project'">
          项目目录 <span class="wb-seg-count">{{ projectTabCount }}</span>
        </button>
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': tab === 'private' }" @click="tab = 'private'">
          专用区 <span class="wb-seg-count">{{ privateTabCount }}</span>
        </button>
      </div>
      <div class="ml-auto text-xs text-ink-3 tabular-nums">共 {{ shown.length }} 个目录</div>
    </div>

    <div class="grid gap-4 xl:grid-cols-[minmax(0,1fr)_360px]">
      <!-- 左：目录列表 + 选中详情 -->
      <div class="min-w-0 space-y-4">
        <section class="wb-panel overflow-hidden" v-loading="loading">
          <div class="wb-panel-head">
            <span class="wb-panel-title">目录</span>
            <span class="wb-panel-sub ml-auto">仅从列表移除，不删除磁盘目录与会话</span>
          </div>

          <button
            v-for="g in shown"
            :key="g.dir || '__default__'"
            type="button"
            class="wb-row wb-row-divided !items-start !py-3"
            :class="{ 'wb-row-on': current && normDir(current.dir) === normDir(g.dir) }"
            @click="selected = g.dir"
          >
            <span class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-sm bg-sunken text-primary">
              <el-icon class="text-[15px]"><FolderOpened /></el-icon>
            </span>
            <span class="min-w-0 flex-1">
              <span class="flex items-center gap-2">
                <span class="truncate font-mono text-[13px] font-medium" :title="dirLabel(g.dir)">{{ dirLabel(g.dir) }}</span>
                <span class="wb-badge shrink-0" :class="kindClass(g.kind)">{{ g.kind }}</span>
                <span v-if="g.running" class="wb-badge wb-badge-warning shrink-0">{{ g.running }} 运行中</span>
              </span>
              <span class="mt-1 block truncate text-[11.5px] text-ink-3">
                {{ g.workers.length ? g.workers.join(' · ') : '还没有 Worker 在这个目录干过活' }}
              </span>
            </span>
            <span class="mt-1 flex shrink-0 items-center gap-2 text-[11.5px] text-ink-3">
              <span>{{ g.total }} 会话</span>
              <span v-if="g.tickets">{{ g.tickets }} 任务</span>
              <span v-if="g.lastActive">{{ fmtRelative(g.lastActive) }}</span>
              <span class="wb-dot" :class="g.running ? 'wb-dot-primary animate-pulse' : ''" />
            </span>
          </button>

          <div v-if="!loading && !shown.length" class="wb-empty">
            <el-icon class="wb-empty-icon"><FolderAdd /></el-icon>
            <div class="wb-empty-title">还没有工作目录</div>
            <div>从上方选择一个项目目录，开始组织你的 Agent 会话</div>
          </div>
        </section>

        <!-- 选中目录详情 -->
        <section v-if="current" class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title font-mono !text-[12.5px]">{{ dirLabel(current.dir) }}</span>
            <span class="wb-badge ml-2" :class="kindClass(current.kind)">{{ current.kind }}</span>
            <span class="wb-panel-sub ml-auto">选中目录的派生事实</span>
          </div>
          <div class="space-y-0 px-4 py-3">
            <div class="wb-kv">
              <span class="wb-kv-key">绑定 Worker</span>
              <span class="wb-kv-val">{{ current.workers.length ? current.workers.join('、') : '—' }}</span>
            </div>
            <div class="wb-kv">
              <span class="wb-kv-key">会话数</span>
              <span class="wb-kv-val tabular-nums">{{ current.total }}</span>
            </div>
            <div class="wb-kv">
              <span class="wb-kv-key">任务数</span>
              <span class="wb-kv-val tabular-nums">{{ current.tickets }}</span>
            </div>
            <div class="wb-kv">
              <span class="wb-kv-key">最近活动</span>
              <span class="wb-kv-val">{{ current.lastActive ? fmtRelative(current.lastActive) : '—' }}</span>
            </div>
          </div>
          <div class="flex flex-wrap items-center gap-2 border-t border-line px-4 py-3">
            <button type="button" class="wb-btn-grad" @click="startSession(current.dir)">
              <el-icon><Promotion /></el-icon>发起新会话
            </button>
            <button type="button" class="wb-btn-ghost" @click="viewSessions(current.dir)">查看会话</button>
            <button
              v-if="current.dir && current.kind === '专用区'"
              type="button"
              class="wb-btn-ghost !text-danger"
              title="仅从列表移除，不删除磁盘目录与会话"
              @click="removeDir(current.dir)"
            >从列表移除</button>
          </div>
        </section>
      </div>

      <!-- 右：验收策略 + 项目偏好 -->
      <div class="space-y-4">
        <section class="wb-panel" v-loading="testerLoading">
          <div class="wb-panel-head">
            <span class="wb-panel-title">验收策略</span>
            <span class="wb-panel-sub ml-auto">任务完成后的验收口径</span>
          </div>
          <div class="space-y-3 p-4">
            <div>
              <div class="mb-1.5 text-[11.5px] text-ink-3">验收模式</div>
              <el-radio-group v-model="testerMode" class="!flex w-full">
                <el-radio-button value="off" class="!flex-1">关闭</el-radio-button>
                <el-radio-button value="auto" class="!flex-1">智能验收</el-radio-button>
                <el-radio-button value="on" class="!flex-1">总是验收</el-radio-button>
              </el-radio-group>
            </div>
            <div v-if="testerMode === 'auto'">
              <div class="mb-1.5 text-[11.5px] text-ink-3">需要人工验收的任务特征</div>
              <el-input
                v-model="testerPrompt"
                type="textarea"
                :rows="3"
                spellcheck="false"
                placeholder="例如：涉及前端页面交付、需要真机点击验证的任务"
              />
            </div>
            <div class="flex items-center gap-3">
              <span class="flex-1 text-[12px] text-ink-2">最大复验轮次</span>
              <el-input-number v-model="testerRounds" :min="1" :max="5" size="small" controls-position="right" />
            </div>
            <div class="wb-note text-[11px]">
              <el-icon class="shrink-0"><InfoFilled /></el-icon>
              <span>关闭后，本目录任务完成不会再自动验收；保存后即时生效。</span>
            </div>
            <button type="button" class="wb-btn-grad w-full" :disabled="testerSaving" @click="saveTester">
              {{ testerSaving ? '保存中…' : '保存验收策略' }}
            </button>
          </div>
        </section>

        <section class="wb-panel" v-loading="prefLoading">
          <div class="wb-panel-head">
            <span class="wb-panel-title">项目偏好</span>
            <span class="wb-panel-sub ml-auto">人工约定优先</span>
          </div>
          <div class="p-4">
            <el-input
              v-model="prefContent"
              type="textarea"
              :rows="12"
              spellcheck="false"
              class="prefs-editor"
              placeholder="「项目约定」人工维护；「项目经验」会话结束自动沉淀，注入每个 Agent 上下文。"
              @input="prefDirty = true"
            />
            <div class="mt-2 flex items-center gap-2">
              <span v-if="prefDirty" class="wb-badge wb-badge-warning">未保存</span>
              <span class="min-w-0 flex-1 truncate font-mono text-[10.5px] text-ink-3" :title="prefPath">{{ prefPath }}</span>
              <button type="button" class="wb-btn-grad shrink-0" :disabled="!prefDirty || prefSaving" @click="savePrefs">
                {{ prefSaving ? '保存中…' : '保存' }}
              </button>
            </div>
            <p class="mt-1 text-[10.5px] text-ink-3">自动沉淀的内容不会覆盖人工约定；下次派发生效。</p>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>

<style scoped>
.prefs-editor :deep(.el-textarea__inner) {
  padding: 10px 12px;
  font-family: var(--bma-font-mono);
  font-size: 12.5px;
  line-height: 1.75;
  resize: vertical;
}
</style>
