# PRD：活动弹窗、跳转与参与活动

日期 2026-12-11。来源：《活动需求文档》，以及对照现网之后确认的口径。

现网对照：`banners`（后台「首页提示窗」）、`campaigns`（后台「活动」）、`GET /api/app/v1/banners`、`GET /api/app/v1/campaigns`、额度参数里的注册赠送。App 工程不在本仓库。第 4 节的页面由客户端按本稿做，接口和后台在本仓库改。

---

## 1. 结论

活动分成两个位置，一条活动只占一个。

| 类型 | 字段 | 同时几条 | 出现在哪 |
|---|---|---|---|
| 首页提示窗 | `home_popup` | 多条可以同时在 | 首页提示窗。先弹哪条按优先级 |
| 参与活动位 | `participation_slot` | 同一时间只有一条占这个位置 | 「参与活动」页里好友邀请卡下面的那一张。占这个位置的可以换成另一条活动 |

好友邀请不是活动。邀请页已经写好，App 按现有邀请规则展示，不从活动配置里读。后台活动里不配置它，`GET /campaigns` 也不返回它。库里原有的 `friend_invite` 只是旧种子，不再当作一条活动。

首页弹窗就是现在的首页提示窗，只挂 `home_popup` 活动。图用活动图，点击和「查看活动」用同一套跳转。展示方式可以是每次进入都弹，也可以是每天弹指定次数。

跳转类型 `jump_type` 只有两个值：

| 值 | 含义 | 后台填写 | 打开方式 |
|---|---|---|---|
| `web_link` | 跳转链接 | 一个网址，iOS 和 Android 共用 | 在 App 里打开这个网页 |
| `app_page` | App 页面跳转 | iOS 页面名、Android 页面名各一个。两端代码文件名不同，所以分开填 | 打开 App 内对应页面 |

网址必须是带域名的 `http` 或 `https`。页面名不是网址。某一端页面名留空，或链接留空，或打不开，都提示「活动无法打开」。

现网的 `ios_url`、`android_url` 是两个网址，和上面这套不一致，实现时改为 `jump_type` 加对应字段，不再返回这两个网址。

参与活动这一张，未开始、已停用、已结束也继续出现。按钮文案是「活动已结束」，点了只提示。接口不能把这张卡拿掉，只能告诉客户端不要打开。

参与方式、参与条件、奖励、有效期这期要做，是活动详情上的四段文字。不参与能不能打开，也不发放奖励。

新人体验次数就是额度参数里的「注册赠送数量」。奖励记录要把已经发到账的这笔次数算进去。

---

## 2. 已经有的，这次不改

| 能力 | 现网 |
|---|---|
| 活动上已有两个网址字段 | `ios_url`、`android_url`。本次改为跳转类型，不再沿用这两个字段 |
| 提示窗展示方式 | `every_enter` 每次进入都弹。`daily_once` 时再看 `daily_times`，1 到 99，App 按自然日本地计数 |
| 提示窗优先级 | `priority` 越大越靠前。接口按 priority、id 降序 |
| 提示窗时间与启停 | `start_at`、`end_at`、`enabled`。公开接口只返回窗口内且启用的 |
| 注册赠送 | 额度参数：发放间隔、有效天数、赠送数量（默认 1）、牌阵白名单。发到 `registration_gifts` |
| 好友邀请 | `/invites` 的 `reward_amount`（现网为 3）、`invited_count`；`/quota` 的 `invite_count`、`max_invites`（现网上限 5） |
| 邀请奖励记录 | `GET /campaigns/rewards` 只含邀请到账，`kind=friend_invite` |

文档里的「每天弹几次」在 `frequency=daily_once` 时由 `daily_times` 下发，App 按自然日计数。`frequency=every_enter` 时每次进入都弹。服务端不记录展示。

跳转按 `web_link` 和 `app_page` 区分，见第 1 节。

---

## 3. 这次要改的

### 3.1 提示窗挂到活动

新建或编辑提示窗时选择一条 `home_popup` 活动。一条活动同时只挂一个提示窗。`participation_slot` 不能挂到提示窗。邀请不在活动里，也不能被选成提示窗。

挂上之后：

- 弹窗图用该活动的 `image_url`。活动没图时不能保存这条提示窗。后台不再为这条提示窗另传一张图。
- 点击跳转用该活动的 `jump_type` 和对应字段。`target` 不再作为这条提示窗的跳转。
- 展示时间用该活动的 `start_at`、`end_at`。活动某一头没填时间，提示窗那一头不限制。保存时把活动时间写进提示窗现有的 `start_at`、`end_at`，这样现有查询不用改条件。
- 活动停用、未开始、已结束、或 `status=ended` 时，公开接口不返回这条提示窗。

没挂活动的旧提示窗保持原样：自己的图、自己的 `copy`、自己的 `target`、自己的时间窗。

