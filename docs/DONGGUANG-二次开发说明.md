# 宿舍管理系统二次开发说明

> 基于 TechFunWay/rental v0.18.2 改造，目标：把「房东向租户收租」的出租屋管理系统，
> 改造成「公司整租房源 → 安排员工入住 → 按月核算住宿成本」的宿舍管理系统。
>
> 改造日期：2026-12-29　　改造基线：rental v0.18.2（MIT 协议，保留原项目署名）

---

## 一、为什么要改：出租屋模型 vs 宿舍模型

| 维度 | 原 rental（出租屋） | 公司宿舍台账（Excel 现状） | 本次改造 |
|---|---|---|---|
| 业务链路 | 房东收租 → 按月开账单 → 收钱 | 公司签整租合同 → 员工住床位 → 核算人均成本 | 补 Lease/Bed/CostItem 三层 |
| 合同粒度 | 合同挂在**单个租户**下 | 一个「序号」= 一份整租合同，底下挂多间房 | 新增 `Lease`，房间挂合同 |
| 居住单位 | 一间房 = 一个租户 | 一间房 = 多个床位，多人同住 | 新增 `Bed`，`tenants.bed_id` 绑定 |
| 费用表述 | 账单项目（租金/水费/物业费） | 自由文本：「水费：10元/吨」「公司定额承担」 | 新增 `CostItem`（类型+金额+周期+承担方+是否计入人均成本） |
| 核心指标 | 应收/实收/欠缴 | 人均住宿成本 = 房间月租金 ÷ 在住人数 | 房源列表与汇总页直接给「人均成本」 |
| 空置表达 | — | 备注里手写「空置3个床位」 | 床位实体 + 自动算空置数/入住率 |

**结论**：不能照搬现有账单流，需要在「房源」之上加合同层、在「房源」之下加床位层，
再把费用从账单项目里独立出来。已完成的改造正是围绕这三层展开。

---

## 二、已完成的改造清单

### 2.1 后端（Go + Gin + GORM）

#### 新增文件：`server/rental/dorm.go`（约 1244 行）

**三张新表**（AutoMigrate 自动建表，不影响存量数据）：

| 表 | 模型 | 关键字段 |
|---|---|---|
| `leases` | `Lease` | `lease_no` 合同编号、`region` 区域、`project` 项目、`address` 地址、`start_date`/`end_date` 租期、`monthly_rent` 整套月租金、`deposit` 押金、`agency_fee`+`agency_fee_cycle` 中介费及周期、`signed` 是否已签合同、`landlord` 出租方 |
| `beds` | `Bed` | `room_id` 所属房间、`bed_no` 床位号、`bunk` 上下铺、`status` 可用/维修/停用 |
| `cost_items` | `CostItem` | `room_id`/`lease_id` 归属、`cost_type` 费用类型、`amount` 金额、`cycle` 一次性/月/季/年、`bearer` 员工/公司/项目/房东、`include_in_per_capita` 是否计入人均成本、`unit` 单价说明 |

**新增接口**（挂 `ModuleRooms` 权限，写操作按台账隔离）：

```
GET    /api/rental/leases              合同列表（按台账隔离）
POST   /api/rental/leases              新建合同
PUT    /api/rental/leases/:id          修改合同
DELETE /api/rental/leases/:id          删除合同（底下挂房间时拒绝）

GET    /api/rental/beds                床位列表（可按 room_id 过滤）
POST   /api/rental/rooms/:id/beds      房间下新建床位
PUT    /api/rental/beds/:id            修改床位
DELETE /api/rental/beds/:id            删除床位（清空住户的 bed_id，不删住户）

GET    /api/rental/cost-items          费用项列表
POST   /api/rental/cost-items          新增费用项
PUT    /api/rental/cost-items/:id      修改费用项
DELETE /api/rental/cost-items/:id      删除费用项

GET    /api/rental/dorm/summary        台账级宿舍汇总（挂 ModuleAnalytics）
```

#### 扩展的既有模型

**`Room`（房间/房源）新增 11 列**：
`region` 区域、`project` 项目、`gender_restriction` 性别限制（男/女/混住）、
`room_type` 房型、`layout` 几居室、`distance_km` 距项目距离、`commute_minutes` 通勤时间、
`commute_note` 通勤说明、`bed_capacity` 床位数量、`lease_id` 归属租赁合同。

**`Tenant`（住户档案）新增 6 列**：
`employee_no` 工号、`department` 部门、`job_title` 岗位、
`check_in_date` 入住日期、`check_out_date` 退宿日期、`bed_id` 占用床位。

**派生视图字段**（列表接口批量填充，不逐行查库）：
`resident_count` 在住人数、`occupied_beds` 已占床位、`vacant_beds` 空置床位、
`monthly_rent` 月租金、`per_capita_cost` 人均成本、`lease_no` 合同编号、
`lease_end_date` 合同到期日、`days_to_lease_end` 距到期天数。

#### 核算口径（与公司 Excel 一致）

```
在住人数 = 在租租户 + 在住住户成员
月租金   = 房间绑定的合同月租金（优先），否则房间默认租金
人均成本 = (月租金 + 公司承担且计入人均成本的按月费用项) ÷ 在住人数
```

费用项周期折算：一次性 = 0（不进月度成本）、月 = 1、季 = 1/3、年 = 1/12。
「计入人均成本」只统计 `bearer = 公司` 的费用项——员工自付的部分不摊给其他人。

#### 其他后端改动

- `server/rental/tenants.go`：租户列表补 `bed_no`（床位编号），`tenantRow` 加 `BedNo` 字段，
  列表里一条 GROUP BY 批量补齐，不逐行查库。
- `server/rental/full_backup.go`：备份表清单加入 `leases` / `beds` / `cost_items`，
  否则恢复备份会丢合同批次、床位分配与费用承担方。
- `server/rental/rental.go`：新增升级 `0.18.3 rental_site_title_to_dorm`——
  站名仍是上游默认「租房管理」时改成「宿舍管理」，管理员自己改过的一律保留。

### 2.2 前端（Vue 3 + TS + Tailwind）

#### 新增文件

**`web/src/api/dorm.ts`**（163 行）：宿舍域 API 封装 + 类型定义 +
枚举常量（`DORM_COST_TYPES` / `DORM_BEARERS` / `DORM_CYCLES` / `DORM_GENDERS`）。

**`web/src/views/LeasesView.vue`**（约 700 行）：全新的「租赁合同」页面，三页签：

- **概览卡（8 张）**：合同总数、已过期、60 天内到期、在租月租金合计、
  房源数、床位（已住/总数）、空置床位、在住人数、入住率、人均住宿成本、公司月成本。
- **租赁合同页签**：合同表格（编号/区域项目/地址/租期/月租金/押金/中介费/已签状态/
  房间数/到期状态），支持按编号、区域、项目筛选；新建/编辑弹窗；删除二次确认。
- **床位页签**：按房间筛选的床位表格（床位号/上下铺/状态/占用情况/备注），
  支持新增、编辑、删除；已占用的床位显示占用者姓名。
- **费用项页签**：按房间/类型/承担方筛选的费用项表格；新增/编辑弹窗，
  含「计入人均成本」勾选与单价说明。

#### 修改的既有页面

| 文件 | 改动 |
|---|---|
| `views/RoomsView.vue` | 表单新增「宿舍信息（选填）」区块（区域/项目/性别限制/房型/几居室/距离/通勤/床位数/归属合同）；列表新增「床位」「宿舍信息」「人均成本」三列；合同下拉从 `getLeases` 拉取 |
| `views/TenantsView.vue` | 表单新增「员工与床位（选填）」区块（工号/部门/岗位/入住日期/退宿日期/床位下拉，床位随所选房源联动加载）；列表新增「工号」「部门」「岗位」「床位」「床位入住日」「退宿日」六列（与原有「入住日期」列区分，避免同名混淆） |
| `api/rental.ts` | `Room` 接口补宿舍扩展字段与派生字段；`Tenant` 接口补工号/部门/岗位/入住退宿日期/床位字段 |
| `router/index.ts` | 新增路由 `/admin/leases`（module: rooms，需台账查看权） |
| `layouts/MainLayout.vue` | 侧栏新增「租赁合同」入口；导航文案改为「宿舍房源」「住宿员工」 |
| `utils/role.ts` | 角色文案：房东 → **宿管**，租户 → **住宿员工**（内部值 admin/user/tenant 不变） |
| `stores/auth.ts`、`index.html`、`views/DashboardView.vue` | 站名「租房管理」→「宿舍管理」 |
| `api/rental.ts`、`views/ReportView.vue` | 导出文件名「租房管理-xxx」→「宿舍管理-xxx」 |

---

## 三、字段映射总表（Excel 台账 → 新系统）

| 原表列 | 落点 | 说明 |
|---|---|---|
| 序号 | `leases.lease_no` | 一个序号 = 一份整租合同；房间通过 `rooms.lease_id` 挂上去 |
| 区域/大区 | `leases.region`、`rooms.region` | 合同级与房间级各留一份，房间可覆盖 |
| 项目名称 | `leases.project`、`rooms.project` | 同上 |
| 详细地址 | `leases.address`、`rooms.address` | 合同地址（整套）与房间地址 |
| 租赁起止时间 | `leases.start_date` / `end_date` | 合同级租期；到期提醒挂这里 |
| 月租金 | `leases.monthly_rent` | 整套月租；房间未绑合同时回落 `rooms.default_rent` |
| 押金 | `leases.deposit` | |
| 中介费 | `leases.agency_fee` + `agency_fee_cycle` | 拆出金额与周期，可按月/季/年折算 |
| 是否签定租赁合同 | `leases.signed` | |
| 出租方/联系方式 | `leases.landlord` | |
| 姓名 | `tenants.name` | 直接沿用 |
| 性别（男/女宿舍） | `rooms.gender_restriction` + `rooms.room_type` | 房级属性，不再逐人重复填 |
| 房号 | `rooms.room_no` | 直接沿用 |
| 房间类型/几居室 | `rooms.room_type`、`rooms.layout` | |
| 距项目距离/通勤 | `rooms.distance_km`、`commute_minutes`、`commute_note` | |
| 床位数 / 空置床位 | `rooms.bed_capacity` + `beds` 表 | 空置数由床位占用自动推导，不再手写备注 |
| 水费/电费/采暖/物业/其他费用 | `cost_items`（类型+金额+周期+承担方） | 自由文本升级为结构化，可统计可筛选 |
| （公司承担的说明） | `cost_items.bearer` + `include_in_per_capita` | 决定摊不摊进人头 |
| 入住/退宿日期 | `tenants.check_in_date` / `check_out_date` | |
| 工号/部门/岗位 | `tenants.employee_no` / `department` / `job_title` | 原表缺失，新补 |
| 占用的床位 | `tenants.bed_id` → `beds` | 一人一床，退宿自动释放 |
| 备注 | 各表 `notes` | |

---

## 四、怎么用（日常操作流）

1. **建合同**：租赁合同 → 新建合同 → 填编号/区域/项目/租期/月租金/押金/中介费 → 保存。
2. **建房源**：宿舍房源 → 新建 → 填房号、区域、项目、性别限制、**床位数量**、
   **归属租赁合同** → 保存。
