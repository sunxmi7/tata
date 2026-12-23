# 时光来信：独立资源、状态机与 App 契约

日期 2026-12-22。对照 [prd-time-letter-2026-12-22.md](./prd-time-letter-2026-12-22.md)。App 工程不在本仓库。

路径已在 `server/internal/tata/routes.go` 注册，并写入 `docs/openapi-app.yaml` 和 `docs/openapi.yaml`。现网规定：OpenAPI 只收录已注册接口。

信件不进入 `readings`，不出现在 `GET /readings`、日历、普通解读和追问里。

2026-12-22 晚间改简单：服务端不存草稿。抽完牌一次提交，提交即扣次。

2026-12-23：现行接口已按设计图和流程 HTML V10 改过。去掉选阵，改为三格信箱、固定三张牌、留言邮票、日历日零点拆信和一次回信。App 以 [../app-time-letter.md](../app-time-letter.md) 和 OpenAPI 为准。本稿保留为历史快照。

---

## 1. 结论

新增独立资源 `time_letters`。全部接口必须登录。包络、鉴权、语言头、拒绝未知字段，沿用现网 App 约定。

| 方法 | 路径 | 作用 |
|---|---|---|
| `GET` | `/api/app/v1/time-letters/summary` | 首页：剩余次数、可否新建、可拆开封数、业务日 |
| `GET` | `/api/app/v1/time-letters/spread-choices` | 按心事推荐牌阵。查询参数 `heart` |
| `GET` | `/api/app/v1/time-letters` | 列表。游标分页。可按界面分组过滤 |
| `POST` | `/api/app/v1/time-letters` | 抽完牌一次提交。保存信件、立刻扣 1 次、开始生成来信 |
| `GET` | `/api/app/v1/time-letters/{id}` | 详情。按状态和到期日锁定字段 |
| `POST` | `/api/app/v1/time-letters/{id}/seal` | 生成失败后重试。不再扣次 |
| `POST` | `/api/app/v1/time-letters/{id}/open` | 到期后拆信。只揭示已生成的来信，不调模型 |

`GET /spreads` 继续作为「更多牌阵」目录，不新开牌阵接口。`GET /quota` 不增加时光来信字段。

没有创建草稿、改草稿、放弃、单独选阵、单独落牌接口。日期、心事、牌阵、牌面在提交前只留在客户端。

---

## 2. 资源

表名 `time_letters`。不要复用 `readings`。

| 字段 | 说明 |
|---|---|
| `id` | 信件 id |
| `user_id` | 必填。无游客行 |
| `status` | 见第 3 节 |
| `open_date` | 到期日，`YYYY-MM-DD` |
| `sealed_date` | 生成成功时的业务日。未成功为空 |
| `heart` | 心事原文 |
| `spread_id` / `spread_name` | 已选牌阵 |
| `cards` | 固定牌面 JSON |
| `deck_code` | 抽牌时牌组。缺省与现网相同 |
| `letter_title` | 来信标题。未生成为空 |
| `letter_paragraphs` | 来信分段 JSON。未生成为空 |
| `letter_sign` | 署名。未生成为空 |
| `letter_lang` | 受理生成时的 App 语言 |
| `fail_reason` | 生成失败原因。成功为空 |
| `quota_consumed` | 提交成功即为 true |
| `opened_at` | 拆信时间。未拆为空 |
| `created_at` / `updated_at` | 时间戳 |
| `abandoned_at` | 保留列。新流程不写 |

次数不另开可加减的余额表：已扣次封数 = `quota_consumed=true` 的行数，剩余 = `3 - 已扣次封数`。提交与扣次同一事务写入，避免并发超扣。

列表和详情只返回 `abandoned_at IS NULL AND quota_consumed=true` 的行。

`ai_jobs` 增加可空 `time_letter_id`。`kind` 新增 `time_letter`。不要把信件 id 写入 `reading_id`。

已提交行不提供删除接口。

---

## 3. 状态机

```
客户端本地：选日期、写心事、选阵、抽牌
  -- POST /time-letters --> CARDS_FIXED，quota_consumed=true
  -- 开始生成 --> GENERATING

GENERATING
  -- 成功 --> SEALED
  -- 失败 --> FAILED_RETRYABLE

FAILED_RETRYABLE / CARDS_FIXED
  -- POST seal --> GENERATING
  -- 不可改牌

SEALED
  -- 业务日 < open_date --> 等待中，锁定
  -- 业务日 >= open_date --> 可拆开，详情给心事和牌面，不给来信
  -- POST open --> OPENED

OPENED
  -- GET 详情 --> 心事、牌面、来信都给
  -- 再次 POST open --> 返回已拆结果，不重写
```

`POST /time-letters` 必须带未来 `open_date`、1 到 200 字心事、普通牌阵、合法牌面。提交成功即扣次。

`POST /seal` 接受 `CARDS_FIXED`、`FAILED_RETRYABLE` 或进行中的 `GENERATING`。`GENERATING` 时再次提交，并到同一任务，不打两次模型。`SEALED` / `OPENED` 再提交，返回当前详情，不重扣。

