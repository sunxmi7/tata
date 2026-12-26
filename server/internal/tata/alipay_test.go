package tata

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type mockAlipay struct {
	ready     bool
	appID     string
	seller    string
	orderStr  string
	query     *alipayTradeQueryResult
	queryErr  error
	verifyErr error
}

func (m *mockAlipay) Ready() bool      { return m != nil && m.ready }
func (m *mockAlipay) AppID() string    { return m.appID }
func (m *mockAlipay) SellerID() string { return m.seller }
func (m *mockAlipay) BuildAppPayOrderStr(outTradeNo, subject, totalAmount string) (string, error) {
	if m.orderStr != "" {
		return m.orderStr, nil
	}
	return "app_id=mock&out_trade_no=" + outTradeNo + "&total_amount=" + totalAmount + "&subject=" + subject, nil
}
func (m *mockAlipay) QueryTrade(ctx context.Context, outTradeNo string) (*alipayTradeQueryResult, error) {
	if m.queryErr != nil {
		return nil, m.queryErr
	}
	if m.query != nil {
		q := *m.query
		if q.OutTradeNo == "" {
			q.OutTradeNo = outTradeNo
		}
		return &q, nil
	}
	return &alipayTradeQueryResult{OutTradeNo: outTradeNo, TradeStatus: "WAIT_BUYER_PAY"}, nil
}
func (m *mockAlipay) VerifyNotify(values url.Values) error { return m.verifyErr }

type mockAppleStore struct {
	txn          *appleStoreTxn
	err          error
	real, prefer bool
	bundle       string
}

func (m *mockAppleStore) Ready() bool             { return true }
func (m *mockAppleStore) RealVerifyEnabled() bool { return m.real }
func (m *mockAppleStore) PreferSandbox() bool     { return m.prefer }
func (m *mockAppleStore) BundleID() string        { return m.bundle }
func (m *mockAppleStore) GetTransaction(ctx context.Context, transactionID, environmentHint string) (*appleStoreTxn, error) {
	if m.err != nil {
		return nil, m.err
	}
	if m.txn != nil {
		return m.txn, nil
	}
	return nil, biz("苹果交易不存在")
}

