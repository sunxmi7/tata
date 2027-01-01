# App：支付与会员接口加密对接

测试环境已开加密，可按本文对接。业务字段、包络 `{ code, message, data }`、`code == 0` 成功约定不变；变的是清单接口的传参形态（密文）与加解密流程。

灰度阶段服务端 `allowPlaintext=true`：**发明文就回明文，发密文就回密文**。App 新版本请只走密文。生产关闭明文后，清单接口发明文会返回 `ENC_REQUIRED`。

更细的协议与测试向量见 PRD / 后端方案；本文够直接联调。

---

## 1. 必须加密的接口（9 个）

| 方法 | 路径 |
|---|---|
| POST | `/api/app/v1/iap/orders` |
| POST | `/api/app/v1/iap/verify` |
| POST | `/api/app/v1/iap/restore` |
| GET | `/api/app/v1/iap/config` |
| POST | `/api/app/v1/redeem` |
| POST | `/api/app/v1/invites/accept` |
| GET | `/api/app/v1/quota` |
| GET | `/api/app/v1/iap/entitlements` |
| POST | `/api/app/v1/yearly-reports/{year}/unlock` |

其它接口（登录、解读等）本次不加密，照旧。

---

## 2. App 要内置的公钥

算法：Ed25519。当前 `key_ver = 1`。

```text
77g9-kknk3LZBFpWVAjkoyiXNfW-XPgjBSGVDubVBaw
```

这是 **32 字节公钥的 base64url**（无 `=`）。同时预留 `key_ver=2` 的坑位，方便以后轮换；联调先只用 1。

不要写死 AES 密钥。会话密钥每次握手现算。

---

## 3. 推荐调用顺序

1. 用户登录，拿到 `Bearer` token（与现在相同）。
2. 调握手 `POST /api/app/v1/crypto/handshake`（建议带上同一 token）。
3. 用握手得到的 `kid`、`k_req`、`k_resp` 调清单接口。
4. 收到 `ENC_SESSION_EXPIRED`（HTTP 440）：重新握手，原请求换新 nonce **只重试一次**。
5. 登出后丢掉本地会话；下次登录再握手。

会话约 30 分钟（`exp`）。过期或 token 变更都要重新握手。

---

## 4. 握手

`POST /api/app/v1/crypto/handshake`  
`Content-Type: application/json`  
握手请求/响应本身**不加密**，但响应带签名，必须用内置公钥验签。

密钥交换固定为 **X25519 + ML-KEM-768（FIPS 203）混合**，用来防止今天录下的流量在将来被量子计算机解密。服务端不接受纯 X25519 握手：缺少或非法的 `kem_pub` 返回 `ENC_FORMAT`。旧版 App 需要升级后才能握手。

### 请求

```json
{
  "key_ver": 1,
  "c_pub": "<base64url，客户端 X25519 公钥，32 字节>",
  "kem_pub": "<base64url，客户端 ML-KEM-768 封装公钥，1184 字节>",
  "client_nonce": "<base64url，16 字节随机>"
}
```

`c_pub` 和 `kem_pub` 每次握手都要重新生成。`kem_pub` 用 FIPS 203 原始编码，不要包 DER/SPKI。

### 响应 `data`

| 字段 | 含义 |
|---|---|
| `kid` | 会话 ID，后续请求头带上 |
| `key_ver` | 密钥版本 |
| `s_pub` | 服务端 X25519 公钥 |
| `kem_ct` | ML-KEM-768 密文，1088 字节 |
| `server_nonce` | 16 字节 |
| `exp` | 过期 Unix 秒 |
| `sig` | Ed25519 签名 |

### 验签原文（UTF-8，无末尾换行）

`c_pub`、`kem_pub`、`client_nonce` 必须用**请求里的原始字符串**，不要重新编码。`kex` 行是固定值。

```text
TATA-ENC-v2
kex=X25519MLKEM768
kid={kid}
key_ver={key_ver}
c_pub={请求中的 c_pub 原文}
s_pub={s_pub}
kem_pub={请求中的 kem_pub 原文}
kem_ct={kem_ct}
client_nonce={请求中的 client_nonce 原文}
server_nonce={server_nonce}
exp={exp}
```

