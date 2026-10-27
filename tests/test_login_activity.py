"""Sign-in history, anomaly flags, account API and login-risk alerts."""
import json
import os
from datetime import datetime, timedelta, timezone
from unittest import mock

from vidora import (alerts, auth, geoip, login_activity, login_limits, membership,
                    migrations, store, transport, user_sessions)

from .test_admin import ADMIN, OWNER, AdminApiTestCase, AdminStoreTestCase


CHROME = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/120.0 Safari/537.36"
FIREFOX = "Mozilla/5.0 (X11; Linux x86_64; rv:121.0) Gecko/20100101 Firefox/121.0"
TOKYO = {"country": "Japan", "region": "Tokyo", "city": "Tokyo", "latitude": 35.6762, "longitude": 139.6503}
NEW_YORK = {"country": "United States", "region": "New York", "city": "New York",
            "latitude": 40.7128, "longitude": -74.0060}


class LoginActivityStoreTests(AdminStoreTestCase):
    def setUp(self):
        super().setUp()
        self.now = datetime.now(timezone.utc).replace(microsecond=0)

    def record(self, status="success", **kwargs):
        kwargs.setdefault("now", self.now)
        kwargs.setdefault("geo", TOKYO)
        if status == "success":
            return login_activity.record_success(OWNER, **kwargs)
        return login_activity.record_failure(OWNER, kwargs.pop("reason", "failed"), **kwargs)

    def test_migration_creates_activity_table_and_defaults(self):
        with store.connect() as db:
            tables = {row["name"] for row in db.execute("SELECT name FROM sqlite_master WHERE type = 'table'")}
            self.assertEqual(migrations.current_version(db), migrations.LATEST_VERSION)
        self.assertIn("user_login_activity", tables)
        self.assertGreaterEqual(migrations.LATEST_VERSION, 35)

    def test_success_and_failure_store_device_reason_and_location(self):
        success = self.record(ip_address="203.0.113.10", user_agent=CHROME)
        failure = login_activity.record_failure(
            OWNER, "not_allowed", "203.0.113.10", CHROME, geo=TOKYO, now=self.now + timedelta(minutes=1))
        self.assertEqual(success["status"], "success")
        self.assertEqual(success["device_type"], "電腦")
        self.assertEqual(success["location"]["label"], "Tokyo · Japan")
        self.assertEqual(failure["status"], "failed")
        self.assertEqual(failure["reason"], "not_allowed")
        self.assertNotIn("email", failure)
        events = login_activity.list_for(OWNER)
        self.assertEqual([item["status"] for item in events], ["failed", "success"])

    def test_first_device_is_new_and_version_only_changes_are_known(self):
        first = self.record(ip_address="203.0.113.10", user_agent=CHROME)
        self.assertEqual(first["flags"], ["new_device"])
        self.assertEqual(first["risk"], "warning")
        same_device = self.record(ip_address="203.0.113.10",
                                  user_agent=CHROME.replace("Chrome/120.0", "Chrome/121.0"),
                                  now=self.now + timedelta(minutes=1))
        self.assertNotIn("new_device", same_device["flags"])
        other_device = self.record(ip_address="203.0.113.10", user_agent=FIREFOX,
                                   now=self.now + timedelta(minutes=2))
        self.assertIn("new_device", other_device["flags"])

    def test_an_existing_session_makes_the_device_known(self):
        auth.create_session(OWNER, "subject", user_agent=CHROME, ip_address="10.0.0.1")
        event = self.record(ip_address="203.0.113.10", user_agent=CHROME)
        self.assertNotIn("new_device", event["flags"])

    def test_new_network_is_flagged_for_success_only(self):
        self.record(ip_address="10.0.0.10", user_agent=CHROME)
        changed = self.record(ip_address="10.0.5.10", user_agent=CHROME,
                              now=self.now + timedelta(minutes=1))
        self.assertIn("new_network", changed["flags"])
        failed = self.record(status="failed", ip_address="10.0.9.10", user_agent=CHROME,
                             now=self.now + timedelta(minutes=2))
        self.assertNotIn("new_network", failed["flags"])

    def test_multiple_addresses_in_a_short_window_are_high_risk(self):
        for index in range(3):
            event = self.record(ip_address=f"198.51.100.{10 + index}", user_agent=CHROME,
                                now=self.now + timedelta(minutes=index))
        self.assertIn("many_ips", event["flags"])
        self.assertEqual(event["risk"], "high")

    def test_repeated_failures_reach_high_risk_on_the_fifth_attempt(self):
        for index in range(5):
            event = self.record(status="failed", ip_address="203.0.113.10", user_agent=CHROME,
                                now=self.now + timedelta(seconds=index))
            if index < 4:
                self.assertNotIn("repeated_failures", event["flags"])
        self.assertEqual(event["flags"], ["repeated_failures"])
        self.assertEqual(event["risk"], "high")

    def test_impossible_travel_is_flagged_and_high_risk(self):
        self.record(ip_address="203.0.113.10", user_agent=CHROME, geo=TOKYO)
        event = self.record(ip_address="203.0.113.10", user_agent=CHROME, geo=NEW_YORK,
                            now=self.now + timedelta(hours=1))
        self.assertEqual(event["flags"], ["impossible_travel"])
        self.assertEqual(event["risk"], "high")

    def test_lookback_limit_summary_and_retention(self):
        old = self.record(ip_address="203.0.113.10", user_agent=CHROME,
                          now=self.now - timedelta(days=40))
        self.assertIsNotNone(old)
        recent = self.record(ip_address="203.0.113.10", user_agent=CHROME,
                             now=self.now - timedelta(minutes=1))
        self.assertIsNotNone(recent)
        self.assertEqual([item["id"] for item in login_activity.list_for(OWNER)], [recent["id"]])
        self.assertIn(old["id"], [item["id"] for item in login_activity.list_for(OWNER, days=60)])
        self.assertEqual([item["id"] for item in login_activity.list_for(OWNER, limit=1)], [recent["id"]])
        self.assertEqual(login_activity.summary(OWNER), {"total": 1, "failed": 0, "high_risk": 0})
        with store.connect() as db:
            db.execute("UPDATE user_login_activity SET created_at = ? WHERE id = ?",
                       ((self.now - timedelta(days=100)).isoformat(), recent["id"]))
        self.assertEqual(login_activity.prune(90), 1)
        self.assertIn(old["id"], [item["id"] for item in login_activity.list_for(OWNER, days=60)])


