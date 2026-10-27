"""Private, token-authenticated Docker Compose application updater (stdlib only).

Run with ``python -m vidora.docker_updater`` in a separate, unexposed container.
Only that container needs the Docker socket. The Engine API version is
negotiated with the daemon and capped at v1.45 (Docker 20.10+); pulls are
anonymous, and the target must have a Docker healthcheck
and a persistent, writable mount covering its VIDORA_DATA_DIR. Nothing prunes
images or volumes. Container configuration never leaves this process.

POST /check accepts {}. POST /update accepts exactly {"confirm": "UPDATE",
"expected_image_id": "sha256:..."}, using the image from the last completed
check, not a mutable tag. Both return 202 immediately. All endpoints, including
GET /status, require Authorization: Bearer <VIDORA_UPDATER_TOKEN>. Persist /state
across updater restarts: it contains the private rollback journal, not just the
public status. A failed rollback deliberately blocks further mutations.
"""

import copy
import hashlib
import hmac
import http.client
import json
import os
import posixpath
import re
import socket
import sys
import threading
import time
import uuid
from dataclasses import dataclass, field
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import quote, urlencode, urlsplit


API_VERSION_MIN = (1, 41)
API_VERSION_MAX = (1, 45)
API_VERSION_PATTERN = re.compile(r"(\d{1,3})\.(\d{1,3})\Z")
MAX_BODY = 8 * 1024
MAX_RESPONSE = 4 * 1024 * 1024
MAX_PULL_LINE = 64 * 1024
MAX_PULL_BYTES = 64 * 1024 * 1024
HEALTH_TIMEOUT = 300
HEALTH_INTERVAL = 2
OPERATION_LABEL = "io.vidora.updater.operation"
IMAGE_ID = re.compile(r"sha256:[0-9a-f]{64}\Z")
CONTAINER_ID = re.compile(r"[0-9a-f]{64}\Z")
CONTAINER_NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,127}\Z")
PHASES = {"idle", "checking", "current", "available", "updating", "restarting",
          "succeeded", "rolled_back", "failed"}
ACTIVE_PHASES = {"checking", "updating", "restarting"}
RECOVERY_MESSAGE = "無法自動還原容器，請管理者登入伺服器恢復服務；請勿刪除備份容器。"


class SafeFailure(Exception):
    """An intentionally user-safe diagnostic, never a daemon response."""


class EngineError(SafeFailure):
    def __init__(self, status=0):
        super().__init__("Docker 引擎操作失敗。")
        self.status = status


class UnsupportedEngine(SafeFailure):
    def __init__(self):
        super().__init__("Docker Engine 版本過舊（需 20.10／API 1.41 以上），原有服務未變更。")


class RequestFailure(SafeFailure):
    def __init__(self, status, message):
        super().__init__(message)
        self.status = status


def split_image(image):
    """Require a named, explicitly tagged repository, including registry ports."""
    if not isinstance(image, str) or len(image) > 255 or "@" in image:
        raise ValueError("invalid image")
    repository, separator, tag = image.rpartition(":")
    if not separator or not re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}", tag):
        raise ValueError("invalid image")
    components = repository.split("/")
    if len(components) > 1 and ("." in components[0] or ":" in components[0]
                                or components[0] == "localhost"):
        host = components.pop(0)
        hostname, colon, port = host.partition(":")
        if not re.fullmatch(r"[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*", hostname):
            raise ValueError("invalid registry")
        if colon and (not port.isascii() or not port.isdigit() or not 1 <= int(port) <= 65535):
            raise ValueError("invalid registry")
    if not components or not all(re.fullmatch(r"[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*", p)
                                 for p in components):
        raise ValueError("invalid repository")
    return repository, tag


def canonical_repository(repository):
    parts = repository.split("/")
    if parts[0] in {"docker.io", "index.docker.io"}:
        parts = parts[1:]
    elif "." in parts[0] or ":" in parts[0] or parts[0] == "localhost":
        return repository
    if len(parts) == 1:
        parts.insert(0, "library")
    return "docker.io/" + "/".join(parts)


@dataclass(frozen=True)
class Settings:
    token: str = field(repr=False)
    host: str = "0.0.0.0"
    port: int = 8080
    target: str = "vidora"
    image: str = "es94111/vidora:latest"
    state_dir: str = "/state"
    docker_socket: str = "/var/run/docker.sock"
    self_hostname: str = field(default_factory=socket.gethostname)

    def __post_init__(self):
        if not isinstance(self.token, str) or not re.fullmatch(r"[A-Za-z0-9_-]{32,256}", self.token):
            raise ValueError("invalid updater token")
        if not isinstance(self.port, int) or not 1 <= self.port <= 65535:
            raise ValueError("invalid updater port")
        if not CONTAINER_NAME.fullmatch(self.target):
            raise ValueError("invalid target")
        split_image(self.image)
        if not self.host or not os.path.isabs(self.state_dir) or not os.path.isabs(self.docker_socket):
            raise ValueError("invalid updater configuration")

    @classmethod
    def from_environment(cls):
        return cls(
            token=os.environ.get("VIDORA_UPDATER_TOKEN", ""),
            host=os.environ.get("VIDORA_UPDATER_HOST", "0.0.0.0"),
            port=int(os.environ.get("VIDORA_UPDATER_PORT", "8080")),
            target=os.environ.get("VIDORA_UPDATE_CONTAINER", "vidora"),
            image=os.environ.get("VIDORA_UPDATE_IMAGE", "es94111/vidora:latest"),
            state_dir=os.environ.get("VIDORA_UPDATER_STATE_DIR", "/state"),
            docker_socket=os.environ.get("VIDORA_DOCKER_SOCKET", "/var/run/docker.sock"),
        )


