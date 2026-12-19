# SuperAgent 与 Bot 模式 — 进展与下一阶段

> **快照：2026-12-05，代码 `26d5acd` + 入口改版（总管直聊）。** 本文只回答两件事：现在做到哪了，接下来做什么。
>
> **⚠️ 路线推翻（2026-12-05）**：群聊架构作废。用户定版改为 SuperAgent 架构 —— 消息给路由 → 路由派给
> **独立长驻 Worker**（每个是基于 pi 的 agent，有领域、有自己的上下文）→ Worker 完成后同时给路由与用户发
> 完整报告 → **界面只显示路由的一句话 + 「前往详细报告」按钮**。群降级为「多 Worker 协作房间」，按需由路由拉。
> 新口径见 [设计_SuperAgent架构](设计_SuperAgent架构.md)（架构定稿）+ [计划_SuperAgent实施计划](计划_SuperAgent实施计划.md)（S1–S7 逐步实施）+ [Figma提示词_SuperAgent界面](Figma提示词_SuperAgent界面.md)（六屏画法）；
> 旧口径（群聊版设计 / 计划 / 详设 / Figma 包，共 5 份 3104 行）已删除；仍有效的部分摘入
> [摘要_已实现的SuperAgent与Bot模式](摘要_已实现的SuperAgent与Bot模式.md)。
>
> **已拍板（2026-12-05）**：A1 —— Worker 是本仓库 Go Agent 改长驻（不是 pi 子进程）；Worker 上下文 = **领域 × 项目**；
> 任务可以**没有工作目录**，需要落盘时 Worker 在安装目录下的专用区（`workers_root`，默认 `<BMA_HOME>/workers/`）里按需创建
> `<bot_id>/<project_slug>/`；任务分**一次性**与**常驻**两种形态（常驻态是新增维度，`ticket_kind` 列）。
> 本文「已交付」表里的群聊相关交付（群入口、按目录 ensure、群信息侧栏）在新架构下降级或删除，但**工单状态机、
> Core、Gate 命令、验收纪律、讨论模式硬门、@Bot、线程留言全部保留**。
>
> 设计与取舍不在这里重复：新架构见[设计_SuperAgent架构](设计_SuperAgent架构.md)，**已实现部分的现状**（包/表/端点/状态机/讨论模式/事件分类）见[摘要_已实现的SuperAgent与Bot模式](摘要_已实现的SuperAgent与Bot模式.md)。逐项改动见[变更](变更.md)第十六至三十批。
>
> 本文的数字是写这一天实测的。之后每交付一批，更新这里的状态；批次详单仍在后续执行计划里。

## 0. 一页结论

**链路通了，真模型跑过一整圈：群里说一句话 → 总管开单 → 派给 Bot → Worker 干完 → 待验收 → 群回执 → `/accept` 到 done，退回返工也能自动重派重做。**

上一轮的唯一硬断点（`Executor.FinishAttempt` 没有调用方）已由 B3 接上：子 Agent 终态出口
回调工单执行器，`done`/`unverified` → `pending_acceptance`，`failed` → `failed`。同时补了
群归属（会话带 `group_id`，工单落到群、成员校验生效）、总管每轮的【群成员名册】与
【工单索引】、以及两项硬门（Bot 并发上限、工单目录必须在群目录内）。`prompts.Version`
升到 `20261204-1`。

```
你说话
  → 总管开单          有测试。提示词已对齐 D25（群=项目边界 / 目录匹配 / 群内挑人 / 先看工单索引）
  → 派给群里的 Bot    有测试。群 ID 随会话 runCtx 注入，成员校验不再空转
  → Worker 干活       **真跑通过**（B0，2026-12-05）：实跑两张单，19 / 21 个 .go 文件都对上
  → 完成              已接通（B3）：终态回调把工单推到「待验收」，带尝试号 fence
  → 待验收、回执      已接通（B4）：状态迁移与回执入队同事务，3 秒轮询投递进群
  → 验收 / 退回       已接通（B5）：/accept 到 done；/return 退回后**自动重派同一 Bot**（attempt+1）
```

