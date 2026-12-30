// project_scope_test.go — 台账内「按项目」行级权限测试（2026-12-30）。
//
// 覆盖：
//  1. 列表收窄：房源 / 员工 / 合同按项目过滤；
//  2. 写入复核：改删别的项目的行按 404、新建越界项目 403、仅授权一个项目且留空自动归入；
//  3. 汇总口径：宿舍汇总与按维度拆分只统计被授权项目；
//  4. 授权接口：管理者可给成员设置项目白名单，成员只能看到自己的项目列表。
package rental

import (
	"net/http"
	"testing"
)

// setMemberProjects 直接把成员行的项目白名单落库（模拟管理者授权）。
func setMemberProjects(t *testing.T, env *testEnv, ledgerID, userID uint, projects []string) {
	t.Helper()
	stored, err := marshalProjectList(projects)
	if err != nil {
		t.Fatalf("marshal projects: %v", err)
	}
	if err := env.db.Model(&LedgerMember{}).
		Where("org_id = ? AND user_id = ?", ledgerID, userID).
		Update("projects", stored).Error; err != nil {
		t.Fatalf("set member projects: %v", err)
	}
}

// projectScopeFixture 一个公司台账（管理者 admin + 受限成员「项目主管」，只授权项目A）。
type projectScopeFixture struct {
	env         *testEnv
	ledgerID    uint
	memberID    uint
	memberToken string
	roomA       uint
	roomB       uint
	leaseA      uint
	leaseB      uint
	tenantA     uint
	tenantB     uint
}

func seedProjectScopeFixture(t *testing.T) *projectScopeFixture {
	t.Helper()
	env := setupEnv(t)
	ledgerID := createSharedLedger(t, env, env.token, "公司台账")

	memberID, memberToken := mkUser(t, env, "proj-manager", UserStatusActive)
	addActiveMember(t, env, ledgerID, memberID, ModulePerms{
		ModuleRooms:     PermFull,
		ModuleTenants:   PermFull,
		ModuleAnalytics: PermView,
	})
	setMemberProjects(t, env, ledgerID, memberID, []string{"项目A"})

	roomA := Room{UserID: env.adminID, LedgerID: ledgerID, Community: "测试小区", RoomNo: "A-101", Project: "项目A", BedCapacity: 2, DefaultRent: 1000}
	roomB := Room{UserID: env.adminID, LedgerID: ledgerID, Community: "测试小区", RoomNo: "B-201", Project: "项目B", BedCapacity: 2, DefaultRent: 2000}
	for _, r := range []*Room{&roomA, &roomB} {
		if err := env.db.Create(r).Error; err != nil {
			t.Fatalf("seed room %s: %v", r.RoomNo, err)
		}
	}
	leaseA := Lease{UserID: env.adminID, LedgerID: ledgerID, LeaseNo: "HT-A", Project: "项目A", MonthlyRent: 3000}
	leaseB := Lease{UserID: env.adminID, LedgerID: ledgerID, LeaseNo: "HT-B", Project: "项目B", MonthlyRent: 4000}
	for _, l := range []*Lease{&leaseA, &leaseB} {
		if err := env.db.Create(l).Error; err != nil {
			t.Fatalf("seed lease %s: %v", l.LeaseNo, err)
		}
	}
	tenantA := Tenant{UserID: env.adminID, LedgerID: ledgerID, RoomID: roomA.ID, Name: "项目甲员工", Active: true}
	tenantB := Tenant{UserID: env.adminID, LedgerID: ledgerID, RoomID: roomB.ID, Name: "项目乙员工", Active: true}
	for _, tn := range []*Tenant{&tenantA, &tenantB} {
		if err := env.db.Create(tn).Error; err != nil {
			t.Fatalf("seed tenant %s: %v", tn.Name, err)
		}
	}
	return &projectScopeFixture{
		env: env, ledgerID: ledgerID, memberID: memberID, memberToken: memberToken,
		roomA: roomA.ID, roomB: roomB.ID,
		leaseA: leaseA.ID, leaseB: leaseB.ID,
		tenantA: tenantA.ID, tenantB: tenantB.ID,
	}
}

