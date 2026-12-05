# Figma 提示词包：总管直聊 UI

> **⚠️ 已作废（2026-12-05）**：本包画的是群聊架构的界面。用户已推翻，改为 SuperAgent 架构
> （路由 + 领域×项目 长驻 Worker，界面只显示路由的一句话 + 前往详细报告按钮）。
> **新包**：[Figma提示词_SuperAgent界面](Figma提示词_SuperAgent界面.md)（六屏，新增常驻任务屏）。
> 本包保留作历史记录，其中 §0 变量集与 Bubble/NavItem/InputBox/Chip 组件被新包直接沿用。
>
> **给谁用**：把这几段提示词**逐条**喂给 Figma AI / WorkBuddy 驱动的浏览器。**一次一条**，画完核一条，不要一次全喂。
> **配套**：[设计_总管直聊入口.md](设计_总管直聊入口.md)（概念与口径，本包是它的可执行部分）。
> **画板**：桌面 1440×900；每屏一个 Frame，命名 `A-落地首屏` / `B-接住需求` / `C-待验收` / `D-提问卡` / `E-工单抽屉`。
> **顺序**：先做 §0 变量集 → §1 组件 → §2–§6 五屏 → §7 深色。**不要跳步**：跳过变量集，后面每一屏都要手工填色，会漂。

---

## §0 变量集（先做这个，所有屏引用它）

```
在 Figma 里建一个变量集（Variables），名字叫 bma-tokens，分 Light / Dark 两个 mode。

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

文字样式（Font styles）：
- body/13.5     Inter + PingFang SC，13.5px，line-height 1.65，regular，color/text
- title/14      14px，line-height 1.4，semibold，color/text
- hero/24       24px，line-height 1.3，semibold，color/text
- caption/11.5  11.5px，line-height 1.7，regular，color/text-3
- mono/12       JetBrains Mono，12px，color/text-2

风格基调：AI-Native UI + 极简（Swiss）。1px 细边框，几乎不用阴影（只有浮层用
0 1px 2px rgba(16,24,40,.04)），不用渐变、不用玻璃拟态、不用 emoji 当图标（图标用
SVG 线性图标，1.5px 描边）。
```

---

## §1 组件（先建组件，再拼屏）

### 1.1 `TicketCard` 工单卡（8 个状态变体）

```
建一个 Figma 组件 TicketCard，宽 440，Auto Layout 纵向，间距 8，内边距 12，
圆角 radius/md，填充 color/card，描边 1px color/border，左边框加粗到 2px 用
color/border-strong。

结构（自上而下）：
1. 第一行：状态点（10px 圆）+ 状态文字（caption/11.5，semibold）+ 右侧「用时 · 改了 N 个文件」
   （caption/11.5，color/text-3）
2. 标题：title/14，单行，溢出省略
3. 执行者行：16px 头像 + 「侦察兵 · 正在做」（caption/11.5，color/text-2）
4. 进度条（仅"执行中"变体）：高 3px，圆角 999，底 color/sunken，进度色 color/info
5. 摘要（仅"待验收"变体）：最多 3 行 body/13.5
6. 按钮行（仅"待验收"变体）：[验收通过] primary 实底按钮 32px 高 + [退回返工] 次按钮

8 个状态变体（用 Figma 的 Component Variants，属性名 state）：
- backlog      待就绪      点=○空心 color/muted    左边框 color/border-strong  无进度条
- assigned     已认领      点=◔ color/info          左边框 color/info
- running      执行中      点=● color/info（加轻微呼吸动画） 左边框 color/info  有进度条
- discussing   讨论中      点=◐ color/info          左边框 color/info
- waiting      等待你答复  点=「?」color/warning     左边框 color/warning
- pending      待验收      点=◑ color/warning        左边框 color/warning  有摘要+按钮
- done         已完成      点=✓ color/success        左边框 color/success
- failed       失败        点=✕ color/danger         左边框 color/danger

硬约束：每个状态必须同时有「颜色 + 文字 + 点形状」三重编码，不能只靠颜色区分
（色弱可读）。
```

### 1.2 `Bubble` 气泡（3 个变体）

