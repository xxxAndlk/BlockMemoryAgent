// 把各屏 SVG 拼成一张总画板：共享一份渐变定义，位置一次排好，粘贴进 Figma 即成图层。
// 用法：node design/sa/compose.mjs
// 产出：out/master.svg（全量）、out/master-a.svg（规范+浅色）、out/master-b.svg（深色）

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const OUT = path.join(path.dirname(fileURLToPath(import.meta.url)), 'out')
const GAP = 120
const W = 1440
const H = 900

const IDS = [
  'gEdge',
  'gBtn',
  'gHero',
  'gSide',
  'gSheen',
  'gBlob1',
  'gBlob2',
  'gBlob3',
  'gStage',
  'gBeam',
  'gRail',
  'gFoot',
  'gVig',
  'gTop',
]

function read(name) {
  return fs.readFileSync(path.join(OUT, name), 'utf8')
}

/** 拆出 defs 与正文；suffix 用于深色主题，避免与浅色渐变 id 冲突 */
function split(svg, suffix = '') {
  let body = svg.replace(/^<svg[^>]*>/, '').replace(/<\/svg>\s*$/, '')
  const m = body.match(/<defs>[\s\S]*?<\/defs>/)
  let defs = m ? m[0] : ''
  body = body.replace(/<defs>[\s\S]*?<\/defs>/, '')
  if (suffix) {
    for (const id of IDS) {
      const re = new RegExp(id, 'g')
      defs = defs.replace(re, id + suffix)
      body = body.replace(re, id + suffix)
    }
  }
  return { defs, body }
}

function wrap(body, x, y, w, h) {
  return `<svg x="${x}" y="${y}" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}">${body}</svg>`
}

function compose(items, name, bg) {
  // items: [{file, w, h, suffix, x, y}]
  let defs = ''
  let body = ''
  for (const it of items) {
    const s = split(read(it.file), it.suffix || '')
    if (!defs.includes(s.defs) && s.defs) defs += s.defs
    body += wrap(s.body, it.x, it.y, it.w, it.h)
  }
  const width = Math.max(...items.map((i) => i.x + i.w)) + GAP
  const height = Math.max(...items.map((i) => i.y + i.h)) + GAP
  const out =
    `<svg id="${name}" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}" xmlns="http://www.w3.org/2000/svg">` +
    defs +
    `<rect x="0" y="0" width="${width}" height="${height}" fill="${bg}"/>` +
    body +
    `</svg>`
  fs.writeFileSync(path.join(OUT, name + '.svg'), out, 'utf8')
  console.log(`${name}.svg  ${(out.length / 1024).toFixed(1)} KB  ${width}x${height}`)
}

const SCREENS = ['A-路由入口', 'B-派活后', 'C-完成', 'D-Worker详情', 'E-协作群', 'F-常驻任务']
const SCREENS2 = [
  'G-花名册',
  'H-全部任务',
  'I-首页',
  'J-工作目录',
  'K-技能库',
  'L-插件',
  'M-界面部件',
  'N-知识库',
  'O-记忆中心',
  'P-用户画像',
  'Q-人格配置',
  'R-会话历史',
  'S-定时任务',
  'T-工作流编排',
  'U-流程编排',
  'V-系统设置',
]

function grid(names, suffix, x0, y0, bg) {
  return names.map((n, i) => ({
    file: `${n}${suffix ? '.dark' : ''}.svg`,
    w: W,
    h: H,
    suffix,
    x: x0 + (i % 3) * (W + GAP),
    y: y0 + Math.floor(i / 3) * (H + GAP),
    bg,
  }))
}

// 规范区：变量集 + 组件页
const SPEC_H = 1960
const spec = [
  { file: '00-变量集.svg', w: W, h: 1250, x: GAP, y: GAP, suffix: 'D' },
  { file: '01-组件.svg', w: W, h: SPEC_H, x: GAP + W + GAP, y: GAP, suffix: 'D' },
]
const lightY = GAP + SPEC_H + GAP + 80
const light = grid(SCREENS, '', GAP, lightY)
const darkY = lightY + 2 * (H + GAP) + 80
const dark = grid(SCREENS, 'D', GAP, darkY)
const darkOnly = grid(SCREENS, 'D', GAP, GAP)

// 第二批（G–V）：浅色 6 行、深色 6 行
const L2Y = darkY + 2 * (H + GAP) + 80
const light2 = grid(SCREENS2, '', GAP, L2Y)
const D2Y = L2Y + 6 * (H + GAP) + 80
const dark2 = grid(SCREENS2, 'D', GAP, D2Y)
const light2Only = grid(SCREENS2, '', GAP, GAP)

// A：规范 + 浅色六屏；B：深色六屏；C：第二批浅色；D：第二批深色；master：全量
compose([...spec, ...light], 'master-a', '#05070D')
compose(darkOnly, 'master-b', '#05070D')
compose(light2Only, 'master-c', '#05070D')
compose(grid(SCREENS2, 'D', GAP, GAP), 'master-d', '#05070D')
compose([...spec, ...light, ...dark, ...light2, ...dark2], 'master', '#05070D')
