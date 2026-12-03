# SuperAgent 与 Bot 模式详细设计

> **状态**：v0.8 初稿（2026-12-01 立稿，2026-12-02 并入群模型、取消「大群」统一入口，并对照代码校正）。计划见 [计划_SuperAgent与Bot模式重构](./计划_SuperAgent与Bot模式重构.md)（v0.7；群模型与命名对照见其附录 D），剩余工作次序见 [计划_SuperAgent后续执行计划](./计划_SuperAgent后续执行计划.md)。本文把计划 §2 的概念落成**可编码的结构**：表结构、包结构、API 契约、状态机、记忆装配、提示词骨架。
>
> v0.7 相对 v0.1 的变化：① 术语「大群」改为「群」（多个项目群，群 = 派工边界，见 D19–D24），新增 §3.6 群表（v0.8：进一步取消「大群」这个统一入口——平时直接对总管下指令，总管把工单落到对应群，见 D25）；② `tickets` 的 DDL 与索引改成与 `migrations/024_tickets.sql` + `025_bot_groups.sql` 一致；③ 提示词里的工具名、角色名按代码校正，并注明权威文本位置；④ §6、§7、§10、§11 标注「已落地 / 未建」，不再让草案读起来像现状。
>
> **文中标「未建」的部分是设计意图，不是现状。**判断现状以代码为准：`internal/superagent/` 下只有 `core.go`、`executor.go`、`gate.go`、`router.go`、`tickets_tool.go`，`outbox.go` / `threads.go` / `memory.go` / `ask.go` 尚未创建。
>
> **前置已落地**：Phase 1 前置改动（角色类型判定取代 39 处 ID 硬编码，`Register` 放开 `RoleTypeDomain`）已提交 `510fc72`；预研 S1/S3/S6 结论见计划附录 C。

## 1. 术语与边界

| 词 | 含义 | 不是 |
|---|---|---|
| **群** | 一个项目边界 + 协作空间，绑定一个**已存在**的工作目录。同一目录允许多群；群比会话长命；群是**工单归属与成员范围**，不是必须先进入的页面 | 不是通知渠道，不是一个 Bot，不承载执行 |
| **总管入口** | 你平时直接对它下指令的那个面（v0.1「大群」的唯一入口地位已取消）。它按内容判定工单该落进哪个群 | 不是群本身；不需要先选群再说话 |
| **群会话** | 群顶层的消息流（`superagent_home`，每群一条）。工单卡与群内讨论落在这里 | 不是群本身：会话可重建，群与工单不丢 |
| **Router（总管）** | 每个群里那个**不干活**的角色（内置 `bot_router`）。只做拆单、派工、答疑；只能在**本群成员**里挑 Worker | 不是 Lead，不写文件、不跑命令；不跨群派工 |
| **Bot** | 有名字/头像/人设/岗位的**执行单元**。私聊有持久上下文，接工单时是全新的 Worker 上下文 | 不是子 Agent（子 Agent 挂在工单线程下） |
| **工单（Ticket）** | 一件事的执行单据 + 线程。持有工作目录、尝试序列、验收状态 | 不是一个 Agent 实例 |
| **线程（Thread）** | 工单下的消息流。执行过程与讨论都在这里 | 不等于工单状态 |
| **岗位（Post）** | 一组职责说明 + 工具面的声明 | 不是权限系统（权限仍走 `role_tool_gate`） |
| **私聊** | 用户与某个 Bot 的一对一会话。持久、只读 | 不是执行面 |

**两条铁律（代码强制，不靠提示词）**：

1. **聊天上下文只读**。私聊与工单线程里的模型调用，工具面不含任何写盘/执行工具。
2. **所有落盘动作走工单**。写文件、跑命令只能发生在某个工单的 Worker 上下文里。

## 2. 包结构

```
internal/bot          （中立层）BotSpec / Roster / Store
internal/ticket       （中立层）Ticket 聚合 / 状态机 / Store
internal/superagent   （控制面）router / core / gate / outbox / executor / threads / memory / ask
```

依赖方向（已写入 `docs/superpowers/plans/dependency-rules.md`）：

- `bot`、`ticket` 可依赖 `pkg/*` / `store` / `logger`；**不得** import `agent` / `domain/*` / `server` / `bootstrap`。
- `superagent` 可依赖 `agent` / `team` / `bot` / `ticket` / `mailbox` / `store`；**不得** import `server` / `bootstrap`。
- `subagent`（执行内核）**不得**反向依赖 `superagent`。

### 2.1 `internal/bot`

