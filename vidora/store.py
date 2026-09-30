import json
import os
import sqlite3
import uuid
from contextlib import contextmanager
from datetime import datetime, timezone
from pathlib import Path


DATA_DIR = Path(os.environ.get("VIDORA_DATA_DIR", "./data")).resolve()
DB_PATH = DATA_DIR / "vidora.sqlite3"
DEFAULT_SETTINGS = {
    "font_size": 22,
    "font_color": "#ffffff",
    "background_color": "#111827",
    "background_opacity": 78,
    "position": "bottom",
    "glossary": [],
}


def _now():
    return datetime.now(timezone.utc).isoformat()


@contextmanager
def connect():
    DATA_DIR.mkdir(parents=True, exist_ok=True)
    connection = sqlite3.connect(DB_PATH, timeout=15)
    connection.row_factory = sqlite3.Row
    connection.execute("PRAGMA foreign_keys = ON")
    try:
        yield connection
        connection.commit()
    except Exception:
        connection.rollback()
        raise
    finally:
        connection.close()


def initialize():
    with connect() as db:
        db.executescript(
            """
            CREATE TABLE IF NOT EXISTS videos (
                id TEXT PRIMARY KEY,
                title TEXT NOT NULL,
                filename TEXT,
                media_key TEXT,
                media_type TEXT,
                duration_ms INTEGER NOT NULL DEFAULT 0,
                settings_json TEXT NOT NULL,
                created_at TEXT NOT NULL
            );
            CREATE TABLE IF NOT EXISTS transcript_segments (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
                ordinal INTEGER NOT NULL,
                start_ms INTEGER NOT NULL,
                end_ms INTEGER NOT NULL,
                source_text TEXT NOT NULL,
                translated_text TEXT NOT NULL DEFAULT ''
            );
            CREATE INDEX IF NOT EXISTS idx_segments_video_time
                ON transcript_segments(video_id, start_ms);
            """
        )


def _decode_video(row, with_segments=False):
    if row is None:
        return None
    video = dict(row)
    video["settings"] = json.loads(video.pop("settings_json"))
    video["has_media"] = bool(video.get("media_key"))
    if with_segments:
        video["segments"] = list_segments(video["id"])
    return video


def list_videos():
    with connect() as db:
        rows = db.execute(
            "SELECT * FROM videos ORDER BY created_at DESC"
        ).fetchall()
        result = []
        for row in rows:
            video = _decode_video(row)
            video["segment_count"] = db.execute(
                "SELECT COUNT(*) FROM transcript_segments WHERE video_id = ?",
                (video["id"],),
            ).fetchone()[0]
            result.append(video)
        return result


def get_video(video_id, with_segments=False):
    with connect() as db:
        row = db.execute("SELECT * FROM videos WHERE id = ?", (video_id,)).fetchone()
    return _decode_video(row, with_segments)


def create_video(title):
    title = " ".join(str(title).split())[:160]
    if not title:
        raise ValueError("請輸入影片名稱。")
    video_id = str(uuid.uuid4())
    with connect() as db:
        db.execute(
            "INSERT INTO videos(id, title, settings_json, created_at) VALUES (?, ?, ?, ?)",
            (video_id, title, json.dumps(DEFAULT_SETTINGS), _now()),
        )
    return get_video(video_id)


def update_video(video_id, values):
    allowed = {"title", "filename", "media_key", "media_type", "duration_ms"}
    updates = {key: value for key, value in values.items() if key in allowed}
    if "title" in updates:
        updates["title"] = " ".join(str(updates["title"]).split())[:160]
        if not updates["title"]:
            raise ValueError("影片名稱不能空白。")
    if "duration_ms" in updates:
        updates["duration_ms"] = max(0, int(updates["duration_ms"]))
    if not updates:
        return get_video(video_id)
    columns = ", ".join(f"{key} = ?" for key in updates)
    with connect() as db:
        cursor = db.execute(
            f"UPDATE videos SET {columns} WHERE id = ?",
            (*updates.values(), video_id),
        )
        if cursor.rowcount == 0:
            return None
    return get_video(video_id)


def replace_media(video_id, filename, media_key, media_type):
    with connect() as db:
        row = db.execute(
            "SELECT media_key FROM videos WHERE id = ?", (video_id,)
        ).fetchone()
        if row is None:
            return None, None
        previous_key = row["media_key"]
        if previous_key and previous_key != media_key:
            db.execute("DELETE FROM transcript_segments WHERE video_id = ?", (video_id,))
        db.execute(
            "UPDATE videos SET filename = ?, media_key = ?, media_type = ? WHERE id = ?",
            (filename, media_key, media_type, video_id),
        )
    return get_video(video_id), previous_key


def update_settings(video_id, settings):
    current = get_video(video_id)
    if current is None:
        return None
    merged = dict(current["settings"])
    merged.update(settings)
    merged["font_size"] = min(48, max(12, int(merged.get("font_size", 22))))
    merged["background_opacity"] = min(
        100, max(0, int(merged.get("background_opacity", 78)))
    )
    if merged.get("position") not in {"top", "middle", "bottom"}:
        merged["position"] = "bottom"
    for key in ("font_color", "background_color"):
        value = str(merged.get(key, ""))
        if not value.startswith("#") or len(value) not in (4, 7):
            merged[key] = DEFAULT_SETTINGS[key]
    glossary = merged.get("glossary", [])
    merged["glossary"] = [
        {"source": str(item.get("source", ""))[:100], "target": str(item.get("target", ""))[:100]}
        for item in glossary[:100]
        if isinstance(item, dict) and str(item.get("source", "")).strip()
    ] if isinstance(glossary, list) else []
    with connect() as db:
        db.execute(
            "UPDATE videos SET settings_json = ? WHERE id = ?",
            (json.dumps(merged, ensure_ascii=False), video_id),
        )
    return get_video(video_id)


def list_segments(video_id):
    with connect() as db:
        rows = db.execute(
            "SELECT id, ordinal, start_ms, end_ms, source_text, translated_text "
            "FROM transcript_segments WHERE video_id = ? ORDER BY ordinal",
            (video_id,),
        ).fetchall()
    return [dict(row) for row in rows]


def replace_segments(video_id, segments):
    normalized = []
    for index, item in enumerate(segments):
        start = max(0, int(item.get("start_ms", 0)))
        end = max(start + 1, int(item.get("end_ms", start + 1)))
        source = str(item.get("source_text", item.get("original_text", item.get("text", "")))).strip()
        translated = str(item.get("translated_text", item.get("translation", ""))).strip()
        if source or translated:
            normalized.append((video_id, index, start, end, source[:10000], translated[:10000]))
    with connect() as db:
        exists = db.execute("SELECT 1 FROM videos WHERE id = ?", (video_id,)).fetchone()
        if exists is None:
            return None
        db.execute("DELETE FROM transcript_segments WHERE video_id = ?", (video_id,))
        db.executemany(
            "INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text, translated_text) "
            "VALUES (?, ?, ?, ?, ?, ?)",
            normalized,
        )
    return list_segments(video_id)


def update_translations(video_id, translations):
    with connect() as db:
        db.executemany(
            "UPDATE transcript_segments SET translated_text = ? WHERE id = ? AND video_id = ?",
            [(str(text)[:10000], segment_id, video_id) for segment_id, text in translations],
        )
    return list_segments(video_id)


def delete_video(video_id):
    with connect() as db:
        row = db.execute("SELECT media_key FROM videos WHERE id = ?", (video_id,)).fetchone()
        if row is None:
            return None
        media_key = row["media_key"]
        db.execute("DELETE FROM videos WHERE id = ?", (video_id,))
    return media_key
