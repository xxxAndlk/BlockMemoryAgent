package team

// logical_task.go 逻辑任务合同（Harness 根治计划 WP1）。
//
// 背景（2026-11-18 Harness 根治；原计划文档已删）：长会话里 Goal 只是最初目标，
// 决策账本只是"用户说过什么"的流水；两者都无法回答"当前逻辑任务是什么、本轮允许
// 操作哪些资源、哪些历史约束仍然活跃"。C-06 TaskContract 服务自认领计划（InitPlan
// 全量替换投影），不能直接复用为顶层任务事实源，因此新增独立类型，保持 C-06 JSON
// 与 Claim/fencing 语义不变。
//
// 本文件只做纯类型、规范化、hash 与状态迁移判定，不 import 任何 internal 上层包：
//   - 存储接口在 logical_task_store.go（接口 + 内存实现）；
//   - PG 实现在 internal/store/logical_task_store.go；
//   - 顶层会话绑定在 internal/agent（TaskManager 经 bootstrap 注入）。
//
// 关键纪律（计划 §2.2）：
//   - 当前合同与活跃不变量永不参与有损摘要（I-STATE-1）；
//   - 事件是权威底账，投影可重建（I-STATE-2）；
//   - 空 WriteSet 不表示"全部允许"，而表示"尚未解析，不能执行生产写入"（§3.2）；
//   - Invariant 必须有至少一种机器可验证 Kind，否则任务只能 unverified（§3.2）；
//   - verified（机器证据）与 accepted（用户决定）永远分离（§3.4）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// LogicalTaskSchemaVersion 当前合同 schema 版本。
const LogicalTaskSchemaVersion = 1

// 逻辑任务状态（§3.4 状态机）。
const (
	TaskStatusDraft                 = "draft"
	TaskStatusActive                = "active"
	TaskStatusBlocked               = "blocked"
	TaskStatusAwaitingClarification = "awaiting_clarification"
	TaskStatusAwaitingVerification  = "awaiting_verification"
	TaskStatusVerified              = "verified"
	TaskStatusDeliveredUnverified   = "delivered-unverified"
	TaskStatusFailed                = "failed"
	TaskStatusCancelled             = "cancelled"
	TaskStatusAccepted              = "accepted"
	TaskStatusSuperseded            = "superseded"
)

// 逻辑任务事件类型（append-only）。
//
// 两类事件必须严格分开（2026-11-19 再次验收 P0-2）：
//   - 合同快照类（created/refined）：payload 是**完整合同 JSON**，重放时整段替换投影；
//   - 状态迁移类（其余）：payload 只是迁移参数（可为空），重放时只改状态。
//
// 把纯状态迁移写成 refined 会让重放尝试解码空 payload 而报错（实测
// `decode refined payload: unexpected end of JSON input`），事件底账与投影因此不一致。
const (
	LogicalEventCreated    = "created"
	LogicalEventRefined    = "refined"
	LogicalEventSuperseded = "superseded"
	LogicalEventRevoked    = "revoked"
	LogicalEventVerified   = "verified"
	LogicalEventUnverified = "delivered_unverified"
	LogicalEventAccepted   = "accepted"
	LogicalEventRejected   = "rejected"
	LogicalEventFailed     = "failed"
	LogicalEventCancelled  = "cancelled"
	// LogicalEventAwaitingVerification 纯状态迁移（active → awaiting_verification）：
	// 不含合同替换语义。正常会话结算走这个事件，不复用 refined。
	LogicalEventAwaitingVerification = "awaiting_verification"
)

// IsContractSnapshotEvent 判定事件是否为"全量合同快照"类（payload 必须是合同 JSON）。
func IsContractSnapshotEvent(kind string) bool {
	return kind == LogicalEventCreated || kind == LogicalEventRefined
}

// 资源规则效果（deny 优先）。
const (
	RuleEffectAllow = "allow"
	RuleEffectAsk   = "ask"
	RuleEffectDeny  = "deny"
)

// 资源规则种类。
const (
	RuleKindPath           = "path"
	RuleKindGlob           = "glob"
	RuleKindSemanticTarget = "semantic_target"
	RuleKindTool           = "tool"
	RuleKindNetwork        = "network"
	RuleKindDatabase       = "database"
)

// 资源规则来源（审计用：谁给的权限）。
const (
	RuleSourceUser     = "user"
	RuleSourceResolver = "resolver"
	RuleSourcePolicy   = "policy"
	RuleSourceLegacy   = "legacy"
)

// 不变量状态。
const (
	InvariantActive     = "active"
	InvariantSuperseded = "superseded"
	InvariantRevoked    = "revoked"
)

// 机器可验证的不变量种类（§3.2：只存自然语言不算数）。
const (
	InvariantKindFileHash  = "file_hash"
	InvariantKindTextRange = "text_range"
	InvariantKindASTNode   = "ast_node"
	InvariantKindDOMMetric = "dom_metric"
	InvariantKindAPISchema = "api_schema"
	InvariantKindTest      = "test"
)

// verifiableInvariantKinds 是允许进入 active 的不变量种类集合。
var verifiableInvariantKinds = map[string]bool{
	InvariantKindFileHash:  true,
	InvariantKindTextRange: true,
	InvariantKindASTNode:   true,
	InvariantKindDOMMetric: true,
	InvariantKindAPISchema: true,
	InvariantKindTest:      true,
}

// SemanticTarget 语义目标：比"文件名"更细的编辑单位（符号/模板节点/CSS 声明/API 字段）。
type SemanticTarget struct {
	// ID 稳定标识（会话内唯一，跨 revision 保留以支持不变量引用）。
	ID string `json:"id"`
	// File 目标文件的工作区相对路径（正斜杠）。
	File string `json:"file,omitempty"`
	// Language 语言标记：vue/css/ts/js/go/api/...（适配器据此选解析器）。
	Language string `json:"language,omitempty"`
	// Kind 目标种类：symbol/template_node/css_declaration/api/...
	Kind string `json:"kind,omitempty"`
	// Anchor 结构锚点（适配器解析用；不是任意正则）。
	Anchor string `json:"anchor,omitempty"`
	// Label 用户可见标签/名称（如"订单号""商品名称"）：把用户原话里的中文指称映射到
	// 具体语义目标；解析器产出，用户输入匹配时使用。空=无标签。
	Label string `json:"label,omitempty"`
	// Fingerprint 目标当前内容指纹（适配器产出，用于"唯一目标 + 预期指纹"校验）。
	Fingerprint string `json:"fingerprint,omitempty"`
}

// ResourceRule 一条资源规则。ExcludedSet 恒为 deny。
type ResourceRule struct {
	Kind     string `json:"kind"`
	Value    string `json:"value"`
	Effect   string `json:"effect"`
	Source   string `json:"source"`
	Revision int64  `json:"revision"`
}

// Invariant 用户/合同不变量（机器可验证）。
type Invariant struct {
	ID           string          `json:"id"`
	Kind         string          `json:"kind"`
	Target       SemanticTarget  `json:"target"`
	Expected     json.RawMessage `json:"expected"`
	BaselineRef  string          `json:"baseline_ref,omitempty"`
	SourceEvent  int64           `json:"source_event_id,omitempty"`
	SourceTaskID string          `json:"source_task_id,omitempty"`
	Status       string          `json:"status"`
	Verification string          `json:"verification"`
	// Text 人类可读描述（注入上下文用；不参与机器校验）。
	Text string `json:"text,omitempty"`
	// NeedsConfirm 无法判断是否仍相关时置 true（§3.3 第 5 条：不得静默丢弃）。
	NeedsConfirm bool `json:"needs_confirm,omitempty"`
}

// AcceptanceRule 合同验收规则（分层：static/unit/integration/dom/visual/api/manual）。
type AcceptanceRule struct {
	ID           string          `json:"id"`
	Kind         string          `json:"kind"`
	Required     bool            `json:"required"`
	TargetIDs    []string        `json:"target_ids,omitempty"`
	InvariantIDs []string        `json:"invariant_ids,omitempty"`
	Spec         json.RawMessage `json:"spec"`
}

