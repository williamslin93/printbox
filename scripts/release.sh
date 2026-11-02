#!/usr/bin/env bash
# 一键发布：bump 版本 → 交叉编译 arm64 → 构建镜像（version + latest 双标签）→ 打包 tar → 推送 tag + 上传 release。
# 产物：printbox-<版本>-arm64.tar（内含 latest 标签，load 后可直接 docker compose up）
# 用法：./scripts/release.sh [--skip-upload]
#   --skip-upload  只本地构建打包，不推送 GitHub（用于无网络或未配置 gh 时）
set -euo pipefail

cd "$(dirname "$0")/.."

SKIP_UPLOAD=0
for arg in "$@"; do
  case "$arg" in
    --skip-upload) SKIP_UPLOAD=1 ;;
  esac
done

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

if [ "$SKIP_UPLOAD" = "1" ]; then
  echo ""
  echo "✅ 本地发布完成（未上传）: printbox-${NEW_VERSION}-arm64.tar"
  exit 0
fi

echo "==> 推送 tag 并上传 release"
git add VERSION
git commit -m "release: v${NEW_VERSION}" --no-verify 2>/dev/null || true
git tag "v${NEW_VERSION}"
git push origin "v${NEW_VERSION}"

gh release create "v${NEW_VERSION}" "printbox-${NEW_VERSION}-arm64.tar" \
  --title "PrintBox v${NEW_VERSION}" \
  --notes "ARM 边缘设备自助打印服务镜像包

## 部署
\`\`\`bash
docker load -i printbox-${NEW_VERSION}-arm64.tar
docker compose up -d   # 使用仓库内 docker-compose.yml
\`\`\`

## 下载（NAS 上直接拉取）
\`\`\`bash
# 私有仓库需带 token 下载
curl -L -H 'Authorization: token <你的PAT>' \\
  -o printbox-${NEW_VERSION}-arm64.tar \\
  https://github.com/$(git remote get-url origin | sed 's|.*github.com[/:]\([^/]*\)/\([^/.]*\).*|\1/\2|')/releases/download/v${NEW_VERSION}/printbox-${NEW_VERSION}-arm64.tar
\`\`\`
"

echo ""
echo "✅ 发布完成: v${NEW_VERSION}"
echo "   镜像包: printbox-${NEW_VERSION}-arm64.tar"
echo "   下载: https://github.com/$(git remote get-url origin | sed 's|.*github.com[/:]\([^/]*\)/\([^/.]*\).*|\1/\2|')/releases/download/v${NEW_VERSION}/printbox-${NEW_VERSION}-arm64.tar"
