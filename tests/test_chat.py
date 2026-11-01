import json
import os
import unittest
from unittest import mock

import vidora

from vidora import ai, budget as budget_module, captions, rag, search, server, store, usage

from .helpers import ApiTestCase, StoreTestCase

OWNER = "alice@example.com"
OTHER_OWNER = "bob@example.com"
API_OWNER = server.LOCAL_OWNER


class ChatStoreTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        self.other = store.create_video("別人的", owner=OTHER_OWNER)

    def test_a_new_video_has_no_conversation(self):
        self.assertEqual(store.list_chat_messages(self.video["id"], owner=OWNER), [])

    def test_messages_round_trip_oldest_first(self):
        store.append_chat_message(self.video["id"], "user", "第一個問題", owner=OWNER)
        store.append_chat_message(
            self.video["id"], "assistant", "第一個答案", owner=OWNER,
            sources=[{"id": 1, "start_ms": 0}], web_sources=[{"title": "來源", "link": "https://example.com"}],
        )
        messages = store.list_chat_messages(self.video["id"], owner=OWNER)
        self.assertEqual([message["role"] for message in messages], ["user", "assistant"])
        self.assertEqual(messages[0]["content"], "第一個問題")
        self.assertEqual(messages[1]["sources"], [{"id": 1, "start_ms": 0}])
        self.assertEqual(messages[1]["web_sources"][0]["title"], "來源")
        self.assertTrue(messages[1]["created_at"])

    def test_each_video_keeps_its_own_conversation(self):
        store.append_chat_message(self.video["id"], "user", "影片一", owner=OWNER)
        store.append_chat_message(self.other["id"], "user", "影片二", owner=OTHER_OWNER)
        self.assertEqual(
            [message["content"] for message in store.list_chat_messages(self.video["id"], owner=OWNER)],
            ["影片一"],
        )
        self.assertEqual(
            [message["content"] for message in store.list_chat_messages(self.other["id"], owner=OTHER_OWNER)],
            ["影片二"],
        )

    def test_another_owner_never_sees_or_writes_the_conversation(self):
        store.append_chat_message(self.video["id"], "user", "私密", owner=OWNER)
        self.assertEqual(store.list_chat_messages(self.video["id"], owner=OTHER_OWNER), [])
        self.assertIsNone(store.append_chat_message(self.video["id"], "user", "偷寫", owner=OTHER_OWNER))
        self.assertIsNone(store.clear_chat_messages(self.video["id"], owner=OTHER_OWNER))
        self.assertEqual(len(store.list_chat_messages(self.video["id"], owner=OWNER)), 1)

    def test_messages_validate_role_and_content(self):
        with self.assertRaises(ValueError):
            store.append_chat_message(self.video["id"], "system", "x", owner=OWNER)
        with self.assertRaises(ValueError):
            store.append_chat_message(self.video["id"], "user", "   ", owner=OWNER)
        long_text = store.append_chat_message(self.video["id"], "user", "x" * 20000, owner=OWNER)
        self.assertEqual(len(long_text["content"]), store.MAX_CHAT_MESSAGE_CHARS)

    def test_clearing_reports_how_many_messages_were_removed(self):
        store.append_chat_message(self.video["id"], "user", "a", owner=OWNER)
        store.append_chat_message(self.video["id"], "assistant", "b", owner=OWNER)
        self.assertEqual(store.clear_chat_messages(self.video["id"], owner=OWNER), 2)
        self.assertEqual(store.list_chat_messages(self.video["id"], owner=OWNER), [])
        self.assertEqual(store.clear_chat_messages(self.video["id"], owner=OWNER), 0)

    def test_deleting_a_video_removes_its_conversation(self):
        store.append_chat_message(self.video["id"], "user", "a", owner=OWNER)
        store.delete_video(self.video["id"], owner=OWNER)
        self.assertEqual(store.list_chat_messages(self.video["id"], owner=OWNER), [])

    def test_the_history_is_limited(self):
        for index in range(5):
            store.append_chat_message(self.video["id"], "user", f"問題 {index}", owner=OWNER)
        messages = store.list_chat_messages(self.video["id"], owner=OWNER, limit=2)
        self.assertEqual([message["content"] for message in messages], ["問題 3", "問題 4"])

    def test_an_unknown_video_returns_nothing(self):
        self.assertEqual(store.list_chat_messages("0" * 36, owner=OWNER), [])
        self.assertIsNone(store.append_chat_message("0" * 36, "user", "x", owner=OWNER))


class ChatRouteTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=API_OWNER)

    def test_the_conversation_can_be_read_and_cleared(self):
        status, payload = self.request("GET", f"/api/videos/{self.video['id']}/chat")
        self.assertEqual(status, 200)
        self.assertEqual(payload["messages"], [])
        store.append_chat_message(self.video["id"], "user", "問題", owner=API_OWNER)
        status, payload = self.request("GET", f"/api/videos/{self.video['id']}/chat")
        self.assertEqual(len(payload["messages"]), 1)
        status, payload = self.request("DELETE", f"/api/videos/{self.video['id']}/chat")
        self.assertEqual(status, 200)
        self.assertEqual(payload["deleted"], 1)
        status, payload = self.request("GET", f"/api/videos/{self.video['id']}/chat")
        self.assertEqual(payload["messages"], [])

    def test_an_unknown_video_is_not_found(self):
        for method in ("GET", "DELETE"):
            status, _ = self.request(method, f"/api/videos/{'0' * 36}/chat")
            self.assertEqual(status, 404, method)

    def test_a_foreign_conversation_is_not_reachable(self):
        other = store.create_video("別人的", owner="bob@example.com")
        store.append_chat_message(other["id"], "user", "別人的問題", owner="bob@example.com")
        status, _ = self.request("GET", f"/api/videos/{other['id']}/chat")
        self.assertEqual(status, 404)
        status, _ = self.request("DELETE", f"/api/videos/{other['id']}/chat")
        self.assertEqual(status, 404)


class AskPersistenceTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=API_OWNER)
        store.replace_segments(
            self.video["id"],
            [{"start_ms": 0, "end_ms": 1000, "source_text": "Vidora 會保留字幕", "translated_text": "Vidora 會保留字幕"}],
            owner=API_OWNER,
        )

    def ask(self, **extra):
        payload = {"question": "影片在說什麼？", "current_time_ms": 0}
        payload.update(extra)
        return self.request("POST", f"/api/videos/{self.video['id']}/ask", payload)

    def test_a_question_and_answer_are_saved(self):
        status, payload = self.ask()
        self.assertEqual(status, 200, payload)
        self.assertEqual(len(payload["messages"]), 2)
        self.assertEqual(payload["messages"][0]["role"], "user")
        self.assertEqual(payload["messages"][0]["content"], "影片在說什麼？")
        self.assertEqual(payload["messages"][1]["role"], "assistant")
        self.assertEqual(payload["messages"][1]["content"], payload["answer"])
        saved = store.list_chat_messages(self.video["id"], owner=API_OWNER)
        self.assertEqual(len(saved), 2)

    def test_persisting_can_be_switched_off(self):
        status, payload = self.ask(persist=False)
        self.assertEqual(status, 200)
        self.assertEqual(payload["messages"], [])
        self.assertEqual(store.list_chat_messages(self.video["id"], owner=API_OWNER), [])

    def test_question_audit_survives_clearing_personal_chat(self):
        with mock.patch.object(server.ai, "has_api_key", return_value=False):
            status, payload = self.ask(snapshot_time_ms=12000)
        self.assertEqual(status, 200, payload)
        self.assertEqual(self.request("DELETE", f"/api/videos/{self.video['id']}/chat")[0], 200)
        self.assertEqual(store.list_chat_messages(self.video["id"], owner=API_OWNER), [])
        with store.connect() as db:
            rows = db.execute("SELECT q.question, q.snapshot_time_ms, a.status FROM ai_activity_questions q "
                              "JOIN ai_activity a ON a.id = q.activity_id").fetchall()
        self.assertEqual([tuple(row) for row in rows], [("影片在說什麼？", 12000, "retrieval")])

    def test_repeated_generation_keeps_one_full_question_and_one_charge_without_chat_persistence(self):
        from .test_activity import PROVIDER
        identifier = "55555555-5555-4555-8555-555555555555"
        question = ("請完整解釋這段程式：\n" + "這是多行問題，不應被個人生成紀錄的一千字限制截短。\n" * 60).strip()

        def complete(*args, **kwargs):
            return usage.call(PROVIDER, "chat", lambda: "測試回答")

        with mock.patch.object(server.ai, "has_api_key", return_value=True), \
                mock.patch.object(server.ai, "complete", side_effect=complete) as completion:
            status, payload = self.ask(generation_id=identifier, question=question, persist=False, snapshot_time_ms=13000)
            self.assertEqual(status, 200, payload)
            self.assertEqual(self.ask(generation_id=identifier, question=question, persist=False)[0], 409)
        completion.assert_called_once()
        with store.connect() as db:
            rows = db.execute("SELECT a.id, a.status, q.question, q.snapshot_time_ms FROM ai_activity a "
                              "LEFT JOIN ai_activity_questions q ON q.activity_id = a.id").fetchall()
            self.assertEqual(db.execute("SELECT SUM(requests) FROM ai_monthly_usage").fetchone()[0], 1)
            self.assertEqual(db.execute("SELECT COUNT(*) FROM ai_cost_ledger").fetchone()[0], 1)
        self.assertEqual(len(rows), 1)
        self.assertEqual(tuple(rows[0])[1:], ("success", question, 13000))
        self.assertEqual(store.get_chat_generation(identifier, owner=API_OWNER)["status"], "completed")
        self.assertEqual(store.list_chat_messages(self.video["id"], owner=API_OWNER), [])

    def test_finished_generation_replays_cannot_restart_after_audit_expiry(self):
        identifier = "66666666-6666-4666-8666-666666666666"
        with mock.patch.object(server.ai, "has_api_key", return_value=False):
            self.assertEqual(self.ask(generation_id=identifier)[0], 200)
        with store.connect() as db:
            self.assertEqual(db.execute("DELETE FROM ai_activity").rowcount, 1)
            self.assertEqual(db.execute("SELECT COUNT(*) FROM ai_activity_questions").fetchone()[0], 0)
        with mock.patch.object(server.ai, "complete") as complete:
            self.assertEqual(self.ask(generation_id=identifier)[0], 409)
            self.assertEqual(self.ask(generation_id=identifier, frame_data_url="invalid-frame")[0], 409)
            complete.assert_not_called()
        self.assertEqual(store.get_chat_generation(identifier, owner=API_OWNER)["status"], "completed")
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM ai_activity").fetchone()[0], 0)

    def test_out_of_range_snapshot_is_rejected_before_question_or_generation_storage(self):
        for field in ("current_time_ms", "snapshot_time_ms"):
            with self.subTest(field=field):
                self.assertEqual(self.ask(**{field: 10 ** 100})[0], 400)
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM ai_activity_questions").fetchone()[0], 0)
            self.assertEqual(db.execute("SELECT COUNT(*) FROM chat_generations").fetchone()[0], 0)

    def test_structured_answer_and_suggestions_use_one_completion_and_survive_reload(self):
        from .test_ask_suggestions import SUGGESTIONS
        reply = json.dumps({"answer": "**影片重點**", "suggestions": SUGGESTIONS})
        with mock.patch.object(server.ai, "has_api_key", return_value=True), \
                mock.patch.object(server.ai, "complete", return_value=reply) as complete:
            status, payload = self.ask()
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["answer"], "**影片重點**")
        self.assertEqual(payload["suggestions"], SUGGESTIONS)
        complete.assert_called_once()
        self.assertTrue(complete.call_args.kwargs["json_mode"])
        self.assertIn('"suggestions"', complete.call_args.args[0][0]["content"])
        self.assertEqual(payload["messages"][1]["metadata"]["suggestions"], SUGGESTIONS)
        status, loaded = self.request("GET", f"/api/videos/{self.video['id']}/chat")
        self.assertEqual(status, 200)
        self.assertEqual(loaded["messages"][1]["metadata"]["suggestions"], SUGGESTIONS)

    def test_unpersisted_answers_still_return_six_questions(self):
        status, payload = self.ask(persist=False)
        self.assertEqual(status, 200, payload)
        self.assertEqual([len(payload["suggestions"][key]) for key in ("similar", "related")], [3, 3])
        self.assertEqual(payload["messages"], [])
        self.assertEqual(store.list_chat_messages(self.video["id"], owner=API_OWNER), [])

    def test_provider_failure_keeps_retrieval_answer_and_six_questions(self):
        with mock.patch.object(server.ai, "has_api_key", return_value=True), \
                mock.patch.object(server.ai, "complete", side_effect=RuntimeError("暫時無法使用")) as complete:
            status, payload = self.ask()
        self.assertEqual(status, 200, payload)
        self.assertIn("字幕檢索結果", payload["notice"])
        self.assertTrue(payload["answer"])
        self.assertEqual([len(payload["suggestions"][key]) for key in ("similar", "related")], [3, 3])
        complete.assert_called_once()

    def test_stopping_during_completion_does_not_return_or_save_suggestions(self):
        identifier = "44444444-4444-4444-8444-444444444444"

        def complete(*args, **kwargs):
            store.cancel_chat_generation(identifier, owner=API_OWNER)
            return json.dumps({"answer": "已完成的回答"})

        with mock.patch.object(server.ai, "has_api_key", return_value=True), \
                mock.patch.object(server.ai, "complete", side_effect=complete):
            status, payload = self.ask(generation_id=identifier)
        self.assertEqual(status, 200, payload)
        self.assertTrue(payload["cancelled"])
        self.assertNotIn("suggestions", payload)
        self.assertEqual(store.list_chat_messages(self.video["id"], owner=API_OWNER), [])
        with store.connect() as db:
            rows = db.execute("SELECT a.status, q.question FROM ai_activity a "
                              "JOIN ai_activity_questions q ON q.activity_id = a.id").fetchall()
        self.assertEqual([tuple(row) for row in rows], [("cancelled", "影片在說什麼？")])

    def test_answers_reference_the_segments_they_used(self):
        # Without an AI key the answer comes from transcript retrieval, which must
        # still point back at the cues it used.
        status, payload = self.ask(question="字幕會保留嗎？")
        self.assertEqual(status, 200)
        self.assertTrue(payload["sources"], "the answer must point back at its sources")
        saved = store.list_chat_messages(self.video["id"], owner=API_OWNER)[1]
        self.assertTrue(saved["sources"])
        self.assertEqual(saved["sources"][0]["source_text"], "Vidora 會保留字幕")

class GenerationStoreTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        self.other = store.create_video("別人的", owner=OTHER_OWNER)

    def test_a_question_registers_a_running_generation(self):
        generation = store.start_chat_generation("", self.video["id"], "問題", owner=OWNER,
                                                context={"time_ms": 1500, "frame": True})
        self.assertEqual(generation["status"], "running")
        self.assertEqual(generation["question"], "問題")
        self.assertEqual(generation["context"]["time_ms"], 1500)
        self.assertTrue(generation["context"]["frame"])
        self.assertTrue(generation["id"])

    def test_the_client_can_choose_the_identifier(self):
        generation = store.start_chat_generation("11111111-1111-4111-8111-111111111111",
                                                self.video["id"], "問題", owner=OWNER)
        self.assertEqual(generation["id"], "11111111-1111-4111-8111-111111111111")
        self.assertEqual(
            store.get_chat_generation("11111111-1111-4111-8111-111111111111", owner=OWNER)["question"],
            "問題",
        )

    def test_an_empty_question_is_rejected(self):
        with self.assertRaises(ValueError):
            store.start_chat_generation("", self.video["id"], "   ", owner=OWNER)

    def test_a_foreign_or_unknown_video_cannot_start_a_generation(self):
        self.assertIsNone(store.start_chat_generation("", self.video["id"], "問題", owner=OTHER_OWNER))
        self.assertIsNone(store.start_chat_generation("", "0" * 36, "問題", owner=OWNER))

    def test_cancelling_a_running_generation_is_immediate_and_idempotent(self):
        generation = store.start_chat_generation("", self.video["id"], "問題", owner=OWNER)
        cancelled = store.cancel_chat_generation(generation["id"], owner=OWNER)
        self.assertEqual(cancelled["status"], "cancelled")
        self.assertTrue(cancelled["finished_at"])
        self.assertTrue(store.chat_generation_cancelled(generation["id"]))
        again = store.cancel_chat_generation(generation["id"], owner=OWNER)
        self.assertEqual(again["status"], "cancelled")

    def test_a_finished_generation_keeps_its_result(self):
        generation = store.start_chat_generation("", self.video["id"], "問題", owner=OWNER)
        store.finish_chat_generation(generation["id"], "completed", answer_message_id="msg-1")
        unchanged = store.cancel_chat_generation(generation["id"], owner=OWNER)
        self.assertEqual(unchanged["status"], "completed")
        self.assertEqual(unchanged["answer_message_id"], "msg-1")
        self.assertFalse(store.chat_generation_cancelled(generation["id"]))

    def test_finishing_only_applies_to_a_running_generation(self):
        generation = store.start_chat_generation("", self.video["id"], "問題", owner=OWNER)
        store.finish_chat_generation(generation["id"], "completed")
        store.finish_chat_generation(generation["id"], "failed", error="late")
        self.assertEqual(store.get_chat_generation(generation["id"])["status"], "completed")

    def test_an_invalid_final_status_is_rejected(self):
        generation = store.start_chat_generation("", self.video["id"], "問題", owner=OWNER)
        with self.assertRaises(ValueError):
            store.finish_chat_generation(generation["id"], "running")
        with self.assertRaises(ValueError):
            store.finish_chat_generation(generation["id"], "paused")

    def test_another_owner_cannot_see_or_cancel_it(self):
        generation = store.start_chat_generation("", self.video["id"], "問題", owner=OWNER)
        self.assertIsNone(store.get_chat_generation(generation["id"], owner=OTHER_OWNER))
        self.assertIsNone(store.cancel_chat_generation(generation["id"], owner=OTHER_OWNER))
        self.assertFalse(store.chat_generation_cancelled(generation["id"]))

    def test_history_is_listed_oldest_first_and_limited(self):
        for index in range(3):
            store.start_chat_generation("", self.video["id"], f"問題 {index}", owner=OWNER)
        listed = store.list_chat_generations(self.video["id"], owner=OWNER)
        self.assertEqual([item["question"] for item in listed], ["問題 0", "問題 1", "問題 2"])
        self.assertEqual(len(store.list_chat_generations(self.video["id"], owner=OWNER, limit=2)), 2)
        self.assertEqual(store.list_chat_generations(self.video["id"], owner=OTHER_OWNER), [])

    def test_only_the_most_recent_generations_are_kept(self):
        original = store.MAX_CHAT_GENERATIONS
        store.MAX_CHAT_GENERATIONS = 5
        self.addCleanup(setattr, store, "MAX_CHAT_GENERATIONS", original)
        for index in range(8):
            store.start_chat_generation("", self.video["id"], f"問題 {index}", owner=OWNER)
        listed = store.list_chat_generations(self.video["id"], owner=OWNER, limit=100)
        self.assertEqual(len(listed), 5)
        self.assertEqual(listed[-1]["question"], "問題 7")

    def test_deleting_a_video_removes_its_generations(self):
        store.start_chat_generation("", self.video["id"], "問題", owner=OWNER)
        store.delete_video(self.video["id"], owner=OWNER)
        self.assertEqual(store.list_chat_generations(self.video["id"], owner=OWNER), [])


class GenerationRouteTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=API_OWNER)
        store.replace_segments(
            self.video["id"],
            [{"start_ms": 0, "end_ms": 1000, "source_text": "字幕內容", "translated_text": "字幕內容"}],
            owner=API_OWNER,
        )

    def ask(self, **extra):
        payload = {"question": "字幕在說什麼？", "current_time_ms": 2500}
        payload.update(extra)
        return self.request("POST", f"/api/videos/{self.video['id']}/ask", payload)

    def test_a_generation_is_recorded_and_can_be_read_back(self):
        status, payload = self.ask()
        self.assertEqual(status, 200, payload)
        generation = payload["generation"]
        self.assertEqual(generation["status"], "completed")
        self.assertEqual(generation["context"]["time_ms"], 2500)
        self.assertEqual(len(payload["messages"]), 2)
        self.assertEqual(generation["answer_message_id"], payload["messages"][1]["id"])
        status, fetched = self.request("GET", f"/api/chat/generations/{generation['id']}")
        self.assertEqual(status, 200)
        self.assertEqual(fetched["generation"]["question"], "字幕在說什麼？")

    def test_a_client_identifier_is_honoured(self):
        identifier = "22222222-2222-4222-8222-222222222222"
        status, payload = self.ask(generation_id=identifier)
        self.assertEqual(status, 200)
        self.assertEqual(payload["generation"]["id"], identifier)

    def test_a_bad_identifier_is_rejected(self):
        status, payload = self.ask(generation_id="not-a-uuid")
        self.assertEqual(status, 400)
        self.assertIn("識別碼", payload["error"])

    def test_a_cancelled_generation_keeps_question_audit_but_saves_no_personal_chat(self):
        identifier = "33333333-3333-4333-8333-333333333333"
        store.start_chat_generation(identifier, self.video["id"], "字幕在說什麼？", owner=API_OWNER)
        status, cancelled = self.request("POST", f"/api/chat/generations/{identifier}/cancel")
        self.assertEqual(status, 200)
        self.assertEqual(cancelled["generation"]["status"], "cancelled")
        status, payload = self.ask(generation_id=identifier)
        self.assertEqual(status, 200, payload)
        self.assertTrue(payload["cancelled"])
        self.assertEqual(payload["messages"], [], "a stopped answer must not be written back")
        self.assertEqual(store.list_chat_messages(self.video["id"], owner=API_OWNER), [])
        self.assertIn("取消", payload["notice"])
        self.assertTrue(store.chat_generation_cancelled(identifier))
        self.assertEqual(
            store.get_chat_generation(identifier, owner=API_OWNER)["status"], "cancelled",
        )
        self.assertEqual(self.ask(generation_id=identifier)[0], 200)
        with store.connect() as db:
            rows = db.execute("SELECT a.status, q.question FROM ai_activity a "
                              "JOIN ai_activity_questions q ON q.activity_id = a.id").fetchall()
            self.assertEqual(db.execute("SELECT COUNT(*) FROM ai_usage").fetchone()[0], 0)
        self.assertEqual([tuple(row) for row in rows], [("cancelled", "字幕在說什麼？")])

    def test_cancelling_an_unknown_generation_is_not_found(self):
        status, _ = self.request("POST", f"/api/chat/generations/{'0' * 36}/cancel")
        self.assertEqual(status, 404)
        status, _ = self.request("GET", f"/api/chat/generations/{'0' * 36}")
        self.assertEqual(status, 404)

    def test_a_foreign_generation_is_invisible(self):
        other = store.create_video("別人的", owner="bob@example.com")
        generation = store.start_chat_generation("", other["id"], "別人的問題", owner="bob@example.com")
        status, _ = self.request("GET", f"/api/chat/generations/{generation['id']}")
        self.assertEqual(status, 404)
        status, _ = self.request("POST", f"/api/chat/generations/{generation['id']}/cancel")
        self.assertEqual(status, 404)


class VisionCapabilityTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=API_OWNER)
        store.replace_segments(
            self.video["id"],
            [{"start_ms": 0, "end_ms": 1000, "source_text": "字幕內容", "translated_text": "字幕內容"}],
            owner=API_OWNER,
        )
        self.storage.objects["local/media.mp4"] = b"video-bytes"

    def test_the_config_reports_whether_frames_are_supported(self):
        with mock.patch.dict(os.environ, {"VIDORA_SEARCH_PROVIDER": "", "SERPKITE_API_KEY": "", "EXA_API_KEY": ""}):
            status, payload = self.request("GET", "/api/config")
        self.assertEqual(status, 200)
        self.assertIn("vision_available", payload)
        self.assertIn("web_search_available", payload)
        self.assertEqual(payload["web_search_available"], payload["google_search_available"])
        self.assertEqual(payload["search"]["provider"], "serpkite")

    def test_the_config_carries_the_caption_style_schema(self):
        """G07: the page builds its style controls from the server's schema."""
        status, payload = self.request("GET", "/api/config")
        schema = payload["caption_style"]
        self.assertEqual(schema["groups"], list(captions.CAPTION_STYLE_GROUPS))
        keys = [field["key"] for field in schema["fields"]]
        for key in ("font_family", "font_color", "caption_alignment", "scale_x", "encoding"):
            self.assertIn(key, keys)
        for field in schema["fields"]:
            if field["type"] == "int":
                self.assertLess(field["min"], field["max"])

    def test_the_config_names_the_running_build(self):
        """G01: the page, the service information and a release tag must agree."""
        status, payload = self.request("GET", "/api/config")
        self.assertEqual(payload["version"], vidora.VERSION)
        self.assertEqual(payload["build_commit"], "", "no commit is recorded unless the image sets one")
        with mock.patch.dict(os.environ, {"VIDORA_BUILD_COMMIT": "a" * 60}):
            _, tagged = self.request("GET", "/api/config")
        self.assertEqual(tagged["build_commit"], "a" * 40, "a git hash is cut to a readable length")
        with mock.patch.dict(os.environ, {"VIDORA_VERSION": "1.24.5"}):
            _, released = self.request("GET", "/api/config")
        self.assertEqual(released["version"], "1.24.5", "CI-provided release versions reach the web app")

    def test_a_disabled_vision_model_is_reported(self):
        with mock.patch.dict(os.environ, {"VIDORA_VISION_MODEL": "none"}):
            status, payload = self.request("GET", "/api/config")
        self.assertFalse(payload["vision_available"])

    def test_a_text_only_deployment_says_so_and_ignores_the_frame(self):
        frame = "data:image/png;base64," + "A" * 40
        with mock.patch.dict(os.environ, {"VIDORA_VISION_MODEL": "off"}):
            status, payload = self.request(
                "POST", f"/api/videos/{self.video['id']}/ask",
                {"question": "字幕在說什麼？", "frame_data_url": frame},
            )
        self.assertEqual(status, 200, payload)
        self.assertIn("不支援畫面", payload["notice"])
        generation = store.get_chat_generation(payload["generation"]["id"], owner=API_OWNER)
        self.assertFalse(generation["context"]["frame"], "the dropped frame must not be claimed as used")

    def test_a_vision_capable_deployment_keeps_the_frame(self):
        frame = "data:image/png;base64," + "A" * 40
        with mock.patch.dict(os.environ, {"VIDORA_VISION_MODEL": "gpt-4o-mini"}):
            status, payload = self.request(
                "POST", f"/api/videos/{self.video['id']}/ask",
                {"question": "畫面裡有什麼？", "frame_data_url": frame},
            )
        self.assertEqual(status, 200, payload)
        self.assertNotIn("不支援畫面", payload["notice"])
        generation = store.get_chat_generation(payload["generation"]["id"], owner=API_OWNER)
        self.assertTrue(generation["context"]["frame"])

    def test_vision_needs_an_api_key_at_all(self):
        with mock.patch.object(server.ai, "has_api_key", return_value=False):
            self.assertFalse(ai.vision_available())


