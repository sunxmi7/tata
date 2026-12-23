# 普通占卜对话协议

给 App 渲染用。视觉原件是 Pixso 文件 `DLrQJrTOf7hkRmxomiEg_Q`、页面「塔塔1.0.0」上的 `1188:433` 抽牌·气泡原件（浅色）和 `1226:1` 抽牌·气泡原件（深色）。深浅结构相同。从请求解读开始，对话都放在 `data.messages` 里。App 只看每条的 `kind`、`from`、`style` 决定用哪一块画面。

外层统一是：

```json
{
  "code": 0,
  "message": "",
  "data": {
    "reading_id": 1569,
    "has_more": false,
    "messages": []
  }
}
```

`has_more` 为 `true` 表示这一页后面还有。登录用户调用 `POST /question-suggestions` 时，服务端会写入/刷新一条 `skip_detect=false` 的普通占卜，并在 data 里带回 `reading_id`（历史列表可见，`continue=detect`）。未登录仍只返回 `messages` / `has_more`。

本版原件到类型二十。没有类型十三。空态只有类型八。选牌阵到抽牌方式是一整条类型十六。

## 常规抽牌怎么走（App 可照抄）

### A. 点预设（跳过检测）

1. `GET /api/app/v1/preset-questions`
2. `POST /api/app/v1/readings`  
   `{"question":"<预设 body>","type":"normal","source":"preset"}`  
   （可选 `draw_mode`）→ `skip_detect=true`，`continue=spread`
3. `GET /api/app/v1/readings/{id}/spread-choices` → `POST .../spread`（带 `spread_id` + `draw_mode`）
4. 客户端洗/抽 → `POST .../interpret`

### B. 手输问题（先检测，再确认开局）

1. 用户输入 → `POST /api/app/v1/question-suggestions`  
   `{"question":"<手输文案>"}`  
   - 登录：`data.reading_id`（检测草稿，历史可见）、`continue=detect`、`skip_detect=false`、`messages`（类型六；宽泛时还有推荐）
   - 未登录：无 `reading_id`，仍有 `messages`
   - 请求头必须是 `Authorization: Bearer <accessToken>`（`Bearer` 大小写敏感）才有 `reading_id`
2. 用户点推荐句 **或** 保留原句 → 得到「最终问题」文案（客户端本地选定即可；改文案可再打一次 suggestions）
3. **确认开局（必做）** `POST /api/app/v1/readings`  
   `{"question":"<最终问题>","type":"normal"}`  
   **不要** `source=preset`，也**不必**再传 `skip_detect`（服务端会置 true）。  
   登录时服务端会**复用**步骤 1 的检测草稿（同一 `id`），更新 `question`，并把 `skip_detect` 置为 `true`；响应 `continue=spread`、`stage=pending_spread`，不会再插第二条 `QUESTION_CREATED`。
4. 用返回的 `id`：`GET .../spread-choices` → `POST .../spread` → 客户端洗/抽 → `POST .../interpret`

不要用 suggestions 的 `reading_id` 跳过步骤 3 直接选阵当「已确认」；确认语义在 `POST /readings`。没有 `PUT /readings/{id}/question`。

## 历史对话类型

历史列表 `GET /api/app/v1/readings` 与详情 `GET /api/app/v1/readings/{id}` 都带三类对话字段。续做 UI 按 `conversation_type` + `stage` 选屏；底层仍保留 `status` / `progress` / `continue`。

| conversation_type | conversation_label | 来源 |
|---|---|---|
| `daily` | 今日运势 / 普通占卜 | `type=daily`（`target=today` → 今日运势；`target=tomorrow` → 标签为普通占卜，仍走运势解读屏） |
| `moment` | 普通占卜 / 占卜师 / 此刻抉择 | `normal`、`tarotist`，explore 且 `theme_key` 为 `yes_or_no` / `either_or` |
| `theme` | 主题占卜 | explore 且其余主题键 |
| `""` | 空 | explore 尚未有 `theme_key`（创建未传、也未选阵） |

明日运势：`business_date` / `draw_date` = 抽牌日（进日历/历史那天），`target_date` = 运势日；目标日再请求今日一牌会按 `target_date` 复用，不重抽。`conversation_type` 仍为 `daily`（避免「运势解读」空内容）；列表名用 `conversation_label=普通占卜`。识别明日请看 `target` / `target_date`。

**业务日校验（必读）：** 日历 `tomorrow_date` / `cycle` 是运势目标日。提交后请用记录的 **`target_date`** 与之比对。`business_date` 是抽牌归天日，提前抽明日时会等于「今天」而不是 `tomorrow_date`——用 `business_date` 比对会误报「提交时业务日期已变化」。

### App 怎么区分「此刻抉择」和「主题占卜」（必读）

底层 `type` 只有一种 `explore`，**两种入口共用**，不能写 `if type == "explore"` 就当成同一种屏。

