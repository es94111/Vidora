"""Account device listing, revocation and optional GeoIP caching."""
import json
import os
import urllib.parse
from unittest import mock

from vidora import auth, geoip, migrations, store, user_sessions

from .test_admin import ADMIN, OWNER, AdminApiTestCase, AdminStoreTestCase


class UserSessionStoreTests(AdminStoreTestCase):
    def test_sessions_are_registered_with_device_metadata_and_marked_current(self):
        token = auth.create_session(
            OWNER, "subject", user_agent="Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/120.0 Safari/537.36",
            ip_address="10.1.2.3",
        )
        second = auth.create_session(OWNER, "subject", user_agent="Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) Version/17.0 Mobile Safari/604.1",
                                     ip_address="10.9.8.7")
        payload = auth._payload_without_verifying(token)
        sessions = user_sessions.list_for(OWNER, current_jti=payload["jti"])
        self.assertEqual(len(sessions), 2)
        current = [item for item in sessions if item["current"]]
        self.assertEqual(len(current), 1)
        self.assertEqual(current[0]["device"]["browser"], "Chrome")
        self.assertEqual(current[0]["device"]["os"], "macOS")
        self.assertEqual(current[0]["device"]["device"], "電腦")
        self.assertEqual(current[0]["ip_address"], "10.1.2.3")
        self.assertEqual(current[0]["location"]["label"], "本機或私人網路")
        other = [item for item in sessions if not item["current"]][0]
        self.assertEqual(other["device"]["browser"], "Safari")
        self.assertEqual(other["device"]["device"], "手機")
        self.assertNotIn("fingerprint", other)
        self.assertEqual(user_sessions.active_count(OWNER), 2)
        self.assertIsNotNone(auth.read_session(second))

    def test_last_active_is_refreshed_and_expired_rows_are_hidden(self):
        token = auth.create_session(OWNER, "subject", user_agent="test", ip_address="10.0.0.2")
        jti = auth._payload_without_verifying(token)["jti"]
        before = user_sessions.get(OWNER, jti)
        user_sessions.touch(jti, OWNER)
        after = user_sessions.get(OWNER, jti)
        self.assertGreaterEqual(after["last_active_at"], before["last_active_at"])
        with store.connect() as db:
            db.execute("UPDATE user_sessions SET expires_at = ? WHERE jti = ?",
                       ("2000-01-01T00:00:00+00:00", jti))
        self.assertEqual(user_sessions.list_for(OWNER), [])
        self.assertEqual(user_sessions.active_count(OWNER), 0)

    def test_legacy_cookie_backfills_metadata_once(self):
        token = auth.create_session(OWNER, "subject", user_agent="curl/8.0", ip_address="10.0.0.9")
        jti = auth._payload_without_verifying(token)["jti"]
        user_sessions.mark_revoked(jti, OWNER)
        with store.connect() as db:
            db.execute("DELETE FROM user_sessions WHERE jti = ?", (jti,))
        self.assertIsNotNone(auth.read_session(token))
        row = user_sessions.get(OWNER, jti)
        self.assertIsNotNone(row)
        self.assertEqual(row["fingerprint"], auth.fingerprint(token))
        self.assertEqual(row["user_agent"], "")

    def test_revocation_helpers_protect_the_current_session(self):
        first = auth.create_session(OWNER, "first")
        second = auth.create_session(OWNER, "second")
        other = auth.create_session(OWNER, "third")
        second_jti = auth._payload_without_verifying(second)["jti"]
        with self.assertRaises(ValueError):
            auth.revoke_session_by_jti(first, auth._payload_without_verifying(first)["jti"])
        self.assertTrue(auth.revoke_session_by_jti(first, second_jti))
        self.assertFalse(auth.revoke_session_by_jti(first, second_jti))
        self.assertEqual(auth.revoke_other_sessions(first), 1)
        self.assertIsNotNone(auth.read_session(first))
        self.assertIsNone(auth.read_session(second))
        self.assertIsNone(auth.read_session(other))
        self.assertEqual(user_sessions.active_count(OWNER), 1)

    def test_foreign_and_unknown_sessions_cannot_be_revoked(self):
        foreign = auth.create_session(ADMIN, "admin")
        owner_token = auth.create_session(OWNER, "owner")
        foreign_jti = auth._payload_without_verifying(foreign)["jti"]
        self.assertFalse(auth.revoke_session_by_jti(owner_token, foreign_jti))
        self.assertIsNotNone(auth.read_session(foreign))

    def test_device_parser_handles_common_agents(self):
        cases = {
            "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Edg/121.0": ("Edge", "Windows", "電腦"),
            "Mozilla/5.0 (X11; Linux x86_64) Gecko/20100101 Firefox/122.0": ("Firefox", "Linux", "電腦"),
            "Mozilla/5.0 (Linux; Android 14; SM-T870) SamsungBrowser/24.0": ("Samsung Internet", "Android", "平板"),
            "curl/8.4.0": ("命令列工具", "其他", "未知"),
        }
        for agent, expected in cases.items():
            with self.subTest(agent=agent):
                device = user_sessions.describe_agent(agent)
                self.assertEqual((device["browser"], device["os"], device["device"]), expected)

    def test_agent_hash_ignores_browser_version_changes(self):
        first = user_sessions.agent_hash("Mozilla/5.0 Chrome/120.0 Safari/537.36")
        second = user_sessions.agent_hash("Mozilla/5.0 Chrome/121.0 Safari/537.36")
        self.assertEqual(first, second)
        self.assertNotEqual(first, user_sessions.agent_hash("Mozilla/5.0 Firefox/121.0"))
        self.assertEqual(user_sessions.network("192.168.1.42"), "192.168.1.0/24")
        self.assertEqual(user_sessions.network("not-an-ip"), "")

    def test_migration_creates_device_tables(self):
        with store.connect() as db:
            tables = {row["name"] for row in db.execute("SELECT name FROM sqlite_master WHERE type = 'table'")}
            self.assertEqual(migrations.current_version(db), migrations.LATEST_VERSION)
        self.assertIn("user_sessions", tables)
        self.assertIn("geoip_cache", tables)


