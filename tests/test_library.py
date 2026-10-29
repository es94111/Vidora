import json
import unittest
import urllib.error
import urllib.request

from vidora import app_version, store

from urllib.parse import quote

from .helpers import ApiTestCase, StoreTestCase

OWNER = "local"
OTHER_OWNER = "someone@example.com"


class LibraryTestCase(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.folder = store.create_folder("課程", owner=OWNER)

    def make_video(self, title, folder_id=None, owner=OWNER, **values):
        video = store.create_video(title, folder_id or self.folder["id"], owner=owner)
        if values:
            video = store.update_video(video["id"], values, owner=owner)
        return video


class TagTests(LibraryTestCase):
    def test_tags_round_trip_on_a_video(self):
        video = self.make_video("標籤影片")
        updated = store.update_video(video["id"], {"tags": ["機器學習", "字幕"]}, owner=OWNER)
        self.assertEqual(updated["tags"], ["機器學習", "字幕"])
        self.assertEqual(store.get_video(video["id"], owner=OWNER)["tags"], ["機器學習", "字幕"])

    def test_tags_are_trimmed_deduplicated_and_capped(self):
        video = self.make_video("標籤影片")
        updated = store.update_video(video["id"], {"tags": [
            "  機器學習  ", "機器學習", "ML", "ml", "", "   ", None, "x" * 100,
        ]}, owner=OWNER)
        self.assertEqual(updated["tags"][:3], ["機器學習", "ML", "x" * store.MAX_TAG_LENGTH])
        self.assertEqual(len(updated["tags"]), 3)

    def test_too_many_tags_are_capped(self):
        video = self.make_video("標籤影片")
        updated = store.update_video(video["id"], {"tags": [f"tag{index}" for index in range(50)]}, owner=OWNER)
        self.assertEqual(len(updated["tags"]), store.MAX_TAGS)

    def test_scalars_become_tags_and_blank_values_are_dropped(self):
        self.assertEqual(store.clean_tags(["a", 1, 2.5, True, None, "", "   "]), ["a", "1", "2.5", "True"])
        self.assertEqual(store.clean_tags(None), [])
        self.assertEqual(store.clean_tags([]), [])

    def test_a_wrong_tag_type_is_rejected_instead_of_clearing_the_tags(self):
        video = self.make_video("標籤影片", tags=["保留"])
        with self.assertRaises(ValueError):
            store.update_video(video["id"], {"tags": "不是清單"}, owner=OWNER)
        with self.assertRaises(ValueError):
            store.clean_tags("不是清單")
        self.assertEqual(store.get_video(video["id"], owner=OWNER)["tags"], ["保留"])

    def test_an_empty_list_clears_the_tags(self):
        video = self.make_video("標籤影片", tags=["舊標籤"])
        self.assertEqual(store.update_video(video["id"], {"tags": []}, owner=OWNER)["tags"], [])

    def test_another_owner_cannot_tag_a_video(self):
        video = self.make_video("標籤影片")
        self.assertIsNone(store.update_video(video["id"], {"tags": ["x"]}, owner=OTHER_OWNER))
        self.assertEqual(store.get_video(video["id"], owner=OWNER)["tags"], [])

    def test_existing_videos_decode_to_an_empty_tag_list(self):
        video = self.make_video("沒有標籤")
        self.assertEqual(video["tags"], [])


class TagFilterTests(LibraryTestCase):
    def setUp(self):
        super().setUp()
        self.ml = self.make_video("機器學習入門", tags=["機器學習", "字幕"])
        self.ml_advanced = self.make_video("進階模型", tags=["機器學習"])
        self.other = self.make_video("烹飪", tags=["字幕"])

    def ids(self, **kwargs):
        return [video["id"] for video in store.list_videos(owner=OWNER, **kwargs)]

    def test_a_single_tag_filters_the_library(self):
        self.assertEqual(set(self.ids(tags=["字幕"])), {self.ml["id"], self.other["id"]})
        self.assertEqual(set(self.ids(tags=["機器學習"])), {self.ml["id"], self.ml_advanced["id"]})

    def test_several_tags_narrow_by_default(self):
        self.assertEqual(self.ids(tags=["機器學習", "字幕"]), [self.ml["id"]])

    def test_the_or_mode_widens_the_match_and_is_case_insensitive(self):
        self.assertEqual(
            set(self.ids(tags=["機器學習", "字幕"], tag_mode="or")),
            {self.ml["id"], self.ml_advanced["id"], self.other["id"]},
        )
        self.assertEqual(self.ids(tags=["ml"]), [])
        self.assertEqual(self.ids(tags=["ML"]), [])

    def test_an_unknown_tag_returns_nothing(self):
        self.assertEqual(self.ids(tags=["不存在"]), [])
        self.assertEqual(self.ids(tags=["字幕", "不存在"]), [])

    def test_an_invalid_mode_is_rejected(self):
        with self.assertRaises(ValueError):
            store.list_videos(owner=OWNER, tags=["字幕"], tag_mode="xor")

    def test_tag_filters_combine_with_search_and_archiving(self):
        archived = store.create_folder("封存", owner=OWNER)
        old = self.make_video("舊字幕", folder_id=archived["id"], tags=["字幕"])
        store.update_folder(archived["id"], {"archived": True}, owner=OWNER)
        self.assertEqual(
            [video["id"] for video in store.list_videos(archived=True, tags=["字幕"], owner=OWNER)],
            [old["id"]],
        )
        self.assertNotIn(old["id"], self.ids(tags=["字幕"], archived=False))
        self.assertEqual(self.ids(tags=["字幕"], search="機器學習"), [self.ml["id"]])
        self.assertEqual(self.ids(tags=["字幕"], search="字幕"), [old["id"]])
        self.assertEqual(self.ids(tags=["字幕"], search="字幕", archived=False), [])


class VideoSearchTests(LibraryTestCase):
    def setUp(self):
        super().setUp()
        self.matching = self.make_video("深度學習導論")
        self.filename = self.make_video("第二部", filename="lecture-notes.mp4")

    def ids(self, **kwargs):
        return [video["id"] for video in store.list_videos(owner=OWNER, **kwargs)]

    def test_search_matches_the_title(self):
        self.assertEqual(self.ids(search="深度"), [self.matching["id"]])

    def test_search_matches_the_translated_title(self):
        translated = self.make_video("Introduction to Art", translated_title="現代藝術入門")
        self.assertEqual(self.ids(search="藝術"), [translated["id"]])

    def test_search_matches_the_filename(self):
        self.assertEqual(self.ids(search="notes"), [self.filename["id"]])

    def test_search_ignores_the_parent_folder_name(self):
        self.assertEqual(self.ids(search="課程"), [])

    def test_search_is_case_insensitive_for_ascii(self):
        self.assertEqual(self.ids(search="LECTURE"), [self.filename["id"]])

    def test_wildcards_are_literal(self):
        self.assertEqual(self.ids(search="%"), [])
        self.assertEqual(self.ids(search="_"), [])
        self.assertEqual(self.ids(search="\\"), [])

    def test_an_empty_query_returns_everything(self):
        self.assertEqual(len(self.ids(search="")), 2)
        self.assertEqual(len(self.ids(search="   ")), 2)
        self.assertEqual(len(self.ids(search=None)), 2)

    def test_a_missing_match_returns_nothing(self):
        self.assertEqual(self.ids(search="不存在"), [])

    def test_another_owner_never_sees_these_videos(self):
        self.assertEqual(store.list_videos(owner=OTHER_OWNER, search="深度"), [])


class PagingTests(LibraryTestCase):
    def setUp(self):
        super().setUp()
        self.videos = [self.make_video(f"影片 {index}") for index in range(5)]

    def test_limit_and_offset_page_through_the_list(self):
        first = store.list_videos(owner=OWNER, limit=2)
        second = store.list_videos(owner=OWNER, limit=2, offset=2)
        self.assertEqual(len(first), 2)
        self.assertEqual(len(second), 2)
        self.assertFalse({video["id"] for video in first} & {video["id"] for video in second})
        self.assertEqual(len(store.list_videos(owner=OWNER, limit=2, offset=4)), 1)
        self.assertEqual(store.list_videos(owner=OWNER, limit=2, offset=9), [])

    def test_the_total_ignores_the_page_window(self):
        self.assertEqual(store.count_videos(owner=OWNER), 5)
        self.assertEqual(store.count_videos(owner=OWNER, search="影片 3"), 1)

    def test_the_limit_is_clamped(self):
        self.assertEqual(len(store.list_videos(owner=OWNER, limit=100000)), 5)
        self.assertEqual(len(store.list_videos(owner=OWNER, limit=0)), 1)

    def test_a_bad_tag_mode_is_rejected_by_the_count_too(self):
        with self.assertRaises(ValueError):
            store.count_videos(owner=OWNER, tags=["x"], tag_mode="nope")


class FolderSummaryTests(LibraryTestCase):
    def test_folders_report_counts_duration_size_and_modified_time(self):
        self.make_video("第一片", duration_ms=60_000, media_size_bytes=1000, media_key="local/a.mp4")
        self.make_video("第二片", duration_ms=30_000)
        folder = store.get_folder(self.folder["id"], owner=OWNER)
        listed = [item for item in store.list_folders(owner=OWNER) if item["id"] == self.folder["id"]][0]
        self.assertEqual(listed["video_count"], 2)
        self.assertEqual(listed["total_duration_ms"], 90_000)
        self.assertEqual(listed["media_size_bytes"], 1000)
        self.assertEqual(listed["playable_count"], 1)
        self.assertTrue(listed["updated_at"])
        self.assertTrue(folder["archived"] is False)

    def test_the_folder_timestamp_changes_when_its_videos_change(self):
        first = store.create_folder("時間", owner=OWNER)
        before = store.get_folder(first["id"], owner=OWNER)["updated_at"]
        video = store.create_video("影片", first["id"], owner=OWNER)
        after = store.get_folder(first["id"], owner=OWNER)["updated_at"]
        self.assertNotEqual(before, after)
        moved = store.create_folder("另一個", owner=OWNER)
        store.update_video(video["id"], {"folder_id": moved["id"]}, owner=OWNER)
        self.assertEqual(store.get_folder(first["id"], owner=OWNER)["video_count"], 0)
        self.assertEqual(store.get_folder(moved["id"], owner=OWNER)["video_count"], 1)
        store.delete_video(video["id"], owner=OWNER)
        self.assertEqual(store.get_folder(moved["id"], owner=OWNER)["video_count"], 0)

    def test_an_empty_folder_reports_zeroes(self):
        listed = [item for item in store.list_folders(owner=OWNER) if item["id"] == self.folder["id"]][0]
        self.assertEqual(
            (listed["video_count"], listed["total_duration_ms"], listed["media_size_bytes"]),
            (0, 0, 0),
        )

    def test_a_video_without_a_folder_joins_the_first_active_one(self):
        video = store.create_video("沒有指定資料夾", None, owner=OWNER)
        self.assertEqual(video["folder_id"], self.folder["id"])

    def test_a_new_owner_gets_an_unsorted_folder_on_demand(self):
        video = store.create_video("第一個影片", None, owner="new@example.com")
        self.assertEqual(store.get_folder(video["folder_id"], owner="new@example.com")["name"], "未分類")


class DeleteFolderTests(LibraryTestCase):
    def make_archived_folder(self):
        self.archived = store.create_folder("要刪除", owner=OWNER)
        return self.archived

    def prepare(self):
        self.make_archived_folder()
        video = self.make_video("刪除我", folder_id=self.archived["id"],
                                media_key="local/current.mp4", filename="a.mp4", duration_ms=1000)
        store.replace_segments(video["id"], [{"start_ms": 0, "end_ms": 500, "source_text": "a"}])
        store.replace_segments(video["id"], [{"start_ms": 0, "end_ms": 500, "source_text": "b"}])
        store.save_reading_assets(video["id"], {"intro_zh": "簡介"})
        job = store.create_processing_job(video["id"], owner=OWNER)
        store.claim_processing_job(job["id"], "worker:1:x", 60)
        store.finish_processing_job(job["id"], "worker:1:x", "failed", error="boom")
        store.update_folder(self.archived["id"], {"archived": True}, owner=OWNER)
        return video, job

    def test_the_whole_folder_scope_is_removed(self):
        video, job = self.prepare()
        summary = store.delete_folder(self.archived["id"], owner=OWNER)
        self.assertEqual(summary["video_count"], 1)
        self.assertEqual(summary["segment_count"], 1)
        self.assertEqual(summary["version_count"], 1)
        self.assertEqual(summary["reading_asset_count"], 1)
        self.assertEqual(summary["job_count"], 1)
        self.assertIn("local/current.mp4", summary["media_keys"])
        self.assertIsNone(store.get_folder(self.archived["id"], owner=OWNER))
        self.assertIsNone(store.get_video(video["id"], owner=OWNER))
        self.assertIsNone(store.get_processing_job(job["id"], owner=OWNER))
        self.assertEqual(store.list_segments(video["id"]), [])
        self.assertEqual(store.get_reading_assets(video["id"]), {})
        self.assertEqual(store.list_job_events(job["id"]), [])

    def test_retired_media_assets_are_reported_for_cleanup(self):
        self.make_archived_folder()
        video = self.make_video("換過來源", folder_id=self.archived["id"])
        store.replace_media(video["id"], "old.mp4", "local/old.mp4", "video/mp4")
        store.replace_media(video["id"], "new.mp4", "local/new.mp4", "video/mp4")
        store.update_folder(self.archived["id"], {"archived": True}, owner=OWNER)
        summary = store.delete_folder(self.archived["id"], owner=OWNER)
        self.assertEqual(set(summary["media_keys"]), {"local/old.mp4", "local/new.mp4"})

    def test_a_folder_that_is_not_archived_is_kept(self):
        video = self.make_video("還在用")
        with self.assertRaises(ValueError) as caught:
            store.delete_folder(self.folder["id"], owner=OWNER)
        self.assertIn("封存", str(caught.exception))
        self.assertIsNotNone(store.get_video(video["id"], owner=OWNER))
        self.assertIsNotNone(store.get_folder(self.folder["id"], owner=OWNER))

    def test_another_owner_cannot_delete_the_folder(self):
        self.prepare()
        self.assertIsNone(store.delete_folder(self.archived["id"], owner=OTHER_OWNER))
        self.assertIsNotNone(store.get_folder(self.archived["id"], owner=OWNER))

    def test_deleting_an_unknown_folder_returns_none(self):
        self.assertIsNone(store.delete_folder("0" * 36, owner=OWNER))

    def test_other_videos_survive(self):
        self.prepare()
        keeper = self.make_video("保留")
        store.delete_folder(self.archived["id"], owner=OWNER)
        self.assertIsNotNone(store.get_video(keeper["id"], owner=OWNER))


class LibraryRouteTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.folder = store.create_folder("課程", owner=OWNER)
        self.other_folder = store.create_folder("其他", owner=OWNER)
        self.first = store.create_video("深度學習導論", self.folder["id"], owner=OWNER)
        self.second = store.create_video("烹飪基礎", self.other_folder["id"], owner=OWNER)
        store.update_video(self.first["id"], {"tags": ["ml", "字幕"]}, owner=OWNER)
        store.update_video(self.second["id"], {"tags": ["字幕"]}, owner=OWNER)

    def test_the_video_list_reports_the_matching_total(self):
        status, payload = self.request("GET", "/api/videos")
        self.assertEqual(status, 200)
        self.assertEqual(payload["total"], 2)
        self.assertEqual(len(payload["videos"]), 2)
        tags = {video["id"]: video["tags"] for video in payload["videos"]}
        self.assertEqual(tags[self.first["id"]], ["ml", "字幕"])
        self.assertEqual(tags[self.second["id"]], ["字幕"])

    def test_search_and_tag_filters_reach_the_store(self):
        status, payload = self.request("GET", f"/api/videos?q={quote('深度')}")
        self.assertEqual(status, 200)
        self.assertEqual([video["id"] for video in payload["videos"]], [self.first["id"]])
        self.assertEqual(payload["total"], 1)
        status, payload = self.request("GET", f"/api/videos?q={quote('課程')}")
        self.assertEqual(payload["videos"], [])
        status, payload = self.request("GET", "/api/videos?tags=ml")
        self.assertEqual([video["id"] for video in payload["videos"]], [self.first["id"]])
        status, payload = self.request("GET", f"/api/videos?tags=ml,{quote('字幕')}")
        self.assertEqual([video["id"] for video in payload["videos"]], [self.first["id"]])
        status, payload = self.request("GET", f"/api/videos?tags=ml,{quote('字幕')}&tag_mode=or")
        self.assertEqual(len(payload["videos"]), 2)
        status, payload = self.request("GET", "/api/videos?tags=ml&tag_mode=xor")
        self.assertEqual(status, 400)
        status, payload = self.request("GET", "/api/videos?tags=,,,")
        self.assertEqual(len(payload["videos"]), 2)

    def test_paging_parameters_are_validated(self):
        status, payload = self.request("GET", "/api/videos?limit=1")
        self.assertEqual(len(payload["videos"]), 1)
        self.assertEqual(payload["total"], 2)
        status, payload = self.request("GET", "/api/videos?limit=1&offset=1")
        self.assertEqual(len(payload["videos"]), 1)
        status, payload = self.request("GET", "/api/videos?limit=abc")
        self.assertEqual(status, 400)

    def test_tags_are_saved_through_the_video_endpoint(self):
        status, payload = self.request(
            "PUT", f"/api/videos/{self.first['id']}", {"tags": ["新標籤", "ml"]},
        )
        self.assertEqual(status, 200)
        self.assertEqual(payload["video"]["tags"], ["新標籤", "ml"])
        status, payload = self.request("PUT", f"/api/videos/{self.first['id']}", {"tags": "不是清單"})
        self.assertEqual(status, 400)

    def test_folder_summaries_are_exposed(self):
        status, payload = self.request("GET", "/api/folders")
        self.assertEqual(status, 200)
        folder = [item for item in payload["folders"] if item["id"] == self.folder["id"]][0]
        self.assertEqual(folder["video_count"], 1)
        self.assertIn("total_duration_ms", folder)
        self.assertIn("updated_at", folder)

    def test_deleting_a_folder_requires_archiving_first(self):
        status, payload = self.request("DELETE", f"/api/folders/{self.folder['id']}")
        self.assertEqual(status, 409)
        self.assertIn("封存", payload["error"])
        store.update_folder(self.folder["id"], {"archived": True}, owner=OWNER)
        status, payload = self.request("DELETE", f"/api/folders/{self.folder['id']}")
        self.assertEqual(status, 200)
        self.assertTrue(payload["deleted"])
        self.assertEqual(payload["video_count"], 1)
        self.assertIsNone(store.get_folder(self.folder["id"], owner=OWNER))
        status, payload = self.request("GET", "/api/videos")
        self.assertEqual([video["id"] for video in payload["videos"]], [self.second["id"]])

    def test_deleting_a_folder_removes_its_media_objects(self):
        self.storage.objects["local/first.mp4"] = b"bytes"
        store.update_video(self.first["id"], {"media_key": "local/first.mp4"}, owner=OWNER)
        store.update_folder(self.folder["id"], {"archived": True}, owner=OWNER)
        status, payload = self.request("DELETE", f"/api/folders/{self.folder['id']}")
        self.assertEqual(status, 200)
        self.assertEqual(payload["media_removed"], 1)
        self.assertNotIn("local/first.mp4", self.storage.objects)
        self.assertIn("local/first.mp4", self.storage.deleted)

    def test_a_running_job_blocks_the_folder_delete(self):
        store.update_video(
            self.first["id"], {"media_key": "local/first.mp4", "filename": "a.mp4"}, owner=OWNER,
        )
        job = store.create_processing_job(self.first["id"], owner=OWNER)
        store.claim_processing_job(job["id"], "worker:1:x", 600)
        store.update_folder(self.folder["id"], {"archived": True}, owner=OWNER)
        status, payload = self.request("DELETE", f"/api/folders/{self.folder['id']}")
        self.assertEqual(status, 409)
        self.assertIn("背景處理", payload["error"])
        self.assertIsNotNone(store.get_folder(self.folder["id"], owner=OWNER))

    def test_a_foreign_or_unknown_folder_is_not_found(self):
        foreign = store.create_folder("別人的", owner=OTHER_OWNER)
        store.update_folder(foreign["id"], {"archived": True}, owner=OTHER_OWNER)
        status, _ = self.request("DELETE", f"/api/folders/{foreign['id']}")
        self.assertEqual(status, 404)
        status, _ = self.request("DELETE", "/api/folders/not-a-folder-id")
        self.assertEqual(status, 404)
        status, _ = self.request("DELETE", f"/api/folders/{'0' * 36}")
        self.assertEqual(status, 404)
        self.assertIsNotNone(store.get_folder(foreign["id"], owner=OTHER_OWNER))

    def test_job_logs_can_be_downloaded_as_text(self):
        store.update_video(
            self.first["id"], {"media_key": "local/first.mp4", "filename": "a.mp4"}, owner=OWNER,
        )
        job = store.create_processing_job(self.first["id"], owner=OWNER)
        store.add_job_event(job["id"], "開始轉錄。", stage="轉錄語音")
        status, body = self.download(f"/api/jobs/{job['id']}/logs?download=1")
        self.assertEqual(status, 200)
        self.assertIn(f"# Vidora job {job['id']}", body)
        self.assertIn("開始轉錄。", body)
        self.assertIn("kind: pipeline", body)

    def test_a_downloaded_log_includes_the_full_error_detail(self):
        job = store.create_processing_job(self.first["id"], owner=OWNER)
        store.add_job_event(job["id"], "翻譯服務未依序回傳所有字幕。", level="error")
        store.add_job_event(
            job["id"],
            "TranslationFormatError: 缺少 id：3\n\nTraceback：\nline one\nline two",
            level="detail",
            stage="錯誤詳細資料",
            max_bytes=store.MAX_JOB_DETAIL_BYTES,
        )
        status, body = self.download(f"/api/jobs/{job['id']}/logs?download=1")
        self.assertEqual(status, 200)
        self.assertIn("[error]", body)
        self.assertIn("[detail] 錯誤詳細資料 TranslationFormatError: 缺少 id：3", body)
        self.assertIn("Traceback：\nline one\nline two", body)

    def test_a_foreign_job_log_is_not_downloadable(self):
        job = store.create_processing_job(self.first["id"], owner=OWNER)
        with store.connect() as db:
            db.execute("UPDATE processing_jobs SET owner = ? WHERE id = ?", (OTHER_OWNER, job["id"]))
        status, _ = self.download(f"/api/jobs/{job['id']}/logs?download=1")
        self.assertEqual(status, 404)

    def download(self, path):
        request = urllib.request.Request(self.base_url + path, method="GET")
        try:
            with urllib.request.urlopen(request, timeout=10) as response:
                return response.status, response.read().decode("utf-8")
        except urllib.error.HTTPError as error:
            body = error.read()
            return error.code, body.decode("utf-8", "replace")

    def test_the_page_and_its_assets_are_served(self):
        status, content_type, body = self.get_text("/workspace")
        self.assertEqual(status, 200)
        self.assertIn("text/html", content_type)
        self.assertIn('id="jobCenterDialog"', body)
        self.assertIn('id="tagEditor"', body)
        status, content_type, body = self.get_text("/static/app.js")
        self.assertEqual(status, 200)
        self.assertIn("javascript", content_type)
        self.assertIn("openJobCenter", body)
        status, content_type, body = self.get_text("/static/app.css")
        self.assertEqual(status, 200)
        self.assertIn("text/css", content_type)
        self.assertIn(".job-row", body)

    def test_a_missing_static_file_is_not_found(self):
        status, _, _ = self.get_text("/static/nope.js")
        self.assertEqual(status, 404)

    def test_the_served_page_reports_the_running_version(self):
        status, _, body = self.get_text("/workspace")
        self.assertEqual(status, 200)
        self.assertIn(f"v{app_version()}", body)
        self.assertNotIn("__VIDORA_VERSION__", body)

    def test_the_json_log_view_stays_json(self):
        job = store.create_processing_job(self.first["id"], owner=OWNER)
        status, payload = self.request("GET", f"/api/jobs/{job['id']}/logs")
        self.assertEqual(status, 200)
        self.assertIn("job", payload)
        self.assertIn("events", payload)
