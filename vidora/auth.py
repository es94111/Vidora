import base64
import hashlib
import hmac
import json
import os
import time
import threading
import urllib.parse
import urllib.request
import uuid
from datetime import datetime, timezone

from . import access, admin, login_activity, store, user_sessions


COOKIE_NAME = "vidora_session"
STATE_COOKIE_NAME = "vidora_oauth_state"
SESSION_TTL_SECONDS = 8 * 60 * 60
OAUTH_STATE_TTL_SECONDS = 10 * 60


def _config():
    return {
        "client_id": os.environ.get("VIDORA_GOOGLE_CLIENT_ID", "").strip(),
        "client_secret": os.environ.get("VIDORA_GOOGLE_CLIENT_SECRET", "").strip(),
        "redirect_uri": os.environ.get("VIDORA_GOOGLE_REDIRECT_URI", "").strip(),
        "session_secret": os.environ.get("VIDORA_SESSION_SECRET", "").strip(),
        "allowed_emails": {
            value.strip().lower()
            for value in os.environ.get("VIDORA_AUTH_ALLOWED_EMAILS", "").split(",")
            if value.strip()
        } | access.staff_emails(),
    }


def validate_config():
    config = _config()
    values = (
        config["client_id"], config["client_secret"], config["redirect_uri"],
        config["session_secret"],
    )
    if not any(values):
        return False
    if not all(values):
        raise RuntimeError(
            "Google 登入設定不完整。請設定 VIDORA_GOOGLE_CLIENT_ID、"
            "VIDORA_GOOGLE_CLIENT_SECRET、VIDORA_GOOGLE_REDIRECT_URI 及 VIDORA_SESSION_SECRET。"
        )
    if len(config["session_secret"]) < 32:
        raise RuntimeError("VIDORA_SESSION_SECRET 至少需要 32 個字元。")
    parsed = urllib.parse.urlsplit(config["redirect_uri"])
    if parsed.scheme != "https" and parsed.hostname not in {"localhost", "127.0.0.1", "::1"}:
        raise RuntimeError("正式環境的 VIDORA_GOOGLE_REDIRECT_URI 必須使用 HTTPS。")
    if parsed.scheme not in {"http", "https"} or not parsed.hostname:
        raise RuntimeError("VIDORA_GOOGLE_REDIRECT_URI 格式不正確。")
    return True


def enabled():
    return bool(_config()["client_id"])


def allowed_emails():
    return _config()["allowed_emails"]


def _b64(data):
    return base64.urlsafe_b64encode(data).decode("ascii").rstrip("=")


def _unb64(value):
    return base64.urlsafe_b64decode(value + "=" * (-len(value) % 4))


def _expiry_text(expires):
    try:
        return datetime.fromtimestamp(int(expires), timezone.utc).isoformat()
    except (TypeError, ValueError, OverflowError, OSError):
        return ""


def create_session(email, subject, *, user_agent="", ip_address=""):
    config = _config()
    issued = int(time.time())
    payload = {
        "email": email.lower(),
        "sub": subject,
        "iat": issued,
        "exp": issued + SESSION_TTL_SECONDS,
        "jti": uuid.uuid4().hex,
    }
    encoded = _b64(json.dumps(payload, separators=(",", ":")).encode("utf-8"))
    signature = hmac.new(
        config["session_secret"].encode("utf-8"), encoded.encode("ascii"), hashlib.sha256
    ).digest()
    token = f"{encoded}.{_b64(signature)}"
    try:
        user_sessions.register(
            payload["jti"], payload["email"], fingerprint(token), user_agent, ip_address,
            datetime.fromtimestamp(issued, timezone.utc).isoformat(),
            datetime.fromtimestamp(payload["exp"], timezone.utc).isoformat(),
        )
    except Exception as error:
        # Device management is a convenience; it must never block signing in.
        print(f"Unable to register the user session: {error}")
    return token


def fingerprint(token):
    """A stable, non-reversible handle for one session cookie."""
    return hashlib.sha256(str(token or "").encode("ascii", "ignore")).hexdigest()


