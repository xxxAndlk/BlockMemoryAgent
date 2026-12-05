export type SessionStatus =
  | 'running'
  | 'completed'
  | 'error'
  | 'awaiting_clarify'
  | 'paused_on_child'
  | 'awaiting_child'

/** 用户消息图片的 HTTP 线型（与后端 agent.WireImage 对齐）。
 *  data 为 base64 编码内容（不带 data: 前缀）；后端 Go []byte JSON 编解码即 base64。 */
export interface WireImage {
  mime_type: string
  data: string
}

/** 待澄清问题的选项（来自 SSE awaiting_clarify 帧） */
export interface ClarifyOption {
  id: string
  label: string
  description?: string
}

/** 批量待澄清的单题（任务 140，SSE awaiting_clarify 帧 questions 数组项；与后端 ClarifyQuestionItem 对齐） */
export interface ClarifyQuestionItem {
  question: string
  multi_select?: boolean
  options?: ClarifyOption[]
}

/** SSE awaiting_clarify 帧驱动的待澄清状态（不 push 进 events，答复后复位） */
export interface ClarifyPending {
  options: ClarifyOption[]
  multiSelect: boolean
  questionId: string
  /** 长上下文（进度盘点/计划全文）：展示在问题之前（任务 140 问题①） */
  detail?: string
  /** 批量模式题目列表；长度>1 为批量（同屏分页改选、统一提交），缺失/≤1 为单题 */
  questions?: ClarifyQuestionItem[]
  /** 澄清附带的产物（演示视频等，SSE awaiting_clarify 帧 artifacts 字段）：问答卡内嵌展示 */
  artifacts?: ArtifactRef[]
  /** 答复剩余秒数（SSE 帧 timeout_sec，服务端现算；存在即显示倒计时，超时工具侧自行决策） */
  timeoutSec?: number
}

export interface ChatMessage {
  role: 'user' | 'assistant' | 'system'
  content: string
  timestamp: string
}

/** 信任模式（TODO 第10⑥ 三级信任，对标 Codex）：suggest=变更逐条审批 / auto-edit=命令与破坏性工具审批 / full-auto=全自主。 */
export type TrustMode = 'suggest' | 'auto-edit' | 'full-auto'

/** 会话执行档位（TODO #14 三档全手动，2026-09-16）：fast=文档助手顶层直达 / daily=DomainAgent 顶层直接执行（默认）/ cluster=Meta 全装编排。 */
export type SessionGear = 'fast' | 'daily' | 'cluster'

/** 会话级思考强度（2026-09-16）：off|low|medium|high；空串 = 跟随角色默认。只影响本会话顶层 Agent。 */
export type SessionThinking = '' | 'off' | 'low' | 'medium' | 'high'

/**
 * 会话摘要（GET /sessions 列表线型，与后端 server.sessionSummary 对齐）。
 * 列表不带 events/messages：单会话事件流可达数 MB，整包下发会把首屏拖慢；
 * 需要明细的页面走 GET /sessions/{id}（返回完整 Session）。
 */
export interface SessionSummary {
  id: string
  goal: string
  /** 会话短标题（2026-11-26，轻量模型异步生成）：空/缺省 = 未生成，展示回落 goal。 */
  title?: string
  status: SessionStatus
  result?: string
  started_at: string
  ended_at?: string
  /** 每会话工作目录：空/缺省 = 后端默认目录。 */
  work_dir?: string
  /** 临时工作目录（可选）。 */
  temp_dir?: string
  /** 信任模式（TODO 第10⑥）：suggest=变更逐条审批 / auto-edit=命令与破坏性工具审批 / full-auto=全自主；空 = 后端回退现网语义。 */
  trust_mode?: TrustMode | ''
  /** 执行档位（TODO #14 三档全手动）：fast|daily|cluster；空 = 未设置（按集群档现行为兜底）。 */
  gear?: SessionGear | ''
  /** 会话级思考强度（2026-09-16）：off|low|medium|high；空/缺省 = 跟随角色默认。 */
  thinking?: SessionThinking
  /** 会话级模型覆盖（2026-10-19，models.json 条目 ID）：空/缺省 = 跟随全局角色绑定。 */
  model?: string
  /** 会话级指定插件 ID 列表（KIMI 式插件选择）：选中 = 优先/强制使用；空/缺省 = 未指定（模型自行判断）。 */
  pinned_plugins?: string[]
  /** 会话级指定技能名称列表（技能选择器）：选中 = 技能全文直接加载并优先使用；空/缺省 = 未指定。 */
  pinned_skills?: string[]
  /** 会话用途：router_home = 路由入口（S4，不要求群）；superagent_home = 存量别名；空 = 普通会话。 */
  kind?: string
  /** 会话所属群（群=项目边界）：群页凭它认领本群的群会话。 */
  group_id?: string
  /** 私聊会话所属 Bot（批次 E 预留）。 */
  bot_id?: string
}

