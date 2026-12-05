// group_tool.go create_group：路由为多 Worker 协作拉群（S4/S5，2026-12-06）。
//
// 群的定位变了：以前是"项目边界"（建单前置），现在是**协作房间**。所以这个工具
// 只做一件事——把几个已经存在的 Worker 放进一个房间里，让它们能互相发消息。
//
// 为什么必须由路由建群、Worker 不能自己建：
// 群决定了谁能给谁发消息（可见性），Worker 若能自己建群就等于能自己扩权。
// 路由是唯一能决定"谁和谁需要协作"的角色——它知道整张任务图。
package superagent

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
)

// GroupToolDeps create_group 的依赖。
type GroupToolDeps struct {
	Owner string
	// CreateGroup 建群并拉成员，返回群 id。nil = 未接线（工具明确报错）。
	CreateGroup func(ctx context.Context, draft GroupDraft) (string, error)
	// AppendRoomNote 往新群里投一条"为什么有这个群"（可选）。
	AppendRoomNote func(ctx context.Context, groupID, text string) error
	// GroupID 显式绑定的群（单测用）。生产留空，从 ctx 取（协作群套协作群时会出现）。
	GroupID string
}

// --- create_group -------------------------------------------------------

type createGroupTool struct{ deps *GroupToolDeps }

func (t *createGroupTool) Name() string      { return "create_group" }
func (t *createGroupTool) Aliases() []string { return []string{"create_team_room"} }

func (t *createGroupTool) Description() string {
	return "拉一个协作群：多个 Worker 要互相通气才能完成同一个目标时用。" +
		"单人任务不要建群（群不是项目边界，只是房间）。" +
		"参数：name=群名（一句话说清这是什么活，如「登录限流 + 前端提示」）；" +
		"reason=为什么需要协作（进群首条消息，用户能看懂）；" +
		"bot_ids=参与的 Worker id 数组（至少 2 个）；ticket_ids=关联的工单 id 数组（可空）。"
}

func (t *createGroupTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"name":       {Type: "string", Description: "群名：一句话说清这是什么活"},
			"reason":     {Type: "string", Description: "为什么需要协作（进群首条消息）"},
			"bot_ids":    {Type: "array", Items: &jsonschema.Schema{Type: "string"}, Description: "参与的 Worker id（至少 2 个）"},
			"ticket_ids": {Type: "array", Items: &jsonschema.Schema{Type: "string"}, Description: "关联的工单 id（可空）"},
			"work_dir":   {Type: "string", Description: "协作产出目录（可空=不限定）"},
		},
		Required: []string{"name", "bot_ids"},
	}
}

func (t *createGroupTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if t.deps == nil || t.deps.CreateGroup == nil {
		return failResult(t.Name(), fmt.Errorf("create_group 未接线"))
	}
	name := argString(args, "name")
	if name == "" {
		return rejectResult(t.Name(), "name 不能为空：给这个群起一个能让人看懂的名字（如「登录限流 + 前端提示」）")
	}
	botIDs := argStringSlice(args, "bot_ids")
	// 一人不叫协作：一个 Worker 单独干活的房间没有任何价值，只会多一个用户看不懂的入口。
	if len(botIDs) < 2 {
		return rejectResult(t.Name(), fmt.Sprintf(
			"bot_ids 至少要有 2 个（当前 %d 个）。只有一个人干活时不要建群——直接把工单派给他就行；"+
				"群只在多个 Worker 需要互相通气时才建", len(botIDs)))
	}
	// 去重（模型常常重复填同一个人）。
	seen := map[string]bool{}
	uniq := botIDs[:0]
	for _, id := range botIDs {
		if !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	if len(uniq) < 2 {
		return rejectResult(t.Name(), "bot_ids 去重后只剩 1 个人——群至少要有 2 个不同的 Worker")
	}

	draft := GroupDraft{
		Name:    name,
		Reason:  argString(args, "reason"),
		BotIDs:  uniq,
		Tickets: argStringSlice(args, "ticket_ids"),
		WorkDir: argString(args, "work_dir"),
	}
	groupID, err := t.deps.CreateGroup(ctx, draft)
	if err != nil {
		return failResult(t.Name(), fmt.Errorf("建协作群失败: %w", err))
	}
	// 进群首条消息（best-effort）：用户点进群要能看懂为什么有这个群。
	// 失败不回滚建群——群已经建好了，少一条说明不影响它能不能用。
	if reason := strings.TrimSpace(draft.Reason); reason != "" && t.deps.AppendRoomNote != nil {
		_ = t.deps.AppendRoomNote(ctx, groupID, reason)
	}
	return okJSON(t.Name(), map[string]any{
		"group_id": groupID,
		"name":     name,
		"members":  len(uniq),
	})
}

// GroupTools 返回本批的协作群工具。
func GroupTools(d *GroupToolDeps) []tool.Tool {
	return []tool.Tool{&createGroupTool{deps: d}}
}
