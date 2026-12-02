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
python - "$scratch/challenge.js" <<'PY'
import json
import subprocess
import sys
from pathlib import Path

from yt_dlp.utils._jsruntime import QuickJsRuntime
from yt_dlp_ejs.yt import solver

runtime = QuickJsRuntime("/usr/local/bin/qjs").info
assert runtime and runtime.supported and runtime.name == "quickjs-ng"
fixture = {
    "type": "preprocessed",
    "preprocessed_player": '_result.sig = s => [...s].reverse().join(""); _result.n = s => s.slice(1) + s[0];',
    "requests": [{"type": "sig", "challenges": ["abc"]}, {"type": "n", "challenges": ["abc"]}],
}
script = Path(sys.argv[1])
script.write_text(
    solver.lib() + "\nObject.assign(globalThis, lib);\n" + solver.core()
    + "\nconsole.log(JSON.stringify(jsc(" + json.dumps(fixture) + ")));",
    encoding="utf-8",
)
answer = subprocess.run([runtime.path, "--script", str(script)], capture_output=True, text=True, check=True, timeout=10)
assert not answer.stderr, answer.stderr
assert json.loads(answer.stdout) == {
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
