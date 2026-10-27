import json
import os
import shutil
from vidora import database
from vidora.database import sqlite3
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from vidora import captions, migrations, store

LEGACY_SCHEMA = """
CREATE TABLE folders (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    archived INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);
CREATE TABLE videos (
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
CREATE TABLE transcript_segments (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL,
    start_ms INTEGER NOT NULL,
    end_ms INTEGER NOT NULL,
    source_text TEXT NOT NULL,
    translated_text TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_segments_video_time ON transcript_segments(video_id, start_ms);
CREATE TABLE reading_assets (
    video_id TEXT NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    body TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY(video_id, kind)
);
CREATE TABLE processing_jobs (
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
CREATE INDEX idx_processing_jobs_video_created ON processing_jobs(video_id, created_at DESC);
"""

STAMP = "2026-01-01T00:00:00+00:00"


class MigrationTestCase(unittest.TestCase):
    """Points the store at an empty temp directory without initializing it."""

    def setUp(self):
        self.data_dir = Path(tempfile.mkdtemp(prefix="vidora-migration-")).resolve()
        self.addCleanup(shutil.rmtree, self.data_dir, ignore_errors=True)
        self.db_path = self.data_dir / "vidora.sqlite3"
        patcher = mock.patch.multiple(store, DATA_DIR=self.data_dir, DB_PATH=self.db_path)
        patcher.start()
        self.addCleanup(patcher.stop)
        env = mock.patch.dict(os.environ)
        env.start()
        self.addCleanup(env.stop)
        os.environ.pop("VIDORA_MIGRATION_OWNER", None)

    def backups(self):
        return sorted(path.name for path in (self.data_dir / "backups").glob("*.sqlite3"))

    def query(self, sql, params=()):
        connection = database.connect(self.db_path)
        connection.row_factory = sqlite3.Row
        try:
            return [dict(row) for row in connection.execute(sql, params).fetchall()]
        finally:
            connection.close()

    def build_legacy(self, with_columns=True):
        connection = database.connect(self.db_path)
        try:
            schema = LEGACY_SCHEMA
            if not with_columns:
                schema = schema.replace(
                    ",\n    folder_id TEXT REFERENCES folders(id),\n    favorite INTEGER NOT NULL DEFAULT 0,"
                    "\n    last_played_ms INTEGER NOT NULL DEFAULT 0,\n    source_url TEXT",
                    "",
                ).replace("    media_size_bytes INTEGER NOT NULL DEFAULT 0,\n", "")
            connection.executescript(schema)
            connection.commit()
        finally:
            connection.close()

    def seed_legacy(self):
        self.build_legacy()
        connection = database.connect(self.db_path)
        try:
            connection.execute("INSERT INTO folders(id, name, created_at) VALUES ('f1', '課程', ?)", (STAMP,))
            connection.execute(
                "INSERT INTO videos(id, title, filename, media_key, media_type, settings_json, created_at, folder_id) "
                "VALUES ('v1', '有媒體', 'a.mp4', 'v1/a.mp4', 'video/mp4', '{}', ?, 'f1')",
                (STAMP,),
            )
            connection.execute(
                "INSERT INTO videos(id, title, settings_json, created_at, folder_id) "
                "VALUES ('v2', '無媒體', '{}', ?, 'f1')",
                (STAMP,),
            )
            connection.executemany(
                "INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text, translated_text) "
                "VALUES ('v1', ?, ?, ?, ?, ?)",
                [(0, 0, 1000, "hello", "你好"), (1, 1000, 2000, "world", "世界")],
            )
            connection.execute(
                "INSERT INTO reading_assets(video_id, kind, body, updated_at) VALUES ('v1', 'summary', '摘要', ?)",
                (STAMP,),
            )
            connection.executemany(
                "INSERT INTO processing_jobs(id, video_id, status, step, created_at, updated_at) "
                "VALUES (?, 'v1', ?, '處理中', ?, ?)",
                [("j-done", "completed", STAMP, STAMP), ("j-run", "running", STAMP, STAMP)],
            )
            connection.commit()
        finally:
            connection.close()


