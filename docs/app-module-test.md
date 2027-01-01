# 塔塔 App 分模块手工测试

按 Pixso 手机界面模块走，和 Apifox 文件夹同名。建议从上到下测，前面拿到的 token / 占卜 id 后面会用到。

**环境：** http://127.0.0.1:8080

**鉴权：** Apifox 在 **Headers** 加参数 `Authorization`，值 `Bearer <accessToken>`（Bearer 后有空格）。不要放进请求体。`Content-Type: application/json`

**包络：** 成功 `code=0`；业务失败仍是 HTTP 200、`code=1`、看 `message`；需要令牌却没带是 HTTP 401「未登录或令牌无效」。

公开目录（预设问题、牌阵、塔罗师、提示窗、活动列表/详情、帮助）**不带 token 就能过**。未登录占卜不带令牌，请求里带 `device_id`。额度、档案、今日一牌、兑换、年运必须登录。没有匿名登录。

---

## 建议顺序

- [ ] 1 登录注册（无依赖，最先测）
- [ ] 2 首页（目录公开；额度/今日一牌/时光胶囊要令牌）
- [ ] 3 探索（目录公开；开局要令牌）
- [ ] 4 抽牌（令牌；选阵要用牌阵 id）
- [ ] 5 牌阵界面（跟抽牌同一条记录）
- [ ] 6 历史记录（至少有一条占卜）
- [ ] 7 日历记录（登录后抽过今日一牌）
- [ ] 8 我的中心（登录令牌）
- [ ] 9 账号（登录令牌；注销放到最后）
- [ ] 10 额度购买（登录）
- [ ] 11 会员中心（登录）
- [ ] 12 兑换码（登录）
- [ ] 13 参与活动（列表/详情公开；参与记录/奖励记录要登录）
- [ ] 14 月度报告（登录；当月有占卜更好）
- [ ] 15 年度运势（登录；解锁依赖年卡或年运 SKU）
- [ ] 16 功能心愿单（登录）
- [ ] 17 反馈意见（登录）
- [ ] 18 帮助中心（公开）
- [ ] 19 通知设置（登录）
- [ ] 20 我的小组件（同日历，复用今日一牌）
- [ ] 21 语言（无独立接口）
- [ ] 22 关于塔塔（无独立接口）
- [ ] 23 时光胶囊（登录；次数独立于额度）

## 不是 bug 的预期

- 解读失败「未绑定供应商」：管理端没绑 interpret 供应商，流程仍应停在可重试。
- 额度单价 `quota_cost=null`：扣到额度步会停，文案走付费墙 / 未配置，不要当成接口挂了。
- `POST /iap/verify`：配置 `apple.iap.realVerify` 且密钥齐全时走 App Store Server API；否则拒绝验单，返回「苹果 IAP 未配置」。商店商品号对不上就是「商品未映射」。
- 推荐先 `POST /iap/orders` 建单，再购买验单；支付宝 Android 走 `/iap/alipay/prepay` + notify/query。详见 `docs/payment-sandbox.md`。
- 活动详情、帮助正文、兑换记录行字段仍是占位。
- 发码同一邮箱同一 scene 60 秒内只能发一次。

---

## 1. 登录注册

登录令牌标 USER。未登录占卜用设备号 DEVICE。把返回值记在文末表格里。没有匿名登录，也没有 `POST /auth/anonymous`。

### 1.1 发码（登录）

`POST /api/app/v1/auth/email/code`

```json
{ "email": "你的邮箱", "scene": "login" }
```

- [ ] `code=0`，`data.expires_in=300`，响应里没有验证码
- [ ] 邮箱收到 6 位码，记为 CODE
- [ ] 立刻再发一次，应「发送过于频繁」
- [ ] scene 乱填（含旧的 register），应「验证码场景不正确」
- [ ] 邮箱格式不对，应「邮箱不正确」
- [ ] 已有账号的邮箱也可以发 login 码，不会「邮箱已注册」
- [ ] `review.enabled=true` 时，`demo@tata.local` 发码不依赖邮件，登录验证码 `123456`；该账号 `GET /quota` 为会员且额度充足，可走追问、年运和锁牌组

### 1.2 邮箱验证码登录（首次即创建账号）

可先用 DEVICE 走第 4 节建一条占卜，再登录；也可以先登录再抽。没有 `POST /auth/register`。

`POST /api/app/v1/auth/login`

