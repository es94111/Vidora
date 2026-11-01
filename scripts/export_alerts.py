#!/usr/bin/env python3
"""Export the operational alert contract for the Go port.

`internal/alerts` reimplements `vidora/alerts.py`. The vectors come from the
real Python module: the settings defaults and bounds, the settings validators,
pagination, acknowledgement, the webhook URL guard, the private-address table,
the signed delivery payload, the retry backoff, and every collection source.

    .venv/bin/python scripts/export_alerts.py           # write
    .venv/bin/python scripts/export_alerts.py --check    # fail if stale
"""

from __future__ import annotations

import argparse
import hashlib
import hmac
import ipaddress
import json
import os
import sys
import tempfile
from datetime import datetime, timedelta, timezone
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))
os.environ["VIDORA_DATA_DIR"] = tempfile.mkdtemp(prefix="vidora-alerts-fixture-")
os.environ["VIDORA_DATABASE_KEY"] = "13" * 32
os.environ.pop("VIDORA_ALERT_WEBHOOK_SECRET", None)

from vidora import admin, alerts, rate_limits, store  # noqa: E402

OUTPUT = ROOT / "internal" / "alerts" / "testdata" / "alerts.json"
NOW = datetime(2026, 2, 1, 12, 0, tzinfo=timezone.utc)
SECRET = "s3cret"


def outcome(function):
    try:
        return function(), None
    except admin.AdminError as error:
        return None, str(error)


def reset_settings():
    with store.connect() as db:
        db.execute("UPDATE alert_settings SET payload=? WHERE id=1", (json.dumps(alerts.DEFAULTS),))


def clear_tables():
    with store.connect() as db:
        for table in ("ai_usage", "processing_jobs", "videos", "admin_users", "ai_monthly_usage",
                      "api_rate_limit_events", "user_login_activity", "admin_alerts"):
            db.execute("DELETE FROM " + table)


def settings_cases():
    cases = []
    payloads = [
        {"unknown": 1},
        {"enabled": 1},
        {"enabled": "yes"},
        {"failure_min_samples": 0},
        {"failure_min_samples": 20.0},
        {"failure_min_samples": True},
        {"failure_min_samples": 20},
        {"failure_min_samples": "20"},
        {"cooldown_minutes": 10081},
        {"cooldown_minutes": "60"},
        {"webhook_enabled": True},
        {"webhook_url": "http://example.com/hook"},
        {"webhook_url": "https://127.0.0.1/hook"},
        {"webhook_url": "https://example.com/hook"},
        {"webhook_url": "https://example.com/hook", "webhook_enabled": True},
        {"rate_limit_min_samples": 5, "login_risk_min_events": 2},
        {"budget_enabled": False, "quota_percent": 100},
        [],
        None,
    ]
    for payload in payloads:
        reset_settings()
        result, message = outcome(lambda: alerts.save_settings("tester", payload))
        cases.append({"payload": payload, "public": result, "message": message})
    reset_settings()
    os.environ["VIDORA_ALERT_WEBHOOK_SECRET"] = SECRET
    secret, _ = outcome(lambda: alerts.save_settings("tester", {"webhook_url": "https://example.com/hook"}))
    os.environ.pop("VIDORA_ALERT_WEBHOOK_SECRET", None)
    cases.append({"payload": {"webhook_url": "https://example.com/hook", "secret": True},
                  "public": secret, "message": None})
    return cases


def paging_cases():
    filters = [
        {},
        {"page": 0},
        {"page": "x"},
        {"offset": -1},
        {"limit": 0},
        {"limit": 101},
        {"limit": 100},
        {"page_size": "30"},
        {"limit": "10", "page": "2"},
        {"offset": "5", "limit": "10"},
        {"active": "maybe"},
        {"acknowledged": 2},
        {"acknowledged": 0},
        {"kind": "quota", "severity": "warning", "active": False},
        {"active": "true"},
    ]
    cases = []
    for item in filters:
        result, message = outcome(lambda: alerts.list_alerts(item))
        cases.append({
            "filters": item,
            "message": message,
            "page": result and result["page"],
            "page_size": result and result["page_size"],
            "limit": result and result["limit"],
            "offset": result and result["offset"],
            "total": result and result["total"],
        })
    return cases


