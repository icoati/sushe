// features.ts — 公司宿舍场景的功能开关。
//
// 2026-12-30 用户确认：公司宿舍不向员工收房租、不抄水电表，所以
// 「抄表 / 账单 / 收款」三个模块整体不涉及。
//
// 默认关闭后：
//   - 路由不注册（直接敲 URL 也进不去）
//   - 侧栏 / 手机底部导航不显示对应入口
//   - 首页的实收 / 欠缴 / 收缴进度 / 缴费提醒 / 最近账单隐藏
//   - 房源与住宿员工表单里与抄表、单价、缴费周期相关的区块隐藏
//   - 台账成员权限设置里不再出现这三个模块（抄表、账单、收款记录）
//
// 后端接口与数据表**保留**（不删代码、不删数据）：改回 true 即可恢复，
// 不用回滚代码；确认长期不用后再做后端清理。
import type { ModuleKey } from '../api/rental'

/** 抄表/账单/收款三个模块是否启用。false = 公司宿舍场景（默认）。 */
export const BILLING_MODULES_ENABLED = false

/** 被关闭的模块键。 */
export const DISABLED_MODULES: ModuleKey[] = BILLING_MODULES_ENABLED ? [] : ['meters', 'bills', 'payments']

/** 某个模块是否启用。 */
export function moduleEnabled(m: ModuleKey | string | undefined | null): boolean {
  if (!m) return true
  return !DISABLED_MODULES.includes(m as ModuleKey)
}

// ---------------------------------------------------------------------------
// 租客/房源自助申请（2026-12-30 用户反馈「这些都没啥用」后关闭）
// ---------------------------------------------------------------------------
//
// 覆盖这些入口：
//   - 房源页：「房源登记链接」「待审房源」按钮，以及每行房间的「登记链接」
//   - 住宿员工页：「入住申请」「资料变更申请」按钮
//   - 公开路由：/apply/:token（租客自助登记）、/room-apply/:token（房源自助登记）
//   - 租客门户：「申请修改」按钮（资料变更申请）
//
// 公司宿舍是宿管挨个登记住宿员工、房源也是宿管自己建，用不到这些自助表单。
// 后端接口与数据表保留，改回 true 即可恢复。
export const SELF_SERVICE_ENABLED = false