```json
{
  "email": "你的邮箱",
  "code": "邮件里的6位码",
  "device_id": "这台设备的 DEVICE"
}
```

- [ ] `code=0`，有 accessToken、id、login=email
- [ ] 记 USER = accessToken，UID = id
- [ ] 带了 device_id 时，该设备上尚未归属的占卜会出现在登录后的历史里
- [ ] 带了与 PUT /onboarding 相同的 device_id 时，引导草稿里的性别/生日/探索偏好会补进仍为空的 GET /profile（不覆盖已有）
- [ ] 多传 anonymous_id，应「请求字段不正确」
- [ ] 验证码填错，应「验证码不正确或已过期」
- [ ] 漏填验证码，应「邮箱和验证码必填」
- [ ] 多传 password，应「请求字段不正确」

### 1.3 已有账号再登录

等 60 秒冷却后再发一次 login 码，或换邮箱。`POST /api/app/v1/auth/login`

```json
{
  "email": "你的邮箱",
  "code": "新的6位码",
  "device_id": "这台设备的 DEVICE"
}
```

- [ ] 成功拿到新的 USER 令牌，login=email
- [ ] 验证码用过即作废，再用应「验证码不正确或已过期」

### 1.4 微信 / 苹果（可选）

客户端把微信 SDK 的 `code`、苹果 `identity_token` 交给服务端校验。微信 iOS/Android 共用一套 AppID；苹果登录仅 iOS，安卓没有。`config.yaml` 的 `wechat` / `apple` 未配时接口返回「微信登录未配置」或「苹果登录未配置」，不必等凭证也能测这条错误。凭证到了把 `enabled` 设为 true 再测真登录。请求体可带 `device_id`：挂设备上的占卜，并把与 PUT /onboarding 同一设备的引导草稿（性别/生日/探索偏好）补进空档案。

`POST /api/app/v1/auth/wechat`

```json
{ "code": "微信SDK返回的code", "device_id": "这台设备的 DEVICE" }
```

`POST /api/app/v1/auth/apple`

```json
{ "identity_token": "苹果identity_token", "device_id": "这台设备的 DEVICE" }
```

- [ ] 未配置时「微信登录未配置」/「苹果登录未配置」
- [ ] 配置后首次会建用户
- [ ] 同一微信 / 苹果身份再调是登录
- [ ] 多传 anonymous_id，应「请求字段不正确」

---

## 2. 首页

`banners` / `tarotists` / `spreads` 公开，可不带令牌。`quota` / `deck-preference` / `daily` 必须登录。

- [ ] `GET /api/app/v1/banners`：当前有效提示窗，没有就空数组；不带 token 也能过
- [ ] `GET /api/app/v1/tarotists`：至少有知晚 / 明序 / 隐川 / 照野；记下要用的 id（种子知晚一般是 9）
- [ ] `GET /api/app/v1/spreads`：有「时间流」，recommended=true，card_count=3；记下 spread_id（一般是 1）
- [ ] `GET /api/app/v1/quota` 不带令牌：HTTP 401
- [ ] `GET /api/app/v1/quota` 用登录令牌：能看到今日免费或会员额度
- [ ] `GET /api/app/v1/deck-preference`：当前 code=rider-waite，available 含莱德韦特
- [ ] `PUT /api/app/v1/deck-preference` body `{"code":"rider-waite"}`；未上架 code 应被拒绝
- [ ] `POST /api/app/v1/daily` 不带令牌：应「登录后才能抽今日一牌」或 HTTP 401
- [ ] `POST /api/app/v1/daily` 用登录令牌，body `{"target":"today"}`：首次成功或额度拦截；同一天再抽应 code=1 且 data.reused=true
- [ ] `GET /api/app/v1/time-letters/summary` 不带令牌：HTTP 401
- [ ] `GET /api/app/v1/time-letters/summary` 用登录令牌：`remaining` 0 到 3，`total=3`，`slots` 固定 3 格，`min_open_date` 为明天日历日
- [ ] `GET /api/app/v1/quota` 不含时光胶囊次数

---

## 3. 探索

公开目录：`GET /api/app/v1/explore/topics`（不需要登录）。列表为 `data.themes`（无 `groups`）；带 `theme_key` 返回详情与 `spreads[].quick_questions`。