真跑暴露的三个接线洞（`56caf59`、`c9f4ea8`）都已修：`assign_ticket` 没把 `bot_id` 写进列、
总管吃到顶层预挂载的 `web_search`（"没有手"失效）、退单后无人接手。见[变更](变更.md)第二十七批。

| | 今天的状态 |
|---|---|
| 你能做的 | **打开就是总管**（侧栏第一项，落地页）：不用建群、不用选目录、不用勾人，直接说需求——系统按默认目录自动 `ensure` 一个群（已有则复用）并把启用中的 Bot 全量拉进去，总管自己挑人或复用已有工单。说完出工单卡，Worker 干完贴回执，`/accept` `/return` `/cancel` `/discuss` `/resume` `/status` 直接生效。群 / 花名册 / 工单退到侧栏下面当后台。`agent.bot_mode_enabled` **已默认开**（只对挂群会话生效，改回 false 即回旧路径） |
| 你还不能做的 | 私聊派活（E）、问答卡（D4）、工作台（I）；`/stop` `/pause` 未接线；线程**消息流**尚未在页面上按线程折叠展示（现在是工单详情里一个留言框 + 既有 Agent 消息面板） |
| 下一步 | D4（问答卡）→ F（冻结任务集基线）→ E（私聊派活）→ 其余批次。**注意**：ARK 账号本周配额已耗尽（2026-12-07 00:00 重置），真模型端到端验证要等它恢复 |

## 1. 已交付

