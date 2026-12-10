package tata

import (
	"net/http"
	"testing"
)

func TestAdminAnalyticsAndOrigin(t *testing.T) {
	store, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": "admin123"})
	token, uid := registerUser(t, ts, store, "analytics")
	if _, err := store.Exec(t.Context(), `UPDATE app_users SET register_platform='ios', register_channel='douyin', created_at=now()-interval '1 day' WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO readings(user_id, type, question, status, created_at, updated_at)
		VALUES ($1,'normal','留存','COMPLETED', now(), now())`, uid); err != nil {
		t.Fatal(err)
	}
	must(t, ts, token, http.MethodPost, "/api/app/v1/analytics", map[string]any{
		"events": []map[string]string{
			{"name": "view", "page": "home", "target": "daily"},
			{"name": "click", "page": "explore", "target": "yes_or_no"},
			{"name": "view", "page": "banner", "target": "1"},
		},
	})

	stats := listOne(t, ts, admin.access, "/api/admin/v1/users/stats?days=7")
	if stats["updated_at"] == nil || stats["daily_active"] == nil || stats["retention"] == nil {
		t.Fatalf("stats fields: %#v", stats)
	}
	if statCount(t, stats, "platform_new", "iOS") < 1 {
		t.Fatalf("platform: %#v", stats["platform_new"])
	}
	if statCount(t, stats, "channel_new", "抖音") < 1 {
		t.Fatalf("channel: %#v", stats["channel_new"])
	}

	report := listOne(t, ts, admin.access, "/api/admin/v1/analytics?days=7")
	entries, _ := report["entries"].([]any)
	if len(entries) < 2 {
		t.Fatalf("entries: %#v", report["entries"])
	}
	foundHome := false
	for _, raw := range entries {
		row, _ := raw.(map[string]any)
		if row["page"] == "home" && row["views"].(float64) >= 1 && row["bounce_users"].(float64) >= 1 {
			foundHome = true
		}
	}
	if !foundHome {
		t.Fatalf("home bounce: %#v", report["entries"])
	}
}