// LogicalTaskContract 一次逻辑任务的权威合同（某 revision 的不可变快照）。
type LogicalTaskContract struct {
	SchemaVersion  int              `json:"schema_version"`
	LogicalTaskID  string           `json:"logical_task_id"`
	SessionID      string           `json:"session_id"`
	Owner          string           `json:"owner"`
	Revision       int64            `json:"revision"`
	ParentRevision int64            `json:"parent_revision,omitempty"`
	RelatedTaskIDs []string         `json:"related_task_ids,omitempty"`
	Goal           string           `json:"goal"`
	OriginEventID  int64            `json:"origin_event_id,omitempty"`
	Targets        []SemanticTarget `json:"targets,omitempty"`
	ReadSet        []ResourceRule   `json:"read_set,omitempty"`
	WriteSet       []ResourceRule   `json:"write_set,omitempty"`
	ExcludedSet    []ResourceRule   `json:"excluded_set,omitempty"`
	Invariants     []Invariant      `json:"invariants,omitempty"`
	Acceptance     []AcceptanceRule `json:"acceptance,omitempty"`
	BaseCheckpoint string           `json:"base_checkpoint,omitempty"`
	Status         TaskStatus       `json:"status"`
	ContentHash    string           `json:"content_hash"`
	CreatedAt      time.Time        `json:"created_at,omitempty"`
}

// TaskStatus 逻辑任务状态。
type TaskStatus = string

// LogicalTaskEvent append-only 事件（投影的唯一权威来源）。
type LogicalTaskEvent struct {
	EventID        int64     `json:"event_id,omitempty"`
	SessionID      string    `json:"session_id"`
	LogicalTaskID  string    `json:"logical_task_id"`
	Revision       int64     `json:"revision"`
	Kind           string    `json:"kind"`
	Payload        string    `json:"payload,omitempty"`
	OriginEventID  int64     `json:"origin_event_id,omitempty"`
	IdempotencyKey string    `json:"idempotency_key"`
	Owner          string    `json:"owner"`
	CreatedAt      time.Time `json:"created_at,omitempty"`
}

// NormalizeContract 规范化合同：裁剪空白、补默认值、规则去重排序、状态默认。
// 规范化是幂等的；同一逻辑输入得到同一 ContentHash。
func NormalizeContract(c *LogicalTaskContract) error {
	if c == nil {
		return fmt.Errorf("logical task contract required")
	}
	c.SchemaVersion = LogicalTaskSchemaVersion
	c.LogicalTaskID = strings.TrimSpace(c.LogicalTaskID)
	c.SessionID = strings.TrimSpace(c.SessionID)
	c.Goal = strings.TrimSpace(c.Goal)
	c.Status = strings.TrimSpace(c.Status)
	if c.LogicalTaskID == "" {
		return fmt.Errorf("logical task: logical_task_id required")
	}
	if c.SessionID == "" {
		return fmt.Errorf("logical task: session_id required")
	}
	if c.Revision <= 0 {
		c.Revision = 1
	}
	if c.Status == "" {
		c.Status = TaskStatusDraft
	}
	for i := range c.Targets {
		t := &c.Targets[i]
		t.ID = strings.TrimSpace(t.ID)
		t.File = normalizeRelPath(t.File)
		t.Kind = strings.TrimSpace(t.Kind)
		t.Language = strings.TrimSpace(t.Language)
		t.Anchor = strings.TrimSpace(t.Anchor)
		t.Label = strings.TrimSpace(t.Label)
	}
	c.ReadSet = normalizeRules(c.ReadSet, RuleEffectAllow, c.Revision)
	c.WriteSet = normalizeRules(c.WriteSet, RuleEffectAllow, c.Revision)
	c.ExcludedSet = normalizeRules(c.ExcludedSet, RuleEffectDeny, c.Revision)
	// 拒绝集恒为 deny（§3.2）。
	for i := range c.ExcludedSet {
		c.ExcludedSet[i].Effect = RuleEffectDeny
	}
	for i := range c.Invariants {
		inv := &c.Invariants[i]
		inv.ID = strings.TrimSpace(inv.ID)
		inv.Kind = strings.TrimSpace(inv.Kind)
		inv.Target.File = normalizeRelPath(inv.Target.File)
		if inv.Status == "" {
			inv.Status = InvariantActive
		}
		if inv.Verification == "" {
			inv.Verification = inv.Kind
		}
		if len(inv.Expected) == 0 {
			inv.Expected = json.RawMessage(`{}`)
		}
	}
	for i := range c.Acceptance {
		a := &c.Acceptance[i]
		a.ID = strings.TrimSpace(a.ID)
		a.Kind = strings.TrimSpace(a.Kind)
		if a.Kind == "" {
			a.Kind = "static"
		}
		if len(a.Spec) == 0 {
			a.Spec = json.RawMessage(`{}`)
		}
	}
	sort.Strings(c.RelatedTaskIDs)
	c.RelatedTaskIDs = dedupeStrings(c.RelatedTaskIDs)
	c.ContentHash = ComputeContractHash(c)
	return nil
}

// ValidateContract 校验合同可执行性（在 Normalize 之后调用）。
func ValidateContract(c *LogicalTaskContract) error {
	if c == nil {
		return fmt.Errorf("logical task contract required")
	}
	if c.ContentHash == "" {
		return fmt.Errorf("logical task: content_hash missing (call NormalizeContract first)")
	}
	if !validTaskStatus(c.Status) {
		return fmt.Errorf("logical task: illegal status %q", c.Status)
	}
	seenTarget := map[string]bool{}
	for i, t := range c.Targets {
		if t.ID == "" {
			return fmt.Errorf("logical task: target[%d] id required", i)
		}
		if seenTarget[t.ID] {
			return fmt.Errorf("logical task: duplicate target id %q", t.ID)
		}
		seenTarget[t.ID] = true
	}
	for i, inv := range c.Invariants {
		if !verifiableInvariantKinds[inv.Kind] {
			return fmt.Errorf("logical task: invariant[%d] kind %q is not machine-verifiable (allowed: %s)",
				i, inv.Kind, strings.Join(verifiableKinds(), "/"))
		}
		if cleanStatus := strings.TrimSpace(inv.Status); cleanStatus != InvariantActive && cleanStatus != InvariantSuperseded && cleanStatus != InvariantRevoked {
			return fmt.Errorf("logical task: invariant[%d] illegal status %q", i, inv.Status)
		}
	}
	for i, r := range append(append(append([]ResourceRule{}, c.ReadSet...), c.WriteSet...), c.ExcludedSet...) {
		if r.Kind == "" || r.Value == "" {
			return fmt.Errorf("logical task: resource rule[%d] kind/value required", i)
		}
		switch r.Effect {
		case RuleEffectAllow, RuleEffectAsk, RuleEffectDeny:
		default:
			return fmt.Errorf("logical task: resource rule[%d] illegal effect %q", i, r.Effect)
		}
	}
	for i, a := range c.Acceptance {
		switch a.Kind {
		case "static", "unit", "integration", "dom", "visual", "api", "manual":
		default:
			return fmt.Errorf("logical task: acceptance[%d] illegal kind %q", i, a.Kind)
		}
	}
	return nil
}

