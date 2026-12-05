# Figma 提示词包：SuperAgent 界面（路由 + Worker）

> **给谁用**：把这几段提示词**逐条**喂给 Figma AI / WorkBuddy 驱动的浏览器。**一次一条**，画完核一条。
> **配套**：[设计_SuperAgent架构](设计_SuperAgent架构.md) §7（界面部分）。本包是它的可执行版。
> **画板**：桌面 1440×900。每屏一个 Frame：`A-路由入口` / `B-派活后` / `C-完成` / `D-Worker详情` / `E-协作群` / `F-常驻任务`。
> **顺序**：§0 变量集 → §1 组件 → §2–§7 六屏 → §8 深色。**不要跳步**（跳过变量集每屏手工填色必然漂）。
> **本包自包含**：变量集与 `Bubble` / `NavItem` / `InputBox` / `Chip` 已内联在 §0–§1.1
> （原先沿用的群聊版旧包已删除），新增 `ReportCard` / `TaskLine` / `WorkerRow` / `ResidentPanel`。

---

## §0 变量集（与旧包一致，直接沿用）

```
在 Figma 建变量集 bma-tokens，分 Light / Dark 两个 mode。

颜色（Light / Dark）：
- color/primary        #5B5BD6 / #7C7CF0
- color/primary-hover  #4A4AC2 / #9494F5
- color/primary-soft   #EEF0FF / #1F2040
- color/page           #F7F8FA / #0B0C0E
- color/card           #FFFFFF / #121316
- color/sunken         #F2F3F5 / #18191D
- color/border         #E6E8EB / #232529
- color/border-strong  #D3D7DD / #33363C
- color/text           #16181D / #E8EAED
- color/text-2         #5F6672 / #9BA1AB
- color/text-3         #9098A4 / #6B7280
- color/success        #16794B / #4ADE80
- color/warning        #A65B00 / #FBBF24
- color/danger         #C4322B / #F87171
- color/info           #2B6CB0 / #60A5FA

数字：
- radius/sm 6, radius/md 8, radius/lg 12, radius/pill 999
- space/1 4, space/2 8, space/3 12, space/4 16, space/5 20, space/6 24
- size/sidebar 232, size/header 48, size/avatar 32, size/drawer 420, size/chat-max 680

文字样式：
- body/13.5     Inter + PingFang SC，13.5px，line-height 1.65，regular，color/text
- title/14      14px，line-height 1.4，semibold，color/text
- hero/24       24px，line-height 1.3，semibold，color/text
- caption/11.5  11.5px，line-height 1.7，regular，color/text-3
- mono/12       JetBrains Mono，12px，color/text-2

风格：AI-Native UI + 极简（Swiss）。1px 细边框，几乎不用阴影（浮层用
0 1px 2px rgba(16,24,40,.04)），不用渐变、不用玻璃拟态、不用 emoji 当图标
（图标用 SVG 线性，1.5px 描边）。
```

---

## §1 组件

### 1.1 `Bubble` / `NavItem` / `InputBox` / `Chip`（基础组件）

```
Bubble 气泡，Auto Layout，最大宽 680（对话容器宽度），3 个变体（属性名 side）：
- mine（我的）：右对齐，填充 color/primary，文字白色 body/13.5，内边距 8/12，
  圆角 radius/md；右侧跟 32px 头像（灰色圆形占位，写「我」）
- theirs（路由 / Worker）：左对齐，填充 color/card，描边 1px color/border，
  文字 color/text，左侧 32px 圆形头像；气泡上方一行 caption/11.5 color/text-3
  显示说话者名字
- system（系统行）：居中，无头像无气泡，文字 caption/11.5 color/text-3，
  底色 color/sunken，内边距 2/8，圆角 radius/sm
气泡之间间距 12；回合之间 20。

NavItem：高 34，圆角 radius/sm，Auto Layout 横向，间距 8，内边距 0/8。
- default：图标 16px color/text-2 + 文字 13px color/text-2
- active：底色 color/primary-soft，图标与文字 color/primary，文字 medium

InputBox（输入区）：
- 整块容器：圆角 radius/md，描边 1px color/border，填充 color/sunken，内边距 8/12；
  focus 态描边换成 color/primary（1px）
- 内部：多行文本区（占位文字 color/text-3，body/13.5）+
  底行（左侧 caption/11.5 color/text-3 提示文字，右侧 32px 高 primary 按钮「发送」）

Chip（选项芯片）：高 28，圆角 radius/pill，描边 1px color/border，填充 color/card，
文字 12.5px color/text-2；hover 描边 color/border-strong；selected 描边 color/primary、
填充 color/primary-soft、文字 color/primary。
```

