import http.client
import json
import os
import shutil
import subprocess
import time
from pathlib import Path
import unittest
import urllib.parse
from datetime import datetime, timezone
from email.message import Message
from unittest import mock

from vidora import auth, login_limits, sharing, transport
from .helpers import ApiTestCase
from .test_sessions import AUTH_ENV


CHALLENGE_ENV = dict(AUTH_ENV, VIDORA_TURNSTILE_ENABLED="1",
                     VIDORA_TURNSTILE_SITE_KEY="test-site", VIDORA_TURNSTILE_SECRET_KEY="test-secret")


def siteverify(**changes):
    result = {"success": True, "hostname": "localhost", "action": "login",
              "challenge_ts": datetime.now(timezone.utc).isoformat()}
    result.update(changes)
    response = mock.MagicMock()
    response.__enter__.return_value.read.return_value = json.dumps(result).encode()
    return response


class LoginFrontendTests(unittest.TestCase):
    @unittest.skipUnless(shutil.which("node"), "Node is required for login runtime checks")
    def test_login_challenge_loading_expiry_failure_and_submission(self):
        root = Path(__file__).resolve().parent.parent
        result = subprocess.run(["node", str(root / "tests/frontend/login_harness.mjs")],
                                cwd=root, capture_output=True, text=True, timeout=20)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)


