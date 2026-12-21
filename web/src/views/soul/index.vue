<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { getStatus } from '@/api/health'
import { getSoul, reloadSoul } from '@/api/soul'
import PageHead from '@/components/PageHead.vue'

const soul = ref('default')
const soulContent = ref('')
const soulPath = ref('')
const llm = ref('')
const loading = ref(false)

async function load() {
  try {
    const s = await getStatus()
    soul.value = s.soul || 'default'
    llm.value = `${s.llm_provider || ''} / ${s.llm_model || ''}`
  } catch {
    // 状态接口不可用时不影响人格正文读取
  }
  try {
    const p = await getSoul()
    soul.value = p.name || soul.value
    soulPath.value = p.path || ''
    soulContent.value = p.content || ''
  } catch {
    soulContent.value = ''
  }
}

async function reload() {
  loading.value = true
  try {
    const p = await reloadSoul()
    soul.value = p.name || soul.value
    soulPath.value = p.path || ''
    soulContent.value = p.content || ''
    ElMessage.success('已从磁盘重新加载人格')
  } catch (e) {
    ElMessage.error('重新加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="wb-bleed min-h-0 overflow-y-auto bg-page p-5 text-ink">
    <PageHead
      title="人格配置"
      desc="当前人格决定路由的语气与边界 · 定义文件 config/soul.md"
    >
      <template #actions>
        <button type="button" class="wb-btn-ghost" @click="reload" :disabled="loading">
          <el-icon><Refresh /></el-icon>重新读取
        </button>
      </template>
    </PageHead>

    <div class="grid gap-4 xl:grid-cols-[360px_minmax(0,1fr)]">
      <!-- 左：人格列表（当前实现只有一个 config/soul.md） -->
      <section class="wb-panel">
        <div class="wb-panel-head">
          <span class="wb-panel-title">人格</span>
          <span class="wb-panel-sub ml-auto">当前安装只有一份定义</span>
        </div>
        <div class="p-2">
          <div class="wb-row wb-row-on !items-start !py-3">
            <span class="wb-dot wb-dot-primary mt-1.5" />
            <span class="min-w-0 flex-1">
              <span class="flex items-center gap-2">
                <span class="text-[13.5px] font-semibold">{{ soul || 'default' }}</span>
                <span class="wb-badge wb-badge-primary ml-auto">当前</span>
              </span>
              <span class="mt-1 block text-[11.5px] text-ink-3">决定路由的语气、价值取向与决策边界</span>
            </span>
          </div>
          <div class="wb-empty !py-8 text-[11.5px]">
            多套人格与在线切换尚未开放；当前通过替换 config/soul.md 后重启生效。
          </div>
        </div>
        <div class="border-t border-line p-4">
          <div class="mb-2 text-[11.5px] text-ink-3">人格继承</div>
          <div class="wb-kv"><span class="wb-kv-key">语气</span><span class="wb-kv-val">由 soul.md 定义</span></div>
          <div class="wb-kv"><span class="wb-kv-key">边界</span><span class="wb-kv-val">由 soul.md 定义</span></div>
          <div class="wb-kv"><span class="wb-kv-key">工具权限</span><span class="wb-kv-val">由角色与技能配置决定</span></div>
          <div class="wb-kv"><span class="wb-kv-key">思考强度</span><span class="wb-kv-val">会话级覆盖优先</span></div>
        </div>
      </section>

      <!-- 右：定义文件 + LLM -->
      <div class="space-y-4">
        <section class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title">config/soul.md</span>
            <span class="wb-panel-sub ml-auto">只读展示 · 修改后重启生效</span>
          </div>
          <div class="p-4">
            <div v-if="soulContent" class="max-h-[430px] overflow-y-auto rounded-sm bg-sunken p-4 font-mono text-[12px] leading-6 text-ink-2">
              <pre class="whitespace-pre-wrap break-all font-mono">{{ soulContent }}</pre>
            </div>
            <div v-else class="wb-empty !py-12">
              <el-icon class="wb-empty-icon"><Document /></el-icon>
              <div class="wb-empty-title">还没有读到人格正文</div>
              <div>检查安装目录的 config/soul.md 后点「重新读取」。</div>
            </div>
            <p v-if="soulPath" class="mt-2 truncate font-mono text-[10.5px] text-ink-3" :title="soulPath">{{ soulPath }}</p>
          </div>
        </section>

        <section class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title">LLM</span>
            <span class="wb-panel-sub ml-auto">人格可单独指定模型（待开放）</span>
          </div>
          <div class="space-y-0 px-4 py-3">
            <div class="wb-kv"><span class="wb-kv-key">模型</span><span class="wb-kv-val font-mono text-[11.5px]">{{ llm || '-' }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">思考强度</span><span class="wb-kv-val">跟随角色 / 会话覆盖</span></div>
            <div class="wb-kv"><span class="wb-kv-key">温度</span><span class="wb-kv-val">由角色模型配置决定</span></div>
            <div class="wb-kv"><span class="wb-kv-key">上下文窗口</span><span class="wb-kv-val">由模型注册表决定</span></div>
            <div class="wb-kv"><span class="wb-kv-key">每日 Token 预算</span><span class="wb-kv-val">由 agent.team_token_budget 决定</span></div>
          </div>
        </section>

        <div class="wb-note text-[11px]">
          <el-icon class="shrink-0"><InfoFilled /></el-icon>
          <span>人格热切换与在线编辑尚未接线；当前修改方式：编辑安装目录下的 config/soul.md 后重启后端。</span>
        </div>
      </div>
    </div>
  </div>
</template>
