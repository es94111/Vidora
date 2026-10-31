import json
from . import database
import uuid
from datetime import datetime, timezone
from pathlib import Path


class MigrationError(RuntimeError):
    pass


def _now():
    return datetime.now(timezone.utc).isoformat()


def _add_columns(db, table, columns):
    existing = {row[1] for row in db.execute(f"PRAGMA table_info({table})")}
    for name, declaration in columns.items():
        if name not in existing:
            db.execute(f"ALTER TABLE {table} ADD COLUMN {name} {declaration}")


_BASELINE_TABLES = (
    """
    CREATE TABLE IF NOT EXISTS folders (
        id TEXT PRIMARY KEY,
        name TEXT NOT NULL,
        archived INTEGER NOT NULL DEFAULT 0,
        created_at TEXT NOT NULL
    )
    """,
    """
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
    )
    """,
    """
    CREATE TABLE IF NOT EXISTS transcript_segments (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
        ordinal INTEGER NOT NULL,
        start_ms INTEGER NOT NULL,
        end_ms INTEGER NOT NULL,
        source_text TEXT NOT NULL,
        translated_text TEXT NOT NULL DEFAULT ''
    )
    """,
    "CREATE INDEX IF NOT EXISTS idx_segments_video_time ON transcript_segments(video_id, start_ms)",
    """
    CREATE TABLE IF NOT EXISTS reading_assets (
        video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
        kind TEXT NOT NULL,
        body TEXT NOT NULL,
        updated_at TEXT NOT NULL,
        PRIMARY KEY(video_id, kind)
    )
    """,
    """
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
    )
    """,
    """
    CREATE INDEX IF NOT EXISTS idx_processing_jobs_video_created
        ON processing_jobs(video_id, created_at DESC)
    """,
)


def _baseline(db, owner):
    for statement in _BASELINE_TABLES:
        db.execute(statement)
    _add_columns(db, "videos", {
        "folder_id": "TEXT REFERENCES folders(id)",
        "media_size_bytes": "INTEGER NOT NULL DEFAULT 0",
        "favorite": "INTEGER NOT NULL DEFAULT 0",
        "last_played_ms": "INTEGER NOT NULL DEFAULT 0",
        "source_url": "TEXT",
    })
    if db.execute("SELECT 1 FROM videos WHERE folder_id IS NULL LIMIT 1").fetchone():
        folder = db.execute(
            "SELECT id FROM folders WHERE name = ? ORDER BY created_at LIMIT 1", ("未分類",)
        ).fetchone()
        folder_id = folder[0] if folder else str(uuid.uuid4())
        if not folder:
            db.execute(
                "INSERT INTO folders(id, name, created_at) VALUES (?, ?, ?)",
                (folder_id, "未分類", _now()),
            )
        db.execute("UPDATE videos SET folder_id = ? WHERE folder_id IS NULL", (folder_id,))


_VERSIONING_TABLES = (
    """
    CREATE TABLE IF NOT EXISTS media_assets (
        id TEXT PRIMARY KEY,
        video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
        owner TEXT NOT NULL,
        storage_key TEXT NOT NULL,
        purpose TEXT NOT NULL DEFAULT 'source',
        source_version INTEGER NOT NULL DEFAULT 1,
        mime_type TEXT NOT NULL DEFAULT '',
        size_bytes INTEGER NOT NULL DEFAULT 0,
        checksum TEXT NOT NULL DEFAULT '',
        codec TEXT NOT NULL DEFAULT '',
        duration_ms INTEGER NOT NULL DEFAULT 0,
        created_at TEXT NOT NULL,
        retired_at TEXT
    )
    """,
    "CREATE INDEX IF NOT EXISTS idx_media_assets_video ON media_assets(video_id, source_version)",
    """
    CREATE TABLE IF NOT EXISTS transcript_versions (
        id TEXT PRIMARY KEY,
        video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
        owner TEXT NOT NULL,
        kind TEXT NOT NULL,
        revision INTEGER NOT NULL DEFAULT 0,
        source_version INTEGER NOT NULL DEFAULT 1,
        language TEXT NOT NULL DEFAULT '',
        provider TEXT NOT NULL DEFAULT '',
        model TEXT NOT NULL DEFAULT '',
        source_asset_id TEXT,
        reason TEXT NOT NULL DEFAULT '',
        created_at TEXT NOT NULL
    )
    """,
    "CREATE INDEX IF NOT EXISTS idx_transcript_versions_video ON transcript_versions(video_id, created_at)",
    """
    CREATE TABLE IF NOT EXISTS transcript_version_segments (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        version_id TEXT NOT NULL REFERENCES transcript_versions(id) ON DELETE CASCADE,
        ordinal INTEGER NOT NULL,
        start_ms INTEGER NOT NULL,
        end_ms INTEGER NOT NULL,
        source_text TEXT NOT NULL,
        translated_text TEXT NOT NULL DEFAULT ''
    )
    """,
    "CREATE INDEX IF NOT EXISTS idx_version_segments ON transcript_version_segments(version_id, ordinal)",
    """
    CREATE TABLE IF NOT EXISTS reading_asset_versions (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
        owner TEXT NOT NULL,
        kind TEXT NOT NULL,
        version INTEGER NOT NULL,
        body TEXT NOT NULL,
        status TEXT NOT NULL,
        source_revision INTEGER NOT NULL DEFAULT 0,
        model TEXT NOT NULL DEFAULT '',
        created_at TEXT NOT NULL,
        UNIQUE(video_id, kind, version)
    )
    """,
    """
    CREATE TABLE IF NOT EXISTS job_events (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        job_id TEXT NOT NULL REFERENCES processing_jobs(id) ON DELETE CASCADE,
        level TEXT NOT NULL DEFAULT 'info',
        stage TEXT NOT NULL DEFAULT '',
        message TEXT NOT NULL,
        created_at TEXT NOT NULL
    )
    """,
    "CREATE INDEX IF NOT EXISTS idx_job_events_job ON job_events(job_id, id)",
)


