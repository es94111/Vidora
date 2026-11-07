#!/bin/sh
# Post-cutover smoke test for the v1.46.0 Go server. Every check is a plain HTTP
# request, so the script runs from an operator laptop or from inside the image.
#
#   scripts/cutover-check.sh [base-url] [expected-version]
#
# Exit 0 means the server answered every viewer-facing surface and the security
# headers are still applied. Business flows (login, upload, share, Ask AI) still
# need a human walkthrough; see docs/migration/cutover.md step 7.
set -eu

base=${1:-http://127.0.0.1:8000}
expected=${2:-$(cat "$(dirname "$0")/../VERSION")}
base=${base%/}

# CUTOVER_CHECK_PUBLIC_ORIGIN (for example https://vidora.example.com) makes
# direct probes carry the Host and X-Forwarded-* headers the trusted proxy
# sends, so the production transport policy can be exercised over an internal
# address. Leave it unset to probe through the real public chain instead.
proxy_headers=""
if [ -n "${CUTOVER_CHECK_PUBLIC_ORIGIN:-}" ]; then
    proxy_host=${CUTOVER_CHECK_PUBLIC_ORIGIN#*://}
    proxy_host=${proxy_host%%/*}
    proxy_headers="-H Host:${proxy_host} -H X-Forwarded-Host:${proxy_host} -H X-Forwarded-Proto:https"
fi

body=$(mktemp)
headers=$(mktemp)
trap 'rm -f "$body" "$headers"' EXIT INT TERM
failures=0
status=000

fail() {
    echo "FAIL $1" >&2
    failures=$((failures + 1))
}

# fetch PATH records the status code and leaves the response body in $body. The
# header file is normalised to LF so the anchored header greps actually match.
fetch() {
    # $proxy_headers expands to zero or three -H arguments (see above).
    status=$(curl -sS -o "$body" -D "$headers" -w '%{http_code}' --max-time 10 $proxy_headers "$base$1" 2>/dev/null || echo 000)
    tr -d '\r' < "$headers" > "$headers.lf"
    mv "$headers.lf" "$headers"
}

# expect_status PATH STATUS accepts "200" or an alternative list "200|302".
expect_status() {
    fetch "$1"
    for allowed in $(echo "$2" | tr '|' ' '); do
        if [ "$status" = "$allowed" ]; then
            echo "ok   $1 $status"
            return 0
        fi
    done
    fail "$1 returned $status, want $2"
    return 1
}

expect_body() {
    expect_status "$1" "$2" && grep -q -- "$3" "$body" || fail "$1 does not contain $3"
}

expect_absent() {
    if expect_status "$1" "$2" && grep -q -- "$3" "$body"; then
        fail "$1 still contains the $3 placeholder"
    fi
}

# The security headers come from internal/web/transport.go; a regression here
# reopens clickjacking and MIME sniffing on every page.
expect_headers() {
    expect_status "$1" "$2" || return 0
    for header in 'x-content-type-options: nosniff' 'referrer-policy: no-referrer' 'x-frame-options: deny'; do
        name=${header%%:*}
        want=${header#*: }
        if ! grep -qi "^${name}: *${want}\$" "$headers"; then
            fail "$1 is missing the $name: $want header"
        fi
    done
    if ! grep -qi '^content-security-policy:' "$headers"; then
        fail "$1 is missing Content-Security-Policy"
    fi
    echo "ok   $1 headers"
}

expect_body /healthz 200 '"status"'
expect_body /readyz 200 '"status"'

# Version checks parse the compact JSON field and compare the full value; a
# substring match would accept a response that merely mentions the version.
expect_status /api/app-version 200
actual=$(sed -n 's/^{"version":"\([^"]*\)".*/\1/p' "$body")
if [ "$actual" != "$expected" ]; then
    fail "/api/app-version reports $actual, want $expected"
fi
expect_status /api/compat 200
compat_version=$(sed -n 's/^{"app_version":"\([^"]*\)".*/\1/p' "$body")
if [ "$compat_version" != "$expected" ]; then
    fail "/api/compat reports $compat_version, want $expected"
fi
expect_absent / 200 '__VIDORA_VERSION__'
expect_body /api/config 200 '{'
expect_body /api/session 200 '{'
expect_body /admin 200 '<'
expect_headers / 200
expect_headers /login '200|302'

# /login serves the form, or redirects to the first-run workspace when no user
# exists yet and auth is therefore disabled.
fetch /login
case "$status" in
    200) grep -q -- '<' "$body" || fail "/login served no markup" ;;
    302) expect_body /workspace 200 '<' ;;
    *) fail "/login returned $status, want 200 or 302" ;;
esac

# Unauthenticated media listing is either refused or empty, never another user's
# data; both are valid depending on whether anonymous access is enabled.
fetch /api/videos
case "$status" in
    200|401|403) echo "ok   /api/videos $status" ;;
    *) fail "/api/videos returned $status, want 200, 401 or 403" ;;
esac

# An unknown API path must still be the JSON error envelope, not a stack trace.
expect_body /api/does-not-exist 404 'error'

if [ "$failures" -ne 0 ]; then
    echo "" >&2
    echo "$failures cutover checks failed." >&2
    exit 1
fi
echo ""
echo "CUTOVER_CHECK_OK"
