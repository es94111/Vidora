import json
import os
import sqlite3
import uuid
from contextlib import contextmanager
from datetime import datetime, timedelta, timezone
from pathlib import Path

from . import migrations


DATA_DIR = Path(os.environ.get("VIDORA_DATA_DIR", "./data")).resolve()
DB_PATH = DATA_DIR / "vidora.sqlite3"
SEGMENT_EDIT_COALESCE_SECONDS = 600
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


def migration_owner():
    return os.environ.get("VIDORA_MIGRATION_OWNER", "").strip().lower() or "local"


def initialize():
    DATA_DIR.mkdir(parents=True, exist_ok=True)
    connection = sqlite3.connect(DB_PATH, timeout=15, isolation_level=None)
    try:
        connection.row_factory = sqlite3.Row
        connection.execute("PRAGMA foreign_keys = ON")
        migrations.upgrade(connection, DATA_DIR / "backups", migration_owner())
    finally:
        connection.close()
    with connect() as db:
        db.execute(
            "UPDATE processing_jobs SET status = 'failed', step = '伺服器重新啟動，工作已中斷', "
            "error = '伺服器重新啟動時，背景工作尚未完成。可從影片動作選單重新處理。', "
            "updated_at = ?, finished_at = ? WHERE status IN ('queued', 'running')",
            (_now(), _now()),
        )


def _scoped(column, owner):
    """SQL fragment limiting a query to one owner; ``owner=None`` means unscoped."""
    if owner is None:
        return "", ()
    return f" AND {column} = ?", (owner,)


def _owns(db, video_id, owner):
    if owner is None:
        return True
    return db.execute(
        "SELECT 1 FROM videos WHERE id = ? AND owner = ?", (video_id, owner)
    ).fetchone() is not None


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


def list_videos(folder_id=None, archived=None, owner=None):
    clauses = []
    params = []
    if owner is not None:
        clauses.append("v.owner = ?")
        params.append(owner)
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


def get_video(video_id, with_segments=False, owner=None):
    scope, scope_params = _scoped("v.owner", owner)
    with connect() as db:
        row = db.execute(
            "SELECT v.*, f.name AS folder_name, f.archived AS folder_archived "
            f"FROM videos v LEFT JOIN folders f ON f.id = v.folder_id WHERE v.id = ?{scope}",
            (video_id, *scope_params),
        ).fetchone()
    return _decode_video(row, with_segments)


def list_folders(archived=None, owner=None):
    clauses = []
    params = []
    if owner is not None:
        clauses.append("f.owner = ?")
        params.append(owner)
    if archived is not None:
        clauses.append("f.archived = ?")
        params.append(int(bool(archived)))
    where = f"WHERE {' AND '.join(clauses)}" if clauses else ""
    with connect() as db:
        rows = db.execute(
            f"SELECT f.*, COUNT(v.id) AS video_count FROM folders f "
            f"LEFT JOIN videos v ON v.folder_id = f.id {where} "
            "GROUP BY f.id ORDER BY f.archived ASC, f.name COLLATE NOCASE ASC",
            params,
        ).fetchall()
    return [dict(row) | {"archived": bool(row["archived"])} for row in rows]


def get_folder(folder_id, owner=None):
    scope, scope_params = _scoped("owner", owner)
    with connect() as db:
        row = db.execute(
            f"SELECT * FROM folders WHERE id = ?{scope}", (folder_id, *scope_params)
        ).fetchone()
    if row is None:
        return None
    folder = dict(row)
    folder["archived"] = bool(folder["archived"])
    return folder


def create_folder(name, owner=None):
    name = " ".join(str(name or "").split())[:120]
    if not name:
        raise ValueError("請輸入資料夾名稱。")
    owner = owner or ""
    folder_id = str(uuid.uuid4())
    with connect() as db:
        duplicate = db.execute(
            "SELECT 1 FROM folders WHERE lower(name) = lower(?) AND owner = ?",
            (name, owner),
        ).fetchone()
        if duplicate:
            raise ValueError("已有同名資料夾。")
        now = _now()
        db.execute(
            "INSERT INTO folders(id, name, created_at, owner, updated_at) VALUES (?, ?, ?, ?, ?)",
            (folder_id, name, now, owner, now),
        )
    return get_folder(folder_id)


