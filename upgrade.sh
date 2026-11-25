#!/bin/bash

# Vidora 低停機升級腳本（首次安裝請使用 deploy.sh）
#
# 取代「刪映像 → 重拉 → 重建容器」的手動流程，把無法連線的空窗縮到約 1～3 秒：
# 1. 先下載新映像（舊容器全程持續服務，下載時間不計入停機）。
# 2. 以新映像「預建」暫名容器（Docker 於 start 才綁定已發佈連接埠，
#    預建容器與執行中的舊容器共用同一組 port 設定不會衝突）。
# 3. 交接：stop 舊（優雅排水）→ rename 交換名稱 → start 新。
# 4. 以 /healthz 確認就緒；失敗自動還原原容器。
#
# 交接順序與管理員更新（internal/updater 的 performUpdate）一致：預建 →
# 停舊 → rename 交換 → start。差異僅在網路端點：本腳本於預建時先接好網路
# （形態驗證已拒絕固定 IP／自訂別名，交接前接上不衝突），updater 則保留
# 原端點設定並在舊容器解除連線後才掛上，避免固定位址重複佔用。
#
# 僅支援標準部署形態（見 README「以 Docker 執行」）：容器 VIDORA_CONTAINER_NAME
# （預設 vidora）、僅發佈 127.0.0.1:8000:8000、/data 由單一可寫入的 bind mount
# 或 named volume 覆蓋、網路無固定 IP／自訂別名。形態不符時腳本會拒絕並完全
# 不變更既有服務，請改用管理員後台的 Docker 更新。
#
# 使用方式：
#   ./upgrade.sh                                          # 升級到 ${VIDORA_DOCKER_IMAGE:-es94111/vidora:latest}
#   VIDORA_DOCKER_IMAGE=es94111/vidora:v1.72.0 ./upgrade.sh
#
# 不會建立資料備份。升級前請自行備份，並確認沒有備份／還原工作正在執行。
# 自動還原僅適用新版尚未寫入資料庫 schema 的情況：含 schema 遷移的版本無法
# 以舊映像自動還原（舊程式遇到較新的資料庫會保守拒啟），跨版本回滾需保留
# 前版映像與升級前資料備份（見 AGENTS.md「回滾意識」）。
# 停止的舊容器排水期間（進行中請求最長再等 ShutdownTimeout 10 秒）仍會有短暫中斷。

set -euo pipefail

IMAGE="${VIDORA_DOCKER_IMAGE:-es94111/vidora:latest}"
NAME="${VIDORA_CONTAINER_NAME:-vidora}"
STAMP="$(date +%s)-$$"
NEXT="${NAME}-vidora-next-${STAMP}"
BACKUP="${NAME}-vidora-backup-${STAMP}"
HEALTH_URL="http://127.0.0.1:8000/healthz"

fail() {
  echo "❌ $1"
  exit 1
}

# ref 的 repository 部分（去掉 tag 與 @sha256:… digest；支援 registry:port/repo 形式）。
image_repo() {
  local ref tail
  ref="${1%%@*}"
  tail="${ref##*/}"
  case "$tail" in
    *:*) echo "${ref%:*}" ;;
    *) echo "$ref" ;;
  esac
}

command -v docker >/dev/null 2>&1 || fail "找不到 docker 指令。"
docker info >/dev/null 2>&1 || fail "無法連線至 Docker，既有服務未變更。"
docker container inspect "$NAME" >/dev/null 2>&1 || fail "找不到容器 ${NAME}，既有服務未變更；首次安裝請使用 deploy.sh。"

inspect() {
  docker container inspect --format "$1" "$NAME"
}

[ "$(inspect '{{.State.Running}}')" = "true" ] || fail "容器 $NAME 未在執行，請先恢復服務再升級。"

OLD_ID="$(inspect '{{.Id}}')"
SHORT_ID="${OLD_ID:0:12}"
OLD_IMAGE="$(inspect '{{.Image}}')"

# ---- 形態驗證：不符即拒絕，不猜測既有掛載與網路設定 ----

PORTS="$(inspect '{{json .HostConfig.PortBindings}}')"
if [ "$PORTS" != '{"8000/tcp":[{"HostIp":"127.0.0.1","HostPort":"8000"}]}' ]; then
  fail "容器連接埠設定不是標準形態（127.0.0.1:8000:8000）：${PORTS}；請改用管理員後台的 Docker 更新。"
fi

