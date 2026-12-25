// Package agent 定义了会话、消息、查询等核心 DTO 与常量，
// 作为 Agent 编排层与上层（HTTP/TUI）之间的数据契约。
package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/pkg/enums"
)

// 用户消息图片限流（与 MCP 图片透传 mcpbridge 上限对齐：4 张 / 单张 4MiB）。
// 双层执行：TUI 粘贴时拒绝 + HandleSessionMessage 400。
const (
	// MaxMessageImages 单条用户消息最多携带图片张数。
	MaxMessageImages = 4
	// MaxMessageImageBytes 单张图片 base64 解码后的最大字节数。
	MaxMessageImageBytes = 4 << 20
)

// WireImage 是用户消息图片的 HTTP 线型 DTO（TUI/Web -> server）。
// server 不直接依赖 tool 包，经 ToResultImage 转入内存类型。
type WireImage struct {
	// MIMEType 图片类型（image/png、image/jpeg/gif/webp）。
	MIMEType string `json:"mime_type"`
	// Data 为 base64 编码内容（encoding/json 对 []byte 原生 base64 编解码）。
	Data []byte `json:"data"`
}

// ToResultImage 把线型 DTO 转为链路内统一图片类型。
func (w WireImage) ToResultImage() tool.ResultImage {
	return tool.ResultImage{MIMEType: w.MIMEType, Data: w.Data}
}

// ParseWireImages 校验并转换 HTTP 线型图片列表（超限报错），
// 供 server 层使用（server 不直接依赖 tool 包）。
func ParseWireImages(imgs []WireImage) ([]tool.ResultImage, error) {
	if len(imgs) > MaxMessageImages {
		return nil, fmt.Errorf("单条消息最多携带 %d 张图片", MaxMessageImages)
	}
	out := make([]tool.ResultImage, 0, len(imgs))
	for _, img := range imgs {
		if len(img.Data) > MaxMessageImageBytes {
			return nil, fmt.Errorf("单张图片超过大小上限（4MiB）")
		}
		out = append(out, img.ToResultImage())
	}
	return out, nil
}

// 用户消息视频限流：视频体积远超图片，传宿主路径不传内容
// （TUI 与本地 Gin 服务同机同进程，路径语义成立；未来前后端分离需改 multipart 上传）。
// 双层执行：TUI 粘贴时拒绝 + HandleSessionMessage 400。
const (
	// MaxMessageVideos 单条用户消息最多携带视频个数。
	MaxMessageVideos = 2
	// DefaultMaxVideoBytes 单个视频文件默认大小上限（200MB）。
	DefaultMaxVideoBytes = 200 << 20
)

// videoExtMIME 视频扩展名白名单（key 均为小写，查找时 strings.ToLower）。
var videoExtMIME = map[string]string{
	".mp4":  "video/mp4",
	".webm": "video/webm",
	".mov":  "video/quicktime",
	".mkv":  "video/x-matroska",
	".avi":  "video/x-msvideo",
}

// VideoMIMEByExt 按文件扩展名（含点、大小写不敏感）返回视频 MIME 类型；
// 非白名单扩展名返回 false。TUI 侧判定剪贴板文件是否视频复用此函数。
func VideoMIMEByExt(ext string) (string, bool) {
	mime, ok := videoExtMIME[strings.ToLower(ext)]
	return mime, ok
}

// WireVideo 是用户消息视频附件的 HTTP 线型 DTO：只传宿主机文件路径，
// 服务端（与 TUI 同机）读文件抽帧，避免 base64 大体积过 JSON。
type WireVideo struct {
	// Path 视频文件的宿主机绝对路径。
	Path string `json:"path"`
	// MIMEType 视频类型，可省略（服务端按扩展名推断回填）。
	MIMEType string `json:"mime_type,omitempty"`
}