### 1.2 `ReportCard` 跳转卡（**本次核心组件**）

```
建组件 ReportCard，宽 440（对话容器内），Auto Layout 纵向，间距 8，内边距 12，
圆角 radius/md，填充 color/card，描边 1px color/border。
整卡可点（hover 时描边变 color/primary，底色 color/hover）。

结构：
1. 头部行：16px 圆形头像（color/primary-soft 底）+ Worker 名字（caption/11.5
   semibold，color/text-2）+ 右侧文字「详细报告」（caption/11.5，color/primary）
2. 摘要：最多 3 行 body/13.5，color/text-2，溢出省略号
3. 元信息行（caption/11.5，color/text-3）：
   「读了 4 个文件 · 改了 2 个 · 跑了测试 · 4 分钟」
4. 跳转行：右对齐，文字「前往详细报告 ›」（13px，medium，color/primary）

变体（属性名 state）：running / pending / done / failed
- running：头部右侧文字改「正在做…」，无摘要，元信息行显示进度，隐藏跳转行
- failed：描边 color/danger，摘要第一行 color/danger

硬约束：
- 卡上**不出现** ticket_id / bot_id / attempt_no / 文件路径全文（那些在 Worker 页）
- 跳转行必须存在且是卡上唯一的 primary 色文字 —— 用户要一眼看到"详情在哪"
```

### 1.3 `TaskLine` 任务小字行（派活后用，**不是大卡**）

```
建组件 TaskLine，Auto Layout 横向，间距 8，高 28，padding 0/8，圆角 radius/sm。
- 状态点（8px 圆）
- 任务标题（13px，color/text-2，单行省略）
- 右侧状态文字（caption/11.5，color/text-3）
hover 底色 color/hover。整行可点（点开任务详情抽屉）。

为什么不是大卡：大卡是群聊时代"看大家干活"的产物。路由说完一句话就够，
任务只需要一行可点的小字。
```

### 1.4 `WorkerRow` 花名册行

```
建组件 WorkerRow，Auto Layout 横向，高 56，padding 8/12，圆角 radius/sm，间距 12。
- 32px 圆形头像（color/primary-soft 底 + 线性图标）
- 中间（纵向）：名字（title/14）+ 领域一句话（caption/11.5，color/text-3，单行省略）
- 右侧（纵向右对齐）：状态徽标（「空闲」/「在忙 2 件」/「常驻运行中」）+ 项目数
  （caption/11.5，color/text-3）
hover 底色 color/hover。
```

### 1.5 `ResidentPanel` 常驻任务面板

```
建组件 ResidentPanel，宽 440，Auto Layout 纵向，间距 12，内边距 16，圆角 radius/md，
填充 color/card，描边 1px color/border。

结构：
1. 头部行：状态点（● 呼吸动画，color/success）+ 「运行中」+ 右侧「已运行 3 小时 12 分」
   （caption/11.5，color/text-3）
2. 指标行（三个小格，横排）：
   「捕获 12 条」 / 「上报 3 次」 / 「出错 0 次」——数字 16px semibold，标签 caption/11.5
3. 「最近事件」小标题 + 列表（每行 caption/11.5，color/text-2，最多 5 行，超出折叠）：
   14:02 捕获一条：群成员 A 发了「…」  → 上报
   13:47 捕获一条：…（未上报，噪声）
4. 底部按钮行：[停止]（danger 次按钮） [暂停上报]

变体（属性名 state）：running / paused / stopped / failed
- stopped：状态点变 ○ color/muted，「已停止」，隐藏按钮行
```

