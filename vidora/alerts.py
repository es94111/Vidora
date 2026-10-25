"""Persistent operational warnings. Call install_schema only from migrations.

Authorization belongs to admin routes. Budget warnings never reserve or deny usage.
Webhook URLs are write-only; signing keys live exclusively in deployment environment.
Defaults returned by get_settings are editable within BOUNDS; budget thresholds belong
exclusively to costs. One persistent row per condition aggregates jobs/accounts and
reminds at cooldown intervals; acknowledgement is reset on a new occurrence.
Delivery is at-least-once (receivers should honor Idempotency-Key), capped at five
attempts per occurrence, ten sends per tick, with a 60-second recoverable lease.
Optional X-Vidora-Signature is sha256 HMAC of timestamp + '.' + exact JSON bytes;
X-Vidora-Timestamp is UTC Unix seconds. No exception or user content is sent.
"""
import hashlib
import hmac
import http.client
import ipaddress
import json
import logging
import os
import socket
from .database import sqlite3
import ssl
import urllib.parse
import uuid
from datetime import datetime, timedelta, timezone

from . import admin, store

LOG = logging.getLogger(__name__)
DEFAULTS = {
    "enabled": True, "failure_enabled": True, "failure_lookback_minutes": 60,
    "failure_threshold_percent": 20, "failure_min_samples": 10,
    "stuck_enabled": True, "stuck_minutes": 30, "quota_enabled": True,
    "quota_percent": 80, "budget_enabled": True,
    "cooldown_minutes": 60, "webhook_enabled": False, "webhook_url": "",
    "rate_limit_enabled": True, "rate_limit_min_samples": 10,
    "login_risk_enabled": True, "login_risk_min_events": 1,
}
BOUNDS = {"failure_lookback_minutes": (1, 10080), "failure_threshold_percent": (1, 100),
          "failure_min_samples": (1, 100000), "stuck_minutes": (1, 10080),
          "quota_percent": (1, 100), "cooldown_minutes": (1, 10080),
          "rate_limit_min_samples": (1, 100000),
          "login_risk_min_events": (1, 1000)}


def install_schema(db):
    for statement in (
        "CREATE TABLE IF NOT EXISTS alert_settings (id INTEGER PRIMARY KEY CHECK(id=1), payload TEXT NOT NULL)",
        """CREATE TABLE IF NOT EXISTS admin_alerts (
            id TEXT PRIMARY KEY, dedup_key TEXT NOT NULL UNIQUE, kind TEXT NOT NULL,
            title TEXT NOT NULL, message TEXT NOT NULL, severity TEXT NOT NULL,
            metadata TEXT NOT NULL, active INTEGER NOT NULL DEFAULT 1,
            created_at TEXT NOT NULL, updated_at TEXT NOT NULL, last_notified_at TEXT NOT NULL,
            occurrences INTEGER NOT NULL DEFAULT 1, acknowledged_at TEXT, acknowledged_by TEXT,
            resolved_at TEXT, webhook_state TEXT NOT NULL DEFAULT 'disabled',
            attempts INTEGER NOT NULL DEFAULT 0, next_attempt_at TEXT, claim_token TEXT,
            claim_until TEXT, delivery_error TEXT, delivered_at TEXT)""",
        "CREATE INDEX IF NOT EXISTS idx_alert_delivery ON admin_alerts(webhook_state,next_attempt_at)",
    ):
        db.execute(statement)
    db.execute("INSERT OR IGNORE INTO alert_settings VALUES (1, ?)", (json.dumps(DEFAULTS),))


def _settings(db):
    row = db.execute("SELECT payload FROM alert_settings WHERE id=1").fetchone()
    if row is None:
        raise RuntimeError("Alert settings migration missing")
    return {**DEFAULTS, **json.loads(row[0])}


def _public(settings):
    result = {key: value for key, value in settings.items() if key != "webhook_url"}
    result["webhook_url_configured"] = bool(settings["webhook_url"])
    result["webhook_secret_ready"] = bool(os.environ.get("VIDORA_ALERT_WEBHOOK_SECRET"))
    return result


def get_settings():
    with store.connect() as db:
        return _public(_settings(db))


