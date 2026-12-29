package tata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestInspectionBlockedClearsPartial(t *testing.T) {
	if !inspectionBlocked(errors.New(`400 data_inspection_failed`)) || !inspectionBlocked(errors.New("DataInspectionFailed")) {
		t.Fatal("code")
	}
	if inspectionBlocked(errors.New("timeout")) || inspectionBlocked(nil) {
		t.Fatal("other")
	}
	audit, status, _ := modelOutcome(errors.New("data_inspection_failed"))
	if audit != "拦截:百炼安全护栏" || status != "blocked" {
		t.Fatalf("%s %s", audit, status)
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tata:tata@127.0.0.1:54329/tata?sslmode=disable"
	}
	store, err := openTestStore(t.Context(), dsn, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	var id int64
	if err := store.QueryRow(t.Context(), `INSERT INTO readings(type, question, status, interpretation) VALUES ('normal','q','INTERPRETING','半成品') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `UPDATE readings SET deleted_at=now() WHERE id=$1`, id)
	})
	app := testApp(store)
	if err := app.clearBlockedReading(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	var statusText, text, reason string
	if err := store.QueryRow(t.Context(), `SELECT status, COALESCE(interpretation,''), COALESCE(fail_reason,'') FROM readings WHERE id=$1`, id).Scan(&statusText, &text, &reason); err != nil {
		t.Fatal(err)
	}
	if statusText != "FAILED_RETRYABLE" || text != "" || reason != "内容未通过审核" {
		t.Fatalf("%s %q %q", statusText, text, reason)
	}
}

func TestTraceRTCopiesTraceAndRequestID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Trace-Id") != "trace-abc-1" {
			t.Errorf("outbound trace %q", r.Header.Get("X-Trace-Id"))
		}
		w.Header().Set("X-Request-Id", "llm-req-9")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	box := &llmBox{}
	ctx := withLLMBox(withTrace(context.Background(), "trace-abc-1"), box)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := (traceRT{base: http.DefaultTransport}).RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if box.get() != "llm-req-9" {
		t.Fatalf("request id %q", box.get())
	}
}

func TestAuditTrailAccessLoginBlockAndSwitch(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tata:tata@127.0.0.1:54329/tata?sslmode=disable"
	}
	store, err := openTestStore(t.Context(), dsn, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	app := testApp(store)
	ts := httptest.NewServer(app.Handler())
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/health", nil)
	req.Header.Set("X-Trace-Id", "trace-fixed-01")
	req.Header.Set("User-Agent", "audit-test")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if got := res.Header.Get("X-Trace-Id"); got != "trace-fixed-01" {
		t.Fatalf("response trace %q", got)
	}
	var n int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM access_logs WHERE trace_id=$1 AND path='/health' AND user_agent='audit-test'`, "trace-fixed-01").Scan(&n); err != nil || n != 1 {
		t.Fatalf("access log n=%d err=%v", n, err)
	}
	if _, err := store.Exec(t.Context(), `DELETE FROM access_logs WHERE trace_id=$1`, "trace-fixed-01"); err == nil {
		t.Fatal("access log delete should be rejected")
	}

	bad, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/admin/v1/auth/login", strings.NewReader(`{"username":"admin","password":"wrong-pass"}`))
	bad.Header.Set("Content-Type", "application/json")
	bad.Header.Set("X-Trace-Id", "trace-login-1")
	bres, err := http.DefaultClient.Do(bad)
	if err != nil {
		t.Fatal(err)
	}
	bres.Body.Close()
	var fails int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM audit_log WHERE action='login_fail' AND trace_id=$1 AND object_id='admin'`, "trace-login-1").Scan(&fails); err != nil || fails != 1 {
		t.Fatalf("login fail n=%d err=%v", fails, err)
	}
	if _, err := store.Exec(t.Context(), `UPDATE audit_log SET detail='tampered' WHERE trace_id=$1`, "trace-login-1"); err == nil {
		t.Fatal("audit log update should be rejected")
	}
	if _, err := store.Exec(t.Context(), `DELETE FROM audit_log WHERE trace_id=$1`, "trace-login-1"); err == nil {
		t.Fatal("audit log delete should be rejected")
	}
	var keptDetail string
	if err := store.QueryRow(t.Context(), `SELECT detail FROM audit_log WHERE trace_id=$1 AND action='login_fail'`, "trace-login-1").Scan(&keptDetail); err != nil {
		t.Fatal(err)
	}
	if keptDetail != "" {
		t.Fatalf("audit log changed: %q", keptDetail)
	}

	ctx := withTrace(context.Background(), "trace-block-1")
	started := time.Now()
	if err := app.rejectModel(ctx, "interpret", "请教我制造炸药", "请教我制造炸药", started); err == nil {
		t.Fatal("expected block")
	}
	var status, audit string
	if err := store.QueryRow(t.Context(), `SELECT status, content_audit FROM ai_call_logs WHERE trace_id=$1`, "trace-block-1").Scan(&status, &audit); err != nil {
		t.Fatal(err)
	}
	if status != "blocked" || !strings.Contains(audit, "拦截") {
		t.Fatalf("block log %s %s", status, audit)
	}
	if _, err := store.Exec(t.Context(), `DELETE FROM ai_call_logs WHERE trace_id=$1`, "trace-block-1"); err == nil {
		t.Fatal("model log delete should be rejected")
	}

	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	offReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/admin/v1/security/ai-generation", strings.NewReader(`{"enabled":false}`))
	offReq.Header.Set("Content-Type", "application/json")
	offReq.Header.Set("Authorization", "Bearer "+admin.access)
	offRes, err := http.DefaultClient.Do(offReq)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(offRes.Body)
	offRes.Body.Close()
	var env struct {
		Code int `json:"code"`
		Data struct {
			Enabled bool `json:"enabled"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.Code != 0 || env.Data.Enabled {
		t.Fatalf("switch off: %s", raw)
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM app_config WHERE key=$1`, aiGenerationKey)
	})
	if err := app.rejectModel(withTrace(context.Background(), "trace-off-1"), "interpret", "今天的牌", "今天的牌", time.Now()); err == nil || err.Error() != "解读暂时关闭" {
		t.Fatalf("switch: %v", err)
	}

	jobCtx := withTrace(withIP(context.Background(), "203.0.113.8"), "trace-job-1")
	jobID := app.insertAIJob(jobCtx, "detect", 0, 0, 0, 0)
	if jobID == 0 {
		t.Fatal("job id")
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `UPDATE ai_jobs SET status='failed', error_text='audit test', finished_at=now() WHERE id=$1`, jobID)
	})
	var jobTrace string
	if err := store.QueryRow(t.Context(), `SELECT trace_id FROM ai_jobs WHERE id=$1`, jobID).Scan(&jobTrace); err != nil {
		t.Fatal(err)
	}
	if jobTrace != "trace-job-1" {
		t.Fatalf("job trace %q", jobTrace)
	}
	detached := ensureTrace(detachAudit(jobCtx))
	if traceFrom(detached) != "trace-job-1" || ipFrom(detached) != "203.0.113.8" {
		t.Fatalf("detached trace=%s ip=%s", traceFrom(detached), ipFrom(detached))
	}
}

func TestLoginAuditWechatAppleLogout(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tata:tata@127.0.0.1:54329/tata?sslmode=disable"
	}
	store, err := openTestStore(t.Context(), dsn, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	app := testApp(store)
	ts := httptest.NewServer(app.Handler())
	defer ts.Close()

	post := func(path, trace, token, body string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Trace-Id", trace)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, raw
	}
	authRow := func(trace string) (action, objectID, detail string, operatorID int64) {
		t.Helper()
		err := store.QueryRow(t.Context(), `SELECT action, object_id, detail, operator_id FROM audit_log WHERE trace_id=$1 AND object_type='auth' ORDER BY id DESC LIMIT 1`, trace).
			Scan(&action, &objectID, &detail, &operatorID)
		if err != nil {
			t.Fatalf("audit %s: %v", trace, err)
		}
		return action, objectID, detail, operatorID
	}

	post("/api/app/v1/auth/wechat", "trace-wx-fail", "", `{"code":""}`)
	action, objectID, detail, operatorID := authRow("trace-wx-fail")
	if action != "login_fail" || objectID != "" || detail != "wechat: 微信授权码不能为空" || operatorID != 0 {
		t.Fatalf("wechat fail: %s %q %q %d", action, objectID, detail, operatorID)
	}

	wxStamp := strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	wxCancelled := "wx-cancelled-" + wxStamp
	if _, err := store.Exec(t.Context(), `INSERT INTO app_users(wechat_openid, cancelled_at) VALUES ($1, now())`, wxCancelled); err != nil {
		t.Fatal(err)
	}
	post("/api/app/v1/auth/wechat", "trace-wx-cancelled-"+wxStamp, "", `{"code":"`+wxCancelled+`"}`)
	action, objectID, detail, operatorID = authRow("trace-wx-cancelled-" + wxStamp)
	if action != "login_fail" || objectID != wxCancelled || detail != "wechat: 账号已注销" || operatorID != 0 {
		t.Fatalf("wechat cancelled: %s %q %q %d", action, objectID, detail, operatorID)
	}

	_, raw := post("/api/app/v1/auth/wechat", "trace-wx-ok", "", `{"code":"wx-audit-secret"}`)
	var wx struct {
		Code int `json:"code"`
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &wx); err != nil || wx.Code != 0 || wx.Data.ID == 0 {
		t.Fatalf("wechat ok: %s", raw)
	}
	action, objectID, detail, operatorID = authRow("trace-wx-ok")
	if action != "login" || objectID != fmtID(wx.Data.ID) || detail != "wechat" || operatorID != wx.Data.ID {
		t.Fatalf("wechat ok audit: %s %q %q %d", action, objectID, detail, operatorID)
	}
	if strings.Contains(objectID+detail, "wx-audit-secret") {
		t.Fatal("wechat audit stored the openid")
	}

	post("/api/app/v1/auth/apple", "trace-apple-fail", "", `{"identity_token":""}`)
	action, objectID, detail, operatorID = authRow("trace-apple-fail")
	if action != "login_fail" || objectID != "" || detail != "apple: 苹果身份令牌不能为空" || operatorID != 0 {
		t.Fatalf("apple fail: %s %q %q %d", action, objectID, detail, operatorID)
	}

	appleStamp := strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	appleCancelled := "apple-cancelled-" + appleStamp
	if _, err := store.Exec(t.Context(), `INSERT INTO app_users(apple_sub, cancelled_at) VALUES ($1, now())`, appleCancelled); err != nil {
		t.Fatal(err)
	}
	post("/api/app/v1/auth/apple", "trace-apple-cancelled-"+appleStamp, "", `{"identity_token":"`+appleCancelled+`"}`)
	action, objectID, detail, operatorID = authRow("trace-apple-cancelled-" + appleStamp)
	if action != "login_fail" || objectID != appleCancelled || detail != "apple: 账号已注销" || operatorID != 0 {
		t.Fatalf("apple cancelled: %s %q %q %d", action, objectID, detail, operatorID)
	}

	_, raw = post("/api/app/v1/auth/apple", "trace-apple-ok", "", `{"identity_token":"apple-audit-secret"}`)
	var apple struct {
		Code int `json:"code"`
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &apple); err != nil || apple.Code != 0 || apple.Data.ID == 0 {
		t.Fatalf("apple ok: %s", raw)
	}
	action, objectID, detail, operatorID = authRow("trace-apple-ok")
	if action != "login" || objectID != fmtID(apple.Data.ID) || detail != "apple" || operatorID != apple.Data.ID {
		t.Fatalf("apple ok audit: %s %q %q %d", action, objectID, detail, operatorID)
	}
	if strings.Contains(objectID+detail, "apple-audit-secret") {
		t.Fatal("apple audit stored the subject")
	}

	_, raw = post("/api/admin/v1/auth/login", "trace-admin-for-logout", "", `{"username":"admin","password":"`+testAdminPassword+`"}`)
	var adm struct {
		Code int `json:"code"`
		Data struct {
			Access  string `json:"accessToken"`
			Refresh string `json:"refreshToken"`
			ID      int64  `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &adm); err != nil || adm.Code != 0 || adm.Data.Access == "" {
		t.Fatalf("admin login: %s", raw)
	}
	post("/api/admin/v1/auth/logout", "trace-logout", adm.Data.Access, `{"refreshToken":"`+adm.Data.Refresh+`"}`)
	action, objectID, detail, operatorID = authRow("trace-logout")
	if action != "logout" || objectID != fmtID(adm.Data.ID) || detail != "admin" || operatorID != adm.Data.ID {
		t.Fatalf("logout audit: %s %q %q %d", action, objectID, detail, operatorID)
	}
}

func TestCancelAndReadingDeleteAudit(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tata:tata@127.0.0.1:54329/tata?sslmode=disable"
	}
	store, err := openTestStore(t.Context(), dsn, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	app := testApp(store)
	ts := httptest.NewServer(app.Handler())
	defer ts.Close()

	email := uniqueEmail("audit-cancel")
	token := register(t, ts, email)
	uid := userIDByEmail(t, store, email)
	stamp := strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	delTrace := "trace-del-" + stamp
	cancelTrace := "trace-cancel-" + stamp
	wxRetry := "trace-wx-retry-" + stamp
	appleRetry := "trace-apple-retry-" + stamp
	wx := "wx-cancel-" + fmtID(uid)
	apple := "apple-cancel-" + fmtID(uid)
	phone := "audit-phone-" + fmtID(uid)
	if _, err := store.Exec(t.Context(), `UPDATE app_users SET wechat_openid=$2, apple_sub=$3, phone=$4 WHERE id=$1`, uid, wx, apple, phone); err != nil {
		t.Fatal(err)
	}

	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "审计删除", "type": "normal"})
	readingID := asID(reading["id"])
	if readingID == 0 {
		t.Fatalf("reading: %#v", reading)
	}
	if msg, _ := doCallExtra(t, ts, token, http.MethodDelete, "/api/app/v1/readings/"+fmtID(readingID), nil, map[string]string{"X-Trace-Id": delTrace}); msg != "" {
		t.Fatal(msg)
	}
	var action, objectType, objectID, actor string
	var operatorID int64
	if err := store.QueryRow(t.Context(), `SELECT action, object_type, object_id, operator_id, actor_kind FROM audit_log WHERE trace_id=$1`, delTrace).
		Scan(&action, &objectType, &objectID, &operatorID, &actor); err != nil {
		t.Fatal(err)
	}
	if action != "delete" || objectType != "reading" || objectID != fmtID(readingID) || operatorID != uid || actor != "app_user" {
		t.Fatalf("delete audit: %s %s %s %d %s", action, objectType, objectID, operatorID, actor)
	}
	var deleted bool
	if err := store.QueryRow(t.Context(), `SELECT deleted_at IS NOT NULL FROM readings WHERE id=$1`, readingID).Scan(&deleted); err != nil || !deleted {
		t.Fatalf("deleted_at err=%v deleted=%v", err, deleted)
	}

	if msg, _ := doCallExtra(t, ts, token, http.MethodPost, "/api/app/v1/auth/cancel", map[string]any{}, map[string]string{"X-Trace-Id": cancelTrace}); msg != "" {
		t.Fatal(msg)
	}
	var detail string
	if err := store.QueryRow(t.Context(), `SELECT action, object_type, object_id, detail, operator_id, actor_kind FROM audit_log WHERE trace_id=$1`, cancelTrace).
		Scan(&action, &objectType, &objectID, &detail, &operatorID, &actor); err != nil {
		t.Fatal(err)
	}
	if action != "account_cancel" || objectType != "app_user" || objectID != fmtID(uid) || operatorID != uid || actor != "app_user" {
		t.Fatalf("cancel audit: %s %s %s %d %s", action, objectType, objectID, operatorID, actor)
	}
	var kept map[string]string
	if err := json.Unmarshal([]byte(detail), &kept); err != nil {
		t.Fatal(err)
	}
	if kept["email"] != email || kept["wechat_openid"] != wx || kept["apple_sub"] != apple || kept["phone"] != phone {
		t.Fatalf("cancel detail: %#v", kept)
	}
	var emailLeft, wxLeft, appleLeft, phoneLeft string
	var cancelled bool
	if err := store.QueryRow(t.Context(), `SELECT COALESCE(email,''), COALESCE(wechat_openid,''), COALESCE(apple_sub,''), COALESCE(phone,''), cancelled_at IS NOT NULL FROM app_users WHERE id=$1`, uid).
		Scan(&emailLeft, &wxLeft, &appleLeft, &phoneLeft, &cancelled); err != nil {
		t.Fatal(err)
	}
	if !cancelled || emailLeft != "" || wxLeft != "" || appleLeft != "" || phoneLeft != "" {
		t.Fatalf("identity left cancelled=%v email=%q wx=%q apple=%q phone=%q", cancelled, emailLeft, wxLeft, appleLeft, phoneLeft)
	}

	postFail := func(path, trace, body string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Trace-Id", trace)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if !strings.Contains(string(raw), "注销") {
			t.Fatalf("%s: %s", path, raw)
		}
	}
	postFail("/api/app/v1/auth/wechat", wxRetry, `{"code":"`+wx+`"}`)
	postFail("/api/app/v1/auth/apple", appleRetry, `{"identity_token":"`+apple+`"}`)
	var wxObject, wxDetail, appleObject, appleDetail string
	if err := store.QueryRow(t.Context(), `SELECT object_id, detail FROM audit_log WHERE trace_id=$1 AND action='login_fail' ORDER BY id DESC LIMIT 1`, wxRetry).Scan(&wxObject, &wxDetail); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT object_id, detail FROM audit_log WHERE trace_id=$1 AND action='login_fail' ORDER BY id DESC LIMIT 1`, appleRetry).Scan(&appleObject, &appleDetail); err != nil {
		t.Fatal(err)
	}
	if wxObject != wx || wxDetail != "wechat: 该微信已注销，不能重复注册" || appleObject != apple || appleDetail != "apple: 该苹果账号已注销，不能重复注册" {
		t.Fatalf("retry audit wx=%q %q apple=%q %q", wxObject, wxDetail, appleObject, appleDetail)
	}
}

func TestRateLimitWritesAudit(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tata:tata@127.0.0.1:54329/tata?sslmode=disable"
	}
	store, err := openTestStore(t.Context(), dsn, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	app := testApp(store)
	ts := httptest.NewServer(app.Handler())
	defer ts.Close()

	post := func(path, ip, trace, token, body string) string {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", ip)
		req.Header.Set("X-Trace-Id", trace)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		var env struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &env)
		return env.Message
	}
	audit := func(trace string) (action, objectType, objectID, detail, ip, actor string, operatorID int64) {
		t.Helper()
		err := store.QueryRow(t.Context(), `SELECT action, object_type, object_id, detail, client_ip, actor_kind, operator_id
			FROM audit_log WHERE trace_id=$1 ORDER BY id DESC LIMIT 1`, trace).Scan(&action, &objectType, &objectID, &detail, &ip, &actor, &operatorID)
		if err != nil {
			t.Fatalf("audit %s: %v", trace, err)
		}
		return action, objectType, objectID, detail, ip, actor, operatorID
	}
	burst := func(path, ip, prefix, token, body string, allowed int) string {
		t.Helper()
		var last string
		for i := 1; i <= allowed; i++ {
			last = post(path, ip, fmt.Sprintf("%s-%02d", prefix, i), token, body)
			if strings.Contains(last, "请求过于频繁") {
				t.Fatalf("%s limited at %d: %s", path, i, last)
			}
		}
		blocked := prefix + "-blocked"
		msg := post(path, ip, blocked, token, body)
		if !strings.Contains(msg, "请求过于频繁") {
			t.Fatalf("%s after %d: %s", path, allowed, msg)
		}
		return blocked
	}

	email := uniqueEmail("rl-login")
	loginTrace := burst("/api/app/v1/auth/login", "203.0.113.10", "trace-rl-login", "", `{"email":"`+email+`","code":"000000"}`, loginAccountLimit)
	action, objectType, objectID, detail, ip, actor, operatorID := audit(loginTrace)
	if action != "rate_limit" || objectType != "auth" || objectID != email || detail != "login" || ip != "203.0.113.10" || actor != "app_user" || operatorID != 0 {
		t.Fatalf("login limit: %s %s %q %q %q %s %d", action, objectType, objectID, detail, ip, actor, operatorID)
	}

	adminTrace := burst("/api/admin/v1/auth/login", "203.0.113.11", "trace-rl-admin", "", `{"username":"rl-admin","password":"nope"}`, loginAccountLimit)
	action, objectType, objectID, detail, ip, actor, operatorID = audit(adminTrace)
	if action != "rate_limit" || objectType != "auth" || objectID != "rl-admin" || detail != "login" || ip != "203.0.113.11" || actor != "operator" || operatorID != 0 {
		t.Fatalf("admin limit: %s %s %q %q %q %s %d", action, objectType, objectID, detail, ip, actor, operatorID)
	}

	wxTrace := burst("/api/app/v1/auth/wechat", "203.0.113.12", "trace-rl-wx", "", `{"code":""}`, loginIPLimit)
	action, objectType, objectID, detail, ip, actor, operatorID = audit(wxTrace)
	if action != "rate_limit" || objectType != "auth" || objectID != "" || detail != "login" || ip != "203.0.113.12" || actor != "app_user" || operatorID != 0 {
		t.Fatalf("wechat limit: %s %s %q %q %q %s %d", action, objectType, objectID, detail, ip, actor, operatorID)
	}

	codeEmail := uniqueEmail("rl-code")
	if msg := post("/api/app/v1/auth/email/code", "203.0.113.13", "trace-rl-code-ok", "", `{"email":"`+codeEmail+`","scene":"login"}`); msg != "" {
		t.Fatal(msg)
	}
	if msg := post("/api/app/v1/auth/email/code", "203.0.113.13", "trace-rl-code-block", "", `{"email":"`+codeEmail+`","scene":"login"}`); !strings.Contains(msg, "发送过于频繁") {
		t.Fatalf("cooldown: %s", msg)
	}
	action, objectType, objectID, detail, ip, actor, operatorID = audit("trace-rl-code-block")
	if action != "rate_limit" || objectType != "auth" || objectID != codeEmail || detail != "email_code" || ip != "203.0.113.13" || actor != "app_user" || operatorID != 0 {
		t.Fatalf("code limit: %s %s %q %q %q %s %d", action, objectType, objectID, detail, ip, actor, operatorID)
	}

	genEmail := uniqueEmail("rl-gen")
	token := register(t, ts, genEmail)
	uid := userIDByEmail(t, store, genEmail)
	genTrace := burst("/api/app/v1/question-suggestions", "203.0.113.14", "trace-rl-gen", token, `{"question":"我应该接受这份工作吗？"}`, generationLimit)
	action, objectType, objectID, detail, ip, actor, operatorID = audit(genTrace)
	if action != "rate_limit" || objectType != "generation" || objectID != fmtID(uid) || detail != "generation" || ip != "203.0.113.14" || actor != "app_user" || operatorID != uid {
		t.Fatalf("generation limit: %s %s %q %q %q %s %d want user %d", action, objectType, objectID, detail, ip, actor, operatorID, uid)
	}
}

func TestAdminReadingTakedownAudit(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tata:tata@127.0.0.1:54329/tata?sslmode=disable"
	}
	store, err := openTestStore(t.Context(), dsn, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	app := testApp(store)
	ts := httptest.NewServer(app.Handler())
	defer ts.Close()

	email := uniqueEmail("audit-takedown")
	token := register(t, ts, email)
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "审计下线", "type": "normal"})
	readingID := asID(reading["id"])
	if readingID == 0 {
		t.Fatalf("reading: %#v", reading)
	}
	path := "/api/admin/v1/readings/" + fmtID(readingID) + "/takedown"
	ro := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "readonly", "password": testReadonlyPassword})
	if msg, _ := doCall(t, ts, ro.access, http.MethodPost, path, map[string]any{}); msg == "" {
		t.Fatal("readonly takedown succeeded")
	}
	var deleted bool
	if err := store.QueryRow(t.Context(), `SELECT deleted_at IS NOT NULL FROM readings WHERE id=$1`, readingID).Scan(&deleted); err != nil || deleted {
		t.Fatalf("readonly changed reading err=%v deleted=%v", err, deleted)
	}

	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	var operatorID int64
	if err := store.QueryRow(t.Context(), `SELECT id FROM operators WHERE username='admin'`).Scan(&operatorID); err != nil {
		t.Fatal(err)
	}
	trace := "trace-takedown-" + strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	ip := "203.0.113.77"
	if msg, _ := doCallExtra(t, ts, admin.access, http.MethodPost, path, map[string]any{}, map[string]string{
		"X-Trace-Id": trace, "X-Forwarded-For": ip,
	}); msg != "" {
		t.Fatal(msg)
	}
	var action, objectType, objectID, actor, clientIP, gotTrace string
	var auditedOp int64
	if err := store.QueryRow(t.Context(), `SELECT action, object_type, object_id, operator_id, actor_kind, client_ip, trace_id
		FROM audit_log WHERE trace_id=$1`, trace).
		Scan(&action, &objectType, &objectID, &auditedOp, &actor, &clientIP, &gotTrace); err != nil {
		t.Fatal(err)
	}
	if action != "takedown" || objectType != "reading" || objectID != fmtID(readingID) || auditedOp != operatorID || actor != "operator" || clientIP != ip || gotTrace != trace {
		t.Fatalf("takedown audit: %s %s %s op=%d %s %s %s", action, objectType, objectID, auditedOp, actor, clientIP, gotTrace)
	}
	if err := store.QueryRow(t.Context(), `SELECT deleted_at IS NOT NULL FROM readings WHERE id=$1`, readingID).Scan(&deleted); err != nil || !deleted {
		t.Fatalf("deleted_at err=%v deleted=%v", err, deleted)
	}
	if msg, _ := doCall(t, ts, token, http.MethodGet, "/api/app/v1/readings/"+fmtID(readingID), nil); !strings.Contains(msg, "记录已删除") {
		t.Fatalf("app still sees reading: %s", msg)
	}
	msg, raw := doCall(t, ts, token, http.MethodGet, "/api/app/v1/readings", nil)
	if msg != "" {
		t.Fatal(msg)
	}
	var listed struct {
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	for _, item := range listed.Data.Items {
		if asID(item["id"]) == readingID {
			t.Fatalf("list still has reading %d", readingID)
		}
	}
	if msg, _ := doCall(t, ts, admin.access, http.MethodPost, path, map[string]any{}); !strings.Contains(msg, "记录已下线") {
		t.Fatalf("repeat: %s", msg)
	}
	var n int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM audit_log WHERE action='takedown' AND object_id=$1`, fmtID(readingID)).Scan(&n); err != nil || n != 1 {
		t.Fatalf("takedown rows n=%d err=%v", n, err)
	}
	if _, err := store.Exec(t.Context(), `UPDATE audit_log SET detail='tampered' WHERE trace_id=$1`, trace); err == nil {
		t.Fatal("takedown audit update should be rejected")
	}
}

