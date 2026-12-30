// dorm_test.go — 宿舍管理域（Lease / Bed / CostItem）的单元与集成测试。
//
// 覆盖三件事：
//  1. 核算口径：人均成本 = (月租金 + 公司承担且计入人均成本的按月费用项) ÷ 在住人数；
//     月租金优先取绑定合同的租金，否则回落房间默认租金。
//  2. 校验与绑定：合同编号唯一、床位归属同房间同台账、日期格式与先后顺序。
//  3. 台账隔离：合同/床位/费用项不可跨台账读写。
package rental

import (
	"net/http"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// 测试夹具
// ---------------------------------------------------------------------------

// seedDormRoom 建一间带宿舍字段的房源，返回房间 ID。
func seedDormRoom(t *testing.T, env *testEnv, roomNo string, bedCapacity int, rent float64) uint {
	t.Helper()
	room := Room{
		UserID: env.adminID, LedgerID: env.personalLedger,
		Community: "测试小区", RoomNo: roomNo,
		DefaultRent: rent, BedCapacity: bedCapacity,
		Region: "华北一区", Project: "测试项目",
	}
	if err := env.db.Create(&room).Error; err != nil {
		t.Fatalf("seed room: %v", err)
	}
	return room.ID
}

// seedDormLease 建一份合同，返回合同 ID。
func seedDormLease(t *testing.T, env *testEnv, leaseNo string, monthlyRent float64, endDate string) uint {
	t.Helper()
	lease := Lease{
		UserID: env.adminID, LedgerID: env.personalLedger,
		LeaseNo: leaseNo, MonthlyRent: monthlyRent, EndDate: endDate,
	}
	if err := env.db.Create(&lease).Error; err != nil {
		t.Fatalf("seed lease: %v", err)
	}
	return lease.ID
}

// seedDormBed 建一个床位，返回床位 ID。
func seedDormBed(t *testing.T, env *testEnv, roomID uint, bedNo string) uint {
	t.Helper()
	bed := Bed{
		UserID: env.adminID, LedgerID: env.personalLedger,
		RoomID: roomID, BedNo: bedNo, Status: bedStatusAvailable,
	}
	if err := env.db.Create(&bed).Error; err != nil {
		t.Fatalf("seed bed: %v", err)
	}
	return bed.ID
}

// dormRoomMetrics 取房源列表里某间房的派生字段。
func dormRoomMetrics(t *testing.T, env *testEnv, roomID uint) map[string]interface{} {
	t.Helper()
	w := env.do(http.MethodGet, "/api/rental/rooms?page=1&pageSize=50", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("查询房源失败: %d %s", w.Code, w.Body.String())
	}
	for _, it := range env.items(decodeBody(t, w)) {
		m := it.(map[string]interface{})
		if uint(num(m["id"])) == roomID {
			return m
		}
	}
	t.Fatalf("房源列表里找不到房间 %d", roomID)
	return nil
}

// ---------------------------------------------------------------------------
// 纯函数：核算口径
// ---------------------------------------------------------------------------

// TestDormCycleMonthlyFactor：周期折算系数。一次性不进月度成本，季 1/3，年 1/12。
func TestDormCycleMonthlyFactor(t *testing.T) {
	cases := []struct {
		cycle string
		want  float64
	}{
		{dormCycleOnce, 0},
		{dormCycleMonth, 1},
		{dormCycleQuarter, 1.0 / 3.0},
		{dormCycleYear, 1.0 / 12.0},
		{"", 1}, // 空视为月
		{"未知", 1},
	}
	for _, c := range cases {
		if got := dormCycleMonthlyFactor(c.cycle); got != c.want {
			t.Errorf("dormCycleMonthlyFactor(%q) = %v，期望 %v", c.cycle, got, c.want)
		}
	}
}

// TestDormDaysUntilSign：距到期天数——未来为正、已过期为负。
//
// 这条口径必须与 ExpiringSoon 的判断（0 <= days <= 60）一致：早期实现返回
// 「今天 − 到期日」，未来日期得负数，导致「N 天内到期」的合同永远不被标记。
func TestDormDaysUntilSign(t *testing.T) {
	today := time.Now().Format("2006-01-02")
	future, _ := time.Parse("2006-01-02", today)
	future = future.AddDate(0, 0, 10)
	past, _ := time.Parse("2006-01-02", today)
	past = past.AddDate(0, 0, -5)

	if got := dormDaysUntil(future.Format("2006-01-02")); got != 10 {
		t.Errorf("未来 10 天到期，dormDaysUntil = %d，期望 10", got)
	}
	if got := dormDaysUntil(past.Format("2006-01-02")); got != -5 {
		t.Errorf("已过期 5 天，dormDaysUntil = %d，期望 -5", got)
	}
	if got := dormDaysUntil(""); got != -1 {
		t.Errorf("空日期，dormDaysUntil = %d，期望 -1（未填到期日）", got)
	}
	if got := dormDaysUntil("非法日期"); got != -1 {
		t.Errorf("非法日期，dormDaysUntil = %d，期望 -1", got)
	}
}

// TestDormNormalizeCostType：不在白名单的费用类型一律归「其他费用」。
func TestDormNormalizeCostType(t *testing.T) {
	if got := normalizeDormCostType(" 物业费 "); got != "物业费" {
		t.Errorf("归一化「物业费」得到 %q", got)
	}
	if got := normalizeDormCostType("说不清的费用"); got != "其他费用" {
		t.Errorf("未知类型应归「其他费用」，得到 %q", got)
	}
	if got := normalizeDormCostType(""); got != "其他费用" {
		t.Errorf("空类型应归「其他费用」，得到 %q", got)
	}
}

// TestDormNormalizeBearer：承担方归一化，空值视为「公司」。
func TestDormNormalizeBearer(t *testing.T) {
	if got := normalizeDormBearer(""); got != dormBearerCompany {
		t.Errorf("空承担方应归公司，得到 %q", got)
	}
	if got := normalizeDormBearer("员工"); got != dormBearerEmployee {
		t.Errorf("归一化「员工」得到 %q", got)
	}
	if got := normalizeDormBearer("不存在的方"); got != dormBearerCompany {
		t.Errorf("未知承担方应归公司，得到 %q", got)
	}
}

// ---------------------------------------------------------------------------
// 集成：人均成本核算
// ---------------------------------------------------------------------------

// TestDormPerCapitaCostUsesContractRent：房间绑了合同就按合同月租金算，
// 没绑则回落房间默认租金。人均成本 = (月租金 + 公司承担且计入人均成本的
// 按月费用项) ÷ 在住人数。
func TestDormPerCapitaCostUsesContractRent(t *testing.T) {
	env := setupEnv(t)
	roomID := seedDormRoom(t, env, "A-101", 4, 6000)
	leaseID := seedDormLease(t, env, "HT-001", 12000, "")
	env.db.Model(&Room{}).Where("id = ?", roomID).Update("lease_id", leaseID)

	// 两名在住租户，各占一张床。
	bed1 := seedDormBed(t, env, roomID, "1号床")
	bed2 := seedDormBed(t, env, roomID, "2号床")
	for i, bedID := range []uint{bed1, bed2} {
		tn := Tenant{
			UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomID,
			Name: []string{"李明", "王强"}[i], BedID: bedID, Active: true,
		}
		if err := env.db.Create(&tn).Error; err != nil {
			t.Fatalf("seed tenant: %v", err)
		}
	}
	// 一条公司承担的物业费（按月、计入人均成本）。
	item := CostItem{
		UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomID,
		CostType: "物业费", Amount: 310.33, Cycle: dormCycleMonth,
		Bearer: dormBearerCompany, IncludeInPerCapita: true,
	}
	if err := env.db.Create(&item).Error; err != nil {
		t.Fatalf("seed cost item: %v", err)
	}

	m := dormRoomMetrics(t, env, roomID)
	if got := num(m["monthly_rent"]); got != 12000 {
		t.Errorf("月租金应取合同租金 12000，得到 %v", got)
	}
	if got := num(m["resident_count"]); got != 2 {
		t.Errorf("在住人数应为 2，得到 %v", got)
	}
	if got := num(m["occupied_beds"]); got != 2 {
		t.Errorf("已占床位应为 2，得到 %v", got)
	}
	if got := num(m["vacant_beds"]); got != 2 {
		t.Errorf("空置床位应为 2，得到 %v", got)
	}
	// (12000 + 310.33) / 2 = 6155.165 → 保留两位 6155.17
	if got := num(m["per_capita_cost"]); got != 6155.17 {
		t.Errorf("人均成本应为 6155.17，得到 %v", got)
	}
}

// TestDormPerCapitaCostExcludesNonCompanyCosts：员工自付与未勾选「计入人均成本」
// 的费用项不摊进人头。
func TestDormPerCapitaCostExcludesNonCompanyCosts(t *testing.T) {
	env := setupEnv(t)
	roomID := seedDormRoom(t, env, "A-201", 4, 6000)
	seedDormLease(t, env, "HT-002", 6000, "")
	env.db.Model(&Room{}).Where("id = ?", roomID).Update("lease_id", 1)

	tn := Tenant{
		UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomID,
		Name: "赵磊", Active: true,
	}
	if err := env.db.Create(&tn).Error; err != nil {
		t.Fatalf("seed tenant: %v", err)
	}
	// 员工自付的水费：公司承担为 false，不应计入。
	env.db.Create(&CostItem{
		UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomID,
		CostType: "水电费", Amount: 200, Cycle: dormCycleMonth,
		Bearer: dormBearerEmployee, IncludeInPerCapita: true,
	})
	// 公司承担但不计入人均成本：也应排除。
	env.db.Create(&CostItem{
		UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomID,
		CostType: "管理费", Amount: 500, Cycle: dormCycleMonth,
		Bearer: dormBearerCompany, IncludeInPerCapita: false,
	})

	m := dormRoomMetrics(t, env, roomID)
	// 只有月租金 6000 摊到 1 人头上。
	if got := num(m["per_capita_cost"]); got != 6000 {
		t.Errorf("人均成本应为 6000（员工自付与未计入项都不摊），得到 %v", got)
	}
}

// TestDormPerCapitaCostZeroResidents：无人入住时人均成本为 0（不能除以零）。
func TestDormPerCapitaCostZeroResidents(t *testing.T) {
	env := setupEnv(t)
	roomID := seedDormRoom(t, env, "A-301", 4, 6000)

	m := dormRoomMetrics(t, env, roomID)
	if got := num(m["per_capita_cost"]); got != 0 {
		t.Errorf("无人入住时人均成本应为 0，得到 %v", got)
	}
}

// ---------------------------------------------------------------------------
// 集成：校验与绑定
// ---------------------------------------------------------------------------

// TestDormLeaseNumberUnique：同一台账内合同编号不能重复。
func TestDormLeaseNumberUnique(t *testing.T) {
	env := setupEnv(t)
	w := env.do(http.MethodPost, "/api/rental/leases?ledger_id=1", map[string]interface{}{
		"lease_no": "HT-2026-001", "monthly_rent": 1000,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("建合同失败: %d %s", w.Code, w.Body.String())
	}
	w = env.do(http.MethodPost, "/api/rental/leases?ledger_id=1", map[string]interface{}{
		"lease_no": "HT-2026-001", "monthly_rent": 2000,
	})
	if w.Code == http.StatusOK {
		t.Fatalf("重复合同编号应被拒绝，实际 200：%s", w.Body.String())
	}
}

// TestDormLeaseDeleteBlockedByRooms：合同下还挂着房间时不允许删除。
func TestDormLeaseDeleteBlockedByRooms(t *testing.T) {
	env := setupEnv(t)
	roomID := seedDormRoom(t, env, "A-401", 2, 6000)
	leaseID := seedDormLease(t, env, "HT-003", 6000, "")
	env.db.Model(&Room{}).Where("id = ?", roomID).Update("lease_id", leaseID)

	w := env.do(http.MethodDelete, "/api/rental/leases/"+itoa(leaseID)+"?ledger_id=1", nil)
	if w.Code == http.StatusOK {
		t.Fatalf("合同下还有房间时删除应被拒绝，实际 200：%s", w.Body.String())
	}
}

// TestDormBedMustBelongToRoom：住户只能占用自己房间下的床位。
func TestDormBedMustBelongToRoom(t *testing.T) {
	env := setupEnv(t)
	roomA := seedDormRoom(t, env, "A-501", 2, 6000)
	roomB := seedDormRoom(t, env, "A-502", 2, 6000)
	bedInB := seedDormBed(t, env, roomB, "1号床")

	w := env.do(http.MethodPost, "/api/rental/tenants?ledger_id=1", map[string]interface{}{
		"room_id": roomA, "name": "错房的人", "bed_id": bedInB,
	})
	if w.Code == http.StatusOK {
		t.Fatalf("绑定别家房间的床位应被拒绝，实际 200：%s", w.Body.String())
	}
}

// TestDormTenantDateValidation：入住/退宿日期必须是 YYYY-MM-DD，且退宿不早于入住。
func TestDormTenantDateValidation(t *testing.T) {
	env := setupEnv(t)
	roomID := seedDormRoom(t, env, "A-601", 2, 6000)

	w := env.do(http.MethodPost, "/api/rental/tenants?ledger_id=1", map[string]interface{}{
		"room_id": roomID, "name": "日期错", "check_in_date": "2026/03/01",
	})
	if w.Code == http.StatusOK {
		t.Fatalf("非法日期格式应被拒绝，实际 200：%s", w.Body.String())
	}
	w = env.do(http.MethodPost, "/api/rental/tenants?ledger_id=1", map[string]interface{}{
		"room_id": roomID, "name": "日期倒挂", "check_in_date": "2026-05-01", "check_out_date": "2026-04-01",
	})
	if w.Code == http.StatusOK {
		t.Fatalf("退宿早于入住应被拒绝，实际 200：%s", w.Body.String())
	}
}

// TestDormRoomGenderRestrictionValidation：性别限制只能是 男 / 女 / 混住。
func TestDormRoomGenderRestrictionValidation(t *testing.T) {
	env := setupEnv(t)
	w := env.do(http.MethodPost, "/api/rental/rooms?ledger_id=1", map[string]interface{}{
		"room_no": "X-1", "gender_restriction": "未知",
	})
	if w.Code == http.StatusOK {
		t.Fatalf("非法性别限制应被拒绝，实际 200：%s", w.Body.String())
	}
}

// TestDormBedDeleteReleasesOccupant：删床位只清空住户的床位关联，不删住户。
func TestDormBedDeleteReleasesOccupant(t *testing.T) {
	env := setupEnv(t)
	roomID := seedDormRoom(t, env, "A-701", 2, 6000)
	bedID := seedDormBed(t, env, roomID, "1号床")
	tn := Tenant{
		UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomID,
		Name: "要退宿的人", BedID: bedID, Active: true,
	}
	if err := env.db.Create(&tn).Error; err != nil {
		t.Fatalf("seed tenant: %v", err)
	}

	w := env.do(http.MethodDelete, "/api/rental/beds/"+itoa(bedID)+"?ledger_id=1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("删床位失败: %d %s", w.Code, w.Body.String())
	}
	var after Tenant
	env.db.First(&after, tn.ID)
	if after.BedID != 0 {
		t.Errorf("删床位后住户的 bed_id 应清空，仍为 %d", after.BedID)
	}
	var count int64
	env.db.Model(&Tenant{}).Where("id = ?", tn.ID).Count(&count)
	if count != 1 {
		t.Errorf("删床位不应删住户，住户记录数 %d", count)
	}
}

// ---------------------------------------------------------------------------
// 集成：到期提醒与汇总
// ---------------------------------------------------------------------------

// TestDormLeaseExpiringSoonFlag：60 天内到期的合同要打上临期标记。
func TestDormLeaseExpiringSoonFlag(t *testing.T) {
	env := setupEnv(t)
	today := time.Now()
	soon := today.AddDate(0, 0, 30).Format("2006-01-02")
	far := today.AddDate(0, 0, 180).Format("2006-01-02")

	seedDormLease(t, env, "HT-SOON", 1000, soon)
	seedDormLease(t, env, "HT-FAR", 1000, far)

	w := env.do(http.MethodGet, "/api/rental/leases?ledger_id=1&page=1&pageSize=50", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("查合同失败: %d %s", w.Code, w.Body.String())
	}
	flags := map[string]bool{}
	for _, it := range env.items(decodeBody(t, w)) {
		m := it.(map[string]interface{})
		flags[m["lease_no"].(string)] = m["expiring_soon"].(bool)
	}
	if !flags["HT-SOON"] {
		t.Errorf("30 天后到期的合同应标记临期")
	}
	if flags["HT-FAR"] {
		t.Errorf("180 天后到期的合同不应标记临期")
	}
}

// TestDormSummaryCounts：台账汇总的床位/入住/成本口径。
func TestDormSummaryCounts(t *testing.T) {
	env := setupEnv(t)
	roomID := seedDormRoom(t, env, "A-801", 4, 12000)
	seedDormLease(t, env, "HT-010", 12000, "")
	env.db.Model(&Room{}).Where("id = ?", roomID).Update("lease_id", 1)

	for i := 1; i <= 3; i++ {
		bedID := seedDormBed(t, env, roomID, itoa(uint(i))+"号床")
		env.db.Create(&Tenant{
			UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomID,
			Name: "员工" + itoa(uint(i)), BedID: bedID, Active: true,
		})
	}
	env.db.Create(&CostItem{
		UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomID,
		CostType: "物业费", Amount: 310.33, Cycle: dormCycleMonth,
		Bearer: dormBearerCompany, IncludeInPerCapita: true,
	})

	w := env.do(http.MethodGet, "/api/rental/dorm/summary?ledger_id=1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("查汇总失败: %d %s", w.Code, w.Body.String())
	}
	d := field(t, decodeBody(t, w), "data").(map[string]interface{})
	if got := num(d["beds"]); got != 4 {
		t.Errorf("总床位应为 4，得到 %v", got)
	}
	if got := num(d["occupied_beds"]); got != 3 {
		t.Errorf("已占床位应为 3，得到 %v", got)
	}
	if got := num(d["vacant_beds"]); got != 1 {
		t.Errorf("空置床位应为 1，得到 %v", got)
	}
	if got := num(d["residents"]); got != 3 {
		t.Errorf("在住人数应为 3，得到 %v", got)
	}
	if got := num(d["occupancy_rate"]); got != 75 {
		t.Errorf("入住率应为 75，得到 %v", got)
	}
	if got := num(d["company_cost_monthly"]); got != 12310.33 {
		t.Errorf("公司月成本应为 12310.33，得到 %v", got)
	}
	// 12310.33 / 3 = 4103.4433…
	if got := num(d["per_capita"]); got < 4103.44 || got > 4103.45 {
		t.Errorf("人均成本应约 4103.44，得到 %v", got)
	}
}

// ---------------------------------------------------------------------------
// 台账隔离
// ---------------------------------------------------------------------------

// TestDormRecordsAreLedgerScoped：另一个台账看不到、也改不动本台账的数据。
func TestDormRecordsAreLedgerScoped(t *testing.T) {
	env := setupEnv(t)
	roomID := seedDormRoom(t, env, "A-901", 2, 6000)
	leaseID := seedDormLease(t, env, "HT-020", 6000, "")
	bedID := seedDormBed(t, env, roomID, "1号床")

	// 建第二个账号（自带个人台账），用它去访问第一个台账的数据。
	w := doJSON(env.r, http.MethodPost, "/api/auth/register", "", map[string]interface{}{
		"username": "other", "password": "secret123",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("注册第二个账号失败: %d %s", w.Code, w.Body.String())
	}
	otherToken := field(t, decodeBody(t, w), "data", "token").(string)
	otherID := uint(field(t, decodeBody(t, w), "data", "user", "id").(float64))
	otherLedger := personalLedgerOf(env.db, otherID)
	if otherLedger == nil {
		t.Fatal("第二个账号注册后必须有个人台账")
	}

	// 列表查不到。
	w = doJSON(env.r, http.MethodGet, "/api/rental/leases?ledger_id="+itoa(otherLedger.ID), otherToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("查合同失败: %d %s", w.Code, w.Body.String())
	}
	if items := env.items(decodeBody(t, w)); len(items) != 0 {
		t.Errorf("别的台账不该看到本台账的合同，实际看到 %d 条", len(items))
	}

	// 直接访问被拒。
	w = doJSON(env.r, http.MethodGet, "/api/rental/leases/"+itoa(leaseID)+"?ledger_id="+itoa(otherLedger.ID), otherToken, nil)
	if w.Code == http.StatusOK {
		t.Errorf("跨台账访问合同应被拒绝，实际 200：%s", w.Body.String())
	}
	w = doJSON(env.r, http.MethodPut, "/api/rental/rooms/"+itoa(roomID)+"?ledger_id="+itoa(otherLedger.ID), otherToken,
		map[string]interface{}{"room_no": "HACK"})
	if w.Code == http.StatusOK {
		t.Errorf("跨台账改房源应被拒绝，实际 200：%s", w.Body.String())
	}
	w = doJSON(env.r, http.MethodDelete, "/api/rental/beds/"+itoa(bedID)+"?ledger_id="+itoa(otherLedger.ID), otherToken, nil)
	if w.Code == http.StatusOK {
		t.Errorf("跨台账删床位应被拒绝，实际 200：%s", w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// 2026-12-30：一本账多分公司 + 按分公司/区域/项目筛选与汇总拆分
// ---------------------------------------------------------------------------

// seedDormRoomDim 建一间带 分公司/区域/项目 的房源，返回房间 ID。
func seedDormRoomDim(t *testing.T, env *testEnv, roomNo, branch, region, project string, bedCapacity int) uint {
	t.Helper()
	room := Room{
		UserID: env.adminID, LedgerID: env.personalLedger,
		Community: "测试小区", RoomNo: roomNo,
		Branch: branch, Region: region, Project: project,
		BedCapacity: bedCapacity,
	}
	if err := env.db.Create(&room).Error; err != nil {
		t.Fatalf("seed room: %v", err)
	}
	return room.ID
}

// TestDormRoomListFiltersByBranchRegionProject：房源列表按分公司/区域/项目筛选。
func TestDormRoomListFiltersByBranchRegionProject(t *testing.T) {
	env := setupEnv(t)
	seedDormRoomDim(t, env, "A-101", "食品分公司", "华北一区", "北京联通大厦", 4)
	seedDormRoomDim(t, env, "B-201", "保安分公司", "华南区", "东海中心项目", 6)

	cases := []struct {
		name string
		qs   string
		want int
	}{
		{"按分公司", "branch=食品分公司", 1},
		{"按区域", "region=华南区", 1},
		{"按项目", "project=北京联通大厦", 1},
		{"组合", "branch=保安分公司&region=华南区&project=东海中心项目", 1},
		{"不匹配", "branch=不存在的分公司", 0},
	}
	for _, c := range cases {
		w := env.do(http.MethodGet, "/api/rental/rooms?page=1&pageSize=50&"+c.qs, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: 查询失败 %d %s", c.name, w.Code, w.Body.String())
		}
		if got := len(env.items(decodeBody(t, w))); got != c.want {
			t.Errorf("%s: 期望 %d 间，实际 %d 间", c.name, c.want, got)
		}
	}
}

// TestDormTenantListFiltersByRoomDimension：住宿员工列表按所属房间的分公司/区域/项目筛选。
func TestDormTenantListFiltersByRoomDimension(t *testing.T) {
	env := setupEnv(t)
	roomA := seedDormRoomDim(t, env, "A-101", "食品分公司", "华北一区", "北京联通大厦", 4)
	roomB := seedDormRoomDim(t, env, "B-201", "保安分公司", "华南区", "东海中心项目", 6)
	env.db.Create(&Tenant{UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomA, Name: "食品张三", Active: true})
	env.db.Create(&Tenant{UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomB, Name: "保安李四", Active: true})

	cases := []struct {
		name string
		qs   string
		want int
	}{
		{"按分公司", "branch=食品分公司", 1},
		{"按区域", "region=华南区", 1},
		{"按项目", "project=东海中心项目", 1},
		{"不匹配", "project=不存在项目", 0},
	}
	for _, c := range cases {
		w := env.do(http.MethodGet, "/api/rental/tenants?page=1&pageSize=50&"+c.qs, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: 查询失败 %d %s", c.name, w.Code, w.Body.String())
		}
		if got := len(env.items(decodeBody(t, w))); got != c.want {
			t.Errorf("%s: 期望 %d 人，实际 %d 人", c.name, c.want, got)
		}
	}
}

// TestDormSummaryGroupsByBranch：宿舍汇总按分公司/区域/项目拆分。
func TestDormSummaryGroupsByBranch(t *testing.T) {
	env := setupEnv(t)
	// 食品分公司：一间房 2 床位，1 人入住，合同月租 6000
	roomFood := seedDormRoomDim(t, env, "F-101", "食品分公司", "华北一区", "北京联通大厦", 2)
	leaseFood := Lease{
		UserID: env.adminID, LedgerID: env.personalLedger,
		LeaseNo: "HT-FOOD", Branch: "食品分公司", Region: "华北一区", Project: "北京联通大厦",
		MonthlyRent: 6000, EndDate: "",
	}
	if err := env.db.Create(&leaseFood).Error; err != nil {
		t.Fatalf("seed lease: %v", err)
	}
	env.db.Model(&Room{}).Where("id = ?", roomFood).Update("lease_id", leaseFood.ID)
	bed := seedDormBed(t, env, roomFood, "1号床")
	env.db.Create(&Tenant{UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomFood, Name: "食品张三", BedID: bed, Active: true})

	// 保安分公司：一间房 4 床位，2 人入住，合同月租 8000
	roomSec := seedDormRoomDim(t, env, "S-201", "保安分公司", "华南区", "东海中心项目", 4)
	leaseSec := Lease{
		UserID: env.adminID, LedgerID: env.personalLedger,
		LeaseNo: "HT-SEC", Branch: "保安分公司", Region: "华南区", Project: "东海中心项目",
		MonthlyRent: 8000, EndDate: "",
	}
	if err := env.db.Create(&leaseSec).Error; err != nil {
		t.Fatalf("seed lease: %v", err)
	}
	env.db.Model(&Room{}).Where("id = ?", roomSec).Update("lease_id", leaseSec.ID)
	bed1 := seedDormBed(t, env, roomSec, "1号床")
	bed2 := seedDormBed(t, env, roomSec, "2号床")
	env.db.Create(&Tenant{UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomSec, Name: "保安李四", BedID: bed1, Active: true})
	env.db.Create(&Tenant{UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomSec, Name: "保安王五", BedID: bed2, Active: true})

	w := env.do(http.MethodGet, "/api/rental/dorm/summary?group_by=branch", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("查汇总失败: %d %s", w.Code, w.Body.String())
	}
	data := field(t, decodeBody(t, w), "data").(map[string]interface{})
	groups, ok := data["groups"].([]interface{})
	if !ok || len(groups) != 2 {
		t.Fatalf("期望按分公司拆出 2 组，实际 %v", data["groups"])
	}
	byKey := map[string]map[string]interface{}{}
	for _, g := range groups {
		m := g.(map[string]interface{})
		byKey[m["key"].(string)] = m
	}
	food := byKey["食品分公司"]
	if food == nil {
		t.Fatalf("缺少 食品分公司 分组：%v", groups)
	}
	if got := num(food["rooms"]); got != 1 {
		t.Errorf("食品分公司 房间数应为 1，得到 %v", got)
	}
	if got := num(food["beds"]); got != 2 {
		t.Errorf("食品分公司 床位数应为 2，得到 %v", got)
	}
	if got := num(food["residents"]); got != 1 {
		t.Errorf("食品分公司 在住人数应为 1，得到 %v", got)
	}
	if got := num(food["monthly_rent"]); got != 6000 {
		t.Errorf("食品分公司 月租金应为 6000，得到 %v", got)
	}
	if got := num(food["per_capita"]); got != 6000 {
		t.Errorf("食品分公司 人均成本应为 6000，得到 %v", got)
	}
	sec := byKey["保安分公司"]
	if sec == nil {
		t.Fatalf("缺少 保安分公司 分组：%v", groups)
	}
	if got := num(sec["beds"]); got != 4 {
		t.Errorf("保安分公司 床位数应为 4，得到 %v", got)
	}
	if got := num(sec["residents"]); got != 2 {
		t.Errorf("保安分公司 在住人数应为 2，得到 %v", got)
	}
	if got := num(sec["per_capita"]); got != 4000 {
		t.Errorf("保安分公司 人均成本应为 4000，得到 %v", got)
	}
	if got := num(sec["occupancy_rate"]); got != 50 {
		t.Errorf("保安分公司 入住率应为 50，得到 %v", got)
	}

	// 不带 group_by 不应返回 groups
	w = env.do(http.MethodGet, "/api/rental/dorm/summary", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("查汇总失败: %d %s", w.Code, w.Body.String())
	}
	if data := field(t, decodeBody(t, w), "data").(map[string]interface{}); data["groups"] != nil {
		t.Errorf("不带 group_by 时不应返回 groups")
	}
}
