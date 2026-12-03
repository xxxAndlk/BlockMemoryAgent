<script setup lang="ts">
// 侧栏目录树（Codex 式）：以工作目录为分组展示会话，默认每目录只展开最近 5 条。
// 「工作目录」与「会话」此前分散在两个导航页（/projects 管目录、/history 翻历史），
// 合并进常驻侧栏后，一屏内完成"选目录 → 开旧会话 / 起新会话 / 改目录配置"。
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import type { SessionSummary } from '@/types'
import { listSessions } from '@/api/session'
import { useWorkDir } from '@/composables/useWorkDir'
import { normDir, isWorkDirRemoved, removeWorkDir, restoreWorkDir } from '@/utils/dir'
import { statusDotClass, statusText } from '@/utils/sessionStatus'
import WorkDirPicker from '@/components/WorkDirPicker.vue'
import WorkDirDrawer from '@/components/WorkDirDrawer.vue'

const SESSIONS_PER_DIR = 5
// 会话总条数与后端上限（listSessionsMaxLimit=1000）对齐：目录树要覆盖全部会话，
// 不传 limit 会被后端默认截断 200 条，目录分组会凭空少一截。
const SESSION_LIST_LIMIT = 1000

const DEFAULT_DIR = '' // 空 work_dir = 后端默认目录
const DIRS_KEY = 'bma:workdirs'
const OPEN_KEY = 'bma:openWorkdirs'
const TREE_OPEN_KEY = 'bma:treeOpen'

type DirGroup = {
  dir: string
  label: string
  total: number
  running: number
  lastActive: string
  sessions: SessionSummary[]
}

const route = useRoute()
const router = useRouter()
const { setWorkDir } = useWorkDir()

const sessions = ref<SessionSummary[]>([])
const loading = ref(false)
const showAllDirs = ref<string[]>([]) // 展开「显示更多」的目录（normDir 键）
// 树默认全收起（用户定调：点「会话」列出目录，点目录才展开其中的会话），展开态 localStorage 记忆。
const openDirs = ref<string[]>(JSON.parse(localStorage.getItem(OPEN_KEY) || '[]'))
const treeOpen = ref(localStorage.getItem(TREE_OPEN_KEY) === '1')
const customDirs = ref<string[]>(JSON.parse(localStorage.getItem(DIRS_KEY) || '[]'))

// 添加目录弹窗
const addOpen = ref(false)
const newDir = ref('')

// 目录设置抽屉（项目偏好 / 测试助手）
const drawerDir = ref<string | null>(null)

const activeSessionId = computed(() => (route.query.id as string) || '')

/** 目录名：取路径末段（Codex 侧栏同样只显示项目名），完整路径放 title。 */
function dirLabel(dir: string) {
  if (!dir) return '默认目录'
  const parts = dir.split(/[\\/]+/).filter(Boolean)
  return parts[parts.length - 1] || dir
}

const groups = computed<DirGroup[]>(() => {
  const map = new Map<string, DirGroup>()
  for (const s of sessions.value) {
    const dir = s.work_dir || DEFAULT_DIR
    // 归一化键：同址不同写法（尾斜杠/盘符大小写）必须落同一组。
    const key = normDir(dir)
    let g = map.get(key)
    if (!g) {
      g = { dir, label: dirLabel(dir), total: 0, running: 0, lastActive: '', sessions: [] }
      map.set(key, g)
    }
    g.total++
    if (s.status === 'running') g.running++
    if (s.started_at && s.started_at > g.lastActive) g.lastActive = s.started_at
    g.sessions.push(s)
  }
  // 手工添加的目录即使暂无会话也要出现在树里（否则"加了目录却看不见"）。
  for (const d of customDirs.value) {
    const key = normDir(d)
    if (!map.has(key)) {
      map.set(key, { dir: d, label: dirLabel(d), total: 0, running: 0, lastActive: '', sessions: [] })
    }
  }
  // 已移除的目录从列表隐藏（磁盘与会话不动；含会话的目录同样隐——「查看全部会话」仍可见其会话）。
  for (const key of [...map.keys()]) {
    if (isWorkDirRemoved(map.get(key)!.dir)) map.delete(key)
  }
  for (const g of map.values()) {
    g.sessions.sort((a, b) => (b.started_at || '').localeCompare(a.started_at || ''))
  }
  return [...map.values()].sort((a, b) => b.lastActive.localeCompare(a.lastActive))
})

