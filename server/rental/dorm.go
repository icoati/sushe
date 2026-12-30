// dorm.go — 宿舍管理域：床位（Bed）、费用项（CostItem）与台账级宿舍汇总。
//
// 背景（2026-12-29，公司宿舍台账改造；2026-12-30 调整）：
// 公司原来的宿舍台账是 Excel 清单（一行一人 + 房间字段纵向合并），它管的不是
// 「向租户收租」，而是这条链路：
//
//	公司签整租房源合同 → 安排员工入住床位 → 每月核算住宿成本（人均成本）
//
// 2026-12-30 起：**员工宿舍以房源为合同单位**，不再单独维护「租赁合同」实体
// ——起租期 / 到期日 / 月租金 / 押金 / 中介费 / 是否签合同 / 出租方都记在房源
// （rooms，见 rental.go 的房源级租赁信息）上。原 Lease 表的数据由 0.18.2.0
// 升级回填到 rooms，不再读写。
//
// 本文件保留两块宿舍主数据与汇总：
//  1. Bed      床位：房间下的床位实体，支撑「床位数 / 空置床位 / 入住率」，
//     取代原表里靠备注手写的「空置N个床位」。
//  2. CostItem 费用项：把「水电费 / 采暖 / 其他费用 / 中介费」四个自由文本列
//     升级成「类型 + 金额 + 周期 + 承担方 + 是否计入人均成本」的结构化记录，
//     让「谁承担、摊不摊进入住成本」可统计、可筛选。
//
// 核算口径（与公司现行 Excel 一致）：
//
//	人均成本 = 房间月租金 ÷ 实际居住人数（在住租户 + 在住住户成员）
//
// 分子可选择把「计入人均成本」的按月费用项一并摊入（物业费、网费这类）。
// 月租金取房源级「月租金」，没填时回落到旧的默认租金。
//
// 权限口径：床位与费用项归「房源」模块（ModuleRooms），台账隔离沿用既有机制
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

	RoomID uint `gorm:"index" json:"room_id"` // 归属房间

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
		// 按项目行级权限：费用项随所属房间的项目。
		query = applyCostItemScope(query, c, db)
		if roomID := utils.Atoi(c.Query("room_id"), 0); roomID > 0 {
			query = query.Where("room_id = ?", roomID)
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
		// 按项目行级权限：费用项挂靠的房间必须在被授权项目内。
		if !checkCostItemScope(db, c, writeLedger, &req) {
			return
		}
		item := CostItem{
			UserID: currentUserID(c), LedgerID: writeLedger,
			RoomID: req.RoomID,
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
		// 按项目行级权限：改挂到别的项目的房间同样要拦。
		if !checkCostItemScope(db, c, item.LedgerID, &req) {
			return
		}
		item.RoomID = req.RoomID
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
	// 按项目行级权限：费用项随所属房间的项目，范围外按「不存在」处理。
	if !projectAllowed(db, c, item.LedgerID, costItemProject(db, &item)) {
		response.ErrorNotFound(c, "费用项不存在")
		return nil, false
	}
	return &item, true
}

// checkCostItemScope 校验费用项挂靠的房间：必须存在、同台账、且在项目权限范围内。
// 费用项一律挂在房源上（2026-12-30 起不再挂合同）。
func checkCostItemScope(db *gorm.DB, c *gin.Context, ledgerID uint, req *costItemRequest) bool {
	if req.RoomID == 0 {
		response.ErrorBadRequest(c, "请选择费用项归属的房源")
		return false
	}
	var room Room
	if err := db.First(&room, req.RoomID).Error; err != nil || room.LedgerID != ledgerID {
		response.ErrorNotFound(c, "房源不存在")
		return false
	}
	if !projectAllowed(db, c, room.LedgerID, room.Project) {
		response.ErrorNotFound(c, "房源不存在")
		return false
	}
	return true
}

// ---------------------------------------------------------------------------
// 房间列表的宿舍指标（批量填充，不逐房查库）
// ---------------------------------------------------------------------------

// roomEffectiveRent 房间的月租金口径：房源级「月租金」优先，没填时回落到旧的默认租金。
func roomEffectiveRent(r *Room) float64 {
	if r.MonthlyRent > 0 {
		return r.MonthlyRent
	}
	return r.DefaultRent
}

// fillDormRoomMetrics 给房源列表补上宿舍管理需要的派生字段：
// 在住人数、已占用/空置床位、月租金、人均成本与到期天数。
//
// 口径（与公司 Excel 台账一致）：
//
//	在住人数 = 在租租户 + 在住住户成员
//	月租金   = 房源级「月租金」（没填时回落默认租金）
//	人均成本 = (月租金 + 公司承担且计入人均成本的按月费用项) ÷ 在住人数
func fillDormRoomMetrics(db *gorm.DB, c *gin.Context, items []roomView) {
	if len(items) == 0 {
		return
	}
	roomIDs := make([]uint, 0, len(items))
	for i := range items {
		roomIDs = append(roomIDs, items[i].ID)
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
		rent := roomEffectiveRent(&item.Room)
		item.MonthlyRent = rent
		item.DaysToEnd = dormDaysUntil(item.EndDate)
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
	// Contracts 有租赁信息（起租期/到期日/月租金任一非空）的房源数：
	// 2026-12-30 起一间房 = 一份合同，不再单独维护合同实体。
	Contracts        int64   `json:"contracts"`
	ContractOverdue  int64   `json:"contract_overdue"`
	ContractExpiring int64   `json:"contract_expiring"`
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
// 口径（2026-12-30 起合同以房源为单位，全部按**房间**归组）：
//   - 房间/床位/在住人数按房间的 branch/region/project 归组；
//   - 月租金按房间自身的租赁信息归组（到期日已过的不计入当月）；
//   - 费用项按所属房间归组；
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
	rq := db.Model(&Room{}).Select("id, branch, region, project, bed_capacity, monthly_rent, default_rent, end_date").
		Where("org_id IN ? AND COALESCE(archived, 0) = ?", ledgerIDs, false)
	applyProjectColumnScope(rq, c, db).Find(&rooms)
	roomKey := make(map[uint]string, len(rooms))
	roomCapacity := make(map[uint]int64, len(rooms))
	today := time.Now().Format("2006-01-02")
	for i := range rooms {
		r := &rooms[i]
		key := dormGroupKey(dim, r.Branch, r.Region, r.Project)
		roomKey[r.ID] = key
		roomCapacity[r.ID] = int64(r.BedCapacity)
		ensure(key).Rooms++
		// 月租金按房间自身的租赁信息归组（到期日已过的不计入当月）
		if r.EndDate == "" || r.EndDate >= today {
			ensure(key).MonthlyRent += roomEffectiveRent(r)
		}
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

	// 费用项：按所属房间归组
	type costRow struct {
		RoomID uint
		Amount float64
		Cycle  string
		Bearer string
	}
	var costs []costRow
	applyCostItemScope(db.Model(&CostItem{}).Select("room_id, amount, cycle, bearer").
		Where("org_id IN ? AND include_in_per_capita = ?", ledgerIDs, true), c, db).Scan(&costs)
	for _, ci := range costs {
		if ci.Bearer != dormBearerCompany {
			continue
		}
		key := roomKey[ci.RoomID]
		if key == "" {
			key = "未填写"
		}
		ensure(key).CompanyCost += ci.Amount * dormCycleMonthlyFactor(ci.Cycle)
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
		// 2026-12-30 起合同以房源为单位：合同数/到期/月租金全部按房间自身的租赁信息统计。
		rooms := make([]Room, 0)
		applyProjectColumnScope(db.Model(&Room{}).
			Select("id, bed_capacity, start_date, end_date, monthly_rent, default_rent").
			Where("org_id IN ? AND COALESCE(archived, 0) = ?", ledgerIDs, false), c, db).Find(&rooms)
		summary.Rooms = int64(len(rooms))
		capacityByRoom := make(map[uint]int64, len(rooms))
		today := time.Now().Format("2006-01-02")
		for i := range rooms {
			r := &rooms[i]
			capacityByRoom[r.ID] = int64(r.BedCapacity)
			// 合同口径：填了起租期 / 到期日 / 月租金任一，即视为该房源有租赁信息
			if strings.TrimSpace(r.StartDate) == "" && strings.TrimSpace(r.EndDate) == "" && r.MonthlyRent <= 0 {
				continue
			}
			summary.Contracts++
			days := dormDaysUntil(r.EndDate)
			if r.EndDate != "" && r.EndDate < today {
				summary.ContractOverdue++
				continue
			}
			if days >= 0 && days <= 60 {
				summary.ContractExpiring++
			}
			summary.MonthlyRent += roomEffectiveRent(r)
		}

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

		// 公司承担月成本：未过期房源月租金 + 公司承担且计入人均成本的按月费用项。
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