// ParseWireVideos 校验并规范化 HTTP 线型视频列表：数量上限、扩展名白名单、
// 文件存在、大小 ≤ maxBytes（maxBytes<=0 取 DefaultMaxVideoBytes），
// mime 缺省按扩展名回填。供 server 层使用（超限返回 400 语义的错误）。
func ParseWireVideos(vs []WireVideo, maxBytes int64) ([]WireVideo, error) {
	if len(vs) > MaxMessageVideos {
		return nil, fmt.Errorf("单条消息最多携带 %d 个视频", MaxMessageVideos)
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxVideoBytes
	}
	out := make([]WireVideo, 0, len(vs))
	for _, v := range vs {
		if v.Path == "" {
			return nil, fmt.Errorf("视频路径为空")
		}
		mime, ok := VideoMIMEByExt(filepath.Ext(v.Path))
		if !ok {
			return nil, fmt.Errorf("不支持的视频格式 %q（支持 mp4/webm/mov/mkv/avi）", filepath.Ext(v.Path))
		}
		info, err := os.Stat(v.Path)
		if err != nil {
			return nil, fmt.Errorf("视频文件不可读 %s: %w", v.Path, err)
		}
		if info.Size() > maxBytes {
			return nil, fmt.Errorf("视频超过大小上限（%dMB）: %s", maxBytes>>20, v.Path)
		}
		if v.MIMEType == "" {
			v.MIMEType = mime
		}
		out = append(out, v)
	}
	return out, nil
}

// KindSuperagentHome 总管入口会话的 kind 标记（2026-12-04，batch B1）。
// 会话必须绑定一个群（GroupID 必填），顶层角色由 SetSupervisorRole 注入的 bot_router 接管。
//
// **已由 KindRouterHome 取代**（S4，2026-12-06）：群从"项目边界"降级为"协作房间"，
// 路由不再需要先有群。保留常量只为读出存量会话（建会话时的兼容映射 + 迁移 SQL）。
const KindSuperagentHome = "superagent_home"

// KindRouterHome 路由入口会话的 kind 标记（S4，2026-12-06）。
//
// 与 KindSuperagentHome 的两点差别：
//  1. **不要求 group_id**：路由是默认入口，用户第一句话就该能落地，不该先建群；
//  2. 顶层角色按 kind 判定（而不是按"有没有挂群"），普通会话完全不受影响。
//     S4 之前那条 `groupID != ""` 的判定在群聊架构下是对的（2026-12-04 修过一次
//     "所有会话都变总管、普通会话连 WriteFile 都没有"），但新架构下它会让
//     "不想用路由的用户"和"想用但还没建群的用户"都得不到正确行为。
const KindRouterHome = "router_home"

