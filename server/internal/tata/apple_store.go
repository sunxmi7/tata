package tata

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// App Store Server API（IAP 真实验单）。与 Sign in with Apple（apple.go）密钥分离。

const (
	appleStoreProdBase    = "https://api.storekit.itunes.apple.com"
	appleStoreSandboxBase = "https://api.storekit-sandbox.itunes.apple.com"
	appleStoreJWTAudience = "appstoreconnect-v1"

	iapChannelApple  = "apple_iap"
	iapChannelAlipay = "alipay"
	iapChannelPlay   = "play"

	iapStatusPending  = "pending"
	iapStatusPaid     = "paid"
	iapStatusFailed   = "failed"
	iapStatusRefunded = "refunded"

	iapAuthorityAPI   = "app_store_api"
	iapAuthorityLocal = "local_legacy"
	iapEnvSandbox     = "Sandbox"
	iapEnvProduction  = "Production"
	iapSourceCreate   = "create"
)

// AppleIAPConfig 对应 config.yaml 的 apple.iap。勿提交真实密钥。
// sharedSecret / excludeOldTransactions 对齐 lumi 旧 verifyReceipt，主路径仍为 Server API。
type AppleIAPConfig struct {
	Enabled                bool
	IssuerID               string
	KeyID                  string
	PrivateKey             string // PKCS8 PEM（.p8 内容）
	BundleID               string
	SharedSecret           string // 旧 verifyReceipt shared secret
	ExcludeOldTransactions bool
	RealVerify             bool // true 时 app_store 必须走 Server API
	PreferSandbox          bool // true：沙箱优先，交易不存在再打正式。false：只打正式地址
}

type appleStoreTxn struct {
	TransactionID         string
	OriginalTransactionID string
	ProductID             string
	BundleID              string
	Environment           string
	PurchaseDate          time.Time
	ExpiresDate           *time.Time
	RevocationDate        *time.Time
	Type                  string
	TransactionReason     string
	AppAccountToken       string
	RawPayload            map[string]any
}

type appleStoreClient interface {
	Ready() bool
	RealVerifyEnabled() bool
	PreferSandbox() bool
	BundleID() string
	GetTransaction(ctx context.Context, transactionID, environmentHint string) (*appleStoreTxn, error)
}

// AppleStoreClient 调用 App Store Server API Get Transaction Info。
type AppleStoreClient struct {
	cfg  AppleIAPConfig
	http *http.Client

	mu  sync.Mutex
	key *ecdsa.PrivateKey
}

func NewAppleStoreClient(cfg AppleIAPConfig) *AppleStoreClient {
	return &AppleStoreClient{
		cfg:  cfg,
		http: &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *AppleStoreClient) Ready() bool {
	if c == nil || !c.cfg.Enabled {
		return false
	}
	return strings.TrimSpace(c.cfg.IssuerID) != "" &&
		strings.TrimSpace(c.cfg.KeyID) != "" &&
		strings.TrimSpace(c.cfg.PrivateKey) != "" &&
		strings.TrimSpace(c.cfg.BundleID) != ""
}

func (c *AppleStoreClient) RealVerifyEnabled() bool {
	return c != nil && c.Ready() && c.cfg.RealVerify
}

func (c *AppleStoreClient) PreferSandbox() bool {
	return c != nil && c.cfg.PreferSandbox
}

func (c *AppleStoreClient) BundleID() string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.cfg.BundleID)
}

