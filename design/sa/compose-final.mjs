// 把四张分卷拼成一张总画板：内部按 Y 轴依次排开、互不重叠。
// 用法：node design/sa/compose-final.mjs
// 产出：out/final.svg（四卷纵向排列，一次粘贴即成排好的画板）

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const OUT = path.join(path.dirname(fileURLToPath(import.meta.url)), 'out')
const GAP = 160

const PARTS = [
  { file: 'master-a.svg', h: 4320 }, // 规范 + 浅色六屏
  { file: 'master-b.svg', h: 2160 }, // 深色六屏
  { file: 'master-c.svg', h: 6240 }, // 第二批浅色
  { file: 'master-d.svg', h: 6240 }, // 第二批深色
]

/** 拆出 defs 与正文。
 *  注意：master-a 内含规范页（compose.mjs 里标了 suffix:'D'）与浅色六屏（无后缀），
 *  其 defs 同时存在 gEdge 与 gEdgeD 两套 id —— 这是正确的，不能再统一改名。
 *  正文里可能还嵌着嵌套 <svg> 自带的 <defs>，必须全部摘掉，否则会重复定义 id。 */
function split(svg) {
  let body = svg.replace(/^<svg[^>]*>/, '').replace(/<\/svg>\s*$/, '')
  const defsList = body.match(/<defs>[\s\S]*?<\/defs>/g) || []
  body = body.replace(/<defs>[\s\S]*?<\/defs>/g, '')
  return { defs: defsList.join(''), body }
}

/** 按 id 提取单个渐变定义（linearGradient / radialGradient 各自独立匹配） */
function eachDef(defs) {
  const out = []
  for (const tag of ['linearGradient', 'radialGradient']) {
    const re = new RegExp(`<${tag}\\b[\\s\\S]*?</${tag}>`, 'g')
    let m
    while ((m = re.exec(defs))) out.push(m[0])
  }
  return out
}

let defsAll = ''
let bodyAll = ''
let y = GAP
const seen = new Set()

PARTS.forEach((p) => {
  const svg = fs.readFileSync(path.join(OUT, p.file), 'utf8')
  const { defs, body } = split(svg)
  // 按 id 逐个去重：同 id 只保留第一次出现的定义
  for (const d of eachDef(defs)) {
    const id = (d.match(/id="(g\w+)"/) || [])[1]
    if (id && !seen.has(id)) {
      defsAll += d
      seen.add(id)
    }
  }
  bodyAll += `<svg x="${GAP}" y="${y}" width="4800" height="${p.h}" viewBox="0 0 4800 ${p.h}">${body}</svg>\n`
  y += p.h + GAP
})

const W = 4800 + GAP * 2
const totalH = y
const out =
  `<svg id="SuperAgent-全部页面" width="${W}" height="${totalH}" viewBox="0 0 ${W} ${totalH}" xmlns="http://www.w3.org/2000/svg">` +
  `<defs>${defsAll}</defs>` +
  `<rect x="0" y="0" width="${W}" height="${totalH}" fill="#05070D"/>` +
  bodyAll +
  `</svg>`

fs.writeFileSync(path.join(OUT, 'final.svg'), out, 'utf8')
console.log(`final.svg  ${(out.length / 1024).toFixed(1)} KB  ${W}x${totalH}`)
console.log(`渐变定义 ${seen.size} 个（已去重）`)
console.log(`四卷纵向排布：${PARTS.map((p) => `${p.file}(${p.h})`).join(' → ')}`)
