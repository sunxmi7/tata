# 年度运势：给 App 的接入说明

V1.14 起，新报告按 **17 张牌** 生成：十二宫 12 张，四季 5 张（春、夏、秋、冬、核心）。四季改成五个独立牌池：春只抽权杖，夏只抽圣杯，秋只抽宝剑，冬只抽星币，核心只抽大阿尔卡纳。报告页用四个 Tab：`总览`、`十二宫`、`四季`、`寄语`。路径仍是 `/yearly-reports/{年份}`，抽牌仍走 `/rhythm` 和 `/domains`。

这不是普通占卜。不要走 `POST /readings`，不要选牌阵，不要把年运放进历史或日历。年度运势不能补抽，也没有追问。

机器可读契约见 [openapi-app.yaml](./openapi-app.yaml) 的「年度运势」。现行接口以本文和 OpenAPI 为准。生成中的轮询见 [app-async-generation.md](./app-async-generation.md)。

服务地址默认 `http://127.0.0.1:8080`。年运路径都要登录，Header 带 `Authorization: Bearer <accessToken>`。未登录是 HTTP 401，「未登录或令牌无效」。

---

## 1. 先记住这几条

- 必须登录。路径里的 id 是年份，例如 `2026`，不是占卜 id。
- 年卡免费解锁。月卡和非会员要购买 `yearly_unlock`。`GET` 当年报告即可看到是否解锁。
- 解锁后三步：抽十二宫 12 张 → 抽四季 5 张 → 生成。出生资料仍要填，但不是一步，也不进入解读。
- 新客户端在本地洗牌、切牌、逐张翻开，抽满后再一次提交整组 `cards`。服务端按提交的编号、牌位、正逆位保存，不重新抽牌。
- 四季一次必须交 **5** 张。仍交 4 张会返回「四季必须提交 5 张牌」。`steps` 里 `domains.required` 为 5。
- 抽牌顺序是春、夏、秋、冬、核心。`position`：1 春、2 夏、3 秋、4 冬、5 核心。
- 四季必须按牌池提交：春 `number` 23–36，夏 37–50，秋 51–64，冬 65–78，核心 1–22。串池返回 `yearly_cards_pool`。
- 十二宫仍从 78 张里抽，组内不重复。十二宫和四季可以抽到同一张牌。四季五个牌池互不重叠，组内天然不会重复。
- `GET` 会返回 `season_pools`，App 抽四季前按这个范围洗牌。牌上会带 `card_pool`，春夏秋冬还会带 `suit`。
- 生成走模型，不编造。界面用结构化字段，不要解析 `report` 整段正文。
- 已生成的旧四季 4 张或混池 5 张报告仍可回看。未生成、只抽了 4 张的旧记录：若前 4 张已符合新牌池，补上核心大阿尔卡纳即可；若前 4 张串池，要重新提交 5 张新牌池牌面。未生成的混池 5 张也可以重新提交。
- 牌面图只有正位一张。逆位由客户端按 `orientation` 转 180 度。

---

## 2. 页面怎么走

```
未解锁卖点
  GET /yearly-reports/{year}
  年卡：GET 即解锁
  月卡/非会员：购买 yearly_unlock 后再 GET
填出生日期 / 时间 / 地点
  PUT /yearly-reports/{year}/profile
抽十二宫 12 张
  POST /yearly-reports/{year}/rhythm
抽四季 5 张
  POST /yearly-reports/{year}/domains
生成
  POST /yearly-reports/{year}/generate
  轮询 GET /yearly-reports/{year}，直到 report_status 为 ready 或 failed
报告四 Tab
  总览 / 十二宫 / 四季 / 寄语
分享
  GET /yearly-reports/{year}/share
```

`step` 指出当前步：`locked` / `rhythm` / `domains` / `generate` / `generating` / `ready`。资料未填完时，生成会失败，文案例如「请先填写基本信息」。

介绍页固定文案在 `intro.pages`。四季那一步的副文案是「春权杖、夏圣杯、秋宝剑、冬星币，核心抽大阿尔卡纳」。

---

## 3. 接口

| 方法 | 路径 | 作用 |
|---|---|---|
| `GET` | `/api/app/v1/yearly-reports/{year}` | 进度、牌面、已生成报告 |
| `POST` | `/api/app/v1/yearly-reports/{year}/unlock` | 年卡解锁。月卡和非会员不要走这里，去买 `yearly_unlock` |
| `PUT` | `/api/app/v1/yearly-reports/{year}/profile` | 出生日期、时间、地点必填 |
| `POST` | `/api/app/v1/yearly-reports/{year}/rhythm` | 提交十二宫 12 张 |
| `POST` | `/api/app/v1/yearly-reports/{year}/domains` | 提交四季 5 张 |
| `POST` | `/api/app/v1/yearly-reports/{year}/generate` | 生成。门槛通过后立刻返回生成中 |
| `GET` | `/api/app/v1/yearly-reports/{year}/share` | 分享图字段 |

