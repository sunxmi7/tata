# 支付联调与 Sandbox 说明

> 苹果支付指 **App Store IAP（StoreKit）**，不是 Apple Pay。  
> 一期能力：真 IAP（App Store Server API + ASN V2）+ 订单骨架 + Android 支付宝 APP 一次性支付。  
> **不含**支付宝代扣/支付并签约；**兑换码不进**验单与支付订单列表。

## 配置占位（勿提交真实密钥）

见 `server/manifest/config/config.yaml`：

### Apple IAP（`apple.iap.*`）

| 字段 | 说明 |
|------|------|
| `enabled` | 是否启用 Server API 凭证 |
| `issuerId` / `keyId` / `privateKey` | App Store Connect → Users and Access → Integrations → In-App Purchase Key（.p8 PEM） |
| `bundleId` | 与客户端 Bundle ID 一致 |
| `realVerify` | `true` 时 `app_store` 验单必须走 Server API；密钥未配齐时不会生效 |
| `preferSandbox` | `true` 优先请求 `api.storekit-sandbox.itunes.apple.com`；否则 production 失败再回落 sandbox |

登录 Sign in with Apple 仍用 `apple.enabled` / `apple.clientId`，与 IAP 密钥分离。

### 支付宝（`alipay.*`）

| 字段 | 说明 |
|------|------|
| `enabled` / `appId` / `privateKey` / `alipayPublicKey` | 开放平台应用；RSA2 |
| `notifyUrl` | 公网可达，如 `https://<host>/api/app/v1/payment/alipay/notify` |
| `gateway` | 生产 `https://openapi.alipay.com/gateway.do`；沙箱 `https://openapi.alipaydev.com/gateway.do` |
| `sellerId` / `timeoutExpress` | 可选；`signType` 默认 RSA2 |

## 客户端契约（登录业务 API）

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/api/app/v1/iap/orders` | 建 pending 单；`channel=apple_iap\|alipay`；返回 `order_uuid` + `product_id` |
| POST | `/api/app/v1/iap/verify` 或 `/iap/apple/purchase` | 验单；body：`transaction_id`、可选 `order_uuid`、`environment`（Sandbox/Production） |
| POST | `/api/app/v1/iap/restore` | 恢复购买（受 `restore_hook_enabled`） |
| POST | `/api/app/v1/iap/alipay/prepay` | 建支付宝单 + `order_str`（SDK 调起） |
| POST | `/api/app/v1/iap/alipay/query` | 主动查单补履约 |

强制推荐：先 create / prepay，再支付；短期仍兼容无 `order_uuid` 的 IAP verify。

## 公开回调（无 Bearer）

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/api/app/v1/apple/notifications` | ASN V2 `signedPayload` |
| POST | `/api/app/v1/payment/alipay/notify` | 表单通知；成功回纯文本 `success` |

## Sandbox 验收建议

### iOS IAP

1. App Store Connect 沙箱账号 + StoreKit 购买。  
2. 服务端 `preferSandbox=true` 或客户端传 `environment=Sandbox`。  
3. `POST /iap/orders` → StoreKit → `POST /iap/apple/purchase`（带 `order_uuid` + `transaction_id`）。  
4. 查 `GET /iap/entitlements`；同一 `transaction_id` 再验不双发。  
5. ASN：在 Connect 配置通知 URL，可用 TEST / REFUND 验证可达与退款态。

### 支付宝

1. 开放平台沙箱应用与买家账号；`gateway` 指向 `openapi.alipaydev.com`。  
2. `POST /iap/alipay/prepay` 得 `order_str` → Android SDK。  
3. 以 notify 和/或 `POST /iap/alipay/query` 开通权益；伪造签名或改金额不得入账。  
4. 管理端订单列表按 `channel=alipay` 可见；兑换记录仍在独立入口。

## 权威源

- 会员/钻石：`GET /iap/entitlements`（余额与订阅表），**不是**订单列表。  
- 支付订单：`GET /admin/v1/iap/orders`（可按 `channel` 筛）；不含兑换码。
