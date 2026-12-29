package tata

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAdminRestoreCancelledAccount(t *testing.T) {
	store, app, ts := newMergeApp(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	ro := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "readonly", "password": testReadonlyPassword})

	email := uniqueEmail("restore")
	device := fmt.Sprintf("device-restore-%d", time.Now().UnixNano())
	otp := sendEmailCode(t, ts, "", email, "login")
	session := create(t, ts, "", "/api/app/v1/auth/login", map[string]any{"email": email, "code": otp, "device_id": device})
	token, _ := session["accessToken"].(string)
	uid := asID(session["id"])
	if token == "" || uid == 0 {
		t.Fatalf("login: %#v", session)
	}
	must(t, ts, token, http.MethodPost, "/api/app/v1/auth/cancel", map[string]any{})

	path := fmt.Sprintf("/api/admin/v1/users/%d/restore", uid)
	if msg, _ := call(t, ts, ro.access, http.MethodPost, path, map[string]any{}); msg != "只读账号不能修改" {
		t.Fatalf("readonly: %s", msg)
	}

	if _, err := store.Exec(t.Context(), `UPDATE app_users SET cancelled_at=NULL WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	_ = app.KV.Del("tata:mail:cd:login:" + strings.ToLower(email))
	otp = sendEmailCode(t, ts, "", email, "login")
	if msg, _ := call(t, ts, "", http.MethodPost, "/api/app/v1/auth/login", map[string]any{"email": email, "code": otp}); msg != "该邮箱已注销，不能重复注册" {
		t.Fatalf("still blocked after clearing cancelled_at: %s", msg)
	}

	otherEmail := email
	if _, err := store.Exec(t.Context(), `INSERT INTO app_users(email) VALUES ($1)`, otherEmail); err != nil {
		t.Fatal(err)
	}
	if msg, _ := call(t, ts, admin.access, http.MethodPost, path, map[string]any{}); msg != "该邮箱已被其他账号使用" {
		t.Fatalf("occupied: %s", msg)
	}
	if _, err := store.Exec(t.Context(), `DELETE FROM app_users WHERE lower(email)=lower($1) AND id<>$2`, otherEmail, uid); err != nil {
		t.Fatal(err)
	}

	restored := create(t, ts, admin.access, path, map[string]any{})
	if asID(restored["id"]) != uid || restored["email"] != email {
		t.Fatalf("restore payload: %#v", restored)
	}

	var bound string
	var cancelled bool
	if err := store.QueryRow(t.Context(), `SELECT COALESCE(email,''), cancelled_at IS NOT NULL FROM app_users WHERE id=$1`, uid).Scan(&bound, &cancelled); err != nil {
		t.Fatal(err)
	}
	if bound != email || cancelled {
		t.Fatalf("user after restore email=%q cancelled=%v", bound, cancelled)
	}
	var claims int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM identity_claims WHERE kind='email' AND value=$1`, strings.ToLower(email)).Scan(&claims); err != nil {
		t.Fatal(err)
	}
	if claims != 0 {
		t.Fatalf("email claim left: %d", claims)
	}
	var devices int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM identity_claims WHERE kind='device' AND value=$1`, strings.ToLower(device)).Scan(&devices); err != nil {
		t.Fatal(err)
	}
	if devices != 1 {
		t.Fatalf("device claim: %d", devices)
	}

	_ = app.KV.Del("tata:mail:cd:login:" + strings.ToLower(email))
	otp = sendEmailCode(t, ts, "", email, "login")
	again := create(t, ts, "", "/api/app/v1/auth/login", map[string]any{"email": email, "code": otp})
	if asID(again["id"]) != uid {
		t.Fatalf("login after restore: %#v", again)
	}
	if msg, _ := call(t, ts, admin.access, http.MethodPost, path, map[string]any{}); msg != "账号未注销" {
		t.Fatalf("second restore: %s", msg)
	}

	var lostID int64
	if err := store.QueryRow(t.Context(), `INSERT INTO app_users(cancelled_at) VALUES (now()) RETURNING id`).Scan(&lostID); err != nil {
		t.Fatal(err)
	}
	if msg, _ := call(t, ts, admin.access, http.MethodPost, fmt.Sprintf("/api/admin/v1/users/%d/restore", lostID), map[string]any{}); msg != "找不到注销前的登录身份，不能恢复" {
		t.Fatalf("missing audit: %s", msg)
	}
}
