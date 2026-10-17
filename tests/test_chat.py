import unittest

from vidora import server, store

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

    def test_answers_reference_the_segments_they_used(self):
        # Without an AI key the answer comes from transcript retrieval, which must
        # still point back at the cues it used.
        status, payload = self.ask(question="字幕會保留嗎？")
        self.assertEqual(status, 200)
        self.assertTrue(payload["sources"], "the answer must point back at its sources")
        saved = store.list_chat_messages(self.video["id"], owner=API_OWNER)[1]
        self.assertTrue(saved["sources"])
        self.assertEqual(saved["sources"][0]["source_text"], "Vidora 會保留字幕")