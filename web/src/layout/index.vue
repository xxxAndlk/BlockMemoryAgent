<script setup lang="ts">
// 应用外壳（现代工作台）：左侧导航栏 + 右侧「顶栏 + 内容区」。
// 顶栏只放当前页面的标题与全局动作（主题 / 设置），页面自身的工具栏留在页面里，
// 避免「顶栏一堆按钮 + 页面又一行按钮」的双层重复。
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { getStatus } from '@/api/health'
import { useTheme } from '@/composables/useTheme'

const route = useRoute()

/** 全屏页：根节点带 .wb-bleed 的那几个（会话 / 花名册 / 工单 / 群聊 / Worker 对话 / 工作目录）。
 *
 * 这类页面自己内部有 `flex-1 overflow-y-auto` 的滚动区，外层 <main> 不能再滚，
 * 也不能给内边距——否则两层滚动并存，内层算不出可用高度（实测气泡跑到 top:-1309），
 * 顶部内容会被头部遮住（2026-12-07 用户截图）。
 *
 * 用路径判断而不是 route.meta：meta 自定义字段需要扩展 RouteMeta 类型，
 * 这点收益不值得为此加一份类型声明。 */
const bleedPage = computed(() =>
  /^\/(session|bots|tickets|groups|projects|workers\/chat)/.test(route.path),
)
const { theme, toggleTheme } = useTheme()

const soulName = ref('default')
const navOpen = ref(true)

async function loadStatus() {
  try {
    const s = await getStatus()
    if (s?.soul) soulName.value = s.soul
  } catch {
    // ignore：后端未起时侧栏不报错
  }
}
onMounted(loadStatus)

/** 菜单高亮：精确匹配，或前缀匹配（详情页 /workflow/runs/:id 保持 /workflow 高亮）。 */
function activePath(p: string): boolean {
  return route.path === p || route.path.startsWith(p + '/')
}

// 静态分组菜单。**严格按 design/sa/out/final.svg 的侧栏结构**：
//   路由（置顶，独立一项）→ Worker / 任务 / 协作 / 资源库 / 记忆 / 系统
// 设计稿里**没有「会话」这一项**——会话是路由页发起的对话的载体，不是导航目的地。
// 旧的侧栏会话目录树（WorkDirTree，按工作目录分组列会话）已移除：
//   · 它把"会话"抬成一等公民，与"路由是唯一入口"的新架构冲突；
//   · 历史会话在「记忆 › 会话历史」里照样找得到（路由页底部也列最近几条）。
// /projects、/session、/history 路由仍可用（经首页/报告卡/会话历史跳转进入）。
// 「外部 Agent」（/external-agents）与「自动调度」（/team）**从侧栏移出**：
//   设计稿的侧栏里没有这两项（资源库 6 项 / 系统 4 项），加进去会把 900px 高的屏
//   撑出滚动条、且它们本来就是低频配置面。路由仍可用——
//   外部 Agent 配置并入「插件」页的入口，自动调度并入「定时任务」页的入口。
// 侧栏重排（S2，2026-12-06，按设计图 A–J 屏）：
//   「路由」置顶（唯一的用户入口）→「Worker」花名册 →「任务」全部任务
//   →「协作」协作群 → 资源库 / 记忆 / 系统。
// 群从"项目边界"降级为"协作房间"，「花名册」是 Worker 的目录页，
// 详情在 /workers/detail（不在侧栏占位，经花名册或报告卡进入）。
const menuGroups = [
  {
    // Worker = 干活的人。花名册是它的入口；详情页（报告/过程/对话/历史）由报告卡进入。
    title: 'Worker',
    items: [
      { path: '/bots', title: '花名册', icon: 'Avatar' },
    ],
  },
  {
    // 任务 = 派出去的单。工单页是"全部任务"视图（含筛选与验收）。
    title: '任务',
    items: [
      { path: '/router-tasks', title: '路由任务', icon: 'Compass' },
      { path: '/tickets', title: '子任务', icon: 'Tickets' },
    ],
  },
  {
    // 协作群：多个 Worker 一起干一件事时才建，不再是项目边界。
    title: '协作',
    items: [
      { path: '/groups', title: '协作群', icon: 'ChatLineRound' },
    ],
  },
  {
    // 「工作目录」页不只是目录清单：项目偏好、测试助手、目录增删都在这，侧栏树再方便也替代不了
    title: '资源库',
    items: [
      { path: '/dashboard', title: '首页', icon: 'House' },
      { path: '/projects', title: '工作目录', icon: 'FolderOpened' },
      { path: '/skills', title: '技能库', icon: 'Connection' },
      { path: '/plugins', title: '插件', icon: 'MagicStick' },
      { path: '/widgets', title: '界面部件', icon: 'Grid' },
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
      // 模型配置（2026-12-19）：模型清单/测试连接/角色备胎/Bot 模型。
      { path: '/models', title: '模型配置', icon: 'Cpu' },
      // 工作流量产（2026-10-16）：原底部 Beta 占位项转正进菜单；详情页 /workflow/runs/:id
      // 经 activePath 前缀匹配保持高亮。
      { path: '/workflow', title: '工作流编排', icon: 'SetUp' },
      // 流程编排（2026-10-18）：节点图工作流编辑器（.bma/flows/*.json）；编辑页 /flow/edit 经 activePath 前缀匹配保持高亮。
      { path: '/flow', title: '流程编排', icon: 'Operation' },
      { path: '/settings', title: '系统设置', icon: 'Setting' },
    ],
  },
]

