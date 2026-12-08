package tata

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// 国际 PayPal Checkout（Orders v2，paypal.com）。不是 paypal.cn。
// 官方主机：沙箱 https://api-m.sandbox.paypal.com ，生产 https://api-m.paypal.com 。
// 文档：https://developer.paypal.com/docs/api/orders/v2/
//
// 密钥走环境变量，勿把真实值写入仓库：
//
//	PAYPAL_ENABLED        true/false，覆盖配置 enabled
//	PAYPAL_CLIENT_ID      REST client id（可下发给 JS SDK，不是密钥）
//	PAYPAL_CLIENT_SECRET  REST secret
//	PAYPAL_WEBHOOK_ID     Webhook ID，验签用；空则拒绝 webhook，不入账
//	PAYPAL_RETURN_URL     买家同意后的回跳，例 https://<your-host>/api/app/v1/payment/paypal/return
//	PAYPAL_CANCEL_URL     买家取消回跳，例 https://<your-host>/api/app/v1/payment/paypal/cancel
//	PAYPAL_LIVE           true 才请求生产主机
//	PAYPAL_SANDBOX        false 等同生产；与 PAYPAL_LIVE 同时设置时以 PAYPAL_LIVE 为准
//	PAYPAL_BRAND_NAME     可选，默认「塔塔」
//	PAYPAL_BASE_URL       可选，覆盖官方主机（仅联调）

const (
	paypalLiveBase    = "https://api-m.paypal.com"
	paypalSandboxBase = "https://api-m.sandbox.paypal.com"
	paypalSDKHost     = "https://www.paypal.com/sdk/js"
)

// PayPal 结算币种。CNY 不在 Orders API 支持列表里，不能把人民币价目直接当 PayPal 金额。
// https://developer.paypal.com/api/rest/reference/currency-codes/
var paypalCurrencies = map[string]bool{
	"AUD": true, "BRL": true, "CAD": true, "CHF": true, "CZK": true,
	"DKK": true, "EUR": true, "GBP": true, "HKD": true, "HUF": true,
	"ILS": true, "JPY": true, "MXN": true, "MYR": true, "NOK": true,
	"NZD": true, "PHP": true, "PLN": true, "RUB": true, "SEK": true,
	"SGD": true, "THB": true, "TWD": true, "USD": true,
}

func paypalZeroDecimal(currency string) bool {
	switch strings.ToUpper(currency) {
	case "HUF", "JPY", "TWD":
		return true
	default:
		return false
	}
}

func paypalCurrencyOK(currency string) bool {
	return paypalCurrencies[strings.ToUpper(strings.TrimSpace(currency))]
}

// PayPalConfig 对应 config.yaml 的 paypal。环境变量优先，见文件头注释。勿提交真实密钥。
type PayPalConfig struct {
	Enabled      bool
	Live         bool // true 使用生产主机；默认 false，走沙箱
	ClientID     string
	ClientSecret string
	WebhookID    string
	ReturnURL    string
	CancelURL    string
	BrandName    string
	BaseURL      string // 非空时覆盖官方主机
}

// ApplyPayPalEnv 用环境变量覆盖配置。空变量不覆盖，避免把已填的配置清掉。
func ApplyPayPalEnv(cfg PayPalConfig, getenv func(string) string) PayPalConfig {
	if getenv == nil {
		return cfg
	}
	set := func(key string, dst *string) {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			*dst = v
		}
	}
	if v := strings.TrimSpace(getenv("PAYPAL_ENABLED")); v != "" {
		cfg.Enabled = envBool(v)
	}
	set("PAYPAL_CLIENT_ID", &cfg.ClientID)
	set("PAYPAL_CLIENT_SECRET", &cfg.ClientSecret)
	set("PAYPAL_WEBHOOK_ID", &cfg.WebhookID)
	set("PAYPAL_RETURN_URL", &cfg.ReturnURL)
	set("PAYPAL_CANCEL_URL", &cfg.CancelURL)
	set("PAYPAL_BRAND_NAME", &cfg.BrandName)
	set("PAYPAL_BASE_URL", &cfg.BaseURL)
	if v := strings.TrimSpace(getenv("PAYPAL_SANDBOX")); v != "" {
		cfg.Live = !envBool(v)
	}
	if v := strings.TrimSpace(getenv("PAYPAL_LIVE")); v != "" {
		cfg.Live = envBool(v)
	}
	return cfg
}

func envBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

type paypalCheckout struct {
	OrderUUID string
	InvoiceID string
	Subject   string
	Currency  string
	Value     string
}

type paypalCreated struct {
	ID         string
	Status     string
	ApproveURL string
}

type paypalPaid struct {
	OrderID   string
	CaptureID string
	Status    string
	Amount    string
	Currency  string
	CustomID  string
}

type paypalSigHeaders struct {
	TransmissionID   string
	TransmissionTime string
	TransmissionSig  string
	CertURL          string
	AuthAlgo         string
}

type paypalAPI interface {
	Ready() bool
	ClientID() string
	Sandbox() bool
	WebhookConfigured() bool
	CreateCheckout(ctx context.Context, in paypalCheckout) (paypalCreated, error)
	CaptureCheckout(ctx context.Context, paypalOrderID string) (paypalPaid, error)
	VerifyWebhook(ctx context.Context, hdr paypalSigHeaders, body []byte) error
}

// PayPalClient 调用 PayPal Orders v2：OAuth、建单、capture、webhook 验签。
type PayPalClient struct {
	cfg  PayPalConfig
	http *http.Client

	mu     sync.Mutex
	access string
	expiry time.Time
}

