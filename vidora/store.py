import hashlib
import hmac
import json
import os
import re
from .database import sqlite3
import uuid
from collections.abc import Mapping
from contextlib import contextmanager
from datetime import datetime, timedelta, timezone
from pathlib import Path

from . import access, captions, chapters, corrections, database, languages, migrations, segmentation, subtitle_layout, subtitles
from .downloader import youtube_thumbnail_url


DATA_DIR = Path(os.environ.get("VIDORA_DATA_DIR", "./data")).resolve()
DB_PATH = DATA_DIR / "vidora.sqlite3"
SEGMENT_EDIT_COALESCE_SECONDS = 600
MAX_TAGS = 20
MAX_TAG_LENGTH = 40
TAG_MODES = ("and", "or")
# The caption style comes from one schema, so a new field is added in one place
# and is validated, stored, exported and edited consistently (G07).
DEFAULT_SETTINGS = {
    **captions.clean_caption_style({}),
    "caption_mode": "bilingual",
    "caption_format": "vtt",
    "glossary": [],
}


def _now():
    return datetime.now(timezone.utc).isoformat()


@contextmanager
def connect():
    from .backups import mutation_guard
    with mutation_guard():
        DATA_DIR.mkdir(parents=True, exist_ok=True)
        connection = database.connect(DB_PATH)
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
    """Create or upgrade the database. Interrupted jobs are recovered by the job service."""
    from . import costs
    from .backups import mutation_guard
    with mutation_guard():
        _initialize()
        costs.reconcile()


def _initialize():
    DATA_DIR.mkdir(parents=True, exist_ok=True)
    connection = database.connect(DB_PATH, isolation_level=None)
    try:
        connection.row_factory = sqlite3.Row
        connection.execute("PRAGMA foreign_keys = ON")
        migrations.upgrade(connection, DATA_DIR / "backups", migration_owner())
    finally:
        connection.close()
    _upgrade_subtitle_layout_hashes()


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
    saved_settings = json.loads(video.pop("settings_json"))
    if "caption_language_override" not in saved_settings:
        legacy_mode = saved_settings.get("caption_mode")
        saved_settings["caption_language_override"] = (
            legacy_mode if legacy_mode in {"original", "translated"} else None
        )
    video["settings"] = {**DEFAULT_SETTINGS, **saved_settings}
    video["language"] = languages.describe(
        {"mode": video.get("language_mode") or languages.DEFAULT_MODE,
         "ids": _loads(video.get("language_ids_json"), [])},
        detected=video.get("detected_language") or "",
    )
    video["tags"] = _loads(video.pop("tags_json", "[]"), [])
    if not isinstance(video["tags"], list):
        video["tags"] = []
    video["has_media"] = bool(video.get("media_key"))
    video["exports"] = []
    video["favorite"] = bool(video.get("favorite", 0))
    video["folder_archived"] = bool(video.get("folder_archived", 0))
    if with_segments:
        video["segments"] = list_segments(video["id"])
        video["translation_cues"] = list_translation_cues(video["id"])
    return video


def _library_filters(folder_id=None, archived=None, owner=None, search=None, tags=None, tag_mode="and"):
    """Shared WHERE clause for the video list and its count."""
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
    query = " ".join(str(search or "").split())[:120]
    if query:
        pattern = "%" + query.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_") + "%"
        clauses.append(
            "(v.title LIKE ? ESCAPE '\\' OR COALESCE(v.translated_title, '') LIKE ? ESCAPE '\\' "
            "OR COALESCE(v.filename, '') LIKE ? ESCAPE '\\')"
        )
        params.extend([pattern, pattern, pattern])
    wanted = clean_tags(tags)
    if wanted:
        if tag_mode not in TAG_MODES:
            raise ValueError("標籤篩選模式不正確。")
        tests = [
            "EXISTS (SELECT 1 FROM json_each(v.tags_json) jt WHERE lower(jt.value) = lower(?))"
        ]
        if tag_mode == "or":
            tests[0] = (
                "EXISTS (SELECT 1 FROM json_each(v.tags_json) jt WHERE lower(jt.value) IN ("
                + ", ".join("lower(?)" for _ in wanted) + "))"
            )
            params.extend(wanted)
        else:
            params.extend(wanted)
            tests *= len(wanted)
        clauses.append("(" + " AND ".join(tests) + ")")
    where = f"WHERE {' AND '.join(clauses)}" if clauses else ""
    return where, params


def count_videos(folder_id=None, archived=None, owner=None, search=None, tags=None, tag_mode="and"):
    where, params = _library_filters(folder_id, archived, owner, search, tags, tag_mode)
    with connect() as db:
        return db.execute(
            f"SELECT COUNT(*) FROM videos v LEFT JOIN folders f ON f.id = v.folder_id {where}",
            params,
        ).fetchone()[0]


def list_videos(folder_id=None, archived=None, owner=None, search=None, tags=None,
                tag_mode="and", limit=None, offset=0):
    """Folder scopes use manual order; unscoped lists retain the recent/favorite order."""
    where, params = _library_filters(folder_id, archived, owner, search, tags, tag_mode)
    order = ("v.folder_position ASC, v.created_at ASC, v.id ASC" if folder_id is not None
             else "v.favorite DESC, v.last_played_ms DESC, v.created_at DESC, v.rowid DESC")
    sql = (
        "SELECT v.*, f.name AS folder_name, f.archived AS folder_archived, "
        "(SELECT COUNT(*) FROM transcript_segments s WHERE s.video_id = v.id) AS segment_count "
        "FROM videos v LEFT JOIN folders f ON f.id = v.folder_id "
        f"{where} ORDER BY {order}"
    )
    if limit is not None:
        sql += " LIMIT ? OFFSET ?"
        params = [*params, max(1, min(1000, int(limit))), max(0, int(offset or 0))]
    with connect() as db:
        rows = db.execute(sql, params).fetchall()
    return [_decode_video(row) for row in rows]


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
            f"{FOLDER_SUMMARY_SQL} {where} "
            "GROUP BY f.id ORDER BY f.archived ASC, f.name COLLATE NOCASE ASC",
            params,
        ).fetchall()
    return [dict(row) | {"archived": bool(row["archived"])} for row in rows]


def _touch_folder(db, folder_id):
    if folder_id is None:
        return
    db.execute(
        "UPDATE folders SET updated_at = ?, revision = revision + 1 WHERE id = ?",
        (_now(), folder_id),
    )


def delete_folder(folder_id, owner=None):
    """Delete an archived folder and everything inside it.

    Returns a summary of the removed scope, including the media keys the caller
    must delete from storage, or None when the folder is missing or foreign.
    """
    scope, scope_params = _scoped("owner", owner)
    with connect() as db:
        folder = db.execute(
            f"SELECT * FROM folders WHERE id = ?{scope}", (folder_id, *scope_params)
        ).fetchone()
        if folder is None:
            return None
        if not folder["archived"]:
            raise ValueError("請先封存資料夾，再永久刪除。")
        video_ids = [
            row["id"] for row in db.execute(
                "SELECT id FROM videos WHERE folder_id = ?", (folder_id,)
            ).fetchall()
        ]
        placeholders = ", ".join("?" for _ in video_ids) or "NULL"
        counts = {"video_count": len(video_ids)}
        for key, table in (
            ("segment_count", "transcript_segments"),
            ("version_count", "transcript_versions"),
            ("reading_asset_count", "reading_assets"),
            ("reading_asset_version_count", "reading_asset_versions"),
            ("job_count", "processing_jobs"),
        ):
            counts[key] = db.execute(
                f"SELECT COUNT(*) FROM {table} WHERE video_id IN ({placeholders})", video_ids,
            ).fetchone()[0]
        media_keys = []
        if video_ids:
            placeholders = ", ".join("?" for _ in video_ids)
            media_keys = [
                row[0] for row in db.execute(
                    f"SELECT storage_key FROM media_assets WHERE video_id IN ({placeholders}) "
                    f"UNION SELECT media_key FROM videos WHERE id IN ({placeholders})",
                    (*video_ids, *video_ids),
                ).fetchall()
                if row[0]
            ]
        db.execute("DELETE FROM videos WHERE folder_id = ?", (folder_id,))
        db.execute("DELETE FROM folders WHERE id = ?", (folder_id,))
    return {"folder_id": folder_id, "name": folder["name"], "media_keys": media_keys, **counts}


FOLDER_SUMMARY_SQL = (
    "SELECT f.*, COUNT(v.id) AS video_count, "
    "COALESCE(SUM(v.duration_ms), 0) AS total_duration_ms, "
    "COALESCE(SUM(v.media_size_bytes), 0) AS media_size_bytes, "
    "COALESCE(SUM(CASE WHEN v.media_key IS NOT NULL AND v.media_key != '' THEN 1 ELSE 0 END), 0) "
    "AS playable_count FROM folders f LEFT JOIN videos v ON v.folder_id = f.id "
)


def get_folder(folder_id, owner=None):
    scope, scope_params = _scoped("f.owner", owner)
    with connect() as db:
        row = db.execute(
            f"{FOLDER_SUMMARY_SQL} WHERE f.id = ?{scope} GROUP BY f.id", (folder_id, *scope_params)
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


def _folder_video_ids(video_ids, allow_empty=False):
    if (not isinstance(video_ids, list) or len(video_ids) > 1000
            or (not video_ids and not allow_empty)
            or any(not isinstance(item, str) or not item.strip() for item in video_ids)
            or len(set(video_ids)) != len(video_ids)):
        raise ValueError("影片清單必須包含不重複的影片 ID，且最多 1000 部。")
    return video_ids


def _active_owned_folder(db, folder_id, owner):
    if owner is None or not isinstance(folder_id, str) or not db.execute(
        "SELECT 1 FROM folders WHERE id = ? AND owner = ? AND archived = 0",
        (folder_id, owner),
    ).fetchone():
        raise ValueError("找不到使用中的資料夾。")


def _next_folder_position(db, folder_id):
    return db.execute(
        "SELECT COALESCE(MAX(folder_position), -1) + 1 FROM videos WHERE folder_id = ?",
        (folder_id,),
    ).fetchone()[0]


class LibraryConflict(ValueError):
    """The library changed after the client's snapshot; no writes were committed."""


def folder_order_snapshot(folder_id, owner):
    with connect() as db:
        db.execute("BEGIN")
        folder = db.execute(
            "SELECT library_revision FROM folders WHERE id = ? AND owner = ?",
            (folder_id, owner),
        ).fetchone()
        if folder is None:
            raise ValueError("找不到資料夾。")
        rows = db.execute(
            "SELECT v.*, f.name AS folder_name, f.archived AS folder_archived, "
            "(SELECT COUNT(*) FROM transcript_segments s WHERE s.video_id = v.id) AS segment_count "
            "FROM videos v JOIN folders f ON f.id = v.folder_id "
            "WHERE v.folder_id = ? AND v.owner = ? "
            "ORDER BY v.folder_position, v.created_at ASC, v.id ASC", (folder_id, owner),
        ).fetchall()
        return {"revision": folder["library_revision"],
                "videos": [_decode_video(row) for row in rows]}


def reorder_folder_videos(folder_id, video_ids, owner, expected_revision=None):
    """Atomically replace the full order, including videos without playable media."""
    video_ids = _folder_video_ids(video_ids, allow_empty=True)
    if type(expected_revision) is not int or expected_revision < 0:
        raise ValueError("請提供排序版本 expected_revision。")
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        folder = db.execute(
            "SELECT library_revision, archived FROM folders WHERE id = ? AND owner = ?",
            (folder_id, owner),
        ).fetchone()
        if folder is None:
            raise ValueError("找不到使用中的資料夾。")
        if folder["library_revision"] != expected_revision:
            raise LibraryConflict("排序版本衝突：資料夾已變更，請載入最新狀態後再調整。")
        if folder["archived"]:
            raise ValueError("找不到使用中的資料夾。")
        current = db.execute(
            "SELECT id, owner FROM videos WHERE folder_id = ?", (folder_id,)
        ).fetchall()
        if (any(row["owner"] != owner for row in current)
                or {row["id"] for row in current} != set(video_ids)):
            raise ValueError("請提供資料夾內全部影片，且不能包含其他資料夾的影片。")
        db.executemany(
            "UPDATE videos SET folder_position = ? WHERE id = ? AND owner = ?",
            ((position, video_id, owner) for position, video_id in enumerate(video_ids)),
        )
        _touch_folder(db, folder_id)
    return list_videos(folder_id=folder_id, owner=owner)


def move_videos(video_ids, folder_id, owner, *, include_undo=False):
    """Move a validated batch, appending only genuinely moved videos in input order."""
    video_ids = _folder_video_ids(video_ids)
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        _active_owned_folder(db, folder_id, owner)
        placeholders = ", ".join("?" for _ in video_ids)
        rows = db.execute(
            f"SELECT id, owner, folder_id, folder_position FROM videos WHERE id IN ({placeholders})", video_ids,
        ).fetchall()
        if len(rows) != len(video_ids) or any(row["owner"] != owner for row in rows):
            raise ValueError("找不到清單中的影片。")
        current = {row["id"]: row["folder_id"] for row in rows}
        position = _next_folder_position(db, folder_id)
        touched = set()
        for video_id in video_ids:
            source = current[video_id]
            if source == folder_id:
                continue
            db.execute(
                "UPDATE videos SET folder_id = ?, folder_position = ? WHERE id = ? AND owner = ?",
                (folder_id, position, video_id, owner),
            )
            position += 1
            touched.update((source, folder_id))
        for touched_id in touched:
            _touch_folder(db, touched_id)
        undo = None
        if touched:
            revisions = {fid: db.execute(
                "SELECT library_revision FROM folders WHERE id = ?", (fid,),
            ).fetchone()[0] for fid in touched if fid is not None}
            moves = [{"id": row["id"], "folder_id": row["folder_id"],
                      "folder_position": row["folder_position"], "target_id": folder_id}
                     for row in rows if row["folder_id"] != folder_id]
            created = datetime.now(timezone.utc)
            undo = {"id": str(uuid.uuid4()), "created_at": created.isoformat(),
                    "expires_at": (created + timedelta(hours=24)).isoformat(),
                    "video_count": len(moves)}
            db.execute(
                "INSERT INTO library_move_undos "
                "(id, owner, created_at, expires_at, moves_json, folders_json) "
                "VALUES (?, ?, ?, ?, ?, ?)",
                (undo["id"], owner, undo["created_at"], undo["expires_at"],
                 json.dumps(moves), json.dumps(revisions)),
            )
        db.execute("DELETE FROM library_move_undos WHERE owner = ? AND expires_at <= ?",
                   (owner, _now()))
    videos = [get_video(video_id, owner=owner) for video_id in video_ids]
    return {"videos": videos, "undo": undo} if include_undo else videos


def list_move_undos(owner):
    with connect() as db:
        rows = db.execute(
            "SELECT id, created_at, expires_at, moves_json FROM library_move_undos "
            "WHERE owner = ? AND consumed_at IS NULL AND expires_at > ? "
            "ORDER BY created_at DESC, id DESC", (owner, _now()),
        ).fetchall()
    return [{"id": row["id"], "created_at": row["created_at"],
             "expires_at": row["expires_at"], "video_count": len(json.loads(row["moves_json"]))}
            for row in rows]


def undo_move(undo_id, owner):
    """Restore positions without ever restoring revoked share memberships."""
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        record = db.execute(
            "SELECT * FROM library_move_undos WHERE id = ? AND owner = ?", (undo_id, owner),
        ).fetchone()
        if record is None:
            raise ValueError("找不到這筆移動復原紀錄。")
        if record["consumed_at"] is not None or record["expires_at"] <= _now():
            raise LibraryConflict("復原紀錄已使用或超過 24 小時。")
        revisions = json.loads(record["folders_json"])
        moves = json.loads(record["moves_json"])
        for folder_id, revision in revisions.items():
            folder = db.execute(
                "SELECT library_revision FROM folders WHERE id = ? AND owner = ? AND archived = 0",
                (folder_id, owner),
            ).fetchone()
            if folder is None or folder[0] != revision:
                raise LibraryConflict("無法復原：資料夾、成員或排序已變更，未移動任何影片。")
        for move in moves:
            if move["folder_id"] not in revisions or not db.execute(
                "SELECT 1 FROM videos WHERE id = ? AND owner = ? AND folder_id = ?",
                (move["id"], owner, move["target_id"]),
            ).fetchone():
                raise LibraryConflict("無法復原：影片已變更或不存在，未移動任何影片。")
        for move in moves:
            db.execute(
                "UPDATE videos SET folder_id = ?, folder_position = ? WHERE id = ? AND owner = ?",
                (move["folder_id"], move["folder_position"], move["id"], owner),
            )
        for folder_id in revisions:
            _touch_folder(db, folder_id)
        db.execute("UPDATE library_move_undos SET consumed_at = ? WHERE id = ?",
                   (_now(), undo_id))
    return {"restored": True, "video_ids": [move["id"] for move in moves]}


def create_video(title, folder_id=None, source_url=None, owner=None, translated_title=""):
    title = " ".join(str(title or "").split())[:160]
    if not title:
        raise ValueError("請輸入影片名稱。")
    translated_title = " ".join(str(translated_title or "").split())[:160]
    owner = owner or ""
    video_id = str(uuid.uuid4())
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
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
            "INSERT INTO videos(id, title, translated_title, settings_json, created_at, "
            "folder_id, source_url, owner, folder_position) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (video_id, title, translated_title, json.dumps(DEFAULT_SETTINGS), _now(),
             folder_id, source_url, owner, _next_folder_position(db, folder_id)),
        )
        _touch_folder(db, folder_id)
    return get_video(video_id)


def update_video(video_id, values, owner=None):
    allowed = {
        "title", "translated_title", "filename", "media_size_bytes", "media_key", "media_type",
        "duration_ms", "folder_id", "favorite", "last_played_ms", "source_url",
    }
    updates = {key: value for key, value in values.items() if key in allowed}
    if "tags" in values:
        updates["tags_json"] = json.dumps(clean_tags(values["tags"]), ensure_ascii=False)
    if "title" in updates:
        updates["title"] = " ".join(str(updates["title"] or "").split())[:160]
        if not updates["title"]:
            raise ValueError("影片名稱不能空白。")
    if "translated_title" in updates:
        updates["translated_title"] = " ".join(str(updates["translated_title"] or "").split())[:160]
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
        db.execute("BEGIN IMMEDIATE")
        current = db.execute(
            f"SELECT owner, folder_id, title FROM videos WHERE id = ?{scope}",
            (video_id, *scope_params),
        ).fetchone()
        if current is None:
            return None
        if "title" in updates and "translated_title" not in values:
            if updates["title"] == current["title"]:
                updates.pop("title")
            else:
                # A translation of the previous title must never outlive it.
                updates["translated_title"] = ""
        if "folder_id" in updates:
            folder = db.execute(
                "SELECT id FROM folders WHERE id = ? AND archived = 0 AND owner = ?",
                (updates["folder_id"], current["owner"]),
            ).fetchone()
            if folder is None:
                raise ValueError("找不到使用中的資料夾。")
            if updates["folder_id"] != current["folder_id"]:
                updates["folder_position"] = _next_folder_position(db, updates["folder_id"])
        if updates:
            columns = ", ".join(f"{key} = ?" for key in updates)
            db.execute(
                f"UPDATE videos SET {columns} WHERE id = ?",
                (*updates.values(), video_id),
            )
            _touch_folder(db, updates.get("folder_id", current["folder_id"]))
            if updates.get("folder_id") and updates["folder_id"] != current["folder_id"]:
                _touch_folder(db, current["folder_id"])
    return get_video(video_id)


