<template>
  <div class="page-container animate-fade-in">
    <!-- Profile hero -->
    <div class="relative overflow-hidden rounded-2xl bg-brand-gradient p-5 sm:p-6 shadow-glow">
      <div class="absolute -top-16 -right-10 w-64 h-64 rounded-full bg-white/10 blur-2xl"></div>
      <div class="absolute -bottom-20 -left-10 w-56 h-56 rounded-full bg-black/10 blur-2xl"></div>
      <div class="relative flex items-center gap-4">
        <div class="w-16 h-16 rounded-2xl bg-white/15 backdrop-blur ring-1 ring-white/25 flex items-center justify-center text-white font-display font-extrabold text-2xl shrink-0">
          {{ userInitial }}
        </div>
        <div class="min-w-0">
          <h1 class="text-xl sm:text-2xl font-display font-extrabold text-white truncate">{{ authStore.user?.username }}</h1>
          <div class="flex items-center gap-2 mt-1.5">
            <span class="badge bg-white/20 text-white backdrop-blur">
              <svg class="w-3 h-3" fill="currentColor" viewBox="0 0 20 20"><path d="M10 1l2.39 4.84L18 6.66l-4 3.9.94 5.5L10 13.5l-4.94 2.56.94-5.5-4-3.9 5.61-.82L10 1z"/></svg>
              {{ authStore.isSuperAdmin ? '超级管理员' : (authStore.isAdmin ? '管理员' : '普通用户') }}
            </span>
            <span class="text-white/70 text-sm">@{{ authStore.user?.username }}</span>
          </div>
        </div>
      </div>
    </div>

    <!-- 上方两卡等宽等高并排：账号信息（含显示名）｜修改密码 -->
    <div class="grid grid-cols-1 lg:grid-cols-2 gap-4 sm:gap-6 items-stretch">
      <!-- 账号信息 + 显示名 -->
      <section class="surface rounded-2xl p-4 sm:p-6 flex flex-col">
        <div class="flex items-center gap-3 mb-4">
          <div class="w-9 h-9 rounded-xl bg-sky-50 dark:bg-sky-500/15 text-sky-600 dark:text-sky-300 flex items-center justify-center shrink-0">
            <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24"><rect x="7" y="2.5" width="10" height="19" rx="2.5" stroke-width="2"/><path stroke-linecap="round" stroke-width="2" d="M11 18.5h2"/></svg>
          </div>
          <h2 class="text-base sm:text-lg font-bold text-foreground">账号信息</h2>
        </div>

        <div class="space-y-2 text-sm">
          <div class="flex items-center justify-between gap-3">
            <span class="text-muted-foreground">用户名</span>
            <span class="font-semibold text-foreground truncate">{{ authStore.user?.username || '—' }}</span>
          </div>
          <div class="flex items-center justify-between gap-3">
            <span class="text-muted-foreground">手机号</span>
            <span class="font-semibold text-foreground tabular-nums">{{ ownPhone || '未填写' }}</span>
          </div>
          <div class="flex items-center justify-between gap-3">
            <span class="text-muted-foreground">角色</span>
            <span class="font-semibold text-foreground">{{ authStore.isSuperAdmin ? '超级管理员' : (authStore.isAdmin ? '管理员' : '普通用户') }}</span>
          </div>
        </div>
        <p class="text-[11px] text-muted-foreground mt-2 leading-5">手机号只用于联系与认人，不参与登录；需要修改请联系管理员。</p>

        <!-- 显示名（原「偏好设置」项并入） -->
        <div class="mt-4 pt-4 border-t border-border">
          <div class="flex items-center justify-between gap-2">
            <h3 class="text-sm font-semibold text-foreground">显示名</h3>
            <span class="text-[11px] text-muted-foreground tabular-nums">{{ displayNameLength }}/40</span>
          </div>
          <p class="text-[11px] text-muted-foreground mt-0.5">用于成员列表、成员选择等展示场景；留空时使用用户名。</p>
          <form class="mt-2.5 flex items-center gap-2" @submit.prevent="saveDisplayName">
            <input
              v-model="displayName"
              type="text"
              class="input-field flex-1 min-w-0 !py-2"
              placeholder="请输入显示名，最多40个字符"
              :disabled="profileSaving"
            />
            <button type="submit" class="btn-brand !px-4 !py-2 text-sm shrink-0" :disabled="profileSaving">
              {{ profileSaving ? '保存中…' : '保存' }}
            </button>
          </form>
          <p class="mt-1.5 text-[11px] text-muted-foreground">支持中文、英文和 emoji，保存时会自动去除首尾空白。</p>
          <p v-if="profileError" class="mt-2 text-xs text-destructive">{{ profileError }}</p>
        </div>
      </section>

      <!-- 修改密码 -->
      <section class="surface rounded-2xl p-4 sm:p-6 flex flex-col">
        <div class="flex items-center gap-3 mb-4">
          <div class="w-9 h-9 rounded-xl bg-brand-50 dark:bg-brand-500/15 text-brand-600 dark:text-brand-300 flex items-center justify-center shrink-0">
            <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24"><rect x="5" y="11" width="14" height="9" rx="2" stroke-width="2"/><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M8 11V8a4 4 0 118 0v3"/></svg>
          </div>
          <h2 class="text-base sm:text-lg font-bold text-foreground">修改密码</h2>
        </div>
        <form class="space-y-3.5 flex-1 flex flex-col" @submit.prevent="handleChangePassword">
          <div>
            <label class="block text-sm font-medium text-foreground mb-1.5">当前密码</label>
            <input v-model="oldPassword" type="password" required class="input-field" autofocus />
          </div>
          <div>
            <label class="block text-sm font-medium text-foreground mb-1.5">新密码</label>
            <input v-model="newPassword" type="password" required class="input-field" />
          </div>
          <div>
            <label class="block text-sm font-medium text-foreground mb-1.5">确认新密码</label>
            <input v-model="confirmPassword" type="password" required class="input-field" />
          </div>
          <p v-if="pwdMsg" :class="pwdSuccess ? 'text-emerald-600 dark:text-emerald-400' : 'text-rose-600 dark:text-rose-400'" class="text-sm">{{ pwdMsg }}</p>
          <div class="pt-1">
            <button type="submit" :disabled="pwdLoading" class="btn-brand">{{ pwdLoading ? '修改中...' : '修改密码' }}</button>
          </div>
        </form>
      </section>
    </div>

  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { changePassword, getCurrentUser } from '../api/auth'