def update_folder(folder_id, values, owner=None):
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
    scope, scope_params = _scoped("owner", owner)
    with connect() as db:
        current = db.execute(
            f"SELECT owner FROM folders WHERE id = ?{scope}", (folder_id, *scope_params)
        ).fetchone()
        if current is None:
            return None
        if not updates:
            return get_folder(folder_id)
        if "name" in updates:
            duplicate = db.execute(
                "SELECT 1 FROM folders WHERE lower(name) = lower(?) AND id != ? AND owner = ?",
                (updates["name"], folder_id, current["owner"]),
            ).fetchone()
            if duplicate:
                raise ValueError("已有同名資料夾。")
        columns = ", ".join(f"{key} = ?" for key in updates)
        db.execute(
            f"UPDATE folders SET {columns}, updated_at = ? WHERE id = ?",
            (*updates.values(), _now(), folder_id),
        )
    return get_folder(folder_id)


def create_video(title, folder_id=None, source_url=None, owner=None):
    title = " ".join(str(title or "").split())[:160]
    if not title:
        raise ValueError("請輸入影片名稱。")
    owner = owner or ""
    video_id = str(uuid.uuid4())
    with connect() as db:
        if folder_id is None:
            folder = db.execute(
                "SELECT id FROM folders WHERE archived = 0 AND owner = ? "
                "ORDER BY created_at LIMIT 1",
                (owner,),
            ).fetchone()
            if folder is None:
                folder_id = str(uuid.uuid4())
                now = _now()
                db.execute(
                    "INSERT INTO folders(id, name, created_at, owner, updated_at) "
                    "VALUES (?, ?, ?, ?, ?)",
                    (folder_id, "未分類", now, owner, now),
                )
            else:
                folder_id = folder["id"]
        else:
            folder = db.execute(
                "SELECT id FROM folders WHERE id = ? AND archived = 0 AND owner = ?",
                (folder_id, owner),
            ).fetchone()
            if folder is None:
                raise ValueError("找不到使用中的資料夾。")
        db.execute(
            "INSERT INTO videos(id, title, settings_json, created_at, folder_id, source_url, owner) "
            "VALUES (?, ?, ?, ?, ?, ?, ?)",
            (video_id, title, json.dumps(DEFAULT_SETTINGS), _now(), folder_id, source_url, owner),
        )
    return get_video(video_id)


def update_video(video_id, values, owner=None):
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
    scope, scope_params = _scoped("owner", owner)
    with connect() as db:
        current = db.execute(
            f"SELECT owner FROM videos WHERE id = ?{scope}", (video_id, *scope_params)
        ).fetchone()
        if current is None:
            return None
        if "folder_id" in updates:
            folder = db.execute(
                "SELECT id FROM folders WHERE id = ? AND archived = 0 AND owner = ?",
                (updates["folder_id"], current["owner"]),
            ).fetchone()
            if folder is None:
                raise ValueError("找不到使用中的資料夾。")
        if updates:
            columns = ", ".join(f"{key} = ?" for key in updates)
            db.execute(
                f"UPDATE videos SET {columns} WHERE id = ?",
                (*updates.values(), video_id),
            )
    return get_video(video_id)


def _video_context(db, video_id):
    return db.execute(
        "SELECT owner, media_key, current_source_version, current_subtitle_revision "
        "FROM videos WHERE id = ?",
        (video_id,),
    ).fetchone()


def _owned_context(db, video_id, owner):
    context = _video_context(db, video_id)
    if context is None or (owner is not None and context["owner"] != owner):
        return None
    return context


