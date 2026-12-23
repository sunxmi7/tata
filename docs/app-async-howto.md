# App 怎么改生成接口

以前这四条 `POST` 会等到正文写完才返回。现在 `POST` 成功只表示开始写了。正文靠后面的 `GET` 拿。

请求地址和请求体都不变。没有新接口。查的也是原来的详情。

四条都按下面 4 步做。

1. 照旧发 `POST`。
2. 看 `code`。
   - 不是 `0`：把 `message` 显示给用户，结束。不要再查。
   - 是 `0`：正文还没写完，进入下一步。
3. 轮询 `GET`。隔多久查一次由 App 自己定。地址写在每条下面。
4. 状态变成完成或失败就停。

离开页面就停。回到页面先 `GET` 一次，还在写就继续。

`code` 不是 `0` 的情况包括额度不足、未登录、牌没齐、年运资料没填完。这些和以前一样，直接显示 `message`。

---

## 解读

发：

`POST /api/app/v1/readings/123/interpret`

`123` 就是这条占卜的 id。查也用它。

`code` 为 `0` 时，`data.status` 是 `INTERPRETING`。`data.interpretation` 这时是空的，或者只有写出来的一段。

然后轮询：

`GET /api/app/v1/readings/123`

| `data.status` | 怎么做 |
|---|---|
| `INTERPRETING` | 继续查。`interpretation` 有字就先显示 |
| `COMPLETED` | 停。用这次的 `interpretation` 作为全文 |
| `FAILED_RETRYABLE` | 停。提示失败。用户再点，再发上面同一个 `POST` |

## 今日一牌、明日运势

发：

`POST /api/app/v1/daily`

`code` 为 `0` 时，记录在 `data` 里。占卜 id 是 `data.id`。这时 `data.status` 是 `INTERPRETING`。

然后轮询：

`GET /api/app/v1/readings/{data.id}`

停止方式与解读相同：`COMPLETED` 停并显示 `interpretation`，`FAILED_RETRYABLE` 停并允许再点一次。

## 年度运势

登录、解锁、填资料、抽十二宫、抽四季，这些还是一次请求一次结果，不要轮询。

只有用户点生成之后才查。

发：

`POST /api/app/v1/yearly-reports/2026/generate`

这里的 `2026` 是年份，不是占卜 id。查也用这个年份。

`code` 为 `0` 时，`data.report_status` 是 `generating`。`data.report` 这时是空的，或者只有写出来的一段。

然后轮询：

`GET /api/app/v1/yearly-reports/2026`

| `data.report_status` | 怎么做 |
|---|---|
| `generating` | 继续查。这时还没有完整报告字段 |
| `ready` | 停。用 `theme_title`、`overview_title`、`theme_body`、`letter` 和牌上的 `readings`，不要解析 `report` |
| `failed` | 停。提示失败。用户再点，再发上面同一个 `POST` |

## 追问

用户选择延续原问题时才查。请求体：

```json
{ "text": "用户输入的话", "continuation": true }
```

`Idempotency-Key` 照旧带上。

发：

`POST /api/app/v1/readings/123/followups`

`code` 为 `0` 时，助手全文还没有。`data.messages` 里，用户那句话后面有一条：

```json
{
  "style": "body",
  "pending": true,
  "turn_id": 1,
  "text": ""
}
```

`turn_id` 是这一轮的编号。`text` 可能是空的，也可能是已经写出的一段。

然后轮询：

`GET /api/app/v1/readings/123`

只看 `messages` 里 `turn_id` 等于这一轮的消息。

| 这一轮的消息 | 怎么做 |
|---|---|
| 有一条 `style` 为 `body`，并且 `pending` 为 `true` | 继续查。`text` 有字就先显示 |
| `style` 为 `body`，并且没有 `pending` | 停。这就是正式回复 |
| `style` 为 `error`，`text` 为「生成失败，可重试，未重新扣额度」 | 停。提示这句。用户再点，再发上面同一个 `POST` |

`continuation` 为 `false` 表示另开一条占卜。这次不生成，返回里 `new_reading` 为 `true`。不要轮询，按原来的新建流程走。

补抽按钮在正式回复写完之后才出现。刚 `POST` 成功时没有按钮，是正常的。

---

不要把 `POST` 返回的正文当成最终答案。现在它经常是空的。接口这时仍是成功，`code` 为 `0`，页面不会收到一个错误。
