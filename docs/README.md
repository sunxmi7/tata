# HTTP API 文档

机器可读契约（OpenAPI 3.0.3）：
- **Apifox（App 端）**：[openapi-app.yaml](./openapi-app.yaml)
- **完整契约（App + 管理端）**：[openapi.yaml](./openapi.yaml)
- **App 会话话术**：[app-conversation.md](./app-conversation.md)
- **时光胶囊（给 App）**：[app-time-letter.md](./app-time-letter.md)。文末附带公开 `GET /launch`。
- **年度运势（给 App）**：[app-yearly.md](./app-yearly.md)。V1.14 起新报告 17 张牌，四季 5 张，五个独立牌池。

路径、方法、请求体和响应形状来自 `server/internal/tata/routes.go` 及对应 handler，只收录已注册的接口。  
`design/` 下带日期的对照/PRD 清单是历史快照；若与上列契约冲突，以上列为准（见各文件文首补注）。

2026-12-24：年度运势按 V1.14 改为四季五个独立牌池。App 接入说明见 [app-yearly.md](./app-yearly.md)。四季一次提交 5 张（春权杖、夏圣杯、秋宝剑、冬星币、核心大阿尔卡纳）。`GET` 返回 `season_pools`。已生成的旧四季 4 张或混池报告仍可回看。

2026-12-23：年度运势按 V1.12 改为 17 张牌。App 接入说明见 [app-yearly.md](./app-yearly.md)。四季一次提交 5 张（春、夏、秋、冬、核心）。新报告读 `overview_title`、`mainline_quote`、`season_core`、`annual_card`，十二宫读 `palace_keywords`。已生成的旧四季 4 张报告仍可回看。

2026-12-23：时光胶囊按设计图和流程 HTML 改接口。App 接入说明见 [app-time-letter.md](./app-time-letter.md)，文末附带公开 `GET /api/app/v1/launch`。路径：`GET /time-letters/summary`、`GET/POST /time-letters`、`PUT /time-letters/draft`、`POST /time-letters/{id}/open|reply`。全部须登录。写下问题后可把草稿存到服务端，不扣次。寄出即封存，没有详情轮询，也没有失败重试接口。每人 3 个信箱位置、3 次免费。抽完三张牌提交即扣次。开启日按寄出时账号时区的日历日零点，之后改时区不改这封信的开启时刻。`sealed_date` 是寄出日期，提交成功当天就返回。拆信前锁定已寄出信件的问题、留言、邮票、牌面和来信。拆信后可回信一次。信件不进入 `GET /readings`、日历和 `GET /quota`。`design/` 里 2026-12-22 的时光来信 PRD 和契约是历史快照。

2026-10-28 起 App P0 壳层路径包括：`GET/PUT /api/app/v1/profile`（name/bio/avatar_url、account_display）、`GET /api/app/v1/explore/topics`（11 个探索主题、22 套牌阵）、`POST /api/app/v1/redeem`、`GET /api/app/v1/wallet/ledger`、`POST /api/app/v1/uploads`、`POST /api/app/v1/wishlist`、`POST /api/app/v1/feedback`、`GET/PUT /api/app/v1/notification-preferences`。额度账本的 UI 展示名为「额度」（`display_label`）。

同日 App P1：`GET /api/app/v1/redeem/records`、`GET /api/app/v1/campaigns`、`GET /api/app/v1/campaigns/{id}`、`GET /api/app/v1/campaigns/rewards`、`GET /api/app/v1/help/categories`、`GET /api/app/v1/help/articles`（`category`、`q`）、`GET /api/app/v1/help/articles/{id}`。兑换记录、活动详情、奖励记录仍是占位：列表可为空，不编造记录。帮助中心按文字稿只保留「使用与占卜」「账号与设置」两类，正文已写入。

2026-11-06 重启推送（Q-B1 作废）：新增 `POST /api/app/v1/push/register`（上报个推 CID）、`GET /api/app/v1/messages`（消息中心/站内信）、`POST /api/app/v1/messages/{id}/read`，以及管理端 `POST /api/admin/v1/push/broadcast`（群发）。今日/明日抽牌仍走 App 本地通知；优惠/活动走个推（GeTui）服务端下发，只推给 `messages_enabled=true` 的设备。个推凭证在 `server/manifest/config/config.yaml` 的 `getui`（`enabled=false` 时只落站内信、不真连）。

