"""HTTP method allow-listing and internal-error redaction."""
import http.client
import unittest

from unittest import mock

from vidora import server
from tests.helpers import ApiTestCase
from tests.test_admin import ADMIN, OWNER, AdminApiTestCase


class HttpMethodTests(ApiTestCase):
    def connection(self):
        connection = http.client.HTTPConnection("127.0.0.1", self.httpd.server_address[1], timeout=10)
        self.addCleanup(connection.close)
        return connection

    def test_methods_outside_the_allow_list_get_405_and_allow(self):
        for method in ("TRACE", "TRACK", "OPTIONS", "PATCH", "CONNECT", "BREW"):
            with self.subTest(method=method):
                connection = self.connection()
                connection.request(method, "/healthz")
                response = connection.getresponse()
                response.read()
                self.assertEqual(response.status, 405)
                self.assertEqual(response.getheader("Allow"), "DELETE, GET, HEAD, POST, PUT")

    def test_head_returns_headers_without_a_body_and_keeps_the_connection_usable(self):
        connection = self.connection()
        connection.request("HEAD", "/healthz")
        response = connection.getresponse()
        self.assertEqual(response.status, 200)
        self.assertGreater(int(response.getheader("Content-Length")), 0)
        self.assertEqual(response.read(), b"")
        connection.request("GET", "/healthz")
        follow_up = connection.getresponse()
        self.assertEqual(follow_up.status, 200)
        self.assertIn(b'"status"', follow_up.read())


class ErrorRedactionTests(AdminApiTestCase):
    SECRET = "SECRET internal path /tmp/vidora-private"

    def test_non_admin_users_receive_a_reference_not_the_exception_text(self):
        with mock.patch.object(server.store, "list_folders", side_effect=RuntimeError(self.SECRET)):
            status, body = self.api("GET", "/api/folders", email=OWNER)
        self.assertEqual(status, 500)
        self.assertNotIn("SECRET", body["error"])
        self.assertTrue(body["error_id"])
        rows = self.db_rows("SELECT message FROM service_errors WHERE id = ?", (body["error_id"],))
        self.assertEqual(len(rows), 1)
        self.assertIn(self.SECRET, rows[0]["message"])

    def test_full_administrators_still_see_the_exception_text(self):
        with mock.patch.object(server.store, "list_folders", side_effect=RuntimeError(self.SECRET)):
            status, body = self.api("GET", "/api/folders", email=ADMIN)
        self.assertEqual(status, 500)
        self.assertIn(self.SECRET, body["error"])
        self.assertTrue(body["error_id"])


if __name__ == "__main__":
    unittest.main()