func insertPricedIAPSKU(t *testing.T, store *Store, kind, productID string, priceMinor, grant int) string {
	t.Helper()
	code := fmt.Sprintf("iap-pay-%d-%d", time.Now().UnixNano(), iapSKUSeq.Add(1))
	var g any
	if grant > 0 {
		g = grant
	}
	periodUnit := ""
	var periodCount any
	if kind == "month_subscription" {
		periodUnit = "month"
		periodCount = 1
	} else if kind == "year_subscription" {
		periodUnit = "year"
		periodCount = 1
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO iap_skus(code, kind, display_name, app_store_product_id, price_amount_minor, price_currency, quota_grant, period_unit, period_count)
		VALUES ($1,$2,'支付测试商品',$3,$4,'CNY',$5,$6,$7)`, code, kind, productID, priceMinor, g, periodUnit, periodCount); err != nil {
		t.Fatal(err)
	}
	return code
}

func TestAlipayPrepayNotifyQueryIdempotent(t *testing.T) {
	store, _ := newMergeServer(t)
	app := testApp(store)
	app.Alipay = &mockAlipay{
		ready: true, appID: "app-test", seller: "seller-1",
		orderStr: "signed-order-str",
		query: &alipayTradeQueryResult{
			TradeNo: "trade-from-query", TradeStatus: "TRADE_SUCCESS", TotalAmount: "6.00", AppID: "app-test",
		},
	}
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)

	email := fmt.Sprintf("alipay-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	uid := userIDByEmail(t, store, email)
	skuCode := insertPricedIAPSKU(t, store, "month_subscription", fmt.Sprintf("test.alipay.%d", time.Now().UnixNano()), 600, 60)

	prepay := create(t, ts, token, "/api/app/v1/iap/alipay/prepay", map[string]any{"sku_code": skuCode})
	if prepay["channel"] != "alipay" || prepay["status"] != "pending" || prepay["order_str"] != "signed-order-str" {
		t.Fatalf("prepay: %#v", prepay)
	}
	orderUUID, _ := prepay["order_uuid"].(string)
	outTradeNo, _ := prepay["out_trade_no"].(string)
	if orderUUID == "" || outTradeNo == "" || prepay["amount_minor"].(float64) != 600 {
		t.Fatalf("prepay fields: %#v", prepay)
	}

	form := url.Values{}
	form.Set("app_id", "app-test")
	form.Set("seller_id", "seller-1")
	tradeNo := fmt.Sprintf("trade-notify-%d", time.Now().UnixNano())
	form.Set("out_trade_no", outTradeNo)
	form.Set("trade_no", tradeNo)
	form.Set("trade_status", "TRADE_SUCCESS")
	form.Set("total_amount", "6.00")
	form.Set("sign", "x")
	form.Set("sign_type", "RSA2")
	res, err := http.Post(ts.URL+"/api/app/v1/payment/alipay/notify", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || string(body) != "success" {
		t.Fatalf("notify status=%d body=%s out=%s", res.StatusCode, body, outTradeNo)
	}

	var pack int
	if err := store.QueryRow(t.Context(), `SELECT quota_balance FROM quota_balances WHERE user_id=$1`, uid).Scan(&pack); err != nil {
		t.Fatal(err)
	}
	if pack != 60 {
		t.Fatalf("quota balance %d", pack)
	}
	var channel, status, authority string
	if err := store.QueryRow(t.Context(), `SELECT channel, status, verify_authority FROM iap_orders WHERE uuid=$1`, orderUUID).
		Scan(&channel, &status, &authority); err != nil {
		t.Fatal(err)
	}
	if channel != "alipay" || status != "paid" || authority != "alipay_notify" {
		t.Fatalf("order state %s %s %s", channel, status, authority)
	}

	again := create(t, ts, token, "/api/app/v1/iap/alipay/query", map[string]any{"order_uuid": orderUUID})
	if again["fulfilled"] != true || again["idempotent"] != true {
		t.Fatalf("query replay: %#v", again)
	}
	if err := store.QueryRow(t.Context(), `SELECT quota_balance FROM quota_balances WHERE user_id=$1`, uid).Scan(&pack); err != nil {
		t.Fatal(err)
	}
	if pack != 60 {
		t.Fatalf("double credit %d", pack)
	}
}

func TestAlipayQueryUnpaidThenCredit(t *testing.T) {
	store, _ := newMergeServer(t)
	app := testApp(store)
	mock := &mockAlipay{ready: true, appID: "app-test", orderStr: "signed-order-str"}
	app.Alipay = mock
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)

	email := fmt.Sprintf("alipay-q-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	uid := userIDByEmail(t, store, email)
	productID := fmt.Sprintf("test.alipay.q.%d", time.Now().UnixNano())
	skuCode := insertPricedIAPSKU(t, store, "month_subscription", productID, 600, 60)

	prepay := create(t, ts, token, "/api/app/v1/iap/alipay/prepay", map[string]any{"sku_code": skuCode})
	if prepay["channel"] != "alipay" || prepay["status"] != "pending" || prepay["currency"] != "CNY" {
		t.Fatalf("prepay: %#v", prepay)
	}
	if prepay["sku_code"] != skuCode || prepay["product_id"] != productID || prepay["total_amount"] != "6.00" {
		t.Fatalf("prepay fields: %#v", prepay)
	}
	if prepay["amount_minor"].(float64) != 600 || prepay["order_str"] != "signed-order-str" {
		t.Fatalf("prepay amount: %#v", prepay)
	}
	orderUUID, _ := prepay["order_uuid"].(string)
	outTradeNo, _ := prepay["out_trade_no"].(string)

	unpaid := create(t, ts, token, "/api/app/v1/iap/alipay/query", map[string]any{"out_trade_no": outTradeNo})
	if unpaid["fulfilled"] != false || unpaid["trade_status"] != "WAIT_BUYER_PAY" {
		t.Fatalf("unpaid: %#v", unpaid)
	}
	if unpaid["order_uuid"] != orderUUID || unpaid["out_trade_no"] != outTradeNo {
		t.Fatalf("unpaid ids: %#v", unpaid)
	}
	if _, ok := unpaid["order"]; ok {
		t.Fatalf("unpaid includes order: %#v", unpaid)
	}

	tradeNo := fmt.Sprintf("trade-query-%d", time.Now().UnixNano())
	mock.query = &alipayTradeQueryResult{
		TradeNo: tradeNo, TradeStatus: "TRADE_SUCCESS", TotalAmount: "6.00", AppID: "app-test",
	}
	paid := create(t, ts, token, "/api/app/v1/iap/alipay/query", map[string]any{"order_uuid": orderUUID})
	if paid["fulfilled"] != true || paid["idempotent"] != false || paid["trade_status"] != "TRADE_SUCCESS" {
		t.Fatalf("paid: %#v", paid)
	}
	order, _ := paid["order"].(map[string]any)
	if order == nil || order["credit_status"] != "credited" || order["status"] != "paid" || order["channel"] != "alipay" {
		t.Fatalf("order: %#v", paid)
	}
	if order["idempotent"] != false || order["verify_authority"] != "alipay_notify" || order["source"] != "alipay" {
		t.Fatalf("order meta: %#v", order)
	}
	if order["credited_quota"].(float64) != 60 || order["store_transaction_id"] != tradeNo {
		t.Fatalf("credit: %#v", order)
	}
	var pack int
	if err := store.QueryRow(t.Context(), `SELECT quota_balance FROM quota_balances WHERE user_id=$1`, uid).Scan(&pack); err != nil {
		t.Fatal(err)
	}
	if pack != 60 {
		t.Fatalf("quota %d", pack)
	}

	again := create(t, ts, token, "/api/app/v1/iap/alipay/query", map[string]any{"order_uuid": orderUUID})
	if again["fulfilled"] != true || again["idempotent"] != true || again["trade_status"] != "TRADE_SUCCESS" {
		t.Fatalf("replay: %#v", again)
	}
	if err := store.QueryRow(t.Context(), `SELECT quota_balance FROM quota_balances WHERE user_id=$1`, uid).Scan(&pack); err != nil {
		t.Fatal(err)
	}
	if pack != 60 {
		t.Fatalf("double credit %d", pack)
	}
}

func TestAlipayQueryGatewayErrorHidesAlipayMessage(t *testing.T) {
	store, _ := newMergeServer(t)
	app := testApp(store)
	app.Alipay = &mockAlipay{
		ready: true, appID: "app-test", orderStr: "signed-order-str",
		queryErr: &alipayGatewayError{
			SubCode: "isv.invalid-signature",
			SubMsg:  "验签出错，建议检查签名字符串或签名私钥与应用公钥是否匹配",
		},
	}
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)

	email := fmt.Sprintf("alipay-q-sign-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	skuCode := insertPricedIAPSKU(t, store, "month_subscription", fmt.Sprintf("test.alipay.qsign.%d", time.Now().UnixNano()), 600, 60)
	prepay := create(t, ts, token, "/api/app/v1/iap/alipay/prepay", map[string]any{"sku_code": skuCode})
	orderUUID, _ := prepay["order_uuid"].(string)

	msg, raw := call(t, ts, token, http.MethodPost, "/api/app/v1/iap/alipay/query", map[string]any{"order_uuid": orderUUID})
	if msg != "支付宝查单失败" {
		t.Fatalf("query message=%q body=%s", msg, raw)
	}
	if strings.Contains(string(raw), "验签出错") || strings.Contains(string(raw), "isv.invalid-signature") {
		t.Fatalf("leaked alipay error: %s", raw)
	}
}

func TestAlipayNotifyRejectsBadAmount(t *testing.T) {
	store, _ := newMergeServer(t)
	app := testApp(store)
	app.Alipay = &mockAlipay{ready: true, appID: "app-test"}
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)
	email := fmt.Sprintf("alipay-amt-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	skuCode := insertPricedIAPSKU(t, store, "month_subscription", fmt.Sprintf("test.alipay.amt.%d", time.Now().UnixNano()), 600, 60)
	prepay := create(t, ts, token, "/api/app/v1/iap/alipay/prepay", map[string]any{"sku_code": skuCode})
	outTradeNo, _ := prepay["out_trade_no"].(string)
	form := url.Values{}
	form.Set("app_id", "app-test")
	form.Set("out_trade_no", outTradeNo)
	form.Set("trade_no", "t-bad")
	form.Set("trade_status", "TRADE_SUCCESS")
	form.Set("total_amount", "0.01")
	form.Set("sign", "x")
	res, err := http.Post(ts.URL+"/api/app/v1/payment/alipay/notify", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(body) == "success" {
		t.Fatal("tampered amount should fail")
	}
}

func TestAlipayGatewayIsAuthoritative(t *testing.T) {
	sandbox := "https://openapi-sandbox.dl.alipaydev.com/gateway.do"
	client := NewAlipayClient(AlipayConfig{
		Enabled: true, AppID: "x", PrivateKey: "y", AlipayPublicKey: "z",
		NotifyURL: "https://example.com/n", Gateway: sandbox,
	})
	if client.cfg.Gateway != sandbox {
		t.Fatalf("gateway=%s want %s", client.cfg.Gateway, sandbox)
	}
	prod := NewAlipayClient(AlipayConfig{
		Enabled: true, AppID: "x", PrivateKey: "y", AlipayPublicKey: "z",
		NotifyURL: "https://example.com/n",
	})
	if prod.cfg.Gateway != "https://openapi.alipay.com/gateway.do" {
		t.Fatalf("empty gateway default=%s", prod.cfg.Gateway)
	}
}

func TestAlipayRSA2SignVerifyRoundtrip(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	client := NewAlipayClient(AlipayConfig{
		Enabled: true, AppID: "202100000", PrivateKey: string(privPEM), AlipayPublicKey: string(pubPEM),
		NotifyURL: "https://example.com/notify", Gateway: "https://openapi.alipaydev.com/gateway.do",
	})
	if !client.Ready() {
		t.Fatal("ready")
	}
	orderStr, err := client.BuildAppPayOrderStr("Tout1", "测试商品", "6.00")
	if err != nil || !strings.Contains(orderStr, "sign=") {
		t.Fatalf("orderStr err=%v %s", err, orderStr)
	}
	values := url.Values{}
	values.Set("app_id", "202100000")
	values.Set("out_trade_no", "Tout1")
	values.Set("total_amount", "6.00")
	values.Set("trade_status", "TRADE_SUCCESS")
	content := alipaySignContent(values)
	sum := sha256.Sum256([]byte(content))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	values.Set("sign", base64.StdEncoding.EncodeToString(sig))
	values.Set("sign_type", "RSA2")
	if err := client.VerifyNotify(values); err != nil {
		t.Fatal(err)
	}
	values.Set("total_amount", "0.01")
	if err := client.VerifyNotify(values); err == nil {
		t.Fatal("expected verify fail after tamper")
	}
}

func TestAlipayQueryTradeNotExistIsUnpaid(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"alipay_trade_query_response":{"code":"40004","msg":"Business Failed","sub_code":"ACQ.TRADE_NOT_EXIST","sub_msg":"交易不存在"}}`)
	}))
	t.Cleanup(srv.Close)
	client := NewAlipayClient(AlipayConfig{
		Enabled: true, AppID: "902100000", PrivateKey: string(privPEM), AlipayPublicKey: string(pubPEM),
		NotifyURL: "https://example.com/notify", Gateway: srv.URL,
	})
	client.http = srv.Client()
	got, err := client.QueryTrade(context.Background(), "Tmissing")
	if err != nil {
		t.Fatal(err)
	}
	if got.TradeStatus != "TRADE_NOT_EXIST" || got.OutTradeNo != "Tmissing" {
		t.Fatalf("missing trade: %#v", got)
	}
}