def _url(value):
    try:
        if not isinstance(value, str) or len(value) > 2048 or any(ord(c) <= 32 or ord(c) == 127 for c in value):
            raise ValueError()
        parsed = urllib.parse.urlsplit(value)
        if (parsed.scheme != "https" or not parsed.hostname or parsed.username is not None
                or parsed.password is not None or parsed.query or parsed.fragment
                or "?" in value or "#" in value or "\\" in value):
            raise ValueError()
        if parsed.port not in (None, 443):
            raise ValueError()
        host = parsed.hostname
        if host.lower() in {"localhost", "metadata.google.internal"} or host.endswith(".localhost"):
            raise ValueError()
        try:
            address = ipaddress.ip_address(host)
        except ValueError:
            address = None
        if address is not None and not _global(address):
            raise ValueError()
        return parsed
    except (ValueError, TypeError):
        raise admin.AdminError(400, "Webhook must be a public HTTPS URL on port 443 without userinfo, query or fragment.") from None


def _global(address):
    return address.is_global and not address.is_multicast and not address.is_unspecified and not address.is_reserved


def save_settings(actor, payload):
    if not isinstance(payload, dict) or set(payload) - set(DEFAULTS):
        raise admin.AdminError(400, "Unknown alert setting.")
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        settings = _settings(db)
        for key, value in payload.items():
            if isinstance(DEFAULTS[key], bool):
                if not isinstance(value, bool):
                    raise admin.AdminError(400, "Enable flags must be booleans.")
            elif key in BOUNDS:
                lo, hi = BOUNDS[key]
                if type(value) is not int or not lo <= value <= hi:
                    raise admin.AdminError(400, f"{key} must be an integer between {lo} and {hi}.")
            elif key == "webhook_url":
                if value != "":
                    _url(value)
            settings[key] = value
        if settings["webhook_enabled"] and not settings["webhook_url"]:
            raise admin.AdminError(400, "Configure a webhook URL before enabling delivery.")
        db.execute("UPDATE alert_settings SET payload=? WHERE id=1", (json.dumps(settings),))
        admin._audit(db, actor, "alerts.settings", "alerts", json.dumps(sorted(payload)))
    return _public(settings)


def _item(row):
    item = dict(row)
    item["metadata"] = json.loads(item["metadata"])
    item["active"] = bool(item["active"])
    item.pop("claim_token", None)
    item.pop("claim_until", None)
    return item


def list_alerts(filters=None):
    filters = filters or {}
    try:
        size = int(filters.get("limit", filters.get("page_size", 25)))
        page = int(filters.get("page", 1))
        offset = int(filters.get("offset", (page - 1) * size))
        if page < 1 or offset < 0 or not 1 <= size <= 100:
            raise ValueError()
    except (ValueError, TypeError):
        raise admin.AdminError(400, "Invalid pagination.") from None
    clauses, args = [], []
    for key in ("kind", "severity"):
        if filters.get(key):
            clauses.append(key + "=?")
            args.append(str(filters[key]))
    for key in ("active", "acknowledged"):
        if key in filters:
            value = filters[key]
            if value not in (True, False, "true", "false", "1", "0"):
                raise admin.AdminError(400, "Invalid alert filter.")
            yes = value in (True, "true", "1")
            clauses.append(("active=" + str(int(yes))) if key == "active" else
                           ("acknowledged_at IS NOT NULL" if yes else "acknowledged_at IS NULL"))
    where = " WHERE " + " AND ".join(clauses) if clauses else ""
    with store.connect() as db:
        total = db.execute("SELECT COUNT(*) FROM admin_alerts" + where, args).fetchone()[0]
        rows = db.execute("SELECT * FROM admin_alerts" + where + " ORDER BY updated_at DESC,id LIMIT ? OFFSET ?",
                          (*args, size, offset)).fetchall()
    return {"items": [_item(row) for row in rows], "total": total, "page": page, "page_size": size, "limit": size, "offset": offset}


def acknowledge(actor, alert_id, payload):
    if not isinstance(payload, dict) or set(payload) - {"acknowledged"} or payload.get("acknowledged", True) is not True:
        raise admin.AdminError(400, "Only acknowledgement is supported.")
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        row = db.execute("SELECT * FROM admin_alerts WHERE id=?", (alert_id,)).fetchone()
        if not row:
            raise admin.AdminError(404, "Alert not found.")
        if not row["acknowledged_at"]:
            db.execute("UPDATE admin_alerts SET acknowledged_at=?,acknowledged_by=? WHERE id=?",
                       (store._now(), actor, alert_id))
            admin._audit(db, actor, "alerts.acknowledge", alert_id)
        return _item(db.execute("SELECT * FROM admin_alerts WHERE id=?", (alert_id,)).fetchone())


