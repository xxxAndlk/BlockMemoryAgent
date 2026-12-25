// worker_tool.go create_worker / create_group：路由用来"造人"和"拉群"的工具（S1 + S5）。
//
// 为什么单独一个文件而不是塞进 tickets_tool.go：这个工具改的是**名册与目录**，
// 不是工单状态机。混进 tickets_tool 会让那文件同时承担"工单生命周期"与
// "Worker 生命周期"两件事，后面 S6 的常驻任务再往里加就彻底糊了。
//
// 边界纪律（与 Router 的定位一致）：
//   - Router 只能"造人"与"建群"，**不能**改已有 Worker 的工具面（那是用户在花名册里
//     的显式动作，Router 代劳等于让模型自己给自己扩权）；
//   - 建出来的 Worker 仍然受 bot.ForbiddenTool 约束 —— 派发类工具一律拒绝，
//     否则 Router 可以通过造一个带 call_sub_agent 的 Worker 绕过"Worker 不派兵"。
package superagent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	"github.com/blockmemory/agent/backend/internal/store"
)

// WorkerToolDeps create_worker 的依赖。
//
// 全部用窄函数注入而非直接持有 store：这个工具只做四件事（校验 slug、算路径、
// 建目录、登记/建 Bot），窄接口让"它能干什么"在类型上就成立。
type WorkerToolDeps struct {
	Owner string
	// WorkersRoot Worker 目录专用区（bootstrap 用 resolveWorkersRoot 解析后注入）。
	// 空 = 未接线，create_worker 在 needs_workdir=true 时明确报错而不是瞎建。
	WorkersRoot string
	// BotLookup 查某个 Bot 是否已存在。
	BotLookup func(ctx context.Context, botID string) (store.BotRow, bool, error)
	// BotFindByName 按名字找同 owner 下已有的 Bot（同名复用，防重复建）。
	// nil = 不做同名检查（测试路径）。
	BotFindByName func(ctx context.Context, name string) (store.BotRow, bool, error)
	// BotCreate 新建 Bot（已存在时由调用方决定是否更新）。
	BotCreate func(ctx context.Context, spec bot.BotSpec) error
	// DirUpsert 登记 Worker 目录（worker_dirs 表，幂等）。
	DirUpsert func(ctx context.Context, row store.WorkerDirRow) (*store.WorkerDirRow, error)
	// GroupCreate 建协作群并拉成员（S5 用；S1 只占用工具位，nil 时工具明确报未接线）。
	GroupCreate func(ctx context.Context, in GroupDraft) (string, error)
	// IsFreshLoopSession 判定会话是否为纯净循环会话：该模式下禁止 bot_id/同名复用，
	// 且 Worker 工作目录统一为共享项目目录（保证下一轮全新 Bot 接着盘上代码干活）。
	IsFreshLoopSession FreshLoopSessionChecker
	// FreshLoopWorkDir 纯净循环共享项目目录（bootstrap 按会话工作目录取值）。
	FreshLoopWorkDir func(ctx context.Context, sessionID string) string
}

// GroupDraft 建群草稿。
type GroupDraft struct {
	Name    string
	Reason  string
	BotIDs  []string
	Tickets []string
	WorkDir string
}

// projectSlugPattern 合法 slug：小写字母、数字、点、下划线、连字符。
//
// 刻意不接受大写与空格：目录名要能在 Windows/Linux 之间搬，也要能直接拼进 URL
// 和命令行。中文项目名由调用方转成拼音/英文 slug（这个工具不做音译——猜错不如让
// 模型给一个明确的 slug）。
var projectSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// --- create_worker ------------------------------------------------------

type createWorkerTool struct{ deps *WorkerToolDeps }

func (t *createWorkerTool) Name() string      { return "create_worker" }
func (t *createWorkerTool) Aliases() []string { return []string{"create_bot"} }

