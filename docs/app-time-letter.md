# 时光胶囊：给 App 的接入说明

首页新模块，设计名「时光胶囊 / 来自未来的信」。用户选开启日、写一个问题、抽三张牌、可选留言和邮票，寄给未来的自己。中途离开要把草稿存到服务端，不扣次。提交后就算用了 1 次。开启日前看不到已寄出信件的问题、牌面和来信。开启日零点后拆信，再给过去的自己回信一次。

这不是普通占卜。不要走 `POST /readings`，不要选牌阵，不要把信件放进历史或日历，也不要扣 `GET /quota` 里的每日免费或会员额度。

文末另附 App 是否已经上线：`GET /api/app/v1/launch`。这条公开，不需要登录。

机器可读契约见 [openapi-app.yaml](./openapi-app.yaml) 的「时光胶囊」和「关于塔塔」。现行接口以本文和 OpenAPI 为准。

服务地址默认 `http://127.0.0.1:8080`。时光胶囊路径都要登录，Header 带 `Authorization: Bearer <accessToken>`。未登录是 HTTP 401，「未登录或令牌无效」。`GET /launch` 不用带 token。

---

## 1. 先记住这几条

- 必须登录。没有游客流程。
- 每个账号终身 3 次，对应信箱 3 个位置。会员也是 3 次。剩余次数看本模块接口，不看 `GET /quota`。
- 写下问题后，中途离开要 `PUT /time-letters/draft` 存到服务端。草稿不扣次。信箱该位置显示「草稿」。
- 抽完三张牌，一次 `POST /time-letters` 提交。提交成功立刻扣 1 次，信件进入封存中。来信由服务端后台写完。App 不要轮询，不能重抽。
- 寄出后不能改、不能撤回、不能提前拆。
- 开启日按用户时区的日历日，零点换日。最早明天。今天和过去不能选。7 天、30 天、半年、1 年这些快捷选项由客户端算日期，服务端只校验「明天或之后」。
- 问题最多 200 字。空内容不能继续。超过 60 字时，客户端提示「试着只保留最想问的那一句」，服务端仍接受。不要走普通占卜的问题检测。
- 固定三张牌，牌位是：此刻的你、尚未发现的力量、未来想对你说的话。不要传 `spread_id`。
- 留言选填，最多 200 字。邮票 0 到 3，分别是信鸽、钥匙、白玫瑰、水晶。不传邮票时按 0。
- 抽完牌后的「给此刻的你」提示、保存来信为文本，都是客户端本地能力，没有对应接口。
- 拆信后可以回信一次。回信不占寄信次数，保存后不能改。
- 到期触达只做 App 内提示。不要接本地通知、推送、短信、邮件。

---

## 2. 页面怎么走

```
首页 / 我的信件
  GET /time-letters/summary
  GET /time-letters
选择开启日期
写一个问题
  离开时 PUT /time-letters/draft
客户端洗牌、切牌、抽三张牌
看牌面和「给此刻的你」  客户端本地展示，不调接口
  离开时再 PUT /time-letters/draft，带上 cards 和 draft_step
留言与邮票
  离开时 PUT /time-letters/draft，draft_step=seal
确认寄出
  POST /time-letters  { slot, open_date, question, note, stamp, cards }
  成功后直接进入已寄出，再回信箱看封存中
等待开启
  GET /time-letters 或 summary。看不到问题、牌面、来信
开启日当天及之后
  POST /time-letters/{id}/open  {}
  阅读来信、三张牌、留言
  POST /time-letters/{id}/reply { reply }
  之后用 GET /time-letters 回看已拆信件
```

中途离开：先把当前进度存成草稿。回到信箱后，用该位置返回的问题、日期、牌面继续写。

---

## 3. 首页和信箱

`GET /api/app/v1/time-letters/summary`

