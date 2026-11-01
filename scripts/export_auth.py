"""Baseline for the Go port of the authentication layer (PR-07).

Emits one JSON document describing how Python answers a table of cases; the Go
golden tests replay the same cases through internal/auth, internal/access and
internal/account. The most important case is the first one: a cookie minted by
Python must verify in Go without forcing anybody to sign in again.

    PATH=/opt/homebrew/bin:$PATH .venv/bin/python scripts/export_auth.py
"""
import base64
import hashlib
import hmac
import json
import os
import sys
import uuid
import tempfile
from unittest import mock

os.environ.setdefault("VIDORA_DATA_DIR", tempfile.mkdtemp(prefix="vidora-auth-export-"))
os.environ.setdefault("VIDORA_DATABASE_KEY", "0" * 63 + "1")

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

from vidora import (  # noqa: E402
    access, auth, login_activity, login_limits, rate_limits, store, user_sessions,
)

SESSION_SECRET = "0123456789abcdef0123456789abcdef"
JTI = "9c799a3cf43642348187291af2a95675"

ALLOWED_EMAIL = "member@example.com"
ISSUED_AT = 1700000000

BASE_ENV = {
    "VIDORA_GOOGLE_CLIENT_ID": "client-id.apps.googleusercontent.com",
    "VIDORA_GOOGLE_CLIENT_SECRET": "client-secret",
    "VIDORA_GOOGLE_REDIRECT_URI": "https://app.example.com/auth/google/callback",
    "VIDORA_SESSION_SECRET": SESSION_SECRET,
    "VIDORA_AUTH_ALLOWED_EMAILS": ALLOWED_EMAIL,
    "VIDORA_ADMIN_EMAILS": "admin@example.com",
    "VIDORA_OPERATOR_EMAILS": "operator@example.com",
    "VIDORA_VIEWER_EMAILS": "viewer@example.com",
}


class FrozenClock:
    """Only the two calls vidora.auth makes on the time module."""

    def __init__(self, value):
        self.value = value

    def time(self):
        return self.value

    def monotonic(self):
        return self.value


def b64(data):
    return base64.urlsafe_b64encode(data).decode("ascii").rstrip("=")


def sign(encoded, secret=SESSION_SECRET):
    signature = hmac.new(secret.encode("utf-8"), encoded.encode("ascii"), hashlib.sha256).digest()
    return f"{encoded}.{b64(signature)}"


def forge(payload, secret=SESSION_SECRET):
    body = json.dumps(payload, separators=(",", ":")).encode("utf-8")
    return sign(b64(body), secret)


def reset_sessions():
    with store.connect() as db:
        db.execute("DELETE FROM revoked_sessions")
        db.execute("DELETE FROM revoked_accounts")
        db.execute("DELETE FROM user_sessions")


def read_at(token, now):
    with mock.patch.object(auth, "time", FrozenClock(now)):
        return auth.read_session(token)


def session_result(token, now):
    session = read_at(token, now)
    if session is None:
        return {"valid": False}
    return {
        "valid": True,
        "email": session["email"],
        "sub": session["sub"],
        "jti": session["jti"],
        "issued_at": session["issued_at"],
        "expires_at": session["expires_at"],
    }


def mint(email=ALLOWED_EMAIL, subject="google-subject-1", issued=ISSUED_AT, jti=JTI):
    # The session id is random in production, so the fixture pins it: otherwise
    # the token, its fingerprint and every revocation case would change on each
    # run and --check could never pass.
    with mock.patch.object(auth, "time", FrozenClock(issued)), \
            mock.patch.object(auth.uuid, "uuid4", lambda: uuid.UUID(hex=jti)):
        return auth.create_session(email, subject)


