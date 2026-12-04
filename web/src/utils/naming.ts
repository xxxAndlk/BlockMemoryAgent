// 群名自动生成：群聊按"这个群里的第一条消息"命名，形如「登录接口加限流工作群」。
//
// 规则（不用模型，确定性、可预期）：
//   1. 先摘掉路径串（盘符路径里的 ":" 会被下面的短句切分误当成冒号）；
//   2. 取第一句（切在 。！？；换行 处），再取第一个短句（切在 ，、： 处）——后半段的解释不要；
//   3. 去掉开头的客套动词（请/帮我/麻烦/给我…），抹掉标点与多余空格，截到 max 字；
//   4. 尾部统一加「工作群」（已经带了就不重复加）。
// 兜底：切完剩不到 2 个字就返回空串，调用方据此跳过改名（群里第一句是"你好"时不乱起名）。
export function workGroupName(text: string, max = 16): string {
  const raw = (text || '')
    .replace(/[A-Za-z]:[\\/][^\s，。！？]*/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
  if (!raw) return ''
  const sentence = raw.split(/[。！？!?\n]/)[0] || raw
  const segments = sentence.split(/[，,、：:；;]+/).filter((x) => x.trim())
  for (const seg of segments) {
    const core = seg
      .replace(/^(请|帮我|帮忙|麻烦|请你|你给我|给我|我要|我想|需要|来|把|将|看一下|看下|看看|先|写一个|写个|写份|写一下|做一下|做)+/, '')
      .trim()
      .replace(/^[的在了]+/, '')
      .replace(/[，,、：:（）()「」“”"'`~·|/\\]/g, ' ')
      .replace(/\s+/g, '')
      .trim()
    if (core.length < 2) continue
    const head = core.endsWith('工作群') ? core.slice(0, -3) : core
    return head.slice(0, max) + '工作群'
  }
  return ''
}