class FreshDatabaseTests(MigrationTestCase):
    def test_initialize_reaches_latest_version(self):
        store.initialize()
        connection = database.connect(self.db_path)
        try:
            self.assertEqual(migrations.current_version(connection), migrations.LATEST_VERSION)
        finally:
            connection.close()

    def test_fresh_database_is_not_backed_up(self):
        store.initialize()
        self.assertEqual(self.backups(), [])

    def test_initialize_is_idempotent(self):
        store.initialize()
        folder = store.create_folder("保留")
        store.initialize()
        self.assertEqual([item["id"] for item in store.list_folders()], [folder["id"]])
        self.assertEqual(self.backups(), [])

    def test_upgrade_reports_applied_versions(self):
        connection = database.connect(self.db_path, isolation_level=None)
        try:
            applied = migrations.upgrade(connection, self.data_dir / "backups", "local")
            again = migrations.upgrade(connection, self.data_dir / "backups", "local")
        finally:
            connection.close()
        self.assertEqual(applied, [version for version, _, _ in migrations.MIGRATIONS])
        self.assertEqual(again, [])

    def test_database_from_newer_code_is_rejected(self):
        store.initialize()
        connection = database.connect(self.db_path, isolation_level=None)
        try:
            connection.execute(
                "INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, 'future', ?)",
                (migrations.LATEST_VERSION + 1, STAMP),
            )
            with self.assertRaises(migrations.MigrationError):
                migrations.upgrade(connection, self.data_dir / "backups", "local")
        finally:
            connection.close()