async function load() {
  loading.value = true
  try {
    // 群会话（kind=superagent_home）归「群聊」页管，不进目录树（否则同一会话两处出现）。
    sessions.value = ((await listSessions(SESSION_LIST_LIMIT)) || []).filter((s) => s.kind !== 'superagent_home')
  } catch {
    // 侧栏加载失败不弹错（后端重启期间每次路由切换都会响）；保留上次结果，由用户手动刷新。
  } finally {
    loading.value = false
  }
}

onMounted(load)
// 路由变化即刷新：新建/删除会话、改了会话目录后切页，树的归属跟着变。
watch(() => route.fullPath, load)

function visibleSessions(g: DirGroup) {
  return showAllDirs.value.includes(normDir(g.dir)) ? g.sessions : g.sessions.slice(0, SESSIONS_PER_DIR)
}

function isShowAll(g: DirGroup) {
  return showAllDirs.value.includes(normDir(g.dir))
}

function toggleMore(g: DirGroup) {
  const key = normDir(g.dir)
  showAllDirs.value = isShowAll(g)
    ? showAllDirs.value.filter((k) => k !== key)
    : [...showAllDirs.value, key]
}

function isOpen(g: DirGroup) {
  return openDirs.value.includes(normDir(g.dir))
}

/** 点目录行：整组会话收起/展开（状态随 localStorage 记忆）。 */
function toggleCollapse(g: DirGroup) {
  const key = normDir(g.dir)
  openDirs.value = isOpen(g)
    ? openDirs.value.filter((k) => k !== key)
    : [...openDirs.value, key]
  localStorage.setItem(OPEN_KEY, JSON.stringify(openDirs.value))
}

/** 点「会话」标题行：整棵树（目录清单）收起/展开。 */
function toggleTree() {
  treeOpen.value = !treeOpen.value
  localStorage.setItem(TREE_OPEN_KEY, treeOpen.value ? '1' : '0')
}

function openSession(s: SessionSummary) {
  router.push({ path: '/session', query: { id: s.id } })
}

/**
 * 起新会话：`?new=1` 是会话页的「清空重来」信令——不带这个标记时，会话页对无 id 的
 * 入口一律回落到"恢复上次会话"，用户在会话页点「新建会话」看起来毫无反应（同路由
 * 仅 query 变化不会重新挂载组件）。
 */
function startSession(dir: string) {
  if (dir) setWorkDir(dir)
  router.push({ path: '/session', query: dir ? { work_dir: dir, new: '1' } : { new: '1' } })
}

function viewAll(dir: string) {
  router.push({ path: '/history', query: dir ? { work_dir: dir } : {} })
}

/** 从侧栏列表移除该目录（本地记忆；磁盘目录与其中的会话一概不动，重新添加即恢复）。 */
function removeDir(dir: string) {
  if (!dir) return
  customDirs.value = customDirs.value.filter((d) => normDir(d) !== normDir(dir))
  localStorage.setItem(DIRS_KEY, JSON.stringify(customDirs.value))
  removeWorkDir(dir)
  ElMessage.success('已从列表移除「' + dirLabel(dir) + '」（目录与会话未删除，重新添加该目录即恢复）')
}

function addDir() {
  const d = newDir.value.trim()
  if (!d) return
  restoreWorkDir(d)
  if (!customDirs.value.some((x) => normDir(x) === normDir(d))) {
    customDirs.value = [...customDirs.value, d]
    localStorage.setItem(DIRS_KEY, JSON.stringify(customDirs.value))
  }
  newDir.value = ''
  addOpen.value = false
  startSession(d)
}

/** ⋯ 菜单：value 为动作名，el-dropdown 只回传字符串，目录从当前行闭包带入。 */
function onDirCommand(cmd: string, g: DirGroup) {
  switch (cmd) {
    case 'new': return startSession(g.dir)
    case 'all': return viewAll(g.dir)
    case 'prefs': drawerDir.value = g.dir; return
    case 'remove': return removeDir(g.dir)
  }
}

/** 该目录下是否有当前打开的会话（目录行给底色用）。 */
function containsActive(g: DirGroup) {
  return !!activeSessionId.value && g.sessions.some((s) => s.id === activeSessionId.value)
}

function relTime(iso: string) {
  if (!iso) return ''
  const diff = Date.now() - new Date(iso).getTime()
  if (!Number.isFinite(diff) || diff < 0) return ''
  const min = Math.floor(diff / 60000)
  if (min < 1) return '刚刚'
  if (min < 60) return `${min}m`
  const h = Math.floor(min / 60)
  if (h < 24) return `${h}h`
  return `${Math.floor(h / 24)}d`
}
</script>

