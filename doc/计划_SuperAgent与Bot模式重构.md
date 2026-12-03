# 计划：AgentTeam 模式 → Bot 模式 + SuperAgent（Router/Worker 双层）

> **状态：方案稿 v0.8（2026-12-02，第七轮，执行中）。TUI 已剔除（commit `d711a20`）；Phase 0 预研 S1/S3/S6 已出结论（附录 C）；代码与本文的对照见附录 D；剩余工作的次序与验收见[后续执行计划](计划_SuperAgent后续执行计划.md)。**
>
> v0.7 相对 v0.6 的变化（2026-12-02，并入用户第七轮意见「建群」+ 按代码实况核对）；**v0.8 = 取消「大群」统一入口（第 6 条）**：
>
> 1. **D8、D9 改写**：不再是「一个全局大群」，改为**多个项目群**——群 = 项目边界，绑定一个已存在的工作目录，同一目录允许多群；Router 只能在群成员里挑 Worker（§0、§2.2、§2.3、§2.5、§4；新增 D19–D24）。
> 2. **命名与编号对齐代码**：总管角色 `bot_router`（草案名 `superagent_router`）、工具 `create_ticket` / `get_ticket`（草案名 `open_ticket` / `read_ticket`）、迁移 023 / 024 / 025（草案编号 020 / 021）；完整对照见附录 D.1。
> 3. **§5、§6、§7、§8 按已落地的表、端点、角色校正**；草案里尚未实现的字段、端点与工作项原样保留并标注「未建」。
> 4. **§8 每个阶段加「进度」行**（2026-12-02 核对）；剩余工作的次序与验收另见[计划_SuperAgent后续执行计划](计划_SuperAgent后续执行计划.md)。
> 5. **§13 重新打开三项待确认**（都由「多群」引出）。
>
> 6. **取消「大群」这个统一入口**（用户 2026-12-02 第三次改定，取代 D1 的「唯一总体大群」）：平时直接在入口对着总管（Router）下发指令；总管按内容把活拉进**对应的群**——群是工作区边界与工单归属，不再是「必须先进哪个页面说话」的地方。术语见 D25。
>
> 术语：v0.8 起，文中「大群」一词只在描述历史设计时出现；现行说法是「群」（工作区边界 + 工单归属）与「总管入口」（你直接对它下指令的那个面）。
>
> v0.6 相对 v0.5 的变化：新增**附录 C 预研结论**（S1 发现硬阻塞：`CanCall` 只认 meta/domain 类型、`Registry.Register` 只收 Dynamic；S3 已验证硬门可用；S6 已验证 git 根归并方案可行）。§8 Phase 0 与 Phase 1 的相应工作项已按预研结论修正。
>
> v0.5 相对 v0.4 的变化：三个待确认项已关闭——私聊里的活**走工单**（结果不刷大群）；存量会话**直接清除、不导出旧决定**；**不预置杂事助手**，改由"自定义 Bot（可带自定义岗位）"满足，到时候自定义即可（§2.6、§2.10、§3）。
>
> v0.4 相对 v0.3 的变化（并入用户第四轮意见）：新增 **§2.9 旧能力去向表**（现有实现逐项标注"原样复用 / 改造后用上 / 删除"）；把现有的**执行面与问答面**立为大群的核心（§2.4，一边讨论一边执行）；**Bot 私聊可以派活**，并新增"杂事助手"（§2.6）；**存量会话直接清除**、只留工作目录等有价值数据（§2.10）；`.bma` 整个不进 git（§2.10）。
>
> 代码锚点来自 2026-12-01 对工作区与 `doc/技术逻辑` 的**静态核对**（以路径 + 符号名为准，不写易漂移的行号）；未运行构建或测试。核对范围与推断项见附录 A。
>
> 配套阅读：[技术逻辑 21 多 Agent 设计详解](技术逻辑/21-多Agent设计详解.md)（现行全链）、[22 问题与修复清单](技术逻辑/22-AgentTeam问题与修复清单.md)、[23 剩余能力执行方案](技术逻辑/23-AgentTeam剩余能力执行方案.md)、[24 子 Agent 触限续跑修复方案](技术逻辑/24-子Agent触限由Meta决策续跑修复方案_2026-11-26.md)、[项目模块全景](项目模块全景.md)。

## 目录

