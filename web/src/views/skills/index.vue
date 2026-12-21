<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  listLearnedSkills,
  getLearnedSkill,
  saveLearnedSkill,
  enableLearnedSkill,
  disableLearnedSkill,
  deleteSkill,
  reforgeSkill,
  listEvolutionLog,
  consolidateSkills,
  type LearnedSkill,
  type SkillTool,
  type EvolutionLogEntry,
} from '@/api/learned'
import { listSkills } from '@/api/skills'
import type { Skill } from '@/types'
import PageHead from '@/components/PageHead.vue'

const activeTab = ref<'all' | 'builtin' | 'scripts' | 'disabled' | 'log'>('all')
const search = ref('')
const skills = ref<LearnedSkill[]>([])
const entries = ref<EvolutionLogEntry[]>([])
const loading = ref(false)
const mutating = ref<string | null>(null)

const builtinSkills = ref<Skill[]>([])
const builtinLoading = ref(false)

/** 当前 tab 下的经验技能（搜索框只过滤技能名/标题/适用场景）。 */
const visibleSkills = computed(() => {
  const k = search.value.trim().toLowerCase()
  return skills.value.filter((s) => {
    if (activeTab.value === 'scripts' && !s.has_tools) return false
    if (activeTab.value === 'disabled' && s.enabled) return false
    if (!k) return true
    return `${s.name} ${s.title} ${s.when_to_use}`.toLowerCase().includes(k)
  })
})

const visibleBuiltin = computed(() => {
  const k = search.value.trim().toLowerCase()
  if (!k) return builtinSkills.value
  return builtinSkills.value.filter((s) => `${s.name} ${s.description || ''}`.toLowerCase().includes(k))
})

const tabCounts = computed(() => ({
  all: skills.value.length,
  builtin: builtinSkills.value.length,
  scripts: skills.value.filter((s) => s.has_tools).length,
  disabled: skills.value.filter((s) => !s.enabled).length,
  log: entries.value.length,
}))

const consolidating = ref(false)

// 多选批量删除：selected 存技能 name（技能名唯一）；列表刷新后按现存项修剪。
const selected = ref<Set<string>>(new Set())
const batchDeleting = ref(false)
const selectedNames = computed(() => skills.value.filter(s => selected.value.has(s.name)).map(s => s.name))
const selectedCount = computed(() => selectedNames.value.length)
const allSelected = computed(() => visibleSkills.value.length > 0 && visibleSkills.value.every((s) => selected.value.has(s.name)))
const someSelected = computed(() => selectedCount.value > 0 && !allSelected.value)

function toggleSelect(name: string, checked: boolean) {
  const next = new Set(selected.value)
  if (checked) next.add(name)
  else next.delete(name)
  selected.value = next
}

function toggleSelectAll(checked: boolean) {
  selected.value = checked ? new Set(visibleSkills.value.map(s => s.name)) : new Set()
}

function clearSelection() {
  selected.value = new Set()
}

// 批量删除：沿用单条 DELETE 端点并发提交（每批 4 个），逐条成功即从列表与选中集移除，
// 全部结束后重拉列表校准；失败项保留选中并提示，避免"看起来删了其实没删"。
async function removeSelected() {
  const names = selectedNames.value.slice()
  if (!names.length) return
  batchDeleting.value = true
  const failed: string[] = []
  let deleted = 0
  try {
    for (let i = 0; i < names.length; i += 4) {
      const chunk = names.slice(i, i + 4)
      const results = await Promise.allSettled(chunk.map(n => deleteSkill(n)))
      results.forEach((r, idx) => {
        if (r.status === 'fulfilled') deleted++
        else failed.push(chunk[idx])
      })
      const gone = new Set(chunk.filter((_, idx) => results[idx].status === 'fulfilled'))
      skills.value = skills.value.filter(s => !gone.has(s.name))
      const next = new Set(selected.value)
      gone.forEach(n => next.delete(n))
      selected.value = next
    }
    if (failed.length) {
      ElMessage.error(`已删除 ${deleted} 个，${failed.length} 个失败：${failed.slice(0, 3).join('、')}${failed.length > 3 ? ' 等' : ''}`)
    } else {
      ElMessage.success(`已删除 ${deleted} 个技能`)
    }
    loadSkills()
  } finally {
    batchDeleting.value = false
  }
}

