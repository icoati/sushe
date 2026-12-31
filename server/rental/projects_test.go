package rental

import (
	"fmt"
	"net/http"
	"testing"
)

// TestProjectsMaintenance 项目维护：历史房源项目自动补建字典、新增/同名拒绝、
// 修改项目同步更新名下房源的项目名与公司/区域、有房源时拒绝删除。
func TestProjectsMaintenance(t *testing.T) {
	env := setupEnv(t)

	// 先在房源里留下一个历史项目（模拟导入/旧数据）。
	w := env.do(http.MethodPost, "/api/rental/rooms", map[string]interface{}{
		"room_no": "L-01", "project": "亚运村宾馆", "branch": "东光股份", "region": "华北一区",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("seed room: %d %s", w.Code, w.Body.String())
	}
	roomID := uint(field(t, decodeBody(t, w), "data", "id").(float64))

	// 列表自动把历史项目补建进字典，并带房源数。
	w = env.do(http.MethodGet, "/api/rental/projects", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list projects: %d %s", w.Code, w.Body.String())
	}
	data := field(t, decodeBody(t, w), "data").([]interface{})
	if len(data) != 1 {
		t.Fatalf("seeded projects = %d, want 1", len(data))
	}
	first := data[0].(map[string]interface{})
	if first["name"] != "亚运村宾馆" || first["branch"] != "东光股份" || first["region"] != "华北一区" || num(first["room_count"]) != 1 {
		t.Fatalf("seeded project = %+v", first)
	}
	pid := uint(num(first["id"]))

	// 新增项目：重名拒绝、正常创建成功。
	w = env.do(http.MethodPost, "/api/rental/projects", map[string]interface{}{"name": "亚运村宾馆"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("duplicate project = %d, want 400", w.Code)
	}
	w = env.do(http.MethodPost, "/api/rental/projects", map[string]interface{}{
		"name": "北京联通大厦", "branch": "东光股份", "region": "总部直管",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create project: %d %s", w.Code, w.Body.String())
	}

	// 修改项目：改名 + 改公司/区域，名下房源同步更新。
	w = env.do(http.MethodPut, fmt.Sprintf("/api/rental/projects/%d", pid), map[string]interface{}{
		"name": "亚运村宾馆A", "branch": "易食客", "region": "餐饮",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("update project: %d %s", w.Code, w.Body.String())
	}
	var room Room
	if err := env.db.First(&room, roomID).Error; err != nil {
		t.Fatal(err)
	}
	if room.Project != "亚运村宾馆A" || room.Branch != "易食客" || room.Region != "餐饮" {
		t.Fatalf("room not synced after project update: %+v", room)
	}

	// 有房源在用的项目禁止删除。
	w = env.do(http.MethodDelete, fmt.Sprintf("/api/rental/projects/%d", pid), nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("delete used project = %d, want 400", w.Code)
	}

	// 把房源移走后即可删除。
	if err := env.db.Model(&Room{}).Where("id = ?", roomID).Update("project", "北京联通大厦").Error; err != nil {
		t.Fatal(err)
	}
	w = env.do(http.MethodDelete, fmt.Sprintf("/api/rental/projects/%d", pid), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("delete unused project: %d %s", w.Code, w.Body.String())
	}
}

// TestProjectMemberBinding 项目维护里直接绑定成员并设置管理/编辑/只读权限：
// 写入 user_orgs 项目白名单 + 账号模块权限，与用户管理的业务权限同一份数据；
// 项目改名会同步白名单，解除最后一个项目绑定会清空权限（避免「空=全部项目」）。
func TestProjectMemberBinding(t *testing.T) {
	env := setupEnv(t)

	w := env.do(http.MethodPost, "/api/rental/projects", map[string]interface{}{
		"name": "亚运村宾馆", "branch": "东光股份", "region": "华北一区",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create project: %d %s", w.Code, w.Body.String())
	}
	pid := uint(field(t, decodeBody(t, w), "data", "id").(float64))

	// 注册一个普通账号用于绑定
	w = doJSON(env.r, http.MethodPost, "/api/auth/register", "", map[string]interface{}{
		"username": "pm-staff", "password": "secret123",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("register: %d %s", w.Code, w.Body.String())
	}
	uid := uint(field(t, decodeBody(t, w), "data", "user", "id").(float64))
	if _, err := ensurePersonalLedger(env.db, uid); err != nil { // 注册钩子已建，幂等
		t.Fatal(err)
	}

	// 候选账号 & 可管理标记（台账 owner）
	w = env.do(http.MethodGet, "/api/rental/projects/member-options", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("member options: %d %s", w.Code, w.Body.String())
	}
	if field(t, decodeBody(t, w), "data", "can_manage") != true {
		t.Fatal("owner should be able to manage project members")
	}

	// 绑定为「编辑」
	w = env.do(http.MethodPut, fmt.Sprintf("/api/rental/projects/%d/members/%d", pid, uid),
		map[string]interface{}{"level": "edit"})
	if w.Code != http.StatusOK {
		t.Fatalf("bind edit: %d %s", w.Code, w.Body.String())
	}
	ledgerID := memberLedgerOf(t, env, uid)
	m := memberOf(env.db, uid, ledgerID)
	if m == nil {
		t.Fatal("member row not created")
	}
	if got := parseProjectList(m.Projects); len(got) != 1 || got[0] != "亚运村宾馆" {
		t.Fatalf("member projects = %v", got)
	}
	if p := m.LedgerPerms(); p[ModuleRooms] != PermEdit || p[ModuleTenants] != PermEdit || p[ModuleAnalytics] != PermView {
		t.Fatalf("member perms = %v, want edit/edit/view", p)
	}

	// 项目列表里能看到绑定成员与级别
	w = env.do(http.MethodGet, "/api/rental/projects", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	rows := field(t, decodeBody(t, w), "data").([]interface{})
	var members []interface{}
	for _, row := range rows {
		rm := row.(map[string]interface{})
		if uint(num(rm["id"])) == pid {
			members = rm["members"].([]interface{})
		}
	}
	if len(members) != 1 || members[0].(map[string]interface{})["username"] != "pm-staff" ||
		members[0].(map[string]interface{})["level"] != "edit" {
		t.Fatalf("project members = %v", members)
	}

	// 调整级别为「管理」：模块权限变 full
	w = env.do(http.MethodPut, fmt.Sprintf("/api/rental/projects/%d/members/%d", pid, uid),
		map[string]interface{}{"level": "manage"})
	if w.Code != http.StatusOK {
		t.Fatalf("bind manage: %d %s", w.Code, w.Body.String())
	}
	m = memberOf(env.db, uid, ledgerID)
	if m.LedgerPerms()[ModuleRooms] != PermFull || m.LedgerPerms()[ModuleTenants] != PermFull {
		t.Fatalf("manage perms = %v", m.LedgerPerms())
	}

	// 项目改名：成员白名单同步改名
	w = env.do(http.MethodPut, fmt.Sprintf("/api/rental/projects/%d", pid), map[string]interface{}{
		"name": "亚运村宾馆A", "branch": "东光股份", "region": "华北一区",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	m = memberOf(env.db, uid, ledgerID)
	if got := parseProjectList(m.Projects); len(got) != 1 || got[0] != "亚运村宾馆A" {
		t.Fatalf("projects after rename = %v", got)
	}

	// 解除绑定：白名单空、权限清空
	w = env.do(http.MethodDelete, fmt.Sprintf("/api/rental/projects/%d/members/%d", pid, uid), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("unbind: %d %s", w.Code, w.Body.String())
	}
	m = memberOf(env.db, uid, ledgerID)
	if len(parseProjectList(m.Projects)) != 0 || len(m.LedgerPerms()) != 0 {
		t.Fatalf("after unbind projects=%q perms=%v, want empty", m.Projects, m.LedgerPerms())
	}
}

// memberLedgerOf 取测试里绑定的目标台账（owner 的个人台账，未带 ledger_id 时写接口的回落台账）。
func memberLedgerOf(t *testing.T, env *testEnv, uid uint) uint {
	t.Helper()
	var lm LedgerMember
	if err := env.db.Where("user_id = ? AND role <> ?", uid, MemberRoleOwner).First(&lm).Error; err == nil {
		return lm.LedgerID
	}
	return env.personalLedger
}

// TestProjectsSuperAdminOnly 项目维护（增删改项目、绑定项目成员）仅超级管理员可操作；
// 普通账号仍可读项目列表（房源表单的项目下拉需要），但看不到负责成员信息。
func TestProjectsSuperAdminOnly(t *testing.T) {
	env := setupEnv(t)

	w := doJSON(env.r, http.MethodPost, "/api/auth/register", "", map[string]interface{}{
		"username": "project-plain", "password": "secret123",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("register: %d %s", w.Code, w.Body.String())
	}
	plainToken := field(t, decodeBody(t, w), "data", "token").(string)

	// 普通账号读项目列表：允许（房源下拉用），但成员信息为空
	w = doJSON(env.r, http.MethodGet, "/api/rental/projects", plainToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("plain list: %d %s", w.Code, w.Body.String())
	}
	for _, row := range field(t, decodeBody(t, w), "data").([]interface{}) {
		if ms, ok := row.(map[string]interface{})["members"].([]interface{}); !ok || len(ms) != 0 {
			t.Fatalf("plain user should not see project members: %v", row)
		}
	}

	// 普通账号不能新增/修改/删除项目，也不能访问成员绑定接口
	for _, tc := range []struct {
		method string
		path   string
		body   interface{}
	}{
		{http.MethodPost, "/api/rental/projects", map[string]interface{}{"name": "越权项目"}},
		{http.MethodPut, "/api/rental/projects/1", map[string]interface{}{"name": "越权改名"}},
		{http.MethodDelete, "/api/rental/projects/1", nil},
		{http.MethodGet, "/api/rental/projects/member-options", nil},
		{http.MethodPut, "/api/rental/projects/1/members/1", map[string]interface{}{"level": "edit"}},
	} {
		w = doJSON(env.r, tc.method, tc.path, plainToken, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("plain %s %s = %d, want 403 (%s)", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// 超级管理员可以新增项目并查看成员选项
	w = env.do(http.MethodPost, "/api/rental/projects", map[string]interface{}{
		"name": "超管项目", "branch": "东光股份", "region": "华北一区",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("super create: %d %s", w.Code, w.Body.String())
	}
	w = env.do(http.MethodGet, "/api/rental/projects/member-options", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("super member options: %d %s", w.Code, w.Body.String())
	}
}
