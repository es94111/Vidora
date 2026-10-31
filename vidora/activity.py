"""Full-admin-only, 90-day activity history, including validated Ask AI questions.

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
EVENTS = {"start": "playing", "heartbeat": "playing", "pause": "paused", "ended": "ended", "seek": "paused"}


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


def install_history_schema(db):
    db.execute("""CREATE TABLE IF NOT EXISTS video_watch_events (
        id TEXT PRIMARY KEY,
        activity_id TEXT NOT NULL REFERENCES video_watch_activity(id) ON DELETE CASCADE,
        sequence INTEGER,
        created_at TEXT NOT NULL,
        received_at TEXT NOT NULL,
        event TEXT NOT NULL CHECK(event IN ('start', 'heartbeat', 'pause', 'ended', 'seek', 'snapshot')),
        position REAL NOT NULL,
        duration REAL NOT NULL,
        watch_seconds REAL NOT NULL,
        UNIQUE(activity_id, sequence)
    )""")
    db.execute("CREATE INDEX IF NOT EXISTS idx_watch_events_activity ON video_watch_events(activity_id, created_at)")
    db.execute("CREATE INDEX IF NOT EXISTS idx_watch_events_received ON video_watch_events(received_at)")
    # Older sessions have only a last-known snapshot, not a reconstructable event history.
    db.execute("INSERT OR IGNORE INTO video_watch_events "
               "SELECT 'snapshot-' || id, id, NULL, updated_at, updated_at, 'snapshot', position, duration, watch_seconds "
               "FROM video_watch_activity WHERE julianday(created_at) >= julianday('now', ?) "
               "AND NOT EXISTS (SELECT 1 FROM video_watch_events e WHERE e.activity_id = video_watch_activity.id)",
               (f'-{RETENTION_DAYS} days',))
    db.execute("""CREATE TABLE IF NOT EXISTS ai_activity_questions (
        activity_id TEXT PRIMARY KEY REFERENCES ai_activity(id) ON DELETE CASCADE,
        request_key TEXT NOT NULL UNIQUE,
        question TEXT NOT NULL,
        snapshot_time_ms INTEGER NOT NULL CHECK(snapshot_time_ms >= 0)
    )""")


class AskActivity:
    """Save an accepted question before inference, independently of personal chat memory."""

    def __init__(self, owner, video_id, *, question, snapshot_time_ms=0, request_id="", share_id="", usage_state=None):
        self.status = self.kind = "retrieval"
        self.done, self.created, self.id = False, False, ""
        self.request_key = _hash("ask", share_id, video_id, owner, request_id or uuid.uuid4().hex)
        try:
            with store.connect() as db:
                db.execute("BEGIN IMMEDIATE")
                previous = db.execute("SELECT activity_id FROM ai_activity_questions WHERE request_key = ?",
                                      (self.request_key,)).fetchone()
                if previous:
                    self.id = previous[0]
                else:
                    self.id, self.created = str(uuid.uuid4()), True
                    video = db.execute("SELECT title FROM videos WHERE id = ?", (video_id,)).fetchone()
                    now = store._now()
                    db.execute(
                        "INSERT INTO ai_activity(id, owner, viewer_type, created_at, updated_at, status, "
                        "video_id, video_title, share_id, operation, kind, service_name, model) "
                        "VALUES (?, ?, ?, ?, ?, 'running', ?, ?, ?, ?, 'retrieval', '', '')",
                        (self.id, owner or "anonymous", "account" if owner else "anonymous", now, now,
                         video_id, video[0] if video else "", share_id, "分享連結提問" if share_id else "ask"),
                    )
                    db.execute("INSERT INTO ai_activity_questions VALUES (?, ?, ?, ?)",
                               (self.id, self.request_key, question, snapshot_time_ms))
        except Exception:
            self.id, self.created = "", False
            print("Unable to record Ask AI question.")
        self.bind(usage_state if usage_state is not None else {})

    def bind(self, state):
        if self.created:
            state["ask_activity_id"] = self.id

    def discard(self):
        self.done = True
        if self.created:
            try:
                with store.connect() as db:
                    db.execute("DELETE FROM ai_activity WHERE id = ?", (self.id,))
            except Exception:
                print("Unable to discard duplicate Ask AI activity.")

    def finish(self, status=None):
        if self.done:
            return
        self.done = True
        if not self.created:
            return
        try:
            with store.connect() as db:
                final_status = status or self.status
                # A refused reservation stays blocked even when Ask AI falls back to retrieval.
                db.execute("UPDATE ai_activity SET status = CASE WHEN status = 'blocked' AND ? = 'error' "
                           "THEN status ELSE ? END, kind = ?, updated_at = ? WHERE id = "
                           "(SELECT activity_id FROM ai_activity_questions WHERE request_key = ?)",
                           (final_status, final_status, self.kind, store._now(), self.request_key))
        except Exception:
            # Never retry or charge an already completed inference because its activity update failed.
            print("Unable to finalize Ask AI activity.")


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
    fields = {"session_id", "event", "position", "duration", "watch_seconds"}
    if not isinstance(payload, dict) or set(payload) not in (fields, fields | {"sequence", "occurred_at"}):
        raise admin.AdminError(400, "觀看事件欄位不正確。")
    if "sequence" in payload:
        if type(payload["sequence"]) is not int or not 0 <= payload["sequence"] < 10000:
            raise admin.AdminError(400, "觀看事件順序不正確。")
        timestamp = _number(payload, "occurred_at", 253402300799000, positive=True) / 1000
        occurred = datetime.fromtimestamp(timestamp, timezone.utc)
        if not _now() - timedelta(seconds=MAX_SESSION_SECONDS) <= occurred <= _now() + timedelta(minutes=5):
            raise admin.AdminError(409, "觀看事件已到期或裝置時間不正確。")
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
    sequence = payload.get("sequence")
    occurred = datetime.fromtimestamp(payload["occurred_at"] / 1000, timezone.utc) if sequence is not None else now
    stamp = occurred.isoformat()
    session_key = _hash(scope_key, video["id"], share_id, session_id)
    old = db.execute("SELECT * FROM video_watch_activity WHERE session_key = ?", (session_key,)).fetchone()
    result = {"recorded": True, "throttled": False, "retention_days": RETENTION_DAYS}
    duplicate = {**result, "recorded": False, "throttled": True}
    if old is not None and sequence is not None:
        previous = db.execute("SELECT * FROM video_watch_events WHERE activity_id = ? AND sequence = ?",
                              (old["id"], sequence)).fetchone()
        if previous:
            if (previous["event"], previous["position"], previous["duration"], previous["watch_seconds"], previous["created_at"]) != (event, position, duration, seconds, stamp):
                raise admin.AdminError(409, "相同觀看事件識別碼不可變更內容。")
            return duplicate
        last = db.execute("SELECT MAX(sequence) FROM video_watch_events WHERE activity_id = ?", (old["id"],)).fetchone()[0]
        if last is None or sequence != last + 1:
            raise admin.AdminError(409, "觀看事件順序不連續，請先重送未送達的事件。")
    if old is None:
        if event != "start" or seconds != 0 or sequence not in (None, 0):
            raise admin.AdminError(409, "請先以零累計秒數開始觀看工作階段。")
        count = db.execute(
            "SELECT COUNT(DISTINCT e.activity_id) FROM video_watch_events e "
            "JOIN video_watch_activity w ON w.id = e.activity_id "
            "WHERE w.scope_key = ? AND e.received_at >= ? AND e.event = 'start' "
            "AND (e.sequence = 0 OR e.sequence IS NULL)",
            (scope_key, (now - timedelta(minutes=1)).isoformat()),
        ).fetchone()[0]
        if count >= 20:
            raise admin.AdminError(429, "觀看工作階段建立過於頻繁，請稍後再試。")
        activity_id = uuid.uuid4().hex
        db.execute(
            "INSERT INTO video_watch_activity(id, session_key, scope_key, session_id, owner, video_id, "
            "video_title, share_id, created_at, updated_at, event, status, position, duration, watch_seconds) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (activity_id, session_key, scope_key, session_id, owner, video["id"], video["title"],
             share_id, stamp, stamp, event, EVENTS[event], position, duration, seconds),
        )
    else:
        elapsed = (occurred - datetime.fromisoformat(old["updated_at"])).total_seconds()
        age = (occurred - datetime.fromisoformat(old["created_at"])).total_seconds()
        if age > MAX_SESSION_SECONDS or elapsed < 0:
            raise admin.AdminError(409, "觀看工作階段已到期，請建立新的識別碼。")
        if (seconds < old["watch_seconds"] or seconds - old["watch_seconds"] > elapsed + 5
                or seconds > age + 5):
            raise admin.AdminError(400, "累計觀看秒數不正確。")
        if old["status"] == "ended":
            if event == "ended" and seconds == old["watch_seconds"]:
                return duplicate
            raise admin.AdminError(409, "觀看工作階段已結束，請建立新的識別碼。")
        if event == "heartbeat" and old["status"] != "playing":
            raise admin.AdminError(409, "請先恢復播放再送出觀看事件。")
        if old["status"] != "playing" and seconds != old["watch_seconds"]:
            raise admin.AdminError(400, "暫停期間不可增加累計觀看秒數。")
        if sequence is None and elapsed < HEARTBEAT_SECONDS and (event == "heartbeat" or event == old["event"]):
            return duplicate
        activity_id = old["id"]
        db.execute(
            "UPDATE video_watch_activity SET updated_at = ?, event = ?, status = ?, position = ?, "
            "duration = ?, watch_seconds = ? WHERE id = ?",
            (stamp, "pause" if event == "seek" else event, EVENTS[event], position, duration, seconds, activity_id),
        )
    db.execute("INSERT INTO video_watch_events VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
               (uuid.uuid4().hex, activity_id, sequence, stamp, now.isoformat(), event, position, duration, seconds))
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
    "watch": ("session_id", "position", "duration", "watch_seconds", "progress", "event_count"),
    "login": ("ip_address", "device_type", "reason", "risk", "_user_agent"),
    "ai": ("operation", "kind", "service_name", "model", "input_tokens", "output_tokens", "total_tokens", "duration_ms", "question", "snapshot_time_ms"),
}
_FIELDS = _COMMON + tuple(field for fields in _DETAILS.values() for field in fields)


def _select(source, expressions):
    return "SELECT " + ", ".join(f"{expressions.get(field, 'NULL')} AS {field}" for field in _FIELDS) + " FROM " + source


def _source():
    watch = {field: "w." + field for field in _COMMON + _DETAILS["watch"] if field not in {"type", "viewer_type", "progress", "event_count"}}
    watch.update(type="'watch'", owner="CASE WHEN w.owner = '' THEN 'anonymous' ELSE w.owner END",
                 viewer_type="CASE WHEN w.owner = '' THEN 'anonymous' ELSE 'account' END",
                 progress="min(100, w.position * 100.0 / w.duration)",
                 event_count="(SELECT COUNT(*) FROM video_watch_events e WHERE e.activity_id = w.id)")
    login = {"id": "l.id", "type": "'login'", "owner": "l.email", "viewer_type": "'account'",
             "created_at": "l.created_at", "updated_at": "l.created_at", "status": "l.status",
             "video_id": "''", "video_title": "''", "share_id": "''", "_user_agent": "l.user_agent"}
    login.update({field: "l." + field for field in _DETAILS["login"] if field != "_user_agent"})
    ai = {field: "a." + field for field in ("id", "created_at", "status", "video_id") + _DETAILS["ai"] if field not in {"total_tokens", "question", "snapshot_time_ms"}}
    ai.update(type="'ai'", viewer_type="a.viewer_type", updated_at="a.updated_at", owner="a.owner",
              share_id="a.share_id", video_title="COALESCE(v.title, a.video_title)",
              question="q.question", snapshot_time_ms="q.snapshot_time_ms",
              total_tokens="CASE WHEN a.input_tokens IS NOT NULL AND a.output_tokens IS NOT NULL "
                           "THEN a.input_tokens + a.output_tokens END")
    return "(" + " UNION ALL ".join((_select("video_watch_activity w", watch),
                                      _select("user_login_activity l", login),
                                      _select("ai_activity a LEFT JOIN videos v ON v.id = a.video_id "
                                              "LEFT JOIN ai_activity_questions q ON q.activity_id = a.id", ai))) + ") activity"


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
        fields = ("owner", "video_title", "id", "video_id", "operation", "model", "service_name", "ip_address", "device_type", "status", "question")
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
                          + " ORDER BY julianday(updated_at) DESC, type, id DESC LIMIT ? OFFSET ?",
                          (*args, limit, offset)).fetchall()
    items = []
    for row in rows:
        item = {field: row[field] for field in _COMMON + _DETAILS[row["type"]]}
        if row["type"] == "login":
            item["device"] = user_sessions.describe_agent(item.pop("_user_agent"))
        items.append(item)
    return {"items": items, "total": total, "limit": limit, "offset": offset, "retention_days": RETENTION_DAYS}


def list_watch_events(actor, identifier, query):
    if not membership.is_full_admin(actor):
        raise admin.AdminError(403, "只有完整管理員可以檢視使用者活動紀錄。")
    limit, offset = admin._page(query, 200)
    if offset > 2147483647:
        raise admin.AdminError(400, "分頁參數不正確。")
    with store.connect() as db:
        db.execute("BEGIN")
        record = db.execute("SELECT id FROM video_watch_activity WHERE id = ? AND julianday(created_at) >= julianday(?)",
                            (identifier, (_now() - timedelta(days=RETENTION_DAYS)).isoformat())).fetchone()
        if record is None:
            raise admin.AdminError(404, "找不到有效的觀看紀錄。")
        total = db.execute("SELECT COUNT(*) FROM video_watch_events WHERE activity_id = ?", (identifier,)).fetchone()[0]
        legacy = db.execute("SELECT 1 FROM video_watch_events WHERE activity_id = ? AND event = 'snapshot' LIMIT 1", (identifier,)).fetchone()
        rows = db.execute("SELECT id, sequence, created_at, received_at, event, position, duration, watch_seconds "
                          "FROM video_watch_events WHERE activity_id = ? ORDER BY julianday(created_at), rowid LIMIT ? OFFSET ?",
                          (identifier, limit, offset)).fetchall()
    return {"items": [dict(row) for row in rows], "total": total, "limit": limit, "offset": offset,
            "history_complete": bool(total and not legacy), "retention_days": RETENTION_DAYS}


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
