# 网安日志待办对照

对照日期：2026-12-15。只列还没做完的项。已落地的不在这里重复：请求 `X-Trace-Id`、`access_logs`、`ai_call_logs`、`ai_jobs.trace_id`、邮箱登录和后台登录的成功/失败、全局生成开关 `PUT /api/admin/v1/security/ai-generation`。

勾选约定：`已做` / `不做` / `下次`。

## 1. 登录没记全

已做。成功写 `login`，失败写 `login_fail`，退出写 `logout`。都进 `audit_log`，带 `client_ip`、`trace_id`。

- [x] 邮箱登录成功 / 失败，`detail` 为失败原因或 `email`
- [x] 后台登录成功 / 失败
- [x] 微信登录成功 `detail` 为 `wechat`；失败为 `wechat: 失败原因`。不写授权码、openid
- [x] 苹果登录成功 `detail` 为 `apple`；失败为 `apple: 失败原因`。不写身份令牌、apple sub
- [x] 后台退出，`detail` 为 `admin`

## 2. 按 trace 查整条链

已做。`GET /api/admin/v1/security/trace/{traceId}` 需要账号模块读权限。一次返回该 trace 的 `access_logs`、`ai_call_logs`、`ai_jobs`、`audit_log`。没有记录时各列表为空，不报 404。traceId 不是 8–80 位字母数字则拒绝。

- [x] `GET /api/admin/v1/security/trace/{traceId}`

## 3. 生成内容审核

现状分两层：

- 代码：`contentBlockReason` 只在调用模型前匹配四条短语（儿童色情、制作冰毒、制造炸药、恐怖袭击教程）。模型返回后不再审。
- 控制台：AI 安全护栏接入管理里已有 `bailian_default`，覆盖所有项目空间，流量协议 OpenAI，检测范围是请求和输出。代码没有再加 `X-DashScope-DataInspection`。默认配置覆盖 OpenAI 兼容调用，请求头不是必加项。

已做。工作空间 `ws-22gjxg0iy9ijreqa` 已开输入检测和输出检测。2026-12-15 用违规输入打 `deepseek-v4.1-flash-1017`，不加请求头，返回 400 `data_inspection_failed`，请求 ID `ad01054d-a763-997d-927e-a0a3116ba4c0`。代码收到这个错误会清掉半成品、不写成完成，并在 `ai_call_logs` 记「拦截:百炼安全护栏」。

护栏控制台「检测结果」页面这次没有打开核对。断病、断生死、保证收益不在护栏标签里，靠现有解读提示词。

- [x] 违规输入实测：接口返回 400 `data_inspection_failed`
- [ ] 护栏控制台检测结果页能查到这次请求
- [x] `data_inspection_failed` 时清掉已写入的半成品解读，不写成完成，用户看到固定拒答。审计记「拦截:百炼安全护栏」和百炼 request id。追问和年报同样处理。已经推到客户端的流式片段靠失败结果丢掉，库里的半成品会清掉。

## 4. 限流和告警

现状：业务代码里没有频率限制，也没有拦截量、错误率、异常 IP 的告警。

未做：

- 登录、生成、验证码等接口的限流，以及被限流的请求写入审计。
- 审核拦截量、5xx、同一 IP 的异常访问告警。告警通道（邮件、飞书、短信）还没定。

- [ ] 接口限流 + 拦截记录
- [ ] 告警（通道待定）

## 5. 止损粒度

现状：`PUT /api/admin/v1/security/ai-generation` 能关掉全部模型调用，关闭动作进 `audit_log`。

未做：

- 不能按一条占卜下线。
- 不能按一个用户停止生成。
- 用户删除占卜 `DELETE /api/app/v1/readings/{id}` 只写 `readings.deleted_at`，不进 `audit_log`。

- [ ] 单条占卜下线
- [ ] 单用户停止生成
- [ ] 用户删除占卜写入审计

## 6. 日志留存 180 天

现状：`access_logs`、`ai_call_logs` 上的触发器 `forbid_audit_mutation` 拒绝任何 `UPDATE` 和 `DELETE`。六个月内删不掉。没有到期清理，表会一直涨。

未做：触发器放行 `created_at` 早于 180 天的删除，并有定时任务只删这些行。未满 180 天的行仍然不能改、不能删。

- [ ] 触发器只允许删除超过 180 天的行
- [ ] 定时清理

## 7. 不在这个仓库里

代码改不了。上线或核查前在云上核对。

- [ ] Nginx / CDN / WAF 访问日志，保存不少于 180 天
- [ ] 百炼推理日志投递到 SLS，能用 traceId 或 request id 和 `ai_call_logs` 对上
- [ ] SLS Logstore 保存不少于 180 天
- [ ] 审计日志异地备份
- [ ] 应用使用的数据库账号不能改触发器、不能 `DROP` 这两张审计表。表所有者账号和业务账号分开
