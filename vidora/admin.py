"""Administrator accounts, provider configuration and redacted operational records."""
import base64
import csv
import hashlib
import io
import ipaddress
import json
import os
import re
import shutil
import socket
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
from datetime import datetime, timedelta, timezone

from . import access, store


class AdminError(ValueError):
    def __init__(self, status, message):
        super().__init__(message)
        self.status = status


def admin_emails():
    return access.emails("admin")


def is_admin(email):
    return bool(email and str(email).lower() in admin_emails())


def _available():
    if not store.DB_PATH.is_file():
        return False
    with store.connect() as db:
        return db.execute("SELECT 1 FROM sqlite_master WHERE name = 'admin_users'").fetchone() is not None


def account_allowed(email, environment_emails=()):
    if access.role(email):
        return True
    row = None
    if _available():
        with store.connect() as db:
            row = db.execute("SELECT enabled, source FROM admin_users WHERE email = ?", (email,)).fetchone()
    if row and not row["enabled"]:
        return False
    return email in environment_emails or bool(row and row["source"] == "database")


def sync_users():
    emails = access.staff_emails() | {
        value.strip().lower() for value in os.environ.get("VIDORA_AUTH_ALLOWED_EMAILS", "").split(",") if value.strip()
    }
    now = store._now()
    with store.connect() as db:
        db.executemany(
            "INSERT INTO admin_users(email, source, created_at, updated_at) VALUES (?, 'environment', ?, ?) "
            "ON CONFLICT(email) DO NOTHING", [(email, now, now) for email in emails],
        )


def record_login(email):
    sync_users()
    with store.connect() as db:
        db.execute("UPDATE admin_users SET last_login_at = ? WHERE email = ?", (store._now(), email))


def display_name(email):
    if not email or not _available():
        return ""
    with store.connect() as db:
        row = db.execute(
            "SELECT display_name FROM admin_users WHERE email = ?", (str(email).lower(),)
        ).fetchone()
    return row["display_name"] if row else ""


def _audit(db, actor, action, target, detail=""):
    db.execute(
        "INSERT INTO admin_audit(id, actor, action, target, detail, created_at) VALUES (?, ?, ?, ?, ?, ?)",
        (str(uuid.uuid4()), actor, action, str(target)[:320], store.redact(detail)[:2000], store._now()),
    )


def audit(actor, action, target, detail=""):
    with store.connect() as db:
        _audit(db, actor, action, target, detail)


def _text(value, label, maximum=160, required=True):
    if not isinstance(value, str) or any(ord(char) < 32 for char in value):
        raise AdminError(400, f"{label}格式不正確。")
    value = value.strip()
    if (required and not value) or len(value) > maximum:
        raise AdminError(400, f"{label}不可空白且最多 {maximum} 個字元。" if required else f"{label}最多 {maximum} 個字元。")
    return value


def _integer(value, label, minimum=0, maximum=1_000_000_000):
    if isinstance(value, bool) or not isinstance(value, int) or not minimum <= value <= maximum:
        raise AdminError(400, f"{label}必須是 {minimum}–{maximum} 的整數。")
    return value


def _boolean(value, label):
    if not isinstance(value, bool):
        raise AdminError(400, f"{label}必須是布林值。")
    return int(value)


def _page(query, maximum=100):
    try:
        limit = max(1, min(maximum, int(query.get("limit", "25"))))
        offset = max(0, int(query.get("offset", "0")))
    except (ValueError, TypeError):
        raise AdminError(400, "分頁參數不正確。") from None
    return limit, offset


def _list(db, select, source, clauses, args, query, order="created_at DESC, id DESC", maximum=100):
    limit, offset = _page(query, maximum)
    where = " WHERE " + " AND ".join(clauses) if clauses else ""
    total = db.execute(f"SELECT COUNT(*) FROM {source}{where}", args).fetchone()[0]
    rows = db.execute(
        f"SELECT {select} FROM {source}{where} ORDER BY {order} LIMIT ? OFFSET ?", (*args, limit, offset)
    ).fetchall()
    return {"items": [dict(row) for row in rows], "total": total, "limit": limit, "offset": offset}


def _like(value):
    return "%" + str(value)[:160].replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_") + "%"


def list_users(query):
    sync_users()
    clauses, args = [], []
    if query.get("q"):
        clauses.append("(u.email LIKE ? ESCAPE '\\' OR u.display_name LIKE ? ESCAPE '\\')")
        args.extend([_like(query["q"])] * 2)
    membership_filter = query.get("membership_role", "")
    if membership_filter not in {"", "admin", "user", "guest"}:
        raise AdminError(400, "產品會員身分篩選不正確。")
    if membership_filter:
        role_cases = []
        for deployment_role, product_role in (("admin", "admin"), ("operator", "user"), ("viewer", "user")):
            emails = sorted(access.emails(deployment_role))
            if emails:
                role_cases.append(
                    "WHEN lower(u.email) IN (" + ",".join("?" for _ in emails) + ") THEN '" + product_role + "'"
                )
                args.extend(emails)
        effective_role = "CASE " + " ".join(role_cases) + " ELSE u.membership_role END" if role_cases else "u.membership_role"
        clauses.append(effective_role + " = ?")
        args.append(membership_filter)
    enabled_filter = query.get("enabled", "")
    if enabled_filter not in {"", "0", "1"}:
        raise AdminError(400, "帳號狀態篩選不正確。")
    if enabled_filter:
        staff_emails = sorted(access.staff_emails())
        protected = (" OR lower(u.email) IN (" + ",".join("?" for _ in staff_emails) + ")") if staff_emails else ""
        if enabled_filter == "1":
            clauses.append("(u.enabled = 1" + protected + ")")
        else:
            clauses.append("u.enabled = 0" + (" AND lower(u.email) NOT IN (" + ",".join("?" for _ in staff_emails) + ")" if staff_emails else ""))
        args.extend(staff_emails)
    month = datetime.now(timezone.utc).strftime("%Y-%m")
    with store.connect() as db:
        result = _list(db,
            "u.*, (SELECT COUNT(*) FROM videos v WHERE v.owner = u.email) AS video_count, "
            "COALESCE((SELECT requests FROM ai_monthly_usage m WHERE m.owner = u.email AND m.month = '"
            + month + "'), 0) AS month_used",
            "admin_users u", clauses, args, query, order="u.created_at DESC, u.email")
    from . import membership
    for item in result["items"]:
        item["is_admin"] = is_admin(item["email"])
        item["admin_role"] = access.role(item["email"])
        item["membership_role"] = membership.role(item["email"])
        item["guest_effective_limit"] = membership.effective_guest_limit(item["email"])
        item["enabled"] = account_allowed(item["email"], {
            e.strip().lower() for e in os.environ.get("VIDORA_AUTH_ALLOWED_EMAILS", "").split(",")
        })
    return result


def _check_user_target(actor, email):
    if access.role(actor) == "operator" and access.role(email):
        raise AdminError(403, "營運角色只能管理一般使用者；部署角色由環境設定管理。")