```go
// BotSpec 一个 Bot：domain 类型 + 一份给定的职责（D27 定稿，2026-12-02）。
// 预置的 8 个和用户新建的是同一种行，只有数据不同；没有 type，没有 role_id。
type BotSpec struct {
    ID     string   // bot_<随机>，稳定不变
    Owner  string   // 归属用户（多租户预留）
    Name   string   // 展示名，用户可改
    Avatar string   // 头像标识（内置图标名或上传路径）
    Duties      string   // 给定的职责（必填）：做什么 / 做到什么程度 / 不碰什么
    Description string   // 给总管看的一句话：什么活找他（选人依据）
    Persona     string   // 人设，可选（只是说话风格，与能力分开）
    Tools       []string // 显式工具面：运行时只认这一份，逐个过目录校验
    Skills      []string
    ModelID      string  // config/models.json 的条目 id；空 = 继承 domain 的模型配置
    Thinking     string  // off|low|medium|high；空 = 模型默认 / 继承 domain
    Temperature  float64 // 0 是合法值（基本确定），不是「未设」
    WallClockMin int     // 每单默认时限（分钟）；0 = 全局默认（内核取较小值）
    MaxParallel  int     // 同一 Bot 同时几张工单，默认 1
    AskBudget    int     // 单工单提问预算，默认 3
    Builtin      bool    // 启动补缺 + 不物理删除；职责/工具/模型都能改
    Enabled      bool
}

// Roster 内存索引，支持热重载。
type Roster interface {
    Get(botID string) (BotSpec, bool)
    List() []BotSpec
    Enabled() []BotSpec
    Reload(ctx context.Context) error
}

// SeedStore 播种：不存在才插入，已存在的行只补空字段。
type SeedStore interface {
    BotExists(ctx context.Context, botID string) (bool, error)
    InsertBotIfAbsent(ctx context.Context, spec BotSpec) (bool, error)
    FillBotGaps(ctx context.Context, fill BotSpec) ([]string, error)
}
```

**`RoleFor()` 是关键接缝**：把 `BotSpec` 变成 `types.RoleDefinition`。

```go
// RoleFor 由 domain 角色复制出这个 Bot 的运行时角色（复制 + 改六处）。
// 返回的角色由 Registry.Register 注册（ID = RuntimeRoleID() = "bot:" + bot.ID）。
func (s BotSpec) RoleFor(base *types.RoleDefinition, catalog ToolCatalog) (*types.RoleDefinition, error)
```

用户定稿口径是「**domain 复制做实事**」：Bot 是 domain 的一份副本，独立接工单干实事。
`RoleFor` 就是一次值拷贝，再改掉「这个人是谁、干什么、能碰什么」：

| 改动 | 为什么 |
|---|---|
| `ID` = `bot:<id>`；`Name`/`Description` = Bot 的 | 身份属于 Bot 这一行，不跟角色走 |
| `SystemPrompt` = `WorkerPrompt(duties, persona)` | domain 的原文是「可下拆的编排者」口径，Bot 没这个能力 |
| `Tools` = Bot 的 `tools` | 权限边界显式存在 Bot 上；不继承 domain 的 `call_sub_agent` |
| `ModelConfig` = Bot 的（未指定则继承 domain） | 「模型沿用提前设定好的配置，可一键替换」 |
| `CanBeCalled = true` | 总管要能派活给它 |
| `Parents` = `withRouterParent(base.Parents)` | `CanCall` 规则 4：目标 Parents 非空时调用方必须在其中。补上`bot_router`后旧 meta 派不动它 |
| **不动 `Type`** | `base` 是 domain，副本继承。`Register` 只收 dynamic/domain；`dynamic` 是「不可再派发」的叶子语义，与 Bot 的位置不符。见 §2.1.1 |

**不继承的两处（`TestRoleFor_DoesNotInheritDomainPowers` 锁住）**：domain 的派发工具与编排提示词。
继承了工具面 = Bot 能绕开工单在内部再派兵；继承了提示词 = 让一个没有 `call_sub_agent`
的执行者反复去调它没有的工具。

**提示词单一路径**（所有 Bot 同一条，预置与新建无差别）：

```
prompts.BotWorker          ← Worker 通用纪律（承接整张工单怎么干）
【你的职责】 + duties
【人设】   + persona（可选，空则整段不出现）
```

`BotWorker` 按 Bot 的位置重写，**不照搬** `LeafCommonBlock`——后者是「规格已写死的叶子」口径
（不探索直接写、集成由上级负责），与「接整张工单、自己对验收标准负责」的 Bot 不符。
`pkg/prompts` 有守护测试：禁词（`call_sub_agent`/下拆/叶子/上级/MetaAgent/兄弟/`submit_plan` 等）
与必保留纪律段双向断言。

#### 2.1.0 会话顶层入口（2026-12-02）

Bot 模式下**会话顶层恒为总管 `bot_router`**（D25：没有「大群」统一入口，平时直接在总管入口下指令）。
它由 bootstrap 在 superagent 接线成功后注入，不是硬编码：

```go
if err := agentSvc.SetSupervisorRole(bot.RouterRoleID); err != nil { /* 只告警 */ }
```

- **注入位置**：`agent.ReactService.resolveGearMetaRole` 的首段短路；空值 = 未启用，走档位映射
  （fast→`doc_assistant` / daily→`domain` / cluster→`meta`），旧路径与测试行为完全不变。
- **为什么必须注入而不是写死**：总管工具面只有 12 个工单工具。工单工具没注册（superagent 接线
  失败）时写死会让每个会话第一次调 `create_ticket` 就撞「工具不存在」；注入失败只告警并保持
  旧映射，是「宁可走旧路径，也不让所有会话起不来」。
- **校验在注入侧**：角色必须存在且 `Type == meta`（会话顶层语义 + `CanCall` 规则 3 都依赖它）。
  写错名字/类型要在启动日志里立刻看到，而不是等某个会话起跑后悄悄退回 meta。
- **注入后与档位无关**：Bot 模式下顶层职责只剩「拆工单 + 派活」，谁跑什么由工单决定，
  档位无从区分。档位字段保留只为兼容既有会话与 API。

#### 2.1.1 角色类型体系（2026-12-02 定稿，D26）

三层，类型的选取由 `role.Registry.CanCall` 的硬规则决定，不是风格偏好：