- [ ] `GET /api/app/v1/explore/topics`：code=0，`themes` 约 11 项（theme_key/title/subtitle）
- [ ] `GET /api/app/v1/explore/topics?theme_key=yes_or_no`：含 spreads 与 quick_questions
- [ ] 普通 `GET /spreads` 仍是更多牌阵 `groups`，不是探索主题目录

点选快捷问题或进入主题后开局：`POST /readings`（不要另找探索专用创建接口）。未登录带 `device_id`，已登录带令牌。

`POST /api/app/v1/readings`

```json
{
  "question": "这件事该不该做",
  "type": "explore",
  "source": "explore",
  "theme_key": "yes_or_no"
}
```

- [ ] code=0，记下 READING_ID；`skip_detect=true`、`continue=spread`
- [ ] 探索这次不在创建时扣费（quota_outcome 为 deferred 一类）

后面选阵 / 抽牌 / 解读与第 4 节相同。

---

## 4. 抽牌

用登录令牌走一条完整「普通占卜」。时间流 3 张。提问页预设题库公开。

- [ ] `GET /api/app/v1/preset-questions`：不带 token；`featured` 15 条、`backup` 36 条

### 4.1 创建

`POST /api/app/v1/readings`

```json
{ "question": "我最近的工作运势如何？", "type": "normal" }
```

- [ ] 状态 QUESTION_CREATED，记下 READING_ID
- [ ] 问题超过 200 字应被拒绝
- [ ] 塔罗师局：type=tarotist 且带 tarotist_id

### 4.2 改问题（抽牌前）

这期没有 `PUT /readings/{id}/question`。手输先 `POST /question-suggestions`（登录有 `reading_id`），选定最终文案后再 `POST /readings` 确认（登录复用检测草稿 id）；预设直接 `POST /readings` 且 `source=preset`。

### 4.3 选阵 → 客户端抽牌 → 解读

服务端没有 detect / shuffle / cut / draw。洗牌、切牌、抽牌（含动画）只在客户端完成；`continue` 里的 `shuffle` / `cut` / `draw` 是客户端路由提示，不是后端接口。

**契约（普通与灵数同形）：**

1. `GET /api/app/v1/readings/{id}/spread-choices`（未登录带 `?device_id=`）
2. `POST /api/app/v1/readings/{id}/spread` 带 `spread_id` + `draw_mode`（`normal` 或 `numerology`）
3. 落牌方式不同，解读接收相同：
   - **普通** `draw_mode=normal`：客户端洗切抽 → `POST .../interpret` 带牌面
   - **灵数** `draw_mode=numerology`：与普通一样，客户端抽完后 `POST .../interpret` 带 `spread_id`+`cards`（张数=牌阵张数）落牌并解读；也可可选 `POST .../numerology` 交 `numbers` 落牌后再空 body interpret
4. `GET /readings/{id}` 与成功的 `POST /interpret` data 同形（Reading 字段 + `messages` + `has_more`）。灵数不需要、也不提供单独的洗牌/切牌/抽牌后端响应。

选阵后、灵数尚未落牌时：`continue=numerology`，`stage=pending_numerology`（避免客户端误进普通洗切屏）。牌面锁定后与普通一样：`continue=interpret`。

- [ ] 普通占卜没选 `draw_mode` 就提交牌阵，应「请先选择抽牌方式」
- [ ] 灵数数字不齐或重复时，返回类型九 / 十，不落牌
- [ ] 灵数落牌成功后详情 / interpret 与普通同形，`status=CARDS_FIXED` 或解读完成后的 `COMPLETED`

### 4.4 解读

`POST /api/app/v1/readings/{id}/interpret` 必须登录。普通与灵数均可 body 带 `spread_id` 和 `cards`（张数=牌阵张数）；若牌已由 `/numerology` 或上次 interpret 落库，可空 body。

- [ ] 供应商已绑：`data` 含 Reading 字段（含 `status` / `continue` / `interpretation`）+ `messages`（类型二、一、三）
- [ ] 未绑：失败可重试，不重复扣费
- [ ] 流式（可选）：`POST /api/app/v1/readings/{id}/interpret/stream`

### 4.5 追问

- [ ] 解读成功后再追问：`POST /api/app/v1/readings/{id}/followups`

```json
{ "text": "能再详细说说吗？", "continuation": true }
```

- [ ] `GET /api/app/v1/readings/{id}` 的 messages 能看到追问对话
- [ ] continuation=false 会另开一条普通占卜
- [ ] 没有 `confirm-quota` / `use-reward` / `paywall` 这些公开接口