class AskContextTests(ApiTestCase):
    """G10: 送出問題時使用使用者看見的固定快照、時間與摘要版本。"""

    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=API_OWNER)
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 1000, "source_text": "開場介紹", "translated_text": "開場介紹"},
            {"start_ms": 30000, "end_ms": 31000, "source_text": "畫面上的這一段", "translated_text": "畫面上的這一段"},
            {"start_ms": 60000, "end_ms": 61000, "source_text": "結尾", "translated_text": "結尾"},
        ], owner=API_OWNER)
        self.prompts = []
        patcher = mock.patch.object(
            server.ai, "complete", side_effect=lambda messages, **kwargs: self.prompts.append(messages) or "回答",
        )
        patcher.start()
        self.addCleanup(patcher.stop)

    def ask(self, **extra):
        payload = {"question": "這一段在說什麼？"}
        payload.update(extra)
        return self.request("POST", f"/api/videos/{self.video['id']}/ask", payload)

    def prompt_text(self):
        content = self.prompts[-1][-1]["content"]
        return content[0]["text"]

    def test_the_snapshot_time_is_the_one_recorded_and_sent(self):
        status, payload = self.ask(snapshot_time_ms=30000, current_time_ms=45000)
        self.assertEqual(status, 200, payload)
        generation = store.get_chat_generation(payload["generation"]["id"], owner=API_OWNER)
        self.assertEqual(generation["context"]["time_ms"], 30000)
        self.assertEqual(generation["context"]["snapshot_time_ms"], 30000)
        self.assertIn("00:00:30", self.prompt_text(), "the snapshot moment must be named in the prompt")

    def test_the_cues_around_the_snapshot_join_the_context(self):
        self.ask(snapshot_time_ms=30000)
        self.assertIn("畫面上的這一段", self.prompt_text())
        self.assertIn("目前影片時間：00:00:30\n畫面擷取時間：未附上畫面", self.prompt_text())

    def test_the_full_transcript_is_sent_even_without_retrieval_matches(self):
        for owner in (API_OWNER, OTHER_OWNER):
            other = store.create_video("不相關的影片", owner=owner)
            store.replace_segments(other["id"], [
                {"start_ms": 0, "end_ms": 1000, "source_text": "PRIVATE_OTHER_VIDEO", "translated_text": ""},
            ], owner=owner)
        with mock.patch.object(server.rag, "retrieve", return_value=[]), \
                mock.patch.object(server.rag, "nearby", return_value=[]):
            status, payload = self.ask(snapshot_time_ms=30000)
        self.assertEqual(status, 200, payload)
        text = self.prompt_text()
        transcript = text.split("影片逐字稿（完整）：\n", 1)[1].split("影片字幕檢索結果：", 1)[0]
        for cue in ("[00:00:00–00:00:01] 原文：開場介紹", "[00:00:30–00:00:31] 原文：畫面上的這一段",
                    "[00:01:00–00:01:01] 原文：結尾"):
            self.assertIn(cue, transcript)
        self.assertLess(transcript.index("開場介紹"), transcript.index("畫面上的這一段"))
        self.assertLess(transcript.index("畫面上的這一段"), transcript.index("結尾"))
        self.assertIn("繁中：結尾", transcript)
        self.assertNotIn("PRIVATE_OTHER_VIDEO", text)
        self.assertEqual(payload["sources"], [])
        self.assertEqual(payload["context"]["transcript_status"], "full")
        self.assertTrue(all(message["context"]["transcript_status"] == "full" for message in payload["messages"]))

    def test_the_transcript_uses_the_current_subtitle_revision(self):
        self.ask()
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 1000, "source_text": "最新修訂", "translated_text": "新的譯文"},
        ], owner=API_OWNER)
        status, payload = self.ask()
        self.assertEqual(status, 200, payload)
        self.assertIn("原文：最新修訂\n繁中：新的譯文", self.prompt_text())
        self.assertNotIn("開場介紹", self.prompt_text())
        self.assertEqual(payload["context"]["subtitle_revision"], store.subtitle_revision(self.video["id"], owner=API_OWNER))

    def test_a_long_transcript_is_explicitly_partial_and_does_not_send_omitted_history(self):
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 1000, "source_text": "長逐字稿" * 2000, "translated_text": ""},
        ], owner=API_OWNER)
        with mock.patch.dict(os.environ, {"VIDORA_ASK_BUDGET_TOKENS": "2000"}), \
                mock.patch.object(server.rag, "retrieve", return_value=[]), \
                mock.patch.object(server.rag, "nearby", return_value=[]):
            status, payload = self.ask(history=[{"role": "user", "content": "HISTORY_NOT_FORWARDED"}])
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["context"]["transcript_status"], "partial")
        self.assertIn("影片逐字稿（超過長度上限，僅附上部分內容）", self.prompt_text())
        self.assertIn("整部逐字稿（縮短）", payload["notice"])
        self.assertIn("先前的對話（略過）", payload["notice"])
        self.assertNotIn("HISTORY_NOT_FORWARDED", json.dumps(self.prompts[-1]))
        self.assertEqual(len(self.prompts[-1]), 2)

    def test_a_transcript_that_cannot_fit_is_explicitly_omitted(self):
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 1000, "source_text": "長逐字稿" * 2000, "translated_text": ""},
        ], owner=API_OWNER)
        with mock.patch.dict(os.environ, {"VIDORA_ASK_BUDGET_TOKENS": "2000"}):
            status, payload = self.ask(snapshot_time_ms=0)
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["context"]["transcript_status"], "omitted")
        self.assertIn("影片逐字稿（超過長度上限，未附上）", self.prompt_text())
        self.assertIn("整部逐字稿（略過）", payload["notice"])

    def test_a_frame_without_subtitles_still_names_its_time_and_missing_transcript(self):
        store.replace_segments(self.video["id"], [], owner=API_OWNER)
        frame = "data:image/jpeg;base64,YWJj"
        with mock.patch.object(server.ai, "vision_available", return_value=True):
            status, payload = self.ask(snapshot_time_ms=30000, frame_data_url=frame)
        self.assertEqual(status, 200, payload)
        self.assertIn("目前影片時間：00:00:30\n畫面擷取時間：00:00:30", self.prompt_text())
        self.assertIn("影片逐字稿（尚無字幕）", self.prompt_text())
        self.assertEqual(self.prompts[-1][-1]["content"][1]["image_url"]["url"], frame)
        self.assertEqual(payload["context"]["transcript_status"], "unavailable")
        self.assertTrue(payload["context"]["frame_attachment"])
        self.assertEqual(payload["context"]["frame_status"], "sent")
        self.assertEqual(payload["messages"][0]["context"]["frame_thumbnail"], frame)
        self.assertEqual(payload["messages"][0]["context"]["frame_status"], "sent")
        status, loaded = self.request("GET", f"/api/videos/{self.video['id']}/chat")
        self.assertEqual(status, 200, loaded)
        self.assertEqual(loaded["messages"][0]["context"], payload["messages"][0]["context"])
        self.assertNotIn("frame_thumbnail", loaded["messages"][1]["context"])

    def test_a_failed_model_does_not_claim_the_frame_was_used(self):
        frame = "data:image/jpeg;base64,YWJj"
        with mock.patch.object(server.ai, "vision_available", return_value=True), \
                mock.patch.object(server.ai, "complete", side_effect=RuntimeError("provider failed")) as complete:
            status, payload = self.ask(snapshot_time_ms=30000, frame_data_url=frame)
        self.assertEqual(status, 200, payload)
        self.assertEqual(complete.call_args.args[0][-1]["content"][1]["image_url"]["url"], frame)
        self.assertEqual(payload["context"]["frame_status"], "failed")
        self.assertIn("字幕檢索結果", payload["notice"])
        saved = store.list_chat_messages(self.video["id"], owner=API_OWNER)
        self.assertEqual(saved[0]["context"]["frame_thumbnail"], frame)
        self.assertTrue(all(message["context"]["frame_status"] == "failed" for message in saved))

    def test_an_unsupported_frame_is_not_in_the_model_request(self):
        frame = "data:image/jpeg;base64,YWJj"
        with mock.patch.object(server.ai, "vision_available", return_value=False):
            status, payload = self.ask(frame_data_url=frame)
        self.assertEqual(status, 200, payload)
        self.assertEqual([part["type"] for part in self.prompts[-1][-1]["content"]], ["text"])
        self.assertFalse(payload["context"]["frame_attachment"])
        self.assertEqual(payload["context"]["frame_status"], "unavailable")
        self.assertEqual(payload["messages"][0]["context"]["frame_thumbnail"], frame)
        self.assertEqual(payload["messages"][0]["context"]["frame_status"], "unavailable")

    def test_a_frame_without_an_api_key_is_never_claimed_as_sent(self):
        with mock.patch.object(server.ai, "has_api_key", return_value=False):
            status, payload = self.ask(frame_data_url="data:image/jpeg;base64,YWJj")
        self.assertEqual(status, 200, payload)
        self.assertEqual(self.prompts, [])
        self.assertFalse(payload["context"]["frame_attachment"])
        self.assertEqual(payload["context"]["frame_status"], "unavailable")

    def test_a_text_question_does_not_claim_a_frame(self):
        status, payload = self.ask()
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["context"]["frame_status"], "")
        self.assertFalse(payload["context"]["frame_attachment"])
        self.assertEqual(payload["messages"][0]["context"]["frame_thumbnail"], "")

    def test_the_context_has_a_length_limit(self):
        with mock.patch.object(server, "MAX_ASK_CONTEXT_CHARS", 40):
            status, payload = self.ask(snapshot_time_ms=30000)
        self.assertEqual(status, 200)
        self.assertIn("字元", payload["notice"] or "")

    def test_a_fresh_summary_is_used_and_its_revision_recorded(self):
        complete_summary = (
            "## Core conclusion\n\n這是完整總結\n\n"
            "## Chapter highlights\n\n- 主要重點\n\n"
            "## Key quotes\n\n- 可核對引述\n\n"
            "## Action items\n\n- 後續行動"
        )
        store.save_reading_assets(
            self.video["id"], {"summary_full_original": complete_summary},
            owner=API_OWNER, source_revision=store.subtitle_revision(self.video["id"], owner=API_OWNER),
        )
        status, payload = self.ask(snapshot_time_ms=0)
        self.assertEqual(status, 200, payload)
        self.assertIn(complete_summary, self.prompt_text())
        generation = store.get_chat_generation(payload["generation"]["id"], owner=API_OWNER)
        self.assertEqual(generation["context"]["summary_revision"], 1)
        self.assertEqual(generation["context"]["summary_kind"], "summary_full_original")

    def test_a_stale_summary_is_refused_and_not_reported(self):
        store.save_reading_assets(
            self.video["id"], {"summary_full_original": "舊的總結"},
            owner=API_OWNER, source_revision=1,
        )
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 1000, "source_text": "改過的字幕", "translated_text": "改過的字幕"},
        ], owner=API_OWNER)
        status, payload = self.ask(snapshot_time_ms=0)
        self.assertEqual(status, 200, payload)
        self.assertNotIn("舊的總結", self.prompt_text(), "a stale summary must never be sent")
        self.assertNotIn("較舊的字幕", payload["notice"] or "",
                         "stale summaries are handled silently, not announced in the answer")
        generation = store.get_chat_generation(payload["generation"]["id"], owner=API_OWNER)
        self.assertEqual(generation["context"]["summary_revision"], 0)
        self.assertEqual(generation["context"]["summary_kind"], "")

    def test_a_missing_summary_is_simply_absent(self):
        status, payload = self.ask(snapshot_time_ms=0)
        self.assertEqual(status, 200, payload)
        self.assertNotIn("影片原文摘要", self.prompt_text())
        self.assertNotIn("較舊的字幕", payload["notice"] or "")

    def test_another_owner_summary_is_never_used(self):
        other = store.create_video("別人的影片", owner="bob@example.com")
        store.replace_segments(other["id"], [
            {"start_ms": 0, "end_ms": 1000, "source_text": "別人的字幕", "translated_text": ""},
        ], owner="bob@example.com")
        store.save_reading_assets(
            other["id"], {"summary_full_original": "別人的總結"},
            owner="bob@example.com", source_revision=1,
        )
        self.ask(snapshot_time_ms=0)
        self.assertNotIn("別人的總結", self.prompt_text())


