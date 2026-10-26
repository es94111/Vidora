"""Per-account sign-in history with lightweight anomaly detection.

Only successful and account-specific failed sign-ins are stored. Records keep
the address, browser and approximate location long enough for the account owner
to review them, then the regular maintenance tick deletes them.
"""
import json
import math
import uuid
from datetime import datetime, timedelta, timezone

from . import geoip, store, user_sessions

RETENTION_DAYS = 90
LOOKBACK_DAYS = 30
EVENT_LIMIT = 50
SHORT_WINDOW_MINUTES = 15
TRAVEL_WINDOW_HOURS = 24
MANY_IP_THRESHOLD = 3
FAILED_ATTEMPT_THRESHOLD = 5
TRAVEL_MIN_KM = 500
TRAVEL_MAX_KMH = 900
STATUSES = ("success", "failed")


def install_schema(db):
    db.execute("""CREATE TABLE IF NOT EXISTS user_login_activity (
        id TEXT PRIMARY KEY,
        email TEXT NOT NULL,
        created_at TEXT NOT NULL,
        ip_address TEXT NOT NULL DEFAULT '',
        user_agent TEXT NOT NULL DEFAULT '',
        device_type TEXT NOT NULL DEFAULT '',
        status TEXT NOT NULL CHECK(status IN ('success', 'failed')),
        reason TEXT NOT NULL DEFAULT '',
        country TEXT NOT NULL DEFAULT '',
        region TEXT NOT NULL DEFAULT '',
        city TEXT NOT NULL DEFAULT '',
        latitude REAL,
        longitude REAL,
        device_hash TEXT NOT NULL DEFAULT '',
        network TEXT NOT NULL DEFAULT '',
        risk TEXT NOT NULL DEFAULT 'normal' CHECK(risk IN ('normal', 'warning', 'high')),
        flags TEXT NOT NULL DEFAULT '[]'
    )""")
    db.execute("CREATE INDEX IF NOT EXISTS user_login_activity_email "
               "ON user_login_activity(email, created_at)")
    db.execute("CREATE INDEX IF NOT EXISTS user_login_activity_risk "
               "ON user_login_activity(risk, created_at)")


def _timestamp(value):
    if value is None:
        return datetime.now(timezone.utc)
    if isinstance(value, str):
        value = datetime.fromisoformat(value)
    if value.tzinfo is None:
        value = value.replace(tzinfo=timezone.utc)
    return value.astimezone(timezone.utc)


def _location(geo):
    geo = geo or geoip._empty()
    return {
        "country": str(geo.get("country") or "")[:120],
        "region": str(geo.get("region") or "")[:120],
        "city": str(geo.get("city") or "")[:120],
        "latitude": geo.get("latitude"),
        "longitude": geo.get("longitude"),
    }


def _label(row):
    primary = row["city"] or row["region"]
    parts = [part for part in (primary, row["country"]) if part]
    return " · ".join(parts)


def _distance_km(lat1, lon1, lat2, lon2):
    radius = 6371.0
    phi1, phi2 = math.radians(lat1), math.radians(lat2)
    delta_phi = math.radians(lat2 - lat1)
    delta_lambda = math.radians(lon2 - lon1)
    value = (math.sin(delta_phi / 2) ** 2
             + math.cos(phi1) * math.cos(phi2) * math.sin(delta_lambda / 2) ** 2)
    return radius * 2 * math.atan2(math.sqrt(value), math.sqrt(1 - value))


def _known_device(db, email, device_hash):
    if not device_hash:
        return True
    row = db.execute(
        "SELECT 1 FROM user_login_activity WHERE email = ? AND status = 'success' "
        "AND device_hash = ? LIMIT 1",
        (email, device_hash),
    ).fetchone()
    if row:
        return True
    for session in db.execute(
        "SELECT user_agent FROM user_sessions WHERE email = ? AND revoked_at IS NULL",
        (email,),
    ).fetchall():
        if user_sessions.agent_hash(session["user_agent"]) == device_hash:
            return True
    return False


def _recent(db, email, since):
    return db.execute(
        "SELECT * FROM user_login_activity WHERE email = ? "
        "AND julianday(created_at) >= julianday(?) ORDER BY created_at DESC LIMIT 100",
        (email, since.isoformat()),
    ).fetchall()


def _impossible_travel(rows, now, latitude, longitude):
    if latitude is None or longitude is None:
        return False
    for row in rows:
        if row["status"] != "success" or row["latitude"] is None or row["longitude"] is None:
            continue
        try:
            previous = _timestamp(row["created_at"])
        except (TypeError, ValueError):
            continue
        seconds = (now - previous).total_seconds()
        if seconds <= 0 or seconds > TRAVEL_WINDOW_HOURS * 3600:
            continue
        distance = _distance_km(row["latitude"], row["longitude"], latitude, longitude)
        if distance >= TRAVEL_MIN_KM and distance / (seconds / 3600) > TRAVEL_MAX_KMH:
            return True
        return False
    return False


def _flags(db, rows, email, status, ip_address, device_hash, network, now, geo, previous_success):
    flags = []
    if status == "success" and not _known_device(db, email, device_hash):
        flags.append("new_device")
    if (status == "success" and network and previous_success
            and previous_success["network"] and previous_success["network"] != network):
        flags.append("new_network")
    if status == "success" and _impossible_travel(rows, now, geo.get("latitude"), geo.get("longitude")):
        flags.append("impossible_travel")
    addresses = {row["ip_address"] for row in rows if row["ip_address"]}
    if ip_address:
        addresses.add(ip_address)
    if len(addresses) >= MANY_IP_THRESHOLD:
        flags.append("many_ips")
    if status == "failed":
        failures = sum(1 for row in rows if row["status"] == "failed") + 1
        if failures >= FAILED_ATTEMPT_THRESHOLD:
            flags.append("repeated_failures")
    return flags