推荐判断（列表/详情字段都有）：

```text
if type == "explore" && conversation_type == "moment":  # 或 conversation_label == "此刻抉择"
    → 此刻抉择
if type == "explore" && conversation_type == "theme":   # 或 conversation_label == "主题占卜"
    → 主题占卜
```

等价看 `theme_key`：

| theme_key | 入口 |
|---|---|
| `yes_or_no`、`either_or` | 此刻抉择 |
| `relationship`、`communication`、`career`、`study`、`interpersonal`、`shopping`、`outfit`、`wellbeing`、`inner` | 主题占卜 |
| 空 | 尚未绑定，还分不出 |

注意：`conversation_type == "moment"` 时还可能是普通占卜（`type=normal`）或占卜师（`type=tarotist`），所以探索子类要 **同时看 `type`**。

探索创建可带 `theme_key`。未带时，选阵后从牌阵回填并写入记录。

三种对话流程不同，`stage` / `stage_label` 也不同：

| conversation_type | status 示例 | stage | stage_label |
|---|---|---|---|
| `daily` | `QUESTION_CREATED`…`CUTTING` | `pending_draw` | 待抽牌 |
| `daily` | `CARDS_FIXED` | `pending_interpret` | 待解读 |
| `moment` | `QUESTION_CREATED` | `question_submitted` | 问题已提交 |
| `theme` | `QUESTION_CREATED` | `pending_spread` | 待选牌阵 |
| 共用 | `SPREAD_SELECTED` / `SHUFFLING` / `CUTTING` / `CARDS_FIXED` / `INTERPRETING` / `COMPLETED` / `FAILED_RETRYABLE` | `spread_selected` 等 | 牌阵已选择 / 洗牌中 / 切牌中 / 牌面已固定 / 解读生成中 / 已完成 / 失败可重试 |

## 进度与对话

`GET /api/app/v1/readings/{id}` 一次返回进度和对话：`conversation_type` + `stage` 判断续做屏；同包络里的 `messages` / `has_more` 画气泡。`progress` 仍按 `status` 给旧文案。

对话分页：`?limit=20&offset=0`。不传 `limit` 时 messages 给剩余全部。不再提供单独的 `/readings/{id}/messages`。

| 状态 | progress | 已经记下的内容 |
|---|---|---|
| `QUESTION_CREATED` | 问题已提交 | 类型二 |
| `SPREAD_SELECTED` | 牌阵已选择 | 类型二，记录上有牌阵 ID |
| `SHUFFLING` | 洗牌中 | 类型二，记录上有牌阵 ID |
| `CUTTING` | 切牌中 | 类型二，记录上有牌阵 ID |
| `CARDS_FIXED` | 牌面已固定 | 类型二、类型一 |
| `INTERPRETING` | 解读生成中 | 类型二、类型一，已写出的类型三 |
| `FAILED_RETRYABLE` | 失败可重试 | 类型二、类型一 |
| `COMPLETED` | 已完成 | 类型二、类型一、类型三，以及已经发生的追问 |

停在补抽没点时，历史里仍有类型十七，`pending` 为 `true`。记录上同时有 `redraw_pending: true` 和 `redraw`。点过之后 `redraw_pending` 为 `false`。

## 顺序

同一条占卜按发生顺序返回，追问次数再多也不重排。

1. 类型二，最初的问题
2. 类型一，最初交上来的牌阵
3. 类型三，第一次解读
4. 第一轮追问：类型十八、类型三（可多条）、类型十七、点了去抽牌才有类型十九
5. 第二轮追问接在第一轮后面，以此类推

每一轮追问有自己的 `turn_id`，轮次越大越靠后。同一轮内部按 `seq` 排。分页只是在这个顺序上截取。

追问请求里 `continuation` 为 `false` 时，另开一条新占卜，不写进当前列表。返回：

```json
{
  "new_reading": true,
  "charged_here": false,
  "reading": {}
}
```

`reading` 是新建占卜的记录。

## 历史分页

`GET /api/app/v1/readings/{id}?limit=20&offset=0`

`limit` / `offset` 只作用于详情里的 `messages`。不传 `limit` 时返回全部，`has_more` 为 `false`。`offset` 是已经看过的条数。

## 怎么判断画面

每条消息都有：

| 字段 | 取值 |
|---|---|
| `kind` | `question`、`cards`、`interpretation`、`suggestion` |
| `from` | `user` 或 `server` |
| `style` | 下表里的样式 |

用 `kind + style` 选组件。`from` 区分用户和服务端。十一、十五、二十，以及类型十八空着的那颗，由客户端自己画，接口不返回。

