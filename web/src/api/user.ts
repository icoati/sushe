import request from './request'

export interface UserProfile {
  id: number
  username: string
  display_name: string
}

export function getProfile() {
  return request.get('/api/user/profile')
}

export function updateProfile(displayName: string) {
  return request.put('/api/user/profile', { display_name: displayName })
}

export function getUsers(page: number, pageSize: number, search?: string) {
  return request.get('/api/users', { params: { page, pageSize, search } })
}

/** 管理员直接新增账号（2026-12-30 用户需求：用户名 + 密码直接入库，账号立即可用、无需注册审核）。 */
export function createUserByAdmin(data: { username: string; password: string; phone?: string }) {
  return request.post('/api/users', data)
}

export function updateUser(id: number, data: Record<string, any>) {
  return request.put(`/api/users/${id}`, data)
}

export function deleteUser(id: number) {
  return request.delete(`/api/users/${id}`)
}

export function toggleUserStatus(id: number) {
  return request.put(`/api/users/${id}/status`)
}

/** 批量删除用户（2026-12-25）：自己/超管/最后管理员/有业务数据等会被拦下并给出原因。 */
export function batchDeleteUsers(ids: number[]) {
  return request.post('/api/users/batch-delete', { ids })
}

/** 批量启用/禁用用户：status 1 启用，0 禁用。 */
export function batchSetUserStatus(ids: number[], status: 0 | 1) {
  return request.post('/api/users/batch-status', { ids, status })
}

export function resetUserPassword(id: number, newPassword: string) {
  return request.put(`/api/users/${id}/password`, { new_password: newPassword })
}

/** 管理员权限项定义（后端 AdminPermList 下发） */
export interface AdminPermDef {
  key: string
  label: string
  desc: string
}

/** 当前账号的管理权限自述 */
export interface MyAdminPerms {
  is_super: boolean
  is_admin: boolean
  perms: string[]
  all: AdminPermDef[]
}

/** 读当前账号的管理权限（前端据此决定后台菜单显隐） */
export function getMyAdminPerms() {
  return request.get("/api/auth/admin-perms")
}

/** 设置/取消超级管理员（仅超管可调） */
export function setUserSuper(id: number, superAdmin: boolean) {
  return request.put(`/api/admins/${id}/super`, { super: superAdmin })
}

/** 给管理员分配细分权限（仅超管可调） */
export function setUserAdminPerms(id: number, perms: string[]) {
  return request.put(`/api/admins/${id}/perms`, { perms })
}

// ---------- 用户批量导入（2026-12-31） ----------

export interface UserImportRowError {
  row: number
  name: string
  reason: string
}

export interface UserImportSummary {
  created: number
  failed: number
  errors: UserImportRowError[]
}

/** 下载用户导入模板（xlsx：用户名 / 密码 / 显示名 / 手机号）。 */
export async function downloadUserImportTemplate() {
  const res = await request.get('/api/users/import/template', { responseType: 'blob' })
  const blob = res.data as Blob
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = '用户导入模板.xlsx'
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
}

/** 批量导入用户：新账号直接可用（跳过注册审核）并自动加入默认台账。 */
export function importUsers(file: File) {
  const form = new FormData()
  form.append('file', file)
  return request.post<{ code: number; message?: string; data: UserImportSummary }>(
    '/api/users/import',
    form,
    { headers: { 'Content-Type': 'multipart/form-data' } },
  )
}