```json
{
  "remaining": 2,
  "total": 3,
  "can_create": true,
  "openable_count": 0,
  "openable_date": null,
  "openable_slot": null,
  "calendar_date": "2026-12-23",
  "business_date": "2026-12-23",
  "min_open_date": "2026-12-24",
  "slots": [
    { "slot": 1, "empty": false, "id": 12, "mailbox_status": "locked", "status_label": "封存中", "open_date": "2026-12-30", "sealed_date": "2026-12-23", "days_left": 7, "can_open": false, "locked": true },
    { "slot": 2, "empty": false, "id": 13, "mailbox_status": "draft", "status_label": "草稿", "open_date": "2026-12-30", "continue_action": "question", "question": "明天就要去新公司了，我该怎么面对那份不安？" },
    { "slot": 3, "empty": true, "id": null, "mailbox_status": "empty", "status_label": "未寄出" }
  ],
  "positions": [
    { "position": 1, "name": "此刻的你" },
    { "position": 2, "name": "尚未发现的力量" },
    { "position": 3, "name": "未来想对你说的话" }
  ],
  "stamps": [
    { "stamp": 0, "name": "信鸽" },
    { "stamp": 1, "name": "钥匙" },
    { "stamp": 2, "name": "白玫瑰" },
    { "stamp": 3, "name": "水晶" }
  ]
}
```

| 字段 | App 怎么用 |
|---|---|
| `remaining` | 展示还可以寄几封。0 到 3 |
| `can_create` | 为 false 时，不能开新信。仍可进信箱看已有信件 |
| `openable_count` | 大于 0 时提示可拆信 |
| `openable_date` | 首页卡片上的日期。有可拆信时用这一天，例如 12月22日 |
| `openable_slot` | 首页可拆信所在位置。没有可拆信时为 null |
| `calendar_date` | 当天日历日。不要用今日一牌的 08:00 日界 |
| `business_date` | 与 `calendar_date` 相同 |
| `min_open_date` | 日期选择器最早可选这一天 |
| `slots` | 固定 3 格 |
| `slots[].sealed_date` | 寄出日期。提交成功当天就有，不要等来信写完 |
| `slots[].days_left` | 距离开启日还剩几天。等待页用它显示「距离拆信还有 N 天」或「明天就能拆信了」。到期为 0 |
| `positions` | 固定三张牌的牌位 |
| `stamps` | 四枚邮票 |

未登录点入口，先去登录。

`remaining=0` 时，入口展示次数已用完。已寄出信件到期后仍可拆信和回信。

`GET /api/app/v1/time-letters` 返回同样的 `slots`，以及已寄出的 `items`。信箱页用 `slots` 即可。已拆位置会带问题、三张牌、留言、邮票、来信和回信，供回看。

信箱状态：

| `mailbox_status` | 界面 |
|---|---|
| `empty` | 未寄出 |
| `draft` | 草稿 |
| `locked` | 封存中 |
| `ready` | 可拆信 |
| `read` | 待回信 |
| `replied` | 已回信 |

寄出后就是封存中。不要展示生成中或失败，也不要做重试按钮。

草稿位置会返回问题、开启日，抽过牌还会返回牌面。按钮看 `continue_action`：

| `continue_action` | 按钮 |
|---|---|
| `question` | 继续提问 |
| `draw` | 继续抽牌 |
| `cards` | 查看牌面 |
| `seal` | 继续封存 |

草稿提示文案可用「你的问题已暂存，尚未寄出」。

已寄出且尚未拆信时，不要展示问题、牌名、留言。服务端也不会给。

---

## 4. 信箱按钮和回看

没有 `GET /time-letters/{id}`。信箱用 `slots` 的布尔字段决定按钮，不要自己猜状态。

| 字段 | 为 true 时 |
|---|---|
| `can_open` | 显示拆信。已到期且尚未拆 |
| `can_reply` | 已拆且还没回信 |
| `locked` | 尚未拆信。只展示未拆信封和开启日 |

字段什么时候有值：

| 阶段 | `question` / `note` / `stamp` / `cards` | `letter` | `reply` |
|---|---|---|---|
| 封存中 / 到期未拆 | 不返回 | 不返回 | 不返回 |
| 已拆未回 | 有 | 有 | `null` |
| 已回信 | 有 | 有 | 有 |

