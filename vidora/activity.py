"""Full-admin-only, 90-day activity metadata; never store AI prompts or answers.

Watch records come only from explicit playback events, not page or media requests.
Positions/durations are seconds; watch_seconds is cumulative elapsed playback time
for a random client session_id, excluding seeks and pauses. A start begins at zero;
heartbeats should arrive about every 15 seconds, with pause/ended flushing the tail.
Authentication/share authorization is checked again for every event. Anonymous
share grants are hashed for isolation and never attributed to the content owner.
The administrator response omits cookies, share tokens, raw user agents, device
fingerprints and precise location; login metadata reuses the existing sign-in log.
AI activity metadata is retained separately from configurable usage reports. Its
cleanup leaves reports, quota counters, the immutable cost ledger and monthly costs alone.
"""
import csv
import hashlib
import io
import math
import re
import uuid
from datetime import datetime, timedelta, timezone

from . import admin, membership, sharing, store, user_sessions

RETENTION_DAYS = 90
HEARTBEAT_SECONDS = 5
MAX_DURATION = 7 * 24 * 3600
MAX_SESSION_SECONDS = 24 * 3600
SESSION_PATTERN = re.compile(r"[A-Za-z0-9_-]{8,128}")
EVENTS = {"start": "playing", "heartbeat": "playing", "pause": "paused", "ended": "ended"}


def install_schema(db):
    db.execute("""CREATE TABLE IF NOT EXISTS video_watch_activity (
        id TEXT PRIMARY KEY,
        session_key TEXT NOT NULL UNIQUE,
        scope_key TEXT NOT NULL,
        session_id TEXT NOT NULL,
        owner TEXT NOT NULL DEFAULT '',
        video_id TEXT NOT NULL,
        video_title TEXT NOT NULL DEFAULT '',
        share_id TEXT NOT NULL DEFAULT '',
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL,
        event TEXT NOT NULL CHECK(event IN ('start', 'heartbeat', 'pause', 'ended')),
        status TEXT NOT NULL CHECK(status IN ('playing', 'paused', 'ended')),
        position REAL NOT NULL CHECK(position >= 0),
        duration REAL NOT NULL CHECK(duration > 0),
        watch_seconds REAL NOT NULL DEFAULT 0 CHECK(watch_seconds >= 0)
    )""")
    db.execute("CREATE INDEX IF NOT EXISTS idx_watch_activity_time ON video_watch_activity(created_at)")
    db.execute("CREATE INDEX IF NOT EXISTS idx_watch_activity_owner ON video_watch_activity(owner, created_at)")
    db.execute("CREATE INDEX IF NOT EXISTS idx_watch_activity_scope ON video_watch_activity(scope_key, created_at)")
    db.execute("CREATE INDEX IF NOT EXISTS idx_watch_activity_video ON video_watch_activity(video_id, created_at)")