func (t *createWorkerTool) Description() string {
	return "造一个 Worker（或确认已有的）。只在现有花名册里确实没有合适的人时调用——" +
		"先 list_bots 看一眼，能复用就不要新建。参数：bot_id=复用已有 Bot（可空）；" +
		"name=名字（新建时必填）；duties=职责（做什么/做到什么程度/不碰什么，新建时必填）；" +
		"tools=工具面（Bot 工具名数组，不能含 call_sub_agent 等派发工具）；" +
		"needs_workdir=要不要给它在专用区建工作目录（true 时必须给 project_slug）；" +
		"project_slug=目录名（小写字母/数字/点/下划线/连字符，最多 64 字符）。" +
		"返回 work_dir；不建目录时返回空串（这个 Worker 只做不碰文件的活）。"
}

func (t *createWorkerTool) InputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"bot_id":        {Type: "string", Description: "复用已有 Bot 的 id（可空）"},
			"name":          {Type: "string", Description: "名字，如「后端工程师」「微信群监听」"},
			"duties":        {Type: "string", Description: "职责：做什么 / 做到什么程度 / 不碰什么"},
			"tools":         {Type: "array", Items: &jsonschema.Schema{Type: "string"}, Description: "工具名列表（不含派发工具）"},
			"needs_workdir": {Type: "boolean", Description: "是否在专用区建工作目录（默认 false）"},
			"project_slug":  {Type: "string", Description: "目录名 slug（needs_workdir=true 时必填）"},
			"model_id":      {Type: "string", Description: "模型 id（可空=跟随全局默认）"},
			"thinking":      {Type: "string", Description: "思考强度 off|low|medium|high（纯净循环默认 medium）"},
		},
		Required: []string{},
	}
}

