<script setup lang="ts">
// WorkDirPicker.vue 工作目录选择器：行内只读展示 + 「选择目录」下拉。
// 首屏就是"已有工作目录"清单（会话用过的目录，由调用方聚合去重）——多数场景是复用旧目录，
// 浏览文件系统是备选；弹窗保留面包屑/手输路径/已有目录三种定位方式。
// 契约仍是 v-model（modelValue/update:modelValue），emit 只在"选定"时发生一次——
// 此前行内是实时输入框，逐字符 emit，调用方若是"改即保存"会把半截路径写进会话。
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { browseFS, pickSystemDir, type BrowseResult } from '@/api/fs'
import { dirBaseName, sameDir, restoreWorkDir } from '@/utils/dir'

const props = defineProps<{
  modelValue: string
  /** 已有工作目录（会话用过的目录，多会话共用同目录的快捷入口，由调用方聚合去重） */
  existing?: string[]
  /** 空值时行内展示的占位文案（如「进程默认目录」） */
  placeholder?: string
}>()
const emit = defineEmits<{ 'update:modelValue': [string] }>()

const open = ref(false)
const loading = ref(false)
const current = ref('') // 当前浏览到的目录（绝对路径）
const parent = ref('') // 上级目录（根目录为空 → 禁用「上级」）
const dirs = ref<BrowseResult['dirs']>([])
const pick = ref('') // 单击选中的子目录（优先于"当前目录"）
const manual = ref('') // 手输/粘贴的路径
const error = ref('')

/** 行内展示值：绑定值优先，否则占位文案（不写死「默认」二字，由调用方定语义）。 */
const display = computed(() => props.modelValue || props.placeholder || '默认目录')
const hasValue = computed(() => !!props.modelValue)

/** 将被选定的目录：单击的子目录优先，否则当前所在目录。 */
const effective = computed(() => pick.value || current.value)

/**
 * 面包屑分段：把当前路径拆成可点击的祖先链，兼容 Windows 盘符（C:\a\b）与 POSIX（/a/b）。
 * 每段携带其绝对路径，点击即 load() 该层。
 */
const crumbs = computed<{ label: string; path: string }[]>(() => {
  const p = current.value
  if (!p) return []
  const isWin = /^[a-zA-Z]:/.test(p)
  const parts = p.split(/[\\/]+/).filter(Boolean)
  const out: { label: string; path: string }[] = []
  let acc = ''
  parts.forEach((seg, i) => {
    if (i === 0) {
      acc = isWin ? seg + '\\' : '/' + seg
    } else {
      acc = acc.endsWith('\\') || acc.endsWith('/') ? acc + seg : acc + (isWin ? '\\' : '/') + seg
    }
    out.push({ label: seg, path: acc })
  })
  return out
})

async function load(p: string) {
  loading.value = true
  error.value = ''
  try {
    const r = await browseFS(p)
    current.value = r.path
    parent.value = r.parent
    dirs.value = r.dirs
    pick.value = ''
    manual.value = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
    ElMessage.error('打开目录失败：' + error.value)
  } finally {
    loading.value = false
  }
}

const picking = ref(false)

/**
 * 「更改」：优先调**系统原生目录选择框**（在服务主机上弹出，即用户眼前的资源管理器式选择器），
 * 拿不到（平台不支持/超时/已有窗口打开）时才退回网页版选择器——原生是主路径，网页版是兜底。
 */
async function chooseDir() {
  if (picking.value) return
  picking.value = true
  try {
    const r = await pickSystemDir()
    if (r.path) {
      select(r.path)
      return
    }
    // path 为空 = 用户在原生的框里点了取消：不改变现值，也不再弹第二个框。
  } catch (e) {
    const msg = e instanceof Error ? e.message : String(e)
    // 501/504/409：原生不可用 → 退回网页版选择器（并说明原因，用户知道发生了什么）。
    error.value = ''
    open.value = true
    ElMessage.warning('系统选择器不可用，已切换为网页版选择（' + msg + '）')
  } finally {
    picking.value = false
  }
}

function openDialog() {
  error.value = ''
  open.value = true
}

/** 选定目录的统一出口：显式选定 = 重新纳入工作目录列表（撤销此前的「从列表移除」）。 */
function select(d: string) {
  restoreWorkDir(d)
  emit('update:modelValue', d)
}

// 打开时定位到：绑定值 → 上次浏览位置（都不行则交给后端回默认根，如盘符列表）。
watch(open, (v) => {
  if (v) load(props.modelValue || current.value || '')
})

/** 手输路径：直接尝试打开该目录（非法路径就地红字提示，不再是一行 console 里的报错）。 */
function goManual() {
  const t = manual.value.trim()
  if (!t) return
  void load(t)
}

