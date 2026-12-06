<script setup lang="ts">
import { computed } from 'vue'
import type { SessionEvent } from '@/types'
import { attachmentsFromDetail } from '@/types'
import { renderMd } from '@/utils/markdown'
import ArtifactCard from './ArtifactCard.vue'

const props = defineProps<{
  event: SessionEvent
  /** 会话 ID（文件卡片的预览/下载/定位按会话工作区解析）；复用方未提供时卡片降级为纯展示 */
  sessionId?: string
}>()

/** 用户上传的文件附件（2026-10-14）：服务端落盘后挂 user_message 事件 detail_json。 */
const attachments = computed(() => attachmentsFromDetail(props.event.detail_json))

/**
 * 显示文本：有结构化附件时剥掉服务端追加在尾部的 [附件 N: ...] 引用行（卡片已含
 * 文件名/大小/操作，正文区重复且难看）；无附件时原文照旧。仅剥"尾部连续引用行"，
 * 防误伤用户正文（引用行格式由服务端单点生成）。
 */
const displayMessage = computed(() => {
  const msg = props.event.message
  if (!attachments.value.length) return msg
  const lines = msg.split('\n')
  while (lines.length && (lines[lines.length - 1].trim() === '' || /^\[附件 \d+: .*\]$/.test(lines[lines.length - 1].trim()))) {
    lines.pop()
  }
  return lines.join('\n')
})
</script>

<template>
  <!-- 用户消息（设计稿 B/C 屏）：右上角渐变胶囊 + 「我」圆头像。
       设计稿不给时间戳——时间在这里不是用户关心的信息，且会让右侧一行挤成三段。

       **首条用户消息不在列表里渲染**（= 会话 goal，已经在顶栏胶囊里常驻）。
       由 MessageList 判定并跳过，否则同一句话会出现两次。 -->
  <div class="flex justify-end mb-4">
    <div class="max-w-[75%] flex flex-col items-end gap-1.5">
      <div class="flex items-center gap-2">
        <span v-if="displayMessage" class="wb-bubble-me" :title="displayMessage">{{ displayMessage }}</span>
        <span class="wb-avatar-me" title="我">我</span>
      </div>
      <!-- 正文超长时在胶囊下方补完整正文（胶囊本身单行省略，长文本读不全） -->
      <div v-if="displayMessage && displayMessage.length > 40"
           class="max-w-full rounded-card px-3 py-2 text-[13.5px] leading-[1.65] markdown-body bg-sunken border border-line"
           v-html="renderMd(displayMessage)"></div>
      <!-- 文件附件卡片（用户粘贴/上传）：预览/下载/在文件夹中显示复用 ArtifactCard -->
      <div v-if="attachments.length" class="w-full flex flex-col gap-1.5">
        <ArtifactCard v-for="(a, i) in attachments" :key="i" :artifact="a" :session-id="sessionId || ''" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.markdown-body :deep(p) { margin: 0; }
</style>