MOUNTS="$(inspect '{{range .Mounts}}{{.Type}}|{{.Name}}|{{.Source}}|{{.Destination}}|{{.RW}}{{println}}{{end}}')"
MOUNT_COUNT="$(printf '%s' "$MOUNTS" | grep -c . || true)"
[ "$MOUNT_COUNT" = "1" ] || fail "容器掛載數量為 ${MOUNT_COUNT}（標準形態僅一個 /data 掛載）；請改用管理員後台的 Docker 更新。"
IFS='|' read -r MOUNT_TYPE MOUNT_NAME MOUNT_SOURCE MOUNT_DEST MOUNT_RW <<<"$(printf '%s' "$MOUNTS" | head -1)"
[ "$MOUNT_DEST" = "/data" ] || fail "資料掛載目的地是 ${MOUNT_DEST}（標準形態為 /data）；請改用管理員後台的 Docker 更新。"
[ "$MOUNT_RW" = "true" ] || fail "資料掛載為唯讀；請改用管理員後台的 Docker 更新。"
case "$MOUNT_TYPE" in
  bind | volume) ;;
  *) fail "資料掛載型態 $MOUNT_TYPE 不受支援；請改用管理員後台的 Docker 更新。" ;;
esac

GUARDS="$(inspect '{{.HostConfig.AutoRemove}}|{{json .HostConfig.VolumesFrom}}|{{json .HostConfig.Links}}|{{.HostConfig.ContainerIDFile}}')"
case "$GUARDS" in
  "false|null|null|" | "false|null|[]|" | "false|[]|null|" | "false|[]|[]|") ;;
  *) fail "容器設定（AutoRemove／VolumesFrom／Links）不支援安全升級：${GUARDS}；請改用管理員後台的 Docker 更新。" ;;
esac

NETWORK_MODE="$(inspect '{{.HostConfig.NetworkMode}}')"
case "$NETWORK_MODE" in
  host | none | container:*) fail "網路模式 $NETWORK_MODE 不支援安全升級；請改用管理員後台的 Docker 更新。" ;;
esac

# shellcheck disable=SC2016 # Go template 的 $name 不做 shell 展開
NETWORKS="$(inspect '{{range $name, $net := .NetworkSettings.Networks}}{{println $name}}{{end}}' | sed '/^[[:space:]]*$/d' | sort)"
[ -n "$NETWORKS" ] || fail "找不到容器網路設定；請改用管理員後台的 Docker 更新。"

NETWORKS_JSON="$(inspect '{{json .NetworkSettings.Networks}}')"
if printf '%s' "$NETWORKS_JSON" | grep -qE '"(IPv4Address|IPv6Address)":"[^"]'; then
  fail "容器網路使用固定 IP，升級交接可能造成位址衝突；請改用管理員後台的 Docker 更新。"
fi

# shellcheck disable=SC2016 # Go template 的 $name 不做 shell 展開
while IFS= read -r alias; do
  [ -z "$alias" ] && continue
  case "$alias" in
    "$NAME" | "$OLD_ID" | "$SHORT_ID") ;;
    *) fail "容器網路有自訂別名 ${alias}，重建後不會保留；請改用管理員後台的 Docker 更新。" ;;
  esac
done <<<"$(inspect '{{range $name, $net := .NetworkSettings.Networks}}{{range .Aliases}}{{println .}}{{end}}{{end}}')"

EXTRA_HOSTS="$(inspect '{{json .HostConfig.ExtraHosts}}')"
ADD_HOST=()
case "$EXTRA_HOSTS" in
  "null" | "[]") ;;
  '["host.docker.internal:host-gateway"]') ADD_HOST=(--add-host=host.docker.internal:host-gateway) ;;
  *) fail "容器額外主機設定不受支援：${EXTRA_HOSTS}；請改用管理員後台的 Docker 更新。" ;;
esac

RESTART="$(inspect '{{.HostConfig.RestartPolicy.Name}}')"
case "$RESTART" in
  no | always | unless-stopped | on-failure) ;;
  *) fail "重啟策略 $RESTART 不受支援；請改用管理員後台的 Docker 更新。" ;;
esac
RETRY="$(inspect '{{.HostConfig.RestartPolicy.MaximumRetryCount}}')"
RESTART_ARG="$RESTART"
if [ "$RESTART" = "on-failure" ] && [ "${RETRY:-0}" -gt 0 ] 2>/dev/null; then
  RESTART_ARG="on-failure:$RETRY"
fi

STOP_TIMEOUT="$(inspect '{{.Config.StopTimeout}}')"
case "$STOP_TIMEOUT" in
  '' | '<nil>') STOP_TIMEOUT="" ;;
  *[!0-9]*) fail "停止寬限 $STOP_TIMEOUT 不受支援；請改用管理員後台的 Docker 更新。" ;;
esac