def install_ai_schema(db):
    db.execute("""CREATE TABLE IF NOT EXISTS ai_activity (
        id TEXT PRIMARY KEY,
        owner TEXT NOT NULL,
        viewer_type TEXT NOT NULL CHECK(viewer_type IN ('account', 'anonymous', 'unknown')),
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL,
        status TEXT NOT NULL,
        video_id TEXT NOT NULL,
        video_title TEXT NOT NULL DEFAULT '',
        share_id TEXT NOT NULL DEFAULT '',
        operation TEXT NOT NULL,
        kind TEXT NOT NULL,
        service_name TEXT NOT NULL,
        model TEXT NOT NULL,
        input_tokens INTEGER,
        output_tokens INTEGER,
        duration_ms INTEGER
    )""")
    db.execute("CREATE INDEX IF NOT EXISTS idx_ai_activity_time ON ai_activity(created_at)")
    db.execute("CREATE INDEX IF NOT EXISTS idx_ai_activity_owner ON ai_activity(owner, created_at)")
    fields = ("id", "owner", "viewer_type", "created_at", "updated_at", "status", "video_id", "video_title",
              "share_id", "operation", "kind", "service_name", "model", "input_tokens", "output_tokens", "duration_ms")
    insert = "INSERT INTO ai_activity (" + ", ".join(fields) + ") SELECT "
    update = " ON CONFLICT(id) DO UPDATE SET " + ", ".join(field + " = excluded." + field for field in fields if field != "id")

    def projection(alias):
        values = {field: alias + "." + field for field in fields}
        values.update(
            owner=f"CASE WHEN {alias}.activity_viewer_type IN ('anonymous', 'unknown') THEN {alias}.activity_viewer_type "
                  f"ELSE COALESCE(NULLIF({alias}.activity_actor, ''), {alias}.owner) END",
            viewer_type=alias + ".activity_viewer_type", share_id=alias + ".activity_share_id",
            updated_at=f"COALESCE({alias}.finished_at, {alias}.created_at)",
            video_title=f"COALESCE((SELECT title FROM videos WHERE id = {alias}.video_id), '')",
        )
        return ", ".join(values[field] for field in fields)

    # Capture metadata atomically with reservation/finalization, but never cascade report deletion.
    for event in ("INSERT", "UPDATE"):
        db.execute(f"CREATE TRIGGER IF NOT EXISTS ai_activity_after_{event.lower()} AFTER {event} ON ai_usage "
                   f"BEGIN {insert}{projection('NEW')} WHERE 1{update}; END")
    db.execute(insert + projection("a") + " FROM ai_usage a "
               f"WHERE julianday(a.created_at) >= julianday('now', '-{RETENTION_DAYS} days')" + update)


def record_ask(owner, video_id, *, share_id="", status="retrieval", kind="retrieval"):
    """Record a validated Ask AI request that did not create inference usage."""
    try:
        with store.connect() as db:
            video = db.execute("SELECT title FROM videos WHERE id = ?", (video_id,)).fetchone()
            now = store._now()
            db.execute(
                "INSERT INTO ai_activity(id, owner, viewer_type, created_at, updated_at, status, "
                "video_id, video_title, share_id, operation, kind, service_name, model) "
                "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', '')",
                (str(uuid.uuid4()), owner or "anonymous", "account" if owner else "anonymous", now, now,
                 status, video_id, video["title"] if video else "", share_id,
                 "分享連結提問" if share_id else "ask", kind),
            )
    except Exception:
        # Telemetry must never turn a completed answer into a retried/charged request.
        print("Unable to record Ask AI activity.")


class AskActivity:
    """One validated Ask AI request, recorded once before its response is written."""

    def __init__(self, owner, video_id, *, share_id="", usage_state=None):
        self.owner, self.video_id, self.share_id = owner, video_id, share_id
        self.status = self.kind = "retrieval"
        self.usage_state = usage_state if usage_state is not None else {}
        self.done = False

    def discard(self):
        self.done = True

    def finish(self, status=None):
        if self.done:
            return
        self.done = True
        if status:
            self.status = status
        if self.usage_state.get("activity_recorded"):
            return  # the ai_usage trigger already projected this request
        record_ask(self.owner, self.video_id, share_id=self.share_id, status=self.status, kind=self.kind)


def _now():
    return datetime.now(timezone.utc)


def _number(payload, field, maximum, positive=False):
    value = payload.get(field)
    if (type(value) not in (int, float)
            or not (0 < value <= maximum if positive else 0 <= value <= maximum)
            or not math.isfinite(value)):
        raise admin.AdminError(400, f"{field} 必須是有效的非負秒數。")
    return float(value)


