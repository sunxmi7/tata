# 支付联调与 Sandbox 说明

> 苹果支付指 **App Store IAP（StoreKit）**，不是 Apple Pay。  
> 一期能力：真 IAP（App Store Server API + ASN V2）+ 订单骨架 + Android 支付宝 APP 一次性支付。  
> **不含**支付宝代扣/支付并签约（配置键已占位）；**兑换码不进**验单与支付订单列表。  
> 键名对齐 lumi `apple.*` / `apple.iap.*` / `alipay.*`（见 Project `internal/lumi-payment-reference.md`）。

## 配置占位（勿提交真实密钥）

见 `server/manifest/config/config.yaml`。

### Apple 登录（`apple.*`）

| 字段 | 说明 |
|------|------|
| `enabled` / `clientId` | iOS Bundle ID；identity_token aud |
| `teamId` / `keyId` / `privateKey` | Sign in with Apple（对齐 lumi；与 IAP Key 分离）。当前验签只需 clientId |
| `issuerId` | **键对齐占位**。lumi 在顶层 `apple.issuerId` 供 Server API；tata **实际读取** `apple.iap.issuerId` |

### Apple IAP（`apple.iap.*`）

| 字段 | 说明 |
|------|------|
| `enabled` | 是否启用 Server API 凭证 |
| `issuerId` / `keyId` / `privateKey` | App Store Connect In-App Purchase Key（.p8 PEM）；`issuerId` 对应 lumi 顶层 `apple.issuerId` |
| `bundleId` | 与客户端 Bundle ID 一致 |
| `sharedSecret` / `excludeOldTransactions` | 旧 verifyReceipt 过渡（对齐 lumi）；主路径仍为 Server API |
| `realVerify` | `true` 时 `app_store` 验单必须走 Server API；密钥未配齐时不会生效 |
| `preferSandbox` | **沙箱联调改为 `true`**（优先 `api.storekit-sandbox.itunes.apple.com`） |

商品映射以 DB `iap_skus` 为准（**不搬** lumi `apple.iap.products` 列表示例）。

### 支付宝（`alipay.*`）

| 字段 | 说明 |
|------|------|
| `enabled` / `appId` / `privateKey` / `alipayPublicKey` | 开放平台应用；RSA2（仓库内保持空，勿提交真实值） |
| `notifyUrl` | 公网可达路径形态；**勿提交** lumi/生产主机名 |
| `gateway` | **以 gateway 为准**。生产默认 `https://openapi.alipay.com/gateway.do`；测环境直接改为沙箱网关（如 `https://openapi-sandbox.dl.alipaydev.com/gateway.do`） |
| `useSandbox` / `sandboxGateway` | **已废弃，代码不再读取**；历史配置可删 |
| `sellerId` / `timeoutExpress` / `signType` | 可选；`signType` 默认 RSA2 |
| `cyclePayProductCode` | 默认 `CYCLE_PAY_AUTH`（代扣预留，一期不启用） |
| `cyclePayPersonalProductCode` | 默认 `CYCLE_PAY_AUTH_P` |
| `cyclePaySignScene` | 默认 `INDUSTRY\|DIGITAL_MEDIA` |

### PayPal（国际，`paypal.*`）

不是 paypal.cn。走 PayPal Orders v2（`https://api-m.sandbox.paypal.com` / `https://api-m.paypal.com`）。

| 字段 / 环境变量 | 说明 |
|------|------|
| `enabled` / `PAYPAL_ENABLED` | 是否启用 |
| `clientId` / `PAYPAL_CLIENT_ID` | REST client id。可返回给客户端加载 JS SDK，不是密钥 |
| `clientSecret` / `PAYPAL_CLIENT_SECRET` | REST secret。只在服务端使用 |
| `webhookId` / `PAYPAL_WEBHOOK_ID` | Webhook ID。空则公开 webhook 拒绝入账 |
| `returnUrl` / `PAYPAL_RETURN_URL` | 买家同意后的回跳，例 `https://<your-host>/api/app/v1/payment/paypal/return` |
| `cancelUrl` / `PAYPAL_CANCEL_URL` | 取消回跳 |
| `live` / `PAYPAL_LIVE` | `true` 才打生产主机。默认沙箱 |
| `PAYPAL_SANDBOX` | `false` 等同生产；与 `PAYPAL_LIVE` 同时设置时以 `PAYPAL_LIVE` 为准 |
| `brandName` / `PAYPAL_BRAND_NAME` | 结账页品牌，默认「塔塔」 |
| `baseUrl` / `PAYPAL_BASE_URL` | 可选，覆盖官方主机 |

环境变量非空时覆盖配置文件。仓库内保持空，勿提交真实值。