// 手动触发技能库整理（合并语义重复技能 + 归档零使用技能）；轻量模型调用，可能耗时 1-2 分钟。
async function runConsolidate() {
  consolidating.value = true
  try {
    const res = await consolidateSkills()
    ElMessage.success(res.summary || '整理完成')
    await Promise.all([loadSkills(), loadLog()])
  } catch (e) {
    ElMessage.error('整理失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    consolidating.value = false
  }
}

async function loadBuiltin() {
  builtinLoading.value = true
  try {
    const res = await listSkills()
    builtinSkills.value = res.skills || []
  } catch (e) {
    ElMessage.error('内置技能加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    builtinLoading.value = false
  }
}

const editVisible = ref(false)
const editSaving = ref(false)
const editName = ref('')
const editTitle = ref('')
const editWhenToUse = ref('')
const editContent = ref('')
/** 编辑弹窗「配套脚本」清单（从详情 content 的 frontmatter 解析；可移除，保存时随 PUT 整体替换提交）。 */
const editTools = ref<SkillTool[]>([])

// 宽容解析 SKILL.md frontmatter 的 tools 清单（仅认后端 RenderSkillFrontmatter 产出的
// 固定 YAML 形状：`- path:` / `desc:` / `run:` 二级缩进；解析失败返回空清单，不影响编辑）。
function parseSkillTools(raw: string): SkillTool[] {
  if (!raw.startsWith('---')) return []
  const end = raw.indexOf('\n---', 4)
  if (end < 0) return []
  const tools: SkillTool[] = []
  let cur: SkillTool | null = null
  let inTools = false
  for (const line of raw.slice(4, end).split('\n')) {
    if (!inTools) {
      if (/^tools:\s*$/.test(line)) inTools = true
      continue
    }
    const item = line.match(/^\s+- path:\s*(.+?)\s*$/)
    if (item) {
      cur = { path: item[1], desc: '' }
      tools.push(cur)
      continue
    }
    if (!cur) {
      if (/^\S/.test(line)) inTools = false
      continue
    }
    const desc = line.match(/^\s+desc:\s*(.+?)\s*$/)
    if (desc) { cur.desc = desc[1]; continue }
    const run = line.match(/^\s+run:\s*(.+?)\s*$/)
    if (run) { cur.run = run[1]; continue }
    if (/^\S/.test(line)) { inTools = false; cur = null }
  }
  return tools.filter(t => t.path)
}

async function loadSkills() {
  loading.value = true
  try {
    const res = await listLearnedSkills()
    skills.value = res.skills || []
    // 修剪选中集：已被删除/消失的技能不再算选中。
    if (selected.value.size) {
      const alive = new Set(skills.value.map(s => s.name))
      const next = new Set([...selected.value].filter(n => alive.has(n)))
      if (next.size !== selected.value.size) selected.value = next
    }
  } catch (e) {
    ElMessage.error('技能库加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

async function loadLog() {
  loading.value = true
  try {
    const res = await listEvolutionLog()
    entries.value = res.entries || []
  } catch (e) {
    ElMessage.error('进化日志加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

// 启用/禁用：即时生效于 list_skills 可见性与向量召回。
async function toggle(s: LearnedSkill) {
  mutating.value = s.name
  try {
    if (s.enabled) {
      await disableLearnedSkill(s.name)
      s.enabled = false
      ElMessage.success(`技能 ${s.name} 已禁用`)
    } else {
      await enableLearnedSkill(s.name)
      s.enabled = true
      ElMessage.success(`技能 ${s.name} 已启用`)
    }
  } catch (e) {
    ElMessage.error('操作失败：' + (e instanceof Error ? e.message : String(e)))
    loadSkills()
  } finally {
    mutating.value = null
  }
}

// 手动删除（物理删）：PG 行 + 技能文件 + 退池。成功后立即从列表移除（不等重新拉取），再后台校准。
async function removeSkill(s: LearnedSkill) {
  mutating.value = s.name
  try {
    await deleteSkill(s.name)
    skills.value = skills.value.filter(x => x.name !== s.name)
    if (selected.value.has(s.name)) {
      const next = new Set(selected.value)
      next.delete(s.name)
      selected.value = next
    }
    ElMessage.success(`技能 ${s.name} 已删除`)
    loadSkills()
  } catch (e) {
    ElMessage.error('删除失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    mutating.value = null
  }
}

// 重铸（decision 模型按当前产出契约重写正文）：结构门/评分不过时后端 422，错误即理由，旧内容保留。
async function reforge(s: LearnedSkill) {
  mutating.value = s.name
  try {
    const res = await reforgeSkill(s.name)
    ElMessage.success(res.summary || `技能 ${s.name} 已重铸`)
    loadSkills()
    loadLog()
  } catch (e) {
    ElMessage.error('重铸失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    mutating.value = null
  }
}

// 最近使用人话格式化：空=从未；1 个月内相对天数，之后短日期。
function fmtLastUsed(t?: string) {
  if (!t) return '从未'
  const then = new Date(t).getTime()
  if (Number.isNaN(then)) return ''
  const days = Math.floor((Date.now() - then) / 86400000)
  if (days <= 0) return '今天'
  if (days === 1) return '昨天'
  if (days < 30) return `${days} 天前`
  return new Date(t).toLocaleDateString('zh-CN')
}

async function openEdit(s: LearnedSkill) {
  editName.value = s.name
  editTitle.value = s.title
  editWhenToUse.value = s.when_to_use
  editContent.value = ''
  editVisible.value = true
  try {
    const res = await getLearnedSkill(s.name)
    // 配套脚本清单先于 frontmatter 剥离解析。
    editTools.value = parseSkillTools(res.content)
    // 内容含 frontmatter，编辑框只展示正文（frontmatter 由保存时重建）。
    const idx = res.content.indexOf('---\n\n')
    editContent.value = idx >= 0 ? res.content.slice(idx + 5) : res.content
  } catch (e) {
    editTools.value = []
    ElMessage.error('技能详情加载失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

async function saveEdit() {
  editSaving.value = true
  try {
    await saveLearnedSkill(editName.value, {
      title: editTitle.value,
      when_to_use: editWhenToUse.value,
      content: editContent.value,
      // C4：配套脚本清单随保存整体提交（后端校验 path 并同步删除已移除的 scripts/ 文件）。
      tools: editTools.value.map(t => ({ path: t.path, desc: t.desc, run: t.run })),
    })
    editVisible.value = false
    ElMessage.success('技能已更新')
    loadSkills()
  } catch (e) {
    ElMessage.error('保存失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    editSaving.value = false
  }
}

function kindLabel(kind: string) {
  switch (kind) {
    case 'user_pref': return '用户偏好'
    case 'project_lesson': return '项目经验'
    case 'skill_create': return '技能新建'
    case 'skill_update': return '技能更新'
    case 'skill_dropped': return '技能未沉淀'  // 技能库满，建新被写入门拒绝
    case 'skill_merge': return '技能合并'
    case 'skill_archive': return '技能归档'
    case 'skill_evict': return '冷淘汰'    // 满库确定性淘汰：最冷的 enabled 技能归档腾位
    case 'skill_delete': return '技能删除'  // 手动删除（物理删）
    case 'skill_reforge': return '技能重铸'  // decision 模型按契约重写正文
    case 'consolidate_run': return '整理记录'
    default: return kind
  }
}

function kindType(kind: string) {
  switch (kind) {
    case 'skill_create': return 'success'
    case 'skill_update': return 'warning'
    case 'skill_merge': return 'warning'
    case 'skill_dropped': return 'danger'
    case 'skill_archive': return 'info'
    case 'skill_evict': return 'warning'
    case 'skill_delete': return 'danger'
    case 'skill_reforge': return 'warning'
    case 'consolidate_run': return 'success'
    case 'user_pref': return ''
    case 'project_lesson': return 'info'
    default: return 'info'
  }
}

function fmtTime(t: string) {
  return t ? new Date(t).toLocaleString('zh-CN', { hour12: false }) : ''
}

/** 卡片 ⋯ 菜单：编辑 / 重铸 / 删除（删除与重铸都先确认）。 */
async function onCardCommand(cmd: string, s: LearnedSkill) {
  if (mutating.value) return
  if (cmd === 'edit') {
    await openEdit(s)
    return
  }
  if (cmd === 'reforge') {
    try {
      await ElMessageBox.confirm(
        `用 decision 模型按当前契约重写「${s.title || s.name}」？重写不过质量门时保留旧内容，耗时约 1 分钟。`,
        '重铸技能',
        { confirmButtonText: '重铸', cancelButtonText: '取消', type: 'warning' },
      )
    } catch { return }
    await reforge(s)
    return
  }
  if (cmd === 'delete') {
    try {
      await ElMessageBox.confirm(
        s.enabled ? `确定删除技能 ${s.name}？` : `技能 ${s.name} 已禁用，删除后不可恢复，确定删除？`,
        '删除技能',
        { confirmButtonText: '删除', cancelButtonText: '取消', type: 'warning' },
      )
    } catch { return }
    await removeSkill(s)
  }
}

onMounted(() => {
  loadSkills()
  loadLog()
  loadBuiltin()
})
</script>

<template>
  <div class="wb-bleed min-h-0 overflow-y-auto bg-page p-5 text-ink">
    <PageHead
      title="技能库"
      desc="Worker 可调用的技能 · 带脚本的技能会执行代码"
    >
      <template #actions>
        <button type="button" class="wb-btn-ghost" :disabled="loading" @click="loadSkills(); loadBuiltin()">
          <el-icon :class="{ 'animate-spin': loading }"><Refresh /></el-icon>
          刷新
        </button>
        <button type="button" class="wb-btn-grad" :disabled="consolidating" @click="runConsolidate">
          <el-icon><MagicStick /></el-icon>
          {{ consolidating ? '整理中…' : '立即整理' }}
        </button>
      </template>
    </PageHead>

    <div class="mb-3 flex flex-wrap items-center gap-3">
      <div class="w-[300px] max-w-full">
        <el-input v-model="search" clearable placeholder="搜索技能">
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
      </div>
      <div class="wb-seg">
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': activeTab === 'all' }" @click="activeTab = 'all'">
          全部 <span class="wb-seg-count">{{ tabCounts.all }}</span>
        </button>
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': activeTab === 'builtin' }" @click="activeTab = 'builtin'">
          内置 <span class="wb-seg-count">{{ tabCounts.builtin }}</span>
        </button>
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': activeTab === 'scripts' }" @click="activeTab = 'scripts'">
          带脚本 <span class="wb-seg-count">{{ tabCounts.scripts }}</span>
        </button>
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': activeTab === 'disabled' }" @click="activeTab = 'disabled'">
          已禁用 <span class="wb-seg-count">{{ tabCounts.disabled }}</span>
        </button>
        <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': activeTab === 'log' }" @click="activeTab = 'log'">
          进化日志 <span class="wb-seg-count">{{ tabCounts.log }}</span>
        </button>
      </div>
      <div class="ml-auto text-xs text-ink-3 tabular-nums">
        {{ activeTab === 'builtin' ? visibleBuiltin.length : activeTab === 'log' ? entries.length : visibleSkills.length }} 个技能
      </div>
    </div>

    <div v-if="activeTab !== 'builtin' && activeTab !== 'log'" class="mb-2 flex items-center gap-3 text-[12px]">
      <el-checkbox :model-value="allSelected" :indeterminate="someSelected" :disabled="!visibleSkills.length"
                   @change="(v: string | number | boolean) => toggleSelectAll(!!v)">
        全选
      </el-checkbox>
      <span v-if="selectedCount" class="text-ink-3">已选 {{ selectedCount }} 项</span>
      <button v-if="selectedCount" type="button" class="wb-btn-ghost !h-7 !text-danger" :disabled="batchDeleting" @click="removeSelected">
        <el-icon><Delete /></el-icon>批量删除
      </button>
      <button v-if="selectedCount" type="button" class="text-[11.5px] text-ink-3 hover:text-ink" @click="clearSelection">清空选择</button>
    </div>

    <div v-if="activeTab !== 'builtin' && activeTab !== 'log'" v-loading="loading" class="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
      <article v-for="s in visibleSkills" :key="s.name" class="skill-card relative flex min-h-[178px] flex-col">
        <span class="skill-card-top" />
        <div class="flex items-start gap-2">
          <el-checkbox class="mt-1 shrink-0" :model-value="selected.has(s.name)" :disabled="batchDeleting"
                       @change="(v: string | number | boolean) => toggleSelect(s.name, !!v)" />
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="truncate text-[14px] font-semibold text-ink" :title="s.title">{{ s.title || s.name }}</span>
              <span class="wb-badge wb-badge-primary font-mono">{{ s.name }}</span>
              <span v-if="s.outcome" class="wb-badge" :class="s.outcome === 'success' ? 'wb-badge-success' : 'wb-badge-danger'">
                {{ s.outcome === 'success' ? '成功' : '失败' }}会话
              </span>
            </div>
            <p class="mt-2 line-clamp-2 min-h-[2.6em] text-[12.5px] leading-[1.55] text-ink-2">{{ s.when_to_use || '（未填写适用场景）' }}</p>
          </div>
          <el-switch :model-value="s.enabled" :loading="mutating === s.name" :disabled="mutating === s.name"
                     class="mt-1 shrink-0" @change="() => toggle(s)" />
        </div>

        <div class="mt-auto flex items-center gap-2 border-t border-line pt-2 text-[11.5px] text-ink-3">
          <template v-if="s.has_tools">
            <span class="wb-badge wb-badge-warning">⚙ 携带可执行脚本</span>
          </template>
          <template v-else>
            <span>纯提示词技能</span>
          </template>
          <span class="ml-auto whitespace-nowrap">{{ s.use_count }} 次 · {{ fmtLastUsed(s.last_used_at) }}</span>
          <el-dropdown trigger="click" :disabled="mutating === s.name" @command="(cmd: string) => onCardCommand(cmd, s)">
            <button type="button" class="wb-icon-btn shrink-0" title="更多操作">
              <el-icon><MoreFilled /></el-icon>
            </button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="edit">编辑</el-dropdown-item>
                <el-dropdown-item command="reforge">重铸</el-dropdown-item>
                <el-dropdown-item command="delete" divided>删除</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </article>

      <div v-if="!loading && !visibleSkills.length" class="wb-empty md:col-span-2 xl:col-span-3">
        <el-icon class="wb-empty-icon"><Connection /></el-icon>
        <div class="wb-empty-title">{{ search ? '没有匹配的技能' : '还没有经验技能' }}</div>
        <div>{{ search ? '换个关键词试试' : '有价值的会话（成功或失败）结束后会自动沉淀技能包' }}</div>
      </div>
    </div>

    <div v-else-if="activeTab === 'builtin'" v-loading="builtinLoading" class="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
      <article v-for="s in visibleBuiltin" :key="s.skill_id" class="skill-card relative flex min-h-[160px] flex-col">
        <span class="skill-card-top" />
        <div class="flex items-center gap-2">
          <span class="wb-badge wb-badge-primary">{{ s.domain || '通用' }}</span>
          <span class="truncate text-[14px] font-semibold text-ink">{{ s.name }}</span>
          <span v-if="s.cost" class="wb-badge wb-badge-warning ml-auto">{{ s.cost }}</span>
        </div>
        <p class="mt-2 line-clamp-2 text-[12.5px] leading-[1.55] text-ink-2">{{ s.description || '—' }}</p>
        <div class="mt-auto border-t border-line pt-2 text-[11.5px] text-ink-3">
          <div v-if="s.tool_ref" class="truncate font-mono">工具：{{ s.tool_ref }}</div>
          <div v-if="s.tags?.length" class="mt-1 flex flex-wrap gap-1">
            <span v-for="t in s.tags" :key="t" class="wb-badge">{{ t }}</span>
          </div>
          <div v-if="!s.tool_ref && !s.tags?.length">YAML 内置技能</div>
        </div>
      </article>
      <div v-if="!builtinLoading && !visibleBuiltin.length" class="wb-empty md:col-span-3">
        <div class="wb-empty-title">暂无内置技能</div>
        <div>config/skills.yaml 与插件包注入。</div>
      </div>
    </div>

    <section v-else v-loading="loading" class="wb-panel p-4">
      <el-timeline v-if="entries.length">
        <el-timeline-item v-for="e in entries" :key="e.id" :timestamp="fmtTime(e.created_at)" placement="top">
          <div class="flex flex-wrap items-center gap-2">
            <el-tag size="small" :type="kindType(e.kind)" effect="plain">{{ kindLabel(e.kind) }}</el-tag>
            <span class="text-sm font-semibold text-ink">{{ e.target }}</span>
            <span v-if="e.source_session" class="font-mono text-[10px] text-ink-3">{{ e.source_session }}</span>
          </div>
          <p class="mt-1 text-xs text-ink-2">{{ e.summary }}</p>
        </el-timeline-item>
      </el-timeline>
      <div v-else class="wb-empty">
        <el-icon class="wb-empty-icon"><Clock /></el-icon>
        <div class="wb-empty-title">暂无进化记录</div>
        <div>技能被创建、合并、归档或删除后会写在这里。</div>
      </div>
    </section>

    <el-dialog v-model="editVisible" :title="`编辑技能：${editName}`" width="640px" top="6vh">
      <div class="space-y-3">
        <div>
          <div class="mb-1 text-xs text-ink-2">标题</div>
          <el-input v-model="editTitle" spellcheck="false" />
        </div>
        <div>
          <div class="mb-1 text-xs text-ink-2">适用场景（when_to_use，参与语义召回）</div>
          <el-input v-model="editWhenToUse" type="textarea" :rows="2" spellcheck="false" />
        </div>
        <div>
          <div class="mb-1 text-xs text-ink-2">正文（步骤 / 坑点 / 验证）</div>
          <el-input v-model="editContent" type="textarea" :rows="14" spellcheck="false" class="skill-editor" />
        </div>
        <div v-if="editTools.length">
          <div class="mb-1 text-xs text-ink-2">配套脚本（{{ editTools.length }}）</div>
          <div class="rounded-md border border-line bg-page">
            <div v-for="t in editTools" :key="t.path"
                 class="flex items-center gap-2 border-b border-line px-3 py-2 text-xs last:border-b-0">
              <span class="shrink-0 font-mono text-primary">{{ t.path }}</span>
              <span v-if="t.desc" class="max-w-[40%] shrink-0 truncate text-ink-2" :title="t.desc">{{ t.desc }}</span>
              <span v-if="t.run" class="flex-1 truncate text-right text-ink-3" :title="t.run">{{ t.run }}</span>
              <el-popconfirm title="从该技能中移除此脚本？（scripts/ 下对应文件将一并删除）"
                             confirm-button-text="移除" cancel-button-text="取消"
                             width="260" @confirm="editTools = editTools.filter(x => x.path !== t.path)">
                <template #reference>
                  <el-button size="small" text type="danger" class="!px-1 shrink-0">移除</el-button>
                </template>
              </el-popconfirm>
            </div>
          </div>
          <p class="mt-1 text-[11px] text-ink-3">
            脚本由会话沉淀自动生成；移除脚本在点击「保存」后生效。新增脚本请放入
            config/skills_learned/{{ editName }}/scripts/ 后重新编辑本技能登记。
          </p>
        </div>
      </div>
      <template #footer>
        <el-button @click="editVisible = false">取消</el-button>
        <el-button type="primary" :loading="editSaving" @click="saveEdit">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.line-clamp-2 {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.skill-card {
  padding: 14px 14px 10px;
  border: 1px solid var(--bma-border);
  border-radius: var(--bma-radius);
  background: var(--bma-card);
}
.skill-card-top {
  position: absolute;
  top: 0;
  left: 14px;
  width: 44px;
  height: 2px;
  border-radius: 0 0 2px 2px;
  background: var(--bma-grad-btn);
}
.skill-editor :deep(textarea) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 13px;
  line-height: 1.7;
  background: var(--bma-page);
  color: var(--bma-text);
}
</style>