# ---- 覆寫檢查：重建會還原成映像預設值的設定一律拒絕，不默默改掉 ----

image_field() {
  docker image inspect --format "$1" "$OLD_IMAGE"
}

# shellcheck disable=SC2016 # Go template 的欄位名不做 shell 展開
for field in Cmd Entrypoint User WorkingDir Healthcheck; do
  if [ "$(inspect "{{json .Config.$field}}")" != "$(image_field "{{json .Config.$field}}")" ]; then
    fail "容器覆寫了 $field，重建會還原成映像預設值；請改用管理員後台的 Docker 更新。"
  fi
done

HOSTNAME_VALUE="$(inspect '{{.Config.Hostname}}')"
case "$HOSTNAME_VALUE" in
  '' | "$SHORT_ID") ;;
  *) fail "容器設有自訂 Hostname（${HOSTNAME_VALUE}），重建後不會保留；請改用管理員後台的 Docker 更新。" ;;
esac

# shellcheck disable=SC2016 # Go template 的欄位名不做 shell 展開
for field in Devices CapAdd CapDrop Sysctls Tmpfs; do
  value="$(inspect "{{json .HostConfig.$field}}")"
  case "$value" in
    null | '[]' | '{}') ;;
    *) fail "容器設定了 $field（${value}），重建不會保留；請改用管理員後台的 Docker 更新。" ;;
  esac
done
for flag in Privileged ReadonlyRootfs; do
  [ "$(inspect "{{.HostConfig.$flag}}")" = "false" ] ||
    fail "容器啟用了 $flag，重建不會保留；請改用管理員後台的 Docker 更新。"
done

LOG_CONFIG="$(inspect '{{json .HostConfig.LogConfig}}')"
case "$LOG_CONFIG" in
  '{"Type":"","Config":{}}' | '{"Type":"json-file","Config":{}}' | '{"Type":"local","Config":{}}') ;;
  *) fail "容器日誌設定不是標準形態：${LOG_CONFIG}；請改用管理員後台的 Docker 更新。" ;;
esac

# ---- 映像檢查：同 repository、同平台；先下載，舊容器持續服務 ----

if [ "$(image_repo "$(inspect '{{.Config.Image}}')")" != "$(image_repo "$IMAGE")" ]; then
  fail "目標映像 $IMAGE 與執行中容器的 repository 不同；請確認 VIDORA_DOCKER_IMAGE。"
fi

PLATFORM="$(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$OLD_IMAGE" 2>/dev/null || true)"
[ -n "$PLATFORM" ] || fail "無法確認執行中映像的平台。"

echo "📥 下載新映像 ${IMAGE}（舊容器持續服務，不計入停機）..."
if ! docker pull --platform "$PLATFORM" "$IMAGE" >/dev/null 2>&1; then
  if docker image inspect "$IMAGE" >/dev/null 2>&1; then
    echo "⚠️ 無法從 registry 下載映像，改用本機已存在的 ${IMAGE}。"
  else
    fail "無法下載 ${IMAGE}，既有服務未變更。"
  fi
fi

NEW_IMAGE_ID="$(docker image inspect --format '{{.Id}}' "$IMAGE")"
if [ "$NEW_IMAGE_ID" = "$OLD_IMAGE" ]; then
  echo "✅ 目前容器已使用同一個映像檔，無需升級。"
  exit 0
fi

# ---- 預建暫名容器：此步驟失敗時舊容器完全未受影響 ----

CREATE=(docker create --name "$NEXT" --platform "$PLATFORM")
[ "$RESTART" != "no" ] && CREATE+=(--restart "$RESTART_ARG")
[ -n "$STOP_TIMEOUT" ] && CREATE+=(--stop-timeout "$STOP_TIMEOUT")
[ ${#ADD_HOST[@]} -gt 0 ] && CREATE+=("${ADD_HOST[@]}")
CREATE+=(-p 127.0.0.1:8000:8000)
if [ "$MOUNT_TYPE" = "bind" ]; then
  CREATE+=(--mount "type=bind,source=$MOUNT_SOURCE,destination=/data")
else
  CREATE+=(--mount "type=volume,source=$MOUNT_NAME,destination=/data")
fi

# 環境變數沿用原容器（版本資訊類 VIDORA_VERSION／VIDORA_BUILD_COMMIT 由新
# 映像帶入；VIDORA_REVISION 是部署端覆寫，隨其他環境變數一併保留）。
while IFS= read -r entry; do
  [ -z "$entry" ] && continue
  case "${entry%%=*}" in
    VIDORA_VERSION | VIDORA_BUILD_COMMIT) ;;
    *) CREATE+=(--env "$entry") ;;
  esac
