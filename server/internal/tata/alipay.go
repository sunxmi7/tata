package tata

import (
	"bytes"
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
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 支付宝 APP 一次性支付（Android）。代扣/支付并签约不在本期。
// 公开 notify 与登录 prepay/query 分离；金额以订单快照为准。

const (
	alipayMethodAppPay = "alipay.trade.app.pay"
	alipayMethodQuery  = "alipay.trade.query"
	alipayProductCode  = "QUICK_MSECURITY_PAY"
	alipayCharset      = "utf-8"
	alipayFormat       = "JSON"
	alipayVersion      = "1.0"
	alipaySignRSA2     = "RSA2"
)

// AlipayConfig 对应 config.yaml 的 alipay。勿提交真实密钥。
// CyclePay* 对齐 lumi 代扣字段，一期仅占位不启用。
type AlipayConfig struct {
	Enabled                     bool
	AppID                       string
	PrivateKey                  string // 商户应用私钥 PEM
	AlipayPublicKey             string // 支付宝公钥 PEM（验签）
	NotifyURL                   string
	Gateway                     string // 实际请求网关；测环境直接改此值为沙箱 URL（不以 useSandbox 切换）
	SignType                    string
	SellerID                    string
	TimeoutExpress              string
	CyclePayProductCode         string
	CyclePayPersonalProductCode string
	CyclePaySignScene           string
}

type alipayTradeQueryResult struct {
	TradeNo     string
	OutTradeNo  string
	TradeStatus string
	TotalAmount string
	AppID       string
	SellerID    string
	SubCode     string
	SubMsg      string
}

type alipayGatewayError struct {
	SubCode string
	SubMsg  string
}

func (e *alipayGatewayError) Error() string {
	if e == nil || e.SubMsg == "" {
		return "支付宝查单失败"
	}
	return e.SubMsg
}

type alipayClient interface {
	Ready() bool
	AppID() string
	SellerID() string
	BuildAppPayOrderStr(outTradeNo, subject, totalAmount string) (string, error)
	QueryTrade(ctx context.Context, outTradeNo string) (*alipayTradeQueryResult, error)
	VerifyNotify(values url.Values) error
}

// AlipayClient RSA2 签名的支付宝 OpenAPI 客户端。
type AlipayClient struct {
	cfg  AlipayConfig
	http *http.Client

	mu         sync.Mutex
	privateKey *rsa.PrivateKey
	publicKey  *rsa.PublicKey
}

func NewAlipayClient(cfg AlipayConfig) *AlipayClient {
	if strings.TrimSpace(cfg.SignType) == "" {
		cfg.SignType = alipaySignRSA2
	}
	if strings.TrimSpace(cfg.Gateway) == "" {
		cfg.Gateway = "https://openapi.alipay.com/gateway.do"
	}
	if strings.TrimSpace(cfg.TimeoutExpress) == "" {
		cfg.TimeoutExpress = "30m"
	}
	return &AlipayClient{
		cfg:  cfg,
		http: &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *AlipayClient) Ready() bool {
	if c == nil || !c.cfg.Enabled {
		return false
	}
	return strings.TrimSpace(c.cfg.AppID) != "" &&
		strings.TrimSpace(c.cfg.PrivateKey) != "" &&
		strings.TrimSpace(c.cfg.AlipayPublicKey) != "" &&
		strings.TrimSpace(c.cfg.NotifyURL) != ""
}

func (c *AlipayClient) AppID() string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.cfg.AppID)
}

func (c *AlipayClient) SellerID() string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.cfg.SellerID)
}