def save_user(actor, payload, email=None):
    if any(name in payload for name in ("role", "admin_role", "is_admin", "capabilities")):
        raise AdminError(400, "管理角色只能由部署環境設定，不能透過 API 指定。")
    membership_fields = {"membership_role", "guest_quota_mode", "guest_monthly_limit"} & set(payload)
    full_admin = access.role(actor) == "admin"
    if membership_fields and not full_admin:
        raise AdminError(403, "只有完整管理員可以變更產品會員身分與訪客額度。")
    creating = email is None
    email = _text(payload.get("email", "") if creating else email, "電子郵件", 254).lower()
    if not re.fullmatch(r"[^\s@/]+@[^\s@/]+\.[^\s@/]+", email):
        raise AdminError(400, "電子郵件格式不正確。")
    _check_user_target(actor, email)
    sync_users()
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        old = db.execute("SELECT * FROM admin_users WHERE email = ?", (email,)).fetchone()
        if creating and old:
            raise AdminError(409, "此使用者已存在。")
        if not creating and not old:
            raise AdminError(404, "找不到使用者。")
        old = dict(old or {})
        name = _text(payload.get("display_name", old.get("display_name", "")), "顯示名稱", 120, False)
        enabled = _boolean(payload.get("enabled", bool(old.get("enabled", True))), "帳號狀態")
        limit = payload.get("monthly_limit", old.get("monthly_limit"))
        if limit is not None:
            limit = _integer(limit, "每月配額")
        member_role = payload.get("membership_role", old.get("membership_role", "user"))
        if member_role not in {"user", "guest"}:
            raise AdminError(400, "產品會員身分只能設定為使用者或登入訪客。")
        if access.role(email) and member_role == "guest":
            raise AdminError(409, "部署管理角色不可降級為登入訪客。")
        guest_mode = payload.get("guest_quota_mode", old.get("guest_quota_mode", "inherit"))
        guest_limit = payload.get("guest_monthly_limit", old.get("guest_monthly_limit"))
        if guest_mode not in {"inherit", "limited", "unlimited"}:
            raise AdminError(400, "登入訪客個人額度模式不正確。")
        if guest_mode == "limited":
            if guest_limit is None:
                raise AdminError(400, "自訂登入訪客額度必須提供每月整數上限。")
            guest_limit = _integer(guest_limit, "登入訪客每月額度")
        else:
            guest_limit = None
        if not enabled and access.role(email):
            raise AdminError(409, "管理角色由部署環境管理，不能在後台停用；請先移除環境角色授權。")
        now = store._now()
        db.execute(
            "INSERT INTO admin_users(email, display_name, enabled, monthly_limit, membership_role, "
            "guest_quota_mode, guest_monthly_limit, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) "
            "ON CONFLICT(email) DO UPDATE SET display_name = excluded.display_name, enabled = excluded.enabled, "
            "monthly_limit = excluded.monthly_limit, membership_role = excluded.membership_role, "
            "guest_quota_mode = excluded.guest_quota_mode, guest_monthly_limit = excluded.guest_monthly_limit, "
            "updated_at = excluded.updated_at",
            (email, name, enabled, limit, member_role, guest_mode, guest_limit, now, now),
        )
        if old.get("membership_role") != "guest" and member_role == "guest":
            _cancel_not_started_jobs(db, email, now)
        if not enabled:
            db.execute(
                "INSERT INTO revoked_accounts(email, revoked_before, revoked_at) VALUES (?, ?, ?) "
                "ON CONFLICT(email) DO UPDATE SET revoked_before = excluded.revoked_before, revoked_at = excluded.revoked_at",
                (email, int(time.time()), now),
            )
        _audit(db, actor, "user.create" if creating else "user.update", email,
               json.dumps({"enabled": bool(enabled), "monthly_limit": limit,
                           "membership_role": member_role, "guest_quota_mode": guest_mode,
                           "guest_monthly_limit": guest_limit}, ensure_ascii=False))
    return {"email": email, "display_name": name, "enabled": bool(enabled), "monthly_limit": limit,
            "membership_role": member_role, "guest_quota_mode": guest_mode,
            "guest_monthly_limit": guest_limit}


def _cancel_not_started_jobs(db, email, now):
    queued = db.execute(
        "SELECT j.id FROM processing_jobs j JOIN videos v ON v.id = j.video_id "
        "WHERE v.owner = ? AND j.status = 'queued'", (email,),
    ).fetchall()
    ids = [row[0] for row in queued]
    if ids:
        placeholders = ",".join("?" for _ in ids)
        db.execute(
            f"UPDATE processing_jobs SET status = 'cancelled', step = '會員權限已變更', error = '', "
            f"cancel_requested = 1, lease_owner = '', lease_expires_at = NULL, finished_at = ?, updated_at = ? "
            f"WHERE id IN ({placeholders}) AND status = 'queued'", (now, now, *ids),
        )
        db.executemany(
            "INSERT INTO job_events(job_id, level, stage, message, created_at) "
            "VALUES (?, 'warn', '會員權限', '工作尚未開始，因會員權限變更而取消。', ?)",
            [(job_id, now) for job_id in ids],
        )
    db.execute(
        "UPDATE processing_jobs SET membership_cancel_on_requeue = 1, updated_at = ? "
        "WHERE status = 'running' AND id IN (SELECT j.id FROM processing_jobs j "
        "JOIN videos v ON v.id = j.video_id WHERE v.owner = ?)", (now, email),
    )


def revoke_user(actor, email):
    _check_user_target(actor, email)
    with store.connect() as db:
        if not db.execute("SELECT 1 FROM admin_users WHERE email = ?", (email,)).fetchone():
            raise AdminError(404, "找不到使用者。")
        now = store._now()
        db.execute(
            "INSERT INTO revoked_accounts(email, revoked_before, revoked_at) VALUES (?, ?, ?) "
            "ON CONFLICT(email) DO UPDATE SET revoked_before = excluded.revoked_before, revoked_at = excluded.revoked_at",
            (email, int(time.time()), now),
        )
        _audit(db, actor, "user.revoke_sessions", email)
    return {"revoked": True}


def _cipher():
    raw = os.environ.get("VIDORA_KEY_ENCRYPTION_KEY", "").strip()
    try:
        key = base64.b64decode(raw + "=" * (-len(raw) % 4), altchars=b"-_", validate=True)
        if len(key) != 32:
            raise ValueError()
    except (ValueError, TypeError):
        raise AdminError(503, "請設定 VIDORA_KEY_ENCRYPTION_KEY：32 bytes 隨機值的 URL-safe Base64，並妥善備份。") from None
    try:
        from cryptography.hazmat.primitives.ciphers.aead import AESGCM
    except ImportError:
        raise AdminError(503, "伺服器尚未安裝金鑰加密依賴，請安裝 requirements.txt。") from None
    return AESGCM(key)


def _encrypt(secret, key_id):
    nonce = os.urandom(12)
    return base64.urlsafe_b64encode(nonce + _cipher().encrypt(nonce, secret.encode(), key_id.encode())).decode()


def _decrypt(ciphertext, key_id, label="AI 金鑰"):
    cipher = _cipher()
    try:
        packed = base64.urlsafe_b64decode(ciphertext)
        return cipher.decrypt(packed[:12], packed[12:], key_id.encode()).decode()
    except Exception:
        raise AdminError(503, f"無法解密 {label}，請確認 VIDORA_KEY_ENCRYPTION_KEY 與建立金鑰時相同。") from None


def _env_providers():
    from . import ai
    chat = ai.environment_chat_provider()
    speech = ai.environment_transcription_provider()
    return {"chat": chat, "transcription": speech}


def _key_value(key_id):
    if key_id.startswith("environment:"):
        provider = _env_providers().get(key_id.split(":", 1)[1], {})
        return provider.get("api_key", "")
    with store.connect() as db:
        row = db.execute("SELECT * FROM ai_keys WHERE id = ?", (key_id,)).fetchone()
    return _decrypt(row["ciphertext"], row["id"]) if row and row["enabled"] else ""


def credential_redactor():
    """Read credentials once for a failure report, without retaining a global cache."""
    secrets = {provider["api_key"] for provider in _env_providers().values() if provider["api_key"]}
    if _available():
        with store.connect() as db:
            rows = db.execute("SELECT id, ciphertext FROM ai_keys").fetchall()
        for row in rows:
            try:
                secrets.add(_decrypt(row["ciphertext"], row["id"]))
            except AdminError:
                continue
    secrets = sorted((secret for secret in secrets if secret), key=len, reverse=True)

    def redact(value):
        text = str(value if value is not None else "")
        for secret in secrets:
            text = text.replace(secret, "[已隱藏金鑰]")
        return store.redact(text)

    return redact


def _public_key(row):
    item = dict(row)
    item.pop("ciphertext", None)
    item.update(masked="••••••••", enabled=bool(item["enabled"]), source="database", read_only=False)
    return item