3. **建床位**：租赁合同 → 床位页签 → 选房间 → 新增床位（床位号、上下铺）。
   房间里也可以直接维护。
4. **登记费用**：租赁合同 → 费用项页签 → 新增 → 类型/金额/周期/承担方/
   是否计入人均成本。
5. **登记住宿员工**：住宿员工 → 登记租户 → 选房源 → 填工号/部门/岗位/
   入住日期/**床位** → 保存。房间列表立刻出现床位占用与人均成本。
6. **看成本**：租赁合同页顶部概览卡 → 床位数/空置/入住率/人均成本/公司月成本。
   住宿员工列表 → 勾选列 → 按部门筛选汇总。

---

## 五、编译与运行

### 后端（Windows / CGO）

```bash
cd rental-src/server
export PATH="/c/Users/lijia/tools/go/bin:/c/Users/lijia/tools/zig-x86_64-windows-0.15.2:$PATH"
export ZIG_GLOBAL_CACHE_DIR="C:/Users/lijia/tools/zig-cache"
export ZIG_LOCAL_CACHE_DIR="C:/Users/lijia/tools/zig-cache"
export CGO_ENABLED=1
export CC="zig cc -target x86_64-windows-gnu"
go build -o ../rental-dev.exe .
```

> `mattn/go-sqlite3` 必须 CGO，Windows 上没有内置 C 编译器，
> 本次用 zig 0.15.2 充当 `x86_64-windows-gnu` 交叉编译器。
> Go 版本需 ≥ 1.26.11（go.mod 要求），本次用 1.26.12。

### 前端

```bash
cd rental-src/web
npm ci
npm run build      # vue-tsc && vite build
```

产物输出到 `web/dist`，与后端一起打包进 `www/` 即可。

---

## 六、还没做的部分（按优先级）

| 优先级 | 事项 | 说明 |
|---|---|---|
| P0 | **存量台账导入** | 按你的要求本轮不做。需要时可基于 `宿舍租赁情况表.xlsx` 写一次性导入脚本，注意原表有 982 个合并单元格、日期为文本、`2026.12.32` 等非法值、46043/46407 等 Excel 日期序列号、备注「满员」与实际人数矛盾等问题，需先清洗 |
| P0 | **按部门汇总报表** | 现有报表按房源/租户维度，缺「按部门/项目/区域汇总住宿成本」的口径，而这正是公司台账最常问的问题 |
| P1 | **术语全量替换** | 本轮改了角色与导航文案；页面内其余「房东/租户」措辞（约 190 处）尚未统一替换，可在验收后一次性过一遍 |
| P1 | **合同到期提醒推送** | 合同有到期日了，但还没接到站内的提醒/通知渠道（上游有 notify 模块可复用） |
| P1 | **空床调配** | 有空床时给出「待安置员工」建议（等床位的人 vs 空床位） |
| P2 | **费用项按周期自动计提** | 现在是手工登记费用项金额，可加「按合同周期自动生成月度计提」 |
| P2 | **扫码报宿** | 员工扫码登记入住/退宿，接现有 `room_applications` 通道 |

---

## 七、改造涉及的文件清单

**新增**
- `server/rental/dorm.go`
- `web/src/api/dorm.ts`
- `web/src/views/LeasesView.vue`

**修改**
- `server/rental/rental.go`（Room/Tenant 模型加列、模型注册、路由注册、站名升级）
- `server/rental/rooms.go`（宿舍字段读写与校验、列表派生字段）
- `server/rental/tenants.go`（宿舍字段读写与校验、床位编号补齐）
- `server/rental/full_backup.go`（备份表清单）
- `server/sysconfig/registry.go`（站点标题与描述默认值）
- `web/src/api/rental.ts`（Room/Tenant 类型扩展）
- `web/src/views/RoomsView.vue`（宿舍信息表单与三列）
- `web/src/views/TenantsView.vue`（员工与床位表单与六列）
- `web/src/router/index.ts`（`/admin/leases` 路由）
- `web/src/layouts/MainLayout.vue`（导航与标题）
- `web/src/utils/role.ts`、`web/src/stores/auth.ts`、`web/index.html`、
  `web/src/views/DashboardView.vue`、`web/src/views/ReportView.vue`（品牌与角色文案）

---

## 八、联调验证结果（2026-12-29）

用独立端口 8919 + 独立数据目录启动改造版，完整跑通一条业务链路：

**建合同 → 建房源 → 建床位 → 登记费用项 → 登记 3 名住宿员工 → 核对核算**

| 验证项 | 期望 | 实测 |
|---|---|---|
| 站名 | 宿舍管理 | ✅ 升级 `0.18.2` 正常执行，站名与描述已切换 |
| 人均成本 | (12000 + 310.33) ÷ 3 = 4103.44 | ✅ 4103.44 |
| 公司月成本 | 12000 + 310.33 = 12310.33 | ✅ 12310.33 |
| 入住率 | 3 床位占用 ÷ 4 总床位 = 75% | ✅ 75.0% |
| 空置床位 | 4 − 3 = 1 | ✅ 1 张 |
| 床位占用者 | 1/2/3 号床显示李明/王强/赵磊 | ✅ |
| 合同到期提醒 | 2026-12-31 到期 → 2 天后到期 | ✅（修复符号 bug 后） |
| 汇总临期合同数 | 1 | ✅ |

**边界校验（6 项全部按预期拒绝）**

| 场景 | 返回 |
|---|---|
| 删除仍挂着房间的合同 | 400「该合同下还有房间，请先在房源管理里改绑或删除房间」 |
| 床位挂到不存在的房间 | 404「房源不存在」 |
| 住户绑定不属于该房间的床位 | 400「床位不存在」 |
| 重复合同编号 | 400「合同编号已存在」 |
| 非法性别限制值 | 400「性别限制只能是 男 / 女 / 混住」 |
| 退宿日期早于入住日期 | 400「退宿日期不能早于入住日期」 |

**台账隔离（用第二个用户验证）**

| 场景 | 结果 |
|---|---|
| 用户 2 查自己台账的合同 | 空列表 ✅ |
| 用户 2 直接访问用户 1 的合同 ID | 404 ✅ |
| 用户 2 改用户 1 的房间 | 404「房源不存在」✅ |
| 用户 2 的宿舍汇总 | 全 0 ✅ |

**编译与静态检查**

- `go build`（CGO + zig）：✅ 通过
- `go vet ./rental/...`：✅ 通过
- `vue-tsc --noEmit`：✅ 无类型错误
- `npm run build`：✅ 产出 dist
- 浏览器实测：租赁合同页（8 张概览卡 + 合同/床位/费用项三页签）、
  宿舍房源页（床位/宿舍信息/人均成本三列）、住宿员工页（工号/部门/岗位/床位/床位入住日/退宿日六列）全部正确渲染

**过程中修掉的一个真实缺陷**：`dormDaysUntil` 原先返回「今天 − 到期日」，
未来日期得负数，导致「N 天内到期」的合同永远不被标记、临期提醒失效。
已改为「到期日 − 今天」（未来为正），并同步前端显示逻辑。

---

## 九、风险与注意事项

1. **人均成本口径**已写死在代码里（`fillDormRoomMetrics`），
   若公司实际口径是「租金 + 全部费用 ÷ 在住人数」或「按项目分摊」，
   需要改这个函数——改前请与财务确认。
2. **台账隔离**沿用上游机制：合同、床位、费用项都挂在「房源」模块，
   按台账隔离。跨台账共享房源时，**必须在同一个台账**里操作，
   否则会看到「有房间但查不到床位」的现象。
3. **升级 `0.18.3`** 只在站名仍是上游默认值时生效，
   管理员手动改过的站名不会被覆盖——这是有意为之。
4. **备份**：三张新表已进备份清单，但升级到本版本前的旧备份不含这些表，
   恢复旧备份时宿舍数据会是空的（不影响原有功能）。
5. 原项目为 MIT 协议，二次开发可自由商用，但需保留原版权声明与 LICENSE。

---

## 十、2026-12-30 功能裁剪：隐藏抄表 / 账单 / 收款

公司宿舍不向员工收房租、不抄水电表，把这三块整体隐藏（**后端接口与数据表保留**，
改回开关即可恢复）。

### 总开关

`web/src/utils/features.ts`：

```ts
export const BILLING_MODULES_ENABLED = false          // false = 宿舍场景
export const DISABLED_MODULES = ['meters', 'bills', 'payments']
```

所有隐藏逻辑都读这一个开关；要恢复时把它改回 `true` 重新构建即可，不用回滚代码。

### 隐藏了什么

| 层 | 改动 |
|---|---|
| 路由 | `/admin` 下 bills、bill-templates、import/bills、meters、meters/custom、payments 不注册；统计分析 / 统计报表两页也不注册（内容是收入趋势与收缴率，没有账单就没数据）。新增 `/:pathMatch(.*)*` 兜底：旧链接或手输 URL 回 `/admin` 不白屏。登录回落路由表同步剔除被裁模块 |
| 导航 | 侧栏 / 手机底部导航不显示抄表记录、抄表账单、账单模板、收款记录、统计分析、统计报表 |
| 首页 | 本月实收 / 本月欠缴两张卡、本月收缴进度、缴费提醒、本月欠缴户、最近账单全部隐藏；顶部按钮「去抄表记账」换成「登记住宿员工」 |
| 住宿员工 | 表单隐藏：计费与缴费、收费项目勾选、水费计费方式、缴费周期、出账日、缴费日、提前提醒、整单按周期、租金与单价覆盖、入住表底数、首期账单、收据设置。列表隐藏 13 个计费列（水费模式/单价/包月、缴费周期/日、提醒天数、出账日锚点、整单按周期、不参与计费项、计费与缴费、入住水/电/燃气表） |
| 宿舍房源 | 表单隐藏：卫生费、管理费、单价覆盖（电/燃气/峰谷）、抄表底数、收据设置；列表隐藏 5 列（卫生费、管理/物业费、电/燃气单价、抄表底数、计费与缴费）；详情弹窗隐藏计费行 |
| 偏好设置 | 隐藏收据字段卡片、缴费提醒通知卡片、收费项目卡片 |
| 台账设置 | 隐藏表种 / 计费单价 / 缴费与提醒 / 单据抬头四组设置与保存按钮 |
| 权限 | `ledgerStore.canView/canEdit/canFull` 对关闭模块一律返回 false；`ALL_MODULES` 剔除三个模块（成员授权面板不再出现这三个勾选项）；`permScore` / `levelLabelOf` 只算启用模块 |
| 门户 | 租客门户的「我的账单」「缴费记录」路由与导航一并收起 |
| 表格组件 | `useResizableColumns.isVisible(key)` 对不在列配置里的 key 返回 false，避免列被裁掉后表头残留、列宽错位 |

### 验证

- `vue-tsc --noEmit`、`npm run build` 通过
- 8919 端口实测：侧栏只剩「总览 / 宿舍房源 / 租赁合同 / 住宿员工 / 个人资料 / 偏好设置」；
  首页无「本月实收/欠缴/收缴进度/缴费提醒/最近账单」；
  手输 `/admin/bills` 自动跳回 `/admin`；
  房源列表列：位置 / 楼栋 / 单元 / 楼层 / 月租金 / 在租租户 / 床位 / 宿舍信息 / 人均成本 / 操作；
  住宿员工列表列：原有字段 + 工号 / 部门 / 岗位 / 床位 / 床位入住日 / 退宿日；
  两张表单均已无计费字段

### 没裁的部分（按需再说）

- 「退租 / 退租结算 / 入住单据 / 首期账单 / 换房 / 续租 / 住户成员」等操作入口还在，
  其中带账单依赖的按钮已因 `canEdit('bills')=false` 自动消失，剩下的退租/续租等仍可用
- 后端 `bills.go` / `meters.go` 等约 1 万行代码仍在（只是前端入口没了）；确认长期不用后可再清理

### 2026-12-30 补充：关闭租客 / 房源自助申请入口

用户反馈「房源登记链接 / 待审房源 / 入住申请 / 资料变更申请」没用，通过
`SELF_SERVICE_ENABLED = false`（同在 `web/src/utils/features.ts`）关闭：

| 位置 | 隐藏内容 |
|---|---|
| 宿舍房源页 | 顶部「房源登记链接」「待审房源」按钮；每行操作里的「登记链接」 |
| 住宿员工页 | 顶部「入住申请」「资料变更申请」按钮 |
| 路由 | `/apply/:token`（租客自助登记）、`/room-apply/:token`（房源自助登记）公开页重定向回 `/admin` |
| 租客门户 | 「申请修改」按钮 |

后端接口与数据保留，改回 `true` 重新构建即可恢复。

### 2026-12-30 补充：去掉版本更新与支持作者

- 顶栏版本号由可点击的「版本与更新」入口改为**只读版本标签**（`v0.18.2`）
- 删除新版本提示条、赞赏横幅、侧栏「支持作者」按钮、手机端浮动「支持作者」按钮
- 不再挂载 `SupportModal` / `UpdateDialog`，不再调用 `supportStore.init()`（版本检查与赞赏提示都不再触发）
- 系统配置页删除「版本与更新」卡片（检查更新 / 一键更新）
- 偏好设置页删除「支持作者」卡片
- 后端接口与 `stores/support.ts` 保留，改回时恢复引用即可

### 2026-12-30 补充：去掉 GitHub 项目主页

- 侧栏底部「GitHub 项目主页」链接删除
- 偏好设置页「帮助与反馈」区块（GitHub 项目主页 + 问题反馈）删除
- 前端产物中已无 github.com/TechFunWay 链接

### 2026-12-30 补充：一本账多分公司 + 按区域/项目筛选 + 汇总拆分

台账里不止一家公司（食品、保安……），同一本账内需要按分公司区分，并且房源、员工、合同都要能按
「分公司 / 区域 / 项目」筛选，宿舍汇总也要能按这三个维度拆开看。

#### 数据模型

| 表 | 新增字段 | 说明 |
|---|---|---|
| `rooms`（宿舍房源） | `branch` | 所属分公司，普通列 + 索引 |
| `leases`（租赁合同） | `branch` | 合同归属分公司，普通列 + 索引 |

- `rooms.region` / `rooms.project` 是原有列，这次只是把它接进筛选与汇总；`branch` 为本次新增
- 合同的分公司默认从表单填；汇总拆分时以合同的 `branch` 为准（合同是费用与床位的载体）
- 已通过 AutoMigrate 自动加列，旧数据 `branch` 为空，可后续在编辑表单里补

#### 筛选（后端）

- `roomDimensionFilters` 新增 `branch` / `region` / `project` 三个字段，`roomDimensionFiltersFromQuery`
  从 query 读取；`apply()` 同步对 `branch` / `region` / `project` 做精确匹配
- 房源列表 `/api/rental/rooms`、住宿员工列表 `/api/rental/tenants` 复用该筛选器（员工按所属房间的
  维度过滤）
- 合同列表 `/api/rental/leases` 新增 `branch` 筛选，`keyword` 搜索也覆盖分公司字段

#### 汇总拆分（后端）

- `/api/rental/dorm/summary?group_by=branch|region|project` 返回 `groups` 数组
- 新增 `dormGroupSummary` 结构 + `buildDormGroups(db, ledgerIDs, dim)` + `dormGroupKey()`：
  按维度分桶，每桶给出 `key / rooms / beds / occupied_beds / residents / monthly_rent / per_capita_cost / occupancy_rate`
- 不传 `group_by` 时行为与之前完全一致（只返回总计），向后兼容

#### 前端

| 页面 | 新增内容 |
|---|---|
| 宿舍房源 | 顶部筛选区新增「分公司 / 宿舍区域 / 宿舍项目」三个下拉（选项由当前数据去重生成）；表单新增「分公司」输入；列表新增分公司列，`dormInfo()` 展示分公司；导出与筛选汇总同步带上这三个条件 |
| 住宿员工 | 顶部新增同样三个筛选下拉（按员工所属房间的维度过滤），与后端 `tenant` 接口透传 |
| 租赁合同 | 新增「分公司」列与表单字段、列表筛选；新增「按维度拆分」表格，可切换按分公司 / 区域 / 项目查看每组的房间数、床位数、在住人数、月租合计、人均成本、入住率 |
| API 类型 | `RoomLocationFilters` 增加 `branch/region/project`；`Room` / `Lease` 增加 `branch`；新增 `DormGroupSummary` 与 `DormSummary.groups`、`getDormSummary(groupBy)` |

#### 验证

- 后端 `go test ./rental/ -run TestDorm` 共 19 个用例全部通过（含新增
  `TestDormRoomListFiltersByBranchRegionProject`、`TestDormTenantListFiltersByRoomDimension`、
  `TestDormSummaryGroupsByBranch`）
- 副本库 8919 实测：房源按分公司 / 区域 / 项目筛选命中数符合预期；员工按房间维度筛选符合预期；
  汇总拆分「保安分公司 房间 1 / 床位 2/4 / 在住 2 / 月租 8000 / 人均 4000 / 入住率 50%」、
  「食品分公司 房间 1 / 床位 1/2 / 在住 1 / 月租 6000 / 人均 6000 / 入住率 50%」均正确
- 前端 `vue-tsc --noEmit`、`npm run build` 通过，8910 与 8919 均加载 `index-B7NY3gaT.js`
- 浏览器实测租赁合同页「按维度拆分」表格渲染与维度切换正常

> 注：当前权限模型仍是**台账级隔离**（超管对业务数据无特权，非成员即 403）。
> 「一本账多分公司 + 按维度筛选/汇总」解决的是数据归属与查看维度问题；
> 若后续要做到「某用户只能改自己分公司的数据」，需要在现有台账之上再加一层按 `branch` 的行级写权限，
> 届时可复用本次新增的 `branch` 字段。

### 2026-12-30 补充：台账内「按项目」行级权限

需求：**一个公司台账内，按「项目」做行级权限**——某个成员只看到、只改得动自己负责的项目
（房源、员工、合同、宿舍汇总），台账管理者（老板）能看到全部项目；
不需要为每个项目单独建一本账。

#### 权限模型

- 载体仍是成员行 `user_orgs`，新增列 **`projects`**（TEXT，存 JSON 数组，如
  `["北京联通大厦","东海中心002"]`）；
- **空 / 空数组 = 不限项目（看全部）**——台账管理者恒为不限，老成员不受任何影响；
- **非空 = 受限成员**：在该台账内只看得到、只写得进 `project` 命中白名单的数据；
  未填项目的旧数据对受限成员不可见（宁可少看，不漏数据）；
- 与原有「模块 × 档位」叠加生效：先过模块权限（能否进页面/能否写），再过项目范围（能碰哪些行）；
- 只有台账管理者能设置成员的项目范围，成员自己改不了。

#### 后端实现（`server/rental/project_scope.go`）

| 层 | 做法 |
|---|---|
| 判定 | `requestProjectScopes(db,c)` 把本次请求里每个受限台账的白名单缓存到 gin context；`projectAllowed` / `requireProjectAccess` 做单条判定 |
| 自带 `project` 列的表 | `applyProjectColumnScope`：`rooms`、`leases` 直接按 `org_id + project` 过滤（跨台账时未受限台账整表放行，受限台账按白名单精确命中） |
| 挂在房间上的表 | `applyRoomRefScope`：`tenants` / `beds` 走 `room_id IN (SELECT id FROM rooms WHERE 范围条件)` 子查询；`applyTenantRefScope` 处理住户成员；`applyCostItemScope` 处理费用项（优先按房间，只挂合同的按合同） |
| 覆盖接口 | 房源列表/导出/新建/修改/删除/批量删改/归档恢复；员工列表/导出/新建/修改/删除/批量删除/往房间写入（`loadRoom`）；合同列表/新建/修改/删除；床位列表/新建/修改/删除；费用项列表/新建/修改/删除；宿舍汇总 `/rental/dorm/summary` 与按维度拆分 `buildDormGroups`；房间物品/照片按 ID 取数的复核 |
| 写入复核 | 改/删范围外的行：按「不存在」返回 404（不暴露是否存在）；新建/改挂到范围外的项目：403；房源只能绑定被授权项目的合同；受限成员仅授权一个项目时，新建留空自动归到该项目（多项目留空则 400 提示填写） |
| 批量导入 | 受限成员一律拒绝 CSV/XLSX 导入、导入预览校验、批量入库（403 并提示「请逐条录入」）：导入行无法逐行保证项目归属，宁可拒绝 |
| 授权接口 | `PUT /rental/ledgers/:id/members/:uid` 新增可选 `projects` 字段（**缺省=保持原范围不变**，兼容旧客户端；`[]`=清空限制；`["A"]`=只限 A）；`GET /rental/ledgers/:id/members` 返回每个成员的 `projects`；新增 `GET /rental/ledgers/:id/projects` 返回台账里出现过的项目（受限成员只拿到自己的白名单） |
| 台账视图 | `GET /rental/ledgers/mine` 的每本台账增加 `projects`（我在该台账的项目范围），前端据此提示 |

> 未覆盖：抄表 / 账单 / 收款等模块已在界面开关中关闭，且受限成员无法通过界面获得这些模块的
> 权限勾选，故本次未做行级处理；若将来重新打开，需把 `applyRoomRefScope` 接到对应查询上。

#### 前端

| 位置 | 改动 |
|---|---|
| 成员与权限弹窗（`LedgerMembersModal.vue`） | 成员编辑面板新增「数据范围（项目）」：默认勾选「全部项目（不限）」；取消后可勾选台账里已有项目（来自新接口），也可手动输入项目名添加；保存时随 `perms` 一并提交 `projects` |
| 成员摘要 | 受限成员的摘要后追加「· 仅项目：xxx」 |
| 台账 store | 新增 `currentProjects` / `projectRestricted` |
| 宿舍房源 / 住宿员工 / 租赁合同 | 受限成员进入页面时顶部提示「当前账号仅可查看与操作项目：xxx（如需调整请联系台账管理者）」 |
| API 层（`api/ledger.ts`） | `LedgerView` / `LedgerMemberView` 增加 `projects`；`setMemberPerms` 增加可选 `projects` 参数；新增 `getLedgerProjects` |

#### 验证

- 新增 `server/rental/project_scope_test.go` 4 个用例全部通过：
  受限成员的房源 / 员工 / 合同列表只返回授权项目；改删别项目 404、新建别项目 403、留空自动归入；
  绑定别项目合同 400、导入被拒；宿舍汇总与按项目拆分只统计授权项目；授权接口保存/读取/旧客户端兼容
- 回归：`go test ./rental/ -run "TestProjectScope|TestDorm|TestTenant"` 全部通过（208s）；
  更大范围 `TestDorm|TestProjectScope|TestLedger|TestRoom|TestTenant|TestImport|TestExport|TestBatch`
  除 5 个 `TestRoomMove*` 外全部通过——这 5 个失败是 Windows 环境下 `dir.Sync()`
  返回 `Access denied` 的既有环境问题（`room_move.go` 同步日志目录），与本次改动无关
- 前端 `vue-tsc --noEmit`、`npm run build` 通过（产物 `index-CbHZ7UVJ.js` + `index--ty7kYRd.css`）
- 部署：备份原程序/DB/www 到 `backup-before-project-scope-20261230/`，替换 `rental.exe` 与 `www`，
  启动后 `user_orgs.projects` 列已自动迁移，`/api/health` 返回 `0.18.2`，新接口 `/api/rental/ledgers/1/projects` 已注册（未登录 401）
- 注意：编译必须带版本号 ldflags（`-X smallgo/server/version.Version=0.18.2` 等），
  否则程序版本成 `dev`，会被启动前的升级保护以「数据库版本 0.0.1 高于当前程序 dev」拦下

### 2026-12-30 补充：合同并入房源（以房源为合同单位）

需求：**员工宿舍场景下不需要单独的「租赁合同」实体，合同单位就是房源**——一间房 = 一份整租合同，
租期、月租金、押金、中介费、是否签合同、出租方直接记在房源上。

#### 数据模型

- `rooms` 新增房源级租赁信息列（AutoMigrate 自动加列）：
  `start_date`（起租期）、`end_date`（到期日）、`monthly_rent`（月租金，整套）、`deposit`（押金）、
  `agency_fee` / `agency_fee_cycle`（中介费及周期）、`signed`（是否已签合同）、`landlord`（出租方）
- 原 `Lease`（租赁合同）模型与 `/rental/leases` 系列接口删除；`rooms.lease_id`、`cost_items.lease_id` 列保留在库里不再使用
- 费用项（`CostItem`）一律挂在房源上（`room_id` 必填），不再有「只挂合同」的费用项
- **升级 `0.18.2.0 rental_lease_merged_into_room`**：启动时把 `leases` 表里每份合同的租期/月租金/押金/中介费/
  是否签合同/出租方回填到对应房源（只填房源侧空值，不覆盖已有值，幂等）；老库 `leases` 表保留不删
- 月租金口径：`roomEffectiveRent` = 房源级「月租金」优先，没填时回落旧的「默认租金」

#### 接口与统计口径

| 项 | 变化 |
|---|---|
| 合同接口 | `/rental/leases*` 全部移除（404） |
| 房源接口 | `POST/PUT /rental/rooms` 增加 `start_date/end_date/monthly_rent/deposit/agency_fee/agency_fee_cycle/signed/landlord`，校验日期格式与先后、金额非负；列表/导出返回这些字段，并给出派生 `days_to_end`（到期日 − 今天，未填为 -1） |
| 床位 / 费用项 | 不变；费用项创建/修改要求 `room_id` 必填且同台账同项目 |
| 宿舍汇总 `/rental/dorm/summary` | 字段 `leases/lease_overdue/lease_expiring` 改名为 `contracts/contract_overdue/contract_expiring`：`contracts` = 填了起租期/到期日/月租金任一的有租赁信息房源数；到期/临期按房源 `end_date` 判定；月租金合计只计未过期房源；人均成本口径不变 |
| 按维度拆分 `buildDormGroups` | 全部按房间归组：月租金取房间自身月租金（未过期），费用项按房间归组，不再有「合同归组」分支 |
| 项目权限 | `project_scope.go` 去掉合同相关函数；费用项按所属房间收窄；`/rental/ledgers/:id/projects` 候选只取房源 |
| 全量备份 | 表清单去掉 `leases`（保留 `beds`、`cost_items`） |

#### 前端

| 位置 | 改动 |
|---|---|
| 宿舍房源 | 表单「宿舍信息」卡片里用「租赁信息（一间房 = 一份整租合同）」替换原来的「归属租赁合同」下拉：起租期、到期日（日期选择器）、月租金、押金、中介费、中介费周期、出租方、「已签订租赁合同」勾选；列表「宿舍信息」列显示「租期 起 ~ 止」；「月租金 / 人均成本」列继续按房源月租金计算 |
| 床位与费用（原「租赁合同」页） | 导航改名「床位与费用」，路由 `/admin/leases` → `/admin/dorm`（`DormBeds`）；去掉合同页签与合同表单/列表；概览卡片改为：房源数（含「有租赁信息 N 间」）、床位（已住/总+空置）、在住人数（入住率）、人均住宿成本（公司月成本）、在租月租金合计、合同已过期、60 天内到期、空置床位；保留「按维度拆分」表与床位、费用项两个页签 |
| API 层 | `api/dorm.ts` 删除 `Lease` 类型与 `getLeases/createLease/updateLease/deleteLease`，`CostItem` 去掉 `lease_id`，`DormSummary` 字段改为 `contracts/contract_overdue/contract_expiring`；`api/rental.ts` 的 `Room` 去掉 `lease_id/lease_no/lease_end_date/days_to_lease_end`，增加房源级租赁字段与 `days_to_end` |

#### 验证

- 测试更新：`dorm_test.go` 新增/改写 `TestDormRoomContractFields`（房源带租期/月租/押金/中介费创建、非法日期与负金额被拒）、
  `TestDormRoomEndDateExpiring`（`days_to_end` 与汇总临期/过期/月租口径）、`TestDormPerCapitaCostUsesRoomRent` 等；
  `project_scope_test.go` 改为房源月租金口径。`go test -run "TestDorm|TestProjectScope"` 全部通过
- 回归：`TestDorm|TestProjectScope|TestRoom|TestTenant|TestExport|TestImport|TestBatch|TestFullBackup|TestLedger`
  除 7 个 Windows 环境固有失败（5 个 `TestRoomMove*` 目录 fsync Access denied、2 个全量备份用例的路径/重命名权限）外全部通过
- 前端 `vue-tsc --noEmit`、`npm run build` 通过（产物 `index-BS7eyMeu.js` + `index-mQMqaIw6.css`）
- 部署：备份到 `backup-before-room-contract-20261230/`，替换 `rental.exe` 与 `www` 后启动；
  升级记录出现 `0.18.2.0 rental_lease_merged_into_room`，原有 10 条测试数据的合同字段已回填到房源
  （10 间房均有起租期/到期日/月租金，押金/中介费按原值带入）；汇总 `contracts=10、contract_overdue=3、contract_expiring=7、monthly_rent=52257.5` 与改造前一致；
  `/api/rental/leases` 已返回 404，费用项 24 条、床位 124 张、员工 80 人不受影响

### 2026-12-30 补充：月租金列显示修正 + 新增「宿舍负责人」

用户反馈：房源列表「月租金（元）」列显示 0（而人均成本下面写着「月租 13,320.00」）；
「在租租户」这一列想改成「宿舍负责人」或「宿管」，且每间房只显示一位负责人。

#### 月租金显示修正

- 原因：列表「月租金」列取的是旧的 `default_rent`（默认租金），而合同并入房源后，导入数据的月租金记在房源级 `monthly_rent` 上（`default_rent` 为 0）
- 修复：列表/移动端卡片/房源详情的「月租金」统一取 `monthlyRentOf(r)` = 房源 `monthly_rent` 优先、没填回落 `default_rent`（与后端 `roomEffectiveRent`、人均成本口径一致）
- 排序：该列排序键由 `default_rent` 改为 `monthly_rent`，后端按 `COALESCE(NULLIF(monthly_rent, 0), default_rent)` 排序（升/降序均正确）

#### 新增「宿舍负责人」字段（替代「在租租户」列）

- 数据模型：`rooms` 新增 `manager_name`（`size:64`，选填）；房源接口入参/出参同步增加 `manager_name`（≤64 字校验）
- 房源表单「宿舍信息」区块新增「宿舍负责人」输入（与通勤方式说明、床位数量同一行，三列布局）
- 房源列表：列头「在租租户」→「宿舍负责人」（列配置标签同步改，列宽 140），该列**只显示这一位负责人**（未填显示「未指定」，鼠标悬停提示该房在住人员名单）；移动端卡片右侧徽章同样显示负责人
- 房源详情弹窗：字段区新增「宿舍负责人」与「租期」行；原「在租租户」区块改名「在住人员」（仍列出全部在住员工，含姓名/手机/身份证）
- 房源导出：表头「在租租户」→「在住人员」（仍导出全部在住人员姓名）；末尾追加「宿舍负责人」「月租金」「起租期」「到期日」四列（导出字段选择器自动出现）
- 测试数据：给已导入的 10 间房把负责人预填为第一位在住员工（陈珍珍、魏然、杨新宇、仝杰、张涛、王宣、杜长荣、周瑞亮、王海荣、冯宝柱），可在房源编辑里随时改
- 验证：`TestDormRoomContractFields` 增加 `manager_name` 落库断言，`TestDorm|TestExport|TestProjectScope` 全部通过；`vue-tsc` + `npm run build` 通过（产物 `index-BvwISHtB.js`）；部署后接口验证 `sort=monthly_rent` 升序 150→850→1200、降序 21037.5→13320→9200，`manager_name` 正常返回

### 2026-12-30 补充：房源导入模板改为宿舍字段

用户反馈「房源导入模板里面的信息跟目前的宿舍房源表头不一致」——原模板还是租房口径
（默认租金、卫生费、管理费、电费/燃气单价、水表/电表/燃气表底数…），宿舍字段一个都没有。

- **模板表头（28 列，与宿舍房源表单/列表一致）**：
  房号、项目名称、分公司、区域、小区、楼栋、单元、楼层、宿舍负责人、性别限制、房间类型、几居室、
  距项目距离(km)、通勤时间(分钟)、通勤方式说明、床位数量、起租期、到期日、月租金、押金、中介费、
  中介费周期、是否签订合同、出租方、定位地址、面积(㎡)、房源类型、备注
  - 附带 2 行宿舍示例数据；文件名改为「宿舍管理-房源导入模板」
  - 模板里不再出现旧计费列
- **导入解析**：`roomColumns` 改为宿舍字段在前、旧计费列追加末尾（兼容旧模板与历史导出回导）；
  `importRoomRow` / `previewRoomRow` 改为按列名取值（不再依赖固定下标），新增宿舍字段校验：
  性别限制（男/女/混住，也认「女生宿舍/男生宿舍/男/女宿舍」）、起租期/到期日（YYYY-MM-DD 且到期不早于起租）、
  中介费周期（一次性/月/季/年）、是否签订合同（是/否/true/false）、宿舍负责人 ≤64 字、出租方 ≤120 字、
  距离/通勤/床位/月租金/押金/中介费为非负数字；房源类型也认「小区住宅/自建房」
- **导入预览页**：房源预览只展示 28 个宿舍列（旧计费列不在界面出现，但行数据里保留，提交时原样带回不丢）；
  起租期/到期日为日期控件，性别限制/中介费周期/是否签订合同/房源类型为下拉
- **表头别名**：新增宿舍列别名；修正冲突别名（「小区」不再认「区域/项目」，「默认租金」不再认「月租/月租金」，
  避免和宿舍的「区域/项目名称/月租金」列抢列）
- **测试**：新增 `TestDormRoomImportTemplate`（模板含宿舍列、不含旧计费列；按模板导入宿舍字段全部落库；
  性别非法/日期倒挂整行报错）；更新 `TestRoomHouseTypeImportExportAndTemplates`（按列名组装行）、
  `TestRoomExportIncludesListExtraFields`（表头改「在住人员」）。导入导出/宿舍/项目权限回归全部通过
- **部署**：备份到 `backup-before-dorm-template-20261230/`；线上验证：下载模板 28 列宿舍表头正确，
  上传模板走导入预览 → 28 个宿舍列、两行示例分别识别为 update（01号宿舍 北京联通大厦）/ create，字段解析正确

### 2026-12-30 补充：房源导入可一并导入住宿员工

用户反馈「房源不能直接把住宿员工导入吗？」→ 在房源导入模板里增加一列 **「住宿员工」**（位于「床位数量」之后，共 29 列）：

- 填写方式：多人用顿号 / 中英文逗号 / 分号 / 斜杠 / 空白分隔（如 `陈珍珍、张玉坤、王舒情`），自动去重；模板 2 行示例已带上姓名
- 导入房源时（老导入接口与导入预览逐行提交同一套逻辑）：房源落库后逐个登记为在住员工
  - 同名在住员工自动跳过（重复导入同一行幂等，不会重复建人）
  - 自动分配床位：优先占该房现有空床（按床位 id 升序）；床位不够自动补建「N号床」并绑定；
    实际床位数超过「床位数量」时同步把容量调大
  - 入住日期取房源起租期（`move_in_date` / `check_in_date` 同时写入），备注写「随房源导入」
- 校验：姓名 ≤64 字；预览行会提示「将同时登记住宿员工 N 人（同名在住员工自动跳过，床位自动分配）」
- 别名：住宿员工 / 住宿人员 / 入住员工 / 入住人员 / 员工姓名 / 实际居住姓名 / 入住名单
- 测试：`TestDormRoomImportTemplate` 扩展为校验 3 名员工登记、床位各占一张、入住日期取起租期、重复导入不重复建人；新增 `TestDormSplitImportStaffNames`；导入导出/宿舍/项目权限回归全部通过
- 线上验证：模板 29 列含「住宿员工」，上传模板预览两行分别提示将登记 3 人、无错误；已部署（`index-CHwgci4-.js`）

### 2026-12-30 补充：总览「租约到期提醒」改按房源租赁信息

用户反馈：总览的租约到期提醒要关联到房源的租赁信息（一间房 = 一份整租合同），之前关联的是住宿人。

- 后端 `/rental/stats` 的 `lease_due` 改口径：取**房源**的 `end_date`（60 天内到期含已过期、按到期日升序、最多 20 条），
  不再取住宿员工的 `lease_end_date`；**已归档房源不计**；按项目权限收窄（受限成员只看到授权项目）。
  返回项：`id/room_id`、`name`（项目名称，没填回落小区/分公司/房号）、`room_no`、`room_label`、`lease_end_date`、`days_left`
- 前端总览「租约到期提醒」：标题/角标/条目跳转改为**宿舍房源**页（`/admin/rooms`，条目带 `keyword=房号`）；角标单位「户」→「间」；
  空态文案改「60 天内没有到期的房源合同。」；条目显示 项目名称 + 房号 + 剩余/过期天数
- 测试：新增 `TestDormStatsLeaseDueUsesRoomEndDate`（员工个人到期日很远不影响、归档房源不提醒、已过期照常提醒且按到期日升序）；`TestStats*` 全部通过
- 线上验证：`lease_due` 返回 10 间房（3 间已过期：亚运村宾馆/主语餐饮/雄安移动；5 间 1 天后到期；21号宿舍 21 天后；东莞中移在线 60 天后），
  21号宿舍没填项目名称回落显示分公司「东光股份」。已部署（`index-BAC8NlFY.js`）

### 2026-12-30 补充：管理员直接新增账号

用户需求：管理员账户可以直接添加账号——用户名 + 密码直接写入系统，不用对方先自助注册再审核。

- 后端 `user` 包新增 `AdminCreateUser(db, username, password, phone)` 与接口 `POST /api/users`（需超级管理员或管理员有「用户管理」权限）：
  - 跳过 `allow_register` / `register_need_approval`：管理员建的账号直接可用（status=1），角色为普通用户 user、is_super=false
  - 校验与注册一致：用户名非空 ≤64 字且不重复（重名 409）、密码强度（至少 6 位 / ≤72 字节）、手机号选填且格式校验
  - 同一事务里执行用户创建钩子（自动建个人台账），失败整体回滚；`auth_version=1`、生成 api_key
  - 业务权限仍按台账在各台账「成员与权限」里维护（不是全局授权）
- 前端「用户管理」页（系统配置 → 用户管理）用户列表右上角新增「＋ 新增账号」按钮：弹窗填 用户名*、密码*、手机号（选填），创建成功提示并刷新列表
- 测试：新增 `TestAdminCreateUserDirectly`（建号后可直接登录、自动建个人台账、重名 409、密码过短/空用户名 400、普通用户调用 403），回归通过
- 线上验证：`POST /api/users` 建号 → 新账号登录成功 → `DELETE /api/users/:id` 清理，测试账号删除后库里仍只有 admin

### 2026-12-31：单台账默认模式 + 成员权限并入用户管理

用户需求：「台账能改成就默认一个吗？成员与管理，我想放到用户管理模块里面，就是给不同人员开设不同权限」。

#### 设计
- 底层 `orgs / user_orgs` 与多台账模型完整保留，通过开关收敛为单台账口径：
  - 后端 `server/rental/single_ledger.go` 的 `SingleLedgerMode = true`（测试环境 `setupEnv` 显式置 false 以保持既有多台账用例）；
  - 前端 `web/src/utils/features.ts` 的 `SINGLE_LEDGER_MODE = true`。
  - 任一侧改回 false 即可恢复个人台账 + 共同台账模型，无需迁移数据。

#### 后端
- 默认台账 = 最早的一条 `kind=shared`（生产库即承载全部宿舍数据的 org 1）；新库首个账号注册时自动建「公司宿舍台账」并设其为管理者。
- 每个非租户账号创建时自动加入默认台账（`status=active`、**无任何模块权限**），由管理员授权；已有成员的权限与项目范围原样保留。
- `resolveLedger` 在单台账模式下忽略 `?ledger_id`，业务请求一律锁定默认台账（避免浏览器残留旧个人台账 id 串台）；`parseLedgerIDParam` 同理。
- `GET /api/rental/ledgers/mine` 只返回默认台账一条，展示名固定「公司宿舍台账」；隐藏个人台账与待接受邀请。
- `canManageLedger`：单台账模式下，除台账 owner 外，拥有「用户管理」后台权限的管理员也可直接给成员授权；管理接口在单台账模式下直接把账号加为正式成员（无 pending 两步）。
- 测试：新增 `TestSingleLedgerMode`（mine 仅一条、新账号默认无权限、直接授权、带旧个人台账 id 建房源仍落默认台账）；`TestSingleLedgerMode|TestLedger|TestAdminCreateUserDirectly|TestProjectScope|TestDorm` 全部通过。

#### 前端
- 顶栏隐藏台账切换器，改为静态「公司宿舍台账」标识；窄屏顶栏恢复一行；无权限提示改「联系管理员在用户管理中勾选权限」。
- `stores/ledger.ts` 只保留默认台账，`switchLedger` 在单台账模式失效；房源页「移动」入口隐藏；总览「开启共同管理」引导因无个人台账自动不显示。
- 用户管理页新增「业务权限」列与每行「业务权限」按钮：
  - 新增 `MemberPermEditor.vue`（角色模板：只读 / 宿管 / 主管 + 模块档位 view/edit/full + 按项目数据范围，按 `ALL_MODULES` 动态渲染，不出现已关闭的抄表/账单/收款）；
  - 新增 `UserBusinessPermModal.vue`（按人读取/设置权限与项目范围，缺成员行时直接加入；owner 显示只读提示）；
  - 新增账号后自动弹出该账号的「业务权限」窗口；审批文案同步更新。
- 验证：`vue-tsc --noEmit` + `npm run build` 通过（`index-DtPBJC5a.js`）；带版本号构建 exe 并部署到 `backup-before-single-ledger-20261231/` 备份后替换；线上 `/api/health` 正常、mine 返回唯一「公司宿舍台账」、members 保留「测试」的全权限+「亚运村宾馆」项目范围、带 `ledger_id=3` 查房源仍返回 org_id=1 的数据。

### 2026-12-31 补充：非账单权限成员登记住宿员工报 403（保存失败）

- 现象：测试账号（只开了房源/住宿员工/统计分析权限 + 项目范围）在「住宿员工」登记租户，页面提示「保存失败，请重试」；日志 `POST /api/rental/tenants 403`，后端原因为 `没有「账单」模块的权限，请联系该台账的管理者为你的账号勾选`。
- 根因：公司宿舍裁剪后「首期账单」勾选框已隐藏（`billingEnabled=false`），但 `TenantsView.vue` 的 `createFirstBill` 默认仍为 `true`，提交时仍带 `create_first_bill: true`，服务端按账单模块写权限校验后 403；前端 `catch` 又把真实原因吞成了固定文案。
- 修复：`create_first_bill` 改为 `!editing && billingEnabled && ledgerStore.canEdit('bills') && createFirstBill.value`；`openCreate` 同步初始化；`catch` 优先展示服务端 `message`。
- 验证：用测试账号令牌复现 `create_first_bill=true` 返回 403 与上面文案、`false` 返回 200 建档成功（临时数据已清理）；`vue-tsc` + `npm run build` 通过（`index-CE5Q94qG.js`），已替换 `www/` 并验证首页与 `/api/health`。

### 2026-12-31 补充：住宿员工登记表单精简（登记住户 / 房源默认含已租 / 去掉入住成员 / 日期合并）

- 「登记租户」→「登记住户」：按钮、弹窗标题（登记住户/编辑住户）、空态文案、姓名占位符同步改名。
- 所属房源：去掉「显示已租房间」勾选框，下拉默认列出全部房源（已租房间带「（已租）」标注）；默认选中第一间空闲房，没有空闲房则选第一间房。
- 去掉表单里的「入住成员（选填）」区块及相关前端逻辑（校验、payload 不再传 members，省略字段=服务端不动已有成员；列表的「成员」弹窗保留）。
- 日期去重：数据核对 79 条住户 `move_in_date == check_in_date`、`lease_end_date`/`check_out_date` 均为空，确认重复。公司宿舍口径（billingEnabled=false）下：
  - 表单隐藏「入住日期 / 到期时间」（及租期快捷 chip），只保留「床位入住日 / 退宿日」；
  - 保存时自动同步 `move_in_date=check_in_date`、`lease_end_date=check_out_date`，保持后端旧字段口径；
  - 列表隐藏「入住日期 / 租约到期日」两列，保留「床位入住日 / 退宿日」（移动端卡片同步）；
  - 老数据打开编辑时 `check_in_date` 为空则用 `move_in_date` 回显。
- 验证：`vue-tsc` + `npm run build` 通过（`index-wMue0VOt.js`）并已部署；接口实测新建/编辑（check_out → lease_end 同步）200 通过，临时数据已清理。

### 2026-12-31 补充：业务权限弹窗逻辑梳理

用户反馈「用户业务权限这里逻辑不够清晰」。原界面问题：顶部「当前权限」是已保存值、与下面编辑中的勾选对不上；套过模板后手动改项，模板仍显示模板名；项目范围用「不勾=全部」的反义逻辑 + 黄色警告，容易误会。
- 重做 `MemberPermEditor.vue` 为四段式：
  1. **权限模板**：下拉改为受控，只有当前勾选与模板完全一致才显示模板名，手动改过自动显示「自定义（按下方各项勾选）」；
  2. **模块权限**：每模块一行（用途说明 + 下拉：无权限/查看/操作/完全），底部一行解释档位含义；
  3. **数据范围（项目）**：改为「全部项目 / 仅限指定项目」二选一按钮组；仅限时出现已选计数、全选/清空、项目勾选、手动添加；一个都没选时保存拦截并提示（不再把空选择悄悄当全部）；
  4. **保存后效果**：实时按当前勾选显示摘要（模块档位 + 项目范围），无任何模块权限时黄色提醒。
- `UserBusinessPermModal.vue`：顶部信息条区分显示「账号 · 台账 · 当前已生效权限」；保存/取消移到弹窗底部 footer（走 Modal 的 footer 插槽），保存由 `editorRef.submit()` 触发校验；owner 显示只读说明 + 「知道了」。
- 验证：`vue-tsc` + `npm run build` 通过（`index-C1Waz_OI.js`）并已部署。

### 2026-12-31 补充：隐藏介绍费

- 新增前端开关 `utils/features.ts` 的 `REFERRAL_ENABLED = false`（后端字段与历史数据保留，改回 true 恢复）。
- 隐藏范围：新增/编辑房源表单的「介绍费（选填）」区块；房源列表/移动端卡片的介绍费徽标；房源详情的介绍费字段；免登录房源登记页的「介绍费（选填）」区块；待审房源里的介绍费提示；系统配置里的「介绍费」分组。
- 验证：`vue-tsc` + `npm run build` 通过（`index-BzeLKHzn.js`），已替换 `www/`，`/api/health` 正常。

### 2026-12-31 补充：项目维护入口（项目 → 分公司 / 区域）

用户需求：加一个简单的项目维护入口，统一维护「项目 → 分公司 / 区域」，避免宿管在房源表单手打出错。
- 后端新增 `server/rental/projects.go`：`projects` 表（org_id + name 唯一、branch、region）+ 路由
  `GET/POST /api/rental/projects`、`PUT/DELETE /api/rental/projects/:id`（读=房源查看档，增改=房源操作档，删=房源完全档）：
  - `ensureProjectsFromRooms`：打开项目列表时自动把房源里已有、字典里没有的项目补建进来（分公司/区域取该项目下有值的房源），历史数据无需迁移；
  - 修改项目：改名或改分公司/区域会在同一事务里同步更新该项目名下**全部房源**的 project/branch/region；
  - 删除项目：还有房源在用时拒绝（含归档房源），提示先改房源所属项目；
  - 项目列表带各项目房源数；受限项目成员只看到/操作自己授权范围内的项目；
  - `handleLedgerProjects`（权限弹窗候选项目）同步并入字典里已建但尚无房源的项目。
- 前端：
  - 新增 `ProjectMaintenanceModal.vue`：项目名称+分公司+区域 新增/编辑/删除，列表显示「N 间房源」，有房源的项目删除按钮禁用；分公司/区域输入带已有值联想；仅房源完全档显示删除；
  - `RoomsView.vue` 列表操作栏新增「项目维护」按钮（房源操作档可见）；新增/编辑房源表单的「项目名称」改为下拉选择，选中后自动带出并锁定「分公司 / 区域」（只读），编辑老房源时按字典回显；无项目时提示先去项目维护新增；
  - 新增/编辑房源保存时仍写 project/branch/region 三个字段保持统计/筛选兼容；房源/住宿员工的项目筛选下拉并入字典项目。
- 测试：新增 `TestProjectsMaintenance`（自动补建、重名拒绝、新增、修改同步房源、有房源禁删、移走后可删）；`TestProjectsMaintenance|TestProjectScope|TestSingleLedgerMode|TestDorm` 通过。
- 部署：备份到 `backup-before-projects-20261231/` 后替换 `rental.exe` 与 `www/`；线上接口验证自动补建 8 个历史项目（东海中心002项目/东莞中移在线/主语餐饮/亚运村宾馆/北京联通主语/北京联通大厦/沙河移动/雄安移动）并带房源数；首页 `index-B4kKy6H2.js`。

### 2026-12-31 补充：项目维护移入左侧边栏 + 项目内绑定成员权限

用户需求：把项目维护放到左侧边栏，并结合用户权限，直接在项目维护里绑定某个用户的管理和编辑权限。
- 导航/路由：新增 `/admin/projects`「项目维护」页（`ProjectsView.vue`，挂 `rooms` 模块权限，侧栏业务导航在「宿舍房源」之后显示）；移除房源页的「项目维护」按钮与旧弹窗 `ProjectMaintenanceModal.vue`。
- 项目维护页（`ProjectsView.vue`）：顶部新增/编辑项目表单（项目名称/分公司/区域），下方项目列表显示 房源数、分公司/区域、**负责成员**（姓名 + 级别徽标）；操作含「绑定成员」「编辑」「删除」。
- 项目成员绑定（`ProjectMembersModal.vue` + `projects.go` 新接口）：
  - 权限级别：**管理**（房源/住宿员工/统计分析 full，可增删改/导入）、**编辑**（房源/住宿员工 edit、统计 view，不能删除）、**只读**（三模块 view）；
  - 底层复用现有权限模型：绑定 = 把项目名写入该账号 `user_orgs.projects` 白名单 + 按级别写入模块权限，因此与「用户管理 → 业务权限」实时互通；同一账号绑定多个项目时权限级别为账号级统一生效（取最近设置，提示文案已写明）；
  - 接口：`GET /api/rental/projects/member-options`（返回 `can_manage` 与候选账号，排除租户、停用账号与台账管理者）、`PUT /api/rental/projects/:id/members/:uid {level}`（绑定/调级）、`DELETE /api/rental/projects/:id/members/:uid`（解绑）；绑定/解绑仅台账 owner 或有「用户管理」后台权限的管理员可操作（`canManageLedger`）；
  - 解绑后若账号不再负责任何项目，清空其模块权限，避免白名单为空被当成「全部项目」误放开；项目改名同步改写成员白名单，项目删除同步清理白名单（空则清权限）；
  - `GET /api/rental/projects` 返回每项目 `members`（user_id/username/display_name/level）；`level` 由账号模块权限反推（full/full=manage、edit/edit=edit、view=view、否则 none）。
- 测试：新增 `TestProjectMemberBinding`（绑定 edit→权限 edit/edit/view、列表带成员、调级 manage、项目改名同步白名单、解绑清空权限）；`TestProjectsMaintenance|TestProjectMemberBinding|TestProjectScope|TestSingleLedgerMode` 全部通过。
- 部署：备份到 `backup-before-project-members-20261231/` 后替换 `rental.exe` 与 `www/`；线上验证「项目维护」接口返回「亚运村宾馆 → 成员 测试:manage」，member-options 仅返回普通账号「测试」（已排除 owner）；首页 `index-Da5bXkml.js`。

### 2026-12-31 补充：移除用户管理里的「业务权限」入口（权限统一收口到项目维护）

- 需求：项目维护里已能按项目绑定成员并设 管理/编辑/只读，用户管理里的业务权限入口多余，移除。
- 前端 `AdminUsersView.vue`：
  - 去掉「业务权限」列（`userColumns` 与表格/移动端卡片）、每行业务权限图标按钮与移动端「业务权限」按钮；
  - 去掉 `UserBusinessPermModal` 弹窗、成员摘要加载（`loadMembers`/`businessPermLabel`/`openBusinessPerm`）、新增账号后自动弹出业务权限窗口的逻辑，以及不再需要的 import（`getLedgerMembers`、`ALL_MODULES`、`useLedgerStore` 等）；
  - 保留账号管理（显示名/启停/重置密码/删除/批量）与超管专属的「后台权限」；标题与各弹窗文案改为引导去「项目维护」绑定项目。
- 删除不再使用的组件 `UserBusinessPermModal.vue`、`MemberPermEditor.vue`。
- 文案收口：`MainLayout.vue` 无权限提示改为「联系管理员在『项目维护』中把你的账号绑定到项目并设置级别」；`ProjectsView.vue`、`ProjectMembersModal.vue` 里提到「用户管理 → 业务权限」的说明同步改为「账号业务权限统一在项目维护维护」。
- 后端接口与数据不变（绑定仍写 `user_orgs.projects` + 模块权限），用户管理页仅去掉入口。
- 验证：`vue-tsc` + `npm run build` 通过（`index-Dd3d-CUe.js`）并替换 `www/`；`/api/health` 正常；现有数据「测试」仍为 org1 成员、项目白名单 `["亚运村宾馆"]`、权限 rooms/tenants/analytics=full。

### 2026-12-31 补充：项目维护仅超级管理员可见/可用

- 前端：
  - 侧栏「项目维护」项加 `superOnly: true`，`visibleMainNav` 仅在 `authStore.isSuperAdmin` 时渲染（仍需 rooms 模块可见）；
  - 路由 `/admin/projects` 加 `meta.superOnly`，守卫里非超管手敲 URL 按默认落地规则送回（首个可见业务页/个人资料）。
- 后端（`projects.go` / `single_ledger.go`）：
  - `POST/PUT/DELETE /api/rental/projects`、`GET /api/rental/projects/member-options`、`PUT/DELETE /api/rental/projects/:id/members/:uid` 增加 `user.RequireSuperAdmin(db)` 前置门禁；
  - `GET /api/rental/projects` 仍对房源查看权开放（房源表单的项目下拉/筛选依赖它），但 `members`（负责成员与级别）只对超级管理员返回，普通成员拿到空数组；
  - `canManageLedger` 在单台账默认台账上额外放行超级管理员（原为 owner 或用户管理权限管理员）。
- 测试：新增 `TestProjectsSuperAdminOnly`（普通账号可读列表但 members 为空；增/改/删项目与 member-options、绑定成员均 403；超管可新增/看成员选项）；`TestProjectsSuperAdminOnly|TestProjectsMaintenance|TestProjectMemberBinding|TestProjectScope|TestSingleLedgerMode` 全部通过。
- 部署：备份到 `backup-before-projects-super-20261231/` 后替换 `rental.exe` 与 `www/`（`index-CxQOndyC.js`）；线上验证：超管列表返回成员（测试: edit，已绑 3 个项目），普通账号列表不含成员、创建项目 403、member-options 返回「只有超级管理员可以执行此操作」。

### 2026-12-31 补充：隐藏系统配置「租客登记与单据」分组

- 用户反馈该组（启用 AI 识别 / AI API Key / 模型 / 接口地址 / 租客登记链接基址 / 单据抬头 / 单据联系电话 / 单据底部备注 / 少交多交结转次月）与现有宿舍功能无关。
- 归因：这些配置均属早期租房场景——AI 识别与登记链接只服务租客自助登记（`SELF_SERVICE_ENABLED=false` 已关），单据抬头/电话/备注只用于收费单据打印、结转次月只影响新生成账单（抄表/账单/收款 `BILLING_MODULES_ENABLED=false` 已关）。
- 改法：`utils/features.ts` 新增 `RENTAL_CONFIG_GROUP_ENABLED = false`；`ConfigGroupList.vue` 的 `groups` 计算里整组跳过 `group === 'rental'`。后端注册的配置键、已保存值与读取逻辑全部保留，改回 `true` 即恢复；系统配置页与偏好设置页（同一组件）同时隐藏。
- 验证：`vue-tsc` + `npm run build` 通过（`index-DWruJRrq.js`），已备份 `backup-before-config-hide-20261231/` 并替换 `www/`；`/api/health` 正常。

### 2026-12-31 补充：隐藏系统配置「计费默认」「自动出账单」分组

- 用户反馈计费默认组（水/电/燃气表启停、水费计费方式/单价/包月、电价/峰谷价、燃气单价、缴费周期、缴费日、提前提醒天数、收款金额抹零）没用处。
- `utils/features.ts` 新增 `BILLING_CONFIG_GROUPS_ENABLED = false`；`ConfigGroupList.vue` 隐藏 `billing` 与同口径的 `autobill`（自动出账单/统一出账日）两组；后端配置键与数据保留。
- 验证：`vue-tsc` + `npm run build` 通过（`index-g_T2HLzp.js`），已部署，`/api/health` 正常。系统配置页现在只剩：访问控制、数据安全（定时导出）、站点/外观/备份/系统维护等通用分组。

### 2026-12-31 补充：业务配置页隐藏用不到的 5 项

- 现有业务配置共 8 项（`rental_business_configs`），逐项评估：
  - 隐藏（抄表/出账/收款口径，模块已关）：`meter_display`（读数与金额格式）、`first_bill_mode`（首期账单押金）、`meter_due_first`（抄表记录排序）、`bill_due_first`（账单列表催缴排序）、`payment_stat_basis`（收款统计口径）；
  - 保留：`image_upload`（图片上传压缩，房源物品照片/住宿员工附件仍在用）、`tenant_import_match`、`tenant_import_auto_create_room`（住宿员工页「导入」批量建档在用）。
- `utils/features.ts` 新增 `HIDDEN_BUSINESS_CONFIG_KEYS`（`BILLING_MODULES_ENABLED=true` 时为空数组）；`AdminBusinessConfigView.vue` 加载后按该清单过滤展示；后端配置行、businessConfigStore 读取与接口校验保持不变（改回开关即恢复显示）。
- 验证：`vue-tsc` + `npm run build` 通过（`index-KFVB3F76.js`），已部署，`/api/health` 正常。

### 2026-12-31 补充：移除个人资料里的 API Key 与安全问题，并去掉登录后设置安全问题的提示

- `ProfileView.vue`：删掉「API Key」区块（展示/复制/重新生成）与「安全问题」区块（设置/修改/增减组），移除相关状态与接口调用（`regenerateAPIKey`、`getSecurityQuestions`、`setSecurityQuestionsList`）；保留修改密码与账号信息。
- `MainLayout.vue`：删掉登录后强制引导的「设置安全问题」弹窗（`showSecurityModal` / `goToSecurityQuestions` / `dismissSecurityPrompt` 及相关 watch、`refreshSecurityQuestions` 调用），并清理不再使用的 `Modal` 导入。
- 后端 `/api/security/*`、`/api/auth/apikey`、`users.api_key` 与已有安全问题数据全部保留；登录页「忘记密码」入口仍在（仅对已设置过安全问题的账号可用，管理员可在用户管理里重置密码）。
- 验证：`vue-tsc` + `npm run build` 通过（`index-BSgql51l.js`），已替换 `www/`，`/api/health` 正常，打包产物中已无「你尚未设置安全问题」文案。

### 2026-12-31 补充：新增房源「宿舍信息」必填 + 分公司/区域与项目维护字典联动

- 用户反馈：新增房源宿舍信息应必填；分公司/区域跟项目维护里已有的分公司/区域没关联、下拉没选项。
- `RoomsView.vue` 改动：
  - 区块标题改「宿舍信息（必填）」，核心四项标 `*` 必填并在 `save()` 校验：**分公司、区域、项目名称、床位数量（需大于 0）**；其余（性别限制、房间类型、几居室、距离、通勤、负责人、租赁信息）仍为选填。
  - 表单「分公司」「区域」由手输 input 改为 `<select>`：候选取自项目维护字典（`projects` 的 branch/region）并并入历史房源取值与当前值；「区域」在已选分公司时只列该分公司在字典里维护过的区域（未选分公司时列全部字典区域 + 历史区域）；选中项目后仍自动带出并锁定分公司/区域（字典里该字段为空时不锁定，可手选）。
  - 列表顶部筛选「分公司 / 区域」候选同样并入项目维护字典值（此前只取房源已有值，新建项目未建房源时筛不到）。
- 验证：`vue-tsc` + `npm run build` 通过（`index-Dy4N9oDI.js`），已替换 `www/`，`/api/health` 正常。

### 2026-12-31 补充：程序内「分公司」统一改名「公司」

- 前端（`web/src` 17 处相关文件中的 43 处文案）与后端（`server/rental` 9 个文件中的 55 处文案/提示）全部把「分公司」替换为「公司」：
  - 房源列表/住宿员工筛选与表单、项目维护页与弹窗、宿舍汇总拆分维度、导入模板列头与提示、导入预览说明、后端校验提示（如「公司不能超过 64 个字」）与相关注释/测试数据；
  - 内部字段名（DB 列 `branch`、API 参数 `branch`、JSON 字段 `branch`）保持不变，避免数据迁移。
- 兼容：导入列别名保留旧表头识别——`import_columns.go` 的「公司」列别名含 `公司 / 分公司 / 所属公司 / 所属分公司`，旧模板/旧导出文件仍可导入；新导出模板列头为「公司」。
- 验证：`go test ./rental/ -run "TestDorm|TestProjectsMaintenance|TestProjectScope|TestRoomImportExport|TestImport"` 通过；`vue-tsc` + `npm run build` 通过（`index-D9hnCFGM.js`，产物内无「分公司」字样）；备份 `backup-before-rename-branch-20261231/` 后部署 exe + www，`/api/health` 正常。

### 2026-12-31 补充：「床位与费用」并入「宿舍房源」页

- 用户需求：把床位与费用揉到宿舍房源里面。
- 改动：
  - 把原独立页面 `views/LeasesView.vue` 抽成可嵌入组件 `components/DormBedCostPanel.vue`（去掉 PageHeader 与 page-container，去掉重复的项目范围提示，其余概览卡片、按公司/区域/项目拆分、床位/费用项两个子页签与弹窗原样保留），并删除 `LeasesView.vue`。
  - `RoomsView.vue` 顶部新增页内页签：**房源列表 / 床位与费用**；`?tab=dorm` 直达床位与费用，切换时用 `router.replace` 同步查询参数；房源列表整块用 `v-if="pageTab === 'rooms'"` 包裹，`v-else` 渲染床位与费用面板。
  - 侧栏移除「床位与费用」入口；路由 `/admin/dorm` 改为重定向到 `/admin/rooms?tab=dorm`（旧书签可用）；总览页两张卡片（在租月租金合计、人均住宿成本）跳转同步改为 `/admin/rooms?tab=dorm`。
- 验证：`vue-tsc` + `npm run build` 通过（`index-BY2aFAjk.js`），已替换 `www/`，`/api/health` 正常。

### 2026-12-31 补充：「偏好设置」两项并入「个人资料」

- 背景：偏好设置页目前只剩两项有效内容——显示名（个人资料区）与主题模式（外观组；收据字段/账单声明两项已随账单模块在页面里过滤）。按用户要求并入个人资料页。
- `ProfileView.vue`：新增「显示名」卡片（原偏好设置的显示名表单，保存逻辑同源：`updateProfile` + `authStore.setDisplayName`）与「外观」卡片（复用 `ConfigGroupList`，只请求 `theme_mode` 一项；保存后同步 `themeStore.setMode`）。
- `SettingsView.vue` 删除；侧栏移除「偏好设置」入口；路由 `/admin/settings` 改为重定向 `/admin/profile`（旧链接可用）。
- 验证：`vue-tsc` + `npm run build` 通过（`index-BR8u5L3I.js`），已替换 `www/`，`/api/health` 正常。

### 2026-12-31 补充：个人资料页布局重排

- 问题（截图）：修改密码与账号信息同排但账号信息卡片被拉高留白大；显示名为整行超宽输入框；外观沿用配置列表组件样式突兀。
- 调整 `ProfileView.vue`：
  - 两列网格 `lg:grid-cols-2 items-start`（不再拉伸等高）：第 1 张「账号信息」卡片内合并显示名编辑（分割线分隔、输入框+保存按钮同行、字数计数与提示紧凑）；
  - 第 2 张「修改密码」原样；
  - 第 3 张「外观」独立紧凑卡片，「主题模式」改为三段式分段按钮（跟随系统 / 浅色 / 深色），点击即保存 `theme_mode` 并切换主题，失败显示错误；
  - 移除对 `ConfigGroupList` / `getUserConfigMeta` 的依赖。
- 验证：`vue-tsc` + `npm run build` 通过（`index-QFvtYN3U.js`），已替换 `www/`，`/api/health` 正常。

### 2026-12-31 补充：个人资料页布局再优化（视觉平衡）

- 反馈：上一版左列「账号信息 + 外观」两张、右列只有「修改密码」，右下留白明显；显示名「5/40」与标题分居两端显乱。
- 调整：
  - 顶部 hero 压缩高度（p-6→p-5、头像 80→64、标题字号略收）；
  - 上方两张卡（账号信息含显示名 ｜ 修改密码）等宽等高并排（`items-stretch`），密码表单 flex 纵向撑满，高度对齐；
  - 「显示名」标题与字数计数收在同一行左侧，说明/输入/提示紧凑排列；
  - 「外观」改为底部整条横向窄卡（左侧图标+标题+副标题，右侧三段式主题按钮），不再单独占左列半边。
- 验证：`vue-tsc` + `npm run build` 通过（`index-b7LMH5FN.js`），已替换 `www/`，`/api/health` 正常。

### 2026-12-31 补充：个人资料页去掉「外观」区块

- 顶栏已有主题切换按钮，个人资料页底部的「外观 / 主题模式」横条移除；相关 `themeOptions`、`selectTheme`、`updateConfig` 调用一并删除，页面只保留账号信息（含显示名）与修改密码两卡并排。
- 后端 `theme_mode` 配置与顶栏切换逻辑不变。
- 验证：`vue-tsc` + `npm run build` 通过（`index-B79MJEXe.js`），已替换 `www/`，`/api/health` 正常。

### 2026-12-31 补充：住宿员工去掉「导入」与「粘贴识别」

- `TenantsView.vue`：操作栏移除「导入」「粘贴识别」两个按钮；空态文案改为只用「登记住户」；移除 `TenantPasteModal` 弹窗、引用、状态与相关注释；删除组件 `components/TenantPasteModal.vue`。
- 路由 `/admin/import/tenants`（name `ImportTenants`）改为重定向到 `/admin/tenants`，旧地址不报错。
- 保留：导出（含勾选导出）、登记/编辑住户、成员弹窗等；后端导入与粘贴解析接口未删，仅去掉前端入口。
- 验证：`vue-tsc` + `npm run build` 通过（`index-QPmfQBXK.js`），已替换 `www/`，`/api/health` 正常。

### 2026-12-31 补充：项目维护、用户管理新增批量导入与模板下载

- 后端新增 `server/rental/admin_imports.go`（路由挂在 SetupAdmin 管理端组）：
  - 项目维护（仅超级管理员）：`GET /api/rental/projects/import/template`（xlsx，列：项目名称/公司/区域）、`POST /api/rental/projects/import`（CSV/XLSX，≤2MB、≤500 行；按项目名称 upsert：已存在且公司/区域有变化则更新并同步该项目名下全部房源，无变化计入未变，新项目新建；逐行错误原因返回 `{created,updated,skipped,failed,errors[]}`；审计日志 `rental_project_import`）。
  - 用户管理（用户管理后台权限）：`GET /api/users/import/template`（xlsx，列：用户名/密码/显示名/手机号）、`POST /api/users/import`（复用 `user.AdminCreateUser`：直接可用、普通用户、自动入默认台账；重名/密码不合规/手机号非法/显示名超 40 字记为失败行；成功后可写显示名；审计 `user_import`）。
- 前端：新增通用弹窗组件 `AdminImportModal.vue`（说明 + 模板列提示 + 下载模板 + 选文件 + 导入结果统计与失败行明细，成功后触发父页刷新）；`ProjectsView.vue` 页头新增「批量导入」；`AdminUsersView.vue` 用户列表头部新增「批量导入」；`api/rental.ts`、`api/user.ts` 增加对应接口与类型。
- 测试：新增 `TestAdminImportTemplates`、`TestProjectBatchImport`、`TestUserBatchImport` 全部通过；`vue-tsc` + `npm run build` 通过（`index-mSAxQwnU.js`）；备份 `backup-before-admin-imports-20261231/` 后部署 exe + www；线上验证两个模板均返回 xlsx、项目导入幂等行返回 `skipped=1`、普通账号调用返回 403。

### 2026-12-31 补充：退租结算自定义水/电/燃气单价 + 去掉「按末表重算水电燃气」按钮

- 需求：住宿员工退租结算页面，水表/电表/燃气表单价可自定义并联动重算；去掉「按末表重算水电燃气」按钮。
- 前端 `CheckoutSettlementModal.vue`：
  - 「末表读数」区每行单价由只读文本改为可编辑数字输入（水：元/吨或包月元/月；电：元/度；燃气：元/方；峰谷分时房：峰、谷两行各自独立单价，总电表行显示分峰谷计价）；`prices` 初值取结算预览的单价。
  - 去掉「按末表重算水电燃气」按钮及 `recalculateMeterFees`；改为联动：修改末表读数或任意单价即时重算水费/电费/燃气费（`auto_calc_fees=true`），下方费用合计/应退/应补同步更新；手动改水/电/燃气费金额仍会取消自动重算标记。
  - 校验新增单价不得为负；确认提交时 `final_reading` 带上 `water_price/elec_price/gas_price/elec_peak_price/elec_valley_price`，由服务端按同口径复核并写入结算快照。
- 后端 `checkout_settlement.go`：`checkoutManualFinalReading` 支持用请求里传入的单价覆盖结算预览单价（不传保持原单价，兼容旧调用方；负数/非法返回 400），`auto_calc_fees` 重算与快照均按自定义单价执行。
- 测试：
  - 新增 Go 测试 `TestCheckoutSettlementCustomUnitPrices`（自定义单价 水7/电2/燃气4 重算得 105/240/60、合计405、应退595、快照保存自定义单价；负数单价 400 拒绝），`TestCheckoutSettlement` 全套通过；
  - 浏览器实测退租结算弹窗：水 10×5=50 → 改单价 8 变 80 → 改读数 12 变 96；电 20×2=40、燃气 3×4=12；合计 132 同步更新；页面已无「按末表重算水电燃气」按钮并显示自动重算提示。
- 部署：备份 `backup-before-checkout-price-20261231/` 后替换 `rental.exe` 与 `www/`（`index-C2wOvoRf.js`），`/api/health` 正常。

### 2026-12-31 检查：备份管理在二开系统下的数据完整性

- 结论：二开数据全部落在 SQLite 表/列中（projects、beds、cost_items、rooms 扩展字段、user_orgs.projects 白名单、business_configs 等），全盘备份（ZIP）用 `VACUUM INTO` 截整库 + attachments/contracts/uploads/exports 四目录，备份→恢复不会丢二开数据；仅「数据库备份(.db)」不包含文件且只回滚数据库。
- 新增回归测试 `TestFullBackupRestorePreservesDormCustomData`：种入项目字典、床位、费用项、台账成员项目白名单/权限、房源宿舍扩展字段 → 全盘备份 → 删改这些数据 → 恢复 → 重开库逐项校验全部还原；与 `TestFullBackupRestoreRoundTripAndPreSnapshot` 等通过。
- 线上现状：`rental_full_backup_auto_enabled=false`、`data/full-backups/` 为空（从未做过全盘备份）；`backup_auto_enabled=true` 但 `data/backups/` 只有升级前快照目录、无每日 `backup_*.db`；WebDAV 异地备份关闭；`data/exports/` 有 12-29/12-30 两份定时导出。

### 2026-12-31 补充：接入公司 logo 与东光橙品牌色调

- 品牌资源：由 `无水印LOGO只有LOGO.png` 裁切去边生成 `web/public/logo-mark.png`（256px 透明底），并重做 `favicon-16/32/192/512.png`、`favicon.ico`、`apple-touch-icon.png`（白底内缩 15px），删除旧 favicon.svg；manifest 名称改「东光股份 · 宿舍管理」、theme_color `#E86410`；index.html 增加 `theme-color`。
- 后端 `server/server/server.go` 增加 `/logo-mark.png` 静态路由（其余静态文件为白名单式注册，否则会被 SPA 回退成 index.html）。
- 主题色 `styles/themes.css`：brand 50–900 全量换为东光橙（500 `#E86410`、600 `#CC4F0C`、700 `#A63D0C`…）；light 背景/边框/弱文字改暖中性色（背景 `250 248 245`、边框 `232 226 218`），dark 改暖黑棕（背景 `18 15 12`、表面 `26 21 17`）；accent 由紫改金橙 `245 163 40`。
- `tailwind.config.js` `brand-gradient` 改为 700→600→500→400 的橙色渐变（对齐 logo 渐变，白字对比度足够）。
- 布局：`MainLayout.vue` 侧栏品牌位改白底圆角托 + logo + 「东光股份 · 宿舍台账」副标题，顶栏标题前加小 logo；`AuthShell.vue` 登录/注册页 logo 徽标改公司 logo、背景 aurora/卡片辉光/流光边框/底色全部换暖橙与深暖棕；`TenantLayout.vue` 侧栏同款 logo；`DashboardView.vue` 总览横幅右侧加白色剪影 logo 水印；`LoginView.vue` 飞牛确认弹窗改主题渐变与深暖底、文案「租房管理」→「宿舍管理」；`NotifyChannelsCard.vue` 占位符同步；全站 `accent-indigo-500` 复选框改 `accent-brand-500`；`MainLayout`/`AuthShell` 清理旧首字母 `siteInitial`。
- 验证：`vue-tsc` + `npm run build` 通过（`index-C9t2EdDA.js` / `index-BpX3VBPB.css`），备份 `backup-before-brand-20261231/www` 后部署 www 与带 `/logo-mark.png` 路由的 rental.exe；浏览器实测登录页（暖橙极光 + logo）、总览（橙色横幅 + 白色 logo 水印）、宿舍房源页、深色模式均正常，`/logo-mark.png` 返回 image/png。

### 2026-12-31 补充：侧栏未选中导航图标配色跟随品牌橙

- 问题：截图反馈侧栏未选中项的图标仍是旧的暖灰底（`bg-muted`）+ 灰褐色图标，与东光橙品牌不统一。
- `MainLayout.vue`（业务导航、租客门户、系统管理三处）与 `TenantLayout.vue` 的 `.nav-icon` 未选中态改为 `bg-brand-500/10 text-brand-600 hover:bg-brand-500/20 dark:bg-brand-500/15 dark:text-brand-300`；选中态保持白字 + 白色半透明图标底。
- 验证：`vue-tsc` + `npm run build` 通过（`index-couQRKnY.js` / `index-DH5Hd12l.css`），已替换 `www/`；浏览器实测侧栏图标为品牌橙、与选中项协调。

### 2026-12-31 补充：总览与宿舍房源图标去重

- 问题：侧栏「总览」与「宿舍房源」用了同一个房子图标。
- `MainLayout.vue`：总览（桌面侧栏 mainNav 与手机底部导航 `mainNavIcons.overview` 两处）改为四格仪表盘图标；「宿舍房源」保留房子图标。
- 验证：`vue-tsc` + `npm run build` 通过（`index-CtLs7y0B.js` / `index-BeYtCfoX.css`），已替换 `www/`，浏览器实测侧栏图标无重复。

### 2026-12-31 补充：清空全部测试数据恢复干净系统

- 需求：库内数据均为测试数据，清空还原干净系统。
- 清理前完整备份：`backup-before-clean-20261231/`（整个 `data/` 目录 + `rental.config.json`，约 58MB，含旧库/日志/导出/升级快照）。
- 清理方式（停服务后对 `data/db/rental.db` 执行，事务内 DELETE + VACUUM）：
  - 清空 46 张业务/日志表：rooms、tenants、beds、cost_items、fee_items、leases、projects、orgs、user_orgs、audit_logs、user_sessions 等（含空表补删）；重置 sqlite_sequence；
  - `users` 只保留 id=1 的 `admin` 超管（密码与 auth_version 不变，原登录态继续有效），删除测试账号；
  - 保留系统级表：`system_configs`、`rental_business_configs`、`upgrade_records`（升级记录/版本保护依赖）；保留 `data/device.id`、`.upgrade_guard.verified.json`、`.last_preupgrade_snapshot`。
  - 清空运行目录：`data/exports/*`、`data/backups/*`、`data/full-backups/*`、`data/logs/*`、`data/uploads/*`。
- 重启后验证：`/api/health` 正常；`/api/auth/setup-required=false`；`/api/rental/ledgers/mine` 仅返回自动重建的「公司宿舍台账」（admin owner）；房间/住户/床位/项目/费用项/审计日志均为 0；用户列表仅 admin；总览页正常显示 0 的空状态。
