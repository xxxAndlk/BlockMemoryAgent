<script setup lang="ts">
// TicketDrawer.vue 工单详情抽屉：群页点工单卡时用；正文在 TicketDetail.vue。
import TicketDetail from './TicketDetail.vue'

defineProps<{
  visible: boolean
  ticketId: string
  bots?: { id: string; name: string; avatar?: string }[]
}>()
const emit = defineEmits<{ 'update:visible': [boolean]; changed: [] }>()
</script>

<template>
  <el-drawer :model-value="visible" size="560px" :with-header="false" @update:model-value="emit('update:visible', $event)">
    <div class="h-full flex flex-col">
      <div class="px-5 py-3 border-b border-line shrink-0 flex items-center justify-between">
        <span class="text-sm font-bold text-ink">工单详情</span>
        <el-button text size="small" @click="emit('update:visible', false)">关闭</el-button>
      </div>
      <div class="flex-1 overflow-y-auto px-5 py-4">
        <TicketDetail v-if="visible && ticketId" :ticket-id="ticketId" :bots="bots" @changed="emit('changed')" />
      </div>
    </div>
  </el-drawer>
</template>
