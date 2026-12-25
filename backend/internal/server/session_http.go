package server

import (
	"context"        // 请求上下文
	"mime/multipart" // 文件附件上传（multipart 请求解析）
	"net/http"       // HTTP 状态码
	"os"             // work_dir 目录存在性校验
	"path/filepath"  // work_dir 转绝对路径
	"strconv"        // 审计事件分页参数解析
	"strings"        // 合并门 action 归一化
	"time"           // 消息时间戳

	"github.com/gin-gonic/gin" // Gin Web 框架

	"github.com/blockmemory/agent/backend/internal/agent" // Agent 门面
	"github.com/blockmemory/agent/backend/internal/domain/tool"
)

// HandleCreateSession 处理 POST /api/sessions。
// 职责：解析目标文本，调用 Agent 创建会话，返回会话快照。
// workDirAbs 校验并规范化 work_dir 参数（创建会话 / 修改会话目录 / 项目偏好三个入口
// 共用同一规则，避免三份副本各自漂移）：空串返回 ("", true)，语义为"回落进程默认目录"；
// 非空转绝对路径，不存在或非目录时写 400 响应并返回 ok=false。
func workDirAbs(c *gin.Context, dir string) (string, bool) {
	if dir == "" {
		return "", true
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		c.String(http.StatusBadRequest, "work_dir 无效")
		return "", false
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		c.String(http.StatusBadRequest, "work_dir 不存在或不是目录")
		return "", false
	}
	return abs, true
}

