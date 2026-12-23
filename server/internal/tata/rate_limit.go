package tata

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

const (
	// 登录：同一账号 1 分钟 10 次，同一 IP 1 分钟 30 次。挡住验证码试探和换邮箱扫号。
	loginAccountLimit = 10
	loginIPLimit      = 30
	loginLimitWindow  = time.Minute
	// 验证码：同一邮箱沿用每小时 10 次和 60 秒冷却；同一 IP 每小时 30 次，挡住换邮箱轰炸。
	emailCodeIPLimit  = 30
	emailCodeIPWindow = time.Hour
	// 生成：登录用户 1 分钟 20 次，同时按 IP 1 分钟 20 次。未登录只按 IP。
	generationLimit       = 20
	generationLimitWindow = time.Minute
)

func rateLimitClass(r *http.Request) string {
	if r == nil || r.URL == nil || r.Method != http.MethodPost {
		return ""
	}
	switch r.URL.Path {
	case "/api/app/v1/auth/login", "/api/app/v1/auth/wechat", "/api/app/v1/auth/apple", "/api/admin/v1/auth/login":
		return "login"
	case "/api/app/v1/auth/email/code":
		return "email_code"
	case "/api/app/v1/daily", "/api/app/v1/daily/stream", "/api/app/v1/question-suggestions":
		return "generation"
	}
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/app/v1/readings/") && !strings.HasPrefix(p, "/api/app/v1/yearly-reports/") {
		return ""
	}
	switch {
	case strings.HasSuffix(p, "/interpret"), strings.HasSuffix(p, "/interpret/stream"),
		strings.HasSuffix(p, "/followups"), strings.HasSuffix(p, "/followups/stream"),
		strings.HasSuffix(p, "/generate"), strings.HasSuffix(p, "/generate/stream"),
		strings.HasSuffix(p, "/workflow"):
		return "generation"
	default:
		return ""
	}
}

// allowRequest 为 false 时已经写好拒绝响应。计数失败时放行，避免缓存故障把登录和生成整站关掉。
func (a *App) allowRequest(w http.ResponseWriter, r *http.Request) bool {
	class := rateLimitClass(r)
	if class == "" || a == nil {
		return true
	}
	account, actorID, actorKind := a.rateLimitSubject(r, class)
	over, err := a.rateLimitOver(r.Context(), class, ipFrom(r.Context()), account, actorID)
	if err != nil {
		log.Printf("rate limit: %v", err)
		return true
	}
	if !over {
		return true
	}
	a.noteRateLimit(r, class, account, actorID, actorKind)
	writeErr(w, r, http.StatusOK, "请求过于频繁")
	return false
}

func (a *App) rateLimitSubject(r *http.Request, class string) (account string, actorID int64, actorKind string) {
	actorKind = "app_user"
	switch class {
	case "login":
		if r.URL.Path == "/api/admin/v1/auth/login" {
			return strings.TrimSpace(peekJSONField(r, "username")), 0, "operator"
		}
		if strings.HasSuffix(r.URL.Path, "/auth/login") {
			return normalizeEmail(peekJSONField(r, "email")), 0, actorKind
		}
		return "", 0, actorKind
	case "email_code":
		account = normalizeEmail(peekJSONField(r, "email"))
		if id := a.peekUserID(r); id > 0 {
			actorID = id
		}
		return account, actorID, actorKind
	case "generation":
		if id := a.peekUserID(r); id > 0 {
			return fmtID(id), id, actorKind
		}
		return "", 0, actorKind
	default:
		return "", 0, actorKind
	}
}

func (a *App) rateLimitOver(ctx context.Context, class, ip, account string, actorID int64) (bool, error) {
	if ip == "" {
		ip = "unknown"
	}
	over := false
	switch class {
	case "login":
		hit, err := a.bumpRate(ctx, "tata:rate:login:ip:"+ip, loginIPLimit, loginLimitWindow)
		if err != nil {
			return false, err
		}
		over = over || hit
		if account != "" {
			hit, err = a.bumpRate(ctx, "tata:rate:login:acct:"+account, loginAccountLimit, loginLimitWindow)
			if err != nil {
				return false, err
			}
			over = over || hit
		}
	case "email_code":
		hit, err := a.bumpRate(ctx, "tata:rate:email-code:ip:"+ip, emailCodeIPLimit, emailCodeIPWindow)
		if err != nil {
			return false, err
		}
		over = hit
	case "generation":
		if actorID > 0 {
			hit, err := a.bumpRate(ctx, "tata:rate:generation:user:"+fmtID(actorID), generationLimit, generationLimitWindow)
			if err != nil {
				return false, err
			}
			over = over || hit
		}
		hit, err := a.bumpRate(ctx, "tata:rate:generation:ip:"+ip, generationLimit, generationLimitWindow)
		if err != nil {
			return false, err
		}
		over = over || hit
	}
	return over, nil
}

func (a *App) bumpRate(ctx context.Context, key string, limit int64, window time.Duration) (bool, error) {
	kv := a.kv()
	if kv == nil {
		return false, nil
	}
	n, err := kv.IncrExpire(key, window)
	if err != nil {
		return false, err
	}
	return n > limit, nil
}

func (a *App) noteRateLimit(r *http.Request, class, account string, actorID int64, actorKind string) {
	if a == nil || a.Store == nil || r == nil {
		return
	}
	if actorKind == "" {
		actorKind = "app_user"
	}
	objectType := "auth"
	if class == "generation" {
		objectType = "generation"
	}
	a.Store.auditAs(r.Context(), actorID, "rate_limit", objectType, account, class, actorKind)
}

func peekJSONField(r *http.Request, field string) string {
	if r == nil || r.Body == nil {
		return ""
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return ""
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil {
		return ""
	}
	text, _ := payload[field].(string)
	return strings.TrimSpace(text)
}
