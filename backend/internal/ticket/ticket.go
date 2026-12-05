// Package ticket 定义工单聚合与状态机（SuperAgent 与 Bot 模式重构，Phase 2 地基）。
//
// 定位：中立层。只依赖标准库，**不得** import internal/agent、internal/domain/*、
// internal/store、internal/server、internal/bootstrap
// （依赖方向见 docs/superpowers/plans/dependency-rules.md）。
//
// 本包只回答三件事：
//  1. 工单长什么样（Ticket）；
//  2. 允许哪些状态迁移（Transition 表 + CanTransit）；
//  3. 迁移时的业务约束（尝试号递增、提问预算、终态闸门）。
//
// **不碰持久化、不碰 LLM、不碰派发**——那些分别是 store 与 internal/superagent。
// 这样状态机可以被表驱动单测完整覆盖，不必拉起数据库。
package ticket

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// Status 工单状态。
//
// 与计划 §5.3 的状态机**逐字对应**。注意 `return`（退回返工）**不是一个状态**：
// 它是 `pending_acceptance → ready` 这条迁移的语义标签，靠 attempt_no 递增与
// ticket_events 留痕体现。把它做成状态只会多一个存在几毫秒的中间态。
type Status string

const (
	StatusBacklog           Status = "backlog"            // 已建未就绪（等依赖）
	StatusReady             Status = "ready"              // 可派发
	StatusAssigned          Status = "assigned"           // 已认领，Worker 未起
	StatusRunning           Status = "running"            // 执行中
	StatusDiscussing        Status = "discussing"         // 用户要求"先别写，讨论下"
	StatusWaitingHuman      Status = "waiting_human"      // 等用户答复（问答卡/审批/缺信息）
	StatusAwaitingRouter    Status = "awaiting_router"    // Worker 触限，等总管定续跑或放弃
	StatusPendingAcceptance Status = "pending_acceptance" // 交付待验收
	StatusDone              Status = "done"               // 验收通过（终态）
	StatusFailed            Status = "failed"             // 不可重试失败 / 熔断
	StatusBlocked           Status = "blocked"            // 依赖未就绪
	StatusStopped           Status = "stopped"            // 常驻任务被显式停止（终态，S6）
	StatusCancelled         Status = "cancelled"          // 取消（终态）
)

// AllStatuses 全部状态，供校验与前端枚举。
func AllStatuses() []Status {
	return []Status{
		StatusBacklog, StatusReady, StatusAssigned, StatusRunning,
		StatusDiscussing, StatusWaitingHuman, StatusAwaitingRouter,
		StatusPendingAcceptance, StatusDone, StatusFailed,
		StatusBlocked, StatusStopped, StatusCancelled,
	}
}

// Valid 是否是已知状态。
func (s Status) Valid() bool {
	for _, x := range AllStatuses() {
		if s == x {
			return true
		}
	}
	return false
}

// IsTerminal 是否终态。done / cancelled / stopped 真正终止；failed 可被重摇复活
// （计划 §5.3「非终态 ─(cancel)→ cancelled」+ 返工语义），因此不算终止。
//
// stopped 是终态（S6，2026-12-06）：常驻任务的"停止"是**显式动作**，不是失败——
// 它不该被自动重摇、也不该等验收。要复活走 stopped → running 这条显式迁移边。
func (s Status) IsTerminal() bool {
	return s == StatusDone || s == StatusCancelled || s == StatusStopped
}

// IsActive 是否占用 Worker 槽位（用于并发上限与"Bot 是否忙"判定）。
//
// **stopped 不占槽**（S6，2026-12-06）：这个漏改的后果最隐蔽——停止的任务会一直
// 占着 Bot 的 max_parallel 额度，那个 Bot 再也派不进新单，而且没有任何报错。
func (s Status) IsActive() bool {
	switch s {
	case StatusAssigned, StatusRunning, StatusDiscussing, StatusAwaitingRouter:
		return true
	}
	return false
}

// Label 中文展示名（前端与日志用）。
func (s Status) Label() string {
	if label, ok := statusLabels[s]; ok {
		return label
	}
	return string(s)
}

var statusLabels = map[Status]string{
	StatusBacklog:           "待就绪",
	StatusReady:             "待派发",
	StatusAssigned:          "已认领",
	StatusRunning:           "执行中",
	StatusDiscussing:        "讨论中",
	StatusWaitingHuman:      "等待你答复",
	StatusAwaitingRouter:    "等待总管决策",
	StatusPendingAcceptance: "待验收",
	StatusDone:              "已完成",
	StatusFailed:            "失败",
	StatusBlocked:           "阻塞",
	StatusStopped:           "已停止",
	StatusCancelled:         "已取消",
}

// ActorType 迁移发起方，写进审计行。
type ActorType string

const (
	ActorCore   ActorType = "core"   // 状态机自身（定时/依赖满足/预算）
	ActorRouter ActorType = "router" // 总管
	ActorBot    ActorType = "bot"    // 执行 Bot
	ActorHuman  ActorType = "human"  // 用户
	ActorSystem ActorType = "system" // 系统（恢复、重放）
)