| 层 | 角色 ID | 类型 | 工具面 | 关键约束 |
|---|---|---|---|---|
| 总管 | `bot_router`（yaml 固定角色） | **meta** | 12 个工单/消息工具，零执行 | `can_be_called: false`；`IsMetaRole` 为真，因此享受「会话顶层」语义（不注册 activity 心跳、不可直连、agentID==sessionID） |
| Bot | `bot:<id>`（运行时合成） | **domain** | Bot 行上的 `tools`（逐个过目录校验） | `Parents` 含 `bot_router`；**工具面不含 `call_sub_agent`**（测试锁住） |
| 旧叶子 | `scout` / `light`（yaml 固定角色） | **fixed** | 5 / 13 个只读或轻量工具 | **2026-12-02 起废弃**：它们的职责已搬成两个预置 Bot（`bot_scout` / `bot_light`），这里只剩旧 meta/domain 路径在用，批次 K 删除 |

**为什么总管必须是 meta**：`CanCall` 规则 3 —— 「目标为 domain 时调用方必须是 meta」，`Domain→Domain` 一律拒绝。Bot 是 domain，所以总管只能是 meta。写 `fixed` 或 `domain` 都会让派工在权限门被拒，报错文案是 `cannot be called by`，极易误判成工具面问题。

**为什么 Bot 是 domain 而不是 dynamic**：两者都能过 `Register`，但 `dynamic` 的语义是「不可再派发」的叶子。Bot 承接的是一整块活，位置在 Router 之下、叶子之上，只有 domain 与这个位置相符。这也让 `IsDomainRole` 的判定（注入兄弟名册、失败不自动重试、不注册 leaf 心跳）落在正确的地方。

**为什么叶子 Parents 必须为空**：`Parents` 里写的是**字面量角色 ID**（`meta` / `domain`），不是类型。Bot 的 ID 形如 `bot:bot_code_assistant`，永远匹配不上这两项——非空配置会让**任何** Bot 都派不动叶子，而且没有任何报错，只是派工被静默拒绝。原配置 `[meta, domain]` 正是这个缺陷。

**Bot 不派兵**：8 个内置岗位的工具面全部不含 `call_sub_agent` / `call_sub_agents`，由 `TestBotToolFace_NoDispatchTools` 锁住。工单是唯一执行单元；Bot 内派兵会让工单状态机、`spent_estimate` 预算与验收都看不到中间层。拆活是 Router 的职责（`split_ticket` + 多张工单）。

**小角色的定位（D27 之后）**：侦察兵 / 轻骑**自己就是 Bot**（`bot_scout` / `bot_light`，两个预置名册成员），由总管按任务描述选中、直接开工单——不是「Bot 的下属」。Bot 之间平级，靠工单解耦，不靠调用链。旧的 `scout` / `light` 固定角色已废弃（批次 K 删）。

### 2.2 `internal/ticket`

```go
// Ticket 工单聚合。
type Ticket struct {
    ID          string
    Owner       string     // user_id
    Title       string
    Goal        string     // 目标（用户原话或 Router 归纳）
    Acceptance  string     // 验收标准
    Status      Status
    BotID       string     // 负责的 Bot
    WorkDir     string     // 工作目录（写边界 + 活动范围）
    ProjectKey  string     // git 仓库根（记忆/决策作用域）
    ParentID    string     // 父工单（子工单场景）
    Depth       int        // 拆单深度，用于 subticket_max_depth
    AttemptNo   int        // 第几次尝试（返工递增）
    AskCount    int        // 已提问次数
    CreatedAt   time.Time
    UpdatedAt   time.Time
}

// Status 状态机（唯一写入者 = superagent.Core）。
type Status string

const (
    StatusBacklog          Status = "backlog"           // 已建未就绪（等依赖）
    StatusReady            Status = "ready"             // 可派发
    StatusAssigned         Status = "assigned"          // 已认领，Worker 未起
    StatusRunning          Status = "running"           // 执行中
    StatusDiscussing       Status = "discussing"        // 用户要求"先别写，讨论下"
    StatusWaitingHuman     Status = "waiting_human"     // 等用户答复
    StatusAwaitingRouter   Status = "awaiting_router"   // 等 Router 批计划
    StatusPendingAcceptance Status = "pending_acceptance" // 交付待验收
    StatusDone             Status = "done"
    StatusReturn           Status = "return"            // 被退回返工
    StatusFailed           Status = "failed"
    StatusBlocked          Status = "blocked"
    StatusCancelled        Status = "cancelled"
)
```

**状态迁移表**（`Core` 是唯一写入者，其他包只能发意图）：

| 从 | 到 | 触发 |
|---|---|---|
| backlog | ready | 依赖满足 |
| ready | assigned | Router 派工 |
| assigned | running | Worker 启动 |
| running | discussing | 用户说"先讨论" |
| discussing | running | 用户说"继续" |
| running | waiting_human | Worker 提问（有预算） |
| waiting_human | running | 答复落地 |
| running | awaiting_router | 提交计划 |
| awaiting_router | running | Router 批准 |
| awaiting_router | return | Router 驳回 |
| running | pending_acceptance | Worker 交付 |
| pending_acceptance | done | 验收通过 |
| pending_acceptance | return | 验收不通过 |
| return | ready | 新 attempt（旧 attempt 留档，`AttemptNo+1`） |
| running / waiting_human / awaiting_router / discussing | failed / blocked | 失败/阻塞 |
| 任意非终态 | cancelled | 取消 |

### 2.3 `internal/superagent`