多个提示窗同时可展示时，仍按 `priority`、`id` 降序。App 先展示第一条。

未登录也可以拿到提示窗。点图片和点按钮效果相同：先关弹窗，再按 `jump_type` 跳转。未登录则去登录页，不跳转。链接或页面打不开时提示「活动无法打开」。关闭按钮只关弹窗。

### 3.2 按钮文案按五种语言

语言与接口现有一致：`zh-Hans`、`zh-Hant`、`en`、`ja`、`ko`。

简体必填，写入现有 `copy`，旧客户端不用改。另外保存繁体、英语、日语、韩语。没填的语言回简体。

`GET /api/app/v1/banners` 增加 `button_text`，按本次 `Accept-Language` 或 `X-Language` 选好。`copy` 仍是简体原文。

### 3.3 参与活动位只有一条

`GET /api/app/v1/campaigns` 只返回当前占着参与活动位的那一条，不返回 `home_popup`。没有占位时 `items` 为空。好友邀请卡由 App 自己画，不靠这条接口。

后台可以留下以前用过的活动，但同一时间只能有一条 `placement=participation_slot`。已经有占位时，再把另一条设成参与活动位会提示「参与活动位已有活动」，不会自动替换。要换活动时，先把原来那条改成 `home_popup` 或取消占位，再把新的设为 `participation_slot`。

现网只返回已启用且在时间窗内的活动。占位这一条无论是否可打开都返回。

| 情况 | `entry_label` | `entry_enabled` |
|---|---|---|
| 已启用，`status=ongoing`，在时间窗内 | 查看活动 | true |
| 未开始、已过结束时间、`status=ended`、或已停用 | 活动已结束 | false |

角标：运营填了就用填写的。没填且不可打开时用「已结束」。

`entry_enabled=false` 时按钮仍然可以点。App 点了只提示「活动已结束」，不打开页面。可打开时未登录去登录页；已登录按 `jump_type` 打开网页或 App 页面。

App 看到的活动卡只有这一条。会员体验这类写死页用 `app_page`，页面名和 App 约定。换一条活动时可以改成 `web_link`，或改成另一个 App 页面。

### 3.4 四段展示文案

加在活动上，详情接口返回。都可空，空为 null。每段最长 200 字。

| 字段 | 页面上 |
|---|---|
| `participation_method` | 参与方式 |
| `participation_condition` | 参与条件 |
| `reward_text` | 奖励 |
| `validity_text` | 有效期 |

不改变 `entry_enabled`，不发次数、会员或兑换码。

第三张截图的会员体验页保持现在的写死结构（奖励档位、参与步骤、参考示例），不靠这四段拼出来。四段文案给活动详情接口，供还没写死的活动使用。

### 3.5 奖励记录补两类次数

`GET /campaigns/rewards` 仍要登录。按时间倒序，最多 100 条。原有邀请记录字段不变。

| kind | 来源 | 何时出现 | amount |
|---|---|---|---|
| `friend_invite` | `invite_rewards` | 现有邀请到账 | 该行次数 |
| `newbie` | `registration_gifts` | `granted_at` 有值，且 `reward_blocked` 为假 | `total`，即发放时用的注册赠送数量 |
| `campaign` | `redeem_redemptions` 联 `redeem_codes` | 兑换码 `kind=quota` | 兑换码的次数 |

还没发放、或 `reward_blocked` 的注册赠送不出现。会员、牌组、年运兑换不出现。新人引导那一次免费解读不另记。

第二张截图「已获得 X 次解读奖励」只加 `friend_invite`。奖励记录页展示全部三类。

---

## 4. App 页面（本仓库不改界面）

| 截图 | 页面 | 数据 |
|---|---|---|
| 第一张「我的」 | 「更多服务」里的「参与活动」，下方固定「参与活动，领取会员」 | 不读接口 |
| 第二张 | 标题「参与活动」。顶部「一起参与，收获一点惊喜」「发现属于你的活动福利」。好友邀请卡固定。下面只有一张活动卡。底部「我的活动」只留「奖励记录」 | 好友卡用 `/invites` 和 `/quota`。活动卡只用 `/campaigns` 的那一条。「已获得 X 次」只加好友邀请 |
| 第三张 | 从会员体验卡点进来的写死详情 | 不由四段文案生成 |

「参与记录」入口和 `GET /campaigns/participations` 都去掉。奖励记录仍用 `GET /campaigns/rewards`。

好友邀请页继续用现有接口。每人奖励没有有效数字时显示 3 次。有效期 1 年、邀请说明、扣减顺序是本地文案。人数或上限未知时不显示「已邀请 X/Y 人」。额度接口成功但没有上限、且已有有效人数时，上限按 5 人。分享文案在次数有效时写「成功绑定后，双方各得 X 次解读」，否则写「成功绑定后，双方均可获得邀请奖励」。