到期未拆时 `can_open=true`，但内容仍锁定。先拆信，再画回顾页。

别人的信：`code=1`，「信件不存在」。

---

## 5. 寄一封

日期、问题、牌面、留言、邮票在寄出前用草稿接口保存。真正寄出仍走提交接口。

### 5.1 选日期

用 `summary.calendar_date` / `min_open_date`。今天或过去不要让用户选。错误文案：「请选择明天或之后的日期」。

快捷项 7 天、30 天、半年、1 年，以及自定义日期，都由客户端算出 `open_date`。

### 5.2 写问题

去掉首尾空白后不能为空。空内容：「请先写下问题」。超过 200 字：「问题超过 200 字」。超过 60 字只在客户端提示，仍可继续。

### 5.3 抽牌

不要调选阵接口。客户端常规洗牌、切牌，抽出 3 张不重复的牌。这一步用户能看见自己刚抽的牌。牌面先留在本地。

牌位按抽出顺序固定为：

1. 此刻的你
2. 尚未发现的力量
3. 未来想对你说的话

### 5.4 留言和邮票

留言可空。邮票从 `summary.stamps` 选一枚。

### 5.5 保存草稿

`PUT /api/app/v1/time-letters/draft`

```json
{
  "slot": 2,
  "open_date": "2026-12-30",
  "question": "明天就要去新公司了，我该怎么面对那份不安？",
  "note": "",
  "stamp": 0,
  "draft_step": "question"
}
```

写下问题后就可以存。`open_date` 必须是明天或之后。问题去空白后不能为空，最多 200 字。`cards` 可不传；传了就必须正好 3 张。不传 `cards` 时，保留该位置已存的牌。`draft_step` 为 `question`、`draw`、`cards`、`seal`。`cards` 或 `seal` 必须已有三张牌。

保存草稿不扣次，`remaining` 不变。同一位置再次保存会覆盖。已寄出的位置不能再存草稿。

成功后返回该位置的草稿，信箱显示「草稿」。

### 5.6 提交

`POST /api/app/v1/time-letters`

```json
{
  "slot": 1,
  "open_date": "2026-12-30",
  "question": "明天就要去新公司了，我该怎么面对那份不安？",
  "note": "希望拆信的时候，我已经有了一家喜欢的午餐店。",
  "stamp": 2,
  "cards": [
    { "position": 1, "name": "圣杯侍从", "orientation": "upright" },
    { "position": 2, "name": "星币九", "orientation": "upright" },
    { "position": 3, "name": "权杖六", "orientation": "reversed" }
  ]
}
```

`slot` 必须是当前空着的 1 到 3。必须正好 3 张，牌名必须在牌库，正逆位只能是 `upright` 或 `reversed`，同一张牌不能出现两次。服务端会改写 `position` 和 `position_name`。多传 `spread_id`、`heart`、`draw_mode` 会「请求字段不正确」。

成功后：

- 立刻扣 1 次，`remaining` 减 1
- 返回这封信的封存状态，`mailbox_status=locked`，`status_label=封存中`
- `sealed_date` 就是寄出日期，提交成功当天就有
- `days_left` 是距离开启日还剩几天
- 问题、牌面、来信都是 `null`
- App 直接进入「已寄出」，不要轮询

来信由服务端后台写完。用户不用等。

今天或过去：`code=1`，「请选择明天或之后的日期」。
次数用完：`code=1`，「寄信次数已用完」。
位置已被占用：`code=1`，「这个位置已经寄出」。
该位置若已有草稿，提交会把这封草稿寄出，不会另开一封。

---

## 6. 来信生成

提交后服务端自己写来信。App 不轮询，也不调详情接口。

没有失败重试接口。用户回到信箱时，服务端会继续写未完成的来信。信箱仍显示封存中或可拆信。不要给用户失败页，也不要让用户重抽。

---

## 7. 到期拆信和回看

开启判断用信箱里的 `open_date`，以及 summary 的 `calendar_date`。开启日当天零点后就可以拆。不能提前拆。

