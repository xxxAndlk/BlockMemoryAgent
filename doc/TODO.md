## 待完成 / 开放项

> 已完成项全部迁出：明细见 doc/变更.md 与 git 历史。本文件只保留待办。

1. **ReAct 端到端集成测试**（主体完成，剩余补充项）
   - 现状：`test/coding/*`、`test/api/*` 全部跑通；mock SSE 已支持真实增量语义（工具参数/文本跨 delta 分片，`stream_fragment_test.go` 全栈验证拼接，2026-08-27）；端点覆盖含 profile / plugins / metrics / timeline / activity。
   - 剩余：随新端点持续补 e2e；mock 未覆盖多 chunk 并行 tool_calls（index>0 拼接）。

2.  **黑板剩余两件**（Phase B 已落地：scope 标注+兄弟产出摄取+salvage 统一收口；以下是残余）
    - **子 Agent 上下文按 scope 切片注入**：替代父注入全量 global spec——08-13 身份混淆根因，renderSpecPrefix【范围】锚定已部分做，扩展为按 scope 切片注入（ReActAgent Assemble 经黑板取相关兄弟产出+fact 切片）。改坏会复发身份混淆老病，与提示词修复强耦合。
    - **mailbox 降级为信号层**：仅传"有新产出"信号+黑板 key 指针，父 drain 后按指针取黑板；不删 mailbox。级联影响 salvage/校验/打捞链路，回归面大。
    - 验收口径沿用原文：同域重派不再发生；DomainAgent 等兄弟时读黑板决收口而非空转叙事；TUI 可观测黑板检索命中。
    - 建议：等真机多轮塔防 token/质量数据再决定是否做（当前瓶颈不在通信 token）。

3.  **去调度硬化件：仅剩心跳 watchdog 退役**
    - 已退役：探索预算、连杀指纹、同域去重 findPendingDomainSibling、等待叙事空转门（2026-08-14 批次）；spec 强制门+轮/token/墙钟终止条件按决策永久保留。
    - 剩余：删 patrol/killStuckSubAgent。退役条件=连续 N 个塔防任务零 HEARTBEAT KILL（误杀根因已修两次：08-27 任务 112 热驻漏注 ActivityReporter、115 流首块前 300s 看门狗，均尚无真机观察数据）。
    - 动作：重启 TUI 跑塔防拿观察数据→达标后删 watchdog（纯减法，含测试）。

4.  **子 Agent 收尾事实提取异步化**（同步阻塞 DONE 通知，实证最长 69s；常规 4-7s 无感）
    - 方向：事实提取挪异步 goroutine + 落库完成事件，摄取侧按事件等待而非假设 DONE 即可见。
    - 复杂点：黑板兄弟摄取依赖事实落库顺序，异步引入"已 DONE 但事实未落库"可见性竞态；失败打捞/校验分层消费同一结果需专门设计。
    - 记账缺口已修（2026-08-27 实证 lightweight llm_input/llm_output 已写 session_logs，model= 有值）。
    - 建议：缓做——长尾只在评测出现，收益<竞态风险；除非实测频繁伤交互。

5.  **UI 测试工作流：多步桌面点击场景测试（先询问后演示）+ 上下文压缩 auto/manual 双模式**
    - 背景（原始需求原话）：测试工作流添加自动桌面点击测试，分多个测试——第一个测试点击某个按钮查看反应，第二个测试滑动某个桌面再点击某个按钮的一套业务流程；每次测试流程启动前询问是否开始演示，点击后才操控电脑演示。另：上下文压缩支持自动与手动两种模式——当前为自动压缩（到达某个上下文值就自动压缩并保持在阈值附近），手动模式则和其他工具一样由用户自己手动管理上下文。
    - 子项 1 设计（多步桌面点击场景测试，走既有 computer_use 插件与审批链，零新通道）：
      1. 前置：computer_use 插件默认 disabled（`plugins.yaml`），此类任务会话显式启用（Agent 经 plugin_enable 或用户 HTTP API / 对话批准安装门）；容器沙箱场景起 `docker compose --profile computer`（Xvfb + noVNC），本机场景直接操控用户桌面。
      2. 场景进 spec：MetaAgent 把 UI 交互验证需求写成有序场景清单 `[{场景名, 步骤: [{动作: click|swipe|type|wait|screenshot, 目标: 元素自然语言描述/坐标区域}, ...]}]`——落在 WriteSpec 的 acceptance/scene 维度（对齐 verify_levels 与场景化截图的场景概念），人可在派发前审改。
      3. 启动门（先询问后演示）：每个场景执行前经 ask_user 结构化确认（复用选项协议 Kind=confirm，选项=开始演示/跳过该场景/终止全部测试）；批准后 agent 逐步骤调 computer_use 工具（screenshot 定位 -> 动作执行 -> 截图对比）；未批准场景标 skipped 不执行。
      4. 证据与判定：每步截图落会话临时目录并把绝对路径写进产出；汇总为「场景 N：步骤 M 成功/失败 + 截图证据引用」的视觉验证证据——对接 acceptance 计分的 screenshot/probe 证据扫描与冒烟层 verify_missing 反馈通道：场景有败则算未通过打回责任域，修好后只重跑失败场景。
      5. 安全边界不变：computer_use 全部工具 `Destructive()=true` 审批守卫链保持兜底（启动门是流程性预告，单步拦截仍靠审批链）；角色白名单仅限显式启用者。
    - 子项 1 测试：mock computer_use MCP server 下——三场景清单顺序执行、启动门选跳过该场景被标 skipped、步骤失败截断后续并回传失败场景号；真实环境人工冒烟（登录 -> 滑动 -> 点按钮两场景）。
    - 子项 1 验收：发起带 UI 交互验收的任务时，日志可见逐场景 ask_user 确认 -> 截图证据落盘 -> 完成/打回结论；插件未启用/沙箱未起时给明确不可用原因而非挂起等待。
    - 子项 2 设计（上下文压缩 auto/manual 双模式）：
      1. 现状：仅 auto——每 Agent 150K 阈值即触发压缩（任务 45），保留近 15 条（`summarize_keep_recent`，2026-08-21 由 10 上调；代码兜底 10）、其余压成摘要块，压完回落阈值附近；无手动入口。
      2. 配置：`config.yaml` 加 `context_compression_mode: auto|manual`（默认 auto，不改现状语义）。
      3. manual 语义：Pipeline 不再按 token 阈值自动压缩；新增 TUI 命令 `/compact [keep_n]` 触发即时压缩（keep_n 缺省取默认近 15 条）；TUI 状态栏常驻显示当前会话 token 用量 / 150K 百分比，>=80% 黄色提示建议 /compact。触达硬上限（LimitReached 暂停）时暂停文案追加「输入 /compact 压缩上下文后继续」引导。
      4. HTTP 同步暴露 `POST /api/sessions/{id}/compact`，web 端按钮走同一通路。
    - 子项 2 测试：manual 模式下长会话超阈值不自动压缩 + /compact 后窗口收缩摘要生成、首条 user 与看板注入段保留；auto 模式回归零变化；HTTP compact 对非活跃会话幂等。
    - 子项 2 验收：双开关切换行为各自正确；manual 模式长跑塔防会话中用户 /compact 后 MetaAgent 继续编排不丢目标。
    - 不做：不做场景自动录制回放（首版场景清单全由 MetaAgent 写、人审后执行）；不做鼠标轨迹拟人化；manual 模式不做 per-Agent 差异化阈值（沿用统一 150K）；不做跨会话压缩结果复用。

6. **Web 端 UI 重设计（浅色优先双主题 + 分组导航 + 会话双视图单页）**（2026-09-03 立项；预览图 01–16 已逐页确认；spec 与 15 任务实现计划已落稿；**代码实施完成（2026-09-03，全量构建零报错）；仅剩浏览器端视觉走查与功能冒烟待人工执行**）
   - 依据文档：
     - 设计定稿：`docs/superpowers/specs/2026-09-03-web-ui-redesign-design.md`
     - 实现计划（含全部代码）：`docs/superpowers/plans/2026-09-03-web-ui-redesign.md`
     - 视觉基准：`doc/image/redesign/01–16.png`（HTML 源稿 `doc/image/redesign/src/`）
   - 前置待决（已问未答，开工前必须先定）：
     - [x] git 策略已定：③ 全程不 commit（执行约束禁止 git 变异操作），评审改用工作区 diff 快照
   - 全局约束（所有任务遵守，详见计划 Global Constraints）：
     - 不改后端；`/api/memory/search|levels|eval` 是 ReAct 重构后的空壳桩，**禁止接入**
     - 设计 token 精确值：主色 `#4F5DFF`（dark `#6B77FF`）、主色浅底 `#EEF0FF`（dark `#232947`）、页面 `#F6F7F9`（dark `#0F1115`）、卡片 `#FFFFFF`（dark `#1A1D24`）、边框 `#E5E7EB`（dark `#2A2D35`）；语义色 成功`#16A34A`/失败`#DC2626`/警告`#D97706`/停用`#9CA3AF`；圆角 10px；弱阴影
     - 类名确定性映射表（`#0f1115→bg-page`、`#1a1d24→bg-card`、`#2a2d35→border-line`、`gray-200/300→text-ink` 等，全文见计划 §3）
     - 每任务收尾验证：`cd web && npm run build`（vue-tsc 零报错）+ 对照指定预览图
     - 新图标必须在 `web/src/main.ts` 的 import 与 icons 数组同时注册
   - 任务清单（依赖序执行；5a→6→7→8→5b 为一组耦合单元）：
     - [x] **Task 1 主题基础设施**：重写 `web/src/style.css`（`:root` 浅色 + `html.dark` 深色全套 `--bma-*`/`--el-*` 变量）；重写 `web/tailwind.config.js`（`darkMode:'class'` + 语义色映射变量 + 旧色名别名）；新建 `web/src/composables/useTheme.ts`（localStorage `bma:theme`，模块加载即应用防闪烁）；`main.ts` 注册 `DataAnalysis/FolderAdd/Moon/SetUp/Sunny`
     - [x] **Task 2 Layout 重构**：全量重写 `web/src/layout/index.vue`——顶栏（品牌 + Postgres/Redis/LLM 健康点 + 主题切换 + 设置入口）；侧栏静态 5 分组（工作台：首页/会话；项目：工作目录；资源库：技能库/插件/知识库；记忆：记忆中心/用户画像/人格配置/会话历史；系统：系统设置）；底部「工作流编排 Beta」虚线项；删原硬编码人格下拉，人格名移侧栏底部只读（`/api/status`）
     - [x] **Task 3 路由重排**：重写 `web/src/router/index.ts`——12 业务路由（新增 `projects/memory/workflow`，删除 `chat/project-prefs`）+ 2 重定向（`/chat`→`/session` 保留 query；`/project-prefs`→`/projects`）；建 `workflow` 占位页 + `projects/memory` 临时占位（防构建断裂）
     - [x] **Task 4 首页改造**（对照 01）：`dashboard/index.vue` 应用映射表 + 替换 scoped style + 三处定点（mock 提示条双主题色、趋势 SVG 容器/描边色、品牌插画保留）
     - [x] **Task 5a 文件搬迁**（另发现并修正计划遗漏：`session/components/ExecutionLog.vue` 也引用了旧 `@/views/chat` 路径）：`views/chat/components`→`views/session/chat/components`、`views/chat/utils`→`views/session/chat/utils`；删 `views/chat/index.vue`；`dashboard` 的 eventStyles 引用改 `@/views/session/chat/utils/eventStyles`；`grep -rn "@/views/chat"` 零残留
     - [x] **Task 6 对话视图**：新建 `views/session/chat/ChatView.vue`（props `session/events/agents/clarify/sending/inputTokens/outputTokens`，emits `submit/cancel/stop/interrupt/new-session/clarify-submitted`，包 ChatHeader+MessageList+ChatInput）；chat 下 7 组件纯样式换 token（ChatHeader 三个操作按钮给定点色）
     - [x] **Task 7 监控视图**（SessionLogsPanel 桥接与实际 `defineModel` 声明核对一致；唯一偏差：expandedLogId 桥接参数放宽为 `number | null | undefined` 以通过 vue-tsc）：新建 `views/session/monitor/MonitorView.vue`（中栏三 Tab：执行日志/Skill装配/日志分析；原「文件预览」Tab 移除改由右栏承担；`defineModel` 桥接 SessionLogsPanel 的 `agent/level/expandedLogId`）；监控 8 组件换 token
     - [x] **Task 8 右栏三新面板**：新建 `panels/TaskBoardPanel.vue`（角色树+任务+进度+约束，`toRef` 喂 useRoleTree/useTaskBoard）、`panels/ToolPanel.vue`（tool_call 列表，按时间戳配对同名 tool_exec 取输出，el-collapse 展开参数/输出/错误）、`panels/SessionMemoryPanel.vue`（evolution_log + learned_skills 按 `source_session` 过滤）
     - [x] **Task 5b 会话容器**（构建验证按计划推迟至 Task 8 完成后）：全量重写 `views/session/index.vue`——合并原 chat 页全部状态逻辑（openSession/SSE/submit/clarify/cancel/stop/interrupt/enqueue）与监控面板加载（board/agents/metrics/mailbox/health/logs/tokenMetrics）；左 280px 会话列表；中栏标题 +「💬 对话 | 📊 监控」分段切换（`?view=` query 同步，chat 缺省不落 URL）；右 320px 统一 5 Tab（任务看板/工具/文件/记忆/指标）；支持 `?work_dir=` 预填固化工作目录；此刻跑构建（对照 02/03/11/13/14/15）
     - [x] **Task 9 工作目录页**（对照 04）：新建 `views/projects/index.vue`——listSessions 按 `work_dir` 聚合卡片（路径等宽/会话数/运行中数/最近活跃）+ localStorage `bma:workdirs` 手工目录 + WorkDirPicker 添加；「发起新会话」→`/session?work_dir=`、「查看会话」→`/history?work_dir=`；右侧 420px 项目偏好编辑器（原 project-prefs 逻辑按目录参数加载，dirty/保存/刷新）
     - [x] **Task 10 技能库**（对照 05）：新增「内置技能」Tab（`GET /api/skills`，只读卡片 name/domain/description/tool_ref/cost/tags），Tab 序：经验技能/内置技能/进化日志；全文件映射表换 token
     - [x] **Task 11 插件页**（对照 06）：新增 `transportBadge()` 约定（`host_computer_use`→「宿主直控」warning、`computer_use`→「Docker 沙箱」info、`kind==='service'`→「HTTP 服务」；PluginInfo 无 transport 字段按 id/kind 判定）；`host_computer_use` 卡片加「直控宿主机 GUI，勿与沙箱版同时启用」提示行；换 token
     - [x] **Task 12 记忆中心**（对照 07/16）：新建 `views/memory/index.vue`——顶部项目下拉（全部项目 + 会话去重 work_dir）+ 类型 chip（全部/用户偏好/项目经验/技能新建/技能更新）；统计卡（经验技能/启用中/沉淀条目/涉及会话）；左沉淀时间线 + 右（经验技能列表 + 用户画像摘要→/profile + 项目偏好摘要→/projects）；项目归属经 `source_session→session→work_dir` 反查，无 source_session 为全局条目仅「全部项目」可见；**不接空壳 memory API**
     - [x] **Task 13 记忆分组其余页**：profile/knowledge/FeaturePlaceholder/AppCard 换 token；soul 全量重写（当前人格 + LLM + `config/soul.md` 路径 + 热切换规划中说明）；history 全量重写为表格页（搜索 + 状态/目录过滤 + `?work_dir=` 预过滤 + 行点击 →`/session?id=&view=monitor`）
     - [x] **Task 14 设置 + 工作流**（对照 08/09）：settings 全量重写（外观主题单选 useTheme、服务信息 `/api/status`、连接健康 `/api/health`、资源目录 BMA_HOME 静态说明卡）；workflow 正式占位版（SetUp 图标 + Beta 徽标 + 三项规划能力清单；注意补注册 `Share` 图标）
     - [x] **Task 15 收尾**（已删 `project-prefs/`；`@/views/chat`/`project-prefs` 零残留；hex 扫描仅余 dashboard 品牌插画 SVG 渐变与 `#1e3a8a` 圆点（计划例外），另清理计划漏掉的 `MarkdownRenderer.vue` scoped 深色硬编码；全量构建零报错。**待人工**：15.3 逐页对照预览图（含深色复查）、15.4 功能冒烟 5 项）：删 `web/src/views/project-prefs/`；残留扫描（`@/views/chat`、`project-prefs`、`#0f1115/#1a1d24/#14161a/#2a2d35/#1e3a8a` 零命中，dashboard 品牌插画渐变除外）；全量构建零报错；逐页对照预览图（含深色主题复查）；功能冒烟 5 项（`/chat` 重定向、`/project-prefs` 重定向、目录→新会话 work_dir 生效、会话页 SSE/软停止/中断/工具 Tab、刷新主题保持）
   - 执行方式：实际采用内联顺序执行（superpowers SDD 技能不在本环境可用），按依赖序 1→2→3→4∥9∥10∥11∥12∥13∥14→5→6→7→8→15 完成；全程未做任何 git 提交
   - 验收口径：12 路由 + 2 重定向全部可用；浅色默认深色可切且刷新保持；会话页双视图右栏 5 Tab 数据真实（工具=事件流、记忆=沉淀过滤、指标=四卡）；工作目录页可添加目录并带目录发起新会话；视觉与 `doc/image/redesign/` 对应页结构一致
   - 不做：TUI 不重做（"看着办"）；不引入前端测试框架与新依赖；不做后端任何改动；人格在线编辑、知识库实体功能、工作流编排实体功能均只留占位

7. **子 Agent 机制向 Claude Code / Kimi Code 借鉴**（2026-09-07 立项；①-⑤ 已落地迁出：变更.md 任务 129，含派发纪律 prompt / scout 侦察角色 / ctx_inject 注入测量 / mailbox 超 4000 runes 落盘收口 / map_sub_agents 同构批量。以下只留待办）
   - **⑥ 参数化 knobs（待③测量数据）**：30K 共享前缀、黑板摄取上限、块记忆 top3 做成 config.yaml 可调——有数据再定默认值，不拍脑袋调参。
   - **观察点**：真机多轮任务中 meta 派发 task 含确切路径比例（①效果）；scout 派发免 spec ≤5 分钟返回、无写工具记录（②验收）；ctx_inject 日志逐路 runes（③验收）。数据经几天真实会话积累后回填。

8. **执行效率与质量根治：上下文/指令/反馈三干扰源治理**（2026-09-07 立项；P0-1/P0-2/P0-3/P0-5/P1-1/P1-2/P1-3 已落地迁出：变更.md 任务 130；P0-4 测量与 mailbox 收口并入任务 129 ③④。以下只留待办与观察点）
   - **P0-4 收口 <20K（待数据）**：ctx_inject 测量数据出来后，将共享前缀/黑板/召回收口到每呼总输入 < 20K 为目标。
   - **P2-1 UGit eval 基线**：拿 2-3 个 UGit 真实大任务建回归基准（test/eval），改动前后对比 总 token / 墙钟时长 / 验收通过率——延续实证传统，不拍脑袋。
   - **验收口径**：domain 单呼均延由 57.6s 降至 ≤15s；同任务重跑总输入 token 降 ≥60%；thinking 恢复后编码任务一次通过率上升（eval 基线对比）；meta 对中小任务零派发直接完成；检验类 Agent 单任务调用 ≤20 次。
   - **观察点**（真机会话验证）：P0-2/P0-3 砍 prompt 后 08-13 身份混淆/领域越界是否复发（实证条款已保留）；P1-1 后 meta 是否"大包大揽不派发"回潮；P0-1 thinking 恢复后 domain 单呼均延变化。

