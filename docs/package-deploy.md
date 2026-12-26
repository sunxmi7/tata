# 打包到测试目录和正式目录

把本仓库编好的后台、管理端和 App 接口文档放到旁边的两个目录。线上用这两份目录分别发布。本地 `:8080` 不要动。

二进制和管理端只编一次。管理端接口是同源的 `/api/admin/v1`，测试和正式用的是同一份静态文件。

默认目标：

- 测试：`/Users/xiaomengsun/Developer/tata-deploy`
- 正式：`/Users/xiaomengsun/Developer/tata-prod`

测试目录必须已经存在。正式目录不存在时，脚本会新建目录，但不会写 `config.yaml`，也不会建 `uploads/`。

## 一条命令

在仓库根目录：

```bash
chmod +x scripts/package-deploy.sh
./scripts/package-deploy.sh
```

只打其中一个环境，或只要其中一块：

```bash
./scripts/package-deploy.sh --test
./scripts/package-deploy.sh --prod
./scripts/package-deploy.sh --server
./scripts/package-deploy.sh --admin
./scripts/package-deploy.sh --docs
```

`--server`、`--admin`、`--docs` 仍会打到两个目录。要限定环境就加上 `--test` 或 `--prod`。

目录不在默认位置时：

```bash
./scripts/package-deploy.sh --test-dir /path/to/tata-deploy --prod-dir /path/to/tata-prod
```

或：

```bash
TATA_DEPLOY=/path/to/tata-deploy TATA_DEPLOY_PROD=/path/to/tata-prod ./scripts/package-deploy.sh
```

只打到一个已经存在的目录：

```bash
./scripts/package-deploy.sh --deploy /path/to/one-dir
```

## 会生成什么

| 产物 | 来源 | 放到两个目录各自的 |
|---|---|---|
| Linux amd64 静态二进制 | `server/cmd/tata` | `server/tata-linux-amd64` |
| 管理端静态资源 | `admin/` 里 `pnpm run build:antd` | `admin/`（整目录覆盖，旧 hash 文件会删） |
| App 接口文档 | `docs/openapi-app.yaml` | `docs/openapi-app.yaml` |

管理端生产环境已经写在 `admin/apps/web-antd/.env.production`：

- `VITE_BASE=/`
- `VITE_GLOB_API_URL=/api/admin/v1`
- `VITE_ROUTER_HISTORY=hash`

编出来的 `index.html` 在每个目标的 `admin/index.html`。

## 不要动这些

每个目录各自的：

- `server/manifest/config/config.yaml`（数据库、Redis、支付、邮件）
- `server/uploads/`（牌图、已上传文件，尤其 `uploads/decks/`）

正式目录第一次使用时，`config.yaml` 要自己放进去。脚本发现缺这个文件会提醒，不会代写。

App 和后台是同一个 Go 二进制。管理端是静态文件，由线上 Nginx 提供。

## 编完之后

1. 看脚本打印的 `file` 结果，确认是 Linux amd64。
2. 确认两个目录里都有 `admin/index.html`。
3. 测试目录同步到服务器的 `/home/goproject/tata-deploy`，只重启测试进程（`:7777`）。
4. 正式目录同步到服务器的 `/home/goproject/tata-prod`，只重启正式进程（`:7778`）。
5. 同步时不要覆盖两边的 `config.yaml` 和 `uploads/`。
6. 安卓下载先改 Nginx：把 `scripts/nginx-android-download.conf` 里的片段放进对应站点。正式回源端口看正式 `config.yaml` 的 `server.address`（当前是 `:6666`），测试是 `:7777`。`/_android_pkg/` 的 `alias` 要指到该环境的 `server/uploads/`。
7. 两边 `config.yaml` 补上 `server.clientMaxBodySize: "384MB"`、`server.readTimeout: "10m"`、`server.writeTimeout: "0"`。`upload.accelPrefix` 先留空，Go 会自己传文件并支持断点续传。
8. Nginx reload 且 `/_android_pkg/` 已生效后，再把 `upload.accelPrefix` 改成 `/_android_pkg` 并重启对应 Go 进程。这一步之后由 Nginx 直接发安装包。