// CreateRequest 表示创建新会话的请求。
// Goal 是会话的目标或任务描述，Meta 用于携带额外的元数据。
type CreateRequest struct {
	Goal string // Goal 本次会话的目标/任务描述
	// WorkDir 每会话工作目录(绝对路径),空=进程默认
	WorkDir string
	Meta    map[string]any
	// Images 首条消息携带的图片（Alt+V 粘贴）：内存透传不持久化，仅首轮注入。
	Images []tool.ResultImage
	// Videos 首条消息携带的视频（Alt+V 粘贴视频文件）：CreateSession 内抽帧
	// 并入 Images、元数据文本并入 Goal，Videos 本身不持久化。
	Videos []WireVideo
	// Attachments 首条会话消息携带的文件附件（Web 粘贴/上传 SQL、Excel 等）：
	// server 层已落盘到会话工作区、引用文本已拼进 Goal，这里只透传结构化列表
	// 供首条 user_message 事件的 detail_json（前端文件卡片）；不持久化。
	Attachments []WireAttachment
	// Gear 显式指定初始执行档位（TODO #14 新会话页选档）：合法枚举（fast|daily|cluster）
	// 覆盖 config agent.default_gear；空/非法 = 回落默认。HTTP 层负责 400 校验。
	Gear string
	// Thinking 会话级思考强度（2026-09-16）：off|low|medium|high，空=跟随角色默认。
	// 只覆盖本会话顶层 Agent；HTTP 层负责 400 校验。
	Thinking string
	// Model 会话级模型覆盖（2026-10-19，models.json 条目 ID，空=跟随全局角色绑定）：
	// 只覆盖本会话顶层 Agent（与会话级思考强度同口径），运行中可经 HTTP 热切换。
	// 创建路径从宽：条目不存在则丢弃并记事件，不阻断建会话（agent 层校验）。
	Model string
	// PinnedPlugins 会话级指定插件（KIMI 式插件选择）：用户显式勾选后其工具强制预挂到
	// 会话顶层 scope（绕过角色天花板，同 plugins.yaml top_level 语义）并注入提示块
	// 要求优先使用；空=不指定（模型经 tool_catalog/tool_mount 自行判断）。
	// 创建路径从宽：无效 ID（不存在/未启用/未运行）丢弃并记事件，不阻断建会话。
	PinnedPlugins []string
	// PinnedSkills 会话级指定技能（技能选择器）：用户显式勾选后技能全文直接注入本会话
	// 顶层 Agent 系统提示（免 load_skill 按需取用）并要求优先使用；learned 技能同时
	// 提升使用权重（use_count+1，影响经验技能 top-N 排序与冷淘汰）。空=不指定。
	// 创建路径从宽：无效名称（不在技能池）丢弃并记事件，不阻断建会话。
	PinnedSkills []string
	// NonInteractive 无人值守会话（DAG 定时派发等）：ask_user 不挂起等用户，
	// 直接返回"自行决策"答复让 Agent 继续跑。
	NonInteractive bool
	// FreshLoop 开启纯净循环模式（SuperAgent 多 Bot 循环）：强制路由顶层 +
	// 无人值守（ask_user 不挂起）+ 每轮 Bot 用完即退役、禁止跨轮复用。
	FreshLoop bool
	// ProjectGroup 开启「项目群自治」模式：建群拉入可复用专家与项目负责人 Lead，
	// Bot 间在群聊按 @ 规则协作，路由退到观察位（仅被升级求助时问用户）。
	ProjectGroup bool
	// Directive 指令模式（goal 目标 / loop 循环，2026-10-18）：非 nil 时创建即生效。
	// objective 为空由 CreateSession 回落为 Goal 文本。
	Directive *DirectiveSpec
	// Kind 会话用途标记（2026-12-04，SuperAgent 批次 B1）：只有 superagent_home
	// （总管入口）一种。空 = 普通会话（旧行为）。HTTP 层负责枚举校验。
	Kind string
	// GroupID 总管入口绑定的群（群=项目边界）：非空时必须能解析到群；WorkDir
	// 为空时回落群目录；工单工具从会话 ctx 拿到群 ID（派工边界 + 结果回投）。
	GroupID string
	// BotID 私聊会话所属 Bot（批次 E 预留；目前只做标记与透出）。
	BotID string
}

// ResumeRequest 表示恢复一个此前暂停或已结束的会话。
// CarryOver 用于携带历史上下文，UserInput 是用户本次的新输入。
type ResumeRequest struct {
	CarryOver string // CarryOver 需要继承到本次会话的历史上下文摘要
	UserInput string // UserInput 用户当前输入的新消息/指令
}

// Message 表示会话中一次单聊消息。
// Role 标识发送者角色，Content 为消息正文，Timestamp 为消息产生时间。
type Message struct {
	Role      string    // Role 消息发送者角色，例如 user / assistant / system
	Content   string    // Content 消息正文内容
	Timestamp time.Time // Timestamp 消息产生的时间戳
	// Images 用户随消息粘贴的图片（Alt+V）：内存透传不持久化，ToServerSession
	// 显式映射不透出；重启后历史仅保留 Content 里的 [image:N] 占位文本。
	Images []tool.ResultImage
	// Videos 用户随消息粘贴的视频文件（Alt+V 粘贴视频）：sendMessage 内抽帧
	// 并入 Images、元数据文本并入 Content 后即弃（不入 session.Messages），
	// 与 Images 同为内存透传不持久化。
	Videos []WireVideo
	// Attachments 用户随消息粘贴的文件附件（Web 粘贴/上传 SQL、Excel 等）：
	// server 层已落盘到会话工作区、引用文本已拼进 Content，这里只透传结构化
	// 列表供 user_message 事件的 detail_json（前端文件卡片）；与 Images 同为
	// 内存透传不持久化。
	Attachments []WireAttachment
}