def _video_context(db, video_id):
    return db.execute(
        "SELECT id AS video_id, owner, media_key, current_source_version, current_subtitle_revision "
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
        "INSERT INTO transcript_version_segments(version_id, ordinal, start_ms, end_ms, source_text, "
        "translated_text, word_timings_json, speaker) "
        "SELECT ?, ordinal, start_ms, end_ms, source_text, translated_text, word_timings_json, speaker "
        "FROM transcript_segments WHERE video_id = ? ORDER BY ordinal",
        (version_id, video_id),
    )
    db.execute(
        "INSERT INTO transcript_version_translation_cues(version_id, ordinal, start_ms, end_ms, text, "
        "source_segment_ids_json, source_word_ranges_json) "
        "SELECT ?, ordinal, start_ms, end_ms, text, source_segment_ids_json, source_word_ranges_json "
        "FROM translation_cues WHERE video_id = ? ORDER BY ordinal",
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
            # The live subtitles are gone, so the revision moves on and any reading
            # product generated from them is flagged as needing a refresh.
            _bump_subtitle_revision(db, video_id)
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
    if "caption_mode" in settings and "caption_language_override" not in settings:
        requested_mode = settings["caption_mode"]
        merged["caption_language_override"] = (
            requested_mode if requested_mode in {"original", "translated", "bilingual"} else None
        )
    # Every style field is validated by the shared schema, so the stored value is
    # exactly the value the player and the ASS export receive (G07).
    merged.update(captions.clean_caption_style(merged))
    if merged.get("caption_mode") not in {"auto", "none", "original", "translated", "bilingual"}:
        merged["caption_mode"] = "bilingual"
    if merged.get("caption_language_override") not in {None, "original", "translated", "bilingual"}:
        merged["caption_language_override"] = None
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


def _normalized_word_timings(value, start_ms, end_ms):
    if not isinstance(value, list):
        return []
    words = []
    for item in value:
        if not isinstance(item, dict):
            continue
        text = str(item.get("text") or "").strip()
        try:
            start = (int(float(item["start_ms"])) if item.get("start_ms") is not None
                     else int(round(float(item.get("start", 0)) * 1000)))
            end = (int(float(item["end_ms"])) if item.get("end_ms") is not None
                   else int(round(float(item.get("end", 0)) * 1000)))
        except (TypeError, ValueError, OverflowError):
            continue
        start = max(start_ms, start)
        end = min(end_ms, end)
        if text and end > start:
            words.append({"text": text[:500], "start_ms": start, "end_ms": end})
    words.sort(key=lambda word: (word["start_ms"], word["end_ms"]))
    return words


def list_segments(video_id, owner=None):
    with connect() as db:
        if not _owns(db, video_id, owner):
            return []
        rows = db.execute(
            "SELECT id, ordinal, start_ms, end_ms, source_text, translated_text, "
            "word_timings_json, speaker "
            "FROM transcript_segments WHERE video_id = ? ORDER BY ordinal",
            (video_id,),
        ).fetchall()
    segments = []
    for row in rows:
        segment = dict(row)
        segment["word_timings"] = _loads(segment.pop("word_timings_json", "[]"), [])
        segments.append(segment)
    return segments


def list_translation_cues(video_id, owner=None):
    with connect() as db:
        if not _owns(db, video_id, owner):
            return []
        rows = db.execute(
            "SELECT id, ordinal, start_ms, end_ms, text, source_segment_ids_json, source_word_ranges_json "
            "FROM translation_cues WHERE video_id = ? ORDER BY ordinal, id",
            (video_id,),
        ).fetchall()
    cues = []
    for row in rows:
        cue = dict(row)
        cue["source_segment_ids"] = _loads(cue.pop("source_segment_ids_json", "[]"), [])
        cue["source_word_ranges"] = _loads(cue.pop("source_word_ranges_json", "[]"), [])
        cues.append(cue)
    return cues


def _insert_translation_cue(db, video_id, ordinal, cue):
    db.execute(
        "INSERT INTO translation_cues(video_id, ordinal, start_ms, end_ms, text, "
        "source_segment_ids_json, source_word_ranges_json) VALUES (?, ?, ?, ?, ?, ?, ?)",
        (video_id, ordinal, cue["start_ms"], cue["end_ms"], cue["text"],
         json.dumps(cue.get("source_segment_ids", [])),
         json.dumps(cue.get("source_word_ranges", []))),
    )


def _normalize_translation_cue_ordinals(db, video_id):
    rows = db.execute(
        "SELECT id FROM translation_cues WHERE video_id = ? ORDER BY start_ms, end_ms, id",
        (video_id,),
    ).fetchall()
    db.executemany(
        "UPDATE translation_cues SET ordinal = ? WHERE id = ?",
        [(ordinal, row["id"]) for ordinal, row in enumerate(rows)],
    )


def replace_segments(video_id, segments, owner=None, translation_cues=None):
    normalized = []
    for index, item in enumerate(segments):
        start = max(0, int(item.get("start_ms", 0)))
        end = max(start + 1, int(item.get("end_ms", start + 1)))
        source = str(item.get("source_text", item.get("original_text", item.get("text", "")))).strip()
        translated = str(item.get("translated_text", item.get("translation", ""))).strip()
        speaker = str(item.get("speaker") or "").strip()
        words = _normalized_word_timings(item.get("word_timings", item.get("words")), start, end)
        if source or translated:
            normalized.append({
                "ordinal": index, "start_ms": start, "end_ms": end,
                "source_text": source[:10000], "translated_text": translated[:10000],
                "speaker": speaker[:40],
                "word_timings": json.dumps(words, ensure_ascii=False),
                "external_id": str(item["id"]) if item.get("id") is not None else None,
            })
    with connect() as db:
        if _owned_context(db, video_id, owner) is None:
            return None
        _archive_subtitles(db, video_id, "replace")
        _archive_reading_assets(db, video_id)
        db.execute("DELETE FROM translation_cues WHERE video_id = ?", (video_id,))
        db.execute("DELETE FROM transcript_segments WHERE video_id = ?", (video_id,))
        source_id_map = {}
        source_info = {}
        source_id_by_ordinal = {}
        for segment in normalized:
            cursor = db.execute(
                "INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text, "
                "translated_text, word_timings_json, speaker) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
                (video_id, segment["ordinal"], segment["start_ms"], segment["end_ms"],
                 segment["source_text"], segment["translated_text"], segment["word_timings"],
                 segment["speaker"]),
            )
            segment_id = int(cursor.lastrowid)
            if segment["external_id"] is not None:
                source_id_map[segment["external_id"]] = segment_id
            source_id_by_ordinal[segment["ordinal"]] = segment_id
            source_info[segment_id] = segment
        cue_ordinal = 0
        if translation_cues is None:
            cue_records = []
            for item in normalized:
                if not item["translated_text"]:
                    continue
                source_id = source_id_map.get(item["external_id"])
                if source_id is None:
                    source_id = source_id_by_ordinal[item["ordinal"]]
                internal_source_ids = True
                cue_records.append({
                    "start_ms": item["start_ms"], "end_ms": item["end_ms"],
                    "text": item["translated_text"], "source_segment_ids": [source_id],
                    "_internal_source_ids": internal_source_ids,
                })
        else:
            cue_records = translation_cues
            if not isinstance(cue_records, list):
                raise ValueError("譯文片段必須是清單。")
        for cue in cue_records:
            if not isinstance(cue, dict):
                raise ValueError("譯文片段格式無效。")
            original_ids = cue.get("source_segment_ids", [])
            if not isinstance(original_ids, list) or not original_ids:
                raise ValueError("譯文片段必須保留至少一個原文來源。")
            if cue.get("_internal_source_ids"):
                source_ids = list(dict.fromkeys(int(value) for value in original_ids))
            else:
                source_ids = list(dict.fromkeys(source_id_map.get(str(value)) for value in original_ids))
            if any(value is None for value in source_ids):
                raise ValueError("譯文片段的原文來源無法對應匯入的字幕。")
            source_rows = [source_info[value] for value in source_ids]
            start = max(0, int(cue.get("start_ms", min(row["start_ms"] for row in source_rows))))
            end = max(start + 1, int(cue.get("end_ms", max(row["end_ms"] for row in source_rows))))
            if start < min(row["start_ms"] for row in source_rows) \
                    or end > max(row["end_ms"] for row in source_rows):
                raise ValueError("譯文片段時間必須位於來源字幕範圍內。")
            text = str(cue.get("text") or "").strip()[:10000]
            if not text:
                continue
            ranges = []
            for item in cue.get("source_word_ranges", []):
                if not isinstance(item, dict):
                    continue
                mapped_id = source_id_map.get(str(item.get("segment_id")))
                if mapped_id is None or mapped_id not in source_ids:
                    raise ValueError("譯文詞序映射的原文來源無效。")
                ranges.append({
                    "segment_id": mapped_id,
                    "word_start": int(item.get("word_start", 0)),
                    "word_end": int(item.get("word_end", -1)),
                })
            _insert_translation_cue(db, video_id, cue_ordinal, {
                "start_ms": start, "end_ms": end, "text": text,
                "source_segment_ids": source_ids, "source_word_ranges": ranges,
            })
            cue_ordinal += 1
        _normalize_translation_cue_ordinals(db, video_id)
        _bump_subtitle_revision(db, video_id)
    return list_segments(video_id)


def _backfill_split_translations(db, video_id, cues):
    """Give split cues the text of imported independent translation cues.

    An imported subtitle can keep its translation only in ``translation_cues``
    while ``translated_text`` is empty.  Splitting rebuilds those cues from the
    segment text, so recover the words first instead of dropping them.
    """
    by_id = {int(cue["id"]): cue for cue in cues if cue.get("id") is not None}
    if not by_id:
        return
    rows = db.execute(
        "SELECT text, source_segment_ids_json FROM translation_cues "
        "WHERE video_id = ? ORDER BY ordinal, id",
        (video_id,),
    ).fetchall()
    pending = {}
    for row in rows:
        text = str(row["text"] or "").strip()
        if not text:
            continue
        mapped = []
        for value in _loads(row["source_segment_ids_json"], []):
            try:
                source_id = int(value)
            except (TypeError, ValueError):
                continue
            if source_id in by_id:
                mapped.append(source_id)
        if not mapped:
            continue
        # Never duplicate a cue onto text that is already present.
        if any(str(by_id[source_id].get("translated_text") or "").strip() for source_id in mapped):
            continue
        weights = [
            max(1, segmentation.display_width(by_id[source_id].get("source_text", "")))
            for source_id in mapped
        ]
        for source_id, piece in zip(mapped, segmentation.split_text(text, len(mapped), weights)):
            if piece:
                pending.setdefault(source_id, []).append(piece)
    for source_id, pieces in pending.items():
        by_id[source_id]["translated_text"] = "\n".join(pieces)


def update_subtitles(video_id, operations, base_revision=None, owner=None, preview=False):
    """Apply cue operations as one revision.

    Returns ``{"segments", "changes", "revision", "previous_revision", "conflict",
    "summary"}``, or None when the video is missing or belongs to someone else.
    A stale ``base_revision`` is reported with ``conflict`` instead of writing.
    """
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        current = int(context["current_subtitle_revision"] or 0)
        conflict = base_revision is not None and int(base_revision) != current
        if conflict and not preview:
            # A stale revision must not be applied; the caller reloads first.
            return {
                "segments": [], "changes": [], "summary": "", "previous_revision": current,
                "revision": current, "conflict": True,
            }
        rows = db.execute(
            "SELECT id, ordinal, start_ms, end_ms, source_text, translated_text, "
            "word_timings_json, speaker "
            "FROM transcript_segments WHERE video_id = ? ORDER BY ordinal",
            (video_id,),
        ).fetchall()
        current_cues = []
        for row in rows:
            cue = dict(row)
            cue["word_timings"] = _loads(cue.pop("word_timings_json", "[]"), [])
            current_cues.append(cue)
        if isinstance(operations, (list, tuple)) and any(
            isinstance(operation, Mapping) and operation.get("type") == "split_long"
            for operation in operations
        ):
            _backfill_split_translations(db, video_id, current_cues)
        cues, changes = subtitles.apply_operations(current_cues, operations)
        result = {
            "segments": cues,
            "changes": changes,
            "summary": subtitles.summarise(changes),
            "previous_revision": current,
            "revision": current,
            "conflict": conflict,
        }
        if preview or conflict or not changes:
            return result
        _archive_subtitles(db, video_id, "manual_batch")
        # Reading products are snapshotted and then flagged as stale by the
        # revision bump, so the viewer keeps them until they ask for a refresh.
        _archive_reading_assets(db, video_id)
        db.execute("DELETE FROM translation_cues WHERE video_id = ?", (video_id,))
        db.execute("DELETE FROM transcript_segments WHERE video_id = ?", (video_id,))
        # Cue ids are kept so a client (or another tab) can still address them.
        # Split pieces have no id yet.  Insert the retained ids first so an
        # automatic id can never collide with one that is about to be restored.
        assigned_ids = {}
        for index, cue in enumerate(cues):
            cue_id = cue.get("id")
            if isinstance(cue_id, int) and cue_id > 0:
                db.execute(
                    "INSERT INTO transcript_segments(id, video_id, ordinal, start_ms, end_ms, source_text, "
                    "translated_text, word_timings_json, speaker) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
                    (cue_id, video_id, index, cue["start_ms"], cue["end_ms"],
                     cue["source_text"], cue["translated_text"],
                     json.dumps(_normalized_word_timings(
                         cue.get("word_timings"), cue["start_ms"], cue["end_ms"],
                     ), ensure_ascii=False),
                     str(cue.get("speaker") or "").strip()[:40]),
                )
                assigned_ids[index] = cue_id
        for index, cue in enumerate(cues):
            if index in assigned_ids:
                continue
            cursor = db.execute(
                "INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text, "
                "translated_text, word_timings_json, speaker) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
                (video_id, index, cue["start_ms"], cue["end_ms"],
                 cue["source_text"], cue["translated_text"],
                 json.dumps(_normalized_word_timings(
                     cue.get("word_timings"), cue["start_ms"], cue["end_ms"],
                 ), ensure_ascii=False),
                 str(cue.get("speaker") or "").strip()[:40]),
            )
            assigned_ids[index] = int(cursor.lastrowid)
        for index, cue in enumerate(cues):
            cue["id"] = assigned_ids[index]
            if cue["translated_text"]:
                _insert_translation_cue(db, video_id, index, {
                    "start_ms": cue["start_ms"], "end_ms": cue["end_ms"],
                    "text": cue["translated_text"], "source_segment_ids": [cue["id"]],
                })
        _bump_subtitle_revision(db, video_id)
        result["revision"] = current + 1
        return result


def revoke_session(fingerprint, email="", expires_at=""):
    """Remember a signed-out session so its cookie stops working immediately."""
    fingerprint = str(fingerprint or "").strip()
    if not fingerprint:
        raise ValueError("缺少 session 指紋。")
    now = _now()
    with connect() as db:
        db.execute(
            "INSERT INTO revoked_sessions(fingerprint, email, expires_at, revoked_at) "
            "VALUES (?, ?, ?, ?) ON CONFLICT(fingerprint) DO UPDATE SET revoked_at = excluded.revoked_at",
            # An empty expiry means "no known end": such a record is never pruned.
            (fingerprint, str(email or "").lower()[:200], str(expires_at or ""), now),
        )
        db.execute("DELETE FROM revoked_sessions WHERE expires_at != '' AND expires_at < ?", (now,))
    return True


def revoke_account_sessions(email, before=None):
    """Invalidate every session issued before now for one account."""
    email = str(email or "").strip().lower()
    if not email:
        raise ValueError("缺少帳號。")
    moment = int(before if before is not None else _now_timestamp())
    with connect() as db:
        db.execute(
            "INSERT INTO revoked_accounts(email, revoked_before, revoked_at) VALUES (?, ?, ?) "
            "ON CONFLICT(email) DO UPDATE SET revoked_before = excluded.revoked_before, "
            "revoked_at = excluded.revoked_at",
            (email, moment, _now()),
        )
    return moment


def session_revocation(fingerprint, email="", issued_at=0):
    """Whether a session was revoked by signing out, individually or account wide."""
    fingerprint = str(fingerprint or "").strip()
    email = str(email or "").strip().lower()
    with connect() as db:
        if fingerprint and db.execute(
            "SELECT 1 FROM revoked_sessions WHERE fingerprint = ?", (fingerprint,)
        ).fetchone() is not None:
            return True
        if not email:
            return False
        row = db.execute(
            "SELECT revoked_before FROM revoked_accounts WHERE email = ?", (email,)
        ).fetchone()
    if row is None:
        return False
    try:
        issued = int(issued_at or 0)
    except (TypeError, ValueError):
        issued = 0
    # A session issued in the same second as the account-wide sign-out is treated
    # as revoked too, so "sign out everywhere" cannot be beaten by a fast login.
    return issued <= int(row["revoked_before"] or 0)


def _now_timestamp():
    return int(datetime.now(timezone.utc).timestamp())


MAX_CHAT_MESSAGES = 500
MAX_CHAT_MESSAGE_CHARS = 8000
MAX_CHAT_GENERATIONS = 200
CHAT_ROLES = ("user", "assistant")
CHAT_GENERATION_STATUSES = ("running", "completed", "cancelled", "failed")


def _decode_chat(row):
    return {
        "id": row["id"],
        "role": row["role"],
        "content": row["content"],
        "sources": _loads(row["sources_json"], []),
        "web_sources": _loads(row["web_sources_json"], []),
        # The context of the turn and the model that wrote it. Old rows carry
        # empty objects, so the interface can say "not recorded" instead of
        # inventing a picture or a timestamp.
        "context": _loads(row["context_json"], {}),
        "metadata": _loads(row["metadata_json"], {}),
        "created_at": row["created_at"],
    }


def list_chat_messages(video_id, owner=None, limit=MAX_CHAT_MESSAGES):
    """The saved conversation of one video, oldest first."""
    with connect() as db:
        if not _owns(db, video_id, owner):
            return []
        rows = db.execute(
            "SELECT * FROM chat_messages WHERE video_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?",
            (video_id, max(1, min(MAX_CHAT_MESSAGES, int(limit or MAX_CHAT_MESSAGES)))),
        ).fetchall()
    return [_decode_chat(row) for row in reversed(rows)]


def append_chat_message(video_id, role, content, owner=None, sources=None, web_sources=None,
                        context=None, metadata=None):
    """Store one question or answer; the owner is taken from the video row."""
    role = str(role or "").strip().lower()
    if role not in CHAT_ROLES:
        raise ValueError("對話角色不正確。")
    text = str(content if content is not None else "").strip()[:MAX_CHAT_MESSAGE_CHARS]
    if not text:
        raise ValueError("對話內容不能空白。")
    message_id = str(uuid.uuid4())
    now = _now()
    with connect() as db:
        video = _video_context(db, video_id)
        if video is None or (owner is not None and video["owner"] != owner):
            return None
        db.execute(
            "INSERT INTO chat_messages(id, video_id, owner, role, content, sources_json, "
            "web_sources_json, context_json, metadata_json, created_at) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (
                message_id, video_id, video["owner"], role, text,
                json.dumps(list(sources or []), ensure_ascii=False),
                json.dumps(list(web_sources or []), ensure_ascii=False),
                json.dumps(_json_safe(context if isinstance(context, dict) else {}), ensure_ascii=False),
                json.dumps(_json_safe(metadata if isinstance(metadata, dict) else {}), ensure_ascii=False),
                now,
            ),
        )
    return {"id": message_id, "role": role, "content": text,
            "sources": list(sources or []), "web_sources": list(web_sources or []),
            "context": context if isinstance(context, dict) else {},
            "metadata": metadata if isinstance(metadata, dict) else {},
            "created_at": now}


def clear_chat_messages(video_id, owner=None):
    """Drop a video's conversation; returns how many messages were removed."""
    with connect() as db:
        if not _owns(db, video_id, owner):
            return None
        cursor = db.execute("DELETE FROM chat_messages WHERE video_id = ?", (video_id,))
    return cursor.rowcount


MAX_SHARE_CHAT_MESSAGES = 200


def share_viewer_key(email):
    """An unlinkable key for one signed-in viewer, stable across sessions.

    The share page never needs the raw e-mail to read its own memory, and a key
    cannot be reversed into an address from a database dump.
    """
    normalized = str(email or "").strip().lower()
    if not normalized:
        return ""
    secret = os.environ.get("VIDORA_SESSION_SECRET", "").strip() or "vidora-local-share-viewer"
    return hmac.new(
        secret.encode("utf-8"), f"share-viewer:v1:{normalized}".encode("utf-8"), hashlib.sha256,
    ).hexdigest()


def _decode_share_chat(row):
    return {
        "id": row["id"],
        "role": row["role"],
        "content": row["content"],
        "sources": _loads(row["sources_json"], []),
        "web_sources": _loads(row["web_sources_json"], []),
        "context": _loads(row["context_json"], {}),
        "metadata": _loads(row["metadata_json"], {}),
        "created_at": row["created_at"],
    }


def list_share_chat_messages(share_id, video_id, viewer_key, limit=MAX_SHARE_CHAT_MESSAGES):
    """One viewer's saved conversation for exactly one shared video."""
    if not share_id or not video_id or not viewer_key:
        return []
    with connect() as db:
        rows = db.execute(
            "SELECT * FROM share_chat_messages "
            "WHERE share_id = ? AND video_id = ? AND viewer_key = ? "
            "ORDER BY created_at DESC, rowid DESC LIMIT ?",
            (share_id, video_id, viewer_key,
             max(1, min(MAX_SHARE_CHAT_MESSAGES, int(limit or MAX_SHARE_CHAT_MESSAGES)))),
        ).fetchall()
    return [_decode_share_chat(row) for row in reversed(rows)]