class NearbyContextTests(unittest.TestCase):
    """A question about "this part" needs the cues around the snapshot."""

    def setUp(self):
        # One short cue every ten seconds, so a gap always exists between them.
        self.segments = [
            {"id": index, "start_ms": index * 10000, "end_ms": index * 10000 + 900,
             "source_text": f"line {index}", "translated_text": ""}
            for index in range(4)
        ]

    def test_the_nearest_cue_comes_first(self):
        # 15s sits between cue 1 (ends 10.9s) and cue 2 (starts 20s).
        found = rag.nearby(self.segments, 15000, limit=2)
        self.assertEqual([item["id"] for item in found], [1, 2])

    def test_a_cue_covering_the_moment_counts_as_distance_zero(self):
        # The covering cue first, then the ones inside the default radius (20s).
        found = rag.nearby(self.segments, 500, limit=3)
        self.assertEqual([item["id"] for item in found], [0, 1, 2])

    def test_far_cues_are_left_out(self):
        self.assertEqual(rag.nearby(self.segments, 15000, limit=3, radius_ms=1000), [])

    def test_merging_keeps_one_copy_of_each_cue(self):
        retrieved = [self.segments[0], self.segments[1]]
        merged = rag.merge_context(retrieved, [self.segments[1], self.segments[2]])
        self.assertEqual([item["id"] for item in merged], [0, 1, 2])

    def test_a_nonsense_time_is_ignored(self):
        self.assertEqual(rag.nearby(self.segments, "later", limit=3), [])


