// Package agent 维护 ReAct 会话的内存存储、持久化与恢复逻辑，
// 是 ReactService 的后台会话仓库实现。
package agent

// 标准库导入：上下文控制、格式化、日志、文件系统、路径处理、排序、字符串解析、并发与同步、原子操作、时间
import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	// 内部包：模型工厂、事件类型、持久化存储、枚举、文本工具
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/logger"
	"github.com/blockmemory/agent/backend/internal/mailbox"
	"github.com/blockmemory/agent/backend/internal/model"
	"github.com/blockmemory/agent/backend/internal/project"
	"github.com/blockmemory/agent/backend/internal/server/eventkind"
	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/textutil"
)

// reactInternalSession 是 ReactService 在内存中维护的会话运行时对象。
// 为了复用事件与持久化逻辑，它有意与 internalSession 保持相似结构。
type reactInternalSession struct {
	// ID 是会话唯一标识，格式为 "session-{自增序号}"。
	ID string
	// Goal 记录用户最初给出的任务目标。
	Goal string
	// Status 表示会话当前状态（运行中/已完成等）。
	Status enums.SessionStatus
	// Result 是任务结束后生成的总结结果。
	Result string
	// StartedAt 记录会话创建时间。
	StartedAt time.Time
	// EndedAt 指向会话结束时间；未完成时为 nil。
	EndedAt *time.Time
	// Events 按时间顺序保存会话生命周期内的内部事件。
	Events []internalEvent
	// eventSeqNext 是事件 seq 分配计数器（TODO #20① append-only 幂等键）：addEventDebug
	// 在 st.mu 锁内递增并盖进事件；恢复会话从已加载事件的 MAX(seq) 续号。**永不清零**——
	// 内存事件窗（trimDebugEvents/清空 Events）只影响视图，seq 回退会让 ON CONFLICT
	// (session_id,seq) 把新事件当重复静默丢弃。
	eventSeqNext int64
	// eventSeqPersisted 是已确认写入 session_events 的最大 seq（增量落库水位）。
	// 每轮只追加 seq > 水位的行：tool_result 后即时落一次，崩溃时最多丢"当前工具调用"
	// 这一小段，而不是整轮轨迹（2026-12-19）。访问走 store.mu。
	eventSeqPersisted int64
	// Messages 保存用于前端/LLM 对话上下文的聊天消息。
	Messages []Message
	// writeArtifacts 是会话内 WriteFile 工具调用捕获的脚本产物（路径+原文节选，
	// 技能进化输入）：技能沉淀要带"真实使用过的脚本代码"，靠事件摘要的截断行
	// 无法还原全文，须在工具调用点原文捕获。容量见 captureWriteArtifact 上限。
	writeArtifacts []writeArtifact
	// firstTurnImages 是首条消息（创建会话时）携带的用户图片（Alt+V 粘贴）：
	// 纯内存，runSession 注入 runCtx 后一次性消费置 nil；重启丢失，
	// 历史只剩 [image:N] 占位文本。
	firstTurnImages []tool.ResultImage
	// firstTurnAttachments 是首条消息（创建会话时）携带的文件附件（Web 粘贴/上传）：
	// 结构化列表仅用于 runSession 首条 user_message 事件的 detail_json（前端文件卡片），
	// 读取后一次性消费置 nil。引用文本已由 server 层拼进 Goal（持久载体），重启不丢。
	firstTurnAttachments []WireAttachment
	// TempDir 是会话专用的临时工作目录路径。
	TempDir string
	// workDir 是每会话工作目录（绝对路径，空=进程默认 st.workDir）：S2 每会话工作目录，
	// runSession/resumeSession 经 tool.WithWorkDir 注入 runCtx，工具执行按会话解析。
	// atomic.Value 保证跨 goroutine 读写安全：ReAct 循环/引擎在每回合开始时读取，
	// 用户可随时经 HTTP 改（下一回合生效），普通 string 字段会构成数据竞争
	//（同 trustMode 的处理方式）。空串表示回落进程默认目录。
	workDir atomic.Value
	// History 保存 React 对话历史，用于后续推理与恢复。
	History []ReactMessage
	// decisions 是会话决策账本（2026-10-22 上下文事故修复）：用户指令/路线/参考基准/
	// 否决/已批准计划的独立副本。它不进对话历史、不参与压缩，由 decisionBlock 每轮以
	// system 块注入——解决"压缩摘要被滑窗裁掉 / ask_user 答复只存在于 tool 结果"导致
	// 正确指令权重最低的问题。权威副本在 PG session_decisions，内存仅作会话内缓存。
	// 用指针承载：会话结构会被浅拷贝（snapshotSession），内嵌 mutex 会触发 copylocks。
	decisions *sessionDecisionCache
	// StreamingText 保存当前正在流式生成的助手文本（累积值，运行中才有意义），
	// 供 TUI/Web 实时渲染"正在输出"的内容；会话结束时清空。
	StreamingText string
	// ThinkingText 保存当前 LLM 调用思考阶段的过程文本（累积值，瞬时不持久化），
	// 答复文本开始输出或会话结束时清空。
	ThinkingText string
	// lastThinkEventText 是已落事件流的最后一条 think 文本：finalizeThinking 去重依据。
	// 思考流与答复流交错时每个 LLMDelta 都会触发 finalize，累积式思考文本每轮可触发
	// 数十次完全相同的事件（实证：一条"等待回传"叙事在日志重复 40+ 行），
	// 相同文本只落一次。
	lastThinkEventText string
	// lastInterimText 是已落事件流的最后一条 assistant_text 文本，两个用途：
	// 1) persistInterimText 同轮去重——并行工具调用连发多条 ToolCall 而流式文本未变，
	//    同一段正文只落一次；新一段流式正文直推 StreamingText 时本字段复位（LLMDelta
	//    分支），跨轮逐字重复的口播（轮询等待循环）每轮都落，不复位则第二轮起口播
	//    不落事件、前端 live 行被工具事件清掉后无接力，"闪一下就消失"（2026-10-12 实证）。
	// 2) ThinkDelta 判定 StreamingText 是否为已落盘残留，据以清理防"复活"。
	lastInterimText string
	// pendingTopText 是集群档顶层 Meta 当前轮的正文缓冲：该档中间轮口播不进用户流
	//（LiveEventLLMDelta 只写这里不推 StreamingText），轮末由工具调用边界丢弃、
	// ask_user 或 run 完成时冲刷进 StreamingText（2026-09-18 编排内心独白泄露修复）。
	pendingTopText string
	// nonInteractive 无人值守会话（DAG 定时派发）：ask_user/批量提问不挂起等用户，
	// hook 直接返回"自行决策"答复。纯内存标记，重启恢复的会话不保留。
	nonInteractive bool
	// ctx 是会话的运行上下文，用于控制生命周期与取消。
	ctx context.Context
	// cancelFn 用于取消 ctx，通常在会话结束或关闭时调用。
	cancelFn context.CancelFunc
	// stopCtx 是会话级中断传播基底（TODO 第10④）：独立于 ctx 从 Background 建，
	// 仅 Stop（软停）/cancel（硬取消）/destroyAfterSoftStop/shutdown 取消；
	// pauseSession（token/轮数触顶）与父正常结束不触碰——暂停可恢复、热驻 Idle 保留复用。
	// 经 tool.WithStopContext 注入 runCtx，dispatchOne/ResumePaused/runDomainTask 派生
	// 子 Agent ctx 以它为基底（缺省回退 Background），stop 窗口期新派发与深层孙代即刻随会话终止。
	stopCtx context.Context
	// stopCancel 取消 stopCtx；与 stopCtx 同建同重建（restartSessionContext）。
	stopCancel context.CancelFunc
	// runStartedAt 是本次 run 的开始时刻（restartSessionContext 每次重建刷新）：
	// 供选档误判信号②（T18）判定"集群档刚开始就被停"。零值=旧路径未记录。
	runStartedAt time.Time
	// trustMode 是会话当前信任模式（TODO 第10⑥，suggest|auto-edit|full-auto）：
	// createSession 取 config 默认（st.defaultTrustMode），会话内可经 HTTP/TUI 随时切换。
	// atomic.Value 保证跨 goroutine 读取（ReAct 循环工具派发侧实时读取——切换下一工具调用生效）；
	// 未设置返回空串 → Registry 回退现网生产边界 + 危险命令语义（测试/旧路径兼容）。
	trustMode atomic.Value
	// gear 是会话当前执行档位（TODO #14 三档全手动，fast|daily|cluster）：
	// createSession 取 config 默认（st.defaultGear，默认 daily），会话内可经 HTTP 随时切换。
	// atomic.Value 保证跨 goroutine 读取（控制通道切换下一轮生效）；
	// 未设置返回空串 → 按集群档现行为兜底（与历史会话语义一致，旧 "auto" 读侧映射 daily）。
	gear atomic.Value
	// thinking 是会话级思考强度（2026-09-16，off|low|medium|high，空=跟随角色默认）：
	// createSession 随创建请求设置，会话内可经 HTTP 随时切换。
	// atomic.Value 保证跨 goroutine 读取（providerForRole 每次 LLM 调用实时读取，
	// 切换下一次调用即生效）；只覆盖本会话顶层 Agent，子 Agent 各按角色解析。
	thinking atomic.Value
	// model 是会话级模型覆盖（2026-10-19，models.json 条目 ID，空=跟随全局角色绑定）：
	// createSession 随创建请求设置，会话内可经 HTTP 随时切换；atomic.Value 保证跨
	// goroutine 读取（providerForRole 每次 LLM 调用实时读取，切换下一次调用即生效）；
	// 只覆盖本会话顶层 Agent（与会话级思考强度同口径），子 Agent 各按角色解析。
	model atomic.Value
	// pinnedPlugins 是会话级指定插件 ID 列表（KIMI 式插件选择）：用户显式勾选后其工具
	// 强制预挂到会话顶层 scope 并注入提示块要求优先使用；空=不指定（模型自行判断）。
	// atomic.Value 保证跨 goroutine 读写（HTTP 切换即时生效，runSession 起跑重挂读取）。
	pinnedPlugins atomic.Value
	// pinnedSkills 是会话级指定技能名称列表（技能选择器）：用户显式勾选后技能全文直接
	// 注入会话顶层系统提示（免 load_skill 按需取用）并要求优先使用；空=不指定。
	// atomic.Value 保证跨 goroutine 读写（HTTP 切换即时生效，runSession 起跑重建提示块）。
	pinnedSkills atomic.Value
	// projectGroupState 项目群自治模式状态（见 project_group.go）。
	projectGroupState atomic.Value
	// freshLoopState 纯净循环模式状态（freshLoopState 结构体，见 fresh_loop.go）。
	freshLoopState atomic.Value
	// title 是会话短标题（2026-11-26）：创建会话后由轻量模型异步生成（失败回落 goal
	// 首行截断），落 session_history.title；前端列表/头部优先展示，空串回落 goal。
	// atomic.Value 保证生成 goroutine 与 toReactAgentSession 快照读取无数据竞争。
	title atomic.Value
	// kind 会话用途标记（2026-12-04，SuperAgent 批次 B1）：目前只有超级入口
	// （SuperagentHome = "superagent_home"）。空 = 普通会话，旧行为不变。创建后不变。
	kind string
	// groupID 会话所属群（群=项目边界）：总管入口的工单工具经 tool.WithGroupID 拿到它，
	// 派工边界校验与结果回投都以它为准。空 = 不挂群（旧行为）。创建后不变。
	groupID string
	// botID 私聊会话所属 Bot（批次 E 预留）。空 = 不是私聊。
	botID string
	// logicalTask 是当前逻辑任务合同（Harness 根治 WP1）：存 *team.LogicalTaskContract。
	// 每轮 runSession/resumeSession/sendMessage 更新；directiveBlock 与工具上下文读它，
	// 让"当前任务是什么/允许改哪些资源/哪些不变量仍有效"不依赖会被压缩的对话历史。
	// atomic.Value 保证 HTTP 注入/主循环读取无数据竞争；nil=未绑定（legacy 会话）。
	logicalTask atomic.Value
	// activeTopicID 当前活跃话题 ID。切换话题时旧 Agent 树终结 + 新树起,
	// 旧话题摘要写入 sharedKV `topic:{sessionID}:{topicID}:summary`。空表示单话题(未切换过)。
	// 话题 ID 也在切换时用于emetries 标签(若需)。
	activeTopicID string
	// recalledTopicID 已注入旧话题摘要的话题 ID。与 activeTopicID 不等时,
	// 下次 MetaAgent 运行前 recallTopicSummaries 注入旧话题摘要并更新此字段,
	// 避免同一话题多次 resume 重复注入(省 token)。
	recalledTopicID string
	// approval 是待审批的破坏性操作确认通道：非 nil 表示有工具调用
	// 正在等用户确认，sendMessage/answerClarify 把答复写入通道；Agent goroutine 仍存活，
	// 收到答复后工具调用返回裁决继续 ReAct 循环。会话取消时由 ctx 取消解除阻塞。
	approval chan bool
	// askUser 是 ask_user 工具（TODO #24 人在回路）的答复通道：非 nil 表示有 Agent 提问
	// 正在等用户答复；sendMessage/answerClarify 把**原始答复文本**写入通道（不 parseApproval），
	// ask_user 工具结果带回 ReAct 循环。与 approval 互斥（同时只能有一个待答复项）。
	askUser chan string
	// askUserBatch 是 ask_user 批量模式（任务 140）的答复通道：全部题目同屏挂出、
	// 用户统一提交后写入逐题答复文本（下标与题目对齐）。与 approval/askUser 互斥
	//（槽不变式：三者至多一个非 nil）。
	askUserBatch chan []string
	// pendingClarify 是当前待用户答复的确认/澄清请求（含审批问题），随会话快照透出给前端。
	pendingClarify *ClarifyRequest
	// wakeInput 是「挂起等子」（awaiting_child）会话被子 Agent 完成回调唤醒时的本轮输入：
	// WakeOnChildDone 翻 Running 时写入，resumeSession 优先取作输入并即取即清（一次性）。
	// 访问走 store.mu；空串=非唤醒轮（按最后一条 user 消息续跑）。
	wakeInput string
	// stopTimer 是软停止销毁倒计时定时器（TODO #37）：Stop 后启动，到期硬销毁；
	// 续跑触发时取消。nil=无进行中的倒计时。
	stopTimer *time.Timer
	// destroyAt 是软停止销毁截止时间（倒计时期间非 nil，供 TUI 显示剩余时间）。
	destroyAt *time.Time
	// softStopped 标记本会话已进入软停止窗口（2026-11-24 WP0 §9.1 幂等）：
	// Stop 首次置位；重复停止直接返回「正在停止」，不再重复发事件/武装计时器/唤醒。
	// 续跑（cancelSoftStopState）清零。访问走 store.mu。
	softStopped bool
	// runSeq 是会话的运行代际：每次 restartSessionContext（续跑/唤醒重建 ctx）自增。
	// 供 metaStopSeq 比对——停止请求只对发起时的那个 run 有效，防止陈旧标记误停
	// 后续新 run（访问走 store.mu）。
	runSeq int64
	// metaStopSeq 是「只停主 Agent」请求登记（= 发起时 session.runSeq；0=无请求）：
	// runSession/resumeSession 的 Canceled 分支据此落停放态而非 error。
	// restartSessionContext 清零（新 run 不受旧请求影响），访问走 store.mu。
	metaStopSeq int64
	// projectDocReady 是 createSession 启动的 EnsureProjectDoc 完成信号（TODO 第14项 T9）：
	// 首生成要跑 LLM 领域分区（秒级），异步化后 createSession 立即返回，
	// runSession 起跑时有界等待 ≤2s 让【项目概览】段赶上进入首轮系统提示词前缀缓存；
	// fast 档（doc_assistant）不等。nil（恢复会话/测试直建）= 不等待。
	projectDocReady chan struct{}
	// widgetData 是界面部件（Widget）的瞬时数据通道：widget_id -> 最新 payload。
	// 最新值覆盖、不落库不持久化（二维码刷新这类高频推送不值得进历史），
	// SSE 轮询快照发现变化即推 widget_data 帧，前端原地重绘卡片。
	// 访问走 store.mu（同 setStreamingText 的加锁模式）。
	widgetData map[string]widgetDataEntry
}