`POST /open` 只接受已到期的 `SEALED`，或已经 `OPENED`。未到期返回业务错误，不揭示内容。

到期日、今天、明天，一律用该用户时区下的业务日，算法与现网 `userCycle` 相同。`open_date` 必须严格晚于当天业务日。不设最晚日期。

---

## 4. 锁定

服务端裁剪，不靠客户端藏字段。到期前即使改包重放，也不能拿到正文。

| 界面 | `heart` | `cards` / 牌阵 | `letter` |
|---|---|---|---|
| 生成中 / 失败 / 等待中 | `null` | `null`。牌阵名也不给 | `null` |
| 可拆开未拆 | 给 | 给 | `null` |
| 已读 | 给 | 给 | 给 |

列表项：

- 等待中：只给 `id`、`status`、`bucket`、`open_date`、`sealed_date`。不给心事、牌名、缩略图、来信。
- 可拆开、已读：可给心事摘要。已读可给来信标题。列表永不给来信正文。

`GET /readings`、`GET /calendar` 不加时光来信。

---

## 5. 接口

以下路径均须 `Authorization: Bearer <accessToken>`。未登录或令牌无效：HTTP 401，「未登录或令牌无效」，`error_code=unauthorized`。JSON 拒绝未知字段：「请求字段不正确」。别人的信件：「信件不存在」。业务失败 HTTP 200、`code=1`。

`error_code`：

| error_code | 何时 |
|---|---|
| `time_letter_not_found` | 无此信、非本人 |
| `time_letter_quota_exhausted` | 无剩余次数且要提交新信 |
| `time_letter_not_due` | 未到期拆信 |

`message` 用中文，随语言头本地化。未归类前 `error_code` 可先空字符串，与现网增量归类方式相同。

### 5.1 `GET /api/app/v1/time-letters/summary`

首页用。

```json
{
  "remaining": 2,
  "total": 3,
  "can_create": true,
  "openable_count": 1,
  "business_date": "2026-12-22",
  "min_open_date": "2026-12-23"
}
```

- `remaining`：0 到 3。
- `can_create`：剩余大于 0。
- `openable_count`：已到期且未拆的封数。
- `min_open_date`：明天的业务日。

### 5.2 `GET /api/app/v1/time-letters/spread-choices`

查询参数 `heart`，去空白后 1 到 200 字。

匹配输入用心事原文，算法与现网普通占卜本地匹配相同：基础解读 + 多维解读各至多一套，全页一条 `recommended=true`。不调模型。不做问题检测。

响应给 `spreads`、`deck`、`deck_back_url`。不给 `draw_modes`。本期不能选灵数。

### 5.3 `GET /api/app/v1/time-letters`

查询：

- `limit`：默认 20，上限 100。
- `before_id`：游标，与占卜列表相同。
- `bucket`：可选。`waiting` / `openable` / `opened`。不传则全部已提交信件，按 `id` 降序。

`bucket` 由状态和业务日计算，不入库。

响应与 `ReadingPage` 同形：`items`、`has_more`、`next_cursor`、`limit`。

`items[]` 最少字段：

| 字段 | 说明 |
|---|---|
| `id` | 信件 id |
| `status` | 库内状态 |
| `bucket` | `waiting` / `openable` / `opened` |
| `status_label` | 等待中、可拆开、已读。生成中、失败可另给细文案 |
| `open_date` | 到期日 |
| `sealed_date` | 未生成成功为 `null` |
| `heart_preview` | 按第 4 节裁剪。锁定时 `null` |
| `can_open` | 已到期且未拆为 true |
| `locked` | 等待中为 true |

### 5.4 `POST /api/app/v1/time-letters`

```json
{
  "open_date": "2026-12-23",
  "heart": "想把此刻的不安留给以后的自己",
  "spread_id": 1,
  "cards": [
    { "position": 1, "position_name": "过去", "name": "愚者", "orientation": "upright" },
    { "position": 2, "position_name": "现在", "name": "魔术师", "orientation": "reversed" },
    { "position": 3, "position_name": "未来", "name": "女祭司", "orientation": "upright" }
  ]
}
```

- 剩余大于 0：保存信件，立刻扣 1 次，开始生成，返回详情。
- 剩余 0：不创建，`code=1`。
- `open_date` 不是未来业务日：`code=1`，「请选择未来的日期」。
- 心事空或超过 200 字：失败。
- 牌阵须为普通目录已启用阵。
- 牌面校验与现网落牌相同。

不接受 `draw_mode`。

### 5.5 `GET /api/app/v1/time-letters/{id}`

详情。字段按第 4 节锁定。

建议字段：