2026-11-06 接口完善（进行中）：
- **解读/追问异步受理**：`POST /readings/{id}/interpret`、`POST /daily`、`POST /yearly-reports/{id}/generate`、延续追问的 `POST /followups` 在门槛通过后立刻返回生成中，不再等到全文。App 轮询已有的 `GET /readings/{id}` 或 `GET /yearly-reports/{id}`。给 App 的改法见 [app-async-howto.md](./app-async-howto.md)。详细约定见 [app-async-generation.md](./app-async-generation.md)。设计见 [design/prd-async-generation-2026-12-01.md](./design/prd-async-generation-2026-12-01.md)。
- **SSE 流式仍在**：`POST .../interpret/stream`、`.../followups/stream`、`POST /daily/stream`、`POST .../generate/stream`。同一条 JSON URL 带 `Accept: text/event-stream` 或 `?stream=1` 仍切到 SSE。事件为 `delta` / `done` / `error`。生成落 `ai_jobs`，SSE 断开不取消。
- **占卜列表分页**：`GET /api/app/v1/readings` 改为游标分页，支持 `limit`（默认 20、上限 100）、`before_id`（游标）、`type` 过滤，按 id 降序，返回 `ReadingPage`（`items/has_more/next_cursor/limit`）。
- **错误码（有界）**：错误包络 `error_code` 供客户端按码分支，不随语言变化。`message` 按 `Accept-Language` / `X-Language` 读 `server/internal/tata/i18n/*.json`，缺省简体中文。已归类 `unauthorized`、`invalid_request_body`、`invalid_path_id`、`reading_not_found`、`reading_deleted`、`reading_forbidden`、`internal`；其余业务错误暂为空字符串，后续增量归类。

`routes.go` 现注册 **199** 条，其中 App（含公开 `GET /uploads/{name}`）**95** 条。商店审核用的公开页是 `GET /agreement/privacy` 和 `GET /agreement/user`，不计入 App 接口。时光胶囊 6 条已写入 `openapi-app.yaml` 与 `openapi.yaml`。管理端可查 `GET /api/admin/v1/wishlists`（功能心愿单）、`GET /api/admin/v1/feedback`（反馈意见）。

管理端兑换码：`GET/POST /api/admin/v1/redeem-codes`、`PUT /redeem-codes/{id}`。优先 `sku_code` 绑定 `iap_skus`（会员/额度包/年运/牌组，核销履约同 IAP）；亦可 `kind=quota`+`amount` 生成运营裸额度码。付费模块可写才能生成或停用。空码自动生成 `XXXX-XXXX`，App 仍走 `POST /api/app/v1/redeem` 核销。

账本只读写 `quota_balance`。若库里还有已删除的旧分账列，人工执行 [sql/drop_tata_coin_2026-11-17.sql](./sql/drop_tata_coin_2026-11-17.sql)，不随服务启动自动跑。执行前备份。

内容导入：`GET /api/app/v1/preset-questions` 读预设题库，**公开，不需要 token**。`featured` 为首屏默认 15 条（与 backup 分开返回，混合排列）；`backup` 为备用题库。`?scene=` 只传场景码（relationship/career/study/growth/social/life）。同样公开的还有牌阵、塔罗师、提示窗、活动列表/详情、帮助中心。创建占卜、额度、档案、今日一牌仍要登录。78 张韦特单牌写入 `cards` 表（图文件在 `server/uploads/cards/`）。SQL 见 [sql/seed_content_v1.sql](./sql/seed_content_v1.sql)。管理端 `GET/POST /api/admin/v1/cards`、`PUT /cards/{id}`、`PUT /card-settings`。App 文案 i18n 见 `server/internal/tata/i18n/*.json`，请求头 `Accept-Language` / `X-Language`；牌名优先读 `cards` 表多语言列。

首屏 15 条（`featured`，文档《塔塔_预设问题库_V1》02 节）：最近的我最需要关注什么；TA 对这段关系的真实态度；三个月事业新机会；情绪困扰背后隐藏着什么；和 TA 接下来一个月；为了实现这个愿望可以做些什么；最近值得留意的新机会；职业方向是否继续坚持；这段关系还没看清的事；三个月财务变化；如何改善人际关系；主动迈出一步会怎样；尚未被发现的优势；一个月生活新可能；最需要听见什么样的提醒。详细 id/scene 见 `docs/openapi-app.yaml` 该接口说明。

