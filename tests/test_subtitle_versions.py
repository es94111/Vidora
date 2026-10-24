from vidora.database import sqlite3
from unittest import mock

from vidora import store

from .helpers import StoreTestCase


def segments(*texts):
    return [
        {"start_ms": index * 1000, "end_ms": index * 1000 + 900, "source_text": text}
        for index, text in enumerate(texts)
    ]


class VersionTestCase(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video_id = store.create_video("Demo")["id"]
        store.replace_media(self.video_id, "a.mp4", "k1", "video/mp4")

    def row(self, sql, params=()):
        with store.connect() as db:
            return db.execute(sql, params).fetchone()

    def revision(self):
        return self.row(
            "SELECT current_subtitle_revision FROM videos WHERE id = ?", (self.video_id,)
        )[0]

    def source_version(self):
        return self.row(
            "SELECT current_source_version FROM videos WHERE id = ?", (self.video_id,)
        )[0]

    def versions(self):
        return store.list_transcript_versions(self.video_id)


class SubtitleArchiveTests(VersionTestCase):
    def test_first_segments_create_no_version(self):
        store.replace_segments(self.video_id, segments("one", "two"))

        self.assertEqual(self.versions(), [])
        self.assertEqual(self.revision(), 1)

    def test_replacing_segments_keeps_the_previous_ones(self):
        store.replace_segments(self.video_id, segments("one", "two"))
        store.replace_segments(self.video_id, segments("three"))

        versions = self.versions()
        self.assertEqual(len(versions), 1)
        self.assertEqual(versions[0]["kind"], "archived")
        self.assertEqual(versions[0]["reason"], "replace")
        self.assertEqual(versions[0]["segment_count"], 2)
        archived = store.get_transcript_version(self.video_id, versions[0]["id"])
        self.assertEqual([item["source_text"] for item in archived["segments"]], ["one", "two"])
        self.assertEqual(
            [item["source_text"] for item in store.list_segments(self.video_id)], ["three"]
        )
        self.assertEqual(self.revision(), 2)

    def test_replacing_segments_keeps_and_flags_reading_assets(self):
        store.replace_segments(self.video_id, segments("one"))
        store.save_reading_assets(self.video_id, {"summary": "old summary"})
        store.replace_segments(self.video_id, segments("two"))

        kept = store.get_reading_assets(self.video_id)["summary"]
        self.assertEqual(kept["body"], "old summary", "the reader keeps the last version")
        self.assertTrue(kept["needs_update"], "and is told it came from older subtitles")
        self.assertTrue(store.reading_status(self.video_id)["needs_update"])
        archived = store.list_reading_asset_versions(self.video_id)
        self.assertEqual(len(archived), 1)
        self.assertEqual(archived[0]["kind"], "summary")
        self.assertEqual(archived[0]["body"], "old summary")
        self.assertEqual(archived[0]["status"], "superseded")
        self.assertEqual(archived[0]["version"], 1)

    def test_fresh_pipeline_leaves_no_archived_versions(self):
        saved = store.replace_segments(self.video_id, segments("one", "two"))
        store.update_translations(
            self.video_id, [(saved[0]["id"], "一"), (saved[1]["id"], "二")]
        )
        store.save_reading_assets(self.video_id, {"summary": "s", "chapters": "c"})

        self.assertEqual(self.versions(), [])
        self.assertEqual(store.list_reading_asset_versions(self.video_id), [])
        self.assertEqual(self.revision(), 2)

    def test_retranslating_archives_existing_translations(self):
        saved = store.replace_segments(self.video_id, segments("one"))
        store.update_translations(self.video_id, [(saved[0]["id"], "第一版")])
        store.update_translations(self.video_id, [(saved[0]["id"], "第二版")])

        versions = self.versions()
        self.assertEqual([item["reason"] for item in versions], ["retranslate"])
        archived = store.get_transcript_version(self.video_id, versions[0]["id"])
        self.assertEqual(archived["segments"][0]["translated_text"], "第一版")
        self.assertEqual(store.list_segments(self.video_id)[0]["translated_text"], "第二版")

    def test_translation_keeps_stale_reading_assets_with_a_flag(self):
        saved = store.replace_segments(self.video_id, segments("one"))
        store.save_reading_assets(self.video_id, {"summary": "stale"})
        store.update_translations(self.video_id, [(saved[0]["id"], "一")])

        kept = store.get_reading_assets(self.video_id)["summary"]
        self.assertEqual(kept["body"], "stale")
        self.assertTrue(kept["needs_update"])
        self.assertEqual(len(store.list_reading_asset_versions(self.video_id)), 1)

    def test_missing_video_is_ignored(self):
        self.assertIsNone(store.replace_segments("nope", segments("x")))
        self.assertIsNone(store.update_translations("nope", [(1, "x")]))
        self.assertIsNone(store.save_reading_assets("nope", {"summary": "x"}))
        self.assertEqual(store.list_transcript_versions("nope"), [])


class SegmentEditTests(VersionTestCase):
    def setUp(self):
        super().setUp()
        self.saved = store.replace_segments(self.video_id, segments("one", "two"))

    def test_first_edit_archives_the_prior_text(self):
        updated = store.update_segment(self.video_id, self.saved[0]["id"], {"source_text": "uno"})

        self.assertEqual(updated["source_text"], "uno")
        versions = self.versions()
        self.assertEqual([item["reason"] for item in versions], ["edit"])
        archived = store.get_transcript_version(self.video_id, versions[0]["id"])
        self.assertEqual(archived["segments"][0]["source_text"], "one")

    def test_rapid_edits_share_one_version(self):
        store.update_segment(self.video_id, self.saved[0]["id"], {"source_text": "uno"})
        store.update_segment(self.video_id, self.saved[0]["id"], {"source_text": "ein"})
        store.update_segment(self.video_id, self.saved[1]["id"], {"translated_text": "二"})

        self.assertEqual(len(self.versions()), 1)
        self.assertEqual(self.revision(), 4)

    def test_edits_outside_the_window_archive_again(self):
        store.update_segment(self.video_id, self.saved[0]["id"], {"source_text": "uno"})
        with mock.patch.object(store, "SEGMENT_EDIT_COALESCE_SECONDS", 0):
            store.update_segment(self.video_id, self.saved[0]["id"], {"source_text": "ein"})

        versions = self.versions()
        self.assertEqual(len(versions), 2)
        newest = store.get_transcript_version(self.video_id, versions[0]["id"])
        self.assertEqual(newest["segments"][0]["source_text"], "uno")

    def test_edit_keeps_a_readable_copy_and_flags_it(self):
        store.save_reading_assets(self.video_id, {"summary": "s"})
        store.update_segment(self.video_id, self.saved[0]["id"], {"source_text": "uno"})

        kept = store.get_reading_assets(self.video_id)["summary"]
        self.assertEqual(kept["body"], "s", "the same edit keeps the products in both editors")
        self.assertTrue(kept["needs_update"])
        self.assertEqual(len(store.list_reading_asset_versions(self.video_id)), 1)

    def test_unknown_segment_changes_nothing(self):
        store.save_reading_assets(self.video_id, {"summary": "s"})
        before = self.revision()

        self.assertIsNone(store.update_segment(self.video_id, 999999, {"source_text": "x"}))
        self.assertIsNone(store.update_segment(self.video_id, self.saved[0]["id"], {}))

        self.assertEqual(self.revision(), before)
        self.assertIn("summary", store.get_reading_assets(self.video_id))
        self.assertEqual(self.versions(), [])

    def test_invalid_duration_changes_nothing(self):
        store.save_reading_assets(self.video_id, {"summary": "s"})
        before = self.revision()

        with self.assertRaises(ValueError):
            store.update_segment(
                self.video_id, self.saved[0]["id"], {"start_ms": 0, "end_ms": 4_000_000}
            )

        self.assertEqual(self.revision(), before)
        self.assertIn("summary", store.get_reading_assets(self.video_id))
        self.assertEqual(self.versions(), [])

    def test_segment_of_another_video_is_untouched(self):
        other = store.create_video("Other")["id"]
        store.replace_segments(other, segments("keep"))
        other_segment = store.list_segments(other)[0]

        self.assertIsNone(
            store.update_segment(self.video_id, other_segment["id"], {"source_text": "hijack"})
        )
        self.assertEqual(store.list_segments(other)[0]["source_text"], "keep")


class SourceSwitchTests(VersionTestCase):
    def assets(self):
        with store.connect() as db:
            rows = db.execute(
                "SELECT storage_key, source_version, retired_at, mime_type FROM media_assets "
                "WHERE video_id = ? ORDER BY source_version",
                (self.video_id,),
            ).fetchall()
        return [dict(row) for row in rows]

    def test_first_attach_records_an_asset(self):
        self.assertEqual(self.source_version(), 1)
        self.assertEqual(
            self.assets(),
            [{"storage_key": "k1", "source_version": 1, "retired_at": None, "mime_type": "video/mp4"}],
        )
        self.assertEqual(self.versions(), [])

    def test_same_key_is_not_a_switch(self):
        store.replace_segments(self.video_id, segments("one"))
        store.save_reading_assets(self.video_id, {"summary": "s"})

        video, previous = store.replace_media(self.video_id, "renamed.mp4", "k1", "video/mp4")

        self.assertEqual(previous, "k1")
        self.assertEqual(video["filename"], "renamed.mp4")
        self.assertEqual(len(self.assets()), 1)
        self.assertEqual(len(store.list_segments(self.video_id)), 1)
        self.assertIn("summary", store.get_reading_assets(self.video_id))
        self.assertEqual(self.source_version(), 1)

    def test_switching_source_preserves_old_work(self):
        store.replace_segments(self.video_id, segments("one", "two"))
        store.save_reading_assets(self.video_id, {"summary": "s"})
        store.update_video(self.video_id, {"last_played_ms": 5000})

        video, previous = store.replace_media(self.video_id, "b.mp4", "k2", "video/mp4")

        self.assertEqual(previous, "k1")
        self.assertEqual(video["media_key"], "k2")
        self.assertEqual(video["last_played_ms"], 0)
        self.assertEqual(self.source_version(), 2)
        self.assertEqual(store.list_segments(self.video_id), [])
        self.assertTrue(store.get_reading_assets(self.video_id)["summary"]["needs_update"])

        versions = self.versions()
        self.assertEqual(len(versions), 1)
        self.assertEqual(versions[0]["reason"], "source-switch")
        self.assertEqual(versions[0]["source_version"], 1)
        self.assertEqual(versions[0]["segment_count"], 2)
        self.assertEqual(len(store.list_reading_asset_versions(self.video_id)), 1)

        assets = self.assets()
        self.assertEqual([item["storage_key"] for item in assets], ["k1", "k2"])
        self.assertIsNotNone(assets[0]["retired_at"])
        self.assertIsNone(assets[1]["retired_at"])

    def test_switching_without_subtitles_still_versions_the_source(self):
        store.replace_media(self.video_id, "b.mp4", "k2", "video/mp4")

        self.assertEqual(self.source_version(), 2)
        self.assertEqual(self.versions(), [])
        self.assertEqual(len(self.assets()), 2)

    def test_new_subtitles_belong_to_the_new_source(self):
        store.replace_segments(self.video_id, segments("one"))
        store.replace_media(self.video_id, "b.mp4", "k2", "video/mp4")
        store.replace_segments(self.video_id, segments("fresh"))
        store.replace_media(self.video_id, "c.mp4", "k3", "video/mp4")

        by_version = {item["source_version"] for item in self.versions()}
        self.assertEqual(by_version, {1, 2})

    def test_unknown_video(self):
        self.assertEqual(store.replace_media("nope", "a.mp4", "k", "video/mp4"), (None, None))


class ReadingAssetVersionTests(VersionTestCase):
    def test_only_changed_kinds_are_archived(self):
        store.save_reading_assets(self.video_id, {"summary": "s1", "chapters": "c1"})
        store.save_reading_assets(self.video_id, {"summary": "s2", "chapters": "c1"})

        archived = store.list_reading_asset_versions(self.video_id)
        self.assertEqual([(item["kind"], item["body"]) for item in archived], [("summary", "s1")])
        self.assertEqual(store.get_reading_assets(self.video_id)["summary"]["body"], "s2")

    def test_identical_save_creates_no_version(self):
        store.save_reading_assets(self.video_id, {"summary": "s"})
        store.save_reading_assets(self.video_id, {"summary": "s"})

        self.assertEqual(store.list_reading_asset_versions(self.video_id), [])

    def test_versions_increase_per_kind_and_list_newest_first(self):
        for body in ("a", "b", "c"):
            store.save_reading_assets(self.video_id, {"summary": body})

        archived = store.list_reading_asset_versions(self.video_id)
        self.assertEqual([(item["version"], item["body"]) for item in archived], [(2, "b"), (1, "a")])

    def test_source_revision_matches_the_subtitles_it_was_built_from(self):
        store.replace_segments(self.video_id, segments("one"))
        store.save_reading_assets(self.video_id, {"summary": "s"})
        store.save_reading_assets(self.video_id, {"summary": "t"})

        archived = store.list_reading_asset_versions(self.video_id)
        self.assertEqual(archived[0]["source_revision"], 1)


class VersionReaderTests(VersionTestCase):
    def test_versions_list_newest_first_with_counts(self):
        store.replace_segments(self.video_id, segments("a"))
        store.replace_segments(self.video_id, segments("b", "c"))
        store.replace_segments(self.video_id, segments("d"))

        versions = self.versions()
        self.assertEqual([item["segment_count"] for item in versions], [2, 1])
        self.assertEqual([item["revision"] for item in versions], [2, 1])

    def test_get_version_is_scoped_to_its_video(self):
        store.replace_segments(self.video_id, segments("a"))
        store.replace_segments(self.video_id, segments("b"))
        version_id = self.versions()[0]["id"]
        other = store.create_video("Other")["id"]

        self.assertIsNotNone(store.get_transcript_version(self.video_id, version_id))
        self.assertIsNone(store.get_transcript_version(other, version_id))
        self.assertIsNone(store.get_transcript_version(self.video_id, "missing"))

    def test_versions_are_removed_with_the_video(self):
        store.replace_segments(self.video_id, segments("a"))
        store.replace_segments(self.video_id, segments("b"))
        store.save_reading_assets(self.video_id, {"summary": "s"})
        store.save_reading_assets(self.video_id, {"summary": "t"})

        store.delete_video(self.video_id)

        for table in (
            "transcript_versions",
            "reading_asset_versions",
            "media_assets",
        ):
            count = self.row(f"SELECT COUNT(*) FROM {table} WHERE video_id = ?", (self.video_id,))[0]
            self.assertEqual(count, 0, table)
        self.assertEqual(self.row("SELECT COUNT(*) FROM transcript_version_segments")[0], 0)


class ActiveJobTests(VersionTestCase):
    def test_second_active_job_is_rejected(self):
        first = store.create_processing_job(self.video_id)

        with self.assertRaises(ValueError):
            store.create_processing_job(self.video_id)

        store.update_processing_job(first["id"], {"status": "completed"})
        self.assertEqual(store.create_processing_job(self.video_id)["status"], "queued")

    def test_database_enforces_a_single_active_job(self):
        store.create_processing_job(self.video_id)

        with self.assertRaises(sqlite3.IntegrityError):
            with store.connect() as db:
                db.execute(
                    "INSERT INTO processing_jobs(id, video_id, status, created_at, updated_at) "
                    "VALUES ('racing', ?, 'queued', 'now', 'now')",
                    (self.video_id,),
                )

    def test_race_on_the_unique_index_becomes_a_value_error(self):
        store.create_processing_job(self.video_id)
        real_connect = store.connect

        class Blind:
            def __init__(self, db):
                self.db = db

            def execute(self, sql, params=()):
                if "SELECT id FROM processing_jobs" in sql:
                    return self.db.execute("SELECT NULL WHERE 0")
                return self.db.execute(sql, params)

        from contextlib import contextmanager

        @contextmanager
        def blind_connect():
            with real_connect() as db:
                yield Blind(db)

        with mock.patch.object(store, "connect", blind_connect):
            with self.assertRaises(ValueError):
                store.create_processing_job(self.video_id)
