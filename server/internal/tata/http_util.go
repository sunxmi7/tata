package tata

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type bizError struct {
	msg  string
	code string // 稳定错误码（error_code）。空表示尚未归类的业务错误，仅凭 message。
}

func (e *bizError) Error() string { return e.msg }

func biz(msg string) error { return &bizError{msg: msg} }

// bizCode 带稳定错误码的业务错误，供 App 端按码分支，而不是匹配中文 message。
func bizCode(code, msg string) error { return &bizError{msg: msg, code: code} }

const displayLabelQuota = "额度"

type authFail struct{}

func (authFail) Error() string { return "unauthorized" }

func writeOK(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, map[string]any{"code": 0, "data": data, "message": ""})
}

func writeErr(w http.ResponseWriter, r *http.Request, status int, msg string) {
	ctx := context.Background()
	if r != nil {
		ctx = r.Context()
	}
	writeErrCode(w, status, "", T(ctx, msg))
}

// writeErrCode 带 error_code 的错误包络。error_code 为稳定分类码，message 按请求语言本地化。
func writeErrCode(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"code": 1, "data": nil, "message": msg, "error_code": code})
}

func writeErrCodeLang(w http.ResponseWriter, ctx context.Context, status int, code, msg string) {
	writeErrCode(w, status, code, T(ctx, msg))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return bizCode("invalid_request_body", "请求字段不正确")
	}
	return nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, bizCode("invalid_path_id", "id 不正确")
	}
	return id, nil
}

type App struct {
	Store      *Store
	JWTSecret  []byte
	Redis      redisLocker
	KV         kvStore
	Mail       Mailer
	WeChat     wechatExchanger
	Apple      appleVerifier
	AppleStore appleStoreClient
	Alipay     alipayClient
	Upload     *Uploader
	Push       *Pusher
	Enc        *EncConfig
	// 邀请奖励。启动时从 config invite 读入；0 表示未配置，按默认 3 次、5 人。
	InviteRewardAmount int
	InviteMaxPeople    int

	// appleJWSRoots 仅测试注入；nil 时使用内置 Apple 根证书。
	appleJWSRoots *x509.CertPool

	jobsOnce sync.Once
	jobsHub  *jobHub
}

type redisLocker interface {
	Lock(key string, ttl time.Duration) (bool, error)
	Unlock(key string) error
}

func (a *App) signAccess(aud string, sub int64, role string) (string, error) {
	ttl := 2 * time.Hour
	if aud == "app" {
		ttl = 7 * 24 * time.Hour
	}
	claims := jwt.MapClaims{
		"aud":  aud,
		"sub":  sub,
		"role": role,
		"exp":  time.Now().Add(ttl).Unix(),
		"typ":  "access",
	}
	if kv := a.kv(); kv != nil {
		jti, err := randomID()
		if err != nil {
			return "", err
		}
		if err := kv.Set(sessionKey(aud, jti), strconv.FormatInt(sub, 10), ttl); err != nil {
			return "", err
		}
		_ = kv.AddMember(sessionIndexKey(aud, sub), jti, ttl)
		claims["jti"] = jti
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(a.JWTSecret)
}

func sessionKey(aud, jti string) string {
	return "tata:session:" + aud + ":" + jti
}

func sessionIndexKey(aud string, sub int64) string {
	return "tata:session-index:" + aud + ":" + strconv.FormatInt(sub, 10)
}

// dropSessions 删掉这个账号还没过期的访问令牌。旧令牌没有 jti，不受影响。
func (a *App) dropSessions(aud string, sub int64) {
	kv := a.kv()
	if kv == nil || sub <= 0 {
		return
	}
	index := sessionIndexKey(aud, sub)
	members, err := kv.Members(index)
	if err == nil {
		for _, jti := range members {
			_ = kv.Del(sessionKey(aud, jti))
		}
	}
	_ = kv.Del(index)
	if aud == "app" {
		a.dropEncSessions(sub)
	}
}

func (a *App) parseAccess(r *http.Request, aud string) (sub int64, role string, err error) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return 0, "", authFail{}
	}
	tok, err := jwt.Parse(strings.TrimPrefix(h, "Bearer "), func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("alg")
		}
		return a.JWTSecret, nil
	})
	if err != nil || !tok.Valid {
		return 0, "", authFail{}
	}
	claims, ok := tok.Claims.(jwt.MapClaims)
	if !ok || claims["aud"] != aud || claims["typ"] != "access" {
		return 0, "", authFail{}
	}
	switch v := claims["sub"].(type) {
	case float64:
		sub = int64(v)
	default:
		return 0, "", authFail{}
	}
	if s, ok := claims["role"].(string); ok {
		role = s
	}
	if jti, _ := claims["jti"].(string); jti != "" {
		if kv := a.kv(); kv != nil {
			got, ok, err := kv.Get(sessionKey(aud, jti))
			if err != nil || !ok || got != strconv.FormatInt(sub, 10) {
				return 0, "", authFail{}
			}
		}
	}
	return sub, role, nil
}

func (a *App) issueRefresh(ctx context.Context, aud string, sub int64) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	id := hex.EncodeToString(buf)
	_, err := a.Store.Exec(ctx, `INSERT INTO refresh_tokens(id, audience, subject_id, expires_at) VALUES ($1,$2,$3,$4)`,
		id, aud, sub, time.Now().Add(7*24*time.Hour))
	return id, err
}

func randomID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
