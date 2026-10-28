"""Product membership policy, distinct from deployment operations roles."""
import re

from . import access, store

MEMBERSHIP_ROLES = {"admin", "user", "guest"}
DEFAULT_GUEST_MONTHLY_LIMIT = 10


def role(email):
    """Return a persisted product role, with deployment admins remaining protected admins."""
    email = str(email or "").strip().lower()
    if not email:
        return ""
    deployment_role = access.role(email)
    if deployment_role == "admin":
        return "admin"
    if deployment_role in {"operator", "viewer"}:
        return "user"
    if not store.DB_PATH.is_file():
        return "user"
    try:
        with store.connect() as db:
            return role_within(db, email)
    except Exception:
        return "guest"


def role_within(db, email):
    """The same role decision, on a connection the caller already holds."""
    email = str(email or "").strip().lower()
    if not email:
        return ""
    deployment_role = access.role(email)
    if deployment_role == "admin":
        return "admin"
    if deployment_role in {"operator", "viewer"}:
        return "user"
    row = db.execute("SELECT membership_role FROM admin_users WHERE email = ?", (email,)).fetchone()
    return row[0] if row else "user"



def is_full_admin(email):
    return bool(email and role(email) == "admin" and access.role(email) == "admin")


def api_allowed(email, method, path):
    """Keep guests out of private assets while retaining account self-service."""
    if role(email) != "guest":
        return True
    return (method, path) in {
        ("GET", "/api/user/history"), ("GET", "/api/user/sessions"),
        ("GET", "/api/user/login-activity"), ("POST", "/auth/logout"),
        ("POST", "/api/user/sessions/revoke-others"),
    } or (method == "DELETE" and bool(re.fullmatch(r"/api/user/sessions/[0-9a-fA-F]{32}", path)))


def settings(db=None):
    if db is not None:
        row = db.execute("SELECT registration_open, guest_monthly_limit FROM membership_settings WHERE id = 1").fetchone()
        return {"registration_open": bool(row[0]), "guest_monthly_limit": row[1]}
    with store.connect() as connection:
        return settings(connection)


def ensure_account(email, environment_emails=()):
    """Atomically admit an existing account, protected deployment account, or open-registration guest."""
    email = str(email or "").strip().lower()
    if not re.fullmatch(r"[^\s@/]+@[^\s@/]+\.[^\s@/]+", email):
        return False
    environment_emails = {str(value).strip().lower() for value in environment_emails if value}
    protected_role = access.role(email)
    now = store._now()
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        row = db.execute(
            "SELECT enabled FROM admin_users WHERE email = ?", (email,)
        ).fetchone()
        if row and (row["enabled"] or protected_role):
            return True
        if row:
            return False
        if protected_role or email in environment_emails:
            product_role = "admin" if protected_role == "admin" else "user"
            source = "environment"
        else:
            policy = settings(db)
            if not policy["registration_open"]:
                return False
            product_role, source = "guest", "database"
        db.execute(
            "INSERT INTO admin_users(email, enabled, source, membership_role, created_at, updated_at) "
            "VALUES (?, 1, ?, ?, ?, ?)",
            (email, source, product_role, now, now),
        )
        return True


def effective_guest_limit(email):
    with store.connect() as db:
        return guest_limit_within(db, email)


def guest_limit_within(db, email):
    """The guest monthly allowance, resolved on the caller's transaction.

    ``None`` means unlimited; zero means the account cannot call AI at all.
    """
    row = db.execute(
        "SELECT guest_quota_mode, guest_monthly_limit FROM admin_users WHERE email = ?",
        (str(email or "").strip().lower(),),
    ).fetchone()
    global_limit = db.execute(
        "SELECT guest_monthly_limit FROM membership_settings WHERE id = 1"
    ).fetchone()[0]
    if not row or row[0] == "inherit":
        return global_limit
    if row[0] == "unlimited":
        return None
    return row[1] if row[1] is not None else 0



def update_settings(actor, payload):
    from .admin import AdminError, _audit, _integer

    if not is_full_admin(actor):
        raise AdminError(403, "只有完整管理員可以變更會員政策。")
    if not isinstance(payload, dict) or set(payload) != {"registration_open", "guest_monthly_limit"}:
        raise AdminError(400, "會員政策格式不正確。")
    if not isinstance(payload["registration_open"], bool):
        raise AdminError(400, "註冊狀態必須是布林值。")
    limit = payload["guest_monthly_limit"]
    if limit is not None:
        limit = _integer(limit, "登入訪客全站每月額度")
    now = store._now()
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        db.execute(
            "UPDATE membership_settings SET registration_open = ?, guest_monthly_limit = ?, updated_at = ? WHERE id = 1",
            (int(payload["registration_open"]), limit, now),
        )
        _audit(db, actor, "membership.settings.update", "global",
               f"registration_open={int(payload['registration_open'])}; guest_monthly_limit={limit}")
    return settings()


def list_history(email):
    """List each share once, resuming its latest still-available video."""
    from . import sharing

    email = str(email or "").strip().lower()
    with store.connect() as db:
        rows = db.execute(
            "SELECT share_id, video_id, position_ms, updated_at FROM shared_video_history "
            "WHERE viewer_email = ? ORDER BY updated_at DESC", (email,)
        ).fetchall()
    result = []
    seen_shares = set()
    for row in rows:
        share_id = row["share_id"]
        if share_id in seen_shares or not sharing.history_item_active(share_id, row["video_id"]):
            continue
        token = sharing.history_token(share_id)
        if not token:
            continue
        seen_shares.add(share_id)
        result.append({
            "position_ms": row["position_ms"], "updated_at": row["updated_at"],
            "path": f"/s/{token}/?resume={row['video_id']}", "label": "分享影片",
        })
    return result


def history_progress(email, share_id, video_id):
    with store.connect() as db:
        row = db.execute(
            "SELECT position_ms FROM shared_video_history "
            "WHERE viewer_email = ? AND share_id = ? AND video_id = ?",
            (str(email or "").strip().lower(), share_id, video_id),
        ).fetchone()
    return row[0] if row else None


def save_history(email, share_id, video_id, position_ms):
    email = str(email or "").strip().lower()
    if not email or not share_id or not video_id or type(position_ms) is not int or position_ms < 0:
        return False
    with store.connect() as db:
        db.execute(
            "INSERT INTO shared_video_history(viewer_email, share_id, video_id, position_ms, updated_at) "
            "VALUES (?, ?, ?, ?, ?) ON CONFLICT(viewer_email, share_id, video_id) DO UPDATE SET "
            "position_ms = excluded.position_ms, updated_at = excluded.updated_at",
            (email, share_id, video_id, position_ms, store._now()),
        )
    return True
