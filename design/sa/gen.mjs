// SuperAgent 界面设计稿生成器（按 doc/Figma提示词_SuperAgent界面.md）
//
// 用法：node design/sa/gen.mjs   → design/sa/out/*.svg + preview.html
//
// 严格照提示词包的变量集（§0）与组件规范（§1）实现，产出可粘贴进 Figma 的
// 矢量 SVG：<text>/<rect>/<path> 全部是真实图层，导入后文字可编辑、颜色可改。
// 风格：AI-Native + 科幻时尚 —— 深空底 / 极光光晕 / 全息面板 / 渐变描边 / 霓虹状态点。
// 光晕一律用几何叠加（多层半透明圆角矩形）实现，不用 filter，导入 Figma 后仍是干净图层。

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const OUT = path.join(path.dirname(fileURLToPath(import.meta.url)), 'out')
fs.mkdirSync(OUT, { recursive: true })

// ───────────────────────── §0 变量集 ─────────────────────────
const TOKENS = {
  light: {
    primary: '#5B3DF5',
    primaryHover: '#4A2FE0',
    primarySoft: '#ECE8FF',
    page: '#F2F5FC',
    card: '#FFFFFF',
    sunken: '#E9EFFA',
    border: '#D6E0F2',
    borderStrong: '#B7C7E3',
    text: '#0A1020',
    text2: '#44546E',
    text3: '#7F8FAC',
    success: '#0B9E63',
    warning: '#B97000',
    danger: '#DE2B4E',
    info: '#1A74F5',
    muted: '#7F8FAC',
    hover: '#E9EFFA',
    onPrimary: '#FFFFFF',
  },
  dark: {
    primary: '#22E3FF',
    primaryHover: '#7DF0FF',
    primarySoft: '#0B2A38',
    page: '#06080F',
    card: '#0D1220',
    sunken: '#090D19',
    border: '#1C2540',
    borderStrong: '#2B3A60',
    text: '#EAF3FF',
    text2: '#9DB0D2',
    text3: '#607399',
    success: '#3DFFA2',
    warning: '#FFC857',
    danger: '#FF4D6D',
    info: '#4DA3FF',
    muted: '#607399',
    hover: '#131A2C',
    onPrimary: '#04121E',
  },
}

// 主题专属的科幻材质参数（渐变端点、光晕强度、网格、极光）
const ACC = {
  light: {
    btn: ['#6D4DFF', '#A63DFF'],
    edge: ['#22D3EE', '#6D4DFF', '#FF4D9D'],
    glow: 0.1,
    glowC: '#6D4DFF',
    grid: '#B9C8E4',
    gridO: 0.32,
    blobO: 0.2,
    sheen: ['#FFFFFF', 0.9],
    star: null,
    // 对话舱：底板上亮下隐、中心光束、扫描线、导轨
    stage: ['#F6F9FF', 0.86, 0.24],
    beam: 0.1,
    scan: '#8FA6D8',
    scanO: 0.11,
    railO: 0.62,
    footO: 0.6,
    vigC: '#1B2A4A',
    vigO: 0.07,
    topO: 0.1,
  },
  dark: {
    btn: ['#19E6FF', '#4D7CFF'],
    edge: ['#22E3FF', '#8B5CFF', '#FF4D9D'],
    glow: 0.2,
    glowC: '#22E3FF',
    grid: '#6E9BFF',
    gridO: 0.06,
    blobO: 0.34,
    sheen: ['#FFFFFF', 0.07],
    star: '#BFD8FF',
    stage: ['#101A33', 0.78, 0.2],
    beam: 0.17,
    scan: '#6E9BFF',
    scanO: 0.13,
    railO: 0.62,
    footO: 0.75,
    vigC: '#000000',
    vigO: 0.5,
    topO: 0.16,
  },
}
TOKENS.light.acc = ACC.light
TOKENS.dark.acc = ACC.dark

/** 由颜色值反查所属主题（rect/circle 等基础函数靠它决定材质）。 */
function themeOf(v) {
  if (typeof v !== 'string') return null
  if (Object.values(TOKENS.light).includes(v)) return TOKENS.light
  if (Object.values(TOKENS.dark).includes(v)) return TOKENS.dark
  return null
}

/** 渐变定义：每个画板自带一份，导入 Figma 后成为渐变填充。 */
function defs(t) {
  const a = t.acc
  return (
    `<defs>` +
    `<linearGradient id="gEdge" x1="0" y1="0" x2="1" y2="1">` +
    `<stop offset="0" stop-color="${a.edge[0]}"/><stop offset="0.5" stop-color="${a.edge[1]}"/><stop offset="1" stop-color="${a.edge[2]}"/>` +
    `</linearGradient>` +
    `<linearGradient id="gBtn" x1="0" y1="0" x2="1" y2="0">` +
    `<stop offset="0" stop-color="${a.btn[0]}"/><stop offset="1" stop-color="${a.btn[1]}"/>` +
    `</linearGradient>` +
    `<linearGradient id="gHero" x1="0" y1="0" x2="1" y2="0">` +
    `<stop offset="0" stop-color="${t.text}"/><stop offset="0.55" stop-color="${a.edge[1]}"/><stop offset="1" stop-color="${a.edge[0]}"/>` +
    `</linearGradient>` +
    `<linearGradient id="gSide" x1="0" y1="0" x2="0" y2="1">` +
    `<stop offset="0" stop-color="${t.card}"/><stop offset="1" stop-color="${t.sunken}"/>` +
    `</linearGradient>` +
    `<linearGradient id="gSheen" x1="0" y1="0" x2="0" y2="1">` +
    `<stop offset="0" stop-color="${a.sheen[0]}" stop-opacity="${a.sheen[1]}"/>` +
    `<stop offset="1" stop-color="${a.sheen[0]}" stop-opacity="0"/>` +
    `</linearGradient>` +
    `<radialGradient id="gBlob1" cx="0.5" cy="0.5" r="0.5">` +
    `<stop offset="0" stop-color="${a.edge[1]}" stop-opacity="${a.blobO}"/><stop offset="1" stop-color="${a.edge[1]}" stop-opacity="0"/>` +
    `</radialGradient>` +
    `<radialGradient id="gBlob2" cx="0.5" cy="0.5" r="0.5">` +
    `<stop offset="0" stop-color="${a.edge[0]}" stop-opacity="${a.blobO}"/><stop offset="1" stop-color="${a.edge[0]}" stop-opacity="0"/>` +
    `</radialGradient>` +
    `<radialGradient id="gBlob3" cx="0.5" cy="0.5" r="0.5">` +
    `<stop offset="0" stop-color="${a.edge[2]}" stop-opacity="${a.blobO * 0.7}"/><stop offset="1" stop-color="${a.edge[2]}" stop-opacity="0"/>` +
    `</radialGradient>` +
    // 对话舱底板：上亮下隐
    `<linearGradient id="gStage" x1="0" y1="0" x2="0" y2="1">` +
    `<stop offset="0" stop-color="${a.stage[0]}" stop-opacity="${a.stage[1]}"/>` +
    `<stop offset="1" stop-color="${a.stage[0]}" stop-opacity="${a.stage[2]}"/>` +
    `</linearGradient>` +
    // 中心光束：两侧透明、中间亮
    `<linearGradient id="gBeam" x1="0" y1="0" x2="1" y2="0">` +
    `<stop offset="0" stop-color="${a.glowC}" stop-opacity="0"/>` +
    `<stop offset="0.5" stop-color="${a.glowC}" stop-opacity="${a.beam}"/>` +
    `<stop offset="1" stop-color="${a.glowC}" stop-opacity="0"/>` +
    `</linearGradient>` +
    // 导轨：上下渐隐
    `<linearGradient id="gRail" x1="0" y1="0" x2="0" y2="1">` +
    `<stop offset="0" stop-color="${a.edge[0]}" stop-opacity="0"/>` +
    `<stop offset="0.2" stop-color="${a.edge[0]}" stop-opacity="${a.railO}"/>` +
    `<stop offset="0.8" stop-color="${a.edge[1]}" stop-opacity="${a.railO}"/>` +
    `<stop offset="1" stop-color="${a.edge[1]}" stop-opacity="0"/>` +
    `</linearGradient>` +
    // 底部沉降：把输入区托起来
    `<linearGradient id="gFoot" x1="0" y1="0" x2="0" y2="1">` +
    `<stop offset="0" stop-color="${t.page}" stop-opacity="0"/>` +
    `<stop offset="1" stop-color="${t.page}" stop-opacity="${a.footO}"/>` +
    `</linearGradient>` +
    // 暗角
    `<radialGradient id="gVig" cx="0.5" cy="0.45" r="0.72">` +
    `<stop offset="0.6" stop-color="${a.vigC}" stop-opacity="0"/>` +
    `<stop offset="1" stop-color="${a.vigC}" stop-opacity="${a.vigO}"/>` +
    `</radialGradient>` +
    // 主区顶光
    `<linearGradient id="gTop" x1="0" y1="0" x2="0" y2="1">` +
    `<stop offset="0" stop-color="${a.glowC}" stop-opacity="${a.topO}"/>` +
    `<stop offset="1" stop-color="${a.glowC}" stop-opacity="0"/>` +
    `</linearGradient>` +
    `</defs>`
  )
}

/** 极光底纹 + 细网格 + 星点（深色）。确定性伪随机，不用 Math.random。 */
function bgLayers(t, w, h) {
  const a = t.acc
  let out = ''
  out += `<ellipse cx="${Math.round(w * 0.74)}" cy="${Math.round(h * 0.08)}" rx="${Math.round(w * 0.42)}" ry="${Math.round(h * 0.52)}" fill="url(#gBlob1)"/>`
  out += `<ellipse cx="${Math.round(w * 0.16)}" cy="${Math.round(h * 0.9)}" rx="${Math.round(w * 0.36)}" ry="${Math.round(h * 0.46)}" fill="url(#gBlob2)"/>`
  out += `<ellipse cx="${Math.round(w * 0.98)}" cy="${Math.round(h * 0.82)}" rx="${Math.round(w * 0.24)}" ry="${Math.round(h * 0.36)}" fill="url(#gBlob3)"/>`
  const step = 48
  for (let x = step; x < w; x += step)
    out += `<line x1="${x}" y1="0" x2="${x}" y2="${h}" stroke="${a.grid}" stroke-opacity="${a.gridO}" stroke-width="1"/>`
  for (let y = step; y < h; y += step)
    out += `<line x1="0" y1="${y}" x2="${w}" y2="${y}" stroke="${a.grid}" stroke-opacity="${a.gridO}" stroke-width="1"/>`
  if (a.star) {
    let s = 20251205
    const rnd = () => ((s = (s * 1103515245 + 12345) % 2147483648) / 2147483648)
    for (let i = 0; i < 46; i++) {
      const x = +(rnd() * w).toFixed(1)
      const y = +(rnd() * h).toFixed(1)
      const r = +(0.5 + rnd() * 0.9).toFixed(2)
      const o = +(0.25 + rnd() * 0.5).toFixed(2)
      out += `<circle cx="${x}" cy="${y}" r="${r}" fill="${a.star}" fill-opacity="${o}"/>`
    }
  }
  return out
}

/** 全息面板：外发光 + 卡片底 + 顶部高光 + 渐变描边 + 角标 */
function holoPanel(x, y, w, h, r, t, { danger = false, ticks = null } = {}) {
  const a = t.acc
  const R0 = Math.max(0, r)
  let out = ''
  out += `<rect x="${x - 4}" y="${y - 4}" width="${w + 8}" height="${h + 8}" rx="${R0 + 4}" fill="${a.glowC}" fill-opacity="${+(a.glow * 0.28).toFixed(3)}"/>`
  out += `<rect x="${x - 2}" y="${y - 2}" width="${w + 4}" height="${h + 4}" rx="${R0 + 2}" fill="${a.glowC}" fill-opacity="${+(a.glow * 0.5).toFixed(3)}"/>`
  out += `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${R0}" fill="${t.card}"/>`
  if (h >= 24) out += `<rect x="${x}" y="${y}" width="${w}" height="${Math.min(h, 56)}" rx="${R0}" fill="url(#gSheen)"/>`
  const sc = danger ? t.danger : 'url(#gEdge)'
  out += `<rect x="${x + 0.5}" y="${y + 0.5}" width="${w - 1}" height="${h - 1}" rx="${Math.max(0, R0 - 0.5)}" fill="none" stroke="${sc}" stroke-width="1" stroke-opacity="${danger ? 0.9 : 0.6}"/>`
  const showTicks = ticks ?? (w >= 400 && h >= 72)
  if (showTicks) out += cornerTicks(x, y, w, h, t)
  return out
}