func (c *AlipayClient) BuildAppPayOrderStr(outTradeNo, subject, totalAmount string) (string, error) {
	if c == nil || !c.Ready() {
		return "", biz("支付宝未配置")
	}
	biz := map[string]any{
		"out_trade_no":    outTradeNo,
		"total_amount":    totalAmount,
		"subject":         subject,
		"product_code":    alipayProductCode,
		"timeout_express": c.cfg.TimeoutExpress,
	}
	if seller := c.SellerID(); seller != "" {
		biz["seller_id"] = seller
	}
	bizJSON, err := json.Marshal(biz)
	if err != nil {
		return "", err
	}
	params := map[string]string{
		"app_id":      c.cfg.AppID,
		"method":      alipayMethodAppPay,
		"format":      alipayFormat,
		"charset":     alipayCharset,
		"sign_type":   c.cfg.SignType,
		"timestamp":   time.Now().Format("2006-01-02 15:04:05"),
		"version":     alipayVersion,
		"notify_url":  c.cfg.NotifyURL,
		"biz_content": string(bizJSON),
	}
	sign, err := c.signRSA2(params)
	if err != nil {
		return "", err
	}
	params["sign"] = sign
	return encodeAlipayOrderStr(params), nil
}

func (c *AlipayClient) QueryTrade(ctx context.Context, outTradeNo string) (*alipayTradeQueryResult, error) {
	if c == nil || !c.Ready() {
		return nil, biz("支付宝未配置")
	}
	bizJSON, _ := json.Marshal(map[string]string{"out_trade_no": outTradeNo})
	params := map[string]string{
		"app_id":      c.cfg.AppID,
		"method":      alipayMethodQuery,
		"format":      alipayFormat,
		"charset":     alipayCharset,
		"sign_type":   c.cfg.SignType,
		"timestamp":   time.Now().Format("2006-01-02 15:04:05"),
		"version":     alipayVersion,
		"biz_content": string(bizJSON),
	}
	sign, err := c.signRSA2(params)
	if err != nil {
		return nil, err
	}
	params["sign"] = sign
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.Gateway, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=utf-8")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, biz("支付宝查单失败")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, biz("支付宝查单失败")
	}
	doc, err := parseAlipayQueryBody(body)
	if err != nil {
		return nil, err
	}
	if doc.Code != "10000" {
		if alipayTradeNotCreated(doc.SubCode, doc.SubMsg) {
			return &alipayTradeQueryResult{
				OutTradeNo:  outTradeNo,
				TradeStatus: "TRADE_NOT_EXIST",
				AppID:       c.cfg.AppID,
				SellerID:    c.SellerID(),
				SubCode:     doc.SubCode,
				SubMsg:      doc.SubMsg,
			}, nil
		}
		msg := doc.SubMsg
		if msg == "" {
			msg = doc.Msg
		}
		if msg == "" {
			msg = "支付宝查单失败"
		}
		return nil, &alipayGatewayError{SubCode: doc.SubCode, SubMsg: msg}
	}
	return &alipayTradeQueryResult{
		TradeNo:     doc.TradeNo,
		OutTradeNo:  doc.OutTradeNo,
		TradeStatus: doc.TradeStatus,
		TotalAmount: doc.TotalAmount,
		AppID:       c.cfg.AppID,
		SellerID:    c.SellerID(),
		SubCode:     doc.SubCode,
		SubMsg:      doc.SubMsg,
	}, nil
}

type alipayQueryDoc struct {
	Code        string `json:"code"`
	Msg         string `json:"msg"`
	SubCode     string `json:"sub_code"`
	SubMsg      string `json:"sub_msg"`
	TradeNo     string `json:"trade_no"`
	OutTradeNo  string `json:"out_trade_no"`
	TradeStatus string `json:"trade_status"`
	TotalAmount string `json:"total_amount"`
	BuyerLogon  string `json:"buyer_logon_id"`
}

// parseAlipayQueryBody 收下三种网关体：标准 JSON、把业务体再包成字符串的 JSON、表单。
// 顶层 error_response（验签失败等）按业务错误返回 sub_msg，不再一律说「响应无效」。
func parseAlipayQueryBody(body []byte) (alipayQueryDoc, error) {
	var doc alipayQueryDoc
	body = bytes.TrimSpace(body)
	body = bytes.TrimPrefix(body, []byte{0xEF, 0xBB, 0xBF})
	raw, err := alipayQueryRaw(body)
	if err != nil {
		return doc, err
	}
	if len(raw) > 0 && raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return doc, biz("支付宝查单响应无效")
		}
		raw = json.RawMessage(s)
	}
	if json.Unmarshal(raw, &doc) != nil || doc.Code == "" {
		return doc, biz("支付宝查单响应无效")
	}
	return doc, nil
}

