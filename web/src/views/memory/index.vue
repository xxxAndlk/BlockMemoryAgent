<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { SessionSummary } from '@/types'
import { listSessions } from '@/api/session'
import { getProfile, getProjectPreferences } from '@/api/preferences'
import {
  listLearnedSkills,
  listEvolutionLog,
  type LearnedSkill,
  type EvolutionLogEntry,
} from '@/api/learned'
import { listEvolutionPrompts, setEvolutionPrompt, type RoleEvolutionPrompt } from '@/api/evolution'
import { normDir } from '@/utils/dir'
import PageHead from '@/components/PageHead.vue'

const sessions = ref<SessionSummary[]>([])
const skills = ref<LearnedSkill[]>([])
const entries = ref<EvolutionLogEntry[]>([])
const profile = ref('')
const projectPref = ref('')
const evolutionPrompts = ref<RoleEvolutionPrompt[]>([])
const loading = ref(false)
// 左栏两个视图：经验技能（设计图默认）/ 沉淀时间线（保留底账可追溯）。
const leftTab = ref<'skills' | 'timeline'>('skills')

// 角色自进化准则：内联编辑状态（同一时间只编辑一个角色）
const EVOLUTION_MAX_LEN = 300
const editingRoleId = ref('')
const editingContent = ref('')
const evolutionSaving = ref(false)
const editingTooLong = computed(() => editingContent.value.length > EVOLUTION_MAX_LEN)

function startEditEvolution(p: RoleEvolutionPrompt) {
  editingRoleId.value = p.role_id
  editingContent.value = p.content
}

function cancelEditEvolution() {
  editingRoleId.value = ''
  editingContent.value = ''
}