到期后：

1. 用户点拆信，`POST /time-letters/{id}/open`，body `{}`。
2. 返回详情里带问题、三张牌、留言、邮票和 `letter`：

```json
{
  "title": "亲爱的我",
  "paragraphs": ["第一段", "第二段"],
  "sign": "未来的我"
}
```

拆信时如果来信还没写完，由服务端写好再揭开。App 不用轮询。已拆后再 `POST /open`，或再拉 `GET /time-letters`，返回原文，不重写。

未到期就拆：`code=1`，「还不能拆开这封信」。`data` 为 `null`，不会带来信、问题、牌面。

回顾没有单独接口。保存来信为文本由客户端完成。

---

## 8. 回信

`POST /api/app/v1/time-letters/{id}/reply`

```json
{
  "reply": "我找到了一家小面馆。"
}
```

必须已经拆信。去掉首尾空白后不能为空。每封只能回一次，不扣寄信次数。保存后不能改。

未拆就回：`code=1`，「请先拆开这封信」。
已经回过：`code=1`，「这封信已经回过了」。

---

## 9. 常见错误

业务失败一般是 HTTP 200、`code=1`，把 `message` 显示给用户。

| 情况 | 典型 `message` |
|---|---|
| 未登录 | HTTP 401，未登录或令牌无效 |
| 日期不是明天或之后 | 请选择明天或之后的日期 |
| 没写问题 | 请先写下问题 |
| 问题超过 200 字 | 问题超过 200 字 |
| 留言超过 200 字 | 留言超过 200 字 |
| 次数用完还要提交或存草稿 | 寄信次数已用完 |
| 位置已被占用 | 这个位置已经寄出 |
| 草稿步骤要牌但还没交牌 | 请交上抽好的牌 |
| 请求多了未知字段，例如 `spread_id` | 请求字段不正确 |
| 牌数不是 3 张 | 牌数须等于三张 |
| 牌名、正逆位不对 | 牌面不正确 / 正逆位不正确 / 牌面不能重复 |
| 未到期拆信 | 还不能拆开这封信 |
| 未拆就回信 | 请先拆开这封信 |
| 重复回信 | 这封信已经回过了 |
| 未绑定解读模型 | 提交仍成功并扣次。信箱保持封存中，服务端稍后继续写 |

`error_code` 可能为 `unauthorized`、`time_letter_not_found`、`time_letter_quota_exhausted`、`time_letter_not_due`。没有码时只看 `message`。

---

## 10. 不要做的事

- 不要调用 `POST /readings`、解读、追问、选阵来实现这封信。
- 不要把时光胶囊插进 `GET /readings` 或日历。
- 不要从 `GET /quota` 读剩余次数。
- 不要只把草稿留在本地。写下问题后离开，要存到服务端。
- 不要在拆信前用本地缓存把已寄出信件的问题、牌面、来信再展示出来。以信箱和拆信返回为准。草稿位置可以展示尚未寄出的问题和牌面。
- 不要调用已撤掉的 `GET /time-letters/{id}`，也不要轮询生成状态。
- 不要做提前拆信、删除已寄出信件、改已寄出内容、灵数抽牌、问题检测改写问题。
- 不要在到期后重新生成来信。
- 不要做失败重试页，也不要调用已撤掉的 `POST /time-letters/{id}/seal`。
- 不要让同一封信回第二次。

---

## 11. App 是否已经上线

`GET /api/app/v1/launch`

公开，不需要登录，也不要带 App token。启动或进首页前读一次即可。

```json
{
  "code": 0,
  "message": "",
  "data": {
    "launched": false
  }
}
```

| 字段 | App 怎么用 |
|---|---|
| `launched` | `true` 表示已经上线。未配置、或管理端写成 false 时，这里是 `false` |

开关由管理端写入。App 只读这一条，不要调管理端 `GET/PUT /api/admin/v1/app-launch`。管理端改完后，再 `GET /launch` 会立刻读到新值。

`launched` 只表示运营上线开关，和时光胶囊次数、登录态无关。
