"""Request-local attribution and atomic monthly inference quotas."""
import contextvars
import hashlib
import re
import time
import urllib.error
import uuid
from contextlib import contextmanager

from . import admin, costs, membership, share_ai, store


_context = contextvars.ContextVar("vidora_ai_context", default=None)
_tokens = contextvars.ContextVar("vidora_ai_tokens", default=None)
# The full usage of the last request, so the Ask AI panel can show what a
# single question cost. The fields are the ones every provider reports, and
# a provider that does not report one leaves it out rather than reporting 0.
_details = contextvars.ContextVar("vidora_ai_details", default=None)
# What the last finished request reported, kept after the call returns so the
# Ask AI panel can show it. A request that reported nothing leaves it empty
# instead of filling it with zeros.
_last_usage = contextvars.ContextVar("vidora_ai_last_usage", default=None)
_last_metadata = contextvars.ContextVar("vidora_ai_last_metadata", default=None)

# The provider fields, in the order they are read. Every provider names the
# same things differently, so each group lists the names that mean the same
# thing. The first name that is present wins.
_USAGE_FIELDS = (
    ("input_tokens", ("prompt_tokens", "input_tokens", "promptTokenCount", "total_input_tokens")),
    ("output_tokens", ("completion_tokens", "output_tokens", "candidatesTokenCount", "total_output_tokens")),
    ("cached_read_tokens", ("cached_tokens", "cache_read_input_tokens", "cachedContentTokenCount")),
    ("cache_write_tokens", ("cache_creation_input_tokens", "cache_write_tokens")),
    ("reasoning_tokens", ("reasoning_tokens", "thoughts_token_count")),
    ("total_tokens", ("total_tokens", "totalTokenCount")),
)

# The usage id and the model name travel with the request, so a saved answer
# can say which model wrote it.
_request_metadata = contextvars.ContextVar("vidora_ai_metadata", default=None)


_REQUEST_PATTERN = re.compile(r"[A-Za-z0-9_-]{8,128}")


def _request_hash(value):
    """A stable fingerprint for one logical question; the client keeps the id when it resends."""
    if not isinstance(value, str) or not _REQUEST_PATTERN.fullmatch(value):
        raise share_ai.ShareError(400, "請求識別碼格式不正確。")
    return hashlib.sha256(value.encode("utf-8")).hexdigest()


@contextmanager
def context(owner, operation="", video_id="", job_id="", share_id="", request_id="", anonymous=False):
    """Attribute one AI call. A share call carries the share, its request id and, for a
    signed-out viewer, the anonymous flag that spends the link's cumulative allowance."""
    share_id = str(share_id or "")
    if anonymous and not share_id:
        raise share_ai.ShareError(400, "匿名 AI 請求必須指定分享連結。")
    state = {
        "owner": owner, "operation": operation[:200], "video_id": video_id, "job_id": job_id,
        "share_id": share_id, "request_hash": _request_hash(request_id) if share_id else "", "anonymous": bool(anonymous),
        "activity_recorded": False,
    }
    token = _context.set(state)
    clear_last_request()
    try:
        yield state
    finally:
        _context.reset(token)


def capture_tokens(response):
    """Read the token counts a provider reported and keep them for the caller.

    Only the fields the provider actually reported are kept. A missing count
    stays missing, so the interface can say "not reported" instead of showing
    a zero that was never measured.

    A response without any usage block leaves the counts alone: the caller
    often normalises the provider's answer afterwards, and that normalisation
    must not erase the counts the provider already reported.
    """
    if not isinstance(response, dict):
        return
    usage = response.get("usage") or response.get("usage_metadata") or response.get("usageMetadata")
    if not isinstance(usage, dict):
        return
    details = {}
    for name, candidates in _USAGE_FIELDS:
        for candidate in candidates:
            if candidate not in usage:
                continue
            value = usage[candidate]
            if isinstance(value, int) and not isinstance(value, bool) and 0 <= value <= 9223372036854775807:
                details[name] = value
            break
    _details.set(details)
    fields = (("prompt_tokens", "input_tokens", "promptTokenCount", "total_input_tokens"),
              ("completion_tokens", "output_tokens", "candidatesTokenCount", "total_output_tokens"))
    values = []
    for names in fields:
        value = next((usage[name] for name in names if name in usage), None)
        values.append(value if isinstance(value, int) and not isinstance(value, bool) and 0 <= value <= 9223372036854775807 else None)
    _tokens.set(tuple(values))