/** 面板四角 HUD 角标 */
function cornerTicks(x, y, w, h, t) {
  const L = 9
  const c = t.acc.edge[0]
  const p = (d) => `<path d="${d}" fill="none" stroke="${c}" stroke-opacity="0.75" stroke-width="1.5" stroke-linecap="round"/>`
  return (
    p(`M${x - 0.5} ${y + L} V${y - 0.5} H${x + L}`) +
    p(`M${x + w - L} ${y - 0.5} H${x + w + 0.5} V${y + L}`) +
    p(`M${x + w + 0.5} ${y + h - L} V${y + h + 0.5} H${x + w - L}`) +
    p(`M${x + L} ${y + h + 0.5} H${x - 0.5} V${y + h - L}`)
  )
}

/** 主色填充（按钮 / 自己的气泡 / 品牌块）：渐变 + 双层光晕 */
function primaryFill(x, y, w, h, r, t) {
  const a = t.acc
  const R0 = Math.max(0, r)
  let out = ''
  out += `<rect x="${x - 5}" y="${y - 5}" width="${w + 10}" height="${h + 10}" rx="${R0 + 5}" fill="${a.btn[0]}" fill-opacity="${+(a.glow * 0.35).toFixed(3)}"/>`
  out += `<rect x="${x - 2}" y="${y - 2}" width="${w + 4}" height="${h + 4}" rx="${R0 + 2}" fill="${a.btn[1]}" fill-opacity="${+(a.glow * 0.6).toFixed(3)}"/>`
  out += `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${R0}" fill="url(#gBtn)"/>`
  return out
}

/** 内嵌槽（sunken）：细边 + 轻微内暗 */
function well(x, y, w, h, r, t, stroke = null) {
  const R0 = Math.max(0, r)
  let out = `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${R0}" fill="${t.sunken}"/>`
  if (h >= 14)
    out += `<rect x="${x + 0.5}" y="${y + 0.5}" width="${w - 1}" height="${h - 1}" rx="${Math.max(0, R0 - 0.5)}" fill="none" stroke="${stroke || t.border}" stroke-opacity="${stroke ? 0.95 : 0.8}" stroke-width="1"/>`
  return out
}

/**
 * 对话舱背景：把对话区从页面底纹里「抬」出来的一层专属材质。
 * 上亮下隐的底板 + 中心光束 + 扫描线 + 两侧导轨 + 底部沉降 + 四角角标。
 * 纯装饰，不承载信息；所有元素都是矢量图层，导入 Figma 后可单独调。
 */
function chatStage(x, y, w, h, t, { foot = 0, ticks = true } = {}) {
  const a = t.acc
  let out = ''
  // 1 底板：上亮下隐，让对话区有纵深
  out += `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${R.lg}" fill="url(#gStage)"/>`
  // 2 中心光束：视线自然落到对话中轴
  out += `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${R.lg}" fill="url(#gBeam)"/>`
  // 3 扫描线：越靠上越亮，向下渐弱
  const step = 36
  const n = Math.floor((h - 16) / step)
  for (let i = 1; i <= n; i++) {
    const ly = y + i * step
    const o = +(a.scanO * (1 - (i / (n + 1)) * 0.78)).toFixed(3)
    out += `<line x1="${x + 16}" y1="${ly}" x2="${x + w - 16}" y2="${ly}" stroke="${a.scan}" stroke-opacity="${o}" stroke-width="1"/>`
  }
  // 4 两侧导轨：上下渐隐的渐变边线
  out += `<rect x="${x}" y="${y}" width="1.5" height="${h}" fill="url(#gRail)"/>`
  out += `<rect x="${x + w - 1.5}" y="${y}" width="1.5" height="${h}" fill="url(#gRail)"/>`
  // 5 底部沉降：把输入区托住（可选）
  if (foot > 0) out += `<rect x="${x}" y="${y + h - foot}" width="${w}" height="${foot}" fill="url(#gFoot)"/>`
  // 6 四角角标
  if (ticks) out += cornerTicks(x, y, w, h, t)
  return out
}

/** 内容区 HUD 框：四角括线 + 顶部刻度，纯装饰，不承载信息 */
function hudFrame(x, y, w, h, t) {
  const a = t.acc
  const L = 14
  const c = a.edge[0]
  const p = (d) => `<path d="${d}" fill="none" stroke="${c}" stroke-opacity="0.55" stroke-width="1.5" stroke-linecap="round"/>`
  let out =
    p(`M${x} ${y + L} V${y} H${x + L}`) +
    p(`M${x + w - L} ${y} H${x + w} V${y + L}`) +
    p(`M${x + w} ${y + h - L} V${y + h} H${x + w - L}`) +
    p(`M${x + L} ${y + h} H${x} V${y + h - L}`)
  for (let i = 0; i <= 12; i++) {
    const tx2 = x + (w * i) / 12
    const hh = i % 4 === 0 ? 6 : 3
    out += `<line x1="${+tx2.toFixed(1)}" y1="${y}" x2="${+tx2.toFixed(1)}" y2="${y + hh}" stroke="${c}" stroke-opacity="0.28" stroke-width="1"/>`
  }
  return out
}

const R = { sm: 6, md: 8, lg: 12, pill: 999 }
const S = { 1: 4, 2: 8, 3: 12, 4: 16, 5: 20, 6: 24 }
const SIZE = { sidebar: 232, header: 48, avatar: 32, drawer: 420, chatMax: 680 }
const W = 1440
const H = 900

const FONT = "Inter, 'PingFang SC', 'Microsoft YaHei', 'Noto Sans SC', sans-serif"
const MONO = "'JetBrains Mono', 'SF Mono', Consolas, monospace"

// ───────────────────────── 基础绘制 ─────────────────────────
const esc = (s) =>
  String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')

