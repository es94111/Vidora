#!/bin/sh
# Validate the default Vidora project and the legacy updater overlay.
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
for name in ("VIDORA_DOCKER_IMAGE", "VIDORA_CONTAINER_NAME", "VIDORA_HOST_DATA_DIR", "VIDORA_UPDATE_IMAGE", "VIDORA_UPDATER_TOKEN"):
    environment.pop(name, None)


def config(*files, variables=None, source=None):
    args = ["docker", "compose", "--project-directory", str(root),
            "--project-name", "vidora-compose-check", "--env-file", "/dev/null"]
    for file in files:
        args.extend(("-f", file))
    args.extend(("config", "--no-env-resolution", "--format", "json"))
    return json.loads(subprocess.check_output(
        args, env=environment | (variables or {}), input=source, text=True,
    ))


def check(condition, message):
    if not condition:
        sys.exit(f"FAIL {message}")


def mounts(service):
    return {item["target"]: item for item in service.get("volumes", [])}


def services(project, *, prepare_data=False):
    expected = {"vidora", "updater", "prepare-data"} if prepare_data else {"vidora", "updater"}
    check(set(project["services"]) == expected, "unexpected project services")
    app, updater = (project["services"][name] for name in ("vidora", "updater"))
    check(app["environment"]["VIDORA_UPDATER_URL"] == "http://updater:8080", "Vidora must reach the updater privately")
    check(updater["image"] == app["image"], "services must start with the same image")
    check(updater["entrypoint"] == ["/usr/local/bin/vidora-updater"], "updater entrypoint")
    check(updater["environment"]["VIDORA_UPDATE_CONTAINER"] == app["container_name"], "updater target")
    check(not updater.get("ports"), "updater must not publish host ports")
    check("/var/run/docker.sock" not in mounts(app), "Vidora must never mount the Docker socket")
    check(mounts(updater)["/var/run/docker.sock"]["source"] == "/var/run/docker.sock", "updater socket mount")
    check(mounts(updater)["/state"]["source"] == "vidora-updater-state", "updater must persist recovery state")
    check("/state" not in mounts(app), "updater state must be private")
    check(set(updater["networks"]) == {"vidora-updates"}, "updater must only join its internal network")
    check(project["networks"]["vidora-updates"].get("internal") is True, "updater network must be internal")
    check("vidora-updates" in app["networks"], "services must share the internal network")
    check("updater" not in app.get("depends_on", {}), "Vidora must be able to start independently of the updater")
    if prepare_data:
        prepare = project["services"]["prepare-data"]
        check(updater["environment"]["VIDORA_UPDATE_PROJECT"] == project["name"], "updater must target its Compose project")
        check(prepare["image"] == app["image"], "data preparation must use the application image and its UID")
        check(prepare.get("network_mode") == "none", "data preparation must have no network")
        check(mounts(prepare) == {"/data": mounts(app)["/data"]}, "data preparation must mount only the same data directory")
        check(not prepare.get("env_file") and not prepare.get("environment"), "data preparation needs no application credentials")
        check(app["depends_on"]["prepare-data"]["condition"] == "service_completed_successfully",
              "Vidora must wait for preparation of a fresh data directory")
    return app, updater


app, updater = services(config("compose.yaml"), prepare_data=True)
check(updater.get("scale", 1) == 1, "default must start one updater")
check(re.fullmatch(r"es94111/vidora:v\d+\.\d+\.\d+", app["image"]), "default boot image must be a release tag")
check(updater["environment"]["VIDORA_UPDATE_IMAGE"] == "es94111/vidora:latest", "default update channel")
check(app["image"] != updater["environment"]["VIDORA_UPDATE_IMAGE"], "boot image and update tag must be separate")
check(mounts(app)["/data"]["source"] == str(root / "data"), "default data mount must be preserved")
check(app["ports"][0].get("host_ip") == "127.0.0.1", "Vidora must bind to loopback")
check("default" in app["networks"], "Vidora must keep its default network")
auth_directory = "/run/vidora-updater"
check(mounts(app)[auth_directory]["read_only"] is True, "token volume must be read-only for Vidora")
check(mounts(updater)[auth_directory].get("read_only") is not True, "updater must be able to provision the token")
check(mounts(app)[auth_directory]["source"] == mounts(updater)[auth_directory]["source"] == "vidora-updater-auth",
      "both services must use the dedicated token volume")
for service in (app, updater):
    check(service["environment"]["VIDORA_UPDATER_TOKEN_FILE"] == auth_directory + "/token", "shared token path")
    check(service["environment"]["VIDORA_UPDATER_TOKEN"] == "", "default must use generated file credentials")

mirror = "registry.example.test/photos/vidora"
boot = f"{mirror}@sha256:{'a' * 64}"
app, updater = services(config("compose.yaml", variables={
    "VIDORA_DOCKER_IMAGE": boot,
    "VIDORA_CONTAINER_NAME": "vidora-compose-custom",
    "VIDORA_HOST_DATA_DIR": "./vidora-data-check",
    "VIDORA_UPDATE_IMAGE": f"{mirror}:stable",
    "VIDORA_UPDATER_TOKEN": "legacy-value-must-not-win-in-default-compose",
}), prepare_data=True)
check(app["image"] == boot, "explicit startup digest must be preserved")
check(app["container_name"] == "vidora-compose-custom", "explicit container name")
check(mounts(app)["/data"]["source"] == str(root / "vidora-data-check"), "custom data path must be shared")
check(updater["environment"]["VIDORA_UPDATE_IMAGE"] == f"{mirror}:stable", "explicit update tag")
check(app["environment"]["VIDORA_UPDATER_TOKEN"] == updater["environment"]["VIDORA_UPDATER_TOKEN"] == "",
      "default Compose must ignore a legacy environment token")

no_updater = config("compose.yaml", "compose.manual-updates.yaml")
check(no_updater["services"]["updater"].get("scale") == 0, "explicit opt-out must run no updater")
manual_app = no_updater["services"]["vidora"]
check(manual_app["environment"]["VIDORA_UPDATER_URL"] == "", "explicit opt-out must disable web updates")
check(manual_app["environment"]["VIDORA_UPDATER_TOKEN_FILE"] == "", "manual updates need no updater credential")
check("/var/run/docker.sock" not in mounts(manual_app), "manual updates must not expose the Docker socket")
check(mounts(manual_app)["/data"] == mounts(no_updater["services"]["prepare-data"])["/data"],
      "manual updates must preserve the data directory")

legacy_token = "0123456789abcdef0123456789abcdef"
legacy_image = "es94111/vidora:legacy-test"
legacy = config("-", "compose.updates.yaml", variables={
    "VIDORA_DOCKER_IMAGE": legacy_image,
    "VIDORA_UPDATER_TOKEN": legacy_token,
}, source=f"""
services:
  vidora:
    image: {legacy_image}
    volumes: ["original-data:/data"]
    networks: ["proxy"]
volumes:
  original-data:
networks:
  proxy:
""")
app, updater = services(legacy)
check(app["environment"]["VIDORA_UPDATER_TOKEN"] == updater["environment"]["VIDORA_UPDATER_TOKEN"] == legacy_token,
      "legacy project must keep its explicit token")
check(mounts(app)["/data"]["source"] == "original-data", "legacy project must keep its data volume")
check("proxy" in app["networks"], "legacy project must keep its proxy network")
print("COMPOSE_CONFIG_OK")
PY
