# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project

BlockMemoryAgent - Go multi-agent orchestration system built on go-kratos Blades. ReAct-loop core (single MetaAgent -> `call_sub_agent` recursive dispatch) with event-stream memory, three-tier storage (PostgreSQL + Redis + pgvector), and an HTTP web UI + Windows desktop shell (the bubbletea TUI was removed on 2026-12-01).

Go module: `github.com/blockmemory/agent/backend` (source under `backend/`; root `go.work` includes only `./backend`). Go 1.25.

## Hard Conventions

- **凡新建表/新字段统一带 owner 列**：会话/Agent 级数据必须能归属到 owner（user_id），多租户隔离靠它预留（TODO #18-8）；新增持久化结构时 owner 列与业务列同期建，不给后续迁移留死角。
- **底账 append-only（TODO #20①）**：任何上下文剪枝（压缩/重派/rewind/复活类操作）只改视图或标记（`archived`），不物理删行；失败分支的完整轨迹永远 SQL 可查（`agent_messages`/`session_events`/`agent_events`，归档行 `WHERE archived=true` 查回）。唯一物理删除例外：用户显式删除会话的 7 表级联。**话题切换 wipe 必留摘要**——节点快照 + `topic:*:summary` KV 留痕后才可清树。写入侧纪律：`agent_messages` 尾差量追加（分叉时旧版移归档）、`session_events` 按 `(session_id,seq)` 幂等纯追加（seq 永不清零）。
- **`GOTOOLCHAIN=local` required** on machines whose default Go is older. All `go test` / `go run` commands in this repo use this flag. Do not omit.
- **Windows bash shell**: use Unix syntax (`/dev/null` not `NUL`, forward slashes in paths).
- **Strict startup**（2026-10-28 调整）: `bootstrap.Build` 仍然 fail-fast —— 缺配置文件、PostgreSQL/Redis 连不上直接拒启（无 no-DB 降级模式）。**模型连接不再是启动闸门**：`WarmUp`/`VerifyConnectivity` 失败只告警（`agent.verify_llm_on_startup` 默认 false，即便开也只告警），启动期只做静态解析并打印每个角色生效模型 + Key 有无（`LogStartupResolution`）；单个模型不可用在应用内模型页切换即可。改为**校验容器**：docker 可达性 / 启用中 docker 插件的镜像是否就绪 / bma 项目容器运行状态（`plugins.Manager.DockerReport`，只读只告警），结果同时经 `GET /api/capabilities` 的 `docker` 项暴露。
- **Flags for `main.go`**: `-config config/config.yaml -roles config/roles.yaml -env .env -soul config/soul.md -skills config/skills.yaml`.

## Commands

See `Makefile` (`make help` lists all targets). Key targets: `make run` (build web + run server), `make backend-test`, `make test-test`, `make lint`, `make up`/`down` (docker compose), `make migrate`. The Makefile recipes are Unix-shell (Git Bash) syntax — `make` is not installed on some Windows hosts; there run `.\dist.ps1` (= `make dist`) in PowerShell, then `.\install.ps1` to copy `dist/` into a chosen install dir and set user env `BMA_HOME`.

## 桌面版打包与更新（2026-10-30；2026-11-14 自带运行时 + 正式安装包；2026-11-16 完全自包含）

**商业桌面应用的常规形态**：安装包（Inno Setup，per-user）+ **自带运行时**（目标机免装 Docker、免装 Node、免装任何外部依赖）+ 版本化程序目录 + 用户数据在 `%LOCALAPPDATA%`。

**自包含边界（2026-11-16 定型）**：安装包内含 PostgreSQL+pgvector、Redis、Node、三个本地 MCP 桥（生图生视频 / Playwright+Chromium / 真机 GUI 直控），**镜像与容器不进包**（镜像 GB 级），原生产物能力（Gemini 生图、本地裁剪遮罩、方舟视频等上游特有形状）仍需装 Docker 后用 `bma-app.ps1 media` 切回。

**主交付物是 setup.exe（2026-11-16 定型）**：用户拿到的只有一个 exe，双击后的体验与其他商业软件一致 —— **选安装位置 → 选模型服务商 → 填 API Key → 安装 → 自动开窗口**。`bma-app.ps1 install` 只是开发机自用/排障路径，不作为对外分发方式。
- 向导页（`installer/blockmemoryagent.iss`）：目录页（`DisableDirPage=no` 保留）+「接入配置」（`CreateInputOptionPage` 选服务商：Anthropic / DeepSeek / OpenAI / 火山方舟 / 自定义）+「填入 API Key」（`CreateInputQueryPage` 四项：模型 Key / 模型地址 / 嵌入地址 / 嵌入 Key）。选服务商 → 地址自动预填；升级重装时 `HasExistingKey` 判定已配过就跳过这两页，不打扰用户。
- **为什么向导不直接写 .env**：Inno Setup 6 **没有 UTF-8 文件 API**（实测 `SaveStringToUTF8File` 不存在，`SaveStringToFile` 按 ANSI 写），而 `.env` 含中文注释，ANSI 写会毁掉它。所以向导只落一份**纯 ASCII** 的 `config\install-seed.json`，首启时由 `BMA-Desktop.exe`（`backend/cmd/desktop/seed.go` → `applyInstallSeed`）合并进 `.env`：只覆盖非空项、保留无关配置与中文注释、成功后删除种子。
- **`{app}` 常量不能在 `InitializeWizard` 里用**（用户尚未走完目录页）——读 `.env` 预填必须在 `CurPageChanged` 里做，否则安装器直接 `Runtime error: An attempt was made to expand the "app" constant before it was initialized` 崩掉。
- `installer/build-installer.ps1`：编译安装包 → `dist\installer\BlockMemoryAgent-Setup-<版本>.exe`（含 Chromium 后约 195MB，LZMA2，编译约 160~230 秒）。

