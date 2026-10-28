import json
import unittest
from concurrent.futures import ThreadPoolExecutor
from unittest import mock

from vidora import ai, chapters, jobs, migrations, server, store
from .helpers import StoreTestCase


PROVIDER = {"model": "chapter-model", "api_key": "chapter-test-key", "base_url": "https://provider.invalid/v1"}
WORKER = "chapter-worker:123:one"


def seed_chapter_video(owner="local"):
    video = store.create_video("Chapter video", owner=owner)
    store.replace_media(video["id"], "video.mp4", f"{video['id']}/video.mp4", "video/mp4")
    store.update_video(video["id"], {"duration_ms": 10000}, owner=owner)
    store.replace_segments(video["id"], [
        {"start_ms": 1000, "end_ms": 3000, "source_text": "An introduction supported by speech."},
        {"start_ms": 4000, "end_ms": 6500, "source_text": "A new topic about the project."},
        {"start_ms": 7000, "end_ms": 9000, "source_text": "The project conclusion."},
    ], owner=owner)
    return store.get_video(video["id"], with_segments=True, owner=owner)


def values(title="Introduction"):
    return [{"id": "intro", "title": title, "points": [], "start_ms": 0, "end_ms": 4000},
            {"id": "project", "title": "Project", "points": ["Supported point"], "start_ms": 4000, "end_ms": 10000}]


def reply_for(cues, title="Topic"):
    return {"chapters": [{"title": title, "start_segment_id": cues[0]["segment_id"],
                           "end_segment_id": cues[-1]["segment_id"],
                           "points": [{"text": "Supported point", "segment_ids": [cues[-1]["segment_id"]]}]}]}


