package tata

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

func writeEncErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"code":       status*100 + 1, // 例如 44001；App 以 error_code 为准
		"data":       nil,
		"message":    msg,
		"error_code": code,
	})
}

func (a *App) encEnabled() bool {
	return a != nil && a.Enc != nil && a.Enc.Enabled && a.Enc.HasAnyKey()
}

func (a *App) encAllowPlain() bool {
	return a != nil && a.Enc != nil && a.Enc.AllowPlaintext
}

func encProtected(method, path string) bool {
	switch path {
	case "/api/app/v1/iap/orders",
		"/api/app/v1/iap/verify",
		"/api/app/v1/iap/restore",
		"/api/app/v1/iap/config",
		"/api/app/v1/redeem",
		"/api/app/v1/invites/accept",
		"/api/app/v1/quota",
		"/api/app/v1/iap/entitlements":
		return true
	}
	if method == http.MethodPost && strings.HasPrefix(path, "/api/app/v1/yearly-reports/") && strings.HasSuffix(path, "/unlock") {
		return true
	}
	return false
}

// enc 包裹清单接口：解密请求、加密响应。业务 handler 仍收明文 JSON。
func (a *App) enc(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !encProtected(r.Method, r.URL.Path) || !a.encEnabled() {
			next(w, r)
			return
		}
		ver := strings.TrimSpace(r.Header.Get("X-Enc-Ver"))
		if ver == "" {
			if a.encAllowPlain() {
				next(w, r)
				return
			}
			writeEncErr(w, http.StatusBadRequest, "ENC_REQUIRED", "该接口需要加密")
			return
		}
		if ver != encProtoVer {
			writeEncErr(w, http.StatusBadRequest, "ENC_REQUIRED", "该接口需要加密")
			return
		}
		a.serveEncrypted(w, r, next)
	}
}