func (m *SessionManager) HandleCreateSession(c *gin.Context) {
	freshLoop := false
	projectGroup := false
	// 解析请求体（双模式，2026-10-14 文件附件）：images 可选（首条消息粘贴/上传的图片，
	// 与 /message 同规则限流）；videos 可选（首条消息粘贴的视频文件路径，服务端抽帧后走
	// 图片链路）；work_dir 可选（每会话工作目录，绝对/相对均转绝对）；
	// gear 可选（TODO #14 新会话页选档）：显式指定初始执行档位，非法枚举 400。
	// 带文件附件时以 multipart/form-data 提交（goal/work_dir/gear/thinking 为文本字段、
	// images/plugins 为 JSON 字符串字段、files 为文件 part），文件落盘到目标工作目录的
	// .bma/uploads/ 并把引用文本拼进 goal；不带文件保持 JSON 请求体原样。
	var (
		goal      string
		wireImgs  []agent.WireImage
		wireVids  []agent.WireVideo
		workDir   string
		gear      string
		thinking  string
		model     string
		plugins   []string
		skills    []string
		directive *agent.DirectiveSpec
		files     []*multipart.FileHeader
		// 会话归属（2026-12-04，batch B1）：kind=session 用途标记（目前只有
		// superagent_home）；group_id=总管入口绑定的群；bot_id=私聊会话的 Bot（批次 E）。
		kind    string
		groupID string
		botID   string
	)
	if isMultipartRequest(c) {
		form, ok := parseMultipartForm(c)
		if !ok {
			return
		}
		defer form.RemoveAll()
		goal = formValue(form, "goal")
		workDir = formValue(form, "work_dir")
		gear = formValue(form, "gear")
		thinking = formValue(form, "thinking")
		model = formValue(form, "model_id")
		kind = formValue(form, "kind")
		groupID = formValue(form, "group_id")
		botID = formValue(form, "bot_id")
		freshLoop = formValue(form, "fresh_loop") == "true"
		projectGroup = formValue(form, "project_group") == "true"
		var err error
		if wireImgs, err = parseMultipartImages(formValue(form, "images")); err != nil {
			c.String(http.StatusBadRequest, "%s", err.Error())
			return
		}
		if plugins, err = parseMultipartStrings(formValue(form, "plugins")); err != nil {
			c.String(http.StatusBadRequest, "%s", err.Error())
			return
		}
		if skills, err = parseMultipartStrings(formValue(form, "skills")); err != nil {
			c.String(http.StatusBadRequest, "%s", err.Error())
			return
		}
		if directive, err = parseMultipartDirective(formValue(form, "directive")); err != nil {
			c.String(http.StatusBadRequest, "%s", err.Error())
			return
		}
		files = form.File["files"]
	} else {
		req, err := DecodeBody[struct {
			Goal     string            `json:"goal"`
			Images   []agent.WireImage `json:"images,omitempty"`
			Videos   []agent.WireVideo `json:"videos,omitempty"`
			WorkDir  string            `json:"work_dir,omitempty"`
			Gear     string            `json:"gear,omitempty"`
			Thinking string            `json:"thinking,omitempty"`
			// Model 会话级模型覆盖（2026-10-19，models.json 条目 ID）：空=跟随全局角色绑定。
			// 创建路径从宽：条目不存在由 agent 层丢弃并记事件，不阻断建会话。
			Model string `json:"model_id,omitempty"`
			// Plugins 会话级指定插件（KIMI 式插件选择）：创建时勾选，无效 ID 由 agent 层
			// 丢弃并记事件（创建路径从宽，不阻断建会话）。
			Plugins []string `json:"plugins,omitempty"`
			// Skills 会话级指定技能（技能选择器）：创建时勾选，无效名称由 agent 层
			// 丢弃并记事件（创建路径从宽，不阻断建会话）。
			Skills []string `json:"skills,omitempty"`
			// Directive 指令模式（goal 目标 / loop 循环，2026-10-18）：非 nil 创建即生效，
			// objective 缺省回落为 goal 文本（agent 层处理）。
			Directive *agent.DirectiveSpec `json:"directive,omitempty"`
			// 会话归属（2026-12-04，batch B1）：kind 目前只有 superagent_home；
			// group_id 为群 ID（群必须已存在）；bot_id 为私聊会话的 Bot（批次 E）。
			Kind         string `json:"kind,omitempty"`
			GroupID      string `json:"group_id,omitempty"`
			BotID        string `json:"bot_id,omitempty"`
			FreshLoop    bool   `json:"fresh_loop,omitempty"`
			ProjectGroup bool   `json:"project_group,omitempty"`
		}](c.Request)
		if err != nil {
			c.String(http.StatusBadRequest, "请求体无效")
			return
		}
		goal, wireImgs, wireVids = req.Goal, req.Images, req.Videos
		workDir, gear, thinking, plugins = req.WorkDir, req.Gear, req.Thinking, req.Plugins
		model, directive, skills = req.Model, req.Directive, req.Skills
		kind, groupID, botID, freshLoop = req.Kind, req.GroupID, req.BotID, req.FreshLoop
		projectGroup = req.ProjectGroup
	}
	// 目标必填：纯文字创建必须带 goal；只带文件附件时 goal 可空（引用行拼入后即非空）。
	if goal == "" && len(files) == 0 {
		c.String(http.StatusBadRequest, "目标 (goal) 不能为空")
		return
	}
	if gear != "" && !tool.ValidGear(gear) {
		c.String(http.StatusBadRequest, "gear 非法（want fast|daily|cluster）")
		return
	}
	if !tool.ValidThinking(thinking) {
		c.String(http.StatusBadRequest, "thinking 非法（want off|low|medium|high，或留空跟随角色默认）")
		return
	}
	// 会话用途枚举（batch B1 → S4 改定）：认 router_home（路由入口）与存量
	// superagent_home（读侧归一）；未知 kind 直接 400，否则拼错一个字母就得到一个
	// "普通会话"却以为自己是路由。
	//
	// **不再要求 group_id**（S4，2026-12-06）：路由是默认入口，用户第一句话就该能
	// 落地。群降级为协作房间之后，"先建群再说话"正是这次架构改造要消掉的那道门槛。
	// 这层曾经是 S4 的漏网处：内核（CreateSession）已经放开，HTTP 层还在要求群，
	// 于是前端提交永远 400 —— 只有真机跑一遍才看得见。
	if kind != "" && kind != agent.KindSuperagentHome && kind != agent.KindRouterHome {
		c.String(http.StatusBadRequest, "kind 非法（仅支持 router_home / superagent_home，或留空）")
		return
	}
	// work_dir 校验：转绝对路径，不存在或非目录直接 400（在到达 agent 前拦截）。
	abs, ok := workDirAbs(c, workDir)
	if !ok {
		return
	}
	// 用户图片限流（与 /message、TUI 粘贴侧同规则）：超限直接 400。
	images, err := agent.ParseWireImages(wireImgs)
	if err != nil {
		c.String(http.StatusBadRequest, "%s", err.Error())
		return
	}
	// 用户视频限流：扩展名白名单/文件存在/大小上限，超限直接 400。
	videos, err := agent.ParseWireVideos(wireVids, 0)
	if err != nil {
		c.String(http.StatusBadRequest, "%s", err.Error())
		return
	}

	// 文件附件落盘（2026-10-14）：目标目录 = 显式 work_dir（已校验转绝对），为空回落
	// 进程默认目录（与创建后会话的生效工作目录同口径）。引用文本拼进 goal（内容持久载体）。
	var atts []agent.WireAttachment
	if len(files) > 0 {
		upDir := abs
		if upDir == "" {
			wdProvider, ok := m.agent.(defaultWorkDirProvider)
			if !ok {
				c.String(http.StatusNotImplemented, "文件上传未接线")
				return
			}
			if upDir = wdProvider.DefaultWorkDir(); upDir == "" {
				c.String(http.StatusInternalServerError, "默认工作目录不可用")
				return
			}
		}
		atts, err = saveUploadedFiles(upDir, files)
		if err != nil {
			c.String(http.StatusBadRequest, "%s", err.Error())
			return
		}
		goal = agent.AppendAttachmentRefs(goal, atts)
	}

	// 调用 Agent 创建会话（images/videos 经 firstTurnImages 注入首轮 runCtx 后一次性消费；
	// Attachments 仅透传首条 user_message 事件的 detail_json，引用文本已在 goal 里；
	// Directive 指令模式创建即生效，落库失败退化为普通模式并记事件——不阻断建会话）。
	session, err := m.agent.CreateSession(c.Request.Context(), agent.CreateRequest{Goal: goal, Images: images, Videos: videos, Attachments: atts, WorkDir: abs, Gear: gear, Thinking: thinking, Model: model, PinnedPlugins: plugins, PinnedSkills: skills, Directive: directive, Kind: kind, GroupID: groupID, BotID: botID, FreshLoop: freshLoop, ProjectGroup: projectGroup})
	if err != nil {
		c.String(http.StatusInternalServerError, "%s", err.Error())
		return
	}

	c.JSON(http.StatusOK, ToServerSession(session))
}

// HandleGetSession 处理 GET /api/sessions/{id}。
// 职责：按 ID 返回会话快照。
func (m *SessionManager) HandleGetSession(c *gin.Context) {
	id := c.Param("id")

	session, err := m.agent.Get(c.Request.Context(), id)
	if err != nil {
		msg, code := agentErrorStatus(err)
		c.String(code, "%s", msg)
		return
	}

	c.JSON(http.StatusOK, ToServerSession(session))
}

