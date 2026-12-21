<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { getCapabilities, getHealth, getStatus, type CapabilitiesResponse, type HealthResponse, type StatusResponse } from '@/api/health'
import { notificationPermission, requestNotificationPermission } from '@/utils/notifications'
import { useTheme } from '@/composables/useTheme'
import { useRouterTurns, ROUTER_TURNS_OPTIONS } from '@/composables/useRouterTurns'
import PageHead from '@/components/PageHead.vue'

const { theme, toggleTheme } = useTheme()
// 路由页「最近 N 轮」：路由是工作台，只留手头的活；历史页才是账本。
const { recentTurns, setRecentTurns } = useRouterTurns()
const routerTurnsModel = computed({
  get: () => recentTurns.value,
  set: (v: number) => setRecentTurns(v),
})

// 单选绑定：值变化才触发 toggle，避免初始化误切换
const themeModel = computed<'light' | 'dark'>({
  get: () => theme.value,
  set: (v) => { if (v !== theme.value) toggleTheme() },
})

const status = ref<StatusResponse | null>(null)
const backendAddr = typeof window !== 'undefined' ? window.location.host : '127.0.0.1:10010'
const health = ref<HealthResponse | null>(null)

// 能力自检（T28）：六类能力逐项 ok/缺失/修复提示，装机排障一屏看完
const caps = ref<CapabilitiesResponse | null>(null)
const capsLoading = ref(false)
async function loadCaps() {
  capsLoading.value = true
  try { caps.value = await getCapabilities() } catch { caps.value = null } finally { capsLoading.value = false }
}

onMounted(async () => {
  try { status.value = await getStatus() } catch { status.value = null }
  try { health.value = await getHealth() } catch { health.value = null }
  void loadCaps()
})

// 能力名 → 展示名（其余原样直出）
const capLabels: Record<string, string> = {
  llm: 'LLM 模型',
  docker: 'Docker 容器',
  postgres: 'Postgres',
  redis: 'Redis',
  embed: '向量嵌入',
  plugins: '插件',
  workdir: '工作目录',
}

// 浏览器通知权限（T32）：页面在后台时收会话终态提醒
const perm = ref(notificationPermission())
async function askPermission() {
  perm.value = await requestNotificationPermission()
}
const permLabel = computed(() => ({
  unsupported: '当前浏览器不支持',
  default: '未授权',
  granted: '已授权',
  denied: '已禁止（需在浏览器站点设置里恢复）',
}[perm.value] || perm.value))
</script>

