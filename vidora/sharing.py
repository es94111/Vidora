"""Revocable, video-scoped guest access, separate from application login sessions."""
import base64
import hashlib
import hmac
import json
import os
import re
import secrets
import smtplib
import ssl
import time
import uuid
from datetime import datetime, timezone
from email.message import EmailMessage

from . import admin, auth, store


TOKEN_PATTERN = r"[A-Za-z0-9_-]{43}"
VIEW_COOKIE = "vidora_share_view"
GOOGLE_COOKIE = "vidora_share_google"
VIEW_TTL = 8 * 60 * 60
HISTORY_DAYS = 30
PASSWORD_ITERATIONS = 600_000
SETTINGS_FIELDS = frozenset({
    "label", "password", "expires_at", "max_views", "allowed_emails",
    "watermark_enabled", "watermark_text", "subtitles_enabled", "allow_chapters",
})


class ShareError(ValueError):
    def __init__(self, status, message):
        super().__init__(message)
        self.status = status


def install_schema(db):
    statements = (
        """CREATE TABLE video_shares (
            id TEXT PRIMARY KEY,
            video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
            owner TEXT NOT NULL,
            token_hash TEXT NOT NULL UNIQUE,
            source_version INTEGER NOT NULL,
            label TEXT NOT NULL DEFAULT '',
            password_hash TEXT NOT NULL DEFAULT '',
            expires_at INTEGER,
            max_views INTEGER CHECK (max_views IS NULL OR max_views > 0),
            allowed_emails_json TEXT NOT NULL DEFAULT '[]',
            watermark_enabled INTEGER NOT NULL DEFAULT 1,
            watermark_text TEXT NOT NULL DEFAULT '',
            subtitles_enabled INTEGER NOT NULL DEFAULT 1,
            view_count INTEGER NOT NULL DEFAULT 0,
            last_view_at INTEGER,
            revoked_at INTEGER,
            created_at INTEGER NOT NULL
        )""",
        "CREATE INDEX idx_video_shares_owner ON video_shares(owner, video_id, created_at)",
        """CREATE TABLE share_views (
            session_hash TEXT PRIMARY KEY,
            share_id TEXT NOT NULL REFERENCES video_shares(id) ON DELETE CASCADE,
            viewer_email TEXT NOT NULL DEFAULT '',
            created_at INTEGER NOT NULL,
            expires_at INTEGER NOT NULL
        )""",
        "CREATE INDEX idx_share_views_history ON share_views(share_id, created_at DESC)",
        """CREATE TABLE share_daily_views (
            share_id TEXT NOT NULL REFERENCES video_shares(id) ON DELETE CASCADE,
            day TEXT NOT NULL,
            views INTEGER NOT NULL DEFAULT 0,
            PRIMARY KEY (share_id, day)
        )""",
        """CREATE TABLE share_challenges (
            id_hash TEXT PRIMARY KEY,
            share_id TEXT NOT NULL REFERENCES video_shares(id) ON DELETE CASCADE,
            email TEXT NOT NULL,
            code_hash TEXT NOT NULL,
            created_at INTEGER NOT NULL,
            expires_at INTEGER NOT NULL,
            attempts INTEGER NOT NULL DEFAULT 0,
            delivered INTEGER NOT NULL DEFAULT 0
        )""",
        "CREATE INDEX idx_share_challenges_expiry ON share_challenges(expires_at)",
        """CREATE TABLE share_rate_limits (
            key_hash TEXT PRIMARY KEY,
            count INTEGER NOT NULL,
            expires_at INTEGER NOT NULL
        )""",
    )
    for statement in statements:
        db.execute(statement)


def _now():
    return int(time.time())


def _iso(timestamp):
    return datetime.fromtimestamp(timestamp, timezone.utc).isoformat() if timestamp is not None else None


def _hash(value):
    return hashlib.sha256(value.encode("utf-8")).hexdigest()


def _mac(value):
    key = os.environ.get("VIDORA_SESSION_SECRET", "").strip().encode("utf-8")
    return hmac.new(key, value.encode("utf-8"), hashlib.sha256).hexdigest()


def _share_token(share_id):
    # A domain-separated 128-bit MAC makes the random share UUID redisplayable
    # without storing a bearer credential or changing the existing URL format.
    signature = bytes.fromhex(_mac(f"share-link:v1:{share_id}"))[:16]
    return base64.urlsafe_b64encode(uuid.UUID(share_id).bytes + signature).decode("ascii").rstrip("=")


def enabled():
    try:
        return auth.validate_config()
    except (RuntimeError, ValueError):
        return False


def _require_enabled():
    if not enabled():
        raise ShareError(503, "對外分享需要先設定完整的 Google 登入，才能確保訪客僅有觀看權限。")


def _text(value, label, maximum):
    if not isinstance(value, str) or len(value) > maximum or any(ord(c) < 32 for c in value):
        raise ShareError(400, f"{label}格式不正確，最多 {maximum} 個字元。")
    return value.strip()


