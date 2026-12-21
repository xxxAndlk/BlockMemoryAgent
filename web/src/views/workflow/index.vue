<template>
  <div class="p-6 h-full overflow-y-auto text-ink">
    <PageHead
      title="工作流编排"
      desc="打样定标 → 配方（.bma/workflows/*.yaml）→ 有界单位流水线批量产出"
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
        <el-input v-model="workdir" placeholder="配方所在工作目录绝对路径" clearable @change="persistWorkdir" />
      </div>
      <span class="text-[11px] text-ink-3">配方与运行记录都按工作目录隔离</span>
    </div>

    <el-tabs v-model="tab">
      <el-tab-pane label="配方库" name="recipes">
        <RecipeList :workdir="workdir" :refresh-key="refreshKey" />
      </el-tab-pane>
      <el-tab-pane label="运行列表" name="runs">
        <RunList :refresh-key="refreshKey" />
      </el-tab-pane>
    </el-tabs>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import RecipeList from './RecipeList.vue'
import RunList from './RunList.vue'
import PageHead from '@/components/PageHead.vue'

const route = useRoute()
const router = useRouter()

const tab = ref<'recipes' | 'runs'>((route.query.tab as string) === 'runs' ? 'runs' : 'recipes')
const refreshKey = ref(0)

// 工作目录：?workdir= > localStorage 记忆 > 空（空时配方库提示先选目录）。
const stored = typeof localStorage !== 'undefined' ? localStorage.getItem('bma:workflow-workdir') || '' : ''
const workdir = ref((route.query.workdir as string) || stored)

function persistWorkdir() {
  if (typeof localStorage !== 'undefined') localStorage.setItem('bma:workflow-workdir', workdir.value)
  router.replace({ query: { ...route.query, workdir: workdir.value || undefined } })
}
</script>