export interface Session extends SessionSummary {
  /** 软停止销毁倒计时截止时间（TODO #37）：软停止后非空，续跑/到期后清空。 */
  destroy_at?: string | null
  /** 当前正在流式生成的助手文本（仅运行中有值，SSE 快照/live 帧携带），对齐 TUI 实时汇报展示。 */
  streaming_text?: string
  /** 当前思考阶段过程文本（瞬时，仅运行中有值）。 */
  thinking_text?: string
  /** 界面部件最新数据快照（widget_id → payload 文本，瞬时通道；重连后随快照补发）。 */
  widget_data?: Record<string, string>
  events: SessionEvent[]
  messages: ChatMessage[]
}

// ---- 会话指令模式（goal/loop，2026-10-18）：指令经独立端点查询，不走会话快照 ----

/** 会话运行模式：normal=普通单轮对话 / goal=多轮自主推进直到完成 / loop=按间隔重复执行。 */
export type SessionRunMode = 'normal' | 'goal' | 'loop'

/** 指令下发载荷（PUT /sessions/:id/directive 的 body；也是创建会话/发消息的可选 directive 字段）。 */
export interface SessionDirectiveSpec {
  mode: SessionRunMode
  objective?: string
  /** 完成条件（goal；可空，按目标语义判定） */
  completion_criterion?: string
  /** 最大轮数（goal；0/缺省 = 不限） */
  max_turns?: number
  /** 截止时间（goal；RFC3339，toISOString() 产物；可空） */
  deadline?: string
  /** 循环间隔秒（loop） */
  loop_interval_sec?: number
  /** 停止条件（loop；空 = 手动停） */
  loop_until?: string
}

/** 会话指令（服务端行；status=active/complete/failed/stopped）。 */
export interface SessionDirective {
  id: string
  session_id: string
  mode: SessionRunMode
  objective: string
  completion_criterion: string
  max_turns: number
  deadline: string | null
  loop_interval_sec: number
  loop_until: string
  status: 'active' | 'complete' | 'failed' | 'stopped'
  turn_count: number
  last_eval: string
  created_at: string
  updated_at: string
}

/** 指令回查提醒（遇审核等待自动安排的 once/interval 提醒）。 */
export interface SessionReminder {
  id: string
  session_id: string
  directive_id: string
  kind: 'once' | 'interval'
  text: string
  run_at: string
  status: string
  created_by: string
  created_at: string
}

/** GET/PUT /sessions/:id/directive 响应信封。 */
export interface SessionDirectiveView {
  directive: SessionDirective | null
  pending_reminders: SessionReminder[]
}

export interface BaseSessionEvent {
  type: string
  agent: string
  message: string
  timestamp: string
  kind?: string
  tool?: string
  tool_path?: string
  tool_output?: string
  tool_error?: string
  tool_args?: string
  success?: boolean
  prompt?: string
  input_tokens?: number
  output_tokens?: number
  detail_json?: string
}

export interface UserMessageEvent extends BaseSessionEvent {
  type: 'user_message'
}

export interface ToolCallEvent extends BaseSessionEvent {
  type: 'tool_call'
  kind: 'tool_call'
}