def ack_cases():
    now = NOW.isoformat()
    with store.connect() as db:
        db.execute("DELETE FROM admin_alerts")
        db.execute("""INSERT INTO admin_alerts
            (id,dedup_key,kind,title,message,severity,metadata,created_at,updated_at,last_notified_at,
             webhook_state,attempts,next_attempt_at)
            VALUES ('alert-1','quota','quota','Quota','Nearing quota.','warning','{"count": 2}',?,?,?,'pending',0,?)""",
                   (now, now, now, now))
    cases = []
    # acknowledge stamps the row with the wall clock; freeze it so the fixture
    # stays reproducible and --check does not fail on every run.
    with mock.patch.object(store, "_now", lambda: now):
        for alert_id, payload in [
            ("alert-1", {"x": 1}),
            ("alert-1", {"acknowledged": 1}),
            ("alert-1", {"acknowledged": False}),
            ("alert-1", {}),
            ("alert-1", {"acknowledged": True}),
            ("missing", {}),
        ]:
            result, message = outcome(lambda: alerts.acknowledge("tester", alert_id, payload))
            cases.append({
                "id": alert_id,
                "payload": payload,
                "message": message,
                "acknowledged_at": result and result["acknowledged_at"],
                "acknowledged_by": result and result["acknowledged_by"],
            })
    return cases


URL_CASES = [
    "https://example.com/hook",
    "https://example.com",
    "https://example.com:443/hook",
    "https://8.8.8.8/hook",
    "https://[2606:4700::1111]/hook",
    "https://example.com/hook?",
    "https://example.com/hook#",
    "https://example.com\\hook",
    "http://example.com/hook",
    "https://user@example.com/hook",
    "https://user:pass@example.com/hook",
    "https://example.com/hook?a=1",
    "https://example.com/hook#frag",
    "https://example.com:8443/hook",
    "https://localhost/hook",
    "https://example.localhost/hook",
    "https://metadata.google.internal/computeMetadata/v1",
    "https://127.0.0.1/hook",
    "https://[::1]/hook",
    "https://10.0.0.1/hook",
    "https://100.64.0.1/hook",
    "https://169.254.169.254/latest/meta-data",
    "https://[::ffff:169.254.169.254]/hook",
    "https://192.0.2.10/hook",
    "https://example.com/a b",
    "https://example.com/" + "a" * 2040,
    "",
    "https://",
    "example.com/hook",
]


def url_cases():
    cases = []
    for value in URL_CASES:
        parsed, message = outcome(lambda: alerts._url(value))
        cases.append({
            "url": value,
            "message": message,
            "host": parsed and parsed.hostname,
            "path": parsed and (parsed.path or "/"),
        })
    return cases


ADDRESSES = [
    "8.8.8.8", "1.1.1.1", "127.0.0.1", "10.0.0.1", "192.168.1.1", "172.16.0.1",
    "169.254.1.1", "100.64.0.1", "192.0.2.1", "198.51.100.1", "203.0.113.1",
    "198.18.0.1", "192.0.0.1", "192.0.0.170", "224.0.0.1", "240.0.0.1",
    "255.255.255.255", "0.0.0.0",
    "::1", "::", "2001:db8::1", "fe80::1", "fc00::1", "fec0::1", "2001:2::1",
    "2001:10::1", "100::1", "2002::1", "64:ff9b::1", "3fff::1", "ff00::1",
    "::ffff:8.8.8.8", "::ffff:169.254.169.254", "2606:4700::1111",
]


def address_cases():
    cases = []
    for value in ADDRESSES:
        address = ipaddress.ip_address(value)
        cases.append({
            "address": value,
            "is_global": bool(address.is_global),
            "global": bool(alerts._global(address)),
        })
    return cases