### 1.6 状态点规范（所有组件共用，色弱可读）

```
状态 = 颜色 + 文字 + 点形状 三重编码，禁止只靠颜色：
- 待就绪/待派发   color/muted     ○ 空心     「待就绪」
- 执行中          color/info      ● 实心+呼吸 「执行中」
- 讨论中          color/info      ◐ 半实     「讨论中」
- 等待你答复      color/warning   ? 问号     「等待你答复」
- 待验收          color/warning   ◑          「待验收」
- 常驻运行中      color/success   ● 呼吸     「运行中」
- 已停止          color/muted     ○          「已停止」
- 已完成          color/success   ✓          「已完成」
- 失败/阻塞       color/danger    ✕          「失败」
- 已取消          color/muted     — 短横     「已取消」
```

---

## §2 屏 A — 路由入口（空态）

```
新建 Frame「A-路由入口」，1440×900，填充 color/page。

左侧边栏（宽 232，填充 color/card，右边框 1px color/border）：
- 品牌行高 48：小方块图标（color/primary 底 + 白色 3×3 网格）+「BlockMemory」
- 第一项（active）：图标 + 「路由」—— 必须第一项且高亮
- 分组「Worker」：花名册
- 分组「任务」：全部任务
- 分组「协作」：协作群（只在有群时出现）
- 分组「资源库」：首页、工作目录、技能库、插件、界面部件、知识库
- 分组「记忆」：记忆中心、用户画像、人格配置、会话历史
- 分组「系统」：定时任务、工作流编排、流程编排、系统设置
- 底部小卡片：「当前人格」+ 名称

右侧主区（宽 1208）：
- 内容垂直居中，容器最大宽 680，水平居中
- 64px 圆形头像（color/primary-soft 底 + color/primary 线性图标）+「路由」title/14
- 主标题 hero/24 居中：「有什么要我做的？」
- 副标题 body/13.5 color/text-2 居中：
  「我来拆活、找人、盯着做完；做完给你一句话结论，细节去找对应的 Worker 看。」
- 32px 间距后放 InputBox（宽 680），占位「说你要做什么…」
- InputBox 下方一行 caption/11.5 color/text-3：
  「不需要先建群或选项目 —— 没有现成的 Worker 我会自己建一个」

禁止出现：「请先建群」「请选择项目」「还没有 Worker，点右上角＋」这类要求用户
先填/先选的文案。首屏只有一件事：说话。
验收：输入框在不滚动的情况下可见；侧栏第一项是「路由」且高亮。
```

---

## §3 屏 B — 派活后（只有路由在说话）

```
新建 Frame「B-派活后」，沿用屏 A 的边栏（实例引用）。

主区对话流（左右内边距 20，最大宽 680 居中）：
1. 我的气泡（右）：「登录接口加上限流，1分钟10次」
2. 路由气泡（左，头像 + 名字「路由」）：
   - 正文：「派给『后端工程师』了，它正在做。」
   - 气泡下方挂一行 TaskLine（不是 ReportCard）：
     状态点 ● color/info + 「登录接口加限流」+ 右侧「执行中」
3. 底部 InputBox，提示行：「它在跑的时候你可以补一句，会转给它」

要点：
- **只有路由在说话**。Worker 的话不在这里出现
- 任务是一行可点的小字，不是大卡
- 不要出现进度条、百分比、步骤数 —— 那是 Worker 页的内容
```

---

## §4 屏 C — 完成（一句话 + 前往按钮）★ 本次核心画面