def list_keys(query):
    with store.connect() as db:
        rows = db.execute(
            "SELECT k.*, (SELECT COUNT(*) FROM ai_services s WHERE s.key_id = k.id) AS service_count "
            "FROM ai_keys k ORDER BY k.created_at DESC"
        ).fetchall()
        refs = {row[0]: row[1] for row in db.execute("SELECT key_id, COUNT(*) FROM ai_services GROUP BY key_id")}
    items = [_public_key(row) for row in rows]
    for kind, provider in _env_providers().items():
        key_id = f"environment:{kind}"
        items.append({"id": key_id, "name": "環境變數 / " + kind, "masked": "已設定" if provider["api_key"] else "未設定",
                      "fingerprint": "", "enabled": bool(provider["api_key"]), "source": "environment", "read_only": True,
                      "created_at": "", "updated_at": "", "last_used_at": None, "service_count": refs.get(key_id, 0)})
    return _slice(items, query)


def _slice(items, query):
    if query.get("q"):
        text = query["q"].lower()[:160]
        items = [item for item in items if text in str(item.get("name", "")).lower()]
    limit, offset = _page(query)
    return {"items": items[offset:offset + limit], "total": len(items), "limit": limit, "offset": offset}


def save_key(actor, payload, key_id=None):
    creating = key_id is None
    key_id = key_id or str(uuid.uuid4())
    if key_id.startswith("environment:"):
        raise AdminError(409, "環境變數金鑰只能在部署設定修改。")
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        old = db.execute("SELECT * FROM ai_keys WHERE id = ?", (key_id,)).fetchone()
        if not creating and old is None:
            raise AdminError(404, "找不到金鑰。")
        old = dict(old or {})
        name = _text(payload.get("name", old.get("name", "")), "金鑰名稱", 120)
        enabled = _boolean(payload.get("enabled", bool(old.get("enabled", True))), "金鑰狀態")
        secret = payload.get("secret", "")
        if not isinstance(secret, str):
            raise AdminError(400, "金鑰格式不正確。")
        secret = secret.strip()
        if secret:
            secret = _text(secret, "金鑰", 4096)
            ciphertext = _encrypt(secret, key_id)
            fingerprint = hashlib.sha256(secret.encode()).hexdigest()[:16]
        elif creating:
            raise AdminError(400, "請輸入新的 AI 金鑰。")
        else:
            ciphertext, fingerprint = old["ciphertext"], old["fingerprint"]
        now = store._now()
        db.execute(
            "INSERT INTO ai_keys(id, name, ciphertext, fingerprint, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?) "
            "ON CONFLICT(id) DO UPDATE SET name = excluded.name, ciphertext = excluded.ciphertext, "
            "fingerprint = excluded.fingerprint, enabled = excluded.enabled, updated_at = excluded.updated_at",
            (key_id, name, ciphertext, fingerprint, enabled, now, now),
        )
        _audit(db, actor, "key.create" if creating else "key.update", key_id,
               json.dumps({"enabled": bool(enabled), "rotated": bool(secret)}))
        row = db.execute("SELECT * FROM ai_keys WHERE id = ?", (key_id,)).fetchone()
    return _public_key(row)


def delete_key(actor, key_id):
    if key_id.startswith("environment:"):
        raise AdminError(409, "環境變數金鑰無法從後台刪除。")
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        if db.execute("SELECT 1 FROM ai_services WHERE key_id = ?", (key_id,)).fetchone():
            raise AdminError(409, "仍有 AI 服務使用此金鑰，請先修改服務綁定。")
        if not db.execute("DELETE FROM ai_keys WHERE id = ?", (key_id,)).rowcount:
            raise AdminError(404, "找不到金鑰。")
        _audit(db, actor, "key.delete", key_id)
    return {"deleted": True}


LOCAL_ENDPOINT_HOSTS = frozenset({"localhost", "host.docker.internal"})
LOCAL_ENDPOINT_SUFFIX = ".localhost"
_IPV6_LOOPBACK = ipaddress.ip_address("::1")
_HTTP_PRIVATE_IPV4_NETWORKS = tuple(ipaddress.ip_network(network) for network in (
    "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10",
))
_DNS_NAME_RE = re.compile(r"^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$")
_PORT_RE = re.compile(r"[0-9]+")


def _local_endpoint_host(host):
    """回報主機名稱是否為正規的本機端點（僅接受 loopback 與 Docker host gateway）。"""
    if not host or not host.isascii():
        return False
    host = host.lower()
    try:
        address = ipaddress.ip_address(host)
    except ValueError:
        address = None
    if address is not None:
        if address.version == 6:
            if address == _IPV6_LOOPBACK:
                return True
            mapped = getattr(address, "ipv4_mapped", None)
            return bool(mapped is not None and mapped.is_loopback)
        return address.is_loopback
    if not _DNS_NAME_RE.fullmatch(host) or len(host) > 253 or any(len(label) > 63 for label in host.split(".")):
        return False
    if host in LOCAL_ENDPOINT_HOSTS:
        return True
    return len(host) > len(LOCAL_ENDPOINT_SUFFIX) and host.endswith(LOCAL_ENDPOINT_SUFFIX)


def _private_endpoint_host(host):
    try:
        address = ipaddress.ip_address(host)
    except ValueError:
        return False
    if address.version == 6:
        address = address.ipv4_mapped
    return address is not None and address.version == 4 and any(
        address in network for network in _HTTP_PRIVATE_IPV4_NETWORKS
    )


def _split_endpoint_authority(authority):
    """把原始網址權限部分拆成 (主機, 埠)，格式不合法時回傳 None。"""
    if (not authority or "\\" in authority or "%" in authority or "@" in authority
            or re.search(r"[\s\x00-\x20\x7f]", authority)):
        return None
    port_text = ""
    if authority.startswith("["):
        end = authority.find("]")
        if end < 0:
            return None
        host = authority[1:end]
        remainder = authority[end + 1:]
        if remainder:
            if not remainder.startswith(":"):
                return None
            port_text = remainder[1:]
        try:
            if ipaddress.ip_address(host).version != 6:
                return None
        except ValueError:
            return None
    else:
        host, separator, port_text = authority.partition(":")
        if "[" in host or "]" in host or (separator and ":" in port_text):
            return None
    if not host:
        return None
    port = None
    if port_text:
        if not _PORT_RE.fullmatch(port_text):
            return None
        port = int(port_text)
        if not 1 <= port <= 65535:
            return None
    return host, port


def _base_url(value):
    value = _text(value, "API 網址", 1000).rstrip("/")
    try:
        parts = urllib.parse.urlsplit(value)
    except ValueError:
        raise AdminError(400, "API 網址格式不正確。")
    if (parts.username is not None or parts.password is not None or parts.query or parts.fragment
            or "?" in value or "#" in value):
        raise AdminError(400, "API 網址不可含帳密、查詢參數或片段，請勿將金鑰放入網址。")
    authority = _split_endpoint_authority(parts.netloc)
    if authority is None:
        raise AdminError(400, "API 網址格式不正確。")
    host, _port = authority
    if parts.scheme not in {"http", "https"}:
        raise AdminError(400, "API 網址僅支援 HTTPS。")
    if parts.scheme == "http" and not (_local_endpoint_host(host) or _private_endpoint_host(host)):
        raise AdminError(400, "API 網址僅支援 HTTPS；HTTP 僅限本機端點或私有 IPv4 位址（10/8、172.16/12、192.168/16、100.64/10）。")
    return value


def _service_key_exists(db, key_id):
    if key_id in {"environment:chat", "environment:transcription"}:
        return
    if not db.execute("SELECT 1 FROM ai_keys WHERE id = ?", (key_id,)).fetchone():
        raise AdminError(400, "請選擇存在的 AI 金鑰。")


