package tata

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func testEncApp(t *testing.T) *App {
	t.Helper()
	seed := encVecBytes(0x40, 32)
	return &App{
		JWTSecret: []byte("test-secret"),
		KV:        newMemoryKV(),
		Enc: &EncConfig{
			Enabled:        true,
			AllowPlaintext: false,
			DefaultKeyVer:  1,
			Seeds:          map[int][]byte{1: seed},
		},
	}
}

func TestEncRequiredRejectsPlaintext(t *testing.T) {
	app := testEncApp(t)
	h := app.enc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("business should not run")
	})
	req := httptest.NewRequest(http.MethodGet, "/api/app/v1/quota", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status %d body %s", rr.Code, rr.Body.String())
	}
	var env map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env["error_code"] != "ENC_REQUIRED" {
		t.Fatalf("%v", env)
	}
}

func TestEncAllowPlaintextPassthrough(t *testing.T) {
	app := testEncApp(t)
	app.Enc.AllowPlaintext = true
	called := false
	h := app.enc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		writeOK(w, map[string]any{"plain": true})
	})
	req := httptest.NewRequest(http.MethodGet, "/api/app/v1/quota", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	rr := httptest.NewRecorder()
	h(rr, req)
	if !called || rr.Code != http.StatusOK {
		t.Fatalf("called=%v status=%d %s", called, rr.Code, rr.Body.String())
	}
}

func TestEncHandshakeAndEncryptedGET(t *testing.T) {
	app := testEncApp(t)
	clientPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientNonce := make([]byte, 16)
	_, _ = rand.Read(clientNonce)
	hsBody, _ := json.Marshal(map[string]any{
		"key_ver":      1,
		"c_pub":        encB64Encode(clientPriv.PublicKey().Bytes()),
		"client_nonce": encB64Encode(clientNonce),
	})
	hsReq := httptest.NewRequest(http.MethodPost, "/api/app/v1/crypto/handshake", bytes.NewReader(hsBody))
	hsReq.Header.Set("Authorization", "Bearer test-token")
	hsReq.Header.Set("Content-Type", "application/json")
	hsRR := httptest.NewRecorder()
	if err := app.appCryptoHandshake(hsRR, hsReq); err != nil {
		t.Fatal(err)
	}
	if hsRR.Code != http.StatusOK {
		t.Fatalf("handshake %d %s", hsRR.Code, hsRR.Body.String())
	}
	var hsEnv struct {
		Code int `json:"code"`
		Data struct {
			Kid         string `json:"kid"`
			KeyVer      int    `json:"key_ver"`
			SPub        string `json:"s_pub"`
			ServerNonce string `json:"server_nonce"`
			Exp         int64  `json:"exp"`
			Sig         string `json:"sig"`
		} `json:"data"`
	}
	if err := json.Unmarshal(hsRR.Body.Bytes(), &hsEnv); err != nil || hsEnv.Code != 0 {
		t.Fatalf("handshake env %v %s", err, hsRR.Body.String())
	}
	sPub, err := encB64Decode(hsEnv.Data.SPub)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := ecdh.X25519().NewPublicKey(sPub)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := clientPriv.ECDH(peer)
	if err != nil {
		t.Fatal(err)
	}
	serverNonce, err := encB64Decode(hsEnv.Data.ServerNonce)
	if err != nil {
		t.Fatal(err)
	}
	kReq, kResp, err := encDeriveKeys(shared, clientNonce, serverNonce)
	if err != nil {
		t.Fatal(err)
	}
	cPubB64 := encB64Encode(clientPriv.PublicKey().Bytes())
	msg := encHandshakeSignMessage(hsEnv.Data.Kid, hsEnv.Data.KeyVer,
		cPubB64, hsEnv.Data.SPub,
		encB64Encode(clientNonce), hsEnv.Data.ServerNonce, hsEnv.Data.Exp)
	sig, err := encB64Decode(hsEnv.Data.Sig)
	if err != nil || len(sig) != ed25519.SignatureSize {
		t.Fatal(err)
	}
	pub, err := encEd25519Public(encVecBytes(0x40, 32))
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(pub, []byte(msg), sig) {
		t.Fatal("sig verify failed")
	}

	h := app.enc(func(w http.ResponseWriter, r *http.Request) {
		writeOK(w, map[string]any{"is_member": false, "daily_free_remaining": 1})
	})
	auth := "Bearer test-token"
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	reqNonce := make([]byte, 12)
	_, _ = rand.Read(reqNonce)
	reqNonceB64 := encB64Encode(reqNonce)
	aad := encReqAAD("GET", "/api/app/v1/quota", "", ts, reqNonceB64, encSHA256Hex(auth))
	mac := encHMAC(kReq, aad)

	req := httptest.NewRequest(http.MethodGet, "/api/app/v1/quota", nil)
	req.Header.Set("Authorization", auth)
	req.Header.Set("X-Enc-Ver", "1")
	req.Header.Set("X-Enc-Kid", hsEnv.Data.Kid)
	req.Header.Set("X-Enc-Ts", ts)
	req.Header.Set("X-Enc-Nonce", reqNonceB64)
	req.Header.Set("X-Enc-Mac", encB64Encode(mac))
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("enc get %d %s", rr.Code, rr.Body.String())
	}
	if rr.Header().Get("X-Enc-Kid") != hsEnv.Data.Kid {
		t.Fatalf("resp headers %#v", rr.Header())
	}
	var ctEnv struct {
		CT string `json:"ct"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &ctEnv); err != nil || ctEnv.CT == "" {
		t.Fatalf("ct env %v %s", err, rr.Body.String())
	}
	respNonceB64 := rr.Header().Get("X-Enc-Nonce")
	respNonce, err := encB64Decode(respNonceB64)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := encB64Decode(ctEnv.CT)
	if err != nil {
		t.Fatal(err)
	}
	respAAD := encRespAAD(rr.Code, reqNonceB64, respNonceB64, hsEnv.Data.Kid)
	plain, err := encAESGCMOpen(kResp, respNonce, ct, []byte(respAAD))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Code int            `json:"code"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(plain, &out); err != nil || out.Code != 0 {
		t.Fatalf("plain %s", plain)
	}
	if out.Data["is_member"] != false {
		t.Fatalf("%v", out.Data)
	}

	// replay same nonce
	rr2 := httptest.NewRecorder()
	h(rr2, req)
	if rr2.Code != http.StatusConflict {
		t.Fatalf("replay status %d %s", rr2.Code, rr2.Body.String())
	}
	var replay map[string]any
	_ = json.Unmarshal(rr2.Body.Bytes(), &replay)
	if replay["error_code"] != "ENC_REPLAY" {
		t.Fatalf("%v", replay)
	}
}