class UnixHTTPConnection(http.client.HTTPConnection):
    def __init__(self, socket_path, timeout=30):
        super().__init__("localhost", timeout=timeout)
        self.socket_path = socket_path

    def connect(self):
        connection = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        try:
            connection.settimeout(self.timeout)
            connection.connect(self.socket_path)
        except BaseException:
            connection.close()
            raise
        self.sock = connection


class DockerEngine:
    def __init__(self, socket_path):
        self.socket_path = socket_path
        self._version_lock = threading.Lock()
        self._api_version = None

    def _connection(self, timeout=30):
        return UnixHTTPConnection(self.socket_path, timeout)

    def _api_prefix(self):
        with self._version_lock:
            if self._api_version is None:
                self._api_version = self._negotiate()
            return "/v%d.%d" % self._api_version

    def _negotiate(self):
        connection = None
        try:
            connection = self._connection(timeout=30)
            connection.request("GET", "/version")
            response = connection.getresponse()
            if response.status != 200:
                raise EngineError(response.status)
            raw = response.read(MAX_RESPONSE + 1)
            if len(raw) > MAX_RESPONSE:
                raise EngineError()
            payload = json.loads(raw)
            api_version = payload.get("ApiVersion") if isinstance(payload, dict) else None
            match = API_VERSION_PATTERN.fullmatch(api_version) if isinstance(api_version, str) else None
            if match is None:
                raise EngineError()
            version = (int(match.group(1)), int(match.group(2)))
            if version < API_VERSION_MIN:
                raise UnsupportedEngine()
            return min(version, API_VERSION_MAX)
        except (EngineError, UnsupportedEngine):
            raise
        except (OSError, ValueError, http.client.HTTPException):
            raise EngineError() from None
        finally:
            if connection is not None:
                connection.close()

    def _request(self, method, path, body=None, expected=(200,), timeout=30):
        prefix = self._api_prefix()
        connection = self._connection(timeout)
        try:
            data = None if body is None else json.dumps(body, ensure_ascii=True).encode("utf-8")
            connection.request(method, prefix + path, data,
                               {"Content-Type": "application/json"} if data is not None else {})
            response = connection.getresponse()
            if response.status not in expected:
                raise EngineError(response.status)
            raw = response.read(MAX_RESPONSE + 1)
            if len(raw) > MAX_RESPONSE:
                raise EngineError()
            return json.loads(raw) if raw else None
        except EngineError:
            raise
        except (OSError, ValueError, http.client.HTTPException):
            raise EngineError() from None
        finally:
            connection.close()

    def inspect_container(self, identifier):
        return self._request("GET", "/containers/" + quote(identifier, safe="") + "/json")

    def inspect_image(self, identifier):
        return self._request("GET", "/images/" + quote(identifier, safe="") + "/json")

    def pull_image(self, image, platform):
        repository, tag = split_image(image)
        prefix = self._api_prefix()
        connection = self._connection(timeout=300)
        try:
            connection.request("POST", prefix + "/images/create?" + urlencode(
                {"fromImage": repository, "tag": tag, "platform": platform}), b"")
            response = connection.getresponse()
            if response.status != 200:
                raise EngineError(response.status)
            deadline = time.monotonic() + 1800
            count = 0
            while True:
                line = response.readline(MAX_PULL_LINE + 1)
                if not line:
                    break
                count += len(line)
                if len(line) > MAX_PULL_LINE or count > MAX_PULL_BYTES or time.monotonic() > deadline:
                    raise EngineError()
                if line.strip():
                    event = json.loads(line)
                    if not isinstance(event, dict) or "error" in event or "errorDetail" in event:
                        raise EngineError()
            if count == 0:
                raise EngineError()
        except EngineError:
            raise
        except (OSError, ValueError, http.client.HTTPException):
            raise EngineError() from None
        finally:
            connection.close()

    def stop_container(self, identifier, timeout=30):
        self._request("POST", "/containers/" + quote(identifier, safe="") + "/stop?" +
                      urlencode({"t": timeout}), expected=(204, 304), timeout=timeout + 15)

    def rename_container(self, identifier, name):
        self._request("POST", "/containers/" + quote(identifier, safe="") + "/rename?" +
                      urlencode({"name": name}), expected=(204,))

    def create_container(self, name, specification, platform):
        result = self._request("POST", "/containers/create?" + urlencode({"name": name, "platform": platform}),
                               specification, expected=(201,))
        if not isinstance(result, dict) or not CONTAINER_ID.fullmatch(result.get("Id", "")):
            raise EngineError()
        return result["Id"]

    def start_container(self, identifier):
        self._request("POST", "/containers/" + quote(identifier, safe="") + "/start",
                      expected=(204, 304))

    def remove_container(self, identifier, force=False):
        self._request("DELETE", "/containers/" + quote(identifier, safe="") + "?" +
                      urlencode({"v": "false", "force": "true" if force else "false"}),
                      expected=(204,))

    def disconnect_network(self, network, identifier):
        self._request("POST", "/networks/" + quote(network, safe="") + "/disconnect",
                      {"Container": identifier, "Force": True}, expected=(200,))

    def connect_network(self, network, identifier, endpoint):
        self._request("POST", "/networks/" + quote(network, safe="") + "/connect",
                      {"Container": identifier, "EndpointConfig": endpoint}, expected=(200,))


