package superagent

// project_group.go 「项目群自治」模式（可复用领域专家 Bot + 微信群式协作，2026-12-26）。
//
// 用户诉求（2026-12-26 第二轮）：
//  1. 通用领域专家 Bot（如「游戏开发工程师」「美术工程师」）跨项目复用，不要每轮都新建再销毁；
//  2. Bot 之间的沟通在项目群聊里发生（像微信群），而不是事事都经过路由转达；
//  3. @ 对应目标 / @全体成员：被 @ 的必须回复，没被 @ 的也能看见群消息并选择性回复；
//  4. 每个项目有一个项目负责人（Lead）与任务校验（Lead 或独立验收专家做验收裁决）；
//  5. 预防多想：讨论设轮数上限，未确认的问题先群内讨论，群内解决不了交给路由去问用户；
//     期间未确认的问题只暂停相关任务（discussing 只读硬门），其他可进行的任务照常推进；
//     确认结论后恢复继续。
//
// 与纯净循环（fresh_loop）的关系：
//   - 纯净循环（loop_mode=fresh）保持不变：一 Bot 一轮、交付即退役、记忆零继承；
//   - 项目群自治（group_mode=project）写在 tickets.mandate JSONB 里，零迁移；
//     专家 Bot 复用同一身份与热驻槽记忆，项目经验靠项目简报 + 群聊记录传递；
//     名册行长期保留（跨项目复用），绝不自动退役。

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
)

const (
	// GroupModeKey mandate JSON 中协作模式的键。
	GroupModeKey = "group_mode"
	// GroupModeProject 项目群自治模式取值。
	GroupModeProject = "project"
	// GroupLeadBotKey mandate 中记录该项目群 Lead Bot id 的键。
	GroupLeadBotKey = "lead_bot_id"
	// GroupAcceptorKey 项目群中标记「独立验收单」的键（交付后供 Lead 裁决开发单）。
	GroupAcceptorKey = "group_acceptor"
	// GroupLeadRoleName 内置项目负责人角色提示词中使用的身份标识。
	GroupLeadRoleName = "project_lead"
)

// ProjectGroupMandate 构造项目群工单 mandate JSON。
func ProjectGroupMandate(leadBotID string, acceptor bool) string {
	m := map[string]any{
		GroupModeKey: GroupModeProject,
	}
	if strings.TrimSpace(leadBotID) != "" {
		m[GroupLeadBotKey] = strings.TrimSpace(leadBotID)
	}
	if acceptor {
		m[GroupAcceptorKey] = "true"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// ProjectGroupLeadOf 从 mandate 读 Lead bot id。
func ProjectGroupLeadOf(tk *store.TicketRow) string {
	if tk == nil || len(tk.Mandate) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(tk.Mandate, &m); err != nil {
		return ""
	}
	s, _ := m[GroupLeadBotKey].(string)
	return strings.TrimSpace(s)
}

// IsProjectGroupTicket 判断工单是否属于项目群自治模式。
func IsProjectGroupTicket(tk *store.TicketRow) bool {
	if tk == nil || len(tk.Mandate) == 0 {
		return false
	}
	var m map[string]any
	if err := json.Unmarshal(tk.Mandate, &m); err != nil {
		return false
	}
	return strings.TrimSpace(strVal(m[GroupModeKey])) == GroupModeProject
}

// IsGroupAcceptorTicket 项目群里的独立验收单（交付后不自动 done，由 Lead 验收裁决）。
func IsGroupAcceptorTicket(tk *store.TicketRow) bool {
	if tk == nil || len(tk.Mandate) == 0 {
		return false
	}
	var m map[string]any
	if err := json.Unmarshal(tk.Mandate, &m); err != nil {
		return false
	}
	return strVal(m[GroupAcceptorKey]) == "true"
}

func strVal(v any) string {
	s, _ := v.(string)
	return s
}

// ProjectGroupRoomLookup 供工具与 Lead 身份校验使用。
type ProjectGroupRoomLookup func(ctx context.Context, groupID string) (*store.ProjectChatRoomRow, error)

// IsProjectGroupSessionChecker 判断会话是否启用了项目群自治模式。
type ProjectGroupSessionChecker func(ctx context.Context, sessionID string) bool

// callerBotID 从工具上下文解析调用者对应的 Bot ID（运行时角色 ID 形如 bot:<bot_id>）。
func callerBotID(ctx context.Context) string {
	rid := strings.TrimSpace(tool.RoleIDFromContext(ctx))
	if strings.HasPrefix(rid, "bot:") {
		return strings.TrimPrefix(rid, "bot:")
	}
	return ""
}

// isLeadCaller 判断当前工具调用者是否有权验收/裁决该工单：本会话路由本人，或工单所属群的 Lead Bot。
func (d *TicketToolDeps) isLeadCaller(ctx context.Context, row *store.TicketRow) bool {
	if row == nil {
		return false
	}
	if tool.RoleIDFromContext(ctx) == RouterRoleID || tool.RoleIDFromContext(ctx) == "meta" || tool.RoleIDFromContext(ctx) == "bot_router" {
		return true
	}
	cb := callerBotID(ctx)
	if cb == "" {
		return false
	}
	if lead := ProjectGroupLeadOf(row); lead != "" && lead == cb {
		return true
	}
	if d.ProjectGroupLeadLookup != nil && row.GroupID != "" {
		if lid, err := d.ProjectGroupLeadLookup(ctx, row.GroupID); err == nil && lid == cb {
			return true
		}
	}
	return false
}

// ProjectGroupSlotKey 计算项目群专家的热驻槽键（唯一来源，executor 与群回话共用）：
// 形如 bot_3d81e644d51b@a1b2c3d4（< 32 字符，不触发 agent_events.agent_id VARCHAR(64) 超长）。
// 键含 workDir 规范化哈希：同一专家在同一项目目录跨工单复用同一热驻实例（记忆连续）；
// 换到另一个项目目录则启用新的项目专属槽（不带入上个项目的上下文）。
func ProjectGroupSlotKey(botID, workDir string) string {
	wd := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(workDir), "\\", "/"))
	wd = strings.TrimRight(wd, "/")
	sum := sha1.Sum([]byte(wd))
	return botID + "@" + hex.EncodeToString(sum[:4])
}
