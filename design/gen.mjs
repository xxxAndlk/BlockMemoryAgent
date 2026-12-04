// 设计稿生成器 —— 产出可导入 Figma 的 SVG 画板。
//
// 用法：node design/gen.mjs   → design/out/*.svg
//
// 方向「纸感工作台」：暖白纸底 + 墨色文字 + 深色侧栏形成对比，
// 单一强调色改用紫→珊瑚渐变（此前两版被否：微信式 IM、克制灰阶靛蓝）。
// 文字一律用 <text>，导入 Figma 后保持可编辑，不会被拍平成图片。

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const OUT = path.join(path.dirname(fileURLToPath(import.meta.url)), 'out')

// ───────────────────────── 设计 token ─────────────────────────
const C = {
  paper: '#FBF8F4',
  card: '#FFFFFF',
  ink: '#17161A',
  ink2: '#5B5764',
  ink3: '#9A95A3',
  line: '#E9E4DC',
  lineSoft: '#F2EDE6',
  // 侧栏：深色，和暖白内容区拉开对比
  side: '#15131B',
  sideLine: '#282533',
  sideText: '#B9B4C4',
  sideDim: '#6E6880',
  // 强调色
  accent: '#6C4DFF',
  accentSoft: '#F1EEFF',
  coral: '#FF6B4A',
  success: '#17A673',
  successSoft: '#E7F6EF',
  warning: '#E0900B',
  warningSoft: '#FDF3E0',
  danger: '#E5484D',
  dangerSoft: '#FDECEC',
  info: '#2E7FE8',
  infoSoft: '#EAF2FD',
}

const FONT = "Inter, 'PingFang SC', 'Microsoft YaHei', 'Noto Sans SC', sans-serif"
const MONO = "'JetBrains Mono', 'SF Mono', Consolas, monospace"

// ───────────────────────── 基础绘制 ─────────────────────────
const esc = (s) => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')

/** 圆角矩形。shadow=true 挂一层极淡投影。 */
function rect(x, y, w, h, r = 0, fill = 'none', stroke = null, sw = 1, extra = '') {
  const s = stroke ? ` stroke="${stroke}" stroke-width="${sw}"` : ''
  return `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${r}" fill="${fill}"${s}${extra}/>`
}

function shadowRect(x, y, w, h, r, fill, stroke = null, sw = 1) {
  return (
    `<rect x="${x}" y="${y + 1}" width="${w}" height="${h}" rx="${r}" fill="#3A2E12" opacity=".05"/>` +
    `<rect x="${x}" y="${y + 3}" width="${w}" height="${h}" rx="${r}" fill="#3A2E12" opacity=".035"/>` +
    rect(x, y, w, h, r, fill, stroke, sw)
  )
}

/** 文字。anchor: start | middle | end。返回带字号的 text 节点，导入 Figma 后可编辑。 */
function text(x, y, s, { size = 13, weight = 400, fill = C.ink, anchor = 'start', family = FONT, spacing = 0, opacity = 1 } = {}) {
  const ls = spacing ? ` letter-spacing="${spacing}"` : ''
  const op = opacity !== 1 ? ` opacity="${opacity}"` : ''
  return `<text x="${x}" y="${y}" font-family="${family}" font-size="${size}" font-weight="${weight}" fill="${fill}" text-anchor="${anchor}"${ls}${op}>${esc(s)}</text>`
}

/** 胶囊标签 */
function pill(x, y, label, { bg = C.accentSoft, fg = C.accent, size = 11, padX = 9, h = 22, weight = 500, dot = null } = {}) {
  const w = Math.round(label.length * size * 0.96 + padX * 2 + (dot ? 12 : 0))
  let out = rect(x, y, w, h, h / 2, bg)
  let tx = x + padX
  if (dot) {
    out += `<circle cx="${x + padX + 3}" cy="${y + h / 2}" r="3" fill="${dot}"/>`
    tx += 12
  }
  out += text(tx, y + h / 2 + size * 0.36, label, { size, weight, fill: fg })
  return { svg: out, w }
}

function circle(cx, cy, r, fill, stroke = null, sw = 1) {
  const s = stroke ? ` stroke="${stroke}" stroke-width="${sw}"` : ''
  return `<circle cx="${cx}" cy="${cy}" r="${r}" fill="${fill}"${s}/>`
}

/** 线性图标（stroke 风格，24 网格缩放到 size） */
function icon(x, y, size, d, { stroke = C.ink2, sw = 1.8, fill = 'none' } = {}) {
  const k = size / 24
  return `<g transform="translate(${x} ${y}) scale(${k})" fill="${fill}" stroke="${stroke}" stroke-width="${sw}" stroke-linecap="round" stroke-linejoin="round">${d}</g>`
}

// 常用图标路径（24×24 网格）
const I = {
  home: '<path d="M4 11.5 12 4.5l8 7V19a1 1 0 0 1-1 1h-4.5v-5h-5v5H5a1 1 0 0 1-1-1z"/>',
  chat: '<path d="M4 6a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-6l-4.5 4v-4H6a2 2 0 0 1-2-2z"/>',
  users: '<circle cx="9" cy="8" r="3.2"/><path d="M3 19c.4-3.2 2.8-5 6-5s5.6 1.8 6 5"/><path d="M16 5.3a3.2 3.2 0 0 1 0 5.4M17.5 14.3c1.9.7 3.1 2.3 3.5 4.7"/>',
  ticket: '<path d="M4 8.5V6a1.5 1.5 0 0 1 1.5-1.5h13A1.5 1.5 0 0 1 20 6v2.5a2 2 0 0 0 0 4V15a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 15v-2.5a2 2 0 0 0 0-4z"/><path d="M14 5v11" stroke-dasharray="2 2.4"/>',
  folder: '<path d="M3.5 7.5A1.5 1.5 0 0 1 5 6h3.8l1.8 2.2H19a1.5 1.5 0 0 1 1.5 1.5v7.8A1.5 1.5 0 0 1 19 19H5a1.5 1.5 0 0 1-1.5-1.5z"/>',
  brain: '<path d="M9.5 5a2.5 2.5 0 0 0-2.4 3.2A2.6 2.6 0 0 0 5 10.6a2.6 2.6 0 0 0 1.3 2.3A2.6 2.6 0 0 0 9 17.6a2.4 2.4 0 0 0 2.4-2.4V7.3A2.3 2.3 0 0 0 9.5 5z"/><path d="M14.5 5a2.5 2.5 0 0 1 2.4 3.2 2.6 2.6 0 0 1 2.1 2.4 2.6 2.6 0 0 1-1.3 2.3 2.6 2.6 0 0 1-2.7 4.7 2.4 2.4 0 0 1-2.4-2.4"/>',
  spark: '<path d="M12 3.5 13.9 9l5.6 2-5.6 2-1.9 5.5L10.1 13 4.5 11l5.6-2z"/>',
  plug: '<path d="M9 4v5M15 4v5M6.5 9h11v3a5.5 5.5 0 0 1-11 0zM12 17.5V21"/>',
  clock: '<circle cx="12" cy="12" r="8"/><path d="M12 7.5V12l3 2"/>',
  flow: '<rect x="3.5" y="4.5" width="6" height="5" rx="1.4"/><rect x="14.5" y="14.5" width="6" height="5" rx="1.4"/><path d="M9.5 7h2.5a2 2 0 0 1 2 2v2a2 2 0 0 0 2 2"/>',
  settings: '<circle cx="12" cy="12" r="2.8"/><path d="M12 3.5v2.2M12 18.3v2.2M3.5 12h2.2M18.3 12h2.2M6 6l1.6 1.6M16.4 16.4 18 18M18 6l-1.6 1.6M7.6 16.4 6 18"/>',
  search: '<circle cx="11" cy="11" r="6.2"/><path d="M15.8 15.8 20 20"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  send: '<path d="M4.5 12 20 4.5l-3.5 15-4.8-5.2z"/><path d="M11.7 14.3 20 4.5"/>',
  bell: '<path d="M6 16V11a6 6 0 0 1 12 0v5l1.6 2H4.4z"/><path d="M10 20.5a2 2 0 0 0 4 0"/>',
  sun: '<circle cx="12" cy="12" r="3.6"/><path d="M12 3v2.2M12 18.8V21M3 12h2.2M18.8 12H21M5.6 5.6l1.6 1.6M16.8 16.8l1.6 1.6M18.4 5.6l-1.6 1.6M7.2 16.8l-1.6 1.6"/>',
  moon: '<path d="M19.5 14.2A8 8 0 0 1 9.8 4.5a8 8 0 1 0 9.7 9.7z"/>',
  play: '<path d="M7 4.8v14.4l12-7.2z"/>',
  check: '<path d="M5 12.5 9.5 17 19 7.5"/>',
  more: '<circle cx="5.5" cy="12" r="1.3" fill="currentColor"/><circle cx="12" cy="12" r="1.3" fill="currentColor"/><circle cx="18.5" cy="12" r="1.3" fill="currentColor"/>',
  panel: '<rect x="3.5" y="4.5" width="17" height="15" rx="2"/><path d="M15 4.5v15"/>',
  doc: '<path d="M7 3.5h7l4.5 4.5v11A1.5 1.5 0 0 1 17 20.5H7A1.5 1.5 0 0 1 5.5 19V5A1.5 1.5 0 0 1 7 3.5z"/><path d="M14 3.5V8h4.5"/>',
  arrow: '<path d="M5 12h14M13 6.5 18.5 12 13 17.5"/>',
  refresh: '<path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><path d="M19.6 4v4.2h-4.2"/>',
  trash: '<path d="M4.5 7h15M9.5 7V5a1 1 0 0 1 1-1h3a1 1 0 0 1 1 1v2M6.5 7l.8 11.5a1.5 1.5 0 0 0 1.5 1.4h6.4a1.5 1.5 0 0 0 1.5-1.4L17.5 7"/>',
  filter: '<path d="M4 6h16M7 12h10M10 18h4"/>',
}

