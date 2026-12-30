// dorm.go — 宿舍管理域：租赁合同（Lease）、床位（Bed）、费用项（CostItem）
// 与台账级宿舍汇总。
//
// 背景（2026-12-29，公司宿舍台账改造）：
// 公司原来的宿舍台账是 Excel 清单（一行一人 + 房间字段纵向合并），它管的不是
// 「向租户收租」，而是这条链路：
//
//	公司签整租房源合同 → 安排员工入住床位 → 每月核算住宿成本（人均成本）
//
// rental 原生模型是「房东按房/按租户出账单收款」，缺三块东西：
//
//  1. Lease   租赁合同：房间之上的「房源批次/合同」层。一个合同可含多间房
//     甚至多栋楼（公司 Excel 的「序号」列），含区域/项目/租期/月租金/押金/
//     中介费/是否签订租赁合同。合同级租期与到期提醒都挂在这里。
//  2. Bed     床位：房间下的床位实体，支撑「床位数 / 空置床位 / 入住率」，
//     取代原表里靠备注手写的「空置N个床位」。
//  3. CostItem 费用项：把「水电费 / 采暖 / 其他费用 / 中介费」四个自由文本列
//     升级成「类型 + 金额 + 周期 + 承担方 + 是否计入人均成本」的结构化记录，
//     让「谁承担、摊不摊进入住成本」可统计、可筛选。
//
// 核算口径（与公司现行 Excel 一致）：
//
//	人均成本 = 房间月租金 ÷ 实际居住人数（在住租户 + 在住住户成员）
//
// 分子可选择把「计入人均成本」的按月费用项一并摊入（物业费、网费这类）。
// 月租金优先取房间绑定的合同租金，其次取房间默认租金。
//
// 权限口径：合同与床位归「房源」模块（ModuleRooms），费用项同样挂在房源模块
// ——它们都是房源主数据的一部分，与房间同生命周期。台账隔离沿用既有机制
// （org_id + 可见台账集合），写入必须落在明确的一个台账里。
package rental

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"smallgo/server/response"
	"smallgo/server/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// ---------------------------------------------------------------------------
// 模型
// ---------------------------------------------------------------------------

