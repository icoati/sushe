package rental

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
)

// TestSingleLedgerMode 公司宿舍单台账口径：
//   - /rental/ledgers/mine 只返回唯一默认台账（隐藏个人台账与邀请）；
//   - 新账号自动成为默认台账正式成员，默认无权限，由管理员授权；
//   - 业务请求即使带旧 personal ledger id，也一律落到默认台账；
//   - 管理员可直接给成员授权，无需台账 owner 亲自操作（此处 owner 即管理员，
//     另测委派管理员在用户管理里授权的场景）。
func TestSingleLedgerMode(t *testing.T) {
	env := setupEnv(t)
	restore := SetSingleLedgerMode(true)
	t.Cleanup(restore)

	// 默认台账在首次调用时自动创建，管理者为首个管理员。
	w := env.do(http.MethodGet, "/api/rental/ledgers/mine", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("mine: %d %s", w.Code, w.Body.String())
	}
	var mine struct {
		Code int `json:"code"`
		Data []struct {
			ID   uint   `json:"id"`
			Name string `json:"name"`
			Role string `json:"role"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &mine); err != nil {
		t.Fatal(err)
	}
	if len(mine.Data) != 1 || mine.Data[0].Name != DefaultLedgerName || mine.Data[0].Role != MemberRoleOwner {
		t.Fatalf("mine = %+v, want 1 default ledger owned by admin", mine.Data)
	}
	defaultID := mine.Data[0].ID

	// 注册第二个账号：自动加入默认台账（active、无权限）。
	w = doJSON(env.r, http.MethodPost, "/api/auth/register", "", map[string]interface{}{
		"username": "dorm-staff", "password": "secret123",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("register staff: %d %s", w.Code, w.Body.String())
	}
	staffID := uint(field(t, decodeBody(t, w), "data", "user", "id").(float64))
	m := memberOf(env.db, staffID, defaultID)
	if m == nil || m.Status != MemberStatusActive || m.Role != MemberRoleMember {
		t.Fatalf("staff default membership = %+v, want active member", m)
	}
	if len(m.LedgerPerms()) != 0 {
		t.Fatalf("new member should have no perms until granted, got %v", m.LedgerPerms())
	}

	// 管理员直接授权（无需接受邀请）。
	perms := map[string]interface{}{"perms": map[string]string{"rooms": "edit", "tenants": "view"}, "projects": []string{"亚运村宾馆"}}
	w = env.do(http.MethodPut, "/api/rental/ledgers/"+strconv.FormatUint(uint64(defaultID), 10)+"/members/"+strconv.FormatUint(uint64(staffID), 10), perms)
	if w.Code != http.StatusOK {
		t.Fatalf("set perms: %d %s", w.Code, w.Body.String())
	}
	m = memberOf(env.db, staffID, defaultID)
	if m == nil || m.LedgerPerms()["rooms"] != PermEdit {
		t.Fatalf("perms not saved: %+v", m)
	}

	// 员工登录后，即使请求带自己的个人台账 id，也强制落在默认台账。
	w = doJSON(env.r, http.MethodPost, "/api/auth/login", "", map[string]interface{}{
		"username": "dorm-staff", "password": "secret123",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("login staff: %d %s", w.Code, w.Body.String())
	}
	token := field(t, decodeBody(t, w), "data", "token").(string)
	personal := personalLedgerOf(env.db, staffID)
	if personal == nil {
		t.Fatal("staff should still have personal ledger row (hidden in single mode)")
	}
	w = doJSON(env.r, http.MethodPost, "/api/rental/rooms?ledger_id="+strconv.FormatUint(uint64(personal.ID), 10), token, map[string]interface{}{
		"room_no": "SINGLE-01", "project": "亚运村宾馆",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create room with stale personal ledger id: %d %s", w.Code, w.Body.String())
	}
	var room Room
	if err := env.db.Where("room_no = ?", "SINGLE-01").First(&room).Error; err != nil {
		t.Fatalf("room not found: %v", err)
	}
	if room.LedgerID != defaultID {
		t.Fatalf("room org_id = %d, want default ledger %d", room.LedgerID, defaultID)
	}
}
