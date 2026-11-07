#!/bin/sh
# Edge routing smoke (plan PR-06): boot the pinned edge next to two stub
# colours and prove the properties the switch depends on — round-robin across
# colours, the forwarded-header rewrite the app's transport policy requires,
# and the admin runtime socket the deploy controller drives. Stubs stand in
# for the app images so the smoke stays fast and dependency-light; the real
# colour rehearsal lives in PR-12.
#
#   scripts/edge-smoke.sh
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

command -v docker >/dev/null 2>&1 || {
    echo "FAIL docker 不可用；無法執行 edge smoke" >&2
    exit 1
}

# Keep in sync with compose.bluegreen.yaml (same pinned edge; the stub is
# pinned too so the smoke is reproducible).
EDGE_IMAGE=haproxy:3.4.7-alpine3.24@sha256:5312d37032c079c4937d45ef63758852434351f3b425a3703521fd999837abcf
STUB_IMAGE=busybox:1.38.0-musl@sha256:80e38f9a1b39188b8bdb28879178edb322a4402b081a9aedda1924609decd6f6
PROJECT=vidora-edge-smoke
PORT=${VIDORA_EDGE_SMOKE_PORT:-18080}

work=$(mktemp -d)
trap 'docker compose -p "$PROJECT" down -v --remove-orphans >/dev/null 2>&1; rm -rf "$work"' EXIT INT TERM

mkdir -p "$work/www/cgi-bin"
echo ok >"$work/www/healthz"
cat >"$work/www/cgi-bin/echo.sh" <<'CGI'
#!/bin/sh
printf 'Content-Type: text/plain\r\n\r\n'
echo "identity=$IDENTITY"
echo "xfp=${HTTP_X_FORWARDED_PROTO:-}"
echo "xfh=${HTTP_X_FORWARDED_HOST:-}"
echo "xff=${HTTP_X_FORWARDED_FOR:-}"
CGI
chmod +x "$work/www/cgi-bin/echo.sh"

cat >"$work/compose.yaml" <<YAML
services:
  edge:
    image: $EDGE_IMAGE
    ports:
      - "127.0.0.1:$PORT:8000"
    volumes:
      - $root/deploy/haproxy.cfg:/usr/local/etc/haproxy/haproxy.cfg:ro
      - haproxy-state:/var/lib/haproxy
  vidora-blue:
    image: $STUB_IMAGE
    command: ["httpd", "-f", "-p", "8000", "-h", "/www"]
    environment:
      IDENTITY: blue
    volumes:
      - $work/www:/www:ro
  vidora-green:
    image: $STUB_IMAGE
    command: ["httpd", "-f", "-p", "8000", "-h", "/www"]
    environment:
      IDENTITY: green
    volumes:
      - $work/www:/www:ro

volumes:
  haproxy-state: {}
YAML

docker compose -p "$PROJECT" -f "$work/compose.yaml" up -d --quiet-pull 2>/dev/null ||
    docker compose -p "$PROJECT" -f "$work/compose.yaml" up -d

# Wait for the edge to route to at least one colour.
base="http://127.0.0.1:$PORT"
ready=0
for _ in $(seq 1 30); do
    if curl -sSf "$base/cgi-bin/echo.sh" >/dev/null 2>&1; then
        ready=1
        break
    fi
    sleep 1
done
if [ "$ready" != 1 ]; then
    echo "FAIL edge never became ready" >&2
    docker compose -p "$PROJECT" -f "$work/compose.yaml" logs >&2
    exit 1
fi

identities=""
failures=0
for _ in $(seq 1 10); do
    response=$(curl -sS "$base/cgi-bin/echo.sh")
    identity=$(printf '%s\n' "$response" | sed -n 's/^identity=//p')
    xfp=$(printf '%s\n' "$response" | sed -n 's/^xfp=//p')
    xfh=$(printf '%s\n' "$response" | sed -n 's/^xfh=//p')
    xff=$(printf '%s\n' "$response" | sed -n 's/^xff=//p')
    identities="$identities $identity"
    if [ "$xfp" != "https" ]; then
        echo "FAIL X-Forwarded-Proto = $xfp, want https" >&2
        failures=$((failures + 1))
    fi
    if [ "$xfh" != "127.0.0.1:$PORT" ]; then
        echo "FAIL X-Forwarded-Host = $xfh, want 127.0.0.1:$PORT" >&2
        failures=$((failures + 1))
    fi
    if [ -z "$xff" ]; then
        echo "FAIL X-Forwarded-For is empty" >&2
        failures=$((failures + 1))
    fi
done

case "$identities" in
    *blue*) ;;
    *)
        echo "FAIL blue never received traffic:$identities" >&2
        failures=$((failures + 1))
        ;;
esac
case "$identities" in
    *green*) ;;
    *)
        echo "FAIL green never received traffic:$identities" >&2
        failures=$((failures + 1))
        ;;
esac

# The admin runtime socket is what the deploy controller switches colours
# through. Edge readiness already proves the socket bound (a broken socket
# makes haproxy exit), and the file must exist on the shared volume where the
# controller will dial it. The speak-over-the-socket protocol check lives with
# the controller integration tests (PR-07): the edge image ships no socket
# client, and bind-mounting the socket file breaks on macOS virtual
# filesystems that refuse socket ownership changes.
if docker compose -p "$PROJECT" -f "$work/compose.yaml" exec -T edge \
    sh -c 'test -S /var/lib/haproxy/haproxy.sock'; then
    :
else
    echo "FAIL runtime socket file missing on the shared volume" >&2
    failures=$((failures + 1))
fi

if [ "$failures" -ne 0 ]; then
    echo "$failures edge smoke checks failed." >&2
    exit 1
fi
echo "EDGE_SMOKE_OK"