class AskMetadataTests(ApiTestCase):
    """AAI-02／AAI-05：每次提問都留下可追溯的脈絡、模型與用量。"""

    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=API_OWNER)
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 1000, "source_text": "開場介紹", "translated_text": "開場介紹"},
            {"start_ms": 30000, "end_ms": 31000, "source_text": "畫面上的這一段", "translated_text": "畫面上的這一段"},
        ], owner=API_OWNER)
        self.prompts = []
        patcher = mock.patch.object(
            server.ai, "complete", side_effect=lambda messages, **kwargs: self.prompts.append(messages) or "回答",
        )
        patcher.start()
        self.addCleanup(patcher.stop)

    def ask(self, **extra):
        payload = {"question": "這一段在說什麼？"}
        payload.update(extra)
        return self.request("POST", f"/api/videos/{self.video['id']}/ask", payload)

    def test_the_answer_names_the_model_and_the_usage(self):
        with mock.patch.object(server.usage, "last_usage", return_value={
            "input_tokens": 120, "output_tokens": 45, "total_tokens": 165,
        }), mock.patch.object(server.usage, "last_request_metadata", return_value={
            "usage_id": "usage-1", "provider": "測試服務", "model": "test-model",
        }):
            status, payload = self.ask(snapshot_time_ms=30000)
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["model"]["model_id"], "test-model")
        self.assertEqual(payload["model"]["provider"], "測試服務")
        self.assertEqual(payload["usage"]["input_tokens"], 120)
        self.assertEqual(payload["usage"]["total_tokens"], 165)
        self.assertEqual(payload["usage_id"], "usage-1")

    def test_the_usage_survives_a_reload(self):
        with mock.patch.object(server.usage, "last_usage", return_value={"input_tokens": 7}), \
             mock.patch.object(server.usage, "last_request_metadata", return_value={"model": "m"}):
            self.ask()
        status, payload = self.request("GET", f"/api/videos/{self.video['id']}/chat")
        self.assertEqual(status, 200, payload)
        answer = [message for message in payload["messages"] if message["role"] == "assistant"][0]
        self.assertEqual(answer["metadata"]["usage"]["input_tokens"], 7)
        self.assertEqual(answer["metadata"]["model"]["model_id"], "m")

    def test_a_provider_that_reports_nothing_invents_no_count(self):
        with mock.patch.object(server.usage, "last_usage", return_value={}), \
             mock.patch.object(server.usage, "last_request_metadata", return_value={"model": "m"}):
            status, payload = self.ask()
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["usage"], {})

    def test_the_question_keeps_its_line_breaks(self):
        self.ask(question="第一行\n第二行\n    縮排的程式碼")
        text = self.prompts[-1][-1]["content"][0]["text"]
        self.assertIn("第一行\n第二行\n    縮排的程式碼", text)

    def test_a_too_long_question_is_refused_with_a_readable_message(self):
        status, payload = self.ask(question="長" * (server.MAX_ASK_QUESTION_CHARS + 10))
        self.assertEqual(status, 400, payload)
        self.assertIn("太長", payload["error"])
        self.assertEqual(self.prompts, [], "a refused question must not reach the model")

    def test_the_context_of_the_question_is_saved(self):
        status, payload = self.ask(snapshot_time_ms=30000)
        self.assertEqual(status, 200, payload)
        question = [message for message in payload["messages"] if message["role"] == "user"][0]
        self.assertEqual(question["context"]["snapshot_time_ms"], 30000)
        self.assertIn("subtitle_revision", question["context"])
        self.assertIn("source_ids", question["context"])

    def test_the_citations_point_at_the_cues_and_the_web_results(self):
        status, payload = self.ask(snapshot_time_ms=30000)
        self.assertEqual(status, 200, payload)
        kinds = {citation["kind"] for citation in payload["citations"]}
        self.assertEqual(kinds, {"video"})
        for citation in payload["citations"]:
            self.assertTrue(citation["source_id"].startswith("cue-"))
            self.assertIn("start_ms", citation)
            self.assertIn("subtitle_revision", citation)

    def test_a_bad_frame_never_leaves_a_running_generation(self):
        status, payload = self.ask(frame_data_url="data:image/jpeg;base64,!!!not-base64!!!")
        self.assertEqual(status, 400, payload)
        generations = store.list_chat_generations(self.video["id"], owner=API_OWNER)
        self.assertEqual([generation["status"] for generation in generations], ["failed"])


class AskBudgetTests(unittest.TestCase):
    """AAI-07：一次請求共用一個預算，超過的部分要說清楚。"""

    def test_a_part_that_does_not_fit_is_shortened_first(self):
        budget = budget_module.Budget(total=2000)
        budget.add("question", "問題", required=True)
        budget.add("web", "網路" * 2000)
        kept = budget.allocate()
        self.assertIn("question", kept)
        self.assertIn("web", kept, "a part with room left is shortened, not thrown away")
        self.assertLess(len(kept["web"]), len("網路" * 2000))
        self.assertEqual(budget.dropped[0]["reason"], "shortened")

    def test_a_part_with_no_room_is_left_out(self):
        budget = budget_module.Budget(total=2000)
        budget.add("question", "問" * 1300, required=True)
        budget.add("web", "網路" * 2000)
        kept = budget.allocate()
        self.assertNotIn("web", kept)
        self.assertEqual(budget.dropped[0]["reason"], "omitted")

    def test_the_parts_are_given_up_in_a_fixed_order(self):
        budget = budget_module.Budget(total=2000)
        budget.add("question", "問題", required=True)
        budget.add("cues", "字幕" * 60, required=True)
        budget.add("web", "網" * 2000)
        budget.add("history", "歷" * 2000)
        budget.add("summary", "摘" * 2000)
        kept = budget.allocate()
        self.assertIn("question", kept)
        self.assertIn("cues", kept, "the cues stay as long as there is room")
        self.assertIn("summary", kept, "the summary outranks the web results")
        self.assertNotIn("web", kept, "the web results are the first to go")
        self.assertNotIn("history", kept)
        self.assertEqual(
            [item["part"] for item in budget.dropped],
            ["web", "history", "summary"],
        )

    def test_the_transcript_outranks_supplementary_context(self):
        budget = budget_module.Budget(total=2000)
        budget.add("question", "問題", required=True)
        budget.add("transcript", "逐字稿" * 2000)
        for part in ("summary", "history", "web"):
            budget.add(part, "內容" * 100)
        kept = budget.allocate()
        self.assertIn("transcript", kept)
        self.assertLessEqual(budget.used_tokens(), budget.context_limit)
        self.assertEqual([item["part"] for item in budget.dropped], ["web", "history", "summary", "transcript"])
        self.assertIn("整部逐字稿（縮短）", budget.report())

    def test_empty_optional_parts_are_not_reported_as_omitted(self):
        budget = budget_module.Budget(total=2000)
        budget.add("question", "問" * 2000, required=True)
        for part in ("transcript", "summary", "history", "web"):
            budget.add(part, "")
        budget.allocate()
        self.assertEqual(budget.report(), "")

    def test_the_cues_are_never_given_up(self):
        budget = budget_module.Budget(total=2000)
        budget.add("question", "問題", required=True)
        budget.add("cues", "字幕" * 600, required=True)
        budget.add("web", "網" * 4000)
        budget.allocate()
        self.assertIn("cues", budget.kept)
        self.assertNotIn("web", budget.kept)

    def test_the_whole_request_never_grows_past_the_budget(self):
        budget = budget_module.Budget(total=2000)
        budget.add("question", "問題", required=True)
        budget.add("cues", "字幕" * 4000, required=True)
        budget.add("web", "網" * 4000)
        budget.add("summary", "摘" * 4000)
        kept = budget.allocate()
        self.assertLessEqual(budget.used_tokens(), budget.context_limit)
        self.assertLessEqual(len(kept["cues"]), budget.context_limit * budget_module.CHARS_PER_TOKEN)

    def test_what_was_dropped_is_reported(self):
        budget = budget_module.Budget(total=2000)
        budget.add("question", "問" * 1300, required=True)
        budget.add("web", "網路" * 2000)
        budget.allocate()
        report = budget.report()
        self.assertIn("網路搜尋結果", report)
        self.assertIn("略過", report)

    def test_a_request_that_fits_says_nothing(self):
        budget = budget_module.Budget(total=8000)
        budget.add("question", "問題", required=True)
        budget.add("cues", "字幕片段", required=True)
        budget.allocate()
        self.assertEqual(budget.report(), "")

    def test_the_budget_comes_from_the_environment(self):
        with mock.patch.dict(os.environ, {"VIDORA_ASK_BUDGET_TOKENS": "12000"}):
            self.assertEqual(budget_module.budget_tokens(), 12000)

    def test_an_absurd_budget_still_leaves_room_for_the_answer(self):
        with mock.patch.dict(os.environ, {"VIDORA_ASK_BUDGET_TOKENS": "10"}):
            self.assertGreaterEqual(budget_module.budget_tokens(), 2000)