// Ticket 工单聚合。
type Ticket struct {
	ID          string `json:"id"`
	Owner       string `json:"owner"`
	SessionID   string `json:"session_id"` // 所属大群会话
	GroupID     string `json:"group_id"`   // 所属群（项目边界；空=未挂群，老路径兼容）
	Title       string `json:"title"`
	Goal        string `json:"goal"`
	Acceptance  string `json:"acceptance"`
	Status      Status `json:"status"`
	// Kind 任务形态（S6，2026-12-06）：once=一次性（默认，做完等验收）|
	// resident=常驻（持续跑、周期上报、显式停止、重启自恢复）。
	//
	// 字段名用 TicketKind 而不是 Kind：TicketEventRow 已有 Kind（那是
	// ticket_events.kind，如 status_changed），同名会让"这张单现在处于什么状态"
	// 与"这条事件是什么类型"两件事在代码里长得一样。
	Kind        string `json:"ticket_kind"`
	BotID       string `json:"bot_id"`
	WorkDir     string `json:"work_dir"`    // 写边界 + 活动范围
	ProjectKey  string `json:"project_key"` // git 仓库根（记忆/决策作用域）
	ParentID    string `json:"parent_id"`   // 父工单（子工单场景）
	Depth       int    `json:"depth"`       // 拆单深度，用于 subticket_max_depth
	AttemptNo   int    `json:"attempt_no"`  // 第几次尝试（返工递增）
	AskCount    int    `json:"ask_count"`   // 已提问次数（受 Bot 的 ask_budget 约束）
	SpentTokens int64  `json:"spent_tokens"`
	LastError   string `json:"last_error"`

	// ThreadID 线程号。默认等于工单 ID——**线程就是工单**：一条工单下的消息、
	// 讨论、提问都归到这条线程，界面按它过滤。
	ThreadID string `json:"thread_id,omitempty"`

	// Origin 这张工单从哪来：group|private_chat|goal|dag|bot_routine|subticket。
	// 空 = 未判定（由总管按 D25 的判定顺序补）。
	Origin string `json:"origin,omitempty"`

	// SourceRef 原始消息/事件引用（便于回溯"这句话是谁在什么时候说的"）。
	SourceRef string `json:"source_ref,omitempty"`

	// Risk 风险等级 low|medium|high：high 必须人审后才能执行不可逆动作。
	Risk string `json:"risk,omitempty"`

	// Priority 排队优先级，越大越先派。
	Priority int `json:"priority"`

	// BudgetTokens 本工单的 token 预算上限，0 = 不限。
	BudgetTokens int64 `json:"budget_tokens"`

	// DeadlineAt 截止时间，零值 = 不限。
	DeadlineAt *time.Time `json:"deadline_at,omitempty"`

	// Mandate 开单那一刻的授权快照（JSON 文本）。事后补写就失去意义，所以随建单写入。
	//
	// 用 string 而不是 json.RawMessage：RawMessage 是 []byte，会让整个 Ticket 不可比较，
	// 而"被拒时工单未被改动"这类断言依赖 ==（见 machine_test 的 TestApply_RejectsWithoutMutating）。
	// 聚合层保持可比较是值得守住的性质。
	Mandate string `json:"mandate,omitempty"`

	// ContractID 关联的 workflow 契约。
	ContractID string `json:"contract_id,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Validate 校验工单自身完整性。状态机迁移约束不在此（见 CanTransit）。
func (t Ticket) Validate() error {
	if strings.TrimSpace(t.ID) == "" {
		return fmt.Errorf("ticket: id is required")
	}
	if strings.TrimSpace(t.Title) == "" {
		return fmt.Errorf("ticket %s: title is required", t.ID)
	}
	if strings.TrimSpace(t.Goal) == "" {
		return fmt.Errorf("ticket %s: goal is required", t.ID)
	}
	if !t.Status.Valid() {
		return fmt.Errorf("ticket %s: unknown status %q", t.ID, t.Status)
	}
	if t.Depth > 0 && strings.TrimSpace(t.ParentID) == "" {
		return fmt.Errorf("ticket %s: depth>0 requires parent_id", t.ID)
	}
	if t.AttemptNo < 0 {
		return fmt.Errorf("ticket %s: attempt_no must be >= 0", t.ID)
	}
	if t.AskCount < 0 {
		return fmt.Errorf("ticket %s: ask_count must be >= 0", t.ID)
	}
	return nil
}

// TicketKind 取值（S6）。
const (
	// KindOnce 一次性任务：正常完成 → pending_acceptance → done。
	KindOnce = "once"
	// KindResident 常驻任务：持续运行、周期/异常上报、显式停止、重启自恢复。
	KindResident = "resident"
)

// IsResident 是否常驻任务。空值按 once 处理（存量行零影响）。
func (t Ticket) IsResident() bool {
	return strings.TrimSpace(t.Kind) == KindResident
}

// EffectiveAttemptNo 尝试号，未设置时为 1（首次执行）。
func (t Ticket) EffectiveAttemptNo() int {
	if t.AttemptNo <= 0 {
		return 1
	}
	return t.AttemptNo
}

// NewID 生成工单 ID。
func NewID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("tk_%d", time.Now().UnixNano())
	}
	return "tk_" + hex.EncodeToString(b[:])
}