export interface ToolExecEvent extends BaseSessionEvent {
  type: 'tool_exec'
}

export interface LLMEvent extends BaseSessionEvent {
  kind: 'llm' | 'llm_result' | 'llm_response' | 'think' | 'intend' | 'prompt' | 'agent_done' | 'wait' | 'graph_step'
}

export interface ErrorEvent extends BaseSessionEvent {
  type: 'error'
  kind?: 'error'
}

export interface TokenUsageEvent extends BaseSessionEvent {
  kind: 'token_usage'
}

export type SessionEvent =
  | UserMessageEvent
  | ToolCallEvent
  | ToolExecEvent
  | LLMEvent
  | ErrorEvent
  | TokenUsageEvent
  | BaseSessionEvent

export function isUserMessageEvent(ev: SessionEvent): ev is UserMessageEvent {
  return ev.type === 'user_message'
}

export function isToolCallEvent(ev: SessionEvent): ev is ToolCallEvent {
  return ev.type === 'tool_call' || ev.kind === 'tool_call'
}

export function isToolExecEvent(ev: SessionEvent): ev is ToolExecEvent {
  return ev.type === 'tool_exec'
}

/** 工具调用之间的中间正文（后端 kind=assistant_text）：该事件到达即表示上一轮流式正文已落盘，
 *  live 行可以清掉——不清会与正文块同屏重复。 */
export function isAssistantTextEvent(ev: SessionEvent): boolean {
  return ev.kind === 'assistant_text'
}

export function isLLMEvent(ev: SessionEvent): ev is LLMEvent {
  const kinds = new Set([
    'llm',
    'llm_result',
    'llm_response',
    'think',
    'intend',
    'prompt',
    'agent_done',
    'wait',
    'graph_step',
  ])
  return !!(ev.kind && kinds.has(ev.kind))
}

export function isErrorEvent(ev: SessionEvent): ev is ErrorEvent {
  return ev.type === 'error' || ev.kind === 'error' || ev.success === false
}

export function isTokenUsageEvent(ev: SessionEvent): ev is TokenUsageEvent {
  return ev.kind === 'token_usage'
}

export interface AgentNode {
  inst_id: string
  role_def_id: string
  name: string
  type: string
  domain: string
  status: string
  parent_id: string
  /** 实例活性（2026-09 后端新增）：true=活着（运行中或热驻 idle 可直接唤醒），
   *  false=冷驻（已销毁可复活）或终态；缺失=旧后端，前端不额外标注。 */
  hot?: boolean
  goal?: string
  block_id?: string
  /** 活动证据：最近活动种类（llm_start/tool:<名>/stream 等），空=无监控条目 */
  activity_kind?: string
  /** 活动证据：最近活动距今时长（"5s" 格式） */
  last_activity_ago?: string
  /** 逻辑任务与执行切片身份；续跑保持 task/attempt、切换 run。 */
  task_id?: string
  attempt_id?: string
  run_id?: string
  slot_epoch?: number
  continuation_seq?: number
  pause_cause?: string
  checkpoint_id?: string
  /** 批准前的执行切片；用于重复批准的幂等校验与审计。 */
  continuation_source_run_id?: string
  /** pending=等待直接父 Meta 决策；starting=已批准启动；discarded=已放弃。 */
  continuation_decision?: 'pending' | 'approved' | 'starting' | 'discarded' | 'completed' | 'obsolete' | string
  continuation_reason?: string
  decision_by?: string
}

/**
 * Agent 可视成果引用（ShowArtifact 工具产出 / 工具输出里的 .bma 产物路径）。
 * 只带工作区相对路径，媒体本体走 GET /api/sessions/:id/workspace/*path 流式读取。
 */
