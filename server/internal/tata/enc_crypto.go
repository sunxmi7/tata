package tata

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/mlkem"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/hkdf"
)

const (
	encProtoVer       = "1"
	encKexSuite       = "X25519MLKEM768" // 唯一接受的握手密钥交换套件，不回落到纯 X25519
	encSessTTLSec     = int64(1800)
	encReplayTTLSec   = 120
	encTSWindowMS     = int64(60_000)
	encHandshakeLimit = 10
	encNonceSize      = 12
	encTagSize        = 16
)

func encB64Encode(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

func encB64Decode(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("empty")
	}
	return base64.RawURLEncoding.DecodeString(s)
}

func encSHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", sum[:])
}

// encDeriveKeys 把 ML-KEM-768 与 X25519 两段共享密钥按 TLS X25519MLKEM768 的顺序拼接后派生会话密钥。
func encDeriveKeys(kemShared, x25519Shared, clientNonce, serverNonce []byte) (kReq, kResp []byte, err error) {
	if len(kemShared) != mlkem.SharedKeySize || len(x25519Shared) != 32 || len(clientNonce) != 16 || len(serverNonce) != 16 {
		return nil, nil, errors.New("derive input length")
	}
	shared := make([]byte, 0, 64)
	shared = append(shared, kemShared...)
	shared = append(shared, x25519Shared...)
	salt := make([]byte, 0, 32)
	salt = append(salt, clientNonce...)
	salt = append(salt, serverNonce...)
	kReq = make([]byte, 32)
	if _, err = io.ReadFull(hkdf.New(sha256.New, shared, salt, []byte("tata-enc-v2-req")), kReq); err != nil {
		return nil, nil, err
	}
	kResp = make([]byte, 32)
	if _, err = io.ReadFull(hkdf.New(sha256.New, shared, salt, []byte("tata-enc-v2-resp")), kResp); err != nil {
		return nil, nil, err
	}
	return kReq, kResp, nil
}

func encX25519Shared(priv, peerPub []byte) ([]byte, error) {
	if len(priv) != 32 || len(peerPub) != 32 {
		return nil, errors.New("x25519 length")
	}
	return curve25519.X25519(priv, peerPub)
}

func encX25519Public(priv []byte) ([]byte, error) {
	if len(priv) != 32 {
		return nil, errors.New("x25519 priv length")
	}
	var pub, p [32]byte
	copy(p[:], priv)
	curve25519.ScalarBaseMult(&pub, &p)
	out := make([]byte, 32)
	copy(out, pub[:])
	return out, nil
}

func encHandshakeSignMessage(kid string, keyVer int, cPub, sPub, kemPub, kemCT, clientNonce, serverNonce string, exp int64) string {
	return strings.Join([]string{
		"TATA-ENC-v2",
		"kex=" + encKexSuite,
		"kid=" + kid,
		"key_ver=" + strconv.Itoa(keyVer),
		"c_pub=" + cPub,
		"s_pub=" + sPub,
		"kem_pub=" + kemPub,
		"kem_ct=" + kemCT,
		"client_nonce=" + clientNonce,
		"server_nonce=" + serverNonce,
		"exp=" + strconv.FormatInt(exp, 10),
	}, "\n")
}

func encSignEd25519(seed []byte, msg string) ([]byte, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("ed25519 seed length")
	}
	return ed25519.Sign(ed25519.NewKeyFromSeed(seed), []byte(msg)), nil
}

func encEd25519Public(seed []byte) (ed25519.PublicKey, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("ed25519 seed length")
	}
	return ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey), nil
}

func encReqAAD(method, path, query, ts, nonce, authSHAHex string) string {
	return strings.Join([]string{
		"TATA-REQ-v1",
		strings.ToUpper(method),
		path,
		query,
		ts,
		nonce,
		authSHAHex,
	}, "\n")
}

func encRespAAD(httpStatus int, reqNonce, respNonce, kid string) string {
	return strings.Join([]string{
		"TATA-RESP-v1",
		strconv.Itoa(httpStatus),
		reqNonce,
		respNonce,
		kid,
	}, "\n")
}

func encHMAC(kReq []byte, aad string) []byte {
	mac := hmac.New(sha256.New, kReq)
	_, _ = mac.Write([]byte(aad))
	return mac.Sum(nil)
}

func encAESGCMSeal(key, nonce, plaintext, aad []byte) ([]byte, error) {
	if len(key) != 32 || len(nonce) != encNonceSize {
		return nil, errors.New("aes-gcm key/nonce length")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(nil, nonce, plaintext, aad), nil
}

func encAESGCMOpen(key, nonce, ciphertext, aad []byte) ([]byte, error) {
	if len(key) != 32 || len(nonce) != encNonceSize {
		return nil, errors.New("aes-gcm key/nonce length")
	}
	if len(ciphertext) < encTagSize {
		return nil, errors.New("ciphertext too short")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, ciphertext, aad)
}

func encAllZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}
