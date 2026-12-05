# 摘要：已实现的 SuperAgent / Bot 模式（群聊版）

> **为什么有这份摘要**：2026-12-05 用户定版新架构（[设计_SuperAgent架构](设计_SuperAgent架构.md)），
> 原三份群聊版文档（总计划 / 后续执行计划 / 详设）已与新架构冲突而删除。
> 但 `doc/技术逻辑/`（23 章）与 `项目模块全景.md` 对 `internal/superagent` / `internal/ticket` / `internal/bot`
> **零覆盖** —— 那三份是这套**已实现系统唯一的书面记录**。故把其中**仍然有效**的部分摘到本文，
> 避免删掉后无人知道现有代码怎么工作。
>
> **本文定位**：现状记录（代码怎么工作）。**不是**新架构口径 —— 新架构见
> [设计_SuperAgent架构](设计_SuperAgent架构.md)；**未做的工作**见 [进展](进展_SuperAgent与Bot模式.md) §5。
> 逐项改动历史见 [变更](变更.md) 第十六至三十批。

---

## 1. 仍然有效的定稿口径（新架构下多数保留）

| 决定 | 结论 | 新架构下 |
|---|---|---|
| **Bot 是什么** | domain 的一份副本 + 一份给定的职责。一行数据：`duties`（必填）、`description`、`tools`、模型、时限。没有类型，没有 `role_id`。预置 8 个与自己建的是同一种行 | **留**（这就是"领域"） |
| **角色类型** | 总管是 `meta`，Bot 是 `domain`。不是风格选择：`CanCall` 规定派 domain 的调用方必须是 meta | **留** |
| **路由没有手** | 总管工具面只有派活/查询/问答；强制角色不吃 `settings.top_level` 预挂载（三层：挂载 / Schema / Dispatch） | **留**（硬边界） |
| **Bot 不派兵** | 工具面不得含 `call_sub_agent*`。工单是唯一执行单元 | **留**（硬边界） |
| **完成 ≠ 验收** | 完成只到 `pending_acceptance`；`done` 只能经 Gate 的 `/accept` | **留**（硬边界） |
| **群 = 项目边界** | 群绑定一个已存在目录；总管只能派群成员 | **推翻** → 群降级为协作房间 |
| **一单一隔离** | 每张工单新起 Worker 实例 | **推翻** → 长驻（领域×项目） |
| **send_message 不给 Bot** | 理由「一单一隔离，没有兄弟可发」 | **推翻** → 加回，按群成员互通 |
| 旧角色 | 8 个固定角色已废弃，暂留到批次 K。只保留 `domain` 与轻量模型 | **留**（批次 K 未做） |

---

## 2. 代码现状（按包，符号名定位）

> 新架构落地时，下面的包与符号是改造挂点。行号会漂移，以函数名/类型名为准。

### 2.1 `internal/ticket` —— 状态机

12 个状态 + 12×12 迁移表（`machine.go`）。`Ticket.Validate()` 校 id/title/goal/status/depth/parent/attempt_no/ask_count。

状态：`backlog ready assigned running discussing pending_acceptance done failed cancelled stopped`（+ 归档标记）。
迁移表是**唯一**的合法迁移来源，`CanTransition(from, to)` 判定。

**新架构要加**：`ticket_kind = once | resident` 列（默认 `once`，存量行不改）；常驻态不走完成回调、不进 `pending_acceptance`。

### 2.2 `internal/superagent` —— 写路径与执行

| 文件 | 职责 |
|---|---|
| `core.go` | **工单状态唯一写入者**。`CreateTicket`（现含"群没有目录就不能开单"硬约束，**新架构要删**）、`Transition`、`UpdateTicketFields`（白名单列见下）、`SetStatusObserver`（播 `ticket_status` 事件，只进事件不进消息） |
| `gate_exec.go` | 命令分流：`/accept /return /cancel /status /discuss /resume` 落状态机，**不经模型**。`Gate.Redispatch`（`/return` 自动重派同一 Bot）、`Gate.NotifyWorker` |
| `executor.go` | attempt 派发与终态回填。`DispatchWorkerTask`（`worker=true` 时**刻意跳过**允许名单/依赖门/同名查重/热驻——**新架构要反过来走热驻**）。空 Bot 给可读错误 `ErrBotUnavailable` |
| `outbox.go` | 事务外盒：状态迁移与"回投一条消息"同事务入队，启动重放 + 3s 轮询，失败重试至 `dead`。**新架构要扩成双投递**（路由会话 + Worker 消息流） |
| `thread.go` | `POST /api/tickets/:id/thread`：运行中邮箱注入 / 终态同 ID 复活 / 无执行者 409 |
| `tickets_tool.go` | 路由的工单工具；`groupOf` 取会话的群作用域 |