func (c *AppleStoreClient) GetTransaction(ctx context.Context, transactionID, environmentHint string) (*appleStoreTxn, error) {
	if c == nil || !c.Ready() {
		return nil, biz("苹果 IAP 未配置")
	}
	transactionID = strings.TrimSpace(transactionID)
	if transactionID == "" {
		return nil, biz("交易号不正确")
	}
	hosts := appleStoreHosts(environmentHint, c.cfg.PreferSandbox)
	var lastErr error
	for _, base := range hosts {
		txn, err := c.getTransactionAt(ctx, base, transactionID)
		if err == nil {
			return txn, nil
		}
		lastErr = err
		var be *bizError
		if errors.As(err, &be) && be.msg == "苹果交易不存在" {
			continue
		}
		// 非 404 类错误不盲目切换环境
		if !isAppleNotFound(err) {
			return nil, err
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, biz("苹果交易校验失败")
}

func appleStoreHosts(hint string, preferSandbox bool) []string {
	if !preferSandbox {
		return []string{appleStoreProdBase}
	}
	hint = strings.TrimSpace(hint)
	switch {
	case strings.EqualFold(hint, iapEnvProduction) || strings.EqualFold(hint, "production"):
		return []string{appleStoreProdBase, appleStoreSandboxBase}
	default:
		return []string{appleStoreSandboxBase, appleStoreProdBase}
	}
}

func isAppleNotFound(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "404") || strings.Contains(msg, "交易不存在")
}

func (c *AppleStoreClient) getTransactionAt(ctx context.Context, base, transactionID string) (*appleStoreTxn, error) {
	token, err := c.bearerToken()
	if err != nil {
		return nil, err
	}
	url := strings.TrimRight(base, "/") + "/inApps/v1/transactions/" + transactionID
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, biz("苹果验单请求失败")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, biz("苹果验单响应读取失败")
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, biz("苹果交易不存在")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("apple store api %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	var doc struct {
		SignedTransactionInfo string `json:"signedTransactionInfo"`
	}
	if err := json.Unmarshal(body, &doc); err != nil || strings.TrimSpace(doc.SignedTransactionInfo) == "" {
		return nil, biz("苹果验单响应无效")
	}
	return decodeAppleSignedTransaction(doc.SignedTransactionInfo)
}

func (c *AppleStoreClient) bearerToken() (string, error) {
	key, err := c.privateKey()
	if err != nil {
		return "", err
	}
	now := time.Now()
	claims := jwt.MapClaims{
		"iss": c.cfg.IssuerID,
		"iat": now.Unix(),
		"exp": now.Add(20 * time.Minute).Unix(),
		"aud": appleStoreJWTAudience,
		"bid": c.cfg.BundleID,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	tok.Header["kid"] = c.cfg.KeyID
	tok.Header["typ"] = "JWT"
	return tok.SignedString(key)
}

func (c *AppleStoreClient) privateKey() (*ecdsa.PrivateKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key != nil {
		return c.key, nil
	}
	key, err := parseECDSAP8(c.cfg.PrivateKey)
	if err != nil {
		return nil, biz("苹果 IAP 私钥无效")
	}
	c.key = key
	return key, nil
}

func parseECDSAP8(raw string) (*ecdsa.PrivateKey, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("empty key")
	}
	// 允许配置里用 \n 转义
	raw = strings.ReplaceAll(raw, `\n`, "\n")
	block, _ := pem.Decode([]byte(raw))
	if block == nil {
		return nil, errors.New("pem")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	ec, ok := key.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("not ecdsa")
	}
	return ec, nil
}

// decodeAppleSignedTransaction 不验签，只用于经 HTTPS 从 App Store Server API 取回的数据。
func decodeAppleSignedTransaction(jws string) (*appleStoreTxn, error) {
	payload, err := decodeJWSPayload(jws)
	if err != nil {
		return nil, biz("苹果交易票据无效")
	}
	return parseAppleTransaction(payload)
}

func parseAppleTransaction(payload []byte) (*appleStoreTxn, error) {
	var raw map[string]any
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil, biz("苹果交易票据无效")
	}
	txn := &appleStoreTxn{RawPayload: raw}
	txn.TransactionID = stringField(raw, "transactionId")
	txn.OriginalTransactionID = stringField(raw, "originalTransactionId")
	txn.ProductID = stringField(raw, "productId")
	txn.BundleID = stringField(raw, "bundleId")
	txn.Environment = stringField(raw, "environment")
	txn.Type = stringField(raw, "type")
	txn.TransactionReason = stringField(raw, "transactionReason")
	txn.AppAccountToken = stringField(raw, "appAccountToken")
	if ms, ok := int64Field(raw, "purchaseDate"); ok {
		txn.PurchaseDate = time.UnixMilli(ms).UTC()
	}
	if ms, ok := int64Field(raw, "expiresDate"); ok && ms > 0 {
		t := time.UnixMilli(ms).UTC()
		txn.ExpiresDate = &t
	}
	if ms, ok := int64Field(raw, "revocationDate"); ok && ms > 0 {
		t := time.UnixMilli(ms).UTC()
		txn.RevocationDate = &t
	}
	if txn.TransactionID == "" || txn.ProductID == "" {
		return nil, biz("苹果交易票据缺少字段")
	}
	if txn.OriginalTransactionID == "" {
		txn.OriginalTransactionID = txn.TransactionID
	}
	return txn, nil
}

func decodeJWSPayload(jws string) ([]byte, error) {
	parts := strings.Split(jws, ".")
	if len(parts) < 2 {
		return nil, errors.New("jws")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		// 兼容标准 padding
		payload, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return nil, err
		}
	}
	return payload, nil
}

func stringField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		return fmt.Sprintf("%.0f", t)
	case json.Number:
		return t.String()
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

func int64Field(m map[string]any, key string) (int64, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch t := v.(type) {
	case float64:
		return int64(t), true
	case json.Number:
		n, err := t.Int64()
		return n, err == nil
	case string:
		var n int64
		_, err := fmt.Sscan(t, &n)
		return n, err == nil
	default:
		return 0, false
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func channelForPlatform(platform string) string {
	switch platform {
	case iapPlatformPlay:
		return iapChannelPlay
	default:
		return iapChannelApple
	}
}

func platformForChannel(channel string) string {
	switch channel {
	case iapChannelPlay:
		return iapPlatformPlay
	case iapChannelAlipay:
		return "android"
	default:
		return iapPlatformAppStore
	}
}

func newOrderUUID() (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}