// widgetDataEntry 是单个部件的最新推送值；seq 单调递增，供变化检测（比对 payload
// 之外的廉价判定；SSE 帧与快照线型只携带 payload，seq 留在内存态）。
type widgetDataEntry struct {
	seq     int64  // 该部件第几次推送（从 1 起）
	payload string // 最新数据（JSON 字符串，上限 64KB，截断在 PushWidgetData 完成）
}

// maxReactInMemorySessions 限制 ReactService 同时保留在内存中的最大会话数，
// 防止内存无限增长；超出时将淘汰最早完成的会话。
const maxReactInMemorySessions = 20

// interruptedByRestartMsg 运行中会话因进程退出而中断时的统一提示。
// 优雅停机落库与崩溃后恢复两条路径共用同一文案，Web/TUI 发送消息即可续跑。
const interruptedByRestartMsg = "因服务重启中断，可发送消息继续"

// restoredSessionStatus 将 session_history.status 列映射为内存会话状态、结果文本与是否中断。
//   - "running"：进程死亡遗留的运行态 → error + 中断提示（优雅停机会先把 running 标为
//     error 再落库，库里还能读到 running 说明是硬崩溃/断电）；
//   - ""（009 迁移前的旧数据）或无法识别的值：无从判断终态，按 completed + summary 兜底；
//   - awaiting_clarify/paused_on_child/awaiting_child/completed/error：状态原样保留，结果取 summary。
//     恢复后 approval/askUser 通道为 nil，sendMessage 对 nil 通道自然回落普通续跑路径。
func restoredSessionStatus(stored, summary string) (status enums.SessionStatus, result string, interrupted bool) {
	switch enums.SessionStatus(stored) {
	case enums.SessionStatusRunning:
		return enums.SessionStatusError, interruptedByRestartMsg, true
	case enums.SessionStatusAwaitingClarify, enums.SessionStatusPausedOnChild,
		enums.SessionStatusAwaitingChild,
		enums.SessionStatusCompleted, enums.SessionStatusError:
		return enums.SessionStatus(stored), summary, false
	default:
		return enums.SessionStatusCompleted, summary, false
	}
}

// reactSessionStore 是 ReactService 的内存会话仓库，
// 持有会话映射、并发锁、自增序号以及持久化与指标依赖。
type reactSessionStore struct {
	// mu 保护 sessions 映射，保证并发安全。
	mu sync.RWMutex
	// sessions 是会话 ID 到 reactInternalSession 的内存映射。
	sessions map[string]*reactInternalSession
	// seq 用于生成进程内单调递增的会话序号，使用原子操作避免锁竞争。
	seq atomic.Int64
	// bootEpoch 进程启动 Unix 纳秒，注入 sessionID 前缀保证跨重启唯一。
	// 实证问题：旧实现 sessionID = "session-N"，N 由进程内 seq 自增；重启后回到 1。
	// block-memory 按 meta->>'session_id' 过滤召回旧 session 数据时，新 session-1 命中
	// 旧 session-1 写入的"重写全部 JS"记录，污染 HTML+CSS 任务上下文。
	// bootEpoch + bootRand 双保险：Windows 时钟精度低，连续两次创建 ReactService
	// 可能拿到相同纳秒，追加 4 字节随机确保全局唯一。
	bootEpoch int64
	bootRand  string
	// pgStore 是 PostgreSQL 持久化存储，用于保存历史与事件。
	pgStore *store.PostgresStore
	// mailbox 用于崩溃恢复时把 mailbox_messages 的未读邮件重投进箱（Task：P0 持久化）。
	// 由 ReactService 构造时注入；nil（测试）时重载跳过。
	mailbox *mailbox.Mailbox
	// modelFactory 提供 LLM 模型实例，供推理时调用。
	modelFactory *model.ModelFactory
	// workDir 是当前工作目录，作为临时目录的根路径。
	workDir string
	// metrics 收集 LLM 调用指标（调用次数、延迟等）。
	metrics *metricsCollector
	// log 是结构化日志器，由 setLogger 注入；nil 时回退标准库 log，保持旧行为。
	log *logger.Logger
	// domainClassifier 是 LLM 领域分区器，供 EnsureProjectDoc 首生成 PROJECT.md 时按职责分区。
	// nil（测试）走启发式依赖图兜底。由 bootstrap 经 ReactService.SetDomainClassifier 注入。
	domainClassifier project.DomainClassifier
	// sharedMemoryReset 在新 session 启动时调用，清理有效工作目录 <dir>/.bma/shared 下
	// 旧 session 残留文件（spec/file_tree 不跨 session 复用），入参为会话有效工作目录。
	// 由 bootstrap 经 ReactService.SetSharedMemoryStore 桥接注入。
	sharedMemoryReset func(dir string)
	// defaultTrustMode 是新建会话的初始信任模式（TODO 第10⑥）：config agent.trust_mode
	// 经 ReactService.SetDefaultTrustMode 注入；空 = 未配置，会话 trustMode 不设置，
	// Registry 回退现网语义。
	defaultTrustMode string
	// defaultGear 是新建会话的初始执行档位（TODO #14）：config agent.default_gear
	// 经 ReactService.SetDefaultGear 注入；空 = 未配置，会话 gear 不设置（按集群档兜底）。
	defaultGear string
}

// newReactSessionStore 创建一个新的 reactSessionStore 实例。
// workDir 不在此自取：由 bootstrap 经 ReactService.SetWorkDir 注入权威值，
// 消除与 bootstrap.go 各自 os.Getwd 的双源漂移；未注入时为空，createSession 退回相对路径。
// mb: ReactService 持有的共享邮箱，供崩溃恢复重投未读邮件；测试传 nil 跳过重载。
func newReactSessionStore(mb *mailbox.Mailbox) *reactSessionStore {
	// 生成 4 字节随机 hex 作为实例唯一后缀，防止 Windows 低精度时钟导致 bootEpoch 相同。
	bootRand := genBootRand()
	return &reactSessionStore{
		sessions:  make(map[string]*reactInternalSession),
		metrics:   newMetricsCollector(),
		bootEpoch: time.Now().UnixNano(),
		bootRand:  bootRand,
		mailbox:   mb,
	}
}

