#!/bin/sh
# Validate the ordinary Vidora Compose configuration and Docker updater overlay.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
command -v docker >/dev/null 2>&1 || {
    echo "FAIL docker CLI 不可用；無法驗證 Compose 組態" >&2
    exit 1
}
command -v python3 >/dev/null 2>&1 || {
    echo "FAIL python3 不可用；無法驗證 Compose 組態" >&2
    exit 1
}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT INT TERM

# Compose resolves env_file relative to the Compose file. Use an empty stand-in
# so CI can validate the files without application secrets or a Docker daemon.
sed 's|env_file: .env|env_file: /dev/null|' "$root/compose.yaml" >"$work/compose.yaml"
cp "$root/compose.updates.yaml" "$work/compose.updates.yaml"
cat >"$work/compose.env" <<'ENV'
VIDORA_DOCKER_IMAGE=es94111/vidora:compose-check
VIDORA_CONTAINER_NAME=vidora-compose-check
VIDORA_UPDATER_TOKEN=0123456789abcdef0123456789abcdef
ENV

docker compose --project-directory "$work" --env-file "$work/compose.env" \
    -f "$work/compose.yaml" config --format json >"$work/base.json"
docker compose --project-directory "$work" --env-file "$work/compose.env" \
    -f "$work/compose.yaml" -f "$work/compose.updates.yaml" config --format json >"$work/updates.json"

python3 - "$work/base.json" "$work/updates.json" <<'PY'
import json
import sys

with open(sys.argv[1], encoding="utf-8") as handle:
    base = json.load(handle)
with open(sys.argv[2], encoding="utf-8") as handle:
    updated = json.load(handle)

failures = []


def fail(message):
    failures.append(message)
    print("FAIL", message)


def service(config, name):
    return (config.get("services", {}) or {}).get(name, {}) or {}


base_services = base.get("services", {}) or {}
updated_services = updated.get("services", {}) or {}
if set(base_services) != {"vidora"}:
    fail(f"base services must contain only vidora, got {sorted(base_services)}")
if set(updated_services) != {"vidora", "updater"}:
    fail(f"updater overlay services must be vidora/updater, got {sorted(updated_services)}")

app = service(updated, "vidora")
helper = service(updated, "updater")
app_environment = app.get("environment", {}) or {}
helper_environment = helper.get("environment", {}) or {}
if app_environment.get("VIDORA_UPDATER_URL") != "http://updater:8080":
    fail("vidora must reach the helper at http://updater:8080")
if not app_environment.get("VIDORA_UPDATER_TOKEN"):
    fail("vidora must receive the updater authentication token")
if helper.get("image") != app.get("image"):
    fail("updater must use the same Vidora image as the main service")
if helper.get("entrypoint") != ["/usr/local/bin/vidora-updater"]:
    fail("updater must run /usr/local/bin/vidora-updater")
if helper_environment.get("VIDORA_UPDATE_CONTAINER") != "vidora-compose-check":
    fail("updater must target the configured Vidora container")
if helper_environment.get("VIDORA_UPDATER_TOKEN") != app_environment.get("VIDORA_UPDATER_TOKEN"):
    fail("main service and updater must share the updater authentication token")
if helper.get("ports"):
    fail("updater API must not publish host ports")


def mounts(container):
    return {(str(item.get("target")), str(item.get("source"))) for item in container.get("volumes", []) or []}


base_mounts = mounts(service(base, "vidora"))
updated_mounts = mounts(app)
if not any(target == "/data" for target, _ in base_mounts):
    fail("base Vidora service must mount persistent data at /data")
if base_mounts != updated_mounts:
    fail("updater overlay must preserve all Vidora data mounts")
helper_mounts = mounts(helper)
if any(target == "/var/run/docker.sock" for target, _ in updated_mounts):
    fail("Vidora must not mount the Docker socket")
if not any(target == "/var/run/docker.sock" for target, _ in helper_mounts):
    fail("updater must mount the Docker socket")
if not any(target == "/state" for target, _ in helper_mounts):
    fail("updater state must be persisted at /state")
if "vidora-updater-state" not in (updated.get("volumes", {}) or {}):
    fail("Compose must declare the vidora-updater-state volume")

networks = updated.get("networks", {}) or {}
internal_networks = {
    name for name, network in networks.items()
    if (network or {}).get("internal") is True
}
app_networks = set((app.get("networks", {}) or {}).keys())
helper_networks = set((helper.get("networks", {}) or {}).keys())
if not internal_networks.intersection(helper_networks):
    fail("updater must use an internal network")
if not internal_networks.intersection(app_networks & helper_networks):
    fail("Vidora and updater must share an internal network")
if failures:
    print(f"{len(failures)} Compose configuration checks failed.")
    sys.exit(1)
print("COMPOSE_CONFIG_OK")
PY
