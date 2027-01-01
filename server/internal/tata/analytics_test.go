package tata

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestAdminUserStatsRange(t *testing.T) {
	store, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	_, uid := registerUser(t, ts, store, "analytics")
	if _, err := store.Exec(t.Context(), `UPDATE app_users SET created_at=now()-interval '1 day' WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}

	stats := listOne(t, ts, admin.access, "/api/admin/v1/users/stats?days=7")
	if stats["updated_at"] == nil || stats["daily_new"] == nil {
		t.Fatalf("stats fields: %#v", stats)
	}
	for _, gone := range []string{"daily_active", "retention", "channel_new"} {
		if _, ok := stats[gone]; ok {
			t.Fatalf("%s should be absent: %#v", gone, stats[gone])
		}
	}
	daily, _ := stats["daily_new"].([]any)
	if len(daily) != 7 {
		t.Fatalf("daily_new length: %d", len(daily))
	}
	platform, _ := stats["platform_new"].(map[string]any)
	if platform == nil {
		t.Fatal("missing platform_new")
	}
	got := int(platform["ios"].(float64) + platform["android"].(float64) + platform["unknown"].(float64))
	if got != sumStatCounts(daily) {
		t.Fatalf("platform_new %v sum %d daily %d", platform, got, sumStatCounts(daily))
	}
}

func TestCaptureRegisterPlatformOnce(t *testing.T) {
	store, ts := newMergeServer(t)
	email := fmt.Sprintf("plat-%d@tata.local", time.Now().UnixNano())
	code := sendEmailCode(t, ts, "", email, "login")
	data := create(t, ts, "", "/api/app/v1/auth/login", map[string]string{
		"email": email, "code": code, "platform": "iPhone",
	})
	uid := asID(data["id"])
	var platform string
	if err := store.QueryRow(t.Context(), `SELECT register_platform FROM app_users WHERE id=$1`, uid).Scan(&platform); err != nil {
		t.Fatal(err)
	}
	if platform != "ios" {
		t.Fatalf("platform %q", platform)
	}
	rawApp, _ := liveTestApps.Load(ts.URL)
	if err := rawApp.(*App).kv().Set("tata:mail:code:login:"+email, "654321", emailCodeTTL); err != nil {
		t.Fatal(err)
	}
	create(t, ts, "", "/api/app/v1/auth/login", map[string]string{
		"email": email, "code": "654321", "platform": "android",
	})
	if err := store.QueryRow(t.Context(), `SELECT register_platform FROM app_users WHERE id=$1`, uid).Scan(&platform); err != nil {
		t.Fatal(err)
	}
	if platform != "ios" {
		t.Fatalf("overwritten %q", platform)
	}

	email2 := fmt.Sprintf("plat2-%d@tata.local", time.Now().UnixNano())
	code = sendEmailCode(t, ts, "", email2, "login")
	msg, raw := doCallExtra(t, ts, "", http.MethodPost, "/api/app/v1/auth/login", map[string]string{
		"email": email2, "code": code,
	}, map[string]string{"X-Platform": "android"})
	if msg != "" {
		t.Fatal(msg)
	}
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	uid2 := asID(env.Data["id"])
	if err := store.QueryRow(t.Context(), `SELECT register_platform FROM app_users WHERE id=$1`, uid2).Scan(&platform); err != nil {
		t.Fatal(err)
	}
	if platform != "android" {
		t.Fatalf("header platform %q", platform)
	}
}