class ChapterSchemaTests(unittest.TestCase):
    def test_normalizes_text_preserves_ids_and_allows_empty_points(self):
        data = values("  Introduction  ")
        result = chapters.validate(data, 10000)
        self.assertEqual(result[0]["title"], "Introduction")
        self.assertEqual([item["id"] for item in result], ["intro", "project"])
        self.assertEqual(result[0]["points"], [])
        self.assertEqual(sum(item["end_ms"] - item["start_ms"] for item in result), 10000)
        self.assertEqual(data[0]["title"], "  Introduction  ")

    def test_exact_title_point_and_count_limits(self):
        data = values("名" * 160)
        data[0]["points"] = ["點" * 500] * 5
        self.assertEqual(chapters.validate(data, 10000), data)

    def test_one_millisecond_minimum_and_exactly_200_chapter_limit(self):
        tiny = [{"id": "tiny", "title": "Short video", "points": [], "start_ms": 0, "end_ms": 1}]
        self.assertEqual(chapters.validate(tiny, 1), tiny)
        maximum = [{"id": str(index), "title": "Topic", "points": [],
                    "start_ms": index, "end_ms": index + 1} for index in range(200)]
        self.assertEqual(chapters.validate(maximum, 200), maximum)
        maximum.append({"id": "200", "title": "Topic", "points": [], "start_ms": 200, "end_ms": 201})
        with self.assertRaises(ValueError):
            chapters.validate(maximum, 201)

    def test_rejects_malformed_schema_and_coverage_without_coercion(self):
        invalid = [None, {}, [], "bad", [None]]
        for key, value in (("title", ""), ("title", "x" * 161), ("title", "x\x00"),
                           ("points", ["x" * 501]), ("points", ["x"] * 6), ("points", [""]),
                           ("points", "text"), ("id", "bad id"), ("id", "x" * 81),
                           ("start_ms", True), ("start_ms", 1), ("end_ms", 4000.0),
                           ("end_ms", -1), ("end_ms", 0), ("end_ms", 10001)):
            data = values()
            data[0][key] = value
            invalid.append(data)
        for change in (lambda data: data[1].update(id="intro"),
                       lambda data: data[1].update(start_ms=4001),
                       lambda data: data[1].update(start_ms=3999),
                       lambda data: data[1].update(end_ms=9999),
                       lambda data: data[0].update(unexpected=True),
                       lambda data: data.reverse()):
            data = values()
            change(data)
            invalid.append(data)
        for data in invalid:
            with self.subTest(data=data), self.assertRaises(ValueError):
                chapters.validate(data, 10000)
        for duration in (0, -1, True, 10000.0):
            with self.subTest(duration=duration), self.assertRaises(ValueError):
                chapters.validate(values(), duration)
        for expected in (None, True, -1, "0", 0.0):
            with self.subTest(expected=expected), self.assertRaises(ValueError):
                chapters.revision(expected)

    def test_transcript_requires_text_and_real_timing(self):
        for data in ([], [{"id": 1, "start_ms": 0, "end_ms": 5, "source_text": ""}],
                     [{"id": 1, "start_ms": 5, "end_ms": 5, "source_text": "x"}],
                     [{"id": 1, "start_ms": 100, "end_ms": 110, "source_text": "x"}]):
            with self.subTest(data=data), self.assertRaises(ValueError):
                chapters.timed_segments(data, 100)

    def cues(self):
        return [{"segment_id": number, "start_ms": number * 1000, "end_ms": number * 1000 + 500,
                 "text": "Spoken topic " + str(number)} for number in range(1, 4)]

    def test_structured_parser_requires_exact_partition_and_local_evidence(self):
        cues = self.cues()
        self.assertEqual(chapters.parse_generation(reply_for(cues), cues)[0]["points"], ["Supported point"])
        invalid = [[], {}, {"chapters": []}]
        for key, value in (("start_segment_id", 2), ("start_segment_id", True),
                           ("end_segment_id", 2), ("end_segment_id", 99),
                           ("points", ["uncited"]), ("points", [{"text": "x", "segment_ids": []}]),
                           ("points", [{"text": "x", "segment_ids": [99]}])):
            data = reply_for(cues)
            data["chapters"][0][key] = value
            invalid.append(data)
        for data in invalid:
            with self.subTest(data=data), self.assertRaises(ValueError):
                chapters.parse_generation(data, cues)
        two = {"chapters": reply_for(cues[:1])["chapters"] + reply_for(cues[1:])["chapters"]}
        two["chapters"][0]["points"][0]["segment_ids"] = [2]
        with self.assertRaises(ValueError):
            chapters.parse_generation(two, cues)

    def test_ai_uses_cue_times_covers_silence_and_handles_fenced_json(self):
        cues = [dict(cue, start_ms=cue["segment_id"] * 5000, end_ms=cue["segment_id"] * 5000 + 1000)
                for cue in self.cues()]
        data = {"chapters": reply_for(cues[:1], "Opening")["chapters"] + reply_for(cues[1:], "Project")["chapters"]}
        segments = [{"id": cue["segment_id"], "start_ms": cue["start_ms"], "end_ms": cue["end_ms"],
                     "source_text": cue["text"]} for cue in cues]
        with mock.patch.object(ai, "complete", return_value="```json\n" + json.dumps(data) + "\n```") as complete:
            result = ai.generate_chapters(segments, 20000, provider=PROVIDER)
        self.assertEqual([(item["start_ms"], item["end_ms"]) for item in result], [(0, 10000), (10000, 20000)])
        self.assertTrue(all(item["id"] for item in result))
        self.assertEqual(len({item["id"] for item in result}), 2)
        self.assertEqual(complete.call_args.kwargs["provider"], PROVIDER)
        self.assertTrue(complete.call_args.kwargs["json_mode"])

    def test_long_transcript_sends_late_cues_and_merges_transport_boundaries(self):
        seen, merges = [], []
        segments = [{"id": number, "start_ms": number * 1000, "end_ms": number * 1000 + 500,
                     "source_text": "Topic " + str(number) + " " + "x" * 200} for number in range(1, 21)]

        def complete(messages, **kwargs):
            data = json.loads(messages[-1]["content"])
            if "transcript" in data:
                seen.extend(cue["segment_id"] for cue in data["transcript"])
                return json.dumps(reply_for(data["transcript"]))
            merges.append(data)
            return '{"merge":true}'

        with mock.patch.object(chapters, "CHUNK_BUDGET", 800), mock.patch.object(ai, "complete", side_effect=complete):
            result = ai.generate_chapters(segments, 30000, provider=PROVIDER)
        self.assertEqual(seen, list(range(1, 21)))
        self.assertGreater(len(merges), 1)
        self.assertEqual(len(result), 1)
        self.assertEqual((result[0]["start_ms"], result[0]["end_ms"]), (0, 30000))
        self.assertLessEqual(len(result[0]["points"]), 5)

    def test_transport_boundary_is_not_merged_when_topics_differ(self):
        segments = [{"id": number, "start_ms": number * 5000, "end_ms": number * 5000 + 500,
                     "source_text": "x" * 800} for number in range(1, 4)]

        def complete(messages, **kwargs):
            payload = json.loads(messages[-1]["content"])
            return json.dumps(reply_for(payload["transcript"])) if "transcript" in payload else '{"merge":false}'

        with mock.patch.object(chapters, "CHUNK_BUDGET", 100), mock.patch.object(ai, "complete", side_effect=complete):
            result = ai.generate_chapters(segments, 25000, provider=PROVIDER)
        self.assertEqual([value["start_ms"] for value in result], [0, 10000, 15000])
        self.assertEqual(result[-1]["end_ms"], 25000)

    def test_simultaneous_cues_merge_instead_of_creating_zero_length_chapters(self):
        segments = [{"id": number, "start_ms": 0, "end_ms": 1000, "source_text": "Speaker " + str(number)}
                    for number in range(1, 3)]
        cues = chapters.timed_segments(segments, 2000)
        response = {"chapters": reply_for(cues[:1])["chapters"] + reply_for(cues[1:])["chapters"]}
        with mock.patch.object(ai, "complete", return_value=json.dumps(response)):
            result = ai.generate_chapters(segments, 2000, provider=PROVIDER)
        self.assertEqual(len(result), 1)
        self.assertEqual((result[0]["start_ms"], result[0]["end_ms"]), (0, 2000))

    def test_late_chunk_and_malformed_merge_failures_are_not_truncated_success(self):
        segments = [{"id": number, "start_ms": number * 1000, "end_ms": number * 1000 + 500,
                     "source_text": "Topic " + str(number)} for number in range(1, 4)]
        first, second = [reply_for(chapters.timed_segments([segment], 5000)) for segment in segments[:2]]
        with mock.patch.object(chapters, "CHUNK_BUDGET", 1):
            for effects in ([json.dumps(first), RuntimeError("Late chunk failed")],
                            [json.dumps(first), json.dumps(second), '{"merge":"yes"}']):
                with self.subTest(effects=effects), mock.patch.object(ai, "complete", side_effect=effects):
                    with self.assertRaises((ValueError, RuntimeError)):
                        ai.generate_chapters(segments, 5000, provider=PROVIDER)

    def test_provider_and_malformed_responses_never_become_dummy_success(self):
        segments = [{"id": 1, "start_ms": 0, "end_ms": 10, "source_text": "Spoken"}]
        for response in ("not json", '{"chapters":[]}', '{"chapters":[{}]}'):
            with self.subTest(response=response), mock.patch.object(ai, "complete", return_value=response):
                with self.assertRaises(ValueError):
                    ai.generate_chapters(segments, 20, provider=PROVIDER)
        with mock.patch.object(ai, "complete", side_effect=RuntimeError("Provider failed")):
            with self.assertRaisesRegex(RuntimeError, "Provider failed"):
                ai.generate_chapters(segments, 20, provider=PROVIDER)

    def test_cancellation_checked_after_provider_before_return(self):
        segments = [{"id": 1, "start_ms": 0, "end_ms": 10, "source_text": "Spoken"}]
        check = mock.Mock(side_effect=[None, jobs.JobCancelled("Stop")])
        with mock.patch.object(ai, "complete", return_value=json.dumps(reply_for(self.cues()[:1]))):
            with self.assertRaises(jobs.JobCancelled):
                ai.generate_chapters(segments, 20, check=check, provider=PROVIDER)


