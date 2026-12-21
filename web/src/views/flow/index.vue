<template>
  <div class="p-6 h-full overflow-y-auto text-ink">
    <PageHead
      title="流程编排"
      desc="节点图工作流（.bma/flows/*.json）· start / llm / tool / branch / approval / answer"
    >
      <template #actions>
        <button type="button" class="wb-btn-ghost" @click="refreshKey++">
          <el-icon><Refresh /></el-icon>刷新
        </button>
      </template>
    </PageHead>

    <div class="mb-3 flex flex-wrap items-center gap-3">
      <span class="text-xs text-ink-2 shrink-0">工作目录</span>
      <div class="w-[360px] max-w-full">
        <el-input v-model="workdir" placeholder="流程所在工作目录绝对路径" clearable @change="persistWorkdir" />
      </div>
      <span class="text-[11px] text-ink-3">流程与运行记录都按工作目录隔离</span>
    </div>

    <el-tabs v-model="tab">
      <el-tab-pane label="流程库" name="flows">
        <FlowList :workdir="workdir" :refresh-key="refreshKey" />
      </el-tab-pane>
      <el-tab-pane label="运行列表" name="runs">
        <FlowRunList :refresh-key="refreshKey" />
      </el-tab-pane>
    </el-tabs>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import FlowList from './FlowList.vue'
import FlowRunList from './RunList.vue'
import PageHead from '@/components/PageHead.vue'

const route = useRoute()
const router = useRouter()

const tab = ref<'flows' | 'runs'>((route.query.tab as string) === 'runs' ? 'runs' : 'flows')
const refreshKey = ref(0)

// 工作目录：?workdir= > localStorage 记忆 > 空（空时流程库提示先选目录）。
const stored = typeof localStorage !== 'undefined' ? localStorage.getItem('bma:flow-workdir') || '' : ''
const workdir = ref((route.query.workdir as string) || stored)

function persistWorkdir() {
  if (typeof localStorage !== 'undefined') localStorage.setItem('bma:flow-workdir', workdir.value)
  router.replace({ query: { ...route.query, workdir: workdir.value || undefined } })
}
</script>
