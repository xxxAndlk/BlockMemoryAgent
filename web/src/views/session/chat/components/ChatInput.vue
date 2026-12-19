<script setup lang="ts">
import { ref, computed, reactive, watch, nextTick, onUnmounted } from 'vue'
import { ElMessage } from 'element-plus'
import type { WireImage, SessionGear, SessionThinking, TrustMode, Session, SessionRunMode, SessionDirectiveSpec, SessionDirective } from '@/types'
import { setTrustMode, setSessionGear, setSessionThinking, setSessionPlugins, setSessionSkills, setSessionModel, getSessionDirective, setSessionDirective } from '@/api/session'
import { useModelSelection } from '@/composables/useModelSelection'
import { switchModel } from '@/api/models'
import type { RoleModelStatus, ModelEntryView, RoleApplyResult, AddModelRequest } from '@/api/models'
import { usePluginSelection } from '@/composables/usePluginSelection'
import { useSkillSelection } from '@/composables/useSkillSelection'
import { useRouter } from 'vue-router'
import WorkDirPicker from '@/components/WorkDirPicker.vue'
import ModelConfigDialog from '@/components/ModelConfigDialog.vue'
import { useWorkDir } from '@/composables/useWorkDir'
import { dirBaseName, sameDir } from '@/utils/dir'
import { convertXlsxToCsv } from '@/utils/sheetConvert'
import { formatTokens } from '@/utils/tokens'

const props = defineProps<{
  loading?: boolean
  /** 当前会话：绑定后档位/思考强度/信任模式下拉变为"即时切换后端"（原本在会话头，2026-09-16 移入对话栏） */
  session?: Session | null
  sessionActive?: boolean
  /** 注入提示开关：仅真 running 为 true。sessionActive 还含 awaiting_clarify/awaiting_child
   * （会话活着、可发送），但那时发送是澄清答复/唤醒新消息，不是即时注入当前执行。 */
  injectHint?: boolean
  /** 运行中（session.status==='running' 且无销毁倒计时）：发送按钮切换为红色「停止」。 */
  running?: boolean
  /** 有真实待澄清提问（clarifyPending 非空）。注意 awaiting_clarify 状态亦承载"已停止"停放态，
   *  该态没有提问——两者必须靠本 prop 区分（停放态走普通发送=续跑，不是答复）。 */
  clarifyActive?: boolean
  inputTokens?: number
  outputTokens?: number
  /** 是否绑定了会话（有 activeSession）。区别于 sessionActive=运行中：
   * 已完成的会话同样"有本会话目录"，不能因为没在跑就显示成"新会话目录"。 */
  sessionBound?: boolean
  /** 工作目录：有会话=本会话目录；无会话=新会话默认目录（空串=服务端默认工作目录 agent.default_workdir） */
  workDir?: string
  /** 目录保存中（请求在途，按钮转圈） */
  workDirSaving?: boolean
  /** 已有工作目录（选择器里可直接复用的旧目录） */
  knownDirs?: string[]
}>()

const emit = defineEmits<{
  (e: 'submit', content: string, images: WireImage[], files: File[], gear: SessionGear, thinking: SessionThinking, plugins: string[], skills: string[], directive: SessionDirectiveSpec | null, model: string): void
  (e: 'new-session'): void
  (e: 'update-workdir', dir: string): void
  (e: 'stop'): void
  /** 会话级热设置（档位/思考/信任/模型）切换成功后回写父级会话快照：
   *  组件重挂（对话↔监控切换、选中子 Agent 再回主会话）时以回写值回显，
   *  不再弹回旧档。 */
  (e: 'session-updated', patch: { gear?: SessionGear; thinking?: SessionThinking; trust_mode?: TrustMode; model?: string }): void
}>()

const content = ref('')

// 服务端默认工作目录（新建会话不选目录时的落盘根）：会话页挂载时经 /api/capabilities 填好，
// 这里只读来渲染目录选择器占位——用户建会话前就知道文件会写到哪个目录。
const { defaultDir } = useWorkDir()

// 待澄清语境（2026-09-20）：会话 awaiting_clarify 时发送 = 回答上方问题（走 /clarify），
// 不是下新指令。placeholder 与边框高亮跟着语境变，用户不必猜此刻该在哪输入。
// 注意 awaiting_clarify 亦承载"已停止"停放态（无提问）：只有真实提问（clarifyActive）
// 才按"答复"语境渲染，停放态按普通发送（消息即续跑）。
const awaitingClarify = computed(() => props.clarifyActive === true && props.session?.status === 'awaiting_clarify')
const placeholderText = computed(() =>
  awaitingClarify.value
    ? '回答上方问题，回车发送（Shift+Enter 换行）'
    : '向 AI 下达命令…（Enter 发送，Shift+Enter 换行；可直接粘贴/拖入图片与文件）',
)

// 执行档位三档（TODO #14 三档全手动，2026-09-16 由会话头移入对话栏）：
// 未绑定会话 = 创建选择（localStorage 记忆）；已绑定 = 即时 POST 切档，下一轮按新档选角色。
const GEAR_STORAGE_KEY = 'bma:newSessionGear'
const GEAR_LABEL: Record<SessionGear, string> = { fast: '快速', daily: '日常', cluster: '集群' }
// 档位文案：选择器与输入栏按钮共用（切换后即时可见）。
const GEAR_DESC: Record<SessionGear, string> = {
  fast: '文档助手直达',
  daily: 'DomainAgent 直接执行',
  cluster: 'Meta 全装编排',
}
function normalizeGear(g: string | null | undefined): SessionGear {
  // 历史值 'auto'（规则自动选档，已退役）/未知值：回落默认日常档。
  return g === 'fast' || g === 'daily' || g === 'cluster' ? g : 'daily'
}
const gear = ref<SessionGear>(normalizeGear(localStorage.getItem(GEAR_STORAGE_KEY)))
// 切档请求在途标记：在途期间快照回显 watch 跳过，避免重连补发的旧快照
// 把用户刚选的新档弹回日常档（POST 成功后父级回写会再触发一次同值 watch，无害）。
let gearSaving = false
// 本次打开弹层内是否切过档：驱动"已切换，下次发送生效"常驻提示。
const gearJustSwitched = ref(false)
// 绑定会话后以会话快照回显（gear 空 = 未设置，显示默认 daily）。
watch(
  () => [props.sessionBound, props.session?.gear] as const,
  ([bound, g]) => { if (bound && !gearSaving) gear.value = normalizeGear(g) },
  { immediate: true },
)

async function onGearChange(v: SessionGear) {
  if (v === gear.value && props.sessionBound) return // 点选当前档：不重复提交
  gear.value = v
  gearJustSwitched.value = true
  if (!props.sessionBound || !props.session) {
    localStorage.setItem(GEAR_STORAGE_KEY, v) // 创建选择：下次开新会话默认上次所选
    ElMessage.success(`已选${GEAR_LABEL[v]}档（创建新会话时生效）`)
    return
  }
  gearSaving = true
  try {
    await setSessionGear(props.session.id, v)
    // 回写父级会话快照：对话↔监控切换等重挂场景不再弹回旧档。
    emit('session-updated', { gear: v })
    ElMessage.success(`已切换为${GEAR_LABEL[v]}档，下次发送生效`)
  } catch (e) {
    ElMessage.error('切换执行档位失败：' + (e instanceof Error ? e.message : String(e)))
    gear.value = normalizeGear(props.session.gear)
    gearJustSwitched.value = false
  } finally {
    gearSaving = false
  }
}

// 会话级思考强度（2026-09-16）：空串 = 跟随角色默认；未绑定 = 随创建请求下发（localStorage 记忆），
// 已绑定 = 即时 POST，下一次 LLM 调用生效（热）。只影响本会话顶层 Agent。
const THINKING_STORAGE_KEY = 'bma:newSessionThinking'
function normalizeThinking(t: string | null | undefined): SessionThinking {
  return t === 'off' || t === 'low' || t === 'medium' || t === 'high' ? t : ''
}
const thinking = ref<SessionThinking>(normalizeThinking(localStorage.getItem(THINKING_STORAGE_KEY)))
watch(
  () => [props.sessionBound, props.session?.thinking] as const,
  ([bound, t]) => { if (bound) thinking.value = normalizeThinking(t) },
  { immediate: true },
)

async function onThinkingChange(v: SessionThinking) {
  thinking.value = v
  if (!props.sessionBound || !props.session) {
    localStorage.setItem(THINKING_STORAGE_KEY, v)
    return
  }
  try {
    await setSessionThinking(props.session.id, v)
    emit('session-updated', { thinking: v })
    ElMessage.success(`思考强度已切换为 ${v === '' ? '跟随角色默认' : v}（下一次 LLM 调用生效）`)
  } catch (e) {
    ElMessage.error('切换思考强度失败：' + (e instanceof Error ? e.message : String(e)))
    thinking.value = normalizeThinking(props.session.thinking)
  }
}

// 信任模式（TODO 第10⑥ 三级信任，对标 Codex；2026-09-16 由会话头移入对话栏）：
// 仅绑定会话可见，切换即时 POST 后端，下一工具调用生效。
// 本地值以会话快照回显（trust_mode 空 = 后端回退现网语义，显示 full-auto）。
const trustMode = ref<TrustMode>('full-auto')
watch(
  () => props.session?.trust_mode,
  (m) => { trustMode.value = m === 'suggest' || m === 'auto-edit' ? m : 'full-auto' },
  { immediate: true },
)