function confirm() {
  const target = effective.value
  if (!target) return
  select(target)
  open.value = false
}

/** 清除本会话目录 → 回落进程默认目录（后端空串语义）。 */
function useDefault() {
  emit('update:modelValue', '')
  open.value = false
}

/** 快捷选中已有目录：直接选定，不再要求逐级进入。 */
function pickExisting(d: string) {
  select(d)
  open.value = false
}

/** 下拉命令：已有目录直接选定；其余三种入口复用旧路径（原生选择器 / 网页版弹窗 / 清空）。 */
function onCommand(cmd: { kind: string; dir?: string }) {
  if (cmd.kind === 'dir' && cmd.dir) return pickExisting(cmd.dir)
  if (cmd.kind === 'browse') return void chooseDir()
  if (cmd.kind === 'manual') return openDialog()
  if (cmd.kind === 'default') return useDefault()
}
</script>

<template>
  <div class="workdir-picker">
    <!-- 单一大入口：名称与路径同属一个点击目标，避免“路径文本 + 小按钮”的拼搭感。 -->
    <el-dropdown trigger="click" popper-class="workdir-popper" @command="onCommand">
      <button type="button" class="workdir-trigger" :class="{ 'has-value': hasValue }" :disabled="picking">
        <span class="trigger-icon">
          <el-icon v-if="picking" class="animate-spin"><Loading /></el-icon>
          <el-icon v-else><FolderOpened /></el-icon>
        </span>
        <span class="trigger-copy">
          <span class="trigger-title">{{ picking ? '正在打开系统选择器…' : (hasValue ? dirBaseName(modelValue) : display) }}</span>
          <span class="trigger-subtitle">{{ hasValue ? modelValue : '选择已有目录，或浏览本机文件夹' }}</span>
        </span>
        <el-icon class="trigger-arrow"><ArrowDown /></el-icon>
      </button>
      <template #dropdown>
        <el-dropdown-menu class="workdir-menu">
          <div v-if="existing?.length" class="menu-section-label">已有工作目录</div>
          <el-dropdown-item v-for="d in existing || []" :key="d"
                            :command="{ kind: 'dir', dir: d }" :title="d">
            <span class="dd-item">
              <span class="dd-folder"><el-icon><Folder /></el-icon></span>
              <span class="dd-copy">
                <span class="dd-name">{{ dirBaseName(d) }}</span>
                <span class="dd-path">{{ d }}</span>
              </span>
              <el-icon v-if="sameDir(d, modelValue)" class="dd-check"><Check /></el-icon>
            </span>
          </el-dropdown-item>
          <el-dropdown-item :command="{ kind: 'browse' }" :divided="!!existing?.length">
            <span class="menu-action"><el-icon><FolderOpened /></el-icon><span><b>浏览其它目录</b><small>使用系统目录选择器</small></span></span>
          </el-dropdown-item>
          <el-dropdown-item :command="{ kind: 'manual' }">
            <span class="menu-action"><el-icon><EditPen /></el-icon><span><b>手动输入路径</b><small>粘贴完整路径并逐级浏览</small></span></span>
          </el-dropdown-item>
          <el-dropdown-item v-if="hasValue" :command="{ kind: 'default' }">
            <span class="menu-action"><el-icon><Refresh /></el-icon><span><b>使用默认目录</b><small>清除当前目录选择</small></span></span>
          </el-dropdown-item>
        </el-dropdown-menu>
      </template>
    </el-dropdown>

    <el-dialog v-model="open" class="workdir-dialog" width="640px" top="8vh" append-to-body>
      <template #header>
        <div class="dialog-heading">
          <span class="dialog-heading-icon"><el-icon><FolderOpened /></el-icon></span>
          <div>
            <div class="dialog-title">选择工作目录</div>
            <div class="dialog-subtitle">选择已有目录，或浏览本机文件夹</div>
          </div>
        </div>
      </template>

      <div class="picker-section">
        <div class="section-label">完整路径</div>
        <el-input v-model="manual" placeholder="输入或粘贴路径，例如 D:\data\project" clearable @keyup.enter="goManual">
          <template #prefix><el-icon><EditPen /></el-icon></template>
          <template #append><el-button @click="goManual">转到</el-button></template>
        </el-input>
      </div>

      <div class="picker-section">
        <div class="section-label">当前位置</div>
        <div class="crumbs" :title="current">
          <template v-for="(c, i) in crumbs" :key="c.path">
            <span v-if="i > 0" class="sep">›</span>
            <button type="button" class="crumb" @click="load(c.path)">{{ c.label }}</button>
          </template>
          <span v-if="!crumbs.length" class="crumb-placeholder">选择盘符 / 根目录</span>
          <el-icon v-if="loading" class="ml-2 animate-spin text-ink-3"><Loading /></el-icon>
        </div>
      </div>

      <div v-if="existing?.length" class="picker-section">
        <div class="section-label">快速选择</div>
        <div class="recent-list">
          <button v-for="d in existing" :key="d" type="button" class="recent-item" :title="d" @click="pickExisting(d)">
            <el-icon><Folder /></el-icon>
            <span class="recent-copy"><b>{{ dirBaseName(d) }}</b><small>{{ d }}</small></span>
          </button>
        </div>
      </div>

      <div class="picker-section directory-browser">
        <div class="section-label browser-label">
          <span>子目录</span><span class="section-hint">单击选中，双击进入</span>
        </div>
        <el-scrollbar max-height="280px">
          <button v-for="d in dirs" :key="d.path" type="button" class="dir-item" :class="{ active: pick === d.path }"
                  :title="d.path" @dblclick="load(d.path)" @click="pick = d.path">
            <el-icon><Folder /></el-icon>
            <span class="dir-copy"><b>{{ d.name }}</b><small>{{ d.path }}</small></span>
            <el-icon v-if="pick === d.path" class="dir-selected"><Check /></el-icon>
          </button>
          <el-empty v-if="!dirs.length && !loading" description="此目录没有子目录" :image-size="48" />
        </el-scrollbar>
      </div>

      <template #footer>
        <div class="footer">
          <div class="footer-target" :title="effective">
            <span>将选择</span><b>{{ effective || '尚未选择目录' }}</b>
          </div>
          <div class="footer-actions">
            <el-button v-if="hasValue" text @click="useDefault">使用默认目录</el-button>
            <el-button @click="open = false">取消</el-button>
            <el-button type="primary" :disabled="!effective" @click="confirm">选定目录</el-button>
          </div>
        </div>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.workdir-picker { min-width: 0; width: 100%; }
