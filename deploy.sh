#!/bin/bash

# Vidora Docker 首次安裝腳本（既有部署請使用管理員 Docker 更新或 ./upgrade.sh 低停機升級）
# 使用方式：./deploy.sh

set -e

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$SCRIPT_DIR"

if [ ! -f "$SCRIPT_DIR/.env" ]; then
  echo "❌ 請先建立 .env，設定原始 VIDORA_DATABASE_KEY、VIDORA_PUBLIC_ORIGIN 與 VIDORA_TRUSTED_PROXIES。"
  exit 1
fi

# Existing deployments must retain their actual mounts, networks and settings.
# Do not delete them and recreate a guessed configuration from this directory.
if ! docker info >/dev/null 2>&1; then
  echo "❌ 無法連線至 Docker，原有服務未變更。"
  exit 1
fi
if docker container inspect vidora >/dev/null 2>&1; then
  echo "❌ 已有 vidora 容器；此腳本僅供首次安裝，不會停止或刪除既有部署。"
  echo "請使用管理員後台的 Docker 更新；首次啟用 updater 時，請以原有 Compose 設定加入 compose.updates.yaml，保留原始掛載與金鑰。"
  exit 1
fi

echo "📥 下載映像檔（失敗時不會變更既有服務）..."
docker pull --platform linux/amd64 es94111/vidora:latest

echo ""
echo "🚀 啟動新容器..."
# 僅發佈至回送位址，必須透過設定好的 HTTPS 代理存取。
# .env 必須含外部資料庫金鑰、PUBLIC_ORIGIN 與精確的 TRUSTED_PROXIES。
# 既有明碼資料必須先停機離線轉換；不要重新產生已有資料的金鑰。
docker run -d \
  --name vidora \
  --platform linux/amd64 \
  --add-host=host.docker.internal:host-gateway \
  -p 127.0.0.1:8000:8000 \
  -v "$SCRIPT_DIR/data:/data" \
  --env-file "$SCRIPT_DIR/.env" \
  -e VIDORA_HOST=0.0.0.0 \
  -e VIDORA_DATA_DIR=/data \
  es94111/vidora:latest

echo ""
echo "⏳ 等待啟動..."
sleep 3

echo ""
echo "📋 容器狀態："
docker ps --filter name=vidora

echo ""
echo "📜 最新 Logs："
docker logs vidora --tail 5

echo ""
echo "請確認容器健康狀態，並透過 VIDORA_PUBLIC_ORIGIN 設定的 HTTPS 網址存取。"