| 提交 | 交付了什么 |
|---|---|
| `d711a20` `74db8f1` `510fc72` | 剔除 TUI；Phase 0 预研；角色类型判定取代 39 处 ID 硬编码 |
| `3514924` `95796a8` `a759d98` `632ca97` `a16acad` `687ae44` `759f808` `f4f41e5` | Bot 骨架；工单状态机与三表；Gate 与 Core；Executor；总管角色；工单工具；bootstrap 接线 |
| `9fa4b4e` `96372f5` | 群 = 项目边界（migration 025，9 个端点）；群边界闸门（`tickets.group_id`） |
| `1b37a85` `f3a726a` `9c8443b` | 批次 A：注册 `bot:*` 运行时角色；总管工具面与 yaml 对拍；总管硬门不依赖开关；项目键归一化 |
| `ce5ebfe` `4269ba2` `3248700` | D26：总管 meta、Bot domain；「Bot 不派兵」由测试锁住；派发门禁放行 Bot |
| `f5d8df4` | 工单派发入口 `DispatchWorkerTask`：跳过允许名单、同名查重、依赖门、热驻。旧入口不变 |
| `3b7d577` | D27：Bot = domain 副本 + 职责；`role_id` / `custom_post` 退役（migration 027）；`prompts.BotWorker`；播种只补缺；派发时的职责边界取 Bot 的职责 |
| `905f27b` `3c039e3` | 入口开关 `agent.bot_mode_enabled`（默认关）与启用判定 |
| `45de388` | 批次 B 前半：B3 完成回调（`TaskBinding.TicketDispatch` + `WithTicketFinisher` + `FinishAttemptByStatus`）；B1 会话群作用域（`session_history` 增 owner/kind/group_id/bot_id，migration 028）；B2 总管尾部上下文（【群成员名册】+【工单索引】、`list_bots` 只列群成员、提示词对齐 D25）；B6 两项硬门（Bot 并发上限、工单目录必须在群目录内） |
| `1f67cd1` | 批次 C 前半：群列表/建群、群页（成员、群内发言入口、工单卡）、Bot 花名册与编辑器、工单列表与详情抽屉；新增只读 `/api/tickets` 与 `/api/tickets/:id`；会话摘要透出 `kind/group_id/bot_id` |
| `c28fdfc` | 微信式界面改版：群聊页（群列表 + 聊天窗口 + 群信息侧栏，工单卡进对话流）、花名册通讯录式、工单左列右详情；群会话在群页里聊，不再跳会话页 |
| `4ca4147` | 群名按群里第一句话自动命名为「××工作群」，建群可留空；清空 19 条历史会话 |
| `7c71c17` | 群名改由轻量模型读懂需求后取名（截字方案删除）；新增 `POST /api/groups/:id/auto-name` |
| `69085e1` `c104a09` | 角色提示词瘦身：DomainAgent −77%、MetaAgent −73%、BotWorker −67%；机器契约标记不动 |
| `4a95379` | **闭环补齐**：B4 群回执（outbox 表 + 迁移同事务入队 + 启动重放/轮询，回执以 system 消息 + `ticket_result` 事件进群）；B5 控制命令（`Gate.ExecuteCommand` 落 `/accept /return /cancel /status`，**唯一到 done 的路径**；群消息拦截 + `POST /api/tickets/:id/command` 同一条写路径 + 工单页操作条）；四处断头（wall_clock、spent_tokens、answer_ticket 唤醒、总管只对群会话生效、并发计数按 owner）；`close_ticket`；真库测试一跑就红四类问题全修（含 SQLSTATE 23505 判重、夹具隔离 + `TestMain` 自清理） |
| `56caf59` | **B0 真跑第一轮修洞**：`assign_ticket` 把 `bot_id` 落到列（此前只进审计 detail，执行器读列→空 role→`role "" not allowed`）；强制角色（总管）不再吃 `settings.top_level` 预挂载（`web_search` 曾出现在"没有手"的总管工具面）；`Executor` 遇空 Bot 给可读原因 |
| `26d5acd` | **D3 讨论模式**：`/discuss` `/resume` 落状态机（`running ↔ discussing`）+ 给 Worker 投话；`tool.Registry` 硬门按工单状态只放行只读白名单（闭包读取器，状态一变立即生效）；命令解析修正（整句当说明、候选集按命令分）；工单页多两个按钮 |
| `97d9c15` | **D1/D2 最小面**：`POST /api/tickets/:id/thread`（运行中邮箱注入 / 终态复活重跑 / 无执行者 409）；`GET /api/tickets/:id` 带 `thread.agent_id`；`@Bot` 按群成员名解析后投进它的在办单（最长前缀 + 边界，失败回候选名单）；`TicketDetail` 增留言区 |
| `8761bf5` | **C2 后半（事件档）**：`Core.SetStatusObserver` 在每次建单/迁移后播 `ticket_status`（元数据进 `detail_json`）；`AppendTicketStatusEvent` 懒恢复会话后再落事件（回合结束后的 `/accept` 也能播）；群页收到工单类事件即去抖重拉，6 秒轮询降级为 20 秒兜底 |
| `c9f4ea8` | **B0 收口**：`/return` 退回后自动重派同一 Bot（`Gate.Redispatch` + `cmdReturn` + `redispatchCtx` 补父 Agent 身份）；总管提示词去掉"退回后要 assign"；6 个真库用例补 DSN 未设即 skip |

## 2. 定稿口径

| 决定 | 结论 |
|---|---|
| Bot 是什么（D27） | **domain 的一份副本，加一份给定的职责**。一行数据：`duties`（必填）、`description`、`tools`、模型、时限。没有类型，没有 `role_id`。预置 8 个和自己建的是同一种行 |
| 角色类型（D26） | 总管是 `meta`，Bot 是 `domain`。这不是风格选择：`CanCall` 规定派 domain 的调用方必须是 meta |
| Bot 不派兵 | 工具面不得含 `call_sub_agent` 等派发工具。工单是唯一执行单元 |
| 入口（D25） | 没有统一的大群，平时直接对总管下指令。工单落在哪个群：明确指定优先，其次按工作目录匹配，都没有就问一次或建议建群。不猜，不自动建群，不自动建目录 |
| 群（D19–D24） | 群 = 项目边界，绑定一个已存在的目录；同一目录允许多群；总管只能派群成员 |
| 旧角色 | 8 个固定角色已废弃，暂留到批次 K。只保留 `domain`（Bot 的复制来源）和轻量模型（只做摘要与压缩） |

## 3. 链路现状