def _now(now=None):
    value = now or datetime.now(timezone.utc)
    if isinstance(value, str):
        value = datetime.fromisoformat(value)
    if value.tzinfo is None:
        value = value.replace(tzinfo=timezone.utc)
    return value.astimezone(timezone.utc)


def _collect(db, settings, now):
    candidates, evaluated = [], set()

    def collect(kind, callback):
        try:
            result = callback()
            candidates.extend(result)
            evaluated.add(kind)
        except (sqlite3.Error, ValueError, TypeError, KeyError, RuntimeError):
            LOG.warning("Alert source unavailable: %s", kind)
            candidates.append(("diagnostic:" + kind, "diagnostic", "Alert evaluation unavailable",
                               "An operational alert source could not be evaluated.", "warning", {"source": kind}))
        else:
            evaluated.add("diagnostic:" + kind)

    def failure():
        if not settings["failure_enabled"]:
            return []
        rows = db.execute("SELECT status,COUNT(*) n FROM ai_usage WHERE julianday(COALESCE(finished_at,created_at)) >= julianday(?) "
                          "AND status IN ('success','error','failed') GROUP BY status",
                          ((now - timedelta(minutes=settings["failure_lookback_minutes"])).isoformat(),)).fetchall()
        counts = {r["status"]: r["n"] for r in rows}
        samples = sum(counts.values())
        errors = counts.get("error", 0) + counts.get("failed", 0)
        if samples >= settings["failure_min_samples"] and errors * 100 >= samples * settings["failure_threshold_percent"]:
            return [("failure", "failure", "AI failure rate elevated", "Completed AI requests exceed the failure threshold.",
                     "warning", {"samples": samples, "failures": errors, "percent": round(errors * 100 / samples, 2)})]
        return []

    def stuck():
        if not settings["stuck_enabled"]:
            return []
        count = db.execute("SELECT COUNT(*) FROM processing_jobs WHERE status IN ('queued','running') "
                           "AND julianday(updated_at) <= julianday(?)",
                           ((now - timedelta(minutes=settings["stuck_minutes"])).isoformat(),)).fetchone()[0]
        return [("stuck", "stuck", "Jobs require attention", "Active jobs have not progressed within the configured interval.",
                 "warning", {"count": count})] if count else []

    def quota():
        if not settings["quota_enabled"]:
            return []
        row = db.execute("SELECT COUNT(*) n,MAX(CASE WHEN COALESCE(m.requests,0)>=u.monthly_limit THEN 1 ELSE 0 END) exceeded "
                         "FROM admin_users u LEFT JOIN ai_monthly_usage m ON m.owner=u.email AND m.month=? "
                         "WHERE u.enabled=1 AND u.monthly_limit IS NOT NULL AND "
                         "COALESCE(m.requests,0)*100 >= u.monthly_limit*?",
                         (now.strftime("%Y-%m"), settings["quota_percent"])).fetchone()
        return [("quota", "quota", "Request quota warning", "Accounts are nearing or have reached their monthly request quota.",
                 "critical" if row["exceeded"] else "warning", {"count": row["n"]})] if row["n"] else []

    def rate_limit():
        if not settings["rate_limit_enabled"]:
            return []
        row = db.execute(
            "SELECT COUNT(*) AS blocked, COUNT(DISTINCT actor) AS actors "
            "FROM api_rate_limit_events WHERE outcome = 'blocked' "
            "AND julianday(created_at) >= julianday(?)",
            ((now - timedelta(minutes=15)).isoformat(),),
        ).fetchone()
        if row["blocked"] < settings["rate_limit_min_samples"]:
            return []
        return [("rate_limit", "rate_limit", "API rate limits triggered",
                 "Expensive or sensitive endpoints rejected repeated requests within the last 15 minutes.",
                 "warning", {"blocked": row["blocked"], "actors": row["actors"]})]

    def login_risk():
        if not settings["login_risk_enabled"]:
            return []
        row = db.execute(
            "SELECT COUNT(*) AS hits, COUNT(DISTINCT email) AS accounts, "
            "MAX(CASE WHEN flags LIKE '%impossible_travel%' THEN 1 ELSE 0 END) AS travel "
            "FROM user_login_activity WHERE risk = 'high' "
            "AND julianday(created_at) >= julianday(?)",
            ((now - timedelta(minutes=15)).isoformat(),),
        ).fetchone()
        if row["hits"] < settings["login_risk_min_events"]:
            return []
        return [("login_risk", "login_risk", "Suspicious sign-in activity detected",
                 "Recent sign-ins matched a high-risk device, location or rate pattern.",
                 "critical" if row["travel"] else "warning",
                 {"events": row["hits"], "accounts": row["accounts"]})]

    collect("failure", failure)
    collect("stuck", stuck)
    collect("quota", quota)
    collect("rate_limit", rate_limit)
    collect("login_risk", login_risk)
    return candidates, evaluated