class SearchAdapterTests(unittest.TestCase):
    """AAI-06：搜尋結果有統一格式，SerpKite 與 Exa 可以更換。"""

    def setUp(self):
        self.environ = mock.patch.dict(os.environ, {}, clear=False)
        self.environ.start()
        self.addCleanup(self.environ.stop)
        for name in ("SERPKITE_API_KEY", "EXA_API_KEY", "VIDORA_SEARCH_PROVIDER",
                     "GOOGLE_SEARCH_API_KEY", "GOOGLE_SEARCH_ENGINE_ID", "BRAVE_SEARCH_API_KEY"):
            os.environ.pop(name, None)
        self.stored = mock.patch.object(search, "_stored_row", return_value={})
        self.stored.start()
        self.addCleanup(self.stored.stop)

    def test_a_deployment_without_a_key_reports_the_search_as_unavailable(self):
        status = search.status()
        self.assertFalse(status["available"])
        self.assertEqual(status["provider"], "serpkite")
        self.assertIn("未啟用", status["notice"])
        self.assertNotIn("retirement", status)

    def test_serpkite_is_the_default_provider(self):
        os.environ["SERPKITE_API_KEY"] = "key"
        status = search.status()
        self.assertTrue(status["available"])
        self.assertEqual(status["provider"], "serpkite")
        self.assertEqual(status["label"], "SerpKite")

    def test_exa_can_be_chosen_from_the_environment(self):
        os.environ["VIDORA_SEARCH_PROVIDER"] = "exa"
        os.environ["EXA_API_KEY"] = "key"
        status = search.status()
        self.assertTrue(status["available"])
        self.assertEqual(status["provider"], "exa")
        self.assertEqual(status["label"], "Exa")

    def test_serpkite_uses_a_bearer_token_and_the_shared_fields(self):
        os.environ["SERPKITE_API_KEY"] = "serpkite-secret"
        payload = {"results": [
            {"title": "標題", "link": "https://example.com/a", "snippet": "摘要"},
            {"title": "壞連結", "link": "javascript:alert(1)", "snippet": "不該出現"},
        ]}
        with mock.patch.object(search.urllib.request, "urlopen", return_value=_FakeResponse(payload)) as urlopen:
            results = search.search("查詢", limit=5)
        request = urlopen.call_args.args[0]
        self.assertEqual(request.full_url, "https://api.serpkite.com/v1/search")
        self.assertEqual(request.get_header("Authorization"), "Bearer serpkite-secret")
        self.assertEqual(json.loads(request.data)["q"], "查詢")
        self.assertEqual(len(results), 1)
        for field in search.RESULT_FIELDS:
            self.assertIn(field, results[0])
        self.assertEqual(results[0]["provider"], "serpkite")
        self.assertEqual(results[0]["url"], "https://example.com/a")
        self.assertTrue(results[0]["retrieved_at"])

    def test_exa_sends_its_key_header_and_joins_highlights(self):
        os.environ["VIDORA_SEARCH_PROVIDER"] = "exa"
        os.environ["EXA_API_KEY"] = "exa-secret"
        payload = {"results": [
            {"title": "Exa 結果", "url": "https://example.com/exa", "highlights": ["第一段", "第二段"]},
            {"title": "沒有網址", "highlights": ["略過"]},
        ]}
        with mock.patch.object(search.urllib.request, "urlopen", return_value=_FakeResponse(payload)) as urlopen:
            results = search.search("查詢", limit=3)
        request = urlopen.call_args.args[0]
        self.assertEqual(request.full_url, "https://api.exa.ai/search")
        self.assertEqual(request.get_header("X-api-key"), "exa-secret")
        body = json.loads(request.data)
        self.assertEqual(body["query"], "查詢")
        self.assertEqual(body["numResults"], 3)
        self.assertEqual(len(results), 1)
        self.assertEqual(results[0]["snippet"], "第一段 第二段")
        self.assertEqual(results[0]["provider"], "exa")

    def test_a_rate_limited_provider_says_so(self):
        os.environ["SERPKITE_API_KEY"] = "key"
        error = __import__("urllib.error", fromlist=["HTTPError"]).HTTPError(
            "https://example.com", 429, "Too Many Requests", {}, None,
        )
        with mock.patch.object(search.urllib.request, "urlopen", side_effect=error):
            with self.assertRaises(search.SearchError) as caught:
                search.search("查詢")
        self.assertIn("流量", str(caught.exception))

    def test_a_search_without_a_key_never_reaches_the_network(self):
        with mock.patch.object(search.urllib.request, "urlopen") as urlopen:
            with self.assertRaises(search.SearchUnavailable):
                search.search("查詢")
        urlopen.assert_not_called()

    def test_the_other_provider_is_used_when_the_primary_has_no_key(self):
        os.environ["EXA_API_KEY"] = "exa-secret"
        payload = {"results": [{"title": "備援", "url": "https://example.com/b"}]}
        with mock.patch.object(search.urllib.request, "urlopen", return_value=_FakeResponse(payload)) as urlopen:
            results = search.search("查詢")
        self.assertEqual(urlopen.call_args.args[0].full_url, "https://api.exa.ai/search")
        self.assertEqual(results[0]["provider"], "exa")
        self.assertIn("備援", search.status()["notice"])
        self.assertEqual(search.status()["label"], "Exa")

    def test_disabled_fallback_does_not_borrow_the_other_key(self):
        search._stored_row.return_value = {"provider": "serpkite", "fallback_enabled": 0}
        os.environ["EXA_API_KEY"] = "exa-secret"
        with mock.patch.object(search.urllib.request, "urlopen") as urlopen:
            with self.assertRaises(search.SearchUnavailable):
                search.search("查詢")
        urlopen.assert_not_called()

class _FakeResponse:
    """A minimal stand-in for the object urlopen returns."""

    def __init__(self, payload):
        self._body = json.dumps(payload).encode("utf-8")

    def read(self):
        return self._body

    def __enter__(self):
        return self

    def __exit__(self, *_):
        return False