class LegacyUpgradeTests(MigrationTestCase):
    def test_upgrade_preserves_existing_data(self):
        self.seed_legacy()
        store.initialize()
        self.assertEqual([row["name"] for row in store.list_folders()], ["課程"])
        self.assertEqual({row["id"] for row in store.list_videos()}, {"v1", "v2"})
        self.assertEqual(
            [(row["source_text"], row["translated_text"]) for row in store.list_segments("v1")],
            [("hello", "你好"), ("world", "世界")],
        )
        self.assertEqual(store.get_reading_assets("v1")["summary"]["body"], "摘要")

    def test_legacy_database_is_backed_up_before_upgrade(self):
        self.seed_legacy()
        store.initialize()
        names = self.backups()
        self.assertEqual(len(names), 1)
        self.assertTrue(names[0].startswith("vidora-v0-"))
        backup = database.connect(self.data_dir / "backups" / names[0])
        try:
            tables = {row[0] for row in backup.execute("SELECT name FROM sqlite_master WHERE type = 'table'")}
            count = backup.execute("SELECT COUNT(*) FROM transcript_segments").fetchone()[0]
        finally:
            backup.close()
        self.assertNotIn("schema_migrations", tables)
        self.assertEqual(count, 2)

    def test_legacy_rows_get_default_owner(self):
        self.seed_legacy()
        store.initialize()
        self.assertEqual({row["owner"] for row in self.query("SELECT owner FROM videos")}, {"local"})
        self.assertEqual({row["owner"] for row in self.query("SELECT owner FROM folders")}, {"local"})
        self.assertEqual({row["owner"] for row in self.query("SELECT owner FROM processing_jobs")}, {"local"})

    def test_existing_videos_start_without_a_title_translation(self):
        self.seed_legacy()
        store.initialize()
        self.assertEqual({row["translated_title"] for row in store.list_videos()}, {""})
        video = store.list_videos()[0]
        self.assertEqual(
            store.update_video(video["id"], {"translated_title": "舊片譯名"})["translated_title"],
            "舊片譯名",
        )

    def test_legacy_rows_use_migration_owner_from_environment(self):
        self.seed_legacy()
        with mock.patch.dict(os.environ, {"VIDORA_MIGRATION_OWNER": "  Owner@Example.com "}):
            store.initialize()
        self.assertEqual({row["owner"] for row in self.query("SELECT owner FROM videos")}, {"owner@example.com"})
        self.assertEqual({row["owner"] for row in self.query("SELECT owner FROM media_assets")}, {"owner@example.com"})
        self.assertEqual(
            {row["owner"] for row in self.query("SELECT owner FROM transcript_versions")}, {"owner@example.com"}
        )

    def test_existing_media_becomes_source_asset(self):
        self.seed_legacy()
        store.initialize()
        assets = self.query("SELECT video_id, storage_key, purpose, source_version, mime_type FROM media_assets")
        self.assertEqual(
            assets,
            [
                {
                    "video_id": "v1",
                    "storage_key": "v1/a.mp4",
                    "purpose": "source",
                    "source_version": 1,
                    "mime_type": "video/mp4",
                }
            ],
        )
        video = self.query("SELECT current_source_version, current_subtitle_revision FROM videos WHERE id = 'v1'")[0]
        self.assertEqual(video["current_source_version"], 1)

    def test_existing_subtitles_become_legacy_version(self):
        self.seed_legacy()
        store.initialize()
        versions = store.list_transcript_versions("v1")
        self.assertEqual(len(versions), 1)
        self.assertEqual(versions[0]["kind"], "legacy")
        self.assertEqual(versions[0]["revision"], 1)
        self.assertEqual(versions[0]["segment_count"], 2)
        detail = store.get_transcript_version("v1", versions[0]["id"])
        self.assertEqual([item["source_text"] for item in detail["segments"]], ["hello", "world"])
        self.assertEqual(self.query("SELECT current_subtitle_revision AS r FROM videos WHERE id = 'v1'")[0]["r"], 1)
        self.assertEqual(store.list_transcript_versions("v2"), [])

    def test_interrupted_jobs_are_failed_and_history_kept(self):
        self.seed_legacy()
        store.initialize()
        statuses = {row["id"]: row["status"] for row in self.query("SELECT id, status FROM processing_jobs")}
        self.assertEqual(statuses, {"j-done": "completed", "j-run": "failed"})

    def test_first_change_after_upgrade_does_not_duplicate_legacy_snapshot(self):
        self.seed_legacy()
        store.initialize()
        store.replace_segments("v1", [{"start_ms": 0, "end_ms": 500, "source_text": "new"}])
        versions = store.list_transcript_versions("v1")
        self.assertEqual([item["kind"] for item in versions], ["legacy"])
        store.replace_segments("v1", [{"start_ms": 0, "end_ms": 500, "source_text": "newer"}])
        self.assertEqual([item["kind"] for item in store.list_transcript_versions("v1")], ["archived", "legacy"])

    def test_old_schema_without_video_columns_is_repaired(self):
        self.build_legacy(with_columns=False)
        connection = database.connect(self.db_path)
        try:
            connection.execute(
                "INSERT INTO videos(id, title, settings_json, created_at) VALUES ('v1', '舊影片', '{}', ?)", (STAMP,)
            )
            connection.commit()
        finally:
            connection.close()
        store.initialize()
        video = store.get_video("v1")
        self.assertEqual(video["media_size_bytes"], 0)
        self.assertIsNotNone(video["folder_id"])
        self.assertEqual(store.get_folder(video["folder_id"])["name"], "未分類")

    def test_failed_migration_rolls_back(self):
        self.seed_legacy()

        def broken(db, owner):
            db.execute("CREATE TABLE half_done(id INTEGER)")
            raise RuntimeError("boom")

        real_latest = migrations.LATEST_VERSION
        patched = migrations.MIGRATIONS + ((99, "broken", broken),)
        connection = database.connect(self.db_path, isolation_level=None)
        try:
            with mock.patch.object(migrations, "MIGRATIONS", patched), mock.patch.object(
                migrations, "LATEST_VERSION", 99
            ):
                with self.assertRaises(migrations.MigrationError):
                    migrations.upgrade(connection, self.data_dir / "backups", "local")
            tables = {row[0] for row in connection.execute("SELECT name FROM sqlite_master WHERE type = 'table'")}
            version = migrations.current_version(connection)
        finally:
            connection.close()
        self.assertNotIn("half_done", tables)
        self.assertEqual(version, real_latest)


