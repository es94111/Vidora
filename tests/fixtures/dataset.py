"""One deterministic dataset that both implementations must reproduce.

The dataset is built through the public ``store``/``sharing`` helpers, then
projected to ``snapshot()``: a JSON document holding only caller-visible
values. Random UUIDs, share tokens and wall-clock timestamps are replaced by
stable placeholders, so a Go test can rebuild the same data and diff the
projection against ``dataset.json`` instead of comparing source strings.

Run ``python -m tests.fixtures.dataset`` to regenerate the golden file after an
intentional behaviour change; review the diff before committing it.
"""

import json
import os
import re
import sys
import tempfile
from pathlib import Path

from vidora import auth, sharing, store

OWNER = "fixture@example.com"
GOLDEN = Path(__file__).with_name("dataset.json")

AUTH_ENV = {
    "VIDORA_GOOGLE_CLIENT_ID": "client",
    "VIDORA_GOOGLE_CLIENT_SECRET": "test-secret",
    "VIDORA_GOOGLE_REDIRECT_URI": "http://localhost/auth/callback",
    "VIDORA_SESSION_SECRET": "s" * 40,
    "VIDORA_AUTH_ALLOWED_EMAILS": OWNER,
}

SEGMENTS = [
    {
        "start_ms": 0,
        "end_ms": 1200,
        "source_text": "Hello world",
        "translated_text": "你好世界",
        "speaker": "A",
    },
    {
        "start_ms": 1200,
        "end_ms": 2600,
        "source_text": "Second line",
        "translated_text": "第二行",
    },
]

SHARE_PAYLOAD = {
    "label": "fixture",
    "max_views": 7,
    "allowed_emails": ["guest@example.net"],
    "watermark_text": "僅供授權觀看",
    "allow_ai": True,
    "ai_anonymous_limit": 2,
    "allow_chapters": True,
}


def build(owner=OWNER):
    """Create the fixture rows and return the handles the tests need."""
    folder = store.create_folder("遷移測試資料夾", owner=owner)
    video = store.create_video("Fixture video", folder["id"], owner=owner)
    store.replace_media(video["id"], "fixture.mp4", f"{owner}/fixture.mp4", "video/mp4")
    store.update_video(
        video["id"],
        {"translated_title": "測試影片", "source_url": "https://example.com/fixture"},
        owner=owner,
    )
    store.replace_segments(video["id"], SEGMENTS, owner=owner)
    store.update_subtitles(
        video["id"],
        [{"type": "replace", "find": "你好世界", "replace": "你好，世界", "fields": ["translated_text"]}],
        owner=owner,
    )
    share = sharing.create_share(video["id"], owner, SHARE_PAYLOAD)
    return {"folder": folder, "video": store.get_video(video["id"], owner=owner), "share": share}


def snapshot(handles, owner=OWNER):
    """Project the fixture into stable, id- and clock-free JSON."""
    token = handles["share"]["path"].split("/")[2]
    token_ok = re.fullmatch(sharing.TOKEN_PATTERN, token) is not None
    video = store.get_video(handles["video"]["id"], owner=owner, with_segments=True)
    return {
        "owner": owner,
        "folder": {"name": handles["folder"]["name"], "video_count": 1},
        "video": {
            "title": video["title"],
            "translated_title": video["translated_title"],
            "source_url": video["source_url"],
            "media_type": video["media_type"],
            "subtitle_revision": store.subtitle_revision(handles["video"]["id"], owner=owner),
            "segments": [
                {
                    "ordinal": item["ordinal"],
                    "start_ms": item["start_ms"],
                    "end_ms": item["end_ms"],
                    "source_text": item["source_text"],
                    "translated_text": item["translated_text"],
                    "speaker": item.get("speaker") or "",
                }
                for item in video["segments"]
            ],
        },
        "share": {
            "label": handles["share"]["label"],
            "max_views": handles["share"]["max_views"],
            "allowed_emails": handles["share"]["allowed_emails"],
            "watermark_text": handles["share"]["watermark_text"],
            "allow_ai": handles["share"]["allow_ai"],
            "ai_anonymous_limit": handles["share"]["ai_anonymous_limit"],
            "allow_chapters": handles["share"]["allow_chapters"],
            "status": handles["share"]["status"],
            "token_shape": "/s/<token>/" if token_ok else "unexpected",
            "access_gate": sharing.share_info(token),
        },
    }


def dump(document):
    return json.dumps(document, ensure_ascii=False, indent=2, sort_keys=True) + "\n"


def main():
    """Rebuild the dataset in a throwaway directory and write the golden file."""
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        os.environ.update(AUTH_ENV)
        os.environ["VIDORA_DATABASE_KEY"] = "17" * 32
        store.DATA_DIR = root
        store.DB_PATH = root / "vidora.sqlite3"
        store.initialize()
        assert auth.validate_config()
        GOLDEN.write_text(dump(snapshot(build())), encoding="utf-8")
    print(f"wrote {GOLDEN}")


if __name__ == "__main__":
    sys.exit(main())