// genBootRand 生成 8 字符 hex 随机串作为 sessionID 实例后缀。
// crypto/rand 失败时回退时间戳，保证测试可重复。
func genBootRand() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}

// setPostgresStore 注入 PostgreSQL 持久化存储。
// pg: 已初始化的 PostgresStore 指针，允许会话历史落库。
func (st *reactSessionStore) setPostgresStore(pg *store.PostgresStore) {
	// 直接赋值，运行时通常在服务启动阶段调用一次。
	st.pgStore = pg
}

// setModelFactory 注入模型工厂，用于后续创建 LLM 客户端。
// mf: 已初始化的 ModelFactory 指针。
func (st *reactSessionStore) setModelFactory(mf *model.ModelFactory) {
	// 保存依赖，供推理时按需获取模型实例。
	st.modelFactory = mf
}

// setLogger 注入结构化日志器，让错误类日志以 [ERRO] 级别输出。
// l: 已初始化的 Logger 指针；未注入时回退标准库 log（级别固定 INFO）。
func (st *reactSessionStore) setLogger(l *logger.Logger) {
	st.log = l
}

// setDomainClassifier 注入 LLM 领域分区器，供 EnsureProjectDoc 首生成按职责分区。
func (st *reactSessionStore) setDomainClassifier(cls project.DomainClassifier) {
	st.domainClassifier = cls
}

// setSharedMemoryReset 注入 session 启动时的 shared 清理闭包（清 <dir>/.bma/shared 旧 session 残留）。
func (st *reactSessionStore) setSharedMemoryReset(fn func(dir string)) {
	st.sharedMemoryReset = fn
}

// logger 返回注入的结构化日志器；未注入时返回 nil。
func (st *reactSessionStore) logger() *logger.Logger {
	return st.log
}

// logInfo 记录信息类日志；未注入 logger 时回退标准库 log。
func (st *reactSessionStore) logInfo(msg string) {
	if st.log != nil {
		st.log.Info(context.Background(), msg)
		return
	}
	log.Print(msg)
}

// logError 记录错误类日志；未注入 logger 时回退标准库 log。
// ctx 供日志器内部异步落库做超时/取消控制；无上下文可用处传 context.Background()。
func (st *reactSessionStore) logError(ctx context.Context, msg string, err error) {
	if st.log != nil {
		st.log.Error(ctx, msg, err)
		return
	}
	log.Printf("%s: %v", msg, err)
}