class LoginActivityApiTests(AdminApiTestCase):
    @staticmethod
    def cookie(token):
        return {"Cookie": auth.COOKIE_NAME + "=" + token}

    def test_endpoint_requires_authentication(self):
        status, _headers, body = self.raw_request("GET", "/api/user/login-activity", email=None)
        self.assertEqual(status, 401, body)

    def test_lists_only_the_current_account_without_email(self):
        token = auth.create_session(OWNER, "subject", user_agent=CHROME, ip_address="10.0.0.1")
        login_activity.record_success(OWNER, "203.0.113.10", CHROME, geo=TOKYO)
        login_activity.record_failure("other@example.com", "not_allowed", "203.0.113.11", CHROME, geo=TOKYO)
        status, _headers, body = self.raw_request(
            "GET", "/api/user/login-activity", email=None, headers=self.cookie(token))
        self.assertEqual(status, 200, body)
        payload = json.loads(body)
        self.assertEqual(payload["days"], 30)
        self.assertEqual(len(payload["events"]), 1)
        event = payload["events"][0]
        self.assertEqual(event["status"], "success")
        self.assertEqual(event["location"]["city"], "Tokyo")
        self.assertNotIn("email", event)


class LoginActivityProxyTests(AdminApiTestCase):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, {
            "VIDORA_PUBLIC_ORIGIN": "https://vidora.example",
            "VIDORA_TRUSTED_PROXIES": "127.0.0.1/32",
            "VIDORA_TRUST_PROXY_CLIENT_IP": "0",
            "VIDORA_GOOGLE_REDIRECT_URI": "https://vidora.example/auth/callback",
        })
        patcher.start()
        self.addCleanup(patcher.stop)
        self.httpd.transport_policy = transport.policy()

    def callback(self, source):
        state = auth.new_state()
        return self.raw_get(f"/auth/callback?code=code&state={state}", headers={
            "Host": "vidora.example", "X-Forwarded-Proto": "https", "User-Agent": CHROME,
            "Cookie": auth.STATE_COOKIE_NAME + "=" + state,
            "X-Real-IP": "1.1.1.1", **({"X-Forwarded-For": source} if source is not None else {}),
        })

    def test_callback_persists_visitor_ip_and_location_without_changing_limit_key(self):
        identity = {"email": OWNER, "sub": "subject", "email_verified": True}
        for source, expected in (("8.8.8.8", "8.8.8.8"), ("::ffff:808:808", "8.8.8.8"),
                                 ("2606:4700:4700:0:0:0:0:1111", "2606:4700:4700::1111")):
            with self.subTest(source=source), mock.patch.object(auth, "exchange_identity", return_value=identity), \
                    mock.patch.object(geoip, "describe", return_value=TOKYO) as describe, \
                    mock.patch.object(login_limits, "admit", wraps=login_limits.admit) as admit:
                status, headers, body = self.callback(source)
                self.assertEqual(status, 302, body)
                token = headers["Set-Cookie"].split(";", 1)[0].split("=", 1)[1]
                jti = auth._payload_without_verifying(token)["jti"]
                self.assertEqual(user_sessions.get(OWNER, jti)["ip_address"], expected)
                event = login_activity.list_for(OWNER)[0]
                self.assertEqual(event["ip_address"], expected)
                self.assertEqual(event["location"]["label"], "Tokyo · Japan")
                describe.assert_called_once_with(expected)
                admit.assert_called_once_with("127.0.0.1", "callback")

    def test_denied_login_records_visitor_ip(self):
        blocked = "blocked@example.com"
        membership.update_settings(ADMIN, {"registration_open": False, "guest_monthly_limit": 10})
        with mock.patch.object(auth, "exchange_identity", return_value={"email": blocked, "sub": "blocked"}), \
                mock.patch.object(geoip, "describe", return_value=TOKYO):
            status, _headers, body = self.callback("8.8.8.8")
        self.assertEqual(status, 403, body)
        event = login_activity.list_for(blocked)[0]
        self.assertEqual((event["status"], event["reason"], event["ip_address"]),
                         ("failed", "not_allowed", "8.8.8.8"))
        self.assertEqual(user_sessions.list_for(blocked), [])

    def test_missing_or_invalid_forwarding_preserves_compatible_peer_fallback(self):
        for source in (None, "unknown", "8.8.8.8, 1.1.1.1"):
            with self.subTest(source=source), mock.patch.object(
                    auth, "exchange_identity", return_value={"email": OWNER, "sub": "subject"}):
                status, _headers, body = self.callback(source)
                self.assertEqual(status, 302, body)
                self.assertEqual(login_activity.list_for(OWNER)[0]["ip_address"], "127.0.0.1")