_touch_lock = threading.Lock()
_last_touch = {}


def _touch_session(jti, email, token_fingerprint, issued_at, expires_at):
    """Refresh last-seen metadata at most once a minute per session."""
    if not jti or not email:
        return
    now = time.monotonic()
    with _touch_lock:
        previous = _last_touch.get(jti)
        if previous is not None and now - previous < 60:
            return
        if len(_last_touch) >= 10000:
            cutoff = now - 3600
            for key in [key for key, seen in _last_touch.items() if seen < cutoff]:
                del _last_touch[key]
            if len(_last_touch) >= 10000:
                _last_touch.clear()
        _last_touch[jti] = now
    try:
        user_sessions.ensure(jti, email, token_fingerprint, _expiry_text(issued_at),
                             _expiry_text(expires_at))
        user_sessions.touch(jti, email)
    except Exception as error:
        print(f"Unable to update the user session: {error}")


def read_session(token):
    if not token or "." not in token:
        return None
    try:
        encoded, supplied_signature = token.split(".", 1)
        config = _config()
        expected = hmac.new(
            config["session_secret"].encode("utf-8"), encoded.encode("ascii"), hashlib.sha256
        ).digest()
        if not hmac.compare_digest(expected, _unb64(supplied_signature)):
            return None
        payload = json.loads(_unb64(encoded))
        if int(payload.get("exp", 0)) <= int(time.time()):
            return None
        email = str(payload.get("email", "")).lower()
        if not payload.get("sub") or not admin.account_allowed(email, config["allowed_emails"]):
            return None
        if store.session_revocation(fingerprint(token), email, payload.get("iat", 0)):
            # Signed out, or every session of this account was revoked after it was issued.
            return None
        jti = str(payload.get("jti", ""))
        _touch_session(jti, email, fingerprint(token), payload.get("iat", 0), payload.get("exp", 0))
        return {"email": email, "sub": payload["sub"], "expires_at": payload["exp"],
                "issued_at": payload.get("iat", 0), "jti": jti}
    except (ValueError, TypeError, KeyError, json.JSONDecodeError):
        return None


def revoke_session(token):
    """Make one session cookie stop working; safe to call twice."""
    if not token or "." not in token:
        return False
    payload = _payload_without_verifying(token)
    expires = payload.get("exp", int(time.time()) + SESSION_TTL_SECONDS)
    expires_at = _expiry_text(expires)
    changed = store.revoke_session(fingerprint(token), str(payload.get("email", "")).lower(), expires_at)
    try:
        user_sessions.mark_revoked(str(payload.get("jti", "")), str(payload.get("email", "")).lower())
    except Exception as error:
        print(f"Unable to mark the user session revoked: {error}")
    return changed


def revoke_account_sessions(email):
    """Sign every browser of one account out, not just this one."""
    email = str(email or "").lower()
    changed = store.revoke_account_sessions(email)
    try:
        user_sessions.mark_all_revoked(email)
    except Exception as error:
        print(f"Unable to mark user sessions revoked: {error}")
    return changed


def revoke_other_sessions(token):
    """Revoke every session of the account except the one making this request."""
    current = read_session(token)
    if not current:
        return None
    removed = 0
    for row in user_sessions.list_for(current["email"], with_location=False):
        if row["jti"] == current["jti"]:
            continue
        stored = user_sessions.get(current["email"], row["jti"])
        if stored is None:
            continue
        store.revoke_session(stored["fingerprint"], current["email"], row["expires_at"])
        user_sessions.mark_revoked(row["jti"], current["email"])
        removed += 1
    return removed


def revoke_session_by_jti(token, jti):
    """Revoke one listed device, refusing to revoke the caller's own cookie."""
    current = read_session(token)
    if not current:
        return None
    if not jti or jti == current["jti"]:
        raise ValueError("不能從目前裝置登出目前的工作階段。")
    row = user_sessions.get(current["email"], jti)
    if row is None:
        return False
    store.revoke_session(row["fingerprint"], current["email"], row["expires_at"])
    user_sessions.mark_revoked(jti, current["email"])
    return True


