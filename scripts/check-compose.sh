#!/bin/sh
# Validate the default Vidora Compose project and its deployment overrides.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
command -v docker >/dev/null 2>&1 || {
    echo "FAIL docker CLI 不可用，無法驗證 Compose 組態" >&2
    exit 1
}
command -v python3 >/dev/null 2>&1 || {
    echo "FAIL python3 不可用，無法驗證 Compose 組態" >&2
    exit 1
}

python3 - "$root" <<'PY'
import json
import os
from pathlib import Path
import re
import subprocess
import sys

root = Path(sys.argv[1])
environment = os.environ.copy()
for name in ("VIDORA_DOCKER_IMAGE", "VIDORA_CONTAINER_NAME", "VIDORA_HOST_DATA_DIR"):
    environment.pop(name, None)


def config(variables=None):
    args = ["docker", "compose", "--project-directory", str(root),
            "--project-name", "vidora-compose-check", "--env-file", "/dev/null",
            "-f", "compose.yaml", "config", "--no-env-resolution", "--format", "json"]
    return json.loads(subprocess.check_output(args, env=environment | (variables or {}), text=True))


def check(condition, message):
    if not condition:
        sys.exit(f"FAIL {message}")


def mounts(service):
    return {item["target"]: item for item in service.get("volumes", [])}


def app_service(project):
    check(set(project["services"]) == {"vidora", "prepare-data"}, "unexpected project services")
    app = project["services"]["vidora"]
    prepare = project["services"]["prepare-data"]
    check(set(mounts(app)) == {"/data"}, "Vidora must mount only its data directory")
    check(mounts(app)["/data"].get("read_only") is not True, "Vidora data must be writable")
    check(prepare["image"] == app["image"], "data preparation must use the application image and its UID")
    check(prepare.get("network_mode") == "none", "data preparation must have no network")
    check(mounts(prepare) == mounts(app), "data preparation must mount only the same data directory")
    check(not prepare.get("env_file") and not prepare.get("environment"), "data preparation needs no application credentials")
    check(app["depends_on"]["prepare-data"]["condition"] == "service_completed_successfully",
          "Vidora must wait for preparation of a fresh data directory")
    check(set(app["networks"]) == {"default"}, "Vidora must keep its default network")
    check(app["ports"][0].get("host_ip") == "127.0.0.1", "Vidora must bind to loopback")
    check(not any(name.startswith("VIDORA_UPDATER_") for name in app["environment"]),
          "Vidora must not configure an updater")
    return app


app = app_service(config())
check(re.fullmatch(r"es94111/vidora:v\d+\.\d+\.\d+", app["image"]), "default boot image must be a release tag")
check(mounts(app)["/data"]["source"] == str(root / "data"), "default data mount must be preserved")

mirror = f"registry.example.test/photos/vidora@sha256:{'a' * 64}"
app = app_service(config({
    "VIDORA_DOCKER_IMAGE": mirror,
    "VIDORA_CONTAINER_NAME": "vidora-compose-custom",
    "VIDORA_HOST_DATA_DIR": "./vidora-data-check",
}))
check(app["image"] == mirror, "explicit startup digest must be preserved")
check(app["container_name"] == "vidora-compose-custom", "explicit container name")
check(mounts(app)["/data"]["source"] == str(root / "vidora-data-check"), "custom data path must be shared")
print("Vidora Compose configuration passed")
PY
