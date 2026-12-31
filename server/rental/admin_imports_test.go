package rental

import (
	"net/http"
	"strings"
	"testing"

	"smallgo/server/database"
)

// TestAdminImportTemplates 模板下载：项目模板与用户模板都能正常返回 xlsx。
func TestAdminImportTemplates(t *testing.T) {
	env := setupEnv(t)
	for _, path := range []string{
		"/api/rental/projects/import/template?ledger_id=" + itoa(env.personalLedger),
		"/api/users/import/template",
	} {
		w := env.do(http.MethodGet, path, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, w.Code, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "spreadsheetml") {
			t.Fatalf("GET %s content-type = %q, want xlsx", path, ct)
		}
	}
}

// TestProjectBatchImport 项目批量导入：新建、更新并同步房源、重复行与缺少项目名报错。
func TestProjectBatchImport(t *testing.T) {
	env := setupEnv(t)
	q := "?ledger_id=" + itoa(env.personalLedger)

	// 先放一间房源，验证导入更新项目时公司/区域会同步到名下房源。
	room := Room{LedgerID: env.personalLedger, RoomNo: "IMP-01", Project: "联通项目", Branch: "旧公司", Region: "旧区域"}
	if err := env.db.Create(&room).Error; err != nil {
		t.Fatalf("seed room: %v", err)
	}

	csv := "项目名称,公司,区域\n" +
		"联通项目,东光股份,华北一区\n" +
		"新建项目,易食客,雄安容东\n" +
		",空名公司,空名区\n" +
		"联通项目,重复公司,重复区\n"
	w := uploadCSVBytes(t, env, "/api/rental/projects/import"+q, []byte(csv))
	if w.Code != http.StatusOK {
		t.Fatalf("import projects: %d %s", w.Code, w.Body.String())
	}
	data := field(t, decodeBody(t, w), "data").(map[string]interface{})
	if num(data["created"]) != 1 || num(data["updated"]) != 1 || num(data["failed"]) != 2 {
		t.Fatalf("summary = %v, want created=1 updated=1 failed=2", data)
	}

	var p Project
	if err := env.db.Where("org_id = ? AND name = ?", env.personalLedger, "联通项目").First(&p).Error; err != nil {
		t.Fatalf("project not updated: %v", err)
	}
	if p.Branch != "东光股份" || p.Region != "华北一区" {
		t.Fatalf("project meta = %s/%s, want 东光股份/华北一区", p.Branch, p.Region)
	}
	var updated Room
	if err := env.db.First(&updated, room.ID).Error; err != nil {
		t.Fatalf("reload room: %v", err)
	}
	if updated.Branch != "东光股份" || updated.Region != "华北一区" {
		t.Fatalf("room meta not synced: %s/%s", updated.Branch, updated.Region)
	}

	// 再次导入同一项目且公司/区域不变 → 计入「未变」，不重复改库
	w = uploadCSVBytes(t, env, "/api/rental/projects/import"+q, []byte("项目名称,公司,区域\n联通项目,东光股份,华北一区\n"))
	if w.Code != http.StatusOK {
		t.Fatalf("re-import: %d %s", w.Code, w.Body.String())
	}
	data = field(t, decodeBody(t, w), "data").(map[string]interface{})
	if num(data["skipped"]) != 1 || num(data["updated"]) != 0 {
		t.Fatalf("re-import summary = %v, want skipped=1", data)
	}
}

// TestUserBatchImport 用户批量导入：创建普通账号、支持显示名/手机号、重名报错。
func TestUserBatchImport(t *testing.T) {
	env := setupEnv(t)
	csv := "用户名,密码,显示名,手机号\n" +
		"imp-user-1,secret123,导入用户,13800000001\n" +
		"imp-user-1,secret123,重复用户,\n" +
		"imp-user-2,123,密码太短,\n"
	w := uploadCSVBytes(t, env, "/api/users/import", []byte(csv))
	if w.Code != http.StatusOK {
		t.Fatalf("import users: %d %s", w.Code, w.Body.String())
	}
	data := field(t, decodeBody(t, w), "data").(map[string]interface{})
	if num(data["created"]) != 1 || num(data["failed"]) != 2 {
		t.Fatalf("summary = %v, want created=1 failed=2", data)
	}

	var u database.User
	if err := env.db.Where("username = ?", "imp-user-1").First(&u).Error; err != nil {
		t.Fatalf("user not created: %v", err)
	}
	if u.Role != "user" || u.Status != 1 || u.DisplayName != "导入用户" || u.Phone != "13800000001" {
		t.Fatalf("created user = role %s status %d display %q phone %q", u.Role, u.Status, u.DisplayName, u.Phone)
	}
}
