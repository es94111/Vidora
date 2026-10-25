"""Admission control for expensive APIs: counters, cooldowns, concurrency and alerts."""
import copy
from datetime import datetime, timedelta, timezone
import urllib.error
import urllib.request
import unittest
from unittest import mock

from vidora import admin, rate_limits, server, store

from .helpers import ApiTestCase, StoreTestCase
from .test_admin import AdminApiTestCase


def policy_payload(**overrides):
    payload = copy.deepcopy(rate_limits.DEFAULTS)
    for name, values in overrides.items():
        payload[name].update(values)
    return payload


class RateLimitSettingsTests(StoreTestCase):
    def test_defaults_are_stored_with_every_policy(self):
        settings = rate_limits.settings()
        self.assertEqual({item["id"] for item in settings["policies"]}, set(rate_limits.POLICIES))
        self.assertEqual(settings["policies"][0]["attempts"], rate_limits.DEFAULTS["ask"]["attempts"])

    def test_settings_round_trip_and_are_audited(self):
        saved = rate_limits.save_settings("admin@example.com", policy_payload(ask={"attempts": 7}))
        policy = next(item for item in saved["policies"] if item["id"] == "ask")
        self.assertEqual(policy["attempts"], 7)
        with store.connect() as db:
            row = db.execute(
                "SELECT COUNT(*) FROM admin_audit WHERE actor = ? AND action = 'api_rate_limits.update'",
                ("admin@example.com",),
            ).fetchone()
        self.assertEqual(row[0], 1)

    def test_settings_reject_missing_policies_and_out_of_range_values(self):
        for payload in (
            {"ask": copy.deepcopy(rate_limits.DEFAULTS["ask"])},
            policy_payload(ask={"attempts": 0}),
            policy_payload(ask={"enabled": "yes"}),
            policy_payload(ask={"concurrency": 2}),
            policy_payload(upload={"window_seconds": 1}),
        ):
            with self.subTest(payload=payload):
                with self.assertRaises(admin.AdminError):
                    rate_limits.save_settings("admin@example.com", payload)

    def test_the_event_trail_is_pruned(self):
        old = (datetime.now(timezone.utc) - timedelta(days=40)).isoformat()
        with store.connect() as db:
            db.execute(
                "INSERT INTO api_rate_limit_events (id, category, actor, peer, path, outcome, created_at) "
                "VALUES ('old', 'ask', 'alice@example.com', '', '/ask', 'blocked', ?)", (old,),
            )
        self.assertEqual(rate_limits.prune(), 1)
        self.assertEqual(rate_limits.recent_blocks()["blocked"], 0)

    def test_settings_can_be_disabled_per_policy(self):
        rate_limits.save_settings("admin@example.com", policy_payload(ask={"enabled": False}))
        for _ in range(100):
            self.assertEqual(rate_limits.admit("ask", "alice@example.com", now=0).retry_after, 0)


class AdmissionTests(StoreTestCase):
    def set_policy(self, name, **values):
        rate_limits.save_settings("admin@example.com", policy_payload(**{name: values}))
        rate_limits.reset()

    def test_attempts_are_counted_within_the_window(self):
        self.set_policy("ask", attempts=2, window_seconds=60, cooldown_seconds=30)
        self.assertEqual(rate_limits.admit("ask", "alice@example.com", now=100).retry_after, 0)
        self.assertEqual(rate_limits.admit("ask", "alice@example.com", now=101).retry_after, 0)
        self.assertEqual(rate_limits.admit("ask", "alice@example.com", now=102).retry_after, 30)

    def test_cooldown_counts_down_without_extending(self):
        self.set_policy("ask", attempts=1, window_seconds=60, cooldown_seconds=30)
        rate_limits.admit("ask", "alice@example.com", now=100)
        self.assertEqual(rate_limits.admit("ask", "alice@example.com", now=101).retry_after, 30)
        self.assertEqual(rate_limits.admit("ask", "alice@example.com", now=111).retry_after, 20)
        self.assertEqual(rate_limits.admit("ask", "alice@example.com", now=131).retry_after, 0)

    def test_the_window_resets_after_it_expires(self):
        self.set_policy("ask", attempts=1, window_seconds=60, cooldown_seconds=30)
        rate_limits.admit("ask", "alice@example.com", now=0)
        self.assertEqual(rate_limits.admit("ask", "alice@example.com", now=61).retry_after, 0)

    def test_accounts_do_not_share_buckets(self):
        self.set_policy("ask", attempts=1)
        rate_limits.admit("ask", "alice@example.com", now=0)
        self.assertEqual(rate_limits.admit("ask", "bob@example.com", now=0).retry_after, 0)

    def test_concurrency_slots_are_released(self):
        self.set_policy("upload", attempts=10, concurrency=1, cooldown_seconds=30)
        first = rate_limits.admit("upload", "alice@example.com", now=0)
        self.assertEqual(first.retry_after, 0)
        second = rate_limits.admit("upload", "alice@example.com", now=1)
        self.assertEqual(second.retry_after, 30)
        first.release()
        self.assertEqual(rate_limits.admit("upload", "alice@example.com", now=31).retry_after, 0)

    def test_blocks_are_recorded_for_alerts(self):
        self.set_policy("ask", attempts=1)
        rate_limits.admit("ask", "alice@example.com", peer="203.0.113.5", now=1000)
        rate_limits.admit("ask", "alice@example.com", peer="203.0.113.5", now=1001)
        stats = rate_limits.recent_blocks()
        self.assertEqual(stats["blocked"], 1)
        self.assertEqual(stats["actors"], 1)
        self.assertEqual(stats["peers"], 1)


class RateLimitedEndpointTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        rate_limits.save_settings("admin@example.com", policy_payload(
            ask={"attempts": 1, "cooldown_seconds": 30},
        ))
        rate_limits.reset()
        self.video = store.create_video("測試影片", owner=server.LOCAL_OWNER)

    def ask(self):
        return self.request("POST", f"/api/videos/{self.video['id']}/ask", {"question": "重點？"})

    def test_ask_returns_429_and_retry_after_once_the_budget_is_spent(self):
        self.ask()
        request = urllib.request.Request(
            self.base_url + f"/api/videos/{self.video['id']}/ask",
            data=b'{"question":"\xe9\x87\x8d\xe9\xbb\x9e\xef\xbc\x9f"}',
            method="POST", headers={"Content-Type": "application/json"},
        )
        with self.assertRaises(urllib.error.HTTPError) as caught:
            urllib.request.urlopen(request, timeout=10)
        with caught.exception as error:
            self.assertEqual(error.code, 429)
            self.assertTrue(0 < int(error.headers["Retry-After"]) <= 30)
            self.assertIn("retry_after", error.read().decode("utf-8"))

    def test_import_url_is_rate_limited(self):
        rate_limits.save_settings("admin@example.com", policy_payload(**{
            "import": {"attempts": 1, "cooldown_seconds": 30},
        }))
        rate_limits.reset()
        with mock.patch.object(server, "_validate_public_url", return_value="https://example.com/v.mp4"), \
                mock.patch.object(server, "_start_processing_job"):
            status, _body = self.request("POST", "/api/videos/import-url", {"url": "https://example.com/v.mp4"})
            self.assertEqual(status, 202)
            status, body = self.request("POST", "/api/videos/import-url", {"url": "https://example.com/v.mp4"})
        self.assertEqual(status, 429)
        self.assertIn("retry_after", body)

    def test_upload_keeps_only_the_configured_number_of_slots_in_flight(self):
        rate_limits.save_settings("admin@example.com", policy_payload(upload={"attempts": 10, "concurrency": 1}))
        rate_limits.reset()
        video = store.create_video("上傳測試", owner=server.LOCAL_OWNER)
        first = rate_limits.admit("upload", server.LOCAL_OWNER, now=0)
        self.assertEqual(first.retry_after, 0)
        status, body = self.request("PUT", f"/api/videos/{video['id']}/media?filename=a.mp4", None)
        self.assertEqual(status, 429)
        self.assertIn("retry_after", body)
        first.release()


class AdminRateLimitEndpointTests(AdminApiTestCase):
    def test_administrator_can_read_and_update_the_policies(self):
        status, body = self.api("GET", "/api/admin/api-rate-limits", email="admin@example.com")
        self.assertEqual(status, 200)
        self.assertEqual(len(body["policies"]), len(rate_limits.POLICIES))
        payload = {policy["id"]: {key: policy[key] for key in rate_limits.FIELDS} for policy in body["policies"]}
        payload["ask"]["attempts"] = 3
        status, saved = self.api("PUT", "/api/admin/api-rate-limits", payload, email="admin@example.com")
        self.assertEqual(status, 200)
        self.assertEqual(next(item for item in saved["policies"] if item["id"] == "ask")["attempts"], 3)

    def test_administrator_endpoints_are_themselves_limited(self):
        rate_limits.save_settings("admin@example.com", policy_payload(admin={"attempts": 1, "cooldown_seconds": 30}))
        rate_limits.reset()
        status, _headers, _body = self.raw_request("GET", "/api/admin/overview", email="admin@example.com")
        self.assertEqual(status, 200)
        status, headers, body = self.raw_request("GET", "/api/admin/overview", email="admin@example.com")
        self.assertEqual(status, 429)
        self.assertTrue(0 < int(headers["Retry-After"]) <= 30)
        self.assertIn("retry_after", body.decode("utf-8"))


if __name__ == "__main__":
    unittest.main()
