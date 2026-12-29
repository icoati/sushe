// role.ts — 平台三个角色的中文口径（内部值保持 admin / user / tenant，不改动后端与历史数据）。
//
// 2026-12-29 公司宿舍台账改造：面向公司内部使用时把「房东 / 租户」换成
// 「宿管 / 住宿员工」——公司是整租方并安排员工住进去，员工不是向公司交租的租户。
// 保留原口径作为注释，方便对照上游项目。
//
//   - admin  → 系统管理员：平台方，负责宿管入驻审核、系统配置与备份；
//              **对业务数据没有特权**（不是台账成员就读不到别人的数据）。
//   - user   → 宿管（房东）：注册即拥有一个只属于自己的个人台账，可建共同台账协作。
//   - tenant → 住宿员工（租户）：只读自己的登记资料、账单、缴费与合同（门户）。
export type UserRole = 'admin' | 'user' | 'tenant'

/** 角色的中文名；未知值原样返回，避免界面出现空白。 */
export function roleLabel(role: string): string {
  switch (role) {
    case 'admin':
      return '系统管理员'
    case 'user':
      return '宿管'
    case 'tenant':
      return '住宿员工'
    default:
      return role || '—'
  }
}

/** 角色徽标配色（与既有 admin 徽标一致的紫/蓝/绿系）。 */
export function roleBadgeClass(role: string): string {
  switch (role) {
    case 'admin':
      return 'bg-violet-100 text-violet-700 dark:bg-violet-500/15 dark:text-violet-300'
    case 'tenant':
      return 'bg-emerald-100 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300'
    default:
      return 'bg-sky-100 text-sky-700 dark:bg-sky-500/15 dark:text-sky-300'
  }
}

/** 房源规模的常用选项（入驻申请与房东资料共用）。 */
export const ROOM_SCALE_OPTIONS = ['1-5 间', '6-20 间', '20 间以上', '暂无，先试用']