| 类型 | kind / style | from | 画面 | 固定字段 |
|---|---|---|---|---|
| 二 | `question` / `labeled` | user | 小标题「你的问题」，下面是问题正文，有边框 | `label`、`text` |
| 十八 | `question` / `bubble` | user | 带尾巴的对话气泡，只有一句用户的话 | `turn_id`、`text` |
| 十二 | `suggestion` / `chip` | server | 白色胶囊，只有一句推荐问题 | `text` |
| 十四 | `suggestion` / `option` | server | 问题加灰色说明，右边选中勾 | `text`、`hint`、`selected` |
| 四 | `suggestion` / `followup` | server | 星标标题「继续解读」，下面多颗胶囊，样式相同 | `title`、`options` |
| 五 | `suggestion` / `recommend` | server | 标题按实际条数写成「为你推荐 N 个更清晰的问题」，下面每一项都是类型十四 | `title`、`options` |
| 一 | `cards` / `spread` | server | 星标「牌面预览」，多张牌 | `title`、`cards` |
| 十九 | `cards` / `single` | server | 标题「牌面」，左边有尾巴，一张牌 | `title`、`turn_id`、`cards` |
| 七 | `cards` / `pick` | server | 牌背按牌位排，上面是用户输入的数字，不对的牌位标红 | `slots` |
| 十六 | `cards` / `choose` | server | 先确认牌阵和张数，再选择抽牌方式。牌阵卡与常规/灵数抽牌在同一块灰底里 | `title`、`spreads`（含 `positions`；普通 MATCHED 时固定 2 条且至多一条 `recommended=true`，可带 `category`）、`draw_mode_label`、`draw_modes`。不返回 `more_spreads`；「更多牌阵」走 `GET /spreads`（基础解读 / 多维解读两组）。登录时 data 顶层可带 `deck` / `deck_back_url` |
| 三 | `interpretation` / `body` | server | 一整段解读，没有标题，没有尾巴 | `text`。追问回答再加 `turn_id`、`seq` |
| 六 | `interpretation` / `detect` | server | 「塔塔 · 问题检测」加「已完成」，再加「为什么建议修改？」和说明 | `title`、`status`、`reason_title`、`text` |
| 八 | `interpretation` / `guide` | server | 标题「输入专属数字」、示例输入框、两条灰色规则 | `title`、`placeholder`、`rules` |
| 九、十 | `interpretation` / `error` | server | 同一块输入区，数字变红。九是重复，十是没填齐，只是 `text` 不同 | `text`、`numbers` |
| 十七 | `suggestion` / `redraw` | server | 标题「补抽牌面」，左边有尾巴，按钮是「去抽牌」「跳过」 | `title`、`turn_id`、`actions`、`pending`。点过之后再加 `choice` |

客户端自己画、不进 `messages` 的：

| 类型 | 画面 |
|---|---|
| 十一 | 解读反馈的点赞按钮，跟在类型三旁边 |
| 十五 | 「更多问题」按钮 |
| 十八空态 | 还没发出去的输入气泡 |
| 二十 | 类型十七、十九外面的空气泡壳 |

类型十八有字的那颗进 `messages`。空着的那颗和类型二十的空气泡壳，接口都不会再返回一条空消息。

## 牌

`cards` 里每一张：

| 字段 | 说明 |
|---|---|
| `position` | 牌位序号，从 1 开始 |
| `position_name` | 牌位名，例如「过去」 |
| `card_id` | 牌编号 |
| `name` | 牌名 |
| `orientation` | `upright` 正位，`reversed` 逆位 |
| `image` | 图片绝对地址。没有图时是空字符串 |

灵数牌多一个 `number`。普通抽牌没有这个字段。

补抽的类型十九追加在类型一后面，不替换原来的牌阵。类型一始终只含当初牌阵的张数。

## 各接口

### 预设问题

`GET /api/app/v1/preset-questions`

这是题库，不是对话消息。**点击直接建单**：把点中的 `body` 作为 `question`，立刻 `POST /readings` 且 `source=preset`（`skip_detect=true`、`continue=spread`），不要只填入输入框，也不要先走 `/question-suggestions`。完整步骤见上文流程 A。

### 探索目录与快捷问题

`GET /api/app/v1/explore/topics`

- 不传 `theme_key`：`data.themes[]`（每项 `theme_key` / `title` / `subtitle`）。**没有** `groups`。
- 传 `theme_key`：该主题详情，含 `spreads[].quick_questions`（字符串数组）与 `positions`。

**点选 `quick_questions` 某一句 = 点击直接建单**（与普通预设同思路，source 不同）：

```json
{
  "question": "他近期会主动联系我吗？",
  "type": "explore",
  "source": "explore",
  "theme_key": "yes_or_no"
}
```

→ `skip_detect=true`、`continue=spread`。不要只填入输入框。探索手输才可先走 `/question-suggestions`（可带 `theme_key`）。普通「更多牌阵」走 `GET /spreads`（`data.groups` 基础/多维），与探索目录无关。

### 问题推荐

`POST /api/app/v1/question-suggestions`

```json
{ "question": "我最近的工作怎么样？" }
```