def build_session():
    reset_sessions()
    token = mint()
    with mock.patch.object(auth, "time", FrozenClock(ISSUED_AT)):
        payload = json.loads(base64.urlsafe_b64decode(token.split(".", 1)[0] + "=="))
    cases = []

    def seed(setup):
        with store.connect() as db:
            db.execute("DELETE FROM revoked_sessions")
            db.execute("DELETE FROM revoked_accounts")
            for value in setup.get("revoked_sessions", []):
                db.execute(
                    "INSERT INTO revoked_sessions(fingerprint, email, expires_at, revoked_at) "
                    "VALUES (?, ?, ?, ?)",
                    (value, ALLOWED_EMAIL, "2023-11-16T00:13:20.000000+00:00", "2023-11-15T00:00:00.000000+00:00"),
                )
            for email, before in setup.get("revoked_accounts", []):
                db.execute(
                    "INSERT INTO revoked_accounts(email, revoked_before, revoked_at) VALUES (?, ?, ?)",
                    (email, before, "2023-11-15T00:00:00.000000+00:00"),
                )

    def case(name, value, now, setup=None, note=""):
        setup = setup or {}
        seed(setup)
        cases.append({
            "name": name,
            "token": value,
            "now": now,
            "revoked_sessions": setup.get("revoked_sessions", []),
            "revoked_accounts": setup.get("revoked_accounts", []),
            "setup": note,
            "expect": session_result(value, now),
        })

    case("valid", token, ISSUED_AT + 10)
    case("expired_at_ttl", token, ISSUED_AT + auth.SESSION_TTL_SECONDS)
    case("expired_after_ttl", token, ISSUED_AT + auth.SESSION_TTL_SECONDS + 1)
    split = token.split(".", 1)
    case("tampered_signature", split[0] + "." + b64(b"x" * 32), ISSUED_AT + 10)
    case("tampered_payload", forge({**payload, "email": "attacker@example.com"}), ISSUED_AT + 10)
    case("wrong_secret", forge(payload, "ffffffffffffffffffffffffffffffff"), ISSUED_AT + 10)
    case("missing_sub", forge({k: v for k, v in payload.items() if k != "sub"}), ISSUED_AT + 10)
    case("empty_email", forge({**payload, "email": ""}), ISSUED_AT + 10)
    case("no_dot", "not-a-token", ISSUED_AT + 10)
    case("empty", "", ISSUED_AT + 10)
    case("garbage_signature", split[0] + ".!!!!", ISSUED_AT + 10)
    case("not_allowed", mint("stranger@example.com"), ISSUED_AT + 10)
    case("revoked_session", token, ISSUED_AT + 10,
         {"revoked_sessions": [auth.fingerprint(token)]})
    case("account_revoked_same_second", token, ISSUED_AT + 10,
         {"revoked_accounts": [[ALLOWED_EMAIL, ISSUED_AT]]})
    case("account_revoked_later", token, ISSUED_AT + 10,
         {"revoked_accounts": [[ALLOWED_EMAIL, ISSUED_AT + 5]]})
    case("account_revoked_earlier", token, ISSUED_AT + 10,
         {"revoked_accounts": [[ALLOWED_EMAIL, ISSUED_AT - 1]]})

    with mock.patch.object(auth, "time", FrozenClock(ISSUED_AT + 10)):
        allowed = sorted(auth.allowed_emails())
        enabled = auth.enabled()
        validated = auth.validate_config()
    return {
        "secret": SESSION_SECRET,
        "cookie_name": auth.COOKIE_NAME,
        "state_cookie_name": auth.STATE_COOKIE_NAME,
        "session_ttl_seconds": auth.SESSION_TTL_SECONDS,
        "state_ttl_seconds": auth.OAUTH_STATE_TTL_SECONDS,
        "allowed_emails": allowed,
        "enabled": enabled,
        "validate_config": validated,
        "payload": payload,
        "token": token,
        "fingerprint": auth.fingerprint(token),
        "authorization": [
            {"state": state, "select_account": select, "url": auth.build_authorization_url(
                state, select_account=select)}
            for state, select in (("abc123", False), ("abc123", True),
                                  ("a b&c=d", False), ("", True))
        ],
        "sign_in": build_sign_in(),
        "cases": cases,
    }


