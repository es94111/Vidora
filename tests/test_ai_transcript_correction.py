"""AI 轉錄校正層（TT 技巧 #2／#3）與 Ask AI 搜尋關鍵字生成（#10）的測試。"""
import json
import os
import unittest
from unittest import mock

from vidora import ai, jobs, server, store

from .helpers import ApiTestCase, StoreTestCase, quiet
from .test_ask_suggestions import SUGGESTIONS

OWNER = server.LOCAL_OWNER
OTHER = "bob@example.com"


def reply(pairs):
    return json.dumps({"corrections": [{"id": pair[0], "text": pair[1]} for pair in pairs]})


def items(*texts):
    return [{"id": index + 1, "text": text} for index, text in enumerate(texts)]


class CorrectTranscriptBatchTests(unittest.TestCase):
    """每個 id 都要拿到可用的校正結果；壞回應重試，持續失敗才中斷。"""

    def correct(self, raws, *args, **kwargs):
        prompts = []

        def complete(messages, json_mode=False, provider=None):
            prompts.append(messages[1]["content"])
            return raws[min(len(prompts), len(raws)) - 1]

        with mock.patch.object(ai, "complete", side_effect=complete) as watched:
            result = ai.correct_transcript_batch(*args, **kwargs)
        return result, prompts, watched

    def test_a_cue_may_pass_through_unchanged(self):
        result, prompts, _ = self.correct([reply([(1, "原文"), (2, "另一句")])], items("原文", "另一句"), [])
        self.assertEqual(result, [{"id": 1, "text": "原文"}, {"id": 2, "text": "另一句"}])
        self.assertEqual(len(prompts), 1)

    def test_the_prompt_carries_the_dictionary_theme_and_context(self):
        result, prompts, _ = self.correct(
            [reply([(1, "修正")])], items("原句"),
            [{"source": "GidHub", "target": "GitHub"}], terms=[{"source": "repo", "target": "版本庫"}],
            theme="AI 工具教學", language="英文", preceding_context="前一段的內容",
        )
        self.assertEqual(result, [{"id": 1, "text": "修正"}])
        prompt = prompts[0]
        self.assertIn("GidHub → GitHub", prompt)
        self.assertIn("repo → 版本庫", prompt)
        self.assertIn("AI 工具教學", prompt)
        self.assertIn("英文", prompt)
        self.assertIn("前一段的內容", prompt)
        self.assertIn('"text": "原句"', prompt)

    def test_a_review_pass_compares_against_the_original(self):
        prompts = []

        def complete(messages, json_mode=False, provider=None):
            prompts.append(messages[1]["content"])
            return reply([(1, "覆核後")])

        with mock.patch.object(ai, "complete", side_effect=complete):
            result = ai.correct_transcript_batch(
                items("校正後"), [], originals={1: "原始片段"},
            )
        self.assertEqual(result, [{"id": 1, "text": "覆核後"}])
        self.assertIn("原始片段", prompts[0])
        self.assertIn("覆核", prompts[0])
        self.assertIn('"text": "校正後"', prompts[0])

    def test_missing_ids_are_requested_again(self):
        result, prompts, _ = self.correct(
            [reply([(1, "第一句")]), reply([(2, "第二句")])],
            items("第一句", "第二句"), [],
        )
        self.assertEqual(result, [{"id": 1, "text": "第一句"}, {"id": 2, "text": "第二句"}])
        self.assertEqual(len(prompts), 2)
        self.assertIn('"text": "第二句"', prompts[1])
        self.assertNotIn('"text": "第一句"', prompts[1])

    def test_a_persistently_blank_reply_fails_with_evidence(self):
        with mock.patch.object(ai, "complete", return_value=reply([(1, "  ")])):
            with self.assertRaises(ai.TranscriptCorrectionFormatError) as caught:
                ai.correct_transcript_batch(items("原文"), [])
        self.assertIn("回覆不可用的 id：1", caught.exception.detail)
        self.assertIn('"corrections"', caught.exception.detail)

    def test_a_heavily_shortened_reply_is_rejected(self):
        original = "很長很長的原文，共超過三倍字數的內容不該被整句刪光"
        self.assertGreater(len(original) // 3, 2)
        with mock.patch.object(ai, "complete", return_value=reply([(1, "短")])):
            with self.assertRaises(ai.TranscriptCorrectionFormatError) as caught:
                ai.correct_transcript_batch(items(original), [])
        self.assertIn("回覆不可用的 id：1", caught.exception.detail)

    def test_a_heavily_expanded_reply_is_rejected(self):
        original = "一句"
        expansion = "完全不相干的一整段被憑空補出來的內容內容內容，" * 4
        self.assertGreater(len(expansion), 2 * len(original) + 40)
        with mock.patch.object(ai, "complete", return_value=reply([(1, expansion)])):
            with self.assertRaises(ai.TranscriptCorrectionFormatError):
                ai.correct_transcript_batch(items(original), [])

    def test_the_raw_reply_is_kept_in_the_detail(self):
        with mock.patch.object(ai, "complete", return_value="毫無格式"):
            with self.assertRaises(ai.TranscriptCorrectionFormatError) as caught:
                ai.correct_transcript_batch(items("原文"), [])
        self.assertIn("毫無格式", caught.exception.detail)
        self.assertIn("缺少的 id：1", caught.exception.detail)

    def test_an_unexpected_id_fails_without_asking_again(self):
        raw = json.dumps({"corrections": [
            {"id": 1, "text": "修正"}, {"id": 99, "text": "不該出現"},
        ]})
        with mock.patch.object(ai, "complete", return_value=raw) as complete:
            with self.assertRaises(ai.TranscriptCorrectionFormatError):
                ai.correct_transcript_batch(items("原文"), [])
        self.assertEqual(complete.call_count, 1)

    def test_empty_items_need_no_model_call(self):
        with mock.patch.object(ai, "complete") as complete:
            self.assertEqual(ai.correct_transcript_batch([], []), [])
        complete.assert_not_called()

    def test_pass_overrides_come_from_the_environment_with_a_default(self):
        env_cases = ((None, 2), ("0", 0), ("3", 3), ("9", 4), ("garbage", 2))
        for env, expected in env_cases:
            with self.subTest(env=env), mock.patch.dict(
                os.environ, {} if env is None else {"VIDORA_AI_CORRECTION_PASSES": env},
            ):
                self.assertEqual(ai.ai_correction_passes(), expected)
        # An explicit job setting wins over the environment, which can only pin
        # the deployment default; 0 therefore still disables when saved.
        with mock.patch.dict(os.environ, {"VIDORA_AI_CORRECTION_PASSES": "0"}):
            self.assertEqual(ai.ai_correction_passes(3), 3)
            self.assertEqual(ai.ai_correction_passes(0), 0)
            self.assertEqual(ai.ai_correction_passes("9"), 4)
            self.assertEqual(ai.ai_correction_passes("garbage"), 2)


class SearchKeywordTests(unittest.TestCase):
    def keywords(self, raw, question="這段在講什麼？", **kwargs):
        with mock.patch.object(ai, "has_api_key", return_value=True), \
                mock.patch.object(ai, "complete", return_value=raw) as complete:
            result = ai.search_keywords(question, **kwargs)
        return result, complete

    def test_the_keywords_are_one_plain_query(self):
        result, complete = self.keywords(
            '```json\n{"keywords": "  Rust 非同步 執行期  \\n "}\n```',
            cues="逐字稿片段", current_time="00:05",
        )
        self.assertEqual(result, "Rust 非同步 執行期")
        prompt = complete.call_args.args[0][1]["content"]
        self.assertIn("這段在講什麼？", prompt)
        self.assertIn("逐字稿片段", prompt)
        self.assertIn("00:05", prompt)
        self.assertTrue(complete.call_args.kwargs["json_mode"])

    def test_a_broken_reply_falls_back_to_an_empty_query(self):
        for raw in ("not json", json.dumps({"keywords": "   "})):
            with self.subTest(raw=raw):
                self.assertEqual(self.keywords(raw)[0], "")

    def test_a_long_query_is_capped(self):
        self.assertEqual(
            len(self.keywords(json.dumps({"keywords": "關鍵" * 200}))[0]),
            ai.SEARCH_QUERY_LIMIT,
        )

    def test_the_frame_is_attached_only_when_given(self):
        result, complete = self.keywords(
            json.dumps({"keywords": "查詢"}), frame="data:image/jpeg;base64,AAAA",
        )
        self.assertEqual(result, "查詢")
        self.assertEqual(complete.call_args.args[0][1]["content"][1]["type"], "image_url")
        result, complete = self.keywords(json.dumps({"keywords": "查詢"}))
        self.assertIsInstance(complete.call_args.args[0][1]["content"], str)

    def test_no_key_and_a_failing_provider_return_an_empty_query(self):
        with mock.patch.object(ai, "has_api_key", return_value=False), \
                mock.patch.object(ai, "complete") as complete:
            self.assertEqual(ai.search_keywords("問題"), "")
        complete.assert_not_called()
        with mock.patch.object(ai, "complete", side_effect=RuntimeError("無法連線")):
            self.assertEqual(ai.search_keywords("問題"), "")


class ApplyAiCorrectionTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        self.video_id = self.video["id"]
        store.replace_segments(self.video_id, [
            {"start_ms": 0, "end_ms": 500, "source_text": "台基電很好",
             "translated_text": "台基電很好",
             "word_timings": [{"word": "台基電", "start_ms": 0, "end_ms": 400}]},
            {"start_ms": 500, "end_ms": 900, "source_text": "**粗體標題"},
        ], owner=OWNER)

    def cues(self):
        return store.list_segments(self.video_id, owner=OWNER)

    def test_only_differing_cues_are_written_and_the_original_is_archived(self):
        result = store.apply_ai_transcript_correction(
            self.video_id, [(self.cues()[0]["id"], "台積電很好")], owner=OWNER,
        )
        self.assertEqual((result["changed"], result["revision"]), (1, 2))
        self.assertEqual(self.cues()[0]["source_text"], "台積電很好")
        self.assertEqual(self.cues()[1]["source_text"], "**粗體標題")
        versions = store.list_transcript_versions(self.video_id, owner=OWNER)
        self.assertEqual(len(versions), 1)
        self.assertEqual(versions[0]["reason"], "ai-transcript-correction")
        archived = store.get_transcript_version(self.video_id, versions[0]["id"], owner=OWNER)
        self.assertEqual(archived["segments"][0]["source_text"], "台基電很好")

    def test_word_timings_are_cleared_and_translations_are_reanchored(self):
        first = self.cues()[0]
        store.apply_ai_transcript_correction(
            self.video_id, [(first["id"], "台積電很好")], owner=OWNER,
            expected_sources={first["id"]: first["source_text"]},
        )
        cue = self.cues()[0]
        self.assertEqual(cue["word_timings"], [])
        self.assertEqual(cue["translated_text"], "台基電很好")
        cues = store.list_translation_cues(self.video_id, owner=OWNER)
        self.assertEqual(len(cues), 1)
        self.assertEqual(cues[0]["text"], "台基電很好")
        self.assertEqual(cues[0]["source_segment_ids"], [first["id"]])

    def test_a_stale_expected_source_refuses_to_write(self):
        first = self.cues()[0]
        with self.assertRaises(ValueError):
            store.apply_ai_transcript_correction(
                self.video_id, [(first["id"], "台積電很好")], owner=OWNER,
                expected_sources={first["id"]: "已被改掉的原文"},
            )
        self.assertEqual(self.cues()[0]["source_text"], "台基電很好")

    def test_no_change_writes_nothing(self):
        before = store.get_video(self.video_id, owner=OWNER)["current_subtitle_revision"]
        result = store.apply_ai_transcript_correction(
            self.video_id, [(self.cues()[0]["id"], "台基電很好")], owner=OWNER,
        )
        self.assertEqual(result["changed"], 0)
        self.assertEqual(store.get_video(self.video_id, owner=OWNER)["current_subtitle_revision"], before)
        self.assertEqual(store.list_transcript_versions(self.video_id, owner=OWNER), [])

    def test_a_foreign_owner_writes_nothing(self):
        result = store.apply_ai_transcript_correction(
            self.video_id, [(self.cues()[0]["id"], "台積電很好")], owner=OTHER,
        )
        self.assertIsNone(result)
        self.assertEqual(self.cues()[0]["source_text"], "台基電很好")


class AiCorrectionStepTests(StoreTestCase):
    """以真正的工作池跑校正階段，檢查提示詞、寫回與各種略過情境。"""

    def setUp(self):
        super().setUp()
        self.video = store.create_video("校正影片", owner=OWNER)
        self.video_id = self.video["id"]
        self.replacements = {"台基電": "台積電", "GidHub": "GitHub"}
        self.calls = []
        self.service = jobs.JobService(
            concurrency=1,
            handlers={kind: server._run_video_job for kind in ("ai_correct", "transcribe")},
            logger=quiet,
        )
        self.addCleanup(self.service.stop)
        patcher = mock.patch.object(server.ai, "has_api_key", return_value=True)
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(
            server.ai, "correct_transcript_batch", side_effect=self.fake_correct,
        )
        self.correct = patcher.start()
        self.addCleanup(patcher.stop)

    def fake_correct(self, items, dictionary, *args, **kwargs):
        self.calls.append({"items": [dict(item) for item in items],
                           "dictionary": dictionary, "kwargs": dict(kwargs)})
        results = []
        for item in items:
            text = item["text"]
            for source, target in self.replacements.items():
                text = text.replace(source, target)
            results.append({"id": item["id"], "text": text})
        return results

    def seed(self, *texts):
        store.replace_segments(self.video_id, [
            {"start_ms": index * 500, "end_ms": (index + 1) * 500, "source_text": text}
            for index, text in enumerate(texts)
        ], owner=OWNER)

    def make_job(self, **kwargs):
        kwargs.setdefault("kind", "ai_correct")
        kwargs.setdefault("owner", OWNER)
        return store.create_processing_job(self.video_id, **kwargs)

    def events(self, job_id):
        return [event["message"] for event in store.list_job_events(job_id, owner=OWNER)]

    def test_a_corrected_transcript_is_written_and_archived(self):
        self.seed("台基電很好", "GidHub 的教學")
        job = self.make_job()
        finished = self.service.run_job(job["id"])
        self.assertEqual(finished["status"], "completed", finished.get("error"))
        cues = store.list_segments(self.video_id, owner=OWNER)
        self.assertEqual([cue["source_text"] for cue in cues], ["台積電很好", "GitHub 的教學"])
        versions = store.list_transcript_versions(self.video_id, owner=OWNER)
        self.assertEqual(len(versions), 1)
        archived = store.get_transcript_version(self.video_id, versions[0]["id"], owner=OWNER)
        self.assertEqual(
            [cue["source_text"] for cue in archived["segments"]], ["台基電很好", "GidHub 的教學"],
        )
        self.assertTrue(any("AI 轉錄校正完成：修正 2 段原文" in message for message in self.events(job["id"])))
        self.assertTrue(finished["checkpoint"]["ai_correction_done"])
        self.assertNotIn("ai_correction_state", finished["checkpoint"])

    def test_by_default_there_are_two_passes_and_the_review_keeps_the_original(self):
        self.seed("台基電很好")
        with mock.patch.dict(os.environ, {"VIDORA_AI_CORRECTION_PASSES": "2"}):
            self.service.run_job(self.make_job()["id"])
        self.assertEqual(len(self.calls), 2)
        self.assertIsNone(self.calls[0]["kwargs"]["originals"])
        self.assertEqual(self.calls[1]["kwargs"]["originals"][1], "台基電很好")
        # The review pass works on the first pass's output.
        self.assertEqual(self.calls[1]["items"][0]["text"], "台積電很好")

    def test_the_theme_glossary_and_dictionary_reach_the_model(self):
        store.save_correction_lexicon(OWNER, [{"source": "台基電", "target": "台積電"}])
        store.replace_segments(self.video_id, [
            {"start_ms": 0, "end_ms": 500, "source_text": "使用 GidHub 的 repo 指令"},
        ], owner=OWNER)
        store.update_settings(
            self.video_id, {"glossary": [{"source": "repo", "target": "版本庫"}]}, owner=OWNER,
        )
        self.service.run_job(self.make_job(params={"ai_correction": {"theme": "開發工具分享"}})["id"])
        call = self.calls[0]
        self.assertEqual(call["kwargs"]["theme"], "開發工具分享")
        self.assertEqual(
            call["dictionary"], [{"source": "台基電", "target": "台積電", "note": ""}],
        )
        self.assertTrue(any(term["source"] == "repo" and term["target"] == "版本庫"
                            for term in call["kwargs"]["terms"]))
        self.assertEqual(call["kwargs"]["language"], "未指定，依逐字稿實際語言校正")

    def test_a_fixed_language_is_named_in_the_prompt(self):
        self.seed("hello world")
        store.update_language(self.video_id, mode="fixed", ids=["ja"], owner=OWNER)
        self.service.run_job(self.make_job(language="ja")["id"])
        self.assertEqual(self.calls[0]["kwargs"]["language"], "日文")

    def test_an_env_of_zero_disables_the_stage(self):
        self.seed("台基電很好")
        with mock.patch.dict(os.environ, {"VIDORA_AI_CORRECTION_PASSES": "0"}):
            job = self.make_job()
            finished = self.service.run_job(job["id"])
        self.assertEqual(finished["status"], "completed")
        self.correct.assert_not_called()
        self.assertEqual(finished["checkpoint"]["ai_correction_skipped"], "disabled")
        self.assertEqual(store.list_segments(self.video_id, owner=OWNER)[0]["source_text"], "台基電很好")

    def test_the_explicit_pass_count_overrides_the_environment(self):
        self.seed("台基電很好")
        with mock.patch.dict(os.environ, {"VIDORA_AI_CORRECTION_PASSES": "0"}):
            finished = self.service.run_job(self.make_job(params={"ai_correction": {"passes": 3}})["id"])
        self.assertEqual(finished["status"], "completed")
        self.assertEqual(len(self.calls), 3)

    def test_a_finished_stage_is_never_run_again(self):
        job = store.create_processing_job(
            self.video_id, kind="ai_correct", owner=OWNER, checkpoint={"ai_correction_done": True},
        )
        self.service.run_job(job["id"])
        self.correct.assert_not_called()

    def test_a_retry_continues_from_the_saved_batch_checkpoint(self):
        # 三十一段拆成兩批（30＋1）。第一輪在第二批校正時中斷，重試不重跑第一批。
        self.seed(*(f"台基電{index}" for index in range(31)))
        cues = store.list_segments(self.video_id, owner=OWNER)
        late = cues[-1]

        interrupted = {"raised": False}

        def failing(*args, **kwargs):
            if not interrupted["raised"] and len(self.calls) == 1:
                interrupted["raised"] = True
                raise RuntimeError("校正服務中斷")  # 第 1 批已完成，第 2 批校正時服務中斷。
            return self.fake_correct(*args, **kwargs)

        with mock.patch.dict(os.environ, {"VIDORA_AI_CORRECTION_PASSES": "2"}):
            self.correct.side_effect = failing
            first = self.make_job()
            finished = self.service.run_job(first["id"])
            self.assertEqual(finished["status"], "failed", finished.get("error"))
            self.assertEqual(len(self.calls), 1)
            resumed = store.retry_processing_job(first["id"], owner=OWNER)
            finished = self.service.run_job(resumed["id"])
            self.assertEqual(finished["status"], "completed", finished.get("error"))
            self.assertNotIn("ai_correction_state", finished["checkpoint"])
        # 批次總數 4；重試接著第 2 批繼續共 4 次呼叫，重來一輪會是 5 次。
        self.assertEqual(len(self.calls), 4)
        self.assertEqual([item["id"] for item in self.calls[1]["items"]], [late["id"]])
        self.assertIsNone(self.calls[1]["kwargs"]["originals"])
        self.assertEqual(self.calls[1]["items"][0]["text"], "台基電30")
        # 覆核層照計畫進行：第一批以第一層結果與原始片段比對。
        self.assertEqual(self.calls[2]["items"][0]["text"], "台積電0")
        self.assertEqual(self.calls[2]["kwargs"]["originals"][cues[0]["id"]], "台基電0")
        self.assertEqual([cue["source_text"] for cue in store.list_segments(self.video_id, owner=OWNER)],
                         [f"台積電{index}" for index in range(31)])
        versions = store.list_transcript_versions(self.video_id, owner=OWNER)
        self.assertEqual(len(versions), 1)

    def test_transcribe_jobs_without_a_chat_provider_skip_the_correction(self):
        self.seed("台基電很好")
        job = store.create_processing_job(
            self.video_id, owner=OWNER, kind="transcribe", checkpoint={"transcribe": True},
        )
        with mock.patch.object(server.ai, "has_api_key", return_value=False), \
                mock.patch.object(server.speech, "transcribe_video") as speech:
            finished = self.service.run_job(job["id"])
        self.assertEqual(finished["status"], "completed")
        self.correct.assert_not_called()
        speech.assert_not_called()
        self.assertEqual(finished["checkpoint"]["ai_correction_skipped"], "no_chat_provider")
        self.assertEqual(store.list_segments(self.video_id, owner=OWNER)[0]["source_text"], "台基電很好")

    def test_a_subtitle_edited_during_correction_fails_the_job(self):
        self.seed("台基電很好")
        cue_id = store.list_segments(self.video_id, owner=OWNER)[0]["id"]

        def correcting(args, *rest, **kwargs):
            store.update_segment(self.video_id, cue_id, {"source_text": "改寫過的原文"}, owner=OWNER)
            self.calls.append({"items": args, "kwargs": kwargs})
            return [{"id": item["id"], "text": "台積電很好"} for item in args]

        with mock.patch.object(server.ai, "correct_transcript_batch", side_effect=correcting):
            finished = self.service.run_job(self.make_job(params={"ai_correction": {"passes": 1}})["id"])
        self.assertEqual(finished["status"], "failed")
        self.assertIn("已在校正期間變更", finished["error"])
        # Only the manual edit's own version exists; the AI pass wrote nothing.
        self.assertEqual(
            [version["reason"] for version in store.list_transcript_versions(self.video_id, owner=OWNER)],
            ["edit"],
        )


class AiCorrectionRouteTests(ApiTestCase):
    """ai_correct 工作的建立規則與參數整理。"""

    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 500, "source_text": "text"},
        ], owner=OWNER)
        patcher = mock.patch.object(
            server.ai, "correct_transcript_batch",
            side_effect=lambda items, *args, **kwargs: [
                {"id": item["id"], "text": item["text"]} for item in items
            ],
        )
        patcher.start()
        self.addCleanup(patcher.stop)

    def test_the_route_accepts_theme_and_passes(self):
        payload = {"kind": "ai_correct", "theme": "主題", "passes": 1}
        status, body = self.request("POST", f"/api/videos/{self.video['id']}/jobs", payload)
        self.assertEqual(status, 202, body)
        job = body["job"]
        self.assertEqual(job["kind"], "ai_correct")
        self.assertEqual(job["params"]["ai_correction"], {"theme": "主題", "passes": 1})
        self.assertIn("corrections", job["params"])

    def test_out_of_range_or_non_integer_passes_are_refused(self):
        for passes in ("9", "abc"):
            with self.subTest(passes=passes):
                status, body = self.request("POST", f"/api/videos/{self.video['id']}/jobs",
                                            {"kind": "ai_correct", "passes": passes})
                self.assertEqual(status, 400, body)

    def test_without_a_chat_key_the_step_is_refused(self):
        with mock.patch.object(server.ai, "has_api_key", return_value=False):
            status, body = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "ai_correct"})
        self.assertEqual(status, 503, body)

    def test_a_video_without_media_still_accepts_the_correction(self):
        imported = store.create_video("只匯入字幕", owner=OWNER)
        status, body = self.request("POST", f"/api/videos/{imported['id']}/jobs", {"kind": "ai_correct"})
        self.assertEqual(status, 202, body)