SKU 的 `price_currency` 必须是 PayPal 结算币种（如 USD）。现有价目若是 CNY，不能直接走 PayPal，服务端不做汇率换算。`price_amount_minor` 是该币种最小单位（USD 为分，JPY 为日元）。

### `jwt.purchase`（一期未启用，勿填）

| 字段 | 说明 |
|------|------|
| `jwt.purchase.keyId` / `privateKey` | 购买结果自签 JWT（对齐 lumi）。**一期未启用：保持空，不要填写。** 会员/权益看 `GET /iap/entitlements`，不以本 JWT 为准；勿把 Apple/支付宝私钥填到这里。 |

## 客户端契约（登录业务 API）

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/api/app/v1/iap/orders` | 建 pending 单；`channel=apple_iap\|alipay\|paypal`；返回 `order_uuid` + `product_id` |
| POST | `/api/app/v1/iap/verify` 或 `/iap/apple/purchase` | 验单；body：`transaction_id`、可选 `order_uuid`、`environment`（Sandbox/Production） |
| POST | `/api/app/v1/iap/restore` | 恢复购买（受 `restore_hook_enabled`） |
| POST | `/api/app/v1/iap/alipay/prepay` | 建支付宝单 + `order_str`（SDK 调起） |
| POST | `/api/app/v1/iap/alipay/query` | 主动查单补履约 |
| POST | `/api/app/v1/iap/paypal/checkout` | 建国际 PayPal 单，返回 `approve_url`、`paypal_order_id`、`client_id`、`sdk_url` |
| POST | `/api/app/v1/iap/paypal/capture` | 买家返回后 capture 并补履约 |

强制推荐：先 create / prepay，再支付；短期仍兼容无 `order_uuid` 的 IAP verify。

## 公开回调（无 Bearer）

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/api/app/v1/apple/notifications` | ASN V2 `signedPayload` |
| POST | `/api/app/v1/payment/alipay/notify` | 表单通知；成功回纯文本 `success` |
| GET | `/api/app/v1/payment/paypal/return` | PayPal 回跳（`token` 为 order id），capture 后返回中文结果页 |
| GET | `/api/app/v1/payment/paypal/cancel` | 取消支付的中文结果页，订单保持 pending |
| POST | `/api/app/v1/payment/paypal/webhook` | `PAYMENT.CAPTURE.COMPLETED` / `CHECKOUT.ORDER.APPROVED`；先验签再入账 |

## Sandbox 验收建议

### iOS IAP

1. App Store Connect 沙箱账号 + StoreKit 购买。  
2. 服务端 `apple.iap.preferSandbox=true` 或客户端传 `environment=Sandbox`。  
3. `POST /iap/orders` → StoreKit → `POST /iap/apple/purchase`（带 `order_uuid` + `transaction_id`）。  
4. 查 `GET /iap/entitlements`；同一 `transaction_id` 再验不双发。  
5. ASN：在 Connect 配置通知 URL，可用 TEST / REFUND 验证可达与退款态。

### 支付宝

1. 开放平台沙箱应用与买家账号；直接把 `alipay.gateway` 改为沙箱网关（勿再依赖 `useSandbox`）。  
2. `POST /iap/alipay/prepay` 得 `order_str` → Android SDK。预下单不会在支付宝创建交易。`gateway` 指向沙箱时，必须用支付宝沙箱版和沙箱买家账号付款；正式版支付宝不会在沙箱落交易，接着查单会看到交易不存在。  
3. 以 notify 和/或 `POST /iap/alipay/query` 开通权益；伪造签名或改金额不得入账。  
4. 管理端订单列表按 `channel=alipay` 可见；兑换记录仍在独立入口。

### PayPal

1. 在 developer.paypal.com 创建 REST app，沙箱先用 Sandbox client id / secret。`paypal.live` 保持 false。  
2. `POST /iap/paypal/checkout`（`sku_code`，币种须为 USD 等 PayPal 币种）得 `approve_url`。  
3. 打开 `approve_url`，或用返回的 `sdk_url` 渲染按钮并把已创建的 `paypal_order_id` 交给 JS SDK。  
4. 同意支付后浏览器回到 `/payment/paypal/return`；App 也可再调 `POST /iap/paypal/capture`。金额或币种不一致不入账。  
5. Webhook 指向 `/payment/paypal/webhook`，并配置 `PAYPAL_WEBHOOK_ID`。未配置时 webhook 不入账，回跳仍可 capture。

## 权威源

- 会员/钻石：`GET /iap/entitlements`（余额与订阅表），**不是**订单列表。  
- 支付订单：`GET /admin/v1/iap/orders`（可按 `channel` 筛）；不含兑换码。
