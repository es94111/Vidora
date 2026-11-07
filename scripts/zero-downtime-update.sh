#!/bin/sh
# Zero-downtime update entry point (plan PR-11): a thin shell that runs the
# deploy controller with the Docker socket and the shared volumes mounted —
# the same transaction lock and journal the admin console and the schedule
# use. Everything is `vidora-deploy` underneath; see docs/deploy/runbook.md.
#
#   zero-downtime-update.sh status              picture + classification
#   zero-downtime-update.sh update IMAGE        full zero-downtime update
#   zero-downtime-update.sh rollback-last IMAGE re-update to a previous image
#   zero-downtime-update.sh recover             deterministic repair (idempotent)
#   zero-downtime-update.sh resume              continue an interrupted transaction
#   zero-downtime-update.sh check IMAGE         compatibility gate (no data touched)
#   zero-downtime-update.sh adopt COLOUR        bootstrap: name the first active
#   zero-downtime-update.sh auto enable|disable|status   unattended schedule switch
set -eu

STATE_VOLUME=${VIDORA_DEPLOY_STATE_VOLUME:-vidora-deploy-state}
HAPROXY_VOLUME=${VIDORA_HAPROXY_STATE_VOLUME:-vidora-haproxy-state}
DOCKER_SOCKET=${VIDORA_DOCKER_SOCKET:-/var/run/docker.sock}

if [ "$#" -lt 1 ]; then
    sed -n '3,14p' "$0" | sed 's/^# \{0,1\}//'
    exit 2
fi

command -v docker >/dev/null 2>&1 || {
    echo "FAIL docker 不可用" >&2
    exit 1
}

# The controller image: explicit override, else whatever the colours run (the
# image ships vidora-deploy), else refuse rather than guessing a tag.
DEPLOY_IMAGE=${VIDORA_DEPLOY_IMAGE:-}
if [ -z "$DEPLOY_IMAGE" ]; then
    DEPLOY_IMAGE=$(docker inspect -f '{{.Config.Image}}' "${VIDORA_BLUE_CONTAINER:-vidora-blue}" 2>/dev/null \
        || docker inspect -f '{{.Config.Image}}' "${VIDORA_GREEN_CONTAINER:-vidora-green}" 2>/dev/null || true)
fi
if [ -z "$DEPLOY_IMAGE" ]; then
    echo "FAIL 找不到部署映像；請設定 VIDORA_DEPLOY_IMAGE（固定 tag 或 digest）" >&2
    exit 1
fi

case "$1" in
    update|check)
        [ "$#" -ge 2 ] || { echo "FAIL 需要映像參數" >&2; exit 2; }
        ;;
    adopt)
        [ "$#" -ge 2 ] || { echo "FAIL 需要顏色參數（blue|green）" >&2; exit 2; }
        ;;
    status|reconcile|recover|resume|auto)
        ;;
    rollback-last)
        # Rollback to a pinned previous image is a normal update through the
        # full gate — the old colour must be able to read current data.
        [ "$#" -ge 2 ] || { echo "FAIL 需要舊映像參數" >&2; exit 2; }
        set -- update "$2"
        ;;
    *)
        echo "FAIL 未知子命令：$1" >&2
        exit 2
        ;;
esac

# The Verify/Observe hooks dial the colours by their compose DNS names, so the
# throwaway controller must join the stack's network (review issue 2).
NETWORK=$(docker inspect -f '{{range $name, $_ := .NetworkSettings.Networks}}{{$name}}{{end}}' \
    "${VIDORA_BLUE_CONTAINER:-vidora-blue}" 2>/dev/null \
    || docker inspect -f '{{range $name, $_ := .NetworkSettings.Networks}}{{$name}}{{end}}' \
    "${VIDORA_GREEN_CONTAINER:-vidora-green}" 2>/dev/null || true)
network_args=""
if [ -n "$NETWORK" ]; then
    network_args="--network $NETWORK"
fi

env_args=""
for name in VIDORA_DEPLOY_TARGET_IMAGE VIDORA_DEPLOY_OBSERVE_SECONDS VIDORA_DEPLOY_WEBHOOK \
    VIDORA_BLUE_CONTAINER VIDORA_GREEN_CONTAINER VIDORA_EDGE_CONTAINER; do
    eval "value=\${$name:-}"
    if [ -n "$value" ]; then
        env_args="$env_args -e $name=$value"
    fi
done

# shellcheck disable=SC2086
exec docker run --rm -i \
    $network_args \
    --add-host host.docker.internal:host-gateway \
    -v "$DOCKER_SOCKET":/var/run/docker.sock \
    -v "$STATE_VOLUME":/state \
    -v "$HAPROXY_VOLUME":/var/lib/haproxy \
    $env_args \
    -e VIDORA_DEPLOY_STATE_DIR=/state \
    "$DEPLOY_IMAGE" vidora-deploy "$@"