缺少 `kem_ct` 或验签失败时，App 必须中止，不要回落到旧的 `TATA-ENC-v1`。

### 派生会话密钥

```text
kem_shared    = ML-KEM-768.Decaps(客户端 ML-KEM 私钥, kem_ct)   // 32 字节
x25519_shared = X25519(客户端 X25519 私钥, s_pub)               // 32 字节
shared = kem_shared || x25519_shared                            // 64 字节，ML-KEM 在前
salt   = client_nonce字节 || server_nonce字节
k_req  = HKDF-SHA256(ikm=shared, salt=salt, info="tata-enc-v2-req",  L=32)
k_resp = HKDF-SHA256(ikm=shared, salt=salt, info="tata-enc-v2-resp", L=32)
```

- `info` 为 ASCII，无 `\0`。
- 只有握手的签名前缀和 HKDF `info` 升到 v2；业务请求的 `X-Enc-Ver` 仍为 `1`，AAD 前缀仍为 `TATA-REQ-v1` / `TATA-RESP-v1`。
- `k_req`：加密请求、算 GET 的 MAC。
- `k_resp`：解密响应。
- base64url：标准 base64，`+`→`-`，`/`→`_`，去掉 `=`。

限流：同一 IP 每分钟最多约 10 次握手，超限 `ENC_RATE_LIMIT`。

### 握手测试向量（仅联调）

输入为从起始字节开始逐字节加 1 的序列。

| 项 | 值 |
|---|---|
| 客户端 X25519 私钥 | 32 字节，`0x00..0x1f` |
| 服务端 X25519 私钥 | 32 字节，`0x20..0x3f` |
| Ed25519 种子 | 32 字节，`0x40..0x5f`（公钥 `JUO5L_EJVRFHatyDadtt3JM2ZaEZeN2hQE7hBmypVZ0`） |
| ML-KEM-768 种子（d \|\| z） | 64 字节，`0x60..0x9f` |
| ML-KEM-768 封装随机数 m | 32 字节，`0xa0..0xbf` |
| `client_nonce` / `server_nonce` | `AAECAwQFBgcICQoLDA0ODw` / `EBESExQVFhcYGRobHB0eHw` |
| `kid` / `key_ver` / `exp` | `11111111-2222-3333-4444-555555555555` / `1` / `1766040000` |
| `c_pub` | `j0DFrbaPJWJK5bIU6nZ6bslNgp09e14a0bpvPiE4KF8` |
| `s_pub` | `NYBy1jZYgNGu6jKa35EhODhR7SGijjt16WXQ0s0WYlQ` |
| sha256_hex(`kem_pub` 字符串) | `1eab63c721e5de6493d261b7c93ea0001c48ab640c5938c60ddcd0193b426bd0` |
| sha256_hex(`kem_ct` 字符串) | `68f14d5893ec2fa8cb58d93967739f87ebebfb2fe944a872433fc4163fc5a245` |
| `kem_shared` | `Den-QNNhxCki4kn5Fff-eSV9RFC1gy2yq3Ap5piH8Ss` |
| `x25519_shared` | `lmOqHal-hIqRSkNtBBY9-7iRePEH8bW3ftOFQgM4KFQ` |
| `k_req` | `mfYPJlnbgxQ7TbBxuefYtgLy2c67QENVghrr9hT2Qzk` |
| `k_resp` | `kPtpvvAGpw3BcN_AUkhEulBnRBJ-S-JbEamhqhYIRTo` |
| `sig` | `HEhByy92Yvgpvqr7-O_kGl6UY-x4XcMGC-74lz8fAQkRUFX1ltlFSsj7UXJ_TvXuVTsGLhretuuripF7bdx_Aw` |

`kem_ct`（客户端库不支持固定随机数封装时，直接解封装这段）：