// Query 表示对会话发起的只读查询。
// Kind 指定查询类别，Args 承载查询所需的参数。
type Query struct {
	Kind string         // Kind 查询类型，通常取 QueryKind 系列常量
	Args map[string]any // Args 查询参数，按具体 Kind 解析
}

// Result 表示 Query 查询的返回结果。
// Data 承载具体的查询结果数据，类型为 any 以适应不同查询类别。
type Result struct {
	Data any // Data 查询返回的具体数据
}

// QueryKind 系列常量定义了只读查询的类别标识。
// 这些常量统一用于 Query.Kind，便于 agent 内部路由到对应的查询处理器。
const (
	QueryKindBoard        = "board"         // QueryKindBoard 看板数据查询
	QueryKindMailbox      = "mailbox"       // QueryKindMailbox 邮箱/消息队列查询
	QueryKindMetrics      = "metrics"       // QueryKindMetrics 通用指标查询
	QueryKindWatchdog     = "watchdog"      // QueryKindWatchdog 看门狗状态查询
	QueryKindTokenMetrics = "token-metrics" // QueryKindTokenMetrics Token 消耗指标查询
	QueryKindLogs         = "logs"          // QueryKindLogs 日志查询
	QueryKindSessionCount = "session-count" // QueryKindSessionCount 会话数量查询
	QueryKindLLMStats     = "llm-stats"     // QueryKindLLMStats LLM 调用统计查询
	// QueryKindEfficiency 会话效率一等指标（TODO 第9项⑥/第10项③）：五项指标 + 支路成本表。
	QueryKindEfficiency = "efficiency"
	// QueryKindAgentEvents 子 Agent 审计下钻：Args{"agent": 实例ID, "limit", "offset"}，
	// 返回该实例 agent_events 逐轮事件（回放数据源）。
	QueryKindAgentEvents = "agent-events"
	// QueryKindAgentMessages 编排页 Agent 对话视图：Args{"agent","before_seq","after_seq","limit"}，
	// 返回完整消息历史（Redis 热层 + PG 合并分页）+ mailbox 留痕。
	QueryKindAgentMessages = "agent-messages"
	// QueryKindMailboxTrace 会话级 mailbox 留痕（全部 Agent 的收发，双方重复行已去重）：
	// Args{"limit"}。主对话栏展示"上级 ↔ 下级"邮件往来（父侧视角此前看不到任何邮件）。
	QueryKindMailboxTrace = "mailbox-trace"
	// QueryKindWorktrees 会话 worktree 副本清单（TODO 第9⑤/#10⑤）：
	// 返回 ListWorktrees 快照（路径/分支/base/patch 路径与 stat/合并状态）。
	QueryKindWorktrees = "worktrees"
	// QueryKindWorktreeDiff 指定 worktree 的全量 diff（review 数据源）：
	// Args{"agent": 实例ID}，返回 patch 全文（未收尾时为副本实时 diff）。
	QueryKindWorktreeDiff = "worktree-diff"
)

// ControlCommand 表示向会话发送的操作型控制命令。
// Op 指定操作类型，Args 承载该操作所需的参数。
type ControlCommand struct {
	Op   string         // Op 控制操作类型，通常取 ControlOp 系列常量
	Args map[string]any // Args 控制命令的参数，按具体 Op 解析
}

