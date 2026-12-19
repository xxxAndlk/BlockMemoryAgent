// Package eventkind 定义 server 包中 SessionEvent.Type 与 SessionEvent.Kind 使用的事件类型与种类常量。
package eventkind

const (
	Think        = "think"         // 思考/推理事件
	Prompt       = "prompt"        // Prompt 事件
	TokenUsage   = "token_usage"   // Token 消耗统计事件
	GraphStep    = "graph_step"    // Graph 执行步骤事件
	ToolExec     = "tool_exec"     // 工具执行事件
	ToolCall     = "tool_call"     // 工具调用事件
	MemoryRecall = "memory_recall" // 记忆召回事件
	TopicSwitch  = "topic_switch"  // 话题切换事件
	LLMResult    = "llm_result"    // LLM 结果事件
	AgentDone    = "agent_done"    // Agent 完成事件
	System       = "system"        // 系统事件
	Error        = "error"         // 错误事件
	Intend       = "intend"        // 意图事件
	ToolResult   = "tool_result"   // 工具结果事件
	Wait         = "wait"          // 等待事件
	AgentCreated = "agent_created" // Agent 创建事件

	Progress      = "progress"       // 进度事件
	AssistantText = "assistant_text" // 工具调用之间的助手正文（口播）事件
	Clarify       = "clarify"        // 需要澄清事件
	ClarifyDetail = "clarify_detail" // 澄清附加长上下文事件（任务 140：先于问题展示的 detail 块）
	Stats         = "stats"          // 统计事件
	LLM           = "llm"            // LLM 通用事件
	UserMessage   = "user_message"   // 用户消息事件
	Message       = "message"        // 普通消息事件
	Interrupt     = "interrupt"      // 中断事件
	Enqueue       = "enqueue"        // 入队事件

	// 以下为历史字面量收编（2026-10-16 工作流量产：新 kind 入库时顺带统一；值不变）。
	SubAgentDispatch = "sub_agent_dispatch" // 子 Agent 派发事件（对话栏子 Agent 列表）
	SubAgentDone     = "sub_agent_done"     // 子 Agent 完成事件
	PeerAsk          = "peer_ask"           // 跨 Agent 提问（收到询问）事件
	Milestone        = "milestone"          // 子 Agent 中途里程碑播报
	WorkflowUnit     = "workflow_unit"      // 工作流量产单元状态迁移事件（2026-10-16）
	ContextInjection = "context_injection"  // 子 Agent 上下文注入审计（2026-11-03 U-02/B-08）
	Continuation     = "continuation"       // 执行连续性审计（2026-11-03 B-11）

	// SuperAgent 工单（2026-12-04，批次 B4/B5）。这三个 kind 经发件箱/命令执行器
	// 写进群会话事件流：前端按 kind 分类（ticket_result 当"Agent 发言"，其余折进
	// 调试档），**新增 kind 必须同步 turns.ts 与 eventStyles.ts**，否则会跌进思考链。
	TicketStatus = "ticket_status" // 工单状态迁移播报（开了/派了/验收了）
	TicketResult = "ticket_result" // Worker 完成回执（结果摘要回到群里）
	TicketNotice = "ticket_notice" // 控制命令结果（/accept /return /status 的答复）

	// RouterReply 路由对用户说的话（S4，2026-12-06）。与 TicketResult 的区别：
	// 那个是 system 回执（给模型读的事实），这个是 assistant 发言（给用户看的结论），
	// detail 里带跳转目标 → 前端渲染成"一句话 + 前往详细报告"。
	// **新增 kind 必须同步 turns.ts 与 eventStyles.ts**。
	RouterReply = "router_reply"

	// ModelFallback 模型降级（2026-12-19 模型配置模块）：主模型调用失败、备胎接管时
	// 写一条 type=system + kind=model_fallback 的事件；detail 带 role/from/to/
	// attempt/error/error_kind，模型配置页与会话详情可据此展示"为什么降级"。
	// **新增 kind 必须同步 turns.ts 与 eventStyles.ts**。
	ModelFallback = "model_fallback"
)