func TestAlipayQueryAcceptsWrappedAndErrorBodies(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	bodies := []string{
		`{"alipay_trade_query_response":"{\"code\":\"40004\",\"msg\":\"Business Failed\",\"sub_code\":\"ACQ.TRADE_NOT_EXIST\",\"sub_msg\":\"交易不存在\"}","sign":"x"}`,
		`alipay_trade_query_response=%7B%22code%22%3A%2240004%22%2C%22msg%22%3A%22Business%20Failed%22%2C%22sub_code%22%3A%22ACQ.TRADE_NOT_EXIST%22%2C%22sub_msg%22%3A%22%E4%BA%A4%E6%98%93%E4%B8%8D%E5%AD%98%E5%9C%A8%22%7D&sign=x`,
	}
	for _, body := range bodies {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, body)
		}))
		client := NewAlipayClient(AlipayConfig{
			Enabled: true, AppID: "902100000", PrivateKey: string(privPEM), AlipayPublicKey: string(pubPEM),
			NotifyURL: "https://example.com/notify", Gateway: srv.URL,
		})
		client.http = srv.Client()
		got, qerr := client.QueryTrade(context.Background(), "Twrapped")
		srv.Close()
		if qerr != nil {
			t.Fatal(qerr)
		}
		if got.TradeStatus != "TRADE_NOT_EXIST" || got.SubCode != "ACQ.TRADE_NOT_EXIST" {
			t.Fatalf("wrapped: %#v", got)
		}
	}
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"error_response":{"code":"40002","msg":"Invalid Arguments","sub_code":"isv.invalid-signature","sub_msg":"无效签名"}}`)
	}))
	t.Cleanup(errSrv.Close)
	client := NewAlipayClient(AlipayConfig{
		Enabled: true, AppID: "902100000", PrivateKey: string(privPEM), AlipayPublicKey: string(pubPEM),
		NotifyURL: "https://example.com/notify", Gateway: errSrv.URL,
	})
	client.http = errSrv.Client()
	_, qerr := client.QueryTrade(context.Background(), "Tbad")
	var ge *alipayGatewayError
	if !errors.As(qerr, &ge) || ge.SubCode != "isv.invalid-signature" || ge.SubMsg != "无效签名" {
		t.Fatalf("error_response: %v", qerr)
	}
}

func TestCreateOrderAppleSkeleton(t *testing.T) {
	store, ts := newMergeServer(t)
	email := fmt.Sprintf("create-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	product := fmt.Sprintf("test.create.%d", time.Now().UnixNano())
	skuCode := insertPricedIAPSKU(t, store, "month_subscription", product, 3900, 10)
	out := create(t, ts, token, "/api/app/v1/iap/orders", map[string]any{"sku_code": skuCode, "channel": "apple_iap"})
	if out["channel"] != "apple_iap" || out["status"] != "pending" || out["product_id"] != product {
		t.Fatalf("create: %#v", out)
	}
	if out["order_uuid"] == "" {
		t.Fatal("missing uuid")
	}
}

func TestAppleNotificationRefund(t *testing.T) {
	store, ts := newMergeServer(t)
	email := fmt.Sprintf("asn-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	grant := 4
	product := fmt.Sprintf("test.asn.%d", time.Now().UnixNano())
	insertIAPSKU(t, store, "month_subscription", "subscription", "app_store", product, &grant)
	txn := fmt.Sprintf("txn-asn-%d", time.Now().UnixNano())
	expires := time.Now().Add(30 * 24 * time.Hour).UTC()
	_ = create(t, ts, token, "/api/app/v1/iap/verify", iapBody("app_store", product, txn, "orig-"+txn, "receipt-"+txn, &expires))

	payload := map[string]any{
		"notificationType": "REFUND",
		"notificationUUID": "uuid-1",
		"data": map[string]any{
			"bundleId":    "com.tata.app",
			"environment": "Sandbox",
			"signedTransactionInfo": fakeSignedTxn(t, map[string]any{
				"transactionId": txn, "originalTransactionId": "orig-" + txn,
				"productId": product, "bundleId": "com.tata.app", "environment": "Sandbox",
			}),
		},
	}
	outer := fakeSignedTxn(t, payload)
	out := create(t, ts, "", "/api/app/v1/apple/notifications", map[string]any{"signedPayload": outer})
	if out["action"] != "refunded" {
		t.Fatalf("asn: %#v", out)
	}
	var status string
	if err := store.QueryRow(t.Context(), `SELECT status FROM iap_orders WHERE store_transaction_id=$1`, txn).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "refunded" {
		t.Fatalf("status %s", status)
	}
}

func TestRealVerifyUsesAppleProductID(t *testing.T) {
	store, _ := newMergeServer(t)
	grant := 3
	product := fmt.Sprintf("test.real.%d", time.Now().UnixNano())
	_ = insertPricedIAPSKU(t, store, "month_subscription", product, 3900, grant)
	app := testApp(store)
	txn := fmt.Sprintf("txn-real-%d", time.Now().UnixNano())
	expires := time.Now().Add(30 * 24 * time.Hour).UTC()
	app.AppleStore = &mockAppleStore{
		real: true, bundle: "com.tata.app",
		txn: &appleStoreTxn{
			TransactionID: txn, OriginalTransactionID: txn, ProductID: product,
			BundleID: "com.tata.app", Environment: "Sandbox", PurchaseDate: time.Now().UTC(),
			ExpiresDate: &expires,
		},
	}
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)
	email := fmt.Sprintf("real-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	body := map[string]any{
		"platform": "app_store", "product_id": "wrong.product",
		"transaction_id": txn, "original_transaction_id": txn, "environment": "Sandbox",
	}
	out := create(t, ts, token, "/api/app/v1/iap/verify", body)
	if out["verify_status"] != "verified" || out["product_id"] != product || out["verify_authority"] != "app_store_api" {
		t.Fatalf("real verify: %#v", out)
	}
	if out["environment"] != "Sandbox" || out["credited_quota"].(float64) != 3 {
		t.Fatalf("credit: %#v", out)
	}
	longTxn := txn + "-long"
	app.AppleStore = &mockAppleStore{
		real: true, bundle: "com.tata.app",
		txn: &appleStoreTxn{
			TransactionID: longTxn, OriginalTransactionID: longTxn, ProductID: product,
			BundleID: "com.tata.app", Environment: "Sandbox", PurchaseDate: time.Now().UTC(),
			ExpiresDate: &expires,
		},
	}
	longBody := map[string]any{
		"platform": "app_store", "product_id": product,
		"transaction_id": longTxn, "environment": "Sandbox",
		"receipt": strings.Repeat("a", 9000),
	}
	longOut := create(t, ts, token, "/api/app/v1/iap/verify", longBody)
	gotGrant, _ := longOut["grant_result"].(string)
	if longOut["verify_status"] != "verified" || (gotGrant != "granted" && gotGrant != "already_processed") {
		t.Fatalf("long receipt: %#v", longOut)
	}
}

func TestCreateThenPurchaseWithOrderUUID(t *testing.T) {
	store, ts := newMergeServer(t)
	email := fmt.Sprintf("cup-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	product := fmt.Sprintf("test.cup.%d", time.Now().UnixNano())
	skuCode := insertPricedIAPSKU(t, store, "month_subscription", product, 3900, 5)
	created := create(t, ts, token, "/api/app/v1/iap/orders", map[string]any{"sku_code": skuCode})
	uuid, _ := created["order_uuid"].(string)
	gotProduct, _ := created["product_id"].(string)
	if gotProduct != product {
		t.Fatalf("product: %#v", created)
	}
	txn := fmt.Sprintf("txn-cup-%d", time.Now().UnixNano())
	expires := time.Now().Add(30 * 24 * time.Hour).UTC()
	body := iapBody("app_store", product, txn, txn, "receipt-cup", &expires)
	body["order_uuid"] = uuid
	out := create(t, ts, token, "/api/app/v1/iap/apple/purchase", body)
	if out["order_uuid"] != uuid || out["verify_status"] != "verified" || out["channel"] != "apple_iap" {
		t.Fatalf("purchase: %#v", out)
	}
	var n int
	_ = store.QueryRow(t.Context(), `SELECT count(*) FROM iap_orders WHERE uuid=$1`, uuid).Scan(&n)
	if n != 1 {
		t.Fatalf("orders %d", n)
	}
}

func TestAlipayYearDuringMonthStacksFullYear(t *testing.T) {
	store, _ := newMergeServer(t)
	app := testApp(store)
	app.Alipay = &mockAlipay{
		ready: true, appID: "app-test", seller: "seller-1", orderStr: "signed-order-str",
	}
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)

	email := fmt.Sprintf("alipay-month-year-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	uid := userIDByEmail(t, store, email)
	monthCode := insertPricedIAPSKU(t, store, "month_subscription", fmt.Sprintf("test.alipay.m2y.month.%d", time.Now().UnixNano()), 3900, 100)
	yearCode := insertPricedIAPSKU(t, store, "year_subscription", fmt.Sprintf("test.alipay.m2y.year.%d", time.Now().UnixNano()), 8800, 1500)

	pay := func(skuCode, amount, trade string) {
		t.Helper()
		prepay := create(t, ts, token, "/api/app/v1/iap/alipay/prepay", map[string]any{"sku_code": skuCode})
		outTradeNo, _ := prepay["out_trade_no"].(string)
		form := url.Values{}
		form.Set("app_id", "app-test")
		form.Set("seller_id", "seller-1")
		form.Set("out_trade_no", outTradeNo)
		form.Set("trade_no", trade)
		form.Set("trade_status", "TRADE_SUCCESS")
		form.Set("total_amount", amount)
		form.Set("sign", "x")
		form.Set("sign_type", "RSA2")
		res, err := http.Post(ts.URL+"/api/app/v1/payment/alipay/notify", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || string(body) != "success" {
			t.Fatalf("notify %s status=%d body=%s", trade, res.StatusCode, body)
		}
	}
	pay(monthCode, "39.00", fmt.Sprintf("trade-month-%d", time.Now().UnixNano()))
	if quotaOf(t, store, uid) != 100 {
		t.Fatalf("month quota %d", quotaOf(t, store, uid))
	}
	var monthEnd time.Time
	if err := store.QueryRow(t.Context(), `SELECT expires_at FROM subscriptions WHERE user_id=$1`, uid).Scan(&monthEnd); err != nil {
		t.Fatal(err)
	}
	pay(yearCode, "88.00", fmt.Sprintf("trade-year-%d", time.Now().UnixNano()))
	if quotaOf(t, store, uid) != 100 {
		t.Fatalf("quota changed before year starts: %d", quotaOf(t, store, uid))
	}
	var kind, pendingKind string
	var expires, pendingExp time.Time
	if err := store.QueryRow(t.Context(), `SELECT sku_kind, pending_sku_kind, expires_at, pending_expires_at FROM subscriptions WHERE user_id=$1`, uid).
		Scan(&kind, &pendingKind, &expires, &pendingExp); err != nil {
		t.Fatal(err)
	}
	if kind != "month" || pendingKind != "year" {
		t.Fatalf("schedule kind=%s pending=%s", kind, pendingKind)
	}
	if expires.Sub(monthEnd).Abs() > time.Minute {
		t.Fatalf("month end moved: %s", expires)
	}
	wantEnd := monthEnd.AddDate(1, 0, 0)
	if pendingExp.Sub(wantEnd).Abs() > time.Minute {
		t.Fatalf("year stacked to %s, want %s", pendingExp, wantEnd)
	}
	pref := listOne(t, ts, token, "/api/app/v1/deck-preference")
	pass, _ := pref["year_pass"].(map[string]any)
	if pass["active"] == true || pass["pending"] != true {
		t.Fatalf("year pass before roll: %#v", pass)
	}

	if _, err := store.Exec(t.Context(), `UPDATE subscriptions SET expires_at=now() - interval '1 minute' WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	tx, err := store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := rollDueSubscription(t.Context(), tx, uid); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if quotaOf(t, store, uid) != 1500 {
		t.Fatalf("rolled balance %d", quotaOf(t, store, uid))
	}
	if err := store.QueryRow(t.Context(), `SELECT sku_kind, pending_sku_kind, expires_at FROM subscriptions WHERE user_id=$1`, uid).
		Scan(&kind, &pendingKind, &expires); err != nil {
		t.Fatal(err)
	}
	if kind != "year" || pendingKind != "" {
		t.Fatalf("after roll kind=%s pending=%s", kind, pendingKind)
	}
	if expires.Sub(wantEnd).Abs() > time.Minute {
		t.Fatalf("rolled expiry %s want %s", expires, wantEnd)
	}
}

