package tata

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const testAppleBundle = "com.tata.app"

type testAppleChain struct {
	roots *x509.CertPool
	x5c   []string
	key   *ecdsa.PrivateKey
}

var defaultTestAppleChain = sync.OnceValue(func() *testAppleChain { return newTestAppleChain(true, true) })

func newTestAppleChain(leafOID, midOID bool) *testAppleChain {
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	var parent *x509.Certificate
	var parentKey, key *ecdsa.PrivateKey
	var certs []*x509.Certificate
	for i, oid := range []asn1.ObjectIdentifier{nil, appleJWSIntermediateOID, appleJWSLeafOID} {
		var err error
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		must(err)
		tmpl := &x509.Certificate{
			SerialNumber:          big.NewInt(int64(i + 1)),
			Subject:               pkix.Name{CommonName: fmt.Sprintf("test-apple-%d", i)},
			NotBefore:             time.Now().Add(-time.Hour),
			NotAfter:              time.Now().Add(24 * time.Hour),
			BasicConstraintsValid: true,
			IsCA:                  i < 2,
			KeyUsage:              x509.KeyUsageDigitalSignature,
		}
		if tmpl.IsCA {
			tmpl.KeyUsage = x509.KeyUsageCertSign
		}
		if (i == 1 && midOID) || (i == 2 && leafOID) {
			tmpl.ExtraExtensions = []pkix.Extension{{Id: oid, Value: []byte{0x05, 0x00}}}
		}
		if parent == nil {
			parent, parentKey = tmpl, key
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, parentKey)
		must(err)
		parent, err = x509.ParseCertificate(der)
		must(err)
		parentKey = key
		certs = append(certs, parent)
	}
	c := &testAppleChain{roots: x509.NewCertPool(), key: key}
	c.roots.AddCert(certs[0])
	for i := 2; i >= 0; i-- {
		c.x5c = append(c.x5c, base64.StdEncoding.EncodeToString(certs[i].Raw))
	}
	return c
}

