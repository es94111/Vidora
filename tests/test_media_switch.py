import unittest
from unittest import mock

from vidora import store
from vidora.media import VideoMissingError, switch_media

from .helpers import FakeStorage, StoreTestCase


class SwitchMediaTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.storage = FakeStorage()
        self.video = store.create_video("測試影片")

    def test_records_size_even_though_storage_consumes_source(self):
        source = self.make_source(b"x" * 1234)

        updated = switch_media(self.storage, self.video["id"], source, "clip.mp4", "video/mp4")

        self.assertFalse(source.exists())
        self.assertEqual(updated["media_size_bytes"], 1234)
        self.assertEqual(updated["filename"], "clip.mp4")
        self.assertIn(updated["media_key"], self.storage.objects)
        self.assertTrue(updated["media_key"].startswith(f"{self.video['id']}/"))
        self.assertTrue(updated["media_key"].endswith(".mp4"))

    def test_extra_values_are_applied_with_the_new_media(self):
        source = self.make_source()

        updated = switch_media(
            self.storage,
            self.video["id"],
            source,
            "clip.mp4",
            "video/mp4",
            {"duration_ms": 5000, "source_url": "https://example.com/v"},
        )

        self.assertEqual(updated["duration_ms"], 5000)
        self.assertEqual(updated["source_url"], "https://example.com/v")

    def test_old_object_is_removed_only_after_switching(self):
        first = switch_media(
            self.storage, self.video["id"], self.make_source(b"one"), "a.mp4", "video/mp4"
        )

        second = switch_media(
            self.storage, self.video["id"], self.make_source(b"two!", "b.mp4"), "b.mp4", "video/mp4"
        )

        self.assertNotEqual(first["media_key"], second["media_key"])
        self.assertEqual(self.storage.deleted, [first["media_key"]])
        self.assertEqual(list(self.storage.objects), [second["media_key"]])
        self.assertEqual(second["media_size_bytes"], 4)

    def test_new_object_is_removed_when_record_cannot_be_switched(self):
        first = switch_media(
            self.storage, self.video["id"], self.make_source(b"one"), "a.mp4", "video/mp4"
        )

        with mock.patch.object(store, "replace_media", side_effect=RuntimeError("db down")):
            with self.assertRaises(RuntimeError):
                switch_media(
                    self.storage,
                    self.video["id"],
                    self.make_source(b"two", "b.mp4"),
                    "b.mp4",
                    "video/mp4",
                )

        self.assertEqual(list(self.storage.objects), [first["media_key"]])
        current = store.get_video(self.video["id"])
        self.assertEqual(current["media_key"], first["media_key"])
        self.assertEqual(current["media_size_bytes"], 3)

    def test_old_media_survives_when_saving_fails(self):
        first = switch_media(
            self.storage, self.video["id"], self.make_source(b"one"), "a.mp4", "video/mp4"
        )
        self.storage.fail_save = True

        with self.assertRaises(OSError):
            switch_media(
                self.storage,
                self.video["id"],
                self.make_source(b"two", "b.mp4"),
                "b.mp4",
                "video/mp4",
            )

        self.assertEqual(store.get_video(self.video["id"])["media_key"], first["media_key"])
        self.assertIn(first["media_key"], self.storage.objects)

    def test_missing_video_raises_and_leaves_no_object_behind(self):
        with self.assertRaises(VideoMissingError):
            switch_media(
                self.storage, "missing-video", self.make_source(), "clip.mp4", "video/mp4"
            )

        self.assertEqual(self.storage.objects, {})

    def test_invalid_extra_values_do_not_orphan_the_saved_media(self):
        with self.assertRaises(ValueError):
            switch_media(
                self.storage,
                self.video["id"],
                self.make_source(),
                "clip.mp4",
                "video/mp4",
                {"title": "   "},
            )

        # The record already points at the new object, so it must stay.
        current = store.get_video(self.video["id"])
        self.assertIn(current["media_key"], self.storage.objects)


if __name__ == "__main__":
    unittest.main()
