"""Per-account admission for expensive or sensitive endpoints.

Buckets live in this process, like login admission: Vidora runs as a single process
against SQLite, so no shared store is required. Settings and a bounded audit trail
of rejected requests persist in the database, and alerts read the trail.
"""
import json
import math
import threading
import time
import uuid

from . import admin, backups, store

POLICIES = {
    "ask": {
        "title": "Ask AI 提問",
        "description": "限制單一帳號在時間窗內呼叫 LLM 的次數，避免 Token 預算被腳本迅速耗盡。",
        "defaults": {"enabled": True, "attempts": 30, "window_seconds": 300,
                     "cooldown_seconds": 60, "concurrency": 0},
        "concurrency": False,
    },
    "upload": {
        "title": "影片上傳",
        "description": "限制大檔案替換的短期次數與同時進行數量，避免磁碟與佇列被重複提交塞滿。",
        "defaults": {"enabled": True, "attempts": 10, "window_seconds": 600,
                     "cooldown_seconds": 120, "concurrency": 2},
        "concurrency": True,
    },
    "import": {
        "title": "網址匯入",
        "description": "限制遠端下載與背景工作的觸發頻率，並限制同時匯入數量。",
        "defaults": {"enabled": True, "attempts": 5, "window_seconds": 600,
                     "cooldown_seconds": 120, "concurrency": 1},
        "concurrency": True,
    },
    "admin": {
        "title": "管理端點",
        "description": "限制單一管理員或來源 IP 對 /api/admin/* 的請求頻率，阻擋暴力探測。",
        "defaults": {"enabled": True, "attempts": 240, "window_seconds": 60,
                     "cooldown_seconds": 30, "concurrency": 0},
        "concurrency": False,
    },
}
DEFAULTS = {name: dict(policy["defaults"]) for name, policy in POLICIES.items()}
FIELDS = ("enabled", "attempts", "window_seconds", "cooldown_seconds", "concurrency")
BOUNDS = {"attempts": (1, 10000), "window_seconds": (10, 86400),
          "cooldown_seconds": (10, 86400), "concurrency": (0, 5)}
MAX_BUCKETS = 8192
BLOCK_LOG_SECONDS = 5
RECENT_BLOCK_HOURS = 24
EVENT_RETENTION_DAYS = 30

_lock = threading.Lock()
_buckets = {}
_active = {}
_last_logged = {}


class Decision:
    """An admitted slot; `retry_after` is non-zero when the request was refused."""

    def __init__(self, retry_after=0, category="", key="", concurrent=False):
        self.retry_after = retry_after
        self.category = category
        self.key = key
        self.concurrent = concurrent
        self._released = False

    def release(self):
        if not self.concurrent or self._released:
            return
        self._released = True
        with _lock:
            remaining = _active.get((self.category, self.key), 0) - 1
            if remaining > 0:
                _active[(self.category, self.key)] = remaining
            else:
                _active.pop((self.category, self.key), None)


def reset():
    """Drop in-process counters; used by tests and after a database restore."""
    with _lock:
        _buckets.clear()
        _active.clear()
        _last_logged.clear()


def install_schema(db):
    db.execute("""CREATE TABLE IF NOT EXISTS api_rate_limit_settings (
        id INTEGER PRIMARY KEY CHECK (id = 1),
        payload TEXT NOT NULL
    )""")
    db.execute("INSERT OR IGNORE INTO api_rate_limit_settings VALUES (1, ?)", (json.dumps(DEFAULTS),))
    db.execute("""CREATE TABLE IF NOT EXISTS api_rate_limit_events (
        id TEXT PRIMARY KEY,
        category TEXT NOT NULL,
        actor TEXT NOT NULL DEFAULT '',
        peer TEXT NOT NULL DEFAULT '',
        path TEXT NOT NULL DEFAULT '',
        outcome TEXT NOT NULL CHECK (outcome IN ('allowed', 'blocked')),
        created_at TEXT NOT NULL
    )""")
    db.execute("CREATE INDEX IF NOT EXISTS idx_rate_limit_events_time ON api_rate_limit_events(created_at, category)")


def _settings(db):
    row = db.execute("SELECT payload FROM api_rate_limit_settings WHERE id = 1").fetchone()
    if row is None:
        raise RuntimeError("API rate limit settings migration missing")
    stored = json.loads(row[0])
    return {name: {**DEFAULTS[name], **stored.get(name, {})} for name in POLICIES}


def _public(settings, recent_blocks):
    policies = []
    for name, policy in POLICIES.items():
        policies.append({
            "id": name,
            "title": policy["title"],
            "description": policy["description"],
            "concurrency_supported": policy["concurrency"],
            **settings[name],
        })
    return {"policies": policies, "recent_blocks": recent_blocks, "window_hours": RECENT_BLOCK_HOURS}


def settings():
    with store.connect() as db:
        values = _settings(db)
        row = db.execute(
            "SELECT COUNT(*) FROM api_rate_limit_events WHERE outcome = 'blocked' "
            "AND julianday(created_at) >= julianday('now', ?)",
            (f"-{RECENT_BLOCK_HOURS} hours",),
        ).fetchone()
    return _public(values, row[0])


