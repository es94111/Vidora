from vidora import store

from .helpers import StoreTestCase

ALICE = "alice@example.com"
BOB = "bob@example.com"


def segments(*texts):
    return [
        {"start_ms": index * 1000, "end_ms": index * 1000 + 900, "source_text": text}
        for index, text in enumerate(texts)
    ]


class OwnerTestCase(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.alice_video = self.make_video("Alice video", ALICE)
        self.bob_video = self.make_video("Bob video", BOB)

    def make_video(self, title, owner):
        video_id = store.create_video(title, owner=owner)["id"]
        store.replace_media(video_id, "a.mp4", f"{owner}/key", "video/mp4")
        store.replace_segments(video_id, segments("one", "two"), owner=owner)
        return video_id

    def row(self, sql, params=()):
        with store.connect() as db:
            return db.execute(sql, params).fetchone()

    def rows(self, sql, params=()):
        with store.connect() as db:
            return db.execute(sql, params).fetchall()

    def owners_of(self, table, video_id):
        return {
            row["owner"]
            for row in self.rows(f"SELECT owner FROM {table} WHERE video_id = ?", (video_id,))
        }


class VideoVisibilityTests(OwnerTestCase):
    def test_list_videos_only_returns_own_videos(self):
        self.assertEqual([v["id"] for v in store.list_videos(owner=ALICE)], [self.alice_video])
        self.assertEqual([v["id"] for v in store.list_videos(owner=BOB)], [self.bob_video])

    def test_unfiltered_calls_see_everything(self):
        ids = {video["id"] for video in store.list_videos()}
        self.assertEqual(ids, {self.alice_video, self.bob_video})
        self.assertIsNotNone(store.get_video(self.bob_video))

    def test_get_video_hides_foreign_video(self):
        self.assertIsNone(store.get_video(self.bob_video, owner=ALICE))
        self.assertIsNone(store.get_video(self.bob_video, with_segments=True, owner=ALICE))
        self.assertEqual(store.get_video(self.alice_video, owner=ALICE)["id"], self.alice_video)

    def test_created_video_stores_owner(self):
        self.assertEqual(
            self.row("SELECT owner FROM videos WHERE id = ?", (self.alice_video,))["owner"],
            ALICE,
        )

    def test_owner_without_videos_sees_nothing(self):
        self.assertEqual(store.list_videos(owner="carol@example.com"), [])

    def test_update_video_by_foreign_owner_changes_nothing(self):
        self.assertIsNone(store.update_video(self.bob_video, {"title": "Hacked"}, owner=ALICE))
        self.assertEqual(store.get_video(self.bob_video)["title"], "Bob video")

    def test_update_video_by_owner_works(self):
        updated = store.update_video(self.alice_video, {"title": "Renamed"}, owner=ALICE)
        self.assertEqual(updated["title"], "Renamed")

    def test_update_settings_by_foreign_owner_changes_nothing(self):
        before = store.get_video(self.bob_video)["settings"]["font_size"]
        self.assertIsNone(store.update_settings(self.bob_video, {"font_size": 40}, owner=ALICE))
        self.assertEqual(store.get_video(self.bob_video)["settings"]["font_size"], before)

    def test_update_settings_by_owner_works(self):
        updated = store.update_settings(self.alice_video, {"font_size": 40}, owner=ALICE)
        self.assertEqual(updated["settings"]["font_size"], 40)

    def test_delete_video_by_foreign_owner_keeps_video(self):
        self.assertIsNone(store.delete_video(self.bob_video, owner=ALICE))
        self.assertIsNotNone(store.get_video(self.bob_video))

    def test_delete_video_by_owner_returns_the_media_keys_to_remove(self):
        self.assertEqual(
            store.delete_video(self.alice_video, owner=ALICE), [f"{ALICE}/key"]
        )
        self.assertIsNone(store.get_video(self.alice_video))
        self.assertIsNotNone(store.get_video(self.bob_video))


class FolderIsolationTests(OwnerTestCase):
    def folder_of(self, video_id):
        return self.row("SELECT folder_id FROM videos WHERE id = ?", (video_id,))["folder_id"]

    def test_each_owner_gets_their_own_default_folder(self):
        self.assertNotEqual(self.folder_of(self.alice_video), self.folder_of(self.bob_video))
        alice_folders = store.list_folders(owner=ALICE)
        self.assertEqual([f["id"] for f in alice_folders], [self.folder_of(self.alice_video)])

    def test_list_folders_only_returns_own_folders(self):
        store.create_folder("Project", owner=ALICE)
        names = [folder["name"] for folder in store.list_folders(owner=BOB)]
        self.assertNotIn("Project", names)

    def test_get_folder_hides_foreign_folder(self):
        folder = store.create_folder("Private", owner=ALICE)
        self.assertIsNone(store.get_folder(folder["id"], owner=BOB))
        self.assertEqual(store.get_folder(folder["id"], owner=ALICE)["id"], folder["id"])

    def test_same_folder_name_is_allowed_for_different_owners(self):
        store.create_folder("Shared name", owner=ALICE)
        store.create_folder("Shared name", owner=BOB)

    def test_duplicate_folder_name_is_rejected_within_one_owner(self):
        store.create_folder("Shared name", owner=ALICE)
        with self.assertRaises(ValueError):
            store.create_folder("shared NAME", owner=ALICE)

    def test_update_folder_by_foreign_owner_returns_none(self):
        folder = store.create_folder("Private", owner=ALICE)
        self.assertIsNone(store.update_folder(folder["id"], {"name": "Taken"}, owner=BOB))
        self.assertIsNone(store.update_folder(folder["id"], {"archived": True}, owner=BOB))
        current = store.get_folder(folder["id"])
        self.assertEqual(current["name"], "Private")
        self.assertFalse(current["archived"])

    def test_rename_checks_duplicates_inside_the_folder_owner(self):
        store.create_folder("Taken", owner=BOB)
        folder = store.create_folder("Mine", owner=ALICE)
        renamed = store.update_folder(folder["id"], {"name": "Taken"}, owner=ALICE)
        self.assertEqual(renamed["name"], "Taken")
        other = store.create_folder("Other", owner=ALICE)
        with self.assertRaises(ValueError):
            store.update_folder(other["id"], {"name": "Taken"}, owner=ALICE)

    def test_create_video_rejects_foreign_folder(self):
        folder = store.create_folder("Private", owner=ALICE)
        with self.assertRaises(ValueError):
            store.create_video("Intruder", folder_id=folder["id"], owner=BOB)

    def test_create_video_rejects_archived_folder(self):
        folder = store.create_folder("Old", owner=ALICE)
        store.update_folder(folder["id"], {"archived": True}, owner=ALICE)
        with self.assertRaises(ValueError):
            store.create_video("Late", folder_id=folder["id"], owner=ALICE)

    def test_create_video_accepts_own_folder(self):
        folder = store.create_folder("Mine", owner=ALICE)
        video = store.create_video("Fine", folder_id=folder["id"], owner=ALICE)
        self.assertEqual(self.folder_of(video["id"]), folder["id"])

    def test_move_video_into_foreign_folder_is_rejected(self):
        folder = store.create_folder("Private", owner=BOB)
        with self.assertRaises(ValueError):
            store.update_video(self.alice_video, {"folder_id": folder["id"]}, owner=ALICE)
        self.assertNotEqual(self.folder_of(self.alice_video), folder["id"])

    def test_move_video_into_own_folder_works(self):
        folder = store.create_folder("Mine", owner=ALICE)
        store.update_video(self.alice_video, {"folder_id": folder["id"]}, owner=ALICE)
        self.assertEqual(self.folder_of(self.alice_video), folder["id"])

    def test_foreign_owner_cannot_probe_folders_through_update_video(self):
        folder = store.create_folder("Private", owner=BOB)
        self.assertIsNone(
            store.update_video(self.bob_video, {"folder_id": folder["id"]}, owner=ALICE)
        )


class SubtitleIsolationTests(OwnerTestCase):
    def test_list_segments_hides_foreign_video(self):
        self.assertEqual(store.list_segments(self.bob_video, owner=ALICE), [])
        self.assertEqual(len(store.list_segments(self.bob_video, owner=BOB)), 2)

    def test_replace_segments_by_foreign_owner_changes_nothing(self):
        result = store.replace_segments(self.bob_video, segments("evil"), owner=ALICE)
        self.assertIsNone(result)
        texts = [s["source_text"] for s in store.list_segments(self.bob_video)]
        self.assertEqual(texts, ["one", "two"])
        self.assertEqual(store.list_transcript_versions(self.bob_video), [])

    def test_update_translations_by_foreign_owner_changes_nothing(self):
        self.assertIsNone(
            store.update_translations(self.bob_video, ["x", "y"], owner=ALICE)
        )
        translated = [s["translated_text"] for s in store.list_segments(self.bob_video)]
        self.assertEqual(translated, ["", ""])

    def test_update_segment_by_foreign_owner_changes_nothing(self):
        segment_id = store.list_segments(self.bob_video)[0]["id"]
        self.assertIsNone(
            store.update_segment(self.bob_video, segment_id, {"source_text": "evil"}, owner=ALICE)
        )
        self.assertEqual(store.list_segments(self.bob_video)[0]["source_text"], "one")

    def test_update_segment_by_owner_works(self):
        segment_id = store.list_segments(self.alice_video)[0]["id"]
        updated = store.update_segment(
            self.alice_video, segment_id, {"source_text": "fixed"}, owner=ALICE
        )
        self.assertEqual(updated["source_text"], "fixed")

    def test_transcript_versions_hidden_from_foreign_owner(self):
        store.replace_segments(self.bob_video, segments("new"), owner=BOB)
        versions = store.list_transcript_versions(self.bob_video, owner=BOB)
        self.assertEqual(len(versions), 1)
        self.assertEqual(store.list_transcript_versions(self.bob_video, owner=ALICE), [])
        self.assertIsNone(
            store.get_transcript_version(self.bob_video, versions[0]["id"], owner=ALICE)
        )
        own = store.get_transcript_version(self.bob_video, versions[0]["id"], owner=BOB)
        self.assertEqual(len(own["segments"]), 2)

    def test_version_rows_carry_the_video_owner(self):
        store.replace_segments(self.alice_video, segments("new"), owner=ALICE)
        store.save_reading_assets(self.alice_video, {"summary": "a"}, owner=ALICE)
        store.save_reading_assets(self.alice_video, {"summary": "b"}, owner=ALICE)
        for table in ("transcript_versions", "reading_asset_versions", "media_assets"):
            with self.subTest(table=table):
                self.assertEqual(self.owners_of(table, self.alice_video), {ALICE})


class ReadingAssetIsolationTests(OwnerTestCase):
    def test_get_reading_assets_hides_foreign_video(self):
        store.save_reading_assets(self.bob_video, {"summary": "secret"}, owner=BOB)
        self.assertEqual(store.get_reading_assets(self.bob_video, owner=ALICE), {})
        self.assertEqual(
            store.get_reading_assets(self.bob_video, owner=BOB)["summary"]["body"], "secret"
        )

    def test_save_reading_assets_by_foreign_owner_changes_nothing(self):
        store.save_reading_assets(self.bob_video, {"summary": "secret"}, owner=BOB)
        self.assertIsNone(
            store.save_reading_assets(self.bob_video, {"summary": "evil"}, owner=ALICE)
        )
        self.assertEqual(
            store.get_reading_assets(self.bob_video)["summary"]["body"], "secret"
        )
        self.assertEqual(store.list_reading_asset_versions(self.bob_video), [])

    def test_reading_asset_versions_hidden_from_foreign_owner(self):
        store.save_reading_assets(self.bob_video, {"summary": "v1"}, owner=BOB)
        store.save_reading_assets(self.bob_video, {"summary": "v2"}, owner=BOB)
        self.assertEqual(len(store.list_reading_asset_versions(self.bob_video, owner=BOB)), 1)
        self.assertEqual(store.list_reading_asset_versions(self.bob_video, owner=ALICE), [])


class JobIsolationTests(OwnerTestCase):
    def test_create_job_for_foreign_video_returns_none(self):
        self.assertIsNone(store.create_processing_job(self.bob_video, owner=ALICE))
        self.assertIsNone(store.latest_processing_job(self.bob_video))

    def test_job_inherits_video_owner(self):
        job = store.create_processing_job(self.alice_video, owner=ALICE)
        self.assertEqual(
            self.row("SELECT owner FROM processing_jobs WHERE id = ?", (job["id"],))["owner"],
            ALICE,
        )

    def test_duplicate_active_job_is_still_rejected_for_owner(self):
        store.create_processing_job(self.alice_video, owner=ALICE)
        with self.assertRaises(ValueError):
            store.create_processing_job(self.alice_video, owner=ALICE)

    def test_get_job_hides_foreign_job(self):
        job = store.create_processing_job(self.bob_video, owner=BOB)
        self.assertIsNone(store.get_processing_job(job["id"], owner=ALICE))
        self.assertEqual(store.get_processing_job(job["id"], owner=BOB)["id"], job["id"])
        self.assertEqual(store.get_processing_job(job["id"])["id"], job["id"])

    def test_latest_job_is_filtered_by_owner(self):
        job = store.create_processing_job(self.bob_video, owner=BOB)
        self.assertIsNone(store.latest_processing_job(self.bob_video, owner=ALICE))
        self.assertEqual(store.latest_processing_job(self.bob_video, owner=BOB)["id"], job["id"])

    def test_list_jobs_only_returns_own_jobs(self):
        alice_job = store.create_processing_job(self.alice_video, owner=ALICE)
        bob_job = store.create_processing_job(self.bob_video, owner=BOB)
        alice_ids = [job["id"] for job in store.list_processing_jobs(owner=ALICE)]
        bob_ids = [job["id"] for job in store.list_processing_jobs(owner=BOB)]
        self.assertEqual(alice_ids, [alice_job["id"]])
        self.assertEqual(bob_ids, [bob_job["id"]])
        everyone = {job["id"] for job in store.list_processing_jobs()}
        self.assertEqual(everyone, {alice_job["id"], bob_job["id"]})

    def test_active_only_listing_respects_owner(self):
        store.create_processing_job(self.bob_video, owner=BOB)
        self.assertEqual(store.list_processing_jobs(active_only=True, owner=ALICE), [])
        self.assertEqual(len(store.list_processing_jobs(active_only=True, owner=BOB)), 1)


class MediaOwnershipTests(OwnerTestCase):
    def test_replace_media_keeps_the_video_owner_on_assets(self):
        store.replace_media(self.alice_video, "b.mp4", "alice/key2", "video/mp4")
        self.assertGreaterEqual(
            len(self.rows("SELECT id FROM media_assets WHERE video_id = ?", (self.alice_video,))), 2
        )
        self.assertEqual(self.owners_of("media_assets", self.alice_video), {ALICE})