// ControlOp 系列常量定义了会话支持的控制操作。
// 这些常量统一用于 ControlCommand.Op，用于向运行中的会话下发指令。
const (
	ControlOpMessage   = "message"   // ControlOpMessage 向会话发送普通消息
	ControlOpClarify   = "clarify"   // ControlOpClarify 要求会话进行澄清确认
	ControlOpInterrupt = "interrupt" // ControlOpInterrupt 中断会话当前动作
	ControlOpEnqueue   = "enqueue"   // ControlOpEnqueue 将任务/消息加入队列
	ControlOpCancel    = "cancel"    // ControlOpCancel 取消会话或当前任务
	ControlOpStop      = "stop"      // ControlOpStop 软停止（TODO #37）：停止当前会话全部子任务，可续跑
	ControlOpTopic     = "topic"     // ControlOpTopic 切换/指定会话主题
	// ControlOpTrustMode 切换会话信任模式（TODO 第10⑥）：Args{"mode": "suggest|auto-edit|full-auto"}，
	// atomic 即时生效（正在阻塞的 ReAct 循环下一次工具派发按新模式裁决）。
	ControlOpTrustMode = "trust-mode"
	// ControlOpWorktree worktree 合并门操作（TODO 第9⑤/#10⑤）：
	// Args{"action": "merge|reject", "agent": 实例ID, "comments": 驳回意见（reject 可选）}。
	ControlOpWorktree = "worktree"
	// ControlOpWorkDir 修改会话工作目录（每会话目录，编排页/会话页"本会话目录"入口）：
	// Args{"work_dir": 绝对路径，空串=回落进程默认}。落库即时保存，下一回合生效
	//（正在执行的工具调用已按旧目录解析）。
	ControlOpWorkDir = "work-dir"
	// ControlOpGear 切换会话执行档位（TODO #14 三档全手动）：
	// Args{"gear": "fast|daily|cluster"}，atomic 即时生效——正在运行的 ReAct 循环
	// 下一轮按新档选角色（在飞子 Agent 不强杀，同 trustMode 语义）。
	// 手动切换允许任意向；升档（escalate）只升不降由发起侧约束。
	ControlOpGear = "gear"
	// ControlOpThinking 切换会话级思考强度（2026-09-16）：
	// Args{"thinking": "off|low|medium|high|空串=跟随角色默认"}，atomic 即时生效——
	// providerForRole 每次 LLM 调用实时读取，下一次调用即用新档（热，免重启）。
	ControlOpThinking = "thinking"
	// ControlOpModel 切换会话级模型覆盖（2026-10-19）：
	// Args{"model_id": models.json 条目 ID，空串=恢复跟随全局角色绑定}，atomic 即时生效——
	// providerForRole 每次 LLM 调用实时读取，下一次调用即用新模型（热，免重启）。
	// 只覆盖本会话顶层 Agent（与会话级思考强度同口径）。
	ControlOpModel = "model"
	// ControlOpPinnedPlugins 切换会话级指定插件（KIMI 式插件选择）：
	// Args{"plugins": []string}，空数组=清空（合法）。atomic 即时生效——新插件工具
	// 预挂进会话顶层 scope、取消勾选的工具卸载，下一轮起跑按新集合构建提示块。
	ControlOpPinnedPlugins = "pinned-plugins"
	// ControlOpPinnedSkills 切换会话级指定技能（技能选择器）：
	// Args{"skills": []string}，空数组=清空（合法）。atomic 即时生效——下一轮起跑按
	// 新集合重建技能提示块（全文直载）；新增的 learned 技能提升使用权重。
	ControlOpPinnedSkills = "pinned-skills"
	// ControlOpAcceptResult 用户显式接受本次逻辑任务结果（Harness 根治 WP6，2026-11-18）：
	// verified/delivered-unverified → accepted。这是唯一的"用户已接受"事实来源——
	// Evolver 只在 accepted 后允许正面学习（I-LEARN-1：未验证/被纠正的任务不得产生
	// 正面技能或长期记忆晋升）。Args 空；未启用逻辑任务（mode=off）时返回错误。
	ControlOpAcceptResult = "accept-result"
)

// Filter 表示列出会话时使用的筛选条件。
// Status 按状态过滤，Limit 限制返回数量。
type Filter struct {
	Status string // Status 期望筛选的会话状态
	Limit  int    // Limit 最大返回条数，0 通常表示使用默认值
}

