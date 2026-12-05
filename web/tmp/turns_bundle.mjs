// src/types/index.ts
function isUserMessageEvent(ev) {
  return ev.type === "user_message";
}
function isToolCallEvent(ev) {
  return ev.type === "tool_call" || ev.kind === "tool_call";
}
function isToolExecEvent(ev) {
  return ev.type === "tool_exec";
}
function isErrorEvent(ev) {
  return ev.type === "error" || ev.kind === "error" || ev.success === false;
}
function isTokenUsageEvent(ev) {
  return ev.kind === "token_usage";
}
function artifactsFromDetail(detailJson) {
  if (!detailJson) return [];
  try {
    const d = JSON.parse(detailJson);
    if (!Array.isArray(d.artifacts)) return [];
    return d.artifacts.filter((a) => a && typeof a.path === "string" && a.path.length > 0);
  } catch {
    return [];
  }
}
function clarifyReportFromDetail(detailJson) {
  if (!detailJson) return "";
  try {
    const d = JSON.parse(detailJson);
    return typeof d.report_text === "string" ? d.report_text : "";
  } catch {
    return "";
  }
}
function domainFromDetail(detailJson) {
  if (!detailJson) return "";
  try {
    const d = JSON.parse(detailJson);
    return typeof d.domain === "string" ? d.domain : "";
  } catch {
    return "";
  }
}
var EXT_ARTIFACT_KIND = {
  png: "image",
  jpg: "image",
  jpeg: "image",
  gif: "image",
  webp: "image",
  svg: "image",
  mp4: "video",
  webm: "video",
  mov: "video",
  mkv: "video",
  mp3: "audio",
  wav: "audio",
  m4a: "audio",
  ogg: "audio",
  flac: "audio",
  html: "html",
  htm: "html",
  // 文档/数据：紧凑文件卡（不内嵌预览，操作=预览/下载/在文件夹中显示）
  pdf: "pdf",
  md: "markdown",
  markdown: "markdown",
  json: "json",
  csv: "csv",
  tsv: "csv",
  txt: "txt",
  log: "txt",
  xlsx: "xlsx",
  xls: "xlsx",
  docx: "unknown",
  doc: "unknown",
  zip: "unknown",
  // 代码：按「代码」文件卡处理（预览走文件树高亮）
  go: "code",
  py: "code",
  js: "code",
  mjs: "code",
  cjs: "code",
  jsx: "code",
  ts: "code",
  mts: "code",
  tsx: "code",
  vue: "code",
  java: "code",
  c: "code",
  cc: "code",
  cpp: "code",
  h: "code",
  hpp: "code",
  cs: "code",
  rs: "code",
  rb: "code",
  php: "code",
  swift: "code",
  kt: "code",
  sh: "code",
  bash: "code",
  ps1: "code",
  bat: "code",
  css: "code",
  scss: "code",
  less: "code",
  sql: "code",
  yaml: "code",
  yml: "code",
  xml: "code",
  toml: "code",
  ini: "code",
  dockerfile: "code"
};
function inferArtifactsFromOutput(output) {
  if (!output) return [];
  const out = [];
  const seen = /* @__PURE__ */ new Set();
  for (const token of output.split(/[\s"'`()=<>,;:!?|\[\]{}、。：，；！？（）、【】「」《》…—～·]+/)) {
    const norm = token.replace(/\\/g, "/");
    const i = norm.indexOf(".bma/");
    if (i < 0) continue;
    const path = norm.slice(i);
    if (!/^(images|od-artifacts|ui-artifacts|videos|artifacts)\//.test(path.slice(5))) continue;
    const ext = path.split(".").pop()?.toLowerCase() || "";
    const kind = EXT_ARTIFACT_KIND[ext];
    if (!kind || seen.has(path)) continue;
    seen.add(path);
    out.push({ kind, path, inferred: true });
  }
  return out;
}

// src/views/session/chat/utils/plan.ts
var PLAN_TOOLS = ["submit_plan", "review_plan"];
function isPlanTool(name) {
  return !!name && PLAN_TOOLS.includes(name);
}
function isFailOpenText(resultText) {
  return /fail-open|审批等待超时|未及时答复|按计划继续执行/.test(resultText);
}
function planArgsOf(raw) {
  if (!raw) return {};
  try {
    const v = JSON.parse(raw);
    return v && typeof v === "object" && !Array.isArray(v) ? v : {};
  } catch {
    return {};
  }
}
function unwrapOutput(text) {
  const t = (text || "").trim();
  if (!t.startsWith("{")) return text || "";
  try {
    const v = JSON.parse(t);
    if (v && typeof v === "object" && typeof v.output === "string") {
      return v.output;
    }
  } catch {
  }
  return text || "";
}
function verdictOf(resultText) {
  if (/计划已批准|审批结果[:：]\s*批准/.test(resultText)) return "approved";
  if (/计划被驳回|计划驳回达上限|审批结果[:：]\s*驳回/.test(resultText)) return "rejected";
  return "unknown";
}
function feedbackOf(resultText) {
  const m = resultText.match(/【计划(?:被驳回|驳回达上限)】[^\n]*/);
  if (!m) return "";
  return m[0].replace(/^【计划(?:被驳回|驳回达上限)】/, "").replace(/^[^:：]*[:：]?\s*/, "").replace(/请(?:按意见)?修订后重新调用.*$/s, "").trim();
}
function buildPlanStep(input) {
  const args = planArgsOf(input.rawArgs);
  const resultText = unwrapOutput(input.resultText);
  const hasResult = !!input.resultText;
  return {
    id: input.id,
    tool: input.tool,
    agent: input.agent,
    taskSummary: typeof args.task_summary === "string" ? args.task_summary : "",
    planText: typeof args.plan === "string" ? args.plan : "",
    verdict: hasResult ? verdictOf(resultText) : "pending",
    feedback: hasResult ? feedbackOf(resultText) : "",
    timedOut: hasResult && isFailOpenText(resultText),
    resultText,
    success: input.success !== false,
    ts: input.ts
  };
}
function fillPlanResult(step, resultText, success) {
  const text = unwrapOutput(resultText);
  step.resultText = text;
  step.success = success !== false;
  step.verdict = verdictOf(text);
  step.feedback = feedbackOf(text);
  step.timedOut = isFailOpenText(text);
}

// src/views/session/chat/utils/turns.ts
var REASONING_KINDS = /* @__PURE__ */ new Set(["think", "intend"]);
var SPEECH_KINDS = /* @__PURE__ */ new Set([
  "llm",
  "llm_result",
  "llm_response",
  "message",
  "notify",
  // 工单回执（2026-12-04，B4）：Worker 干完/失败后发件箱投回群里的一条消息。
  // 它是"说给用户的结果"，不是管线细节——放进正文档，否则用户看不到"活干完了"。
  "ticket_result",
  // 控制命令结果（/accept /return /cancel /status 的答复）：同样是给用户看的话。
  "ticket_notice"
]);
var DEBUG_KINDS = /* @__PURE__ */ new Set([
  "prompt",
  "token_usage",
  "graph_step",
  "agent_created",
  "wait",
  "stats",
  "sub_agent_done",
  "memory_recall",
  "topic_switch",
  "interrupt",
  "enqueue",
  // 工作流量产单元状态迁移（2026-10-16）：量产一次几十条迁移事件，属于流水线管线细节，
  // 折叠进思考盒计「已折叠」，完整账本看监控页/工作流运行页（否则对话栏被刷屏）。
  "workflow_unit",
  // 上下文注入审计（2026-11-03 U-02/B-08）：每次派发一条，属调试/活动档。
  "context_injection",
  // 执行连续性审计（2026-11-03 B-11）：检查点/续跑/熔断事件折叠进调试档。
  "continuation",
  // 工单状态迁移播报（2026-12-04，B5）：一次执行几条，属管线细节，折叠计数。
  "ticket_status"
]);
function classifyEvent(ev) {
  if (isUserMessageEvent(ev)) return "user_message";
  if ((ev.type === "clarify" || ev.kind === "clarify") && ev.agent === "User") return "user_message";
  if (ev.type === "system" && ev.message?.startsWith("\u4F1A\u8BDD\u542F\u52A8")) return "system_start";
  if (ev.type === "system" && ev.message?.startsWith("\u7EE7\u7EED\u4F1A\u8BDD")) return "system_resume";
  if (isCompletion(ev)) return "completion";
  if (ev.kind === "clarify_detail") return "clarify_detail";
  if (ev.type === "clarify" || ev.kind === "clarify") return "clarify";
  if (ev.kind === "sub_agent_dispatch") return "sub_agent_dispatch";
  if (ev.kind === "assistant_text") return "assistant_text";
  if (isToolCallEvent(ev)) return "tool_call";
  if (isToolExecEvent(ev)) return "tool_exec";
  if (ev.kind === "tool_result") return "tool_result_legacy";
  if (isErrorEvent(ev)) return "error";
  if (isReasoningEvent(ev)) return "think";
  if (isSpeechEvent(ev)) return "agent_message";
  if (isDebugEvent(ev)) return "debug";
  return "agent_message";
}
function reportFromEvent(ev) {
  const raw = ev.detail_json;
  if (!raw) return null;
  let parsed;
  try {
    parsed = typeof raw === "string" ? JSON.parse(raw) : raw;
  } catch {
    return null;
  }
  if (!parsed || typeof parsed !== "object") return null;
  const ticketId = String(parsed.ticket_id || "");
  if (!ticketId) return null;
  const meta = parsed.meta && typeof parsed.meta === "object" ? parsed.meta : void 0;
  const artifacts = artifactsFromDetail(raw);
  return {
    ticketId,
    botId: parsed.bot_id ? String(parsed.bot_id) : void 0,
    botName: parsed.bot_name ? String(parsed.bot_name) : ev.tool || void 0,
    brief: String(parsed.brief || "").trim() || splitFirstLine(ev.message || ""),
    status: parsed.status ? String(parsed.status) : void 0,
    meta: meta ? {
      read: Number(meta.read) || void 0,
      changed: Number(meta.changed) || void 0,
      tested: meta.tested === true || void 0,
      minutes: Number(meta.minutes) || void 0
    } : void 0,
    artifacts: artifacts.length ? artifacts : void 0,
    key: ev.timestamp || ticketId
  };
}
function splitFirstLine(text) {
  for (const line of text.split("\n")) {
    const t = line.trim();
    if (t) return t;
  }
  return "";
}
function eventKind(ev) {
  return ev.kind || ev.type || "";
}
function isReasoningEvent(ev) {
  return REASONING_KINDS.has(eventKind(ev));
}
function isSpeechEvent(ev) {
  return SPEECH_KINDS.has(eventKind(ev));
}
function isDebugEvent(ev) {
  if (DEBUG_KINDS.has(eventKind(ev))) return true;
  return ev.type === "progress";
}
var TERMINAL_SYSTEM_MESSAGES = [
  "\u5DF2\u6682\u505C",
  // pauseMessage（token/轮数触顶）
  "\u4F1A\u8BDD\u6682\u505C",
  "\u4EFB\u52A1\u5DF2\u505C\u6B62",
  // 软停止（可续跑）
  "\u505C\u6B62\u4E3B Agent",
  // 「只停主 Agent」停放：StopMetaOnly 立即事件 + PauseMetaOnlyPark 落态文案
  "\u5DF2\u505C\u6B62\u5168\u90E8\u5B50\u4EFB\u52A1",
  // 全停（非热驻）的软停止事件
  "\u4F1A\u8BDD\u5DF2\u88AB\u7528\u6237\u53D6\u6D88",
  // 硬取消：用户点"终止"
  "\u5DF2\u5F3A\u5236\u7EC8\u6B62",
  // 会话超全局时限
  "\u4EFB\u52A1\u5DF2\u9500\u6BC1"
  // 软停止倒计时到期
];
function isUserCancel(ev) {
  return ev.type === "system" && ev.agent === "System" && (ev.message || "").includes("\u7528\u6237\u53D6\u6D88");
}
function isCompletion(ev) {
  if (ev.type === "agent_done" && ev.agent === "MetaAgent") return true;
  if (ev.type === "system" && ev.agent === "System") {
    const msg = ev.message || "";
    return TERMINAL_SYSTEM_MESSAGES.some((m) => msg.includes(m));
  }
  return ev.type === "system" && ev.agent === "MetaAgent" && (ev.message?.startsWith("\u4F1A\u8BDD\u5B8C\u6210") || ev.message?.startsWith("\u6267\u884C\u5931\u8D25"));
}
function settleTurnsBySessionStatus(turns, sessionStatus) {
  if (!sessionStatus) return turns;
  if (sessionStatus === "running" || sessionStatus === "awaiting_clarify") return turns;
  if (sessionStatus === "awaiting_child") {
    for (let i = turns.length - 1; i >= 0; i--) {
      if (turns[i].status === "running") turns[i].status = "awaiting_child";
    }
    return turns;
  }
  for (let i = turns.length - 1; i >= 0; i--) {
    if (turns[i].status === "running" || turns[i].status === "awaiting_clarify" || turns[i].status === "awaiting_child") {
      turns[i].status = sessionStatus === "error" ? "cancelled" : "completed";
    }
  }
  return turns;
}
function isFailedCompletion(ev) {
  return ev.type === "system" && ev.agent === "MetaAgent" && ev.message?.startsWith("\u6267\u884C\u5931\u8D25") === true;
}
function isError(ev) {
  return isErrorEvent(ev);
}
function dispatchIdentityFromDetail(raw) {
  if (!raw) return { agentId: "", versioned: false };
  try {
    const detail = JSON.parse(raw);
    return {
      agentId: typeof detail.agent_id === "string" ? detail.agent_id.trim() : "",
      versioned: detail.identity_version === "2"
    };
  } catch {
    return { agentId: "", versioned: false };
  }
}
function createToolGroup(callEv) {
  return {
    id: callEv.timestamp,
    tool: callEv.tool || extractToolName(callEv.message) || "unknown",
    agent: callEv.agent,
    call: callEv,
    success: false,
    pending: true
  };
}
function finalizeTurn(turn, finalEvent) {
  if (!finalEvent) return turn;
  turn.finalAnswer = finalEvent;
  turn.status = isUserCancel(finalEvent) ? "cancelled" : isFailedCompletion(finalEvent) ? "error" : "completed";
  turn.endedAt = finalEvent.timestamp;
  return turn;
}
function tokenIn(ev) {
  return ev.input_tokens || 0;
}
function tokenOut(ev) {
  return ev.output_tokens || 0;
}
function groupEventsToTurns(events, priorReplies) {
  const turns = [];
  let current = null;
  const pendingPlans = [];
  const openTurn = (ev, startedAt) => {
    current = {
      id: ev?.timestamp || `turn-${turns.length}`,
      userMessage: ev,
      steps: [],
      thinkChain: [],
      toolCalls: [],
      plans: [],
      mails: [],
      errors: [],
      subAgents: [],
      clarifyDetails: [],
      reports: [],
      narrations: [],
      status: "running",
      startedAt: startedAt || ev?.timestamp || (/* @__PURE__ */ new Date()).toISOString(),
      tokens: { in: 0, out: 0 },
      agents: []
    };
    turns.push(current);
  };
  for (const ev of events) {
    const category = classifyEvent(ev);
    if (category === "user_message") {
      if (current && current.status === "running") {
        current.status = "completed";
        current.endedAt = ev.timestamp;
        current.finalText = priorReplies?.[ev.timestamp] || "";
      }
      openTurn(ev);
      continue;
    }
    if (category === "system_start") {
      continue;
    }
    if (category === "system_resume") {
      continue;
    }
    if (!current) openTurn(void 0, ev.timestamp);
    if (ev.agent && current.agents.indexOf(ev.agent) === -1 && ev.agent !== "System") {
      current.agents.push(ev.agent);
    }
    if (isTokenUsageEvent(ev)) {
      current.tokens.in += tokenIn(ev);
      current.tokens.out += tokenOut(ev);
    }
    if (category === "completion") {
      current = finalizeTurn(current, ev);
      continue;
    }
    if (category === "clarify") {
      current.clarifyQuestion = ev;
      current.status = "awaiting_clarify";
      current.endedAt = ev.timestamp;
      if (!current.clarifyReport) {
        const r = clarifyReportFromDetail(ev.detail_json);
        if (r) current.clarifyReport = r;
      }
      continue;
    }
    if (category === "clarify_detail") {
      current.clarifyDetails.push(ev);
      continue;
    }
    if (category === "sub_agent_dispatch") {
      const name = domainFromDetail(ev.detail_json) || (ev.tool && ev.tool !== "domain" ? ev.tool : "") || "\u5B50 Agent";
      const task = (ev.message || "").trim();
      const { agentId, versioned } = dispatchIdentityFromDetail(ev.detail_json);
      const prev = current.subAgents.find((s) => agentId ? s.agentId === agentId : !versioned && !s.agentId && s.name === name);
      if (prev) {
        prev.task = task;
        prev.ts = ev.timestamp;
      } else {
        current.subAgents.push({ key: ev.timestamp, agentId: agentId || void 0, name, task, ts: ev.timestamp });
      }
      continue;
    }
    if (category === "assistant_text") {
      current.narrations.push(ev);
      current.steps.push({ kind: "narrate", event: ev });
      continue;
    }
    if (eventKind(ev) === "ticket_result") {
      const rep = reportFromEvent(ev);
      if (rep) {
        current.reports.push(rep);
        continue;
      }
    }
    if (category === "agent_message") {
      current.narrations.push(ev);
      current.steps.push({ kind: "narrate", event: ev });
      continue;
    }
    if (category === "tool_call") {
      if (isPlanTool(ev.tool)) {
        const plan = buildPlanStep({
          id: ev.timestamp,
          tool: ev.tool || "",
          agent: ev.agent || "",
          rawArgs: ev.detail_json || ev.tool_args,
          ts: ev.timestamp
        });
        current.plans.push(plan);
        current.steps.push({ kind: "plan", plan });
        pendingPlans.push(plan);
        continue;
      }
      const group = createToolGroup(ev);
      current.toolCalls.push(group);
      current.steps.push({ kind: "tool", group });
      continue;
    }
    if (category === "tool_exec") {
      const toolName = ev.tool || extractToolName(ev.message) || "unknown";
      if (isPlanTool(toolName)) {
        const idx = pendingPlans.map((p) => p.tool).lastIndexOf(toolName);
        if (idx >= 0) {
          fillPlanResult(pendingPlans[idx], ev.tool_output || ev.message, ev.success !== false);
          pendingPlans.splice(idx, 1);
          continue;
        }
      }
      const arts = collectArtifacts(ev);
      const matched = [...current.toolCalls].reverse().find((g) => g.tool === toolName && g.pending);
      if (matched) {
        matched.result = ev;
        matched.success = ev.success !== false;
        matched.pending = false;
        if (arts.length) matched.artifacts = arts;
      } else {
        const group = {
          id: ev.timestamp,
          tool: toolName,
          agent: ev.agent,
          result: ev,
          success: ev.success !== false,
          pending: false,
          artifacts: arts.length ? arts : void 0
        };
        current.toolCalls.push(group);
        current.steps.push({ kind: "tool", group });
      }
      continue;
    }
    if (category === "tool_result_legacy") {
      continue;
    }
    if (category === "error") {
      current.errors.push(ev);
      current.status = "error";
      continue;
    }
    if (category === "think" || category === "debug") {
      current.thinkChain.push(ev);
      current.steps.push({ kind: "think", event: ev });
      continue;
    }
  }
  return turns;
}
function extractToolName(msg) {
  if (!msg) return void 0;
  const patterns = [
    /调用工具\s+([A-Za-z_][\w]*)/,
    /执行工具[:：]\s*([A-Za-z_][\w]*)/,
    /工具\s+([A-Za-z_][\w]*)\s+执行/
  ];
  for (const re of patterns) {
    const m = msg.match(re);
    if (m) return m[1];
  }
  return void 0;
}
function toolHeadline(group) {
  const raw = group.call?.detail_json || group.call?.tool_args || "";
  let args = {};
  if (raw) {
    try {
      args = JSON.parse(raw);
    } catch {
      args = {};
    }
  }
  switch (group.tool) {
    case "ReadFile":
    case "WriteFile":
    case "EditFile":
    case "ListDir":
      return String(args.path || group.result?.tool_path || "");
    case "RunCommand":
      return String(args.command || "");
    case "HTTPGet":
    case "HTTPPost":
      return String(args.url || "");
    case "SearchInFiles":
      return String(args.pattern || "");
    case "CallExternalAgent":
    case "call_external_agent": {
      const agent = String(args.agent || "");
      if (!agent) return group.result?.tool_path || "";
      const task = String(args.task || "");
      return task ? `\u2192 ${agent}\uFF1A${task.slice(0, 80)}` : `\u2192 ${agent}`;
    }
    default:
      return group.result?.tool_path || "";
  }
}
function filterTurnForConcise(turn) {
  return {
    ...turn,
    thinkChain: turn.thinkChain.filter((ev) => {
      const k = ev.kind || ev.type;
      return k === "think" || k === "intend" || k === "llm" || k === "wait";
    })
  };
}
function collectArtifacts(ev) {
  const explicit = artifactsFromDetail(ev.detail_json);
  const inferred = inferArtifactsFromOutput(ev.tool_output).filter(
    (a) => !explicit.some((e) => e.path === a.path)
  );
  return [...explicit, ...inferred];
}
function turnArtifacts(turn) {
  const out = [];
  const seen = /* @__PURE__ */ new Set();
  for (const g of turn.toolCalls) {
    for (const a of g.artifacts || []) {
      if (seen.has(a.path)) continue;
      seen.add(a.path);
      out.push(a);
    }
  }
  return out;
}
export {
  classifyEvent,
  collectArtifacts,
  createToolGroup,
  filterTurnForConcise,
  finalizeTurn,
  groupEventsToTurns,
  isCompletion,
  isError,
  isFailedCompletion,
  isUserCancel,
  settleTurnsBySessionStatus,
  toolHeadline,
  turnArtifacts
};