func verifiableKinds() []string {
	out := make([]string, 0, len(verifiableInvariantKinds))
	for k := range verifiableInvariantKinds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func validTaskStatus(s string) bool {
	switch s {
	case TaskStatusDraft, TaskStatusActive, TaskStatusBlocked, TaskStatusAwaitingClarification,
		TaskStatusAwaitingVerification, TaskStatusVerified, TaskStatusDeliveredUnverified,
		TaskStatusFailed, TaskStatusCancelled, TaskStatusAccepted, TaskStatusSuperseded:
		return true
	}
	return false
}

// IsTerminalTaskStatus 终态判定（终态后才能被新任务替代/接受）。
func IsTerminalTaskStatus(s string) bool {
	switch s {
	case TaskStatusVerified, TaskStatusDeliveredUnverified, TaskStatusFailed, TaskStatusCancelled, TaskStatusAccepted, TaskStatusSuperseded:
		return true
	}
	return false
}

// TaskAcceptsUserDecision 判定任务当前是否处于“等用户拍板”的交付态。
//
// 只有 verified（机器验收通过）与 delivered-unverified（已交付但无机器证据）两态能接受；
// failed/cancelled 必须先显式重新激活（2026-11-19 验收 P0-4），active/awaiting_* 尚未交付，
// accepted/superseded 已是终局。
func TaskAcceptsUserDecision(s string) bool {
	return s == TaskStatusVerified || s == TaskStatusDeliveredUnverified
}

// ActiveInvariants 返回仍生效的不变量（active 且未需确认的按需过滤）。
func (c *LogicalTaskContract) ActiveInvariants() []Invariant {
	if c == nil {
		return nil
	}
	out := make([]Invariant, 0, len(c.Invariants))
	for _, inv := range c.Invariants {
		if inv.Status == InvariantActive {
			out = append(out, inv)
		}
	}
	return out
}

// FindInvariant 按 ID 查找不变量。
func (c *LogicalTaskContract) FindInvariant(id string) (Invariant, bool) {
	if c == nil {
		return Invariant{}, false
	}
	for _, inv := range c.Invariants {
		if inv.ID == id {
			return inv, true
		}
	}
	return Invariant{}, false
}

// contractCanonical 是 hash 用的规范化视图：只含权威字段，不含展示字段与状态。
// Status 属状态机推进（active→verified），不参与合同版本 hash——否则"验证通过"
// 会让同一合同版本的验收证据被误判为过期。
type contractCanonical struct {
	SchemaVersion  int              `json:"schema_version"`
	LogicalTaskID  string           `json:"logical_task_id"`
	SessionID      string           `json:"session_id"`
	Revision       int64            `json:"revision"`
	ParentRevision int64            `json:"parent_revision,omitempty"`
	RelatedTaskIDs []string         `json:"related_task_ids,omitempty"`
	Goal           string           `json:"goal"`
	Targets        []SemanticTarget `json:"targets,omitempty"`
	ReadSet        []ResourceRule   `json:"read_set,omitempty"`
	WriteSet       []ResourceRule   `json:"write_set,omitempty"`
	ExcludedSet    []ResourceRule   `json:"excluded_set,omitempty"`
	Invariants     []Invariant      `json:"invariants,omitempty"`
	Acceptance     []AcceptanceRule `json:"acceptance,omitempty"`
	BaseCheckpoint string           `json:"base_checkpoint,omitempty"`
}

// ComputeContractHash 计算合同内容 hash（规范化后字段的 sha256）。
func ComputeContractHash(c *LogicalTaskContract) string {
	if c == nil {
		return ""
	}
	payload := contractCanonical{
		SchemaVersion:  c.SchemaVersion,
		LogicalTaskID:  c.LogicalTaskID,
		SessionID:      c.SessionID,
		Revision:       c.Revision,
		ParentRevision: c.ParentRevision,
		RelatedTaskIDs: append([]string{}, c.RelatedTaskIDs...),
		Goal:           strings.TrimSpace(c.Goal),
		Targets:        stableTargets(c.Targets),
		ReadSet:        stableRules(c.ReadSet),
		WriteSet:       stableRules(c.WriteSet),
		ExcludedSet:    stableRules(c.ExcludedSet),
		Invariants:     stableInvariants(c.Invariants),
		Acceptance:     stableAcceptance(c.Acceptance),
		BaseCheckpoint: c.BaseCheckpoint,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// stableTargets 返回按 ID 排序的目标副本（hash 与输入顺序无关）。
func stableTargets(in []SemanticTarget) []SemanticTarget {
	out := append([]SemanticTarget{}, in...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// stableRules 返回排序后的规则副本（hash 与输入顺序无关）。
func stableRules(in []ResourceRule) []ResourceRule {
	out := append([]ResourceRule{}, in...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].Value != out[j].Value {
			return out[i].Value < out[j].Value
		}
		return out[i].Effect < out[j].Effect
	})
	return out
}

func stableInvariants(in []Invariant) []Invariant {
	out := append([]Invariant{}, in...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func stableAcceptance(in []AcceptanceRule) []AcceptanceRule {
	out := append([]AcceptanceRule{}, in...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// normalizeRelPath 统一相对路径为正斜杠、去 ./ 前缀与尾部斜杠。
func normalizeRelPath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	p = strings.TrimPrefix(p, "./")
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	if p == "." {
		return ""
	}
	return strings.TrimSuffix(p, "/")
}

// normalizeRules 规范化资源规则（补齐来源/revision、去重、稳定排序）。
func normalizeRules(in []ResourceRule, defaultEffect string, rev int64) []ResourceRule {
	out := make([]ResourceRule, 0, len(in))
	seen := map[string]bool{}
	for _, r := range in {
		r.Kind = strings.TrimSpace(strings.ToLower(r.Kind))
		r.Value = strings.TrimSpace(r.Value)
		if r.Kind == "" || r.Value == "" {
			continue
		}
		if r.Kind == RuleKindPath || r.Kind == RuleKindGlob {
			r.Value = normalizeRelPath(r.Value)
			if r.Value == "" {
				continue
			}
		}
		if r.Effect == "" {
			r.Effect = defaultEffect
		}
		r.Effect = strings.ToLower(strings.TrimSpace(r.Effect))
		if r.Source == "" {
			r.Source = RuleSourceResolver
		}
		if r.Revision <= 0 {
			r.Revision = rev
		}
		key := r.Kind + "\x00" + r.Value + "\x00" + r.Effect
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return stableRules(out)
}

func dedupeStrings(in []string) []string {
	out := in[:0]
	var last string
	for i, s := range in {
		if i == 0 || s != last {
			out = append(out, s)
			last = s
		}
	}
	return out
}

// --- 状态迁移 -------------------------------------------------------------

// SupersedeInvariant 把不变量标记为 superseded（不物理删除）。
func SupersedeInvariant(c *LogicalTaskContract, id string) bool {
	return setInvariantStatus(c, id, InvariantSuperseded)
}

// RevokeInvariant 用户明确撤销：标记 revoked（历史仍可查）。
func RevokeInvariant(c *LogicalTaskContract, id string) bool {
	return setInvariantStatus(c, id, InvariantRevoked)
}

func setInvariantStatus(c *LogicalTaskContract, id, status string) bool {
	if c == nil {
		return false
	}
	for i := range c.Invariants {
		if c.Invariants[i].ID == id {
			if c.Invariants[i].Status == status {
				return true
			}
			c.Invariants[i].Status = status
			return true
		}
	}
	return false
}

// AdvanceStatus 状态推进（不合法迁移返回错误，绝不静默丢弃历史）。
func AdvanceStatus(c *LogicalTaskContract, next string) error {
	if c == nil {
		return fmt.Errorf("logical task contract required")
	}
	cur := c.Status
	if cur == "" {
		cur = TaskStatusDraft
	}
	if next == cur {
		return nil
	}
	if !validTaskStatus(next) {
		return fmt.Errorf("logical task: illegal status %q", next)
	}
	if cur == TaskStatusAccepted || cur == TaskStatusSuperseded {
		return fmt.Errorf("logical task: status %q is final, cannot move to %q", cur, next)
	}
	if !statusTransitionAllowed(cur, next) {
		return fmt.Errorf("logical task: illegal transition %s -> %s", cur, next)
	}
	c.Status = next
	return nil
}

// statusTransitionAllowed 定义允许的迁移集合（保守：未知迁移一律拒绝）。
func statusTransitionAllowed(from, to string) bool {
	switch from {
	case TaskStatusDraft:
		return to == TaskStatusActive || to == TaskStatusBlocked || to == TaskStatusCancelled || to == TaskStatusAwaitingClarification
	case TaskStatusActive:
		switch to {
		case TaskStatusBlocked, TaskStatusAwaitingClarification, TaskStatusAwaitingVerification,
			TaskStatusVerified, TaskStatusDeliveredUnverified, TaskStatusFailed, TaskStatusCancelled, TaskStatusSuperseded:
			return true
		}
	case TaskStatusBlocked, TaskStatusAwaitingClarification:
		return to == TaskStatusActive || to == TaskStatusCancelled || to == TaskStatusFailed || to == TaskStatusSuperseded
	case TaskStatusAwaitingVerification:
		switch to {
		case TaskStatusVerified, TaskStatusDeliveredUnverified, TaskStatusFailed, TaskStatusCancelled, TaskStatusSuperseded, TaskStatusActive:
			return true
		}
	case TaskStatusVerified, TaskStatusDeliveredUnverified:
		return to == TaskStatusAccepted || to == TaskStatusSuperseded
	case TaskStatusFailed, TaskStatusCancelled:
		// 2026-11-19 验收 P0-4：失败/取消的任务不得直接进入 accepted——那会让
		// Evolver 把失败会话当成"用户已接受"而沉淀正面经验（I-LEARN-1 被绕过）。
		// 重做只能显式重新激活（→ active）后重新执行与重新验收，或直接废弃。
		return to == TaskStatusActive || to == TaskStatusSuperseded
	}
	return false
}

// --- 不变量继承（§3.3 保守策略，不额外调用 LLM） ---------------------------

// InvariantInheritance 继承结果：继承项 + 需用户确认项（不得静默丢弃）。
type InvariantInheritance struct {
	Inherited    []Invariant
	NeedsConfirm []Invariant
	Revoked      []Invariant
}

// revocationPatterns 是用户显式撤销句式（保守：只认明确否定）。
var revocationPatterns = []string{
	"撤销", "取消之前", "取消此前", "不要之前的", "不要之前", "别用之前的",
	"恢复原来", "恢复原样", "重来", "重新做", "回滚",
}

// looksLikeRevocation 判断用户输入是否包含显式撤销语义。
func looksLikeRevocation(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	for _, p := range revocationPatterns {
		if strings.Contains(t, p) {
			return true
		}
	}
	return false
}

// InheritInvariants 计算新任务从旧任务继承的不变量：
//   - 只继承 active；
//   - 无显式撤销语义；
//   - 目标与当前任务已解析的语义目标/路径重叠（同工作区文件即视为重叠）；
//   - 不重叠且无法判断相关性时进入 NeedsConfirm（保留约束并标记需确认）。
//
// 选择"重叠"而不是"同会话全部继承"：计划 §3.3 明确无关旧任务不得全部注入。
func InheritInvariants(prev *LogicalTaskContract, nextTargets []SemanticTarget, nextRules []ResourceRule, userInput string) InvariantInheritance {
	res := InvariantInheritance{}
	if prev == nil {
		return res
	}
	revokeAll := looksLikeRevocation(userInput)
	nextFiles := map[string]bool{}
	for _, t := range nextTargets {
		if t.File != "" {
			nextFiles[normalizeRelPath(t.File)] = true
		}
	}
	for _, r := range nextRules {
		if r.Kind == RuleKindPath || r.Kind == RuleKindGlob {
			if v := normalizeRelPath(r.Value); v != "" {
				nextFiles[v] = true
			}
		}
	}
	for _, inv := range prev.Invariants {
		if inv.Status != InvariantActive {
			continue
		}
		if revokeAll {
			inv.Status = InvariantRevoked
			res.Revoked = append(res.Revoked, inv)
			continue
		}
		if inv.Target.File != "" && nextFiles[normalizeRelPath(inv.Target.File)] {
			res.Inherited = append(res.Inherited, inv)
			continue
		}
		// 与当前任务已解析目标不重叠、或当前任务尚未解析目标：无法判断是否仍相关
		// → 保留约束并标记需确认，不得静默丢弃（§3.3 第 5 条）。需确认项不进入
		// "已生效约束"注入的正确性断言，渲染时显式标注，由模型/用户裁决。
		inv.NeedsConfirm = true
		res.NeedsConfirm = append(res.NeedsConfirm, inv)
	}
	return res
}

// --- 投影重建 -------------------------------------------------------------

// ApplyEvent 把一条事件应用到投影（纯函数；RebuildProjection 与增量更新共用）。
// 事件 payload 为合同 JSON（created/refined）或迁移载荷（其余）。
//
// 纪律（2026-11-19 再次验收 P0-2）：把合同快照与状态迁移分开处理——快照事件必须带
// 可解码的合同 JSON（空/坏 payload 是**坏事件**，显式报错而不是静默跳过），迁移事件
// 只改状态，不碰合同字段。这样“写入后立即重放”才能作为一致性校验使用。
func ApplyEvent(proj *LogicalTaskContract, ev LogicalTaskEvent) (*LogicalTaskContract, error) {
	switch ev.Kind {
	case LogicalEventCreated, LogicalEventRefined:
		if strings.TrimSpace(ev.Payload) == "" {
			return proj, fmt.Errorf("logical task: %s event %d has empty payload (contract snapshot required)",
				ev.Kind, ev.EventID)
		}
		var c LogicalTaskContract
		if err := json.Unmarshal([]byte(ev.Payload), &c); err != nil {
			return proj, fmt.Errorf("logical task: decode %s payload: %w", ev.Kind, err)
		}
		if c.LogicalTaskID == "" {
			c.LogicalTaskID = ev.LogicalTaskID
		}
		if c.SessionID == "" {
			c.SessionID = ev.SessionID
		}
		if c.Revision <= 0 {
			c.Revision = ev.Revision
		}
		if c.Status == "" {
			c.Status = TaskStatusActive
		}
		return &c, nil
	case LogicalEventSuperseded:
		if proj == nil {
			return nil, fmt.Errorf("logical task: supersede without projection")
		}
		proj.Status = TaskStatusSuperseded
		return proj, nil
	case LogicalEventRevoked:
		if proj == nil {
			return nil, fmt.Errorf("logical task: revoke without projection")
		}
		if ev.Payload != "" {
			var payload struct {
				InvariantIDs []string `json:"invariant_ids"`
			}
			if err := json.Unmarshal([]byte(ev.Payload), &payload); err != nil {
				return proj, fmt.Errorf("logical task: decode revoke payload: %w", err)
			}
			for _, id := range payload.InvariantIDs {
				RevokeInvariant(proj, id)
			}
		}
		return proj, nil
	case LogicalEventVerified:
		if proj == nil {
			return nil, fmt.Errorf("logical task: verify without projection")
		}
		proj.Status = TaskStatusVerified
		return proj, nil
	case LogicalEventAwaitingVerification:
		if proj == nil {
			return nil, fmt.Errorf("logical task: awaiting_verification without projection")
		}
		proj.Status = TaskStatusAwaitingVerification
		return proj, nil
	case LogicalEventUnverified:
		if proj == nil {
			return nil, fmt.Errorf("logical task: unverified without projection")
		}
		proj.Status = TaskStatusDeliveredUnverified
		return proj, nil
	case LogicalEventAccepted:
		if proj == nil {
			return nil, fmt.Errorf("logical task: accept without projection")
		}
		proj.Status = TaskStatusAccepted
		return proj, nil
	case LogicalEventRejected:
		if proj == nil {
			return nil, fmt.Errorf("logical task: reject without projection")
		}
		proj.Status = TaskStatusFailed
		return proj, nil
	case LogicalEventFailed:
		if proj == nil {
			return nil, fmt.Errorf("logical task: fail without projection")
		}
		proj.Status = TaskStatusFailed
		return proj, nil
	case LogicalEventCancelled:
		if proj == nil {
			return nil, fmt.Errorf("logical task: cancel without projection")
		}
		proj.Status = TaskStatusCancelled
		return proj, nil
	default:
		return proj, fmt.Errorf("logical task: unknown event kind %q", ev.Kind)
	}
}

// RebuildProjection 从事件流重建投影（最后一条 created/refined 为基准，后续迁移按序应用）。
// 只用于恢复/对账：投影失败必须显式报错，不能伪造状态。
func RebuildProjection(sessionID, taskID string, events []LogicalTaskEvent) (*LogicalTaskContract, error) {
	var proj *LogicalTaskContract
	for _, ev := range events {
		if taskID != "" && ev.LogicalTaskID != taskID {
			continue
		}
		if sessionID != "" && ev.SessionID != sessionID {
			continue
		}
		next, err := ApplyEvent(proj, ev)
		if err != nil {
			return proj, err
		}
		proj = next
	}
	return proj, nil
}

// RenderContractBlock 渲染注入上下文的【当前逻辑任务】块（不参与压缩，见 I-STATE-1）。
// 只含当前合同与活跃不变量；历史/被撤销项不注入。
//
// 预算语义（计划 §7.6 / 2026-11-19 验收 P1-4）：**按字段结构化装配**，绝不对整块做
// 字符串截断——Goal、WriteSet、ExcludedSet、active 不变量（含完整 ID）与纪律段是
// 安全关键信息，超出预算时只能压缩非安全字段（目标资源的展示细节/验收规则列表），
// 遍历顺序固定以保证同一合同渲染结果稳定。
func RenderContractBlock(c *LogicalTaskContract, maxRunes int) string {
	if c == nil {
		return ""
	}
	// 必留段（安全约束）：永不裁掉。
	var head strings.Builder
	fmt.Fprintf(&head, "【当前逻辑任务】id=%s rev=%d 状态=%s hash=%s\n", c.LogicalTaskID, c.Revision, c.Status, shortHash(c.ContentHash))
	if g := strings.TrimSpace(c.Goal); g != "" {
		fmt.Fprintf(&head, "目标：%s\n", g)
	}
	head.WriteString(renderWriteSection(c))
	if len(c.ExcludedSet) > 0 {
		fmt.Fprintf(&head, "禁止触碰：%s\n", renderRules(c.ExcludedSet))
	}
	head.WriteString(renderInvariantSection(c))

	// 可选段（展示细节）：分页渲染，逐条按剩余预算取舍（整条跳过，不截半行）。
	var optional []string
	if len(c.Targets) > 0 {
		optional = append(optional, renderTargetSection(c.Targets)...)
	}
	if len(c.Acceptance) > 0 {
		optional = append(optional, "验收规则："+renderAcceptanceLine(c.Acceptance))
	}

	discipline := "纪律：修改必须落在允许写入范围内；扩大范围必须先产生新合同记录（新 revision）；不得通过 RunCommand 绕过。"

	headStr := head.String()
	budget := maxRunes
	if budget <= 0 {
		// 无预算：全量渲染（调用方显式要求不限制）。
		var b strings.Builder
		b.WriteString(headStr)
		if len(optional) > 0 {
			b.WriteString(strings.Join(optional, "\n") + "\n")
		}
		b.WriteString(discipline)
		return b.String()
	}
	remaining := budget - runeLen(headStr) - runeLen(discipline) - 1
	var kept []string
	for _, line := range optional {
		need := runeLen(line) + 1
		if remaining < need {
			continue
		}
		kept = append(kept, line)
		remaining -= need
	}
	var omitted int
	for _, line := range optional {
		if !containsExact(kept, line) {
			omitted++
		}
	}
	var b strings.Builder
	b.WriteString(headStr)
	if len(kept) > 0 {
		b.WriteString(strings.Join(kept, "\n") + "\n")
	}
	if omitted > 0 {
		// 只提示"哪些展示细节没进预算"，绝不暗示安全约束被删。
		fmt.Fprintf(&b, "（另有 %d 条展示细节未入预算；安全约束与不变量已完整注入，权威内容见事件底账）\n", omitted)
	}
	b.WriteString(discipline)
	return b.String()
}

// renderWriteSection 允许写入段：空 WriteSet 必须显式告警（非"全部允许"）。
func renderWriteSection(c *LogicalTaskContract) string {
	if len(c.WriteSet) > 0 {
		return "允许写入：" + renderRules(c.WriteSet) + "\n"
	}
	return "允许写入：（未解析——生产写入将被拒绝，需先解析目标资源）\n"
}

// renderInvariantSection 活跃不变量段：ID 与期望值永不截断。
func renderInvariantSection(c *LogicalTaskContract) string {
	invs := c.ActiveInvariants()
	if len(invs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("活跃不变量（不得破坏，违反即验收失败）：\n")
	for _, inv := range invs {
		line := "- [" + inv.Kind + "] " + inv.ID
		if inv.Text != "" {
			line += "：" + inv.Text
		}
		if expected := compactJSON(inv.Expected); expected != "" && expected != "{}" {
			line += " 期望=" + expected
		}
		if inv.Target.File != "" {
			line += "（" + inv.Target.File
			if inv.Target.Kind != "" {
				line += " · " + inv.Target.Kind
			}
			line += "）"
		}
		if inv.NeedsConfirm {
			line += "【需确认是否仍适用】"
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// renderTargetSection 目标资源段：每条独立成行，便于按预算逐条取舍。
func renderTargetSection(targets []SemanticTarget) []string {
	lines := make([]string, 0, len(targets)+1)
	lines = append(lines, "目标资源：")
	for _, t := range targets {
		line := "- " + t.ID
		if t.Label != "" {
			line += "「" + t.Label + "」"
		}
		if t.File != "" {
			line += "（" + t.File
			if t.Kind != "" {
				line += " · " + t.Kind
			}
			line += "）"
		}
		if t.Anchor != "" {
			line += " 锚点=" + t.Anchor
		}
		lines = append(lines, line)
	}
	return lines
}

// renderAcceptanceLine 验收规则摘要（展示细节，可整行舍弃）。
func renderAcceptanceLine(rules []AcceptanceRule) string {
	parts := make([]string, 0, len(rules))
	for _, a := range rules {
		tag := a.Kind
		if a.Required {
			tag += "*"
		}
		parts = append(parts, tag)
	}
	return strings.Join(parts, " / ")
}

func runeLen(s string) int { return len([]rune(s)) }

func containsExact(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// compactJSON 把 JSON 压成一行（不换行、不缩进），空/无效返回空串。
func compactJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return ""
	}
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(data)
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

func renderRules(rules []ResourceRule) string {
	parts := make([]string, 0, len(rules))
	for _, r := range rules {
		parts = append(parts, r.Kind+":"+r.Value)
	}
	return strings.Join(parts, "；")
}

// ---------------------------------------------------------------------------
// 版本化模块契约与阻塞问答（2026-11-24 WP2，原 module_contract.go 合并至此）
// ---------------------------------------------------------------------------

// module_contract.go 版本化模块契约与阻塞问答（2026-11-24 改造方案 §4.2/§4.3/§7，WP2）。
//
// 背景：现有 Contract 偏符号/DOM/脚本/签名静态检查，无法证明"请求响应、Cookie、鉴权、
// 按钮链路"一致；问答也只存在进程内，重启后已读未答状态丢失。本文件定义：
//
//   - ModuleContract：不可变 revision 的跨模块契约（端点/动作绑定/参与方确认）；
//   - ContractQuestion：阻塞问答的持久化状态（提问 revision、答复 revision、解决/超时/升级）；
//   - ContractService：expected-revision CAS 变更、旧 revision 回复隔离、阻塞问题查询。
//
// 纪律（§7）：
//   - 单方不得改约：变更必须带 expected_revision，不匹配即拒绝并返回当前版本；
//   - 旧回复只归档：答复的 revision 与当前 revision 不一致时不解决当前问题；
//   - 未解决的阻塞问题不能让依赖任务静默进入完成（调用方按 OpenBlocking 判定）；
//   - 记录带 owner（硬约定）；事件只追加。

// 契约状态（§5.1）。
const (
	ContractStatusDraft               = "draft"
	ContractStatusAligning            = "aligning"
	ContractStatusAligned             = "aligned"
	ContractStatusFrozen              = "frozen"
	ContractStatusIntegrating         = "integrating"
	ContractStatusVerified            = "verified"
	ContractStatusDeliveredUnverified = "delivered_unverified"
	ContractStatusRevised             = "revised"
)

// 契约事件类型（append-only）。
const (
	ContractEventProposed    = "module.contract.proposed"
	ContractEventAlign       = "module.contract.alignment_requested"
	ContractEventAligned     = "module.contract.aligned"
	ContractEventFrozen      = "module.contract.frozen"
	ContractEventRevised     = "module.contract.revised"
	ContractEventVerified    = "module.contract.verified"
	ContractEventQuestionAsk = "contract.question.asked"
	ContractEventQuestionRep = "contract.question.replied"
	ContractEventQuestionTO  = "contract.question.timed_out"
	ContractEventQuestionEsc = "contract.question.escalated"
	ContractEventQuestionRes = "contract.question.resolved"
	ContractEventQuestionStl = "contract.question.stale"
)

// 对齐时点（§4.3）。
const (
	AlignBeforeImplementation = "before_implementation"
	AlignOnContractChange     = "on_contract_change"
	AlignBeforeIntegration    = "before_integration"
)

// 阻塞问题状态。
const (
	QuestionOpen       = "open"
	QuestionAnswered   = "answered"
	QuestionTimedOut   = "timed_out"
	QuestionEscalated  = "escalated"
	QuestionResolved   = "resolved"
	QuestionStaleReply = "stale_archived"
)

// 契约错误（调用方按类型分支）。
var (
	ErrContractRevisionStale = errors.New("contract revision stale")
	ErrContractNotAligned    = errors.New("contract not aligned")
	ErrContractQuestionOpen  = errors.New("blocking contract question unresolved")
)

// ContractEndpoint 端点契约：方法/路径/schema/鉴权/Cookie/代理/传输。
type ContractEndpoint struct {
	Name string `json:"name"`
	// Method + Path 是真实路由（前端代理与后端路由的对应关系写在 Proxy）。
	Method string `json:"method"`
	Path   string `json:"path"`
	// RequestSchema / ResponseSchema 必须是机器可比较的结构（内联 JSON Schema 或
	// 可定位的 schema 文件路径），散文描述一律拒收（§4.2）。
	RequestSchema  string `json:"request_schema"`
	ResponseSchema string `json:"response_schema"`
	// SuccessExample / ErrorExamples 真实响应样例（可为 JSON 文本）。
	SuccessExample string   `json:"success_example,omitempty"`
	ErrorExamples  []string `json:"error_examples,omitempty"`
	ErrorCodes     []string `json:"error_codes,omitempty"`
	// Auth 鉴权来源、刷新/过期行为、未登录响应。
	Auth string `json:"auth,omitempty"`
	// Cookie 名称、作用域、SameSite、Secure、HttpOnly、跨域要求（不记录真实 Cookie 值）。
	Cookie string `json:"cookie,omitempty"`
	// Proxy 前端开发代理与后端真实路由的对应关系。
	Proxy string `json:"proxy,omitempty"`
	// UploadField 上传字段名；DownloadURLField 下载 URL 字段名；DownloadTTLSeconds 过期时间。
	UploadField        string `json:"upload_field,omitempty"`
	DownloadURLField   string `json:"download_url_field,omitempty"`
	DownloadTTLSeconds int    `json:"download_ttl_seconds,omitempty"`
}

// ContractActionBinding UI 动作到端点的绑定（按钮链路的完成门依据）。
type ContractActionBinding struct {
	UIActionID       string   `json:"ui_action_id"`
	ComponentOwner   string   `json:"component_owner,omitempty"`
	EndpointNames    []string `json:"endpoint_names,omitempty"`
	LoadingBehavior  string   `json:"loading_behavior,omitempty"`
	SuccessBehavior  string   `json:"success_behavior,omitempty"`
	FailureBehavior  string   `json:"failure_behavior,omitempty"`
	ExpectedEvidence []string `json:"expected_evidence,omitempty"`
}

// ContractParticipant 契约参与方与确认状态。
type ContractParticipant struct {
	AgentID  string `json:"agent_id"`
	Role     string `json:"role,omitempty"`
	ModuleID string `json:"module_id,omitempty"`
	// Required 必须确认（未确认不得进入 aligned）。
	Required bool `json:"required"`
	// AlignedRevision 已确认的 revision（0=未确认）。
	AlignedRevision uint64    `json:"aligned_revision,omitempty"`
	AlignedAt       time.Time `json:"aligned_at,omitempty"`
}

// ModuleContract 一个模块的跨模块契约（某 revision 的不可变快照）。
type ModuleContract struct {
	Owner        string                  `json:"owner"`
	SessionID    string                  `json:"session_id"`
	ContractID   string                  `json:"contract_id"`
	ModuleID     string                  `json:"module_id"`
	Revision     uint64                  `json:"revision"`
	Status       string                  `json:"status"`
	Participants []ContractParticipant   `json:"participants,omitempty"`
	Endpoints    []ContractEndpoint      `json:"endpoints,omitempty"`
	Actions      []ContractActionBinding `json:"actions,omitempty"`
	CreatedBy    string                  `json:"created_by,omitempty"`
	CreatedAt    time.Time               `json:"created_at,omitempty"`
	UpdatedAt    time.Time               `json:"updated_at,omitempty"`
	ContentHash  string                  `json:"content_hash,omitempty"`
}

// ContractEvent append-only 契约事件。
type ContractEvent struct {
	EventID     int64     `json:"event_id,omitempty"`
	Owner       string    `json:"owner"`
	SessionID   string    `json:"session_id"`
	ContractID  string    `json:"contract_id"`
	Revision    uint64    `json:"revision"`
	Kind        string    `json:"kind"`
	Payload     string    `json:"payload,omitempty"`
	Idempotency string    `json:"idempotency_key,omitempty"`
	CreatedAt   time.Time `json:"created_at,omitempty"`
}

// ContractQuestion 阻塞问答（持久化状态，重启可恢复）。
type ContractQuestion struct {
	Owner      string `json:"owner"`
	SessionID  string `json:"session_id"`
	ContractID string `json:"contract_id"`
	ModuleID   string `json:"module_id,omitempty"`
	// Revision 是提问时的契约 revision（答复必须解决同一 revision）。
	Revision         uint64    `json:"revision"`
	Topic            string    `json:"topic"`
	Blocking         bool      `json:"blocking"`
	RequiredAt       string    `json:"required_at,omitempty"`
	State            string    `json:"state"`
	AskedBy          string    `json:"asked_by"`
	AskedTo          string    `json:"asked_to"`
	MessageID        string    `json:"message_id,omitempty"`
	ThreadID         string    `json:"thread_id,omitempty"`
	AskedAt          time.Time `json:"asked_at,omitempty"`
	UpdatedAt        time.Time `json:"updated_at,omitempty"`
	ResolvedRevision uint64    `json:"resolved_revision,omitempty"`
	Answer           string    `json:"answer,omitempty"`
	// EscalatedTo / EscalatedAt 超时升级去向（不无限等待，也不静默放行）。
	EscalatedTo string `json:"escalated_to,omitempty"`
}

// ModuleContractStore 契约与问答的持久化接口（内存实现供测试，PG 实现在 store 包）。
type ModuleContractStore interface {
	LoadContract(ctx context.Context, sessionID, contractID string) (*ModuleContract, error)
	SaveContract(ctx context.Context, c *ModuleContract) error
	AppendContractEvent(ctx context.Context, ev ContractEvent) error
	SaveQuestion(ctx context.Context, q *ContractQuestion) error
	LoadQuestion(ctx context.Context, sessionID, messageID string) (*ContractQuestion, error)
	ListQuestions(ctx context.Context, sessionID string) ([]*ContractQuestion, error)
}

// ContractService 契约变更与问答的唯一权威。
type ContractService struct {
	store ModuleContractStore
	now   func() time.Time
	mu    sync.Mutex // 串行化同一进程内的 revision CAS
}

// NewContractService 构造服务；store 为 nil 时退化为内存（测试/未接 DB）。
func NewContractService(store ModuleContractStore) *ContractService {
	if store == nil {
		store = NewMemoryContractStore()
	}
	return &ContractService{store: store, now: time.Now}
}

// Store 返回底层存储（诊断/查询端点用）。
func (s *ContractService) Store() ModuleContractStore { return s.store }

// NormalizeContract 规范化契约（幂等；同输入同 hash）。
func NormalizeModuleContract(c *ModuleContract) error {
	if c == nil {
		return fmt.Errorf("module contract required")
	}
	c.ContractID = strings.TrimSpace(c.ContractID)
	c.SessionID = strings.TrimSpace(c.SessionID)
	c.ModuleID = strings.TrimSpace(c.ModuleID)
	c.Status = strings.TrimSpace(c.Status)
	if c.ContractID == "" || c.SessionID == "" || c.ModuleID == "" {
		return fmt.Errorf("module contract: contract_id/session_id/module_id required")
	}
	if c.Revision == 0 {
		c.Revision = 1
	}
	if c.Status == "" {
		c.Status = ContractStatusDraft
	}
	for i := range c.Endpoints {
		e := &c.Endpoints[i]
		e.Name = strings.TrimSpace(e.Name)
		e.Method = strings.ToUpper(strings.TrimSpace(e.Method))
		e.Path = strings.TrimSpace(e.Path)
		e.ErrorCodes = dedupeStrings(parseCommaList(e.ErrorCodes))
	}
	for i := range c.Actions {
		a := &c.Actions[i]
		a.UIActionID = strings.TrimSpace(a.UIActionID)
		a.EndpointNames = dedupeStrings(a.EndpointNames)
	}
	for i := range c.Participants {
		p := &c.Participants[i]
		p.AgentID = strings.TrimSpace(p.AgentID)
	}
	raw, err := json.Marshal(struct {
		ModuleID  string                  `json:"m"`
		Endpoints []ContractEndpoint      `json:"e"`
		Actions   []ContractActionBinding `json:"a"`
	}{c.ModuleID, c.Endpoints, c.Actions})
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	c.ContentHash = hex.EncodeToString(sum[:])
	return nil
}

// ValidateContract 校验契约可执行性：端点必须有方法/路径与机器可比较 schema。
func ValidateModuleContract(c *ModuleContract) error {
	if c == nil {
		return fmt.Errorf("module contract required")
	}
	if len(c.Endpoints) == 0 && len(c.Actions) == 0 {
		return fmt.Errorf("module contract: endpoints 或 actions 至少一项（没有可校验的接口/动作不能叫契约）")
	}
	for i, e := range c.Endpoints {
		if e.Method == "" || e.Path == "" {
			return fmt.Errorf("endpoints[%d] %q: method/path required", i, e.Name)
		}
		if !isStructuredSchema(e.RequestSchema) {
			return fmt.Errorf("endpoints[%d] %q: request_schema 不是机器可比较的结构（内联 JSON Schema 或 schema 文件路径），散文描述不算契约", i, e.Name)
		}
		if !isStructuredSchema(e.ResponseSchema) {
			return fmt.Errorf("endpoints[%d] %q: response_schema 不是机器可比较的结构（内联 JSON Schema 或 schema 文件路径）", i, e.Name)
		}
	}
	for i, a := range c.Actions {
		if a.UIActionID == "" {
			return fmt.Errorf("actions[%d]: ui_action_id required", i)
		}
	}
	return nil
}

// isStructuredSchema 判定 schema 是否机器可比较：以内联 JSON（{ 或 [）或
// .json/.yaml/.yml 文件路径开头；纯散文（"返回正常数据"）拒收。
func isStructuredSchema(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
		return true
	}
	lt := strings.ToLower(t)
	for _, ext := range []string{".json", ".yaml", ".yml", ".schema"} {
		if strings.HasSuffix(lt, ext) || strings.Contains(lt, ext+"#") {
			return true
		}
	}
	return false
}

// Propose 以 compare-and-swap 语义提交契约变更（§7.3）：
// expectedRevision 不匹配 → 拒绝并返回当前版本（不覆盖别人的修改）。
func (s *ContractService) Propose(ctx context.Context, c *ModuleContract, expectedRevision uint64, actor string) (*ModuleContract, error) {
	if s == nil {
		return nil, fmt.Errorf("contract service disabled")
	}
	if err := NormalizeModuleContract(c); err != nil {
		return nil, err
	}
	if err := ValidateModuleContract(c); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.store.LoadContract(ctx, c.SessionID, c.ContractID)
	if err != nil {
		return nil, err
	}
	if cur == nil {
		if expectedRevision != 0 {
			return nil, fmt.Errorf("%w: 契约不存在，expected_revision=%d", ErrContractRevisionStale, expectedRevision)
		}
		c.Revision = 1
		c.Status = ContractStatusDraft
		c.CreatedBy = actor
		c.CreatedAt = s.now()
		c.UpdatedAt = c.CreatedAt
		if err := s.store.SaveContract(ctx, c); err != nil {
			return nil, err
		}
		_ = s.store.AppendContractEvent(ctx, ContractEvent{
			SessionID: c.SessionID, ContractID: c.ContractID, Revision: c.Revision,
			Kind: ContractEventProposed, Payload: c.ContentHash, Idempotency: c.ContractID + "@r1",
		})
		return c, nil
	}
	if expectedRevision != cur.Revision {
		return nil, fmt.Errorf("%w: expected_revision=%d，当前=%d（请先对齐当前版本再提交）", ErrContractRevisionStale, expectedRevision, cur.Revision)
	}
	// revision 不可原地覆盖：递增 + 旧确认失效（参与方必须重新确认新版本）。
	c.Revision = cur.Revision + 1
	c.CreatedAt = cur.CreatedAt
	c.CreatedBy = cur.CreatedBy
	c.UpdatedAt = s.now()
	c.Status = ContractStatusRevised
	for i := range c.Participants {
		c.Participants[i].AlignedRevision = 0
		c.Participants[i].AlignedAt = time.Time{}
	}
	if err := s.store.SaveContract(ctx, c); err != nil {
		return nil, err
	}
	_ = s.store.AppendContractEvent(ctx, ContractEvent{
		SessionID: c.SessionID, ContractID: c.ContractID, Revision: c.Revision,
		Kind: ContractEventRevised, Payload: c.ContentHash, Idempotency: fmt.Sprintf("%s@r%d", c.ContractID, c.Revision),
	})
	return c, nil
}

// Align 记录一个参与方对当前 revision 的确认；全部必需参与方确认后进入 aligned。
func (s *ContractService) Align(ctx context.Context, sessionID, contractID, agentID string) (*ModuleContract, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.store.LoadContract(ctx, sessionID, contractID)
	if err != nil {
		return nil, err
	}
	if cur == nil {
		return nil, fmt.Errorf("contract %s not found", contractID)
	}
	now := s.now()
	found := false
	allRequired := true
	for i := range cur.Participants {
		p := &cur.Participants[i]
		if p.AgentID == agentID {
			p.AlignedRevision = cur.Revision
			p.AlignedAt = now
			found = true
		}
		if p.Required && p.AlignedRevision != cur.Revision {
			allRequired = false
		}
	}
	if !found {
		return nil, fmt.Errorf("agent %s 不是契约 %s 的参与方", agentID, contractID)
	}
	if allRequired {
		cur.Status = ContractStatusAligned
	} else if cur.Status != ContractStatusAligned {
		cur.Status = ContractStatusAligning
	}
	cur.UpdatedAt = now
	if err := s.store.SaveContract(ctx, cur); err != nil {
		return nil, err
	}
	_ = s.store.AppendContractEvent(ctx, ContractEvent{
		SessionID: sessionID, ContractID: contractID, Revision: cur.Revision,
		Kind: ContractEventAligned, Payload: agentID,
		Idempotency: fmt.Sprintf("%s@r%d:%s", contractID, cur.Revision, agentID),
	})
	return cur, nil
}

// AskQuestion 持久化一个契约阻塞问题（request/escalate 发送时调用）。
//
// 同一个待答问题（同 contract/revision/topic）重复发送只刷新更新时间，不重复开单。
func (s *ContractService) AskQuestion(ctx context.Context, q *ContractQuestion) (*ContractQuestion, error) {
	if q == nil || strings.TrimSpace(q.ContractID) == "" {
		return nil, fmt.Errorf("contract question: contract_id required")
	}
	q.ContractID = strings.TrimSpace(q.ContractID)
	q.SessionID = strings.TrimSpace(q.SessionID)
	q.Topic = strings.TrimSpace(q.Topic)
	q.State = QuestionOpen
	if q.RequiredAt == "" {
		q.RequiredAt = AlignBeforeImplementation
	}
	q.AskedAt = s.now()
	q.UpdatedAt = q.AskedAt
	if err := s.store.SaveQuestion(ctx, q); err != nil {
		return nil, err
	}
	_ = s.store.AppendContractEvent(ctx, ContractEvent{
		SessionID: q.SessionID, ContractID: q.ContractID, Revision: q.Revision,
		Kind: ContractEventQuestionAsk, Payload: q.Topic, Idempotency: questionKey(q),
	})
	return q, nil
}

// AnswerQuestion 处理一次答复（reply 到达时调用）：
//   - 答复 revision 与提问 revision 不一致 → stale_archived（不解决当前问题，只归档）；
//   - 一致 → answered；blocking=false 的问题可直接 resolved。
func (s *ContractService) AnswerQuestion(ctx context.Context, sessionID, messageID string, answeredRevision uint64, answer string) (*ContractQuestion, string, error) {
	q, err := s.store.LoadQuestion(ctx, sessionID, messageID)
	if err != nil || q == nil {
		return nil, "", fmt.Errorf("contract question not found: message=%s", messageID)
	}
	if answeredRevision == 0 {
		// 回复必须带它解决的 ContractRevision（§4.3）：缺版本号的答复只提示，
		// 不解决当前问题——否则"不知道基于哪版"的答复会把新问题误销账。
		return q, "missing_revision", nil
	}
	if q.Revision != 0 && answeredRevision != q.Revision {
		// 旧 revision 回复只归档：问题状态保持不变（仍 open），否则 OpenBlocking
		// 会以为问题已被处理而放行依赖任务——这违反"旧回复不得解决新版本问题"。
		// 归档事实只进 append-only 事件底账（可查、可审计），不改投影状态。
		_ = s.store.AppendContractEvent(ctx, ContractEvent{
			SessionID: sessionID, ContractID: q.ContractID, Revision: q.Revision,
			Kind: ContractEventQuestionStl, Payload: fmt.Sprintf("answered_revision=%d current=%d answer=%s", answeredRevision, q.Revision, truncateText(answer, 200)),
			Idempotency: questionKey(q) + fmt.Sprintf(":stale:r%d:%d", answeredRevision, s.now().UnixNano()),
		})
		return q, QuestionStaleReply, nil
	}
	q.ResolvedRevision = answeredRevision
	q.Answer = truncateText(answer, 2000)
	q.UpdatedAt = s.now()
	if q.Blocking {
		q.State = QuestionAnswered
	} else {
		q.State = QuestionResolved
	}
	if err := s.store.SaveQuestion(ctx, q); err != nil {
		return nil, "", err
	}
	_ = s.store.AppendContractEvent(ctx, ContractEvent{
		SessionID: sessionID, ContractID: q.ContractID, Revision: q.Revision,
		Kind: ContractEventQuestionRes, Payload: q.State, Idempotency: questionKey(q) + ":reply",
	})
	return q, q.State, nil
}

// ResolveAnswered 把已答复的阻塞问题标记为 resolved（主责确认答复可用后）。
func (s *ContractService) ResolveAnswered(ctx context.Context, sessionID, messageID string) (*ContractQuestion, error) {
	q, err := s.store.LoadQuestion(ctx, sessionID, messageID)
	if err != nil || q == nil {
		return nil, fmt.Errorf("contract question not found: message=%s", messageID)
	}
	if q.State != QuestionAnswered && q.State != QuestionOpen {
		return q, nil
	}
	q.State = QuestionResolved
	q.UpdatedAt = s.now()
	if err := s.store.SaveQuestion(ctx, q); err != nil {
		return nil, err
	}
	return q, nil
}

// TimeoutQuestion 超时升级（不自动通过、也不无限等待）：状态落 timed_out/escalated。
func (s *ContractService) TimeoutQuestion(ctx context.Context, sessionID, messageID, escalatedTo string) (*ContractQuestion, error) {
	q, err := s.store.LoadQuestion(ctx, sessionID, messageID)
	if err != nil || q == nil {
		return nil, fmt.Errorf("contract question not found: message=%s", messageID)
	}
	if q.State != QuestionOpen {
		return q, nil
	}
	q.State = QuestionTimedOut
	if strings.TrimSpace(escalatedTo) != "" {
		q.State = QuestionEscalated
		q.EscalatedTo = escalatedTo
	}
	q.UpdatedAt = s.now()
	if err := s.store.SaveQuestion(ctx, q); err != nil {
		return nil, err
	}
	kind := ContractEventQuestionTO
	if q.State == QuestionEscalated {
		kind = ContractEventQuestionEsc
	}
	_ = s.store.AppendContractEvent(ctx, ContractEvent{
		SessionID: sessionID, ContractID: q.ContractID, Revision: q.Revision,
		Kind: kind, Payload: q.State, Idempotency: questionKey(q) + ":timeout",
	})
	return q, nil
}

// OpenBlocking 返回会话内仍未解决的阻塞问题（验收/完成门据此判 blocked_contract）。
func (s *ContractService) OpenBlocking(ctx context.Context, sessionID string) ([]*ContractQuestion, error) {
	qs, err := s.store.ListQuestions(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]*ContractQuestion, 0, len(qs))
	for _, q := range qs {
		if !q.Blocking {
			continue
		}
		// answered 仍需主责确认（ResolveAnswered）后才解除阻塞：回复本身不等于
		// 对齐完成，不能让依赖任务靠"有人回了话"静默进入完成（§4.3）。
		switch q.State {
		case QuestionOpen, QuestionAnswered, QuestionTimedOut, QuestionEscalated:
			out = append(out, q)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].AskedAt.Before(out[j].AskedAt) })
	return out, nil
}

// Current 读取当前契约（不存在返回 nil）。
func (s *ContractService) Current(ctx context.Context, sessionID, contractID string) (*ModuleContract, error) {
	return s.store.LoadContract(ctx, sessionID, contractID)
}

func questionKey(q *ContractQuestion) string {
	return fmt.Sprintf("%s|%s|r%d|%s", q.SessionID, q.ContractID, q.Revision, q.MessageID)
}

func parseCommaList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		for _, part := range strings.Split(s, ",") {
			if t := strings.TrimSpace(part); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

func truncateText(s string, max int) string {
	if max <= 0 || len([]rune(s)) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max]) + "…"
}

// ---------------------------------------------------------------------------
// MemoryContractStore：默认内存实现（单元测试 / 未接 DB）
// ---------------------------------------------------------------------------

// MemoryContractStore 内存契约/问题/事件存储。
type MemoryContractStore struct {
	mu        sync.Mutex
	contracts map[string]*ModuleContract
	questions map[string]*ContractQuestion
	events    []ContractEvent
}

// NewMemoryContractStore 构造内存存储。
func NewMemoryContractStore() *MemoryContractStore {
	return &MemoryContractStore{contracts: map[string]*ModuleContract{}, questions: map[string]*ContractQuestion{}}
}

func contractKey(sessionID, contractID string) string { return sessionID + "|" + contractID }

// LoadContract 读取契约副本。
func (m *MemoryContractStore) LoadContract(_ context.Context, sessionID, contractID string) (*ModuleContract, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.contracts[contractKey(sessionID, contractID)]
	if !ok {
		return nil, nil
	}
	cp := *c
	cp.Participants = append([]ContractParticipant(nil), c.Participants...)
	cp.Endpoints = append([]ContractEndpoint(nil), c.Endpoints...)
	cp.Actions = append([]ContractActionBinding(nil), c.Actions...)
	return &cp, nil
}

// SaveContract 覆盖写契约投影。
func (m *MemoryContractStore) SaveContract(_ context.Context, c *ModuleContract) error {
	if c == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *c
	m.contracts[contractKey(c.SessionID, c.ContractID)] = &cp
	return nil
}

// AppendContractEvent 追加契约事件。
func (m *MemoryContractStore) AppendContractEvent(_ context.Context, ev ContractEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ev.EventID = int64(len(m.events) + 1)
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now()
	}
	m.events = append(m.events, ev)
	return nil
}

// SaveQuestion 保存问题状态（按 question key = session|message_id）。
func (m *MemoryContractStore) SaveQuestion(_ context.Context, q *ContractQuestion) error {
	if q == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := q.SessionID + "|" + q.MessageID
	if q.MessageID == "" {
		// 未带消息 ID（提问先落库、消息落库后回填）：用契约+主题+revision 做键。
		key = fmt.Sprintf("%s|%s|%d|%s", q.SessionID, q.ContractID, q.Revision, q.Topic)
	}
	cp := *q
	m.questions[key] = &cp
	return nil
}

// LoadQuestion 按 (session, message_id) 读取问题。
func (m *MemoryContractStore) LoadQuestion(_ context.Context, sessionID, messageID string) (*ContractQuestion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q, ok := m.questions[sessionID+"|"+messageID]
	if !ok {
		return nil, nil
	}
	cp := *q
	return &cp, nil
}

// ListQuestions 列出会话内问题。
func (m *MemoryContractStore) ListQuestions(_ context.Context, sessionID string) ([]*ContractQuestion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*ContractQuestion, 0, len(m.questions))
	for _, q := range m.questions {
		if q.SessionID != sessionID {
			continue
		}
		cp := *q
		out = append(out, &cp)
	}
	return out, nil
}

// Events 读取全部事件（测试用）。
func (m *MemoryContractStore) Events() []ContractEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ContractEvent, len(m.events))
	copy(out, m.events)
	return out
}
