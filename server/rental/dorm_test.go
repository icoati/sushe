// dorm_test.go — 宿舍管理域（床位 Bed / 费用项 CostItem / 房源级租赁信息）的单元与集成测试。
//
// 覆盖三件事：
//  1. 核算口径：人均成本 = (月租金 + 公司承担且计入人均成本的按月费用项) ÷ 在住人数；
//     月租金优先取绑定合同的租金，否则回落房间默认租金。
//  2. 校验与绑定：合同编号唯一、床位归属同房间同台账、日期格式与先后顺序。
//  3. 台账隔离：合同/床位/费用项不可跨台账读写。
package rental

import (
	"net/http"
	"strings"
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

// seedDormContract 给房源写入房源级租赁信息（2026-12-30 起合同以房源为单位）。
func seedDormContract(t *testing.T, env *testEnv, roomID uint, monthlyRent float64, endDate string) {
	t.Helper()
	if err := env.db.Model(&Room{}).Where("id = ?", roomID).Updates(map[string]interface{}{
		"monthly_rent": monthlyRent, "end_date": endDate,
	}).Error; err != nil {
		t.Fatalf("seed room contract: %v", err)
	}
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

// TestDormPerCapitaCostUsesRoomRent：房源填了月租金就按月租金算，
// 没填则回落房间默认租金。人均成本 = (月租金 + 公司承担且计入人均成本的
// 按月费用项) ÷ 在住人数。
func TestDormPerCapitaCostUsesRoomRent(t *testing.T) {
	env := setupEnv(t)
	roomID := seedDormRoom(t, env, "A-101", 4, 6000)
	seedDormContract(t, env, roomID, 12000, "")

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
		t.Errorf("月租金应取房源月租金 12000，得到 %v", got)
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
	seedDormContract(t, env, roomID, 6000, "")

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

// TestDormRoomContractFields：房源级租赁信息（2026-12-30 起合同以房源为单位）：
// 创建时可直接带上租期/月租金/押金/中介费/是否签合同/出租方；日期非法或倒挂、
// 金额为负要被拒绝；列表能读回 days_to_end。
func TestDormRoomContractFields(t *testing.T) {
	env := setupEnv(t)
	w := env.do(http.MethodPost, "/api/rental/rooms?ledger_id=1", map[string]interface{}{
		"room_no": "HT-001", "monthly_rent": 12000, "deposit": 2000, "agency_fee": 600,
		"agency_fee_cycle": "一次性", "signed": true, "landlord": "某物业",
		"start_date": "2026-01-01", "end_date": "2026-12-31", "manager_name": "陈珍珍",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("建房失败: %d %s", w.Code, w.Body.String())
	}
	data := field(t, decodeBody(t, w), "data").(map[string]interface{})
	if num(data["monthly_rent"]) != 12000 || data["signed"] != true || data["start_date"] != "2026-01-01" {
		t.Fatalf("房源租赁信息未正确落库：%v", data)
	}
	if data["manager_name"] != "陈珍珍" {
		t.Fatalf("宿舍负责人未正确落库：%v", data["manager_name"])
	}

	// 到期日早于起租期 → 400
	w = env.do(http.MethodPost, "/api/rental/rooms?ledger_id=1", map[string]interface{}{
		"room_no": "HT-BAD-1", "start_date": "2026-12-31", "end_date": "2026-01-01",
	})
	if w.Code == http.StatusOK {
		t.Fatalf("到期日早于起租期应被拒绝，实际 200：%s", w.Body.String())
	}
	// 日期格式非法 → 400
	w = env.do(http.MethodPost, "/api/rental/rooms?ledger_id=1", map[string]interface{}{
		"room_no": "HT-BAD-2", "start_date": "2026/01/01",
	})
	if w.Code == http.StatusOK {
		t.Fatalf("非法日期格式应被拒绝，实际 200：%s", w.Body.String())
	}
	// 月租金为负 → 400
	w = env.do(http.MethodPost, "/api/rental/rooms?ledger_id=1", map[string]interface{}{
		"room_no": "HT-BAD-3", "monthly_rent": -1,
	})
	if w.Code == http.StatusOK {
		t.Fatalf("月租金为负应被拒绝，实际 200：%s", w.Body.String())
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

// TestDormRoomEndDateExpiring：房源到期日的临期/过期统计（2026-12-30 起合同以房源为单位）。
func TestDormRoomEndDateExpiring(t *testing.T) {
	env := setupEnv(t)
	today := time.Now()
	soon := today.AddDate(0, 0, 30).Format("2006-01-02")
	far := today.AddDate(0, 0, 180).Format("2006-01-02")
	past := today.AddDate(0, 0, -10).Format("2006-01-02")

	roomSoon := seedDormRoom(t, env, "HT-SOON", 2, 1000)
	seedDormContract(t, env, roomSoon, 1000, soon)
	roomFar := seedDormRoom(t, env, "HT-FAR", 2, 1000)
	seedDormContract(t, env, roomFar, 1000, far)
	roomPast := seedDormRoom(t, env, "HT-PAST", 2, 1000)
	seedDormContract(t, env, roomPast, 1000, past)

	// 列表：days_to_end 未来为正、已过期为负
	w := env.do(http.MethodGet, "/api/rental/rooms?ledger_id=1&page=1&pageSize=50", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("查房源失败: %d %s", w.Code, w.Body.String())
	}
	days := map[string]float64{}
	for _, it := range env.items(decodeBody(t, w)) {
		m := it.(map[string]interface{})
		days[m["room_no"].(string)] = num(m["days_to_end"])
	}
	if days["HT-SOON"] != 30 {
		t.Errorf("30 天后到期的房源 days_to_end 应为 30，得到 %v", days["HT-SOON"])
	}
	if days["HT-FAR"] != 180 {
		t.Errorf("180 天后到期的房源 days_to_end 应为 180，得到 %v", days["HT-FAR"])
	}
	if days["HT-PAST"] != -10 {
		t.Errorf("已过期 10 天的房源 days_to_end 应为 -10，得到 %v", days["HT-PAST"])
	}

	// 汇总：临期 1（soon）、过期 1（past）；过期房源月租金不计入月租合计
	w = env.do(http.MethodGet, "/api/rental/dorm/summary?ledger_id=1", nil)
	d := field(t, decodeBody(t, w), "data").(map[string]interface{})
	if num(d["contracts"]) != 3 {
		t.Errorf("合同数应为 3（有租赁信息的房源），得到 %v", d["contracts"])
	}
	if num(d["contract_overdue"]) != 1 {
		t.Errorf("已过期合同数应为 1，得到 %v", d["contract_overdue"])
	}
	if num(d["contract_expiring"]) != 1 {
		t.Errorf("60 天内到期合同数应为 1，得到 %v", d["contract_expiring"])
	}
	if num(d["monthly_rent"]) != 2000 {
		t.Errorf("未过期房源月租金合计应为 2000，得到 %v", d["monthly_rent"])
	}
}

// TestDormSummaryCounts：台账汇总的床位/入住/成本口径。
func TestDormSummaryCounts(t *testing.T) {
	env := setupEnv(t)
	roomID := seedDormRoom(t, env, "A-801", 4, 12000)
	seedDormContract(t, env, roomID, 12000, "")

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
	w = doJSON(env.r, http.MethodGet, "/api/rental/rooms?ledger_id="+itoa(otherLedger.ID)+"&page=1&pageSize=50", otherToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("查房源失败: %d %s", w.Code, w.Body.String())
	}
	if items := env.items(decodeBody(t, w)); len(items) != 0 {
		t.Errorf("别的台账不该看到本台账的房源，实际看到 %d 条", len(items))
	}

	// 直接访问被拒。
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
	// 食品分公司：一间房 2 床位，1 人入住，月租 6000
	roomFood := seedDormRoomDim(t, env, "F-101", "食品分公司", "华北一区", "北京联通大厦", 2)
	seedDormContract(t, env, roomFood, 6000, "")
	bed := seedDormBed(t, env, roomFood, "1号床")
	env.db.Create(&Tenant{UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomFood, Name: "食品张三", BedID: bed, Active: true})

	// 保安分公司：一间房 4 床位，2 人入住，月租 8000
	roomSec := seedDormRoomDim(t, env, "S-201", "保安分公司", "华南区", "东海中心项目", 4)
	seedDormContract(t, env, roomSec, 8000, "")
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

// TestDormRoomImportTemplate 房源导入模板改为宿舍字段（2026-12-30）：
// 模板表头与宿舍房源表单一致（含 项目名称/宿舍负责人/住宿员工/月租金/起租期/是否签订合同 等），
// 不再出现旧计费列；按模板导入能把这些宿舍字段落库，并把「住宿员工」一列的人一并登记、
// 自动分配床位（重复导入幂等）；非法性别/日期倒挂整行报错。
func TestDormRoomImportTemplate(t *testing.T) {
	env := setupEnv(t)

	// 1) 模板表头：宿舍字段齐全，旧计费列不出现
	w := env.do(http.MethodGet, "/api/rental/rooms/template", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("template: %d", w.Code)
	}
	body := strings.TrimPrefix(w.Body.String(), "\ufeff")
	lines := strings.Split(strings.TrimSpace(body), "\n")
	header := strings.TrimSpace(lines[0])
	for _, col := range []string{"房号", "项目名称", "分公司", "区域", "宿舍负责人", "性别限制", "房间类型", "床位数量", "住宿员工", "起租期", "到期日", "月租金", "押金", "中介费", "中介费周期", "是否签订合同", "出租方"} {
		if !strings.Contains(header, col) {
			t.Errorf("房源导入模板缺少宿舍列 %q，表头=%s", col, header)
		}
	}
	for _, old := range []string{"默认卫生费", "默认管理费", "电费单价", "燃气单价", "水表底数", "电表底数", "燃气表底数", "水费单价"} {
		if strings.Contains(header, old) {
			t.Errorf("房源导入模板不应再出现旧计费列 %q", old)
		}
	}

	// 按列名组装一行（列顺序变动不影响测试）
	roomRow := func(vals map[string]string) string {
		cells := make([]string, dormRoomColumnCount)
		for i, col := range roomColumns[:dormRoomColumnCount] {
			cells[i] = vals[col]
		}
		return strings.Join(cells, ",")
	}
	newHeader := strings.Join(roomColumns[:dormRoomColumnCount], ",")
	base := map[string]string{
		"房号": "101", "项目名称": "北京联通大厦", "分公司": "东光股份", "区域": "总部直管", "小区": "北京联通大厦",
		"楼栋": "1栋", "单元": "1单元", "楼层": "3",
		"宿舍负责人": "陈珍珍", "性别限制": "女", "房间类型": "女生宿舍", "几居室": "复式/三室一厅二卫",
		"距项目距离(km)": "5.5", "通勤时间(分钟)": "40", "通勤方式说明": "公交40min", "床位数量": "3",
		"住宿员工": "陈珍珍、张玉坤、王舒情",
		"起租期": "2026-01-01", "到期日": "2026-12-31", "月租金": "13320", "押金": "1000", "中介费": "13000",
		"中介费周期": "一次性", "是否签订合同": "是", "出租方": "某物业",
		"定位地址": "北京市西城区白纸坊西街22号", "面积(㎡)": "150", "房源类型": "小区住宅", "备注": "测试导入",
	}

	// 2) 按新模板导入一行宿舍数据（带住宿员工）
	w = importRoomsCSVBody(env, newHeader+"\n"+roomRow(base)+"\n")
	if w.Code != http.StatusOK {
		t.Fatalf("import dorm room: %d %s", w.Code, w.Body.String())
	}
	if res := field(t, decodeBody(t, w), "data").(map[string]interface{}); res["created"].(float64) != 1 {
		t.Fatalf("应新建 1 间，实际 %v", res)
	}
	r := findImportedRoom(t, env, "北京联通大厦", "101")
	if r.Project != "北京联通大厦" || r.Branch != "东光股份" || r.Region != "总部直管" || r.ManagerName != "陈珍珍" ||
		r.GenderRestriction != dormGenderFemale || r.RoomType != "女生宿舍" || r.Layout != "复式/三室一厅二卫" ||
		r.DistanceKM != 5.5 || r.CommuteMinutes != 40 || r.CommuteNote != "公交40min" || r.BedCapacity != 3 ||
		r.StartDate != "2026-01-01" || r.EndDate != "2026-12-31" || r.MonthlyRent != 13320 || r.Deposit != 1000 ||
		r.AgencyFee != 13000 || r.AgencyFeeCycle != dormCycleOnce || !r.Signed || r.Landlord != "某物业" ||
		r.Address != "北京市西城区白纸坊西街22号" || r.AreaSize != 150 || r.HouseType != roomHouseTypeEstate {
		t.Fatalf("宿舍字段导入落库不对：%#v", r)
	}
	// 住宿员工：3 人已登记、各占一张床（床位自动创建/分配）
	var staff []Tenant
	env.db.Where("room_id = ? AND active = ?", r.ID, true).Order("id ASC").Find(&staff)
	if len(staff) != 3 {
		t.Fatalf("应登记 3 名住宿员工，实际 %d", len(staff))
	}
	names := []string{}
	bedSeen := map[uint]bool{}
	for _, tn := range staff {
		names = append(names, tn.Name)
		if tn.BedID == 0 || bedSeen[tn.BedID] {
			t.Fatalf("员工 %s 未分配床位或床位重复：bed_id=%d", tn.Name, tn.BedID)
		}
		bedSeen[tn.BedID] = true
		if tn.MoveInDate != "2026-01-01" || tn.CheckInDate != "2026-01-01" {
			t.Errorf("员工 %s 入住日期应取起租期，得到 %q/%q", tn.Name, tn.MoveInDate, tn.CheckInDate)
		}
	}
	if strings.Join(names, ",") != "陈珍珍,张玉坤,王舒情" {
		t.Fatalf("住宿员工名单不对：%v", names)
	}
	// 重复导入同一行：房间走更新、员工同名跳过不重复
	w = importRoomsCSVBody(env, newHeader+"\n"+roomRow(base)+"\n")
	if w.Code != http.StatusOK {
		t.Fatalf("re-import: %d %s", w.Code, w.Body.String())
	}
	if res := field(t, decodeBody(t, w), "data").(map[string]interface{}); res["updated"].(float64) != 1 {
		t.Fatalf("重复导入应更新 1 间，实际 %v", res)
	}
	var staffCount int64
	env.db.Model(&Tenant{}).Where("room_id = ? AND active = ?", r.ID, true).Count(&staffCount)
	if staffCount != 3 {
		t.Fatalf("重复导入不应重复建人，实际 %d 人", staffCount)
	}

	// 3) 非法值整行报错：性别非法、到期日早于起租期
	badGender := map[string]string{}
	for k, v := range base {
		badGender[k] = v
	}
	badGender["房号"] = "102"
	badGender["住宿员工"] = ""
	badGender["性别限制"] = "未知"
	badDate := map[string]string{}
	for k, v := range base {
		badDate[k] = v
	}
	badDate["房号"] = "103"
	badDate["住宿员工"] = ""
	badDate["起租期"] = "2026-12-31"
	badDate["到期日"] = "2026-01-01"
	w = importRoomsCSVBody(env, newHeader+"\n"+roomRow(badGender)+"\n"+roomRow(badDate)+"\n")
	if w.Code != http.StatusOK {
		t.Fatalf("import bad rows: %d %s", w.Code, w.Body.String())
	}
	if res := field(t, decodeBody(t, w), "data").(map[string]interface{}); res["created"].(float64) != 0 || res["failed"].(float64) != 2 {
		t.Fatalf("非法行应全部失败（created=0, failed=2），实际 %v", res)
	}
}

// TestDormSplitImportStaffNames：住宿员工名单支持顿号/中英文逗号/分号/空白分隔并去重。
func TestDormSplitImportStaffNames(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"陈珍珍、张玉坤、王舒情", "陈珍珍|张玉坤|王舒情"},
		{"陈珍珍, 张玉坤，王舒情; 李四；李四", "陈珍珍|张玉坤|王舒情|李四"},
		{" 陈珍珍 / 张玉坤 ", "陈珍珍|张玉坤"},
		{"", ""},
		{"阿依古丽·买买提、张三", "阿依古丽·买买提|张三"},
	}
	for _, c := range cases {
		if got := strings.Join(splitImportStaffNames(c.raw), "|"); got != c.want {
			t.Errorf("splitImportStaffNames(%q) = %q，期望 %q", c.raw, got, c.want)
		}
	}
}

// TestDormStatsLeaseDueUsesRoomEndDate：总览「租约到期提醒」按房源的租赁信息（end_date）算，
// 不再取住宿员工个人的 lease_end_date；归档房源不提醒；已过期也在提醒里（升序在前）。
func TestDormStatsLeaseDueUsesRoomEndDate(t *testing.T) {
	env := setupEnv(t)
	today := time.Now()
	soon := today.AddDate(0, 0, 30).Format("2006-01-02")
	far := today.AddDate(0, 0, 180).Format("2006-01-02")
	past := today.AddDate(0, 0, -5).Format("2006-01-02")

	roomSoon := seedDormRoom(t, env, "A-101", 2, 1000)
	if err := env.db.Model(&Room{}).Where("id = ?", roomSoon).
		Updates(map[string]interface{}{"project": "项目甲", "end_date": soon}).Error; err != nil {
		t.Fatalf("update room: %v", err)
	}
	// 员工个人 lease_end_date 很远 → 不应影响房源的合同到期提醒
	env.db.Create(&Tenant{UserID: env.adminID, LedgerID: env.personalLedger, RoomID: roomSoon, Name: "员工甲", Active: true, LeaseEndDate: far})

	// 已归档房源不提醒
	roomArchived := seedDormRoom(t, env, "A-102", 2, 1000)
	env.db.Model(&Room{}).Where("id = ?", roomArchived).
		Updates(map[string]interface{}{"end_date": soon, "archived": true})

	// 已过期的房源照样在提醒里
	roomPast := seedDormRoom(t, env, "A-103", 2, 1000)
	env.db.Model(&Room{}).Where("id = ?", roomPast).
		Updates(map[string]interface{}{"project": "项目乙", "end_date": past})

	w := env.do(http.MethodGet, "/api/rental/stats?ledger_id=1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("stats: %d %s", w.Code, w.Body.String())
	}
	data := field(t, decodeBody(t, w), "data").(map[string]interface{})
	due, _ := data["lease_due"].([]interface{})
	if len(due) != 2 {
		t.Fatalf("期望 2 条到期提醒（项目乙已过期、项目甲 30 天后），实际 %v", due)
	}
	first := due[0].(map[string]interface{})
	if first["room_no"] != "A-103" || num(first["days_left"]) != -5 || first["name"] != "项目乙" {
		t.Fatalf("第一条应为已过期 5 天的 A-103/项目乙，实际 %v", first)
	}
	second := due[1].(map[string]interface{})
	if second["name"] != "项目甲" || second["room_no"] != "A-101" || num(second["days_left"]) != 30 {
		t.Fatalf("第二条应为 30 天后到期的 项目甲/A-101，实际 %v", second)
	}
}
