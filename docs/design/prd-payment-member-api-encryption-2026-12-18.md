# PRD：支付与会员接口应用层加密

日期 2026-12-18。来源：《塔塔-支付与会员接口加密-后端》实施方案，以及与 App 侧同一套线协议的约定。

现网对照：App 前缀 `/api/app/v1/`，业务包络 `{ code, message, data }`，成功仍为 `code == 0`。支付验单走 `iap/orders`、`iap/verify`、`iap/restore`；会员与额度看 `quota`、`iap/entitlements`；核销走 `redeem`、`invites/accept`；年报解锁走 `yearly-reports/{year}/unlock`。App 工程不在本仓库。协议细节、测试向量以两端加密方案文档为准，本文只定范围、行为与验收。

---

## 1. 结论

在现有 HTTPS 之上，对「支付 / 验单 / 核销」和「会员 / 额度判定」两类接口再加一层应用加密。抓包只能看到密文 `ct`，不能直接读到订单号、交易号、兑换码、`is_member`、额度等字段，也不能用改包把非会员改成会员、把验单开关改成关闭。

加密不替代服务端业务校验。验单仍只认 Apple；会员与额度只读库；兑换码与邀请码在服务端核销；扣次接口仍每次查库。客户端展示的会员状态不能当扣费依据。

清单内接口上线后禁止明文。生产环境不为兼容旧包长期保留明文开关；旧包用版本门槛强制升级。

握手用 `X25519` + `ML-KEM-768` 混合密钥交换（`X25519MLKEM768`，不接受纯 X25519 握手）派生会话密钥 + 服务端 `Ed25519` 长期私钥签名；业务请求用 `k_req`、响应用 `k_resp`，均为 `AES-256-GCM`；GET 无 body 用 `HMAC-SHA256(k_req)` 保护。响应密文绑定当次请求 nonce，旧回包不能重放到另一次请求。会话存 Redis，TTL 1800 秒；防重放为时间窗 60 秒 + Redis nonce（TTL 120 秒）。禁止写死固定 AES 密钥。Ed25519 私钥只放 KMS / 环境变量，禁止进仓库、日志、客户端。

---

## 2. 已经有的，这次不改

| 能力 | 现网 |
|---|---|
| 业务字段与包络 | 解密后的请求 JSON、加密前的完整回包结构、字段名、类型、`code == 0` 约定均不变 |
| IAP 下单 / 验单 / 恢复 | 现有 handler 逻辑不变；加密中间件解密后把明文交给原逻辑 |
| 兑换码 / 邀请码 | 核销规则、同一码不可重复发权益，不变 |
| 额度与会员判定 | `quota`、`entitlements` 只读数据库，不信客户端会员标记 |
| 年报解锁 | 仍先查该年 `yearly_unlock` 付款或年会员权益，再改 `unlocked` |
| 解读扣次、追问、日运等 | 不在本次加密清单；继续每次查库扣费 |
| 鉴权 | 清单接口仍要 Bearer；握手可不登录，但实际调用会带 token 并绑定会话 |

路径本身不加密（含 `yearly-reports/{year}` 中的 year）。改路径会导致 AAD 对不上、解密失败。

---

## 3. 必须加密的接口

清单内接口：请求体或回包一旦明文被抓到，就能伪造到账、刷码，或篡改会员状态。上线后禁止明文。

### 3.1 第 2 类：支付、验单、核销

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/app/v1/iap/orders` | 创建订单 |
| POST | `/api/app/v1/iap/verify` | 验单发货 |
| POST | `/api/app/v1/iap/restore` | 恢复购买（每批最多 20 笔） |
| GET | `/api/app/v1/iap/config` | 含 `real_verify_enabled` 等；回包也必须加密，服务端以自己的开关为准，不接受客户端回传开关 |
| POST | `/api/app/v1/redeem` | 兑换码核销 |
| POST | `/api/app/v1/invites/accept` | 邀请码接受 |

### 3.2 第 3 类：会员与额度判定

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/app/v1/quota` | 含 `is_member`、额度等 |
| GET | `/api/app/v1/iap/entitlements` | 会员 / 订阅权益 |
| POST | `/api/app/v1/yearly-reports/{year}/unlock` | 年报解锁；`unlocked` 必须为服务端真实结果 |