def clear_last_request():
    """A retrieval-only question must not inherit the previous inference's metadata."""
    _last_usage.set(None)
    _last_metadata.set(None)


def current():
    """The live attribution state, so a caller can tell whether inference already recorded activity."""
    return _context.get() or {}


def last_usage():
    """The usage of the request that just finished, in the shared shape."""
    details = dict(_last_usage.get() or {})
    if "total_tokens" not in details:
        input_tokens = details.get("input_tokens")
        output_tokens = details.get("output_tokens")
        if isinstance(input_tokens, int) and isinstance(output_tokens, int):
            details["total_tokens"] = input_tokens + output_tokens
    return details


def last_request_metadata():
    """The provider and model of the request that just finished."""
    return dict(_last_metadata.get() or {})


def _reserve(provider, kind, ctx):
    usage_id = str(uuid.uuid4())
    blocked = None
    share_id = ctx.get("share_id") or ""
    anonymous = bool(ctx.get("anonymous"))
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        now = store._now()
        month = share_ai.utc_month(now)
        account = ctx["owner"]
        if share_id:
            share = share_ai.require_open(db, share_id, int(time.time()), anonymous)
            account = share["owner"]
        user = db.execute("SELECT enabled, monthly_limit FROM admin_users WHERE email = ?", (ctx["owner"],)).fetchone()
        used = db.execute("SELECT requests FROM ai_monthly_usage WHERE owner = ? AND month = ?", (ctx["owner"], month)).fetchone()
        count = used[0] if used else 0
        role = membership.role_within(db, ctx["owner"])
        if anonymous:
            # The share allowance was checked above and is charged with the claim below.
            pass
        elif user and not user["enabled"] and not admin.access.role(ctx["owner"]):
            blocked = admin.AdminError(403, "此帳號已停用，無法使用 AI 服務。")
        elif role == "guest" and not share_id:
            blocked = admin.AdminError(403, "登入訪客只能在分享者開放 AI 的連結使用 AI。")
        elif role == "guest":
            guest_limit = membership.guest_limit_within(db, ctx["owner"])
            if guest_limit is not None and count >= guest_limit:
                blocked = admin.AdminError(429, "已達登入訪客每月 AI 請求配額，請聯絡管理員或等待下個月（UTC）重置。")
        elif user and user["monthly_limit"] is not None and count >= user["monthly_limit"]:
            blocked = admin.AdminError(429, "已達本月 AI 請求配額，請聯絡管理員或等待下個月（UTC）重置。")
        elif not provider.get("api_key"):
            blocked = admin.AdminError(503, "AI 服務尚未設定金鑰，或服務／金鑰已停用。")
        db.execute(
            "INSERT INTO ai_usage(id, owner, service_id, service_name, kind, model, operation, video_id, job_id, status, error, created_at, "
            "activity_actor, activity_share_id, activity_viewer_type) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (usage_id, account, provider.get("service_id", "env-" + kind), provider.get("service_name", "環境預設 / " + kind),
             kind, provider["model"], ctx["operation"] or kind, ctx["video_id"], ctx["job_id"],
             "blocked" if blocked else "running", str(blocked) if blocked else "", now,
             "" if anonymous else ctx["owner"], share_id, "anonymous" if anonymous else "account"),
        )
        if ctx.get("ask_activity_id"):
            # Merge the accepted question into the atomic usage projection, never a second charge/event.
            moved = db.execute("UPDATE ai_activity_questions SET activity_id = ? WHERE activity_id = ?",
                               (usage_id, ctx["ask_activity_id"]))
            if moved.rowcount:
                db.execute("DELETE FROM ai_activity WHERE id = ?", (ctx["ask_activity_id"],))
        if not blocked:
            if share_id:
                scope = "anonymous" if anonymous else "personal"
                if not share_ai.claim(db, share_id, ctx["request_hash"], scope, account, month, usage_id, now):
                    raise share_ai.ShareError(409, "這個問題已送出，請勿重複送出；請稍候取得結果。")
                if anonymous:
                    share_ai.spend_anonymous(db, share_id)
            costs.reserve(db, usage_id, account, month, provider.get("service_id", "env-" + kind), provider["model"])
            if not anonymous:
                db.execute(
                    "INSERT INTO ai_monthly_usage(owner, month, requests) VALUES (?, ?, 1) "
                    "ON CONFLICT(owner, month) DO UPDATE SET requests = requests + 1", (ctx["owner"], month),
                )
            if provider.get("key_id"):
                db.execute("UPDATE ai_keys SET last_used_at = ? WHERE id = ?", (now, provider["key_id"]))
    ctx["activity_recorded"] = True
    if blocked:
        raise blocked
    return usage_id