<template>
  <!-- 高度随内容（不再 flex-1 撑满）：目录少时菜单紧跟其后，不做出一大片空白；
       内容超一屏时收缩（flex-shrink 默认）→ 列表内滚动。 -->
  <div class="flex flex-col min-h-0" :class="treeOpen ? 'pt-1' : 'shrink-0'">
    <!-- 左内边距与目录行/会话行对齐（三者箭头同一条竖线），右侧留给图标按钮。
         WorkBuddy 式分区头：小号灰字「会话 (N)」，计数常显；动作图标收成 ghost 圆角小钮。 -->
    <div class="flex items-center justify-between mx-2 pl-2.5 pr-1 pt-1 pb-0.5 shrink-0">
      <!-- 标题行即总开关：整行左段可点，hover 有底色（此前只有小字本身可点，看不出能点） -->
      <div class="flex items-center gap-1 min-w-0 flex-1 self-stretch py-1 rounded-lg cursor-pointer select-none hover:bg-page transition-colors"
           title="展开/收起会话目录" @click="toggleTree">
        <el-icon class="text-ink-3 shrink-0 text-[10px] transition-transform" :class="treeOpen ? 'rotate-90' : ''"><ArrowRight /></el-icon>
        <span class="text-xs text-ink-3">会话<span v-if="groups.length"> ({{ groups.length }})</span></span>
      </div>
      <div class="flex items-center shrink-0">
        <button v-if="loading" class="w-6 h-6 rounded-md flex items-center justify-center text-ink-3 cursor-default" disabled>
          <el-icon class="animate-spin text-sm"><Loading /></el-icon>
        </button>
        <button class="w-6 h-6 rounded-md flex items-center justify-center text-ink-3 hover:text-primary hover:bg-page transition-colors"
                title="刷新会话列表" @click="load"><el-icon class="text-sm"><Refresh /></el-icon></button>
        <button class="w-6 h-6 rounded-md flex items-center justify-center text-ink-3 hover:text-primary hover:bg-page transition-colors"
                title="新建会话" @click="startSession('')"><el-icon class="text-sm"><Plus /></el-icon></button>
        <button class="w-6 h-6 rounded-md flex items-center justify-center text-ink-3 hover:text-primary hover:bg-page transition-colors"
                title="添加工作目录" @click="addOpen = true"><el-icon class="text-sm"><FolderAdd /></el-icon></button>
      </div>
    </div>

    <div v-show="treeOpen" class="tree-scroll overflow-y-auto min-h-0 pb-2 space-y-0.5">
      <div v-if="!groups.length" class="px-3 py-2 text-xs text-ink-3">暂无会话</div>

      <div v-for="g in groups" :key="g.dir">
        <!-- 目录行（WorkBuddy「空间」式）：圆角 hover 药丸、常规字重，含当前会话的目录给
             品牌软色底；目录配置走右侧 ⋯（hover 显形）。 -->
        <div class="group/dir flex items-center gap-2 mx-2 px-2.5 py-2 rounded-lg transition-colors cursor-pointer select-none"
             :class="containsActive(g) ? 'bg-primary-soft' : 'hover:bg-page'"
             @click="toggleCollapse(g)">
          <el-icon class="text-ink-3 shrink-0 text-[10px] transition-transform"
                   :class="isOpen(g) ? 'rotate-90' : ''"><ArrowRight /></el-icon>
          <el-icon class="shrink-0 text-[15px]" :class="containsActive(g) ? 'text-primary' : 'text-ink-2'">
            <Folder v-if="!isOpen(g)" /><FolderOpened v-else />
          </el-icon>
          <span class="text-[13px] truncate min-w-0 flex-1"
                :class="containsActive(g) ? 'text-primary font-medium' : 'text-ink'"
                :title="g.dir || '默认目录'">{{ g.label }}</span>
          <!-- 右侧元信息：运行中=琥珀点+数，否者纯计数（WorkBuddy 空间行的右对齐小灰字） -->
          <span v-if="g.running" class="flex items-center gap-1 shrink-0 text-[11px] text-[var(--bma-warning)] tabular-nums" title="运行中的会话数">
            <span class="w-1.5 h-1.5 rounded-full bg-[var(--bma-warning)] animate-pulse"></span>{{ g.running }}
          </span>
          <span v-else-if="g.total" class="text-[11px] text-ink-3 shrink-0 tabular-nums">{{ g.total }}</span>

          <el-dropdown trigger="click" @command="(c: string) => onDirCommand(c, g)">
            <el-icon class="shrink-0 text-ink-3 cursor-pointer opacity-0 group-hover/dir:opacity-100 hover:text-primary transition-opacity" @click.stop>
              <MoreFilled />
            </el-icon>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="new"><el-icon><Promotion /></el-icon>在此目录新建会话</el-dropdown-item>
                <el-dropdown-item command="all"><el-icon><Clock /></el-icon>查看全部会话</el-dropdown-item>
                <el-dropdown-item command="prefs" divided><el-icon><Setting /></el-icon>项目偏好与测试助手</el-dropdown-item>
                <!-- 任意目录（含会话目录）都可移除：只影响侧栏列表，磁盘不动，重新添加即恢复。
                     默认目录（空 work_dir）没有可回添的路径，不给入口。 -->
                <el-dropdown-item v-if="g.dir" command="remove">
                  <el-icon><Delete /></el-icon>从列表移除目录
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>

        <!-- 会话行：最多 5 条 + 显示更多（整组收起时全隐）。
             WorkBuddy 式扁平子项：去竖线靠缩进挂层级，选中=软色药丸，标题灰一档、时间右对齐。 -->
        <template v-if="isOpen(g)">
        <div class="ml-[31px] mr-2 space-y-0.5">
          <div
            v-for="s in visibleSessions(g)"
            :key="s.id"
            class="flex items-center gap-2 pl-2.5 pr-2 py-1.5 rounded-lg cursor-pointer transition-colors"
            :class="s.id === activeSessionId ? 'bg-primary-soft' : 'hover:bg-page'"
            :title="s.goal"
            @click="openSession(s)"
          >
            <span class="w-1.5 h-1.5 rounded-full shrink-0" :class="statusDotClass(s.status)"></span>
            <span class="text-xs truncate min-w-0 flex-1" :class="s.id === activeSessionId ? 'text-primary font-medium' : 'text-ink-2'">{{ s.title || s.goal || '(无目标)' }}</span>
            <span class="text-[10px] text-ink-3 shrink-0 tabular-nums" :title="statusText(s.status)">{{ relTime(s.started_at) }}</span>
          </div>

          <div
            v-if="g.sessions.length > SESSIONS_PER_DIR"
            class="pl-2.5 pr-2 py-1 text-[11px] text-ink-3 cursor-pointer hover:text-primary transition-colors"
            @click="toggleMore(g)"
          >
            {{ isShowAll(g) ? '收起' : `显示更多 (${g.sessions.length - SESSIONS_PER_DIR})` }}
          </div>
        </div>
        </template>
      </div>
    </div>

    <!-- 添加工作目录 -->
    <el-dialog v-model="addOpen" title="添加工作目录" width="480px" append-to-body>
      <div class="text-xs text-ink-2 mb-3">新会话将以该目录作为 Agent 的工作根目录；目录会常驻侧栏。</div>
      <WorkDirPicker v-model="newDir" placeholder="选择目录（已有目录 / 浏览 / 手输）"
                     :existing="groups.map((g) => g.dir).filter(Boolean)" />
      <template #footer>
        <el-button @click="addOpen = false">取消</el-button>
        <el-button type="primary" :disabled="!newDir.trim()" @click="addDir">添加并新建会话</el-button>
      </template>
    </el-dialog>

    <WorkDirDrawer v-model:dir="drawerDir" />
  </div>
</template>

<style scoped>
/* 细滚动条（WorkBuddy 式覆盖感）：webkit 系 6px 自定义条；Chromium≥121 里
   scrollbar-width 非 auto 会禁用 ::-webkit-scrollbar，故标准属性只给非 webkit 兜底。 */
.tree-scroll::-webkit-scrollbar {
  width: 6px;
}
.tree-scroll::-webkit-scrollbar-track {
  background: transparent;
}
.tree-scroll::-webkit-scrollbar-thumb {
  background: var(--bma-border);
  border-radius: 3px;
}
.tree-scroll::-webkit-scrollbar-thumb:hover {
  background: var(--bma-text-3);
}
.tree-scroll::-webkit-scrollbar-button {
  display: none;
}
@supports not selector(::-webkit-scrollbar) {
  .tree-scroll {
    scrollbar-width: thin;
    scrollbar-color: var(--bma-border) transparent;
  }
}
</style>