---

## 5. 牌阵界面

与抽牌共用接口，重点看选阵屏数据。

- [ ] `GET /api/app/v1/spreads`：推荐角标、示意图 thumbnail（没配则默认牌背）
- [ ] `GET /api/app/v1/readings/{id}/spread-choices`：普通占卜一条类型十六，含抽牌方式；探索只返回主题牌阵且不带 draw_modes
- [ ] `POST /api/app/v1/readings/{id}/spread`：只接受启用中的牌阵；普通占卜带 `draw_mode`，探索/塔罗师不要带

---

## 6. 历史记录

登录令牌。

- [ ] `GET /api/app/v1/readings`：分页，limit 默认 20，可用 before_id 翻下一页
- [ ] 列表项有 short_text / card_name / status_label（没有牌则缩略图走默认）
- [ ] 列表项有 conversation_type（daily/moment/theme）与 stage/stage_label；daily 有 target 今日/明日
- [ ] 探索创建带 theme_key=yes_or_no → moment/此刻抉择；relationship → theme/主题占卜；未带 theme_key 选阵后能回填
- [ ] App 区分：type=explore && conversation_type=moment → 此刻抉择；type=explore && conversation_type=theme → 主题占卜（不能只看 type）
- [ ] `GET /api/app/v1/readings/{id}`：自己的记录能读；别人的或不存在为业务错误；响应含 messages / has_more
- [ ] `DELETE /api/app/v1/readings/{id}`：未登录不能删（「登录后才能删除」）；登录后软删，再读应当不存在

---

## 7. 日历记录

必须登录。先保证第 2 节抽过今日一牌。

- [ ] `POST /api/app/v1/daily` `{"target":"today"}`
- [ ] `POST /api/app/v1/daily` `{"target":"tomorrow"}`：明日运势；再抽应复用、不重复扣
- [ ] target 乱填，应「目标日期不正确」
- [ ] `GET /api/app/v1/calendar`：当月有点；normal / tarotist / explore / daily 都会出现（全部占卜进日历）
- [ ] `GET /api/app/v1/calendar?type=daily`：能过滤
- [ ] `GET /api/app/v1/calendar?type=explore`：探索（此刻抉择/主题占卜）能单独筛出

---

## 8. 我的中心

无独立创建接口，只读聚合。

- [ ] `GET /api/app/v1/profile`：有 public_id（6 位，第一次读会生成）、account_display（脱敏邮箱）；响应里没有 phone
- [ ] `GET /api/app/v1/quota`
- [ ] `GET /api/app/v1/iap/entitlements`：展示名是「额度」，单位是次数
- [ ] `GET /api/app/v1/monthly-reports`：入口能打开
- [ ] `GET /api/app/v1/yearly-reports/2026`：入口能打开，未解锁时 unlocked=false

---

## 9. 账号

登录令牌。注销会毁掉当前测试号，放到本模块最后，或换小号测。

- [ ] `GET /api/app/v1/profile`
- [ ] 改头像：先 `POST /api/app/v1/uploads`（folder 缺省 misc），再 `PUT /profile` 把返回的 url 写入 `avatar_url`。没有单独的上传头像接口
- [ ] `PUT /api/app/v1/profile`：`name` 或 `nickname` 均可；GET 两个字段值相同

```json
{
  "name": "塔塔用户",
  "nickname": "塔塔用户",
  "gender": "不愿透露",
  "timezone": "Asia/Shanghai",
  "birth_date": "1990-01-01"
}
```

```json
{ "avatar_url": "/uploads/misc/上一步返回的文件名.png" }
```

- [ ] name 超过 32 字应失败；gender 允许 女性 / 男性 / 其他 / 不愿透露（以及别名 女 / 男）
- [ ] 绑定微信 `POST /api/app/v1/auth/bind-wechat` `{"code":"微信SDK返回的code"}`（未配置应「微信登录未配置」）
- [ ] 绑定苹果 `POST /api/app/v1/auth/bind-apple` `{"identity_token":"苹果identity_token"}`（仅 iOS；未配置应「苹果登录未配置」）
- [ ] 没有绑定手机接口；`GET /profile` 不含 `phone`
- [ ] 绑邮箱：先 `POST /auth/email/code` scene=bind（要带登录令牌），再 `POST /auth/bind-email`