`updateTicketAllowedCols`：`bot_id, title, goal, acceptance, work_dir, project_key, priority, budget_tokens, deadline_at`。

**写路径纪律（不可破）**：工单状态只有两个合法写入者 —— `superagent.Core` 与经 `Core.Transition` 的 Gate 命令执行器。HTTP 层不得直接写工单 SQL。

### 2.3 `internal/bot` —— Bot 与群

- `role.go`：把 system prompt 换成 Worker 通用纪律 + 职责 + persona；校验 Worker 工具面（拒派发工具）。
- `dispatchTools`：拒 `call_sub_agent*`。
- `idle_pool.go`：domain 热驻槽（Idle 加权 TTL、冷驻从 `agent_messages` 重建、唤醒、任务队列）。**新架构要启用它**（现有注释说与一单一隔离相悖）。
- 群：`bot_groups` / `bot_group_members`（migration 025）；`ProjectKeyForDir`（有 `.git` 取仓库根，否则取目录本身）。

### 2.4 数据表

| 表 | 迁移 | 关键列 |
|---|---|---|
| `bots` | 023 / 027 | `duties`（必填）、`description`、`tools`、模型、时限；`role_id` / `custom_post` 已退役 |
| `tickets` | 024 / 025 | `bot_id`（真列，assign 时先落列再迁移）、`work_dir`、`project_key`、`group_id`（ALTER 加列）、`attempt_no`、`ask_count`、`archived` |
| `ticket_attempts` | 024 | 每次尝试一行，含 `agent_id`、`status`、`summary` |
| `ticket_events` | 024 | 状态与审计事件 |
| `outbox` | — | 事务外盒，`dead` 状态 |
| `session_history` 增列 | 028 | `owner` / `kind` / `group_id` / `bot_id` |

**新架构要加**：`tickets.ticket_kind`；Worker 工作目录专用区（`workers_root`）。

### 2.5 API 契约（现状）

**Bot 管理**：`GET|POST /api/bots`、`GET|PUT|DELETE /api/bots/:id`、`GET /api/bots/catalog`（工具目录，`call_sub_agent*` / `merge_worktree` 永不出现在目录里）。

**工单**：`GET /api/tickets`（`?session_id=&status=`）、`POST /api/tickets`、`GET /api/tickets/:id`（返回 `{ticket, attempts, events, thread}`）、`POST /api/tickets/:id/command`（`accept|return|cancel|discuss|resume`）、`POST /api/tickets/:id/thread`。

**群**：`POST /api/groups/ensure`（按目录复用或建群 —— **新架构要删**）、`POST /api/groups/:id/auto-name`、群 CRUD 共 9 个端点。

**事件 kind**（新增时必须在 `web/src/utils/turns.ts` 分类 + `web/src/utils/eventStyles.ts` 的 `kindLabel` 补映射，漏补会直出英文 id —— 已知陷阱）：`ticket_status`（调试档，只驱动卡片不出气泡）、`ticket_result`、`ticket_notice`、`peer_ask`、`assistant_text`、`sub_agent_dispatch`、`sub_agent_done`。

### 2.6 前端事件三档分类（现状，仍有效）

| 档 | kind | 位置 |
|---|---|---|
| **推理** | `think` / `intend` | 思考链路盒（12px 灰，可折叠） |
| **Agent 发言** | `assistant_text`、`llm_result`、`message`、`peer_ask`、未知 kind、非终态系统提示 | 正文（`.md-article` 15px） |
| **调试/活动** | `prompt`、`token_usage`、`graph_step`、`wait`、`sub_agent_done`、`memory_recall`、`ticket_status`、`type=progress` | 折叠计「已折叠 +N」 |

判别一律用 **`kind || type`**（`prompt`/`system` 只有 type）。

---

## 3. 讨论模式（D3，已实现，仍有效）

