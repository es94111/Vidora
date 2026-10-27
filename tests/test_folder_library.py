import tempfile
import unittest
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from pathlib import Path
from unittest import mock

from vidora import migrations, store


OWNER = "alice@example.com"
OTHER = "bob@example.com"


class FolderLibraryTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix=".folder-library-tests-", dir=Path.cwd())
        self.addCleanup(directory.cleanup)
        self.data_dir = Path(directory.name)
        patcher = mock.patch.multiple(store, DATA_DIR=self.data_dir,
                                      DB_PATH=self.data_dir / "vidora.sqlite3")
        patcher.start()
        self.addCleanup(patcher.stop)
        store.initialize()
        self.folder = store.create_folder("First", owner=OWNER)["id"]
        self.target = store.create_folder("Target", owner=OWNER)["id"]
        self.foreign = store.create_folder("Foreign", owner=OTHER)["id"]

    def video(self, name, folder=None, owner=OWNER):
        return store.create_video(name, folder_id=folder or self.folder, owner=owner)["id"]

    def ids(self, folder=None):
        return [row["id"] for row in store.list_videos(folder_id=folder or self.folder, owner=OWNER)]

    def reorder(self, folder_id, video_ids, owner):
        return store.reorder_folder_videos(
            folder_id, video_ids, owner,
            expected_revision=store.get_folder(folder_id)["library_revision"],
        )

    def select(self, video_id):
        with store.connect() as db:
            db.execute("INSERT OR IGNORE INTO video_shares "
                       "(id, folder_id, owner, token_hash, source_version, created_at) "
                       "VALUES ('folder-share', ?, ?, 'hash', 1, 1)", (self.folder, OWNER))
            db.execute("INSERT INTO folder_share_videos(share_id, video_id, source_version) "
                       "VALUES ('folder-share', ?, 1)", (video_id,))

    def selected(self):
        with store.connect() as db:
            return [row[0] for row in db.execute("SELECT video_id FROM folder_share_videos")]

    def test_folder_order_is_independent_from_favorites_and_unscoped_sort(self):
        first, second, third = [self.video(name) for name in ("First", "Second", "Third")]
        store.update_video(second, {"favorite": True}, owner=OWNER)
        self.assertEqual(self.ids(), [first, second, third])
        self.assertEqual(store.list_videos(owner=OWNER)[0]["id"], second)
        result = self.reorder(self.folder, [third, first, second], OWNER)
        self.assertEqual([row["id"] for row in result], [third, first, second])
        fourth = self.video("Fourth")
        self.assertEqual(self.ids(), [third, first, second, fourth])

    def test_reorder_rejects_incomplete_duplicate_foreign_or_archived_scope_atomically(self):
        first, second = self.video("First"), self.video("Second")
        foreign = self.video("Foreign", self.foreign, OTHER)
        for ids in ([first], [first, first], [first, foreign], [second, "missing"], "bad", [None]):
            with self.assertRaises(ValueError):
                self.reorder(self.folder, ids, OWNER)
            self.assertEqual(self.ids(), [first, second])
        with self.assertRaises(ValueError):
            self.reorder(self.folder, [second, first], OTHER)
        store.update_folder(self.folder, {"archived": True}, owner=OWNER)
        with self.assertRaises(ValueError):
            self.reorder(self.folder, [second, first], OWNER)
        self.assertEqual(self.ids(), [first, second])
        self.assertEqual(self.reorder(self.target, [], OWNER), [])

    def test_move_is_all_or_nothing_and_preserves_same_folder_positions(self):
        first, second, third = [self.video(name) for name in ("First", "Second", "Third")]
        existing = self.video("Existing", self.target)
        foreign = self.video("Foreign", self.foreign, OTHER)
        revisions = {fid: store.get_folder(fid)["revision"] for fid in (self.folder, self.target)}
        for ids, target in (([first, foreign], self.target), ([first, "missing"], self.target),
                            ([first, first], self.target), ([], self.target),
                            ([first], self.foreign), ([first], "missing"),
                            ([""] , self.target), ([first] * 1001, self.target)):
            with self.assertRaises(ValueError):
                store.move_videos(ids, target, OWNER)
            self.assertEqual(self.ids(), [first, second, third])
        self.assertEqual({fid: store.get_folder(fid)["revision"] for fid in revisions}, revisions)
        result = store.move_videos([third, existing, first], self.target, OWNER)
        self.assertEqual([row["id"] for row in result], [third, existing, first])
        self.assertEqual(self.ids(self.target), [existing, third, first])
        self.assertEqual(self.ids(), [second])
        for fid in revisions:
            self.assertEqual(store.get_folder(fid)["revision"], revisions[fid] + 1)
        positions = [row["folder_position"] for row in store.list_videos(folder_id=self.target)]
        store.move_videos([first, third], self.target, OWNER)
        self.assertEqual([row["folder_position"] for row in store.list_videos(folder_id=self.target)], positions)
        store.update_folder(self.target, {"archived": True}, owner=OWNER)
        with self.assertRaises(ValueError):
            store.move_videos([second], self.target, OWNER)

    def test_membership_is_lost_on_move_out_and_back_but_not_noop(self):
        video = self.video("Selected")
        self.select(video)
        store.move_videos([video], self.folder, OWNER)
        store.update_video(video, {"folder_id": self.folder}, owner=OWNER)
        self.assertEqual(self.selected(), [video])
        store.move_videos([video], self.target, OWNER)
        store.move_videos([video], self.folder, OWNER)
        self.assertEqual(self.selected(), [])
        self.select(video)
        store.update_video(video, {"folder_id": self.target}, owner=OWNER)
        store.update_video(video, {"folder_id": self.folder}, owner=OWNER)
        self.assertEqual(self.selected(), [])

    def test_source_owner_and_archive_changes_invalidate_selection(self):
        video = self.video("Selected")
        self.select(video)
        with store.connect() as db:
            db.execute("UPDATE videos SET current_source_version = 2 WHERE id = ?", (video,))
        self.assertEqual(self.selected(), [])
        self.select(video)
        with store.connect() as db:
            db.execute("UPDATE videos SET owner = ? WHERE id = ?", (OTHER, video))
        self.assertEqual(self.selected(), [])
        self.select(video)
        store.update_folder(self.folder, {"archived": True}, owner=OWNER)
        store.update_folder(self.folder, {"archived": False}, owner=OWNER)
        self.assertEqual(self.selected(), [])

    def test_selection_foreign_keys_cascade_on_share_and_video_deletion(self):
        video = self.video("Selected")
        self.select(video)
        with store.connect() as db:
            db.execute("DELETE FROM videos WHERE id = ?", (video,))
        self.assertEqual(self.selected(), [])
        video = self.video("Another")
        self.select(video)
        with store.connect() as db:
            db.execute("DELETE FROM video_shares WHERE id = 'folder-share'")
            self.assertEqual(db.execute("PRAGMA foreign_key_check").fetchall(), [])
        self.assertEqual(self.selected(), [])

    def test_individual_move_appends_and_is_owner_scoped(self):
        first = self.video("First")
        existing = self.video("Existing", self.target)
        self.assertIsNone(store.update_video(first, {"folder_id": self.target}, owner=OTHER))
        with self.assertRaises(ValueError):
            store.update_video(first, {"folder_id": self.foreign}, owner=OWNER)
        store.update_video(first, {"folder_id": self.target}, owner=OWNER)
        self.assertEqual(self.ids(self.target), [existing, first])
        before = store.get_video(first)["folder_position"]
        store.update_video(first, {"folder_id": self.target}, owner=OWNER)
        self.assertEqual(store.get_video(first)["folder_position"], before)

    def test_concurrent_create_appends_unique_positions(self):
        with ThreadPoolExecutor(max_workers=4) as pool:
            videos = list(pool.map(lambda n: self.video(str(n)), range(8)))
        rows = store.list_videos(folder_id=self.folder, owner=OWNER)
        self.assertEqual({row["id"] for row in rows}, set(videos))
        self.assertEqual([row["folder_position"] for row in rows], list(range(8)))

    @contextmanager
    def legacy_db(self):
        with mock.patch.object(store, "DB_PATH", self.data_dir / "legacy.sqlite3"), store.connect() as db:
            with mock.patch.object(migrations, "MIGRATIONS", migrations.MIGRATIONS[:23]), \
                    mock.patch.object(migrations, "LATEST_VERSION", 23):
                migrations.upgrade(db, self.data_dir / "backups", OWNER)
            db.execute("INSERT INTO folders(id, name, created_at, owner) VALUES ('f', 'Old', '1', ?)", (OWNER,))
            for video_id, favorite, played, created in (("a", 0, 0, "1"), ("b", 1, 0, "1"),
                                                        ("c", 0, 3, "1"), ("d", 0, 0, "1")):
                db.execute("INSERT INTO videos(id, title, settings_json, created_at, folder_id, owner, "
                           "favorite, last_played_ms) VALUES (?, ?, '{}', ?, 'f', ?, ?, ?)",
                           (video_id, video_id, created, OWNER, favorite, played))
            db.execute("INSERT INTO video_shares(id, video_id, owner, token_hash, source_version, "
                       "view_count, created_at) VALUES ('s', 'a', ?, 'token-hash', 1, 9, 12)", (OWNER,))
            db.execute("INSERT INTO share_views VALUES ('session', 's', 'guest@example.net', 11, 99)")
            db.execute("INSERT INTO share_daily_views VALUES ('s', '2026-10-23', 9)")
            db.execute("INSERT INTO share_challenges VALUES ('challenge', 's', 'guest@example.net', 'code', 11, 99, 2, 1)")
            db.execute("CREATE INDEX custom_share_history ON share_views(viewer_email)")
            db.commit()
            yield db

    def test_v24_preserves_share_history_constraints_indexes_and_legacy_order(self):
        with self.legacy_db() as db:
            tables = ("video_shares", "share_views", "share_daily_views", "share_challenges")
            old = {table: [dict(row) for row in db.execute(f"SELECT * FROM {table}")] for table in tables}
            indexes = {row[0]: row[1] for row in db.execute(
                "SELECT name, sql FROM sqlite_master WHERE type = 'index' AND sql IS NOT NULL")}
            self.assertEqual(migrations.upgrade(db, self.data_dir / "backups", OWNER),
                             [version for version, _, _ in migrations.MIGRATIONS if version > 23])
            for table in tables:
                actual = [{key: row[key] for key in old[table][0]} for row in db.execute(f"SELECT * FROM {table}")]
                self.assertEqual(actual, [] if table == "share_challenges" else old[table])
            for name, sql in indexes.items():
                self.assertEqual(db.execute("SELECT sql FROM sqlite_master WHERE name = ?", (name,)).fetchone()[0], sql)
            self.assertEqual(db.execute("PRAGMA foreign_keys").fetchone()[0], 1)
            self.assertEqual(db.execute("PRAGMA foreign_key_check").fetchall(), [])
            self.assertEqual([row[0] for row in db.execute("SELECT id FROM videos ORDER BY folder_position")],
                             ["b", "c", "d", "a"])
            for video_id, folder_id in ((None, None), ("a", "f"), (None, "missing")):
                with self.assertRaises(store.sqlite3.IntegrityError):
                    db.execute("INSERT INTO video_shares(id, video_id, folder_id, owner, token_hash, "
                               "source_version, created_at) VALUES ('bad', ?, ?, ?, 'bad', 1, 1)",
                               (video_id, folder_id, OWNER))
            db.execute("DELETE FROM video_shares WHERE id = 's'")
            for table in tables:
                self.assertEqual(db.execute(f"SELECT COUNT(*) FROM {table}").fetchone()[0], 0)

    def test_v25_preserves_existing_positions_and_share_membership(self):
        with self.legacy_db() as db:
            with mock.patch.object(migrations, "MIGRATIONS", migrations.MIGRATIONS[:24]), \
                    mock.patch.object(migrations, "LATEST_VERSION", 24):
                migrations.upgrade(db, self.data_dir / "backups", OWNER)
            db.execute("INSERT INTO video_shares "
                       "(id, folder_id, owner, token_hash, source_version, created_at) "
                       "VALUES ('folder', 'f', ?, 'folder-token', 1, 1)", (OWNER,))
            db.execute("INSERT INTO folder_share_videos VALUES ('folder', 'a', 1)")
            db.commit()
            before = [tuple(row) for row in db.execute(
                "SELECT id, folder_position FROM videos ORDER BY id")]
            self.assertEqual(migrations.upgrade(db, self.data_dir / "backups", OWNER),
                             [version for version, _, _ in migrations.MIGRATIONS if version > 24])
            self.assertEqual([tuple(row) for row in db.execute(
                "SELECT id, folder_position FROM videos ORDER BY id")], before)
            self.assertEqual([tuple(row) for row in db.execute(
                "SELECT share_id, video_id, source_version FROM folder_share_videos")], [('folder', 'a', 1)])
            self.assertEqual(db.execute("SELECT library_revision FROM folders WHERE id = 'f'").fetchone()[0], 0)
            self.assertEqual(db.execute("SELECT COUNT(*) FROM library_move_undos").fetchone()[0], 0)
            db.execute("DELETE FROM videos WHERE id = 'a'")
            self.assertEqual(db.execute("SELECT library_revision FROM folders WHERE id = 'f'").fetchone()[0], 1)
            self.assertEqual(db.execute("PRAGMA foreign_key_check").fetchall(), [])

    def test_failed_migration_rolls_back_parent_and_history(self):
        with self.legacy_db() as db:
            with mock.patch.object(migrations, "_add_columns", side_effect=RuntimeError("failure")):
                with self.assertRaises(migrations.MigrationError):
                    migrations.upgrade(db, self.data_dir / "backups", OWNER)
            self.assertEqual(migrations.current_version(db), 23)
            for table in ("video_shares", "share_views", "share_daily_views", "share_challenges"):
                self.assertEqual(db.execute(f"SELECT COUNT(*) FROM {table}").fetchone()[0], 1)
            self.assertEqual(db.execute("PRAGMA foreign_key_check").fetchall(), [])
            self.assertEqual(db.execute("SELECT name FROM sqlite_temp_master").fetchall(), [])
