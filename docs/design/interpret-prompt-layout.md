# 解读规则 → Prompt 落地说明

产品原文以《塔塔解读规则》1.0.5 为准。多张牌仍用整体叙事，补上自然表达，避免报告腔。明日运势不写具体日期，用「当日」不用「今日」。多牌的牌位优先、单牌深度、关联和综合判断只用于多张牌的普通占卜，以及牌位含义完整的多张牌探索。单张牌探索不因此加长。今日、明日沿用第四、五章，不套用多牌篇幅和质量检查。全模块不设固定字数。追问见第十二章与第十四章，本次未修订。年度运势与 AI 塔罗师不纳入。

## 仓库分层

| 层级 | 位置 | 作用 |
|---|---|---|
| System | `readingflow/prompts/*.md` + `InterpretSystem(mode)` | 普通/今日/明日/探索规则包 |
| User | `tata/generate.go` `buildInterpretPrompt` | 问题/主题/牌阵 + **牌位轻量展开** + 牌面 JSON + 大阿尔卡纳参考 |
| 调用 | `aijob.executeInterpret` | 按 reading type 选 mode，注入 system；加载 `spreads.positions` |
| 供应商 | `bindings` | 只绑 vendor/model；**不做** Admin 热更新 prompt |

## Prompt 拆分

| 文件 | 内容 |
|---|---|
| `readingflow/prompts/common.md` | 原则、正逆位、牌位优先、单牌深度、关联、现实转译、开篇正文结尾、输出隔离、语言、格式、异常、内部复核。不含具体字数 |
| `readingflow/prompts/normal.md` | 普通占卜；多张牌才叠加深度和关联，不设字数 |
| `readingflow/prompts/daily_today.md` | 今日运势，不套用多牌规则，不设字数 |
| `readingflow/prompts/daily_tomorrow.md` | 明日运势，不套用多牌规则，不设字数 |
| `readingflow/prompts/explore.md` | 探索；单张不扩写，多张且牌位完整才叠加深度，不设字数 |
| `readingflow.InterpretRulesVersion` | `interpret-rules-1.0.5` |

塔罗师仍用人设短提示（规则适用范围不含塔罗师）。年报不纳入短篇规则包，系统提示是 `readingflow/prompts/yearly.md`（`YearlySystem`，版本 `yearly-rules-1.7.0`），用户材料在 `buildYearlyPrompt`。生成前由 `validateYearlyCards` 核对 16 张牌。V1.7 沿用牌阵和字段，以解读完成度控制篇幅，不设字数下限；机会、挑战和建议只在有依据时写进 `opportunity_challenge` 和 `action_advice`。四季正文不写宫位编号或宫名。

追问（普通占卜、今日、明日、探索）使用 `readingflow/prompts/followup.md`（`FollowupSystem`，版本 `followup-rules-1.0.3`）。用户材料在 `buildFollowupPrompt`。追问不重新抽牌，一次追问只落成一条回复，不套用普通占卜的篇幅区间。塔罗师追问仍走人设提示，不套用这套追问规则。

月报寄语使用 `readingflow/prompts/monthly_quote.md`（`MonthlyQuoteSystem`，版本 `monthly-quote-1.0.2`）。次数、天数、主题数和唯一关注方向由服务端统计，不交给模型。没有合格句子时不截取解读原文。

## 牌位轻量展开（已定）

- 数据：`spreads.positions` 的 `name` + `meaning`（即 description）。
- 普通占卜 / 探索（及塔罗师共用解牌材料）：按**抽牌顺序**输出  
  `序号. 牌位名：含义 / 牌名 正逆位`。
- 今日 / 明日：只输出 `牌位：槽位名`，不展开含义。
- 不做诉求标签（I 代码）级展开。
- 1.0.4 起不再向模型下发字数区间。若正文仍出现旧的「篇幅参考（不要写进正文）」，`StripInterpretationLeak` 会整行删除。

## 版本化

- 产品稿改版本：更新 `interpret-rules-v1.md`，同步 `prompts/*.md`，bump `InterpretRulesVersion`。
- 运维方式：embed 文件 + Git 发版（不做 Admin 热更新）。

## 生成后校验

`InterpretationLeakReason` 拦截明显工作性前缀 / 异常格式；异常则 `FAILED_RETRYABLE`。