// ActiveBlock 表示运行中会话块的轻量视图。
// ID 为块标识，Domain 为所属领域，Goal 为块目标。
type ActiveBlock struct {
	ID     string // ID 会话块唯一标识
	Domain string // Domain 会话块所属领域/模块
	Goal   string // Goal 会话块当前目标
}

// ClarifyOption 是澄清请求的一个结构化选项（TODO #53）。
// 用户可点选选项答复（单选/多选），也可忽略选项自由文本答复。
// ClarifyOtherOptionID 是「其他」选项的固定 ID（TODO #53 补）：非 yes/no 确认的
// choice 类提问由会话层自动追加该选项；用户点选后前端引导自由文本输入答案
// （选项不精确或方向错误时的逃生通道），点选本身不产生提交。
// 取值与 pkg/types.ClarifyOtherOptionID 保持一致（agent 包不依赖 types 包，故重复定义）。
const ClarifyOtherOptionID = "other"

type ClarifyOption struct {
	ID          string // ID 选项唯一标识（确认场景固定 confirm/reject）
	Label       string // Label 选项展示文本
	Description string // Description 选项补充说明（可选）
}

// ClarifyQuestionItem 是批量澄清模式（任务 140）中的单个问题及其答复回填。
// 批量提问一次挂出全部题目，用户前后翻页改选后统一提交；每题独立记录
// 命中选项与答复时间，顶层 ClarifyRequest 的 Answer/AnswerOptionIDs 镜像第一题
// （旧客户端只读顶层字段仍能拿到 Q1 的答复）。
type ClarifyQuestionItem struct {
	Question        string          // Question 本题问题文本（短句，长上下文放 ClarifyRequest.Detail）
	Kind            string          // Kind choice=选项选择 / text=纯自由文本
	MultiSelect     bool            // MultiSelect 是否允许多选（仅 choice 有意义）
	Options         []ClarifyOption // Options 本题结构化选项；空表示自由文本答复
	Answer          string          // Answer 用户对本题的答复（回填，解析后文本）
	AnswerOptionIDs []string        // AnswerOptionIDs 答复命中的选项 ID（多选按序）
	AnsweredAt      *time.Time      // AnsweredAt 本题答复时间
}

// ClarifyArtifact 是澄清请求随附的产物（演示评审卡内嵌演示视频/HTML 回放页等）。
// 字段与 types.ClarifyArtifact 对应（agent 包不依赖 types 包，镜像定义）。
type ClarifyArtifact struct {
	Kind    string // Kind 产物类型（video / html 等）
	Path    string // Path 产物路径（相对工作目录）
	Title   string // Title 产物标题
	Caption string // Caption 产物说明
	MIME    string // MIME 产物媒体类型
}

// ClarifyRequest 是澄清请求的 DTO，字段与 types.ClarifyRequest 对应。
// 使用普通 DTO 字段，避免 agent 包依赖内部 types 包。
type ClarifyRequest struct {
	ID         string     // ID 澄清请求唯一标识
	Question   string     // Question 需要向用户澄清的问题文本（批量模式镜像第一题）
	Context    string     // Context 触发澄清的上下文信息
	AgentID    string     // AgentID 发起澄清的 Agent 标识
	CreatedAt  time.Time  // CreatedAt 澄清请求创建时间
	Answer     string     // Answer 用户给出的答案内容（批量模式镜像第一题）
	AnsweredAt *time.Time // AnsweredAt 用户回答时间，未回答时为 nil
	// Kind 澄清类型（TODO #53）：confirm=破坏性操作确认 / choice=选项选择 /
	// text=纯自由文本。缺省空串视为 text（向后兼容）。
	Kind string
	// MultiSelect 是否允许多选（仅 choice 有意义；confirm 恒单选）。
	MultiSelect bool
	// Options 结构化选项列表；空表示无选项（自由文本答复）。
	Options []ClarifyOption
	// AnswerOptionIDs 答复时命中的选项 ID（多选按序）；自由文本答复为空。
	AnswerOptionIDs []string
	// Detail 附加长上下文（如 submit_plan 计划全文、进度盘点，任务 140）：
	// 先于问题完整展示（事件流 clarify_detail 事件 + 面板 detail 块），
	// question 只承载短问题句。
	Detail string
	// Questions 批量模式（任务 140）的全部题目；len>1 表示批量（同屏分页、
	// 统一提交）。单题路径为 nil，Question/Options 等顶层字段即唯一题目。
	Questions []ClarifyQuestionItem
	// Artifacts 随问题附带的产物（如演示评审卡内嵌演示视频），空表示无产物。
	Artifacts []ClarifyArtifact
	// Deadline 提问答复截止（ask_user 的 timeout_sec 生成，仅提问侧带截止时非 nil）。
	// 前端据此显示倒计时；到点工具侧兜底"用户未答复，自行决策"，会话恢复运行。
	Deadline *time.Time
}

