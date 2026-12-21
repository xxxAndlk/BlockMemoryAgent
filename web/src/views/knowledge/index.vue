<script setup lang="ts">
// 知识库（设计图 N 屏）。
// 设计稿本身把这一页定义为「功能开发中」：搜索框 + 分类 chip + 空态 + 接入后解锁。
// 后端还没有知识库检索 API，这里不伪造数据，只把入口和预期能力讲清楚。
import { ref } from 'vue'
import { ElMessage } from 'element-plus'
import PageHead from '@/components/PageHead.vue'

const keyword = ref('')
const active = ref('')

const CATEGORIES = ['接口文档', '变更记录', '架构设计', '复盘与经验', '接入指南']

const CAPABILITIES = [
  { title: '片段检索', desc: '按语义与关键词命中段落，附来源链接', icon: 'Search' },
  { title: '引用溯源', desc: 'Worker 的结论会标出引用了哪篇文档', icon: 'Link' },
  { title: '沉淀回流', desc: '任务完成后自动把结论写回知识库', icon: 'Refresh' },
]

function search() {
  ElMessage.info('知识库检索 API 尚未接入；接入文档后这里会返回可引用的片段。')
}
function pick(label: string) {
  active.value = active.value === label ? '' : label
}
</script>

<template>
  <div class="wb-bleed min-h-0 overflow-y-auto bg-page p-5 text-ink">
    <PageHead title="知识库" desc="检索内部文档与沉淀 · 命中结果会被路由与 Worker 引用">
      <template #actions>
        <button type="button" class="wb-btn-grad" @click="search">
          <el-icon><Plus /></el-icon>接入文档
        </button>
      </template>
    </PageHead>

    <!-- 大搜索框 -->
    <div class="wb-panel flex items-center gap-3 !rounded-lg px-4 py-3">
      <el-icon class="shrink-0 text-ink-3"><Search /></el-icon>
      <input
        v-model="keyword"
        class="min-w-0 flex-1 bg-transparent text-[14px] text-ink outline-none placeholder:text-ink-3"
        placeholder="搜文档、变更记录、接口说明…"
        @keydown.enter="search"
      />
      <button type="button" class="wb-btn-grad shrink-0" @click="search">检索</button>
    </div>

    <!-- 分类 chips -->
    <div class="mt-3 flex flex-wrap gap-2">
      <button
        v-for="c in CATEGORIES"
        :key="c"
        type="button"
        class="wb-chip"
        :class="{ 'wb-chip-on': active === c }"
        @click="pick(c)"
      >{{ c }}</button>
      <button v-if="active" type="button" class="wb-chip !border-transparent !bg-transparent text-ink-3" @click="active = ''">
        清除筛选
      </button>
    </div>

    <!-- 空态面板 -->
    <section class="wb-panel mt-4">
      <div class="wb-empty min-h-[380px]">
        <span class="flex h-14 w-14 items-center justify-center rounded-full bg-primary-soft text-primary">
          <el-icon class="text-2xl"><Document /></el-icon>
        </span>
        <div class="wb-empty-title !text-[15px]">知识库功能开发中</div>
        <div>{{ active ? `「${active}」分类还没有可检索的文档` : '接入文档后，这里会显示可检索的片段与引用来源' }}</div>
        <button type="button" class="wb-btn-grad mt-2" @click="search">接入文档</button>
      </div>
    </section>

    <div class="mt-4 flex items-center gap-2">
      <span class="text-[13px] font-semibold">接入后会解锁</span>
      <span class="ml-auto text-[11.5px] text-ink-3">三项能力</span>
    </div>
    <div class="mt-3 grid gap-4 md:grid-cols-3">
      <article v-for="c in CAPABILITIES" :key="c.title" class="wb-panel flex items-start gap-3 p-4">
        <span class="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-primary-soft text-primary">
          <el-icon class="text-[15px]"><component :is="c.icon" /></el-icon>
        </span>
        <span class="min-w-0">
          <span class="block text-[13.5px] font-semibold">{{ c.title }}</span>
          <span class="mt-1 block text-[12px] leading-[1.55] text-ink-2">{{ c.desc }}</span>
        </span>
      </article>
    </div>
  </div>
</template>