class TurnstileTests(unittest.TestCase):
    def setUp(self):
        patcher = mock.patch.dict(os.environ, CHALLENGE_ENV, clear=True)
        patcher.start()
        self.addCleanup(patcher.stop)
        auth._used_challenges.clear()
        auth._pending_states.clear()

    def test_oauth_without_turnstile_settings_does_not_require_a_challenge(self):
        for flag in (None, "", "  ", "0"):
            env = dict(AUTH_ENV)
            if flag is not None:
                env["VIDORA_TURNSTILE_ENABLED"] = flag
            with self.subTest(flag=flag), mock.patch.dict(os.environ, env, clear=True), mock.patch.object(
                    auth.urllib.request, "urlopen") as remote:
                auth.validate_config()
                self.assertTrue(auth.enabled())
                self.assertFalse(auth.turnstile_enabled())
                self.assertEqual(auth.turnstile_config()["site_key"], "")
                auth.verify_turnstile(None)
                remote.assert_not_called()

    def test_configured_keys_still_enable_turnstile_unless_explicitly_disabled(self):
        for index, flag in enumerate((None, "", "  ")):
            env = dict(CHALLENGE_ENV)
            env.pop("VIDORA_TURNSTILE_ENABLED")
            if flag is not None:
                env["VIDORA_TURNSTILE_ENABLED"] = flag
            with self.subTest(flag=flag), mock.patch.dict(os.environ, env, clear=True), mock.patch.object(
                    auth.urllib.request, "urlopen", return_value=siteverify()) as remote:
                self.assertTrue(auth.turnstile_enabled())
                auth.verify_turnstile(f"auto-enabled-{index}")
                remote.assert_called_once()
        with mock.patch.dict(os.environ, {"VIDORA_TURNSTILE_ENABLED": "0"}), mock.patch.object(
                auth.urllib.request, "urlopen") as remote:
            self.assertFalse(auth.turnstile_config()["enabled"])
            self.assertEqual(auth.turnstile_config()["site_key"], "")
            auth.verify_turnstile(None)
            remote.assert_not_called()

    def test_partial_or_explicitly_required_turnstile_configuration_fails_closed(self):
        cases = [
            {"VIDORA_TURNSTILE_SITE_KEY": "test-site"},
            {"VIDORA_TURNSTILE_SECRET_KEY": "test-secret"},
            {"VIDORA_TURNSTILE_ENABLED": "1"},
            {"VIDORA_TURNSTILE_ENABLED": "1", "VIDORA_TURNSTILE_SITE_KEY": "test-site"},
            {"VIDORA_TURNSTILE_ENABLED": "1", "VIDORA_TURNSTILE_SECRET_KEY": "test-secret"},
            {"VIDORA_TURNSTILE_ENABLED": "true"},
            {"VIDORA_TURNSTILE_ENABLED": "2"},
        ]
        with mock.patch.object(auth.urllib.request, "urlopen") as remote:
            for values in cases:
                with self.subTest(values=values), mock.patch.dict(os.environ, dict(AUTH_ENV, **values), clear=True):
                    with self.assertRaises(ValueError):
                        auth.verify_turnstile("token")
            with mock.patch.dict(os.environ, dict(CHALLENGE_ENV, VIDORA_GOOGLE_CLIENT_ID=""), clear=True):
                with self.assertRaises(ValueError):
                    auth.turnstile_config()
            remote.assert_not_called()

    def test_valid_challenge_uses_tls_siteverify_and_cannot_be_replayed(self):
        with mock.patch.object(auth.urllib.request, "urlopen", return_value=siteverify()) as call:
            auth.verify_turnstile("token")
            request = call.call_args.args[0]
            self.assertEqual(request.full_url, "https://challenges.cloudflare.com/turnstile/v0/siteverify")
            self.assertEqual(urllib.parse.parse_qs(request.data.decode()),
                             {"secret": ["test-secret"], "response": ["token"]})
            self.assertEqual(call.call_args.kwargs["timeout"], 10)
            with self.assertRaises(ValueError):
                auth.verify_turnstile("token")
            self.assertEqual(call.call_count, 1)

    def test_invalid_results_fail_closed(self):
        results = [{"success": False}, {"success": "true"}, {"hostname": "evil.example"},
                   {"action": "not-login"}, {"challenge_ts": "bad"},
                   {"challenge_ts": datetime.fromtimestamp(time.time() - 301, timezone.utc).isoformat()},
                   {"challenge_ts": datetime.fromtimestamp(time.time() + 10, timezone.utc).isoformat()},
                   {"challenge_ts": datetime.now().isoformat()}]
        for index, result in enumerate(results):
            with self.subTest(result=result), mock.patch.object(
                    auth.urllib.request, "urlopen", return_value=siteverify(**result)):
                with self.assertRaises(ValueError):
                    auth.verify_turnstile(f"token-{index}")

    def test_missing_tokens_and_configuration_never_reach_network(self):
        with mock.patch.object(auth.urllib.request, "urlopen") as call:
            for token in (None, "", [], "x" * 2049):
                with self.assertRaises(ValueError):
                    auth.verify_turnstile(token)
            for name in ("VIDORA_TURNSTILE_SITE_KEY", "VIDORA_TURNSTILE_SECRET_KEY"):
                with mock.patch.dict(os.environ, {name: ""}), self.assertRaises(ValueError):
                    auth.verify_turnstile("token")
            call.assert_not_called()

    def test_network_error_is_generic_and_retry_requires_a_fresh_token(self):
        with mock.patch.object(auth.urllib.request, "urlopen", side_effect=OSError("secret upstream detail")) as call:
            with self.assertRaisesRegex(ValueError, "登入驗證失敗") as caught:
                auth.verify_turnstile("token")
            self.assertNotIn("secret", str(caught.exception))
            with self.assertRaises(ValueError):
                auth.verify_turnstile("token")
            self.assertEqual(call.call_count, 1)

    def test_states_expire_and_can_only_be_consumed_once(self):
        state = auth.new_state()
        self.assertTrue(auth.consume_state(state))
        self.assertFalse(auth.consume_state(state))
        self.assertFalse(auth.consume_state("forged"))
        state = auth.new_state()
        with mock.patch.object(auth.time, "time", return_value=time.time() + 601):
            self.assertFalse(auth.consume_state(state))


