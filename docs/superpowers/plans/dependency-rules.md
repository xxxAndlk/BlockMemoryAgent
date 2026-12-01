# Package Dependency Rules

This document defines the allowed dependency directions for the backend
packages after the ReAct-loop architecture refactor. The goal is to keep the
codebase layered: shared primitives at the bottom, infrastructure in the
middle, domain services above it, and adapters/entry points at the top.

## Layer Overview

```
┌─────────────────────────────────────────────┐
│  Entry / Adapters                           │
│  backend/main.go, backend/cmd/*,            │
│  internal/server,                          │
│  internal/testserver, test/*                 │
├─────────────────────────────────────────────┤
│  Agent Facade                               │
│  internal/agent                              │
├─────────────────────────────────────────────┤
│  Domain Services                            │
│  internal/domain/tool, internal/domain/role,│
│  internal/domain/memory,                    │
│  internal/domain/subagent                   │
├─────────────────────────────────────────────┤
│  Runtime Components                         │
│  internal/runtime, internal/dag,            │
│  internal/skill, internal/soul,             │
│  internal/watchdog, internal/board,         │
│  internal/mailbox, internal/cmdqueue        │
├─────────────────────────────────────────────┤
│  Infrastructure                             │
│  internal/store, internal/memory (legacy),  │
│  internal/model, internal/logger,           │
│  internal/embed, internal/config            │
├─────────────────────────────────────────────┤
│  Shared Primitives                          │
│  pkg/types, pkg/config, pkg/enums,          │
│  pkg/jsonutil, pkg/textutil, pkg/httputil   │
└─────────────────────────────────────────────┘
```

## Rules

1. **`pkg/*` is the bottom layer.**
   - Packages under `pkg/` may only import other `pkg/*` packages or the
     standard library.
   - They must not import any `internal/*` package.

2. **`internal/store`, `internal/memory`, `internal/model`, `internal/logger`,
   `internal/embed`, `internal/config` are infrastructure.**
   - They may depend on `pkg/*` and each other as needed for wiring.
   - They must not depend on `internal/domain/*`, `internal/runtime`,
     `internal/server`, `internal/agent`, or other upper-layer
     packages.

3. **`internal/domain/*` are domain services used by the ReAct engine.**
   - They may depend on `pkg/*`, infrastructure, and lower runtime component
     packages (e.g. `mailbox`).
   - They must not depend on `internal/server`, `internal/agent`,
     or entry-point packages.

4. **`internal/dag`, `internal/skill`, `internal/soul`, `internal/watchdog`,
   `internal/board`, `internal/mailbox`, `internal/cmdqueue` are runtime
   components.**
   - They may depend on `pkg/*` and infrastructure packages.
   - They must not depend on `internal/domain/*`, `internal/server`,
     `internal/agent`, or `internal/runtime` (runtime is the
     aggregator, not a dependency of its parts).

5. **`internal/runtime` aggregates runtime components.**
   - It may depend on the runtime component packages and infrastructure.
   - It must not depend on `internal/domain/*`, `internal/server`,
     or `internal/agent`.

6. **`internal/agent` is the facade.**
   - It encapsulates the ReAct loop, domain services, and runtime.
   - Adapters (`internal/server`, `internal/testserver`,
     `test/*`, `backend/main.go`, `backend/cmd/*`) should consume the agent
     through the `agent.Agent` interface rather than directly importing
     `internal/domain/*` or `internal/runtime` internals.

7. **Entry points own wiring.**
   - `backend/main.go`, `backend/cmd/*`, and integration tests wire the system
     via `internal/bootstrap`.
   - Bootstrap may import any package needed to construct the app, but it
     should keep upper-layer packages from leaking into lower layers.

## Verified Checks

The following commands confirm the critical dependency directions are clean:

```bash
cd backend
# domain/memory must not depend on agent
GOTOOLCHAIN=local go list -deps ./internal/domain/memory/... | grep internal/agent

# store must not depend on dag
GOTOOLCHAIN=local go list -deps ./internal/store/... | grep internal/dag
```

Both must produce no output. If a command ever prints a path, move the shared
(type or interface) to `pkg/types` or invert the dependency with an interface.

## SuperAgent / Bot 重构的新包（2026-12-01 起）

计划见 `doc/计划_SuperAgent与Bot模式重构.md`。三个新包的层级与依赖方向：

```
internal/bot          BotSpec / Roster / Store 接口        ← 中立层
internal/ticket       Ticket 聚合 / 状态机 / Store 接口     ← 中立层
internal/superagent   router / core / gate / outbox / executor / threads / memory / ask
```

规则：

1. **`internal/bot`、`internal/ticket` 是中立层**（对照 `internal/team` 的既有做法）：
   - 可依赖 `pkg/*`、`internal/store`、`internal/logger`。
   - **不得** import `internal/agent`、`internal/domain/*`、`internal/server`、`internal/bootstrap`。
   - 需要 agent 层能力时，在本包内定义小接口，由 `internal/superagent` 或 `bootstrap` 注入实现。

2. **`internal/superagent` 是控制面**：
   - 可依赖 `internal/agent`、`internal/team`、`internal/bot`、`internal/ticket`、`internal/mailbox`、`internal/store`。
   - **不得** import `internal/server`、`internal/bootstrap`。
   - 它是唯一允许同时看见 "Bot 规格" 与 "Dispatcher 受控入口" 的地方；Dispatcher 内核本身不得反向 import 它。

3. **`internal/server` 只经 `agent.Agent` + `bootstrap` 消费**：新增的 `/api/bots`、`/api/tickets` 等端点同样只能拿到装配好的服务句柄，不直接 import `internal/superagent` 的内部类型。

4. **`subagent.Dispatcher` 不得新增对 `internal/superagent` 的依赖**：工单是控制面的概念，执行内核不应知道它。反向通过受控入口的参数（`team.AutoTaskSpec` 扩展字段）传递。

验证命令（各包落地后加入，必须无输出）：

```bash
cd backend
# 中立层不得反向依赖
GOTOOLCHAIN=local go list -deps ./internal/bot/... | grep -E 'internal/(agent|domain|server|bootstrap)'
GOTOOLCHAIN=local go list -deps ./internal/ticket/... | grep -E 'internal/(agent|domain|server|bootstrap)'
# 控制面不得依赖适配层
GOTOOLCHAIN=local go list -deps ./internal/superagent/... | grep -E 'internal/(server|bootstrap)'
# 执行内核不得知道工单
GOTOOLCHAIN=local go list -deps ./internal/domain/subagent/... | grep internal/superagent
```

## Practical Guidance

- When two infrastructure packages need to share a type, prefer placing it in
  `pkg/types` (e.g. `types.DAG`, `types.Episode`).
- When an upper layer needs a lower-layer behavior, define a small interface in
  the upper layer and inject the implementation at wiring time (e.g.
  `dag.Store`, `dag.SessionLauncher`).
- Keep business rules (thresholds, routing keywords) in configuration files
  (`config/`) rather than embedding them in reusable packages.
- Exception — prompts: all role system prompts / dynamic templates live as Go
  constants in `pkg/prompts` (compiled into the binary, not user-editable in
  the config dir). `config.LoadRoleConfig` fills the `SystemPrompt` /
  `PromptTemplate` fields from that package at startup; unknown role IDs fail
  fast. Thresholds and routing keywords remain in `config/`.