def list_services(query):
    with store.connect() as db:
        rows = db.execute("SELECT * FROM ai_services ORDER BY kind, is_default DESC, created_at DESC").fetchall()
        keys = {}
        for row in db.execute("SELECT id, enabled, ciphertext FROM ai_keys"):
            try:
                keys[row["id"]] = bool(row["enabled"] and _decrypt(row["ciphertext"], row["id"]))
            except AdminError:
                keys[row["id"]] = False
    providers = _env_providers()
    items = []
    kinds = {row["kind"] for row in rows}
    for row in rows:
        item = dict(row)
        key_id = item["key_id"]
        available = bool(providers.get(key_id.split(":", 1)[-1], {}).get("api_key")) if key_id.startswith("environment:") else keys.get(key_id, False)
        item.update(source="database", read_only=False, enabled=bool(item["enabled"]), is_default=bool(item["is_default"]),
                    key_available=available, effective=bool(item["is_default"] and item["enabled"] and available))
        items.append(item)
    for kind, provider in providers.items():
        items.append({"id": "env-" + kind, "name": "環境預設 / " + kind, "kind": kind,
                      "base_url": _safe_endpoint(provider["base_url"]), "model": provider["model"],
                      "protocol": provider.get("protocol", "auto"),
                      "key_id": "environment:" + kind, "enabled": bool(provider["api_key"]), "is_default": kind not in kinds,
                      "source": "environment", "read_only": True, "key_available": bool(provider["api_key"]),
                      "effective": kind not in kinds and bool(provider["api_key"])})
    return _slice(items, query)


def _safe_endpoint(value):
    try:
        parts = urllib.parse.urlsplit(value)
        host = parts.hostname or ""
        if ":" in host:
            host = f"[{host}]"
        if parts.port:
            host += f":{parts.port}"
        return urllib.parse.urlunsplit((parts.scheme, host, parts.path, "", ""))
    except ValueError:
        return "設定格式錯誤"


def save_service(actor, payload, service_id=None):
    creating = service_id is None
    service_id = service_id or str(uuid.uuid4())
    if service_id.startswith("env-"):
        raise AdminError(409, "請新增自訂服務覆蓋環境預設，環境變數只能在部署設定修改。")
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        old = db.execute("SELECT * FROM ai_services WHERE id = ?", (service_id,)).fetchone()
        if not creating and old is None:
            raise AdminError(404, "找不到 AI 服務。")
        old = dict(old or {})
        kind = payload.get("kind", old.get("kind", "chat"))
        if kind not in {"chat", "transcription"}:
            raise AdminError(400, "服務類型只支援 chat 或 transcription。")
        if old and old["kind"] != kind:
            raise AdminError(400, "既有服務不可更改類型，請新增服務。")
        name = _text(payload.get("name", old.get("name", "")), "服務名稱", 120)
        base_url = _base_url(payload.get("base_url", old.get("base_url", "")))
        model = _text(payload.get("model", old.get("model", "")), "模型名稱", 160)
        key_id = _text(payload.get("key_id", old.get("key_id", "")), "綁定金鑰", 100)
        _service_key_exists(db, key_id)
        from . import ai
        protocol = payload.get("protocol", old.get("protocol", "auto"))
        if not isinstance(protocol, str) or protocol not in ai.PROTOCOLS:
            raise AdminError(400, "API 格式不正確。")
        enabled = _boolean(payload.get("enabled", bool(old.get("enabled", True))), "服務狀態")
        has_default = db.execute("SELECT 1 FROM ai_services WHERE kind = ? AND is_default = 1", (kind,)).fetchone()
        default = _boolean(payload.get("is_default", bool(old.get("is_default", not has_default))), "預設服務")
        if default:
            db.execute("UPDATE ai_services SET is_default = 0 WHERE kind = ?", (kind,))
        now = store._now()
        db.execute(
            "INSERT INTO ai_services(id, name, kind, base_url, model, protocol, key_id, enabled, is_default, created_at, updated_at) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET name = excluded.name, "
            "base_url = excluded.base_url, model = excluded.model, protocol = excluded.protocol, key_id = excluded.key_id, "
            "enabled = excluded.enabled, is_default = excluded.is_default, updated_at = excluded.updated_at",
            (service_id, name, kind, base_url, model, protocol, key_id, enabled, default, now, now),
        )
        _audit(db, actor, "service.create" if creating else "service.update", service_id,
               json.dumps({"kind": kind, "protocol": protocol, "enabled": bool(enabled),
                           "is_default": bool(default), "key_id": key_id}))
    return {"id": service_id, "name": name, "kind": kind}


def delete_service(actor, service_id):
    if service_id.startswith("env-"):
        raise AdminError(409, "環境預設服務無法刪除。")
    with store.connect() as db:
        if not db.execute("DELETE FROM ai_services WHERE id = ?", (service_id,)).rowcount:
            raise AdminError(404, "找不到 AI 服務。")
        _audit(db, actor, "service.delete", service_id)
    return {"deleted": True}


def managed_provider(kind):
    if not _available():
        return None
    with store.connect() as db:
        row = db.execute("SELECT * FROM ai_services WHERE kind = ? ORDER BY is_default DESC, created_at DESC LIMIT 1", (kind,)).fetchone()
    if row is None:
        return None
    key = _key_value(row["key_id"]) if row["enabled"] and row["is_default"] else ""
    return {"base_url": row["base_url"], "model": row["model"], "api_key": key, "protocol": row["protocol"],
            "model_is_explicit": True, "service_id": row["id"], "service_name": row["name"], "key_id": row["key_id"]}


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def _models_endpoint(base_url, protocol, key):
    from . import ai
    if ai.resolve_protocol(base_url, protocol) == "gemini":
        return ai._gemini_roots(base_url)["api"] + "/models", {"x-goog-api-key": key}
    return (ai.reachable_url(ai._openai_base_url(base_url, protocol) + "/models"),
            {"Authorization": "Bearer " + key})


def _provider_failure_detail(error, base_url, protocol):
    from . import ai
    detail = ""
    if isinstance(error, urllib.error.HTTPError):
        detail = f"（供應商回應 {error.code}）"
        if error.code in (401, 403):
            detail += ai.AUTH_FAILURE_HINT
        elif error.code == 400 and ai.resolve_protocol(base_url, protocol) == "gemini":
            detail += "；若使用 Google Gemini，請確認金鑰是 Gemini API 金鑰，而非其他供應商的金鑰"
        error.close()
    elif isinstance(error, urllib.error.URLError) and isinstance(error.reason, socket.gaierror):
        detail = "（無法解析供應商主機名稱）"
    elif isinstance(error, urllib.error.URLError) and isinstance(error.reason, ConnectionRefusedError):
        detail = "（連線被拒絕）"
    return detail


def _transcription_test_provider(service_id):
    if service_id.startswith("env-"):
        kind = service_id[4:]
        if kind != "transcription":
            raise AdminError(400, "只能對語音轉錄服務執行轉錄測試。")
        provider = _env_providers().get(kind)
        if provider is None:
            raise AdminError(404, "找不到 AI 服務。")
        provider = dict(provider)
        provider.update(service_id=service_id, service_name="環境預設 / transcription",
                        key_id="environment:transcription")
    else:
        with store.connect() as db:
            row = db.execute("SELECT * FROM ai_services WHERE id = ?", (service_id,)).fetchone()
        if row is None:
            raise AdminError(404, "找不到 AI 服務。")
        if row["kind"] != "transcription":
            raise AdminError(400, "只能對語音轉錄服務執行轉錄測試。")
        provider = {key: row[key] for key in ("base_url", "model", "protocol", "key_id", "name")}
        provider["api_key"] = _key_value(row["key_id"])
        provider.update(service_id=service_id, service_name=row["name"], model_is_explicit=True)
    if not provider.get("api_key"):
        raise AdminError(409, "此服務尚無可用金鑰。")
    return provider