| 环节 | 状态 | 依据 |
|---|---|---|
| 总管开单 | 写完，有测试。**提示词已对齐 D25**：群=项目边界、目录不匹配就问一次、只在群成员里挑人、开工单前先看【工单索引】 | `pkg/prompts/fixed_roles.go` 的 `BotRouter`（v `20261204-1`） |
| 群边界 | 写完，有测试。**总管入口会话现在带群**（`CreateRequest.GroupID` → 会话 → `tool.WithGroupID` → create_ticket/assign_ticket），成员校验不再空转；群不存在则建会话失败 | `agent/service_react.go`、`superagent/tickets_tool.go` 的 `groupOf` |
| 派发 | 写完，有测试，**没实跑**。读代码找到的四处拦截都已解决 | `DispatchWorkerTask`（`f5d8df4`） |
| Worker | 写完，**没实跑**。提示词是 Worker 纪律 + 职责 + 人设，工具是 Bot 自己的工具面 | `superagent/executor.go` |
| 界面 | **C 前半 + 微信式改版已交付**：群聊页（群列表 + 聊天窗口 + 群信息侧栏，工单卡进对话流）、通讯录式花名册、工单左列右详情。群页自己接 SSE，分类口径复用 `turns.ts` | `web/src/views/groups/`、`web/src/views/bots/`、`web/src/views/tickets/`、`web/src/components/{GroupAvatar,BotAvatar,TicketDetail,BotEditorDialog}.vue` |
| 完成 | **已接通（B3）**。子 Agent 终态出口经 `Dispatcher.WithTicketFinisher` 回调 `Executor.FinishAttemptByStatus`：done/unverified → `pending_acceptance`，failed → `failed`+last_error，cancelled → `cancelled`；旧尝试与已退工/已取消的迟到完成只收尾 attempt 行 | `subagent/continuation.go`、`superagent/executor.go`、`bootstrap/superagent_wire.go` |
| 回执 | **已接通（B4）**：状态迁移与入队同事务，`outbox` 启动重放 + 3s 轮询投递；回执进群聊（system 消息 + `ticket_result` 事件），失败重试至 dead | `superagent/outbox.go`、`agent/group_notice.go` |
| 控制命令 | **已接通（B5）**：`/accept` `/return` `/cancel` `/status` 在群会话里直接落状态机（不经模型），`POST /api/tickets/:id/command` 走同一条路径（Gate → 状态机） | `superagent/gate_exec.go`、`server/tickets.go` |

另有三处「写了但没生效」，本批消掉两处：

- ~~总管看不到【工单索引】和【群成员名册】；`list_bots` 列的是全部 Bot~~——已注入并按群过滤。
- ~~Bot 的并发上限 `max_parallel`，Core 没有校验~~——已在 `ready→assigned` 判。
- ~~Bot 的 `wall_clock_min` 存了、校验了，但 `Executor` 没传给派发~~——已传（`4a95379`）。
- ~~`spent_tokens` 永远 0~~——已按会话用量基线求差累计（`4a95379`）。
- ~~`answer_ticket` 只改状态、Worker 收不到答复~~——提问标 `waiting_human`，答复经 `MessageAgent` 真投（`4a95379`）。

## 4. 打开开关会发生什么

把 `config/config.yaml` 的 `agent.bot_mode_enabled` 改成 `true` 并重启后：

- 启动日志出现 `supervisor: 会话顶层入口 = bot_router（工单 10 个工具已就绪）`。不满足条件时打印 `supervisor 入口未启用:` 加原因。
- **所有会话**的顶层都变成总管，包括续跑的旧会话。顶层角色是每一轮解析的，不是只在建会话时决定。关掉开关重启即恢复。
- 总管的工具面是 12 个名字：10 个工单工具，加 `ask_user` 和 `send_message`。`WriteFile` 这类执行工具会被硬门拒绝。
- 按代码走读，Worker 会被拉起来跑；跑完经 B3 回调把工单推到 `pending_acceptance`（或 `failed`）；对话流里的工单卡状态会同步，群信息侧栏的「工单」页签也会亮出待处理数；但**结果摘要不会作为一条消息回到群里**（回投是 B4）。
- 只有 **带 `group_id` 的会话**才做群成员校验与【名册/工单索引】注入；普通会话的工单不挂群（老路径），只适合试验。

