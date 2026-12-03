<script setup lang="ts">
// CreateGroupDialog.vue 建群（微信群式「发起群聊」）：群名 + 选目录 + 勾成员 + 选总管。
// 同目录已有群不拦截（后端只回 hint）。
import { computed, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { createGroup, type BotGroup } from '@/api/groups'
import { listBots, type BotSpec } from '@/api/bots'
import { listSessions } from '@/api/session'
import { normDir } from '@/utils/dir'
import WorkDirPicker from '@/components/WorkDirPicker.vue'
import BotAvatar from '@/components/BotAvatar.vue'

const visible = defineModel<boolean>('visible', { default: false })
const emit = defineEmits<{ created: [group: BotGroup] }>()

const bots = ref<BotSpec[]>([])
const knownDirs = ref<string[]>([])
const saving = ref(false)

const form = reactive({ name: '', description: '', work_dir: '', router_bot_id: '', bots: [] as string[] })
const candidates = computed(() => bots.value.filter((b) => b.enabled))
const botMap = computed(() => new Map(bots.value.map((b) => [b.id, b])))

watch(visible, async (v) => {
  if (!v) return
  form.name = ''
  form.description = ''
  form.work_dir = ''
  form.router_bot_id = ''
  form.bots = []
  if (!bots.value.length) {
    try { bots.value = (await listBots()).bots || [] } catch { bots.value = [] }
  }
  if (!knownDirs.value.length) {
    try {
      const sessions = await listSessions(1000)
      const map = new Map<string, string>()
      for (const s of sessions) {
        const d = s.work_dir || ''
        if (d) map.set(normDir(d), d)
      }
      knownDirs.value = Array.from(map.values())
    } catch { knownDirs.value = [] }
  }
})

function toggleBot(id: string) {
  const i = form.bots.indexOf(id)
  if (i >= 0) {
    form.bots.splice(i, 1)
    if (form.router_bot_id === id) form.router_bot_id = ''
  } else form.bots.push(id)
}

async function save() {
  if (!form.name.trim()) { ElMessage.warning('群名不能为空'); return }
  if (!form.work_dir.trim()) { ElMessage.warning('选一个工作目录：群是项目边界，工单只能落在这个目录里'); return }
  saving.value = true
  try {
    const res = await createGroup({
      name: form.name.trim(),
      description: form.description.trim(),
      work_dir: form.work_dir.trim(),
      router_bot_id: form.router_bot_id,
      bots: form.bots,
    })
    if (res.member_errors?.length) ElMessage.warning('群已建好，但部分 Bot 未拉入：' + res.member_errors.slice(0, 3).join('；'))
    else ElMessage.success('群已创建')
    if (res.existing?.length) ElMessage.info(`该目录下已有 ${res.existing.length} 个群（同目录多群是允许的）`)
    visible.value = false
    emit('created', res.group)
  } catch (e) {
    ElMessage.error('建群失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <el-dialog v-model="visible" title="发起群聊" width="560px" :close-on-click-modal="false" append-to-body>
    <div class="space-y-4">
      <div>
        <label class="text-xs text-ink-2">群名 *</label>
        <el-input v-model="form.name" placeholder="例：首页改版项目群" maxlength="40" show-word-limit />
      </div>
      <div>
        <label class="text-xs text-ink-2">项目目录 *（必须是已存在的目录；群里的工单只能落在这里）</label>
        <WorkDirPicker v-model="form.work_dir" :existing="knownDirs" placeholder="选择项目目录" class="mt-1 w-full" />
      </div>
      <div>
        <label class="text-xs text-ink-2">群说明（可选）</label>
        <el-input v-model="form.description" type="textarea" :rows="2" placeholder="这个群是为了做什么" />
      </div>
      <div>
        <label class="text-xs text-ink-2">拉谁进群（已勾 {{ form.bots.length }} 人）</label>
        <div class="mt-1.5 flex flex-wrap gap-2">
          <button
            v-for="b in candidates"
            :key="b.id"
            type="button"
            class="flex items-center gap-2 rounded-full border px-2.5 py-1 text-xs transition-colors"
            :class="form.bots.includes(b.id) ? 'border-primary bg-primary-soft text-ink' : 'border-line bg-card text-ink-2 hover:border-primary/50'"
            @click="toggleBot(b.id)"
          >
            <BotAvatar :name="b.name" :avatar="b.avatar" :size="20" />
            {{ b.name }}
          </button>
        </div>
      </div>
      <div>
        <label class="text-xs text-ink-2">群总管（接你的话、开单、派工的人；只能是群成员）</label>
        <el-select v-model="form.router_bot_id" class="!w-full mt-1" placeholder="默认使用系统总管">
          <el-option v-for="id in form.bots" :key="id" :value="id" :label="botMap.get(id)?.name || id" />
        </el-select>
      </div>
    </div>
    <template #footer>
      <el-button @click="visible = false">取消</el-button>
      <el-button type="primary" :loading="saving" @click="save">创建</el-button>
    </template>
  </el-dialog>
</template>