CONFIG_FIELDS = frozenset("""
Hostname Domainname User AttachStdin AttachStdout AttachStderr ExposedPorts Tty
OpenStdin StdinOnce Env Cmd Healthcheck ArgsEscaped Image Volumes WorkingDir
Entrypoint NetworkDisabled MacAddress Labels StopSignal StopTimeout Shell
""".split())
HOST_CONFIG_FIELDS = frozenset("""
Binds LogConfig NetworkMode PortBindings RestartPolicy VolumeDriver ConsoleSize
CapAdd CapDrop CgroupnsMode Dns DnsOptions DnsSearch ExtraHosts GroupAdd IpcMode
Cgroup PidMode Privileged PublishAllPorts ReadonlyRootfs SecurityOpt StorageOpt
Tmpfs UTSMode UsernsMode ShmSize Sysctls Runtime Isolation MaskedPaths ReadonlyPaths
Init NanoCpus CpuShares Memory CgroupParent BlkioWeight BlkioWeightDevice
BlkioDeviceReadBps BlkioDeviceWriteBps BlkioDeviceReadIOps BlkioDeviceWriteIOps
CpuPeriod CpuQuota CpuRealtimePeriod CpuRealtimeRuntime CpusetCpus CpusetMems
Devices DeviceCgroupRules DeviceRequests KernelMemory KernelMemoryTCP
MemoryReservation MemorySwap MemorySwappiness OomKillDisable PidsLimit Ulimits
CpuCount CpuPercent IOMaximumIOps IOMaximumBandwidth Mounts OomScoreAdj Annotations
""".split())
MOUNT_FIELDS = {"Type", "Source", "Target", "ReadOnly", "Consistency", "BindOptions",
                "VolumeOptions", "TmpfsOptions"}


def selected(mapping, keys):
    return {key: copy.deepcopy(value) for key, value in mapping.items() if key in keys}


def network_endpoints(container):
    endpoints = {}
    identifier = container["Id"]
    for name, original in (container.get("NetworkSettings", {}).get("Networks") or {}).items():
        if not isinstance(name, str) or not name or not isinstance(original, dict):
            raise SafeFailure("容器網路設定不受支援，原有服務未變更。")
        endpoint = selected(original, {"IPAMConfig", "Links", "Aliases", "DriverOpts"})
        if endpoint.get("IPAMConfig"):
            endpoint["IPAMConfig"] = selected(endpoint["IPAMConfig"],
                                               {"IPv4Address", "IPv6Address", "LinkLocalIPs"})
        if endpoint.get("Aliases"):
            endpoint["Aliases"] = [alias for alias in endpoint["Aliases"]
                                   if alias not in {identifier, identifier[:12]}]
        endpoints[name] = endpoint
    return endpoints


def target_fingerprint(container):
    # Hash, rather than persist, the environment and other confidential settings.
    material = {"Config": container.get("Config"), "HostConfig": container.get("HostConfig"),
                "Mounts": container.get("Mounts"), "Networks": network_endpoints(container)}
    return hashlib.sha256(json.dumps(material, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def image_version(image):
    config = image.get("Config") or {}
    value = next((entry.partition("=")[2] for entry in config.get("Env") or []
                  if isinstance(entry, str) and entry.startswith("VIDORA_VERSION=")), None)
    if not value:
        value = (config.get("Labels") or {}).get("org.opencontainers.image.version")
    return value if isinstance(value, str) and re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._+\-]{0,127}", value) else None


def image_platform(image):
    operating_system, architecture, variant = image.get("Os"), image.get("Architecture"), image.get("Variant")
    if operating_system != "linux" or not isinstance(architecture, str) or not re.fullmatch(r"[a-z0-9_]+", architecture):
        raise SafeFailure("無法確認映像檔平台，原有服務未變更。")
    if variant and (not isinstance(variant, str) or not re.fullmatch(r"[A-Za-z0-9_.-]+", variant)):
        raise SafeFailure("無法確認映像檔平台，原有服務未變更。")
    return operating_system + "/" + architecture + ("/" + variant if variant else "")


def _mount_destination(binding):
    pieces = binding.split(":")
    if len(pieces) == 1:
        return pieces[0]
    if len(pieces) == 2 and not pieces[1].startswith("/"):
        return pieces[0]
    return pieces[1] if len(pieces) in (2, 3) else ""


def preserve_mounts(container, host_config):
    config = container["Config"]
    data_dir = next((entry.partition("=")[2] for entry in config.get("Env") or []
                     if entry.startswith("VIDORA_DATA_DIR=")), "/data")
    if not data_dir.startswith("/") or posixpath.normpath(data_dir) != data_dir or data_dir == "/":
        raise SafeFailure("資料目錄必須使用明確的持久化掛載，原有服務未變更。")
    actual = container.get("Mounts") or []
    covering = [mount for mount in actual if isinstance(mount.get("Destination"), str) and
                (data_dir == mount["Destination"] or data_dir.startswith(mount["Destination"].rstrip("/") + "/"))]
    covering.sort(key=lambda mount: len(mount["Destination"]), reverse=True)
    if not covering or covering[0].get("Type") not in {"bind", "volume"} or covering[0].get("RW") is not True:
        raise SafeFailure("找不到可寫入的持久化資料掛載，原有服務未變更。")
    binds = host_config.get("Binds") or []
    mounts = [selected(mount, MOUNT_FIELDS) for mount in host_config.get("Mounts") or []]
    targets = {_mount_destination(binding) for binding in binds}
    targets.update(mount.get("Target") for mount in mounts)
    targets.update((host_config.get("Tmpfs") or {}).keys())
    for original in actual:
        kind, destination = original.get("Type"), original.get("Destination")
        if kind not in {"bind", "volume", "tmpfs"} or not isinstance(destination, str) or not destination.startswith("/"):
            raise SafeFailure("容器掛載方式不受支援，原有服務未變更。")
        if kind == "volume":
            name = original.get("Name")
            if not isinstance(name, str) or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]*", name):
                raise SafeFailure("無法保留原有資料卷，原有服務未變更。")
            for index, binding in enumerate(binds):
                if _mount_destination(binding) == destination:
                    pieces = binding.split(":")
                    options = pieces[2] if len(pieces) == 3 else (
                        pieces[1] if len(pieces) == 2 and not pieces[1].startswith("/") else "")
                    binds[index] = name + ":" + destination + (":" + options if options else "")
            for mount in mounts:
                if mount.get("Target") == destination:
                    mount["Source"] = name
            if destination not in targets:
                mounts.append({"Type": "volume", "Source": name, "Target": destination,
                               "ReadOnly": not original.get("RW", True)})
        elif destination not in targets:
            if kind == "tmpfs":
                raise SafeFailure("無法完整保留暫存掛載設定，原有服務未變更。")
            source = original.get("Source")
            if not isinstance(source, str) or not source.startswith("/"):
                raise SafeFailure("無法保留原有資料掛載，原有服務未變更。")
            mounts.append({"Type": "bind", "Source": source, "Target": destination,
                           "ReadOnly": not original.get("RW", True),
                           "BindOptions": {"Propagation": original.get("Propagation") or "rprivate"}})
        targets.add(destination)
    if any(path not in {mount.get("Destination") for mount in actual}
           for path in config.get("Volumes") or {}):
        raise SafeFailure("容器資料卷設定不完整，原有服務未變更。")
    if binds:
        host_config["Binds"] = binds
    if mounts:
        host_config["Mounts"] = mounts


