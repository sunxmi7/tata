# PRD：App 生成改为异步受理

日期 2026-12-01。分支 `async-generation`。对照 `server/internal/tata` 的解读、追问、今日一牌、年运生成。

本期把「调用模型的 JSON 接口」从等到全文再返回，改成受理后立刻返回。App 用现有详情接口看进度。不新开任务资源，不改模型供应商，不改 SSE。

上线必须和会轮询的 App 同一版。旧包把这几条 `POST` 的响应当成全文，会停在生成中。

---

## 1. 结论

模型调用已经在后台任务里跑（`ai_jobs` + 进程内任务）。非流式接口仍 `run.wait`，请求挂到模型结束。手机网络和反代超时后，用户看到失败，库里却常常已是生成中或已完成。

本期只改「谁在等」：

| 接口 | 受理后立刻返回 | App 之后看 |
|---|---|---|
| `POST /api/app/v1/readings/{id}/interpret` | 当前占卜，`status=INTERPRETING` | `GET /api/app/v1/readings/{id}` |
| `POST /api/app/v1/daily` | 当前日运记录，`status=INTERPRETING` | 同上，用返回的 `id` |
| `POST /api/app/v1/yearly-reports/{id}/generate` | 当前年运，`report_status=generating` | `GET /api/app/v1/yearly-reports/{id}` |
| `POST /api/app/v1/readings/{id}/followups`（`continuation=true`） | 当前对话，本轮可见「生成中」 | `GET /api/app/v1/readings/{id}` |

HTTP 仍是 200、`code=0`。完成与否看状态字段，不改成 202。

额度、登录、牌面、解锁这些门槛仍在写响应之前判断。不够额度时仍是现在的付费墙 JSON，不启动任务。

---

## 2. 现网

- 解读：`POST .../interpret` 扣完额度后 `generate` → `ensureInterpretJob` → `run.wait`。成功体与 `GET /readings/{id}` 同形，`status=COMPLETED`，`messages` 里已有类型三正文。
- 今日一牌：`POST /daily` 同样等到 `generate` 结束，返回日运记录。
- 年运：`POST .../generate` 等到 `ensureYearlyJob` 结束，返回 `report_status=ready` 的报告。
- 追问：先落用户句、扣额度，再 `ensureFollowupJob` → `run.wait`。助手气泡整段写完才插入 `reading_messages`。生成中的文本只在 `ai_jobs.partial_text`，详情接口读不到。
- 同一条记录并到同一个内存任务，不会打两次模型。任务用 `context.Background()`，客户端断开后仍写库。解读正文约每 200ms 写入 `readings.interpretation`；年运写入 `yearly_reports.report`。
- `Accept: text/event-stream` 或 `?stream=1` 会切到 SSE。事件仍是 `delta` / `done` / `error`。
- 付费墙恢复里，解读和日运会调用 `generate` 并等到结束；追问恢复直接调用 `answerFollowup`，没进任务。
- 管理端 `POST /api/admin/v1/readings/{id}/retry` 也走 `generate`，会挂到结束。
- 新人体验在拉档案时可能顺手 `generate`，结果被丢掉，但请求仍会等到模型结束。

状态机不用新造：

- 占卜：`CARDS_FIXED` → `INTERPRETING` → `COMPLETED` 或 `FAILED_RETRYABLE`。`stage=interpreting` / `completed` / `failed_retryable` 已有。
- 年运：`report_status` 为 `pending` / `generating` / `ready` / `failed`。

---

## 3. 目标行为

### 3.1 解读与今日一牌

`POST .../interpret` 与 `POST /daily` 在门槛通过、任务启动后立刻返回，不等模型。

返回时：

- `status` 为 `INTERPRETING`。已完成的再次请求仍直接给 `COMPLETED`，不重新生成、不新扣费。
- `interpretation` 有已写出的片段就带上，还没有则为空。
- 解读接口的 `messages` 与现在的 `GET` 相同：已有片段时出现类型三（`kind=interpretation`，`style=body`）。
- `continue` 在生成中仍是 `interpret`。

App 用 `GET /readings/{id}` 轮询。`stage=interpreting` 继续等；`completed` 收全文；`failed_retryable` 展示失败，允许再点一次生成。

今日一牌返回体仍是日运记录，不是对话包络。记录里的 `id` 就是轮询用的占卜 id。同一业务日已完成时，仍按现在的规则复用，不重新生成。

### 3.2 年运

`POST .../generate` 在资料、十二宫、四季、解锁、扣次都通过后立刻返回。

- 刚启动：`report_status=generating`。`report` 有片段就带上。
- 已经 `ready`：仍直接返回全文，不重新生成。
- App 轮询 `GET /yearly-reports/{id}`，直到 `ready` 或 `failed`。

### 3.3 追问

`continuation=false` 仍是新建占卜，不调模型，行为不变。

`continuation=true` 的门槛不变：类型、已完成解读、牌面、登录、会员、轮次上限、额度。额度不够仍是付费墙，不启动任务。

通过后立刻返回现在的追问包络（`reading_id`、`messages`、`has_more`、`quota_outcome`、`entitlement`、`charged`）。此时助手全文还没有。`messages` 里必须能看出本轮正在生成，不能只有用户句。

详情补这一段，不新开接口：

