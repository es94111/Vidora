#!/bin/sh
# 自架 macOS runner 上的 Docker Desktop 可能被關閉，或登出後沒有重新啟動；需要 Docker 的
# 工作在使用前先確認 daemon 有回應，沒有就嘗試啟動 Docker Desktop 並等待就緒。
#
#   scripts/ci/ensure-docker.sh
#   DOCKER_READY_TIMEOUT=300 scripts/ci/ensure-docker.sh
set -eu

timeout=${DOCKER_READY_TIMEOUT:-180}
interval=3
last_output=

# 只有向 daemon 查詢的格式才會真正連線；.ClientInfo 之類僅讀用戶端的格式在 daemon
# 關閉時仍會成功，不能拿來判斷。
ready() {
    last_output=$(docker info --format '{{.ServerVersion}}' 2>&1) || return 1
}

if ! command -v docker >/dev/null 2>&1; then
    echo "::error::找不到 docker 指令；請確認 runner 的 PATH（.path 檔）包含 Docker CLI"
    exit 1
fi

if ready; then
    exit 0
fi

if [ "$(uname -s)" = Darwin ]; then
    echo "Docker daemon 沒有回應，嘗試啟動 Docker Desktop…"
    open -a Docker || echo "::warning::無法啟動 Docker Desktop；請確認 runner 主機已登入圖形介面"
fi

start=$(date +%s)
deadline=$((start + timeout))
while [ "$(date +%s)" -lt "$deadline" ]; do
    sleep "$interval"
    if ready; then
        echo "Docker daemon 已就緒（等待 $(($(date +%s) - start)) 秒）"
        exit 0
    fi
done

echo "最後一次 docker info 輸出：$last_output"
echo "::error::Docker daemon 在 ${timeout} 秒內仍未就緒；請確認 runner 主機上的 Docker Desktop 已啟動"
exit 1