done <<<"$(inspect '{{range .Config.Env}}{{println .}}{{end}}')"

# 標籤沿用原容器（Compose 歸屬等），更新服務的操作標籤不沿用。
# shellcheck disable=SC2016 # Go template 的 $key/$value 不做 shell 展開
while IFS= read -r entry; do
  [ -z "$entry" ] && continue
  [ "${entry%%=*}" = "io.vidora.updater.operation" ] && continue
  CREATE+=(--label "$entry")
done <<<"$(inspect '{{range $key, $value := .Config.Labels}}{{printf "%s=%s\n" $key $value}}{{end}}')"

echo "🔧 預建新容器 ${NEXT}（尚未交接，不影響現有服務）..."
NEW_ID=""
# 交接前的任何失敗都不會動到既有服務；只需清掉預建的暫名容器。
cleanup_partial() {
  if [ "$?" -ne 0 ] && [ -z "${HANDOFF:-}" ] && [ -n "${NEW_ID:-}" ]; then
    docker rm -f "$NEW_ID" >/dev/null 2>&1 || true
  fi
}
trap cleanup_partial EXIT
NEW_ID="$("${CREATE[@]}" "$IMAGE")"
[ -n "$NEW_ID" ] || fail "預建新容器失敗；既有服務未變更。"

# 網路：靜態 IP／自訂別名已在上方拒絕，交接前先接上不衝突。
FIRST_NETWORK="${NETWORKS%%
*}"
docker network connect "$FIRST_NETWORK" "$NEW_ID"
while IFS= read -r network; do
  [ -z "$network" ] || [ "$network" = "$FIRST_NETWORK" ] && continue
  docker network connect "$network" "$NEW_ID"
done <<<"$NETWORKS"

# ---- 交接與就緒檢查；任一步失敗即以 ID 還原原容器 ----

wait_healthy() {
  local container="$1" state health
  for _ in $(seq 1 120); do
    state="$(docker container inspect --format '{{.State.Status}}' "$container" 2>/dev/null || echo missing)"
    [ "$state" = "running" ] || return 1
    if command -v curl >/dev/null 2>&1; then
      if curl -fsS --max-time 2 "$HEALTH_URL" >/dev/null 2>&1; then
        return 0
      fi
    else
      health="$(docker container inspect --format '{{.State.Health.Status}}' "$container" 2>/dev/null || echo none)"
      [ "$health" = "healthy" ] && return 0
      [ "$health" = "unhealthy" ] && return 1
    fi
    sleep 0.5
  done
  return 1
}

restore_original() {
  echo "🔁 升級未完成，還原原容器..."
  echo "ℹ️ 自動還原僅適用新版尚未寫入資料庫 schema 的情況；含 schema 遷移的版本需以前版映像與升級前資料備份人工回滾。"
  docker rm -f "$NEW_ID" >/dev/null 2>&1 || true
  if [ "$(docker container inspect --format '{{.Name}}' "$OLD_ID" 2>/dev/null || echo missing)" != "/$NAME" ]; then
    docker rename "$OLD_ID" "$NAME" >/dev/null 2>&1 || true
  fi
  if [ "$(docker container inspect --format '{{.State.Running}}' "$OLD_ID" 2>/dev/null || echo missing)" != "true" ]; then
    docker start "$OLD_ID" >/dev/null 2>&1 || true
  fi
  echo "⏳ 等待原容器恢復..."
  if wait_healthy "$OLD_ID"; then
    echo "✅ 原容器已恢復服務；本次升級未生效，請重新執行升級。"
  else
    echo "❌ 原容器未確認健康；備份容器與資料卷已保留，請管理者登入伺服器恢復服務。"
  fi
}

echo "🔀 交接：停止舊容器並切換（此段即無法連線空窗，目標 1～3 秒）..."
HANDOFF=""
if docker stop -t "${STOP_TIMEOUT:-30}" "$OLD_ID" >/dev/null &&
  docker rename "$OLD_ID" "$BACKUP" &&
  docker rename "$NEW_ID" "$NAME" &&
  docker start "$NEW_ID" >/dev/null; then
  HANDOFF="1"
fi

if [ -z "$HANDOFF" ] || ! wait_healthy "$NEW_ID"; then
  restore_original
  exit 1
fi

echo "🧹 移除備份容器..."
docker rm "$OLD_ID" >/dev/null || echo "⚠️ 備份容器清理未確認，請管理者核對；請勿刪除資料卷。"

echo ""
echo "✅ 升級完成：$NAME 已執行 ${IMAGE}，並通過 $HEALTH_URL 檢查。"
echo "📜 最新 Logs："
docker logs "$NAME" --tail 5