/** 顶栏标题：取当前导航项的标题；未命中（详情页）时回落到静态映射。 */
const pageTitle = computed(() => {
  for (const g of menuGroups) {
    for (const it of g.items) {
      if (activePath(it.path)) return it.title
    }
  }
  if (activePath('/dashboard')) return '首页'
  if (activePath('/workers')) return 'Worker'
  if (activePath('/router')) return '路由'
  if (activePath('/groups')) return '协作群'
  return 'BlockMemoryAgent'
})

/** 顶栏副标题：路径对应的分组名，给用户一个「我在哪一组」的定位。 */
const pageGroup = computed(() => {
  for (const g of menuGroups) {
    if (g.items.some((it) => activePath(it.path))) return g.title
  }
  if (activePath('/session')) return '路由'
  if (activePath('/dashboard')) return '资源库'
  return ''
})
</script>

<template>
  <div class="wb-ambient flex h-screen w-full overflow-hidden text-ink">
    <!-- ============ 侧栏 ============ -->
    <aside
      class="wb-side shrink-0 flex flex-col transition-[width] duration-150"
      :class="navOpen ? 'w-sidebar' : 'w-[52px]'"
    >
      <!-- 品牌行：与顶栏同高，底边对齐成一条通栏线 -->
      <div class="h-header shrink-0 flex items-center gap-2 px-3 border-b border-line">
        <router-link
          to="/dashboard"
          class="flex items-center gap-2 min-w-0 flex-1 rounded-sm py-1 px-1 hover:bg-hover transition-colors"
          title="BlockMemoryAgent"
        >
          <span class="w-6 h-6 rounded-sm bg-primary text-on-primary flex items-center justify-center shrink-0">
            <el-icon class="text-sm"><Grid /></el-icon>
          </span>
          <span v-if="navOpen" class="text-sm font-semibold tracking-tight truncate">BlockMemory</span>
        </router-link>
        <button
          type="button"
          class="wb-icon-btn shrink-0"
          :title="navOpen ? '收起侧栏' : '展开侧栏'"
          @click="navOpen = !navOpen"
        >
          <el-icon class="text-sm"><ArrowLeft v-if="navOpen" /><ArrowRight v-else /></el-icon>
        </button>
      </div>

      <!-- 路由：唯一的主入口，置顶（SuperAgent 架构，设计稿 A 屏）。
           用户在这说需求，它拆活、找 Worker、盯做完，最后给一句话结论。
           独立于分组之上（不归任何一组）——它是入口，其余都是它派出去的东西。 -->
      <nav class="shrink-0 px-2 pt-2">
        <router-link
          to="/router"
          class="nav-item"
          :class="activePath('/router') ? 'nav-item-on' : ''"
          title="路由：说需求，它拆活、找人、盯做完，最后给你一句话结论"
        >
          <el-icon class="nav-icon"><Compass /></el-icon>
          <span v-if="navOpen" class="truncate">路由</span>
        </router-link>
      </nav>

      <!-- 分组导航 -->
      <nav class="flex-1 min-h-0 overflow-y-auto px-2 pb-2">
        <template v-if="navOpen">
          <!-- 分组间距按设计稿 A 屏量出来的值：组标题 11px、标题到首项 28.6px、
               项间 34px、组间 33.4px。26 项 + 6 组标题正好落在 900px 高的屏内，
               不出滚动条——侧栏出滚动条等于把导航变成"需要翻找"的东西。 -->
          <div v-for="g in menuGroups" :key="g.title" class="mt-[8px] first:mt-[5px]">
            <div class="px-2 pb-[4px] text-[11px] leading-[1.6] font-medium text-ink-3 select-none">{{ g.title }}</div>
            <router-link
              v-for="item in g.items"
              :key="item.path"
              :to="item.path"
              class="nav-item"
              :class="activePath(item.path) ? 'nav-item-on' : ''"
              :title="item.title"
            >
              <el-icon class="nav-icon"><component :is="item.icon" /></el-icon>
              <span class="truncate">{{ item.title }}</span>
            </router-link>
          </div>
        </template>
        <!-- 收起态：只留图标，纵向排开 -->
        <template v-else>
          <div class="mt-2 space-y-0.5">
            <router-link
              v-for="item in menuGroups.flatMap((g) => g.items)"
              :key="item.path"
              :to="item.path"
              class="nav-item justify-center px-0"
              :class="activePath(item.path) ? 'nav-item-on' : ''"
              :title="item.title"
            >
              <el-icon class="nav-icon"><component :is="item.icon" /></el-icon>
            </router-link>
          </div>
        </template>
      </nav>

      <!-- Soul 人格：底部紧凑小卡片，mt-auto 沉底 -->
      <div v-if="navOpen" class="mt-auto shrink-0 p-2 border-t border-line">
        <div class="flex items-center gap-2 px-2 py-1.5 rounded-sm hover:bg-hover transition-colors">
          <span class="w-6 h-6 rounded-sm bg-sunken text-ink-2 flex items-center justify-center shrink-0">
            <el-icon class="text-xs"><User /></el-icon>
          </span>
          <div class="min-w-0 flex-1 leading-tight">
            <div class="text-[10px] text-ink-3">当前人格</div>
            <div class="text-xs text-ink-2 truncate" :title="soulName">{{ soulName }}</div>
          </div>
          <button
            type="button"
            class="wb-icon-btn shrink-0 !w-6 !h-6"
            title="刷新人格状态"
            @click="loadStatus"
          >
            <el-icon class="text-xs"><Refresh /></el-icon>
          </button>
        </div>
      </div>
    </aside>

    <!-- ============ 右侧：顶栏 + 内容 ============ -->
    <div class="flex-1 flex flex-col min-w-0 min-h-0">
      <header class="h-header shrink-0 flex items-center gap-3 px-5 border-b border-line/80">
        <div class="flex items-center gap-2 min-w-0 flex-1">
          <span v-if="pageGroup" class="text-xs text-ink-3 shrink-0">{{ pageGroup }}</span>
          <span v-if="pageGroup" class="text-ink-3 text-xs shrink-0">/</span>
          <h1 class="text-sm font-semibold tracking-tight text-ink truncate">{{ pageTitle }}</h1>
        </div>

        <!-- 全局动作：只放主题与设置，页面级动作留在页面里 -->
        <div class="flex items-center gap-0.5 shrink-0">
          <button
            type="button"
            class="wb-icon-btn"
            :title="theme === 'light' ? '切换到深色' : '切换到浅色'"
            @click="toggleTheme"
          >
            <el-icon class="text-sm"><Moon v-if="theme === 'light'" /><Sunny v-else /></el-icon>
          </button>
          <router-link to="/settings" class="wb-icon-btn" title="系统设置">
            <el-icon class="text-sm"><Setting /></el-icon>
          </router-link>
        </div>
      </header>

      <!-- 内容区：默认给 20px 内边距并整体滚动（未改造的页面沿用这个口径）；
           要做「通栏双栏」的页面在根节点加 .wb-bleed 抵消内边距、自己管内滚。

           全屏页（bleedPage）**外层不许滚**：.wb-bleed 用负 margin 抵消 p-5，
           它是 `height: calc(100% + 40px)`，若 main 仍可滚，就同时存在两层滚动，
           内层那个 `flex-1 overflow-y-auto` 会算出 clientHeight≈scrollHeight（滚不动），
           而内容早就溢出到容器上方了——2026-12-07 用户截图里顶部消息被头部切掉，
           就是这个。全屏页自己管内滚，外层只负责给高度。 -->
      <main
        class="flex-1 min-h-0 min-w-0"
        :class="bleedPage ? 'overflow-hidden' : 'overflow-y-auto p-5'"
      >
        <router-view v-slot="{ Component }">
          <transition name="fade" mode="out-in">
            <component :is="Component" />
          </transition>
        </router-view>
      </main>
    </div>
  </div>