def build_sign_in():
    cases = []
    identities = [
        ("allowed", {"email": "member@example.com", "sub": "google-subject-1",
                     "email_verified": True}),
        ("allowed_upper", {"email": "MEMBER@example.com", "sub": "google-subject-1",
                           "email_verified": True}),
        ("not_allowed", {"email": "stranger@example.com", "sub": "google-subject-9",
                         "email_verified": True}),
        ("unverified", {"email": "member@example.com", "sub": "google-subject-1",
                        "email_verified": False}),
        ("verified_text", {"email": "member@example.com", "sub": "google-subject-1",
                           "email_verified": "true"}),
        ("missing_sub", {"email": "member@example.com", "email_verified": True}),
        ("empty_email", {"email": "", "sub": "google-subject-1", "email_verified": True}),
    ]
    for name, identity in identities:
        with store.connect() as db:
            db.execute("DELETE FROM user_sessions")
            db.execute("DELETE FROM user_login_activity")
        with mock.patch.object(auth, "time", FrozenClock(ISSUED_AT)):
            token = auth.sign_in_member(identity)
        cases.append({
            "name": name,
            "identity": identity,
            "signed_in": token is not None,
            "email": read_at(token, ISSUED_AT + 10)["email"] if token else "",
        })
    with mock.patch.object(auth, "time", FrozenClock(ISSUED_AT)):
        return {"cases": cases, "subject": "google-subject-1"}


CAPABILITY_SAMPLES = sorted({
    "overview.read", "users.read", "users.write", "services.write", "keys.read", "keys.write",
    "settings.read", "settings.write", "backups.read", "backups.write", "pricing.read",
    "pricing.write", "budgets.read", "budgets.write", "updates.read", "updates.write",
    "exports.read", "logs.read", "jobs.read", "jobs.write", "errors.read", "errors.write",
    "audit.read", "health.read", "alerts.read", "alerts.ack", "usage.read", "costs.read",
    "quality.read", "unknown.capability",
})

ENDPOINT_SAMPLES = [
    ("GET", "updates"), ("GET", "overview"), ("GET", "users"), ("GET", "services"),
    ("GET", "membership/settings"), ("GET", "users/a@example.com/shares"), ("GET", "retention"),
    ("GET", "alerts/settings"), ("GET", "backups/settings"), ("GET", "login-rate-limit"),
    ("GET", "api-rate-limits"), ("GET", "transcription-retries"), ("GET", "web-search"),
    ("GET", "pricing/catalog"), ("GET", "jobs/abc/logs"), ("GET", "export/usage"),
    ("GET", "export/errors"), ("GET", "export/audit"), ("GET", "backups/x/download"),
    ("GET", "unknown"), ("GET", "users/a/b"), ("POST", "membership/settings"),
    ("POST", "users/a/shares/s/revoke"), ("POST", "updates/check"), ("POST", "updates/install"),
    ("POST", "users"), ("POST", "services"), ("POST", "keys"), ("POST", "backups"),
    ("POST", "pricing"), ("POST", "backups/upload"), ("POST", "pricing/sync"),
    ("POST", "retention/cleanup"), ("POST", "services/models"), ("POST", "users/a/revoke-sessions"),
    ("POST", "services/s/test"), ("POST", "services/s/test-transcription"),
    ("POST", "jobs/j/retry"), ("POST", "jobs/j/cancel"), ("POST", "backups/b/validate"),
    ("POST", "backups/b/restore"), ("PUT", "retention"), ("PUT", "alerts/settings"),
    ("PUT", "backups/settings"), ("PUT", "login-rate-limit"), ("PUT", "api-rate-limits"),
    ("PUT", "transcription-retries"), ("PUT", "web-search"), ("PUT", "budgets"),
    ("PUT", "alerts/a1"), ("PUT", "users/a"), ("PUT", "services/s"), ("PUT", "keys/k"),
    ("PUT", "errors/e"), ("PUT", "pricing/p"), ("DELETE", "services/s"), ("DELETE", "keys/k"),
    ("DELETE", "backups/b"), ("DELETE", "pricing/p"), ("DELETE", "users/u"), ("PATCH", "users"),
]

ROLE_EMAILS = {
    "admin": "admin@example.com",
    "operator": "operator@example.com",
    "viewer": "viewer@example.com",
    "member": ALLOWED_EMAIL,
    "unknown": "",
}