def _email(value):
    value = _text(value, "電子郵件", 254).lower()
    if not re.fullmatch(r"[A-Za-z0-9.!#$%&'*+/=?^_`{|}~-]+@[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?\.[A-Za-z]{2,63}", value):
        raise ShareError(400, "電子郵件格式不正確。")
    return value


def _smtp_config():
    host = os.environ.get("VIDORA_SMTP_HOST", "").strip()
    sender = os.environ.get("VIDORA_SMTP_FROM", "").strip()
    security = os.environ.get("VIDORA_SMTP_SECURITY", "starttls").strip().lower() or "starttls"
    port = int(os.environ.get("VIDORA_SMTP_PORT", "") or (465 if security == "ssl" else 587))
    username = os.environ.get("VIDORA_SMTP_USERNAME", "").strip()
    password = os.environ.get("VIDORA_SMTP_PASSWORD", "")
    if not host or any(c.isspace() for c in host) or security not in {"starttls", "ssl"} or not 1 <= port <= 65535:
        raise ValueError("SMTP configuration is incomplete")
    if bool(username) != bool(password):
        raise ValueError("SMTP credentials are incomplete")
    return {"host": host, "port": port, "sender": _email(sender), "security": security,
            "username": username, "password": password}


def email_available():
    try:
        _smtp_config()
        return True
    except (ValueError, TypeError):
        return False


def _send_message(message, config=None):
    config = config or _smtp_config()
    context = ssl.create_default_context()
    if config["security"] == "ssl":
        client = smtplib.SMTP_SSL(config["host"], config["port"], timeout=10, context=context)
    else:
        client = smtplib.SMTP(config["host"], config["port"], timeout=10)
    with client:
        if config["security"] == "starttls":
            client.ehlo()
            client.starttls(context=context)
            client.ehlo()
        if config["username"]:
            client.login(config["username"], config["password"])
        client.send_message(message)


def _password_hash(password):
    salt = secrets.token_hex(16)
    digest = hashlib.pbkdf2_hmac("sha256", password.encode("utf-8"), bytes.fromhex(salt), PASSWORD_ITERATIONS)
    return f"pbkdf2_sha256${PASSWORD_ITERATIONS}${salt}${digest.hex()}"


def _password_matches(password, encoded):
    if not encoded:
        return True
    if not isinstance(password, str) or len(password) > 128:
        return False
    try:
        algorithm, iterations, salt, expected = encoded.split("$")
        iterations = int(iterations)
        if algorithm != "pbkdf2_sha256" or not 100_000 <= iterations <= 2_000_000:
            return False
        digest = hashlib.pbkdf2_hmac("sha256", password.encode("utf-8"), bytes.fromhex(salt), iterations)
    except (ValueError, TypeError):
        return False
    return hmac.compare_digest(digest.hex(), expected)


def _expiry(value, now):
    if value is None or value == "":
        return None
    if not isinstance(value, str) or len(value) > 80:
        raise ShareError(400, "到期時間格式不正確。")
    try:
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
        if parsed.tzinfo is None or parsed.utcoffset() is None:
            raise ValueError("timezone required")
        timestamp = int(parsed.timestamp())
    except (ValueError, OverflowError, OSError) as error:
        raise ShareError(400, "到期時間必須包含時區。") from error
    if timestamp <= now:
        raise ShareError(400, "到期時間必須晚於現在。")
    return timestamp


def _boolean(payload, key, default):
    value = payload.get(key, default)
    if not isinstance(value, bool):
        raise ShareError(400, f"{key} 必須是布林值。")
    return int(value)


def _settings(payload, now, current=None):
    if not isinstance(payload, dict):
        raise ShareError(400, "分享設定必須是物件。")
    defaults = {
        "label": "", "expires_at": None, "max_views": None, "allowed_emails": [],
        "watermark_enabled": True, "watermark_text": "僅供授權觀看", "subtitles_enabled": True,
        "allow_chapters": False,
    }
    if current is not None:
        defaults.update({key: current[key] for key in ("label", "max_views", "watermark_text")})
        defaults.update({key: bool(current[key]) for key in ("watermark_enabled", "subtitles_enabled", "allow_chapters")})
        defaults["allowed_emails"] = json.loads(current["allowed_emails_json"])
    values = {**defaults, **payload}
    label = _text(values["label"], "分享名稱", 80)
    password = payload.get("password", "")
    if not isinstance(password, str) or (password and not 8 <= len(password) <= 128):
        raise ShareError(400, "分享密碼需為 8–128 個字元。")
    expires_at = (current["expires_at"] if current is not None and "expires_at" not in payload
                  else _expiry(values["expires_at"], now))
    max_views = values["max_views"]
    if max_views is not None and (type(max_views) is not int or not 1 <= max_views <= 1_000_000):
        raise ShareError(400, "觀看上限需為 1–1000000 的整數，或留空表示不限。")
    recipients = values["allowed_emails"]
    if not isinstance(recipients, list) or len(recipients) > 20:
        raise ShareError(400, "指定觀看者最多 20 個 Google 帳號電子郵件。")
    recipients = sorted({_email(value) for value in recipients})
    watermark = _boolean(values, "watermark_enabled", True)
    watermark_text = _text(values["watermark_text"], "浮水印文字", 80)
    subtitles = _boolean(values, "subtitles_enabled", True)
    password_hash = (current["password_hash"] if current is not None and "password" not in payload
                     else _password_hash(password) if password else "")
    return {
        "label": label, "password_hash": password_hash, "expires_at": expires_at,
        "max_views": max_views, "allowed_emails_json": json.dumps(recipients),
        "watermark_enabled": watermark, "watermark_text": watermark_text, "subtitles_enabled": subtitles,
        "allow_chapters": _boolean(values, "allow_chapters", False),
    }