```text
95Z1TCQeDCDVArVTuzX4Ux5dApghapgsvhIIsQm81XCRskpbqY7IXWpiWJKqSDRliCGg_YEVHWozSuT_14OyYQRt5ZhLPqyusptjE1FtVt7LF4DfYUSHondB3vEo_MKtLqGSijzNs791F9F22QvFXkc0NooQsRbVKfGCBJqhSQLVuArHXSSxeL9ixYurnjgPp1Z02LC6XhqDXs5l3z9kznrc0njH4xqoUR4oUtqbXMZppPob0lgE9HLYIokyaiyaPt88kaXD-lHxYD0deMcVhJgYRV9G0aseB8zbGA8mY7pK2AQyMq5ty45KRDyW4jb9c53bau2dDQn1KHUFFGlDUepvjecu1EmhFBS7nGHsEYGnGOfOeO8dvKCsgoNvzvuPcMIqxh_edh-EpNt4hBA2kZlXsxpQt5SUv0qLQ9qVQkOtKo-gqFOtVs1Z4VVZo4-liHT_71jBszBic9_wyzn3kpWcyoA16KzV1kS2zG69Pbju4q72E0NdLuDjfz-O1mnW30OVdJvLNg_hvFWwmib0RKzELV00hzbwYuTwFACI0gnwiq40rLpK3LYgChEmryuIwEDj82GKzcD57FxjSTOmPIuS_-yzeTeAtRj8UbtQY8Qx9WQBRomwgQ8blNTAQUPiw2aZa0rKspK0MTNalxUrbmwLHJPxCe6ArREck70bdjynfz_z0gMo7Qiq0fGKFR04ukVVoBim3d3cFdEcuuUmXZeL7ir8TVNDQSiV_z6Za6lNNTVtejyio8U_j8HdPJ8qtBcqWyCvmGUyTLaiMG64Hk9pyZ8GgH7yPLbbVz1IErjhyura7nkG9QDYcIM_jxU4fqZ7cJi8ksmMmogEjMQtIjOySARniB_6BYnhHmWPxzy2L3yoJ-ayeBXOt2rlArSkHou3NX2ZUZ8AJXJyE8V_spBvBV0AQ7m-fhHQ9jbI-HSe8BCFid0jcX6PtZCYyznx1R2OTudAcXs4LXD9SpftKJPmBXHnf4qkLyvi95Nu8AXyDpU70GaOZT7SNYLLyEbdofpqmq00cosH_E5j3y77lzscz7oy8c9gmAxszw7eMRDyQHNPZsBODxqj9C3e06GnFGifEBPVwKzeQnQQtZVgRfBSJKNC8VBj0KH3OGtkxpfyyPCA74ayjwjF4NFs6rQ66zezGDhMgqY57Us4JBJ7ka907QmXMXC5w89cd0ULTXymy9SZFQl1QDR1Qm2_3bxNfrG4Dl_6gvzMwUi1j6NaQrtmWZA19Pq0TT2N8367sY8OM1PlfjZjlyryt6a34WSfaUKbcBZCkVGgC9a9-kciTGDro0MOAnXf9CSsZCWrq7yIHlQtGeQ4ZIbT7ZyvQSZLMc56WBN-7fHQdnFa4jlhnAeK7QGzEcn1-DZPJzNUiwJyxgC5guF6K8VXDqZbBwVOdBHP0eM3Fu9jEgICg2eryyXvabVZpKAmMNzkz6DDmAQ
```

---

## 5. 业务请求（清单接口）

公共头（缺一不可）：

| Header | 值 |
|---|---|
| `Authorization` | `Bearer <token>`，须与握手时一致 |
| `X-Enc-Ver` | `1` |
| `X-Enc-Kid` | 握手返回的 `kid` |
| `X-Enc-Ts` | Unix **毫秒**，与服务器相差不超过 60 秒 |
| `X-Enc-Nonce` | base64url，**12 字节**随机；每次请求换新的 |
| `X-Enc-Mac` | **仅 GET**；见下 |

路径参与计算：以 `/` 开头的 path，不含域名、不含 `?`。`year` 在 path 里，改 year 会导致解密失败。

### 请求 AAD / MAC 原文（UTF-8，无末尾换行）

```text
TATA-REQ-v1
{METHOD}          ← 大写 GET 或 POST
{PATH}
{QUERY}           ← 无 query 时为空行（仍要保留这一行）
{X-Enc-Ts}
{X-Enc-Nonce}
{sha256_hex(Authorization完整值)}
```

`Authorization` 做 SHA-256 后输出**小写 hex**。