def _owner_and_versioning(db, owner):
    _add_columns(db, "folders", {
        "owner": "TEXT NOT NULL DEFAULT ''",
        "updated_at": "TEXT NOT NULL DEFAULT ''",
        "revision": "INTEGER NOT NULL DEFAULT 1",
    })
    _add_columns(db, "videos", {
        "owner": "TEXT NOT NULL DEFAULT ''",
        "language_selection": "TEXT NOT NULL DEFAULT ''",
        "current_source_version": "INTEGER NOT NULL DEFAULT 1",
        "current_subtitle_revision": "INTEGER NOT NULL DEFAULT 0",
    })
    _add_columns(db, "processing_jobs", {
        "kind": "TEXT NOT NULL DEFAULT 'pipeline'",
        "owner": "TEXT NOT NULL DEFAULT ''",
        "input_revision": "INTEGER NOT NULL DEFAULT 0",
        "params_json": "TEXT NOT NULL DEFAULT '{}'",
        "glossary_json": "TEXT NOT NULL DEFAULT '[]'",
        "attempt": "INTEGER NOT NULL DEFAULT 0",
        "lease_owner": "TEXT NOT NULL DEFAULT ''",
        "lease_expires_at": "TEXT",
        "checkpoint_json": "TEXT NOT NULL DEFAULT '{}'",
        "cancel_requested": "INTEGER NOT NULL DEFAULT 0",
        "result_asset_id": "TEXT",
    })
    for statement in _VERSIONING_TABLES:
        db.execute(statement)

    db.execute("UPDATE folders SET owner = ?, updated_at = created_at", (owner,))
    db.execute("UPDATE videos SET owner = ?", (owner,))

    asset_ids = {}
    media = db.execute(
        "SELECT id, media_key, media_type, media_size_bytes, duration_ms, created_at "
        "FROM videos WHERE media_key IS NOT NULL AND media_key != ''"
    ).fetchall()
    for video in media:
        asset_id = str(uuid.uuid4())
        asset_ids[video[0]] = asset_id
        db.execute(
            "INSERT INTO media_assets(id, video_id, owner, storage_key, purpose, source_version, "
            "mime_type, size_bytes, duration_ms, created_at) VALUES (?, ?, ?, ?, 'source', 1, ?, ?, ?, ?)",
            (asset_id, video[0], owner, video[1], video[2] or "", video[3], video[4], video[5]),
        )

    # 舊字幕沒有原始 STT 紀錄，標記為 legacy 版本，不宣稱可重建原始辨識結果。
    subtitled = db.execute(
        "SELECT DISTINCT video_id FROM transcript_segments"
    ).fetchall()
    now = _now()
    for row in subtitled:
        video_id = row[0]
        version_id = str(uuid.uuid4())
        db.execute(
            "INSERT INTO transcript_versions(id, video_id, owner, kind, revision, source_version, "
            "source_asset_id, reason, created_at) VALUES (?, ?, ?, 'legacy', 1, 1, ?, 'migration', ?)",
            (version_id, video_id, owner, asset_ids.get(video_id), now),
        )
        db.execute(
            "INSERT INTO transcript_version_segments(version_id, ordinal, start_ms, end_ms, "
            "source_text, translated_text) SELECT ?, ordinal, start_ms, end_ms, source_text, "
            "translated_text FROM transcript_segments WHERE video_id = ? ORDER BY ordinal, id",
            (version_id, video_id),
        )
        db.execute("UPDATE videos SET current_subtitle_revision = 1 WHERE id = ?", (video_id,))

    # 升級在離線時進行，舊版留下的進行中工作不可能仍在執行，且無 checkpoint 可續跑。
    db.execute(
        "UPDATE processing_jobs SET status = 'failed', step = '伺服器重新啟動，工作已中斷', "
        "error = '伺服器重新啟動時，背景工作尚未完成。可從影片動作選單重新處理。', "
        "updated_at = ?, finished_at = ? WHERE status IN ('queued', 'running')",
        (now, now),
    )
    db.execute(
        "UPDATE processing_jobs SET owner = "
        "(SELECT v.owner FROM videos v WHERE v.id = processing_jobs.video_id)"
    )

    db.execute("CREATE INDEX IF NOT EXISTS idx_folders_owner ON folders(owner, name)")
    db.execute("CREATE INDEX IF NOT EXISTS idx_videos_owner ON videos(owner, created_at)")
    db.execute("CREATE INDEX IF NOT EXISTS idx_processing_jobs_owner ON processing_jobs(owner, created_at)")
    db.execute(
        "CREATE UNIQUE INDEX IF NOT EXISTS idx_processing_jobs_one_active "
        "ON processing_jobs(video_id) WHERE status IN ('queued', 'running')"
    )


def _library_metadata(db, owner):
    """自訂標籤與資料夾彙總資訊（LIB-01、LIB-04）。"""
    _add_columns(db, "videos", {"tags_json": "TEXT NOT NULL DEFAULT '[]'"})
    _add_columns(db, "folders", {"updated_at": "TEXT NOT NULL DEFAULT ''", "revision": "INTEGER NOT NULL DEFAULT 1"})

    rows = db.execute("SELECT id, tags_json FROM videos").fetchall()
    for video_id, raw in rows:
        try:
            parsed = json.loads(raw or "[]")
        except ValueError:
            parsed = []
        if not isinstance(parsed, list):
            parsed = []
        db.execute("UPDATE videos SET tags_json = ? WHERE id = ?", (json.dumps(parsed, ensure_ascii=False), video_id))

    db.execute("UPDATE folders SET updated_at = created_at WHERE updated_at = ''")
    db.execute(
        "UPDATE folders SET updated_at = COALESCE("
        "(SELECT MAX(v.created_at) FROM videos v WHERE v.folder_id = folders.id), updated_at)"
    )
    db.execute("CREATE INDEX IF NOT EXISTS idx_videos_folder_created ON videos(folder_id, created_at DESC)")


def _account_lexicon(db, owner):
    """帳號層級的自訂校正詞彙（LEX）。"""
    db.execute(
        """
        CREATE TABLE IF NOT EXISTS lexicon (
            id TEXT PRIMARY KEY,
            owner TEXT NOT NULL,
            source TEXT NOT NULL,
            target TEXT NOT NULL,
            note TEXT NOT NULL DEFAULT '',
            revision INTEGER NOT NULL DEFAULT 1,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
        )
        """
    )
    db.execute("CREATE INDEX IF NOT EXISTS idx_lexicon_owner ON lexicon(owner, source)")
    db.execute(
        "CREATE UNIQUE INDEX IF NOT EXISTS idx_lexicon_owner_source ON lexicon(owner, lower(source))"
    )
    # The revision lives outside the rows so clearing a glossary cannot rewind it.
    db.execute(
        """
        CREATE TABLE IF NOT EXISTS lexicon_state (
            owner TEXT PRIMARY KEY,
            revision INTEGER NOT NULL DEFAULT 0,
            updated_at TEXT NOT NULL
        )
        """
    )


def _correction_lexicon(db, owner):
    """轉錄校正詞庫：辨識錯字的字面替換規則（G05）。

    這張表刻意與翻譯術語的 ``lexicon`` 分開：術語是「原文 → 譯名」的對照，
    校正詞庫是「辨識結果 → 正確寫法」的確定性規則，套用時機也不同。
    來源字串大小寫有別，因此唯一索引不分大小寫正規化。
    """
    db.execute(
        """
        CREATE TABLE IF NOT EXISTS correction_lexicon (
            id TEXT PRIMARY KEY,
            owner TEXT NOT NULL,
            source TEXT NOT NULL,
            target TEXT NOT NULL,
            note TEXT NOT NULL DEFAULT '',
            revision INTEGER NOT NULL DEFAULT 1,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
        )
        """
    )
    db.execute("CREATE INDEX IF NOT EXISTS idx_correction_lexicon_owner ON correction_lexicon(owner, source)")
    db.execute(
        "CREATE UNIQUE INDEX IF NOT EXISTS idx_correction_lexicon_owner_source "
        "ON correction_lexicon(owner, source)"
    )
    # The revision lives outside the rows so clearing the rules cannot rewind it.
    db.execute(
        """
        CREATE TABLE IF NOT EXISTS correction_lexicon_state (
            owner TEXT PRIMARY KEY,
            revision INTEGER NOT NULL DEFAULT 0,
            updated_at TEXT NOT NULL
        )
        """
    )