探索手输可再带 `theme_key`，只在该主题里推荐。事业题留在事业，不出现感情句。`question` 非空时带上 `theme_key` 会正常检测。`question` 为空返回「问题不能为空」。未知 `theme_key` 返回「探索主题不存在」。`yes_or_no` / `either_or` 不锁定六类场景。

```json
{ "question": "我和他最近怎么样？", "theme_key": "career" }
```

登录 data 另含 `reading_id`、`continue=detect`、`skip_detect=false`（检测草稿）。宽泛时 `messages` 顺序是类型六、十二、十四、四、五；无效/具体通常只有类型六。推荐句子来自预设题库。用户点选推荐句或保留原句后，再用最终文案 `POST /readings` 确认开局（见上文流程 B）。确认后的记录是 `continue=spread`、`stage=pending_spread`。

```json
{
  "has_more": false,
  "messages": [
    {
      "kind": "interpretation",
      "from": "server",
      "style": "detect",
      "title": "塔塔 · 问题检测",
      "status": "已完成",
      "reason_title": "为什么建议修改？",
      "text": "你的问题涉及的范围比较广，明确你最关注的方向，可以帮助解读更聚焦，也更容易获得具体的建议。"
    },
    {
      "kind": "suggestion",
      "from": "server",
      "style": "chip",
      "text": "最近的我，最需要关注什么？"
    },
    {
      "kind": "suggestion",
      "from": "server",
      "style": "option",
      "text": "这段关系还值得继续吗？",
      "hint": "感情关系",
      "selected": false
    },
    {
      "kind": "suggestion",
      "from": "server",
      "style": "followup",
      "title": "继续解读",
      "options": [
        { "text": "最近的我，最需要关注什么？" },
        { "text": "这段关系还值得继续吗？" }
      ]
    },
    {
      "kind": "suggestion",
      "from": "server",
      "style": "recommend",
      "title": "为你推荐 3 个更清晰的问题",
      "options": [
        { "text": "最近的我，最需要关注什么？", "hint": "自我成长", "selected": false },
        { "text": "这段关系还值得继续吗？", "hint": "感情关系", "selected": false }
      ]
    }
  ]
}
```

类型四的 `options`、类型五标题里的数字，都按这次实际返回的条数来，不要写死成 3。

### 创建占卜

`POST /api/app/v1/readings`

```json
{ "question": "最近的我，最需要关注什么？", "type": "normal", "source": "preset", "draw_mode": "normal" }
```

探索此刻抉择 / 主题占卜（可无 question；点选快捷题时带上 question，见上文「探索目录与快捷问题」）：

```json
{ "type": "explore", "source": "explore", "theme_key": "yes_or_no" }
```

`theme_key` 仅 explore 可传。`yes_or_no` / `either_or` → `conversation_type=moment`（此刻抉择）；其余主题 → `theme`（主题占卜）。可空，选阵后回填。

`draw_mode` 是抽牌方式：`normal` 常规抽牌，`numerology` 灵数抽牌。还没选可以不传，记录上先是空字符串。`type` 仍是占卜种类（探索是 `explore`；普通灵数仍是 `normal`）。普通与探索选阵时都应带 `draw_mode`（`normal` 或 `numerology`）；今日运势不要带。探索/普通选灵数后：主路径与普通相同——客户端抽牌 → `POST /interpret` 交 `cards`；`POST /numerology` 仅作可选兼容。

自己输入的问题不要带 `source: "preset"`。返回的记录里有 `id`、`draw_mode`，以及 `conversation_type` / `stage`；后面的路径都用这个 ID。占卜详情和历史列表同样返回这些字段。

第一次写成 `numerology` 时，服务端生成这套 78 张的数字和正逆位。之后改回常规再改回灵数，仍用这一套。这个映射不返回给 App。

### 选牌阵

`GET /api/app/v1/readings/{id}/spread-choices`

返回一条类型十六。不再带 `more_spreads`。登录用户 data 顶层可带 `deck` / `deck_back_url`。探索主题目录也可先看 `GET /explore/topics?theme_key=`。

与 `POST /api/app/v1/readings/{id}/recommend` 同源本地匹配（不调模型）：

| `match_status`（recommend 回包；choices 不单独回此字段，但列表裁剪规则相同） | `spread-choices` 的 `spreads` | 角标 |
|---|---|---|
| `MATCHED` | **仅 2 条**：基础解读（1–3）+ 多维解读（≥4）各一，按适配排序；可带 `category` / `category_label` | 全页仅一条 `recommended=true` |
| `CONFIG_INCOMPLETE` / `INPUT_NOT_MATCHABLE` / `NO_MATCH*` | **仍是 2 条**：命中的区保留，缺的区按问题在该区目录牌阵里稳定随机补一套（同一问题不变，不同问题会换） | 全页仍一条 `recommended=true` |

