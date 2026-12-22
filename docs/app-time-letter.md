# 时光来信：给 App 的接入说明

首页新模块。用户写一封给未来自己的信：选到期日、写心事、抽牌、提交。没提交就不保存。提交后就算用了 1 次。到期前看不到心事、牌面和来信。到期后先回顾，再拆信。

这不是普通占卜。不要走 `POST /readings`，不要把信件放进历史或日历，也不要扣 `GET /quota` 里的每日免费或会员额度。

文末另附 App 是否已经上线：`GET /api/app/v1/launch`。这条公开，不需要登录。

机器可读契约见 [openapi-app.yaml](./openapi-app.yaml) 的「时光来信」和「关于塔塔」。产品规则见 [design/prd-time-letter-2026-12-22.md](./design/prd-time-letter-2026-12-22.md)。

服务地址默认 `http://127.0.0.1:8080`。时光来信路径都要登录，Header 带 `Authorization: Bearer <accessToken>`。未登录是 HTTP 401，「未登录或令牌无效」。`GET /launch` 不用带 token。

---

## 1. 先记住这几条

- 必须登录。没有游客流程。
- 每个账号终身 3 次。会员也是 3 次。剩余次数看本模块接口，不看 `GET /quota`。
- 服务端不存草稿。选日期、写心事、选阵、抽牌都在客户端本地完成。中途离开，什么都不留，也不扣次。
- 抽完牌，一次 `POST /time-letters` 提交。提交成功立刻扣 1 次。生成失败也算这一次，可重试生成，不能重抽。
- 已提交的信可以有多封。到期后一直可拆，没有阅读截止日。
- 已提交的信不能删。
- 到期日按服务端业务日，与今日一牌同一天界。最早明天。今天和过去不能选。不设 7 天或 1 年上限。
- 心事最多 200 字。空内容不能继续。不要走普通占卜的问题检测。
- 只用常规抽牌。不能选灵数。洗牌、抽牌仍由客户端做，服务端只校验并固定牌面。
- 到期触达只做 App 内提示。不要接本地通知、推送、短信、邮件。

---

## 2. 页面怎么走

```
首页入口
  GET /time-letters/summary
选择未来日期          客户端本地保存
写心事                客户端本地保存
选牌阵
  GET /time-letters/spread-choices?heart=...
  更多牌阵仍用 GET /spreads
客户端洗牌、抽牌      客户端本地保存
提交
  POST /time-letters  { open_date, heart, spread_id, cards }
  轮询 GET /time-letters/{id}   直到 SEALED 或 FAILED_RETRYABLE
等待到期
  列表 / 详情都看不到心事、牌面、来信
到期当天及之后
  GET /time-letters/{id}        回顾：有心事和牌面，没有 letter
  POST /time-letters/{id}/open  {}
  再 GET 详情                   阅读来信，之后可反复看
```

中途离开：本地清掉即可。服务端没有草稿可找回。

---

## 3. 首页

`GET /api/app/v1/time-letters/summary`

```json
{
  "remaining": 2,
  "total": 3,
  "can_create": true,
  "openable_count": 0,
  "business_date": "2026-12-22",
  "min_open_date": "2026-12-23"
}
```

| 字段 | App 怎么用 |
|---|---|
| `remaining` | 展示「还可写 n 次」。0 到 3 |
| `can_create` | 为 false 时，不能开新信。仍可进列表看已有信件 |
| `openable_count` | 大于 0 时提示「可拆开」 |
| `business_date` | 当天业务日 |
| `min_open_date` | 日期选择器最早可选这一天 |

未登录点入口，先去登录。

`remaining=0` 时，入口展示次数已用完。已提交信件到期后仍可回顾和阅读。

---

## 4. 列表

`GET /api/app/v1/time-letters`

查询：

- `limit`：默认 20，上限 100
- `before_id`：上一页最后一条 `id`
- `bucket`：可选 `waiting` / `openable` / `opened`。不传则返回全部已提交信件，按 `id` 降序

