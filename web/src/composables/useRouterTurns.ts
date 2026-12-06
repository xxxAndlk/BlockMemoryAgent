import { ref } from 'vue'

// 路由页「最近 N 轮」的显示条数（2026-12-06 用户定调）。
//
// 语义（务必别改错）：
//   - **跨天不重置**：一个会话里持续干活，最近 N 轮就是该会话最后 N 轮，
//     不因为过了零点就清零；
//   - 新发送一条命令时，把视图里的旧轮次挤出去，只留最近 N 轮 ——
//     数据一条不删，历史页照样能翻到全部；
//   - 回传完成后页面保持不动，不刷新、不跳转。
//
// 0 = 不限（显示该会话全部轮次）。默认 3：路由是工作台，
// 手头在办的活通常就是最近一条到三条，再多就成日志了。
const KEY = 'bma:router-recent-turns'
const DEFAULT = 3

function read(): number {
  const raw = localStorage.getItem(KEY)
  if (raw === null) return DEFAULT
  const n = Number(raw)
  // 非法值（NaN / 负数 / 非整数）回落默认，交给 / 设置页不会出现怪状态
  if (!Number.isFinite(n) || n < 0) return DEFAULT
  return Math.floor(n)
}

const recentTurns = ref(read())

export function useRouterTurns() {
  const setRecentTurns = (n: number) => {
    const v = Number.isFinite(n) && n >= 0 ? Math.floor(n) : DEFAULT
    recentTurns.value = v
    localStorage.setItem(KEY, String(v))
  }
  return { recentTurns, setRecentTurns }
}

/** 可选项：0（不限）/ 1 / 3 / 5 / 10。 */
export const ROUTER_TURNS_OPTIONS = [
  { value: 0, label: '不限（显示全部轮次）' },
  { value: 1, label: '仅最近 1 轮' },
  { value: 3, label: '最近 3 轮（默认）' },
  { value: 5, label: '最近 5 轮' },
  { value: 10, label: '最近 10 轮' },
]
