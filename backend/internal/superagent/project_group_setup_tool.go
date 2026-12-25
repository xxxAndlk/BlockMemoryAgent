package superagent

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
)

// ProjectGroupSetupBackend setup_project_group 的后端（bootstrap 实现）。
type ProjectGroupSetupBackend interface {
	// Setup 建项目群、配齐通用专家与 Lead、写初始群公告并启动 Lead 拆活。返回 group_id。
	Setup(ctx context.Context, sessionID, name, goal, workDir string, expertRoles []string, extraPrompt string) (groupID string, leadBotID string, err error)
	// Status 返回项目群当前摘要（供路由尾部纪律块渲染）。
	Status(ctx context.Context, sessionID string) string
}

type setupProjectGroupTool struct{ backend ProjectGroupSetupBackend }

func (t *setupProjectGroupTool) Name() string { return "setup_project_group" }

func (t *setupProjectGroupTool) Aliases() []string { return nil }

func (t *setupProjectGroupTool) Description() string {
	return "【项目群自治模式·建群入口】为当前项目建一个微信群式协作群：拉入可跨项目复用的领域专家 Bot，" +
		"并任命一位项目负责人（Lead）负责拆单、派工、组织群讨论与验收裁决。" +
		"调用后你的职责即退到观察与答疑：群里的派工/返工/验收由 Lead 和专家在群里直接完成，不要自己逐张派单。" +
		"参数：name=群名（如「保卫萝卜复刻项目组」）；goal=项目目标与用户核心验收要求；" +
		"work_dir=项目共享工作目录；expert_roles=需要的领域岗位数组（推荐填：游戏开发工程师、美术工程师、测试验收工程师 等通用岗位名，不要带项目编号）；" +
		"extra_prompt=给 Lead 的补充项目背景（可空）。"
}

func (t *setupProjectGroupTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"name":         {Type: "string", Description: "项目群名称"},
			"goal":         {Type: "string", Description: "项目总目标与验收要求"},
			"work_dir":     {Type: "string", Description: "共享项目工作目录（绝对路径）"},
			"expert_roles": {Type: "array", Items: &jsonschema.Schema{Type: "string"}, Description: "岗位名数组，如 [\"游戏开发工程师\",\"美术工程师\",\"测试验收工程师\"]"},
			"extra_prompt": {Type: "string", Description: "给项目负责人的补充要求（可空）"},
		},
		Required: []string{"name", "goal"},
	}
}

func (t *setupProjectGroupTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if t.backend == nil {
		return failResult(t.Name(), fmt.Errorf("项目群运行时未接线"))
	}
	name := strings.TrimSpace(argString(args, "name"))
	goal := strings.TrimSpace(argString(args, "goal"))
	if name == "" || goal == "" {
		return rejectResult(t.Name(), "name 和 goal 都不能为空")
	}
	sid := tool.SessionIDFromContext(ctx)
	if sid == "" {
		return rejectResult(t.Name(), "缺少会话上下文")
	}
	roles := argStringSlice(args, "expert_roles")
	gid, leadID, err := t.backend.Setup(ctx, sid, name, goal, argString(args, "work_dir"), roles, argString(args, "extra_prompt"))
	if err != nil {
		return failResult(t.Name(), err)
	}
	return okJSON(t.Name(), map[string]any{
		"group_id": gid, "lead_bot_id": leadID,
		"next": "项目群已建好，项目负责人已收到启动通知，会在群里自行拆活派给专家。请你调 report_to_user 用一句话告诉用户「已拉好项目群，由 XX 负责推进」，然后结束本轮。之后只在两种情况行动：①用户发新消息（用 group_speak 转达到群里）；②收到群里的 escalate_to_router 求助（先 ask_user 问用户，再把答复 group_speak 发回群里并恢复相关暂停工单）。",
	})
}

// ProjectGroupSetupTool 构造 setup_project_group 工具。
func ProjectGroupSetupTool(b ProjectGroupSetupBackend) tool.Tool {
	return &setupProjectGroupTool{backend: b}
}
