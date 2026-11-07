#!/bin/sh
# First-time onboarding: single container -> blue-green stack (plan PR-12).
#
#   bluegreen-onboard.sh --dry-run    read-only inventory, changes nothing
#   bluegreen-onboard.sh              guided migration with explicit confirm
#
# The migration window is a one-time maintenance window — it does NOT inherit
# the everyday zero-downtime promise (schema upgrades run here). See
# docs/deploy/runbook.md section 1 for the preconditions checklist.
set -eu

LEGACY=${VIDORA_LEGACY_CONTAINER:-vidora}
COMPOSE_FILE=${VIDORA_COMPOSE_FILE:-compose.bluegreen.yaml}
ENV_FILE=${VIDORA_ENV_FILE:-.env}
ACTIVE_COLOUR=${ONBOARD_ACTIVE_COLOUR:-blue}
DATA_TARGET=${ONBOARD_DATA_TARGET:-/data}
DRY=0
[ "${1:-}" = "--dry-run" ] && DRY=1

command -v docker >/dev/null 2>&1 || { echo "FAIL docker 不可用" >&2; exit 1; }
command -v docker >/dev/null 2>&1 || exit 1

echo "== 盤點（只讀） =="
if docker container inspect "$LEGACY" >/dev/null 2>&1; then
    echo "舊容器：$LEGACY"
    echo "映像：$(docker inspect -f '{{.Config.Image}}' "$LEGACY")"
    echo "掛載（來源 → 目標）："
    docker inspect -f '{{range .Mounts}}{{.Source}} -> {{.Destination}}{{"\n"}}{{end}}' "$LEGACY"
    echo "發佈埠：$(docker inspect -f '{{json .HostConfig.PortBindings}}' "$LEGACY")"
    echo "環境變數名稱（值已隱藏）："
    docker inspect -f '{{range .Config.Env}}{{.}}{{"\n"}}{{end}}' "$LEGACY" \
        | sed 's/=.*//' | sort | sed 's/^/  /'
    if docker inspect -f '{{json .Mounts}}' "$LEGACY" | grep -q docker.sock; then
        echo "⚠ 舊容器掛載了 docker.sock；請先釐清用途（更新機制互斥，見 runbook 第 7 節）"
    fi
    MOUNT_SOURCE=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "'"$DATA_TARGET"'"}}{{.Source}}{{end}}{{end}}' "$LEGACY")
    [ -n "$MOUNT_SOURCE" ] && echo "資料掛載來源：$MOUNT_SOURCE（藍綠沿用同一來源，不得改為猜測路徑）"
else
    echo "找不到舊容器 $LEGACY；如為全新安裝請直接使用 compose.bluegreen.yaml。"
fi
[ -f "$COMPOSE_FILE" ] && echo "compose 檔：$COMPOSE_FILE" || { echo "FAIL 缺少 $COMPOSE_FILE" >&2; exit 1; }
[ -f "$ENV_FILE" ] && echo "機密檔：$ENV_FILE" || echo "⚠ 找不到 $ENV_FILE（可先設定 VIDORA_ENV_FILE）"
if docker info >/dev/null 2>&1 && docker ps --format '{{.Names}}' | grep -q '^vidora-edge$'; then
    echo "⚠ edge 已在執行；導入似乎已完成。"
fi

[ "$DRY" -eq 1 ] && { echo "== dry-run 結束，未做任何變更 =="; exit 0; }

echo ""
echo "== 導入步驟 =="
echo "1. 停留舊容器（保留不刪，作回退）：docker stop $LEGACY"
echo "2. 以目前映像啟動藍綠（兩色同基線）＋edge＋看護"
echo "3. 登記現役顏色 $ACTIVE_COLOUR（vidora-deploy adopt）"
echo "4. 驗證：scripts/cutover-check.sh http://127.0.0.1:8000 <版本>"
echo ""
echo "回退：docker start $LEGACY && docker compose -f $COMPOSE_FILE down"
printf '輸入 MIGRATE 確認於維護窗口執行：'
read -r answer
[ "$answer" = "MIGRATE" ] || { echo "已取消，未做任何變更。"; exit 1; }

BASELINE_IMAGE=$(docker inspect -f '{{.Config.Image}}' "$LEGACY")
if docker container inspect "$LEGACY" >/dev/null 2>&1; then
    docker stop "$LEGACY"
fi

VIDORA_BLUE_IMAGE=${VIDORA_BLUE_IMAGE:-$BASELINE_IMAGE} \
VIDORA_GREEN_IMAGE=${VIDORA_GREEN_IMAGE:-$BASELINE_IMAGE} \
VIDORA_BLUE_ROLE=$( [ "$ACTIVE_COLOUR" = blue ] && echo active || echo candidate ) \
VIDORA_GREEN_ROLE=$( [ "$ACTIVE_COLOUR" = green ] && echo active || echo candidate ) \
VIDORA_ENV_FILE="$ENV_FILE" \
    docker compose -f "$COMPOSE_FILE" up -d

./scripts/zero-downtime-update.sh adopt "$ACTIVE_COLOUR"
echo "== 導入完成；請執行 cutover-check 與 runbook 第 1 節的驗證清單 =="