三个分组对应界面：

| `bucket` | 界面 | 条件 |
|---|---|---|
| `waiting` | 等待中 | 生成中、生成失败，或已封存但业务日还没到到期日 |
| `openable` | 可拆开 | 已封存，业务日已到或已过到期日 |
| `opened` | 已读 | 已拆信 |

等待中的列表项只有这些字段：`id`、`status`、`bucket`、`status_label`、`open_date`、`sealed_date`、`heart_preview=null`、`letter_title=null`、`can_open=false`、`locked=true`。

不要在等待中列表展示心事、牌名、缩略图。服务端也不会给。

可拆开、已读可以展示 `heart_preview`。已读还可以展示 `letter_title`。列表永远不给来信正文。

`status_label` 已按语言头本地化：等待中、可拆开、已读；生成中、失败时会给「生成中」「失败可重试」。

---

## 5. 详情和按钮

`GET /api/app/v1/time-letters/{id}`

用返回的布尔字段决定按钮，不要自己猜状态。

| 字段 | 为 true 时 |
|---|---|
| `can_seal` | 显示重试生成。`CARDS_FIXED` 或 `FAILED_RETRYABLE` |
| `can_review` | 进入回顾页。已到期且已封存，或已拆 |
| `can_open` | 显示拆信。已到期且尚未拆 |
| `locked` | 等待中。只展示未拆信封和到期日 |
| `can_abandon` | 固定为 false。没有放弃接口 |

字段什么时候有值：

| 阶段 | `heart` | 牌阵 / `cards` | `letter` |
|---|---|---|---|
| 生成中 / 失败 | `null` | `null` | `null` |
| 等待中 | `null` | `null`，牌阵名也不给 | `null` |
| 到期未拆 | 有 | 有 | `null` |
| 已拆 | 有 | 有 | 有 |

提交后立刻进入等待中锁定。抽完牌、提交前，牌面只在客户端本地展示。

等待中详情仍可能带 `deck_code`、`deck_back_url`，这是卡背，不是牌面。

`heart_max_runes` 固定 200。`remaining` 是当前剩余次数，提交成功后可直接刷新。

别人的信：`code=1`，「信件不存在」。

---

## 6. 写一封

日期、心事、牌阵、牌面都先放在客户端。服务端只在最后提交时落库。

### 6.1 选日期

用 `summary.business_date` / `min_open_date`，不要用手机本地随便改日界。今天或过去不要让用户选。

### 6.2 写心事

去掉首尾空白后 1 到 200 字。空内容不能进入选阵。

### 6.3 推荐牌阵

`GET /api/app/v1/time-letters/spread-choices?heart=心事原文`

必须带 `heart`。返回 `spreads`、`deck`、`deck_back_url`。没有 `draw_modes`。

推荐结果与普通占卜本地匹配相同：通常两套，其中一套 `recommended=true`。不调模型，也不做问题检测。

用户可以确认推荐，也可以进「更多牌阵」。更多牌阵继续用现网 `GET /api/app/v1/spreads`，只选普通、已启用、非探索主题阵。

没写心事：`code=1`，「请先写下心事」。超过 200 字：「心事超过 200 字」。

### 6.4 抽牌

客户端按该阵张数常规抽牌。这一步用户能看见自己刚抽的牌。牌面先留在本地。

### 6.5 提交

`POST /api/app/v1/time-letters`

```json
{
  "open_date": "2026-12-23",
  "heart": "想把此刻的不安留给以后的自己",
  "spread_id": 295,
  "cards": [
    { "position": 1, "position_name": "过去", "name": "愚者", "orientation": "upright" },
    { "position": 2, "position_name": "现在", "name": "魔术师", "orientation": "reversed" },
    { "position": 3, "position_name": "未来", "name": "女祭司", "orientation": "upright" }
  ]
}
```

