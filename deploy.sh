#!/bin/bash

# Vidora Docker 首次安裝。既有部署請沿用原專案設定，見 README。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$SCRIPT_DIR"

if [ ! -f "$SCRIPT_DIR/.env" ]; then
  echo "❌ 請先建立 .env，設定原始 VIDORA_DATABASE_KEY、VIDORA_PUBLIC_ORIGIN 與 VIDORA_TRUSTED_PROXIES。"
  exit 1
fi
if [ ! -f "$SCRIPT_DIR/compose.yaml" ]; then
  echo "❌ 找不到官方 compose.yaml。請從部署目錄執行此腳本。"
  exit 1
fi
if ! docker info >/dev/null 2>&1; then
  echo "❌ 無法連線至 Docker，原有服務未變更。"
  exit 1
fi
if ! docker compose version >/dev/null 2>&1; then
  echo "❌ 找不到 Docker Compose，請先安裝 Docker Compose 外掛。"
  exit 1
fi

compose=(docker compose --env-file "$SCRIPT_DIR/.env")
target="$("${compose[@]}" config vidora | awk '
  /^  [^ ]/ { vidora = ($0 == "  vidora:") }
  vidora && /^    container_name:/ { gsub(/"/, "", $2); print $2 }
')"
if [[ ! "$target" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]]; then
  echo "❌ Vidora 服務需要有效的容器名稱。請檢查 Compose 設定。"
  exit 1
fi
existing="$("${compose[@]}" ps --all --quiet)"
standalone="$(docker container ls --all --quiet --filter "name=^/${target//./\\.}$")"
if [ -n "$existing" ] || [ -n "$standalone" ]; then
  echo "❌ 已有 Vidora 部署。請沿用原專案、資料掛載與金鑰，依 README 套用新版 Compose。"
  exit 1
fi

echo "📥 下載 Vidora 映像檔..."
"${compose[@]}" pull
echo "🚀 啟動 Vidora 與更新器..."
"${compose[@]}" up -d
"${compose[@]}" ps

echo "請透過 VIDORA_PUBLIC_ORIGIN 設定的 HTTPS 網址存取。完整管理員可到「系統更新」檢查新版。"