def create_share(video_id, owner, payload, folder_id=None):
    _require_enabled()
    if folder_id is None:
        video = store.get_video(video_id, owner=owner)
        if not video or not video.get("media_key"):
            raise ShareError(404, "找不到可分享的影片檔案。")
    now = _now()
    settings = _settings(payload, now)
    from . import share_ai

    ai = share_ai.normalize(payload)
    share_id = str(uuid.uuid4())
    token = _share_token(share_id)
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        if folder_id is None:
            current = db.execute("SELECT owner, media_key, current_source_version FROM videos WHERE id = ?", (video_id,)).fetchone()
            if not current or current["owner"] != owner or not current["media_key"]:
                raise ShareError(404, "找不到可分享的影片檔案。")
            source_version = current["current_source_version"]
        else:
            _owned_folder(db, folder_id, owner)
            source_version = 0
        db.execute(
            "INSERT INTO video_shares(id, video_id, folder_id, owner, token_hash, source_version, label, password_hash, "
            "expires_at, max_views, allowed_emails_json, watermark_enabled, watermark_text, subtitles_enabled, "
            "allow_ai, ai_anonymous_limit, allow_chapters, created_at) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (share_id, video_id, folder_id, owner, _hash(token), source_version,
             *(settings[key] for key in ("label", "password_hash", "expires_at", "max_views", "allowed_emails_json",
                                         "watermark_enabled", "watermark_text", "subtitles_enabled")),
             int(ai["allow_ai"]), ai["ai_anonymous_limit"], int(settings["allow_chapters"]), now),
        )
        if folder_id is not None:
            _replace_selection(db, share_id, folder_id, owner, payload.get("video_ids", []))
            db.execute("DELETE FROM share_content_changes WHERE share_id = ?", (share_id,))
            db.execute("UPDATE video_shares SET content_added = 0, content_removed = 0, content_revision = 0, "
                       "content_changed_at = NULL WHERE id = ?", (share_id,))
    row = next(item for item in list_shares(video_id, owner, folder_id=folder_id) if item["id"] == share_id)
    return {**row, "path": f"/s/{token}/"}


_SHARE_QUERY = (
    "SELECT s.*, v.current_source_version AS live_source_version, v.media_key, "
    "v.media_type, COALESCE(v.title, f.name) AS title, v.translated_title, v.duration_ms, "
    "f.archived AS folder_archived, f.owner AS folder_owner "
    "FROM video_shares s LEFT JOIN videos v ON v.id = s.video_id AND v.owner = s.owner "
    "LEFT JOIN folders f ON f.id = s.folder_id AND f.owner = s.owner "
)


def _status(row, now, capacity=True):
    if row["revoked_at"] is not None:
        return "revoked"
    if row["expires_at"] is not None and row["expires_at"] <= now:
        return "expired"
    if row["folder_id"] is not None:
        if row["folder_owner"] != row["owner"] or row["folder_archived"]:
            return "unavailable"
    else:
        if row["source_version"] != row["live_source_version"]:
            return "source_changed"
        if not row["media_key"]:
            return "unavailable"
    if capacity and row["max_views"] is not None and row["view_count"] >= row["max_views"]:
        return "exhausted"
    return "active"


def _owner_allowed(owner):
    return admin.account_allowed(owner, auth.allowed_emails())


def _assert_active(row, now, capacity=True):
    if row is None:
        raise ShareError(404, "找不到這個分享連結。")
    status = _status(row, now, capacity)
    if status != "active":
        messages = {"expired": "這個分享連結已到期。", "exhausted": "這個分享連結已達觀看次數上限。",
                    "revoked": "這個分享連結已取消。", "source_changed": "影片來源已變更，請向分享者索取新連結。"}
        raise ShareError(410, messages.get(status, "這個分享連結已無法使用。"))
    if not _owner_allowed(row["owner"]):
        raise ShareError(410, "這個分享連結已無法使用。")
    return row


def _masked_email(email):
    if not email:
        return ""
    local, domain = email.split("@", 1)
    return f"{local[:1]}***@{domain}"


def _owned_folder(db, folder_id, owner):
    row = db.execute("SELECT id FROM folders WHERE id = ? AND owner = ? AND archived = 0", (folder_id, owner)).fetchone()
    if not row:
        raise ShareError(404, "找不到使用中的資料夾。")