| 文件 | 职责 |
|---|---|
| `router.go` | Router 角色的提示词装配、工具面、模型调用 |
| `core.go` | 工单状态机的唯一写入者；提供 `Transition(ctx, ticketID, to, reason)` |
| `gate.go` | **纯代码零 LLM** 的消息分流闸门 |
| `outbox.go` | 事件外发（SSE）+ 消息投递（邮箱/线程） |
| `executor.go` | 把工单变成 Worker 调用（经 `DispatchBoundTask`） |
| `threads.go` | 线程消息存取、@ 寻址解析 |
| `memory.go` | 五作用域记忆的装配与结算 |
| `ask.go` | 提问机制的四层阶梯与预算 |

## 3. 数据模型

### 3.1 `bots`（migration 023）

```sql
CREATE TABLE IF NOT EXISTS bots (
    id                  TEXT PRIMARY KEY,              -- bot_<ulid>
    owner               TEXT NOT NULL,                 -- user_id（多租户预留）
    name                TEXT NOT NULL,
    avatar              TEXT NOT NULL DEFAULT '',
    persona             TEXT NOT NULL DEFAULT '',
    description         TEXT NOT NULL DEFAULT '',
    role_id             TEXT NOT NULL DEFAULT '',      -- 内置岗位角色 ID；空=用 custom_post
    custom_post         JSONB,                         -- {title,prompt,tools[]}
    tools               JSONB NOT NULL DEFAULT '[]',
    model_id            TEXT NOT NULL DEFAULT '',
    skills              JSONB NOT NULL DEFAULT '[]',
    max_parallel        INT  NOT NULL DEFAULT 1,
    ask_budget          INT  NOT NULL DEFAULT 3,
    builtin             BOOLEAN NOT NULL DEFAULT FALSE,
    enabled             BOOLEAN NOT NULL DEFAULT TRUE,
    archived            BOOLEAN NOT NULL DEFAULT FALSE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_bots_owner ON bots (owner) WHERE archived = FALSE;
```

`builtin = TRUE` 的 8 行由启动时 seed（8 个固定角色各一个 Bot），之后用户可改人设/头像但不可删。

### 3.2 `tickets`（migration 024）

```sql
CREATE TABLE IF NOT EXISTS tickets (
    id                TEXT PRIMARY KEY,
    owner             TEXT NOT NULL,
    session_id        TEXT NOT NULL DEFAULT '',       -- 群会话；工单按 group_id 归属，不依赖它
    title             TEXT NOT NULL,
    goal              TEXT NOT NULL,
    acceptance        TEXT NOT NULL DEFAULT '',
    status            TEXT NOT NULL,
    bot_id            TEXT NOT NULL DEFAULT '',
    work_dir          TEXT NOT NULL DEFAULT '',
    project_key       TEXT NOT NULL DEFAULT '',
    parent_id         TEXT NOT NULL DEFAULT '',
    depth             INT  NOT NULL DEFAULT 0,
    attempt_no        INT  NOT NULL DEFAULT 1,
    ask_count         INT  NOT NULL DEFAULT 0,
    spent_tokens      BIGINT NOT NULL DEFAULT 0,      -- 已花 token（v0.1 草案写作 spent_estimate NUMERIC）
    last_error        TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    group_id          TEXT NOT NULL DEFAULT '',       -- 所属群；migration 025 用 ALTER 补的列
    -- 来源与线程（migration 026）
    thread_id         TEXT NOT NULL DEFAULT '',       -- 线程号；默认 = 工单 ID（线程就是工单）
    origin            TEXT NOT NULL DEFAULT '',       -- group|private_chat|goal|dag|bot_routine|subticket
    source_ref        TEXT NOT NULL DEFAULT '',       -- 原始消息/事件引用
    waiting_on        TEXT NOT NULL DEFAULT '',       -- human|bot|dependency|budget|router（工作台按它分组）
    -- 排队与人审（migration 026）
    risk              TEXT NOT NULL DEFAULT 'low',    -- low|medium|high；high 要求人审
    priority          INT  NOT NULL DEFAULT 0,        -- 越大越先派
    budget_tokens     BIGINT NOT NULL DEFAULT 0,      -- 0 = 不限
    deadline_at       TIMESTAMPTZ,
    -- 授权快照与契约（migration 026）：开单那一刻授了什么权，事后补写就失去意义
    mandate           JSONB NOT NULL DEFAULT '{}',
    contract_id       TEXT NOT NULL DEFAULT '',
    archived          BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX IF NOT EXISTS idx_tickets_session ON tickets (session_id, status) WHERE archived = FALSE;
CREATE INDEX IF NOT EXISTS idx_tickets_bot     ON tickets (bot_id)              WHERE archived = FALSE;
CREATE INDEX IF NOT EXISTS idx_tickets_project ON tickets (owner, project_key)  WHERE archived = FALSE;
CREATE INDEX IF NOT EXISTS idx_tickets_group   ON tickets (group_id)            WHERE archived = FALSE AND group_id <> '';
CREATE INDEX IF NOT EXISTS idx_tickets_thread  ON tickets (thread_id)           WHERE archived = FALSE AND thread_id <> '';
CREATE INDEX IF NOT EXISTS idx_tickets_waiting ON tickets (waiting_on)          WHERE archived = FALSE AND waiting_on <> '';
```

**三类列的可写性不同**（`store/updateTicketAllowedCols` 是白名单，不是黑名单）：