func TestAlipayMonthDuringYearIsDeferred(t *testing.T) {
	store, _ := newMergeServer(t)
	app := testApp(store)
	app.Alipay = &mockAlipay{
		ready: true, appID: "app-test", seller: "seller-1", orderStr: "signed-order-str",
	}
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)

	email := fmt.Sprintf("alipay-year-month-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	uid := userIDByEmail(t, store, email)
	setMember(t, store, uid, "year")
	yearEnd := time.Now().Add(400 * 24 * time.Hour).UTC()
	if _, err := store.Exec(t.Context(), `UPDATE subscriptions SET expires_at=$2 WHERE user_id=$1`, uid, yearEnd); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO quota_balances(user_id, quota_balance) VALUES ($1,1550)
		ON CONFLICT (user_id) DO UPDATE SET quota_balance=1550`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO quota_lots(user_id, source, total, remaining, expires_at, reason)
		VALUES ($1,'subscription',1550,1550,$2,'iap_period_refresh')`, uid, yearEnd); err != nil {
		t.Fatal(err)
	}
	skuCode := insertPricedIAPSKU(t, store, "month_subscription", fmt.Sprintf("test.alipay.month.%d", time.Now().UnixNano()), 3900, 100)
	prepay := create(t, ts, token, "/api/app/v1/iap/alipay/prepay", map[string]any{"sku_code": skuCode})
	orderUUID, _ := prepay["order_uuid"].(string)
	outTradeNo, _ := prepay["out_trade_no"].(string)

	form := url.Values{}
	form.Set("app_id", "app-test")
	form.Set("seller_id", "seller-1")
	form.Set("out_trade_no", outTradeNo)
	form.Set("trade_no", fmt.Sprintf("trade-month-%d", time.Now().UnixNano()))
	form.Set("trade_status", "TRADE_SUCCESS")
	form.Set("total_amount", "39.00")
	form.Set("sign", "x")
	form.Set("sign_type", "RSA2")
	res, err := http.Post(ts.URL+"/api/app/v1/payment/alipay/notify", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || string(body) != "success" {
		t.Fatalf("notify status=%d body=%s", res.StatusCode, body)
	}

	queried := create(t, ts, token, "/api/app/v1/iap/alipay/query", map[string]any{"order_uuid": orderUUID})
	order, _ := queried["order"].(map[string]any)
	if order["credit_status"] != "deferred" {
		t.Fatalf("credit: %#v", order["credit_status"])
	}
	periodStart, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(order["period_start"]))
	if periodStart.Sub(yearEnd).Abs() > time.Minute {
		t.Fatalf("period_start %v want year end %s", order["period_start"], yearEnd)
	}
	if quotaOf(t, store, uid) != 1550 {
		t.Fatalf("balance changed: %d", quotaOf(t, store, uid))
	}
	var kind, pendingKind string
	var expires, pendingExp time.Time
	var subs int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM subscriptions WHERE user_id=$1 AND status='active'`, uid).Scan(&subs); err != nil {
		t.Fatal(err)
	}
	if subs != 1 {
		t.Fatalf("active subscriptions %d", subs)
	}
	if err := store.QueryRow(t.Context(), `SELECT sku_kind, pending_sku_kind, expires_at, pending_expires_at FROM subscriptions WHERE user_id=$1`, uid).
		Scan(&kind, &pendingKind, &expires, &pendingExp); err != nil {
		t.Fatal(err)
	}
	if kind != "year" || pendingKind != "month" {
		t.Fatalf("schedule kind=%s pending=%s", kind, pendingKind)
	}
	if expires.Sub(yearEnd).Abs() > time.Minute {
		t.Fatalf("year end moved: %s", expires)
	}
	if pendingExp.Before(expires.AddDate(0, 1, 0).Add(-time.Hour)) {
		t.Fatalf("month not queued after year: %s vs %s", pendingExp, expires)
	}
	quota := listOne(t, ts, token, "/api/app/v1/iap/entitlements")
	member, _ := quota["membership"].(map[string]any)
	if member["sku_kind"] != "year" || member["pending_sku_kind"] != "month" {
		t.Fatalf("entitlement: %#v", member)
	}

	if _, err := store.Exec(t.Context(), `UPDATE subscriptions SET expires_at=now() - interval '1 minute' WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	tx, err := store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := rollDueSubscription(t.Context(), tx, uid); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if quotaOf(t, store, uid) != 100 {
		t.Fatalf("rolled balance %d", quotaOf(t, store, uid))
	}
	var left int
	if err := store.QueryRow(t.Context(), `SELECT COALESCE(SUM(remaining),0) FROM quota_lots WHERE user_id=$1 AND reason='iap_period_refresh' AND total=1550`, uid).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("year quota still live %d", left)
	}
	if err := store.QueryRow(t.Context(), `SELECT sku_kind, pending_sku_kind FROM subscriptions WHERE user_id=$1`, uid).Scan(&kind, &pendingKind); err != nil {
		t.Fatal(err)
	}
	if kind != "month" || pendingKind != "" {
		t.Fatalf("after roll kind=%s pending=%s", kind, pendingKind)
	}
}

