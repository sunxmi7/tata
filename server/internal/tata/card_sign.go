package tata

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	cardSignSkew   = 30 * time.Second
	cardSignBucket = time.Hour
	cardSignTTLDef = 12 * time.Hour
)

// cardSignSecret 为空时不签名，下载也不校验。启动时由配置写入。
var (
	cardSignSecret []byte
	cardSignTTL    = cardSignTTLDef
)

// SetCardAssetSigner 启用牌背、牌面短时签名。secret 为空则关闭。
// 同一小时内签发的地址相同，便于客户端按 URL 缓存；过期后裸地址无法再下。
func SetCardAssetSigner(secret []byte, ttl time.Duration) {
	cardSignSecret = append([]byte(nil), secret...)
	if ttl <= 0 {
		cardSignTTL = cardSignTTLDef
	} else {
		cardSignTTL = ttl
	}
}

func protectedCardAssetPath(path string) bool {
	switch {
	case strings.HasPrefix(path, "/uploads/cards/"):
		return true
	case strings.HasPrefix(path, "/uploads/decks/"):
		return true
	case strings.HasPrefix(path, "/uploads/custom/"):
		return true
	default:
		return false
	}
}

func signCardAssetURL(raw string) string {
	if len(cardSignSecret) == 0 || strings.TrimSpace(raw) == "" {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || !protectedCardAssetPath(u.Path) {
		return raw
	}
	exp := cardSignExpiry(time.Now())
	q := u.Query()
	q.Set("exp", strconv.FormatInt(exp, 10))
	q.Set("sig", cardAssetSig(u.Path, exp))
	u.RawQuery = q.Encode()
	if u.Scheme == "" && u.Host == "" {
		return u.Path + "?" + u.RawQuery
	}
	return u.String()
}

func cardSignExpiry(now time.Time) int64 {
	bucket := int64(cardSignBucket.Seconds())
	issued := now.Unix() / bucket * bucket
	return issued + int64(cardSignTTL.Seconds())
}

func cardAssetSig(path string, exp int64) string {
	mac := hmac.New(sha256.New, cardSignSecret)
	_, _ = mac.Write([]byte(path))
	_, _ = mac.Write([]byte{'\n'})
	_, _ = mac.Write([]byte(strconv.FormatInt(exp, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

func cardAssetAuthorized(r *http.Request, uploadName string) bool {
	path := "/uploads/" + strings.TrimPrefix(uploadName, "/")
	if !protectedCardAssetPath(path) {
		return true
	}
	if len(cardSignSecret) == 0 {
		return true
	}
	if r == nil || r.URL == nil {
		return false
	}
	exp, err := strconv.ParseInt(r.URL.Query().Get("exp"), 10, 64)
	if err != nil {
		return false
	}
	now := time.Now().Unix()
	if now > exp+int64(cardSignSkew.Seconds()) {
		return false
	}
	if exp > now+int64((cardSignTTL+time.Minute).Seconds()) {
		return false
	}
	sig := r.URL.Query().Get("sig")
	expected := cardAssetSig(path, exp)
	if len(sig) != len(expected) {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(expected))
}

// canonicalStoredAsset 去掉牌图地址上的签名参数，避免把短时链接写进库。
func canonicalStoredAsset(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || !protectedCardAssetPath(u.Path) {
		return raw
	}
	q := u.Query()
	q.Del("exp")
	q.Del("sig")
	u.RawQuery = q.Encode()
	if u.Scheme == "" && u.Host == "" {
		if u.RawQuery == "" {
			return u.Path
		}
		return u.Path + "?" + u.RawQuery
	}
	return u.String()
}