// findRunningDuplicateSession 返回 goal 完全一致（trim 后）且仍在 running 的既有
// 会话（取最新）。仅匹配 running：awaiting_clarify/paused 会话无法代收新文本，
// 放行新建。供 CreateSession 防重复提交幂等闸使用。
func (st *reactSessionStore) findRunningDuplicateSession(goal string) *reactInternalSession {
	target := strings.TrimSpace(goal)
	if target == "" {
		return nil
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	var newest *reactInternalSession
	for _, sess := range st.sessions {
		if sess.Status != enums.SessionStatusRunning || strings.TrimSpace(sess.Goal) != target {
			continue
		}
		if newest == nil || sess.StartedAt.After(newest.StartedAt) {
			newest = sess
		}
	}
	return newest
}

// createSession 创建一个运行中的 React 会话。
// goal: 用户输入的任务目标字符串。
// workDir: 每会话工作目录（绝对路径），空串回落 st.workDir（进程默认）。
// 返回: 已注册到内存中的新会话指针。
func (st *reactSessionStore) createSession(goal, workDir string) *reactInternalSession {
	// sessionID = "session-<bootEpoch>-<bootRand>-<seq>"：bootEpoch+bootRand 跨重启唯一；
	// seq 进程内单调递增。旧实现 "session-N" 重启后回 1，block-memory 按 session_id
	// 召回旧 session 数据污染新 session。
	sessionID := fmt.Sprintf("session-%d-%s-%d", st.bootEpoch, st.bootRand, st.seq.Add(1))

	// eff 是会话有效工作目录：每会话 workDir 优先，空则回落进程默认 st.workDir。
	eff := workDir
	if eff == "" {
		eff = st.workDir
	}

	// session 初始化基础字段：设置 ID、目标、运行状态、开始时间、
	// 空事件列表以及基于有效工作目录构建的临时目录。
	session := &reactInternalSession{
		ID:        sessionID,
		Goal:      goal,
		Status:    enums.SessionStatusRunning,
		runSeq:    1, // 运行代际从 1 起（restartSessionContext 自增，见字段注释）
		StartedAt: time.Now(),
		Events:    make([]internalEvent, 0),
		TempDir:   filepath.Join(eff, ".bma", "tmp", sessionID),
		// Messages 初始化系统提示与用户目标，为后续 LLM 对话提供上下文。
		Messages: []Message{
			{Role: string(enums.ChatRoleSystem), Content: "Goal: " + goal, Timestamp: time.Now()},
			{Role: string(enums.ChatRoleUser), Content: goal, Timestamp: time.Now()},
		},
		// 决策账本缓存（权威副本在 PG session_decisions，runSession 首次使用时懒加载）。
		decisions: newSessionDecisionCache(),
	}

	// runCtx 与 cancelFn 构成会话生命周期上下文，可外部取消。
	runCtx, cancelFn := context.WithCancel(context.Background())
	session.ctx = runCtx
	session.cancelFn = cancelFn
	// stopCtx 独立于 runCtx 建（TODO 第10④）：runCtx 取消≠中断传播（pause 触顶不传播），
	// 仅显式 stop/cancel/destroy 路径取消 stopCtx。
	stopCtx, stopCancel := context.WithCancel(context.Background())
	session.stopCtx = stopCtx
	session.stopCancel = stopCancel
	// 初始信任模式（TODO 第10⑥）：取 store 默认（config agent.trust_mode）；未配置不设置，
	// Registry 回退现网语义。
	if st.defaultTrustMode != "" {
		session.trustMode.Store(st.defaultTrustMode)
	}
	// 初始执行档位（TODO #14 会话三档控制）：取 store 默认（config agent.default_gear）；
	// 未配置不设置（runSession 按 auto 选档、空串按集群档兜底）。
	if st.defaultGear != "" {
		session.gear.Store(st.defaultGear)
	}
	// 每会话工作目录（atomic 存储，见字段注释）：空串=回落进程默认。
	session.setWorkDir(workDir)

	// 加写锁后将新会话放入内存映射。
	st.mu.Lock()
	st.sessions[sessionID] = session
	st.mu.Unlock()

	// 新 session 启动时清理有效工作目录 .bma/shared 下旧 session 残留文件（spec/file_tree 不跨 session 复用）。
	// 失败静默：仅影响共享记忆初态，旧文件留存由 Layer 3 mtime 校验兜底，不阻断会话。
	if st.sharedMemoryReset != nil {
		st.sharedMemoryReset(eff)
	}

	// 首个 session 启动时确保有效工作目录下存在 .bma/PROJECT.md（缺失则按职责分区生成）。
	// TODO 第14项 T9 异步化（仅 LLM 分区路径）：cls 非 nil 时首生成要调 LLM 领域分区
	//（秒级），同步等会把"创建会话→首字"延迟整段加在用户头上——转 goroutine + done
	// channel，createSession 立即返回；runSession 起跑时有界等待 ≤2s（fast 档不等），
	// 失败仅日志不阻断会话。cls 为 nil（测试/启发式路径）保持同步：纯文件扫描毫秒级，
	// 异步只会引入"测试临时目录清理撞上在写 goroutine"的竞态（Windows unlinkat 报错）。
	if st.domainClassifier == nil {
		session.projectDocReady = nil
		if err := project.EnsureProjectDoc(context.Background(), eff, nil); err != nil {
			st.logError(context.Background(), "ensure project doc", err)
		}
	} else {
		done := make(chan struct{})
		session.projectDocReady = done
		go func() {
			defer close(done)
			// 传会话 ctx：软停/硬删/取消时生成中止——往已终结会话的工作目录
			// 写 PROJECT.md 无意义。
			if err := project.EnsureProjectDoc(session.ctx, eff, st.domainClassifier); err != nil {
				if session.ctx.Err() != nil {
					return
				}
				st.logError(context.Background(), "ensure project doc", err)
			}
		}()
	}

	// 概览过期自愈（2026-10-13）：PROJECT.md 引用的目录/文件被外部删除或改名
	//（不经工具层刷新器）后，概览会滞留旧路径并进入系统提示词。会话启动即检测
	//（引用扫描 stat 级、毫秒开销；文档缺失时引用为空自然跳过），过期则异步重生成——
	// 本次注入侧另有【概览过期提醒】标注兜底（react_agent.buildEnvBlock），后续构造
	//（本会话续跑轮/后续会话）拿到新概览。cls 为 nil（测试路径）不触发：异步写盘
	// 会与测试临时目录清理竞态（同上方 Ensure 注释）。
	if st.domainClassifier != nil && len(project.ProjectDocStaleRefs(eff)) > 0 {
		go func() {
			if err := project.RefreshProjectDoc(session.ctx, eff, st.domainClassifier); err != nil {
				if session.ctx.Err() != nil {
					return
				}
				st.logError(context.Background(), "refresh stale project doc", err)
			}
		}()
	}

	// 返回刚创建的会话指针，调用方可立即使用。
	return session
}

// waitProjectDoc 有界等待 PROJECT.md 就绪（TODO 第14项 T9）：cluster/daily 等 ≤2s——
// 项目概览段进入首轮系统提示词即冻结进前缀缓存，首轮就值得等；超时不再等（晚到的
// 生成结果由 projectRefresher/后续轮刷新，本会话前缀不受影响）。fast 档不等
// （buildSystemPrompt 对 PROJECT.md 缺失本就略段，秒回优先）。
// 信号为 nil（恢复会话/测试直建）直接返回。
func waitProjectDoc(session *reactInternalSession, timeout time.Duration) {
	if session.projectDocReady == nil {
		return
	}
	select {
	case <-session.projectDocReady:
	case <-time.After(timeout):
	}
}

// currentTrustMode 返回会话当前信任模式；未设置（测试/未配置）返回空串，
// Registry 据此回退现网生产边界 + 危险命令语义。
// 供 runCtx 注入的读取器闭包在每次工具派发时实时调用——中途切换下一工具调用生效。
func (s *reactInternalSession) currentTrustMode() string {
	if v := s.trustMode.Load(); v != nil {
		if m, ok := v.(string); ok {
			return m
		}
	}
	return ""
}

// setTrustMode 切换会话信任模式（atomic 存储无需额外加锁）。
func (s *reactInternalSession) setTrustMode(mode string) {
	s.trustMode.Store(mode)
}

// currentGear 返回会话当前执行档位（TODO #14）；未设置（测试/旧会话）返回空串，
// runSession 按集群档现行为兜底。
// runSession 起跑时读取固化；HTTP 切档经 setGear 原子生效，下一轮起跑按新档裁决。
func (s *reactInternalSession) currentGear() string {
	if v := s.gear.Load(); v != nil {
		if g, ok := v.(string); ok {
			return g
		}
	}
	return ""
}

// setGear 切换会话执行档位（atomic 存储无需额外加锁）。
// 在飞子 Agent 不强杀：正在运行的轮次按起跑时档位走完，下一轮按新档裁决（同 trustMode 语义）。
func (s *reactInternalSession) setGear(gear string) {
	s.gear.Store(gear)
}

// currentThinking 返回会话级思考强度（2026-09-16）；空串 = 跟随角色默认（零覆盖）。
// providerForRole 闭包每次 LLM 调用实时读取，运行中改档下一次调用即生效。
func (s *reactInternalSession) currentThinking() string {
	if v := s.thinking.Load(); v != nil {
		if t, ok := v.(string); ok {
			return t
		}
	}
	return ""
}

// setThinking 设置会话级思考强度（atomic 存储无需额外加锁）。
func (s *reactInternalSession) setThinking(thinking string) {
	s.thinking.Store(thinking)
}

// currentModel 返回会话级模型覆盖（2026-10-19）；空串 = 跟随全局角色绑定（零覆盖）。
// providerForRole 闭包每次 LLM 调用实时读取，运行中改模型下一次调用即生效。
func (s *reactInternalSession) currentModel() string {
	if v := s.model.Load(); v != nil {
		if m, ok := v.(string); ok {
			return m
		}
	}
	return ""
}

// setModel 设置会话级模型覆盖（atomic 存储无需额外加锁；空串=清除覆盖跟随全局）。
func (s *reactInternalSession) setModel(model string) {
	s.model.Store(model)
}

// currentTitle 返回会话短标题（2026-11-26，轻量模型异步生成）；空串 = 未生成
// （前端回落 goal 展示）。atomic.Value 保证生成 goroutine 与快照读取无数据竞争。
func (s *reactInternalSession) currentTitle() string {
	if v := s.title.Load(); v != nil {
		if t, ok := v.(string); ok {
			return t
		}
	}
	return ""
}

// setTitle 设置会话短标题（atomic 存储无需额外加锁）。
func (s *reactInternalSession) setTitle(title string) {
	s.title.Store(title)
}

// currentPinnedPlugins 返回会话级指定插件 ID 列表（KIMI 式插件选择）；
// 未设置返回 nil（= 不指定，模型自行判断）。
// runSession 起跑重挂与提示块构建读取；HTTP 切换经 setPinnedPlugins 原子生效。
func (s *reactInternalSession) currentPinnedPlugins() []string {
	if v := s.pinnedPlugins.Load(); v != nil {
		if ids, ok := v.([]string); ok {
			return ids
		}
	}
	return nil
}

// setPinnedPlugins 设置会话级指定插件（atomic 存储无需额外加锁；空切片=清空）。
func (s *reactInternalSession) setPinnedPlugins(ids []string) {
	if ids == nil {
		ids = []string{}
	}
	s.pinnedPlugins.Store(ids)
}

// currentPinnedSkills 返回会话级指定技能名称列表（技能选择器）；未设置返回 nil
// （= 不指定）。runSession/resumeSession 起跑时据此重建技能提示块；HTTP 切换经
// setPinnedSkills 原子生效。
func (s *reactInternalSession) currentPinnedSkills() []string {
	if v := s.pinnedSkills.Load(); v != nil {
		if names, ok := v.([]string); ok {
			return names
		}
	}
	return nil
}

// setPinnedSkills 设置会话级指定技能（atomic 存储无需额外加锁；空切片=清空）。
func (s *reactInternalSession) setPinnedSkills(names []string) {
	if names == nil {
		names = []string{}
	}
	s.pinnedSkills.Store(names)
}

// currentWorkDir 返回会话的每会话工作目录；未设置返回空串（= 回落进程默认目录）。
// 供每回合开始的 runCtx 注入与持久化读取——中途改目录在下一回合生效。
func (s *reactInternalSession) currentWorkDir() string {
	if v := s.workDir.Load(); v != nil {
		if d, ok := v.(string); ok {
			return d
		}
	}
	return ""
}

// setWorkDir 设置会话工作目录（atomic 存储无需额外加锁；空串=回落进程默认目录）。
func (s *reactInternalSession) setWorkDir(dir string) {
	s.workDir.Store(dir)
}

// getSession 根据会话 ID 获取会话指针。
// id: 会话标识字符串。
// 返回: 若存在返回指针，否则返回 nil。
func (st *reactSessionStore) getSession(id string) *reactInternalSession {
	// 加读锁，允许并发读取。
	st.mu.RLock()
	// 函数返回前释放读锁，避免死锁与资源泄漏。
	defer st.mu.RUnlock()
	// 从映射中取值；若不存在返回 nil。
	return st.sessions[id]
}

// snapshotSession 对给定会话做浅拷贝快照。
// session: 待快照的会话指针。
// 返回: 拷贝后的新指针；若入参为 nil 返回 nil。
func (st *reactSessionStore) snapshotSession(session *reactInternalSession) *reactInternalSession {
	// nil 检查：避免对空指针解引用。
	if session == nil {
		return nil
	}
	// 加读锁，防止快照过程中事件/消息被并发修改。
	st.mu.RLock()
	// 返回前释放读锁。
	defer st.mu.RUnlock()
	// cp 是结构体的浅拷贝；切片字段需要单独深拷贝。
	cp := *session
	// 若 Events 非空则复制切片内容，避免快照受后续追加影响。
	if session.Events != nil {
		cp.Events = make([]internalEvent, len(session.Events))
		copy(cp.Events, session.Events)
	}
	// 若 Messages 非空则复制切片内容。
	if session.Messages != nil {
		cp.Messages = make([]Message, len(session.Messages))
		copy(cp.Messages, session.Messages)
	}
	// 若 History 非空则复制切片内容。
	if session.History != nil {
		cp.History = make([]ReactMessage, len(session.History))
		copy(cp.History, session.History)
	}
	// widgetData 深拷贝：浅拷贝会共享 map，快照返回后并发写入构成数据竞争。
	if session.widgetData != nil {
		cp.widgetData = make(map[string]widgetDataEntry, len(session.widgetData))
		for k, v := range session.widgetData {
			cp.widgetData[k] = v
		}
	}
	// 返回拷贝后的指针，原始会话仍由仓库持有。
	return &cp
}

// snapshotSessionByID 根据 ID 对会话做快照。
// id: 会话标识字符串。
// 返回: 快照指针；不存在或失败返回 nil。
func (st *reactSessionStore) snapshotSessionByID(id string) *reactInternalSession {
	// 先加读锁检查 ID 是否存在。
	st.mu.RLock()
	session, ok := st.sessions[id]
	// 检查完即释放读锁，避免在 snapshotSession 中重复加锁造成死锁。
	st.mu.RUnlock()
	// 若不存在直接返回 nil。
	if !ok {
		return nil
	}
	// 调用 snapshotSession 执行拷贝，该函数内部会自行加锁。
	return st.snapshotSession(session)
}

// listSessions 返回内存中所有会话的切片，按开始时间降序排列。
// 返回: 会话指针切片，最近开始的排在最前。
func (st *reactSessionStore) listSessions() []*reactInternalSession {
	// 加读锁遍历映射。
	st.mu.RLock()
	// 返回前释放读锁。
	defer st.mu.RUnlock()
	// 预分配容量，避免多次扩容。
	result := make([]*reactInternalSession, 0, len(st.sessions))
	// 遍历所有会话并追加到结果切片。
	for _, s := range st.sessions {
		result = append(result, s)
	}
	// 按 StartedAt 降序排序，让最新会话在前。
	sort.Slice(result, func(i, j int) bool {
		return result[i].StartedAt.After(result[j].StartedAt)
	})
	// 返回排序后的切片。
	return result
}

// sessionCount 返回当前内存中的会话总数。
// 返回: 会话数量。
func (st *reactSessionStore) sessionCount() int {
	// 加读锁保证并发安全。
	st.mu.RLock()
	// 返回前释放读锁。
	defer st.mu.RUnlock()
	// 返回映射长度。
	return len(st.sessions)
}

// sessionIDs 返回当前内存中全部会话 ID（shutdown 遍历清理等场景用）。
func (st *reactSessionStore) sessionIDs() []string {
	st.mu.RLock()
	defer st.mu.RUnlock()
	ids := make([]string, 0, len(st.sessions))
	for id := range st.sessions {
		ids = append(ids, id)
	}
	return ids
}

// shutdown 优雅停机：先把 Running 会话标记为"因服务重启中断"（error + 统一提示），
// 再取消全部会话上下文，最后在锁外对被中断的会话落库（历史/事件 + 中断事件）。
// 标记先行：setSessionError 的"首次错误胜出"守卫（Status==Error 且 Result!="" 即跳过）
// 使随后 ctx 取消触发的 "context canceled" 错误不会覆盖中断提示。
// addEvent/persistHistory/persistEvents 自身要加锁，不得持写锁调用（RWMutex 不可重入）。
func (st *reactSessionStore) shutdown() {
	// 加写锁：取消上下文并就地标记中断状态。
	st.mu.Lock()
	now := time.Now()
	var interrupted []*reactInternalSession
	for _, s := range st.sessions {
		// 先取消运行上下文，通知依赖 ctx 的 goroutine 尽快退出；置空避免二次取消。
		if s.cancelFn != nil {
			s.cancelFn()
			s.cancelFn = nil
		}
		// 中断传播（TODO 第10④）：stopCtx 同步取消（同硬取消语义，进程退出全树终止）。
		if s.stopCancel != nil {
			s.stopCancel()
			s.stopCancel = nil
		}
		// Running 会话标记为中断：重启后列表显示"因服务重启中断"而非静止的 running。
		if s.Status == enums.SessionStatusRunning {
			s.Status = enums.SessionStatusError
			s.Result = interruptedByRestartMsg
			s.EndedAt = &now
			interrupted = append(interrupted, s)
		}
	}
	st.mu.Unlock()
	// 锁外落库：History 为上一轮完成时的快照，进行中轮次尽力而为（真实终态若在
	// 停机瞬间完成并落库，会覆盖中断标记，属更准确的结果）。
	for _, s := range interrupted {
		st.addEvent(s, eventkind.System, "System", interruptedByRestartMsg, "", "", "", "", "", false)
		st.persistHistory(s)
		st.persistEvents(s)
	}
}

// addEvent 是会话事件记录的便捷入口，内部转发到 addEventDebug 的简化版本。
// session: 目标会话；eventType/agentName/message/kind/tool/toolPath/toolOutput/toolError/success: 事件各字段。
func (st *reactSessionStore) addEvent(session *reactInternalSession, eventType, agentName, message, kind, tool, toolPath, toolOutput, toolError string, success bool) {
	// 直接调用完整版，prompt、token、detailJSON 使用零值。
	st.addEventDebug(session, eventType, agentName, message, kind, tool, toolPath, toolOutput, toolError, success, "", 0, 0, 0, 0, "")
}

// addEventDetail 与 addEvent 相同但携带 detailJSON（如 {"agent_id":"..."} 实例归属），
// 供 TUI 领域进度面板按 Agent 实例匹配事件。
func (st *reactSessionStore) addEventDetail(session *reactInternalSession, eventType, agentName, message, kind, tool, toolPath, toolOutput, toolError string, success bool, detailJSON string) {
	st.addEventDebug(session, eventType, agentName, message, kind, tool, toolPath, toolOutput, toolError, success, "", 0, 0, 0, 0, detailJSON)
}

// addEventDetailByID 按会话 ID 找**真实**会话指针后追加事件并增量落库。
//
// ForwardLiveEvent 给 handleLiveEvent 的是 snapshotSessionByID 的浅拷贝：直接往
// 拷贝上 addEvent 会写进一个马上被丢弃的对象（stillLive 也因指针不同判死），
// Worker 的事件既不进内存也不落库。凡"Worker 侧必须留痕"的事件走本入口。
func (st *reactSessionStore) addEventDetailByID(sessionID, eventType, agentName, message, kind, tool, toolPath, toolOutput, toolError string, success bool, detailJSON string) {
	if sessionID == "" {
		return
	}
	st.mu.RLock()
	session := st.sessions[sessionID]
	st.mu.RUnlock()
	if session == nil {
		return
	}
	st.addEventDetail(session, eventType, agentName, message, kind, tool, toolPath, toolOutput, toolError, success, detailJSON)
	st.persistEventsIncremental(session)
}

// setStreamingText 更新会话当前正在流式生成的累积文本；传空串表示流式结束。
func (st *reactSessionStore) setStreamingText(session *reactInternalSession, text string) {
	st.mu.Lock()
	session.StreamingText = text
	st.mu.Unlock()
}

// setWidgetData 写入/覆盖部件最新推送值（瞬时通道，不落库）。
// seq 按部件单调递增，与 setStreamingText 同款 store 层统一加锁。
func (st *reactSessionStore) setWidgetData(session *reactInternalSession, widgetID, payload string) {
	st.mu.Lock()
	if session.widgetData == nil {
		session.widgetData = make(map[string]widgetDataEntry)
	}
	e := session.widgetData[widgetID]
	e.seq++
	e.payload = payload
	session.widgetData[widgetID] = e
	st.mu.Unlock()
}

// setThinkingText 更新会话当前思考阶段的累积文本；传空串表示思考阶段结束。
func (st *reactSessionStore) setThinkingText(session *reactInternalSession, text string) {
	st.mu.Lock()
	session.ThinkingText = text
	st.mu.Unlock()
}

// addEventDebug 向会话追加一条带调试信息的事件，并同步打印日志。
// session: 目标会话；eventType/agentName/message/kind/tool/toolPath/toolOutput/toolError/success: 事件字段；
// prompt: 原始提示词；inputTokens/outputTokens: token 用量；cacheHit/cacheMiss: 缓存命中/未命中
// token（TODO #40 可观测）；detailJSON: 额外调试 JSON。
func (st *reactSessionStore) addEventDebug(session *reactInternalSession, eventType, agentName, message, kind, tool, toolPath, toolOutput, toolError string, success bool, prompt string, inputTokens, outputTokens, cacheHit, cacheMiss int, detailJSON string) {
	// 工具输出不在事件层截断（上限由工具执行层 ReadFileMaxChars/RunCommandMaxOutput 兜底），
	// Web 详情需展示全量，TUI 在展示侧自行压缩（helpers.truncateToolOutput）。
	// 组装内部事件结构体，填充所有字段。
	ev := internalEvent{
		Type:            eventType,
		Agent:           agentName,
		Message:         message,
		Kind:            kind,
		Tool:            tool,
		ToolPath:        toolPath,
		ToolOutput:      toolOutput,
		ToolError:       toolError,
		Success:         success,
		Timestamp:       time.Now(),
		Prompt:          prompt,
		InputTokens:     inputTokens,
		OutputTokens:    outputTokens,
		CacheHitTokens:  cacheHit,
		CacheMissTokens: cacheMiss,
		DetailJSON:      detailJSON,
	}
	// 加写锁后追加事件，保证并发安全。
	st.mu.Lock()
	// seq 在锁内分配（TODO #20①）：persistEvents 纯追加幂等键，内存窗裁剪/清空不清号。
	session.eventSeqNext++
	ev.Seq = session.eventSeqNext
	session.Events = append(session.Events, ev)
	// 若事件数超过 500，则裁剪到 200，避免内存无限增长。
	if len(session.Events) > 500 {
		session.Events = trimDebugEvents(session.Events, 200)
	}
	st.mu.Unlock()

	// 在标准日志中打印事件摘要，便于实时排查问题。
	st.logInfo(fmt.Sprintf("[%s] %s: %s", session.ID, agentName, message))
}

// cleanupSessionTempDir 清理指定会话的临时目录。
// sessionID: 会话标识，用于日志；tempDir: 待清理目录路径。
func (st *reactSessionStore) cleanupSessionTempDir(sessionID, tempDir string) {
	// 空路径无需处理，直接返回。
	if tempDir == "" {
		return
	}
	// 若目录已不存在，无需清理，直接返回。
	if _, err := os.Stat(tempDir); os.IsNotExist(err) {
		return
	}
	// 递归删除临时目录；出错时记录错误日志。
	if err := os.RemoveAll(tempDir); err != nil {
		st.logError(context.Background(), fmt.Sprintf("[%s] 清理临时目录失败", sessionID), err)
	} else {
		// 删除成功记录信息日志。
		st.logInfo(fmt.Sprintf("[%s] 已清理临时目录: %s", sessionID, tempDir))
	}
}

// evictCompletedSessions 淘汰最早完成的会话，使内存会话数不超过上限。
// 只有状态非运行中且已设置 EndedAt 的会话才会被淘汰。
func (st *reactSessionStore) evictCompletedSessions() {
	// 加写锁，因为可能删除映射中的会话。
	st.mu.Lock()
	// 返回前释放写锁。
	defer st.mu.Unlock()
	// 若当前数量未超过上限，无需淘汰，直接返回。
	if len(st.sessions) <= maxReactInMemorySessions {
		return
	}
	// kv 用于临时保存已完成会话的 ID 与结束时间。
	type kv struct {
		id    string    // id 会话唯一标识
		ended time.Time // ended 会话结束时间，用于排序决定淘汰顺序
	}
	// completed 收集所有可被驱逐的会话。
	var completed []kv
	for id, s := range st.sessions {
		// 跳过仍在运行或未设置结束时间的会话。
		if s.Status == enums.SessionStatusRunning || s.EndedAt == nil {
			continue
		}
		// 记录该会话的结束时间，用于后续排序。
		completed = append(completed, kv{id, *s.EndedAt})
	}
	// 按结束时间升序排序，最早的在前，优先被淘汰。
	sort.Slice(completed, func(i, j int) bool {
		return completed[i].ended.Before(completed[j].ended)
	})
	// excess 计算需要淘汰的数量。
	excess := len(st.sessions) - maxReactInMemorySessions
	// dropped 统计实际淘汰数量。
	dropped := 0
	// 从头开始删除已完成会话，直到满足上限或没有可淘汰对象。
	for i := 0; i < len(completed) && dropped < excess; i++ {
		delete(st.sessions, completed[i].id)
		dropped++
	}
	// 若有淘汰，打印日志说明保留数量。
	if dropped > 0 {
		st.logInfo(fmt.Sprintf("从内存淘汰了 %d 个已完成会话 (保留 %d)", dropped, len(st.sessions)))
	}
}

// snapshotSessionEvents 在读锁内拷贝会话事件切片。
// persistHistory/persistEvents 与并发的 addEvent（子 Agent 事件来自其他 goroutine）
// 及优雅停机落库（turn goroutine 收尾中）并存，必须经锁同步读取，避免数据竞争。
func (st *reactSessionStore) snapshotSessionEvents(session *reactInternalSession) []internalEvent {
	st.mu.RLock()
	events := make([]internalEvent, len(session.Events))
	copy(events, session.Events)
	st.mu.RUnlock()
	return events
}

// stillLive 报告会话是否仍在内存映射中且为同一指针实例。
// 落库守卫：DeleteSession 先从 map 摘除会话再清 PG 数据；若运行中的收尾 goroutine
// （finalizeSession → persistHistory/persistEvents）在删除之后才跑到落库，会把刚清掉的
// session_history/session_events 行重新 upsert 回去，会话"复活"。落库前校验 map 成员
// 身份即可拦截（正常路径落库时会话必然仍在 map——淘汰/删除都发生在终态落库之后）。
func (st *reactSessionStore) stillLive(session *reactInternalSession) bool {
	if session == nil {
		return false
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.sessions[session.ID] == session
}

// persistHistory 将对话历史持久化到 PostgreSQL。
// session: 待保存的会话。
func (st *reactSessionStore) persistHistory(session *reactInternalSession) {
	// 若未配置 pgStore，直接返回，避免空指针。
	if st.pgStore == nil {
		return
	}
	// 会话已被硬删除：跳过，防止删除后落库复活。
	if !st.stillLive(session) {
		return
	}
	// 锁内快照事件，避免与并发 addEvent / 停机落库竞争。
	events := st.snapshotSessionEvents(session)
	// toolResults 汇总所有工具执行事件的结果，用于历史记录。
	toolResults := make([]map[string]any, 0, len(events))
	// 遍历事件，仅保留工具执行类型的事件。
	for _, ev := range events {
		// 跳过非工具执行事件。
		if ev.Type != eventkind.ToolExec {
			continue
		}
		// 将工具名、路径、输出、错误、成功标志加入结果集，并对输出截断。
		// 文本字段统一过 sanitizeUTF8：Postgres jsonb 同样拒绝 NUL，
		// 工具输出夹带 0x00 会导致整条历史写入失败。
		toolResults = append(toolResults, map[string]any{
			"tool":   ev.Tool,
			"path":   sanitizeUTF8(ev.ToolPath),
			"output": sanitizeUTF8(textutil.TruncateRunes(ev.ToolOutput, 500, "...(truncated)")),
			"error":  sanitizeUTF8(ev.ToolError),
			"ok":     ev.Success,
		})
	}
	// rec 组装为数据库存储所需的历史记录结构。
	rec := &store.SessionHistoryRecord{
		SessionID:   session.ID,
		Goal:        sanitizeUTF8(session.Goal),
		Summary:     sanitizeUTF8(session.Result),
		ToolResults: toolResults,
		// MetaMemory 承载会话级元信息（TODO #14）：当前仅档位 gear，重启恢复按此回填。
		// 该列此前恒写空 map（占位未用），零迁移落位；无档位时保持空切片（旧行为不变）。
		MetaMemory: sessionMetaMemory(session),
		CreatedAt:  time.Now(),
		WorkDir:    session.currentWorkDir(),
		// 009: 记录落库时的会话状态。轮开始时为 running（崩溃后被恢复逻辑标记中断），
		// 轮结束时为 completed/error/paused 等终态。
		Status: string(session.Status),
		// 会话短标题（2026-11-26）：带上内存当前值；SaveHistory 对空 title 保留库内旧值，
		// 轻量模型异步生成晚于本轮落库时不会被清空。
		Title: session.currentTitle(),
		// 会话归属与用途（batch B1）：创建后不变，每轮落库带上，重启恢复靠它重建
		// 总管入口的群/私聊作用域。
		Kind:    session.kind,
		GroupID: session.groupID,
		BotID:   session.botID,
	}
	// 使用 3 秒超时上下文，避免数据库挂起导致无限等待。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	// 函数返回前取消上下文，释放资源。
	defer cancel()
	// 调用持久化接口；失败仅记录日志，不中断业务流程。
	if err := st.pgStore.SaveSessionHistory(ctx, rec); err != nil {
		st.logError(ctx, fmt.Sprintf("[%s] 持久化会话历史失败", session.ID), err)
	}
	// 同步持久化主对话完整消息历史（重启恢复上下文用，见 persistFullHistory）。
	st.persistFullHistory(session)
}

// sessionMetaMemory 组装会话持久化 meta（TODO #14 会话三档控制 + 2026-09-16 会话级
// 思考强度 + 会话级指定插件 + 2026-10-19 会话级模型覆盖 + 指定技能）：档位 gear +
// 思考强度 thinking + 指定插件 pinned_plugins + 模型覆盖 model + 指定技能 pinned_skills，
// 重启恢复分别经 gearFromMetaMemory / thinkingFromMetaMemory / pinnedPluginsFromMetaMemory /
// modelFromMetaMemory / pinnedSkillsFromMetaMemory 回填；字段以 map 键增量扩展，
// 旧记录缺键自然回落默认。全部为空返回空切片（与 MetaMemory 列历史写入形态一致）。
func sessionMetaMemory(session *reactInternalSession) []map[string]any {
	g := session.currentGear()
	t := session.currentThinking()
	m := session.currentModel()
	ids := session.currentPinnedPlugins()
	skillNames := session.currentPinnedSkills()
	fl := session.currentFreshLoop()
	pg := session.currentProjectGroup()
	if g == "" && t == "" && m == "" && len(ids) == 0 && len(skillNames) == 0 && !fl.Enabled && !fl.Finished && !pg.Enabled {
		return []map[string]any{}
	}
	mmap := map[string]any{}
	if g != "" {
		mmap["gear"] = g
	}
	if t != "" {
		mmap["thinking"] = t
	}
	if m != "" {
		mmap["model"] = m
	}
	if len(ids) > 0 {
		mmap["pinned_plugins"] = ids
	}
	if len(skillNames) > 0 {
		mmap["pinned_skills"] = skillNames
	}
	if fl.Enabled || fl.Finished {
		mmap["fresh_loop"] = map[string]any{"enabled": fl.Enabled, "finished": fl.Finished}
	}
	if pg.Enabled {
		mmap["project_group"] = map[string]any{"enabled": true, "group_id": pg.GroupID, "lead_bot_id": pg.LeadBotID}
	}
	return []map[string]any{mmap}
}

// gearFromMetaMemory 从持久化 meta 读取档位（TODO #14）：取首个合法枚举值
// （历史 "auto" 经 NormalizeGear 映射为 daily）；缺键/非法值/无 meta 回落 fallback
// （store 默认档）。
func gearFromMetaMemory(meta []map[string]any, fallback string) string {
	for _, m := range meta {
		if m == nil {
			continue
		}
		if g, ok := m["gear"].(string); ok {
			if ng := tool.NormalizeGear(g); tool.ValidGear(ng) {
				return ng
			}
		}
	}
	return fallback
}

// thinkingFromMetaMemory 从持久化 meta 读取会话级思考强度（2026-09-16）：取首个合法值；
// 缺键/非法值/无 meta 返回空串（跟随角色默认）。
func thinkingFromMetaMemory(meta []map[string]any) string {
	for _, m := range meta {
		if m == nil {
			continue
		}
		if t, ok := m["thinking"].(string); ok && tool.ValidThinking(t) {
			return t
		}
	}
	return ""
}

// modelFromMetaMemory 从持久化 meta 读取会话级模型覆盖（2026-10-19）：取首个非空字符串；
// 缺键/无 meta 返回空串（跟随全局角色绑定）。条目存在性不在此校验——恢复后由
// providerForRole 解析时经 ModelFactory 按条目 ID 查注册表，失效条目自然报错上浮。
func modelFromMetaMemory(meta []map[string]any) string {
	for _, m := range meta {
		if m == nil {
			continue
		}
		if v, ok := m["model"].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// pinnedPluginsFromMetaMemory 从持久化 meta 读取会话级指定插件 ID 列表（KIMI 式插件选择）：
// 取首个非空列表；元素逐个断言为字符串（脏数据跳过）。缺键/无 meta 返回 nil（= 不指定）。
// 插件可用性不在此校验——恢复后由 runSession 的 applyPinnedPlugins 经 resolver 重挂，
// 已停用/已卸载的插件自然挂不上（MountPreApprovedForScope 跳过未注册工具）。
func pinnedPluginsFromMetaMemory(meta []map[string]any) []string {
	return metaStringList(meta, "pinned_plugins")
}

// pinnedSkillsFromMetaMemory 从持久化 meta 读取会话级指定技能名称列表（技能选择器）：
// 取首个非空列表；元素逐个断言为字符串（脏数据跳过）。缺键/无 meta 返回 nil（= 不指定）。
// 技能可用性不在此校验——恢复后由 runSession 重建提示块时经技能池解析，
// 已删除/已禁用的技能自然零注入（同 pinnedPluginBlock 语义）。
func pinnedSkillsFromMetaMemory(meta []map[string]any) []string {
	return metaStringList(meta, "pinned_skills")
}

// metaStringList 从持久化 meta 读取指定键的字符串列表：取首个非空列表，容忍
// JSONB 往返后的 []any 与进程内直写的 []string 两种形态，脏元素跳过。
func metaStringList(meta []map[string]any, key string) []string {
	for _, m := range meta {
		if m == nil {
			continue
		}
		raw, ok := m[key].([]any)
		if !ok {
			// 内存直写形态（未经 JSONB 往返）容忍 []string。
			if ss, ok2 := m[key].([]string); ok2 {
				raw = make([]any, 0, len(ss))
				for _, id := range ss {
					raw = append(raw, id)
				}
				ok = true
			}
		}
		if !ok {
			continue
		}
		ids := make([]string, 0, len(raw))
		for _, v := range raw {
			if id, ok := v.(string); ok && id != "" {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			return ids
		}
	}
	return nil
}

// persistFullHistory 把主对话（MetaAgent，agentID==sessionID）的完整 ReAct 消息历史
// 落 agent_messages 表：进程重启后 restoreSessions 经 LoadMessages 重建 session.History，
// 修复"重启即失忆"（此前只存 goal + 最终结果各截 500 字符，Messages 只重建 2 条）。
// 复用 Paused DomainAgent 的持久化通道（SaveMessages 为 delete-then-insert 全量覆盖语义，
// 支持反复重写）；子 Agent 的持久化由 dispatcher 在 pause 时单独负责，这里只覆盖主对话。
// 每轮结束调用一次（完成/暂停/出错路径均经 persistHistory 至此）。
func (st *reactSessionStore) persistFullHistory(session *reactInternalSession) {
	// 若未配置 pgStore，直接返回，避免空指针。
	if st.pgStore == nil {
		return
	}
	// 拷贝历史，避免持久化期间被并发修改。
	st.mu.RLock()
	history := make([]ReactMessage, len(session.History))
	copy(history, session.History)
	st.mu.RUnlock()
	if len(history) == 0 {
		return
	}
	// 历史较长时 delete-then-insert 略慢，给 10 秒超时；失败仅记录日志。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := NewPostgresMessagesStore(st.pgStore.DB()).SaveMessages(ctx, session.ID, session.ID, history); err != nil {
		st.logError(ctx, fmt.Sprintf("[%s] 持久化完整对话历史失败", session.ID), err)
	}
}

// persistEvents 将当前会话的所有事件批量持久化到 PostgreSQL。
// session: 待保存的会话。
func (st *reactSessionStore) persistEvents(session *reactInternalSession) {
	// 若未配置 pgStore，直接返回。
	if st.pgStore == nil {
		return
	}
	// 会话已被硬删除：跳过，防止删除后落库复活（守卫语义见 stillLive）。
	if !st.stillLive(session) {
		return
	}
	// 锁内快照事件，避免与并发 addEvent / 停机落库竞争。
	events := st.snapshotSessionEvents(session)
	// 使用 5 秒超时上下文保存事件。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	// 返回前取消上下文。
	defer cancel()
	// 批量保存；失败仅记录日志。
	if err := st.pgStore.SaveSessionEvents(ctx, session.ID, sessionEventRecords(session.ID, events)); err != nil {
		st.logError(ctx, fmt.Sprintf("[%s] 持久化会话事件失败", session.ID), err)
		return
	}
	st.markEventsPersisted(session, maxEventSeq(events))
}

// persistEventsIncremental 只追加水位之后的新事件（2026-12-19，每轮持久化）。
//
// 背景：`persistEvents` 原先只在轮次开始/终态调用，Worker 跑到一半进程被杀时，
// 这一轮的工具调用与观察全在内存里，重启后事件流断在中途，连“它试过什么”都查不到。
// 现在 `handleToolEvent` 在每次 tool_result 落事件后调这里，把新增事件即时 append。
//
// 语义仍是 append-only：seq 由 addEventDebug 在内存里分配，SaveEvents 按
// (session_id,seq) ON CONFLICT DO NOTHING，重复/并发调用只会多花一次 DB 往返，
// 不会覆盖或删除任何已有行。失败只告警，不阻断工具结果返回。
func (st *reactSessionStore) persistEventsIncremental(session *reactInternalSession) {
	if st.pgStore == nil || session == nil {
		return
	}
	if !st.stillLive(session) {
		return
	}
	st.mu.RLock()
	persisted := session.eventSeqPersisted
	events := eventsAfterSeq(session.Events, persisted)
	st.mu.RUnlock()
	if len(events) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := st.pgStore.SaveSessionEvents(ctx, session.ID, sessionEventRecords(session.ID, events)); err != nil {
		// 增量落库是兜底留痕，失败不能影响工具调用本身；下一轮全量 persist 仍会补。
		st.logError(ctx, fmt.Sprintf("[%s] 增量持久化会话事件失败", session.ID), err)
		return
	}
	st.markEventsPersisted(session, maxEventSeq(events))
}

// eventsAfterSeq 取 seq 大于水位的事件（保持原顺序）。
// 水位后的列表只可能来自内存窗尾部，不会被 trimDebugEvents 挖出空洞；
// 空切片返回 nil，调用方直接跳过 DB 往返。
func eventsAfterSeq(events []internalEvent, seq int64) []internalEvent {
	var out []internalEvent
	for _, ev := range events {
		if ev.Seq > seq {
			out = append(out, ev)
		}
	}
	return out
}

// markEventsPersisted 推进水位（只增不减）：并发写入时后完成的旧快照不应把水位拉回。
func (st *reactSessionStore) markEventsPersisted(session *reactInternalSession, seq int64) {
	if session == nil || seq <= 0 {
		return
	}
	st.mu.Lock()
	if seq > session.eventSeqPersisted {
		session.eventSeqPersisted = seq
	}
	st.mu.Unlock()
}

// maxEventSeq 返回事件列表里的最大 seq（空列表返回 0）。
func maxEventSeq(events []internalEvent) int64 {
	var max int64
	for _, ev := range events {
		if ev.Seq > max {
			max = ev.Seq
		}
	}
	return max
}

// sessionEventRecords 把内存事件映射为落库记录；文本字段做 UTF-8 清理与截断。
// 全量与增量两条落库路径共用，避免两份转换逻辑漂移。
func sessionEventRecords(sessionID string, events []internalEvent) []store.SessionEventRecord {
	records := make([]store.SessionEventRecord, 0, len(events))
	for _, ev := range events {
		records = append(records, store.SessionEventRecord{
			SessionID:    sessionID,
			Seq:          ev.Seq,
			Type:         ev.Type,
			Agent:        ev.Agent,
			Message:      sanitizeUTF8(ev.Message),
			Kind:         ev.Kind,
			Tool:         ev.Tool,
			ToolPath:     sanitizeUTF8(ev.ToolPath),
			ToolOutput:   sanitizeUTF8(ev.ToolOutput),
			ToolError:    sanitizeUTF8(ev.ToolError),
			Success:      ev.Success,
			Timestamp:    ev.Timestamp,
			Prompt:       sanitizeUTF8(textutil.TruncateRunes(ev.Prompt, 2048, "...(truncated)")),
			InputTokens:  ev.InputTokens,
			OutputTokens: ev.OutputTokens,
			DetailJSON:   sanitizeUTF8(ev.DetailJSON),
		})
	}
	return records
}

// loadSessionEvents 从 PostgreSQL 加载指定会话的事件。
// ctx: 请求上下文；sessionID: 会话标识。
// 返回: 按数据库顺序加载的内部事件切片。
func (st *reactSessionStore) loadSessionEvents(ctx context.Context, sessionID string) []internalEvent {
	// 若未配置 pgStore，返回空切片。
	if st.pgStore == nil {
		return make([]internalEvent, 0)
	}
	// 从数据库读取事件记录；忽略错误，避免恢复流程中断。
	records, _ := st.pgStore.GetSessionEvents(ctx, sessionID)
	// events 预分配容量。
	events := make([]internalEvent, 0, len(records))
	// 将数据库记录转换回内部事件结构。
	for _, r := range records {
		events = append(events, internalEvent{
			Seq:          r.Seq,
			Type:         r.Type,
			Agent:        r.Agent,
			Message:      r.Message,
			Kind:         r.Kind,
			Tool:         r.Tool,
			ToolPath:     r.ToolPath,
			ToolOutput:   r.ToolOutput,
			ToolError:    r.ToolError,
			Success:      r.Success,
			Timestamp:    r.Timestamp,
			Prompt:       r.Prompt,
			InputTokens:  r.InputTokens,
			OutputTokens: r.OutputTokens,
			DetailJSON:   r.DetailJSON,
		})
	}
	// 返回加载的事件切片。
	return events
}

// restartObituary 从恢复的事件流拼"上次任务断在 X"讣告细节（TODO 第16项 T19，
// 盲区"重启后不知道断在哪"）：纯内存扫描已加载的 session_events，无额外 DB 查询，
// nil-DB/空事件流返回空串静默。优先级：最后一条子任务派发 > 最后一次工具调用 >
// 最后一条用户消息。
func restartObituary(events []internalEvent) string {
	lastTool := ""
	lastUser := ""
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		switch {
		case ev.Kind == "sub_agent_dispatch":
			desc := ev.Message // 派发事件 message=任务摘要
			if domain := detailStringField(ev.DetailJSON, "domain"); domain != "" {
				desc = "「" + domain + "」" + desc
			}
			return "派发子任务: " + truncateRunes(desc, 80)
		case ev.Type == eventkind.ToolCall && lastTool == "":
			lastTool = ev.Tool
			if ev.ToolPath != "" {
				lastTool += " → " + ev.ToolPath
			}
		case ev.Type == eventkind.UserMessage && lastUser == "":
			lastUser = ev.Message
		}
	}
	if lastTool != "" {
		return "最后动作: " + lastTool
	}
	if lastUser != "" {
		return "最后输入: " + truncateRunes(lastUser, 80)
	}
	return ""
}

// detailStringField 从事件 detail_json 取字符串字段（解析失败返回空串）。
func detailStringField(detailJSON, key string) string {
	if detailJSON == "" {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(detailJSON), &m); err != nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

// ensureGoalMessage 保证会话目标作为一条 user 消息留在历史最前（已存在则原样返回）。
// 用途：恢复/续跑的 History 可能以"继续"开头（重启前没跑过一轮，或压缩把首条目标
// 折进了摘要），此时窗口里再无任务书原文——账本只放路线摘录，不足以承载完整验收条款。
func ensureGoalMessage(history []ReactMessage, goal string) []ReactMessage {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return history
	}
	for _, m := range history {
		if m.Role == "user" && strings.TrimSpace(m.Content) == goal {
			return history
		}
	}
	out := make([]ReactMessage, 0, len(history)+1)
	out = append(out, ReactMessage{Role: "user", Content: goal})
	out = append(out, history...)
	return out
}

// buildRestoredSession 从一条 session_history 记录重建内存会话（不触碰 store 锁与映射）。
// events 自 session_events 全量加载；History 自 agent_messages 重建（persistFullHistory
// 每轮落库），续跑时 resumeSession 以其为种子，MetaAgent 上下文不再清零；更早的上下文
// 由 memory.Pipeline 懒加载压缩金字塔（agent_compress_states）接续。失败/无数据时
// History 保持 nil，退回旧行为（仅 goal + 总结两条可读消息）。
// 不设置 ctx/cancelFn：会话非 Running，sendMessageFull/resume 路径会 restartSessionContext。
// ctx: 加载事件的请求上下文；rec: 历史记录。
func (st *reactSessionStore) buildRestoredSession(ctx context.Context, rec *store.SessionHistoryRecord) *reactInternalSession {
	// 加载该会话关联的详细事件。
	restoredEvents := st.loadSessionEvents(ctx, rec.SessionID)
	// seq 续号水位（TODO #20①）：事件 seq 是持久层幂等追加键，恢复后必须从已加载最大值
	// 续号——否则新事件从 1 重编，ON CONFLICT (session_id,seq) 会把它们当重复静默丢弃。
	maxSeq := int64(0)
	for _, e := range restoredEvents {
		if e.Seq > maxSeq {
			maxSeq = e.Seq
		}
	}
	// 增量落库水位 = DB 里已有的最大 seq（**在补合成中断事件之前记**）：
	// 合成事件是新行，水位若跟着 maxSeq 走会把它们当已落库，永远不 append。
	persistedSeq := maxSeq
	// 状态映射：running（进程死亡遗留）→ error + 中断提示，并补一条合成系统事件说明原因，
	// 使时间线在 Web/TUI 上可见中断原因。
	status, result, interrupted := restoredSessionStatus(rec.Status, rec.Summary)
	if interrupted {
		// T19 重启讣告（TODO 第16项）：best-effort 从已加载事件流拼"上次任务断在 X"，
		// 让用户不用翻监控页就知道断点。空事件流（nil-DB/刚建即中断）只出基础提示。
		msg := interruptedByRestartMsg
		if obit := restartObituary(restoredEvents); obit != "" {
			msg += "；上次任务断在" + obit
		}
		maxSeq++ // 合成事件同样盖 seq：persistEvents 全量重发时稳定幂等，不重复落库
		restoredEvents = append(restoredEvents, internalEvent{
			Seq:       maxSeq,
			Type:      eventkind.System,
			Agent:     "System",
			Message:   msg,
			Success:   false,
			Timestamp: rec.CreatedAt,
		})
	}
	// endedAt 使用历史记录的创建时间作为会话结束时间。
	endedAt := rec.CreatedAt
	// eff 是会话有效工作目录：每会话 workDir 优先，空则回落进程默认 st.workDir（同 createSession）。
	eff := rec.WorkDir
	if eff == "" {
		eff = st.workDir
	}
	sess := &reactInternalSession{
		ID:        rec.SessionID,
		Goal:      rec.Goal,
		Status:    status,
		Result:    result,
		StartedAt: rec.CreatedAt,
		EndedAt:   &endedAt,
		Events:    restoredEvents,
		// seq 续号水位（TODO #20①）：见上方 maxSeq 注释。
		eventSeqNext: maxSeq,
		// 已落库水位见上方 persistedSeq 注释（合成中断事件尚未落库）。
		eventSeqPersisted: persistedSeq,
		// TempDir 与 createSession 同款规则计算（createSession 也从不预建目录，
		// cleanupSessionTempDir 对不存在路径幂等）。
		TempDir: filepath.Join(eff, ".bma", "tmp", rec.SessionID),
		// Messages 重建为用户目标与助手总结，保持对话上下文可读。
		Messages: []Message{
			{Role: string(enums.ChatRoleUser), Content: rec.Goal, Timestamp: rec.CreatedAt},
			{Role: string(enums.ChatRoleAssistant), Content: rec.Summary, Timestamp: rec.CreatedAt},
		},
		// 决策账本缓存：恢复会话首次续跑时从 PG session_decisions 懒加载。
		decisions: newSessionDecisionCache(),
	}
	// 会话短标题回填（2026-11-26）：历史已生成的标题重启后原样展示；空串自然回落 goal。
	if rec.Title != "" {
		sess.setTitle(rec.Title)
	}
	// 会话归属与用途回填（batch B1）：总管入口的群/私聊作用域必须跨重启保留，
	// 否则老会话续跑会变成不挂群的普通会话（工单落不到群、派工不做成员校验）。
	sess.kind = rec.Kind
	sess.groupID = rec.GroupID
	sess.botID = rec.BotID
	// 重建完整对话历史（若重启前经 persistFullHistory 持久化过）。
	if msgs, err := NewPostgresMessagesStore(st.pgStore.DB()).LoadMessages(ctx, rec.SessionID); err == nil && len(msgs) > 0 {
		sess.History = msgs
	}
	// 任务书必须留在历史首位：重启前若还没跑过一轮（或压缩把首条目标折进摘要），
	// History 会以"继续"这类续跑消息开头，模型再也看不到任务书原文。2026-10-22 23:00
	// 实证：会话恢复后首条 user 是"继续"，账本又只注入截断的路线摘录，模型连续 20 轮
	// 在 /tmp、.workbuddy 里搜"完整账本"，任务停摆 6 分钟。
	sess.History = ensureGoalMessage(sess.History, rec.Goal)
	// S2: 恢复每会话工作目录，重启后续跑仍在原目录；空串回落进程默认（atomic，见字段注释）。
	sess.setWorkDir(rec.WorkDir)
	// 恢复执行档位（TODO #14）：MetaMemory 携带 gear 时回填（历史 "auto" 映射 daily）；
	// 旧记录缺键回落 store 默认档（config agent.default_gear，未配置则保持空串=按集群档兜底）。
	sess.setGear(gearFromMetaMemory(rec.MetaMemory, st.defaultGear))
	// 恢复会话级思考强度（2026-09-16）：缺键回落空串=跟随角色默认。
	sess.setThinking(thinkingFromMetaMemory(rec.MetaMemory))
	// 恢复会话级模型覆盖（2026-10-19）：缺键回落空串=跟随全局角色绑定。
	sess.setModel(modelFromMetaMemory(rec.MetaMemory))
	// 恢复会话级指定插件（KIMI 式插件选择）：缺键回落 nil=不指定；
	// 工具重挂在 runSession 起跑时经 applyPinnedPlugins 完成（挂载集纯内存）。
	sess.setPinnedPlugins(pinnedPluginsFromMetaMemory(rec.MetaMemory))
	// 恢复会话级指定技能（技能选择器）：缺键回落 nil=不指定；
	// 全文注入在 runSession 起跑重建提示块时完成（技能池解析）。
	sess.setPinnedSkills(pinnedSkillsFromMetaMemory(rec.MetaMemory))
	// 纯净循环模式恢复：重启后仍保持开启/已完成标记。
	flState := freshLoopFromMetaMemory(rec.MetaMemory)
	sess.setFreshLoop(flState)
	pgState := projectGroupFromMetaMemory(rec.MetaMemory)
	if pgState.Enabled {
		sess.setProjectGroup(pgState)
		sess.kind = KindRouterHome
		sess.nonInteractive = false
	}
	if flState.Enabled {
		sess.nonInteractive = true
	}
	// mailbox 未读重投（P0 持久化）：重启前已投递未消费的邮件回箱，meta/热驻槽
	// 恢复后经 drainMailbox 自然消费；同 ID 幂等（Restore 内部去重）。
	st.reloadUnreadMailbox(rec.SessionID)
	return sess
}

// restoreOneSession 按需从 PG 恢复单个会话到内存（懒恢复）。
// 用于重启后未随 restoreSessions 批量恢复（超出 limit / restore_sessions 关闭）的旧会话：
// Get/Stream/Send 命中未知 ID 时物化该会话，实现"任意旧会话可查看可续聊"。
// 已在内存直接返回；PG 无此会话或未配置 pgStore 返回 nil（调用方回落 ErrSessionNotFound）。
// 插入幂等（并发双恢复先到者胜，后到者丢弃已构建副本）；插入后调用
// evictCompletedSessions 防止浏览大量旧会话撑爆内存上限。
// ctx: 加载事件的请求上下文；id: 会话 ID。
func (st *reactSessionStore) restoreOneSession(ctx context.Context, id string) *reactInternalSession {
	// 快路径：读锁查内存，命中直接返回。
	st.mu.RLock()
	sess, ok := st.sessions[id]
	st.mu.RUnlock()
	if ok {
		return sess
	}
	// 未配置 pgStore 无法恢复。
	if st.pgStore == nil {
		return nil
	}
	// DB 查询与构建在锁外完成，3 秒超时防止存储故障拖住调用方。
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	rec, err := st.pgStore.GetSessionHistoryByID(ctx, id)
	if err != nil {
		// 超时/扫描错误 ≠ 会话不存在，记日志便于排查（此前一律静默→前端只看到 404）
		log.Printf("[session] restoreOneSession get history failed: id=%s err=%v", id, err)
		return nil
	}
	if rec == nil {
		return nil
	}
	built := st.buildRestoredSession(ctx, rec)
	// 写锁内二次判重后插入，避免与批量恢复/并发懒恢复互相覆盖。
	st.mu.Lock()
	if existing, ok := st.sessions[id]; ok {
		st.mu.Unlock()
		return existing
	}
	st.sessions[id] = built
	st.mu.Unlock()
	// 物化的会话均带 EndedAt（可淘汰），立即触发一次淘汰防止内存膨胀。
	st.evictCompletedSessions()
	return built
}

// restoreSessions 从 PostgreSQL 恢复近期会话到内存（启动时批量预热）。
// ctx: 请求上下文；limit: 最大恢复数量，<=0 时默认 50。
// 返回: 实际恢复的会话数量。
func (st *reactSessionStore) restoreSessions(ctx context.Context, limit int) int {
	// 若未配置 pgStore，无法恢复，返回 0。
	if st.pgStore == nil {
		return 0
	}
	// 规范化 limit，避免无效值。
	if limit <= 0 {
		limit = 50
	}
	// 拉取最近的历史记录。
	recs, err := st.pgStore.RecentSessionHistories(ctx, limit)
	// 若查询失败，记录日志并返回 0。
	if err != nil {
		st.logError(ctx, "恢复会话失败", err)
		return 0
	}

	// 批内去重 + 过滤已存在会话。迁移前旧库 session_history 无唯一约束，
	// RecentHistories（created_at DESC）可能返回同 ID 重复行，首行即最新写入，保留首行。
	seen := make(map[string]struct{}, len(recs))
	pending := make([]*store.SessionHistoryRecord, 0, len(recs))
	st.mu.RLock()
	for _, rec := range recs {
		if _, dup := seen[rec.SessionID]; dup {
			continue
		}
		seen[rec.SessionID] = struct{}{}
		// 已在内存的会话跳过，避免覆盖当前运行状态。
		if _, exists := st.sessions[rec.SessionID]; exists {
			continue
		}
		pending = append(pending, rec)
	}
	st.mu.RUnlock()

	// 逐条重建（DB I/O 在锁外执行：加载事件 + 重建 History 可达数十毫秒/条）。
	built := make([]*reactInternalSession, 0, len(pending))
	for _, rec := range pending {
		built = append(built, st.buildRestoredSession(ctx, rec))
	}

	// 加写锁，向内存映射写入恢复的会话。
	restored := 0
	st.mu.Lock()
	for _, sess := range built {
		// 双保险：构建期间同 ID 被占则丢弃副本（理论不可达，ID 含 bootRand）。
		if _, exists := st.sessions[sess.ID]; exists {
			continue
		}
		st.sessions[sess.ID] = sess
		restored++
	}
	st.mu.Unlock()

	// B-07 恢复矩阵报告：明确启动预热覆盖范围与状态分布。树/看板/邮箱按需恢复，
	// 运行中会话由 restoredSessionStatus 标为 interrupted，不伪装成仍在运行。
	statusCounts := make(map[string]int, len(built))
	for _, sess := range built {
		statusCounts[string(sess.Status)]++
	}
	log.Printf("[agent] restore matrix: restored=%d candidate=%d limit=%d statuses=%v (tree/board/mailbox=lazy, running→interrupted)",
		restored, len(pending), limit, statusCounts)

	// maxSeq 用于恢复后同步自增序号，避免新会话 ID 与历史 ID 冲突。
	// 新格式 sessionID = "session-<bootEpoch>-<bootRand>-<seq>"，解析取最后段 seq；
	// 旧格式 "session-N" 解析整段为 N。取两者最大值确保新 seq 更大。
	var maxSeq int64
	// 遍历历史记录，解析 ID 并找出最大序号。
	for _, rec := range recs {
		id := rec.SessionID
		if !strings.HasPrefix(id, "session-") {
			continue
		}
		rest := strings.TrimPrefix(id, "session-")
		// 新格式含多段 "-"：取最后一段作为 seq。
		if idx := strings.LastIndex(rest, "-"); idx >= 0 {
			rest = rest[idx+1:]
		}
		if n, err := strconv.ParseInt(rest, 10, 64); err == nil && n > maxSeq {
			maxSeq = n
		}
	}
	// 若解析到有效序号，将其写入原子变量，确保后续 createSession 生成的 ID 更大。
	if maxSeq > 0 {
		st.seq.Store(maxSeq)
	}

	// 若有恢复，打印日志说明数量。
	if restored > 0 {
		st.logInfo(fmt.Sprintf("从历史恢复了 %d 个会话", restored))
	}
	// 恢复数量可能超过内存上限（默认 50 > 20），按结束时间淘汰最早的完成会话。
	st.evictCompletedSessions()
	// 返回实际恢复数量。
	return restored
}

// clearSessionChat 清空指定会话的聊天上下文与事件，但保留系统提示和用户初始目标。
// id: 会话标识。
// 返回: 若会话存在并清理成功返回 true，否则 false。
func (st *reactSessionStore) clearSessionChat(id string) bool {
	// 加写锁，因为会修改会话的消息与事件。
	st.mu.Lock()
	// 返回前释放写锁。
	defer st.mu.Unlock()
	// 查找会话；不存在返回 false。
	session, ok := st.sessions[id]
	if !ok {
		return false
	}
	// keep 用于保留系统提示和用户初始目标，容量最多 2 条。
	keep := make([]Message, 0, 2)
	// 遍历现有消息，按角色筛选保留。
	for _, msg := range session.Messages {
		// 仅保留系统消息与用户消息。
		if msg.Role == string(enums.ChatRoleSystem) || msg.Role == string(enums.ChatRoleUser) {
			keep = append(keep, msg)
			// 收集到 2 条后提前结束，避免保留多余消息。
			if len(keep) >= 2 {
				break
			}
		}
	}
	// 用保留的消息替换原聊天上下文。
	session.Messages = keep
	// 清空事件列表，释放历史事件占用的内存。
	session.Events = make([]internalEvent, 0)
	// 清空 React 历史记录。
	session.History = nil
	// 返回 true 表示清理完成。
	return true
}

// llmStats 返回 LLM 调用统计指标。
// 返回: callCount 调用次数、timeoutCount 超时次数、avgDur 平均耗时、maxDur 最大耗时。
func (st *reactSessionStore) llmStats() (callCount, timeoutCount int, avgDur, maxDur time.Duration) {
	// 获取指标收集器的快照，避免直接读取内部并发状态。
	snap := st.metrics.snapshot()
	// 返回快照中的各项指标，并将毫秒转换为 time.Duration。
	return snap.CallCount,
		snap.TimeoutCount,
		time.Duration(snap.AvgDurationMs) * time.Millisecond,
		time.Duration(snap.MaxDurationMs) * time.Millisecond
}

// queryLogs 查询会话的 session_logs（含完整 LLM I/O）。
// 直接代理到 pgStore.QuerySessionLogs；pgStore 缺失时返回空切片。
func (st *reactSessionStore) queryLogs(ctx context.Context, sessionID, agent, level string, limit, offset int) []*store.SessionLogRecord {
	if st.pgStore == nil {
		return nil
	}
	recs, err := st.pgStore.QuerySessionLogs(ctx, sessionID, agent, level, limit, offset)
	if err != nil {
		st.logError(ctx, fmt.Sprintf("[%s] 查询 session_logs 失败", sessionID), err)
		return nil
	}
	return recs
}

// reloadUnreadMailbox 从 mailbox_messages 读该会话全部未读邮件并重投进内存邮箱。
// best-effort：PG 故障仅记日志，不影响会话恢复主流程。
func (st *reactSessionStore) reloadUnreadMailbox(sessionID string) {
	if st.pgStore == nil || st.pgStore.Mailbox == nil || st.mailbox == nil || sessionID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rows, err := st.pgStore.Mailbox.LoadUnread(ctx, sessionID)
	if err != nil {
		log.Printf("[mailbox] reload unread failed: session=%s err=%v", sessionID, err)
		return
	}
	if len(rows) == 0 {
		return
	}
	n := 0
	for _, row := range rows {
		if err := st.mailbox.Restore(rowToMailboxMessage(row)); err != nil {
			log.Printf("[mailbox] restore failed: id=%s err=%v", row.ID, err)
			continue
		}
		n++
	}
	log.Printf("[mailbox] unread restored: session=%s total=%d restored=%d", sessionID, len(rows), n)
}

// rowToMailboxMessage 把 store 行转回 mailbox.Message（agent 包内适配，分层纪律）。
func rowToMailboxMessage(row store.MailboxMessage) *mailbox.Message {
	m := &mailbox.Message{
		ID:        row.ID,
		From:      row.FromAgent,
		To:        row.ToAgent,
		Type:      mailbox.MessageType(row.Type),
		Subject:   row.Subject,
		Body:      row.Body,
		Priority:  row.Priority,
		ReplyTo:   row.ReplyTo,
		ThreadID:  row.ThreadID,
		Status:    mailbox.StatusUnread,
		CreatedAt: row.CreatedAt,
	}
	if len(row.Payload) > 0 {
		var payload map[string]any
		if json.Unmarshal(row.Payload, &payload) == nil {
			m.Payload = payload
		}
	}
	return m
}
