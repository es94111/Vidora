"""Baseline for the Go port of the sharing layer (PR-08).

Emits one JSON document describing how Python validates share settings, decides
a link's status, derives and parses opaque tokens, hashes passwords and
normalises email addresses. The Go golden tests replay the same inputs through
internal/share.

Only pure functions appear here. Everything that needs a database is covered by
internal/share/scenario_test.go against the same schema, because a fixture could
not describe transaction interleaving anyway.

    PATH=/opt/homebrew/bin:$PATH .venv/bin/python scripts/export_share.py
"""
import json
import os
import sys
import tempfile

os.environ.setdefault("VIDORA_DATA_DIR", tempfile.mkdtemp(prefix="vidora-share-export-"))
os.environ.setdefault("VIDORA_DATABASE_KEY", "0" * 63 + "1")

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

from unittest import mock  # noqa: E402

from vidora import sharing, store  # noqa: E402


SESSION_SECRET = "0123456789abcdef0123456789abcdef"
SHARE_SECRET = "s" * 40
SALT = "00112233445566778899aabbccddeeff"
NOW = 1700000000

ENV = {
    "VIDORA_GOOGLE_CLIENT_ID": "client",
    "VIDORA_GOOGLE_CLIENT_SECRET": "test-secret",
    "VIDORA_GOOGLE_REDIRECT_URI": "http://localhost/auth/callback",
    "VIDORA_SESSION_SECRET": SHARE_SECRET,
    "VIDORA_AUTH_ALLOWED_EMAILS": "owner@example.com",
}


class FrozenClock:
    def time(self):
        return NOW


def constants():
    return {
        "token_pattern": sharing.TOKEN_PATTERN,
        "view_cookie": sharing.VIEW_COOKIE,
        "google_cookie": sharing.GOOGLE_COOKIE,
        "view_ttl": sharing.VIEW_TTL,
        "history_days": sharing.HISTORY_DAYS,
        "password_iterations": sharing.PASSWORD_ITERATIONS,
        "default_watermark": sharing._settings({}, NOW)["watermark_text"],
        "settings_fields": sorted(sharing.SETTINGS_FIELDS),
    }


def email_cases():
    values = [
        "Guest@Example.NET",
        "  spaced@example.com  ",
        "guest@example.com",
        "GUEST@EXAMPLE.COM",
        "no-at-sign",
        "guest@example",
        "guest@example.c",
        "@example.com",
        "guest@exa mple.com",
        "guest@example.com\n",
        "",
        "a" * 250 + "@example.com",
        "guest+tag@example.co.uk",
        "guest@example.technology",
    ]
    cases = []
    for value in values:
        try:
            cases.append({"value": value, "email": sharing._email(value)})
        except sharing.ShareError as error:
            cases.append({"value": value, "status": error.status, "message": str(error)})
    return cases


def mask_cases():
    return [{"value": value, "masked": sharing._masked_email(value)}
            for value in ("", "guest@example.net", "a@b.co", "GUEST@Example.NET")]


def password_cases():
    with mock.patch.object(sharing.secrets, "token_hex", lambda _size: SALT):
        encoded = sharing._password_hash("correct horse battery")
    attempts = [
        ("correct horse battery", encoded),
        ("correct horse batterY", encoded),
        ("", encoded),
        ("", ""),
        ("x" * 129, encoded),
        ("correct horse battery", encoded.replace(SALT, "zz")),
        ("correct horse battery", encoded.replace("$600000$", "$1000$")),
        ("correct horse battery", encoded.replace("pbkdf2_sha256", "scrypt")),
        ("correct horse battery", "not-a-hash"),
    ]
    return {
        "encoded": encoded,
        "attempts": [{"password": password, "encoded": value,
                      "matches": sharing._password_matches(password, value)}
                     for password, value in attempts],
    }


def token_cases():
    ids = [
        "0b6f9c62-7d2f-4a0e-9f7e-3e5f0f6f6a11",
        "ffffffff-ffff-4fff-bfff-ffffffffffff",
        "00000000-0000-4000-8000-000000000000",
    ]
    return [{"share_id": value, "token": sharing._share_token(value)}
            for value in ids]


def current_row(**overrides):
    row = {
        "label": "舊名稱",
        "password_hash": "",
        "expires_at": None,
        "max_views": None,
        "allowed_emails_json": "[]",
        "watermark_enabled": 1,
        "watermark_text": "僅供授權觀看",
        "subtitles_enabled": 1,
        "allow_chapters": 0,
    }
    row.update(overrides)
    return row