```json
{ "email": "另一个邮箱", "code": "验证码" }
```

- [ ] 身份已被其它账号占用时返回冲突包络，不要直接并账；确认走 `POST /api/app/v1/auth/merge-confirm`
- [ ] 注销 `POST /api/app/v1/auth/cancel`：旧 token 再请求应「账号已注销」；再用该邮箱登录应「该邮箱已注销，不能重复注册」

---

## 10. 额度 / 内购目录

登录。价格与 `quota_grant` 以管理端/种子为准，接口不会编造。

- [ ] `GET /api/app/v1/iap/skus`：有月卡/年卡；非会员不见额度补充包；会员不见年运单买；无牌组
- [ ] `GET /api/app/v1/iap/skus?kind=quota_pack`：会员可见补充包；非会员列表为空
- [ ] `GET /api/app/v1/iap/entitlements`
- [ ] `GET /api/app/v1/iap/config`：恢复购买开关 / channels
- [ ] `GET /api/app/v1/wallet/ledger`：没流水就是空数组
- [ ] `GET /api/app/v1/quota`：display_label=额度，quota_cost 未配则为 null
- [ ] `POST /api/app/v1/iap/orders`：返回 `order_uuid` + `product_id`
- [ ] `POST /api/app/v1/iap/verify`（或 `/iap/apple/purchase`）：带 `order_uuid`；真实验单需沙箱交易号
- [ ] `POST /api/app/v1/iap/verify`：未配置苹果验单时用任意交易号，应「苹果 IAP 未配置」
- [ ] `POST /api/app/v1/iap/alipay/prepay`：返回 `order_str`（需配置支付宝）
- [ ] `POST /api/app/v1/payment/alipay/notify`：合法通知回 `success`

```json
{
  "platform": "app_store",
  "product_id": "unmapped",
  "transaction_id": "txn-demo",
  "receipt": "demo-receipt"
}
```

- [ ] `POST /api/app/v1/iap/restore`：同样必须经 App Store Server API 确认

管理端填好 SKU 的 App Store 商品号，并配置苹果验单后，用真实沙箱交易号验单才能测到入账。

---

## 11. 会员中心

- [ ] `GET /api/app/v1/iap/entitlements`
- [ ] `GET /api/app/v1/iap/skus?kind=month_subscription` 与 year_subscription
- [ ] 月卡：`quota_grant=100`、`is_recommended=false`、benefits **无** `campaign_perk`
- [ ] 年卡：`quota_grant=1500`、`is_recommended=true`；`campaign_perk.copy_status=ready` 且 `body` 非空
- [ ] 年卡 SKU 的 benefits 里追问次数应对 quota_settings.followup_limit（种子 5）
- [ ] 抽牌碰到付费墙时：`POST /api/app/v1/readings/{id}/paywall` `{"action":"resume"}` 或 `"cancel"`
- [ ] 验单接口与额度相同，订阅到期字段看 expires_at；会员 `quota_grant` 入账 `quota_balance`

---

## 12. 兑换码

必须登录。本地若没有启用中的码，这条可以记「无码可测」或去管理端建一条。

- [ ] `POST /api/app/v1/redeem` `{"code":"实际兑换码"}`：SKU 码按商品履约（会员/额度包/年运/牌组）；裸额度码则额度到账
- [ ] 无效码「兑换码无效」；用过「兑换码已使用」；过期「兑换码已过期」
- [ ] `GET /api/app/v1/redeem/records`：列表可空；fields_confirmed=false 是占位，不是失败

---

## 13. 参与活动

列表/详情公开。奖励记录必须登录。没有参与记录接口。

- [ ] `GET /api/app/v1/campaigns`：只返回当前参与活动位；不带 token 也能过
- [ ] `GET /api/app/v1/campaigns/membership_benefit`：可打开时返回详情
- [ ] `GET /api/app/v1/campaigns/rewards`：登录后返回好友邀请、新人体验、额度兑换码

---

## 14. 月度报告

登录。当月有占卜时统计才不是全 0。

- [ ] `GET /api/app/v1/monthly-reports`：探索次数、陪伴天数、寄语（寄语来自当月已完成解读，没有就是空，不编造）
- [ ] `GET /api/app/v1/monthly-reports?month=2026-11`
- [ ] `POST /api/app/v1/monthly-reports/save` `{"month":"2026-11"}`：能保存
- [ ] 再 GET，对应月 saved=true