class UserSessionApiTests(AdminApiTestCase):
    def token(self, email=OWNER, agent="Mozilla/5.0 Chrome/120.0", ip="10.0.0.4"):
        return auth.create_session(email, "subject-" + email, user_agent=agent, ip_address=ip)

    @staticmethod
    def cookie(token):
        return {"Cookie": auth.COOKIE_NAME + "=" + token}

    @staticmethod
    def jti(token):
        return auth._payload_without_verifying(token)["jti"]

    def test_endpoint_requires_authentication(self):
        status, _headers, body = self.raw_request("GET", "/api/user/sessions", email=None)
        self.assertEqual(status, 401, body)

    def test_lists_sessions_and_revokes_every_other_device(self):
        current = self.token(agent="Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/120.0")
        second = self.token(agent="Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) Version/17.0 Mobile Safari/604.1",
                            ip="10.0.0.5")
        status, _headers, body = self.raw_request("GET", "/api/user/sessions", email=None,
                                                  headers=self.cookie(current))
        self.assertEqual(status, 200, body)
        payload = json.loads(body)
        self.assertEqual(payload["current_jti"], self.jti(current))
        self.assertEqual(len(payload["sessions"]), 2)
        self.assertEqual(sum(1 for item in payload["sessions"] if item["current"]), 1)

        status, _headers, body = self.raw_request("POST", "/api/user/sessions/revoke-others",
                                                  payload={}, email=None, headers=self.cookie(current))
        self.assertEqual(status, 200, body)
        self.assertEqual(json.loads(body), {"revoked": 1})
        self.assertEqual(self.raw_request("GET", "/api/user/sessions", email=None,
                                          headers=self.cookie(second))[0], 401)
        self.assertEqual(self.raw_request("GET", "/api/user/sessions", email=None,
                                          headers=self.cookie(current))[0], 200)
        self.assertIsNone(auth.read_session(second))

    def test_revokes_one_named_device_and_refuses_current_or_unknown(self):
        current = self.token()
        second = self.token(agent="Mozilla/5.0 Firefox/121.0")
        path = "/api/user/sessions/" + self.jti(second)
        status, _headers, body = self.raw_request("DELETE", path, payload={}, email=None,
                                                  headers=self.cookie(current))
        self.assertEqual(status, 200, body)
        self.assertEqual(self.raw_request("GET", "/api/user/sessions", email=None,
                                          headers=self.cookie(second))[0], 401)
        self.assertEqual(self.raw_request("DELETE", path, payload={}, email=None,
                                          headers=self.cookie(current))[0], 404)
        self.assertEqual(self.raw_request("DELETE", "/api/user/sessions/" + self.jti(current),
                                          payload={}, email=None, headers=self.cookie(current))[0], 400)
        self.assertEqual(self.raw_request("DELETE", "/api/user/sessions/not-a-session",
                                          payload={}, email=None, headers=self.cookie(current))[0], 404)
        self.assertEqual(self.raw_request("GET", "/api/user/sessions", email=None,
                                          headers=self.cookie(current))[0], 200)

    def test_cannot_revoke_another_accounts_device(self):
        owner = self.token()
        foreign = self.token(email=ADMIN)
        status, _headers, _body = self.raw_request(
            "DELETE", "/api/user/sessions/" + self.jti(foreign), payload={}, email=None,
            headers=self.cookie(owner),
        )
        self.assertEqual(status, 404)
        self.assertIsNotNone(auth.read_session(foreign))

    def test_cross_origin_revocation_is_rejected(self):
        token = self.token()
        status, _headers, _body = self.raw_request(
            "POST", "/api/user/sessions/revoke-others", payload={}, email=None,
            headers=dict(self.cookie(token), Origin="https://evil.example", **{"Sec-Fetch-Site": "cross-site"}),
        )
        self.assertEqual(status, 403)


