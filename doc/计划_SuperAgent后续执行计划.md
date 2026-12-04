# 计划：SuperAgent 与 Bot 模式 — 后续执行计划

> **状态：v0.1（2026-12-02）。** 承接[总计划](计划_SuperAgent与Bot模式重构.md) v0.7。总计划回答「做成什么样、为什么这样设计」；本文回答「从现在的代码出发，下一步做什么、做到什么程度算完」。
>
> 代码事实来自 2026-12-02 对工作区的核对（提交 `88f2f2d`），以路径 + 符号名为准，行号会漂移。总计划附录 D 有命名对照与「写了但没生效」清单。
>
> **工期是粗估**（沿用总计划的口径，仅用于排序）。每批可独立提交、独立验收。
>
> **进展快照（2026-12-04）**：现在做到哪了、接下来做什么，见[进展_SuperAgent与Bot模式](进展_SuperAgent与Bot模式.md)。本文 §0、§1 的数字是 2026-12-02 的，以快照为准。

## 目录

- [0. 一页结论](#0-一页结论)
- [1. 现状基线](#1-现状基线)
- [2. 每批都遵守的规矩](#2-每批都遵守的规矩)
- [3. 批次详单](#3-批次详单)
- [4. 关键路径与门禁](#4-关键路径与门禁)
- [5. 需要你拍板的事](#5-需要你拍板的事)
- [6. 风险](#6-风险)

---

## 0. 一页结论

**现在在哪**：零件齐了，**链路已闭到“待验收”，但还没实跑过**。工单状态机、Core、Executor、10 个工单工具、总管的角色与提示词、群的两张表与 9 个端点、会话群作用域（`group_id`）都已落地并有测试（`superagent` 61 条、`ticket` 16 条、另有若干真库测试）。但：

- **总管从没被真实模型跑起来**——代码已能把 `bot_router` 作为顶层启动，但没起服务实测；Gate 的判定规则写了、测了，生产里零调用。
- **工单到真派发这一段从没实跑过**——`executor_test.go` 用的是假 Dispatcher。读代码已能看出**三处**预计会被拦（§3 批次 B 的 B0），已全部从代码层解决，就差实跑。
- **Worker 干完能到 `pending_acceptance`**（B3 完成回调已接通），但**结果卡回不到群里**（B4 未做），控制命令也没接线（B5）。
- **群、Bot、工单都没有界面**——拉 Bot 入群目前只能直接调 HTTP 接口。

**接下来按什么次序**：先通一条最窄的端到端闭环——进群说一句话，总管开单派工，Worker 干完，工单卡回到群里，页面上看得到（批次 B、C）——再在闭环上补线程与问答面（D）、私聊（E）、记忆与提问机制（G）、事件驱动（H）、验收与工作台（I），最后删旧路径（K）。冻结任务集的基线（F）不占关键路径，但必须在 K 之前跑完。

**为什么不按总计划的层次继续推进**：总计划是「Phase 1 全部 → Phase 2 全部 → …」。现在的状态是后端地基远超前端，照这个次序会继续攒出一大坨没被真实使用验证过的后端。先闭环，能最早暴露「派工这条路到底通不通」这类问题——B0 那三处预计拦点就是例子。

| 批次 | 名称 | 交付后你能做什么 | 粗估 | 依赖 | 状态 |
|---|---|---|---|---|---|
| A | 前置清理 | —（补上「写了没生效」，堵两个硬门漏洞） | 约 1 天 | 无 | **已交付** `1b37a85` `f3a726a` `9c8443b` |
| B | 总管跑起来（后端闭环） | 用接口在一个群里说话：总管开单、Worker 真执行、工单走到待验收、结果卡回到群里 | 约 1 周 | A | **除 B0 实跑外已交付**：B3/B1/B2/B6 `45de388`；B4 回投 + B5 控制命令 `4a95379` |
| C | 最小界面：群与花名册 | 在页面上建群、拉 Bot、进群说话、看工单卡；新建 / 编辑 Bot | 约 1.5 周 | B | 待做 |
| D | 线程与问答面 | 在工单线程里插话、@ Bot 提问、「先讨论」；问答卡 | 约 1.5 周 | C | 待做 |
| E | 私聊与派活 | 私聊 Bot，在私聊里派活 | 约 1 周 | C | 待做 |
| F | 冻结任务集基线 | —（在旧路径删除前拿到对照数据） | 约 2–3 天墙钟 | 真实模型；须早于 K，建议与 B–E 并行 | 待做 |
| G | 记忆与提问机制（总计划 Phase 3） | 两个仓库的记忆与决策互不串；少问、问对人 | 约 2–3 周 | B | 待做 |
| H | 事件驱动（Phase 4） | 定时任务、提醒、例行任务自动进群开工单 | 约 2 周 | D、G | 待做 |
| I | 验收闭环与工作台（Phase 5） | 一个页面看全「等我处理的事」；验收未过不可能显示完成 | 约 2 周 | G | 待做 |
| J | 例行任务与主动性（Phase 6） | Bot 例行任务；主动能力灰度 | 约 2 周 | H | 待做 |
| K | 删除旧路径、清存量、文档收口（Phase 7） | 只剩新模式 | 约 1–2 周 | F 达标 + 总计划 §9.2 门禁 | 待做 |

合计约 15 周，与总计划的剩余量（约 14 周）相当；差别只在次序。每交付一批，把这里的「状态」改成「已交付 + 提交号」。

---

## 1. 现状基线

**提交链**（`d711a20` 起）：TUI 剔除 → Phase 0 → 角色类型判定（`510fc72`）→ 详设 v0.1 → Bot 骨架（`3514924`）→ 工单状态机与三表（`95796a8`）→ Gate + Core（`a759d98`）→ `AutoTaskSpec` 扩展（`632ca97`）→ Executor（`a16acad`）→ 总管角色（`687ae44`）→ 工单工具（`759f808`）→ bootstrap 接线（`f4f41e5`）→ 群（`9fa4b4e`）→ 群边界闸门（`96372f5`）。

**测试资产**（`go test ./internal/... ./pkg/... -p 1`：43 个包通过 + 1 个包已知不稳定）：

| 包 | 测试数 | 说明 |
|---|---|---|
| `internal/superagent` | 55 | core 12、executor 16、gate 6、router 8、工单工具 13 |
| `internal/ticket` | 16 | 状态迁移表穷举 |
| `internal/bot` | 14 | |
| `internal/store` | 群 6 + 工单 9 + Bot 3 | 真库，需 `TICKET_TEST_PG_DSN` |
| `internal/server` | 群 7 | 假 store |

**已知不稳定**（与本重构无关；失败时先单独重跑确认）：`workflow.TestEngineCircuitBreaker`、`checkpoint.TestConcurrentCaptureSameWorkspace`、`agent.TestAskUserBatchFlow`（并行全量下偶发）、`TestDispatch_L0ExecutablePasses` / `TestDispatch_L0RetryGainsEvidence`。全量一律加 `-p 1`。

**环境备忘**（Windows + WSL）：Go 命令经 `cmd.exe /c`，带 `GOTOOLCHAIN=local`；`go test … | head` 会吞参数，改用 `.bat` + 输出重定向，bat 里只写 ASCII；`BMA_HOME` 指仓库根；`pi-lens` 会在源码目录生成 `pi-lens-seed-*.go` 副本造成符号重复声明，`go build` 莫名报错先删它。

---

## 2. 每批都遵守的规矩

- **验收测试先红后绿**：先写会失败的测试，再实现。
- **一批一个提交**，在 `doc/变更.md` 续编号记录。格式化类改动单独提交——`gofmt -w` 会把 CRLF 转成 LF，混在一起就是一大片幻影改动。
- **不改派发内核**。确需改 `dispatcher.go` 时：显式开关、现有调用方行为不变、单独说明、你点头（批次 B 的 B0 可能是第一例）。
- **硬约定**：新表新列带 `owner`；事件类表 append-only；`session_events` 按 `(session_id, seq)` 幂等追加；新行为 shadow-first。
- **群边界三条是硬约束**（总计划 D19–D21）：只在群成员里派工；同目录允许多群；目录必须已存在。
- **运行时上下文一律 ctx 优先**：`tool.Registry` 是进程级单例，创建时快照会跨会话串账（`sessionOf` / `groupOf` 已经踩过一次）。
- **提示词语义变更**必须 bump `pkg/prompts.Version`；**新事件 kind** 必须在 `turns.ts` 显式分类并在 `eventStyles.ts` 补 `kindLabel`，否则会跌进思考链。
- **既有缺陷只记录不修**，不扩大 diff。

---

## 3. 批次详单

### 批次 A — 前置清理（约 1 天）

**为什么先做**：每一项都是「代码看着没问题、实际没生效」，其中两项直接削弱总管的硬门。

| # | 做什么 | 锚点 | 验收 | 状态 |
|---|---|---|---|---|
| A1 | **注册 `bot:*` 运行时角色**。`Executor.Run` 派发用的目标角色 ID 是 `BotSpec.RuntimeRoleID()`（= `bot:<BotID>`），而合成这些角色的 `BotSpec.RoleFor` 目前**没有任何调用方**——注册表里没有 `bot:*` 角色。同时要**显式设置 `Parents`**（原因见 B0 的第 3 处拦点） | `internal/bot/role.go` `RoleFor`、`bot.go` `RuntimeRoleID`；`internal/bootstrap/bots.go` | 新建一个带自定义岗位的 Bot → 杀进程重启 → `role.Registry.Get("bot:<id>")` 取得到，工具面 = 岗位工具面 ∩ `bots.tools`，`Parents` 含总管 | **已做** `1b37a85` |
| A2 | **总管工具面以 `roles.yaml` 为准并对拍**。运行时角色来自 yaml，而现有静态断言只盯代码里的 `RouterTools`——往 yaml 的 `bot_router.tools` 里加一个 `WriteFile`，测试全绿。同时 `superagent.RouterDefinition()` 生产里无人调用，且类型与 yaml 不一致（代码 `dynamic`、yaml `fixed`） | `superagent/router.go`、`router_test.go`；`config/roles.yaml` | 新测试直接读 yaml：`bot_router.tools` == `RouterTools`，且 yaml 列表同样过特征词扫描；删除 `RouterDefinition()`，或改成只做对拍 | **已做** `1b37a85`（`RouterDefinition()` 已删） |
| A3 | **总管的硬门不依赖 `role_tool_gate` 开关**。该开关的代码默认值是 `false`，现在靠 `config/config.yaml` 显式设为 `true`；换一份配置文件，白名单就只剩「模型看不见」这一层软过滤 | `internal/config/config.go` `RoleToolGateEnabled`；工具适配层 | 把开关设为 `false` 起服务，总管调 `WriteFile` 仍被拒 | **已做** `f3a726a`（`SetEnforcedRoleTools`） |
| A4 | **`ProjectKeyForDir` 补路径规范化**：与既有 `NormalizeProjectKey` 同口径（斜杠、小写、去尾斜杠）。linked worktree 的归并留到批次 G 按总计划附录 C.3 重做 | `internal/store/bot_groups.go` `ProjectKeyForDir`；`long_term_memory.go` `NormalizeProjectKey` | 同一目录的大小写 / 斜杠变体得到同一个键，且等于 `NormalizeProjectKey` 的结果 | **已做** `9c8443b`（linked worktree 仍留批次 G） |
| A5 | 改掉 `migrations/024_tickets.sql` 头注释里「会话级联删除时纳入 `sessionScopedTables`」——实际清单里没有工单表（这样才对，工单比会话长命） | `migrations/024_tickets.sql`；`store/session_store.go` | — | **已做** `9c8443b` |

A3 的实现二选一，做的时候定：① 对总管所在的会话强制按白名单过滤，不看开关；② 启动时断言开关为 `true`，否则拒绝启用群会话并给出明确日志。**倾向 ①**——安全门不该靠配置文件记得改。

> **交付时选了 ①**，但落点与预想不同：不在会话层过滤，而是在 `tool.Registry` 加
> `SetEnforcedRoleTools`——声明的角色不看开关、必须按白名单裁决。这样程序化路径
> （绕过 adapter Schema 过滤的调用）同样受约束，而会话层过滤只管 LLM 可见的那条路。

### 批次 B — 总管跑起来（后端闭环，约 1 周）

> **2026-12-04 进展（`45de388`）**：B3 完成回调已接通（`TicketDispatch` 分流 + `WithTicketFinisher` +
> `Executor.FinishAttemptByStatus`，带尝试号/执行态双 fence）；B1 会话群作用域已落地（`session_history`
> 增 owner/kind/group_id/bot_id，migration 028；`CreateSession` 解析群并回落群目录；runCtx 注入群 ID）；
> B2 总管尾部上下文已注入（【群成员名册】+【工单索引】、`list_bots` 按群过滤、提示词对齐 D25，
> `prompts.Version=20261204-1`）；B6 两项硬门已落地（Bot 并发上限、工单目录必须在群目录内）。
> **2026-12-05 更新（`4a95379`）**：B4 回投（outbox 表 + 迁移同事务入队 + 启动重放）、B5 Gate 接线
> （`/accept` `/return` `/cancel` `/status` 直接落状态机 + `POST /api/tickets/:id/command` + `close_ticket`）
> 均已交付；顺手补齐四处断头（`wall_clock_min`/`spent_tokens`/`answer_ticket`/总管只对群会话生效）。
> **仍待做：只剩 B0 实跑（需真实模型 Key）。**

**目标**：不写界面，仅用接口走完一条最窄的闭环：建群 → 在群里说话 → 总管开单并派工 → Worker 真执行 → 工单到 `pending_acceptance` → 工单卡回到群会话 → 杀进程重启不丢。

#### B0 先实跑，确认派发这条路通不通（S2 补课，约半天）

用**真** `Dispatcher` 从总管的工具上下文走一遍 `assign_ticket`。读代码已能看出**三处预计**会被拦。它们都是推断，没有实跑证据——所以第一件事是跑，而不是修。

> **2026-12-02 更新**：三处全部解决，**B0 现在只剩实跑验证**（半天足够）。
>
> 第 1 处（`bot:*` 未注册）与第 3 处（`Parents` 无总管）由 A1 修掉。
> 第 2 处（调用方类型）由 D26 定稿解决——但**取值与原计划相反**：
> 方案丙原本写「把 `bot_router` 的 type 改成 `domain`」，实际必须是 **`meta`**。
> 原因：`CanCall` 规则 3 是「目标为 domain 时调用方必须是 meta」，`Domain→Domain`
> 一律拒绝；Bot 定为 domain 之后，总管写 domain 仍然过不了权限门。
> 所以 D26 的三层是 **Router=meta / Bot=domain / 叶子=fixed**，三者互相绑定，
> 不是各自独立的风格选择。

| # | 预计拦点 | 依据 |
|---|---|---|
| 1 | ~~**`bot:*` 角色没注册**~~ | **已由 A1 解决**（`registerBotRoles` + 测试） |
| 2 | ~~**调用方类型过不了 `CanCall`**~~ | **已由 D26 解决**：`roles.yaml` 的 `bot_router` 改为 `type: meta`。规则 1 要求调用方是 Meta/Domain（原 `fixed` 过不了），规则 3 要求 domain 目标的调用方是 meta（所以 `domain` 也不行）。变异验证见 `TestRolesYAMLRouterRoleShape` 与 `TestBotCallChain_RealRolesYAML` |
| 3 | ~~**目标的 `Parents` 里没有总管**~~ | **已由 A1 解决**（`withRouterParent` 追加 `bot_router`，保留原父级） |

锚点：`domain/subagent/continuation.go` `DispatchBoundTask`、`dispatcher.go` `dispatchOne` 的权限门、`domain/role/registry.go` `CanCall`。

第 2 点**已按方案丙落地**（2026-12-02），取值修正为 `meta`（不是原计划写的 `domain`）：
零内核改动，一行 yaml + 两条测试。选 meta 的附带收益是 `IsMetaRole` 的 ~20 处
「会话顶层」判定全部自动正确（不注册 activity 心跳、不可直连、`agentID == sessionID`），
这正是总管的位置。下面保留原始方案对比供回溯：

| 方案 | 做法 | 代价 | 评价 |
|---|---|---|---|
| 丙（已采用） | `roles.yaml` 里 `bot_router` 的 `type` 改为 **`meta`**。总管是「不干活的编排者」，工具面 12 个工单工具、零执行、无 `call_sub_agent`，它没法自己派子 Agent，只能经开单 → 受控入口 | 零内核改动 | **已落地**：`ce5ebfe`。取值从 `domain` 修正为 `meta`——因为 Bot 是 domain，`Domain→Domain` 被规则 3 拒绝 |
| 乙（备选） | 最小内核改动：`team.TaskBinding` 加 `Authority`（谁授的权），只有受控入口填 `core`；`dispatchOne` 的权限门对「带 Core 授权的绑定派发」整体放行（四条规则都不过） | 动了 `dispatcher.go` 一处判断 | 丙的附带语义有问题时退到这里 |
| 甲（不推荐） | 适配层：群会话树上挂一个不干活的「系统宿主」节点（Domain 类型、零工具）当 Worker 的父 | dispatcher 零改动，但树形状反直觉（Worker 的父不是总管），编排页上说不清 | — |

B0 还要顺手确认三件没实测过的事：`auto_dispatch_enabled: false` 与 `logical_task_mode: shadow` 对受控入口有没有影响；中文领域名校验对 Bot 的显示名是否通过；完成回写里的 `attemptID` 是否就是工单的尝试号（`Executor` 把它放进了 `TaskBinding.AttemptID`，但没人验证过回写确实带回来）。

**B0 待验的第四件事（D27，`3b7d577`）**：工单派发现在传 `Responsibility = Bot 的 duties`（无 Bot 的老路径退回工单标题），
且 `DispatchWorkerTask` 跳过允许名单/同父同名查重/依赖门/热驻。实跑时要看：

1. 同一 Bot 连派两张单（`max_parallel=1`）→ 第二张**不应**被 `dispatchOne` 的同名查重拒掉（串行由 Core 拦，报错要来自 Core 而不是内核）；
2. 子 Agent 的系统提示词里是「Worker 通用纪律 + 职责」，且**没有** `call_sub_agent`；
3. Worker 完成后 `pending_acceptance` 的 summary 里 `attempt_id` 与工单尝试号一致；
4. 杀掉进程重启：名册补齐日志里**没有**新的补齐动作（说明 `FillBotGaps` 幂等）。

#### B1–B6

| # | 做什么 | 锚点 |
|---|---|---|
| B1 | **群的顶层会话**：`session_history` 增 `owner / kind / bot_id`（总计划 5.2）；`CreateRequest` 增 `Kind`（`superagent_home`）与 `GroupID`；会话创建即把群 ID 放进工单工具的 ctx（`tool.WithGroupID`）。群比会话长命：会话归档或重建不动群与工单。**顶层角色已解决**（`3b7d577`）：`ReactService.SetSupervisorRole` 注入后 `resolveGearMetaRole` 恒返回 `bot_router`，B1 不必再改这一处——剩下的只是「哪种会话算总管入口」的 kind 标记与群 ctx | `agent/types.go` `CreateRequest`；`store/session_store.go` |
| B2 | **总管运行时**：复用 ReAct 主循环，不另写循环。【工单索引】与【群成员名册】经尾部 system 块注入（与决策账本块同构：不压缩、不裁剪、确定性装配）。`list_bots` 在群里**只列成员**——现在列全部 Bot，模型看得到却派不出去，白费一轮 | 决策账本的尾部块注入（`WithDirectiveBlock`，见 CLAUDE.md「上下文治理」）；`bootstrap/superagent_wire.go` 的 `BotList` |
| B3 | **完成回调**：把 `Executor.FinishAttempt` 接到子 Agent 终态回写处 | `subagent.Dispatcher.WithAttemptFinisher`（`bootstrap.go` 现接 `autoAttemptStore.MarkTerminal`） |
| B4 | **结果回投 + Outbox 最小版**：`outbox` 表（总计划 5.6）；状态迁移与「回投群消息」同事务记账；启动重放 pending；先只处理回投这一类 | 新建 `internal/superagent/outbox.go`；`store` |
| B5 | **Gate 接线**：群会话的每条用户消息先过 `Gate.Route`——控制命令（`/cancel`、`/accept`、`/return`、`/status` 等）直接落 `Core.Transition`，不进模型；其余进总管。补 `close_ticket`。启动时做一次树 ↔ 工单最小对账 | `superagent/gate.go`；`server` 里群会话的消息入口 |
| B6 | **Core 补两项校验**：Bot 并发上限（`bots.max_parallel`，现在全部是 1）；工单目录必须在群目录内（总计划 D24）。预算先只累计 `spent_tokens`，硬闸留到批次 I | `superagent/core.go`（现 `Limits` 只有 `AskBudget`、`MaxDepth`） |

**验收**（全部满足才算完）：

1. 接口建群并拉 2 个 Bot 入群 → 建群会话 → 发一句话 → 日志里总管调了 `create_ticket` 与 `assign_ticket` → 会话树上出现 Worker 节点且 `task_id = ticket_id` → Worker 结束后工单为 `pending_acceptance` → 群会话事件流里出现工单卡。
2. 让总管把活派给群外 Bot → `validation_rejected`，工单状态不变。
3. Worker 跑到一半杀进程再重启：工单状态不丢，没来得及回投的结果卡被补投，不产生重复 attempt。
4. 在总管所在会话里直接调 `WriteFile`（绕过模型）→ 被拒。
5. 群会话归档后重建，群与工单仍在，工单列表按 `group_id` 仍能列出。
6. `GOTOOLCHAIN=local go test ./internal/... ./pkg/... -p 1` 全绿（已知不稳定项除外）。

### 批次 C — 最小界面：群与花名册（约 1.5 周）

> **状态（2026-12-04）：C1 / C3 / C4 已交付（`1f67cd1`）；界面按用户要求改为微信式
> （群列表 + 聊天窗口 + 群信息侧栏，花名册通讯录式，`c28fdfc`）。C2 的工单卡已进对话流（按工具调用渲染、状态走 REST），
> **会话事件档（`ticket_opened` 等）等后端真的发事件时再补（与 B4 同批）。**

**目标**：不碰接口，在页面上走完闭环。这是总计划 Phase 1 与 Phase 2 的前端里**能支撑闭环的最小集**。

| # | 做什么 | 锚点 |
|---|---|---|
| C1 | 侧栏「群」入口 + 群列表；建群对话框（名字、选目录——必须是已存在的目录、选 Bot）；同目录已有群时给提示不拦截 | 新建 `web/src/views/groups/`、`web/src/api/groups.ts`；`web/src/router/index.ts` |
| C2 | 群页 = 微信式聊天窗口（群列表 + 消息流 + 输入框 + 群信息侧栏），群页自己接 SSE、分类复用 `turns.ts`；工单卡按工单工具调用渲染在对话流里（状态走 REST）。**事件档延后**：`ticket_opened`、`ticket_assigned`、`ticket_status`、`router_text` 目前后端不产生，等 B4 同批再接 | `web/src/views/groups/{index,GroupChatPane,GroupInfoPanel,CreateGroupDialog}.vue`、`web/src/components/{GroupAvatar,BotAvatar}.vue` |
| C3 | Bot 花名册与编辑器：列表、新建 / 编辑对话框（职责必填、勾工具面、模型可留空继承 domain；D27 已无岗位概念，预置 Bot 是模板不是类型） | 新建 `web/src/views/bots/`、`web/src/api/bots.ts`；接口 `/api/bots`、`/api/bots/catalog` 已有 |
| C4 | 工单列表与详情：按群 / 状态 / Bot 过滤；详情含事件流 | `/api/tickets`、`/api/tickets/:id`（接口在本批补，带 `?group=`） |

**验收**：

1. `cd web && npx vue-tsc -b && npx vite build` 通过。
2. 从页面完成：建群 → 拉 Bot → 在群里说话 → 对话流里出现工单卡、群信息侧栏能看到本群工单（全程不调接口）。
3. 目录不存在时建群被拒且提示明确；同一目录的第二个群能建成并看到提示。
4. 新建一个带自定义岗位的 Bot → 重启 → 岗位与工具面仍在（总计划 Phase 1 验收 4）。
5. `turns.ts` 离线回放一批真实的群会话事件，各档数量与预期一致（已记录的做法，见 CLAUDE.md）。**该项随 C2 事件档一起做，当前事件流里还没有工单 kind。**
6. headless Chrome + CDP 截图核对群页与花名册。

### 批次 D — 线程与问答面（约 1.5 周）

**目标**：总计划 §2.4 的「边讨论边执行」。

| # | 做什么 | 锚点 |
|---|---|---|
| D1 | `threads.go`：线程消息流端点；线程内发言直通 Worker（运行中走邮箱注入 `InjectUserMessage`，终态走 `ReviveWithMessage` 同 ID 返工）；消息表增 `thread_id` | 新建 `superagent/threads.go`；`agent/service_react.go` `MessageAgent` |
| D2 | @ Bot 问答：稳定 Bot 名寻址。先只支持「对方正在跑，就在它的工单上下文里答」；空闲 Bot 用对话上下文作答随批次 E 补 | `subagent` 的 `sendMessageTool`、`runtimeIdentityBlock` |
| D3 | 讨论中：执行模式轴判为「只回答」时 Core 置 `discussing`，写与执行工具被硬门挡住；`POST /api/tickets/:id/discuss` 与 `resume` | `agent/decision_axes.go`（`execution_mode=answer_only`） |
| D4 | `attention_items` 表 + 问答卡最小接线（沿用 `ask_user` 钩子；Worker 在线程里直接问，证据上卡） | 总计划 5.5；`domain/tool/ask_user.go` |
| D5 | 前端：可折叠线程（过程、工具活动、问答、插话、讨论中开关）；问答卡在线程与顶层都可答；`thread_message`、`peer_ask`、`peer_reply`、`question_asked`、`question_answered`、`bot_activity` 的分类 | `chat/components/`、`turns.ts`、`eventStyles.ts` |

**验收**：总计划 Phase 2 验收 3、4、6——Worker 运行中连说三句（一句插话、一句 @ 另一个 Bot 提问、一句「先讨论」）：插话下一轮生效、被 @ 的 Bot 在线程内带证据答复、「先讨论」后不再写文件、说继续后恢复。

### 批次 E — 私聊与派活（约 1 周）

| # | 做什么 |
|---|---|
| E1 | 预研 S7：Bot 对话上下文复用热驻槽做挂起 / 唤醒 / 冷启动（先 spike，半天） |
| E2 | `bot_chat` 会话（每 Bot 一条，`(owner, bot_id)` 唯一）；`CreateRequest.BotID`；`/api/bots/:id` 下的 `conversation` 与 `message` 两个端点 |
| E3 | Bot 对话上下文的只读底座（总计划的 `bot_chatter`）+ 人格注入链（soul → Bot persona → 用户画像） |
| E4 | 私聊派活：`open_ticket`（负责人只能是它自己）→ 工单 `group_id` 为空、目录由你说 → 结果卡回私聊 |
| E5 | 前端：`BotChatPanel.vue`（从 `views/session/orch/AgentChatPanel.vue` 抽） |

**验收**：总计划 Phase 1 验收 1、2；Phase 2 验收 5。

### 批次 F — 冻结任务集基线（约 2–3 天墙钟，可与 B–E 并行）

**这是总计划 Phase 0 的 0.2 没做完的部分。** 现有基线来自历史真实数据（[baseline-real-data.md](./eval/baseline-real-data.md)），能定预算量级，但**不能替代对照实验**：它没有按 S / M / L / D 分档的墙钟，也没有 D 类任务的过程质量数据，而总计划 §9.2 的删除门禁要求「在冻结任务集上对比」。

- **必须在 K 之前跑完**，且用现役模式跑。跑之前记下代码的提交号——旧路径之后每修一次，基线对应的版本就更难说清。
- 步骤、插话时点、指标口径见 [superagent-baseline.md](./eval/superagent-baseline.md) §2–§4：8 个任务各 3 次，D 类任务需要你按脚本手动插话。
- 前置：真实模型 Key 配好（8 个 fixture 仓库在 `D:\bma-eval\`，已建）。
- 产出：填完该文档 §3 的表，并补一栏「代码版本」。

### 批次 G — 记忆与提问机制（总计划 Phase 3，约 2–3 周）

承接总计划 §8 Phase 3 的全部工作项与验收，补三点：

- `ProjectKeyFor` 按附录 C.3 重做：`git rev-parse --git-common-dir` 优先（覆盖 linked worktree）、带缓存、统一规范化；存量键幂等迁移。
- 提问前先查账本（按 `(project_key, axis)`），同轴已有现行决策就不问。
- 决策账本按项目注入后，**总管与 Worker 两层都要生效**。

### 批次 H — 事件驱动（总计划 Phase 4，约 2 周）

承接总计划 §8 Phase 4。另：§5 待确认 2（顶层流 @ Bot 跳过总管直开单）若采纳，作为 Fast Path 的一条规则在这里实现。

### 批次 I — 验收闭环与工作台（总计划 Phase 5，约 2 周）

承接总计划 §8 Phase 5。另：Core 的预算硬闸在这里从「只累计」升级为「超预算停开新单」。

### 批次 J — 例行任务与主动性（总计划 Phase 6，约 2 周）

承接总计划 §8 Phase 6。

### 批次 K — 删除旧路径、清存量、文档收口（总计划 Phase 7，约 1–2 周）

**门禁**：总计划 §9.2 六条全部达标，否则不删、不清。达标后按总计划 §8 Phase 7 与 §2.9 丙表执行；详设文档（`设计文档_SuperAgent与Bot模式.md`）已在 2026-12-02 升到 v0.7（并入群模型、对齐代码），届时只做最后一轮校对——把各节的「未建」标记逐个消掉，确认没有残留的草案表述。

---

## 4. 关键路径与门禁

```text
A ──► B ──► C ──► D ──► H ──► J ─┐
        │     │                 ├─► K
        │     └────► E ─────────┤
        └──► G ─────► I ────────┘

F（不占关键路径，硬截止在 K 之前）
```

三个硬门：

1. **B0 通过之前不写任何群界面**——派发这条路不通，界面做了也白做。
2. **F 完成之前不进 K**。
3. **总计划 §9.2 六条**全部达标之前，不删旧路径、不清存量会话。

---

## 5. 需要你拍板的事

| # | 事项 | 我的建议 | 什么时候必须有结论 |
|---|---|---|---|
| 1 | B0 第 2 处拦点的解法：总管角色改成 `domain` 类型（丙），还是动内核加显式授权（乙） | 先试丙，不行再乙。都不动内核当然最好，但不伪造宿主节点 | 批次 B 开始前 |
| 2 | 顶层流 @ 某 Bot 派活，要不要跳过总管直接开工单（总计划 §13 待确认 1） | 放到批次 H 作为 Fast Path | 批次 H 之前 |
| 3 | 要不要「新建目录并建群」的入口（总计划 §13 待确认 2） | 给；只 `mkdir` 到你点名的绝对路径，不 `git init` | 批次 C 之前 |
| 4 | 私聊派的活进不进群总管的【工单索引】（总计划 §13 待确认 3） | 只进工作台 | 批次 E 之前 |
| 5 | 批次 F 什么时候跑、用哪个模型的 Key | 现在就跑，与 B、C 并行 | 越早越好，最迟 K 之前 |
| 6 | 总计划 D23、D24 两个实施取值（一群一条长寿命会话；工单目录取群目录、可在群目录内收窄） | 维持 | 有异议随时说 |

---

## 6. 风险

| # | 风险 | 信号 | 对策 |
|---|---|---|---|
| F1 | B0 实跑暴露的不止这三处拦点 | 每修一处又冒下一处 | B0 时间盒半天；超时就停下来把清单发你，而不是闷头修内核 |
| F2 | 前端工作量被低估（C、D 两批合计约 3 周，是整个后续计划里最大的单块） | C 做完一周还没走通页面闭环 | 把 C 再切小：先只做「群列表 + 群页顶层流」，花名册编辑器挪到 C 之后单独一批 |
| F3 | 总管选人质量随 Bot 数量变差 | 群里 Bot 超过 10 个后派错率上升 | 群成员名册只注入 Bot 名 + 一句话描述；@ 直开单（待确认 2）；用基线对比 |
| F4 | 基线拖到 K 之前才跑 | F 一直排不上 | 列为与 B 并行的独立事项；没有基线就不删旧路径，宁可 K 顺延 |
| F5 | 已知不稳定测试掩盖真回归 | 全量偶尔红，习惯性重跑 | 红了先单独重跑确认是已知项再判断；新写的不稳定测试当缺陷处理 |
| F6 | 群的会话重建后旧工单找不回 | 群里的工单列表变空 | 工单一律按 `group_id` 查（B1 起 `list_tickets` 就按群过滤）；测试覆盖「重建会话后工单仍在」 |
| F7 | 改总管角色类型带来意外的 domain 语义（方案丙） | 顶层会话出现不该有的墙钟超时、热驻或中止行为 | 只在 B0 的试跑里观察；一旦出现就退到方案乙，不硬扛 |