def append_share_chat_turn(share_id, video_id, viewer_key, question, answer, request_hash,
                           sources=None, web_sources=None, context=None, metadata=None):
    """Save a question and its answer atomically; a resent request is a no-op."""
    question = str(question if question is not None else "").strip()[:MAX_CHAT_MESSAGE_CHARS]
    answer = str(answer if answer is not None else "").strip()[:MAX_CHAT_MESSAGE_CHARS]
    if not share_id or not video_id or not viewer_key or not question or not answer:
        raise ValueError("分享對話內容不完整。")
    request_hash = str(request_hash or "").strip()
    sources = list(sources or [])
    web_sources = list(web_sources or [])
    context = _json_safe(context if isinstance(context, dict) else {})
    metadata = _json_safe(metadata if isinstance(metadata, dict) else {})
    now = _now()
    rows = []
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        try:
            for role, content in (("user", question), ("assistant", answer)):
                message_id = str(uuid.uuid4())
                db.execute(
                    "INSERT INTO share_chat_messages(id, share_id, video_id, viewer_key, request_hash, "
                    "role, content, sources_json, web_sources_json, context_json, metadata_json, created_at) "
                    "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
                    (message_id, share_id, video_id, viewer_key, request_hash, role, content,
                     json.dumps(sources if role == "assistant" else [], ensure_ascii=False),
                     json.dumps(web_sources if role == "assistant" else [], ensure_ascii=False),
                     json.dumps(context if role == "assistant" else {}, ensure_ascii=False),
                     json.dumps(metadata if role == "assistant" else {}, ensure_ascii=False), now),
                )
                rows.append({
                    "id": message_id, "role": role, "content": content,
                    "sources": sources if role == "assistant" else [],
                    "web_sources": web_sources if role == "assistant" else [],
                    "context": context if role == "assistant" else {},
                    "metadata": metadata if role == "assistant" else {},
                    "created_at": now,
                })
            db.execute(
                "DELETE FROM share_chat_messages WHERE id IN ("
                "SELECT id FROM share_chat_messages WHERE share_id = ? AND video_id = ? AND viewer_key = ? "
                "ORDER BY created_at DESC, rowid DESC LIMIT -1 OFFSET ?)",
                (share_id, video_id, viewer_key, MAX_SHARE_CHAT_MESSAGES),
            )
        except sqlite3.IntegrityError:
            db.rollback()
            return []
    return rows


def clear_share_chat_messages(share_id, video_id, viewer_key):
    """Clear only one viewer's memory for one share and video."""
    if not share_id or not video_id or not viewer_key:
        return 0
    with connect() as db:
        cursor = db.execute(
            "DELETE FROM share_chat_messages WHERE share_id = ? AND video_id = ? AND viewer_key = ?",
            (share_id, video_id, viewer_key),
        )
    return cursor.rowcount


def _decode_generation(row):
    return {
        "id": row["id"],
        "video_id": row["video_id"],
        "question": row["question"],
        "status": row["status"],
        "error": row["error"],
        "answer_message_id": row["answer_message_id"],
        "context": _loads(row["context_json"], {}),
        "created_at": row["created_at"],
        "updated_at": row["updated_at"],
        "finished_at": row["finished_at"],
    }


def start_chat_generation(generation_id, video_id, question, owner=None, context=None, restart_existing=True):
    """Register one question so it can be cancelled and looked up afterwards."""
    generation_id = str(generation_id or "").strip()
    if not generation_id:
        generation_id = str(uuid.uuid4())
    text = str(question or "").strip()[:1000]
    if not text:
        raise ValueError("請輸入問題。")
    now = _now()
    with connect() as db:
        context_row = _video_context(db, video_id)
        if context_row is None or (owner is not None and context_row["owner"] != owner):
            return None
        db.execute(
            # A stopped generation stays stopped, and a foreign identifier is never
            # taken over: the update only applies to this owner's video.
            "INSERT INTO chat_generations(id, video_id, owner, question, status, context_json, "
            "created_at, updated_at) VALUES (?, ?, ?, ?, 'running', ?, ?, ?) "
            "ON CONFLICT(id) DO UPDATE SET status = 'running', error = '', updated_at = excluded.updated_at "
            "WHERE chat_generations.status != 'cancelled' "
            "AND chat_generations.owner = excluded.owner "
            "AND chat_generations.video_id = excluded.video_id AND ?",
            (generation_id, video_id, context_row["owner"], text,
             json.dumps(context or {}, ensure_ascii=False), now, now, int(restart_existing)),
        )
        db.execute(
            "DELETE FROM chat_generations WHERE video_id = ? AND id NOT IN "
            "(SELECT id FROM chat_generations WHERE video_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?)",
            (video_id, video_id, MAX_CHAT_GENERATIONS),
        )
    # A conflicting identifier that belongs to someone else leaves the row alone,
    # so this call must confirm the row it reads back is the one it asked for.
    return get_chat_generation(generation_id, owner=context_row["owner"], video_id=video_id)


def get_chat_generation(generation_id, owner=None, video_id=None):
    clauses = []
    args = [generation_id]
    if owner is not None:
        clauses.append("owner = ?")
        args.append(owner)
    if video_id is not None:
        clauses.append("video_id = ?")
        args.append(video_id)
    where = f" AND {' AND '.join(clauses)}" if clauses else ""
    with connect() as db:
        row = db.execute(
            f"SELECT * FROM chat_generations WHERE id = ?{where}", args
        ).fetchone()
    return _decode_generation(row) if row else None


def list_chat_generations(video_id, owner=None, limit=20):
    with connect() as db:
        if not _owns(db, video_id, owner):
            return []
        rows = db.execute(
            "SELECT * FROM chat_generations WHERE video_id = ? "
            "ORDER BY created_at DESC, rowid DESC LIMIT ?",
            (video_id, max(1, min(MAX_CHAT_GENERATIONS, int(limit or 20)))),
        ).fetchall()
    return [_decode_generation(row) for row in reversed(rows)]


def finish_chat_generation(generation_id, status, error="", answer_message_id=None, video_id=None):
    if status not in CHAT_GENERATION_STATUSES or status == "running":
        raise ValueError("生成狀態不正確。")
    now = _now()
    guard = " AND video_id = ?" if video_id is not None else ""
    args = [status, str(error or "")[:1000], answer_message_id, now, now, generation_id]
    if video_id is not None:
        args.append(video_id)
    with connect() as db:
        cursor = db.execute(
            "UPDATE chat_generations SET status = ?, error = ?, answer_message_id = ?, "
            f"updated_at = ?, finished_at = ? WHERE id = ? AND status = 'running'{guard}",
            args,
        )
        if cursor.rowcount == 0:
            row = db.execute(
                "SELECT * FROM chat_generations WHERE id = ?", (generation_id,)
            ).fetchone()
            return _decode_generation(row) if row else None
        row = db.execute("SELECT * FROM chat_generations WHERE id = ?", (generation_id,)).fetchone()
    return _decode_generation(row)


def cancel_chat_generation(generation_id, owner=None):
    """Ask a running answer to be dropped; a finished one keeps its result."""
    scope, scope_args = _scoped("owner", owner)
    now = _now()
    with connect() as db:
        row = db.execute(
            f"SELECT * FROM chat_generations WHERE id = ?{scope}", (generation_id, *scope_args)
        ).fetchone()
        if row is None:
            return None
        if row["status"] != "running":
            return _decode_generation(row)
        db.execute(
            "UPDATE chat_generations SET status = 'cancelled', error = '使用者停止生成。', "
            "updated_at = ?, finished_at = ? WHERE id = ?",
            (now, now, generation_id),
        )
        row = db.execute("SELECT * FROM chat_generations WHERE id = ?", (generation_id,)).fetchone()
    return _decode_generation(row)


def chat_generation_cancelled(generation_id, video_id=None):
    """True once someone stopped this generation, so nothing may be written back."""
    guard = " AND video_id = ?" if video_id is not None else ""
    args = [generation_id, video_id] if video_id is not None else [generation_id]
    with connect() as db:
        row = db.execute(
            f"SELECT status FROM chat_generations WHERE id = ?{guard}", args
        ).fetchone()
    return bool(row and row["status"] == "cancelled")


def reading_status(video_id):
    """Which reading assets no longer match the live subtitle revision."""
    with connect() as db:
        context = _video_context(db, video_id)
        if context is None:
            return None
        revision = int(context["current_subtitle_revision"] or 0)
        rows = db.execute(
            "SELECT kind, source_revision FROM reading_assets WHERE video_id = ?", (video_id,),
        ).fetchall()
    stale = sorted(
        row["kind"] for row in rows if int(row["source_revision"] or 0) != revision
    )
    return {"revision": revision, "needs_update": bool(stale), "stale_kinds": stale}


def subtitle_revision(video_id, owner=None):
    """The live subtitle revision, or None when the video is not visible."""
    with connect() as db:
        context = _owned_context(db, video_id, owner)
    if context is None:
        return None
    return int(context["current_subtitle_revision"] or 0)


def _translation_source_digest(rows):
    hasher = hashlib.sha256()
    for row in rows:
        hasher.update(f"{int(row['id'])}\x1f{row['source_text']}\x1e".encode("utf-8"))
    return hasher.hexdigest()[:32]


def save_translation_preview(video_id, translations, translation_cues, owner, base_revision,
                             source_digest, ttl_seconds=86400):
    """Persist a non-destructive translation candidate against one subtitle revision."""
    preview_id = str(uuid.uuid4())
    now = datetime.now(timezone.utc)
    created_at = now.isoformat()
    expires_at = (now + timedelta(seconds=max(60, int(ttl_seconds)))).isoformat()
    updates = {int(segment_id): str(text or "").strip()[:10000] for segment_id, text in translations}
    if not updates or any(not text for text in updates.values()):
        raise ValueError("候選譯文不完整，沒有儲存。")
    with connect() as db:
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        if int(context["current_subtitle_revision"] or 0) != int(base_revision):
            raise ValueError("字幕已在翻譯期間變更，候選結果未儲存。")
        rows = db.execute(
            "SELECT id, start_ms, end_ms, source_text, translated_text FROM transcript_segments "
            "WHERE video_id = ? ORDER BY ordinal, id", (video_id,),
        ).fetchall()
        current = {int(row["id"]): row for row in rows}
        if set(current) != set(updates) or _translation_source_digest(rows) != str(source_digest):
            raise ValueError("字幕內容已在翻譯期間變更，候選結果未儲存。")
        items = [{
            "id": int(row["id"]), "start_ms": int(row["start_ms"]), "end_ms": int(row["end_ms"]),
            "source_text": row["source_text"], "current_text": row["translated_text"],
            "candidate_text": updates[int(row["id"])],
        } for row in rows]
        cues = list(translation_cues or [])
        db.execute("DELETE FROM translation_previews WHERE expires_at <= ?", (created_at,))
        db.execute(
            "INSERT INTO translation_previews(id, video_id, owner, base_revision, source_digest, "
            "items_json, cues_json, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (preview_id, video_id, context["owner"], int(base_revision), str(source_digest),
             json.dumps(items, ensure_ascii=False), json.dumps(cues, ensure_ascii=False), created_at, expires_at),
        )
    return get_translation_preview(video_id, preview_id, owner=owner)


def get_translation_preview(video_id, preview_id, owner=None):
    """Return an owner's candidate and whether its source revision is still current."""
    with connect() as db:
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        row = db.execute(
            "SELECT * FROM translation_previews WHERE id = ? AND video_id = ? AND owner = ?",
            (preview_id, video_id, context["owner"]),
        ).fetchone()
        if row is None:
            return None
        now = _now()
        if row["expires_at"] <= now:
            db.execute("DELETE FROM translation_previews WHERE id = ?", (preview_id,))
            return None
        return {
            "id": row["id"], "video_id": row["video_id"], "base_revision": int(row["base_revision"]),
            "source_digest": row["source_digest"], "items": _loads(row["items_json"], []),
            "translation_cues": _loads(row["cues_json"], []), "created_at": row["created_at"],
            "expires_at": row["expires_at"],
            "stale": int(context["current_subtitle_revision"] or 0) != int(row["base_revision"]),
        }


def update_translations(video_id, translations, owner=None, expected_sources=None,
                        translation_cues=None, expected_revision=None):
    cue_rows = list(translation_cues or [])
    with connect() as db:
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        if expected_revision is not None and int(context["current_subtitle_revision"] or 0) != int(expected_revision):
            raise ValueError("字幕修訂已變更，請重新檢視候選譯文後再套用。")
        translations = [(int(segment_id), str(text).strip()[:10000]) for segment_id, text in translations]
        translation_ids = {segment_id for segment_id, _ in translations}
        rows = db.execute(
            "SELECT id, start_ms, end_ms, source_text, word_timings_json FROM transcript_segments "
            "WHERE video_id = ?",
            (video_id,),
        ).fetchall()
        actual = {int(row["id"]): row for row in rows}
        if expected_sources:
            stale = [
                int(segment_id) for segment_id, source in expected_sources.items()
                if int(segment_id) not in actual or actual[int(segment_id)]["source_text"] != source
            ]
            if stale:
                raise ValueError("字幕原文已在翻譯期間變更，請重新翻譯。")
        if any(segment_id not in actual for segment_id in translation_ids):
            raise ValueError("字幕片段已變更，請重新翻譯。")
        old_cues = db.execute(
            "SELECT id, source_segment_ids_json FROM translation_cues WHERE video_id = ?", (video_id,)
        ).fetchall()
        for cue in old_cues:
            sources = set(_loads(cue["source_segment_ids_json"], []))
            if sources & translation_ids and not sources.issubset(translation_ids):
                raise ValueError("重新翻譯前，請先選取這段譯文對應的所有原文字幕。")
        translated = db.execute(
            "SELECT 1 FROM transcript_segments WHERE video_id = ? AND translated_text != '' LIMIT 1",
            (video_id,),
        ).fetchone()
        if translated is not None:
            _archive_subtitles(db, video_id, "retranslate")
        _archive_reading_assets(db, video_id)
        db.executemany(
            "UPDATE transcript_segments SET translated_text = ? WHERE id = ? AND video_id = ?",
            [(text, segment_id, video_id) for segment_id, text in translations],
        )
        for cue in old_cues:
            sources = set(_loads(cue["source_segment_ids_json"], []))
            if sources & translation_ids:
                db.execute("DELETE FROM translation_cues WHERE id = ?", (cue["id"],))
        if translation_cues is None:
            cue_rows = [
                {"text": text, "start_ms": actual[segment_id]["start_ms"],
                 "end_ms": actual[segment_id]["end_ms"], "source_segment_ids": [segment_id]}
                for segment_id, text in translations if text
            ]
        for cue in cue_rows:
            if not isinstance(cue, dict):
                continue
            source_ids = [int(value) for value in cue.get("source_segment_ids", [])]
            if not source_ids or not set(source_ids).issubset(translation_ids):
                raise ValueError("譯文片段的原文來源無效。")
            source_rows = [actual[value] for value in source_ids]
            start = max(0, int(cue.get("start_ms", min(row["start_ms"] for row in source_rows))))
            end = max(start + 1, int(cue.get("end_ms", max(row["end_ms"] for row in source_rows))))
            lower = min(int(row["start_ms"]) for row in source_rows)
            upper = max(int(row["end_ms"]) for row in source_rows)
            if start < lower or end > upper:
                raise ValueError("譯文片段時間必須位於來源字幕範圍內。")
            text = str(cue.get("text") or "").strip()[:10000]
            if not text:
                continue
            ranges = cue.get("source_word_ranges", [])
            if not isinstance(ranges, list):
                ranges = []
            db.execute(
                "INSERT INTO translation_cues(video_id, ordinal, start_ms, end_ms, text, "
                "source_segment_ids_json, source_word_ranges_json) VALUES (?, 0, ?, ?, ?, ?, ?)",
                (video_id, start, end, text, json.dumps(source_ids), json.dumps(ranges)),
            )
        _normalize_translation_cue_ordinals(db, video_id)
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
            "SELECT start_ms, end_ms, source_text, translated_text "
            "FROM transcript_segments WHERE id = ? AND video_id = ?",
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
        source_changed = source is not None and source != (current["source_text"] or "")
        time_changed = start != current["start_ms"] or end != current["end_ms"]
        translation_changed = translated is not None and translated != (current["translated_text"] or "")
        if source_changed:
            # The client echoes the unchanged translation alongside the new
            # source. Only an explicitly different translation is kept.
            if "translated_text" not in updates or translated == (current["translated_text"] or ""):
                translated = ""
        _archive_subtitles(db, video_id, "edit", coalesce_seconds=SEGMENT_EDIT_COALESCE_SECONDS)
        _archive_reading_assets(db, video_id)
        _bump_subtitle_revision(db, video_id)
        db.execute(
            "UPDATE transcript_segments SET start_ms = ?, end_ms = ?, "
            "source_text = COALESCE(?, source_text), translated_text = COALESCE(?, translated_text), "
            "word_timings_json = CASE WHEN ? OR ? THEN '[]' ELSE word_timings_json END "
            "WHERE id = ? AND video_id = ?",
            (start, end, source, translated, int(source_changed), int(time_changed), segment_id, video_id),
        )
        if source_changed or time_changed or translation_changed:
            for cue in db.execute(
                "SELECT id, source_segment_ids_json FROM translation_cues WHERE video_id = ?", (video_id,)
            ).fetchall():
                if segment_id in _loads(cue["source_segment_ids_json"], []):
                    db.execute("DELETE FROM translation_cues WHERE id = ?", (cue["id"],))
            new_text = translated if translated is not None else current["translated_text"]
            if new_text:
                _insert_translation_cue(db, video_id, 0, {
                    "start_ms": start, "end_ms": end, "text": new_text,
                    "source_segment_ids": [segment_id],
                })
                _normalize_translation_cue_ordinals(db, video_id)
        row = db.execute(
            "SELECT id, ordinal, start_ms, end_ms, source_text, translated_text, "
            "word_timings_json, speaker "
            "FROM transcript_segments WHERE id = ? AND video_id = ?",
            (segment_id, video_id),
        ).fetchone()
    result = dict(row)
    result["word_timings"] = _loads(result.pop("word_timings_json", "[]"), [])
    return result


def _decode_translation_cue(row):
    if row is None:
        return None
    cue = dict(row)
    cue["source_segment_ids"] = _loads(cue.pop("source_segment_ids_json", "[]"), [])
    cue["source_word_ranges"] = _loads(cue.pop("source_word_ranges_json", "[]"), [])
    return cue


def _refresh_segment_translation_text(db, video_id, source_ids):
    rows = db.execute(
        "SELECT id FROM transcript_segments WHERE video_id = ?", (video_id,)
    ).fetchall()
    cues = db.execute(
        "SELECT text, source_segment_ids_json FROM translation_cues WHERE video_id = ? ORDER BY ordinal, id",
        (video_id,),
    ).fetchall()
    for segment_id in source_ids:
        texts = [
            cue["text"] for cue in cues
            if segment_id in _loads(cue["source_segment_ids_json"], [])
        ]
        db.execute(
            "UPDATE transcript_segments SET translated_text = ? WHERE video_id = ? AND id = ?",
            ("".join(texts)[:10000], video_id, segment_id),
        )


def update_translation_cue(video_id, cue_id, values, owner=None):
    allowed = {"start_ms", "end_ms", "text"}
    updates = {key: values[key] for key in allowed if key in values}
    if not updates:
        return None
    with connect() as db:
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        row = db.execute(
            "SELECT * FROM translation_cues WHERE id = ? AND video_id = ?", (cue_id, video_id)
        ).fetchone()
        if row is None:
            return None
        source_ids = _loads(row["source_segment_ids_json"], [])
        source_rows = [
            db.execute("SELECT start_ms, end_ms FROM transcript_segments WHERE id = ? AND video_id = ?",
                       (source_id, video_id)).fetchone()
            for source_id in source_ids
        ]
        if not source_rows or any(source is None for source in source_rows):
            raise ValueError("譯文片段的原文來源已不存在，請重新翻譯。")
        start = max(0, int(updates.get("start_ms", row["start_ms"])))
        end = max(start + 1, int(updates.get("end_ms", row["end_ms"])))
        if end - start > 3_600_000:
            raise ValueError("譯文片段不可超過一小時。")
        if start < min(source["start_ms"] for source in source_rows) \
                or end > max(source["end_ms"] for source in source_rows):
            raise ValueError("譯文片段時間必須位於來源字幕範圍內。")
        text = str(updates.get("text", row["text"])).strip()[:10000]
        if not text:
            raise ValueError("譯文片段不可空白。")
        _archive_subtitles(db, video_id, "translation_edit", coalesce_seconds=SEGMENT_EDIT_COALESCE_SECONDS)
        _archive_reading_assets(db, video_id)
        db.execute(
            "UPDATE translation_cues SET start_ms = ?, end_ms = ?, text = ? WHERE id = ?",
            (start, end, text, cue_id),
        )
        _normalize_translation_cue_ordinals(db, video_id)
        _refresh_segment_translation_text(db, video_id, source_ids)
        _bump_subtitle_revision(db, video_id)
        saved = db.execute("SELECT * FROM translation_cues WHERE id = ?", (cue_id,)).fetchone()
    return _decode_translation_cue(saved)


