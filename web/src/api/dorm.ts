// api/dorm.ts — 宿舍管理域接口（2026-12-29 公司宿舍台账改造；2026-12-30 合同并入房源）。
//
// 对应后端 server/rental/dorm.go：
//   Bed       床位（房间下的床位，占用情况由住户绑定自动推导）
//   CostItem  结构化费用项（类型 + 金额 + 周期 + 承担方 + 是否计入人均成本）
//   /dorm/summary 台账级宿舍汇总（床位/入住/合同到期/月成本/人均成本）
//
// 2026-12-30 起：员工宿舍以房源为合同单位，租期/月租金/押金/中介费/是否签合同/
// 出租方都记在房源（见 api/rental.ts 的 Room 与「房源管理」表单），不再有独立的
// 租赁合同接口。
//
// 台账范围与其它业务接口一致：查询带 ledger_id，写操作由页面选定的台账决定。
import request from './request'
import { withLedger, withLedgerUrl } from './rental'

export interface Bed {
  id: number
  ledger_id: number
  room_id: number
  bed_no: string
  bunk: string
  status: string
  notes: string
  created_at: string
  updated_at: string
}

export interface BedRow extends Bed {
  occupant_name: string
  occupied: boolean
}

export interface CostItem {
  id: number
  ledger_id: number
  room_id: number
  cost_type: string
  amount: number
  cycle: string
  bearer: string
  include_in_per_capita: boolean
  unit: string
  notes: string
  created_at: string
  updated_at: string
}

export interface DormGroupSummary {
  key: string
  rooms: number
  beds: number
  occupied_beds: number
  vacant_beds: number
  residents: number
  monthly_rent: number
  company_cost_monthly: number
  per_capita: number
  occupancy_rate: number
}

export interface DormSummary {
  rooms: number
  beds: number
  occupied_beds: number
  vacant_beds: number
  residents: number
  tenants_active: number
  members_active: number
  /** 有租赁信息（起租期/到期日/月租金任一非空）的房源数：一间房 = 一份合同 */
  contracts: number
  contract_overdue: number
  contract_expiring: number
  monthly_rent: number
  company_cost_monthly: number
  per_capita: number
  occupancy_rate: number
  /** 按维度拆分的明细（带 group_by 时返回） */
  groups?: DormGroupSummary[]
}

/** 费用类型白名单（与后端 dormCostTypes 一致）。 */
export const DORM_COST_TYPES = [
  '水电费', '采暖费', '物业费', '网费', '管理费', '垃圾清理费',
  '燃气费', '中介费', '押金', '其他费用',
]

/** 费用承担方。 */
export const DORM_BEARERS = ['员工', '公司', '项目', '房东']

/** 费用周期。 */
export const DORM_CYCLES = ['一次性', '月', '季', '年']

/** 房间性别限制。 */
export const DORM_GENDERS = ['男', '女', '混住']

// ---------------- 床位 ----------------

export function getBeds(params: { room_id?: number } = {}) {
  return request.get('/api/rental/beds', { params: withLedger(params) })
}

export function createBed(roomId: number, data: Partial<Bed>) {
  return request.post(withLedgerUrl(`/api/rental/rooms/${roomId}/beds`), data)
}

export function updateBed(id: number, data: Partial<Bed>) {
  return request.put(withLedgerUrl(`/api/rental/beds/${id}`), data)
}

export function deleteBed(id: number) {
  return request.delete(withLedgerUrl(`/api/rental/beds/${id}`))
}

// ---------------- 费用项 ----------------

export function getCostItems(params: { room_id?: number; cost_type?: string; bearer?: string } = {}) {
  return request.get('/api/rental/cost-items', { params: withLedger(params) })
}

export function createCostItem(data: Partial<CostItem>) {
  return request.post(withLedgerUrl('/api/rental/cost-items'), data)
}

export function updateCostItem(id: number, data: Partial<CostItem>) {
  return request.put(withLedgerUrl(`/api/rental/cost-items/${id}`), data)
}

export function deleteCostItem(id: number) {
  return request.delete(withLedgerUrl(`/api/rental/cost-items/${id}`))
}

// ---------------- 汇总 ----------------

export function getDormSummary(groupBy?: 'branch' | 'region' | 'project') {
  const q = groupBy ? `?group_by=${groupBy}` : ''
  return request.get(withLedgerUrl(`/api/rental/dorm/summary${q}`))
}