class GeoIpTests(AdminStoreTestCase):
    def response(self, payload):
        response = mock.MagicMock()
        response.__enter__.return_value.read.return_value = json.dumps(payload).encode("utf-8")
        return response

    def test_ipwho_lookup_is_parsed_and_cached(self):
        payload = {"success": True, "country": "Japan", "region": "Tokyo", "city": "Chiyoda",
                   "latitude": 35.69, "longitude": 139.75}
        with mock.patch.object(geoip.urllib.request, "urlopen", return_value=self.response(payload)) as opener:
            first = geoip.describe("8.8.8.8")
            second = geoip.describe("8.8.8.8")
        self.assertEqual(first["label"], "Chiyoda · Tokyo")
        self.assertEqual(first["country"], "Japan")
        self.assertEqual(first["latitude"], 35.69)
        self.assertEqual(second, first)
        self.assertEqual(opener.call_count, 1)
        request = opener.call_args.args[0]
        self.assertTrue(request.full_url.startswith("https://ipwho.is/8.8.8.8"))

    def test_ipinfo_provider_and_invalid_provider(self):
        payload = {"country": "US", "region": "California", "city": "Mountain View", "loc": "37.4,-122.1"}
        with mock.patch.dict(os.environ, {"VIDORA_GEOIP_PROVIDER": "ipinfo.io"}), \
                mock.patch.object(geoip.urllib.request, "urlopen", return_value=self.response(payload)) as opener:
            result = geoip.describe("1.1.1.1")
        self.assertEqual(result["source"], "ipinfo.io")
        self.assertEqual(result["label"], "Mountain View · California")
        self.assertEqual(result["longitude"], -122.1)
        self.assertIn("https://ipinfo.io/1.1.1.1/json", opener.call_args.args[0].full_url)
        with mock.patch.dict(os.environ, {"VIDORA_GEOIP_PROVIDER": "example.invalid"}):
            self.assertEqual(geoip.describe("1.1.1.1")["label"], "")
        with mock.patch.dict(os.environ, {"VIDORA_GEOIP_PROVIDER": "none"}):
            self.assertEqual(geoip.describe("1.1.1.1")["label"], "")

    def test_private_addresses_are_never_sent_and_failures_are_negative_cached(self):
        with mock.patch.object(geoip.urllib.request, "urlopen") as opener:
            self.assertEqual(geoip.describe("127.0.0.1")["label"], "本機或私人網路")
            self.assertEqual(geoip.describe("192.168.1.4")["label"], "本機或私人網路")
            self.assertEqual(geoip.describe("::1")["label"], "本機或私人網路")
            opener.assert_not_called()
        with mock.patch.object(geoip.urllib.request, "urlopen", side_effect=OSError("offline")) as opener:
            self.assertEqual(geoip.describe("9.9.9.9")["label"], "")
            self.assertEqual(geoip.describe("9.9.9.9")["label"], "")
            self.assertEqual(opener.call_count, 1)

    def test_cache_seconds_falls_back_for_invalid_values(self):
        with mock.patch.dict(os.environ, {"VIDORA_GEOIP_CACHE_SECONDS": "120"}):
            self.assertEqual(geoip.cache_seconds(), geoip.DEFAULT_CACHE_SECONDS)
        with mock.patch.dict(os.environ, {"VIDORA_GEOIP_CACHE_SECONDS": "3600"}):
            self.assertEqual(geoip.cache_seconds(), 3600)

    def test_prune_removes_old_cache_rows(self):
        with mock.patch.object(geoip.urllib.request, "urlopen",
                               return_value=self.response({"success": True, "country": "Japan"})):
            geoip.describe("4.4.4.4")
        with store.connect() as db:
            db.execute("UPDATE geoip_cache SET fetched_at = '0'")
        self.assertEqual(geoip.prune(days=2), 1)
