package tata

import "testing"

func TestAdminUserStatsRange(t *testing.T) {
	store, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": "admin123"})
	_, uid := registerUser(t, ts, store, "analytics")
	if _, err := store.Exec(t.Context(), `UPDATE app_users SET created_at=now()-interval '1 day' WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}

	stats := listOne(t, ts, admin.access, "/api/admin/v1/users/stats?days=7")
	if stats["updated_at"] == nil || stats["daily_new"] == nil {
		t.Fatalf("stats fields: %#v", stats)
	}
	for _, gone := range []string{"daily_active", "retention", "platform_new", "channel_new"} {
		if _, ok := stats[gone]; ok {
			t.Fatalf("%s should be absent: %#v", gone, stats[gone])
		}
	}
	daily, _ := stats["daily_new"].([]any)
	if len(daily) != 7 {
		t.Fatalf("daily_new length: %d", len(daily))
	}
}