class JobExecutionStartUpgradeTests(MigrationTestCase):
    """Older jobs gain a start timestamp so the UI can show an MM:SS run time."""

    def test_upgrade_adds_the_started_at_column_without_inventing_start_times(self):
        self.seed_legacy()
        self.assertNotIn(
            "started_at",
            {row["name"] for row in self.query("SELECT name FROM pragma_table_info('processing_jobs')")},
        )

        store.initialize()

        columns = {row["name"] for row in self.query("SELECT name FROM pragma_table_info('processing_jobs')")}
        self.assertIn("started_at", columns)
        self.assertIsNone(
            self.query("SELECT started_at FROM processing_jobs WHERE id = 'j-run'")[0]["started_at"],
        )


class VersionThirtyTwoMembershipUpgradeTests(MigrationTestCase):
    """The first membership migration is lossless and safe to initialize repeatedly."""

    def upgrade_to(self, version):
        connection = database.connect(self.db_path, isolation_level=None)
        try:
            connection.row_factory = sqlite3.Row
            connection.execute(
                "CREATE TABLE IF NOT EXISTS schema_migrations ("
                "version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)"
            )
            for number, name, step in migrations.MIGRATIONS:
                if number > version:
                    break
                connection.execute("BEGIN IMMEDIATE")
                step(connection, "local")
                connection.execute(
                    "INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, ?)",
                    (number, name, STAMP),
                )
                connection.execute("COMMIT")
        finally:
            connection.close()

    def test_v32_upgrade_preserves_members_data_and_is_idempotent(self):
        self.seed_legacy()
        self.upgrade_to(32)
        connection = database.connect(self.db_path)
        try:
            connection.executemany(
                "INSERT INTO admin_users(email, display_name, enabled, source, monthly_limit, created_at, updated_at) "
                "VALUES (?, '', ?, 'database', 8, ?, ?)",
                [("member@example.com", 1, STAMP, STAMP), ("disabled@example.com", 0, STAMP, STAMP)],
            )
            connection.execute(
                "UPDATE videos SET owner = 'member@example.com', last_played_ms = 12345 WHERE id = 'v1'"
            )
            connection.execute(
                "UPDATE processing_jobs SET owner = 'member@example.com' WHERE video_id = 'v1'"
            )
            connection.execute("UPDATE transcript_segments SET speaker = 'speaker-1' WHERE video_id = 'v1'")
            connection.commit()
        finally:
            connection.close()

        pre_v33 = {
            "video": self.query("SELECT owner, last_played_ms FROM videos WHERE id = 'v1'"),
            "jobs": self.query("SELECT id, owner, status FROM processing_jobs WHERE video_id = 'v1' ORDER BY id"),
            "speakers": self.query("SELECT speaker FROM transcript_segments WHERE video_id = 'v1' ORDER BY ordinal"),
        }
        store.initialize()
        self.assertEqual(
            self.query("SELECT email, enabled, membership_role, monthly_limit FROM admin_users ORDER BY email"),
            [
                {"email": "disabled@example.com", "enabled": 0, "membership_role": "user", "monthly_limit": 8},
                {"email": "member@example.com", "enabled": 1, "membership_role": "user", "monthly_limit": 8},
            ],
        )
        after_v33 = {
            "video": self.query("SELECT owner, last_played_ms FROM videos WHERE id = 'v1'"),
            "jobs": self.query("SELECT id, owner, status FROM processing_jobs WHERE video_id = 'v1' ORDER BY id"),
            "speakers": self.query("SELECT speaker FROM transcript_segments WHERE video_id = 'v1' ORDER BY ordinal"),
        }
        self.assertEqual(after_v33, pre_v33)
        self.assertEqual(
            [row["membership_cancel_on_requeue"] for row in self.query(
                "SELECT membership_cancel_on_requeue FROM processing_jobs WHERE video_id = 'v1' ORDER BY id"
            )],
            [0] * len(pre_v33["jobs"]),
        )

        store.initialize()
        self.assertEqual({
            "video": self.query("SELECT owner, last_played_ms FROM videos WHERE id = 'v1'"),
            "jobs": self.query("SELECT id, owner, status FROM processing_jobs WHERE video_id = 'v1' ORDER BY id"),
            "speakers": self.query("SELECT speaker FROM transcript_segments WHERE video_id = 'v1' ORDER BY ordinal"),
        }, after_v33)
        self.assertEqual(self.query("SELECT MAX(version) AS version FROM schema_migrations")[0]["version"], migrations.LATEST_VERSION)
        self.assertEqual(self.query("SELECT COUNT(*) AS count FROM membership_settings")[0]["count"], 1)
        self.assertEqual(self.query("SELECT COUNT(*) AS count FROM shared_video_history")[0]["count"], 0)