// 会话列表的条数边界：默认 200（历史行为），上限 1000（防误配置一次拉爆内存/带宽）。
const (
	listSessionsDefaultLimit = 200
	listSessionsMaxLimit     = 1000
)

// sessionSummary 是会话列表的轻量线型：只带列表页需要的字段。
// 全量线型（server.Session）带 events/messages，实测 200 条 ≈ 14MB（单条最高 7.7MB），
// 整包下发会把首屏拖慢并把前端内存顶起来；详情/监控页走 GET /sessions/{id} 取全量。
type sessionSummary struct {
	ID        string     `json:"id"`
	Goal      string     `json:"goal"`
	Title     string     `json:"title,omitempty"` // 会话短标题（2026-11-26）；空=未生成（前端回落 goal）
	Status    string     `json:"status"`
	Result    string     `json:"result,omitempty"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	WorkDir   string     `json:"work_dir,omitempty"`
	TempDir   string     `json:"temp_dir,omitempty"`
	Gear      string     `json:"gear,omitempty"`
	Thinking  string     `json:"thinking,omitempty"`
	TrustMode string     `json:"trust_mode,omitempty"`
	// 会话归属（2026-12-04，批次 C2）：群页据此认领「这个群的群会话」，不必另存映射。
	Kind    string `json:"kind,omitempty"`
	GroupID string `json:"group_id,omitempty"`
	BotID   string `json:"bot_id,omitempty"`
}

// toSessionSummary 把会话 DTO 投影成列表摘要（EndedAt 零值表示未结束，不下发）。
func toSessionSummary(s *agent.Session) sessionSummary {
	sum := sessionSummary{
		ID:        s.ID,
		Goal:      s.Goal,
		Title:     s.Title,
		Status:    s.Status,
		Result:    s.Result,
		StartedAt: s.StartedAt,
		WorkDir:   s.WorkDir,
		TempDir:   s.TempDir,
		Gear:      s.Gear,
		Thinking:  s.Thinking,
		TrustMode: s.TrustMode,
		Kind:      s.Kind,
		GroupID:   s.GroupID,
		BotID:     s.BotID,
	}
	if !s.EndedAt.IsZero() {
		end := s.EndedAt
		sum.EndedAt = &end
	}
	return sum
}

// HandleListSessions 处理 GET /api/sessions。
// 职责：列出会话摘要，按开始时间降序。?limit= 控制条数（默认 200，上限 1000）。
// 注意：agent.List 内部对 PG 历史有 200 条默认上限（defaultSessionListLimit），
// 前端要全量口径的计数/分页时必须显式放大 limit，否则数字落在被截断的子集上
// （表现为"删掉十几条但总数纹丝不动"）。
func (m *SessionManager) HandleListSessions(c *gin.Context) {
	limit := listSessionsDefaultLimit
	if q := c.Query("limit"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			limit = min(n, listSessionsMaxLimit)
		}
	}
	sessions, err := m.agent.List(c.Request.Context(), agent.Filter{Limit: limit})
	if err != nil {
		c.String(http.StatusInternalServerError, "%s", err.Error())
		return
	}

	all := make([]sessionSummary, 0, len(sessions))
	for _, s := range sessions {
		all = append(all, toSessionSummary(s))
	}

	c.JSON(http.StatusOK, all)
}

// HandleDeleteSession 处理 DELETE /api/sessions/{id}。
// 职责：硬删除单个会话（不可恢复）：运行中先终止执行，再物理删除持久化数据。
func (m *SessionManager) HandleDeleteSession(c *gin.Context) {
	id := c.Param("id")
	if err := m.agent.DeleteSession(c.Request.Context(), id); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{"session_id": id, "status": "deleted"})
}

// maxBatchDeleteSessions 是批量删除单次请求的会话数上限（防误贴超大列表打爆存储）。
const maxBatchDeleteSessions = 200

// HandleDeleteSessions 处理 POST /api/sessions/delete。
// 职责：批量硬删除（body {"ids":[...]}）。逐条独立处理——单条失败不影响其余，
// 返回 {"deleted":[...], "errors":[{"id","error"}]}，前端据此提示部分成功。
func (m *SessionManager) HandleDeleteSessions(c *gin.Context) {
	req, err := DecodeBody[struct {
		IDs []string `json:"ids"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	if len(req.IDs) == 0 {
		c.String(http.StatusBadRequest, "ids 不能为空")
		return
	}
	if len(req.IDs) > maxBatchDeleteSessions {
		c.String(http.StatusBadRequest, "单次最多删除 %d 个会话", maxBatchDeleteSessions)
		return
	}
	deleted := make([]string, 0, len(req.IDs))
	type deleteFailure struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}
	failures := make([]deleteFailure, 0)
	for _, id := range req.IDs {
		if id == "" {
			continue
		}
		if err := m.agent.DeleteSession(c.Request.Context(), id); err != nil {
			failures = append(failures, deleteFailure{ID: id, Error: err.Error()})
			continue
		}
		deleted = append(deleted, id)
	}
	c.JSON(http.StatusOK, map[string]any{"deleted": deleted, "errors": failures})
}

// HandleSessionBoard 处理 GET /api/sessions/{id}/board。
// 职责：返回会话的看板（board）数据。
func (m *SessionManager) HandleSessionBoard(c *gin.Context) {
	id := c.Param("id")

	if _, err := m.agent.Get(c.Request.Context(), id); err != nil {
		c.String(http.StatusNotFound, "会话不存在")
		return
	}

	res, err := m.agent.Query(c.Request.Context(), id, agent.Query{Kind: agent.QueryKindBoard})
	if err != nil {
		c.String(http.StatusInternalServerError, "%s", err.Error())
		return
	}

	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"board":      res.Data,
	})
}