class AskSearchQueryTests(ApiTestCase):
    """Ask AI 的網路搜尋先以 AI 寫關鍵字，失敗時退回原始問題。"""

    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 1000, "source_text": "Vidora 是一個影片學習工具"},
        ], owner=OWNER)
        self.found = [{
            "title": "外部頁面", "url": "https://example.org/page", "snippet": "摘要",
            "provider": "google", "retrieved_at": "2026-01-01T00:00:00Z",
        }]
        patcher = mock.patch.object(
            server.ai, "complete",
            return_value=json.dumps({"answer": "回答", "suggestions": SUGGESTIONS}),
        )
        patcher.start()
        self.addCleanup(patcher.stop)

    def ask(self, **extra):
        payload = {"question": "這段在講什麼？", "current_time_ms": 500, "google_search": True}
        payload.update(extra)
        return self.request("POST", f"/api/videos/{self.video['id']}/ask", payload)

    def start_search(self):
        patcher = mock.patch.object(server.search, "available", return_value=True)
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(server.search, "search", return_value=self.found)
        run = patcher.start()
        self.addCleanup(patcher.stop)
        return run

    def test_ai_written_keywords_are_used_for_the_search(self):
        run = self.start_search()
        with mock.patch.object(server.ai, "search_keywords", return_value="Vidora 影片學習工具") as keywords:
            status, payload = self.ask()
        self.assertEqual(status, 200, payload)
        self.assertEqual(run.call_args.args[0], "Vidora 影片學習工具")
        self.assertIn("影片學習工具", keywords.call_args.kwargs["cues"])
        self.assertEqual([item["kind"] for item in payload["citations"]], ["video", "web"])
        self.assertEqual(payload["web_sources"][0]["url"], "https://example.org/page")

    def test_a_failed_keyword_generation_falls_back_to_the_question(self):
        run = self.start_search()
        with mock.patch.object(server.ai, "search_keywords", return_value=""):
            status, payload = self.ask()
        self.assertEqual(status, 200, payload)
        self.assertEqual(run.call_args.args[0], "這段在講什麼？")
        self.assertIn("無法生成搜尋關鍵字", payload["notice"])

    def test_without_an_ai_key_the_raw_question_is_searched_silently(self):
        run = self.start_search()
        with mock.patch.object(server.ai, "has_api_key", return_value=False):
            status, payload = self.ask()
        self.assertEqual(status, 200, payload)
        self.assertEqual(run.call_args.args[0], "這段在講什麼？")
        self.assertNotIn("搜尋關鍵字", payload["notice"])

    def test_the_frame_reaches_the_keyword_writer_when_vision_is_on(self):
        run = self.start_search()
        frame = "data:image/jpeg;base64,AAAA"
        with mock.patch.object(server.ai, "search_keywords", return_value="關鍵字") as keywords, \
                mock.patch.object(server.ai, "vision_available", return_value=True):
            status, payload = self.ask(frame_data_url=frame)
        self.assertEqual(status, 200, payload)
        self.assertEqual(keywords.call_args.kwargs["frame"], frame)
        self.assertEqual(run.call_args.args[0], "關鍵字")


if __name__ == "__main__":
    unittest.main()