class TransportPolicyTests(unittest.TestCase):
    def headers(self, **values):
        headers = Message()
        for key, value in values.items():
            headers[key.replace("_", "-")] = value
        return headers

    def test_public_requires_validated_proxy_and_exact_origin(self):
        with mock.patch.dict(os.environ, {"VIDORA_PUBLIC_ORIGIN": "https://video.example",
                                         "VIDORA_TRUSTED_PROXIES": "127.0.0.1/32"}, clear=True):
            policy = transport.policy()
        valid = self.headers(Host="video.example", X_Forwarded_Proto="https")
        self.assertEqual(policy.request_origin(valid, "127.0.0.1"), "https://video.example")
        for headers, peer in [
            (valid, "192.0.2.1"), (self.headers(Host="video.example"), "127.0.0.1"),
            (self.headers(Host="video.example", X_Forwarded_Proto="http"), "127.0.0.1"),
            (self.headers(Host="evil.example", X_Forwarded_Proto="https"), "127.0.0.1"),
            (self.headers(Host="video.example", X_Forwarded_Proto="https,http"), "127.0.0.1"),
            (self.headers(Host="video.example", X_Forwarded_Proto="https", Forwarded="proto=https"), "127.0.0.1"),
            (self.headers(Host="video.example", X_Forwarded_Proto="https", X_Forwarded_Host="evil.example"), "127.0.0.1"),
        ]:
            with self.subTest(headers=headers, peer=peer), self.assertRaises(ValueError):
                policy.request_origin(headers, peer)
        valid["Host"] = "video.example"
        with self.assertRaises(ValueError):
            policy.request_origin(valid, "127.0.0.1")

    def test_localhost_http_never_trusts_forwarded_headers_or_nonlocal_hosts(self):
        policy = transport.Policy("", ())
        for host in ("localhost:8000", "127.0.0.1:8000", "[::1]:8000"):
            self.assertEqual(policy.request_origin(self.headers(Host=host), "127.0.0.1"), "http://" + host)
        for headers, peer in [
            (self.headers(Host="evil.example"), "127.0.0.1"),
            (self.headers(Host="localhost", X_Forwarded_Proto="https"), "127.0.0.1"),
            (self.headers(Host="localhost", X_Forwarded_Host="localhost"), "127.0.0.1"),
            (self.headers(Host="localhost"), "192.0.2.1"),
            (self.headers(Host="localhost/path"), "127.0.0.1"),
        ]:
            with self.subTest(headers=headers, peer=peer), self.assertRaises(ValueError):
                policy.request_origin(headers, peer)

    def test_public_oauth_can_start_without_turnstile_settings(self):
        env = dict(AUTH_ENV, VIDORA_PUBLIC_ORIGIN="https://video.example",
                   VIDORA_TRUSTED_PROXIES="127.0.0.1/32",
                   VIDORA_GOOGLE_REDIRECT_URI="https://video.example/auth/callback")
        with mock.patch.dict(os.environ, env, clear=True):
            auth.validate_config()
            challenge = auth.turnstile_config()
            self.assertFalse(challenge["enabled"])
            policy = transport.validate_config("0.0.0.0", auth.enabled(), challenge["enabled"])
            self.assertEqual(policy.origin, "https://video.example")

    def test_bad_startup_configs_are_rejected(self):
        cases = [
            {"VIDORA_PUBLIC_ORIGIN": "http://video.example", "VIDORA_TRUSTED_PROXIES": "127.0.0.1"},
            {"VIDORA_PUBLIC_ORIGIN": "https://video.example"},
            {"VIDORA_TRUSTED_PROXIES": "127.0.0.1"},
            {"VIDORA_PUBLIC_ORIGIN": "https://user@video.example", "VIDORA_TRUSTED_PROXIES": "127.0.0.1"},
            {"VIDORA_PUBLIC_ORIGIN": "https://video.example/path", "VIDORA_TRUSTED_PROXIES": "127.0.0.1"},
            {"VIDORA_PUBLIC_ORIGIN": "https://video.example:0", "VIDORA_TRUSTED_PROXIES": "127.0.0.1"},
            {"VIDORA_PUBLIC_ORIGIN": "https://video.example", "VIDORA_TRUSTED_PROXIES": "0.0.0.0/0"},
        ]
        for env in cases:
            with self.subTest(env=env), mock.patch.dict(os.environ, env, clear=True), self.assertRaises(ValueError):
                transport.policy()
        with mock.patch.dict(os.environ, {}, clear=True):
            transport.validate_config("127.0.0.1", False, False)
            with self.assertRaises(ValueError):
                transport.validate_config("0.0.0.0", False, False)
        for callback in ("https://video.example/auth/callback", "http://video.example/auth/callback",
                         "https://localhost/auth/callback"):
            with self.subTest(callback=callback), mock.patch.dict(
                    os.environ, {"VIDORA_GOOGLE_REDIRECT_URI": callback}, clear=True), self.assertRaises(ValueError):
                transport.validate_config("127.0.0.1", True, True)
        with mock.patch.dict(os.environ, {"VIDORA_GOOGLE_REDIRECT_URI": "http://localhost:8000/auth/callback"}, clear=True):
            transport.validate_config("localhost", True, False)
        with mock.patch.dict(os.environ, {"VIDORA_PUBLIC_ORIGIN": "https://video.example",
                                         "VIDORA_TRUSTED_PROXIES": "127.0.0.1",
                                         "VIDORA_GOOGLE_REDIRECT_URI": "https://video.example/auth/callback"}, clear=True):
            for challenge in (False, True):
                transport.validate_config("0.0.0.0", True, challenge)
                with self.assertRaises(ValueError):
                    transport.validate_config("0.0.0.0", False, challenge)
            with mock.patch.dict(os.environ, {"VIDORA_GOOGLE_REDIRECT_URI": "https://evil.example/auth/callback"}):
                with self.assertRaises(ValueError):
                    transport.validate_config("0.0.0.0", True, True)