def settings_cases():
    cases = []

    def case(name, payload, current=None):
        entry = {"name": name, "payload": payload, "current": current}
        try:
            entry["settings"] = sharing._settings(payload, NOW, current)
        except sharing.ShareError as error:
            entry["status"] = error.status
            entry["message"] = str(error)
        cases.append(entry)

    case("empty", {})
    case("label_trimmed", {"label": "  Client copy  "})
    case("label_too_long", {"label": "x" * 81})
    case("label_control_character", {"label": "bad\tlabel"})
    case("label_not_string", {"label": 7})
    case("password_short", {"password": "short"})
    case("password_long", {"password": "x" * 129})
    case("password_exact_minimum", {"password": "12345678"})
    case("password_not_string", {"password": 12345678})
    case("max_views_zero", {"max_views": 0})
    case("max_views_too_large", {"max_views": 1_000_001})
    case("max_views_string", {"max_views": "5"})
    case("max_views_float", {"max_views": 5.0})
    case("max_views_one", {"max_views": 1})
    case("max_views_cleared", {"max_views": None})
    case("expiry_missing_timezone", {"expires_at": "2030-01-01T00:00:00"})
    case("expiry_past", {"expires_at": "2020-01-01T00:00:00+00:00"})
    case("expiry_zulu", {"expires_at": "2030-01-01T00:00:00Z"})
    case("expiry_offset", {"expires_at": "2030-01-01T08:00:00+08:00"})
    case("expiry_fractional", {"expires_at": "2030-01-01T00:00:00.250000+00:00"})
    case("expiry_garbage", {"expires_at": "tomorrow"})
    case("expiry_not_string", {"expires_at": 1900000000})
    case("expiry_cleared", {"expires_at": ""})
    case("emails_sorted_deduplicated", {"allowed_emails": ["B@example.com", "a@example.com", "A@example.com"]})
    case("emails_too_many", {"allowed_emails": [f"user{index}@example.com" for index in range(21)]})
    case("emails_not_list", {"allowed_emails": "guest@example.com"})
    case("emails_bad_address", {"allowed_emails": ["nope"]})
    case("watermark_disabled", {"watermark_enabled": False, "watermark_text": "私人"})
    case("watermark_not_boolean", {"watermark_enabled": 0})
    case("watermark_text_too_long", {"watermark_text": "x" * 81})
    case("subtitles_disabled", {"subtitles_enabled": False})
    case("chapters_enabled", {"allow_chapters": True})
    case("empty_payload_is_not_an_object", None)

    stored = current_row(
        label="保留名稱",
        password_hash="pbkdf2_sha256$600000$" + SALT + "$" + "0" * 64,
        expires_at=1_900_000_000,
        max_views=5,
        allowed_emails_json='["guest@example.net"]',
        watermark_enabled=0,
        watermark_text="保留浮水印",
        subtitles_enabled=0,
        allow_chapters=1,
    )
    case("current_inherited_by_omission", {}, stored)
    case("current_password_kept", {"label": "新名稱"}, stored)
    case("current_password_cleared", {"password": ""}, stored)
    case("current_expiry_kept", {}, stored)
    case("current_expiry_replaced", {"expires_at": "2031-01-01T00:00:00+00:00"}, stored)
    case("current_expiry_cleared", {"expires_at": None}, stored)
    case("current_max_views_cleared", {"max_views": None}, stored)
    case("current_emails_kept", {}, stored)
    return cases


def status_row(**overrides):
    row = {
        "revoked_at": None,
        "expires_at": None,
        "folder_id": None,
        "folder_owner": None,
        "owner": "owner@example.com",
        "folder_archived": None,
        "source_version": 3,
        "live_source_version": 3,
        "media_key": "owner@example.com/clip.mp4",
        "max_views": None,
        "view_count": 0,
    }
    row.update(overrides)
    return row


def status_cases():
    cases = []

    def case(name, row, now=NOW, capacity=True):
        cases.append({"name": name, "row": row, "now": now, "capacity": capacity,
                      "status": sharing._status(row, now, capacity)})

    case("active", status_row())
    case("revoked", status_row(revoked_at=NOW - 10))
    case("expired_exactly_now", status_row(expires_at=NOW))
    case("expired_in_the_past", status_row(expires_at=NOW - 1))
    case("expires_in_the_future", status_row(expires_at=NOW + 1))
    case("source_changed", status_row(live_source_version=4))
    case("source_missing", status_row(live_source_version=None))
    case("no_media_key", status_row(media_key=""))
    case("no_media_key_null", status_row(media_key=None))
    case("exhausted", status_row(max_views=1, view_count=1))
    case("exhausted_without_capacity", status_row(max_views=1, view_count=1), capacity=False)
    case("under_the_cap", status_row(max_views=2, view_count=1))
    case("folder_active", status_row(folder_id="folder-1", folder_owner="owner@example.com",
                                    folder_archived=0, source_version=0, live_source_version=None,
                                    media_key=None))
    case("folder_archived", status_row(folder_id="folder-1", folder_owner="owner@example.com",
                                       folder_archived=1, source_version=0,
                                       live_source_version=None, media_key=None))
    case("folder_owner_changed", status_row(folder_id="folder-1", folder_owner="other@example.com",
                                            folder_archived=0, source_version=0,
                                            live_source_version=None, media_key=None))
    return cases


def settings_with_frozen_salt():
    # The salt is random in production, so it is pinned here: otherwise every
    # password-bearing case would change on each run and --check could never pass.
    with mock.patch.object(sharing.secrets, "token_hex", lambda _size: SALT):
        return settings_cases()


def build():
    with mock.patch.dict(os.environ, ENV, clear=False):
        return {
            "constants": constants(),
            "emails": email_cases(),
            "masks": mask_cases(),
            "password": password_cases(),
            "tokens": token_cases(),
            "settings": settings_with_frozen_salt(),
            "status": status_cases(),
        }


FIXTURE = os.path.join(ROOT, "internal", "share", "testdata", "share.json")


def render():
    with mock.patch.object(sharing, "time", FrozenClock()):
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
            print(f"{FIXTURE} is stale; rerun scripts/export_share.py", file=sys.stderr)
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
