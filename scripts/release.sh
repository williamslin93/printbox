#!/usr/bin/env bash
# 一键发布：bump 版本 → 交叉编译 arm64 → 构建镜像（version + latest 双标签）→ 打包 tar。
# 产物：printbox-<版本>-arm64.tar（内含 latest 标签，load 后可直接 docker compose up）
# 用法：./scripts/release.sh
set -euo pipefail

cd "$(dirname "$0")/.."

echo "==> bump 版本号"
NEW_VERSION=$(./scripts/bump-version.sh)
echo "    新版本: v${NEW_VERSION}"

echo "==> 交叉编译 arm64 二进制"
make build-arm64

echo "==> 构建 arm64 镜像（${NEW_VERSION} + latest 双标签）"
docker buildx build --platform linux/arm64 \
  --build-arg VERSION="${NEW_VERSION}" \
  -t "printbox:${NEW_VERSION}" -t "printbox:latest" \
  --load .

echo "==> 打包镜像（latest 标签）"
docker save printbox:latest | gzip > "printbox-${NEW_VERSION}-arm64.tar"
ls -lh "printbox-${NEW_VERSION}-arm64.tar"

echo ""
echo "✅ 发布完成: printbox-${NEW_VERSION}-arm64.tar"
echo "   部署：docker load -i printbox-${NEW_VERSION}-arm64.tar && cd 部署目录 && docker compose up -d"