def _replace_selection(db, share_id, folder_id, owner, video_ids):
    if (not isinstance(video_ids, list) or len(video_ids) > 1000
            or any(not isinstance(value, str) for value in video_ids) or len(set(video_ids)) != len(video_ids)):
        raise ShareError(400, "請提供不重複的影片清單（最多 1000 部）。")
    rows = []
    for video_id in video_ids:
        row = db.execute("SELECT id, current_source_version, title, translated_title FROM videos WHERE id = ? AND folder_id = ? "
                         "AND owner = ? AND media_key IS NOT NULL AND media_key != ''", (video_id, folder_id, owner)).fetchone()
        if not row:
            raise ShareError(400, "只能選取此資料夾內自己擁有且可播放的影片。")
        rows.append(row)
    previous = {row["video_id"] for row in db.execute(
        "SELECT video_id FROM folder_share_videos WHERE share_id = ?", (share_id,))}
    selected = set(video_ids)
    db.executemany("DELETE FROM folder_share_videos WHERE share_id = ? AND video_id = ?",
                   [(share_id, video_id) for video_id in previous - selected])
    db.executemany("INSERT INTO folder_share_videos(share_id, video_id, source_version, shared_title) VALUES (?, ?, ?, ?)",
                   [(share_id, row["id"], row["current_source_version"], row["translated_title"] or row["title"])
                    for row in rows if row["id"] not in previous])


def update_folder_selection(folder_id, share_id, owner, video_ids, expected_revision=None):
    _require_enabled()
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        _owned_folder(db, folder_id, owner)
        row = db.execute("SELECT id FROM video_shares WHERE id = ? AND folder_id = ? AND owner = ? AND revoked_at IS NULL",
                         (share_id, folder_id, owner)).fetchone()
        if not row:
            raise ShareError(404, "找不到這個分享連結。")
        revision = db.execute("SELECT content_revision FROM video_shares WHERE id = ?", (share_id,)).fetchone()[0]
        if expected_revision is not None and (type(expected_revision) is not int or expected_revision != revision):
            raise ShareError(409, "分享內容已變更，請重新整理後再選取。")
        _replace_selection(db, share_id, folder_id, owner, video_ids)
    return next(item for item in list_shares(None, owner, folder_id=folder_id) if item["id"] == share_id)


def _change_summary(db, share_id):
    row = db.execute("SELECT content_revision AS revision, content_added AS added, content_removed AS removed, "
                     "content_changed_at AS changed_at FROM video_shares WHERE id = ?", (share_id,)).fetchone()
    if row is None:
        raise ShareError(410, "這個分享連結已無法使用。")
    return {"revision": row["revision"], "added": row["added"], "removed": row["removed"],
            "changed_at": _iso(row["changed_at"])}


def notify_folder_changes(folder_id, share_id, owner, payload):
    """Claim each event/recipient before SMTP: uncertain delivery is never silently retried."""
    _require_enabled()
    ids = payload.get("change_ids")
    recipients = payload.get("recipients")
    if (not isinstance(ids, list) or not 1 <= len(ids) <= 100
            or any(type(value) is not int or value < 1 for value in ids) or len(set(ids)) != len(ids)):
        raise ShareError(400, "請選取 1–100 筆不重複的內容變更。")
    if not isinstance(recipients, list) or not 1 <= len(recipients) <= 20:
        raise ShareError(400, "請明確指定 1–20 位通知收件者。")
    recipients = sorted({_email(value) for value in recipients})
    config = None
    jobs = []
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        share = db.execute("SELECT * FROM video_shares WHERE id = ? AND folder_id = ? AND owner = ?",
                           (share_id, folder_id, owner)).fetchone()
        if not share:
            raise ShareError(404, "找不到這個分享連結。")
        changes = []
        for change_id in ids:
            row = db.execute("SELECT id, action FROM share_content_changes WHERE id = ? AND share_id = ?",
                             (change_id, share_id)).fetchone()
            if not row:
                raise ShareError(400, "變更紀錄不屬於此分享。")
            changes.append(dict(row))
            previous = {delivery[0] for delivery in db.execute(
                "SELECT recipient FROM share_change_deliveries WHERE change_id = ?", (change_id,))}
            if len(previous | set(recipients)) > 20:
                raise ShareError(400, "每筆變更最多通知 20 位不同收件者。")
        for recipient in recipients:
            pending = [row for row in changes if not db.execute(
                "SELECT 1 FROM share_change_deliveries WHERE change_id = ? AND recipient = ?",
                (row["id"], recipient)).fetchone()]
            if pending:
                if config is None:
                    try:
                        config = _smtp_config()
                    except (ValueError, TypeError):
                        raise ShareError(503, "SMTP 尚未設定完成；分享內容已保留，未嘗試寄信。") from None
                db.executemany("INSERT INTO share_change_deliveries VALUES (?, ?, 'attempted', ?)",
                               [(row["id"], recipient, _now()) for row in pending])
                jobs.append((recipient, pending))
    for recipient, changes in jobs:
        message = EmailMessage()
        message["From"] = config["sender"]
        message["To"] = recipient
        message["Subject"] = "Vidora 分享內容變更提醒"
        added = sum(row["action"] == "added" for row in changes)
        removed = len(changes) - added
        message.set_content(f"分享者已更新 Vidora 分享內容。\n分享識別碼：{share_id}\n本次通知：新增 {added} 部、移除 {removed} 部影片。\n"
                            "請使用分享者先前提供的連結查看目前可觀看內容。\n"
                            "此通知不授予觀看權限，也不代表訂閱後續通知。\n")
        try:
            _send_message(message, config)
            status = "sent"
        except Exception:
            # SMTP may have accepted DATA before a timeout. Do not leak server errors or resend.
            status = "unknown"
        with store.connect() as db:
            db.executemany("UPDATE share_change_deliveries SET status = ? WHERE change_id = ? AND recipient = ?",
                           [(status, row["id"], recipient) for row in changes])
    with store.connect() as db:
        results = []
        for recipient in recipients:
            for change_id in ids:
                delivery = db.execute("SELECT status FROM share_change_deliveries WHERE change_id = ? AND recipient = ?",
                                      (change_id, recipient)).fetchone()
                results.append({"change_id": change_id, "recipient": recipient,
                                "status": delivery[0] if delivery else "unknown"})
    return {"deliveries": results, "content_saved": True}


