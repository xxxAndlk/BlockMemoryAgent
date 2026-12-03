<template>
  <div class="flex flex-col h-screen w-full overflow-hidden bg-page text-ink">
    <!-- Header -->
    <header class="h-14 bg-card border-b border-line flex items-center justify-between px-4 shrink-0">
      <div class="flex items-center">
        <el-icon class="text-primary text-2xl mr-2"><Grid /></el-icon>
        <span class="font-bold text-lg">BlockMemoryAgent</span>
      </div>

      <!-- 顶栏右侧操作区：统一 pill 容器（底色 + 描边 + 圆角），
           与左侧标题同一行、垂直居中，hover 与项目现有按钮一致 -->
      <div class="flex items-center gap-0.5 p-1 rounded-full border border-line bg-page">
        <button type="button" title="切换主题"
                class="w-8 h-8 rounded-full flex items-center justify-center text-ink-2 hover:text-primary hover:bg-primary-soft transition-colors cursor-pointer"
                @click="toggleTheme">
          <el-icon class="text-lg"><Moon v-if="theme === 'light'" /><Sunny v-else /></el-icon>
        </button>
        <router-link to="/settings" title="系统设置"
                     class="w-8 h-8 rounded-full flex items-center justify-center text-ink-2 hover:text-primary hover:bg-primary-soft transition-colors">
          <el-icon class="text-lg"><Setting /></el-icon>
        </router-link>
      </div>
    </header>

    <!-- Main Body -->
    <div class="flex flex-1 min-h-0">
      <!-- Sidebar -->
      <div class="w-[280px] bg-card border-r border-line flex flex-col shrink-0">
        <!-- 首页：置顶在会话树上方（用户要求），与右侧菜单项同款高亮 -->
        <router-link to="/dashboard"
                     class="flex items-center gap-2 px-5 py-2.5 mt-1 text-sm shrink-0 transition-colors"
                     :class="route.path === '/dashboard' ? 'text-primary font-semibold' : 'text-ink-2 hover:text-primary'">
          <el-icon><House /></el-icon>
          <span>首页</span>
        </router-link>
        <!-- 会话目录树（Codex 式）：按工作目录分组会话，取代原来的「会话 / 工作目录」两个导航项。
             自身按展开/收起决定是否 flex-1（收起时不吃剩余高度），故外面不再套弹性容器。 -->
        <WorkDirTree class="min-h-0" />

        <el-menu
          :default-active="route.path"
          class="!border-r-0 py-2 shrink-0 overflow-y-auto max-h-[45vh]"
          background-color="transparent"
          router
        >
          <el-menu-item-group v-for="g in menuGroups" :key="g.title">
            <template #title>
              <span class="text-xs text-ink-3">{{ g.title }}</span>
            </template>
            <el-menu-item v-for="item in g.items" :key="item.path" :index="item.path"
                          :class="{ 'is-active-custom': activePath(item.path) }">
              <el-icon><component :is="item.icon" /></el-icon>
              <span>{{ item.title }}</span>
            </el-menu-item>
          </el-menu-item-group>
        </el-menu>

        <!-- Soul 人格：底部紧凑小卡片（2026-11-26 改版）。
             mt-auto 沉底吸住侧栏末尾，卡片本身只占两行小字高度，
             不再用 p-4 大区块把下方顶出一大片空白。 -->
        <div class="mt-auto p-3 shrink-0">
          <div class="flex items-center gap-2.5 px-3 py-2 rounded-lg border border-line bg-page">
            <span class="w-7 h-7 rounded-md bg-primary-soft text-primary flex items-center justify-center shrink-0">
              <el-icon class="text-sm"><User /></el-icon>
            </span>
            <div class="min-w-0 flex-1 leading-tight">
              <div class="text-[10px] text-ink-3">当前人格</div>
              <div class="text-xs text-ink-2 truncate" :title="soulName">{{ soulName }}</div>
            </div>
            <el-icon class="cursor-pointer text-ink-3 hover:text-primary shrink-0 text-sm"
                     title="刷新人格状态" @click="loadStatus"><Refresh /></el-icon>
          </div>
        </div>
      </div>

      <!-- Content -->
      <main class="flex-1 overflow-y-auto p-6 bg-page">
        <router-view v-slot="{ Component }">
          <transition name="fade" mode="out-in">
            <component :is="Component" />
          </transition>
        </router-view>
      </main>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { getStatus } from '@/api/health'
