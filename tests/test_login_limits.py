import concurrent.futures
import ipaddress
import unittest
from email.message import Message
import http.client
import json
import os
from unittest import mock

from vidora import access, auth, login_limits, migrations, store, transport
from .helpers import ApiTestCase, StoreTestCase
from .test_login_transport import CHALLENGE_ENV, siteverify


class ClientIPPolicyTests(unittest.TestCase):
    def setUp(self):
        self.policy = transport.Policy("https://vidora.example", (ipaddress.ip_network("127.0.0.1/32"),), True)

    def headers(self, values):
        headers = Message()
        headers["Host"] = "vidora.example"
        headers["X-Forwarded-Proto"] = "https"
        for value in values:
            headers["X-Forwarded-For"] = value
        return headers

    def test_canonical_addresses_and_untrusted_peer(self):
        for source, expected in (("192.0.2.1", "192.0.2.1"), ("::ffff:c000:201", "192.0.2.1"),
                                 ("2001:0db8:0:0:0:0:0:1", "2001:db8::1")):
            headers = self.headers([source])
            headers["X-Real-IP"] = "203.0.113.99"
            self.assertEqual(self.policy.request_origin(headers, "127.0.0.1"), "https://vidora.example")
            self.assertEqual(self.policy.client_ip(headers, "127.0.0.1"), expected)
            self.assertEqual(self.policy.activity_ip(headers, "127.0.0.1"), expected)
            with self.assertRaises(ValueError):
                self.policy.request_origin(headers, "192.0.2.99")

    def test_missing_duplicate_chain_and_malformed_fail_closed(self):
        for values in ([], [""], ["unknown"], ["192.0.2.1", "192.0.2.2"], ["192.0.2.1, 192.0.2.2"],
                       ["[2001:db8::1]"], ["192.0.2.1:1234"], ["fe80::1%eth0"], [" 192.0.2.1"], ["192.0.2.1 "]):
            with self.subTest(values=values), self.assertRaises(ValueError):
                self.policy.request_origin(self.headers(values), "127.0.0.1")
        headers = self.headers(["192.0.2.1"])
        headers["Forwarded"] = "for=192.0.2.2;proto=https"
        with self.assertRaises(ValueError):
            self.policy.request_origin(headers, "127.0.0.1")

    def test_default_fallback_ignores_spoofed_headers(self):
        policy = transport.Policy(self.policy.origin, self.policy.proxies)
        headers = self.headers(["spoofed, chain", "::1"])
        headers["X-Real-IP"] = "192.0.2.123"
        self.assertEqual(policy.request_origin(headers, "127.0.0.1"), policy.origin)
        self.assertEqual(policy.client_ip(headers, "127.0.0.1"), "127.0.0.1")
        for name in ("X-Forwarded-For", "Forwarded", "X-Real-IP"):
            local = Message()
            local["Host"] = "localhost"
            local[name] = "192.0.2.1"
            with self.assertRaises(ValueError):
                transport.Policy("", ()).request_origin(local, "127.0.0.1")

    def test_activity_ip_uses_trusted_proxy_independently_of_rate_limits(self):
        peer = "172.26.0.1"
        policy = transport.Policy(self.policy.origin, (ipaddress.ip_network(peer + "/32"),))
        for source, expected in (("8.8.8.8", "8.8.8.8"), ("::ffff:808:808", "8.8.8.8"),
                                 ("2606:4700:4700:0:0:0:0:1111", "2606:4700:4700::1111")):
            with self.subTest(source=source):
                headers = self.headers([source])
                headers["X-Real-IP"] = "1.1.1.1"
                self.assertEqual(policy.request_origin(headers, peer), policy.origin)
                self.assertEqual(policy.activity_ip(headers, peer), expected)
                self.assertEqual(policy.client_ip(headers, peer), peer)

    def test_activity_ip_falls_back_for_missing_or_invalid_forwarding(self):
        policy = transport.Policy(self.policy.origin, self.policy.proxies)
        for values in ([], [""], ["unknown"], ["8.8.8.8", "1.1.1.1"], ["8.8.8.8, 1.1.1.1"],
                       ["[2606:4700:4700::1111]"], ["8.8.8.8:1234"], ["fe80::1%eth0"],
                       [" 8.8.8.8"], ["8.8.8.8 "]):
            with self.subTest(values=values):
                headers = self.headers(values)
                headers["X-Real-IP"] = "1.1.1.1"
                self.assertEqual(policy.request_origin(headers, "127.0.0.1"), policy.origin)
                self.assertEqual(policy.activity_ip(headers, "127.0.0.1"), "127.0.0.1")
        self.assertEqual(transport.Policy("", ()).activity_ip(Message(), "::ffff:127.0.0.1"), "127.0.0.1")

    def test_activity_ip_never_trusts_unconfigured_or_non_https_peers(self):
        headers = self.headers(["8.8.8.8"])
        for policy, peer in ((self.policy, "192.0.2.1"), (transport.Policy("", ()), "127.0.0.1"),
                             (transport.Policy("http://vidora.example", self.policy.proxies), "127.0.0.1")):
            with self.subTest(policy=policy, peer=peer):
                self.assertEqual(policy.activity_ip(headers, peer), peer)

    def test_opt_in_configuration_requires_https_and_strict_boolean(self):
        with mock.patch.dict(os.environ, {"VIDORA_PUBLIC_ORIGIN": "", "VIDORA_TRUSTED_PROXIES": "", "VIDORA_TRUST_PROXY_CLIENT_IP": "1"}):
            with self.assertRaises(ValueError):
                transport.policy()
        with mock.patch.dict(os.environ, {"VIDORA_PUBLIC_ORIGIN": self.policy.origin, "VIDORA_TRUSTED_PROXIES": "127.0.0.1/32"}):
            for value in ("true", "yes", "", "2"):
                with mock.patch.dict(os.environ, {"VIDORA_TRUST_PROXY_CLIENT_IP": value}), self.assertRaises(ValueError):
                    transport.policy()
            with mock.patch.dict(os.environ, {"VIDORA_TRUST_PROXY_CLIENT_IP": "1"}):
                self.assertTrue(transport.policy().trust_client_ip)


class LoginLimitsTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        login_limits._buckets.clear()
        self.addCleanup(login_limits._buckets.clear)

    def test_defaults_persistence_and_migration(self):
        self.assertEqual(login_limits.settings(), dict(attempts=10, window_seconds=300, cooldown_seconds=600))
        with store.connect() as db:
            db.execute("DROP TABLE login_rate_limit_settings")
            db.execute("DROP TABLE video_chapter_revisions")
            db.execute("DELETE FROM schema_migrations WHERE version >= 27")
        store.initialize()
        with store.connect() as db:
            self.assertEqual(migrations.current_version(db), migrations.LATEST_VERSION)
        policy = dict(attempts=3, window_seconds=60, cooldown_seconds=30)
        login_limits.save_settings("admin@example.com", policy)
        store.initialize()
        self.assertEqual(login_limits.settings(), policy)
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM admin_audit WHERE action='login_rate_limit.update'").fetchone()[0], 1)

    def test_strict_validation(self):
        default = login_limits.settings()
        for key, (low, high) in login_limits.BOUNDS.items():
            for value in (True, False, str(low), float(low), None, low - 1, high + 1):
                with self.assertRaises(ValueError):
                    login_limits.save_settings("admin", dict(default, **{key: value}))
        for value in ({}, [], None, dict(default, enabled=False)):
            with self.assertRaises(ValueError):
                login_limits.save_settings("admin", value)
        self.assertEqual(login_limits.settings(), default)

    def test_window_cooldown_and_independent_phases(self):
        login_limits.save_settings("admin", dict(attempts=1, window_seconds=60, cooldown_seconds=30))
        self.assertEqual(login_limits.admit("::ffff:192.0.2.1", "start", now=0), 0)
        self.assertEqual(login_limits.admit("192.0.2.1", "callback", now=1), 0)
        self.assertEqual(login_limits.admit("192.0.2.1", "start", now=1), 30)
        self.assertEqual(login_limits.admit("192.0.2.1", "start", now=2), 29)
        self.assertEqual(login_limits.admit("192.0.2.1", "start", now=31), 0)
        self.assertEqual(login_limits.admit("192.0.2.1", "start", now=91), 0)
        self.assertEqual(login_limits.admit("2001:db8::1", "start", now=0), 0)
        self.assertEqual(login_limits.admit("2001:0db8:0:0:0:0:0:1", "start", now=1), 30)

    def test_updates_apply_without_clearing_cooldown(self):
        login_limits.admit("192.0.2.1", "start", now=0)
        login_limits.save_settings("admin", dict(attempts=1, window_seconds=60, cooldown_seconds=30))
        self.assertEqual(login_limits.admit("192.0.2.1", "start", now=1), 30)
        login_limits.save_settings("admin", dict(attempts=100, window_seconds=3600, cooldown_seconds=86400))
        self.assertEqual(login_limits.admit("192.0.2.1", "start", now=2), 29)

    def test_concurrent_admission_and_bounded_capacity(self):
        with concurrent.futures.ThreadPoolExecutor(max_workers=20) as executor:
            results = list(executor.map(lambda _: login_limits.admit("192.0.2.1", "start", now=0), range(40)))
        self.assertEqual(results.count(0), 10)
        with mock.patch.object(login_limits, "MAX_BUCKETS", 1):
            self.assertEqual(login_limits.admit("192.0.2.2", "start", now=1), 600)
            self.assertEqual(len(login_limits._buckets), 1)
            self.assertEqual(login_limits.admit("192.0.2.2", "start", now=600), 0)