def _folder_videos(db, row):
    return db.execute(
        "SELECT v.id, v.title, v.translated_title, v.duration_ms, v.media_key, v.media_type "
        "FROM folder_share_videos m JOIN videos v ON v.id = m.video_id "
        "JOIN folders f ON f.id = v.folder_id AND f.owner = v.owner "
        "WHERE m.share_id = ? AND v.folder_id = ? AND v.owner = ? AND f.archived = 0 "
        "AND v.media_key IS NOT NULL AND v.media_key != '' AND m.source_version = v.current_source_version "
        "ORDER BY v.folder_position, v.created_at, v.id", (row["id"], row["folder_id"], row["owner"]),
    ).fetchall()


def folder_view(token, session):
    access = authorized_view(token, session)
    share = access["share"]
    if share["folder_id"] is None:
        raise ShareError(404, "找不到這個資料夾分享。")
    with store.connect() as db:
        videos = [{key: video[key] for key in ("id", "title", "translated_title", "duration_ms")}
                  for video in _folder_videos(db, share)]
        summary = _change_summary(db, share["id"])
    return {"title": share["title"], "videos": videos, "expires_at": _iso(access["expires_at"]),
            "changes": summary}


def authorized_video(token, session, video_id):
    access = authorized_view(token, session)
    share = access["share"]
    if share["folder_id"] is None:
        raise ShareError(404, "找不到這個資料夾分享。")
    with store.connect() as db:
        video = next((row for row in _folder_videos(db, share) if row["id"] == video_id), None)
    if video is None:
        raise ShareError(410, "這部影片已不在此分享範圍。")
    access["share"] = {**share, **dict(video), "id": share["id"], "video_id": video["id"]}
    return access


def list_shares(video_id, owner, folder_id=None):
    now = _now()
    owner_allowed = enabled() and _owner_allowed(owner)
    with store.connect() as db:
        subject = "s.folder_id" if folder_id is not None else "s.video_id"
        rows = db.execute(_SHARE_QUERY + f"WHERE {subject} = ? AND s.owner = ? ORDER BY s.created_at DESC, s.rowid DESC",
                          (folder_id if folder_id is not None else video_id, owner)).fetchall()
        result = []
        for row in rows:
            status = _status(row, now)
            item = {key: row[key] for key in ("id", "label", "max_views", "view_count", "watermark_text")}
            item.update({key: _iso(row[key]) for key in ("created_at", "expires_at", "revoked_at", "last_view_at")})
            item.update({key: bool(row[key]) for key in ("watermark_enabled", "subtitles_enabled", "allow_ai", "allow_chapters")})
            limit, used = row["ai_anonymous_limit"], int(row["ai_anonymous_used"])
            item.update(ai_anonymous_limit=limit, ai_anonymous_used=used,
                        ai_anonymous_remaining=None if limit is None else max(0, limit - used),
                        ai_revision=int(row["ai_revision"]), settings_revision=int(row["settings_revision"]))
            item.update(password_protected=bool(row["password_hash"]), allowed_emails=json.loads(row["allowed_emails_json"]),
                        status=status if owner_allowed or status != "active" else "unavailable",
                        path=f"/s/{_share_token(row['id'])}/" if owner_allowed else None)
            item["daily_views"] = [dict(r) for r in db.execute(
                "SELECT day, views FROM share_daily_views WHERE share_id = ? AND day >= ? ORDER BY day",
                (row["id"], _iso(now - (HISTORY_DAYS - 1) * 86400)[:10]),
            )]
            item["recent_views"] = [{"started_at": _iso(r["created_at"]), "email": _masked_email(r["viewer_email"])}
                                    for r in db.execute(
                                        "SELECT created_at, viewer_email FROM share_views WHERE share_id = ? "
                                        "AND created_at >= ? ORDER BY created_at DESC, rowid DESC LIMIT 20",
                                        (row["id"], now - HISTORY_DAYS * 86400),
                                    )]
            if folder_id is not None:
                item["video_ids"] = [video["id"] for video in _folder_videos(db, row)]
                item["changes"] = _change_summary(db, row["id"])
                item["change_history"] = []
                for change in db.execute("SELECT * FROM share_content_changes WHERE share_id = ? ORDER BY id DESC LIMIT 1000", (row["id"],)):
                    entry = dict(change)
                    entry.pop("share_id")
                    entry["created_at"] = _iso(entry["created_at"])
                    entry["deliveries"] = [dict(delivery) for delivery in db.execute(
                        "SELECT recipient, status FROM share_change_deliveries WHERE change_id = ? ORDER BY recipient", (entry["id"],))]
                    item["change_history"].append(entry)
            result.append(item)
    return result