def merge_translation_cues(video_id, cue_ids, owner=None):
    ids = [int(value) for value in cue_ids]
    if len(ids) < 2 or len(set(ids)) != len(ids):
        raise ValueError("請選取至少兩個不同的譯文片段。")
    with connect() as db:
        if _owned_context(db, video_id, owner) is None:
            return None
        placeholders = ",".join("?" for _ in ids)
        rows = db.execute(
            f"SELECT * FROM translation_cues WHERE video_id = ? AND id IN ({placeholders}) ORDER BY ordinal, id",
            (video_id, *ids),
        ).fetchall()
        if len(rows) != len(ids):
            return None
        ordinals = [int(row["ordinal"]) for row in rows]
        if ordinals != list(range(ordinals[0], ordinals[0] + len(ordinals))):
            raise ValueError("只能合併相鄰的譯文片段。")
        source_ids = list(dict.fromkeys(
            source_id for row in rows for source_id in _loads(row["source_segment_ids_json"], [])
        ))
        ranges = [
            word_range for row in rows for word_range in _loads(row["source_word_ranges_json"], [])
        ]
        text = "".join(str(row["text"]) for row in rows)[:10000]
        start, end = min(row["start_ms"] for row in rows), max(row["end_ms"] for row in rows)
        _archive_subtitles(db, video_id, "translation_merge")
        _archive_reading_assets(db, video_id)
        db.execute(f"DELETE FROM translation_cues WHERE id IN ({placeholders})", ids)
        _insert_translation_cue(db, video_id, ordinals[0], {
            "start_ms": start, "end_ms": end, "text": text,
            "source_segment_ids": source_ids, "source_word_ranges": ranges,
        })
        _normalize_translation_cue_ordinals(db, video_id)
        _refresh_segment_translation_text(db, video_id, source_ids)
        _bump_subtitle_revision(db, video_id)
        saved = db.execute(
            "SELECT * FROM translation_cues WHERE video_id = ? ORDER BY id DESC LIMIT 1", (video_id,)
        ).fetchone()
    return _decode_translation_cue(saved)


def split_translation_cue(video_id, cue_id, values, owner=None):
    first_text = str(values.get("first_text") or "").strip()[:10000]
    second_text = str(values.get("second_text") or "").strip()[:10000]
    if not first_text or not second_text:
        raise ValueError("拆分後的兩段譯文都必須有文字。")
    with connect() as db:
        if _owned_context(db, video_id, owner) is None:
            return None
        row = db.execute(
            "SELECT * FROM translation_cues WHERE id = ? AND video_id = ?", (cue_id, video_id)
        ).fetchone()
        if row is None:
            return None
        source_ids = _loads(row["source_segment_ids_json"], [])
        if len(source_ids) != 1:
            raise ValueError("目前只能拆分映射到單一原文字幕的譯文片段。")
        segment = db.execute(
            "SELECT start_ms, end_ms, word_timings_json FROM transcript_segments "
            "WHERE id = ? AND video_id = ?", (source_ids[0], video_id),
        ).fetchone()
        if segment is None:
            raise ValueError("譯文片段的原文來源已不存在。")
        source_ranges = _loads(row["source_word_ranges_json"], [])
        range_for_segment = next((item for item in source_ranges
                                  if int(item.get("segment_id", -1)) == int(source_ids[0])), None)
        word_timings = _loads(segment["word_timings_json"], [])
        boundary = values.get("word_boundary")
        if range_for_segment and word_timings and boundary is not None:
            boundary = int(boundary)
            word_start = int(range_for_segment["word_start"])
            word_end = int(range_for_segment["word_end"])
            if not word_start < boundary <= word_end:
                raise ValueError(f"分割詞序必須介於 {word_start + 1} 到 {word_end}。")
            first_end = int(word_timings[boundary - 1]["end_ms"])
            second_start = int(word_timings[boundary]["start_ms"])
            first_start = int(word_timings[word_start]["start_ms"])
            second_end = int(word_timings[word_end]["end_ms"])
            first_range = {"segment_id": source_ids[0], "word_start": word_start, "word_end": boundary - 1}
            second_range = {"segment_id": source_ids[0], "word_start": boundary, "word_end": word_end}
        else:
            split_at = int(values.get("split_at_ms", 0))
            if not int(row["start_ms"]) < split_at < int(row["end_ms"]):
                raise ValueError("分割時間必須在譯文片段的起訖時間之間。")
            first_start, first_end = int(row["start_ms"]), split_at
            second_start, second_end = split_at + 1, int(row["end_ms"])
            first_range = second_range = None
        _archive_subtitles(db, video_id, "translation_split")
        _archive_reading_assets(db, video_id)
        db.execute("DELETE FROM translation_cues WHERE id = ?", (cue_id,))
        cue_range_first = [first_range] if first_range else []
        cue_range_second = [second_range] if second_range else []
        _insert_translation_cue(db, video_id, row["ordinal"], {
            "start_ms": first_start, "end_ms": first_end, "text": first_text,
            "source_segment_ids": source_ids, "source_word_ranges": cue_range_first,
        })
        _insert_translation_cue(db, video_id, int(row["ordinal"]) + 1, {
            "start_ms": second_start, "end_ms": second_end, "text": second_text,
            "source_segment_ids": source_ids, "source_word_ranges": cue_range_second,
        })
        _normalize_translation_cue_ordinals(db, video_id)
        _refresh_segment_translation_text(db, video_id, source_ids)
        _bump_subtitle_revision(db, video_id)
        saved = db.execute(
            "SELECT * FROM translation_cues WHERE video_id = ? AND source_segment_ids_json = ? "
            "ORDER BY id DESC LIMIT 2", (video_id, json.dumps(source_ids)),
        ).fetchall()
    return [_decode_translation_cue(item) for item in reversed(saved)]


def get_reading_assets(video_id, owner=None):
    """Reading assets plus whether each one still matches the live subtitles."""
    with connect() as db:
        if not _owns(db, video_id, owner):
            return {}
        context = _video_context(db, video_id)
        if context is None:
            return {}
        revision = context["current_subtitle_revision"]
        rows = db.execute(
            "SELECT kind, body, updated_at, source_revision, model "
            "FROM reading_assets WHERE video_id = ?",
            (video_id,),
        ).fetchall()
    return {
        row["kind"]: {
            "body": row["body"],
            "updated_at": row["updated_at"],
            "source_revision": int(row["source_revision"] or 0),
            "model": row["model"] or "",
            "needs_update": int(row["source_revision"] or 0) != int(revision or 0),
        }
        for row in rows
    }


def clean_tags(value):
    """Normalise a tag list: trimmed strings, de-duplicated case-insensitively.

    A wrong type is an error rather than silently dropping every tag, because
    clearing a filter and clearing a video's tags must never be confused.
    """
    if value is None:
        return []
    if isinstance(value, str) or not isinstance(value, (list, tuple, set)):
        raise ValueError("標籤必須是清單。")
    tags = []
    seen = set()
    for item in value:
        tag = " ".join(str(item if item is not None else "").split())[:MAX_TAG_LENGTH]
        if not tag:
            continue
        key = tag.casefold()
        if key in seen:
            continue
        seen.add(key)
        tags.append(tag)
        if len(tags) >= MAX_TAGS:
            break
    return tags


def _loads(value, fallback):
    try:
        parsed = json.loads(value)
    except (TypeError, ValueError):
        return fallback
    return fallback if parsed is None else parsed


def _json_safe(value):
    if hasattr(value, "as_dict") and callable(value.as_dict):
        return _json_safe(value.as_dict())
    if hasattr(value, "__dataclass_fields__"):
        return {
            name: _json_safe(getattr(value, name))
            for name in value.__dataclass_fields__
            if name != "measure_width"
        }
    if isinstance(value, dict):
        return {str(key): _json_safe(item) for key, item in value.items()}
    if isinstance(value, (list, tuple, set, frozenset)):
        return [_json_safe(item) for item in value]
    if callable(value):
        return None
    if value is None or isinstance(value, (bool, int, float, str)):
        return value
    return str(value)


def _canonical_json(value):
    return json.dumps(_json_safe(value), ensure_ascii=False, sort_keys=True, separators=(",", ":"))


def _subtitle_snapshot(db, video_id):
    rows = db.execute(
        "SELECT id, ordinal, start_ms, end_ms, source_text, translated_text "
        "FROM transcript_segments WHERE video_id = ? ORDER BY ordinal, id",
        (video_id,),
    ).fetchall()
    return [
        {
            "cue_id": int(row["id"]),
            "ordinal": int(row["ordinal"]),
            "start_ms": int(row["start_ms"]),
            "end_ms": int(row["end_ms"]),
            "source_text": row["source_text"] or "",
            "translated_text": row["translated_text"] or "",
        }
        for row in rows
    ]


def _subtitle_content_hash(db, video_id, *, include_identity=True):
    snapshot = _subtitle_snapshot(db, video_id)
    if not include_identity:
        snapshot = [{key: value for key, value in cue.items() if key != "cue_id"}
                    for cue in snapshot]
    return hashlib.sha256(_canonical_json(snapshot).encode("utf-8")).hexdigest()


def _subtitle_layout_hash_matches(db, video_id, layout):
    expected = layout.get("content_hash")
    if expected == _subtitle_content_hash(db, video_id):
        return True
    if expected != _subtitle_content_hash(db, video_id, include_identity=False):
        return False
    # Pre-1.8.2 hashes omitted cue ids. Accept only reconstructable layouts,
    # including their saved identities, never a text-only hash on its own.
    try:
        _validate_subtitle_layout_payload(
            db, video_id, _layout_row_payload(layout), recover_legacy_breaks=True,
        )
    except (ValueError, TypeError, KeyError, AttributeError):
        return False
    return True


def _upgrade_subtitle_layout_hashes():
    """Keep valid pre-1.8.2 layout history usable with identity-aware hashes."""
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        for row in db.execute("SELECT * FROM subtitle_layouts").fetchall():
            current_hash = _subtitle_content_hash(db, row["video_id"])
            if row["content_hash"] == current_hash:
                continue
            layout = _decode_layout(row)
            if not _subtitle_layout_hash_matches(db, row["video_id"], layout):
                continue
            payload = _layout_row_payload(row)
            _validate_subtitle_layout_payload(db, row["video_id"], payload, recover_legacy_breaks=True)
            _prepare_layout_payload(payload, row["base_subtitle_revision"], current_hash)
            values = _layout_compare_values(payload)
            assignments = ", ".join(f"{key} = ?" for key in values)
            db.execute(f"UPDATE subtitle_layouts SET {assignments}, content_hash = ? WHERE id = ?",
                       (*values.values(), current_hash, row["id"]))


class SubtitleLayoutConflict(Exception):
    """Raised when a saved layout no longer matches the live subtitles."""

    def __init__(self, message="字幕內容已變更，請重新預覽排版。", *, reason="stale"):
        super().__init__(message)
        self.reason = reason


def _layout_conflict_result(context, current_hash, reason, *, expected_revision=None,
                            expected_hash=None):
    return {
        "conflict": True,
        "reason": reason,
        "current_revision": int(context["current_subtitle_revision"] or 0),
        "current_content_hash": current_hash,
        "expected_revision": expected_revision,
        "expected_content_hash": expected_hash,
    }


def _decode_layout(row):
    if row is None:
        return None
    layout = dict(row)
    for key, fallback in (
        ("layout_policy", {}), ("manual_breaks", []), ("locked_ranges", []),
        ("warnings", []), ("reasons", []), ("layout_context", {}),
        ("source_lines", []), ("translated_lines", []), ("source_breaks", []),
        ("translated_breaks", []), ("layout_json", {}),
    ):
        layout[key] = _loads(layout[key], fallback)
    layout["active"] = bool(layout.get("active"))
    layout["layout_revision"] = int(layout.get("layout_revision") or 0)
    layout["base_subtitle_revision"] = int(layout.get("base_subtitle_revision") or 0)
    return layout


def _layout_payload(layout, *, policy=None, manual_breaks=None, locked_ranges=None,
                    warnings=None, reasons=None, layout_context=None):
    layout_object = layout if hasattr(layout, "as_dict") else None
    if layout_object is not None:
        payload = layout_object.as_dict()
    elif isinstance(layout, dict):
        payload = dict(layout)
    else:
        raise TypeError("layout 必須是 dict 或提供 as_dict() 的排版結果。")
    payload = _json_safe(payload)
    payload.setdefault("source_lines", payload.get("source", {}).get("lines", []))
    payload.setdefault("translated_lines", payload.get("translated", {}).get("lines", []))
    payload.setdefault("source_breaks", payload.get("source", {}).get("grapheme_breaks", []))
    payload.setdefault("translated_breaks", payload.get("translated", {}).get("grapheme_breaks", []))
    payload["warnings"] = list(warnings if warnings is not None else payload.get("warnings", []))
    payload["policy_version"] = str(payload.get("policy_version") or "subtitle-layout-v1")
    inferred_policy = payload.get("layout_policy", {})
    if policy is None and not inferred_policy and layout_object is not None:
        source_layout = getattr(layout_object, "source", None)
        max_width = getattr(source_layout, "max_width", None)
        if max_width is not None:
            inferred_policy = {"max_width": max_width}
    return {
        "layout": payload,
        "policy": policy if policy is not None else inferred_policy,
        "manual_breaks": _json_safe(manual_breaks if manual_breaks is not None else payload.get("manual_breaks", [])),
        "locked_ranges": _json_safe(locked_ranges if locked_ranges is not None else payload.get("locked_ranges", [])),
        "warnings": payload["warnings"],
        "reasons": list(reasons if reasons is not None else payload.get("reasons", [])),
        "layout_context": layout_context if layout_context is not None else payload.get("layout_context", {}),
    }


_LAYOUT_MISSING = object()


def _layout_candidate_items(data):
    """Return persisted layout items without treating nested language data as cues."""
    if not isinstance(data, Mapping):
        raise ValueError("layout 必須是 JSON 物件。")
    for key in ("layouts", "layout_results", "results", "cues", "segments", "items"):
        value = data.get(key)
        if isinstance(value, (list, tuple)):
            return list(value), True
    return [data], False


def _layout_value(item, key, default=_LAYOUT_MISSING):
    if not isinstance(item, Mapping):
        return default
    return item.get(key, default)


def _layout_language_value(item, language, key):
    value = _layout_value(item, f"{language}_{key}")
    if value is not _LAYOUT_MISSING:
        return value
    detail = _layout_value(item, language)
    if isinstance(detail, Mapping) and key in detail:
        return detail[key]
    return _LAYOUT_MISSING


def _layout_item_mapping(item):
    if not isinstance(item, Mapping):
        raise ValueError("字幕排版項目必須是 JSON 物件。")
    if "layout_json" in item:
        raise ValueError("字幕排版項目不可包含另一份 layout_json。")
    nested = item.get("layout")
    if isinstance(nested, Mapping) and not any(
        key in item for key in (
            "cue_id", "id", "ordinal", "source_text", "translated_text",
            "source_lines", "translated_lines", "source", "translated",
        )
    ):
        return nested
    return item


def _layout_int(value, field):
    if isinstance(value, bool):
        raise ValueError(f"{field} 必須是整數。")
    try:
        parsed = int(value)
    except (TypeError, ValueError):
        raise ValueError(f"{field} 必須是整數。") from None
    if isinstance(value, float) and value != parsed:
        raise ValueError(f"{field} 必須是整數。")
    return parsed


def _layout_identity(item):
    item = _layout_item_mapping(item)
    cue_id = item.get("cue_id", _LAYOUT_MISSING)
    item_id = item.get("id", _LAYOUT_MISSING)
    if cue_id is not _LAYOUT_MISSING and item_id is not _LAYOUT_MISSING:
        if cue_id is not None and item_id is not None and str(cue_id) != str(item_id):
            raise ValueError("字幕排版項目的 cue id 不一致。")
    identity = cue_id if cue_id is not _LAYOUT_MISSING else item_id
    ordinal = item.get("ordinal", _LAYOUT_MISSING)
    return identity, ordinal


def _layout_control_for_segment(value, segment, index):
    """Select a manual-break/locked-range control for one live cue."""
    if value is None:
        return None
    if not isinstance(value, Mapping):
        return value
    if "start" in value or "end" in value:
        return [dict(value)]
    if {"source", "translated", "all", "default", "*"}.intersection(value):
        return value
    for key in (segment.get("id"), segment.get("ordinal"), index):
        if key is None:
            continue
        if key in value:
            return value[key]
        if str(key) in value:
            return value[str(key)]
    return value.get("default", value.get("all", value.get("*")))


def _layout_options_for_validation(payload, data, segment, index, item):
    manual = _layout_control_for_segment(payload["manual_breaks"] or item.get("manual_breaks"), segment, index)
    locked = _layout_control_for_segment(payload["locked_ranges"] or item.get("locked_ranges"), segment, index)
    protection = item.get("layout_options") or {}
    if not isinstance(protection, Mapping):
        raise ValueError("layout_options 必須是 JSON 物件。")
    options = {key: protection[key] for key in (
        "source_protected_terms", "translated_protected_terms", "terms", "phrases",
        "source_names", "translated_names",
    ) if key in protection}
    if isinstance(manual, Mapping):
        options["source_manual_breaks"] = manual.get(
            "source", manual.get("all", manual.get("default", manual.get("*")))
        )
        options["translated_manual_breaks"] = manual.get(
            "translated", manual.get("all", manual.get("default", manual.get("*")))
        )
    elif manual is not None:
        options["manual_breaks"] = manual
    if isinstance(locked, Mapping):
        options["source_locked_ranges"] = locked.get(
            "source", locked.get("all", locked.get("default", locked.get("*")))
        )
        options["translated_locked_ranges"] = locked.get(
            "translated", locked.get("all", locked.get("default", locked.get("*")))
        )
    elif locked is not None:
        options["locked_ranges"] = locked
    context = payload["layout_context"]
    context_mode = context.get("language_mode") if isinstance(context, Mapping) else None
    modes = [subtitle_layout.normalize_language_mode(value)["mode"]
             for value in (item.get("language_mode"), data.get("language_mode"), context_mode)
             if value is not None]
    if len(set(modes)) > 1:
        raise ValueError("字幕排版的語言模式不一致。")
    options["language_mode"] = modes[0] if modes else "bilingual"
    for language in ("source", "translated"):
        detail = item.get(language)
        if isinstance(detail, Mapping) and detail.get("language"):
            options[f"{language}_language"] = detail["language"]
    return options


def _layout_policy_for_validation(payload, items):
    policy = payload["policy"]
    if isinstance(policy, Mapping):
        mapping = dict(policy)
    elif isinstance(policy, subtitle_layout.LayoutPolicy):
        return policy
    elif policy:
        mapping = _json_safe(policy)
        if not isinstance(mapping, Mapping):
            raise ValueError("layout policy 必須是 JSON 物件。")
        mapping = dict(mapping)
    else:
        mapping = {}
    if not mapping:
        widths = []
        for raw_item in items:
            item = _layout_item_mapping(raw_item)
            for language in ("source", "translated"):
                detail = item.get(language)
                if isinstance(detail, Mapping) and detail.get("max_width") is not None:
                    widths.append(detail["max_width"])
        if widths and all(value == widths[0] for value in widths):
            mapping["max_width"] = widths[0]
    try:
        return subtitle_layout.LayoutPolicy.from_mapping(mapping)
    except (TypeError, ValueError) as error:
        raise ValueError(f"無法重建字幕排版規則：{error}") from error


def _layout_metadata(data, context, key):
    value = data.get(key, _LAYOUT_MISSING) if isinstance(data, Mapping) else _LAYOUT_MISSING
    if value is _LAYOUT_MISSING and isinstance(context, Mapping):
        value = context.get(key, _LAYOUT_MISSING)
    return value


