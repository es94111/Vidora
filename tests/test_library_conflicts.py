from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from datetime import datetime, timedelta
from unittest import mock

from vidora import store
from .helpers import StoreTestCase


OWNER = "alice@example.com"
OTHER = "bob@example.com"


class LibraryConflictTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.source = store.create_folder("Source", OWNER)["id"]
        self.target = store.create_folder("Target", OWNER)["id"]
        self.third = store.create_folder("Third", OWNER)["id"]
        self.ids = [store.create_video(str(n), self.source, owner=OWNER)["id"] for n in range(4)]
        self.existing = store.create_video("Existing", self.target, owner=OWNER)["id"]

    def snapshot(self, folder=None):
        return store.folder_order_snapshot(folder or self.source, OWNER)

    def positions(self):
        with store.connect() as db:
            return [tuple(row) for row in db.execute(
                "SELECT id, folder_id, folder_position FROM videos ORDER BY id")]

    def move(self, ids=None):
        return store.move_videos(ids or [self.ids[1], self.ids[3]], self.target, OWNER,
                                 include_undo=True)["undo"]

    def reorder(self, folder, ids):
        return store.reorder_folder_videos(folder, ids, OWNER, self.snapshot(folder)["revision"])

    def test_stale_and_missing_revision_never_overwrite(self):
        before = self.snapshot()
        self.reorder(self.source, list(reversed(self.ids)))
        for revision in (before["revision"], None, True, "1", -1):
            with self.assertRaises(ValueError):
                store.reorder_folder_videos(self.source, self.ids, OWNER, revision)
            self.assertEqual([v["id"] for v in self.snapshot()["videos"]], list(reversed(self.ids)))

    def test_concurrent_sort_has_one_winner(self):
        revision = self.snapshot()["revision"]
        orders = [list(reversed(self.ids)), self.ids[1:] + self.ids[:1]]
        def save(order):
            try:
                store.reorder_folder_videos(self.source, order, OWNER, revision)
                return order
            except store.LibraryConflict:
                return None
        with ThreadPoolExecutor(max_workers=2) as pool:
            results = list(pool.map(save, orders))
        winners = [order for order in results if order is not None]
        self.assertEqual(len(winners), 1)
        self.assertEqual([v["id"] for v in self.snapshot()["videos"]], winners[0])

    def test_snapshot_revision_and_order_share_one_read_transaction(self):
        before = self.snapshot()
        original_connect = store.connect
        with original_connect() as db:
            db.execute("PRAGMA journal_mode=WAL")
        fired = False
        def trace(sql):
            nonlocal fired
            if not fired and sql.startswith("SELECT v.*, f.name AS folder_name"):
                fired = True
                store.reorder_folder_videos(self.source, list(reversed(self.ids)), OWNER,
                                            before["revision"])
        @contextmanager
        def traced_connect():
            with original_connect() as db:
                db.set_trace_callback(trace)
                yield db
        with mock.patch.object(store, "connect", traced_connect):
            actual = self.snapshot()
        self.assertTrue(fired)
        self.assertEqual(actual, before)
        self.assertNotEqual(self.snapshot()["revision"], before["revision"])

    def test_multi_source_undo_persists_and_restores_exact_positions_once(self):
        other = store.create_video("Third", self.third, owner=OWNER)["id"]
        before = self.positions()
        undo = self.move([self.ids[3], other, self.ids[1], self.existing])
        self.assertEqual(undo["video_count"], 3)
        store.initialize()
        self.assertIn(undo, store.list_move_undos(OWNER))
        self.assertEqual(store.list_move_undos(OTHER), [])
        with self.assertRaises(ValueError):
            store.undo_move(undo["id"], OTHER)
        result = store.undo_move(undo["id"], OWNER)
        self.assertTrue(result["restored"])
        self.assertEqual(self.positions(), before)
        self.assertEqual(store.list_move_undos(OWNER), [])
        with self.assertRaises(store.LibraryConflict):
            store.undo_move(undo["id"], OWNER)

    def test_expiry_is_exactly_24_hours_and_owner_scoped(self):
        undo = self.move()
        created, expires = map(datetime.fromisoformat, (undo["created_at"], undo["expires_at"]))
        self.assertEqual(expires - created, timedelta(hours=24))
        with mock.patch.object(store, "_now", return_value=expires.isoformat()):
            self.assertEqual(store.list_move_undos(OWNER), [])
            with self.assertRaises(store.LibraryConflict):
                store.undo_move(undo["id"], OWNER)
        self.assertEqual(store.get_video(self.ids[1])["folder_id"], self.target)

    def test_no_op_move_does_not_create_undo_or_invalidate_order(self):
        before = self.snapshot()
        result = store.move_videos(self.ids, self.source, OWNER, include_undo=True)
        self.assertIsNone(result["undo"])
        self.assertEqual(self.snapshot(), before)
        self.assertEqual(store.list_move_undos(OWNER), [])

    def test_every_membership_writer_invalidates_stale_snapshot(self):
        mutations = [
            lambda: store.create_video("New", self.source, owner=OWNER),
            lambda: store.update_video(self.ids[0], {"folder_id": self.third}, OWNER),
            lambda: store.move_videos([self.ids[1]], self.third, OWNER),
            lambda: store.delete_video(self.ids[2], OWNER),
        ]
        for mutate in mutations:
            before = self.snapshot()
            mutate()
            self.assertGreater(self.snapshot()["revision"], before["revision"])
            with self.assertRaises(store.LibraryConflict):
                store.reorder_folder_videos(self.source, [v["id"] for v in before["videos"]],
                                            OWNER, before["revision"])
        before = self.snapshot()
        with store.connect() as db:
            db.execute("UPDATE videos SET folder_position = 99 WHERE id = ?", (self.ids[3],))
        self.assertGreater(self.snapshot()["revision"], before["revision"])

    def test_scope_and_subsequent_changes_refuse_entire_undo(self):
        def raw(sql, args):
            with store.connect() as db:
                db.execute(sql, args)
        mutations = [
            lambda: store.update_video(self.ids[1], {"folder_id": self.third}, OWNER),
            lambda: self.reorder(self.target, [self.ids[3], self.ids[1], self.existing]),
            lambda: store.create_video("new source member", self.source, owner=OWNER),
            lambda: store.delete_video(self.ids[1], OWNER),
            lambda: store.update_folder(self.source, {"archived": True}, OWNER),
            lambda: raw("UPDATE folders SET owner = ? WHERE id = ?", (OTHER, self.source)),
            lambda: raw("UPDATE videos SET owner = ? WHERE id = ?", (OTHER, self.ids[1])),
            lambda: (store.update_folder(self.source, {"archived": True}, OWNER),
                     store.delete_folder(self.source, OWNER)),
            lambda: store.update_folder(self.target, {"archived": True}, OWNER),
            lambda: (store.update_folder(self.source, {"archived": True}, OWNER),
                     store.update_folder(self.source, {"archived": False}, OWNER)),
            lambda: (store.update_video(self.ids[1], {"folder_id": self.third}, OWNER),
                     store.update_video(self.ids[1], {"folder_id": self.target}, OWNER)),
        ]
        for index, mutate in enumerate(mutations):
            with self.subTest(scenario=index):
                self.source = store.create_folder(f"Source {index}", OWNER)["id"]
                self.target = store.create_folder(f"Target {index}", OWNER)["id"]
                self.third = store.create_folder(f"Third {index}", OWNER)["id"]
                self.ids = [store.create_video(str(n), self.source, owner=OWNER)["id"] for n in range(4)]
                self.existing = store.create_video("Existing", self.target, owner=OWNER)["id"]
                undo = self.move()
                mutate()
                before = self.positions()
                with self.assertRaises(store.LibraryConflict):
                    store.undo_move(undo["id"], OWNER)
                self.assertEqual(self.positions(), before)
                with store.connect() as db:
                    self.assertIsNone(db.execute("SELECT consumed_at FROM library_move_undos WHERE id = ?",
                                                 (undo["id"],)).fetchone()[0])

    def test_reorder_and_undo_cannot_both_commit_from_same_revision(self):
        undo = self.move()
        snapshot = self.snapshot(self.target)
        order = list(reversed([v["id"] for v in snapshot["videos"]]))
        def save(action):
            try:
                if action == "undo":
                    store.undo_move(undo["id"], OWNER)
                else:
                    store.reorder_folder_videos(self.target, order, OWNER, snapshot["revision"])
                return action
            except store.LibraryConflict:
                return None
        with ThreadPoolExecutor(max_workers=2) as pool:
            results = list(pool.map(save, ("undo", "sort")))
        self.assertEqual(sum(result is not None for result in results), 1)
        if "undo" in results:
            self.assertEqual(store.get_video(self.ids[1])["folder_id"], self.source)
        else:
            self.assertEqual([v["id"] for v in self.snapshot(self.target)["videos"]], order)

    def test_concurrent_undo_is_single_use(self):
        undo = self.move()
        def restore(_):
            try:
                store.undo_move(undo["id"], OWNER)
                return True
            except store.LibraryConflict:
                return False
        with ThreadPoolExecutor(max_workers=2) as pool:
            self.assertEqual(sorted(pool.map(restore, range(2))), [False, True])

    def test_undo_failure_rolls_back_all_rows_and_consumption(self):
        undo = self.move()
        with store.connect() as db:
            db.execute("""CREATE TRIGGER reject_second_restore BEFORE UPDATE OF folder_id ON videos
                WHEN NEW.folder_id = '%s' AND OLD.id = '%s'
                BEGIN SELECT RAISE(ABORT, 'injected failure'); END""" % (self.source, self.ids[3]))
        before = self.positions()
        with self.assertRaises(store.sqlite3.IntegrityError):
            store.undo_move(undo["id"], OWNER)
        self.assertEqual(self.positions(), before)
        self.assertTrue(store.list_move_undos(OWNER))
        with store.connect() as db:
            db.execute("DROP TRIGGER reject_second_restore")
        store.undo_move(undo["id"], OWNER)

    def test_undo_never_recreates_source_shares_and_revokes_target_shares(self):
        def share(folder, key, ids):
            with store.connect() as db:
                db.execute("INSERT INTO video_shares "
                           "(id, folder_id, owner, token_hash, source_version, created_at) "
                           "VALUES (?, ?, ?, ?, 1, 1)", (key, folder, OWNER, key))
                db.executemany("INSERT INTO folder_share_videos "
                               "(share_id, video_id, source_version) VALUES (?, ?, 1)",
                               [(key, video_id) for video_id in ids])
        share(self.source, "source", [self.ids[1], self.ids[3]])
        undo = self.move()
        share(self.target, "target", [self.existing, self.ids[1], self.ids[3]])
        store.undo_move(undo["id"], OWNER)
        with store.connect() as db:
            self.assertEqual([tuple(row) for row in db.execute(
                "SELECT share_id, video_id FROM folder_share_videos")], [("target", self.existing)])
            self.assertEqual(db.execute("PRAGMA foreign_key_check").fetchall(), [])
