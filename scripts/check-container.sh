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
qjs --version
test ! -x /usr/local/bin/vidora-ciphercheck
test -z "$(find /usr/lib -type f \( -path '*/dri/*' -o -name 'libLLVM-15.so*' -o -name 'libz3.so*' \) -print -quit)"

scratch=$(mktemp -d)
cat > "$scratch/isolation.js" <<'JS'
if (["fetch", "loadScript", "std", "os"].some(name => name in globalThis))
  throw new Error("unexpected host API");
Promise.all([import("qjs:os"), import("qjs:std")].map(
  result => result.then(() => false, () => true)
)).then(results => console.log(results.every(result => result) ? "isolated" : "available"));
JS
test "$(qjs --script "$scratch/isolation.js")" = isolated
python - <<'PY'
import json
from logging import getLogger

from yt_dlp import YoutubeDL
from yt_dlp.extractor.youtube import YoutubeIE
from yt_dlp.extractor.youtube.jsc import provider
from yt_dlp.extractor.youtube.jsc._builtin.quickjs import QuickJSJCP

settings = {"js_runtimes": {"quickjs": {"path": "/usr/local/bin/qjs"}}, "cachedir": False}
with YoutubeDL(settings, auto_init=False) as downloader:
    solver = QuickJSJCP(YoutubeIE(downloader), getLogger("vidora-smoke"), {})
    assert solver.is_available() and solver.runtime_info.name == "quickjs-ng"
    player_url = "https://www.youtube.com/s/player/vidora-smoke/base.js"
    requests = [
        provider.JsChallengeRequest(provider.JsChallengeType.SIG, provider.SigChallengeInput(player_url, ["abc"])),
        provider.JsChallengeRequest(provider.JsChallengeType.N, provider.NChallengeInput(player_url, ["abc"])),
    ]
    # Use both official EJS bundles and the provider's actual invocation with synthetic challenges.
    fixture = '_result.sig = s => [...s].reverse().join(""); _result.n = s => s.slice(1) + s[0];'
    answer = json.loads(solver._run_js_runtime(solver._construct_stdin(fixture, True, requests)))
assert answer == {
    "type": "result",
    "responses": [{"type": "result", "data": {"abc": "cba"}}, {"type": "result", "data": {"abc": "bca"}}],
}
print("EJS_CHALLENGES_OK")
PY

ffmpeg -nostdin -loglevel error -f lavfi -i testsrc2=size=64x64:rate=4 \
    -f lavfi -i sine=frequency=440:sample_rate=48000 -t 1 \
    -c:v libvpx-vp9 -c:a libopus -threads 1 "$scratch/input.webm"
ffmpeg -nostdin -loglevel error -i "$scratch/input.webm" \
    -c:v libx264 -c:a aac -threads 1 "$scratch/playback.mp4"
ffmpeg -nostdin -loglevel error -i "$scratch/playback.mp4" \
    -vn -c:a libmp3lame "$scratch/audio.mp3"
ffmpeg -nostdin -loglevel error -i "$scratch/playback.mp4" \
    -vn -ar 16000 -ac 1 -c:a pcm_s16le "$scratch/transcription.wav"
ffmpeg -nostdin -loglevel error -i "$scratch/playback.mp4" \
    -frames:v 1 "$scratch/thumbnail.jpg"
codec() {
    ffprobe -v error -select_streams "$1" -show_entries stream=codec_name -of csv=p=0 "$2"
}
test "$(codec v:0 "$scratch/playback.mp4")" = h264
test "$(codec a:0 "$scratch/playback.mp4")" = aac
test "$(codec a:0 "$scratch/audio.mp3")" = mp3
test "$(codec a:0 "$scratch/transcription.wav")" = pcm_s16le
test "$(codec v:0 "$scratch/thumbnail.jpg")" = mjpeg
CONTAINER

# Exercise the exec-form healthcheck after the server initializes a fresh
# database. PostgreSQL is the only runtime backend, so boot a throwaway
# PostgreSQL container on a private network next to the app.
database_password=$(openssl rand -hex 16)
network="vidora-smoke-$$"
docker network create "$network" >/dev/null
db_container=$(docker run -d --network "$network" --network-alias db \
    -e "POSTGRES_PASSWORD=$database_password" \
    postgres:19.0-trixie@sha256:4ea94de574c17f0372722806c949757050fbb1cd7648410fe45d6bba275cc00e)
container=""
cleanup() {
    if [ -n "$container" ]; then
        docker rm -fv "$container" >/dev/null 2>&1 || true
    fi
    docker rm -fv "$db_container" >/dev/null 2>&1 || true
    docker network rm "$network" >/dev/null 2>&1 || true
}
trap cleanup EXIT

# Wait for PostgreSQL to finish its entrypoint init, not just to answer
# pg_isready: the temporary init server also accepts connections, and the
# app would race its restart into the final server. The entrypoint prints
# "init process complete" only after the temporary server is done; require
# that marker plus two consecutive real queries against the final server.
db_attempt=0
db_ready_streak=0
while [ "$db_attempt" -lt 45 ]; do
    if docker logs "$db_container" 2>&1 | grep -q "PostgreSQL init process complete" &&
        docker exec "$db_container" psql -U postgres -tAc 'SELECT 1' >/dev/null 2>&1; then
        db_ready_streak=$((db_ready_streak + 1))
        if [ "$db_ready_streak" -ge 2 ]; then
            break
        fi
    else
        db_ready_streak=0
    fi
    db_attempt=$((db_attempt + 1))
    sleep 2
done
if [ "$db_ready_streak" -lt 2 ]; then
    echo "PostgreSQL container did not become ready" >&2
    docker logs "$db_container" >&2
    exit 1
fi

container=$(docker run -d --pull=never --platform "$platform" --network "$network" -e VIDORA_HOST=127.0.0.1 \
    -e "VIDORA_DATABASE_URL=postgres://postgres:$database_password@db:5432/postgres?sslmode=disable" "$image")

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
docker logs "$db_container" >&2
docker inspect --format '{{json .State.Health}}' "$container" >&2
exit 1