def evaluate(now=None):
    now = _now(now)
    with store.connect() as db:
        settings = _settings(db)
    budgets, budget_ok = [], True
    if settings["enabled"] and settings["budget_enabled"]:
        try:
            from . import costs
            for item in costs.budget_alerts()[:20]:
                key = hashlib.sha256(str(item["key"]).encode()).hexdigest()
                budgets.append(("budget:" + key, "budget", store.redact(str(item["title"]))[:160],
                                store.redact(str(item["message"]))[:1000],
                                item["severity"] if item["severity"] in ("info", "warning", "critical") else "warning", {}))
        except Exception:
            budget_ok = False
            LOG.warning("Alert source unavailable: budget")
            budgets = [("diagnostic:budget", "diagnostic", "Budget evaluation unavailable",
                        "Budget warnings could not be evaluated.", "warning", {"source": "budget"})]
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        # A settings edit racing collection is evaluated on the next tick, never delivered under stale configuration.
        if settings != _settings(db):
            return {"evaluated": 0}
        candidates, evaluated = _collect(db, settings, now) if settings["enabled"] else ([], set())
        candidates.extend(budgets)
        if budget_ok:
            evaluated.update(("budget", "diagnostic:budget"))
        present = {c[0] for c in candidates}
        timestamp = now.isoformat()
        for row in db.execute("SELECT id,dedup_key,kind FROM admin_alerts WHERE active=1").fetchall():
            source = row["dedup_key"] if row["kind"] == "diagnostic" else row["kind"]
            if (not settings["enabled"] or source in evaluated) and row["dedup_key"] not in present:
                db.execute("UPDATE admin_alerts SET active=0,resolved_at=?,updated_at=? WHERE id=?", (timestamp, timestamp, row["id"]))
        for key, kind, title, message, severity, metadata in candidates:
            row = db.execute("SELECT * FROM admin_alerts WHERE dedup_key=?", (key,)).fetchone()
            leased = row and row["claim_until"] and _now(row["claim_until"]) > now
            notify = not row or (not leased and _now(row["last_notified_at"]) +
                                 timedelta(minutes=settings["cooldown_minutes"]) <= now)
            if row and not notify:
                db.execute("UPDATE admin_alerts SET active=1,resolved_at=NULL,updated_at=?,metadata=?,severity=? WHERE id=?",
                           (timestamp, json.dumps(metadata), severity, row["id"]))
                continue
            state = "pending" if settings["webhook_enabled"] else "disabled"
            db.execute("""INSERT INTO admin_alerts
                (id,dedup_key,kind,title,message,severity,metadata,created_at,updated_at,last_notified_at,webhook_state,next_attempt_at)
                VALUES (?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(dedup_key) DO UPDATE SET
                title=excluded.title,message=excluded.message,severity=excluded.severity,metadata=excluded.metadata,
                active=1,resolved_at=NULL,updated_at=excluded.updated_at,last_notified_at=excluded.last_notified_at,
                occurrences=occurrences+1,acknowledged_at=NULL,acknowledged_by=NULL,webhook_state=excluded.webhook_state,
                next_attempt_at=excluded.next_attempt_at,attempts=0,claim_token=NULL,claim_until=NULL,delivery_error=NULL,delivered_at=NULL""",
                       (str(uuid.uuid4()), key, kind, title, message, severity, json.dumps(metadata), timestamp,
                        timestamp, timestamp, state, timestamp))
    return {"evaluated": len(candidates)}


