#!/bin/bash

# Vidora Docker 重新部署腳本
# 使用方式：./deploy.sh

set -e

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$SCRIPT_DIR"

echo "🛑 停止並移除舊容器..."
docker rm -f vidora 2>/dev/null && echo "✅ 舊容器已移除" || echo "ℹ️  無舊容器，略過"

echo ""
echo "🚀 啟動新容器..."
# 只發佈到回送位址：未啟用 Google 登入時，區網上的任何人都能使用完整 API。
# 已設定 VIDORA_GOOGLE_* 且要從其他裝置連線時，才改成 -p 8000:8000。
docker run -d \
  --name vidora \
  --platform linux/amd64 \
  --add-host=host.docker.internal:host-gateway \
  -p 127.0.0.1:8000:8000 \
  -v "$SCRIPT_DIR/data:/data" \
  --env-file "$SCRIPT_DIR/.env" \
  -e VIDORA_HOST=0.0.0.0 \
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
echo "🎉 完成！請前往 http://localhost:8000"
