package tata

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type mockPayPal struct {
	ready      bool
	clientID   string
	sandbox    bool
	webhook    bool
	verifyErr  error
	captureAmt string
	captureCur string
	status     string
	mu         sync.Mutex
	last       paypalCheckout
	orderID    string
}

func (m *mockPayPal) Ready() bool             { return m != nil && m.ready }
func (m *mockPayPal) ClientID() string        { return m.clientID }
func (m *mockPayPal) Sandbox() bool           { return m == nil || m.sandbox }
func (m *mockPayPal) WebhookConfigured() bool { return m != nil && m.webhook }
func (m *mockPayPal) CreateCheckout(ctx context.Context, in paypalCheckout) (paypalCreated, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.last = in
	if m.orderID == "" {
		m.orderID = fmt.Sprintf("PP%d", time.Now().UnixNano())
	}
	return paypalCreated{
		ID:         m.orderID,
		Status:     "PAYER_ACTION_REQUIRED",
		ApproveURL: "https://www.sandbox.paypal.com/checkoutnow?token=" + m.orderID,
	}, nil
}
func (m *mockPayPal) CaptureCheckout(ctx context.Context, paypalOrderID string) (paypalPaid, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	status := m.status
	if status == "" {
		status = "COMPLETED"
	}
	amt := m.captureAmt
	if amt == "" {
		amt = "6.00"
	}
	cur := m.captureCur
	if cur == "" {
		cur = "USD"
	}
	custom := m.last.OrderUUID
	return paypalPaid{
		OrderID:   paypalOrderID,
		CaptureID: "CAP" + paypalOrderID,
		Status:    status,
		Amount:    amt,
		Currency:  cur,
		CustomID:  custom,
	}, nil
}
func (m *mockPayPal) VerifyWebhook(ctx context.Context, hdr paypalSigHeaders, body []byte) error {
	return m.verifyErr
}

func insertPayPalSKU(t *testing.T, store *Store, currency string, priceMinor int) string {
	t.Helper()
	code := fmt.Sprintf("iap-pp-%d-%d", time.Now().UnixNano(), iapSKUSeq.Add(1))
	if _, err := store.Exec(t.Context(), `INSERT INTO iap_skus(code, kind, display_name, app_store_product_id, price_amount_minor, price_currency, quota_grant, period_unit, period_count)
		VALUES ($1,'month_subscription','PayPal 月卡',$2,$3,$4,60,'month',1)`,
		code, "pp."+code, priceMinor, currency); err != nil {
		t.Fatal(err)
	}
	return code
}

func TestPayPalCheckoutCaptureReturnIdempotent(t *testing.T) {
	store, _ := newMergeServer(t)
	app := testApp(store)
	pp := &mockPayPal{ready: true, clientID: "client-public", sandbox: true, captureAmt: "6.00", captureCur: "USD"}
	app.PayPal = pp
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)

	email := fmt.Sprintf("paypal-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	uid := userIDByEmail(t, store, email)
	sku := insertPayPalSKU(t, store, "USD", 600)

	checkout := create(t, ts, token, "/api/app/v1/iap/paypal/checkout", map[string]any{"sku_code": sku})
	if checkout["channel"] != "paypal" || checkout["currency"] != "USD" || checkout["amount"] != "6.00" {
		t.Fatalf("checkout: %#v", checkout)
	}
	approve, _ := checkout["approve_url"].(string)
	if !strings.Contains(approve, "sandbox.paypal.com") || checkout["client_id"] != "client-public" {
		t.Fatalf("client fields: %#v", checkout)
	}
	orderUUID, _ := checkout["order_uuid"].(string)
	paypalID, _ := checkout["paypal_order_id"].(string)
	if orderUUID == "" || paypalID == "" || !strings.Contains(checkout["sdk_url"].(string), "client-id=client-public") {
		t.Fatalf("ids: %#v", checkout)
	}

	res, err := http.Get(ts.URL + "/api/app/v1/payment/paypal/return?token=" + paypalID)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(page), "支付成功") {
		t.Fatalf("return %d %s", res.StatusCode, page)
	}
	var pack int
	if err := store.QueryRow(t.Context(), `SELECT quota_balance FROM quota_balances WHERE user_id=$1`, uid).Scan(&pack); err != nil {
		t.Fatal(err)
	}
	if pack != 60 {
		t.Fatalf("quota %d", pack)
	}

	again := create(t, ts, token, "/api/app/v1/iap/paypal/capture", map[string]any{"order_uuid": orderUUID})
	if again["fulfilled"] != true || again["idempotent"] != true {
		t.Fatalf("replay: %#v", again)
	}
	if err := store.QueryRow(t.Context(), `SELECT quota_balance FROM quota_balances WHERE user_id=$1`, uid).Scan(&pack); err != nil {
		t.Fatal(err)
	}
	if pack != 60 {
		t.Fatalf("double credit %d", pack)
	}

	cancel, err := http.Get(ts.URL + "/api/app/v1/payment/paypal/cancel")
	if err != nil {
		t.Fatal(err)
	}
	cancelBody, _ := io.ReadAll(cancel.Body)
	cancel.Body.Close()
	if !strings.Contains(string(cancelBody), "已取消支付") {
		t.Fatalf("cancel page: %s", cancelBody)
	}
}