def _payload_without_verifying(token):
    try:
        encoded = token.split(".", 1)[0]
        payload = json.loads(_unb64(encoded))
    except (ValueError, TypeError, json.JSONDecodeError):
        return {}
    return payload if isinstance(payload, dict) else {}


_login_lock = threading.Lock()
_pending_states = {}
_share_states = {}
_used_challenges = {}


def _prune(entries, now):
    for key in [key for key, expires in entries.items() if expires <= now]:
        del entries[key]


def new_state(*, share_token=""):
    state = _b64(os.urandom(32))
    with _login_lock:
        _prune(_pending_states, time.time())
        for key in list(_share_states):
            if key not in _pending_states:
                del _share_states[key]
        if len(_pending_states) >= 10000:
            raise ValueError("登入要求過多，請稍後再試。")
        key = fingerprint(state)
        _pending_states[key] = time.time() + OAUTH_STATE_TTL_SECONDS
        if share_token:
            _share_states[key] = share_token
    return state


def consume_login_state(state):
    """Consume a state together with its server-bound login purpose, exactly once."""
    with _login_lock:
        key = fingerprint(state)
        expires = _pending_states.pop(key, 0)
        share_token = _share_states.pop(key, "")
        return {"share_token": share_token} if expires > time.time() else None


def consume_state(state):
    return consume_login_state(state) is not None


def turnstile_enabled():
    value = os.environ.get("VIDORA_TURNSTILE_ENABLED", "").strip()
    if not value:
        # A partial key pair must fail validation, not silently disable protection.
        value = "1" if any(os.environ.get(name, "").strip() for name in (
            "VIDORA_TURNSTILE_SITE_KEY", "VIDORA_TURNSTILE_SECRET_KEY",
        )) else "0"
    if value not in {"0", "1"}:
        raise ValueError("VIDORA_TURNSTILE_ENABLED must be 0 or 1.")
    return value == "1"


def turnstile_config():
    active = turnstile_enabled()
    site_key = os.environ.get("VIDORA_TURNSTILE_SITE_KEY", "").strip()
    secret = os.environ.get("VIDORA_TURNSTILE_SECRET_KEY", "").strip()
    hostname = urllib.parse.urlsplit(_config()["redirect_uri"]).hostname
    if active and (not enabled() or not site_key or not secret or not hostname):
        raise ValueError("Turnstile requires Google OAuth, VIDORA_TURNSTILE_SITE_KEY and VIDORA_TURNSTILE_SECRET_KEY.")
    return {"enabled": active, "site_key": site_key if active else "", "action": "login",
            "hostname": hostname, "secret": secret}


def verify_turnstile(token):
    config = turnstile_config()
    if not config["enabled"]:
        return
    if not isinstance(token, str) or not token or len(token) > 2048:
        raise ValueError("請先完成登入驗證。")
    # Reserve before the network call: parallel submissions and failed retries
    # must not turn one challenge into multiple OAuth authorizations.
    with _login_lock:
        now = time.time()
        _prune(_used_challenges, now)
        key = fingerprint(token)
        if key in _used_challenges or len(_used_challenges) >= 10000:
            raise ValueError("驗證已使用或暫時無法使用，請重新驗證。")
        _used_challenges[key] = now + 330
    request = urllib.request.Request(
        "https://challenges.cloudflare.com/turnstile/v0/siteverify",
        data=urllib.parse.urlencode({"secret": config["secret"], "response": token}).encode("utf-8"),
        headers={"Content-Type": "application/x-www-form-urlencoded"}, method="POST",
    )
    try:
        with urllib.request.urlopen(request, timeout=10) as response:
            result = json.loads(response.read(64 * 1024).decode("utf-8"))
        timestamp = datetime.fromisoformat(result["challenge_ts"].replace("Z", "+00:00"))
        if timestamp.tzinfo is None:
            raise ValueError("Missing challenge timezone.")
        issued = timestamp.timestamp()
        if (result.get("success") is not True or result.get("hostname") != config["hostname"]
                or result.get("action") != config["action"] or not 0 <= time.time() - issued <= 300):
            raise ValueError("Invalid challenge.")
    except Exception:
        raise ValueError("登入驗證失敗或服務暫時無法使用，請重新驗證。") from None