func (t *createWorkerTool) Execute(ctx context.Context, args map[string]any) *tool.Result {
	if t.deps == nil {
		return failResult(t.Name(), fmt.Errorf("create_worker 未接线"))
	}
	botID := argString(args, "bot_id")
	name := argString(args, "name")
	duties := argString(args, "duties")
	toolList := argStringSlice(args, "tools")
	needsWorkDir := argBool(args, "needs_workdir")
	slug := argString(args, "project_slug")

	freshSid := ""
	if t.deps.IsFreshLoopSession != nil {
		if sid := tool.SessionIDFromContext(ctx); sid != "" && t.deps.IsFreshLoopSession(ctx, sid) {
			freshSid = sid
		}
	}
	if freshSid != "" && botID != "" {
		return rejectResult(t.Name(), "纯净循环禁止通过 bot_id 复用已有 Bot：每个 Bot 只能用一轮。请去掉 bot_id 重新 create_worker 造一个全新的。")
	}

	// ---- 1. 复用已有 Bot ----
	var row store.BotRow
	var exists bool
	if botID != "" {
		if t.deps.BotLookup == nil {
			return failResult(t.Name(), fmt.Errorf("create_worker: Bot 查询未接线"))
		}
		existing, ok, err := t.deps.BotLookup(ctx, botID)
		if err != nil {
			return failResult(t.Name(), fmt.Errorf("查 Bot %s 失败: %w", botID, err))
		}
		row, exists = existing, ok
		if !exists {
			return rejectResult(t.Name(), fmt.Sprintf("没有 id 为 %s 的 Bot：要么换一个 id 新建（不传 bot_id），要么先用 list_bots 查现成的", botID))
		}
	}

	// ---- 1b. 同名复用：不给同一个人建第二张身份证 ----
	//
	// 2026-12-07 事故：当时 create_worker 建的 Bot 派工必失败（unknown role），
	// 模型的反应是"没建成，再来一次"——最后花名册里躺了 4 个同名的
	// 「AI事件调研助手」。根因已修，但**重试本身是合理行为**（网络抖动、Bot
	// 建到一半失败），所以还得防重复落库：同一 owner 下同名视为同一个 Worker，
	// 直接复用并把 bot_id 告诉模型，让它用现成的。
	//
	// 只在"没指定 bot_id"时生效：显式给了 id 说明调用方知道自己在要哪个。
	if freshSid == "" && !exists && botID == "" && name != "" && t.deps.BotFindByName != nil {
		same, ok, err := t.deps.BotFindByName(ctx, name)
		if err == nil && ok {
			return okJSON(t.Name(), map[string]any{
				"bot_id":       same.ID,
				"name":         same.Name,
				"work_dir":     "",
				"project_key":  "",
				"reused":       true,
				"reuse_reason": fmt.Sprintf("同名的 Worker 已经存在（%s），直接用它，不要重复建", same.ID),
			})
		}
	}

	// ---- 2. 新建路径的校验 ----
	if !exists {
		if name == "" {
			return rejectResult(t.Name(), "name 不能为空：给这个 Worker 起个能让人看懂的名字")
		}
		if duties == "" {
			return rejectResult(t.Name(), "duties 不能为空：写清它做什么 / 做到什么程度 / 不碰什么。职责为空会让它在长循环里漂移成什么都干")
		}
		if botID == "" {
			botID = newWorkerBotID()
		}
		// 纯净循环：tools 未填或空时直接用默认工程工具面，避免模型漏填/编错工具名。
		if len(toolList) == 0 && freshSid != "" {
			toolList = bot.DefaultTools()
		}
		if len(toolList) == 0 {
			return rejectResult(t.Name(), "tools 不能为空：给这个 Worker 指定它干活要用的工具（如 ReadFile/WriteFile/RunCommand；"+
				"监听类任务用 ask_user/send_message 这类不碰文件的）。纯净循环下留空自动用默认工程工具面。")
		}
		// 派发工具硬拒：Router 不能通过造人绕过“Worker 不派兵”。
		for _, name := range toolList {
			if bot.ForbiddenTool(name) {
				return rejectResult(t.Name(), fmt.Sprintf("工具 %s 不能给 Worker：Worker 不派兵（工单是唯一执行单元）。拆活由你用 split_ticket 做", name))
			}
		}
		// **send_message 强制池**（2026-12-07 修）：Worker 碰到能力边界时必须有通道
		// 把缺口上报给路由。模型写 tools 时不会想到这项（它只想着“干活要什么工具”），
		// 结果实测就是：被派去做需要联网的调研 → 发现自己没联网工具 → 只能在自己
		// 终答里写一句“我做不了” → 路由看工单是“已完成”，用户看到一份“查不到”的报告，
		// 没人知道真正原因是“派错了人”。
		//
		// 这是平台上的一条硬需求（不是可选能力），所以在这直接补上，不靠模型自觉。
		toolList = ensureTool(toolList, "send_message")
	}

	// ---- 3. 目录 ----
	workDir := ""
	if freshSid != "" {
		// 纯净循环：所有轮次的 Bot 接力开发同一个项目目录，代码与文档是盘上共享成果，
		// 记忆则完全不共享。绝不建 <bot_id>/<slug> 私有目录（那会让下一轮看不到代码）。
		needsWorkDir = false
		if t.deps.FreshLoopWorkDir != nil {
			workDir = strings.TrimSpace(t.deps.FreshLoopWorkDir(ctx, freshSid))
		}
	} else if needsWorkDir {
		if t.deps.WorkersRoot == "" {
			return failResult(t.Name(), fmt.Errorf("create_worker: workers_root 未配置（agent.workers_root），不能建目录"))
		}
		if slug == "" {
			return rejectResult(t.Name(), "needs_workdir=true 时必须给 project_slug（目录名，小写字母开头，只含 a-z 0-9 . _ -）")
		}
		if !projectSlugPattern.MatchString(slug) {
			return rejectResult(t.Name(), fmt.Sprintf("project_slug %q 不合法：只能用小写字母、数字、点、下划线、连字符，且以字母或数字开头，最长 64 字符（不能有 .. / \\ 或盘符）", slug))
		}
		// <workers_root>/<bot_id>/<project_slug>/
		dir := filepath.Join(t.deps.WorkersRoot, sanitizePathSegment(botID), slug)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return failResult(t.Name(), fmt.Errorf("建工作目录 %s 失败: %w", dir, err))
		}
		workDir = dir
	}

	// ---- 4. 落 Bot ----
	if !exists {
		if t.deps.BotCreate == nil {
			return failResult(t.Name(), fmt.Errorf("create_worker: Bot 写入未接线"))
		}
		modelID := argString(args, "model_id")
		if modelID == "" {
			modelID = bot.ModelAuto
		}
		thinking := argString(args, "thinking")
		if thinking == "" && modelID == bot.ModelAuto {
			// 纯净循环默认 medium 思考：domain 默认 high 会让每个简单修改都想很久。
			thinking = "medium"
		}
		spec := bot.BotSpec{
			ID: botID, Owner: t.deps.Owner, Name: name, Duties: duties,
			Description: shortDescription(duties),
			Tools:       toolList,
			Enabled:     true,
			ModelID:     modelID,
			Thinking:    thinking,
		}
		if err := spec.Validate(); err != nil {
			return rejectResult(t.Name(), err.Error())
		}
		if err := t.deps.BotCreate(ctx, spec); err != nil {
			return failResult(t.Name(), fmt.Errorf("建 Bot 失败: %w", err))
		}
		row = store.BotRow{ID: spec.ID, Name: spec.Name}
	}

	// ---- 5. 登记目录 ----
	projectKey := ""
	if workDir != "" {
		projectKey = store.NormalizeProjectKey(workDir)
		if t.deps.DirUpsert != nil {
			if _, err := t.deps.DirUpsert(ctx, store.WorkerDirRow{
				Owner: t.deps.Owner, BotID: botID,
				ProjectKey: projectKey, WorkDir: workDir,
			}); err != nil {
				return failResult(t.Name(), fmt.Errorf("登记工作目录失败: %w", err))
			}
		}
	}

	reused := exists
	return okJSON(t.Name(), map[string]any{
		"bot_id":      botID,
		"name":        row.Name,
		"work_dir":    workDir,
		"project_key": projectKey,
		"reused":      reused,
	})
}

