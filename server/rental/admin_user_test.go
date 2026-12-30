// admin_user_test.go — 管理员直接新增账号（2026-12-30 用户需求）。
package rental

import (
	"net/http"
	"testing"
)

// TestAdminCreateUserDirectly 管理员用「用户名 + 密码」直接建号：
//   - 建出来的账号立即可登录（跳过注册审核），角色为普通用户、状态启用；
//   - 自动建好个人台账（注册钩子生效）；
//   - 重名 409、密码过短 400；非管理员 403。
func TestAdminCreateUserDirectly(t *testing.T) {
	env := setupEnv(t)

	w := doJSON(env.r, http.MethodPost, "/api/users", env.token, map[string]interface{}{
		"username": "dormmgr01", "password": "pass123456", "phone": "13800001111",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create user: %d %s", w.Code, w.Body.String())
	}
	data := field(t, decodeBody(t, w), "data").(map[string]interface{})
	if data["username"] != "dormmgr01" || data["role"] != "user" || num(data["status"]) != 1 {
		t.Fatalf("创建结果不对：%v", data)
	}

	// 新账号可直接登录
	w = doJSON(env.r, http.MethodPost, "/api/auth/login", "", map[string]interface{}{
		"username": "dormmgr01", "password": "pass123456",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("新账号登录失败: %d %s", w.Code, w.Body.String())
	}
	newToken := field(t, decodeBody(t, w), "data", "token").(string)

	// 自动建了个人台账
	w = doJSON(env.r, http.MethodGet, "/api/rental/ledgers/mine", newToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("ledgers/mine: %d %s", w.Code, w.Body.String())
	}
	if ledgers, _ := field(t, decodeBody(t, w), "data").([]interface{}); len(ledgers) != 1 {
		t.Fatalf("新账号应有 1 个个人台账，实际 %v", ledgers)
	}

	// 重名 → 409
	w = doJSON(env.r, http.MethodPost, "/api/users", env.token, map[string]interface{}{
		"username": "dormmgr01", "password": "pass123456",
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("重名应 409，实际 %d %s", w.Code, w.Body.String())
	}
	// 密码过短 → 400
	w = doJSON(env.r, http.MethodPost, "/api/users", env.token, map[string]interface{}{
		"username": "dormmgr02", "password": "123",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("密码过短应 400，实际 %d %s", w.Code, w.Body.String())
	}
	// 用户名为空 → 400
	w = doJSON(env.r, http.MethodPost, "/api/users", env.token, map[string]interface{}{
		"username": "  ", "password": "pass123456",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("用户名为空应 400，实际 %d %s", w.Code, w.Body.String())
	}

	// 非管理员（普通用户账号）不能调这个接口
	_, userToken := mkUser(t, env, "plainuser", UserStatusActive)
	w = doJSON(env.r, http.MethodPost, "/api/users", userToken, map[string]interface{}{
		"username": "dormmgr03", "password": "pass123456",
	})
	if w.Code == http.StatusOK {
		t.Fatalf("普通用户不应能新增账号，实际 200：%s", w.Body.String())
	}
}