- 本轮已有用户句、还没有助手句，且对应 `ai_jobs`（`kind=followup`，同一 `reading_id` + `followup_turn`）状态为 `running`：在该用户句后追加一条类型三。`text` 为 `partial_text`，可为空。增加 `pending=true`、`turn_id`。
- 任务 `failed`：同一位置给失败说明，文案沿用「生成失败，可重试，未重新扣额度」。`pending=false`。不插入伪造的正式气泡。
- 任务成功并已写入助手句：只显示落库的气泡（最多四条），不再追加 `pending` 条。

`redraw` 仍等回答落库后再出现。受理响应里没有补抽入口不算失败。

再次 `POST` 同一轮（额度已扣、助手句还没有）不新扣费、不新开模型调用，返回当前进度。

### 3.4 其它会等到模型结束的入口

这些不是 App 画解读的接口，但现在会把请求挂住。本期改成只启动任务：

| 入口 | 本期 |
|---|---|
| 付费墙恢复，动作为解读或日运 | 启动任务后返回。`status` 表示进度。`generated=true` 只表示已经启动，不表示写完。 |
| 付费墙恢复，动作为追问 | 改走追问任务，不再直接 `answerFollowup` 等到结束。 |
| 管理端重试 | 立刻返回当前记录。后台看详情状态。失败重试仍不改牌、不新扣费。 |
| 拉档案时顺手解读新人体验 | 只启动，档案接口不等模型。 |

`POST /readings/{id}/workflow` 的 `rewrite` 仍是当场调用模型，没有可轮询的结果。App 正式路径不靠它拿解读。本期不改。`workflow` 里的 `interpret` / `tarotist` 与正式解读同一条任务，启动后立刻返回，步骤输出可以仍空，空输出不代表失败。

---

## 4. 扣费、幂等、重复请求

正式受理时扣费，规则与现在相同。生成失败不退、不新扣，原任务可再点。

生成中又打到同一条：

- 解读、日运、年运：并到已有任务，返回当前快照。
- 追问：同一 `turn` 并到已有任务。

追问的 `Idempotency-Key` 继续要。受理时不能把「生成中」的 JSON 写成最终回放。同一个 key 在任务未完成时返回当前进度，完成后返回完成结果。

---

## 5. 失败与进程重启

模型失败、未绑定供应商：占卜进入 `FAILED_RETRYABLE`，年运进入 `failed`，追问按第 3.3 节给出失败句。不新扣费。

任务在本进程内存里。进程重启后，库里的 `INTERPRETING`、`generating`、`ai_jobs.status=running` 不会自己继续跑。本期不加持久队列。

恢复规则：

- `GET` 只读，不负责重新启动。
- 生成中的 `updated_at` 超过「供应商超时 + 15 秒」仍无新写入，下次 `POST` 原接口重新拉起，不新扣费。供应商超时缺省 30 秒，因此僵死大约 45 秒后可被重新拉起。
- App 轮询到 `failed_retryable` / `failed`，或 `updated_at` 已超过上述时间仍停在生成中：展示失败，让用户再点一次。再点走原来的 `POST`。

---

## 6. App 配合

这个仓库没有客户端。只改服务端时，线上旧包会把受理响应当成最终正文。

App 改这些调用：

1. 解读、日运、年运、延续追问：`POST` 成功只表示已受理。
2. 按第 1 节的 `GET` 轮询，间隔 1 秒即可。离开页面可以停，再进来先 `GET` 一次。
3. 解读看 `stage`：`interpreting` 继续，`completed` 收工，`failed_retryable` 可重试。生成中的类型三是片段，完成后再换全文。
4. 年运看 `report_status`：`generating` / `ready` / `failed`。
5. 追问看本轮 `pending=true` 的类型三；它消失并出现正式气泡后收工。失败句按第 3.3 节展示，再点仍走 `POST .../followups`。
6. 付费墙、登录、字段缺失等错误仍以这次 `POST` 的错误包络为准，不要进入轮询。

SSE 路径不变。要打字机效果继续用 `/interpret/stream`、`/followups/stream`、`/daily/stream`、`/yearly-reports/{id}/generate/stream`。JSON 接口不再因为 `Accept: text/event-stream` 以外的原因挂起。

---

## 7. 不做

- 不新增 `/jobs` 或任务 id 查询接口。
- 不改 SSE 事件。
- 不改问题检测、牌阵推荐、问题建议、灵数抽牌。它们现在不调模型。
- 不改管理端「模拟流程」。它不写占卜记录。
- 不改 `workflow` 的 `rewrite`。
- 不加跨进程的任务队列。重启后的恢复见第 5 节。
- 不在本期保留「不带参数就继续等全文」的双模式。

---

## 8. 验收

- 解读、日运、年运、延续追问：模型未返回前，`POST` 已经返回 200。响应里的状态是生成中，不是完成。
- 生成过程中 `GET` 能读到已写出的解读片段或年运片段；追问能读到带 `pending=true` 的本轮类型三。
- 完成后 `GET` 与现在的成功体一致：占卜 `COMPLETED`，年运 `ready`，追问为最多四条正式气泡且没有 `pending`。
- 生成中重复 `POST` 不第二次扣费，也不第二次调用模型。
- 失败不新扣费。再次 `POST` 能重跑。
- 杀掉进程后，僵死记录不会在只轮询 `GET` 时自己完成；超过第 5 节的时间后再 `POST`，会重新拉起且不新扣费。
- 额度不足、未登录、牌面未固定、年运资料不全：仍在受理时返回现有错误或付费墙，没有 `INTERPRETING` / `generating`。
- `continuation=false` 的追问仍立刻返回新占卜，不进入生成轮询。
- SSE 四条接口的事件名称不变。
