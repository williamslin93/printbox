#!/usr/bin/env bash
# 版本号 patch 位自动 +1，并写回 VERSION 文件。
# 用法：./scripts/bump-version.sh  （输出新版本号）
set -euo pipefail

cd "$(dirname "$0")/.."

VERSION=$(cat VERSION | tr -d '[:space:]')
MAJOR=$(echo "$VERSION" | cut -d. -f1)
MINOR=$(echo "$VERSION" | cut -d. -f2)
PATCH=$(echo "$VERSION" | cut -d. -f3)

NEW="$MAJOR.$MINOR.$((PATCH + 1))"
echo "$NEW" > VERSION
echo "$NEW"
