package tata

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gfile"
)

func TestAndroidDownloadLink(t *testing.T) {
	store, ts := newMergeServer(t)
	resetAndroid := func() {
		_, _ = store.Exec(context.Background(), `UPDATE android_download
			SET enabled=FALSE, start_at=NULL, end_at=NULL, filename='', stored_key='' WHERE id=1`)
	}
	resetAndroid()
	t.Cleanup(resetAndroid)
	var auditBefore int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM audit_log WHERE object_type='android_download'`).Scan(&auditBefore); err != nil {
		t.Fatal(err)
	}
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	ro := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "readonly", "password": testReadonlyPassword})

	closed := httpGet(t, ts.URL+"/dl/android")
	if closed.code != http.StatusNotFound || !strings.Contains(closed.body, "下载链接已失效") {
		t.Fatalf("missing file: %d %s", closed.code, closed.body)
	}
	if msg, _ := call(t, ts, admin.access, http.MethodPut, "/api/admin/v1/android-download", map[string]any{
		"enabled": true, "start_at": "", "end_at": "",
	}); !strings.Contains(msg, "请先上传安装包") {
		t.Fatalf("enable without file: %s", msg)
	}
	if msg, _ := uploadAndroidAPK(t, ts, ro.access, "no.apk", []byte("no")); msg == "" {
		t.Fatalf("readonly upload should fail")
	}

	if msg, _ := uploadAndroidAPK(t, ts, admin.access, "one.apk", []byte("apk-one")); msg != "" {
		t.Fatalf("upload: %s", msg)
	}
	opened := putDownload(t, ts, admin.access, true, "", "")
	if opened["downloadable"] != true || opened["status"] != "可下载" {
		t.Fatalf("open window: %#v", opened)
	}
	if !strings.Contains(opened["url"].(string), "/dl/android") {
		t.Fatalf("url: %#v", opened["url"])
	}
	got := httpGet(t, ts.URL+"/dl/android")
	if got.code != http.StatusOK || got.body != "apk-one" || !strings.Contains(got.header.Get("Content-Disposition"), "one.apk") {
		t.Fatalf("download: %d %q disp=%s", got.code, got.body, got.header.Get("Content-Disposition"))
	}
	if got.header.Get("Content-Length") != "7" || got.header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("download headers: len=%s ranges=%s", got.header.Get("Content-Length"), got.header.Get("Accept-Ranges"))
	}
	if got.header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("buffering: %s", got.header.Get("X-Accel-Buffering"))
	}
	if got.header.Get("Location") != "" {
		t.Fatalf("redirected: %s", got.header.Get("Location"))
	}
	head := httpDo(t, http.MethodHead, ts.URL+"/dl/android", nil)
	if head.code != http.StatusOK || head.body != "" || head.header.Get("Content-Length") != "7" {
		t.Fatalf("head: %d %q len=%s", head.code, head.body, head.header.Get("Content-Length"))
	}
	part := httpDo(t, http.MethodGet, ts.URL+"/dl/android", map[string]string{"Range": "bytes=4-6"})
	if part.code != http.StatusPartialContent || part.body != "one" || part.header.Get("Content-Range") != "bytes 4-6/7" {
		t.Fatalf("range: %d %q %s", part.code, part.body, part.header.Get("Content-Range"))
	}
	if hidden := httpGet(t, ts.URL+"/uploads/android/current.apk"); hidden.code == http.StatusOK {
		t.Fatalf("stored object is public")
	}

	if msg, _ := uploadAndroidAPK(t, ts, admin.access, "two.apk", []byte("apk-two")); msg != "" {
		t.Fatalf("replace: %s", msg)
	}
	replaced := httpGet(t, ts.URL+"/dl/android")
	if replaced.code != http.StatusOK || replaced.body != "apk-two" {
		t.Fatalf("replaced: %d %q", replaced.code, replaced.body)
	}

	off := putDownload(t, ts, admin.access, false, "", "")
	if off["status"] != "已关闭" {
		t.Fatalf("switch: %#v", off["status"])
	}
	if body := httpGet(t, ts.URL+"/dl/android"); body.code != http.StatusNotFound || !strings.Contains(body.body, "下载链接已失效") {
		t.Fatalf("closed: %d %s", body.code, body.body)
	}

	future := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	if notYet := putDownload(t, ts, admin.access, true, future, ""); notYet["status"] != "未到开始" {
		t.Fatalf("not started: %#v", notYet["status"])
	}
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if ended := putDownload(t, ts, admin.access, true, "", past); ended["status"] != "已结束" {
		t.Fatalf("ended: %#v", ended["status"])
	}
	if msg, _ := call(t, ts, admin.access, http.MethodPut, "/api/admin/v1/android-download", map[string]any{
		"enabled": true, "start_at": future, "end_at": past,
	}); !strings.Contains(msg, "时间范围不正确") {
		t.Fatalf("bad range: %s", msg)
	}
	if restored := putDownload(t, ts, admin.access, true, "", ""); restored["downloadable"] != true {
		t.Fatalf("restored: %#v", restored)
	}
	if again := httpGet(t, ts.URL+"/dl/android"); again.body != "apk-two" {
		t.Fatalf("same link after restore: %q", again.body)
	}
	var auditAfter int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM audit_log WHERE object_type='android_download' AND action IN ('upload','update')`).Scan(&auditAfter); err != nil {
		t.Fatal(err)
	}
	if auditAfter < auditBefore+3 {
		t.Fatalf("audit %d -> %d", auditBefore, auditAfter)
	}
}