def build_authorization_url(state, *, select_account=False):
    config = _config()
    params = urllib.parse.urlencode({
        "client_id": config["client_id"],
        "redirect_uri": config["redirect_uri"],
        "response_type": "code",
        "scope": "openid email",
        "state": state,
        "access_type": "online",
        **({"prompt": "select_account"} if select_account else {}),
    })
    return f"https://accounts.google.com/o/oauth2/v2/auth?{params}"


def exchange_identity(code, *, user_agent="", ip_address=""):
    """Verify Google ownership without admitting an account to the application."""
    config = _config()
    body = urllib.parse.urlencode({
        "code": code,
        "client_id": config["client_id"],
        "client_secret": config["client_secret"],
        "redirect_uri": config["redirect_uri"],
        "grant_type": "authorization_code",
    }).encode("utf-8")
    request = urllib.request.Request(
        "https://oauth2.googleapis.com/token",
        data=body,
        headers={"Content-Type": "application/x-www-form-urlencoded"},
        method="POST",
    )
    with urllib.request.urlopen(request, timeout=15) as response:
        token_payload = json.loads(response.read().decode("utf-8"))
    access_token = token_payload.get("access_token")
    if not access_token:
        raise ValueError("Google 沒有回傳存取權杖。")
    request = urllib.request.Request(
        "https://openidconnect.googleapis.com/v1/userinfo",
        headers={"Authorization": f"Bearer {access_token}"},
        method="GET",
    )
    with urllib.request.urlopen(request, timeout=15) as response:
        identity = json.loads(response.read().decode("utf-8"))
    email = str(identity.get("email", "")).strip().lower()
    if not email or identity.get("email_verified") is not True or not identity.get("sub"):
        _record_activity("failure", email, "unverified_email", ip_address, user_agent)
        raise ValueError("無法驗證 Google 帳號的電子郵件地址。")
    return {"email": email, "sub": str(identity["sub"]), "email_verified": True}


def exchange_code(code, *, user_agent="", ip_address=""):
    identity = exchange_identity(code, user_agent=user_agent, ip_address=ip_address)
    email = identity["email"]
    from . import membership
    if not membership.ensure_account(email, allowed_emails()):
        _record_activity("failure", email, "not_allowed", ip_address, user_agent)
        raise PermissionError("此 Google 帳號尚未獲准加入 Vidora，已關閉新帳號註冊，或帳號已停用。")
    admin.record_login(email)
    # Record before creating the session so the brand-new session does not
    # make this device look already known.
    _record_activity("success", email, "", ip_address, user_agent)
    token = create_session(email, str(identity["sub"]), user_agent=user_agent, ip_address=ip_address)
    return token


def sign_in_member(identity, *, user_agent="", ip_address="", record_activity=True):
    """Start a Vidora session for a Google identity that was proven on a share page.

    A share verifies ownership without admitting anybody, so this only signs in
    accounts the allowlist already knows; it never creates one.
    """
    email = str(identity.get("email", "")).lower()
    if (not email or identity.get("email_verified") is not True or not identity.get("sub")
            or not admin.account_allowed(email, allowed_emails())):
        return None
    try:
        admin.record_login(email)
    except Exception as error:
        # Account metadata is a convenience; it must never block signing in.
        print(f"Unable to record the member login: {error}")
    if record_activity:
        _record_activity("success", email, "", ip_address, user_agent)
    return create_session(email, str(identity["sub"]), user_agent=user_agent, ip_address=ip_address)


def _record_activity(status, email, reason, ip_address, user_agent):
    if not email:
        return
    try:
        if status == "success":
            login_activity.record_success(email, ip_address, user_agent)
        else:
            login_activity.record_failure(email, reason, ip_address, user_agent)
    except Exception as error:
        # Security history is informative; it must never block signing in.
        print(f"Unable to record login activity: {error}")