- `installer/fetch-runtime.ps1`：下载运行时源包到 `dist\runtime-cache\`（PG 16 免安装版 EDB zip / pgvector 0.8.7 Windows 预编译包 / Redis 5.0.14.1 for Windows / **Node v24.22.3 win-x64** / WebView2 引导程序）。源包**不进 git**。**PG16 的 Windows 二进制只有 EDB 一个源**（国内镜像站都没有），直连常被限速 → 下载器**默认单连接**（`-Chunks` 可调并行），带**断点续传 + 实时速度**，并支持**代理**（`-Proxy` 或 `HTTPS_PROXY`/`HTTP_PROXY`/`ALL_PROXY` 环境变量；.NET 的 HttpClient 不认这些环境变量，脚本里显式转 `WebProxy`）。`bma-app.ps1 -Proxy <url>` 会把代理写进环境变量，**npm / playwright 浏览器 / go 拉模块 / 运行时源包全走它**。目标机不需要下载：setup.exe 里已含全部运行时。**四个源包缺一不可**（`Test-RuntimeAvailable` 会校验）——尤其 Node：三个本地 MCP 桥全靠它跑。
- `installer/blockmemoryagent.iss`：per-user 安装到 `%LOCALAPPDATA%\Programs\BlockMemoryAgent`；铺程序 + `runtime\` + `docker\`；`config\` 与 `.env` **仅在缺失时种子化**（升级绝不覆盖）；开始菜单/桌面快捷方式 + 卸载项；目标机缺 WebView2 时静默补装；卸载前调 `BMA-Desktop.exe --stop` 停后端与内置运行时（用户数据默认保留）。**升级语义**：① 覆盖文件前先 `BMA-Desktop.exe --stop`（否则被占用的 exe 拷不进去）；② `runtime\` 按载荷指纹（`.payload-id`）判定，没变就跳过重铺 300MB；③ 版本指针保留 `previous`（可 `bma-app.ps1 rollback`）；④ 旧版本目录只留当前 + 上一版。
- **快捷方式创建纪律（2026-11-17 修）**：`bma-app.ps1` 的 `Get-DesktopDirs` / `Get-StartMenuDirs` 探测候选目录时**禁用 `Test-Path`**——遇到无权访问的目录（典型是别的账号的 `C:\Users\X\Desktop`）它会写一条 error record，而脚本顶层 `$ErrorActionPreference='Stop'` 把它升级成**终止错误**，2026-11-16 实证：`C:\Users\WsiAccount\Desktop` 读不了 → `shortcuts` 只报一句「创建快捷方式失败」，桌面/开始菜单/安装目录三处入口**一处没建**。改用 `[System.IO.Directory]::Exists`（无权只返回 False，不抛错）。另：目录探测整段放在 `New-AppShortcuts` 外层 try **之前** + 每个候选单独 try/catch（探测失败不许拖累其余入口）；ProgramData 开始菜单**仅提权时**才进候选（非提权必被拒，否则每次安装都刷一条 ×）；**桌面入口用短名 `BMA.lnk`**（`BlockMemoryAgent` 在桌面标签处会被截成 `BlockMe…`，用户因此“认不出自己的应用”），开始菜单与安装目录仍用全名。
- **自带运行时管理**（`backend/cmd/desktop/runtime.go`）：外壳把包内 `runtime\postgres`（PG 16 + `share\extension\vector.control` + `lib\vector.dll`）与 `runtime\redis` 当**子进程**拉起（Postgres.app 式）——首次 `initdb` → 起 PG（pg_ctl）→ 建库 + `CREATE EXTENSION vector` → 起 Redis；数据目录 `%LOCALAPPDATA%\BlockMemoryAgent\data\{pg,redis}`；实例口令/端口记在 `%LOCALAPPDATA%\BlockMemoryAgent\instance.json`（**跟数据走**，换安装目录不换口令）；生效的 DSN/Redis 地址写回安装目录 `.env` 给后端连。端口默认 55432/56380（与开发实例的 5432/6380 隔离）。
- **依赖自举优先级**：`ensureAllDeps` → 安装包带 `runtime\` 就用自带运行时（免 Docker），否则回退 Docker 路径（`deps.go`：拉起 Docker Desktop + compose up）。`.env` 里显式配了**远程** PG/Redis 时不接管。
- `bma-app.ps1 migrate-data -Target <安装目录> -FromDsn <源库 DSN>`：把别处的数据（典型是开发实例的 Docker PG）搬进自带实例（pg_dump/pg_restore，包内自带）。
- `bma-app.ps1 pack [-NoRuntime]`：`runtime\` 载荷自动进包（裁剪后约 600MB：PG 裁掉 include/doc/静态库，加 Node + 媒体桥 + Playwright/Chromium）；载荷写 `.payload-id`（配方号 + 文件清单指纹）→ 更新时据此判定"运行时没变就不重铺"。**缺运行时源包（`dist\runtime-cache` 没跑过 `installer\fetch-runtime.ps1`）时直接报错**（不 warn）——不带运行时的包装出来跑不起来（后端严格启动，连不上 PG/Redis 就退），早失败好过装完才发现；确只要纯程序包时显式 `-NoRuntime`。
- **模型注册表与首启配置（2026-11-18 重做；2026-12-20 落库）**：首启向导**整页删除**（`backend/cmd/desktop/wizard.go` 已删，改为 `models_seed.go`）——启动不再拦截任何配置页、不再把火山 Key 写进 `.env`，直接进 UI。**模型条目、角色绑定与备胎链现在以 PostgreSQL 为唯一权威**（`model_entries` / `model_role_bindings` / `model_registry_meta`，migration 033），页面新增/编辑/删除立即落库；`config/models.json` 只在**升级后第一次启动**导入一次（导入成功写 `legacy_imported` 标记），之后文件不再被读写，保留只为不删用户数据。包内 `config-templates\models.json` 仍是空模板，仅给旧路径兼容。自动选用规则不变：**注册表只有一条模型 → 未绑定/引用不到条目的角色自动用它（meta 优先）；非 meta 角色未设置模型 → 跟随 meta（连接参数跟 meta，行为参数取自己）；新增模型时若 meta 尚无可用模型 → 自动绑定 meta**。模型条目里的 `${ENV}` 原文可落库，`applyModelEntry` 构造客户端前展开，避免把解析后的明文 Key 写回。删除 `DELETE /api/models/:id`：**Agent 实例覆盖**是硬引用（409 + used_by）；**角色主绑定 / Bot 独立 model_id 都是软引用**——角色主绑定由 `detachRoleBindings` 自动重绑到备胎或另一条模型，Bot 经 `SetModelDetachHook` 写成 `bot.ModelAuto`（`__auto__`，等价跟随 domain），写库 + 同步合成角色后再删；**备胎链自动摘除**；`roles.yaml model_ref` 只告警不阻塞（`resolveConfig` 打包了“缺失 model_ref 视为未设置、自动跟随”的降级）；**最后一条模型用 `ErrLastModel` 拒绝（409）**，避免删空。**不要用空串表示自动**：`bot.Seed.FillBotGaps` 会把空 `model_id` 当旧行缺字段回填出厂模型，重启会把已删模型复活。模型页（`/models`）只暴露「模型清单 + Bot 分配」：**不再有角色绑定/可切换角色/备胎角色 UI**；role_bindings 仍在数据层给路由/domain 解析，但不在界面出现。
- **模型配置与降级（2026-12-19）**：独立页面 `/models`（系统分组）= 模型清单（`POST /api/models/test` 单次测试 + 错误分类/hint）+ Bot 分配（`PUT /api/bots/:id/model`，只改 model/thinking，不重校验历史工具目录；角色绑定/备胎链不再有页面 UI，保留为内部数据）；**Bot 的 model_id 是合成角色 ModelConfig.ModelRef，启动与每次保存都要 `RegisterDynamicModelConfig` 到工厂并失效缓存**——漏了就是“页面切换成功、Worker 仍跑旧模型”）。备胎链 `role_bindings[].fallback` 最多 3 个，由 `POST /api/models/fallback` 保存，**不探测主模型**（主模型已坏时也能配降级）。`RegistryStore.SetBinding` 换主模型**保留** fallback（新主模型若在链里自动摘掉）；`SetBindingWithFallback` 才显式替换/清空。降级对顶层会话（`fallbackObserver`）和 Worker/子 Agent（`Dispatcher` 可选接口 `AgentModelFallbackProvider` → `ForwardLiveEvent`）都生效；动态角色（`bot_xxx`）继承 domain 的备胎，固定角色不自动继承。会话级「本会话模型」与 `set_agent_model` 实例级覆盖是用户显式选择，**不走角色备胎**；Bot 显式 `model_id` 是合成角色的 `model_ref`，动态角色会继承 domain 的备胎。降级事件 `type=system + kind=model_fallback`（detail 带 role/from/to/attempt/error/error_kind），前端 `eventStyles` 已映射。模型删除 `DELETE /api/models/:id`（2026-12-20；2026-12-22 调整）：只剩 Agent 实例覆盖是硬引用（409 + `used_by`）；角色主绑定自动重绑到备胎/另一条模型，Bot 独立 `model_id` 自动写成 `__auto__`（跟随 domain，占位防播种回填）并同步运行时角色；最后一条模型拒绝删除。备胎链自动摘除，`roles.yaml model_ref` 只告警不阻塞；模型/绑定落 PostgreSQL，`models.json` 仅首启一次性导入。模型页只保留「模型清单 + Bot 分配」，角色绑定属内部数据，不再出现在界面。已知边界：主模型每次仍先试，没有冷却/熔断。
- **自动更新**（`backend/cmd/desktop/update.go`）：更新地址写在 `.env` 的 `BMA_UPDATE_URL`（指向一个 JSON：`version`/`url`/`sha256`/`notes`）。启动后后台检查一次 + 托盘「检查更新」；有新版则询问 → 下载 → 校验 sha256 → 静默运行安装包（安装器用 Restart Manager 关掉旧进程）→ 退出旧版。没配 `BMA_UPDATE_URL` 就不检查、不打扰。清单由 `bma-app.ps1 publish -BaseUrl <地址>` 生成（`dist\installer\latest.json`）。
- **本地插件栈（免 Docker / 免系统 Node）**：桌面版把三个"依赖外部运行时"的插件改成本地 stdio——打包时 `plugins.yaml` 的对应段被改写（`${BMA_NODE_EXE}` / `${BMA_MEDIA_BRIDGE}` / `${BMA_UI_PREVIEW_MCP}` / `${BMA_COMPUTER_USE_MCP}` / `${BMA_PLAYWRIGHT_BROWSERS}` 五个**整串**占位符，由外壳注入环境变量；配置插值只认整串 `${VAR}`，不能嵌在路径中间）：
  - `ui_design` → 随包 Node 起桥，上游是原生 `mediaservice.exe`（127.0.0.1:7456）；
  - `ui_preview` → 随包 Node 起 `@playwright/mcp`，**Chromium 也在包内**（`PLAYWRIGHT_BROWSERS_PATH` 指过去，离线可用）；
  - `host_computer_use` → 随包 Node 起 `@zavora-ai/computer-use-mcp`（原先走 `npx`，要系统 Node + npm 源）。
  安装时 `config\plugins.yaml` **仅在用户没改过**（与随包副本逐字节一致）才随版本更新，改过就保留并告警。
- **Docker 缺失时的降级纪律（2026-11-16）**：插件要 Docker 而引擎没起时，**启用路径最多尝试拉起 Docker Desktop 1 次（45 秒内）**，仍失败则该插件降级（能力缺失，不阻断启动）；断线后的重连循环探测到引擎不可用就**停止重连**（此前每 30 秒刷一条，实测刷了 26 分钟）。用户可在**插件页点「启动 Docker」**重新拉起（`POST /api/plugins/docker/start` → `plugins.EnsureDockerEngine(ctx, 3)`，3 次尝试 + 自动重载插件）。自包含模式（安装包带 runtime）下桌面外壳**完全不碰 Docker**（媒体走原生服务）。
- **媒体能力边界**：原生媒体服务只做纯文本生成（t2i/t2v）与 OpenAI 兼容的参考图通道（`/images/generations` + `image` 字段 data URL）；本地编辑（crop/遮罩）、Gemini 生图、方舟视频等上游特有形状仍需容器 daemon（装 Docker 后 `bma-app.ps1 media` 可切回）。

### 打包工具（bma-app.ps1）

`bma-app.ps1`（仓库根，UTF-8 BOM）把仓库打成"版本化 + 可回滚"的桌面应用包，**只带程序、配置模板与自带运行时，绝不带仓库本地运行时数据**。

**日常只有三个动作（装 / 更新 / 回退都在这一个脚本里）**：

- `.\bma-app.ps1 install -Target <安装目录> [-SkipWeb]` —— **装 / 更新一条命令**（不传 `-From` 就地构建再装）。自动完成"构建 → 切版本目录 → 铺运行时（按 `.payload-id` 指纹，没变不重拷 600MB）→ 只补缺用户数据 → 改版本指针 → 清旧版本 → 起后端 → 校验 `/api/health` 的 `build.version`（失败自动回滚上一版）→ 重启原本开着的桌面外壳（`-NoShell` 跳过）"。**新机器上首次跑会自动下载运行时源包**（PG16/pgvector/Redis，约 300MB，`-NoFetch` 可关）。
- `.\bma-app.ps1 install -From <包>` —— 装现成的：目录 / zip / **Inno 安装包 exe**（exe 走静默 `/VERYSILENT /DIR=<目标>`，装完起服务并校验健康）。
- `.\bma-app.ps1 rollback -Target <安装目录>` —— 回退到上一版（切版本指针 + 重启；指针的 previous 与新版本互换，可再前进）。
- `.\bma-app.ps1 status -Target <安装目录> [-Json]` —— 版本 / 运行态 / 健康（`-Json` 给外部调用方机器可读）。

**分发（给别人装）**：

- `.\bma-app.ps1 dist [-SkipWeb]` —— 打包 + 编译 Inno 安装包 → `dist\installer\BlockMemoryAgent-Setup-<版本>.exe`（约 195MB，自包含）。目标机双击即装，零外部依赖。
- `.\bma-app.ps1 publish -BaseUrl <地址> [-Notes <说明>]` —— 生成自动更新清单 `dist\installer\latest.json`（version/url/sha256/notes）；把安装包与该 JSON 传到该地址，再在安装目录 `.env` 写 `BMA_UPDATE_URL=<地址>/latest.json` 即启用自动更新。

**进阶（少用）**：`pack`（只打包）、`start|stop|restart`、`media -Target <dir>`（切回容器媒体栈，需 Docker）、`migrate-data`（搬数据）。

- **禁运清单**（打包硬剔除 + 拒绝安装侧污染）：`config/models.json`、`config/user_profile.md`、`config/skills_learned/`、`.env`、`workspace/`、`logs/`、`plugins.installed.yaml`；包内文本命中疑似真实 key 直接拒包。
- **用户数据只补缺不覆盖**：`.env` / `config\*` / `workspace` / `logs` 在安装与升级中一律不动；唯一例外是 `config\plugins.yaml`——随包版本被改写过（容器→本地 stdio），"用户没改过"（与 `plugins.yaml.packaged` 逐字节一致）才随版本更新，改过就保留并告警。
- 启动器 `tools/app/{launch.ps1,BMA.cmd,BMA.vbs}`：读指针 → 健康检查单实例 → **自举依赖（`BMA-Desktop.exe --ensure-deps`，见下）** → 生成 `app\run.cmd`（设 BMA_HOME + 日志重定向）→ **ShellExecute 拉起**（不能用 `-NoNewWindow`：子进程会继承调用方 stdout 管道，`& powershell -File launch.ps1` 永不返回）→ 等健康 → 写 `app/runtime.json` → 开浏览器。
- **桌面外壳 `BMA-Desktop.exe`**（`backend/cmd/desktop`，go-webview2 + 系统 WebView2 Runtime，CGO 关闭可编、`-H=windowsgui` 无控制台）：安装到安装目录根、快捷方式指向它。行为 = 读版本指针/端口 → 健康检查 → 必要时拉起后端 → **原生 WebView2 窗口**渲染 UI（不再落到浏览器）；WebView2 缺失才退回 Edge/Chrome 的 `--app` 无边框窗口。
- **依赖自举（2026-11-14，`backend/cmd/desktop/deps.go`）**：后端严格启动，PG/Redis 连不上直接退；所以外壳在起后端前负责把依赖拉起来——探测（真实驱动 ping，能区分「库没起」与「账号/库名不对」）→ 引擎不可用则拉起 Docker Desktop 并等就绪 → `compose up -d postgres redis` → 等就绪。包内自带 `docker/docker-compose.yml` 与 4 个媒体构建上下文（**与开发实例同项目同卷**：数据不丢、端口不冲突）。失败给可读原因+建议，错误页带「重试」按钮；后端早退立即判失败并显示日志尾（旧版闷等 90 秒）。媒体栈（open_design/minimax-media/插件镜像）**后台**准备，失败只落 `logs\media_setup_*.log`。`--ensure-deps [--deps-out f.json]` 为 CLI 模式，供 launch.ps1 与外部调用方复用（结果写 `app\deps.json`）。
- **托盘与退出语义（`tray.go`，energye/systray 纯 Go + `RunWithExternalLoop`）**：点窗口 X = **隐藏到托盘**（子类化 WndProc 拦截 `WM_CLOSE`），后端继续跑；左键托盘=唤回窗口，右键菜单 `打开主窗口 / 在浏览器中打开 / 退出（停止后台）`；只有托盘「退出」才 `stopBackend`（Toolhelp32 按 **安装目录路径** 精确匹配 `bma-server.exe`，不误杀开发实例）并退出。单实例靠按安装目录命名的互斥体：再次双击快捷方式只会唤回已隐藏的窗口。新图标的 Windows 11 默认落在任务栏「^」溢出区，需用户拖出常驻。
- 图标 `assets/icon.{ico,png}` 由 `tools/make-icon.ps1` 生成（深蓝圆角底 + 3×3 记忆方块 + 中心琥珀高亮；16~256 共 7 尺寸 PNG-in-ICO）；exe 资源经 `backend/cmd/desktop/rsrc.syso`（rsrc 生成，已 gitignore，pack 时按需重建）注入，窗口/任务栏/快捷方式图标取自 `app\icon.ico`。
- 后端 `GET /api/health` 新增 `build`（version/commit/built_at/go）、`pid`、`uptime_sec`——更新脚本据此确认"跑的是不是新版本"（2026-10-30 事故：旧进程占端口、新进程 bind 失败退出，健康检查却仍 200）。
- 全新装机需自行填 `.env` 凭据（模板占位符会被严格启动拒绝：embed 401）；`install` 只补缺失配置并自动生成 `BMA_API_TOKEN`（占位符 `change-me*` 视为未设）。**`REDIS_PASSWORD` 必须与 compose 的 `requirepass` 一致（`.env.example` 已是 `blockmemory_dev`）**——空口令会撞 NOAUTH。

## SuperAgent 架构（S1–S7 已实施，2026-12-06）

**用户入口 = 路由（Router），Worker = 干活的人，群 = 协作房间**。完整实施记录见
`doc/计划_SuperAgent实施计划.md` §13–§15。日常改动需知的稳定语义：

- **任务可以没有工作目录**（`ticket.work_dir` 空是合法状态，典型「监听某个微信群消息」）。
  空目录时派发侧注入 `tool.WithNoWorkDir`，`Registry.Dispatch` 用黑名单
  （`noWorkDirBlockedTools`：解析路径 + 起子进程两类）拒掉一切碰文件的工具。
  **绝不让它回落进程 cwd** —— `WithWorkDir(ctx,"")` 是 no-op，`workDirOf` 会回落，
  这个组合就是"监听任务悄悄在程序目录堆文件"的来源。
- **Worker 专用区**：`agent.workers_root`（默认 `workers`，相对 BMA_HOME，**空值回落
  `<BMA_HOME>/workers` 而不是 cwd**）。需要落盘时 `create_worker` 按
  `<workers_root>/<bot_id>/<project_slug>` 建目录，slug 白名单校验（禁 `..`/盘符/分隔符）。
  登记在 `worker_dirs`（唯一键 `(owner,bot_id,project_key)`，幂等）。
- **Worker 长驻**（`agent.worker_hot_resident`，默认 false）：开启后槽键 =
  `(bot_id, project_key)`，同一 Worker 在同一项目上复用同一 Agent 实例。无目录任务
  用 `∅` 占位（**不能是空串**——那会被当成"没设"而丢掉长驻）。
  槽键语义是"按这个键新建或命中"，**不是** `reuse_agent_id` 的"唤醒已存在的槽"
  （Worker 首次派活时槽必然不存在）。查槽走全局索引 `domainPool.slotByID`，不限会话。
- **路由工具面 16 个**（`RouterTools`）：工单 8 + 造人 1 + 建群 1 + 回话 1 + 查询/消息 5。
  **没有一个能执行**。三个"不干活"的：`create_worker` 建名册行与空目录、
  `create_group` 建房间、`report_to_user` 只说一句话。
- **`report_to_user` 是路由对用户说话的唯一出口**。`brief` ≤120 runes 且**超长报错
  不截断**（截断产出半句话，而模型看到"成功了"就不再改）。它进 assistant 角色 +
  `kind=router_reply` 事件，detail `{brief,tone,ticket_id}` → 前端渲染报告卡。
- **主界面只显示路由一句话 + 报告卡**：`ticket_result` / `router_reply` 进
  `Turn.reports`（渲染成 `ReportCard`），**不进 narrations**。Worker 完整报告在
  Worker 页（`/workers/detail?bot=&ticket=`，复用 `TicketDetail`）。
- **同群 Worker 互通**（`WithWorkerGroupPeers` → `store.SharedGroupAgentPeers`）：
  Worker 之间没有父子关系，旧层级矩阵对它们拿不到目标。可见性 = 同群 ∪ 层级，
  **同群查询返回空必须退回层级规则，不能退化成"不限"**。
  `send_message` 已加回 Bot 工具面（放开工具不等于放开权限）。
- **常驻任务**（`tickets.ticket_kind = once|resident`）：不挂完成回调、**不进
  pending_acceptance**（`done`/`unverified`/`cancelled` 一律保持 running）、重启自恢复
  （对账的**例外**，幂等键 `(ticket_id,attempt_no)`）、只能显式 `/stop`
  （`running → stopped`）、**不设超时自动停**。
- **`stopped` 状态新增后必须同步四处**：`Valid` / `IsTerminal` / **`IsActive`** /
  `transitions`。`IsActive` 漏改最隐蔽——停止的任务继续占 `max_parallel`，
  那个 Bot 再也派不进新单且无任何报错。
- **群目录不再是写边界**（S7）：可在群外建单（协作场景里几个 Worker 各有各的项目目录）。
  保留的只有"未指定目录时按群目录补"。
- **`/api/groups/ensure` 已删除**（S7）：路由是入口，群由 `create_group` 按需拉。
  `/supervisor` 保留为重定向别名（老书签）。
- **会话 kind**：`router_home`（路由入口，**不需要 group_id**）/ `superagent_home`
  （存量别名，建会话时归一）。判 `resolveGearMetaRole` 按 **kind** 不按 groupID ——
  2026-12-04 那次用 groupID 收窄在群聊架构下是对的，新架构下必须跟 kind 走。
  **HTTP 层（`session_http.go`）与内核要同步改**：只改内核不改 HTTP，前端提交恒 400。
- 新 migration：`030_worker_dirs`、`031_ticket_kind`、`032_router_home_kind`。
  新配置：`agent.workers_root`、`agent.worker_hot_resident`。

## Documentation Map

- **`doc/技术逻辑/`** - **代码级权威实现说明**（16 章，按子系统还原；正文基于 2026-09-16 快照，**2026-10-19 ~ 10-23 的增量见 `00-总览与阅读指引.md` §0.8 索引**）。行号仅供定位，以函数名/符号名为准。
- **`doc/项目说明.md`** - 历史快照（2026-09-08 的实现导览）：目录结构、代码阅读顺序、关键设计决策仍可参考，但包结构/机制多处已与代码脱节；与 `doc/技术逻辑/` 冲突时以后者为准。
- **`doc/变更.md`** - 逐任务的背景/改动/验证/运维记录（新增行为与事故复盘的一手来源）。
- **`doc/设计文档_插件范式.md`** - plugin system design (hot-pluggable MCP/bundle plugins), implemented per `backend/internal/plugins/`.
- **`doc/TODO.md`** - progress tracking and open items.
- **`doc/设计文档_v3.md`** - vision doc, top carries status note acknowledging divergence from code.
- **`doc/扩展设计_Agent工作流平台.md`** - future-vision doc (workflow platform), not current code.
- **`docs/superpowers/plans/dependency-rules.md`** - full package dependency rules and verification commands.
- **`评测文档真伪核查报告.md`** + **`上下文工程改进点.md`** - prompt engineering audit reports.

## Package Layering (quick reference)

Bottom up: `pkg/*` -> infrastructure (`store`/`memory`/`model`/`logger`/`embed`/`config`/...) -> runtime components (`dag`/`skill`/`soul`/`watchdog`/`board`/`mailbox`/`cmdqueue`) -> `runtime` aggregator -> `domain/*` (`tool`/`role`/`memory`/`subagent`/`verifyloop`/`assembly`) -> `plugins/*` (hot-pluggable plugin system: `plugins` manager + `plugins/mcpbridge` + `plugins/bundle`) -> `agent` facade -> `bootstrap` -> adapters (`server`/`testserver`/`cmd/*`/`main.go`/`test/*`).

Key rules: `pkg/*` must not import `internal/*`; infrastructure must not import `domain/*`/`runtime`/`server`/`agent`; `domain/*` must not import `server`/`agent`; adapters consume via `agent.Agent` + `bootstrap`. Full rules in `docs/superpowers/plans/dependency-rules.md`.

## Tests

- Per-package `_test.go` exist for `agent`, `board`, `mailbox`, `skill`, `soul`, `config`, `model`, `logger`, `domain/tool`, `domain/role`, `domain/memory`, `domain/subagent`, `server`, `bootstrap`, `store`, `retriever`, `plugins` - run when touching those packages. (History: `watchdog`/`memory`/`graph`/`runtime` packages were deleted in the ReAct refactor.)
- **`test/` 模块已重建**（2026-09-24 复核，37 个 `_test.go`）：`test/coding`（编程场景）/ `test/api`（HTTP 端点）/ `fixtures`（共享基建），31 文件带 `//go:build integration` 标签，跑法 `cd test && GOTOOLCHAIN=local go test ./...`（纯单测）或 `-tags integration ./...`（需 PG+Redis，fixtures 经 `docker/docker-compose.test.yml` 起共享容器：隔离端口 PG 55432 / Redis 56380 — never the dev instance 5432/6380，VECTOR(1024)，每包独立库）。eval 套件仍以 build tag `eval` 对真实 LLM 跑（花费 credits；knobs `EVAL_FILTER`/`EVAL_RUNS`/`JUDGE_*`）。`.github/workflows/ci.yml` 的 nightly PG+Redis job 待挂回。

## 纯净循环多 Bot（fresh-episode loop，2026-12-25）

- **开关**：`POST /api/sessions` 传 `fresh_loop: true`（强制 `router_home` 顶层 + `nonInteractive`），或 `POST /api/sessions/:id/fresh-loop`；存 `session_history.meta_memory.fresh_loop`（零迁移），重启恢复。只对开启该模式的会话生效，普通会话零行为变化。
- **硬约束（代码门，不靠提示词）**：`create_worker` 禁传 `bot_id`、禁同名复用、统一共享项目目录、tools 留空用 `bot.DefaultTools()`、默认 `__auto__` + `thinking=medium`；`list_bots` 只列本循环新建且未接过单的 Bot（内置 Bot 不暴露）；`assign_ticket` 串行（同时只跑 1 张纯净单）+ `freshBotAssignable` 拒绝任何曾接单的 Bot（含 failed/done）。
- **用完即退役**：工单交付回调尾部 `TicketFinishHook` 立即把 Bot `bots` 行归档（底账不物理删）+ `roster.Remove` + `roleRegistry.Unregister` + `UnregisterDynamicModelConfig` + `CleanupFinishedWorker`（邮箱/Redis 消息热层/实例内存表/Pipeline 内存缓存）；PG 审计底账不删。
- **记忆隔离**：派发带 `tool.WithFreshLoopWorker(true)`，`runSubAgentOnce` 关闭共享前缀/技能与块记忆召回/兄弟 uptake/项目偏好/技能块，禁热驻槽；盘上代码和 `HANDOFF.md` 是轮间唯一接力载体。保留单实例 `MemoryPipeline` 压缩（关掉它会让 80 轮涨到 7 万 token）。
- **工具**：`review_ticket`（`pending_acceptance→done/ready`，退回写修改意见进 goal，开发单有验收单在跑时禁提前 `pass=true`）、`retire_worker`、`finish_loop`（有未闭环工单拒绝，完成后置 `finished` 停止循环推进）；三工具都在 `RouterTools` 与 `roles.yaml`（19 个），普通会话调用恒拒。`create_ticket(purpose="acceptance")` 建独立验收单，交付自动 `done` 不触发再验收套娃，验收员只读核验代码、可写报告与测试脚本。
- **自愈**：15s 循环看门狗（`bootstrap/fresh_loop.go`）只在没有任何在跑工单且未 finish 时 `WakeFreshLoop`（支持从重启 `error`/`paused`/`completed` 唤醒）；孤儿单（attempt 启动 >90s 且 agentID 不在内存）自动判 `failed`、退役 Bot 后交路由重摇。

## SuperAgent 派工硬约束（2026-12-07，`ac26638`）

死循环事故沉淀出三条写代码时必须守的规矩（当时四环相扣：预检在后、脏 Bot 落库、失败分类错、前端无退出条件）：

- **预检必须在任何状态写入之前**：`assign_ticket` 的 `BotDispatchable`（`bot:<id>` 是否在角色注册表）先于 `UpdateTicketFields` / `Transition`。一次注定失败的派发不该把工单推成 `assigned→failed`——那会让模型只能 `reroll` 重来。
- **凡「先落库再校验」先问：校验失败时库被污染了吗**：`BotCreate`（`bootstrap/superagent_wire.go`）必须先 `spec.RoleFor(base, catalog)` 合成角色（它才是校验「tools 每个名字真实存在」的地方），成功后才 `UpsertBot` + `roster.Put` + `Register`。否则 `create_worker` 会造出**引用不存在工具名**（`SearchWeb`/`http_get`/`web_search`）的脏 Bot，落进名册后 `assign` 恒报 `unknown role`。
- **失败分类只收「改参数能修好」的错**：`validation_rejected` 计入连续拒绝计数，5 次触发 `tool.ErrLoopExit` **强退整个任务**。能力缺失 / 角色缺失 / 环境问题一律 `execution_failed`，文案里写清「不要 reroll」并给出可行出路（列出真正能派工的 Bot）。
- **前端「还在跑」的默认分支必须有退出条件**：`RouterTurn.vue` 的 `failed`（会话 `error` 且本轮无 `router_reply`/`ticket_result`/`clarify`）**必须排在 `inFlight` 之前**——失败的任务一定有过 `tool_call`，否则 `inFlight` 恒 true、失败卡永不显示，用户看到的就是「正在安排…」永不结束。路由页另有 5s 状态兜底轮询（SSE 被强退时可能不带 `finalStatus`）。
- 相关测试：`TestAssignTicket_PreflightDoesNotDirtyTicket`、`TestDispatchFailResult_UnknownRoleIsNotRetryable`；逐项复盘见 `doc/变更.md` 2026-12-07（五）。

## 异步回执与能力缺口（2026-12-07，`eb1120c` / `d0c1173`）

- **回执的判据是「该告诉谁」，不是「有没有群」**：`Executor.noticeFor` 曾要求 `tk.GroupID != ""`，而单 Worker 任务不建群 → 完成回执**从未送达路由**，页面永远停在「已派 X 了，它正在做」。现在只要 `tk.SessionID` 非空就投，群只是回执的一种场景。
- **投递 ≠ 有人处理**：回执写进会话只是「躺在那里的事实」，路由那一轮早已 `completed`，没人读也不会说话。`bootstrap/superagent_wire.go` 的 `Outbox.Deliver` 包装里 `svc.WakeSuspended` 唤醒（它只翻 `AwaitingChild` 与 `Completed&&isRouterSession`，对 `running`/`awaiting_clarify` 返回 false，不打断在跑的一轮）。
- **能力缺口必须往上送，不能由 Worker 自己下结论**：`send_message` 是 Worker 的必备工具（`defaultTools` + `create_worker` 强制注入 `ensureTool`）；碰到了就 `escalate` 给 `bot_router`，路由按缺口分流（调教 / 换人或造人 / 问用户 / 告知代价）。涉及用户自身信息或取舍的才 `ask_user`，纯执行策略的自己定。
- **`completed` 会话要可恢复**：设计稿 C 屏的完成轮里有报告卡 + 验收按钮，`restoreSession` 若把 completed 排除，刷新一下刚交付的成果就消失，那张单永远进不了验收流程。
- **卡片是摘要不是搬运**：`reportBody` 剥结论行/元信息行/代码围栏/节标题，再剥行内 Markdown，封顶 4 行 × 70 字；`reportBrief` 出口同样过 `stripInlineMarkdown`（气泡是纯文本）。
- 路由提示词【输出】是**硬要求**：派完当轮就 `report_to_user` 说「派给『X』了，它正在做」，不能等回执。

## Agent 编排页

会话页第三个主视图 `?view=orch`（选中态 `?agent=<inst_id>`，可分享/刷新恢复）：左树图（自绘 SVG tidy 布局，零图库）+ 右单 Agent 对话面板。设计/计划：`docs/superpowers/specs/2026-09-11-agent-orch-board-design.md` + `docs/superpowers/plans/2026-09-11-agent-orch-board.md`。

- 新端点：`GET /api/sessions/{id}/agents/{aid}/messages?before_seq&after_seq&limit`（完整消息历史 + mailbox 留痕）、`POST /api/sessions/{id}/agents/{aid}/message`（用户直连）。
- 用户直连状态机（`ReactService.MessageAgent` → `subagent.Dispatcher`）：`running + activity_kind=child_wait` 经 `InjectUserMessage` 投邮件并 poke 唤醒；终态（done/failed/cancelled/delivered-unverified）经 `Tree.Reopen` + `ReviveWithMessage` 同 ID 重跑（种子=原任务+上轮结果+用户消息，父收「复活返工」通知）；`running` 其他（TODO #14 T8 排队语义）→ 同样走 `InjectUserMessage` 邮箱注入并回 200 {queued}（主循环每次 generate 前 drain，下一 LLM 轮次生效；注入失败才回 409 `ErrAgentBusy`）；paused/idle/meta/未接线 → 409 `ErrAgentNotDirectable`。
- 观测写入一律 best-effort：消息逐条热写 Redis（`sess:{sid}:agent:{aid}:msgs`，TTL 24h、cap 500）+ 子 Agent 终态全量落 PG `agent_messages`；mailbox 发送留痕双写 `agent_events`（type=mailbox）；`child_wait` 是纯展示态活动 kind（只换 lastKind，不刷 lastTS、不冒泡）。Redis 不可用时写侧跳过、读侧回退 PG，端点不报错。

## 媒体产出与预览（对话栏）

- **媒体冒烟与动画验收（2026-10-24）**：`docker/media-smoke.mjs` 通过**真实 stdio MCP 桥**跑免费层（默认 7 项：能力拒绝/provider 未配置/审批门/换图失效/零上游产物），`--live --yes-spend` 才调上游（花钱）；桥代码改动后必须先 `docker build -t bma/open-design-mcp:local docker/open-design-mcp` 再跑。动画侧验收脚本在项目技能 `.bma/skills/quadruped-beast-gait/`：`gen_frame_plan.py --stage=keyframe|inbetween`（关键姿态由相位表算，不让模型手写 16 段）、`calibrate_character.py`（每角色髋带/腿 ROI，`--preview` 人眼确认，未确认 ⇒ `NEEDS_CALIBRATION`）、`motion_audit.py`（动作专项六项，含循环边离群与游戏尺寸可读性）。盲评协议见 `doc/评测_WorkBuddy同预算盲评模板.md`。
- **媒体阶段纪律与硬门（2026-10-24）**：`od_image_generate.stage`（asset|anchor|keyframe|inbetween）+ `od_media_approve`（anchor/keyframe，按产物内容 hash 记到 `<工作目录>/.bma/media/gates.json`）。未批准锚点时 keyframe/inbetween 与带首帧的运动视频**本地拒绝**（零额度）；换参考图（hash 变）旧批准自动失效。锚点必须单张，关键姿态先 2～4 张；资产审批提问固定题头「【资产审批·anchor|keyframe】」+ detail「产物：<路径>」，答复经 `answerClarify` 写入账本 `approval_anchor`/`approval_keyframe` 轴。
- **能力路由与对账（2026-10-24）**：`od_image_generate.operation`（t2i/subject_reference/image_edit/inpaint）+ `input_fidelity`/`negative_prompt`/`seed`/扩展画幅，全部按 `.env` 的 `IMAGE_CAPABILITIES`/`VIDEO_CAPABILITIES` 本地校验（经 plugins.yaml `${VAR:}` 插值进桥容器环境；daemon `/api/media/config` 会丢弃 capabilities，不能靠探测），未声明即 `capability_unsupported`，**绝不静默丢弃参数**；未声明时保守默认集不宣称 image_edit/inpaint。`od_video_generate.provider` **默认 auto**（按已配置通道路由），显式未配置 provider 本地拒绝 `provider_not_configured`。每个 task 落 `<工作目录>/.bma/media/<task_id>/{request,result}.json`（prompt/reference/raw/output hash + 真实像素尺寸，不含 key/base64）；**已删除 newest-file 兜底**——缺文件名返回 `reconcile_required + task_id`；不同请求同 output hash 标 `duplicate_suspect`。逻辑在 `docker/open-design-mcp/media-core.js`（零依赖，`node --test docker/open-design-mcp/media-core.test.mjs`）。

Agent 产出的图/视频/音频/HTML 原型可直接在对话栏渲染（效果图、录屏、UI 原型预览）。

- **读侧**：`GET /api/sessions/:id/workspace/*path` 流式服务该会话工作目录内的文件（`http.ServeContent`，带 Range/Content-Type；越界/目录 404，nosniff）。path 型路由是为了让 HTML 产物里的相对引用（`assets/x.png`）自然可用。鉴权组的中间件额外接受 `?token=`（`<img>/<video>/<iframe>` 带不了请求头）。
- **写侧**：`ShowArtifact` 工具（`internal/domain/tool/show_artifact.go`）登记 `Result.Artifacts`（只带工作区相对路径，零二进制）；`kind=html` 可传 `content`，自动落 `<workdir>/.bma/artifacts/`。成果随 `ProgressEvent.Detail` → `session_events.detail_json`（既有持久列，无需迁移）到前端。**角色可见性（2026-10-23 修）**：meta 与 **domain**（daily 档顶层）白名单均含 ShowArtifact；此前 domain 漏配，而 `domain_agent.go`/`leaf_common.go` 都要求用它展示成果，导致 daily 档只能起本地服务让用户自己开浏览器。scout/light 只读角色不含。
- **前端**：`ArtifactCard.vue`（图/视频/音频/`sandbox="allow-scripts"` iframe）；兜底识别 `inferArtifactsFromOutput` 会扫工具输出里的 `.bma/{images,od-artifacts,ui-artifacts,videos,artifacts}/` 媒体路径，Agent 未调工具也能出卡。
- 生图/生视频沿用 `ui_design` 插件（`od_image_generate`/`od_video_generate`）；2026-10-14 起支持 i2i 参考图（`reference`，系列素材"锚点样图+参考图锁一致性"）与视频首帧（`first_frame`，i2v）。`ReadMedia` 是喂模型的，别与 ShowArtifact 混用。
- **媒体配置单点（2026-10-14）**：生图/生视频的模型/网关/key **唯一定义处 = 仓库根 `.env` 媒体段**（四通道模板：聚合网关=图+视频一个入口 / Google 官方=仅图像 / 方舟 / **MiniMax（通道 D，2026-10-23）**），改完运行 `bash docker/bma-plugin.sh media`（重写 daemon 配置 + 换 keeper）即生效，**无需重启后端**——桥在 env 未显式设置时向 daemon 探测默认模型（`providers.<槽>.model` 非空=选定通道；配置优先型渲染器真实模型恒从 daemon 配置来）。部署目录 `.env` 不参与媒体配置；daemon Web UI 只作查看/临时测（容器重建会被 `.env` 覆盖）。桥 env（OD_DEFAULT_MODEL/OD_VIDEO_*）为逃生舱，显式设置仍最优先。
- **MiniMax 适配桥（通道 D，2026-10-23）**：daemon 无 MiniMax 视频渲染器、其原生 MiniMax 图像渲染器又把 host 钉死在国际站且与 TTS 抢同一 model 槽，故新增独立服务 `docker/minimax-media`（compose 服务 `minimax-media`，容器间地址 `http://minimax-media:8787`，宿主调试口 `127.0.0.1:8787/health`，零第三方依赖单文件 Node）：把 `/v1/image_generation`（base64）与 `/v1/video_generation`（task_id → query → files/retrieve）翻译成 **daemon 已在用的两种形状**——`custom-image` 的 OpenAI `/images/generations` 与 `grok` 线的 `/videos/generations` + 轮询，因此 **daemon 与 ui_design 桥零改动**，切换只在 `.env`。要点：Key 用请求头 Bearer（= `IMAGE_KEY`/`VIDEO_KEY`），`MINIMAX_API_KEY` 仅兜底；区域靠 `MINIMAX_BASE_URL`（国内站 `api.minimaxi.com` 默认）；视频模型 `MINIMAX_VIDEO_MODEL` 现配 `MiniMax-H3`（走 `/v2` 端点，2026-10-23 用 M Plan 订阅 Key 实测通过，官方文档那句「H3 需按量付费」并未拦住订阅 Key）；`MINIMAX_VIDEO_DURATION=4` 钉死下限省额度（**H3 最短 4s、H3-Max 5s，1~3s 不支持**）；H3 分辨率仅 768P/2K（480P 只有 H3-Max），且文生视频的 `ratio` 必填不能为 adaptive、图生视频恒 adaptive——适配桥按模型/场景自动纠正，别在 `.env` 里写不合法的组合；i2i 由 `subject_reference`（人物参考）承载，非通用重绘。v1 端点（`MiniMax-Hailuo-2.3`）仍是 6/10s，作为省钱备选。

## 首页 / 花名册（2026-12-21，设计稿 G/I 屏）

- **花名册 = Worker 运营视图**（不是联系人详情）：列表按状态（运行中/执行中/空闲/已停用）、
  **项目数**（Bot 工单里不同 `project_key`，空回退 `work_dir`）和最近派活展示；右侧是
  名册构成/领域分布/近 7 天派活。点行进 `/workers/chat?bot=`，行尾 `⋯` 编辑/复制/归档。
  数据由 `/api/bots` + `/api/tickets`（limit 200）前端聚合，不新增表。
- **首页 = 概览，不再是发任务入口**：四指标卡 + Token 趋势 + 最近活动 + 右栏会话/环境。
  新建会话跳 `/router?new=1`，Router 读到后清空工作台并 `replace` 掉 query（刷新不会二次清空）。
- **`GET /api/overview`**（`server/overview.go`）是首页数字的唯一口径：sessions 来自
  `session_history`，tasks 来自 `tickets`，today/yesterday tokens 来自 `session_logs`
  （**不要**再用只扫内存事件的 `/metrics/timeline` 做首页 Token），pass_rate =
  `attempt_no<=1` 且 done / (done+failed)，token_trend 为 12 个小时桶（generate_series）。
- **`config.dashboard.daily_token_budget`**（默认 5M，负数隐藏）只驱动首页预算条，
  不参与熔断；真正预算仍是 `agent.team_token_budget`。新增 `PageHead.vue` 作为 G–V
  页头统一组件（标题 22px / 副标题 / 右侧动作）。
- 工单列表上限 200：花名册的项目数/近 7 天派活按已加载数据聚合；数据量变大后需要
  后端汇总端点（当前 27 条，未触发）。

## 其余页面按设计稿改造（2026-12-21，H–V 屏）

G/I 之后，H–V 统一按 `design/sa/out` 第二批页面重做；**图中有的数据要补，不能只换皮**。

- **页头统一用 `PageHead` 的 `desc` 属性**（不是 `sub`；误写 `sub` 时副标题静默不显示，
  H–V 第一轮实测踩过）。表格页新增全局 `.wb-table`（`table-layout: fixed` + 30px 表头 +
  42px 行），否则 `<colgroup>` 会被自动布局忽略、最后一列被挤出视野。
- **H 全部任务**：全宽任务表（任务/Worker/状态/形态/工作目录/更新），点行进右侧抽屉的
  `TicketDetail`；`backlog` 补中文「积压」，常驻/一次性与空目录都要如实显示。
- **J 工作目录**：目录分类=项目目录（有会话）/专用区（仅手动加入）/默认目录（空 work_dir）；
  绑定 Worker 与任务数按 `tickets.work_dir` 归属；右栏是验收策略（tester-config）与项目偏好。
- **K/L**：技能三列卡片（带脚本/来源/使用次数，编辑/重铸/删除进 `⋯`）；插件表格 +
  详情抽屉。没有调用次数/导入安装 API 就不摆假列/假按钮。
- **N 知识库**：设计稿本身是「开发中」，按图做搜索/分类/空态/三项能力；后端仍无检索 API。
- **O/P/Q**：记忆中心左技能/时间线 + 右画像/项目摘要；画像保留 Markdown 原文 + 注入预览
  （后端没有结构化字段，不硬拆）；人格页新增 `GET /api/soul` 与 `POST /api/soul/reload`
  读 `soul.Loader` 的真实正文，删除此前硬编码示例。
- **R 会话历史**：默认「按会话」表（目标/目录/任务数/Token/状态/时间），保留「按轮次」
  按天视图。新增 `GET /api/history/sessions`（`session_history` + tickets 计数 +
  session_logs Token 汇总，SQL 聚合，重启后仍准）；点行仍落 `/session?id=...&view=monitor`。
- **S/T/U/V**：加统一页头/工具条；S 的新建/编辑/运行快照、T 的配方库、U 的流程编辑器沿用
  既有弹窗/页面。设计稿里依赖后端尚无能力的部分（工作流单元评审、系统全局权限开关、
  技能新建、部件右侧内联长表单）**不造假数据/假开关**，留待后端接线。
- 设计稿侧栏 900px 高屏要能完整露出「工作流/流程编排/系统设置」：导航行高 32px、
  组间距 8px（原 34/13 会溢出）。

## 对话栏子 Agent 列表与运行中干预

- **子 Agent 列表**：`kind=sub_agent_dispatch` 事件（后端 `handleLiveEvent`，单派发/批量逐项落事件）→ `Turn.subAgents` → `SubAgentList.vue`（一人一行：领域名 + 任务摘要 + 实时状态）。状态来自 `agents` 接口实例（每 3s 刷新），旧事件无领域名时按"任务 ↔ 实例 goal 最长公共前缀"匹配且要求唯一。**派发事件必须走 `sub_agent_dispatch` 分类**——未知 kind 会跌进思考链（`turns.ts` 陷阱）。
- **domain 一律中文领域名**：`domain` 是子 Agent 对用户可见的展示名（breadcrumb/编排树/列表/事件流都用它），提示词硬约束 + `validateDispatchArgs` 软警告（放行+提示，不硬拒——会与批量派发叠加成拒绝循环）。它随派发事件 `detail_json.domain` 下发（事件 Tool 字段只放得下角色 ID）。
- **运行中用户输入 = 邮箱注入**：运行中的 ReAct 主循环**不读 `session.Messages`**，唯一触达通道是邮箱（`waitForChildren` 每周期 drain / 主循环顶部 drain）。`sendMessage` 对 running 会话经 `injectUserMessageToRunningSession`（AgentMessenger→`InjectUserMessage`）投递；等子 Agent 时立即生效，其他阶段下一步生效。`drainMailbox` 对 From=user 不冒泡 `sub_agent_done`。
- ThinkChain 无可视步骤（只剩被折叠的 prompt/token_usage）时不渲染，避免"思考链路 0 步"空壳。

## 对话栏过程留存（思考与中间正文）

- **三档分类（2026-09-13 用户三轮实证定型，市面对齐：只有推理算思考）**：`turns.ts` 把事件分三档，档位决定展示位置——
  - **推理**（`think`/`intend`）→「思考链路」盒：12px 灰、`.chain-body` 定高 280px 内部滚动、可折叠，**盒里只放推理**（此前是 llm_result/agent_done 混装的杂物盒）。
  - **Agent 发言**（`assistant_text` 中间正文、`llm_result` 子 Agent 结果摘要、`message` Meta 中继文本、`llm`/`llm_response`/`notify`、**未知 kind**、非终态系统提示）→ 按**正文**展示（`.md-article` 15px，与最终答复同档；多 Agent 时上方标出说话者）。它们是"需要展示的东西"，不是思考。
  - **调试/活动**（`prompt`/`token_usage`/`graph_step`/`wait`/`sub_agent_done`/`memory_recall`… 、`type=progress`）→ 折叠进思考盒计「已折叠 +N」，完整事件流看监控页（`?view=monitor`）。
  - 判别一律用 **`kind||type`**（`prompt`/`system` 只有 type，只认 kind 会把「输入补全: gate_skip」当发言展示）。
  - **教训**：这些发言块既不该压成灰字、也不该装箱（156/157 两轮都错在把模型说给用户的话当成了思考）；改分类时用 `groupEventsToTurns` 离线跑一遍真实会话事件（esbuild 打包 + 事件 JSON）核对每档数量，比肉眼看页面可靠。
- **思考链累计**：`AssistantTurn.thinkEvents` 渲染**全部**推理段落（曾只留"最后一段连续 think"，一到工具调用前一段推理就整段消失）；段内去重——思考文本是累积快照（LLMDelta 与 ToolCall 各落一次），后一条是前一条超集时前一条不渲染。
- **中间正文（`kind=assistant_text`）**：模型「口播一句→调工具」的那段正文，后端在 `LiveEventToolCall` 边界经 `persistInterimText` 落事件（一次 LLM 轮次一条；`session.lastInterimText` 去重并行工具调用；子 Agent 剥【展示名】前缀）。**ask_user 跳过**——正文由提问事件 `detail_json.report_text` 承载（任务 152），再落会重复展示。前端 `classifyEvent` 显式认这个 kind（属上方"Agent 发言"档），收进 `Turn.narrations` 渲染；`isAssistantTextEvent` 到达即清 live 行，防与正文块同屏重复。
- **刻意不清 `StreamingText`**：ask_user / 审批 hook 还要用它做提问正文快照，提前清会让问答卡上方的正文丢失。`trimDebugEvents` 不裁 `assistant_text`（只裁 think/prompt/token_usage/graph_step）。
- （TUI 已于 2026-12-01 移除，本节只留 Web 侧口径。）

## 问答卡（ask_user）正文留存与提交韧性

- **正文留存**：模型「先输出正文、再调 ask_user」时正文只在瞬时 `StreamingText`（流式增量按设计不落事件）。三个 hook（单题/批量/审批）在**持锁区**取快照，经 `clarifyReportJSON` 挂到提问事件 `detail_json.report_text`（零迁移；批量只挂第一条）。前端 `clarifyReportFromDetail` → `Turn.clarifyReport` → `AssistantTurn` 在问答卡上方按正文渲染，刷新/回放后仍在。空正文不写字段。
- **提交韧性**：`chat/utils/clarifySubmit.ts` 把「网络层失败」（`client.ts` 的 `NetworkError`：timeout/offline）与「业务拒绝」（`APIError` 400/409）分开——前者退避重试（2s→10s，上限 150s，覆盖本机约 1 分钟的部署重启窗口），且**每次重试前先查会话状态**确认答复是否已落地，避免二次答复；后者仅在"会话已不在待澄清"时按已提交处理。`/clarify` 超时 30s。失败时问答卡内常驻显示原因、**草稿保留**，可直接再点提交。
- 排查提示：`Failed to fetch` 是浏览器网络层错误（请求根本没到服务端），先看 `D:\WebApp\bma\logs\backend_restart_*.log` 是否正逢重启。

## 上下文治理：决策账本（2026-10-22）

- **问题**：首条 user（session.Goal）被 `windowMessages` 永久保留且从不改写；ask_user 答复只是 tool result（压缩按工具输出截断）；压缩摘要【已定决策】在 400 条滑窗裁剪时整段丢失 —— 正确指令权重最低、错误路线每轮全文注入。
- **结构**：表 `session_decisions`（`store/session_decisions.go` + `EnsureSessionDecisionsSchema`，append-only，状态只 UPDATE）+ `agent/decision_ledger.go` + `agent/decision_axes.go`；kind=directive/route/rejection/reference/clarify/plan/criteria。写入点：`runSession`（goal 播种）/`sendMessage`（含邮箱注入）/`enqueue`/`answerClarify`。**路线是分轴的**（2026-10-24，migrations/018）：同一轴内新指令只 `SupersedeAxis` 该轴旧行，跨轴同时有效 —— "重新 AI 生图"不得撤销动画路线/视角/审批门；"你不用开始工作，告诉我…"只改 `execution_mode`；否定反馈标 rejected 并输出【行动要求】（不落具体轴，避免误撤视角/验收标准）。
- **注入**：`WithDirectiveBlock` → 每轮请求**尾部 system 块**（与时间块同构，不参与压缩、不被窗口裁）；块内声明"与压缩摘要/项目偏好/用户画像冲突时以本块为准，方向不一致必须先停下 ask_user"。渲染用 `routeHeadline`（标题+路线小节），**绝不出现 "(truncated)"**（2026-10-22 实证：该字样会让模型满文件系统找"完整账本"，空转 20 轮）。多轴版按轴渲染【现行决策·按轴】+【审批门】，预算用 `assembleLedger` **确定性装配**（必留段先占，可选段放不下整段跳过；上限 2200 runes）——禁止最后整体截尾。
- **记忆写入闸门（2026-10-24）**：`config.memory.write_mode=off|shadow|enforce`（**线上默认 shadow**）——shadow 下 SessionEvolver 只写 `evolution_log`（`shadow_*`），不改 `user_profile.md`/项目偏好/`skills_learned`/`learned_skills`；enforce 才有写入且必须过确定性准入门（全局偏好须带长期意图、mixed/failed 不晋升项目经验、失败会话不沉淀技能）。直接构造 `ReactService` 未注入时按 legacy enforce 解释。
- **窗口锚**：`windowMessages` 除首条 user 外，还保留**首条 user 之后紧跟的连续 system**（压缩视图固定前缀 = 压缩摘要 + 热改动回灌）。
- **计划冲突提示**：`planConflictWarning` 比对计划 vs 现行路线的主题组（骨架/图集/AI 视频）；`positiveTopicText` 先剔否定分句（排除/否决/早期/口头…）与弱否定片段（禁…）再按出现次数计权 —— 任务书里的"明确排除：骨架拼接"不得被当成路线命中。
- **验收标准锚（2026-10-23）**：计划确认卡批准时 `planCriteriaFromClarify` 提取含"验收"的行（剥列表序号，≤600 runes）写 `DecisionKindCriteria`；`decisionBlock` 在【现行路线】后输出【验收标准·已批准计划】，与账本同权（不压缩、不裁剪）。
- **计划确认降噪（2026-11-07）**：此前提示词写死"任何任务动手前必调，无大小豁免"，纯调研类轻任务也弹计划审批卡。现改为**默认不计划**：简单任务/只读调研/分析/单文件小改直接干，计划压进开工第一句；仅五类必交——≥3 文件或跨模块重构、新功能端到端定契约、多领域协同/长链路批量产出、批量删除/覆盖既有产物/迁移/schema/部署/CI/认证授权等不可逆高影响、需求含糊选错路线大范围返工。三处提示词同步（`pkg/prompts/domain_agent.go`【计划纪律】、`pkg/prompts/meta_agent.go`【计划确认纪律】、`domain/role/registry.go` 兜底 domain 提示词）与 `submit_plan` 工具描述。**代码兜底 `planIsTrivial`**（`domain/subagent/plan_confirm.go`）：计划文本无高风险关键词且文件引用去重 <3 → 直接返回「轻任务·免审批」放行，不发邮箱不阻塞（提示词是软约束，防模型反射式调用扰民）；判定偏严可接受，宁多审一次不可漏审不可逆动作。
- **长期记忆条目化（2026-10-24，2026-10-28 污染闭环加固）**：`long_term_memory_items`（状态投影：candidate/active/quarantined/superseded/retracted，带 owner/scope/project_key/memory_key/content_hash/revision）+ `long_term_memory_events`（只追加审计）。生命周期启用时**唯一注入权威 = active 有效视图**，空视图也不得回退 Markdown；项目查询必须有非空规范化 project key，同 key 项目条目覆盖全局。`SyncHumanEdit` 对人工全量编辑的所有来源生效，删除即撤回；旧自动行只隔离不洗成 human。启动时 `QuarantineLegacyUnverified` 幂等隔离旧自动 active 条目（不物理删除）。有效记忆与决策账本经 `WithDirectiveBlock` 每轮尾部动态注入（普通/恢复/热驻子 Agent 同构），不再冻结 system prompt；`enforce` 经 `RecordEvolvedItem` 写同一视图，`shadow/off` 不变。状态与事件经 `TransitionStatus` 同事务提交。`memory.retraction_mode` 独立于 `write_mode`，真实用户消息当轮撤回；tombstone 防复活；低置信目标不得误撤回/全量隔离。管理接口 `GET/POST /api/memory/items[...]`（restore 只针对具体条目）。
- **记忆出处（2026-10-23）**：自动行尾戳变 `（2026-10-22 23:42 · 会话#65）`（`AppendWithSource`/`MergePlan.Source`/`SessionSource`）。**不做注入侧自动矛盾打标**——原型在真实画像上误标率高（"优先使用MIT引擎" vs "优先使用现有素材"），已撤；矛盾治理仍靠"否决→归档"+时间戳。
- **项目概览分层（2026-10-23）**：`.bma/PROJECT.md` 常驻只留领域/目录/前 8 文件/资产台账；逐文件行数与顶层符号在 `.bma/PROJECT_FILES.md` 按需 ReadFile（实测同项目 8902→6405 字符）。

## 会话级选择与外部 Agent（2026-10-19 ~ 10-23）

- **会话级模型覆盖**：`reactInternalSession.model atomic.Value` + `MetaMemory.model`；`CreateRequest.Model` / `ControlOpModel` / `POST /api/sessions/:id/model`（空串=跟随全局）；`providerForRole` 每次调用实读，下一轮生效；条目走 `ModelFactory.GetBladesProviderForEntry`。
- **会话级指定技能（技能选择器）**：`pinnedSkills` + `MetaMemory.pinned_skills`；`pinnedSkillBlock` 把技能全文注入系统提示尾部（单技能 16000 runes 截断，learned/dir/bundle 取 Content，yaml/builtin 回退 UsageExample/ToolRef），**三档顶层都生效**；`POST /api/sessions/:id/skills`，切换时对新增 learned 技能 `use_count+1`。前端 `useSkillSelection` + ChatInput 技能弹层。
- **goal / loop 指令模式**：`agent/directive.go`（`DirectiveSpec` + `DirectiveHook`，agent 包不依赖 goal 包）+ `internal/goal`（PG `session_directive`/`goal_reminders`，重启扫表续跑）；`GET/PUT /api/sessions/:id/directive`；配套工具 `schedule_followup`。
- **可视化流程图**：`internal/flow`（definition/engine/nodes/store）+ `/api/flow/*` + Web `/flow`；tool 节点走 `toolRegistry.Dispatch`，llm 节点走 ModelFactory；引擎未接线时端点 503。
- **外部 Agent 调用**：`CallExternalAgent`（`domain/tool/external_agent.go`）把任务投给本机 CLI（`config/external_agents.yaml` 注册表）；**任务文本作独立 argv、不经 shell**；错误四分类 validation_rejected/execution_failed；`Destructive()=true` 走审批；`GET /api/external-agents` + `POST /reload`；Web `/external-agents`。
- **openai-chat 网关错误透传（2026-10-22）**：识别 HTTP 200 + `{"error":{...}}` 错误体（含流式 `data: {"error"}`），不再误报为"模型空响应"。

## 工作流量产流水线（internal/workflow，2026-10-16）

配方 / 名册 / 运行三元组：Agent 打样定标 → `workflow_freeze` 冻结配方 → `workflow_run` 有界单位流水线量产 → `workflow_status` 查进度；页面 `/workflow`（配方库 + 运行列表 + 运行详情：名册×阶段网格 + 联系表人审 + 回灌配方）。

- **真相源**：配方 = 工作区 `.bma/workflows/<id>.yaml`（**不落配方库表**；run 启动快照全文进 `workflow_runs.recipe_yaml`）。**版本规则：落盘时文件已存在则 version 至少现版+1**（冻结/回灌产物不覆盖同版本）；run 绑定的版本不变。名册 = workflow_run 参数内联 JSON 或 `roster_*.yaml`；件级 `stages` 裁剪。
- **权威全在表**：`workflow_runs`/`workflow_units`（带 owner；unit 状态迁移全**行内乐观更新** `UPDATE ... WHERE status=旧值`）；**run 不是 Agent**，不挂任何对话状态。重启恢复 = 启动把全表 running 的 unit 标回 pending（幂等键不变，重跑重执行该 attempt 行，不重不漏）+ running run 重新入调度。重摇 = 新 attempt 行（产物路径带 `_aN` 后缀防覆盖）；被否 attempt **只标不删**（reject_reason 是配方演化输入）。
- **调度语义**：件间并发 = `run.concurrency`（全局活跃 run 闸 `workflow.max_active_runs`，超额入队 pending FIFO）；件内阶段串行 + 锚点自前向后传播（`anchor_out` 采纳件写运行期锚点池，`anchor_in` 消费——重启从 done 单元重建）。pause/abort 在阶段/attempt 边界生效；结算写路径解除上游取消（`context.WithoutCancel`），防 abort 把 unit 卡死在 running。
- **预算与熔断**：`spent_estimate` 每 attempt 累计，超 cap → run `paused(budget_exceeded)`，续跑必须提额（resume 带 `extra_budget`）；`fail_fast` 熔断 = **前 5 个到达终态的 cell 未通过（failed/needs_review）≥3 → run failed(circuit_breaker)**（回打样期修配方，不烧整批）。
- **三层校验**：程序（`check.program` 关键字 exists/path_template/format/dimensions——png 按 cell×frames 网格乘积 + alpha 颜色模型判，免费）→ 模型评委（轻量调用**纯文本**通道：按生成提示词/契约/清单自洽判，**看不了像素**，像素品味判定归人审联系表）→ 人审（accept/reject+理由/reroll/skip；reroll 复活终态 run）。**评委不可用不重摇（重摇治不了评委）直接 needs_review**；重摇耗尽有产物→needs_review、无产物→failed；配方声明 `escalate:` 时派真子 Agent（`Dispatcher.DispatchProgrammatic` 薄封装，进 Agent 树/池）。
- **事件与 UI**：unit 迁移落 session_events（kind=`workflow_unit`，detail 带 run_id/unit_id/from/to；引擎经 `ForwardLiveEvent` 注入，LiveEvent 有 `Detail` 字段）；前端 `turns.ts` 折进调试档（不进对话栏正文）；`eventStyles.ts` 四处映射已补。运行页 3s 轮询（非终态才开）。产物预览走 `workspaceUrl` 自渲染 `<img>`（脱离会话页不依赖 fileOpener）。
- **工具与权限**：三工具进 meta 白名单**两处**（`domain/role/registry.go` + `roles.yaml`）；引擎生成调用经 `Registry.Dispatch`（ctx 带 session/workdir/agentID），run 创建时 `MountPreApprovedForScope(sessionID, roleID, 生成工具)` 预挂（gate 开启部署的声明式放行）；run 内的生成单位**不占** `max_concurrent_sub_agents` 池（只有升级出的例外占）。
- **关键文件**：`internal/workflow/{recipe,roster,prompt,check,judge,drift,store,engine,executor,escalate,freeze,events,tools}.go`；`server/workflow.go`（`/api/workflow/*`）；`store.EnsureWorkflowSchema`（migration 014 双轨）；前端 `web/src/views/workflow/`。测试：包内 30+ 用例；PG 真库冒烟 `WORKFLOW_PG_DSN=... go test ./internal/workflow/ -run TestPGStoreSmoke`。遗留见 TODO #27。

## 监控页（?view=monitor）过滤行布局

会话页右侧监控面板实测只有 **600~800px 宽**（1440 窗口下 806px），而 Element Plus 给 `.el-input`/`.el-select` 的 `width:100%` 会顶掉 Tailwind 的 `w-*`——它的 flex **基准尺寸=整行宽**，挤压时按基准比例分摊，把同行的下拉压成光杆箭头、溢出的徽标盖住邻座标签（2026-09-12 用户实证）。约定：

- 过滤行控件一律「**定宽包装 div + `!w-full`**」（包装层是普通 div，宽度不被 EP 抢），分组补 `shrink-0`，弹性全部交给搜索框（`flex-1 min-w-[160px] max-w-[256px] ml-auto`），整行 `flex-wrap` 兜底；锁定徽标 `max-w-[220px] truncate` + `title` 全名。`SessionLogsPanel.vue` 同理。
- 事件类型展示统一走 `eventStyles.kindLabel()`（中文），原始 kind 放 `title`；**新增 kind 记得补映射**，否则回退成英文 id 直出（`sub_agent_dispatch`/`sub_agent_done` 曾如此）。
- 改监控页 UI 后的验证姿势：headless Chrome（`--remote-debugging-port`）+ Node 22 内置 WebSocket 驱动 CDP（`Emulation.setDeviceMetricsOverride` 定宽 → `Runtime.evaluate` 读 rect → `Page.captureScreenshot`），比开浏览器快且可复现；**注意 SSE 长连接会让 `--virtual-time-budget` 截图挂死**，走 CDP 就没有这个问题。

## History

Codebase migrated from CloudWeGo Eino to go-kratos Blades (pre-v3 Eino docs no longer in tree).

## Plugin System

Hot-pluggable plugins (design: `doc/设计文档_插件范式.md`): plugins register into the shared `domain/tool.Registry`; ReAct reads `Schema()` fresh every iteration, so enable/disable takes effect next iteration. Plugin manager lives in `backend/internal/plugins/` (manager + `mcpbridge/` + `bundle/`).

- **Docker 残留清理（2026-10-28，2026-10-30 补镜像 ID 口径）**：插件的共享 keeper 容器按 `(插件, 工作目录哈希)` 命名（`bma-plugin-<id>-<hash>`），换项目目录/工作目录就新增一套，旧容器 stop 或进程被强杀后永久残留；镜像同名 tag 重建后旧镜像变悬空。`plugins.Manager.CleanupDocker` 在**启动时（Load 之前）自动跑一遍**：删已停止的 `bma-plugin-*`（双过滤：名字前缀 + `com.docker.compose.project=bma` 标签）+ 挂载源已被删除的运行中 keeper（孤儿）+ **镜像已落后于配置 tag 的过期 keeper**（运行中、`docker inspect .Image` ≠ tag 当前 ID；只判定本进程配置里启用中的插件，另一实例不同 plugins.yaml 的不动）+ 安全清理悬空镜像。启动清理跑在 Load 之前，插件清单从磁盘 `plugins.yaml` 读取（`dockerPluginImages`），否则实例表为空判定不出过期容器。
- **keeper 复用口径 = 镜像 ID**（2026-10-30）：`ensureSharedContainer` 不再比 tag 字符串，而是比 `docker inspect .Image` 与 `docker image inspect .Id`——镜像重建后同名 tag 指向新镜像，只比字符串会让 keeper 永远跑旧代码（实测两个 keeper 引用的镜像被删成不存在的 ID 仍在跑）。本地没有该 tag 时保留既有 keeper（重建必失败）。顺带：`docker image prune -f` 在 containerd 镜像存储下会删掉**仍被容器引用**的 untagged 镜像（本次事故就是这么来的），Go 侧与 `docker/bma-plugin.sh clean` 都已改为先取"全部容器（含已停止）引用的镜像 ID"再对悬空镜像求差集执行 `rmi`。
- **docker 自检**：`GET /api/plugins/docker` 返回 `plugins.DockerReport`（docker 版本 / 启用插件镜像就绪 / bma 容器状态 / 缺失镜像 / 残留停止容器 / 过期 keeper），启动日志与 `/api/capabilities` 的 `docker` 项同源。

- Config: `config/plugins.yaml` (alongside `config.yaml`); external plugin packages go in `config/plugins.d/`. Manage via API: `GET/POST /api/plugins[/{id}][/enable|/disable]`, `POST /api/plugins/reload`. All endpoints pass `AuthMiddleware`.
- Initial plugins: `web_search` (mcp, http transport → firecrawl 官方云端 `https://mcp.firecrawl.dev/v2/mcp`，免 key 会话，enabled by default；2026-09-15 由本地自托管栈切云端——本地栈实测 search 返回空结果（CN 网络到搜索源不可达）且常驻 ~3.5GB 内存。免 key 仅暴露 search/scrape/parse 三工具；全工具与更高配额需 firecrawl.dev key 并改走备选 2（stdio `npx firecrawl-mcp`），见 `config/plugins.yaml` 注释；本地自托管栈文件（docker-compose.firecrawl.yml、`docker/firecrawl-mcp/`）已于 2026-10 删除） and `computer_use` (mcp, stdio `npx computer-use-mcp`, **disabled by default**; all tools marked `Destructive()` → approval guard chain). `computer` sandbox service (Xvfb + noVNC) available in `docker/docker-compose.yml` behind the `computer` profile.
- Role visibility: plugin `settings.roles` (default `["*"]`) restricts which roles see plugin tools; adapters filter as static whitelist ∪ dynamic plugin visibility.
- Tests: `backend/internal/plugins/*_test.go`, `mcpbridge/bridge_test.go` (spawns a mock MCP server child process), `server/plugins_test.go` (API loop). `go test -race` needs a C compiler (not available in this env).

## 三档控制与平台补齐（TODO #14-18 第一批，2026-09-15）

落地详情见 `doc/TODO.md` #14-18 条内「第一批落地」标注与 `doc/变更.md` 任务 160。日常改动需知的稳定语义：

- **会话档位三档全手动** `fast|daily|cluster`（2026-09-16 重构，`auto` 退役读侧映射 daily；explore 不实现）：`POST /api/sessions/:id/gear` 手动切档任意向，创建时 `POST /api/sessions` body 的 `gear` 定初始档，默认档取 config `default_gear`（现为 daily）。档位→顶层角色（`resolveGearMetaRole`）：fast→`doc_assistant`（文档助手直达，挂 escalate_gear）、daily→`domain`（DomainAgent 顶层直接执行，可自行下拆叶子；跳过看板/台账/热驻清单与 meta 技能块，保留 pending/paused 检查器与技能块=角色自有 Skills）、cluster→`meta` 全装。`escalate_gear`（doc_assistant + 合成 domain 角色挂载）经 askUser 通道确认升档，hook 有顶层守卫（子 Agent 调用恒拒）；gear 随 MetaMemory JSONB 落库、restore 回填。顶层挂起等子语义走显式开关 `WithSuspendOnChildWait`（meta/domain 顶层 true，子 Agent false）。
- **会话级思考强度**（2026-09-16）：`off|low|medium|high`，空=跟随角色默认；创建请求 `thinking` 字段或 `POST /api/sessions/:id/thinking` 设置，随 MetaMemory JSONB 落库；只覆盖**本会话顶层 Agent**，`providerForRole` 每次 LLM 调用实时读取 → 运行中切换下一轮即生效（热）；ModelFactory 组合键缓存（roleID+thinking）承载覆盖，`invalidateByRecomputeLocked` 热更新比对带 override 重算。Web 在输入栏（未绑会话）与会话头各有档位+思考强度下拉。
- **顶层必备工具预挂**（插件 2026-09-17 / 内建 2026-10-14）：插件 `settings.top_level: true`（现仅 `web_search`）与内建 `widget_save`/`widget_list`（`agent.topLevelBuiltinTools`）都经 `tool.Registry.MountPreApprovedForScope` **预挂到会话顶层 scope，三档全挂**（免角色天花板，Schema/硬门/tool_catalog 三处一致放行）；子 Agent scope 不预挂、角色列表（roles.yaml / role/registry.go）不动——界面部件工具因此三档顶层（meta/domain/doc_assistant）都有、子 Agent 仍无（要写部件须回告顶层代办）。增删必备能力 = 改声明，不动 roles.yaml/工具清单。
- **对话输入文件附件**（2026-10-14）：输入框可粘贴/回形针/拖拽文件（图片仍走 `[image:N]` base64 链路）；`POST /sessions` 与 `/message` 两入口**双模式**（带 files 时 multipart/form-data：content/goal 等文本字段、images/plugins 为 JSON 字符串字段，JSON 路径零变化）→ 落盘到生效工作目录 `.bma/uploads/`（文件名消毒保中文、重名 `-1` 后缀；上限 8 个/64MiB/整请求 256MiB）→ 引用行 `[附件 N: 名 | 路径 | 大小]` 拼进 content/goal（Agent 直读路径）+ user_message 事件 `detail_json.attachments`（前端 UserBubble 渲染 ArtifactCard 文件卡）；xlsx/xls 由前端 SheetJS 转 CSV 随原文件一并上传（后端零 Excel 解析）。`isWithinAnyWorkspace` 空 WorkDir 会话按进程默认目录参与 raw/reveal/PUT 边界匹配。
- **roleToolGate 默认开启**（config `role_tool_gate_enabled: true`）：Dispatch 执行前按"角色静态 tools ∪ 该角色可见插件工具"并集硬校验；meta tools 已收窄 40→22（roles.yaml）。逃生舱：改回 false。预挂载名按 scope 豁免本门（见上条）。
- **提示词版本钉**：`pkg/prompts.Version`（现值 `20261023-1`）——语义改动提示词必须 bump 并写进变更记录；启动日志打印。
- **跨 Agent 协作问答**（2026-09-16 启用）：通道早已存在——`send_message`（request/reply/info/escalate + `thread_id`/`ReplyTo` 配对，异步投邮箱，收件方下一轮 drain 才答复，提问方不阻塞），此前提示词只把它用于"续建/归因"，实测零使用。现补纪律：domain 可直问兄弟域（不必绕父 Agent）、**收到 request 当轮必须 reply**、Meta 收到询问只处理该事务并回（不转派）；收件侧事件单列 `peer_ask`（`LiveEventPeerAsk` → Message 事件 + Progress 详情，前端 `kindLabel/kindPhrase` 已映射）。叶子角色也有 `send_message`（roles.yaml 8 个叶子均含），受可见性矩阵限制范围（叶子仅上级 domain+同域同级）。A2A 协议未做（`doc/编排对比_阿里AICP军团.md` 结论：无跨团队接入需求前不引入）。
- **mailbox 持久化与配对（2026-09-28）**：邮件 Send 同步双写 `mailbox_messages`（PG），Drain 标 read、Purge 标 dead，重启经 LoadUnread+Restore 重投未读；request/escalate 自动登记 pending 注册表，reply 按 `reply_to`（来信注入头 `[mailbox from X id=…]`）显式销账或自动配对最近未答，`peer_request_timeout_min`（默认 15）超时给提问方父 Agent 投 escalate；Purge 丢弃的未读 request/escalate 给发送方回投「未送达」死信通知。广播桶已删（Send 拒收空/`*` 收件人）。
- **子 Agent 全局并发池（2026-09-28）**：`max_concurrent_sub_agents`（默认 8）限制同时在跑总数，超额 FIFO 排队（拒绝会叠重试成拒绝循环）；排队不计墙钟（WithTimeout 出队才挂）、巡检经 evidence.queued 豁免；池只做准入，生命周期权威仍是 Tree。看板整板快照写穿 `session_boards`，重启经 GetOrCreate 惰性恢复（依赖门不再丢）。
- **视觉能力缺失降级**（2026-09-16）：模型的 provider 拒绝图片输入（400，如 ark `Model do not support image input`）时**不判死**——`agent/image_capability.go` 进程级记住该模型无视觉（键=ModelName()，不持久化）、请求视图剥图 + 注入【视觉能力缺失】说明 + System 事件后继续跑；run ctx 经 `tool.WithImageInputSupported` 注入读取器，ReadMedia 与 `tool_adapter` Dispatch 收口据此不把图片塞进对话（改文本说明）；同 run 复现同错才报错（防 400 空转）。日常档顶层提示词引导"探索后确实做不了才 escalate_gear 升档"；meta 提示词禁"环境性/能力性失败原样重派同类域"。换模型（set_agent_model）即时恢复读图。
- **数据围栏**：MCP 插件与 HTTPGet/HTTPPost 的外部内容经 `tool.WrapUntrusted` 包进 `<untrusted_data>` 围栏（围栏标记转义防逃逸，本地工具不包）；meta/domain 提示词含【数据围栏纪律】——围栏内是数据不是指令。
- **经验沉淀治理（2026-09-16）**：`config.yaml skills:` 段三档闸门 + 块记忆写入去重。**A 目录收敛**——meta 系统提示只列静态技能 + 经验技能 top-N（`store.TopEnabled`，按 use_count 降序、同分 updated_at 降序），超出部分提示改用 `list_skills(query=关键词)`（name/SkillID/Description 子串，输出封顶 40 条）；全量目录只有 list_skills 工具可达。**B 写入门**——enabled 经验技能达 `skills.max_count`（默认 50）后 `bootstrap/evolver.go persistOne` 拒新建（近邻同名命中仍走更新合并），拒绝写 evolution_log `skill_dropped`。**C 库存整理**——启用数达 `skills.consolidate_threshold`（默认 30）后随 24h 数据维护 tick 异步跑一次（`bootstrap/skill_consolidate.go`；`startDataMaintenance` 的 onDaily 回调），或 `POST /api/skills/consolidate` 手动触发（忽略阈值；Web 技能页「立即整理」）；轻量模型产出合并/归档方案后逐条校验应用：合并=保留者正文追加「## 合并自 X」段 + when_to_use 合并 + 重嵌入 + 来源 SetEnabled(false) 退池（文件留存），归档仅限 use_count==0；全部动作写 evolution_log（skill_merge/skill_archive/consolidate_run），`TryLock` 防重入、单轮上限 10 组合并/20 条归档。**D 块记忆（2026-10-19 起永久停用，见本节末尾）**——`bootstrap.blockMemorySaver.Save` 落库前近邻查重（同 task_domain、cosine <= 0.15）命中则更新既有行内容与向量；`global_knowledge` INSERT 补 `last_accessed = created_at`、`BumpReuse` 同步刷该列（修复 `data.knowledge_archive_days` 对块记忆失效的死穴）；事实提取输入 `truncateHeadTail`（头 4000+尾 2000），条数上限 `agent.block_memory_facts_max`（默认 5）。**E 沉淀埋点精确化（同日第二轮）**——`saveBlockMemory` 触发门 `hasSubstantiveChange`：无 WriteFile/EditFile 轨迹且全程只调只读类工具（`blockMemoryNoChangeTools` 白名单）的任务不沉淀，白名单外工具（插件/MCP/RunCommand/派发）一律视为有产出；提取器已注入时其结果权威（失败/为空均不回退原文，仅未注入才回退 `result.Text`）；提取 prompt 以"跨任务可复用"为判据（排除完成/验证状态、改动清单、未修改声明、失败原文）；salvage 回退文本含 `[failure kind=` 时不落库；`filterJunkFacts` 兜底丢弃 `[failure` 条目。**F 块记忆自整理（2026-10-13，对齐 C 库存整理）**——激活块记忆数达 `block_memory.consolidate_threshold`（默认 200）后随 24h 数据维护 tick 自动跑（`bootstrap/memory_consolidate.go`），或 `POST /api/memory/consolidate` 手动（忽略阈值）；轻量模型出合并/归档方案 → `judgeMemoryDuplicate` 逐来源复核（判不重复跳过、judge 失败保守合并）→ 逐条校验应用：合并=保留者内容重写为 merged（信息并集）+ 重嵌入、来源 `archived=true`（冷备不删，SQL `archived=true` 可查）；归档仅限 `access_count==0`；单轮上限 10 合并/20 归档、单组来源 ≤8；全部动作写 evolution_log（block_memory_merge/block_memory_archive/memory_consolidate_run）。
- **块记忆已退役（2026-10-19 永久关停）**：`config.yaml agent.block_memory_write_enabled: false` 是 kill switch（消费点仍在，改回 true 即恢复，无代码改动）；**存量 `global_knowledge` block_memory 行已物理删除**。`saveBlockMemory` 仍在调用点（成功收尾/部分回传/热驻完成）但首行即返回，不产生 LLM 提取。停用依据：否决方案半成品入库后 33h/1005 次请求持续复注，且与画像/项目经验职责重复、无可信淘汰机制。`data.knowledge_archive_days` 对块记忆不再有意义；`POST /api/memory/consolidate` 与 F 自整理代码保留但基本空转。**跨会话记忆现状 = 用户画像 + 项目偏好 + 经验技能 + 会话决策账本**。
- **记忆注入三修复（2026-10-13 事故复盘）**：诊断入口 = `session_logs` 的 `llm_input.Prompt` 逐轮对比原始注入。① **续跑人设**——`resumeSession` 恢复全量 `metaPersona(wd)`（曾用 `metaPersonaLite` 仅 soul 省 token，前提"画像/偏好已在前缀缓存的历史里"不成立：系统提示词不进 message 历史，续跑后模型整段看不到；实证 system 33408→30661 字节与行为崩坏边界重合）；② **概览过期自愈**——`project.ProjectDocStaleRefs` 检测 managed 区引用顶层路径缺失，注入侧附【概览过期提醒】、`createSession` 检出即异步 `RefreshProjectDoc`（外部删除目录不再滞留旧地图；cls==nil 测试路径不触发）；③ **索引目标相关召回**——【沉淀索引】装配由"全局按 last_accessed 取前 N"改为按会话 goal 向量召回（`store.SearchBlockMemoryRelevant`，阈值 0.5，`bootstrap/memory_index.go`；不足 20 条补近期，embed 失败回落全局），标签改如实描述。另：偏好合并提示词补"现有行近重复也要合并"（`profile_extractor.go` mergePreferences），历史冗余随会话结束合并自动瘦身。
- **新端点**：`GET /api/capabilities`（装机自检六项 llm/postgres/redis/embed/plugins/workdir，只做廉价检查不发真实 LLM 调用，settings 页有面板）；`GET /api/sessions/:id/export`（zip：会话 JSON ×4 + workspace/.bma 产物树，2000 文件/64MB 上限）；`GET /api/export/memory`（未归档 global_knowledge JSONL + user_profile.md + skills_learned/）；`POST /api/skills/consolidate`（经验技能库整理，同步返回摘要）；`POST /api/memory/consolidate`（块记忆整理：近重复合并/零访问归档，2026-10-13）。导入端点未做。
- **通知**：`notify.webhook_url`（空=关）+ `webhook_events`（默认 [completed,error]，状态枚举无 failed）——会话终态 best-effort POST（3s 超时，60s 同会话同状态去重）；前端页面隐藏 ∧ 终态 → 浏览器 Notification（settings 页申请权限）。
- **数据生命周期**：`data.*` 配置——`knowledge_archive_days`（0=关，opt-in）、log/tool_outputs 保留期（0=默认 30/14 天，负数=关）；启动 + 每日 tick；归档 = 置 `archived=true` 冷备份（查询层全局排除），不是删除。
- **HTTP 默认绑 `127.0.0.1:10010`**：局域网访问需显式 `HTTP_ADDR=:10010`（.env.example 已注明）。
- **领域注册表**：`domain_profile` 复用 global_knowledge（零新表）；dispatcher `SetDomainProfileHook` 按文件路径重叠匹配 + 冷复活种子注入（stat 剔除已删文件）；`QueryBlockMemoryByDomain` 按 task_domain 成链召回；PROJECT.md DomainPartition 作种子导入（source="project_md"）。
- **install.ps1**：交互填 OPENAI_API_KEY（占位符跳过）+ 自动生成 BMA_API_TOKEN + 启动后探活 /api/health 与 /api/capabilities。**升级时 `config/` 既有文件全量保留、只补缺**（plugins.yaml 等会被运行时改写，覆盖即抹掉现场；models.json 已转为一次性导入源，保留旧文件用于迁移）；新版配置模板需人工对照 `dist\config` 合并。**改任何 .ps1 必须保持 UTF-8 BOM**（PowerShell 5.1 无 BOM 按 ANSI/GBK 解析中文直接报 tokenizer 错误）。
- **CI**：`.github/workflows/ci.yml` push/PR 即跑 backend vet+test 与 web 构建；nightly PG+Redis integration job 待 test/ 模块重建 Go 套件后再补（现零 Go 测试文件，见 Tests 节）。