def _layout_selected_rows(live_rows, data, context, items, collection):
    by_id = {str(row["id"]): row for row in live_rows}
    by_ordinal = {str(row["ordinal"]): row for row in live_rows}
    selected_ids = _layout_metadata(data, context, "selected_segment_ids")
    selected_ordinals = _layout_metadata(data, context, "selected_ordinals")
    if selected_ids is not _LAYOUT_MISSING and not isinstance(selected_ids, (list, tuple)):
        raise ValueError("selected_segment_ids 必須是清單。")
    if selected_ordinals is not _LAYOUT_MISSING and not isinstance(selected_ordinals, (list, tuple)):
        raise ValueError("selected_ordinals 必須是清單。")
    if selected_ids is not _LAYOUT_MISSING and selected_ordinals is not _LAYOUT_MISSING:
        if len(selected_ids) != len(selected_ordinals):
            raise ValueError("字幕排版選取資訊數量不一致。")
    if selected_ids is not _LAYOUT_MISSING:
        rows = []
        for index, cue_id in enumerate(selected_ids):
            row = by_id.get(str(cue_id))
            if row is None:
                raise ValueError("字幕排版包含不存在的 cue id。")
            if selected_ordinals is not _LAYOUT_MISSING and row["ordinal"] != _layout_int(
                selected_ordinals[index], "selected_ordinals"
            ):
                raise ValueError("字幕排版的 cue id 與 ordinal 不一致。")
            rows.append(row)
        return rows
    if selected_ordinals is not _LAYOUT_MISSING:
        rows = []
        for ordinal in selected_ordinals:
            row = by_ordinal.get(str(_layout_int(ordinal, "selected_ordinals")))
            if row is None:
                raise ValueError("字幕排版包含不存在的 ordinal。")
            rows.append(row)
        return rows

    identities = []
    for raw_item in items:
        identity, ordinal = _layout_identity(raw_item)
        identities.append((identity, ordinal))
    has_identity = any(identity is not _LAYOUT_MISSING and identity is not None for identity, _ in identities)
    has_ordinal = any(ordinal is not _LAYOUT_MISSING and ordinal is not None for _, ordinal in identities)
    if not has_identity and not has_ordinal:
        if len(items) == len(live_rows):
            return list(live_rows)
        if len(items) == 1 and len(live_rows) == 1:
            return list(live_rows)
        raise ValueError("字幕排版無法對應目前的字幕片段。")
    rows = []
    for identity, ordinal in identities:
        row = None
        if identity is not _LAYOUT_MISSING and identity is not None:
            row = by_id.get(str(identity))
        if row is None and ordinal is not _LAYOUT_MISSING and ordinal is not None:
            row = by_ordinal.get(str(_layout_int(ordinal, "ordinal")))
        if row is None:
            raise ValueError("字幕排版包含不存在的字幕片段。")
        if identity is not _LAYOUT_MISSING and identity is not None and str(row["id"]) != str(identity):
            raise ValueError("字幕排版的 cue id 不一致。")
        if ordinal is not _LAYOUT_MISSING and ordinal is not None and row["ordinal"] != _layout_int(ordinal, "ordinal"):
            raise ValueError("字幕排版的 ordinal 不一致。")
        rows.append(row)
    if len({row["id"] for row in rows}) != len(rows):
        raise ValueError("字幕排版包含重複的字幕片段。")
    return rows


def _layout_lines_for_validation(item, language):
    value = _layout_language_value(item, language, "lines")
    if value is _LAYOUT_MISSING:
        raise ValueError(f"字幕排版缺少 {language}_lines。")
    if not isinstance(value, (list, tuple)):
        raise ValueError(f"{language}_lines 必須是清單。")
    return list(value)


def _layout_breaks_for_validation(item, language):
    value = _layout_language_value(item, language, "grapheme_breaks")
    if value is _LAYOUT_MISSING:
        value = _layout_value(item, f"{language}_breaks")
    if value is _LAYOUT_MISSING:
        return None
    if not isinstance(value, (list, tuple)):
        raise ValueError(f"{language}_breaks 必須是清單。")
    return [_layout_int(break_value, f"{language}_breaks") for break_value in value]


def _layout_validate_item(item, row, result):
    item = _layout_item_mapping(item)
    identity, ordinal = _layout_identity(item)
    if identity is not _LAYOUT_MISSING and identity is not None and str(identity) != str(row["id"]):
        raise ValueError("字幕排版的 cue id 與目前字幕不一致。")
    if ordinal is not _LAYOUT_MISSING and ordinal is not None and _layout_int(ordinal, "ordinal") != row["ordinal"]:
        raise ValueError("字幕排版的 ordinal 與目前字幕不一致。")
    expected_values = {
        "source_text": row["source_text"] or "",
        "translated_text": row["translated_text"] or "",
        "start_ms": row["start_ms"],
        "end_ms": row["end_ms"],
    }
    for key, expected in expected_values.items():
        value = item.get(key, _LAYOUT_MISSING)
        if value is _LAYOUT_MISSING:
            detail = item.get("source" if key == "source_text" else "translated" if key == "translated_text" else "")
            if isinstance(detail, Mapping) and key.endswith("_text"):
                value = detail.get("text", _LAYOUT_MISSING)
        if value is not _LAYOUT_MISSING and ("text" in key and str(value) != expected or "text" not in key and _layout_int(value, key) != expected):
            raise ValueError("字幕排版的字幕內容或時間與目前字幕不一致。")
        if value is _LAYOUT_MISSING:
            raise ValueError("字幕排版缺少字幕內容或時間。")
    for language, actual in (("source", result.source_lines), ("translated", result.translated_lines)):
        if _layout_lines_for_validation(item, language) != list(actual):
            raise ValueError("字幕排版顯示行與目前排版規則不一致。")
        canonical = getattr(result, language).as_dict()
        detail = item.get(language)
        if isinstance(detail, Mapping):
            for key in ("text", "lines", "raw_lines", "grapheme_breaks"):
                if key in detail and detail[key] != canonical[key]:
                    raise ValueError("字幕排版的巢狀語言資料與重建結果不一致。")
        for key in ("raw_lines", "grapheme_breaks"):
            alias = f"{language}_{key}"
            if alias in item and item[alias] != canonical[key]:
                raise ValueError("字幕排版的語言資料與重建結果不一致。")
        breaks = _layout_breaks_for_validation(item, language)
        expected_breaks = list(getattr(result, f"{language}_breaks"))
        if breaks is not None and breaks != expected_breaks:
            raise ValueError("字幕排版斷點與目前排版規則不一致。")
        if f"{language}_breaks" in item and item[f"{language}_breaks"] != expected_breaks:
            raise ValueError("字幕排版斷點與目前排版規則不一致。")
    for key, expected in (("content_preserved", result.content_preserved), ("timing_preserved", result.timing_preserved)):
        if key in item and bool(item[key]) is not bool(expected):
            raise ValueError("字幕排版未保留字幕內容或時間。")


def _legacy_layout_break_options(item, options):
    """Recover lost v1.8.1 controls, still requiring exact canonical reconstruction."""
    recovered = {key: value for key, value in options.items() if key != "manual_breaks"}
    for language in ("source", "translated"):
        detail = item.get(language)
        breaks = _layout_breaks_for_validation(item, language)
        if not isinstance(detail, Mapping) or not isinstance(detail.get("raw_lines"), list) or breaks is None:
            raise ValueError("舊版字幕排版缺少可驗證的原始行或斷點。")
        recovered[f"{language}_manual_breaks"] = breaks
    return recovered


def _validate_subtitle_layout_payload(db, video_id, payload, *, recover_legacy_breaks=False):
    """Reject layout data that cannot be rebuilt from the current live cues."""
    data = payload["layout"]
    if "layout_json" in data:
        raise ValueError("請提供排版結果或使用已保存排版的 id，不可巢狀包含 layout_json。")
    items, collection = _layout_candidate_items(data)
    if not items:
        raise ValueError("字幕排版至少需要一個字幕片段。")
    context = payload["layout_context"] if isinstance(payload["layout_context"], Mapping) else {}
    live_rows = [dict(row) for row in db.execute(
        "SELECT id, ordinal, start_ms, end_ms, source_text, translated_text "
        "FROM transcript_segments WHERE video_id = ? ORDER BY ordinal, id",
        (video_id,),
    ).fetchall()]
    if not live_rows:
        raise ValueError("目前沒有可供字幕排版的字幕片段。")
    rows = _layout_selected_rows(live_rows, data, context, items, collection)
    if len(rows) != len(items):
        raise ValueError("字幕排版的 cue 數量與目前字幕不一致。")
    if len({row["id"] for row in rows}) != len(rows):
        raise ValueError("字幕排版包含重複的字幕片段。")
    if collection and [row["ordinal"] for row in rows] != sorted(row["ordinal"] for row in rows):
        raise ValueError("字幕排版的字幕順序與目前字幕不一致。")
    policy = _layout_policy_for_validation(payload, items)
    policy_version = str(data.get("policy_version") or "subtitle-layout-v1")
    if policy_version != subtitle_layout.POLICY_VERSION:
        raise ValueError("不支援的字幕排版版本。")
    canonical_items = []
    modes = set()
    recovered_controls = False
    for index, (raw_item, row) in enumerate(zip(items, rows)):
        item = _layout_item_mapping(raw_item)
        options = _layout_options_for_validation(payload, data, row, index, item)
        try:
            item_policy = policy
            if not payload["policy"] and item.get("layout_policy"):
                item_policy = subtitle_layout.LayoutPolicy.from_mapping(item["layout_policy"])
            result = subtitle_layout.layout_segment(row, policy=item_policy, **options)
            _layout_validate_item(item, row, result)
        except (TypeError, ValueError) as error:
            if not recover_legacy_breaks or "layout_options" in item:
                raise ValueError(f"無法重建字幕排版：{error}") from error
            # Only identity/hash-checked legacy rows reach this fallback. New
            # save/apply payloads must supply their real reconstruction controls.
            options = _legacy_layout_break_options(item, options)
            result = subtitle_layout.layout_segment(row, policy=item_policy, **options)
            _layout_validate_item(item, row, result)
            recovered_controls = True
        canonical_items.append({**result.as_dict(), "id": row["id"], "ordinal": row["ordinal"]})
        modes.add(result.language_mode)
    if len(modes) != 1:
        raise ValueError("同一份字幕排版必須使用一致的語言模式。")
    mode = modes.pop()
    payload["layout_context"] = {**context, "language_mode": mode}
    if recovered_controls:
        payload["manual_breaks"] = (
            {str(item["id"]): item["manual_breaks"] for item in canonical_items}
            if collection else canonical_items[0]["manual_breaks"]
        )
    # Only reconstructed cues are authoritative; a sibling layout alias was
    # never validated and must not survive beside the canonical representation.
    data.pop("layout", None)
    if collection:
        for key in ("layouts", "layout_results", "results", "cues", "segments", "items"):
            data.pop(key, None)
        data["layouts"] = canonical_items
    else:
        data.update(canonical_items[0])
    data["language_mode"] = mode


def _layout_insert_values(payload, context, revision, content_hash, now, active, restored_from=None):
    data = payload["layout"]
    return (
        str(uuid.uuid4()), context["video_id"], context["owner"], revision,
        data.get("policy_version", "subtitle-layout-v1"),
        _canonical_json(payload["policy"]), int(context["current_subtitle_revision"] or 0), content_hash,
        _canonical_json(payload["manual_breaks"]), _canonical_json(payload["locked_ranges"]),
        _canonical_json(payload["warnings"]), _canonical_json(payload["reasons"]),
        _canonical_json(payload["layout_context"]), _canonical_json(data.get("source_lines", [])),
        _canonical_json(data.get("translated_lines", [])), _canonical_json(data.get("source_breaks", [])),
        _canonical_json(data.get("translated_breaks", [])), _canonical_json(data), int(bool(active)),
        now, now, restored_from,
    )


def _layout_expected_context(layout, base_subtitle_revision, content_hash):
    """Get the caller's optimistic-concurrency values without mutating layout."""
    if not isinstance(layout, dict):
        return base_subtitle_revision, content_hash
    metadata = layout.get("layout_context")
    if not isinstance(metadata, dict):
        metadata = {}
    if base_subtitle_revision is None:
        base_subtitle_revision = layout.get("base_subtitle_revision", metadata.get("subtitle_revision"))
    if content_hash is None:
        content_hash = layout.get("content_hash", metadata.get("content_hash"))
    if base_subtitle_revision is not None:
        try:
            base_subtitle_revision = int(base_subtitle_revision)
        except (TypeError, ValueError):
            raise ValueError("base_subtitle_revision 必須是整數。")
    if content_hash is not None:
        content_hash = str(content_hash)
    return base_subtitle_revision, content_hash


def _layout_reference(layout=None, layout_id=None, layout_revision=None):
    """Normalise the accepted saved-layout reference forms."""
    if layout_id is None and layout_revision is None:
        if isinstance(layout, int):
            layout_revision = layout
        elif isinstance(layout, str):
            layout_id = layout
        elif isinstance(layout, dict) and layout.get("id") and (
            "layout_json" in layout or "layout_revision" in layout
        ):
            layout_id = layout["id"]
    return layout_id, layout_revision


def _select_subtitle_layout(db, video_id, owner, layout_id=None, layout_revision=None,
                             active=False):
    clauses = ["video_id = ?", "owner = ?"]
    params = [video_id, owner]
    if layout_id is not None:
        clauses.append("id = ?")
        params.append(str(layout_id))
    elif layout_revision is not None:
        try:
            revision = int(layout_revision)
        except (TypeError, ValueError):
            raise ValueError("layout_revision 必須是整數。")
        clauses.append("layout_revision = ?")
        params.append(revision)
    elif active:
        clauses.append("active = 1")
    order = " ORDER BY layout_revision DESC LIMIT 1" if layout_id is None and layout_revision is None else ""
    return db.execute(
        "SELECT * FROM subtitle_layouts WHERE " + " AND ".join(clauses) + order,
        params,
    ).fetchone()


def _set_active_subtitle_layout(db, video_id, layout_id, now):
    db.execute(
        "UPDATE subtitle_layouts SET active = 0, updated_at = ? "
        "WHERE video_id = ? AND active = 1",
        (now, video_id),
    )
    db.execute(
        "UPDATE subtitle_layouts SET active = 1, updated_at = ? "
        "WHERE id = ? AND video_id = ?",
        (now, layout_id, video_id),
    )


def _layout_row_payload(row):
    def decoded(key, default):
        value = row[key]
        return value if isinstance(value, (dict, list)) else _loads(value, default)

    return _layout_payload(
        decoded("layout_json", {}),
        policy=decoded("layout_policy", {}),
        manual_breaks=decoded("manual_breaks", []),
        locked_ranges=decoded("locked_ranges", []),
        warnings=decoded("warnings", []),
        reasons=decoded("reasons", []),
        layout_context=decoded("layout_context", {}),
    )


def _layout_compare_values(payload):
    data = payload["layout"]
    return {
        "policy_version": str(data.get("policy_version") or "subtitle-layout-v1"),
        "layout_policy": _canonical_json(payload["policy"]),
        "manual_breaks": _canonical_json(payload["manual_breaks"]),
        "locked_ranges": _canonical_json(payload["locked_ranges"]),
        "warnings": _canonical_json(payload["warnings"]),
        "reasons": _canonical_json(payload["reasons"]),
        "layout_context": _canonical_json(payload["layout_context"]),
        "source_lines": _canonical_json(data.get("source_lines", [])),
        "translated_lines": _canonical_json(data.get("translated_lines", [])),
        "source_breaks": _canonical_json(data.get("source_breaks", [])),
        "translated_breaks": _canonical_json(data.get("translated_breaks", [])),
        "layout_json": _canonical_json(data),
    }


def _layout_row_matches(row, values):
    return all((row[key] or ("{}" if key in {"layout_policy", "layout_context", "layout_json"}
                              else "[]")) == value for key, value in values.items())


def _prepare_layout_payload(payload, current_revision, current_hash, policy_version=None):
    data = payload["layout"]
    if policy_version is not None:
        data["policy_version"] = str(policy_version)
    data["policy_version"] = str(data.get("policy_version") or "subtitle-layout-v1")
    data["base_subtitle_revision"] = int(current_revision)
    data["content_hash"] = current_hash
    data["layout_policy"] = payload["policy"]
    data["manual_breaks"] = payload["manual_breaks"]
    data["locked_ranges"] = payload["locked_ranges"]
    data["warnings"] = payload["warnings"]
    data["reasons"] = payload["reasons"]
    data["layout_context"] = payload["layout_context"]
    return payload


def _persist_subtitle_layout(db, video_id, context, current_hash, payload, *, activate=True,
                             deduplicate=True, restored_from=None):
    _validate_subtitle_layout_payload(db, video_id, payload)
    current_revision = int(context["current_subtitle_revision"] or 0)
    payload = _prepare_layout_payload(payload, current_revision, current_hash)
    values = _layout_compare_values(payload)
    if deduplicate:
        rows = db.execute(
            "SELECT * FROM subtitle_layouts WHERE video_id = ? AND owner = ? "
            "AND base_subtitle_revision = ? AND content_hash = ? AND policy_version = ? "
            "ORDER BY layout_revision DESC",
            (video_id, context["owner"], current_revision, current_hash, values["policy_version"]),
        ).fetchall()
        for row in rows:
            if not _layout_row_matches(row, values):
                continue
            now = _now()
            if activate:
                _set_active_subtitle_layout(db, video_id, row["id"], now)
            refreshed = db.execute(
                "SELECT * FROM subtitle_layouts WHERE id = ?", (row["id"],)
            ).fetchone()
            result = _decode_layout(refreshed)
            result.update({
                "deduplicated": True,
                "created": False,
                "applied": bool(refreshed["active"]),
            })
            return result

    if activate:
        db.execute(
            "UPDATE subtitle_layouts SET active = 0, updated_at = ? "
            "WHERE video_id = ? AND active = 1",
            (_now(), video_id),
        )
    revision = int(db.execute(
        "SELECT COALESCE(MAX(layout_revision), 0) + 1 FROM subtitle_layouts WHERE video_id = ?",
        (video_id,),
    ).fetchone()[0])
    now = _now()
    context = dict(context)
    context["video_id"] = video_id
    values_to_insert = _layout_insert_values(
        payload, context, revision, current_hash, now, activate, restored_from,
    )
    db.execute(
        "INSERT INTO subtitle_layouts("
        "id, video_id, owner, layout_revision, policy_version, layout_policy, "
        "base_subtitle_revision, content_hash, manual_breaks, locked_ranges, warnings, reasons, "
        "layout_context, source_lines, translated_lines, source_breaks, translated_breaks, "
        "layout_json, active, created_at, updated_at, restored_from"
        ") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
        values_to_insert,
    )
    row = db.execute(
        "SELECT * FROM subtitle_layouts WHERE id = ?", (values_to_insert[0],)
    ).fetchone()
    result = _decode_layout(row)
    result.update({
        "deduplicated": False,
        "created": True,
        "applied": bool(row["active"]),
    })
    return result


def save_subtitle_layout(video_id, layout, owner=None, base_subtitle_revision=None,
                         content_hash=None, policy=None, policy_version=None,
                         manual_breaks=None, locked_ranges=None, warnings=None,
                         reasons=None, layout_context=None, activate=True,
                         deduplicate=True, restored_from=None):
    """Persist a content-preserving layout for the video's current subtitles.

    The supplied revision/hash are optimistic-concurrency guards.  A stale
    caller receives a ``conflict`` result and no row or active-state change.
    """
    payload = _layout_payload(
        layout, policy=policy, manual_breaks=manual_breaks,
        locked_ranges=locked_ranges, warnings=warnings, reasons=reasons,
        layout_context=layout_context,
    )
    expected_revision, expected_hash = _layout_expected_context(
        layout, base_subtitle_revision, content_hash,
    )
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        current_revision = int(context["current_subtitle_revision"] or 0)
        current_hash = _subtitle_content_hash(db, video_id)
        if expected_revision is not None and expected_revision != current_revision:
            return _layout_conflict_result(
                context, current_hash, "subtitle_revision",
                expected_revision=expected_revision, expected_hash=expected_hash,
            )
        if expected_hash is not None and expected_hash != current_hash:
            return _layout_conflict_result(
                context, current_hash, "content_hash",
                expected_revision=expected_revision, expected_hash=expected_hash,
            )
        if policy_version is not None:
            payload["layout"]["policy_version"] = str(policy_version)
        return _persist_subtitle_layout(
            db, video_id, context, current_hash, payload,
            activate=bool(activate), deduplicate=bool(deduplicate),
            restored_from=restored_from,
        )


def create_subtitle_layout(*args, **kwargs):
    """Compatibility name for callers that model persistence as creation."""
    return save_subtitle_layout(*args, **kwargs)


def get_subtitle_layout(video_id, layout_id=None, owner=None, layout_revision=None):
    """Return one saved layout, scoped by video owner, or ``None``."""
    layout_id, layout_revision = _layout_reference(
        layout_id, layout_id=layout_id, layout_revision=layout_revision,
    )
    with connect() as db:
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        row = _select_subtitle_layout(
            db, video_id, context["owner"], layout_id, layout_revision,
        )
    return _decode_layout(row)