func alipayQueryRaw(body []byte) (json.RawMessage, error) {
	if len(body) > 0 && body[0] == '{' {
		var wrap map[string]json.RawMessage
		if json.Unmarshal(body, &wrap) != nil {
			return nil, biz("支付宝查单响应无效")
		}
		if raw, ok := wrap["alipay_trade_query_response"]; ok {
			return raw, nil
		}
		if raw, ok := wrap["error_response"]; ok {
			return raw, nil
		}
		return nil, biz("支付宝查单响应无效")
	}
	vals, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, biz("支付宝查单响应无效")
	}
	s := vals.Get("alipay_trade_query_response")
	if s == "" {
		s = vals.Get("error_response")
	}
	if s == "" {
		return nil, biz("支付宝查单响应无效")
	}
	return json.RawMessage(s), nil
}

func logAlipay(step, orderUUID, outTradeNo, sku, tradeStatus, subCode, subMsg string, fulfilled bool) {
	log.Printf("alipay %s order_uuid=%s out_trade_no=%s sku=%s trade_status=%s sub_code=%s sub_msg=%q fulfilled=%t",
		step, orderUUID, outTradeNo, sku, tradeStatus, subCode, subMsg, fulfilled)
}

func alipayTradeNotCreated(subCode, subMsg string) bool {
	return subCode == "ACQ.TRADE_NOT_EXIST" || subMsg == "交易不存在"
}

func (c *AlipayClient) VerifyNotify(values url.Values) error {
	if c == nil || !c.Ready() {
		return biz("支付宝未配置")
	}
	sign := values.Get("sign")
	signType := values.Get("sign_type")
	if sign == "" {
		return biz("支付宝通知缺少签名")
	}
	if signType != "" && !strings.EqualFold(signType, alipaySignRSA2) {
		return biz("支付宝签名类型不正确")
	}
	content := alipaySignContent(values)
	pub, err := c.alipayKey()
	if err != nil {
		return biz("支付宝公钥无效")
	}
	sig, err := base64.StdEncoding.DecodeString(sign)
	if err != nil {
		return biz("支付宝签名无效")
	}
	sum := sha256.Sum256([]byte(content))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		return biz("支付宝验签失败")
	}
	return nil
}

func (c *AlipayClient) signRSA2(params map[string]string) (string, error) {
	key, err := c.merchantKey()
	if err != nil {
		return "", biz("支付宝商户私钥无效")
	}
	content := alipaySignContentMap(params)
	sum := sha256.Sum256([]byte(content))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

func (c *AlipayClient) merchantKey() (*rsa.PrivateKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.privateKey != nil {
		return c.privateKey, nil
	}
	key, err := parseRSAPrivateKey(c.cfg.PrivateKey)
	if err != nil {
		return nil, err
	}
	c.privateKey = key
	return key, nil
}

func (c *AlipayClient) alipayKey() (*rsa.PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.publicKey != nil {
		return c.publicKey, nil
	}
	key, err := parseRSAPublicKey(c.cfg.AlipayPublicKey)
	if err != nil {
		return nil, err
	}
	c.publicKey = key
	return key, nil
}

func parseRSAPrivateKey(raw string) (*rsa.PrivateKey, error) {
	raw = normalizePEM(raw)
	block, _ := pem.Decode([]byte(raw))
	if block == nil {
		return nil, errors.New("pem")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rk, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("not rsa")
		}
		return rk, nil
	}
	return x509.ParsePKCS1PrivateKey(block.Bytes)
}