export interface ArtifactRef {
  kind: 'image' | 'video' | 'audio' | 'html' | 'pdf' | 'markdown' | 'code' | 'json' | 'csv' | 'xlsx' | 'txt' | 'unknown' | string
  /** 工作区相对路径（正斜杠） */
  path: string
  title?: string
  caption?: string
  mime?: string
  /** 文件大小（字节）；后端未下发时不显示大小（TODO #26 A 卡片不强加后端改动） */
  size?: number
  /** 自动兜底识别出来的（非工具显式登记）：用于文案区分 */
  inferred?: boolean
  /** kind=widget 时的初始数据（JSON 字符串，由 ShowArtifact 的 data 参数透传） */
  data?: string
}

/** 从 tool_exec 事件的 detail_json 里取出 ShowArtifact 登记的成果。 */
export function artifactsFromDetail(detailJson?: string): ArtifactRef[] {
  if (!detailJson) return []
  try {
    const d = JSON.parse(detailJson) as { artifacts?: ArtifactRef[] }
    if (!Array.isArray(d.artifacts)) return []
    return d.artifacts.filter((a) => a && typeof a.path === 'string' && a.path.length > 0)
  } catch {
    return [] // detail_json 是自由字段，解析失败按无成果处理
  }
}

/**
 * 从 user_message 事件的 detail_json 里取出用户上传的文件附件（2026-10-14 对话输入
 * 文件附件）：后端落盘到工作区 .bma/uploads/ 后挂 {"attachments":[{"name","path","size"}]}，
 * 前端在用户气泡下渲染文件卡片。kind 按扩展名推断（复用 EXT_ARTIFACT_KIND），
 * 推断不出给 'unknown' 不丢卡；解析失败/非数组返回 []（同 artifactsFromDetail 容错）。
 */
export function attachmentsFromDetail(detailJson?: string): ArtifactRef[] {
  if (!detailJson) return []
  try {
    const d = JSON.parse(detailJson) as { attachments?: { name?: string; path?: string; size?: number }[] }
    if (!Array.isArray(d.attachments)) return []
    return d.attachments
      .filter((a) => a && typeof a.path === 'string' && a.path.length > 0)
      .map((a) => {
        const path = a.path as string
        const ext = path.split('.').pop()?.toLowerCase() || ''
        return {
          kind: EXT_ARTIFACT_KIND[ext] || 'unknown',
          path,
          title: a.name || path.split('/').pop() || path,
          size: typeof a.size === 'number' ? a.size : undefined,
        }
      })
  } catch {
    return [] // detail_json 是自由字段，解析失败按无附件处理
  }
}

/**
 * 从提问事件的 detail_json 里取出「提问前的答复正文」快照。
 *
 * 模型常见「先输出正文、再调 ask_user」：正文只活在流式瞬时字段里，不落事件，
 * 待澄清态一切换就把上一段输出整段吞掉（用户只看到思考链）。后端在提问事件上挂了
 * `{"report_text": ...}`，前端把它渲染在问答卡上方——刷新/回放/重启后仍在。
 */
export function clarifyReportFromDetail(detailJson?: string): string {
  if (!detailJson) return ''
  try {
    const d = JSON.parse(detailJson) as { report_text?: string }
    return typeof d.report_text === 'string' ? d.report_text : ''
  } catch {
    return '' // detail_json 是自由字段，解析失败按无正文处理
  }
}

/**
 * 从派发事件（kind=sub_agent_dispatch）的 detail_json 里取出中文领域名。
 *
 * 事件 Tool 字段只放得下角色 ID（domain 角色恒为 "domain"），一波 9 个领域会同名，
 * 展示名因此随 detail_json 带出。域名为空时返回空串（调用方回退角色 ID）。
 */
export function domainFromDetail(detailJson?: string): string {
  if (!detailJson) return ''
  try {
    const d = JSON.parse(detailJson) as { domain?: string }
    return typeof d.domain === 'string' ? d.domain : ''
  } catch {
    return '' // detail_json 是自由字段，解析失败按无领域名处理
  }
}