def _caption_alignment(db, owner):
    """把舊的 position（上／中／下）換算成九宮格對齊值（G07）。

    舊資料只存 position，新的樣式以 caption_alignment 為準。升級時換算一次，
    之後讀取、播放與匯出都使用同一個值；若不換算，讀取時填入的預設值會讓
    原本的「上／中」位置在下一次儲存時被改寫成「下」。
    """
    positions = {"bottom": 2, "middle": 5, "top": 8}
    for video_id, raw in db.execute("SELECT id, settings_json FROM videos").fetchall():
        try:
            settings = json.loads(raw or "{}")
        except ValueError:
            continue
        if not isinstance(settings, dict) or settings.get("caption_alignment") not in (None, ""):
            continue
        position = str(settings.get("position") or "").strip().lower()
        settings["caption_alignment"] = positions.get(position, 2)
        db.execute(
            "UPDATE videos SET settings_json = ? WHERE id = ?",
            (json.dumps(settings, ensure_ascii=False), video_id),
        )


def _language_selection(db, owner):
    """語音語言的模式、候選清單與實際偵測結果（IN-03、IN-04）。"""
    _add_columns(db, "videos", {
        "language_mode": "TEXT NOT NULL DEFAULT 'auto'",
        "language_ids_json": "TEXT NOT NULL DEFAULT '[]'",
        "detected_language": "TEXT NOT NULL DEFAULT ''",
    })
    rows = db.execute("SELECT id, language_selection FROM videos").fetchall()
    for video_id, legacy in rows:
        value = str(legacy or "").strip()
        if not value or value == "auto":
            continue
        # A previous single choice becomes a fixed selection.
        db.execute(
            "UPDATE videos SET language_mode = 'fixed', language_ids_json = ? WHERE id = ?",
            (json.dumps([value]), video_id),
        )


def _reading_provenance(db, owner):
    """閱讀素材的來源修訂與模型，用來提示產物是否需要更新（READ-04）。"""
    _add_columns(db, "reading_assets", {
        "source_revision": "INTEGER NOT NULL DEFAULT 0",
        "model": "TEXT NOT NULL DEFAULT ''",
    })
    # Assets written before this version have no recorded origin; leave them at 0
    # so they show up as needing a refresh instead of pretending to be current.
    db.execute(
        "UPDATE reading_assets SET source_revision = 0 WHERE source_revision = 0"
    )


def _chat_messages(db, owner):
    """每個影片自己的問答紀錄（AI、對話持久化）。"""
    db.execute(
        """
        CREATE TABLE IF NOT EXISTS chat_messages (
            id TEXT PRIMARY KEY,
            video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
            owner TEXT NOT NULL,
            role TEXT NOT NULL,
            content TEXT NOT NULL,
            sources_json TEXT NOT NULL DEFAULT '[]',
            web_sources_json TEXT NOT NULL DEFAULT '[]',
            created_at TEXT NOT NULL
        )
        """
    )
    db.execute("CREATE INDEX IF NOT EXISTS idx_chat_video ON chat_messages(video_id, created_at)")


def _session_revocation(db, owner):
    """已登出的 session 與整帳號撤銷時間（ACC）。"""
    db.execute(
        """
        CREATE TABLE IF NOT EXISTS revoked_sessions (
            fingerprint TEXT PRIMARY KEY,
            email TEXT NOT NULL DEFAULT '',
            expires_at TEXT NOT NULL,
            revoked_at TEXT NOT NULL
        )
        """
    )
    db.execute(
        """
        CREATE TABLE IF NOT EXISTS revoked_accounts (
            email TEXT PRIMARY KEY,
            revoked_before INTEGER NOT NULL,
            revoked_at TEXT NOT NULL
        )
        """
    )


def _chat_generations(db, owner):
    """每次提問的生成紀錄與當下快照，讓取消與事後追查都有依據（M5）。"""
    db.execute(
        """
        CREATE TABLE IF NOT EXISTS chat_generations (
            id TEXT PRIMARY KEY,
            video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
            owner TEXT NOT NULL,
            question TEXT NOT NULL,
            status TEXT NOT NULL DEFAULT 'running',
            error TEXT NOT NULL DEFAULT '',
            answer_message_id TEXT,
            context_json TEXT NOT NULL DEFAULT '{}',
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            finished_at TEXT
        )
        """
    )
    db.execute(
        "CREATE INDEX IF NOT EXISTS idx_chat_generations_video "
        "ON chat_generations(video_id, created_at)"
    )


def _subtitle_layouts(db, owner):
    """字幕顯示排版的獨立修訂；排版永遠不改寫原始字幕。"""
    db.execute(
        """
        CREATE TABLE IF NOT EXISTS subtitle_layouts (
            id TEXT PRIMARY KEY,
            video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
            owner TEXT NOT NULL,
            layout_revision INTEGER NOT NULL,
            policy_version TEXT NOT NULL DEFAULT '',
            layout_policy TEXT NOT NULL DEFAULT '{}',
            base_subtitle_revision INTEGER NOT NULL DEFAULT 0,
            content_hash TEXT NOT NULL DEFAULT '',
            manual_breaks TEXT NOT NULL DEFAULT '[]',
            locked_ranges TEXT NOT NULL DEFAULT '[]',
            warnings TEXT NOT NULL DEFAULT '[]',
            reasons TEXT NOT NULL DEFAULT '[]',
            layout_context TEXT NOT NULL DEFAULT '{}',
            source_lines TEXT NOT NULL DEFAULT '[]',
            translated_lines TEXT NOT NULL DEFAULT '[]',
            source_breaks TEXT NOT NULL DEFAULT '[]',
            translated_breaks TEXT NOT NULL DEFAULT '[]',
            layout_json TEXT NOT NULL DEFAULT '{}',
            active INTEGER NOT NULL DEFAULT 0,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            restored_from TEXT,
            UNIQUE(video_id, layout_revision)
        )
        """
    )
    db.execute(
        "CREATE INDEX IF NOT EXISTS idx_subtitle_layouts_video_revision "
        "ON subtitle_layouts(video_id, layout_revision DESC)"
    )
    db.execute(
        "CREATE INDEX IF NOT EXISTS idx_subtitle_layouts_owner_video "
        "ON subtitle_layouts(owner, video_id, layout_revision DESC)"
    )
    db.execute(
        "CREATE UNIQUE INDEX IF NOT EXISTS idx_subtitle_layouts_one_active "
        "ON subtitle_layouts(video_id) WHERE active = 1"
    )


