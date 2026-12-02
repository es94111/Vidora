#!/bin/sh
# Smoke-test the final image without publishing ports or contacting media providers.
set -eu

image=${1:?usage: check-container.sh IMAGE}
test "$(docker image inspect --format '{{.Config.User}}' "$image")" = vidora
test "$(docker image inspect --format '{{index .Config.Healthcheck.Test 0}}' "$image")" = CMD
platform=$(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$image")

docker run --rm -i --pull=never --platform "$platform" --network none --entrypoint /bin/sh "$image" -es <<'CONTAINER'
test "$(id -u)" -ne 0
test -w /data
test -r /app/static/home.html
test ! -w /app/static
test ! -w /app/static/home.html
for package in python3-venv python3.11-venv python3-pip-whl python3-setuptools-whl python3-distutils python3-lib2to3; do
    status=$(dpkg-query -W -f='${db:Status-Status}' "$package" 2>/dev/null || true)
    case "$status" in
        ""|not-installed) ;;
        *) echo "Build-only package was not purged: $package ($status)" >&2; exit 1 ;;
    esac
done
python -c "from importlib.util import find_spec; assert find_spec('pip') is None and find_spec('setuptools') is None"
yt-dlp --version
deno --version
ffmpeg -nostdin -loglevel error -f lavfi -i testsrc2=size=32x32:rate=2 \
    -t 1 -c:v libx264 -threads 1 /tmp/vidora-smoke.mp4
test "$(ffprobe -v error -select_streams v:0 -show_entries stream=codec_name \
    -of csv=p=0 /tmp/vidora-smoke.mp4)" = h264
CONTAINER

# Exercise the exec-form healthcheck after the server initializes a fresh database.
database_key=$(openssl rand -hex 32)
container=$(docker run -d --pull=never --platform "$platform" --network none -e VIDORA_HOST=127.0.0.1 \
    -e "VIDORA_DATABASE_KEY=$database_key" "$image")
trap 'docker rm -fv "$container" >/dev/null 2>&1 || true' EXIT

attempt=0
while [ "$attempt" -lt 25 ]; do
    state=$(docker inspect --format '{{.State.Status}} {{.State.Health.Status}}' "$container")
    case "$state" in
        "running healthy")
            docker stop --time 30 "$container" >/dev/null
            test "$(docker inspect --format '{{.State.ExitCode}}' "$container")" = 0
            echo "CONTAINER_SMOKE_OK"
            exit 0
            ;;
        running*) ;;
        *) break ;;
    esac
    attempt=$((attempt + 1))
    sleep 2
done

docker logs "$container" >&2
docker inspect --format '{{json .State.Health}}' "$container" >&2
exit 1
