# App 对接：生成改为异步受理

日期 2026-12-01。给 App 端。服务端设计见 [design/prd-async-generation-2026-12-01.md](./design/prd-async-generation-2026-12-01.md)。

这几条 JSON 接口不再等到模型写完才返回。`POST` 成功只表示已经受理。App 用原来的详情接口轮询。没有新的任务 id，也没有 `/jobs` 接口。

旧包如果把 `POST` 的响应当成全文，会停在「生成中」。必须和会轮询的 App 一起上。

---

## 1. 怎么判断要不要轮询

所有接口 HTTP 状态仍是 200。看包络里的 `code`。

成功：

```json
{ "code": 0, "message": "", "data": { } }
```

`code` 为 0，并且下面第 3 节的状态是生成中，才开始轮询。

失败、未登录、字段不对、额度不够，都是：

```json
{ "code": 1, "message": "给人看的说明", "data": null, "error_code": "" }
```

额度拦截的 `data` 不是 null，里面有 `paywall`、`reading_id`、`generated: false`。这也是失败。

`code` 不是 0 时不要轮询。把 `message` 直接展示给用户。

请求都带：

```http
Authorization: Bearer <accessToken>
Content-Type: application/json
```

轮询间隔由 App 自己定。离开页面就停。再进页面先 `GET` 一次，还在生成中再继续轮询。

生成中的正文是片段，界面上可以先显示。完成后用同一次 `GET` 里的全文换掉片段。

---

## 2. 用哪个 id 轮询

没有单独的任务 id。用下面这个 id。

| 用户操作 | 请求 | 轮询用的 id 从哪来 | 轮询请求 | 停在什么状态 |
|---|---|---|---|---|
| 解读 | `POST /api/app/v1/readings/{id}/interpret` | 路径里的占卜 id，响应 `data.id` 是同一个 | `GET /api/app/v1/readings/{id}` | `status` 为 `COMPLETED` 或 `FAILED_RETRYABLE` |
| 今日一牌、明日运势 | `POST /api/app/v1/daily` | 响应 `data.id` | `GET /api/app/v1/readings/{id}` | 同上 |
| 年度运势生成 | `POST /api/app/v1/yearly-reports/{年份}/generate` | 路径里的年份，例如 `2026` | `GET /api/app/v1/yearly-reports/{年份}` | `report_status` 为 `ready` 或 `failed` |
| 延续追问 | `POST /api/app/v1/readings/{id}/followups` | 路径里的占卜 id，响应 `data.reading_id` 是同一个 | `GET /api/app/v1/readings/{id}` | 本轮不再有 `pending=true` 且 `style=body` 的类型三 |

`continuation=false` 的追问是新建一条占卜，不调模型，不要轮询。见第 6 节。

---

## 3. 解读

牌已经抽好后请求。路径 id 就是这条占卜。

```http
POST /api/app/v1/readings/123/interpret
```

```json
{ "spread_id": 1, "cards": [ ] }
```

牌已经落库时，body 可以是 `{}`。

`code` 为 0 时，`data` 和 `GET /readings/123` 同形。刚受理时：

- `status` 是 `INTERPRETING`
- `stage` 是 `interpreting`
- `continue` 仍是 `interpret`
- `interpretation` 还没写出来时为空或 null；已经写出一段就带这段
- `messages` 里已有片段时，会出现类型三：`kind=interpretation`，`style=body`。这段是片段，不是最终全文
- `vendor_name`、`model_name` 在受理时就会有

然后轮询：

```http
GET /api/app/v1/readings/123
```

| `status` | `stage` | App |
|---|---|---|
| `INTERPRETING` | `interpreting` | 继续轮询。`interpretation` 和类型三可以先显示 |
| `COMPLETED` | `completed` | 停止。用这次的 `interpretation` 和类型三换掉片段 |
| `FAILED_RETRYABLE` | `failed_retryable` | 停止。展示失败，允许再点一次生成 |

失败后再点，还是 `POST /readings/123/interpret`。不新扣费，不改牌。

已经 `COMPLETED` 时再 `POST`，直接返回全文，不重新生成，不新扣费。

未登录、牌还没固定、额度不够、牌张数不对：`code` 为 1，不要轮询。

---

## 4. 今日一牌和明日运势

```http
POST /api/app/v1/daily
```

```json
{
  "target": "today",
  "cards": [
    { "name": "女皇", "orientation": "reversed", "position": 1, "position_name": "今日" }
  ]
}
```

`target` 省略或 `today` 是今日。`tomorrow` 是明日运势。`cards` 可以不传，由服务端抽一张。

`code` 为 0 时，`data` 就是这条日运记录，不是对话包络。

- 轮询 id 用 `data.id`
- 刚受理时 `data.status` 是 `INTERPRETING`
- 之后 `GET /api/app/v1/readings/{data.id}`，停止条件和第 3 节相同

同一天再抽一次，不会重新生成。响应是 `code` 为 1，`message` 含「当日今日一牌名额已占用」或「该日已有结果，不重复扣额度」。已有记录在 `data.reading` 里。若 `data.reading.status` 仍是 `INTERPRETING`，用 `data.reading.id` 继续轮询；若已是 `COMPLETED`，直接展示，不要再轮询。

---

## 5. 年度运势

路径里的 id 是年份，不是占卜 id。

先登录。未登录时查询、填资料、抽牌、生成都返回 `code` 为 1，`message` 为「登录后才能查看」，不要轮询。

登录后看当年是否解锁。`GET /api/app/v1/yearly-reports/2026`：

- 有未过期会员（月卡或年卡）：这一年会被记成已解锁，`unlocked` 为 true，`step` 离开 `locked`
- 不是会员，但这一年已经单独购买解锁：也可以继续
- 都没有：`step` 为 `locked`。再填资料、抽牌或生成会返回「年卡未开通，请通过内购单独解锁」