管理端价位在同一张 `iap_skus`：会员月/年卡、额度补充包（`quota_pack`，仅会员可买，种子 `pack_quota_20/60/100`）、年运解锁、牌组（`deck_year` / `deck_bundle` / `deck_single` / `deck_addon`）。种子按价目表写回金额（分）和 App Store 商品号：月卡 1990 / `tarot.himoou.member.month`，年卡 8800 / `tarot.himoou.member.year`，年运 1990 / `tarot.himoou.annual.19.9`，额度包 2000/6000/10000 / `tarot.himoou.limit.20/60/100`（额度 50/160/300），四套单牌共用 `tarot.himoou.tarot.6.6`（680），四套打包 `tarot.himoou.tarot.12`（1200）。年度畅享包含在年卡里，不单独售卖。会员开通赠送额度种子为月卡 100、年卡 1500（进 `quota_balance`，亦供 App 展示）。年卡种子 `is_recommended=true`，并带专属活动权益文案。App `GET /iap/skus` 对非会员隐藏补充包，对年卡隐藏 `yearly_unlock`，月卡和非会员都能看到并购买。也不返回牌组。牌组目录走 `GET /deck-shop`。年运解锁价取已启用且已定价的 `yearly_unlock` SKU。

2026-11-06 对照定稿 UI 补接口（对齐项已确认，见 [design/ui-gap-vs-api-2026-11-06.md](./design/ui-gap-vs-api-2026-11-06.md)）：
- **月度报告**：`GET /api/app/v1/monthly-reports`、`POST /api/app/v1/monthly-reports/save`。统计来自当月 readings；寄语截取已完成解读，不编造。
- **年度运势**：`GET /yearly-reports/{id}`、`POST .../unlock`、`PUT .../profile`（`birth_date` / `birth_time` / `birth_place` 必填）、`POST .../rhythm`（十二宫 12 张：自我到潜意识）、`POST .../domains`（四季 5 张：春夏秋冬核心）、`POST .../generate`。路径仍用 rhythm/domains，响应同时给 `house_cards` / `season_cards`，两套别名内容相同，都带 `orientation`。新客户端抽满后一次提交 `cards`（`number` 1–78、`position`、`orientation`），服务端按提交原样保存正逆位，不重新抽牌。旧客户端仍可用 `mode=normal` 一次一张，或 `mode=pick` 加 `numbers`，后者正逆位写成 `upright`。同一组再提交返回原结果；已固定后换一组返回 `yearly_cards_fixed`；已有部分进度且对不上返回 `yearly_cards_partial`，不覆盖。`yearly_reports` 按账号+年唯一；响应含 `usage_status`（locked 或与 `report_status` 对齐）与正式受理时间 `unlocked_at`。年卡 GET 即落行写入 `unlocked_at`（不覆盖）。月卡和非会员不因会员身份解锁，需购买 `yearly_unlock`。删占卜历史不恢复资格。单独购买价取 `yearly_unlock` SKU。生成走 interpret 供应商，不编造，也不改已保存的牌面。给 App 的读法见 [app-yearly.md](./app-yearly.md)。
- **灵数抽牌**：无 `/draw`。选阵时 `draw_mode=numerology`。主路径与普通相同：客户端抽牌后 `POST /interpret` 交 `{spread_id,cards}`（张数=牌阵张数）。`POST /numerology` 交 `numbers` 映射落牌为可选兼容。未落牌时 `GET /readings/{id}` 含类型八，`continue=numerology` / `stage=pending_numerology`。
- **账号**：`account_display` 脱敏邮箱，无则微信/Apple；新增 6 位 `public_id`。App 不绑、不展示手机号。
- **会员/额度**：订阅 SKU 带 `benefits`（`followup.count` 取 `quota_settings.followup_limit`，种子 5）。额度补充包是 `pack_quota_20/60/100`。追问上限管理端 `PUT /quota-params` 可改，null 不限制。免费用户每日免费全局 1 次（`GET /quota` 必返 `daily_free_remaining`，用完为 0）；会员同一快照返回 `quota_remaining` + `quota_total` + `quota_percent`（整数百分比，100/150 为 67；total 为 null/0 时 percent 为 null，只显示余额；新周期 refresh 不结转）。会员能量卡另返 `energy_level`（`abundant` / `sufficient` / `low` / `exhausted`）和本周期补充包合计 `pack_quota`。已上线的余额和百分比字段继续返回。邀请独立账本，人数上限和每次次数见配置 `invite.maxPeople`、`invite.rewardAmount`（默认 5 人、双方各 3 次）。详见 `openapi-app.yaml` 的 `GET /quota` 与 `app-conversation.md`「额度与会员进度条」。
- **历史列表**：每条带 `short_text` / `card_name` / `status_label` / `card_thumbnail`（单牌 URL → 模板 → 默认图 → 内置 `/uploads/card-default.png`；无牌名才为 null）。另带 `conversation_type`（`daily` / `moment` / `theme`）与按类型区分的 `stage` / `stage_label`；`daily` 含 `target`（今日/明日）与 `target_date`（运势日，业务日校验用它对齐 `calendar.tomorrow_date`），`business_date`/`draw_date` 为抽牌日。提前抽的明日运势列表名为普通占卜（`conversation_label`），`conversation_type` 仍为 `daily` 以走运势解读屏，可用 `target=tomorrow` 识别。**此刻抉择 vs 主题占卜**：二者底层都是 `type=explore`，App 用 `type=explore && conversation_type=moment|theme`（或 `conversation_label` / `theme_key`）区分，不能只看 `type`。探索创建可传 `theme_key`，选阵后也会从牌阵回填。详情 `GET /readings/{id}` 一次返回进度 + `messages`（可 `limit`/`offset`）；已下线单独的 `/readings/{id}/messages`。
- **牌面风格**：`GET/PUT /api/app/v1/deck-preference`。`available[]` 含 `description` / `tags`（未填为空串与空数组，不编造）。种子仅 `rider-waite` / 莱德韦特；管理端牌组表单只维护卡背与卡面（封面上传已下线，库内 `cover_url`/`thumbnail` 可残留）。未上架 code 仍拒。
- **牌阵推荐 / 缩略图**：选阵屏以 `GET /spread-choices` 为准——`MATCHED` 时只回基础解读 + 多维解读两套、全页仅一条 `recommended=true`；未匹配回完整目录且无角标（无 FALLBACK）。「更多牌阵」`GET /spreads` 的 `data.groups` 固定两组（`basic`/`multi`），组级无 `depth_group`。契约细节见 `docs/openapi-app.yaml` 与 `docs/app-conversation.md`。管理端已去掉示意图上传、运营推荐勾选与旧收费开关（`charged` 仅库内残留）。
- **日历**：`GET /calendar` 增加 `type` 过滤；日详情项含牌名 / 正逆位 / 短文 / 多张缩略图 / 占卜师 / `created_at`。
- **消息中心**：接口领先于 UI，先行落底。
- **今日一牌文案 / 牌面缩略图**：正位寄语和今日宜、逆位寄语和今日宜在 `cards`。`yi` 是正位今日宜的覆盖，空则用 `upright_yi`。逆位用 `reversed_yi`。响应里 `card_message` 是对应正逆位的寄语。`card_thumbnail` 优先单牌 URL，否则模板，否则 `card.thumbnail_default`，再否则内置默认牌背 `/uploads/card-default.png`。管理端「牌面」维护这些字段。
- **运营文案**：价位文案在 `iap_skus.copy`（年卡→`campaign_perk`）；年运等无独立表的文案在 `app_config`。管理端 `GET/PUT /copy/{kind}`（yearly/cards/help/campaigns/decks）。单牌目录以 `/api/admin/v1/cards` 为准。
- **管理端上传**：`POST /api/admin/v1/uploads?folder=`。后台图片字段走 Vben Form 的 Upload。`folder` 分子目录：牌阵 `spreads`、风格 `decks`、单牌/默认图 `cards`，缺省 `misc`。存哪由 `upload.driver` 决定：`local` 或阿里云 OSS。
- **邮箱验证码登录**：`POST /api/app/v1/auth/email/code` scene=`login` 或 `bind`，再 `POST /auth/login` `{email, code, device_id?}`。没有单独注册接口；未注册邮箱首次验证码登录即创建账号。绑邮箱同样只验码、不设密码。选填 `device_id`（与 `PUT /onboarding` 同设备）用于挂未归属占卜，并把引导草稿性别/生日/探索偏好补进空档案。SMTP 在 `config.yaml` 的 `mail`（163 邮箱填 smtp.163.com:465，密码用客户端授权码）。未配置返回「邮件服务未配置」。审核账号在 `config.yaml` 的 `review`：`enabled=true` 时 `email` 用固定 `code` 登录，发码不走邮件，且该账号不扣额度、不卡会员/追问/年运/锁牌组。审核结束后把 `enabled` 改回 false。
- **微信 / 苹果登录**：`POST /auth/wechat`、`/auth/apple` 以及对应 bind。同样可选 `device_id` 绑新人引导与挂占卜。微信填 `wechat.appId/appSecret`（iOS/Android 共用），客户端传 SDK `code`。换票后拉 `sns/userinfo`：档案名为空则写入微信昵称，头像为空则下载转存到 `uploads/misc`；已有资料不覆盖，userinfo 失败不挡登录。苹果登录仅 iOS，填 `apple.clientId`（Bundle ID），传 `identity_token`。凭证空、`enabled=false` 即可先上代码；填上并把 `enabled` 设为 true 后直接可用。未配置分别返回「微信登录未配置」「苹果登录未配置」。