// ───────────────────────── Bot 形象 ─────────────────────────
// 与 web/src/components/botAvatars.ts 保持一致，64×64 画布。
const GLYPH = {
  scout: { bg: '#12A3A3', body: '<circle cx="27" cy="27" r="12.5" fill="none" stroke="#fff" stroke-width="5.5"/><path d="M36.5 36.5 L48 48" stroke="#fff" stroke-width="6.5" stroke-linecap="round"/><path d="M21 25 A6.5 6.5 0 0 1 27 19.5" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round"/>' },
  light: { bg: '#F2A81D', body: '<path d="M37 9 L17 35 H29.5 L25 55 L47 27 H34 Z" fill="#fff" stroke="#fff" stroke-width="2.5" stroke-linejoin="round"/>' },
  code: { bg: '#5B6CFF', body: '<path d="M22 21 L11.5 32 L22 43" fill="none" stroke="#fff" stroke-width="5.5" stroke-linecap="round" stroke-linejoin="round"/><path d="M42 21 L52.5 32 L42 43" fill="none" stroke="#fff" stroke-width="5.5" stroke-linecap="round" stroke-linejoin="round"/><path d="M35.5 17 L28.5 47" stroke="#fff" stroke-width="5" stroke-linecap="round"/>' },
  ui: { bg: '#E0528C', body: '<rect x="11.5" y="14" width="41" height="36" rx="5.5" fill="none" stroke="#fff" stroke-width="4.5"/><path d="M11.5 25 H52.5" stroke="#fff" stroke-width="4"/><rect x="18" y="30.5" width="12" height="13.5" rx="2.5" fill="#fff"/><rect x="34.5" y="30.5" width="12" height="5" rx="2.5" fill="#fff" opacity=".7"/><rect x="34.5" y="39" width="12" height="5" rx="2.5" fill="#fff" opacity=".7"/>' },
  prompt: { bg: '#8B5CF6', body: '<path d="M20 14 H44 A6.5 6.5 0 0 1 50.5 20.5 V37 A6.5 6.5 0 0 1 44 43.5 H33 L22.5 53 V43.5 H20 A6.5 6.5 0 0 1 13.5 37 V20.5 A6.5 6.5 0 0 1 20 14 Z" fill="#fff"/><circle cx="24" cy="28.5" r="3" fill="currentColor"/><circle cx="32" cy="28.5" r="3" fill="currentColor"/><circle cx="40" cy="28.5" r="3" fill="currentColor"/>' },
  review: { bg: '#2E9E5B', body: '<circle cx="32" cy="32" r="19.5" fill="none" stroke="#fff" stroke-width="5"/><path d="M21.5 32.5 L28.5 39.5 L42.5 25" fill="none" stroke="#fff" stroke-width="5.5" stroke-linecap="round" stroke-linejoin="round"/>' },
  test: { bg: '#EC6A3A', body: '<path d="M24.5 11 V27.5 L14 46.5 A4.5 4.5 0 0 0 18 53.5 H46 A4.5 4.5 0 0 0 50 46.5 L39.5 27.5 V11" fill="none" stroke="#fff" stroke-width="4.5" stroke-linejoin="round"/><path d="M19.5 11 H44.5" stroke="#fff" stroke-width="4.5" stroke-linecap="round"/><path d="M20.5 37.5 H43.5 L47.5 45.5 A2.5 2.5 0 0 1 45.3 49 H18.7 A2.5 2.5 0 0 1 16.5 45.5 Z" fill="#fff"/>' },
  doc: { bg: '#3B82F6', body: '<path d="M18.5 9 H36.5 L49.5 22 V50.5 A4.5 4.5 0 0 1 45 55 H18.5 A4.5 4.5 0 0 1 14 50.5 V13.5 A4.5 4.5 0 0 1 18.5 9 Z" fill="#fff"/><path d="M36.5 9 L49.5 22 H40 A3.5 3.5 0 0 1 36.5 18.5 Z" fill="currentColor"/><path d="M21.5 31 H42.5 M21.5 38.5 H42.5 M21.5 46 H34" stroke="currentColor" stroke-width="3.5" stroke-linecap="round"/>' },
}

let _gid = 0
/** Bot 头像。shape: round | square */
function avatar(x, y, size, key, { shape = 'round', ring = null } = {}) {
  const g = GLYPH[key]
  const k = size / 64
  const clip = `av${_gid++}`
  const r = shape === 'round' ? size / 2 : Math.max(4, size * 0.24)
  let out = `<clipPath id="${clip}"><rect x="${x}" y="${y}" width="${size}" height="${size}" rx="${r}"/></clipPath>`
  if (ring) out += `<rect x="${x - 2}" y="${y - 2}" width="${size + 4}" height="${size + 4}" rx="${r + 2}" fill="none" stroke="${ring}" stroke-width="2"/>`
  out += `<g clip-path="url(#${clip})"><g transform="translate(${x} ${y}) scale(${k})"><rect width="64" height="64" fill="${g.bg}"/><g color="${g.bg}">${g.body}</g></g></g>`
  return out
}

/** 群头像：2×2 九宫格拼贴 */
function groupAvatar(x, y, size, keys) {
  const gap = Math.max(1, size * 0.04)
  const cell = (size - gap) / 2
  const clip = `ga${_gid++}`
  const r = Math.max(4, size * 0.24)
  let out = `<clipPath id="${clip}"><rect x="${x}" y="${y}" width="${size}" height="${size}" rx="${r}"/></clipPath><g clip-path="url(#${clip})">`
  keys.slice(0, 4).forEach((k, i) => {
    const cx = x + (i % 2) * (cell + gap)
    const cy = y + Math.floor(i / 2) * (cell + gap)
    out += avatar(cx, cy, cell, k, { shape: 'square' })
  })
  return out + '</g>'
}

// ───────────────────────── 外壳 ─────────────────────────
const W = 1440
const H = 900
const SIDE = 252
const TOP = 60

function defs() {
  return `<defs>
    <linearGradient id="gAccent" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#6C4DFF"/><stop offset="100%" stop-color="#FF6B4A"/>
    </linearGradient>
    <linearGradient id="gAccentSoft" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#F1EEFF"/><stop offset="100%" stop-color="#FFEEE8"/>
    </linearGradient>
    <linearGradient id="gSide" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#191622"/><stop offset="100%" stop-color="#121018"/>
    </linearGradient>
  </defs>`
}