async function onTrustModeChange(mode: TrustMode) {
  if (!props.session) return
  try {
    await setTrustMode(props.session.id, mode)
    trustMode.value = mode
    emit('session-updated', { trust_mode: mode })
    ElMessage.success(`信任模式已切换为 ${mode}（下一工具调用生效）`)
  } catch (e) {
    ElMessage.error('切换信任模式失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

// 会话级模型覆盖（2026-10-19）：未绑定 = 创建选择（localStorage 记忆）；已绑定 = 即时 POST
// 切换，下一次 LLM 调用生效；空串 = 跟随全局角色绑定（默认取全局配置，如 ark-glm-5.3-flash）。
// 只影响本会话顶层 Agent，不改全局角色绑定。
const MODEL_STORAGE_KEY = 'bma:newSessionModel'
const sessionModel = ref(localStorage.getItem(MODEL_STORAGE_KEY) || '')
// 绑定会话后以会话快照回显（model 空 = 跟随全局配置）。
watch(
  () => [props.sessionBound, props.session?.model] as const,
  ([bound, m]) => { if (bound) sessionModel.value = m || '' },
  { immediate: true },
)

async function onSessionModelChange(v: string) {
  if (v === sessionModel.value) return // 一键列表点选已生效项：不重复提交、不弹提示
  sessionModel.value = v
  if (!props.sessionBound || !props.session) {
    localStorage.setItem(MODEL_STORAGE_KEY, v) // 创建选择：下次开新会话默认上次所选
    return
  }
  try {
    await setSessionModel(props.session.id, v)
    emit('session-updated', { model: v })
    ElMessage.success(v ? `会话模型已切换为 ${v}（仅本会话，下一次 LLM 调用生效）` : '会话模型已恢复跟随全局配置')
  } catch (e) {
    ElMessage.error('切换会话模型失败：' + (e instanceof Error ? e.message : String(e)))
    sessionModel.value = props.session.model || ''
  }
}

// ── 会话级指定插件（KIMI 式插件选择）：选中 = 优先/强制使用（后端预挂工具 + 提示词强约束），
// 不选 = 模型自行判断。未绑定会话 = 创建选择（localStorage 记忆，随创建请求携带）；
// 已绑定 = 勾选即 POST 即时切换（下一轮起跑生效），失败回滚勾选。
const PLUGINS_STORAGE_KEY = 'bma:newSessionPlugins'
const { selectable: selectablePlugins, loading: pluginsLoading, ensureLoaded: ensurePluginsLoaded } = usePluginSelection()
const pluginPopoverVisible = ref(false)
const pluginSaving = ref(false)
const router = useRouter()

function loadStoredPlugins(): string[] {
  try {
    const raw = JSON.parse(localStorage.getItem(PLUGINS_STORAGE_KEY) || '[]')
    return Array.isArray(raw) ? raw.filter((x): x is string => typeof x === 'string') : []
  } catch {
    return []
  }
}
const pinnedPlugins = ref<string[]>(loadStoredPlugins())
// 绑定会话后以会话快照回显（pinned_plugins 空 = 未指定）。
watch(
  () => [props.sessionBound, props.session?.pinned_plugins] as const,
  ([bound, ids]) => { if (bound) pinnedPlugins.value = [...(ids ?? [])] },
  { immediate: true },
)
watch(pluginPopoverVisible, (v) => { if (v) ensurePluginsLoaded() })

async function applyPinnedPlugins(next: string[]) {
  const prev = pinnedPlugins.value
  pinnedPlugins.value = next
  if (!props.sessionBound || !props.session) {
    localStorage.setItem(PLUGINS_STORAGE_KEY, JSON.stringify(next))
    return
  }
  pluginSaving.value = true
  try {
    await setSessionPlugins(props.session.id, next)
    ElMessage.success(next.length ? `已指定 ${next.length} 个插件（优先使用，下一轮生效）` : '已清空指定插件（模型自行判断）')
  } catch (e) {
    ElMessage.error('切换指定插件失败：' + (e instanceof Error ? e.message : String(e)))
    pinnedPlugins.value = prev
  } finally {
    pluginSaving.value = false
  }
}

function onTogglePlugin(id: string, checked: boolean) {
  const set = new Set(pinnedPlugins.value)
  if (checked) set.add(id)
  else set.delete(id)
  applyPinnedPlugins([...set])
}

function clearPlugins() {
  applyPinnedPlugins([])
}

function goPluginsPage() {
  pluginPopoverVisible.value = false
  router.push('/plugins')
}

// ── 会话级指定技能（技能选择器）：选中 = 技能全文直接加载并优先使用（learned 技能同时
// 提升使用权重 use_count），不选 = 模型自行判断。未绑定会话 = 创建选择（localStorage
// 记忆，随创建请求携带，下次会话沿用）；已绑定 = 勾选即 POST 即时切换（下一轮起跑生效），
// 失败回滚勾选。
const SKILLS_STORAGE_KEY = 'bma:newSessionSkills'
const { selectable: selectableSkills, loading: skillsLoading, ensureLoaded: ensureSkillsLoaded } = useSkillSelection()
const skillPopoverVisible = ref(false)
const skillSaving = ref(false)
const skillFilter = ref('')

function loadStoredSkills(): string[] {
  try {
    const raw = JSON.parse(localStorage.getItem(SKILLS_STORAGE_KEY) || '[]')
    return Array.isArray(raw) ? raw.filter((x): x is string => typeof x === 'string') : []
  } catch {
    return []
  }
}
const pinnedSkills = ref<string[]>(loadStoredSkills())
// 绑定会话后以会话快照回显（pinned_skills 空 = 未指定）。
watch(
  () => [props.sessionBound, props.session?.pinned_skills] as const,
  ([bound, names]) => { if (bound) pinnedSkills.value = [...(names ?? [])] },
  { immediate: true },
)
watch(skillPopoverVisible, (v) => { if (v) ensureSkillsLoaded() })

const filteredSkills = computed(() => {
  const kw = skillFilter.value.trim().toLowerCase()
  const all = selectableSkills.value
  if (!kw) return all
  return all.filter((s) => `${s.id} ${s.name} ${s.description} ${s.source}`.toLowerCase().includes(kw))
})

const SKILL_SOURCE_LABEL: Record<string, string> = {
  learned: '经验',
  yaml: '工具',
  dir: '目录',
  bundle: '插件包',
  builtin: '内置',
}

async function applyPinnedSkills(next: string[]) {
  const prev = pinnedSkills.value
  pinnedSkills.value = next
  // 选择始终记忆：即便在已绑定会话里勾选，也作为"下次新会话"的默认沿用
  // （用户诉求：选的技能下次会话直接加载）。
  localStorage.setItem(SKILLS_STORAGE_KEY, JSON.stringify(next))
  if (!props.sessionBound || !props.session) return
  skillSaving.value = true
  try {
    await setSessionSkills(props.session.id, next)
    ElMessage.success(next.length ? `已指定 ${next.length} 个技能（全文直载，下一轮生效）` : '已清空指定技能（模型自行判断）')
  } catch (e) {
    ElMessage.error('切换指定技能失败：' + (e instanceof Error ? e.message : String(e)))
    pinnedSkills.value = prev
    localStorage.setItem(SKILLS_STORAGE_KEY, JSON.stringify(prev))
  } finally {
    skillSaving.value = false
  }
}

function onToggleSkill(id: string, checked: boolean) {
  const set = new Set(pinnedSkills.value)
  if (checked) set.add(id)
  else set.delete(id)
  applyPinnedSkills([...set])
}

function clearSkills() {
  applyPinnedSkills([])
}

function goSkillsPage() {
  skillPopoverVisible.value = false
  router.push('/skills')
}

// ── 会话指令模式（goal/loop，2026-10-18）：normal=普通单轮；goal=多轮自主推进直到完成
//（遇审核等待自动安排回查）；loop=按间隔重复执行本条指令，切回普通即停止。
// 未激活（新会话/停放态）：选择随创建/发送请求携带，localStorage 记忆；
// 会话激活：切换/改参防抖 300ms PUT 后端即时生效，失败提示并回滚到服务端当前状态。
// 绑定会话后以 GET /sessions/:id/directive 回填（不走会话快照；已结束的指令不回填）。
const RUN_MODE_STORAGE_KEY = 'bma.chat.runmode'
const RUN_MODE_PARAMS_STORAGE_KEY = 'bma.chat.runmode.params'
const ENDED_DIRECTIVE_STATUSES = new Set(['complete', 'failed', 'stopped'])

const directivePopoverVisible = ref(false)
const runMode = ref<SessionRunMode>(normalizeRunMode(localStorage.getItem(RUN_MODE_STORAGE_KEY)))
const completionCriterion = ref('')
const maxTurns = ref(0)
// 截止时间存 Date|null（el-date-picker datetime 无 value-format 时即 Date），提交时转 ISO。
const deadline = ref<Date | null>(null)
const loopIntervalMin = ref(10)
const loopUntil = ref('')

function normalizeRunMode(m: string | null | undefined): SessionRunMode {
  return m === 'goal' || m === 'loop' ? m : 'normal'
}

/** localStorage 记忆（照 GEAR_STORAGE_KEY 模式，模式存裸值、参数单独 try/catch JSON 序列化）。 */
function persistRunModeLocal() {
  try {
    localStorage.setItem(RUN_MODE_STORAGE_KEY, runMode.value)
    localStorage.setItem(RUN_MODE_PARAMS_STORAGE_KEY, JSON.stringify({
      completionCriterion: completionCriterion.value,
      maxTurns: maxTurns.value,
      deadline: deadline.value ? deadline.value.toISOString() : null,
      loopIntervalMin: loopIntervalMin.value,
      loopUntil: loopUntil.value,
    }))
  } catch { /* localStorage 不可用（隐私模式等）：静默回落内存态 */ }
}

function loadRunModeParams() {
  try {
    const raw = JSON.parse(localStorage.getItem(RUN_MODE_PARAMS_STORAGE_KEY) || 'null')
    if (!raw || typeof raw !== 'object') return
    if (typeof raw.completionCriterion === 'string') completionCriterion.value = raw.completionCriterion
    if (typeof raw.maxTurns === 'number') maxTurns.value = raw.maxTurns
    deadline.value = typeof raw.deadline === 'string' && raw.deadline ? new Date(raw.deadline) : null
    if (typeof raw.loopIntervalMin === 'number') loopIntervalMin.value = raw.loopIntervalMin
    if (typeof raw.loopUntil === 'string') loopUntil.value = raw.loopUntil
  } catch { /* 脏数据回落默认值 */ }
}
loadRunModeParams()

/** 组装指令载荷（normal 时调用方传 null，不进这里）；空串/0/null 字段省略，objective 不传（后端回落为消息内容）。 */
function buildDirectiveSpec(): SessionDirectiveSpec {
  const spec: SessionDirectiveSpec = { mode: runMode.value }
  if (runMode.value === 'goal') {
    if (completionCriterion.value.trim()) spec.completion_criterion = completionCriterion.value.trim()
    if (maxTurns.value > 0) spec.max_turns = maxTurns.value
    if (deadline.value) spec.deadline = deadline.value.toISOString()
  } else if (runMode.value === 'loop') {
    spec.loop_interval_sec = loopIntervalMin.value * 60
    if (loopUntil.value.trim()) spec.loop_until = loopUntil.value.trim()
  }
  return spec
}

/** 把服务端指令应用到表单（回填/失败回滚共用）；已结束的指令不回填（保持 normal，避免重新激活）。 */
function applyDirectiveView(d: SessionDirective | null, notifyEnded: boolean) {
  if (!d || d.mode === 'normal') {
    runMode.value = 'normal'
    return
  }
  if (ENDED_DIRECTIVE_STATUSES.has(d.status)) {
    if (notifyEnded && d.last_eval && endedNotifiedId !== d.id) {
      endedNotifiedId = d.id // 同一指令只提示一次
      ElMessage.info(`指令已结束：${d.last_eval}`)
    }
    return
  }
  runMode.value = d.mode
  completionCriterion.value = d.completion_criterion || ''
  maxTurns.value = d.max_turns || 0
  deadline.value = d.deadline ? new Date(d.deadline) : null
  loopIntervalMin.value = d.loop_interval_sec ? d.loop_interval_sec / 60 : 10
  loopUntil.value = d.loop_until || ''
}

/** 拉取服务端指令并应用；返回期间会话已切走则丢弃。 */
async function backfillDirective(id: string, notifyEnded: boolean) {
  try {
    const view = await getSessionDirective(id)
    if (props.session?.id !== id) return
    backfilling = true
    try {
      applyDirectiveView(view.directive, notifyEnded)
    } finally {
      backfilling = false
    }
  } catch { /* 静默：指令徽标侧独立轮询，这里失败不影响输入 */ }
}

// 回填/回滚守卫：期间对 runMode/参数的写入不再触发 PUT 或 localStorage 持久化。
let backfilling = false
// 已结束指令提示去重（按指令 id）。
let endedNotifiedId = ''
let directiveDebounceTimer: number | undefined

function scheduleDirectivePush() {
  if (!props.sessionActive || !props.session) return
  window.clearTimeout(directiveDebounceTimer)
  directiveDebounceTimer = window.setTimeout(() => {
    const sess = props.session
    if (!sess) return
    setSessionDirective(sess.id, buildDirectiveSpec()).catch((e) => {
      ElMessage.error('切换会话指令失败：' + (e instanceof Error ? e.message : String(e)))
      void backfillDirective(sess.id, false) // 回滚选择：恢复到服务端当前指令状态
    })
  }, 300)
}

watch(runMode, () => {
  if (backfilling) return
  if (props.sessionActive && props.session) scheduleDirectivePush()
  else persistRunModeLocal()
})
watch([completionCriterion, maxTurns, deadline, loopIntervalMin, loopUntil], () => {
  if (backfilling) return
  if (props.sessionActive && props.session) scheduleDirectivePush()
  else persistRunModeLocal()
})

// 绑定会话 → GET 指令回填；切回新会话 → 恢复 localStorage 记忆（清掉上一个会话的状态）。
// immediate：ChatView 视图切换会重挂本组件，挂载时若已绑定会话须立即回填。
watch(
  () => props.session?.id,
  (id, prev) => {
    if (id === prev) return
    window.clearTimeout(directiveDebounceTimer)
    backfilling = true
    try {
      runMode.value = 'normal'
      completionCriterion.value = ''
      maxTurns.value = 0
      deadline.value = null
      loopIntervalMin.value = 10
      loopUntil.value = ''
      if (!id) {
        // 新会话态：恢复 localStorage 记忆的指令选择
        runMode.value = normalizeRunMode(localStorage.getItem(RUN_MODE_STORAGE_KEY))
        loadRunModeParams()
      }
    } finally {
      backfilling = false
    }
    if (id) void backfillDirective(id, true)
  },
  { immediate: true },
)
onUnmounted(() => window.clearTimeout(directiveDebounceTimer))

// 待发送图片（任务 111 Web 侧同步）：顺序与 [image:N] 占位符编号升序对齐
// （顺序对齐非解析对齐，与 TUI 同策略）。base64 不带 data: 前缀。
const pendingImages = ref<WireImage[]>([])
// 与后端 agent.ParseWireImages 同规则：最多 4 张、单张解码后 ≤4MiB。
const MAX_IMAGES = 4
const MAX_IMAGE_BYTES = 4 << 20
const MIME_WHITELIST = ['image/png', 'image/jpeg', 'image/gif', 'image/webp']

// ── 待发送文件附件（2026-10-14）：粘贴/选择/拖入 SQL、Excel 等文件，发送时随消息
// multipart 上传到会话工作区 .bma/uploads/（Agent 按引用路径直读）；xlsx/xls 由前端
// SheetJS 转 CSV 随原文件一并上传（后端无 Excel 解析能力，ReadFile 读二进制是乱码）。──
interface PendingFileItem {
  id: number
  file: File
  name: string
  size: number
  /** 由 Excel 自动转写的 CSV（随原文件一并上传） */
  derived?: boolean
  /** Excel 转换进行中（禁发 + 转圈，防派生 CSV 缺席） */
  converting?: boolean
}
const pendingFiles = ref<PendingFileItem[]>([])
let pendingFileSeq = 0
// 与后端 agent 包上限同规则：最多 8 个、单文件 ≤64MiB、总量 ≤256MiB。
const MAX_FILES = 8
const MAX_FILE_BYTES = 64 << 20
const MAX_FILES_TOTAL_BYTES = 256 << 20

/** 转换完可发的文件；转换中整体禁发（防派生 CSV 缺席）。 */
const readyFiles = computed(() => pendingFiles.value.filter((f) => !f.converting))
const convertingAny = computed(() => pendingFiles.value.some((f) => f.converting))
// 只带文件不写字也允许发送（服务端会拼附件引用行，消息非空）。
const canSend = computed(
  () =>
    (content.value.trim().length > 0 || pendingImages.value.length > 0 || readyFiles.value.length > 0) &&
    !props.loading &&
    !convertingAny.value,
)

// token 数值格式化：统一走 @/utils/tokens（≥1000 显示为 k）。


// 把图片加入待发送列表并在光标处插入 [image:N] 占位符。
async function addImageFiles(files: File[]) {
  for (const f of files) {
    if (!MIME_WHITELIST.includes(f.type)) {
      ElMessage.warning(`不支持的图片格式 ${f.type || '(未知)'}，仅支持 png/jpeg/gif/webp`)
      continue
    }
    if (f.size > MAX_IMAGE_BYTES) {
      ElMessage.warning('单张图片超过大小上限（4MiB）')
      continue
    }
    if (pendingImages.value.length >= MAX_IMAGES) {
      ElMessage.warning(`单条消息最多携带 ${MAX_IMAGES} 张图片`)
      break
    }
    const dataUrl = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader()
      reader.onload = () => resolve(reader.result as string)
      reader.onerror = () => reject(reader.error)
      reader.readAsDataURL(f)
    })
    // dataURL 形如 data:image/png;base64,xxxx —— 剥前缀取纯 base64。
    const base64 = dataUrl.split(',', 2)[1] || ''
    if (!base64) continue
    pendingImages.value.push({ mime_type: f.type, data: base64 })
    insertPlaceholder(`[image:${pendingImages.value.length}]`)
  }
}

// 在 textarea 光标处插入占位符文本。
function insertPlaceholder(text: string) {
  const el = textareaRef.value?.textarea as HTMLTextAreaElement | undefined
  if (!el || el.selectionStart == null) {
    content.value += text
    return
  }
  const start = el.selectionStart
  const end = el.selectionEnd
  content.value = content.value.slice(0, start) + text + content.value.slice(end)
}

// 通用附件收口（粘贴/选择/拖入共用）：命中图片白名单且 ≤4MiB 的走原图片链路
//（[image:N] 占位与 base64 传输不变）；其余任意文件进 pendingFiles。
function addAnyFiles(files: File[]) {
  const imageFiles: File[] = []
  const docFiles: File[] = []
  for (const f of files) {
    if (MIME_WHITELIST.includes(f.type) && f.size <= MAX_IMAGE_BYTES) {
      imageFiles.push(f)
      continue
    }
    if (f.type.startsWith('image/') && MIME_WHITELIST.includes(f.type)) {
      // 超过图片 4MiB 上限的图片：改按文件附件携带（原规则直接拒收，现在有更好去处）。
      ElMessage.info(`图片 ${f.name} 超过 4MiB，已按文件附件携带`)
    }
    docFiles.push(f)
  }
  if (imageFiles.length) void addImageFiles(imageFiles)
  for (const f of docFiles) addDocumentFile(f)
}

/** 单个文件进 pendingFiles（xlsx/xls 触发异步转 CSV 派生项）。 */
function addDocumentFile(f: File) {
  if (f.size > MAX_FILE_BYTES) {
    ElMessage.warning(`文件 ${f.name} 超过大小上限（64MiB）`)
    return
  }
  if (pendingFiles.value.length >= MAX_FILES) {
    ElMessage.warning(`单条消息最多携带 ${MAX_FILES} 个文件`)
    return
  }
  if (pendingFiles.value.reduce((n, it) => n + it.size, 0) + f.size > MAX_FILES_TOTAL_BYTES) {
    ElMessage.warning('附件总量超过上限（256MiB）')
    return
  }
  const item: PendingFileItem = { id: ++pendingFileSeq, file: f, name: f.name, size: f.size }
  pendingFiles.value.push(item)
  if (/\.(xlsx|xls)$/i.test(f.name)) {
    item.converting = true
    void convertXlsxToCsv(f).then((res) => {
      if (!pendingFiles.value.includes(item)) return // 转换途中已被移除
      item.converting = false
      if (res.skipped) {
        ElMessage.info(`${f.name}：${res.skipped}`)
        return
      }
      for (const csv of res.csvs) {
        if (pendingFiles.value.length >= MAX_FILES) {
          ElMessage.warning(`单条消息最多携带 ${MAX_FILES} 个文件，部分转换结果未加入`)
          break
        }
        pendingFiles.value.push({ id: ++pendingFileSeq, file: csv, name: csv.name, size: csv.size, derived: true })
      }
    })
  }
}

// 粘贴（对齐 TUI Alt+V 入口）：剪贴板里的图片与文件都收（此前只认图片，SQL/Excel
// 等文件被静默丢弃）；纯文本粘贴不拦，正常落输入框。
function onPaste(e: ClipboardEvent) {
  const files: File[] = []
  for (const item of e.clipboardData?.items || []) {
    if (item.kind !== 'file') continue
    const f = item.getAsFile()
    if (f) files.push(f)
  }
  if (files.length) {
    e.preventDefault() // 阻止把文件当文本插入
    addAnyFiles(files)
  }
}

// 预览图缩略 data URL（img src 直接可用）。
function previewUrl(img: WireImage) {
  return `data:${img.mime_type};base64,${img.data}`
}

function removeImage(idx: number) {
  // 移除预览图；已插入的占位符文本不回收（与 TUI 手删占位符不移除图片本体
  // 同一容忍策略：外观错位可接受，编号不重排以保持与已插占位符一致）。
  pendingImages.value.splice(idx, 1)
}

function pickFiles() {
  fileRef.value?.click()
}

function onFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  if (input.files?.length) addImageFiles(Array.from(input.files))
  input.value = '' // 允许重复选择同一文件
}