9. **对 Claude Code / Kimi Code 差距补齐六项**（2026-09-07 立项；①-⑥ 全部落地迁出：变更.md 任务 131——① 轮内并行工具执行（原序串行回填+写路径互斥）、② 工具结果统一收口（.bma/tool_outputs/ 落盘+摘录）、③ 陈旧工具结果驱逐（ReadFile/SearchInFiles 请求视图占位符化）、④ 截图降采样（image_max_edge=1024 box-filter）、⑤ worktree 隔离派发+合并门（worktree=true / merge_worktree review|merge|reject，含守卫体系六条适配：守卫全保留/spec stale 豁免降级警告/新增 base 漂移+契约检查合并门/契约核对前移合并期跑副本/黑板通道提示词升级）、⑥ 效率一等指标（五项指标+支路成本表，web 效率审计 Tab）。以下只留观察点）
   - **观察点**（真机会话验证 + eval 基线）：① 探索密集任务轮次墙钟降 ≥40%（agent_events 同轮 occurred 重叠可见）；②③ 长会话稳态输入 token 下降、无"引用已驱逐内容"幻觉；④ browser 重度会话视觉 token 占比下降且截图定位准确率不回退；⑤ 两文件级独立 domain 真并行合入无冲突、耦合任务不被误派 worktree（挂死工具/长 MCP 操作的巡检误杀同批观察，见 #10②）；⑥ 五项指标作为后续 ②③④ 收口效果的裁决数据源。
   - 不做（沿用原决策）：① 不做跨轮自动批处理；③ 不驱逐 WriteSpec/审批/契约类消息；⑤ 首版不做自动合并冲突解决（base 漂移即拒，人工 rebase/重派）；⑥ 不新建采集管道（纯聚合查询）。

10. **Hermes / Codex 借鉴七项**（2026-09-07 立项；①-⑦ 全部落地迁出：变更.md 任务 131——① 三层分级显式化 + 每呼 stable hash 日志（`[cache] stable_hash=…`，变化 WARN）；② stall 判定活动证据化（activityEvidence 结构 + llm_start/llm_end/tool:<名>/stream/user_wait/descendant 六类 kind，盲 keepalive 不再刷新 lastTS；scanStuck 三判定：in-flight LLM 不杀 / 挂死工具到点杀 / 步间静默杀；TUI+web 显示 `in <tool> · active Xs ago`）；③ 子 Agent 审计面（并入 #9⑥：效率审计 Tab 支路成本表 + 逐轮事件下钻回放 + 手动 pause 入口）；④ 会话级 stopCtx 中断传播（stop 硬取消+软停销毁路径均 cancel，子 ctx 挂 stopCtx，全树 ≤10s 终止；**偏离 TODO 字面**：domain 命中后走既有软停收尾，热驻转 Idle 保留复用而非全部 interrupted 硬销毁——用户拍板）；⑤ worktree diff 交付 + 合并门（并入 #9⑤，merge_worktree review 全量 diff 20K 截断 / merge / reject 回信续改）；⑥ 三级信任模式 suggest|auto-edit|full-auto（会话级 + HTTP/`/approval`/web 下拉切换，下一工具调用生效；**suggest 档收窄为变更类动作**——读类免审批防审批风暴，对齐 Codex 实际行为；默认 full-auto 不改现状）；⑦ AGENTS.md/CLAUDE.md 自动注入（≤4K runes【项目自述】槽，mtime 缓存，子 Agent 前缀首位 + meta envBlock 双路）。以下只留观察点）
   - **观察点**（真机会话验证）：① 同会话 stable hash 恒定（日志）+ 缓存端点命中率可观测；② 塔防类长任务零误杀（对照任务 112/115 根因）、mock 挂死 Agent 阈值内被杀、UI slow/stuck 可分辨——RunCommand/MCP 长操作误杀为重点观察项（阈值可调）；③ 会话页支路成本表出数、逐轮回放可用；④ stop 后全树 ≤10s 终止、暂停恢复续跑、热驻 stop→Idle→下条消息复用；⑤ 合并门 diff 完整可见、契约违例回指责任域、驳回续改复用上下文；⑥ 三档行为各如定义、中途切换下一呼生效；⑦ 有 AGENTS.md 仓库派发首呼含项目自述、mtime 失效正确。
   - **不做**（沿用原决策）：Hermes 派发级 max_iterations 不引入（与 token 预算 + 墙钟 + 停滞预警三道闸重复）；Codex OS 级沙箱（Landlock/Seatbelt）不上（Windows 宿主性价比低，computer_use 已有 docker 路径）；云端任务 fleet / 多平台网关 / trajectory 导出不碰。watchdog（TODO#3）退役仍按其数据门槛单独决策——本项②只换判定内核，巡检循环保留。

11. **任务完成后提示词三小项 + 提示词正文日期清扫**（①-④ 全部落地迁出：变更.md 任务 132——① assistant_template 补【交付】段、② domain 终答正文 ≤500 字符超出落盘留路径、③ 五叶子公共段收敛为 `pkg/config/leafCommonBlock` 单一来源加载期拼接（含 doc_assistant 自检口径泛化修正）、④ 提示词正文 27 处日期/迭代编号清扫（`#` 注释行保留）。以下只留观察点）
   - **观察点**（真机会话验证）：① 临时助手回传摘要含路径+证据（真机抽查 mailbox）；② domain 摘要超 4000 runes 截断落盘发生率下降（ctx_inject/mailbox 日志）；③ 塔防冒烟确认五叶子公共段泛化（自检口径/兄弟文件句统一）无行为回潮；④ 后续公共段修改只动 leafCommonBlock 一处即五叶子同步。

12. **Agent 编排页：层级树图 + 单 Agent 对话页 + 用户直连**（2026-09-11 立项；设计已批准，spec 与 14 任务实现计划已落稿；**代码实施完成（2026-09-11），后端全量测试 + 前端 vue-tsc/vite 构建零报错；仅剩带真实会话的手动验收清单待人工执行**）
    - 依据文档：
      - 设计定稿：`docs/superpowers/specs/2026-09-11-agent-orch-board-design.md`
      - 实现计划（含全部代码）：`docs/superpowers/plans/2026-09-11-agent-orch-board.md`
    - 实施记录（2026-09-11）：Task 1-14 全部落地——`child_wait` 展示态（不续命不冒泡）、mailbox 双写 `agent_events` 留痕、Redis 消息热层（TTL 24h/cap 500/nil 降级）、消息热写 + 子 Agent 终态全量落 PG、`GET/POST /agents/:aid/messages|message`、`Tree.Reopen` + `InjectUserMessage`/`ReviveWithMessage`、两段提示词规程、前端树图/对话面板/编排主视图/看板时间线（删 `useRoleTree.ts`）。两处偏离计划：① `ErrInvalidSessionState` 全局映射仍是 400，直连不可用态改由新哨兵 `ErrAgentNotDirectable`（包装前者）映射 409；② 新增测试 `TestAgentMsgRedisStore_NilNoOp` 促使 `BeforeMsg`/`AfterMsg` 补 nil 守卫。
    - 评审修复（2026-09-11，代码评审 15 项发现逐条核实后修）：**路由可达性**——`%2F` 转义的实例 ID 在默认 gin 下全部 404（`/agents/:aid/*` 对任何子 Agent 不可用，含既有 pause/cancel/events），修法为新 DefaultRouter 开 `UseRawPath`+`UnescapePathValues`，护栏 `server/routes_agentparam_test.go`；**复活直连 ctx 缺 sessionID**（treeFn("") 取空树 → 恒失败）→ `MessageAgent` 注入 `tool.WithSessionID`；**复活后邮箱已 Purge 永久关闭**（子 Agent 回传/再注入全死信）→ 新增 `Mailbox.Reopen`；**child_wait 被后代冒泡秒刷**（等子态与发送闸门形同失效）→ `activityEvidence.waitingChildren` 粘滞（冒泡只续命不换 kind）；**复活 seq 从 0 重编号撞旧游标** → 复活前 `MessageLogger.Clear` 清热层；**热驻 domain 主路径（默认开启）与 resume 路径漏接消息日志/终态落库** → 补注入 + 终态存；**读侧热层非空即不回退 PG** → 改为热层不足时按 seq 合并 PG（增量窗口仍只读热层）；**mailbox 留痕同步 PG 写阻塞发送方** → 改 goroutine 异步；**留痕取最早 100 条** → 改取最近 100；**复活脚手架漂移** → 补 lastWrites/heldSkills 清理，`subMeta`/`activity` 收尾改 `CompareAndDelete`（防旧 run 收尾误删复活条目）；前端：`before_seq=0` 上翻重复前插、看板「打开编排页」只改 URL 不切视图（补 URL→ref watcher）、`active` 状态渲染为灰点/英文原值、`fetchJson` 丢弃后端纯文本错误体（409 提示只剩 "409 Conflict"）。
    - 前置待决（已定）：
      - [x] git 策略：全程不 commit（2026-09-11 用户拍板）——执行者跳过计划各任务末尾的 Commit 步骤，评审用工作区 diff
      - [x] 执行分工：规划者只出计划，代码实施由其他执行者按本计划逐任务执行
    - 全局约束（所有任务遵守，详见计划 Global Constraints）：
      - 零新依赖；不动 `orchestrator.Status` 枚举、SSE 通道、压缩金字塔、mailbox 投递语义
      - 观测写（Redis 热写 / trace 留痕 / 终态落库）一律 best-effort，失败仅记日志不阻塞 ReAct 主循环
      - Redis 不可用全链路降级：写侧跳过、读侧回退 PG，端点不报错
      - 后端测试不依赖真实 PG/Redis（nil-DB no-op + fake 模式）；前端验收 = `cd web && pnpm build`（vue-tsc）+ 手动清单
      - 新代码注释中文，说明"为什么"
    - 任务清单（依赖序执行，格式 Files/Interfaces/checkbox steps，详见计划）：
      - [ ] **Task 1** `child_wait` 展示态：`waitForChildren` 上报等子信号（只换 kind，不刷 lastTS、不冒泡）
      - [ ] **Task 2** mailbox trace 钩子：`WithTrace` + Send 重构，邮件双写 `agent_events`（type=mailbox）留痕
      - [ ] **Task 3** Redis 热层：`redis_agentmsg.go` AgentMsgEntry/AgentMsgRedisStore（TTL 24h、cap 500、nil 安全）
      - [ ] **Task 4** MessageLogger 接线：ReActAgent 每条入史消息热写 Redis + dispatcher 五处终态 saveTerminalHistory 全量落 PG
      - [ ] **Task 5** 查询端点：`GET /sessions/:id/agents/:aid/messages`（热层优先 PG 回退，合并分页 + 留痕）
      - [ ] **Task 6** 复活与注入内核：`Tree.Reopen`（仅终态可复活）+ `InjectUserMessage`（投邮件 + pokeParent 唤醒）+ `ReviveWithMessage`（同 ID 重跑，种子=原任务+上轮结果+用户消息，通知父"复活返工"）
      - [ ] **Task 7** 直连端点：`POST /sessions/:id/agents/:aid/message` 状态机路由（waiting 注入/终态复活/running 409 ErrAgentBusy/paused·idle·meta 拒绝）
      - [ ] **Task 8** 提示词规程：DomainAgent 加【用户直连消息】处置段（先盘点自身+下游→重派/新派/纳入/答进度），MetaAgent 加复活返工感知段
      - [ ] **Task 9** 前端 API 层：AgentMessageItem/AgentMailItem/AgentConversation 类型 + getAgentMessages/sendAgentMessage
      - [ ] **Task 10** 树图基础：useTreeLayout（tidy 两遍法，零图库）+ AgentTreeNode（状态点/徽章/活动小字/hover 中断终止）+ AgentTreeCanvas（SVG 贝塞尔边 + 缩放拖拽适应）
      - [ ] **Task 11** 对话面板 AgentChatPanel：消息流（用户直连高亮/mailbox 灰卡/任务输入/assistant+思考+工具 chips/tool 折叠）+ 留痕 tab + 三态发送框（waiting 可发/running 禁用转圈/终态可发复活）
      - [ ] **Task 12** 编排主视图 OrchView + index.vue 接线（`?view=orch`、选中态 `?agent=` 同步、第三个切换按钮 🌳 编排）
      - [ ] **Task 13** 看板时间线化：useGoalTimeline（user/派发/完成/失败里程碑 + board.tasks 兜底）+ 任务目标折叠展开 + 旧 el-tree 编排区块换"打开编排页 →"入口 + 删 useRoleTree.ts
      - [ ] **Task 14** 总验证：后端全量测试 + 前端构建 + 手动清单 6 项（树图/三态发送/复活/中断终止/Redis 降级/中断恢复连续性）+ CLAUDE.md·TODO.md 最小补记
    - 验收口径：编排页树图层级与连线正确、点击任意 Agent 看全量对话与交互留痕；waiting 注入即时唤醒、终态复活重跑父知悉、running 发送禁用并可中断终止；Redis 停掉对话页仍可读（PG 回退）；看板目标时间线随事件增长且 events 空时有兜底
    - 不做：不引入图布局库（tidy 自绘）；mailbox 留痕不建新表（复用 agent_events）；复活不回溯父状态（父经邮件感知）；不扩 SSE（对话页 3s 轮询增量）；paused/idle 不可直连（paused 走监控页恢复，idle 经 MetaAgent 派发）；meta 不开放直连（走主对话通道）

13. **Capability 权限所有权与公司架构治理模型**（2026-09-14 立项讨论，**判定挂起：当前是负资产**；本项是设计备忘，非待办——满足"重启条件"前不实施）
    - **动机场景**：一个 Agent 单独管理云端服务器、独占 SSH 全部权限，其他 Agent 无权限访问，但 owner 可以把权限短期借出（Rust 所有权/借用语义抽象到领域级权限）。
    - **挂起判定理由（2026-09-14 架构核查）**：
      1. 场景未出现：项目无 SSH 工具、无运维域、无凭证存储——ssh/scp/telnet/nc/ftp 反而在默认命令黑名单里（全局硬禁，配置不可削弱）；
      2. 角色职责固定 → 权限需求是静态的，静态需求用 roles.yaml 白名单已正确表达；动态借用系统的边际价值只在"运行时需要临时越权"时才为正；
      3. 租约/审批/经纪执行是一整套活动部件，自带新故障模式（申请丢 mailbox 无人批、owner 热驻槽销毁、租约中途过期）——正是要避免的"不可见异常"换一批重来；
      4. 挂载点（Dispatch 钩子、mailbox 通道、增量 migration）不会消失，晚做成本不变。
      同期已落地的小加固见变更.md 任务 159（角色白名单硬门，默认关闭）。
    - **设计备忘（重启时按此实施，勿重新发明）**：
      - **分层模型（公司架构映射）**：资源层=capability 服务持有真实凭证（任何 LLM 碰不到密钥）；职能层=domain→capability 所有权登记（**owner 挂 domain 而非 agent 实例**——员工会下班，部门不会，当值实例代行审批权）；身份层=agent 实例持有部门内角色权限子集（roles.yaml 白名单重新解释为初始所有权分配，不推翻）；协作层=申请→审批→租约→审计→归还；制度层=系统静态策略高于任何 LLM（可借性/审批分级/职责分离——如"发起支付+审批支付"禁止同域持有）。
      - **已拍板的关键决策**：① 借用执行双模并存——代办（brokered，密钥不出边界，capability 服务代执行，只回传结果）+ 借调（短期凭证签发，SSH 证书 TTL/Vault OTP 式）；申请方说明模式，owner 审批时可降级（要借调只给代办）；② 借用流=**需求方申请、owner 审批**（非 meta 集中分配、非纯人工）；③ 独占借用采**宽松语义**——&mut 借出期间 owner 自己仍可用（责任唯一性让位于运维合理性），严格独占留作借出时可选项；④ 衰减原则：只能借出自己权限的子集，默认不可再转借（reborrowable 需显式）；⑤ 借用生命周期 ≤ owner：绑 TTL 或一次派发，session 终态自动回收（挂 CleanupSessionWorktrees 同款钩子 = Drop）。
      - **最小侵入挂载点**：强制执行点= `tool.Registry.Dispatch` 执行前（与任务 159 roleToolGate、approvalHook 同款 `SetCapabilityChecker(fn)` 注入，checker nil=零开销）；申请/审批通道= mailbox MsgRequest/MsgReply（现成）；owner 审批动作= owner 角色白名单加 `capability_approve` 工具；人工会签=复用 approvalHook；存储=新增 `capabilities`/`capability_leases`/`capability_events` 三表（纯增量 migration，不动旧表）；灰度=影子模式先行（只记录"若启用会拒绝"不拦截），观察无误伤再切真拦截。
      - **worktree 收编为特例**：worktree 机制本质是文件写所有权的 clone+回收（主仓写权归 meta，副本给子 Agent，合并门=所有者回收审查，base 漂移检测=可变借用冲突检测）。重启时把"派发到 worktree"表达为 `fs.write:<副本>` 所有权转移，worktree 不再是特殊机制而是 capability 模型的一种资源类型。
    - **重启条件**（任一成立即重新评估）：① 真实出现 SSH/云资源运维域需求；② 多 Agent 需共用不可信凭证；③ 系统走向多人/多租户。
    - **明确不做**：不拆 hub-spoke——`CanCall` 禁止 domain→domain 直接派发保留，meta 仍是治理层（个位数域规模下星型协调的可靠性优于对等部门网络；借用协议架在 mailbox 之上即可，无需对等派发）。