def _transcription_test_error(error):
    from . import ai
    message = str(error)
    if isinstance(error, RuntimeError) and "供應商回應內容未保存。" in message:
        if "AI 服務回應 404" in message:
            return message + " 請確認所選 API 格式、端點與轉錄模型支援此請求。"
        return message
    if isinstance(error, RuntimeError) and message.startswith((
        "Gemini 轉錄服務沒有收到音訊", "Gemini 轉錄服務沒有回傳文字", ai.MISSING_AUDIO_HINT,
    )):
        return message
    if isinstance(error, RuntimeError) and message.startswith("無法連線 Gemini Live 轉錄"):
        return "無法連線至 Gemini Live 轉錄服務；請檢查服務網址、金鑰與網路 WebSocket 連線。"
    if isinstance(error, RuntimeError) and message.startswith("Gemini Live 轉錄"):
        return message
    if isinstance(error, RuntimeError) and message.startswith("無法連線至 AI 服務："):
        return "無法連線至轉錄服務；請檢查服務網址與伺服器網路設定。"
    return "轉錄測試失敗；未保存音訊或供應商回應內容。請確認模型、端點與音訊格式。"


def test_transcription(actor, service_id, audio_path):
    from . import ai, usage
    provider = _transcription_test_provider(service_id)
    start = time.monotonic()
    try:
        with usage.context(actor, operation="管理員轉錄模型測試"):
            transcription = ai.transcribe_audio(audio_path, provider=provider)
    except AdminError as error:
        audit(actor, "service.transcription_test_failed", service_id, f"status={error.status}")
        raise
    except Exception as error:
        audit(actor, "service.transcription_test_failed", service_id)
        raise AdminError(502, _transcription_test_error(error)) from None
    elapsed = int((time.monotonic() - start) * 1000)
    text = transcription.get("text", "") if isinstance(transcription, dict) else ""
    character_count = len(text.strip()) if isinstance(text, str) else 0
    segments = transcription.get("segments", []) if isinstance(transcription, dict) else []
    segment_count = len(segments) if isinstance(segments, (list, tuple)) else 0
    if not character_count and not segment_count:
        audit(actor, "service.transcription_test_failed", service_id)
        raise AdminError(502, "轉錄模型未回傳可用文字；未保存音訊或供應商回應內容。")
    audit(actor, "service.transcription_test", service_id,
          f"characters={character_count} segments={segment_count}")
    return {
        "ok": True,
        "message": "實際轉錄推論成功；音訊與逐字稿均未保存。",
        "latency_ms": elapsed,
        "character_count": character_count,
        "segment_count": segment_count,
    }


TEST_COMPLETION_PROMPT = "SAY HI"
TEST_COMPLETION_REPLY_LIMIT = 500


def _chat_test_provider(service_id, base_url, model, protocol, key, name, key_id):
    from . import ai
    return {
        "api_key": key,
        "base_url": ai._openai_base_url(base_url, protocol),
        "model": model,
        "protocol": protocol,
        "service_id": service_id,
        "service_name": name,
        "key_id": key_id,
    }


def _chat_test_error(error):
    message = str(error)
    if isinstance(error, RuntimeError) and message.startswith(
        ("AI 服務回應", "無法連線至 AI 服務", "AI 服務在 ")
    ):
        return "測試推論失敗：" + message
    return "測試推論失敗；未保存提示詞或供應商回應內容。請確認模型、端點與 API 格式。"


def _test_chat_completion(actor, service_id, provider):
    from . import ai, usage
    try:
        with usage.context(actor, operation="管理員對話模型測試"):
            reply = ai.complete([{"role": "user", "content": TEST_COMPLETION_PROMPT}], provider=provider)
    except AdminError:
        raise
    except Exception as error:
        audit(actor, "service.test_failed", service_id, "stage=inference")
        raise AdminError(502, _chat_test_error(error)) from None
    text = reply.strip() if isinstance(reply, str) else ""
    if not text:
        audit(actor, "service.test_failed", service_id, "stage=inference")
        raise AdminError(502, "測試推論未取得模型回覆；未保存提示詞或供應商回應內容。")
    return text[:TEST_COMPLETION_REPLY_LIMIT]


def test_service(actor, service_id):
    if service_id.startswith("env-"):
        kind = service_id[4:]
        provider = _env_providers().get(kind)
        if provider is None:
            raise AdminError(404, "找不到 AI 服務。")
        base_url, key = _base_url(provider["base_url"]), provider["api_key"]
        protocol = provider.get("protocol", "auto")
        model, name, key_id = provider["model"], f"環境預設 / {kind}", f"environment:{kind}"
    else:
        with store.connect() as db:
            row = db.execute("SELECT * FROM ai_services WHERE id = ?", (service_id,)).fetchone()
        if row is None:
            raise AdminError(404, "找不到 AI 服務。")
        kind, base_url, protocol = row["kind"], row["base_url"], row["protocol"]
        key, model, name, key_id = _key_value(row["key_id"]), row["model"], row["name"], row["key_id"]
    if not key:
        raise AdminError(409, "此服務尚無可用金鑰。")
    url, headers = _models_endpoint(base_url, protocol, key)
    request = urllib.request.Request(url, headers=headers)
    start = time.monotonic()
    try:
        with urllib.request.build_opener(_NoRedirect).open(request, timeout=15) as response:
            if response.status != 200:
                raise AdminError(502, "供應商未通過模型清單連線檢查。")
            if len(response.read(1_048_577)) > 1_048_576:
                raise AdminError(502, "供應商模型清單回應過大。")
    except AdminError:
        raise
    except (urllib.error.URLError, OSError, ValueError) as error:
        detail = _provider_failure_detail(error, base_url, protocol)
        audit(actor, "service.test_failed", service_id)
        raise AdminError(502, f"無法讀取供應商模型清單{detail}，請檢查網址、金鑰與伺服器網路；未送出推論請求。") from None
    if kind != "chat":
        elapsed = int((time.monotonic() - start) * 1000)
        audit(actor, "service.test", service_id)
        return {"ok": True, "message": "模型清單連線成功；轉錄推論請使用「測試轉錄」。", "latency_ms": elapsed}
    provider = _chat_test_provider(service_id, base_url, model, protocol, key, name, key_id)
    reply = _test_chat_completion(actor, service_id, provider)
    elapsed = int((time.monotonic() - start) * 1000)
    audit(actor, "service.test", service_id, f"reply_chars={len(reply)}")
    return {
        "ok": True,
        "message": f"模型清單連線成功；已送出 {TEST_COMPLETION_PROMPT} 測試推論並取得回覆。",
        "latency_ms": elapsed,
        "reply": reply,
    }


MODEL_LIST_LIMIT = 500
SERVICE_MODEL_KINDS = frozenset({"chat", "transcription"})
_MODEL_SEPARATOR = re.compile(r"[^a-z0-9]+")
_MODEL_CHAT_FAMILIES = (
    "gpt", "chatgpt", "gemini", "gemma", "learnlm", "claude", "command", "aya", "llama",
    "mistral", "mixtral", "ministral", "magistral", "pixtral", "codestral", "devstral",
    "qwen", "deepseek", "grok", "sonar", "phi", "yi", "glm", "chatglm", "minimax", "kimi",
    "moonshot", "ernie", "doubao", "spark", "hunyuan", "baichuan", "internlm", "jamba",
    "dbrx", "nemotron", "mercury", "granite", "olmo", "solar", "hermes", "wizardlm",
    "vicuna", "zephyr", "openchat", "falcon", "mpt", "rwkv", "nova", "titan", "llava",
    "internvl", "qwq", "minicpm",
)
_MODEL_CHAT_TOKENS = frozenset({
    "chat", "instruct", "reasoner", "thinking", "coder", "codex", "vision", "vl", "omni",
    "audio", "assistant",
})
_MODEL_TRANSCRIPTION_PREFIXES = (
    "whisper", "transcribe", "transcription", "asr", "stt", "paraformer", "sensevoice",
    "funasr", "wav2vec", "chirp", "scribe", "recognition", "voxtral",
)
_MODEL_UNSUPPORTED_PREFIXES = (
    "embed", "bge", "gte", "voyage", "moderation", "guard", "shield", "safety", "rerank",
    "ocr", "tts", "eleven", "chatterbox", "cosyvoice", "orpheus", "kokoro", "zonos",
    "vibevoice", "sonic", "image", "imagen", "imgen", "dall", "flux", "sdxl", "seedream",
    "seededit", "recraft", "ideogram", "kolors", "midjourney", "wanx", "video", "veo",
    "sora", "kling", "seedance", "runway", "hailuo", "pika", "realtime", "live", "bidi",
)
_MODEL_UNSUPPORTED_PHRASES = (
    "nano-banana", "gemini-omni", "native-audio", "native_audio", "text-to-speech",
    "text_to_speech", "deep-research", "computer-use", "stable-diffusion",
)
_MODEL_O_PATTERN = re.compile(r"^o[1-9]\d*$")
_MODEL_UNSUPPORTED_METHODS = frozenset({"embedcontent", "predict", "predictlongrunning", "bidigeneratecontent"})


