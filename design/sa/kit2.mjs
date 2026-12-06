// 第二批页面（G–V）的共享工具层：页头、工具栏、表格、指标卡、图表、空态等。
// 依赖 gen.mjs 传入的基础绘制函数（k），不重复实现 rect / tx / icon。

export const PX = 232 + 28 // 内容区左边距（侧栏 232 + 28）
export const PW = 1440 - PX - 28 // 内容区宽度 1152

/** 补充图标（24 网格线性） */
export const J = {
  flask:
    '<path d="M9.5 3.5h5M10.5 3.5v5.5L5.8 17.6A2 2 0 0 0 7.5 20.5h9a2 2 0 0 0 1.7-2.9L13.5 9V3.5"/><path d="M7.4 14.5h9.2"/>',
  shield:
    '<path d="M12 3.5 19 6.2v5.6c0 4.2-2.9 7.6-7 8.7-4.1-1.1-7-4.5-7-8.7V6.2z"/><path d="M9 12.2l2.2 2.2L15.2 10"/>',
  link: '<path d="M10 13.5a4 4 0 0 0 5.7 0l2.6-2.6a4 4 0 0 0-5.7-5.7l-1.3 1.3"/><path d="M14 10.5a4 4 0 0 0-5.7 0l-2.6 2.6a4 4 0 0 0 5.7 5.7l1.3-1.3"/>',
  key: '<circle cx="8" cy="14" r="4"/><path d="M11 11.5 20 3.5M16.5 7l2.5 2.5M14 9.5l2 2"/>',
  terminal: '<rect x="3.5" y="4.5" width="17" height="15" rx="2"/><path d="M7.5 9.5 10.5 12l-3 2.5M12.5 15h4"/>',
  chart:
    '<path d="M4 19.5h16"/><rect x="6" y="12" width="3" height="5" rx="1"/><rect x="10.5" y="8" width="3" height="9" rx="1"/><rect x="15" y="10" width="3" height="7" rx="1"/>',
  layers:
    '<path d="M12 3.5 20.5 8 12 12.5 3.5 8z"/><path d="M3.5 12.5 12 17l8.5-4.5M3.5 17 12 21.5 20.5 17"/>',
  box: '<path d="M12 3.5 20 7.5v9L12 20.5 4 16.5v-9z"/><path d="M4 7.5 12 11.5l8-4M12 11.5v9"/>',
  trash:
    '<path d="M4.5 7h15M9.5 7V5.2A1.2 1.2 0 0 1 10.7 4h2.6a1.2 1.2 0 0 1 1.2 1.2V7M6.5 7l.8 11.6a1.5 1.5 0 0 0 1.5 1.4h6.4a1.5 1.5 0 0 0 1.5-1.4L17.5 7"/>',
  refresh: '<path d="M19.5 12a7.5 7.5 0 1 1-2.3-5.4"/><path d="M19.6 4.4v4.4h-4.4"/>',
  edit: '<path d="M4.5 19.5h4l10-10a2.1 2.1 0 0 0-3-3l-10 10z"/><path d="M14.5 6.5l3 3"/>',
  download: '<path d="M12 4v11M7.5 11 12 15.5 16.5 11M5 19.5h14"/>',
  upload: '<path d="M12 15.5V4.5M7.5 9 12 4.5 16.5 9M5 19.5h14"/>',
  filter: '<path d="M4 6h16l-6.2 7v5.5l-3.6-2V13z"/>',
  star: '<path d="M12 4 14.4 9l5.1.7-3.7 3.6.9 5.1L12 15.8 7.3 18.4l.9-5.1L4.5 9.7 9.6 9z"/>',
  zap: '<path d="M13.5 3.5 5.5 13.5h5l-1 7 8-10h-5z"/>',
  target: '<circle cx="12" cy="12" r="8"/><circle cx="12" cy="12" r="4"/><circle cx="12" cy="12" r="1"/>',
  git: '<circle cx="7" cy="6" r="2.2"/><circle cx="7" cy="18" r="2.2"/><circle cx="17" cy="10" r="2.2"/><path d="M7 8.2v7.6M17 12.2c0 3-4 2.6-7.8 4"/>',
  pin: '<path d="M12 20.5v-6M8 4.5h8l-1 5 2.5 2.5h-11L9 9.5z"/>',
  db: '<ellipse cx="12" cy="6.5" rx="7" ry="2.8"/><path d="M5 6.5v11c0 1.5 3.1 2.8 7 2.8s7-1.3 7-2.8v-11"/><path d="M5 12c0 1.5 3.1 2.8 7 2.8s7-1.3 7-2.8"/>',
  cpu: '<rect x="7" y="7" width="10" height="10" rx="1.6"/><path d="M10 4v3M14 4v3M10 17v3M14 17v3M4 10h3M4 14h3M17 10h3M17 14h3"/>',
  sliders: '<path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/>',
}