// TestProjectScopeFiltersLists：受限成员在房源 / 员工 / 合同列表里只看得到授权项目；
// 管理者（不受限）照常看到全部。
func TestProjectScopeFiltersLists(t *testing.T) {
	f := seedProjectScopeFixture(t)
	env, q := f.env, "?ledger_id="+itoa(f.ledgerID)+"&page=1&pageSize=50"

	// 房源
	w := doJSON(env.r, http.MethodGet, "/api/rental/rooms"+q, f.memberToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("member rooms: %d %s", w.Code, w.Body.String())
	}
	rooms := env.items(decodeBody(t, w))
	if len(rooms) != 1 || uint(num(rooms[0].(map[string]interface{})["id"])) != f.roomA {
		t.Fatalf("受限成员应只见项目A 的 1 间房，实际 %d 间：%v", len(rooms), rooms)
	}
	w = doJSON(env.r, http.MethodGet, "/api/rental/rooms"+q, env.token, nil)
	if got := len(env.items(decodeBody(t, w))); got != 2 {
		t.Fatalf("管理者应见 2 间房，实际 %d 间", got)
	}

	// 员工
	w = doJSON(env.r, http.MethodGet, "/api/rental/tenants"+q, f.memberToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("member tenants: %d %s", w.Code, w.Body.String())
	}
	tenants := env.items(decodeBody(t, w))
	if len(tenants) != 1 || tenants[0].(map[string]interface{})["name"] != "项目甲员工" {
		t.Fatalf("受限成员应只见项目A 的 1 名员工，实际 %v", tenants)
	}
	w = doJSON(env.r, http.MethodGet, "/api/rental/tenants"+q, env.token, nil)
	if got := len(env.items(decodeBody(t, w))); got != 2 {
		t.Fatalf("管理者应见 2 名员工，实际 %d 名", got)
	}

	// 合同
	w = doJSON(env.r, http.MethodGet, "/api/rental/leases"+q, f.memberToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("member leases: %d %s", w.Code, w.Body.String())
	}
	leases := env.items(decodeBody(t, w))
	if len(leases) != 1 || leases[0].(map[string]interface{})["lease_no"] != "HT-A" {
		t.Fatalf("受限成员应只见项目A 的 1 份合同，实际 %v", leases)
	}
	w = doJSON(env.r, http.MethodGet, "/api/rental/leases"+q, env.token, nil)
	if got := len(env.items(decodeBody(t, w))); got != 2 {
		t.Fatalf("管理者应见 2 份合同，实际 %d 份", got)
	}
}