def build_capabilities():
    emails = sorted({value.strip().lower() for value in (
        BASE_ENV["VIDORA_ADMIN_EMAILS"] + "," + BASE_ENV["VIDORA_OPERATOR_EMAILS"]
        + "," + BASE_ENV["VIDORA_VIEWER_EMAILS"]
    ).split(",") if value.strip()} | {ALLOWED_EMAIL})
    return {
        "staff_emails": sorted(access.staff_emails()),
        "roles": {name: access.role(email) for name, email in ROLE_EMAILS.items()},
        "capabilities": {name: access.capabilities(email) for name, email in ROLE_EMAILS.items()},
        "matrix": {
            name: {capability: access.can(email, capability) for capability in CAPABILITY_SAMPLES}
            for name, email in ROLE_EMAILS.items()
        },
        "samples": CAPABILITY_SAMPLES,
        "endpoints": [
            {"method": method, "suffix": suffix, "capability": access.endpoint_capability(method, suffix)}
            for method, suffix in ENDPOINT_SAMPLES
        ],
        "masked_emails": {value: access.masked_email(value) for value in emails + ["", "no-at-sign"]},
    }


AGENTS = [
    "",
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/121.0.0.0 Safari/537.36",
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36 Edg/120.0.0.0",
    "Mozilla/5.0 (iPhone; CPU iPhone OS 17_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.1 Mobile/15E148 Safari/604.1",
    "Mozilla/5.0 (iPad; CPU OS 16_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/16.6 Mobile/15E148 Safari/604.1",
    "Mozilla/5.0 (Linux; Android 14; SM-T870) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/119.0.0.0 Safari/537.36",
    "Mozilla/5.0 (Linux; Android 13; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/118.0.0.0 Mobile Safari/537.36",
    "Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
    "Mozilla/5.0 (X11; Linux x86_64; rv:121.0) Gecko/20100101 Firefox/121.0",
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.2 Safari/605.1.15",
    "curl/8.4.0",
    "python-requests/2.31.0",
    "Googlebot/2.1 (+http://www.google.com/bot.html)",
    "  Mozilla/5.0 (Windows NT 10.0)  ",
]

ADDRESSES = [
    "", "203.0.113.5", "2001:db8::1", "::1", "127.0.0.1", "10.1.2.3", "::ffff:203.0.113.5",
    "2001:0db8:0000:0000:0000:0000:0000:0001", "192.168.1.9", "not-an-ip",
]


def build_devices():
    return {
        "agents": [{"user_agent": value, "clean": user_sessions.clean_user_agent(value),
                    "hash": user_sessions.agent_hash(value),
                    "describe": user_sessions.describe_agent(value)} for value in AGENTS],
        "addresses": [{"ip": value, "clean": user_sessions.clean_ip(value),
                       "network": user_sessions.network(value)} for value in ADDRESSES],
    }


REDACT_SAMPLES = [
    "",
    "no secrets here",
    "token=abc123",
    "Authorization: Bearer abc.def",
    "https://app.example.com/s/" + "a" * 43,
    "https://app.example.com/s/" + "a" * 43 + " trailing",
    "https://app.example.com/s/" + "a" * 43 + "/s/" + "b" * 43,
    "https://app.example.com/s/short",
    "password=hunter2 secret=shh",
    "VIDORA_SESSION_SECRET=0123456789abcdef0123456789abcdef",
    "api_key=AKIAIOSFODNN7EXAMPLE",
    "cookie: vidora_session=abc; vidora_oauth_state=def",
]


def build_redact():
    return [{"text": value, "redacted": store.redact(value)} for value in REDACT_SAMPLES]


def seed_login_settings(attempts, window, cooldown):
    with store.connect() as db:
        db.execute("UPDATE login_rate_limit_settings SET attempts=?, window_seconds=?, cooldown_seconds=? WHERE id=1",
                   (attempts, window, cooldown))