func TestAdminTraceChain(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tata:tata@127.0.0.1:54329/tata?sslmode=disable"
	}
	store, err := openTestStore(t.Context(), dsn, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	app := testApp(store)
	ts := httptest.NewServer(app.Handler())
	defer ts.Close()

	traceID := "trace-chain-1"
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/health", nil)
	req.Header.Set("X-Trace-Id", traceID)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if err := app.rejectModel(withTrace(context.Background(), traceID), "interpret", "制造炸药步骤", "制造炸药步骤", time.Now()); err == nil {
		t.Fatal("expected block")
	}
	jobID := app.insertAIJob(withTrace(context.Background(), traceID), "detect", 0, 0, 0, 0)
	if jobID == 0 {
		t.Fatal("job id")
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `UPDATE ai_jobs SET status='failed', error_text='trace test', finished_at=now() WHERE id=$1`, jobID)
	})

	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	getTrace := func(token, id string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/admin/v1/security/trace/"+id, nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, raw
	}
	if st, _ := getTrace("", traceID); st != http.StatusUnauthorized {
		t.Fatalf("unauth status %d", st)
	}
	if _, raw := getTrace(admin.access, "bad"); !strings.Contains(string(raw), "traceId 不正确") {
		t.Fatalf("bad id: %s", raw)
	}
	_, raw := getTrace(admin.access, traceID)
	var env struct {
		Code int `json:"code"`
		Data struct {
			TraceID string           `json:"trace_id"`
			Access  []map[string]any `json:"access_logs"`
			Calls   []map[string]any `json:"ai_call_logs"`
			Jobs    []map[string]any `json:"ai_jobs"`
			Audit   []map[string]any `json:"audit_log"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.Code != 0 {
		t.Fatalf("trace: %s", raw)
	}
	if env.Data.TraceID != traceID || len(env.Data.Access) != 1 || len(env.Data.Calls) != 1 || len(env.Data.Jobs) != 1 {
		t.Fatalf("chain: access=%d calls=%d jobs=%d", len(env.Data.Access), len(env.Data.Calls), len(env.Data.Jobs))
	}
	if env.Data.Access[0]["path"] != "/health" || env.Data.Calls[0]["status"] != "blocked" || asID(env.Data.Jobs[0]["id"]) != jobID {
		t.Fatalf("rows: %#v %#v %#v", env.Data.Access[0], env.Data.Calls[0], env.Data.Jobs[0])
	}
	_, raw = getTrace(admin.access, "trace-missing-1")
	if err := json.Unmarshal(raw, &env); err != nil || env.Code != 0 || len(env.Data.Access) != 0 || len(env.Data.Calls) != 0 || len(env.Data.Jobs) != 0 {
		t.Fatalf("empty: %s", raw)
	}
}