func TestAndroidDownloadAccelRedirect(t *testing.T) {
	store, app, ts := newMergeApp(t)
	resetAndroid := func() {
		_, _ = store.Exec(context.Background(), `UPDATE android_download
			SET enabled=FALSE, start_at=NULL, end_at=NULL, filename='', stored_key='' WHERE id=1`)
	}
	resetAndroid()
	t.Cleanup(resetAndroid)
	dir := t.TempDir()
	app.Upload = NewUploader(UploadConfig{Driver: "local", LocalDir: dir, AccelPrefix: "/_android_pkg"})
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	if msg, _ := uploadAndroidAPK(t, ts, admin.access, "accel.apk", []byte("apk-accel")); msg != "" {
		t.Fatalf("upload: %s", msg)
	}
	if opened := putDownload(t, ts, admin.access, true, "", ""); opened["downloadable"] != true {
		t.Fatalf("open: %#v", opened)
	}
	var key string
	if err := store.QueryRow(t.Context(), `SELECT stored_key FROM android_download WHERE id=1`).Scan(&key); err != nil {
		t.Fatal(err)
	}
	got := httpGet(t, ts.URL+"/dl/android")
	if got.code != http.StatusOK || got.body != "" {
		t.Fatalf("accel body: %d %q", got.code, got.body)
	}
	if got.header.Get("X-Accel-Redirect") != "/_android_pkg/"+key {
		t.Fatalf("redirect: %s key=%s", got.header.Get("X-Accel-Redirect"), key)
	}
	if got.header.Get("Location") != "" {
		t.Fatalf("public redirect: %s", got.header.Get("Location"))
	}
	if !strings.Contains(got.header.Get("Content-Disposition"), "accel.apk") {
		t.Fatalf("disposition: %s", got.header.Get("Content-Disposition"))
	}
}