def _administration(db, owner):
    statements = (
        """CREATE TABLE admin_users (
            email TEXT PRIMARY KEY, display_name TEXT NOT NULL DEFAULT '',
            enabled INTEGER NOT NULL DEFAULT 1, source TEXT NOT NULL DEFAULT 'database',
            monthly_limit INTEGER CHECK(monthly_limit IS NULL OR monthly_limit >= 0),
            last_login_at TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
        )""",
        """CREATE TABLE ai_keys (
            id TEXT PRIMARY KEY, name TEXT NOT NULL, ciphertext TEXT NOT NULL,
            fingerprint TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 1,
            created_at TEXT NOT NULL, updated_at TEXT NOT NULL, last_used_at TEXT
        )""",
        """CREATE TABLE ai_services (
            id TEXT PRIMARY KEY, name TEXT NOT NULL, kind TEXT NOT NULL
                CHECK(kind IN ('chat', 'transcription')),
            base_url TEXT NOT NULL, model TEXT NOT NULL, key_id TEXT NOT NULL,
            enabled INTEGER NOT NULL DEFAULT 1, is_default INTEGER NOT NULL DEFAULT 0,
            created_at TEXT NOT NULL, updated_at TEXT NOT NULL
        )""",
        "CREATE UNIQUE INDEX idx_ai_default ON ai_services(kind) WHERE is_default = 1",
        """CREATE TABLE ai_usage (
            id TEXT PRIMARY KEY, owner TEXT NOT NULL, service_id TEXT NOT NULL DEFAULT '',
            service_name TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL, model TEXT NOT NULL,
            operation TEXT NOT NULL DEFAULT '', video_id TEXT NOT NULL DEFAULT '',
            job_id TEXT NOT NULL DEFAULT '', status TEXT NOT NULL,
            input_tokens INTEGER, output_tokens INTEGER, duration_ms INTEGER NOT NULL DEFAULT 0,
            error TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, finished_at TEXT
        )""",
        "CREATE INDEX idx_ai_usage_owner_time ON ai_usage(owner, created_at)",
        "CREATE INDEX idx_ai_usage_time ON ai_usage(created_at)",
        """CREATE TABLE ai_monthly_usage (
            owner TEXT NOT NULL, month TEXT NOT NULL, requests INTEGER NOT NULL DEFAULT 0,
            PRIMARY KEY(owner, month)
        )""",
        """CREATE TABLE service_errors (
            id TEXT PRIMARY KEY, owner TEXT NOT NULL DEFAULT '', source TEXT NOT NULL,
            operation TEXT NOT NULL DEFAULT '', service_id TEXT NOT NULL DEFAULT '',
            job_id TEXT NOT NULL DEFAULT '', video_id TEXT NOT NULL DEFAULT '',
            message TEXT NOT NULL, resolved INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL
        )""",
        "CREATE INDEX idx_service_errors_time ON service_errors(created_at)",
        """CREATE TABLE admin_audit (
            id TEXT PRIMARY KEY, actor TEXT NOT NULL, action TEXT NOT NULL,
            target TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL
        )""",
        "CREATE INDEX idx_admin_audit_time ON admin_audit(created_at)",
        """CREATE TABLE admin_settings (
            id INTEGER PRIMARY KEY CHECK(id = 1), usage_days INTEGER NOT NULL DEFAULT 90,
            error_days INTEGER NOT NULL DEFAULT 90, audit_days INTEGER NOT NULL DEFAULT 365,
            last_cleanup_at TEXT NOT NULL DEFAULT ''
        )""",
        "INSERT INTO admin_settings(id) VALUES (1)",
    )
    for statement in statements:
        db.execute(statement)


def _operations(db, owner):
    from . import alerts, backups, costs
    costs.install_schema(db)
    alerts.install_schema(db)
    backups.install_schema(db)


def _ai_service_protocol(db, owner):
    _add_columns(db, "ai_services", {
        "protocol": "TEXT NOT NULL DEFAULT 'auto' "
                    "CHECK(protocol IN ('auto', 'openai', 'gemini', 'openai_compatible'))",
    })


def _independent_translation_cues(db, owner):
    _add_columns(db, "transcript_segments", {
        "word_timings_json": "TEXT NOT NULL DEFAULT '[]'",
    })
    _add_columns(db, "transcript_version_segments", {
        "word_timings_json": "TEXT NOT NULL DEFAULT '[]'",
    })
    db.execute(
        "CREATE TABLE IF NOT EXISTS translation_cues ("
        "id INTEGER PRIMARY KEY AUTOINCREMENT, "
        "video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE, "
        "ordinal INTEGER NOT NULL, start_ms INTEGER NOT NULL, end_ms INTEGER NOT NULL, "
        "text TEXT NOT NULL, source_segment_ids_json TEXT NOT NULL DEFAULT '[]', "
        "source_word_ranges_json TEXT NOT NULL DEFAULT '[]')"
    )
    db.execute("CREATE INDEX IF NOT EXISTS idx_translation_cues_video_time ON translation_cues(video_id, start_ms)")
    db.execute(
        "CREATE TABLE IF NOT EXISTS transcript_version_translation_cues ("
        "id INTEGER PRIMARY KEY AUTOINCREMENT, "
        "version_id TEXT NOT NULL REFERENCES transcript_versions(id) ON DELETE CASCADE, "
        "ordinal INTEGER NOT NULL, start_ms INTEGER NOT NULL, end_ms INTEGER NOT NULL, "
        "text TEXT NOT NULL, source_segment_ids_json TEXT NOT NULL DEFAULT '[]', "
        "source_word_ranges_json TEXT NOT NULL DEFAULT '[]')"
    )
    rows = db.execute(
        "SELECT id, video_id, ordinal, start_ms, end_ms, translated_text "
        "FROM transcript_segments WHERE translated_text != '' ORDER BY video_id, ordinal"
    ).fetchall()
    for segment_id, video_id, ordinal, start_ms, end_ms, translated_text in rows:
        db.execute(
            "INSERT INTO translation_cues(video_id, ordinal, start_ms, end_ms, text, source_segment_ids_json) "
            "VALUES (?, ?, ?, ?, ?, ?)",
            (video_id, ordinal, start_ms, end_ms, translated_text, json.dumps([segment_id])),
        )


def _translation_previews(db, owner):
    db.execute(
        "CREATE TABLE IF NOT EXISTS translation_previews ("
        "id TEXT PRIMARY KEY, video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE, "
        "owner TEXT NOT NULL, base_revision INTEGER NOT NULL, source_digest TEXT NOT NULL, "
        "items_json TEXT NOT NULL, cues_json TEXT NOT NULL, created_at TEXT NOT NULL, expires_at TEXT NOT NULL)"
    )
    db.execute(
        "CREATE INDEX IF NOT EXISTS idx_translation_previews_video_owner "
        "ON translation_previews(video_id, owner, expires_at)"
    )