def list_subtitle_layouts(video_id, owner=None, active_only=False, limit=None):
    """List layout history newest first without exposing foreign-owner rows."""
    with connect() as db:
        context = _owned_context(db, video_id, owner)
        if context is None:
            return []
        query = (
            "SELECT * FROM subtitle_layouts WHERE video_id = ? AND owner = ? "
            + ("AND active = 1 " if active_only else "")
            + "ORDER BY layout_revision DESC"
        )
        params = [video_id, context["owner"]]
        if limit is not None:
            query += " LIMIT ?"
            params.append(max(1, min(1000, int(limit))))
        rows = db.execute(query, params).fetchall()
    return [_decode_layout(row) for row in rows]


def get_active_subtitle_layout(video_id, owner=None):
    """Return the active layout for a video, or ``None`` when none is applied."""
    with connect() as db:
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        row = _select_subtitle_layout(db, video_id, context["owner"], active=True)
    return _decode_layout(row)


def _apply_saved_subtitle_layout(video_id, owner, layout_id=None, layout_revision=None,
                                 base_subtitle_revision=None, content_hash=None):
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        current_revision = int(context["current_subtitle_revision"] or 0)
        current_hash = _subtitle_content_hash(db, video_id)
        row = _select_subtitle_layout(
            db, video_id, context["owner"], layout_id, layout_revision,
        )
        if row is None:
            return None
        expected_revision, expected_hash = _layout_expected_context(
            None, base_subtitle_revision, content_hash,
        )
        target_revision = int(row["base_subtitle_revision"] or 0)
        target_hash = row["content_hash"] or ""
        if expected_revision is not None and expected_revision != current_revision:
            return _layout_conflict_result(
                context, current_hash, "subtitle_revision",
                expected_revision=expected_revision, expected_hash=expected_hash,
            )
        if expected_hash is not None and expected_hash != current_hash:
            return _layout_conflict_result(
                context, current_hash, "content_hash",
                expected_revision=expected_revision, expected_hash=expected_hash,
            )
        if target_revision != current_revision or target_hash != current_hash:
            return _layout_conflict_result(
                context, current_hash, "layout_stale",
                expected_revision=target_revision, expected_hash=target_hash,
            )
        payload = _layout_row_payload(row)
        _validate_subtitle_layout_payload(db, video_id, payload)
        _prepare_layout_payload(payload, current_revision, current_hash)
        values = _layout_compare_values(payload)
        if not _layout_row_matches(row, values):
            assignments = ", ".join(f"{key} = ?" for key in values)
            db.execute(f"UPDATE subtitle_layouts SET {assignments} WHERE id = ?",
                       (*values.values(), row["id"]))
        now = _now()
        _set_active_subtitle_layout(db, video_id, row["id"], now)
        refreshed = db.execute(
            "SELECT * FROM subtitle_layouts WHERE id = ?", (row["id"],)
        ).fetchone()
    result = _decode_layout(refreshed)
    result.update({"deduplicated": True, "created": False, "applied": True})
    return result


def apply_subtitle_layout(video_id, layout=None, owner=None, base_subtitle_revision=None,
                          content_hash=None, policy=None, policy_version=None,
                          manual_breaks=None, locked_ranges=None, warnings=None,
                          reasons=None, layout_context=None, layout_id=None,
                          layout_revision=None, deduplicate=True):
    """Apply a preview layout, or activate a previously saved layout reference."""
    reference_id, reference_revision = _layout_reference(
        layout, layout_id=layout_id, layout_revision=layout_revision,
    )
    if reference_id is not None or reference_revision is not None:
        return _apply_saved_subtitle_layout(
            video_id, owner, reference_id, reference_revision,
            base_subtitle_revision, content_hash,
        )
    if layout is None:
        raise ValueError("缺少字幕排版結果。")
    return save_subtitle_layout(
        video_id, layout, owner=owner,
        base_subtitle_revision=base_subtitle_revision,
        content_hash=content_hash, policy=policy, policy_version=policy_version,
        manual_breaks=manual_breaks, locked_ranges=locked_ranges,
        warnings=warnings, reasons=reasons, layout_context=layout_context,
        activate=True, deduplicate=deduplicate,
    )


def restore_subtitle_layout(video_id, layout_id=None, owner=None, layout_revision=None,
                            base_subtitle_revision=None, content_hash=None):
    """Restore a saved layout as a new layout revision without touching subtitles."""
    layout_id, layout_revision = _layout_reference(
        layout_id, layout_id=layout_id, layout_revision=layout_revision,
    )
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        current_revision = int(context["current_subtitle_revision"] or 0)
        current_hash = _subtitle_content_hash(db, video_id)
        target = _select_subtitle_layout(
            db, video_id, context["owner"], layout_id, layout_revision,
        )
        if target is None:
            return None
        expected_revision, expected_hash = _layout_expected_context(
            None, base_subtitle_revision, content_hash,
        )
        if expected_revision is not None and expected_revision != current_revision:
            return _layout_conflict_result(
                context, current_hash, "subtitle_revision",
                expected_revision=expected_revision, expected_hash=expected_hash,
            )
        if expected_hash is not None and expected_hash != current_hash:
            return _layout_conflict_result(
                context, current_hash, "content_hash",
                expected_revision=expected_revision, expected_hash=expected_hash,
            )
        target_revision = int(target["base_subtitle_revision"] or 0)
        target_hash = target["content_hash"] or ""
        if target_revision != current_revision or target_hash != current_hash:
            return _layout_conflict_result(
                context, current_hash, "layout_stale",
                expected_revision=target_revision, expected_hash=target_hash,
            )
        payload = _layout_row_payload(target)
        return _persist_subtitle_layout(
            db, video_id, context, current_hash, payload,
            activate=True, deduplicate=False, restored_from=target["id"],
        )


# Short aliases make the persistence layer convenient for server code while
# keeping the explicit subtitle-prefixed API as the documented contract.
get_active_layout = get_active_subtitle_layout
list_layouts = list_subtitle_layouts
save_layout = save_subtitle_layout
apply_layout = apply_subtitle_layout
restore_layout = restore_subtitle_layout


def _decode_job(row):
    if row is None:
        return None
    job = dict(row)
    job["auto_process"] = bool(job["auto_process"])
    job["cancel_requested"] = bool(job.get("cancel_requested", 0))
    job["kind"] = str(job.get("kind") or "pipeline")
    job["params"] = _loads(job.get("params_json"), {})
    job["glossary"] = _loads(job.get("glossary_json"), [])
    job["checkpoint"] = _loads(job.get("checkpoint_json"), {})
    return job


ACTIVE_JOB_STATUSES = ("queued", "running")
JOB_STATUSES = ("queued", "running", "completed", "failed", "cancelled")


MAX_LEXICON_ENTRIES = 500
MAX_LEXICON_SOURCE = 120


def clean_lexicon(entries):
    """Normalise glossary entries: trimmed, 120-character source, first wins."""
    cleaned = []
    seen = set()
    for item in entries if isinstance(entries, (list, tuple)) else []:
        if not isinstance(item, dict):
            continue
        source = " ".join(str(item.get("source") or "").split())[:MAX_LEXICON_SOURCE]
        target = " ".join(str(item.get("target") or "").split())[:MAX_LEXICON_SOURCE]
        note = " ".join(str(item.get("note") or "").split())[:160]
        if not source or not target:
            continue
        key = source.casefold()
        if key in seen:
            continue
        seen.add(key)
        cleaned.append({"source": source, "target": target, "note": note})
        if len(cleaned) >= MAX_LEXICON_ENTRIES:
            break
    return cleaned


def update_language(video_id, selection=None, mode=None, ids=None, owner=None):
    """Save a validated language selection; raises ValueError for a bad one."""
    normalised = languages.normalise(selection, mode, ids)
    scope, scope_params = _scoped("owner", owner)
    with connect() as db:
        current = db.execute(
            f"SELECT id FROM videos WHERE id = ?{scope}", (video_id, *scope_params)
        ).fetchone()
        if current is None:
            return None
        db.execute(
            "UPDATE videos SET language_mode = ?, language_ids_json = ?, "
            "language_selection = ? WHERE id = ?",
            (normalised["mode"], json.dumps(normalised["ids"], ensure_ascii=False),
             languages.summary(normalised), video_id),
        )
    return get_video(video_id)


def record_detected_language(video_id, code):
    """Remember what the provider actually detected, so the UI can be honest."""
    detected = str(code or "").strip().lower()[:20]
    if not detected:
        return None
    with connect() as db:
        db.execute("UPDATE videos SET detected_language = ? WHERE id = ?", (detected, video_id))
    return detected


def get_lexicon(owner):
    """The account glossary plus the revision used for conflict checks."""
    with connect() as db:
        rows = db.execute(
            "SELECT source, target, note, revision FROM lexicon WHERE owner = ? "
            "ORDER BY source COLLATE NOCASE ASC",
            (owner or "",),
        ).fetchall()
        state = db.execute(
            "SELECT revision FROM lexicon_state WHERE owner = ?", (owner or "",)
        ).fetchone()
    entries = [{"source": row["source"], "target": row["target"], "note": row["note"]} for row in rows]
    return {"entries": entries, "revision": int(state["revision"]) if state else 0,
            "limit": MAX_LEXICON_ENTRIES, "max_source_length": MAX_LEXICON_SOURCE}


def save_lexicon(owner, entries, base_revision=None):
    """Replace an account glossary, refusing a write based on a stale revision."""
    owner = owner or ""
    cleaned = clean_lexicon(entries)
    now = _now()
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        state = db.execute(
            "SELECT revision FROM lexicon_state WHERE owner = ?", (owner,)
        ).fetchone()
        current = int(state["revision"]) if state else 0
        if base_revision is not None and int(base_revision) != current:
            return None
        revision = current + 1
        db.execute(
            "INSERT INTO lexicon_state(owner, revision, updated_at) VALUES (?, ?, ?) "
            "ON CONFLICT(owner) DO UPDATE SET revision = excluded.revision, updated_at = excluded.updated_at",
            (owner, revision, now),
        )
        db.execute("DELETE FROM lexicon WHERE owner = ?", (owner,))
        db.executemany(
            "INSERT INTO lexicon(id, owner, source, target, note, revision, created_at, updated_at) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
            [
                (str(uuid.uuid4()), owner, item["source"], item["target"], item["note"], revision, now, now)
                for item in cleaned
            ],
        )
    return get_lexicon(owner)


def effective_glossary(owner, video_glossary=None):
    """The account glossary with the video's own terms taking precedence."""
    merged = {item["source"].casefold(): dict(item) for item in get_lexicon(owner)["entries"]}
    for item in clean_lexicon(video_glossary):
        merged[item["source"].casefold()] = {
            "source": item["source"], "target": item["target"], "note": item.get("note", ""),
        }
    return [merged[key] for key in sorted(merged)]


def get_correction_lexicon(owner):
    """The account's transcription correction rules plus the write revision."""
    with connect() as db:
        rows = db.execute(
            "SELECT source, target, note FROM correction_lexicon WHERE owner = ? "
            "ORDER BY source ASC",
            (owner or "",),
        ).fetchall()
        state = db.execute(
            "SELECT revision FROM correction_lexicon_state WHERE owner = ?", (owner or "",)
        ).fetchone()
    return {
        "entries": [{"source": row["source"], "target": row["target"], "note": row["note"]} for row in rows],
        "revision": int(state["revision"]) if state else 0,
        "limit": corrections.MAX_RULES,
        "max_field_length": corrections.MAX_FIELD_LENGTH,
    }


def save_correction_lexicon(owner, entries, base_revision=None):
    """Replace the correction rules, refusing a write based on a stale revision.

    Unlike the translation glossary the source is compared case-sensitively, so
    ``cat`` and ``Cat`` are two different rules and both are kept.
    """
    owner = owner or ""
    cleaned = corrections.clean_rules(entries)
    now = _now()
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        state = db.execute(
            "SELECT revision FROM correction_lexicon_state WHERE owner = ?", (owner,)
        ).fetchone()
        current = int(state["revision"]) if state else 0
        if base_revision is not None and int(base_revision) != current:
            return None
        revision = current + 1
        db.execute(
            "INSERT INTO correction_lexicon_state(owner, revision, updated_at) VALUES (?, ?, ?) "
            "ON CONFLICT(owner) DO UPDATE SET revision = excluded.revision, updated_at = excluded.updated_at",
            (owner, revision, now),
        )
        db.execute("DELETE FROM correction_lexicon WHERE owner = ?", (owner,))
        db.executemany(
            "INSERT INTO correction_lexicon(id, owner, source, target, note, revision, created_at, updated_at) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
            [
                (str(uuid.uuid4()), owner, item["source"], item["target"], item["note"], revision, now, now)
                for item in cleaned
            ],
        )
    return get_correction_lexicon(owner)


def correction_snapshot(owner):
    """Pin the rules a new job must use, with the revision they came from."""
    lexicon = get_correction_lexicon(owner)
    return {"revision": lexicon["revision"], "rules": lexicon["entries"]}


PLAYLIST_PREVIEW_TTL = timedelta(minutes=30)
_PLAYLIST_OPTION_UNSET = object()


class PlaylistPreviewNotFound(ValueError):
    pass


class PlaylistPreviewConflict(ValueError):
    pass


def create_playlist_import_preview(owner, source_url, playlist, folder_id=None,
                                   language_selection=None, corrections=None):
    """Persist an immutable owner-scoped playlist snapshot for later selection."""
    owner = str(owner or "")
    if not owner or not isinstance(playlist, dict):
        raise ValueError("播放清單預覽資料不正確。")
    entries, skipped_entries, seen = [], [], set()
    for position, item in enumerate(playlist.get("entries", []), 1):
        item = item if isinstance(item, dict) else {}
        video_id = str(item.get("id") or "")
        try:
            position = max(1, int(item.get("position", position)))
        except (TypeError, ValueError, OverflowError):
            pass
        if not re.fullmatch(r"[A-Za-z0-9_-]{11}", video_id) or video_id in seen:
            skipped_entries.append({"position": position, "title": "無法提供或重複的影片", "reason": "項目已略過。"})
            continue
        seen.add(video_id)
        try:
            duration_ms = max(0, int(item["duration_ms"])) if item.get("duration_ms") is not None else None
        except (TypeError, ValueError, OverflowError):
            duration_ms = None
        entries.append({
            "id": video_id,
            "title": " ".join(str(item.get("title") or "YouTube 影片").split())[:200],
            "url": f"https://www.youtube.com/watch?v={video_id}",
            "position": position,
            "duration_ms": duration_ms,
            "thumbnail_url": youtube_thumbnail_url(item.get("thumbnail_url"), video_id),
        })
    extra_skipped_count = len(skipped_entries)
    for item in playlist.get("skipped_entries", []):
        if isinstance(item, dict):
            skipped_entries.append({
                "position": item.get("position"),
                "title": " ".join(str(item.get("title") or "無法提供的影片").split())[:200],
                "reason": " ".join(str(item.get("reason") or "YouTube 未提供此項目。").split())[:300],
            })
    if not entries and not skipped_entries:
        raise ValueError("播放清單中沒有可選取的影片。")
    normalized = languages.normalise(language_selection) if language_selection else None
    if folder_id is not None and folder_id != "":
        folder_id = str(folder_id)
    else:
        folder_id = None
    preview_id = str(uuid.uuid4())
    created_at = datetime.now(timezone.utc)
    expires_at = created_at + PLAYLIST_PREVIEW_TTL
    serialized_entries = json.dumps(entries, ensure_ascii=False)
    selection_json = json.dumps(normalized, ensure_ascii=False) if normalized else None
    corrections_json = json.dumps(corrections or {"revision": 0, "rules": []}, ensure_ascii=False)
    total_count = playlist.get("total_count")
    try:
        total_count = max(0, int(total_count)) if total_count is not None else None
    except (TypeError, ValueError, OverflowError):
        total_count = None
    skipped_count = max(len(skipped_entries), max(0, int(playlist.get("skipped_count") or 0)) + extra_skipped_count)
    observed_count = len(entries) + skipped_count
    truncated = bool(playlist.get("truncated")) or (total_count is not None and total_count > observed_count)
    title = " ".join(str(playlist.get("title") or "YouTube 播放清單").split())[:300]
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        if folder_id is not None:
            _active_owned_folder(db, folder_id, owner)
        db.execute(
            "INSERT INTO playlist_import_previews(id, owner, source_url, folder_id, playlist_title, "
            "entries_json, skipped_entries_json, skipped_count, total_count, truncated, "
            "language_selection_json, corrections_json, created_at, expires_at) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (preview_id, owner, str(source_url), folder_id, title, serialized_entries,
             json.dumps(skipped_entries, ensure_ascii=False), skipped_count, total_count, int(truncated),
             selection_json, corrections_json, created_at.isoformat(), expires_at.isoformat()),
        )
    return {
        "preview_id": preview_id,
        "playlist_title": title,
        "entries": entries,
        "skipped_entries": skipped_entries,
        "skipped_count": skipped_count,
        "total_count": total_count,
        "truncated": truncated,
        "folder_id": folder_id,
        "language_selection": normalized or languages.normalise(),
        "expires_at": expires_at.isoformat(),
    }


def cancel_playlist_import_preview(preview_id, owner):
    """Cancel a pending preview without creating any library or job records."""
    now = _now()
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        row = db.execute(
            "SELECT state, expires_at FROM playlist_import_previews WHERE id = ? AND owner = ?",
            (str(preview_id or ""), str(owner or "")),
        ).fetchone()
        if row is None:
            return None
        if row["state"] == "consumed":
            raise PlaylistPreviewConflict("這份播放清單已匯入，不能取消。")
        if row["state"] == "active" and row["expires_at"] <= now:
            db.execute(
                "UPDATE playlist_import_previews SET state = 'expired' WHERE id = ? AND owner = ?",
                (preview_id, owner),
            )
            return {"cancelled": False, "state": "expired"}
        if row["state"] == "active":
            db.execute(
                "UPDATE playlist_import_previews SET state = 'cancelled' WHERE id = ? AND owner = ?",
                (preview_id, owner),
            )
        return {"cancelled": row["state"] in {"active", "cancelled"},
                "state": "cancelled" if row["state"] == "active" else row["state"]}