class LoginActivityCallbackTests(AdminStoreTestCase):
    @staticmethod
    def response(payload):
        response = mock.MagicMock()
        response.__enter__.return_value.read.return_value = json.dumps(payload).encode("utf-8")
        return response

    def identity(self, email=OWNER, verified=True):
        return {"email": email, "email_verified": verified, "sub": "subject-" + email}

    def test_success_records_before_session_creation(self):
        with mock.patch.object(auth.urllib.request, "urlopen", side_effect=[
                self.response({"access_token": "token"}), self.response(self.identity())]):
            token = auth.exchange_code("code", user_agent=CHROME, ip_address="10.9.9.9")
        self.assertTrue(token)
        event = login_activity.list_for(OWNER)[0]
        self.assertEqual(event["status"], "success")
        self.assertEqual(event["reason"], "")
        self.assertEqual(event["device_type"], "電腦")
        self.assertIn("new_device", event["flags"])

    def test_unverified_and_disallowed_accounts_record_failures(self):
        with mock.patch.object(auth.urllib.request, "urlopen", side_effect=[
                self.response({"access_token": "token"}), self.response(self.identity(verified=False))]):
            with self.assertRaises(ValueError):
                auth.exchange_code("code", user_agent=CHROME, ip_address="10.9.9.9")
        event = login_activity.list_for(OWNER)[0]
        self.assertEqual((event["status"], event["reason"]), ("failed", "unverified_email"))
        blocked = "blocked@example.com"
        membership.update_settings(ADMIN, {"registration_open": False, "guest_monthly_limit": 10})
        with mock.patch.object(auth.urllib.request, "urlopen", side_effect=[
                self.response({"access_token": "token"}), self.response(self.identity(blocked))]):
            with self.assertRaises(PermissionError):
                auth.exchange_code("code", user_agent=CHROME, ip_address="10.9.9.9")
        event = login_activity.list_for(blocked)[0]
        self.assertEqual((event["status"], event["reason"]), ("failed", "not_allowed"))

    def test_activity_failure_never_blocks_sign_in(self):
        with mock.patch.object(login_activity, "record_success", side_effect=RuntimeError("database full")):
            with mock.patch.object(auth.urllib.request, "urlopen", side_effect=[
                    self.response({"access_token": "token"}), self.response(self.identity())]):
                token = auth.exchange_code("code", user_agent=CHROME, ip_address="10.9.9.9")
        self.assertTrue(token)
        self.assertIsNotNone(auth.read_session(token))
        self.assertEqual(login_activity.list_for(OWNER), [])