class LoginLimitRoutes(ApiTestCase):
    def setUp(self):
        super().setUp()
        auth._used_challenges.clear()
        auth._pending_states.clear()
        login_limits._buckets.clear()
        self.addCleanup(login_limits._buckets.clear)
        patch = mock.patch.dict(os.environ, CHALLENGE_ENV)
        patch.start()
        self.addCleanup(patch.stop)
        login_limits.save_settings("admin", dict(attempts=1, window_seconds=60, cooldown_seconds=30))

    def raw(self, method, path, body=None, headers=None):
        client = http.client.HTTPConnection("127.0.0.1", self.httpd.server_address[1])
        client.request(method, path, body=body, headers=headers or {})
        response = client.getresponse()
        result = response.status, response.headers, response.read()
        client.close()
        return result

    def login(self, **extra):
        return self.raw("POST", "/auth/google", "cf-turnstile-response=token", {
            "Origin": self.base_url, "Content-Type": "application/x-www-form-urlencoded", **extra})

    def test_start_blocks_before_external_call_and_returns_retry_after(self):
        with mock.patch.object(auth.urllib.request, "urlopen", return_value=siteverify()) as remote:
            status, headers, body = self.login(Accept="application/json")
            self.assertEqual(status, 200)
            self.assertIn("authorization_url", json.loads(body))
            self.assertIn("HttpOnly", headers["Set-Cookie"])
            status, headers, body = self.login()
            self.assertEqual(status, 429)
            self.assertGreater(int(headers["Retry-After"]), 0)
            self.assertEqual(headers["Cache-Control"], "no-store")
            self.assertIn("retry_after", json.loads(body))
            self.assertEqual(remote.call_count, 1)

    def test_browser_challenge_redirects_do_not_consume_oauth_admission(self):
        with mock.patch.object(auth.urllib.request, "urlopen", return_value=siteverify()) as remote:
            for _ in range(3):
                status, headers, _ = self.raw("GET", "/auth/google", headers={"Accept": "text/html"})
                self.assertEqual((status, headers["Location"]), (302, "/login"))
            remote.assert_not_called()
            status, _, body = self.login(Accept="application/json")
            self.assertEqual(status, 200)
            self.assertIn("authorization_url", json.loads(body))
            self.assertEqual(remote.call_count, 1)

    def test_public_oauth_without_turnstile_still_limits_start_and_callback_independently(self):
        env = {"VIDORA_PUBLIC_ORIGIN": "https://vidora.example", "VIDORA_TRUSTED_PROXIES": "127.0.0.1/32",
               "VIDORA_GOOGLE_REDIRECT_URI": "https://vidora.example/auth/callback",
               "VIDORA_TURNSTILE_ENABLED": "", "VIDORA_TURNSTILE_SITE_KEY": "", "VIDORA_TURNSTILE_SECRET_KEY": ""}
        proxy = {"Host": "vidora.example", "X-Forwarded-Proto": "https", "Accept": "application/json"}
        with mock.patch.dict(os.environ, env), mock.patch.object(auth, "verify_turnstile") as verify, mock.patch.object(
                auth.urllib.request, "urlopen") as remote, mock.patch.object(auth, "new_state", wraps=auth.new_state) as new_state:
            status, headers, body = self.raw("GET", "/auth/google", headers=proxy)
            self.assertEqual(status, 200)
            self.assertIn("authorization_url", json.loads(body))
            cookie = headers["Set-Cookie"].split(";", 1)[0]
            state = cookie.split("=", 1)[1]
            self.assertIn("; Secure", headers["Set-Cookie"])
            for method, body in (("GET", None), ("POST", "cf-turnstile-response=unused")):
                status, headers, _ = self.raw(method, "/auth/google", body=body, headers=dict(
                    proxy, Origin="https://vidora.example", **{"Content-Type": "application/x-www-form-urlencoded"}))
                self.assertEqual(status, 429)
                self.assertGreater(int(headers["Retry-After"]), 0)
                self.assertEqual(headers["Cache-Control"], "no-store")
            new_state.assert_called_once()
            callback = f"/auth/callback?code=code&state={state}"
            with mock.patch.object(auth, "exchange_code", return_value="session-token") as exchange:
                self.assertEqual(self.raw("GET", callback, headers=dict(proxy, Cookie=cookie))[0], 302)
                self.assertEqual(self.raw("GET", callback, headers=dict(proxy, Cookie=cookie))[0], 429)
                exchange.assert_called_once_with("code", user_agent="", ip_address="127.0.0.1")
            verify.assert_not_called()
            remote.assert_not_called()

    def test_failed_attempts_count_and_callback_rejects_before_exchange(self):
        with mock.patch.object(auth, "verify_turnstile", side_effect=ValueError("bad")) as verify:
            self.assertEqual(self.login()[0], 403)
            self.assertEqual(self.login()[0], 429)
            self.assertEqual(verify.call_count, 1)
        self.assertEqual(self.raw("GET", "/auth/callback")[0], 400)
        state = auth.new_state()
        with mock.patch.object(auth, "exchange_code") as exchange:
            status, headers, body = self.raw("GET", f"/auth/callback?state={state}&code=secret", headers={"Cookie": auth.STATE_COOKIE_NAME + "=" + state})
            self.assertEqual(status, 429)
            self.assertIn(b"retry_after=", body)
            self.assertEqual(headers["Content-Type"], "text/html; charset=utf-8")
            exchange.assert_not_called()
        self.assertTrue(auth.consume_state(state), "429 must not consume pending OAuth state")

    def test_proxy_forwarding_cannot_select_a_bucket(self):
        proxy_env = dict(VIDORA_PUBLIC_ORIGIN="https://vidora.example", VIDORA_TRUSTED_PROXIES="127.0.0.1/32")
        with mock.patch.dict(os.environ, proxy_env), mock.patch.object(auth, "verify_turnstile", side_effect=ValueError("bad")):
            for expected, forwarded in ((403, {"X-Forwarded-For": "192.0.2.1"}), (429, {"X-Forwarded-For": "2001:db8::1, 192.0.2.2", "X-Real-IP": "192.0.2.3"})):
                status, _, _ = self.login(Host="vidora.example", Origin="https://vidora.example", **{"X-Forwarded-Proto": "https", **forwarded})
                self.assertEqual(status, expected)
            self.assertEqual(len(login_limits._buckets), 1)

    def test_opt_in_proxy_client_buckets_and_health_boundary(self):
        environment = dict(VIDORA_PUBLIC_ORIGIN="https://vidora.example", VIDORA_TRUSTED_PROXIES="127.0.0.1/32", VIDORA_TRUST_PROXY_CLIENT_IP="1")
        proxy = {"Host": "vidora.example", "Origin": "https://vidora.example", "X-Forwarded-Proto": "https"}
        with mock.patch.dict(os.environ, environment), mock.patch.object(auth, "verify_turnstile", side_effect=ValueError("bad")):
            for client, expected in (("192.0.2.1", 403), ("192.0.2.2", 403), ("::ffff:192.0.2.1", 429)):
                self.assertEqual(self.login(**proxy, **{"X-Forwarded-For": client})[0], expected)
            self.assertEqual(len(login_limits._buckets), 2)
            self.assertEqual(self.raw("GET", "/api/auth/config", headers=proxy)[0], 403)
            self.assertEqual(self.raw("GET", "/healthz")[0], 200)
            self.assertEqual(self.raw("GET", "/healthz", headers=proxy)[0], 403)
            self.assertEqual(self.raw("GET", "/healthz?x=1")[0], 403)
            connection = http.client.HTTPConnection("127.0.0.1", self.httpd.server_port, timeout=10)
            try:
                connection.putrequest("GET", "/api/auth/config", skip_host=True)
                for key, value in proxy.items():
                    connection.putheader(key, value)
                connection.putheader("X-Forwarded-For", "192.0.2.1")
                connection.putheader("X-Forwarded-For", "192.0.2.2")
                connection.endheaders()
                response = connection.getresponse()
                self.assertEqual(response.status, 403)
                response.read()
            finally:
                connection.close()

    def test_json_login_preserves_secure_cookie_and_hsts(self):
        environment = dict(VIDORA_PUBLIC_ORIGIN="https://vidora.example", VIDORA_TRUSTED_PROXIES="127.0.0.1/32",
                           VIDORA_TRUST_PROXY_CLIENT_IP="1", VIDORA_GOOGLE_REDIRECT_URI="https://vidora.example/auth/callback")
        with mock.patch.dict(os.environ, environment), mock.patch.object(auth.urllib.request, "urlopen", return_value=siteverify(hostname="vidora.example")):
            status, headers, body = self.login(Host="vidora.example", Origin="https://vidora.example", Accept="application/json",
                                               **{"X-Forwarded-Proto": "https", "X-Forwarded-For": "192.0.2.1"})
            self.assertEqual(status, 200)
            self.assertIn("Secure", headers["Set-Cookie"])
            self.assertIn("SameSite=Lax", headers["Set-Cookie"])
            self.assertEqual(headers["Strict-Transport-Security"], "max-age=31536000")
            self.assertTrue(json.loads(body)["authorization_url"].startswith("https://accounts.google.com/"))

    def test_admin_only_api(self):
        route = "/api/admin/login-rate-limit"
        self.assertEqual(self.raw("GET", route)[0], 401)
        for role, expected in (("", 403), ("viewer", 403), ("operator", 403), ("admin", 200)):
            with mock.patch.object(auth, "read_session", return_value={"email": "admin@example.com"}), mock.patch.object(access, "role", return_value=role):
                self.assertEqual(self.raw("GET", route)[0], expected)
                status, _, _ = self.raw("PUT", route, json.dumps(dict(attempts=2, window_seconds=60, cooldown_seconds=30)),
                                        {"Content-Type": "application/json", "Origin": self.base_url})
                self.assertEqual(status, expected)
        self.assertEqual(login_limits.settings()["attempts"], 2)