func TestMembershipSixWays(t *testing.T) {
	store, ts := newMergeServer(t)
	monthProduct := "tarot.himoou.member.month"
	yearProduct := "tarot.himoou.member.year"

	t.Run("ios", func(t *testing.T) {
		buy := func(token, original, product string, end time.Time) map[string]any {
			t.Helper()
			txn := fmt.Sprintf("%s-%d", product, time.Now().UnixNano())
			return create(t, ts, token, "/api/app/v1/iap/verify", iapBody("app_store", product, txn, original, "r-"+txn, &end))
		}
		user := func(name string) (string, int64, string) {
			t.Helper()
			token, uid := registerUser(t, ts, store, name)
			return token, uid, "orig-" + name + fmt.Sprint(time.Now().UnixNano())
		}
		close := func(got, want time.Time) {
			t.Helper()
			if got.Sub(want).Abs() > time.Minute {
				t.Fatalf("got %s want %s", got, want)
			}
		}

		t.Run("非会员买月卡", func(t *testing.T) {
			token, uid, original := user("ios-new-month")
			end := time.Now().Add(30 * 24 * time.Hour).UTC()
			out := buy(token, original, monthProduct, end)
			if out["credit_status"] != "credited" || quotaOf(t, store, uid) != 960 {
				t.Fatalf("out=%v quota=%d", out["credit_status"], quotaOf(t, store, uid))
			}
			kind, pending, exp, _, ok := membershipOf(t, store, uid)
			if kind != "month" || ok || pending != "" {
				t.Fatalf("kind=%s pending=%s ok=%v", kind, pending, ok)
			}
			close(exp, end)
		})
		t.Run("非会员买年卡", func(t *testing.T) {
			token, uid, original := user("ios-new-year")
			end := time.Now().Add(370 * 24 * time.Hour).UTC()
			out := buy(token, original, yearProduct, end)
			if out["credit_status"] != "credited" || quotaOf(t, store, uid) != 11200 {
				t.Fatalf("out=%v quota=%d", out["credit_status"], quotaOf(t, store, uid))
			}
			kind, pending, exp, _, ok := membershipOf(t, store, uid)
			if kind != "year" || ok || pending != "" {
				t.Fatalf("kind=%s pending=%s", kind, pending)
			}
			close(exp, end)
		})
		t.Run("月卡买月卡", func(t *testing.T) {
			token, uid, original := user("ios-month-month")
			first := time.Now().Add(20 * 24 * time.Hour).UTC()
			if buy(token, original, monthProduct, first)["credit_status"] != "credited" {
				t.Fatal("first month")
			}
			second := time.Now().Add(40 * 24 * time.Hour).UTC()
			out := buy(token, original, monthProduct, second)
			if out["credit_status"] != "deferred" || quotaOf(t, store, uid) != 960 {
				t.Fatalf("out=%v quota=%d", out["credit_status"], quotaOf(t, store, uid))
			}
			kind, pending, exp, pendExp, ok := membershipOf(t, store, uid)
			if kind != "month" || pending != "month" || !ok {
				t.Fatalf("kind=%s pending=%s", kind, pending)
			}
			close(exp, first)
			close(pendExp, second)
		})
		t.Run("过期年交易不覆盖有效月卡", func(t *testing.T) {
			token, uid, original := user("ios-expired-year")
			monthEnd := time.Now().Add(20 * 24 * time.Hour).UTC()
			if buy(token, original, monthProduct, monthEnd)["credit_status"] != "credited" {
				t.Fatal("month")
			}
			past := time.Now().Add(-6 * time.Hour).UTC()
			out := buy(token, original, yearProduct, past)
			if out["credit_status"] != "skipped_expired" || out["verify_status"] != "verified" {
				t.Fatalf("expired year: %#v", out)
			}
			if err := expireQuotaLots(t.Context(), store, uid); err != nil {
				t.Fatal(err)
			}
			if quotaOf(t, store, uid) != 960 {
				t.Fatalf("quota wiped: %d", quotaOf(t, store, uid))
			}
			kind, pending, exp, _, ok := membershipOf(t, store, uid)
			if kind != "month" || pending != "" || ok {
				t.Fatalf("kind=%s pending=%s hasPending=%v", kind, pending, ok)
			}
			close(exp, monthEnd)
			ent := listOne(t, ts, token, "/api/app/v1/iap/entitlements")
			if ent["is_member"] != true {
				t.Fatalf("entitlements: %#v", ent["membership"])
			}
		})
		t.Run("月卡买年卡", func(t *testing.T) {
			token, uid, original := user("ios-month-year")
			monthEnd := time.Now().Add(20 * 24 * time.Hour).UTC()
			buy(token, original, monthProduct, monthEnd)
			yearEnd := time.Now().Add(400 * 24 * time.Hour).UTC()
			out := buy(token, original, yearProduct, yearEnd)
			if out["credit_status"] != "deferred" || quotaOf(t, store, uid) != 960 {
				t.Fatalf("out=%v quota=%d", out["credit_status"], quotaOf(t, store, uid))
			}
			kind, pending, exp, pendExp, ok := membershipOf(t, store, uid)
			if kind != "month" || pending != "year" || !ok {
				t.Fatalf("kind=%s pending=%s", kind, pending)
			}
			close(exp, monthEnd)
			want := monthEnd.AddDate(1, 0, 0)
			if yearEnd.After(want) {
				want = yearEnd
			}
			close(pendExp, want)
		})
		t.Run("年卡买月卡", func(t *testing.T) {
			token, uid, original := user("ios-year-month")
			yearEnd := time.Now().Add(300 * 24 * time.Hour).UTC()
			buy(token, original, yearProduct, yearEnd)
			monthEnd := time.Now().Add(30 * 24 * time.Hour).UTC()
			out := buy(token, original, monthProduct, monthEnd)
			if out["credit_status"] != "none" || out["verify_message"] != "票据有效期未超过当前会员" || quotaOf(t, store, uid) != 11200 {
				t.Fatalf("out=%v quota=%d msg=%v", out["credit_status"], quotaOf(t, store, uid), out["verify_message"])
			}
			kind, pending, exp, _, ok := membershipOf(t, store, uid)
			if kind != "year" || pending != "" || ok {
				t.Fatalf("kind=%s pending=%s hasPending=%v", kind, pending, ok)
			}
			close(exp, yearEnd)
		})
		t.Run("年卡买年卡", func(t *testing.T) {
			token, uid, original := user("ios-year-year")
			first := time.Now().Add(200 * 24 * time.Hour).UTC()
			buy(token, original, yearProduct, first)
			second := time.Now().Add(500 * 24 * time.Hour).UTC()
			out := buy(token, original, yearProduct, second)
			if out["credit_status"] != "deferred" || quotaOf(t, store, uid) != 11200 {
				t.Fatalf("out=%v quota=%d", out["credit_status"], quotaOf(t, store, uid))
			}
			kind, pending, exp, pendExp, ok := membershipOf(t, store, uid)
			if kind != "year" || pending != "year" || !ok {
				t.Fatalf("kind=%s pending=%s", kind, pending)
			}
			close(exp, first)
			close(pendExp, second)
		})
	})

	t.Run("alipay", func(t *testing.T) {
		app := testApp(store)
		app.Alipay = &mockAlipay{ready: true, appID: "app-test", seller: "seller-1", orderStr: "signed-order-str"}
		ats := httptest.NewServer(app.Handler())
		t.Cleanup(ats.Close)
		var tradeSeq int
		pay := func(token, sku string, priceMinor int, amount string) {
			t.Helper()
			tradeSeq++
			prepay := create(t, ats, token, "/api/app/v1/iap/alipay/prepay", map[string]any{"sku_code": sku})
			outTradeNo, _ := prepay["out_trade_no"].(string)
			form := url.Values{}
			form.Set("app_id", "app-test")
			form.Set("seller_id", "seller-1")
			form.Set("out_trade_no", outTradeNo)
			form.Set("trade_no", fmt.Sprintf("six-%d-%d", time.Now().UnixNano(), tradeSeq))
			form.Set("trade_status", "TRADE_SUCCESS")
			form.Set("total_amount", amount)
			form.Set("sign", "x")
			form.Set("sign_type", "RSA2")
			res, err := http.Post(ats.URL+"/api/app/v1/payment/alipay/notify", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode != 200 || string(body) != "success" {
				t.Fatalf("notify status=%d body=%s", res.StatusCode, body)
			}
			_ = priceMinor
		}
		user := func(name string) (string, int64, string, string) {
			t.Helper()
			email := fmt.Sprintf("%s-%d@tata.local", name, time.Now().UnixNano())
			token := register(t, ats, email)
			uid := userIDByEmail(t, store, email)
			month := insertPricedIAPSKU(t, store, "month_subscription", "m-"+email, 3900, 100)
			year := insertPricedIAPSKU(t, store, "year_subscription", "y-"+email, 8800, 1500)
			return token, uid, month, year
		}
		credit := func(uid int64) string {
			t.Helper()
			var status string
			if err := store.QueryRow(t.Context(), `SELECT credit_status FROM iap_orders WHERE user_id=$1 ORDER BY id DESC LIMIT 1`, uid).Scan(&status); err != nil {
				t.Fatal(err)
			}
			return status
		}

		t.Run("非会员买月卡", func(t *testing.T) {
			token, uid, month, _ := user("ali-new-month")
			before := time.Now().UTC()
			pay(token, month, 3900, "39.00")
			if credit(uid) != "credited" || quotaOf(t, store, uid) != 100 {
				t.Fatalf("credit=%s quota=%d", credit(uid), quotaOf(t, store, uid))
			}
			kind, pending, exp, _, ok := membershipOf(t, store, uid)
			if kind != "month" || ok || pending != "" {
				t.Fatalf("kind=%s pending=%s", kind, pending)
			}
			if exp.Before(before.AddDate(0, 1, 0).Add(-time.Minute)) || exp.After(time.Now().UTC().AddDate(0, 1, 0).Add(time.Minute)) {
				t.Fatalf("month end %s", exp)
			}
		})
		t.Run("非会员买年卡", func(t *testing.T) {
			token, uid, _, year := user("ali-new-year")
			before := time.Now().UTC()
			pay(token, year, 8800, "88.00")
			if credit(uid) != "credited" || quotaOf(t, store, uid) != 1500 {
				t.Fatalf("credit=%s quota=%d", credit(uid), quotaOf(t, store, uid))
			}
			kind, pending, exp, _, ok := membershipOf(t, store, uid)
			if kind != "year" || ok || pending != "" {
				t.Fatalf("kind=%s pending=%s", kind, pending)
			}
			if exp.Before(before.AddDate(1, 0, 0).Add(-time.Minute)) || exp.After(time.Now().UTC().AddDate(1, 0, 0).Add(time.Minute)) {
				t.Fatalf("year end %s", exp)
			}
		})
		t.Run("月卡买月卡", func(t *testing.T) {
			token, uid, month, _ := user("ali-month-month")
			pay(token, month, 3900, "39.00")
			_, _, first, _, _ := membershipOf(t, store, uid)
			pay(token, month, 3900, "39.00")
			if credit(uid) != "deferred" || quotaOf(t, store, uid) != 100 {
				t.Fatalf("credit=%s quota=%d", credit(uid), quotaOf(t, store, uid))
			}
			kind, pending, exp, pendExp, ok := membershipOf(t, store, uid)
			if kind != "month" || pending != "month" || !ok {
				t.Fatalf("kind=%s pending=%s ok=%v", kind, pending, ok)
			}
			if exp.Sub(first).Abs() > time.Minute {
				t.Fatalf("current moved %s -> %s", first, exp)
			}
			if pendExp.Sub(first.AddDate(0, 1, 0)).Abs() > time.Minute {
				t.Fatalf("pending %s want %s", pendExp, first.AddDate(0, 1, 0))
			}
		})
		t.Run("月卡买年卡", func(t *testing.T) {
			token, uid, month, year := user("ali-month-year")
			pay(token, month, 3900, "39.00")
			_, _, monthEnd, _, _ := membershipOf(t, store, uid)
			pay(token, year, 8800, "88.00")
			if credit(uid) != "deferred" || quotaOf(t, store, uid) != 100 {
				t.Fatalf("credit=%s quota=%d", credit(uid), quotaOf(t, store, uid))
			}
			kind, pending, exp, pendExp, ok := membershipOf(t, store, uid)
			if kind != "month" || pending != "year" || !ok {
				t.Fatalf("kind=%s pending=%s", kind, pending)
			}
			if exp.Sub(monthEnd).Abs() > time.Minute || pendExp.Sub(monthEnd.AddDate(1, 0, 0)).Abs() > time.Minute {
				t.Fatalf("exp %s pending %s monthEnd %s", exp, pendExp, monthEnd)
			}
		})
		t.Run("年卡买月卡", func(t *testing.T) {
			token, uid, month, year := user("ali-year-month")
			pay(token, year, 8800, "88.00")
			_, _, yearEnd, _, _ := membershipOf(t, store, uid)
			pay(token, month, 3900, "39.00")
			if credit(uid) != "deferred" || quotaOf(t, store, uid) != 1500 {
				t.Fatalf("credit=%s quota=%d", credit(uid), quotaOf(t, store, uid))
			}
			kind, pending, exp, pendExp, ok := membershipOf(t, store, uid)
			if kind != "year" || pending != "month" || !ok {
				t.Fatalf("kind=%s pending=%s", kind, pending)
			}
			if exp.Sub(yearEnd).Abs() > time.Minute || pendExp.Sub(yearEnd.AddDate(0, 1, 0)).Abs() > time.Minute {
				t.Fatalf("exp %s pending %s yearEnd %s", exp, pendExp, yearEnd)
			}
		})
		t.Run("年卡买年卡", func(t *testing.T) {
			token, uid, _, year := user("ali-year-year")
			pay(token, year, 8800, "88.00")
			_, _, first, _, _ := membershipOf(t, store, uid)
			pay(token, year, 8800, "88.00")
			if credit(uid) != "deferred" || quotaOf(t, store, uid) != 1500 {
				t.Fatalf("credit=%s quota=%d", credit(uid), quotaOf(t, store, uid))
			}
			kind, pending, exp, pendExp, ok := membershipOf(t, store, uid)
			if kind != "year" || pending != "year" || !ok {
				t.Fatalf("kind=%s pending=%s", kind, pending)
			}
			if exp.Sub(first).Abs() > time.Minute {
				t.Fatalf("current moved %s -> %s", first, exp)
			}
			if pendExp.Sub(first.AddDate(1, 0, 0)).Abs() > time.Minute {
				t.Fatalf("pending %s want %s", pendExp, first.AddDate(1, 0, 0))
			}
		})
	})
}

func membershipOf(t *testing.T, store *Store, uid int64) (kind, pending string, exp, pendingExp time.Time, hasPending bool) {
	t.Helper()
	var raw sql.NullTime
	var n int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM subscriptions WHERE user_id=$1 AND status='active'`, uid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("active subscriptions %d", n)
	}
	if err := store.QueryRow(t.Context(), `SELECT sku_kind, COALESCE(pending_sku_kind,''), expires_at, pending_expires_at
		FROM subscriptions WHERE user_id=$1 AND status='active'`, uid).Scan(&kind, &pending, &exp, &raw); err != nil {
		t.Fatal(err)
	}
	if raw.Valid {
		return kind, pending, exp, raw.Time, true
	}
	return kind, pending, exp, time.Time{}, false
}

func fakeSignedTxn(t *testing.T, payload any) string {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return "eyJhbGciOiJFUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}