def _model_role(identifier, methods=()):
    """Classify a model as ``chat``, ``transcription``, ``other`` or ``unsupported``.

    Only names and provider metadata are used, so an unfamiliar model stays in
    ``other`` and the administrator decides instead of the picker guessing.
    """
    value = str(identifier or "").casefold()
    tokens = [token for token in _MODEL_SEPARATOR.split(value) if token]
    method_set = {str(method).casefold() for method in methods if isinstance(method, str)}
    # A speech-to-text name wins over the transport: Gemini 3.5 Transcribe has a
    # unary ``gemini-3.5-transcribe`` and a streaming ``-live`` variant, and both
    # belong under transcription even though the live one advertises
    # ``bidiGenerateContent``.
    if any(token.startswith(prefix) for token in tokens for prefix in _MODEL_TRANSCRIPTION_PREFIXES):
        return "transcription"
    if (method_set & _MODEL_UNSUPPORTED_METHODS
            or any(token.startswith(prefix) for token in tokens for prefix in ("realtime", "live", "bidi"))):
        return "unsupported"
    if ("speech" in tokens and tokens.index("speech") + 1 < len(tokens)
            and tokens[tokens.index("speech") + 1].isdigit()):
        return "unsupported"
    if (any(token.startswith(prefix) for token in tokens for prefix in _MODEL_UNSUPPORTED_PREFIXES)
            or any(phrase in value for phrase in _MODEL_UNSUPPORTED_PHRASES)):
        return "unsupported"
    if (any(token.startswith(family) for token in tokens for family in _MODEL_CHAT_FAMILIES)
            or any(_MODEL_O_PATTERN.fullmatch(token) for token in tokens)
            or set(tokens) & _MODEL_CHAT_TOKENS):
        return "chat"
    if "generatecontent" in method_set:
        return "chat"
    return "other"


def _parse_models(payload, wire_protocol):
    if isinstance(payload, list):
        candidates = payload
    elif isinstance(payload, dict):
        candidates = payload.get("data")
        if not isinstance(candidates, list):
            candidates = payload.get("models")
    else:
        candidates = None
    if not isinstance(candidates, list):
        raise AdminError(502, "供應商模型清單格式無法解析。")
    models = {}
    for item in candidates:
        identifier = label = ""
        methods = []
        if isinstance(item, str):
            identifier = item
        elif isinstance(item, dict):
            if wire_protocol == "gemini":
                identifier = item.get("name") or item.get("id") or ""
                label = item.get("displayName") or item.get("display_name") or ""
            else:
                identifier = item.get("id") or item.get("name") or item.get("model") or ""
                label = item.get("display_name") or item.get("displayName") or ""
            raw_methods = item.get("supportedGenerationMethods") or item.get("methods")
            if isinstance(raw_methods, list):
                methods = [value.strip()[:40] for value in raw_methods
                           if isinstance(value, str) and value.strip()][:16]
        if not isinstance(identifier, str):
            continue
        identifier = identifier.strip()
        if wire_protocol == "gemini" and identifier.startswith("models/"):
            identifier = identifier[len("models/"):]
        if (not identifier or len(identifier) > 160
                or any(ord(char) < 32 for char in identifier)):
            continue
        label = label.strip() if isinstance(label, str) else ""
        if not label or len(label) > 200 or any(ord(char) < 32 for char in label):
            label = identifier
        models.setdefault(identifier, {"id": identifier, "label": label, "methods": methods,
                                       "role": _model_role(identifier, methods)})
    return sorted(models.values(), key=lambda model: (model["label"].casefold(), model["id"].casefold()))


def _public_model(model):
    return {"id": model["id"], "label": model["label"], "methods": model["methods"]}


def list_models(actor, payload):
    """Read a provider's model catalogue using a saved or one-off key.

    ``kind`` selects the service the catalogue is for, so a chat service never
    offers speech-to-text models and a transcription service never offers chat
    models. Unknown models stay selectable under ``other``.
    """
    from . import ai
    base_url = _base_url(payload.get("base_url", ""))
    protocol = payload.get("protocol", "auto")
    if not isinstance(protocol, str) or protocol not in ai.PROTOCOLS:
        raise AdminError(400, "API 格式不正確。")
    kind = payload.get("kind")
    if not isinstance(kind, str) or kind not in SERVICE_MODEL_KINDS:
        raise AdminError(400, "服務類型只支援 chat 或 transcription。")
    secret = payload.get("secret")
    if secret is not None and not isinstance(secret, str):
        raise AdminError(400, "金鑰格式不正確。")
    secret = (secret or "").strip()
    if secret:
        key = _text(secret, "金鑰", 4096)
        target = _safe_endpoint(base_url)
    else:
        key_id = _text(payload.get("key_id", ""), "綁定金鑰", 100, required=False)
        if not key_id:
            raise AdminError(400, "請選擇 AI 金鑰，或輸入臨時 API Key 以讀取模型清單。")
        with store.connect() as db:
            _service_key_exists(db, key_id)
        key = _key_value(key_id)
        target = key_id
    if not key:
        raise AdminError(409, "此服務尚無可用金鑰。")
    wire_protocol = ai.resolve_protocol(base_url, protocol)
    url, headers = _models_endpoint(base_url, protocol, key)
    request = urllib.request.Request(url, headers=headers)
    start = time.monotonic()
    try:
        with urllib.request.build_opener(_NoRedirect).open(request, timeout=15) as response:
            if response.status != 200:
                raise AdminError(502, "供應商未通過模型清單連線檢查。")
            body = response.read(1_048_577)
            if len(body) > 1_048_576:
                raise AdminError(502, "供應商模型清單回應過大。")
        try:
            data = json.loads(body.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError):
            raise AdminError(502, "供應商模型清單格式無法解析。") from None
        models = _parse_models(data, wire_protocol)
    except AdminError:
        audit(actor, "service.models_failed", target)
        raise
    except (urllib.error.URLError, OSError, ValueError) as error:
        detail = _provider_failure_detail(error, base_url, protocol)
        audit(actor, "service.models_failed", target)
        raise AdminError(502, f"無法讀取供應商模型清單{detail}，請檢查網址、金鑰與伺服器網路。") from None
    elapsed = int((time.monotonic() - start) * 1000)
    recommended = [model for model in models if model["role"] == kind]
    other = [model for model in models if model["role"] == "other"]
    filtered = len(models) - len(recommended) - len(other)
    truncated = len(recommended) + len(other) > MODEL_LIST_LIMIT
    audit(actor, "service.models", target, json.dumps({
        "kind": kind, "count": len(recommended), "other": len(other), "filtered": filtered,
        "protocol": wire_protocol, "temporary_key": bool(secret),
    }))
    displayed = recommended[:MODEL_LIST_LIMIT]
    remaining = MODEL_LIST_LIMIT - len(displayed)
    return {"kind": kind, "models": [_public_model(model) for model in displayed],
            "other": [_public_model(model) for model in other[:max(remaining, 0)]],
            "total": len(recommended), "other_total": len(other), "filtered": filtered,
            "truncated": truncated, "latency_ms": elapsed}


def record_error(source, message, owner="", operation="", service_id="", job_id="", video_id="", db=None):
    values = (str(uuid.uuid4()), str(owner)[:254], source, str(operation)[:200], service_id, job_id, video_id,
              store.redact(message)[:2000], store._now())
    sql = "INSERT INTO service_errors(id, owner, source, operation, service_id, job_id, video_id, message, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)"
    if db is not None:
        db.execute(sql, values)
    else:
        with store.connect() as connection:
            connection.execute(sql, values)
    return values[0]