// agentNode 是 /api/sessions/{id}/agents 接口的线型结构。
type agentNode struct {
	InstID    string `json:"inst_id"`            // Agent 实例 ID
	RoleDefID string `json:"role_def_id"`        // 角色定义 ID
	Name      string `json:"name"`               // Agent 名称
	Type      string `json:"type"`               // 角色类型
	Domain    string `json:"domain"`             // 所属领域
	Status    string `json:"status"`             // 当前状态
	ParentID  string `json:"parent_id"`          // 父节点 ID（空表示顶层）
	Hot       bool   `json:"hot"`                // 实例是否热驻存活（冷驻/终态/历史节点为 false，meta 恒 true）
	Goal      string `json:"goal,omitempty"`     // 目标（可选）
	BlockID   string `json:"block_id,omitempty"` // 所属 Block ID（可选）
	// 活动证据（TODO 第10项②展示面）：最近活动种类与距今时长，前端渲染
	// "in <tool> · active Xs ago" 小字；空串表示无监控条目/非运行态。
	ActivityKind    string `json:"activity_kind,omitempty"`
	LastActivityAgo string `json:"last_activity_ago,omitempty"`

	TaskID                  string `json:"task_id,omitempty"`
	AttemptID               string `json:"attempt_id,omitempty"`
	RunID                   string `json:"run_id,omitempty"`
	SlotEpoch               int64  `json:"slot_epoch,omitempty"`
	ContinuationSeq         int    `json:"continuation_seq,omitempty"`
	PauseCause              string `json:"pause_cause,omitempty"`
	CheckpointID            string `json:"checkpoint_id,omitempty"`
	ContinuationSourceRunID string `json:"continuation_source_run_id,omitempty"`
	ContinuationDecision    string `json:"continuation_decision,omitempty"`
	ContinuationReason      string `json:"continuation_reason,omitempty"`
	DecisionBy              string `json:"decision_by,omitempty"`
}

// HandleSessionAgents 处理 GET /api/sessions/{id}/agents。
// 职责：列出会话中所有 Agent 实例，并补充其所属 Block 的目标与 ID。
func (m *SessionManager) HandleSessionAgents(c *gin.Context) {
	id := c.Param("id")

	session, err := m.agent.Get(c.Request.Context(), id)
	if err != nil {
		c.String(http.StatusNotFound, "会话不存在")
		return
	}

	// 建立 domain -> goal / blockID 映射，便于后续填充。
	blockGoalByDomain := make(map[string]string)
	blockIDByDomain := make(map[string]string)
	for _, b := range session.ActiveBlocks {
		blockGoalByDomain[b.Domain] = b.Goal
		blockIDByDomain[b.Domain] = b.ID
	}

	instances, err := m.agent.ListAgents(c.Request.Context(), id)
	if err != nil {
		c.String(http.StatusInternalServerError, "%s", err.Error())
		return
	}

	nodes := make([]agentNode, 0, len(instances))
	for _, inst := range instances {
		goal := inst.Goal
		blockID := ""
		if inst.Domain != "" {
			if g, ok := blockGoalByDomain[inst.Domain]; ok && g != "" {
				goal = g
			}
			blockID = blockIDByDomain[inst.Domain]
		}
		nodes = append(nodes, agentNode{
			InstID:          inst.ModuleID,
			RoleDefID:       inst.RoleDefID,
			Name:            inst.Name,
			Type:            inst.Role,
			Domain:          inst.Domain,
			Status:          inst.Status,
			ParentID:        inst.ParentID,
			Hot:             inst.Hot,
			Goal:            goal,
			BlockID:         blockID,
			ActivityKind:    inst.ActivityKind,
			LastActivityAgo: inst.LastActivityAgo,
			TaskID:          inst.TaskID, AttemptID: inst.AttemptID, RunID: inst.RunID, SlotEpoch: inst.SlotEpoch,
			ContinuationSeq: inst.ContinuationSeq, PauseCause: inst.PauseCause, CheckpointID: inst.CheckpointID,
			ContinuationSourceRunID: inst.ContinuationSourceRunID,
			ContinuationDecision:    inst.ContinuationDecision, ContinuationReason: inst.ContinuationReason, DecisionBy: inst.DecisionBy,
		})
	}

	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"agents":     nodes,
	})
}