- 普通占卜：上表 + `draw_modes`（常规/灵数）。其余牌阵入口是「更多牌阵」→ `GET /spreads`。
- 探索：只返回该次 `theme_key` 的主题牌阵（创建未带则全部探索阵），同样带 `draw_modes`；不做双区裁剪。
- 塔罗师：普通牌阵列表，不带 `draw_modes`。

`MATCHED` 示例（注意只有两套，且只有一条推荐角标）：

```json
{
  "reading_id": 1569,
  "has_more": false,
  "deck_back_url": "https://example.com/uploads/decks/back.png",
  "messages": [
    {
      "kind": "cards",
      "from": "server",
      "style": "choose",
      "title": "先确认牌阵和张数，再选择抽牌方式。",
      "draw_mode_label": "抽牌方式",
      "draw_modes": [
        { "id": "normal", "label": "常规抽牌", "hint": "通过感应抽牌，开启你的塔罗探索。" },
        { "id": "numerology", "label": "灵数抽牌", "hint": "输入专属数字，揭晓属于你的塔罗牌。" }
      ],
      "spreads": [
        {
          "id": 1,
          "name": "单张牌占卜",
          "description": "聚焦问题核心，快速获得启发与指引。",
          "short_sentence": "",
          "card_count": 1,
          "positions": [{"index": 1, "name": "", "meaning": ""}],
          "recommended": true,
          "selected": false,
          "thumbnail": "https://example.com/uploads/decks/back.png",
          "category": "basic",
          "category_label": "基础解读"
        },
        {
          "id": 8,
          "name": "简单十字牌阵",
          "description": "核心、阻碍、潜在基础与行动方向展开解读。",
          "short_sentence": "",
          "card_count": 4,
          "positions": [{"index": 1}, {"index": 2}, {"index": 3}, {"index": 4}],
          "recommended": false,
          "selected": false,
          "thumbnail": "https://example.com/uploads/decks/back.png",
          "category": "multi",
          "category_label": "多维解读"
        }
      ]
    }
  ]
}
```

客户端可用 `category`（或 `card_count`）把两套画成「基础解读 / 多维解读」两个区域；角标只看 `recommended`。`description` 是牌阵含义。

### 更多牌阵目录

`GET /api/app/v1/spreads`

响应 `data` 是分组对象，**不是**牌阵数组：

```json
{
  "groups": [
    {
      "category": "basic",
      "category_label": "基础解读",
      "title": "基础解读",
      "spreads": [
        {
          "id": 1,
          "name": "单张牌占卜",
          "card_count": 1,
          "category": "basic",
          "category_label": "基础解读",
          "depth_group": "quick",
          "depth_label": "快速指引",
          "recommended": false,
          "thumbnail": "https://example.com/uploads/decks/back.png"
        }
      ]
    },
    {
      "category": "multi",
      "category_label": "多维解读",
      "title": "多维解读",
      "spreads": [
        {
          "id": 8,
          "name": "简单十字牌阵",
          "card_count": 4,
          "category": "multi",
          "category_label": "多维解读",
          "depth_group": "advanced",
          "depth_label": "进阶分析",
          "recommended": false,
          "thumbnail": "https://example.com/uploads/decks/back.png"
        }
      ]
    }
  ]
}
```

App 分区请用组级 `category` / `title`（固定两组）。**不要**再依赖组级 `depth_group`（已移除）。条目上的 `depth_group` 仍是库内运营标签；条目 `recommended` 是库内字段，选阵角标以 `spread-choices` 为准。

### 推荐接口（可选，与选阵同源）

`POST /api/app/v1/readings/{id}/recommend`

- `MATCHED`：`recommended_spreads` 长度 2，仅一条 `recommended=true`。
- `CONFIG_INCOMPLETE` / `INPUT_NOT_MATCHABLE` / `NO_MATCH*`：`match_status` 仍是原因结论，但 `recommended_spreads` 仍为 2 条并且只有一条 `recommended=true`。缺的区按问题稳定随机补一套同区目录牌阵。
- 另有 `detection_status`、`main_intent`、`main_structure`、`reason`、`mapping_status` 等字段，详见 `docs/openapi-app.yaml` 的 `DetectResult`。

用户点中后：

`POST /api/app/v1/readings/{id}/spread`

```json
{ "spread_id": 1, "draw_mode": "normal" }
```

这里的 `draw_mode` 覆盖创建时记下的值，扣费按这一次算。普通占卜还是空字符串时不扣，返回「请先选择抽牌方式」。扣过之后不能再改。普通与探索都可用 `normal` / `numerology`；灵数走赠送和邀请的适用范围。

这一步返回的是占卜记录，不是 `messages`。记录里的 `draw_mode` 就是这次提交的值。

### 请求解读

`POST /api/app/v1/readings/{id}/interpret`

