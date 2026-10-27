"""Administrator bridge to the isolated updater; the web process never opens Docker."""
import hashlib
import http.client
import json
import os
import re
import urllib.parse
from functools import lru_cache
from pathlib import Path

from . import admin, app_version, build_commit

PHASES = {"idle", "checking", "current", "available", "updating", "restarting", "succeeded", "rolled_back", "failed"}
IMAGE_ID = re.compile(r"sha256:[0-9a-f]{64}")
MAX_RESPONSE_BYTES = 16384


@lru_cache(maxsize=1)
def client_build():
    """Public, process-stable build identity; never expose updater configuration."""
    version, commit = app_version(), build_commit()
    digest = hashlib.sha256((version + "\0" + commit).encode("utf-8"))
    static_dir = Path(__file__).resolve().parent.parent / "static"
    for path in sorted(static_dir.iterdir()):
        if path.is_file() and path.suffix in {".html", ".js", ".css"}:
            digest.update(path.name.encode("utf-8") + b"\0")
            digest.update(path.read_bytes())
    return {"version": version, "build_commit": commit, "revision": digest.hexdigest()}


def _configuration():
    url = os.environ.get("VIDORA_UPDATER_URL", "").strip()
    token = os.environ.get("VIDORA_UPDATER_TOKEN", "").strip()
    if not url:
        raise admin.AdminError(503, "尚未啟用網頁更新；請先依 README 設定 Docker Compose 的獨立更新服務。")
    try:
        parsed = urllib.parse.urlsplit(url)
        valid = (parsed.scheme in {"http", "https"} and parsed.hostname and not parsed.username
                 and not parsed.password and parsed.path in {"", "/"} and not parsed.query and not parsed.fragment
                 and not any(char.isspace() or ord(char) < 32 for char in url))
        port = parsed.port
        if not valid or port == 0 or not re.fullmatch(r"[A-Za-z0-9_-]{32,256}", token):
            raise ValueError
    except ValueError:
        raise admin.AdminError(503, "更新服務設定不完整或無效；請檢查部署環境的 URL 與共用權杖。") from None
    return parsed, port, token


def _public_status(payload):
    if (not isinstance(payload, dict) or not isinstance(payload.get("phase"), str)
            or payload["phase"] not in PHASES):
        raise ValueError("Invalid updater response")
    result = {"phase": payload["phase"], "can_update": payload.get("can_update") is True}
    for field in ("message", "current_version", "latest_version", "checked_at", "started_at", "finished_at", "operation_id"):
        value = payload.get(field)
        result[field] = value[:512] if isinstance(value, str) else None
    for field in ("current_image_id", "latest_image_id"):
        value = payload.get(field)
        result[field] = value if isinstance(value, str) and IMAGE_ID.fullmatch(value) else ""
    result["can_update"] = (result["can_update"] and result["phase"] in {"available", "rolled_back"}
                            and bool(result["latest_image_id"]) and bool(result["current_image_id"])
                            and result["latest_image_id"] != result["current_image_id"])
    return result


def _request(path, payload=None):
    parsed, port, token = _configuration()
    connection_type = http.client.HTTPSConnection if parsed.scheme == "https" else http.client.HTTPConnection
    connection = connection_type(parsed.hostname, port=port, timeout=5)
    try:
        body = None if payload is None else json.dumps(payload).encode("utf-8")
        headers = {"Authorization": "Bearer " + token, "Accept": "application/json"}
        if body is not None:
            headers["Content-Type"] = "application/json"
        connection.request("GET" if payload is None else "POST", path, body=body, headers=headers)
        response = connection.getresponse()
        if response.status == 409:
            raise admin.AdminError(409, "已有更新操作進行中，或檢查結果已變更；請重新整理狀態後再試。")
        if response.status not in {200, 202}:
            raise admin.AdminError(503, "更新服務拒絕要求；請確認服務狀態、共用權杖與目標容器設定。")
        if response.getheader("Content-Type", "").split(";", 1)[0].strip().lower() != "application/json":
            raise ValueError("Expected JSON")
        raw = response.read(MAX_RESPONSE_BYTES + 1)
        if len(raw) > MAX_RESPONSE_BYTES:
            raise ValueError("Oversized response")
        result = _public_status(json.loads(raw))
        return {**result, "configured": True, "reachable": True, "app_version": app_version(), "build_commit": build_commit()}
    except admin.AdminError:
        raise
    except (OSError, http.client.HTTPException, ValueError):
        raise admin.AdminError(503, "無法連線至更新服務或回應無效；請確認 Compose 的 updater 已啟動且位於相同私有網路。") from None
    finally:
        connection.close()


def status():
    try:
        return _request("/status")
    except admin.AdminError as error:
        return {"configured": bool(os.environ.get("VIDORA_UPDATER_URL", "").strip()), "reachable": False,
                "phase": "unavailable", "can_update": False, "message": str(error),
                "app_version": app_version(), "build_commit": build_commit()}


def request_operation(actor, operation, payload):
    if not isinstance(payload, dict):
        raise admin.AdminError(400, "更新要求必須是 JSON 物件。")
    if operation == "check":
        if payload:
            raise admin.AdminError(400, "檢查更新不接受額外參數。")
    elif operation == "install":
        if (set(payload) != {"confirm", "expected_image_id"} or payload.get("confirm") != "UPDATE"
                or not isinstance(payload.get("expected_image_id"), str)
                or not IMAGE_ID.fullmatch(payload["expected_image_id"])):
            raise admin.AdminError(400, "請先檢查更新，並明確確認要安裝的映像版本。")
    else:
        raise admin.AdminError(404, "找不到更新操作。")
    _configuration()
    # Record the request before the updater can stop this web container.
    admin.audit(actor, "update." + operation + ".requested", payload.get("expected_image_id", "latest"))
    return _request("/check" if operation == "check" else "/update", payload)