</template>

<style scoped>
/* 导航项：34px 行高（设计稿）、6px 圆角、图标列定宽。
   选中态按设计稿 A 屏：强调底 + 1px 描边 + 左侧 2.5px 竖条，
   三重编码（颜色+描边+形状）——只靠底色在低对比屏上认不出来。 */
.nav-item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 32px;
  padding: 0 8px;
  border-radius: var(--bma-radius-sm);
  border: 1px solid transparent;
  font-size: 13px;
  color: var(--bma-text-2);
  transition: background-color 0.12s ease, color 0.12s ease, border-color 0.12s ease;
}
.nav-item:hover {
  background: var(--bma-hover);
  color: var(--bma-text);
}
.nav-item-on,
.nav-item-on:hover {
  background: var(--bma-primary-soft);
  border-color: color-mix(in srgb, var(--bma-primary) 30%, transparent);
  color: var(--bma-primary);
  font-weight: 500;
}
.nav-item-on::before {
  content: "";
  position: absolute;
  left: -1px;
  top: 7px;
  bottom: 7px;
  width: 2.5px;
  border-radius: 0 2px 2px 0;
  background: var(--bma-primary);
}
.nav-icon {
  flex-shrink: 0;
  font-size: 15px;
  width: 18px;
  text-align: center;
}
</style>