function removeFile(idx: number) {
  pendingFiles.value.splice(idx, 1)
}

function pickAnyFiles() {
  fileInputRef.value?.click()
}

function onAnyFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  if (input.files?.length) addAnyFiles(Array.from(input.files))
  input.value = '' // 允许重复选择同一文件
}

// 拖拽文件到 composer：仅对"文件拖拽"preventDefault（否则浏览器会直接打开文件），
// 纯文本拖拽维持默认行为（拖字进输入框等不受影响）。
function onDragOver(e: DragEvent) {
  if (e.dataTransfer?.types?.includes('Files')) e.preventDefault()
}

function onDrop(e: DragEvent) {
  const files = Array.from(e.dataTransfer?.files || [])
  if (!files.length) return
  e.preventDefault()
  addAnyFiles(files)
}

/** 附件大小展示（与后端引用行同档：B/KB/MB）。 */
function fmtBytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}

const textareaRef = ref()
const fileRef = ref<HTMLInputElement>()
const fileInputRef = ref<HTMLInputElement>()

// 工作目录：有会话时是"本会话目录"（改动经父级落库保存，下一回合生效），
// 无会话时是新会话默认目录（父级写全局默认）。不再是模块级共享 ref——
// 那会让所有会话共显一个值、在会话页改动只影响"下一条新会话"却看起来像改了当前会话。
const workDirLabel = computed(() => (props.sessionBound ? '本会话目录' : '新会话目录'))
/**
 * 刚改完目录的短提示（8s 后自动消失）：目录在每回合开始时读取，正在执行的工具调用
 * 仍按旧目录解析——只在"确实改过"时提示，常驻会变成噪音。
 */