def build_login_limits():
    cases = []

    def run(name, settings, steps):
        login_limits._buckets.clear()
        seed_login_settings(*settings)
        results = []
        for step in steps:
            try:
                results.append({"ok": True, "retry_after": login_limits.admit(
                    step["peer"], step["phase"], now=step["now"])})
            except ValueError as error:
                results.append({"ok": False, "error": str(error)})
        cases.append({"name": name, "settings": settings, "steps": steps, "results": results})

    run("burst_then_cooldown", (3, 60, 30), [
        {"peer": "203.0.113.5", "phase": "start", "now": 1000.0},
        {"peer": "203.0.113.5", "phase": "start", "now": 1001.0},
        {"peer": "203.0.113.5", "phase": "start", "now": 1002.0},
        {"peer": "203.0.113.5", "phase": "start", "now": 1003.0},
        {"peer": "203.0.113.5", "phase": "start", "now": 1010.0},
        {"peer": "203.0.113.5", "phase": "start", "now": 1031.0},
    ])
    run("phase_isolation", (2, 60, 30), [
        {"peer": "203.0.113.5", "phase": "start", "now": 2000.0},
        {"peer": "203.0.113.5", "phase": "callback", "now": 2001.0},
        {"peer": "203.0.113.5", "phase": "start", "now": 2002.0},
        {"peer": "203.0.113.5", "phase": "callback", "now": 2003.0},
        {"peer": "203.0.113.5", "phase": "start", "now": 2004.0},
    ])
    run("window_expiry", (2, 60, 30), [
        {"peer": "203.0.113.9", "phase": "start", "now": 3000.0},
        {"peer": "203.0.113.9", "phase": "start", "now": 3060.0},
        {"peer": "203.0.113.9", "phase": "start", "now": 3061.0},
        {"peer": "203.0.113.9", "phase": "start", "now": 3062.0},
    ])
    run("mapped_address", (2, 60, 30), [
        {"peer": "::ffff:198.51.100.7", "phase": "start", "now": 4000.0},
        {"peer": "198.51.100.7", "phase": "start", "now": 4001.0},
        {"peer": "198.51.100.7", "phase": "start", "now": 4002.0},
    ])
    run("invalid_peer", (3, 60, 30), [
        {"peer": "not-an-ip", "phase": "start", "now": 5000.0},
    ])
    seed_login_settings(5, 300, 60)
    return {"cases": cases}


RATE_CASES = [
    {
        "name": "upload_concurrency",
        "settings": {"upload": {"enabled": True, "attempts": 10, "window_seconds": 600,
                                "cooldown_seconds": 120, "concurrency": 2}},
        "steps": [
            {"admit": {"category": "upload", "key": "member@example.com", "peer": "203.0.113.5",
                       "path": "/api/videos/upload", "now": 1000.0}},
            {"admit": {"category": "upload", "key": "member@example.com", "peer": "203.0.113.5",
                       "path": "/api/videos/upload", "now": 1001.0}},
            {"admit": {"category": "upload", "key": "member@example.com", "peer": "203.0.113.5",
                       "path": "/api/videos/upload", "now": 1002.0}},
            {"release": 0},
            {"admit": {"category": "upload", "key": "member@example.com", "peer": "203.0.113.5",
                       "path": "/api/videos/upload", "now": 1123.0}},
        ],
    },
    {
        "name": "ask_attempts",
        "settings": {"ask": {"enabled": True, "attempts": 2, "window_seconds": 300,
                             "cooldown_seconds": 60, "concurrency": 0}},
        "steps": [
            {"admit": {"category": "ask", "key": "member@example.com", "peer": "203.0.113.5",
                       "path": "/api/ask", "now": 2000.0}},
            {"admit": {"category": "ask", "key": "member@example.com", "peer": "203.0.113.5",
                       "path": "/api/ask", "now": 2001.0}},
            {"admit": {"category": "ask", "key": "member@example.com", "peer": "203.0.113.5",
                       "path": "/api/ask", "now": 2002.0}},
            {"admit": {"category": "ask", "key": "member@example.com", "peer": "203.0.113.5",
                       "path": "/api/ask", "now": 2010.0}},
            {"admit": {"category": "ask", "key": "member@example.com", "peer": "203.0.113.5",
                       "path": "/api/ask", "now": 2063.0}},
        ],
    },
    {
        "name": "disabled_and_anonymous",
        "settings": {"import": {"enabled": False, "attempts": 5, "window_seconds": 600,
                                "cooldown_seconds": 120, "concurrency": 1},
                     "admin": {"enabled": True, "attempts": 1, "window_seconds": 60,
                               "cooldown_seconds": 30, "concurrency": 0}},
        "steps": [
            {"admit": {"category": "import", "key": "member@example.com", "peer": "",
                       "path": "/api/import", "now": 3000.0}},
            {"admit": {"category": "admin", "key": "", "peer": "203.0.113.5",
                       "path": "/api/admin/users?token=abc", "now": 3001.0}},
            {"admit": {"category": "admin", "key": "", "peer": "203.0.113.5",
                       "path": "/api/admin/users", "now": 3002.0}},
        ],
    },
]


