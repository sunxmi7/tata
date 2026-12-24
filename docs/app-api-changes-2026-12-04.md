# App 接口配合说明（2026-12-04）

今天服务端改了月报和追问补抽。年度运势后来按 V1.14 改成 17 张牌和五个独立牌池，见第 3 节。完整接入说明见 [app-yearly.md](./app-yearly.md)。完整定义以 `docs/openapi-app.yaml` 为准。

## 1. 月报

接口：`GET /api/app/v1/monthly-reports`

### 三张统计卡

| 卡片 | 字段 | 展示 |
|---|---|---|
| 本月探索 | `exploration_count` | 「N次」 |
| 陪伴天数 | `companion_days` | 「N天」 |
| 主题 | `theme_count` | 「N个」 |

第三张卡是主题个数，不是某一个主题的名字。

计数规则：

- 只算已完成的普通占卜、探索、今日、明日。
- 未完成记录和塔罗师不计入。
- 日期先用运势日 `target_date`，没有再用业务日 `business_date`，最后才用创建时间。
- 今日一牌、明日运势计入次数和天数，但不计入 `theme_count`。
- `months` 里每个月的 `exploration_count` 用同一套规则。

### 这个月的关注

只读 `focus`，只展示一个方向。`focus_topics` 固定是空数组，不要再画主题占比或进度条。

| `focus.state` | 页面 |
|---|---|
| `empty` | 这个月没有记录。标题用 `empty_title`：「这个月还没有抽过牌」 |
| `none` | 「暂时还没有形成明显的关注问题。」 |
| `scattered` | 标题「探索涉及多个方面」。说明用 `focus.detail` |
| `focused` | 标题用 `focus.text`。说明用 `focus.detail`。次数用 `focus.count_text`，例如「本月共4次相关探索」 |

`focus.count_text` 只在 `focused` 时出现。

### 留给这个月的一句话

只展示 `quote`。

| `quote_status` | 处理 |
|---|---|
| `ready` | 展示 `quote` |
| `pending` | 寄语还没生成。留空，不要截取某次解读原文 |
| `insufficient` | 这个月没有可用的解读正文。留空 |

空月份 `status=empty`，三项统计都是 0。

样例：`docs/mock/monthly-report-ready.json`、`docs/mock/monthly-report-empty.json`。

## 2. 追问补抽

接口：

- `POST /api/app/v1/readings/{id}/followups`
- `POST /api/app/v1/readings/{id}/followups/redraw`

适用范围：普通占卜、今日、明日、探索。塔罗师追问保持原样。年度运势没有追问补抽。

### 回答

按 `messages` 全部渲染。这四类追问最多 8 段，不要再截成 4 段。塔罗师仍最多 4 段。

### 补抽卡

不是每次追问都有补抽。只有 `messages` 里出现 `style=redraw` 且 `pending=true`，或者记录上 `redraw_pending=true`，才展示补抽卡。

补抽卡新增 `purpose`，说明这张牌用来补充什么。有就展示，没有就不占位。

按钮仍是 `actions`：`draw` 去抽牌，`skip` 跳过。

### 点选

请求体：

```json
{ "action": "draw" }
```

原来是灵数抽牌时，去抽牌必须带数字：

```json
{ "action": "draw", "number": 7 }
```

`number` 范围 1–78。普通抽牌不要传 `number`。

同一问题最多接受 3 次「去抽牌」。之后仍可追问，但不会再给补抽卡。

失败文案直接展示：

- `当前状态不能补抽`
- `请输入要补抽的灵数`
- `补抽次数已用完`

## 3. 年度运势

给 App 的完整接入说明见 [app-yearly.md](./app-yearly.md)。完整定义以 `docs/openapi-app.yaml` 为准。V1.14 起新报告按 17 张牌生成：十二宫 12 张，四季 5 张（春、夏、秋、冬、核心）。四季五个独立牌池：春权杖、夏圣杯、秋宝剑、冬星币、核心大阿尔卡纳。报告页四个 Tab：总览、十二宫、四季、寄语。

四季一次提交必须是 5 张。仍交 4 张会返回「四季必须提交 5 张牌」。串池返回 `yearly_cards_pool`。`steps` 里 domains 的 `required` 为 5。抽牌顺序是春、夏、秋、冬、核心。`GET` 返回 `season_pools`。已生成的旧四季 4 张或混池报告仍可回看。未生成、只抽了 4 张的旧记录，前 4 张符合牌池时要先补上第 5 张核心牌才能生成；串池时重新提交 5 张。

新报告请读这些字段：`overview_title`、`mainline_quote`、`season_core`、`annual_card`，十二宫牌上的 `palace_keywords`（正好 2 个短词，各 3 到 4 字），核心牌上的 `core_keyword`，春夏秋冬牌上的 `phase_keyword`。十二宫和核心 `readings` 为 5 段，春夏秋冬为 7 段。寄语 `letter.paragraphs` 只有一段。`related_palaces` 不要渲染。

生成前如果 17 张牌不完整，接口会失败。把返回的 `message` 直接展示，例如「四季必须提交 5 张牌」「牌面数据不完整」「牌面数据异常」「正逆位缺失」「牌位绑定错误」。年度运势不能补抽。界面用结构化字段，不要解析 `report` 整段正文。样例见 `docs/mock/yearly-report-ready.json`。
