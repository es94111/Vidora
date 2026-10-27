"""Share-scoped Ask AI: owner policy, a cumulative anonymous allowance and one charge per request.

The anonymous allowance is a lifetime counter on the share link, not a monthly
quota, so raising the limit never resets what was already spent. A logged-in
viewer is charged against their own monthly allowance instead and never falls
back to the anonymous pool.
"""
from datetime import datetime, timezone

from . import admin, store
from .sharing import ShareError

MAXIMUM_ANONYMOUS = 1_000_000
SCOPES = ("anonymous", "personal")

_POLICY_COLUMNS = "allow_ai, ai_anonymous_limit, ai_anonymous_used, ai_revision"


def utc_month(moment=None):
    """The UTC month a request belongs to, so quotas reset at the same instant everywhere."""
    value = moment or store._now()
    return datetime.fromisoformat(value).astimezone(timezone.utc).strftime("%Y-%m")


def _anonymous_limit(value):
    if value is None:
        return None
    if type(value) is not int or not 0 <= value <= MAXIMUM_ANONYMOUS:
        raise ShareError(400, "匿名 AI 上限需為 0–1000000 的整數，或留空表示不開放匿名使用。")
    return value


def normalize(payload, current=None):
    """Merge the AI fields of a create or update payload without inventing a default."""
    base = {"allow_ai": False, "ai_anonymous_limit": None}
    base.update(current or {})
    allow = payload.get("allow_ai", base["allow_ai"])
    if not isinstance(allow, bool):
        raise ShareError(400, "allow_ai 必須是布林值。")
    limit = _anonymous_limit(payload["ai_anonymous_limit"]) if "ai_anonymous_limit" in payload \
        else base["ai_anonymous_limit"]
    return {"allow_ai": allow, "ai_anonymous_limit": limit}


def _shape(row):
    limit = row["ai_anonymous_limit"]
    used = int(row["ai_anonymous_used"])
    return {
        "allow_ai": bool(row["allow_ai"]),
        "ai_anonymous_limit": limit,
        "ai_anonymous_used": used,
        "ai_anonymous_remaining": None if limit is None else max(0, limit - used),
        "ai_revision": int(row["ai_revision"]),
    }


def policy(db, share_id):
    row = db.execute(f"SELECT {_POLICY_COLUMNS} FROM video_shares WHERE id = ?", (share_id,)).fetchone()
    if row is None:
        raise ShareError(404, "找不到這個分享連結。")
    return _shape(row)


def viewer_payload(policy):
    """What a viewer may know: whether Ask AI is open and how much anonymous allowance is left."""
    limit = policy["ai_anonymous_limit"]
    return {
        "enabled": bool(policy["allow_ai"]),
        "anonymous": {
            "configured": limit is not None,
            "limit": limit,
            "remaining": policy["ai_anonymous_remaining"],
        },
        "revision": policy["ai_revision"],
    }


def update(share_id, owner, payload):
    """Owner-only policy change with an optional revision check, audited in the same transaction."""
    if not isinstance(payload, dict):
        raise ShareError(400, "分享 AI 設定格式不正確。")
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        row = db.execute(
            "SELECT owner, revoked_at, " + _POLICY_COLUMNS + " FROM video_shares WHERE id = ?", (share_id,)
        ).fetchone()
        if row is None or row["owner"] != owner:
            raise ShareError(404, "找不到這個分享連結。")
        if row["revoked_at"] is not None:
            raise ShareError(410, "這個分享連結已取消。")
        expected = payload.get("expected_revision")
        if expected is not None and (type(expected) is not int or expected != row["ai_revision"]):
            raise ShareError(409, "分享 AI 設定已變更，請重新整理後再儲存。")
        merged = normalize(payload, {
            "allow_ai": bool(row["allow_ai"]), "ai_anonymous_limit": row["ai_anonymous_limit"],
        })
        db.execute(
            "UPDATE video_shares SET allow_ai = ?, ai_anonymous_limit = ?, ai_revision = ai_revision + 1 "
            "WHERE id = ?",
            (int(merged["allow_ai"]), merged["ai_anonymous_limit"], share_id),
        )
        admin._audit(db, owner, "share.ai.policy", share_id,
                     f"allow_ai={int(merged['allow_ai'])}; ai_anonymous_limit={merged['ai_anonymous_limit']}")
        return policy(db, share_id)


def require_open(db, share_id, now, anonymous):
    """Re-read the live policy inside the charging transaction.

    Raises before anything is charged when the owner closed AI, revoked the link
    or the cumulative anonymous allowance is already spent.
    """
    row = db.execute(
        "SELECT owner, allow_ai, ai_anonymous_limit, ai_anonymous_used, revoked_at, expires_at "
        "FROM video_shares WHERE id = ?", (share_id,)
    ).fetchone()
    if row is None:
        raise ShareError(404, "找不到這個分享連結。")
    if row["revoked_at"] is not None:
        raise ShareError(410, "這個分享連結已取消。")
    if row["expires_at"] is not None and row["expires_at"] <= now:
        raise ShareError(410, "這個分享連結已到期。")
    if not row["allow_ai"]:
        raise ShareError(403, "分享者未開放這個連結使用 AI。")
    if not anonymous:
        return row
    limit = row["ai_anonymous_limit"]
    if limit is None or limit <= 0:
        raise ShareError(403, "這個分享連結只開放給已登入的觀看者使用 AI。")
    if int(row["ai_anonymous_used"]) >= limit:
        raise ShareError(429, "這個分享連結的匿名 AI 次數已用完。")
    return row


def claim(db, share_id, request_hash, scope, owner, month, usage_id, now):
    """Record one logical question exactly once; a resent request must not be charged twice."""
    if scope not in SCOPES:
        raise ShareError(400, "分享 AI 計次範圍不正確。")
    inserted = db.execute(
        "INSERT OR IGNORE INTO share_ai_requests(share_id, request_hash, scope, owner, month, usage_id, created_at) "
        "VALUES (?, ?, ?, ?, ?, ?, ?)",
        (share_id, request_hash, scope, owner, month, usage_id, now),
    ).rowcount
    return bool(inserted)


def spend_anonymous(db, share_id):
    db.execute("UPDATE video_shares SET ai_anonymous_used = ai_anonymous_used + 1 WHERE id = ?", (share_id,))


def cancel(db, share_id, request_hash):
    """Mark one logical question as stopped; it was already charged and is not refunded."""
    return bool(db.execute(
        "UPDATE share_ai_requests SET cancelled = 1 WHERE share_id = ? AND request_hash = ?",
        (share_id, request_hash),
    ).rowcount)


def cancelled(db, share_id, request_hash):
    row = db.execute(
        "SELECT cancelled FROM share_ai_requests WHERE share_id = ? AND request_hash = ?",
        (share_id, request_hash),
    ).fetchone()
    return bool(row and row[0])