// Session 是会话对象的 DTO，按字段逐一对齐 server.Session。
// 使用纯 DTO 类型，使 agent 包与 internal/server 和 backend/pkg/types 解耦。
type Session struct {
	ID        string    // ID 会话唯一标识
	Goal      string    // Goal 会话目标/任务描述
	Status    string    // Status 会话当前状态，例如 running / paused / finished
	Result    string    // Result 会话最终结果或输出摘要
	State     string    // State 会话内部状态机状态
	StartedAt time.Time // StartedAt 会话开始时间
	EndedAt   time.Time // EndedAt 会话结束时间，未结束为零值
	Events    []Event   // Events 会话生命周期中产生的事件列表
	Messages  []Message // Messages 会话中的聊天消息列表
	TempDir   string    // TempDir 会话使用的临时目录路径
	// WorkDir 每会话工作目录（绝对路径，空=进程默认）。json 名 `work_dir` 由
	// Task 10 的 server DTO 接线决定，此处先行声明。
	WorkDir        string          `json:"work_dir,omitempty"`
	StreamingText  string          // StreamingText 当前正在流式生成的助手文本（仅运行中有值）
	ThinkingText   string          // ThinkingText 当前思考阶段的过程文本（瞬时，仅运行中有值）
	ActiveBlocks   []ActiveBlock   // ActiveBlocks 当前正在运行的会话块视图
	PendingClarify *ClarifyRequest // PendingClarify 待处理的澄清请求，无则为 nil
	// DestroyAt 软停止销毁倒计时截止时间（TODO #37）：Stop 后非 nil，续跑/到期后清空；
	// 供 TUI 显示"MM:SS 后销毁"。未软停止的会话为 nil。
	DestroyAt *time.Time
	// ActiveTopicID 当前活跃话题 ID。切换话题时旧 Agent 树终结 + 新树起,
	// 旧话题摘要写入 sharedKV `topic:{id}:summary` 供新话题 MetaAgent 召回。
	// 空表示尚未切换过话题(单话题会话)。
	ActiveTopicID string
	// TrustMode 会话当前信任模式（TODO 第10⑥）：suggest|auto-edit|full-auto；
	// 空串 = 未设置（Registry 回退现网生产边界 + 危险命令语义）。
	TrustMode string
	// Gear 会话执行档位（TODO #14 三档全手动）：fast|daily|cluster；
	// 空串 = 未设置（按集群档现行为兜底）。
	Gear string
	// Thinking 会话级思考强度（2026-09-16）：off|low|medium|high；
	// 空串 = 跟随角色默认。
	Thinking string
	// Model 会话级模型覆盖（2026-10-19，models.json 条目 ID）；
	// 空串 = 跟随全局角色绑定（该角色 role_bindings 解析结果）。
	Model string
	// PinnedPlugins 会话级指定插件 ID 列表（KIMI 式插件选择）：空 = 未指定
	// （模型自行判断）。前端插件选择器据此回显。
	PinnedPlugins []string
	// PinnedSkills 会话级指定技能名称列表（技能选择器）：空 = 未指定。
	// 前端技能选择器据此回显。
	PinnedSkills []string
	// WidgetData 界面部件瞬时数据通道的最新值（widget_id -> payload，仅内存态，
	// 不持久化）；快照线型 json 名 widget_data 由 server 层接线决定，此处先行声明。
	WidgetData map[string]string
	// Title 会话短标题（2026-11-26，轻量模型异步生成）；空串 = 未生成（前端回落 Goal）。
	Title string
	// Kind 会话用途标记（2026-12-04，batch B1）：superagent_home = 总管入口；空 = 普通会话。
	Kind string
	// GroupID 会话所属群（群=项目边界）；空 = 不挂群。
	GroupID string
	// BotID 私聊会话所属 Bot（batch E）；空 = 不是私聊。
	BotID string
}

