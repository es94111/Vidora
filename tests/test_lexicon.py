import unittest
from unittest import mock

from vidora import auth, store

from .helpers import ApiTestCase, StoreTestCase

OWNER = "alice@example.com"
OTHER_OWNER = "bob@example.com"


def entry(source, target, note=""):
    return {"source": source, "target": target, "note": note}


class LexiconStoreTests(StoreTestCase):
    def test_a_new_account_starts_with_an_empty_glossary(self):
        lexicon = store.get_lexicon(OWNER)
        self.assertEqual(lexicon["entries"], [])
        self.assertEqual(lexicon["revision"], 0)
        self.assertEqual(lexicon["max_source_length"], store.MAX_LEXICON_SOURCE)

    def test_entries_round_trip_and_are_sorted(self):
        saved = store.save_lexicon(OWNER, [entry("Vidora", "維多拉"), entry("API", "介面")])
        self.assertEqual([item["source"] for item in saved["entries"]], ["API", "Vidora"])
        self.assertEqual(saved["revision"], 1)
        self.assertEqual(store.get_lexicon(OWNER)["entries"][1]["target"], "維多拉")

    def test_saving_replaces_the_whole_glossary_and_bumps_the_revision(self):
        store.save_lexicon(OWNER, [entry("A", "甲"), entry("B", "乙")])
        saved = store.save_lexicon(OWNER, [entry("B", "乙二")])
        self.assertEqual([item["source"] for item in saved["entries"]], ["B"])
        self.assertEqual(saved["entries"][0]["target"], "乙二")
        self.assertEqual(saved["revision"], 2)

    def test_terms_are_trimmed_deduplicated_and_length_limited(self):
        saved = store.save_lexicon(OWNER, [
            entry("  Vidora  ", "  維多拉 "),
            entry("vidora", "重複"),
            entry("Long" * 60, "長"),
            entry("", "空的"),
            entry("沒有譯名", "   "),
            {"source": "沒有目標"},
            "不是物件",
        ])
        sources = [item["source"] for item in saved["entries"]]
        self.assertEqual(sources, ["Long" * 30, "Vidora"])
        self.assertEqual(saved["entries"][-1]["target"], "維多拉")
        self.assertEqual(len(sources[0]), store.MAX_LEXICON_SOURCE)

    def test_the_number_of_terms_is_capped(self):
        saved = store.save_lexicon(OWNER, [entry(f"term{index}", f"譯{index}") for index in range(900)])
        self.assertEqual(len(saved["entries"]), store.MAX_LEXICON_ENTRIES)

    def test_a_stale_revision_refuses_to_save(self):
        first = store.save_lexicon(OWNER, [entry("A", "甲")])
        self.assertEqual(first["revision"], 1)
        blocked = store.save_lexicon(OWNER, [entry("B", "乙")], base_revision=first["revision"])
        self.assertEqual(blocked["revision"], 2)
        stale = store.save_lexicon(OWNER, [entry("C", "丙")], base_revision=first["revision"])
        self.assertIsNone(stale)
        self.assertEqual([item["source"] for item in store.get_lexicon(OWNER)["entries"]], ["B"])

    def test_a_current_revision_saves_again(self):
        first = store.save_lexicon(OWNER, [entry("A", "甲")])
        second = store.save_lexicon(OWNER, [entry("A", "甲二")], base_revision=first["revision"])
        self.assertEqual(second["revision"], 2)
        self.assertEqual(second["entries"][0]["target"], "甲二")

    def test_an_empty_save_clears_the_glossary_but_keeps_the_revision(self):
        store.save_lexicon(OWNER, [entry("A", "甲")])
        cleared = store.save_lexicon(OWNER, [])
        self.assertEqual(cleared["entries"], [])
        self.assertEqual(cleared["revision"], 2)

    def test_other_accounts_never_see_the_terms(self):
        store.save_lexicon(OWNER, [entry("私有", "私")])
        self.assertEqual(store.get_lexicon(OTHER_OWNER)["entries"], [])
        store.save_lexicon(OTHER_OWNER, [entry("別人的", "別")])
        self.assertEqual([item["source"] for item in store.get_lexicon(OWNER)["entries"]], ["私有"])

    def test_only_the_owning_account_can_save(self):
        store.save_lexicon(OWNER, [entry("A", "甲")])
        store.save_lexicon(OTHER_OWNER, [entry("B", "乙")])
        self.assertEqual(store.get_lexicon(OWNER)["revision"], 1)
        self.assertEqual(store.get_lexicon(OTHER_OWNER)["revision"], 1)