| 类别 | 列 | 谁能写 |
|---|---|---|
| 开单时写一次 | `thread_id` / `origin` / `source_ref` / `risk` / `mandate` / `contract_id` | 建单路径（`Core.CreateTicket`）。**不经通用补丁**——事后改会让已发生的派工、成员校验与授权快照对不上 |
| 可打补丁（计划字段） | `title` / `goal` / `acceptance` / `work_dir` / `project_key` / `priority` / `budget_tokens` / `deadline_at` | `update_ticket` 工具 |
| 只能由 Core 维护 | `status` / `attempt_no` / `ask_count` / `spent_tokens` / `waiting_on` / `group_id` | 状态机与执行器（`SetTicketWaitingOn` / `SetTicketGroup` 是显式入口） |

> **`group_id` 为什么走 ALTER**（`025_bot_groups.sql`）：`CREATE TABLE IF NOT EXISTS` 不会给**已存在**的表加列。只改建表语句的话，新装的库有这列、老库永远没有，带 `group_id` 的 SELECT 直接报错。凡是给既有表加列，一律显式 `ALTER TABLE … ADD COLUMN IF NOT EXISTS`。
>
> **工单不在 `sessionScopedTables` 里**（`store/session_store.go`）——这是有意的：删会话不删工单，工单按 `group_id` 存活。

**`tickets` 是 append-only 的视图**：状态变更不 UPDATE 单行就完事——每次迁移**同时**写 `ticket_events`（审计行），`tickets.status` 只是当前投影。

### 3.3 `ticket_attempts`（每次执行一行）

```sql
CREATE TABLE IF NOT EXISTS ticket_attempts (
    id             TEXT PRIMARY KEY,
    ticket_id      TEXT NOT NULL,
    attempt_no     INT  NOT NULL,
    bot_id         TEXT NOT NULL,
    agent_id       TEXT NOT NULL DEFAULT '',   -- 执行内核里的子 Agent 实例 ID
    status         TEXT NOT NULL,              -- dispatched/running/done/failed/aborted
    seed_goal      TEXT NOT NULL DEFAULT '',   -- 本次尝试的种子（原目标+上轮结果+用户消息）
    result_summary TEXT NOT NULL DEFAULT '',
    spent          NUMERIC(12,4) NOT NULL DEFAULT 0,
    started_at     TIMESTAMPTZ,
    finished_at    TIMESTAMPTZ,
    UNIQUE (ticket_id, attempt_no)
);
```

### 3.4 `ticket_events`（append-only 审计）

```sql
CREATE TABLE IF NOT EXISTS ticket_events (
    id          BIGSERIAL PRIMARY KEY,
    ticket_id   TEXT NOT NULL,
    seq         BIGINT NOT NULL,
    kind        TEXT NOT NULL,          -- status_changed/message/ask/answer/attempt
    from_status TEXT NOT NULL DEFAULT '',
    to_status   TEXT NOT NULL DEFAULT '',
    actor       TEXT NOT NULL DEFAULT '',  -- user/router/bot:<id>/system
    payload     JSONB,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (ticket_id, seq)
);
```

序列 `seq` 每工单独立递增、**永不清零**（沿用 `session_events` 的既有纪律）。

### 3.6 群表（`bot_groups` / `bot_group_members`，migration 025）

```sql
CREATE TABLE IF NOT EXISTS bot_groups (
    id            TEXT PRIMARY KEY,
    owner         TEXT NOT NULL,
    name          TEXT NOT NULL,
    work_dir      TEXT NOT NULL,                     -- 必须是已存在的目录；不唯一
    project_key   TEXT NOT NULL,
    description   TEXT NOT NULL DEFAULT '',
    router_bot_id TEXT NOT NULL DEFAULT '',          -- 空 = 内置 bot_router
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived      BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE TABLE IF NOT EXISTS bot_group_members (
    group_id    TEXT NOT NULL,
    bot_id      TEXT NOT NULL,
    owner       TEXT NOT NULL,
    member_role TEXT NOT NULL DEFAULT '',
    joined_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    left_at     TIMESTAMPTZ,                          -- 非空 = 已踢出（软删，不删行）
    PRIMARY KEY (group_id, bot_id)
);
```

**四条由代码执行的语义**（对应 D19–D22）：

| 语义 | 实现 |
|---|---|
| 群是派工边界 | `assign_ticket` 在状态变更**之前**过 `TicketToolDeps.IsGroupMember`；不在群里直接 `validation_rejected`，报错写明「先把 X 拉进群，或改派群内成员」 |
| 同一目录允许多群 | `work_dir` 只建普通索引；建群接口在响应里附 `existing` 提示，**不拦截** |
| 目录必须已存在 | 建群时校验目录，不存在回 400；服务端不 `mkdir` |
| 没有统一大群 | 工单的归属群按 D25 判定（`group_id` → 目录匹配 → 问用户）；群不是入口，只是归属与成员范围 |
| 踢人只标记 | `RemoveGroupMember` 只 `UPDATE left_at`；重新拉人 `ON CONFLICT DO UPDATE` 复用原行并清空 `left_at`；已认领的工单不受影响 |

**`ProjectKeyForDir` 目前是简化版**：只向上找 `.git` 目录，未覆盖 linked worktree（`.git` 是文件的情形），也未与 `NormalizeProjectKey` 同口径。补齐排在后续执行计划批次 A4、G。

### 3.5 记忆与决策账本的改造

`long_term_memory_items` 已有 `project_key`，无需改表；但 `NormalizeProjectKey` 的输入语义要从「工作目录」改为「git 仓库根」（预研 S6 的方案）。

