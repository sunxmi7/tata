package tata

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestAppLaunchFlag(t *testing.T) {
	store, ts := newMergeServer(t)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM app_config WHERE key=$1`, appLaunchedKey)
	})
	if _, err := store.Exec(t.Context(), `DELETE FROM app_config WHERE key=$1`, appLaunchedKey); err != nil {
		t.Fatal(err)
	}

	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	ro := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "readonly", "password": testReadonlyPassword})

	unset := listOne(t, ts, "", "/api/app/v1/launch")
	if unset["launched"] != false {
		t.Fatalf("unset app launch: %#v", unset)
	}
	adminUnset := listOne(t, ts, admin.access, "/api/admin/v1/app-launch")
	if adminUnset["launched"] != false || adminUnset["can_write"] != true {
		t.Fatalf("admin unset: %#v", adminUnset)
	}

	if msg, _ := call(t, ts, ro.access, http.MethodPut, "/api/admin/v1/app-launch", map[string]any{
		"launched": true,
	}); !strings.Contains(msg, "只读") {
		t.Fatalf("readonly launch: %q", msg)
	}
	if msg, _ := call(t, ts, admin.access, http.MethodPut, "/api/admin/v1/app-launch", map[string]any{}); msg != "请设置是否已上线" {
		t.Fatalf("missing launched: %q", msg)
	}

	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/app-launch", map[string]any{
		"launched": true,
	})
	var stored string
	if err := store.QueryRow(t.Context(), `SELECT value FROM app_config WHERE key=$1`, appLaunchedKey).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "true" {
		t.Fatalf("stored: %q", stored)
	}
	got := listOne(t, ts, "", "/api/app/v1/launch")
	if got["launched"] != true {
		t.Fatalf("app launched: %#v", got)
	}

	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/app-launch", map[string]any{
		"launched": false,
	})
	cleared := listOne(t, ts, "", "/api/app/v1/launch")
	if cleared["launched"] != false {
		t.Fatalf("app unlaunched: %#v", cleared)
	}
}