```
新建 Frame「C-完成」，沿用边栏。

对话流（从上到下）：
1. 我的气泡：「登录接口加上限流，1分钟10次」
2. 路由气泡 + TaskLine（执行中）
3. 路由气泡：
   - 正文（body/13.5，结论不是过程）：
     「做完了。登录接口现在每分钟最多 10 次，超了返 429。」
     「改了 2 个文件，测试全绿。」
   - 气泡内嵌 ReportCard(state=pending)：
     · 头部：头像 + 「后端工程师」+ 右侧「详细报告」
     · 摘要三行：
       「改了 internal/auth/login.go：加了 per-IP 计数 + 滑动窗口」
       「新增 config/ratelimit.yaml，默认 10 次/分钟」
       「跑过 go test ./internal/auth/ → 12 passed」
     · 元信息：「读了 4 个文件 · 改了 2 个 · 跑了测试 · 4 分钟」
     · 跳转行：「前往详细报告 ›」
   - 气泡下方按钮行：[验收通过]（primary 实底 32px 高） [退回返工]（次按钮）
4. 底部 InputBox，提示行：「/accept /return /cancel · 也可以直接打字」

要点：
- 路由的话是**结论**（发生了什么），不是过程（读了几个文件）
- ReportCard 是**跳转入口**，必须带「前往详细报告 ›」
- 验收按钮跟卡放一起，但**不挡跳转** —— 两者是不同的事
- 「取消」不进这一屏（收进任务抽屉）
```

---

## §5 屏 D — Worker 详情页（详细报告的落点）

```
新建 Frame「D-Worker详情」，沿用边栏。地址栏示意：/workers/bot_backend

主区（宽 1208，左右内边距 32，最大内容宽 880 居中）：
1. 头部：
   - 48px 圆形头像 + 名字「后端工程师」（18px semibold）+ 状态徽标「在忙 1 件」
   - 第二行 caption/11.5 color/text-3：「领域：服务端代码、接口、数据库迁移」
   - 第三行 mono/12 color/text-3：「项目：D:\proj\api」+ 右侧「切换项目 ▾」
2. 分隔线
3. 「当前任务」小标题（13px semibold）+ 任务标题行（状态点 + 标题 + 状态文字）
4. 报告正文卡（填充 color/card，描边 1px color/border，圆角 radius/md，内边距 20）：
   - Markdown 正文（body/13.5）：标题、段落、代码块（mono/12，底色 color/sunken）、
     列表、表格
   - 底部「过程」折叠区（默认收起）：「▸ 读了 4 个文件 · 改了 2 个 · 跑了 1 条命令」
     展开后是工具活动列表（每行：工具名 mono/12 + 一句话摘要 caption/11.5）
5. 「跟它说话」小标题 + InputBox（占位「它正在跑：下一轮生效」）
6. 「历史任务」小标题 + 列表（每行 34px）：
   「● 支付回调幂等处理」  已完成  2 天前
   「● 用户表加索引」      已完成  5 天前
   「● 接口文档补全」      待验收  昨天
```

要点：
- 这是**Worker 自己的上下文**：领域、当前任务、完整报告、过程、对话、历史
- 「切换项目」体现「领域 × 项目」：同一个 Worker 在不同项目有不同上下文
- 报告正文是**完整**的（主界面只有一句话）
- 「过程」默认折叠 —— 想看细节的人点开，不想看的人不被打扰

---

## §6 屏 E — 协作群（只在多 Worker 协作时出现）