const NAV = [
  { group: '工作台', items: [
    { k: 'home', label: '首页', id: 'dashboard' },
    { k: 'chat', label: '群聊', id: 'groups', badge: '3' },
    { k: 'users', label: '花名册', id: 'bots' },
    { k: 'ticket', label: '工单', id: 'tickets', badge: '5' },
    { k: 'folder', label: '工作目录', id: 'projects' },
  ]},
  { group: '能力', items: [
    { k: 'brain', label: '记忆中心', id: 'memory' },
    { k: 'spark', label: '技能库', id: 'skills' },
    { k: 'plug', label: '插件', id: 'plugins' },
  ]},
  { group: '自动化', items: [
    { k: 'clock', label: '定时任务', id: 'schedules' },
    { k: 'flow', label: '流程编排', id: 'orchestration' },
  ]},
]

function sidebar(active) {
  let o = rect(0, 0, SIDE, H, 0, 'url(#gSide)')
  // 品牌
  o += rect(24, 20, 30, 30, 9, 'url(#gAccent)')
  o += `<path d="M39 27.5v15M32.5 35h13" stroke="#fff" stroke-width="2.6" stroke-linecap="round" opacity=".95"/>`
  o += text(64, 34, 'BlockMemory', { size: 15, weight: 700, fill: '#fff', spacing: -0.2 })
  o += text(64, 48, 'Agent 工作台', { size: 10, weight: 400, fill: C.sideDim })

  // 人格卡
  o += rect(16, 70, SIDE - 32, 52, 12, '#211E2B', C.sideLine, 1)
  o += avatar(26, 80, 32, 'prompt')
  o += text(66, 92, '默认人格', { size: 12, weight: 600, fill: '#EDEAF4' })
  o += text(66, 107, 'SuperAgent · 在线', { size: 10, fill: C.sideDim })
  o += circle(SIDE - 36, 96, 3.5, '#3DD68C')

  let y = 148
  for (const g of NAV) {
    o += text(24, y, g.group, { size: 10, weight: 600, fill: C.sideDim, spacing: 0.6 })
    y += 12
    for (const it of g.items) {
      const on = it.id === active
      const h = 36
      if (on) {
        o += rect(12, y, SIDE - 24, h, 10, 'rgba(255,255,255,.075)')
        o += rect(12, y + 8, 3, h - 16, 1.5, 'url(#gAccent)')
      }
      const col = on ? '#FFFFFF' : C.sideText
      o += icon(26, y + 9, 18, I[it.k], { stroke: col, sw: on ? 2 : 1.7 })
      o += text(54, y + 23, it.label, { size: 13, weight: on ? 600 : 400, fill: col })
      if (it.badge) {
        const bw = it.badge.length > 1 ? 20 : 17
        o += rect(SIDE - 24 - bw, y + 9, bw, 18, 9, on ? 'url(#gAccent)' : '#2E2A3A')
        o += text(SIDE - 24 - bw / 2, y + 22, it.badge, { size: 10, weight: 600, fill: on ? '#fff' : C.sideText, anchor: 'middle' })
      }
      y += h + 2
    }
    y += 14
  }

  // 底部主题切换
  o += rect(16, H - 52, SIDE - 32, 36, 10, '#1E1B27', C.sideLine, 1)
  o += icon(28, H - 43, 17, I.sun, { stroke: '#fff', sw: 1.8 })
  o += icon(SIDE - 45, H - 43, 17, I.moon, { stroke: C.sideDim, sw: 1.8 })
  o += rect(48, H - 41, SIDE - 96, 14, 7, '#2B2736')
  o += circle(55, H - 34, 5, 'url(#gAccent)')
  return o
}

function topbar(title, crumb, right = '') {
  let o = rect(SIDE, 0, W - SIDE, TOP, 0, C.paper)
  o += rect(SIDE, TOP - 1, W - SIDE, 1, 0, C.line)
  o += text(SIDE + 32, 37, title, { size: 19, weight: 700, fill: C.ink, spacing: -0.3 })
  const tw = title.length * 19 * 0.98
  o += text(SIDE + 32 + tw + 14, 37, crumb, { size: 12, fill: C.ink3 })
  o += right
  return o
}

/** 顶栏右侧通用动作：搜索框 + 通知 + 新建 */
function topActions(x) {
  let o = rect(x, 15, 220, 30, 9, C.card, C.line, 1)
  o += icon(x + 10, 21, 17, I.search, { stroke: C.ink3, sw: 1.7 })
  o += text(x + 34, 35, '搜索会话、Bot、工单…', { size: 12, fill: C.ink3 })
  o += rect(x + 236, 15, 30, 30, 9, C.card, C.line, 1)
  o += icon(x + 242, 21, 17, I.bell, { stroke: C.ink2, sw: 1.7 })
  o += circle(x + 259, 19, 3.5, C.coral)
  o += rect(x + 274, 15, 86, 30, 9, 'url(#gAccent)')
  o += icon(x + 284, 21, 17, I.plus, { stroke: '#fff', sw: 2.2 })
  o += text(x + 304, 35, '新建会话', { size: 12, weight: 600, fill: '#fff' })
  return o
}

function frame(name, body, { w = W, h = H } = {}) {
  return `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}">
<title>${esc(name)}</title>
${defs()}
<rect width="${w}" height="${h}" fill="${C.paper}"/>
${body}
</svg>`
}