def safe_error(error):
    current = error
    while current is not None:
        if isinstance(current, urllib.error.HTTPError):
            return f"AI 供應商回應 HTTP {current.code}；未保存供應商回應內容。"
        current = current.__cause__
    if isinstance(error, admin.AdminError):
        return str(error)
    return f"AI 請求失敗（{type(error).__name__}）；未保存請求或回應內容。"


def call(provider, kind, callback):
    ctx = _context.get()
    if ctx is None:
        return callback()
    usage_id = _reserve(provider, kind, ctx)
    token = _tokens.set((None, None))
    detail_token = _details.set({})
    metadata_token = _request_metadata.set({
        "usage_id": usage_id,
        "provider": provider.get("service_name") or provider.get("service_id") or ("env-" + kind),
        "service_id": provider.get("service_id", "env-" + kind),
        "model": provider.get("model", ""),
    })
    start = time.monotonic()
    error = None
    try:
        result = callback()
        capture_tokens(result)
        return result
    except Exception as exc:
        error = exc
        raise
    finally:
        elapsed = int((time.monotonic() - start) * 1000)
        input_tokens, output_tokens = _tokens.get()
        _tokens.reset(token)
        _last_usage.set(dict(_details.get() or {}))
        _last_metadata.set({
            "usage_id": usage_id,
            "provider": provider.get("service_name") or provider.get("service_id") or ("env-" + kind),
            "service_id": provider.get("service_id", "env-" + kind),
            "model": provider.get("model", ""),
        })
        _details.reset(detail_token)
        _request_metadata.reset(metadata_token)
        message = safe_error(error) if error else ""
        try:
            with store.connect() as db:
                db.execute("BEGIN IMMEDIATE")
                costs.finalize(db, usage_id, input_tokens, output_tokens)
                status, finished_at = "error" if error else "success", store._now()
                updated = db.execute(
                    "UPDATE ai_usage SET status = ?, duration_ms = ?, input_tokens = ?, output_tokens = ?, error = ?, finished_at = ? WHERE id = ?",
                    (status, elapsed, input_tokens, output_tokens, message, finished_at, usage_id),
                )
                if not updated.rowcount:
                    db.execute(
                        "UPDATE ai_activity SET status = ?, duration_ms = ?, input_tokens = ?, output_tokens = ?, updated_at = ? WHERE id = ?",
                        (status, elapsed, input_tokens, output_tokens, finished_at, usage_id),
                    )
                if error:
                    admin.record_error("ai", message, **{k: ctx[k] for k in ("owner", "operation", "job_id", "video_id")},
                                       service_id=provider.get("service_id", "env-" + kind), db=db)
        except Exception:
            # Never repeat an already-sent inference because telemetry failed.
            print("Vidora AI usage finalization failed; the reserved request remains charged.")