func (a *App) serveEncrypted(w http.ResponseWriter, r *http.Request, next http.HandlerFunc) {
	kv := a.kv()
	if kv == nil {
		writeEncErr(w, http.StatusServiceUnavailable, "ENC_SESSION_EXPIRED", "加密服务暂不可用")
		return
	}
	kid := strings.TrimSpace(r.Header.Get("X-Enc-Kid"))
	ts := strings.TrimSpace(r.Header.Get("X-Enc-Ts"))
	nonceB64 := strings.TrimSpace(r.Header.Get("X-Enc-Nonce"))
	auth := r.Header.Get("Authorization")
	if kid == "" || ts == "" || nonceB64 == "" || !strings.HasPrefix(auth, "Bearer ") {
		writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
		return
	}
	tsMS, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
		return
	}
	nowMS := time.Now().UnixMilli()
	diff := nowMS - tsMS
	if diff < 0 {
		diff = -diff
	}
	if diff > encTSWindowMS {
		writeEncErr(w, http.StatusBadRequest, "ENC_TS", "请检查系统时间")
		return
	}
	nonce, err := encB64Decode(nonceB64)
	if err != nil || len(nonce) != encNonceSize {
		writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
		return
	}

	raw, ok, err := kv.Get(encSessKey(kid))
	if err != nil {
		log.Printf("enc sess get kid=%s path=%s err=%v", kid, r.URL.Path, err)
		writeEncErr(w, http.StatusServiceUnavailable, "ENC_SESSION_EXPIRED", "加密服务暂不可用")
		return
	}
	if !ok {
		writeEncErr(w, 440, "ENC_SESSION_EXPIRED", "加密会话已过期")
		return
	}
	sess, err := parseEncSession(raw)
	if err != nil {
		writeEncErr(w, 440, "ENC_SESSION_EXPIRED", "加密会话已过期")
		return
	}
	if time.Now().Unix() > sess.Exp || sess.Kex != encKexSuite {
		_ = kv.Del(encSessKey(kid))
		writeEncErr(w, 440, "ENC_SESSION_EXPIRED", "加密会话已过期")
		return
	}
	authSHA := encSHA256Hex(auth)
	if subtle.ConstantTimeCompare([]byte(authSHA), []byte(sess.TokenSHA)) != 1 {
		writeEncErr(w, http.StatusUnauthorized, "ENC_SESSION", "未登录或令牌无效")
		return
	}

	okNX, err := kv.SetNX(encReplayKey(kid, nonceB64), "1", time.Duration(encReplayTTLSec)*time.Second)
	if err != nil {
		log.Printf("enc replay kid=%s path=%s err=%v", kid, r.URL.Path, err)
		writeEncErr(w, http.StatusServiceUnavailable, "ENC_SESSION_EXPIRED", "加密服务暂不可用")
		return
	}
	if !okNX {
		writeEncErr(w, http.StatusConflict, "ENC_REPLAY", "请求不可重复")
		return
	}

	kReq, err := encB64Decode(sess.KReqB64)
	if err != nil || len(kReq) != 32 {
		writeEncErr(w, 440, "ENC_SESSION_EXPIRED", "加密会话已过期")
		return
	}
	kResp, err := encB64Decode(sess.KRespB64)
	if err != nil || len(kResp) != 32 {
		writeEncErr(w, 440, "ENC_SESSION_EXPIRED", "加密会话已过期")
		return
	}

	query := ""
	if r.URL.RawQuery != "" {
		query = r.URL.RawQuery
	}
	aad := encReqAAD(r.Method, r.URL.Path, query, ts, nonceB64, authSHA)

	switch r.Method {
	case http.MethodGet:
		macB64 := strings.TrimSpace(r.Header.Get("X-Enc-Mac"))
		mac, merr := encB64Decode(macB64)
		if merr != nil || len(mac) != 32 {
			writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
			return
		}
		want := encHMAC(kReq, aad)
		if !hmac.Equal(mac, want) {
			writeEncErr(w, http.StatusBadRequest, "ENC_MAC", "请求校验失败")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(nil))
	case http.MethodPost:
		var body struct {
			CT string `json:"ct"`
		}
		rawBody, rerr := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		_ = r.Body.Close()
		if rerr != nil {
			writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
			return
		}
		if err := json.Unmarshal(rawBody, &body); err != nil || strings.TrimSpace(body.CT) == "" {
			writeEncErr(w, http.StatusBadRequest, "ENC_REQUIRED", "该接口需要加密")
			return
		}
		ct, cerr := encB64Decode(body.CT)
		if cerr != nil || len(ct) < encTagSize {
			writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
			return
		}
		plain, oerr := encAESGCMOpen(kReq, nonce, ct, []byte(aad))
		if oerr != nil {
			writeEncErr(w, http.StatusBadRequest, "ENC_DECRYPT", "请求解密失败")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(plain))
		r.ContentLength = int64(len(plain))
		r.Header.Set("Content-Type", "application/json")
	default:
		writeEncErr(w, http.StatusBadRequest, "ENC_REQUIRED", "该接口需要加密")
		return
	}

	buf := &encCapture{h: make(http.Header)}
	next(buf, r)

	respNonce := make([]byte, encNonceSize)
	if _, err := rand.Read(respNonce); err != nil {
		writeEncErr(w, http.StatusInternalServerError, "ENC_FORMAT", "加密失败")
		return
	}
	respNonceB64 := encB64Encode(respNonce)
	status := buf.code
	if status == 0 {
		status = http.StatusOK
	}
	respAAD := encRespAAD(status, nonceB64, respNonceB64, kid)
	ct, err := encAESGCMSeal(kResp, respNonce, buf.buf.Bytes(), []byte(respAAD))
	if err != nil {
		log.Printf("enc seal kid=%s path=%s err=%v", kid, r.URL.Path, err)
		writeEncErr(w, http.StatusInternalServerError, "ENC_FORMAT", "加密失败")
		return
	}
	for k, vv := range buf.h {
		if strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Content-Type") {
			continue
		}
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Enc-Ver", encProtoVer)
	w.Header().Set("X-Enc-Kid", kid)
	w.Header().Set("X-Enc-Req-Nonce", nonceB64)
	w.Header().Set("X-Enc-Nonce", respNonceB64)
	writeJSON(w, status, map[string]any{"ct": encB64Encode(ct)})
}

type encCapture struct {
	h    http.Header
	code int
	buf  bytes.Buffer
}

func (c *encCapture) Header() http.Header { return c.h }
func (c *encCapture) Write(b []byte) (int, error) {
	if c.code == 0 {
		c.code = http.StatusOK
	}
	return c.buf.Write(b)
}
func (c *encCapture) WriteHeader(statusCode int) { c.code = statusCode }