```
建组件 Bubble，Auto Layout，最大宽 680（对话容器宽度），3 个变体（属性名 side）：

- mine（我的）：右对齐，填充 color/primary，文字白色 body/13.5，内边距 8/12，
  圆角 radius/md；右侧跟 32px 头像（灰色圆形占位，写「我」）
- theirs（总管/Bot）：左对齐，填充 color/card，描边 1px color/border，文字 color/text，
  左侧 32px 圆形头像；气泡上方一行 caption/11.5 color/text-3 显示说话者名字
- system（系统行）：居中，无头像无气泡，文字 caption/11.5 color/text-3，底色
  color/sunken，内边距 2/8，圆角 radius/sm

气泡之间间距 12；回合之间 20。
```

### 1.3 `NavItem` / `InputBox` / `Chip`

```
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

---

## §2 屏 A — 落地首屏（空态）★ 最重要

```
在 Figma 新建 Frame「A-落地首屏」，1440×900，填充 color/page。

左侧边栏（宽 232，填充 color/card，右边框 1px color/border）：
- 顶部品牌行高 48：小方块图标（color/primary 底，白色 3×3 网格图标）+ 文字「BlockMemory」
- 第一项（active）：图标 + 「总管」—— 必须是侧栏第一项并且高亮
- 分组标题「协作」（caption/11.5 color/text-3）：工单、花名册
- 分组标题「资源库」：首页、工作目录、技能库、插件、界面部件、知识库
- 分组标题「记忆」：记忆中心、用户画像、人格配置、会话历史
- 分组标题「系统」：定时任务、工作流编排、流程编排、系统设置
- 底部小卡片：「当前人格」+ 名称

右侧主区（宽 1208）：
- 内容垂直居中，容器最大宽 680，水平居中
- 顶部：64px 圆形头像（color/primary-soft 底，color/primary 线性图标）+ 下方
  「总管」title/14
- 主标题：「有什么要我做的？」 hero/24，居中
- 副标题：「说一句话就行 —— 我来拆活、找人、盯着做完。」 body/13.5 color/text-2，居中
- 下方 32px 间距放 InputBox（宽 680），占位文字「说你要做什么…」
- InputBox 下方一行 caption/11.5 color/text-3：「默认目录 D:\Projects\demo」+
  右侧「高级设置 ▾」
- 主区右上角放一个 icon-only 按钮「···」（title=群信息）

禁止出现：「请先建群」「请选择项目」「还没有群，点右上角＋」这类要求用户先填/先选的
文案。首屏只有一件事：说话。
验收：输入框必须在不滚动的情况下可见；侧栏第一项必须是「总管」且高亮。
```

---

## §3 屏 B — 说一句需求，总管接住

```
新建 Frame「B-接住需求」，沿用屏 A 的边栏（做成实例引用）。

主区改为对话流（左右内边距 20，最大宽 680 居中）：
1. 我的气泡（右）：「给登录接口加上限流，1分钟10次」
2. 总管气泡（左，头像 + 名字「总管」）：
   - 正文：「好，这活我接了。」
   - 气泡内嵌一张 TicketCard（state=running）：标题「给登录接口加限流」，
     执行者「侦察兵 · 正在做」，进度条走到约 30%，右上角「用时 2 分钟」
3. 底部 InputBox

要点：
- 总管**先说话再出卡**——卡是它这句话的附件，不是独立的系统回执
- TicketCard 嵌在总管气泡内部（不要居中做成系统通知）
- 卡上不要出现 ticket_id / bot_id / attempt_no 这类排障字段
```

---

## §4 屏 C — 待验收（闭环唯一必须动手的地方）

```
新建 Frame「C-待验收」，沿用边栏。

对话流（从上到下）：
1. 我的气泡：「给登录接口加上限流，1分钟10次」
2. 总管气泡 + TicketCard(running)
3. 总管气泡：
   - 正文：「做完了，你看一下。」
   - 内嵌 TicketCard(state=pending)：
     · 状态点 ◑ + 「待验收」+ 右上「用时 4 分钟 · 改了 2 个文件」
     · 标题「给登录接口加限流」
     · 执行者「侦察兵」
     · 摘要三行：
       「改了 internal/auth/login.go：加了 per-IP 计数 + 滑动窗口」
       「新增 config/ratelimit.yaml，默认 10 次/分钟」
       「跑过 go test ./internal/auth/ 全绿」
     · 按钮行：[验收通过]（primary 实底） [退回返工]（次按钮）