def _ask_message_metadata(db, owner):
    """每則問答訊息帶著提問當下的脈絡：時間、畫面、引用、模型與用量。

    舊訊息沒有這些資料，欄位保持 NULL 而不是補上假值，讓介面可以誠實
    地顯示「未記錄」，而不是捏造一張圖或一個時間。
    """
    _add_columns(db, "chat_messages", {
        "context_json": "TEXT NOT NULL DEFAULT '{}'",
        "metadata_json": "TEXT NOT NULL DEFAULT '{}'",
    })


def _usage_video_index(db, owner):
    """Grouping usage records by video reads them ordered by time within one video."""
    db.execute("CREATE INDEX IF NOT EXISTS idx_ai_usage_video_time ON ai_usage(video_id, created_at)")


def _video_title_translation(db, owner):
    """Keep the source title untouched and store the Traditional Chinese rendering beside it."""
    _add_columns(db, "videos", {"translated_title": "TEXT NOT NULL DEFAULT ''"})


def _pricing_catalog(db, owner):
    """Synced upstream prices are a fallback; manual ai_pricing rows keep precedence."""
    from . import pricing_catalog
    pricing_catalog.install_schema(db)


def _job_execution_start(db, owner):
    """Record when a worker first started a job so the UI can show elapsing run time."""
    _add_columns(db, "processing_jobs", {"started_at": "TEXT"})


def _video_sharing(db, owner):
    from . import sharing
    sharing.install_schema(db)


def _folder_library(db, owner):
    # Back up dependent tables before dropping the parent: ON DELETE CASCADE
    # would otherwise erase guest history even inside the migration transaction.
    tables = ("video_shares", "share_views", "share_daily_views", "share_challenges")
    definitions = {}
    objects = []
    for table in tables:
        definitions[table] = db.execute(
            "SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?", (table,)
        ).fetchone()[0]
        objects.extend(row[0] for row in db.execute(
            "SELECT sql FROM sqlite_master WHERE tbl_name = ? "
            "AND type IN ('index', 'trigger') AND sql IS NOT NULL", (table,)
        ))
        db.execute(f'CREATE TEMP TABLE folder_library_backup_{table} AS SELECT * FROM "{table}"')
    for table in reversed(tables):
        db.execute(f'DROP TABLE "{table}"')
    parent_sql = definitions["video_shares"].replace(
        "video_id TEXT NOT NULL REFERENCES videos(id)",
        "video_id TEXT REFERENCES videos(id)",
    )
    prefix, suffix = parent_sql.rsplit(")", 1)
    db.execute(prefix + ", folder_id TEXT REFERENCES folders(id) ON DELETE CASCADE, "
               "CHECK ((video_id IS NOT NULL) != (folder_id IS NOT NULL)))" + suffix)
    for table in tables[1:]:
        db.execute(definitions[table])
    for table in tables:
        columns = ", ".join('"' + row[1] + '"' for row in db.execute(
            f"PRAGMA table_info(folder_library_backup_{table})"
        ))
        db.execute(f'INSERT INTO "{table}" ({columns}) '
                   f'SELECT {columns} FROM folder_library_backup_{table}')
        db.execute(f"DROP TABLE folder_library_backup_{table}")
    for statement in objects:
        db.execute(statement)
    db.execute("""CREATE TABLE folder_share_videos (
        share_id TEXT NOT NULL REFERENCES video_shares(id) ON DELETE CASCADE,
        video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
        source_version INTEGER NOT NULL,
        PRIMARY KEY (share_id, video_id)
    )""")
    db.execute("CREATE INDEX idx_folder_share_videos_video ON folder_share_videos(video_id)")
    db.execute("CREATE INDEX idx_video_shares_folder ON video_shares(owner, folder_id, created_at)")
    _add_columns(db, "videos", {"folder_position": "INTEGER NOT NULL DEFAULT 0"})
    db.execute("""WITH positions AS (
        SELECT id, ROW_NUMBER() OVER (
            PARTITION BY folder_id ORDER BY favorite DESC, last_played_ms DESC,
            created_at DESC, rowid DESC
        ) - 1 AS position FROM videos
    ) UPDATE videos SET folder_position = (
        SELECT position FROM positions WHERE positions.id = videos.id
    )""")
    db.execute("CREATE INDEX idx_videos_folder_position "
               "ON videos(folder_id, folder_position, created_at, id)")
    db.execute("""CREATE TRIGGER folder_share_videos_invalidate
        AFTER UPDATE OF folder_id, owner, current_source_version ON videos
        WHEN OLD.folder_id IS NOT NEW.folder_id OR OLD.owner IS NOT NEW.owner
            OR OLD.current_source_version IS NOT NEW.current_source_version
        BEGIN
            DELETE FROM folder_share_videos WHERE video_id = NEW.id;
        END""")
    db.execute("""CREATE TRIGGER folder_share_videos_archive
        AFTER UPDATE OF archived ON folders
        WHEN NEW.archived != 0 AND OLD.archived = 0
        BEGIN
            DELETE FROM folder_share_videos WHERE share_id IN (
                SELECT id FROM video_shares WHERE folder_id = NEW.id
            );
        END""")
    if db.execute("PRAGMA foreign_key_check").fetchone():
        raise MigrationError("資料夾分享升級後的外鍵驗證失敗。")


def _login_rate_limit(db, owner):
    db.execute("""CREATE TABLE login_rate_limit_settings (
        id INTEGER PRIMARY KEY CHECK (id = 1),
        attempts INTEGER NOT NULL CHECK (attempts BETWEEN 1 AND 100),
        window_seconds INTEGER NOT NULL CHECK (window_seconds BETWEEN 60 AND 3600),
        cooldown_seconds INTEGER NOT NULL CHECK (cooldown_seconds BETWEEN 30 AND 86400)
    )""")
    db.execute("INSERT INTO login_rate_limit_settings VALUES (1, 10, 300, 600)")


def _api_rate_limits(db, owner):
    from . import rate_limits
    rate_limits.install_schema(db)


def _user_sessions(db, owner):
    from . import user_sessions
    user_sessions.install_schema(db)


def _login_activity(db, owner):
    from . import login_activity
    login_activity.install_schema(db)