def _risk(flags):
    if {"impossible_travel", "many_ips", "repeated_failures"} & set(flags):
        return "high"
    if "new_device" in flags:
        return "warning"
    return "normal"


def record(email, status, reason="", ip_address="", user_agent="", geo=None, now=None):
    """Store one event and return its public payload, or None when unusable."""
    email = str(email or "").strip().lower()[:320]
    if not email or status not in STATUSES:
        return None
    now = _timestamp(now)
    ip_address = user_sessions.clean_ip(ip_address)
    user_agent = user_sessions.clean_user_agent(user_agent)
    if geo is None:
        geo = geoip.describe(ip_address)
    location = _location(geo)
    device_hash = user_sessions.agent_hash(user_agent)
    network = user_sessions.network(ip_address)
    since = now - timedelta(minutes=SHORT_WINDOW_MINUTES)
    travel_since = now - timedelta(hours=TRAVEL_WINDOW_HOURS)
    event_id = uuid.uuid4().hex
    with store.connect() as db:
        rows = _recent(db, email, since)
        previous_success = db.execute(
            "SELECT * FROM user_login_activity WHERE email = ? AND status = 'success' "
            "ORDER BY created_at DESC LIMIT 1",
            (email,),
        ).fetchone()
        # Travel checks need a longer window than the burst counters.
        travel_rows = _recent(db, email, travel_since) if travel_since < since else rows
        flags = _flags(db, travel_rows if status == "success" else rows, email, status, ip_address,
                       device_hash, network, now, geo, previous_success)
        risk = _risk(flags)
        db.execute(
            "INSERT INTO user_login_activity(id, email, created_at, ip_address, user_agent, device_type, "
            "status, reason, country, region, city, latitude, longitude, device_hash, network, risk, flags) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (event_id, email, now.isoformat(), ip_address, user_agent,
             user_sessions.describe_agent(user_agent)["device"], status, str(reason or "")[:120],
             location["country"], location["region"], location["city"],
             location["latitude"], location["longitude"], device_hash, network, risk,
             json.dumps(flags)),
        )
    device = user_sessions.describe_agent(user_agent)
    return {
        "id": event_id,
        "created_at": now.isoformat(),
        "ip_address": ip_address,
        "user_agent": user_agent,
        "device": device,
        "device_type": device["device"],
        "status": status,
        "reason": str(reason or "")[:120],
        "location": {**location, "label": _label(location)},
        "risk": risk,
        "flags": flags,
    }


def record_success(email, ip_address="", user_agent="", geo=None, now=None):
    return record(email, "success", "", ip_address, user_agent, geo=geo, now=now)


def record_failure(email, reason, ip_address="", user_agent="", geo=None, now=None):
    return record(email, "failed", reason, ip_address, user_agent, geo=geo, now=now)


def _payload(row):
    flags = []
    try:
        value = json.loads(row["flags"])
        if isinstance(value, list):
            flags = [str(item) for item in value]
    except (TypeError, ValueError):
        pass
    device = user_sessions.describe_agent(row["user_agent"])
    return {
        "id": row["id"],
        "created_at": row["created_at"],
        "ip_address": row["ip_address"] or "",
        "user_agent": row["user_agent"] or "",
        "device": device,
        "device_type": row["device_type"] or device["device"],
        "status": row["status"],
        "reason": row["reason"] or "",
        "location": {
            "label": _label(row),
            "country": row["country"] or "",
            "region": row["region"] or "",
            "city": row["city"] or "",
            "latitude": row["latitude"],
            "longitude": row["longitude"],
        },
        "risk": row["risk"],
        "flags": flags,
    }


def list_for(email, days=LOOKBACK_DAYS, limit=EVENT_LIMIT):
    try:
        days = min(max(int(days), 1), RETENTION_DAYS)
    except (TypeError, ValueError):
        days = LOOKBACK_DAYS
    try:
        limit = min(max(int(limit), 1), 200)
    except (TypeError, ValueError):
        limit = EVENT_LIMIT
    since = datetime.now(timezone.utc) - timedelta(days=days)
    with store.connect() as db:
        rows = db.execute(
            "SELECT * FROM user_login_activity WHERE email = ? "
            "AND julianday(created_at) >= julianday(?) ORDER BY created_at DESC LIMIT ?",
            (str(email or "").strip().lower(), since.isoformat(), limit),
        ).fetchall()
    return [_payload(row) for row in rows]


def summary(email, days=LOOKBACK_DAYS):
    since = datetime.now(timezone.utc) - timedelta(days=max(int(days), 1))
    with store.connect() as db:
        row = db.execute(
            "SELECT COUNT(*) AS total, "
            "SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END) AS failed, "
            "SUM(CASE WHEN risk = 'high' THEN 1 ELSE 0 END) AS high_risk "
            "FROM user_login_activity WHERE email = ? AND julianday(created_at) >= julianday(?)",
            (str(email or "").strip().lower(), since.isoformat()),
        ).fetchone()
    return {"total": int(row["total"] or 0), "failed": int(row["failed"] or 0),
            "high_risk": int(row["high_risk"] or 0)}


def prune(days=RETENTION_DAYS):
    with store.connect() as db:
        return db.execute(
            "DELETE FROM user_login_activity WHERE julianday(created_at) < julianday('now', ?)",
            (f"-{int(days)} days",),
        ).rowcount