class EffectiveGlossaryTests(StoreTestCase):
    def test_the_account_glossary_is_used_on_its_own(self):
        store.save_lexicon(OWNER, [entry("Vidora", "維多拉")])
        self.assertEqual(
            [(item["source"], item["target"]) for item in store.effective_glossary(OWNER)],
            [("Vidora", "維多拉")],
        )

    def test_video_terms_win_over_account_terms(self):
        store.save_lexicon(OWNER, [entry("Vidora", "維多拉"), entry("API", "介面")])
        merged = store.effective_glossary(OWNER, [entry("vidora", "本片譯名")])
        self.assertEqual(
            [(item["source"], item["target"]) for item in merged],
            [("API", "介面"), ("vidora", "本片譯名")],
        )

    def test_a_video_can_add_terms_the_account_does_not_have(self):
        merged = store.effective_glossary(OWNER, [entry("僅此片", "片")])
        self.assertEqual([item["source"] for item in merged], ["僅此片"])

    def test_another_account_does_not_contribute(self):
        store.save_lexicon(OTHER_OWNER, [entry("別人的", "別")])
        self.assertEqual(store.effective_glossary(OWNER, []), [])


class LexiconJobSnapshotTests(StoreTestCase):
    def test_a_job_snapshots_the_merged_glossary(self):
        store.save_lexicon(OWNER, [entry("Vidora", "維多拉")])
        video = store.create_video("影片", owner=OWNER)
        store.update_settings(video["id"], {"glossary": [entry("本片", "片")]})
        job = store.create_processing_job(video["id"], owner=OWNER)
        self.assertEqual(
            [(item["source"], item["target"]) for item in job["glossary"]],
            [("Vidora", "維多拉"), ("本片", "片")],
        )

    def test_a_later_lexicon_change_does_not_rewrite_the_snapshot(self):
        store.save_lexicon(OWNER, [entry("Vidora", "維多拉")])
        video = store.create_video("影片", owner=OWNER)
        job = store.create_processing_job(video["id"], owner=OWNER)
        store.save_lexicon(OWNER, [entry("Vidora", "改了")])
        self.assertEqual(store.get_processing_job(job["id"])["glossary"][0]["target"], "維多拉")


class LexiconRouteTests(ApiTestCase):
    def put(self, payload):
        return self.request("PUT", "/api/lexicon", payload)

    def test_the_glossary_round_trips_through_the_api(self):
        status, payload = self.request("GET", "/api/lexicon")
        self.assertEqual(status, 200)
        self.assertEqual(payload["entries"], [])
        self.assertEqual(payload["revision"], 0)
        status, payload = self.put({"entries": [entry("Vidora", "維多拉")], "revision": 0})
        self.assertEqual(status, 200)
        self.assertEqual(payload["revision"], 1)
        status, payload = self.request("GET", "/api/lexicon")
        self.assertEqual(payload["entries"][0]["target"], "維多拉")

    def test_a_stale_revision_answers_409_with_the_current_glossary(self):
        self.put({"entries": [entry("A", "甲")], "revision": 0})
        status, payload = self.put({"entries": [entry("B", "乙")], "revision": 0})
        self.assertEqual(status, 409)
        self.assertIn("重新載入", payload["error"])
        self.assertEqual(payload["lexicon"]["revision"], 1)
        self.assertEqual([item["source"] for item in payload["lexicon"]["entries"]], ["A"])

    def test_a_wrong_payload_is_rejected(self):
        status, payload = self.put({"entries": "不是清單"})
        self.assertEqual(status, 400)
        self.assertIn("清單", payload["error"])
        status, payload = self.put({"entries": [entry("A", "甲")]})
        self.assertEqual(status, 200)

    def test_an_empty_save_clears_the_glossary(self):
        self.put({"entries": [entry("A", "甲")], "revision": 0})
        status, payload = self.put({"entries": [], "revision": 1})
        self.assertEqual(status, 200)
        self.assertEqual(payload["entries"], [])

    def test_an_unauthenticated_request_is_refused_when_auth_is_on(self):
        with mock.patch.object(auth, "enabled", return_value=True), \
                mock.patch.object(auth, "read_session", return_value=None):
            status, _ = self.request("GET", "/api/lexicon")
            self.assertEqual(status, 401)
            status, _ = self.put({"entries": [entry("A", "甲")]})
            self.assertEqual(status, 401)

    def test_a_signed_in_owner_gets_a_private_glossary(self):
        with mock.patch.object(auth, "enabled", return_value=True), \
                mock.patch.object(auth, "read_session", return_value={"email": "Alice@Example.com"}):
            status, payload = self.put({"entries": [entry("私人", "私")]})
            self.assertEqual(status, 200)
            self.assertEqual(payload["revision"], 1)
            status, payload = self.request("GET", "/api/lexicon")
            self.assertEqual([item["source"] for item in payload["entries"]], ["私人"])