class VersionThirtyThreePlaylistUpgradeTests(MigrationTestCase):
    upgrade_to = VersionThirtyTwoMembershipUpgradeTests.upgrade_to

    def test_v33_to_v34_is_lossless_encrypted_and_repeatable(self):
        self.seed_legacy()
        self.upgrade_to(33)
        before = {
            table: self.query(f"SELECT * FROM {table}")
            for table in ("videos", "folders", "processing_jobs", "transcript_segments", "membership_settings")
        }
        store.initialize()
        self.assertEqual(self.query("SELECT MAX(version) AS version FROM schema_migrations"), [{"version": migrations.LATEST_VERSION}])
        columns = {row["name"] for row in self.query("PRAGMA table_info(playlist_import_previews)")}
        self.assertTrue({"owner", "entries_json", "skipped_entries_json", "expires_at", "state",
                         "selected_ids_json", "outcome_json", "truncated"}.issubset(columns))
        preview = store.create_playlist_import_preview(
            "local", "https://youtube.com/playlist?list=PL123", {
                "title": "預覽保存", "entries": [{"id": "abcdefghijk", "title": "第一課"}],
            },
        )
        store.initialize()
        for table, rows in before.items():
            self.assertEqual(self.query(f"SELECT * FROM {table}"), rows)
        self.assertEqual(self.query("SELECT id, state FROM playlist_import_previews"),
                         [{"id": preview["preview_id"], "state": "active"}])
        self.assertEqual(self.query("PRAGMA foreign_key_check"), [])
        self.assertNotEqual(self.db_path.read_bytes()[:16], b"SQLite format 3\x00")


class VersionThirtyFourShareAIUpgradeTests(MigrationTestCase):
    upgrade_to = VersionThirtyThreePlaylistUpgradeTests.upgrade_to

    def test_v34_to_v35_adds_ask_ai_policy_with_defaults_without_touching_existing_links(self):
        self.seed_legacy()
        self.upgrade_to(34)
        connection = database.connect(self.db_path)
        try:
            connection.execute(
                "INSERT INTO video_shares(id, video_id, owner, token_hash, source_version, label, view_count, "
                "created_at) VALUES ('s1', 'v1', 'local', ?, 1, '既有分享', 3, ?)",
                ("a" * 64, STAMP),
            )
            connection.commit()
        finally:
            connection.close()
        before = {
            table: self.query(f"SELECT * FROM {table}")
            for table in ("videos", "folders", "processing_jobs", "transcript_segments")
        }
        shares_before = self.query(
            "SELECT id, video_id, owner, label, view_count, watermark_enabled, subtitles_enabled "
            "FROM video_shares"
        )

        store.initialize()

        self.assertEqual(self.query("SELECT MAX(version) AS version FROM schema_migrations"), [{"version": migrations.LATEST_VERSION}])
        columns = {row["name"] for row in self.query("PRAGMA table_info(video_shares)")}
        self.assertTrue({"allow_ai", "ai_anonymous_limit", "ai_anonymous_used", "ai_revision"}.issubset(columns))
        self.assertEqual(
            self.query("SELECT allow_ai, ai_anonymous_limit, ai_anonymous_used, ai_revision FROM video_shares"),
            [{"allow_ai": 0, "ai_anonymous_limit": None, "ai_anonymous_used": 0, "ai_revision": 0}],
        )
        self.assertEqual(
            self.query("SELECT id, video_id, owner, label, view_count, watermark_enabled, subtitles_enabled "
                       "FROM video_shares"),
            shares_before,
        )
        tables = {row["name"] for row in self.query("SELECT name FROM sqlite_master WHERE type = 'table'")}
        self.assertIn("share_ai_requests", tables)
        indexes = {row["name"] for row in self.query("SELECT name FROM sqlite_master WHERE type = 'index'")}
        self.assertTrue({"idx_share_ai_requests_owner_month", "idx_share_ai_requests_share_scope"}.issubset(indexes))
        self.assertEqual(self.query("SELECT COUNT(*) AS count FROM share_ai_requests"), [{"count": 0}])

        store.initialize()
        for table, rows in before.items():
            self.assertEqual(self.query(f"SELECT * FROM {table}"), rows)
        self.assertEqual(self.query("SELECT COUNT(*) AS count FROM share_ai_requests"), [{"count": 0}])
        self.assertEqual(self.query("PRAGMA foreign_key_check"), [])
        self.assertNotEqual(self.db_path.read_bytes()[:16], b"SQLite format 3\x00")


