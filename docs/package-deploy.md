# 打包到正式目录

把本仓库编好的后台、管理端和 App 接口文档放到旁边的正式目录。线上用这份目录发布。本地 `:8080` 不要动。

`main` 只打正式环境，不拷到测试目录。

默认目标：

- 正式：`/Users/xiaomengsun/Developer/tata-prod`

正式目录不存在时，脚本会新建目录，但不会写 `config.yaml`，也不会建 `uploads/`。

## 一条命令

在仓库根目录：

```bash
chmod +x scripts/package-prod.sh
./scripts/package-prod.sh
```

只要其中一块：

```bash
./scripts/package-prod.sh --server
./scripts/package-prod.sh --admin
./scripts/package-prod.sh --docs
```

目录不在默认位置时：

```bash
./scripts/package-prod.sh --prod-dir /path/to/tata-prod
```

或：

```bash
TATA_DEPLOY_PROD=/path/to/tata-prod ./scripts/package-prod.sh
```

## 会生成什么

| 产物 | 来源 | 放到正式目录的 |
|---|---|---|
| Linux amd64 静态二进制 | `server/cmd/tata` | `server/tata-linux-amd64` |
| 管理端静态资源 | `admin/` 里 `pnpm run build:antd` | `admin/`（整目录覆盖，旧 hash 文件会删） |
| App 接口文档 | `docs/openapi-app.yaml` | `docs/openapi-app.yaml` |

管理端生产环境已经写在 `admin/apps/web-antd/.env.production`：

- `VITE_BASE=/`
- `VITE_GLOB_API_URL=/api/admin/v1`
- `VITE_ROUTER_HISTORY=hash`

编出来的 `index.html` 在 `tata-prod/admin/index.html`。

## 不要动这些

正式目录自己的：

- `server/manifest/config/config.yaml`（数据库、Redis、支付、邮件）
- `server/uploads/`（牌图、已上传文件，尤其 `uploads/decks/`）

正式目录第一次使用时，`config.yaml` 要自己放进去。脚本发现缺这个文件会提醒，不会代写。

App 和后台是同一个 Go 二进制。管理端是静态文件，由线上 Nginx 提供。

## JWT 签名密钥（必填）

重启新版本之前，必须配置访问令牌的签名密钥，否则服务拒绝启动。

```bash
openssl rand -hex 32
```

二选一：

- 给进程设置环境变量 `TATA_JWT_SECRET`（优先）。
- 写进部署目录自己的 `server/manifest/config/config.yaml`：

```yaml
jwt:
  secret: "<上一步生成的值>"
```

已有 `jwt:` 段时，把 `secret` 加在该段下面。密钥至少 32 字节，不能沿用旧代码里写死的演示密钥，也不要提交到仓库。

更换密钥后，已签发的访问令牌全部失效，App 用户需要重新登录。`upload.cardSignSecret` 为空时，已发出的牌图签名链接也会失效。管理端的 refresh token 存在数据库里，不受换密钥影响；如需一并作废，执行 `UPDATE refresh_tokens SET revoked=true;`。

## 编完之后

1. 看脚本打印的 `file` 结果，确认是 Linux amd64。
2. 确认 `tata-prod/admin/index.html` 存在。
3. 正式目录同步到服务器的 `/home/goproject/tata-prod`，只重启正式进程（`:7778`）。
4. 同步时不要覆盖 `config.yaml` 和 `uploads/`。
5. 安卓下载先改 Nginx：把 `scripts/nginx-android-download.conf` 里的片段放进对应站点。正式回源端口看正式 `config.yaml` 的 `server.address`（当前是 `:6666`）。`/_android_pkg/` 的 `alias` 要指到该环境的 `server/uploads/`。
6. 正式 `config.yaml` 补上 `server.clientMaxBodySize: "384MB"`、`server.readTimeout: "10m"`、`server.writeTimeout: "0"`。`upload.accelPrefix` 先留空，Go 会自己传文件并支持断点续传。
7. Nginx reload 且 `/_android_pkg/` 已生效后，再把 `upload.accelPrefix` 改成 `/_android_pkg` 并重启正式 Go 进程。这一步之后由 Nginx 直接发安装包。
