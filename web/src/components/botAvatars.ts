// 预置 Bot 的扁平几何形象。
//
// 库里 `avatar` 字段对预置 Bot 只是个记号（scout / light / code / ui / prompt / review /
// test / doc），没有图。以前一律退化成「纯色圆底 + 首字」，八个 Bot 长得一样。
//
// 这里给每个记号画一枚几何符号：底色 + 白色主形 + 底色挖出的细节，无渐变无阴影，
// 纯代码画 —— 无限缩放不糊、深浅主题都不失真、零图片资源。
// 形状裁切（圆 / 方）交给 BotAvatar 的容器做，这里只管满幅铺色。

/** 64×64 画布上的白色主形；挖空处用底色，由 buildSvg 注入。 */
interface Glyph {
  /** 底色：中等饱和，白色符号在其上对比度足够，浅深两套主题背景上都立得住。 */
  bg: string
  /** SVG 片段。`currentColor` 会替换成底色，用来挖细节。 */
  body: string
}

const GLYPHS: Record<string, Glyph> = {
  // 侦察兵：放大镜 —— 只读摸底、找东西
  scout: {
    bg: '#12A3A3',
    body: `
      <circle cx="27" cy="27" r="12.5" fill="none" stroke="#fff" stroke-width="5.5"/>
      <path d="M36.5 36.5 L48 48" stroke="#fff" stroke-width="6.5" stroke-linecap="round"/>
      <path d="M21 25 A6.5 6.5 0 0 1 27 19.5" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round"/>`,
  },
  // 轻骑：闪电 —— 小步快跑、动手改
  light: {
    bg: '#F2A81D',
    body: `<path d="M37 9 L17 35 H29.5 L25 55 L47 27 H34 Z" fill="#fff" stroke="#fff" stroke-width="2.5" stroke-linejoin="round"/>`,
  },
  // 代码助手：</> —— 写代码
  code: {
    bg: '#5B6CFF',
    body: `
      <path d="M22 21 L11.5 32 L22 43" fill="none" stroke="#fff" stroke-width="5.5" stroke-linecap="round" stroke-linejoin="round"/>
      <path d="M42 21 L52.5 32 L42 43" fill="none" stroke="#fff" stroke-width="5.5" stroke-linecap="round" stroke-linejoin="round"/>
      <path d="M35.5 17 L28.5 47" stroke="#fff" stroke-width="5" stroke-linecap="round"/>`,
  },
  // 界面助手：窗口布局 —— 画界面
  ui: {
    bg: '#E0528C',
    body: `
      <rect x="11.5" y="14" width="41" height="36" rx="5.5" fill="none" stroke="#fff" stroke-width="4.5"/>
      <path d="M11.5 25 H52.5" stroke="#fff" stroke-width="4"/>
      <rect x="18" y="30.5" width="12" height="13.5" rx="2.5" fill="#fff"/>
      <rect x="34.5" y="30.5" width="12" height="5" rx="2.5" fill="#fff" opacity=".7"/>
      <rect x="34.5" y="39" width="12" height="5" rx="2.5" fill="#fff" opacity=".7"/>`,
  },
  // 提示词评审：对话气泡 + 三点 —— 看提示词、给意见
  prompt: {
    bg: '#8B5CF6',
    body: `
      <path d="M20 14 H44 A6.5 6.5 0 0 1 50.5 20.5 V37 A6.5 6.5 0 0 1 44 43.5 H33 L22.5 53 V43.5 H20 A6.5 6.5 0 0 1 13.5 37 V20.5 A6.5 6.5 0 0 1 20 14 Z" fill="#fff"/>
      <circle cx="24" cy="28.5" r="3" fill="currentColor"/>
      <circle cx="32" cy="28.5" r="3" fill="currentColor"/>
      <circle cx="40" cy="28.5" r="3" fill="currentColor"/>`,
  },
  // 代码评审：圆环 + 对勾 —— 审代码、挑问题
  review: {
    bg: '#2E9E5B',
    body: `
      <circle cx="32" cy="32" r="19.5" fill="none" stroke="#fff" stroke-width="5"/>
      <path d="M21.5 32.5 L28.5 39.5 L42.5 25" fill="none" stroke="#fff" stroke-width="5.5" stroke-linecap="round" stroke-linejoin="round"/>`,
  },
  // 测试助手：烧杯 —— 跑验证
  test: {
    bg: '#EC6A3A',
    body: `
      <path d="M24.5 11 V27.5 L14 46.5 A4.5 4.5 0 0 0 18 53.5 H46 A4.5 4.5 0 0 0 50 46.5 L39.5 27.5 V11" fill="none" stroke="#fff" stroke-width="4.5" stroke-linejoin="round"/>
      <path d="M19.5 11 H44.5" stroke="#fff" stroke-width="4.5" stroke-linecap="round"/>
      <path d="M20.5 37.5 H43.5 L47.5 45.5 A2.5 2.5 0 0 1 45.3 49 H18.7 A2.5 2.5 0 0 1 16.5 45.5 Z" fill="#fff"/>`,
  },
  // 文档助手：折角文档 + 文字线 —— 写文档
  doc: {
    bg: '#3B82F6',
    body: `
      <path d="M18.5 9 H36.5 L49.5 22 V50.5 A4.5 4.5 0 0 1 45 55 H18.5 A4.5 4.5 0 0 1 14 50.5 V13.5 A4.5 4.5 0 0 1 18.5 9 Z" fill="#fff"/>
      <path d="M36.5 9 L49.5 22 H40 A3.5 3.5 0 0 1 36.5 18.5 Z" fill="currentColor"/>
      <path d="M21.5 31 H42.5 M21.5 38.5 H42.5 M21.5 46 H34" stroke="currentColor" stroke-width="3.5" stroke-linecap="round"/>`,
  },
}

/** 记号 → 形象；未知记号返回 null，交给调用方走兜底。 */
export function botGlyph(key?: string): { bg: string; svg: string } | null {
  const g = key ? GLYPHS[key] : undefined
  if (!g) return null
  const svg =
    // display:block 写死在 svg 上：内联 svg 默认带基线间隙，会把容器撑高几个像素。
    // 不靠 Tailwind 任意变体（`[&>svg]:block` 扫不到 v-html 注入的节点）。
    `<svg viewBox="0 0 64 64" width="100%" height="100%" style="display:block" xmlns="http://www.w3.org/2000/svg" aria-hidden="true">` +
    `<rect width="64" height="64" fill="${g.bg}"/>` +
    `<g color="${g.bg}">${g.body}</g>` +
    `</svg>`
  return { bg: g.bg, svg }
}

/** 全部记号，供预览页 / 形象选择器枚举。 */
export const BOT_GLYPH_KEYS = Object.keys(GLYPHS)