def delivery_cases():
    row = {"id": "alert-1", "kind": "quota", "severity": "critical", "occurrences": 3,
           "last_notified_at": NOW.isoformat()}
    body = json.dumps({"id": row["id"], "kind": row["kind"], "severity": row["severity"],
                       "occurred_at": row["last_notified_at"], "occurrence": row["occurrences"]},
                      sort_keys=True, separators=(",", ":")).encode()
    timestamp = str(int(NOW.timestamp()))
    signature = "sha256=" + hmac.new(SECRET.encode(), timestamp.encode() + b"." + body,
                                     hashlib.sha256).hexdigest()
    return {
        "body": body.decode(),
        "timestamp": timestamp,
        "idempotency_key": row["id"] + ":" + str(row["occurrences"]),
        "signature": signature,
    }


def backoff_cases():
    return [{"attempts": attempts,
             "delay_seconds": min(3600, 60 * 2 ** (attempts - 1))} for attempts in range(1, 8)]


def seed_failure(statuses, minutes=5):
    with store.connect() as db:
        for index, status in enumerate(statuses):
            created = (NOW - timedelta(minutes=minutes)).isoformat()
            db.execute("""INSERT INTO ai_usage (id,owner,service_id,service_name,kind,model,operation,
                status,created_at,finished_at) VALUES (?,?,?,?,?,?,?,?,?,?)""",
                       (f"usage-{index}", "owner@example.com", "svc", "Service", "summary", "m",
                        "summary", status, created, created))


def seed_jobs(rows):
    with store.connect() as db:
        for index, (status, minutes) in enumerate(rows):
            updated = (NOW - timedelta(minutes=minutes)).isoformat()
            db.execute("""INSERT INTO videos (id,title,settings_json,created_at)
                VALUES (?,?,?,?)""", (f"video-{index}", "Video", "{}", updated))
            db.execute("""INSERT INTO processing_jobs (id,video_id,status,step,created_at,updated_at)
                VALUES (?,?,?,?,?,?)""",
                       (f"job-{index}", f"video-{index}", status, "download", updated, updated))


def seed_accounts(rows):
    with store.connect() as db:
        for index, (email, enabled, limit, requests) in enumerate(rows):
            stamp = NOW.isoformat()
            db.execute("""INSERT INTO admin_users (email,display_name,enabled,source,monthly_limit,
                created_at,updated_at) VALUES (?,?,?,'database',?,?,?)""",
                       (email, "", enabled, limit, stamp, stamp))
            if requests is not None:
                db.execute("INSERT INTO ai_monthly_usage (owner,month,requests) VALUES (?,?,?)",
                           (email, NOW.strftime("%Y-%m"), requests))


def seed_rate_limit(rows):
    with store.connect() as db:
        for index, (outcome, actor, minutes) in enumerate(rows):
            created = (NOW - timedelta(minutes=minutes)).isoformat()
            db.execute("""INSERT INTO api_rate_limit_events (id,category,actor,peer,path,outcome,created_at)
                VALUES (?,?,?,?,?,?,?)""",
                       (f"event-{index}", "download", actor, "", "/api", outcome, created))


def seed_login(rows):
    with store.connect() as db:
        for index, (risk, flags, minutes) in enumerate(rows):
            created = (NOW - timedelta(minutes=minutes)).isoformat()
            db.execute("""INSERT INTO user_login_activity (id,email,created_at,status,risk,flags)
                VALUES (?,?,?,'success',?,?)""",
                       (f"login-{index}", "owner@example.com", created, risk, json.dumps(flags)))


def collect_case(name, overrides, seed, before=None):
    clear_tables()
    if seed:
        seed()
    if before:
        before()
    settings = {**alerts.DEFAULTS, **overrides}
    with store.connect() as db:
        candidates, evaluated = alerts._collect(db, settings, NOW)
    return {
        "name": name,
        "settings": overrides,
        "candidates": [
            {"key": item[0], "kind": item[1], "title": item[2], "message": item[3],
             "severity": item[4], "metadata": item[5]} for item in candidates
        ],
        "evaluated": sorted(evaluated),
    }


def rename_rate_limit_away():
    with store.connect() as db:
        db.execute("ALTER TABLE api_rate_limit_events RENAME TO tmp_rate_limit_events")