---

## 15. 年度运势

登录。路径 id 是**年份**，测 2026。

顺序：读卖点 → 解锁 → 资料（出生日期/时间/地点）→ 十二宫 12 张 → 四季 5 张 → 生成。

- [ ] `GET /api/app/v1/yearly-reports/2026`：未解锁 unlocked=false，step 指向卖点
- [ ] `POST /api/app/v1/yearly-reports/2026/unlock`：无年卡时，已定价会提示走内购；未定价「年卡未开通，单独购买价格未配置」
- [ ] 有年卡或解锁成功后再 `PUT /api/app/v1/yearly-reports/2026/profile`

```json
{ "birth_date": "1990-01-01", "birth_time": "08:30", "birth_place": "北京", "gender": "不愿透露" }
```

- [ ] 未解锁就填资料应失败；生日不能是未来；缺出生时间或地点应失败
- [ ] `POST /api/app/v1/yearly-reports/2026/rhythm` `{"mode":"normal"}`：12 张（自我到潜意识）
- [ ] `POST /api/app/v1/yearly-reports/2026/domains` `{"mode":"normal"}`：5 张，春/夏/秋/冬/核心，且分别落在权杖、圣杯、宝剑、星币、大阿尔卡纳
- [ ] 四季仍交 4 张应失败，`message` 为「四季必须提交 5 张牌」
- [ ] 四季春位提交愚者应失败，`error_code` 为 `yearly_cards_pool`
- [ ] `GET /api/app/v1/yearly-reports/2026` 返回 `season_pools`
- [ ] 步序不能跳：没填资料不能抽节奏，没抽节奏不能抽领域
- [ ] `POST /api/app/v1/yearly-reports/2026/generate`：走 interpret 供应商；没绑模型会失败，不编造正文
- [ ] 生成完成后 `GET /api/app/v1/yearly-reports/2026`：`season_cards` 为 5 张；有 `overview_title`、`season_core`、`annual_card`；十二宫有 `palace_keywords`；`letter.paragraphs` 只有一段。不要解析 `report`

---

## 16. 功能心愿单

登录。

- [ ] `POST /api/app/v1/uploads?folder=feedback`（心愿/反馈图都走这个上传）

JSON 示例（1×1 png）：

```json
{
  "filename": "demo.png",
  "content_type": "image/png",
  "content_base64": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
}
```

- [ ] 返回可引用 url（本机形如 /uploads/feedback/...）
- [ ] `GET /uploads/card-default.png`：不用令牌也能读默认牌背
- [ ] `POST /api/app/v1/wishlist`

```json
{ "content": "希望增加更多牌阵", "image_url": "上一步的 url" }
```

- [ ] 超过 500 字应失败

---

## 17. 反馈意见

- [ ] `POST /api/app/v1/feedback`

```json
{
  "category": "内容建议",
  "content": "希望解读更具体一些",
  "email": "你的邮箱"
}
```

- [ ] category 只允许：使用问题 / 内容建议 / 其他
- [ ] 图仍走 `POST /uploads?folder=feedback`

---

## 18. 帮助中心

公开，不带 token 可读。

- [ ] `GET /api/app/v1/help/categories`：两类，使用与占卜、账号与设置，都是 ready
- [ ] `GET /api/app/v1/help/articles?category=reading`
- [ ] `GET /api/app/v1/help/articles?q=抽牌`
- [ ] `GET /api/app/v1/help/articles/how_to_start`：正文已写入，body_status=ready
- [ ] `GET /api/app/v1/help/articles/language_theme`：账号与设置正文 ready

---

## 19. 通知设置

登录。今日/明日抽牌提醒是 App 本地通知，不经服务端推。

- [ ] `GET /api/app/v1/notification-preferences`
- [ ] `PUT /api/app/v1/notification-preferences`

```json
{
  "daily_draw_enabled": true,
  "daily_draw_time": "08:00",
  "messages_enabled": true
}
```

- [ ] `POST /api/app/v1/push/register` `{"cid":"cid-demo","platform":"ios"}`：再打一次应幂等
- [ ] cid 为空，应「缺少推送 CID」
- [ ] `GET /api/app/v1/messages`：能列出广播（库里若有「双十一优惠」「新年活动上线」）
- [ ] `POST /api/app/v1/messages/{id}/read`：再拉列表 unread_count 减少
- [ ] 个推 enabled=false 时只落站内信，不算失败