func NewPayPalClient(cfg PayPalConfig) *PayPalClient {
	if strings.TrimSpace(cfg.BrandName) == "" {
		cfg.BrandName = "塔塔"
	}
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	return &PayPalClient{
		cfg:  cfg,
		http: &http.Client{Timeout: 20 * time.Second},
	}
}

func (c *PayPalClient) Ready() bool {
	if c == nil || !c.cfg.Enabled {
		return false
	}
	return strings.TrimSpace(c.cfg.ClientID) != "" &&
		strings.TrimSpace(c.cfg.ClientSecret) != "" &&
		strings.TrimSpace(c.cfg.ReturnURL) != "" &&
		strings.TrimSpace(c.cfg.CancelURL) != ""
}

func (c *PayPalClient) ClientID() string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.cfg.ClientID)
}

func (c *PayPalClient) WebhookConfigured() bool {
	return c != nil && c.Ready() && strings.TrimSpace(c.cfg.WebhookID) != ""
}

func (c *PayPalClient) Sandbox() bool {
	if c == nil {
		return true
	}
	if base := strings.TrimSpace(c.cfg.BaseURL); base != "" {
		if u, err := url.Parse(base); err == nil {
			host := strings.ToLower(u.Hostname())
			if host == "api-m.paypal.com" {
				return false
			}
			if strings.Contains(host, "sandbox") {
				return true
			}
		}
	}
	return !c.cfg.Live
}

func (c *PayPalClient) baseURL() string {
	if c != nil {
		if base := strings.TrimSpace(c.cfg.BaseURL); base != "" {
			return base
		}
		if c.cfg.Live {
			return paypalLiveBase
		}
	}
	return paypalSandboxBase
}

func (c *PayPalClient) sdkURL(currency string) string {
	q := url.Values{}
	q.Set("client-id", c.ClientID())
	q.Set("currency", strings.ToUpper(currency))
	q.Set("intent", "capture")
	q.Set("locale", "zh_CN")
	return paypalSDKHost + "?" + q.Encode()
}

func (c *PayPalClient) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.access != "" && time.Now().Before(c.expiry) {
		tok := c.access
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()

	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL()+"/v1/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	pair := strings.TrimSpace(c.cfg.ClientID) + ":" + strings.TrimSpace(c.cfg.ClientSecret)
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(pair)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		log.Printf("paypal oauth: %v", err)
		return "", biz("PayPal 授权失败")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", biz("PayPal 授权失败")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		log.Printf("paypal oauth status=%d", resp.StatusCode)
		return "", biz("PayPal 授权失败")
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &out); err != nil || strings.TrimSpace(out.AccessToken) == "" {
		return "", biz("PayPal 授权失败")
	}
	ttl := out.ExpiresIn
	if ttl < 120 {
		ttl = 120
	}
	c.mu.Lock()
	c.access = out.AccessToken
	c.expiry = time.Now().Add(time.Duration(ttl-60) * time.Second)
	c.mu.Unlock()
	return out.AccessToken, nil
}

type ppOrder struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Links  []struct {
		Href string `json:"href"`
		Rel  string `json:"rel"`
	} `json:"links"`
	PurchaseUnits []struct {
		ReferenceID string  `json:"reference_id"`
		CustomID    string  `json:"custom_id"`
		Amount      ppMoney `json:"amount"`
		Payments    struct {
			Captures []struct {
				ID       string  `json:"id"`
				Status   string  `json:"status"`
				CustomID string  `json:"custom_id"`
				Amount   ppMoney `json:"amount"`
			} `json:"captures"`
		} `json:"payments"`
	} `json:"purchase_units"`
}

type ppMoney struct {
	CurrencyCode string `json:"currency_code"`
	Value        string `json:"value"`
}

type ppAPIError struct {
	Name    string `json:"name"`
	Message string `json:"message"`
	Details []struct {
		Issue string `json:"issue"`
	} `json:"details"`
}

func (e ppAPIError) issue() string {
	if len(e.Details) == 0 {
		return ""
	}
	return e.Details[0].Issue
}

func (e ppAPIError) has(issue string) bool {
	for _, d := range e.Details {
		if d.Issue == issue {
			return true
		}
	}
	return false
}

func (o ppOrder) approveURL() string {
	approve := ""
	for _, link := range o.Links {
		switch link.Rel {
		case "payer-action":
			if link.Href != "" {
				return link.Href
			}
		case "approve":
			approve = link.Href
		}
	}
	return approve
}

func (o ppOrder) paid() paypalPaid {
	out := paypalPaid{OrderID: o.ID, Status: o.Status}
	if len(o.PurchaseUnits) == 0 {
		return out
	}
	unit := o.PurchaseUnits[0]
	out.CustomID = unit.CustomID
	out.Amount = unit.Amount.Value
	out.Currency = unit.Amount.CurrencyCode
	if len(unit.Payments.Captures) == 0 {
		return out
	}
	cap := unit.Payments.Captures[0]
	for _, item := range unit.Payments.Captures {
		if item.Status == "COMPLETED" {
			cap = item
			break
		}
	}
	out.CaptureID = cap.ID
	if cap.Status != "" {
		out.Status = cap.Status
	}
	if cap.Amount.Value != "" {
		out.Amount = cap.Amount.Value
		out.Currency = cap.Amount.CurrencyCode
	}
	if cap.CustomID != "" {
		out.CustomID = cap.CustomID
	}
	return out
}

