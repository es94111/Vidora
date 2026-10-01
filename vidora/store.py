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
    "caption_mode": "bilingual",
    "caption_format": "vtt",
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
            CREATE TABLE IF NOT EXISTS folders (
                id TEXT PRIMARY KEY,
                name TEXT NOT NULL,
                archived INTEGER NOT NULL DEFAULT 0,
                created_at TEXT NOT NULL
            );
            CREATE TABLE IF NOT EXISTS videos (
                id TEXT PRIMARY KEY,
                title TEXT NOT NULL,
                filename TEXT,
                media_size_bytes INTEGER NOT NULL DEFAULT 0,
                media_key TEXT,
                media_type TEXT,
                duration_ms INTEGER NOT NULL DEFAULT 0,
                settings_json TEXT NOT NULL,
                created_at TEXT NOT NULL,
                folder_id TEXT REFERENCES folders(id),
                favorite INTEGER NOT NULL DEFAULT 0,
                last_played_ms INTEGER NOT NULL DEFAULT 0,
                source_url TEXT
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
            CREATE TABLE IF NOT EXISTS reading_assets (
                video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
                kind TEXT NOT NULL,
                body TEXT NOT NULL,
                updated_at TEXT NOT NULL,
                PRIMARY KEY(video_id, kind)
            );
            CREATE TABLE IF NOT EXISTS processing_jobs (
                id TEXT PRIMARY KEY,
                video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
                status TEXT NOT NULL,
                step TEXT NOT NULL,
                progress INTEGER NOT NULL DEFAULT 0,
                language TEXT NOT NULL DEFAULT '',
                auto_process INTEGER NOT NULL DEFAULT 0,
                error TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL,
                finished_at TEXT
            );
            CREATE INDEX IF NOT EXISTS idx_processing_jobs_video_created
                ON processing_jobs(video_id, created_at DESC);
            """
        )
        # Migrate databases created by the single-list v1 schema.
        columns = {row["name"] for row in db.execute("PRAGMA table_info(videos)")}
        migrations = {
            "folder_id": "TEXT REFERENCES folders(id)",
            "media_size_bytes": "INTEGER NOT NULL DEFAULT 0",
            "favorite": "INTEGER NOT NULL DEFAULT 0",
            "last_played_ms": "INTEGER NOT NULL DEFAULT 0",
            "source_url": "TEXT",
        }
        for name, declaration in migrations.items():
            if name not in columns:
                db.execute(f"ALTER TABLE videos ADD COLUMN {name} {declaration}")
        unassigned = db.execute(
            "SELECT 1 FROM videos WHERE folder_id IS NULL LIMIT 1"
        ).fetchone()
        if unassigned:
            folder = db.execute(
                "SELECT id FROM folders WHERE name = ? ORDER BY created_at LIMIT 1",
                ("未分類",),
            ).fetchone()
            folder_id = folder["id"] if folder else str(uuid.uuid4())
            if not folder:
                db.execute(
                    "INSERT INTO folders(id, name, created_at) VALUES (?, ?, ?)",
                    (folder_id, "未分類", _now()),
                )
            db.execute("UPDATE videos SET folder_id = ? WHERE folder_id IS NULL", (folder_id,))
        db.execute(
            "UPDATE processing_jobs SET status = 'failed', step = '伺服器重新啟動，工作已中斷', "
            "error = '伺服器重新啟動時，背景工作尚未完成。可從影片動作選單重新處理。', "
            "updated_at = ?, finished_at = ? WHERE status IN ('queued', 'running')",
            (_now(), _now()),
        )


def _decode_video(row, with_segments=False):
    if row is None:
        return None
    video = dict(row)
    video["settings"] = {**DEFAULT_SETTINGS, **json.loads(video.pop("settings_json"))}
    video["has_media"] = bool(video.get("media_key"))
    video["favorite"] = bool(video.get("favorite", 0))
    video["folder_archived"] = bool(video.get("folder_archived", 0))
    if with_segments:
        video["segments"] = list_segments(video["id"])
    return video


def list_videos(folder_id=None, archived=None):
    clauses = []
    params = []
    if folder_id is not None:
        clauses.append("v.folder_id = ?")
        params.append(folder_id)
    if archived is not None:
        clauses.append("COALESCE(f.archived, 0) = ?")
        params.append(int(bool(archived)))
    where = f"WHERE {' AND '.join(clauses)}" if clauses else ""
    with connect() as db:
        rows = db.execute(
            f"SELECT v.*, f.name AS folder_name, f.archived AS folder_archived "
            f"FROM videos v LEFT JOIN folders f ON f.id = v.folder_id {where} "
            "ORDER BY v.favorite DESC, v.last_played_ms DESC, v.created_at DESC",
            params,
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
        row = db.execute(
            "SELECT v.*, f.name AS folder_name, f.archived AS folder_archived "
            "FROM videos v LEFT JOIN folders f ON f.id = v.folder_id WHERE v.id = ?",
            (video_id,),
        ).fetchone()
    return _decode_video(row, with_segments)


def list_folders(archived=None):
    with connect() as db:
        where = "WHERE archived = ?" if archived is not None else ""
        params = (int(bool(archived)),) if archived is not None else ()
        rows = db.execute(
            f"SELECT f.*, COUNT(v.id) AS video_count FROM folders f "
            f"LEFT JOIN videos v ON v.folder_id = f.id {where} "
            "GROUP BY f.id ORDER BY f.archived ASC, f.name COLLATE NOCASE ASC",
            params,
        ).fetchall()
    return [dict(row) | {"archived": bool(row["archived"])} for row in rows]


def get_folder(folder_id):
    with connect() as db:
        row = db.execute("SELECT * FROM folders WHERE id = ?", (folder_id,)).fetchone()
    if row is None:
        return None
    folder = dict(row)
    folder["archived"] = bool(folder["archived"])
    return folder


def create_folder(name):
    name = " ".join(str(name or "").split())[:120]
    if not name:
        raise ValueError("請輸入資料夾名稱。")
    folder_id = str(uuid.uuid4())
    with connect() as db:
        duplicate = db.execute(
            "SELECT 1 FROM folders WHERE lower(name) = lower(?)", (name,)
        ).fetchone()
        if duplicate:
            raise ValueError("已有同名資料夾。")
        db.execute(
            "INSERT INTO folders(id, name, created_at) VALUES (?, ?, ?)",
            (folder_id, name, _now()),
        )
    return get_folder(folder_id)


def update_folder(folder_id, values):
    updates = {}
    if "name" in values:
        name = " ".join(str(values["name"] or "").split())[:120]
        if not name:
            raise ValueError("資料夾名稱不能空白。")
        updates["name"] = name
    if "archived" in values:
        if values["archived"] not in (True, False, 0, 1):
            raise ValueError("archived 必須是布林值。")
        updates["archived"] = int(bool(values["archived"]))
    if not updates:
        return get_folder(folder_id)
    if "name" in updates:
        with connect() as db:
            duplicate = db.execute(
                "SELECT 1 FROM folders WHERE lower(name) = lower(?) AND id != ?",
                (updates["name"], folder_id),
            ).fetchone()
            if duplicate:
                raise ValueError("已有同名資料夾。")
    columns = ", ".join(f"{key} = ?" for key in updates)
    with connect() as db:
        cursor = db.execute(
            f"UPDATE folders SET {columns} WHERE id = ?",
            (*updates.values(), folder_id),
        )
        if cursor.rowcount == 0:
            return None
    return get_folder(folder_id)


def create_video(title, folder_id=None, source_url=None):
    title = " ".join(str(title or "").split())[:160]
    if not title:
        raise ValueError("請輸入影片名稱。")
    video_id = str(uuid.uuid4())
    with connect() as db:
        if folder_id is None:
            folder = db.execute(
                "SELECT id FROM folders WHERE archived = 0 ORDER BY created_at LIMIT 1"
            ).fetchone()
            if folder is None:
                folder_id = str(uuid.uuid4())
                db.execute(
                    "INSERT INTO folders(id, name, created_at) VALUES (?, ?, ?)",
                    (folder_id, "未分類", _now()),
                )
            else:
                folder_id = folder["id"]
        else:
            folder = db.execute(
                "SELECT id FROM folders WHERE id = ? AND archived = 0", (folder_id,)
            ).fetchone()
            if folder is None:
                raise ValueError("找不到使用中的資料夾。")
        db.execute(
            "INSERT INTO videos(id, title, settings_json, created_at, folder_id, source_url) "
            "VALUES (?, ?, ?, ?, ?, ?)",
            (video_id, title, json.dumps(DEFAULT_SETTINGS), _now(), folder_id, source_url),
        )
    return get_video(video_id)


def update_video(video_id, values):
    allowed = {
        "title", "filename", "media_size_bytes", "media_key", "media_type", "duration_ms",
        "folder_id", "favorite", "last_played_ms", "source_url",
    }
    updates = {key: value for key, value in values.items() if key in allowed}
    if "title" in updates:
        updates["title"] = " ".join(str(updates["title"] or "").split())[:160]
        if not updates["title"]:
            raise ValueError("影片名稱不能空白。")
    if "duration_ms" in updates:
        updates["duration_ms"] = max(0, int(updates["duration_ms"]))
    if "media_size_bytes" in updates:
        updates["media_size_bytes"] = max(0, int(updates["media_size_bytes"]))
    if "last_played_ms" in updates:
        updates["last_played_ms"] = max(0, int(updates["last_played_ms"]))
    if "favorite" in updates:
        if updates["favorite"] not in (True, False, 0, 1):
            raise ValueError("favorite 必須是布林值。")
        updates["favorite"] = int(bool(updates["favorite"]))
    if "folder_id" in updates:
        with connect() as db:
            folder = db.execute(
                "SELECT id FROM folders WHERE id = ? AND archived = 0",
                (updates["folder_id"],),
            ).fetchone()
        if folder is None:
            raise ValueError("找不到使用中的資料夾。")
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
            db.execute("DELETE FROM reading_assets WHERE video_id = ?", (video_id,))
        db.execute(
            "UPDATE videos SET filename = ?, media_key = ?, media_type = ?, last_played_ms = 0 WHERE id = ?",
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
    if merged.get("caption_mode") not in {"none", "translated", "bilingual"}:
        merged["caption_mode"] = "bilingual"
    if merged.get("caption_format") not in {"ass", "vtt"}:
        merged["caption_format"] = "vtt"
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
        db.execute("DELETE FROM reading_assets WHERE video_id = ?", (video_id,))
        db.executemany(
            "INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text, translated_text) "
            "VALUES (?, ?, ?, ?, ?, ?)",
            normalized,
        )
    return list_segments(video_id)


def update_translations(video_id, translations):
    with connect() as db:
        db.execute("DELETE FROM reading_assets WHERE video_id = ?", (video_id,))
        db.executemany(
            "UPDATE transcript_segments SET translated_text = ? WHERE id = ? AND video_id = ?",
            [(str(text)[:10000], segment_id, video_id) for segment_id, text in translations],
        )
    return list_segments(video_id)


def update_segment(video_id, segment_id, values):
    allowed = {"start_ms", "end_ms", "source_text", "translated_text"}
    updates = {key: values[key] for key in allowed if key in values}
    if not updates:
        return None
    current = None
    with connect() as db:
        db.execute("DELETE FROM reading_assets WHERE video_id = ?", (video_id,))
        current = db.execute(
            "SELECT start_ms, end_ms FROM transcript_segments WHERE id = ? AND video_id = ?",
            (segment_id, video_id),
        ).fetchone()
        if current is None:
            return None
        start = max(0, int(updates.get("start_ms", current["start_ms"])))
        end = max(start + 1, int(updates.get("end_ms", current["end_ms"])))
        if end - start > 3_600_000:
            raise ValueError("字幕片段不可超過一小時。")
        source = str(updates.get("source_text", ""))[:10000] if "source_text" in updates else None
        translated = str(updates.get("translated_text", ""))[:10000] if "translated_text" in updates else None
        db.execute(
            "UPDATE transcript_segments SET start_ms = ?, end_ms = ?, "
            "source_text = COALESCE(?, source_text), translated_text = COALESCE(?, translated_text) "
            "WHERE id = ? AND video_id = ?",
            (start, end, source, translated, segment_id, video_id),
        )
        row = db.execute(
            "SELECT id, ordinal, start_ms, end_ms, source_text, translated_text "
            "FROM transcript_segments WHERE id = ? AND video_id = ?",
            (segment_id, video_id),
        ).fetchone()
    return dict(row)


def get_reading_assets(video_id):
    with connect() as db:
        rows = db.execute(
            "SELECT kind, body, updated_at FROM reading_assets WHERE video_id = ?",
            (video_id,),
        ).fetchall()
    return {row["kind"]: {"body": row["body"], "updated_at": row["updated_at"]} for row in rows}


def _decode_job(row):
    if row is None:
        return None
    job = dict(row)
    job["auto_process"] = bool(job["auto_process"])
    return job


def create_processing_job(video_id, language="", auto_process=False):
    job_id = str(uuid.uuid4())
    now = _now()
    with connect() as db:
        active = db.execute(
            "SELECT id FROM processing_jobs WHERE video_id = ? AND status IN ('queued', 'running')",
            (video_id,),
        ).fetchone()
        if active:
            raise ValueError("這部影片已在處理中。")
        db.execute(
            "INSERT INTO processing_jobs(id, video_id, status, step, progress, language, auto_process, created_at, updated_at) "
            "VALUES (?, ?, 'queued', '等待處理', 0, ?, ?, ?, ?)",
            (job_id, video_id, str(language or "")[:20], int(bool(auto_process)), now, now),
        )
    return get_processing_job(job_id)


def update_processing_job(job_id, values):
    allowed = {"status", "step", "progress", "error"}
    updates = {key: values[key] for key in allowed if key in values}
    if "status" in updates and updates["status"] not in {"queued", "running", "completed", "failed"}:
        raise ValueError("工作狀態不正確。")
    if "step" in updates:
        updates["step"] = str(updates["step"])[:200]
    if "error" in updates:
        updates["error"] = str(updates["error"])[:2000]
    if "progress" in updates:
        updates["progress"] = min(100, max(0, int(updates["progress"])))
    updates["updated_at"] = _now()
    columns = ", ".join(f"{key} = ?" for key in updates)
    with connect() as db:
        cursor = db.execute(
            f"UPDATE processing_jobs SET {columns}, finished_at = CASE "
            "WHEN ? IN ('completed', 'failed') THEN ? ELSE finished_at END WHERE id = ?",
            (*updates.values(), updates.get("status", ""), _now(), job_id),
        )
        if cursor.rowcount == 0:
            return None
        row = db.execute("SELECT * FROM processing_jobs WHERE id = ?", (job_id,)).fetchone()
    return _decode_job(row)


def get_processing_job(job_id):
    with connect() as db:
        row = db.execute("SELECT * FROM processing_jobs WHERE id = ?", (job_id,)).fetchone()
    return _decode_job(row)


def latest_processing_job(video_id):
    with connect() as db:
        row = db.execute(
            "SELECT * FROM processing_jobs WHERE video_id = ? ORDER BY created_at DESC LIMIT 1",
            (video_id,),
        ).fetchone()
    return _decode_job(row)


def list_processing_jobs(active_only=False):
    where = "WHERE j.status IN ('queued', 'running')" if active_only else ""
    with connect() as db:
        rows = db.execute(
            f"SELECT j.*, v.title AS video_title FROM processing_jobs j "
            f"JOIN videos v ON v.id = j.video_id {where} ORDER BY j.created_at DESC",
        ).fetchall()
    return [_decode_job(row) for row in rows]


def save_reading_assets(video_id, assets):
    updated = _now()
    with connect() as db:
        if db.execute("SELECT 1 FROM videos WHERE id = ?", (video_id,)).fetchone() is None:
            return None
        db.executemany(
            "INSERT INTO reading_assets(video_id, kind, body, updated_at) VALUES (?, ?, ?, ?) "
            "ON CONFLICT(video_id, kind) DO UPDATE SET body = excluded.body, updated_at = excluded.updated_at",
            [(video_id, kind, str(body), updated) for kind, body in assets.items()],
        )
    return get_reading_assets(video_id)


def delete_video(video_id):
    with connect() as db:
        row = db.execute("SELECT media_key FROM videos WHERE id = ?", (video_id,)).fetchone()
        if row is None:
            return None
        media_key = row["media_key"]
        db.execute("DELETE FROM videos WHERE id = ?", (video_id,))
    return media_key