14. **会话三档控制（快速 / 探索 / 集群）+ 模式路由内核**（2026-09-14 立项讨论，同日二次讨论定稿"三档外壳+四模式内核"结构；设计备忘——第一批已落地（2026-09-15，范围与遗留见条内标注）；**2026-09-16 用户定向调整见下**；面向"普通人可用"产品目标：不同任务快速响应或大型多 Agent 完成）
    - **方向调整（2026-09-16 用户决策，第二批）**：三档全手动 `fast|daily|cluster`——`auto`（规则选档）退役，旧数据读侧映射 daily；**fast→doc_assistant**（文档助手顶层直达，补 escalate_gear；原 `chat` 角色与提示词删除）、**daily→domain**（DomainAgent 顶层直接执行，跳过 meta 专属注入，同样挂 escalate_gear）、cluster→meta 不变；默认档 `default_gear: daily`。同时新增**会话级思考强度**（off|low|medium|high，空=跟随角色默认；只覆盖本会话顶层 Agent；provider 热读取，运行中切换下一轮生效；随 MetaMemory 持久化；新端点 `POST /api/sessions/:id/thinking`）。Web 前端输入栏前置档位选择器改三档 + 新增思考强度选择器（并修复 ChatView 转发丢 gear 的既有 bug）。落地详情：`doc/变更.md` 2026-09-16「会话三档重构」。
    - **第一批落地（2026-09-15，A 组 12 任务 + 前端档位）**：档位枚举 `auto|fast|cluster` 全套——`gear` 原子字段 + `POST /api/sessions/:id/gear` 端点（枚举校验 400）+ `agent.default_gear` 配置 + MetaMemory JSONB 持久化与 restore 回填；规则选档器 `gear_selector.go`（闲聊信号→fast，**其余一律 cluster 零回归**；explore 留枚举未实现）；chat 轻量角色（`pkg/prompts` 登记 + roles.yaml `id: chat` 快模型低 thinking，fast 档直达对话跳过 roster/ledger wrapper）；meta thinking high→low；`escalate_gear` 工具 + 升档确认（复用 askUser 通道，槽占用即"稍后再试"；**只升不降**，手动切档任意向；gear 事件留痕含 manual/escalate 区分）；P0-2 steering 排队——running 非 child_wait 直连改邮箱注入 200{queued}（ErrAgentBusy 409 保留给注入失败路径，generate 前补一次 drain）；EnsureProjectDoc 异步化（cluster/auto 有界等 ≤2s，fast 不等）；翻译层①⑤（`eventStyles.ts` 中文状态短语 + `errorHints.ts` 可行动错误提示与"升集群档"按钮）；P2-6 摘要 hash 备忘（同输入复用不重调）；前端档位指示器（ChatHeader，探索档禁用标"即将上线"）。**遗留**：探索档全部切片（表格工具包 / ingest_file / run_code / P1-3 计划即产物）按档后续交付；选档器大模型化与自动降档维持"明确不做"。
    - **集群档切片落地（2026-09-17，第三批：提速与协作成熟度五件套）**：**P1-4**（轻量版，用户拍板"只唤醒通知不自动派发"）——依赖门拒派登记 depWaiter，前置任务全 done 时 boardUpdate 投 From=system 就绪消息 + 唤醒挂起父（`plan.go` `notifyDepWaiters`），拒派文案附"会自动通知勿重试"；**P1-5**——worktree 合并门 base 漂移改走 `git apply --3way` 回退链（预检在临时索引上跑：`--check --3way` 不模拟冲突，实证会把冲突标记写进主仓），仅真冲突拒绝；**C-2**（小改）——domain 提示词【里程碑播报】纪律（info + subject「里程碑:」前缀，每任务 ≤3 条）+ drainMailbox 新 live kind `milestone`（前端 kindLabel/kindPhrase 已映射）；**C-3**（双件全做）——call_sub_agents 同波 domain ≥2 波聚合（完成汇一条【整合纪要】，轻量模型按领域归并，dispatcher `SummaryMerger` + bootstrap `llmDigestMerger`，`batch_digest_enabled` 逃生舱）+ 智能唤醒（pending>0 且邮箱无未读时不翻态，末次完成或邮箱有未读必醒）。**顺带修复**：submit_plan 审批请求投递给挂起（awaiting_child）父 Agent 的死信——`WakeSuspended` 参数化 + `WithSessionWake` 接线（原先 pokeParent 够不到挂起会话，每子白等 600s fail-open）。落地详情：`doc/变更.md` 2026-09-17「集群档提速与协作成熟度五件套」。**遗留**：C-1 分层契约显式化 / C-4 推送改拉取（维持缓做）；混批非 domain 项不聚合。
    - **动机**：用户真实工作流 = 大任务先出大体设计 → 使用中一点点发现小缺陷再纠正；现状这套链路极其繁琐且执行时间久，平台用户不会等。日常三大场景验证：持续修改一份 Excel、读一份超大型文件、陪聊完善创意——三者形状完全不同，系统现在只认识 project 一种形状，每个日常需求都被迫穿重装。
    - **核心缺陷判定（2026-09-14 双路探查，均有 file:line 证据）**：所有任务被迫走同一条最重链路——12K 字符 meta 系统提示 + 40+ 工具 schema + thinking:high（实测单轮 22-40s，roles.yaml:38-40 注释自证），外加 WriteSpec 强制门 + submit_plan 计划确认门；**没有慢系统之外的快通道，也没有跑起来之后的纠偏通道**。
      1. **缺快通道**："轻任务直达"只是 meta 提示词纪律（meta_agent.go L131+），判断本身仍由最贵模型做；开工前强制 WriteSpec（dispatcher.go:2320，仅 scout/light 豁免）+ 计划确认（plan_confirm.go:33）多付 1-N 次 LLM 往返；【近期事件】超 8 条后每个 loop 迭代同步调一次轻量摘要 LLM（pipeline.go:357，120s 超时无缓存）；主循环同步写放大（每消息 Redis 2s 超时 message_log.go:38、每记忆事件 PG INSERT 5s 超时 pipeline.go:427）；SSE 500ms 轮询降采样把 token 流压成 2fps（stream_http.go:64）。
      2. **缺纠偏通道**：执行中子 Agent 拒收新消息（ErrAgentBusy，service_react.go:722）；对 meta 的注入只在无 tool_calls 的 drain 检查点生效（react_agent.go:1842），单次长 LLM 调用期间用户完全失声；纠正小缺陷只能 stop → ReviveWithMessage 拿原任务+上轮结果当种子重跑（service_react.go:1087）——纠偏代价=重做。
      3. **计划是门槛不是产物**：write_plan 是可选工具靠提示词自觉（plan.go:52 DAG 校验在代码层，但触发无强制）；计划确认 10min fail-open（无人值守形同虚设）；用户看到的不是可交互修改的设计稿而是倒计时审批框。
      4. **大任务并行交付链断**：worktree 合并门 base 漂移即拒（worktree.go:286-288），多域并行写码除第一个合入者外全部人工 rebase/重派，且 worktree 与热驻互斥（重派丢上下文）；依赖门是拒绝非排队（plan.go:118），靠 meta 用 22-40s 轮次反复重试推进；协作状态（mailbox/看板/契约）全在进程内存，重启即丢（单节点部署下非 P0）。
    - **统一设计框架：三档用户控制（外壳）+ 四模式能力组装（内核）**。三档与四模式是两条正交轴——档位=预算轴（用户愿意动用多大阵仗、等多久），模式=能力轴（任务需要什么工具与提示词）；**用户可见层用档位（普通用户零解释成本，直接管理时间与成本预期；行业佐证：Auto 模型选择/Deep Research 按钮/thinking 开关给用户的都是"档位"而非"模式"），能力模式退为内核实现**。
      - **用户可见三档**：
        - **快速档**：秒回问答，单轻量 agent，无门
        - **探索档**：边聊边改——steering 可打断、工件/文档能力、计划可见可改不强制审批
        - **集群档**：大任务多 Agent 编排，spec/计划门全装，预期 5 分钟级
      - **默认自动选档，三档为实体控制**：进来先自动选档（规则先行、小模型补充，误判成本=多一次交接而非失败）；档位指示器常驻可见、一键切换；升级信号明确时主动问一次（"这像大任务，预计 5-10 分钟，切集群档？"），降级不问；中途可升档（快速档聊成"帮我做个网站"→ 升集群档），反向不自动降级。纯手动死穴=普通用户系统性误判任务复杂度（选快档得浅答案、选集群档空等），故自动为默认、手动为覆盖。
      - **档位→内核模式映射表**（内核模式 = session 元数据 + 预设参数包：提示词集/工具白名单/门控开关/上下文策略；与 roles.yaml 角色白名单体系天然兼容，模式只是再加一层会话级预设）：
      | 档位 | 内核模式 | 提示词 | 工具白名单 | 门控 | 上下文策略 |
      |---|---|---|---|---|---|
      | 快速 | chat | soul.md+用户画像 ~3K | ≈空 | 无 | 全量历史 |
      | 探索 | artifact / document | 中量+工件操作说明 | 工件工具包 / ingest·search·read | 无（计划可见可改不强制） | 激进驱逐文件即状态 / 检索替代历史 |
      | 集群 | project | 现有 meta 全装 | 现有 40+ | spec+计划确认 | 现有金字塔压缩 |
    - **三大日常场景映射**（断点均已核实；场景→内核模式→档位）：
      - **持续修改 Excel → artifact 模式（探索档）**：现状表格能力为零（全仓库无 xlsx/excel/openpyxl，只能 RunCommand 写 Python 脚本，"第三列求和"都走写脚本→执行→读输出重型链路）；方向=表格工具包（read_range/set_cells/add_chart/list_sheets 结构化操作，同构扩展 WriteFile/EditFile 工件范式）+ 文件即状态（表格工具输出标记可驱逐，复用现有陈旧工具结果驱逐——10 轮前的读取结果毫无价值，当前文件状态重读即可）+ 会话粘性（热驻 domain 复用，跳过 meta 重路由）。
      - **读超大型文件 → document 模式（探索档）**：现状 `search_knowledge` 只能搜已入库知识，**没有摄取入口**；方向=新增 `ingest_file` 工具（文本提取 PDF/docx/纯文本 → retriever.Chunk 切块器已有 → embed → pgvector 已有，bootstrap.go:550-553 检索端已接线），摄入后问答走 search_knowledge 一次工具调用而非多 Agent 编排；"通读全文写总结"这类检索答不了的才动 map_sub_agents（32 项同构批量现成）——把编排题变成工具题。
      - **陪聊完善创意 → chat 模式（快速档）**：现状每句"再大胆一点"都过 12K meta + 40 工具 + thinking:high，22-40s 回一句话；方向=soul.md+画像极简注入、工具白名单≈空、thinking low、可打断（steering 价值最大场景）；evolveSession 用户偏好沉淀现成，恰好服务"懂我"。
      - 顺带覆盖：批量处理（100 张图压缩）map_sub_agents 能力已有，缺前端表达入口（纯 UI）；挂机长任务 Pause/Resume/软停止已有，缺进度聚合视图（看板数据已有前端未消费）。
    - **UX 翻译层补充包（2026-09-14 三次讨论增补）**：主干决定系统跑多快，这六件决定用户等的时候慌不慌、拿到结果顺不顺；全部挂载式前端/薄层工作，随档位切片顺带交付。
      1. **进度说人话**（三档通用）：事件流 32 种事件映射为自然语言状态（"正在读取报表→正在分析→正在生成图表"）；纯前端/轻映射层，数据全现成——大任务等待期焦虑主要来自"不知道它在干嘛"。
      2. **首会话体验缺口**（实测缺陷）：EnsureProjectDoc 在创建会话的 HTTP 同步路径内可能调 LLM 扫描项目，首个会话阻塞数秒~数十秒，新用户第一印象杀手；改异步——会话先建、后台扫描、好了再注入。
      3. **工件交付一等公民**（探索档）：ShowArtifact 已有（.bma/artifacts 落盘+展示），但"改完的 Excel 在哪、怎么下载、改了几版"对普通人不直观；文件类产出需明确预览/下载/版本入口。
      4. **撤销按钮**（探索档）：RestoreFile 已在 meta 白名单（文件快照恢复），升级为普通用户可见的"撤销上一步"；改 Excel 改坏了能一键回退，是普通人敢用的前提，比权限设计更能建立信任。
      5. **失败说人话**（三档通用）：LLM 超时上限 1800s、工具原始错误文本 → 可行动提示（"超时了 → 重试 / 升集群档"）；错误→行动翻译层。
      6. **run_code 执行器**（探索档底座）：代码作为参数直传（stdin/专用执行器）不经 shell 字符串，跨 shell 引号转义地狱（fixed_roles.go:36 `node -e` 软纪律的根因）从根上消失，且无需落临时文件；落地后"内联命令禁令"自然退役——该纪律是"用纪律补工具缺口"，不升级为代码级硬禁（沙箱黑名单 sandbox.go:40-43 只放 rm/ssh 类真危险命令，现状粒度正确；事实核查：代码层从未禁用 python -c，软纪律仅针对 code_assistant 的 node -e）。
    - **档位切换与记忆治理（2026-09-14 四次讨论增补）**：回答"低档接了大任务怎么办 / 中途切档记忆怎么约束 / 集群档记忆分散怎么优化"三问。
      - **A. 低档接大任务：升档机制**。关键决策=**升档判断交给正在干活的 agent 自己，不押进入口选档器**（入口只看到第一句话，agent 两轮后就知道任务多大，它才是最准的选档器）。
        1. 快速/探索档 agent 配唯一"逃生舱"工具 `escalate_gear(reason, task_brief)`：发现需要集群能力（多文件/多步骤/要派子 agent）时生成结构化交接摘要并触发升档确认；
        2. **升档 ≠ 重开会话**：复用 ReviveWithMessage 种子机制（原任务+已探明结论+交接摘要），快速档已做的调研转成集群档 meta 的初始上下文而非垃圾；
        3. 升档问一次、降档不问、**只升不降防乒乓**（任务不在两档间横跳）；
        4. 风险天然低：快速档 ≈ 无工具，接了大任务造不成破坏，只会答"这需要集群档"——软性失败不是事故；
        5. 入口选档器职责收窄为"第一眼像什么"，判断错了有 agent 自救兜底。
      - **B. 切档记忆约束：底账唯一、视图随档、交接摘要当锚点**。
        1. 底账不分档：PG agent_messages 历史与压缩状态是全档共享同一份账本，切档零数据迁移；
        2. 压缩金字塔本质是 Assemble 时的视图变换而非销毁——切档=换镜头不是搬数据，chat 全量历史与 project 压缩视图作用于同一份底账；
        3. chat 滚长后升集群档：首次 project 视图 Assemble 必触发一次大压缩（120s 摘要）——让升档交接摘要**兼任压缩种子**，一份成本两用；
        4. 切档=换系统提示词=前缀缓存作废，升档后第一呼全价——一次性成本，知情接受；
        5. 工件状态传递：探索档"文件即状态"，升集群档后子 agent 可能拿 worktree 副本改同一文件——交接摘要必须带**文件路径清单**（不是内容），经 spec 通道下发；
        6. 用户画像/soul 各档恒定；技能召回按新档白名单重跑一次（廉价）；
        7. 不自动降档再立一功：直接规避"集群态分布式上下文降回单人对话"这个无解的有损压缩——不让发生就不用解决。
      - **C. 集群档记忆分散：四步收敛**（定性：子 agent 私有上下文一半是隔离性的代价不该消灭，一半是真缺口；全部有现成挂载点）。
        1. **分层契约显式化**：三层已有——子 agent 私有工作记忆（transient）/ 共享事实层（黑板/WriteSharedMemory/PG 块记忆）/ 会话沉淀层（evolveSession）；缺的是纪律强制：**任何需跨 Agent 的信息必须显式升格到共享层，无隐式通道**——写进角色提示词+工具描述背书；
        2. **升格时机从完成时提前到里程碑**：现状子 agent 跑完才事实提取落库（saveBlockMemory），30 分钟的子 agent 第 5 分钟的关键事实兄弟与 meta 要等 25 分钟；启用 mailbox 里**预留未用的 MsgMilestone 类型**，子 agent 关键节点向黑板/共享记忆写中间事实——纯提示词纪律+钩子，侵入度低；
        3. **整合成本从 meta 轮次挪到后台轻模型**：N 个子回传 = meta 花 N 个 22-40s 轮次逐条消化；map_sub_agents aggregate=true 已证聚合回传可行——推广到异构：全部完成后先用轻量 LLM 把 N 份摘要预合并成一份"整合纪要"，meta 一轮看一份——集群档最实在的提速；
        4. **推送改拉取**：与其往每个子上下文塞共享内容（token 税），不如子 agent 轮间 drain 邮箱信号后按需拉取黑板切片——即 TODO#2"mailbox 降级为信号层"既有设计，两案合并实施。
        依据文档：原 `doc/计划_共享记忆一致性.md` 已删（机制已落地）；现行实现见 `doc/技术逻辑/05-工具系统.md` 与 `06-记忆与检索.md`。
      - **D. 两个近零成本优化点**：
        1. **模型随档分级**：快速档绑便宜快模型、集群档绑强模型；models.json 已有按角色绑定（model_ref），档位映射角色后基本纯配置——延迟成本双赢，P0-1 顺手做；
        2. **升档事件留痕**：每次 escalate/手动切档记一条 agent_events——选档器规则与"升档问一次"话术的调参数据源，没有它就是拍脑袋迭代。
    - **分阶段落地（按档交付，每档独立可用独立验收；侵入度标注，全部挂载式新增不拆主干）**：
      - **按档切片**：快速档 = P0-1 + 模型随档分级（D-1）；探索档 = P0-2 + P1-3 + 表格工具包 + ingest_file + run_code + 翻译层③④⑥；集群档 = P1-4 + P1-5 + 记忆治理 C-2/C-3；横向（全档）= 升档机制 A + 切档约束 B + 记忆分层契约 C-1 + 升档留痕 D-2 + 翻译层①②⑤ + P2-6 成本治理。
      - **P0-1 chat 模式 + thinking 降级**（侵入度低，大部分配置级）：meta 的 thinking:high 先在 roles.yaml 降下来立刻见效；chat 模式=瘦身 general agent（小提示词/工具子集/thinking low）绕开 meta 全装。
      - **P0-2 steering 纠偏通道**（侵入度中，三场景共同地基）：用户新消息从 drain 检查点升级为一级事件——loop 每次 LLM 调用前 drain 邮箱（现仅无 tool_calls 分支），进一步可 cancel 当前 LLM 调用注入消息带新指令重试；子 Agent ErrAgentBusy 改邮箱排队；复用 suspendGate/StopContext/sanitizeToolPairing 现有机制。
      - **P1-3 计划即产物**（侵入度中）：多步任务 plan-first 从提示词纪律升级为代码门；计划确认从倒计时审批框改为可交互设计稿（用户能改能批注，fail-open/fail-closed 按模式可配——project 模式可 fail-closed，chat 模式无门）。
      - **P1-4 依赖门排队化**（侵入度中）：checkDepGate 拒派改登记挂起，依赖完成 notify 事件自动唤醒；dispatcher 已有 notify channel 可复用。**已落地（2026-09-17，轻量版）**：登记 waiter + boardUpdate 就绪通知 + 唤醒挂起父；**不自动派发**（用户拍板改唤醒通知，见条首第三批）。
      - **P1-5 合并门放宽**（侵入度中，worktree.go 单点）：base 漂移先试自动 rebase/三方合并，真冲突才升级人工。**已落地（2026-09-17）**：`git apply --3way` 回退链，预检需在临时索引上跑（`--check --3way` 不模拟冲突）。
      - **P2-6 成本治理**（侵入度低）：事件摘要加缓存或调阈值、压缩摘要后台预跑；SSE 500ms 轮询改事件驱动推送。
    - **可复用地基清单（实施时先查这里，勿重新发明）**：陈旧工具结果驱逐与 8000 runes 落盘（react_agent.go）；retriever.Chunk + search_knowledge + pgvector 混合检索（bootstrap.go:550-553，KnowledgeTypeExternalKB 已预留）；map_sub_agents 32 项同构批量+聚合回传；domain 热驻 LRU；suspendGate/StopContext/Pause/Resume/软停止；mailbox MsgRequest/MsgReply；DAG 校验（plan.go:52，注意 internal/dag/dag.go 是 cron 会话调度器与编排无关）。
    - **风险与对策**：① 选档器误判→低档必须可中途升档（快速档兜底升级集群档），不追求选档准确；② 打断一致性→残缺 tool 配对由 sanitizeToolPairing 兜底，**真正的难点是打断有副作用的工具调用（文件写一半）——靠工具幂等/事务性兜底，不能靠 loop**；③ fail-closed 悖论（用户不点确认永不动）→ 不选边，按档配门（集群档可 fail-closed，快速档无门）。
    - **验收口径**（启动后补实测基线）：chat 模式简单问答首 token ≤5s（对照现状 meta 路径 22-40s）；运行中会话用户插话在下一 LLM 调用前生效（不再 ErrAgentBusy/失声）；Excel 场景 10 轮连续小改不触发每轮隐藏摘要 LLM（历史驱逐生效）；500 页 PDF ingest 后问答不走 map 派发；多步任务计划以可编辑产物呈现而非倒计时框；首会话创建响应 ≤1s（EnsureProjectDoc 异步化后，后台扫描不阻塞建会话）；探索档数据处理任务零 shell 内联命令（run_code 直传，无转义失败重试轮）；快速档接大任务触发 escalate 后集群档首呼即带交接摘要与文件路径清单（已做调研零重做）；集群档 N 子回传 meta 整合 ≤2 轮（整合纪要生效，对照现状 N 轮逐条消化）。
    - **明确不做**：不拆 hub-spoke 拓扑（同 #13 决策）；不做邮箱/看板持久化（单节点部署下是负资产，重启失忆留作已知限制，咬人再按 #13 重启条件评估）；不引入完整 DAG 引擎或重写编排层；不做选档器大模型化（规则先行，小模型仅补充）；不自动降档（规避集群态→单人态的无解有损压缩）；不建分布式记忆织物（单会话派发上限 30、建议并行域 2-3 个，四步收敛足够）；探索档不做通用 Office 全家桶，表格先行（docx 已有插件路径）；不把内联命令纪律升级为代码级硬禁（沙箱黑名单只放真危险命令，python -c 从未被代码层禁用，保持现状粒度）。