import { getProfile, updateProfile, type UserProfile } from '../api/user'
import { passwordValidationError } from '../utils/password'
import { toast } from '../utils/toast'

const authStore = useAuthStore()
const router = useRouter()
const userInitial = computed(() => (authStore.user?.username || 'U').charAt(0).toUpperCase())

const oldPassword = ref('')
const newPassword = ref('')
const confirmPassword = ref('')
const pwdLoading = ref(false)
const pwdMsg = ref('')
const pwdSuccess = ref(false)

// 自己的手机号：/auth/check 的 user 里没有这个字段，个人资料页单独拉 /auth/me
// （后端已下发 phone）。只读展示。
const ownPhone = ref('')

// ---- 显示名（原「偏好设置」个人资料项）----
const profile = ref<UserProfile | null>(null)
const displayName = ref('')
const profileSaving = ref(false)
const profileError = ref('')
const displayNameLength = computed(() => Array.from(displayName.value).length)

onMounted(async () => {
  const [meResult, profileResult] = await Promise.allSettled([getCurrentUser(), getProfile()])
  if (meResult.status === 'fulfilled' && meResult.value.data?.code === 0) {
    ownPhone.value = meResult.value.data.data?.phone || ''
  }
  if (profileResult.status === 'fulfilled' && profileResult.value.data?.code === 0 && profileResult.value.data.data) {
    profile.value = profileResult.value.data.data as UserProfile
    displayName.value = profile.value.display_name || profile.value.username
  }
})

async function saveDisplayName() {
  profileError.value = ''
  const normalized = displayName.value.trim()
  if (Array.from(normalized).length > 40) {
    profileError.value = '显示名不能超过40个字符'
    return
  }
  profileSaving.value = true
  try {
    const res = await updateProfile(normalized)
    if (res.data?.code === 0 && res.data.data) {
      profile.value = res.data.data as UserProfile
      displayName.value = normalized
      authStore.setDisplayName(profile.value.display_name)
      toast('显示名已保存')
    } else {
      profileError.value = res.data?.message || '保存显示名失败'
    }
  } catch (err: any) {
    profileError.value = err.response?.data?.message || '网络错误'
  } finally {
    profileSaving.value = false
  }
}

async function handleChangePassword() {
  const validationError = passwordValidationError(newPassword.value)
  if (validationError) {
    pwdMsg.value = validationError
    pwdSuccess.value = false
    return
  }
  if (newPassword.value !== confirmPassword.value) {
    pwdMsg.value = '两次密码不一致'
    pwdSuccess.value = false
    return
  }
  pwdLoading.value = true
  pwdMsg.value = ''
  try {
    const res = await changePassword(oldPassword.value, newPassword.value)
    if (res.data?.code === 0) {
      pwdMsg.value = '密码修改成功，请重新登录'
      pwdSuccess.value = true
      oldPassword.value = ''
      newPassword.value = ''
      confirmPassword.value = ''
      setTimeout(() => {
        void authStore.endSession()
        router.push('/login')
      }, 800)
    } else {
      pwdMsg.value = res.data?.message || '修改失败'
      pwdSuccess.value = false
    }
  } catch (err: any) {
    pwdMsg.value = err.response?.data?.message || '网络错误'
    pwdSuccess.value = false
  } finally {
    pwdLoading.value = false
  }
}
</script>