// newWorkerBotID 生成 bot_<12 hex>。与 server 包的 newBotID 同规则，但那条在
// server 包内不导出，且 control 面不该 import 适配层（依赖方向）。
func newWorkerBotID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("bot_%d", time.Now().UnixNano())
	}
	return "bot_" + hex.EncodeToString(b[:])
}

// sanitizePathSegment 清洗路径段：bot_id 可能带冒号（bot:xxx 运行时形）或斜杠，
// 直接拼进路径会逃出专用区。只保留安全字符。
func sanitizePathSegment(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_':
			b.WriteRune(r)
		default:
			// 含 '.' 也归到这里：`.` 本身无害，但 ".." 与 "." 是路径穿越的原料。
			// 统一换成 '_' 比"保留点再裁首尾"更容易推理——后者会把 ".." 变成空串，
			// 让清洗结果依赖输入里的点出现在什么位置。
			b.WriteByte('_')
		}
	}
	out := b.String()
	// 不裁首尾下划线：裁剪会让 ".." / "../evil" 这类输入产生难以预期的结果
	//（前导下划线被吃掉，剩余部分看起来像个正常名字）。只判"完全无有效字符"。
	if strings.Trim(out, "_") == "" {
		out = "worker"
	}
	return out
}

// argStringSlice 取字符串数组参数。
func argStringSlice(args map[string]any, key string) []string {
	v, ok := args[key]
	if !ok || v == nil {
		return nil
	}
	switch arr := v.(type) {
	case []string:
		return arr
	case []any:
		out := make([]string, 0, len(arr))
		for _, it := range arr {
			if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	return nil
}

// shortDescription 从职责首行取一句话描述（供 list_bots / 名册展示）。
func shortDescription(duties string) string {
	s := strings.TrimSpace(duties)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	r := []rune(s)
	if len(r) > 80 {
		s = string(r[:80])
	}
	return s
}

// ensureTool 确保工具面里有 name（不重复追加）。
func ensureTool(list []string, name string) []string {
	for _, s := range list {
		if s == name {
			return list
		}
	}
	return append(list, name)
}

// argBool 取布尔参数（容忍字符串 "true"）。
func argBool(args map[string]any, key string) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	switch b := v.(type) {
	case bool:
		return b
	case string:
		return strings.EqualFold(strings.TrimSpace(b), "true")
	}
	return false
}

// WorkerTools 返回本批的 Worker 管理工具。
func WorkerTools(d *WorkerToolDeps) []tool.Tool {
	return []tool.Tool{&createWorkerTool{deps: d}}
}