解锁之后按 `step` 走，这些步骤不调模型，按原接口一次返回即可：

| `step` | App 下一步 |
|---|---|
| `locked` | 去解锁，不要生成 |
| `profile` | `PUT /yearly-reports/2026/profile`，出生日期、时间、地点必填 |
| `rhythm` | `POST /yearly-reports/2026/rhythm`，十二宫 12 张 |
| `domains` | `POST /yearly-reports/2026/domains`，四季 5 张（春权杖、夏圣杯、秋宝剑、冬星币、核心大阿尔卡纳） |
| `generate` | 可以生成 |
| `generating` | 正在生成，轮询 |
| `ready` | 已完成 |

生成：

```http
POST /api/app/v1/yearly-reports/2026/generate
```

body 为 `{}`。

`code` 为 0 且 `data.report_status` 为 `generating` 时开始轮询：

```http
GET /api/app/v1/yearly-reports/2026
```

| `report_status` | App |
|---|---|
| `generating` | 继续。这时还没有 `readings`、`letter`，不要把 `report` 当正文画 |
| `ready` | 停止。用 `theme_title`、`overview_title`、`theme_body`、`letter` 和牌上的 `readings`，不要解析 `report` |
| `failed` | 停止。展示失败后允许再点生成，还是同一个 `POST .../generate`，不新扣费 |
| `pending` | 还没开始生成，不要把它当成生成中 |

会员点生成会扣一次额度。已经单独解锁的非会员不再扣这次额度。资料、十二宫或四季没齐时，`code` 为 1，例如「请先填写基本信息」，不要轮询。

已经 `ready` 时再 `POST .../generate`，直接返回已生成报告，不重新生成。

---

## 6. 追问

```http
POST /api/app/v1/readings/123/followups
Idempotency-Key: <本轮客户端生成的唯一键>
```

延续原问题，会调模型：

```json
{ "text": "再看清楚一点", "continuation": true }
```

`code` 为 0 时，`data` 仍是现在的追问包络：`reading_id`、`messages`、`has_more`、`quota_outcome`、`entitlement`、`charged`。这时助手全文还没有。

`messages` 里，用户句后面有一条类型三：

```json
{
  "kind": "interpretation",
  "from": "server",
  "style": "body",
  "text": "",
  "pending": true,
  "turn_id": 1
}
```

`text` 可以是空，也可以是已经写出的片段。`pending` 为 true 表示还在生成。

然后轮询：

```http
GET /api/app/v1/readings/123
```

只看本轮 `turn_id` 那一条：

| 看到什么 | App |
|---|---|
| `style=body` 且 `pending=true` | 继续轮询。`text` 是片段 |
| `style=body`，有 `turn_id`，没有 `pending` | 停止。这是正式回答，最多四条 |
| `style=error`，`pending=false`，`text` 为「生成失败，可重试，未重新扣额度」 | 停止。展示这句。再点仍走 `POST .../followups`，不新扣费 |

补抽入口 `redraw` 要等正式回答落库后才出现。受理响应里没有补抽按钮是正常的。

`Idempotency-Key` 继续要带。同一个键在生成中返回当前进度，不会把半截结果冻成最终回放。完成后同一个键返回完成结果。

不延续、另开新占卜：

```json
{ "text": "这是另一件全新的事", "continuation": false }
```

`code` 为 0 且 `data.new_reading` 为 true。新占卜在 `data.reading`。这次不调模型，不要轮询。后面的选牌和解读走第 3 节。

未登录、不是会员、解读还没完成、超过追问次数、额度不够：`code` 为 1，不要轮询。

---

## 7. 付费墙恢复

额度不够时，`POST` 的 `code` 为 1，`data.generated` 为 false，`data.paywall` 为 true。不要轮询。

用户付完后恢复：

```http
POST /api/app/v1/readings/{id}/paywall
```

```json
{ "action": "resume" }
```

`code` 为 0 时看 `data.resumed_tasks`。某一项的 `generated` 为 true，只表示对应任务已经启动，不表示正文写完。用该项的 `reading_id` 按动作轮询：

| `resume_action` | 接着看 |
|---|---|
| `interpret`、`daily_draw` | `GET /readings/{reading_id}`，规则同第 3 节 |
| `followup` | `GET /readings/{reading_id}`，规则同第 6 节 |

`generated` 为 false 时不要进入生成轮询。

---

## 8. 卡住和重试

`GET` 只读，不会把停掉的任务重新跑起来。

生成中看 `updated_at`。超过「供应商超时 + 15 秒」仍没有新的 `updated_at`，视为卡住。供应商超时缺省 30 秒，所以大约 45 秒没有更新就可以提示失败。

用户再点一次时，走原来的 `POST`（解读、日运、年运生成或追问）。服务端会重新拉起，不新扣费。

也可以等接口自己变成失败状态再提示：

- 占卜：`status=FAILED_RETRYABLE`
- 年运：`report_status=failed`
- 追问：第 6 节那句失败文案

---

## 9. 当前 App 不走流式

现在的 App 没有调用 SSE。解读、日运、年运、延续追问都走上面的 JSON 地址，所以这四条都要轮询。不要改去接流式接口。

服务端仍留着这些流式地址，当前版本不用：

- `POST /api/app/v1/readings/{id}/interpret/stream`
- `POST /api/app/v1/readings/{id}/followups/stream`
- `POST /api/app/v1/daily/stream`
- `POST /api/app/v1/yearly-reports/{年份}/generate/stream`

同一条 JSON 地址如果带上 `Accept: text/event-stream` 或 `?stream=1`，会变成 SSE，不再是受理后立刻返回。现有请求不要加这些头。
