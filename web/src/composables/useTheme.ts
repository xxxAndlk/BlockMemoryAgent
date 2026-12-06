import { ref } from 'vue'

const KEY = 'bma:theme'
type Theme = 'light' | 'dark'

// 深色是默认主视图（design/sa/out/final.svg：AI-Native 产品的常态）。
// 只有用户显式选过浅色才用浅色——所以判据是「等于 light」，不是「不等于 dark」。
const stored = localStorage.getItem(KEY)
const theme = ref<Theme>(stored === 'light' ? 'light' : 'dark')

/**
 * 应用主题到 <html>。
 *
 * 两个 class 都要打，缺一不可：
 *  - `dark`  ：Element Plus 的 theme-chalk/dark 靠它给组件基底（弹层/下拉/表格的
 *              默认深色底）。只打 bma 自己的 light class 不够。
 *  - `light` ：style.css 里浅色 token 的挂载点（`html.light` 覆写 --bma-*）。
 *
 * 反过来设计（dark 为基、light 覆写）是有意的：两套主色不同色相
 * （深色青 #22E3FF / 浅色蓝紫 #5B3DF5），以深色为基才能保证"不切主题时默认落在
 * 设计稿的主视图上"，而不是先画一套浅色再去覆写深色。
 */
function apply(t: Theme) {
  const el = document.documentElement
  el.classList.toggle('dark', t === 'dark')
  el.classList.toggle('light', t === 'light')
}

// 模块加载即应用，保证首屏不出现错误主题闪烁。
apply(theme.value)

export function useTheme() {
  const toggleTheme = () => {
    theme.value = theme.value === 'dark' ? 'light' : 'dark'
    localStorage.setItem(KEY, theme.value)
    apply(theme.value)
  }
  return { theme, toggleTheme }
}