内容 backlog #1–#10 的 **App HTTP 层已确认**。还剩运营填文案/图、以及上架前替换 Connect 商品号。见 [design/ui-content-backlog-2026-11-06.md](./design/ui-content-backlog-2026-11-06.md)。

2026-11-17：
- **账号中心**：昵称与头像。`GET/PUT /profile` 的 `nickname` 与 `name` 同一列。微信登录优先微信昵称和转存头像；邮箱/苹果生成 4–6 字随机昵称，头像用内置 `/uploads/avatar-default.png`。两种都可以更换。
- **帮助中心**：使用与占卜、账号与设置写入 Pixso `1034:621`。后台运营文案可改分类名、增删问题和排序。
- **注销**：`POST /auth/cancel` 禁止再登录（JWT 立刻失效），同一身份不能重新注册，不物理删除占卜记录。
- **管理端用户**：`GET /users` 返回昵称、头像、性别、生日、探索偏好。`GET /users/stats` 给性别、年龄（9 档 + 未填写）、探索偏好圆形图。已注销/已合并用户不计入占比。

2026-11-16 对照新 UI 补接口：
- **个人档案**：`PUT /profile` 性别入库为女性 / 男性 / 其他 / 不愿透露；另接受「女」「男」。新增 `explore_preferences`（八项多选）。
- **用户协议**：公开 `GET /legal`，正文读仓库 `server/internal/tata/legal/*.md`（五语），按语言头返回；管理端只读 `GET /copy/legal`，不可写。商店审核用公开网页 `GET /agreement/privacy`、`GET /agreement/user`，默认简体中文，可用 `?lang=zh-Hant|en|ja|ko` 切换。
- **好友邀请**：`GET /invites` 返回 public_id；登录可带 `invite_code`，或 `POST /invites/accept`。成功后双方各加配置 `invite.rewardAmount` 次（默认 3），人数上限 `invite.maxPeople`（默认 5）。`GET /campaigns/rewards` 返回真实到账，fields_confirmed=true。
- **78 张牌**：`GET /cards?deck=` 对应「查看全部 78 张」。
- **自定义塔罗牌**：`GET/POST /custom-decks`、`GET/PUT /custom-decks/{id}`、`POST .../use`。图片 `POST /uploads?folder=custom`。
- **年运分享**：`GET /yearly-reports/{id}/share` 给分享图品牌/标题/昵称/报告正文，不编造关键词。
- **探索目录**：`GET /explore/topics` 返回 `data.themes`（详情含 `spreads[].quick_questions`）；点选快捷题直接 `POST /readings`（explore）建单。普通「更多牌阵」才是 `GET /spreads` 的 `data.groups`（基础/多维；`theme_key=''`）。

