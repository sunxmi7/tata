package tata

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// 仅测试使用的管理端密码。
const (
	testAdminPassword    = "test-only-admin-pass"
	testReadonlyPassword = "test-only-readonly-pass"
)

// openTestStore 打开测试库，并准备测试用的 admin 和 readonly 账号。
func openTestStore(ctx context.Context, dsn string, kek []byte) (*Store, error) {
	store, err := Open(ctx, dsn, kek)
	if err != nil {
		return nil, err
	}
	for _, op := range []struct{ name, pass string }{{"admin", testAdminPassword}, {"readonly", testReadonlyPassword}} {
		var hash string
		err := store.QueryRow(ctx, `SELECT password_hash FROM operators WHERE username=$1`, op.name).Scan(&hash)
		if err == nil && bcrypt.CompareHashAndPassword([]byte(hash), []byte(op.pass)) == nil {
			continue
		}
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		fresh, err := bcrypt.GenerateFromPassword([]byte(op.pass), bcrypt.MinCost)
		if err != nil {
			return nil, err
		}
		if _, err := store.Exec(ctx, `INSERT INTO operators(username, password_hash, role) VALUES ($1,$2,$1)
			ON CONFLICT (username) DO UPDATE SET password_hash=EXCLUDED.password_hash, disabled=false`, op.name, string(fresh)); err != nil {
			return nil, err
		}
	}
	return store, store.seedReadonlyModulePerms(ctx)
}

// isolatedOperatorApp 在独立 schema 里放一份空的 operators 和 refresh_tokens，不动共享测试库里的账号。
func isolatedOperatorApp(t *testing.T) (*App, *httptest.Server) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tata:tata@127.0.0.1:54329/tata?sslmode=disable"
	}
	base, err := Open(t.Context(), dsn, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("optest_%d", time.Now().UnixNano())
	if _, err := base.Exec(t.Context(), fmt.Sprintf(`CREATE SCHEMA %[1]s;
CREATE TABLE %[1]s.operators (LIKE operators INCLUDING ALL);
CREATE TABLE %[1]s.refresh_tokens (LIKE refresh_tokens INCLUDING ALL);`, schema)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = base.Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) })
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema+",public")
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	app := testApp(&Store{DB: db, KEK: base.KEK})
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)
	return app, ts
}

