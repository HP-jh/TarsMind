#!/usr/bin/env bash
# 把 TarsMind 内嵌前端同步到网关仓库的 tarsmind_dist/（供网关 //go:embed 使用）。
# 用法: scripts/sync-to-gateway.sh /path/to/gitwork-v588
set -euo pipefail
GW="${1:?用法: sync-to-gateway.sh <网关仓库路径>}"
HERE="$(cd "$(dirname "$0")/.." && pwd)"
DEST="$GW/tarsmind_dist"
rm -rf "$DEST"
mkdir -p "$DEST"
cp -R "$HERE/internal/tmind/web/." "$DEST/"
cat > "$DEST/VERSION" <<VER
tarsmind $(grep -m1 '^const Version' "$HERE/internal/tmind/model.go" | sed 's/.*"\(.*\)".*/\1/')
VER
echo "已同步 TarsMind 前端到 $DEST（$(find "$DEST" -type f | wc -l) 个文件）"
echo "网关侧接线提示：注册 /tarsmind/ 静态入口（读取 tarsmind_dist）+ /api/tarsmind/* 适配路由，并设置 TARS_MIND_EMBED=1 注入身份头。"
