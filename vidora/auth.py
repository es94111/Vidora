import base64
import hashlib
import hmac
import json
import os
import time
import urllib.parse
import urllib.request
import uuid
from datetime import datetime, timezone

from . import admin, store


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
        } | admin.admin_emails(),
    }


def validate_config():
    config = _config()
    values = (
        config["client_id"], config["client_secret"], config["redirect_uri"],
        config["session_secret"], config["allowed_emails"],
    )
    if not any(values):
        return False
    if not all(values):
        raise RuntimeError(
            "Google 登入設定不完整。請設定 VIDORA_GOOGLE_CLIENT_ID、"
            "VIDORA_GOOGLE_CLIENT_SECRET、VIDORA_GOOGLE_REDIRECT_URI、"
            "VIDORA_SESSION_SECRET 及 VIDORA_AUTH_ALLOWED_EMAILS 或 VIDORA_ADMIN_EMAILS。"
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


def create_session(email, subject):
    config = _config()
    payload = {
        "email": email.lower(),
        "sub": subject,
        "iat": int(time.time()),
        "exp": int(time.time()) + SESSION_TTL_SECONDS,
        "jti": uuid.uuid4().hex,
    }
    encoded = _b64(json.dumps(payload, separators=(",", ":")).encode("utf-8"))
    signature = hmac.new(
        config["session_secret"].encode("utf-8"), encoded.encode("ascii"), hashlib.sha256
    ).digest()
    return f"{encoded}.{_b64(signature)}"


def fingerprint(token):
    """A stable, non-reversible handle for one session cookie."""
    return hashlib.sha256(str(token or "").encode("ascii", "ignore")).hexdigest()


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
        return {"email": email, "sub": payload["sub"], "expires_at": payload["exp"]}
    except (ValueError, TypeError, KeyError, json.JSONDecodeError):
        return None


def revoke_session(token):
    """Make one session cookie stop working; safe to call twice."""
    if not token or "." not in token:
        return False
    payload = _payload_without_verifying(token)
    expires = payload.get("exp", int(time.time()) + SESSION_TTL_SECONDS)
    try:
        expires_at = datetime.fromtimestamp(int(expires), timezone.utc).isoformat()
    except (TypeError, ValueError, OverflowError, OSError):
        expires_at = ""
    return store.revoke_session(fingerprint(token), str(payload.get("email", "")).lower(), expires_at)


def revoke_account_sessions(email):
    """Sign every browser of one account out, not just this one."""
    return store.revoke_account_sessions(str(email or "").lower())


def _payload_without_verifying(token):
    try:
        encoded = token.split(".", 1)[0]
        payload = json.loads(_unb64(encoded))
    except (ValueError, TypeError, json.JSONDecodeError):
        return {}
    return payload if isinstance(payload, dict) else {}


def new_state():
    return _b64(os.urandom(32))


def build_authorization_url(state):
    config = _config()
    params = urllib.parse.urlencode({
        "client_id": config["client_id"],
        "redirect_uri": config["redirect_uri"],
        "response_type": "code",
        "scope": "openid email",
        "state": state,
        "access_type": "online",
    })
    return f"https://accounts.google.com/o/oauth2/v2/auth?{params}"


def exchange_code(code):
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
        raise ValueError("無法驗證 Google 帳號的電子郵件地址。")
    if not admin.account_allowed(email, config["allowed_emails"]):
        raise PermissionError("此 Google 帳號尚未由管理員加入 Vidora，或已被停用。")
    admin.record_login(email)
    return create_session(email, str(identity["sub"]))