### 3.3 本次不做

- 解读、追问、日运提交等消耗类接口加密（仍靠服务端查库守住）。
- 登录、注册、非清单公开接口加密。
- 管理端接口加密。
- 用固定 AES 密钥「简化」实现。
- Redis 故障时降级成明文。

---

## 4. 产品行为

### 4.1 握手

新增 `POST /api/app/v1/crypto/handshake`。握手请求与回包本身不加密；回包必须带服务端签名，App 用内置公钥验签。不要求登录；带了合法 Bearer 则把 `user_id` 写入会话，没带则 `user_id=null`。清单接口都要登录，实际握手 App 会带 token；服务端按「有 token 就绑定」处理。

- App 内置 Ed25519 公钥，同时保留 `key_ver=1`（当前）与预置 `key_ver=2`（轮换用）。服务端按请求 `key_ver` 选私钥；未知版本返回 `ENC_KEY_VER`。
- 有合法 Bearer 时，会话绑定该用户与 token；之后清单请求的 Authorization 哈希与会话不一致则拒绝（`ENC_SESSION`）。
- 握手按 IP / 设备限流：每分钟不超过 10 次，超限 HTTP 429、`ENC_RATE_LIMIT`。
- 会话 TTL 1800 秒。登出、踢下线、注销时删除该用户全部加密会话（可用 `enc:user:{user_id}` 集合记 kid）。

### 4.2 清单接口调用

App 在调用清单接口前必须已有有效会话。请求必须带齐加密相关头（`X-Enc-Ver`、`X-Enc-Kid`、`X-Enc-Ts`、`X-Enc-Nonce`；GET 另带 `X-Enc-Mac`）。缺任何一个都拒绝，**不进入业务逻辑**。POST 业务 body 改为 `{ "ct": "..." }`；GET 无 body，用 MAC 保护方法、路径、query、时间、nonce、token。

成功与业务失败（含 `code != 0`、已进入业务的 4xx/5xx）的回包都加密。响应带新的响应 nonce，并在 AAD 中绑定当次请求 nonce，防止旧会员回包重放。仅协议错误（解密 / 验会话之前）允许明文包络，并带固定 `error_code` 字符串；`code` 数字可按现网错误码体系分配，但 `error_code` 必须与下表一致。

### 4.3 协议错误与 App 行为

| HTTP | error_code | 何时 | App 行为 |
|---|---|---|---|
| 400 | `ENC_REQUIRED` | 清单接口无加密头，或仍是明文 body | 提示失败，不重试明文 |
| 400 | `ENC_FORMAT` | 头缺失、base64 非法、长度不对 | 失败 |
| 400 | `ENC_TS` | 时间差超过 60 秒 | 失败，提示检查系统时间 |
| 400 | `ENC_MAC` | GET MAC 不匹配 | 失败 |
| 400 | `ENC_DECRYPT` | POST 解密失败 | 失败 |
| 401 | `ENC_SESSION` | token 与握手会话不匹配 | 走现有未授权逻辑 |
| 409 | `ENC_REPLAY` | nonce 重复 | 失败，不自动重试 |
| 440 | `ENC_SESSION_EXPIRED` | kid 不存在或已过期 | 重新握手，原请求用新 nonce 重试一次 |
| 400 | `ENC_KEY_VER` | 握手 `key_ver` 不支持 | 失败 |
| 429 | `ENC_RATE_LIMIT` | 握手过于频繁 | 失败 |

App **只对** `ENC_SESSION_EXPIRED` 自动重握手并重试一次。网关 / CDN 不得改写 HTTP 440。

用户无感知：正常购买、恢复、查额度、兑码流程与现在一致，不因加密多出业务弹窗。仅在系统时间偏差过大、会话异常、协议失败时提示。

### 4.4 后端守住的规则（加密之外）

