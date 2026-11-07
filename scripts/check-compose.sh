#!/bin/sh
# Deployment configuration gate (plan PR-06): expand compose.bluegreen.yaml,
# assert the blue-green invariants, and syntax-check the edge configuration.
# A configuration mistake must fail here — in CI or on an operator machine —
# instead of on the NAS (plan R7).
#
#   scripts/check-compose.sh
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

command -v docker >/dev/null 2>&1 || {
    echo "FAIL docker 不可用；無法展開部署組態" >&2
    exit 1
}
command -v python3 >/dev/null 2>&1 || {
    echo "FAIL python3 不可用；無法驗證部署組態" >&2
    exit 1
}

export VIDORA_BLUE_IMAGE=${VIDORA_BLUE_IMAGE:-es94111/vidora:check-blue}
export VIDORA_GREEN_IMAGE=${VIDORA_GREEN_IMAGE:-es94111/vidora:check-green}
export VIDORA_DATA_DIR_HOST=${VIDORA_DATA_DIR_HOST:-./data}

# The secrets file is deployment-provided (usually .env). Expansion only needs
# the file to exist, so the check points it at an empty stand-in.
work=$(mktemp -d)
export VIDORA_ENV_FILE=$work/secrets.env
: >"$VIDORA_ENV_FILE"

expanded=$(mktemp)
trap 'rm -rf "$work"; rm -f "$expanded"' EXIT INT TERM
docker compose -f compose.bluegreen.yaml config --format json >"$expanded"

python3 - "$expanded" <<'PY'
import json, sys

config = json.load(open(sys.argv[1]))
services = config.get("services", {})
failures = []


def fail(message):
    failures.append(message)
    print("FAIL", message)


if set(services) != {"deploy-recover", "edge", "vidora-blue", "vidora-green"}:
    fail(f"services must be exactly edge/vidora-blue/vidora-green/deploy-recover, got {sorted(services)}")


def host_ports(name):
    entries = services.get(name, {}).get("ports", []) or []
    return [
        (p.get("host_ip", ""), str(p.get("published", "")), str(p.get("target", "")))
        for p in entries
    ]


expected_ports = {
    "edge": [("127.0.0.1", "8000", "8000")],
    "vidora-blue": [("127.0.0.1", "8001", "8000")],
    "vidora-green": [("127.0.0.1", "8002", "8000")],
}
for name, want in expected_ports.items():
    got = host_ports(name)
    if sorted(got) != sorted(want):
        fail(f"{name} ports = {got}, want {want} (loopback only)")
    for host_ip, _, _ in got:
        if host_ip != "127.0.0.1":
            fail(f"{name} publishes on {host_ip!r}; colours and edge must stay loopback-only")


def data_mount(name):
    for volume in services.get(name, {}).get("volumes", []) or []:
        if str(volume.get("target", "")) == "/data":
            return volume.get("source")
    return None


blue_source, green_source = data_mount("vidora-blue"), data_mount("vidora-green")
if blue_source is None or green_source is None:
    fail("both colours must mount /data")
elif blue_source != green_source:
    fail(f"colours mount different data directories: {blue_source} != {green_source}")


for name in ("vidora-blue", "vidora-green"):
    service = services.get(name, {})
    environment = service.get("environment", {}) or {}
    if environment.get("VIDORA_DEPLOY_MODE") != "bluegreen":
        fail(f"{name} must set VIDORA_DEPLOY_MODE=bluegreen")
    if "VIDORA_DEPLOY_ROLE" not in environment:
        fail(f"{name} must declare VIDORA_DEPLOY_ROLE")
    if environment.get("VIDORA_DATA_DIR") != "/data":
        fail(f"{name} must point VIDORA_DATA_DIR at /data")
    if not service.get("stop_grace_period"):
        fail(f"{name} must keep a stop_grace_period for graceful shutdown")
    env_files = [str(entry.get("path", entry)) for entry in service.get("env_file", []) or []]
    if not env_files:
        # `compose config` normalises env_file away (values fold into
        # environment), so the secrets-file requirement is asserted on the
        # source text below instead.
        pass


# Secrets must arrive through an env_file exactly like compose.yaml — never
# inlined in the YAML where they would land in version control.
import re

source = open("compose.bluegreen.yaml").read()
if source.count("env_file:") != 2:
    fail("both colours must declare env_file for secrets")
if re.search(r"^\s*VIDORA_DATABASE_KEY\s*[:=]", source, re.M):
    fail("secrets must never be inlined in compose.bluegreen.yaml")

# The recovery volumes need stable names so operator CLI runs can mount them.
for volume, want in (("haproxy-state", "vidora-haproxy-state"), ("deploy-state", "vidora-deploy-state")):
    declared = (config.get("volumes", {}) or {}).get(volume, {}) or {}
    if declared.get("name") != want:
        fail(f"volume {volume} must pin name {want}, got {declared.get('name')}")


edge_volumes = services.get("edge", {}).get("volumes", []) or []
if not any(
    str(volume.get("target", "")) == "/usr/local/etc/haproxy/haproxy.cfg"
    and volume.get("read_only")
    for volume in edge_volumes
):
    fail("edge must mount deploy/haproxy.cfg read-only")
if not any(
    str(volume.get("target", "")) == "/var/lib/haproxy"
    and volume.get("type") == "volume"
    for volume in edge_volumes
):
    fail("edge must keep the admin socket on a shared volume (/var/lib/haproxy)")

if failures:
    print(f"{len(failures)} deployment configuration checks failed.")
    sys.exit(1)
print("COMPOSE_CONFIG_OK")
PY

# The edge image is pinned in compose.bluegreen.yaml; re-use the exact resolved
# reference so the syntax check tests the same binary the NAS will run.
edge_image=$(python3 -c '
import json, sys
config = json.load(open(sys.argv[1]))
print(config["services"]["edge"]["image"])
' "$expanded")

docker run --rm \
    -v "$root/deploy/haproxy.cfg:/usr/local/etc/haproxy/haproxy.cfg:ro" \
    "$edge_image" haproxy -c -f /usr/local/etc/haproxy/haproxy.cfg

echo "HAPROXY_CONFIG_OK"