// ═════════════════════════ 页面 1：首页 ═════════════════════════
function dashboard() {
  const x0 = SIDE + 32
  let o = sidebar('dashboard')
  o += topbar('首页', '今天 · 3 个会话在跑', topActions(W - 32 - 360))

  // ── 指挥区：一句目标 → 直接开跑 ──
  const cy = TOP + 24
  o += shadowRect(x0, cy, 760, 148, 16, C.card, C.line, 1)
  o += rect(x0, cy, 760, 148, 16, 'url(#gAccentSoft)', null, 1, ' opacity=".5"')
  o += rect(x0, cy, 760, 148, 16, 'none', C.line, 1)
  o += text(x0 + 22, cy + 32, '今天想让 Agent 做什么？', { size: 14, weight: 600, fill: C.ink })
  o += text(x0 + 22, cy + 50, '一句话说清目标，总管会自己拆单、派工、验收。', { size: 11.5, fill: C.ink2 })
  // 输入框
  o += rect(x0 + 22, cy + 64, 560, 62, 11, C.card, C.line, 1)
  o += text(x0 + 38, cy + 88, '分析 gin 项目的架构，生成设计文档并补齐单元测试', { size: 13, fill: C.ink2 })
  o += rect(x0 + 38, cy + 96, 1.5, 17, 1, C.accent)
  // 目录选择 + 开跑
  o += rect(x0 + 594, cy + 64, 144, 62, 11, C.card, C.line, 1)
  o += icon(x0 + 606, cy + 74, 16, I.folder, { stroke: C.ink3, sw: 1.7 })
  o += text(x0 + 606, cy + 104, '默认目录', { size: 11, fill: C.ink2 })
  o += text(x0 + 606, cy + 117, 'D:\\WebData\\…', { size: 9.5, fill: C.ink3, family: MONO })
  o += rect(x0 + 22, cy + 134, 108, 0, 0, 'none')

  // ── 指标条 ──
  const my = cy + 168
  const metrics = [
    { label: '会话总数', value: '128', sub: '运行中 3 · 待澄清 2', tone: C.accent },
    { label: '完成率', value: '91%', sub: '已完成 116 / 128', tone: C.success },
    { label: '近 12 小时调用', value: '2,417', sub: 'LLM 请求次数', tone: C.info },
    { label: '近 12 小时 Token', value: '3.2M', sub: '输入 + 输出', tone: C.coral },
  ]
  const mw = (760 - 3 * 12) / 4
  metrics.forEach((m, i) => {
    const mx = x0 + i * (mw + 12)
    o += shadowRect(mx, my, mw, 84, 13, C.card, C.line, 1)
    o += rect(mx + 16, my + 18, 3, 14, 1.5, m.tone)
    o += text(mx + 26, my + 30, m.label, { size: 11, fill: C.ink2 })
    o += text(mx + 16, my + 60, m.value, { size: 25, weight: 700, fill: C.ink, spacing: -0.6 })
    o += text(mx + 16, my + 76, m.sub, { size: 10, fill: C.ink3 })
  })

  // ── 会话列表 ──
  const ly = my + 108
  o += shadowRect(x0, ly, 760, 452, 16, C.card, C.line, 1)
  o += text(x0 + 22, ly + 32, '会话', { size: 14, weight: 600, fill: C.ink })
  // 分段器
  const segs = [['全部', '128', true], ['运行中', '3'], ['待澄清', '2'], ['已完成', '116'], ['失败', '7']]
  let sx = x0 + 78
  segs.forEach(([l, n, on]) => {
    const w = Math.round(l.length * 12 + n.length * 7 + 30)
    if (on) o += rect(sx, ly + 18, w, 26, 13, C.ink)
    o += text(sx + 11, ly + 35, l, { size: 11.5, weight: on ? 600 : 400, fill: on ? '#fff' : C.ink2 })
    o += text(sx + 11 + l.length * 12 + 5, ly + 35, n, { size: 11, weight: 500, fill: on ? 'rgba(255,255,255,.6)' : C.ink3 })
    sx += w + 4
  })
  o += icon(x0 + 704, ly + 22, 17, I.filter, { stroke: C.ink3, sw: 1.7 })
  o += icon(x0 + 728, ly + 22, 17, I.refresh, { stroke: C.ink3, sw: 1.7 })
  o += rect(x0 + 1, ly + 56, 758, 1, 0, C.lineSoft)

  const rows = [
    { title: '分析 gin 项目架构并生成设计文档', status: '运行中', tone: C.accent, soft: C.accentSoft, dir: 'D:\\WebData\\github\\gin', time: '12 分钟前', dur: '已跑 4 分 12 秒', running: true, glyphs: ['scout', 'code', 'doc'] },
    { title: '把群聊页改造成三栏 IM 布局', status: '待澄清', tone: C.warning, soft: C.warningSoft, dir: 'D:\\WebData\\github\\BlockMemoryAgent', time: '1 小时前', dur: '等你答复 2 个问题', glyphs: ['ui', 'code'] },
    { title: '给 8 个预置 Bot 画一套形象', status: '已完成', tone: C.success, soft: C.successSoft, dir: 'D:\\WebData\\github\\BlockMemoryAgent', time: '3 小时前', dur: '耗时 18 分 40 秒', glyphs: ['ui', 'prompt', 'review'] },
    { title: '写一份 SuperAgent 模式的技术方案', status: '已完成', tone: C.success, soft: C.successSoft, dir: 'D:\\WebData\\github\\BlockMemoryAgent', time: '昨天', dur: '耗时 42 分 05 秒', glyphs: ['doc', 'prompt'] },
    { title: '压测会话并发上限到 8', status: '失败', tone: C.danger, soft: C.dangerSoft, dir: 'D:\\WebData\\github\\BlockMemoryAgent', time: '昨天', dur: '第 3 次尝试仍超时', glyphs: ['test', 'light'] },
    { title: '整理记忆中心的历史沉淀', status: '已完成', tone: C.success, soft: C.successSoft, dir: '默认目录', time: '2 天前', dur: '耗时 9 分 17 秒', glyphs: ['doc', 'scout'] },
  ]
  let ry = ly + 57
  rows.forEach((r, i) => {
    if (i === 0) o += rect(x0 + 1, ry, 758, 62, 0, '#FBFAFE')
    if (i > 0) o += rect(x0 + 22, ry, 716, 1, 0, C.lineSoft)
    // 头像组：叠压排布，标题从头像组右缘 +12px 起
    r.glyphs.forEach((g, gi) => {
      o += avatar(x0 + 22 + gi * 20, ry + 16, 30, g, { ring: C.card })
    })
    const tx = x0 + 22 + (r.glyphs.length - 1) * 20 + 30 + 12
    o += text(tx, ry + 28, r.title, { size: 13, weight: 600, fill: C.ink })
    o += icon(tx, ry + 35, 13, I.folder, { stroke: C.ink3, sw: 1.8 })
    o += text(tx + 18, ry + 46, r.dir, { size: 10.5, fill: C.ink3, family: MONO })
    o += text(x0 + 22 + 420, ry + 46, r.time, { size: 10.5, fill: C.ink3 })
    // 状态胶囊
    const p = pill(x0 + 536, ry + 20, r.status, { bg: r.soft, fg: r.tone, dot: r.tone, size: 11, h: 22 })
    o += p.svg
    o += text(x0 + 736, ry + 35, r.dur, { size: 10.5, fill: r.running ? C.accent : C.ink3, anchor: 'end', weight: r.running ? 600 : 400 })
    ry += 62
  })
  // 分页
  o += rect(x0 + 22, ry + 8, 716, 1, 0, C.lineSoft)
  o += text(x0 + 22, ry + 36, '共 128 条会话', { size: 11, fill: C.ink3 })
  for (let i = 0; i < 5; i++) {
    const px = x0 + 636 + i * 24
    const on = i === 0
    o += rect(px, ry + 22, 20, 20, 6, on ? C.ink : 'none', on ? null : C.line, 1)
    o += text(px + 10, ry + 36, String(i + 1), { size: 10.5, weight: on ? 600 : 400, fill: on ? '#fff' : C.ink2, anchor: 'middle' })
  }

  // ── 右栏 ──
  const rx = x0 + 784
  const rw = W - 32 - rx
  // Token 趋势
  o += shadowRect(rx, cy, rw, 244, 16, C.card, C.line, 1)
  o += text(rx + 22, cy + 34, 'Token 消耗', { size: 14, weight: 600, fill: C.ink })
  o += text(rx + 22, cy + 51, '最近 12 小时', { size: 11, fill: C.ink3 })
  const pr = pill(rx + rw - 96, cy + 22, '+12.4%', { bg: C.successSoft, fg: C.success, size: 10.5, h: 20 })
  o += pr.svg
  // 面积图
  const gx = rx + 22
  const gy = cy + 74
  const gw = rw - 44
  const gh = 128
  const pts = [0.22, 0.18, 0.26, 0.34, 0.3, 0.42, 0.38, 0.52, 0.47, 0.61, 0.58, 0.72, 0.66, 0.84]
  const coords = pts.map((p, i) => [gx + (i * gw) / (pts.length - 1), gy + gh - p * gh])
  const line = coords.map(([x, y], i) => `${i ? 'L' : 'M'}${x.toFixed(1)} ${y.toFixed(1)}`).join(' ')
  const area = `${line} L${gx + gw} ${gy + gh} L${gx} ${gy + gh} Z`
  for (let i = 0; i <= 3; i++) {
    const yy = gy + (gh / 3) * i
    o += rect(gx, yy, gw, 1, 0, C.lineSoft)
  }
  o += `<path d="${area}" fill="url(#gAccent)" opacity=".12"/>`
  o += `<path d="${line}" fill="none" stroke="url(#gAccent)" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/>`
  const [lx, ly2] = coords[coords.length - 1]
  o += circle(lx, ly2, 4.5, '#fff', C.coral, 2.4)
  o += text(gx, gy + gh + 18, '00:00', { size: 9.5, fill: C.ink3 })
  o += text(gx + gw / 2, gy + gh + 18, '06:00', { size: 9.5, fill: C.ink3, anchor: 'middle' })
  o += text(gx + gw, gy + gh + 18, '现在', { size: 9.5, fill: C.ink3, anchor: 'end' })

  // 最近活动
  const ay = cy + 264
  o += shadowRect(rx, ay, rw, 356, 16, C.card, C.line, 1)
  o += text(rx + 22, ay + 34, '最近活动', { size: 14, weight: 600, fill: C.ink })
  o += text(rx + rw - 22, ay + 34, '全部', { size: 11, fill: C.accent, anchor: 'end', weight: 500 })
  o += rect(rx + 1, ay + 54, rw - 2, 1, 0, C.lineSoft)
  const acts = [
    { who: '代码助手', what: '完成子任务「补齐单元测试」', time: '2 分钟前', tone: C.success, k: 'code' },
    { who: '侦察兵', what: '提交摸底报告，标记 3 处风险', time: '9 分钟前', tone: C.accent, k: 'scout' },
    { who: '总管', what: '向你提了 2 个澄清问题', time: '1 小时前', tone: C.warning, k: 'prompt' },
    { who: '代码评审', what: '驳回 1 个改动，要求补错误处理', time: '2 小时前', tone: C.danger, k: 'review' },
    { who: '文档助手', what: '生成《gin 架构设计》初稿', time: '3 小时前', tone: C.info, k: 'doc' },
    { who: '测试助手', what: '跑完 42 个用例，2 个失败', time: '5 小时前', tone: C.coral, k: 'test' },
  ]
  let ayy = ay + 74
  acts.forEach((a, i) => {
    if (i > 0) o += rect(rx + 58, ayy - 8, rw - 80, 1, 0, C.lineSoft)
    o += avatar(rx + 22, ayy, 28, a.k)
    o += text(rx + 58, ayy + 12, a.who, { size: 12, weight: 600, fill: C.ink })
    o += text(rx + 58, ayy + 27, a.what, { size: 11, fill: C.ink2 })
    o += circle(rx + 58, ayy - 3, 0, 'none')
    o += text(rx + rw - 22, ayy + 12, a.time, { size: 10, fill: C.ink3, anchor: 'end' })
    ayy += 46
  })

  return frame('首页 · Dashboard', o)
}

