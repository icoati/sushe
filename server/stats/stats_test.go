package stats

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sync/atomic"
	"testing"

	"smallgo/server/database"
	"smallgo/server/sysconfig"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func setupDB(t *testing.T) *gorm.DB {
	t.Helper()
	dir := t.TempDir()
	db, err := database.InitDB(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("init db: %v", err)
	}
	if err := database.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := sysconfig.InitDefaultConfigs(db); err != nil {
		t.Fatalf("init configs: %v", err)
	}
	t.Cleanup(func() { database.CloseDB(db) })
	return db
}

func TestEndpointEnvOverride(t *testing.T) {
	t.Setenv("STATS_ENDPOINT", "http://127.0.0.1:1/fake")
	if got := Endpoint(); got != "http://127.0.0.1:1/fake" {
		t.Fatalf("Endpoint() = %q, want env override", got)
	}
	os.Unsetenv("STATS_ENDPOINT")
	if got := Endpoint(); got != "https://techfunway.wycto.cn/api/apps.online/refresh" {
		t.Fatalf("Endpoint() default = %q", got)
	}
}

func TestDeviceIDIsHashedAndStable(t *testing.T) {
	dir := t.TempDir()
	a := DeviceID("testapp", dir)
	b := DeviceID("testapp", dir)
	if a != b {
		t.Fatalf("DeviceID not stable: %q vs %q", a, b)
	}
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(a) {
		t.Fatalf("DeviceID = %q, want 32-hex md5", a)
	}
	if DeviceID("otherapp", dir) == a {
		t.Fatalf("different app names must not share device id")
	}
}

func TestPersistentDeviceIDReused(t *testing.T) {
	dir := t.TempDir()
	first := persistentDeviceID(dir)
	if first == "" {
		t.Fatal("persistentDeviceID returned empty")
	}
	if _, err := os.Stat(filepath.Join(dir, "device.id")); err != nil {
		t.Fatalf("device.id not persisted: %v", err)
	}
	if second := persistentDeviceID(dir); second != first {
		t.Fatalf("persistent id changed: %q vs %q", first, second)
	}
}

// 东光宿舍版：统计与赞赏上报已彻底关闭。端点必须恒返回 403，
// 且绝不向外部端点发出任何请求——历史配置 stats_enabled 取什么值都不例外。
func TestDonateSupportDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, legacy := range []string{"", "true", "false"} {
		name := "no legacy config"
		if legacy != "" {
			name = "legacy stats_enabled=" + legacy
		}
		t.Run(name, func(t *testing.T) {
			db := setupDB(t)
			if legacy != "" {
				if err := sysconfig.UpdateConfig(db, "stats_enabled", legacy, 0); err != nil {
					t.Fatalf("seed legacy config: %v", err)
				}
			}
			var calls atomic.Int32
			fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			defer fake.Close()
			t.Setenv("STATS_ENDPOINT", fake.URL)

			Init("testapp", "v1.0.0", "fnos", t.TempDir())
			r := gin.New()
			RegisterRoutes(r.Group("/api"), db)

			resp := httptest.NewRecorder()
			r.ServeHTTP(resp, httptest.NewRequest(http.MethodPost, "/api/donate/support", nil))
			if resp.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403, body = %s", resp.Code, resp.Body.String())
			}
			if calls.Load() != 0 {
				t.Fatalf("upstream calls = %d, want 0（关闭后不得外发）", calls.Load())
			}
		})
	}
}
