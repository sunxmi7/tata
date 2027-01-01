package tata

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestAppContactWechatQR(t *testing.T) {
	store, ts := newMergeServer(t)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM app_config WHERE key=$1`, contactWechatQRKey)
	})
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	ro := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "readonly", "password": testReadonlyPassword})

	empty := listOne(t, ts, "", "/api/app/v1/contact")
	if empty["wechat_qr_url"] != nil {
		t.Fatalf("unset qr: %#v", empty)
	}

	const qrPath = "/uploads/misc/0123456789abcdef0123456789abcdef.png"
	if msg, _ := call(t, ts, ro.access, http.MethodPut, "/api/admin/v1/copy/contact", map[string]any{
		"wechat_qr_url": qrPath,
	}); !strings.Contains(msg, "只读") {
		t.Fatalf("readonly contact: %q", msg)
	}

	if msg, _ := call(t, ts, admin.access, http.MethodPut, "/api/admin/v1/copy/contact", map[string]any{
		"wechat_qr_url": "javascript:alert(1)",
	}); msg != "图片地址不正确" {
		t.Fatalf("bad qr: %q", msg)
	}

	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/copy/contact", map[string]any{
		"wechat_qr_url": absAsset(ts, qrPath),
	})
	var stored string
	if err := store.QueryRow(t.Context(), `SELECT value FROM app_config WHERE key=$1`, contactWechatQRKey).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != qrPath {
		t.Fatalf("stored path: %q", stored)
	}
	saved := listOne(t, ts, admin.access, "/api/admin/v1/copy/contact")
	if saved["wechat_qr_url"] != absAsset(ts, qrPath) {
		t.Fatalf("admin qr: %#v", saved)
	}
	got := listOne(t, ts, "", "/api/app/v1/contact")
	if got["wechat_qr_url"] != absAsset(ts, qrPath) {
		t.Fatalf("app qr: %#v", got)
	}

	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/copy/contact", map[string]any{
		"wechat_qr_url": "",
	})
	cleared := listOne(t, ts, "", "/api/app/v1/contact")
	if cleared["wechat_qr_url"] != nil {
		t.Fatalf("cleared qr: %#v", cleared)
	}
}
