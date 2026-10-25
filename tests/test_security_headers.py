"""Security header contract for every response the app serves."""
import unittest

import urllib.error
import urllib.request

from tests.helpers import ApiTestCase


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, request, file_pointer, code, message, headers, new_url):
        return None


class SecurityHeaderTests(ApiTestCase):
    def headers_for(self, path):
        request = urllib.request.Request(self.base_url + path, method="GET")
        opener = urllib.request.build_opener(NoRedirect)
        try:
            with opener.open(request, timeout=10) as response:
                return response.status, response.headers
        except urllib.error.HTTPError as error:
            return error.code, error.headers

    def test_application_responses_carry_defence_in_depth_headers(self):
        status, headers = self.headers_for("/healthz")
        self.assertEqual(status, 200)
        self.assertEqual(headers["X-Content-Type-Options"], "nosniff")
        self.assertEqual(headers["X-Frame-Options"], "DENY")
        self.assertEqual(headers["Cross-Origin-Opener-Policy"], "same-origin")
        self.assertEqual(headers["Cross-Origin-Resource-Policy"], "same-origin")
        self.assertEqual(headers["X-Permitted-Cross-Domain-Policies"], "none")
        policy = headers["Permissions-Policy"]
        for feature in ("camera=()", "microphone=()", "geolocation=()", "payment=()", "usb=()"):
            self.assertIn(feature, policy)
        csp = headers["Content-Security-Policy"]
        for directive in (
            "default-src 'self'", "script-src 'self'", "style-src 'self' 'unsafe-inline'",
            "img-src 'self' data: blob:", "media-src 'self' blob:", "connect-src 'self'",
            "frame-ancestors 'none'", "base-uri 'self'", "object-src 'none'", "form-action 'self'",
        ):
            self.assertIn(directive, csp)

    def test_login_page_keeps_its_turnstile_only_policy(self):
        status, headers = self.headers_for("/login")
        self.assertEqual(status, 302)
        csp = headers["Content-Security-Policy"]
        self.assertIn("https://challenges.cloudflare.com", csp)
        self.assertNotIn("unsafe-inline", csp)
        self.assertIn("frame-ancestors 'none'", csp)

    def test_guest_share_routes_keep_their_own_policy(self):
        status, headers = self.headers_for("/s/not-a-real-token")
        self.assertIn(status, {404, 410})
        self.assertEqual(headers["Cross-Origin-Resource-Policy"], "same-origin")
        self.assertIn("default-src 'none'", headers["Content-Security-Policy"])


if __name__ == "__main__":
    unittest.main()