`session_decisions` 需要加两列：

```sql
ALTER TABLE session_decisions ADD COLUMN IF NOT EXISTS project_key TEXT NOT NULL DEFAULT '';
ALTER TABLE session_decisions ADD COLUMN IF NOT EXISTS ticket_id   TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_decisions_project ON session_decisions (owner, project_key, axis) WHERE status = 'active';
```

`SupersedeAxis` 的作用域从 `(owner, session_id, axis)` 改为 `(owner, project_key, axis)`。

## 4. AutoTaskSpec 扩展（S2 结论）

预研 S2 静态核对发现 `team.AutoTaskSpec` 缺四个字段。**方案：扩结构体，不并列传参**——理由：`DispatchBoundTask` 的入参已经是结构体，加字段是纯增量变更；并列传参会让 8 个已存在的调用点全部要改。

```go
type AutoTaskSpec struct {
    // ... 既有字段不变 ...
    WorkDir        string  // 工单工作目录（覆盖会话默认目录）
    ProjectKey     string  // 项目键（git 根），供记忆/决策作用域使用
    BotID          string  // 执行者 Bot（用于回传与统计）
    ParentTicketID string  // 父工单（子工单场景）
}
```

四个字段都是**可选**：空值保持既有行为（沿用会话工作目录、无项目键、无 Bot 归属）。这样既不破坏 `ReadyScheduler` 等既有调用方，又给工单路径提供完整信息。

## 5. API 契约

### 5.1 Bot 管理

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/bots` | 列出 Bot（含内置） |
| POST | `/api/bots` | 新建（自定义岗位） |
| GET | `/api/bots/{id}` | 详情 |
| PUT | `/api/bots/{id}` | 修改（内置 Bot 只能改人设/头像/描述） |
| DELETE | `/api/bots/{id}` | 删除（内置 Bot 拒绝，返回 400） |
| GET | `/api/bots/catalog` | **工具目录**：自定义岗位可选的工具清单 |
| POST | `/api/bots/{id}/chat` | 私聊发消息 |
| GET | `/api/bots/{id}/chat` | 私聊历史（只读上下文） |

`GET /api/bots/catalog` 返回：

```json
{
  "tools": [
    {"name":"ReadFile","group":"读","desc":"读文件"},
    {"name":"WriteFile","group":"写","desc":"写文件"},
    {"name":"RunCommand","group":"执行","desc":"跑命令"}
  ],
  "groups": ["读","写","执行","检索","媒体","协作"]
}
```

目录来源：所有已注册工具中 `Destructive()==false` 或可被显式授权的子集，按 group 归类。**`call_sub_agent(s)` / `merge_worktree` 永不出现在目录里**（Bot 不自带派发权）。

### 5.2 工单

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/tickets?session_id=&status=` | 列表 |
| POST | `/api/tickets` | 直接建单（用户绕过 Router 时） |
| GET | `/api/tickets/{id}` | 详情（含 attempts） |
| POST | `/api/tickets/{id}/message` | 往线程发消息（用户插话） |
| POST | `/api/tickets/{id}/answer` | 答复提问 |
| POST | `/api/tickets/{id}/accept` | 验收通过 |
| POST | `/api/tickets/{id}/reject` | 退回返工（带理由） |
| POST | `/api/tickets/{id}/cancel` | 取消 |
| GET | `/api/tickets/{id}/events?after_seq=` | 事件流（分页） |

### 5.3 SSE 事件（新增 kind）

计划 §6 已列：`ticket_opened`、`ticket_assigned`、`ticket_status`、`router_text`、`question_asked`、`question_answered`、`thread_message`、`peer_ask`、`peer_reply`、`bot_activity`。

**每个都要在 `web/src` 的 `turns.ts` 分类、`eventStyles.ts` 的 `kindLabel` 补映射**（仓库已知陷阱：漏补会显示英文 id）。

分类建议：

| kind | turns.ts 档位 | 理由 |
|---|---|---|
| `router_text` | Agent 发言 | 总管对用户说的话 |
| `ticket_status` | 调试/活动（折叠） | 状态噪声 |
| `ticket_opened` / `ticket_assigned` | Agent 发言 | 「已开单：xxx」这种要看见 |
| `question_asked` / `question_answered` | Agent 发言 | 问答是正文 |
| `thread_message` | Agent 发言（在线程视图） | |
| `bot_activity` | 调试/活动 | |
| `peer_ask` / `peer_reply` | Agent 发言 | |

## 6. 提示词骨架

### 6.1 Router（`bot_router`）

> **权威文本在 `pkg/prompts.BotRouter`**（`pkg/prompts/fixed_roles.go`），本节是骨架，措辞以代码为准；提示词语义改动必须 bump `pkg/prompts.Version`。

**核心是"你没手"**——不是请求它别干活，而是工具面里根本没有执行工具（Phase 1 已验证 `role_tool_gate` 能硬拒）。

