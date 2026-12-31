<template>
  <Modal v-model="visible" :title="`项目成员 · ${project?.name || ''}`">
    <div class="space-y-4">
      <p class="rounded-xl border border-border bg-muted/50 px-3.5 py-2.5 text-xs leading-5 text-muted-foreground">
        绑定后该账号只能查看与操作<span class="font-medium text-foreground">所绑定项目</span>的数据。
        权限级别：<span class="font-medium text-foreground">管理</span>（可新增/编辑/删除/导入）＞
        <span class="font-medium text-foreground">编辑</span>（可新增/编辑，不能删除）＞
        <span class="font-medium text-foreground">只读</span>（只能查看）。
      </p>

      <template v-if="project">
        <div v-if="!canManage" class="rounded-xl border border-amber-400/40 bg-amber-400/10 px-3.5 py-2.5 text-xs text-amber-700 dark:text-amber-200">
          当前账号只能查看项目成员；绑定/调整权限需要台账管理者或具有「用户管理」权限的管理员。
        </div>

        <!-- 已绑定成员 -->
        <div>
          <div class="mb-1.5 flex items-center justify-between">
            <span class="text-sm font-semibold text-foreground">已绑定成员</span>
            <span class="text-[11px] text-muted-foreground">{{ project.members.length }} 人</span>
          </div>
          <div v-if="project.members.length === 0" class="rounded-xl border border-dashed border-border py-6 text-center text-xs text-muted-foreground">
            该项目还没有绑定负责成员。
          </div>
          <div v-else class="divide-y divide-border overflow-hidden rounded-xl border border-border">
            <div v-for="m in project.members" :key="m.user_id" class="flex items-center justify-between gap-2 px-3 py-2.5">
              <div class="min-w-0 flex-1">
                <div class="truncate text-sm font-medium text-foreground">{{ m.display_name || m.username }}</div>
                <div class="truncate text-[11px] text-muted-foreground">@{{ m.username }}</div>
              </div>
              <select
                v-if="canManage"
                class="input-field !w-28 !shrink-0 !py-1.5 !text-xs"
                :value="m.level === 'none' ? '' : m.level"
                :disabled="busyId === m.user_id"
                :aria-label="`${m.username} 的权限级别`"
                @change="changeLevel(m, ($event.target as HTMLSelectElement).value)"
              >
                <option value="" disabled>无权限</option>
                <option value="manage">管理</option>
                <option value="edit">编辑</option>
                <option value="view">只读</option>
              </select>
              <span v-else class="badge !px-2 !py-0.5 text-[11px]" :class="levelBadgeClass(m.level)">{{ levelLabel(m.level) }}</span>
              <button
                v-if="canManage"
                type="button"
                class="shrink-0 rounded-lg px-2 py-1 text-xs font-semibold text-destructive hover:bg-destructive/10 disabled:opacity-50"
                :disabled="busyId === m.user_id"
                @click="askRemove(m)"
              >移除</button>
            </div>
          </div>
        </div>

        <!-- 添加绑定 -->
        <form v-if="canManage" class="space-y-2 rounded-xl border border-border p-3" novalidate @submit.prevent="addBinding">
          <div class="text-sm font-semibold text-foreground">绑定新成员</div>
          <div class="grid gap-2 sm:grid-cols-[1fr_7rem]">
            <select v-model.number="newUserId" class="input-field !py-2 !text-sm" aria-label="选择账号">
              <option :value="0">选择要绑定的账号</option>
              <option v-for="u in candidateUsers" :key="u.id" :value="u.id">
                {{ u.display_name || u.username }}（@{{ u.username }}）
              </option>
            </select>
            <select v-model="newLevel" class="input-field !py-2 !text-sm" aria-label="权限级别">
              <option value="manage">管理</option>
              <option value="edit">编辑</option>
              <option value="view">只读</option>
            </select>
          </div>
          <div class="flex items-center justify-between gap-2">
            <span class="text-[11px] leading-4 text-muted-foreground">
              权限级别按账号统一生效；若该账号已绑定其他项目，会一并按本次级别生效。
            </span>
            <button type="submit" class="btn-brand !shrink-0 !px-4 !py-1.5 text-xs" :disabled="!newUserId || binding">
              {{ binding ? '绑定中…' : '绑定' }}
            </button>
          </div>
          <p v-if="candidateUsers.length === 0" class="text-[11px] text-muted-foreground">
            所有可用账号都已绑定到该项目。
          </p>
        </form>
      </template>
    </div>
  </Modal>

  <ConfirmDialog
    v-model="confirmOpen"
    :title="`移除「${removeTarget?.username || ''}」的绑定？`"
    :message="`移除后该账号将不再负责「${project?.name || ''}」项目；若他不再负责任何其他项目，其业务权限会被清空（可在项目维护中重新绑定授权）。`"
    confirm-text="移除"
    confirm-type="danger"
    @confirm="doRemove"
  />