def _event(payload):
    if not isinstance(payload, dict) or set(payload) != {"session_id", "event", "position", "duration", "watch_seconds"}:
        raise admin.AdminError(400, "觀看事件欄位不正確。")
    session_id = payload["session_id"]
    if not isinstance(session_id, str) or not SESSION_PATTERN.fullmatch(session_id):
        raise admin.AdminError(400, "觀看工作階段識別碼格式不正確。")
    event = payload["event"]
    if not isinstance(event, str) or event not in EVENTS:
        raise admin.AdminError(400, "觀看事件類型不正確。")
    position = _number(payload, "position", MAX_DURATION)
    duration = _number(payload, "duration", MAX_DURATION, positive=True)
    seconds = _number(payload, "watch_seconds", MAX_SESSION_SECONDS)
    if position > duration + 2:
        raise admin.AdminError(400, "觀看位置超出影片長度。")
    return session_id, event, position, duration, seconds


def _hash(*values):
    return hashlib.sha256("\0".join(values).encode("utf-8")).hexdigest()


def _record(db, video, owner, scope_key, payload, share_id=""):
    session_id, event, position, duration, seconds = _event(payload)
    actual_duration = (video["duration_ms"] or 0) / 1000
    if actual_duration:
        if (position > actual_duration + 2
                or abs(duration - actual_duration) > max(2, actual_duration * .01)):
            raise admin.AdminError(400, "觀看位置或長度與影片不符。")
        duration = actual_duration
    position = min(position, duration)
    now = _now()
    stamp = now.isoformat()
    session_key = _hash(scope_key, video["id"], share_id, session_id)
    old = db.execute("SELECT * FROM video_watch_activity WHERE session_key = ?", (session_key,)).fetchone()
    result = {"recorded": True, "throttled": False, "retention_days": RETENTION_DAYS}
    if old is None:
        if event != "start" or seconds != 0:
            raise admin.AdminError(409, "請先以零累計秒數開始觀看工作階段。")
        count = db.execute(
            "SELECT COUNT(*) FROM video_watch_activity WHERE scope_key = ? AND created_at >= ?",
            (scope_key, (now - timedelta(minutes=1)).isoformat()),
        ).fetchone()[0]
        if count >= 20:
            raise admin.AdminError(429, "觀看工作階段建立過於頻繁，請稍後再試。")
        db.execute(
            "INSERT INTO video_watch_activity(id, session_key, scope_key, session_id, owner, video_id, "
            "video_title, share_id, created_at, updated_at, event, status, position, duration, watch_seconds) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (uuid.uuid4().hex, session_key, scope_key, session_id, owner, video["id"], video["title"],
             share_id, stamp, stamp, event, EVENTS[event], position, duration, seconds),
        )
        return result
    elapsed = (now - datetime.fromisoformat(old["updated_at"])).total_seconds()
    age = (now - datetime.fromisoformat(old["created_at"])).total_seconds()
    if age > MAX_SESSION_SECONDS or elapsed < 0:
        raise admin.AdminError(409, "觀看工作階段已到期，請建立新的識別碼。")
    if (seconds < old["watch_seconds"] or seconds - old["watch_seconds"] > elapsed + 5
            or seconds > age + 5):
        raise admin.AdminError(400, "累計觀看秒數不正確。")
    if old["status"] == "ended":
        if event == "ended" and seconds == old["watch_seconds"]:
            return {**result, "recorded": False, "throttled": True}
        raise admin.AdminError(409, "觀看工作階段已結束，請建立新的識別碼。")
    if event == "heartbeat" and old["status"] != "playing":
        raise admin.AdminError(409, "請先恢復播放再送出觀看事件。")
    if old["status"] != "playing" and seconds != old["watch_seconds"]:
        raise admin.AdminError(400, "暫停期間不可增加累計觀看秒數。")
    if elapsed < HEARTBEAT_SECONDS and (event == "heartbeat" or event == old["event"]):
        return {**result, "recorded": False, "throttled": True}
    db.execute(
        "UPDATE video_watch_activity SET updated_at = ?, event = ?, status = ?, position = ?, "
        "duration = ?, watch_seconds = ? WHERE id = ?",
        (stamp, event, EVENTS[event], position, duration, seconds, old["id"]),
    )
    return result