15. **提示词结构工程：集群档自身瘦身（构成计量 → 工具收窄 → 延迟加载 → 手册按需）**（2026-09-14 立项讨论；设计备忘——第一批已落地（2026-09-15，范围与遗留见条内标注）；#14 的姊妹篇：#14 解决"别什么任务都穿重装"，本项解决"集群档那身重装本身太重"）
    - **第一批落地（2026-09-15）**：①构成计量——`react_agent.go` 每轮 `[prompt-stats]` debug 一行（sys/tools/hist/dyn）+ 首轮 info 分段明细（persona/env/role_base/discipline/skill），pipeline Assemble 段（compressed/events/filemap）同样计入；②meta 工具收窄 **40→22**（roles.yaml：去直接执行类 WriteFile/RunCommand/ReadMedia、角色管理类、项目刷新与记忆类、插件管理类；保留 ReadFile/EditFile/RestoreFile + 新增 SearchInFiles 收尾小改四件）+ **roleToolGate 默认开启**（config `role_tool_gate_enabled: true`；硬门闭包 = 角色静态 tools ∪ 该角色可见插件工具并集——防 meta 的 web_search 被误拦；逃生舱改回 false 即回软过滤）；⑤版本钉 `prompts.Version`（现值 20260915-1，语义改动必须 bump）+ 启动日志一行；⑥成本可见（TokenMetricsCard 会话累计行：总 token/耗时/轮次，复用 `GET /sessions/:id/efficiency`）。**遗留（维持"不抢跑"）**：③工具 schema 延迟加载（load_tool 两级制）、④角色手册按需注入；⑤金标准回归 eval 仍人工跑（test/eval 需真实 LLM 花费，不进 CI）。
    - **动机与根因**：#14 三档落地后快速/探索档绕开了 meta 全装，但集群档映射的仍是"现有 meta 全装"——12K 字符系统提示 + 40 工具 schema（实测单轮 22-40s，roles.yaml:38-40 注释自证）的每轮固定成本原封不动，且被**轮次数 × Agent 数双重放大**（meta 派发+N 轮消化+汇总，每个子 Agent 各背一份全装提示词）。集群档"笨重"的本质不是 Agent 多，是每轮推理的门票钱太贵。
    - **核心判定**（估算，待第 1 条计量验证）：40 个工具 JSON schema 按每个 200-500 token 估算 = 8K-20K token，**可能超过系统提示本身**，且每轮、每个 Agent 全量重发——工具 schema 是比角色正文更大的砍刀目标。
    - **改进动作（按收益/成本比排序，全部挂载式不拆主干）**：
      1. **前置件：提示词构成计量**（侵入度低，一切瘦身的前置）：现有 stable hash 日志（任务 131①）只回答"缓存变没变"，回答不了"哪块占多少"；在 Assemble 处加构成报表——身份段/工具 schema/记忆块/动态段各占多少 token、按角色输出。没有它，后续刀法砍多少、砍得对不对都是拍脑袋。
      2. **meta 工具收窄：摘重留轻，不是全摘**（零代码纯配置，最该先做）：meta 职责是编排，不该直接跑重执行；用刚落地的 roleToolGate（默认关闭，变更.md 任务 159）给 meta 配 ~15 个编排工具白名单（派发/邮箱/计划/spec/看板）——**摘重执行（RunCommand/run_code/测试类），留轻读写四件（ReadFile/EditFile/RestoreFile/搜索类）用于收尾小改**；schema 占用砍半以上；附带收益：40 选 1 → 15+4 选 1，工具选择准确率上升；防 meta 顺手把大活自己干了的行为漂移，靠工具描述写明"仅收尾小改" + 提示词纪律背书。
      3. **工具 schema 延迟加载**（收益最大，侵入度中高，放集群档切片后期）：两级制——常驻核心工具 + 其余只挂"目录"（名称+一行描述，数百 token），模型需要时调 `load_tool(name)` 把完整 schema 注入后续轮次（MCP tool search 同思路）；loop 需支持工具集轮间动态扩。先用第 2 条顶着，本条不抢跑。
      4. **角色手册按需注入**（侵入度中）：fixed_roles.go 长角色文拆成核心身份（恒定 ~1-2K）+ 场景手册（按任务检索注入 1 篇）；机制全现成——skills.yaml 声明层 + AGENTS.md ≤4K runes 注入槽（任务 131⑦）即"索引常驻、正文按需"范式，角色文拆块挂同一注入机制，不发明新轮子。
    - **收尾小改双路径（2026-09-14 场景追问增补，修正第 2 条的一刀切表述）**："任务完成后用户说改一行字"是最高频跟进动作，一刀切全摘执行工具会把它逼上"派发子 Agent 改一行字"的最重链路，恰与本项目标背道而驰；两条路：
      1. **热驻直达（首选）**：集群档完成后的时间窗口内，跟进消息不过 meta，直接投递热驻中的干活 worker（上下文完整，一次 LLM 调用 + EditFile 完事；忙时靠 #14 P0-2 邮箱排队，不再 ErrAgentBusy），结果按既有里程碑/事实机制落库抄送共享层；机制不新造 = #14"会话粘性（热驻 domain 复用，跳过 meta 重路由）"从探索档推广到集群档收尾；路由判断用规则（同会话 + 完成时间窗 + worker 空闲），不用 LLM；
      2. **meta 轻读写兜底**：热驻过期（LRU 挤出/重启）时 meta 用保留的轻读写四件自己动手，一轮解决；判断为多文件/要跑命令才升级派发。
    - **配套两点**：
      5. **提示词回归评估**：角色提示词版本钉住 + 关键场景金标准回归（test/eval 目录现成），拆提示词后跑一遍防角色行为悄悄退化——瘦身的质量兜底。
      6. **用户侧成本可见**（翻译层⑦，补入 #14 UX 翻译层）：P2-6 是系统侧成本治理，普通用户要的是"这单花了多少、为什么慢"——会话级 token/耗时摘要，事件流数据现成，纯前端聚合。
    - **验收口径**（实施时补实测基线）：meta 白名单收窄后单轮提示词 token 降幅 ≥40%（构成报表前后对照）且编排决策不回归（金标准 eval 全绿）；集群档典型任务（3 子 Agent）端到端 token 成本可量化下降（效率审计 Tab 支路成本表对照，任务 131⑨现成）；load_tool 落地后非常驻工具首次调用成功率不劣于现状（目录描述足以让模型选对工具）；角色手册拆分后叶子角色关键场景 eval 全绿。
    - **明确不做**：不做 worker"完成即冻结、唤醒从摘要恢复"——与 domain 热驻 LRU 复用直接冲突，热驻已控制常驻规模，单节点部署下是负资产；不重做前缀缓存机制——三层分级 + stable hash 已做（任务 131①），本项只砍构成；工具收窄不做硬编码——走 roleToolGate 配置，角色职责边界调整是配置事不是代码事；快速/探索档不做手册按需——那两档提示词本来就小，不值得检索层开销。
    - **与 #14 的关系**：#14 集群档切片（P1-4/P1-5/C-2/C-3）解决轮次数与协调拓扑，本项解决单轮门票钱；两者独立落地互不阻塞，验收共用同一份构成报表（第 1 条）。
16. **跨场景盲区七条（并发锁 / 模型降级 / 隐性信号 / 重启讣告 / 重连续播 / 数据遗忘 / 档位漂移）**（2026-09-14 立项讨论；设计备忘——第一批已落地（2026-09-15，范围与遗留见条内标注）；#14/#15 未覆盖的横向坑，按杀伤力排序，每条带最轻对策）
    - **第一批落地（2026-09-15，七条全做）**：1.乐观锁——EditFile/WriteFile 可选 `expected_mtime`（写入前 stat 比对秒级容差；冲突=工具结果级错误并列出当前 mtime 提示重读，不中止循环；未提供保持 advisory）；2.fallback 链——models.json `role_bindings[].fallback`，主模型出错（非 ctx 取消）依序试备胎全败返最后错误；观察回调由 agent 层注入（会话事件 + slog，model 包不反向依赖 agent）；3.隐性信号——`gear_signals.go` 只落 `gear_signal` 事件不改行为（fast 终态 ≤5min 后行动动词追问 / cluster 启动 ≤30s 取消）；4.重启讣告——interrupted 恢复分支 best-effort 查最近 agent_events/最后派发拼"上次任务断在 X"System 事件（nil-DB 静默）；5.重连续播——`streamSession` 页面可见期间持续重试（指数退避封顶 30s）、隐藏暂停、网络恢复即连；断档由快照全量替换兜底**零新端点**；恢复可见/联网时再拉会话与面板数据；6.按源删除原语——`DeleteBySource`（DELETE WHERE meta->>'source'）落库层原语，ingest_file 未做不接工具；7.热驻槽带档位——domainSlot 记 gear、复用比较不符跳过（空 gear 按匹配处理防误杀存量槽）。**维持明确剔除**：成本熔断/预算墙不做。
    1. **跨会话并发改同一文件无锁**（杀伤力最高）：三档设计全是单会话视角，普通人真实用法是多会话并行——会话 A 集群档子 Agent 改 `report.xlsx`、会话 B 探索档也在改 = 后写覆盖前写，无检测无提示；worktree 隔离只管派发内部，跨会话是真空。最轻对策：编辑类工具加乐观锁（EditFile 携带读取时 mtime/版本，写入前校验，变了报冲突而非覆盖），工具层单点改，侵入度低。
    2. **模型故障无 fallback 链**：#14 D-1 模型随档分级后坑被放大——快速档绑的便宜模型限流/宕机 = 最高频入口直接瘫痪。models.json 支持按角色配 fallback chain（主挂切备胎继续跑 + agent_events 留痕）；翻译层⑤只翻译错误，不解决停摆。
    3. **选档误判的隐性负反馈信号缺失**：#14 D-2 升档留痕是主动数据，用户被误判档时不点报错、只会沉默流失。被动信号两条：快速档答完立刻被追问"能帮我实际改一下吗" ≈ 选低了；集群档启动 30s 内被取消 ≈ 选高了；落 agent_events，是选档器迭代的真实数据源。
    4. **重启蒸发无讣告**：#14 明确不做协作状态持久化（正确，单节点负资产），但集群档 5-10 分钟任务跑一半进程重启 = 无声蒸发。只做讣告、不做全持久化：集群档关键里程碑复用 D-2 落 agent_events，重启后扫到未完成态主动告知"上次任务断在 X，要续吗"——几行代码换用户信任。
    5. **锁屏/断线重连续播**：移动端锁屏 10 分钟 SSE 早断；session_events 已落库（migrations 003），缺的是前端重连后补播断档期间事件——纯前端 + 薄接口；不做则"挂机长任务"对移动端用户等于黑盒。
    6. **ingest 数据的归属与遗忘**：#14 `ingest_file` 切块向量化进 PG 后，"忘掉这份文件"删不了；低成本预留——摄取时块记录带来源文件/会话字段 + `forget_file` 按来源删块；设计时不留，上线后补不动。
    7. **热驻实例的档位漂移**（小坑，一行对策）：热驻 LRU 里的 domain agent 带旧档提示词与工具集，切档后若被复用即串味；对策 = 热驻键带档位/模式，切档自然不命中、自然新建。
    - **明确剔除**：成本熔断/预算墙不纳入（2026-09-14 拍板）——stall 判定（任务 131②）已覆盖"卡住不动"，"活蹦乱跳烧钱"场景现阶段不防，咬人再议。
17. **领域注册表：领域精准拆分与跨会话复用（domain_profile + 文件事实反向注册 + 记忆成链）**（2026-09-14 立项讨论，explore 探查定案；设计备忘——第一批已落地（2026-09-15，范围与遗留见条内标注）；目标场景：今天做完支付模块 → 明天新会话"再改下支付"秒级命中原领域、复用块记忆链；领域跨子项目精确寻址文件，新增文件自动并入）
    - **第一批落地（2026-09-15，方案五件全做）**：①domain_profile 复用 global_knowledge（`KnowledgeTypeDomainProfile` + `UpsertDomainProfile`，meta={domain,display_name,aliases,files[],subproject,created_at,last_used,source}，embedding=goal 语义指纹，**零新表**）；②派发匹配——`SetDomainProfileHook`（dispatcher 与 store 解耦，bootstrap 接线）：任务文本 + spec FileList 提取路径 ∩ 档案 files → 命中归一化 + 冷复活种子注入（档案摘要/文件清单/记忆链拼进 task，逐文件 stat 剔除已删）；未命中照旧自由命名；**热驻/同名复用路径先于档案匹配**（档案只管跨会话冷复活）；③记忆成链——`QueryBlockMemoryByDomain`（按 meta->>'task_domain' + archived=false，created_at 倒序 LIMIT n）；④文件清单自动维护——saveRawBlockMemory/saveFacts 收尾旁路 union files_modified（幂等去重，失败仅日志）；⑤DomainPartition 种子导入——EnsureProjectDoc 成功后逐分区 upsert（source="project_md"），RefreshProjectDoc 同步更新。**遗留（维持"明确不做"）**：merge_domains 人工修正入口（先文档级流程）、领域档案 UI 管理页。
    - **现状三缺口**（2026-09-14 探查，均有 file:line 证据）：
      1. **"同一个领域"没有权威身份**：`call_sub_agent` 的 domain 是 LLM 自由命名（dispatcher.go:2343），无注册表无归一化；系统另有第二套结构化拆分 PROJECT.md `DomainPartition{Name,Purpose,Files}`（project.go:168-172），只作提示词注入（react_agent.go:1782-1784），**两套命名互不校验**；同名复用只认字符串精确匹配。
      2. **领域↔文件映射只活在易失载体里**：块记忆 meta 已落 `task_domain` 与 `files_modified`（dispatcher.go:5033-5044，新增文件同样被 recordFileWrite 记录，dispatcher.go:692-734），**事实数据都在，但没有任何一条 SQL 按领域名反查**——knowledge_store.go 全部查询以 session_id 为根（:263-291）；spec 的 FileList 键绑死 parentID（含 session 前缀，spec.go:288-294），新会话不可寻址。
      3. **跨会话复活路径为零**：同名 domain 复用要求同会话+同父+热驻池命中（dispatcher.go:2437-2500），重启后池空只能新建；agent_tree_nodes 持久化了 domain 名（agent_tree_store.go:147）"可见"但不可"复活"为可复用实体。
    - **题眼：精准复用靠文件集合事实，不靠名字**。LLM 自由起名必然漂移（"支付模块"/"支付"/"payment"），指望命名一致是系统里最不可靠的假设；匹配主键 = **文件路径重叠度**（确定性、毫秒级、零 LLM 调用），领域名 = 展示层标签，语义向量 = 无文件信号时的兜底。
    - **方案五件（全部挂载式，不动派发主干）**：
      1. **领域档案 domain_profile**：复用 global_knowledge 加 `knowledge_type='domain_profile'`（pgvector + KnowledgeStore.Save/Search 全现成，零新表）；meta = {显示名/别名集/**文件清单**/子项目路径/创建与最后使用时间}，embedding = goal 语义指纹；**首次派发完成时从 files_modified 事实反向注册**——档案是事实的沉淀，不是声明。
      2. **匹配流程（dispatcher 轻 hook）**：meta 派发"支付模块" → 任务涉及路径 ∩ 档案文件清单 → 命中即复用领域身份；同会话走现有热驻/同名复用路径，**新会话冷复活** = 新 agent 实例 + 注入档案摘要/文件清单/记忆链当种子；匹配 = 一次 PG 查询 <100ms，不是一轮 LLM；未命中 → 新领域，完成时注册。
      3. **块记忆成链**：补一条按 `meta->>'task_domain'` 精确召回、按 created_at 排序的 SQL（索引模式照抄 idx_global_knowledge_domain，001_init.sql:66）——"某某时间支付逻辑完成"→"某某时间支付完成 xxx 修改"按时间自然成链，复活时整条召回。
      4. **文件清单自动维护 = 跨子项目与新增文件的答案**：saveBlockMemory 落库旁路把 files_modified **union 进档案清单**（幂等去重），新增文件自动并入；清单是路径数组不限单根，天然支持多子项目（session 单 work_dir 只是"打开项目"的锚点）；复活时 stat 校验剔除已删路径防档案腐化（照抄 spec.go:275-282 的 stat mtime 模式）。
      5. **两套命名合一**：PROJECT.md DomainPartition 从提示词材料升级为注册表**种子来源**（EnsureProjectDoc 生成时导入）；派发命名在 dispatcher 侧归一化匹配注册表——meta 照常随口起名（不改提示词纪律，改了也守不住），归一化代码做；人改 PROJECT.md，档案随 RefreshProjectDoc 更新，可修可并。
    - **拆分精准度：宽进、校准、可修**。派发时不设卡（避免新摩擦）；dispatcher 归一化——文件重叠超阈值 → 回执"已并入已有领域 X"；完成时按 files_modified 事实校准档案，**越用越准**；提供 merge_domains 级人工修正入口（先文档级流程，工具后补）。
    - **侵入度**：档案注册/匹配/更新 = 中（挂 KnowledgeStore 旁路）；反查 SQL = 低；dispatcher hook = 低-中；派发流程、黑板、热驻全部不动。
    - **与既有设计的关系**：#15 热驻直达是"分钟级"复用，本项是"跨会话永久级"复用——同一两级缓存连续体（热驻池 → 领域注册表），不重复建设；同时补上 #14 C-1 分层契约里"共享事实层"一直缺的持久化实体；领域复用后同领域跨会话并发概率上升，#16-1 乐观锁成为前置依赖。
    - **验收口径**：第一天完成支付模块 → 新会话"再改下支付"零 LLM 调用命中档案（<100ms）、注入记忆链含上次"支付逻辑完成"条目；再次完成后块记忆新条目按 task_domain 反查成链；领域档案文件清单含多子项目前缀路径、修改中新增文件完成时自动并入；PROJECT.md 重组后档案跟随更新；复活时已删文件从清单剔除不注入。
    - **明确不做**：不改 meta 自由起名入口（归一化在 dispatcher 侧做，提示词纪律不可靠）；不做全量依赖图分析（clusterByDeps 启发式够用，project.go:675）；不接 #13 权限所有权（仍挂起）；不做领域档案的 UI 管理页（先跑通机制，可视化后补）。
