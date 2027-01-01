#!/usr/bin/env bash
# 编一次后台、管理端和 App 接口文档，只拷到正式目录。
# 不碰测试目录。不覆盖 config.yaml，不动 uploads，不重启进程，不往远端发。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PROD_DEPLOY="${TATA_DEPLOY_PROD:-$ROOT/../tata-prod}"
GOPROXY_VALUE="${GOPROXY:-https://proxy.golang.org,direct}"

DO_SERVER=0
DO_ADMIN=0
DO_DOCS=0
HAVE_PART=0

usage() {
  cat <<EOF
用法: $(basename "$0") [选项]

默认编一次，只拷到正式目录:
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

while [[ $# -gt 0 ]]; do
  case "$1" in
    --all) DO_SERVER=1; DO_ADMIN=1; DO_DOCS=1; HAVE_PART=1; shift ;;
    --server) DO_SERVER=1; HAVE_PART=1; shift ;;
    --admin) DO_ADMIN=1; HAVE_PART=1; shift ;;
    --docs) DO_DOCS=1; HAVE_PART=1; shift ;;
    --prod-dir)
      PROD_DEPLOY="${2:?--prod-dir 后面要跟目录}"
      shift 2
      ;;
    --test|--test-dir|--deploy)
      echo "这个脚本只打正式环境，不要传 $1" >&2
      usage >&2
      exit 2
      ;;
    -h|--help) usage; exit 0 ;;
    *)
      echo "未知参数: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [[ $HAVE_PART -eq 0 ]]; then
  DO_SERVER=1
  DO_ADMIN=1
  DO_DOCS=1
fi

abspath() {
  local dir="$1"
  (cd "$dir" && pwd)
}

created=0
if [[ ! -d "$PROD_DEPLOY" ]]; then
  mkdir -p "$PROD_DEPLOY"
  created=1
fi
PROD_DEPLOY="$(abspath "$PROD_DEPLOY")"

echo "仓库: $ROOT"
echo "正式: $PROD_DEPLOY"
if [[ $created -eq 1 ]]; then
  echo "已新建正式目录: $PROD_DEPLOY"
  echo "这里还没有 config.yaml 和 uploads，脚本不会生成它们。"
fi

copy_to_prod() {
  local rel="$1" src="$2"
  mkdir -p "$PROD_DEPLOY/$(dirname "$rel")"
  if [[ -d "$src" ]]; then
    mkdir -p "$PROD_DEPLOY/$rel"
    rsync -a --delete --exclude '*.zip' --exclude 'config.js' "$src"/ "$PROD_DEPLOY/$rel"/
  else
    cp "$src" "$PROD_DEPLOY/$rel"
  fi
  echo "  $PROD_DEPLOY/$rel"
}

package_server() {
  local tmp
  command -v go >/dev/null || { echo "需要 go" >&2; exit 1; }
  tmp="$(mktemp -t tata-linux-amd64.XXXXXX)"
  echo "编译 Linux amd64 二进制…"
  (
    cd "$ROOT/server"
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOPROXY="$GOPROXY_VALUE" \
      go build -trimpath -ldflags "-s -w" -o "$tmp" ./cmd/tata
  )
  echo "二进制:"
  copy_to_prod "server/tata-linux-amd64" "$tmp"
  rm -f "$tmp"
  chmod +x "$PROD_DEPLOY/server/tata-linux-amd64"
  ls -lh "$PROD_DEPLOY/server/tata-linux-amd64"
  file "$PROD_DEPLOY/server/tata-linux-amd64"
  echo "提醒: 重启前确认已配置 TATA_JWT_SECRET 或 config.yaml 的 jwt.secret，否则服务拒绝启动（见 docs/package-deploy.md）。"
}

package_admin() {
  local dist
  command -v pnpm >/dev/null || { echo "需要 pnpm" >&2; exit 1; }
  dist="$ROOT/admin/apps/web-antd/dist"
  echo "编译管理端 @vben/web-antd…"
  (
    cd "$ROOT/admin"
    pnpm run build:antd
  )
  if [[ ! -f "$dist/index.html" ]]; then
    echo "管理端产物缺少 index.html: $dist" >&2
    exit 1
  fi
  echo "同步管理端静态资源（会删掉目标里多出来的旧文件）…"
  copy_to_prod "admin" "$dist"
}

package_docs() {
  local src="$ROOT/docs/openapi-app.yaml"
  if [[ ! -f "$src" ]]; then
    echo "缺少 $src" >&2
    exit 1
  fi
  echo "App 接口文档:"
  copy_to_prod "docs/openapi-app.yaml" "$src"
}

[[ $DO_SERVER -eq 1 ]] && package_server
[[ $DO_ADMIN -eq 1 ]] && package_admin
[[ $DO_DOCS -eq 1 ]] && package_docs

echo
echo "完成。config.yaml 和 uploads 都没动。"
if [[ ! -f "$PROD_DEPLOY/server/manifest/config/config.yaml" ]]; then
  echo "提醒: $PROD_DEPLOY 还没有 server/manifest/config/config.yaml"
fi
echo "本机进程没重启。把正式目录同步到服务器后再重启正式进程。"
