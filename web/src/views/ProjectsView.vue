<template>
  <div class="page-container animate-fade-in space-y-4">
    <PageHeader
      title="项目维护"
      description="统一维护「项目 → 公司 / 区域」，并直接为项目绑定负责成员及其管理 / 编辑 / 只读权限"
    >
      <template #actions>
        <button type="button" class="btn-ghost" @click="showImport = true">批量导入</button>
      </template>
    </PageHeader>

    <div
      v-if="ledgerStore.projectRestricted"
      class="flex flex-wrap items-center gap-1.5 rounded-xl bg-muted/60 px-3 py-2 text-xs text-muted-foreground"
    >
      <span>当前账号仅可查看与操作项目：</span>
      <span class="font-medium text-foreground">{{ ledgerStore.currentProjects.join('、') }}</span>
      <span class="text-[11px]">（如需调整请联系台账管理者）</span>
    </div>

    <!-- 新增 / 编辑项目 -->
    <div v-if="canEdit" class="surface rounded-2xl p-4 sm:p-5 space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 class="text-base font-bold text-foreground">{{ editingId ? '编辑项目' : '新增项目' }}</h2>
          <p class="mt-0.5 text-xs text-muted-foreground">
            项目名称唯一；修改项目名、公司或区域，会同步更新该项目名下的全部房源。
          </p>
        </div>
        <button
          v-if="editingId"
          type="button"
          class="text-xs text-muted-foreground hover:text-foreground"
          @click="cancelEdit"
        >取消编辑</button>
      </div>
      <form class="grid gap-2.5 sm:grid-cols-[1fr_1fr_1fr_auto] sm:items-end" novalidate @submit.prevent="submit">
        <label class="block">
          <span class="mb-1 block text-[11px] text-muted-foreground">项目名称 *</span>
          <input
            v-model="form.name"
            class="input-field !py-2 !text-sm"
            placeholder="如 北京联通大厦"
            maxlength="128"
            autocomplete="off"
          />
        </label>
        <label class="block">
          <span class="mb-1 block text-[11px] text-muted-foreground">公司</span>
          <input
            v-model="form.branch"
            class="input-field !py-2 !text-sm"
            placeholder="如 东光股份"
            maxlength="64"
            list="project-branch-options"
          />
        </label>
        <label class="block">
          <span class="mb-1 block text-[11px] text-muted-foreground">区域</span>
          <input
            v-model="form.region"
            class="input-field !py-2 !text-sm"
            placeholder="如 华北一区"
            maxlength="64"
            list="project-region-options"
          />
        </label>
        <button type="submit" class="btn-brand !px-5 !py-2 text-sm whitespace-nowrap" :disabled="saving">
          {{ saving ? '保存中…' : (editingId ? '保存修改' : '新增项目') }}
        </button>
      </form>
      <datalist id="project-branch-options">
        <option v-for="b in branchOptions" :key="b" :value="b" />
      </datalist>
      <datalist id="project-region-options">
        <option v-for="r in regionOptions" :key="r" :value="r" />
      </datalist>
      <p v-if="formError" class="text-xs text-destructive">{{ formError }}</p>
    </div>

    <!-- 项目列表 -->
    <div class="surface rounded-2xl overflow-hidden">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-border p-4 sm:px-6 sm:py-4">
        <div>
          <h2 class="text-base font-bold text-foreground">项目列表</h2>
          <p class="mt-0.5 text-xs text-muted-foreground">
            绑定成员后，该账号只能看到并操作所绑定项目的数据；权限按账号统一生效（管理 ＞ 编辑 ＞ 只读），账号的业务权限统一在这里维护。
          </p>
        </div>
        <span class="text-xs text-muted-foreground">共 {{ projects.length }} 个项目</span>
      </div>

      <div v-if="loading" class="py-12 text-center text-sm text-muted-foreground">加载中…</div>
      <div v-else-if="projects.length === 0" class="py-12 text-center text-sm text-muted-foreground">
        还没有项目，先在上方新增一个。
      </div>
      <div v-else class="divide-y divide-border">
        <div
          v-for="p in projects"
          :key="p.id"
          class="px-4 py-3.5 sm:px-6 sm:py-4"
          :class="editingId === p.id ? 'bg-brand-500/[0.05]' : ''"
        >
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-1.5">
                <span class="break-words text-sm font-semibold text-foreground">{{ p.name }}</span>
                <span class="badge !px-1.5 !py-0.5 text-[10px] bg-muted text-muted-foreground">{{ p.room_count }} 间房源</span>
              </div>
              <div class="mt-1 text-xs text-muted-foreground">
                公司：{{ p.branch || '未填' }} · 区域：{{ p.region || '未填' }}
              </div>

              <!-- 绑定成员 -->
              <div class="mt-2 flex flex-wrap items-center gap-1.5">
                <span class="text-[11px] text-muted-foreground">负责成员：</span>
                <template v-if="p.members.length">
                  <span
                    v-for="m in p.members"
                    :key="m.user_id"
                    class="inline-flex items-center gap-1 rounded-lg border border-border bg-surface px-1.5 py-0.5 text-[11px]"
                    :title="`@${m.username}`"
                  >
                    <span class="font-medium text-foreground">{{ m.display_name || m.username }}</span>
                    <span class="rounded px-1 py-px text-[10px] font-medium" :class="levelBadgeClass(m.level)">{{ levelLabel(m.level) }}</span>
                  </span>
                </template>
                <span v-else class="text-[11px] text-muted-foreground">未绑定成员</span>
              </div>
            </div>

            <div class="flex shrink-0 flex-wrap items-center gap-1">
              <button
                v-if="canManageMembers"
                type="button"
                class="btn-ghost !px-3 !py-1.5 text-xs"
                @click="openMembers(p)"
              >绑定成员</button>
              <button
                v-if="canEdit"
                type="button"
                class="btn-ghost !px-3 !py-1.5 text-xs"
                @click="startEdit(p)"
              >编辑</button>
              <button
                v-if="canFull"
                type="button"
                class="rounded-lg px-2.5 py-1.5 text-xs font-semibold transition-colors"
                :class="p.room_count > 0
                  ? 'cursor-not-allowed text-muted-foreground/50'
                  : 'text-destructive hover:bg-destructive/10'"
                :disabled="p.room_count > 0 || deletingId === p.id"
                :title="p.room_count > 0 ? `该项目下还有 ${p.room_count} 间房源，请先改掉房源的所属项目` : '删除该项目'"
                @click="askDelete(p)"
              >{{ deletingId === p.id ? '删除中…' : '删除' }}</button>
            </div>
          </div>
        </div>
      </div>
    </div>

    <ProjectMembersModal
      v-model="membersOpen"
      :project="memberTarget"
      :users="memberUsers"
      :can-manage="canManageMembers"
      @changed="onMembersChanged"
    />

    <ConfirmDialog
      v-model="confirmOpen"
      :title="`删除项目「${deleteTarget?.name || ''}」？`"
      message="删除后该项目不再出现在新增房源的「项目名称」下拉里；已有房源不受影响（该项目下目前没有房源），绑定的成员记录也会一并解除。"
      confirm-text="删除"
      confirm-type="danger"
      @confirm="doDelete"
    />

    <AdminImportModal
      v-model="showImport"
      title="批量导入项目"
      description="按项目名称自动匹配：已存在则更新公司/区域并同步该项目名下的全部房源；不存在则新建；留空的公司/区域保持原值。"
      columns-hint="项目名称（必填）、公司、区域"
      :template-fn="downloadProjectImportTemplate"
      :import-fn="importProjects"
      @imported="onImportDone"
    />
  </div>
