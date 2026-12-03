<script setup lang="ts">
// 群列表页（批次 C2）：群 = 项目边界。
//
// 页面只做三件事：列出现有的群、建新群、进群页。群页里才是成员/工单/群会话。
// **建群不拦截同目录复用**：同项目开需求/修 bug/重构三个群是合理的，后端只回 hint。
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { listGroups, createGroup, archiveGroup, type BotGroup } from '@/api/groups'
import { listBots, type BotSpec } from '@/api/bots'
import { listSessions } from '@/api/session'
import { normDir } from '@/utils/dir'
import WorkDirPicker from '@/components/WorkDirPicker.vue'
import { useRouter } from 'vue-router'

const router = useRouter()
const groups = ref<BotGroup[]>([])
const bots = ref<BotSpec[]>([])
const knownDirs = ref<string[]>([])
const loading = ref(false)
const dialogVisible = ref(false)
const saving = ref(false)

const form = reactive({
  name: '',
  description: '',
  work_dir: '',
  router_bot_id: '',
  bots: [] as string[],
})

const routerCandidates = computed(() => bots.value.filter((b) => b.enabled))
const memberCandidates = computed(() => bots.value.filter((b) => b.enabled))

const botName = computed(() => {
  const m = new Map<string, string>()
  for (const b of bots.value) m.set(b.id, b.name)
  return m
})

function routerName(id: string): string {
  if (!id) return '未指定（默认 bot_router）'
  return botName.value.get(id) || id
}

