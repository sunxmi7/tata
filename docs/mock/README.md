# App 月报 / 年报 Mock

结构对齐 `openapi-app.yaml` 的 `MonthlyReport` / `YearlyReport` / `YearlyShare`。年运完成态按 V1.14：四季 5 张且符合五个独立牌池，含 `overview_title`、`mainline_quote`、`season_core`、`annual_card`、`season_pools`。给 App 的读法见 [app-yearly.md](../app-yearly.md)。

## 推荐：直接打接口

服务端已支持演示数据（需登录）：

| 调用 | 结果 |
|---|---|
| `GET /api/app/v1/monthly-reports` | 有数据月报（`reports.demo=true` 或 `?demo=1`） |
| `GET /api/app/v1/monthly-reports?demo=empty` | 空月报 |
| `GET /api/app/v1/yearly-reports/2026` | 完整年运（同上） |
| `GET /api/app/v1/yearly-reports/2026?demo=locked` | 未解锁卖点页 |
| `GET /api/app/v1/yearly-reports/2026/share?demo=1` | 分享图 |

本地与部署配置默认 `reports.demo: false`（返回真实 DB/LLM 内容）。需要画页样例时：

- 推荐：请求加 `?demo=1` / `ready` / `empty` / `locked`（不改配置）
- 或临时把 `reports.demo` 设为 `true`（全局替换为短样例；**测试/正式环境禁止长期开启**，否则用户看到的是截短演示文案，真实 `yearly_reports.report` 不会下发）

## 静态 JSON（备用）

| 文件 | 场景 |
|---|---|
| `monthly-report-ready.json` | 有数据月报 |
| `monthly-report-empty.json` | 空月报 |
| `yearly-report-locked.json` | 未解锁 |
| `yearly-report-ready.json` | 完成态 |
| `yearly-share.json` | 分享图 |
