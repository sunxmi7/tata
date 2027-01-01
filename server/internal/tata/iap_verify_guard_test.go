package tata

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// fixtureAppleStore stands in for the App Store Server API in tests that cover
// fulfillment. It only knows transactions that test helpers recorded, so those
// tests run through the same verified path as production.
type fixtureAppleStore struct{ *mockAppleStore }

var fixtureAppleTxns sync.Map // transaction id -> appleStoreTxn

func newFixtureAppleStore() fixtureAppleStore {
	return fixtureAppleStore{&mockAppleStore{real: true}}
}

func recordFixtureAppleTxn(txn appleStoreTxn) {
	fixtureAppleTxns.Store(txn.TransactionID, txn)
}

func (fixtureAppleStore) GetTransaction(_ context.Context, transactionID, environmentHint string) (*appleStoreTxn, error) {
	v, ok := fixtureAppleTxns.Load(transactionID)
	if !ok {
		return nil, biz("苹果交易不存在")
	}
	txn := v.(appleStoreTxn)
	if txn.Environment == "" {
		txn.Environment = environmentHint
	}
	return &txn, nil
}

// verifyFixturePurchase records in as a confirmed Apple transaction and verifies it.
func verifyFixturePurchase(ctx context.Context, app *App, uid int64, in iapPurchase) (map[string]any, error) {
	txn := appleStoreTxn{
		TransactionID: in.TransactionID, OriginalTransactionID: in.OriginalTransactionID,
		ProductID: in.ProductID, ExpiresDate: in.ExpiresAt,
	}
	if in.PurchasedAt != nil {
		txn.PurchaseDate = *in.PurchasedAt
	}
	if in.AutoRenew {
		txn.TransactionReason = "RENEWAL"
	}
	recordFixtureAppleTxn(txn)
	return app.verifyPurchase(ctx, uid, in)
}

func assertNoIAPCredit(t *testing.T, store *Store, uid int64) {
	t.Helper()
	var orders, subs int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM iap_orders WHERE user_id=$1 AND verify_status='verified'`, uid).Scan(&orders); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM subscriptions WHERE user_id=$1`, uid).Scan(&subs); err != nil {
		t.Fatal(err)
	}
	if quota := quotaOf(t, store, uid); orders != 0 || subs != 0 || quota != 0 {
		t.Fatalf("unverified purchase credited: orders=%d subs=%d quota=%d", orders, subs, quota)
	}
}

func postAppleNotification(t *testing.T, ts *httptest.Server, body any) int {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(ts.URL+"/api/app/v1/apple/notifications", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	return res.StatusCode
}

func fixtureNotification(t *testing.T, nType string, txn map[string]any) map[string]any {
	t.Helper()
	return map[string]any{"signedPayload": fakeSignedTxn(t, map[string]any{
		"notificationType": nType,
		"notificationUUID": "guard-" + nType,
		"data":             map[string]any{"environment": "Production", "signedTransactionInfo": fakeSignedTxn(t, txn)},
	})}
}

func TestIAPRejectsPurchasesWithoutStoreVerification(t *testing.T) {
	store, app, ts := newMergeApp(t)
	token, uid := registerUser(t, ts, store, "iap-guard")
	stamp := time.Now().UnixNano()
	grant := 4
	appleProduct := fmt.Sprintf("test.guard.apple.%d", stamp)
	playProduct := fmt.Sprintf("test.guard.play.%d", stamp)
	skuCode := insertPricedIAPSKU(t, store, "month_subscription", appleProduct, 1990, grant)
	insertIAPSKU(t, store, "month_subscription", "subscription", "play", playProduct, &grant)
	order := create(t, ts, token, "/api/app/v1/iap/orders", map[string]any{"sku_code": skuCode})
	expires := time.Now().Add(30 * 24 * time.Hour).UTC()
	txn := fmt.Sprintf("txn-guard-%d", stamp)

	creds := AppleIAPConfig{Enabled: true, IssuerID: "issuer", KeyID: "key", PrivateKey: "key", BundleID: "com.tata.app"}
	cases := []struct {
		name, platform, product, want string
		client                        appleStoreClient
	}{
		{"no client", "app_store", appleProduct, "苹果 IAP 未配置", nil},
		{"default config", "app_store", appleProduct, "苹果 IAP 未配置", NewAppleStoreClient(AppleIAPConfig{RealVerify: true})},
		{"realVerify off", "app_store", appleProduct, "苹果 IAP 未配置", NewAppleStoreClient(creds)},
		{"invalid key", "app_store", appleProduct, "苹果 IAP 私钥无效", NewAppleStoreClient(func() AppleIAPConfig { c := creds; c.RealVerify = true; return c }())},
		{"play", "play", playProduct, "暂不支持 Play 验单", nil},
		{"play with apple on", "play", playProduct, "暂不支持 Play 验单", newFixtureAppleStore()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			app.AppleStore = c.client
			body := iapBody(c.platform, c.product, txn, txn, "forged", &expires)
			for _, path := range []string{"/api/app/v1/iap/verify", "/api/app/v1/iap/apple/purchase"} {
				if msg, _ := call(t, ts, token, http.MethodPost, path, body); msg != c.want {
					t.Fatalf("%s: got %q want %q", path, msg, c.want)
				}
			}
			restored := create(t, ts, token, "/api/app/v1/iap/restore", map[string]any{"purchases": []map[string]any{body}})
			row := restored["results"].([]any)[0].(map[string]any)
			if row["restore_outcome"] != "failed" || row["message"] != c.want {
				t.Fatalf("restore: %#v", row)
			}
			if c.platform == "app_store" {
				note := fixtureNotification(t, "SUBSCRIBED", map[string]any{
					"transactionId": txn, "productId": c.product,
					"appAccountToken": order["order_uuid"], "expiresDate": expires.UnixMilli(),
				})
				if status := postAppleNotification(t, ts, note); status != http.StatusServiceUnavailable {
					t.Fatalf("notification status %d want 503", status)
				}
			}
			assertNoIAPCredit(t, store, uid)
		})
	}
}