.workdir-trigger {
  width: 100%;
  min-height: 58px;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px 14px;
  border: 1px solid var(--bma-border);
  border-radius: 10px;
  background: var(--bma-card);
  color: var(--bma-text);
  text-align: left;
  cursor: pointer;
  transition: border-color .16s ease, box-shadow .16s ease, background .16s ease;
}
.workdir-trigger:hover { border-color: var(--bma-primary); box-shadow: 0 0 0 3px var(--bma-primary-soft); }
.workdir-trigger:focus-visible,
.recent-item:focus-visible,
.dir-item:focus-visible,
.crumb:focus-visible { outline: 2px solid var(--bma-primary); outline-offset: 2px; }
.workdir-trigger:disabled { cursor: wait; opacity: .72; }
.trigger-icon {
  width: 34px;
  height: 34px;
  display: grid;
  place-items: center;
  flex-shrink: 0;
  border-radius: 9px;
  background: var(--bma-primary-soft);
  color: var(--bma-primary);
  font-size: 17px;
}
.trigger-copy { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 3px; }
.trigger-title { font-size: 13px; line-height: 1.25; font-weight: 650; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.trigger-subtitle { color: var(--bma-text-3); font-size: 11px; line-height: 1.25; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.trigger-arrow { flex-shrink: 0; color: var(--bma-text-3); }
.picker-section { margin-bottom: 18px; }
.picker-section:last-child { margin-bottom: 0; }
.section-label { margin-bottom: 8px; color: var(--bma-text-2); font-size: 12px; font-weight: 650; }
.section-hint { color: var(--bma-text-3); font-size: 11px; font-weight: 400; }
.browser-label { display: flex; align-items: center; justify-content: space-between; }
.crumbs {
  min-height: 38px;
  display: flex;
  align-items: center;
  gap: 3px;
  overflow-x: auto;
  white-space: nowrap;
  padding: 6px 10px;
  border: 1px solid var(--bma-border);
  border-radius: 8px;
  background: var(--bma-page);
  font-size: 12px;
}
.crumb { color: var(--bma-primary); background: none; border: none; cursor: pointer; padding: 3px 5px; border-radius: 4px; }
.crumb:hover { background: var(--bma-primary-soft); }
.crumb-placeholder, .sep { color: var(--bma-text-3); }
.recent-list { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; }
.recent-item {
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 10px;
  border: 1px solid var(--bma-border);
  border-radius: 9px;
  background: var(--bma-card);
  color: var(--bma-text-2);
  text-align: left;
  cursor: pointer;
}
.recent-item:hover { border-color: var(--bma-primary); color: var(--bma-primary); background: var(--bma-primary-soft); }
.recent-copy, .dir-copy { min-width: 0; display: flex; flex: 1; flex-direction: column; gap: 3px; }
.recent-copy b, .dir-copy b { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--bma-text); font-size: 12px; font-weight: 600; }
.recent-copy small, .dir-copy small { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--bma-text-3); font-size: 10px; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
.directory-browser { padding: 12px; border: 1px solid var(--bma-border); border-radius: 10px; background: var(--bma-page); }
.dir-item {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 10px;
  border: 1px solid transparent;
  border-radius: 8px;
  background: transparent;
  color: var(--bma-text-2);
  text-align: left;
  cursor: pointer;
}
.dir-item:hover { background: var(--bma-card); }
.dir-item.active { border-color: var(--bma-primary); background: var(--bma-primary-soft); color: var(--bma-primary); }
.dir-selected { flex-shrink: 0; color: var(--bma-primary); }
.footer { display: flex; align-items: center; justify-content: space-between; gap: 16px; }
.footer-target { min-width: 0; display: flex; flex-direction: column; gap: 3px; }
.footer-target span { color: var(--bma-text-3); font-size: 10px; }
.footer-target b { max-width: 300px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--bma-text-2); font-size: 11px; font-weight: 500; }
.footer-actions { display: flex; align-items: center; gap: 4px; flex-shrink: 0; }
.dd-item { display: flex; align-items: center; gap: 10px; width: 100%; min-width: 0; padding: 3px 0; }
.dd-folder { width: 30px; height: 30px; display: grid; place-items: center; flex-shrink: 0; border-radius: 8px; background: var(--bma-primary-soft); color: var(--bma-primary); }
.dd-copy { min-width: 0; display: flex; flex: 1; flex-direction: column; gap: 2px; }
.dd-name { color: var(--bma-text); font-size: 12px; font-weight: 600; }
.dd-path { color: var(--bma-text-3); font-size: 10px; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.dd-check { flex-shrink: 0; color: var(--bma-primary); }
.menu-action { display: flex; align-items: center; gap: 10px; padding: 3px 0; }
.menu-action > .el-icon { color: var(--bma-text-2); font-size: 16px; }
.menu-action > span { display: flex; flex-direction: column; gap: 2px; }
.menu-action b { color: var(--bma-text); font-size: 12px; font-weight: 600; }
.menu-action small { color: var(--bma-text-3); font-size: 10px; }
:global(.workdir-popper) { min-width: 360px; max-width: min(440px, calc(100vw - 24px)); border-radius: 12px; box-shadow: 0 12px 36px rgba(15, 23, 42, .14); }
:global(.workdir-popper .el-dropdown-menu) { padding: 8px; }
:global(.workdir-popper .el-dropdown-menu__item) { min-height: 48px; padding: 6px 10px; border-radius: 8px; line-height: 1.3; }
:global(.workdir-popper .el-dropdown-menu__item:hover) { background: var(--bma-primary-soft); }
:global(.workdir-popper .menu-section-label) { padding: 4px 10px 7px; color: var(--bma-text-3); font-size: 10px; font-weight: 600; }
:global(.workdir-dialog) { max-width: calc(100vw - 32px); border-radius: 16px; overflow: hidden; box-shadow: 0 24px 64px rgba(15, 23, 42, .18); }
:global(.workdir-dialog .el-dialog__header) { margin: 0; padding: 20px 24px; border-bottom: 1px solid var(--bma-border); }
:global(.workdir-dialog .el-dialog__body) { max-height: calc(84vh - 150px); overflow-y: auto; padding: 22px 24px; color: var(--bma-text); }
:global(.workdir-dialog .el-dialog__footer) { padding: 14px 24px; border-top: 1px solid var(--bma-border); background: var(--bma-page); }
:global(.workdir-dialog .el-input__wrapper) { min-height: 40px; border-radius: 8px; }
.dialog-heading { display: flex; align-items: center; gap: 12px; }
.dialog-heading-icon { width: 38px; height: 38px; display: grid; place-items: center; border-radius: 10px; background: var(--bma-primary-soft); color: var(--bma-primary); font-size: 19px; }
.dialog-title { color: var(--bma-text); font-size: 17px; font-weight: 700; }
.dialog-subtitle { margin-top: 3px; color: var(--bma-text-3); font-size: 11px; }
@media (max-width: 640px) {
  .recent-list { grid-template-columns: 1fr; }
  .footer { align-items: flex-end; }
  .footer-target { display: none; }
  .footer-actions { width: 100%; justify-content: flex-end; }
}
</style>
