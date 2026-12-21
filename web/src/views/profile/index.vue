<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { getProfile, saveProfile } from '@/api/preferences'
import PageHead from '@/components/PageHead.vue'

const content = ref('')
const path = ref('')
const loading = ref(false)
const saving = ref(false)
const dirty = ref(false)
const chars = computed(() => content.value.length)

async function load() {
  loading.value = true
  try {
    const res = await getProfile()
    content.value = res.content || ''
    path.value = res.path || ''
    dirty.value = false
  } catch (e) {
    ElMessage.error('用户画像加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

async function save() {
  saving.value = true
  try {
    await saveProfile(content.value)
    dirty.value = false
    ElMessage.success('用户画像已保存')
  } catch (e) {
    ElMessage.error('保存失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    saving.value = false
  }
}

function onInput() {
  dirty.value = true
}

onMounted(load)
</script>

<template>
  <div class="wb-bleed min-h-0 overflow-y-auto bg-page p-5 text-ink">
    <PageHead
      title="用户画像"
      desc="路由与所有 Worker 共享的长期偏好 · 改完立即生效"
    >
      <template #actions>
        <button type="button" class="wb-btn-ghost" :disabled="loading" @click="load">
          <el-icon :class="{ 'animate-spin': loading }"><Refresh /></el-icon>重新加载
        </button>
        <button type="button" class="wb-btn-grad" :disabled="!dirty || saving" @click="save">
          {{ saving ? '保存中…' : '保存' }}
        </button>
      </template>
    </PageHead>

    <div class="grid gap-4 xl:grid-cols-[minmax(0,1fr)_400px]">
      <!-- 左：画像原文 -->
      <section class="wb-panel">
        <div class="wb-panel-head">
          <span class="wb-panel-title">画像字段</span>
          <span class="wb-panel-sub ml-auto">手动编辑优先于自动提取</span>
        </div>
        <div class="p-4">
          <div class="mb-2 flex items-center gap-2">
            <span v-if="dirty" class="wb-badge wb-badge-warning">未保存</span>
            <span class="min-w-0 flex-1 truncate font-mono text-[10.5px] text-ink-3" :title="path">{{ path || 'config/user_profile.md' }}</span>
            <span class="shrink-0 text-[10.5px] text-ink-3">{{ chars }} 字符</span>
          </div>
          <el-input
            v-model="content"
            type="textarea"
            :rows="26"
            spellcheck="false"
            class="profile-editor"
            placeholder="写跨项目稳定的偏好；自动沉淀的行会带时间戳，手动行（无时间戳）程序永不改写。"
            @input="onInput"
          />
          <div class="wb-note mt-3 text-[11px]">
            <el-icon class="shrink-0"><InfoFilled /></el-icon>
            <span>自动沉淀的行带「（YYYY-MM-DD HH:MM）」时间戳；人工编辑请写无时间戳的行，合并整理时会被保护。删除某一节即撤回该偏好。</span>
          </div>
        </div>
      </section>

      <!-- 右：注入预览 -->
      <div class="space-y-4">
        <section class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title">注入预览</span>
            <span class="wb-panel-sub ml-auto">路由实际看到的版本</span>
          </div>
          <div class="p-4">
            <pre v-if="content.trim()" class="max-h-[430px] overflow-y-auto whitespace-pre-wrap break-all rounded-sm bg-sunken p-3 font-mono text-[11.5px] leading-5 text-ink-2">{{ content }}</pre>
            <div v-else class="wb-empty !py-12">画像为空。写一条长期偏好，或在会话中让 Agent 记住。</div>
          </div>
        </section>

        <section class="wb-panel px-4 py-3">
          <div class="wb-kv"><span class="wb-kv-key">注入位置</span><span class="wb-kv-val">系统提示词尾部（每轮动态）</span></div>
          <div class="wb-kv"><span class="wb-kv-key">用于</span><span class="wb-kv-val">路由 + 所有 Worker</span></div>
          <div class="wb-kv"><span class="wb-kv-key">更新来源</span><span class="wb-kv-val">手动编辑 + 会话自动提取</span></div>
          <div class="wb-kv"><span class="wb-kv-key">冲突处理</span><span class="wb-kv-val">手动编辑优先</span></div>
        </section>

        <div class="wb-note text-[11px]">
          <el-icon class="shrink-0"><InfoFilled /></el-icon>
          <span>画像只保留跨项目稳定偏好；单个项目的约定请放「工作目录 › 项目偏好」。</span>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.profile-editor :deep(textarea) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 13px;
  line-height: 1.7;
  background: var(--bma-page);
  color: var(--bma-text);
  resize: vertical;
}
</style>
<style scoped>
.profile-editor :deep(textarea) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 13px;
  line-height: 1.7;
  background: var(--bma-page);
  color: var(--bma-text);
}
</style>