def consume_playlist_import_preview(preview_id, selected_ids, owner, auto_process=False,
                                    folder_id=_PLAYLIST_OPTION_UNSET,
                                    language_selection=_PLAYLIST_OPTION_UNSET):
    """Consume once on one write connection; identical retries reuse the durable outcome."""
    if not isinstance(selected_ids, list) or not selected_ids:
        raise ValueError("請至少選取一部影片。")
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        row = db.execute(
            "SELECT * FROM playlist_import_previews WHERE id = ? AND owner = ?",
            (str(preview_id or ""), str(owner or "")),
        ).fetchone()
        if row is None:
            raise PlaylistPreviewNotFound("找不到這份播放清單預覽；它可能已過期。")
        now = _now()
        if row["state"] == "active" and row["expires_at"] <= now:
            db.execute(
                "UPDATE playlist_import_previews SET state = 'expired' WHERE id = ? AND owner = ?",
                (preview_id, owner),
            )
            # Return after the transaction commits so expiry is durable.
            expired = True
        else:
            expired = False
        if expired:
            outcome, replayed = None, False
        else:
            entries = _loads(row["entries_json"], [])
            entry_by_id = {entry.get("id"): entry for entry in entries if isinstance(entry, dict)}
            if any(not isinstance(item, str) for item in selected_ids):
                raise ValueError("選取的影片清單不正確。")
            if any(item not in entry_by_id for item in selected_ids):
                raise ValueError("選取的影片不在這份播放清單預覽中。")
            requested = set(selected_ids)
            canonical_ids = [entry["id"] for entry in entries if entry["id"] in requested]
            confirmation_folder_id = row["folder_id"] if folder_id is _PLAYLIST_OPTION_UNSET else folder_id
            if confirmation_folder_id in (None, ""):
                confirmation_folder_id = None
            elif not isinstance(confirmation_folder_id, str):
                raise ValueError("資料夾識別碼不正確。")
            stored_selection = languages.normalise(_loads(row["language_selection_json"], None))
            selection = (stored_selection if language_selection is _PLAYLIST_OPTION_UNSET
                         else languages.normalise(language_selection))
            if row["state"] == "consumed":
                outcome = _loads(row["outcome_json"], {})
                confirmed_auto_process = bool(outcome["jobs"][0]["auto_process"])
                if (_loads(row["selected_ids_json"], []) != canonical_ids
                        or confirmation_folder_id != row["folder_id"] or selection != stored_selection
                        or bool(auto_process) != confirmed_auto_process):
                    raise PlaylistPreviewConflict("這份播放清單已用不同選取內容或匯入設定匯入，不能再次變更。")
                replayed = True
            elif row["state"] != "active":
                raise PlaylistPreviewConflict("這份播放清單預覽已取消或失效。")
            else:
                member = db.execute(
                    "SELECT membership_role FROM admin_users WHERE email = ?", (owner,),
                ).fetchone()
                if member and member["membership_role"] == "guest" and not access.role(owner):
                    raise ValueError("登入訪客無法建立私人背景工作。")
                folder_id = confirmation_folder_id
                if folder_id is not None:
                    folder = db.execute(
                        "SELECT id FROM folders WHERE id = ? AND owner = ? AND archived = 0",
                        (folder_id, owner),
                    ).fetchone()
                    if folder is None:
                        raise ValueError("找不到使用中的資料夾。")
                else:
                    folder = db.execute(
                        "SELECT id FROM folders WHERE archived = 0 AND owner = ? ORDER BY created_at LIMIT 1",
                        (owner,),
                    ).fetchone()
                    if folder is None:
                        folder_id = str(uuid.uuid4())
                        db.execute(
                            "INSERT INTO folders(id, name, created_at, owner, updated_at) VALUES (?, ?, ?, ?, ?)",
                            (folder_id, "未分類", now, owner, now),
                        )
                    else:
                        folder_id = folder["id"]
                corrections_snapshot = _loads(row["corrections_json"], {"revision": 0, "rules": []})
                lexicon_rows = db.execute(
                    "SELECT source, target, note FROM lexicon WHERE owner = ? ORDER BY source COLLATE NOCASE ASC",
                    (owner,),
                ).fetchall()
                merged_glossary = {item["source"].casefold(): dict(item) for item in lexicon_rows}
                glossary = [merged_glossary[key] for key in sorted(merged_glossary)]
                videos, jobs = [], []
                for video_entry in (entry_by_id[item] for item in canonical_ids):
                    video_id = str(uuid.uuid4())
                    source_url = video_entry["url"]
                    video_title = " ".join(str(video_entry.get("title") or "YouTube 影片").split())[:160]
                    language_mode = selection["mode"] if selection else languages.DEFAULT_MODE
                    language_ids = selection["ids"] if selection else []
                    db.execute(
                        "INSERT INTO videos(id, title, translated_title, settings_json, created_at, folder_id, "
                        "source_url, owner, folder_position, language_mode, language_ids_json, language_selection) "
                        "VALUES (?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?)",
                        (video_id, video_title, json.dumps(DEFAULT_SETTINGS, ensure_ascii=False), now, folder_id,
                         source_url, owner, _next_folder_position(db, folder_id), language_mode,
                         json.dumps(language_ids, ensure_ascii=False),
                         languages.summary(selection) if selection else ""),
                    )
                    _touch_folder(db, folder_id)
                    video_row = db.execute(
                        "SELECT v.*, f.name AS folder_name, f.archived AS folder_archived "
                        "FROM videos v LEFT JOIN folders f ON f.id = v.folder_id WHERE v.id = ?",
                        (video_id,),
                    ).fetchone()
                    video = _decode_video(video_row)
                    params = {"source_url": source_url}
                    if selection:
                        params["language"] = selection
                    if corrections_snapshot is not None:
                        params["corrections"] = corrections_snapshot
                    job_id = str(uuid.uuid4())
                    db.execute(
                        "INSERT INTO processing_jobs(id, video_id, owner, kind, status, step, progress, "
                        "language, auto_process, input_revision, params_json, glossary_json, attempt, "
                        "checkpoint_json, created_at, updated_at) "
                        "VALUES (?, ?, ?, 'pipeline', 'queued', '等待處理', 0, ?, ?, 0, ?, ?, 0, '{}', ?, ?)",
                        (job_id, video_id, owner, languages.summary(selection) if selection else "",
                         int(bool(auto_process)), json.dumps(params, ensure_ascii=False),
                         json.dumps(glossary, ensure_ascii=False), now, now),
                    )
                    db.execute(
                        "INSERT INTO job_events(job_id, level, stage, message, created_at) "
                        "VALUES (?, 'info', '等待處理', '工作已排入佇列。', ?)",
                        (job_id, now),
                    )
                    job = _decode_job(db.execute(
                        "SELECT * FROM processing_jobs WHERE id = ?", (job_id,),
                    ).fetchone())
                    videos.append(video)
                    jobs.append(job)
                outcome = {
                    "preview_id": row["id"],
                    "playlist_title": row["playlist_title"],
                    "videos": videos,
                    "jobs": jobs,
                    "imported_count": len(videos),
                    "skipped_count": int(row["skipped_count"] or 0),
                    "total_count": row["total_count"],
                    "folder_id": folder_id,
                    "language_selection": selection,
                }
                db.execute(
                    "UPDATE playlist_import_previews SET state = 'consumed', selected_ids_json = ?, "
                    "folder_id = ?, language_selection_json = ?, outcome_json = ? "
                    "WHERE id = ? AND owner = ? AND state = 'active'",
                    (json.dumps(canonical_ids, ensure_ascii=False), confirmation_folder_id,
                     json.dumps(selection, ensure_ascii=False), json.dumps(outcome, ensure_ascii=False), row["id"], owner),
                )
                replayed = False
    if expired:
        raise PlaylistPreviewConflict("這份播放清單預覽已過期，請重新貼上網址。")
    return outcome, replayed


def resolve_corrections(owner, snapshot=None):
    """The rule list a running job must apply.

    A job always uses the snapshot taken when it was created, so retrying an old
    job reproduces the same output even after the account rules changed.
    """
    if isinstance(snapshot, dict) and isinstance(snapshot.get("rules"), list):
        return corrections.clean_rules(snapshot["rules"])
    return corrections.clean_rules(get_correction_lexicon(owner)["entries"])


def apply_correction_rules(video_id, rules, owner=None):
    """Correct the live cues once, keeping the uncorrected text as a version.

    Returns ``{"changed", "revision", "summary", "matches"}``, or None when the
    video is missing or belongs to someone else. When nothing matches, no
    revision is created so an unrelated rule book cannot churn the history.
    """
    cleaned = corrections.clean_rules(rules)
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        current = int(context["current_subtitle_revision"] or 0)
        if not cleaned:
            return {"changed": 0, "revision": current, "summary": corrections.summarise({}, 0), "matches": {}}
        rows = db.execute(
            "SELECT id, ordinal, start_ms, end_ms, source_text, translated_text "
            "FROM transcript_segments WHERE video_id = ? ORDER BY ordinal",
            (video_id,),
        ).fetchall()
        cues, totals, changed = corrections.apply_to_segments([dict(row) for row in rows], cleaned)
        if not changed:
            return {"changed": 0, "revision": current, "summary": corrections.summarise(totals, 0), "matches": {}}
        _archive_subtitles(db, video_id, "transcription_correction")
        _archive_reading_assets(db, video_id)
        # Corrections can shift word boundaries, so retain text but clear stale word timings
        # and re-anchor any existing translation as one conservative cue per source segment.
        db.execute("DELETE FROM translation_cues WHERE video_id = ?", (video_id,))
        for index, cue in enumerate(cues):
            db.execute(
                "UPDATE transcript_segments SET source_text = ?, translated_text = ?, "
                "word_timings_json = '[]' WHERE id = ?",
                (cue["source_text"], cue["translated_text"], cue["id"]),
            )
            if cue["translated_text"]:
                segment = db.execute(
                    "SELECT start_ms, end_ms FROM transcript_segments WHERE id = ?", (cue["id"],)
                ).fetchone()
                _insert_translation_cue(db, video_id, index, {
                    "start_ms": segment["start_ms"], "end_ms": segment["end_ms"],
                    "text": cue["translated_text"], "source_segment_ids": [cue["id"]],
                })
        _bump_subtitle_revision(db, video_id)
        return {
            "changed": changed, "revision": current + 1, "matches": totals,
            "summary": corrections.summarise(totals, changed),
        }


def apply_ai_transcript_correction(video_id, updates, owner=None, expected_sources=None,
                                   reason="ai-transcript-correction"):
    """Write AI-corrected transcript cues once, keeping the uncorrected text as a version.

    Returns ``{"changed", "revision", "summary"}``, or None when the video is
    missing or belongs to someone else. ``updates`` are ``(segment_id, text)``
    pairs that differ from what was corrected; every pair must still sit on the
    source text it was produced from, or the call refuses instead of guessing.
    """
    cleaned = []
    for segment_id, text in (updates or []):
        cleaned.append((int(segment_id), str(text or "").strip()[:10000]))
    cleaned = [(segment_id, text) for segment_id, text in cleaned if text]
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        current = int(context["current_subtitle_revision"] or 0)
        if not cleaned:
            return {"changed": 0, "revision": current}
        rows = db.execute(
            "SELECT id, start_ms, end_ms, source_text, translated_text "
            "FROM transcript_segments WHERE video_id = ? ORDER BY ordinal",
            (video_id,),
        ).fetchall()
        actual = {int(row["id"]): row for row in rows}
        if expected_sources:
            stale = [
                int(segment_id) for segment_id, source in expected_sources.items()
                if int(segment_id) not in actual or actual[int(segment_id)]["source_text"] != source
            ]
            if stale:
                raise ValueError("字幕原文已在校正期間變更，請重新校正。")
        changed = [(segment_id, text) for segment_id, text in cleaned
                   if segment_id in actual and actual[int(segment_id)]["source_text"] != text]
        if not changed:
            return {"changed": 0, "revision": current}
        _archive_subtitles(db, video_id, str(reason)[:80])
        _archive_reading_assets(db, video_id)
        # Corrections can shift word boundaries, so retain text but clear stale word timings
        # and re-anchor any existing translation as one conservative cue per source segment.
        db.execute("DELETE FROM translation_cues WHERE video_id = ?", (video_id,))
        for segment_id, text in changed:
            db.execute(
                "UPDATE transcript_segments SET source_text = ?, word_timings_json = '[]' WHERE id = ?",
                (text, segment_id),
            )
        for index, segment_id in enumerate(actual):
            row = actual[int(segment_id)]
            if row["translated_text"]:
                _insert_translation_cue(db, video_id, index, {
                    "start_ms": row["start_ms"], "end_ms": row["end_ms"],
                    "text": row["translated_text"], "source_segment_ids": [int(segment_id)],
                })
        _bump_subtitle_revision(db, video_id)
        return {"changed": len(changed), "revision": current + 1}


def _chapter_source(db, video_id, owner=None):
    video = db.execute(
        "SELECT id, owner, media_key, source_url, duration_ms, current_source_version, current_subtitle_revision "
        "FROM videos WHERE id = ?", (video_id,),
    ).fetchone()
    if video is None or (owner is not None and video["owner"] != owner):
        return None
    segments = [dict(row) for row in db.execute(
        "SELECT id, start_ms, end_ms, source_text, translated_text FROM transcript_segments "
        "WHERE video_id = ? ORDER BY start_ms, id", (video_id,),
    )]
    snapshot = {"source_version": str(video["current_source_version"]),
                "source_revision": int(video["current_subtitle_revision"]),
                "duration_ms": int(video["duration_ms"] or 0), "media_key": video["media_key"],
                "source_url": video["source_url"], "segments": segments}
    digest = hashlib.sha256(json.dumps(snapshot, ensure_ascii=False, sort_keys=True).encode()).hexdigest()
    return {**snapshot, "source_hash": digest, "video_id": video_id, "owner": video["owner"]}


def _latest_chapters(db, video_id):
    return db.execute("SELECT * FROM video_chapter_revisions WHERE video_id = ? "
                      "ORDER BY revision DESC LIMIT 1", (video_id,)).fetchone()


def _chapter_payload(source, saved=None):
    if saved is None:
        return {"video_id": source["video_id"], "revision": 0,
                "source_revision": source["source_revision"], "source_version": source["source_version"],
                "needs_update": False, "manually_edited": False, "model": "", "updated_at": None, "chapters": []}
    stale = any(saved[key] != source[key] for key in
                ("source_revision", "source_version", "source_hash", "duration_ms"))
    return {"video_id": source["video_id"], "revision": int(saved["revision"]),
            "source_revision": int(saved["source_revision"]), "source_version": saved["source_version"],
            "needs_update": stale, "manually_edited": bool(saved["manually_edited"]),
            "model": saved["model"], "updated_at": saved["updated_at"],
            "chapters": _loads(saved["chapters_json"], [])}


def get_chapters(video_id, owner=None):
    with connect() as db:
        db.execute("BEGIN")
        source = _chapter_source(db, video_id, owner)
        return _chapter_payload(source, _latest_chapters(db, video_id)) if source else None


def list_chapter_revisions(video_id, owner=None):
    with connect() as db:
        db.execute("BEGIN")
        source = _chapter_source(db, video_id, owner)
        if source is None:
            return None
        return [_chapter_payload(source, row) for row in db.execute(
            "SELECT * FROM video_chapter_revisions WHERE video_id = ? ORDER BY revision DESC", (video_id,),
        )]


def _check_chapter_revision(saved, expected_revision):
    expected = chapters.revision(expected_revision)
    current = int(saved["revision"]) if saved else 0
    if expected != current:
        raise chapters.ChapterConflict("小節已被其他視窗更新，請重新載入後再操作。")
    return current


def _insert_chapter_revision(db, source, values, revision, provenance, manually_edited, model, job_id=None):
    db.execute(
        "INSERT INTO video_chapter_revisions(video_id, revision, source_revision, source_version, source_hash, "
        "duration_ms, chapters_json, manually_edited, model, updated_at, generation_job_id) "
        "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
        (source["video_id"], revision, provenance["source_revision"], provenance["source_version"],
         provenance["source_hash"], provenance["duration_ms"], json.dumps(values, ensure_ascii=False),
         int(manually_edited), str(model or "")[:300], _now(), job_id),
    )
    return _chapter_payload(source, _latest_chapters(db, source["video_id"]))


def save_chapters(video_id, values, expected_revision, owner=None):
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        source = _chapter_source(db, video_id, owner)
        if source is None:
            return None
        saved = _latest_chapters(db, video_id)
        current = _check_chapter_revision(saved, expected_revision)
        values = chapters.validate(values, source["duration_ms"])
        # A manual correction cannot certify an old AI result against new media
        # or subtitles. Only regeneration records the current source provenance.
        provenance = saved if saved is not None else source
        return _insert_chapter_revision(db, source, values, current + 1, provenance, True,
                                        saved["model"] if saved else "")


def _chapter_job_params(db, video_id, params, owner=None):
    source = _chapter_source(db, video_id, owner)
    if source is None:
        raise ValueError("找不到影片。")
    if not source["media_key"]:
        raise ValueError("請先上傳影片，再產生小節。")
    saved = _latest_chapters(db, video_id)
    _check_chapter_revision(saved, params.get("expected_revision"))
    confirmed = params.get("overwrite_confirmed", False)
    if type(confirmed) is not bool:
        raise ValueError("overwrite_confirmed 必須為布林值。")
    if saved is not None and not confirmed:
        raise chapters.ChapterConflict("已有儲存的小節，請明確確認覆寫後再產生。")
    chapters.timed_segments(source["segments"], source["duration_ms"])
    captured = {key: source[key] for key in ("source_revision", "source_version", "source_hash", "duration_ms")}
    # Retry must keep the originally confirmed source, never silently rebase it.
    if any(key in params and params[key] != value for key, value in captured.items()):
        raise chapters.ChapterConflict("影片或字幕已變更，請重新確認並建立產生工作。")
    return {"expected_revision": params["expected_revision"], "overwrite_confirmed": confirmed, **captured}


def chapter_generation_source(video_id, params, owner=None):
    with connect() as db:
        db.execute("BEGIN")
        _chapter_job_params(db, video_id, params, owner)
        return _chapter_source(db, video_id, owner)


def publish_chapters(job_id, lease_owner, values, model=""):
    """Publish and finish under one write lock: stop/source/edit races cannot win later."""
    from .jobs import JobCancelled, JobLeaseLost

    now = _now()
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        job = db.execute("SELECT * FROM processing_jobs WHERE id = ?", (job_id,)).fetchone()
        if job is None or job["kind"] not in {"chapters", "pipeline", "transcribe"}:
            raise JobLeaseLost("找不到小節工作。")
        if job["cancel_requested"]:
            raise JobCancelled("使用者取消工作。")
        if (job["status"] != "running" or job["lease_owner"] != lease_owner
                or not job["lease_expires_at"] or job["lease_expires_at"] <= now):
            raise JobLeaseLost("執行權已失效。")
        automatic = job["kind"] != "chapters"
        checkpoint = _loads(job["checkpoint_json"], {})
        params = checkpoint.get("automatic_chapters_source") if automatic else _loads(job["params_json"], {})
        if not isinstance(params, dict):
            raise ValueError("缺少小節來源快照。")
        source = _chapter_source(db, job["video_id"], job["owner"])
        if source is None:
            raise ValueError("找不到影片。")
        saved = _latest_chapters(db, job["video_id"])
        # Automatic processing never replaces a manual edit, even one saved
        # while the model was generating against the preceding chapter revision.
        if automatic and saved is not None and saved["manually_edited"]:
            result = _chapter_payload(source, saved)
            checkpoint["automatic_chapters_skipped"] = "manually_edited"
        else:
            _chapter_job_params(db, job["video_id"], params, job["owner"])
            values = chapters.validate(values, source["duration_ms"])
            result = _insert_chapter_revision(db, source, values, params["expected_revision"] + 1,
                                              source, False, model, job_id)
        if automatic:
            checkpoint["automatic_chapters"] = True
        checkpoint["chapters_revision"] = result["revision"]
        db.execute(
            "UPDATE processing_jobs SET status = 'completed', step = ?, progress = 100, "
            "checkpoint_json = ?, lease_owner = '', lease_expires_at = NULL, error = '', "
            "updated_at = ?, finished_at = ? WHERE id = ?",
            ("處理完成" if automatic else "小節已儲存", json.dumps(checkpoint, ensure_ascii=False), now, now, job_id),
        )
        finished = _decode_job(db.execute("SELECT * FROM processing_jobs WHERE id = ?", (job_id,)).fetchone())
    return result, finished


def create_processing_job(video_id, language="", auto_process=False, owner=None,
                          kind="pipeline", params=None, glossary=None, corrections=None,
                          input_revision=None, attempt=0, checkpoint=None):
    job_id = str(uuid.uuid4())
    now = _now()
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        member = db.execute(
            "SELECT membership_role FROM admin_users WHERE email = ?", (context["owner"],)
        ).fetchone()
        if member and member["membership_role"] == "guest" and not access.role(context["owner"]):
            raise ValueError("登入訪客無法建立私人背景工作。")
        if input_revision is None:
            input_revision = context["current_subtitle_revision"]
        if glossary is None:
            video = db.execute(
                "SELECT settings_json FROM videos WHERE id = ?", (video_id,)
            ).fetchone()
            settings = _loads(video["settings_json"], {}) if video else {}
            glossary = effective_glossary(
                context["owner"], settings.get("glossary") or [],
            )
        active = db.execute(
            "SELECT id FROM processing_jobs WHERE video_id = ? AND status IN ('queued', 'running')",
            (video_id,),
        ).fetchone()
        if active:
            raise ValueError("這部影片已在處理中。")
        # A retry passes its original params back in, so an existing snapshot is
        # reused instead of being replaced by the account's current rules.
        payload = dict(params or {})
        if kind == "chapters":
            payload = _chapter_job_params(db, video_id, payload, owner)
            input_revision = payload["source_revision"]
        if corrections is not None:
            payload.setdefault("corrections", corrections)
        try:
            db.execute(
                "INSERT INTO processing_jobs(id, video_id, owner, kind, status, step, progress, "
                "language, auto_process, input_revision, params_json, glossary_json, attempt, "
                "checkpoint_json, created_at, updated_at) "
                "VALUES (?, ?, ?, ?, 'queued', '等待處理', 0, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
                (
                    job_id, video_id, context["owner"], str(kind or "pipeline")[:40],
                    str(language or "")[:20], int(bool(auto_process)), int(input_revision or 0),
                    json.dumps(payload, ensure_ascii=False),
                    json.dumps(list(glossary or []), ensure_ascii=False),
                    max(0, int(attempt or 0)),
                    json.dumps(checkpoint or {}, ensure_ascii=False), now, now,
                ),
            )
        except sqlite3.IntegrityError:
            raise ValueError("這部影片已在處理中。") from None
    job = get_processing_job(job_id)
    add_job_event(job_id, "工作已排入佇列。", stage=str(job.get("step") or ""))
    return job