// HandleSessionTopic 处理 POST /api/sessions/{id}/topic。
// 职责：切换/创建话题；非运行中会话会创建新会话来延续话题。
func (m *SessionManager) HandleSessionTopic(c *gin.Context) {
	id := c.Param("id")

	req, err := DecodeBody[struct {
		Name string `json:"name"`
		Goal string `json:"goal,omitempty"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	if req.Name == "" {
		c.String(http.StatusBadRequest, "话题名称 (name) 不能为空")
		return
	}

	// 优先使用专用的 SwitchTopic 方法，这样非运行中会话能正确返回新创建的对象。
	type topicSwitcher interface {
		SwitchTopic(ctx context.Context, sessionID, name, goal string) (*agent.Session, error)
	}

	var switched *agent.Session
	var topicErr error
	if ts, ok := m.agent.(topicSwitcher); ok {
		switched, topicErr = ts.SwitchTopic(c.Request.Context(), id, req.Name, req.Goal)
	} else {
		// 回退到通用 Control 命令。
		topicErr = m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
			Op: agent.ControlOpTopic,
			Args: map[string]any{
				"name": req.Name,
				"goal": req.Goal,
			},
		})
	}
	if topicErr != nil {
		msg, status := agentErrorStatus(topicErr)
		c.String(status, "%s", msg)
		return
	}

	if switched != nil && switched.ID != id {
		// 非运行中会话：已创建新会话来延续该话题。
		c.JSON(http.StatusOK, ToServerSession(switched))
	} else {
		c.JSON(http.StatusOK, map[string]any{"session_id": id, "status": "running", "topic": req.Name})
	}
}

// HandleSessionMessage 处理 POST /api/sessions/{id}/message。
// 职责：向会话发送用户消息，并返回最新会话快照。
// 双模式（2026-10-14 文件附件）：带文件时 multipart/form-data（content 文本字段、
// images JSON 字符串字段、files 文件 part），文件落盘到会话工作目录的 .bma/uploads/
// 并把引用文本拼进 content；不带文件保持 JSON 请求体原样。
func (m *SessionManager) HandleSessionMessage(c *gin.Context) {
	id := c.Param("id")

	var (
		content   string
		wireImgs  []agent.WireImage
		wireVids  []agent.WireVideo
		directive *agent.DirectiveSpec
		files     []*multipart.FileHeader
	)
	if isMultipartRequest(c) {
		form, ok := parseMultipartForm(c)
		if !ok {
			return
		}
		defer form.RemoveAll()
		content = formValue(form, "content")
		var err error
		if wireImgs, err = parseMultipartImages(formValue(form, "images")); err != nil {
			c.String(http.StatusBadRequest, "%s", err.Error())
			return
		}
		if directive, err = parseMultipartDirective(formValue(form, "directive")); err != nil {
			c.String(http.StatusBadRequest, "%s", err.Error())
			return
		}
		files = form.File["files"]
	} else {
		req, err := DecodeBody[struct {
			Content string            `json:"content"`
			Images  []agent.WireImage `json:"images,omitempty"`
			Videos  []agent.WireVideo `json:"videos,omitempty"`
			// Directive 指令模式（goal/loop）：与消息同发时先落库指令再投消息，
			// 保证本轮结束即进入评估闭环。
			Directive *agent.DirectiveSpec `json:"directive,omitempty"`
		}](c.Request)
		if err != nil {
			c.String(http.StatusBadRequest, "请求体无效")
			return
		}
		content, wireImgs, wireVids = req.Content, req.Images, req.Videos
		directive = req.Directive
	}
	// 内容判空：纯文字消息必须非空；只带文件附件时可为空（引用行拼入后即非空）。
	if content == "" && len(files) == 0 {
		c.String(http.StatusBadRequest, "内容不能为空")
		return
	}
	// 用户图片限流（与 TUI 粘贴侧同规则）：超限直接 400，防御直连 API 的调用方。
	images, err := agent.ParseWireImages(wireImgs)
	if err != nil {
		c.String(http.StatusBadRequest, "%s", err.Error())
		return
	}
	// 用户视频限流（与 TUI 粘贴侧同规则）：扩展名白名单/文件存在/大小上限。
	videos, err := agent.ParseWireVideos(wireVids, 0)
	if err != nil {
		c.String(http.StatusBadRequest, "%s", err.Error())
		return
	}
	// 文件附件落盘（2026-10-14）：目标目录 = 会话生效工作目录（无显式目录回落进程默认）；
	// 会话不存在/无目录 → 404（与工作区文件服务同口径）。引用文本拼进 content（内容持久
	// 载体），结构化列表随 Send 透传供 user_message 事件的 detail_json（前端文件卡片）。
	var atts []agent.WireAttachment
	if len(files) > 0 {
		wdProvider, ok := m.agent.(sessionWorkDirProvider)
		if !ok {
			c.String(http.StatusNotImplemented, "文件上传未接线")
			return
		}
		wd := wdProvider.SessionWorkDir(id)
		if wd == "" {
			c.String(http.StatusNotFound, "会话或工作目录不存在")
			return
		}
		atts, err = saveUploadedFiles(wd, files)
		if err != nil {
			c.String(http.StatusBadRequest, "%s", err.Error())
			return
		}
		content = agent.AppendAttachmentRefs(content, atts)
	}

	// 指令模式随消息同发：先落库指令再投消息（本轮结束即进入评估闭环）。
	// objective 缺省回落为消息内容；校验失败 400（不投半吊子消息）。
	if directive != nil && directive.Mode != "" && directive.Mode != "normal" {
		if directive.Objective == "" {
			directive.Objective = content
		}
		applier, ok := m.agent.(sessionDirectiveApplier)
		if !ok {
			c.String(http.StatusServiceUnavailable, "指令模式未接线")
			return
		}
		if err := applier.ApplyDirective(c.Request.Context(), id, directive); err != nil {
			c.String(http.StatusBadRequest, "%s", err.Error())
			return
		}
	}

	if err := m.agent.Send(c.Request.Context(), id, agent.Message{Content: content, Images: images, Videos: videos, Attachments: atts, Timestamp: time.Now()}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}

	session, err := m.agent.Get(c.Request.Context(), id)
	if err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}

	c.JSON(http.StatusOK, ToServerSession(session))
}

// HandleSessionTree 处理 GET /api/sessions/{id}/tree。
// 职责：返回会话的权威 Agent 树快照，按启动时间升序。
func (m *SessionManager) HandleSessionTree(c *gin.Context) {
	id := c.Param("id")
	nodes, err := m.agent.Tree(c.Request.Context(), id)
	if err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"tree":       nodes,
	})
}

// HandleSessionAgentCancel 处理 POST /api/sessions/{id}/agents/{aid}/cancel。
// 职责：取消指定子 Agent 实例，调用其绑定的 cancel func。
func (m *SessionManager) HandleSessionAgentCancel(c *gin.Context) {
	id := c.Param("id")
	instID := c.Param("aid")
	if instID == "" {
		c.String(http.StatusBadRequest, "缺少 Agent 实例 ID")
		return
	}
	if err := m.agent.CancelAgent(c.Request.Context(), id, instID); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"agent_id":   instID,
		"status":     "cancelled",
	})
}

// HandleSessionTrustMode 处理 POST /api/sessions/{id}/trust-mode（TODO 第10⑥）。
// 职责：切换会话信任模式（suggest|auto-edit|full-auto），经 Control 通道下发；
// atomic 即时生效——正在阻塞的 ReAct 循环下一次工具派发按新模式裁决。
// 非法枚举 400；会话不存在 404。
func (m *SessionManager) HandleSessionTrustMode(c *gin.Context) {
	id := c.Param("id")
	req, err := DecodeBody[struct {
		Mode string `json:"mode"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	if !tool.ValidTrustMode(req.Mode) {
		c.String(http.StatusBadRequest, "mode 非法（want suggest|auto-edit|full-auto）")
		return
	}
	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
		Op:   agent.ControlOpTrustMode,
		Args: map[string]any{"mode": req.Mode},
	}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"trust_mode": req.Mode,
	})
}

