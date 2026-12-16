package tata

import (
	"context"
	"encoding/json"
	"errors"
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
	store, err := Open(t.Context(), dsn, []byte("0123456789abcdef0123456789abcdef"))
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
	store, err := Open(t.Context(), dsn, []byte("0123456789abcdef0123456789abcdef"))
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

	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": "admin123"})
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
	store, err := Open(t.Context(), dsn, []byte("0123456789abcdef0123456789abcdef"))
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
		err := store.QueryRow(t.Context(), `SELECT action, object_id, detail, operator_id FROM audit_log WHERE trace_id=$1 AND object_type='auth'`, trace).
			Scan(&action, &objectID, &detail, &operatorID)
		if err != nil {
			t.Fatalf("audit %s: %v", trace, err)
		}
		return action, objectID, detail, operatorID
	}

	post("/api/app/v1/auth/wechat", "trace-wx-fail", "", `{"code":""}`)
	action, objectID, detail, operatorID := authRow("trace-wx-fail")
	if action != "login_fail" || objectID != "" || detail != "wechat" || operatorID != 0 {
		t.Fatalf("wechat fail: %s %q %q %d", action, objectID, detail, operatorID)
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
	if action != "login_fail" || objectID != "" || detail != "apple" || operatorID != 0 {
		t.Fatalf("apple fail: %s %q %q %d", action, objectID, detail, operatorID)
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

	_, raw = post("/api/admin/v1/auth/login", "trace-admin-for-logout", "", `{"username":"admin","password":"admin123"}`)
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

func TestAdminTraceChain(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tata:tata@127.0.0.1:54329/tata?sslmode=disable"
	}
	store, err := Open(t.Context(), dsn, []byte("0123456789abcdef0123456789abcdef"))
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

	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": "admin123"})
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