const workDirJustChanged = ref(false)
let workDirHintTimer: number | undefined
watch(
  () => props.workDir,
  (v, prev) => {
    if (prev === undefined || v === prev) return // 首次渲染/未变化
    if (!props.sessionActive) return // 新会话尚未创建，无"当前回合"概念
    workDirJustChanged.value = true
    window.clearTimeout(workDirHintTimer)
    workDirHintTimer = window.setTimeout(() => {
      workDirJustChanged.value = false
    }, 8000)
  },
)
onUnmounted(() => window.clearTimeout(workDirHintTimer))
const workDirHint = computed(() => workDirJustChanged.value)

// ── 新会话目录卡片（2026-11-26）：未绑定会话时用卡片网格替代单行目录条，
// 覆盖全部已知工作目录（会话聚合 + 手工添加，父级合并后由 knownDirs 传入）。
// 「其它目录…」卡片弹对话框，内嵌完整 WorkDirPicker（原生选择器 / 网页浏览 / 手输路径）。
const dirBrowseOpen = ref(false)
function onBrowsePicked(d: string) {
  emit('update-workdir', d)
  dirBrowseOpen.value = false
}

// ── 模型选择（对话栏右下弹层）：本会话模型点选即切 + 全局角色绑定逐行内联切换 ──
const {
  catalog, loading: modelsLoading,
  ensureLoaded, doAdd, doUpdate, doApplyAll,
} = useModelSelection()

const modelPopoverVisible = ref(false)

// ── 全局角色绑定（逐行内联，2026-10-23 改版）：每行 = 角色 + 模型下拉 + 思考强度下拉，
// 选完即 POST（后端含最长 60s 连通性探测；探测期间行上先行展示新值，失败回滚），
// 取代旧"角色→模型→思考→切换按钮"四步操作；切换结果直接写在行上，不重开弹层。
// roleOverride 记录行内乐观值；目录强制刷新后以服务端落盘值为准、丢弃本地覆盖。
const roleOverride = reactive<Record<string, { model_id?: string; thinking?: string }>>({})
const roleSwitching = reactive<Record<string, boolean>>({})

function roleModelOf(role: RoleModelStatus): string {
  return roleOverride[role.role_id]?.model_id ?? role.model_id ?? ''
}
function roleThinkingOf(role: RoleModelStatus): string {
  return roleOverride[role.role_id]?.thinking ?? (role.bound ? role.thinking || '' : '')
}
// 切换候选：selectable_roles 白名单按目标角色过滤（缺省=全员可用）。
function modelsForRole(roleId: string) {
  return (catalog.value?.models ?? []).filter(
    (m) => !m.selectable_roles || m.selectable_roles.includes(roleId),
  )
}

// ── 每模型可选思考档位（2026-11-26，参考 DSH per-model 档位自定义）：
// 条目声明了 thinking_levels 用声明值（过滤非法档），未声明回落默认四档。
const DEFAULT_THINKING_LEVELS = ['off', 'low', 'medium', 'high']
function thinkingOptionsForModel(modelId?: string): string[] {
  const entry = modelId ? catalog.value?.models.find((m) => m.id === modelId) : undefined
  const declared = (entry?.thinking_levels ?? []).filter((t) => DEFAULT_THINKING_LEVELS.includes(t))
  return declared.length ? declared : DEFAULT_THINKING_LEVELS
}
/** 模型行的档位展示文本（本会话模型列表每行的小字）。 */
function thinkingLevelsLabel(m: ModelEntryView): string {
  return thinkingOptionsForModel(m.id).join(' / ')
}
/** 角色行思考下拉选项：按行内当前选中模型过滤（未选模型时给默认四档）。 */
function roleThinkingOptions(role: RoleModelStatus): string[] {
  return thinkingOptionsForModel(roleModelOf(role) || role.model_id)
}
/** 本会话思考下拉选项：选了会话模型按它过滤；跟随全局时按本档顶层角色的绑定模型。 */
const sessionThinkingOptions = computed(() => {
  if (sessionModel.value) return thinkingOptionsForModel(sessionModel.value)
  return thinkingOptionsForModel(sessionTopRole.value?.model_id)
})

async function onRoleModelChange(role: RoleModelStatus, modelId: string) {
  if (!modelId || roleSwitching[role.role_id]) return
  const prev = { ...roleOverride[role.role_id] }
  roleOverride[role.role_id] = { ...prev, model_id: modelId }
  roleSwitching[role.role_id] = true
  try {
    const resp = await switchModel(role.role_id, modelId, roleThinkingOf(role))
    ElMessage.success(`${role.role_id} 已切换为 ${resp.provider}/${resp.model}`)
    await ensureLoaded(true)
    delete roleOverride[role.role_id]
  } catch (e) {
    ElMessage.error(`${role.role_id} 切换失败：${e instanceof Error ? e.message : String(e)}`)
    if (prev.model_id !== undefined || prev.thinking !== undefined) roleOverride[role.role_id] = prev
    else delete roleOverride[role.role_id]
  } finally {
    roleSwitching[role.role_id] = false
  }
}

async function onRoleThinkingChange(role: RoleModelStatus, thinking: string) {
  const modelId = roleModelOf(role)
  if (!modelId || roleSwitching[role.role_id]) return
  const prev = { ...roleOverride[role.role_id] }
  roleOverride[role.role_id] = { ...prev, thinking }
  roleSwitching[role.role_id] = true
  try {
    await switchModel(role.role_id, modelId, thinking)
    ElMessage.success(`${role.role_id} 思考强度已更新`)
    await ensureLoaded(true)
    delete roleOverride[role.role_id]
  } catch (e) {
    ElMessage.error(`${role.role_id} 思考强度更新失败：${e instanceof Error ? e.message : String(e)}`)
    if (prev.model_id !== undefined || prev.thinking !== undefined) roleOverride[role.role_id] = prev
    else delete roleOverride[role.role_id]
  } finally {
    roleSwitching[role.role_id] = false
  }
}

// ── 本会话模型一键列表（2026-10-19 改版）：点选即切，替代旧"会话模型"下拉 ──
// 选择随会话各自记忆：已绑定 = 会话快照 session.model（后端持久化，重开会话仍在）；
// 未绑定 = 创建默认值（localStorage，下次开新会话带上）。
const modelFilter = ref('')
const sessionModelCandidates = computed(() => {
  const kw = modelFilter.value.trim().toLowerCase()
  const all = catalog.value?.models ?? []
  if (!kw) return all
  return all.filter((m) =>
    `${m.id} ${m.provider} ${m.model} ${m.name ?? ''}`.toLowerCase().includes(kw),
  )
})
// 本会话顶层角色按档位映射（与档位文案一致）：跟随全局时展示该角色的全局绑定模型。
const TOP_ROLE_BY_GEAR: Record<SessionGear, string> = { fast: 'doc_assistant', daily: 'domain', cluster: 'meta' }
const sessionTopRole = computed(
  () => catalog.value?.roles.find((r) => r.role_id === TOP_ROLE_BY_GEAR[gear.value]) ?? null,
)

watch(modelPopoverVisible, (v) => {
  if (v) {
    gearJustSwitched.value = false
    ensureLoaded()
  }
})

// ── 模型表单对话框：表单与视觉独立在 ModelConfigDialog，父组件只负责保存与目录刷新。
const modelDialogVisible = ref(false)
const modelSaving = ref(false)
const editingId = ref('') // 空 = 新增模式
const editingModel = ref<ModelEntryView | null>(null)

function openAddModel() {
  editingId.value = ''
  editingModel.value = null
  modelDialogVisible.value = true
}