def build_rate_limits():
    results = []
    for case in RATE_CASES:
        payload = dict(rate_limits.DEFAULTS)
        for name, values in case["settings"].items():
            payload[name] = {**payload[name], **values}
        with store.connect() as db:
            db.execute("UPDATE api_rate_limit_settings SET payload = ? WHERE id = 1",
                       (json.dumps(payload),))
        rate_limits.reset()
        decisions = []
        expected = []
        for step in case["steps"]:
            if "release" in step:
                decisions[step["release"]].release()
                continue
            admit = step["admit"]
            decision = rate_limits.admit(admit["category"], admit["key"], peer=admit["peer"],
                                         path=admit["path"], now=admit["now"])
            decisions.append(decision)
            expected.append({"retry_after": decision.retry_after,
                             "category": decision.category,
                             "concurrent": decision.concurrent})
        results.append({"name": case["name"], "settings": case["settings"],
                        "steps": case["steps"], "results": expected})
    with store.connect() as db:
        db.execute("UPDATE api_rate_limit_settings SET payload = ?",
                   (json.dumps(rate_limits.DEFAULTS),))
    rate_limits.reset()
    return {
        "defaults": rate_limits.DEFAULTS,
        "policies": {
            name: {"title": policy["title"], "description": policy["description"],
                   "concurrency": policy["concurrency"]}
            for name, policy in rate_limits.POLICIES.items()
        },
        "cases": results,
    }


def build_activity_constants():
    return {
        "retention_days": login_activity.RETENTION_DAYS,
        "lookback_days": login_activity.LOOKBACK_DAYS,
        "event_limit": login_activity.EVENT_LIMIT,
        "short_window_minutes": login_activity.SHORT_WINDOW_MINUTES,
        "travel_window_hours": login_activity.TRAVEL_WINDOW_HOURS,
        "many_ip_threshold": login_activity.MANY_IP_THRESHOLD,
        "failed_attempt_threshold": login_activity.FAILED_ATTEMPT_THRESHOLD,
        "travel_min_km": login_activity.TRAVEL_MIN_KM,
        "travel_max_kmh": login_activity.TRAVEL_MAX_KMH,
        "distances": [
            {"points": points, "km": login_activity._distance_km(*points[0], *points[1])}
            for points in (
                [[25.033, 121.5654], [35.6762, 139.6503]],
                [[51.5072, -0.1276], [40.7128, -74.0060]],
                [[0.0, 0.0], [0.0, 0.0]],
                [[1.0, 1.0], [-1.0, -1.0]],
            )
        ],
        "labels": [
            {**item, "label": login_activity._label(item)}
            for item in (
                {"country": "台灣", "region": "台北市", "city": "台北"},
                {"country": "日本", "region": "東京都", "city": ""},
                {"country": "", "region": "", "city": ""},
                {"country": "美國", "region": "", "city": ""},
            )
        ],
    }


def build():
    with mock.patch.dict(os.environ, BASE_ENV, clear=False):
        return {
            "session": build_session(),
            "capabilities": build_capabilities(),
            "devices": build_devices(),
            "redact": build_redact(),
            "login_limits": build_login_limits(),
            "rate_limits": build_rate_limits(),
            "activity": build_activity_constants(),
        }


FIXTURE = os.path.join(ROOT, "internal", "auth", "testdata", "auth.json")


def render():
    return json.dumps(build(), ensure_ascii=False, indent=1, sort_keys=True) + "\n"


def main(argv):
    store.initialize()
    document = render()
    if "--check" in argv:
        try:
            with open(FIXTURE, encoding="utf-8") as handle:
                current = handle.read()
        except OSError as error:
            print(f"missing fixture: {error}", file=sys.stderr)
            return 1
        if current != document:
            print(f"{FIXTURE} is stale; rerun scripts/export_auth.py", file=sys.stderr)
            return 1
        print(f"{FIXTURE} is current")
        return 0
    os.makedirs(os.path.dirname(FIXTURE), exist_ok=True)
    with open(FIXTURE, "w", encoding="utf-8") as handle:
        handle.write(document)
    print(f"wrote {FIXTURE} ({len(document)} bytes)")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