class LoginTransportRoutes(ApiTestCase):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, CHALLENGE_ENV)
        patcher.start()
        self.addCleanup(patcher.stop)
        auth._used_challenges.clear()
        auth._pending_states.clear()

    def raw(self, method, path, body=None, headers=None):
        connection = http.client.HTTPConnection("127.0.0.1", self.httpd.server_port, timeout=10)
        try:
            connection.request(method, path, body=body, headers=headers or {})
            response = connection.getresponse()
            return response.status, response.headers, response.read()
        finally:
            connection.close()

    def login(self, token="token", headers=None):
        return self.raw("POST", "/auth/google", urllib.parse.urlencode({"cf-turnstile-response": token}),
                        headers or {"Origin": self.base_url, "Content-Type": "application/x-www-form-urlencoded"})

    def test_direct_navigation_and_forged_callback_cannot_bypass_challenge(self):
        with mock.patch.object(auth, "exchange_code") as exchange:
            self.assertEqual(self.raw("GET", "/auth/google", headers={"Accept": "application/json"})[0], 403)
            self.assertEqual(self.raw("GET", "/auth/callback?code=code&state=forged",
                                      headers={"Cookie": auth.STATE_COOKIE_NAME + "=forged"})[0], 400)
            self.assertEqual(self.login("")[0], 403)
            exchange.assert_not_called()

    def test_browser_login_entry_points_reach_the_challenge_page_without_starting_oauth(self):
        with mock.patch.object(auth, "new_state") as new_state, mock.patch.object(auth, "verify_turnstile") as verify:
            for path in ("/auth/google", "/static/login.html"):
                with self.subTest(path=path):
                    status, headers, _ = self.raw("GET", path, headers={"Accept": "text/html"})
                    self.assertEqual(status, 302)
                    self.assertEqual(headers["Location"], "/login")
                    self.assertNotIn("Set-Cookie", headers)
                    status, headers, body = self.raw("GET", headers["Location"])
                    self.assertEqual(status, 200)
                    self.assertIn(b'id="loginChallenge"', body)
                    self.assertIn(b'src="/static/login.js"', body)
                    self.assertIn(b'type="submit" disabled', body)
                    self.assertNotIn(b'href="/auth/google"', body)
                    self.assertIn("script-src 'self' https://challenges.cloudflare.com", headers["Content-Security-Policy"])
                    self.assertIn("frame-src https://challenges.cloudflare.com", headers["Content-Security-Policy"])
            status, headers, _ = self.raw("GET", "/auth/google")
            self.assertEqual((status, headers["Location"]), (302, "/login"))
            new_state.assert_not_called()
            verify.assert_not_called()

    def test_verified_challenge_state_and_callback_issue_one_session(self):
        with mock.patch.object(auth.urllib.request, "urlopen", return_value=siteverify()):
            status, headers, _ = self.login()
        self.assertEqual(status, 302)
        self.assertTrue(headers["Location"].startswith("https://accounts.google.com/"))
        state = urllib.parse.parse_qs(urllib.parse.urlsplit(headers["Location"]).query)["state"][0]
        cookie = headers["Set-Cookie"].split(";", 1)[0]
        self.assertIn("HttpOnly", headers["Set-Cookie"])
        with mock.patch.object(auth, "exchange_code", return_value="session-token") as exchange:
            callback = "/auth/callback?code=code&state=" + state
            status, headers, _ = self.raw("GET", callback, headers={"Cookie": cookie})
            self.assertEqual(status, 302)
            self.assertIn("vidora_session=session-token", str(headers))
            self.assertEqual(self.raw("GET", callback, headers={"Cookie": cookie})[0], 400)
            exchange.assert_called_once_with("code", user_agent="", ip_address="127.0.0.1")
        self.assertEqual(self.login()[0], 403)

    def test_config_never_exposes_secret_and_fails_closed(self):
        status, _, body = self.raw("GET", "/api/auth/config")
        self.assertEqual(status, 200)
        self.assertEqual(json.loads(body), {"enabled": True, "site_key": "test-site", "action": "login"})
        self.assertNotIn(b"test-secret", body)
        with mock.patch.dict(os.environ, {"VIDORA_TURNSTILE_SECRET_KEY": ""}):
            self.assertEqual(self.raw("GET", "/api/auth/config")[0], 503)
            self.assertEqual(self.login()[0], 403)

    def test_bad_origins_hosts_and_forwarded_headers_are_rejected_on_all_mutations(self):
        for method in ("POST", "PUT", "DELETE", "PATCH"):
            for headers in ({"Origin": "https://evil.example"}, {"Origin": "null"},
                            {"Sec-Fetch-Site": "cross-site"}, {"X-Forwarded-Proto": "https"},
                            {"Host": "evil.example"}):
                with self.subTest(method=method, headers=headers):
                    self.assertEqual(self.raw(method, "/api/folders", "{}", headers)[0], 403)
        self.assertEqual(self.login(headers={"Content-Type": "application/x-www-form-urlencoded"})[0], 403)
        with mock.patch.dict(os.environ, {"VIDORA_GOOGLE_CLIENT_ID": "", "VIDORA_TURNSTILE_ENABLED": "0"}):
            self.assertEqual(self.raw("POST", "/api/folders", "{}", {"Origin": "https://evil.example"})[0], 403)
            self.assertEqual(self.raw("GET", "/api/session")[0], 200)

    def test_https_proxy_sets_secure_cookies_and_hsts_but_keeps_narrow_local_health_probe(self):
        env = {"VIDORA_PUBLIC_ORIGIN": "https://video.example", "VIDORA_TRUSTED_PROXIES": "127.0.0.1",
               "VIDORA_GOOGLE_REDIRECT_URI": "https://video.example/auth/callback"}
        headers = {"Host": "video.example", "X-Forwarded-Proto": "https", "Origin": "https://video.example",
                   "Content-Type": "application/x-www-form-urlencoded"}
        with mock.patch.dict(os.environ, env):
            self.assertEqual(self.raw("GET", "/api/session")[0], 403)
            self.assertEqual(self.raw("GET", "/healthz")[0], 200)
            self.assertEqual(self.raw("POST", "/healthz")[0], 403)
            self.assertEqual(self.raw("GET", "/healthz?bypass=1")[0], 403)
            with mock.patch.object(auth.urllib.request, "urlopen", return_value=siteverify(hostname="video.example")):
                status, response_headers, _ = self.login(headers=headers)
            self.assertEqual(status, 302)
            self.assertIn("Secure", response_headers["Set-Cookie"])
            self.assertEqual(response_headers["Strict-Transport-Security"], "max-age=31536000")
            state = urllib.parse.parse_qs(urllib.parse.urlsplit(response_headers["Location"]).query)["state"][0]
            callback_headers = {"Host": "video.example", "X-Forwarded-Proto": "https",
                                "Cookie": response_headers["Set-Cookie"].split(";", 1)[0]}
            with mock.patch.object(auth, "exchange_code", return_value="session-token"):
                status, response_headers, _ = self.raw("GET", "/auth/callback?code=code&state=" + state,
                                                       headers=callback_headers)
            self.assertEqual(status, 302)
            for cookie in response_headers.get_all("Set-Cookie"):
                self.assertIn("Secure", cookie)
                self.assertIn("HttpOnly", cookie)
                self.assertIn("SameSite=Lax", cookie)

    def test_https_guest_share_media_ranges_subtitles_and_isolation_survive(self):
        from .test_sharing import seed_video
        video = seed_video()
        self.storage.objects[video["media_key"]] = b"0123456789"
        env = {"VIDORA_PUBLIC_ORIGIN": "https://video.example", "VIDORA_TRUSTED_PROXIES": "127.0.0.1",
               "VIDORA_GOOGLE_REDIRECT_URI": "https://video.example/auth/callback"}
        proxy = {"Host": "video.example", "X-Forwarded-Proto": "https"}
        with mock.patch.dict(os.environ, env):
            created = sharing.create_share(video["id"], "alice@example.com", {"subtitles_enabled": True})
            path = created["path"]
            status, headers, _ = self.raw("POST", path + "open", "{}", dict(
                proxy, Origin="https://video.example", **{"Content-Type": "application/json"}))
            self.assertEqual(status, 200)
            self.assertIn("Secure", headers["Set-Cookie"])
            cookie = headers["Set-Cookie"].split(";", 1)[0]
            guest = dict(proxy, Cookie=cookie)
            status, headers, body = self.raw("GET", path + "media", headers=dict(guest, Range="bytes=2-5"))
            self.assertEqual(status, 206)
            self.assertEqual(body, b"2345")
            self.assertEqual(headers["Content-Range"], "bytes 2-5/10")
            self.assertEqual(headers["Cache-Control"], "no-store")
            self.assertEqual(headers.get_all("X-Content-Type-Options"), ["nosniff"])
            self.assertNotIn("cloudflare", headers["Content-Security-Policy"])
            self.assertEqual(self.raw("GET", path + "captions/bilingual.vtt", headers=guest)[0], 200)
            self.assertEqual(self.raw("GET", "/api/videos", headers=guest)[0], 401)
            self.assertEqual(self.raw("POST", path + "open", "{}", dict(proxy, Origin="https://evil.example"))[0], 403)

    def test_optional_turnstile_preserves_local_and_public_oauth_session_security(self):
        no_keys = {"VIDORA_TURNSTILE_ENABLED": "", "VIDORA_TURNSTILE_SITE_KEY": "",
                   "VIDORA_TURNSTILE_SECRET_KEY": ""}
        public_env = {"VIDORA_PUBLIC_ORIGIN": "https://video.example",
                      "VIDORA_TRUSTED_PROXIES": "127.0.0.1/32",
                      "VIDORA_GOOGLE_REDIRECT_URI": "https://video.example/auth/callback"}
        proxy = {"Host": "video.example", "X-Forwarded-Proto": "https"}
        cases = [("local-no-keys", no_keys, {}),
                 ("public-no-keys", dict(no_keys, **public_env), proxy),
                 ("public-explicitly-disabled", dict(public_env, VIDORA_TURNSTILE_ENABLED="0"), proxy)]
        for name, env, request_headers in cases:
            with self.subTest(mode=name), mock.patch.dict(os.environ, env), mock.patch.object(
                    auth, "verify_turnstile") as verify, mock.patch.object(auth.urllib.request, "urlopen") as remote:
                login_limits._buckets.clear()
                status, _, body = self.raw("GET", "/api/auth/config", headers=request_headers)
                self.assertEqual(status, 200)
                self.assertEqual(json.loads(body), {"enabled": False, "site_key": "", "action": "login"})
                self.assertNotIn(b"test-secret", body)
                self.assertEqual(self.raw("GET", "/api/videos", headers=request_headers)[0], 401)
                status, headers, body = self.raw("GET", "/auth/google", headers=dict(
                    request_headers, Accept="application/json"))
                self.assertEqual(status, 200)
                authorization_url = json.loads(body)["authorization_url"]
                self.assertTrue(authorization_url.startswith("https://accounts.google.com/"))
                state = urllib.parse.parse_qs(urllib.parse.urlsplit(authorization_url).query)["state"][0]
                cookie = headers["Set-Cookie"].split(";", 1)[0]
                self.assertIn("HttpOnly", headers["Set-Cookie"])
                self.assertIn("SameSite=Lax", headers["Set-Cookie"])
                self.assertEqual("; Secure" in headers["Set-Cookie"], bool(request_headers))
                callback = "/auth/callback?code=code&state=" + state
                token = auth.create_session("alice@example.com", "synthetic-subject")
                with mock.patch.object(auth, "exchange_code", return_value=token) as exchange:
                    self.assertEqual(self.raw("GET", callback, headers=request_headers)[0], 400)
                    self.assertEqual(self.raw("GET", "/auth/callback?code=code&state=forged", headers=dict(
                        request_headers, Cookie=auth.STATE_COOKIE_NAME + "=forged"))[0], 400)
                    exchange.assert_not_called()
                    callback_headers = dict(request_headers, Cookie=cookie)
                    status, headers, _ = self.raw("GET", callback, headers=callback_headers)
                    self.assertEqual(status, 302)
                    for response_cookie in headers.get_all("Set-Cookie"):
                        self.assertIn("HttpOnly", response_cookie)
                        self.assertIn("SameSite=Lax", response_cookie)
                        self.assertEqual("; Secure" in response_cookie, bool(request_headers))
                    if request_headers:
                        self.assertEqual(headers["Strict-Transport-Security"], "max-age=31536000")
                    self.assertEqual(self.raw("GET", "/api/videos", headers=dict(
                        request_headers, Cookie=auth.COOKIE_NAME + "=" + token))[0], 200)
                    self.assertEqual(self.raw("GET", callback, headers=callback_headers)[0], 400)
                    exchange.assert_called_once_with("code", user_agent="", ip_address="127.0.0.1")
                verify.assert_not_called()
                remote.assert_not_called()

    def test_local_oauth_can_explicitly_disable_turnstile_but_retains_state_validation(self):
        with mock.patch.dict(os.environ, {"VIDORA_TURNSTILE_ENABLED": "0"}):
            status, headers, _ = self.raw("GET", "/auth/google")
            self.assertEqual(status, 302)
            self.assertNotIn("Secure", headers["Set-Cookie"])
            state = urllib.parse.parse_qs(urllib.parse.urlsplit(headers["Location"]).query)["state"][0]
            with mock.patch.object(auth, "exchange_code") as exchange:
                self.assertEqual(self.raw("GET", "/auth/callback?code=code&state=" + state)[0], 400)
                exchange.assert_not_called()

    def test_login_csp_allows_only_the_required_challenge_provider(self):
        status, headers, _ = self.raw("GET", "/login")
        self.assertEqual(status, 200)
        self.assertIn("https://challenges.cloudflare.com", headers["Content-Security-Policy"])
        self.assertIn("frame-ancestors 'none'", headers["Content-Security-Policy"])
        self.assertNotIn("unsafe-inline", headers["Content-Security-Policy"])
        self.assertEqual(headers["Referrer-Policy"], "no-referrer")
        self.assertIsNone(headers.get("Strict-Transport-Security"))