def record_watch(video_id, owner, payload):
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        video = db.execute(
            "SELECT id, title, duration_ms FROM videos WHERE id = ? AND owner = ? "
            "AND media_key IS NOT NULL AND media_key != ''", (video_id, owner),
        ).fetchone()
        if video is None:
            raise admin.AdminError(404, "找不到可播放的影片。")
        return _record(db, video, owner, _hash("account", owner), payload)


def record_share_watch(token, session, viewer, payload, video_id=None):
    with store.connect() as db:
        # The writer lock prevents revocation/source changes between authorization and storage.
        db.execute("BEGIN IMMEDIATE")
        access = (sharing.authorized_video(token, session, video_id) if video_id
                  else sharing.authorized_view(token, session))
        share = access["share"]
        if share.get("folder_id") is not None and video_id is None:
            raise sharing.ShareError(404, "請先選取分享影片。")
        video = db.execute(
            "SELECT id, title, duration_ms FROM videos WHERE id = ? AND owner = ? "
            "AND media_key IS NOT NULL AND media_key != ''", (share["video_id"], share["owner"]),
        ).fetchone()
        if video is None:
            raise sharing.ShareError(410, "這部影片已不在此分享範圍。")
        owner = access.get("viewer_email") or viewer or ""
        scope = _hash("share", share["id"], sharing._hash(session), owner)
        return _record(db, video, owner, scope, payload, share["id"])


_COMMON = ("id", "type", "owner", "viewer_type", "created_at", "updated_at", "status", "video_id", "video_title", "share_id")
_DETAILS = {
    "watch": ("session_id", "position", "duration", "watch_seconds", "progress"),
    "login": ("ip_address", "device_type", "reason", "risk", "_user_agent"),
    "ai": ("operation", "kind", "service_name", "model", "input_tokens", "output_tokens", "total_tokens", "duration_ms"),
}
_FIELDS = _COMMON + tuple(field for fields in _DETAILS.values() for field in fields)


def _select(source, expressions):
    return "SELECT " + ", ".join(f"{expressions.get(field, 'NULL')} AS {field}" for field in _FIELDS) + " FROM " + source


def _source():
    watch = {field: "w." + field for field in _COMMON + _DETAILS["watch"] if field not in {"type", "viewer_type", "progress"}}
    watch.update(type="'watch'", owner="CASE WHEN w.owner = '' THEN 'anonymous' ELSE w.owner END",
                 viewer_type="CASE WHEN w.owner = '' THEN 'anonymous' ELSE 'account' END",
                 progress="min(100, w.position * 100.0 / w.duration)")
    login = {"id": "l.id", "type": "'login'", "owner": "l.email", "viewer_type": "'account'",
             "created_at": "l.created_at", "updated_at": "l.created_at", "status": "l.status",
             "video_id": "''", "video_title": "''", "share_id": "''", "_user_agent": "l.user_agent"}
    login.update({field: "l." + field for field in _DETAILS["login"] if field != "_user_agent"})
    ai = {field: "a." + field for field in ("id", "created_at", "status", "video_id") + _DETAILS["ai"] if field != "total_tokens"}
    ai.update(type="'ai'", viewer_type="a.viewer_type", updated_at="a.updated_at", owner="a.owner",
              share_id="a.share_id", video_title="COALESCE(v.title, a.video_title)",
              total_tokens="CASE WHEN a.input_tokens IS NOT NULL AND a.output_tokens IS NOT NULL "
                           "THEN a.input_tokens + a.output_tokens END")
    return "(" + " UNION ALL ".join((_select("video_watch_activity w", watch),
                                      _select("user_login_activity l", login),
                                      _select("ai_activity a LEFT JOIN videos v ON v.id = a.video_id", ai))) + ") activity"