```json
{
  "spread_id": 1,
  "cards": [
    { "position": 1, "position_name": "过去", "name": "愚者", "orientation": "upright" },
    { "position": 2, "position_name": "现在", "name": "魔术师", "orientation": "reversed" },
    { "position": 3, "position_name": "未来", "name": "女祭司", "orientation": "upright" }
  ]
}
```

牌名必须是牌库里的名字。`orientation` 只能是 `upright` 或 `reversed`。张数必须等于牌阵张数。同一张牌不能出现两次。服务端按牌名补 `card_id`。

成功后 `data.messages`：

```json
[
  {
    "kind": "question",
    "from": "user",
    "style": "labeled",
    "label": "你的问题",
    "text": "最近的我，最需要关注什么？"
  },
  {
    "kind": "cards",
    "from": "server",
    "style": "spread",
    "title": "牌面预览",
    "cards": [
      {
        "position": 1,
        "position_name": "过去",
        "card_id": 0,
        "name": "愚者",
        "orientation": "upright",
        "image": "http://127.0.0.1:8080/uploads/cards/rider_waite_tarot_big_the_fool_00.jpg"
      },
      {
        "position": 2,
        "position_name": "现在",
        "card_id": 1,
        "name": "魔术师",
        "orientation": "reversed",
        "image": "http://127.0.0.1:8080/uploads/cards/rider_waite_tarot_big_the_magician_01.jpg"
      },
      {
        "position": 3,
        "position_name": "未来",
        "card_id": 2,
        "name": "女祭司",
        "orientation": "upright",
        "image": "http://127.0.0.1:8080/uploads/cards/rider_waite_tarot_big_the_high_priestess_02.jpg"
      }
    ]
  },
  {
    "kind": "interpretation",
    "from": "server",
    "style": "body",
    "text": "这里是整段解读。"
  }
]
```

类型十一的点赞画在类型三旁边，接口不返回。

### 追问

`POST /api/app/v1/readings/{id}/followups`

```json
{ "text": "帮我补一张", "continuation": true }
```

常规抽牌追问之后接类型十七。`data.messages` 是到这一步为止的整段对话，新的几条在最后：

```json
[
  {
    "kind": "question",
    "from": "user",
    "style": "bubble",
    "turn_id": 1,
    "text": "帮我补一张"
  },
  {
    "kind": "interpretation",
    "from": "server",
    "style": "body",
    "turn_id": 1,
    "seq": 1,
    "text": "先看清你现在卡住的地方。"
  },
  {
    "kind": "interpretation",
    "from": "server",
    "style": "body",
    "turn_id": 1,
    "seq": 2,
    "text": "再决定要不要补一张牌。"
  },
  {
    "kind": "suggestion",
    "from": "server",
    "style": "redraw",
    "turn_id": 1,
    "title": "补抽牌面",
    "actions": [
      { "action": "draw", "label": "去抽牌" },
      { "action": "skip", "label": "跳过" }
    ],
    "pending": true
  }
]
```

追问回答最多四条类型三。上面只示意两条。

这一步的 `data` 里还会带额度字段：`quota_outcome`、`entitlement`、`charged`，以及一份和最后那条类型十七相同的 `redraw`。画面仍按 `messages` 画。

### 补抽

`POST /api/app/v1/readings/{id}/followups/redraw`

```json
{ "action": "draw" }
```

`action` 为 `skip` 时不增加牌。类型十七的 `pending` 变为 `false`，并带上 `choice`。

去抽牌时，列表末尾多一条类型十九：

```json
{
  "kind": "cards",
  "from": "server",
  "style": "single",
  "title": "牌面",
  "turn_id": 1,
  "cards": [
    {
      "position": 4,
      "position_name": "",
      "card_id": 71,
      "name": "星币八",
      "orientation": "upright",
      "image": "http://127.0.0.1:8080/uploads/cards/rider_waite_tarot_small_eight_of_pentacles_50.jpg"
    }
  ]
}
```

对应的类型十七变成：

```json
{
  "kind": "suggestion",
  "from": "server",
  "style": "redraw",
  "turn_id": 1,
  "title": "补抽牌面",
  "actions": [
    { "action": "draw", "label": "去抽牌" },
    { "action": "skip", "label": "跳过" }
  ],
  "pending": false,
  "choice": "draw"
}
```

跳过时 `choice` 是 `skip`，没有类型十九。

`data` 里同样有整段 `messages`。去抽牌时还有一个 `card`，内容和类型十九相同；`redraw` 是更新后的类型十七。

### 历史详情

`GET /api/app/v1/readings/{id}`（看返回里的 `messages`）

占卜 1569 实际返回的对话顺序是：

1. 类型二，「最近的我，最需要关注什么？」
2. 类型一，过去愚者正位、现在魔术师逆位、未来女祭司正位
3. 类型三，第一次解读
4. 类型十八，「帮我补一张」
5. 类型三，追问回答第一段，`seq` 为 1
6. 类型三，追问回答第二段，`seq` 为 2
7. 类型十七，`choice` 为 `draw`，`pending` 为 `false`
8. 类型十九，星币八正位