def _library_move_undo(db, owner):
    _add_columns(db, "folders", {"library_revision": "INTEGER NOT NULL DEFAULT 0"})
    db.execute("""CREATE TABLE library_move_undos (
        id TEXT PRIMARY KEY, owner TEXT NOT NULL, created_at TEXT NOT NULL,
        expires_at TEXT NOT NULL, consumed_at TEXT,
        moves_json TEXT NOT NULL, folders_json TEXT NOT NULL
    )""")
    db.execute("CREATE INDEX idx_library_move_undos_owner "
               "ON library_move_undos(owner, expires_at)")
    # Membership revisions live in triggers so cascades and non-library writers
    # cannot silently bypass optimistic concurrency.
    db.execute("""CREATE TRIGGER library_video_insert AFTER INSERT ON videos BEGIN
        UPDATE folders SET library_revision = library_revision + 1 WHERE id = NEW.folder_id;
    END""")
    db.execute("""CREATE TRIGGER library_video_delete AFTER DELETE ON videos BEGIN
        UPDATE folders SET library_revision = library_revision + 1 WHERE id = OLD.folder_id;
    END""")
    db.execute("""CREATE TRIGGER library_video_update
        AFTER UPDATE OF folder_id, folder_position, owner ON videos
        WHEN OLD.folder_id IS NOT NEW.folder_id
            OR OLD.folder_position IS NOT NEW.folder_position OR OLD.owner IS NOT NEW.owner
        BEGIN
            UPDATE folders SET library_revision = library_revision + 1
                WHERE id IN (OLD.folder_id, NEW.folder_id);
        END""")
    db.execute("""CREATE TRIGGER library_folder_scope
        AFTER UPDATE OF archived, owner ON folders
        WHEN OLD.archived IS NOT NEW.archived OR OLD.owner IS NOT NEW.owner
        BEGIN
            UPDATE folders SET library_revision = library_revision + 1 WHERE id = NEW.id;
        END""")


def _share_content_changes(db, owner):
    _add_columns(db, "video_shares", {
        "content_added": "INTEGER NOT NULL DEFAULT 0",
        "content_removed": "INTEGER NOT NULL DEFAULT 0",
        "content_revision": "INTEGER NOT NULL DEFAULT 0",
        "content_changed_at": "INTEGER",
    })
    _add_columns(db, "folder_share_videos", {"shared_title": "TEXT NOT NULL DEFAULT ''"})
    db.execute("""UPDATE folder_share_videos SET shared_title = COALESCE((
        SELECT COALESCE(NULLIF(translated_title, ''), title) FROM videos
        WHERE videos.id = folder_share_videos.video_id), '')""")
    db.execute("""CREATE TABLE share_content_changes (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        share_id TEXT NOT NULL REFERENCES video_shares(id) ON DELETE CASCADE,
        video_id TEXT NOT NULL,
        title TEXT NOT NULL,
        action TEXT NOT NULL CHECK(action IN ('added', 'removed')),
        created_at INTEGER NOT NULL DEFAULT (CAST(strftime('%s', 'now') AS INTEGER))
    )""")
    db.execute("CREATE INDEX idx_share_content_changes_share ON share_content_changes(share_id, id)")
    db.execute("""CREATE TABLE share_change_deliveries (
        change_id INTEGER NOT NULL REFERENCES share_content_changes(id) ON DELETE CASCADE,
        recipient TEXT NOT NULL,
        status TEXT NOT NULL CHECK(status IN ('attempted', 'sent', 'unknown')),
        attempted_at INTEGER NOT NULL,
        PRIMARY KEY(change_id, recipient)
    )""")
    db.execute("""CREATE TRIGGER share_content_journal AFTER INSERT ON share_content_changes
        BEGIN
            UPDATE video_shares SET content_added = content_added + (NEW.action = 'added'),
                content_removed = content_removed + (NEW.action = 'removed'),
                content_revision = NEW.id, content_changed_at = NEW.created_at
                WHERE id = NEW.share_id;
            DELETE FROM share_content_changes WHERE share_id = NEW.share_id AND id <= (
                SELECT id FROM share_content_changes WHERE share_id = NEW.share_id
                ORDER BY id DESC LIMIT 1 OFFSET 1000
            );
        END""")
    db.execute("""CREATE TRIGGER share_content_added AFTER INSERT ON folder_share_videos
        BEGIN
            INSERT INTO share_content_changes(share_id, video_id, title, action)
            VALUES (NEW.share_id, NEW.video_id, NEW.shared_title, 'added');
        END""")
    db.execute("""CREATE TRIGGER share_content_removed BEFORE DELETE ON folder_share_videos
        BEGIN
            INSERT INTO share_content_changes(share_id, video_id, title, action)
            SELECT OLD.share_id, OLD.video_id, OLD.shared_title, 'removed'
            WHERE EXISTS (SELECT 1 FROM video_shares WHERE id = OLD.share_id);
        END""")


def _transcription_retries(db, owner):
    _add_columns(db, "admin_settings", {
        "transcription_retry_count": "INTEGER NOT NULL DEFAULT 3 CHECK(transcription_retry_count BETWEEN 0 AND 10)",
        "transcription_retry_delay_seconds": "INTEGER NOT NULL DEFAULT 30 CHECK(transcription_retry_delay_seconds BETWEEN 1 AND 3600)",
    })


def _segment_speakers(db, owner):
    """Diarized speaker labels, kept apart from the editable cue text."""
    _add_columns(db, "transcript_segments", {
        "speaker": "TEXT NOT NULL DEFAULT ''",
    })
    _add_columns(db, "transcript_version_segments", {
        "speaker": "TEXT NOT NULL DEFAULT ''",
    })


def _membership_and_history(db, owner):
    """Product membership, registration policy, viewer progress and downgrade-safe jobs."""
    _add_columns(db, "admin_users", {
        "membership_role": "TEXT NOT NULL DEFAULT 'user' CHECK(membership_role IN ('admin', 'user', 'guest'))",
        "guest_quota_mode": "TEXT NOT NULL DEFAULT 'inherit' CHECK(guest_quota_mode IN ('inherit', 'limited', 'unlimited'))",
        "guest_monthly_limit": "INTEGER CHECK(guest_monthly_limit IS NULL OR guest_monthly_limit >= 0)",
    })
    _add_columns(db, "processing_jobs", {
        "membership_cancel_on_requeue": "INTEGER NOT NULL DEFAULT 0 CHECK(membership_cancel_on_requeue IN (0, 1))",
    })
    db.execute("""CREATE TABLE IF NOT EXISTS membership_settings (
        id INTEGER PRIMARY KEY CHECK(id = 1),
        registration_open INTEGER NOT NULL DEFAULT 1 CHECK(registration_open IN (0, 1)),
        guest_monthly_limit INTEGER CHECK(guest_monthly_limit IS NULL OR guest_monthly_limit >= 0),
        updated_at TEXT NOT NULL DEFAULT ''
    )""")
    db.execute("INSERT OR IGNORE INTO membership_settings(id, registration_open, guest_monthly_limit, updated_at) VALUES (1, 1, 10, ?)", (_now(),))
    db.execute("""CREATE TABLE IF NOT EXISTS shared_video_history (
        viewer_email TEXT NOT NULL,
        share_id TEXT NOT NULL,
        video_id TEXT NOT NULL,
        position_ms INTEGER NOT NULL DEFAULT 0 CHECK(position_ms >= 0),
        updated_at TEXT NOT NULL,
        PRIMARY KEY(viewer_email, share_id, video_id)
    )""")
    db.execute("CREATE INDEX IF NOT EXISTS idx_shared_video_history_viewer ON shared_video_history(viewer_email, updated_at DESC)")