演示：`GET ...?demo=1` 或 `ready` 返回短样例，`?demo=locked` 返回未解锁页。正式环境不要长期开 `reports.demo`。静态样例见 `docs/mock/yearly-report-ready.json`、`yearly-report-locked.json`、`yearly-share.json`。

### 提交牌面

十二宫：

```json
{
  "mode": "pick",
  "cards": [
    { "number": 1, "position": 1, "orientation": "upright" }
  ]
}
```

上面只示意一张。实际必须一次交满 12 张，`position` 为 1 到 12。

四季必须一次交满 5 张：

```json
{
  "mode": "pick",
  "cards": [
    { "number": 23, "position": 1, "orientation": "upright" },
    { "number": 37, "position": 2, "orientation": "reversed" },
    { "number": 51, "position": 3, "orientation": "upright" },
    { "number": 68, "position": 4, "orientation": "reversed" },
    { "number": 22, "position": 5, "orientation": "upright" }
  ]
}
```

`number` 为 1–78。1 是愚者，`card_id = number - 1`。`orientation` 只能是 `upright` 或 `reversed`。

四季编号必须落在对应牌池：

| 位置 | 牌池 | `number` |
|---|---|---|
| 春 | 权杖 14 张 | 23–36 |
| 夏 | 圣杯 14 张 | 37–50 |
| 秋 | 宝剑 14 张 | 51–64 |
| 冬 | 星币 14 张 | 65–78 |
| 核心 | 大阿尔卡纳 22 张 | 1–22 |

同一组再提交返回原结果。已固定后换一组返回 `yearly_cards_fixed`。已有部分进度且对不上返回 `yearly_cards_partial`，不覆盖。旧记录如果四季只抽了 4 张、报告还没生成：前 4 张符合新牌池时，提交的 5 张里前 4 张必须和已保存的牌号、正逆位一致，服务端才会补上核心牌。前 4 张或已保存的 5 张串池、报告还没生成时，可以直接提交一组新的 5 张牌池牌面覆盖。逐张抽牌遇到串池旧进度时，返回「已保存的四季牌不符合牌池，请重新提交 5 张牌」。

旧客户端仍可用 `mode=normal` 一次一张，或 `mode=pick` 加 `numbers`。后者正逆位写成 `upright`。新界面不要走这条。

响应里 `house_cards` 与 `rhythm_cards` 相同，`season_cards` 与 `domain_cards` 相同。新界面读 `house_cards`、`season_cards` 即可。

### 失败文案

直接展示 `message`：

| 情况 | `message` | `error_code` |
|---|---|---|
| 四季不是 5 张 | 四季必须提交 5 张牌 | `yearly_cards_count` |
| 十二宫不是 12 张 | 十二宫必须提交 12 张牌 | `yearly_cards_count` |
| 四季串池 | 春只能从权杖牌中抽取 / 夏只能从圣杯牌中抽取 / 秋只能从宝剑牌中抽取 / 冬只能从星币牌中抽取 / 核心只能从大阿尔卡纳中抽取 | `yearly_cards_pool` |
| 旧进度串池 | 已保存的四季牌不符合牌池，请重新提交 5 张牌 | `yearly_cards_pool` |
| 四季已固定 | 四季牌已固定 | `yearly_cards_fixed` |
| 部分进度冲突 | 已有抽牌进度，不能覆盖已保存的牌面 | `yearly_cards_partial` |
| 十二宫未抽完就抽四季 | 请先抽完十二宫牌阵 | |
| 生成时牌面不齐 | 请先抽完四季牌阵 / 牌面数据不完整 | |
| 牌面、正逆位、牌位异常 | 牌面数据异常 / 正逆位缺失 / 牌位绑定错误 | |

---

## 4. 报告怎么读

`report_status=ready` 之后再画报告。生成中 `theme_title`、`letter`、牌上的 `readings` 都还没有。

不要解析 `report`。新报告这段是 JSON 存储，旧报告可能仍是整段正文。

### 总览

| 字段 | 怎么用 |
|---|---|
| `theme_title` | 年度主题大标题 |
| `theme_subtitle` | 主题下 1–2 句。旧报告可能为 null |
| `keywords` | 正好 3 个，画在主题卡上 |
| `overview_title` | 总览正文上方的阅读标题。不要和 `theme_title` 混用 |
| `theme_body` | 总览正文，按换行拆成自然段。不要预告四季 |
| `mainline_quote` | 总览末尾一句收束。没有则为 null，不要占位 |
| `annual_card` | 年度主牌。`tarot_name`、`orientation`、`card_id`。点进去四季核心牌。旧报告为 null |

总览不要提前画出十二宫结论，也不要画出春夏秋冬牌名。

### 十二宫

读 `house_cards`，按 `position` 1 到 12。

