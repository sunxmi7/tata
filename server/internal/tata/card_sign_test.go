package tata

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func init() {
	SetCardAssetSigner([]byte("test-card-sign-secret"), 12*time.Hour)
}

func signedCardAsset(got, unsigned string) bool {
	u, err := url.Parse(got)
	if err != nil {
		return false
	}
	base := u.Scheme + "://" + u.Host + u.Path
	if base != unsigned {
		return false
	}
	req := &http.Request{URL: u}
	return cardAssetAuthorized(req, strings.TrimPrefix(u.Path, "/uploads/"))
}

func TestCardAssetSignature(t *testing.T) {
	_, app, ts := newMergeApp(t)
	app.Upload = NewUploader(UploadConfig{Driver: "local", LocalDir: t.TempDir()})
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	created := create(t, ts, admin.access, "/api/admin/v1/uploads?folder=cards", map[string]any{
		"filename": "dot.png", "content_type": "image/png", "content_base64": tinyPNG,
	})
	signed, _ := created["url"].(string)
	if !strings.Contains(signed, "/uploads/cards/") || !strings.Contains(signed, "sig=") {
		t.Fatalf("signed url: %#v", created)
	}
	res, err := http.Get(signed)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("signed fetch: %d", res.StatusCode)
	}

	bare := signed
	if i := strings.Index(bare, "?"); i >= 0 {
		bare = bare[:i]
	}
	res, err = http.Get(bare)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("bare fetch: %d", res.StatusCode)
	}

	u, err := url.Parse(signed)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("exp", "1")
	u.RawQuery = q.Encode()
	res, err = http.Get(u.String())
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("expired fetch: %d", res.StatusCode)
	}

	stored := canonicalStoredAsset(signed)
	if strings.Contains(stored, "sig=") || strings.Contains(stored, "exp=") {
		t.Fatalf("stored url kept signature: %s", stored)
	}
	if !strings.Contains(stored, "/uploads/cards/") {
		t.Fatalf("stored url: %s", stored)
	}

	again := absoluteAssetURL(nil, "/uploads/cards/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.png")
	same := absoluteAssetURL(nil, "/uploads/cards/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.png")
	if again != same || !strings.Contains(again, "sig=") {
		t.Fatalf("unstable signature: %s %s", again, same)
	}
	plain := absoluteAssetURL(nil, "/uploads/card-default.png")
	if strings.Contains(plain, "sig=") {
		t.Fatalf("default back signed: %s", plain)
	}
}