def _playlist_import_previews(db, owner):
    """Persist owner-scoped playlist snapshots and their one-time outcomes."""
    db.execute("""CREATE TABLE IF NOT EXISTS playlist_import_previews (
        id TEXT PRIMARY KEY,
        owner TEXT NOT NULL,
        source_url TEXT NOT NULL,
        folder_id TEXT,
        playlist_title TEXT NOT NULL,
        entries_json TEXT NOT NULL,
        skipped_entries_json TEXT NOT NULL DEFAULT '[]',
        skipped_count INTEGER NOT NULL DEFAULT 0,
        total_count INTEGER,
        truncated INTEGER NOT NULL DEFAULT 0 CHECK(truncated IN (0, 1)),
        language_selection_json TEXT,
        corrections_json TEXT NOT NULL,
        created_at TEXT NOT NULL,
        expires_at TEXT NOT NULL,
        state TEXT NOT NULL DEFAULT 'active'
            CHECK(state IN ('active', 'consumed', 'cancelled', 'expired')),
        selected_ids_json TEXT,
        outcome_json TEXT
    )""")
    db.execute(
        "CREATE INDEX IF NOT EXISTS idx_playlist_import_previews_owner_expiry "
        "ON playlist_import_previews(owner, expires_at)"
    )


def _share_ai_policy(db, owner):
    """Share-scoped Ask AI stays off and carries no anonymous allowance until the owner sets one."""
    _add_columns(db, "video_shares", {
        "allow_ai": "INTEGER NOT NULL DEFAULT 0 CHECK(allow_ai IN (0, 1))",
        "ai_anonymous_limit": "INTEGER CHECK(ai_anonymous_limit IS NULL OR (ai_anonymous_limit >= 0 AND ai_anonymous_limit <= 1000000))",
        "ai_anonymous_used": "INTEGER NOT NULL DEFAULT 0 CHECK(ai_anonymous_used >= 0)",
        "ai_revision": "INTEGER NOT NULL DEFAULT 0 CHECK(ai_revision >= 0)",
    })
    db.execute("""CREATE TABLE IF NOT EXISTS share_ai_requests (
        share_id TEXT NOT NULL,
        request_hash TEXT NOT NULL,
        scope TEXT NOT NULL CHECK(scope IN ('anonymous', 'personal')),
        owner TEXT NOT NULL,
        month TEXT NOT NULL,
        usage_id TEXT NOT NULL,
        created_at TEXT NOT NULL,
        cancelled INTEGER NOT NULL DEFAULT 0 CHECK(cancelled IN (0, 1)),
        PRIMARY KEY(share_id, request_hash)
    )""")
    db.execute("CREATE INDEX IF NOT EXISTS idx_share_ai_requests_owner_month ON share_ai_requests(owner, month)")
    db.execute("CREATE INDEX IF NOT EXISTS idx_share_ai_requests_share_scope ON share_ai_requests(share_id, scope)")


def _google_share_settings(db, owner):
    _add_columns(db, "video_shares", {
        "settings_revision": "INTEGER NOT NULL DEFAULT 0 CHECK(settings_revision >= 0)",
    })
    # Old emailed-code grants must not bypass the new Google-only verification.
    db.execute("UPDATE share_views SET expires_at = 0 WHERE share_id IN "
               "(SELECT id FROM video_shares WHERE allowed_emails_json != '[]')")
    db.execute("DELETE FROM share_challenges")


def _share_viewer_chat(db, owner):
    """Signed-in viewers' private Ask AI memory, scoped to one share and video."""
    db.execute(
        """
        CREATE TABLE IF NOT EXISTS share_chat_messages (
            id TEXT PRIMARY KEY,
            share_id TEXT NOT NULL REFERENCES video_shares(id) ON DELETE CASCADE,
            video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
            viewer_key TEXT NOT NULL,
            request_hash TEXT NOT NULL DEFAULT '',
            role TEXT NOT NULL CHECK(role IN ('user', 'assistant')),
            content TEXT NOT NULL,
            sources_json TEXT NOT NULL DEFAULT '[]',
            web_sources_json TEXT NOT NULL DEFAULT '[]',
            context_json TEXT NOT NULL DEFAULT '{}',
            metadata_json TEXT NOT NULL DEFAULT '{}',
            created_at TEXT NOT NULL
        )
        """
    )
    db.execute(
        "CREATE INDEX IF NOT EXISTS idx_share_chat_scope "
        "ON share_chat_messages(share_id, video_id, viewer_key, created_at)"
    )
    db.execute(
        "CREATE UNIQUE INDEX IF NOT EXISTS idx_share_chat_request "
        "ON share_chat_messages(share_id, video_id, viewer_key, request_hash, role) "
        "WHERE request_hash != ''"
    )


def _video_chapters(db, owner):
    db.execute("""
        CREATE TABLE video_chapter_revisions (
            video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
            revision INTEGER NOT NULL CHECK(revision > 0),
            source_revision INTEGER NOT NULL,
            source_version TEXT NOT NULL,
            source_hash TEXT NOT NULL,
            duration_ms INTEGER NOT NULL CHECK(duration_ms > 0),
            chapters_json TEXT NOT NULL,
            manually_edited INTEGER NOT NULL DEFAULT 0 CHECK(manually_edited IN (0, 1)),
            model TEXT NOT NULL DEFAULT '',
            updated_at TEXT NOT NULL,
            generation_job_id TEXT UNIQUE,
            PRIMARY KEY(video_id, revision)
        )
    """)
    _add_columns(db, "video_shares", {
        "allow_chapters": "INTEGER NOT NULL DEFAULT 0 CHECK(allow_chapters IN (0, 1))",
    })


def _backup_size_limit(db, owner):
    if not db.execute("SELECT 1 FROM sqlite_master WHERE type='table' AND name='admin_backup_settings'").fetchone():
        return
    row = db.execute("SELECT payload FROM admin_backup_settings WHERE id=1").fetchone()
    if row is None:
        return
    settings = json.loads(row[0])
    if settings.get("max_archive_bytes") == 2 * 1024**3:
        settings["max_archive_bytes"] = 100 * 1024**3
        db.execute("UPDATE admin_backup_settings SET payload=? WHERE id=1", (json.dumps(settings),))