// ═════════════════════════ 页面 2：群聊 ═════════════════════════
function groups() {
  let o = sidebar('groups')
  o += topbar('群聊', '把 Bot 拉进群，对总管说要做什么', topActions(W - 32 - 360))

  const y0 = TOP + 24
  const h = H - y0 - 28
  const lw = 292
  const rx0 = SIDE + 32

  // ── 左：群列表 ──
  o += shadowRect(rx0, y0, lw, h, 16, C.card, C.line, 1)
  o += text(rx0 + 20, y0 + 33, '我的群', { size: 14, weight: 600, fill: C.ink })
  o += rect(rx0 + lw - 44, y0 + 18, 28, 28, 8, 'url(#gAccent)')
  o += icon(rx0 + lw - 37, y0 + 25, 16, I.plus, { stroke: '#fff', sw: 2.2 })
  o += rect(rx0 + 16, y0 + 56, lw - 32, 32, 9, C.paper, C.line, 1)
  o += icon(rx0 + 27, y0 + 64, 16, I.search, { stroke: C.ink3, sw: 1.7 })
  o += text(rx0 + 50, y0 + 76, '搜索群', { size: 12, fill: C.ink3 })

  const gs = [
    { name: 'BlockMemory 改造', keys: ['ui', 'code', 'prompt', 'doc'], last: '总管：已拆成 4 张工单', time: '刚刚', on: true, unread: 0, live: true },
    { name: 'gin 架构分析', keys: ['scout', 'code', 'review'], last: '侦察兵：摸底完成，3 处风险', time: '12 分钟前', unread: 2 },
    { name: '前端视觉重设计', keys: ['ui', 'prompt', 'review', 'test'], last: '界面助手：新版走查截图', time: '1 小时前', unread: 0 },
    { name: '压测专项', keys: ['test', 'light'], last: '测试助手：2 个用例失败', time: '昨天', unread: 5 },
    { name: '文档沉淀', keys: ['doc', 'scout'], last: '文档助手：已归档到记忆中心', time: '2 天前', unread: 0 },
    { name: '旧版维护', keys: ['code', 'review'], last: '已归档', time: '3 天前', unread: 0, archived: true },
  ]
  let gy = y0 + 100
  gs.forEach((g) => {
    const rh = 68
    if (g.on) {
      o += rect(rx0 + 8, gy, lw - 16, rh, 12, C.accentSoft)
      o += rect(rx0 + 8, gy + 14, 3, rh - 28, 1.5, 'url(#gAccent)')
    }
    o += groupAvatar(rx0 + 20, gy + 12, 44, g.keys)
    if (g.live) o += circle(rx0 + 60, gy + 52, 5, C.success, C.card, 2)
    o += text(rx0 + 76, gy + 28, g.name, { size: 13, weight: g.on ? 700 : 600, fill: g.archived ? C.ink3 : C.ink })
    o += text(rx0 + lw - 20, gy + 27, g.time, { size: 10, fill: C.ink3, anchor: 'end' })
    o += text(rx0 + 76, gy + 46, g.last, { size: 11, fill: g.on ? C.ink2 : C.ink3 })
    if (g.unread) {
      o += rect(rx0 + lw - 38, gy + 37, 18, 18, 9, C.coral)
      o += text(rx0 + lw - 29, gy + 50, String(g.unread), { size: 10, weight: 600, fill: '#fff', anchor: 'middle' })
    }
    gy += rh + 2
  })
  o += rect(rx0 + 1, y0 + h - 42, lw - 2, 1, 0, C.lineSoft)
  o += text(rx0 + 20, y0 + h - 17, '6 个群 · 1 个已归档', { size: 11, fill: C.ink3 })

  // ── 中：聊天 ──
  const cx = rx0 + lw + 16
  const cw = W - 32 - cx - 312 - 16
  o += shadowRect(cx, y0, cw, h, 16, C.card, C.line, 1)
  // 头
  o += groupAvatar(cx + 20, y0 + 14, 36, ['ui', 'code', 'prompt', 'doc'])
  o += text(cx + 66, y0 + 30, 'BlockMemory 改造', { size: 14, weight: 700, fill: C.ink })
  o += circle(cx + 70, y0 + 44, 3, C.success)
  o += text(cx + 78, y0 + 48, '总管在忙 · 4 人 · D:\\WebData\\github\\BlockMemoryAgent', { size: 10.5, fill: C.ink3 })
  o += rect(cx + cw - 74, y0 + 18, 28, 28, 8, C.paper, C.line, 1)
  o += icon(cx + cw - 67, y0 + 25, 16, I.panel, { stroke: C.ink2, sw: 1.7 })
  o += rect(cx + cw - 40, y0 + 18, 28, 28, 8, C.paper, C.line, 1)
  o += icon(cx + cw - 33, y0 + 25, 16, I.more, { stroke: C.ink2, sw: 1.7 })
  o += rect(cx + 1, y0 + 64, cw - 2, 1, 0, C.lineSoft)

  // 消息流
  let my = y0 + 84
  // 系统提示
  o += rect(cx + cw / 2 - 96, my, 192, 24, 12, C.paper)
  o += text(cx + cw / 2, my + 16, '总管已把目标拆成 4 张工单', { size: 10.5, fill: C.ink3, anchor: 'middle' })
  my += 40

  // 用户消息（右）
  o += text(cx + cw - 24, my + 4, '你 · 刚刚', { size: 10, fill: C.ink3, anchor: 'end' })
  const ubw = 330
  o += rect(cx + cw - 24 - ubw, my + 12, ubw, 44, 14, 'url(#gAccent)')
  o += text(cx + cw - 24 - ubw + 16, my + 32, '把群聊页改成三栏 IM 布局，右侧能看群信息', { size: 12.5, fill: '#fff' })
  o += text(cx + cw - 24 - ubw + 16, my + 48, '，工单卡片直接发群里。', { size: 12.5, fill: '#fff' })
  my += 72

  // 总管回复（左）
  o += avatar(cx + 20, my, 34, 'prompt')
  o += text(cx + 64, my + 10, '总管', { size: 11.5, weight: 600, fill: C.ink })
  o += text(cx + 100, my + 10, '提示词评审', { size: 10.5, fill: C.ink3 })
  const bw = 400
  o += rect(cx + 64, my + 20, bw, 62, 14, C.paper, C.line, 1)
  o += text(cx + 80, my + 42, '收到。已拆成 4 张工单，界面助手先出布局，', { size: 12.5, fill: C.ink })
  o += text(cx + 80, my + 60, '代码助手随后改实现，评审和测试兜底。', { size: 12.5, fill: C.ink })
  my += 100

  // 工单卡
  o += avatar(cx + 20, my, 34, 'ui')
  o += text(cx + 64, my + 10, '界面助手', { size: 11.5, weight: 600, fill: C.ink })
  o += text(cx + 118, my + 10, '已开单 · 进行中', { size: 10.5, fill: C.accent })
  const tw = 440
  o += shadowRect(cx + 64, my + 20, tw, 96, 14, C.card, C.line, 1)
  o += rect(cx + 64, my + 20, 4, 96, 2, 'url(#gAccent)')
  o += text(cx + 84, my + 44, 'T-0142 · 群聊三栏 IM 布局改造', { size: 13, weight: 600, fill: C.ink })
  o += text(cx + 84, my + 62, '左群列表 / 中聊天 / 右群信息，工单卡内联可操作', { size: 11, fill: C.ink2 })
  o += rect(cx + 84, my + 76, 92, 24, 12, C.accentSoft)
  o += text(cx + 130, my + 92, '查看工单', { size: 11, weight: 600, fill: C.accent, anchor: 'middle' })
  o += text(cx + tw + 64 - 18, my + 92, '第 1 次尝试 · 12.4k tokens', { size: 10.5, fill: C.ink3, anchor: 'end' })
  my += 134

  // 澄清卡
  o += avatar(cx + 20, my, 34, 'prompt')
  o += text(cx + 64, my + 10, '总管', { size: 11.5, weight: 600, fill: C.ink })
  o += text(cx + 100, my + 10, '等你答复', { size: 10.5, fill: C.warning })
  o += rect(cx + 64, my + 20, 440, 118, 14, C.warningSoft, '#F3D9A6', 1)
  o += text(cx + 82, my + 44, '群信息面板默认展开还是收起？', { size: 13, weight: 600, fill: C.ink })
  const opts = ['默认展开', '默认收起', '记住上次']
  let ox = cx + 82
  opts.forEach((op, i) => {
    const w = op.length * 12 + 26
    const on = i === 0
    o += rect(ox, my + 58, w, 28, 14, on ? C.warning : C.card, on ? null : '#EFCF98', 1)
    o += text(ox + w / 2, my + 76, op, { size: 11.5, weight: on ? 600 : 400, fill: on ? '#fff' : C.ink2, anchor: 'middle' })
    ox += w + 8
  })
  o += rect(cx + 82, my + 96, 300, 30, 9, C.card, '#EFCF98', 1)
  o += text(cx + 96, my + 115, '或者直接说你的想法…', { size: 11.5, fill: C.ink3 })
  o += rect(cx + 394, my + 96, 88, 30, 9, C.warning)
  o += text(cx + 438, my + 115, '答复', { size: 12, weight: 600, fill: '#fff', anchor: 'middle' })
  my += 152

  // 正在输入：让中栏底部不空着，也交代当前谁在动
  o += avatar(cx + 20, my, 34, 'code')
  o += text(cx + 64, my + 10, '代码助手', { size: 11.5, weight: 600, fill: C.ink })
  o += text(cx + 122, my + 10, '正在改实现…', { size: 10.5, fill: C.ink3 })
  o += rect(cx + 64, my + 20, 76, 34, 14, C.paper, C.line, 1)
  for (let i = 0; i < 3; i++) {
    o += circle(cx + 86 + i * 14, my + 37, 3.2, C.ink3, null, 1, )
    o += `<circle cx="${cx + 86 + i * 14}" cy="${my + 37}" r="3.2" fill="${C.ink3}" opacity="${0.3 + i * 0.25}"/>`
  }
  o += rect(cx + 150, my + 26, 214, 22, 11, C.accentSoft)
  o += text(cx + 162, my + 41, '改动 T-0142 · 已写入 3 个文件', { size: 10.5, fill: C.accent, weight: 500 })

  // 输入区
  const iy = y0 + h - 96
  o += rect(cx + 1, iy, cw - 2, 1, 0, C.lineSoft)
  o += rect(cx + 16, iy + 14, cw - 32, 50, 12, C.paper, C.line, 1)
  o += text(cx + 32, iy + 43, '在群里说一句要做什么…（Enter 发送，Shift+Enter 换行）', { size: 12.5, fill: C.ink3 })
  o += rect(cx + cw - 76, iy + 22, 48, 34, 10, 'url(#gAccent)')
  o += icon(cx + cw - 63, iy + 30, 18, I.send, { stroke: '#fff', sw: 2 })
  // 底部一行只放目录（右侧提示语移到输入框上方，避免两段文字撞在一起）
  o += icon(cx + 20, iy + 74, 14, I.folder, { stroke: C.ink3, sw: 1.8 })
  o += text(cx + 38, iy + 85, 'D:\\WebData\\github\\BlockMemoryAgent', { size: 10.5, fill: C.ink3, family: MONO })
  o += text(cx + cw - 20, iy + 85, '总管正在处理…', { size: 10.5, fill: C.accent, anchor: 'end' })

  // ── 右：群信息 ──
  const ix = cx + cw + 16
  const iw = W - 32 - ix
  o += shadowRect(ix, y0, iw, h, 16, C.card, C.line, 1)
  o += text(ix + 20, y0 + 33, '群信息', { size: 14, weight: 600, fill: C.ink })
  o += text(ix + iw - 20, y0 + 33, '改名 · 重新取名', { size: 10.5, fill: C.accent, anchor: 'end', weight: 500 })
  o += rect(ix + 1, y0 + 54, iw - 2, 1, 0, C.lineSoft)
  // 群说明：限定两行宽度，超出靠 clipPath 裁掉，避免溢出面板
  o += `<clipPath id="gd1"><rect x="${ix + 20}" y="${y0 + 62}" width="${iw - 40}" height="34"/></clipPath>`
  o += `<g clip-path="url(#gd1)">`
  o += text(ix + 20, y0 + 78, '把群聊页改成三栏 IM 布局，右侧能看群信息，', { size: 11.5, fill: C.ink2 })
  o += text(ix + 20, y0 + 94, '工单卡片直接发群里。', { size: 11.5, fill: C.ink2 })
  o += `</g>`
  o += text(ix + 20, y0 + 112, 'D:\\WebData\\github\\BlockMemoryAgent', { size: 10, fill: C.ink3, family: MONO })

  // 成员
  o += text(ix + 20, y0 + 140, '成员', { size: 11, weight: 600, fill: C.ink3, spacing: 0.4 })
  o += text(ix + iw - 20, y0 + 140, '4 人', { size: 11, fill: C.ink3, anchor: 'end' })
  const mem = [['prompt', '总管', true], ['ui', '界面助手'], ['code', '代码助手'], ['doc', '文档助手']]
  mem.forEach(([k, n, boss], i) => {
    const yy = y0 + 154 + i * 46
    o += rect(ix + 12, yy, iw - 24, 42, 10, i === 0 ? C.accentSoft : 'none')
    o += avatar(ix + 20, yy + 6, 30, k)
    o += text(ix + 60, yy + 21, n, { size: 12, weight: 600, fill: C.ink })
    if (boss) {
      const p = pill(ix + 60, yy + 26, '群总管', { bg: C.accent, fg: '#fff', size: 9.5, h: 15, padX: 7 })
      o += p.svg
    } else {
      o += text(ix + 60, yy + 35, '可派工', { size: 10, fill: C.ink3 })
    }
    o += icon(ix + iw - 34, yy + 13, 15, I.more, { stroke: C.ink3, sw: 1.8 })
  })
  o += rect(ix + 20, y0 + 332, iw - 40, 40, 11, 'none', C.line, 1, ' stroke-dasharray="4 3"')
  o += icon(ix + 34, y0 + 344, 16, I.plus, { stroke: C.ink3, sw: 1.8 })
  o += text(ix + 58, y0 + 357, '拉 Bot 进群', { size: 12, fill: C.ink2 })

  // 本群工单
  o += rect(ix + 1, y0 + 390, iw - 2, 1, 0, C.lineSoft)
  o += text(ix + 20, y0 + 416, '本群工单', { size: 11, weight: 600, fill: C.ink3, spacing: 0.4 })
  const tks = [
    { id: 'T-0142', t: '群聊三栏 IM 布局改造', s: '进行中', tone: C.accent, soft: C.accentSoft, k: 'ui' },
    { id: 'T-0143', t: '工单卡内联操作', s: '待处理', tone: C.warning, soft: C.warningSoft, k: 'code' },
    { id: 'T-0144', t: '群信息面板成员管理', s: '已完成', tone: C.success, soft: C.successSoft, k: 'ui' },
  ]
  tks.forEach((t, i) => {
    const yy = y0 + 430 + i * 62
    o += rect(ix + 12, yy, iw - 24, 54, 11, C.paper, C.line, 1)
    o += avatar(ix + 22, yy + 13, 28, t.k)
    o += text(ix + 58, yy + 24, t.t, { size: 11.5, weight: 600, fill: C.ink })
    o += text(ix + 58, yy + 41, t.id, { size: 10, fill: C.ink3, family: MONO })
    const p = pill(ix + iw - 20 - 52, yy + 17, t.s, { bg: t.soft, fg: t.tone, size: 10, h: 19, padX: 8 })
    o += p.svg
  })

  o += rect(ix + 1, y0 + h - 44, iw - 2, 1, 0, C.lineSoft)
  o += text(ix + iw / 2, y0 + h - 18, '归档群', { size: 11.5, fill: C.danger, anchor: 'middle', weight: 500 })

  return frame('群聊 · Groups', o)
}