</template>

<script setup lang="ts">
// 项目维护（2026-12-31）：从房源页弹窗升级为左侧边栏独立页面。
// 除了统一维护「项目 → 公司 / 区域」，还可直接为每个项目绑定负责成员与权限级别
// （管理 / 编辑 / 只读），底层为账号模块权限 + 项目白名单。
import { computed, onMounted, ref } from 'vue'
import PageHeader from '../components/PageHeader.vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import ProjectMembersModal from '../components/ProjectMembersModal.vue'
import AdminImportModal from '../components/AdminImportModal.vue'
import {
  createProject, deleteProject, downloadProjectImportTemplate, getProjectMemberOptions, getProjects,
  importProjects, updateProject,
  type ProjectItem, type ProjectMemberLevel,
} from '../api/rental'
import { useLedgerStore } from '../stores/ledger'
import { toast } from '../utils/toast'

const ledgerStore = useLedgerStore()
const canEdit = computed(() => ledgerStore.canEdit('rooms'))
const canFull = computed(() => ledgerStore.canFull('rooms'))

const projects = ref<ProjectItem[]>([])
const loading = ref(false)
const saving = ref(false)
const deletingId = ref<number | null>(null)
const editingId = ref<number | null>(null)
const form = ref({ name: '', branch: '', region: '' })
const formError = ref('')