def replacement_specification(container, image_id, operation_id, new_image=None):
    original = container.get("HostConfig") or {}
    if original.get("AutoRemove") or original.get("VolumesFrom") or original.get("Links") or original.get("ContainerIDFile"):
        raise SafeFailure("此容器設定不支援安全還原，原有服務未變更。")
    for field_name in ("NetworkMode", "IpcMode", "PidMode", "UTSMode"):
        if str(original.get(field_name, "")).startswith("container:"):
            raise SafeFailure("共用容器命名空間不支援安全更新，原有服務未變更。")
    config = selected(container["Config"], CONFIG_FIELDS)
    if any(str(key).startswith("com.docker.swarm.") for key in (config.get("Labels") or {})):
        raise SafeFailure("此更新服務不支援 Swarm 管理的容器。")
    healthcheck = config.get("Healthcheck") or {}
    if not healthcheck.get("Test") or healthcheck["Test"][0] == "NONE":
        raise SafeFailure("容器必須啟用 Docker 健康檢查，原有服務未變更。")
    host_config = selected(original, HOST_CONFIG_FIELDS)
    preserve_mounts(container, host_config)
    config["Image"] = image_id
    if new_image is not None:
        metadata_keys = {"VIDORA_VERSION", "VIDORA_BUILD_COMMIT"}
        config["Env"] = [entry for entry in config.get("Env") or []
                         if entry.partition("=")[0] not in metadata_keys]
        config["Env"].extend(entry for entry in (new_image.get("Config") or {}).get("Env") or []
                             if entry.partition("=")[0] in metadata_keys)
    config["Labels"] = dict(config.get("Labels") or {}, **{OPERATION_LABEL: operation_id})
    config["HostConfig"] = host_config
    endpoints = network_endpoints(container)
    if original.get("NetworkMode") not in {"host", "none"}:
        config["NetworkingConfig"] = {"EndpointsConfig": endpoints}
    return config


def utc_now():
    return datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")


def empty_status():
    return {"phase": "idle", "message": "尚未檢查 Docker 更新。", "current_image_id": None,
            "latest_image_id": None, "current_version": None, "latest_version": None,
            "checked_at": None, "started_at": None, "finished_at": None,
            "operation_id": "", "can_update": False}