func (c *PayPalClient) CreateCheckout(ctx context.Context, in paypalCheckout) (paypalCreated, error) {
	var zero paypalCreated
	if c == nil || !c.Ready() {
		return zero, biz("PayPal 未配置")
	}
	currency := strings.ToUpper(strings.TrimSpace(in.Currency))
	body := map[string]any{
		"intent": "CAPTURE",
		"purchase_units": []map[string]any{{
			"reference_id": in.OrderUUID,
			"custom_id":    in.OrderUUID,
			"invoice_id":   in.InvoiceID,
			"description":  paypalClip(in.Subject, 127),
			"amount": map[string]string{
				"currency_code": currency,
				"value":         in.Value,
			},
		}},
		"payment_source": map[string]any{
			"paypal": map[string]any{
				"experience_context": map[string]any{
					"brand_name":                paypalClip(c.cfg.BrandName, 127),
					"locale":                    "zh-CN",
					"landing_page":              "LOGIN",
					"shipping_preference":       "NO_SHIPPING",
					"user_action":               "PAY_NOW",
					"return_url":                strings.TrimSpace(c.cfg.ReturnURL),
					"cancel_url":                strings.TrimSpace(c.cfg.CancelURL),
					"payment_method_preference": "IMMEDIATE_PAYMENT_REQUIRED",
				},
			},
		},
	}
	raw, status, err := c.postJSON(ctx, "/v2/checkout/orders", body, in.InvoiceID)
	if err != nil {
		return zero, err
	}
	if status < 200 || status >= 300 {
		logPayPalIssue("create", status, raw)
		return zero, biz("PayPal 下单失败")
	}
	var order ppOrder
	if err := json.Unmarshal(raw, &order); err != nil || order.ID == "" {
		return zero, biz("PayPal 下单失败")
	}
	approve := order.approveURL()
	if approve == "" {
		return zero, biz("PayPal 未返回支付链接")
	}
	return paypalCreated{ID: order.ID, Status: order.Status, ApproveURL: approve}, nil
}

func (c *PayPalClient) CaptureCheckout(ctx context.Context, paypalOrderID string) (paypalPaid, error) {
	var zero paypalPaid
	if c == nil || !c.Ready() {
		return zero, biz("PayPal 未配置")
	}
	paypalOrderID = strings.TrimSpace(paypalOrderID)
	if paypalOrderID == "" {
		return zero, biz("PayPal 订单号为空")
	}
	raw, status, err := c.postJSON(ctx, "/v2/checkout/orders/"+url.PathEscape(paypalOrderID)+"/capture", map[string]any{}, "capture-"+paypalOrderID)
	if err != nil {
		return zero, err
	}
	if status == http.StatusUnprocessableEntity {
		var apiErr ppAPIError
		_ = json.Unmarshal(raw, &apiErr)
		if apiErr.has("ORDER_ALREADY_CAPTURED") {
			return c.getPaid(ctx, paypalOrderID)
		}
		logPayPalIssue("capture", status, raw)
		return zero, biz("PayPal 支付未完成")
	}
	if status < 200 || status >= 300 {
		logPayPalIssue("capture", status, raw)
		return zero, biz("PayPal 支付失败")
	}
	paid, err := decodePaid(paypalOrderID, raw)
	if err != nil || paid.CaptureID == "" {
		return c.getPaid(ctx, paypalOrderID)
	}
	return paid, nil
}

func (c *PayPalClient) getPaid(ctx context.Context, paypalOrderID string) (paypalPaid, error) {
	var zero paypalPaid
	raw, status, err := c.doJSON(ctx, http.MethodGet, "/v2/checkout/orders/"+url.PathEscape(paypalOrderID), nil, "")
	if err != nil {
		return zero, err
	}
	if status < 200 || status >= 300 {
		logPayPalIssue("get", status, raw)
		return zero, biz("PayPal 查单失败")
	}
	return decodePaid(paypalOrderID, raw)
}

func decodePaid(fallbackID string, raw []byte) (paypalPaid, error) {
	var order ppOrder
	if err := json.Unmarshal(raw, &order); err != nil {
		return paypalPaid{}, biz("PayPal 查单失败")
	}
	paid := order.paid()
	if paid.OrderID == "" {
		paid.OrderID = fallbackID
	}
	return paid, nil
}

