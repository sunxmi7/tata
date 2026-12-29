package tata

import (
	"net/http"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestAccessTokenTTL(t *testing.T) {
	a := &App{JWTSecret: []byte("test-secret")}
	now := time.Now()
	appTok, err := a.signAccess("app", 1, "")
	if err != nil {
		t.Fatal(err)
	}
	adminTok, err := a.signAccess("admin", 2, "admin")
	if err != nil {
		t.Fatal(err)
	}
	appExp := tokenExp(t, appTok, a.JWTSecret)
	adminExp := tokenExp(t, adminTok, a.JWTSecret)
	if d := appExp.Sub(now); d < 6*24*time.Hour || d > 8*24*time.Hour {
		t.Fatalf("app access ttl: %v", d)
	}
	if d := adminExp.Sub(now); d < time.Hour || d > 3*time.Hour {
		t.Fatalf("admin access ttl: %v", d)
	}
}

func TestSessionDropRejectsToken(t *testing.T) {
	a := &App{JWTSecret: []byte("test-secret"), KV: newMemoryKV()}
	tok, err := a.signAccess("app", 7, "")
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodGet, "/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	sub, _, err := a.parseAccess(req, "app")
	if err != nil || sub != 7 {
		t.Fatalf("fresh token: %v sub=%d", err, sub)
	}
	a.dropSessions("app", 7)
	if _, _, err := a.parseAccess(req, "app"); err == nil {
		t.Fatal("revoked token still accepted")
	}

	legacy := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"aud": "app", "sub": float64(7), "role": "", "typ": "access",
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	old, err := legacy.SignedString(a.JWTSecret)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+old)
	if _, _, err := a.parseAccess(req, "app"); err == nil {
		t.Fatal("legacy token without jti should be rejected when KV is available")
	}
}

func tokenExp(t *testing.T, raw string, secret []byte) time.Time {
	t.Helper()
	tok, err := jwt.Parse(raw, func(t *jwt.Token) (any, error) {
		return secret, nil
	})
	if err != nil || !tok.Valid {
		t.Fatalf("parse: %v", err)
	}
	claims, ok := tok.Claims.(jwt.MapClaims)
	if !ok {
		t.Fatal("claims")
	}
	exp, err := claims.GetExpirationTime()
	if err != nil || exp == nil {
		t.Fatalf("exp: %v", err)
	}
	return exp.Time
}