定稿 HTTP 字段已齐。还剩运营填文案/图与 Connect 商品号。登录多步 UI（Q-N1）后置；删号 UI（Q-B7）占位。邮箱密码登录未做（产品为验证码登录）。

AI 模型调研（产品文档第九条，2026-11-18）：现阶段国内只用 DeepSeek Flash 主 + 百炼备用/看图，海外 Claude / OpenAI 另包再接。详见 [design/ai-models-research-2026-11-18.md](./design/ai-models-research-2026-11-18.md)。

PRD 1.0.4 对照（2026-11-21）：权益差最大，年运 12+4 已对齐。接口、后台、UI 在同一份清单里。见 [design/prd-1.0.4-admin-ui-2026-11-21.md](./design/prd-1.0.4-admin-ui-2026-11-21.md)。

2026-11-17 额度体系调整（对齐《塔塔 App 新人体验、每日免费次数及额度体系调整》一至五）：
- 没有单独的币种账本，也没有注册奖励。免费 / 会员每次提问按当前身份分流。
- 免费：全局每日 1 次（普通 ≤3 张 + 今日/明日）；探索 / 年运 / AI / 超过三张需会员。邀请独立次数，最多 5×3，不过日清。
- 会员：不享受每日免费，统一扣 `quota_balance`。补充包仅会员可买并入额度；会员过期后可用额度**清零丢弃（不冻结）**，转非会员契约（见 `GET /quota` 文档）。
- 新人：设备引导体验与 AI 试用（仅提问，禁止追问）独立，不扣每日/额度。
- 待确认数字：每次扣额度、剩余百分比分母等未配齐的仍不编造。`quota_cost` 为 null 时会员扣费停住；SKU `quota_grant` 为 null 时验单 `amount_unconfigured`。