所以现在打开，只适合看着日志和数据库做实跑，不适合日常使用。

## 4.1 打开开关后能做什么（`c9f4ea8` 之后的准确口径，已真跑验证）

- 群会话顶层才是总管（其余会话仍按档位解析顶层角色——开关不再"污染"普通会话）。
- 群里说一句话 → 总管开单派工 → Worker 完成后**群里出现一条回执**（"【工单完成·待验收】标题 / 摘要 / 验收指引"）。
- 群里（或工单页按钮）`/accept` `/return` `/cancel` `/status` 直接生效，不经模型；验收是唯一到 done 的路径。
- Worker 提问会把工单标成「等待你答复」，答复经邮箱/复活真正送回 Worker。
- 群里 `/return` 退回后**系统自动重派给同一个 Bot**（退回理由会带给它），不需要总管再 assign；
  重派失败会停在待派发并在回复里说明原因。
- 工单事件档已补齐：每次建单/迁移播一条 `ticket_status`，群页即时刷新工单卡；REST 轮询降级为 20 秒兜底。

## 5. 下一阶段工作

按这个次序，前一项完成再做后一项：

0. ~~配 Key → 打开 `agent.bot_mode_enabled` → 重启 → 实跑一张工单~~ —— **已完成（2026-12-05）**，七件事的结论：
   派发过门 ✓；树上出现 `bot:bot_test_assistant-N` 节点 ✓；Worker 提示词是纪律+职责 ✓；
   并发上限拒第二张（单测覆盖）✓；中文 Bot 显示名通过 ✓；开关关掉时普通会话零影响 ✓；重启无补齐日志 ✓。
   遗留：下面 B0 记的那条"退回后谁重派"已由自动重派解决。做法：建群、拉 Bot 入群、建 `kind=superagent_home` + `group_id` 的总管会话，打开开关并重启，对总管说一句话，看日志和 `tickets` 表。要回答七件事：
   1. 派发能不能过权限门（总管 meta 派 Bot domain）。
   2. `assign_ticket` 之后，会话树上有没有 Worker 节点，`task_id` 是否等于 `ticket_id`。
   3. Worker 的系统提示词是「纪律 + 职责」，不含 `call_sub_agent`。
   4. 同一个 Bot 连派两张单，第二张应被 **Core 的并发上限**拒（`max_parallel=1`），而不是被内核同名查重拒。
   5. 中文领域名校验对 Bot 的显示名是否通过。
   6. `auto_dispatch_enabled: false` 与 `logical_task_mode: shadow` 对受控入口有没有副作用（B3 已让工单回写不依赖 `attemptFinish`）。
   7. 重启之后，播种日志里没有新的补齐动作。
   8. **新加**：Worker 结束后工单到 `pending_acceptance`，`ticket_attempts` 行状态为 `done`/`unverified`，summary 带内容；总管的下一轮能看到【工单索引】里这张单的新状态。

   时间盒到了还有新的拦点，就停下来把清单发给你，不闷头改内核。
2. **回执与控制命令**（B4、B5）：状态迁移和「回投一条消息」同事务记账（`outbox` 表），重启后补投；`/cancel` `/accept` `/return` `/status` 不进模型，直接落状态机；启动时做一次会话树与工单的对账。另：开工单前的同任务查重（提示词已提示，代码要兜）。
3. **界面**（批次 C）：**前半 + 微信式改版已交付**——群聊页、通讯录式花名册、工单页。**还没做**：工作台（「等我处理」的集中入口）、私聊、群页里直接 @ Bot。等 B0/B4/B5 收尾，再把开关改成默认打开。
4. **基线**（批次 F）：8 个冻结任务，用现役模式跑，可与上面并行，硬截止在删旧路径之前。需要真实模型 Key。
5. **旧角色退役**（批次 K）：8 个旧角色的字面量在生产代码里还有 38 处，分布在 9 个文件。门禁：基线达标，且总计划 §9.2 六条全部满足。

## 6. 需要你拍板的事

