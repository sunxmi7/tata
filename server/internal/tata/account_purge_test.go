package tata

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAdminPurgeUserRemovesDataAndFreesIdentity(t *testing.T) {
	store, app, ts := newMergeApp(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	ro := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "readonly", "password": testReadonlyPassword})

	email := uniqueEmail("purge")
	otp := sendEmailCode(t, ts, "", email, "login")
	session := create(t, ts, "", "/api/app/v1/auth/login", map[string]any{"email": email, "code": otp, "device_id": "device-purge-1"})
	token, _ := session["accessToken"].(string)
	uid := asID(session["id"])
	if token == "" || uid == 0 {
		t.Fatalf("login: %#v", session)
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO readings(user_id, type, question, status) VALUES ($1,'normal','删除前','QUESTION_CREATED')`, uid); err != nil {
		t.Fatal(err)
	}
	must(t, ts, token, http.MethodPost, "/api/app/v1/auth/cancel", map[string]any{})

	path := "/api/admin/v1/users/" + fmtID(uid)
	if msg, _ := call(t, ts, ro.access, http.MethodDelete, path, nil); msg != "只读账号不能修改" {
		t.Fatalf("readonly: %s", msg)
	}
	msg, raw := call(t, ts, admin.access, http.MethodDelete, path, nil)
	if msg != "" {
		t.Fatal(msg)
	}
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if asID(env.Data["id"]) != uid {
		t.Fatalf("purge payload: %#v", env.Data)
	}

	var users, readings, claims int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM app_users WHERE id=$1`, uid).Scan(&users); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM readings WHERE user_id=$1`, uid).Scan(&readings); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM identity_claims WHERE kind='email' AND value=$1`, strings.ToLower(email)).Scan(&claims); err != nil {
		t.Fatal(err)
	}
	if users != 0 || readings != 0 || claims != 0 {
		t.Fatalf("left users=%d readings=%d claims=%d", users, readings, claims)
	}
	var devices int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM identity_claims WHERE kind='device' AND value='device-purge-1'`).Scan(&devices); err != nil {
		t.Fatal(err)
	}
	if devices != 1 {
		t.Fatalf("device claim: %d", devices)
	}

	_ = app.KV.Del("tata:mail:cd:login:" + strings.ToLower(email))
	otp = sendEmailCode(t, ts, "", email, "login")
	again := create(t, ts, "", "/api/app/v1/auth/login", map[string]any{"email": email, "code": otp})
	if asID(again["id"]) == 0 || asID(again["id"]) == uid {
		t.Fatalf("re-register: %#v", again)
	}

	var parent, child int64
	if err := store.QueryRow(t.Context(), `INSERT INTO app_users(name, email) VALUES ('父账号',$1) RETURNING id`, uniqueEmail("purge-parent")).Scan(&parent); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `INSERT INTO app_users(name, email, merged_into) VALUES ('子账号',$1,$2) RETURNING id`, uniqueEmail("purge-child"), parent).Scan(&child); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO readings(user_id, type, question, status) VALUES ($1,'normal','子账号占卜','QUESTION_CREATED')`, child); err != nil {
		t.Fatal(err)
	}
	must(t, ts, admin.access, http.MethodDelete, "/api/admin/v1/users/"+fmtID(parent), nil)
	var left int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM app_users WHERE id IN ($1,$2)`, parent, child).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("merged accounts left: %d", left)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM readings WHERE user_id=$1`, child).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("child reading left: %d", left)
	}
	if msg, _ := call(t, ts, admin.access, http.MethodDelete, "/api/admin/v1/users/999999999", nil); msg != "用户不存在" {
		t.Fatalf("missing: %s", msg)
	}
}