4. 底部 InputBox，提示行文字：
   「/accept /return /cancel /discuss · 也可以直接打字」

要点：
- 「验收通过」是**唯一**主按钮；「取消工单」不要出现在这里（收进抽屉）
- 按钮直接长在卡上，用户不需要记住 /accept 这种命令
- 三行摘要要让人不点开就能判断
```

---

## §5 屏 D — Worker 提问

```
新建 Frame「D-提问卡」，沿用边栏。

对话流末尾追加一个总管气泡：
- 正文：「它有个问题要问你。」
- 内嵌 TicketCard(state=waiting)：
  · 状态点「?」+ 「等待你答复」（color/warning）
  · 标题「给登录接口加限流」
  · 问题正文（body/13.5）：「限流按 IP 还是按用户账号？」
  · 一行 Chip： [按 IP] [按账号] [两者都要]
  · Chip 下方一个单行输入框，占位「或者直接打字…」

要点：
- 提问卡与验收卡**同构**（同一个 TicketCard 组件的不同 state），用户学一次就够
- Chip 是可点选的，下面必须留自由输入（模型给的选项往往不全）
- 「等待你答复」用 warning 色，与执行中的蓝、待验收的琥珀区分
```

---

## §6 屏 E — 工单详情抽屉（后台，默认不出现）

```
新建 Frame「E-工单抽屉」，1440×900。在屏 B 的画面上，右侧叠一个抽屉：
宽 420，高满，填充 color/card，左边框 1px color/border，阴影
0 8px 24px rgba(16,24,40,.10)。对话流左侧被压暗 0（不遮挡，只挤压）。

抽屉内容（自上而下，Auto Layout 纵向，间距 16，内边距 20）：
1. 头部：标题「给登录接口加限流」（title/14）+ 右上关闭 ✕ 按钮
2. 状态行：「● 执行中 · 侦察兵 · 第 1 次尝试」（caption/11.5 color/text-2）
3. 分隔线
4. 「目标」小标题 + 正文（body/13.5）
5. 「验收标准」小标题 + 正文（若无则显示「（未指定）」color/text-3）
6. 「过程」小标题 + 折叠列表（每行 caption/11.5，color/text-2）：
   ▸ 读了 3 个文件
   ▸ 改了 internal/auth/login.go
   ▸ 跑了 go test（通过）
7. 「给它留言」小标题 + 单行输入框 + 下方小字「运行中：下一轮生效」
8. 底部按钮行：[先讨论] [退回返工] [取消工单]

要点：
- 抽屉从右侧滑出，**不遮挡**对话流（用户要对照着看）
- 「过程」默认折叠
- 底部按钮与卡上的按钮是同一套（同一个写路径）
```

---

## §7 深色模式（最后做）

```
把 §0 变量集的 mode 切到 Dark，确认五屏都自动跟随。
重点核这几项（深色下最容易出问题）：
1. 1px 边框在深色下仍然可辨（color/border #232529 在 #0B0C0E 上偏低，
   必要时抽屉/卡片改用 color/border-strong #33363C）
2. 我的气泡用 color/primary #7C7CF0 + 白字，对比度 ≥ 4.5:1
3. 状态色在深色下用 Dark mode 的值（success #4ADE80 / warning #FBBF24 /
   danger #F87171 / info #60A5FA），不要直接复用浅色值
4. 输入区 color/sunken #18191D 与页面底 #0B0C0E 要能分出层次
```

---

## §8 每屏交付前自查（逐条打勾）

```
□ 这一屏用户下一步该做什么，一眼看得出吗？
□ 有没有出现任何要求用户"先填/先选"的东西？（有就是没改对）
□ 状态是「颜色 + 文字 + 点形状」三重编码吗？
□ 首屏输入框在不滚动的情况下可见吗？
□ 侧栏第一项是「总管」并且高亮吗？
□ 正文对比度 ≥ 4.5:1 吗？
□ icon-only 按钮都带 title / aria-label 吗？
□ 图标全是 SVG，没有用 emoji 吗？
□ 间距全部走变量（space/*），没有写死的魔法数字吗？
□ 动效：hover 120ms、状态切换 200ms、抽屉 250ms；呼吸动画在
  prefers-reduced-motion 下关闭 —— 在 Figma 里用注释标出来
```