def update_share(video_id, share_id, owner, payload, folder_id=None):
    """Edit a link in place without resetting its URL, statistics, or other revisions."""
    _require_enabled()
    if (not isinstance(payload, dict) or set(payload) - SETTINGS_FIELDS - {"expected_settings_revision"}
            or not SETTINGS_FIELDS.intersection(payload)):
        raise ShareError(400, "請將分享設定、AI 設定及影片選取分開更新。")
    expected = payload.get("expected_settings_revision")
    if type(expected) is not int or expected < 0:
        raise ShareError(400, "請提供正確的分享設定版本。")
    now = _now()
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        subject, value = ("folder_id", folder_id) if folder_id is not None else ("video_id", video_id)
        row = db.execute(f"SELECT * FROM video_shares WHERE id = ? AND {subject} = ? AND owner = ?",
                         (share_id, value, owner)).fetchone()
        if row is None:
            raise ShareError(404, "找不到這個分享連結。")
        if row["revoked_at"] is not None:
            raise ShareError(410, "這個分享連結已取消，無法再修改。")
        if row["settings_revision"] != expected:
            raise ShareError(409, "分享設定已被其他視窗更新，請重新載入後再儲存。")
        settings = _settings(payload, now, row)
        changed = {key for key, value in settings.items() if row[key] != value}
        if changed:
            assignments = ", ".join(f"{key} = ?" for key in settings)
            db.execute(f"UPDATE video_shares SET {assignments}, settings_revision = settings_revision + 1 WHERE id = ?",
                       (*settings.values(), share_id))
            if changed - {"label", "max_views"}:
                db.execute("UPDATE share_views SET expires_at = MIN(expires_at, ?) WHERE share_id = ?", (now, share_id))
            db.execute("DELETE FROM share_challenges WHERE share_id = ?", (share_id,))
    return next(item for item in list_shares(video_id, owner, folder_id=folder_id) if item["id"] == share_id)


def update_share_ai(video_id, share_id, owner, payload, folder_id=None):
    """Owner-scoped Ask AI switch and cumulative anonymous allowance."""
    from . import share_ai

    with store.connect() as db:
        subject, value = ("folder_id", folder_id) if folder_id is not None else ("video_id", video_id)
        row = db.execute(f"SELECT owner FROM video_shares WHERE id = ? AND {subject} = ?",
                         (share_id, value)).fetchone()
    if not row or row["owner"] != owner:
        raise ShareError(404, "找不到這個分享連結。")
    return share_ai.update(share_id, owner, payload)


def revoke_share(video_id, share_id, owner, folder_id=None):
    with store.connect() as db:
        subject = "folder_id" if folder_id is not None else "video_id"
        result = db.execute(
            f"UPDATE video_shares SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ? AND {subject} = ? AND owner = ?",
            (_now(), share_id, folder_id if folder_id is not None else video_id, owner),
        )
        if not result.rowcount:
            raise ShareError(404, "找不到這個分享連結。")
        db.execute("DELETE FROM share_challenges WHERE share_id = ?", (share_id,))


def history_item_active(share_id, video_id):
    if not enabled():
        return False
    with store.connect() as db:
        row = db.execute(_SHARE_QUERY + "WHERE s.id = ?", (share_id,)).fetchone()
        if row is None or _status(row, _now()) != "active" or not _owner_allowed(row["owner"]):
            return False
        if row["folder_id"] is None:
            return row["video_id"] == video_id
        return any(video["id"] == video_id for video in _folder_videos(db, row))


def history_token(share_id):
    with store.connect() as db:
        row = db.execute("SELECT id FROM video_shares WHERE id = ?", (share_id,)).fetchone()
    return _share_token(share_id) if row else ""


def admin_list_shares(owner, actor):
    from . import access, admin
    if access.role(actor) != "admin":
        raise admin.AdminError(403, "只有完整管理員可以管理其他帳號的分享連結。")
    with store.connect() as db:
        rows = db.execute(_SHARE_QUERY + "WHERE s.owner = ? ORDER BY s.created_at DESC", (owner,)).fetchall()
    result = []
    for row in rows:
        result.append({
            "id": row["id"], "label": row["label"], "status": _status(row, _now()),
            "created_at": _iso(row["created_at"]), "expires_at": _iso(row["expires_at"]),
            "revoked_at": _iso(row["revoked_at"]), "folder": row["folder_id"] is not None,
        })
    return result