async function saveEvolution(p: RoleEvolutionPrompt) {
  if (editingTooLong.value || evolutionSaving.value) return
  evolutionSaving.value = true
  try {
    const saved = await setEvolutionPrompt(p.role_id, editingContent.value)
    const idx = evolutionPrompts.value.findIndex((x) => x.role_id === p.role_id)
    if (idx >= 0) evolutionPrompts.value[idx] = saved
    cancelEditEvolution()
    ElMessage.success(`已保存 ${saved.role_name || saved.role_id} 的自进化准则`)
  } catch (e) {
    ElMessage.error('保存失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    evolutionSaving.value = false
  }
}

// 项目筛选：'' = 全部项目；否则为某 work_dir
const project = ref('')
// 类型筛选：'' = 全部
const kind = ref('')

const kindOptions = [
  { value: '', label: '全部' },
  { value: 'user_pref', label: '用户偏好' },
  { value: 'project_lesson', label: '项目经验' },
  { value: 'skill_create', label: '技能新建' },
  { value: 'skill_update', label: '技能更新' },
]

// 会话 id → work_dir 映射：记忆条目的项目归属经 source_session 反查
const sessionDir = computed(() => {
  const m = new Map<string, string>()
  for (const s of sessions.value) m.set(s.id, s.work_dir || '')
  return m
})

const projectOptions = computed(() => {
  // 归一化去重：同一目录的不同写法（尾斜杠/盘符大小写）合成一个选项。
  const seen = new Map<string, string>()
  for (const s of sessions.value) {
    const d = s.work_dir || ''
    const k = normDir(d)
    if (!seen.has(k)) seen.set(k, d)
  }
  const dirs = [...seen.values()].sort()
  return [{ value: '', label: '全部项目' }, ...dirs.map((d) => ({ value: d, label: d || '默认目录' }))]
})

// 无 source_session / 反查不到会话 = 全局条目，仅「全部项目」可见
function inProject(sourceSession?: string) {
  if (!project.value) return true
  if (!sourceSession) return false
  // 按规范化路径归属：会话目录可改，写法差异不该让历史条目"消失"。
  return normDir(sessionDir.value.get(sourceSession)) === normDir(project.value)
}

const filteredEntries = computed(() =>
  entries.value.filter((e) => inProject(e.source_session) && (!kind.value || e.kind === kind.value))
)

const filteredSkills = computed(() => skills.value.filter((s) => inProject(s.source_session)))

const stats = computed(() => ({
  skillTotal: filteredSkills.value.length,
  skillEnabled: filteredSkills.value.filter((s) => s.enabled).length,
  entryTotal: filteredEntries.value.length,
  sessionTotal: new Set(
    filteredEntries.value.map((e) => e.source_session).filter(Boolean)
  ).size,
}))

async function load() {
  loading.value = true
  try {
    const [sRes, skRes, logRes, pfRes, evRes] = await Promise.allSettled([
      listSessions(),
      listLearnedSkills(),
      listEvolutionLog(200),
      getProfile(),
      listEvolutionPrompts(),
    ])
    sessions.value = sRes.status === 'fulfilled' ? sRes.value || [] : []
    skills.value = skRes.status === 'fulfilled' ? skRes.value.skills || [] : []
    entries.value = logRes.status === 'fulfilled' ? logRes.value.entries || [] : []
    profile.value = pfRes.status === 'fulfilled' ? pfRes.value.content || '' : ''
    evolutionPrompts.value = evRes.status === 'fulfilled' ? evRes.value.prompts || [] : []
  } catch (e) {
    ElMessage.error('记忆数据加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

async function loadProjectPref() {
  if (!project.value) {
    projectPref.value = ''
    return
  }
  try {
    const res = await getProjectPreferences(project.value)
    projectPref.value = res.content || ''
  } catch {
    projectPref.value = ''
  }
}

watch(project, loadProjectPref)
onMounted(load)

function kindLabel(k: string) {
  return kindOptions.find((o) => o.value === k)?.label || k
}

function fmtTime(t: string) {
  return t ? new Date(t).toLocaleString('zh-CN', { hour12: false }) : ''
}

// 摘要：取前 8 行非空行
function summarize(text: string) {
  return text.split('\n').filter((l) => l.trim()).slice(0, 8).join('\n')
}
</script>

<template>
  <div class="wb-bleed min-h-0 overflow-y-auto bg-page p-5 text-ink" v-loading="loading">
    <PageHead
      title="记忆中心"
      desc="经验技能 · 角色自进化准则 · 画像与项目偏好摘要"
    >
      <template #actions>
        <button type="button" class="wb-btn-ghost" @click="$router.push('/profile')">
          <el-icon><EditPen /></el-icon>编辑画像
        </button>
        <button type="button" class="wb-btn-ghost" @click="$router.push('/skills')">
          <el-icon><Connection /></el-icon>管理技能
        </button>
      </template>
    </PageHead>

    <!-- 筛选条：项目 / 记忆类型 -->
    <div class="mb-3 flex flex-wrap items-center gap-3">
      <div class="w-[260px] max-w-full">
        <el-select v-model="project" size="default" placeholder="全部项目" class="!w-full">
          <el-option v-for="o in projectOptions" :key="o.value" :value="o.value" :label="o.label" />
        </el-select>
      </div>
      <div class="wb-seg">
        <button v-for="o in kindOptions" :key="o.value" type="button" class="wb-seg-item"
                :class="{ 'wb-seg-item-on': kind === o.value }" @click="kind = o.value">
          {{ o.label }}
        </button>
      </div>
      <div class="ml-auto text-xs text-ink-3 tabular-nums">{{ filteredEntries.length }} 条沉淀 · {{ filteredSkills.length }} 个技能</div>
    </div>

    <!-- 四指标：保留旧版统计，方便一眼看规模 -->
    <div class="mb-4 grid grid-cols-2 gap-3 lg:grid-cols-4">
      <div v-for="m in [
        { label: '经验技能', value: stats.skillTotal, cls: 'text-ink' },
        { label: '启用中', value: stats.skillEnabled, cls: 'text-success' },
        { label: '沉淀条目', value: stats.entryTotal, cls: 'text-primary' },
        { label: '涉及会话', value: stats.sessionTotal, cls: 'text-ink' },
      ]" :key="m.label" class="wb-panel px-4 py-3">
        <div class="text-[11.5px] text-ink-3">{{ m.label }}</div>
        <div class="mt-1 text-[22px] font-semibold tabular-nums" :class="m.cls">{{ m.value }}</div>
      </div>
    </div>

    <div class="grid gap-4 xl:grid-cols-[minmax(0,1fr)_360px]">
      <!-- 左：经验技能 / 时间线 + 角色准则 -->
      <div class="min-w-0 space-y-4">
        <section class="wb-panel overflow-hidden">
          <div class="wb-panel-head">
            <span class="wb-panel-title">经验技能</span>
            <span class="wb-panel-sub ml-auto">{{ filteredSkills.length }} 条 · 从完成任务里自动提炼</span>
          </div>
          <div class="flex items-center gap-2 border-b border-line px-4 py-2">
            <div class="wb-seg">
              <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': leftTab === 'skills' }" @click="leftTab = 'skills'">技能</button>
              <button type="button" class="wb-seg-item" :class="{ 'wb-seg-item-on': leftTab === 'timeline' }" @click="leftTab = 'timeline'">沉淀时间线</button>
            </div>
          </div>

          <template v-if="leftTab === 'skills'">
            <div v-for="s in filteredSkills" :key="s.name" class="wb-row wb-row-divided !items-start !py-3">
              <span class="wb-dot mt-1.5" :class="s.enabled ? 'wb-dot-success' : ''" />
              <span class="min-w-0 flex-1">
                <span class="flex items-center gap-2">
                  <span class="truncate text-[13px] font-medium">{{ s.title || s.name }}</span>
                  <span class="wb-badge shrink-0" :class="s.enabled ? 'wb-badge-success' : ''">{{ s.enabled ? '启用' : '禁用' }}</span>
                  <span v-if="s.has_tools" class="wb-badge wb-badge-warning shrink-0">⚙ 脚本</span>
                </span>
                <span class="mt-0.5 block line-clamp-2 text-[11.5px] leading-[1.5] text-ink-3">{{ s.when_to_use || '（未填写适用场景）' }}</span>
              </span>
              <span class="shrink-0 text-right text-[11.5px] text-ink-3">
                <span class="block">{{ s.use_count }} 次</span>
                <span class="block">{{ fmtTime(s.updated_at) }}</span>
              </span>
            </div>
            <div v-if="!filteredSkills.length" class="wb-empty">
              <el-icon class="wb-empty-icon"><Connection /></el-icon>
              <div class="wb-empty-title">当前筛选下暂无经验技能</div>
              <div>有价值的会话结束后会自动沉淀技能包。</div>
            </div>
          </template>

          <div v-else class="p-4">
            <el-timeline v-if="filteredEntries.length">
              <el-timeline-item v-for="e in filteredEntries" :key="e.id" :timestamp="fmtTime(e.created_at)" placement="top">
                <div class="flex flex-wrap items-center gap-2">
                  <el-tag size="small" effect="plain">{{ kindLabel(e.kind) }}</el-tag>
                  <span class="text-sm font-semibold">{{ e.target }}</span>
                  <span v-if="e.source_session" class="font-mono text-[10px] text-ink-3">{{ e.source_session }}</span>
                </div>
                <p class="mt-1 text-xs text-ink-2">{{ e.summary }}</p>
              </el-timeline-item>
            </el-timeline>
            <div v-else class="wb-empty">当前筛选下暂无沉淀条目。</div>
          </div>
        </section>

        <!-- 角色自进化准则：每角色一条 ≤300 字抽象行为准则 -->
        <section class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title">角色自进化准则</span>
            <span class="wb-panel-sub ml-auto">≤ {{ EVOLUTION_MAX_LEN }} 字 · 每轮注入该角色系统提示词</span>
          </div>
          <div class="divide-y divide-line">
            <div v-for="p in evolutionPrompts" :key="p.role_id" class="px-4 py-3">
              <div class="flex items-center gap-2">
                <span class="wb-dot wb-dot-primary" />
                <span class="text-[13px] font-medium">{{ p.role_name || p.role_id }}</span>
                <span v-if="p.updated_at" class="text-[10.5px] text-ink-3">{{ fmtTime(p.updated_at) }}</span>
                <button v-if="editingRoleId !== p.role_id" type="button" class="ml-auto text-[11.5px] text-primary hover:underline"
                        @click="startEditEvolution(p)">编辑</button>
              </div>
              <template v-if="editingRoleId === p.role_id">
                <el-input v-model="editingContent" type="textarea" autosize class="mt-2"
                          placeholder="输入该角色的行为准则（≤300 字）" />
                <div class="mt-1 flex items-center justify-between">
                  <span class="text-[10px]" :class="editingTooLong ? 'text-danger' : 'text-ink-3'">{{ editingContent.length }}/{{ EVOLUTION_MAX_LEN }}</span>
                  <div class="flex gap-1">
                    <button type="button" class="wb-btn-ghost !h-7" @click="cancelEditEvolution">取消</button>
                    <button type="button" class="wb-btn-grad !h-7" :disabled="editingTooLong || evolutionSaving" @click="saveEvolution(p)">
                      {{ evolutionSaving ? '保存中…' : '保存' }}
                    </button>
                  </div>
                </div>
              </template>
              <p v-else-if="p.content" class="mt-1 whitespace-pre-wrap break-all font-mono text-[11.5px] leading-5 text-ink-2">{{ p.content }}</p>
              <p v-else class="mt-1 text-[11.5px] text-ink-3">暂无准则（AI 会在使用中自行沉淀）</p>
            </div>
            <div v-if="!evolutionPrompts.length" class="wb-empty">暂无角色</div>
          </div>
        </section>
      </div>

      <!-- 右：画像 / 项目偏好摘要 -->
      <div class="space-y-4">
        <section class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title">用户画像摘要</span>
            <router-link to="/profile" class="ml-auto text-[11.5px] text-primary hover:underline">编辑 ›</router-link>
          </div>
          <div class="p-4">
            <pre v-if="profile" class="max-h-[220px] overflow-y-auto whitespace-pre-wrap break-all rounded-sm bg-sunken p-3 font-mono text-[11.5px] leading-5 text-ink-2">{{ summarize(profile) }}</pre>
            <div v-else class="wb-empty !py-8">暂无画像内容</div>
          </div>
        </section>

        <section class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title">项目偏好摘要</span>
            <router-link to="/projects" class="ml-auto text-[11.5px] text-primary hover:underline">编辑 ›</router-link>
          </div>
          <div class="p-4">
            <div class="mb-2 truncate font-mono text-[11px] text-ink-3" :title="project">{{ project || '全部项目' }}</div>
            <pre v-if="projectPref" class="max-h-[220px] overflow-y-auto whitespace-pre-wrap break-all rounded-sm bg-sunken p-3 font-mono text-[11.5px] leading-5 text-ink-2">{{ summarize(projectPref) }}</pre>
            <div v-else class="wb-empty !py-8">{{ project ? '该项目暂无偏好内容' : '选一个项目查看它的偏好' }}</div>
          </div>
        </section>

        <div class="wb-note text-[11px]">
          <el-icon class="shrink-0"><InfoFilled /></el-icon>
          <span>用户画像与项目偏好会在每轮请求尾部动态注入；判断与记忆写入由「记忆中心」自动维护。</span>
        </div>
      </div>
    </div>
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