```
你是这个工作群的总管。你负责三件事：拆活、派活、答疑。
【最重要的规则】你没有手。
  你的工具面里没有写文件、跑命令、改代码的工具，也不能派子 Agent 替你做。
  任何需要动手的事，必须开成工单交给 Bot 去做。
  你试图动手只会得到一条拒绝，浪费一轮。

【拆单】
- 小活也开单（1 张工单，1 个 Bot 从头做到尾，不拆）。
- 大活按"可独立验收的块"拆，每块一张工单。
- 拆单深度上限由系统配置控制，不要超过。
- 只有确实互不依赖的块才并行；有前后依赖的排顺序。

【派给谁】
- 先看每个 Bot 的职责说明（下面会列出）。
- 拿不准时用 ask_bot 问那个 Bot 能不能接。
- 没人能接时，向用户报告"缺什么岗位"，不要硬派。

【提问纪律】
- 动手前查三处：项目决策账本 → 项目文档 → 问同伴 Bot。
- 三处都查不到，且满足下列之一才问用户：
  ① 不可逆或越界（删数据、改线上、动范围外文件）
  ② 路线分歧且账本里没有现行决策
  ③ 关键信息缺失（不知道要什么）
- 同一类问题合并成一张卡，不要连问。

【计划审批】
- 收到 Bot 提交的计划，能执行就批；有问题指出具体哪里改，驳回让它重提。
- 高风险（不可逆/大面积改动）转给用户确认。
```

工具面（`config/roles.yaml` 的 `bot_router.tools`；括号里是 v0.1 草案名）：`create_ticket`（`open_ticket`）、`assign_ticket`、`update_ticket`、`list_tickets`、`get_ticket`（`read_ticket`）、`split_ticket`、`reroll_ticket`、`answer_ticket`、`forward_ticket`、`ask_user`、`list_bots`、`send_message`。**共 12 个，零执行工具。**

**静态断言测试**（`superagent/router_test.go` 的 `TestRouterToolsHaveNoExecutors`）：Router 的工具面 ∩ `{ReadFile, WriteFile, EditFile, RestoreFile, RunCommand, call_sub_agent, call_sub_agents, map_sub_agents, merge_worktree}` **必须为空**。这条测试是硬门，不是约定。

> **已知缺口**：该断言只查代码里的 `superagent.RouterTools`，而运行时角色来自 `config/roles.yaml`——往 yaml 的 `bot_router.tools` 里加一个 `WriteFile`，测试照样全绿。补 yaml 对拍排在后续执行计划批次 A2。

### 6.2 Worker（Bot 接单时）

在既有 `domain` 提示词基础上加三块：

```
【你是 <Bot 名>】
<人设>

【本工单】
标题：<title>
目标：<goal>
验收：<acceptance>
工作目录：<workdir>（只能在这下面动文件）

【提问纪律】
- 先查决策账本 → 项目文档 → 问同伴 Bot（ask_bot），三步都空才问用户。
- 你的提问预算：<剩余次数> 次。超出预算时按默认方案做，并在交付里标注"假设：..."。
- 提问必须给证据（文件路径/命令输出），不要只说"我理解不了"。

【交付】
- 交付时给出：做了什么、验收证据、遗留问题。
- 有未完成的项，明说未完成与原因，不要假装做完了。
```

### 6.3 Bot 私聊（`bot_chatter`）

```
你是 <Bot 名>。现在是在私聊，不是工单。
<人设>

【你没有手】
  私聊里你不能写文件、跑命令、改代码。工具面里没有这些。
  用户要你做实事时，用 open_ticket 开一张工单，做完把结果带回这里说。
  你可以在私聊里读文件（了解现状）、查记忆、讲方案、做解释。
```

工具面：`ReadFile, ListDir, SearchInFiles, search_knowledge, search_block_memory, list_skills, load_skill, ask_user, open_ticket, ShowArtifact`。

## 7. Gate：纯代码分流（零 LLM）

用户在任何地方发一条消息，走同一张判定表：

```go
// Route 决定一条用户消息该去哪。纯代码，无 LLM 调用。
func (g *Gate) Route(msg InboundMessage) RouteResult
```

| 条件（按顺序） | 去向 |
|---|---|
| 是 ask 卡片的答复（`msg.AskID != ""`） | 回到提问者（Worker 或 Router） |
| 是控制命令（`/stop`、`/cancel`、`/accept`…） | 直接执行，不进 LLM |
| 在某个工单线程里（`msg.TicketID != ""`） | 该工单的 Worker（透传，不解析） |
| 在某个 Bot 私聊里（`msg.BotID != ""`） | 该 Bot 的私聊上下文 |
| 在总管入口发消息（无 `TicketID` / `BotID` / `AskID`） | Router；由它按 D25 的判定顺序决定工单落哪个群 |
| 其他（群顶层的消息） | 该群的 Router |

> **现状**：判定表与 `Core.Transition` 已实现并有测试（`superagent/gate.go`），但**生产里零调用**——消息入口还没接它。接线排在后续执行计划批次 B5。

**为什么纯代码**：分流不能交给模型判断——模型分流会出错、会漏、会多烧一轮。这张表是确定的，用代码写死。

## 8. 记忆装配与结算

### 8.1 五个作用域

| 作用域 | 存储 | 生命期 | 谁写 |
|---|---|---|---|
| 全局 | `long_term_memory_items` scope=user | 永久 | 记忆结算 |
| 项目 | `long_term_memory_items` scope=project, `project_key`=git 根 | 永久 | 记忆结算 |
| Bot | `long_term_memory_items` scope=bot, bot_id | 永久 | 记忆结算 |
| 工单账本 | 决策账本 `(bot_id, project_key)` | 永久 | 结算 |
| 工单上下文 | 工单线程/attempt | 单次尝试 | 执行期 |

**没有「Bot × 项目」这一层**——按计划 D 的表，这一层被工单账本取代。

### 8.2 开始装配（6 项，上限 ~8k tokens）