def admin_revoke_share(actor, owner, share_id):
    from . import access, admin
    if access.role(actor) != "admin":
        raise admin.AdminError(403, "只有完整管理員可以撤銷其他帳號的分享連結。")
    now = _now()
    with store.connect() as db:
        row = db.execute("SELECT id, owner FROM video_shares WHERE id = ? AND owner = ?", (share_id, owner)).fetchone()
        if row is None:
            raise admin.AdminError(404, "找不到這個分享連結。")
        db.execute("UPDATE video_shares SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ?", (now, share_id))
        db.execute("DELETE FROM share_challenges WHERE share_id = ?", (share_id,))
        admin._audit(db, actor, "share.revoke_admin", share_id, "owner=" + row["owner"])
    return {"revoked": True}


def _find_share(db, token):
    if not isinstance(token, str) or not re.fullmatch(TOKEN_PATTERN, token):
        return None
    row = db.execute(_SHARE_QUERY + "WHERE s.token_hash = ?", (_hash(token),)).fetchone()
    if row is not None:
        return row
    # Legacy random links still resolve by hash; their redisplayable alias
    # resolves to the same row, not a new share or a separate viewing allowance.
    share_id = str(uuid.UUID(bytes=base64.urlsafe_b64decode(token + "=")[:16]))
    if not hmac.compare_digest(token, _share_token(share_id)):
        return None
    return db.execute(_SHARE_QUERY + "WHERE s.id = ?", (share_id,)).fetchone()


def _lookup(token, capacity=True):
    _require_enabled()
    with store.connect() as db:
        row = _find_share(db, token)
    return _assert_active(row, _now(), capacity)


def _google_email(identity):
    if not isinstance(identity, dict) or identity.get("email_verified") is not True or not identity.get("sub"):
        return ""
    try:
        return _email(identity.get("email", ""))
    except ShareError:
        return ""


def create_google_identity(token, identity):
    row = _lookup(token)
    email = _google_email(identity)
    if not email or email not in json.loads(row["allowed_emails_json"]):
        raise ShareError(403, "這個 Google 帳號未獲准觀看此分享。")
    payload = {"share_id": row["id"], "email": email, "sub": str(identity["sub"]),
               "email_verified": True, "exp": _now() + VIEW_TTL}
    encoded = base64.urlsafe_b64encode(json.dumps(payload, separators=(",", ":")).encode()).decode().rstrip("=")
    return f"{encoded}.{_mac('share-google:v1:' + encoded)}"


def read_google_identity(token, credential):
    if (not isinstance(credential, str) or len(credential) > 2048
            or not re.fullmatch(r"[A-Za-z0-9_-]+\.[a-f0-9]{64}", credential)):
        return None
    encoded, signature = credential.split(".", 1)
    if not hmac.compare_digest(_mac("share-google:v1:" + encoded), signature):
        return None
    try:
        payload = json.loads(base64.urlsafe_b64decode(encoded + "=" * (-len(encoded) % 4)))
        if (not isinstance(payload, dict) or type(payload.get("exp")) is not int
                or payload["exp"] <= _now() or not _google_email(payload)):
            return None
    except (ValueError, TypeError, UnicodeError):
        return None
    row = _lookup(token, capacity=False)
    return payload if payload.get("share_id") == row["id"] else None


def share_info(token, google_identity=None):
    row = _lookup(token)
    recipients = json.loads(row["allowed_emails_json"])
    email = _google_email(google_identity) if recipients else ""
    return {"password_required": bool(row["password_hash"]), "email_required": bool(recipients),
            "google_required": bool(recipients), "google_email": email,
            "google_authorized": bool(email and email in recipients)}


def _limits(limits):
    now = _now()
    blocked = False
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        db.execute("DELETE FROM share_rate_limits WHERE expires_at <= ?", (now,))
        for scope, maximum, seconds in limits:
            bucket = now // seconds
            key = _mac(f"rate:{scope}:{bucket}")
            row = db.execute("SELECT count FROM share_rate_limits WHERE key_hash = ?", (key,)).fetchone()
            if row and row[0] >= maximum:
                blocked = True
        if not blocked:
            for scope, maximum, seconds in limits:
                bucket = now // seconds
                key = _mac(f"rate:{scope}:{bucket}")
                db.execute(
                    "INSERT INTO share_rate_limits(key_hash, count, expires_at) VALUES (?, 1, ?) "
                    "ON CONFLICT(key_hash) DO UPDATE SET count = count + 1",
                    (key, (bucket + 1) * seconds),
                )
    if blocked:
        raise ShareError(429, "嘗試次數過多，請稍後再試。")


def _access_limit(share_id, client, protected):
    identity = _mac(f"client:{client}")
    maximum, seconds = (10, 600) if protected else (60, 60)
    _limits([(f"access:{share_id}:{identity}", maximum, seconds),
             (f"access-total:{share_id}", maximum * 30, seconds)])