</template>

<script setup lang="ts">
// 项目成员绑定弹窗（2026-12-31）：把「用户 × 项目」的管理/编辑/只读权限直接挂在项目维护页里。
// 底层复用现有权限模型：项目名写入 user_orgs.projects 白名单，级别换算成模块权限。
import { computed, ref, watch } from 'vue'
import Modal from './Modal.vue'
import ConfirmDialog from './ConfirmDialog.vue'
import {
  bindProjectMember, unbindProjectMember,
  type ProjectItem, type ProjectMember, type ProjectMemberLevel,
} from '../api/rental'
import { toast } from '../utils/toast'

const props = defineProps<{
  modelValue: boolean
  project: ProjectItem | null
  users: { id: number; username: string; display_name: string }[]
  canManage: boolean
}>()
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  changed: []
}>()

const visible = ref(props.modelValue)
watch(() => props.modelValue, (v) => { visible.value = v })
watch(visible, (v) => emit('update:modelValue', v))

const newUserId = ref(0)
const newLevel = ref<'manage' | 'edit' | 'view'>('edit')
const binding = ref(false)
const busyId = ref<number | null>(null)

const confirmOpen = ref(false)
const removeTarget = ref<ProjectMember | null>(null)

const candidateUsers = computed(() => {
  const bound = new Set((props.project?.members || []).map((m) => m.user_id))
  return props.users.filter((u) => !bound.has(u.id))
})

watch(() => props.modelValue, (open) => {
  if (open) {
    newUserId.value = 0
    newLevel.value = 'edit'
  }
})

function levelLabel(level: ProjectMemberLevel): string {
  return level === 'manage' ? '管理' : level === 'edit' ? '编辑' : level === 'view' ? '只读' : '无权限'
}

function levelBadgeClass(level: ProjectMemberLevel): string {
  if (level === 'manage') return 'bg-brand-500/15 text-brand-600 dark:text-brand-300'
  if (level === 'edit') return 'bg-sky-500/15 text-sky-600 dark:text-sky-300'
  if (level === 'view') return 'bg-muted text-muted-foreground'
  return 'bg-amber-500/15 text-amber-700 dark:text-amber-300'
}

async function changeLevel(m: ProjectMember, value: string) {
  if (!props.project) return
  if (value !== 'manage' && value !== 'edit' && value !== 'view') return
  busyId.value = m.user_id
  try {
    const res = await bindProjectMember(props.project.id, m.user_id, value)
    if (res.data?.code === 0) {
      toast(`已将 ${m.username} 调整为「${levelLabel(value)}」`)
      emit('changed')
    } else {
      toast(res.data?.message || '调整失败', 'error')
    }
  } catch (err: any) {
    toast(err?.response?.data?.message || '调整失败', 'error')
  } finally {
    busyId.value = null
  }
}

async function addBinding() {
  if (!props.project || !newUserId.value || binding.value) return
  binding.value = true
  try {
    const res = await bindProjectMember(props.project.id, newUserId.value, newLevel.value)
    if (res.data?.code === 0) {
      toast('成员已绑定')
      newUserId.value = 0
      emit('changed')
    } else {
      toast(res.data?.message || '绑定失败', 'error')
    }
  } catch (err: any) {
    toast(err?.response?.data?.message || '绑定失败', 'error')
  } finally {
    binding.value = false
  }
}

function askRemove(m: ProjectMember) {
  removeTarget.value = m
  confirmOpen.value = true
}

async function doRemove() {
  const m = removeTarget.value
  if (!m || !props.project) return
  busyId.value = m.user_id
  try {
    const res = await unbindProjectMember(props.project.id, m.user_id)
    if (res.data?.code === 0) {
      toast('已解除绑定')
      emit('changed')
    } else {
      toast(res.data?.message || '移除失败', 'error')
    }
  } catch (err: any) {
    toast(err?.response?.data?.message || '移除失败', 'error')
  } finally {
    busyId.value = null
    removeTarget.value = null
  }
}
</script>