18. **全项目缺口复查八条（装机 / 数据生命周期 / 质量门 / 提示注入 / 通知 / 绑定地址 / 多端 / 多租户预留）**（2026-09-14 全项目探查定案，均有 file:line 证据；设计备忘——第一批已落地（2026-09-15，范围与遗留见条内标注）；视角：普通人可用的平台，不只编排链路）
    - **第一批落地（2026-09-15，八条轻对策）**：1.装机——install.ps1 交互填 OPENAI_API_KEY（占位符跳过）+ 自动生成 BMA_API_TOKEN + 启动后探活 /api/health 与 /api/capabilities 逐项 [OK]/[FAIL]（含修复提示）；能力自检端点 `GET /api/capabilities`（llm/postgres/redis/embed/plugins/workdir 六项，全部廉价检查**不发真实 LLM 调用**——严格启动模式本身即连通性证明；每项 {ok,missing,detail,hint}）+ settings 页能力自检面板；2.数据生命周期——`data.*` 配置：`knowledge_archive_days`（0=关，opt-in）每日 tick 归档 block_memory/external_kb；logs/tool_outputs 保留期清理（0=默认 30/14 天，负数=关）启动+每日；会话导出 `GET /api/sessions/:id/export`（zip：session_history/events/agent_messages/agent_events 四份 JSON + workspace/.bma 产物树，2000 文件/64MB 上限）；记忆导出 `GET /api/export/memory`（未归档 global_knowledge JSONL + user_profile.md + skills_learned/）；**导入端点后置**；3.最小 CI——`.github/workflows/ci.yml` push/PR 即跑 backend vet+test 与 web 构建；**nightly integration 未配：test/ 模块已重建 37 个 `_test.go`（`test/coding`/`test/api`/`fixtures`，31 文件带 `integration` build tag，需 PG+Redis 共享容器；2026-09-24 复核，与 #1 "全部跑通" 一致），nightly job 待挂回；-race 需 C 编译器不开**；4.untrusted 围栏——`tool.WrapUntrusted`（`<untrusted_data>` 围栏 + 围栏标记转义防逃逸）接入 mcpbridge 与 HTTPGet/HTTPPost（只包外部源，本地工具不包）+ meta/domain 提示词【数据围栏纪律】（Version bump）；5.通知——`notify.webhook_url`（空=关）+ `webhook_events`（默认 [completed,error]；实际状态枚举无 failed）60s 同会话同状态去重、3s 超时 best-effort；前端 document.hidden ∧ 终态 → 浏览器 Notification（settings 页申请权限）；6.默认绑 `127.0.0.1:10010`（局域网需显式 `HTTP_ADDR=:10010`，.env.example 已注明）；7.移动端——history 页 <768px 卡片化（md 断点卡片列表，桌面表格不动；只做列表，页面级移动重构维持不做）；8.owner 纪律写入 CLAUDE.md 硬约束（凡新建表/新字段统一带 owner 列）。**遗留**：导出恢复（导入）端点、nightly integration job、装机向导的插件 docker build 显式清单——均后置。
    - **先记录已核实无缺口的四件**（防重复检查）：migrations 启动自动幂等执行，代码内嵌 DDL 为准（bootstrap.go:167,881-893，schema.go 全 CREATE IF NOT EXISTS），migrations/*.sql 仅手动同步路径；技能学习闭环完整接线——会话末 SessionEvolver 产出技能包落文件+PG+向量（evolver.go:29-191），Meta/子 Agent 派发时向量预筛 top-3 注入（bootstrap.go:641-671），管理 API 齐全；TUI 与 web 共享同一 bootstrap/编排链路（cmd/tui/main.go:157 复用 bootstrap.Build）——三档落地时 TUI 自动继承，无需单独设计；密钥分发模板补缺合理（install.ps1:21 无 .env 才从 example 复制、不覆盖现场，skills_learned 同理保留）。
    - **八条缺口（按对普通人的杀伤力排序，每条带最轻对策与侵入度）**：
      1. **装机链路多处手动断点，普通人第一公里就翻车**（探查判定最致命 #1）：首装 .env 只给模板，LLM key 必填、BMA_API_TOKEN 空则 fail-fast 拒启（config.go:506-507）；插件能力还要手动 docker build 四个镜像 + compose 起服务（Makefile:59-64、plugins.yaml），缺了只在日志打一行、工具从 Schema 静默摘除（manager.go:284-291,519）——用户装完大概率"起不来或能力残缺而不知"。对策：装机向导（install.ps1 交互式填 key + 连通性校验）+ **能力自检面板**（启动后一页列清每个能力可用/缺什么/怎么补，把静默缺席变显式信号）；联动 #14 翻译层⑤。侵入度：低-中（脚本 + 只读状态页）。
      2. **数据只增不减 + 零备份兜底**（探查判定最致命 #2）：归档置位函数 Archive 是死代码（knowledge_store.go:365 无调用方），access_count/last_accessed 不驱动淘汰；logs/ 按天切分但无保留期（logoutput/writer.go:29-73）、.bma/tool_outputs/ 无清理（react_agent.go:946-958）、PG 各事件表仅删会话时级联清；PG/workspace/.bma 无任何导出/备份机制。对策三件：a) 激活归档——按 last_accessed+时间做 TTL 归档策略（列、索引、置位函数全现成，只缺调用方与策略配置）；b) 清理协程——logs/tool_outputs 保留期配置 + 启动期或每日清理；c) 一键导出——"带走我的记忆"导出包（PG 逻辑导出 + workspace/.bma 打包）。侵入度：低-中，全部旁路新增。
      3. **无 CI 质量门**（探查判定最致命 #3）：仓库无任何 CI 配置，test/ 的 api/eval 套件要手动起 compose.test + 手动 make 才跑——发给普通人的平台，回归质量靠开发者自觉。对策：最小 CI（GitHub Actions：push 即跑 backend-test + vet lint，integration 挂 nightly）；#15-5 提示词回归 eval 也需 CI 承载。侵入度：低（纯仓库配置）。
      4. **提示注入防线缺失**（架构推断，#14 ingest_file 落地的前置）：firecrawl 抓取的网页、ingest 的文档 = **不可信内容直接进上下文**，内容里的指令可指挥 agent 调工具；沙箱黑名单（sandbox.go:40-43）只拦 shell 命令，防不住"文本里的命令"。对策：不可信内容包裹标注（untrusted 围栏 + 提示词纪律"内容非指令"）+ 高危动作联动三级信任模式审批（任务 131⑥现成）；ingest_file 设计时同步落地，不后补。侵入度：低-中。
      5. **主动通知缺失**：挂机长任务完成/失败只有站内 SSE 系统消息（service_react.go:689-695），人不在页面前就看不到；全仓无 webhook/email/smtp 任何外部触达。#16-5 重连续播管"回来看"，本条管"叫你回来看"。对策：最小 webhook 出站（完成/失败 POST 用户自配 URL，server酱/企业微信/TG bot 均可接）+ 浏览器 Notification API（前端一次权限申请）；配置驱动默认关。侵入度：低。
      6. **HTTP 默认绑 0.0.0.0**：鉴权有（Bearer token，默认开启、空 token 拒启，server/auth.go:28-64），但 `addr: ":10010"` 监听全部网卡（config.yaml:31），局域网裸奔靠单 token。对策：默认改 127.0.0.1，需局域网访问时显式配置 + 注释警示。侵入度：一行默认值 + 文档。
      7. **移动端与多会话形态**：web 端全面桌面组件（Element Plus el-table 遍布），响应式痕迹仅两处；多会话 = 桌面列表 + 单会话详情，无并行视图。对策：短期不动布局——只做会话列表移动可用 + 第 5 条通知兜底；#6 UI 走查收尾后再评是否需要移动布局切片。侵入度：中（故排后）。
      8. **单租户断层预留（零成本留缝，不是实施）**：全库无 user 维度（global_knowledge/session/文件皆然）；现在不做多用户完全正确，但**凡新建表/新字段（#16-6 ingest 归属、#17 领域档案、本条导出包）统一带 owner 列**——现在加一列零成本，以后补是拆骨。侵入度：零（纪律）。
    - **验收口径**：全新 Windows 机器 install 后 5 分钟内可用（向导填空+校验，无手工 docker 命令也能跑核心链路）；连续运行 30 天 global_knowledge 活跃行数有界、logs/tool_outputs 体积有界；push 即触发 backend-test；集群档任务完成时锁屏手机收到浏览器/webhook 通知；默认配置起服后外网不可达（127.0.0.1）；导出包在新机器可完整恢复会话+记忆+工件。
    - **明确不做**：不做多用户完整改造（断层预留 ≠ 实施，#13 仍挂起）；不做移动端原生应用/页面级移动重构（短期通知+列表够用）；不替换日志系统（按天切分够用，补清理即可）；不做插件自动构建编排（docker build 保留手动，向导里给显式清单即可——自动化构建链是另一个项目）。

19. **经验沉淀治理四件套（技能目录收敛 / 写入门 / 库存整理 / 块记忆修复）**（2026-09-16 落地；**块记忆部分 2026-10-19 永久停用，见条末**）
    - **落地**：A meta 提示只列经验技能 top-N（`skills.meta_catalog_top`，配置 `list_skills(query=)` 检索其余）；B 满库拒新建（`skills.max_count`，evolution_log `skill_dropped`）；C 每日/手动整理（`skills.consolidate_threshold` + `POST /api/skills/consolidate` + Web「立即整理」）；D 块记忆写入近邻去重（同域 cosine ≤0.15 更新既有行）+ `last_accessed` 修复（INSERT/BumpReuse）+ 事实提取头 4000/尾 2000 + `agent.block_memory_facts_max`。
    - **第二轮补丁（同日晚，用户定向"只沉淀改动的关键逻辑与信息"）**：块记忆触发门 `hasSubstantiveChange`（无文件改动+纯只读任务不沉淀）+ 提取失败/为空不回退原文 + 提取 prompt 跨任务复用判据 + salvage 失败原文不落库；存量 13 条 `[failure` 垃圾行 archived。
    - **观察点**：块记忆日增量是否显著下降（基线 1067 行 / ~35 天 ≈ 30 行/天）；沉淀是否只剩真改动结论；技能库增长曲线是否被压平（`learned_skills` enabled 数 / evolution_log skill_dropped 频次）；整理质量（skill_merge 是否误并、skill_archive 是否误归档——两者都可手工恢复：enable + 文件仍在 `config/skills_learned/`）；块记忆增长速率（1067 行基线，观察增量是否显著放缓）。
    - **遗留**：B 的「与 project_lessons 跨库判重」未做（项目经验无向量）；技能归档不自动恢复；~~块记忆存量行去重/`last_accessed` 回填/批量整理~~——**2026-10-19 块记忆写入永久关停、存量行物理删除，以上块记忆项全部作废**（见本文件末「近期遗留」与 `doc/技术逻辑/06` §6.4）。
20. **Claude Code 上下文管理机制借鉴四件（底账 append-only 纪律 / 压缩生命周期钩子 / 记忆两级配额 / 失败分支整支剪枝）**（2026-09-23 立项**同日落地**，实现见 `doc/变更.md` 2026-09-23 条 + `doc/技术逻辑` 06/04 章；此处只记观察点与遗留。调研触发点：CC"路径 A/B 失败被丢弃、经验本地留存、下次推理需要时回灌"的实现方式——结论：非单一功能，是四机制复合）
    - **核心观念（本项全部子项的立意）**：Claude Code 里"丢弃"从来不是删除，只是**剥夺窗口占用权**；经验的价值 = 被蒸馏成一行索引 + 可随时取回的细节，模型不需要记住任何事，只需要知道"去哪取"。BMA 侧对应物基本齐全（压缩金字塔 ≈ auto-compact，已代码级证实为 Assemble 只读视图、只写 agent_compress_states：pipeline.go:319-369/689-711；meta_memory ≈ auto memory；黑板 ≈ structured note-taking；session_history/session_events ≈ CC 的 append-only jsonl transcript——**最后一项名不副实**：两表写入是 delete-then-insert 全量重写，复活路径还物理删子 Agent 快照，纪律违反恰好发生在存储层，见①排查）。差距大头在纪律与钩子——故本项 = 三处写入点归档改造 + 轻量钩子挂载，零新表起步（归档走同表标记列）。与 #7（CC 子 Agent 机制借鉴）、#10（Hermes/Codex）不重叠：那两个是协作与执行切面，本项是上下文与记忆切面。
    - **① 底账 append-only 纪律**（侵入度低；2026-09-23 全仓排查已完成——结果非零，须改造）
      - 排查结论（代码级证实）：#14B"压缩金字塔=视图变换非销毁"**属实**（压缩只写状态不动消息）；以下三处是真实删除/覆盖点——
        1. **复活路径删快照**：ReviveWithMessage → DeleteMessages 物理删该子 Agent 上轮 run 的终态快照（dispatcher.go:1280 → messages_store.go:115-121；守卫仅删含"/"的子行，会话级行保留作恢复源）。调度主干例行 DELETE，不属"用户显式删除"例外——**它正是 ④ 返工场景的底账，不补归档则 ④ 做完也是漏的**；
        2. **话题切换整树 wipe**：EndCurrentTopic → DeleteNodesBySession（orchestrator/tree.go:445 → agent_tree_store.go:108-117）。删前有节点快照返回 + 话题摘要写 sharedKV 留痕——补"wipe 必留摘要"规矩即可，不动代码；
        3. **重写式写入**：SaveMessages/SaveEvents delete-then-insert 全量覆盖（messages_store.go:59、session_store.go:138；session_events 每轮结束重写）——旧版行物理消失，按 append-only 严格语义违规，改"旧版移归档（同表 archived 标记）"或修订立规措辞二选一。
        - 边缘不处置：dag_jobs 按 id 删（dag.go:173，DAG 管理端点，与记忆底账无关）；DeleteSessionData 7 表级联（session_store.go:214-227，用户显式删会话）——后者留在验收口径允许的例外内。
      - 规矩（写入 CLAUDE.md）：任何上下文剪枝（压缩/重派/rewind 类操作）只改视图或标记，不物理删行；失败分支的完整轨迹永远 SQL 可查——这是其余三件的地基，CC 的 rewind/compact 均不删 transcript 同款。
      - 验收：改造后历史数据物理删除点仅剩"用户显式删除会话级联"一处；规矩入 CLAUDE.md；压缩/重派/复活发生后失败轨迹可用 level SQL 查回。**顺序约束：本件必须先于 ④ 落地**（④ 的失败轨迹留底账依赖本件补归档）。
    - **② 压缩生命周期钩子三件**（侵入度低-中；CC 对应物 = PreCompact/PostCompact hooks）
      - **压缩前快照**：150K 阈值触发压缩时，把当前任务账本 + 拓扑名册 + 未读工具链快照随压缩事件落 agent_events（指针+版本号，不存全文——账本本来就在 PG，防 agent_events 体积通胀）；防 CC 社区著名事故同类（anthropics/claude-code#34674：压缩时**未提交的 Edit 改动（git 追踪文件）被静默回退到 git HEAD**；Write 新建文件、Bash 写入、已提交改动均不受影响——是物理丢改动，不是"忘掉改到一半用陈旧内容覆盖"）。
      - **压缩后热改动重注入**（CC 对该事故的实际解药，初稿漏借本次补上）：压缩完成后按"最近改动文件清单"自动重读回灌——≤5 个、最近修改优先、单文件 >5K tokens 只回路径引用（CC 官方 context-window 页 "What survives compaction" 文档化；总量预算 ~50K 出自第三方源码分析 POST_COMPACT_TOKEN_BUDGET=50_000，官方未文档化）；项目 CLAUDE.md 类文件与记忆索引从盘重注入。BMA 可行性现成：session_events.tool_path+timestamp 持久可查、FilesModifiedFromHistory 轨迹现成（内存热层 lastWrites 仅 run 内 8 条不落库，跨 run 靠 PG 重扫）。快照是"记录"、本条是"解药"，两件配套才算对齐 CC。
      - **压缩后审计**：压缩事件落 before/after 体积与摘要本体；对标 CC PostCompact（v2.1.76+，收 compact_summary payload，无决策权仅 follow-up），BMA 版为用户脚本可配钩子位。拦截分寸校正（官方文档核证）：PreCompact 否决（exit 2 / `{"decision":"block"}`，block 能力 v2.1.105+，事件本身 v1.0.48+）对 manual/auto 两种触发**同权**，官方无 matcher 权限差别——"只拦 auto"是社区自律约定，不是 CC 硬限制；且 issue #50467 报告 v2.1.105–114 auto 路径 PreCompact 实际不触发（stale 关闭未修）——CC 该机制自身尚在 flaky 期，BMA 自建钩子不受影响。本件采纳社区分寸作 **BMA 自律约定**：manual 不可拦、auto 可拦。
      - 与 #5 子项 2 关系：那是用户控制面（auto/manual 双模式 + TUI /compact），本件是机器钩子面，叠加不冲突；建议 #5 子项 2 先落，本件挂其压缩入口复用。
      - 验收：任意压缩发生后可回答"压掉了什么、账本当时在什么状态"（agent_events 可查）；压缩后热改动清单重注入生效（追问改到一半的文件能答出磁盘当前状态）；压缩后 domain 拓扑身份块按既有每轮注入机制自动恢复（现状已有，回归确认即可）。
    - **③ 记忆两级配额**（侵入度低；抄纪律不抄文件）
      - 范式来源：CC auto memory = MEMORY.md 索引（前 200 行/25KB 启动注入）+ topic 文件按需 Read + **超限写成功但返回错误逼模型重写索引**（官方 memory 页已文档化：近限 reminder、超限 error 逼重写、超限部分下次加载丢弃，errors#memory-index-is-over-its-read-limit——此句初稿曾被第三方审计判"未证实"，经核证维持原文）；#15④ 角色手册已立"索引常驻、正文按需"同范式（skills.yaml 声明层 + AGENTS.md 注入槽），本件是该范式在记忆层的应用。
      - 动作：meta_memory/global_knowledge 层加"索引槽"——每会话启动注入限定行数的一行式沉淀索引（配置项 `memory_index_max_lines` / `memory_index_max_runes`，对标 CC 的 200 行/25KB）；详情行照旧走向量召回，检索端不动。BMA 是 DB 方案：不抄 jsonl 文件路径、不抄 MEMORY.md 文件名，只抄**两级结构 + 配额 + 超限逼重写**三件套。
      - 与 #14 C-1 关系：C-1 分层契约缺的"共享事实层持久化实体"的最小补。
      - 验收：会话启动注入的记忆 token 有上限且可配（prompt 构成报表依赖 #15①——现状 logPromptStats 仅 react_agent.go:1268 日志行、无端点无工具，验收前须先建）；索引槽超限时写侧收到重写指令而非静默截断；存量 meta_memory 行无需迁移（索引槽从新写入开始累积，存量行由向量召回兜底）。
    - **④ 失败分支整支剪枝**（侵入度中，四件中唯一动派发主干；CC 对应物 = rewind 检查点 + /branch）
      - 现状痛点（按实情重写，替代初稿）：#14 已记录"纠偏代价=重做"——ReviveWithMessage 重跑时旧 run 消息**已被物理删**（dispatcher.go:1280 → messages_store.go:115-121，见①排查），新上下文只带【上一轮结果+上轮错误】摘要种子（dispatcher.go:1251-1256）——失败轨迹两头不靠：活跃上下文只剩二手摘要，底账 SQL 不可查。**真实病灶是"底账被删"而非"上下文被污染"**（初稿"留在活跃上下文收注意力税"对 revive 路径不成立）。CC 侧经济学参照：官方 best-practices 对"同一问题纠正超 2 次"的建议是 **/clear + 更具体的初始提示词**（不是 rewind——rewind 定位是恢复对话/代码状态）。
      - 动作：domain 会话**逻辑检查点**——派发时 + 里程碑时快照任务账本（落 agent_events）；失败处置三选对齐 CC rewind 菜单语义：
        1. **剪枝重派**（对齐 restore both）：账本回滚到检查点 + 活跃上下文在轮边界截断（sanitizeToolPairing 残对兜底），失败轨迹移出活跃上下文、留底账（与 ①联动，① 归档先行）；
        2. **同支续跑**（现状语义保留，错误轻微时仍是正确选择）；
        3. **分叉重派**（对齐 /branch，v2.1.77 由 /fork 更名）：新支重跑，旧支归档——CC 的 /branch 只复制 transcript、不动磁盘文件（继承表无 worktree 项）；BMA worktree 副本机制是超出 CC 的加分项（旧支 worktree 保留可考古），旧支入口挂编排页 #12 Task 13 看板时间线（useGoalTimeline.ts）。
      - 默认策略：剪枝重派为默认（零用户决策），meta 经既有里程碑/邮件机制感知"某域剪枝重派"。
      - 验收：失败域重派后活跃上下文不含上轮失败过程（prompt-stats 前后对照）；完整失败轨迹底账可查（与 ① 联动验收，① 未落则本条不验收）；分叉支旧支可经编排页 resume 考古；剪枝不误伤进行中工作——双重兜底（底账不动 + 账本快照可回滚），截断点只选轮边界不选轮内。
    - **端到端验收场景**：集群档 3 域并行、1 域失败——重派后该域活跃上下文零失败残留、meta 收到剪枝通知、失败轨迹编排页可查、压缩发生时可回答"压掉了什么"。
    - **明确不做**：
      - 不抄 jsonl 文件方案——BMA 的 PG 底账比文件更强，抄的是纪律不是载体；
      - 不做用户可见的 rewind UI（CC 的 Esc Esc 菜单）——先落机器侧剪枝，人机界面缓做（编排页 #12 已是自然载体）；
      - 不做 CC 全套 30 钩子总线——只落与压缩相关的 PreCompact/PostCompact 两个；SessionStart/Stop 类钩子位已有 MetaMemory 注入与 evolveSession 对应，不重复建设；
      - 不做 CC 的 auto memory 自动写记忆（模型自主决定记什么）——BMA 已有 evolveSession 显式沉淀管道，两套并存会打架，只借其两级配额；
      - rules 路径作用域按需注入（CC `.claude/rules/*.md` 的 `paths:` frontmatter）**列观察不做**——BMA 沙箱面是权限语义，加载语义价值低，咬人再议；
      - 不做 CC 式"跨主机 resume"（session 文件搬家的多机接续）——单节点部署下负资产，#14 明确不做协作状态持久化的决策不变。
    - **落地摘要（2026-09-23）**：① messages_store 尾差追加+archived 标记 / session_events seq 幂等 / DeleteMessages→ArchiveMessages / CLAUDE.md 硬约定；② 压缩前快照+热改动重注入+compaction 审计事件（与 #21①②③ 合并落地）；③ memory_index.go 双配额 200 行/25K rune+超限重写指令+围栏丢弃（与 #22③ 合并）；④ failure_prune.go 检查点（派发+里程碑）+剪枝重派默认/同支续跑/分叉重派三选。
    - **观察点**：压缩事件 SQL 可答"压掉了什么、账本当时什么状态"；记忆索引超限时模型是否主动整理旧沉淀（观察【记忆索引超限】指令响应率）；剪枝重派后 prompt-stats 前后对照（活跃上下文零失败残留）；历史数据物理删除点是否仅剩会话级联一处（定期 SQL 抽查）。
    - **遗留**：话题切换 wipe（DeleteNodesBySession）按 spec 不动代码只立规矩；fork 的编排页时间线入口（useGoalTimeline）留 #12 前端缓做。
