import { createRouter, createWebHistory, RouteRecordRaw } from 'vue-router'
import Layout from '@/layout/index.vue'

const routes: Array<RouteRecordRaw> = [
  {
    path: '/',
    component: Layout,
    // 落地即路由（S4，2026-12-06）：进页面直接说需求。
    // 以前落地是 /groups（按默认目录 ensure 一个群再进去），群降级为协作房间后
    // 那条路没了 —— 这里落到独立的空态页（设计图 A 屏）。
    redirect: '/router',
    children: [
      {
        path: 'dashboard',
        name: 'Dashboard',
        component: () => import('@/views/dashboard/index.vue'),
        meta: { title: '首页', icon: 'House' }
      },
      {
        // 会话页：对话 / 监控同一页两视图，?view=chat|monitor 切换（缺省 chat）
        path: 'session',
        name: 'Session',
        component: () => import('@/views/session/index.vue'),
        meta: { title: '会话', icon: 'ChatDotRound', bleed: true }
      },
      {
        path: 'projects',
        name: 'Projects',
        component: () => import('@/views/projects/index.vue'),
        meta: { title: '工作目录', icon: 'FolderOpened', bleed: true }
      },
      // SuperAgent / Bot 模式（2026-12-04，批次 C）：群 / 花名册 / 工单。
      // 群聊页（微信群式）：/groups 未选中、/groups/:id 选中，同一页面；选中态可分享/刷新恢复。
      {
        // 路由入口页（S4，设计图 A 屏）：居中单栏 + 输入框，不要求先建群/选项目。
        // 提交后建 kind=router_home 的会话并跳会话页。
        path: 'router',
        name: 'Router',
        component: () => import('@/views/router/index.vue'),
        meta: { title: '路由', icon: 'Compass' }
      },
      {
        // 存量地址别名（S7）：/supervisor 是群聊时代的总管入口名。
        // 现在「总管」改叫「路由」，这个路径只作书签兼容——保留重定向，
        // 不新增页面（删掉会让用户的老书签 404，代价比留一行大）。
        path: 'supervisor',
        name: 'Supervisor',
        redirect: '/router',
      },
      {
        path: 'groups',
        name: 'Groups',
        component: () => import('@/views/groups/index.vue'),
        meta: { title: '群聊', icon: 'ChatDotRound', bleed: true }
      },
      {
        path: 'groups/:id',
        name: 'GroupChat',
        component: () => import('@/views/groups/index.vue'),
        meta: { title: '群聊', icon: 'ChatDotRound' }
      },
      {
        path: 'bots',
        name: 'Bots',
        component: () => import('@/views/bots/index.vue'),
        meta: { title: '花名册', icon: 'Avatar', bleed: true }
      },
      {
        // Worker 对话页（2026-12-07）：用户「进单个 Bot 就像正常对话」的落点。
        // 聊天记录 = 这个 Worker 干过的任务（工单）流水，往上滑加载更早的。
        // ?bot=<id>；与 workers/detail 的区别：detail 是单张单的详情（报告卡
        // 「前往详细报告」落点），chat 是**这个人的全部履历**（花名册点进去）。
        path: 'workers/chat',
        name: 'WorkerChat',
        component: () => import('@/views/workers/chat.vue'),
        meta: { title: 'Worker', icon: 'Avatar', bleed: true }
      },
      {
        // Worker 详情（S2，2026-12-06）：报告卡的「前往详细报告 ›」落点。
        // ?bot=<id>&ticket=<id>，同页切项目（project_key）不换路由。
        path: 'workers/detail',
        name: 'WorkerDetail',
        component: () => import('@/views/workers/detail.vue'),
        meta: { title: 'Worker', icon: 'Avatar' }
      },
      {
        path: 'router-tasks',
        name: 'RouterTasks',
        component: () => import('@/views/tickets/routerTasks.vue'),
        meta: { title: '路由任务', icon: 'Tickets' }
      },
      {
        path: 'tickets',
        name: 'Tickets',
        component: () => import('@/views/tickets/index.vue'),
        meta: { title: '工单', icon: 'Tickets', bleed: true }
      },
      {
        path: 'skills',
        name: 'Skills',
        component: () => import('@/views/skills/index.vue'),
        meta: { title: '技能库', icon: 'Connection' }
      },
      {
        path: 'plugins',
        name: 'Plugins',
        component: () => import('@/views/plugins/index.vue'),
        meta: { title: '插件', icon: 'MagicStick' }
      },
      {
        path: 'widgets',
        name: 'Widgets',
        component: () => import('@/views/widgets/index.vue'),
        meta: { title: '界面部件', icon: 'Grid' }
      },
      {
        // 外部 Agent 管理页（CallExternalAgent 工具的配置面）
        path: 'external-agents',
        name: 'ExternalAgents',
        component: () => import('@/views/external-agents/index.vue'),
        meta: { title: '外部 Agent', icon: 'Promotion' }
      },
      {
        path: 'knowledge',
        name: 'Knowledge',
        component: () => import('@/views/knowledge/index.vue'),
        meta: { title: '知识库', icon: 'Document' }
      },
      {
        path: 'memory',
        name: 'Memory',
        component: () => import('@/views/memory/index.vue'),
        meta: { title: '记忆中心', icon: 'Coin' }
      },
      {
        path: 'profile',
        name: 'Profile',
        component: () => import('@/views/profile/index.vue'),
        meta: { title: '用户画像', icon: 'UserFilled' }
      },
      {
        path: 'soul',
        name: 'Soul',
        component: () => import('@/views/soul/index.vue'),
        meta: { title: '人格配置', icon: 'User' }
      },
      {
        path: 'history',
        name: 'History',
        component: () => import('@/views/history/index.vue'),
        meta: { title: '会话历史', icon: 'Clock' }
      },
      {
        path: 'dag',
        name: 'Dag',
        component: () => import('@/views/dag/index.vue'),
        meta: { title: '定时任务', icon: 'AlarmClock' }
      },
      {
        // 模型配置模块（2026-12-19）：模型清单 / 测试连接 / 角色备胎链 / Bot 模型。
        path: 'models',
        name: 'Models',
        component: () => import('@/views/models/index.vue'),
        meta: { title: '模型配置', icon: 'Cpu' }
      },
      {
        path: 'settings',
        name: 'Settings',
        component: () => import('@/views/settings/index.vue'),
        meta: { title: '系统设置', icon: 'Setting' }
      },
      {
        path: 'workflow',
        name: 'Workflow',
        component: () => import('@/views/workflow/index.vue'),
        meta: { title: '工作流编排', icon: 'SetUp' }
      },
      {
        // 运行详情（名册×阶段网格 + 联系表审查 + 回灌配方）；扁平兄弟路由与其余页面一致。
        path: 'workflow/runs/:id',
        name: 'WorkflowRun',
        component: () => import('@/views/workflow/RunDetail.vue'),
        meta: { title: '工作流运行', icon: 'SetUp' }
      },
      {
        // C-03 自动调度运行页：按会话查看 attempt 状态并手动触发 reconcile。
        path: 'team',
        name: 'TeamAutoDispatch',
        component: () => import('@/views/team/index.vue'),
        meta: { title: '自动调度', icon: 'Connection' }
      },
      {
        path: 'flow',
        name: 'Flow',
        component: () => import('@/views/flow/index.vue'),
        meta: { title: '流程编排', icon: 'Operation' }
      },
      {
        // 流程可视化编辑器；?workdir=&id=|new=1 进入，不进侧栏菜单（经 activePath 前缀匹配保持 /flow 高亮）。
        path: 'flow/edit',
        name: 'FlowEditor',
        component: () => import('@/views/flow/FlowEditor.vue'),
        meta: { title: '流程编辑', icon: 'Operation' }
      }
    ]
  },
  // 旧路由兼容：/chat 并入 /session（保留 ?id=）；/project-prefs 并入 /projects
  { path: '/chat', redirect: (to) => ({ path: '/session', query: to.query }) },
  { path: '/project-prefs', redirect: '/projects' }
]

const router = createRouter({
  history: createWebHistory(),
  routes
})

export default router