第二轮追问会从第 9 条开始，`turn_id` 为 2，结构与第 4 到第 8 条相同。

### 灵数抽牌

需求 7.3 和图「灵数抽牌规则」说的是：选完牌阵之后，输入方式和校验都一样，只有张数跟着牌阵走。设计图用三张牌举例，用户就输入 3 个数字。张数小于等于 6 时，数字放在一个输入框；大于 6 时，输入框按每行 6 个分行。`card_count` 是牌阵张数，`input_rows` 是输入框行数。

还没填数字时返回类型八。两条规则用设计图上的原文：

`POST /api/app/v1/readings/{id}/numerology`

```json
{ "numbers": [] }
```

```json
{
  "kind": "interpretation",
  "from": "server",
  "style": "guide",
  "title": "输入专属数字",
  "placeholder": "例如：12、58、62",
  "card_count": 3,
  "input_rows": 1,
  "rules": [
    "按牌位的顺序输入，数字之间用顿号隔开。",
    "输入范围：1-78的整数，数字不可重复。"
  ]
}
```

数字按牌位顺序对应。牌位上的 `mark` 用设计图里的字：`待选择`、`已选择`、`重复数字`、`超出范围`。只有重复和超出范围时 `invalid` 为 `true`，牌位标红。

三张牌只交了 `12` 时，返回类型七和类型十：

```json
[
  {
    "kind": "cards",
    "from": "server",
    "style": "pick",
    "card_count": 3,
    "slots": [
      { "position": 1, "position_name": "过去", "number": "12", "mark": "已选择", "invalid": false },
      { "position": 2, "position_name": "现在", "number": "", "mark": "待选择", "invalid": false },
      { "position": 3, "position_name": "未来", "number": "", "mark": "待选择", "invalid": false }
    ]
  },
  {
    "kind": "interpretation",
    "from": "server",
    "style": "error",
    "text": "请再输入 2 个数字",
    "numbers": ["12"]
  }
]
```

`12、12、67` 时，后一个 12 的 `mark` 是「重复数字」。类型九的 `text` 是「数字 12 已被使用，请更换一个数字。」

`12、79、58` 时，79 的 `mark` 是「超出范围」，这个数字不占张数，所以同时返回「请再输入 1 个数字」。

这条占卜的 `draw_mode` 必须是 `numerology`。确认后的解读、历史顺序和常规抽牌相同。牌上多一个 `number`。需求 7.3 的补抽是再输入 1 个数字，沿用这套 78 张映射，追加到历史里，不覆盖原来的牌。设计图的「去抽牌 / 跳过」没有单独的灵数页，所以类型十七只出现在 `draw_mode` 为 `normal` 的普通占卜追问后面。

**与普通抽牌的 API 边界：** 服务端没有洗牌 / 切牌 / 抽牌接口（普通与灵数皆然）。灵数主路径与普通相同：`POST /interpret` 交 `{spread_id,cards}` 落牌并解读；`POST /numerology` 按 numbers 映射落牌为可选兼容。落牌后 `GET /readings/{id}` 与 `POST /interpret` 的 data 与普通同形。选阵后未落牌时 `continue=numerology`、`stage=pending_numerology` 作客户端路由提示（无其它影响）。

**App 必调顺序（灵数）：**

1. `POST /readings` → `POST /readings/{id}/spread`（`draw_mode=numerology`）
2. 打开输入页：直接 `GET /readings/{id}`（未落牌时 messages 已含类型八，`continue=numerology`）；或可选 `POST /numerology` 且 `numbers: []`
3. **主路径：** 客户端抽完 → `POST /interpret` `{spread_id, cards}`（张数=牌阵张数）→ 落牌并解读  
   **可选：** `POST /numerology` 交齐数字 → `continue=interpret` → `POST /interpret`（空 body）

`POST /numerology` 任意 numbers（含空数组、校验失败）都会在 data 里带上 `status` / `continue` / `stage` / `draw_mode` / `reading`，不要因缺这些字段把 200 当成失败。若反复 `GET`→空 body `interpret` 且无 cards，会「当前状态不能生成解读」——灵数也要像普通一样交牌，或走可选 `/numerology`。

## 额度与会员能量卡（GET /quota）

权威字段与 examples 见 `docs/openapi-app.yaml` → `GET /api/app/v1/quota`。本段是 App 对接摘要。

必须登录。展示用读接口，**不**改变账本扣减 / 结转 / 失效写路径。

### 会员能量卡

已上线客户端继续读 `quota_remaining`、`quota_total`、`quota_percent`、`balance`。新会员能量卡读下面这些字段。

