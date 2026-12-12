#!/bin/sh
# 交叉编译六个平台并发布到 GitHub 与 Gitee。
# 用法: scripts/release.sh v0.1.0
# 环境变量: GITEE_TOKEN(发布 Gitee 必需)、UPAGT_GITEE_REPO(默认 fengzhi09/upagt)
set -eu

tag="${1:?用法: scripts/release.sh <tag>}"
version="${tag#v}"
dist="dist"
rm -rf "$dist"
mkdir -p "$dist"

command -v zip >/dev/null 2>&1 || { echo "需要 zip 命令来打包 Windows 产物" >&2; exit 1; }

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  os="${target%/*}"
  arch="${target#*/}"
  name="upagt_${version}_${os}_${arch}"
  mkdir -p "$dist/$name"
  bin="upagt"
  if [ "$os" = windows ]; then
    bin="upagt.exe"
  fi
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -ldflags "-s -w -X main.version=$version" -o "$dist/$name/$bin" .
  if [ "$os" = windows ]; then
    ( cd "$dist/$name" && zip -qr "../$name.zip" "$bin" )
  else
    tar -czf "$dist/$name.tar.gz" -C "$dist/$name" "$bin"
  fi
  rm -rf "$dist/$name"
done
( cd "$dist" && sha256sum *.tar.gz *.zip > checksums.txt )

echo "产物:"
ls -1 "$dist"

if command -v gh >/dev/null 2>&1; then
  gh release create "$tag" "$dist"/*.tar.gz "$dist"/*.zip "$dist/checksums.txt" \
    --title "$tag" --notes "upagt $version"
else
  echo "未找到 gh,跳过 GitHub 发布"
fi

if [ -n "${GITEE_TOKEN:-}" ]; then
  gitee_repo="${UPAGT_GITEE_REPO:-fengzhi09/upagt}"
  body=$(printf '{"access_token":"%s","tag_name":"%s","name":"%s","body":"upagt %s","target_commitish":"main"}' \
    "$GITEE_TOKEN" "$tag" "$tag" "$version")
  rel=$(curl -fsSL -X POST -H "Content-Type: application/json" -d "$body" \
    "https://gitee.com/api/v5/repos/$gitee_repo/releases")
  id=$(printf '%s' "$rel" | grep -o '"id":[0-9]*' | head -1 | cut -d: -f2)
  [ -n "$id" ] || { echo "Gitee 创建 release 失败" >&2; exit 1; }
  for f in "$dist"/*.tar.gz "$dist"/*.zip "$dist/checksums.txt"; do
    curl -fsSL -X POST -F "access_token=$GITEE_TOKEN" -F "file=@$f" \
      "https://gitee.com/api/v5/repos/$gitee_repo/releases/$id/attach_files" >/dev/null
  done
  echo "已发布到 Gitee: $gitee_repo $tag"
else
  echo "未设置 GITEE_TOKEN,跳过 Gitee 发布"
fi