func parseRSAPublicKey(raw string) (*rsa.PublicKey, error) {
	raw = normalizePEM(raw)
	block, _ := pem.Decode([]byte(raw))
	if block == nil {
		// 兼容支付宝控制台「纯 base64 公钥」
		der, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.TrimSpace(raw), "\n", ""))
		if err != nil {
			return nil, errors.New("pem")
		}
		return x509.ParsePKCS1PublicKey(der)
	}
	if pub, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		rk, ok := pub.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("not rsa")
		}
		return rk, nil
	}
	return x509.ParsePKCS1PublicKey(block.Bytes)
}

func normalizePEM(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.ReplaceAll(raw, `\n`, "\n")
	return raw
}

func alipaySignContent(values url.Values) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		if k == "sign" || k == "sign_type" {
			continue
		}
		if values.Get(k) == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+values.Get(k))
	}
	return strings.Join(parts, "&")
}

func alipaySignContentMap(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k, v := range params {
		if k == "sign" || v == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}
	return strings.Join(parts, "&")
}

func encodeAlipayOrderStr(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+url.QueryEscape(params[k]))
	}
	return strings.Join(parts, "&")
}

func newAlipayOutTradeNo() (string, error) {
	u, err := newOrderUUID()
	if err != nil {
		return "", err
	}
	// 支付宝 out_trade_no 限 64；去掉横线并加前缀
	return "T" + strings.ReplaceAll(u, "-", ""), nil
}

func minorToAlipayAmount(minor int64) string {
	return fmt.Sprintf("%d.%02d", minor/100, minor%100)
}

func parseAlipayAmountMinor(amount string) (int64, error) {
	amount = strings.TrimSpace(amount)
	if amount == "" {
		return 0, errors.New("empty")
	}
	parts := strings.SplitN(amount, ".", 2)
	yuan, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, err
	}
	var fen int64
	if len(parts) == 2 {
		frac := parts[1]
		if len(frac) == 1 {
			frac += "0"
		}
		if len(frac) > 2 {
			frac = frac[:2]
		}
		fen, err = strconv.ParseInt(frac, 10, 64)
		if err != nil {
			return 0, err
		}
	}
	return yuan*100 + fen, nil
}

// --- HTTP handlers ---

type alipayPrepayRequest struct {
	SkuCode    string `json:"sku_code"`
	ProductID  string `json:"product_id"`
	OrderUUID  string `json:"order_uuid"` // 可选：已有 pending 支付宝单
	DeckCode   string `json:"deck_code"`
	ReportYear int    `json:"report_year"`
}