const branchOptions = computed(() => Array.from(new Set(projects.value.map((p) => p.branch).filter(Boolean))))
const regionOptions = computed(() => Array.from(new Set(projects.value.map((p) => p.region).filter(Boolean))))

// 绑定成员
const memberUsers = ref<{ id: number; username: string; display_name: string }[]>([])
const canManageMembers = ref(false)
const membersOpen = ref(false)
const memberProjectId = ref<number | null>(null)
const memberTarget = computed(() => projects.value.find((p) => p.id === memberProjectId.value) || null)

// 删除确认
const confirmOpen = ref(false)
const deleteTarget = ref<ProjectItem | null>(null)

// 批量导入
const showImport = ref(false)
function onImportDone() {
  void load()
}

function levelLabel(level: ProjectMemberLevel): string {
  return level === 'manage' ? '管理' : level === 'edit' ? '编辑' : level === 'view' ? '只读' : '无权限'
}

function levelBadgeClass(level: ProjectMemberLevel): string {
  if (level === 'manage') return 'bg-brand-500/15 text-brand-600 dark:text-brand-300'
  if (level === 'edit') return 'bg-sky-500/15 text-sky-600 dark:text-sky-300'
  if (level === 'view') return 'bg-muted text-muted-foreground'
  return 'bg-amber-500/15 text-amber-700 dark:text-amber-300'
}

async function load() {
  loading.value = true
  try {
    const res = await getProjects()
    if (res.data?.code === 0) projects.value = res.data.data || []
    else toast(res.data?.message || '加载项目失败', 'error')
  } catch (err: any) {
    toast(err?.response?.data?.message || '加载项目失败', 'error')
  } finally {
    loading.value = false
  }
}

async function loadMemberOptions() {
  try {
    const res = await getProjectMemberOptions()
    if (res.data?.code === 0) {
      canManageMembers.value = !!res.data.data?.can_manage
      memberUsers.value = res.data.data?.users || []
    }
  } catch {
    // 读取失败按无绑定权限处理，页面仍可维护项目基础信息
  }
}

onMounted(() => {
  void load()
  void loadMemberOptions()
})

function startEdit(p: ProjectItem) {
  editingId.value = p.id
  form.value = { name: p.name, branch: p.branch, region: p.region }
  formError.value = ''
  window.scrollTo({ top: 0, behavior: 'smooth' })
}

function cancelEdit() {
  editingId.value = null
  form.value = { name: '', branch: '', region: '' }
  formError.value = ''
}

async function submit() {
  const payload = {
    name: form.value.name.trim(),
    branch: form.value.branch.trim(),
    region: form.value.region.trim(),
  }
  if (!payload.name) {
    formError.value = '请填写项目名称'
    return
  }
  saving.value = true
  formError.value = ''
  try {
    const res = editingId.value
      ? await updateProject(editingId.value, payload)
      : await createProject(payload)
    if (res.data?.code === 0) {
      toast(editingId.value ? '项目已更新，名下房源的所属项目与公司/区域已同步' : `项目「${payload.name}」已新增`)
      cancelEdit()
      await load()
    } else {
      formError.value = res.data?.message || '保存失败'
    }
  } catch (err: any) {
    formError.value = err?.response?.data?.message || '保存失败，请重试'
  } finally {
    saving.value = false
  }
}

function askDelete(p: ProjectItem) {
  if (p.room_count > 0) return
  deleteTarget.value = p
  confirmOpen.value = true
}

async function doDelete() {
  const p = deleteTarget.value
  if (!p) return
  deletingId.value = p.id
  try {
    const res = await deleteProject(p.id)
    if (res.data?.code === 0) {
      toast(`项目「${p.name}」已删除`)
      if (editingId.value === p.id) cancelEdit()
      await load()
    } else {
      toast(res.data?.message || '删除失败', 'error')
    }
  } catch (err: any) {
    toast(err?.response?.data?.message || '删除失败', 'error')
  } finally {
    deletingId.value = null
    deleteTarget.value = null
  }
}

function openMembers(p: ProjectItem) {
  memberProjectId.value = p.id
  membersOpen.value = true
}

async function onMembersChanged() {
  await load()
}
</script>
