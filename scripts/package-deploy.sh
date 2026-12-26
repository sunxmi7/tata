#!/usr/bin/env bash
# 编一次后台、管理端和 App 接口文档，再拷到测试目录和正式目录。
# 两份产物相同。不覆盖任何环境的 config.yaml，不动 uploads，不重启进程，不往远端发。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TEST_DEPLOY="${TATA_DEPLOY:-$ROOT/../tata-deploy}"
PROD_DEPLOY="${TATA_DEPLOY_PROD:-$ROOT/../tata-prod}"
GOPROXY_VALUE="${GOPROXY:-https://proxy.golang.org,direct}"

DO_SERVER=0
DO_ADMIN=0
DO_DOCS=0
HAVE_PART=0
DO_TEST=0
DO_PROD=0
HAVE_ENV=0
SINGLE=""

usage() {
  cat <<EOF
用法: $(basename "$0") [选项]

默认编一次，同时拷到测试和正式两个目录:
  测试  $TEST_DEPLOY
  正式  $PROD_DEPLOY

环境变量 TATA_DEPLOY、TATA_DEPLOY_PROD 可改这两个目录。

选项:
  --all       后台 + 管理端 + App 接口文档（默认）
  --server    只编 Linux amd64 二进制
  --admin     只编管理端并同步静态资源
  --docs      只拷 docs/openapi-app.yaml
  --test      只拷到测试目录
  --prod      只拷到正式目录
  --test-dir DIR
              指定测试目录
  --prod-dir DIR
              指定正式目录。目录不存在时会新建
  --deploy DIR
              只拷到这一个目录，并且该目录必须已经存在
  -h, --help  看这一段

不会做的事:
  不改任一目录下的 server/manifest/config/config.yaml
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
    --test) DO_TEST=1; HAVE_ENV=1; shift ;;
    --prod) DO_PROD=1; HAVE_ENV=1; shift ;;
    --test-dir)
      TEST_DEPLOY="${2:?--test-dir 后面要跟目录}"
      shift 2
      ;;
    --prod-dir)
      PROD_DEPLOY="${2:?--prod-dir 后面要跟目录}"
      shift 2
      ;;
    --deploy)
      SINGLE="${2:?--deploy 后面要跟目录}"
      HAVE_ENV=1
      shift 2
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

if [[ $HAVE_ENV -eq 0 ]]; then
  DO_TEST=1
  DO_PROD=1
fi

abspath() {
  local dir="$1"
  (cd "$dir" && pwd)
}

TARGETS=()
TARGET_NAMES=()

add_existing() {
  local name="$1" dir="$2"
  if [[ ! -d "$dir" ]]; then
    echo "目标目录不存在: $dir" >&2
    echo "这个目录需要已经存在。脚本不会新建它，避免漏掉 config.yaml。" >&2
    exit 1
  fi
  TARGETS+=("$(abspath "$dir")")
  TARGET_NAMES+=("$name")
}

add_prod() {
  local dir="$1" created=0
  if [[ ! -d "$dir" ]]; then
    mkdir -p "$dir"
    created=1
  fi
  dir="$(abspath "$dir")"
  TARGETS+=("$dir")
  TARGET_NAMES+=("正式")
  if [[ $created -eq 1 ]]; then
    echo "已新建正式目录: $dir"
    echo "这里还没有 config.yaml 和 uploads，脚本不会生成它们。"
  fi
}

if [[ -n "$SINGLE" ]]; then
  add_existing "指定目录" "$SINGLE"
else
  [[ $DO_TEST -eq 1 ]] && add_existing "测试" "$TEST_DEPLOY"
  [[ $DO_PROD -eq 1 ]] && add_prod "$PROD_DEPLOY"
fi

echo "仓库: $ROOT"
for i in "${!TARGETS[@]}"; do
  echo "${TARGET_NAMES[$i]}: ${TARGETS[$i]}"
done

copy_to_targets() {
  local rel="$1" src="$2"
  local dest
  for dest in "${TARGETS[@]}"; do
    mkdir -p "$dest/$(dirname "$rel")"
    if [[ -d "$src" ]]; then
      mkdir -p "$dest/$rel"
      rsync -a --delete --exclude '*.zip' --exclude 'config.js' "$src"/ "$dest/$rel"/
    else
      cp "$src" "$dest/$rel"
    fi
    echo "  $dest/$rel"
  done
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
  copy_to_targets "server/tata-linux-amd64" "$tmp"
  rm -f "$tmp"
  local dest
  for dest in "${TARGETS[@]}"; do
    chmod +x "$dest/server/tata-linux-amd64"
  done
  ls -lh "${TARGETS[0]}/server/tata-linux-amd64"
  file "${TARGETS[0]}/server/tata-linux-amd64"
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
  copy_to_targets "admin" "$dist"
}

package_docs() {
  local src="$ROOT/docs/openapi-app.yaml"
  if [[ ! -f "$src" ]]; then
    echo "缺少 $src" >&2
    exit 1
  fi
  echo "App 接口文档:"
  copy_to_targets "docs/openapi-app.yaml" "$src"
}

[[ $DO_SERVER -eq 1 ]] && package_server
[[ $DO_ADMIN -eq 1 ]] && package_admin
[[ $DO_DOCS -eq 1 ]] && package_docs

echo
echo "完成。config.yaml 和 uploads 都没动。"
for dest in "${TARGETS[@]}"; do
  if [[ ! -f "$dest/server/manifest/config/config.yaml" ]]; then
    echo "提醒: $dest 还没有 server/manifest/config/config.yaml"
  fi
done
echo "本机进程没重启。把对应目录同步到服务器后再重启那一个环境的进程。"
