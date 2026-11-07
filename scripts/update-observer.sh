#!/bin/sh
# External update observer (plan T2): probes viewer-facing endpoints for the
# whole update window and records every response, so the "zero failures"
# evidence is a log, not a claim. Run it on any machine that reaches the
# public URL — start it before the update and stop it after.
#
#   update-observer.sh BASE_URL [interval_seconds] [output_log]
#
# Exit code: 0 when every probe succeeded, 1 when any probe failed.
set -eu

if [ "$#" -lt 1 ]; then
    echo "用法：update-observer.sh BASE_URL [interval_seconds] [output_log]" >&2
    exit 2
fi

BASE=${1%/}
INTERVAL=${2:-0.1}
LOG=${3:-observer-$(date +%Y%m%d-%H%M%S).log}
PATHS=${OBSERVER_PATHS:-"/ /api/config /healthz"}

command -v curl >/dev/null 2>&1 || { echo "FAIL curl 不可用" >&2; exit 1; }

total=0
failed=0
: >"$LOG"
echo "observer start base=$BASE interval=$INTERVAL paths=[$PATHS] -> $LOG"

stop() {
    echo ""
    echo "OBSERVER_SUMMARY total=$total failed=$failed log=$LOG"
    [ "$failed" -eq 0 ] && echo "OBSERVER_OK" || echo "OBSERVER_FAILED"
    exit "$([ "$failed" -eq 0 ] && echo 0 || echo 1)"
}
trap stop INT TERM

while :; do
    for path in $PATHS; do
        # curl prints the -w line even on connection failure (000 …).
        result=$(curl -sS -o /dev/null -w '%{http_code} %{time_total}' --max-time 10 "$BASE$path" 2>>"$LOG" || true)
        status=${result%% *}
        elapsed=${result##* }
        total=$((total + 1))
        case "$status" in
            2*|3*) verdict=ok ;;
            *) verdict=FAIL; failed=$((failed + 1)) ;;
        esac
        printf '%s %s %s %ss %s\n' "$(date '+%Y-%m-%dT%H:%M:%S')" "$path" "$status" "$elapsed" "$verdict" >>"$LOG"
    done
    sleep "$INTERVAL"
done