/** 跳独立模型配置页：测试连接 / 备胎链 / Bot 模型都在那里（对话栏只留快捷切换）。 */
function openModelsPage() {
  modelPopoverVisible.value = false
  router.push('/models')
}

function openEditModel(m: ModelEntryView) {
  editingId.value = m.id
  editingModel.value = m
  modelDialogVisible.value = true
}

async function onSaveModel(req: AddModelRequest) {
  modelSaving.value = true
  try {
    if (editingId.value) {
      await doUpdate(editingId.value, req)
      ElMessage.success(`已保存模型 ${editingId.value} 的修改（绑定该条目的角色下一次调用即生效）`)
    } else {
      const resp = await doAdd(req)
      ElMessage.success(`已新增 ${resp.id} 到 models.json（在角色行的模型下拉里选用）`)
    }
    modelDialogVisible.value = false
  } catch (e) {
    ElMessage.error(`${editingId.value ? '编辑' : '新增'}失败: ${e instanceof Error ? e.message : String(e)}`)
  } finally {
    modelSaving.value = false
  }
}

// ── 一键全局应用（2026-11-26）：把全部可切换角色绑定到同一模型 + 思考档。
// 后端探测一次 fail-closed；逐角色结果（ok/skipped/error）在对话框内据实展示。
const applyAllVisible = ref(false)
const applyAllModel = ref('')
const applyAllThinking = ref('')
const applyAllRunning = ref(false)
const applyAllResults = ref<RoleApplyResult[] | null>(null)
const applyAllOptions = computed(() => thinkingOptionsForModel(applyAllModel.value))

function openApplyAll(m: ModelEntryView) {
  applyAllModel.value = m.id
  applyAllThinking.value = ''
  applyAllResults.value = null
  applyAllVisible.value = true
}

async function onApplyAll() {
  applyAllRunning.value = true
  try {
    const resp = await doApplyAll(applyAllModel.value, applyAllThinking.value)
    applyAllResults.value = resp.results
    const ok = resp.results.filter((r) => r.status === 'ok').length
    const failed = resp.results.filter((r) => r.status === 'error').length
    if (failed) {
      ElMessage.warning(`已应用 ${ok} 个角色，${failed} 个失败（详见对话框逐项结果）`)
    } else {
      ElMessage.success(`已将 ${ok} 个角色切换到 ${applyAllModel.value}（含思考档设置）`)
    }
  } catch (e) {
    ElMessage.error(`一键全局应用失败（全部角色保持原绑定）：${e instanceof Error ? e.message : String(e)}`)
  } finally {
    applyAllRunning.value = false
  }
}

function handleSubmit() {
  if (!canSend.value) return
  const files = readyFiles.value.map((f) => f.file)
  // 会话指令（goal/loop）随创建/发送请求携带；normal 传 null（objective 由后端回落为消息内容）。
  const directive = runMode.value === 'normal' ? null : buildDirectiveSpec()
  emit('submit', content.value.trim(), pendingImages.value.slice(), files, gear.value, thinking.value, pinnedPlugins.value.slice(), pinnedSkills.value.slice(), directive, sessionModel.value)
  content.value = ''
  pendingImages.value = []
  pendingFiles.value = []
}

// ── /提炼 快捷指令面板：已绑定会话时输入 "/" 开头弹出。后端拦截 /提炼 做记忆提炼，
// 前端只负责补全与发送（无需新 API）。 ──
const SLASH_COMMANDS = [
  { cmd: '/提炼', aliases: ['/distill'], desc: '把本会话上文提炼为经验技能与块记忆' },
] as const

const slashHighlight = ref(0)
// Esc 关闭标记：可见性由内容推导，Esc 只是"本次输入别再弹"，内容一变即重置。
const slashDismissed = ref(false)

const slashMatches = computed(() => {
  if (!props.sessionBound) return []
  const text = content.value
  if (!text.startsWith('/') || text.includes('\n')) return []
  return SLASH_COMMANDS.filter(
    (c) => c.cmd.startsWith(text) || c.aliases.some((a) => a.startsWith(text)),
  )
})

const slashPanelVisible = computed(() => {
  if (slashDismissed.value || !slashMatches.value.length) return false
  const trimmed = content.value.trim()
  // 已是某命令完整形态（含别名）：隐藏面板，让 Enter 直接发送给后端拦截处理。
  return !SLASH_COMMANDS.some((c) => trimmed === c.cmd || c.aliases.some((a) => trimmed === a))
})

watch(content, () => {
  slashHighlight.value = 0
  slashDismissed.value = false
})

// 补全：写入命令完整形态、关面板、光标到末尾；用户再按 Enter 走原 handleSubmit 发送。
async function applySlashCommand(cmd: string) {
  content.value = cmd
  slashDismissed.value = true
  await nextTick()
  const el = textareaRef.value?.textarea as HTMLTextAreaElement | undefined
  if (el) {
    el.focus()
    el.selectionStart = el.selectionEnd = el.value.length
  }
}

function onKeydown(e: KeyboardEvent) {
  // 中文输入法组词回车不发送（isComposing）；Shift+Enter 换行走默认行为，Enter 直接发送
  if (e.isComposing || e.keyCode === 229) return
  // 快捷指令面板可见时优先接管按键（Enter 分支须在现有发送逻辑之前判断）
  if (slashPanelVisible.value) {
    if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
      e.preventDefault()
      const n = slashMatches.value.length
      slashHighlight.value = (slashHighlight.value + (e.key === 'ArrowDown' ? 1 : n - 1)) % n
      return
    }
    if (e.key === 'Enter' || e.key === 'Tab') {
      e.preventDefault()
      const item = slashMatches.value[slashHighlight.value]
      if (item) applySlashCommand(item.cmd)
      return
    }
    if (e.key === 'Escape') {
      e.preventDefault()
      slashDismissed.value = true
      return
    }
  }
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault()
    handleSubmit()
  }
}
</script>

