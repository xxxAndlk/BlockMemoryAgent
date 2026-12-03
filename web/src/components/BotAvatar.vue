<script setup lang="ts">
// Bot 头像（IM 风格）：头像字段是 URL 就用图片，否则按名字哈希取一枚纯色圆底 + 首字。
// 预置 Bot 的 avatar 字段只是个记号（test / ui / code…），没有图，统一走首字方案。
import { computed } from 'vue'

const props = withDefaults(
  defineProps<{ name: string; avatar?: string; size?: number; square?: boolean }>(),
  { size: 40, square: false },
)

// 中饱和、白字可读（对比 ≥ 4.5:1）的色板；深浅两套主题都能用。
const PALETTE = ['#4F5DFF', '#0E9F6E', '#E8590C', '#D6336C', '#7048E8', '#1C7ED6', '#B0571A', '#5F6B7A']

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
const style = computed(() => ({
  width: `${props.size}px`,
  height: `${props.size}px`,
  fontSize: `${Math.max(11, Math.round(props.size * 0.42))}px`,
  borderRadius: props.square ? '8px' : '50%',
  background: bg.value,
}))
</script>

<template>
  <img v-if="isImage" :src="avatar" :alt="name" :style="{ width: style.width, height: style.height, borderRadius: style.borderRadius }" class="object-cover shrink-0" />
  <span v-else class="inline-flex items-center justify-center text-white font-bold select-none shrink-0 leading-none" :style="style" :title="name">
    {{ initial }}
  </span>
</template>
