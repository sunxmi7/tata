#!/usr/bin/env bash
# 只编本仓库的后台、管理端和 App 接口文档，拷到正式目录。
# 不碰测试目录。不覆盖 config.yaml，不动 uploads，不重启进程，不往远端发。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
PROD_DEPLOY="${TATA_DEPLOY_PROD:-$ROOT/../tata-prod}"

usage() {
  cat <<EOF
用法: $(basename "$0") [选项]

只打包本仓库代码，拷到正式目录:
  正式  $PROD_DEPLOY

环境变量 TATA_DEPLOY_PROD 可改正式目录。

选项:
  --all       后台 + 管理端 + App 接口文档（默认）
  --server    只编 Linux amd64 二进制
  --admin     只编管理端并同步静态资源
  --docs      只拷 docs/openapi-app.yaml
  --prod-dir DIR
              指定正式目录。目录不存在时会新建
  -h, --help  看这一段

不会做的事:
  不拷到测试目录
  不改正式目录下的 server/manifest/config/config.yaml
  不碰 server/uploads/
  不重启本机进程，也不往远端发
EOF
}

args=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    -h|--help)
      usage
      exit 0
      ;;
    --test|--test-dir|--deploy)
      echo "这个脚本只打正式环境，不要传 $1" >&2
      usage >&2
      exit 2
      ;;
    --prod)
      shift
      ;;
    *)
      args+=("$1")
      shift
      ;;
  esac
done

exec "$SCRIPT_DIR/package-deploy.sh" --prod "${args[@]}"