def _activity_records(db, owner):
    from . import activity
    activity.install_schema(db)
    _add_columns(db, "ai_usage", {
        "activity_actor": "TEXT NOT NULL DEFAULT ''",
        "activity_share_id": "TEXT NOT NULL DEFAULT ''",
        "activity_viewer_type": "TEXT NOT NULL DEFAULT 'account' CHECK(activity_viewer_type IN ('account', 'anonymous', 'unknown'))",
    })
    db.execute("CREATE INDEX IF NOT EXISTS idx_share_ai_requests_usage ON share_ai_requests(usage_id)")
    db.execute("UPDATE ai_usage SET activity_actor = owner")
    # Legacy share billing identifies the content owner, not the person who asked.
    db.execute("UPDATE ai_usage SET activity_actor = '', activity_viewer_type = 'unknown' "
               "WHERE operation = '分享連結提問'")
    db.execute("UPDATE ai_usage SET activity_actor = '', "
               "activity_share_id = (SELECT share_id FROM share_ai_requests r WHERE r.usage_id = ai_usage.id LIMIT 1), "
               "activity_viewer_type = CASE WHEN "
               "(SELECT scope FROM share_ai_requests r WHERE r.usage_id = ai_usage.id LIMIT 1) = 'anonymous' "
               "THEN 'anonymous' ELSE 'unknown' END "
               "WHERE EXISTS (SELECT 1 FROM share_ai_requests r WHERE r.usage_id = ai_usage.id)")


def _independent_ai_activity(db, owner):
    from . import activity
    activity.install_ai_schema(db)


def _web_search_settings(db, owner):
    db.execute(
        """
        CREATE TABLE IF NOT EXISTS web_search_settings (
            id INTEGER PRIMARY KEY CHECK (id = 1),
            provider TEXT NOT NULL DEFAULT '',
            fallback_enabled INTEGER NOT NULL DEFAULT 1,
            serpkite_ciphertext TEXT NOT NULL DEFAULT '',
            serpkite_fingerprint TEXT NOT NULL DEFAULT '',
            exa_ciphertext TEXT NOT NULL DEFAULT '',
            exa_fingerprint TEXT NOT NULL DEFAULT '',
            updated_at TEXT NOT NULL
        )
        """
    )
    db.execute(
        "INSERT OR IGNORE INTO web_search_settings(id, updated_at) VALUES (1, ?)",
        (_now(),),
    )


def _detailed_user_activity(db, owner):
    from . import activity
    activity.install_history_schema(db)


MIGRATIONS = (
    (1, "baseline", _baseline),
    (2, "owner_and_versioning", _owner_and_versioning),
    (3, "library_metadata", _library_metadata),
    (4, "account_lexicon", _account_lexicon),
    (5, "language_selection", _language_selection),
    (6, "reading_provenance", _reading_provenance),
    (7, "chat_messages", _chat_messages),
    (8, "session_revocation", _session_revocation),
    (9, "chat_generations", _chat_generations),
    (10, "correction_lexicon", _correction_lexicon),
    (11, "caption_alignment", _caption_alignment),
    (12, "subtitle_layouts", _subtitle_layouts),
    (13, "administration", _administration),
    (14, "operations", _operations),
    (15, "ai_service_protocol", _ai_service_protocol),
    (16, "independent_translation_cues", _independent_translation_cues),
    (17, "translation_previews", _translation_previews),
    (18, "ask_message_metadata", _ask_message_metadata),
    (19, "usage_video_index", _usage_video_index),
    (20, "video_title_translation", _video_title_translation),
    (21, "pricing_catalog", _pricing_catalog),
    (22, "job_execution_start", _job_execution_start),
    (23, "video_sharing", _video_sharing),
    (24, "folder_library", _folder_library),
    (25, "library_move_undo", _library_move_undo),
    (26, "share_content_changes", _share_content_changes),
    (27, "login_rate_limit", _login_rate_limit),
    (28, "api_rate_limits", _api_rate_limits),
    (29, "user_sessions", _user_sessions),
    (30, "login_activity", _login_activity),
    (31, "transcription_retries", _transcription_retries),
    (32, "segment_speakers", _segment_speakers),
    (33, "membership_and_shared_video_history", _membership_and_history),
    (34, "playlist_import_previews", _playlist_import_previews),
    (35, "share_ai_policy_and_requests", _share_ai_policy),
    (36, "google_share_access_and_settings", _google_share_settings),
    (37, "share_viewer_chat_memory", _share_viewer_chat),
    (38, "video_chapters", _video_chapters),
    (39, "backup_size_limit", _backup_size_limit),
    (40, "administrator_activity", _activity_records),
    (41, "independent_ai_activity_retention", _independent_ai_activity),
    (42, "web_search_providers", _web_search_settings),
    (43, "detailed_user_activity", _detailed_user_activity),
)
LATEST_VERSION = MIGRATIONS[-1][0]


def current_version(db):
    exists = db.execute(
        "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'"
    ).fetchone()
    if exists is None:
        return 0
    return db.execute("SELECT COALESCE(MAX(version), 0) FROM schema_migrations").fetchone()[0]


def _has_user_tables(db):
    return db.execute(
        "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' LIMIT 1"
    ).fetchone() is not None


def _backup(connection, backup_dir, version):
    backup_dir = Path(backup_dir)
    stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%S%fZ")
    target = backup_dir / f"vidora-v{version}-{stamp}.sqlite3"
    try:
        if backup_dir.is_symlink():
            raise ValueError("Migration backup directory must not be a symlink")
        backup_dir.mkdir(parents=True, exist_ok=True, mode=0o700)
        destination = database.connect(target)
        try:
            connection.backup(destination)
        finally:
            destination.close()
    except Exception as error:
        target.unlink(missing_ok=True)
        raise MigrationError(f"升級前備份資料庫失敗，已停止升級：{error}") from error
    return target


def upgrade(connection, backup_dir, owner):
    """依序套用尚未執行的 migration，回傳本次套用的版本號。"""
    current = current_version(connection)
    if current > LATEST_VERSION:
        raise MigrationError(
            f"資料庫版本 v{current} 比程式支援的 v{LATEST_VERSION} 新，請先升級 Vidora。"
        )
    if current == LATEST_VERSION:
        return []
    backup = _backup(connection, backup_dir, current) if _has_user_tables(connection) else None
    applied = []
    for version, name, step in MIGRATIONS:
        if version <= current:
            continue
        connection.execute("BEGIN IMMEDIATE")
        try:
            connection.execute(
                "CREATE TABLE IF NOT EXISTS schema_migrations ("
                "version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)"
            )
            if current_version(connection) >= version:
                connection.execute("ROLLBACK")
                continue
            step(connection, owner)
            connection.execute(
                "INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, ?)",
                (version, name, _now()),
            )
            connection.execute("COMMIT")
        except Exception as error:
            if connection.in_transaction:
                connection.execute("ROLLBACK")
            hint = f" 升級前備份：{backup}" if backup else ""
            raise MigrationError(f"資料庫升級到 v{version}（{name}）失敗：{error}。{hint}") from error
        applied.append(version)
    return applied