21. **Kimi Code 压缩管线借鉴（笔记三件套 / 回灌内置指引 / 压缩质量门 / 会话恢复中间层 / thinking 压缩取舍 A/B）**（2026-09-23 立项**同日落地**（①-④；⑤ 记档未跑），实现见 `doc/变更.md` 2026-09-23 条 + `doc/技术逻辑` 06/04 章；此处只记观察点与遗留。与 #20 是姊妹篇：#20 借 CC 的"结构"，本条借 KC 的"管线细则"）
    - **动机**：#20② 给了压缩"钩子位与快照"，但没定"摘要怎么写、压缩后模型去哪找细节、质量怎么兜底"；KC 的 changelog 恰好把这套细则全部公开过——机制同源（reserved_context_size 50K ≈ 现状 150K 阈值同构；micro compaction ≈ 任务 131③ 陈旧驱逐等价），细则可直接移植。
    - **① 压缩笔记三件套格式标准**（侵入度低）：压缩摘要 prompt 从自由摘要改为结构化模板——【已定决策】【后续步骤】【可预见的障碍】三字段（KC v0.23.0 同款；其演进史正是"只记下一步 → 补三件套"，直接抄终点不抄弯路）；TodoList/看板注入段随摘要保留（KC v0.41.0 同款，#5 子项 2 已要求保留看板段，本条核实即可）。
    - **② 压缩前后提示词纪律两件**（侵入度低，纯提示词）：
      - **压缩前预算提醒**：触发压缩的那轮先给模型一次"自盘状态"的提示再生成摘要（KC v0.41.0 同款）——摘要质量的前置增益；
      - **压缩后回灌指引**：压缩后系统提示内置"精确细节查 agent_events/session_history，历史轨迹 SQL 可查"（KC 压缩后指引"查阅会话事件日志"同款）——把 JIT 回灌做成内置纪律，补上 #20① 底账纪律的回灌端闭环，不靠钩子不靠模型自觉。
    - **③ 压缩质量门两条**（侵入度低）：**无摘要重试**——压缩响应不含摘要块即重试一次（KC v0.3.0 同款）；摘要必须出现在压缩后的交接文本中（KC v0.15.0 同款）。**压缩事件留痕**——compaction 作为独立事件类型落 agent_events（KC wire 的 CompactionBegin 事件 vocabulary 同款；并入 #20② 事件 schema，不重复设计）。
    - **④ 会话恢复三层连续体补中间层**（侵入度中；#17 增补）：BMA 复活路径现状两级——热驻池（分钟级 LRU）与领域档案（跨会话永久级，#17）；缺"会话 resume 时子 Agent 实例状态+上下文恢复"这一中间层（KC 官方明文：恢复会话还原子 Agent 实例状态与上下文历史）。动作：会话 resume 时对树中未终态/终态不久的 domain 实例按 (session_id, agent_id) 从 agent_messages/agent_tree_nodes 重建热驻槽或冷复活种子——#17 档案匹配管跨会话冷复活，本条管同会话内 resume，同一连续体两个入口。**边界**：只还原"落库数据已够"的会话历史，不新增持久化面（TODO#14 明确不做协作状态持久化的决策不破）。
    - **⑤ thinking 压缩取舍 A/B**（侵入度低，eval 实验）：KC 默认跨轮保留 thinking（`[thinking] keep="off"` 可关）与 CC"压缩时丢弃重插轮次 thinking"是两家相反押注。BMA thinking 恢复后（#8 观察点）必然面对同一选择——两案各跑一轮 eval（#8 P2-1 UGit 基线现成），按"压缩后任务续跑准确率/一次通过率"数据拍板，不做理论判断；不引入 KC 的全局 keep 开关，拍板后按档/角色定。
    - **⑥ KC 差距反向佐证（记档不实施）**：KC 无蒸馏记忆层（无 auto memory/MEMORY.md）、无 AGENTS.md per-directory 嵌套与 `paths:` 作用域、PreCompact 只观察不可拦——BMA 的 meta_memory（#20③）、沙箱面、#20② 的 auto 可拦设计在对应维度领先或更完整，本条仅作立项信心记录。另留两个观察点：KC `/import` 跨会话导入（CC 无；若 #17 跑通后仍有"整段历史搬运"需求再评）、wire 事件 vocabulary（若 agent_events 未来做事件回放可借鉴）。
    - **端到端验收场景**：长集群档任务自然触发压缩——摘要三字段齐全、看板段保留、压缩后追问细节时模型主动查事件日志（真机观察）、compaction 事件编排页时间线可见；重启 resume 场景子域上下文还原（对照现状重启即失忆）；两案 thinking eval 数据留档。
    - **风险与对策**：三件套模板增量 <200 token，相对 150K 阈值可忽略；压缩前自盘增加一轮 LLM 延迟——每会话低频发生且可用轻量模型跑摘要（llmDigestMerger 通路现成），收益 > 成本。
    - **明确不做**：不重做压缩触发内核（阈值/reserved 余量沿用现状）；不给用户暴露 thinking keep 底层开关；不做跨会话 `/import` 命令（#17 种子注入已是受控版跨会话搬运）；不用 wire 事件 schema 重写 agent_events（只借事件类型枚举思路）。
    - **落地摘要（2026-09-23）**：① 摘要三件套模板（【已定决策】【后续步骤】【可预见的障碍】+【文件要点】保留）；② 压缩前自盘 preamble + 压缩后回灌指引（"查 agent_events/session_events，SQL 可查"）；③ 空摘要重试一次再降级 + 摘要必出现在压缩后视图 + compaction 事件留痕；④ RestoreSessionDomains 会话 resume 中间层（热驻槽重建）。
    - **观察点**：压缩三件套齐全率/无摘要重试率（compaction 事件 SQL 可算）；重启 resume 场景子域上下文还原对照（旧=重启即失忆）。
    - **遗留**：⑤ thinking 压缩取舍 A/B 未跑（两案各一轮 eval，与 #22⑤ 日常档压缩后续跑准确率同批省一轮，按数据拍板）；⑥ KC 差距反向佐证（记档已完成不实施）。

22. **ContextEngine 分档槽位（三档引擎分化 + 失败隔离 + announce 边界协议 + 展开式召回）**（2026-09-23 立项**同日落地**（①-④；⑤ 标尺待前置报表），实现见 `doc/变更.md` 2026-09-23 条 + `doc/技术逻辑` 06/04 章；此处只记观察点与遗留。与 #20/#21 同族姊妹篇：本条借 OpenClaw/Hermes/LCM 的骨架）
    - **动机**：现状一套压缩逻辑打三档——快速档要响应速度（纯裁剪就够）、日常档居中、集群档要长会话无损召回（摘要 DAG+按需展开）；"压缩误伤快速档体验"的老顾虑靠 if-else 补丁而非架构解。OpenClaw 2026.3.7 把 context engine 做成独占插件槽（ownsCompaction 契约 + 失败隔离 quarantine→降级 legacy），证明正路是把"引擎"做成可替换件；Hermes/LCM 给出三档各自的具体形态与数字。
    - **① 引擎槽位与三档分化**（侵入度中）：定义 BMA ContextEngine 接口（assemble/compact/afterTurn/prepareSubagentSpawn/onSubagentEnded 五钩子，对标 OpenClaw 子集）按档装配——快速档=纯裁剪引擎（零 LLM：旧 tool result >200 字符→stub + 截断，Hermes Phase 1 同款）；日常档=safeguard 单摘要引擎（handoff 摘要 + qualityGuard，与 #20②/#21 合并落地）；集群档=LCM 式引擎（摘要 DAG：leaf 800–1,200 tok/condensed 1,500–2,000 tok、fanout 8/4、常驻 30–100K、大文件 >25K tok 外置换 ~200 tok 探查摘要）。配失败隔离：引擎异常/契约失败→隔离并降级日常档引擎，报错留痕不静默。
    - **② announce 边界协议**（侵入度低-中，集群档子 agent 边界）：派发前上下文预算（对标父 fork 硬顶 100K，超限转 isolated 不硬灌）；子 agent minimal 提示词面（人格/用户画像不入子上下文）；回灌走规范化 announce（Result+Status+Notes+统计行）+ 逐级上灌纪律（DomainAgent 只见直接子级，跨域走黑板——与 #2 正交，不动 mailbox）；回灌预算公式（Hermes：静态封顶 vs 父剩余余量×0.5÷子数、floor 2K，取小）。
    - **③ 记忆信任分层**（侵入度低，并入 #20③ 设计，不单独立项）：provenance 标记（untrusted 结构性禁止进 curated 层与自动注入）+ 召回循环防护（被召回内容结构标记、不再反向提取为新记忆）+ trigger 式注入（score 阈值 + 每轮上限 3 条）——上下文注入防泄漏的完整参照。
    - **④ 展开式召回**（侵入度中，集群档长会话）：老段折 DAG 摘要挂黑板/会话，agent 遇摘要点派**只读**子 agent 沿链展开原文取细节（答案 ≤2K tok + delegation grant token cap + TTL + 结构性禁递归——子 agent 只持低层展开工具）；与既有 salvage 失败注入合成完整记忆环（失败主动重注 + 成功按需展开）。
    - **⑤ 快速档/日常档体验标尺**（2026-09-23 补；堵住"分档只有引擎形态没有体验标尺"的空白——#20④/#21④/#22②④ 结构上不适用快速/日常档，没有数字就无法回答"这轮升级对两档是增益还是误伤"）：
      - **快速档**（体验=快、便宜、不被压缩打扰）：
        1. 首 token 延迟预算：端到端首 token 与"前置环节合并耗时"（提示词补全 L0–L2 + 决策层分诊/gear 影子 + 记忆索引注入）先观测 1 周定基线再定阈值——数据源现成（session_logs 各 layer 调用日志 + gear_signals 事件），超预算落事件不硬拦；
        2. 零 LLM 裁剪验收：快速档会话压缩侧零 LLM 调用（①纯裁剪引擎的生效判据——现状压缩管线三档共享 150K 阈值+LLM 摘要，快速档触发即误伤，"压缩误伤快速档体验"老顾虑的量化判据）；
        3. 注入占比上限：快速档 prompt 构成报表（依赖 #15①，未建）中系统注入（记忆索引/画像/soul）占比设上限，防速答被注入淹没；
      - **日常档**（体验=压缩后不失忆）：
        1. 压缩后续跑准确率：压缩后首轮任务一次通过率 + "刚才改到哪"细节追问可答率进 eval（#8 P2-1 UGit 基线现成，与 #21⑤ thinking A/B 同批跑省一轮）；
        2. 压缩质量门达标率：三件套齐全率/无摘要重试率（#21①③ 口径，compaction 事件落 agent_events 后 SQL 可算）；
        3. 热改动重注入命中率（#20② 第三子件的日常档验收侧）：压缩后追问改到一半的文件能答出磁盘当前状态的比例；
      - 验收：两档各有 SQL/报表可答的体验数字；快速档延迟超预算可经事件归因到具体环节；日常档压缩前后对照数据留档。
      - 明确不做：不做快速档硬延迟熔断（先观测后定阈值，避免误伤）；不暴露引擎选择开关（档位语义不动）；不给快速档加任何同步 LLM 前置（决策层影子已 GoObserve 异步，新增前置一律同纪律）。
    - **顺序与依赖**：① 挂 #5 子项 2 压缩入口、快照/质量门与 #20②/#21①②③ 合并实施一次；② 独立可做，先于①的集群档部分见效；③ 随 #20③；④ 依赖 #17 档案与黑板，最后做；⑤ 为度量层，随①落地后开始累积基线（报表前置 #15①）。前置件：#5 子项 2 → #20①（归档）→ #20②/#21 → 本条①② → ④。
    - **明确不做**：不做 OpenClaw 全 9 钩子总线（只取五钩子子集）；不做第三方引擎插件 SDK（先内部三档自用）；不做 LCM 全层级联（incrementalMaxDepth=1 够用）；不改 #14"不做协作状态持久化"决策；不替 #2 黑板两件剩余（mailbox 改造另案）。
    - **落地摘要（2026-09-23）**：① ContextEngine 五钩子 + fast/daily/cluster 三引擎（FastTrimEngine 零 LLM stub / SafeguardEngine 现状 / DAGEngine LCM 参数 leaf 1200·condensed 2000·fanout 8/4·常驻 30-100K·大文件探查摘要）+ QuarantineEngine 失败隔离（engine_quarantine 留痕）；② announce 信封+回灌预算公式（min(4K,150K×0.5÷子数) floor 2K）+fork 硬顶 100K 转 isolated；③ 随 #20③ 合并；④ expand_memory 只读展开器（delegation grant 8K tok+3min TTL+答案硬顶 2K+结构性禁递归）。
    - **观察点**：快速档压缩侧零 LLM 调用（engine_quarantine/compaction 事件无 fast 会话 LLM 足迹）；引擎隔离事件出现频次（出现=该 agent 已降级 daily）；expand_memory 命中率与答案截顶率。
    - **遗留**：⑤ 快速档首 token 延迟基线/注入占比上限与日常档压缩后续跑准确率（待 #15① prompt 构成报表，先按观察点 SQL 累积，与 #21⑤ 同批 eval）；引擎 AfterTurn 的 fast stub 只动请求视图副本（跨 run 持久化瘦身未做）。