func addTestOperator(t *testing.T, s *Store, name, pass, role string) int64 {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := s.QueryRow(t.Context(), `INSERT INTO operators(username, password_hash, role) VALUES ($1,$2,$3) RETURNING id`, name, string(hash), role).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func operatorLoginFails(t *testing.T, ts *httptest.Server, name, pass string) {
	t.Helper()
	msg, _ := call(t, ts, "", http.MethodPost, "/api/admin/v1/auth/login", map[string]string{"username": name, "password": pass})
	if msg != "用户名或密码错误" {
		t.Fatalf("%s login should fail, got %q", name, msg)
	}
}

func operatorLogin(t *testing.T, ts *httptest.Server, name, pass string) map[string]any {
	t.Helper()
	return create(t, ts, "", "/api/admin/v1/auth/login", map[string]string{"username": name, "password": pass})
}

func TestSeedCreatesNoOperators(t *testing.T) {
	store, _, _ := newMergeApp(t)
	ctx := t.Context()
	suffix := fmt.Sprintf("_hidden_%d", time.Now().UnixNano())
	if _, err := store.Exec(ctx, `UPDATE operators SET username=username||$1 WHERE username IN ('admin','readonly')`, suffix); err != nil {
		t.Fatal(err)
	}
	defer func() {
		bg := context.Background()
		_, _ = store.Exec(bg, `DELETE FROM operators WHERE username IN ('admin','readonly')`)
		_, _ = store.Exec(bg, `UPDATE operators SET username=left(username, -length($1)) WHERE right(username, length($1))=$1`, suffix)
	}()
	if err := store.seed(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := store.QueryRow(ctx, `SELECT count(*) FROM operators WHERE username IN ('admin','readonly')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("seed created %d operators", n)
	}
}

func TestSecureOperatorsRetiresLegacyDefaults(t *testing.T) {
	app, ts := isolatedOperatorApp(t)
	ctx := t.Context()
	adminID := addTestOperator(t, app.Store, "admin", "admin123", "admin")
	addTestOperator(t, app.Store, "readonly", "readonly123", "readonly")
	old := operatorLogin(t, ts, "admin", "admin123")

	if err := app.SecureOperators(ctx, ""); err != nil {
		t.Fatal(err)
	}
	operatorLoginFails(t, ts, "admin", "admin123")
	operatorLoginFails(t, ts, "readonly", "readonly123")

	// 即使被重新启用，旧密码也不能登录。
	if _, err := app.Store.Exec(ctx, `UPDATE operators SET disabled=false`); err != nil {
		t.Fatal(err)
	}
	operatorLoginFails(t, ts, "admin", "admin123")

	const boot = "bootstrap-pass-for-test"
	if err := app.SecureOperators(ctx, boot); err != nil {
		t.Fatal(err)
	}
	if msg, _ := call(t, ts, "", http.MethodPost, "/api/admin/v1/auth/refresh", map[string]string{"refreshToken": old["refreshToken"].(string)}); msg != "401" {
		t.Fatalf("old refresh token: %q", msg)
	}
	if msg, _ := call(t, ts, old["accessToken"].(string), http.MethodGet, "/api/admin/v1/user/info", nil); msg != "401" {
		t.Fatal("old access token still works")
	}
	if got := operatorLogin(t, ts, "admin", boot); int64(got["id"].(float64)) == adminID {
		t.Fatal("restored admin reused the retired operator id")
	}
	var oldDisabled bool
	if err := app.Store.QueryRow(ctx, `SELECT disabled FROM operators WHERE id=$1`, adminID).Scan(&oldDisabled); err != nil || !oldDisabled {
		t.Fatalf("retired admin row: disabled=%v err=%v", oldDisabled, err)
	}
	operatorLoginFails(t, ts, "readonly", "readonly123")

	// 已有可用管理员时，配置不会覆盖密码。
	if err := app.SecureOperators(ctx, "another-bootstrap-pass"); err != nil {
		t.Fatal(err)
	}
	operatorLogin(t, ts, "admin", boot)
}

func TestSecureOperatorsOldTokenStaysDeadWithoutSessions(t *testing.T) {
	app, ts := isolatedOperatorApp(t)
	app.KV = nil
	ctx := t.Context()
	addTestOperator(t, app.Store, "admin", "admin123", "admin")
	old := operatorLogin(t, ts, "admin", "admin123")
	const boot = "bootstrap-pass-for-test"
	if err := app.SecureOperators(ctx, boot); err != nil {
		t.Fatal(err)
	}
	if msg, _ := call(t, ts, old["accessToken"].(string), http.MethodGet, "/api/admin/v1/user/info", nil); msg != "401" {
		t.Fatalf("old access token without session store: %q", msg)
	}
	operatorLogin(t, ts, "admin", boot)
}

func TestSecureOperatorsRetiredRowStaysDead(t *testing.T) {
	app, ts := isolatedOperatorApp(t)
	app.KV = nil
	ctx := t.Context()
	oldID := addTestOperator(t, app.Store, "admin", "admin123", "admin")
	old := operatorLogin(t, ts, "admin", "admin123")
	const boot = "bootstrap-pass-for-test"
	if err := app.SecureOperators(ctx, boot); err != nil {
		t.Fatal(err)
	}
	fresh := operatorLogin(t, ts, "admin", boot)
	msg, _ := call(t, ts, fresh["accessToken"].(string), http.MethodPut, "/api/admin/v1/operators/"+fmt.Sprint(oldID), map[string]any{"disabled": false})
	if msg != "该账号已作废，不能重新启用" {
		t.Fatalf("re-enable retired admin: %q", msg)
	}
	if _, err := app.Store.Exec(ctx, `UPDATE operators SET disabled=false WHERE id=$1`, oldID); err != nil {
		t.Fatal(err)
	}
	if msg, _ := call(t, ts, old["accessToken"].(string), http.MethodGet, "/api/admin/v1/user/info", nil); msg != "401" {
		t.Fatalf("old token after manual re-enable: %q", msg)
	}
	if err := app.SecureOperators(ctx, boot); err != nil {
		t.Fatal(err)
	}
	var disabled bool
	if err := app.Store.QueryRow(ctx, `SELECT disabled FROM operators WHERE id=$1`, oldID).Scan(&disabled); err != nil || !disabled {
		t.Fatalf("retired row not disabled again: %v %v", disabled, err)
	}
}

func TestSecureOperatorsConcurrentBootstrap(t *testing.T) {
	app, ts := isolatedOperatorApp(t)
	const boot = "bootstrap-pass-for-test"
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- app.SecureOperators(context.Background(), boot) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := app.Store.QueryRow(t.Context(), `SELECT count(*) FROM operators WHERE username='admin' AND NOT disabled`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("admin rows: %d %v", n, err)
	}
	operatorLogin(t, ts, "admin", boot)
}

func TestSecureOperatorsBootstrap(t *testing.T) {
	app, ts := isolatedOperatorApp(t)
	ctx := t.Context()
	for _, bad := range []string{"admin123", "readonly123", strings.Repeat("x", 73)} {
		if err := app.SecureOperators(ctx, bad); err == nil {
			t.Fatalf("weak or oversized password of length %d accepted", len(bad))
		}
	}
	if err := app.SecureOperators(ctx, ""); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := app.Store.QueryRow(ctx, `SELECT count(*) FROM operators`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("operators without config: %d %v", n, err)
	}
	const boot = "bootstrap-pass-for-test"
	if err := app.SecureOperators(ctx, boot); err != nil {
		t.Fatal(err)
	}
	operatorLogin(t, ts, "admin", boot)
}

func TestSecureOperatorsKeepsRotatedAccounts(t *testing.T) {
	app, ts := isolatedOperatorApp(t)
	addTestOperator(t, app.Store, "admin", "rotated-admin-pass", "admin")
	addTestOperator(t, app.Store, "readonly", "rotated-readonly-pass", "readonly")
	if err := app.SecureOperators(t.Context(), "bootstrap-pass-for-test"); err != nil {
		t.Fatal(err)
	}
	operatorLogin(t, ts, "admin", "rotated-admin-pass")
	operatorLogin(t, ts, "readonly", "rotated-readonly-pass")
}