func TestEncPOSTDecrypt(t *testing.T) {
	app := testEncApp(t)
	clientPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientNonce := make([]byte, 16)
	_, _ = rand.Read(clientNonce)
	cPubB64 := encB64Encode(clientPriv.PublicKey().Bytes())
	hsBody, _ := json.Marshal(map[string]any{
		"key_ver": 1, "c_pub": cPubB64, "client_nonce": encB64Encode(clientNonce),
	})
	hsReq := httptest.NewRequest(http.MethodPost, "/api/app/v1/crypto/handshake", bytes.NewReader(hsBody))
	hsReq.Header.Set("Authorization", "Bearer test-token")
	hsRR := httptest.NewRecorder()
	if err := app.appCryptoHandshake(hsRR, hsReq); err != nil {
		t.Fatal(err)
	}
	if hsRR.Code != http.StatusOK {
		t.Fatalf("handshake %d %s", hsRR.Code, hsRR.Body.String())
	}
	var hsEnv struct {
		Code int `json:"code"`
		Data struct {
			Kid         string `json:"kid"`
			SPub        string `json:"s_pub"`
			ServerNonce string `json:"server_nonce"`
			Exp         int64  `json:"exp"`
		} `json:"data"`
	}
	if err := json.Unmarshal(hsRR.Body.Bytes(), &hsEnv); err != nil || hsEnv.Code != 0 {
		t.Fatalf("hs %v %s", err, hsRR.Body.String())
	}
	sPub, err := encB64Decode(hsEnv.Data.SPub)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := ecdh.X25519().NewPublicKey(sPub)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := clientPriv.ECDH(peer)
	if err != nil {
		t.Fatal(err)
	}
	serverNonce, err := encB64Decode(hsEnv.Data.ServerNonce)
	if err != nil {
		t.Fatal(err)
	}
	kReq, _, err := encDeriveKeys(shared, clientNonce, serverNonce)
	if err != nil {
		t.Fatal(err)
	}

	var gotBody []byte
	h := app.enc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		writeOK(w, map[string]any{"ok": true})
	})
	auth := "Bearer test-token"
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	reqNonce := make([]byte, 12)
	_, _ = rand.Read(reqNonce)
	reqNonceB64 := encB64Encode(reqNonce)
	plain := []byte(`{"code":"ABC123"}`)
	aad := encReqAAD("POST", "/api/app/v1/redeem", "", ts, reqNonceB64, encSHA256Hex(auth))
	ct, err := encAESGCMSeal(kReq, reqNonce, plain, []byte(aad))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"ct": encB64Encode(ct)})
	req := httptest.NewRequest(http.MethodPost, "/api/app/v1/redeem", bytes.NewReader(body))
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Enc-Ver", "1")
	req.Header.Set("X-Enc-Kid", hsEnv.Data.Kid)
	req.Header.Set("X-Enc-Ts", ts)
	req.Header.Set("X-Enc-Nonce", reqNonceB64)
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	if !bytes.Equal(gotBody, plain) {
		t.Fatalf("handler body %s", gotBody)
	}
}

