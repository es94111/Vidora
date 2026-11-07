#!/bin/sh
# Unattended scheduled updater (plan PR-13) — point a DSM Task Scheduler entry
# here. Safety rails, in order: the admin-enabled switch, the maintenance
# window, an allowlist regexp, a "not already current" check, exponential
# backoff that never retries the same failure blindly, and webhook
# notifications for every outcome. Disabling the switch falls back to
# one-click updates immediately. See docs/deploy/runbook.md section 6.
set -eu

HERE=$(cd "$(dirname "$0")" && pwd)
REPOSITORY=${VIDORA_UPDATE_REPOSITORY:-es94111/vidora}
ALLOW=${VIDORA_UPDATE_ALLOW:-'^v[0-9]+\.[0-9]+\.[0-9]+$'}
WINDOW=${VIDORA_UPDATE_WINDOW:-}          # e.g. 02:00-05:00 (local time), empty = any
WEBHOOK=${VIDORA_DEPLOY_WEBHOOK:-}
STATE_FILE=${VIDORA_UPDATE_STATE_FILE:-$HERE/.scheduled-update.state}

notify() {
    [ -n "$WEBHOOK" ] || return 0
    # Escape JSON string metacharacters (and drop control bytes) without
    # touching the message text — the reason must stay readable.
    safe=$(printf '%s' "$2" | tr -d '\000-\037' | sed 's/\\/\\\\/g; s/"/\\"/g')
    payload=$(printf '{"txn_id":"scheduled","phase":"%s","message":"%s"}' "$1" "$safe")
    curl -fsS -m 5 -X POST -H 'Content-Type: application/json' -d "$payload" "$WEBHOOK" >/dev/null 2>&1 || true
}

# 1. The admin switch must be on.
"$HERE/zero-downtime-update.sh" auto status 2>/dev/null | grep -q 'enabled' || exit 0

# 2. Maintenance window (local time, inclusive start, exclusive end).
if [ -n "$WINDOW" ]; then
    now=$(date +%H%M)
    start=${WINDOW%%-*}
    end=${WINDOW##*-}
    case "$start" in
        *[!0-9]*|'') echo "FAIL 維護窗口格式錯誤：$WINDOW" >&2; exit 2 ;;
    esac
    case "$end" in
        *[!0-9]*|'') echo "FAIL 維護窗口格式錯誤：$WINDOW" >&2; exit 2 ;;
    esac
    if [ "$start" -le "$end" ]; then
        [ "$now" -ge "$start" ] && [ "$now" -lt "$end" ] || exit 0
    else
        # Overnight window such as 23:00-02:00.
        [ "$now" -ge "$start" ] || [ "$now" -lt "$end" ] || exit 0
    fi
fi

# 3. Exponential backoff after a failure; never hammer a broken release.
retry_after=0
[ -f "$STATE_FILE" ] && retry_after=$(sed -n 's/^retry_after=//p' "$STATE_FILE" | head -1)
[ -n "$retry_after" ] && [ "$(date +%s)" -lt "$retry_after" ] && exit 0

# 4. Latest release tag through the GitHub API.
tag=$(curl -fsS -m 15 "https://api.github.com/repos/${REPOSITORY}/releases/latest" \
    | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -1)
if [ -z "$tag" ]; then
    notify skipped "排程更新：讀不到最新發行版本"
    exit 0
fi

# 5. Allowlist.
if ! printf '%s\n' "$tag" | grep -Eq "$ALLOW"; then
    notify skipped "排程更新：$tag 不在允許版本集"
    exit 0
fi

# 6. Already current?
target="$REPOSITORY:$tag"
for colour in "${VIDORA_BLUE_CONTAINER:-vidora-blue}" "${VIDORA_GREEN_CONTAINER:-vidora-green}"; do
    current=$(docker inspect -f '{{.Config.Image}}' "$colour" 2>/dev/null || true)
    if [ "$current" = "$target" ]; then
        exit 0
    fi
done

# 7. Update through the one-click entry; back off on failure.
if "$HERE/zero-downtime-update.sh" update "$target"; then
    printf 'last_tag=%s\nretry_after=0\n' "$tag" >"$STATE_FILE"
    notify committed "排程更新完成：$target"
    exit 0
fi

failures=$(sed -n 's/^failures=//p' "$STATE_FILE" 2>/dev/null | head -1)
failures=$(( ${failures:-0} + 1 ))
exponent=$failures
[ "$exponent" -gt 5 ] && exponent=5
delay=$(( 3600 * (1 << exponent) ))
[ "$delay" -gt 604800 ] && delay=604800
printf 'last_tag=%s\nfailures=%s\nretry_after=%s\n' "$tag" "$failures" "$(( $(date +%s) + delay ))" >"$STATE_FILE"
notify failed "排程更新失敗：$target；$delay 秒後才會重試"
exit 1