// ═════════════════════════ 页面 3：花名册 ═════════════════════════
function bots() {
  let o = sidebar('bots')
  o += topbar('花名册', '8 个预置 Bot · 2 个自建', topActions(W - 32 - 360))

  const y0 = TOP + 24
  const h = H - y0 - 28
  const lw = 300
  const x0 = SIDE + 32

  // ── 左：Bot 列表 ──
  o += shadowRect(x0, y0, lw, h, 16, C.card, C.line, 1)
  o += text(x0 + 20, y0 + 33, 'Bot', { size: 14, weight: 600, fill: C.ink })
  o += rect(x0 + lw - 44, y0 + 18, 28, 28, 8, 'url(#gAccent)')
  o += icon(x0 + lw - 37, y0 + 25, 16, I.plus, { stroke: '#fff', sw: 2.2 })
  o += rect(x0 + 16, y0 + 56, lw - 32, 32, 9, C.paper, C.line, 1)
  o += icon(x0 + 27, y0 + 64, 16, I.search, { stroke: C.ink3, sw: 1.7 })
  o += text(x0 + 50, y0 + 76, '搜索 Bot', { size: 12, fill: C.ink3 })

  const list = [
    { sec: '预置 Bot', n: 8 },
    { k: 'ui', name: '界面助手', desc: '画界面、走查视觉还原', on: true, tags: ['预置', '可派工'] },
    { k: 'code', name: '代码助手', desc: '写代码、改实现、跑构建', tags: ['预置', '可派工'] },
    { k: 'scout', name: '侦察兵', desc: '只读摸底、找文件、标风险', tags: ['预置', '可派工'] },
    { k: 'light', name: '轻骑', desc: '小步快跑、动手改文件', tags: ['预置', '可派工'] },
    { k: 'prompt', name: '提示词评审', desc: '看提示词、给改进意见', tags: ['预置', '可派工'] },
    { k: 'review', name: '代码评审', desc: '审改动、挑问题', tags: ['预置', '可派工'] },
    { k: 'test', name: '测试助手', desc: '跑验证、复验交付', tags: ['预置', '可派工'] },
    { k: 'doc', name: '文档助手', desc: '写文档、归档沉淀', tags: ['预置', '可派工'] },
  ]
  let by = y0 + 106
  list.forEach((b) => {
    if (b.sec) {
      o += text(x0 + 20, by + 4, b.sec, { size: 10.5, weight: 600, fill: C.ink3, spacing: 0.4 })
      o += text(x0 + lw - 20, by + 4, String(b.n), { size: 10.5, fill: C.ink3, anchor: 'end' })
      by += 18
      return
    }
    const rh = 54
    if (b.on) {
      o += rect(x0 + 8, by, lw - 16, rh, 12, C.accentSoft)
      o += rect(x0 + 8, by + 12, 3, rh - 24, 1.5, 'url(#gAccent)')
    }
    o += avatar(x0 + 20, by + 11, 32, b.k)
    o += circle(x0 + 48, by + 39, 4, C.success, C.card, 2)
    o += text(x0 + 64, by + 25, b.name, { size: 13, weight: b.on ? 700 : 600, fill: C.ink })
    o += text(x0 + 64, by + 42, b.desc, { size: 11, fill: C.ink3 })
    by += rh + 2
  })
  o += rect(x0 + 1, y0 + h - 42, lw - 2, 1, 0, C.lineSoft)
  o += text(x0 + 20, y0 + h - 17, '10 人 · 全部可派工', { size: 11, fill: C.ink3 })

  // ── 右：名片 ──
  const cx = x0 + lw + 16
  const cw = W - 32 - cx
  o += shadowRect(cx, y0, cw, h, 16, C.card, C.line, 1)

  // 名片头：形象做主视觉
  o += rect(cx + 1, y0 + 1, cw - 2, 132, 15, 'url(#gAccentSoft)', null, 1, ' opacity=".55"')
  o += rect(cx + 1, y0 + 108, cw - 2, 25, 0, C.card)
  o += avatar(cx + 32, y0 + 28, 76, 'ui', { ring: C.card })
  o += text(cx + 128, y0 + 54, '界面助手', { size: 22, weight: 700, fill: C.ink, spacing: -0.4 })
  o += text(cx + 128, y0 + 76, 'bot-ui · 预置 Bot', { size: 11.5, fill: C.ink3, family: MONO })
  const tg = [['预置', C.accentSoft, C.accent], ['可派工', C.successSoft, C.success], ['在 2 个群当总管', C.infoSoft, C.info]]
  let tx = cx + 128
  tg.forEach(([l, bg, fg]) => {
    const p = pill(tx, y0 + 90, l, { bg, fg, size: 11, h: 22 })
    o += p.svg
    tx += p.w + 6
  })
  // 动作
  o += rect(cx + cw - 206, y0 + 30, 78, 32, 9, C.card, C.line, 1)
  o += text(cx + cw - 167, y0 + 50, '复制为新建', { size: 11.5, fill: C.ink2, anchor: 'middle' })
  o += rect(cx + cw - 120, y0 + 30, 88, 32, 9, 'url(#gAccent)')
  o += text(cx + cw - 76, y0 + 50, '编辑 Bot', { size: 12, weight: 600, fill: '#fff', anchor: 'middle' })

  // 描述
  o += text(cx + 32, y0 + 146, '画界面、走查视觉还原。给它一份需求和设计约束，它会产出可落地的界面代码，并在完成后自检像素级偏差。', { size: 12.5, fill: C.ink2 })

  // 运行参数
  const py = y0 + 172
  o += text(cx + 32, py + 4, '运行参数', { size: 11, weight: 600, fill: C.ink3, spacing: 0.4 })
  const params = [
    ['模型', 'claude-sonnet-4-5'], ['思考强度', '高'], ['并发上限', '3'],
    ['单件时限', '30 分钟'], ['提问额度', '2 次'], ['温度', '0.2'],
  ]
  const pw = (cw - 64 - 2 * 12) / 3
  params.forEach(([k, v], i) => {
    const px = cx + 32 + (i % 3) * (pw + 12)
    const pyy = py + 18 + Math.floor(i / 3) * 56
    o += rect(px, pyy, pw, 46, 11, C.paper, C.line, 1)
    o += text(px + 14, pyy + 19, k, { size: 10.5, fill: C.ink3 })
    o += text(px + 14, pyy + 36, v, { size: 13, weight: 600, fill: C.ink, family: /^[0-9.]+$|分钟|次|高/.test(v) && !/[a-z]/.test(v) ? FONT : MONO })
  })

  // 职责
  const dy = py + 140
  o += text(cx + 32, dy + 4, '职责', { size: 11, weight: 600, fill: C.ink3, spacing: 0.4 })
  o += rect(cx + 32, dy + 18, (cw - 76) / 2, 82, 11, C.paper, C.line, 1)
  o += text(cx + 46, dy + 40, '· 按需求产出界面结构与样式', { size: 11.5, fill: C.ink2 })
  o += text(cx + 46, dy + 58, '· 走查截图，报告像素级偏差', { size: 11.5, fill: C.ink2 })
  o += text(cx + 46, dy + 76, '· 保持设计 token 一致，不自造色值', { size: 11.5, fill: C.ink2 })

  // 工具面
  o += rect(cx + 44 + (cw - 76) / 2, dy + 18, (cw - 76) / 2, 82, 11, C.paper, C.line, 1)
  o += text(cx + 58 + (cw - 76) / 2, dy + 36, '工具面', { size: 10.5, weight: 600, fill: C.ink3 })
  const tools = ['read_file', 'write_file', 'edit_file', 'screenshot', 'browser']
  let txx = cx + 58 + (cw - 76) / 2
  let tyy = dy + 46
  tools.forEach((t) => {
    const w = t.length * 6.4 + 18
    if (txx + w > cx + cw - 32) { txx = cx + 58 + (cw - 76) / 2; tyy += 24 }
    o += rect(txx, tyy, w, 20, 6, C.card, C.line, 1)
    o += text(txx + 9, tyy + 14, t, { size: 10, fill: C.ink2, family: MONO })
    txx += w + 6
  })

  // 在哪些群
  const gy2 = dy + 116
  o += text(cx + 32, gy2 + 4, '在哪些群', { size: 11, weight: 600, fill: C.ink3, spacing: 0.4 })
  const gms = [['BlockMemory 改造', ['ui', 'code', 'prompt', 'doc']], ['前端视觉重设计', ['ui', 'prompt', 'review', 'test']]]
  gms.forEach(([n, ks], i) => {
    const gx = cx + 32 + i * ((cw - 76) / 2 + 12)
    o += rect(gx, gy2 + 18, (cw - 76) / 2, 46, 11, C.paper, C.line, 1)
    o += groupAvatar(gx + 12, gy2 + 27, 28, ks)
    o += text(gx + 50, gy2 + 46, n, { size: 12, weight: 600, fill: C.ink })
    o += icon(gx + (cw - 76) / 2 - 26, gy2 + 32, 16, I.arrow, { stroke: C.ink3, sw: 1.8 })
  })

  // 形象库
  const ay = gy2 + 82
  o += text(cx + 32, ay + 4, '形象', { size: 11, weight: 600, fill: C.ink3, spacing: 0.4 })
  o += text(cx + cw - 32, ay + 4, '换一枚', { size: 11, fill: C.accent, anchor: 'end', weight: 500 })
  const keys = Object.keys(GLYPH)
  keys.forEach((k, i) => {
    const ax = cx + 32 + i * 50
    const on = k === 'ui'
    o += avatar(ax, ay + 18, 40, k, { shape: 'square', ring: on ? C.accent : null })
    if (on) o += rect(ax - 3, ay + 15, 46, 46, 12, 'none', C.accent, 2)
  })

  return frame('花名册 · Bots', o)
}