func (c *PayPalClient) VerifyWebhook(ctx context.Context, hdr paypalSigHeaders, body []byte) error {
	if c == nil || !c.WebhookConfigured() {
		return biz("PayPal Webhook 未配置")
	}
	if strings.TrimSpace(hdr.TransmissionID) == "" || strings.TrimSpace(hdr.TransmissionSig) == "" ||
		strings.TrimSpace(hdr.TransmissionTime) == "" || strings.TrimSpace(hdr.AuthAlgo) == "" {
		return biz("PayPal 通知缺少验签头")
	}
	if !paypalCertURLOK(hdr.CertURL) {
		return biz("PayPal 证书地址不正确")
	}
	if !json.Valid(body) {
		return biz("PayPal 通知不是 JSON")
	}
	payload := map[string]any{
		"transmission_id":   hdr.TransmissionID,
		"transmission_time": hdr.TransmissionTime,
		"cert_url":          hdr.CertURL,
		"auth_algo":         hdr.AuthAlgo,
		"transmission_sig":  hdr.TransmissionSig,
		"webhook_id":        strings.TrimSpace(c.cfg.WebhookID),
		"webhook_event":     json.RawMessage(body),
	}
	raw, status, err := c.postJSON(ctx, "/v1/notifications/verify-webhook-signature", payload, "")
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		logPayPalIssue("verify-webhook", status, raw)
		return biz("PayPal 通知验签失败")
	}
	var out struct {
		VerificationStatus string `json:"verification_status"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || !strings.EqualFold(out.VerificationStatus, "SUCCESS") {
		return biz("PayPal 通知验签失败")
	}
	return nil
}

func (c *PayPalClient) postJSON(ctx context.Context, path string, payload any, requestID string) ([]byte, int, error) {
	return c.doJSON(ctx, http.MethodPost, path, payload, requestID)
}

func (c *PayPalClient) doJSON(ctx context.Context, method, path string, payload any, requestID string) ([]byte, int, error) {
	tok, err := c.token(ctx)
	if err != nil {
		return nil, 0, err
	}
	var buf io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, err
		}
		buf = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL()+path, buf)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if method == http.MethodPost {
		req.Header.Set("Prefer", "return=representation")
	}
	if requestID != "" {
		req.Header.Set("PayPal-Request-Id", requestID)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		log.Printf("paypal %s %s: %v", method, path, err)
		return nil, 0, biz("PayPal 请求失败")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, biz("PayPal 请求失败")
	}
	return body, resp.StatusCode, nil
}

func logPayPalIssue(op string, status int, raw []byte) {
	var apiErr ppAPIError
	_ = json.Unmarshal(raw, &apiErr)
	log.Printf("paypal %s status=%d name=%s issue=%s", op, status, apiErr.Name, apiErr.issue())
}

func paypalCertURLOK(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "paypal.com" || strings.HasSuffix(host, ".paypal.com")
}

func paypalClip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n])
}

func minorToPayPalValue(minor int64, currency string) (string, error) {
	if minor <= 0 {
		return "", errors.New("amount")
	}
	if paypalZeroDecimal(currency) {
		return strconv.FormatInt(minor, 10), nil
	}
	return fmt.Sprintf("%d.%02d", minor/100, minor%100), nil
}

func parsePayPalMinor(value, currency string) (int64, error) {
	value = strings.TrimSpace(value)
	if paypalZeroDecimal(currency) {
		if i := strings.IndexByte(value, '.'); i >= 0 {
			frac := strings.TrimRight(value[i+1:], "0")
			if frac != "" {
				return 0, errors.New("fraction")
			}
			value = value[:i]
		}
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return 0, err
		}
		return n, nil
	}
	return parseAlipayAmountMinor(value)
}

func paypalEnvName(sandbox bool) string {
	if sandbox {
		return "Sandbox"
	}
	return "Production"
}

// --- HTTP ---

type paypalCheckoutRequest struct {
	SkuCode    string `json:"sku_code"`
	ProductID  string `json:"product_id"`
	OrderUUID  string `json:"order_uuid"`
	DeckCode   string `json:"deck_code"`
	ReportYear int    `json:"report_year"`
}

func (a *App) appPayPalCheckout(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能下单")
	}
	if a.PayPal == nil || !a.PayPal.Ready() {
		return biz("PayPal 未配置")
	}
	var req paypalCheckoutRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	var cancelled *time.Time
	var merged *int64
	err = a.Store.QueryRow(r.Context(), `SELECT cancelled_at, merged_into FROM app_users WHERE id=$1`, uid).Scan(&cancelled, &merged)
	if errors.Is(err, sql.ErrNoRows) {
		return biz("用户不存在")
	}
	if err != nil {
		return err
	}
	if cancelled != nil {
		return biz("账号已注销")
	}
	if merged != nil {
		return biz("账号已合并到其他账号")
	}

	var (
		orderID   int64
		orderUUID string
		sku       *iapSKU
		amount    int64
		currency  string
		productID string
		invoiceID string
	)
	env := paypalEnvName(a.PayPal.Sandbox())
	if uuid := strings.TrimSpace(req.OrderUUID); uuid != "" {
		var channel, status, external string
		var amountN sql.NullInt64
		var cur, pid, code, kind string
		var skuID sql.NullInt64
		err = a.Store.QueryRow(r.Context(), `SELECT id, uuid, channel, status, external_order_no, amount_minor, currency,
			product_id, sku_id, sku_code, sku_kind
			FROM iap_orders WHERE uuid=$1 AND user_id=$2`, uuid, uid).Scan(
			&orderID, &orderUUID, &channel, &status, &external, &amountN, &cur, &pid, &skuID, &code, &kind)
		if errors.Is(err, sql.ErrNoRows) {
			return biz("订单不存在")
		}
		if err != nil {
			return err
		}
		if channel != iapChannelPayPal {
			return biz("订单渠道不是 PayPal")
		}
		if status != iapStatusPending && status != "" {
			return biz("订单状态不可支付")
		}
		if !amountN.Valid || amountN.Int64 <= 0 {
			return biz("订单金额未配置")
		}
		amount = amountN.Int64
		currency = strings.ToUpper(strings.TrimSpace(cur))
		if !paypalCurrencyOK(currency) {
			return biz("PayPal 不支持该币种，请使用 USD 等 PayPal 结算币种")
		}
		productID = pid
		sku = &iapSKU{ID: skuID.Int64, Code: code, Kind: kind, DisplayName: code}
		if skuID.Valid {
			if full, loadErr := loadSKUByID(r.Context(), a.Store, skuID.Int64); loadErr == nil && full != nil {
				sku = full
			}
		}
		invoiceID = orderUUID
		if external != "" {
			invoiceID = orderUUID + "-" + strconv.FormatInt(time.Now().Unix(), 10)
		}
	} else {
		plan, planErr := a.resolveCreateSKU(r.Context(), iapCreateOrderRequest{
			SkuCode: req.SkuCode, ProductID: req.ProductID, Channel: iapChannelPayPal,
			DeckCode: req.DeckCode, ReportYear: req.ReportYear,
		}, iapChannelPayPal)
		if planErr != nil {
			return planErr
		}
		sku = plan.SKU
		if plan.Amount == nil {
			return biz("商品未配置价格，无法 PayPal 下单")
		}
		amount = plan.Amount.(int64)
		currency = strings.ToUpper(strings.TrimSpace(plan.Currency))
		if !paypalCurrencyOK(currency) {
			return biz("PayPal 不支持该币种，请使用 USD 等 PayPal 结算币种")
		}
		productID = plan.ProductID
		var reportYear any
		if plan.ReportYear != nil {
			reportYear = *plan.ReportYear
		}
		orderUUID, err = newOrderUUID()
		if err != nil {
			return err
		}
		invoiceID = orderUUID
		err = a.Store.QueryRow(r.Context(), `INSERT INTO iap_orders(
			user_id, uuid, channel, status, sku_id, sku_code, sku_kind,
			platform, product_id, store_transaction_id, verify_status, credit_status, source,
			amount_minor, currency, external_order_no, verify_authority, deck_code, deck_codes, report_year, environment)
			VALUES ($1,$2,$3,$4,$5,$6,$7,'web',$8,'','pending','none','paypal',$9,$10,'','',$11,$12,$13,$14)
			RETURNING id`,
			uid, orderUUID, iapChannelPayPal, iapStatusPending, sku.ID, sku.Code, sku.Kind,
			productID, amount, currency, plan.DeckCode, mustJSON(plan.DeckCodes), reportYear, env).Scan(&orderID)
		if err != nil {
			return err
		}
	}

	value, err := minorToPayPalValue(amount, currency)
	if err != nil {
		return biz("订单金额未配置")
	}
	subject := sku.DisplayName
	if subject == "" {
		subject = sku.Code
	}
	created, err := a.PayPal.CreateCheckout(r.Context(), paypalCheckout{
		OrderUUID: orderUUID,
		InvoiceID: invoiceID,
		Subject:   subject,
		Currency:  currency,
		Value:     value,
	})
	if err != nil {
		return err
	}
	if _, err := a.Store.Exec(r.Context(), `UPDATE iap_orders SET external_order_no=$1, environment=$2, updated_at=now() WHERE id=$3`,
		created.ID, env, orderID); err != nil {
		return err
	}
	writeOK(w, map[string]any{
		"order_id":        orderID,
		"order_uuid":      orderUUID,
		"paypal_order_id": created.ID,
		"approve_url":     created.ApproveURL,
		"client_id":       a.PayPal.ClientID(),
		"sdk_url":         paypalSDKURL(a.PayPal, currency),
		"channel":         iapChannelPayPal,
		"status":          iapStatusPending,
		"amount_minor":    amount,
		"currency":        currency,
		"amount":          value,
		"sku_code":        sku.Code,
		"product_id":      productID,
	})
	return nil
}

func paypalSDKURL(api paypalAPI, currency string) string {
	if c, ok := api.(*PayPalClient); ok {
		return c.sdkURL(currency)
	}
	if api == nil || api.ClientID() == "" {
		return ""
	}
	q := url.Values{}
	q.Set("client-id", api.ClientID())
	q.Set("currency", strings.ToUpper(currency))
	q.Set("intent", "capture")
	q.Set("locale", "zh_CN")
	return paypalSDKHost + "?" + q.Encode()
}

func (a *App) appPayPalCapture(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能查单")
	}
	if a.PayPal == nil || !a.PayPal.Ready() {
		return biz("PayPal 未配置")
	}
	var req struct {
		OrderUUID     string `json:"order_uuid"`
		PayPalOrderID string `json:"paypal_order_id"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	order, err := a.loadPayPalOrder(r.Context(), uid, strings.TrimSpace(req.OrderUUID), strings.TrimSpace(req.PayPalOrderID))
	if err != nil {
		return err
	}
	snap, fulfilled, idempotent, status, err := a.capturePayPalOrder(r.Context(), order)
	if err != nil {
		return err
	}
	if fulfilled && snap["credit_status"] == iapCreditCredited {
		if tasks := a.resumeQuotaAfterCredit(r.Context(), order.uid); len(tasks) > 0 {
			snap["resumed_tasks"] = tasks
		}
	}
	out := map[string]any{
		"order_uuid":      order.uuid,
		"paypal_order_id": order.outTradeNo,
		"paypal_status":   status,
		"fulfilled":       fulfilled,
	}
	if snap != nil {
		out["order"] = snap
		out["idempotent"] = idempotent
	}
	writeOK(w, out)
	return nil
}