export function makeKit(k) {
  const {
    W,
    H,
    R,
    S,
    FONT,
    MONO,
    I,
    STATUS,
    rect,
    line,
    circle,
    tx,
    txMid,
    tw,
    icon,
    avatar,
    statusDot,
    statusBadge,
    sidebar,
    hudFrame,
    frame,
    btn,
    urlBar,
    taskLine,
    workerRow,
  } = k

  // ───────── 页头：标题 + 副标题 + 右侧动作 + 分隔线 ─────────
  /** actions: [{label, w, variant}]，从右往左排 */
  function pageHead(t, { title, sub = null, actions = [], url = null }) {
    let out = ''
    let y = 20
    if (url) {
      out += urlBar(PX, y, PW, url, t)
      y += 30 + 16
    }
    out += tx(PX, y + 20, title, { size: 22, weight: 600, fill: t.text })
    if (sub) out += tx(PX, y + 43, sub, { size: 12.5, fill: t.text3 })
    let ax = PX + PW
    for (const a of [...actions].reverse()) {
      const b = btn(ax - a.w, y + 6, a.label, t, { variant: a.variant || 'ghost', w: a.w })
      out += b.svg
      ax -= a.w + 10
    }
    y += sub ? 60 : 42
    out += line(PX, y, PX + PW, y, t.border, 1)
    return { svg: out, y: y + 20 }
  }

  /** 页面外壳：侧栏 + HUD 框 + 页头 */
  function shell(t, { active, title, sub = null, actions = [], url = null, showGroup = true }) {
    let out = sidebar(t, { active, showGroup })
    out += hudFrame(PX - 20, 8, PW + 40, H - 16, t)
    const h = pageHead(t, { title, sub, actions, url })
    return { svg: out + h.svg, y: h.y }
  }

  // ───────── 搜索框 ─────────
  function searchBox(x, y, w, t, { placeholder = '搜索…', h = 34, right = null } = {}) {
    let out = rect(x, y, w, h, R.md, t.sunken)
    out += icon(x + 10, y + (h - 16) / 2, 16, I.search, { stroke: t.text3, sw: 1.5 })
    out += txMid(x + 34, y + h / 2, placeholder, { size: 13, fill: t.text3 })
    if (right) out += txMid(x + w - 12, y + h / 2, right, { size: 11.5, fill: t.text3, anchor: 'end' })
    return { svg: out, h, w }
  }

  // ───────── 分段切换 ─────────
  function segTabs(x, y, items, active, t, { h = 34 } = {}) {
    const padX = 14
    const ws = items.map((s) => Math.round(tw(s, 13) + padX * 2))
    const total = ws.reduce((a, b) => a + b, 0)
    let out = rect(x, y, total + 4, h, R.md, t.sunken)
    let cx = x + 2
    items.forEach((s, i) => {
      const on = i === active
      if (on)
        out += `<rect x="${cx}" y="${y + 2}" width="${ws[i]}" height="${h - 4}" rx="${R.sm}" fill="${t.card}" stroke="${t.border}" stroke-width="1"/>`
      out += txMid(cx + ws[i] / 2, y + h / 2, s, {
        size: 13,
        weight: on ? 600 : 400,
        fill: on ? t.text : t.text3,
        anchor: 'middle',
      })
      cx += ws[i]
    })
    return { svg: out, w: total + 4, h }
  }

  /** 工具栏：搜索 + 分段 + 右侧附加 */
  function toolbar(t, y, { placeholder = '搜索…', searchW = 320, tabs = null, active = 0, right = null }) {
    let out = ''
    let cx = PX
    if (placeholder) {
      const sb = searchBox(cx, y, searchW, t, { placeholder })
      out += sb.svg
      cx += searchW + 12
    }
    if (tabs) {
      const sg = segTabs(cx, y, tabs, active, t)
      out += sg.svg
      cx += sg.w + 12
    }
    if (right) out += txMid(PX + PW, y + 17, right, { size: 12, fill: t.text3, anchor: 'end' })
    return { svg: out, h: 34 }
  }

  // ───────── 小标签 ─────────
  function chip(x, cy, label, t, { color = null, bg = null, size = 11.5, h = 20, padX = 8 } = {}) {
    const w = Math.round(tw(label, size) + padX * 2)
    let out = bg
      ? `<rect x="${x}" y="${cy - h / 2}" width="${w}" height="${h}" rx="${R.sm}" fill="${bg}"/>`
      : rect(x, cy - h / 2, w, h, R.sm, t.sunken, null, 1, { raw: true })
    out += txMid(x + w / 2, cy, label, { size, weight: 500, fill: color || t.text2, anchor: 'middle' })
    return { svg: out, w }
  }

  // ───────── 面板（带标题） ─────────
  function panel(x, y, w, h, t, { title = null, right = null, pad = 16 } = {}) {
    let out = rect(x, y, w, h, R.md, t.card, t.border, 1)
    if (title) {
      out += tx(x + pad, y + pad + 11, title, { size: 13, weight: 600, fill: t.text })
      if (right) out += tx(x + w - pad, y + pad + 11, right, { size: 11.5, fill: t.text3, anchor: 'end' })
      out += line(x + pad, y + pad + 22, x + w - pad, y + pad + 22, t.border, 1)
      return { svg: out, top: y + pad + 34 }
    }
    return { svg: out, top: y + pad }
  }

  // ───────── 指标卡 ─────────
  function metricTile(x, y, w, t, { num, label, delta = null, deltaColor = null, h = 76 }) {
    let out = rect(x, y, w, h, R.md, t.card, t.border, 1)
    out += `<rect x="${x + 14}" y="${y}" width="44" height="2" rx="1" fill="url(#gBtn)"/>`
    out += tx(x + 14, y + 38, num, { size: 22, weight: 600, fill: 'url(#gHero)' })
    out += tx(x + 14, y + 58, label, { size: 11.5, fill: t.text3 })
    if (delta) out += txMid(x + w - 14, y + 30, delta, { size: 11.5, weight: 500, fill: deltaColor || t.text3, anchor: 'end' })
    return { svg: out, h, w }
  }

  /** 一排指标卡 */
  function metricRow(x, y, w, t, items, { h = 76, gap = 16 } = {}) {
    const cw = (w - gap * (items.length - 1)) / items.length
    let out = ''
    items.forEach((it, i) => {
      out += metricTile(x + i * (cw + gap), y, cw, t, { ...it, h }).svg
    })
    return { svg: out, h }
  }

  // ───────── 表格 ─────────
  /** cols: [{label, w, align?, mono?}]；cells 可为字符串或 (x, cy) => svg */
  function table(x, y, w, cols, rows, t, { rowH = 44, headH = 30 } = {}) {
    let out = rect(x, y, w, headH, R.sm, t.sunken)
    let cx = x
    for (const c of cols) {
      const ax = c.align === 'end' ? cx + c.w - 12 : cx + 12
      out += txMid(ax, y + headH / 2, c.label, {
        size: 11.5,
        weight: 600,
        fill: t.text3,
        anchor: c.align === 'end' ? 'end' : 'start',
      })
      cx += c.w
    }
    let ry = y + headH
    rows.forEach((r, i) => {
      if (i > 0) out += line(x, ry, x + w, ry, t.border, 1)
      let cx2 = x
      r.forEach((cell, j) => {
        const c = cols[j]
        const ax = c.align === 'end' ? cx2 + c.w - 12 : cx2 + 12
        if (typeof cell === 'function') out += cell(ax, ry + rowH / 2)
        else
          out += txMid(ax, ry + rowH / 2, cell, {
            size: 13,
            fill: j === 0 ? t.text : t.text2,
            anchor: c.align === 'end' ? 'end' : 'start',
            family: c.mono ? MONO : FONT,
          })
        cx2 += c.w
      })
      ry += rowH
    })
    return { svg: out, h: headH + rows.length * rowH }
  }

  /** 表格里的状态单元格 */
  const stCell = (kind, t, text = null) => (x, cy) => {
    const st = STATUS[kind]
    return (
      statusDot(x + 4, cy, kind, t, 4) +
      txMid(x + 16, cy, text ?? st.label, { size: 12.5, weight: 500, fill: t[st.color] })
    )
  }

  /** 表格里的「图标 + 文字」单元格 */
  const iconCell = (glyph, t, text, { color = null, mono = false } = {}) => (x, cy) =>
    icon(x, cy - 8, 16, glyph, { stroke: color || t.text3, sw: 1.5 }) +
    txMid(x + 22, cy, text, { size: 13, fill: color || t.text2, family: mono ? MONO : FONT })

  /** 表格里的开关单元格 */
  const toggleCell = (on, t) => (x, cy) => toggle(x, cy - 10, on, t).svg

  // ───────── 开关 ─────────
  function toggle(x, y, on, t) {
    const w = 34
    const h = 20
    let out = on
      ? `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="10" fill="url(#gBtn)"/>`
      : `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="10" fill="${t.sunken}" stroke="${t.borderStrong}" stroke-width="1"/>`
    out += circle(x + (on ? w - 10 : 10), y + h / 2, 7, '#FFFFFF')
    return { svg: out, w, h }
  }

  // ───────── 键值行 ─────────
  function kv(x, y, w, key, val, t, { mono = false, h = 36 } = {}) {
    let out = txMid(x, y + h / 2, key, { size: 12.5, fill: t.text3 })
    out += txMid(x + w, y + h / 2, val, { size: 13, fill: t.text, anchor: 'end', family: mono ? MONO : FONT })
    out += line(x, y + h, x + w, y + h, t.border, 1)
    return { svg: out, h }
  }

  // ───────── 表单字段 ─────────
  function field(x, y, w, t, { label, value = '', placeholder = false, h = 36, mono = false, multiline = false }) {
    let out = tx(x, y + 11, label, { size: 11.5, fill: t.text3 })
    const fy = y + 18
    const fh = multiline ? h : 36
    out += rect(x, fy, w, fh, R.md, t.sunken)
    out += txMid(x + 12, fy + 18, value, {
      size: 13,
      fill: placeholder ? t.text3 : t.text,
      family: mono ? MONO : FONT,
    })
    return { svg: out, h: 18 + fh }
  }

  // ───────── 柱状图 ─────────
  function barChart(x, y, w, h, data, t, { highlight = -1 } = {}) {
    const max = Math.max(...data.map((d) => d[1]))
    const n = data.length
    const gap = 6
    const bw = (w - gap * (n - 1)) / n
    let out = ''
    for (let i = 0; i <= 3; i++) {
      const gy = y + (h * i) / 3
      out += `<line x1="${x}" y1="${+gy.toFixed(1)}" x2="${x + w}" y2="${+gy.toFixed(1)}" stroke="${t.border}" stroke-opacity="0.55" stroke-width="1"/>`
    }
    data.forEach(([, v], i) => {
      const bh = Math.max(3, (v / max) * (h - 6))
      const bx = x + i * (bw + gap)
      const by = y + h - bh
      if (i === highlight)
        out += `<rect x="${+bx.toFixed(1)}" y="${+by.toFixed(1)}" width="${+bw.toFixed(1)}" height="${+bh.toFixed(1)}" rx="3" fill="url(#gBtn)"/>`
      else out += `<rect x="${+bx.toFixed(1)}" y="${+by.toFixed(1)}" width="${+bw.toFixed(1)}" height="${+bh.toFixed(1)}" rx="3" fill="${t.borderStrong}" fill-opacity="0.55"/>`
    })
    return out
  }

  /** 横向条形（分布） */
  function hBar(x, y, w, pct, t, { h = 8, color = null } = {}) {
    let out = `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${h / 2}" fill="${t.sunken}"/>`
    out += color
      ? `<rect x="${x}" y="${y}" width="${Math.max(h, Math.round((w * pct) / 100))}" height="${h}" rx="${h / 2}" fill="${color}"/>`
      : `<rect x="${x}" y="${y}" width="${Math.max(h, Math.round((w * pct) / 100))}" height="${h}" rx="${h / 2}" fill="url(#gBtn)"/>`
    return out
  }

  // ───────── 空态 ─────────
  function emptyState(x, y, w, h, t, { glyph = I.book, title, desc, action = null }) {
    let out = ''
    const cx = x + w / 2
    const cy = y + h / 2
    out += circle(cx, cy - 42, 27, t.primarySoft)
    out += `<circle cx="${cx}" cy="${cy - 42}" r="26.5" fill="none" stroke="url(#gEdge)" stroke-width="1" stroke-opacity="0.7"/>`
    out += icon(cx - 13, cy - 55, 26, glyph, { stroke: t.primary, sw: 1.5 })
    out += tx(cx, cy + 6, title, { size: 16, weight: 600, fill: t.text, anchor: 'middle' })
    out += tx(cx, cy + 29, desc, { size: 12.5, fill: t.text3, anchor: 'middle' })
    if (action) {
      const b = btn(cx - 62, cy + 48, action, t, { variant: 'primary', w: 124 })
      out += b.svg
    }
    return out
  }

  // ───────── 提示条 ─────────
  function notice(x, y, w, t, { glyph = I.bell, text, action = null, tone = 'info', h = 56 }) {
    const c = tone === 'danger' ? t.danger : tone === 'warning' ? t.warning : tone === 'success' ? t.success : t.info
    let out = rect(x, y, w, h, R.md, t.sunken)
    out += `<rect x="${x}" y="${y + 10}" width="2.5" height="${h - 20}" rx="1.2" fill="${c}"/>`
    out += icon(x + 16, y + (h - 16) / 2, 16, glyph, { stroke: c, sw: 1.5 })
    out += txMid(x + 42, y + h / 2, text, { size: 13, fill: t.text2 })
    if (action) {
      const b = btn(x + w - 16 - action.w, y + (h - 30) / 2, action.label, t, { variant: action.variant || 'ghost', w: action.w, h: 30 })
      out += b.svg
    }
    return { svg: out, h }
  }

  // ───────── 列表行（通用） ─────────
  /** 左侧图标 + 主标题 + 副标题 + 右侧若干右对齐文字 */
  function listRow(x, y, w, t, { glyph, title, sub = null, rights = [], h = 52, danger = false }) {
    let out = rect(x, y, w, h, R.sm, 'none')
    out += circle(x + 12 + 14, y + h / 2, 14, t.primarySoft)
    out += icon(x + 12 + 6, y + h / 2 - 8, 16, glyph, { stroke: danger ? t.danger : t.primary, sw: 1.5 })
    out += tx(x + 52, y + (sub ? h / 2 - 3 : h / 2 + 5), title, { size: 13.5, weight: 500, fill: t.text })
    if (sub) out += tx(x + 52, y + h / 2 + 14, sub, { size: 11.5, fill: t.text3 })
    let rx = x + w - 12
    for (const r of [...rights].reverse()) {
      out += txMid(rx, y + h / 2, r.text, { size: r.size || 11.5, fill: r.color || t.text3, anchor: 'end', weight: r.weight || 400 })
      rx -= (r.gap ?? tw(r.text, r.size || 11.5)) + 14
    }
    return { svg: out, h }
  }

  return {
    PX,
    PW,
    J,
    pageHead,
    shell,
    searchBox,
    segTabs,
    toolbar,
    chip,
    panel,
    metricTile,
    metricRow,
    table,
    stCell,
    iconCell,
    toggleCell,
    toggle,
    kv,
    field,
    barChart,
    hBar,
    emptyState,
    notice,
    listRow,
    // 透传基础件
    W,
    H,
    R,
    S,
    FONT,
    MONO,
    I,
    STATUS,
    rect,
    line,
    circle,
    tx,
    txMid,
    tw,
    icon,
    avatar,
    statusDot,
    statusBadge,
    sidebar,
    hudFrame,
    frame,
    btn,
    urlBar,
    taskLine,
    workerRow,
  }
}