```
新建 Frame「E-协作群」，沿用边栏。

主区顶部标题栏（高 48）：「协作群：登录限流 + 前端提示」+ 右侧「3 人」+ 「···」

对话流（Worker 之间的工作台）：
1. 路由气泡：「拉了这个群：登录接口要改，前端要跟着改提示。」
2. Worker 气泡（头像 + 「后端工程师」+ 右侧小标签「进度 60%」）：
   「限流逻辑写完了，接口返回 429 + Retry-After。@前端工程师 你按这个字段做提示」
3. Worker 气泡（「前端工程师」+ 小标签「收到」）：
   「429 的 toast 文案我来写，Retry-After 取秒数。」
4. Worker 气泡（「后端工程师」+ 小标签「✓ 完成」）：
   「登录接口限流已上线，测试全绿。」
5. Worker 气泡（「前端工程师」+ 小标签「✓ 完成」）：
   「登录页已加限流提示，联调通过。」
6. 路由气泡：「两边都做完了，联调通过。」
   下方挂 ReportCard(state=done)：摘要 + 「前往详细报告 ›」
7. 底部 InputBox（占位「插一句话，会转给群里的 Worker」）

要点：
- 群里**没有用户**（用户旁观或插话），Worker 之间是主要说话者
- Worker 气泡右上角的**小标签**（进度 60% / 收到 / ✓ 完成）是这一屏的关键信息
- @别的 Worker 的文字用 color/primary 高亮
- 路由最后收口，并在主界面给用户一句话
```

---

## §7 屏 F — 常驻任务（监听类任务的落点）

```
新建 Frame「F-常驻任务」，沿用边栏。地址栏示意：/workers/bot_watch?task=tk_xxx

主区（最大内容宽 880 居中）：
1. 头部：48px 头像 + 「微信群监听」+ 状态徽标「● 运行中」
   第二行 caption/11.5 color/text-3：「领域：消息监听与上报 · 项目：无工作目录」
2. 说明卡（color/sunken 底，圆角 radius/md，内边距 12）：
   caption/11.5：「这个任务不需要工作目录 —— 它只监听，不写文件。」
3. ResidentPanel（running 变体）：
   - 「● 运行中」+「已运行 3 小时 12 分」
   - 指标：「捕获 12 条」/「上报 3 次」/「出错 0 次」
   - 最近事件 5 行
   - 按钮：[停止] [暂停上报]
4. 「跟它说话」小标题 + InputBox
5. 「上报记录」小标题 + 列表：路由转达给用户的那几句（每行带时间 + 一句话）

要点：
- 「无工作目录」要**显式说明**，不能让用户以为出错了
- 指标 + 最近事件 + 上报记录 三段分开：捕获 ≠ 上报（噪声不上报）
- 「停止」是 danger 次按钮 —— 停止是显式动作，不能是主按钮（避免误点）
```

---

## §8 深色模式

```
把 §0 变量集切到 Dark，确认六屏自动跟随。重点核：
1. 1px 边框在深色下仍可辨（color/border #232529 在 #0B0C0E 上偏低，
   卡片/抽屉必要时改用 color/border-strong #33363C）
2. 我的气泡 color/primary #7C7CF0 + 白字，对比度 ≥ 4.5:1
3. 状态色用 Dark 值（success #4ADE80 / warning #FBBF24 / danger #F87171 /
   info #60A5FA），不要复用浅色值
4. 输入区 color/sunken #18191D 与页面底 #0B0C0E 要能分出层次
5. ResidentPanel 的「呼吸」动画在深色下不要过亮
```

---

## §9 每屏交付前自查

```
□ 这一屏用户下一步该做什么，一眼看得出吗？
□ 有没有出现任何要求用户"先填/先选"的东西？（有就是没改对）
□ 主界面有没有出现 Worker 自己的话？（有就是没改对 —— 主界面只有路由的简短消息）
□ 完成画面有没有「前往详细报告 ›」跳转？（必须）
□ 状态是「颜色 + 文字 + 点形状」三重编码吗？
□ 常驻任务的「无工作目录」有没有显式说明？
□ 侧栏第一项是「路由」且高亮吗？
□ 正文对比度 ≥ 4.5:1 吗？
□ icon-only 按钮都带 title / aria-label 吗？
□ 图标全是 SVG，没有用 emoji 吗？
□ 间距全部走变量（space/*），没有写死的魔法数字吗？
□ 动效：hover 120ms、状态切换 200ms、抽屉 250ms；呼吸动画在
  prefers-reduced-motion 下关闭 —— 在 Figma 里用注释标出来
```