// appPayPalReturn 买家在 PayPal 同意支付后的浏览器回跳。token 是 PayPal order id。
func (a *App) appPayPalReturn(w http.ResponseWriter, r *http.Request) error {
	if a.PayPal == nil || !a.PayPal.Ready() {
		writePayPalPage(w, "PayPal 未配置", "国际 PayPal 还没有配置完成，暂时不能确认这笔支付。")
		return nil
	}
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		token = strings.TrimSpace(r.URL.Query().Get("paypal_order_id"))
	}
	if token == "" {
		writePayPalPage(w, "支付未完成", "没有收到 PayPal 订单号。请回到塔塔重新发起支付。")
		return nil
	}
	order, err := a.loadPayPalOrder(r.Context(), 0, "", token)
	if err != nil {
		writePayPalPage(w, "支付未完成", "找不到这笔订单。请回到塔塔查看，或稍后重试。")
		return nil
	}
	_, fulfilled, _, status, err := a.capturePayPalOrder(r.Context(), order)
	if err != nil {
		msg := "支付结果暂时无法确认。请回到塔塔查看订单。"
		var be *bizError
		if errors.As(err, &be) && strings.Contains(be.msg, "不一致") {
			msg = "支付金额与订单不一致，权益未到账。请联系客服并提供订单号。"
		}
		writePayPalPage(w, "支付未完成", msg)
		return nil
	}
	if !fulfilled {
		writePayPalPage(w, "支付未完成", "这笔 PayPal 支付还没有完成（"+status+"）。你可以回到塔塔重新发起。")
		return nil
	}
	writePayPalPage(w, "支付成功", "订单已确认，权益将记入你的塔塔账号。可以关闭此页返回 App。")
	return nil
}

