<script setup lang="ts">
// 设计图 G–V 统一的页头：大标题 + 副标题 + 右侧动作 + 底部细分隔线。
// 外层 layout 已有全局顶栏（面包屑 + 主题）；这里不再重复面包屑，只负责页面身份。
withDefaults(
  defineProps<{
    title: string
    desc?: string
    /** 页头下方是否画分隔线（表格页通常要，沉浸式页面可关）。 */
    divider?: boolean
  }>(),
  { desc: '', divider: true },
)
</script>

<template>
  <header class="wb-page-head-lg" :class="divider ? 'border-b border-line' : ''">
    <div class="min-w-0 flex-1">
      <h2 class="text-[22px] leading-7 font-semibold tracking-tight text-ink">{{ title }}</h2>
      <p v-if="desc" class="mt-0.5 text-[12.5px] leading-5 text-ink-3">{{ desc }}</p>
    </div>
    <div class="shrink-0 flex items-center gap-2">
      <slot name="actions" />
    </div>
  </header>
</template>

<style scoped>
.wb-page-head-lg {
  display: flex;
  align-items: flex-end;
  gap: 16px;
  padding: 0 0 12px;
  margin-bottom: 12px;
}
</style>