### GET

无 body。

```text
X-Enc-Mac = base64url( HMAC-SHA256(k_req, 上面 AAD) )
```

### POST

body 只有：

```json
{ "ct": "<base64url( AES-256-GCM 密文 || 16字节tag )>" }
```

- 明文 = 原来的业务 JSON（UTF-8）。
- nonce = 请求头 `X-Enc-Nonce` 解出的 12 字节。
- AAD = 上面那段 UTF-8 字节。
- 算法：AES-256-GCM，key = `k_req`。

**年报解锁** `POST /api/app/v1/yearly-reports/{year}/unlock` 原来没有业务字段。HTTP body 仍必须是 `{ "ct": "..." }`，**不能空 body、也不能发零字节 HTTP body**。`ct` 里加密的明文固定为两个字节的 JSON：

```json
{}
```

不要加密零字节。服务端解密后不读这个 body，解锁仍只看 path 里的 `year` 和登录态；但契约统一用 `{}`。path 仍参与 AAD，改 `year` 会解密失败。

---

## 6. 业务响应

成功和业务失败（`code != 0`）都加密。只有协议错误（见第 7 节）才是明文包络。

响应头：

| Header | 值 |
|---|---|
| `X-Enc-Ver` | `1` |
| `X-Enc-Kid` | 同请求 kid |
| `X-Enc-Req-Nonce` | 回显请求的 `X-Enc-Nonce` |
| `X-Enc-Nonce` | 服务端新生成的 12 字节 nonce |

响应 body：

```json
{ "ct": "<base64url(密文||tag)>" }
```

- key = `k_resp`
- nonce = 响应头 `X-Enc-Nonce`
- AAD：

```text
TATA-RESP-v1
{HTTP状态码}
{请求的 X-Enc-Nonce}
{响应的 X-Enc-Nonce}
{kid}
```

解密后仍是原来的 `{ code, message, data }`，按现有逻辑解析。

---

## 7. 协议错误（明文）

看 `error_code` 字符串，不要只匹配中文 `message`。

| HTTP | error_code | App 怎么做 |
|---|---|---|
| 400 | `ENC_REQUIRED` | 失败；不要改发明文重试 |
| 400 | `ENC_FORMAT` | 失败（头/长度/base64 不对，或握手缺少合法的 `kem_pub`） |
| 400 | `ENC_TS` | 提示检查系统时间 |
| 400 | `ENC_MAC` | 失败 |
| 400 | `ENC_DECRYPT` | 失败 |
| 401 | `ENC_SESSION` | 按未授权处理（token 与会话不一致） |
| 409 | `ENC_REPLAY` | 失败；不要用同一 nonce 自动重试 |
| 440 | `ENC_SESSION_EXPIRED` | **重新握手，原请求换新 nonce 重试一次** |
| 400 | `ENC_KEY_VER` | 失败（公钥版本不对） |
| 429 | `ENC_RATE_LIMIT` | 握手太频，稍后重试 |

**只有** `ENC_SESSION_EXPIRED` 自动重握手并重试一次。

---

## 8. 联调检查清单

1. 内置公钥验签通过（改 `c_pub` 原文再签会对不上）。
2. 加密 `GET /quota`：能解出 `is_member` 等字段。
3. 加密 `POST`（如 redeem 故意无效码）：业务错误仍在密文里，解密后 `code != 0`。
4. 同一 `X-Enc-Nonce` 重放 → `ENC_REPLAY`。
5. 握手用 token A，请求用 token B → `ENC_SESSION`。
6. 与后端共用测试向量时，签名 / `k_req` / `k_resp` / MAC / 密文须逐字节一致（向量只用于联调，禁止当生产密钥）。

---

## 9. 当前测试环境约定

| 项 | 值 |
|---|---|
| 加密总开关 | 开 |
| 明文兼容 | 开（灰度）；App 新包请只发明文之外的密文链路 |
| `key_ver` | `1` |
| App 内置公钥 | `77g9-kknk3LZBFpWVAjkoyiXNfW-XPgjBSGVDubVBaw` |

后端 PRD：`docs/design/prd-payment-member-api-encryption-2026-12-18.md`。
