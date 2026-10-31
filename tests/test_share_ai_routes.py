"""Share-link Ask AI over HTTP: policy, charging, stop and scoping."""
import json
import os
import unittest
from unittest import mock

from vidora import auth, membership, server, share_ai, sharing, store, usage

from . import test_sharing as fixtures
from .helpers import ApiTestCase
from .test_sharing import AUTH_ENV, OTHER, OWNER, seed_video, token_of


PROVIDER = {
    "api_key": "mock-provider-key-0123456789", "base_url": "https://provider.example/v1",
    "model": "mock-model", "service_id": "service-one", "service_name": "測試供應商",
}
GUEST = "visitor@example.net"
ANSWER = "字幕提到對方在 00:00 打了招呼。"


def charged_answer(*_args, **_kwargs):
    """Stand in for ai.complete and keep the real charging path."""
    return usage.call(PROVIDER, "chat", lambda: ANSWER)


class ShareAIRouteTests(ApiTestCase):
    http = fixtures.SharingRouteTests.http

    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, AUTH_ENV)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.video = seed_video()
        self.storage.objects[self.video["media_key"]] = b"0123456789abcdef"
        self.owner_cookie = f'{auth.COOKIE_NAME}={auth.create_session(OWNER, "owner")}'
        self.owner_path = f"/api/videos/{self.video['id']}/shares"
        for name, value in (("complete", charged_answer), ("chat_model", lambda: "mock-model"),
                            ("chat_provider", lambda *a, **k: PROVIDER), ("vision_available", lambda: False)):
            patcher = mock.patch.object(server.ai, name, value)
            patcher.start()
            self.addCleanup(patcher.stop)

    def create(self, **settings):
        status, _, body = self.http("POST", self.owner_path, settings, self.owner_cookie)
        self.assertEqual(status, 201, body)
        return json.loads(body)["share"]

    def open(self, created, cookie=""):
        status, headers, body = self.http("POST", created["path"] + "open", {}, cookie)
        self.assertEqual(status, 200, body)
        self.view_cookie = headers.get("Set-Cookie").split(";", 1)[0]
        return json.loads(body), self.view_cookie

    def configure(self, share_id, payload, cookie=None, path=None):
        status, _, body = self.http("PUT", (path or self.owner_path) + f"/{share_id}", payload,
                                    cookie or self.owner_cookie)
        self.assertEqual(status, 200, body)
        return json.loads(body)["share"]

    def ask(self, created, request_id="request-0001", question="對方說了什麼？", cookie=None, suffix="ai", **extra):
        cookie = self.view_cookie if cookie is None else cookie
        payload = {"question": question, **extra}
        if request_id is not None:
            payload["request_id"] = request_id
        return self.http("POST", created["path"] + suffix, payload, cookie)

    def query(self, sql, parameters=()):
        with store.connect() as db:
            return [dict(row) for row in db.execute(sql, parameters)]

    def monthly(self, owner):
        rows = self.query("SELECT requests FROM ai_monthly_usage WHERE owner = ?", (owner,))
        return rows[0]["requests"] if rows else 0

    def add_account(self, email, role="guest", guest_limit=None, quota_mode="inherit"):
        now = store._now()
        with store.connect() as db:
            db.execute(
                "INSERT INTO admin_users(email, enabled, source, membership_role, monthly_limit, guest_quota_mode, "
                "guest_monthly_limit, created_at, updated_at) VALUES (?, 1, 'database', ?, NULL, ?, ?, ?, ?)",
                (email, role, quota_mode, guest_limit, now, now),
            )
            db.execute("UPDATE membership_settings SET guest_monthly_limit = 1 WHERE id = 1")

    # -- policy surfaces -------------------------------------------------

    def test_new_links_open_with_ask_ai_off_and_no_prefilled_anonymous_allowance(self):
        created = self.create()
        body, _ = self.open(created)
        self.assertEqual(body["view"]["ai"], {
            "enabled": False, "anonymous": {"configured": False, "limit": None, "remaining": None}, "revision": 0,
            # The guest page offers the same switches a signed-in viewer has, so
            # the payload says whether web search is usable without naming keys.
            "web_search": {"available": False, "label": "SerpKite"},
            "vision_available": False,
            # Anonymous guests keep their conversation only in the page; a
            # signed-in viewer gets isolated memory for this share and video.
            "memory": {"enabled": False, "authenticated": False, "scope": "anonymous"},
        })
        self.assertNotIn(OWNER, json.dumps(body))

    def test_owner_toggles_ai_and_sees_remaining_allowance_while_viewers_never_see_the_owner(self):
        created = self.create()
        view, _ = self.open(created)
        self.assertEqual(view["view"]["ai"]["enabled"], False)
        updated = self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 3})
        self.assertEqual((updated["allow_ai"], updated["ai_anonymous_remaining"]), (True, 3))
        body, _ = self.open(created)
        self.assertEqual(body["view"]["ai"]["anonymous"], {"configured": True, "limit": 3, "remaining": 3})
        self.assertNotIn("ai_anonymous_used", json.dumps(body))

    def test_only_the_owner_may_change_the_policy_and_stale_revisions_are_refused(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True})
        other = f'{auth.COOKIE_NAME}={auth.create_session(OTHER, "owner")}'
        status, _, _ = self.http("PUT", self.owner_path + f"/{created['id']}", {"allow_ai": False}, other)
        self.assertEqual(status, 404)
        status, _, body = self.http("PUT", self.owner_path + f"/{created['id']}",
                                    {"allow_ai": False, "expected_revision": 0}, self.owner_cookie)
        self.assertEqual(status, 409, body)
        closed = self.configure(created["id"], {"allow_ai": False, "expected_revision": 1})
        self.assertEqual(closed["allow_ai"], False)

    def test_policy_values_are_validated_before_anything_changes(self):
        created = self.create()
        for payload in ({"allow_ai": "yes"}, {"ai_anonymous_limit": -1}, {"ai_anonymous_limit": 1_000_001},
                        {"ai_anonymous_limit": 1.5}):
            with self.subTest(payload=payload):
                status, _, _ = self.http("PUT", self.owner_path + f"/{created['id']}", payload, self.owner_cookie)
                self.assertEqual(status, 400)
        self.assertFalse(sharing.list_shares(self.video["id"], OWNER)[0]["allow_ai"])

    # -- asking ----------------------------------------------------------

    def test_retrieval_only_questions_save_actual_viewers_and_questions_without_charging_or_saving_answers(self):
        self.add_account(GUEST)
        created = self.create(allow_ai=True, ai_anonymous_limit=3)
        self.open(created)
        guest_cookie = f'{auth.COOKIE_NAME}={auth.create_session(GUEST, "visitor")}'
        for index, viewer_cookie in enumerate((self.view_cookie, f"{self.view_cookie}; {guest_cookie}")):
            with mock.patch.object(server.ai, "has_api_key", return_value=False), \
                    mock.patch.object(server.ai, "complete") as complete:
                status, _, body = self.ask(created, request_id=f"retrieval-{index}", cookie=viewer_cookie,
                                           question="private-question-not-for-activity")
            self.assertEqual(status, 200, body)
            self.assertTrue(json.loads(body)["answer"])
            self.assertEqual(json.loads(body)["usage"], {})
            complete.assert_not_called()
        rows = self.query("SELECT * FROM ai_activity ORDER BY rowid")
        self.assertEqual([(row["owner"], row["viewer_type"], row["status"], row["kind"]) for row in rows],
                         [("anonymous", "anonymous", "retrieval", "retrieval"),
                          (GUEST, "account", "retrieval", "retrieval")])
        for row in rows:
            self.assertEqual((row["share_id"], row["video_id"], row["operation"]),
                             (created["id"], self.video["id"], "分享連結提問"))
            self.assertEqual((row["model"], row["service_name"]), ("", ""))
            self.assertIsNone(row["input_tokens"])
            self.assertIsNone(row["output_tokens"])
        questions = self.query("SELECT activity_id, question FROM ai_activity_questions")
        self.assertEqual({row["activity_id"] for row in questions}, {row["id"] for row in rows})
        self.assertTrue(all(row["question"] == "private-question-not-for-activity" for row in questions))
        self.assertNotIn("answer", questions[0])
        self.assertEqual(self.query("SELECT id FROM ai_usage"), [])
        self.assertEqual(self.query("SELECT usage_id FROM ai_cost_ledger"), [])
        self.assertEqual(self.query("SELECT requests FROM ai_monthly_usage"), [])
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["ai_anonymous_used"], 0)

    def test_no_context_fallback_records_an_activity_even_with_a_configured_model(self):
        store.replace_segments(self.video["id"], [], owner=OWNER)
        created = self.create(allow_ai=True, ai_anonymous_limit=1)
        self.open(created)
        with mock.patch.object(server.rag, "retrieve", return_value=[]), \
                mock.patch.object(server.rag, "nearby", return_value=[]), \
                mock.patch.object(server.ai, "complete") as complete:
            status, _, body = self.ask(created)
        self.assertEqual(status, 200, body)
        complete.assert_not_called()
        self.assertEqual(self.query("SELECT status, kind FROM ai_activity"),
                         [{"status": "retrieval", "kind": "retrieval"}])
        self.assertEqual(self.query("SELECT id FROM ai_usage"), [])

    def test_viewers_receive_only_the_vision_capability_not_provider_configuration(self):
        created = self.create(allow_ai=True, ai_anonymous_limit=1)
        with mock.patch.object(server.ai, "vision_available", return_value=True):
            payload, _ = self.open(created)
        self.assertTrue(payload["view"]["ai"]["vision_available"])
        for private in (PROVIDER["api_key"], PROVIDER["base_url"], OWNER):
            self.assertNotIn(private, json.dumps(payload))

    def test_the_full_transcript_is_scoped_to_the_shared_video_without_retrieval_matches(self):
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 1000, "source_text": "Opening", "translated_text": "開場"},
            {"start_ms": 30000, "end_ms": 31000, "source_text": "Middle", "translated_text": "中段"},
            {"start_ms": 600000, "end_ms": 601000, "source_text": "Ending", "translated_text": "結尾"},
        ], owner=OWNER)
        for owner in (OWNER, OTHER):
            other = store.create_video("不在此分享中的影片", owner=owner)
            store.replace_segments(other["id"], [
                {"start_ms": 0, "end_ms": 1000, "source_text": "PRIVATE_OTHER_VIDEO", "translated_text": ""},
            ], owner=owner)
        created = self.create(allow_ai=True, ai_anonymous_limit=2)
        self.open(created)
        prompts = []
        def record(messages, **kwargs):
            prompts.append(messages)
            return charged_answer()
        with mock.patch.object(server.rag, "retrieve", return_value=[]), \
                mock.patch.object(server.rag, "nearby", return_value=[]), \
                mock.patch.object(server.ai, "complete", side_effect=record):
            status, _, body = self.ask(created, snapshot_time_ms=30000)
            self.assertEqual(status, 200, body)
            payload = json.loads(body)
            text = prompts[-1][-1]["content"][0]["text"]
            self.assertIn("影片逐字稿（完整）", text)
            for cue in ("[00:00:00–00:00:01] 原文：Opening\n繁中：開場",
                        "[00:00:30–00:00:31] 原文：Middle\n繁中：中段",
                        "[00:10:00–00:10:01] 原文：Ending\n繁中：結尾"):
                self.assertIn(cue, text)
            self.assertLess(text.index("Opening"), text.index("Middle"))
            self.assertLess(text.index("Middle"), text.index("Ending"))
            self.assertNotIn("PRIVATE_OTHER_VIDEO", text)
            self.assertIn("目前影片時間：00:00:30\n畫面擷取時間：未附上畫面", text)
            self.assertEqual(payload["context"]["transcript_status"], "full")
            self.assertEqual(payload["sources"], [])
            store.replace_segments(self.video["id"], [
                {"start_ms": 0, "end_ms": 1000, "source_text": "Latest revision", "translated_text": "最新修訂"},
            ], owner=OWNER)
            status, _, body = self.ask(created, request_id="updated-transcript")
        self.assertEqual(status, 200, body)
        self.assertIn("Latest revision", prompts[-1][-1]["content"][0]["text"])
        self.assertNotIn("Opening", prompts[-1][-1]["content"][0]["text"])
        self.assertEqual(json.loads(body)["context"]["subtitle_revision"], store.subtitle_revision(self.video["id"], owner=OWNER))
        self.assertEqual(store.list_chat_messages(self.video["id"], owner=OWNER), [])

    def test_shared_transcript_budget_reports_partial_or_omitted_context(self):
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 1000, "source_text": "長逐字稿" * 2000, "translated_text": ""},
        ], owner=OWNER)
        segments = store.list_segments(self.video["id"], owner=OWNER)
        created = self.create(allow_ai=True, ai_anonymous_limit=2)
        self.open(created)
        for matches, expected, label in (([], "partial", "縮短"), (segments, "omitted", "略過")):
            with self.subTest(status=expected), \
                    mock.patch.dict(os.environ, {"VIDORA_ASK_BUDGET_TOKENS": "2000"}), \
                    mock.patch.object(server.rag, "retrieve", return_value=matches), \
                    mock.patch.object(server.rag, "nearby", return_value=[]), \
                    mock.patch.object(server.ai, "complete", side_effect=charged_answer) as complete:
                status, _, body = self.ask(created, request_id=f"budget-{expected}", snapshot_time_ms=0,
                                           history=[{"role": "user", "content": "HISTORY_NOT_FORWARDED"}])
            self.assertEqual(status, 200, body)
            payload = json.loads(body)
            self.assertEqual(payload["context"]["transcript_status"], expected)
            self.assertIn(f"整部逐字稿（{label}）", payload["notice"])
            messages = complete.call_args.args[0]
            self.assertNotIn("HISTORY_NOT_FORWARDED", json.dumps(messages))
            self.assertNotIn("影片逐字稿（完整）", messages[-1]["content"][0]["text"])

    def test_inference_and_replayed_questions_do_not_duplicate_activity(self):
        created = self.create(allow_ai=True, ai_anonymous_limit=3)
        self.open(created)
        self.assertEqual(self.ask(created)[0], 200)
        self.assertEqual(self.ask(created)[0], 409)
        rows = self.query("SELECT id, owner, viewer_type, share_id, status FROM ai_activity")
        self.assertEqual(len(rows), 1)
        self.assertEqual((rows[0]["owner"], rows[0]["viewer_type"], rows[0]["share_id"], rows[0]["status"]),
                         ("anonymous", "anonymous", created["id"], "success"))
        self.assertEqual(rows[0]["id"], self.query("SELECT id FROM ai_usage")[0]["id"])
        self.assertEqual(self.query("SELECT activity_id, question FROM ai_activity_questions"),
                         [{"activity_id": rows[0]["id"], "question": "對方說了什麼？"}])
        self.assertEqual(len(self.query("SELECT usage_id FROM ai_cost_ledger")), 1)

    def test_share_quota_preflight_denial_is_activity_without_an_extra_charge(self):
        created = self.create(allow_ai=True, ai_anonymous_limit=1)
        self.open(created)
        self.assertEqual(self.ask(created)[0], 200)
        self.assertEqual(self.ask(created, request_id="request-0002")[0], 429)
        rows = self.query("SELECT owner, viewer_type, share_id, status FROM ai_activity ORDER BY rowid")
        self.assertEqual([row["status"] for row in rows], ["success", "blocked"])
        self.assertTrue(all(row["owner"] == "anonymous" and row["share_id"] == created["id"] for row in rows))
        self.assertEqual(len(self.query("SELECT id FROM ai_usage")), 1)
        self.assertEqual(len(self.query("SELECT activity_id FROM ai_activity_questions")), 2)
        self.assertEqual(len(self.query("SELECT usage_id FROM ai_cost_ledger")), 1)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["ai_anonymous_used"], 1)

    def test_invalid_or_unauthorized_questions_do_not_invent_activity(self):
        created = self.create(allow_ai=True, ai_anonymous_limit=3)
        self.open(created)
        for settings in ({"question": ""}, {"request_id": None}, {"frame_data_url": "invalid-frame"}, {"snapshot_time_ms": 10 ** 100}):
            self.assertEqual(self.ask(created, **settings)[0], 400)
        self.assertEqual(self.ask(created, cookie="")[0], 401)
        self.assertEqual(self.query("SELECT id FROM ai_activity"), [])

    def test_closed_links_refuse_before_any_charge(self):
        created = self.create()
        self.open(created)
        for cookie in (None, f"{self.view_cookie}; {self.owner_cookie}"):
            with self.subTest(signed_in=bool(cookie)):
                status, _, body = self.ask(created, cookie=cookie)
                self.assertEqual(status, 403, body)
        self.assertEqual(self.query("SELECT COUNT(*) AS total FROM ai_usage")[0]["total"], 0)
        self.assertEqual(self.query("SELECT COUNT(*) AS total FROM share_ai_requests")[0]["total"], 0)

    def test_anonymous_viewer_gets_a_cited_answer_and_spends_the_links_pool(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 2})
        self.open(created)
        status, _, body = self.ask(created, question="Hello 是什麼意思？")
        self.assertEqual(status, 200, body)
        answer = json.loads(body)
        self.assertEqual(answer["answer"], ANSWER)
        self.assertFalse(answer["cancelled"])
        self.assertEqual(answer["sources"][0]["source_text"], "Hello")
        self.assertEqual(answer["sources"][0]["start_ms"], 0)
        self.assertEqual(answer["model"]["model_id"], "mock-model")
        self.assertEqual(answer["ai"]["anonymous"]["remaining"], 1, "The charged response carries the refreshed allowance")
        policy = sharing.list_shares(self.video["id"], OWNER)[0]
        self.assertEqual((policy["ai_anonymous_used"], policy["ai_anonymous_remaining"]), (1, 1))
        self.assertEqual(self.monthly(OWNER), 0)
        self.assertEqual(self.query("SELECT owner, state FROM ai_cost_ledger"),
                         [{"owner": OWNER, "state": "unknown"}])
        body, _ = self.open(created)
        self.assertEqual(body["view"]["ai"]["anonymous"]["remaining"], 1)

    def test_structured_suggestions_share_one_charge_with_the_answer(self):
        from .test_ask_suggestions import SUGGESTIONS
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 2})
        self.open(created)
        reply = json.dumps({"answer": ANSWER, "suggestions": SUGGESTIONS})
        with mock.patch.object(server.ai, "complete", side_effect=lambda *a, **k: usage.call(
                PROVIDER, "chat", lambda: reply)) as complete:
            status, _, body = self.ask(created)
        self.assertEqual(status, 200, body)
        answer = json.loads(body)
        self.assertEqual(answer["answer"], ANSWER)
        self.assertEqual(answer["suggestions"], SUGGESTIONS)
        self.assertEqual(answer["metadata"]["suggestions"], SUGGESTIONS)
        self.assertEqual(answer["messages"], [], "anonymous questions only live in the page")
        complete.assert_called_once()
        self.assertTrue(complete.call_args.kwargs["json_mode"])
        self.assertIn('"suggestions"', complete.call_args.args[0][0]["content"])
        self.assertEqual(self.query("SELECT COUNT(*) AS total FROM ai_usage")[0]["total"], 1)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["ai_anonymous_used"], 1)

    def test_requests_need_a_request_id_and_a_resend_is_refused_after_one_charge(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 5})
        self.open(created)
        self.open(created)
        status, _, body = self.ask(created, request_id=None)
        self.assertEqual(status, 400, body)
        self.assertEqual(self.ask(created)[0], 200)
        status, _, body = self.ask(created)
        self.assertEqual(status, 409, body)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["ai_anonymous_used"], 1)
        self.assertEqual(self.query("SELECT COUNT(*) AS total FROM ai_usage")[0]["total"], 1)

    def test_exhausted_anonymous_pool_returns_429_without_touching_the_owner_quota(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 1})
        self.open(created)
        self.assertEqual(self.ask(created)[0], 200)
        status, _, body = self.ask(created, request_id="request-0002")
        self.assertEqual(status, 429, body)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["ai_anonymous_used"], 1)
        self.assertEqual(self.monthly(OWNER), 0)
        self.assertEqual(self.query("SELECT COUNT(*) AS total FROM ai_usage")[0]["total"], 1)

    def test_link_ai_without_an_allowance_only_serves_signed_in_viewers(self):
        self.add_account(GUEST)
        created = self.create()
        self.configure(created["id"], {"allow_ai": True})
        guest_cookie = f'{auth.COOKIE_NAME}={auth.create_session(GUEST, "owner")}'
        self.open(created, guest_cookie)
        status, _, body = self.ask(created)
        self.assertEqual(status, 403, body)
        viewer = f"{self.view_cookie}; {guest_cookie}"
        self.assertEqual(self.ask(created, cookie=viewer, request_id="viewer-0001")[0], 200)
        self.assertEqual(self.monthly(GUEST), 1)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["ai_anonymous_used"], 0)

    def test_signed_in_visitor_never_borrows_the_anonymous_pool(self):
        self.add_account(GUEST, guest_limit=1)
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 5})
        guest_cookie = f'{auth.COOKIE_NAME}={auth.create_session(GUEST, "owner")}'
        self.open(created, guest_cookie)
        viewer = f"{self.view_cookie}; {guest_cookie}"
        self.assertEqual(self.ask(created, cookie=viewer)[0], 200)
        status, _, body = self.ask(created, cookie=viewer, request_id="viewer-0002")
        self.assertEqual(status, 429, body)
        self.assertEqual(self.monthly(GUEST), 1)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["ai_anonymous_used"], 0)

    def test_revoked_links_refuse_and_keep_the_charge_history(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 5})
        self.open(created)
        self.assertEqual(self.ask(created)[0], 200)
        sharing.revoke_share(self.video["id"], created["id"], OWNER)
        status, _, body = self.ask(created, request_id="request-0002")
        self.assertEqual(status, 410, body)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["ai_anonymous_used"], 1)

    # -- stop, search and scoping ---------------------------------------

    def test_a_stop_that_arrives_while_generating_hides_the_answer_and_keeps_the_charge(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 1})
        self.open(created)
        stop = mock.Mock(return_value=ANSWER)

        def answering():
            with store.connect() as db:
                share_ai.cancel(db, created["id"], usage._request_hash("request-0001"))
            return stop()

        def complete(*_args, **_kwargs):
            return usage.call(PROVIDER, "chat", answering)

        with mock.patch.object(server.ai, "complete", complete):
            status, _, body = self.ask(created)
        self.assertEqual(status, 200, body)
        answer = json.loads(body)
        self.assertEqual((answer["answer"], answer["cancelled"], answer["sources"]), ("", True, []))
        self.assertNotIn("suggestions", answer)
        self.assertNotIn("suggestions", answer["metadata"])
        self.assertEqual(self.query("SELECT a.status, q.question FROM ai_activity a "
                                   "JOIN ai_activity_questions q ON q.activity_id = a.id"),
                         [{"status": "cancelled", "question": "對方說了什麼？"}])
        self.assertIn("已停止", answer["notice"])
        self.assertEqual(stop.call_count, 1)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["ai_anonymous_used"], 1)

    def test_stop_reports_whether_a_request_was_still_chargeable(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 1})
        self.open(created)
        self.assertEqual(self.ask(created)[0], 200)
        stop = created["path"] + "ai/stop"
        status, _, body = self.http("POST", stop, {"request_id": "request-0001"}, self.view_cookie)
        self.assertEqual((status, json.loads(body)), (200, {"cancelled": True}))
        status, _, body = self.http("POST", stop, {"request_id": "request-0009"}, self.view_cookie)
        self.assertEqual((status, json.loads(body)), (200, {"cancelled": False}))
        status, _, body = self.http("POST", stop, {}, self.view_cookie)
        self.assertEqual(status, 400, body)

    def test_shared_answers_never_search_the_web_or_write_the_owner_chat(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 1})
        self.open(created)
        with mock.patch.object(server.search, "search") as search:
            status, _, body = self.ask(created)
        self.assertEqual(status, 200, body)
        search.assert_not_called()
        answer = json.loads(body)
        self.assertEqual(answer["web_sources"], [])
        self.assertEqual([item["kind"] for item in answer["citations"]], ["video"])
        self.assertEqual(answer["citations"][0]["subtitle_revision"],
                         store.get_video(self.video["id"], owner=OWNER)["current_subtitle_revision"])
        self.assertEqual(self.query("SELECT COUNT(*) AS total FROM chat_messages")[0]["total"], 0)

    def test_viewers_can_opt_into_web_search_and_external_sources_are_marked(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 1})
        self.open(created)
        found = [{"title": "外部頁面", "url": "https://example.org/page", "snippet": "外部摘要內容",
                  "provider": "google", "retrieved_at": "2026-01-01T00:00:00Z"}]
        prompt = {}

        def recording(messages, *_args, **_kwargs):
            prompt["messages"] = messages
            return usage.call(PROVIDER, "chat", lambda: ANSWER)

        with mock.patch.object(server.ai, "complete", recording), \
                mock.patch.object(server.search, "available", return_value=True), \
                mock.patch.object(server.search, "search", return_value=found) as run:
            status, _, body = self.ask(created, google_search=True)
        self.assertEqual(status, 200, body)
        run.assert_called_once()
        answer = json.loads(body)
        self.assertEqual(answer["web_sources"], found)
        self.assertEqual([item["kind"] for item in answer["citations"]], ["video", "web"])
        self.assertEqual(answer["citations"][1]["url"], "https://example.org/page")
        self.assertEqual(answer["citations"][1]["title"], "外部頁面")
        self.assertNotIn("沒有啟用網路搜尋", answer["notice"])
        text = "\n".join(
            part["text"] for part in prompt["messages"][-1]["content"] if part["type"] == "text"
        )
        self.assertIn("https://example.org/page", text)
        self.assertIn("外部摘要內容", text)
        self.assertEqual(self.query("SELECT COUNT(*) AS total FROM chat_messages")[0]["total"], 0)

    def test_a_link_without_web_search_answers_from_subtitles_and_never_names_the_settings(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 1})
        self.open(created)
        with mock.patch.object(server.search, "available", return_value=False):
            status, _, body = self.ask(created, google_search=True)
        self.assertEqual(status, 200, body)
        answer = json.loads(body)
        self.assertEqual(answer["web_sources"], [])
        self.assertIn("這個分享連結目前沒有啟用網路搜尋", answer["notice"])
        self.assertNotIn("SERPKITE_API_KEY", answer["notice"])
        self.assertNotIn("EXA_API_KEY", answer["notice"])

    def test_a_failing_search_only_costs_the_search_and_keeps_the_answer_chargeable(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 1})
        self.open(created)
        failure = server.search.SearchError("搜尋服務的流量已用完，請稍後再試。")
        with mock.patch.object(server.search, "available", return_value=True), \
                mock.patch.object(server.search, "search", side_effect=failure):
            status, _, body = self.ask(created, google_search=True)
        self.assertEqual(status, 200, body)
        answer = json.loads(body)
        self.assertEqual((answer["answer"], answer["web_sources"]), (ANSWER, []))
        self.assertIn("流量已用完", answer["notice"])
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["ai_anonymous_used"], 1)

    def test_frames_are_ignored_when_vision_is_off_and_refused_when_malformed(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 2})
        self.open(created)
        status, _, body = self.ask(created, frame_data_url="https://example.net/frame.jpg")
        self.assertEqual(status, 400, body)
        status, _, body = self.ask(created, request_id="request-0002",
                                   frame_data_url="data:image/jpeg;base64,AAAA")
        self.assertEqual(status, 200, body)
        self.assertIn("不支援畫面", json.loads(body)["notice"])
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["ai_anonymous_used"], 1)

    def test_folder_links_need_a_selected_video_and_share_the_policy_across_the_folder(self):
        folder_path = f'/api/folders/{self.video["folder_id"]}/shares'
        status, _, body = self.http("POST", folder_path, {"video_ids": [self.video["id"]]}, self.owner_cookie)
        self.assertEqual(status, 201, body)
        created = json.loads(body)["share"]
        updated = self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 1},
                                 path=f'/api/folders/{self.video["folder_id"]}/shares')
        self.assertEqual(updated["ai_anonymous_limit"], 1)
        status, _, body = self.http("POST", created["path"] + "open", {})
        self.assertEqual(status, 200, body)
        folder = json.loads(body)["folder"]
        self.assertTrue(folder["ai"]["enabled"])
        self.assertEqual(folder["ai"]["anonymous"]["remaining"], 1)
        cookie = None
        status, headers, _ = self.http("POST", created["path"] + "open", {})
        cookie = headers.get("Set-Cookie").split(";", 1)[0]
        status, _, body = self.http("POST", created["path"] + "ai", {"question": "hi", "request_id": "folder-001"}, cookie)
        self.assertEqual(status, 404, body)
        path = created["path"] + f'videos/{self.video["id"]}/ai'
        status, _, body = self.http("POST", path, {"question": "Hello？", "request_id": "folder-001"}, cookie)
        self.assertEqual(status, 200, body)
        self.assertEqual(json.loads(body)["sources"][0]["source_text"], "Hello")
        row = sharing.list_shares(None, OWNER, folder_id=self.video["folder_id"])[0]
        self.assertEqual(row["ai_anonymous_used"], 1)

    def test_unselected_folder_videos_and_unknown_paths_stay_out_of_reach(self):
        folder_path = f'/api/folders/{self.video["folder_id"]}/shares'
        unselected = seed_video()
        status, _, body = self.http("POST", folder_path, {"video_ids": [self.video["id"]]}, self.owner_cookie)
        self.assertEqual(status, 201, body)
        created = json.loads(body)["share"]
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 1},
                       path=f'/api/folders/{self.video["folder_id"]}/shares')
        status, headers, _ = self.http("POST", created["path"] + "open", {})
        cookie = headers.get("Set-Cookie").split(";", 1)[0]
        path = created["path"] + f'videos/{unselected["id"]}/ai'
        status, _, body = self.http("POST", path, {"question": "hi", "request_id": "folder-002"}, cookie)
        self.assertEqual(status, 410, body)
        self.assertEqual(self.http("GET", created["path"] + "ai")[0], 404)


    # -- viewer memory ---------------------------------------------------

    def signed_in_viewer(self, email=GUEST):
        self.add_account(email, guest_limit=10, quota_mode="unlimited")
        return f'{auth.COOKIE_NAME}={auth.create_session(email, "owner")}'

    def history(self, created, cookie, suffix="ai", method="GET"):
        return self.http(method, created["path"] + suffix, None, cookie)

    def test_signed_in_viewer_conversation_is_isolated_and_survives_reopening(self):
        viewer = self.signed_in_viewer()
        other = self.signed_in_viewer("other@example.net")
        created = self.create()
        self.configure(created["id"], {"allow_ai": True})
        self.open(created, viewer)
        opened = f"{self.view_cookie}; {viewer}"
        status, _, body = self.ask(created, cookie=opened)
        self.assertEqual(status, 200, body)
        answer = json.loads(body)
        self.assertEqual(answer["memory"], {"enabled": True, "authenticated": True, "scope": "viewer"})
        self.assertEqual([item["role"] for item in answer["messages"]], ["user", "assistant"])
        self.assertEqual(answer["messages"][0]["content"], "對方說了什麼？")
        self.assertEqual(answer["messages"][1]["content"], ANSWER)
        self.assertEqual(answer["messages"][1]["sources"][0]["source_text"], "Hello")
        self.assertEqual(answer["messages"][1]["context"]["video_id"], self.video["id"])
        suggestions = answer["suggestions"]
        self.assertEqual([len(suggestions[key]) for key in ("similar", "related")], [3, 3])
        self.assertEqual(answer["messages"][1]["metadata"]["suggestions"], suggestions)
        self.assertEqual(self.query("SELECT COUNT(*) AS total FROM chat_messages")[0]["total"], 0)

        opened_body, _ = self.open(created, viewer)
        view = opened_body["view"]
        self.assertEqual(view["ai"]["memory"], {"enabled": True, "authenticated": True, "scope": "viewer"})
        self.assertEqual([item["content"] for item in view["ai"]["messages"]],
                         ["對方說了什麼？", ANSWER])
        self.assertEqual(view["ai"]["messages"][1]["metadata"]["suggestions"], suggestions)
        status, _, body = self.history(created, f"{self.view_cookie}; {viewer}")
        self.assertEqual(status, 200, body)
        self.assertEqual(len(json.loads(body)["messages"]), 2)

        other_body, _ = self.open(created, other)
        self.assertEqual(other_body["view"]["ai"]["messages"], [])
        status, _, body = self.history(created, f"{self.view_cookie}; {other}")
        self.assertEqual((status, json.loads(body)["messages"]), (200, []))

        status, _, body = self.history(created, f"{self.view_cookie}; {viewer}", method="DELETE")
        self.assertEqual(status, 200, body)
        self.assertEqual(json.loads(body)["deleted"], 2)
        status, _, body = self.history(created, f"{self.view_cookie}; {viewer}")
        self.assertEqual((status, json.loads(body)["messages"]), (200, []))
        self.assertEqual(self.query("SELECT COUNT(*) AS total FROM chat_messages")[0]["total"], 0)
        self.assertEqual(self.query("SELECT a.owner, q.question FROM ai_activity a "
                                    "JOIN ai_activity_questions q ON q.activity_id = a.id"),
                         [{"owner": GUEST, "question": "對方說了什麼？"}])

    def test_anonymous_guests_never_get_server_memory(self):
        created = self.create()
        self.configure(created["id"], {"allow_ai": True, "ai_anonymous_limit": 2})
        body, cookie = self.open(created)
        self.assertEqual(body["view"]["ai"]["memory"],
                         {"enabled": False, "authenticated": False, "scope": "anonymous"})
        self.assertEqual(self.ask(created, cookie=cookie)[0], 200)
        status, _, body = self.history(created, cookie)
        self.assertEqual((status, json.loads(body)["messages"]), (200, []))
        status, _, body = self.history(created, cookie, method="DELETE")
        self.assertEqual((status, json.loads(body)["deleted"]), (200, 0))
        self.assertEqual(self.query("SELECT COUNT(*) AS total FROM share_chat_messages")[0]["total"], 0)

    def test_folder_memory_is_scoped_to_the_selected_video(self):
        second = seed_video()
        folder_path = f'/api/folders/{self.video["folder_id"]}/shares'
        status, _, body = self.http("POST", folder_path,
                                    {"video_ids": [self.video["id"], second["id"]]}, self.owner_cookie)
        self.assertEqual(status, 201, body)
        created = json.loads(body)["share"]
        self.configure(created["id"], {"allow_ai": True}, path=f'/api/folders/{self.video["folder_id"]}/shares')
        viewer = self.signed_in_viewer()
        self.open(created, viewer)
        opened = f"{self.view_cookie}; {viewer}"
        primary = created["path"] + f'videos/{self.video["id"]}/ai'
        other = created["path"] + f'videos/{second["id"]}/ai'
        status, _, body = self.http("POST", primary,
                                    {"question": "Hello？", "request_id": "folder-memory-1"}, opened)
        self.assertEqual(status, 200, body)
        self.assertEqual(len(json.loads(body)["messages"]), 2)
        status, _, body = self.http("GET", primary, None, opened)
        self.assertEqual((status, len(json.loads(body)["messages"])), (200, 2))
        status, _, body = self.http("GET", other, None, opened)
        self.assertEqual((status, json.loads(body)["messages"]), (200, []))
        self.assertEqual(self.http("GET", created["path"] + "ai", None, opened)[0], 404)
        status, _, body = self.http("DELETE", primary, None, opened)
        self.assertEqual((status, json.loads(body)["deleted"]), (200, 2))

    def test_folder_history_route_stays_available_after_the_last_view_is_spent(self):
        folder_path = f'/api/folders/{self.video["folder_id"]}/shares'
        status, _, body = self.http("POST", folder_path,
                                    {"video_ids": [self.video["id"]], "max_views": 1}, self.owner_cookie)
        self.assertEqual(status, 201, body)
        created = json.loads(body)["share"]
        self.configure(created["id"], {"allow_ai": True}, path=folder_path)
        viewer = self.signed_in_viewer()
        self.open(created, viewer)
        opened = f"{self.view_cookie}; {viewer}"
        status, _, body = self.http("GET", created["path"] + "ai", None, opened)
        self.assertEqual(status, 404, body)
        self.assertEqual(json.loads(body)["error"], "請先選取分享影片。")
        path = created["path"] + f'videos/{self.video["id"]}/ai'
        status, _, body = self.http("GET", path, None, opened)
        self.assertEqual((status, json.loads(body)["messages"]), (200, []))

    def test_a_cancelled_or_repeated_request_does_not_duplicate_memory(self):
        viewer = self.signed_in_viewer()
        created = self.create()
        self.configure(created["id"], {"allow_ai": True})
        self.open(created, viewer)
        opened = f"{self.view_cookie}; {viewer}"
        self.assertEqual(self.ask(created, cookie=opened)[0], 200)
        status, _, body = self.ask(created, cookie=opened)
        self.assertEqual(status, 409, body)
        self.assertEqual(self.query("SELECT COUNT(*) AS total FROM share_chat_messages")[0]["total"], 2)

        stop = mock.Mock(return_value=ANSWER)

        def answering():
            with store.connect() as db:
                share_ai.cancel(db, created["id"], usage._request_hash("request-0002"))
            return stop()

        def complete(*_args, **_kwargs):
            return usage.call(PROVIDER, "chat", answering)

        with mock.patch.object(server.ai, "complete", complete):
            status, _, body = self.ask(created, request_id="request-0002", cookie=opened)
        self.assertEqual(status, 200, body)
        self.assertTrue(json.loads(body)["cancelled"])
        self.assertEqual(json.loads(body)["messages"], [])
        self.assertEqual(self.query("SELECT COUNT(*) AS total FROM share_chat_messages")[0]["total"], 2)

    def test_history_is_closed_with_the_ai_policy(self):
        viewer = self.signed_in_viewer()
        created = self.create()
        self.configure(created["id"], {"allow_ai": True})
        self.open(created, viewer)
        opened = f"{self.view_cookie}; {viewer}"
        self.assertEqual(self.history(created, opened)[0], 200)
        self.configure(created["id"], {"allow_ai": False, "expected_revision": 1})
        status, _, body = self.history(created, opened)
        self.assertEqual(status, 403, body)


if __name__ == "__main__":
    unittest.main()