/** 扩展名 → 成果卡片类型（自动兜底识别用，TODO #26 A 扩展文档/代码类）。 */
const EXT_ARTIFACT_KIND: Record<string, string> = {
  png: 'image', jpg: 'image', jpeg: 'image', gif: 'image', webp: 'image', svg: 'image',
  mp4: 'video', webm: 'video', mov: 'video', mkv: 'video',
  mp3: 'audio', wav: 'audio', m4a: 'audio', ogg: 'audio', flac: 'audio',
  html: 'html', htm: 'html',
  // 文档/数据：紧凑文件卡（不内嵌预览，操作=预览/下载/在文件夹中显示）
  pdf: 'pdf',
  md: 'markdown', markdown: 'markdown',
  json: 'json', csv: 'csv', tsv: 'csv', txt: 'txt', log: 'txt',
  xlsx: 'xlsx', xls: 'xlsx', docx: 'unknown', doc: 'unknown', zip: 'unknown',
  // 代码：按「代码」文件卡处理（预览走文件树高亮）
  go: 'code', py: 'code', js: 'code', mjs: 'code', cjs: 'code', jsx: 'code',
  ts: 'code', mts: 'code', tsx: 'code', vue: 'code',
  java: 'code', c: 'code', cc: 'code', cpp: 'code', h: 'code', hpp: 'code',
  cs: 'code', rs: 'code', rb: 'code', php: 'code', swift: 'code', kt: 'code',
  sh: 'code', bash: 'code', ps1: 'code', bat: 'code',
  css: 'code', scss: 'code', less: 'code', sql: 'code', yaml: 'code', yml: 'code',
  xml: 'code', toml: 'code', ini: 'code', dockerfile: 'code',
}

/**
 * 从工具输出文本里兜底识别可视成果路径（Agent 没调 ShowArtifact 也能出卡）。
 *
 * 只认 `.bma/` 下的产物目录：该前缀是 Agent 产出媒体/截图的统一落点
 * （images / od-artifacts / ui-artifacts / videos / artifacts），按 `/.bma/` 锚点截取
 * 就能同时兼容"绝对路径"与"工作区相对路径"两种写法，也避免把普通源码里的
 * 路径字符串误判成媒体。
 */