| # | 事项 | 我的建议 | 什么时候要有结论 |
|---|---|---|---|
| 1 | 实跑和基线用哪个模型的 Key、什么时候给 | 越早越好，两件事共用 | 实跑之前 |
| 2 | 在会话里 @ 某个 Bot 派活，要不要跳过总管直接开工单 | 放到批次 H 再做 | 批次 H 之前 |
| 3 | 要不要「新建目录并建群」的入口 | 给。只在你点名的绝对路径下建目录，不做 `git init` | 批次 C 之前 |
| 4 | 私聊派出去的活，进不进总管的【工单索引】 | 只进工作台 | 批次 E 之前 |
| 5 | 行尾策略（见第 8 节） | 定一条规则，单独一次提交归还 | 下一次批量提交之前 |

后续执行计划里「B0 第 2 处拦点怎么解」已经有结论：总管用 meta（`ce5ebfe`）。

## 7. 验证与备忘

```bat
set GOTOOLCHAIN=local
set TICKET_TEST_PG_DSN=<本机开发库>
set BOT_TEST_PG_DSN=<同上>
go build ./... && go vet ./...
go test ./internal/... ./pkg/... -count=1 -p 1
```

- 两个 DSN 不设，真库测试自动跳过（`superagent` 的工具类用例会因此报 `core: not ready`——这是旧环境现象，不是回归）。全量一律加 `-p 1`。
- 测试资产（顶层测试函数数）：`superagent` 61、`ticket` 16、`bot` 16、`store` 的 Bot / 群 / 工单三组 28（真库）；批次 C 前半新增 4 条 `server` 工单端点用例。前端以 `vue-tsc -b` + `vite build` 为门。
- 已实测通过（本机无 DSN）：`agent` / `domain/subagent` / `bootstrap` / `team` / `server` / `plugins` / `bot` / `ticket` / `store` 全量；`server` 的 `TestTicket*` 四条。
- 已知不稳定/环境性、与本重构无关的测试：`workflow.TestEngineCircuitBreaker`、`checkpoint.TestConcurrentCaptureSameWorkspace`、`agent.TestAskUserBatchFlow`、`TestDispatch_L0*`；本机另缺 `@vue/compiler-sfc`，`domain/edit` 与 `domain/tool` 的两条语义编辑用例在 HEAD 上也红。红了先单独重跑确认。
- `migrations/028_session_scope.sql` 作为迁移脚本没有单独执行过。新列是启动时 `EnsureSessionHistorySchema` 补的（真库测试走的就是这条路）。
- 界面的手工核对：headless Chrome 截图看花名册/群列表/群详情/工单页；`-webkit-line-clamp` 在当前 Chrome 上不裁切的问题已用"职责全文展示"绕开，工单页状态下拉补了 placeholder。
- 提示词版本 `pkg/prompts.Version` 现为 `20261204-3`（总管补「验收是用户的事」「关单」，工具面 12→13）。
- 真库测试现在会**自清理**（`superagent` 的 `TestMain`）：只删 `owner LIKE 'u\_%'` 与固定夹具 session 的行；跑完 dev 库 `tickets` 归零。

**前端视觉体系（第二十六批，2026-12-04）**。全站从「后台表单 + el-card」与「微信式」两套混杂的语言，统一到一套现代工作台风格（细边框、极弱阴影、高信息密度、中性灰阶 + 单一靛蓝强调色），浅/深双主题都保留。

- 底座：`web/src/style.css` 的 `--bma-*` token 体系重写 + `web/tailwind.config.js` 语义色映射 + `wb-*` 通用原子类层。**页面里不再写 `bg-blue-400` / `text-red-500` 这类固定色阶**——它们在深色主题下会失真；新增样式一律用 `bg-card` / `text-ink` / `border-line` / `bg-primary-soft` / `bg-warning-soft` / `text-danger` 等语义类。
- 覆盖范围：全局底座 + 应用外壳 + 核心 6 页（首页 / 群聊 / 花名册 / 工单 / 工作目录 / 会话）结构重做，逻辑零改动；其余 14 页靠继承 token 自动跟上配色（已截图核对记忆中心、技能库、插件、系统设置，无破版）。
- 尚未做结构改造的页面：记忆中心、技能库、插件、界面部件、外部 Agent、知识库、用户画像、人格配置、会话历史、定时任务、工作流编排、自动调度、流程编排、系统设置。它们目前只是配色跟上，布局仍是旧风格。
- 前端门禁不变：`vue-tsc -b` 零错误 + `vite build` 通过。改动 41 个文件，+1964 / −1160，未提交。