def _filters(kind, query):
    columns = {
        "usage": {"owner", "kind", "status"}, "errors": {"owner", "source"}, "audit": set(),
        "jobs": {"owner", "status"},
    }[kind]
    clauses, args = [], []
    prefix = "j." if kind == "jobs" else ""
    for name in sorted(columns):
        if query.get(name):
            clauses.append(f"{prefix}{name} = ?")
            args.append(str(query[name])[:254])
    if kind == "errors" and query.get("resolved", "") != "":
        if query["resolved"] not in {"0", "1", "true", "false"}:
            raise AdminError(400, "錯誤處理狀態不正確。")
        clauses.append("resolved = ?")
        args.append(int(query["resolved"] in {"1", "true"}))
    dates = {}
    for name, comparator in (("from", ">="), ("to", "<")):
        if query.get(name):
            value = str(query[name])
            try:
                if not re.fullmatch(r"\d{4}-\d{2}-\d{2}", value):
                    raise ValueError()
                stamp = datetime.strptime(value, "%Y-%m-%d").replace(tzinfo=timezone.utc)
                dates[name] = stamp
                if name == "to":
                    stamp += timedelta(days=1)
            except (ValueError, OverflowError):
                raise AdminError(400, "日期請使用 YYYY-MM-DD（UTC）。") from None
            clauses.append(f"{prefix}created_at {comparator} ?")
            args.append(stamp.isoformat())
    if dates.get("from") and dates.get("to") and dates["from"] > dates["to"]:
        raise AdminError(400, "開始日期不可晚於結束日期。")
    if kind == "usage" and "video_id" in query:
        value = str(query.get("video_id") or "")
        if len(value) > 64:
            raise AdminError(400, "影片 ID 不正確。")
        clauses.append("video_id = ?")
        args.append("" if value == USAGE_NO_VIDEO else value)
    if query.get("q"):
        fields = {
            "usage": ["owner", "model", "operation", "service_name", "id", "video_id"],
            "errors": ["message", "operation", "owner", "id"],
            "audit": ["actor", "action", "target", "detail"],
            "jobs": ["j.owner", "j.id", "v.title", "j.kind"],
        }[kind]
        clauses.append("(" + " OR ".join(f"{field} LIKE ? ESCAPE '\\'" for field in fields) + ")")
        args.extend([_like(query["q"])] * len(fields))
    return clauses, args


LOG_TABLES = {"usage": "ai_usage", "errors": "service_errors", "audit": "admin_audit"}
USAGE_GROUP_VIDEO = "video"
# Usage rows without a video keep an empty video_id; a query string cannot carry an
# empty value, so the client sends this sentinel and the filter maps it back to ''.
USAGE_NO_VIDEO = "__none__"
JOB_COLUMNS = "j.id, j.video_id, j.owner, v.title AS video_title, j.kind, j.status, j.step, j.progress, j.attempt, j.error, j.created_at, j.updated_at"


def usage_groups(query):
    clauses, args = _filters("usage", query)
    where = " WHERE " + " AND ".join(clauses) if clauses else ""
    limit, offset = _page(query)
    with store.connect() as db:
        groups = db.execute(
            f"SELECT COUNT(DISTINCT video_id) FROM ai_usage{where}", args).fetchone()[0]
        events = db.execute(f"SELECT COUNT(*) FROM ai_usage{where}", args).fetchone()[0]
        rows = db.execute(
            "SELECT video_id, COUNT(*) AS events, "
            "SUM(status = 'success') AS successes, SUM(status = 'error') AS errors, "
            "MIN(created_at) AS first_at, MAX(created_at) AS last_at, "
            "(SELECT title FROM videos WHERE videos.id = ai_usage.video_id) AS video_title "
            f"FROM ai_usage{where} GROUP BY video_id "
            "ORDER BY last_at DESC, video_id DESC LIMIT ? OFFSET ?",
            (*args, limit, offset)).fetchall()
    return {"items": [dict(row) for row in rows], "total": groups, "events": events,
            "limit": limit, "offset": offset, "grouped_by": USAGE_GROUP_VIDEO}


def list_records(kind, query, maximum=100):
    if kind == "usage" and "group" in query:
        if query["group"] != USAGE_GROUP_VIDEO:
            raise AdminError(400, "分組方式不正確。")
        return usage_groups(query)
    clauses, args = _filters(kind, query)
    with store.connect() as db:
        if kind == "jobs":
            result = _list(db, JOB_COLUMNS, "processing_jobs j JOIN videos v ON v.id = j.video_id", clauses, args,
                           query, "j.created_at DESC, j.id DESC", maximum)
        else:
            result = _list(db, "*", LOG_TABLES[kind], clauses, args, query, maximum=maximum)
    for item in result["items"]:
        for field in ("message", "error", "detail"):
            if field in item:
                item[field] = store.redact(item[field])
    return result


def resolve_error(actor, error_id, resolved):
    resolved = _boolean(resolved, "處理狀態")
    with store.connect() as db:
        if not db.execute("UPDATE service_errors SET resolved = ? WHERE id = ?", (resolved, error_id)).rowcount:
            raise AdminError(404, "找不到錯誤紀錄。")
        _audit(db, actor, "error.resolve" if resolved else "error.reopen", error_id)
    return {"resolved": bool(resolved)}


def job_logs(job_id, query):
    limit, offset = _page(query)
    try:
        after = max(0, int(query.get("after", 0)))
    except (ValueError, TypeError):
        raise AdminError(400, "日誌游標不正確。") from None
    with store.connect() as db:
        if not db.execute("SELECT 1 FROM processing_jobs WHERE id = ?", (job_id,)).fetchone():
            raise AdminError(404, "找不到工作。")
        result = _list(db, "id, level, stage, message, created_at", "job_events",
                       ["job_id = ?", "id > ?"], [job_id, after], {"limit": limit, "offset": offset}, "id ASC")
    redact = credential_redactor()
    for row in result["items"]:
        row["message"] = redact(row["message"])
    return result


def retention():
    with store.connect() as db:
        row = dict(db.execute("SELECT usage_days, error_days, audit_days, last_cleanup_at FROM admin_settings WHERE id = 1").fetchone())
    return {**row, "minimum_audit_days": 30}


def save_retention(actor, payload):
    old = retention()
    values = [_integer(payload.get(name, old[name]), name, 30 if name == "audit_days" else 7, 3650)
              for name in ("usage_days", "error_days", "audit_days")]
    with store.connect() as db:
        db.execute("UPDATE admin_settings SET usage_days = ?, error_days = ?, audit_days = ? WHERE id = 1", values)
        _audit(db, actor, "retention.update", "settings", json.dumps(dict(zip(("usage_days", "error_days", "audit_days"), values))))
    return retention()


def transcription_retry_settings():
    with store.connect() as db:
        row = db.execute(
            "SELECT transcription_retry_count, transcription_retry_delay_seconds "
            "FROM admin_settings WHERE id = 1"
        ).fetchone()
    return dict(row)


def save_transcription_retry_settings(actor, payload):
    if not isinstance(payload, dict) or set(payload) != {"transcription_retry_count", "transcription_retry_delay_seconds"}:
        raise AdminError(400, "轉錄重試設定欄位不正確。")
    retry_count = _integer(payload["transcription_retry_count"], "失敗重試次數", 0, 10)
    delay_seconds = _integer(payload["transcription_retry_delay_seconds"], "重試等待秒數", 1, 3600)
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        db.execute(
            "UPDATE admin_settings SET transcription_retry_count = ?, "
            "transcription_retry_delay_seconds = ? WHERE id = 1",
            (retry_count, delay_seconds),
        )
        _audit(db, actor, "transcription_retries.update", "settings",
               json.dumps({"retry_count": retry_count, "delay_seconds": delay_seconds}))
    return transcription_retry_settings()