def update_processing_job(job_id, values):
    allowed = {"status", "step", "progress", "error"}
    updates = {key: values[key] for key in allowed if key in values}
    if "status" in updates and updates["status"] not in JOB_STATUSES:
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
            "WHEN ? IN ('completed', 'failed', 'cancelled') THEN ? ELSE finished_at END WHERE id = ?",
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


MAX_JOB_EVENT_BYTES = 2000
MAX_JOB_DETAIL_BYTES = 16000
LEASE_SECONDS = 120
SECRET_PATTERNS = (
    (re.compile(r"(/s/)[A-Za-z0-9_-]{43}(?=/|[?\s\"']|$)"), r"\1[已隱藏分享連結]"),
    (re.compile(r"(?i)\b(sk-[a-z0-9][a-z0-9._-]{6,})"), "[已隱藏金鑰]"),
    (re.compile(r"(?i)\b(bearer)\s+[a-z0-9._~+/=-]{8,}"), r"\1 [已隱藏]"),
    (re.compile(r"(?i)\b(authorization|x-api-key|api[-_]?key|access[-_]?token|refresh[-_]?token|"
                r"client[-_]?secret|password|passwd|secret|signature)\b(\s*[:=]\s*)([^\s,;&\"']+)"),
     r"\1\2[已隱藏]"),
    (re.compile(r"(?i)\b(set-cookie|cookie)\b\s*:\s*[^\n\r]+"), r"\1: [已隱藏]"),
    (re.compile(r"(?i)([?&](?:key|token|sig|signature|api_key|access_token|password|expires)=)[^&\s]+"),
     r"\1[已隱藏]"),
    (re.compile(r"(?i)\b(OPENAI_API_KEY|GOOGLE_CLIENT_SECRET|SERPKITE_API_KEY|EXA_API_KEY|"
                r"VIDORA_[A-Z_]*(?:KEY|SECRET|TOKEN))\b"
                r"(\s*[:=]\s*)([^\s,;]+)"), r"\1\2[已隱藏]"),
    (re.compile(r"(?i)(https?://)[^/\s:@]+:[^/\s@]+@"), r"\1[已隱藏]@"),
)


def redact(text):
    """Strip credentials, cookies and signed query parameters from a log line."""
    value = str(text if text is not None else "")
    for pattern, replacement in SECRET_PATTERNS:
        value = pattern.sub(replacement, value)
    return value


def add_job_event(job_id, message, level="info", stage="", max_bytes=MAX_JOB_EVENT_BYTES):
    """Append one diagnostic line to a job log."""
    text = redact(str(message or "").strip())
    if not text:
        return None
    if len(text.encode("utf-8")) > max_bytes:
        text = text.encode("utf-8")[:max_bytes].decode("utf-8", "ignore")
    created_at = _now()
    with connect() as db:
        if db.execute("SELECT 1 FROM processing_jobs WHERE id = ?", (job_id,)).fetchone() is None:
            return None
        cursor = db.execute(
            "INSERT INTO job_events(job_id, level, stage, message, created_at) VALUES (?, ?, ?, ?, ?)",
            (job_id, str(level or "info")[:20], str(stage or "")[:120], text, created_at),
        )
        event_id = cursor.lastrowid
    return {"id": event_id, "job_id": job_id, "level": level, "stage": stage,
            "message": text, "created_at": created_at}


def list_job_events(job_id, owner=None, limit=200):
    clauses = []
    args = [job_id]
    if owner is not None:
        clauses.append("j.owner = ?")
        args.append(owner)
    where = f" AND {' AND '.join(clauses)}" if clauses else ""
    args.append(max(1, min(1000, int(limit))))
    with connect() as db:
        rows = db.execute(
            "SELECT e.id, e.job_id, e.level, e.stage, e.message, e.created_at "
            "FROM job_events e JOIN processing_jobs j ON j.id = e.job_id "
            f"WHERE e.job_id = ?{where} ORDER BY e.id DESC LIMIT ?",
            args,
        ).fetchall()
    return [dict(row) for row in reversed(rows)]


def lease_expiry(seconds=None):
    seconds = LEASE_SECONDS if seconds is None else float(seconds)
    return (datetime.now(timezone.utc) + timedelta(seconds=seconds)).isoformat()


def claim_processing_job(job_id, lease_owner, lease_seconds=None):
    """Take the execution lease on a queued job. Only one worker can win.

    ``attempt`` counts how often this job row has been started, so a job that is
    reclaimed after a crash reports attempt 2 and resumes from its checkpoint.
    """
    now = _now()
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        cursor = db.execute(
            "UPDATE processing_jobs SET status = 'running', lease_owner = ?, lease_expires_at = ?, "
            "attempt = attempt + 1, started_at = COALESCE(started_at, ?), updated_at = ?, error = '' "
            "WHERE id = ? AND status = 'queued' AND membership_cancel_on_requeue = 0",
            (lease_owner, lease_expiry(lease_seconds), now, now, job_id),
        )
        if cursor.rowcount == 0:
            row = db.execute(
                "SELECT membership_cancel_on_requeue FROM processing_jobs WHERE id = ? AND status = 'queued'",
                (job_id,),
            ).fetchone()
            if row and row[0]:
                db.execute(
                    "UPDATE processing_jobs SET status = 'cancelled', cancel_requested = 1, "
                    "step = '會員權限已變更', lease_owner = '', lease_expires_at = NULL, "
                    "updated_at = ?, finished_at = ? WHERE id = ? AND status = 'queued'",
                    (now, now, job_id),
                )
                db.execute(
                    "INSERT INTO job_events(job_id, level, stage, message, created_at) "
                    "VALUES (?, 'warn', '會員權限', '工作尚未開始，因會員權限變更而取消。', ?)",
                    (job_id, now),
                )
            return None
        row = db.execute("SELECT * FROM processing_jobs WHERE id = ?", (job_id,)).fetchone()
    return _decode_job(row)


def heartbeat_processing_job(job_id, lease_owner, lease_seconds=None):
    """Extend the lease. Returns False once another worker owns the job."""
    with connect() as db:
        cursor = db.execute(
            "UPDATE processing_jobs SET lease_expires_at = ?, updated_at = ? "
            "WHERE id = ? AND status = 'running' AND lease_owner = ?",
            (lease_expiry(lease_seconds), _now(), job_id, lease_owner),
        )
    return cursor.rowcount > 0


def update_leased_job(job_id, lease_owner, values):
    """Update a running job only while this worker still holds the lease."""
    allowed = {"step", "progress", "checkpoint_json", "result_asset_id"}
    updates = {key: values[key] for key in allowed if key in values}
    if not updates:
        return None
    if "step" in updates:
        updates["step"] = str(updates["step"])[:200]
    if "progress" in updates:
        updates["progress"] = min(100, max(0, int(updates["progress"])))
    updates["updated_at"] = _now()
    columns = ", ".join(f"{key} = ?" for key in updates)
    with connect() as db:
        cursor = db.execute(
            f"UPDATE processing_jobs SET {columns} "
            "WHERE id = ? AND status = 'running' AND lease_owner = ?",
            (*updates.values(), job_id, lease_owner),
        )
        if cursor.rowcount == 0:
            return None
        row = db.execute("SELECT * FROM processing_jobs WHERE id = ?", (job_id,)).fetchone()
    return _decode_job(row)


def finish_processing_job(job_id, lease_owner, status, step="", error=""):
    """Close a job held under a lease. A stale worker cannot overwrite a newer result."""
    if status not in {"completed", "failed", "cancelled"}:
        raise ValueError("工作狀態不正確。")
    now = _now()
    with connect() as db:
        cursor = db.execute(
            "UPDATE processing_jobs SET status = ?, step = ?, error = ?, lease_owner = '', "
            "lease_expires_at = NULL, updated_at = ?, finished_at = ? "
            "WHERE id = ? AND status = 'running' AND lease_owner = ?",
            (status, str(step or "")[:200], str(error or "")[:2000], now, now, job_id, lease_owner),
        )
        if cursor.rowcount == 0:
            return None
        row = db.execute("SELECT * FROM processing_jobs WHERE id = ?", (job_id,)).fetchone()
    return _decode_job(row)


def release_processing_job(job_id, lease_owner, step=""):
    """Return a live job to the queue unless a membership downgrade canceled its restart."""
    now = _now()
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        row = db.execute(
            "SELECT membership_cancel_on_requeue FROM processing_jobs "
            "WHERE id = ? AND status = 'running' AND lease_owner = ?",
            (job_id, lease_owner),
        ).fetchone()
        if row is None:
            return False
        if row[0]:
            db.execute(
                "UPDATE processing_jobs SET status = 'cancelled', cancel_requested = 1, "
                "step = '會員權限已變更', lease_owner = '', lease_expires_at = NULL, "
                "updated_at = ?, finished_at = ? WHERE id = ? AND status = 'running' AND lease_owner = ?",
                (now, now, job_id, lease_owner),
            )
            db.execute(
                "INSERT INTO job_events(job_id, level, stage, message, created_at) "
                "VALUES (?, 'warn', '會員權限', '工作未完成且尚未完成執行，因會員權限變更而取消。', ?)",
                (job_id, now),
            )
            return True
        cursor = db.execute(
            "UPDATE processing_jobs SET status = 'queued', lease_owner = '', lease_expires_at = NULL, "
            "step = ?, updated_at = ? WHERE id = ? AND status = 'running' AND lease_owner = ?",
            (str(step or "")[:200], now, job_id, lease_owner),
        )
    return cursor.rowcount > 0


def reclaim_expired_jobs():
    """Return abandoned jobs to the queue; the caller resubmits the returned ids."""
    now = _now()
    with connect() as db:
        rows = db.execute(
            "SELECT id FROM processing_jobs WHERE status = 'running' "
            "AND (lease_owner = '' OR lease_expires_at IS NULL OR lease_expires_at < ?)",
            (now,),
        ).fetchall()
    return requeue_jobs([row["id"] for row in rows])


def running_job_leases():
    """Execution leases that are currently held, as ``(job_id, lease_owner)``."""
    with connect() as db:
        rows = db.execute(
            "SELECT id, lease_owner FROM processing_jobs WHERE status = 'running'"
        ).fetchall()
    return [(row["id"], row["lease_owner"] or "") for row in rows]


def requeue_jobs(job_ids, reason="執行權已失效，工作重新排入佇列。"):
    ids = [job_id for job_id in dict.fromkeys(job_ids) if job_id]
    if not ids:
        return []
    now = _now()
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        placeholders = ", ".join("?" for _ in ids)
        rows = db.execute(
            f"SELECT id, membership_cancel_on_requeue FROM processing_jobs "
            f"WHERE status = 'running' AND id IN ({placeholders})", ids,
        ).fetchall()
        queued, cancelled = [], []
        for row in rows:
            job_id = row["id"]
            if row["membership_cancel_on_requeue"]:
                db.execute(
                    "UPDATE processing_jobs SET status = 'cancelled', cancel_requested = 1, "
                    "step = '會員權限已變更', lease_owner = '', lease_expires_at = NULL, "
                    "updated_at = ?, finished_at = ? WHERE id = ? AND status = 'running'",
                    (now, now, job_id),
                )
                db.execute(
                    "INSERT INTO job_events(job_id, level, stage, message, created_at) "
                    "VALUES (?, 'warn', '會員權限', '工作未完成且尚未完成執行，因會員權限變更而取消。', ?)",
                    (job_id, now),
                )
                cancelled.append(job_id)
            else:
                db.execute(
                    "UPDATE processing_jobs SET status = 'queued', lease_owner = '', lease_expires_at = NULL, "
                    "step = '等待接續處理', updated_at = ? WHERE id = ? AND status = 'running'",
                    (now, job_id),
                )
                db.execute(
                    "INSERT INTO job_events(job_id, level, stage, message, created_at) "
                    "VALUES (?, 'warn', '等待接續處理', ?, ?)",
                    (job_id, reason, now),
                )
                queued.append(job_id)
    return queued


def queued_job_ids():
    with connect() as db:
        rows = db.execute(
            "SELECT id FROM processing_jobs WHERE status = 'queued' ORDER BY created_at, rowid"
        ).fetchall()
    return [row["id"] for row in rows]


def job_cancel_requested(job_id):
    with connect() as db:
        row = db.execute(
            "SELECT cancel_requested FROM processing_jobs WHERE id = ?", (job_id,)
        ).fetchone()
    return bool(row and row["cancel_requested"])


def request_job_cancel(job_id, owner=None):
    """Ask a job to stop. Queued jobs stop at once; running jobs stop at the next checkpoint."""
    scope, scope_args = _scoped("owner", owner)
    now = _now()
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        row = db.execute(
            f"SELECT * FROM processing_jobs WHERE id = ?{scope}", (job_id, *scope_args)
        ).fetchone()
        if row is None:
            return None
        if row["status"] == "queued":
            db.execute(
                "UPDATE processing_jobs SET status = 'cancelled', cancel_requested = 1, step = '已取消', "
                "lease_owner = '', lease_expires_at = NULL, updated_at = ?, finished_at = ? WHERE id = ?",
                (now, now, job_id),
            )
            message = "工作已取消。"
        elif row["status"] == "running":
            db.execute(
                "UPDATE processing_jobs SET cancel_requested = 1, step = '正在取消', updated_at = ? WHERE id = ?",
                (now, job_id),
            )
            message = "已收到取消要求，將在下一個檢查點停止。"
        else:
            return _decode_job(row)
        db.execute(
            "INSERT INTO job_events(job_id, level, stage, message, created_at) VALUES (?, 'info', ?, ?, ?)",
            (job_id, "", message, now),
        )
        row = db.execute("SELECT * FROM processing_jobs WHERE id = ?", (job_id,)).fetchone()
    return _decode_job(row)


def retry_processing_job(job_id, owner=None):
    """Queue a fresh attempt that reuses the original inputs of a finished job."""
    scope, scope_args = _scoped("owner", owner)
    with connect() as db:
        row = db.execute(
            f"SELECT * FROM processing_jobs WHERE id = ?{scope}", (job_id, *scope_args)
        ).fetchone()
        if row is None:
            return None
        if row["status"] not in {"failed", "cancelled"}:
            raise ValueError("只有失敗或已取消的工作可以重試。")
        active = db.execute(
            "SELECT 1 FROM processing_jobs WHERE video_id = ? AND status IN ('queued', 'running')",
            (row["video_id"],),
        ).fetchone()
        if active:
            raise ValueError("這部影片已在處理中。")
    job = create_processing_job(
        row["video_id"],
        row["language"],
        auto_process=bool(row["auto_process"]),
        owner=owner,
        kind=row["kind"],
        params=_loads(row["params_json"], {}),
        glossary=_loads(row["glossary_json"], []),
        input_revision=row["input_revision"],
        attempt=0,
        checkpoint=_loads(row["checkpoint_json"], {}),
    )
    if job:
        add_job_event(job["id"], f"由工作 {job_id} 重試，沿用原輸入與已完成階段。", stage="等待處理")
    return job


def add_media_asset(video_id, storage_key, owner=None, purpose="export", mime_type="",
                    size_bytes=0, duration_ms=0, codec="", checksum=""):
    """Record one stored object as an asset of a video, without touching its media."""
    storage_key = str(storage_key or "").strip()
    if not storage_key:
        raise ValueError("缺少儲存鍵。")
    asset_id = str(uuid.uuid4())
    with connect() as db:
        context = _video_context(db, video_id)
        if context is None or (owner is not None and context["owner"] != owner):
            return None
        db.execute(
            "INSERT INTO media_assets(id, video_id, owner, storage_key, purpose, source_version, "
            "mime_type, size_bytes, duration_ms, codec, checksum, created_at) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (
                asset_id, video_id, context["owner"], storage_key, str(purpose or "export")[:40],
                int(context["current_source_version"] or 1), str(mime_type or "")[:120],
                max(0, int(size_bytes or 0)), max(0, int(duration_ms or 0)),
                str(codec or "")[:60], str(checksum or "")[:120], _now(),
            ),
        )
    return get_media_asset(video_id, asset_id)


def get_media_asset(video_id, asset_id, owner=None):
    with connect() as db:
        if not _owns(db, video_id, owner):
            return None
        row = db.execute(
            "SELECT * FROM media_assets WHERE video_id = ? AND id = ?", (video_id, asset_id)
        ).fetchone()
    return dict(row) if row else None


def list_media_assets(video_id, owner=None, purposes=None):
    with connect() as db:
        if not _owns(db, video_id, owner):
            return []
        clauses = ["video_id = ?"]
        args = [video_id]
        if purposes:
            placeholders = ", ".join("?" for _ in purposes)
            clauses.append(f"purpose IN ({placeholders})")
            args.extend(purposes)
        rows = db.execute(
            f"SELECT * FROM media_assets WHERE {' AND '.join(clauses)} "
            "ORDER BY created_at DESC, rowid DESC",
            args,
        ).fetchall()
    return [dict(row) for row in rows]


def latest_media_asset_id(video_id):
    """The newest asset of a video, so a job row can point at what it produced."""
    with connect() as db:
        row = db.execute(
            "SELECT id FROM media_assets WHERE video_id = ? AND retired_at IS NULL "
            "ORDER BY created_at DESC, rowid DESC LIMIT 1",
            (video_id,),
        ).fetchone()
    return row["id"] if row else None


def save_job_checkpoint(job_id, lease_owner, checkpoint):
    return update_leased_job(job_id, lease_owner, {
        "checkpoint_json": json.dumps(checkpoint or {}, ensure_ascii=False),
    })


def save_reading_assets(video_id, assets, owner=None, source_revision=None, model=""):
    updated = _now()
    with connect() as db:
        context = _owned_context(db, video_id, owner)
        if context is None:
            return None
        if source_revision is None:
            source_revision = context["current_subtitle_revision"]
        source_revision = max(0, int(source_revision or 0))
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
            "INSERT INTO reading_assets(video_id, kind, body, updated_at, source_revision, model) "
            "VALUES (?, ?, ?, ?, ?, ?) "
            "ON CONFLICT(video_id, kind) DO UPDATE SET body = excluded.body, "
            "updated_at = excluded.updated_at, source_revision = excluded.source_revision, "
            "model = excluded.model",
            [
                (video_id, kind, str(body), updated, source_revision, str(model or "")[:120])
                for kind, body in assets.items()
            ],
        )
    return get_reading_assets(video_id)


def list_transcript_versions(video_id, owner=None):
    with connect() as db:
        if not _owns(db, video_id, owner):
            return []
        rows = db.execute(
            "SELECT v.id, v.kind, v.revision, v.source_version, v.reason, v.language, v.provider, "
            "v.model, v.created_at, "
            "(SELECT COUNT(*) FROM transcript_version_segments s WHERE s.version_id = v.id) AS segment_count, "
            "(SELECT COUNT(*) FROM transcript_version_translation_cues c WHERE c.version_id = v.id) AS translation_cue_count "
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
            "SELECT ordinal, start_ms, end_ms, source_text, translated_text, "
            "word_timings_json, speaker "
            "FROM transcript_version_segments WHERE version_id = ? ORDER BY ordinal",
            (version_id,),
        ).fetchall()
        translation_cues = db.execute(
            "SELECT ordinal, start_ms, end_ms, text, source_segment_ids_json, source_word_ranges_json "
            "FROM transcript_version_translation_cues WHERE version_id = ? ORDER BY ordinal",
            (version_id,),
        ).fetchall()
    version = dict(row)
    version["segments"] = []
    for segment in segments:
        item = dict(segment)
        item["word_timings"] = _loads(item.pop("word_timings_json", "[]"), [])
        version["segments"].append(item)
    version["translation_cues"] = []
    for cue in translation_cues:
        item = dict(cue)
        item["source_segment_ids"] = _loads(item.pop("source_segment_ids_json", "[]"), [])
        item["source_word_ranges"] = _loads(item.pop("source_word_ranges_json", "[]"), [])
        version["translation_cues"].append(item)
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
    """Delete a video and return every stored media key the caller must remove.

    Replaced sources leave retired assets behind, so removing only the current
    key would leak objects on disk or in S3.
    """
    scope, scope_args = _scoped("owner", owner)
    with connect() as db:
        row = db.execute(
            f"SELECT media_key, folder_id FROM videos WHERE id = ?{scope}", (video_id, *scope_args)
        ).fetchone()
        if row is None:
            return None
        keys = [
            item[0] for item in db.execute(
                "SELECT storage_key FROM media_assets WHERE video_id = ? UNION SELECT ?",
                (video_id, row["media_key"]),
            ).fetchall()
            if item[0]
        ]
        db.execute("DELETE FROM videos WHERE id = ?", (video_id,))
        _touch_folder(db, row["folder_id"])
    return keys
