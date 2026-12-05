<script setup lang="ts">
// 路由页（设计图 A 屏，S4 的落点，2026-12-06）。
//
// 这是用户唯一的入口：居中单栏 + 一句话 + 输入框。**不要求先建群、选项目、选人**
// ——那三件事全部由路由在后台自己处理。
//
// 提交后走 createSession(kind=router_home) → 跳会话页。路由的后续动作（拆活、
// 找 Worker、给结论）都在会话页里发生，这里有且只有一个动作：说需求。
import { computed, nextTick, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { createSession } from '@/api/session'
import { listSessions } from '@/api/session'
import type { SessionSummary } from '@/types'

const router = useRouter()
const text = ref('')
const submitting = ref(false)
const inputRef = ref<HTMLTextAreaElement | null>(null)

/** 最近几次路由会话：让用户能接着上次的说，而不是每次都从零开始。 */
const recent = ref<SessionSummary[]>([])

const canSubmit = computed(() => text.value.trim() !== '' && !submitting.value)

async function loadRecent() {
  try {
    const res = await listSessions()
    // listSessions 返回数组（不是 {sessions}）。只取路由入口的会话
    // （kind=router_home，旧的 superagent_home 也算）。
    recent.value = (res || [])
      .filter((s) => s.kind === 'router_home' || s.kind === 'superagent_home')
      .slice(0, 6)
  } catch {
    // 后端未起时不阻塞输入：用户照样能说需求（提交时才报错）
  }
}

async function submit() {
  const goal = text.value.trim()
  if (!goal || submitting.value) return
  submitting.value = true
  try {
    const sess = await createSession(goal, undefined, undefined, undefined, undefined, undefined, undefined, undefined, undefined, undefined, 'router_home')
    text.value = ''
    router.push(`/session?id=${sess.id}`)
  } catch (e) {
    // 失败保留草稿：用户不该因为一次网络抖动重打一遍。
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    submitting.value = false
  }
}

/** Enter 发送，Shift+Enter 换行（与对话栏一致，避免两处手感不同）。 */
function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    void submit()
  }
}

onMounted(async () => {
  await nextTick()
  inputRef.value?.focus()
  await loadRecent()
})
</script>

<template>
  <div class="h-full flex flex-col items-center justify-center px-6">
    <div class="w-full max-w-[720px] flex flex-col items-center">
      <!-- 路由标识：一个圆形徽标 + 名字，让用户知道"我在跟谁说话" -->
      <div class="w-14 h-14 rounded-full bg-primary-soft text-primary flex items-center justify-center mb-4">
        <el-icon class="text-2xl"><Compass /></el-icon>
      </div>
      <div class="text-2xs text-ink-3 mb-3">路由</div>

      <h1 class="text-2xl font-semibold text-ink tracking-tight mb-2 text-center">
        有什么要我做的？
      </h1>
      <p class="text-sm text-ink-2 mb-8 text-center">
        我来拆活、找人、盯着做完；做完给你一句话结论，细节去找对应的 Worker 看。
      </p>

      <!-- 输入框：唯一的动作。不要求选项目/选人/建群。 -->
      <div class="w-full rounded-card border border-line bg-card overflow-hidden focus-within:border-primary transition-colors">
        <textarea
          ref="inputRef"
          v-model="text"
          rows="4"
          placeholder="说你要做什么…"
          class="w-full px-4 pt-3.5 pb-2 text-sm text-ink bg-transparent resize-none outline-none placeholder:text-ink-3"
          :disabled="submitting"
          @keydown="onKeydown"
        />
        <div class="flex items-center gap-2 px-3.5 pb-3">
          <span class="text-2xs text-ink-3">
            不需要先建群或选项目 —— 没有现成的 Worker 我会自己建一个
          </span>
          <button
            type="button"
            class="ml-auto shrink-0 text-xs px-3.5 py-1.5 rounded bg-primary text-white hover:bg-primary-hover transition-colors disabled:opacity-50 flex items-center gap-1"
            :disabled="!canSubmit"
            @click="submit"
          >
            <el-icon class="text-2xs"><Promotion /></el-icon>
            {{ submitting ? '正在安排…' : '发送' }}
          </button>
        </div>
      </div>

      <!-- 最近的对话：接着上次说，不用每次从零开始 -->
      <div v-if="recent.length" class="w-full mt-8">
        <div class="text-2xs text-ink-3 mb-2">最近</div>
        <button
          v-for="s in recent"
          :key="s.id"
          type="button"
          class="w-full flex items-center gap-2 px-3 py-2 rounded border border-transparent text-left hover:bg-hover hover:border-line transition-colors"
          @click="router.push(`/session?id=${s.id}`)"
        >
          <el-icon class="text-ink-3 text-xs shrink-0"><ChatLineRound /></el-icon>
          <span class="text-sm text-ink-2 truncate flex-1">{{ s.title || s.goal }}</span>
          <span class="text-2xs text-ink-3 shrink-0">{{ (s.started_at || '').slice(5, 16) }}</span>
        </button>
      </div>
    </div>
  </div>
</template>