---

## 5. 后台

提示窗页：

- 增加活动选择。选中后展示该活动的图和跳转配置，不可在这里改图、改跳转。
- 文案拆成五种语言，简体必填。
- 展示方式可以选每次进入，或每天按次数（1 到 99）。优先级、启停保留。
- 挂了活动之后，开始和结束时间只读，跟活动走。

活动页：

- 类型只有 `home_popup`（首页提示窗）和 `participation_slot`（参与活动位）。没有邀请这个类型。
- 参与活动位已有一条时，不能再把第二条设成 `participation_slot`。
- 跳转类型：`web_link` 填一个共用网址；`app_page` 填 iOS 页面名和 Android 页面名。切换类型时，另一类的值清空再保存。
- 增加参与方式、参与条件、奖励、有效期。说明只展示。

额度参数页的注册赠送不改。

---

## 6. 接口

### `GET /api/app/v1/banners`

挂了活动的提示窗增加：

| 字段 | 含义 |
|---|---|
| `campaign_id` | 活动编码。旧数据为 null |
| `button_text` | 按请求语言选好的按钮文案 |
| `jump_type` | `web_link` 或 `app_page` |
| `web_url` | `web_link` 的共用网址。另一种类型时为 null |
| `ios_page` | `app_page` 的 iOS 页面名。另一种类型或留空时为 null |
| `android_page` | `app_page` 的 Android 页面名。另一种类型或留空时为 null |
| `image_url` | 活动图。挂了活动时不再用提示窗自己的图 |

活动不可展示时，这条不返回。旧提示窗字段保持 `id`、`copy`、`start_at`、`end_at`、`priority`、`target`、`enabled`、`image_url`、`daily_times`。

### `GET /api/app/v1/campaigns`

只返回当前 `participation_slot` 那一条，带 `placement=participation_slot`。没有占位时 `items` 为空。可打开与不可打开的差别只在 `entry_label`、`entry_enabled`。跳转字段为 `jump_type`、`web_url`、`ios_page`、`android_page`。

### `GET /api/app/v1/campaigns/{id}`

可打开时才返回详情，否则仍是「活动不存在」。增加第 3.4 节四个字段。

### `GET /api/app/v1/campaigns/rewards`

按第 3.5 节合并。新记录同样有 `id`、`kind`、`title`、`amount`、`unit`、`amount_label`、`created_at`。`newbie` 的标题是「新人体验」。`campaign` 的标题用兑换码权益名，没有则用「活动奖励」。

### 后台

`POST/PUT /api/admin/v1/banners` 增加 `campaign_id`，以及 `button_zh_hant`、`button_en`、`button_ja`、`button_ko`。`copy` 仍是简体。

挂活动时校验：

| 情况 | 提示 |
|---|---|
| 活动不存在 | 活动不存在 |
| 活动已有另一条提示窗 | 该活动已有提示窗 |
| 选中的不是 `home_popup` | 请选择首页提示窗活动 |
| `jump_type` 不是 `web_link` 或 `app_page` | 跳转类型不正确 |
| `web_link` 的网址不是 http(s) 或超长 | 跳转链接不正确 |
| `app_page` 的页面名含不允许的字符或超长 | 页面名不正确 |
| 已有参与活动位又把另一条设为 `participation_slot` | 参与活动位已有活动 |
| 活动没有图 | 请先上传活动图 |
| 简体文案为空 | 文案必填 |
| 任一段展示文案超过 200 字 | 文案过长 |

活动保存增加四个文案字段，校验同上。

OpenAPI 与上述字段同时改。

---

## 7. 验收

1. 提示窗选中某活动后，App 拿到的图是活动图，`jump_type` 与活动一致。活动停用或窗外时，这条提示窗不返回。`web_link` 只返回 `web_url`；`app_page` 只返回两个页面名。
2. 没挂活动的旧提示窗仍按原图、原文案、原 `target` 返回。
3. 英语请求下 `button_text` 为英语；英语没填则为简体。`copy` 仍是简体。
4. 活动列表最多一条，且 `placement=participation_slot`。未开始、已结束、已停用时仍返回这一条，`entry_enabled=false`，入口文案是「活动已结束」。进行中且在窗口内的是「查看活动」。已有占位时，不能把第二条再设为 `participation_slot`。`home_popup` 不出现在这个列表里。
5. 四段文案留空时详情对应字段为 null。改文案不影响能不能打开。
6. 已发放的注册赠送、次数类兑换、邀请到账都出现在奖励记录。未发放的注册赠送和会员类兑换不出现。
7. 展示方式可以是每次进入，或每天 1 到 99 次。`web_link` 拒绝非 http(s) 网址。`app_page` 拒绝写成网址的页面名。接口不再返回 `ios_url`、`android_url`。