def collect_cases():
    cases = [
        collect_case("failure-under-min", {}, lambda: seed_failure(["success"] * 8 + ["error"])),
        collect_case("failure-at-threshold", {}, lambda: seed_failure(["success"] * 8 + ["error"] * 2)),
        collect_case("failure-below-threshold", {},
                     lambda: seed_failure(["success"] * 9 + ["error"] * 1)),
        collect_case("failure-disabled", {"failure_enabled": False},
                     lambda: seed_failure(["error"] * 10)),
        collect_case("failure-old-samples", {}, lambda: seed_failure(["error"] * 10, minutes=120)),
        collect_case("stuck-none", {}, lambda: seed_jobs([("succeeded", 90), ("queued", 5)])),
        collect_case("stuck-two", {}, lambda: seed_jobs([("queued", 45), ("running", 90), ("running", 5)])),
        collect_case("stuck-disabled", {"stuck_enabled": False}, lambda: seed_jobs([("queued", 90)])),
        collect_case("quota-under", {}, lambda: seed_accounts([
            ("a@example.com", 1, 100, 50), ("b@example.com", 1, None, 5), ("c@example.com", 0, 100, 100)])),
        collect_case("quota-warning", {}, lambda: seed_accounts([
            ("a@example.com", 1, 100, 80), ("b@example.com", 1, 100, 10)])),
        collect_case("quota-exceeded", {}, lambda: seed_accounts([("a@example.com", 1, 100, 120)])),
        collect_case("quota-zero-limit", {}, lambda: seed_accounts([("a@example.com", 1, 0, None)])),
        collect_case("quota-disabled", {"quota_enabled": False},
                     lambda: seed_accounts([("a@example.com", 1, 100, 100)])),
        collect_case("rate-limit-below", {}, lambda: seed_rate_limit([("blocked", "a", 1)] * 9)),
        collect_case("rate-limit-hit", {}, lambda: seed_rate_limit(
            [("blocked", "a", 1)] * 6 + [("blocked", "b", 14)] * 4 + [("blocked", "c", 20), ("allowed", "a", 1)])),
        collect_case("rate-limit-disabled", {"rate_limit_enabled": False},
                     lambda: seed_rate_limit([("blocked", "a", 1)] * 20)),
        collect_case("login-risk-none", {}, lambda: seed_login([("normal", [], 1)])),
        collect_case("login-risk-travel", {},
                     lambda: seed_login([("high", ["impossible_travel", "new_device"], 2),
                                         ("high", ["new_network"], 3), ("warning", [], 4)])),
        collect_case("login-risk-flag", {}, lambda: seed_login([("high", ["new_device"], 5)])),
        collect_case("login-risk-disabled", {"login_risk_enabled": False},
                     lambda: seed_login([("high", ["impossible_travel"], 1)])),
    ]
    cases.append(collect_case(
        "diagnostic-rate-limit", {}, None,
        before=rename_rate_limit_away))
    with store.connect() as db:
        db.execute("ALTER TABLE tmp_rate_limit_events RENAME TO api_rate_limit_events")
    return cases


def build():
    store.initialize()
    clear_tables()
    data = {
        "defaults": alerts.DEFAULTS,
        "bounds": {key: list(value) for key, value in alerts.BOUNDS.items()},
        "settings": settings_cases(),
        "paging": paging_cases(),
        "acknowledge": ack_cases(),
        "urls": url_cases(),
        "addresses": address_cases(),
        "collect": collect_cases(),
        "delivery": delivery_cases(),
        "backoff": backoff_cases(),
    }
    clear_tables()
    return data


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    data = build()
    serialized = json.dumps(data, ensure_ascii=False, sort_keys=True, indent=1) + "\n"
    if args.check:
        if not OUTPUT.exists() or OUTPUT.read_text(encoding="utf-8") != serialized:
            print(f"{OUTPUT} is stale; rerun scripts/export_alerts.py")
            return 1
        print(f"{OUTPUT} is current")
        return 0
    OUTPUT.parent.mkdir(parents=True, exist_ok=True)
    OUTPUT.write_text(serialized, encoding="utf-8")
    print(f"wrote {OUTPUT}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
