package tata

import (
	"bytes"
	"crypto/hmac"
	"crypto/mlkem"
	"crypto/mlkem/mlkemtest"
	"testing"
)

func encVecBytes(start byte, n int) []byte {
	b := make([]byte, n)
	for i := 0; i < n; i++ {
		b[i] = start + byte(i)
	}
	return b
}

func TestEncTestVectors(t *testing.T) {
	cPriv := encVecBytes(0x00, 32)
	sPriv := encVecBytes(0x20, 32)
	edSeed := encVecBytes(0x40, 32)
	clientNonce := encVecBytes(0x00, 16)
	serverNonce := encVecBytes(0x10, 16)
	kid := "11111111-2222-3333-4444-555555555555"
	auth := "Bearer test-token"
	ts := "1766030000000"
	reqNonceRaw := encVecBytes(0x00, 12)
	reqNonceB64 := encB64Encode(reqNonceRaw)

	cPub, err := encX25519Public(cPriv)
	if err != nil {
		t.Fatal(err)
	}
	sPub, err := encX25519Public(sPriv)
	if err != nil {
		t.Fatal(err)
	}
	if got := encB64Encode(cPub); got != "j0DFrbaPJWJK5bIU6nZ6bslNgp09e14a0bpvPiE4KF8" {
		t.Fatalf("c_pub %s", got)
	}
	if got := encB64Encode(sPub); got != "NYBy1jZYgNGu6jKa35EhODhR7SGijjt16WXQ0s0WYlQ" {
		t.Fatalf("s_pub %s", got)
	}

	edPub, err := encEd25519Public(edSeed)
	if err != nil {
		t.Fatal(err)
	}
	if got := encB64Encode(edPub); got != "JUO5L_EJVRFHatyDadtt3JM2ZaEZeN2hQE7hBmypVZ0" {
		t.Fatalf("ed_pub %s", got)
	}

	shared, err := encX25519Shared(sPriv, cPub)
	if err != nil {
		t.Fatal(err)
	}
	if got := encB64Encode(shared); got != "lmOqHal-hIqRSkNtBBY9-7iRePEH8bW3ftOFQgM4KFQ" {
		t.Fatalf("shared %s", got)
	}
	kemKey, err := mlkem.NewDecapsulationKey768(encVecBytes(0x60, mlkem.SeedSize))
	if err != nil {
		t.Fatal(err)
	}
	kemPubStr := encB64Encode(kemKey.EncapsulationKey().Bytes())
	kemShared, kemCT, err := mlkemtest.Encapsulate768(kemKey.EncapsulationKey(), encVecBytes(0xa0, 32))
	if err != nil {
		t.Fatal(err)
	}
	kemCTStr := encB64Encode(kemCT)
	if got := encSHA256Hex(kemPubStr); got != "1eab63c721e5de6493d261b7c93ea0001c48ab640c5938c60ddcd0193b426bd0" {
		t.Fatalf("kem_pub sha256 %s", got)
	}
	if got := encSHA256Hex(kemCTStr); got != "68f14d5893ec2fa8cb58d93967739f87ebebfb2fe944a872433fc4163fc5a245" {
		t.Fatalf("kem_ct sha256 %s", got)
	}
	if got := encB64Encode(kemShared); got != "Den-QNNhxCki4kn5Fff-eSV9RFC1gy2yq3Ap5piH8Ss" {
		t.Fatalf("kem shared %s", got)
	}
	if dec, err := kemKey.Decapsulate(kemCT); err != nil || !bytes.Equal(dec, kemShared) {
		t.Fatalf("decapsulate: %v", err)
	}
	if _, _, err := encDeriveKeys(nil, shared, clientNonce, serverNonce); err == nil {
		t.Fatal("derive must require the ML-KEM secret")
	}
	kReq, kResp, err := encDeriveKeys(kemShared, shared, clientNonce, serverNonce)
	if err != nil {
		t.Fatal(err)
	}
	if got := encB64Encode(kReq); got != "mfYPJlnbgxQ7TbBxuefYtgLy2c67QENVghrr9hT2Qzk" {
		t.Fatalf("k_req %s", got)
	}
	if got := encB64Encode(kResp); got != "kPtpvvAGpw3BcN_AUkhEulBnRBJ-S-JbEamhqhYIRTo" {
		t.Fatalf("k_resp %s", got)
	}

	cPubStr := "j0DFrbaPJWJK5bIU6nZ6bslNgp09e14a0bpvPiE4KF8"
	cNonceStr := "AAECAwQFBgcICQoLDA0ODw"
	sNonceStr := "EBESExQVFhcYGRobHB0eHw"
	msg := encHandshakeSignMessage(kid, 1, cPubStr, encB64Encode(sPub), kemPubStr, kemCTStr, cNonceStr, sNonceStr, 1766040000)
	sig, err := encSignEd25519(edSeed, msg)
	if err != nil {
		t.Fatal(err)
	}
	if got := encB64Encode(sig); got != "HEhByy92Yvgpvqr7-O_kGl6UY-x4XcMGC-74lz8fAQkRUFX1ltlFSsj7UXJ_TvXuVTsGLhretuuripF7bdx_Aw" {
		t.Fatalf("sig %s", got)
	}

	// 业务层 MAC / 密文向量沿用原来的固定密钥，与握手派生无关。
	kReq, _ = encB64Decode("yOUVEPcjWMUXfYw7l5SAZPytyp6uWq89GwRsDC17tHw")
	kResp, _ = encB64Decode("dORn8V0w_cBf3e6RNf0OCtuSlUhalYhBgPCgmGKUvdo")

	if reqNonceB64 != "AAECAwQFBgcICQoL" {
		t.Fatalf("req nonce b64 %s", reqNonceB64)
	}
	aad := encReqAAD("GET", "/api/app/v1/quota", "", ts, reqNonceB64, encSHA256Hex(auth))
	wantAAD := "TATA-REQ-v1\nGET\n/api/app/v1/quota\n\n1766030000000\nAAECAwQFBgcICQoL\n6746be65bf537124082be886f0aa970071df4af3a43977b640b02b00e73d5e42"
	if aad != wantAAD {
		t.Fatalf("aad mismatch\ngot:\n%s\nwant:\n%s", aad, wantAAD)
	}
	mac := encHMAC(kReq, aad)
	if got := encB64Encode(mac); got != "DGsxo4zE0LBRK_v6Kr6Kr1z1Bx5gwy8oF85FFVnU0S0" {
		t.Fatalf("mac %s", got)
	}

	plainResp := []byte(`{"code":0,"message":"ok","data":{"is_member":false,"daily_free_remaining":1}}`)
	respNonceRaw, err := encB64Decode("DA0ODxAREhMUFRYX")
	if err != nil {
		t.Fatal(err)
	}
	respAAD := encRespAAD(200, reqNonceB64, "DA0ODxAREhMUFRYX", kid)
	ct, err := encAESGCMSeal(kResp, respNonceRaw, plainResp, []byte(respAAD))
	if err != nil {
		t.Fatal(err)
	}
	wantCT := "eD6FhpWHB_eOH_mv65wxxMObOKlkMs57yUgKFLxYvl2gdRXI2D5XbluCDupOI98THnG5IChjeSBA1_LSaGyx0xjp6K0Nrhsq21ws-_L241ZE_jTNHc7M9wvnxoLl"
	if got := encB64Encode(ct); got != wantCT {
		t.Fatalf("quota ct %s", got)
	}
	opened, err := encAESGCMOpen(kResp, respNonceRaw, ct, []byte(respAAD))
	if err != nil || !bytes.Equal(opened, plainResp) {
		t.Fatalf("open quota: %v %s", err, opened)
	}
	// Bind to wrong request nonce → decrypt must fail.
	badAAD := encRespAAD(200, "AAECAwQFBgcICQoM", "DA0ODxAREhMUFRYX", kid)
	if _, err := encAESGCMOpen(kResp, respNonceRaw, ct, []byte(badAAD)); err == nil {
		t.Fatal("expected decrypt fail on wrong req nonce")
	}

	plainReq := []byte(`{"platform":"app_store","product_id":"com.tata.month","transaction_id":"1001","original_transaction_id":"1001","purchased_at":"2026-12-18T06:00:00Z","order_uuid":"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"}`)
	reqAAD := encReqAAD("POST", "/api/app/v1/iap/verify", "", ts, reqNonceB64, encSHA256Hex(auth))
	reqCT, err := encAESGCMSeal(kReq, reqNonceRaw, plainReq, []byte(reqAAD))
	if err != nil {
		t.Fatal(err)
	}
	wantReqCT := "OJvmSe51CrnNNpDw9xmrIF5KUSO1dWCa5S3MqUxPg7LwS-c6WbNdqdbdwqfFCZG7unLq5Pu8kYTkq1-WIlqGHrzU1xnwObsdAjUyXQm5YH8F3wLGtFtLsomcV8qRJUd932idKxkBYn3FWz02PH7LWaiWelFuB9WIzq2SNy4ns-HiZ4O5yUk2Gs_iGGCa6LfljIh_mmVvO0muR6PuhJmBIEw4COr1zUI6uceHdefTzIlzr-Zs0_6Nk9Jid7uOK0yUnyvaijwJEAPiLtRo1MdTVTYNTjRe0YPhmw"
	if got := encB64Encode(reqCT); got != wantReqCT {
		t.Fatalf("verify ct %s", got)
	}
	gotPlain, err := encAESGCMOpen(kReq, reqNonceRaw, reqCT, []byte(reqAAD))
	if err != nil || !bytes.Equal(gotPlain, plainReq) {
		t.Fatalf("open verify: %v %s", err, gotPlain)
	}
}

func TestEncMACConstantTime(t *testing.T) {
	k := encVecBytes(1, 32)
	a := encHMAC(k, "hello")
	b := encHMAC(k, "hello")
	if !hmac.Equal(a, b) {
		t.Fatal("mac mismatch")
	}
}