export function inferArtifactsFromOutput(output?: string): ArtifactRef[] {
  if (!output) return []
  const out: ArtifactRef[] = []
  const seen = new Set<string>()
  // 按空白与常见标点切词后逐词检查（比"路径前缀正则"稳：不用猜路径前面是什么，
  // 中英文标点/尖括号包裹的路径都能切出来）。
  for (const token of output.split(/[\s"'`()=<>,;:!?|\[\]{}、。：，；！？（）、【】「」《》…—～·]+/)) {
    const norm = token.replace(/\\/g, '/')
    const i = norm.indexOf('.bma/')
    if (i < 0) continue
    const path = norm.slice(i)
    // 只认产物目录下的媒体文件（.bma/shared、.bma/tool_outputs 等非展示内容不在此列）。
    if (!/^(images|od-artifacts|ui-artifacts|videos|artifacts)\//.test(path.slice(5))) continue
    const ext = path.split('.').pop()?.toLowerCase() || ''
    const kind = EXT_ARTIFACT_KIND[ext]
    if (!kind || seen.has(path)) continue
    seen.add(path)
    out.push({ kind, path, inferred: true })
  }
  return out
}

// kind 合法值：四类内嵌媒体 + 紧凑文件卡类型（TODO #26 A）+ widget（界面部件，2026-10-13）。
// 不在集合内时按 path 扩展名推断（复用 EXT_ARTIFACT_KIND），推断不出同样丢弃。
const ARTIFACT_KINDS = new Set(['image', 'video', 'audio', 'html',
  'pdf', 'markdown', 'code', 'json', 'csv', 'xlsx', 'txt', 'unknown', 'widget'])

/**
 * 清洗 SSE awaiting_clarify 帧的 artifacts 字段（后端契约外的脏数据不放进问答卡）：
 * 非数组按无产物处理；元素缺 kind/path 丢弃；kind 不在合法枚举内时按 path 扩展名
 * 推断（复用 EXT_ARTIFACT_KIND），推断不出同样丢弃。
 */
export function clarifyArtifactsFromFrame(raw: unknown): ArtifactRef[] {
  if (!Array.isArray(raw)) return []
  const out: ArtifactRef[] = []
  for (const a of raw) {
    if (!a || typeof a !== 'object') continue
    const item = a as ArtifactRef
    if (typeof item.path !== 'string' || !item.path) continue
    let kind = typeof item.kind === 'string' ? item.kind : ''
    if (!ARTIFACT_KINDS.has(kind)) {
      const ext = item.path.split('.').pop()?.toLowerCase() || ''
      kind = EXT_ARTIFACT_KIND[ext] || ''
    }
    if (!kind) continue
    out.push({ ...item, kind })
  }
  return out
}

export interface SubTask {
  id: string
  title: string
  assignee?: string
  status: string
  result?: string
  depends_on?: string[]
  created_at: string
  updated_at: string
}

export interface TaskBoardData {
  topic_id: string
  goal: string
  status: string
  constraints?: Record<string, string>
  tasks: SubTask[]
  updated_at: string
}

export interface Skill {
  skill_id: string
  name: string
  description: string
  domain: string
  tool_ref: string
  cost: number
  tags: string[]
  /** 来源：yaml | dir | bundle | builtin | learned（技能选择器展示用）。 */
  source?: string
  /** SKILL.md 正文全文（列表接口会返回，选择器不展示；勿在列表页大面积渲染）。 */
  content?: string
  usage_example?: string
}

export interface HealthStatus {
  name: string
  online: boolean
  latency_ms?: number
  detail: string
}

// ---- 界面部件（Widget，2026-10-13）----

/** SSE widget_data 帧（瞬时通道，不落库）：widget_id → 最新 payload 文本（可能是 JSON 文本）。 */
export interface WidgetDataFrame {
  type: 'widget_data'
  widget_id: string
  payload: string
}

/**
 * 部件连接器（2026-10-17 Widget「连接器」：万物皆可外接，widget.json 清单 connector 段）。
 * 四种 type：url=iframe 直连外部页面 / api=后端定时拉外部 HTTP 接口 / mcp=后端定时调 MCP 插件工具 /
 * webhook=反向，外部系统 POST 数据进来推给部件。后三种无 entry 文件时为「裸接件」，由通用数据卡直显。
 */
export interface WidgetConnector {
  type: 'url' | 'api' | 'mcp' | 'webhook'
  /** url=外部页面地址 / api=数据接口 URL / mcp=MCP 工具名（webhook 不需要） */
  target?: string
  /** api 类型的 HTTP 方法（GET/POST） */
  method?: string
  /** api 类型的请求头（值支持 ${ENV_VAR} 由后端展开） */
  headers?: Record<string, string>
  /** api 类型的请求体（POST 时可选，原文透传） */
  body?: string
  /** mcp 类型的工具调用参数（JSON 对象） */
  args?: Record<string, unknown>
  /** api/mcp 定时刷新间隔秒 */
  interval_sec?: number
  /** 单次请求/调用超时秒 */
  timeout_sec?: number
  /** webhook 明文 token（仅创建/再生时由后端生成返回） */
  token?: string
}

/** 部件清单信息（与后端 widgets.Info 对齐；id = widgets/ 下的目录名）。 */
export interface WidgetInfo {
  id: string
  name: string
  version?: string
  description?: string
  entry: string
  enabled: boolean
  updated_at?: string
  files?: string[]
  /** 创建者归属（Agent 实例/用户），旧清单缺省为空。 */
  owner?: string
  /** 连接器配置（清单 connector 段；无连接器部件缺省为空）。 */
  connector?: WidgetConnector
  /** webhook 类型详情/创建/再生响应附带：回调地址（相对路径，展示时拼 origin）。 */
  hook_url?: string
}

/** 回收站条目（GET /widgets/trash 返回 trash 数组项；目录名形如 <id>.<timestamp>）。 */
export interface WidgetTrashEntry {
  name: string
  id?: string
  deleted_at?: string
}