func TestEncSessionTokenMismatch(t *testing.T) {
	app := testEncApp(t)
	clientPriv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	clientNonce := make([]byte, 16)
	_, _ = rand.Read(clientNonce)
	hsBody, _ := json.Marshal(map[string]any{
		"key_ver": 1, "c_pub": encB64Encode(clientPriv.PublicKey().Bytes()), "client_nonce": encB64Encode(clientNonce),
	})
	hsReq := httptest.NewRequest(http.MethodPost, "/api/app/v1/crypto/handshake", bytes.NewReader(hsBody))
	hsReq.Header.Set("Authorization", "Bearer token-a")
	hsRR := httptest.NewRecorder()
	_ = app.appCryptoHandshake(hsRR, hsReq)
	var hsEnv struct {
		Data struct{ Kid string `json:"kid"` } `json:"data"`
	}
	_ = json.Unmarshal(hsRR.Body.Bytes(), &hsEnv)

	h := app.enc(func(w http.ResponseWriter, r *http.Request) { t.Fatal("no") })
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	reqNonce := make([]byte, 12)
	_, _ = rand.Read(reqNonce)
	req := httptest.NewRequest(http.MethodGet, "/api/app/v1/quota", nil)
	req.Header.Set("Authorization", "Bearer token-b")
	req.Header.Set("X-Enc-Ver", "1")
	req.Header.Set("X-Enc-Kid", hsEnv.Data.Kid)
	req.Header.Set("X-Enc-Ts", ts)
	req.Header.Set("X-Enc-Nonce", encB64Encode(reqNonce))
	req.Header.Set("X-Enc-Mac", encB64Encode(make([]byte, 32)))
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	var env map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &env)
	if env["error_code"] != "ENC_SESSION" {
		t.Fatalf("%v", env)
	}
}

func TestDropEncSessions(t *testing.T) {
	app := testEncApp(t)
	uid := int64(42)
	kid := "11111111-2222-3333-4444-555555555555"
	_ = app.KV.Set(encSessKey(kid), `{"token_sha256":"x","k_req":"y","k_resp":"z","exp":9999999999,"key_ver":1}`, time.Hour)
	_ = app.KV.AddMember(encUserKey(uid), kid, time.Hour)
	app.dropSessions("app", uid)
	if _, ok, _ := app.KV.Get(encSessKey(kid)); ok {
		t.Fatal("enc session still present")
	}
}
