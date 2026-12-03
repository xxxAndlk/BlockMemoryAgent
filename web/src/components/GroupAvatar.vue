<script setup lang="ts">
// 群头像（微信群式）：成员头像九宫格拼图，最多 9 个；没有成员时显示群名首字。
import { computed } from 'vue'
import BotAvatar from './BotAvatar.vue'

const props = withDefaults(defineProps<{ name: string; members?: { name: string; avatar?: string }[]; size?: number }>(), { size: 44 })

const shown = computed(() => (props.members || []).slice(0, 9))
const cell = computed(() => {
  const n = shown.value.length
  const cols = n <= 4 ? 2 : 3
  return { cols, size: Math.floor(props.size / cols) - 2 }
})
</script>

<template>
  <div
    class="inline-grid place-items-center shrink-0 select-none"
    :style="{ width: `${size}px`, height: `${size}px`, gridTemplateColumns: `repeat(${cell.cols}, 1fr)`, gap: '2px', background: shown.length ? 'var(--bma-border)' : 'transparent' }"
    :title="name"
  >
    <template v-if="shown.length">
      <BotAvatar v-for="(m, i) in shown" :key="i" :name="m.name" :avatar="m.avatar" :size="cell.size" square />
    </template>
    <BotAvatar v-else :name="name" :size="size" />
  </div>
</template>