func (a *App) appAlipayPrepay(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能下单")
	}
	if a.Alipay == nil || !a.Alipay.Ready() {
		return biz("支付宝未配置")
	}
	var req alipayPrepayRequest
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
		orderID    int64
		orderUUID  string
		outTradeNo string
		sku        *iapSKU
		amount     int64
		currency   string
		productID  string
	)
	if uuid := strings.TrimSpace(req.OrderUUID); uuid != "" {
		var channel, status string
		var amountN sql.NullInt64
		var cur, pid, code, kind string
		var skuID sql.NullInt64
		err = a.Store.QueryRow(r.Context(), `SELECT id, uuid, channel, status, external_order_no, amount_minor, currency,
			product_id, sku_id, sku_code, sku_kind
			FROM iap_orders WHERE uuid=$1 AND user_id=$2`, uuid, uid).Scan(
			&orderID, &orderUUID, &channel, &status, &outTradeNo, &amountN, &cur, &pid, &skuID, &code, &kind)
		if errors.Is(err, sql.ErrNoRows) {
			return biz("订单不存在")
		}
		if err != nil {
			return err
		}
		if channel != iapChannelAlipay {
			return biz("订单渠道不是支付宝")
		}
		if status != iapStatusPending && status != "" {
			return biz("订单状态不可支付")
		}
		if !amountN.Valid || amountN.Int64 <= 0 {
			return biz("订单金额未配置")
		}
		amount = amountN.Int64
		currency = cur
		productID = pid
		sku = &iapSKU{ID: skuID.Int64, Code: code, Kind: kind, DisplayName: code}
		if skuID.Valid {
			if full, loadErr := loadSKUByID(r.Context(), a.Store, skuID.Int64); loadErr == nil && full != nil {
				sku = full
			}
		}
		if outTradeNo == "" {
			outTradeNo, err = newAlipayOutTradeNo()
			if err != nil {
				return err
			}
			if _, err := a.Store.Exec(r.Context(), `UPDATE iap_orders SET external_order_no=$1, updated_at=now() WHERE id=$2`, outTradeNo, orderID); err != nil {
				return err
			}
		}
	} else {
		plan, planErr := a.resolveCreateSKU(r.Context(), iapCreateOrderRequest{
			SkuCode: req.SkuCode, ProductID: req.ProductID, Channel: iapChannelAlipay,
			DeckCode: req.DeckCode, ReportYear: req.ReportYear,
		}, iapChannelAlipay)
		if planErr != nil {
			return planErr
		}
		sku = plan.SKU
		if plan.Amount == nil {
			return biz("商品未配置价格，无法支付宝下单")
		}
		amount = plan.Amount.(int64)
		currency = plan.Currency
		if currency == "" {
			currency = "CNY"
		}
		if currency != "CNY" {
			return biz("支付宝仅支持 CNY")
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
		outTradeNo, err = newAlipayOutTradeNo()
		if err != nil {
			return err
		}
		err = a.Store.QueryRow(r.Context(), `INSERT INTO iap_orders(
			user_id, uuid, channel, status, sku_id, sku_code, sku_kind,
			platform, product_id, store_transaction_id, verify_status, credit_status, source,
			amount_minor, currency, external_order_no, verify_authority, deck_code, deck_codes, report_year)
			VALUES ($1,$2,$3,$4,$5,$6,$7,'android',$8,'','pending','none','alipay',$9,$10,$11,'',$12,$13,$14)
			RETURNING id`,
			uid, orderUUID, iapChannelAlipay, iapStatusPending, sku.ID, sku.Code, sku.Kind,
			productID, amount, currency, outTradeNo, plan.DeckCode, mustJSON(plan.DeckCodes), reportYear).Scan(&orderID)
		if err != nil {
			return err
		}
		subject := sku.DisplayName
		if subject == "" {
			subject = sku.Code
		}
		orderStr, err := a.Alipay.BuildAppPayOrderStr(outTradeNo, subject, minorToAlipayAmount(amount))
		if err != nil {
			logAlipay("prepay", orderUUID, outTradeNo, sku.Code, "", "", err.Error(), false)
			return err
		}
		logAlipay("prepay", orderUUID, outTradeNo, sku.Code, "", "", "", false)
		writeOK(w, map[string]any{
			"order_id":     orderID,
			"order_uuid":   orderUUID,
			"out_trade_no": outTradeNo,
			"order_str":    orderStr,
			"channel":      iapChannelAlipay,
			"status":       iapStatusPending,
			"amount_minor": amount,
			"currency":     currency,
			"sku_code":     sku.Code,
			"product_id":   productID,
			"total_amount": minorToAlipayAmount(amount),
		})
		return nil
	}

	subject := sku.DisplayName
	if subject == "" {
		subject = sku.Code
	}
	orderStr, err := a.Alipay.BuildAppPayOrderStr(outTradeNo, subject, minorToAlipayAmount(amount))
	if err != nil {
		logAlipay("prepay", orderUUID, outTradeNo, sku.Code, "", "", err.Error(), false)
		return err
	}
	logAlipay("prepay", orderUUID, outTradeNo, sku.Code, "", "", "", false)
	writeOK(w, map[string]any{
		"order_id":     orderID,
		"order_uuid":   orderUUID,
		"out_trade_no": outTradeNo,
		"order_str":    orderStr,
		"channel":      iapChannelAlipay,
		"status":       iapStatusPending,
		"amount_minor": amount,
		"currency":     currency,
		"sku_code":     sku.Code,
		"product_id":   productID,
		"total_amount": minorToAlipayAmount(amount),
	})
	return nil
}