func (a *App) appCryptoHandshake(w http.ResponseWriter, r *http.Request) error {
	if !a.encEnabled() {
		writeEncErr(w, http.StatusBadRequest, "ENC_KEY_VER", "加密未启用")
		return nil
	}
	kv := a.kv()
	if kv == nil {
		writeEncErr(w, http.StatusServiceUnavailable, "ENC_SESSION_EXPIRED", "加密服务暂不可用")
		return nil
	}
	ip := ipFrom(r.Context())
	if ip == "" {
		ip = "unknown"
	}
	n, err := kv.IncrExpire(encHandshakeRateKey(ip), time.Minute)
	if err != nil {
		writeEncErr(w, http.StatusServiceUnavailable, "ENC_SESSION_EXPIRED", "加密服务暂不可用")
		return nil
	}
	if n > encHandshakeLimit {
		writeEncErr(w, http.StatusTooManyRequests, "ENC_RATE_LIMIT", "握手过于频繁")
		return nil
	}

	var req struct {
		KeyVer      int    `json:"key_ver"`
		CPub        string `json:"c_pub"`
		KEMPub      string `json:"kem_pub"`
		ClientNonce string `json:"client_nonce"`
	}
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil {
		writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
		return nil
	}
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
		return nil
	}
	seed, ok := a.Enc.seed(req.KeyVer)
	if !ok {
		writeEncErr(w, http.StatusBadRequest, "ENC_KEY_VER", "不支持的密钥版本")
		return nil
	}
	cPubRaw := strings.TrimSpace(req.CPub)
	cNonceRaw := strings.TrimSpace(req.ClientNonce)
	cPub, err := encB64Decode(cPubRaw)
	if err != nil || len(cPub) != 32 || encAllZero(cPub) {
		writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
		return nil
	}
	clientNonce, err := encB64Decode(cNonceRaw)
	if err != nil || len(clientNonce) != 16 {
		writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
		return nil
	}
	// 混合握手必须带 ML-KEM-768 公钥；缺失或非法一律拒绝，不回落到纯 X25519。
	kemPubRaw := strings.TrimSpace(req.KEMPub)
	kemPub, err := encB64Decode(kemPubRaw)
	if err != nil {
		writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
		return nil
	}
	kemKey, err := mlkem.NewEncapsulationKey768(kemPub)
	if err != nil {
		writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
		return nil
	}

	curve := ecdh.X25519()
	sPriv, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	sPub := sPriv.PublicKey().Bytes()
	peer, err := curve.NewPublicKey(cPub)
	if err != nil {
		writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
		return nil
	}
	shared, err := sPriv.ECDH(peer)
	if err != nil {
		writeEncErr(w, http.StatusBadRequest, "ENC_FORMAT", "加密头不正确")
		return nil
	}
	kemShared, kemCT := kemKey.Encapsulate()
	serverNonce := make([]byte, 16)
	if _, err := rand.Read(serverNonce); err != nil {
		return err
	}
	kReq, kResp, err := encDeriveKeys(kemShared, shared, clientNonce, serverNonce)
	if err != nil {
		return err
	}
	kid := uuid.NewString()
	exp := time.Now().Unix() + encSessTTLSec
	sPubB64 := encB64Encode(sPub)
	kemCTB64 := encB64Encode(kemCT)
	serverNonceB64 := encB64Encode(serverNonce)
	msg := encHandshakeSignMessage(kid, req.KeyVer, cPubRaw, sPubB64, kemPubRaw, kemCTB64, cNonceRaw, serverNonceB64, exp)
	sig, err := encSignEd25519(seed, msg)
	if err != nil {
		return err
	}

	var userID *int64
	tokenSHA := encSHA256Hex(r.Header.Get("Authorization"))
	if uid, aerr := a.appActor(r); aerr == nil && uid > 0 {
		userID = &uid
	}

	sess := encSession{
		UserID:   userID,
		TokenSHA: tokenSHA,
		KReqB64:  encB64Encode(kReq),
		KRespB64: encB64Encode(kResp),
		Exp:      exp,
		KeyVer:   req.KeyVer,
		Kex:      encKexSuite,
	}
	payload, err := sess.marshal()
	if err != nil {
		return err
	}
	if err := kv.Set(encSessKey(kid), payload, time.Duration(encSessTTLSec)*time.Second); err != nil {
		writeEncErr(w, http.StatusServiceUnavailable, "ENC_SESSION_EXPIRED", "加密服务暂不可用")
		return nil
	}
	if userID != nil {
		_ = kv.AddMember(encUserKey(*userID), kid, time.Duration(encSessTTLSec)*time.Second)
	}

	writeOK(w, map[string]any{
		"kid":          kid,
		"key_ver":      req.KeyVer,
		"s_pub":        sPubB64,
		"kem_ct":       kemCTB64,
		"server_nonce": serverNonceB64,
		"exp":          exp,
		"sig":          encB64Encode(sig),
	})
	return nil
}

func (a *App) dropEncSessions(uid int64) {
	kv := a.kv()
	if kv == nil || uid <= 0 {
		return
	}
	index := encUserKey(uid)
	members, err := kv.Members(index)
	if err == nil {
		for _, kid := range members {
			_ = kv.Del(encSessKey(kid))
		}
	}
	_ = kv.Del(index)
}