23. **决策层（DecisionLayer）抽象与六个切入点（Jev 范式：类型化决策 + 置信度分级 + 影子先行）**（2026-09-23 立项同日落地，实现见 `doc/变更.md` 2026-09-23 条；此处只记观察点与遗留。立场：学范式不接死外部 API——provider 可插拔、默认走现有 lightweight 模型通道；Jev 发布仅一周、数字为厂商自评，正确架构是带升级机制的级联而非替换）
    - **核心原则（Jev 工程学翻译成本仓库纪律）**：硬规则（沙箱/配额/幂等/审批/终止条件/FailureKind errors.Is/salvage 防污染闸）永远留确定性代码；决策层只做灰区判断与建议；候选集由代码持有（结构性防幻觉）；按后果分级置信度阈值；影子先行、对拍达标才晋级强制；永远保留旁路（决策层故障=回退现状行为，不阻塞链路）。
    - **① 抽象与接线**（侵入度低，零行为变更）：新包 `backend/internal/domain/decision`——`Decide(ctx, Request{State, Questions[]}) (Response{Answers}, error)`，三原语 Choice/Score/Noul，每答案带 confidence；provider 二实现：LLM 兜底（委托 `CallLightweightWithRetry` factory.go:835 + parseStrictJSON 严格解析——newIntentArbiter bootstrap.go:1099-1137 的"类型化输出+confidence<0.6 拒判"范式直接泛化）+ 外部 HTTP（TypeSafe 兼容，config.yaml 顶级 `decision:` 节，默认关）；模型槽位走 roles.yaml 新增 `decision_model:` 节（与 lightweight_model 平级，resolveBaseConfig 加 `case "decision"`，未配置回退 lightweight——白拿缓存/绑定/热更新/日志）；行为参数入 config.yaml agent: 节（`decision_shadow_enabled` 默认 true、`decision_timeout_sec`、per-决策点 thresholds）；消费侧注入照 WithFactExtractor 模式加 `WithDecisionLayer`。
    - **② 影子模式与晋级机制**：agent_events 加 `type='decision_shadow'`（零 DDL——type 自由文本；role=决策点名、content=答案 JSON、input=实际路径取值、output=对照结果；调用日志走 session_logs Meta.layer=decision，logLightweightCall 同款）。晋级标准：单决策点影子对拍满 7 天或 ≥200 样本、准确率≥该点阈值且延迟达标，才允许该点切强制；逐点独立晋级，不做全量开关。
    - **③ 六个切入点（按价值排序，行号为 2026-09-23 核实）**：
      1. **任务级意图分诊**（现状空缺，价值最高）：挂 `sendMessageFull` 的 enhanceUserInput 同位（service_react.go:4073 前）——现有 prompt_enhance.go 四层管线只覆盖短指令 IntentKind，任务级意图无前置（MetaAgent 靠 meta_agent.go:30-41 提示词纪律硬解）。产出 Choice(任务性质=速答/单agent/多域编排)+Choice(所需工具面)+Noul(需澄清?)，低置信→触发 ask_user 而非硬猜；只做建议与澄清触发，不自动改档。
      2. **失败处置路由**（现状只有一条硬规则）：挂点 runSubAgent:3871-3902 失败消息组装处与 runSubAgentWithAutoRetry:3952——除 auto-retry（kind=error+非 domain/meta+ctx 存活、仅重跑 1 次）外，重派/降级/收口/挂起的分支选择全交父 LLM，代码里无 kind 分派路由表。决策层出 Choice(retry/redelegate/escalate/suspend)+confidence，影子对拍父 LLM 实际选择；failureKindOf（:5062，纯 errors.Is）保持 rules-first 不动，决策层只做不可分类兜底。
      3. **派发门灰区补充**：dispatchOne:3047-3056 规则簇之后——注意 checkRoleTaskFit（:2614，需求信号正则×roleHasTool）与 checkTaskPathsFit（:2669，路径×沙箱前缀比对）**已存在且为高置信硬拒**（2026-09-18/19 两轮修复产物），决策层只补规则覆盖不到的需求信号（needs_browser/needs_mcp/needs_vision 等灰区拦截建议），先影子。
      4. **黑板摄取打分**：siblingUptakePipeline.Assemble（blackboard_uptake.go:98）Query 后 rank 前 + injectScopedRecall（dispatcher.go:6006）——现 topK=3 + outcome/复用/新近规则排序（rankBlockMemory:5940）、无独立 runes 预算，决策层做相关性 Score 筛选，影子对拍现有排序。
      5. **沉淀门/打捞门省流**：saveBlockMemory:5761（hasSubstantiveChange 规则门保留为硬底）后加"值得提取"Noul 预判，省无效 LLM 提取调用；salvage.go:71 同款（kill 场景跳过已是规则版先例）。
      6. **gear 档位建议（只读）**：gear_signals.go 已只落事件不改行为——决策层并行给档位建议落影子；**auto 自动选档 2026-09-16 已退役（gear.go:24），本期决策不破，永不做自动选档**；escalate_gear 用户确认卡流程不动。
      - 顺带确认（#20② 数据源）：压缩后热改动重注入的最可靠数据源是 agent_events（append-only、tool_call 的 input JSON 含 path+occurred；lastWrites 内存 8 条即清、session_events 是快照语义，均不可靠），重放需直接 SQL 不走 Pipeline（LoadEvents 有 DefaultEventLimit）。
    - **验收**：Phase A 影子期任意决策点可经 SQL 回答"决策层怎么想、实际怎么走、分歧多少"；decision provider 故障时链路零阻塞（超时/解析失败→回退现状行为）；Phase B 晋级点行为变化有前后对照数据。端到端：短模糊消息触发任务级分诊与澄清（而不是 MetaAgent 硬猜）；一次失败派生的处置建议与父 LLM 选择的对照行可查。
    - **观察点（2026-09-23 落地后）**：①影子期各点分歧率（`SELECT role, output, count(*) FROM agent_events WHERE type='decision_shadow' GROUP BY 1,2`，mismatch/(match+mismatch)）——分歧率低的点优先晋级；②切入点 1/2 的"实际怎么走"离线对拍（手工关联 sub_agent_dispatch / mailbox 后续动作，未建视图）；③影子期 lightweight QPS 上升幅度（决策与摘要/提取共用槽位）；④enforce 点晋级后行为前后对照（Phase B 数据）。
    - **遗留**：①对拍视图（决策行 ⋈ 实际路由/父选择）未建；②HTTP provider 仅形态兼容未联调真实端点（默认关）；③Phase B 晋级全靠人工改 config `decision_points.<point>.mode`（无自动晋级——对拍达标才允许，刻意不做自动开关）。
    - **明确不做**：不接 TypeSafe 外网 API 为唯一依赖（默认 lightweight 兜底，外网 provider 默认关）；不做自动选档/自动派发；不替换任何硬规则；不动 #3 退役方向（探索预算/连杀指纹不复活）；不新增表（影子行复用 agent_events）。

24. **冗余清理三批：死代码删除 / 平行拷贝合并 / 文档保鲜**（2026-09-24 立项，**同日完成：三批 26 项全做 + 顺手修两项，落地实录见条末**。来源：三探查代理全量审计 + 逐条人工复核（grep/读码/TODO 原文对照）裁决"预留 vs 真实冗余"；只收确认的真实冗余，预留项列入豁免清单防下轮审计重提）
    - **豁免清单（已裁决为预留/有意设计，不动）**：① `ReviveFork`（failure_prune.go:130）无生产入口——#20④ 遗留明确"分叉重派的编排页时间线入口留 #12 前端缓做"，预留待接非冗余；② `ExecuteChild`/verifyloop 原型（dispatcher.go:5281，注释自承未接线、有意保留）；③ external_kb 摄入管道（retriever/hybrid.go IngestDir 无生产触发）——功能未接通非冗余，接通或标注未启用另议；④ `internal/dag` cron DAG 产品线（预留）；⑤ Redis AgentMsg 子存储（bootstrap.go:791 编排页热层，活）；⑥ checkpoint（failure_prune）与 compaction（compaction_hooks）双快照——同表不同语义（回滚点 vs 压缩取证）；⑦ 技能双召回通道（常驻目录 + goal 预筛，渐进披露有意设计）；⑧ 黑板复用 global_knowledge 表（设计决策）。
    - **批一·零风险删除（死代码）**：
      1. `MarshalResult`（dispatcher.go:6410，零调用方，注释所指 blades 工具响应链不存在）；
      2. 死常量对 `mailboxReturnDumpRunes`/`mailboxReturnDigestRunes`（dispatcher.go:6294-6298，announce 重构残留，实际用 announce.go:24,32 同值常量）；
      3. `injectRecalledMemory`（dispatcher.go:6162，生产零调用、9 处调用全在 dispatcher_test.go）——挪入 _test.go 作 helper，不留生产 shim；
      4. 块记忆死路径 `SearchBlockMemory(domain,goal)` + `SearchByTypeAndDomain`（knowledge_store.go:228/:195）及 PG 包装（postgres_store.go:226/:230）——现行召回走 SearchBlockMemoryByGoal/黑板 Query/跨 session 补位三条，已复核零生产调用方；
      5. Redis 死子存储五个（redis_topic/redis_output/redis_event/redis_snapshot/redis_ttl，约 490 行；graph 包已删，redis_ttl.go:15 注释仍引用不存在的 graph.Archiver）——删除前全仓 grep 复核无外部依赖，Redis 仅保留 AgentMsg 热层；
      6. PG legacy 包装 `SaveEpisode/GetEpisodes/SaveSnapshot/GetSnapshot`（postgres_store.go:170-207，schema.go:237 自标 legacy，零调用方；表本体保留不删）；
      7. retriever dormant 路径 `Retrieve`/`RetrieveByType`（global_kb.go:53 自标 legacy dormant）及只被其引用的 store 方法——连带核实：IncrementAccessCount 若无调用方，则 ArchiveStale 的 last_accessed 永不刷新、归档实际按创建龄，语义变化须记入变更.md；
      8. `killStuckSubAgent` 死打捞块（dispatcher.go:1076-1089）——killMsg 必含 `[failure kind=` 标记，被 salvage.go:99-102 防污染闸恒拦截；注释声称"goroutine 经 runSubAgent 失败路径覆盖为真实摘要"不成立（killed=ctx.Canceled 走 CANCELLED 分支不打捞）。删块+修注释；kill 场景是否需要真实打捞（取 partial 而非 killMsg）另立设计，不在本项。
    - **批二·平行拷贝合并（行为等价为硬约束，既有测试不改即绿）**：
      1. `verifyFileMtimes` ≡ `recMtimesMatch`（dispatcher.go:6219/:6226，函数体逐字节相同）合一；
      2. 失败收口两份拷贝（runSubAgent 失败分支 dispatcher.go:3844-3977 vs runDomainTask idle_pool.go:880-904）抽公共收口函数；顺手修 idle_pool.go:888/:900 双调 formatSubAgentFailure（已复核属实）；热驻侧缺的遗产清单/决策建议/retryable 口径——补齐或显式记档为有意差异；
      3. Agent 装配链三份（runSubAgentOnce :4247 / buildDomainAgent idle_pool.go:1006 / ResumePaused :4965）抽公共 builder（responsibility 身份头字符串现逐字重复，注释四处自承"同 runSubAgentOnce"）；
      4. 运行骨架三镜像（dispatchOne :3261 / ReviveWithMessage :1229 / ReviveFork failure_prune.go:130）抽公共段——domain 侦察墙钟 min 公式现三处重复（:3267/:1247/failure_prune.go:164）；
      5. spec 键三级回退两套（hasFreshSpec :5651 vs dispatchSpecFiles reuse_guard.go:102）合一；
      6. panic 兜底双胞胎（recoverDispatchPanic :1103 / recoverSlotPanic idle_pool.go:1691）抽公共收尾；
      7. 技能 frontmatter 渲染三处（bootstrap/evolver.go:227 / bootstrap/skill_consolidate.go:266 / server/learned_skills.go:130-139）单源化；
      8. 截断函数五处口径不一（truncateForPrompt/truncate/truncateRunes/trimToRunes/truncateHeadTail，byte vs rune 混用）统一进 pkg 工具函数；
      9. 画像双注（已复核）：react_agent.go:207 全量【用户画像】与 bootstrap/memory_index.go:50-58 索引首条画像摘要同进 MetaAgent 系统提示——砍索引侧画像条目（全量画像已单独注入），每轮省一份重复 token；
      10. salvage 双写收尾（salvage.go:112-140 slot+黑板 dual-write，迁移期遗留）：验证读取侧"黑板优先回退 slot"的 slot 触发率为零后删 slot 通道。
    - **批三·文档保鲜（审计确认 doc drift 比代码冗余更重）**：
      1. `doc/项目说明.md` 加"历史快照（2026-09-08），现行实现以 doc/技术逻辑/ 为准"降级头（:527 现自称"权威实现说明"，实证 15+ 处脱节：已删包仍列架构、compressHistory 已删仍当活机制、退役字段当现役、MetaAgent 工具面过时一倍、HTTP 栈仍写 net/http 实已迁 Gin）；同步修正 设计文档_v3.md / 扩展设计_Agent工作流平台.md 头部的权威指针；
      2. doc 03:160（session_events "每轮全量 delete-then-insert"）/ doc 04（DeleteMessages 旧节与 4.33 新节同文件矛盾）/ doc 10:118,168 / doc 14 按 #20① append-only 语义回改；
      3. ~~`doc/计划_共享记忆一致性.md` 补"已实现"状态头 + 修失效交叉引用~~ —— **本条作废**：该文档已于 2026-12-05 删除；
      4. doc 00 行号政策强化为"行号仅供定位起点、以函数名为准"（实证当日更新的行号当日即漂移：TODO #23③ 自称 9-23 核实的 dispatcher.go:6006/5940 实际已偏至 :6103/:6037）；
      5. TODO #18 条内 "test/ 零 Go 文件"表述更新（实际已重建 37 个 _test.go，与 #1 矛盾）；
      6. doc 06 6.10 节坑清单编号 17-20 出现两遍的编辑事故；
      7. doc 10:172 "表全无 owner 列"更新为已加/缺口清单；doc 11.4 补记 MetaAgent 工具面 22→32 回滚（2026-09-17）；编排对比_阿里AICP军团.md 已落地建议标状态；doc/test/测试demo.md 包清单（watchdog/memory 已删）与 migrations 前置修订；
      8. 代码注释旧 TODO 编号映射（hybrid.go "TODO #27"、salvage.go "#42"、smoke_check.go "#56"、contract_check.go "#57"、idle_pool.go "#60"、legacy.go "#72" 等重编号前旧号指向失效）——映射到新编号或改述；legacy.go 文件名顺手改（实为"结构化遗产清单"非遗留代码，全仓 grep 易误判）。
    - **顺手修（审计中发现的非同源问题，非冗余但同批处置）**：① 巡检杀×墙钟到期 notify 双发竞态（killStuckSubAgent 与节点自身墙钟分支可同时 notify，父会收到 killed/timeout 矛盾双消息；树 Finish 幂等、计数有 doneOnce 保护，但消息双发）——notify 加 once 或父侧按子 ID 去重；② resolveReviveMode auto 档 Cancelled→continue 语义复核（被取消节点带错误种子续跑，语义上更该 prune）。
    - **验收**：批一删除后 `go build ./...` + `go vet ./...` + `go test ./...` 全绿；批二每项合并前后既有测试不改即绿（行为等价），失败收口合并补热驻侧差异测试；批三完成后抽查三处文档与代码一致。
    - **落地实录（2026-09-24，三批全做 + 顺手修两项）**：
      - **批一（8/8）**：MarshalResult / 死常量对 / Redis 五子存储（约 490 行）/ PG legacy 包装 / retriever dormant 路径（含 VectorDB/MetaStore 接口与 IncrementAccessCount、GetByType、Search 死路径；`NewGlobalKnowledgeRetriever` 签名收敛为 `(embedder)`）/ 块记忆死路径 / killStuckSubAgent 死打捞块 全部删；`injectRecalledMemory` 挪 `dispatcher_test.go` helper。**连带语义**：`IncrementAccessCount` 删除后 `global_knowledge.last_accessed` 仅由 INSERT（=created_at）与 `BumpReuse`（召回命中）刷新，`ArchiveStale` 对从未被复用的行等价按创建龄归档（已记 变更.md）。
      - **批二（10/10）**：① `verifyFileMtimes`≡`recMtimesMatch` 合一；② 失败收口——`failureStatusTri`+`hotResidentFailureNotice` 抽公共核心、修 idle_pool 双调 `formatSubAgentFailure`、热驻侧差异（retryable 恒 false/不附遗产清单与决策建议）显式记档并补测试 `failure_notice_test.go`；③ 装配链——`domainAgentDisplayName`+`domainResponsibilityHeader` 单源（runSubAgentOnce/buildDomainAgent）；④ `effectiveWallClock` 单源（派发/复活/分叉三路）；⑤ `resolveSpecKeyCandidates` 单源（hasFreshSpec/dispatchSpecFiles）；⑥ `panicNotifyParent` 单源（recoverDispatchPanic/recoverSlotPanic）；⑦ `textutil.RenderSkillFrontmatter` 单源（evolver/skill_consolidate/server 三处）；⑧ 截断五处收敛 `textutil.TruncateRunes/TruncateHeadTail`（pipeline 原 byte 截断改 rune 修中文切乱码）；⑨ 画像双注——砍 `memory_index.go` 索引侧画像条目（全量画像已单独注入）；⑩ salvage 双写收尾——**实测验证**：真实日志（`D:\data\bma\logs\backend`，09-07～09-24 + TUI/restart）slot 回退触发 **0 次**（既有 10 条 grep 命中均为 agent 读源码的 tool_result 回显）、黑板命中 1 次 → 删 slot 读写通道（常量保留为遗留值过滤），相关测试改写为黑板断言。
      - **批三（8/8）**：① 项目说明.md 降级为 2026-09-08 历史快照 + v3/workflow 权威指针改指 `doc/技术逻辑/`；② doc 03/04/10/13/14 append-only 语义全部回改（session_events seq 幂等追加 / agent_messages 尾差量追加 / DeleteMessages→ArchiveMessages），另同步 Redis 子存储删除（doc 10 §10.1/10.3/坑 #10-11）；③ 计划_共享记忆一致性.md 补"已实现"状态头 + 修失效交叉引用（该文档已于 2026-12-05 删除，本条作废）；④ doc 00 行号政策（以函数名为准）；⑤ TODO #18 "test/ 零 Go 文件"更新 + **CLAUDE.md Tests 节同步**；⑥ doc 06 6.10 坑清单重号修复（17-23 两遍 → 顺延 21-27）；⑦ doc 10 owner 列缺口清单 / doc 11.4 工具面 22→32 回滚补记 / 编排对比落地建议标状态 / doc/test/测试demo.md 包清单与跑法修订；⑧ 代码注释旧 TODO 号改述（#27/#42/#56/#57/#60/#62/#72 全清 + 撞现役号的两组 #17 P1/#19）+ `legacy.go`→`handover.go`（含测试）。
      - **顺手修**：① notify 双发竞态——`subAgentMeta.notifyOnce` + `notifyTerminal`（巡检杀/墙钟/失败/成功/软停/热驻五处终态通知去重）+ kill 标记槽 `childReported`（防 destroySlot 第二条"被强制销毁"矛盾消息与补偿递减）；② `resolveReviveMode` auto 档 Cancelled→prune（原 continue 会把 kill 消息当"上一轮结果"带进种子），补测试。
      - **验证**：`go build` + `go vet` + 全量 `go test ./...` 全绿（含新增 `failure_notice_test.go` 3 例）。**遗留**：批三⑧ 仅清理审计列举号段与撞现役号的两组，代码注释中其余历史号（#33/#37/#40/#43/#53 等）仍为历史标记（跨多轮重编号，映射不可考，维持原样）。