<template>
  <!-- 输入区（设计稿 B/C 屏 x=496 y=790 w=680 h=86）：
       **不是**独立的通栏大卡，而是与上方对话共用同一条 728px 舞台宽度。
       所以这里只给一条极淡的底色，让输入框看起来是舞台的底部区域。 -->
  <div class="shrink-0 bg-page px-6 py-3">
    <div class="max-w-[728px] mx-auto">
    <!-- 内部三层（目录条 / 输入框 / 工具条）：sunken 底 + 1px 描边，
         focus-within 时边框转主色；待澄清时琥珀高亮（此刻发送=回答上方问题） -->
    <div class="composer flex flex-col gap-2 p-3 rounded-card border bg-sunken transition-colors"
         :class="awaitingClarify ? 'border-warning dark:border-warning' : 'border-line focus-within:border-primary'"
         @dragover="onDragOver"
         @drop="onDrop">
      <!-- 目录区：未绑定（新会话）= 卡片式目录选择（覆盖全部已知工作目录）；
           已绑定 = 单行目录条（本会话目录，改即保存下回合生效） -->
      <div v-if="!sessionBound" class="newdir-area">
        <div class="flex items-center justify-between mb-1.5 gap-2">
          <span class="text-xs text-ink-2">选择工作目录<span class="text-ink-3">（新会话的文件将写入该目录）</span></span>
          <div class="flex items-center gap-3 text-xs shrink-0">
            <span class="text-ink-3 whitespace-nowrap">将创建新会话</span>
            <el-button text size="small" class="!text-ink-2 hover:!text-primary !px-1.5 shrink-0"
                       @click="emit('new-session')">
              <el-icon class="mr-1"><Plus /></el-icon> 新建会话
            </el-button>
          </div>
        </div>
        <div class="dir-card-grid">
          <button type="button" class="dir-card" :class="{ active: !workDir }"
                  title="使用服务端默认工作目录" @click="emit('update-workdir', '')">
            <el-icon class="dir-card-icon"><House /></el-icon>
            <div class="min-w-0">
              <div class="dir-card-name">默认目录</div>
              <div class="dir-card-path">{{ defaultDir || '服务端默认工作目录' }}</div>
            </div>
            <el-icon v-if="!workDir" class="dir-card-check"><Check /></el-icon>
          </button>
          <button v-for="d in knownDirs || []" :key="d" type="button" class="dir-card"
                  :class="{ active: sameDir(d, workDir || '') }" :title="d"
                  @click="emit('update-workdir', d)">
            <el-icon class="dir-card-icon"><FolderOpened /></el-icon>
            <div class="min-w-0">
              <div class="dir-card-name">{{ dirBaseName(d) }}</div>
              <div class="dir-card-path">{{ d }}</div>
            </div>
            <el-icon v-if="sameDir(d, workDir || '')" class="dir-card-check"><Check /></el-icon>
          </button>
          <button type="button" class="dir-card dir-card-more"
                  title="浏览文件系统 / 手动输入路径" @click="dirBrowseOpen = true">
            <el-icon class="dir-card-icon"><Plus /></el-icon>
            <div class="min-w-0">
              <div class="dir-card-name">其它目录…</div>
              <div class="dir-card-path">浏览 / 手输路径</div>
            </div>
          </button>
        </div>
      </div>
      <!-- 目录条：单行等高对齐——文件夹图标 + 路径 + 选择目录 + 状态提示 + 新建会话 -->
      <div v-else class="flex items-center gap-2 min-w-0">
        <div class="flex items-center gap-2 min-w-0 flex-1">
          <el-icon class="text-sm text-ink-3 shrink-0"><FolderOpened /></el-icon>
          <span class="text-xs text-ink-2 whitespace-nowrap shrink-0">{{ workDirLabel }}</span>
          <WorkDirPicker class="min-w-0 flex-1" :model-value="workDir || ''" :existing="knownDirs"
                         :placeholder="defaultDir || '默认目录'"
                         @update:model-value="(d: string) => emit('update-workdir', d)" />
          <el-icon v-if="workDirSaving" class="animate-spin text-ink-3 shrink-0"><Loading /></el-icon>
          <span v-if="workDirHint" class="text-[10px] text-ink-3 whitespace-nowrap shrink-0"
                title="目录在每回合开始时读取，正在执行的工具调用仍按旧目录">下回合生效</span>
        </div>
        <div class="flex items-center gap-3 text-xs shrink-0 ml-2">
          <span v-if="sessionActive" class="text-success flex items-center gap-1 whitespace-nowrap">
            <span class="w-1.5 h-1.5 rounded-full bg-success animate-pulse"></span>
            会话已连接
          </span>
          <!-- 运行中的输入语义：不再是"排到队尾"，而是即时注入当前执行（仅真 running；
               待澄清是答复、挂起等子是唤醒新消息，都不是注入，故用 injectHint 而非 sessionActive） -->
          <span v-if="injectHint" class="text-[10px] text-ink-3 whitespace-nowrap"
                title="运行中发送的指令会投进当前 Agent 的邮箱：等待子 Agent 时立即读到并重新规划，其他阶段在当前步骤结束后生效">
            运行中发送＝即时注入当前执行
          </span>
          <span v-else class="text-ink-3 whitespace-nowrap">将创建新会话</span>
          <el-button text size="small" class="!text-ink-2 hover:!text-primary !px-1.5 shrink-0"
                     @click="emit('new-session')">
            <el-icon class="mr-1"><Plus /></el-icon> 新建会话
          </el-button>
        </div>
      </div>

      <!-- 待发送图片预览（可移除） -->
      <div v-if="pendingImages.length" class="flex gap-2 flex-wrap">
        <div v-for="(img, i) in pendingImages" :key="i"
             class="relative w-14 h-14 rounded border border-line overflow-hidden group">
          <img :src="previewUrl(img)" class="w-full h-full object-cover" alt="待发送图片" />
          <button @click="removeImage(i)"
                  class="absolute inset-0 hidden group-hover:flex items-center justify-center bg-black/60 text-danger text-xs">
            移除
          </button>
        </div>
      </div>

      <!-- 待发送文件附件（粘贴/选择/拖入；Excel 转换中带转圈，转写 CSV 带「转换」徽标） -->
      <div v-if="pendingFiles.length" class="flex gap-2 flex-wrap">
        <div v-for="(f, i) in pendingFiles" :key="f.id"
             class="flex items-center gap-1.5 px-2 py-1 rounded border border-line bg-card text-xs max-w-64">
          <el-icon v-if="f.converting" class="is-loading text-ink-3 shrink-0"><Loading /></el-icon>
          <el-icon v-else class="text-ink-3 shrink-0"><Document /></el-icon>
          <span class="truncate" :title="f.name">{{ f.name }}</span>
          <span v-if="f.derived" class="text-[10px] px-1 rounded bg-page border border-line shrink-0"
                title="由 Excel 自动转写（后端无 Excel 解析能力，Agent 读取此 CSV），随原文件一并上传">转换</span>
          <span class="text-ink-3 shrink-0">{{ fmtBytes(f.size) }}</span>
          <button class="text-ink-3 hover:text-danger shrink-0" title="移除" @click="removeFile(i)">✕</button>
        </div>
      </div>
      <div class="relative">
        <!-- /提炼 快捷指令面板：已绑定会话且输入 "/" 开头时弹出，Enter/Tab/点击补全 -->
        <div v-if="slashPanelVisible"
             class="absolute bottom-full left-0 mb-2 w-full bg-card border border-line rounded shadow-lg z-10 overflow-hidden">
          <div v-for="(c, i) in slashMatches" :key="c.cmd"
               class="flex items-baseline gap-2 px-3 py-2 cursor-pointer"
               :class="i === slashHighlight ? 'bg-page' : ''"
               @mouseenter="slashHighlight = i"
               @click="applySlashCommand(c.cmd)">
            <span class="font-mono font-bold text-sm text-ink">{{ c.cmd }}</span>
            <span class="text-xs text-ink-2">{{ c.desc }}</span>
          </div>
        </div>
        <el-input ref="textareaRef" v-model="content"
                  type="textarea"
                  :autosize="{ minRows: 2, maxRows: 8 }"
                  :placeholder="placeholderText"
                  resize="none"
                  class="chat-input"
                  @keydown="onKeydown"
                  @paste="onPaste" />
      </div>
      <!-- 工具条：左侧 模型与会话设置/插件/图片（统一 small 高度、gap-1.5；
           信任模式/执行档位/思考强度已收编进模型弹层"本会话设置"分区），
           右侧 token 计数 + 发送按钮；过窄时自动折行 -->
      <div class="flex items-center justify-between gap-2">
        <div class="flex items-center gap-1.5 min-w-0 flex-wrap">
          <!-- 会话指令模式弹层：normal=普通对话 / goal=目标模式（多轮自主推进直到完成）/
               loop=循环模式（按间隔重复执行本条指令）；激活会话改动即时 PUT 后端 -->
          <el-popover v-model:visible="directivePopoverVisible" placement="top-start" :width="280" trigger="click">
            <template #reference>
              <el-button text size="small" class="!text-ink-2 hover:!text-primary !px-2"
                         :class="runMode !== 'normal' ? '!text-primary' : ''"
                         title="会话指令模式：目标 / 循环 / 普通">
                <el-icon><Aim /></el-icon>
                <span class="ml-1 text-xs">指令{{ runMode === 'goal' ? '·目标' : runMode === 'loop' ? '·循环' : '' }}</span>
              </el-button>
            </template>
            <div class="space-y-2 text-xs">
              <div>
                <div class="mb-1 text-ink-2">运行模式</div>
                <el-select v-model="runMode" size="small" class="w-full">
                  <el-option value="normal" label="普通对话" />
                  <el-option value="goal" label="目标模式" />
                  <el-option value="loop" label="循环模式" />
                </el-select>
              </div>
              <template v-if="runMode === 'goal'">
                <div>
                  <div class="mb-1 text-ink-2">完成条件</div>
                  <el-input v-model="completionCriterion" size="small" clearable
                            placeholder="完成条件（可空，按目标语义判定）" />
                </div>
                <div>
                  <div class="mb-1 text-ink-2">最大轮数（0 = 不限）</div>
                  <el-input-number v-model="maxTurns" size="small" :min="0" :max="999" style="width: 120px" />
                </div>
                <div>
                  <div class="mb-1 text-ink-2">截止时间</div>
                  <el-date-picker v-model="deadline" size="small" type="datetime" clearable
                                  placeholder="截止时间（可空）" style="width: 100%" />
                </div>
              </template>
              <template v-else-if="runMode === 'loop'">
                <div>
                  <div class="mb-1 text-ink-2">重复间隔</div>
                  <div class="flex items-center gap-2">
                    <el-input-number v-model="loopIntervalMin" size="small" :min="1" :max="10080" style="width: 140px" />
                    <span class="text-ink-3 shrink-0">分钟</span>
                  </div>
                </div>
                <div>
                  <div class="mb-1 text-ink-2">停止条件</div>
                  <el-input v-model="loopUntil" size="small" clearable placeholder="停止条件（可空 = 手动停）" />
                </div>
              </template>
              <div v-if="runMode === 'goal'" class="text-[10px] text-ink-3 leading-relaxed border-t border-line pt-2">
                目标模式：多轮自主推进直到完成；遇审核等待会自动安排回查
              </div>
              <div v-else-if="runMode === 'loop'" class="text-[10px] text-ink-3 leading-relaxed border-t border-line pt-2">
                循环模式：按间隔重复执行本条指令，切换回普通即停止
              </div>
            </div>
          </el-popover>
          <!-- 模型与会话设置弹层：执行档位三段点选（即切即换，下次发送生效）；本会话模型点选；
               思考/信任；全局角色绑定逐行内联切换（选完即生效，行上直接展示） -->
          <el-popover v-model:visible="modelPopoverVisible" placement="top-start" :width="400" trigger="click">
          <template #reference>
            <el-button text size="small" class="!text-ink-2 hover:!text-primary max-w-60 !px-2"
                       :class="sessionModel ? '!text-primary' : ''"
                       title="模型与会话设置：档位即切即换（下次发送生效）；角色模型逐行切换，选完即展示">
              <el-icon><Coin /></el-icon>
              <span class="ml-1 truncate text-xs">{{ GEAR_LABEL[gear] }}档 · {{ sessionModel || sessionTopRole?.model || '模型' }}</span>
            </el-button>
          </template>
          <div class="space-y-2.5 text-xs">
            <!-- 执行档位：三段点选即切（热生效，下一轮按新档选角色）；
                 常驻状态行明确"下次发送生效"，切换后变绿 ✓ -->
            <div>
              <div class="mb-1 flex items-center justify-between text-ink-2">
                <span title="快速档=文档助手直达，日常档=DomainAgent 直接执行，集群档=Meta 全装编排">执行档位（本会话）</span>
                <span class="text-[10px] shrink-0" :class="gearJustSwitched ? 'text-success font-bold' : 'text-ink-3'">
                  {{ gearJustSwitched ? '✓ 已切换，下次发送生效' : '下次发送按此档执行' }}
                </span>
              </div>
              <div class="grid grid-cols-3 gap-1.5">
                <button v-for="g in (['fast', 'daily', 'cluster'] as SessionGear[])" :key="g"
                        type="button" class="gear-option" :class="{ active: gear === g }"
                        :title="`${GEAR_LABEL[g]}档（${GEAR_DESC[g]}）：点选即切换，下次发送生效`"
                        @click="onGearChange(g)">
                  <div class="gear-option-label">{{ GEAR_LABEL[g] }}档</div>
                  <div class="gear-option-desc">{{ GEAR_DESC[g] }}</div>
                </button>
              </div>
            </div>
            <!-- 本会话模型：点选即切（热生效，下一次 LLM 调用）；每个会话各自记住选择，互不串联 -->
            <div class="border-t border-line pt-2">
              <div class="mb-1 flex items-center justify-between text-ink-2">
                <span title="只影响本会话顶层 Agent；每个会话各自记住自己的选择，切换会话不互相影响">本会话模型（点选即切，仅本会话）</span>
                <span class="text-[10px] text-ink-3 shrink-0">{{ sessionBound ? '已记住到本会话' : '作为新会话默认' }}</span>
              </div>
              <el-input v-model="modelFilter" size="small" clearable placeholder="搜索模型 id / provider / 名称" />
              <div class="mt-1.5 max-h-44 overflow-y-auto">
                <div class="model-row" :class="{ active: !sessionModel }" @click="onSessionModelChange('')">
                  <div class="min-w-0">
                    <div class="text-ink truncate">跟随全局配置</div>
                    <div class="text-[10px] text-ink-3 truncate">
                      {{ sessionTopRole ? `${sessionTopRole.role_id} → ${sessionTopRole.provider}/${sessionTopRole.model}` : '按角色绑定（models.json）' }}
                    </div>
                  </div>
                  <el-icon v-if="!sessionModel" class="shrink-0 text-primary"><Check /></el-icon>
                </div>
                <div v-for="m in sessionModelCandidates" :key="m.id"
                     class="model-row group/model" :class="{ active: sessionModel === m.id }"
                     @click="onSessionModelChange(m.id)">
                  <div class="min-w-0">
                    <div class="text-ink truncate">{{ m.id }}<span v-if="m.name" class="text-ink-3"> · {{ m.name }}</span></div>
                    <div class="text-[10px] text-ink-3 truncate">{{ m.provider }}/{{ m.model }}</div>
                    <div class="text-[10px] text-ink-3 truncate" :title="`上下文 ${m.context_window || '默认'} / 输出 ${m.max_output_tokens || '默认'} tokens；可选思考档位：${thinkingLevelsLabel(m)}`">
                      上下文 {{ m.context_window ? formatTokens(m.context_window) : '默认' }} · 输出 {{ m.max_output_tokens ? formatTokens(m.max_output_tokens) : '默认' }} · {{ thinkingLevelsLabel(m) }}
                    </div>
                  </div>
                  <div class="flex items-center gap-1 shrink-0">
                    <el-icon v-if="sessionModel === m.id" class="text-primary"><Check /></el-icon>
                    <!-- 行操作（hover 显形）：一键全局应用 / 编辑条目。stop 防触发行点选切换 -->
                    <button type="button"
                            class="model-action" title="一键把全部角色切换到该模型（含思考档设置）"
                            @click.stop="openApplyAll(m)">
                      <el-icon><Position /></el-icon>
                    </button>
                    <button type="button"
                            class="model-action" title="编辑模型条目（连接参数 / 可选档位 / 角色白名单）"
                            @click.stop="openEditModel(m)">
                      <el-icon><EditPen /></el-icon>
                    </button>
                  </div>
                </div>
                <div v-if="!sessionModelCandidates.length" class="py-3 text-center text-ink-3">无匹配模型</div>
              </div>
            </div>
            <!-- 本会话设置：思考强度 / 信任模式（热生效，切换即 POST 后端） -->
            <div class="border-t border-line pt-2 grid grid-cols-2 gap-2">
              <div>
                <div class="mb-1 text-ink-2" title="只影响本会话顶层 Agent；运行中可改，下一次 LLM 调用生效。可选项按当前模型声明的 thinking_levels 过滤">思考强度（本会话）</div>
                <el-select v-model="thinking" size="small" class="w-full"
                           @change="onThinkingChange($event as SessionThinking)">
                  <el-option value="" label="跟随角色默认" />
                  <el-option v-for="t in sessionThinkingOptions" :key="t" :value="t" :label="t" />
                </el-select>
              </div>
              <div v-if="sessionBound && session">
                <div class="mb-1 text-ink-2" title="变更类操作的审批档位，切换下一工具调用生效">信任模式（本会话）</div>
                <el-select :model-value="trustMode" size="small" class="w-full"
                           @update:model-value="onTrustModeChange($event as TrustMode)">
                  <el-option value="suggest" label="suggest 逐条审批" />
                  <el-option value="auto-edit" label="auto-edit 审命令" />
                  <el-option value="full-auto" label="full-auto 全自主" />
                </el-select>
              </div>
            </div>
            <!-- 全局角色绑定：逐行内联（角色 | 模型下拉 | 思考强度下拉），选完即 POST 生效，
                 行上直接展示新绑定；当前档的顶层角色带"本档顶层"徽标 -->
            <div class="border-t border-line pt-2">
              <div class="mb-1 text-[10px] text-ink-3" title="写入 config/models.json role_bindings；只影响选择「跟随全局配置」的会话">全局角色绑定（影响所有会话的默认 · 选完即生效）</div>
              <div class="space-y-1.5">
                <div v-for="r in catalog?.roles || []" :key="r.role_id" class="role-row">
                  <div class="flex items-center gap-1 min-w-0" :title="`${r.role_id} 当前绑定 ${r.provider}/${r.model}`">
                    <span class="role-name">{{ r.role_id }}</span>
                    <span v-if="TOP_ROLE_BY_GEAR[gear] === r.role_id"
                          class="text-[9px] px-1 rounded shrink-0 bg-primary-soft text-primary">本档顶层</span>
                  </div>
                  <el-select :model-value="roleModelOf(r)" size="small" class="role-model-select" filterable
                             :loading="!!roleSwitching[r.role_id]"
                             :placeholder="`${r.provider}/${r.model}`"
                             @update:model-value="onRoleModelChange(r, $event as string)">
                    <el-option v-for="m in modelsForRole(r.role_id)" :key="m.id" :value="m.id"
                               :label="`${m.id} · ${m.provider}/${m.model}`" />
                  </el-select>
                  <el-select :model-value="roleThinkingOf(r)" size="small" class="role-thinking-select"
                             :disabled="!roleModelOf(r) || !!roleSwitching[r.role_id]"
                             title="角色绑定的思考强度（需先绑定模型；可选项按该模型声明的 thinking_levels 过滤）"
                             @update:model-value="onRoleThinkingChange(r, $event as string)">
                    <el-option value="" label="跟随" />
                    <el-option v-for="t in roleThinkingOptions(r)" :key="t" :value="t" :label="t" />
                  </el-select>
                </div>
                <div v-if="!catalog?.roles?.length && !modelsLoading" class="py-2 text-center text-ink-3">角色目录加载失败，重开弹层重试</div>
              </div>
              <div class="flex items-center justify-between gap-2 pt-2 flex-wrap">
                <div class="flex items-center gap-2">
                  <el-button link type="primary" size="small" @click="openAddModel">＋ 新增模型</el-button>
                  <el-button link type="primary" size="small" @click="openModelsPage">测试 / 备胎</el-button>
                </div>
                <span class="text-[10px] text-ink-3">切换含连通性探测，失败自动回滚</span>
              </div>
            </div>
          </div>
        </el-popover>
          <!-- 插件选择弹层（KIMI 式）：勾选 = 本会话优先/强制使用该插件；不勾选 = 模型自行判断 -->
          <el-popover v-model:visible="pluginPopoverVisible" placement="top-start" :width="340" trigger="click">
            <template #reference>
              <el-button text size="small" class="!text-ink-2 hover:!text-primary !px-2"
                         title="指定插件：勾选后本会话优先使用其工具；不勾选由模型自行判断">
                <el-icon><MagicStick /></el-icon>
                <span class="ml-1 text-xs">插件{{ pinnedPlugins.length ? `·${pinnedPlugins.length}` : '' }}</span>
              </el-button>
            </template>
            <div class="text-xs" v-loading="pluginsLoading">
              <div class="mb-1 text-ink-2">指定插件（勾选后本会话优先使用其工具）</div>
              <div v-if="selectablePlugins.length" class="max-h-64 overflow-y-auto">
                <div v-for="p in selectablePlugins" :key="p.id"
                     class="flex items-start gap-2 py-1.5 border-b border-line last:border-b-0">
                  <el-checkbox :model-value="pinnedPlugins.includes(p.id)" :disabled="pluginSaving"
                               class="!mr-0 shrink-0"
                               @change="onTogglePlugin(p.id, $event as boolean)" />
                  <div class="min-w-0 flex-1">
                    <div class="text-ink truncate">{{ p.name || p.id }}</div>
                    <div class="text-ink-3 text-[11px] truncate" :title="p.description">{{ p.description || p.id }}</div>
                  </div>
                  <span class="text-[10px] text-ink-3 shrink-0">{{ p.tools?.length ?? 0 }} 工具</span>
                </div>
              </div>
              <div v-else class="py-3 text-center text-ink-3">
                暂无可用插件（已启用且运行中的插件才会出现在这里）
              </div>
              <div class="flex items-center justify-between pt-2">
                <el-button link type="primary" size="small" @click="goPluginsPage">管理插件</el-button>
                <el-button link size="small" :disabled="!pinnedPlugins.length || pluginSaving" @click="clearPlugins">清空</el-button>
              </div>
            </div>
          </el-popover>
          <!-- 技能选择弹层：勾选 = 本会话直接加载技能全文并优先使用（learned 技能同时提权）；
               不勾选 = 模型自行判断。未绑定会话时选择会被记住，下次开新会话沿用 -->
          <el-popover v-model:visible="skillPopoverVisible" placement="top-start" :width="360" trigger="click">
            <template #reference>
              <el-button text size="small" class="!text-ink-2 hover:!text-primary !px-2"
                         :class="pinnedSkills.length ? '!text-primary' : ''"
                         title="指定技能：勾选后本会话直接加载技能全文并优先使用；learned 技能同时提升使用权重">
                <el-icon><Reading /></el-icon>
                <span class="ml-1 text-xs">技能{{ pinnedSkills.length ? `·${pinnedSkills.length}` : '' }}</span>
              </el-button>
            </template>
            <div class="text-xs" v-loading="skillsLoading">
              <div class="mb-1 text-ink-2">指定技能（勾选后全文直载并优先使用；下次新会话沿用）</div>
              <el-input v-model="skillFilter" size="small" clearable placeholder="搜索技能名称 / 描述 / 来源" />
              <div v-if="filteredSkills.length" class="mt-1.5 max-h-64 overflow-y-auto">
                <div v-for="sk in filteredSkills" :key="sk.id"
                     class="flex items-start gap-2 py-1.5 border-b border-line last:border-b-0">
                  <el-checkbox :model-value="pinnedSkills.includes(sk.id)" :disabled="skillSaving"
                               class="!mr-0 shrink-0"
                               @change="onToggleSkill(sk.id, $event as boolean)" />
                  <div class="min-w-0 flex-1">
                    <div class="text-ink truncate">{{ sk.name }}</div>
                    <div class="text-ink-3 text-[11px] truncate" :title="sk.description">{{ sk.description || sk.id }}</div>
                  </div>
                  <span v-if="sk.source" class="text-[10px] text-ink-3 shrink-0">
                    {{ SKILL_SOURCE_LABEL[sk.source] || sk.source }}
                  </span>
                </div>
              </div>
              <div v-else class="py-3 text-center text-ink-3">
                {{ skillFilter.trim() ? '无匹配技能' : '暂无可用技能（技能池为空）' }}
              </div>
              <div class="flex items-center justify-between pt-2">
                <el-button link type="primary" size="small" @click="goSkillsPage">管理技能</el-button>
                <el-button link size="small" :disabled="!pinnedSkills.length || skillSaving" @click="clearSkills">清空</el-button>
              </div>
            </div>
          </el-popover>
          <el-button text size="small" class="!text-ink-2 hover:!text-primary !px-2"
                     :disabled="pendingImages.length >= 4"
                     title="添加图片（或直接粘贴截图）"
                     @click="pickFiles">
            <el-icon><Picture /></el-icon>
          </el-button>
          <el-button text size="small" class="!text-ink-2 hover:!text-primary !px-2"
                     :disabled="pendingFiles.length >= MAX_FILES"
                     title="添加文件（SQL/Excel/PDF 等，也可直接粘贴或拖入）"
                     @click="pickAnyFiles">
            <el-icon><UploadFilled /></el-icon>
          </el-button>
        </div>
        <div class="flex items-center gap-2 shrink-0">
          <span class="text-[11px] text-ink-3 font-mono hidden sm:inline"
                :title="`输入 ${formatTokens(props.inputTokens || 0)} / 输出 ${formatTokens(props.outputTokens || 0)} tokens`">
            ↑{{ formatTokens(props.inputTokens || 0) }} ↓{{ formatTokens(props.outputTokens || 0) }}
          </span>
          <!-- 运行中 → 红色「停止」（对标 ChatGPT，唯一停止入口：弹窗可选是否同时停子 Agent）；
               其余状态一律「发送」。待澄清时额外挂一个静态「停止」逃生口（放弃当前提问），
               主按钮保持"发送"用于答复——旧"终止"按钮是该态唯一出口，不能没有。 -->
          <el-button v-if="running" type="danger" size="small" round
                     title="停止运行（可选择是否同时停止运行中的子 Agent）；Enter 仍可发送指令"
                     class="!bg-danger !border-danger hover:!bg-danger hover:!border-danger"
                     @click="emit('stop')">
            <el-icon class="mr-1"><VideoPause /></el-icon> 停止
          </el-button>
          <template v-else>
            <el-button v-if="awaitingClarify" text size="small"
                       class="!text-ink-3 hover:!text-danger !px-2 shrink-0"
                       title="放弃当前提问并停止会话"
                       @click="emit('stop')">
              停止
            </el-button>
            <el-button type="primary" size="small" round
                       :loading="loading"
                       :disabled="!canSend"
                       title="Enter 发送，Shift+Enter 换行"
                       class="!bg-primary !border-primary hover:!bg-[var(--bma-primary-hover)] hover:!border-[var(--bma-primary-hover)] disabled:opacity-50"
                       @click="handleSubmit">
              <el-icon class="mr-1"><Promotion /></el-icon> {{ awaitingClarify ? '答复' : '发送' }}
            </el-button>
          </template>
        </div>
      </div>
    </div>
    <input ref="fileRef" type="file" accept="image/png,image/jpeg,image/gif,image/webp" multiple class="hidden" @change="onFileChange" />
    <input ref="fileInputRef" type="file" multiple class="hidden" @change="onAnyFileChange" />

    <!-- 新会话「其它目录…」：完整目录选择器（原生选择框 / 网页浏览 / 手输路径），选定即回填 -->
    <el-dialog v-model="dirBrowseOpen" title="选择新会话工作目录" width="560" append-to-body>
      <WorkDirPicker :model-value="workDir || ''" :existing="knownDirs"
                     :placeholder="defaultDir || '默认目录'"
                     @update:model-value="onBrowsePicked" />
    </el-dialog>

    <!-- 模型表单独立组件：新增 / 编辑共用；保存仍由本组件负责，成功后刷新目录。 -->
    <ModelConfigDialog
      :visible="modelDialogVisible"
      :model="editingModel"
      :roles="catalog?.roles || []"
      :saving="modelSaving"
      @update:visible="modelDialogVisible = $event"
      @save="onSaveModel"
    />

    <!-- 一键全局应用：全部可切换角色绑定到同一模型 + 思考档；逐角色结果据实展示 -->
    <el-dialog v-model="applyAllVisible" title="一键应用到全部角色" width="440" append-to-body>
      <div class="space-y-3 text-xs">
        <div class="text-ink-2">
          将全部可切换角色绑定到 <span class="font-bold text-ink">{{ applyAllModel }}</span>：
        </div>
        <div>
          <div class="mb-1 text-ink-2">思考档（全部角色统一覆盖；跟随 = 各角色 roles.yaml 默认）</div>
          <el-select v-model="applyAllThinking" size="small" class="w-full">
            <el-option value="" label="跟随角色默认" />
            <el-option v-for="t in applyAllOptions" :key="t" :value="t" :label="t" />
          </el-select>
        </div>
        <div class="text-[11px] text-ink-3 leading-relaxed">
          后端先做一次连通性探测（fail-closed，失败全部保持原绑定）；探测通过后逐角色写入 models.json role_bindings。
          不在该模型 selectable_roles 白名单内的角色会标记 skipped。
        </div>
        <!-- 应用后的逐角色结果：失败/跳过必须可见，不伪装全成功 -->
        <div v-if="applyAllResults" class="border-t border-line pt-2 max-h-48 overflow-y-auto">
          <div v-for="r in applyAllResults" :key="r.role_id"
               class="flex items-center gap-2 py-0.5">
            <span class="w-24 shrink-0 font-medium">{{ r.role_id }}</span>
            <span :class="r.status === 'ok' ? 'text-success' : r.status === 'skipped' ? 'text-ink-3' : 'text-danger'">
              {{ r.status === 'ok' ? '✓ 已切换' : r.status === 'skipped' ? '跳过' : '✗ 失败' }}
            </span>
            <span v-if="r.error" class="text-[10px] text-ink-3 truncate" :title="r.error">{{ r.error }}</span>
          </div>
        </div>
      </div>
      <template #footer>
        <el-button size="small" @click="applyAllVisible = false">关闭</el-button>
        <el-button type="primary" size="small" :loading="applyAllRunning" @click="onApplyAll">
          {{ applyAllResults ? '再次应用' : '应用到全部角色' }}
        </el-button>
      </template>
    </el-dialog>
    </div>
  </div>