<template>
  <div class="wb-bleed min-h-0 overflow-y-auto bg-page p-5 text-ink">
    <PageHead
      title="系统设置"
      desc="程序、运行模式、人格与路径 · 改动多数需重启生效"
    >
      <template #actions>
        <button type="button" class="wb-btn-ghost" :disabled="capsLoading" @click="loadCaps">
          <el-icon :class="{ 'animate-spin': capsLoading }"><Refresh /></el-icon>重新检测
        </button>
      </template>
    </PageHead>

    <div class="grid gap-4 xl:grid-cols-2">
      <!-- 左：程序 + 路径 -->
      <div class="space-y-4">
        <section class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title">程序</span>
            <span class="wb-panel-sub ml-auto">{{ health?.build?.version || status?.version || '—' }}</span>
          </div>
          <div class="space-y-0 px-4 py-3">
            <div class="wb-kv"><span class="wb-kv-key">版本</span><span class="wb-kv-val font-mono text-[11.5px]">{{ health?.build?.version || status?.version || '—' }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">提交</span><span class="wb-kv-val truncate font-mono text-[11.5px]">{{ health?.build?.commit || '—' }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">构建时间</span><span class="wb-kv-val font-mono text-[11.5px]">{{ health?.build?.built_at || '—' }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">运行模式</span><span class="wb-kv-val">{{ status?.mode || '—' }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">当前人格</span><span class="wb-kv-val">{{ status?.soul || '—' }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">LLM</span><span class="wb-kv-val truncate font-mono text-[11.5px]">{{ status?.llm_provider || '—' }} / {{ status?.llm_model || '—' }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">后端地址</span><span class="wb-kv-val font-mono text-[11.5px]">{{ backendAddr }}</span></div>
            <div class="wb-kv"><span class="wb-kv-key">进程</span><span class="wb-kv-val font-mono text-[11.5px]">pid {{ health?.pid || '—' }} · uptime {{ Math.round((health?.uptime_sec || 0) / 60) }} min</span></div>
          </div>
          <div class="px-4 pb-4">
            <div class="wb-note" :class="health?.postgres?.online && health?.redis?.online ? '' : 'wb-note-warning'">
              <span class="wb-dot" :class="health?.postgres?.online ? 'wb-dot-success' : 'wb-dot-danger'" />
              <span>Postgres {{ health?.postgres?.online ? '在线' : '离线' }}</span>
              <span class="wb-dot ml-2" :class="health?.redis?.online ? 'wb-dot-success' : 'wb-dot-danger'" />
              <span>Redis {{ health?.redis?.online ? '在线' : '离线' }}</span>
              <span class="ml-auto text-[11px] text-ink-3">{{ health?.llm?.online ? 'LLM 有近期调用' : 'LLM 暂无近期调用' }}</span>
            </div>
          </div>
        </section>

        <section class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title">路径</span>
            <span class="wb-panel-sub ml-auto">安装目录（BMA_HOME）</span>
          </div>
          <div class="space-y-0 px-4 py-3">
            <div class="wb-kv"><span class="wb-kv-key">配置</span><span class="wb-kv-val font-mono text-[11.5px]">config/</span></div>
            <div class="wb-kv"><span class="wb-kv-key">插件</span><span class="wb-kv-val font-mono text-[11.5px]">config/plugins.d/</span></div>
            <div class="wb-kv"><span class="wb-kv-key">技能</span><span class="wb-kv-val font-mono text-[11.5px]">config/skills_learned/</span></div>
            <div class="wb-kv"><span class="wb-kv-key">工作区</span><span class="wb-kv-val font-mono text-[11.5px]">workspace/</span></div>
            <div class="wb-kv"><span class="wb-kv-key">日志</span><span class="wb-kv-val font-mono text-[11.5px]">logs/</span></div>
          </div>
        </section>
      </div>

      <!-- 右：外观 + 路由显示 + 通知 -->
      <div class="space-y-4">
        <section class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title">外观</span>
            <span class="wb-panel-sub ml-auto">双主题</span>
          </div>
          <div class="p-4">
            <div class="mb-2 text-[11.5px] text-ink-3">主题</div>
            <el-radio-group v-model="themeModel">
              <el-radio-button value="light">浅色</el-radio-button>
              <el-radio-button value="dark">深色</el-radio-button>
            </el-radio-group>
            <p class="mt-2 text-[11px] text-ink-3">主题偏好保存在本机浏览器（localStorage bma:theme）。</p>
            <div class="mt-4 border-t border-line pt-3">
              <div class="mb-2 text-[11.5px] text-ink-3">路由页显示范围</div>
              <el-select v-model="routerTurnsModel" class="!w-full" size="default">
                <el-option v-for="o in ROUTER_TURNS_OPTIONS" :key="o.value" :value="o.value" :label="o.label" />
              </el-select>
              <p class="mt-2 text-[11px] leading-5 text-ink-3">
                回传完成后页面不动；只在新发命令时把更早的轮次挤出视图。跨天不重置，一条记录都不会删——完整账本在「记忆 › 会话历史」。
              </p>
            </div>
          </div>
        </section>

        <section class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title">通知与安全</span>
            <span class="wb-panel-sub ml-auto">常驻任务相关</span>
          </div>
          <div class="px-4 py-3">
            <div class="flex items-center gap-3">
              <div class="min-w-0 flex-1">
                <div class="text-[13px] font-medium">桌面通知</div>
                <div class="mt-0.5 text-[11.5px] leading-5 text-ink-3">页面切到后台时，会话完成/失败弹出系统级提醒；前台不打扰。</div>
              </div>
              <button v-if="perm === 'default'" type="button" class="wb-btn-ghost shrink-0" @click="askPermission">申请权限</button>
              <span v-else class="wb-badge shrink-0" :class="perm === 'granted' ? 'wb-badge-success' : ''">{{ permLabel }}</span>
            </div>
            <div class="wb-note mt-3 text-[11px]">
              <el-icon class="shrink-0"><InfoFilled /></el-icon>
              <span>Worker 提问、失败告警、脚本执行与写目录等权限开关由角色/信任模式控制，尚未做成全局开关。</span>
            </div>
          </div>
        </section>

        <section class="wb-panel">
          <div class="wb-panel-head">
            <span class="wb-panel-title">能力自检</span>
            <span class="wb-panel-sub ml-auto">{{ caps?.all_ok ? '全部就绪' : '有未就绪项' }}</span>
          </div>
          <div class="px-4 py-3">
            <template v-if="caps">
              <div v-for="it in caps.items" :key="it.name" class="flex items-start justify-between gap-3 border-b border-line py-2 last:border-b-0">
                <span class="shrink-0 text-[12px] text-ink-2">{{ capLabels[it.name] || it.name }}</span>
                <span class="flex min-w-0 items-start gap-2 text-right">
                  <span class="min-w-0">
                    <span class="block text-[11px] text-ink-3">{{ it.detail || (it.ok ? '就绪' : '未就绪') }}</span>
                    <span v-if="!it.ok && it.hint" class="mt-0.5 block text-[10.5px] leading-4 text-warning">{{ it.hint }}</span>
                  </span>
                  <span class="wb-dot mt-1.5 shrink-0" :class="it.ok ? 'wb-dot-success' : 'wb-dot-danger'" />
                </span>
              </div>
            </template>
            <div v-else class="text-[11.5px] text-ink-3">能力自检不可用（接口请求失败或服务未启动）。</div>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>