func TestClientMaxBodySizeCoversAPK(t *testing.T) {
	raw, err := os.ReadFile("../../manifest/config/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const key = "clientMaxBodySize:"
	text := string(raw)
	i := strings.Index(text, key)
	if i < 0 {
		t.Fatal("missing clientMaxBodySize")
	}
	line := strings.TrimSpace(strings.SplitN(text[i+len(key):], "\n", 2)[0])
	line = strings.Trim(line, `"'`)
	if gfile.StrToSize(line) < androidAPKMaxBytes+1024 {
		t.Fatalf("clientMaxBodySize %s is below apk cap", line)
	}
}

func TestAndroidUploadThroughGoFrame(t *testing.T) {
	store, app, ts := newMergeApp(t)
	resetAndroid := func() {
		_, _ = store.Exec(context.Background(), `UPDATE android_download
			SET enabled=FALSE, start_at=NULL, end_at=NULL, filename='', stored_key='' WHERE id=1`)
	}
	resetAndroid()
	t.Cleanup(resetAndroid)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})

	okBase := startAndroidGoFrame(t, app, 256<<20)
	if msg, _ := postAndroidAPK(t, okBase, admin.access, "frame.apk", []byte("apk-frame")); msg != "" {
		t.Fatalf("upload via ghttp: %s", msg)
	}

	tiny := startAndroidGoFrame(t, app, 1024)
	res := postAndroidAPKRaw(t, tiny, admin.access, "big.apk", bytes.Repeat([]byte("a"), 8<<10))
	if res.StatusCode == http.StatusInternalServerError {
		t.Fatalf("oversize became 500: %s", res.Body)
	}
	var env struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(res.Body, &env); err != nil {
		t.Fatalf("status %d body %s", res.StatusCode, res.Body)
	}
	if env.Code == 0 || !strings.Contains(env.Message, "安装包过大") {
		t.Fatalf("oversize: %d %s", res.StatusCode, res.Body)
	}
}

func startAndroidGoFrame(t *testing.T, app *App, maxBody int64) string {
	t.Helper()
	s := g.Server(fmt.Sprintf("android-%d", time.Now().UnixNano()))
	s.SetAddr("127.0.0.1:0")
	s.SetDumpRouterMap(false)
	s.SetLogStdout(false)
	s.SetAccessLogEnabled(false)
	s.SetErrorLogEnabled(false)
	s.SetClientMaxBodySize(maxBody)
	app.Bind(s)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown() })
	var port int
	for i := 0; i < 100; i++ {
		if port = s.GetListenedPort(); port > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if port <= 0 {
		t.Fatal("ghttp no listened port")
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

type androidPOST struct {
	StatusCode int
	Body       []byte
}

func postAndroidAPK(t *testing.T, base, token, name string, body []byte) (string, []byte) {
	t.Helper()
	res := postAndroidAPKRaw(t, base, token, name, body)
	var env struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(res.Body, &env)
	if env.Code != 0 {
		return env.Message, res.Body
	}
	return "", res.Body
}

func postAndroidAPKRaw(t *testing.T, base, token, name string, body []byte) androidPOST {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/api/admin/v1/android-download/file", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return androidPOST{StatusCode: res.StatusCode, Body: raw}
}

func putDownload(t *testing.T, ts *httptest.Server, token string, enabled bool, start, end string) map[string]any {
	t.Helper()
	msg, raw := call(t, ts, token, http.MethodPut, "/api/admin/v1/android-download", map[string]any{
		"enabled": enabled, "start_at": start, "end_at": end,
	})
	if msg != "" {
		t.Fatalf("put download: %s", msg)
	}
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	return env.Data
}

func uploadAndroidAPK(t *testing.T, ts *httptest.Server, token, name string, body []byte) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/admin/v1/android-download/file", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var env struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &env)
	if env.Code != 0 {
		return env.Message, raw
	}
	return "", raw
}

type rawHTTP struct {
	code   int
	body   string
	header http.Header
}

func httpGet(t *testing.T, url string) rawHTTP {
	t.Helper()
	return httpDo(t, http.MethodGet, url, nil)
}

func httpDo(t *testing.T, method, url string, headers map[string]string) rawHTTP {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return rawHTTP{code: res.StatusCode, body: string(raw), header: res.Header}
}