---

## 20. 我的小组件

无同步接口。内容复用今日一牌。

- [ ] 用登录令牌再打一次 `POST /api/app/v1/daily` `{"target":"today"}`
- [ ] 已抽过则复用，不扣第二次

---

## 21. 语言

无 path。客户端本地保存。

- [ ] 任意已登录接口带 `Accept-Language: zh-Hans`（或 zh-Hant / en / ja / ko）
- [ ] 也可带 `X-Language`，语义相同
- [ ] 不带头时按简体；本轮业务文案多半仍是中文，只要接口不 500 即可

---

## 22. 关于塔塔

版本、分享、检查更新走客户端和静态资源。协议走 `GET /legal`。商店审核用公开页 `GET /agreement/privacy`。联系我们走公开接口，不用登录。

- [ ] `GET /api/app/v1/launch` 返回 `data.launched`；未配置时为 false
- [ ] 管理端 `GET /api/admin/v1/app-launch` 返回 `data.launched` 与 `data.can_write`；要用管理端 token
- [ ] 管理端 `PUT /api/admin/v1/app-launch` 写入 `launched` 后，App `GET /launch` 立即读到新值
- [ ] `GET /api/app/v1/contact` 返回 `data.wechat_qr_url`；未配置时为 null
- [ ] 契约里没有 /about、/version、/share

---

## 23. 时光胶囊

必须登录。次数按账号终身 3 次，对应 3 个信箱位置。会员也不加次、不扣额度。开启日按用户时区日历日，零点换日。

- [ ] 写下问题后 `PUT /api/app/v1/time-letters/draft`：该位置 `mailbox_status=draft`，`status_label=草稿`，返回问题，`remaining` 不变。`continue_action=question`
- [ ] 草稿再带上三张牌和 `draft_step=seal`：`continue_action=seal`，返回牌面，仍不扣次
- [ ] 只选日期、不写问题、不存草稿：三个位置仍是未寄出，`remaining` 不变
- [ ] `POST /api/app/v1/time-letters` 日期为今天或过去：应「请选择明天或之后的日期」
- [ ] `POST /api/app/v1/time-letters` 问题超过 200 字：失败
- [ ] 抽完三张牌后 `POST /api/app/v1/time-letters`，body 含 `slot`、`open_date`、`question`、`cards`，可带 `note`、`stamp`：立刻扣 1 次，返回封存中。此时 `question`、`cards`、`letter` 均为 null。`sealed_date` 为当天寄出日期。`days_left` 为距离开启日的天数。没有 `GET /time-letters/{id}`
- [ ] 提交 body 带 `spread_id`：应「请求字段不正确」
- [ ] `GET /time-letters` 固定返回 3 个 `slots`。已寄出位置 `locked=true`，没有问题和牌面
- [ ] 未到期 `POST .../open`：应「还不能拆开这封信」，响应无问题和来信
- [ ] 把该信 `unlock_at` 改到当前时刻之前后，信箱 `can_open=true` 且仍无内容；`GET /time-letters/summary` 的 `openable_date` 为该开启日，`openable_slot` 为该位置；`POST .../open` 后有问题、三张牌、留言、邮票和 `letter`
- [ ] 再 `POST .../open`：仍返回原文，不重写
- [ ] `POST .../reply` 一次成功。再回一次应「这封信已经回过了」。回信不改变 `remaining`
- [ ] 生成失败（可临时解绑 interpret）：提交仍成功，信箱保持封存中，`remaining` 已减 1。没有详情轮询，也没有 `POST .../seal`。重新绑定后回信箱，服务端继续写完，不重扣、不能重抽
- [ ] 连续提交 3 封后，第 4 次 `POST /time-letters` 失败。已提交信件到期仍可拆
- [ ] `GET /readings` 与 `GET /calendar` 不含这些信件
- [ ] `GET /legal` 隐私政策写明时光胶囊的保存和送模范围
- [ ] `GET /agreement/privacy` 返回可阅读的隐私政策网页，默认简体中文

---

## 测完可记的数据

| 项 | 值 |
| --- | --- |
| device_id |  |
| 登录 token |  |
| user id |  |
| 时间流 spread_id |  |
| 塔罗师 tarotist_id |  |
| 普通占卜 reading_id |  |
| 探索占卜 reading_id |  |
| 今日一牌 reading_id |  |
| 站内信 message_id |  |