// HandleSessionGear 处理 POST /api/sessions/{id}/gear（TODO #14 三档全手动）。
// 职责：切换会话执行档位（fast|daily|cluster），经 Control 通道下发；
// atomic 即时生效——正在运行的 ReAct 循环下一轮按新档选角色（在飞子 Agent 不强杀）。
// 手动切换允许任意向（升档只升不降的约束只在 escalate 发起侧）。
// 非法枚举 400；会话不存在 404。
func (m *SessionManager) HandleSessionGear(c *gin.Context) {
	id := c.Param("id")
	req, err := DecodeBody[struct {
		Gear string `json:"gear"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	if !tool.ValidGear(req.Gear) {
		c.String(http.StatusBadRequest, "gear 非法（want fast|daily|cluster）")
		return
	}
	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
		Op:   agent.ControlOpGear,
		Args: map[string]any{"gear": req.Gear},
	}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"gear":       req.Gear,
	})
}

// HandleSessionModel 处理 POST /api/sessions/{id}/model（2026-10-19 会话级模型覆盖）。
// 职责：切换本会话顶层 Agent 的模型（models.json 条目 ID），经 Control 通道下发；
// atomic 即时生效——providerForRole 每次 LLM 调用实时读取，下一次调用即用新模型。
// 只影响本会话，不改全局角色绑定（models.json role_bindings）；空 model_id = 恢复跟随全局。
// 条目不存在 400；会话不存在 404。
func (m *SessionManager) HandleSessionModel(c *gin.Context) {
	id := c.Param("id")
	req, err := DecodeBody[struct {
		ModelID string `json:"model_id"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
		Op:   agent.ControlOpModel,
		Args: map[string]any{"model_id": req.ModelID},
	}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"model_id":   req.ModelID,
	})
}

// HandleSessionAcceptResult 处理 POST /api/sessions/{id}/accept（Harness 根治 WP6）。
//
// 职责：用户显式接受本次逻辑任务结果（verified/delivered-unverified → accepted）。
// 这是唯一的"用户已接受"事实来源：Evolver 只在 accepted 之后才允许产生正面技能与
// 长期记忆晋升（I-LEARN-1），机器验证（verified）不等于用户接受。
//
// 未启用逻辑任务（agent.logical_task_mode=off）或无任务时返回 400；
// 终态不可接受（accepted/superseded）同样 400，由 agent 层状态机拒绝。
func (m *SessionManager) HandleSessionAcceptResult(c *gin.Context) {
	id := c.Param("id")
	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
		Op: agent.ControlOpAcceptResult,
	}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"status":     "accepted",
	})
}

// HandleSessionThinking 处理 POST /api/sessions/{id}/thinking（2026-09-16 会话级思考强度）。
// 职责：切换会话思考强度（off|low|medium|high，空串=跟随角色默认），经 Control 通道下发；
// atomic 即时生效——providerForRole 每次 LLM 调用实时读取，下一次调用即用新档（热，免重启）。
// 只覆盖本会话顶层 Agent，在飞子 Agent 不受影响。非法值 400；会话不存在 404。
func (m *SessionManager) HandleSessionThinking(c *gin.Context) {
	id := c.Param("id")
	req, err := DecodeBody[struct {
		Thinking string `json:"thinking"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	if !tool.ValidThinking(req.Thinking) {
		c.String(http.StatusBadRequest, "thinking 非法（want off|low|medium|high，或留空跟随角色默认）")
		return
	}
	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
		Op:   agent.ControlOpThinking,
		Args: map[string]any{"thinking": req.Thinking},
	}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"thinking":   req.Thinking,
	})
}

// HandleSessionPlugins 处理 POST /api/sessions/{id}/plugins（KIMI 式插件选择）。
// 职责：切换会话级指定插件（选中=优先/强制使用，不选=模型自行判断），经 Control 通道下发；
// atomic 即时生效——新插件工具预挂进会话顶层 scope、取消勾选的卸载，下一轮起跑按新集合
// 构建提示块。空数组=清空（合法）；无效插件 ID 400（列明）；会话不存在 404。
func (m *SessionManager) HandleSessionPlugins(c *gin.Context) {
	id := c.Param("id")
	req, err := DecodeBody[struct {
		Plugins []string `json:"plugins"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	// plugins 字段缺失（null）视为清空——与显式空数组同语义，前端"清空"按钮直发 []。
	plugins := req.Plugins
	if plugins == nil {
		plugins = []string{}
	}
	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
		Op:   agent.ControlOpPinnedPlugins,
		Args: map[string]any{"plugins": plugins},
	}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"plugins":    plugins,
	})
}