func (a *App) appAlipayQuery(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能查单")
	}
	if a.Alipay == nil || !a.Alipay.Ready() {
		return biz("支付宝未配置")
	}
	var req struct {
		OrderUUID  string `json:"order_uuid"`
		OutTradeNo string `json:"out_trade_no"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	order, err := a.loadAlipayOrder(r.Context(), uid, strings.TrimSpace(req.OrderUUID), strings.TrimSpace(req.OutTradeNo))
	if err != nil {
		return err
	}
	if order.verifyStatus == iapVerifyVerified || order.status == iapStatusPaid {
		snap, err := iapOrderSnapshot(r.Context(), a.Store, order.id, true)
		if err != nil {
			return err
		}
		logAlipay("query", order.uuid, order.outTradeNo, order.skuCode, "TRADE_SUCCESS", "", "", true)
		writeOK(w, map[string]any{"order": snap, "trade_status": "TRADE_SUCCESS", "fulfilled": true, "idempotent": true})
		return nil
	}
	q, err := a.Alipay.QueryTrade(r.Context(), order.outTradeNo)
	if err != nil {
		subCode, subMsg := "", err.Error()
		var ge *alipayGatewayError
		if errors.As(err, &ge) {
			subCode, subMsg = ge.SubCode, ge.SubMsg
		}
		logAlipay("query", order.uuid, order.outTradeNo, order.skuCode, "", subCode, subMsg, false)
		if ge != nil {
			return biz(ge.Error())
		}
		return err
	}
	if q.TradeStatus != "TRADE_SUCCESS" && q.TradeStatus != "TRADE_FINISHED" {
		logAlipay("query", order.uuid, order.outTradeNo, order.skuCode, q.TradeStatus, q.SubCode, q.SubMsg, false)
		writeOK(w, map[string]any{
			"order_uuid":   order.uuid,
			"out_trade_no": order.outTradeNo,
			"trade_status": q.TradeStatus,
			"fulfilled":    false,
		})
		return nil
	}
	snap, err := a.markAlipayOrderPaid(r.Context(), order, q.TradeNo, q.TotalAmount, q.AppID)
	if err != nil {
		logAlipay("query", order.uuid, order.outTradeNo, order.skuCode, q.TradeStatus, q.SubCode, err.Error(), false)
		return err
	}
	a.attachEntitlements(r.Context(), uid, snap)
	logAlipay("query", order.uuid, order.outTradeNo, order.skuCode, q.TradeStatus, q.SubCode, q.SubMsg, true)
	writeOK(w, map[string]any{"order": snap, "trade_status": q.TradeStatus, "fulfilled": true, "idempotent": snap["idempotent"]})
	return nil
}

// appAlipayNotify 公开回调：成功必须回纯文本 success。
func (a *App) appAlipayNotify(w http.ResponseWriter, r *http.Request) error {
	if err := r.ParseForm(); err != nil {
		log.Printf("alipay notify verify_fail out_trade_no= trade_status= sub_code= sub_msg=%q fulfilled=false reason=%q", "", err.Error())
		http.Error(w, "fail", http.StatusBadRequest)
		return nil
	}
	if a.Alipay == nil || !a.Alipay.Ready() {
		logAlipay("notify", "", r.Form.Get("out_trade_no"), "", r.Form.Get("trade_status"), r.Form.Get("sub_code"), "支付宝未配置", false)
		http.Error(w, "fail", http.StatusOK)
		return nil
	}
	if err := a.Alipay.VerifyNotify(r.Form); err != nil {
		log.Printf("alipay notify verify_fail out_trade_no=%s trade_status=%s sub_code=%s sub_msg=%q fulfilled=false reason=%q",
			r.Form.Get("out_trade_no"), r.Form.Get("trade_status"), r.Form.Get("sub_code"), r.Form.Get("sub_msg"), err.Error())
		http.Error(w, "fail", http.StatusOK)
		return nil
	}
	appID := r.Form.Get("app_id")
	if want := a.Alipay.AppID(); want != "" && appID != want {
		logAlipay("notify", "", r.Form.Get("out_trade_no"), "", r.Form.Get("trade_status"), r.Form.Get("sub_code"), "支付宝 app_id 不匹配", false)
		http.Error(w, "fail", http.StatusOK)
		return nil
	}
	if seller := a.Alipay.SellerID(); seller != "" {
		if got := r.Form.Get("seller_id"); got != "" && got != seller {
			logAlipay("notify", "", r.Form.Get("out_trade_no"), "", r.Form.Get("trade_status"), r.Form.Get("sub_code"), "支付宝 seller_id 不匹配", false)
			http.Error(w, "fail", http.StatusOK)
			return nil
		}
	}
	status := r.Form.Get("trade_status")
	outTradeNo := r.Form.Get("out_trade_no")
	if status != "TRADE_SUCCESS" && status != "TRADE_FINISHED" {
		logAlipay("notify", "", outTradeNo, "", status, r.Form.Get("sub_code"), r.Form.Get("sub_msg"), false)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("success"))
		return nil
	}
	tradeNo := r.Form.Get("trade_no")
	totalAmount := r.Form.Get("total_amount")
	order, err := a.loadAlipayOrder(r.Context(), 0, "", outTradeNo)
	if err != nil {
		logAlipay("notify", "", outTradeNo, "", status, r.Form.Get("sub_code"), err.Error(), false)
		http.Error(w, "fail", http.StatusOK)
		return nil
	}
	if _, err := a.markAlipayOrderPaid(r.Context(), order, tradeNo, totalAmount, appID); err != nil {
		logAlipay("notify", order.uuid, order.outTradeNo, order.skuCode, status, r.Form.Get("sub_code"), err.Error(), false)
		http.Error(w, "fail", http.StatusOK)
		return nil
	}
	logAlipay("notify", order.uuid, order.outTradeNo, order.skuCode, status, r.Form.Get("sub_code"), r.Form.Get("sub_msg"), true)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("success"))
	return nil
}

type alipayOrderRow struct {
	id           int64
	uid          int64
	uuid         string
	outTradeNo   string
	status       string
	verifyStatus string
	amountMinor  int64
	currency     string
	skuID        int64
	productID    string
	skuCode      string
}

func (a *App) loadAlipayOrder(ctx context.Context, uid int64, orderUUID, outTradeNo string) (alipayOrderRow, error) {
	var row alipayOrderRow
	var amount sql.NullInt64
	var skuID sql.NullInt64
	var err error
	switch {
	case orderUUID != "":
		err = a.Store.QueryRow(ctx, `SELECT id, user_id, uuid, external_order_no, status, verify_status, amount_minor, currency, sku_id, product_id, sku_code
			FROM iap_orders WHERE uuid=$1 AND channel='alipay'`, orderUUID).
			Scan(&row.id, &row.uid, &row.uuid, &row.outTradeNo, &row.status, &row.verifyStatus, &amount, &row.currency, &skuID, &row.productID, &row.skuCode)
	case outTradeNo != "":
		err = a.Store.QueryRow(ctx, `SELECT id, user_id, uuid, external_order_no, status, verify_status, amount_minor, currency, sku_id, product_id, sku_code
			FROM iap_orders WHERE external_order_no=$1 AND channel='alipay'`, outTradeNo).
			Scan(&row.id, &row.uid, &row.uuid, &row.outTradeNo, &row.status, &row.verifyStatus, &amount, &row.currency, &skuID, &row.productID, &row.skuCode)
	default:
		return row, biz("请传 order_uuid 或 out_trade_no")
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

func (a *App) markAlipayOrderPaid(ctx context.Context, order alipayOrderRow, tradeNo, totalAmount, appID string) (map[string]any, error) {
	if appID != "" && a.Alipay != nil {
		if want := a.Alipay.AppID(); want != "" && appID != want {
			return nil, biz("支付宝 app_id 不匹配")
		}
	}
	paidMinor, err := parseAlipayAmountMinor(totalAmount)
	if err != nil {
		return nil, biz("支付宝金额无效")
	}
	if paidMinor != order.amountMinor {
		return nil, biz("支付宝金额与订单不一致")
	}
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return nil, biz("支付宝交易号为空")
	}

	unlock, err := a.lockIAP("alipay", order.outTradeNo)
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
			Status: iapStatusFailed, Channel: iapChannelAlipay, Authority: "alipay_notify",
		})
		return commitIAPSnapshot(ctx, tx, owner, order.id, iapPurchase{
			Platform: "android", TransactionID: tradeNo, Source: "alipay", Channel: iapChannelAlipay,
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
		Authority:    "alipay_notify",
		Channel:      iapChannelAlipay,
		PaidAt:       &now,
	}
	in := iapPurchase{
		Platform:              "android",
		ProductID:             sku.Code,
		TransactionID:         tradeNo,
		OriginalTransactionID: tradeNo,
		Source:                "alipay",
		Channel:               iapChannelAlipay,
		Authority:             "alipay_notify",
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
			if start, end, ok := queuedMembershipWindow(ctx, tx, subID, order.id, periodEnd); ok {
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
			} else if grant, ok := quotaPool(sku.Actual, sku.Grant); !ok {
				write.CreditStatus = iapCreditUnconfig
			} else {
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
	} else if _, ok := quotaPool(sku.Actual, sku.Grant); write.CreditStatus == iapCreditCredited && !ok {
		write.CreditStatus = iapCreditUnconfig
	} else if write.CreditStatus == iapCreditCredited {
		grant, _ := quotaPool(sku.Actual, sku.Grant)
		write.Credited = &grant
		oid := order.id
		if _, err := creditQuota(ctx, tx, owner, grant, &oid, tradeNo, quotaReason("alipay", sku.Kind)); err != nil {
			return nil, err
		}
	}
	if err := finishIAPOrder(ctx, tx, order.id, write); err != nil {
		return nil, err
	}
	detail, _ := json.Marshal(map[string]any{
		"order_id": order.id, "channel": iapChannelAlipay, "trade_no": tradeNo, "out_trade_no": order.outTradeNo,
	})
	if _, err := tx.Exec(ctx, `INSERT INTO audit_log(operator_id, action, object_type, object_id, detail, actor_kind)
		VALUES ($1,'iap_alipay','iap_order',$2,$3,'app_user')`, owner, fmtID(order.id), string(detail)); err != nil {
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

func alipaySubscriptionEnd(start time.Time, sku *iapSKU) time.Time {
	n := 1
	if sku.PeriodCount.Valid && sku.PeriodCount.Int64 > 0 {
		n = int(sku.PeriodCount.Int64)
	}
	switch sku.PeriodUnit {
	case "year":
		return start.AddDate(n, 0, 0)
	default:
		return start.AddDate(0, n, 0)
	}
}

func loadSKUByID(ctx context.Context, q rowQuery, id int64) (*iapSKU, error) {
	if id <= 0 {
		return nil, nil
	}
	var sku iapSKU
	err := q.QueryRow(ctx, `SELECT id, code, kind, quota_grant, actual_quota, enabled,
		period_unit, period_count, price_amount_minor, price_currency, display_name
		FROM iap_skus WHERE id=$1`, id).Scan(
		&sku.ID, &sku.Code, &sku.Kind, &sku.Grant, &sku.Actual, &sku.Enabled,
		&sku.PeriodUnit, &sku.PeriodCount, &sku.PriceMinor, &sku.Currency, &sku.DisplayName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sku, nil
}