def save_settings(actor, payload):
    if not isinstance(payload, dict) or set(payload) != set(POLICIES):
        raise admin.AdminError(400, "必須提供完整的 API 限流設定。")
    cleaned = {}
    for name in POLICIES:
        values = payload[name]
        if not isinstance(values, dict) or set(values) != set(FIELDS):
            raise admin.AdminError(400, f"{name} 的限流設定欄位不完整。")
        if not isinstance(values["enabled"], bool):
            raise admin.AdminError(400, f"{name} 的啟用旗標必須是布林值。")
        policy = {"enabled": values["enabled"]}
        for field, (low, high) in BOUNDS.items():
            value = values[field]
            if not POLICIES[name]["concurrency"] and field == "concurrency" and value != 0:
                raise admin.AdminError(400, f"{name} 不支援並行數限制。")
            if type(value) is not int or not low <= value <= high:
                raise admin.AdminError(400, f"{name}.{field} 必須是 {low}–{high} 的整數。")
            policy[field] = value
        cleaned[name] = policy
    with backups.mutation_guard(), _lock, store.connect() as db:
        db.execute("UPDATE api_rate_limit_settings SET payload = ? WHERE id = 1", (json.dumps(cleaned),))
        admin._audit(db, actor, "api_rate_limits.update", "settings", json.dumps(cleaned, sort_keys=True))
    reset()
    return settings()


def _key(value):
    return str(value or "anonymous")[:320]


def _record(category, key, peer, path, outcome):
    try:
        with store.connect() as db:
            db.execute(
                "INSERT INTO api_rate_limit_events (id, category, actor, peer, path, outcome, created_at) "
                "VALUES (?, ?, ?, ?, ?, ?, ?)",
                (str(uuid.uuid4()), category, key, str(peer or "")[:64],
                 store.redact(str(path or ""))[:180], outcome, store._now()),
            )
    except Exception:
        # Admission must keep working when the audit insert fails.
        pass


def admit(category, key, *, peer="", path="", now=None):
    """Count one attempt and reserve a concurrency slot when the policy has one.

    Rejected attempts never extend an existing cooldown. Callers must call
    `Decision.release()` in a `finally` block when `concurrent` is true.
    """
    with store.connect() as db:
        policy = _settings(db)[category]
    if not policy["enabled"]:
        return Decision()
    now = time.monotonic() if now is None else now
    bucket_key = (category, _key(key))
    retry = 0
    concurrent = False
    with _lock:
        bucket = _buckets.get(bucket_key)
        if bucket and bucket[2] > now:
            retry = max(1, math.ceil(bucket[2] - now))
        else:
            if bucket and (bucket[2] or now - bucket[0] >= policy["window_seconds"]):
                del _buckets[bucket_key]
                _last_logged.pop(bucket_key, None)
                bucket = None
            if bucket is None:
                if len(_buckets) >= MAX_BUCKETS:
                    for old_key, (start, _count, until) in list(_buckets.items()):
                        if (until and until <= now) or (not until and now - start >= policy["window_seconds"]):
                            del _buckets[old_key]
                            _last_logged.pop(old_key, None)
                if len(_buckets) >= MAX_BUCKETS:
                    retry = policy["cooldown_seconds"]
                else:
                    bucket = _buckets[bucket_key] = [now, 0, 0]
            if not retry and bucket is not None:
                if bucket[1] >= policy["attempts"]:
                    bucket[2] = now + policy["cooldown_seconds"]
                    retry = policy["cooldown_seconds"]
                elif policy["concurrency"] and _active.get(bucket_key, 0) >= policy["concurrency"]:
                    bucket[2] = now + policy["cooldown_seconds"]
                    retry = policy["cooldown_seconds"]
                else:
                    bucket[1] += 1
                    if policy["concurrency"]:
                        _active[bucket_key] = _active.get(bucket_key, 0) + 1
                        concurrent = True
    if retry:
        should_log = False
        with _lock:
            previous = _last_logged.get(bucket_key, 0)
            if now - previous >= BLOCK_LOG_SECONDS:
                if len(_last_logged) >= MAX_BUCKETS:
                    cutoff = now - 3600
                    for stale in [name for name, stamp in _last_logged.items() if stamp < cutoff]:
                        del _last_logged[stale]
                    if len(_last_logged) >= MAX_BUCKETS:
                        _last_logged.clear()
                _last_logged[bucket_key] = now
                should_log = True
        if should_log:
            _record(category, _key(key), peer, path, "blocked")
        return Decision(retry_after=retry, category=category, key=_key(key))
    return Decision(category=category, key=_key(key), concurrent=concurrent)


def prune(days=EVENT_RETENTION_DAYS):
    """Keep the rejected-request trail bounded; alerts only look back 15 minutes."""
    with store.connect() as db:
        return db.execute(
            "DELETE FROM api_rate_limit_events WHERE julianday(created_at) < julianday('now', ?)",
            (f"-{int(days)} days",),
        ).rowcount


def recent_blocks(minutes=15):
    """Aggregate counts for alert evaluation; no account or address leaves this module."""
    with store.connect() as db:
        return dict(db.execute(
            "SELECT COUNT(*) AS blocked, COUNT(DISTINCT actor) AS actors, COUNT(DISTINCT peer) AS peers "
            "FROM api_rate_limit_events WHERE outcome = 'blocked' "
            "AND julianday(created_at) >= julianday('now', ?)",
            (f"-{int(minutes)} minutes",),
        ).fetchone())