</template>

<style scoped>
/* 容器（.composer）负责边框/聚焦态，文本域自身去边框、透明背景；
   min-height 固定 72px，placeholder 用 ink-3 弱色 */
:deep(.composer .el-textarea__inner) {
  background-color: transparent !important;
  border: none;
  color: var(--bma-text);
  box-shadow: none !important;
  font-size: 13px;
  min-height: 72px !important;
  padding: 8px 8px 4px;
}
:deep(.composer .el-textarea__inner)::placeholder {
  color: var(--bma-text-3);
}
/* 本会话模型一键列表行：整行可点，选中项主色描边高亮 */
.model-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 8px;
  border-radius: 6px;
  border: 1px solid transparent;
  cursor: pointer;
}
.model-row:hover {
  background: var(--bma-primary-soft);
}
.model-row.active {
  border-color: var(--bma-primary);
  background: var(--bma-primary-soft);
}
/* 模型行 hover 操作钮（一键全局 / 编辑）：默认半隐，hover 行显形 */
.model-action {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 5px;
  border: none;
  background: transparent;
  color: var(--bma-text-3);
  cursor: pointer;
  opacity: 0;
  transition: opacity 0.15s, color 0.15s, background 0.15s;
}
.group\/model:hover .model-action,
.model-row.active .model-action {
  opacity: 1;
}
.model-action:hover {
  color: var(--bma-primary);
  background: var(--bma-card);
}
/* 执行档位三段点选：选中项主色描边，悬停软底 */
.gear-option {
  border: 1px solid var(--bma-border);
  border-radius: 6px;
  padding: 5px 4px 4px;
  text-align: center;
  cursor: pointer;
  background: transparent;
  color: var(--bma-text);
  line-height: 1.25;
}
.gear-option:hover {
  background: var(--bma-primary-soft);
}
.gear-option.active {
  border-color: var(--bma-primary);
  background: var(--bma-primary-soft);
}
.gear-option.active .gear-option-label {
  color: var(--bma-primary);
}
.gear-option-label {
  font-weight: bold;
  font-size: 12px;
}
.gear-option-desc {
  font-size: 10px;
  color: var(--bma-text-3);
  margin-top: 2px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
/* 全局角色绑定行：角色名 | 模型下拉（自适应） | 思考强度下拉（窄） */
.role-row {
  display: grid;
  grid-template-columns: 84px minmax(0, 1fr) 64px;
  align-items: center;
  gap: 6px;
}
.role-name {
  font-weight: 600;
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.role-model-select {
  width: 100%;
}
.role-thinking-select {
  width: 64px;
}
/* 新会话目录卡片网格：自动填充列、超高滚动；选中卡主色描边 + 软底 + 右上勾 */
.dir-card-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
  gap: 6px;
  max-height: 132px;
  overflow-y: auto;
}
.dir-card {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 7px 9px;
  border: 1px solid var(--bma-border);
  border-radius: 8px;
  background: var(--bma-card);
  cursor: pointer;
  text-align: left;
  position: relative;
  transition: border-color 0.15s, background 0.15s;
}
.dir-card:hover {
  border-color: var(--bma-primary);
}
.dir-card.active {
  border-color: var(--bma-primary);
  background: var(--bma-primary-soft);
}
.dir-card-icon {
  color: var(--bma-text-3);
  flex-shrink: 0;
  font-size: 15px;
}
.dir-card.active .dir-card-icon {
  color: var(--bma-primary);
}
.dir-card-name {
  font-size: 12px;
  font-weight: 600;
  color: var(--bma-text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.dir-card-path {
  font-size: 10px;
  color: var(--bma-text-3);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
}
.dir-card-check {
  position: absolute;
  top: 4px;
  right: 4px;
  color: var(--bma-primary);
  font-size: 12px;
}
.dir-card-more {
  border-style: dashed;
}
.hidden {
  display: none;
}
</style>