def _archive_subtitles(db, video_id, reason, coalesce_seconds=0):
    """Keep a snapshot of the live subtitles before they are overwritten.

    A video that was migrated already holds a snapshot for its current revision,
    and rapid manual edits can be folded into the snapshot taken just before.
    """
    context = _video_context(db, video_id)
    if context is None:
        return None
    revision = context["current_subtitle_revision"]
    has_segments = db.execute(
        "SELECT 1 FROM transcript_segments WHERE video_id = ? LIMIT 1", (video_id,)
    ).fetchone()
    if has_segments is None:
        return None
    already = db.execute(
        "SELECT 1 FROM transcript_versions WHERE video_id = ? AND revision = ?",
        (video_id, revision),
    ).fetchone()
    if already is not None:
        return None
    if coalesce_seconds > 0:
        cutoff = (datetime.now(timezone.utc) - timedelta(seconds=coalesce_seconds)).isoformat()
        recent = db.execute(
            "SELECT 1 FROM transcript_versions WHERE video_id = ? AND created_at >= ?",
            (video_id, cutoff),
        ).fetchone()
        if recent is not None:
            return None
    source_version = context["current_source_version"]
    asset = db.execute(
        "SELECT id FROM media_assets WHERE video_id = ? AND source_version = ? "
        "ORDER BY created_at DESC LIMIT 1",
        (video_id, source_version),
    ).fetchone()
    version_id = str(uuid.uuid4())
    db.execute(
        "INSERT INTO transcript_versions(id, video_id, owner, kind, revision, source_version, "
        "source_asset_id, reason, created_at) VALUES (?, ?, ?, 'archived', ?, ?, ?, ?, ?)",
        (
            version_id,
            video_id,
            context["owner"],
            revision,
            source_version,
            asset["id"] if asset else None,
            str(reason)[:80],
            _now(),
        ),
    )
    db.execute(
        "INSERT INTO transcript_version_segments(version_id, ordinal, start_ms, end_ms, source_text, translated_text) "
        "SELECT ?, ordinal, start_ms, end_ms, source_text, translated_text "
        "FROM transcript_segments WHERE video_id = ? ORDER BY ordinal",
        (version_id, video_id),
    )
    return version_id


def _archive_reading_assets(db, video_id, kinds=None):
    context = _video_context(db, video_id)
    if context is None:
        return
    query = "SELECT kind, body FROM reading_assets WHERE video_id = ?"
    params = [video_id]
    if kinds is not None:
        kinds = list(kinds)
        if not kinds:
            return
        query += f" AND kind IN ({', '.join('?' for _ in kinds)})"
        params.extend(kinds)
    created = _now()
    for row in db.execute(query, params).fetchall():
        version = db.execute(
            "SELECT COALESCE(MAX(version), 0) + 1 FROM reading_asset_versions WHERE video_id = ? AND kind = ?",
            (video_id, row["kind"]),
        ).fetchone()[0]
        db.execute(
            "INSERT INTO reading_asset_versions(video_id, owner, kind, version, body, status, "
            "source_revision, created_at) VALUES (?, ?, ?, ?, ?, 'superseded', ?, ?)",
            (
                video_id,
                context["owner"],
                row["kind"],
                version,
                row["body"],
                context["current_subtitle_revision"],
                created,
            ),
        )


def _bump_subtitle_revision(db, video_id):
    db.execute(
        "UPDATE videos SET current_subtitle_revision = current_subtitle_revision + 1 WHERE id = ?",
        (video_id,),
    )


def replace_media(video_id, filename, media_key, media_type):
    with connect() as db:
        context = _video_context(db, video_id)
        if context is None:
            return None, None
        previous_key = context["media_key"]
        source_version = context["current_source_version"]
        switching = bool(previous_key) and previous_key != media_key
        if switching:
            _archive_subtitles(db, video_id, "source-switch")
            _archive_reading_assets(db, video_id)
            db.execute("DELETE FROM transcript_segments WHERE video_id = ?", (video_id,))
            db.execute("DELETE FROM reading_assets WHERE video_id = ?", (video_id,))
            db.execute(
                "UPDATE media_assets SET retired_at = ? WHERE video_id = ? AND retired_at IS NULL",
                (_now(), video_id),
            )
            source_version += 1
            _bump_subtitle_revision(db, video_id)
        if previous_key != media_key:
            db.execute(
                "INSERT INTO media_assets(id, video_id, owner, storage_key, purpose, source_version, mime_type, created_at) "
                "VALUES (?, ?, ?, ?, 'source', ?, ?, ?)",
                (
                    str(uuid.uuid4()),
                    video_id,
                    context["owner"],
                    media_key,
                    source_version,
                    media_type,
                    _now(),
                ),
            )
        db.execute(
            "UPDATE videos SET filename = ?, media_key = ?, media_type = ?, last_played_ms = 0, "
            "current_source_version = ? WHERE id = ?",
            (filename, media_key, media_type, source_version, video_id),
        )
    return get_video(video_id), previous_key


