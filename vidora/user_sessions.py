"""Signed-in device records shown to account owners."""
import hashlib
import ipaddress
import re

from . import geoip, store

MAX_USER_AGENT = 512
MAX_IP = 64
SESSION_LIMIT = 50


def install_schema(db):
    geoip.install_schema(db)
    db.execute("""CREATE TABLE IF NOT EXISTS user_sessions (
        jti TEXT PRIMARY KEY,
        email TEXT NOT NULL,
        fingerprint TEXT NOT NULL,
        user_agent TEXT NOT NULL DEFAULT '',
        ip_address TEXT NOT NULL DEFAULT '',
        created_at TEXT NOT NULL,
        last_active_at TEXT NOT NULL,
        expires_at TEXT NOT NULL,
        revoked_at TEXT
    )""")
    db.execute("CREATE INDEX IF NOT EXISTS user_sessions_email ON user_sessions(email, revoked_at)")
    db.execute("CREATE INDEX IF NOT EXISTS user_sessions_fingerprint ON user_sessions(fingerprint)")


def clean_user_agent(value):
    text = " ".join(str(value or "").split())
    return text[:MAX_USER_AGENT]


def clean_ip(value):
    return str(value or "").strip()[:MAX_IP]


def agent_hash(user_agent):
    """Hash a version-stripped UA so routine browser updates stay the same device."""
    text = re.sub(r"\d+", "#", clean_user_agent(user_agent).lower())
    return hashlib.sha256(text.encode("utf-8")).hexdigest() if text else ""


def network(ip):
    try:
        address = ipaddress.ip_address(str(ip or "").strip())
    except ValueError:
        return ""
    prefix = 24 if address.version == 4 else 48
    return str(ipaddress.ip_network(f"{address}/{prefix}", strict=False))


def _versioned(user_agent, patterns):
    for name, pattern in patterns:
        match = re.search(pattern, user_agent, re.IGNORECASE)
        if match:
            return name, match.group(1)
    return "", ""


def describe_agent(user_agent):
    text = clean_user_agent(user_agent)
    if not text:
        return {"browser": "未知", "version": "", "os": "未知", "device": "unknown"}
    browser, version = _versioned(text, (
        ("Edge", r"Edg(?:e|A|iOS)?/([\d.]+)"),
        ("Samsung Internet", r"SamsungBrowser/([\d.]+)"),
        ("Opera", r"OPR/([\d.]+)"),
        ("Chrome", r"(?:Chrome|CriOS)/([\d.]+)"),
        ("Firefox", r"(?:Firefox|FxiOS)/([\d.]+)"),
        ("Safari", r"Version/([\d.]+).*Safari"),
    ))
    if not browser:
        if re.search(r"curl/|wget/|python-requests|httpx", text, re.IGNORECASE):
            browser = "命令列工具"
        else:
            browser = "其他"
    if re.search(r"iPhone|iPod", text, re.IGNORECASE):
        operating, device = "iOS", "手機"
    elif re.search(r"iPad", text, re.IGNORECASE):
        operating, device = "iPadOS", "平板"
    elif re.search(r"Android", text, re.IGNORECASE):
        operating = "Android"
        device = "平板" if re.search(r"Tablet|SM-T", text, re.IGNORECASE) else "手機"
    elif re.search(r"Windows NT", text, re.IGNORECASE):
        operating, device = "Windows", "電腦"
    elif re.search(r"Mac OS X|Macintosh", text, re.IGNORECASE):
        operating, device = "macOS", "電腦"
    elif re.search(r"CrOS", text, re.IGNORECASE):
        operating, device = "ChromeOS", "電腦"
    elif re.search(r"Linux", text, re.IGNORECASE):
        operating, device = "Linux", "電腦"
    elif re.search(r"bot|crawler|spider", text, re.IGNORECASE):
        operating, device = "其他", "機器人"
    else:
        operating, device = "其他", "未知"
    return {"browser": browser, "version": version, "os": operating, "device": device}