class ChapterAINormalizationTests(unittest.TestCase):
    def generate(self, boundaries, point_count=1, budget=10 ** 8):
        segments = [{"id": index + 1, "start_ms": start, "end_ms": boundaries[index + 1],
                     "source_text": "Spoken topic " + str(index + 1)}
                    for index, start in enumerate(boundaries[:-1])]
        self.seen = []

        def complete(messages, **kwargs):
            payload = json.loads(messages[-1]["content"])
            if "transcript" not in payload:
                return '{"merge":false}'
            values = []
            for cue in payload["transcript"]:
                identity = cue["segment_id"]
                self.seen.append(identity)
                values.append({"title": "Topic " + str(identity), "start_segment_id": identity,
                               "end_segment_id": identity,
                               "points": [{"text": f"Point {identity}.{number + 1}", "segment_ids": [identity]}
                                          for number in range(point_count)]})
            return json.dumps({"chapters": values})

        with mock.patch.object(chapters, "CHUNK_BUDGET", budget), mock.patch.object(ai, "complete", side_effect=complete):
            result = ai.generate_chapters(segments, boundaries[-1], provider=PROVIDER)
        self.assertEqual(self.seen, list(range(1, len(boundaries))))
        self.assertEqual(chapters.validate(result, boundaries[-1]), result)
        for value in result:
            self.assertGreaterEqual(value["end_ms"] - value["start_ms"], min(5000, boundaries[-1]))
            for point in value["points"]:
                source_id = int(point.split()[1].split(".")[0])
                self.assertLessEqual(value["start_ms"], boundaries[source_id - 1])
                self.assertLess(boundaries[source_id - 1], value["end_ms"])
        return result

    def test_short_opening_merges_forward_and_keeps_the_main_topic_title(self):
        result = self.generate([0, 1000, 8000, 15000])
        self.assertEqual([(value["start_ms"], value["end_ms"]) for value in result], [(0, 8000), (8000, 15000)])
        self.assertEqual(result[0]["title"], "Topic 2")
        self.assertEqual(result[0]["points"], ["Point 1.1", "Point 2.1"])

    def test_short_middle_merges_backward_without_changing_following_boundaries(self):
        result = self.generate([0, 7000, 8000, 15000])
        self.assertEqual([(value["start_ms"], value["end_ms"]) for value in result], [(0, 8000), (8000, 15000)])
        self.assertEqual(result[0]["title"], "Topic 1")
        self.assertEqual(result[0]["points"], ["Point 1.1", "Point 2.1"])

    def test_short_ending_merges_backward_and_keeps_its_supported_points(self):
        result = self.generate([0, 7000, 14000, 15000])
        self.assertEqual([(value["start_ms"], value["end_ms"]) for value in result], [(0, 7000), (7000, 15000)])
        self.assertEqual(result[-1]["title"], "Topic 2")
        self.assertEqual(result[-1]["points"], ["Point 2.1", "Point 3.1"])

    def test_consecutive_short_topics_group_without_collapsing_the_whole_video(self):
        result = self.generate([0, 7000, 8000, 9000, 10000, 11000, 12000, 19000])
        self.assertEqual([(value["start_ms"], value["end_ms"]) for value in result],
                         [(0, 7000), (7000, 12000), (12000, 19000)])
        self.assertEqual(result[1]["points"], [f"Point {identity}.1" for identity in range(2, 7)])

    def test_entire_video_below_five_seconds_is_one_chapter_including_one_millisecond_video(self):
        for boundaries in ([0, 1], [0, 1000, 2000, 4999]):
            with self.subTest(boundaries=boundaries):
                result = self.generate(boundaries)
                self.assertEqual(len(result), 1)
                self.assertEqual((result[0]["start_ms"], result[0]["end_ms"]), (0, boundaries[-1]))
                self.assertEqual(result[0]["points"], [f"Point {identity}.1" for identity in range(1, len(boundaries))])

    def test_exactly_five_second_topics_are_retained_and_empty_points_are_not_fabricated(self):
        result = self.generate([0, 5000, 10000])
        self.assertEqual(len(result), 2)
        self.assertEqual(chapters.MIN_AI_CHAPTER_MS, 5000)
        result = self.generate([0, 1000, 8000], point_count=0)
        self.assertEqual(len(result), 1)
        self.assertEqual(result[0]["points"], [])

    def test_merge_limits_points_to_five_with_supported_content_from_both_topics(self):
        result = self.generate([0, 7000, 8000, 15000], point_count=5)
        self.assertEqual(len(result[0]["points"]), 5)
        self.assertTrue(any(point.startswith("Point 1.") for point in result[0]["points"]))
        self.assertTrue(any(point.startswith("Point 2.") for point in result[0]["points"]))
        self.assertIn("Point 2.5", result[0]["points"])

    def test_more_than_200_short_drafts_process_all_cues_before_normalizing_across_chunks(self):
        boundaries = list(range(0, 206000, 1000))
        for budget in (1, 10 ** 8):
            with self.subTest(budget=budget):
                result = self.generate(boundaries, budget=budget)
                self.assertEqual(len(result), 41)
                self.assertEqual([point for value in result for point in value["points"]],
                                 [f"Point {identity}.1" for identity in range(1, 206)])
                self.assertEqual(result[-1]["end_ms"], 205000)

    def test_remaining_count_limit_fails_after_all_cues_instead_of_truncating_the_ending(self):
        with self.assertRaises(ValueError):
            self.generate(list(range(0, 1030000, 5000)), budget=1)
        self.assertEqual(self.seen, list(range(1, 206)))


class ChapterPersistenceTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = seed_chapter_video()
        self.video_id = self.video["id"]

    def test_empty_contract_does_not_trigger_ai_and_is_owner_scoped(self):
        with mock.patch.object(ai, "complete") as complete:
            result = store.get_chapters(self.video_id, owner="local")
        self.assertEqual(result["revision"], 0)
        self.assertEqual(result["chapters"], [])
        self.assertFalse(result["needs_update"])
        self.assertFalse(result["manually_edited"])
        self.assertIsNone(result["updated_at"])
        self.assertIsInstance(result["source_version"], str)
        complete.assert_not_called()
        self.assertIsNone(store.get_chapters(self.video_id, owner="other"))
        self.assertIsNone(store.save_chapters(self.video_id, values(), 0, owner="other"))
        self.assertIsNone(store.list_chapter_revisions(self.video_id, owner="other"))

    def test_manual_one_millisecond_chapter_is_saved_without_ai_normalization(self):
        manual = values()
        manual[0]["end_ms"] = 1
        manual[1]["start_ms"] = 1
        saved = store.save_chapters(self.video_id, manual, 0, owner="local")
        self.assertEqual(saved["chapters"], manual)
        self.assertTrue(saved["manually_edited"])
        self.assertEqual(store.get_chapters(self.video_id)["chapters"][0]["end_ms"], 1)

    def test_manual_edit_split_merge_ids_and_immutable_history(self):
        first = store.save_chapters(self.video_id, values(), 0, owner="local")
        split = values()
        split[1]["end_ms"] = 7000
        split.append({"id": "new-split", "title": "Conclusion", "points": [], "start_ms": 7000, "end_ms": 10000})
        second = store.save_chapters(self.video_id, split, 1, owner="local")
        merged = [dict(split[0], end_ms=10000)]
        third = store.save_chapters(self.video_id, merged, 2, owner="local")
        self.assertEqual([first["revision"], second["revision"], third["revision"]], [1, 2, 3])
        self.assertTrue(third["manually_edited"])
        self.assertEqual([item["id"] for item in second["chapters"]], ["intro", "project", "new-split"])
        history = store.list_chapter_revisions(self.video_id, owner="local")
        self.assertEqual([item["chapters"] for item in history], [merged, split, values()])

    def test_concurrent_whole_list_writes_only_one_wins(self):
        def save(title):
            try:
                return store.save_chapters(self.video_id, values(title), 0, owner="local")["revision"]
            except chapters.ChapterConflict:
                return "conflict"

        with ThreadPoolExecutor(max_workers=2) as pool:
            results = list(pool.map(save, ["one", "two"]))
        self.assertCountEqual(results, [1, "conflict"])
        self.assertEqual(len(store.list_chapter_revisions(self.video_id)), 1)

    def test_invalid_save_is_atomic_and_keeps_previous_revision(self):
        first = store.save_chapters(self.video_id, values(), 0)
        invalid = values()
        invalid[1]["start_ms"] += 1
        with self.assertRaises(ValueError):
            store.save_chapters(self.video_id, invalid, 1)
        with self.assertRaises(chapters.ChapterConflict):
            store.save_chapters(self.video_id, values(), 0)
        self.assertEqual(store.get_chapters(self.video_id), first)

    def test_subtitle_and_duration_edits_stale_and_manual_save_keeps_provenance(self):
        first = store.save_chapters(self.video_id, values(), 0)
        store.update_segment(self.video_id, self.video["segments"][0]["id"], {"source_text": "Changed"}, owner="local")
        stale = store.get_chapters(self.video_id)
        self.assertTrue(stale["needs_update"])
        edited = store.save_chapters(self.video_id, values("Edited"), 1)
        self.assertTrue(edited["needs_update"])
        self.assertEqual(edited["source_revision"], first["source_revision"])
        store.update_video(self.video_id, {"duration_ms": 11000})
        data = values()
        data[-1]["end_ms"] = 11000
        self.assertTrue(store.save_chapters(self.video_id, data, 2)["needs_update"])

    def test_source_replacement_keeps_old_results_and_marks_stale(self):
        first = store.save_chapters(self.video_id, values(), 0)
        store.replace_media(self.video_id, "replacement.mp4", "replacement.mp4", "video/mp4")
        result = store.get_chapters(self.video_id)
        self.assertTrue(result["needs_update"])
        self.assertEqual(result["chapters"], first["chapters"])
        self.assertEqual(result["source_version"], first["source_version"])

    def test_source_url_changes_also_mark_saved_results_stale(self):
        saved = store.save_chapters(self.video_id, values(), 0, owner="local")
        store.update_video(self.video_id, {"source_url": "https://example.org/changed-video"}, owner="local")
        changed = store.get_chapters(self.video_id)
        self.assertTrue(changed["needs_update"])
        self.assertEqual(changed["chapters"], saved["chapters"])

    def test_database_history_cascades_only_when_video_deleted(self):
        store.save_chapters(self.video_id, values(), 0)
        store.delete_video(self.video_id, owner="local")
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM video_chapter_revisions").fetchone()[0], 0)