| 字段 | 怎么用 |
|---|---|
| `position_name` | 自我到潜意识 |
| `name` / `orientation` / `card_thumbnail` | 牌面 |
| `palace_keywords` | 正好 2 个短词，各 3 到 4 字，画在牌面下方 |
| `section_label` | 如「事业运势解析」 |
| `theme_title` | 这一宫标题 |
| `readings` | 正文，按数组顺序展示。新报告为 5 段。段内可能含空行，不要并成一段 |
| `action_advice` | 有内容才画建议卡。没有就不要占位 |

`related_palaces` 不要渲染，也不要据此显示宫位标签。`summary` 等于第一段正文，新界面优先用 `readings`。

### 四季

新报告 `season_cards` 长度为 5。顶部切换器顺序是 **核心 ｜ 春 · 夏 · 秋 · 冬**。先读核心，再读春夏秋冬。选哪张看哪张，不要把 5 篇长文竖着堆完。抽牌前读 `season_pools`。牌上的 `card_pool` 给校验用，`suit` 不要直接画成花学术语。

核心牌也可以直接读 `season_core`，内容和 `season_cards` 里 `position=5` 的那张相同。旧四季 4 张报告 `season_core` 为 null，切换器只画春夏秋冬。

| 位置 | 字段 | 怎么用 |
|---|---|---|
| 核心 | `position_name` | 固定「核心」 |
| 核心 | `position_subtitle` | 固定「全年主轴」 |
| 核心 | `name_en` | `CORE`。画面写成「核心 · CORE」 |
| 核心 | `core_keyword` | 2 字节奏词 |
| 核心 | `readings` | 正文 5 段 |
| 核心 | `action_advice` | 有内容才画「年度指引」 |
| 春夏秋冬 | `name_en` | `SPRING` / `SUMMER` / `AUTUMN` / `WINTER`。画面写成「春 · SPRING」 |
| 春夏秋冬 | `months` | 如 `1–3月`。核心牌没有月份 |
| 春夏秋冬 | `phase_keyword` | 2 字阶段词 |
| 春夏秋冬 | `readings` | 正文 7 段 |
| 春夏秋冬 | `action_advice` | 有内容才画「本季建议」 |

不要给机会、挑战、建议单独加固定小标题。`opportunity_challenge`、`action_advice` 有内容时已经接在 `readings` 后面；建议卡只在字段非空时再画一次即可。

### 寄语

读 `letter.title`、`letter.paragraphs`、`letter.sign`。新报告 `paragraphs` 只有一段。标题缺省时用「写给这一年的你」。署名形如 `TATA · 2026`。

### 新界面不要再画

- `advice`：新报告为空数组
- `energy`：新报告不返回
- `share_blessing`：寄语各段拼在一起
- 牌上的 `summary`：等于第一段正文
- `related_palaces`

旧报告可能没有 `theme_subtitle`、`overview_title`、`mainline_quote`、`season_core`、`annual_card`、`readings`、`palace_keywords`。这些字段为 null 或不出现时，按旧报告回看，不要当成生成失败。

---

## 5. 分享

`GET /yearly-reports/{year}/share` 给分享图用。新报告请用 `theme_title`、`theme_subtitle`、`overview_title`、`theme_body`、`keywords`。

信纸用年度运势接口的 `letter.paragraphs`。本接口的 `blessing` 是各段连在一起、中间没有换行，不要再拆。`summary` 与 `theme_subtitle` 相同。`energy` 新报告不返回。

`domain_cards` 与报告接口相同。新报告含核心牌。

---

## 6. 生成与轮询

四季 5 张和十二宫 12 张都齐了才能生成。`POST .../generate`，body 为 `{}`。

`code` 为 0 且 `report_status` 为 `generating` 时，轮询 `GET /yearly-reports/{year}`。`ready` 后用第 4 节的结构化字段画报告。`failed` 后允许再点生成，还是同一个 `POST`，不改已保存的牌面。

已经 `ready` 时再 `POST .../generate`，原样返回，不重新生成。已生成的旧四季 4 张报告也是原样返回。

现在的 App 没有调用 SSE。不要改去接 `/generate/stream`。

---

## 7. 和旧版的差别

| 项目 | 旧版 | V1.14 新报告 |
|---|---|---|
| 全年张数 | 16（12+4） | 17（12+5） |
| 四季提交 | 4 张，春夏秋冬 | 5 张，春夏秋冬核心 |
| 四季牌池 | 四季都从 78 张抽 | 春权杖、夏圣杯、秋宝剑、冬星币、核心大阿尔卡纳 |
| 四季切换 | 春夏秋冬 | 核心 ｜ 春 · 夏 · 秋 · 冬 |
| 总览标题 | 多用 `theme_title` | 主题用 `theme_title`，阅读标题用 `overview_title` |
| 总览收束 | 无 | `mainline_quote` |
| 年度主牌 | 无，或旧 `energy` | `annual_card`，来自核心牌 |
| 十二宫速览 | 无 | `palace_keywords`，2 个 3 到 4 字短词 |
| 十二宫正文 | 两段 | 5 段 |
| 核心正文 | 无 | 5 段 |
| 春夏秋冬正文 | 一段 | 7 段 |
| 寄语 | 可能多段 | 一段 |