def update_settings(video_id, settings, owner=None):
    current = get_video(video_id, owner=owner)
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


def list_segments(video_id, owner=None):
    with connect() as db:
        if not _owns(db, video_id, owner):
            return []
        rows = db.execute(
            "SELECT id, ordinal, start_ms, end_ms, source_text, translated_text "
            "FROM transcript_segments WHERE video_id = ? ORDER BY ordinal",
            (video_id,),
        ).fetchall()
    return [dict(row) for row in rows]


def replace_segments(video_id, segments, owner=None):
    normalized = []
    for index, item in enumerate(segments):
        start = max(0, int(item.get("start_ms", 0)))
        end = max(start + 1, int(item.get("end_ms", start + 1)))
        source = str(item.get("source_text", item.get("original_text", item.get("text", "")))).strip()
        translated = str(item.get("translated_text", item.get("translation", ""))).strip()
        if source or translated:
            normalized.append((video_id, index, start, end, source[:10000], translated[:10000]))
    with connect() as db:
        if _owned_context(db, video_id, owner) is None:
            return None
        _archive_subtitles(db, video_id, "replace")
        _archive_reading_assets(db, video_id)
        db.execute("DELETE FROM transcript_segments WHERE video_id = ?", (video_id,))
        db.execute("DELETE FROM reading_assets WHERE video_id = ?", (video_id,))
        db.executemany(
            "INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text, translated_text) "
            "VALUES (?, ?, ?, ?, ?, ?)",
            normalized,
        )
        _bump_subtitle_revision(db, video_id)
    return list_segments(video_id)


def update_translations(video_id, translations, owner=None):
    with connect() as db:
        if _owned_context(db, video_id, owner) is None:
            return None
        translated = db.execute(
            "SELECT 1 FROM transcript_segments WHERE video_id = ? AND translated_text != '' LIMIT 1",
            (video_id,),
        ).fetchone()
        if translated is not None:
            _archive_subtitles(db, video_id, "retranslate")
        _archive_reading_assets(db, video_id)
        db.execute("DELETE FROM reading_assets WHERE video_id = ?", (video_id,))
        db.executemany(
            "UPDATE transcript_segments SET translated_text = ? WHERE id = ? AND video_id = ?",
            [(str(text)[:10000], segment_id, video_id) for segment_id, text in translations],
        )
        _bump_subtitle_revision(db, video_id)
    return list_segments(video_id)


def update_segment(video_id, segment_id, values, owner=None):
    allowed = {"start_ms", "end_ms", "source_text", "translated_text"}
    updates = {key: values[key] for key in allowed if key in values}
    if not updates:
        return None
    with connect() as db:
        if not _owns(db, video_id, owner):
            return None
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
        _archive_subtitles(db, video_id, "edit", coalesce_seconds=SEGMENT_EDIT_COALESCE_SECONDS)
        _archive_reading_assets(db, video_id)
        db.execute("DELETE FROM reading_assets WHERE video_id = ?", (video_id,))
        _bump_subtitle_revision(db, video_id)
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


def get_reading_assets(video_id, owner=None):
    with connect() as db:
        if not _owns(db, video_id, owner):
            return {}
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


def create_processing_job(video_id, language="", auto_process=False, owner=None):
    job_id = str(uuid.uuid4())
    now = _now()
    with connect() as db:
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        active = db.execute(
            "SELECT id FROM processing_jobs WHERE video_id = ? AND status IN ('queued', 'running')",
            (video_id,),
        ).fetchone()
        if active:
            raise ValueError("這部影片已在處理中。")
        try:
            db.execute(
                "INSERT INTO processing_jobs(id, video_id, owner, status, step, progress, language, auto_process, created_at, updated_at) "
                "VALUES (?, ?, ?, 'queued', '等待處理', 0, ?, ?, ?, ?)",
                (job_id, video_id, context["owner"], str(language or "")[:20], int(bool(auto_process)), now, now),
            )
        except sqlite3.IntegrityError:
            raise ValueError("這部影片已在處理中。") from None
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