class ChapterMigrationTests(StoreTestCase):
    def test_upgrade_preserves_existing_video_transcript_share_and_grant_with_default_off(self):
        previous_path = self.data_dir / "previous.sqlite3"
        previous = tuple(migration for migration in migrations.MIGRATIONS if migration[0] < 38)
        with mock.patch.object(store, "DB_PATH", previous_path):
            with mock.patch.multiple(migrations, MIGRATIONS=previous, LATEST_VERSION=37):
                store.initialize()
            video = seed_chapter_video()
            with store.connect() as db:
                db.execute("INSERT INTO video_shares(id, video_id, owner, token_hash, source_version, created_at) "
                           "VALUES ('legacy-share', ?, 'local', 'legacy-token-hash', 1, 1)", (video["id"],))
                db.execute("INSERT INTO share_views(session_hash, share_id, created_at, expires_at) "
                           "VALUES ('legacy-session-hash', 'legacy-share', 1, 2147483647)")
            store.initialize()
            self.assertEqual(store.get_video(video["id"], with_segments=True)["segments"], video["segments"])
            self.assertEqual(store.get_chapters(video["id"])["revision"], 0)
            with store.connect() as db:
                self.assertEqual(migrations.current_version(db), migrations.LATEST_VERSION)
                self.assertEqual(db.execute("SELECT allow_chapters FROM video_shares WHERE id = 'legacy-share'").fetchone()[0], 0)
                self.assertEqual(db.execute("SELECT COUNT(*) FROM share_views").fetchone()[0], 1)
                self.assertEqual(db.execute("SELECT COUNT(*) FROM video_chapter_revisions").fetchone()[0], 0)


class ChapterJobTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = seed_chapter_video()
        self.video_id = self.video["id"]
        self.old = store.save_chapters(self.video_id, values("Keep me"), 0, owner="local")
        self.service = jobs.JobService(concurrency=1, handlers={"chapters": server._run_video_job}, logger=lambda text: None)

    def make_job(self, **params):
        return store.create_processing_job(self.video_id, owner="local", kind="chapters",
                                           params={"expected_revision": 1, "overwrite_confirmed": True, **params})

    def run_job(self, job, effect=None):
        with mock.patch.object(ai, "has_api_key", return_value=True), mock.patch.object(ai, "chat_provider", return_value=PROVIDER):
            with mock.patch.object(ai, "generate_chapters", side_effect=effect, return_value=values("Generated")) as generate:
                result = self.service.run_job(job["id"])
        return result, generate

    def test_confirmed_job_is_normal_pollable_job_and_atomic_publish_finishes_it(self):
        job = self.make_job()
        self.assertEqual(job["kind"], "chapters")
        self.assertEqual(job["params"]["expected_revision"], 1)
        result, generate = self.run_job(job)
        self.assertEqual(result["status"], "completed")
        self.assertEqual(result["checkpoint"]["chapters_revision"], 2)
        self.assertEqual(store.list_processing_jobs(owner="local")[0]["kind"], "chapters")
        saved = store.get_chapters(self.video_id)
        self.assertEqual(saved["revision"], 2)
        self.assertFalse(saved["manually_edited"])
        self.assertFalse(saved["needs_update"])
        self.assertEqual(saved["model"], "chapter-model")
        self.assertEqual(len(generate.call_args.args[0]), 3)
        self.assertEqual(len(store.list_chapter_revisions(self.video_id)), 2)
        self.assertIsNone(self.service.run_job(job["id"]))
        self.assertEqual(store.request_job_cancel(job["id"])["status"], "completed")

    def test_overwrite_requires_confirmation_matching_revision_and_strict_boolean(self):
        for params in ({"overwrite_confirmed": False}, {"expected_revision": 0}, {"expected_revision": True},
                       {"overwrite_confirmed": "yes"}):
            with self.subTest(params=params), self.assertRaises(ValueError):
                self.make_job(**params)
        self.assertEqual(store.list_processing_jobs(), [])
        self.assertEqual(store.get_chapters(self.video_id), self.old)

    def test_failure_and_malformed_output_preserve_previous_set(self):
        for effect in (RuntimeError("Provider unavailable"), lambda *args, **kwargs: [{"title": "Malformed"}]):
            with self.subTest(effect=effect):
                job = self.make_job()
                result, _ = self.run_job(job, effect)
                self.assertEqual(result["status"], "failed")
                self.assertEqual(store.get_chapters(self.video_id), self.old)

    def test_cancel_before_start_or_during_provider_keeps_old_set(self):
        job = self.make_job()
        store.request_job_cancel(job["id"])
        result, generate = self.run_job(job)
        self.assertIsNone(result)
        generate.assert_not_called()
        job = self.make_job()

        def cancel(*args, **kwargs):
            store.request_job_cancel(job["id"])
            return values("Do not publish")

        result, _ = self.run_job(job, cancel)
        self.assertEqual(result["status"], "cancelled")
        self.assertEqual(store.get_chapters(self.video_id), self.old)

    def test_source_changes_during_provider_preserve_old_results(self):
        job = self.make_job()

        def change(*args, **kwargs):
            store.replace_media(self.video_id, "new.mp4", "new.mp4", "video/mp4")
            return values("Do not publish")

        result, _ = self.run_job(job, change)
        self.assertEqual(result["status"], "failed")
        self.assertEqual(store.get_chapters(self.video_id)["chapters"], self.old["chapters"])
        self.assertTrue(store.get_chapters(self.video_id)["needs_update"])

    def test_subtitle_change_before_worker_avoids_ai_and_stales_previous_results(self):
        job = self.make_job()
        store.update_segment(self.video_id, self.video["segments"][0]["id"], {"source_text": "Changed"})
        result, generate = self.run_job(job)
        self.assertEqual(result["status"], "failed")
        generate.assert_not_called()
        self.assertEqual(store.get_chapters(self.video_id)["revision"], 1)

    def test_concurrent_manual_edit_wins_over_ai_publication(self):
        job = self.make_job()

        def edit(*args, **kwargs):
            store.save_chapters(self.video_id, values("User edit wins"), 1)
            return values("Do not publish")

        result, _ = self.run_job(job, edit)
        self.assertEqual(result["status"], "failed")
        self.assertEqual(store.get_chapters(self.video_id)["chapters"][0]["title"], "User edit wins")
        self.assertEqual(store.get_chapters(self.video_id)["revision"], 2)

    def test_publish_rechecks_cancel_and_expired_or_replaced_lease(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER, 60)
        with self.assertRaises(jobs.JobLeaseLost):
            store.publish_chapters(job["id"], "wrong-worker", values())
        with store.connect() as db:
            db.execute("UPDATE processing_jobs SET lease_expires_at = '2000-01-01' WHERE id = ?", (job["id"],))
        with self.assertRaises(jobs.JobLeaseLost):
            store.publish_chapters(job["id"], WORKER, values())
        store.request_job_cancel(job["id"])
        with self.assertRaises(jobs.JobCancelled):
            store.publish_chapters(job["id"], WORKER, values())
        self.assertEqual(store.get_chapters(self.video_id), self.old)

    def test_atomic_publish_checks_source_hash_even_without_revision_bump(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER, 60)
        with store.connect() as db:
            db.execute("UPDATE transcript_segments SET source_text = 'external edit' WHERE video_id = ?", (self.video_id,))
        with self.assertRaises(chapters.ChapterConflict):
            store.publish_chapters(job["id"], WORKER, values())
        self.assertEqual(store.get_chapters(self.video_id)["revision"], 1)

    def test_retry_pins_confirmation_and_source_and_can_succeed(self):
        job = self.make_job()
        self.run_job(job, RuntimeError("Temporary provider failure"))
        retry = store.retry_processing_job(job["id"], owner="local")
        self.assertEqual(retry["kind"], "chapters")
        self.assertEqual(retry["params"], job["params"])
        result, _ = self.run_job(retry)
        self.assertEqual(result["status"], "completed")
        with self.assertRaises(chapters.ChapterConflict):
            store.retry_processing_job(job["id"], owner="local")

    def test_retry_after_source_change_requires_new_explicit_request(self):
        job = self.make_job()
        store.request_job_cancel(job["id"])
        store.update_segment(self.video_id, self.video["segments"][0]["id"], {"source_text": "Changed"})
        with self.assertRaises(chapters.ChapterConflict):
            store.retry_processing_job(job["id"], owner="local")
        self.assertEqual(len(store.list_processing_jobs()), 1)

    def test_regeneration_refreshes_stale_provenance_only_after_success(self):
        store.update_segment(self.video_id, self.video["segments"][0]["id"], {"source_text": "Changed"})
        self.assertTrue(store.get_chapters(self.video_id)["needs_update"])
        result, _ = self.run_job(self.make_job())
        self.assertEqual(result["status"], "completed")
        saved = store.get_chapters(self.video_id)
        self.assertFalse(saved["needs_update"])
        self.assertGreater(saved["source_revision"], self.old["source_revision"])
        self.assertTrue(store.list_chapter_revisions(self.video_id)[1]["needs_update"])

    def test_missing_timed_transcript_rejected_before_enqueuing(self):
        store.replace_segments(self.video_id, [])
        with self.assertRaises(ValueError):
            self.make_job()
        self.assertEqual(store.list_processing_jobs(), [])

    def test_cancellation_after_atomic_publication_cannot_mark_saved_job_cancelled(self):
        publish = store.publish_chapters

        def publish_and_cancel(*args, **kwargs):
            result = publish(*args, **kwargs)
            cancelled = store.request_job_cancel(args[0], owner="local")
            self.assertEqual(cancelled["status"], "completed")
            return result

        with mock.patch.object(store, "publish_chapters", side_effect=publish_and_cancel):
            result, _ = self.run_job(self.make_job())
        self.assertEqual(result["status"], "completed")
        self.assertEqual(store.get_chapters(self.video_id)["revision"], 2)

    def test_late_chunk_error_preserves_previous_set_in_real_worker(self):
        def complete(messages, **kwargs):
            payload = json.loads(messages[-1]["content"])
            cue = payload["transcript"][0]
            if cue["segment_id"] != self.video["segments"][0]["id"]:
                raise RuntimeError("Late provider failure")
            return json.dumps(reply_for(payload["transcript"]))

        with mock.patch.object(ai, "has_api_key", return_value=True), mock.patch.object(ai, "chat_provider", return_value=PROVIDER):
            with mock.patch.object(chapters, "CHUNK_BUDGET", 1), mock.patch.object(ai, "complete", side_effect=complete):
                result = self.service.run_job(self.make_job()["id"])
        self.assertEqual(result["status"], "failed")
        self.assertEqual(store.get_chapters(self.video_id), self.old)

    def test_worker_publishes_ai_short_topics_only_after_five_second_normalization(self):
        cues = chapters.timed_segments(self.video["segments"], 10000)
        payload = {"chapters": [reply_for([cue], "Topic " + str(index + 1))["chapters"][0]
                                for index, cue in enumerate(cues)]}
        response = {"choices": [{"message": {"content": json.dumps(payload)}}]}
        with mock.patch.object(ai, "has_api_key", return_value=True), mock.patch.object(ai, "chat_provider", return_value=PROVIDER):
            with mock.patch.object(ai, "_request", return_value=response):
                result = self.service.run_job(self.make_job()["id"])
        self.assertEqual(result["status"], "completed")
        saved = store.get_chapters(self.video_id)
        self.assertEqual(len(saved["chapters"]), 1)
        self.assertEqual((saved["chapters"][0]["start_ms"], saved["chapters"][0]["end_ms"]), (0, 10000))
        self.assertFalse(saved["manually_edited"])

    def test_configured_ai_and_monthly_quota_are_enforced_without_provider_call(self):
        with store.connect() as db:
            db.execute("INSERT INTO admin_users(email, monthly_limit, created_at, updated_at) VALUES (?, 0, ?, ?)",
                       ("local", store._now(), store._now()))
        job = self.make_job()
        with mock.patch.object(ai, "has_api_key", return_value=True), mock.patch.object(ai, "chat_provider", return_value=PROVIDER):
            with mock.patch.object(ai, "_request") as request:
                result = self.service.run_job(job["id"])
        self.assertEqual(result["status"], "failed")
        request.assert_not_called()
        self.assertEqual(store.get_chapters(self.video_id), self.old)
        with store.connect() as db:
            row = db.execute("SELECT operation, job_id, status FROM ai_usage WHERE job_id = ?", (job["id"],)).fetchone()
        self.assertEqual(tuple(row), ("chapters", job["id"], "blocked"))

    def test_real_structured_completion_is_accounted_and_published(self):
        job = self.make_job()
        cues = chapters.timed_segments(self.video["segments"], 10000)
        response = {"choices": [{"message": {"content": json.dumps(reply_for(cues))}}],
                    "usage": {"prompt_tokens": 50, "completion_tokens": 20}}
        with mock.patch.object(ai, "has_api_key", return_value=True), mock.patch.object(ai, "chat_provider", return_value=PROVIDER):
            with mock.patch.object(ai, "_request", return_value=response) as request:
                result = self.service.run_job(job["id"])
        self.assertEqual(result["status"], "completed")
        request.assert_called_once()
        saved = store.get_chapters(self.video_id)
        self.assertEqual([(item["start_ms"], item["end_ms"]) for item in saved["chapters"]], [(0, 10000)])
        with store.connect() as db:
            row = db.execute("SELECT operation, job_id, status FROM ai_usage WHERE job_id = ?", (job["id"],)).fetchone()
        self.assertEqual(tuple(row), ("chapters", job["id"], "success"))

    def test_guest_cannot_enqueue_private_chapter_generation(self):
        with store.connect() as db:
            db.execute("INSERT INTO admin_users(email, membership_role, created_at, updated_at) VALUES (?, 'guest', ?, ?)",
                       ("local", store._now(), store._now()))
        with self.assertRaises(ValueError):
            self.make_job()
        self.assertEqual(store.list_processing_jobs(), [])