// TestProjectScopeWriteGuards：越界读写一律拦下；单项目成员新建留空自动归到该项目。
func TestProjectScopeWriteGuards(t *testing.T) {
	f := seedProjectScopeFixture(t)
	env := f.env
	q := "?ledger_id=" + itoa(f.ledgerID)

	// 改别的项目的房间 → 按「不存在」处理（404）
	w := doJSON(env.r, http.MethodPut, "/api/rental/rooms/"+itoa(f.roomB)+q, f.memberToken,
		map[string]interface{}{"room_no": "B-201", "community": "测试小区", "project": "项目B"})
	if w.Code != http.StatusNotFound {
		t.Fatalf("改别项目房间应 404，实际 %d %s", w.Code, w.Body.String())
	}
	// 删别的项目的房间 → 404
	if w := doJSON(env.r, http.MethodDelete, "/api/rental/rooms/"+itoa(f.roomB)+q, f.memberToken, nil); w.Code != http.StatusNotFound {
		t.Fatalf("删别项目房间应 404，实际 %d %s", w.Code, w.Body.String())
	}
	// 新建房间填别的项目 → 403
	w = doJSON(env.r, http.MethodPost, "/api/rental/rooms"+q, f.memberToken,
		map[string]interface{}{"room_no": "C-301", "community": "测试小区", "project": "项目B"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("新建别项目房间应 403，实际 %d %s", w.Code, w.Body.String())
	}
	// 新建房间不填项目 → 自动归到唯一授权的项目A
	w = doJSON(env.r, http.MethodPost, "/api/rental/rooms"+q, f.memberToken,
		map[string]interface{}{"room_no": "C-302", "community": "测试小区"})
	if w.Code != http.StatusOK {
		t.Fatalf("新建本项目房间应成功，实际 %d %s", w.Code, w.Body.String())
	}
	if got := field(t, decodeBody(t, w), "data", "project"); got != "项目A" {
		t.Fatalf("留空项目应自动归到 项目A，实际 %v", got)
	}
	// 往别项目的房间登记员工 → 404
	w = doJSON(env.r, http.MethodPost, "/api/rental/tenants"+q, f.memberToken,
		map[string]interface{}{"name": "新员工", "room_id": f.roomB})
	if w.Code != http.StatusNotFound {
		t.Fatalf("往别项目房间登记员工应 404，实际 %d %s", w.Code, w.Body.String())
	}
	// 新建合同填别的项目 → 403
	w = doJSON(env.r, http.MethodPost, "/api/rental/leases"+q, f.memberToken,
		map[string]interface{}{"lease_no": "HT-X", "project": "项目B"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("新建别项目合同应 403，实际 %d %s", w.Code, w.Body.String())
	}
	// 改别项目的合同 → 404
	w = doJSON(env.r, http.MethodPut, "/api/rental/leases/"+itoa(f.leaseB)+q, f.memberToken,
		map[string]interface{}{"lease_no": "HT-B", "project": "项目B"})
	if w.Code != http.StatusNotFound {
		t.Fatalf("改别项目合同应 404，实际 %d %s", w.Code, w.Body.String())
	}
	// 新建房间绑定别项目的合同 → 400（合同租金等字段会跟着串出权限范围）
	w = doJSON(env.r, http.MethodPost, "/api/rental/rooms"+q, f.memberToken,
		map[string]interface{}{"room_no": "C-303", "community": "测试小区", "project": "项目A", "lease_id": f.leaseB})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("绑定别项目合同应 400，实际 %d %s", w.Code, w.Body.String())
	}
	// 批量导入对受限成员一律拒绝（403），不逐行放过
	w = doJSON(env.r, http.MethodPost, "/api/rental/rooms/import/preview"+q, f.memberToken,
		map[string]interface{}{"rows": []string{}})
	if w.Code != http.StatusForbidden && w.Code != http.StatusBadRequest {
		t.Fatalf("受限成员导入应被拒，实际 %d %s", w.Code, w.Body.String())
	}
}

// TestProjectScopeSummaryCounts：宿舍汇总与按维度拆分只统计授权项目。
func TestProjectScopeSummaryCounts(t *testing.T) {
	f := seedProjectScopeFixture(t)
	env := f.env
	q := "?ledger_id=" + itoa(f.ledgerID)

	w := doJSON(env.r, http.MethodGet, "/api/rental/dorm/summary"+q, f.memberToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("member summary: %d %s", w.Code, w.Body.String())
	}
	data := field(t, decodeBody(t, w), "data").(map[string]interface{})
	if num(data["rooms"]) != 1 || num(data["tenants_active"]) != 1 || num(data["leases"]) != 1 {
		t.Fatalf("受限成员汇总应只含项目A（房间 1 / 在住 1 / 合同 1），实际 %v", data)
	}
	if num(data["monthly_rent"]) != 3000 {
		t.Fatalf("受限成员月租合计应为项目A 合同的 3000，实际 %v", data["monthly_rent"])
	}

	w = doJSON(env.r, http.MethodGet, "/api/rental/dorm/summary"+q+"&group_by=project", f.memberToken, nil)
	data = field(t, decodeBody(t, w), "data").(map[string]interface{})
	groups, _ := data["groups"].([]interface{})
	if len(groups) != 1 || groups[0].(map[string]interface{})["key"] != "项目A" {
		t.Fatalf("受限成员按项目拆分应只有 项目A 一组，实际 %v", data["groups"])
	}

	// 管理者不受限：两间房、两名在住、两份合同。
	w = doJSON(env.r, http.MethodGet, "/api/rental/dorm/summary"+q, env.token, nil)
	data = field(t, decodeBody(t, w), "data").(map[string]interface{})
	if num(data["rooms"]) != 2 || num(data["tenants_active"]) != 2 || num(data["leases"]) != 2 {
		t.Fatalf("管理者汇总应为 2 间房 / 2 在住 / 2 合同，实际 %v", data)
	}
}

// TestProjectScopeMemberAPISavesProjects：授权接口能保存/读取项目白名单，
// 旧客户端只发 perms 时不清掉已有项目限制；项目候选列表对成员只返回自己的范围。
func TestProjectScopeMemberAPISavesProjects(t *testing.T) {
	f := seedProjectScopeFixture(t)
	env := f.env
	ledgerPath := "/api/rental/ledgers/" + itoa(f.ledgerID)

	// 管理者看到台账里出现过的全部项目（去重排序）
	w := doJSON(env.r, http.MethodGet, ledgerPath+"/projects", env.token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("owner projects: %d %s", w.Code, w.Body.String())
	}
	projs, _ := field(t, decodeBody(t, w), "data", "projects").([]interface{})
	if len(projs) != 2 || projs[0] != "项目A" || projs[1] != "项目B" {
		t.Fatalf("项目候选应为 [项目A 项目B]，实际 %v", projs)
	}

	// 受限成员只拿到自己的授权项目
	w = doJSON(env.r, http.MethodGet, ledgerPath+"/projects", f.memberToken, nil)
	projs, _ = field(t, decodeBody(t, w), "data", "projects").([]interface{})
	if len(projs) != 1 || projs[0] != "项目A" {
		t.Fatalf("受限成员的项目列表应只含 项目A，实际 %v", projs)
	}

	// 管理者给成员加授 项目B
	w = doJSON(env.r, http.MethodPut, ledgerPath+"/members/"+itoa(f.memberID), env.token,
		map[string]interface{}{
			"perms":    ModulePerms{ModuleRooms: PermFull, ModuleTenants: PermFull},
			"projects": []string{"项目A", "项目B"},
		})
	if w.Code != http.StatusOK {
		t.Fatalf("save projects: %d %s", w.Code, w.Body.String())
	}
	// 只见成员行
	w = doJSON(env.r, http.MethodGet, ledgerPath+"/members", env.token, nil)
	rows := field(t, decodeBody(t, w), "data", "members").([]interface{})
	found := false
	for _, r := range rows {
		m := r.(map[string]interface{})
		if uint(num(m["user_id"])) == f.memberID {
			found = true
			got, _ := m["projects"].([]interface{})
			if len(got) != 2 {
				t.Fatalf("成员项目应保存为 2 个，实际 %v", m["projects"])
			}
		}
	}
	if !found {
		t.Fatal("成员列表里找不到受限成员")
	}
	// 授权后成员可见两间房
	w = doJSON(env.r, http.MethodGet, "/api/rental/rooms?ledger_id="+itoa(f.ledgerID)+"&page=1&pageSize=50", f.memberToken, nil)
	if got := len(env.items(decodeBody(t, w))); got != 2 {
		t.Fatalf("加授项目B 后成员应见 2 间房，实际 %d 间", got)
	}

	// 旧客户端只发 perms：项目限制保持不变（不会被清空成「看全部」）
	w = doJSON(env.r, http.MethodPut, ledgerPath+"/members/"+itoa(f.memberID), env.token,
		map[string]interface{}{"perms": ModulePerms{ModuleRooms: PermView}})
	if w.Code != http.StatusOK {
		t.Fatalf("legacy perms-only update: %d %s", w.Code, w.Body.String())
	}
	var row LedgerMember
	if err := env.db.Where("org_id = ? AND user_id = ?", f.ledgerID, f.memberID).First(&row).Error; err != nil {
		t.Fatalf("load member: %v", err)
	}
	if got := parseProjectList(row.Projects); len(got) != 2 {
		t.Fatalf("只发 perms 不应清掉项目限制，实际 %v", got)
	}
}