| 项 | 落点 |
|---|---|
| 状态 | `running ↔ discussing`，经状态机迁移 |
| 通知 Worker | `Gate.NotifyWorker` / `threadMessage`；**通知失败不回滚状态迁移** |
| 只读硬门 | `tool.Registry.Dispatch` 在副作用前查 `InDiscussMode(ctx)`，非白名单返回可读文案 |
| 实时性 | `Executor.Run` 经 `tool.WithDiscussGuard` 注入**闭包读取器** —— 状态一变立即生效，不用重建 ctx / 重启 Agent |
| 白名单（真实注册名） | `ReadFile ListDir SearchInFiles ReadMedia GitStatus GitDiff GitLog GitBlame search_block_memory search_knowledge ReadSharedMemory list_skills load_skill tool_catalog ask_user send_message ShowArtifact widget_list get_ticket list_tickets list_bots list_models list_roles` |
| 无参命令 | `/discuss` 只认 `running`；`/resume` 只认 `discussing` |
| 自由文本 | `/discuss 先别改文件，跟我说说打算怎么做` 当说明处理；`soleTicketIn` 只在**恰好一个**候选时套用，多候选保持歧义不改单 |

**用白名单不用黑名单**：可写工具的形态太杂，黑名单不可靠。

---

## 4. 已验证的真跑结论（2026-12-05）

`g-a69c51817096` 全链路：建群 → assign → Worker 数了 19 个 Go 文件 → `pending_acceptance` → 群回执 → `/accept` → `done`；`/return` 自动起 attempt 2 并再次到 `pending_acceptance`。

D3 命令层真库验证：`running → discussing → running`，两条状态事件都落了。

**真跑才暴露的三个洞**（读代码看不出来）：
1. `assign_ticket` 此前只把 `bot_id` 写进审计 detail，执行器读列 → 空 role → `role "" not allowed`。**先落列再迁移**。
2. 强制角色吃了 `settings.top_level` 预挂载，`web_search` 出现在"没有手"的总管工具面。三层都要挡。
3. `Executor` 遇空 Bot 报 `role "" not allowed`，用户看不懂。改成 `ErrBotUnavailable: 工单 %s 没有执行 Bot（先用 assign_ticket 指定）`。

---

## 5. 删掉了什么、为什么

| 删除的文档 | 原因 |
|---|---|
| `计划_SuperAgent与Bot模式重构.md`（1353 行，v0.8） | 群聊架构总计划。核心口径（群=项目边界、一单一隔离、群成员限制）已被新架构推翻；仍有效的部分摘入本文 §1–§2 |
| `计划_SuperAgent后续执行计划.md`（311 行，v0.1） | 批次 A–K 的下一步计划。批次 E（私聊派活）、G（记忆）、H（事件）、I（验收工作台）、J（例行任务）、K（删旧路径）**在新架构下要重新排**；未做的批次清单见 [进展](进展_SuperAgent与Bot模式.md) §5 |
| `设计文档_SuperAgent与Bot模式.md`（692 行，v0.8） | 详设（DDL / API / 提示词骨架）。DDL 与 API 已实现，代码即真相；表与端点清单摘入本文 §2.4–§2.5 |
| `设计_总管直聊入口.md`（463 行） | 群聊版入口设计，已被新架构整体作废 |
| `Figma提示词_总管直聊UI.md`（285 行） | 群聊版界面提示词。变量集与 `Bubble`/`NavItem`/`InputBox`/`Chip` 组件已被新包 [Figma提示词_SuperAgent界面](Figma提示词_SuperAgent界面.md) 沿用 |

**批次 F（冻结任务集基线）是唯一需要保留的未完成项**：它要求"在冻结任务集上对比才能删旧路径"，与架构无关，纯属测试基线。8 个 fixture 仓库在 `D:\bma-eval\`（已建），步骤见 `doc/eval/superagent-baseline.md`。**新架构 S7 删旧代码前仍需跑它**。

---

## 6. 保留的文档

| 文档 | 定位 |
|---|---|
| [设计_SuperAgent架构](设计_SuperAgent架构.md) | **新架构定稿**（路由 + 领域×项目长驻 Worker + 目录按需建 + 常驻任务） |
| [Figma提示词_SuperAgent界面](Figma提示词_SuperAgent界面.md) | 新架构六屏画法 |
| [进展_SuperAgent与Bot模式](进展_SuperAgent与Bot模式.md) | 已交付清单、定稿口径、下一阶段工作、待拍板事项 |
| [变更](变更.md) | 逐批次改动流水（第十六至三十批是本系统的一手来源） |
| `doc/eval/superagent-baseline.md` | 冻结任务集基线方法（批次 F） |
| 本文 | 已实现系统的现状摘要（删旧文档后的书面记录） |