def register(jti, email, fingerprint, user_agent, ip_address, created_at, expires_at):
    """Record a freshly issued session; repeated registration is a no-op."""
    if not jti or not email:
        return False
    with store.connect() as db:
        changed = db.execute(
            "INSERT OR IGNORE INTO user_sessions(jti, email, fingerprint, user_agent, ip_address, "
            "created_at, last_active_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
            (str(jti), str(email), str(fingerprint), clean_user_agent(user_agent), clean_ip(ip_address),
             str(created_at), str(created_at), str(expires_at)),
        ).rowcount
    return bool(changed)


def ensure(jti, email, fingerprint, issued_at, expires_at, ip_address="", user_agent=""):
    """Backfill metadata for cookies issued before this feature shipped."""
    if not jti or not email:
        return False
    with store.connect() as db:
        changed = db.execute(
            "INSERT OR IGNORE INTO user_sessions(jti, email, fingerprint, user_agent, ip_address, "
            "created_at, last_active_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
            (str(jti), str(email), str(fingerprint), clean_user_agent(user_agent), clean_ip(ip_address),
             str(issued_at), str(issued_at), str(expires_at)),
        ).rowcount
    return bool(changed)


def touch(jti, email):
    with store.connect() as db:
        return db.execute(
            "UPDATE user_sessions SET last_active_at = ? WHERE jti = ? AND email = ? "
            "AND revoked_at IS NULL",
            (store._now(), str(jti), str(email)),
        ).rowcount


def mark_revoked(jti, email="", revoked_at=None):
    with store.connect() as db:
        if email:
            return db.execute(
                "UPDATE user_sessions SET revoked_at = ? WHERE jti = ? AND email = ? AND revoked_at IS NULL",
                (revoked_at or store._now(), str(jti), str(email)),
            ).rowcount
        return db.execute(
            "UPDATE user_sessions SET revoked_at = ? WHERE jti = ? AND revoked_at IS NULL",
            (revoked_at or store._now(), str(jti)),
        ).rowcount


def mark_all_revoked(email):
    with store.connect() as db:
        return db.execute(
            "UPDATE user_sessions SET revoked_at = ? WHERE email = ? AND revoked_at IS NULL",
            (store._now(), str(email)),
        ).rowcount


def get(email, jti):
    with store.connect() as db:
        row = db.execute(
            "SELECT * FROM user_sessions WHERE email = ? AND jti = ? AND revoked_at IS NULL",
            (str(email), str(jti)),
        ).fetchone()
    return dict(row) if row else None


def _row_payload(row, current_jti, with_location):
    ip_address = row["ip_address"] or ""
    payload = {
        "jti": row["jti"],
        "current": row["jti"] == current_jti,
        "user_agent": row["user_agent"] or "",
        "device": describe_agent(row["user_agent"]),
        "ip_address": ip_address,
        "created_at": row["created_at"],
        "last_active_at": row["last_active_at"],
        "expires_at": row["expires_at"],
    }
    if with_location:
        payload["location"] = geoip.describe(ip_address) if ip_address else geoip._empty()
    return payload


def list_for(email, current_jti="", with_location=True):
    if not email:
        return []
    with store.connect() as db:
        rows = db.execute(
            "SELECT * FROM user_sessions WHERE email = ? AND revoked_at IS NULL "
            "AND julianday(expires_at) > julianday('now') "
            "ORDER BY last_active_at DESC LIMIT ?",
            (str(email), SESSION_LIMIT),
        ).fetchall()
    return [_row_payload(dict(row), current_jti, with_location) for row in rows]


def active_count(email):
    with store.connect() as db:
        row = db.execute(
            "SELECT COUNT(*) FROM user_sessions WHERE email = ? AND revoked_at IS NULL "
            "AND julianday(expires_at) > julianday('now')",
            (str(email),),
        ).fetchone()
    return int(row[0]) if row else 0


def prune(revoked_days=30):
    with store.connect() as db:
        return db.execute(
            "DELETE FROM user_sessions WHERE julianday(expires_at) < julianday('now', ?) "
            "OR (revoked_at IS NOT NULL AND julianday(revoked_at) < julianday('now', ?))",
            (f"-{int(revoked_days)} days", f"-{int(revoked_days)} days"),
        ).rowcount