- [0. 一页结论](#0-一页结论)
- [1. 三个词的准确含义与现状对照](#1-三个词的准确含义与现状对照)
- [2. 目标形态](#2-目标形态)
- [3. 设计决策](#3-设计决策)
- [4. Super-agent 概念 → BMA 落点映射](#4-super-agent-概念--bma-落点映射)
- [5. 数据模型草案](#5-数据模型草案)
- [6. API 草案](#6-api-草案)
- [7. 配置、角色与提示词](#7-配置角色与提示词)
- [8. 分阶段计划](#8-分阶段计划)
- [9. 验收门禁与测试](#9-验收门禁与测试)
- [10. 不变量与回归面](#10-不变量与回归面)
- [11. 风险清单](#11-风险清单)
- [12. 明确不做](#12-明确不做)
- [13. 待确认问题](#13-待确认问题)
- [附录 A：核对边界](#附录-a核对边界)
- [附录 B：参考资料](#附录-b参考资料)
- [附录 C：Phase 0 预研结论](#附录-cphase-0-预研结论)
- [附录 D：代码对照与进度核对（2026-12-02）](#附录-d代码对照与进度核对2026-12-02)

---

## 0. 一页结论

**要做什么**：把"一个会话里 Team Lead 自己干活、顺手派临时子 Agent"的 AgentTeam 模式，整体换成 SuperAgent 形态——

1. **多个项目群**（每个项目边界一个入口，同一项目可以开多个）：你在群里说话；群总管（Router）拆分、派活，派活时确定工单；Bot（Worker）执行。Router 只能把活派给**本群成员**，挑不到就回说「该拉人」，不许跨界派工。
2. **执行面与问答面并存**：工单线程既是执行现场也是讨论现场——Worker 干着活，你和同事 Bot 在同一线程里说话，下一轮就进它的上下文。
3. **Bot 模式**：Worker 是有名字的 Bot（内置 Bot = 现有 8 个角色，可自定义，杂事 Bot 也在这里自定义）；花名册常驻；可私聊，私聊里也能直接派活。
4. **总管薄且不干活**；一切落盘的工作以工单为准，交给 Bot 在隔离上下文里执行。
5. **少打扰**：群分两层看；提问有专门机制（§2.8）。
6. **记忆按作用域存**：全局 / 项目（= git 仓库）/ Bot / 工单台账 / 工单上下文（§2.7）。

**现有实现怎么处理**：执行内核原样复用，大量现有能力改造后用在新版里（§2.9：原样复用 12 组、改造后用上 28 项、删除 7 类）。**不重写执行内核**：在 `subagent.Dispatcher`、`agent.ReactService` 的受控入口之上包一层 `internal/superagent`。

**老版本与存量数据**：不保留。TUI 先单独剔除；"Lead 自己干活"的顶层模式在新模式可用之后最后删除；存量会话在最后一步清除，只留工作目录、画像、记忆、技能等有价值数据。回滚靠版本目录回退（`bma-app.ps1 rollback`）。

**节奏**（粗估，单人；§8 有逐阶段拆解）：Phase 0 基线与详设 1 周 → 剔除 TUI 1–2 天 → Phase 1 Bot 地基与私聊 1.5–2 周 → Phase 2 总管入口 + 工单 + 群 + 问答面 4–5 周 → Phase 3 记忆 + 提问机制 2–3 周 → Phase 4 事件驱动 2 周 → Phase 5 注意力漏斗与验收 2 周 → Phase 6 例行任务与主动性 2 周 → Phase 7 删除旧路径、清存量、文档收口 1–2 周。

**执行到哪了（2026-12-02 核对）**：剔除 TUI 已完成；Phase 0 基本完成（基线改用历史真实数据，冻结任务集尚未实跑）；Phase 1 后端约一半；Phase 2 只有后端地基，**端到端链路还没打通**——总管没被跑起来、Worker 的结果回不到群、群与 Bot 都没有界面；Phase 3–7 未开始。群的后端（两张表、9 个端点、派工时的群边界校验）已落地。按上面的工期粗估，整体约完成两成。细目见 §8 各阶段的「进度」行。

---

## 1. 三个词的准确含义与现状对照

> 本节是 2026-12-01 **改造前**的现状快照，不随执行进度更新；当前进度见 §0 与 §8。

这三个词都出自 DeepSeek Harness（DSH）生态，仓库里此前没有对应术语，先把定义钉死。

### 1.1 Agent Team 模式（现状，将被替换）

**出处定义**：一个 Orchestrator（Team Lead / 主 Agent）"需要深度理解需求、参与方案设计，很多时候甚至自己就把任务干了，只把简单任务交给子 Agent 并行"；子步骤耦合紧，Lead 高频协调成员，推理负担重。

**BMA 现状**（已核对，技术逻辑 21）：

| 环节 | 现状 | 锚点 |
|---|---|---|
| 顶层 Agent | 按档位选角色：fast→`doc_assistant`、daily→`domain`、cluster→`meta`；三者都带全套执行工具，可以自己干活 | `agent/service_react.go` `resolveGearMetaRole`；`config/roles.yaml` |
| 派发 | 顶层 LLM 调 `call_sub_agent(s)` → `dispatchOne` → 临时 `agent.NewReActAgent` 子 Agent，挂在本次会话的 Agent 树上 | `domain/subagent/dispatcher.go` |
| 子 Agent 身份 | 匿名、临时；实例 ID 形如 `<父ID>/<角色>-<序号>` | `domain/orchestrator/tree.go` |
| 结果回流 | 子 Agent 完成后经回报信封送回父邮箱，父 Agent 转述给用户 | `domain/subagent/announce.go`、`internal/mailbox` |
| 两个面 | **执行面** = 被派活；**问答面** = 被提问、回答别人（`send_message` 的 request / reply）。2026-09 之前问答面几乎零使用，补了运行时身份块、拓扑名册、邮件唤醒后才有自然样本 | `dispatcher.go` `sendMessageTool`；`blackboard_uptake.go`；`idle_pool.go` `WakeIdleForMail` |
| 用户直连子 Agent | 已有通道（`MessageAgent`：运行中走邮箱注入，终态走 Reopen + 复活） | `agent/service_react.go` `MessageAgent` |
| 提问与审批 | `ask_user` 工具 + 问答卡；计划确认 = "下级提交给父 Agent 批" | `domain/tool/ask_user.go`；`domain/subagent/plan_confirm.go` |
| "要不要问"的决策点 | 决策层已有 `need_clarify`（三原语带置信度），默认影子 | `domain/decision/decision.go` |

结论：现状就是标准的 Agent Team 模式，Lead 亲自下场。

### 1.2 Bot 模式（目标之一）

**出处定义**（`dsh-bot-mode` 插件 + Hermes Agent v0.21 "Bot Mode"）：把子 Agent 能力变成**一群有名字的 Bot**——每个 Bot 有自己的名字、头像、人格（系统提示词）和对话；Bot 是花名册里的成员，"像一个团队一样交流，而不是一个工具箱"。

**BMA 最接近的现有件**：

| 需求 | 现有件 | 差距 |
|---|---|---|
| 直接和某个子 Agent 对话 | 编排页右侧 `AgentChatPanel.vue` + `/agents/:aid/message` | 入口藏在会话的 `?view=orch` 里；对象是"树节点"不是"Bot" |
| 身份 / 人格 | `agent.PersonaInjector` 链（soul → 用户画像 → 分节注入） | 没有按 Bot 的名字、头像、人格 |
| 角色定义 | `config/roles.yaml` 8 个固定角色 | 角色是可复用的"岗位"，不是身份；其中没有通用岗位——自定义 Bot 可以带自定义岗位（§2.6） |
| 持久可续接的上下文 | `idle_pool.go` 热驻槽 | 绑定在一次会话内 |

### 1.3 Super-agent（目标之二）

**出处定义**（DeepSeek Harness 产品部《Super-agent 设计探索》2026-10-31 + 开源原型 `dsh-superagent-prototype`）：

- **目标**："让人感觉始终只有一个 Agent，而它能同时做很多事"。
- **双层架构**：**Router 负责连续性**（所有对人的沟通、任务间协调都经过它；不执行具体工作）；**Worker 负责并发**（每个任务一个隔离会话，有结论才汇报，由 Router 统一对外回复）。Worker 内部再用子 Agent 或 Team，对 Router 透明。
- **五条工程判断**：① 模型提议、程序裁决；② 先记账再动手（Outbox）；③ 外部文本永远只是数据，Router 转交备注 ≤30 词、不许写实现计划；④ 主动能力必须能灰度；⑤ 人的优先级最高（并发名额留一个给人；区分"送到了"和"读到了"）。
- **事件驱动**：Trigger 先过规则（Fast Path），少数才问模型（Slow Path）；Worker 订阅 Thread 后后续事件直通。
- **原型没有长期记忆**：一个工单的执行会话读不到别的工单。→ 记忆要自己设计，见 §2.7。
- **实验数据**：合成负载下 P50 12.4 / P95 15.7 分钟，缓存 Token 是单会话基线的 3.8 倍。合成负载、只测调度，不能直接外推。

**BMA 最接近的现有件**（全部已存在，默认 shadow/off）：

| Super-agent 概念 | BMA 现有件 | 状态 |
|---|---|---|
| Ticket（比会话活得久的任务对象） | `internal/team`：`LogicalTaskContract`、`TaskManager`、`DispatchAttempt` / `AttemptStore` | `logical_task_mode: shadow` |
| 确定性裁决核 | `ContinuationController`（B-11）、`ReadyScheduler`（C-03）、`ClaimService`（C-06） | 多数默认关闭 |
| 上下文共享不靠转述 | `TaskContextManifest v2`（U-02）、决策账本尾部注入 | `context_manifest_mode: shadow` |
| 验收与"完成 ≠ 已验证" | `VerificationReport`、`team.VerificationPolicy`、`acceptctl` | `contract_verification_mode: shadow` |
| 先记账再动手 | `mailbox_messages` 双写 + 幂等键（B-06） | 部分 |
| Worker 计划由上级审批 | `submit_plan` / `review_plan` | 在用 |
| 按项目分作用域的长期记忆 | `long_term_memory_items`、`userprofile.ProjectStore`、`.bma/PROJECT.md` | 在用；项目键要改成 git 根 |

**缺口**：没有"不许干活的 Router"；没有一等的跨会话工单；没有「群」这个工作区边界、也没有可直接下指令的总管入口；没有 Bot 身份；没有 Trigger 登记 / Fast Path；"需要人处理的事"散落在各会话里；决策账本按会话记；项目键按目录而不按仓库。

---

## 2. 目标形态

### 2.1 架构

```text
 触发源 Source
 你在某个群里发言 │ 你私聊某个 Bot │ Goal/Loop 提醒 │ DAG 定时 │ Bot 例行任务
 ────────────────────────────────────────────┬────────────────────────────────
                                              ▼
                   ┌──────────────────────────────────────────────┐
                   │ Trigger 登记（append-only，来源事件去重）       │
                   └──────────────────────┬───────────────────────┘
                                          ▼
                   ┌──────────────────────────────────────────────┐
                   │ Gate（纯代码，零 LLM）判定消息落点：             │
                   │   · 答复问答卡 → 提问者                          │
                   │   · 工单线程里发言 → 该单 Worker（直通）         │
                   │   · 私聊发言 → 该 Bot 的对话上下文               │
                   │   · 顶层流发言 → 总管                            │
                   │   · 纯控制指令(停止/取消) → 直接执行              │
                   └──────────────────────┬───────────────────────┘
                                          ▼
        ┌─────────────────────────────────┴─────────────────────────────────┐
        ▼                                                                   ▼
  ┌──────────────────────────┐                                    ┌──────────────────────────┐
  │ SuperAgent Router（总管）  │ ── ask_bot（问答面）─────────────▶ │ Bot 的对话上下文（每个 Bot  │
  │ 判定仓库 → 拆单/派活 → 协调│                                    │ 一条私聊，长寿命，只读）     │
  │ 工具面：工单类 + 传话类     │ ◀──────────── 答复回到提问线程 ────── │ 私聊里可 open_ticket(自己)  │
  └────────────┬─────────────┘                                    └────────────┬─────────────┘
               │ open_ticket / assign_ticket（模型提议）                         │ 同左
               ▼                                                                ▼
                   ┌──────────────────────────────────────────────┐
                   │ 裁决核 Core（程序裁决）— Ticket 状态的唯一写入者  │
                   │ 校验 Mandate / 预算 / 状态 / Bot 并发上限         │
                   │ 外部动作先写 Outbox 再执行                        │
                   └──────────────────────┬───────────────────────┘
                                          ▼  经 Dispatcher 受控入口派发（不改内核）
        ┌───────────────┬─────────────┴──────────┬────────────────┐
        ▼               ▼                        ▼                ▼
   Bot A 的          Bot B 的                Bot C 的          验收 Bot
   Worker 上下文     Worker 上下文           (worktree)        (全新上下文)
   [仓库 X]         [仓库 Y]                [仓库 X 的子目录]
        └───────────────┴───────────┬────────────┴────────────────┘
                                      ▼  回报信封 + 机器验收报告
                   ┌──────────────────────────────────────────────┐
                   │ 记忆结算 + 注意力漏斗：只有必须由你处理的才进顶层     │
                   └──────────────────────────────────────────────┘
```

**贯穿全图的一条铁律：聊天上下文一律只读，落盘一律走工单。** 总管和每个 Bot 的对话上下文都没有写文件、跑命令的工具（代码约束，不靠提示词）；它们要干活，只能开单。这样讨论不会顺手改文件，执行都有账可查，闲聊也不会污染记忆。

### 2.2 三块界面

| 界面 | 作用 |
|---|---|
| **群**（首页是群列表；一个群 = 一个项目的协作空间） | 进群即见顶层流：你的消息、总管的话、问答卡、工单卡。每个工单卡下是可折叠的**线程**（执行现场 + 讨论现场）。建群时选定**已存在的工作目录**并给群命名；拉 Bot、踢 Bot 都在群设置里做；同一目录可以开多个群（需求 / 修 bug / 重构） |
| **Bot 花名册与私聊** | 头像、名字、状态（待命 / 执行中 / 等输入）；点开私聊，可问可聊可派活；花名册里直接新建、编辑 Bot（含自定义岗位） |
| **工作台** | 工单列表（按群、按仓库、按"在等谁"）、收件箱「等我处理」、成本与过程审计 |

### 2.3 会话语义

| 会话种类 `kind` | 数量与寿命 | 工具面 | 说明 |
|---|---|---|---|
| `superagent_home` | **每个群一条**（v0.6 为全局一条），长寿命；群比会话长命——会话可重建，群与工单不丢 | 只读 + 工单类 + 传话类 | 该群总管的上下文靠压缩 + 工单索引 + 群成员名册 + 按需读取控制体积；总管只在**群成员**里挑人 |
| `bot_chat` | 每个 Bot 一条（私聊），长寿命 | 只读 + `open_ticket`（限自己）+ 传话类 | 挂起 / 唤醒 / 冷启动复用热驻池的槽机制 |
| 工单的 Worker 上下文 | 每次尝试一份，短寿命 | 岗位工具面（可读可写可执行） | 仍是会话树上的子 Agent 节点；心跳、墙钟、熔断、验收、打捞、worktree、检查点全部原样生效 |
| 验收上下文 | 每次验收一份 | 测试助手的工具面 | 每次新建，不带执行者的历史 |

**会话不再是用户要管理的单位**：没有"新建会话"、没有会话级档位、没有工作目录选择。**工作目录首先是群的属性**（建群时选定，必须是已存在的目录，不自动新建），**工单继承群的目录并可在群目录内收窄**（活动范围与写边界），**项目是记忆与约定的范围**（§2.7）。

### 2.4 群的两个面：执行面与问答面

现有团队里每个 Agent 本来就有两面：**执行面**（被派活、动手干）与**问答面**（被提问、回答别人）。问答通道 2026-09 已经修通（§1.1），但旧模式下派活靠动态实例 ID 寻址、视野按树层级切分，问答面始终不顺。群天然适合它（群成员是稳定 Bot 名、工单线程天然是讨论现场）：

- 群成员是**稳定的 Bot 名**，寻址就是"@某人"，不再拼实例 ID；
- 工单线程既是执行现场也是讨论现场：Worker 干着活，你和同事 Bot 在同一线程里说话，**下一轮就进它的上下文**——一边讨论一边执行。

| 面 | 是什么 | 在哪发生 | 用哪个上下文 | 工具面 | 是否结算 |
|---|---|---|---|---|---|
| 执行面 | **派**：把活交给某个 Bot | 工单线程 | 每单新开的 Worker 上下文 | 岗位工具面 | 结算 |
| 问答面 | **问 / 聊**：向某个 Bot 提问、讨论 | 顶层流、任意线程、私聊 | 总管上下文 / Bot 对话上下文 / 在跑的工单上下文 | 只读 | 不结算 |

**你在群里有三种动作**：

| 动作 | 你说的话 | 系统的行为 |
|---|---|---|
| 派 | "把登录页做了" | 顶层：总管开单派活。线程里：当前 Worker 无权扩范围，转总管开子单或改单 |
| 问 | "这个函数在哪""X 做到哪了" | 总管答得了的（进度、工单情况）直接答；答不了的经 `ask_bot` 问相应 Bot，答复原文转述 |
| 聊 | "先别写，我们讨论下方案" | 线程切到**讨论中**：Worker 停写只讨论；你说"继续"才恢复执行 |

**Bot 之间**：

- 线程里 @ 同事 = 问（问答面）。对方在跑工单，就在自己的工单上下文里答（它有现场上下文）；空闲就用它的对话上下文答（只读工具可查代码）；答复回到提问线程。**一个群就是一份花名册，全员可寻址**——取代旧的"三级视野矩阵"。
- 要把活转给别人 = 派：必须开子工单（嵌套深度有界）。
- "收到提问当轮必须回答""问句类型错标提示""里程碑播报"沿用现有机制；跨 Agent 询问事件在线程里渲染成"问 / 答"卡片。

**度量**：每张工单线程里的问答条数、总管经 `ask_bot` 转问的次数，进基线对比。

### 2.5 群与工单的规则

**多个群。一个群 = 一个项目边界 = 一个协作空间。**（v0.6 的「一个整体大群」已被 2026-12-02 的建群需求取代，见 D8、D9、D19–D24。）

- **群的构成**：名字、工作目录（**必须已存在**，不自动新建）、成员 = 你 + 群总管 + 你拉进来的 Bot。群总管默认是内置的 `bot_router`。
- **以项目为本**：想给某个项目派活，就进（或建）那个项目的群。同一目录可以开多个群（需求 / 修 bug / 重构并行），互不干扰；建第二个时只**提示**已有群，不强制复用。
- **群是派工边界**（由代码执行）：总管只能把工单派给**本群成员**；工单的工作目录取群的目录，可在群目录内收窄。Bot 不在群里就拒绝派工，并提示「先把 X 拉进群，或改派给群内成员」。
- **成员变动**：拉人幂等；踢人只打 `left_at` 标记，不删历史，也**不影响它已认领的工单**（那些继续跑完，结果照样回到群里）。踢出只决定「以后还能不能派给它」；重新拉回时复用原成员行。
- **群比会话长命**：群的会话可以重建或归档，群与工单不丢；群的工单按 `group_id` 查，不按 `session_id`。归档是软删除。群表都带 `owner`。
- 子 Agent 的活动折叠在父工单线程下，不另开群。

**两层视图**（解决"群里会不会很吵"）：

- **顶层流**（默认只看这层）只有四类：你的消息、总管的话、问答卡、工单卡状态变化。
- **工单线程**（点开工单卡才看）：Worker 的过程、工具活动（可折叠）、问答、你在该线程里的插话。

底层消息沿用 `agent_messages` / `mailbox_messages` / `session_events`，都带 `thread_id`（= 工单号）；界面按线程过滤。

**规则（由代码执行，不靠提示词）**：

1. 你在群顶层流发言 → 总管：拆单、派活；同一句里的多个活拆成多张工单。
2. 你在顶层流 @ 某 Bot 派活 → 仍由总管开单并**指定**该 Bot（工单才是委派；要不要改成跳过总管的 Fast Path，见 §13 待确认 1）。
3. 你在工单线程里发言 → 直通该单 Worker，不经总管。
4. 线程里 @ 同事 Bot 是沟通，不是委派。
5. Agent 间连续唤醒默认最多 3 次，人一介入清零。
6. 同一个线程里同一个 Bot 只有一个身子；并行靠"分身"（§2.7）。
7. Worker 的进度只进线程；里程碑只改工单卡状态，不单独刷消息。
8. 同一个仓库同时在跑多张单时，这些 Worker 互相同步"谁在改哪里"。
9. 跨群：总管不跨群派工。别的群里的 Bot，除非也在本群成员里，否则对本群总管不可见、不可派。

### 2.6 Bot 私聊、自定义 Bot 与杂事 Bot

- 花名册里点开任一 Bot 可私聊；一条 Bot 一条私聊，长寿命，有记忆。
- **私聊里可以派活**（方式已选定）：你已经指定了人，不需要总管路由。你说的话由该 Bot 的对话上下文处理：

  | 你说的话 | 它怎么办 |
  |---|---|
  | 问 / 聊 | 直接答（只读工具可查代码、查工单） |
  | 派 | 调 `open_ticket`（负责人只能是它自己）→ 工单走统一流程（新上下文执行、结算、进工作台和总管的工单索引）→ 结果以工单卡 + 摘要回到私聊 |

- 私聊派的活**不刷群顶层流**：它出现在工作台里，不打扰你在群里的事（多群之后总管不止一个，它进不进某个群总管的【工单索引】，见 §13 待确认 3）。
- 私聊不在群里，没有默认目录：派活时你说了目录就用它，没说就问一次。不猜，也不新建目录。
- **自定义 Bot 是一等功能**：在花名册里新建 / 编辑 / 删除 Bot，不用改配置文件。新建时填名字、头像、人格说明，选**岗位**，勾工具（只能在岗位工具面内收窄），配默认模型、技能、并发上限、每单问人次数。
- **岗位可以是现有的 8 个角色，也可以是自定义岗位**：自定义岗位 = 一段职责说明 + 从内建工具目录里勾选工具。它随 Bot 记录一起存库，启动时重新注册——现有的动态角色只存在进程内，重启即丢，不能只靠它。
- **杂事 Bot 不预置**：需要时用自定义 Bot 做一个（自定义岗位，勾上文件读写、命令、检索），再在配置里把 `bots.default_chore_bot` 指向它。之后一句话的小活，总管默认派给它；留空则总管按花名册里的 Bot 描述自己挑。

**为什么私聊里的活也开工单，而不是让 Bot 在聊天里直接干**：一是一件活一个干净上下文，干完结算、下次同仓库能接上；二是聊天上下文不被杂事撑大；三是和总管用同一条铁律，只有一套规则。代价是多一跳（对话上下文 → 工单上下文），对杂事可以接受。

#### 2.6.1 Bot 的定义与整体流程（D27 定稿，2026-12-02，已落地 `3b7d577`）

**一句话**：Bot 不是「某个角色的化身」，而是 **domain 类型 + 一份给定的职责**。
预置的 8 个和你新建的是同一种东西，只有数据不同。

**用户定稿（2026-12-02）**

| 决定 | 含义 |
|---|---|
| **Bot = domain 的副本，「domain 复制做实事」** | 合成时复制 `domain` 角色（类型、模型、沙箱配置继承），改身份/职责/工具面/提示词。不另起一套角色类型，也不做 domain 的「下属角色」 |
| **8 个旧固定角色暂时全部废弃** | Bot 不再引用任何固定角色。`roles.yaml` 里那 8 条**暂留**（旧 meta/domain 路径还在用：`auto_dispatch_roles` / `judge_role` / fast 档 / 验收），批次 K 随旧路径一起删 |
| **只保留 `domain` 与轻量模型** | `domain_agent` 段是 Bot 的复制来源；`lightweight_model` 只负责摘要与压缩（会话标题/摘要/剪枝/评委等轻量调用），不参与干活 |

**现状为什么不对（按角色）**

| 问题 | 表现 |
|---|---|
| 定义散在三处 | `config/roles.yaml`（工具、模型）、`pkg/prompts/fixed_roles.go`（职责提示词，编译进二进制）、`internal/bot/builtin.go`（名字、人设、选人描述）。改一个预置 Bot 的职责要改代码重新发版 |
| 双轨 | `role_id` 非空走「内置岗位」，为空走「自定义岗位」：两套校验、两套提示词拼装；自定义 Bot 还拿不到公共纪律段 |
| 身份被角色绑死 | 想给代码助手加个联网工具得改 yaml；想再建一个「只负责支付模块的代码助手」只能从零写 |
| 两套 ID 指同一个东西 | `code_assistant` 与 `bot:bot_code_assistant` 并存；旧 meta/domain 仍可直接派前者 |
| `model_id` 是死字段 | 只在存储与接口之间原样往返，没人拿它选模型：预置 Bot 靠值拷贝角色的模型配置，自定义 Bot 用零值回落 |
| 职责边界来源错位 | 派发时内核要的 `responsibility`（防长循环里角色漂移）传的是**工单标题**，不是这个 Bot 的职责 |

**Grok Bot 的做法**（[创建与管理](https://docs.x.ai/grok-bot/bots)、[工作原理](https://docs.x.ai/grok-bot/how-grok-bot-works)）

| Grok Bot | 做法 | 对 BMA 的启发 |
|---|---|---|
| Bot 是什么 | 长期共事的队友：名字 + 头像 + 一句话岗位 + **一份明确的职责** + 自己的对话与记忆 | 身份与职责都属于 Bot 这一行数据 |
| 怎么建 | **不选类型**：起个名，第一条消息告诉它「职责、信息来源、哪些操作要批准」 | 建 Bot = 起名 + 写职责 + 勾工具，没有「选角色」这一步 |
| 一个 Bot 一件事 | 「说不出一句话的职责，就是两个 Bot」 | 职责是一段必填说明，不是一个枚举 |
| 主 Bot | 主要联系人，协调其他 Bot；活从它进，可以转给专职 Bot | = 总管（只转，不干） |
| 何时单开 Bot | 同类请求反复出现、有自己的来源 / 规则 / 日程 | 新建走界面，不改配置文件 |
| 能力形状 | Grok Build 的子类型只有 `general-purpose` / `explore` / `plan`，是**默认工具集**不是身份 | 工具面显式存在 Bot 上；预置 Bot 兼作模板（复制一个来改） |
| 人设 | 只是行为叠加层（语气、关注点），与能力分开 | `persona` 保留为可选 |
| 复用 | 复制 Bot（带配置不带历史）、分享为模板 | 复制 = 复制职责 + 工具 + 模型 |

**新定义**（一个 Bot 一行）

```yaml
id: bot_code_assistant
name: 代码助手            # 名字
duties: |                 # 给定的职责（必填）：做什么、做到什么程度、不碰什么
  负责新增功能、改业务逻辑、重构、修 bug。
  改完要自己验证：能跑测试就跑测试，跑不了至少编译/执行一次。
description: 写实现的人……   # 给总管看的一句话：什么活找他（选人依据）
persona: ……               # 怎么说话（可选）
tools: [ReadFile, WriteFile, EditFile, RunCommand, ……]   # 显式工具面
skills: []
model: {ref: ark-deepseek-v4-flash, thinking: medium}   # 这个 Bot 自己的模型
wall_clock_min: 0         # 每单默认时限；0 = 全局默认
max_parallel: 1
ask_budget: 3
```

- **没有 `type`，没有 `role_id`**：类型恒为 domain，由代码合成时写死。
- **原来的双轨合并**：`role_id` + `custom_post{title, prompt, tools}` + `tools` → `duties` + `tools`。
  预置的 8 个和你新建的是同一种行，只是预置行自带了职责 / 工具 / 模型。
- **工具面显式**：运行时只认 `tools`。新建时从目录里勾，或者「复制一个预置 Bot 来改」。
- **预置行可以改**：`builtin` 只表示「启动时补缺」与「不物理删除」，职责 / 工具 / 模型都能在界面上改。

**提示词拼装**（所有 Bot 一条路径）

```
【Worker 通用纪律】  ← 新增 prompts.BotWorker：承接一整张工单怎么干（自己查、自己改、自己验证、对验收标准负责、不派兵）
【你的职责】        ← duties
【人设】            ← persona（可选）
```

预置 8 个的职责段**照搬现在 `fixed_roles.go` 里的内容**（都是跑过真实任务的），只是从
「编译进二进制」变成「种子数据」。通用纪律段不照搬旧的 `LeafCommonBlock`——那一段是
「规格已给死的叶子」口径（不探索直接写、集成由上级负责），与 Bot 的位置不符，按 Bot 重写。
新增提示词段属语义变更，`prompts.Version` 要 bump。

**整体流程**

```
① 建 Bot   预置 8 个启动播种（只补缺不覆盖）；自己建的走界面：
           起名 → 写职责 → 勾工具（或复制一个预置的）
           ↓ 写 bots 表（带 owner）→ 注册运行时角色 bot:<id>（恒 domain，Parents=[bot_router]）
② 建群     绑定一个已存在的工作目录 → 拉 Bot 进群
③ 下指令   你对总管说 → 总管判定进哪个群 → 读群成员 Bot 的 description → 开单 / 拆单 / 派单
           ↓ responsibility 传 Bot 的职责（不再传工单标题）
④ 执行     assign_ticket → 新起一个隔离的子 Agent（角色 bot:<id>）
           提示词 = Worker 通用纪律 + 这个 Bot 的职责 + 人设；工具 = Bot.tools；模型 = Bot.model
           Bot 自己把活干完（不派兵）→ pending_acceptance
⑤ 验收     通过 → done，回执回到群；不通过 → 打回 / 重摇
⑥ 改 Bot   界面上改职责 / 工具 / 模型 → 热重载，下一单生效（进行中的不受影响）
```

**迁移**

- `bots` 表：`role_id`、`custom_post` 退役（留列、停读写）；新增 `duties`、`thinking`、`temperature`、
  `wall_clock_min`；`description`、`tools`、`model_id`、`skills` 直接复用。
- 已播种的 8 行：一次性补齐 `duties` / `tools` / `model_id`（只补空字段）。
- `roles.yaml` 的 8 个固定角色：Bot 不再引用（`TestDeprecatedFixedRolesNotUsedByBots` 锁住）；留给旧 meta/domain
  路径，批次 K 随旧路径一起删。yaml 里已加废弃标注（「要一个能整块干活的 Worker，建一个 Bot」）。
- **旧格式行的处置**：`role_id` 列的值不再映射成任何字段；`custom_post{title,prompt,tools}` 的 prompt 搬进
  `duties`（没有 prompt 用 title），`tools` 不再读列（旧行若从没写过 `tools`，`FillBotGaps` 会补默认）。
  两列**不 DROP**：底账 append-only，老行留作历史。

**与 Grok 刻意不同的两点**

1. **总管不干活**（D1）：Grok 的主 Bot 自己也能干；这里一律开工单，账本才完整。
2. **一单一隔离**：Grok 的 Bot 有跨任务的对话与记忆；这里每张工单是新的干净上下文。
   Bot 的长期记忆（Grok 的「规则 + 工作日志」）是后续批次，用记忆层做，不靠复用会话。

   顺带查实一处（读代码 + 测试复现；尚未用真实模型实跑）：Bot 是 domain 类型，于是派发
   内核里「按 domain 类型生效」的规则本来会落到每一张工单上。它们全是写给 LLM 编排者看的
   （拒绝文案在教调用方怎么改口），工单执行器读不了，被拒一次这张工单就 failed：

   | 规则 | 位置 | 对工单的影响 |
   |---|---|---|
   | 允许名单 `auto_dispatch_roles` | `DispatchBoundTask` | **线上配置下任何 Bot 都派不出去**：名单是三个固定叶角色，`bot:<id>` 永远不在里面 |
   | 同父同名活跃查重 | `dispatchOne` | 同一个 Bot 并行接第二张单被拒，`max_parallel > 1` 永远不生效 |
   | 热驻槽复用守卫 / 热驻派发 | `dispatchOne`（`domain_hot_resident_enabled: true`） | 上一单的热驻槽还在时下一单被拒一次；进了热驻就沿旧会话续作，且不处理工单绑定 |
   | 依赖门 | `dispatchOne` | 按 LLM 计划看板判依赖，工单不在看板里 |

   **更正**：早先版本把「同名热驻槽复用」「领域档案冷复活」也算进来，实际它们在
   `call_sub_agent` 工具路径里，工单派发不经过。

   **做法（已落地）**：新增 `DispatchWorkerTask`（工单入口），与 `DispatchBoundTask` 共用
   `dispatchOne` 主链，只跳过上面四项；旧入口与 LLM 派发路径行为不变。三条测试先红后绿。

**实施顺序**（确认后约 1–1.5 天）

| # | 做什么 | 状态 |
|---|---|---|
| 1 | 数据模型 | **已落地**：`BotSpec` 去掉 `RoleID` / `CustomPost`，加 `Duties` / `Thinking` / `Temperature` / `WallClockMin`；`Validate` = 职责必填 + 工具逐个过目录 + 派发工具拒收；migration `027_bot_duties.sql` 与 `EnsureBotsSchema` 同步 |
| 2 | 角色合成 | **已落地**：`RoleFor` 收成一条路径（复制 domain，恒 domain）；新增 `prompts.BotWorker`，`Version` → `20261202-2`；`TestRoleFor_DoesNotInheritDomainPowers` 锁住「不继承派发工具与编排提示词」 |
| 3 | 种子 | **已落地**：预置 8 个自带职责/工具/模型（`internal/bot/builtin.go`）；存量行只补空字段（SQL 内 CASE 守卫）；旧自定义岗位行职责从 `custom_post` 搬进 `duties`（`BackfillLegacyCustomPosts`） |
| 4 | 派发 | **已落地**：`Executor.Responsibility` 取 Bot 职责（无 Bot 的老路径退回标题）；工单入口 `DispatchWorkerTask` 跳过允许名单/同名查重/依赖门/热驻（`f5d8df4`） |
| 5 | 接口与入口 | **已落地**：`/api/bots/catalog` 改给 `templates` + 工具目录；新建只给职责时补 `bot.DefaultTools()`；`ReactService.SetSupervisorRole` 由 bootstrap 在 superagent 接线成功后注入 `bot_router`（未注入时档位映射不变） |
| 5 | 接口与清理 | API 字段同步；删 `BuiltinRoleIDs` / `ResolveBuiltin`；测试先红后绿；文档 |

### 2.7 记忆模型：按作用域存放，每个工单开工时重新装配

**原则**：记忆不放在上下文里，按"跟谁走"分层存放；每单开工给 Worker 编一个干净的窗口；工单结束时做一次"记忆结算"。

**同一个 Bot 接多个活怎么排**：

- 默认**一前一后**：每个 Bot 有"同时在跑的工单数上限"（`max_parallel`，默认 1）；第二个活排队，工单卡上能看到"排在谁后面"。
- 想真并行：把上限调成 2 —— 同一个身份、两个互相独立的上下文（"分身"），各自装配各自项目的记忆。只读 / 轻量岗位默认允许多个分身。
- 排队还是分身，**记忆处理方式完全相同**。

**项目 = git 仓库**：

- 项目键 `ProjectKeyFor(目录)`：git 仓库根 → 规范化；不在 git 里 → 退回目录本身。带缓存。BMA 自己的 worktree 副本是 linked worktree，要归并回主仓库。
- **目录** = 活动范围与写边界（沙箱不变）；**项目** = 记忆、决策、约定的范围。
- 项目级文件（`AGENTS.md` / `CLAUDE.md`、`PROJECT.md`、项目偏好）在**仓库根**找；工作目录自己的 `.bma/PROJECT.md` 作为局部地图保留。
- 存量记忆的键迁移：启动时幂等重写（旧键 = 目录 → 新键 = 仓库根）；两个旧目录并成一个新键时的唯一键冲突由 Phase 0 预研定合并策略。

**记忆分层**：

| 层 | 键 | 放什么 | 何时注入 | BMA 现成载体 |
|---|---|---|---|---|
| ① 全局 | owner | 用户画像、通用技能、人格底座 | 总管与 Bot 对话上下文恒注入；Worker 只注技能与人格底座 | `user_profile.md`、技能库、`soul.md` |
| ② 项目 | project_key（git 根） | 项目自述、项目偏好、项目长期记忆条目、**项目级决策** | 在这个仓库干活的所有 Bot 都注入，不分 Bot | `.bma/PROJECT.md`、`AGENTS.md`、`userprofile.ProjectStore`、`long_term_memory_items(scope=project)` |
| ③ Bot | bot_id | 人格 + 这个 Bot 自己沉淀的经验技能 + 它的私聊与问答历史 | 该 Bot 恒注入 | `bots.persona`、`skills_learned`（作者 = 该 Bot）、`bot_chat` 会话 |
| ④ 工单台账 | (bot_id, project_key) | 这张单做了什么、结果、改了哪些文件、证据、未决项、未答复按默认执行的假设 | 下次同仓库开工时注入一行一条的历史清单 | `tickets` 表 + 留在仓库里的进度文件 |
| ⑤ 工单上下文 | ticket_id | 本次任务的全部过程消息 | 只在该工单执行期间 | Worker 上下文（`agent_messages`） |

**不新建"Bot × 项目"记忆库**：关于一个项目的事实属于项目，谁在这个项目干活都该看到；"这个 Bot 在这个项目做过什么"直接从工单表查出来。

**开工装配**（固定前缀 + 尾部块，不参与压缩；只放引用，需要再读）：

1. Bot 岗位提示词 + 人格一句话；
2. 项目常驻：仓库根的 `AGENTS.md` / `CLAUDE.md`、`PROJECT.md` 概览、项目偏好、项目长期记忆有效视图；
3. 这个 Bot 在这个项目的历史工单（最近 N 条，一行一条，带进度文件路径）；
4. 这个项目**现行有效**的决策（按项目过滤）；
5. 工单原文 + 验收条目 + 原始消息引用（总管不许改写）；
6. 从**本项目**过往工单上下文里按工单目标相似度召回的少量片段。

**收尾结算**（工单终态时的确定性步骤）：

1. 工单记录 → `tickets` + `ticket_events`；
2. 进度文件留在仓库里：`<仓库根>/.bma/tickets/<ticket_id>.md`（做过什么、没做什么、卡在哪、关键决定、按默认执行的假设）；
3. 本单里你做的决定 → **项目**决策账本；只关于本单任务的留在工单上；
4. 可复用的经验候选 → 现有经验沉淀管线，项目键取**工单所属仓库**；
5. 工单上下文原地归档（append-only、可查），按项目键建索引供下次召回；
6. Bot 自己的教训 → 该 Bot 的经验技能。

**业界对照**（详见附录 B）：

| 做法 | 来源 | 对本方案的意义 |
|---|---|---|
| 子 Agent 每次调用都是新实例；记忆分跨项目与随仓库两个作用域 | Claude Code 子 Agent 持久记忆 | 同一人格 + 两层作用域，和上表 ③ ② 一致 |
| 长期记忆放在自定义命名空间里，键 =（用户, 应用上下文） | LangGraph 记忆 | 键是元组而不是"会话" |
| 轮班的工程师每次都没记忆 → 靠进度文件 + 功能清单 + git 提交交接 | Anthropic《Effective harnesses for long-running agents》 | 进度文件留仓库；每次新开会话也能接上 |
| 单 Agent 私有记忆与团队共享记忆分开 | Letta MemFS 与共享记忆仓库 | Bot 私有 vs 项目共享的划分 |
| 原型无长期记忆：工单之间严格隔离，教训靠人写进 `AGENTS.md` | DSH Super-agent 原型 | DSH 把这件事留给了人；BMA 有现成的自动沉淀管线 |

### 2.8 提问机制：少问，且问对人

**目标**：把"问你"当成系统里最贵的资源。先穷尽不问人的办法；不得不问时，由"离答案最近、转述损耗最小"的那个出口问；问过一次就记住。

**第一层：不问人的四级台阶**（想提问前按顺序走，由代码强制）：

1. **查**：代码、文件、报错、文档、项目记忆、现行决策账本。提问工具先查账本——同轴已有现行决策，直接返回该决策，不问。
2. **问同伴**：线程里 @ 懂行的 Bot（问答面）。侦察员、审查助手都只读，问它们零风险、零打扰。
3. **按默认做，标注假设**：可逆的选择按推荐默认先做，工单上记"假设 X"；交付时统一列出，你随时可以否决。
4. **问人**：只在下面三类之一成立时才允许。

**允许问人的三类情形**（代码判定，不由模型自评）：

- **不可逆或越界**：删除 / 覆盖既有产物、迁移 / schema、部署、花钱、超预算、超出本单授权（现有破坏性操作审批门就是这一类）。
- **路线分歧**：两条路都成立，选错返工大，且账本里没有现行决策。
- **关键信息缺失**：做什么、在哪个仓库、验收是什么，无法从消息和账本推断。

其余一律走第 3 级。拿不准算不算这三类（灰区）交给现有决策点的 `need_clarify`：现在是影子，按点晋级强制并设置信度阈值；决策服务故障时回落到"可逆按默认做，不可逆才问"。

**第二层：谁问——三个出口，一张卡**：

| 问题类型 | 谁问 / 谁批 | 为什么 |
|---|---|---|
| 开工前的澄清（做什么、哪个仓库、验收、先做哪个、值不值得做）；跨工单冲突；预算与优先级 | **总管问** | 此刻还没有 Worker；总管手里有你的原话、所有工单和账本，能把几张单的同类问题合并成一张卡 |
| Worker 的执行计划（中大型任务） | **总管批，不问你** | 现有"下级提交计划给父 Agent 审"的通道原样可用；总管比对账本里的现行路线与验收标准；高风险的才转成给你的审批卡 |
| 执行中才暴露的具体阻塞（两个模块接哪个、依赖版本冲突、迁移会删表） | **Worker 直接在工单线程里问**，不经总管转述 | 细节在 Worker 手里，转述必失真；证据（文件路径、报错原文）直接上卡，答案直接进它的上下文 |

三种都进同一张问答卡（落在对应的工单或群里）；你在一个地方答。

**第三层：问过就记住**：

- 你的每个回答自动写进**项目**决策账本（带轴）；Workers 每轮都能看到现行决策；提问工具先查账本，同轴已有决策就不许再问。
- 你否决"假设"时同样进账本，以后不犯。
- Worker 的问题被回答后，总管只收到"产生了这条决策"的通知（用于同步到其他在跑的工单），不转述答案本身。

**第四层：问题的质量与限额**（代码校验）：

- 必须是选择题（≤4 项）+ 推荐默认 + 一句话理由 + 证据引用；实在列不出选项才允许问答题。
- 每张工单"问人"次数有上限（默认 3 次）；超了说明理解偏了 → 总管介入复盘，而不是继续问。
- 超时未答：可逆的按推荐默认继续，并在工单上标注"未答复，按默认执行"；不可逆的一直等，不超时放行。
- 同一问题不重复问：按工单 + 问题指纹去重；多张工单的同类问题由总管合并。
- 进顶层流的只有问答卡本身；Bot 之间的问答只在线程里。

**度量**：每张工单"问人的次数"进基线对比。

### 2.9 旧能力去向表

> 依据：技术逻辑 21（现行全链）全文，03 / 04 / 05 / 11 / 13 / 15 / 17 / 18 的主要章节，22–24 的结论与方案要点。核对范围见附录 A。

用户的要求是"把有用的保留，并在新版中合适的用上"。下面三张表逐项标出去向。

#### 甲、原样复用（执行内核，不改）

| 能力 | 锚点 | 在新版里 |
|---|---|---|
| ReAct 循环与守卫（连读守卫、停滞守卫、非法调用计数、工具配对修复、视觉降级） | `agent/react_agent.go` | 每个上下文都用：总管、Bot 对话、Worker |
| 压缩三引擎（轻裁剪 / 摘要 / 摘要 DAG）与失败隔离降级 | `domain/memory/context_engine.go` | 见乙第 1 项的重新绑定方式 |
| 派发生命周期（心跳巡检、墙钟预警、失败分类与机读标记、叶子自动重试、失败打捞、接力熔断、检查点与失败分支三选） | `domain/subagent/dispatcher.go`、`salvage.go`、`relay.go`、`failure_prune.go` | Worker 的每次尝试 |
| 机器校验闸门（可执行证据、冒烟、引用完整性、运行时 / 视觉探针、验收逐项计分、跨域契约检查） | `dispatcher.go` 收尾、`smoke_check` / `integration_check` 等 | 工单收口时的验收依据 |
| worktree 隔离与合并门 | `worktree.go`、`merge_worktree.go` | 同一仓库并行工单的隔离方式 |
| 回报信封与回灌预算、波聚合整合纪要、展开式召回 | `announce.go`、`map_dispatch.go`、`expand.go` | Worker → 总管的结果回传；高扇出时防淹没总管上下文 |
| 工具系统两道门、Guard 链、沙箱、审批链、内置工具、数据围栏 | `domain/tool/*` | 不动；"对话上下文只读"也靠它执行 |
| 共享 KV / Spec（CAS、单写者、失效留痕） | `shared_memory*.go` | 工单 Mandate 的落地载体（见乙） |
| 长期记忆生命周期、画像与偏好、技能治理 | `memory_lifecycle.go`、`userprofile`、`skill` | 记忆模型的载体 |
| 插件系统（含自安装闭环、bundle、项目包） | `internal/plugins` | Bot 的能力面 |
| 事件管线、SSE、桌面壳、自动更新、通知通道 | `internal/server`、`cmd/desktop` | 不动；通知的触发条件改（见乙） |
| 模型层（角色级 / 实例级切换、备胎链、探活） | `internal/model` | Bot 级默认 + 工单级覆盖 |

#### 乙、改造后用在新版

| # | 能力 | 现状锚点 | 新版怎么用 |
|---|---|---|---|
| 1 | 压缩三引擎按档位选 | `NewQuarantineEngine` 按档位键选引擎 | 改按**上下文种类**选：对话上下文用轻裁剪或摘要，工单 Worker 用摘要，超长工单用摘要 DAG |
| 2 | 跨 Agent 协作问答（问答面） | `sendMessageTool`、运行时身份块、拓扑名册、`WakeIdleForMail` | 群问答面：稳定 Bot 名寻址，被 @ 即入线程（§2.4） |
| 3 | 用户直连子 Agent | `MessageAgent`：运行中邮箱注入、终态 `ReviveWithMessage` | 线程直通：线程里发言下一轮生效；工单结束后再发言 = 复活返工 |
| 4 | 讨论模式 | 提示词【讨论模式】+ 执行模式轴 `answer_only`（`decision_axes.go`） | 线程"讨论中"状态：停写只讨论，你说继续才恢复 |
| 5 | 人在回路三通道 + 问答卡 | `ask_user` 单题 / 批量、审批钩子、提交韧性、草稿保留 | 统一问答卡：总管问、Worker 问、审批三种出口（§2.8） |
| 6 | `need_clarify` 决策点、任务级意图分诊 | `domain/decision`（`need_clarify`、`decideTaskTriage`） | 问不问人由它判；总管是否拆单参考任务性质判断 |
| 7 | 决策账本（多轴、分段预算注入、计划冲突提示、验收标准锚） | `agent/decision_ledger.go` | 改按项目记；提问前先查；Worker 计划与现行路线比对 |
| 8 | 计划确认 | `submit_plan` / `review_plan`、`planIsTrivial` | Worker 的计划由总管批，高风险转你的审批卡 |
| 9 | 续跑决策 | `subagent/continuation.go`、技术逻辑 24（父决策续跑、`awaiting_parent_decision`） | Worker 触限时向总管投决策请求，总管定续跑或放弃；你点"继续"只是提醒总管 |
| 10 | 触限不拖住全群 | 技术逻辑 24 R3（触限被升级成整树挂起） | 一个 Worker 触限只暂停它自己，同群其他工单照跑 |
| 11 | 验收闭环 | 机器校验闸门、`VerificationReport` / AgentResult v2、`acceptctl`、测试助手机读契约、演示阶段 | 工单必经"待验收"状态；验收 Bot = 测试助手，每次新上下文；你 accept / return |
| 12 | 热驻池 | `idle_pool.go`：槽、TTL、LRU、任务队列、冷驻复活 | 不再当记忆用；用来管 Bot 对话上下文的挂起与唤醒；可选让同一 Bot 在同一仓库的连续两单续用上下文（默认关） |
| 13 | 任务台账 | `task_ledger.go`（完成项禁止重派） | 升级为总管的【工单索引】 |
| 14 | 看板计划与依赖门 | `write_plan`、依赖校验、就绪通知、C-03 就绪调度 | Worker 内部的步骤计划；子工单依赖就绪后自动开跑 |
| 15 | 兄弟产出摄取、复用守卫、领域档案 | `blackboard_uptake.go`、`reuse_guard.go`、`domain_profile.go` | 同仓库并行 Worker 之间同步"谁在改哪里"；领域档案作为项目记忆的种子 |
| 16 | Spec 强制门与契约检查 | `WriteSpec`、派发前 Spec 门、跨域契约检查 | 开单时 Core 写 Spec 槽（目标 / 验收 / 文件 / 校验级别 / 契约）；子工单之间用它对接接口 |
| 17 | 界面部件 Widget | `widgets.Manager`、`widget_push_data`、`WidgetFrame` | 工单卡与问答卡的底座；Worker 用 `widget_push_data` 把进度推到卡片 |
| 18 | 产物展示 | `ShowArtifact`、ArtifactCard、FileViewer、工作区文件服务 | 工单卡的交付区：结果预览、验收对象 |
| 19 | 监控页与效率审计 | 执行日志、日志分析、效率审计、支路成本表 | 工作台的"成本与过程审计"：每单 Token、轮次、问人次数 |
| 20 | 事件三档分类 | `turns.ts`、`eventStyles.ts` | 扩展为群的两层视图：顶层流 / 线程 / 工单卡 |
| 21 | 会话级能力 | 技能选择器、模型覆盖、思考强度 | 改挂到 Bot（默认值）与工单（单次覆盖）上 |
| 22 | 输入侧 | 文件附件上传、输入补全、图片与视频链路 | 总管入口与私聊的输入框原样复用 |
| 23 | Goal / Loop、`schedule_followup` | `internal/goal` | 触发源；工单等外部事件时用 `schedule_followup` 回查 |
| 24 | DAG 定时任务 | `internal/dag`（定义在 `schedules/*.yaml`） | 触发源：到点向总管投消息开单；顺手修"只跑首波"的缺陷 |
| 25 | 工作流量产流水线 | `internal/workflow` | 大任务的一种执行方式：开"量产工单" → 冻结配方 → 量产；人审进收件箱 |
| 26 | 外部 Agent 调用 | `CallExternalAgent` | Worker 的工具：把活转给本机其他 Agent |
| 27 | 通知与导出 | webhook + 浏览器通知（按会话终态触发）；会话导出 | 通知改为"等你处理的事新增"时触发；导出改为工单导出 |
| 28 | 权威身份 | 技术逻辑 22 A-01 ~ A-03、24 R4 / R5（身份靠 ID 字符串推断） | 每个 Worker 上下文带权威身份：Bot、岗位、工单、尝试、运行代次；权限与调度不再解析字符串 |

其中第 2、3、4 项合起来就是 §2.4 的"一边讨论一边执行"；第 5 ~ 8 项合起来就是 §2.8 的提问机制；第 7 项与 §2.7 的记忆模型是同一件事。

#### 丙、删除

| # | 删除项 | 说明 |
|---|---|---|
| 1 | TUI 全部 | `backend/internal/tui`、`backend/cmd/tui`、`test/tui`、三处构建脚本、`backend/internal/tui/.bma/*` |
| 2 | 档位体系 | 档位 → 顶层角色映射、`/sessions/:id/gear`、档位下拉、`escalate_gear`、档位使用信号（`gear_signals.go`）、档位建议决策点、`default_gear` 配置 |
| 3 | meta / domain / doc_assistant 作为顶层角色的装配 | 纪律片段迁入总管与 Worker 提示词后删除 |
| 4 | 以 Agent 树为中心的界面 | 编排页（`?view=orch` 左树 + 右面板）；树数据仍在，作为执行视图 |
| 5 | 向顶层注入"空闲领域 Agent 清单" | `domain_reuse_roster_inject` |
| 6 | 旧会话模型 | "新建会话"入口、会话级档位 / 目录选择、存量会话数据（§2.10） |
| 7 | 已退役的死代码 | verifyloop（未接线）、邮箱广播桶与 Forward、soul 分类器与温度、`agent_snapshots`、`topics` / `topic_archives`、`agent_registry`、`decision_logs`、`memory_write_failures` |

### 2.10 存量数据清理与 `.bma`

**存量会话直接清除，不留任何东西**（用户已定）。时点：Phase 7，与删除旧路径同一批——Phase 0 的基线还要用现役模式跑，所以不能提前。

| 清除 | 保留 |
|---|---|
| 会话及其从属数据：`session_history`、`session_events`、`session_logs`、`agent_events`、`agent_messages`、`agent_compress_states`、`agent_tree_nodes`、`mailbox_messages`、`session_boards`、`session_decisions`、`session_directive`、`goal_reminders`、随会话走的流程运行记录 | **工作目录**及其 `.bma/` 下的全部产物（含未合并的 worktree 补丁） |
| 旧表：`agent_private_memory`、`agent_snapshots`、`topics`、`topic_archives`、`agent_registry`、`decision_logs`、`memory_write_failures` | 用户画像、项目偏好、长期记忆条目与审计、经验技能、进化日志、领域档案 |
| Redis 里的会话热数据、各工作目录下的会话临时目录（`.bma/tmp/<会话ID>`） | Workflow / Flow 的定义与数据、DAG 定义（`schedules/*.yaml`）、插件与配置 |

**旧会话里的决定不导出、不迁移**。理由：会话级指令多数只对当时那个任务成立，直接升成"项目约定"会被注入到该仓库今后的每一张工单里——与 10-19 块记忆事故同类，所以不值得搬。今后项目约定的来源是：你在大群或私聊里说的（自动进项目决策账本）、仓库的 `AGENTS.md`、项目偏好。

**工具**：新增一次性命令 `backend/cmd/session-cleanup/`，直接删除上表"清除"一栏的内容，删完打印各表行数（先例：`cmd/skill-cleanup`）。运行前备份一次数据库——这是唯一的安全网。

**`.bma` 整个不进 git**（用户已定）：

- 现状：`.gitignore` 里是 `/.bma`（只管仓库根）；被 git 跟踪的只有 `backend/internal/tui/.bma/` 下 3 个文件。
- 改法：规则改成 `.bma/`（任意层级生效），那 3 个文件随 TUI 剔除一起 `git rm --cached`。
- 影响：工单进度文件、产物、共享 KV、worktree 副本、项目级 `.bma/skills/` 都只在本地。

---

## 3. 设计决策

| # | 决策点 | 结论 | 说明 |
|---|---|---|---|
| D1 | 总管是否常驻 | **是，薄且被代码约束** | 只读 + 工单类 + 传话类工具；上下文常驻但不空转，有事才跑一轮 |
| D2 | 小任务 | **群里也走总管；私聊直派** | 1 张工单 = 1 个 Bot 端到端 = 0 次下拆；私聊里你已指定人，Bot 自己开工单，结果不刷群顶层流（方式已选定） |
| D3 | Bot 对话与 Bot 任务 | **分开** | 对话上下文长寿命、只读；任务上下文每单新开 |
| D4 | 工单落在哪 | **新建一等 `tickets` 表** | `team.LogicalTaskContract` 退为每次尝试的执行合同 |
| D5 | 档位 fast / daily / cluster | **删除** | 并发上限、是否可开子单、是否追加验收 Bot、用哪种压缩引擎，改由总管按单决定 + 全局配置 |
| D6 | 老版本模式 | **不保留**（用户已定） | 旧路径最后删除；回滚靠版本目录 |
| D7 | 内置 Bot | **现有 8 个角色**（名字用现成的中文名） | 不预置杂事 Bot；需要时用自定义 Bot 做一个。合成后的角色类型一律 **domain**（见 D26）——8 个岗位的工具面都来自 `roles.yaml` 白名单，Bot 不扩权 |
| D8 | 群的形态 | **多个项目群**（用户 2026-12-02 改定，取代 v0.6 的「一个整体大群」） | 群 = 项目边界；同一目录允许多群；子 Agent 折叠在父工单线程下，不另开群 |
| D9 | 入口范围 | **每个群一条入口**（2026-12-02 改定，取代「全局一条」） | 进哪个群就已确定项目范围；顶层消息不再先判定仓库归属，只在群目录内收窄 |
| D10 | TUI | **剔除**（用户已定） | 单独提交先做 |
| D11 | 多个仓库的活分给同一个 Worker | 默认一前一后；可调"分身"并行 | 记忆处理相同 |
| D12 | 项目范围 | **= git 仓库**（用户已定） | 项目键改 git 根；存量键迁移 |
| D13 | 提问 | 少问 + 问对人 | §2.8 |
| D14 | 聊天与干活 | **聊天上下文只读，落盘走工单** | 总管、Bot 对话上下文同一规则；代码约束 |
| D15 | 执行面与问答面 | **群的两个面** | 稳定 Bot 名寻址；线程既是执行现场也是讨论现场 |
| D26 | **角色类型体系**（2026-12-02 定稿） | **Router = Meta / Bot = Domain / 叶子 = Fixed** | 不是风格选择，是 `role.Registry.CanCall` 的硬前置：规则 3 写明「目标为 domain 时调用方必须是 meta」，Domain→Domain 一律拒绝（内核防同级乱派）。所以「Bot 是 domain」和「总管是 meta」绑定——写错一个，整条派工链在权限门静默失败，报错文案还是 `cannot be called by`（看着像工具面问题）。<br>• **Router（`bot_router`）**：yaml `type: meta`，12 个工单工具，零执行工具。Meta 类型同时让 `IsMetaRole` 的 ~20 处「会话顶层」判定正确（不注册 activity 心跳、不可直连、agentID==sessionID）。<br>• **Bot（`bot:<id>`）**：合成 `Type = domain`（不是 dynamic）。Bot 是「承接一整块活的 Worker」，domain 才是这个语义；dynamic 是「不可再派发」的叶子语义。<br>• **叶子助手（scout / light）**：`type: fixed`、`CanBeCalled = true`、**`Parents` 必须为空**。Parents 里写的是**字面量角色 ID**（`meta`/`domain`），不是类型——Bot 的 ID 形如 `bot:bot_code_assistant`，永远匹配不上，非空会让**任何** Bot 都派不动叶子，且静默无报错。<br>• **Bot 不派兵**：8 个内置岗位的工具面全部没有 `call_sub_agent`，由测试锁住。工单是唯一执行单元；Bot 内派兵会让工单状态机/预算/验收看不到中间层。拆活是 Router 的职责（`split_ticket` + 多张工单）。<br>• **小角色不是 Bot 的下属**：scout/light 自己也是 Bot（8 个内置名册成员），由 Router 按任务描述选中、直接开工单。Bot 之间平级，靠工单解耦 |
| D27 | **Bot 的定义**（2026-12-02 定稿，已落地 `3b7d577`） | **Bot = domain 类型 + 一份给定的职责**，不再映射 `roles.yaml` 的固定角色（取代 D7 的「一一对应」与 D18 的「岗位」双轨） | 职责、工具面、模型都是 Bot 这一行上的数据，预置的 8 个与用户新建的是同一种行；参考 Grok Bot（建 Bot 不选类型，只给职责）。详见 §2.6.1 |
| D25 | 入口 | **没有「大群」这个统一入口**（2026-12-02 用户第三次改定，取代 D1 的「唯一总体大群」） | 平时直接对总管（Router）下指令；总管按内容判定该进哪个群（已绑定工作区的群），把工单落在那个群里。群退化为**工作区边界 + 工单归属 + 成员范围**，不再是「必须先进入的页面/会话」。判定顺序（代码实现，不靠模型自由发挥）：① 工单明确给了 `group_id` 就用它；② 否则按工作目录找已绑定该目录的群（`bot_groups.work_dir`）；③ 都没有 → 问用户一次（选已有目录）或建议建群。不猜、不自动建群、不自动 `mkdir` |
| D16 | 存量会话 | **直接清除，不留**（用户已定） | 保留工作目录、画像、记忆、技能；旧会话里的决定不导出不迁移 |
| D17 | `.bma` | **整个不进 git**（用户已定） | `.gitignore` 改为任意层级 |
| D18 | 自定义 Bot | **一等功能，可带自定义岗位**（用户已定） | 岗位随 Bot 记录存库、启动时重注册；杂事 Bot 属于自定义 Bot |
| D19 | 群与派工 | **群是派工边界**（用户已定） | Router 只能在群成员里挑 Worker；挑不到就回说「该拉人」；跨界派工由代码拒绝（`assign_ticket` 先过 `IsGroupMember`） |
| D20 | 同一目录多个群 | **允许**（用户已定） | `work_dir` 不做唯一约束；建群只**提示**已有群，「有则复用」是建议不是强制 |
| D21 | 群的工作目录 | **必须已存在，不自动新建**（用户已定） | 目录由人来定；Router 零执行工具、不碰文件系统；群没有可用目录时禁止派工 |
| D22 | 踢 Bot | **只标记，不清算**（用户已定） | 置 `left_at`、不删行；它已认领的工单照跑完、结果照样回群；重新拉回复用原成员行 |
| D23 | 群与会话 | **一群一条长寿命的顶层会话；群比会话长命**（实施取值，用户未明确表态） | 会话只是群的聊天载体，可重建；工单与成员不随会话丢失，群的工单按 `group_id` 查而不按 `session_id` |
| D24 | 工单的工作目录 | **取群的目录，可在群目录内收窄**（实施取值，用户未明确表态） | Router 不 invent 路径；越出群目录 = 跨界，拒绝 |

与文档 22 §11 的关系：一致的是"删强制中继、留最终责任""小任务不拆""上下文共享靠清单与原文引用"；**调整**的是 §11.1 倾向"可以没有持续运行的 Leader"，本方案保留一个常驻薄总管，须用 §9 基线证明。

---

## 4. Super-agent 概念 → BMA 落点映射

| Super-agent 概念 | BMA 现状 | 目标落点 | 阶段 |
|---|---|---|---|
| 群（v0.6 无此概念，2026-12-02 新增） | 无 | `bot_groups` / `bot_group_members` + `server/groups.go`；派工边界 `TicketToolDeps.IsGroupMember` | P1 / P2（后端已落地；界面未建） |
| Router | 无（meta / domain 自己干活） | 新角色 `bot_router`（`config/roles.yaml`，**`type: meta`**；提示词 `pkg/prompts.BotRouter`）+ `internal/superagent/router.go` | P2（角色、工具面、提示词已落地；运行时未建） |
| Worker | `call_sub_agent` 子 Agent（匿名、临时） | Bot 执行的工单尝试；合成角色 **`type: domain`**（`bot:<id>`） | P1/P2 |
| Ticket | `board` 任务 + `subagent/task_ledger.go` + `team.LogicalTaskContract`（均挂一次会话） | `internal/ticket`：一等持久对象、带 owner、唯一状态写入者 | P2 |
| backlog | 无 | `tickets.status ∈ {backlog, ready}` + 并发闸 + 预算闸 + 每 Bot 并发上限 | P2 |
| goal / priority | 决策账本、验收标准锚 | 工单引用原文；工单级预算与截止 | P2 |
| plan | `write_plan` + `submit_plan` / `review_plan` | Worker 内部事务；计划由总管批 | — |
| capability / Mandate | `role_tool_gate`、`trust_mode`、`team.RoleSpec` | 开单时写授权快照进 `tickets.mandate`；Spec 槽承载 | P2 |
| source / Trigger | 仅会话消息；goal / DAG 是旁路 | `triggers` 表 + Source 适配器 | P4 |
| Thread / 直通 | `mailbox` 的 `ThreadID` / `ReplyTo` | 工单线程 = Thread；Gate 直通；被 @ 即入线程 | P2（线程）/ P4（事件源） |
| 模型提议、程序裁决 | `ContinuationController`、`ReadyScheduler`、`ClaimService` | `internal/superagent/core.go` | P2 |
| Outbox | `mailbox_messages` 双写 + 幂等键 | `outbox` 表 + 重放循环 | P2（建）/ P4（全面接管） |
| attention | `PendingClarify`、审批卡散落在会话内 | `attention_items` + 顶层流过滤 | P2（问答卡）/ P5（收件箱） |
| "要不要问" | `need_clarify` 决策点（影子） | 晋级强制 + 三类情形硬规则 + 四级台阶 | P3 |
| 记忆 | 长期记忆按 user / project；决策账本按会话；项目键 = 目录 | §2.7：加 Bot 层、台账层；账本按项目；项目键 = git 根 | P3 |
| session（隔离执行） | `agent_messages` + `agent_tree_nodes` | 沿用；默认每单新开 | — |
| Watchdog | `stall_evidence`、心跳 | 独立巡检会话（可选） | P6 |
| 全双工 | `RunCommand` 同步 | 长命令异步 `start/stop`（可选） | P6 |

---

## 5. 数据模型草案

**硬约定**：新表 / 新列一律带 `owner`；事件类表 append-only；状态迁移走行内乐观更新；迁移 SQL 与 `store.Ensure*Schema` 双轨。

> **落地情况（2026-12-02）**：5.1 `bots`、5.3 `tickets`、5.4 `ticket_events`（另有草案未列的 `ticket_attempts`）与新增的 **5.1b 群表** 已建；5.2、5.5–5.9 **未建**。草案与已落地表的逐列对照见附录 D.2。

### 5.1 `bots`

```sql
CREATE TABLE bots (
  id             TEXT PRIMARY KEY,
  owner          TEXT NOT NULL,
  name           TEXT NOT NULL,
  avatar         TEXT NOT NULL DEFAULT '',
  persona        TEXT NOT NULL DEFAULT '',
  role_id        TEXT NOT NULL DEFAULT '',  -- 岗位：现有角色 ID；空=用下面的自定义岗位
  custom_post    JSONB NOT NULL DEFAULT '{}', -- 自定义岗位：{title, prompt, tools[]}
  model          TEXT NOT NULL DEFAULT '',    -- 空=跟随角色绑定
  tools          JSONB NOT NULL DEFAULT '[]', -- 在岗位静态工具面内收窄
  skills         JSONB NOT NULL DEFAULT '[]',
  routines       JSONB NOT NULL DEFAULT '[]', -- P6：例行任务
  max_parallel   INT NOT NULL DEFAULT 1,       -- 1=一前一后，>1=允许分身
  can_open_subticket BOOLEAN NOT NULL DEFAULT FALSE,
  ask_budget     INT NOT NULL DEFAULT 3,       -- 每张工单最多问人几次
  builtin        BOOLEAN NOT NULL DEFAULT FALSE,
  version        INT NOT NULL DEFAULT 1,
  archived       BOOLEAN NOT NULL DEFAULT FALSE,
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

### 5.1b `bot_groups` / `bot_group_members`（2026-12-02 新增；已落地，migration 025）

```sql
-- 示意；权威 DDL 见 migrations/025_bot_groups.sql 与 store.EnsureBotGroupSchema
CREATE TABLE bot_groups (
  id            TEXT PRIMARY KEY,
  owner         TEXT NOT NULL,
  name          TEXT NOT NULL,
  work_dir      TEXT NOT NULL,            -- 必须是已存在的目录；不唯一（同一目录允许多群）
  project_key   TEXT NOT NULL,            -- ProjectKeyFor(work_dir)
  description   TEXT NOT NULL DEFAULT '',
  router_bot_id TEXT NOT NULL DEFAULT '', -- 空 = 内置总管 bot_router
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  archived      BOOLEAN NOT NULL DEFAULT FALSE  -- 归档 = 软删除
);

CREATE TABLE bot_group_members (
  group_id    TEXT NOT NULL,
  bot_id      TEXT NOT NULL,
  owner       TEXT NOT NULL,
  member_role TEXT NOT NULL DEFAULT 'member',
  joined_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
  left_at     TIMESTAMPTZ,                -- 踢出只打标记，不删行
  PRIMARY KEY (group_id, bot_id)
);
```

`tickets` 增 `group_id TEXT NOT NULL DEFAULT ''`（空 = 未挂群：私聊派的活与老路径）。工单按 `group_id` 归群，不按 `session_id`——会话可重建而群不丢（D23）。


### 5.2 `session_history` 增列

`owner TEXT`、`kind TEXT NOT NULL DEFAULT 'superagent_home'`（`superagent_home` / `bot_chat`）、`bot_id TEXT`。存量行在 Phase 7 清除，不需要回填兼容值。

**未建**（2026-12-02 核对）：现表没有 `owner` / `kind` / `bot_id`。

### 5.3 `tickets`

```sql
CREATE TABLE tickets (
  id               TEXT PRIMARY KEY,
  owner            TEXT NOT NULL,
  parent_ticket_id TEXT NOT NULL DEFAULT '',
  home_session_id  TEXT NOT NULL,            -- 群的顶层会话（v0.7：每群一条）
  group_id         TEXT NOT NULL DEFAULT '',  -- 所属群（v0.7 新增；空 = 私聊派的活或老路径）
  thread_id        TEXT NOT NULL,
  origin           TEXT NOT NULL,           -- group|private_chat|goal|dag|bot_routine|subticket
  source_ref       TEXT NOT NULL DEFAULT '', -- 原始消息/事件引用
  title            TEXT NOT NULL,
  goal             TEXT NOT NULL,            -- 引用用户原文
  acceptance       JSONB NOT NULL DEFAULT '[]',
  status           TEXT NOT NULL,             -- 见状态机
  waiting_on       TEXT NOT NULL DEFAULT '',  -- human|bot|dependency|budget|router
  assignee_bot_id  TEXT NOT NULL DEFAULT '',
  workdir          TEXT NOT NULL,             -- 活动范围与写边界
  project_key      TEXT NOT NULL,             -- ProjectKeyFor(workdir) = git 根
  risk             TEXT NOT NULL DEFAULT 'low',
  priority         INT NOT NULL DEFAULT 0,
  budget_tokens    BIGINT NOT NULL DEFAULT 0,
  deadline_at      TIMESTAMPTZ,
  mandate          JSONB NOT NULL DEFAULT '{}',
  contract_id      TEXT NOT NULL DEFAULT '',  -- → team.LogicalTaskContract
  attempt_no       INT NOT NULL DEFAULT 0,
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  archived         BOOLEAN NOT NULL DEFAULT FALSE
);
```

> **落地情况（2026-12-02，migration 024 + 025）**：已建列 `id / owner / session_id / group_id / title / goal / acceptance（TEXT）/ status / bot_id / work_dir / project_key / parent_id / depth / attempt_no / ask_count / spent_tokens / last_error / 时间戳 / archived`。**migration 026 已补齐**：`thread_id`、`origin`、`source_ref`、`waiting_on`、`risk`、`priority`、`budget_tokens`、`deadline_at`、`mandate`、`contract_id`（老库靠 `ALTER TABLE … ADD COLUMN IF NOT EXISTS` 升级；三类列的可写性见详设 §3.2）。状态集合 12 个与下图一致；迁移边以 `internal/ticket/machine.go` 的表为准。

**状态机**（唯一写入者 = Core）：

```text
backlog ─(预算/并发许可)→ ready ─(assign)→ assigned ─(Worker 起)→ running
running ─┬→ discussing          你说"先讨论"：停写只讨论
         ├→ waiting_human      问答卡 / 审批 / 缺信息（waiting_on=human）
         ├→ awaiting_router     Worker 触限，等总管定续跑或放弃
         ├→ pending_acceptance  Worker 交付 + 机器验收报告
         ├→ failed              不可重试失败 / 熔断
         └→ blocked             依赖未就绪
discussing ─(你说继续)→ running
waiting_human ─(你答复)→ running
awaiting_router ─(总管：续跑)→ running（同 Bot / 同尝试，新运行代次）
awaiting_router ─(总管：放弃)→ failed 或交回你
pending_acceptance ─┬(accept)→ done
                    └(return)→ ready   新 attempt_no；旧尝试只标不删
非终态 ─(cancel)→ cancelled
```

"ready 但目标 Bot 忙" = 排队，由同 Bot 的在跑工单推出，不另存。

### 5.4 `ticket_events`（append-only）

`(ticket_id, seq)` 唯一、`seq` 永不清零；字段：`owner, kind, from_status, to_status, actor_type(llm|core|human|bot), actor_id, detail_json, created_at`。

### 5.5 `attention_items`（P2 建，P5 扩展）

`id, owner, ticket_id, thread_id, bot_id, asker(router|bot), kind(clarify|approval|acceptance|budget|failure|watchdog), irreversible BOOLEAN, options JSONB, recommended_default, reason, evidence_ref, fingerprint, status(open|answered|timeout_defaulted|dismissed|resolved), answer, answered_at, first_seen_at, last_seen_at, count`。问答卡与收件箱共用这张表；`fingerprint` 去重。

### 5.6 `outbox`

`id, owner, kind(start_worker|deliver_message|notify_human|open_ticket), payload JSONB, status(pending|done|failed), attempts, last_error, created_at, done_at`。幂等键进 payload；启动时重放 pending。

### 5.7 `triggers` / `thread_subscriptions`（P4；线程订阅 P2 先建内存版）

- `triggers`：`id, owner, source, source_event_id, thread_id, payload, gate_decision(fast_path|slow_path|ignored|shadow), ticket_id, created_at`，`UNIQUE(owner, source, source_event_id)`。
- `thread_subscriptions`：`thread_id, bot_id, ticket_id, created_at`。

### 5.8 决策账本改按项目记

`session_decisions` 是 append-only、按会话查询。新增列：`project_key TEXT`（空 = 全局）、`ticket_id TEXT`。注入规则：**全局条目 ∪ 当前工单项目的条目**。同轴替换同样按 `(owner, project_key, axis)` 作用域。`ask_user` 提问前先按 `(project_key, axis)` 查现行决策。

### 5.9 消息表增列

`agent_messages` / `mailbox_messages` 增 `thread_id`（= 工单号）与 `owner`（新列带 owner）；界面按线程过滤，SSE 按 `thread_id` 分层。

### 5.10 复用不新建

派发尝试账复用 `team.AttemptStore`；事件底账复用 `session_events` / `agent_events`；项目长期记忆复用 `long_term_memory_items`（键迁移到 git 根）；项目偏好复用 `ProjectStore`。

---

## 6. API 草案

全部经 `AuthMiddleware`；命名沿用现有风格。

| 阶段 | 方法与路径 | 说明 | 状态（2026-12-02） |
|---|---|---|---|
| P1 | `GET /api/bots`、`POST /api/bots`、`GET/PUT/DELETE /api/bots/:id` | 花名册与增删改（含派生状态、在跑工单数、并发上限）；`GET /api/bots/catalog` 给编辑器列出可选岗位与内建工具目录 | 已建（更新用 `PUT`；另有 `POST /api/bots/reload`） |
| P1 | `GET /api/bots/:id/conversation`、`POST /api/bots/:id/message` | 私聊（懒建会话；澄清、排队、SSE 复用；P2 起返回工单卡） | 未建 |
| P1 / P2 | `GET/POST /api/groups`、`GET/PUT/DELETE /api/groups/:id`、`GET/POST /api/groups/:id/members`、`DELETE /api/groups/:id/members/:bot_id`、`POST /api/groups/:id/router` | 群的增删改查、成员拉 / 踢、换总管；建群校验目录存在（不新建）并返回同目录已有群的提示（只提示不拦截） | 已建（2026-12-02 新增；v0.6 草案无） |
| P2 | `GET /api/tickets?status=&bot=&project=&group=`、`GET /api/tickets/:id` | 列表 / 详情（含事件流、结算摘要、历史工单）；`group` 过滤是 v0.7 新增 | 未建 |
| P2 | `GET /api/threads/:ticket_id/messages?after_seq=` | 工单线程消息流（合并成员消息、邮箱留痕、状态行） | 未建 |
| P2 | `POST /api/threads/:ticket_id/message` | 你在线程里发言 / @Bot | 未建 |
| P2 | `POST /api/tickets/:id/discuss` / `resume` | 线程「讨论中」开关 | 未建 |
| P2 / P3 | `GET /api/questions?status=open`、`POST /api/questions/:id/answer` / `dismiss` | 问答卡：查看、回答、忽略 | 未建 |
| P5 | `POST /api/tickets/:id/accept` / `return` / `cancel`；`GET /api/inbox` | 人工验收；收件箱 | 未建 |
| P4 | `GET /api/superagent/triggers?decision=` | 总管负载观测 | 未建 |

**SSE**：复用 `/sessions/:id/stream`（群会话或总管会话），事件带 `thread_id`，新增 kind —— `ticket_opened`、`ticket_assigned`、`ticket_status`、`router_text`、`question_asked`、`question_answered`、`thread_message`、`peer_ask`、`peer_reply`、`bot_activity`。**每个新 kind 必须在 `turns.ts` 显式分类并在 `eventStyles.ts` 补 `kindLabel`**，否则会跌进思考链（已记录的陷阱）。

---

## 7. 配置、角色与提示词

### 7.1 配置草案（`config/config.yaml` `agent:` 段）

```yaml
agent:
  superagent:
    router_role: bot_router
    router_model: ""                # 空=角色绑定；建议配轻快模型
    fast_path_enabled: true          # P4
    reserve_human_slot: 1           # P4：给"人发起的工作"保留的并发名额
    worker_fresh_context: true       # 每单新开 Worker 上下文
    bot_context_engine: daily       # 对话上下文的压缩引擎：fast|daily|cluster
    worker_context_engine: daily    # Worker 的压缩引擎；超长工单可单独指定 cluster
    max_open_tickets: 20
    subticket_max_depth: 2
    agent_wake_chain_max: 3
    handoff_max_runes: 200           # 总管转交备注上限，只许引用原文
    ask_timeout_reversible_sec: 600  # 可逆问题超时按推荐默认继续
    ask_timeout_irreversible_sec: 0  # 不可逆问题一直等（0=不限）
    need_clarify_mode: shadow        # shadow|enforce：现有决策点，影子对拍后再晋级
    auto_acceptance_bot: never       # never|daily|cluster：何时自动追加验收 Bot
    project_key_mode: git_root       # git_root|workdir
  default_project: ""                 # 私聊派活且没说目录时的默认仓库；群自带目录，群内不用
bots:
  default_chore_bot: ""            # 一句话的小活默认派给谁：自定义好杂事 Bot 后填它的 ID；留空=总管按 Bot 描述自己挑
```

删除：`default_gear`、`domain_reuse_roster_inject`、`escalate_gear` 相关项、`logging` 里的 TUI 说明。

### 7.2 角色

**新增两个角色**（总管已落地，对话底座未建）：

- `bot_router`（总管；v0.6 草案名 `superagent_router`）：`tools: [create_ticket, split_ticket, update_ticket, assign_ticket, reroll_ticket, ask_user, answer_ticket, forward_ticket, list_tickets, get_ticket, list_bots, send_message]`——12 个，全部是工单与消息类，没有一个能执行。草案里的 `message_bot` / `ask_bot` 由既有 `send_message` 承担；`close_ticket`、`review_plan`、`schedule_followup` **尚未挂**。`model_ref` 配轻快模型、`temperature: 0`、`thinking: low`、`can_be_called: false`。
- `bot_chatter`（Bot 对话上下文的公共底座；**未建**）：只读工具 + `open_ticket`（限自己）+ `ask_bot` + `send_message`；再叠该 Bot 岗位的只读工具。

**自定义岗位**：随 Bot 记录存库（职责说明 + 从内建工具目录勾选的工具），启动时经现有的动态角色注册入口重新注册；岗位 ID = `post:<bot_id>`。**落地一半**：`BotSpec.CustomPost` 已存库、`BotSpec.RoleFor` 已写，但启动时重新注册**没有接线**（`RoleFor` 没有调用方）。

**显式不含**（总管与对话上下文）：`WriteFile`、`EditFile`、`RestoreFile`、`RunCommand`、`call_sub_agent(s)`、`merge_worktree`。`role_tool_gate_enabled: true` 下白名单外调用直接被拒；再加一道静态断言测试：总管与对话底座的工具面 ∩ 执行类工具 = ∅。

**注意**：`role_tool_gate_enabled` 在代码里的默认值是 `false`，现在靠 `config/config.yaml` 显式设为 `true`。总管的硬门不应依赖一个配置开关——后续执行计划批次 A3 处理。另外，「总管工具面无执行工具」的静态断言目前只检查代码里的 `RouterTools`，而运行时角色来自 `roles.yaml`，两边还没有对拍（批次 A2）。

**派生**：Worker 的 `BotSpec` → `types.RoleDefinition`（ID = `bot:<id>`，工具面 = 岗位静态工具 ∩ `bots.tools`），注册进角色注册表。动态合成角色有先例（`escalate_gear` 的合成 domain 角色）。

**内置 Bot**：定义在代码里（`internal/bot/builtin.go`，ID = `bot_<岗位>`），启动播种只补缺不覆盖、落库 `builtin=true`；共 8 条 = 现有 8 个固定角色，名字用角色现成的中文名。你在库里改人设 / 头像 / 描述，内置行不可删除（删除只归档）。与 v0.6 草案的 `config/bots.yaml` 不同：内置 Bot 是产品事实而不是用户配置，进 yaml 就会被当成可编辑项。只读 / 轻量岗位默认 `max_parallel` 更高这一条**未做**（现在全部是 1）。

### 7.3 提示词

- 总管提示词**已落地**：`pkg/prompts/fixed_roles.go` 的 `BotRouter`（`Version = 20261202-1`），四条硬纪律——**不干活**、**一张工单一个人**、**拆不动就问**、**不猜验收标准**。`bot_worker` 与 Bot 对话的提示词未写。要点：

- **总管**：先判定仓库归属；一句话能交给一个 Bot 的不拆；转交只带目标 + **用户原文引用**，不写实现计划、不替用户补验收标准；该问的才问（§2.8 三类）；答不了的问题经 `ask_bot` 问 Bot 并原文转述；替 Worker 批计划时比对现行路线。
- **Worker**：进度发线程；被 @ 到就答，当轮必须回复；想提问先走四级台阶；可逆的按默认做并标注假设；计划提交给总管；处于"讨论中"时不写不执行。
- **Bot 对话**：私聊里分清"问 / 聊 / 派"；要动手就开单，不自己改文件。
- 现有纪律片段迁入：数据围栏、讨论模式、等待期纪律、未验证项强制、轻任务免计划。

语义改动 → **`pkg/prompts.Version` 必须 bump** 并写进 `doc/变更.md`。

---

## 8. 分阶段计划

> 工期是粗估（单人、熟悉仓库），仅用于排序；每阶段的"验收"是必须执行的测试要求，不是已有结果。

### Phase 0 — 基线与详设（不改行为，约 1 周）

> **进度（2026-12-02）**：0.1 已完成——8 个任务冻结（`doc/eval/superagent-baseline.md`）。0.2 **改用历史真实数据**（`doc/eval/baseline-real-data.md`：19 个会话、146.7M 输入 token、单次峰值 20.5 万、`peer_ask` 仅 4 次）；冻结的 8 个任务**一次没跑**，对照表仍是空的，必须在 Phase 7 之前补跑。0.3：S1、S3、S6 已完成（附录 C）；S2 只做了静态核对和四个字段的扩展，全生命周期未实跑；S4、S5、S7 未做。0.4 详设初稿（v0.1，`3f04c47`）已完成；2026-12-02 并入群模型并对齐代码升到 v0.7（`ff28ef4`），但 Router 循环、Outbox、线程、记忆装配、提问机制几节仍是设计意图（标注「未建」）。0.5 依赖规则已完成。

| 工作项 | 内容 | 产出 |
|---|---|---|
| 0.1 冻结任务集 | 选 6–8 个真实任务：S（5 分钟级小活）/ M（单模块中等）/ L（跨仓库或跨模块、可并行）各 2–3 个；其中至少 2 个是"边讨论边执行"型 | `doc/eval/superagent-baseline.md` + 可重放输入与验收脚本 |
| 0.2 跑基线 | 用现役模式各跑 ≥3 次：墙钟、LLM 轮次、Token（含缓存命中）、人工接管次数、**提问 / 审批次数**、返工次数、首次正确交付时间、Agent 间问答次数。**必须在删除旧路径和清存量会话之前做完** | 同上 |
| 0.3 预研（各 1–2 天，代码不合并）**S1/S3/S6 已完成，见附录 C** | S1 由 Bot 规格合成角色并作为**顶层**角色起会话；S2 工单 ↔ `team.LogicalTask` / `DispatchBoundTask` 映射；S3 `role_tool_gate` 对"只有只读工具的角色"是否零改动成立，自定义岗位（动态角色）的工具硬门与插件可见性是否同样成立；S4 大群会话在压缩 + 索引注入下的稳态 Token；S5 决策账本按项目注入（两个项目路线相反的用例）；S6 项目键改 git 根：linked worktree 归并、存量键迁移的唯一键冲突；S7 Bot 对话上下文用热驻槽机制做挂起 / 唤醒 / 冷启动 | 预研结论写进详设 |
| 0.4 详设 | `doc/设计文档_SuperAgent与Bot模式.md`：概念、状态机、表结构、API、记忆装配与结算清单、提问机制、问答面寻址、提示词全文；并逐条写明 §2.9 甲乙丙三表各项的落点。**S2 已静态确认 `team.AutoTaskSpec` 缺 `WorkDir`/`ProjectKey`/`BotID`/`ParentTicketID` 四个字段，详设要给扩展方案（扩结构体还是并列传参）** | 设计文档 |
| 0.5 护栏 | 新包依赖规则写进 `docs/superpowers/plans/dependency-rules.md`：`internal/bot`、`internal/ticket` 中立（不 import agent）；`internal/superagent` 可依赖 agent / team / bot / ticket / mailbox；server 只经 `agent.Agent` + bootstrap | 规则更新 |

**建议的包划分**：

```text
internal/bot         BotSpec / Roster / Store 接口        ← 中立，对照 internal/team 的做法
internal/ticket       Ticket 聚合 / 状态机 / Store 接口     ← 中立
internal/superagent   router.go · core.go · gate.go · outbox.go · executor.go · threads.go · memory.go · ask.go
```

### 剔除 TUI 与 `.bma` 出库（单独一个提交，1–2 天）

> **进度（2026-12-02）**：已完成（`d711a20`，36 个文件 12,958 行）。

先做，因为它直接缩小后续每个阶段的回归面。已核对的波及范围：

- 删 `backend/internal/tui`（13 个源文件约 7.9k 行 + 23 个测试文件约 5k 行）、`backend/cmd/tui`、`test/tui`。
- 三处构建：`Makefile` 的 build 行、`dist.ps1`、`bma-app.ps1` 里 `bin\tui.exe` 那行。
- `git rm --cached backend/internal/tui/.bma/` 下 3 个文件；`.gitignore` 的 `/.bma` 改成 `.bma/`。
- `config.yaml` `logging` 段的 TUI 注释、`doc/技术逻辑/12-TUI.md`、`doc/项目模块全景.md`、`CLAUDE.md`、`doc/变更.md` 同步。
- 删前 grep：`agent/types.go` 里只为 TUI 服务的 DTO、`server` 里"TUI 本地服务"的注释，确认没有别的调用方。

**验收**：`cd backend && GOTOOLCHAIN=local go build ./... && GOTOOLCHAIN=local go test ./internal/...` 全绿；`cd test && GOTOOLCHAIN=local go test ./...` 全绿；桌面打包正常；`git status` 确认 `.bma` 下无跟踪文件。

### Phase 1 — Bot 地基与私聊（约 1.5–2 周）

> **进度（2026-12-02）**：后端约一半，前端未开始。**已做**：S1 的两处改动（`510fc72`）、`internal/bot`、`migrations/023_bots.sql`、8 个内置 Bot 播种、`BotSpec.RoleFor`（角色合成）、`/api/bots` 的增删改查与 catalog。**未做**：`session_history` 增列、`CreateRequest.BotID` 与私聊会话、热驻槽挂起 / 唤醒、`/bots/:id/conversation|message`、全部前端、验收 1–4。**写了没生效**：`RoleFor` 没有调用方，`bot:*` 运行时角色没进角色注册表（重启后不会重新注册）。

目标：8 个内置 Bot 落库；花名册可见；**可新建 / 编辑 / 删除自定义 Bot（含自定义岗位）**；可私聊（此阶段只读问答；派活要等 Phase 2 的工单）。不触碰派发器。

后端：

- **先做 S1 结论的两处改动**（附录 C.1/C.4）：① `Registry.Register` 放开 `RoleTypeDomain`（仍拒 Meta）；② 把 11 处 `roleID == "domain"` 硬编码改为按 `RoleDefinition.Type` 判断。不先做，Bot 换 ID 会静默丢掉 domain 语义。
- 新包 `internal/bot`：`BotSpec`、`Roster`（内存索引 + 文件热重载）、`Store` 接口。
- `migrations/020_bots.sql` + `store.EnsureBotSchema`：`bots` 表、`session_history` 增 `owner / kind / bot_id`。**实际**：迁移是 `023_bots.sql`；`session_history` 增列**未建**。
- `config/bots.yaml` 种子 8 个内置 Bot；自定义岗位随 Bot 记录存库，启动时重注册。**实际**：内置 Bot 定义在代码里（`internal/bot/builtin.go`），不进 yaml；启动时重注册**未接线**。
- `bot.RoleFor(spec)` 合成角色并注册：`bot_chatter` 底座 + 岗位只读工具。
- `agent.CreateRequest` 增 `BotID`；私聊会话取合成角色为顶层角色，人格注入 = soul → Bot persona → 用户画像；一条私聊按 `(owner, bot_id)` 唯一。
- 私聊上下文用热驻槽机制管挂起 / 唤醒（预研 S7）。
- `server/bots.go`：§6 的 P1 路由。

前端：侧栏「Bot」入口；`web/src/views/bots/`：花名册、新建 / 编辑对话框（选现有岗位或写自定义岗位、勾工具）；`AgentChatPanel.vue` 抽成 `BotChatPanel.vue`；`web/src/api/bots.ts`。

验收：

1. 建 Bot → 连续三轮私聊有记忆 → 杀进程重启 → 历史在、可续聊。
2. 私聊里让它改文件 → 它答不了并说明需要开工单（此阶段工单未建）→ 说明"只读"硬门生效。
3. 删除 Bot = 归档；消息底账不物理删。
4. 新建一个带自定义岗位的 Bot（勾上写文件与命令）→ 杀进程重启 → 岗位与工具面仍在。
5. **总管角色的 ID 不叫 `domain` 时，domain 语义不丢**：软停、中止门、中文领域名校验、worktree 互斥全部照常生效（针对附录 C.4 的 11 处硬编码各有一条断言）。
5. `GOTOOLCHAIN=local go test ./internal/agent/ ./internal/domain/role/ ./internal/server/ ./internal/store/` 全绿；`cd web && npx vue-tsc -b` 通过。

### Phase 2 — 总管 + 工单 + 群 + 问答面（约 4–5 周）

> **进度（2026-12-02）**：只有后端地基，**端到端链路未通**。**已做**：`internal/ticket`（12 态状态机、迁移表穷举单测）、三表（`migrations/024_tickets.sql`）、Core（状态 / 深度 / 提问次数校验 + CAS）、Executor（到 `DispatchBoundTask`，Worker 带 `task_id = ticket_id`）、Gate 的判定规则、10 个工单工具（`internal/superagent/tickets_tool.go`）、总管的角色 / 工具白名单 / 提示词、群的后端（两张表、9 个端点、派工时的群边界校验）。**未做**：总管运行时（没有任何代码把它作为顶层角色启动）、【工单索引】【成员名册】尾部注入、`threads.go`、`outbox.go` 与结果回投、`attention_items`、「讨论中」接线、触限续跑、私聊派活、树 ↔ 工单对账、消息表 `thread_id`、`close_ticket`、Core 的 Mandate / 预算 / Bot 并发上限校验、Gate 接线、全部前端。**另**：工单到真 `Dispatcher` 的派发从未实跑（测试用的是假 Dispatcher），读代码已见三处预计会被拦（`bot:*` 角色未注册、调用方类型、目标的 `Parents`），见后续执行计划的批次 B0。验收 9 条里只有第 1、9 条可判通过。

目标：总管成为可直接下指令的入口（不再需要「先进入某个大群」）；它把工单落到对应的群；Bot 在工单线程里执行，能被你和其他 Bot 边干边问；私聊可派活；工单一等公民、跨重启。开发分支上用临时开关与旧首页并存（只为调试，不是产品功能）。

后端：

- `internal/ticket`：聚合 + 状态机（含 `discussing`、`awaiting_router`）+ Store + 表驱动单测。
- `internal/superagent`：
  - `core.go` —— Ticket 状态**唯一写入者**。每次工具调用都是"提议"：校验 Mandate、预算、状态、目标 Bot 并发上限；通过则同事务写 `tickets` + `ticket_events` + `outbox`。
  - `router.go` —— 总管运行时。【工单索引】【Bot 花名册】经尾部 system 块注入（与决策账本块同构：不参与压缩、不被窗口裁剪；确定性装配，禁止整体截尾）。
  - `executor.go` —— `assign_ticket` → `team.AutoTaskSpec` → `subagent.Dispatcher.DispatchBoundTask`。Worker 节点挂在群会话树上，带 `task_id = ticket_id`、`attempt_id`、`run_id`；**不改 dispatcher 内核**。
  - `threads.go` —— 工单线程：消息带 `thread_id`；顶层流过滤；线程内发言直通 Worker；被 @ 的 Bot 入线程作答（在跑则在工单上下文答，空闲则在对话上下文答）。
  - `gate.go` —— 消息落点规则（§2.5）。
  - `outbox.go` —— Outbox 表 + 启动重放。
- 新工具（**实际**在 `internal/superagent/tickets_tool.go`）：`create_ticket`、`assign_ticket`、`update_ticket`、`list_tickets`、`get_ticket`、`send_message`（承担 `message_bot` / `ask_bot`）；另加 `split_ticket`、`reroll_ticket`、`answer_ticket`、`forward_ticket`、`list_bots`。**`close_ticket` 未建。**
- 线程"讨论中"：执行模式轴判为"只回答"时由 Core 置 `discussing`，写与执行工具被硬门挡住；你说继续恢复。
- Worker 触限走"父决策续跑"（技术逻辑 24 的方案）：只暂停该 Worker，向总管投决策请求。
- `attention_items` 表与问答卡的最小接线（沿用 `ask_user` 钩子；本阶段先原样透传，P3 再上台阶与限额）。
- 私聊派活：`open_ticket`（负责人限自己）→ 结果卡回私聊。
- 树 ↔ 工单对账：Core 写工单，树节点是执行视图；启动与定时 reconcile。
- 数据：`migrations/024_tickets.sql`（**实际编号**；已建 `tickets`、`ticket_events`、`ticket_attempts`，群归属见 `025_bot_groups.sql`）。**未建**：`attention_items`、`outbox`、消息表 `thread_id` 列。

前端：

- 新首页 = 总管入口：总管流 + 工单卡（目标、仓库、目录、负责 Bot、在等谁、排队位置）+ 可折叠线程（过程、工具活动、问答、插话；"讨论中"开关）。
- 问答卡在线程与顶层都可答。
- 私聊窗口显示工单卡与摘要。
- `/tickets` 列表 + 详情。
- `turns.ts` / `eventStyles.ts`：新 kind 显式分类；按已记录的做法用 `groupEventsToTurns` 离线回放真实事件核对各档数量。

验收：

1. 总管与对话上下文无执行工具：静态断言测试通过；运行时"越界调用被拒"计数正常为 0。
2. S 档任务：1 张工单、1 个 Worker、0 次子单；M / L 档拆分数不超过基线。
3. 一句话里的两个活 → 两张工单；顶层流只出现四类内容；Worker 过程只在线程里。
4. **边讨论边执行**：Worker 运行中你在同一线程连说三句（一句插话、一句 @ 另一个 Bot 提问、一句"先讨论"）→ 插话下一轮生效、被 @ 的 Bot 在线程内答复且带证据、"先讨论"后它不再写文件；你说继续后恢复执行。
5. 私聊里给一个自定义的杂事 Bot 一件小活 → 自动开工单 → 结果卡回私聊 → 群顶层流不刷。
6. 线程里发言直通 Worker；顶层流 @Bot 派活仍由总管开单。
7. 杀进程重启：工单状态与树节点 reconcile 零差异；running 工单按 B-11 语义处理（不重不漏）。
8. 预算耗尽后无法开新单，已有结果仍可收口。
9. `GOTOOLCHAIN=local go test ./internal/agent/ ./internal/domain/subagent/ ./internal/domain/tool/ ./internal/domain/role/ ./internal/server/ ./internal/bootstrap/ ./internal/store/` 全绿。

### Phase 3 — 记忆 + 提问机制（约 2–3 周）

> **进度（2026-12-02）**：未开始。提前落了一块：`store.ProjectKeyForDir`（群与工单在用）是简化版——向上找 `.git` **目录**、不做路径规范化；linked worktree 归并不了，与既有 `NormalizeProjectKey` 口径不一致。本阶段按附录 C.3 重做。

- 项目键改 git 根：`ProjectKeyFor`（复用 `worktree.go` 的 `gitOut`）+ 缓存 + linked worktree 归并；启动幂等迁移存量键；项目级文件改在仓库根找。
- 决策账本增 `project_key / ticket_id` 并按项目注入（§5.8）。
- `memory.go`：开工装配（§2.7）与收尾结算；把工单的 `project_key` 作为记忆作用域上下文传下去（现状取的是会话当前目录）。
- `ask.go` 提问机制（§2.8）：
  - 四级台阶由代码强制：提问工具先查账本（同轴有现行决策 → 返回决策不问）；可逆且账本无冲突 → 记录假设继续；问同伴经 `ask_bot`；
  - 三类情形硬规则：不可逆 / 越界走现有破坏性审批门；路线分歧、关键信息缺失才允许问人；
  - `need_clarify` 决策点影子对拍后晋级强制；
  - 问题格式校验（选择题 + 推荐默认 + 理由 + 证据）、每单限额、超时策略、指纹去重、总管合并；
  - Worker 计划由总管 `review_plan` 审批；高风险转审批卡；
  - 回答 → 项目决策账本（带轴）；总管只收决策通知。

验收：

1. **记忆隔离**：两个仓库各有一组相反的决策与项目记忆；同一 Bot 先后（或分身同时）在两个仓库干活，每个上下文只看到本项目的决策与记忆；回到仓库 X 开新单时，能看到自己上次在 X 的工单一行史与 X 的现行决策。
2. 同一仓库两个子目录：共享项目记忆与决策。
3. 存量键迁移幂等：跑两次结果相同；非 git 目录不受影响。
4. **提问**：账本里已有的决策不会被再问；可逆问题超时按默认执行并标注；不可逆问题不超时放行；每单超限后总管介入；多单同类问题合并成一张卡；Worker 的问题带证据直达且答案直达。
5. 每张工单"问人的次数"可查。

### Phase 4 — 事件驱动：Trigger / 直通 / Outbox（约 2 周）

> **进度（2026-12-02）**：未开始。

- `triggers` 登记（去重键保证重启不重放）。
- Source 适配器：总管入口消息、私聊消息、`internal/goal` 提醒、`internal/dag` 定时任务（顺手修"只跑首波"）、Bot 例行任务（P6 接入）。
- Gate 全量规则（鉴权、去重、Fast Path、Slow Path）。
- `thread_subscriptions` 落表：开单自动订阅；后续同线程事件直通负责 Bot。
- Outbox 全面接管"起 Worker / 投递消息 / 通知人"三类外部动作。
- **人的优先级**：Worker 并发池拆成 `machine_slots = max_concurrent_sub_agents − reserve_human_slot` + 给人保留的名额；"读到了" = 消息进入 Bot 的模型历史；工单收口时未读的人类消息退回 Gate 重新评估。
- 外部 Trigger 文本一律 `tool.WrapUntrusted` 围栏。

验收：重启后 Trigger 不重放；同线程后续消息总管调用次数 = 0；总管决策次数 / 任务较 P2 下降；Worker 全忙时人的消息仍能起单；崩溃注入不产生重复 attempt。

### Phase 5 — 注意力漏斗 + 验收闭环 + 工作台（约 2 周）

> **进度（2026-12-02）**：未开始。已有的一块：执行器收尾必经 `pending_acceptance`（`Executor.FinishAttempt`），但验收 Bot、accept / return 接口与收件箱都没建。

- `attention_items` 扩展：验收 needs_review、预算耗尽、失败、watchdog 卡死。
- 收件箱 + `/inbox`：按工单分组、去重折叠、批量答复；通知只对**新增项**触发。
- 验收闭环：`pending_acceptance` 为必经状态；验收 Bot 每次全新上下文；证据走现有机器校验闸门 + `team.VerificationPolicy`；你可 accept / return / reject。
- **仅对新模式**，按工单风险把 `contract_verification_mode`、`logical_task_mode` 切 enforce。
- 工作台：工单看板按仓库、按"在等谁"分列；总管决策日志；每单成本；每单问人次数；线程问答条数。

验收：每张工单的"打扰人的次数"可查且 ≤ 基线；验收未过的工单不可能显示为完成；验收上下文不含执行者消息；收件箱零重复项。

### Phase 6 — 例行任务、主动性灰度、可选增强（约 2 周）

> **进度（2026-12-02）**：未开始。

- 例行任务：`bots.routines` → DAG → Trigger。
- 主动性灰度：策略表（版本化）；新规则默认 shadow，逐条放行，接单必须引用触发原文为证据。
- 可选：独立巡检会话（Watchdog）；长命令异步 `start/stop`（全双工）；工单卡用界面部件自渲染。

### Phase 7 — 删除旧路径、清存量、文档收口（约 1–2 周）

> **进度（2026-12-02）**：未开始。门禁所需的冻结任务集基线尚未采集（见 Phase 0 的 0.2）。

**切换门禁**（§9.2）达标后：

1. **清存量会话**：备份一次数据库，然后运行一次性清理命令直接删除（§2.10）。
2. 按 §2.9 丙表逐项删除；随之删除 / 改写只服务旧模式的测试。
3. 总管入口成为唯一首页（不再有「大群」这个必须先进入的页面）。
4. 文档：`doc/技术逻辑/` 新增一章并修订 03 / 04 / 12 / 13 / 21；更新 `doc/项目模块全景.md`、`doc/文档地图.md`、`doc/变更.md`、`doc/TODO.md`、`CLAUDE.md`。

---

## 9. 验收门禁与测试

### 9.1 指标（沿用文档 22 §11.5）

首次正确交付时间、端到端墙钟、排队 / 等待 / 执行 / 集成耗时、LLM 轮次、Token 与成本、测试通过、集成返工、人工接管次数。**新增三条注意力与协作指标**：提问 + 审批次数 / 工单、顶层流新增项数、每张工单线程里的问答条数。

### 9.2 删除旧路径的门禁（Phase 7）

在冻结任务集上，新模式必须同时满足：

1. 首次正确交付率 ≥ 基线；
2. 人工接管次数与提问次数**不高于**基线（目标：下降）；
3. 墙钟不劣于约定阈值（建议：S 档 ≤ 基线 × 1.15，M / L 档不劣于基线）；
4. Token 在约定预算内；
5. "边讨论边执行"用例全部通过，且线程内问答条数 > 基线里同类任务的 Agent 间问答次数；
6. 恢复类故障注入、跨仓库记忆隔离、提问机制用例全部通过。

未达标 → 不删旧路径、不清存量，继续在新模式上修。基线数据已在 Phase 0 采集。

### 9.3 测试层次

| 层 | 内容 | 命令 / 位置 |
|---|---|---|
| 单测 | Ticket 状态机、Gate 规则、Outbox 幂等重放、BotSpec → 角色合成、只读工具面断言、`ProjectKeyFor`、决策账本按项目注入、记忆装配清单、提问台阶 / 三类情形 / 限额 / 去重 / 超时、问答面寻址 | 各新包 `*_test.go` |
| 包回归 | `agent`、`domain/subagent`、`domain/role`、`domain/tool`、`server`、`bootstrap`、`store` | `cd backend && GOTOOLCHAIN=local go test ./internal/...` |
| 集成 | 重启恢复、未读人类消息退回、并发名额保留、崩溃注入、双仓库记忆隔离、存量键迁移、边讨论边执行、存量清理 | `cd test && GOTOOLCHAIN=local go test -tags integration ./...` |
| 前端 | 类型检查 + 构建 + `turns.ts` 离线回放 | `cd web && npx vue-tsc -b && npx vite build` |
| 界面 | headless Chrome + CDP 截图核对 | 见 CLAUDE.md「监控页」的验证姿势 |
| 真实对照 | 冻结任务集上新模式 vs 基线数据 | Phase 0 的基线脚本 |

---

## 10. 不变量与回归面

**重构中不得破坏的既有语义**（每阶段验收都要过一遍）：

- **底账 append-only**：`agent_messages` 尾差量追加、`session_events` 按 `(session_id, seq)` 幂等纯追加。工单归档只置标记。唯一的物理删除是 Phase 7 的存量清理（一次性）与删除 Bot / 工单的级联。
- **owner 列**：所有新表 / 新列同期建。
- **决策账本**：用户指令每轮尾部注入、不压缩、不裁剪、不出现 "(truncated)"；总管与 Worker 两层都要生效。改按项目记之后，**不得把别的项目的决策注入进来**。
- **记忆隔离**：项目查询必须有非空 `project_key`；Worker 的召回一律带工单的项目键。
- **聊天上下文只读**：总管与 Bot 对话上下文调写 / 执行类工具必被拒。
- **上下文清单 U-02**、**验收 B-03**（缺必需证据不能显示为已验证完成）、**续跑 B-11**（用户暂停 / 审批 / 硬预算不自动恢复；恢复不重不漏）。
- **权限 A-01 ~ A-03**：权威身份；Worker 的工具面来自 Bot 岗位的静态工具面，经现有工具硬门计算；父不能授出自己没有的工具。
- **破坏性操作审批门**：不可逆问题"一直等，不超时放行"。
- **数据围栏**：MCP / HTTP / 外部内容 / 邮件正文包 `<untrusted_data>`。
- **桌面外壳**：零改动。
- **工程约定**：`GOTOOLCHAIN=local`；Windows bash 用 Unix 语法；严格启动；提示词语义改动 bump 版本。

---

## 11. 风险清单

| # | 风险 | 触发信号 | 对策 |
|---|---|---|---|
| R1 | 总管退化成 Team Lead（模型想自己干） | "越界调用被拒"计数上升 | 只读工具面硬门 + 提示词 + 指标告警；换更轻、更听话的模型 |
| R2 | 小任务多一跳，变慢变贵 | S 档墙钟 / Token 超阈值 | 总管配轻快模型；线程内后续消息直通；私聊直派不绕总管；阈值不达标不删旧路径 |
| R3 | 总管会话上下文膨胀 | 总管每轮输入 Token 持续上升 | 压缩 + 【工单索引】只放 id / 标题 / 状态 / 仓库；详情靠 `read_ticket`；总管默认不读线程内容 |
| R4 | 群太吵 | 顶层流消息多、你被频繁打扰 | 顶层流四类白名单（代码过滤）；过程只进线程；私聊派的活不刷群 |
| R5 | 工单与树节点双状态不一致 | reconcile 报差异 | Core 是工单唯一写入者；启动 + 定时对账 |
| R6 | 改动 `dispatcher.go` 引入回归 | 既有测试变红 | **不改内核**，只加受控入口适配层；每阶段全量跑包回归 |
| R7 | 传话失真 | 交付与原意偏差、返工 | 转交只引用原文；Worker 的问题不转述；问答面直接 @ 当事人 |
| R8 | 新事件分类回归（前端） | 工单卡不出 / 跌进思考链 | 离线回放核对；补 `kindLabel` |
| R9 | 跨仓库记忆串味 | Worker 引用了别的项目的决策 / 事实 | 账本按项目记并按项目注入；召回强制带项目键；隔离用例进集成测试 |
| R10 | 仓库归属判错 | 决策落到错的仓库 | 不明确就问；账本写入带来源引用，可追溯可撤回 |
| R11 | 存量键迁移冲突 | 两个旧目录并成一个新键时唯一键冲突 | 预研 S6 定合并策略；迁移幂等、可演练 |
| R12 | "少问"变成"乱猜" | 按默认执行的假设被否决的比例高 | 假设上报表；否决进账本；否决率高时收紧"可逆"判定 |
| R13 | Agent 间互相唤醒 | 同一任务多次执行 | 唤醒链上限；@ 是问不是派 |
| R14 | 删旧路径时误删执行内核 | 内核测试变红 | 按 §2.9 三张表逐项删；每删一项跑全量 |
| R15 | **存量清理误删有价值数据** | 清理后工作目录产物或记忆缺失 | 清理命令只删会话从属表与旧表；清理前备份一次数据库 |
| R16 | 问答面又被冷落 | 线程内问答条数接近 0 | 稳定 Bot 名 + 全员可寻址；提示词把"问同伴"放在提问台阶第二级；进基线对比 |

---

## 12. 明确不做

- 不引入 DSH 代码或依赖（DSH 是 TypeScript 宿主，BMA 是 Go）。
- 不重写 ReAct 内核、Dispatcher、压缩、记忆、验收。
- 不保留 TUI 与"Lead 自己干活"的旧模式；不保留存量会话。
- 不做云端 / 多机 BYOM。
- 不做 A2A、不做多人协同。
- 不照搬人类组织形态：不设"部门 / 周会 / 逐级汇报"。

---

## 13. 待确认问题

v0.7 重新打开三项，都由「多个群」引出；前六轮的事项已全部关闭，结论记在 §3。

1. **顶层流 @ 某 Bot 派活，要不要跳过总管直接开工单。** 现行规则仍是「总管开单并指定该 Bot」（§2.5 规则 2）。改成 Fast Path 的好处是零模型调用、零选人误判；代价是绕过总管的拆单与合并提问，一句话里既有 @ 又有不带 @ 的活时要分两条路处理。建议放到 Phase 4 作为 Fast Path 的一条规则，Phase 2 先不做。
2. **要不要「新建目录并建群」的入口。** 群目录必须已存在（D21）。可以给一个由人点名绝对路径的按钮：代码只做 `mkdir`，不 `git init`、不猜路径——目录仍是人定的，不违反 D21。建议给。
3. **私聊派的活，进不进群总管的【工单索引】。** v0.6 是「进总管的索引、不刷顶层流」。多群之后总管不止一个，而私聊的工单没有 `group_id`：要么只进工作台，要么进「目录能罩住它的那些群」的总管索引（只读）。建议只进工作台，简单且不打扰。

---

## 附录 A：核对边界

**已静态核对**（2026-12-01）：

- 现行多 Agent 全链：技术逻辑 21 全文（角色与档位、调用关系、ReAct 顺序、派发门槛、权限两层、记忆载体、计划审批、邮箱、引擎与验收、worktree、热驻与暂停、失败分类、恢复矩阵）。
- 派发生命周期后半程：技术逻辑 04 §4.10–4.36（暂停 / 恢复 / 复活、失败分类、Spec 门、热驻池、活动证据、复用守卫、领域档案、接力熔断、worktree、打捞、任务台账、验收、机器校验闸门、计划确认、聚合、技能、跨 Agent 协作问答、检查点与剪枝、回报信封、展开式召回）。
- 会话服务：技术逻辑 03 §3.4–3.13（状态机、主流程、事件管线、人在回路三通道、停止与删除、档位与思考强度、恢复中间层、会话级能力）。
- 其余已读章节：05 §5.5–5.10、08 §8.7–8.8、10 §10.2、11 全文、13 §13.7–13.12、14 §14.10、15 全文、17 §17.6–17.7、18 第一部分、22 §2、23 §1–3、24 §1–5；`doc/变更.md`"问答面闭环修复""拓扑可见性矩阵定版"两条。
- 代码锚点：`domain/tool/ask_user.go`；`domain/decision/decision.go` 的 `need_clarify`（默认 shadow、`MinConfidence 0.6`）；`domain/subagent/plan_confirm.go`；`domain/subagent/worktree.go` 的 `gitOut`；`domain/memory/context_engine.go` 的 `NewQuarantineEngine`；`agent/decision_axes.go` 的 `execution_mode=answer_only`；`backend/cmd` 下有 `skill-cleanup`（一次性命令先例）。
- `.gitignore` 现为 `/.bma`；被跟踪的 `.bma` 文件仅 `backend/internal/tui/.bma/` 下 3 个。
- `config/roles.yaml` 现有 8 个固定角色的名称与定位；其中无通用岗位。

**只看了章节目录、未逐节读**：01、02、06、07、09、12、16、19、20；22 的 §3–§10、23 的 §3A 之后、24 的 §6 之后。这些在 §2.9 里都标为"原样复用"或仅取结论，风险低；Phase 0 写详设时逐节补读并逐项核对落点。

**推断、需在 Phase 0 预研确认**：

- S1：由 Bot 规格合成角色并作为**顶层**角色起会话是否零改动可行。
- S2：`DispatchBoundTask` 是否足以承载"总管 → 工单 → Worker"的全部生命周期；`team.AutoTaskSpec` 的字段是否够用。
- S3：`role_tool_gate` 对"只有只读工具的角色"是否天然成立硬门。
- S4：总管/群会话在压缩 + 索引注入下的稳态 Token 占用。
- S5：决策账本按项目注入对现有"同轴替换"语义的影响面。
- S6：项目键改 git 根后的 linked worktree 归并、存量键迁移的唯一键冲突。
- S7：Bot 对话上下文复用热驻槽机制做挂起 / 唤醒 / 冷启动是否可行。
- 未通读 `dispatcher.go`、`service_react.go`、`team/logical_task.go`、`memory_lifecycle.go`、`ask_user.go` 全文；上面的锚点来自文档与符号检索，实施前须按函数体核对。
- §2.9 丙表"删除"各项的实际波及面（尤其测试）未逐项核对，Phase 0 详设时逐项列。

---

## 附录 B：参考资料

- DeepSeek Harness 产品部《Super-agent 设计探索：迈向更自主的 Agent 系统》—— <https://superagent.ltd/>；原型 <https://github.com/deepseek-ai/dsh-superagent-prototype>（MIT，研究原型）。
- MemU《DeepSeek Super Agent: How dsh-superagent Works》—— <https://memu.pro/blog/deepseek-super-agent>（对原型文档 000–008 的梳理：上下文四处、工单间严格隔离、无记忆功能。作者在推广自家记忆产品，事实部分可对照原型文档自行复核）。
- 郑天（阿里云）《关于 DeepSeek 的 SuperAgent，以及我们的实践》—— <https://segmentfault.com/a/1190000048393976>（Router / Worker 实践数据；Flock 的 Sessionless / Quest / "@ 是沟通、Quest 才是委派"）。
- `dsh-bot-mode` —— <https://github.com/zenghaili0901/dsh-bot-mode>（Bot 模式定义与路线图）。
- Claude Code 文档《Create custom subagents》—— <https://code.claude.com/docs/en/sub-agents>（子 Agent 持久记忆：跨项目与随仓库两个作用域；每次调用新实例）。
- LangGraph《Memory overview》—— <https://docs.langchain.com/oss/python/concepts/memory>（长期记忆放自定义命名空间）。
- Anthropic《Effective harnesses for long-running agents》—— <https://www.anthropic.com/research/effective-harnesses-for-long-running-agents>（轮班工程师比喻；进度文件 + 功能清单 + git 提交交接）。
- Anthropic《Effective context engineering for AI agents》—— <https://www.anthropic.com/research/effective-context-engineering-for-ai-agents>（压缩、结构化笔记、按需检索）。
- Letta《Shared memory》—— <https://docs.letta.com/concepts/shared-memory>（单 Agent 私有记忆与团队共享记忆仓库分开）。
- AgentConnect《Always-on agent 如何拆分路由、执行与权限》—— <https://www.agentconnect.md/zh/blog/always-on-agents-router-worker/>。
- Claude Code Agent Teams 文档 —— <https://code.claude.com/docs/zh-CN/agent-teams>（Agent Team 模式对照）。
- 本仓库：技术逻辑 21 / 22 / 23 / 24；《项目模块全景》；`docs/superpowers/plans/2026-08-22-two-layer-orchestration.md`（2026-08 的"三层拍平为两层"，本次是把"Lead 自己干活的两层"改为"总管不干活的双层"）。

---

## 附录 C：Phase 0 预研结论

**方法**：在 `internal/domain/role` 包内写临时用例驱动真实代码（预研后已删除，不并入仓库），配合静态核对。

### C.1 S1 —— Bot 规格能否合成为顶层派发角色：**不能直接成立，需改两处**

| 检查 | 结论 | 证据 |
|---|---|---|
| `Registry.Register` 接受哪些类型 | **只接受 `RoleTypeDynamic`**；传 Domain / Meta 直接报错 `only dynamic type can be registered` | `domain/role/registry.go` `Register`；预研实测 |
| Dynamic 角色能否派发 | **不能**。`CanCall` 要求 `caller.Type ∈ {Meta, Domain}`，Dynamic 顶层角色调用叶子返回 `false` | `registry.go` `CanCall` 规则 1；预研实测 `CanCall(bot_router[Dynamic] -> bot_chore) = false`，对照 `CanCall(meta -> bot_chore) = true` |
| 换条路：yaml 固定角色声明 `type: domain` | **可行**。绕开 `Register` 的类型限制，`Get` 能取到、`CanCall` 返回 `true` | 预研实测 `CanCall(bot_router_yaml[Domain] -> bot_chore_yaml[Fixed]) = true` |
| 但 yaml 路径的代价 | 角色写在 `roles.yaml` 里，不能由用户在界面上新建 Bot 时动态生成 | 与「自定义 Bot 是一等功能」（D18）冲突 |

**结论**：S1 给 Phase 1 定了两个必做改动：

1. **`Registry.Register` 放开 `RoleTypeDomain`**（保留拒 Meta）：允许总管角色作为动态 domain 类型注册，从而具备派发权。改动点集中在 `Register` 的类型校验与 `reservedRoleIDs`。
2. **把 `roleID == "domain"` 的 11 处硬编码改成按类型判断**（`RoleDefinition.Type == RoleTypeDomain`）。清单见 C.4。否则总管换个 ID 就丢掉全部 domain 语义（墙钟时钟、中文领域名校验、热驻、软停、中止门等）。

第 2 条是本次预研最重要的发现：**不修它，Bot 改名就会静默降级**，且不会报错。

### C.2 S3 —— 只读角色的工具硬门：**零改动成立**

实测 `role_tool_gate` 对白名单外的 `WriteFile` / `RunCommand` 均返回明确拒绝（`角色 bot_router 的白名单不含工具 WriteFile，执行被硬门拒绝`），白名单内的 `ReadFile` 正常执行。`role_tool_gate_enabled: true` 已是默认值。

→ 「聊天上下文只读」（D14）不需要新机制，**配一个只读工具面的角色即可**。自定义岗位的工具面同样走这条路径，无需额外开发。

### C.3 S6 —— 项目键改 git 根：**方案可行，需加规范化**

实测（临时建仓 + 子目录 + linked worktree）：

| 项 | 实测结果 |
|---|---|
| 现状：同一仓库的两个子目录 | 项目键**不同**（`.../repo/svc/a` ≠ `.../repo/svc/b`）——正是要修的问题 |
| 提案：`git rev-parse --show-toplevel` | 两个子目录都返回 `.../repo`，**项目键相同** ✓ |
| linked worktree | `rev-parse --show-toplevel` 返回副本路径（`.../wt-copy`），**不等于**主仓库；但 `rev-parse --git-common-dir` 返回 `.../repo/.git`，取父目录即主仓库根 ✓ |
| 非 git 目录 | 回退为目录本身，与现状一致，**无需迁移** |

**结论**：`ProjectKeyFor` 的实现要点：

1. 优先 `git rev-parse --git-common-dir`，取其父目录（能同时覆盖主仓库与 linked worktree）；失败再退 `--show-toplevel`；
2. 两者都失败 → 回退目录本身；
3. **必须做平台规范化**：实测 Windows 下 git 返回 `C:/Users/...`（正斜杠），而 `NormalizeProjectKey` 返回 `c:/users/...`（小写）。直接比较会不等（预研实测 `strings.EqualFold` 为 false 的原因正是反斜杠与正斜杠混用）——落库前统一 `filepath.ToSlash` + 小写 + 去尾斜杠；
4. 结果带缓存（进程内 map + 目录 mtime 失效）。

### C.4 `roleID == "domain"` 硬编码清单（Phase 1 必改）

| 文件:位置 | 语义 | 改成 |
|---|---|---|
| `dispatcher.go` 786 | domain 墙钟 reconcile 时钟 | `roleDef.Type == RoleTypeDomain` |
| `dispatcher.go` 3433 | domain 必须给 responsibility | 同上 |
| `dispatcher.go` 3441 | domain 名必须是中文 | 同上 |
| `dispatcher.go` 3557 / 3566 | 热驻只对 domain 生效 | 同上 |
| `dispatcher.go` 3968 / 4535 / 4605 / 4645 / 5014 | domain 特判（worktree 互斥等） | 同上 |
| `dispatcher.go` 6450 | domain 软停语义 | 同上 |
| `gate_abort.go` 39 | domain 中止门 | 同上 |
| `service_react.go` 895 / 3694 | 失败节点按 domain 兜底 / 手动暂停仅 domain | 同上 |
| `query_react.go` 361–363 / 393 | 效率表与支路归类的 meta/domain 判定 | 同上 |
| `continuation.go` 56 / 86 | `DispatchBoundTask`/`DispatchClaimed` 拒 meta/domain | 改成拒 `Type ∈ {Meta, Domain}` 之外是否派发方，语义要重定义（见下） |

**另需注意**：`DispatchBoundTask` 现在硬拒 `roleID == "meta" || roleID == "domain"`，注释写的是「fixed leaf roles only」。这与「总管不干活」正好同向（总管不该是执行者），但实现方式要改成按类型判定，并在 Phase 2 明确：总管角色不进入可派发目标集合。

### C.5 已确认无需改动

- `Dispatcher.roleIDForAgent` 对顶层会话角色走 `sessionRoleFn`（=`ReactService.TopLevelRoleID`），**不硬编码 meta**——这是 A-01 修复留下的正确接缝，Bot 改 ID 后派发方识别正常。
- `agent.NewToolRegistryAdapterForRole(..., roleID, ...)` 把角色 ID 透传给硬门，无 ID 白名单。
- `Registry.CallableFixedRoles` 会把 `CanBeCalled` 的动态角色一并列出，Bot 作为可派发目标无需额外登记。

### C.6 仍未预研（Phase 0 剩余）

| 编号 | 内容 | 为什么没做 |
|---|---|---|
| S2 | 工单 ↔ `team.LogicalTask` / `DispatchBoundTask` 字段是否够用 | 需要跑起 PG 才能验完整生命周期；静态核对已确认 `AutoTaskSpec` 缺 `WorkDir`/`ProjectKey`/`BotID`/`ParentTicketID` 四个字段（要扩） |
| S4 | 总管会话稳态 Token | 需要真实 LLM 与长会话 |
| S5 | 决策账本按项目注入 | `session_decisions` 现有 `session_id/owner/axis/content/status/superseded_by`，**无 `project_key`**；预研需要两条相反路线用例，宜与 S2 一起做 |
| S7 | Bot 对话上下文复用热驻槽 | 热驻槽现绑 `agentID` 且要求 `domain_hot_resident_enabled`；静态看可行但需实跑 |

---

## 附录 D：代码对照与进度核对（2026-12-02）

本附录记录**代码已经是这样**的事实，供读 §4–§8 的草案时对上号。以路径 + 符号名为准。

### D.1 命名对照

| 本文（v0.6 草案） | 代码里的实际名字 | 位置 |
|---|---|---|
| 角色名 `superagent_router` | `bot_router`（`superagent.RouterRoleID`） | `config/roles.yaml`；`backend/internal/superagent/router.go` |
| 提示词 `pkg/prompts/superagent_router.go` | 常量 `prompts.BotRouter` | `backend/pkg/prompts/fixed_roles.go` |
| 工具 `open_ticket` / `read_ticket` | `create_ticket` / `get_ticket` | `backend/internal/superagent/tickets_tool.go` |
| 工具 `message_bot` / `ask_bot` | 未单建；由既有 `send_message` 承担 | `config/roles.yaml` |
| 工具 `close_ticket`、`review_plan`、`schedule_followup` | 未挂进总管白名单 | — |
| （草案没有） | 另加了 `split_ticket`、`reroll_ticket`、`answer_ticket`、`forward_ticket`、`list_bots` | `tickets_tool.go` |
| 工单列 `home_session_id` / `parent_ticket_id` / `assignee_bot_id` / `workdir` | `session_id` / `parent_id` / `bot_id` / `work_dir`（另有草案没有的 `group_id`） | `migrations/024_tickets.sql`、`025_bot_groups.sql` |
| 迁移 `020_bots.sql` / `021_tickets.sql` | `023_bots.sql` / `024_tickets.sql`（群：`025_bot_groups.sql`） | `migrations/` |
| 内置 Bot 种子 `config/bots.yaml` | 写在代码里 `internal/bot/builtin.go`（ID = `bot_<岗位>`） | — |
| 派发尝试账复用 `team.AttemptStore` | 自建 `ticket_attempts`；派发侧的 `AttemptStore` 仍按同一个尝试号 `<ticket>-a<n>` 记账 | `migrations/024_tickets.sql` |
| 包划分里的 `threads.go` / `memory.go` / `ask.go` | 未建 | — |

### D.2 数据表落地对照

| 草案 | 状态 | 说明 |
|---|---|---|
| 5.1 `bots` | 已建 | 草案里的 `routines`（P6）、`can_open_subticket`、`version` 未建；另有草案没有的 `description`、`enabled` |
| 5.1b 群表（v0.7 新增） | 已建 | `bot_groups`、`bot_group_members` |
| 5.2 `session_history` 增列 | 未建 | 现表没有 `owner` / `kind` / `bot_id` |
| 5.3 `tickets` | 已建（缺 10 列） | 见 §5.3 的落地情况 |
| 5.4 `ticket_events` | 已建 | 列名与草案略有出入：`from_status` / `to_status` / `actor_type` / `actor_id` / `detail_json` |
| 5.5 `attention_items` | 未建 | — |
| 5.6 `outbox` | 未建 | — |
| 5.7 `triggers` / `thread_subscriptions` | 未建 | — |
| 5.8 决策账本按项目记 | 未建 | `session_decisions` 仍无 `project_key` |
| 5.9 消息表 `thread_id` / `owner` | 未建 | — |

### D.3 已知的「写了但没生效」（2026-12-02 核对）

前三项都在关键路径上，处理见[后续执行计划](计划_SuperAgent后续执行计划.md)的批次 A、B。它们都是**读代码的推断**，没有实跑证据——实跑是后续执行计划批次 B0 的第一件事。

| 项 | 现象 | 处理 |
|---|---|---|
| `BotSpec.RoleFor` / `RuntimeRoleID` | `Executor.Run` 派发的目标角色是 `bot:<BotID>`，而合成这些角色的 `RoleFor` 没有调用方——注册表里没有 `bot:*` 角色。用真 Dispatcher 派工预计会失败；测试是绿的只因为用的是假 Dispatcher | 批次 A1、B0 |
| `superagent.RouterDefinition()` 与总管工具面断言 | 运行时角色来自 `roles.yaml`；`RouterDefinition()` 生产里无人调用，且 `type` 与 yaml 不一致（代码 `dynamic`、yaml `fixed`）。「总管无执行工具」的断言只检查代码里的 `RouterTools`，yaml 的 `bot_router.tools` 没人对拍 | 批次 A2 |
| 派发时的调用权限 | `DispatchBoundTask` 最终走 `dispatchOne`，后者用 `CanCall(父角色, 目标角色)` 校验。`CanCall` 有四条规则，预计会拦两道：调用方必须是 Meta 或 Domain 类型（总管是 `fixed`）；目标的 `Parents` 非空时调用方必须在其中（`RoleFor` 继承基础角色的 `Parents`，侦察员、速修手声明的是 `[meta, domain]`，里面没有总管） | 批次 A1、B0 |
| `superagent.Gate` | 判定规则与测试齐全，生产代码零调用 | 批次 B5 接线 |
| `store.ProjectKeyForDir` | 简化版，不满足附录 C.3（linked worktree 未归并、未规范化） | 批次 A4 补规范化；Phase 3 重做 |
| `role_tool_gate` 的「默认开启」 | 代码默认值是 `false`（`internal/config/config.go`），靠 `config/config.yaml` 显式设为 `true`；附录 C.2 与 `router.go` 注释里「已是默认值」的说法不准确 | 批次 A3 |
| `migrations/024_tickets.sql` 头注释 | 写着「会话级联删除时纳入 `sessionScopedTables` 清单」，实际清单里没有工单表。工单比会话长命，这样才是对的——注释是错的 | 批次 A5 |