def request_code(token, payload, client):
    raise ShareError(410, "已停止寄送電子郵件驗證碼，請改用 Google 登入驗證。")


def open_view(token, payload, client, *, google_identity=None):
    row = _lookup(token)
    recipients = json.loads(row["allowed_emails_json"])
    _access_limit(row["id"], client, bool(recipients or row["password_hash"]))
    if not _password_matches(payload.get("password", ""), row["password_hash"]):
        raise ShareError(403, "分享密碼不正確。")
    email = _google_email(google_identity) if recipients else ""
    if recipients and (not email or email not in recipients):
        raise ShareError(403, "請使用獲准觀看此分享的 Google 帳號登入。")
    now = _now()
    session = secrets.token_urlsafe(32)
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        current = db.execute(_SHARE_QUERY + "WHERE s.id = ?", (row["id"],)).fetchone()
        _assert_active(current, now)
        if current["settings_revision"] != row["settings_revision"]:
            raise ShareError(409, "分享設定剛剛變更，請重新載入後再驗證。")
        expires = min(now + VIEW_TTL, current["expires_at"] or now + VIEW_TTL)
        db.execute("INSERT INTO share_views(session_hash, share_id, viewer_email, created_at, expires_at) VALUES (?, ?, ?, ?, ?)",
                   (_hash(session), row["id"], email, now, expires))
        db.execute("UPDATE video_shares SET view_count = view_count + 1, last_view_at = ? WHERE id = ?", (now, row["id"]))
        db.execute("INSERT INTO share_daily_views(share_id, day, views) VALUES (?, ?, 1) "
                   "ON CONFLICT(share_id, day) DO UPDATE SET views = views + 1", (row["id"], _iso(now)[:10]))
        db.execute("DELETE FROM share_views WHERE created_at < ? AND expires_at <= ?", (now - HISTORY_DAYS * 86400, now))
        db.execute("DELETE FROM share_daily_views WHERE day < ?", (_iso(now - (HISTORY_DAYS - 1) * 86400)[:10],))
    return {"session": session, "expires_at": expires, "share": dict(current), "viewer_email": email}


def share_is_folder(token):
    """Whether this link points at a folder, before asking for a viewer session.

    Capacity is deliberately not spent here: a viewer whose session is already
    open may still read or clear their own memory after the last view was used.
    """
    return _lookup(token, capacity=False)["folder_id"] is not None


def chapter_view_payload(token, session, video_id=None):
    """Read permission, viewer grant, selected video and chapters in one snapshot."""
    _require_enabled()
    if not isinstance(session, str) or not re.fullmatch(TOKEN_PATTERN, session):
        raise ShareError(401, "請先通過分享驗證以觀看影片。")
    now = _now()
    with store.connect() as db:
        db.execute("BEGIN")
        row = _find_share(db, token)
        _assert_active(row, now, capacity=False)
        view = db.execute("SELECT viewer_email, expires_at FROM share_views WHERE session_hash = ? AND share_id = ?",
                          (_hash(session), row["id"])).fetchone()
        if not view or view["expires_at"] <= now:
            raise ShareError(401, "觀看授權已到期或分享設定已變更，請重新開啟分享連結。")
        recipients = json.loads(row["allowed_emails_json"])
        if recipients and view["viewer_email"] not in recipients:
            raise ShareError(403, "目前的 Google 帳號已不在獲准觀看名單。")
        if row["folder_id"] is not None:
            if not video_id or not any(video["id"] == video_id for video in _folder_videos(db, row)):
                raise ShareError(410, "這部影片已不在此分享範圍。")
        elif video_id not in (None, row["video_id"]):
            raise ShareError(404, "找不到這部分享影片。")
        else:
            video_id = row["video_id"]
        if not row["allow_chapters"]:
            return {"enabled": False}
        source = store._chapter_source(db, video_id, row["owner"])
        if source is None:
            raise ShareError(410, "這部影片已不在此分享範圍。")
        return {"enabled": True, **store._chapter_payload(source, store._latest_chapters(db, video_id))}


def authorized_view(token, session):
    _require_enabled()
    if not isinstance(session, str) or not re.fullmatch(TOKEN_PATTERN, session):
        raise ShareError(401, "請先通過分享驗證以觀看影片。")
    now = _now()
    with store.connect() as db:
        row = _find_share(db, token)
        _assert_active(row, now, capacity=False)
        view = db.execute("SELECT viewer_email, expires_at FROM share_views WHERE session_hash = ? AND share_id = ?",
                          (_hash(session), row["id"])).fetchone()
    if not view or view["expires_at"] <= now:
        raise ShareError(401, "觀看授權已到期或分享設定已變更，請重新開啟分享連結。")
    recipients = json.loads(row["allowed_emails_json"])
    if recipients and view["viewer_email"] not in recipients:
        raise ShareError(403, "目前的 Google 帳號已不在獲准觀看名單。")
    return {"share": dict(row), "viewer_email": view["viewer_email"],
            "expires_at": min(view["expires_at"], row["expires_at"] or view["expires_at"])}