async function load() {
  loading.value = true
  try {
    const res = await listGroups()
    groups.value = res.groups || []
  } catch (e) {
    ElMessage.error('群列表加载失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    loading.value = false
  }
}

async function loadBots() {
  try {
    const res = await listBots()
    bots.value = res.bots || []
  } catch {
    bots.value = []
  }
}

async function loadDirs() {
  try {
    const sessions = await listSessions(1000)
    const map = new Map<string, string>()
    for (const s of sessions) {
      const d = s.work_dir || ''
      if (!d) continue
      map.set(normDir(d), d)
    }
    knownDirs.value = Array.from(map.values())
  } catch {
    knownDirs.value = []
  }
}

function openCreate() {
  form.name = ''
  form.description = ''
  form.work_dir = ''
  form.router_bot_id = ''
  form.bots = []
  dialogVisible.value = true
}

async function save() {
  if (!form.name.trim()) {
    ElMessage.warning('群名不能为空')
    return
  }
  saving.value = true
  try {
    const res = await createGroup({
      name: form.name.trim(),
      description: form.description.trim(),
      work_dir: form.work_dir.trim(),
      router_bot_id: form.router_bot_id,
      bots: form.bots,
    })
    dialogVisible.value = false
    if (res.member_errors?.length) {
      ElMessage.warning('群已建好，但部分 Bot 未拉入：' + res.member_errors.slice(0, 3).join('；'))
    } else {
      ElMessage.success('群已创建')
    }
    if (res.existing?.length) {
      ElMessage.info(`该工作目录下已有 ${res.existing.length} 个群（同目录多群是允许的）`)
    }
    await load()
    if (res.group?.id) router.push(`/groups/${res.group.id}`)
  } catch (e) {
    ElMessage.error('建群失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    saving.value = false
  }
}

async function remove(g: BotGroup) {
  try {
    await archiveGroup(g.id)
    ElMessage.success('已归档群')
    await load()
  } catch (e) {
    ElMessage.error('归档失败：' + (e instanceof Error ? e.message : String(e)))
  }
}

onMounted(() => {
  load()
  loadBots()
  loadDirs()
})
</script>

<template>
  <div class="p-6 h-full overflow-y-auto text-ink">
    <div class="flex items-center justify-between mb-4 gap-3 flex-wrap">
      <div>
        <h2 class="text-lg font-bold text-ink">群</h2>
        <p class="text-xs text-ink-2 mt-1">
          群是项目边界：工单只能落在群目录里，总管只能派群成员。在群页里和总管说话、看工单进度。
        </p>
      </div>
      <div class="flex items-center gap-2">
        <el-button plain class="!bg-transparent !border-line !text-ink" :loading="loading" @click="load">
          <el-icon class="mr-1"><Refresh /></el-icon> 刷新
        </el-button>
        <el-button type="primary" @click="openCreate">
          <el-icon class="mr-1"><Plus /></el-icon> 新建群
        </el-button>
      </div>
    </div>

    <div class="grid gap-4 md:grid-cols-2 xl:grid-cols-3 items-stretch">
      <el-card v-for="g in groups" :key="g.id" class="!border-line !bg-card group-card" shadow="never">
        <div class="flex items-start gap-3">
          <div class="w-9 h-9 rounded-lg bg-page border border-line flex items-center justify-center text-sm font-bold shrink-0">
            {{ g.name.slice(0, 2) }}
          </div>
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2 flex-wrap">
              <span class="font-bold text-ink truncate">{{ g.name }}</span>
              <el-tag v-if="g.archived" size="small" effect="plain" type="info">已归档</el-tag>
            </div>
            <p class="text-[11px] text-ink-2 mt-0.5 font-mono truncate" :title="g.work_dir">{{ g.work_dir || '未指定工作目录' }}</p>
          </div>
          <el-dropdown trigger="click" class="shrink-0">
            <el-button text>···</el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item @click="router.push(`/groups/${g.id}`)">进入群</el-dropdown-item>
                <el-dropdown-item divided @click="remove(g)">归档</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>

        <p v-if="g.description" class="text-xs text-ink-2 mt-2 line-clamp-2 min-h-[2em]">{{ g.description }}</p>

        <div class="mt-3 pt-2 border-t border-line text-[11px] text-ink-2 space-y-1">
          <div class="truncate">总管：{{ routerName(g.router_bot_id) }}</div>
          <div class="truncate" :title="g.project_key">项目键：{{ g.project_key || '-' }}</div>
        </div>

        <div class="mt-3 flex justify-end">
          <el-button size="small" type="primary" plain @click="router.push(`/groups/${g.id}`)">进入群</el-button>
        </div>
      </el-card>
    </div>

    <div v-if="!loading && !groups.length" class="text-center text-sm text-ink-2 py-16">
      <p>还没有群。</p>
      <p class="mt-2">先建一个群（选一个已存在的工作目录），再拉几个 Bot 进去，就可以和总管说话了。</p>
    </div>

    <!-- 建群 -->
    <el-dialog :model-value="dialogVisible" title="新建群" width="640px" :close-on-click-modal="false" @update:model-value="dialogVisible = $event">
      <div class="space-y-3">
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="text-xs text-ink-2">群名 *</label>
            <el-input v-model="form.name" placeholder="如「官网重构」「支付联调」" />
          </div>
          <div>
            <label class="text-xs text-ink-2">群总管</label>
            <el-select v-model="form.router_bot_id" class="!w-full" clearable placeholder="默认 bot_router">
              <el-option v-for="b in routerCandidates" :key="b.id" :value="b.id" :label="b.name" />
            </el-select>
          </div>
        </div>

        <div>
          <label class="text-xs text-ink-2">一句话说明</label>
          <el-input v-model="form.description" placeholder="这个群在做什么" />
        </div>

        <div>
          <label class="text-xs text-ink-2">工作目录（必须已存在；工单只能落在这个目录里）</label>
          <WorkDirPicker v-model="form.work_dir" placeholder="选择已存在的工作目录" :existing="knownDirs" />
        </div>

        <div>
          <label class="text-xs text-ink-2">拉入 Bot（可稍后在本群页里再拉）</label>
          <el-select v-model="form.bots" multiple filterable class="!w-full" placeholder="选择 Bot">
            <el-option v-for="b in memberCandidates" :key="b.id" :value="b.id" :label="`${b.name}${b.description ? ' · ' + b.description : ''}`" />
          </el-select>
        </div>

        <p class="text-[11px] text-ink-2">
          提示：同一工作目录允许多个群；总管只能在这个群的成员里挑人执行工单，挑不到就说明"该拉人"。
        </p>
      </div>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="save">创建</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.line-clamp-2 {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.group-card {
  transition: box-shadow 0.15s ease, border-color 0.15s ease;
}
.group-card:hover {
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.08);
  border-color: var(--bma-primary, #409eff) !important;
}
</style>