// Lease 租赁合同：公司（用工方）与出租方签订的**整租房源**合同。
//
// 它是「房间」之上的上一层：Excel 台账里一个「序号」往往对应一份合同，
// 底下挂若干间房（甚至男/女两栋楼），所以合同与房间是一对多。
type Lease struct {
	ID       uint `gorm:"primarykey" json:"id"`
	UserID   uint `gorm:"index" json:"-"`                                          // 录入人戳，仅溯源
	LedgerID uint `gorm:"column:org_id;index;not null;default:0" json:"ledger_id"` // 归属台账

	// LeaseNo 合同编号/序号（沿用 Excel 台账的「序号」列，唯一性按台账内判定）。
	LeaseNo string `gorm:"size:64;index" json:"lease_no"`
	// Branch 分公司（如 食品分公司、保安分公司）；一本账里多分公司时用来分组。
	Branch string `gorm:"size:64;index" json:"branch"`
	// Region 区域（大区/片区，如 总部直管、华北一区）。
	Region string `gorm:"size:64;index" json:"region"`
	// Project 项目名称（公司驻地项目，如 北京联通大厦、东海中心002项目）。
	Project string `gorm:"size:128;index" json:"project"`
	// Address 合同地址（整套房地址，可与房间地址不同）。
	Address string `gorm:"size:200" json:"address"`

	// StartDate 起租期 / EndDate 到期日，均为 YYYY-MM-DD 文本。
	// 沿用既有日期字段的存法（文本），方便与租户的 move_in_date 同口径比较。
	StartDate string `gorm:"size:16" json:"start_date"`
	EndDate   string `gorm:"size:16;index" json:"end_date"`

	// MonthlyRent 月租金（**整套**月租，不是人均价）。
	MonthlyRent float64 `json:"monthly_rent"`
	// Deposit 押金（一次性，可退）。
	Deposit float64 `json:"deposit"`
	// AgencyFee 中介费；AgencyFeeCycle 说明其周期（一次性/月/季/年）。
	AgencyFee      float64 `json:"agency_fee"`
	AgencyFeeCycle string  `gorm:"size:16" json:"agency_fee_cycle"`
	// Signed 是否已签订租赁合同（公司 Excel 的「是否签定租赁合同」列）。
	Signed bool `json:"signed"`
	// Landlord 出租方（房东/出租方名称或联系方式，合并存一处）。
	Landlord string `gorm:"size:120" json:"landlord"`
	Notes    string `json:"notes"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Bed 床位：房间下的床位实体。
//
// Status 说的是**床位自身状态**（可用/维修/停用），「是否有人住」由
// tenants.bed_id 反查得出——这样人退了床位自动变空置，不需要手工维护。
type Bed struct {
	ID       uint `gorm:"primarykey" json:"id"`
	UserID   uint `gorm:"index" json:"-"`                                          // 录入人戳
	LedgerID uint `gorm:"column:org_id;index;not null;default:0" json:"ledger_id"` // 归属台账
	RoomID   uint `gorm:"index;not null" json:"room_id"`                           // 所属房间

	// BedNo 床位号（如 1号床、上下铺记 A/B）。
	BedNo string `gorm:"size:32" json:"bed_no"`
	// Bunk 上下铺：上铺/下铺/''（单层床）。
	Bunk string `gorm:"size:16" json:"bunk"`
	// Status 床位状态：可用(默认)/维修/停用。
	Status string `gorm:"size:16;default:'可用'" json:"status"`
	Notes  string `json:"notes"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CostItem 宿舍费用项：把「水电费/采暖/其他费用/中介费」结构化。
//
// 关键字段是 Bearer（承担方：员工/公司/项目/房东）与 IncludeInPerCapita
// （是否计入人均成本）。原 Excel 里这两件事都混在一句自然语言里，
// 例如「水费：10元/吨 电费：1.8元/度」「公司定额承担」「物业费：310.33/月」。
type CostItem struct {
	ID       uint `gorm:"primarykey" json:"id"`
	UserID   uint `gorm:"index" json:"-"`                                          // 录入人戳
	LedgerID uint `gorm:"column:org_id;index;not null;default:0" json:"ledger_id"` // 归属台账

	RoomID  uint `gorm:"index" json:"room_id"`   // 归属房间（0 = 只挂合同）
	LeaseID uint `gorm:"index" json:"lease_id"`  // 归属合同（可选）

	// CostType 费用类型：水电费/采暖费/物业费/网费/管理费/垃圾清理费/燃气费/
	// 中介费/押金/其他。未识别的一律归到「其他」。
	CostType string `gorm:"size:32;index" json:"cost_type"`
	// Amount 金额（元）。
	Amount float64 `json:"amount"`
	// Cycle 周期：一次性/月/季/年。空视为「月」。
	Cycle string `gorm:"size:16" json:"cycle"`
	// Bearer 承担方：员工/公司/项目/房东。空视为「公司」。
	Bearer string `gorm:"size:16;index" json:"bearer"`
	// IncludeInPerCapita 是否计入人均成本（摊进入住人头的费用）。
	IncludeInPerCapita bool `json:"include_in_per_capita"`
	// Unit 单价说明（如「元/吨」「元/度」）——抄表类费用常只有单价没有总额。
	Unit  string `gorm:"size:32" json:"unit"`
	Notes string `json:"notes"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ---------------------------------------------------------------------------
// 枚举与校验
// ---------------------------------------------------------------------------

// 床位状态。
const (
	bedStatusAvailable = "可用"
	bedStatusRepair    = "维修"
	bedStatusDisabled  = "停用"
)

// 费用承担方。
const (
	dormBearerEmployee = "员工"
	dormBearerCompany  = "公司"
	dormBearerProject  = "项目"
	dormBearerLandlord = "房东"
)

// 费用周期。
const (
	dormCycleOnce  = "一次性"
	dormCycleMonth = "月"
	dormCycleQuarter = "季"
	dormCycleYear  = "年"
)

// 房间性别限制（Excel 的「男/女宿舍」列，拆成枚举 + 房号）。
const (
	dormGenderMale   = "男"
	dormGenderFemale = "女"
	dormGenderMixed  = "混住"
)

// dormCostTypes 费用类型白名单（前端下拉用；后端也按它归一化）。
var dormCostTypes = []string{
	"水电费", "采暖费", "物业费", "网费", "管理费", "垃圾清理费",
	"燃气费", "中介费", "押金", "其他费用",
}

// normalizeDormCostType 归一化费用类型，不在白名单里的一律归「其他费用」。
func normalizeDormCostType(v string) string {
	v = strings.TrimSpace(v)
	for _, t := range dormCostTypes {
		if v == t {
			return v
		}
	}
	return "其他费用"
}

// normalizeDormCycle 归一化周期：空 → 月；一次性/月/季/年按原值。
func normalizeDormCycle(v string) string {
	switch strings.TrimSpace(v) {
	case dormCycleOnce, dormCycleMonth, dormCycleQuarter, dormCycleYear:
		return strings.TrimSpace(v)
	}
	return dormCycleMonth
}

// normalizeDormBearer 归一化承担方：空 → 公司（公司宿舍里的大头由公司承担）。
func normalizeDormBearer(v string) string {
	switch strings.TrimSpace(v) {
	case dormBearerEmployee, dormBearerCompany, dormBearerProject, dormBearerLandlord:
		return strings.TrimSpace(v)
	}
	return dormBearerCompany
}

// dormCycleMonthlyFactor 一个周期折算成「每月多少」的系数。
// 一次性不进入月度成本（0），季 = 1/3，年 = 1/12。
func dormCycleMonthlyFactor(cycle string) float64 {
	switch normalizeDormCycle(cycle) {
	case dormCycleOnce:
		return 0
	case dormCycleQuarter:
		return 1.0 / 3.0
	case dormCycleYear:
		return 1.0 / 12.0
	default:
		return 1
	}
}

// dormDaysUntil 返回「到期日 - 今天」的天数：未来为正、已过期为负。
// 日期非法或为空返回 -1（调用方按「未填到期日」处理，不计入临期）。
//
// 符号方向必须与 ExpiringSoon 的判断（0 <= days <= 60）一致：早期版本这里
// 返回的是「今天 - 到期日」，未来日期得负数，导致「N 天内到期」的合同
// 永远不被标记，宿管因此看不到临期提醒。
func dormDaysUntil(date string) int {
	date = strings.TrimSpace(date)
	if date == "" {
		return -1
	}
	now := time.Now()
	// 两端必须用同一个时区解析：time.Parse 走 UTC，而 today 是本地时区，
	// 混算会被时区偏移截断（东八区下「5 天前」会算成 4 天）。
	t, err := time.ParseInLocation("2006-01-02", date, now.Location())
	if err != nil {
		return -1
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	// 用整数天差，避免小时级余数被截断。
	return int((t.Unix() - today.Unix()) / 86400)
}

// dormValidDate 校验 YYYY-MM-DD；空值合法（表示未填）。
func dormValidDate(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" {
		return true
	}
	_, err := time.Parse("2006-01-02", v)
	return err == nil
}

// checkRoomLeaseBinding 校验房间要绑定的合同存在、且与房间同台账。
// 返回空串表示校验通过。
func checkRoomLeaseBinding(db *gorm.DB, ledgerID, leaseID uint) string {
	if leaseID == 0 {
		return ""
	}
	var lease Lease
	if err := db.First(&lease, leaseID).Error; err != nil {
		return "绑定的租赁合同不存在"
	}
	if lease.LedgerID != ledgerID {
		return "绑定的租赁合同不在当前台账"
	}
	return ""
}

// applyTenantDormFields 把宿舍扩展字段落到住户档案上（工号/部门/岗位/
// 入住退宿日期/占用床位）。原 Excel 台账只有姓名，这些字段是补出来的。
func applyTenantDormFields(t *Tenant, req *tenantRequest) {
	t.EmployeeNo = strings.TrimSpace(req.EmployeeNo)
	t.Department = strings.TrimSpace(req.Department)
	t.JobTitle = strings.TrimSpace(req.JobTitle)
	t.CheckInDate = strings.TrimSpace(req.CheckInDate)
	t.CheckOutDate = strings.TrimSpace(req.CheckOutDate)
	t.BedID = req.BedID
}

// checkTenantBedBinding 校验住户占用的床位：存在、属于该房间、且同台账。
// 返回空串表示校验通过。
func checkTenantBedBinding(db *gorm.DB, roomID, ledgerID, bedID uint) string {
	if bedID == 0 {
		return ""
	}
	var bed Bed
	if err := db.First(&bed, bedID).Error; err != nil {
		return "床位不存在"
	}
	if bed.RoomID != roomID {
		return "床位不属于所选房源"
	}
	if bed.LedgerID != ledgerID {
		return "床位不在当前台账"
	}
	return ""
}

// validateTenantDormFields 校验宿舍扩展字段（日期格式、床位归属）。
func validateTenantDormFields(db *gorm.DB, roomID, ledgerID uint, req *tenantRequest) string {
	if !dormValidDate(req.CheckInDate) || !dormValidDate(req.CheckOutDate) {
		return "入住与退宿日期必须是 YYYY-MM-DD 格式"
	}
	if req.CheckInDate != "" && req.CheckOutDate != "" && req.CheckOutDate < req.CheckInDate {
		return "退宿日期不能早于入住日期"
	}
	if len([]rune(req.EmployeeNo)) > 64 {
		return "工号不能超过 64 个字"
	}
	if len([]rune(req.Department)) > 128 {
		return "部门不能超过 128 个字"
	}
	return checkTenantBedBinding(db, roomID, ledgerID, req.BedID)
}

// ---------------------------------------------------------------------------
// 路由
// ---------------------------------------------------------------------------

func setupDormRoutes(api *gin.RouterGroup, db *gorm.DB) {
	view := requireModule(db, ModuleRooms, PermView)
	edit := requireLedgerModule(db, ModuleRooms, PermEdit)
	full := requireLedgerModule(db, ModuleRooms, PermFull)

	// 租赁合同（房源批次层）
	api.GET("/rental/leases", view, handleLeaseList(db))
	api.POST("/rental/leases", edit, handleLeaseCreate(db))
	api.PUT("/rental/leases/:id", edit, handleLeaseUpdate(db))
	api.DELETE("/rental/leases/:id", full, handleLeaseDelete(db))

	// 床位
	api.GET("/rental/beds", view, handleBedList(db))
	api.POST("/rental/rooms/:id/beds", edit, handleBedCreate(db))
	api.PUT("/rental/beds/:id", edit, handleBedUpdate(db))
	api.DELETE("/rental/beds/:id", full, handleBedDelete(db))

	// 费用项
	api.GET("/rental/cost-items", view, handleCostItemList(db))
	api.POST("/rental/cost-items", edit, handleCostItemCreate(db))
	api.PUT("/rental/cost-items/:id", edit, handleCostItemUpdate(db))
	api.DELETE("/rental/cost-items/:id", full, handleCostItemDelete(db))

	// 宿舍台账汇总（总览页用）：床位/入住/合同到期/成本
	api.GET("/rental/dorm/summary", requireModule(db, ModuleAnalytics, PermView), handleDormSummary(db))
}

// ---------------------------------------------------------------------------
// 租赁合同
// ---------------------------------------------------------------------------

// leaseView 合同出参视图：附房间数与到期状态。
type leaseView struct {
	Lease
	RoomCount    int `json:"room_count"`
	DaysToEnd    int `json:"days_to_end"`  // 距到期天数：未来为正、已过期为负；-1 = 未填到期日
	Overdue      bool `json:"overdue"`     // 已过期
	ExpiringSoon bool `json:"expiring_soon"` // 60 天内到期
}

type leaseRequest struct {
	LeaseNo        string  `json:"lease_no"`
	Branch         string  `json:"branch"`
	Region         string  `json:"region"`
	Project        string  `json:"project"`
	Address        string  `json:"address"`
	StartDate      string  `json:"start_date"`
	EndDate        string  `json:"end_date"`
	MonthlyRent    float64 `json:"monthly_rent"`
	Deposit        float64 `json:"deposit"`
	AgencyFee      float64 `json:"agency_fee"`
	AgencyFeeCycle string  `json:"agency_fee_cycle"`
	Signed         bool    `json:"signed"`
	Landlord       string  `json:"landlord"`
	Notes          string  `json:"notes"`
}

func validateLeaseRequest(req *leaseRequest) string {
	req.LeaseNo = strings.TrimSpace(req.LeaseNo)
	req.Branch = strings.TrimSpace(req.Branch)
	req.Region = strings.TrimSpace(req.Region)
	req.Project = strings.TrimSpace(req.Project)
	req.Address = strings.TrimSpace(req.Address)
	req.StartDate = strings.TrimSpace(req.StartDate)
	req.EndDate = strings.TrimSpace(req.EndDate)
	req.Landlord = strings.TrimSpace(req.Landlord)
	if req.LeaseNo == "" {
		return "合同编号不能为空"
	}
	if len([]rune(req.LeaseNo)) > 64 {
		return "合同编号不能超过 64 个字"
	}
	if len([]rune(req.Address)) > 200 {
		return "合同地址不能超过 200 字"
	}
	if req.MonthlyRent < 0 || req.Deposit < 0 || req.AgencyFee < 0 {
		return "月租金、押金与中介费不能为负数"
	}
	if !dormValidDate(req.StartDate) || !dormValidDate(req.EndDate) {
		return "起租期与到期日必须是 YYYY-MM-DD 格式"
	}
	if req.StartDate != "" && req.EndDate != "" && req.EndDate < req.StartDate {
		return "到期日不能早于起租期"
	}
	return ""
}

func handleLeaseList(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		page, pageSize := utils.NormalizePage(utils.Atoi(c.Query("page"), 1), utils.Atoi(c.Query("pageSize"), 20))
		query, empty := scopeLedger(db.Model(&Lease{}), c)
		if empty {
			response.SuccessPage(c, []leaseView{}, 0, page, pageSize)
			return
		}
		// 按项目行级权限（2026-12-30）：受限成员只看得到被授权项目的合同。
		query = applyProjectColumnScope(query, c, db)
		if keyword := strings.TrimSpace(c.Query("keyword")); keyword != "" {
			like := "%" + keyword + "%"
			query = query.Where("(lease_no LIKE ? OR branch LIKE ? OR region LIKE ? OR project LIKE ? OR address LIKE ? OR landlord LIKE ?)",
				like, like, like, like, like, like)
		}
		if branch := strings.TrimSpace(c.Query("branch")); branch != "" {
			query = query.Where("branch = ?", branch)
		}
		if region := strings.TrimSpace(c.Query("region")); region != "" {
			query = query.Where("region = ?", region)
		}
		if project := strings.TrimSpace(c.Query("project")); project != "" {
			query = query.Where("project = ?", project)
		}
		var total int64
		if err := query.Count(&total).Error; err != nil {
			response.ErrorInternal(c, "查询合同失败")
			return
		}
		leases := make([]Lease, 0)
		if err := query.Order("end_date ASC, id ASC").
			Offset(utils.Offset(page, pageSize)).Limit(pageSize).
			Find(&leases).Error; err != nil {
			response.ErrorInternal(c, "查询合同失败")
			return
		}
		views := buildLeaseViews(db, leases)
		response.SuccessPage(c, views, total, page, pageSize)
	}
}

func buildLeaseViews(db *gorm.DB, leases []Lease) []leaseView {
	views := make([]leaseView, 0, len(leases))
	roomCounts := map[uint]int64{}
	if len(leases) > 0 {
		ids := make([]uint, 0, len(leases))
		for _, l := range leases {
			ids = append(ids, l.ID)
		}
		type row struct {
			LeaseID uint
			N       int64
		}
		rows := make([]row, 0)
		if err := db.Model(&Room{}).Select("lease_id, count(*) AS n").
			Where("lease_id IN ? AND COALESCE(archived, 0) = ?", ids, false).
			Group("lease_id").Scan(&rows).Error; err == nil {
			for _, r := range rows {
				roomCounts[r.LeaseID] = r.N
			}
		}
	}
	// 到期状态：到期日早于今天 = 已过期；空到期日不计入过期也不计入临期。
	today := time.Now().Format("2006-01-02")
	for _, l := range leases {
		days := dormDaysUntil(l.EndDate)
		overdue := strings.TrimSpace(l.EndDate) != "" && l.EndDate < today
		views = append(views, leaseView{
			Lease:         l,
			RoomCount:     int(roomCounts[l.ID]),
			DaysToEnd:     days,
			Overdue:       overdue,
			ExpiringSoon:  !overdue && days >= 0 && days <= 60,
		})
	}
	return views
}

func handleLeaseCreate(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req leaseRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.ErrorBadRequest(c, "合同信息不完整")
			return
		}
		if msg := validateLeaseRequest(&req); msg != "" {
			response.ErrorBadRequest(c, msg)
			return
		}
		writeLedger, ok := writeLedgerID(c)
		if !ok {
			response.ErrorBadRequest(c, "请指定要操作的台账（ledger_id）")
			return
		}
		// 按项目行级权限：新建合同必须落在被授权的项目里（仅授权一个且留空时自动归入）。
		project, ok := normalizeProjectForWrite(db, c, writeLedger, req.Project)
		if !ok {
			return
		}
		req.Project = project
		var dup int64
		db.Model(&Lease{}).Where("lease_no = ? AND org_id = ?", req.LeaseNo, writeLedger).Count(&dup)
		if dup > 0 {
			response.ErrorBadRequest(c, "合同编号已存在")
			return
		}
		lease := Lease{
			UserID: currentUserID(c), LedgerID: writeLedger,
			LeaseNo: req.LeaseNo, Branch: req.Branch, Region: req.Region, Project: req.Project,
			Address: req.Address, StartDate: req.StartDate, EndDate: req.EndDate,
			MonthlyRent: req.MonthlyRent, Deposit: req.Deposit,
			AgencyFee: req.AgencyFee, AgencyFeeCycle: normalizeDormCycle(req.AgencyFeeCycle),
			Signed: req.Signed, Landlord: req.Landlord, Notes: req.Notes,
		}
		if err := db.Create(&lease).Error; err != nil {
			if isDuplicateKey(err) {
				response.ErrorBadRequest(c, "合同编号已存在")
				return
			}
			response.ErrorInternal(c, "创建合同失败")
			return
		}
		response.Success(c, lease)
	}
}

func handleLeaseUpdate(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		lease, ok := findDormLease(db, c)
		if !ok {
			return
		}
		if !requireLedgerWrite(db, c, lease.LedgerID, ModuleRooms, PermEdit) {
			return
		}
		if writeLedger, ok := writeLedgerID(c); !ok {
			response.ErrorBadRequest(c, "请指定要操作的台账（ledger_id）")
			return
		} else if lease.LedgerID != writeLedger {
			response.ErrorNotFound(c, "合同不存在")
			return
		}
		var req leaseRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.ErrorBadRequest(c, "合同信息不完整")
			return
		}
		if msg := validateLeaseRequest(&req); msg != "" {
			response.ErrorBadRequest(c, msg)
			return
		}
		// 按项目行级权限：改完的合同项目必须仍在被授权范围内。
		project, ok := normalizeProjectForWrite(db, c, lease.LedgerID, req.Project)
		if !ok {
			return
		}
		req.Project = project
		var dup int64
		db.Model(&Lease{}).Where("lease_no = ? AND org_id = ? AND id <> ?", req.LeaseNo, lease.LedgerID, lease.ID).Count(&dup)
		if dup > 0 {
			response.ErrorBadRequest(c, "合同编号已存在")
			return
		}
		lease.LeaseNo = req.LeaseNo
		lease.Branch = req.Branch
		lease.Region = req.Region
		lease.Project = req.Project
		lease.Address = req.Address
		lease.StartDate = req.StartDate
		lease.EndDate = req.EndDate
		lease.MonthlyRent = req.MonthlyRent
		lease.Deposit = req.Deposit
		lease.AgencyFee = req.AgencyFee
		lease.AgencyFeeCycle = normalizeDormCycle(req.AgencyFeeCycle)
		lease.Signed = req.Signed
		lease.Landlord = req.Landlord
		lease.Notes = req.Notes
		if err := db.Save(lease).Error; err != nil {
			response.ErrorInternal(c, "保存合同失败")
			return
		}
		response.Success(c, lease)
	}
}

// handleLeaseDelete 删除合同。底下还挂着房间时拒绝——先解绑，避免房间变成
// 没有合同的孤儿（公司 Excel 里「序号」是房间的归属依据，丢了就没法按批次核算）。
func handleLeaseDelete(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		lease, ok := findDormLease(db, c)
		if !ok {
			return
		}
		if !requireLedgerWrite(db, c, lease.LedgerID, ModuleRooms, PermFull) {
			return
		}
		var bound int64
		db.Model(&Room{}).Where("lease_id = ?", lease.ID).Count(&bound)
		if bound > 0 {
			response.ErrorBadRequest(c, "该合同下还有房间，请先在房源管理里改绑或删除房间")
			return
		}
		if err := db.Where("org_id = ? AND lease_id = ?", lease.LedgerID, lease.ID).Delete(&CostItem{}).Error; err != nil {
			response.ErrorInternal(c, "删除合同失败")
			return
		}
		if err := db.Delete(lease).Error; err != nil {
			response.ErrorInternal(c, "删除合同失败")
			return
		}
		response.Success(c, gin.H{"deleted": true})
	}
}

func findDormLease(db *gorm.DB, c *gin.Context) (*Lease, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		response.ErrorBadRequest(c, "无效的合同 ID")
		return nil, false
	}
	var lease Lease
	if err := db.First(&lease, id).Error; err != nil {
		response.ErrorNotFound(c, "合同不存在")
		return nil, false
	}
	if !inLedgerScope(c, lease.LedgerID) {
		response.ErrorNotFound(c, "合同不存在")
		return nil, false
	}
	// 按项目行级权限：范围外的合同按「不存在」处理。
	if !projectAllowed(db, c, lease.LedgerID, lease.Project) {
		response.ErrorNotFound(c, "合同不存在")
		return nil, false
	}
	return &lease, true
}

// ---------------------------------------------------------------------------
// 床位
// ---------------------------------------------------------------------------

// bedView 床位出参：附当前占用者姓名（由 tenants.bed_id 反查）。
type bedView struct {
	Bed
	OccupantName string `json:"occupant_name"`
	Occupied     bool   `json:"occupied"`
}

type bedRequest struct {
	BedNo  string `json:"bed_no"`
	Bunk   string `json:"bunk"`
	Status string `json:"status"`
	Notes  string `json:"notes"`
}

func normalizeBedStatus(v string) string {
	switch strings.TrimSpace(v) {
	case bedStatusRepair:
		return bedStatusRepair
	case bedStatusDisabled:
		return bedStatusDisabled
	}
	return bedStatusAvailable
}

func handleBedList(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		query, empty := scopeLedger(db.Model(&Bed{}), c)
		if empty {
			response.Success(c, []bedView{})
			return
		}
		// 按项目行级权限：床位随所属房间的项目。
		query = applyRoomRefScope(query, c, db, "room_id")
		if roomID := utils.Atoi(c.Query("room_id"), 0); roomID > 0 {
			query = query.Where("room_id = ?", roomID)
		}
		beds := make([]Bed, 0)
		if err := query.Order("room_id ASC, id ASC").Find(&beds).Error; err != nil {
			response.ErrorInternal(c, "查询床位失败")
			return
		}
		response.Success(c, buildBedViews(db, beds))
	}
}

func buildBedViews(db *gorm.DB, beds []Bed) []bedView {
	views := make([]bedView, 0, len(beds))
	if len(beds) == 0 {
		return views
	}
	ids := make([]uint, 0, len(beds))
	for _, b := range beds {
		ids = append(ids, b.ID)
	}
	type occupant struct {
		BedID uint
		Name  string
	}
	rows := make([]occupant, 0)
	nameByBed := map[uint]string{}
	if err := db.Model(&Tenant{}).Select("bed_id, name").
		Where("bed_id IN ? AND active = ?", ids, true).
		Scan(&rows).Error; err == nil {
		for _, r := range rows {
			// 同床多人时取第一个名字（宿舍场景一般是一人一床）
			if _, ok := nameByBed[r.BedID]; !ok {
				nameByBed[r.BedID] = r.Name
			}
		}
	}
	for _, b := range beds {
		name, occupied := nameByBed[b.ID]
		views = append(views, bedView{Bed: b, OccupantName: name, Occupied: occupied})
	}
	return views
}

func handleBedCreate(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		roomID, err := strconv.Atoi(c.Param("id"))
		if err != nil || roomID <= 0 {
			response.ErrorBadRequest(c, "无效的房源 ID")
			return
		}
		var room Room
		if err := db.First(&room, roomID).Error; err != nil {
			response.ErrorNotFound(c, "房源不存在")
			return
		}
		if !inLedgerScope(c, room.LedgerID) {
			response.ErrorNotFound(c, "房源不存在")
			return
		}
		// 按项目行级权限：范围外的房间不能加床位。
		if !projectAllowed(db, c, room.LedgerID, room.Project) {
			response.ErrorNotFound(c, "房源不存在")
			return
		}
		if !requireLedgerWrite(db, c, room.LedgerID, ModuleRooms, PermEdit) {
			return
		}
		writeLedger, ok := writeLedgerID(c)
		if !ok {
			response.ErrorBadRequest(c, "请指定要操作的台账（ledger_id）")
			return
		}
		if room.LedgerID != writeLedger {
			response.ErrorNotFound(c, "房源不存在")
			return
		}
		var req bedRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.ErrorBadRequest(c, "床位信息不完整")
			return
		}
		req.BedNo = strings.TrimSpace(req.BedNo)
		if req.BedNo == "" {
			response.ErrorBadRequest(c, "床位号不能为空")
			return
		}
		var dup int64
		db.Model(&Bed{}).Where("room_id = ? AND bed_no = ?", room.ID, req.BedNo).Count(&dup)
		if dup > 0 {
			response.ErrorBadRequest(c, "该房间已有同号床位")
			return
		}
		bed := Bed{
			UserID: currentUserID(c), LedgerID: room.LedgerID, RoomID: room.ID,
			BedNo: req.BedNo, Bunk: strings.TrimSpace(req.Bunk),
			Status: normalizeBedStatus(req.Status), Notes: req.Notes,
		}
		if err := db.Create(&bed).Error; err != nil {
			response.ErrorInternal(c, "创建床位失败")
			return
		}
		// 床位容量与实际床位数对齐：新增床位后房间容量至少等于床位数。
		if room.BedCapacity < bedCount(db, room.ID) {
			db.Model(&Room{}).Where("id = ?", room.ID).Update("bed_capacity", bedCount(db, room.ID))
		}
		response.Success(c, bed)
	}
}

func bedCount(db *gorm.DB, roomID uint) int {
	var n int64
	db.Model(&Bed{}).Where("room_id = ?", roomID).Count(&n)
	return int(n)
}

func handleBedUpdate(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		bed, ok := findDormBed(db, c)
		if !ok {
			return
		}
		if !requireLedgerWrite(db, c, bed.LedgerID, ModuleRooms, PermEdit) {
			return
		}
		var req bedRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.ErrorBadRequest(c, "床位信息不完整")
			return
		}
		req.BedNo = strings.TrimSpace(req.BedNo)
		if req.BedNo == "" {
			response.ErrorBadRequest(c, "床位号不能为空")
			return
		}
		var dup int64
		db.Model(&Bed{}).Where("room_id = ? AND bed_no = ? AND id <> ?", bed.RoomID, req.BedNo, bed.ID).Count(&dup)
		if dup > 0 {
			response.ErrorBadRequest(c, "该房间已有同号床位")
			return
		}
		bed.BedNo = req.BedNo
		bed.Bunk = strings.TrimSpace(req.Bunk)
		bed.Status = normalizeBedStatus(req.Status)
		bed.Notes = req.Notes
		if err := db.Save(bed).Error; err != nil {
			response.ErrorInternal(c, "保存床位失败")
			return
		}
		response.Success(c, bed)
	}
}

func handleBedDelete(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		bed, ok := findDormBed(db, c)
		if !ok {
			return
		}
		if !requireLedgerWrite(db, c, bed.LedgerID, ModuleRooms, PermFull) {
			return
		}
		// 床位上还有人住时，把住户的床位关联清空（人还在、床位空出来），
		// 不删人——退宿与否是另一件事。
		if err := db.Model(&Tenant{}).Where("bed_id = ?", bed.ID).Update("bed_id", 0).Error; err != nil {
			response.ErrorInternal(c, "删除床位失败")
			return
		}
		if err := db.Delete(bed).Error; err != nil {
			response.ErrorInternal(c, "删除床位失败")
			return
		}
		response.Success(c, gin.H{"deleted": true})
	}
}

func findDormBed(db *gorm.DB, c *gin.Context) (*Bed, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		response.ErrorBadRequest(c, "无效的床位 ID")
		return nil, false
	}
	var bed Bed
	if err := db.First(&bed, id).Error; err != nil {
		response.ErrorNotFound(c, "床位不存在")
		return nil, false
	}
	if !inLedgerScope(c, bed.LedgerID) {
		response.ErrorNotFound(c, "床位不存在")
		return nil, false
	}
	// 按项目行级权限：床位随所属房间的项目。
	if !projectAllowed(db, c, bed.LedgerID, bedProject(db, &bed)) {
		response.ErrorNotFound(c, "床位不存在")
		return nil, false
	}
	return &bed, true
}

// ---------------------------------------------------------------------------
// 费用项
// ---------------------------------------------------------------------------

type costItemRequest struct {
	RoomID             uint    `json:"room_id"`
	LeaseID            uint    `json:"lease_id"`
	CostType           string  `json:"cost_type"`
	Amount             float64 `json:"amount"`
	Cycle              string  `json:"cycle"`
	Bearer             string  `json:"bearer"`
	IncludeInPerCapita bool    `json:"include_in_per_capita"`
	Unit               string  `json:"unit"`
	Notes              string  `json:"notes"`
}

func validateCostItemRequest(req *costItemRequest) string {
	req.CostType = normalizeDormCostType(req.CostType)
	req.Cycle = normalizeDormCycle(req.Cycle)
	req.Bearer = normalizeDormBearer(req.Bearer)
	req.Unit = strings.TrimSpace(req.Unit)
	if req.Amount < 0 {
		return "金额不能为负数"
	}
	if len([]rune(req.Unit)) > 32 {
		return "单价说明不能超过 32 个字"
	}
	return ""
}

func handleCostItemList(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		query, empty := scopeLedger(db.Model(&CostItem{}), c)
		if empty {
			response.Success(c, []CostItem{})
			return
		}
		// 按项目行级权限：费用项随所属房间（只挂合同的随合同）的项目。
		query = applyCostItemScope(query, c, db)
		if roomID := utils.Atoi(c.Query("room_id"), 0); roomID > 0 {
			query = query.Where("room_id = ?", roomID)
		}
		if leaseID := utils.Atoi(c.Query("lease_id"), 0); leaseID > 0 {
			query = query.Where("lease_id = ?", leaseID)
		}
		if costType := strings.TrimSpace(c.Query("cost_type")); costType != "" {
			query = query.Where("cost_type = ?", costType)
		}
		if bearer := strings.TrimSpace(c.Query("bearer")); bearer != "" {
			query = query.Where("bearer = ?", bearer)
		}
		items := make([]CostItem, 0)
		if err := query.Order("room_id ASC, id ASC").Find(&items).Error; err != nil {
			response.ErrorInternal(c, "查询费用项失败")
			return
		}
		response.Success(c, items)
	}
}

func handleCostItemCreate(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req costItemRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.ErrorBadRequest(c, "费用项信息不完整")
			return
		}
		if msg := validateCostItemRequest(&req); msg != "" {
			response.ErrorBadRequest(c, msg)
			return
		}
		writeLedger, ok := writeLedgerID(c)
		if !ok {
			response.ErrorBadRequest(c, "请指定要操作的台账（ledger_id）")
			return
		}
		// 按项目行级权限：费用项挂靠的房间 / 合同必须在被授权项目内。
		if !checkCostItemScope(db, c, writeLedger, &req) {
			return
		}
		item := CostItem{
			UserID: currentUserID(c), LedgerID: writeLedger,
			RoomID: req.RoomID, LeaseID: req.LeaseID,
			CostType: req.CostType, Amount: req.Amount, Cycle: req.Cycle,
			Bearer: req.Bearer, IncludeInPerCapita: req.IncludeInPerCapita,
			Unit: req.Unit, Notes: req.Notes,
		}
		if err := db.Create(&item).Error; err != nil {
			response.ErrorInternal(c, "创建费用项失败")
			return
		}
		response.Success(c, item)
	}
}

func handleCostItemUpdate(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		item, ok := findDormCostItem(db, c)
		if !ok {
			return
		}
		if !requireLedgerWrite(db, c, item.LedgerID, ModuleRooms, PermEdit) {
			return
		}
		var req costItemRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.ErrorBadRequest(c, "费用项信息不完整")
			return
		}
		if msg := validateCostItemRequest(&req); msg != "" {
			response.ErrorBadRequest(c, msg)
			return
		}
		// 按项目行级权限：改挂到别的项目（换房间/换合同）同样要拦。
		if !checkCostItemScope(db, c, item.LedgerID, &req) {
			return
		}
		item.RoomID = req.RoomID
		item.LeaseID = req.LeaseID
		item.CostType = req.CostType
		item.Amount = req.Amount
		item.Cycle = req.Cycle
		item.Bearer = req.Bearer
		item.IncludeInPerCapita = req.IncludeInPerCapita
		item.Unit = req.Unit
		item.Notes = req.Notes
		if err := db.Save(item).Error; err != nil {
			response.ErrorInternal(c, "保存费用项失败")
			return
		}
		response.Success(c, item)
	}
}

func handleCostItemDelete(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		item, ok := findDormCostItem(db, c)
		if !ok {
			return
		}
		if !requireLedgerWrite(db, c, item.LedgerID, ModuleRooms, PermFull) {
			return
		}
		if err := db.Delete(item).Error; err != nil {
			response.ErrorInternal(c, "删除费用项失败")
			return
		}
		response.Success(c, gin.H{"deleted": true})
	}
}

func findDormCostItem(db *gorm.DB, c *gin.Context) (*CostItem, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		response.ErrorBadRequest(c, "无效的费用项 ID")
		return nil, false
	}
	var item CostItem
	if err := db.First(&item, id).Error; err != nil {
		response.ErrorNotFound(c, "费用项不存在")
		return nil, false
	}
	if !inLedgerScope(c, item.LedgerID) {
		response.ErrorNotFound(c, "费用项不存在")
		return nil, false
	}
	// 按项目行级权限：费用项随所属房间 / 合同的项目，范围外按「不存在」处理。
	if !projectAllowed(db, c, item.LedgerID, costItemProject(db, &item)) {
		response.ErrorNotFound(c, "费用项不存在")
		return nil, false
	}
	return &item, true
}

// checkCostItemScope 按项目行级权限校验费用项挂靠的房间 / 合同（创建与改挂共用）。
// 受限成员不能创建两边都不挂（未归属项目）的费用项。
func checkCostItemScope(db *gorm.DB, c *gin.Context, ledgerID uint, req *costItemRequest) bool {
	if req.RoomID > 0 {
		var room Room
		if err := db.First(&room, req.RoomID).Error; err != nil || room.LedgerID != ledgerID {
			response.ErrorNotFound(c, "房源不存在")
			return false
		}
		if !projectAllowed(db, c, room.LedgerID, room.Project) {
			response.ErrorNotFound(c, "房源不存在")
			return false
		}
	}
	if req.LeaseID > 0 {
		var lease Lease
		if err := db.First(&lease, req.LeaseID).Error; err != nil || lease.LedgerID != ledgerID {
			response.ErrorNotFound(c, "合同不存在")
			return false
		}
		if !projectAllowed(db, c, lease.LedgerID, lease.Project) {
			response.ErrorNotFound(c, "合同不存在")
			return false
		}
	}
	if req.RoomID == 0 && req.LeaseID == 0 {
		if _, restricted := requestProjectScopes(db, c)[ledgerID]; restricted {
			response.ErrorBadRequest(c, "请选择费用项归属的房间或合同")
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// 房间列表的宿舍指标（批量填充，不逐房查库）
// ---------------------------------------------------------------------------

// fillDormRoomMetrics 给房源列表补上宿舍管理需要的派生字段：
// 在住人数、已占用/空置床位、月租金、人均成本、绑定的合同与到期天数。
//
// 口径（与公司 Excel 台账一致）：
//
//	在住人数 = 在租租户 + 在住住户成员
//	月租金   = 合同月租金（房间绑了合同）否则房间默认租金
//	人均成本 = (月租金 + 公司承担且计入人均成本的按月费用项) ÷ 在住人数
func fillDormRoomMetrics(db *gorm.DB, c *gin.Context, items []roomView) {
	if len(items) == 0 {
		return
	}
	roomIDs := make([]uint, 0, len(items))
	leaseIDs := make([]uint, 0, len(items))
	for i := range items {
		roomIDs = append(roomIDs, items[i].ID)
		if items[i].LeaseID > 0 {
			leaseIDs = append(leaseIDs, items[i].LeaseID)
		}
	}

	// 在住租户数 / 在住成员数 / 已占用床位数：三个聚合一次取回。
	type roomCount struct {
		RoomID uint
		N      int64
	}
	tenantCounts := map[uint]int64{}
	memberCounts := map[uint]int64{}
	occupiedBeds := map[uint]int64{}
	rows := make([]roomCount, 0)
	db.Model(&Tenant{}).Select("room_id, count(*) AS n").
		Where("room_id IN ? AND active = ?", roomIDs, true).Group("room_id").Scan(&rows)
	for _, r := range rows {
		tenantCounts[r.RoomID] = r.N
	}
	rows = rows[:0]
	db.Model(&TenantMember{}).Select("room_id, count(*) AS n").
		Where("room_id IN ? AND active = ?", roomIDs, true).Group("room_id").Scan(&rows)
	for _, r := range rows {
		memberCounts[r.RoomID] = r.N
	}
	type bedCount struct {
		RoomID uint
		N      int64
	}
	bedRows := make([]bedCount, 0)
	db.Model(&Tenant{}).Select("room_id, count(DISTINCT bed_id) AS n").
		Where("room_id IN ? AND active = ? AND bed_id > 0", roomIDs, true).
		Group("room_id").Scan(&bedRows)
	for _, r := range bedRows {
		occupiedBeds[r.RoomID] = r.N
	}

	// 合同：按 id 取月租金与到期日。
	leaseByID := map[uint]Lease{}
	if len(leaseIDs) > 0 {
		leases := make([]Lease, 0)
		db.Where("id IN ?", leaseIDs).Find(&leases)
		for _, l := range leases {
			leaseByID[l.ID] = l
		}
	}

	// 计入人均成本的公司承担费用项（按月折算后汇总到房间）。
	type costAgg struct {
		RoomID uint
		Amount float64
	}
	costRows := make([]costAgg, 0)
	db.Model(&CostItem{}).Select("room_id, amount").
		Where("room_id IN ? AND include_in_per_capita = ? AND bearer = ?", roomIDs, true, dormBearerCompany).
		Find(&costRows)
	monthlyExtra := map[uint]float64{}
	for _, r := range costRows {
		monthlyExtra[r.RoomID] += r.Amount
	}

	for i := range items {
		item := &items[i]
		residents := int(tenantCounts[item.ID] + memberCounts[item.ID])
		item.ResidentCount = residents
		item.OccupiedBeds = int(occupiedBeds[item.ID])
		capacity := item.BedCapacity
		if capacity < item.OccupiedBeds {
			capacity = item.OccupiedBeds
		}
		item.VacantBeds = capacity - item.OccupiedBeds
		rent := item.DefaultRent
		if lease, ok := leaseByID[item.LeaseID]; ok {
			rent = lease.MonthlyRent
			item.LeaseNo = lease.LeaseNo
			item.LeaseEndDate = lease.EndDate
			item.DaysToLeaseEnd = dormDaysUntil(lease.EndDate)
		}
		item.MonthlyRent = rent
		if residents > 0 {
			item.PerCapitaCost = round2((rent + monthlyExtra[item.ID]) / float64(residents))
		}
	}
}

// ---------------------------------------------------------------------------
// 台账级宿舍汇总
// ---------------------------------------------------------------------------

// dormSummary 宿舍台账汇总（总览页用）。字段口径与公司 Excel 一致：
// 在住人数 = 在租租户 + 在住住户成员；人均成本 = 月成本 ÷ 在住人数。
type dormSummary struct {
	Rooms        int64   `json:"rooms"`
	Beds         int64   `json:"beds"`
	OccupiedBeds int64   `json:"occupied_beds"`
	VacantBeds   int64   `json:"vacant_beds"`
	Residents    int64   `json:"residents"`
	TenantsActive int64  `json:"tenants_active"`
	MembersActive int64  `json:"members_active"`
	Leases       int64   `json:"leases"`
	LeaseOverdue int64   `json:"lease_overdue"`
	LeaseExpiring int64  `json:"lease_expiring"`
	MonthlyRent  float64 `json:"monthly_rent"`
	CompanyCost  float64 `json:"company_cost_monthly"`
	PerCapita    float64 `json:"per_capita"`
	OccupancyRate float64 `json:"occupancy_rate"`
	// Groups 按维度（分公司/区域/项目）拆分的明细；仅当带 ?group_by= 时返回。
	Groups []dormGroupSummary `json:"groups,omitempty"`
}

// dormGroupSummary 按维度拆分的宿舍汇总（口径与 dormSummary 一致）。
type dormGroupSummary struct {
	Key           string  `json:"key"`
	Rooms         int64   `json:"rooms"`
	Beds          int64   `json:"beds"`
	OccupiedBeds  int64   `json:"occupied_beds"`
	VacantBeds    int64   `json:"vacant_beds"`
	Residents     int64   `json:"residents"`
	MonthlyRent   float64 `json:"monthly_rent"`
	CompanyCost   float64 `json:"company_cost_monthly"`
	PerCapita     float64 `json:"per_capita"`
	OccupancyRate float64 `json:"occupancy_rate"`
}

// dormGroupKey 取某一行（房间或合同）在指定维度上的分组名；空值归「未填写」。
func dormGroupKey(dim, branch, region, project string) string {
	var v string
	switch dim {
	case "branch":
		v = strings.TrimSpace(branch)
	case "project":
		v = strings.TrimSpace(project)
	default:
		v = strings.TrimSpace(region)
	}
	if v == "" {
		return "未填写"
	}
	return v
}

// buildDormGroups 按维度把台账里的宿舍数据拆成若干组。
//
// 口径：
//   - 房间/床位/在住人数按**房间**的 branch/region/project 归组；
//   - 合同月租金按**合同**的 branch/region/project 归组（合同没填时退到它名下房间的分组）；
//   - 费用项按所属房间归组（只挂合同的按合同分组）；
//   - 人均成本 = 组内（月租金 + 公司承担且计入人均成本的按月费用项）÷ 组内在住人数。
func buildDormGroups(db *gorm.DB, c *gin.Context, ledgerIDs []uint, dim string) []dormGroupSummary {
	if len(ledgerIDs) == 0 {
		return nil
	}
	groups := map[string]*dormGroupSummary{}
	ensure := func(key string) *dormGroupSummary {
		g, ok := groups[key]
		if !ok {
			g = &dormGroupSummary{Key: key}
			groups[key] = g
		}
		return g
	}

	// 房间（未归档）
	// 按项目行级权限（2026-12-30）：受限成员的分组只统计被授权项目的数据。
	var rooms []Room
	rq := db.Model(&Room{}).Select("id, branch, region, project, bed_capacity, lease_id").
		Where("org_id IN ? AND COALESCE(archived, 0) = ?", ledgerIDs, false)
	applyProjectColumnScope(rq, c, db).Find(&rooms)
	roomKey := make(map[uint]string, len(rooms))
	roomCapacity := make(map[uint]int64, len(rooms))
	leaseKeyFromRoom := map[uint]string{}
	for _, r := range rooms {
		key := dormGroupKey(dim, r.Branch, r.Region, r.Project)
		roomKey[r.ID] = key
		roomCapacity[r.ID] = int64(r.BedCapacity)
		if r.LeaseID > 0 {
			if _, ok := leaseKeyFromRoom[r.LeaseID]; !ok {
				leaseKeyFromRoom[r.LeaseID] = key
			}
		}
		ensure(key).Rooms++
	}

	// 床位：实际建了几个床位，与容量取大
	type cntRow struct {
		RoomID uint
		N      int64
	}
	var bedRows []cntRow
	applyRoomRefScope(db.Model(&Bed{}).Select("room_id, count(*) AS n").
		Where("org_id IN ?", ledgerIDs), c, db, "room_id").Group("room_id").Scan(&bedRows)
	bedCount := make(map[uint]int64, len(bedRows))
	for _, r := range bedRows {
		bedCount[r.RoomID] = r.N
	}
	for _, r := range rooms {
		cap := roomCapacity[r.ID]
		if bedCount[r.ID] > cap {
			cap = bedCount[r.ID]
		}
		ensure(roomKey[r.ID]).Beds += cap
	}

	// 在租租户：按房间归组；已占床位去重
	var tenants []Tenant
	applyRoomRefScope(db.Model(&Tenant{}).Select("id, room_id, bed_id").
		Where("org_id IN ? AND active = ?", ledgerIDs, true), c, db, "room_id").Find(&tenants)
	tenantRoom := make(map[uint]uint, len(tenants))
	occupied := map[string]map[uint]bool{}
	for _, t := range tenants {
		key := roomKey[t.RoomID]
		if key == "" {
			key = "未填写"
		}
		g := ensure(key)
		g.Residents++
		tenantRoom[t.ID] = t.RoomID
		if t.BedID > 0 {
			if occupied[key] == nil {
				occupied[key] = map[uint]bool{}
			}
			if !occupied[key][t.BedID] {
				occupied[key][t.BedID] = true
				g.OccupiedBeds++
			}
		}
	}
	// 在住住户成员：按所属租户的房间归组
	var members []TenantMember
	applyTenantRefScope(db.Model(&TenantMember{}).Select("tenant_id").
		Where("org_id IN ? AND active = ?", ledgerIDs, true), c, db, "tenant_id").Find(&members)
	for _, m := range members {
		roomID := tenantRoom[m.TenantID]
		key := roomKey[roomID]
		if key == "" {
			key = "未填写"
		}
		ensure(key).Residents++
	}

	// 合同：月租金（未过期）与费用项
	var leases []Lease
	applyProjectColumnScope(db.Model(&Lease{}).Where("org_id IN ?", ledgerIDs), c, db).Find(&leases)
	today := time.Now().Format("2006-01-02")
	for _, l := range leases {
		key := dormGroupKey(dim, l.Branch, l.Region, l.Project)
		if key == "未填写" {
			if k, ok := leaseKeyFromRoom[l.ID]; ok {
				key = k
			}
		}
		g := ensure(key)
		if l.EndDate != "" && l.EndDate < today {
			continue
		}
		g.MonthlyRent += l.MonthlyRent
	}
	type costRow struct {
		RoomID  uint
		LeaseID uint
		Amount  float64
		Cycle   string
		Bearer  string
	}
	var costs []costRow
	applyCostItemScope(db.Model(&CostItem{}).Select("room_id, lease_id, amount, cycle, bearer").
		Where("org_id IN ? AND include_in_per_capita = ?", ledgerIDs, true), c, db).Scan(&costs)
	for _, c := range costs {
		if c.Bearer != dormBearerCompany {
			continue
		}
		var key string
		if c.RoomID > 0 {
			key = roomKey[c.RoomID]
		}
		if key == "" && c.LeaseID > 0 {
			key = leaseKeyFromRoom[c.LeaseID]
		}
		if key == "" {
			key = "未填写"
		}
		ensure(key).CompanyCost += c.Amount * dormCycleMonthlyFactor(c.Cycle)
	}

	out := make([]dormGroupSummary, 0, len(groups))
	for _, g := range groups {
		g.CompanyCost += g.MonthlyRent
		if g.Residents > 0 {
			g.PerCapita = round2(g.CompanyCost / float64(g.Residents))
		}
		if g.Beds > 0 {
			g.OccupancyRate = float64(g.OccupiedBeds) * 100 / float64(g.Beds)
		}
		g.VacantBeds = g.Beds - g.OccupiedBeds
		if g.VacantBeds < 0 {
			g.VacantBeds = 0
		}
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func handleDormSummary(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		summary := dormSummary{}
		ledgerIDs := visibleLedgerIDs(c)
		if len(ledgerIDs) == 0 {
			response.Success(c, summary)
			return
		}
		// 按项目行级权限（2026-12-30）：受限成员的汇总口径与列表一致，只统计授权项目。
		applyProjectColumnScope(db.Model(&Room{}).Where("org_id IN ? AND COALESCE(archived, 0) = ?", ledgerIDs, false), c, db).Count(&summary.Rooms)
		applyRoomRefScope(db.Model(&Tenant{}).Where("org_id IN ? AND active = ?", ledgerIDs, true), c, db, "room_id").Count(&summary.TenantsActive)
		applyTenantRefScope(db.Model(&TenantMember{}).Where("org_id IN ? AND active = ?", ledgerIDs, true), c, db, "tenant_id").Count(&summary.MembersActive)
		summary.Residents = summary.TenantsActive + summary.MembersActive

		// 床位：已占用 = 有在租租户绑定的床位（去重到床位）。
		// 总床位按房间取「床位容量」与「实际建了几个床位」的较大值——老数据
		// 只填了容量没建床位，或建了床位没填容量，两种都不至于算错。
		var bedRows []struct {
			RoomID uint
			Beds   int64
		}
		applyRoomRefScope(db.Model(&Bed{}).Select("room_id, count(*) AS beds").
			Where("org_id IN ?", ledgerIDs), c, db, "room_id").Group("room_id").Scan(&bedRows)
		bedsByRoom := map[uint]int64{}
		for _, r := range bedRows {
			bedsByRoom[r.RoomID] = r.Beds
		}
		type capRow struct {
			RoomID   uint
			Capacity int64
		}
		capRows := make([]capRow, 0)
		applyProjectColumnScope(db.Model(&Room{}).Select("id AS room_id, COALESCE(bed_capacity, 0) AS capacity").
			Where("org_id IN ? AND COALESCE(archived, 0) = ?", ledgerIDs, false), c, db).Scan(&capRows)
		capacityByRoom := map[uint]int64{}
		for _, r := range capRows {
			capacityByRoom[r.RoomID] = r.Capacity
		}
		roomIDs := map[uint]bool{}
		for id := range capacityByRoom {
			roomIDs[id] = true
		}
		for id := range bedsByRoom {
			roomIDs[id] = true
		}
		for id := range roomIDs {
			capacity := capacityByRoom[id]
			beds := bedsByRoom[id]
			if beds > capacity {
				capacity = beds
			}
			summary.Beds += capacity
		}
		var occupiedBeds int64
		applyRoomRefScope(db.Model(&Tenant{}).Select("COALESCE(count(DISTINCT bed_id), 0)").
			Where("org_id IN ? AND active = ? AND bed_id > 0", ledgerIDs, true), c, db, "room_id").Scan(&occupiedBeds)
		summary.OccupiedBeds = occupiedBeds
		if summary.Beds > summary.OccupiedBeds {
			summary.VacantBeds = summary.Beds - summary.OccupiedBeds
		}
		if summary.Beds > 0 {
			summary.OccupancyRate = float64(summary.OccupiedBeds) * 100 / float64(summary.Beds)
		}

		// 合同：总数、已过期、60 天内到期。
		var leases []Lease
		applyProjectColumnScope(db.Model(&Lease{}).Where("org_id IN ?", ledgerIDs), c, db).Find(&leases)
		summary.Leases = int64(len(leases))
		today := time.Now().Format("2006-01-02")
		for _, l := range leases {
			days := dormDaysUntil(l.EndDate)
			if l.EndDate != "" && l.EndDate < today {
				summary.LeaseOverdue++
				continue
			}
			if days >= 0 && days <= 60 {
				summary.LeaseExpiring++
			}
		}

		// 月租金总额：在租合同的月租金合计（到期日为空或未过期）。
		for _, l := range leases {
			if l.EndDate != "" && l.EndDate < today {
				continue
			}
			summary.MonthlyRent += l.MonthlyRent
		}

		// 公司承担月成本：在租合同月租金 + 公司承担且计入人均成本的按月费用项。
		type costRow struct {
			Amount float64
			Cycle  string
			Bearer string
		}
		costRows := make([]costRow, 0)
		applyCostItemScope(db.Model(&CostItem{}).Select("amount, cycle, bearer").
			Where("org_id IN ? AND include_in_per_capita = ?", ledgerIDs, true), c, db).Scan(&costRows)
		for _, r := range costRows {
			if r.Bearer != dormBearerCompany {
				continue
			}
			summary.CompanyCost += r.Amount * dormCycleMonthlyFactor(r.Cycle)
		}
		summary.CompanyCost += summary.MonthlyRent
		if summary.Residents > 0 {
			summary.PerCapita = summary.CompanyCost / float64(summary.Residents)
		}
		// 2026-12-30：按分公司/区域/项目拆分（?group_by=branch|region|project）
		if dim := strings.TrimSpace(c.Query("group_by")); dim == "branch" || dim == "region" || dim == "project" {
			summary.Groups = buildDormGroups(db, c, ledgerIDs, dim)
		}
		response.Success(c, summary)
	}
}