func (c *testAppleChain) sign(t *testing.T, alg string, x5c []string, payload any) string {
	t.Helper()
	enc := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	input := enc(map[string]any{"alg": alg, "x5c": x5c}) + "." + enc(payload)
	sig, err := jwt.SigningMethodES256.Sign(input, c.key)
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func signedAppleJWS(t *testing.T, payload any) string {
	t.Helper()
	c := defaultTestAppleChain()
	return c.sign(t, "ES256", c.x5c, payload)
}

func unsignedAppleJWS(t *testing.T, payload any) string {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return "eyJhbGciOiJFUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}

// enableTestAppleNotifications 配置 bundleId 并允许沙箱通知；客户端验单仍走本地映射。
func enableTestAppleNotifications(app *App) {
	app.AppleStore = &mockAppleStore{prefer: true, bundle: testAppleBundle}
}

func TestAppleJWSRootIsPinned(t *testing.T) {
	block, _ := pem.Decode([]byte(appleRootCAG3PEM))
	if block == nil {
		t.Fatal("root pem")
	}
	sum := sha256.Sum256(block.Bytes)
	if got := hex.EncodeToString(sum[:]); got != "63343abfb89a6a03ebb57e9b3f5fa7be7c4f5c756f3017b3a8c488c3653e9179" {
		t.Fatalf("root fingerprint %s", got)
	}
	if appleJWSRootPool.Equal(x509.NewCertPool()) {
		t.Fatal("root pool empty")
	}
}

func TestVerifyAppleJWS(t *testing.T) {
	c := defaultTestAppleChain()
	app := &App{appleJWSRoots: c.roots}
	payload := map[string]any{"notificationType": "TEST", "signedDate": time.Now().UnixMilli()}
	good := c.sign(t, "ES256", c.x5c, payload)
	if _, err := app.verifyAppleJWS(good); err != nil {
		t.Fatalf("valid jws: %v", err)
	}
	if _, err := (&App{}).verifyAppleJWS(good); err == nil {
		t.Fatal("default roots accepted a non-Apple chain")
	}

	other := newTestAppleChain(true, true)
	noLeaf := newTestAppleChain(false, true)
	noMid := newTestAppleChain(true, false)
	parts := strings.Split(good, ".")
	tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"notificationType":"REFUND"}`)) + "." + parts[2]
	cases := []struct {
		name  string
		roots *x509.CertPool
		jws   string
	}{
		{"unsigned", c.roots, unsignedAppleJWS(t, payload)},
		{"two parts", c.roots, parts[0] + "." + parts[1]},
		{"empty signature", c.roots, parts[0] + "." + parts[1] + "."},
		{"tampered payload", c.roots, tampered},
		{"alg none", c.roots, c.sign(t, "none", c.x5c, payload)},
		{"short chain", c.roots, c.sign(t, "ES256", c.x5c[:2], payload)},
		{"untrusted root", c.roots, other.sign(t, "ES256", other.x5c, payload)},
		{"swapped root", c.roots, other.sign(t, "ES256", []string{other.x5c[0], other.x5c[1], c.x5c[2]}, payload)},
		{"missing leaf oid", noLeaf.roots, noLeaf.sign(t, "ES256", noLeaf.x5c, payload)},
		{"missing intermediate oid", noMid.roots, noMid.sign(t, "ES256", noMid.x5c, payload)},
		{"outside validity", c.roots, c.sign(t, "ES256", c.x5c, map[string]any{"signedDate": time.Now().Add(48 * time.Hour).UnixMilli()})},
	}
	for _, tc := range cases {
		if _, err := (&App{appleJWSRoots: tc.roots}).verifyAppleJWS(tc.jws); err == nil {
			t.Errorf("%s: accepted", tc.name)
		}
	}
}

func TestAppleNotificationRejectsUntrusted(t *testing.T) {
	store, app, ts := newMergeApp(t)
	token, uid := registerUser(t, ts, store, "asnforge")
	product := fmt.Sprintf("test.asnforge.%d", time.Now().UnixNano())
	skuCode := insertPricedIAPSKU(t, store, "month_subscription", product, 3900, 5)
	order := create(t, ts, token, "/api/app/v1/iap/orders", map[string]any{"sku_code": skuCode})
	uuid, _ := order["order_uuid"].(string)
	txnID := fmt.Sprintf("txn-asnforge-%d", time.Now().UnixNano())

	type signer func(*testing.T, any) string
	note := func(nType, outerBundle, outerEnv, innerBundle, innerEnv string, outer, inner signer) map[string]any {
		return map[string]any{"signedPayload": outer(t, map[string]any{
			"notificationType": nType,
			"notificationUUID": "n-" + txnID,
			"data": map[string]any{
				"bundleId":    outerBundle,
				"environment": outerEnv,
				"signedTransactionInfo": inner(t, map[string]any{
					"transactionId": txnID, "originalTransactionId": txnID,
					"productId": product, "bundleId": innerBundle, "environment": innerEnv,
					"appAccountToken": uuid,
					"expiresDate":     time.Now().Add(30 * 24 * time.Hour).UnixMilli(),
				}),
			},
		})}
	}
	const path = "/api/app/v1/apple/notifications"
	const b, prod, sand = testAppleBundle, iapEnvProduction, iapEnvSandbox
	reject := func(name, want string, body map[string]any) {
		t.Helper()
		if msg, _ := call(t, ts, "", http.MethodPost, path, body); msg != want {
			t.Fatalf("%s: got %q want %q", name, msg, want)
		}
	}

	app.AppleStore = nil
	reject("unconfigured", "苹果 IAP 未配置", note("SUBSCRIBED", b, prod, b, prod, signedAppleJWS, signedAppleJWS))

	app.AppleStore = &mockAppleStore{real: true, bundle: b}
	reject("forged", "通知验签失败", note("SUBSCRIBED", b, prod, b, prod, unsignedAppleJWS, unsignedAppleJWS))
	reject("forged inner", "通知验签失败", note("SUBSCRIBED", b, prod, b, prod, signedAppleJWS, unsignedAppleJWS))
	reject("other app", "通知 Bundle ID 不匹配", note("SUBSCRIBED", "com.other", prod, "com.other", prod, signedAppleJWS, signedAppleJWS))
	reject("no bundle", "通知 Bundle ID 不匹配", note("SUBSCRIBED", "", prod, b, prod, signedAppleJWS, signedAppleJWS))
	reject("inner other app", "通知 Bundle ID 不匹配", note("SUBSCRIBED", b, prod, "com.other", prod, signedAppleJWS, signedAppleJWS))
	reject("sandbox", "通知环境不匹配", note("SUBSCRIBED", b, sand, b, sand, signedAppleJWS, signedAppleJWS))
	reject("inner sandbox", "通知环境不匹配", note("SUBSCRIBED", b, prod, b, sand, signedAppleJWS, signedAppleJWS))
	reject("no env", "通知环境不匹配", note("SUBSCRIBED", b, "", b, prod, signedAppleJWS, signedAppleJWS))

	var status string
	if err := store.QueryRow(t.Context(), `SELECT status FROM iap_orders WHERE uuid=$1`, uuid).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != iapStatusPending {
		t.Fatalf("order status after rejected notifications: %s", status)
	}

	out := create(t, ts, "", path, note("SUBSCRIBED", b, prod, b, prod, signedAppleJWS, signedAppleJWS))
	if out["action"] != "fulfilled" {
		t.Fatalf("valid notification: %#v", out)
	}
	for _, nType := range []string{"REFUND", "EXPIRED"} {
		reject(nType, "通知验签失败", note(nType, b, prod, b, prod, unsignedAppleJWS, unsignedAppleJWS))
	}
	if err := store.QueryRow(t.Context(), `SELECT status FROM subscriptions WHERE user_id=$1`, uid).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "active" {
		t.Fatalf("subscription status after forged revoke: %s", status)
	}

	// 默认信任根下，测试链签名同样被拒绝。
	prodApp := testApp(store)
	prodApp.appleJWSRoots = nil
	prodApp.AppleStore = app.AppleStore
	prodTS := httptest.NewServer(prodApp.Handler())
	t.Cleanup(prodTS.Close)
	if msg, _ := call(t, prodTS, "", http.MethodPost, path, note("REFUND", b, prod, b, prod, signedAppleJWS, signedAppleJWS)); msg != "通知验签失败" {
		t.Fatalf("default roots: %q", msg)
	}
}