class Updater:
    def __init__(self, settings, engine=None, *, monotonic=time.monotonic, sleep=time.sleep):
        self.settings = settings
        self.engine = engine if engine is not None else DockerEngine(settings.docker_socket)
        self._monotonic = monotonic
        self._sleep = sleep
        self._lock = threading.RLock()
        self._status = empty_status()
        self._checked = None
        self._transaction = None
        self._busy = False
        self._blocked = False
        self._thread = None
        self._state_path = Path(settings.state_dir) / "status.json"
        self._state_path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        self._restore()

    def status(self):
        with self._lock:
            return copy.deepcopy(self._status)

    def _save(self):
        envelope = {"schema": 1, "status": self._status, "checked": self._checked,
                    "transaction": self._transaction, "recovery_required": self._blocked}
        data = json.dumps(envelope, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
        scratch = self._state_path.with_name(".status-" + uuid.uuid4().hex + ".json")
        try:
            descriptor = os.open(scratch, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            with os.fdopen(descriptor, "wb") as handle:
                handle.write(data)
                handle.flush()
                os.fsync(handle.fileno())
            os.replace(scratch, self._state_path)
            directory = os.open(self._state_path.parent, os.O_RDONLY)
            try:
                os.fsync(directory)
            finally:
                os.close(directory)
        finally:
            try:
                scratch.unlink()
            except FileNotFoundError:
                pass

    def _restore(self):
        try:
            descriptor = os.open(self._state_path, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
        except FileNotFoundError:
            self._save()
            return
        try:
            with os.fdopen(descriptor, "rb") as handle:
                os.fchmod(handle.fileno(), 0o600)
                raw = handle.read(MAX_RESPONSE + 1)
            if len(raw) > MAX_RESPONSE:
                raise ValueError()
            saved = json.loads(raw)
            status = saved["status"]
            if saved.get("schema") != 1 or set(status) != set(empty_status()) or status["phase"] not in PHASES:
                raise ValueError()
            for key in ("current_image_id", "latest_image_id"):
                if status[key] is not None and not IMAGE_ID.fullmatch(status[key]):
                    raise ValueError()
            if not isinstance(status["message"], str) or len(status["message"]) > 512 or type(status["can_update"]) is not bool:
                raise ValueError()
            for key in ("current_version", "latest_version"):
                if status[key] is not None and not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._+\-]{0,127}", status[key]):
                    raise ValueError()
            for key in ("checked_at", "started_at", "finished_at"):
                if status[key] is not None and datetime.fromisoformat(status[key].replace("Z", "+00:00")).tzinfo is None:
                    raise ValueError()
            if status["operation_id"] and str(uuid.UUID(status["operation_id"])) != status["operation_id"]:
                raise ValueError()
            checked = saved.get("checked")
            if checked is not None:
                if not isinstance(checked, dict) or set(checked) != {
                        "container_id", "current_image_id", "latest_image_id", "fingerprint", "platform"}:
                    raise ValueError()
                if not CONTAINER_ID.fullmatch(checked["container_id"]) or not re.fullmatch(r"[0-9a-f]{64}", checked["fingerprint"]):
                    raise ValueError()
                for key in ("current_image_id", "latest_image_id"):
                    if not IMAGE_ID.fullmatch(checked[key]) or checked[key] != status[key]:
                        raise ValueError()
                if not re.fullmatch(r"linux/[a-z0-9_]+(?:/[A-Za-z0-9_.-]+)?", checked["platform"]):
                    raise ValueError()
            if status["can_update"] and (not checked or status["phase"] != "available" or
                                         checked["current_image_id"] == checked["latest_image_id"]):
                raise ValueError()
            self._status = status
            self._checked = checked
            self._transaction = saved.get("transaction")
            self._blocked = bool(saved.get("recovery_required"))
            if self._transaction:
                self._validate_transaction(self._transaction)
        except (OSError, ValueError, TypeError, KeyError, AttributeError):
            self._status = empty_status()
            self._status.update(phase="failed", message="更新狀態無法讀取，請管理者檢查更新服務。", finished_at=utc_now())
            self._checked = None
            self._transaction = None
            self._blocked = True
            self._save()
            return
        if self._blocked:
            self._status.update(phase="failed", message=RECOVERY_MESSAGE, can_update=False)
            self._save()
        elif self._transaction:
            self._busy = True
            self._status.update(phase="restarting", message="更新服務已重新啟動，正在恢復容器狀態。", can_update=False)
            self._save()
            self._thread = threading.Thread(target=self._recover, daemon=True)
            self._thread.start()
        elif status["phase"] in ACTIVE_PHASES:
            self._checked = None
            self._status.update(phase="failed", message="更新服務曾中斷，原有容器未進入替換；請重新檢查更新。",
                                can_update=False, finished_at=utc_now())
            self._save()

    def _validate_transaction(self, transaction):
        operation_id = str(uuid.UUID(transaction["operation_id"]))
        if operation_id != self._status["operation_id"] or transaction["original_name"] != self.settings.target:
            raise ValueError()
        if transaction["backup_name"] != self.settings.target + "-vidora-backup-" + operation_id.replace("-", ""):
            raise ValueError()
        if not CONTAINER_ID.fullmatch(transaction["old_id"]) or not IMAGE_ID.fullmatch(transaction["old_image_id"]):
            raise ValueError()
        if not IMAGE_ID.fullmatch(transaction["image_id"]) or (transaction.get("new_id") and not CONTAINER_ID.fullmatch(transaction["new_id"])):
            raise ValueError()
        if not isinstance(transaction["endpoints"], dict):
            raise ValueError()

    def _publish(self, **updates):
        with self._lock:
            self._status.update(updates)
            self._save()

    def _finish(self, phase, message, **updates):
        with self._lock:
            self._status.update(phase=phase, message=message, can_update=False, finished_at=utc_now())
            self._status.update(updates)
            try:
                self._save()
            except OSError:
                self._blocked = True
                self._status.update(phase="failed", message="無法儲存更新狀態，請管理者檢查更新服務。", can_update=False)

    def begin_check(self):
        return self._begin("check")

    def begin_update(self, expected_image_id):
        return self._begin("update", expected_image_id)

    def _begin(self, operation, expected_image_id=None):
        with self._lock:
            if self._busy:
                raise RequestFailure(409, "已有 Docker 更新作業正在執行。")
            if self._blocked:
                raise RequestFailure(503, RECOVERY_MESSAGE)
            if operation == "update" and (
                    not self._checked or not self._status["can_update"] or
                    expected_image_id != self._checked.get("latest_image_id") or
                    not isinstance(expected_image_id, str) or not IMAGE_ID.fullmatch(expected_image_id) or
                    expected_image_id == self._checked.get("current_image_id")):
                raise RequestFailure(409, "更新確認已失效，請重新檢查最新版本。")
            if operation == "check":
                self._checked = None
            self._busy = True
            self._status.update(phase="checking" if operation == "check" else "updating",
                                message="正在下載並檢查最新映像檔。" if operation == "check" else "正在準備安全更新。",
                                operation_id=str(uuid.uuid4()), started_at=utc_now(), finished_at=None, can_update=False)
            try:
                self._save()
                response = copy.deepcopy(self._status)
                self._thread = threading.Thread(target=self._run, args=(operation, expected_image_id), daemon=True)
                self._thread.start()
            except (OSError, RuntimeError):
                self._busy = False
                self._blocked = True
                self._finish("failed", "無法啟動更新作業，請管理者檢查更新服務。")
                raise RequestFailure(503, "無法啟動 Docker 更新作業。") from None
            return response

    def _run(self, operation, expected_image_id):
        try:
            if operation == "check":
                self._check()
            else:
                self._update(expected_image_id)
        except SafeFailure as error:
            self._finish("failed", str(error))
        except OSError:
            self._blocked = True
            self._finish("failed", "無法儲存更新狀態，請管理者檢查更新服務。")
        except Exception:
            self._finish("failed", "Docker 更新作業失敗，原有服務未變更；請稍後重新檢查。")
        finally:
            with self._lock:
                self._busy = False

    def _validate_target(self, container, image):
        identifier = container.get("Id", "")
        if not CONTAINER_ID.fullmatch(identifier) or container.get("Name") != "/" + self.settings.target:
            raise SafeFailure("指定的應用程式容器不符合設定，原有服務未變更。")
        config = container.get("Config") or {}
        command = (config.get("Entrypoint") or []) + (config.get("Cmd") or [])
        hostname = self.settings.self_hostname
        if (hostname and identifier.startswith(hostname)) or any("vidora.docker_updater" in str(arg) for arg in command):
            raise SafeFailure("更新服務不可更新自身容器。")
        state = container.get("State") or {}
        if not state.get("Running") or state.get("Paused") or state.get("Restarting") or state.get("Dead") or state.get("Status") != "running":
            raise SafeFailure("應用程式容器必須正常執行，原有服務未變更。")
        if (state.get("Health") or {}).get("Status") != "healthy":
            raise SafeFailure("原有容器尚未通過健康檢查，請先恢復服務。")
        if image.get("Id") != container.get("Image") or not IMAGE_ID.fullmatch(image.get("Id", "")):
            raise SafeFailure("無法確認目前映像檔，原有服務未變更。")
        expected_repository = canonical_repository(split_image(self.settings.image)[0])
        references = [config.get("Image", "")] + (image.get("RepoTags") or [])
        for digest in image.get("RepoDigests") or []:
            repository, _, checksum = digest.partition("@")
            if IMAGE_ID.fullmatch(checksum) and canonical_repository(repository) == expected_repository:
                break
        else:
            for reference in references:
                try:
                    repository, _ = split_image(reference)
                except ValueError:
                    continue
                if canonical_repository(repository) == expected_repository:
                    break
            else:
                raise SafeFailure("目標容器不是設定的 Vidora 映像檔，已拒絕更新。")
        replacement_specification(container, image["Id"], self._status["operation_id"])

    def _current(self):
        container = self.engine.inspect_container(self.settings.target)
        image = self.engine.inspect_image(container.get("Image", ""))
        self._validate_target(container, image)
        return container, image

    def _check(self):
        container, current = self._current()
        self._publish(current_image_id=current["Id"], current_version=image_version(current),
                      latest_image_id=None, latest_version=None)
        platform = image_platform(current)
        try:
            self.engine.pull_image(self.settings.image, platform=platform)
            latest = self.engine.inspect_image(self.settings.image)
        except Exception:
            raise SafeFailure("無法下載最新映像檔，原有服務未變更；請稍後重新檢查。") from None
        if not IMAGE_ID.fullmatch(latest.get("Id", "")) or image_platform(latest) != platform:
            raise SafeFailure("最新映像檔平台與原有容器不符，原有服務未變更。")
        after = self.engine.inspect_container(self.settings.target)
        if (after.get("Id"), after.get("Image"), target_fingerprint(after)) != (
                container["Id"], current["Id"], target_fingerprint(container)):
            raise SafeFailure("檢查期間容器設定已變更，請重新檢查更新。")
        different = current["Id"] != latest["Id"]
        with self._lock:
            self._checked = {"container_id": container["Id"], "current_image_id": current["Id"],
                             "latest_image_id": latest["Id"], "fingerprint": target_fingerprint(container),
                             "platform": platform}
            self._finish("available" if different else "current",
                         "已有新版 Docker 映像檔可供更新。" if different else "目前已是最新 Docker 映像檔。",
                         latest_image_id=latest["Id"], latest_version=image_version(latest),
                         checked_at=utc_now(), can_update=different)

    def _stage(self, stage):
        with self._lock:
            self._transaction["stage"] = stage
            self._save()

    def _update(self, expected_image_id):
        container, current = self._current()
        checked = self._checked
        latest = self.engine.inspect_image(self.settings.image)
        if (latest.get("Id") != expected_image_id or container["Id"] != checked["container_id"] or
                current["Id"] != checked["current_image_id"] or target_fingerprint(container) != checked["fingerprint"] or
                image_platform(latest) != checked["platform"] or image_platform(current) != checked["platform"]):
            raise SafeFailure("映像檔或容器已變更，原有服務未變更；請重新檢查更新。")
        operation_id = self._status["operation_id"]
        specification = replacement_specification(container, expected_image_id, operation_id, latest)
        endpoints = network_endpoints(container)
        if container.get("HostConfig", {}).get("NetworkMode") in {"host", "none"}:
            endpoints = {}
        transaction = {"operation_id": operation_id, "old_id": container["Id"],
                       "old_image_id": current["Id"], "image_id": expected_image_id,
                       "original_name": self.settings.target,
                       "backup_name": self.settings.target + "-vidora-backup-" + operation_id.replace("-", ""),
                       "new_id": None, "endpoints": endpoints, "stage": "prepared"}
        # Revalidate before journaling downtime; create by immutable image ID.
        final = self.engine.inspect_container(self.settings.target)
        if final.get("Id") != container["Id"] or final.get("Image") != current["Id"] or target_fingerprint(final) != checked["fingerprint"]:
            raise SafeFailure("容器設定已變更，請重新檢查更新。")
        if self.engine.inspect_image(self.settings.image).get("Id") != expected_image_id:
            raise SafeFailure("最新映像檔已變更，請重新檢查更新。")
        with self._lock:
            self._transaction = transaction
            self._save()
        try:
            stop_timeout = container["Config"].get("StopTimeout", 30)
            if type(stop_timeout) is not int or not 0 <= stop_timeout <= 600:
                stop_timeout = 30
            self.engine.stop_container(container["Id"], timeout=stop_timeout)
            self._stage("stopped")
            self.engine.rename_container(container["Id"], transaction["backup_name"])
            self._stage("renamed")
            for network in endpoints:
                self.engine.disconnect_network(network, container["Id"])
            self._stage("detached")
            # Docker API 1.41–1.43 only accepts one endpoint during creation.
            # Attach the remaining networks before starting the replacement.
            primary = container["HostConfig"].get("NetworkMode")
            if primary not in endpoints:
                primary = next((name for name, endpoint in container.get("NetworkSettings", {}).get("Networks", {}).items()
                                if name in endpoints and endpoint.get("NetworkID") == primary), next(iter(endpoints), None))
            if primary:
                specification["NetworkingConfig"] = {"EndpointsConfig": {primary: endpoints[primary]}}
            transaction["new_id"] = self.engine.create_container(self.settings.target, specification,
                                                                 platform=checked["platform"])
            self._stage("created")
            for network, endpoint in endpoints.items():
                if network != primary:
                    self.engine.connect_network(network, transaction["new_id"], endpoint)
            self._stage("connected")
            self._publish(phase="restarting", message="正在啟動新版容器並等待健康檢查。")
            self.engine.start_container(transaction["new_id"])
            self._stage("started")
            healthy = self._wait_healthy(transaction["new_id"])
            if healthy.get("Name") != "/" + self.settings.target or healthy.get("Image") != expected_image_id:
                raise SafeFailure("新版容器設定在更新期間遭到變更。")
            self._stage("healthy")
        except Exception:
            self._restore_previous()
            return
        self._complete_update(transaction, image_version(latest))

    def _complete_update(self, transaction, version):
        # A durable healthy journal is the commit point. Cleanup failure (or a
        # lost DELETE response) must not stop an already healthy replacement.
        message = "Docker 更新完成，新版容器已通過健康檢查；是否重新整理頁面由使用者決定。"
        try:
            old = self._find_container(transaction["old_id"])
            if old:
                if (old.get("Image") != transaction["old_image_id"] or
                        old.get("Name") != "/" + transaction["backup_name"] or
                        old.get("State", {}).get("Running")):
                    raise SafeFailure(RECOVERY_MESSAGE)
                self.engine.remove_container(old["Id"])
        except Exception:
            message = "新版容器已通過健康檢查；舊備份容器清理未確認，請管理者檢查，勿刪除資料卷。頁面不會自動重新整理。"
        self._transaction = None
        self._checked = None
        self._finish("succeeded", message, current_image_id=transaction["image_id"], current_version=version)

    def _wait_healthy(self, identifier):
        deadline = self._monotonic() + HEALTH_TIMEOUT
        while True:
            container = self.engine.inspect_container(identifier)
            state = container.get("State") or {}
            health = (state.get("Health") or {}).get("Status")
            if not state.get("Running") or state.get("Dead") or state.get("Paused") or state.get("Status") in {"exited", "dead", "removing"} or health == "unhealthy":
                raise SafeFailure("容器未通過健康檢查。")
            if health == "healthy" and not state.get("Restarting"):
                return container
            if self._monotonic() >= deadline:
                raise SafeFailure("等待容器健康檢查逾時。")
            self._sleep(HEALTH_INTERVAL)

    def _find_container(self, identifier):
        try:
            return self.engine.inspect_container(identifier)
        except EngineError as error:
            if error.status == 404:
                return None
            raise

    def _replacement(self, transaction):
        candidate = self._find_container(transaction.get("new_id") or transaction["original_name"])
        if candidate is None or candidate.get("Id") == transaction["old_id"]:
            return None
        if (candidate.get("Image") != transaction["image_id"] or
                (candidate.get("Config", {}).get("Labels") or {}).get(OPERATION_LABEL) != transaction["operation_id"]):
            raise SafeFailure(RECOVERY_MESSAGE)
        return candidate

    def _rollback(self, transaction):
        old = self._find_container(transaction["old_id"])
        if old is None or old.get("Image") != transaction["old_image_id"] or old.get("Name") not in {
                "/" + transaction["original_name"], "/" + transaction["backup_name"]}:
            raise SafeFailure(RECOVERY_MESSAGE)
        replacement = self._replacement(transaction)
        if replacement:
            if replacement.get("State", {}).get("Running"):
                try:
                    self.engine.stop_container(replacement["Id"], timeout=10)
                except EngineError:
                    pass
            self.engine.remove_container(replacement["Id"], force=True)
        occupied = self._find_container(transaction["original_name"])
        if occupied and occupied.get("Id") != old["Id"]:
            raise SafeFailure(RECOVERY_MESSAGE)
        if old["Name"] != "/" + transaction["original_name"]:
            self.engine.rename_container(old["Id"], transaction["original_name"])
        attached = (old.get("NetworkSettings") or {}).get("Networks") or {}
        for network, endpoint in transaction["endpoints"].items():
            if network not in attached:
                self.engine.connect_network(network, old["Id"], endpoint)
        if not old.get("State", {}).get("Running"):
            self.engine.start_container(old["Id"])
        healthy = self._wait_healthy(old["Id"])
        if healthy.get("Name") != "/" + transaction["original_name"] or healthy.get("Image") != transaction["old_image_id"]:
            raise SafeFailure(RECOVERY_MESSAGE)

    def _restore_previous(self):
        transaction = self._transaction
        try:
            # Journal failures must never prevent a best-effort rollback.
            try:
                self._publish(phase="restarting", message="新版容器啟動失敗，正在還原原有容器。")
            except OSError:
                pass
            self._rollback(transaction)
        except Exception:
            self._blocked = True
            self._finish("failed", RECOVERY_MESSAGE)
            return
        self._transaction = None
        self._checked = None
        self._finish("rolled_back", "更新未完成，已還原原有容器並通過健康檢查。",
                     current_image_id=transaction["old_image_id"])

    def _recover(self):
        try:
            transaction = self._transaction
            if transaction.get("stage") == "healthy":
                replacement = self._replacement(transaction)
                if replacement and replacement.get("Name") == "/" + transaction["original_name"]:
                    try:
                        healthy = self._wait_healthy(replacement["Id"])
                        if healthy.get("Name") != "/" + transaction["original_name"]:
                            raise SafeFailure(RECOVERY_MESSAGE)
                    except Exception:
                        self._restore_previous()
                    else:
                        self._complete_update(transaction, self._status["latest_version"])
                    return
            self._restore_previous()
        except Exception:
            self._blocked = True
            self._finish("failed", RECOVERY_MESSAGE)
        finally:
            with self._lock:
                self._busy = False


class UpdaterHTTPServer(ThreadingHTTPServer):
    daemon_threads = True
    allow_reuse_address = True

    def __init__(self, address, updater):
        self.updater = updater
        super().__init__(address, UpdaterRequestHandler)

    def handle_error(self, request, client_address):
        # BaseServer otherwise logs a traceback, potentially including secrets.
        pass


class UpdaterRequestHandler(BaseHTTPRequestHandler):
    server_version = "VidoraUpdater"
    sys_version = ""
    protocol_version = "HTTP/1.1"

    def setup(self):
        super().setup()
        self.connection.settimeout(10)

    def log_message(self, format, *args):
        pass

    def log_error(self, format, *args):
        pass

    def _json(self, status, payload):
        self.close_connection = True
        encoded = json.dumps(payload, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(encoded)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Connection", "close")
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(encoded)

    def send_error(self, code, message=None, explain=None):
        self._json(code, {"error": "無效的更新服務請求。"})

    def _authorize(self):
        values = self.headers.get_all("Authorization", [])
        expected = ("Bearer " + self.server.updater.settings.token).encode("ascii")
        supplied = values[0].encode("latin-1") if len(values) == 1 else b""
        if not hmac.compare_digest(supplied, expected):
            raise RequestFailure(401, "更新服務驗證失敗。")
        hosts = self.headers.get_all("Host", [])
        if len(hosts) != 1 or not hosts[0] or len(hosts[0]) > 255 or re.search(r"[\s/@?#\\]", hosts[0]):
            raise RequestFailure(400, "無效的更新服務請求。")
        try:
            host = urlsplit("//" + hosts[0])
            if not host.hostname or (host.port is not None and not 1 <= host.port <= 65535):
                raise ValueError()
        except ValueError:
            raise RequestFailure(400, "無效的更新服務請求。") from None
        if self.headers.get_all("Origin") is not None:
            raise RequestFailure(403, "更新服務不接受瀏覽器跨來源請求。")
        if self.headers.get_all("Transfer-Encoding") is not None or self.headers.get_all("Content-Encoding") is not None:
            raise RequestFailure(400, "更新服務不接受編碼或串流請求。")

    def _body(self):
        lengths = self.headers.get_all("Content-Length", [])
        if not lengths:
            raise RequestFailure(411, "更新服務需要明確的請求長度。")
        if len(lengths) != 1 or not re.fullmatch(r"[0-9]{1,10}", lengths[0]):
            raise RequestFailure(400, "無效的請求長度。")
        length = int(lengths[0])
        if length > MAX_BODY:
            raise RequestFailure(413, "更新服務請求過大。")
        types = self.headers.get_all("Content-Type", [])
        if len(types) != 1 or not re.fullmatch(r"application/json(?:\s*;\s*charset=utf-8)?", types[0], re.I):
            raise RequestFailure(415, "更新服務僅接受 JSON 請求。")
        raw = self.rfile.read(length)
        if len(raw) != length:
            raise RequestFailure(400, "無效的 JSON 請求。")

        def unique_object(pairs):
            result = {}
            for key, value in pairs:
                if key in result:
                    raise ValueError()
                result[key] = value
            return result

        def reject_constant(value):
            raise ValueError()

        try:
            data = json.loads(raw.decode("utf-8"), object_pairs_hook=unique_object,
                              parse_constant=reject_constant)
            if not isinstance(data, dict):
                raise ValueError()
        except (ValueError, UnicodeError, RecursionError):
            raise RequestFailure(400, "無效的 JSON 請求。") from None
        return data

    def _dispatch(self):
        try:
            self._authorize()
            if self.path not in {"/status", "/check", "/update"}:
                raise RequestFailure(404, "找不到更新服務端點。")
            expected_method = "GET" if self.path == "/status" else "POST"
            if self.command != expected_method:
                raise RequestFailure(405, "此更新服務端點不接受該方法。")
            if self.command == "GET":
                lengths = self.headers.get_all("Content-Length", [])
                if lengths not in ([], ["0"]):
                    raise RequestFailure(400, "狀態查詢不可包含請求內容。")
                self._json(200, self.server.updater.status())
                return
            data = self._body()
            if self.path == "/check":
                if data:
                    raise RequestFailure(400, "檢查更新請求不可包含其他設定。")
                status = self.server.updater.begin_check()
            else:
                if (set(data) != {"confirm", "expected_image_id"} or data["confirm"] != "UPDATE" or
                        not isinstance(data["expected_image_id"], str) or not IMAGE_ID.fullmatch(data["expected_image_id"])):
                    raise RequestFailure(400, "更新需要明確確認及已檢查的映像檔識別碼。")
                status = self.server.updater.begin_update(data["expected_image_id"])
            self._json(202, status)
        except RequestFailure as error:
            self._json(error.status, {"error": str(error)})
        except (OSError, ValueError):
            self._json(400, {"error": "無效的更新服務請求。"})
        except Exception:
            self._json(500, {"error": "更新服務暫時無法處理請求。"})

    do_GET = _dispatch
    do_POST = _dispatch
    do_HEAD = _dispatch
    do_OPTIONS = _dispatch
    do_PUT = _dispatch
    do_PATCH = _dispatch
    do_DELETE = _dispatch
    do_TRACE = _dispatch
    do_CONNECT = _dispatch

    def __getattr__(self, name):
        if name.startswith("do_"):
            return self._dispatch
        raise AttributeError(name)


def main():
    try:
        settings = Settings.from_environment()
        updater = Updater(settings)
        server = UpdaterHTTPServer((settings.host, settings.port), updater)
    except Exception:
        print("Docker 更新服務無法啟動；請檢查權杖、設定與狀態儲存空間。", file=sys.stderr)
        return 1
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