| 卡片 | 字段 |
|---|---|
| 标题 | `membership.type_label`（月度会员 / 年度会员 / 三天体验） |
| 有效期 | `membership.expires_at`，客户端格式化 |
| 补充包按钮 | `can_buy_pack=true` 时展示 |
| 本月能量 | `energy_level` + `energy_label` + `energy_moon` |
| 角标 | `energy_tag`：偏低为「即将耗尽」，耗尽为「额度不足」，其余不展示 |
| 本月补充能量 | `pack_quota > 0` 时展示 `+pack_quota`，为 0 时不展示这一行 |

`energy_level` 由服务端按剩余比例计算：

- `abundant`：大于 60%，满月，能量充沛
- `sufficient`：25%–60%，上弦月，能量充足
- `low`：大于 0 且低于 25%，残月，能量偏低
- `exhausted`：剩余 0，新月，本月已耗尽

`pack_quota` 是本周期已到账补充包额度合计。买过 20 再买 50，返回 70。新周期刷新后回到 0。

购买补充包仍走 `GET /iap/skus?kind=quota_pack` 与现有支付链路，到账后重新拉 `GET /quota`。

### 非会员（`is_member=false`）

- **不返回** `quota_remaining` / `quota_total` / `quota_percent` / `balance`。
- **必返** `daily_free_remaining`：非负整数；按业务日 `cycle` 与扣减记录计算。用完为 `0`，字段不能省略。
- 邀请奖励、管理员赠送仍用 `invite_remaining`、`admin_grant_free_remaining`（另有 `invite_count` / `max_invites`），不要并进每日免费。

### 会员（`is_member=true`）

- 同一快照返回：
  - `quota_remaining`：可用统一额度；用完为 `0`（不省略）。
  - `quota_total`：当前生效会员周期的进度总量；非负整数或 `null`。
  - `quota_percent`：`quota_remaining / quota_total` 四舍五入后的整数，0–100。`100/150` 为 `67`。
  - `balance`：与 `quota_remaining` 同值。
- 不返回 `daily_free_remaining`。
- 当 `quota_total > 0` 时：`0 ≤ quota_remaining ≤ quota_total`。
- `quota_total` 为 `null` 或 `0`：`quota_percent` 为 `null`，只显示余额，不画进度分母。

### 总量与结转（与现网账本一致）

- 计入本周期**实际到账**；待支付 / 待入账 / 重复回调不加总量。
- 补充包实际到账后：余额与总量同时加（例：`100/150` → 到账 50 → `150/200`）。
- 消耗只减余额；退回原扣减只恢复余额，总量不变。
- 新周期 `iap_period_refresh` / `iap_restore_period_refresh`：先清零再入账，**不结转**上期剩余 → 到账 150 就是 `150/150`。
- 提前续费未生效（`pending_*`）：仍返回**当前**周期的 remaining/total。
- 到期：清零可用额度（不冻结），转非会员后走非会员契约。
- 历史账本无法确定总量：`quota_remaining` 仍可有值，`quota_total=null`。

### 字段示例（脱敏）

补充包到账前 `100/150`：

```json
{"code":0,"data":{"is_member":true,"quota_remaining":100,"quota_total":150,"quota_percent":67,"balance":100,"can_buy_pack":true},"message":""}
```

补充包到账后 `150/200`：

```json
{"code":0,"data":{"is_member":true,"quota_remaining":150,"quota_total":200,"quota_percent":75,"balance":150,"can_buy_pack":true},"message":""}
```

用完为 0（字段保留）`0/150`：

```json
{"code":0,"data":{"is_member":true,"quota_remaining":0,"quota_total":150,"quota_percent":0,"balance":0,"can_buy_pack":true},"message":""}
```

提前续费未生效（仍当前周期，例含补充包）`150/200`：

```json
{"code":0,"data":{"is_member":true,"quota_remaining":150,"quota_total":200,"quota_percent":75,"balance":150,"can_buy_pack":true},"message":""}
```

新周期生效不结转 `150/150`：

```json
{"code":0,"data":{"is_member":true,"quota_remaining":150,"quota_total":150,"quota_percent":100,"balance":150,"can_buy_pack":true},"message":""}
```

到期后非会员：

```json
{"code":0,"data":{"is_member":false,"can_buy_pack":false,"daily_free_remaining":1},"message":""}
```

## 会员权益与邀请码

`GET /api/app/v1/iap/entitlements` 已注册。未登录返回 JSON `401`，`message` 为「未登录或令牌无效」。登录后 `code=0`：`is_member`、`unit=quota`、`display_label=额度`、`can_buy_pack`、`membership`、`subscription`。非会员后两项为 null，不带余额。会员时这两项是同一个对象，并带 `quota_remaining` / `balance`（进度分母 `quota_total` 以 `GET /quota` 为准）。

`GET /api/app/v1/invites` 的 `code` 是 6 位 `public_id`，与 `GET /profile` 的 `public_id` 相同。打开链接和绑定只认这 6 位短码。纯数字账号 id 返回「邀请码不正确」。
