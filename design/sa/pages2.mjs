// 第二批页面：侧栏其余 16 个导航项对应的画面（G–V）。
// 每个函数返回 { name, svg }；由 gen.mjs 统一按浅/深主题输出。
// 版面约定：内容区从 y≈100 起，底边留到 876（画板 900），每页都要填满。

import { makeKit, PX, PW, J } from './kit2.mjs'

export function makePages2(k) {
  const K = makeKit(k)
  const {
    W, H, R, S, FONT, MONO, I, STATUS,
    rect, line, circle, tx, txMid, tw, icon, avatar,
    statusDot, statusBadge, sidebar, hudFrame, frame, btn, urlBar, taskLine, workerRow,
    shell, pageHead, toolbar, searchBox, segTabs, chip, panel, metricTile, metricRow,
    table, stCell, iconCell, toggleCell, toggle, kv, field, barChart, hBar, emptyState, notice, listRow,
  } = K

  const pages = []
  const add = (name, fn) => pages.push({ name, fn })

  /** 小节标题：左标题 + 右说明 */
  const secTitle = (x, y, w, t, title, right = null) => {
    let o = tx(x, y + 12, title, { size: 13, weight: 600, fill: t.text })
    if (right) o += tx(x + w, y + 12, right, { size: 11.5, fill: t.text3, anchor: 'end' })
    return { svg: o, h: 24 }
  }

  /** 时间 + 状态点 + 文本 + 右对齐尾巴 的活动行 */
  const actRow = (x, y, w, t, [time, kind, text, tail], last = false) => {
    let o = txMid(x, y + 14, time, { size: 11.5, fill: t.text3, family: MONO })
    o += statusDot(x + 46, y + 14, kind, t, 4)
    o += txMid(x + 60, y + 14, text, { size: 13, fill: t.text2 })
    if (tail) o += txMid(x + w, y + 14, tail, { size: 11.5, fill: t.text3, anchor: 'end' })
    if (!last) o += line(x, y + 28, x + w, y + 28, t.border, 1)
    return { svg: o, h: 30 }
  }

  // ═════════════════ G 花名册 ═════════════════
  add('G-花名册', (t) => {
    const sh = shell(t, {
      active: 'roster',
      title: '花名册',
      sub: '有哪些 Worker · 按领域 × 项目长驻，不是每单新建',
      actions: [
        { label: '重载名册', w: 92 },
        { label: '新建 Worker', w: 112, variant: 'primary' },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const tb = toolbar(t, y, { placeholder: '搜索 Bot', searchW: 300, tabs: ['全部', '可派工', '已停用'], active: 0, right: '共 8 个 · 6 个可派工' })
    out += tb.svg
    y += tb.h + S[4]

    const LW = 736
    const RX = PX + LW + 24
    const RW = PW - LW - 24

    const p = panel(PX, y, LW, H - y - 24, t, { title: 'Worker', right: '点开看完整报告与历史' })
    out += p.svg
    let ly = p.top
    const rows = [
      ['后端工程师', '服务端代码、接口、数据库迁移', I.code, 'running', '执行中', '2 个项目'],
      ['前端工程师', '页面、组件、样式与交互', I.panel, 'ready', '空闲', '2 个项目'],
      ['测试工程师', '用例设计、回归、自动化', J.flask, 'ready', '空闲', '1 个项目'],
      ['代码评审员', 'PR 审查、规范与风险', J.shield, 'ready', '空闲', '3 个项目'],
      ['文档助手', '文档撰写、变更说明、README', I.doc, 'running', '执行中', '1 个项目'],
      ['微信群监听', '消息监听与上报 · 无工作目录', I.eye, 'resident', '运行中', '无工作目录'],
      ['调研员', '资料检索、竞品与方案对比', I.search, 'ready', '空闲', '无工作目录'],
      ['运维值守', '已停用', I.cpu, 'stopped', '已停用', '—'],
    ]
    rows.forEach(([name, domain, glyph, kind, stText, projects], i) => {
      const r = workerRow(PX + 8, ly, LW - 16, t, { name, domain, glyph, statusKind: kind, statusText: stText, projects })
      out += r.svg
      if (i < rows.length - 1) out += line(PX + 16, ly + r.h, PX + LW - 16, ly + r.h, t.border, 1)
      ly += r.h
    })
    ly += S[4]

    const st1 = secTitle(PX + 16, ly, LW - 32, t, '最近派活', '路由派给谁、什么时候')
    out += st1.svg
    ly += st1.h
    const dispatch = [
      ['21:09', 'running', '登录页错误提示改版', '前端工程师'],
      ['21:02', 'accept', '登录接口加限流', '后端工程师'],
      ['20:31', 'ask', 'PR #128 审查', '代码评审员'],
      ['19:47', 'done', '变更说明撰写', '文档助手'],
    ]
    dispatch.forEach((r, i) => {
      const a = actRow(PX + 16, ly, LW - 32, t, r, i === dispatch.length - 1)
      out += a.svg
      ly += a.h
    })

    // 右栏：构成与说明
    const p2 = panel(RX, y, RW, H - y - 24, t, { title: '名册构成' })
    out += p2.svg
    let ry = p2.top
    const stat = [
      ['8', 'Worker 总数'],
      ['6', '可派工'],
      ['1', '常驻监听'],
      ['1', '已停用'],
    ]
    const cw = (RW - 32 - 12) / 2
    stat.forEach(([num, label], i) => {
      const cx = RX + 16 + (i % 2) * (cw + 12)
      const cy = ry + Math.floor(i / 2) * 68
      out += rect(cx, cy, cw, 56, R.md, t.sunken)
      out += tx(cx + 12, cy + 28, num, { size: 18, weight: 600, fill: 'url(#gHero)' })
      out += tx(cx + 12, cy + 44, label, { size: 11.5, fill: t.text3 })
    })
    ry += 68 * 2 + S[4]

    const st2 = secTitle(RX + 16, ry, RW - 32, t, '按领域分布')
    out += st2.svg
    ry += st2.h - 2
    const dist = [
      ['服务端', 2, 25],
      ['前端', 1, 13],
      ['测试', 1, 13],
      ['评审', 1, 13],
      ['文档', 1, 13],
      ['监听 / 调研', 2, 25],
    ]
    for (const [label, n, pct] of dist) {
      out += txMid(RX + 16, ry + 9, label, { size: 12, fill: t.text2 })
      out += hBar(RX + 96, ry + 5, RW - 32 - 96 - 36, pct, t)
      out += txMid(RX + RW - 16, ry + 9, String(n), { size: 12, fill: t.text3, anchor: 'end' })
      ry += 24
    }
    ry += S[3]

    const st3 = secTitle(RX + 16, ry, RW - 32, t, '近 7 天派活', '谁最忙')
    out += st3.svg
    ry += st3.h - 2
    const busy = [
      ['后端工程师', 14, 34],
      ['前端工程师', 9, 22],
      ['文档助手', 7, 17],
      ['测试工程师', 6, 15],
      ['代码评审员', 5, 12],
    ]
    for (const [label, n, pct] of busy) {
      out += txMid(RX + 16, ry + 9, label, { size: 12, fill: t.text2 })
      out += hBar(RX + 96, ry + 5, RW - 32 - 96 - 36, pct, t)
      out += txMid(RX + RW - 16, ry + 9, String(n), { size: 12, fill: t.text3, anchor: 'end' })
      ry += 24
    }
    ry += S[3]

    out += notice(RX + 16, ry, RW - 32, t, {
      glyph: I.brain,
      text: 'Worker 是长驻 Agent，上下文按「领域 × 项目」累积',
      h: 52,
    }).svg
    ry += 52 + S[3]

    out += kv(RX + 16, ry, RW - 32, '上下文隔离', '按「领域 × 项目」键', t).svg
    ry += 36
    out += kv(RX + 16, ry, RW - 32, '并发上限', '每 Worker 2 单', t).svg

    return { name: 'G-花名册', svg: frame('G-花名册', out, t) }
  })

  // ═════════════════ H 全部任务 ═════════════════
  add('H-全部任务', (t) => {
    const sh = shell(t, {
      active: 'tasks',
      title: '全部任务',
      sub: '一次性任务 + 常驻任务 · 状态由 Worker 回执驱动',
      actions: [{ label: '刷新', w: 72 }],
    })
    let out = sh.svg
    let y = sh.y

    const tb = toolbar(t, y, {
      placeholder: '搜标题 / 目标',
      searchW: 300,
      tabs: ['全部', '执行中', '待验收', '已完成', '常驻'],
      active: 0,
      right: '共 42 个任务',
    })
    out += tb.svg
    y += tb.h + S[4]

    const cols = [
      { label: '任务', w: 340 },
      { label: 'Worker', w: 170 },
      { label: '状态', w: 150 },
      { label: '形态', w: 110 },
      { label: '工作目录', w: 230, mono: true },
      { label: '更新', w: 152, align: 'end' },
    ]
    const rows = [
      ['登录接口加限流', '后端工程师', 'accept', '一次性', 'D:\\proj\\api', '12 分钟前'],
      ['登录页错误提示改版', '前端工程师', 'running', '一次性', 'D:\\proj\\web', '3 分钟前'],
      ['微信群监听', '微信群监听', 'resident', '常驻', '无工作目录', '刚刚'],
      ['回归用例补全', '测试工程师', 'running', '一次性', 'D:\\proj\\api', '18 分钟前'],
      ['PR #128 审查', '代码评审员', 'ask', '一次性', 'D:\\proj\\api', '1 小时前'],
      ['竞品方案对比', '调研员', 'accept', '一次性', '无工作目录', '4 小时前'],
      ['接口文档补全', '文档助手', 'accept', '一次性', 'D:\\proj\\api', '昨天'],
      ['变更说明撰写', '文档助手', 'done', '一次性', 'D:\\proj\\web', '昨天'],
      ['支付回调幂等处理', '后端工程师', 'done', '一次性', 'D:\\proj\\api', '2 天前'],
      ['用户表加索引', '后端工程师', 'done', '一次性', 'D:\\proj\\api', '5 天前'],
      ['构建失败排查', '运维值守', 'failed', '一次性', 'D:\\proj\\api', '3 天前'],
      ['前端视觉回归基线更新', '前端工程师', 'done', '一次性', 'D:\\proj\\web', '6 天前'],
      ['依赖漏洞扫描', '运维值守', 'cancelled', '一次性', 'D:\\proj\\api', '1 周前'],
      ['旧日志归档', '运维值守', 'stopped', '常驻', '无工作目录', '1 周前'],
    ].map(([title, worker, kind, form, dir, when]) => [
      title,
      iconCell(I.user, t, worker),
      stCell(kind, t),
      (x, cy) => chip(x, cy, form, t, { color: form === '常驻' ? t.success : t.text3 }).svg,
      (x, cy) => txMid(x, cy, dir, { size: 12, fill: dir === '无工作目录' ? t.text3 : t.text2, family: MONO }),
      when,
    ])
    const t2 = table(PX, y, PW, cols, rows, t, { rowH: 42, headH: 30 })
    out += t2.svg
    y += t2.h + S[4]

    out += notice(PX, y, PW, t, {
      glyph: I.ticket,
      text: '任务状态只在 Worker 页与这里展示；主界面不出状态气泡，只驱动一行任务小字',
      action: { label: '查看规则', w: 92 },
      h: 52,
    }).svg

    return { name: 'H-全部任务', svg: frame('H-全部任务', out, t) }
  })

  // ═════════════════ I 首页（概览） ═════════════════
  add('I-首页', (t) => {
    const sh = shell(t, {
      active: 'home',
      title: '首页',
      sub: '进程概览 · 会话、Token 与最近活动',
      actions: [
        { label: '刷新', w: 72 },
        { label: '新建会话', w: 100, variant: 'primary' },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const mr = metricRow(PX, y, PW, t, [
      { num: '12', label: '活跃会话', delta: '今日 +3', deltaColor: t.success },
      { num: '42', label: '任务总数', delta: '6 执行中', deltaColor: t.info },
      { num: '1.28M', label: '今日 Token', delta: '较昨日 −8%', deltaColor: t.success },
      { num: '86%', label: '一次通过率', delta: '近 30 天', deltaColor: t.text3 },
    ])
    out += mr.svg
    y += mr.h + S[4]

    const LW = 736
    const RX = PX + LW + 24
    const RW = PW - LW - 24

    // Token 趋势
    const p1 = panel(PX, y, LW, 268, t, { title: 'Token 趋势', right: '近 12 小时 · 单位 tokens · k = 千' })
    out += p1.svg
    const data = [
      ['10', 42], ['11', 68], ['12', 95], ['13', 120], ['14', 88], ['15', 64],
      ['16', 110], ['17', 146], ['18', 132], ['19', 96], ['20', 74], ['21', 58],
    ]
    out += barChart(PX + 16, p1.top + 4, LW - 32, 150, data, t, { highlight: 7 })
    data.forEach(([label], i) => {
      const bx = PX + 16 + i * ((LW - 32 + 6) / 12) + ((LW - 32 - 11 * 6) / 12) / 2
      out += tx(bx, p1.top + 172, label, { size: 10.5, fill: t.text3, anchor: 'middle', family: MONO })
    })
    out += tx(PX + 16, p1.top + 196, '峰值 17:00 · 146k tokens', { size: 11.5, fill: t.text3 })
    out += tx(PX + LW - 16, p1.top + 196, '合计 1.09M', { size: 11.5, fill: t.text2, anchor: 'end' })

    // 最近活动
    const p2 = panel(PX, y + 284, LW, H - (y + 284) - 24, t, { title: '最近活动', right: '实时' })
    out += p2.svg
    let ay = p2.top
    const acts = [
      ['21:14', 'accept', '后端工程师 完成任务「登录接口加限流」', '待验收'],
      ['21:09', 'running', '前端工程师 开始任务「登录页错误提示改版」', '执行中'],
      ['20:52', 'resident', '微信群监听 上报 1 条', '运行中'],
      ['20:31', 'ask', '代码评审员 提问：是否允许改动公共中间件？', '等待你答复'],
      ['19:47', 'done', '文档助手 完成任务「变更说明撰写」', '已完成'],
      ['18:20', 'discussing', '路由 拉群「登录限流 + 前端提示」', '协作群'],
      ['17:05', 'done', '测试工程师 完成任务「回归用例补全」', '已完成'],
      ['16:02', 'done', '后端工程师 完成任务「支付回调幂等处理」', '已完成'],
    ]
    acts.forEach((r, i) => {
      const a = actRow(PX + 16, ay, LW - 32, t, r, i === acts.length - 1)
      out += a.svg
      ay += a.h
    })

    // 右栏：会话
    const p3 = panel(RX, y, RW, H - y - 24, t, { title: '会话', right: '12 个活跃' })
    out += p3.svg
    let sy = p3.top
    const sess = [
      ['登录接口加限流', 'D:\\proj\\api', 'running', '3 分钟前'],
      ['登录页错误提示改版', 'D:\\proj\\web', 'running', '8 分钟前'],
      ['微信群监听', '无工作目录', 'resident', '刚刚'],
      ['PR #128 审查', 'D:\\proj\\api', 'ask', '1 小时前'],
      ['竞品方案对比', '无工作目录', 'accept', '4 小时前'],
      ['回归用例补全', 'D:\\proj\\api', 'running', '18 分钟前'],
      ['变更说明撰写', 'D:\\proj\\web', 'done', '昨天'],
      ['支付回调幂等处理', 'D:\\proj\\api', 'done', '2 天前'],
    ]
    sess.forEach(([goal, dir, kind, when], i) => {
      out += statusDot(RX + 20, sy + 16, kind, t, 4)
      out += tx(RX + 34, sy + 14, goal, { size: 13, weight: 500, fill: t.text })
      out += tx(RX + 34, sy + 30, dir, { size: 11.5, fill: t.text3, family: MONO })
      out += txMid(RX + RW - 16, sy + 16, when, { size: 11.5, fill: t.text3, anchor: 'end' })
      if (i < sess.length - 1) out += line(RX + 16, sy + 40, RX + RW - 16, sy + 40, t.border, 1)
      sy += 42
    })
    sy += S[3]
    out += rect(RX + 16, sy, RW - 32, 36, R.md, t.sunken)
    out += icon(RX + 28, sy + 10, 16, I.folder, { stroke: t.text3, sw: 1.5 })
    out += txMid(RX + 52, sy + 18, '进程默认目录', { size: 12, fill: t.text3 })
    out += txMid(RX + RW - 28, sy + 18, 'D:\\proj\\api', { size: 12, fill: t.text2, anchor: 'end', family: MONO })
    sy += 36 + S[3]

    out += kv(RX + 16, sy, RW - 32, '后端', '在线 · 12ms', t).svg
    sy += 36
    out += kv(RX + 16, sy, RW - 32, '今日预算剩余', '3.72M / 5M', t).svg
    sy += 36
    out += hBar(RX + 16, sy + 4, RW - 32, 74, t)
    sy += 20 + S[3]
    out += kv(RX + 16, sy, RW - 32, '队列长度', '2 个待派', t).svg

    return { name: 'I-首页', svg: frame('I-首页', out, t) }
  })

  // ═════════════════ J 工作目录 ═════════════════
  add('J-工作目录', (t) => {
    const sh = shell(t, {
      active: 'dirs',
      title: '工作目录',
      sub: '三类目录：项目目录 / 专用区 / 无工作目录 · 保存后于下次派发生效',
      actions: [
        { label: '重新加载', w: 92 },
        { label: '添加目录', w: 96, variant: 'primary' },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const tb = toolbar(t, y, { placeholder: '选择要添加的项目目录', searchW: 340, tabs: ['全部', '项目目录', '专用区'], active: 0, right: '共 7 个目录' })
    out += tb.svg
    y += tb.h + S[4]

    const LW = 736
    const RX = PX + LW + 24
    const RW = PW - LW - 24

    const p = panel(PX, y, LW, 420, t, { title: '目录', right: '仅从列表移除，不删除磁盘目录与会话' })
    out += p.svg
    let ly = p.top
    const dirs = [
      ['D:\\proj\\api', '项目目录', '后端工程师 · 测试工程师 · 代码评审员', 'running'],
      ['D:\\proj\\web', '项目目录', '前端工程师 · 文档助手', 'running'],
      ['D:\\proj\\docs', '专用区', '文档助手（只读）', 'ready'],
      ['D:\\proj\\sandbox', '专用区', '调研员（可写）', 'ready'],
      ['D:\\proj\\design', '项目目录', '前端工程师', 'ready'],
      ['D:\\proj\\legacy', '项目目录', '已停用', 'stopped'],
      ['无工作目录', '不落盘', '微信群监听 · 调研员', 'resident'],
    ]
    dirs.forEach(([path, kind, workers, st], i) => {
      out += icon(PX + 20, ly + 14, 18, I.folder, { stroke: st === 'resident' || st === 'stopped' ? t.text3 : t.primary, sw: 1.5 })
      out += tx(PX + 48, ly + 18, path, { size: 13.5, weight: 500, fill: t.text, family: MONO })
      const c = chip(PX + 48 + tw(path, 13.5) + 12, ly + 13, kind, t, {
        color: kind === '专用区' ? t.warning : kind === '不落盘' ? t.text3 : t.info,
      })
      out += c.svg
      out += tx(PX + 48, ly + 36, workers, { size: 11.5, fill: t.text3 })
      out += statusDot(PX + LW - 24, ly + 22, st, t, 4)
      if (i < dirs.length - 1) out += line(PX + 16, ly + 48, PX + LW - 16, ly + 48, t.border, 1)
      ly += 50
    })

    // 目录详情
    const p2 = panel(PX, y + 436, LW, H - (y + 436) - 24, t, { title: 'D:\\proj\\api', right: '项目目录' })
    out += p2.svg
    let dy = p2.top
    out += kv(PX + 16, dy, LW - 32, '绑定 Worker', '3 个（后端 / 测试 / 评审）', t).svg
    dy += 36
    out += kv(PX + 16, dy, LW - 32, '上下文键', 'backend × D:\\proj\\api', t, { mono: true }).svg
    dy += 36
    out += kv(PX + 16, dy, LW - 32, '会话数', '18', t).svg
    dy += 36
    out += kv(PX + 16, dy, LW - 32, '磁盘占用', '412 MB', t).svg
    dy += 36
    out += kv(PX + 16, dy, LW - 32, '最近活动', '3 分钟前', t).svg
    dy += 36 + S[3]
    const b1 = btn(PX + 16, dy, '从列表移除', t, { variant: 'danger', w: 108 })
    out += b1.svg
    const b2 = btn(PX + 16 + 120, dy, '打开目录', t, { variant: 'ghost', w: 92 })
    out += b2.svg
    const b3 = btn(PX + 16 + 224, dy, '查看会话', t, { variant: 'ghost', w: 92 })
    out += b3.svg

    // 右栏：验收策略
    const p3 = panel(RX, y, RW, H - y - 24, t, { title: '验收策略', right: '任务完成后的验收口径' })
    out += p3.svg
    let ry = p3.top
    const f1 = field(RX + 16, ry, RW - 32, t, { label: '需要人工验收的任务特征', value: '涉及前端页面交付、需要真机点击验证的任务', multiline: true, h: 72 })
    out += f1.svg
    ry += f1.h + S[3]
    const f2 = field(RX + 16, ry, RW - 32, t, { label: '最大复验轮次', value: '3' })
    out += f2.svg
    ry += f2.h + S[3]
    const f3 = field(RX + 16, ry, RW - 32, t, { label: '单件时限（分钟）', value: '30' })
    out += f3.svg
    ry += f3.h + S[3]
    const f4 = field(RX + 16, ry, RW - 32, t, { label: '并发上限', value: '4' })
    out += f4.svg
    ry += f4.h + S[3]
    const f5 = field(RX + 16, ry, RW - 32, t, { label: '失败重试次数', value: '1' })
    out += f5.svg
    ry += f5.h + S[4]

    out += notice(RX + 16, ry, RW - 32, t, {
      glyph: I.clock,
      text: '有未保存的修改',
      action: { label: '保存', w: 72, variant: 'primary' },
      tone: 'warning',
      h: 52,
    }).svg
    ry += 52 + S[3]
    out += kv(RX + 16, ry, RW - 32, '生效时机', '下次派发时', t).svg
    ry += 36
    out += kv(RX + 16, ry, RW - 32, '当前命中', '近 7 天 6 个任务', t).svg

    return { name: 'J-工作目录', svg: frame('J-工作目录', out, t) }
  })

  // ═════════════════ K 技能库 ═════════════════
  add('K-技能库', (t) => {
    const sh = shell(t, {
      active: 'skills',
      title: '技能库',
      sub: 'Worker 可调用的技能 · 带脚本的技能会执行代码',
      actions: [
        { label: '导入', w: 72 },
        { label: '新建技能', w: 100, variant: 'primary' },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const tb = toolbar(t, y, { placeholder: '搜索技能', searchW: 300, tabs: ['全部', '内置', '自定义', '带脚本'], active: 0, right: '共 24 个技能 · 6 个带脚本' })
    out += tb.svg
    y += tb.h + S[4]

    const cols = 3
    const gap = 16
    const cw = (PW - gap * (cols - 1)) / cols
    const ch = 168
    const skills = [
      ['代码检索', '在仓库里按符号、文本、路径定位实现', I.search, '内置', false, '128 次'],
      ['文件编辑', '精确替换、批量改写与补丁应用', I.edit, '内置', false, '96 次'],
      ['命令执行', '在项目目录里跑构建、测试与脚本', J.terminal, '内置', true, '74 次'],
      ['测试运行', '跑指定测试并解析失败原因', J.flask, '内置', true, '41 次'],
      ['文档撰写', '按模板产出变更说明、README 与报告', I.doc, '内置', false, '33 次'],
      ['网页检索', '联网检索并抓取正文要点', J.link, '内置', false, '52 次'],
      ['Grafana 面板', '拉取监控面板数据并生成摘要', J.chart, '自定义', true, '12 次'],
      ['汇率行情', '查询实时汇率并换算', J.zap, '自定义', false, '8 次'],
      ['数据库迁移', '生成并校验 schema 迁移脚本', J.db, '自定义', true, '5 次'],
      ['代码评审', '按规范清单逐条检查改动', J.shield, '内置', false, '27 次'],
      ['依赖检查', '扫描依赖版本与已知漏洞', J.box, '自定义', true, '3 次'],
      ['截图对比', '抓页面截图并与基线比对', I.eye, '自定义', true, '6 次'],
    ]
    skills.forEach(([name, desc, glyph, kind, script, used], i) => {
      const cx = PX + (i % cols) * (cw + gap)
      const cy = y + Math.floor(i / cols) * (ch + gap)
      out += rect(cx, cy, cw, ch, R.md, t.card, t.border, 1)
      out += `<rect x="${cx + 16}" y="${cy}" width="44" height="2" rx="1" fill="url(#gBtn)"/>`
      out += circle(cx + 16 + 16, cy + 34, 16, t.primarySoft)
      out += icon(cx + 16 + 8, cy + 26, 16, glyph, { stroke: t.primary, sw: 1.5 })
      out += tx(cx + 56, cy + 32, name, { size: 14, weight: 600, fill: t.text })
      const c = chip(cx + 56 + tw(name, 14) + 10, cy + 27, kind, t, { color: kind === '自定义' ? t.warning : t.text3 })
      out += c.svg
      out += tx(cx + 16, cy + 72, desc.slice(0, 26), { size: 12.5, fill: t.text2 })
      if (desc.length > 26) out += tx(cx + 16, cy + 90, desc.slice(26), { size: 12.5, fill: t.text2 })
      out += line(cx + 16, cy + ch - 38, cx + cw - 16, cy + ch - 38, t.border, 1)
      if (script) {
        out += icon(cx + 16, cy + ch - 28, 14, J.terminal, { stroke: t.warning, sw: 1.5 })
        out += txMid(cx + 34, cy + ch - 21, '携带可执行脚本', { size: 11.5, fill: t.warning })
      } else {
        out += txMid(cx + 16, cy + ch - 21, '纯提示词技能', { size: 11.5, fill: t.text3 })
      }
      out += txMid(cx + cw - 16, cy + ch - 21, used, { size: 11.5, fill: t.text3, anchor: 'end' })
    })

    return { name: 'K-技能库', svg: frame('K-技能库', out, t) }
  })

  // ═════════════════ L 插件 ═════════════════
  add('L-插件', (t) => {
    const sh = shell(t, {
      active: 'plugins',
      title: '插件',
      sub: '外部能力接入 · 关掉后 Worker 立即不可调用',
      actions: [
        { label: '刷新', w: 72 },
        { label: '安装插件', w: 100, variant: 'primary' },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const tb = toolbar(t, y, { placeholder: '搜索插件', searchW: 300, tabs: ['全部', '已启用', '未启用', '需授权'], active: 0, right: '共 12 个 · 8 个已启用' })
    out += tb.svg
    y += tb.h + S[4]

    const cols = [
      { label: '插件', w: 300 },
      { label: '提供能力', w: 320 },
      { label: '来源', w: 170 },
      { label: '状态', w: 170 },
      { label: '调用', w: 110, align: 'end' },
      { label: '启用', w: 82, align: 'end' },
    ]
    const rows = [
      ['web_search', '联网检索并抓取网页正文', '内置', 'ready', '52', true],
      ['firecrawl', '网页转 Markdown、批量抓取', 'MCP', 'ready', '18', true],
      ['grafana', '读取监控面板与告警', 'MCP', 'ready', '12', true],
      ['github', '仓库、PR、Issue 读写', 'MCP', 'ask', '31', true],
      ['postgres', '只读查询与 schema 检视', 'MCP', 'ready', '9', true],
      ['shell', '在受限沙箱里执行命令', '内置', 'ready', '74', true],
      ['figma', '设计稿读取与图层导出', 'MCP', 'ready', '4', true],
      ['slack', '频道消息发送与读取', 'MCP', 'ask', '0', false],
      ['exchange_rate', '实时汇率查询与换算', 'MCP', 'ready', '8', true],
      ['sentry', '错误聚合与堆栈检索', 'MCP', 'ready', '2', true],
      ['legacy_importer', '旧版数据导入（已弃用）', '本地', 'stopped', '0', false],
      ['local_fs', '本地文件系统读写', '内置', 'ready', '96', true],
    ].map(([name, cap, src, kind, used, on]) => [
      iconCell(J.plug, t, name, { mono: true, color: t.text }),
      cap,
      (x, cy) => chip(x, cy, src, t, { color: src === 'MCP' ? t.info : t.text3 }).svg,
      stCell(kind, t, kind === 'ask' ? '需授权' : kind === 'stopped' ? '已停用' : '就绪'),
      used,
      toggleCell(on, t),
    ])
    const t2 = table(PX, y, PW, cols, rows, t, { rowH: 44, headH: 30 })
    out += t2.svg
    y += t2.h + S[4]

    out += notice(PX, y, PW, t, {
      glyph: J.key,
      text: '2 个插件需要重新授权后才能继续调用',
      action: { label: '去授权', w: 84, variant: 'primary' },
      tone: 'warning',
      h: 52,
    }).svg

    return { name: 'L-插件', svg: frame('L-插件', out, t) }
  })

  // ═════════════════ M 界面部件 ═════════════════
  add('M-界面部件', (t) => {
    const sh = shell(t, {
      active: 'widgets',
      title: '界面部件',
      sub: '把外部数据源做成可嵌入的卡片 · 删掉的进回收站',
      actions: [
        { label: '部件回收站', w: 108 },
        { label: '新建部件', w: 100, variant: 'primary' },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const tb = toolbar(t, y, { placeholder: '搜索部件', searchW: 300, tabs: ['全部', '已启用', '回收站'], active: 0, right: '共 8 个部件' })
    out += tb.svg
    y += tb.h + S[4]

    const LW = 736
    const RX = PX + LW + 24
    const RW = PW - LW - 24

    const cols = 2
    const gap = 16
    const cw = (LW - gap) / cols
    const ch = 168
    const widgets = [
      ['Grafana 监控', '核心接口 P99 延迟与错误率', J.chart, 'https://grafana.internal/d/api-latency', 'running', '12 分钟前'],
      ['汇率行情', 'USD / CNY 实时汇率与 24h 变化', J.zap, 'https://api.exchangerate.host/latest', 'running', '刚刚'],
      ['构建状态', 'CI 流水线最近 10 次结果', J.git, 'https://ci.internal/api/builds', 'running', '5 分钟前'],
      ['服务健康', '各依赖服务的存活探测', J.shield, 'https://health.internal/summary', 'ready', '1 小时前'],
      ['Token 预算', '本月额度消耗与剩余', I.cpu, 'https://api.internal/usage', 'running', '20 分钟前'],
      ['值班表', '本周值班人与联系方式', I.users, 'https://rota.internal/this-week', 'stopped', '3 天前'],
      ['错误聚合', 'Sentry 近 24 小时新增错误', J.target, 'https://sentry.internal/api/stats', 'running', '35 分钟前'],
      ['发布日历', '本月计划发布与冻结窗口', I.clock, 'https://release.internal/calendar', 'ready', '2 小时前'],
    ]
    widgets.forEach(([name, desc, glyph, url, kind, when], i) => {
      const cx = PX + (i % cols) * (cw + gap)
      const cy = y + Math.floor(i / cols) * (ch + gap)
      out += rect(cx, cy, cw, ch, R.md, t.card, t.border, 1)
      out += `<rect x="${cx + 16}" y="${cy}" width="44" height="2" rx="1" fill="url(#gBtn)"/>`
      out += circle(cx + 16 + 16, cy + 32, 16, t.primarySoft)
      out += icon(cx + 16 + 8, cy + 24, 16, glyph, { stroke: t.primary, sw: 1.5 })
      out += tx(cx + 56, cy + 30, name, { size: 14, weight: 600, fill: t.text })
      out += statusDot(cx + cw - 24, cy + 25, kind, t, 4)
      out += tx(cx + 16, cy + 64, desc, { size: 12.5, fill: t.text2 })
      out += rect(cx + 16, cy + 82, cw - 32, 28, R.sm, t.sunken)
      out += txMid(cx + 26, cy + 96, url.slice(0, 40), { size: 11.5, fill: t.text3, family: MONO })
      out += line(cx + 16, cy + ch - 36, cx + cw - 16, cy + ch - 36, t.border, 1)
      out += txMid(cx + 16, cy + ch - 19, when, { size: 11.5, fill: t.text3 })
      out += txMid(cx + cw - 16, cy + ch - 19, '编辑 ›', { size: 12, weight: 500, fill: t.primary, anchor: 'end' })
    })

    // 右栏：新建部件
    const p = panel(RX, y, RW, H - y - 24, t, { title: '新建部件', right: '填完点创建' })
    out += p.svg
    let ry = p.top
    const f1 = field(RX + 16, ry, RW - 32, t, { label: '名称', value: '如：Grafana 监控 / 汇率行情', placeholder: true })
    out += f1.svg
    ry += f1.h + S[3]
    const f2 = field(RX + 16, ry, RW - 32, t, { label: '描述', value: '留空自动生成', placeholder: true })
    out += f2.svg
    ry += f2.h + S[3]
    const f3 = field(RX + 16, ry, RW - 32, t, { label: '面板 URL', value: 'https://…（如 Grafana 面板页）', placeholder: true, mono: true })
    out += f3.svg
    ry += f3.h + S[3]
    const f4 = field(RX + 16, ry, RW - 32, t, { label: '数据 API', value: 'https://api.example.com/data', placeholder: true, mono: true })
    out += f4.svg
    ry += f4.h + S[3]

    out += tx(RX + 16, ry + 11, '请求头', { size: 11.5, fill: t.text3 })
    ry += 18
    out += rect(RX + 16, ry, (RW - 32 - 10) / 2, 36, R.md, t.sunken)
    out += txMid(RX + 28, ry + 18, 'Header 名', { size: 12.5, fill: t.text3 })
    out += rect(RX + 16 + (RW - 32 - 10) / 2 + 10, ry, (RW - 32 - 10) / 2, 36, R.md, t.sunken)
    out += txMid(RX + 28 + (RW - 32 - 10) / 2 + 10, ry + 18, '值', { size: 12.5, fill: t.text3 })
    ry += 36 + S[3]

    const f5 = field(RX + 16, ry, RW - 32, t, { label: '绑定工具（可选）', value: '如 web_search__firecrawl_search', placeholder: true, mono: true })
    out += f5.svg
    ry += f5.h + S[3]
    const f6 = field(RX + 16, ry, RW - 32, t, { label: '刷新间隔（秒）', value: '300' })
    out += f6.svg
    ry += f6.h + S[4]

    const bc = btn(RX + 16, ry, '创建部件', t, { variant: 'primary', w: 108 })
    out += bc.svg
    const bg = btn(RX + 16 + 120, ry, '取消', t, { variant: 'ghost', w: 72 })
    out += bg.svg
    ry += 32 + S[4]

    out += notice(RX + 16, ry, RW - 32, t, {
      glyph: J.trash,
      text: '删除的部件可在回收站恢复',
      h: 48,
    }).svg

    return { name: 'M-界面部件', svg: frame('M-界面部件', out, t) }
  })

  // ═════════════════ N 知识库 ═════════════════
  add('N-知识库', (t) => {
    const sh = shell(t, {
      active: 'kb',
      title: '知识库',
      sub: '检索内部文档与沉淀 · 命中结果会被路由与 Worker 引用',
      actions: [{ label: '接入文档', w: 100, variant: 'primary' }],
    })
    let out = sh.svg
    let y = sh.y

    // 大搜索框
    out += rect(PX, y, PW, 52, R.lg, t.sunken, t.border, 1)
    out += icon(PX + 18, y + 18, 16, I.search, { stroke: t.text3, sw: 1.5 })
    out += txMid(PX + 46, y + 26, '搜文档、变更记录、接口说明…', { size: 14, fill: t.text3 })
    const b = btn(PX + PW - 16 - 88, y + 10, '检索', t, { variant: 'primary', w: 88, h: 32 })
    out += b.svg
    y += 52 + S[3]

    let cx = PX
    for (const label of ['接口文档', '变更记录', '架构设计', '复盘与经验', '接入指南']) {
      const c = chip(cx, y + 10, label, t)
      out += c.svg
      cx += c.w + 8
    }
    y += 34 + S[4]

    // 空态面板
    const eh = 380
    out += rect(PX, y, PW, eh, R.md, t.card, t.border, 1)
    out += emptyState(PX, y, PW, eh, t, {
      glyph: I.book,
      title: '知识库功能开发中',
      desc: '接入文档后，这里会显示可检索的片段与引用来源',
      action: '接入文档',
    })
    y += eh + S[4]

    // 计划中的能力
    const st = secTitle(PX, y, PW, t, '接入后会解锁', '三项能力')
    out += st.svg
    y += st.h
    const caps = [
      ['片段检索', '按语义与关键词命中段落，附来源链接', I.search],
      ['引用溯源', 'Worker 的结论会标出引用了哪篇文档', J.link],
      ['沉淀回流', '任务完成后自动把结论写回知识库', I.brain],
    ]
    const cw = (PW - 32) / 3
    caps.forEach(([name, desc, glyph], i) => {
      const x = PX + i * (cw + 16)
      out += rect(x, y, cw, 96, R.md, t.sunken)
      out += circle(x + 16 + 14, y + 28, 14, t.primarySoft)
      out += icon(x + 16 + 6, y + 20, 16, glyph, { stroke: t.primary, sw: 1.5 })
      out += tx(x + 52, y + 32, name, { size: 13.5, weight: 600, fill: t.text })
      out += tx(x + 16, y + 60, desc.slice(0, 24), { size: 12, fill: t.text2 })
      if (desc.length > 24) out += tx(x + 16, y + 78, desc.slice(24), { size: 12, fill: t.text2 })
    })

    return { name: 'N-知识库', svg: frame('N-知识库', out, t) }
  })

  // ═════════════════ O 记忆中心 ═════════════════
  add('O-记忆中心', (t) => {
    const sh = shell(t, {
      active: 'memory',
      title: '记忆中心',
      sub: '经验技能 · 角色自进化准则 · 画像与项目偏好摘要',
      actions: [
        { label: '导出', w: 72 },
        { label: '写入记忆', w: 100, variant: 'primary' },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const LW = 736
    const RX = PX + LW + 24
    const RW = PW - LW - 24

    // 经验技能
    const p1 = panel(PX, y, LW, 356, t, { title: '经验技能', right: '从完成任务里自动提炼 · 12 条' })
    out += p1.svg
    let ly = p1.top
    const exp = [
      ['限流类改动先确认中间件位置', '后端工程师', '命中 4 次', 'running'],
      ['前端改版先跑视觉回归再交付', '前端工程师', '命中 3 次', 'running'],
      ['迁移脚本必须带回滚路径', '后端工程师', '命中 2 次', 'ready'],
      ['评审先看边界条件再看风格', '代码评审员', '命中 5 次', 'running'],
      ['文档变更说明要写清影响面', '文档助手', '命中 2 次', 'ready'],
      ['破坏性操作先确认再执行', '全部角色', '命中 9 次', 'running'],
    ]
    exp.forEach(([text, who, hit, kind], i) => {
      out += statusDot(PX + 24, ly + 16, kind, t, 4)
      out += tx(PX + 40, ly + 20, text, { size: 13, fill: t.text })
      out += tx(PX + 40, ly + 37, who, { size: 11.5, fill: t.text3 })
      out += txMid(PX + LW - 20, ly + 20, hit, { size: 11.5, fill: t.text3, anchor: 'end' })
      if (i < exp.length - 1) out += line(PX + 16, ly + 46, PX + LW - 16, ly + 46, t.border, 1)
      ly += 48
    })

    // 角色自进化准则
    const p2 = panel(PX, y + 372, LW, H - (y + 372) - 24, t, { title: '角色自进化准则', right: '≤ 300 字 · 写进各角色提示词' })
    out += p2.svg
    let gy = p2.top
    out += rect(PX + 16, gy, LW - 32, 120, R.md, t.sunken)
    const rules = [
      '1. 先给结论，再给依据；不把过程倒给用户。',
      '2. 改动前确认影响面，破坏性操作必须先问。',
      '3. 完成后自检：能跑通、有回滚、说得清。',
      '4. 不确定就说不确定，不编造已完成的部分。',
    ]
    rules.forEach((r, i) => {
      out += tx(PX + 30, gy + 28 + i * 25, r, { size: 13, fill: t.text2 })
    })
    gy += 120 + S[3]
    out += tx(PX + 16, gy + 11, '当前角色', { size: 11.5, fill: t.text3 })
    let ccx = PX + 76
    for (const [label, cur] of [['后端工程师', true], ['前端工程师', false], ['测试工程师', false], ['代码评审员', false]]) {
      const c = chip(ccx, gy + 7, label, t, cur ? { color: t.primary, bg: t.primarySoft } : {})
      out += c.svg
      ccx += c.w + 8
    }
    out += txMid(PX + LW - 16, gy + 7, '96 / 300 字', { size: 11.5, fill: t.text3, anchor: 'end' })
    gy += 24 + S[3]
    out += kv(PX + 16, gy, LW - 32, '上次演化', '今天 19:47 · 由 6 个完成任务提炼', t).svg
    gy += 36
    out += kv(PX + 16, gy, LW - 32, '被引用', '路由 + 8 个 Worker', t).svg

    // 右栏：两个摘要
    const p3 = panel(RX, y, RW, 300, t, { title: '用户画像摘要', right: '自动维护' })
    out += p3.svg
    let ry = p3.top
    out += rect(RX + 16, ry, RW - 32, 168, R.md, t.sunken)
    const prof = [
      '偏好简洁直接的结论，不要过程复述。',
      '技术栈以 Go + Vue 3 为主，习惯看测试输出。',
      '对破坏性操作要求先确认再执行。',
      '前端交付需要人工验收。',
    ]
    prof.forEach((r, i) => {
      out += tx(RX + 30, ry + 30 + i * 30, r, { size: 12.5, fill: t.text2 })
    })
    ry += 168 + S[3]
    out += tx(RX + 16, ry + 11, '来源', { size: 11.5, fill: t.text3 })
    out += txMid(RX + RW - 16, ry + 7, '近 30 天会话 · 12 次更新', { size: 11.5, fill: t.text3, anchor: 'end' })
    ry += 24
    out += hBar(RX + 16, ry, RW - 32, 62, t)

    const p4 = panel(RX, y + 316, RW, H - (y + 316) - 24, t, { title: '项目偏好摘要', right: '按项目分开' })
    out += p4.svg
    let py = p4.top
    const projs = [
      ['D:\\proj\\api', 'Go 1.22 · 迁移必须带回滚 · 单测覆盖新分支'],
      ['D:\\proj\\web', 'Vue 3 + TS · 改版后跑视觉回归 · 不引入新依赖'],
      ['D:\\proj\\docs', '只读 · 变更说明同步到 CHANGELOG'],
      ['D:\\proj\\sandbox', '可写 · 试验性改动不合并主分支'],
      ['无工作目录', '只做检索与监听，不落盘'],
    ]
    projs.forEach(([dir, pref], i) => {
      out += icon(RX + 20, py + 6, 16, I.folder, { stroke: dir === '无工作目录' ? t.text3 : t.primary, sw: 1.5 })
      out += tx(RX + 44, py + 18, dir, { size: 12.5, weight: 500, fill: t.text, family: MONO })
      out += tx(RX + 44, py + 36, pref, { size: 11.5, fill: t.text3 })
      if (i < projs.length - 1) out += line(RX + 16, py + 50, RX + RW - 16, py + 50, t.border, 1)
      py += 52
    })

    return { name: 'O-记忆中心', svg: frame('O-记忆中心', out, t) }
  })

  // ═════════════════ P 用户画像 ═════════════════
  add('P-用户画像', (t) => {
    const sh = shell(t, {
      active: 'profile',
      title: '用户画像',
      sub: '路由与所有 Worker 共享的长期偏好 · 改完立即生效',
      actions: [
        { label: '重新提取', w: 92 },
        { label: '保存', w: 72, variant: 'primary' },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const LW = 736
    const RX = PX + LW + 24
    const RW = PW - LW - 24

    const p1 = panel(PX, y, LW, H - y - 24, t, { title: '画像字段', right: '手动编辑优先于自动提取' })
    out += p1.svg
    let ly = p1.top
    const half = (LW - 32 - 16) / 2
    const f1 = field(PX + 16, ly, half, t, { label: '称呼', value: '老王' })
    out += f1.svg
    const f2 = field(PX + 16 + half + 16, ly, half, t, { label: '角色', value: '后端负责人' })
    out += f2.svg
    ly += f1.h + S[3]
    const f3 = field(PX + 16, ly, half, t, { label: '主要技术栈', value: 'Go · Vue 3 · PostgreSQL' })
    out += f3.svg
    const f4 = field(PX + 16 + half + 16, ly, half, t, { label: '常用目录', value: 'D:\\proj\\api', mono: true })
    out += f4.svg
    ly += f3.h + S[3]
    const f5 = field(PX + 16, ly, half, t, { label: '时区 / 工作时段', value: 'UTC+8 · 09:30–21:00' })
    out += f5.svg
    const f6 = field(PX + 16 + half + 16, ly, half, t, { label: '回复语言', value: '简体中文' })
    out += f6.svg
    ly += f5.h + S[3]
    const f7 = field(PX + 16, ly, LW - 32, t, {
      label: '沟通偏好',
      value: '先给结论再给依据；不要复述过程；需要决策时一次列出选项',
      multiline: true,
      h: 64,
    })
    out += f7.svg
    ly += f7.h + S[3]
    const f8 = field(PX + 16, ly, LW - 32, t, {
      label: '验收要求',
      value: '涉及前端页面交付、需要真机点击验证的任务必须人工验收',
      multiline: true,
      h: 64,
    })
    out += f8.svg
    ly += f8.h + S[3]
    const f9 = field(PX + 16, ly, LW - 32, t, {
      label: '禁止事项',
      value: '不主动改公共中间件；不删库删表；不推送远程分支',
      multiline: true,
      h: 64,
    })
    out += f9.svg
    ly += f9.h + S[3]
    const f10 = field(PX + 16, ly, LW - 32, t, {
      label: '关注点',
      value: '性能与回滚路径优先；代码风格交给评审员',
      multiline: true,
      h: 56,
    })
    out += f10.svg
    ly += f10.h + S[4]

    out += notice(PX + 16, ly, LW - 32, t, {
      glyph: I.brain,
      text: '这段画像会拼进路由与每个 Worker 的系统提示词',
      h: 52,
    }).svg

    // 右栏：画像预览
    const p2 = panel(RX, y, RW, H - y - 24, t, { title: '注入预览', right: '路由实际看到的版本' })
    out += p2.svg
    let ry = p2.top
    out += rect(RX + 16, ry, RW - 32, 330, R.md, t.sunken)
    const lines = [
      '用户：老王（后端负责人）',
      '技术栈：Go · Vue 3 · PostgreSQL',
      '常用目录：D:\\proj\\api',
      '时段：UTC+8 · 09:30–21:00',
      '',
      '沟通偏好：',
      '· 先给结论再给依据',
      '· 不要复述过程',
      '· 需要决策时一次列出选项',
      '',
      '验收要求：',
      '· 前端页面交付需人工验收',
      '',
      '禁止事项：',
      '· 不改公共中间件',
      '· 不删库删表',
      '· 不推送远程分支',
    ]
    lines.forEach((l, i) => {
      const isHead = l.endsWith('：')
      out += tx(RX + 30, ry + 26 + i * 20, l, {
        size: 12,
        fill: isHead ? t.text : l.startsWith('·') ? t.text2 : t.text,
        weight: isHead ? 600 : 400,
        family: l.startsWith('D:') ? MONO : FONT,
      })
    })
    ry += 330 + S[3]
    out += tx(RX + 16, ry + 11, 'Token 占用', { size: 11.5, fill: t.text3 })
    out += txMid(RX + RW - 16, ry + 7, '约 320 tokens', { size: 11.5, fill: t.text2, anchor: 'end' })
    ry += 24
    out += hBar(RX + 16, ry, RW - 32, 32, t)
    ry += 8 + S[4]

    out += kv(RX + 16, ry, RW - 32, '最近更新', '今天 19:47', t).svg
    ry += 36
    out += kv(RX + 16, ry, RW - 32, '更新来源', '自动提取 + 手动编辑', t).svg
    ry += 36
    out += kv(RX + 16, ry, RW - 32, '被引用', '路由 · 8 个 Worker', t).svg
    ry += 36
    out += kv(RX + 16, ry, RW - 32, '冲突处理', '手动编辑优先', t).svg

    return { name: 'P-用户画像', svg: frame('P-用户画像', out, t) }
  })

  // ═════════════════ Q 人格配置 ═════════════════
  add('Q-人格配置', (t) => {
    const sh = shell(t, {
      active: 'persona',
      title: '人格配置',
      sub: '当前人格决定路由的语气与边界 · 定义文件 config/soul.md',
      actions: [
        { label: '新建人格', w: 96 },
        { label: '保存', w: 72, variant: 'primary' },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const LW = 360
    const RX = PX + LW + 24
    const RW = PW - LW - 24

    const p1 = panel(PX, y, LW, H - y - 24, t, { title: '人格', right: '4 个' })
    out += p1.svg
    let ly = p1.top
    const personas = [
      ['默认人格', '简洁、直接、先给结论', true, 'running'],
      ['严谨评审', '挑剔、逐条列风险与依据', false, 'ready'],
      ['教学相长', '多解释一步，适合带新人', false, 'ready'],
      ['极简执行', '只回结果，不寒暄', false, 'ready'],
    ]
    personas.forEach(([name, desc, cur, kind]) => {
      if (cur) out += rect(PX + 8, ly, LW - 16, 60, R.md, t.sunken)
      out += statusDot(PX + 24, ly + 22, kind, t, 4)
      out += tx(PX + 40, ly + 26, name, { size: 13.5, weight: cur ? 600 : 500, fill: t.text })
      out += tx(PX + 40, ly + 44, desc, { size: 11.5, fill: t.text3 })
      if (cur) {
        const c = chip(PX + LW - 20 - 44, ly + 22, '当前', t, { color: t.primary, bg: t.primarySoft })
        out += c.svg
      }
      ly += 64
    })
    ly += S[3]
    out += notice(PX + 16, ly, LW - 32, t, {
      glyph: I.mask,
      text: '切换人格立即影响路由语气',
      h: 48,
    }).svg
    ly += 48 + S[4]

    const st = secTitle(PX + 16, ly, LW - 32, t, '人格继承', '默认人格为基座')
    out += st.svg
    ly += st.h
    const inherit = [
      ['语气', '继承默认人格'],
      ['边界', '继承 + 额外收紧'],
      ['工具权限', '继承全部'],
      ['思考强度', '覆盖为「高」'],
    ]
    inherit.forEach(([k, v]) => {
      out += kv(PX + 16, ly, LW - 32, k, v, t).svg
      ly += 36
    })

    // 右栏：定义文件 + LLM
    const p2 = panel(RX, y, RW, 396, t, { title: 'config/soul.md', right: '默认人格 · 已保存' })
    out += p2.svg
    let ry = p2.top
    out += rect(RX + 16, ry, RW - 32, 300, R.md, t.sunken)
    const soul = [
      '# 默认人格',
      '',
      '你是一个直接、可靠的工程搭档。',
      '',
      '## 说话方式',
      '- 先给结论，再给依据',
      '- 不复述推理过程',
      '- 需要决策时一次列出选项',
      '',
      '## 边界',
      '- 破坏性操作先问',
      '- 不确定就说不确定',
      '- 不把 Worker 的话直接倒给用户',
    ]
    soul.forEach((l, i) => {
      const isHead = l.startsWith('#')
      out += tx(RX + 30, ry + 26 + i * 20, l, {
        size: 12.5,
        fill: isHead ? t.primary : l.startsWith('-') ? t.text2 : t.text,
        weight: isHead ? 600 : 400,
        family: MONO,
      })
    })
    ry += 300 + S[3]
    out += tx(RX + 16, ry + 11, '文件路径', { size: 11.5, fill: t.text3 })
    out += txMid(RX + RW - 16, ry + 7, 'config/soul.md', { size: 12, fill: t.text2, anchor: 'end', family: MONO })

    const p3 = panel(RX, y + 412, RW, H - (y + 412) - 24, t, { title: 'LLM', right: '人格可单独指定模型' })
    out += p3.svg
    let my = p3.top
    out += kv(RX + 16, my, RW - 32, '模型', 'claude-sonnet-4-5', t, { mono: true }).svg
    my += 34
    out += kv(RX + 16, my, RW - 32, '思考强度', '中', t).svg
    my += 34
    out += kv(RX + 16, my, RW - 32, '温度', '0.3', t, { mono: true }).svg
    my += 34
    out += kv(RX + 16, my, RW - 32, '上下文窗口', '200k tokens', t).svg
    my += 34
    out += kv(RX + 16, my, RW - 32, '每日 Token 预算', '5M', t).svg
    my += 34 + S[3]
    out += notice(RX + 16, my, RW - 32, t, {
      glyph: J.cpu,
      text: '预算用尽后路由会降级到轻量模型',
      tone: 'warning',
      h: 46,
    }).svg

    return { name: 'Q-人格配置', svg: frame('Q-人格配置', out, t) }
  })

  // ═════════════════ R 会话历史 ═════════════════
  add('R-会话历史', (t) => {
    const sh = shell(t, {
      active: 'sessions',
      title: '会话历史',
      sub: '每次路由会话的完整记录 · 可回看、检索与续聊',
      actions: [
        { label: '导出', w: 72 },
        { label: '清理旧会话', w: 108 },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const tb = toolbar(t, y, {
      placeholder: '搜索目标 / ID…',
      searchW: 320,
      tabs: ['全部', '今天', '本周', '有产出'],
      active: 0,
      right: '共 128 个会话',
    })
    out += tb.svg
    y += tb.h + S[4]

    const cols = [
      { label: '目标', w: 380 },
      { label: '工作目录', w: 220, mono: true },
      { label: '任务', w: 110, align: 'end' },
      { label: 'Token', w: 130, align: 'end' },
      { label: '状态', w: 150 },
      { label: '时间', w: 162, align: 'end' },
    ]
    const rows = [
      ['登录接口加限流', 'D:\\proj\\api', '3', '48.2k', 'running', '今天 21:09'],
      ['登录页错误提示改版', 'D:\\proj\\web', '2', '31.6k', 'running', '今天 20:58'],
      ['微信群监听', '无工作目录', '1', '12.4k', 'resident', '今天 20:52'],
      ['PR #128 审查', 'D:\\proj\\api', '1', '22.8k', 'ask', '今天 20:31'],
      ['回归用例补全', 'D:\\proj\\api', '2', '37.1k', 'running', '今天 20:05'],
      ['变更说明撰写', 'D:\\proj\\web', '1', '18.3k', 'done', '今天 19:47'],
      ['竞品方案对比', '无工作目录', '4', '86.1k', 'accept', '今天 17:20'],
      ['接口文档补全', 'D:\\proj\\api', '1', '19.8k', 'accept', '昨天 14:33'],
      ['支付回调幂等处理', 'D:\\proj\\api', '2', '54.7k', 'done', '前天 16:02'],
      ['构建失败排查', 'D:\\proj\\api', '2', '41.5k', 'failed', '3 天前'],
      ['用户表加索引', 'D:\\proj\\api', '1', '27.9k', 'done', '5 天前'],
      ['前端视觉回归基线更新', 'D:\\proj\\web', '1', '24.6k', 'done', '6 天前'],
      ['依赖漏洞扫描', 'D:\\proj\\api', '1', '15.2k', 'cancelled', '1 周前'],
      ['旧日志归档', '无工作目录', '1', '9.7k', 'stopped', '1 周前'],
    ].map(([goal, dir, tasks, tokens, kind, when]) => [
      goal,
      (x, cy) => txMid(x, cy, dir, { size: 12, fill: dir === '无工作目录' ? t.text3 : t.text2, family: MONO }),
      tasks,
      tokens,
      stCell(kind, t),
      when,
    ])
    const t2 = table(PX, y, PW, cols, rows, t, { rowH: 42, headH: 30 })
    out += t2.svg
    y += t2.h + S[4]

    // 分页
    out += tx(PX, y + 18, '显示 1–14 / 128', { size: 12, fill: t.text3 })
    const pg = ['‹', '1', '2', '3', '…', '10', '›']
    let px = PX + PW - 7 * 34
    pg.forEach((p) => {
      const on = p === '1'
      out += rect(px, y, 30, 30, R.sm, on ? t.primary : t.sunken, null, 1, { raw: !on })
      out += txMid(px + 15, y + 15, p, {
        size: 12.5,
        weight: on ? 600 : 400,
        fill: on ? t.onPrimary : t.text2,
        anchor: 'middle',
      })
      px += 34
    })

    return { name: 'R-会话历史', svg: frame('R-会话历史', out, t) }
  })

  // ═════════════════ S 定时任务 ═════════════════
  add('S-定时任务', (t) => {
    const sh = shell(t, {
      active: 'cron',
      title: '定时任务',
      sub: '按 cron 或间隔触发 · 可编排成 DAG 一次派多个节点',
      actions: [
        { label: '刷新', w: 72 },
        { label: '新建定时任务', w: 124, variant: 'primary' },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const tb = toolbar(t, y, { placeholder: '搜索定时任务', searchW: 300, tabs: ['全部', '已启用', '运行中', '失败'], active: 0, right: '共 9 个 · 6 个已启用' })
    out += tb.svg
    y += tb.h + S[4]

    const LW = 736
    const RX = PX + LW + 24
    const RW = PW - LW - 24

    const p1 = panel(PX, y, LW, H - y - 24, t, { title: '任务', right: '按下次执行时间排序' })
    out += p1.svg
    let ly = p1.top
    const crons = [
      ['每日 AI 新闻日报', '0 9 * * *', '每天 09:00', '明天 09:00', 'running', true, '4 个节点'],
      ['接口健康巡检', '30m', '每 30 分钟', '21:30', 'running', true, '1 个节点'],
      ['构建失败告警', '15m', '每 15 分钟', '21:30', 'failed', false, '1 个节点'],
      ['周报汇总', '0 18 * * 5', '每周五 18:00', '周五 18:00', 'ready', true, '2 个节点'],
      ['依赖漏洞扫描', '0 3 * * 1', '每周一 03:00', '周一 03:00', 'ready', true, '1 个节点'],
      ['数据库备份校验', '0 4 * * 0', '每周日 04:00', '周日 04:00', 'ready', true, '2 个节点'],
      ['Token 预算提醒', '0 12 * * *', '每天 12:00', '明天 12:00', 'ready', true, '1 个节点'],
      ['旧日志归档', '0 2 1 * *', '每月 1 号 02:00', '1 月 1 日', 'stopped', false, '1 个节点'],
      ['夜间回归测试', '0 1 * * 2-6', '工作日凌晨 01:00', '明天 01:00', 'ready', true, '3 个节点'],
    ]
    crons.forEach(([name, expr, human, next, kind, on, nodes], i) => {
      out += icon(PX + 20, ly + 16, 18, I.clock, { stroke: kind === 'failed' ? t.danger : t.primary, sw: 1.5 })
      out += tx(PX + 48, ly + 22, name, { size: 13.5, weight: 500, fill: t.text })
      out += tx(PX + 48, ly + 40, human, { size: 11.5, fill: t.text3 })
      const c = chip(PX + 48 + tw(human, 11.5) + 12, ly + 35, expr, t)
      out += c.svg
      out += txMid(PX + LW - 150, ly + 26, nodes, { size: 11.5, fill: t.text3, anchor: 'end' })
      out += txMid(PX + LW - 60, ly + 26, next, { size: 11.5, fill: t.text2, anchor: 'end' })
      out += statusDot(PX + LW - 42, ly + 26, kind, t, 4)
      out += toggle(PX + LW - 26, ly + 16, on, t).svg
      if (i < crons.length - 1) out += line(PX + 16, ly + 52, PX + LW - 16, ly + 52, t.border, 1)
      ly += 54
    })

    // 右栏：新建 + DAG
    const p2 = panel(RX, y, RW, 356, t, { title: '新建定时任务', right: '保存后进入列表' })
    out += p2.svg
    let ry = p2.top
    const f1 = field(RX + 16, ry, RW - 32, t, { label: '名称', value: '例如：每日 AI 新闻日报', placeholder: true })
    out += f1.svg
    ry += f1.h + S[3]
    const half = (RW - 32 - 12) / 2
    const f2 = field(RX + 16, ry, half, t, { label: '选择时间', value: '09:00' })
    out += f2.svg
    const f3 = field(RX + 16 + half + 12, ry, half, t, { label: '哪几天', value: '每天' })
    out += f3.svg
    ry += f2.h + S[3]
    const f4 = field(RX + 16, ry, RW - 32, t, { label: 'cron 表达式 / 间隔', value: '0 9 * * * 或 30m / 24h', placeholder: true, mono: true })
    out += f4.svg
    ry += f4.h + S[3]
    const f5 = field(RX + 16, ry, RW - 32, t, { label: '超时（分钟）', value: '20' })
    out += f5.svg
    ry += f5.h + S[4]
    const bc = btn(RX + 16, ry, '创建', t, { variant: 'primary', w: 88 })
    out += bc.svg
    const bg = btn(RX + 16 + 100, ry, '取消', t, { variant: 'ghost', w: 72 })
    out += bg.svg

    const p3 = panel(RX, y + 372, RW, H - (y + 372) - 24, t, { title: '运行中的 DAG 快照', right: '每日 AI 新闻日报' })
    out += p3.svg
    let dy = p3.top
    const nodes = [
      ['fetch', '抓取订阅源', 'done'],
      ['dedupe', '去重与过滤', 'done'],
      ['summarize', '生成摘要', 'running'],
      ['deliver', '投递到会话', 'ready'],
    ]
    const nw = (RW - 32 - 3 * 12) / 4
    nodes.forEach(([id, label, kind], i) => {
      const nx = RX + 16 + i * (nw + 12)
      out += rect(nx, dy, nw, 62, R.md, t.sunken)
      out += statusDot(nx + 14, dy + 16, kind, t, 4)
      out += tx(nx + 26, dy + 20, id, { size: 12, weight: 600, fill: t.text, family: MONO })
      out += tx(nx + 12, dy + 42, label, { size: 11.5, fill: t.text3 })
      if (i < nodes.length - 1) {
        out += line(nx + nw + 2, dy + 31, nx + nw + 10, dy + 31, t.borderStrong, 1.5)
      }
    })
    dy += 62 + S[3]
    out += tx(RX + 16, dy + 11, '依赖关系', { size: 11.5, fill: t.text3 })
    out += txMid(RX + RW - 16, dy + 7, 'fetch → dedupe → summarize → deliver', {
      size: 11.5,
      fill: t.text2,
      anchor: 'end',
      family: MONO,
    })
    dy += 24 + S[3]
    out += notice(RX + 16, dy, RW - 32, t, {
      glyph: I.play,
      text: '节点失败会阻断下游，可单独重跑',
      tone: 'warning',
      h: 48,
    }).svg
    dy += 48 + S[3]
    out += kv(RX + 16, dy, RW - 32, '本轮耗时', '2 分 14 秒', t).svg
    dy += 36
    out += kv(RX + 16, dy, RW - 32, '上次成功', '今天 09:00', t).svg

    return { name: 'S-定时任务', svg: frame('S-定时任务', out, t) }
  })

  // ═════════════════ T 工作流编排 ═════════════════
  add('T-工作流编排', (t) => {
    const sh = shell(t, {
      active: 'workflow',
      title: '工作流编排',
      sub: '配方单元的演化与评审 · 橙框=待审 / 黄标=漂移离群',
      actions: [
        { label: '刷新', w: 72 },
        { label: '演化一次', w: 96, variant: 'primary' },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const tb = toolbar(t, y, { placeholder: '搜索单元', searchW: 300, tabs: ['全部', '待审', '已通过', '已驳回'], active: 0, right: '共 12 个单元 · 3 个待审' })
    out += tb.svg
    y += tb.h + S[3]

    const lg1 = chip(PX, y + 10, '橙框 = 待审 / 评委未过', t, { color: t.warning })
    out += lg1.svg
    const lg2 = chip(PX + lg1.w + 10, y + 10, '黄标 = 漂移离群', t, { color: t.warning })
    out += lg2.svg
    y += 34

    const LW = 736
    const RX = PX + LW + 24
    const RW = PW - LW - 24

    const p1 = panel(PX, y, LW, H - y - 24, t, { title: '配方单元', right: '点选查看评委意见' })
    out += p1.svg
    let ly = p1.top
    const units = [
      ['限流改动标准流程', 'backend · ratelimit', 'accept', '待审', true, '漂移 0.18', '通过率 72%'],
      ['前端改版交付流程', 'frontend · redesign', 'accept', '待审', true, '漂移 0.06', '通过率 81%'],
      ['迁移脚本评审流程', 'backend · migration', 'accept', '待审', false, '漂移 0.16', '通过率 78%'],
      ['回归测试补全流程', 'qa · regression', 'running', '评审中', false, '漂移 0.04', '通过率 90%'],
      ['文档变更说明流程', 'docs · changelog', 'done', '已通过', false, '漂移 0.03', '通过率 88%'],
      ['接口联调流程', 'backend · integration', 'done', '已通过', false, '漂移 0.05', '通过率 85%'],
      ['依赖升级流程', 'ops · upgrade', 'done', '已通过', false, '漂移 0.02', '通过率 92%'],
      ['旧版部署流程', 'ops · deploy-v1', 'cancelled', '已驳回', false, '漂移 0.31', '通过率 41%'],
    ]
    units.forEach(([name, key, kind, stText, pending, drift, rate], i) => {
      if (pending) out += `<rect x="${PX + 8.5}" y="${ly + 0.5}" width="${LW - 17}" height="63" rx="${R.md}" fill="none" stroke="${t.warning}" stroke-width="1.5"/>`
      out += statusDot(PX + 26, ly + 22, kind, t, 4)
      out += tx(PX + 42, ly + 26, name, { size: 13.5, weight: 500, fill: t.text })
      out += tx(PX + 42, ly + 44, key, { size: 11.5, fill: t.text3, family: MONO })
      const c = chip(PX + LW - 250, ly + 22, drift, t, { color: t.warning })
      out += c.svg
      out += txMid(PX + LW - 130, ly + 22, rate, { size: 11.5, fill: t.text2, anchor: 'end' })
      out += txMid(PX + LW - 24, ly + 22, stText, { size: 11.5, weight: 500, fill: t[STATUS[kind].color], anchor: 'end' })
      if (i < units.length - 1 && !pending) out += line(PX + 16, ly + 64, PX + LW - 16, ly + 64, t.border, 1)
      ly += 66
    })

    // 右栏：评委意见 + 驳回
    const p2 = panel(RX, y, RW, 320, t, { title: '评委意见', right: '限流改动标准流程' })
    out += p2.svg
    let ry = p2.top
    out += rect(RX + 16, ry, RW - 32, 118, R.md, t.sunken)
    const opinions = [
      '· 缺少「回滚验证」步骤，驳回风险高',
      '· 未覆盖多实例部署下的计数一致性',
      '· 建议补一条「灰度观察 10 分钟」',
    ]
    opinions.forEach((o, i) => {
      out += tx(RX + 30, ry + 28 + i * 26, o, { size: 12.5, fill: t.text2 })
    })
    ry += 118 + S[3]
    out += kv(RX + 16, ry, RW - 32, '评委', '3 位 · 2 未通过', t).svg
    ry += 34
    out += kv(RX + 16, ry, RW - 32, '漂移分数', '0.18（阈值 0.15）', t, { mono: true }).svg
    ry += 34
    out += kv(RX + 16, ry, RW - 32, '历史通过率', '72%', t).svg
    ry += 34
    out += kv(RX + 16, ry, RW - 32, '演化代数', '第 4 代', t).svg

    const p3 = panel(RX, y + 336, RW, H - (y + 336) - 24, t, { title: '驳回', right: '理由会进演化输入' })
    out += p3.svg
    let my = p3.top
    const f1 = field(RX + 16, my, RW - 32, t, {
      label: '驳回理由',
      value: '补上回滚验证与灰度观察步骤后再提交',
      multiline: true,
      h: 92,
    })
    out += f1.svg
    my += f1.h + S[4]
    const bd = btn(RX + 16, my, '驳回该单元', t, { variant: 'danger', w: 108 })
    out += bd.svg
    const bp = btn(RX + 16 + 120, my, '强制通过', t, { variant: 'ghost', w: 92 })
    out += bp.svg
    my += 32 + S[4]
    out += notice(RX + 16, my, RW - 32, t, {
      glyph: J.refresh,
      text: '驳回理由会作为下一轮演化的输入',
      h: 46,
    }).svg

    return { name: 'T-工作流编排', svg: frame('T-工作流编排', out, t) }
  })

  // ═════════════════ U 流程编排 ═════════════════
  add('U-流程编排', (t) => {
    const sh = shell(t, {
      active: 'flow',
      title: '流程编排',
      sub: '把多个节点串成可复用流程 · 每个节点是一次会话任务',
      actions: [
        { label: '试运行', w: 88 },
        { label: '保存流程', w: 100, variant: 'primary' },
      ],
    })
    let out = sh.svg
    let y = sh.y

    const LW = 300
    const RX = PX + LW + 24
    const RW = PW - LW - 24

    // 左：流程列表
    const p1 = panel(PX, y, LW, H - y - 24, t, { title: '流程', right: '3 个' })
    out += p1.svg
    let ly = p1.top
    const flows = [
      ['新闻日报', '4 个节点', true],
      ['竞品调研', '3 个节点', false],
      ['发布检查', '5 个节点', false],
    ]
    flows.forEach(([name, nodes, cur]) => {
      if (cur) out += rect(PX + 8, ly, LW - 16, 56, R.md, t.sunken)
      out += icon(PX + 20, ly + 18, 18, I.flow2, { stroke: cur ? t.primary : t.text3, sw: 1.5 })
      out += tx(PX + 48, ly + 26, name, { size: 13.5, weight: cur ? 600 : 500, fill: t.text })
      out += tx(PX + 48, ly + 44, nodes, { size: 11.5, fill: t.text3 })
      ly += 62
    })
    ly += S[3]
    const f0 = field(PX + 16, ly, LW - 32, t, { label: '流程 ID', value: 'news-daily', mono: true })
    out += f0.svg
    ly += f0.h + S[3]
    const f01 = field(PX + 16, ly, LW - 32, t, { label: '名称', value: '新闻日报' })
    out += f01.svg
    ly += f01.h + S[3]
    const f02 = field(PX + 16, ly, LW - 32, t, { label: '描述（可选）', value: '每天早上汇总 AI 圈要闻', placeholder: true })
    out += f02.svg
    ly += f02.h + S[3]
    const f03 = field(PX + 16, ly, LW - 32, t, { label: '触发方式', value: '定时 · 每天 09:00' })
    out += f03.svg
    ly += f03.h + S[4]
    out += notice(PX + 16, ly, LW - 32, t, {
      glyph: I.flow,
      text: '节点按依赖顺序执行',
      h: 46,
    }).svg
    ly += 46 + S[3]
    out += kv(PX + 16, ly, LW - 32, '上次运行', '今天 09:00 · 成功', t).svg
    ly += 36
    out += kv(PX + 16, ly, LW - 32, '平均耗时', '2 分 14 秒', t).svg

    // 右：画布
    const p2 = panel(RX, y, RW, 372, t, { title: '节点画布', right: 'news-daily · 4 个节点' })
    out += p2.svg
    const cy0 = p2.top
    const nodes = [
      ['fetch', '抓取订阅源', 'done'],
      ['dedupe', '去重与过滤', 'done'],
      ['summarize', '生成摘要', 'running'],
      ['deliver', '投递到会话', 'ready'],
    ]
    const nw = 216
    const nh = 88
    const gapX = (RW - 32 - nw * 4) / 3
    nodes.forEach(([id, label, kind], i) => {
      const nx = RX + 16 + i * (nw + gapX)
      const ny = cy0 + 20
      const active = kind === 'running'
      out += rect(nx, ny, nw, nh, R.md, active ? t.card : t.sunken, active ? t.primary : t.border, 1)
      out += `<rect x="${nx + 14}" y="${ny}" width="40" height="2" rx="1" fill="url(#gBtn)"/>`
      out += statusDot(nx + 22, ny + 26, kind, t, 4)
      out += tx(nx + 36, ny + 30, id, { size: 13, weight: 600, fill: t.text, family: MONO })
      out += tx(nx + 16, ny + 54, label, { size: 12.5, fill: t.text2 })
      out += tx(nx + 16, ny + 74, `{{${id}.out}}`, { size: 11, fill: t.text3, family: MONO })
      if (i < nodes.length - 1) {
        const ax = nx + nw + 4
        out += line(ax, ny + nh / 2, ax + gapX - 8, ny + nh / 2, t.borderStrong, 1.5)
        out += icon(ax + gapX - 14, ny + nh / 2 - 6, 12, I.chevRight, { stroke: t.borderStrong, sw: 1.5 })
      }
    })
    const hintY = cy0 + 20 + nh + 20
    out += rect(RX + 16, hintY, RW - 32, 56, R.md, t.sunken)
    out += icon(RX + 32, hintY + 20, 16, I.plus, { stroke: t.text3, sw: 1.5 })
    out += txMid(RX + 58, hintY + 28, '拖入或点击添加节点 · 上游输出可用 {{node.key}} 引用', {
      size: 12.5,
      fill: t.text3,
    })
    out += rect(RX + 16, hintY + 68, RW - 32, 56, R.md, t.sunken)
    out += icon(RX + 32, hintY + 88, 16, J.zap, { stroke: t.warning, sw: 1.5 })
    out += txMid(RX + 58, hintY + 96, 'summarize 正在运行 · 已用 48 秒 · 下游 deliver 等待中', {
      size: 12.5,
      fill: t.text2,
    })

    // 右下：节点属性
    const p3 = panel(RX, y + 388, RW, H - (y + 388) - 24, t, { title: '节点属性', right: 'summarize · 生成摘要' })
    out += p3.svg
    let py = p3.top
    const third = (RW - 32 - 16) / 3
    const g1 = field(RX + 16, py, third, t, { label: 'key', value: 'summarize', mono: true })
    out += g1.svg
    const g2 = field(RX + 16 + third + 8, py, third, t, { label: '模型', value: 'claude-sonnet-4-5' })
    out += g2.svg
    const g3 = field(RX + 16 + (third + 8) * 2, py, third, t, { label: '温度', value: '0.3', mono: true })
    out += g3.svg
    py += g1.h + S[3]
    const half2 = (RW - 32 - 16) / 2
    const g4 = field(RX + 16, py, half2, t, {
      label: '系统提示词（可选）',
      value: '你是技术编辑，只保留有信息量的条目',
      multiline: true,
      h: 64,
    })
    out += g4.svg
    const g5 = field(RX + 16 + half2 + 16, py, half2, t, {
      label: '用户提示词（可引用 {{node.key}}）',
      value: '把 {{dedupe.out}} 压成 5 条要点',
      multiline: true,
      h: 64,
      mono: true,
    })
    out += g5.svg
    py += g4.h + S[3]
    const g6 = field(RX + 16, py, half2, t, { label: '工具', value: 'ReadFile · WriteFile', mono: true })
    out += g6.svg
    const g7 = field(RX + 16 + half2 + 16, py, half2, t, { label: '依赖节点（可多选）', value: 'dedupe', mono: true })
    out += g7.svg
    py += g6.h + S[3]
    out += kv(RX + 16, py, RW - 32, '超时', '5 分钟', t).svg
    py += 34
    out += kv(RX + 16, py, RW - 32, '失败策略', '阻断下游 · 可单独重跑', t).svg

    return { name: 'U-流程编排', svg: frame('U-流程编排', out, t) }
  })

  // ═════════════════ V 系统设置 ═════════════════
  add('V-系统设置', (t) => {
    const sh = shell(t, {
      active: 'settings',
      title: '系统设置',
      sub: '程序、运行模式、人格与路径 · 改动多数需重启生效',
      actions: [{ label: '保存', w: 72, variant: 'primary' }],
    })
    let out = sh.svg
    let y = sh.y

    const LW = (PW - 24) / 2
    const RX = PX + LW + 24

    // 左：程序
    const p1 = panel(PX, y, LW, 444, t, { title: '程序', right: 'v0.9.3' })
    out += p1.svg
    let ly = p1.top
    out += kv(PX + 16, ly, LW - 32, '版本', 'v0.9.3（build 20261205）', t, { mono: true }).svg
    ly += 36
    out += kv(PX + 16, ly, LW - 32, '运行模式', '本地单进程', t).svg
    ly += 36
    out += kv(PX + 16, ly, LW - 32, '当前人格', '默认人格', t).svg
    ly += 36
    out += kv(PX + 16, ly, LW - 32, 'LLM', 'claude-sonnet-4-5', t, { mono: true }).svg
    ly += 36
    out += kv(PX + 16, ly, LW - 32, '后端地址', '127.0.0.1:8787', t, { mono: true }).svg
    ly += 36
    out += kv(PX + 16, ly, LW - 32, '日志级别', 'info', t, { mono: true }).svg
    ly += 36
    out += kv(PX + 16, ly, LW - 32, '数据保留', '会话 90 天 · 日志 30 天', t).svg
    ly += 36 + S[3]
    out += notice(PX + 16, ly, LW - 32, t, {
      glyph: J.cpu,
      text: '后端在线 · 延迟 12ms',
      tone: 'success',
      h: 48,
    }).svg

    // 左下：路径
    const p2 = panel(PX, y + 460, LW, H - (y + 460) - 24, t, { title: '路径', right: '只读展示' })
    out += p2.svg
    let py = p2.top
    const paths = [
      ['配置', 'config/'],
      ['插件', 'config/plugins.d/'],
      ['工作区', 'workspace/'],
      ['日志', 'logs/'],
      ['数据', 'data/'],
    ]
    paths.forEach(([kk, v]) => {
      out += kv(PX + 16, py, LW - 32, kk, v, t, { mono: true }).svg
      py += 36
    })

    // 右：外观
    const p3 = panel(RX, y, LW, 340, t, { title: '外观', right: '双主题' })
    out += p3.svg
    let ry = p3.top
    out += tx(RX + 16, ry + 11, '主题', { size: 11.5, fill: t.text3 })
    ry += 18
    const sg = segTabs(RX + 16, ry, ['浅色', '深色', '跟随系统'], 0, t)
    out += sg.svg
    ry += sg.h + S[4]
    out += tx(RX + 16, ry + 11, '对话区背景', { size: 11.5, fill: t.text3 })
    ry += 18
    const sg2 = segTabs(RX + 16, ry, ['对话舱', '纯色', '极简'], 0, t)
    out += sg2.svg
    ry += sg2.h + S[4]
    out += tx(RX + 16, ry + 11, '界面密度', { size: 11.5, fill: t.text3 })
    ry += 18
    const sg3 = segTabs(RX + 16, ry, ['紧凑', '标准', '宽松'], 1, t)
    out += sg3.svg
    ry += sg3.h + S[4]
    out += tx(RX + 16, ry + 11, '动效', { size: 11.5, fill: t.text3 })
    ry += 18
    out += toggle(RX + 16, ry, true, t).svg
    out += txMid(RX + 60, ry + 10, '开启过渡与光晕动效', { size: 12.5, fill: t.text2 })
    ry += 20 + S[3]
    out += tx(RX + 16, ry + 11, '减少动态效果（无障碍）', { size: 11.5, fill: t.text3 })
    ry += 18
    out += toggle(RX + 16, ry, false, t).svg
    out += txMid(RX + 60, ry + 10, '关闭背景光晕与扫描线', { size: 12.5, fill: t.text2 })

    // 右下：通知与安全
    const p4 = panel(RX, y + 356, LW, H - (y + 356) - 24, t, { title: '通知与安全', right: '常驻任务相关' })
    out += p4.svg
    let ny = p4.top
    const switches = [
      ['常驻任务事件上报', true, '默认不打扰，路由判断需要时才转达'],
      ['任务完成提醒', true, '路由给一句话结论 + 跳转卡'],
      ['Worker 提问提醒', true, '等待你答复时立即通知'],
      ['失败告警', true, '任务失败或预算耗尽时通知'],
      ['允许 Worker 执行脚本', true, '关闭后带脚本的技能不可用'],
      ['允许写入工作目录', true, '关闭后 Worker 只能读'],
      ['允许联网检索', true, '关闭后只能用本地知识库'],
    ]
    switches.forEach(([label, on, hint], i) => {
      out += tx(RX + 16, ny + 16, label, { size: 13, weight: 500, fill: t.text })
      out += tx(RX + 16, ny + 34, hint, { size: 11.5, fill: t.text3 })
      out += toggle(RX + LW - 16 - 34, ny + 12, on, t).svg
      if (i < switches.length - 1) out += line(RX + 16, ny + 46, RX + LW - 16, ny + 46, t.border, 1)
      ny += 48
    })

    return { name: 'V-系统设置', svg: frame('V-系统设置', out, t) }
  })

  return pages
}