func TestIAPIgnoresClientAndNotificationClaims(t *testing.T) {
	store, app, ts := newMergeApp(t)
	token, uid := registerUser(t, ts, store, "iap-claims")
	stamp := time.Now().UnixNano()
	product := fmt.Sprintf("test.claims.%d", stamp)
	skuCode := insertPricedIAPSKU(t, store, "month_subscription", product, 1990, 4)
	order := create(t, ts, token, "/api/app/v1/iap/orders", map[string]any{"sku_code": skuCode})
	uuid := order["order_uuid"].(string)
	txn := fmt.Sprintf("txn-claims-%d", stamp)
	forgedEnd := time.Now().Add(3650 * 24 * time.Hour).UTC()
	note := fixtureNotification(t, "DID_RENEW", map[string]any{
		"transactionId": txn, "productId": product, "appAccountToken": uuid, "expiresDate": forgedEnd.UnixMilli(),
	})

	// A notification for a transaction Apple does not know credits nothing.
	app.AppleStore = &mockAppleStore{real: true}
	if status := postAppleNotification(t, ts, note); status != http.StatusServiceUnavailable {
		t.Fatalf("unknown notification status %d want 503", status)
	}

	// Config that cannot verify must not acknowledge the notification.
	app.AppleStore = nil
	if status := postAppleNotification(t, ts, note); status != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured notification status %d want 503", status)
	}

	// A real transaction that belongs to nobody cannot be claimed through a forged token.
	real := &appleStoreTxn{TransactionID: txn, OriginalTransactionID: txn, ProductID: product, PurchaseDate: time.Now().UTC()}
	app.AppleStore = &mockAppleStore{real: true, txn: real}
	if msg, _ := call(t, ts, "", http.MethodPost, "/api/app/v1/apple/notifications", note); msg != "通知与苹果交易不一致" {
		t.Fatalf("forged token: %q", msg)
	}
	assertNoIAPCredit(t, store, uid)

	// Apple sent no expiry, so the client's expiry must not fill it in.
	out := create(t, ts, token, "/api/app/v1/iap/verify", iapBody("app_store", product, txn, txn, "r", &forgedEnd))
	if out["verify_status"] != "failed" || out["verify_message"] != "订阅有效期缺失" {
		t.Fatalf("client expiry trusted: %#v", out)
	}
	assertNoIAPCredit(t, store, uid)

	// A genuine renewal is credited with Apple's expiry.
	realEnd := time.Now().Add(30 * 24 * time.Hour).UTC()
	real.AppAccountToken, real.ExpiresDate, real.TransactionReason = uuid, &realEnd, "RENEWAL"
	got := create(t, ts, "", "/api/app/v1/apple/notifications", note)
	snap, _ := got["order"].(map[string]any)
	if got["action"] != "fulfilled" || snap["credit_status"] != "credited" {
		t.Fatalf("renewal: %#v", got)
	}
	if end := mustTime(t, snap["period_end"]); end.Sub(realEnd).Abs() > time.Second {
		t.Fatalf("period_end %s want %s", end, realEnd)
	}
}