def _filters(query):
    clauses = ["julianday(created_at) >= julianday(?)"]
    args = [(_now() - timedelta(days=RETENTION_DAYS)).isoformat()]
    kind = query.get("type", "")
    if kind not in {"", "watch", "login", "ai"}:
        raise admin.AdminError(400, "活動類型篩選不正確。")
    for field in ("type", "owner", "video_id"):
        if query.get(field):
            value = admin._text(query[field], field, 320 if field == "owner" else 64)
            clauses.append(field + " = ?")
            args.append(value.lower() if field == "owner" else value)
    dates = {}
    for field, comparator in (("from", ">="), ("to", "<")):
        if not query.get(field):
            continue
        value = str(query[field])
        try:
            if not re.fullmatch(r"\d{4}-\d{2}-\d{2}", value):
                raise ValueError()
            date = datetime.strptime(value, "%Y-%m-%d").replace(tzinfo=timezone.utc)
            dates[field] = date
            boundary = date + timedelta(days=1) if field == "to" else date
        except (ValueError, OverflowError):
            raise admin.AdminError(400, "日期請使用 YYYY-MM-DD（UTC）。") from None
        clauses.append(f"julianday(created_at) {comparator} julianday(?)")
        args.append(boundary.isoformat())
    if dates.get("from") and dates.get("to") and dates["from"] > dates["to"]:
        raise admin.AdminError(400, "開始日期不可晚於結束日期。")
    if query.get("q"):
        fields = ("owner", "video_title", "id", "video_id", "operation", "model", "service_name", "ip_address", "device_type", "status")
        clauses.append("(" + " OR ".join(f"{field} LIKE ? ESCAPE '\\'" for field in fields) + ")")
        args.extend([admin._like(query["q"])] * len(fields))
    return clauses, args


def list_records(actor, query, maximum=100):
    if not membership.is_full_admin(actor):
        raise admin.AdminError(403, "只有完整管理員可以檢視使用者活動紀錄。")
    clauses, args = _filters(query)
    limit, offset = admin._page(query, maximum)
    if offset > 2147483647:
        raise admin.AdminError(400, "分頁參數不正確。")
    where = " WHERE " + " AND ".join(clauses)
    with store.connect() as db:
        db.execute("BEGIN")
        source = _source()
        total = db.execute("SELECT COUNT(*) FROM " + source + where, args).fetchone()[0]
        rows = db.execute("SELECT * FROM " + source + where
                          + " ORDER BY julianday(created_at) DESC, type, id DESC LIMIT ? OFFSET ?",
                          (*args, limit, offset)).fetchall()
    items = []
    for row in rows:
        item = {field: row[field] for field in _COMMON + _DETAILS[row["type"]]}
        if row["type"] == "login":
            item["device"] = user_sessions.describe_agent(item.pop("_user_agent"))
        items.append(item)
    return {"items": items, "total": total, "limit": limit, "offset": offset, "retention_days": RETENTION_DAYS}


def export_csv(actor, query):
    result = list_records(actor, {**query, "limit": "10000", "offset": "0"}, maximum=10000)
    fields = _COMMON + tuple(field for field in _FIELDS if field not in _COMMON and field != "_user_agent") + ("browser", "os")
    output = io.StringIO(newline="")
    writer = csv.writer(output)
    writer.writerow(fields)
    for item in result["items"]:
        row = {**item, **{key: item.get("device", {}).get(key, "") for key in ("browser", "os")}}
        values = []
        for field in fields:
            value = "" if row.get(field) is None else str(row[field])
            if value.lstrip().startswith(("=", "+", "-", "@")) or value.startswith(("\t", "\r", "\n")):
                value = "'" + value
            values.append(value)
        writer.writerow(values)
    admin.audit(actor, "logs.export", "activity", f"rows={len(result['items'])}; max=10000")
    return ("\ufeff" + output.getvalue()).encode("utf-8"), result["total"]


def prune():
    cutoff = (_now() - timedelta(days=RETENTION_DAYS)).isoformat()
    with store.connect() as db:
        return {kind: db.execute(f"DELETE FROM {table} WHERE julianday(created_at) < julianday(?)", (cutoff,)).rowcount
                for kind, table in (("watch", "video_watch_activity"), ("ai", "ai_activity"))}