张数必须等于牌阵张数，牌名必须在牌库，正逆位只能是 `upright` 或 `reversed`，同一张牌不能出现两次。多传 `draw_mode` 会「请求字段不正确」。

成功后：

- 立刻扣 1 次，`remaining` 减 1
- 服务端开始生成来信
- `data.status` 一般是 `GENERATING`，`letter` 为 `null`
- 详情进入等待中，`heart`、`cards`、`letter` 都是 `null`

不要把这次返回当成已经写完来信。然后轮询：

`GET /api/app/v1/time-letters/{id}`

| `data.status` | 怎么做 |
|---|---|
| `GENERATING` / `CARDS_FIXED` | 继续查。不要展示来信 |
| `SEALED` | 停。进入等待中或可拆开 |
| `FAILED_RETRYABLE` | 停。展示 `fail_reason`。用户再点，发 `POST /time-letters/{id}/seal` |

离开页面就停。回到页面先 `GET` 一次，还在生成就继续。

今天或过去：`code=1`，「请选择未来的日期」。
次数用完：`code=1`，「时光来信次数已用完」。

同一账号可以连续提交多封，上限是剩余次数。

---

## 7. 生成失败后重试

`POST /api/app/v1/time-letters/{id}/seal`

```json
{}
```

只用于生成失败或尚未开始生成时重试。不扣第二次。不能换牌。

`code=0` 只表示再次开始写来信。继续轮询详情。

已封存再 `POST /seal`，返回当前详情，不重扣。

---

## 8. 到期回顾和拆信

到期判断用详情里的 `business_date` 和 `open_date`。到期日当天就可以拆。

到期后第一次打开：

1. `GET /time-letters/{id}`。这时 `can_review=true`，有心事和牌面，`letter=null`。先画回顾页：封存日、到期日、心事、牌阵、牌面。
2. 用户确认后再 `POST /time-letters/{id}/open`，body `{}`。
3. 返回详情里带 `letter`：

```json
{
  "title": "写给未来的你",
  "paragraphs": ["第一段", "第二段"],
  "sign": "塔塔"
}
```

拆信不调模型。已拆后再 `POST /open` 或再 `GET`，返回原文，不重写。

未到期就拆：`code=1`，「还不能拆开这封信」。`data` 为 `null`，不会带来信、心事、牌面。

回顾没有单独接口。

---

## 9. 常见错误

业务失败一般是 HTTP 200、`code=1`，把 `message` 显示给用户。

| 情况 | 典型 `message` |
|---|---|
| 未登录 | HTTP 401，未登录或令牌无效 |
| 日期不是未来 | 请选择未来的日期 |
| 没写心事 | 请先写下心事 |
| 心事超过 200 字 | 心事超过 200 字 |
| 次数用完还要提交 | 时光来信次数已用完 |
| 请求多了未知字段，例如 `draw_mode` | 请求字段不正确 |
| 牌数、牌名、正逆位不对 | 牌数须等于牌阵张数 / 牌面不正确 / 正逆位不正确 / 牌面不能重复 |
| 未到期拆信 | 还不能拆开这封信 |
| 未绑定解读模型 | 未绑定供应商。详情会变成可重试，次数已经扣过 |

`error_code` 可能为 `unauthorized`、`time_letter_not_found`、`time_letter_quota_exhausted`、`time_letter_not_due`。没有码时只看 `message`。

---

## 10. 不要做的事

- 不要调用 `POST /readings`、解读、追问来实现这封信。
- 不要把时光来信插进 `GET /readings` 或日历。
- 不要从 `GET /quota` 读剩余次数。
- 不要在服务端找草稿。没提交就当没写过。
- 不要在到期前用本地缓存把已提交信件的心事、牌面、来信再展示出来。以详情接口返回为准。
- 不要做提前拆信、删除已提交信件、灵数抽牌、问题检测改写心事。
- 不要在到期后重新生成来信。
- 不要在生成失败后让用户重抽。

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

`launched` 只表示运营上线开关，和时光来信次数、登录态无关。