def get_processing_job(job_id, owner=None):
    scope, scope_args = _scoped("owner", owner)
    with connect() as db:
        row = db.execute(
            f"SELECT * FROM processing_jobs WHERE id = ?{scope}", (job_id, *scope_args)
        ).fetchone()
    return _decode_job(row)


def latest_processing_job(video_id, owner=None):
    scope, scope_args = _scoped("owner", owner)
    with connect() as db:
        row = db.execute(
            f"SELECT * FROM processing_jobs WHERE video_id = ?{scope} "
            "ORDER BY created_at DESC, rowid DESC LIMIT 1",
            (video_id, *scope_args),
        ).fetchone()
    return _decode_job(row)


def list_processing_jobs(active_only=False, owner=None):
    clauses = []
    args = []
    if active_only:
        clauses.append("j.status IN ('queued', 'running')")
    if owner is not None:
        clauses.append("j.owner = ?")
        args.append(owner)
    where = f"WHERE {' AND '.join(clauses)}" if clauses else ""
    with connect() as db:
        rows = db.execute(
            f"SELECT j.*, v.title AS video_title FROM processing_jobs j "
            f"JOIN videos v ON v.id = j.video_id {where} ORDER BY j.created_at DESC",
            args,
        ).fetchall()
    return [_decode_job(row) for row in rows]


def save_reading_assets(video_id, assets, owner=None):
    updated = _now()
    with connect() as db:
        if _owned_context(db, video_id, owner) is None:
            return None
        existing = {
            row["kind"]: row["body"]
            for row in db.execute(
                "SELECT kind, body FROM reading_assets WHERE video_id = ?", (video_id,)
            ).fetchall()
        }
        changed = [
            kind for kind, body in assets.items()
            if kind in existing and existing[kind] != str(body)
        ]
        _archive_reading_assets(db, video_id, changed)
        db.executemany(
            "INSERT INTO reading_assets(video_id, kind, body, updated_at) VALUES (?, ?, ?, ?) "
            "ON CONFLICT(video_id, kind) DO UPDATE SET body = excluded.body, updated_at = excluded.updated_at",
            [(video_id, kind, str(body), updated) for kind, body in assets.items()],
        )
    return get_reading_assets(video_id)


def list_transcript_versions(video_id, owner=None):
    with connect() as db:
        if not _owns(db, video_id, owner):
            return []
        rows = db.execute(
            "SELECT v.id, v.kind, v.revision, v.source_version, v.reason, v.language, v.provider, "
            "v.model, v.created_at, "
            "(SELECT COUNT(*) FROM transcript_version_segments s WHERE s.version_id = v.id) AS segment_count "
            "FROM transcript_versions v WHERE v.video_id = ? ORDER BY v.created_at DESC, v.rowid DESC",
            (video_id,),
        ).fetchall()
    return [dict(row) for row in rows]


def get_transcript_version(video_id, version_id, owner=None):
    with connect() as db:
        if not _owns(db, video_id, owner):
            return None
        row = db.execute(
            "SELECT id, kind, revision, source_version, reason, language, provider, model, created_at "
            "FROM transcript_versions WHERE video_id = ? AND id = ?",
            (video_id, version_id),
        ).fetchone()
        if row is None:
            return None
        segments = db.execute(
            "SELECT ordinal, start_ms, end_ms, source_text, translated_text "
            "FROM transcript_version_segments WHERE version_id = ? ORDER BY ordinal",
            (version_id,),
        ).fetchall()
    version = dict(row)
    version["segments"] = [dict(segment) for segment in segments]
    return version


def list_reading_asset_versions(video_id, owner=None):
    with connect() as db:
        if not _owns(db, video_id, owner):
            return []
        rows = db.execute(
            "SELECT kind, version, body, status, source_revision, model, created_at "
            "FROM reading_asset_versions WHERE video_id = ? ORDER BY kind, version DESC",
            (video_id,),
        ).fetchall()
    return [dict(row) for row in rows]


def delete_video(video_id, owner=None):
    scope, scope_args = _scoped("owner", owner)
    with connect() as db:
        row = db.execute(
            f"SELECT media_key FROM videos WHERE id = ?{scope}", (video_id, *scope_args)
        ).fetchone()
        if row is None:
            return None
        media_key = row["media_key"]
        db.execute("DELETE FROM videos WHERE id = ?", (video_id,))
    return media_key