| 字段 | 说明 |
|---|---|
| `id` / `status` / `bucket` / `status_label` | 同列表 |
| `open_date` / `sealed_date` / `business_date` | 日期 |
| `locked` / `can_review` / `can_open` / `can_seal` / `can_abandon` | 客户端按钮。`can_abandon` 固定 false |
| `heart` | 锁定时 `null` |
| `heart_max_runes` | 固定 200 |
| `spread_id` / `spread_name` / `positions` | 锁定时 `null` |
| `cards` | 与现网落牌相同。锁定时 `null` |
| `deck_code` / `deck_back_url` | 抽牌用。等待中可只给卡背，不给牌面 |
| `letter` | `{ title, paragraphs, sign }`。未拆或未生成时 `null` |
| `fail_reason` | 失败时给。成功 `null` |
| `remaining` | 当前剩余次数，便于提交后刷新 |

`can_review`：已到期且状态为 `SEALED` 或 `OPENED`。
`can_open`：已到期且状态为 `SEALED`。
`can_seal`：`CARDS_FIXED` 或 `FAILED_RETRYABLE`。
`can_abandon`：固定 false。

生成中：`status=GENERATING`。客户端轮询本接口，直到 `SEALED` 或 `FAILED_RETRYABLE`。离开页面停止轮询。回来先 `GET` 一次。

### 5.6 `POST /api/app/v1/time-letters/{id}/seal`

生成失败或尚未开始生成时重试。请求体空对象 `{}`。不再扣次。不能换牌。

受理成功立刻返回生成中详情。不在本次 `POST` 里等全文。

来信结构：

```json
{
  "title": "写给未来的你",
  "paragraphs": ["第一段", "第二段"],
  "sign": "塔塔"
}
```

`title` 可用固定文案。`paragraphs` 不固定段数。`sign` 固定「塔塔」。不要复用年运署名 `TATA · 年份`。

### 5.7 `POST /api/app/v1/time-letters/{id}/open`

已到期的 `SEALED`：写入 `OPENED` 和 `opened_at`，详情返回 `letter`。

已是 `OPENED`：返回当前详情，不改来信。

未到期：`code=1`，「还不能拆开这封信」。响应不带来信、心事、牌面。

请求体空对象 `{}`。不调模型。

回顾不单独开接口。到期后 `GET` 详情即回顾：有心事和牌面，无来信。客户端先画回顾页，用户确认后再 `POST /open`。

---

## 6. 推荐调用顺序

```
GET  /time-letters/summary
     客户端选未来日期、写心事
GET  /time-letters/spread-choices?heart=...
     客户端洗牌、抽牌
POST /time-letters                  { open_date, heart, spread_id, cards }
GET  /time-letters/{id}             轮询到 SEALED 或 FAILED_RETRYABLE
     失败则 POST /time-letters/{id}/seal 再轮询
     ……等待到期……
GET  /time-letters/summary          openable_count > 0
GET  /time-letters/{id}             回顾：心事 + 牌面
POST /time-letters/{id}/open        读信
GET  /time-letters/{id}             再次阅读
```

中途离开：客户端丢掉本地内容。服务端没有草稿。

---

## 7. 生成任务

- 新 `ai_jobs.kind=time_letter`，带 `time_letter_id`。
- 提示词单独写，不套普通占卜整篇报告格式。材料：心事、封存日、到期日、牌阵、牌位、牌面、正逆位、目标语言。
- 不送其他信件，不送 `readings` 历史。
- 用量写入 `ai_usages`，`reading_id` 为空，能按用户和任务查到。
- 失败可重试。成功后的来信不因用户再次打开而重跑。
- 不提供 SSE。App 现网生成主路径是异步受理加轮询。

---

## 8. 已改的现网文件

- `server/internal/tata/routes.go` 注册第 1 节路径。
- `store.go` 建表、索引、`ai_jobs.time_letter_id`。
- `docs/openapi-app.yaml`、`docs/openapi.yaml` 按已实现接口补契约。
- `docs/README.md` 更新路由条数。
- 隐私政策五语补时光来信。
- `docs/app-module-test.md` 补手工测试。
- i18n 补状态和错误文案。

管理端本期不加信件正文查询。

---

## 9. 契约验收

- [ ] 未登录调用第 1 节任一路径，HTTP 401。
- [ ] `POST /time-letters` 选今天或过去，失败。
- [ ] 剩余 0，不能再提交。
- [ ] 心事超过 200 字，提交失败。
- [ ] `spread-choices` 在无心事时失败。
- [ ] 提交请求带 `draw_mode` 被拒绝。
- [ ] 提交成功后 `remaining` 减 1，同一 `GET` 的 `cards`、`heart`、`letter` 均为 `null`。
- [ ] 生成失败 `remaining` 不退，再次 `seal` 不换牌、不重扣。
- [ ] 未到期 `POST /open` 失败，且错误响应无正文。
- [ ] 到期当天 `GET` 有心事和牌面、无 `letter`；`open` 后有 `letter`。
- [ ] 列表 `bucket=waiting` 的项无 `heart_preview`。
- [ ] `GET /readings` 与 `GET /calendar` 不含这些信件。
- [ ] `GET /quota` 字段与现网一致，不出现时光来信次数。
- [ ] 没提交时列表为空，次数不变。