class _PinnedHTTPS(http.client.HTTPSConnection):
    def connect(self):
        addresses = socket.getaddrinfo(self.host, self.port, type=socket.SOCK_STREAM)
        if not addresses or any(not _global(ipaddress.ip_address(a[4][0])) for a in addresses):
            raise ValueError("Unsafe destination")
        # Connect to the validated numeric address, preserving original hostname for TLS verification/SNI.
        family, socktype, proto, _, address = addresses[0]
        sock = socket.socket(family, socktype, proto)
        try:
            sock.settimeout(self.timeout)
            sock.connect(address)
            self.sock = self._context.wrap_socket(sock, server_hostname=self.host)
        except BaseException:
            sock.close()
            raise


def _send(url, body, headers):
    parsed = _url(url)
    connection = _PinnedHTTPS(parsed.hostname, timeout=5, context=ssl.create_default_context())
    try:
        connection.request("POST", parsed.path or "/", body=body, headers=headers)
        response = connection.getresponse()
        # Neither redirect nor response content is consumed, persisted or followed.
        if not 200 <= response.status < 300:
            raise ValueError("Webhook rejected")
    finally:
        connection.close()


def deliver_due(now=None):
    now = _now(now)
    delivered = 0
    for _ in range(10):
        token = uuid.uuid4().hex
        with store.connect() as db:
            db.execute("BEGIN IMMEDIATE")
            settings = _settings(db)
            if not settings["enabled"] or not settings["webhook_enabled"]:
                break
            db.execute("UPDATE admin_alerts SET webhook_state='failed',claim_token=NULL,claim_until=NULL,"
                       "delivery_error='Webhook delivery attempts exhausted.' WHERE webhook_state='sending' AND attempts>=5 "
                       "AND julianday(claim_until)<=julianday(?)", (now.isoformat(),))
            row = db.execute("SELECT * FROM admin_alerts WHERE active=1 AND webhook_state IN ('pending','sending') AND attempts<5 "
                             "AND julianday(next_attempt_at)<=julianday(?) AND (claim_until IS NULL OR julianday(claim_until)<=julianday(?)) "
                             "ORDER BY next_attempt_at,id LIMIT 1", (now.isoformat(), now.isoformat())).fetchone()
            if not row:
                break
            db.execute("UPDATE admin_alerts SET webhook_state='sending',attempts=attempts+1,claim_token=?,claim_until=? WHERE id=?",
                       (token, (now + timedelta(seconds=60)).isoformat(), row["id"]))
        body = json.dumps({"id": row["id"], "kind": row["kind"], "severity": row["severity"],
                           "occurred_at": row["last_notified_at"], "occurrence": row["occurrences"]},
                          sort_keys=True, separators=(",", ":")).encode()
        timestamp = str(int(now.timestamp()))
        headers = {"Content-Type": "application/json", "X-Vidora-Timestamp": timestamp,
                   "Idempotency-Key": row["id"] + ":" + str(row["occurrences"])}
        secret = os.environ.get("VIDORA_ALERT_WEBHOOK_SECRET", "")
        if secret:
            headers["X-Vidora-Signature"] = "sha256=" + hmac.new(secret.encode(), timestamp.encode() + b"." + body, hashlib.sha256).hexdigest()
        success = False
        try:
            _send(settings["webhook_url"], body, headers)
            success = True
        except Exception:
            LOG.warning("Operational alert webhook delivery failed")
        attempts = row["attempts"] + 1
        with store.connect() as db:
            db.execute("UPDATE admin_alerts SET webhook_state=?,attempts=?,next_attempt_at=?,claim_token=NULL,claim_until=NULL,"
                       "delivery_error=?,delivered_at=? WHERE id=? AND claim_token=?",
                       ("delivered" if success else "failed" if attempts >= 5 else "pending", attempts,
                        (now + timedelta(seconds=min(3600, 60 * 2 ** (attempts - 1)))).isoformat(),
                        None if success else "Webhook delivery failed; destination and response omitted.",
                        now.isoformat() if success else None, row["id"], token))
        delivered += int(success)
    return {"delivered": delivered}


def tick():
    result = evaluate()
    result.update(deliver_due())
    return result