## 8. 工作区状态与遗留

**行尾幻影**。`git status` 报 214 个文件已修改，其中没有一处是内容改动：`git diff --ignore-cr-at-eol --stat` 输出为空。213 个是「索引里 LF、工作区 CRLF」，1 个工作区混合行尾。`core.autocrlf` 没有设置。没有未跟踪的文件。

- 提交时只 `git add <具体路径>`。`git add -A` 或 `git commit -a` 会把约 5.6 万行行尾翻转卷进提交。
- 索引里另有 214 个文件本来就是以 CRLF 提交进仓库的。`config/roles.yaml` 是混合行尾：`3b7d577` 之前就是 278 行 CRLF 加 30 行 LF，那次加的 10 行注释是 LF。
- 更正：上一轮说的「15 个桌面与打包改动属于别的批次」不成立，它们都是行尾差异。
- 要消除，需要先定行尾规则（例如 `.gitattributes`），再单独一次 `git add --renormalize .` 提交。没有动，等你定。

**只记录、不修的既有问题**：`doc/变更.md` 的 `[SEP]` 缺陷；文档地图 4 条路径映射错；`knowledge_store.go` 等 gofmt 不合规；sqlfluff 的既有 DDL 告警；`internal/store` 层级倒置。

**后续执行计划里过时的数字**：它的「现状基线」是 2026-12-02 的（43 个包通过，`superagent` 55 条，`bot` 14 条）。以本文为准。

## 2026-12-06 路由页 / 历史页分工落地

用户定调（经两轮确认）：

| | 路由页 | 历史页 |
|---|---|---|
| 定位 | **工作台** | **账本** |
| 内容 | 最近 N 轮（默认 3，可配，跨天不重置） | 按天 → 按每次用户发送（轮次） |
| 空闲态 | **不显示任何历史**（设计稿 A 屏原样） | — |
| 回传后 | 页面保持不动（不刷新不跳转） | — |
| 新命令 | 更早的轮次挤出视图（**不删数据**） | 全部保留 |
| 点击 | 「前往详细报告」→ Worker 页 /「完整对话与监控」→ `/session` | → `/session?id=&view=monitor` |

关键实现决策：
- 轮次的拆分单位是 `session_events` 的一条 `type='user_message'`，**不是 session**（实测单会话最多 31 轮、跨 11 天）。
- 新增 `GET /api/history/turns?days=&limit=&q=`：一条 SQL 用 `LEAD()` 窗口函数做轮次投影，回执 `router_reply` 优先、`ticket_result` 次之。
- 路由页不跳转：首次发送建会话后直接 attachStream，后续发送走 `sendMessage` 同一会话。
- 配置在设置页「路由页显示范围」，存 `localStorage bma:router-recent-turns`。

已修的两个坑：
- `ticket_result` 落库 `type='system'`（不是 `message`），按 type 过滤会把回执全部查空 → 改成只按 `kind` 过滤。
- `fetchJson` 内部已拼 `/api`，api 文件里传 `/api/xxx` 会变成 `/api/api/xxx` → 静默 404。

## 2026-12-07 派工死循环收口（`ac26638`）

用户实测「安排任务后卡十几分钟，路由页还是原样」，暴露出四环相扣的死循环。修完后的**行为契约**（后续改动别破坏）：

| 场景 | 修前 | 修后 |
|---|---|---|
| 派给一个没有运行时角色的 Bot | 工单被推成 `assigned→failed`，模型只能 reroll | **预检拒绝，工单留在 `ready`**，文案列出真正能派的 Bot |
| `create_worker` 用了不存在的工具名 | 脏 Bot **落库**进名册，事后 `unknown role` | **当场拒绝**，库与名册都不被污染 |
| `unknown role` / 预检拒绝的分类 | `validation_rejected`（累计 5 次触发 loop guard 强退） | `execution_failed`（不累计） |
| 任务失败退出后的路由页 | 永远停在「正在安排…」 | **红色失败卡**（原因 + 引导重说 + 看过程） |
| 刷新时唯一可恢复的会话是 `error` | 空白页 | 接上它并显示失败原因 |

