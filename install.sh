#!/bin/sh
# upagt 安装脚本
#   GitHub: curl -fsSL https://raw.githubusercontent.com/fengzhi09/upagt/main/install.sh | sh
#   Gitee:  curl -fsSL https://gitee.com/fengzhi09/upagt/raw/main/install.sh | sh
set -eu

REPO="${UPAGT_REPO:-fengzhi09/upagt}"
GITEE_REPO="${UPAGT_GITEE_REPO:-fengzhi09/upagt}"
INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/bin}"
VERSION="${UPAGT_VERSION:-}"

log() { printf '%s\n' "$*"; }
die() { printf '错误: %s\n' "$*" >&2; exit 1; }

os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
case "$os" in
  linux) os=linux ;;
  darwin) os=darwin ;;
  mingw*|msys*|cygwin*) os=windows ;;
  *) die "不支持的操作系统: $os" ;;
esac
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) die "不支持的架构: $arch" ;;
esac

if [ -z "$VERSION" ]; then
  VERSION=$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" 2>/dev/null \
    | sed -n 's/.*"tag_name": *"v\{0,1\}\([^"]*\)".*/\1/p' | head -1 || true)
fi
if [ -z "$VERSION" ]; then
  VERSION=$(curl -fsSL "https://gitee.com/api/v5/repos/$GITEE_REPO/releases/latest" 2>/dev/null \
    | sed -n 's/.*"tag_name": *"v\{0,1\}\([^"]*\)".*/\1/p' | head -1 || true)
fi
[ -n "$VERSION" ] || die "无法获取最新版本,请用 UPAGT_VERSION 指定"
VERSION="${VERSION#v}"

if [ "$os" = windows ]; then
  asset="upagt_${VERSION}_windows_${arch}.zip"
else
  asset="upagt_${VERSION}_${os}_${arch}.tar.gz"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

base="${UPAGT_BASE:-https://github.com/$REPO/releases/download/v$VERSION}"
if ! curl -fsSL -o "$tmp/$asset" "$base/$asset"; then
  if [ -n "${UPAGT_BASE:-}" ]; then
    die "下载失败: $base/$asset"
  fi
  base="https://gitee.com/$GITEE_REPO/releases/download/v$VERSION"
  curl -fsSL -o "$tmp/$asset" "$base/$asset" || die "下载失败: $base/$asset"
fi
curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt" || die "下载校验文件失败"

expected=$(awk -v a="$asset" '{n=$NF; if (n == a || n == "./" a) { print $1; exit } }' "$tmp/checksums.txt")
[ -n "$expected" ] || die "校验文件里没有 $asset"
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum "$tmp/$asset" | awk '{print $1}')
elif command -v shasum >/dev/null 2>&1; then
  actual=$(shasum -a 256 "$tmp/$asset" | awk '{print $1}')
else
  die "需要 sha256sum 或 shasum"
fi
[ "$expected" = "$actual" ] || die "sha256 不一致"

if [ "$os" = windows ]; then
  command -v unzip >/dev/null 2>&1 || die "需要 unzip"
  unzip -o -q "$tmp/$asset" -d "$tmp" || die "解压失败"
else
  tar -xzf "$tmp/$asset" -C "$tmp" || die "解压失败"
fi

bin=upagt
if [ "$os" = windows ]; then
  bin=upagt.exe
fi

mkdir -p "$INSTALL_DIR"
cp "$tmp/$bin" "$INSTALL_DIR/$bin"
chmod 0755 "$INSTALL_DIR/$bin"
log "已安装 upagt $VERSION 到 $INSTALL_DIR/$bin"
case ":$PATH:" in
  *":$INSTALL_DIR:"*) ;;
  *) log "提示:把 $INSTALL_DIR 加入 PATH" ;;
esac