class VersionTwoUpgradeTests(MigrationTestCase):
    """A database that was already upgraded to v2 gains the library columns."""

    def upgrade_to(self, version):
        connection = database.connect(self.db_path, isolation_level=None)
        try:
            connection.row_factory = sqlite3.Row
            connection.execute(
                "CREATE TABLE IF NOT EXISTS schema_migrations ("
                "version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)"
            )
            for number, name, step in migrations.MIGRATIONS:
                if number > version:
                    break
                connection.execute("BEGIN IMMEDIATE")
                step(connection, "local")
                connection.execute(
                    "INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, ?)",
                    (number, name, STAMP),
                )
                connection.execute("COMMIT")
        finally:
            connection.close()

    def test_upgrading_from_v2_adds_tags_and_folder_metadata(self):
        self.seed_legacy()
        self.upgrade_to(2)
        self.assertEqual(self.query("SELECT MAX(version) AS v FROM schema_migrations")[0]["v"], 2)
        self.assertNotIn(
            "tags_json", {row["name"] for row in self.query("SELECT name FROM pragma_table_info('videos')")},
        )

        store.initialize()

        columns = {row["name"] for row in self.query("SELECT name FROM pragma_table_info('videos')")}
        self.assertIn("tags_json", columns)
        indexes = {row["name"] for row in self.query("SELECT name FROM sqlite_master WHERE type = 'index'")}
        self.assertIn("idx_videos_folder_created", indexes)
        self.assertEqual(
            self.query("SELECT MAX(version) AS v FROM schema_migrations")[0]["v"],
            migrations.LATEST_VERSION,
        )
        self.assertEqual(store.get_video("v1")["tags"], [])
        self.assertEqual(store.get_video("v1")["title"], "有媒體")
        self.assertEqual(store.get_video("v1")["media_key"], "v1/a.mp4")
        folders = {folder["id"]: folder for folder in store.list_folders()}
        self.assertTrue(folders["f1"]["updated_at"])
        self.assertIn("lexicon", {row["name"] for row in self.query("SELECT name FROM sqlite_master WHERE type = 'table'")})
        tables = {row["name"] for row in self.query("SELECT name FROM sqlite_master WHERE type = 'table'")}
        self.assertIn("lexicon", tables)
        # G05 adds the transcription correction rule book next to the glossary.
        self.assertIn("correction_lexicon", tables)
        self.assertIn("correction_lexicon_state", tables)
        self.assertEqual(store.get_correction_lexicon("alice@example.com")["entries"], [])
        backups = sorted((self.data_dir / "backups").glob("vidora-v2-*.sqlite3"))
        self.assertEqual(len(backups), 1, "each pre-upgrade version must be backed up")

    def test_a_legacy_caption_position_becomes_a_grid_alignment(self):
        """G07: 舊的 position 必須換算成 caption_alignment，不能被預設值蓋掉。"""
        self.seed_legacy()
        self.upgrade_to(10)
        with database.connect(self.db_path) as connection:
            connection.execute(
                "UPDATE videos SET settings_json = ? WHERE id = 'v1'",
                ('{"position": "top", "font_size": 30}',),
            )
            connection.execute(
                "UPDATE videos SET settings_json = ? WHERE id = 'v2'",
                ('{"position": "middle", "font_size": 30}',),
            )
            connection.commit()
        before = json.loads(self.query("SELECT settings_json FROM videos WHERE id = 'v1'")[0]["settings_json"])
        self.assertNotIn("caption_alignment", before, "v10 does not know about the grid yet")

        store.initialize()

        for video_id, position, alignment in (("v1", "top", 8), ("v2", "middle", 5)):
            video = store.get_video(video_id)
            self.assertEqual(video["settings"]["caption_alignment"], alignment, video_id)
            self.assertEqual(video["settings"]["position"], position, video_id)
            self.assertEqual(video["settings"]["font_size"], 30, "the rest of the style is kept")
            self.assertEqual(captions.ass_style(video["settings"])["Alignment"], alignment)
            # Saving an unrelated field must not rewrite the placement.
            store.update_settings(video_id, {"font_size": 32})
            after = store.get_video(video_id)["settings"]
            self.assertEqual(after["position"], position, "a later save must keep the placement")
            self.assertEqual(after["caption_alignment"], alignment)

    def test_the_new_columns_are_usable_after_the_upgrade(self):
        self.seed_legacy()
        self.upgrade_to(2)
        store.initialize()
        video = store.update_video("v1", {"tags": ["升級後", "標籤"]})
        self.assertEqual(video["tags"], ["升級後", "標籤"])
        self.assertEqual(
            [item["id"] for item in store.list_videos(tags=["標籤"])], ["v1"],
        )
        self.assertEqual(store.get_folder("f1")["video_count"], 2)

    def test_existing_ai_services_default_to_auto_protocol(self):
        """v15 加上 API 格式欄位：舊服務維持自動偵測，且不接受未知格式。"""
        self.seed_legacy()
        self.upgrade_to(14)
        columns = {row["name"] for row in self.query("SELECT name FROM pragma_table_info('ai_services')")}
        self.assertNotIn("protocol", columns)
        insert = (
            "INSERT INTO ai_services(id, name, kind, base_url, model, key_id, created_at, updated_at"
            "{extra}) VALUES (?, ?, 'chat', 'https://old.example/v1', 'm', 'k1', ?, ?{marks})"
        )
        with database.connect(self.db_path) as connection:
            connection.execute(insert.format(extra="", marks=""), ("svc-old", "舊服務", STAMP, STAMP))
            connection.commit()

        store.initialize()

        columns = {row["name"] for row in self.query("SELECT name FROM pragma_table_info('ai_services')")}
        self.assertIn("protocol", columns)
        self.assertEqual(
            self.query("SELECT protocol FROM ai_services WHERE id = 'svc-old'")[0]["protocol"], "auto",
        )
        with database.connect(self.db_path) as connection:
            connection.execute(
                insert.format(extra=", protocol", marks=", ?"),
                ("svc-new", "新服務", STAMP, STAMP, "openai_compatible"),
            )
            with self.assertRaises(sqlite3.IntegrityError):
                connection.execute(
                    insert.format(extra=", protocol", marks=", ?"),
                    ("svc-bad", "壞服務", STAMP, STAMP, "grpc"),
                )
        self.assertEqual(
            self.query("SELECT protocol FROM ai_services WHERE id = 'svc-new'")[0]["protocol"],
            "openai_compatible",
        )


if __name__ == "__main__":
    unittest.main()