class LoginRiskAlertTests(AdminStoreTestCase):
    def setUp(self):
        super().setUp()
        self.now = datetime.now(timezone.utc).replace(microsecond=0)

    def high_risk_events(self):
        login_activity.record_success(OWNER, "203.0.113.10", CHROME, geo=TOKYO,
                                      now=self.now - timedelta(hours=1))
        login_activity.record_success(OWNER, "203.0.113.10", CHROME, geo=NEW_YORK, now=self.now)

    def collect(self, now=None, **overrides):
        with store.connect() as db:
            settings = dict(alerts._settings(db), **overrides)
            return alerts._collect(db, settings, now or self.now + timedelta(minutes=1))

    def test_high_risk_login_creates_critical_alert_without_pii(self):
        self.high_risk_events()
        candidates, evaluated = self.collect()
        self.assertIn("login_risk", evaluated)
        item = [candidate for candidate in candidates if candidate[0] == "login_risk"][0]
        self.assertEqual(item[1], "login_risk")
        self.assertEqual(item[4], "critical")
        self.assertEqual(item[5], {"events": 1, "accounts": 1})
        self.assertNotIn(OWNER, json.dumps(item))
        self.assertNotIn("203.0.113.10", json.dumps(item))

    def test_threshold_and_switch_are_respected(self):
        self.high_risk_events()
        candidates, _evaluated = self.collect(login_risk_min_events=2)
        self.assertFalse([candidate for candidate in candidates if candidate[0] == "login_risk"])
        candidates, _evaluated = self.collect(login_risk_enabled=False)
        self.assertFalse([candidate for candidate in candidates if candidate[0] == "login_risk"])

    def test_normal_activity_does_not_alert(self):
        login_activity.record_success(OWNER, "203.0.113.10", CHROME, geo=TOKYO, now=self.now)
        candidates, evaluated = self.collect()
        self.assertIn("login_risk", evaluated)
        self.assertFalse([candidate for candidate in candidates if candidate[0] == "login_risk"])

    def test_prune_is_wired_into_maintenance(self):
        login_activity.record_success(OWNER, "203.0.113.10", CHROME, geo=TOKYO,
                                      now=self.now - timedelta(days=100))
        self.assertEqual(login_activity.prune(), 1)
        self.assertEqual(login_activity.list_for(OWNER, days=90), [])