25. **经验技能质量治理与"技能携带工具"改造**（2026-09-30 立项，**阶段 A/B/C 已于 2026-09-30 全部落地**，实录见 `doc/变更.md` 2026-09-30 条；此处留原设计与观察点。完整设计含调研出处原见 `doc/计划_技能进化与工具携带.md`（已删；现行实现见 `doc/技术逻辑/05-工具系统.md`）
    - **根因核实（2026-09-30）**：① 双层序号 = `bootstrap/evolver.go` 渲染 steps 时无条件拼 `i+1.` 不剥模型自带编号（**已修**：`stripLeadingMarker` + 回归测试 `TestRenderLearnedSkillMDStripsLeadingMarkers`，整包测试全绿）；② 随意/过多 = 轻量模型产出门槛松（0-2 个/会话）+ 去重只靠 name 精确匹配与向量近邻，不同 name 语义近重复漏过（实证库里 "CLI工具验收验证" 两个名字不同变体并存）；③ 不能携带工具 = 技能模型仅 title/when_to_use/content 三段，无附件/脚本概念（PG 表、PUT API、前端编辑弹窗同限）。
    - **阶段 A：存量清洗 + 渲染防御（1 天）**
      - A1 双层序号渲染修复 ✅（2026-09-30 完成）。
      - A2 存量脏数据清洗：一次性脚本扫 `config/skills_learned/*.md`，复用 stripLeadingMarker 正则清洗 `## 步骤`/`## 坑点` 段双层序号；输出清洗报告（改哪些文件/几行），人工抽查后提交；脚本用完可删，不进主链路。
    - **阶段 B：质量门禁与去重（1.5 周）**
      - B1 收紧生成 prompt（写入端）：门槛改"必须本次会话实际走通/验证过的工艺"；单会话产出上限 2→1；steps 必须是动词开头的可执行动作，拒"检查/注意/确保"类空泛条目；prompt 明示 steps 元素不带自带序号。
      - B2 写入时质量门禁：复用轻量模型对产出技能打 1-5 分（具体性/可执行性/可复用性），<3 分丢弃并写 evolution_log（kind=skill_rejected 留审计）；门禁失败不阻塞会话结束流程（降级直接丢弃）。
      - B3 写入时近重复预检：persist 前对 `title+when_to_use` 拼接向量与存量检索，cosine ≥0.9 进 LLM-judge 确认——确认重复走 `skill_update` 合并（steps/pitfalls union 去重，正文重渲染走 renderLearnedSkillMD 顺带消编号）；judge 超时/失败保守合并（MUSE-Autoskill 方向：多技能→一个更通用的）；不是重复才新建。
      - B4 整理任务对齐：`skill_consolidate.go` 每日整理复用 B3 同一套 judge 逻辑，避免两条判定标准。
    - **阶段 C：技能携带工具（2 周，本期核心）**
      - C1 存储形态（对齐标准 Skill 格式）：落盘从 `<name>.md` 单文件改 `<name>/SKILL.md + scripts/ + references/` 目录式；frontmatter 增 `tools: [{path, desc, run}]`；存量 `.md` 首次加载自动搬迁（老路径保留只读，迁移失败回退不丢数据）；PG 增 `has_tools BOOL`（列表页"⚙ 带工具"角标）；tools desc 单独建向量先不做。
      - C2 执行链路（渐进披露第三层）：load_skill 时有 tools 则在正文追加"配套工具"段（路径+运行方式+用途）；agent 复用现有 RunCommand/sandbox 工具执行 scripts/（OpenSkills 模式：只有脚本输出进上下文）；执行前 chmod +x，Windows 下 .sh 走 git-bash / .py 走项目 Python；安全底线=仅技能目录内可写 + evolution_log 审计（沿用现有沙箱路径合规检查）。
      - C3 沉淀链路（Voyager 式"验证过才入库"）：evolver prompt 增可选 `tools: [{filename, language, code, desc}]`——会话中实际用过且成功的自写脚本固化为技能工具；轻量模型只生成 ≤60 行小脚本，超长降级为正文附录代码块；写入前冒烟执行（有运行时且声明 run 时），失败→脚本降级正文、不生成 scripts/ 目录。
      - C4 前端：技能卡片 ⚙ 带工具角标；编辑弹窗正文下增"配套脚本"区（查看/删除，新建走沉淀链路不做在线编辑）；API：GET 增 tools 字段、PUT 支持 tools 编辑。
      - C5 与标准技能体系关系：`types.Skill` 已有 Path，内置技能加载器同步支持目录式 SKILL.md（内置技能带 scripts 为后续独立迭代）；长期 learned 与内置合并为同一套目录式规范、仅 source 不同。
    - **验收**：A——存量清洗报告零"1. 1."残留；B——造 3 组近重复会话 2 组合并 1 组新建、空泛技能被拒留日志、技能库周增量降 ≥50%；C——"会话用脚本完成任务→技能带 scripts/ 落盘→新会话 load_skill 后 agent 可执行脚本拿输出"全链路打通、冒烟失败正确降级。
    - **风险与对策**：LLM-judge 延迟/成本——门禁与 judge 全走轻量模型且只在会话结束后触发，失败一律保守合并或丢弃不产生半成品；脚本安全——固定仅技能目录内可写+审计，不做任意路径执行；存量迁移——搬迁失败回退只读老文件不丢数据。
    - **建议开工顺序**：A2 存量清洗脚本（半天、独立见效快）→ B1 prompt 收紧 + B2 门禁（同源改动一次做完）→ B3/B4 去重预检 → C 阶段按 C1→C3→C2→C4 实施（C3 依赖 C1 落盘格式，C2 依赖 C1+C3 产物）。
    - **补记（2026-10-01 核查）**：逐项核实 A/B/C 声明与代码一致、`internal/bootstrap` 测试全绿；口径更正——存量老 `.md` 仅在「本次固化出脚本」时才转目录式，普通更新仍原地写回老文件（变更.md 2026-09-30 条遗留②表述"更新/合并时才转"不够精确）。


26. **文件查看/预览功能全面对齐 Kimi Work 形态**（2026-09-30 立项并两次追加需求后重定范围；**全部阶段 A/B/C/D/E/F/G/H 已于 2026-10-01 落地完成**，实录见 `doc/变更.md` 2026-10-01 两条；此处留原设计备查）
    - **现状盘点（割裂点）**：两条文件链路——① 聊天流 `ArtifactCard.vue`（图片/视频/音频/HTML，走 `/api/sessions/:id/workspace/*` 流式 Range，AssistantTurn/ToolCallCard 挂载）；② 会话侧栏 `FilePreview.vue`（WriteFile 产物列表 + 文本类预览）。问题：类型覆盖互不重叠、侧栏只见编辑过的文件不见整个工作区目录结构、无全屏预览层、无编辑器集成、无在线编辑。可复用资产：`/fs/browse`（仅目录）、`/fs/pick-dir`（OS 集成先例）、workspace 流式（含 Range）、highlight.js（已引入）。
    - **阶段 A：统一消息内文件卡片**
      - 新建统一 `FileCard.vue`（或扩展 ArtifactCard）：类型图标 + 文件名 + 大小 + 类型徽标 + 操作（预览/下载/复制路径/在文件夹中显示）；覆盖 pdf/markdown/code/json/csv/xlsx/txt 补全现有 image/video/audio/html。
      - Markdown 正文中的本地文件链接与裸文件路径经 MarkdownRenderer 的 link 规则识别为 FileCard（Kimi Work 消息附件引用形态）。
      - 挂载点沿用 AssistantTurn / ToolCallCard / clarifyArtifacts，不改数据流。
    - **阶段 B：统一全屏预览层 FileViewer**
      - 全局单例（provide/inject），任何 FileCard/文件树点击都进同一查看器。
      - 分类型视图：图片=画廊（多图切换、滚轮/按钮缩放、适应/原始尺寸）；PDF=pdf.js 分页懒渲染 + 页码跳转；视频=复用 workspace Range 流（拖进度）；Markdown=MarkdownRenderer；代码/文本=highlight.js 高亮 + 行号（语言集见阶段 H）；JSON pretty-print；CSV/TSV=表格渲染；xlsx=SheetJS 只读多 sheet；ipynb=cell+输出渲染；未知/二进制=信息卡 + 下载。
      - 顶部工具条：面包屑路径、类型徽标、大小、下载、新窗口、编辑器打开（F 的下拉）、关闭；左右键/ESC 导航。
    - **阶段 C：联动与操作**
      - 消息卡片 ↔ 文件树互相定位（「在文件列表中显示」高亮对应节点；点树节点若消息流有对应卡片则滚动定位）。
      - 「在文件夹中显示」：后端 `GET /api/files/reveal?path=...`（限工作区边界）→ Windows `explorer /select,`、macOS `open -R`、Linux xdg-open；无桌面 501 前端降级隐藏。
      - 大文本分段加载（依赖 D 的 content offset/limit）。
    - **阶段 D：后端配套**
      - `/api/files/raw` 增 Range + ETag/Last-Modified；`/api/files/content` 增 offset/limit 分段；FilesHandler 扩展批量 mime/大小字段（消 N+1）。
      - **新增 `GET /api/fs/tree?root=<工作区绝对路径>[&depth=N]`**：返回整棵目录树（目录/文件节点、name/path/size/mtime、缩进层级由 path 深度表达），root 必须命中已登记工作区（复用 WorkDirPicker 的登记校验），depth 默认 8、节点数硬上限（如 5000，超出截断+truncated 标记）防爆；跳过 .git/node_modules/dist 等（可配黑名单）。
      - **新增 `PUT /api/files/content`**（在线保存，见 G）。
      - **新增编辑器扫描两端点**（见 F）。
      - 缩略图（可选兜底，最后做）：图片 gallery 缩略图缓存，仅当大图列表实测不达标再做。
    - **阶段 E：工作区文件树面板（本次新需求核心，Kimi Work 截图形态）**
      - 侧栏从「WriteFile 产物平铺列表」改为**整棵工作区目录树**：目录可展开/收起（缩进层级线）、按类型着色图标、节点显示大小；顶部「筛选文件…」输入框按文件名实时过滤（保留父链上下文）。
      - **Tab 多文件**：顶部 tab 栏（文件名 + 关闭按钮，+ 号回到树），点击文件在 tab 打开预览，切 tab 保留各文件滚动/编辑状态；脏 tab 加 ● 标记。
      - 面包屑：面板顶 BlockMemoryAgent > config > config.yaml 式路径，每段可点击跳转对应目录。
      - **面板可收起/展开**：右上角按钮收起为窄图标条（再点展开恢复），收起状态 localStorage 记忆；窄屏默认收起。
      - 树的初始根=会话工作区；无工作区会话降级为现有 WriteFile 列表。
    - **阶段 F：编辑器扫码与「打开方式」下拉**
      - **后端 `GET /api/editors`**：扫描本机已安装编辑器并返回 `[{id, name, exe}]`——Windows 双通道：注册表 App Paths（`HKLM/HKCU\Software\Microsoft\Windows\CurrentVersion\App Paths`）+ 常见安装路径探测（notepad、notepad++、vscode、vscode-insiders、trae、cursor、sublime、webstorm 等，Program Files 与 %LOCALAPPDATA% 两处）；macOS 扫 /Applications；Linux 走 which。扫码结果缓存 60s，零命中不报错返回空数组。
      - **后端 `POST /api/editors/open`** `{editor_id?, path}`：exec 启动（detached，hide 窗口），editor_id 缺省=系统默认打开（Windows `rundll32 url.dll,FileProtocolHandler`、macOS `open`、Linux xdg-open）；path 限工作区边界，返回 404/501 语义同 reveal。
      - **前端**：预览头部「打开 ▾」下拉=扫码到的编辑器列表 + 「系统默认打开」；每次展开下拉时刷新扫码结果（缓存由后端兜）；仅文本类文件显示编辑器入口，图片/视频保持下载/新窗口。
    - **阶段 G：在线编辑与 Ctrl+S 保存**
      - **后端 `PUT /api/files/content`** `{path, content, base_mtime?}`：path 限工作区边界（同 raw 的 isKnownWriteFilePath 语义扩展为「工作区内任意路径」，不再限 WriteFile 产物）；原子写（temp+rename）；写前 mtime 与 base_mtime 不一致返回 409（前端弹冲突选择覆盖/放弃）；可选写 `.bak`（同名备份一次）；全部写操作落 evolution 之外的操作日志（session_logs 或独立 audit 表，记 path/大小/会话）；单文件上限 5MB。
      - **前端**：文本类文件默认只读预览，头部「编辑」按钮进入编辑态（textarea/编辑器切换）；编辑态 dirty 标记（tab ● 与关闭前确认）；**Ctrl/Cmd+S 保存**（拦截默认行为，保存中/成功/失败 toast）；保存后刷新 mtime/大小并清 dirty；切换文件/关闭带脏标记先提示。
      - 图片/PDF/视频/xlsx 不提供编辑（无编辑按钮）。
    - **阶段 H：语法高亮语言集核对扩充**
      - 现有 highlight.js 为 core+15 语言，逐一核对并确保含：**go、python、javascript、typescript、vue**（用户点名）+ yaml、json、css、html/xml、shell、sql、ini/toml、diff、markdown、dockerfile；补注册 vue SFC（hljs 无官方 vue 语法，用 xml+javascript+css 组合注册兜底）；未覆盖语言纯文本转义兜底。
    - **验收**：消息里任何工作区文件引用都是统一 FileCard；图片/PDF/视频/markdown/代码/xlsx 在 FileViewer 全屏预览可切换；**目录树展示整个工作区缩进结构、可筛选、tab 多开、面包屑可跳转、面板收起展开状态记忆**；本机实测扫码到 ≥1 个编辑器并成功打开文件（vscode/trae/记事本任一）+ 系统默认打开可用；**编辑文件 Ctrl+S 后磁盘内容变更、重开可见、mtime 冲突 409 正确触发**；「在文件夹中显示」三平台正确（无桌面 501 降级）；`go build/test` + `npm run build` 全绿。
    - **风险与对策**：写文件安全——PUT 边界严格限工作区（复用 raw 校验思路）+ 409 冲突 + .bak + 审计四重保护，不做工作区外任意写；编辑器扫码机器差异大——双通道扫描+缓存+空结果优雅降级（下拉只剩「系统默认打开」）；目录树爆炸——depth/节点数双上限+黑名单目录+truncated 标记；多 tab 编辑态内存——仅缓存文本类内容，图片/PDF 关闭 tab 即释放。
    - **明确不做**：不做云存储/外链分享/上传（本地优先不动）；不做 Office 在线编辑（xlsx 只读）；PDF 不做标注/表单填写（纯预览）；不做 IDE 级编辑能力（无 LSP/补全，轻量 textarea 级编辑）；FileContentHandler 遗留无约束读取不在本项收紧（另案）。
    - **依赖与顺序**：E 的树干依赖 D 的 /fs/tree；G 依赖 D 的 PUT；F 独立可先行（后端扫描+前端下拉，半天-1 天）；A 与 D 其余可并行 → B（依赖 A+D）→ C（依赖 A+B）→ E+G（依赖 D 新端点）。总预计 3 周（比原 2-2.5 周增加 E/F/G 的约 1 周）；最先落地的建议顺序：F（编辑器打开，独立小件）→ D 的 /fs/tree + PUT → E（树面板+tab+面包屑）→ G（编辑保存）→ A/B/C/H。
    - **补记（2026-10-01 核查）**：逐项核实 A–H 声明与代码一致（`internal/server` 测试 + `npm run build` 全绿）。查缺补漏一处已修：`POST /api/editors/open` 边界原为仅 WriteFile 产物（`isKnownWriteFilePath`），树面板里非产物文件可预览/编辑/reveal 却打不开编辑器——已对齐 raw/reveal 的「产物 ∪ 任一会话工作区」口径并补测试 `TestEditorOpen_WorkspaceNonArtifactAllowed`。确认仍留：Markdown **裸路径**不识别为文件链接（仅链接形态进 FileCard 链路，启发式只认扩展名/分隔符）；ArtifactCard 大小展示待后端下发 size。

27. **工作流量产流水线的观察点与遗留**（2026-10-16 主体落地 M1-M5，设计/落地实录见 `docs/superpowers/plans/2026-10-16-workflow-batch-production.md` 与 `doc/变更.md` 同日条；此处只记观察点与遗留）
    - **M6 指标待测**：单件均摊成本（轻量调用数/token）随批量上升是否持平（有界流水线成立的标志）、一次通过率、重摇收敛率、人审时间/件、漂移命中率——50 件批次与 `map_sub_agents` 同批对照跑（需真机 + 打样样本）。
    - **视觉评委会（M3 定）**：当前评委走纯文本轻量通道（看不了像素，按提示词/契约自洽判 + 覆盖不明交人审）；视觉评委需多模态调用（抽帧/base64 喂图）或 ReadMedia 通道改造；视频类 judge 抽帧同批。json 评委"pass=true 但 reason 标需人审目检"的条目可在 M6 统计命中率。
    - **升级 Agent 产物回收（M3）**：当前升级只派真子 Agent 并记 agent_id 到 `check_result.upgrade`，产物回收（轮询其终态把 artifact_path 写回 unit）未做。
    - **多帧 prompts 批量**：v1 单 unit 单产物（sprite_sheet=一图网格）；"N 帧分别出文件"路线（prompts/save_as_list 数组）与帧级校验未做。
    - **TUI**：v1 只读运行列表未做（Web 优先）。
    - **列表 counts 成本**：`GET /workflow/runs` 每 run 一次 ListUnits（≤50 run 可接受），量大改单条聚合 SQL。
    - **联系表**：视频产物只显示路径不内联播放（img 判定排除）；需要外发归档时再议后端拼图。
    - **真机链路**：对话打样 → `workflow_freeze` 确认落盘 → `workflow_run` 批量 → 联系表审（reject 带理由）→ 回灌 v+1 确认落盘——待部署后实测（含重启续跑不重不漏、webhook `workflow_run_final`）。

28. **文档同步时记录的遗留（2026-10-23，同日三项已修）**
    - ~~**硬删会话的孤儿行**~~ **已修（2026-10-23）**：`sessionScopedTables` 补 `session_directive` / `goal_reminders` / `flow_runs`，`DeleteSessionData` 改为先删 `flow_node_runs`（按 run_id）再删父表，并对懒建表加 `to_regclass` 存在性守卫（缺表跳过不阻断）；回归 `TestSessionScopedTablesCoverGoalAndFlow`。
    - ~~**DomainAgent 没有 `ShowArtifact`**~~ **已修（2026-10-23）**：domain 合成角色白名单补 `ShowArtifact`（提示词与叶子公共段本来都要求用它展示成果，白名单漏了）；回归 `TestRegistry_DomainHasShowArtifact`。
    - ~~**产物来路不在上下文**~~ **已修（2026-10-23）**：`project.scanAssetAssets` 不再一律跳过隐藏目录（改用 `assetScanHiddenSkip` 噪音清单），并在素材目录行附「生成脚本」（正文引用该目录/其父目录的脚本 + 首行摘要，限流 500 脚本/4MB）；回归 `TestScanAssetAssets_HiddenDirAndProducer`。
    - **块记忆文档债已清**：2026-10-19 停用后，`CLAUDE.md` / `doc/项目说明.md` / `doc/技术逻辑/*` 中原把块记忆当现役的描述已在 2026-10-23 统一改为"已停用/存量已删/代码保留可回开"。