def cleanup(actor="system", force=True):
    now = datetime.now(timezone.utc)
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        policy = dict(db.execute("SELECT * FROM admin_settings WHERE id = 1").fetchone())
        if not force and policy["last_cleanup_at"] and policy["last_cleanup_at"] > (now - timedelta(hours=24)).isoformat():
            return {"deleted": {"usage": 0, "errors": 0, "audit": 0}, "skipped": True}
        deleted = {}
        for kind, column in (("usage", "usage_days"), ("errors", "error_days"), ("audit", "audit_days")):
            cutoff = (now - timedelta(days=policy[column])).isoformat()
            # Incomplete calls expire too, without guessing their remote outcome.
            # Separate monthly counters are never pruned.
            deleted[kind] = db.execute(f"DELETE FROM {LOG_TABLES[kind]} WHERE created_at < ?", (cutoff,)).rowcount
        db.execute("UPDATE admin_settings SET last_cleanup_at = ? WHERE id = 1", (now.isoformat(),))
        _audit(db, actor, "retention.cleanup", "logs", json.dumps(deleted))
    return {"deleted": deleted, "last_cleanup_at": now.isoformat()}


def maintenance_tick():
    from . import activity, alerts, backups, geoip, login_activity, rate_limits, user_sessions
    for name, action in (("retention", lambda: cleanup(force=False)), ("activity", activity.prune), ("alerts", alerts.tick),
                         ("rate_limits", rate_limits.prune), ("user_sessions", user_sessions.prune),
                         ("login_activity", login_activity.prune), ("geoip", geoip.prune),
                         ("backups", backups.tick)):
        try:
            action()
        except Exception:
            print(f"Vidora {name} maintenance failed; it will retry on the next tick.")


def start_maintenance():
    from . import pricing_catalog, uploads
    stop = threading.Event()

    def run():
        while not stop.is_set():
            maintenance_tick()
            uploads.cleanup()
            pricing_catalog.tick()
            stop.wait(60)

    thread = threading.Thread(target=run, name="vidora-admin-maintenance", daemon=True)
    thread.start()
    return stop, thread


def overview():
    sync_users()
    now = datetime.now(timezone.utc)
    start = (now.replace(hour=0, minute=0, second=0, microsecond=0) - timedelta(days=29)).isoformat()
    with store.connect() as db:
        users = db.execute("SELECT COUNT(*) FROM admin_users").fetchone()[0]
        enabled = sum(account_allowed(row["email"], {
            e.strip().lower() for e in os.environ.get("VIDORA_AUTH_ALLOWED_EMAILS", "").split(",")
        }) for row in db.execute("SELECT email FROM admin_users").fetchall())
        row = db.execute(
            "SELECT COUNT(*) AS requests, SUM(status = 'success') AS successes, "
            "SUM(status IN ('success', 'error')) AS finished, COALESCE(SUM(input_tokens), 0) AS input_tokens, "
            "COALESCE(SUM(output_tokens), 0) AS output_tokens FROM ai_usage WHERE created_at >= ?", (start,)
        ).fetchone()
        errors = db.execute("SELECT COUNT(*) FROM service_errors WHERE created_at >= ?", (start,)).fetchone()[0]
        active = db.execute("SELECT COUNT(*) FROM processing_jobs WHERE status IN ('queued', 'running')").fetchone()[0]
        requests = {r["day"]: r["requests"] for r in db.execute(
            "SELECT substr(created_at, 1, 10) AS day, COUNT(*) AS requests FROM ai_usage WHERE created_at >= ? GROUP BY day", (start,))}
        failures = {r["day"]: r["errors"] for r in db.execute(
            "SELECT substr(created_at, 1, 10) AS day, COUNT(*) AS errors FROM service_errors WHERE created_at >= ? GROUP BY day", (start,))}
    trend = []
    for index in range(29, -1, -1):
        day = (now - timedelta(days=index)).date().isoformat()
        trend.append({"day": day, "requests": requests.get(day, 0), "errors": failures.get(day, 0)})
    stats = {"users": users, "enabled_users": enabled, "requests": row["requests"], "errors": errors,
             "success_rate": round(100 * (row["successes"] or 0) / row["finished"], 1) if row["finished"] else None,
             "input_tokens": row["input_tokens"], "output_tokens": row["output_tokens"], "active_jobs": active}
    return {"period_days": 30, "stats": stats, "trend": trend, "services": list_services({"limit": "100"})["items"]}


def health():
    from . import ai, auth, database
    checks = []
    try:
        with store.connect() as db:
            database.check(db)
        okay = True
    except database.StorageEncryptionError:
        okay = False
    checks.append({"name": "SQLite", "status": "ok" if okay else "error", "detail": "SQLCipher 整體加密、快速完整性與頁面認證檢查"})
    disk = shutil.disk_usage(store.DATA_DIR)
    checks.append({"name": "儲存空間", "status": "ok" if disk.free > 1024 ** 3 else "warning",
                   "detail": "資料目錄所在磁碟；不包含遠端 S3 容量。"})
    for name, command in (("FFmpeg", "ffmpeg"), ("FFprobe", "ffprobe")):
        checks.append({"name": name, "status": "ok" if shutil.which(command) else "warning", "detail": "可用" if shutil.which(command) else "未安裝或不在 PATH"})
    checks.append({"name": "Google 登入 / 管理員", "status": "ok" if auth.enabled() and admin_emails() else "warning",
                   "detail": "管理員僅由 VIDORA_ADMIN_EMAILS 指定。"})
    try:
        _cipher()
        cipher_ok = True
    except AdminError:
        cipher_ok = False
    checks.append({"name": "AI 金鑰加密", "status": "ok" if cipher_ok else "warning", "detail": "AES-256-GCM 已設定" if cipher_ok else "請設定 VIDORA_KEY_ENCRYPTION_KEY 與加密依賴"})
    for kind, resolver in (("對話服務", ai.chat_provider), ("轉錄服務", ai.transcription_provider)):
        try:
            ready = bool(resolver()["api_key"])
        except AdminError:
            ready = False
        checks.append({"name": kind, "status": "ok" if ready else "warning", "detail": "設定可用（未連線測試）" if ready else "未設定、已停用或金鑰無法解密"})
    checks.append({"name": "媒體儲存", "status": "ok", "detail": "S3（僅設定，未測試連線）" if os.environ.get("VIDORA_S3_BUCKET") else "本機資料目錄"})
    status = "error" if any(c["status"] == "error" for c in checks) else "warning" if any(c["status"] == "warning" for c in checks) else "ok"
    return {"status": status, "checks": checks,
            "storage": {"total_bytes": disk.total, "free_bytes": disk.free, "database_bytes": store.DB_PATH.stat().st_size}, "checked_at": store._now()}


def export_csv(actor, kind, query):
    if kind not in LOG_TABLES:
        raise AdminError(404, "不支援此匯出類型。")
    # Grouping is a presentation choice; exports always contain one row per request.
    query = {key: value for key, value in query.items() if key != "group"}
    result = list_records(kind, {**query, "limit": "10000", "offset": "0"}, maximum=10000)
    fields = {
        "usage": ["id", "owner", "service_name", "kind", "model", "operation", "status", "input_tokens", "output_tokens", "duration_ms", "video_id", "job_id", "error", "created_at"],
        "errors": ["id", "owner", "source", "operation", "service_id", "job_id", "video_id", "message", "resolved", "created_at"],
        "audit": ["id", "actor", "action", "target", "detail", "created_at"],
    }[kind]
    output = io.StringIO(newline="")
    writer = csv.writer(output)
    writer.writerow(fields)
    for row in result["items"]:
        values = []
        for field in fields:
            value = row.get(field)
            value = "" if value is None else str(value)
            if value.lstrip().startswith(("=", "+", "-", "@")) or value.startswith(("\t", "\r", "\n")):
                value = "'" + value
            values.append(value)
        writer.writerow(values)
    audit(actor, "logs.export", kind, f"rows={len(result['items'])}; max=10000")
    return ("\ufeff" + output.getvalue()).encode("utf-8"), result["total"]