1. Bot 人设 + 岗位说明（固定）
2. 全局记忆（按目标向量召回 top-N）
3. 项目记忆（`project_key` 精确匹配）
4. Bot 记忆（该 Bot 自己的经验）
5. 项目决策账本（`(owner, project_key)` 的 active 行）
6. 工单上下文（上一次 attempt 的结果摘要 + 线程最近消息）

### 8.3 结束结算（6 步）

1. 工单结果写 `ticket_attempts.result_summary`
2. 产出决策写项目决策账本（`project_key` 作用域）
3. 可复用经验写 Bot 记忆
4. 跨项目通用事实写全局记忆
5. 进度文件 `<repo root>/.bma/tickets/<ticket_id>.md`（供人看，也供下次装配读取）
6. 状态迁移写 `ticket_events`

## 9. 提问机制的四层阶梯

```go
// AskLadder 判断一个问题该不该问人。
type AskLadder struct {
    Ledger  DecisionReader  // 决策账本
    Docs    DocReader       // 项目文档
    Peers   PeerAsker       // 问同伴 Bot
    Budget  int
}
```

| 步 | 动作 | 命中即停 |
|---|---|---|
| 1 | 查决策账本：同轴有 active 决策 → 直接用，不问 | ✓ |
| 2 | 查项目文档（`.bma/PROJECT.md`、规格文件） | ✓ |
| 3 | 问同伴 Bot（`ask_bot`，异步，不阻塞） | 有答复则停 |
| 4 | 上面都空 → 按「该不该问人」判定 | |

**该问人的三种情况**（计划 D13）：

- 不可逆或越界（删数据、改线上、动工作目录外的文件）
- 路线分歧且账本里没有现行决策
- 关键信息缺失（不知道要什么）

**灰区**（可逆但影响不小）→ `need_clarify` 决策点：

- `shadow`（默认）：记录但不打断
- `enforce`（逐点开启）：打断提问

**超时**：可逆 → 按默认执行 + 标注「未答复，按默认执行」；不可逆 → 一直等。

**去重**：同一问题（指纹 = 归一化文本 hash）不重复问。

## 10. 实施顺序（Phase 1 详细步骤）

| 步 | 内容 | 验收 | 状态 |
|---|---|---|---|
| 1.1 | `internal/bot`：`BotSpec`、`RoleFor()`、`Store` 接口 + 内存实现 | 单测：内置岗位映射、自定义岗位合成、工具目录校验拒绝越界工具 | 已落地 `3514924` |
| 1.2 | `migrations/023_bots.sql` + `store/bots.go` | 迁移在空库与有数据上各跑一次 | 已落地 `3514924` |
| 1.3 | `config/bots.yaml`：8 个内置 Bot 的人设与描述 | 启动 seed 出 8 行 `builtin=true` | **未做**：无 `config/bots.yaml` 与加载器，8 个内置 Bot 硬编码在 `bot/builtin.go` |
| 1.4 | `Roster` 热重载 + 启动注册 `bot:<id>` 动态角色 | 自定义岗位 Bot 重启后工具面仍在 | **一半**：`RuntimeRoleID()` 有定义，但 `RoleFor` 无调用方（后续计划 A1） |
| 1.5 | `/api/bots` + `/api/bots/catalog` | 端到端：新建 → 列出 → 改 → 重启 → 仍在 | 已落地 `3514924`（6 个端点，前端未接） |
| 1.6 | 前端 Bot 花名册 + `BotChatPanel.vue` | 私聊能发能收；私聊里让它写文件被拒 | 未做（前端零文件） |
| 1.7 | 静态断言：Router 工具面 ∩ 执行工具 = ∅ | 测试失败即阻断 | 已落地 `687ae44`；对拍缺口见 §6.1 注（后续计划 A2） |
| 1.8 | 群表与群端点（`bot_groups` / `bot_group_members`、`/api/groups/*`） | 同目录多群不拦截；目录不存在回 400 且不擅自创建 | 已落地 `9fa4b4e` |
| 1.9 | 派工群边界闸门（`assign_ticket` 过 `IsGroupMember`） | 群外 Bot 被拒且工单状态不变 | 已落地 `96372f5` |
| 1.10 | Router 循环拉起 + Outbox 回投 + Gate 接线 | 群内一句话走到 `pending_acceptance` 且结果回投 | 未做（后续计划批次 B） |

Phase 2–7 见计划 §8，本文不重复。

## 11. 开放问题

| # | 问题 | 倾向 |
|---|---|---|
| Q1 | 工单线程的消息存哪：`ticket_events` 一张表，还是复用 `agent_messages`？ | 倾向复用 `agent_messages`（已有 Redis 热层 + PG 落库），`ticket_events` 只记状态迁移 |
| Q2 | Bot 私聊上下文用什么存：`session_history` 加 `kind/bot_id`，还是新表？ | 倾向复用 `session_history`（计划已定加 `kind`/`bot_id` 列） |
| Q3 | 「总管入口」的会话与群的会话是同一个吗？ | 不是。总管入口是一个长寿命会话（用户直接说话的地方）；每群另有自己的 `superagent_home`（D23），只承载该群的工单流。工单按 `group_id` 归属，两处都能列出它 |
| Q4 | 8 个内置 Bot 与 8 个固定角色是 1:1 吗？ | 是，但 Bot 可覆盖人设；角色白名单不覆盖 |
| Q5 | 自定义岗位的工具面与 `role_tool_gate` 的关系 | 合成动态角色的 `Tools` 即白名单，硬门自然生效（预研 S3 已证） |