// ═════════════════════════ 页面 4：设计规范 ═════════════════════════
function tokens() {
  const w = 1200
  let o = rect(0, 0, w, 980, 0, C.paper)
  o += text(48, 60, '设计规范 · 纸感工作台', { size: 26, weight: 700, fill: C.ink, spacing: -0.6 })
  o += text(48, 86, '暖白纸底 + 墨色文字 + 深色侧栏；单一强调色用紫→珊瑚渐变。', { size: 13, fill: C.ink2 })

  // 色板
  o += text(48, 138, '色板', { size: 13, weight: 600, fill: C.ink3, spacing: 0.5 })
  const sw = [
    ['纸底', C.paper, C.line], ['卡片', C.card, C.line], ['描边', C.line, null],
    ['墨色', C.ink, null], ['次要文字', C.ink2, null], ['弱文字', C.ink3, null],
    ['侧栏', C.side, null], ['强调 · 紫', C.accent, null], ['强调 · 珊瑚', C.coral, null],
    ['成功', C.success, null], ['警告', C.warning, null], ['危险', C.danger, null],
  ]
  sw.forEach(([n, v, st], i) => {
    const x = 48 + (i % 6) * 184
    const y = 156 + Math.floor(i / 6) * 118
    o += rect(x, y, 168, 72, 12, v, st, 1)
    o += text(x, y + 92, n, { size: 12, weight: 600, fill: C.ink })
    o += text(x, y + 108, v, { size: 10.5, fill: C.ink3, family: MONO })
  })

  // 强调渐变
  o += text(48, 420, '强调渐变', { size: 13, weight: 600, fill: C.ink3, spacing: 0.5 })
  o += rect(48, 438, 320, 56, 12, 'url(#gAccent)')
  o += text(64, 471, '紫 #6C4DFF → 珊瑚 #FF6B4A', { size: 12, weight: 600, fill: '#fff' })
  o += rect(384, 438, 320, 56, 12, 'url(#gAccentSoft)', C.line, 1)
  o += text(400, 471, '浅底变体 · 用于卡片头与选中态', { size: 12, fill: C.accent })

  // 圆角
  o += text(48, 544, '圆角', { size: 13, weight: 600, fill: C.ink3, spacing: 0.5 })
  ;[[16, '卡片 / 面板'], [11, '输入框 / 列表块'], [9, '按钮'], [999, '胶囊']].forEach(([r, n], i) => {
    const x = 48 + i * 184
    o += rect(x, 562, 168, 64, r === 999 ? 32 : r, C.card, C.line, 1)
    o += text(x, 648, `${r === 999 ? '∞' : r}px`, { size: 12, weight: 600, fill: C.ink, family: MONO })
    o += text(x + 44, 648, n, { size: 11, fill: C.ink3 })
  })

  // 字号
  o += text(48, 700, '字号', { size: 13, weight: 600, fill: C.ink3, spacing: 0.5 })
  const ts = [[26, 700, '页面标题'], [19, 700, '顶栏标题'], [14, 600, '面板标题'], [13, 600, '列表主文字'], [12.5, 400, '正文'], [11, 400, '辅助信息'], [10, 400, '元信息']]
  ts.forEach(([s, wt, n], i) => {
    const y = 738 + i * 30
    o += text(48, y, n, { size: s, weight: wt, fill: C.ink })
    o += text(240, y, `${s}px / ${wt}`, { size: 11, fill: C.ink3, family: MONO })
  })

  // 形象
  o += text(560, 700, 'Bot 形象（64 网格，底色 + 白色主形）', { size: 13, weight: 600, fill: C.ink3, spacing: 0.5 })
  const names = { scout: '侦察兵', light: '轻骑', code: '代码助手', ui: '界面助手', prompt: '提示词评审', review: '代码评审', test: '测试助手', doc: '文档助手' }
  Object.keys(GLYPH).forEach((k, i) => {
    const x = 560 + (i % 4) * 148
    const y = 722 + Math.floor(i / 4) * 108
    o += rect(x, y, 132, 94, 12, C.card, C.line, 1)
    o += avatar(x + 16, y + 14, 40, k)
    o += avatar(x + 68, y + 22, 24, k)
    o += text(x + 16, y + 74, names[k], { size: 11.5, weight: 600, fill: C.ink })
    o += text(x + 16, y + 86, k, { size: 9.5, fill: C.ink3, family: MONO })
  })

  // 组件
  o += text(48, 968, '组件', { size: 13, weight: 600, fill: C.ink3, spacing: 0.5 })
  let px = 48
  const p1 = pill(px, 988, '进行中', { bg: C.accentSoft, fg: C.accent, dot: C.accent })
  o += p1.svg; px += p1.w + 10
  const p2 = pill(px, 988, '待处理', { bg: C.warningSoft, fg: C.warning, dot: C.warning })
  o += p2.svg; px += p2.w + 10
  const p3 = pill(px, 988, '已完成', { bg: C.successSoft, fg: C.success, dot: C.success })
  o += p3.svg; px += p3.w + 10
  const p4 = pill(px, 988, '失败', { bg: C.dangerSoft, fg: C.danger, dot: C.danger })
  o += p4.svg; px += p4.w + 10
  o += rect(px, 988, 112, 32, 9, 'url(#gAccent)')
  o += icon(px + 12, 995, 17, I.plus, { stroke: '#fff', sw: 2.2 })
  o += text(px + 34, 1008, '主按钮', { size: 12, weight: 600, fill: '#fff' })
  px += 126
  o += rect(px, 988, 96, 32, 9, C.card, C.line, 1)
  o += text(px + 48, 1008, '次按钮', { size: 12, fill: C.ink2, anchor: 'middle' })
  px += 110
  o += rect(px, 988, 200, 32, 9, C.card, C.line, 1)
  o += icon(px + 10, 995, 17, I.search, { stroke: C.ink3, sw: 1.7 })
  o += text(px + 34, 1008, '输入框', { size: 12, fill: C.ink3 })

  return frame('设计规范 · Tokens', o, { w, h: 1060 })
}

// ───────────────────────── 输出 ─────────────────────────
fs.mkdirSync(OUT, { recursive: true })
const pages = {
  '01-首页': dashboard(),
  '02-群聊': groups(),
  '03-花名册': bots(),
  '00-设计规范': tokens(),
}
for (const [name, svg] of Object.entries(pages)) {
  fs.writeFileSync(path.join(OUT, `${name}.svg`), svg, 'utf8')
  console.log(`✓ ${name}.svg  ${(svg.length / 1024).toFixed(1)} KB`)
}