/** 估算文字宽度（px）：CJK 按 1em，大写/数字/小写按经验系数。 */
function tw(s, size) {
  let w = 0
  for (const ch of String(s)) {
    const c = ch.codePointAt(0)
    if (c > 0x2e80) w += size
    else if (/[A-Z]/.test(ch)) w += size * 0.62
    else if (/[0-9]/.test(ch)) w += size * 0.56
    else if (/[ilj.,:;'|!\[\]()]/.test(ch)) w += size * 0.3
    else if (/[a-z]/.test(ch)) w += size * 0.53
    else if (ch === ' ') w += size * 0.28
    else w += size * 0.5
  }
  return w
}

/**
 * 矩形。传入主题色时自动套用科幻材质：
 *   primary → 渐变 + 光晕；card+描边 → 全息面板；sunken → 内嵌槽。
 * opt.raw = true 时输出原始色块（变量集色卡用）。
 */
function rect(x, y, w, h, r = 0, fill = 'none', stroke = null, sw = 1, opt = {}) {
  const X = +x.toFixed(2)
  const Y = +y.toFixed(2)
  const Wd = +w.toFixed(2)
  const Hd = +h.toFixed(2)
  if (!opt.raw) {
    const t = themeOf(fill) || themeOf(stroke)
    if (t) {
      if (fill === t.primary) return primaryFill(X, Y, Wd, Hd, r, t)
      if (fill === t.card && stroke) return holoPanel(X, Y, Wd, Hd, r, t, { danger: stroke === t.danger })
      if (fill === t.sunken) return well(X, Y, Wd, Hd, r, t, stroke)
    }
  }
  const s = stroke ? ` stroke="${stroke}" stroke-width="${sw}"` : ''
  return `<rect x="${X}" y="${Y}" width="${Wd}" height="${Hd}" rx="${r}" fill="${fill}"${s}/>`
}

function line(x1, y1, x2, y2, stroke, sw = 1) {
  return `<line x1="${x1}" y1="${y1}" x2="${x2}" y2="${y2}" stroke="${stroke}" stroke-width="${sw}"/>`
}

function circle(cx, cy, r, fill, stroke = null, sw = 1) {
  const s = stroke ? ` stroke="${stroke}" stroke-width="${sw}"` : ''
  return `<circle cx="${+cx.toFixed(2)}" cy="${+cy.toFixed(2)}" r="${r}" fill="${fill}"${s}/>`
}

/** 文字。y 为基线。 */
function tx(x, y, s, { size = 13.5, weight = 400, fill = '#000', anchor = 'start', family = FONT, ls = 0, opacity = 1 } = {}) {
  const l = ls ? ` letter-spacing="${ls}"` : ''
  const o = opacity !== 1 ? ` opacity="${opacity}"` : ''
  return `<text x="${+x.toFixed(2)}" y="${+y.toFixed(2)}" font-family="${family}" font-size="${size}" font-weight="${weight}" fill="${fill}" text-anchor="${anchor}"${l}${o}>${esc(s)}</text>`
}

/** 垂直居中于 cy 的文字 */
function txMid(x, cy, s, opts = {}) {
  const size = opts.size ?? 13.5
  return tx(x, cy + size * 0.355, s, opts)
}

/** 线性图标：24 网格路径缩放到 size，描边视觉宽度固定 1.5px。 */
function icon(x, y, size, d, { stroke = '#5F6672', sw = 1.5, fill = 'none' } = {}) {
  const k = size / 24
  const gsw = +(sw / k).toFixed(2)
  return `<g transform="translate(${+x.toFixed(2)} ${+y.toFixed(2)}) scale(${+k.toFixed(4)})" fill="${fill}" stroke="${stroke}" stroke-width="${gsw}" stroke-linecap="round" stroke-linejoin="round">${d}</g>`
}

// 24×24 线性图标
const I = {
  route: '<circle cx="12" cy="12" r="8.5"/><path d="M15.5 8.5 13.6 13.6 8.5 15.5l1.9-5.1z"/>',
  users: '<circle cx="9" cy="8" r="3.2"/><path d="M3.2 19c.4-3.2 2.8-5 5.8-5s5.4 1.8 5.8 5"/><path d="M16 5.4a3.2 3.2 0 0 1 0 5.2M17.6 14.4c1.9.7 3 2.3 3.4 4.6"/>',
  ticket: '<path d="M4 8.5V6.4A1.4 1.4 0 0 1 5.4 5h13.2A1.4 1.4 0 0 1 20 6.4v2.1a2 2 0 0 0 0 4V15a1.4 1.4 0 0 1-1.4 1.4H5.4A1.4 1.4 0 0 1 4 15v-2.5a2 2 0 0 0 0-4z"/><path d="M14 5v12" stroke-dasharray="2 2.4"/>',
  chat: '<path d="M4 6.4A2.4 2.4 0 0 1 6.4 4h11.2A2.4 2.4 0 0 1 20 6.4v7.2a2.4 2.4 0 0 1-2.4 2.4H12l-4.6 4v-4H6.4A2.4 2.4 0 0 1 4 13.6z"/>',
  home: '<path d="M4 11.5 12 4.5l8 7V19a1 1 0 0 1-1 1h-4.5v-5h-5v5H5a1 1 0 0 1-1-1z"/>',
  folder: '<path d="M3.5 7.5A1.5 1.5 0 0 1 5 6h3.8l1.8 2.2H19a1.5 1.5 0 0 1 1.5 1.5v7.8A1.5 1.5 0 0 1 19 19H5a1.5 1.5 0 0 1-1.5-1.5z"/>',
  spark: '<path d="M12 3.5 13.9 9l5.6 2-5.6 2-1.9 5.5L10.1 13 4.5 11l5.6-2z"/>',
  plug: '<path d="M9 4v5M15 4v5M6.5 9h11v3a5.5 5.5 0 0 1-11 0zM12 17.5V21"/>',
  panel: '<rect x="3.5" y="4.5" width="17" height="15" rx="2"/><path d="M15 4.5v15"/>',
  book: '<path d="M5 4.5h11.5A2.5 2.5 0 0 1 19 7v12.5H7.5A2.5 2.5 0 0 1 5 17z"/><path d="M5 17a2.5 2.5 0 0 1 2.5-2.5H19"/>',
  brain: '<path d="M9.5 5a2.5 2.5 0 0 0-2.4 3.2A2.6 2.6 0 0 0 5 10.6a2.6 2.6 0 0 0 1.3 2.3A2.6 2.6 0 0 0 9 17.6 2.4 2.4 0 0 0 11.4 15V7.3A2.3 2.3 0 0 0 9.5 5z"/><path d="M14.5 5a2.5 2.5 0 0 1 2.4 3.2 2.6 2.6 0 0 1 2.1 2.4 2.6 2.6 0 0 1-1.3 2.3 2.6 2.6 0 0 1-2.7 4.7A2.4 2.4 0 0 1 12.6 15"/>',
  user: '<circle cx="12" cy="8.2" r="3.4"/><path d="M4.8 19.5c.5-3.6 3.4-5.6 7.2-5.6s6.7 2 7.2 5.6"/>',
  mask: '<path d="M5 6.5A1.5 1.5 0 0 1 6.5 5h11A1.5 1.5 0 0 1 19 6.5v6a7 7 0 0 1-14 0z"/><path d="M9 11.2h1.6M13.4 11.2H15"/>',
  history: '<path d="M4.5 12a7.5 7.5 0 1 0 2.3-5.4"/><path d="M4.4 4.4v4.2h4.2"/><path d="M12 8v4.4l3 1.8"/>',
  clock: '<circle cx="12" cy="12" r="8"/><path d="M12 7.4V12l3 2"/>',
  flow: '<rect x="3.5" y="4.5" width="6" height="5" rx="1.4"/><rect x="14.5" y="14.5" width="6" height="5" rx="1.4"/><path d="M9.5 7h2.5a2 2 0 0 1 2 2v2a2 2 0 0 0 2 2"/>',
  flow2: '<circle cx="6" cy="6.5" r="2.4"/><circle cx="18" cy="17.5" r="2.4"/><path d="M8.4 6.5h4.2a3 3 0 0 1 3 3v5.6"/>',
  settings: '<circle cx="12" cy="12" r="2.8"/><path d="M12 3.6v2.2M12 18.2v2.2M3.6 12h2.2M18.2 12h2.2M6.1 6.1l1.6 1.6M16.3 16.3l1.6 1.6M17.9 6.1l-1.6 1.6M7.7 16.3l-1.6 1.6"/>',
  send: '<path d="M4.5 12 20 4.5l-3.6 15-4.8-5.2z"/><path d="M11.6 14.3 20 4.5"/>',
  check: '<path d="M5 12.6 9.6 17 19 7.4"/>',
  more: '<circle cx="5.5" cy="12" r="1.2" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.2" fill="currentColor" stroke="none"/><circle cx="18.5" cy="12" r="1.2" fill="currentColor" stroke="none"/>',
  chevDown: '<path d="M6.5 9.5 12 15l5.5-5.5"/>',
  chevRight: '<path d="M9.5 6.5 15 12l-5.5 5.5"/>',
  doc: '<path d="M7 3.5h7l4.5 4.5v11A1.5 1.5 0 0 1 17 20.5H7A1.5 1.5 0 0 1 5.5 19V5A1.5 1.5 0 0 1 7 3.5z"/><path d="M14 3.5V8h4.5"/>',
  code: '<path d="M9 7.5 4.5 12 9 16.5M15 7.5 19.5 12 15 16.5"/>',
  play: '<path d="M7.5 5v14l11.5-7z"/>',
  pause: '<path d="M8.5 5v14M15.5 5v14"/>',
  stop: '<rect x="6" y="6" width="12" height="12" rx="1.8"/>',
  search: '<circle cx="11" cy="11" r="6.2"/><path d="M15.8 15.8 20 20"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  eye: '<path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z"/><circle cx="12" cy="12" r="2.8"/>',
  x: '<path d="M6 6l12 12M18 6 6 18"/>',
  arrowRight: '<path d="M5 12h14M13 6.5 18.5 12 13 17.5"/>',
  bell: '<path d="M6 16.5V11a6 6 0 0 1 12 0v5.5l1.6 2H4.4z"/><path d="M10 20.5a2 2 0 0 0 4 0"/>',
  sun: '<circle cx="12" cy="12" r="3.6"/><path d="M12 3v2.2M12 18.8V21M3 12h2.2M18.8 12H21M5.6 5.6l1.6 1.6M16.8 16.8l1.6 1.6M18.4 5.6l-1.6 1.6M7.2 16.8l-1.6 1.6"/>',
  moon: '<path d="M19.5 14.2A8 8 0 0 1 9.8 4.5a8 8 0 1 0 9.7 9.7z"/>',
  file: '<path d="M7 3.5h7l4.5 4.5v11A1.5 1.5 0 0 1 17 20.5H7A1.5 1.5 0 0 1 5.5 19V5A1.5 1.5 0 0 1 7 3.5z"/><path d="M14 3.5V8h4.5M8.5 13h7M8.5 16.5h4.5"/>',
  db: '<ellipse cx="12" cy="6.5" rx="7" ry="2.8"/><path d="M5 6.5v11c0 1.5 3.1 2.8 7 2.8s7-1.3 7-2.8v-11"/><path d="M5 12c0 1.5 3.1 2.8 7 2.8s7-1.3 7-2.8"/>',
}

// ───────────────────────── 状态点（§1.6 三重编码） ─────────────────────────
/** kind: ready|running|discussing|ask|accept|resident|stopped|done|failed|cancelled */
const STATUS = {
  ready: { label: '待就绪', color: 'muted', glyph: 'ring' },
  running: { label: '执行中', color: 'info', glyph: 'dot' },
  discussing: { label: '讨论中', color: 'info', glyph: 'half' },
  ask: { label: '等待你答复', color: 'warning', glyph: 'question' },
  accept: { label: '待验收', color: 'warning', glyph: 'threequarter' },
  resident: { label: '运行中', color: 'success', glyph: 'dot' },
  stopped: { label: '已停止', color: 'muted', glyph: 'ring' },
  done: { label: '已完成', color: 'success', glyph: 'check' },
  failed: { label: '失败', color: 'danger', glyph: 'cross' },
  cancelled: { label: '已取消', color: 'muted', glyph: 'dash' },
}

/** 画一个状态点（8px 圆点 + 形状编码 + 霓虹光晕）。返回 svg。 */
function statusDot(cx, cy, kind, t, r = 4) {
  const st = STATUS[kind]
  const c = t[st.color]
  const halo = (rr) => circle(cx, cy, rr, c, null, 1).replace('/>', ` fill-opacity="${t.acc.glow * 0.9}"/>`)
  switch (st.glyph) {
    case 'ring':
      return circle(cx, cy, r - 0.75, 'none', c, 1.5)
    case 'dot':
      return halo(r + 3.5) + circle(cx, cy, r, c)
    case 'half': {
      // ◐ 半实
      const d = `M ${cx} ${cy - r} A ${r} ${r} 0 0 1 ${cx} ${cy + r} Z`
      return halo(r + 3.5) + circle(cx, cy, r, 'none', c, 1.5) + `<path d="${d}" fill="${c}"/>`
    }
    case 'threequarter': {
      // ◑ 四分之三
      const d = `M ${cx} ${cy - r} A ${r} ${r} 0 1 0 ${cx} ${cy + r} Z`
      return halo(r + 3.5) + circle(cx, cy, r, 'none', c, 1.5) + `<path d="${d}" fill="${c}"/>`
    }
    case 'question':
      return halo(r + 3.5) + circle(cx, cy, r, c) + txMid(cx, cy, '?', { size: 8, weight: 700, fill: t.onPrimary, anchor: 'middle' })
    case 'check':
      return halo(r + 3.5) + circle(cx, cy, r, c) + icon(cx - 3.5, cy - 3.5, 7, I.check, { stroke: t.onPrimary, sw: 1.4 })
    case 'cross':
      return halo(r + 3.5) + circle(cx, cy, r, c) + icon(cx - 3.5, cy - 3.5, 7, I.x, { stroke: t.onPrimary, sw: 1.4 })
    case 'dash':
      return circle(cx, cy, r, 'none', c, 1.5) + line(cx - 2.4, cy, cx + 2.4, cy, c, 1.5)
    default:
      return circle(cx, cy, r, c)
  }
}

/** 状态徽标：点 + 文字（三重编码的文字那一重） */
function statusBadge(x, cy, kind, t, { bg = null, bordered = false, padX = 8, h = 22, size = 11.5 } = {}) {
  const st = STATUS[kind]
  const c = t[st.color]
  const w = Math.round(padX * 2 + 12 + tw(st.label, size))
  let out = ''
  if (bg || bordered) out += rect(x, cy - h / 2, w, h, R.pill, bg || 'none', bordered ? t.border : null, 1)
  out += statusDot(x + padX + 4, cy, kind, t, 4)
  out += txMid(x + padX + 12, cy, st.label, { size, fill: c, weight: 500 })
  return { svg: out, w }
}

// ───────────────────────── 头像 ─────────────────────────
/** 圆形头像：渐变描边环 + primary-soft 底 + primary 线性图标（§1 通用）。 */
function avatar(cx, cy, r, t, glyph = I.route, { size = null, bg = null, fg = null } = {}) {
  const s = size ?? Math.round(r * 1.1)
  return (
    circle(cx, cy, r + 2.5, t.acc.glowC, null, 1).replace('/>', ` fill-opacity="${+(t.acc.glow * 0.7).toFixed(3)}"/>`) +
    circle(cx, cy, r, bg || t.primarySoft) +
    `<circle cx="${+cx.toFixed(2)}" cy="${+cy.toFixed(2)}" r="${r - 0.5}" fill="none" stroke="url(#gEdge)" stroke-width="1" stroke-opacity="0.75"/>` +
    icon(cx - s / 2, cy - s / 2, s, glyph, { stroke: fg || t.primary, sw: 1.5 })
  )
}

/** 灰色「我」头像（§1.1 mine 变体） */
function meAvatar(cx, cy, r, t) {
  return circle(cx, cy, r, t.sunken, t.border, 1) + txMid(cx, cy, '我', { size: r * 0.82, weight: 500, fill: t.text2, anchor: 'middle' })
}

// ───────────────────────── 组件：NavItem ─────────────────────────
function navItem(x, y, w, label, glyph, t, active = false) {
  const h = 34
  let out = ''
  if (active) {
    // 选中态：光晕 + 渐变左条 + 亮底
    out += rect(x, y, w, h, R.sm, t.acc.glowC, null, 1, { raw: true }).replace('/>', ` fill-opacity="${+(t.acc.glow * 0.75).toFixed(3)}"/>`)
    out += rect(x, y, w, h, R.sm, t.primarySoft)
    out += rect(x, y + 7, 2.5, h - 14, 1.25, t.primary)
    out += `<rect x="${x + 0.5}" y="${y + 0.5}" width="${w - 1}" height="${h - 1}" rx="${R.sm - 0.5}" fill="none" stroke="url(#gEdge)" stroke-width="1" stroke-opacity="0.5"/>`
  }
  out += icon(x + 8, y + (h - 16) / 2, 16, glyph, { stroke: active ? t.primary : t.text2, sw: 1.5 })
  out += txMid(x + 32, y + h / 2, label, { size: 13, weight: active ? 600 : 400, fill: active ? t.primary : t.text2 })
  return out
}

function navGroup(x, y, w, title, t) {
  return tx(x + 8, y + 11, title, { size: 11, weight: 500, fill: t.text3, ls: 0.4 })
}

// 侧栏排布常量：18 个导航项 × 34 + 6 个组标题 + 底部人格卡，必须在 900 内排下
const NAV_TOP = SIZE.header + 8
const NAV_GROUP_LABEL_H = 18
const NAV_GROUP_GAP = 10
const NAV_AFTER_ROUTE_GAP = 10
const PERSONA_CARD_H = 44
const PERSONA_CARD_BOTTOM = 10

// ───────────────────────── 侧栏（§2 通用） ─────────────────────────
function sidebar(t, { active = 'route', showGroup = true } = {}) {
  const w = SIZE.sidebar
  const a = t.acc
  let out = `<rect x="0" y="0" width="${w}" height="${H}" fill="url(#gSide)"/>`
  // 顶光 + 右侧渐变边线
  out += `<rect x="0" y="0" width="${w}" height="120" fill="url(#gSheen)"/>`
  out += `<line x1="${w - 0.5}" y1="0" x2="${w - 0.5}" y2="${H}" stroke="url(#gEdge)" stroke-opacity="0.55" stroke-width="1"/>`
  out += `<rect x="${w - 14}" y="0" width="14" height="${H}" fill="${a.glowC}" fill-opacity="${+(a.glow * 0.12).toFixed(3)}"/>`

  // 品牌行（高 48）：渐变小方块 + 3×3 网格 + BlockMemory
  out += rect(12, 14, 20, 20, 5, t.primary)
  for (let i = 0; i < 3; i++)
    for (let j = 0; j < 3; j++) out += rect(17 + i * 4, 19 + j * 4, 2.2, 2.2, 0.6, t.onPrimary, null, 1, { raw: true })
  out += txMid(40, 24, 'BlockMemory', { size: 13.5, weight: 600, fill: t.text })
  out += `<line x1="0" y1="${SIZE.header}" x2="${w}" y2="${SIZE.header}" stroke="${t.border}" stroke-opacity="0.9" stroke-width="1"/>`

  const nx = 8
  const nw = w - 16
  let y = NAV_TOP

  // 第一项必须是「路由」且高亮
  out += navItem(nx, y, nw, '路由', I.route, t, active === 'route')
  y += 34 + NAV_AFTER_ROUTE_GAP

  const groups = [
    ['Worker', [['roster', '花名册', I.users]]],
    ['任务', [['tasks', '全部任务', I.ticket]]],
    ...(showGroup ? [['协作', [['groups', '协作群', I.chat]]]] : []),
    [
      '资源库',
      [
        ['home', '首页', I.home],
        ['dirs', '工作目录', I.folder],
        ['skills', '技能库', I.spark],
        ['plugins', '插件', I.plug],
        ['widgets', '界面部件', I.panel],
        ['kb', '知识库', I.book],
      ],
    ],
    [
      '记忆',
      [
        ['memory', '记忆中心', I.brain],
        ['profile', '用户画像', I.user],
        ['persona', '人格配置', I.mask],
        ['sessions', '会话历史', I.history],
      ],
    ],
    [
      '系统',
      [
        ['cron', '定时任务', I.clock],
        ['workflow', '工作流编排', I.flow],
        ['flow', '流程编排', I.flow2],
        ['settings', '系统设置', I.settings],
      ],
    ],
  ]

  for (const [title, items] of groups) {
    out += navGroup(nx, y, nw, title, t)
    y += NAV_GROUP_LABEL_H
    for (const [key, label, glyph] of items) {
      out += navItem(nx, y, nw, label, glyph, t, active === key)
      y += 34
    }
    y += NAV_GROUP_GAP
  }

  // 底部「当前人格」小卡
  const cardH = PERSONA_CARD_H
  const cy0 = H - PERSONA_CARD_BOTTOM - cardH
  out += rect(12, cy0, w - 24, cardH, R.md, t.sunken)
  out += statusDot(24, cy0 + 15, 'resident', t, 3)
  out += tx(34, cy0 + 19, '当前人格', { size: 11, fill: t.text3 })
  out += tx(24, cy0 + 36, '默认人格', { size: 13, weight: 500, fill: t.text })
  out += icon(w - 36, cy0 + 14, 16, I.chevDown, { stroke: t.text3, sw: 1.5 })

  return out
}

// ───────────────────────── 组件：InputBox ─────────────────────────
/** 返回 {svg, h}。hint 为底行左侧提示文字，placeholder 为多行区占位。 */
function inputBox(x, y, w, t, { placeholder = '说你要做什么…', hint = '', focus = false, btnLabel = '发送' } = {}) {
  const pad = 12
  const h = 86
  let out = ''
  if (focus) {
    // 聚焦：外圈渐变光环（画在底板之下）
    out += `<rect x="${x - 5}" y="${y - 5}" width="${w + 10}" height="${h + 10}" rx="${R.md + 5}" fill="${t.acc.glowC}" fill-opacity="${+(t.acc.glow * 0.4).toFixed(3)}"/>`
  }
  out += rect(x, y, w, h, R.md, t.sunken, focus ? t.primary : t.border, 1)
  if (focus) {
    out += `<rect x="${x - 2}" y="${y - 2}" width="${w + 4}" height="${h + 4}" rx="${R.md + 2}" fill="none" stroke="url(#gEdge)" stroke-width="1.5" stroke-opacity="0.75"/>`
  }
  out += tx(x + pad, y + 26, placeholder, { size: 13.5, fill: t.text3 })
  // 底行
  const by = y + h - pad - 16
  out += txMid(x + pad, by, hint, { size: 11.5, fill: t.text3 })
  const bw = 74
  out += rect(x + w - pad - bw, by - 16, bw, 32, R.md, t.primary)
  out += icon(x + w - pad - bw + 12, by - 8, 16, I.send, { stroke: t.onPrimary, sw: 1.5 })
  out += txMid(x + w - pad - bw / 2 + 8, by, btnLabel, { size: 13, weight: 600, fill: t.onPrimary, anchor: 'middle' })
  return { svg: out, h }
}

// ───────────────────────── 组件：Bubble ─────────────────────────
/** mine：右对齐，primary 底白字，右侧跟「我」头像 */
function bubbleMine(x, y, w, lines, t) {
  const padX = 12
  const padY = 8
  const lh = 13.5 * 1.65
  const bw = Math.round(Math.max(...lines.map((l) => tw(l, 13.5))) + padX * 2)
  const bh = Math.round(lines.length * lh + padY * 2 - (lh - 13.5))
  const bx = x + w - SIZE.avatar - 12 - bw
  let out = meAvatar(x + w - SIZE.avatar / 2, y + SIZE.avatar / 2, SIZE.avatar / 2, t)
  out += rect(bx, y, bw, bh, R.md, t.primary)
  lines.forEach((l, i) => {
    out += tx(bx + padX, y + padY + 13.5 * 0.82 + i * lh, l, { size: 13.5, fill: t.onPrimary })
  })
  return { svg: out, h: Math.max(bh, SIZE.avatar) }
}

/** theirs：左对齐，card 底 + 1px 边框，上方 caption 显示说话者名字 */
function bubbleTheirs(x, y, w, lines, t, { name = '路由', glyph = I.route, tag = null, tagColor = null } = {}) {
  const padX = 12
  const padY = 8
  const lh = 13.5 * 1.65
  const innerMax = w - SIZE.avatar - 12
  const bw = Math.round(Math.min(innerMax, Math.max(...lines.map((l) => tw(l, 13.5))) + padX * 2))
  const bh = Math.round(lines.length * lh + padY * 2 - (lh - 13.5))
  const bx = x + SIZE.avatar + 12
  let out = ''
  // 说话者行（caption/11.5 text-3）
  out += tx(bx, y + 11, name, { size: 11.5, fill: t.text3 })
  if (tag) {
    const tw2 = Math.round(tw(tag, 11) + 14)
    out += rect(bx + bw - tw2, y - 2, tw2, 18, R.sm, t.sunken)
    out += txMid(bx + bw - tw2 / 2, y + 7, tag, { size: 11, weight: 500, fill: tagColor || t.text2, anchor: 'middle' })
  }
  const by = y + 18
  out += avatar(x + SIZE.avatar / 2, by + SIZE.avatar / 2, SIZE.avatar / 2, t, glyph)
  out += rect(bx, by, bw, bh, R.md, t.card, t.border, 1)
  lines.forEach((l, i) => {
    out += tx(bx + padX, by + padY + 13.5 * 0.82 + i * lh, l, { size: 13.5, fill: t.text })
  })
  return { svg: out, h: 18 + Math.max(bh, SIZE.avatar), bx, bw, by, bh }
}

/** system：居中系统行 */
function bubbleSystem(x, y, w, text, t) {
  const bw = Math.round(tw(text, 11.5) + 16)
  const bx = x + (w - bw) / 2
  return {
    svg: rect(bx, y, bw, 20, R.sm, t.sunken) + txMid(x + w / 2, y + 10, text, { size: 11.5, fill: t.text3, anchor: 'middle' }),
    h: 20,
  }
}

// ───────────────────────── 组件：TaskLine（§1.3） ─────────────────────────
function taskLine(x, y, w, title, kind, t, { statusText = null } = {}) {
  const h = 28
  const st = STATUS[kind]
  const text = statusText ?? st.label
  let out = rect(x, y, w, h, R.sm, 'none')
  out += statusDot(x + 8 + 4, y + h / 2, kind, t, 4)
  out += txMid(x + 24, y + h / 2, title, { size: 13, fill: t.text2 })
  out += txMid(x + w - 8, y + h / 2, text, { size: 11.5, fill: t.text3, anchor: 'end' })
  return { svg: out, h }
}

// ───────────────────────── 组件：ReportCard（§1.2） ─────────────────────────
function reportCard(x, y, t, { state = 'pending', name = '后端工程师', glyph = I.code, summary = [], meta = '', jump = '前往详细报告 ›', headerRight = '详细报告' } = {}) {
  const w = 440
  const pad = 12
  let h = pad
  let out = ''
  const stroke = state === 'failed' ? t.danger : t.border

  // 1 头部行
  out += `<rect x="${x + 12}" y="${y}" width="56" height="2" rx="1" fill="url(#gBtn)"/>`
  out += circle(x + pad + 8, y + h + 8, 8, t.primarySoft)
  out += icon(x + pad + 2, y + h + 2, 12, glyph, { stroke: t.primary, sw: 1.4 })
  out += tx(x + pad + 24, y + h + 12, name, { size: 11.5, weight: 600, fill: t.text2 })
  out += tx(x + w - pad, y + h + 12, headerRight, { size: 11.5, fill: t.primary, anchor: 'end' })
  h += 16 + S[2]

  // 2 摘要（最多 3 行）
  if (state !== 'running') {
    summary.forEach((l, i) => {
      out += tx(x + pad, y + h + 12, l, { size: 13.5, fill: state === 'failed' && i === 0 ? t.danger : t.text2 })
      h += 22
    })
    h += S[2] - 4
  } else {
    // running：无摘要，元信息行显示进度
    out += rect(x + pad, y + h + 4, 160, 4, 2, t.sunken)
    out += `<rect x="${x + pad}" y="${y + h + 4}" width="92" height="4" rx="2" fill="url(#gBtn)"/>`
    h += 16
  }

  // 3 元信息行
  out += tx(x + pad, y + h + 11, meta, { size: 11.5, fill: t.text3 })
  h += 16

  // 4 跳转行（running 隐藏）
  if (state !== 'running') {
    h += S[2]
    out += tx(x + w - pad, y + h + 11, jump, { size: 13, weight: 500, fill: t.primary, anchor: 'end' })
    h += 16
  }

  h += pad
  const card = rect(x, y, w, h, R.md, t.card, stroke, 1)
  return { svg: card + out, h, w }
}

// ───────────────────────── 组件：WorkerRow（§1.4） ─────────────────────────
function workerRow(x, y, w, t, { name, domain, glyph, statusKind, statusText, projects }) {
  const h = 56
  let out = rect(x, y, w, h, R.sm, 'none')
  out += avatar(x + 12 + 16, y + h / 2, 16, t, glyph)
  out += tx(x + 56, y + 24, name, { size: 14, weight: 600, fill: t.text })
  out += tx(x + 56, y + 42, domain, { size: 11.5, fill: t.text3 })
  // 右侧：状态徽标 + 项目数
  const st = STATUS[statusKind]
  const bw = Math.round(12 + 12 + tw(statusText, 11.5))
  out += statusDot(x + w - 12 - bw + 4, y + 22, statusKind, t, 4)
  out += tx(x + w - 12, y + 26, statusText, { size: 11.5, weight: 500, fill: t[st.color], anchor: 'end' })
  out += tx(x + w - 12, y + 42, projects, { size: 11.5, fill: t.text3, anchor: 'end' })
  return { svg: out, h }
}

// ───────────────────────── 组件：ResidentPanel（§1.5） ─────────────────────────
function residentPanel(x, y, t, { state = 'running', uptime = '已运行 3 小时 12 分', metrics = [], events = [] } = {}) {
  const w = 440
  const pad = 16
  let h = pad
  let out = ''
  const st = STATUS[state === 'running' ? 'resident' : state === 'stopped' ? 'stopped' : 'failed']
  const stroke = state === 'failed' ? t.danger : t.border

  // 1 头部行
  out += `<rect x="${x + 16}" y="${y}" width="72" height="2" rx="1" fill="url(#gBtn)"/>`
  out += statusDot(x + pad + 5, y + h + 6, state === 'running' ? 'resident' : state === 'stopped' ? 'stopped' : 'failed', t, 5)
  out += tx(x + pad + 18, y + h + 11, st.label, { size: 13, weight: 600, fill: t.text })
  out += tx(x + w - pad, y + h + 11, uptime, { size: 11.5, fill: t.text3, anchor: 'end' })
  h += 16 + S[3]

  // 2 指标行（三个小格）
  const cellW = (w - pad * 2 - S[3] * 2) / 3
  metrics.forEach(([num, label], i) => {
    const cx = x + pad + i * (cellW + S[3])
    out += rect(cx, y + h, cellW, 56, R.md, t.sunken)
    out += tx(cx + 12, y + h + 26, num, { size: 16, weight: 600, fill: 'url(#gHero)' })
    out += tx(cx + 12, y + h + 44, label, { size: 11.5, fill: t.text3 })
  })
  h += 56 + S[3]

  // 3 最近事件
  out += tx(x + pad, y + h + 11, '最近事件', { size: 12, weight: 600, fill: t.text2 })
  h += 18
  events.forEach(([time, text, tail]) => {
    out += tx(x + pad, y + h + 11, time, { size: 11.5, fill: t.text3, family: MONO })
    out += tx(x + pad + 42, y + h + 11, text, { size: 11.5, fill: t.text2 })
    if (tail) out += tx(x + w - pad, y + h + 11, tail, { size: 11.5, fill: t.text3, anchor: 'end' })
    h += 20
  })
  h += S[3] - 4

  // 4 底部按钮行（stopped 隐藏）
  if (state !== 'stopped') {
    out += rect(x + pad, y + h, 72, 32, R.md, 'none', t.danger, 1)
    out += txMid(x + pad + 36, y + h + 16, '停止', { size: 13, weight: 500, fill: t.danger, anchor: 'middle' })
    out += rect(x + pad + 84, y + h, 96, 32, R.md, 'none', t.borderStrong, 1)
    out += txMid(x + pad + 84 + 48, y + h + 16, '暂停上报', { size: 13, weight: 500, fill: t.text2, anchor: 'middle' })
    h += 32
  }

  h += pad
  const card = rect(x, y, w, h, R.md, t.card, stroke, 1)
  return { svg: card + out, h, w }
}

// ───────────────────────── 按钮 ─────────────────────────
function btn(x, y, label, t, { variant = 'primary', w = null, h = 32 } = {}) {
  const bw = w ?? Math.round(tw(label, 13) + 28)
  let out
  if (variant === 'primary') {
    out = rect(x, y, bw, h, R.md, t.primary)
    out += txMid(x + bw / 2, y + h / 2, label, { size: 13, weight: 500, fill: t.onPrimary, anchor: 'middle' })
  } else if (variant === 'danger') {
    out = rect(x, y, bw, h, R.md, 'none', t.danger, 1)
    out += txMid(x + bw / 2, y + h / 2, label, { size: 13, weight: 500, fill: t.danger, anchor: 'middle' })
  } else {
    out = rect(x, y, bw, h, R.md, 'none', t.borderStrong, 1)
    out += txMid(x + bw / 2, y + h / 2, label, { size: 13, weight: 500, fill: t.text2, anchor: 'middle' })
  }
  return { svg: out, w: bw }
}

// ───────────────────────── 画板容器 ─────────────────────────
function frame(name, body, t, { w = W, h = H, bg = null, layers = true, vignette = true, topLight = true } = {}) {
  const a = t.acc
  let pre = ''
  // 主区顶光：与侧栏顶光呼应，把视线往内容区引
  if (topLight) pre += `<rect x="${SIZE.sidebar}" y="0" width="${w - SIZE.sidebar}" height="160" fill="url(#gTop)"/>`
  // 暗角：收拢四周，让中心内容更聚焦
  if (vignette) pre += `<rect x="0" y="0" width="${w}" height="${h}" fill="url(#gVig)"/>`
  return (
    `<svg id="${esc(name)}" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}" xmlns="http://www.w3.org/2000/svg">` +
    defs(t) +
    `<rect x="0" y="0" width="${w}" height="${h}" fill="${bg || t.page}"/>` +
    (layers ? bgLayers(t, w, h) : '') +
    pre +
    body +
    `</svg>`
  )
}

/** 地址栏示意（屏 D / F） */
function urlBar(x, y, w, url, t) {
  const h = 30
  let out = rect(x, y, w, h, R.sm, t.sunken)
  out += txMid(x + 12, y + h / 2, url, { size: 12, fill: t.text3, family: MONO })
  return out
}

// ═════════════════════════ §2 屏 A — 路由入口（空态） ═════════════════════════
function screenA(t) {
  let out = sidebar(t, { active: 'route' })
  const cw = SIZE.chatMax
  const cx = SIZE.sidebar + (W - SIZE.sidebar - cw) / 2

  // 内容垂直居中
  const avatarD = 64
  const ringPad = 24
  const blockH = avatarD + ringPad * 2 + 12 + 20 + 8 + 31 + 10 + 22 + 32 + 86 + 12 + 20
  let y = Math.round((H - blockH) / 2)

  // 内容区 HUD 框（纯装饰）
  out += chatStage(cx - 36, 12, cw + 72, H - 24, t, { foot: 0 })

  // 路由头像 + 轨道环
  const acx = cx + cw / 2
  const acy = y + ringPad + avatarD / 2
  out += `<circle cx="${acx}" cy="${acy}" r="${avatarD / 2 + 22}" fill="none" stroke="${t.acc.edge[1]}" stroke-opacity="0.3" stroke-width="1"/>`
  out += `<circle cx="${acx}" cy="${acy}" r="${avatarD / 2 + 12}" fill="none" stroke="url(#gEdge)" stroke-opacity="0.6" stroke-width="1" stroke-dasharray="3 6"/>`
  out += `<circle cx="${acx + avatarD / 2 + 22}" cy="${acy}" r="3" fill="${t.acc.edge[0]}"/>`
  out += `<circle cx="${acx + avatarD / 2 + 22}" cy="${acy}" r="7" fill="${t.acc.edge[0]}" fill-opacity="0.22"/>`
  out += `<circle cx="${acx - avatarD / 2 - 12}" cy="${acy}" r="2.5" fill="${t.acc.edge[2]}"/>`
  out += avatar(acx, acy, avatarD / 2, t, I.route, { size: 28 })
  y += avatarD + ringPad + 12
  out += tx(cx + cw / 2, y + 14, '路由', { size: 14, weight: 600, fill: t.text, anchor: 'middle' })
  y += 20 + 8
  out += tx(cx + cw / 2, y + 24, '有什么要我做的？', { size: 24, weight: 600, fill: 'url(#gHero)', anchor: 'middle' })
  y += 31 + 10
  out += tx(cx + cw / 2, y + 16, '我来拆活、找人、盯着做完；做完给你一句话结论，细节去找对应的 Worker 看。', {
    size: 13.5,
    fill: t.text2,
    anchor: 'middle',
  })
  y += 22 + 32

  const ib = inputBox(cx, y, cw, t, { placeholder: '说你要做什么…', focus: true })
  out += ib.svg
  y += ib.h + 12
  out += tx(cx + cw / 2, y + 14, '不需要先建群或选项目 —— 没有现成的 Worker 我会自己建一个', {
    size: 11.5,
    fill: t.text3,
    anchor: 'middle',
  })

  return frame('A-路由入口', out, t)
}

// ═════════════════════════ §3 屏 B — 派活后 ═════════════════════════
function screenB(t) {
  let out = sidebar(t, { active: 'route' })
  const cw = SIZE.chatMax
  const cx = SIZE.sidebar + (W - SIZE.sidebar - cw) / 2
  const px = cx + 20
  const pw = cw - 40
  out += chatStage(cx - 24, 12, cw + 48, H - 24, t, { foot: 132 })

  let y = 24
  const m = bubbleMine(px, y, pw, ['登录接口加上限流，1分钟10次'], t)
  out += m.svg
  y += m.h + 20

  const r = bubbleTheirs(px, y, pw, ['派给『后端工程师』了，它正在做。'], t, { name: '路由' })
  out += r.svg
  y += r.h + S[3]
  const tl = taskLine(r.bx, y, r.bw, '登录接口加限流', 'running', t)
  out += tl.svg
  y += tl.h + 20

  const ib = inputBox(cx, H - 24 - 86, cw, t, { placeholder: '说点什么…', hint: '它在跑的时候你可以补一句，会转给它' })
  out += ib.svg

  return frame('B-派活后', out, t)
}

// ═════════════════════════ §4 屏 C — 完成（核心画面） ═════════════════════════
function screenC(t) {
  let out = sidebar(t, { active: 'route' })
  const cw = SIZE.chatMax
  const cx = SIZE.sidebar + (W - SIZE.sidebar - cw) / 2
  const px = cx + 20
  const pw = cw - 40
  out += chatStage(cx - 24, 12, cw + 48, H - 24, t, { foot: 132 })

  let y = 24
  const m = bubbleMine(px, y, pw, ['登录接口加上限流，1分钟10次'], t)
  out += m.svg
  y += m.h + 20

  // 路由：派活 + TaskLine
  const r1 = bubbleTheirs(px, y, pw, ['派给『后端工程师』了，它正在做。'], t, { name: '路由' })
  out += r1.svg
  y += r1.h + S[3]
  const tl = taskLine(r1.bx, y, r1.bw, '登录接口加限流', 'done', t, { statusText: '已完成' })
  out += tl.svg
  y += tl.h + 20

  // 路由：结论 + ReportCard + 验收按钮
  const r2 = bubbleTheirs(
    px,
    y,
    pw,
    ['做完了。登录接口现在每分钟最多 10 次，超了返 429。', '改了 2 个文件，测试全绿。'],
    t,
    { name: '路由' }
  )
  out += r2.svg
  y += r2.h + S[3]

  const rc = reportCard(r2.bx, y, t, {
    state: 'pending',
    name: '后端工程师',
    glyph: I.code,
    summary: [
      '改了 internal/auth/login.go：加了 per-IP 计数 + 滑动窗口',
      '新增 config/ratelimit.yaml，默认 10 次/分钟',
      '跑过 go test ./internal/auth/ → 12 passed',
    ],
    meta: '读了 4 个文件 · 改了 2 个 · 跑了测试 · 4 分钟',
  })
  out += rc.svg
  y += rc.h + S[3]

  const b1 = btn(r2.bx, y, '验收通过', t, { variant: 'primary' })
  out += b1.svg
  const b2 = btn(r2.bx + b1.w + S[2], y, '退回返工', t, { variant: 'secondary' })
  out += b2.svg

  const ib = inputBox(cx, H - 24 - 86, cw, t, {
    placeholder: '说点什么…',
    hint: '/accept /return /cancel · 也可以直接打字',
  })
  out += ib.svg

  return frame('C-完成', out, t)
}

// ═════════════════════════ §5 屏 D — Worker 详情页 ═════════════════════════
function screenD(t) {
  let out = sidebar(t, { active: 'roster' })

  // 主区放大到用满剩余宽度：左栏正文 + 右栏数据/工具调用
  const PX = SIZE.sidebar + 28
  const PW = W - PX - 28
  const GAP = 24
  const RW = 392
  const LW = PW - GAP - RW
  const RX = PX + LW + GAP

  out += hudFrame(PX - 20, 8, PW + 40, H - 16, t)
  out += urlBar(PX, 20, PW, '/workers/bot_backend', t)

  // ══════════ 左栏：Worker 自己的上下文 ══════════
  let y = 62

  // 1 头部
  out += avatar(PX + 24, y + 24, 24, t, I.code, { size: 24 })
  out += tx(PX + 60, y + 22, '后端工程师', { size: 18, weight: 600, fill: t.text })
  const sb = statusBadge(PX + 60 + tw('后端工程师', 18) + 12, y + 16, 'running', t, { bg: t.sunken, statusText: null })
  out += sb.svg
  out += tx(PX + 60, y + 42, '领域：服务端代码、接口、数据库迁移', { size: 11.5, fill: t.text3 })
  out += tx(PX + 60, y + 60, '项目：D:\\proj\\api', { size: 12, fill: t.text3, family: MONO })
  out += tx(PX + 60 + tw('项目：D:////proj////api', 12) + 16, y + 60, '切换项目 ▾', { size: 12, weight: 500, fill: t.primary })
  y += 74

  out += line(PX, y, PX + LW, y, t.border, 1)
  y += S[4]

  // 3 当前任务
  out += tx(PX, y + 12, '当前任务', { size: 13, weight: 600, fill: t.text })
  y += 20
  const tl = taskLine(PX, y, LW, '登录接口加限流', 'accept', t)
  out += tl.svg
  y += tl.h + S[4]

  // 4 报告正文卡
  const pad = 16
  let ry = y + pad
  const cardX = PX
  const cardW = LW
  const body = []
  body.push(tx(cardX + pad, ry + 14, '登录接口限流', { size: 16, weight: 600, fill: t.text }))
  ry += 26
  body.push(tx(cardX + pad, ry + 14, '给 /api/auth/login 加了按 IP 的滑动窗口限流，默认每分钟 10 次。', { size: 13.5, fill: t.text }))
  ry += 22
  body.push(tx(cardX + pad, ry + 14, '超过阈值时返回 429，并带上 Retry-After（秒）。', { size: 13.5, fill: t.text }))
  ry += 26

  body.push(tx(cardX + pad, ry + 12, '改动', { size: 13, weight: 600, fill: t.text }))
  ry += 22
  for (const l of ['internal/auth/login.go — per-IP 计数 + 滑动窗口', 'config/ratelimit.yaml — 默认 10 次/分钟']) {
    body.push(circle(cardX + pad + 3, ry + 8, 2, t.text3))
    body.push(tx(cardX + pad + 14, ry + 13, l, { size: 13.5, fill: t.text }))
    ry += 22
  }
  ry += 6

  body.push(tx(cardX + pad, ry + 12, '验证', { size: 13, weight: 600, fill: t.text }))
  ry += 22
  body.push(rect(cardX + pad, ry, cardW - pad * 2, 66, R.sm, t.sunken))
  body.push(tx(cardX + pad + 12, ry + 20, '$ go test ./internal/auth/', { size: 12, fill: t.text2, family: MONO }))
  body.push(tx(cardX + pad + 12, ry + 38, 'ok   bma/internal/auth   0.412s', { size: 12, fill: t.text2, family: MONO }))
  body.push(tx(cardX + pad + 12, ry + 54, '12 passed, 0 failed', { size: 12, fill: t.success, family: MONO }))
  ry += 66 + 12

  // 表格
  const colX = [cardX + pad, cardX + pad + 200, cardX + pad + 400]
  const rows = [
    ['配置项', '值', '说明'],
    ['limit', '10', '每分钟请求上限'],
    ['window', '60s', '滑动窗口长度'],
    ['scope', 'per-IP', '按来源 IP 计数'],
  ]
  rows.forEach((r, i) => {
    const rh = 26
    if (i === 0) body.push(rect(cardX + pad, ry, cardW - pad * 2, rh, 0, t.sunken))
    body.push(line(cardX + pad, ry + rh, cardX + cardW - pad, ry + rh, t.border, 1))
    r.forEach((cell, j) => {
      body.push(
        tx(colX[j] + (j === 0 ? 10 : 0), ry + 18, cell, {
          size: 12.5,
          weight: i === 0 ? 600 : 400,
          fill: i === 0 ? t.text2 : t.text,
          family: j > 0 && i > 0 ? MONO : FONT,
        })
      )
    })
    ry += rh
  })
  ry += 10

  // 过程折叠区（默认收起）
  body.push(line(cardX + pad, ry, cardX + cardW - pad, ry, t.border, 1))
  ry += 10
  body.push(icon(cardX + pad, ry, 14, I.chevRight, { stroke: t.text3, sw: 1.5 }))
  body.push(tx(cardX + pad + 20, ry + 12, '读了 3 个文件 · 改了 2 个 · 跑了 2 条命令 · 搜了 1 次', { size: 12.5, fill: t.text3 }))
  ry += 14

  const cardH = ry + pad - y
  out += rect(cardX, y, cardW, cardH, R.md, t.card, t.border, 1)
  out += body.join('')
  y += cardH + S[4]

  // 5 跟它说话
  out += tx(PX, y + 12, '跟它说话', { size: 13, weight: 600, fill: t.text })
  y += 20
  const ib = inputBox(PX, y, LW, t, { placeholder: '它正在跑：下一轮生效', hint: '补充说明会转给它，不打断当前任务' })
  out += ib.svg
  y += ib.h + S[4]

  // 6 历史任务
  out += tx(PX, y + 12, '历史任务', { size: 13, weight: 600, fill: t.text })
  y += 20
  const hist = [
    ['支付回调幂等处理', 'done', '已完成', '2 天前'],
    ['用户表加索引', 'done', '已完成', '5 天前'],
    ['接口文档补全', 'accept', '待验收', '昨天'],
  ]
  for (const [title, kind, stText, when] of hist) {
    out += rect(PX, y, LW, 30, R.sm, 'none')
    out += statusDot(PX + 8 + 4, y + 15, kind, t, 4)
    out += txMid(PX + 24, y + 15, title, { size: 13, fill: t.text2 })
    out += txMid(PX + LW - 80, y + 15, stText, { size: 11.5, fill: t.text3, anchor: 'end' })
    out += txMid(PX + LW - 8, y + 15, when, { size: 11.5, fill: t.text3, anchor: 'end' })
    y += 30
  }

  // ══════════ 右栏：之前的数据统计 + 工具调用 ══════════
  let sy = 62

  // ── 1 数据统计 ──
  out += tx(RX, sy + 12, '数据统计', { size: 13, weight: 600, fill: t.text })
  const segW = 46
  const segX = RX + RW - (segW * 3 + 4)
  out += rect(segX, sy, segW * 3 + 4, 22, R.sm, t.sunken)
  ;['近 7 天', '近 30 天', '全部'].forEach((s, i) => {
    const sx = segX + 2 + i * segW
    if (i === 1) out += rect(sx, sy + 2, segW, 18, R.sm - 1, t.card, t.border, 1, { raw: true })
    out += txMid(sx + segW / 2, sy + 11, s, {
      size: 11,
      weight: i === 1 ? 600 : 400,
      fill: i === 1 ? t.text : t.text3,
      anchor: 'middle',
    })
  })
  sy += 32

  const cellW = (RW - 12) / 2
  const cellH = 62
  const metrics = [
    ['42', '完成任务', '+6 较上周', t.success],
    ['6.4 分钟', '平均耗时', '−0.8 较上周', t.success],
    ['86%', '一次通过率', '+4% 较上周', t.success],
    ['1.28M', 'Token 消耗', '+12% 较上周', t.text3],
  ]
  metrics.forEach(([num, label, delta, dc], i) => {
    const cx = RX + (i % 2) * (cellW + 12)
    const cy = sy + Math.floor(i / 2) * (cellH + 10)
    out += rect(cx, cy, cellW, cellH, R.md, t.sunken)
    out += tx(cx + 12, cy + 27, num, { size: 18, weight: 600, fill: t.text })
    out += tx(cx + 12, cy + 46, label, { size: 11.5, fill: t.text3 })
    out += txMid(cx + cellW - 10, cy + 21, delta, { size: 10.5, fill: dc, anchor: 'end' })
  })
  sy += cellH * 2 + 10 + 16

  // ── 2 近 14 天任务量 ──
  const chartH = 132
  const ch = []
  ch.push(tx(RX + 12, sy + 23, '近 14 天任务量', { size: 12, weight: 600, fill: t.text2 }))
  ch.push(tx(RX + RW - 12, sy + 23, '共 77 次', { size: 11.5, fill: t.text3, anchor: 'end' }))
  const data = [3, 5, 2, 6, 4, 7, 5, 8, 6, 4, 7, 9, 5, 6]
  const maxD = Math.max(...data)
  const barBottom = sy + chartH - 24
  const barMaxH = barBottom - (sy + 36)
  const stepX = (RW - 24) / data.length
  const barW = 16
  data.forEach((v, i) => {
    const bh = Math.round((v / maxD) * barMaxH)
    const bx = RX + 12 + i * stepX + (stepX - barW) / 2
    const isLast = i === data.length - 1
    ch.push(rect(bx, barBottom - bh, barW, bh, 3, isLast ? 'url(#gBtn)' : t.borderStrong, null, 1, { raw: true }))
  })
  ch.push(line(RX + 12, barBottom, RX + RW - 12, barBottom, t.border, 1))
  ch.push(tx(RX + 12, barBottom + 15, '11/22', { size: 10.5, fill: t.text3 }))
  ch.push(tx(RX + RW - 12, barBottom + 15, '12/05', { size: 10.5, fill: t.text3, anchor: 'end' }))
  out += rect(RX, sy, RW, chartH, R.md, t.card, t.border, 1)
  out += ch.join('')
  sy += chartH + 16

  // ── 3 工具调用（本任务明细）──
  out += tx(RX, sy + 12, '工具调用', { size: 13, weight: 600, fill: t.text })
  out += tx(RX + RW, sy + 12, '本任务 8 次 · 累计 1,284 次', { size: 11.5, fill: t.text3, anchor: 'end' })
  sy += 30
  const calls = [
    ['Read', 'internal/auth/login.go', '1.2s'],
    ['Read', 'internal/auth/middleware.go', '0.6s'],
    ['Grep', '"rate" in **/*.go', '0.4s'],
    ['Read', 'config/ratelimit.yaml', '0.3s'],
    ['Edit', 'login.go  +48 −6', '2.1s'],
    ['Edit', 'ratelimit.yaml  +12', '0.8s'],
    ['Bash', 'go test ./internal/auth/', '0.41s'],
    ['Bash', 'go vet ./...', '1.9s'],
  ]
  const rowH = 33
  calls.forEach(([tool, summary, dur], i) => {
    const cy = sy + i * rowH
    out += rect(RX, cy + 6, 50, 19, R.sm, t.sunken, null, 1, { raw: true })
    out += txMid(RX + 25, cy + 15.5, tool, { size: 10.5, fill: t.primary, family: MONO, anchor: 'middle', weight: 500 })
    out += txMid(RX + 60, cy + 15.5, summary, { size: 11.5, fill: t.text2, family: MONO })
    out += txMid(RX + RW - 4, cy + 15.5, dur, { size: 11, fill: t.text3, anchor: 'end' })
    if (i < calls.length - 1) out += line(RX, cy + rowH, RX + RW, cy + rowH, t.border, 1)
  })
  sy += calls.length * rowH + 16

  // ── 4 工具调用分布（累计）──
  out += tx(RX, sy + 12, '工具调用分布', { size: 12, weight: 600, fill: t.text2 })
  out += tx(RX + RW, sy + 12, '累计', { size: 11, fill: t.text3, anchor: 'end' })
  sy += 20
  const dist = [
    ['Read', 512],
    ['Edit', 268],
    ['Bash', 194],
    ['Grep', 186],
    ['Write', 124],
  ]
  const maxN = dist[0][1]
  const barMaxW = RW - 60 - 48
  dist.forEach(([tool, n], i) => {
    const cy = sy + i * 25
    out += txMid(RX, cy + 12.5, tool, { size: 11.5, fill: t.text2, family: MONO })
    out += rect(RX + 60, cy + 8, barMaxW, 9, 4.5, t.sunken, null, 1, { raw: true })
    out += rect(RX + 60, cy + 8, Math.round((n / maxN) * barMaxW), 9, 4.5, 'url(#gBtn)', null, 1, { raw: true })
    out += txMid(RX + RW - 4, cy + 12.5, String(n), { size: 11.5, fill: t.text2, anchor: 'end' })
  })
  sy += dist.length * 25 + 12

  out += tx(RX + RW, sy + 12, '查看全部 1,284 次调用 ›', { size: 12, weight: 500, fill: t.primary, anchor: 'end' })

  return frame('D-Worker详情', out, t)
}

// ═════════════════════════ §6 屏 E — 协作群 ═════════════════════════
function screenE(t) {
  let out = sidebar(t, { active: 'groups' })
  const mw = SIZE.chatMax
  const mx = SIZE.sidebar + (W - SIZE.sidebar - mw) / 2

  // 顶部标题栏（高 48）
  const hx = SIZE.sidebar
  out += `<rect x="${hx}" y="0" width="${W - hx}" height="${SIZE.header}" fill="url(#gSide)"/>`
  out += `<rect x="${hx}" y="0" width="${W - hx}" height="${SIZE.header}" fill="url(#gSheen)"/>`
  out += `<line x1="${hx}" y1="${SIZE.header}" x2="${W}" y2="${SIZE.header}" stroke="url(#gEdge)" stroke-opacity="0.55" stroke-width="1"/>`
  out += icon(hx + 20, 16, 16, I.chat, { stroke: t.primary, sw: 1.5 })
  out += txMid(hx + 44, 24, '协作群：登录限流 + 前端提示', { size: 14, weight: 600, fill: t.text })
  out += statusDot(W - 96, 24, 'discussing', t, 4)
  out += txMid(W - 60, 24, '3 人', { size: 12, fill: t.text3, anchor: 'end' })
  out += icon(W - 44, 16, 16, I.more, { stroke: t.text2, sw: 1.5 })

  const px = mx + 20
  const pw = mw - 40
  let y = SIZE.header + 20
  out += chatStage(mx - 24, SIZE.header + 12, mw + 48, H - SIZE.header - 24, t, { foot: 132 })

  const r0 = bubbleTheirs(px, y, pw, ['拉了这个群：登录接口要改，前端要跟着改提示。'], t, { name: '路由' })
  out += r0.svg
  y += r0.h + 20

  const r1 = bubbleTheirs(
    px,
    y,
    pw,
    ['限流逻辑写完了，接口返回 429 + Retry-After。@前端工程师 你按这个字段做提示'],
    t,
    { name: '后端工程师', glyph: I.code, tag: '进度 60%', tagColor: t.info }
  )
  out += r1.svg
  y += r1.h + 20

  const r2 = bubbleTheirs(px, y, pw, ['429 的 toast 文案我来写，Retry-After 取秒数。'], t, {
    name: '前端工程师',
    glyph: I.panel,
    tag: '收到',
    tagColor: t.text2,
  })
  out += r2.svg
  y += r2.h + 20

  const r3 = bubbleTheirs(px, y, pw, ['登录接口限流已上线，测试全绿。'], t, {
    name: '后端工程师',
    glyph: I.code,
    tag: '✓ 完成',
    tagColor: t.success,
  })
  out += r3.svg
  y += r3.h + 20

  const r4 = bubbleTheirs(px, y, pw, ['登录页已加限流提示，联调通过。'], t, {
    name: '前端工程师',
    glyph: I.panel,
    tag: '✓ 完成',
    tagColor: t.success,
  })
  out += r4.svg
  y += r4.h + 20

  const r5 = bubbleTheirs(px, y, pw, ['两边都做完了，联调通过。'], t, { name: '路由' })
  out += r5.svg
  y += r5.h + S[3]

  const rc = reportCard(r5.bx, y, t, {
    state: 'done',
    name: '后端工程师',
    glyph: I.code,
    summary: ['登录接口限流已上线，返回 429 + Retry-After', '前端登录页已加限流提示，联调通过'],
    meta: '2 个 Worker · 改了 4 个文件 · 跑了测试 · 26 分钟',
  })
  out += rc.svg

  const ib = inputBox(mx, H - 24 - 86, mw, t, { placeholder: '插一句话，会转给群里的 Worker', hint: '你插的话会作为补充说明注入' })
  out += ib.svg

  return frame('E-协作群', out, t)
}

// ═════════════════════════ §7 屏 F — 常驻任务 ═════════════════════════
function screenF(t) {
  let out = sidebar(t, { active: 'roster' })
  const mw = 880
  const mx = SIZE.sidebar + (W - SIZE.sidebar - mw) / 2
  out += hudFrame(mx - 28, 8, mw + 56, H - 16, t)

  out += urlBar(mx, 20, mw, '/workers/bot_watch?task=tk_xxx', t)

  let y = 66
  out += avatar(mx + 24, y + 24, 24, t, I.eye, { size: 24 })
  out += tx(mx + 60, y + 22, '微信群监听', { size: 18, weight: 600, fill: t.text })
  const sb = statusBadge(mx + 60 + tw('微信群监听', 18) + 12, y + 16, 'resident', t, { bg: t.sunken })
  out += sb.svg
  out += tx(mx + 60, y + 44, '领域：消息监听与上报 · 项目：无工作目录', { size: 11.5, fill: t.text3 })
  y += 64

  // 2 说明卡：显式说明「无工作目录」
  out += rect(mx, y, mw, 40, R.md, t.sunken)
  out += icon(mx + 12, y + 12, 16, I.folder, { stroke: t.text3, sw: 1.5 })
  out += txMid(mx + 36, y + 20, '这个任务不需要工作目录 —— 它只监听，不写文件。', { size: 11.5, fill: t.text2 })
  y += 40 + S[5]

  // 3 ResidentPanel
  const rp = residentPanel(mx, y, t, {
    state: 'running',
    uptime: '已运行 3 小时 12 分',
    metrics: [
      ['12', '捕获'],
      ['3', '上报'],
      ['0', '出错'],
    ],
    events: [
      ['14:02', '捕获一条：群成员 A 发了「…」', '上报'],
      ['13:47', '捕获一条：群成员 B 发了「…」', '未上报'],
      ['13:31', '捕获一条：群成员 A 发了「…」', '上报'],
      ['13:05', '捕获一条：群成员 C 发了「…」', '未上报'],
      ['12:40', '捕获一条：群成员 A 发了「…」', '上报'],
    ],
  })
  out += rp.svg
  y += rp.h + S[5]

  // 4 跟它说话
  out += tx(mx, y + 12, '跟它说话', { size: 13, weight: 600, fill: t.text })
  y += 22
  const ib = inputBox(mx, y, mw, t, { placeholder: '调整监听范围或上报口径…', hint: '下一轮生效，不影响正在进行的监听' })
  out += ib.svg
  y += ib.h + S[5]

  // 5 上报记录
  out += tx(mx, y + 12, '上报记录', { size: 13, weight: 600, fill: t.text })
  out += tx(mx + mw, y + 12, '路由转达给用户的那几句', { size: 11.5, fill: t.text3, anchor: 'end' })
  y += 22
  const reports = [
    ['14:02', '「群成员 A 提到了接口限流的报错，我已记录。」'],
    ['13:31', '「有人问限流阈值是多少，我答了 10 次/分钟。」'],
    ['12:40', '「群里开始讨论登录限流，我已切到观察模式。」'],
  ]
  for (const [time, text] of reports) {
    out += rect(mx, y, mw, 34, R.sm, 'none')
    out += txMid(mx + 12, y + 17, time, { size: 11.5, fill: t.text3, family: MONO })
    out += txMid(mx + 56, y + 17, text, { size: 13, fill: t.text2 })
    y += 34
  }

  return frame('F-常驻任务', out, t)
}

// ═════════════════════════ §0 变量集规范页 ═════════════════════════
function tokensPage() {
  const t = TOKENS.dark
  const d = TOKENS.light
  const w = 1440
  const h = 1250
  let out = ''
  let y = 48

  out += tx(64, y, 'bma-tokens · 变量集', { size: 24, weight: 600, fill: 'url(#gHero)' })
  y += 28
  out += tx(64, y, 'AI-Native UI + 科幻时尚：全息面板（渐变描边 + 外发光）、极光底纹、细网格、霓虹状态点、图标全用 SVG 线性 1.5px 描边', {
    size: 13,
    fill: t.text2,
  })
  y += 44

  // 颜色
  out += tx(64, y, '颜色（Light / Dark）', { size: 14, weight: 600, fill: t.text })
  y += 24
  const colorRows = [
    ['color/primary', 'primary'],
    ['color/primary-hover', 'primaryHover'],
    ['color/primary-soft', 'primarySoft'],
    ['color/page', 'page'],
    ['color/card', 'card'],
    ['color/sunken', 'sunken'],
    ['color/border', 'border'],
    ['color/border-strong', 'borderStrong'],
    ['color/text', 'text'],
    ['color/text-2', 'text2'],
    ['color/text-3', 'text3'],
    ['color/success', 'success'],
    ['color/warning', 'warning'],
    ['color/danger', 'danger'],
    ['color/info', 'info'],
    ['color/muted', 'muted'],
    ['color/hover', 'hover'],
  ]
  const colW = 320
  const rowH = 44
  colorRows.forEach(([name, key], i) => {
    const col = i % 4
    const row = Math.floor(i / 4)
    const x = 64 + col * colW
    const yy = y + row * rowH
    out += rect(x, yy, 32, 32, R.sm, t[key], t.border, 1, { raw: true })
    out += tx(x + 44, yy + 13, name, { size: 12.5, weight: 500, fill: t.text, family: MONO })
    out += tx(x + 44, yy + 28, `${t[key]}  /  ${d[key]}`, { size: 11, fill: t.text3, family: MONO })
  })
  y += Math.ceil(colorRows.length / 4) * rowH + 28

  // 数字
  out += tx(64, y, '数字', { size: 14, weight: 600, fill: t.text })
  y += 24
  const numCols = [
    ['radius', [['sm', R.sm], ['md', R.md], ['lg', R.lg], ['pill', R.pill]]],
    ['space', [['1', S[1]], ['2', S[2]], ['3', S[3]], ['4', S[4]], ['5', S[5]], ['6', S[6]]]],
    [
      'size',
      [
        ['sidebar', SIZE.sidebar],
        ['header', SIZE.header],
        ['avatar', SIZE.avatar],
        ['drawer', SIZE.drawer],
        ['chat-max', SIZE.chatMax],
      ],
    ],
  ]
  numCols.forEach(([title, items], ci) => {
    const x = 64 + ci * 440
    out += tx(x, y, title, { size: 12, weight: 600, fill: t.text2, family: MONO })
    items.forEach(([k, v], i) => {
      const yy = y + 22 + i * 22
      out += tx(x, yy + 11, `${title}/${k}`, { size: 12, fill: t.text2, family: MONO })
      out += tx(x + 200, yy + 11, String(v), { size: 12, weight: 600, fill: t.text, family: MONO })
    })
  })
  y += 22 + 6 * 22 + 28

  // 文字样式
  out += tx(64, y, '文字样式', { size: 14, weight: 600, fill: t.text })
  y += 28
  const styles = [
    ['body/13.5', 'Inter + PingFang SC · 13.5px · lh 1.65 · regular · color/text', 13.5, 400, FONT],
    ['title/14', '14px · lh 1.4 · semibold · color/text', 14, 600, FONT],
    ['hero/24', '24px · lh 1.3 · semibold · color/text', 24, 600, FONT],
    ['caption/11.5', '11.5px · lh 1.7 · regular · color/text-3', 11.5, 400, FONT],
    ['mono/12', 'JetBrains Mono · 12px · color/text-2', 12, 400, MONO],
  ]
  styles.forEach(([name, desc, size, weight, fam], i) => {
    const yy = y + i * 58
    out += tx(64, yy + 16, name, { size: 12, weight: 600, fill: t.text2, family: MONO })
    out += tx(240, yy + 16, desc, { size: 12, fill: t.text3 })
    out += tx(240, yy + 38, '登录接口现在每分钟最多 10 次，超了返 429。', {
      size,
      weight,
      fill: name.startsWith('caption') ? t.text3 : name.startsWith('mono') ? t.text2 : t.text,
      family: fam,
    })
  })

  return frame('00-变量集', out, t, { w, h, vignette: false, topLight: false })
}

// ═════════════════════════ §1 组件页 ═════════════════════════
function componentsPage() {
  const t = TOKENS.dark
  const w = 1440
  const h = 1960
  let out = ''
  let y = 48

  const H2 = (x, yy, s) => tx(x, yy, s, { size: 14, weight: 600, fill: t.text })
  const CAP = (x, yy, s) => tx(x, yy, s, { size: 11.5, fill: t.text3 })

  out += tx(64, y, '组件', { size: 24, weight: 600, fill: 'url(#gHero)' })
  y += 44

  // ── Bubble 三变体
  out += H2(64, y, 'Bubble · 气泡')
  out += CAP(64, y + 18, '最大宽 680 · 气泡间距 12 · 回合间距 20')
  y += 36
  const b1 = bubbleMine(64, y, 560, ['登录接口加上限流，1分钟10次'], t)
  out += b1.svg
  out += CAP(64 + 560, y + 16, 'side=mine')
  y += b1.h + 12
  const b2 = bubbleTheirs(64, y, 560, ['派给『后端工程师』了，它正在做。'], t, { name: '路由' })
  out += b2.svg
  out += CAP(64 + 560, y + 16, 'side=theirs')
  y += b2.h + 12
  const b3 = bubbleSystem(64, y, 560, '路由新建了 Worker「后端工程师」', t)
  out += b3.svg
  out += CAP(64 + 560, y + 16, 'side=system')
  y += b3.h + 32

  // ── NavItem / Chip / 状态点（右侧列）
  const rx = 780
  out += H2(rx, 112, 'NavItem')
  out += CAP(rx, 130, '高 34 · 圆角 sm · 间距 8 · 内边距 0/8')
  out += navItem(rx, 144, 216, '路由', I.route, t, true)
  out += CAP(rx + 232, 164, 'active')
  out += navItem(rx, 186, 216, '花名册', I.users, t, false)
  out += CAP(rx + 232, 206, 'default')

  out += H2(rx, 254, 'Chip · 选项芯片')
  out += CAP(rx, 272, '高 28 · 圆角 pill · 描边 1px')
  const chip = (x, yy, label, sel) => {
    const cw = Math.round(tw(label, 12.5) + 24)
    out += rect(x, yy, cw, 28, R.pill, sel ? t.primarySoft : t.card, sel ? t.primary : t.border, 1)
    out += txMid(x + 12, yy + 14, label, { size: 12.5, fill: sel ? t.primary : t.text2 })
    return cw
  }
  let cxp = rx
  cxp += chip(cxp, 286, '一次性', true) + 8
  cxp += chip(cxp, 286, '常驻', false) + 8
  chip(cxp, 286, '全部', false)

  out += H2(rx, 350, '状态点 · 三重编码')
  out += CAP(rx, 368, '颜色 + 文字 + 点形状，禁止只靠颜色')
  let sy = 386
  Object.keys(STATUS).forEach((k, i) => {
    const col = i % 2
    const row = Math.floor(i / 2)
    const x = rx + col * 220
    const yy = sy + row * 26
    out += statusDot(x + 5, yy, k, t, 4)
    out += tx(x + 18, yy + 4, STATUS[k].label, { size: 12, fill: t.text2 })
  })
  sy += 5 * 26 + 16
  out += CAP(rx, sy, '动效：hover 120ms · 状态切换 200ms · 抽屉 250ms · 呼吸动画在 prefers-reduced-motion 下关闭')

  y = Math.max(y, sy + 40)

  // ── InputBox
  out += H2(64, y, 'InputBox · 输入区')
  out += CAP(64, y + 18, '圆角 md · 描边 1px · 填充 sunken · 内边距 8/12 · focus 描边换 primary')
  y += 36
  const ib1 = inputBox(64, y, 560, t, { placeholder: '说你要做什么…', hint: '它在跑的时候你可以补一句，会转给它' })
  out += ib1.svg
  out += CAP(64 + 580, y + 44, 'default')
  y += ib1.h + 12
  const ib2 = inputBox(64, y, 560, t, { placeholder: '说你要做什么…', hint: '它在跑的时候你可以补一句，会转给它', focus: true })
  out += ib2.svg
  out += CAP(64 + 580, y + 44, 'focus')
  y += ib2.h + 32

  // ── ReportCard 四态
  out += H2(64, y, 'ReportCard · 跳转卡（核心组件）')
  out += CAP(64, y + 18, '宽 440 · 间距 8 · 内边距 12 · 圆角 md · 整卡可点 · 卡上不出现 ticket_id / bot_id / 文件路径全文')
  y += 36
  const rcStates = [
    ['running', 'state=running', { state: 'running', meta: '正在读 internal/auth/login.go…', headerRight: '正在做…' }],
    [
      'pending',
      'state=pending',
      {
        state: 'pending',
        summary: [
          '改了 internal/auth/login.go：加了 per-IP 计数 + 滑动窗口',
          '新增 config/ratelimit.yaml，默认 10 次/分钟',
          '跑过 go test ./internal/auth/ → 12 passed',
        ],
        meta: '读了 4 个文件 · 改了 2 个 · 跑了测试 · 4 分钟',
      },
    ],
    [
      'done',
      'state=done',
      {
        state: 'done',
        summary: ['登录接口限流已上线，返回 429 + Retry-After', '前端登录页已加限流提示，联调通过'],
        meta: '2 个 Worker · 改了 4 个文件 · 跑了测试 · 26 分钟',
      },
    ],
    [
      'failed',
      'state=failed',
      {
        state: 'failed',
        summary: ['go test ./internal/auth/ 失败：2 个用例挂了', '限流阈值读到旧配置，未生效'],
        meta: '读了 3 个文件 · 改了 1 个 · 跑了测试 · 6 分钟',
      },
    ],
  ]
  let rcx = 64
  let rcy = y
  rcStates.forEach(([, label, opts], i) => {
    const col = i % 2
    const row = Math.floor(i / 2)
    const x = 64 + col * 500
    const yy = y + row * 200
    const rc = reportCard(x, yy, t, { name: '后端工程师', glyph: I.code, ...opts })
    out += rc.svg
    out += CAP(x, yy + rc.h + 18, label)
    if (col === 1) rcy = yy + rc.h + 34
  })
  y = rcy + 20

  // ── TaskLine
  out += H2(64, y, 'TaskLine · 任务小字行')
  out += CAP(64, y + 18, '高 28 · 间距 8 · 内边距 0/8 · 圆角 sm · 整行可点（点开任务详情抽屉）· 不是大卡')
  y += 36
  const t1 = taskLine(64, y, 440, '登录接口加限流', 'running', t)
  out += t1.svg
  y += t1.h + 8
  const t2 = taskLine(64, y, 440, '支付回调幂等处理', 'accept', t)
  out += t2.svg
  y += t2.h + 8
  const t3 = taskLine(64, y, 440, '微信群监听', 'resident', t)
  out += t3.svg
  y += t3.h + 32

  // ── WorkerRow
  out += H2(64, y, 'WorkerRow · 花名册行')
  out += CAP(64, y + 18, '高 56 · 内边距 8/12 · 圆角 sm · 间距 12 · hover 底色 color/hover')
  y += 36
  out += workerRow(64, y, 560, t, {
    name: '后端工程师',
    domain: '服务端代码、接口、数据库迁移',
    glyph: I.code,
    statusKind: 'running',
    statusText: '在忙 2 件',
    projects: '3 个项目',
  })
  y += 56 + 8
  out += workerRow(64, y, 560, t, {
    name: '前端工程师',
    domain: '界面实现、交互、样式',
    glyph: I.panel,
    statusKind: 'ready',
    statusText: '空闲',
    projects: '2 个项目',
  })
  y += 56 + 8
  out += workerRow(64, y, 560, t, {
    name: '微信群监听',
    domain: '消息监听与上报',
    glyph: I.eye,
    statusKind: 'resident',
    statusText: '常驻运行中',
    projects: '无工作目录',
  })
  y += 56 + 32

  // ── ResidentPanel 四态
  out += H2(64, y, 'ResidentPanel · 常驻任务面板')
  out += CAP(64, y + 18, '宽 440 · 间距 12 · 内边距 16 · 圆角 md · 「停止」是 danger 次按钮（停止是显式动作，不能是主按钮）')
  y += 36
  const rpStates = [
    ['running', { state: 'running', uptime: '已运行 3 小时 12 分' }],
    ['paused', { state: 'paused', uptime: '已运行 5 小时 40 分' }],
    ['stopped', { state: 'stopped', uptime: '已停止于 14:20' }],
    ['failed', { state: 'failed', uptime: '出错于 13:58' }],
  ]
  const metrics = [
    ['12', '捕获'],
    ['3', '上报'],
    ['0', '出错'],
  ]
  const events = [
    ['14:02', '捕获一条：群成员 A 发了「…」', '上报'],
    ['13:47', '捕获一条：群成员 B 发了「…」', '未上报'],
    ['13:31', '捕获一条：群成员 A 发了「…」', '上报'],
  ]
  let rpy = y
  rpStates.forEach(([label, opts], i) => {
    const col = i % 2
    const row = Math.floor(i / 2)
    const x = 64 + col * 500
    const yy = y + row * 300
    const rp = residentPanel(x, yy, t, { metrics, events, ...opts })
    out += rp.svg
    out += CAP(x, yy + rp.h + 18, `state=${label}`)
    if (col === 1) rpy = yy + rp.h + 34
  })

  return frame('01-组件', out, t, { w, h, vignette: false, topLight: false })
}

// ═════════════════════════ 输出 ═════════════════════════
import { makePages2 } from './pages2.mjs'

const SCREENS = [
  ['A-路由入口', screenA],
  ['B-派活后', screenB],
  ['C-完成', screenC],
  ['D-Worker详情', screenD],
  ['E-协作群', screenE],
  ['F-常驻任务', screenF],
]

// 第二批：侧栏其余 16 个导航项（G–V）
const kit = {
  W, H, R, S, FONT, MONO, I, STATUS,
  rect, line, circle, tx, txMid, tw, icon, avatar,
  statusDot, statusBadge, sidebar, hudFrame, frame, btn, urlBar, taskLine, workerRow,
}
const PAGES2 = makePages2(kit)

const files = []
files.push(['00-变量集.svg', tokensPage()])
files.push(['01-组件.svg', componentsPage()])
for (const [name, fn] of SCREENS) {
  files.push([`${name}.svg`, fn(TOKENS.light)])
}
for (const [name, fn] of SCREENS) {
  files.push([`${name}.dark.svg`, fn(TOKENS.dark)])
}
for (const p of PAGES2) {
  files.push([`${p.name}.svg`, p.fn(TOKENS.light).svg])
}
for (const p of PAGES2) {
  files.push([`${p.name}.dark.svg`, p.fn(TOKENS.dark).svg])
}

for (const [name, svg] of files) {
  fs.writeFileSync(path.join(OUT, name), svg, 'utf8')
}

// 预览页（本地核对用）
const preview =
  `<!DOCTYPE html><html><head><meta charset="utf-8"><title>SuperAgent 界面预览</title>
<style>body{margin:0;padding:32px;background:#E6E8EB;font:13px/1.5 Inter,sans-serif}
h2{margin:28px 0 10px;font-size:15px}
.g{display:flex;flex-wrap:wrap;gap:20px}
.s{background:#fff;box-shadow:0 1px 3px rgba(16,24,40,.12)}
.s svg{display:block}</style></head><body>` +
  files
    .map(([name, svg]) => `<h2>${esc(name)}</h2><div class="g"><div class="s">${svg}</div></div>`)
    .join('') +
  `</body></html>`
fs.writeFileSync(path.join(OUT, 'preview.html'), preview, 'utf8')

console.log('生成完成：')
for (const [name, svg] of files) console.log('  ' + name + '  ' + (svg.length / 1024).toFixed(1) + ' KB')
