package tata

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// EncConfig App 支付/会员接口应用层加密。
// 私钥种子为 Ed25519 32 字节，base64url；禁止写死 AES。
type EncConfig struct {
	Enabled       bool
	AllowPlaintext bool
	DefaultKeyVer int
	// Seeds: key_ver → 32-byte seed (raw). Loaded from config base64url.
	Seeds map[int][]byte
}

type encSession struct {
	UserID     *int64 `json:"user_id"`
	TokenSHA   string `json:"token_sha256"`
	KReqB64    string `json:"k_req"`
	KRespB64   string `json:"k_resp"`
	Exp        int64  `json:"exp"`
	KeyVer     int    `json:"key_ver"`
	Kex        string `json:"kex"` // 握手密钥交换套件；为空即升级前的纯 X25519 会话
}

func (c *EncConfig) seed(ver int) ([]byte, bool) {
	if c == nil || c.Seeds == nil {
		return nil, false
	}
	s, ok := c.Seeds[ver]
	return s, ok && len(s) == 32
}

func (c *EncConfig) HasAnyKey() bool {
	if c == nil {
		return false
	}
	for _, s := range c.Seeds {
		if len(s) == 32 {
			return true
		}
	}
	return false
}

// ParseEncSeeds 解析配置里 key_ver → Ed25519 种子（base64url，32 字节）。
func ParseEncSeeds(raw map[string]string) (map[int][]byte, error) {
	out := map[int][]byte{}
	for k, v := range raw {
		ver, err := strconv.Atoi(strings.TrimSpace(k))
		if err != nil {
			continue
		}
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		seed, err := encB64Decode(v)
		if err != nil {
			return nil, err
		}
		if len(seed) != 32 {
			return nil, errors.New("ed25519 seed must be 32 bytes")
		}
		out[ver] = seed
	}
	return out, nil
}

func encSessKey(kid string) string   { return "enc:sess:" + kid }
func encUserKey(uid int64) string    { return "enc:user:" + strconv.FormatInt(uid, 10) }
func encReplayKey(kid, nonce string) string {
	return "enc:replay:" + kid + ":" + nonce
}
func encHandshakeRateKey(ip string) string { return "enc:hs:" + ip }

func (s encSession) marshal() (string, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func parseEncSession(raw string) (encSession, error) {
	var s encSession
	err := json.Unmarshal([]byte(raw), &s)
	return s, err
}