// HandleSessionSkills 处理 POST /api/sessions/{id}/skills（技能选择器）。
// 职责：切换会话级指定技能（选中=技能全文直接加载并优先使用，不选=模型自行判断），
// 经 Control 通道下发；atomic 即时生效——下一轮起跑按新集合重建技能提示块，
// 新增的 learned 技能提升使用权重（use_count+1）。空数组=清空（合法）；
// 无效技能名称 400（列明）；会话不存在 404。
func (m *SessionManager) HandleSessionSkills(c *gin.Context) {
	id := c.Param("id")
	req, err := DecodeBody[struct {
		Skills []string `json:"skills"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	// skills 字段缺失（null）视为清空——与显式空数组同语义，前端"清空"按钮直发 []。
	skills := req.Skills
	if skills == nil {
		skills = []string{}
	}
	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
		Op:   agent.ControlOpPinnedSkills,
		Args: map[string]any{"skills": skills},
	}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"skills":     skills,
	})
}

// HandleSessionAgentPause 处理 POST /api/sessions/{id}/agents/{aid}/pause
// （TODO 第10项③ 审计面手动止血；2026-10-16 编排页"停止"按钮）。
// 职责：暂停指定 domain 支路（dispatcher Pause 收尾，parked 可续跑——热驻槽 ResumePaused、
// 非热驻对该 Agent 发消息即恢复）。
// 可选 body {"cascade": bool}：缺省 false 只停本支路（子 Agent 继续跑）；true 连带子树。
// 仅 domain + Running 可暂停；叶子用 cancel 端点，全树用 stop 端点。
func (m *SessionManager) HandleSessionAgentPause(c *gin.Context) {
	id := c.Param("id")
	instID := c.Param("aid")
	if instID == "" {
		c.String(http.StatusBadRequest, "缺少 Agent 实例 ID")
		return
	}
	req, hasBody, err := DecodeBodyOptional[struct {
		Cascade *bool `json:"cascade"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	cascade := false
	if hasBody && req.Cascade != nil {
		cascade = *req.Cascade
	}
	if err := m.agent.PauseAgent(c.Request.Context(), id, instID, cascade); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"agent_id":   instID,
		"status":     "paused",
	})
}

// HandleSessionEfficiency 处理 GET /api/sessions/{id}/efficiency
// （TODO 第9项⑥ 效率一等指标 + 第10项③ 支路成本表）。
// 返回五项效率指标 + 支路成本表 + 角色级 token 统计（纯聚合，无新采集管道）。
func (m *SessionManager) HandleSessionEfficiency(c *gin.Context) {
	id := c.Param("id")
	if _, err := m.agent.Get(c.Request.Context(), id); err != nil {
		c.String(http.StatusNotFound, "会话不存在")
		return
	}
	res, err := m.agent.Query(c.Request.Context(), id, agent.Query{Kind: agent.QueryKindEfficiency})
	if err != nil {
		c.String(http.StatusInternalServerError, "%s", err.Error())
		return
	}
	c.JSON(http.StatusOK, res.Data)
}

// HandleSessionAgentEvents 处理 GET /api/sessions/{id}/agents/{aid}/events
// （TODO 第10项③ 子 Agent 审计下钻）。
// 返回该实例逐轮事件（tool_call/answer 回放数据源）；limit/offset 分页（query 参数）。
func (m *SessionManager) HandleSessionAgentEvents(c *gin.Context) {
	id := c.Param("id")
	instID := c.Param("aid")
	if instID == "" {
		c.String(http.StatusBadRequest, "缺少 Agent 实例 ID")
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))
	res, err := m.agent.Query(c.Request.Context(), id, agent.Query{
		Kind: agent.QueryKindAgentEvents,
		Args: map[string]any{"agent": instID, "limit": limit, "offset": offset},
	})
	if err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, res.Data)
}

// HandleSessionMailboxTrace 处理 GET /api/sessions/{id}/mailbox-trace（主对话栏邮件留痕）：
// 会话内全部 Agent 的 mailbox 往来（一行一封，收发双方重复行已去重），按时间正序。
// 与 /mailbox（未取走的邮箱队列）语义不同——那个是"待办"，这个是"历史往来"。
func (m *SessionManager) HandleSessionMailboxTrace(c *gin.Context) {
	id := c.Param("id")
	limit, _ := strconv.Atoi(c.Query("limit"))
	res, err := m.agent.Query(c.Request.Context(), id, agent.Query{
		Kind: agent.QueryKindMailboxTrace,
		Args: map[string]any{"limit": limit},
	})
	if err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, res.Data)
}