1. `iap/verify`、`iap/restore` 只认 App Store Server API / 已验签的 Apple JWS，禁止仅凭客户端字段发货。
2. `quota.is_member`、`entitlements` 只读库。
3. `yearly-reports/{year}/unlock` 先查权益再改 `unlocked`。
4. `redeem`、`invites/accept` 服务端核销，同一码不可重复发权益。
5. 消耗类接口（不在清单）仍每次查库；客户端会员展示不能当扣费依据。
6. Redis 不可用时，清单接口直接失败，禁止降级明文。
7. 日志只记 kid、路径、错误码、耗时；禁止记 `k_req`、`k_resp`、解密后的交易号、兑换码、token、明文回包。
8. Ed25519 私钥禁止进仓库、日志、客户端；测试向量只用于联调，禁止用于生产。

---

## 5. 上线顺序

1. 后端先上握手与加密中间件。灰度环境清单路径可同时接受明文与密文。
2. 用双方共用测试向量联调；向量对不上不得进生产联调。
3. App 发版：清单接口只发密文；内置当前与预留公钥。
4. 新版本覆盖达标后，生产对清单路径关闭明文，返回 `ENC_REQUIRED`。
5. 低于支持加密的版本，由现有版本检查要求升级。不长期保留明文。

灰度和生产的明文开关必须分开。生产关闭明文后，抓包只能看到 `ct`。

密钥轮换：先发带新公钥的 App，再把握手默认 `key_ver` 切到下一版；旧 App 继续用旧版直到强制升级。

---

## 6. 分工

| 侧 | 职责 |
|---|---|
| 后端（本仓库） | Ed25519 密钥对（私钥进 KMS / 环境变量）；握手接口与签名；清单 9 个路径加密中间件（含 `yearly-reports/{year}/unlock`）；Redis 会话与防重放；完整协议错误码与 HTTP 状态；单测覆盖测试向量（签名、HKDF、GET MAC、POST 解密、响应加密、过期、重放）；灰度 / 生产明文开关分开 |
| App（另仓） | 内置 `key_ver=1` 与预留 `key_ver=2` 公钥；握手与验签；会话管理；清单接口加解密 / GET MAC；仅 `ENC_SESSION_EXPIRED` 重试一次；版本门槛配合强升 |
| 联调 | 共用方案文档文末测试向量；向量对不上不得联调；禁止把向量密钥用于生产 |

业务字段、发货与扣费逻辑不因加密改口径。协议算法、头字段、AAD 原文、HKDF info、错误码字符串以两端加密方案文档为准，PRD 不重复字节级格式。

---

## 7. 验收

1. 灰度可用密文走通下单、验单、恢复、查 config / quota / entitlements、兑码、接受邀请、年报解锁；解密后业务结果与加密前一致。
2. 生产关闭明文后，清单接口发明文或缺少加密头，返回 `ENC_REQUIRED`，不进入业务。
3. 抓包看不到明文 `transaction_id`、兑换码、`is_member`、额度等；只能看到 `ct` 与加密头。
4. 改包篡改密文或 GET MAC，返回 `ENC_DECRYPT` / `ENC_MAC`，不能改成会员或关掉真实验单。
5. 同一 nonce 重放返回 `ENC_REPLAY`；时间差超过 60 秒返回 `ENC_TS`；会话过期返回 HTTP 440 / `ENC_SESSION_EXPIRED`，App 重握手后可重试成功一次；其它 `error_code` 不自动重试。
6. 换 token 或换用户后，旧 kid 不能继续调清单接口（`ENC_SESSION`）。登出 / 踢下线 / 注销后该用户加密会话全部失效。
7. Redis 不可用时清单接口失败，不回落明文。
8. 后端单测通过共用测试向量：签名、`k_req` / `k_resp`、GET MAC、verify 请求密文、quota 响应密文；把响应 `ct` 绑到错误请求 nonce 时解密失败；同一 nonce 第二次返回 `ENC_REPLAY`。
9. `iap/verify` / `iap/restore` 在加密开通后仍只认 Apple，不能仅凭解密后的客户端字段发货。
10. 低于加密版本的 App 被版本检查拦住；生产不长期保留明文兼容。
11. 未知 `key_ver` 返回 `ENC_KEY_VER`；握手超限返回 `ENC_RATE_LIMIT`；头格式非法返回 `ENC_FORMAT`。
12. 私钥未进仓库 / 客户端；生产未使用测试向量密钥。
