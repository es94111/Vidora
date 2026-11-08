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

# 4. Newest allowlisted tag from the Docker Hub repository — the same source
#    and admission rule as the admin panel's "檢查最新版" (runbook §7).
TAGS_API=${VIDORA_UPDATE_TAGS_API:-https://hub.docker.com/v2}
pairs=$(
    page=1
    while [ "$page" -le 10 ]; do
        body=$(curl -fsS -m 15 "${TAGS_API}/repositories/${REPOSITORY}/tags/?page_size=100&page=$page") || break
        printf '%s' "$body" \
            | grep -oE '"(last_updated|name)"[[:space:]]*:[[:space:]]*"[^"]*"' \
            | sed 's/^"//; s/"[[:space:]]*:[[:space:]]*"/ /; s/"$//'
        printf '%s' "$body" | grep -qE '"next"[[:space:]]*:[[:space:]]*null' && break
        printf '%s' "$body" | grep -q '"name"' || break
        page=$((page + 1))
    done
)
if [ -z "$pairs" ]; then
    notify skipped "排程更新：讀不到映像標籤清單"
    exit 0
fi
# The allowlist filters first (rolling tags never win), then the newest
# last_updated decides and the name breaks ties. Timestamps arrive in one
# fixed format and compare as plain strings under LC_ALL=C.
tag=$(printf '%s\n' "$pairs" | ALLOW="$ALLOW" LC_ALL=C awk '
    BEGIN { allow = ENVIRON["ALLOW"] }
    $1 == "last_updated" { ts = $2; flush(); next }
    $1 == "name" { name = $2; flush(); next }
    function flush() {
        if (ts == "" || name == "") { return }
        if (name ~ allow && (best == "" || ts " " name > best)) { best = ts " " name }
        ts = ""; name = ""
    }
    END { if (best != "") { split(best, winner, " "); print winner[2] } }
')
if [ -z "$tag" ]; then
    notify skipped "排程更新：映像標籤皆不在允許版本集"
    exit 0
fi

# 5. Already current?
target="$REPOSITORY:$tag"
for colour in "${VIDORA_BLUE_CONTAINER:-vidora-blue}" "${VIDORA_GREEN_CONTAINER:-vidora-green}"; do
    current=$(docker inspect -f '{{.Config.Image}}' "$colour" 2>/dev/null || true)
    if [ "$current" = "$target" ]; then
        exit 0
    fi
done

# 6. Update through the one-click entry; back off on failure.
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