func TestPayPalRejectsCNYAndBadAmount(t *testing.T) {
	store, _ := newMergeServer(t)
	app := testApp(store)
	app.PayPal = &mockPayPal{ready: true, clientID: "client-public", sandbox: true}
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)
	email := fmt.Sprintf("paypal-cny-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	cny := insertPayPalSKU(t, store, "CNY", 1990)
	msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/iap/paypal/checkout", map[string]any{"sku_code": cny})
	if !strings.Contains(msg, "不支持该币种") {
		t.Fatalf("cny message: %s", msg)
	}

	usd := insertPayPalSKU(t, store, "USD", 600)
	app.PayPal = &mockPayPal{ready: true, clientID: "client-public", sandbox: true, captureAmt: "0.01", captureCur: "USD"}
	checkout := create(t, ts, token, "/api/app/v1/iap/paypal/checkout", map[string]any{"sku_code": usd})
	paypalID, _ := checkout["paypal_order_id"].(string)
	res, err := http.Get(ts.URL + "/api/app/v1/payment/paypal/return?token=" + paypalID)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(page), "不一致") {
		t.Fatalf("amount page: %s", page)
	}
	uid := userIDByEmail(t, store, email)
	var n int
	_ = store.QueryRow(t.Context(), `SELECT COUNT(*) FROM quota_balances WHERE user_id=$1`, uid).Scan(&n)
	if n != 0 {
		t.Fatal("tampered amount credited")
	}
}

func TestPayPalWebhookSignatureAndCredit(t *testing.T) {
	store, _ := newMergeServer(t)
	app := testApp(store)
	pp := &mockPayPal{ready: true, clientID: "client-public", sandbox: true, webhook: true, verifyErr: biz("PayPal 通知验签失败")}
	app.PayPal = pp
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)
	email := fmt.Sprintf("paypal-wh-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	uid := userIDByEmail(t, store, email)
	sku := insertPayPalSKU(t, store, "USD", 600)
	checkout := create(t, ts, token, "/api/app/v1/iap/paypal/checkout", map[string]any{"sku_code": sku})
	orderUUID, _ := checkout["order_uuid"].(string)
	paypalID, _ := checkout["paypal_order_id"].(string)

	bad := postPayPalWebhook(t, ts.URL, orderUUID, paypalID, "6.00")
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad sig status %d", bad.StatusCode)
	}
	var n int
	_ = store.QueryRow(t.Context(), `SELECT COUNT(*) FROM quota_balances WHERE user_id=$1`, uid).Scan(&n)
	if n != 0 {
		t.Fatal("unsigned webhook credited")
	}

	pp.verifyErr = nil
	ok := postPayPalWebhook(t, ts.URL, orderUUID, paypalID, "6.00")
	body, _ := io.ReadAll(ok.Body)
	ok.Body.Close()
	if ok.StatusCode != 200 || string(body) != "ok" {
		t.Fatalf("webhook %d %s", ok.StatusCode, body)
	}
	var pack int
	if err := store.QueryRow(t.Context(), `SELECT quota_balance FROM quota_balances WHERE user_id=$1`, uid).Scan(&pack); err != nil {
		t.Fatal(err)
	}
	if pack != 60 {
		t.Fatalf("webhook quota %d", pack)
	}
	again := postPayPalWebhook(t, ts.URL, orderUUID, paypalID, "6.00")
	again.Body.Close()
	if err := store.QueryRow(t.Context(), `SELECT quota_balance FROM quota_balances WHERE user_id=$1`, uid).Scan(&pack); err != nil {
		t.Fatal(err)
	}
	if pack != 60 {
		t.Fatalf("webhook double credit %d", pack)
	}
}