func (a *App) appPayPalCancel(w http.ResponseWriter, r *http.Request) error {
	writePayPalPage(w, "已取消支付", "你已取消这笔 PayPal 支付。可以关闭此页，回到塔塔重新支付。")
	return nil
}

func (a *App) appPayPalWebhook(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "fail", http.StatusBadRequest)
		return nil
	}
	if a.PayPal == nil || !a.PayPal.WebhookConfigured() {
		http.Error(w, "fail", http.StatusServiceUnavailable)
		return nil
	}
	hdr := paypalSigHeaders{
		TransmissionID:   r.Header.Get("Paypal-Transmission-Id"),
		TransmissionTime: r.Header.Get("Paypal-Transmission-Time"),
		TransmissionSig:  r.Header.Get("Paypal-Transmission-Sig"),
		CertURL:          r.Header.Get("Paypal-Cert-Url"),
		AuthAlgo:         r.Header.Get("Paypal-Auth-Algo"),
	}
	if err := a.PayPal.VerifyWebhook(r.Context(), hdr, body); err != nil {
		http.Error(w, "fail", http.StatusBadRequest)
		return nil
	}
	var event struct {
		EventType string          `json:"event_type"`
		Resource  json.RawMessage `json:"resource"`
	}
	if err := json.Unmarshal(body, &event); err != nil {
		http.Error(w, "fail", http.StatusBadRequest)
		return nil
	}
	switch event.EventType {
	case "PAYMENT.CAPTURE.COMPLETED":
		if err := a.paypalCaptureEvent(r.Context(), event.Resource); err != nil {
			log.Printf("paypal webhook capture: %v", err)
			http.Error(w, "fail", http.StatusInternalServerError)
			return nil
		}
	case "CHECKOUT.ORDER.APPROVED":
		var resource struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(event.Resource, &resource); err != nil || resource.ID == "" {
			http.Error(w, "fail", http.StatusBadRequest)
			return nil
		}
		order, err := a.loadPayPalOrder(r.Context(), 0, "", resource.ID)
		if err != nil {
			http.Error(w, "fail", http.StatusInternalServerError)
			return nil
		}
		if _, _, _, _, err := a.capturePayPalOrder(r.Context(), order); err != nil {
			var be *bizError
			if errors.As(err, &be) && (strings.Contains(be.msg, "不一致") || strings.Contains(be.msg, "无效")) {
				log.Printf("paypal webhook reject: %s", be.msg)
			} else {
				log.Printf("paypal webhook approve: %v", err)
				http.Error(w, "fail", http.StatusInternalServerError)
				return nil
			}
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
	return nil
}

func (a *App) paypalCaptureEvent(ctx context.Context, raw json.RawMessage) error {
	var resource struct {
		ID                string  `json:"id"`
		Status            string  `json:"status"`
		CustomID          string  `json:"custom_id"`
		Amount            ppMoney `json:"amount"`
		SupplementaryData struct {
			RelatedIDs struct {
				OrderID string `json:"order_id"`
			} `json:"related_ids"`
		} `json:"supplementary_data"`
	}
	if err := json.Unmarshal(raw, &resource); err != nil {
		return err
	}
	if resource.Status != "" && resource.Status != "COMPLETED" {
		return nil
	}
	order, err := a.loadPayPalOrder(ctx, 0, resource.CustomID, resource.SupplementaryData.RelatedIDs.OrderID)
	if err != nil {
		return err
	}
	paypalOrderID := resource.SupplementaryData.RelatedIDs.OrderID
	if paypalOrderID != "" && order.outTradeNo != "" && order.outTradeNo != paypalOrderID {
		log.Printf("paypal webhook reject: order id mismatch")
		return nil
	}
	if strings.TrimSpace(resource.ID) == "" {
		return biz("PayPal 交易号为空")
	}
	_, err = a.markPayPalOrderPaid(ctx, order, resource.ID, resource.Amount.Value, resource.Amount.CurrencyCode)
	if err == nil {
		return nil
	}
	var be *bizError
	if errors.As(err, &be) && (strings.Contains(be.msg, "不一致") || strings.Contains(be.msg, "无效")) {
		log.Printf("paypal webhook reject: %s", be.msg)
		return nil
	}
	return err
}

func (a *App) capturePayPalOrder(ctx context.Context, order alipayOrderRow) (map[string]any, bool, bool, string, error) {
	if order.verifyStatus == iapVerifyVerified || order.status == iapStatusPaid {
		snap, err := iapOrderSnapshot(ctx, a.Store, order.id, true)
		return snap, true, true, "COMPLETED", err
	}
	paid, err := a.PayPal.CaptureCheckout(ctx, order.outTradeNo)
	if err != nil {
		return nil, false, false, "", err
	}
	if paid.Status != "COMPLETED" || strings.TrimSpace(paid.CaptureID) == "" {
		return nil, false, false, paid.Status, nil
	}
	if paid.CustomID != "" && paid.CustomID != order.uuid {
		return nil, false, false, paid.Status, biz("PayPal 订单与本地订单不一致")
	}
	snap, err := a.markPayPalOrderPaid(ctx, order, paid.CaptureID, paid.Amount, paid.Currency)
	if err != nil {
		return nil, false, false, paid.Status, err
	}
	idempotent, _ := snap["idempotent"].(bool)
	return snap, true, idempotent, "COMPLETED", nil
}

func (a *App) markPayPalOrderPaid(ctx context.Context, order alipayOrderRow, captureID, amount, currency string) (map[string]any, error) {
	paidMinor, err := parsePayPalMinor(amount, currency)
	if err != nil {
		return nil, biz("PayPal 金额无效")
	}
	if paidMinor != order.amountMinor {
		return nil, biz("PayPal 金额与订单不一致")
	}
	if strings.ToUpper(strings.TrimSpace(currency)) != strings.ToUpper(strings.TrimSpace(order.currency)) {
		return nil, biz("PayPal 币种与订单不一致")
	}
	captureID = strings.TrimSpace(captureID)
	if captureID == "" {
		return nil, biz("PayPal 交易号为空")
	}
	env := ""
	if a.PayPal != nil {
		env = paypalEnvName(a.PayPal.Sandbox())
	}
	return a.fulfillExternalPaid(ctx, order, captureID, externalPaySpec{
		Channel:     iapChannelPayPal,
		Source:      "paypal",
		Platform:    "web",
		Authority:   "paypal_api",
		AuditAction: "iap_paypal",
		LockScope:   "paypal",
		Environment: env,
	})
}

func (a *App) loadPayPalOrder(ctx context.Context, uid int64, orderUUID, paypalOrderID string) (alipayOrderRow, error) {
	var row alipayOrderRow
	var amount sql.NullInt64
	var skuID sql.NullInt64
	var err error
	switch {
	case orderUUID != "":
		err = a.Store.QueryRow(ctx, `SELECT id, user_id, uuid, external_order_no, status, verify_status, amount_minor, currency, sku_id, product_id
			FROM iap_orders WHERE uuid=$1 AND channel='paypal'`, orderUUID).
			Scan(&row.id, &row.uid, &row.uuid, &row.outTradeNo, &row.status, &row.verifyStatus, &amount, &row.currency, &skuID, &row.productID)
	case paypalOrderID != "":
		err = a.Store.QueryRow(ctx, `SELECT id, user_id, uuid, external_order_no, status, verify_status, amount_minor, currency, sku_id, product_id
			FROM iap_orders WHERE external_order_no=$1 AND channel='paypal'`, paypalOrderID).
			Scan(&row.id, &row.uid, &row.uuid, &row.outTradeNo, &row.status, &row.verifyStatus, &amount, &row.currency, &skuID, &row.productID)
	default:
		return row, biz("请传 order_uuid 或 paypal_order_id")
	}
	if errors.Is(err, sql.ErrNoRows) {
		return row, biz("订单不存在")
	}
	if err != nil {
		return row, err
	}
	if uid != 0 && row.uid != uid {
		return row, biz("订单不属于当前用户")
	}
	if !amount.Valid {
		return row, biz("订单金额未配置")
	}
	row.amountMinor = amount.Int64
	if skuID.Valid {
		row.skuID = skuID.Int64
	}
	return row, nil
}

func writePayPalPage(w http.ResponseWriter, title, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="zh-Hans">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s · 塔塔</title>
<style>
body{margin:0;background:#f6f3ee;color:#1f1a17;font-family:-apple-system,"PingFang SC","Noto Sans SC",sans-serif}
main{max-width:28rem;margin:12vh auto;padding:2rem 1.5rem;background:#fff;border-radius:16px}
h1{font-size:1.35rem;font-weight:600;margin:0 0 .75rem}
p{line-height:1.65;margin:0;color:#4a433e}
</style>
</head>
<body><main><h1>%s</h1><p>%s</p></main></body></html>`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(body))
}

type externalPaySpec struct {
	Channel     string
	Source      string
	Platform    string
	Authority   string
	AuditAction string
	LockScope   string
	Environment string
}

// fulfillExternalPaid 把一笔已核对金额的外部支付入账。支付宝与 PayPal 共用，避免两套发放分叉。
func (a *App) fulfillExternalPaid(ctx context.Context, order alipayOrderRow, tradeNo string, spec externalPaySpec) (map[string]any, error) {
	unlock, err := a.lockIAP(spec.LockScope, order.outTradeNo)
	if err != nil {
		return nil, err
	}
	defer unlock()

	tx, err := a.Store.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var verifyStatus, status string
	var owner int64
	err = tx.QueryRow(ctx, `SELECT user_id, verify_status, status FROM iap_orders WHERE id=$1 FOR UPDATE`, order.id).
		Scan(&owner, &verifyStatus, &status)
	if err != nil {
		return nil, err
	}
	if verifyStatus == iapVerifyVerified || status == iapStatusPaid {
		snap, err := iapOrderSnapshot(ctx, tx, order.id, true)
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return snap, nil
	}

	sku, err := loadSKUByID(ctx, tx, order.skuID)
	if err != nil {
		return nil, err
	}
	if sku == nil || !sku.Enabled {
		msg := "商品未映射"
		if sku != nil {
			msg = "商品未启用"
		}
		_ = finishIAPOrder(ctx, tx, order.id, iapOrderWrite{
			VerifyStatus: iapVerifyFailed, CreditStatus: iapCreditNone, Message: msg, SKU: sku,
			Status: iapStatusFailed, Channel: spec.Channel, Authority: spec.Authority, Environment: spec.Environment,
		})
		return commitIAPSnapshot(ctx, tx, owner, order.id, iapPurchase{
			Platform: spec.Platform, TransactionID: tradeNo, Source: spec.Source, Channel: spec.Channel,
		}, false)
	}

	now := time.Now().UTC()
	periodStart := now
	var periodEnd *time.Time
	membership := sku.Kind == iapKindMonth || sku.Kind == iapKindYear
	if membership {
		end := alipaySubscriptionEnd(now, sku)
		periodEnd = &end
	}
	if _, err := tx.Exec(ctx, `UPDATE iap_orders SET
		store_transaction_id=$1, original_transaction_id=$1, product_id=COALESCE(NULLIF(product_id,''), $2),
		updated_at=now() WHERE id=$3`, tradeNo, sku.Code, order.id); err != nil {
		return nil, err
	}

	write := iapOrderWrite{
		VerifyStatus: iapVerifyVerified,
		CreditStatus: iapCreditCredited,
		SKU:          sku,
		PeriodStart:  &periodStart,
		PeriodEnd:    periodEnd,
		Status:       iapStatusPaid,
		Authority:    spec.Authority,
		Channel:      spec.Channel,
		Environment:  spec.Environment,
		PaidAt:       &now,
	}
	in := iapPurchase{
		Platform:              spec.Platform,
		ProductID:             sku.Code,
		TransactionID:         tradeNo,
		OriginalTransactionID: tradeNo,
		Source:                spec.Source,
		Channel:               spec.Channel,
		Authority:             spec.Authority,
		Environment:           spec.Environment,
		ExpiresAt:             periodEnd,
		PurchasedAt:           &periodStart,
	}
	if membership {
		subStatus := "active"
		if periodEnd != nil && !periodEnd.After(now) {
			subStatus = "expired"
			write.CreditStatus = iapCreditExpired
		}
		subID, held, err := upsertIAPSubscription(ctx, tx, owner, sku, in, periodStart, *periodEnd, subStatus, order.id)
		if err != nil {
			return nil, err
		}
		write.SubscriptionID = &subID
		if held {
			write.CreditStatus = iapCreditDeferred
			write.Message = "下一期尚未开始"
			if start, end, ok := queuedMembershipWindow(ctx, tx, subID, periodEnd); ok {
				write.PeriodStart = &start
				write.PeriodEnd = &end
			}
		}
		if sku.Kind == iapKindYear && periodEnd != nil && !held {
			if periodEnd.After(now) {
				if err := syncYearDeckPass(ctx, tx, owner, *periodEnd); err != nil {
					return nil, err
				}
			} else if err := clampYearDeckPass(ctx, tx, owner, *periodEnd); err != nil {
				return nil, err
			}
		}
	}
	ful, err := loadOrderFulfillment(ctx, tx, order.id)
	if err != nil {
		return nil, err
	}
	if sku.Kind == iapKindYearlyUnlock {
		if write.CreditStatus == iapCreditCredited {
			year := ful.ReportYear
			if year <= 0 {
				year = beijingNow().Year()
			}
			if err := creditYearlyUnlock(ctx, tx, owner, year); err != nil {
				return nil, err
			}
		}
	} else if sku.Kind == iapKindQuotaPack {
		if write.CreditStatus == iapCreditCredited {
			member, err := hasActiveMembership(ctx, tx, owner)
			if err != nil {
				return nil, err
			}
			if !member {
				write.VerifyStatus = iapVerifyFailed
				write.CreditStatus = iapCreditNone
				write.Message = "仅会员可购买额度补充包"
			} else if !sku.Grant.Valid {
				write.CreditStatus = iapCreditUnconfig
			} else {
				grant := int(sku.Grant.Int64)
				write.Credited = &grant
				oid := order.id
				if _, err := creditQuota(ctx, tx, owner, grant, &oid, tradeNo, "iap_quota_pack"); err != nil {
					return nil, err
				}
			}
		}
	} else if isDeckKind(sku.Kind) {
		if write.CreditStatus == iapCreditCredited {
			product, err := loadDeckProductByCode(ctx, tx, sku.Code)
			if err != nil {
				return nil, err
			}
			msg, err := grantFrozenDecks(ctx, tx, owner, product, ful)
			if err != nil {
				return nil, err
			}
			if msg != "" {
				write.VerifyStatus = iapVerifyFailed
				write.CreditStatus = iapCreditNone
				write.Message = msg
			}
		}
	} else if write.CreditStatus == iapCreditCredited && !sku.Grant.Valid {
		write.CreditStatus = iapCreditUnconfig
	} else if write.CreditStatus == iapCreditCredited {
		grant := int(sku.Grant.Int64)
		write.Credited = &grant
		oid := order.id
		if _, err := creditQuota(ctx, tx, owner, grant, &oid, tradeNo, quotaReason(spec.Source, sku.Kind)); err != nil {
			return nil, err
		}
	}
	if err := finishIAPOrder(ctx, tx, order.id, write); err != nil {
		return nil, err
	}
	detail, _ := json.Marshal(map[string]any{
		"order_id": order.id, "channel": spec.Channel, "trade_no": tradeNo, "out_trade_no": order.outTradeNo,
	})
	if _, err := tx.Exec(ctx, `INSERT INTO audit_log(operator_id, action, object_type, object_id, detail, actor_kind)
		VALUES ($1,$2,'iap_order',$3,$4,'app_user')`, owner, spec.AuditAction, fmtID(order.id), string(detail)); err != nil {
		return nil, err
	}
	snap, err := iapOrderSnapshot(ctx, tx, order.id, false)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return snap, nil
}