// HandleSessionAgentMessages 处理 GET /api/sessions/{id}/agents/{aid}/messages（编排页对话视图）。
// 返回该实例完整消息历史（热层+PG 合并分页）与 mailbox 留痕；aid=meta 映射为会话主 Agent。
func (m *SessionManager) HandleSessionAgentMessages(c *gin.Context) {
	id := c.Param("id")
	instID := c.Param("aid")
	if instID == "" {
		c.String(http.StatusBadRequest, "缺少 Agent 实例 ID")
		return
	}
	beforeSeq, _ := strconv.Atoi(c.Query("before_seq"))
	afterSeq, _ := strconv.Atoi(c.Query("after_seq"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	res, err := m.agent.Query(c.Request.Context(), id, agent.Query{
		Kind: agent.QueryKindAgentMessages,
		Args: map[string]any{"agent": instID, "before_seq": beforeSeq, "after_seq": afterSeq, "limit": limit},
	})
	if err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, res.Data)
}

// HandleSessionAgentMessage 处理 POST /api/sessions/{id}/agents/{aid}/message（编排页用户直连）。
// 状态机路由在 ReactService.MessageAgent：等子返回→注入唤醒；终态→复活重跑；
// 执行中→邮箱排队 200{queued:true}（P0-2 steering，不再 409）；Paused/Idle/meta→409。
func (m *SessionManager) HandleSessionAgentMessage(c *gin.Context) {
	id := c.Param("id")
	instID := c.Param("aid")
	if instID == "" {
		c.String(http.StatusBadRequest, "缺少 Agent 实例 ID")
		return
	}
	body, err := DecodeBody[struct {
		Content string `json:"content"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体解析失败")
		return
	}
	queued, err := m.agent.MessageAgent(c.Request.Context(), id, instID, body.Content)
	if err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "queued": queued})
}

// HandleSessionWorkDir 处理 POST /api/sessions/{id}/workdir（每会话工作目录修改）。
// body {"work_dir": "D:\\proj"}：显式传空串 = 清除本会话目录、回落进程默认目录；
// 未传字段（nil）= 参数错（避免"忘记传"被当成清空）。落库即时保存，下一回合生效
// （正在执行的工具调用已按旧目录解析，产物不迁移）。
func (m *SessionManager) HandleSessionWorkDir(c *gin.Context) {
	id := c.Param("id")
	req, err := DecodeBody[struct {
		WorkDir *string `json:"work_dir"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效")
		return
	}
	if req.WorkDir == nil {
		c.String(http.StatusBadRequest, "缺少 work_dir 字段")
		return
	}
	abs, ok := workDirAbs(c, *req.WorkDir)
	if !ok {
		return
	}
	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{
		Op:   agent.ControlOpWorkDir,
		Args: map[string]any{"work_dir": abs},
	}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{"session_id": id, "work_dir": abs})
}

// HandleSessionWorktrees 处理 GET /api/sessions/{id}/worktrees
// （TODO 第9项⑤/#10项⑤ 合并门视图）。
// 返回会话全部 worktree 副本快照（路径/分支/base/patch 路径与 stat/合并状态）。
func (m *SessionManager) HandleSessionWorktrees(c *gin.Context) {
	id := c.Param("id")
	res, err := m.agent.Query(c.Request.Context(), id, agent.Query{Kind: agent.QueryKindWorktrees})
	if err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, res.Data)
}

// HandleSessionWorktreeDiff 处理 GET /api/sessions/{id}/worktrees/{aid}/diff
// （TODO 第10项⑤ 合并门 review 数据源）：返回指定副本全量 diff（未收尾为实时 diff）。
func (m *SessionManager) HandleSessionWorktreeDiff(c *gin.Context) {
	id := c.Param("id")
	instID := c.Param("aid")
	if instID == "" {
		c.String(http.StatusBadRequest, "缺少 Agent 实例 ID")
		return
	}
	res, err := m.agent.Query(c.Request.Context(), id, agent.Query{
		Kind: agent.QueryKindWorktreeDiff,
		Args: map[string]any{"agent": instID},
	})
	if err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, res.Data)
}

// HandleSessionWorktreeAction 处理 POST /api/sessions/{id}/worktrees/{aid}/{action}
// （TODO 第9项⑤/#10项⑤ 合并门操作）：action ∈ merge|reject；reject body 可带 comments。
func (m *SessionManager) HandleSessionWorktreeAction(c *gin.Context) {
	id := c.Param("id")
	instID := c.Param("aid")
	action := strings.ToLower(strings.TrimSpace(c.Param("action")))
	if instID == "" {
		c.String(http.StatusBadRequest, "缺少 Agent 实例 ID")
		return
	}
	switch action {
	case "merge", "reject":
	default:
		c.String(http.StatusBadRequest, "action 必须为 merge 或 reject")
		return
	}
	args := map[string]any{"action": action, "agent": instID}
	if action == "reject" {
		var req struct {
			Comments string `json:"comments"`
		}
		if err := c.ShouldBindJSON(&req); err == nil {
			args["comments"] = req.Comments
		}
	}
	if err := m.agent.Control(c.Request.Context(), id, agent.ControlCommand{Op: agent.ControlOpWorktree, Args: args}); err != nil {
		msg, status := agentErrorStatus(err)
		c.String(status, "%s", msg)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"session_id": id,
		"agent_id":   instID,
		"action":     action,
		"status":     "ok",
	})
}

// HandleSessionFreshLoop POST /api/sessions/:id/fresh-loop — body {"enabled": true}。
// 开启后该会话进入纯净循环模式：顶层角色为路由、ask_user 无人值守自行决策、
// Worker 一单一新 Bot、用完即退役清空记忆。会话若正在运行，下一轮 resume 生效。
func (m *SessionManager) HandleSessionFreshLoop(c *gin.Context) {
	req, err := DecodeBody[struct {
		Enabled bool `json:"enabled"`
	}](c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, "请求体无效: %v", err)
		return
	}
	type freshLoopSetter interface {
		SetFreshLoopMode(ctx context.Context, sessionID string, enabled bool) error
	}
	fs, ok := m.agent.(freshLoopSetter)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "当前 Agent 不支持纯净循环模式"})
		return
	}
	if err := fs.SetFreshLoopMode(c.Request.Context(), c.Param("id"), req.Enabled); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"session_id": c.Param("id"), "enabled": req.Enabled})
}