三条写代码时要守的规矩：

1. **预检必须在任何状态写入之前**——一次注定失败的派发不该改变工单状态。
2. **凡「先落库再校验」都要问：校验失败时库是不是已经被污染了。** `BotCreate` 原先就是这个毛病。
3. **前端"还在跑"的默认分支必须有退出条件。** 只靠「有没有回执」判断在途，
   遇到失败退出（没有回执）就永久挂起，用户感知是"卡死"而不是"报错"。

存量清理：6 个引用了不存在工具（`web_search` / `http_get` / `SearchWeb`）的 Bot 已 `enabled=false`。
其中 `bot_scout` 等内置 Bot 的工具面是合法的，注册正常。

遗留（未做 / 已做）：
- ~~**每轮持久化**~~ **已做（2026-12-19）**：`tool_result` 后增量 append（`eventSeqPersisted` 水位），
  崩溃最多丢当前工具调用；真库用例 + 真模型冒烟通过，见 `doc/变更.md` 2026-12-19（二）。
- **Worker 跨任务记忆**：`(bot_id, project_key)` 上下文是否复用，待拍板。
- **无工单直聊**：只有 `agent_messages` 没有工单的 Bot（如 `bot_test_assistant`）目前输入框禁用。

## 2026-12-19 报告卡产物数据源（artifacts）

报告卡此前只有一句话 + 正文细节 + 元信息，**本次交付的图/视频/文件没有入口**。
`ReportCard.vue` 早就支持 `artifacts` prop，缺的是后端回执 detail 里的字段。

查到的根因不是"少拼一个字段"：ShowArtifact 的产物只落在 `session_events`，
而 Worker 跑在路由会话收口之后时 `handleToolEvent` 会丢弃非运行会话的事件；
同时 agent 适配器把 `tool.Result.Artifacts` 直接丢了。所以改为随执行结果走内存：

```
ToolResult.Artifacts → ReactResult.Artifacts
  → Dispatcher ticketFinisher(..., artifacts)
  → Executor.FinishAttemptByStatus(..., artifacts)
  → outbox detail.artifacts → ReportCard / RouterTurn
```

- 新字段均 `json:"-"`：不进模型上下文、不写历史、不落库，零迁移。
- ReAct 侧同路径最新覆盖并移到末尾，上限 20；回执侧再收口到 4 个、
  去空路径/去重/剥 widget 的 `Data`。
- 路由页 `RouterTurn` 补产物链接区（此前只有对话页的 `ReportCard.vue` 支持）。

测试：agent/subagent/superagent 三包相关用例 + `npm run build` 全绿。
遗留：同一工单多次 ReAct 重试只保留最后一轮 run 的 artifacts（常规单轮交付不受影响）。

## 2026-12-19 每轮事件持久化（tool_result 后 append）

`persistEvents` 原先只在轮次开始/终态调用，中途崩溃会丢掉整轮工具轨迹。现在会话维护
`eventSeqPersisted` 水位（恢复时取 DB 最大 seq，补合成中断事件之前），
`handleToolEvent` 在每次 `tool_result` 后调 `persistEventsIncremental`：
只写 `seq > 水位` 的事件，成功才推进水位；`SaveEvents` 的 `(session_id,seq)`
唯一键保证并发/重试幂等。全量与增量共用同一张字段转换表。

- 崩溃最多丢“当前工具调用”这一小段；tool_call 与结果同批写入。
- 失败只告警不阻断工具返回；下一轮全量 persist 仍会补。
- 真库用例 `TestPersistEventsIncremental_PG` + 真模型 RunCommand 冒烟（`session-…-109`）通过。
- 已知边界：内存窗 >500 条时 `trimDebugEvents` 可能裁掉从未落库的早期事件；
  正常路径每个 tool_result 已落库，不会触发。