// Event 是会话事件的 DTO，按字段逐一对齐 server.SessionEvent。
// 记录一次发生在会话中的事件，包括 Agent 动作、工具调用、LLM 交互等信息。
type Event struct {
	Type            string    // Type 事件类型，例如 tool / llm / agent 等
	Agent           string    // Agent 产生该事件的 Agent 名称/标识
	Message         string    // Message 事件描述或输出消息
	Kind            string    // Kind 事件子类型/分类
	Tool            string    // Tool 调用的工具名称
	ToolPath        string    // ToolPath 工具调用路径或标识
	ToolOutput      string    // ToolOutput 工具返回的输出内容
	ToolError       string    // ToolError 工具调用产生的错误信息
	Success         bool      // Success 该事件代表的操作是否成功
	Timestamp       time.Time // Timestamp 事件发生时间
	Prompt          string    // Prompt 发送给 LLM 的提示词内容
	InputTokens     int       // InputTokens LLM 输入 Token 数
	OutputTokens    int       // OutputTokens LLM 输出 Token 数
	CacheHitTokens  int       // CacheHitTokens 缓存命中 token 数（TODO #40 可观测）
	CacheMissTokens int       // CacheMissTokens 缓存未命中 token 数（TODO #40 可观测）
	DetailJSON      string    // DetailJSON 事件的原始 JSON 详情，便于审计与调试
}

// AgentInstance 表示一个已实例化 Agent 的运行时轻量视图。
// 汇总了 Agent 的名称、角色、状态、所属领域及层级关系等关键信息。
type AgentInstance struct {
	Name      string         // Name Agent 实例名称
	Role      string         // Role Agent 担任的角色名称
	ModuleID  string         // ModuleID Agent 所属模块标识
	ParentID  string         // ParentID 父实例标识（空表示顶层）
	Status    string         // Status Agent 当前运行状态
	Domain    string         // Domain Agent 所属领域
	Goal      string         // Goal Agent 当前任务目标（可选）
	RoleType  enums.RoleType // RoleType 角色类型，使用 pkg/enums 中的枚举
	Children  []string       // Children 子 Agent 实例标识列表
	CreatedAt time.Time      // CreatedAt Agent 实例创建时间
	RoleDefID string         // RoleDefID 角色定义唯一标识
	// ActivityKind 最近活动种类（TODO 第10项②展示面：llm_start/llm_end/tool:<名>/
	// tool_end/stream/user_wait/descendant）；空串表示无活动监控条目。
	ActivityKind string
	// LastActivityAgo 最近活动距今时长（"5m12s" 格式，展示用）；空串同上。
	LastActivityAgo string
	// Hot 实例是否热驻存活（Domain 热驻：池内槽存在且未销毁）。meta 根节点恒 true；
	// 冷驻（TTL 到期销毁、树节点保 Idle 待冷恢复）与终态节点为 false（终态恒 false——
	// resume 重建的续建槽不改变节点已结束的事实）；热驻未开启（无 provider）时子节点恒 false。
	Hot bool

	TaskID                  string
	AttemptID               string
	RunID                   string
	SlotEpoch               int64
	ContinuationSeq         int
	PauseCause              string
	CheckpointID            string
	ContinuationSourceRunID string
	ContinuationDecision    string
	ContinuationReason      string
	DecisionBy              string
}