import { useTheme } from '@/composables/useTheme'
import WorkDirTree from '@/components/WorkDirTree.vue'

const route = useRoute()

/** 菜单高亮：精确匹配，或前缀匹配（详情页 /workflow/runs/:id 保持 /workflow 高亮）。 */
function activePath(p: string): boolean {
  return route.path === p || route.path.startsWith(p + '/')
}
const { theme, toggleTheme } = useTheme()

const soulName = ref('default')

async function loadStatus() {
  try {
    const s = await getStatus()
    if (s?.soul) soulName.value = s.soul
  } catch {
    // ignore
  }
}

onMounted(loadStatus)

// 静态分组菜单（IA 定稿：4 组 + 底部 Beta 预留项，见 spec §信息架构）。
// 「会话 / 工作目录」两项已并入上方目录树（树里可直接开旧会话、起新会话、改目录配置），
// 「首页」已上移到侧栏顶部（会话树上方），故均不再在此占位；
// /projects、/session 路由仍可用（后者由目录树与首页的跳转进入）。
const menuGroups = [
  {
    // SuperAgent / Bot 模式（2026-12-04，批次 C）：群是项目边界，Bot 是群里的人，工单是执行单元。
    title: '协作',
    items: [
      { path: '/groups', title: '群', icon: 'ChatLineSquare' },
      { path: '/bots', title: 'Bot 花名册', icon: 'Avatar' },
      { path: '/tickets', title: '工单', icon: 'Tickets' },
    ],
  },
  {
    // 「工作目录」页不只是目录清单：项目偏好、测试助手、目录增删都在这，侧栏树再方便也替代不了
    title: '资源库',
    items: [
      { path: '/projects', title: '工作目录', icon: 'FolderOpened' },
      { path: '/skills', title: '技能库', icon: 'Connection' },
      { path: '/plugins', title: '插件', icon: 'MagicStick' },
      { path: '/widgets', title: '界面部件', icon: 'Grid' },
      // 外部 Agent 管理页（CallExternalAgent 工具配置面，2026-10-21）
      { path: '/external-agents', title: '外部 Agent', icon: 'Promotion' },
      { path: '/knowledge', title: '知识库', icon: 'Document' },
    ],
  },
  {
    title: '记忆',
    items: [
      { path: '/memory', title: '记忆中心', icon: 'Coin' },
      { path: '/profile', title: '用户画像', icon: 'UserFilled' },
      { path: '/soul', title: '人格配置', icon: 'User' },
      { path: '/history', title: '会话历史', icon: 'Clock' },
    ],
  },
  {
    title: '系统',
    items: [
      { path: '/dag', title: '定时任务', icon: 'AlarmClock' },
      // 工作流量产（2026-10-16）：原底部 Beta 占位项转正进菜单；详情页 /workflow/runs/:id
      // 经 activePath 前缀匹配保持高亮。
      { path: '/workflow', title: '工作流编排', icon: 'SetUp' },
      // C-03 自动调度运行页：查看计划任务 attempt 与手动触发 reconcile。
      { path: '/team', title: '自动调度', icon: 'Connection' },
      // 流程编排（2026-10-18）：节点图工作流编辑器（.bma/flows/*.json）；编辑页 /flow/edit 经 activePath 前缀匹配保持高亮。
      { path: '/flow', title: '流程编排', icon: 'Operation' },
      { path: '/settings', title: '系统设置', icon: 'Setting' },
    ],
  },
]
</script>

<style scoped>
.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.2s ease;
}

.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}

:deep(.el-menu-item) {
  border-radius: 8px;
  margin: 0 8px;
  height: 40px;
  line-height: 40px;
}

:deep(.el-menu-item-group__title) {
  padding: 8px 16px 4px;
}

.is-active-custom {
  background-color: var(--bma-primary-soft) !important;
  color: var(--bma-primary) !important;
  font-weight: 600;
}
</style>