## 导入 Apifox

在 Apifox 中选择 **导入 → OpenAPI**，选择本仓库的 `docs/openapi-app.yaml`（App 端分组与路径，另含管理端 `GET/PUT /api/admin/v1/app-launch` 方便联调上线开关）。完整契约（含管理端）见 `docs/openapi.yaml`，给后台对接使用，不要作为 App 导入源。

**分组口径（2026-11-06）：** `openapi-app.yaml` 的 tag 按 Pixso 定稿「手机界面」`619:7` 的 UI 模块划分。导入 Apifox 后文件夹即 UI 模块：登录注册、首页、探索、我的中心、抽牌、牌阵界面、历史记录、日历记录、购买、会员中心、兑换码、参与活动、月度报告、年度运势、功能心愿单、帮助中心、反馈意见、通知设置、账号、语言、关于塔塔、我的小组件、时光胶囊。共用接口（如 `GET /quota`、`POST /uploads`）会挂到多个模块下；`月度报告`、`年度运势` 已有专用 path。`语言` 仍为空分组（客户端本地保存）。`关于塔塔` 的联系我们走 `GET /contact`，返回客服微信二维码。App 是否已经上线走公开 `GET /launch`，由管理端「App 上线」开关写入。App 契约同时收入管理端 `GET/PUT /api/admin/v1/app-launch`，联调时用管理端 token 改开关。审核登录见配置 `review`。App 路径、方法、请求/响应形状与 `routes.go` 1:1。

导入后把环境的服务地址设为 `http://127.0.0.1:8080`（`server/manifest/config/config.yaml` 里 `server.address` 的默认值）。公开目录（预设问题、牌阵、塔罗师、提示窗、活动、帮助）不用带 token。其余需要登录（）的接口在 **Headers** 加 `Authorization`，值 `Bearer <accessToken>`（登录返回的 token）。不要把 token 放进请求体。

管理端只出现在完整契约里。登录后同样在 Headers 加 `Authorization: Bearer <accessToken>`。服务不再预置固定密码的账号。没有可用管理员时，在 `server/manifest/config/config.yaml` 填 `admin.bootstrapPassword`（至少 12 个字符）再启动，即可用 `admin` 登录（全部模块可写，可给别人按模块授权）。其他操作员由管理员创建。无模块权限调用对应接口得到 `没有该模块权限`；有读无写调用写接口得到 `只读账号不能修改`。只有 `admin` 能新建/停用操作员并分配模块。