func TestPayPalUnconfigured(t *testing.T) {
	store, _ := newMergeServer(t)
	app := testApp(store)
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)
	email := fmt.Sprintf("paypal-off-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/iap/paypal/checkout", map[string]any{"sku_code": "missing"})
	if msg != "PayPal 未配置" {
		t.Fatalf("msg=%s", msg)
	}
}

func postPayPalWebhook(t *testing.T, base, orderUUID, paypalID, amount string) *http.Response {
	t.Helper()
	payload := map[string]any{
		"event_type": "PAYMENT.CAPTURE.COMPLETED",
		"resource": map[string]any{
			"id":        "CAP" + paypalID,
			"status":    "COMPLETED",
			"custom_id": orderUUID,
			"amount":    map[string]string{"currency_code": "USD", "value": amount},
			"supplementary_data": map[string]any{
				"related_ids": map[string]string{"order_id": paypalID},
			},
		},
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, base+"/api/app/v1/payment/paypal/webhook", strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Paypal-Transmission-Id", "tx")
	req.Header.Set("Paypal-Transmission-Time", "2026-12-09T00:00:00Z")
	req.Header.Set("Paypal-Transmission-Sig", "sig")
	req.Header.Set("Paypal-Cert-Url", "https://api.sandbox.paypal.com/v1/notifications/certs/CERT")
	req.Header.Set("Paypal-Auth-Algo", "SHA256withRSA")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestApplyPayPalEnvAndAmounts(t *testing.T) {
	cfg := ApplyPayPalEnv(PayPalConfig{Enabled: false, Live: false, BrandName: "塔塔"}, func(k string) string {
		switch k {
		case "PAYPAL_ENABLED":
			return "true"
		case "PAYPAL_CLIENT_ID":
			return "id-from-env"
		case "PAYPAL_CLIENT_SECRET":
			return "secret-from-env"
		case "PAYPAL_LIVE":
			return "true"
		case "PAYPAL_RETURN_URL":
			return "https://example.com/return"
		case "PAYPAL_CANCEL_URL":
			return "https://example.com/cancel"
		default:
			return ""
		}
	})
	if !cfg.Enabled || !cfg.Live || cfg.ClientID != "id-from-env" || cfg.ClientSecret != "secret-from-env" {
		t.Fatalf("env: %+v", cfg)
	}
	client := NewPayPalClient(cfg)
	if !client.Ready() || client.Sandbox() {
		t.Fatalf("ready=%v sandbox=%v base=%s", client.Ready(), client.Sandbox(), client.baseURL())
	}
	if client.baseURL() != paypalLiveBase {
		t.Fatalf("base %s", client.baseURL())
	}
	sandbox := NewPayPalClient(PayPalConfig{Enabled: true, ClientID: "a", ClientSecret: "b", ReturnURL: "https://r", CancelURL: "https://c"})
	if sandbox.baseURL() != paypalSandboxBase || !sandbox.Sandbox() {
		t.Fatalf("default sandbox %s", sandbox.baseURL())
	}
	usd, err := minorToPayPalValue(600, "USD")
	if err != nil || usd != "6.00" {
		t.Fatalf("usd %s %v", usd, err)
	}
	jpy, err := minorToPayPalValue(1000, "JPY")
	if err != nil || jpy != "1000" {
		t.Fatalf("jpy %s %v", jpy, err)
	}
	got, err := parsePayPalMinor("6.00", "USD")
	if err != nil || got != 600 {
		t.Fatalf("parse %d %v", got, err)
	}
	if paypalCurrencyOK("CNY") || !paypalCurrencyOK("usd") {
		t.Fatal("currency set")
	}
	if paypalCertURLOK("http://api.paypal.com/cert") || paypalCertURLOK("https://evil.example/cert") {
		t.Fatal("cert url")
	}
	if !paypalCertURLOK("https://api.sandbox.paypal.com/v1/notifications/certs/CERT") {
		t.Fatal("sandbox cert")
	}
}

func TestPayPalOrdersAPICreateCaptureAndVerify(t *testing.T) {
	var hits []string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		switch {
		case r.URL.Path == "/v1/oauth2/token":
			user, pass, ok := r.BasicAuth()
			if !ok || user != "cid" || pass != "sec" {
				t.Errorf("basic auth %s %s %v", user, pass, ok)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 3000})
		case r.URL.Path == "/v2/checkout/orders" && r.Method == http.MethodPost:
			if r.Header.Get("Authorization") != "Bearer tok" {
				t.Errorf("auth %s", r.Header.Get("Authorization"))
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["intent"] != "CAPTURE" {
				t.Fatalf("intent %#v", body["intent"])
			}
			raw, _ := json.Marshal(body)
			if !strings.Contains(string(raw), "https://merchant.example/return") || !strings.Contains(string(raw), `"currency_code":"USD"`) {
				t.Fatalf("body %s", raw)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     "ORDER1",
				"status": "PAYER_ACTION_REQUIRED",
				"links": []map[string]string{
					{"href": "https://www.sandbox.paypal.com/checkoutnow?token=ORDER1", "rel": "payer-action"},
				},
			})
		case r.URL.Path == "/v2/checkout/orders/ORDER1/capture":
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":    "UNPROCESSABLE_ENTITY",
				"details": []map[string]string{{"issue": "ORDER_ALREADY_CAPTURED"}},
			})
		case r.URL.Path == "/v2/checkout/orders/ORDER1" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     "ORDER1",
				"status": "COMPLETED",
				"purchase_units": []map[string]any{{
					"custom_id": "uuid-1",
					"payments": map[string]any{
						"captures": []map[string]any{{
							"id":     "CAP1",
							"status": "COMPLETED",
							"amount": map[string]string{"currency_code": "USD", "value": "6.00"},
						}},
					},
				}},
			})
		case r.URL.Path == "/v1/notifications/verify-webhook-signature":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["webhook_id"] != "WH-1" || body["cert_url"] == "" {
				t.Fatalf("verify body %#v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"verification_status": "SUCCESS"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewPayPalClient(PayPalConfig{
		Enabled: true, ClientID: "cid", ClientSecret: "sec", WebhookID: "WH-1",
		ReturnURL: "https://merchant.example/return", CancelURL: "https://merchant.example/cancel",
		BaseURL: srv.URL,
	})
	created, err := client.CreateCheckout(context.Background(), paypalCheckout{
		OrderUUID: "uuid-1", InvoiceID: "uuid-1", Subject: "月卡", Currency: "USD", Value: "6.00",
	})
	if err != nil || created.ID != "ORDER1" || !strings.Contains(created.ApproveURL, "token=ORDER1") {
		t.Fatalf("create %+v %v", created, err)
	}
	paid, err := client.CaptureCheckout(context.Background(), "ORDER1")
	if err != nil || paid.CaptureID != "CAP1" || paid.Status != "COMPLETED" || paid.Amount != "6.00" {
		t.Fatalf("capture %+v %v", paid, err)
	}
	if err := client.VerifyWebhook(context.Background(), paypalSigHeaders{
		TransmissionID: "id", TransmissionTime: "time", TransmissionSig: "sig",
		CertURL: "https://api.sandbox.paypal.com/v1/notifications/certs/CERT", AuthAlgo: "SHA256withRSA",
	}, []byte(`{"event_type":"PAYMENT.CAPTURE.COMPLETED"}`)); err != nil {
		t.Fatal(err)
	}
	if err := client.VerifyWebhook(context.Background(), paypalSigHeaders{
		TransmissionID: "id", TransmissionTime: "time", TransmissionSig: "sig",
		CertURL: "https://evil.example/cert", AuthAlgo: "SHA256withRSA",
	}, []byte(`{}`)); err == nil {
		t.Fatal("bad cert accepted")
	}
	if !strings.Contains(strings.Join(hits, ","), "/v2/checkout/orders/ORDER1") {
		t.Fatalf("hits %v", hits)
	}
}
