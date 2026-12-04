<script setup lang="ts">
// Bot 头像：三种来源按优先级 ——
//   1. 预置形象：avatar 记号命中 botAvatars.ts 的几何符号（scout / light / code …）
//   2. 图片：avatar 是 URL / data URI / 站内路径
//   3. 兜底：按名字哈希取一枚纯色圆底 + 首字（用户自建 Bot 的默认样子）
import { computed } from 'vue'
import { botGlyph } from './botAvatars'

const props = withDefaults(
  defineProps<{ name: string; avatar?: string; size?: number; square?: boolean }>(),
  { size: 40, square: false },
)

// 中饱和、白字可读（对比 ≥ 4.5:1）的色板；深浅两套主题都能用。
const PALETTE = ['#4F5DFF', '#0E9F6E', '#E8590C', '#D6336C', '#7048E8', '#1C7ED6', '#B0571A', '#5F6B7A']

const glyph = computed(() => botGlyph(props.avatar))
const isImage = computed(() => /^(https?:|data:|\/)/.test(props.avatar || ''))
const initial = computed(() => {
  const n = (props.name || '?').trim()
  return n ? Array.from(n)[0] : '?'
})
const bg = computed(() => {
  let h = 0
  for (const ch of props.name || '') h = (h * 31 + ch.charCodeAt(0)) >>> 0
  return PALETTE[h % PALETTE.length]
})
// 方形用于群头像九宫格：圆角按尺寸等比缩小，小格子里不至于圆成一颗豆。
const box = computed(() => ({
  width: `${props.size}px`,
  height: `${props.size}px`,
  borderRadius: props.square ? `${Math.max(3, Math.round(props.size * 0.2))}px` : '50%',
}))
</script>

<template>
  <img v-if="isImage" :src="avatar" :alt="name" :style="box" class="object-cover shrink-0" :title="name" />
  <!-- 预置形象：SVG 内联渲染，底色满幅铺满，形状由容器裁切 -->
  <span
    v-else-if="glyph"
    class="inline-block shrink-0 overflow-hidden select-none"
    :style="box"
    :title="name"
    v-html="glyph.svg"
  />
  <span
    v-else
    class="inline-flex items-center justify-center text-white font-bold select-none shrink-0 leading-none"
    :style="{ ...box, fontSize: `${Math.max(11, Math.round(size * 0.42))}px`, background: bg }"
    :title="name"
  >
    {{ initial }}
  </span>
</template>
