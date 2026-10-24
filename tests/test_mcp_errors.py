import asyncio
from vidora import database
from vidora.database import sqlite3
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from vidora import store
from vidora.mcp_errors import MCPDataError, _readonly_connection, get_error, search_errors

try:
    from mcp import Client
    from vidora.mcp_server import mcp
except ModuleNotFoundError:
    Client = None
    mcp = None


class MCPErrorLookupTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.db_path = Path(self.directory.name) / "vidora.sqlite3"
        with database.connect(self.db_path) as db:
            db.execute(
                """CREATE TABLE service_errors (
                    id TEXT PRIMARY KEY, owner TEXT NOT NULL DEFAULT '', source TEXT NOT NULL,
                    operation TEXT NOT NULL DEFAULT '', service_id TEXT NOT NULL DEFAULT '',
                    job_id TEXT NOT NULL DEFAULT '', video_id TEXT NOT NULL DEFAULT '',
                    message TEXT NOT NULL, resolved INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL
                )"""
            )
            db.executemany(
                """INSERT INTO service_errors
                   (id, owner, source, operation, service_id, job_id, video_id, message, resolved, created_at)
                   VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)""",
                [
                    ("error-1", "private@example.com", "ai", "translate", "svc-1", "job-1", "video-1",
                     "provider failed sk-proj-AbCd1234efgh https://example.test/?token=hidden-value", 0,
                     "2026-01-01T10:00:00+00:00"),
                    ("error-2", "other@example.com", "job", "import", "", "job-2", "video-2",
                     "literal 100% failure", 1, "2026-01-02T10:00:00+00:00"),
                    ("error-3", "third@example.com", "ai", "ask", "svc-3", "job-3", "video-3",
                     "underscore_failure", 0, "2026-01-03T10:00:00+00:00"),
                ],
            )

    def tearDown(self):
        self.directory.cleanup()

    def test_search_returns_newest_redacted_records_without_owner(self):
        result = search_errors(db_path=self.db_path, limit=2)
        self.assertEqual([item["id"] for item in result["items"]], ["error-3", "error-2"])
        self.assertEqual((result["returned_count"], result["limit"], result["has_more"]), (2, 2, True))
        self.assertNotIn("owner", result["items"][0])
        secret = search_errors(db_path=self.db_path, query="provider", limit=1)["items"][0]["message"]
        self.assertNotIn("sk-proj-AbCd1234efgh", secret)
        self.assertNotIn("hidden-value", secret)

    def test_search_filters_and_treats_like_wildcards_literally(self):
        result = search_errors(db_path=self.db_path, query="100%", source="job", resolved=True)
        self.assertEqual([item["id"] for item in result["items"]], ["error-2"])
        self.assertEqual(search_errors(db_path=self.db_path, query="100_", source="job")["returned_count"], 0)
        self.assertEqual(search_errors(db_path=self.db_path, query="underscore_failure")["returned_count"], 1)

    def test_get_error_uses_exact_id_and_returns_null_when_missing(self):
        result = get_error("error-1", db_path=self.db_path)
        self.assertEqual(result["error"]["id"], "error-1")
        self.assertNotIn("owner", result["error"])
        self.assertIsNone(get_error("missing", db_path=self.db_path)["error"])

    def test_search_validates_inputs(self):
        for kwargs in (
            {"query": "q" * 201},
            {"source": "s" * 101},
            {"resolved": "false"},
            {"limit": True},
            {"limit": 101},
        ):
            with self.subTest(kwargs=kwargs), self.assertRaises(ValueError):
                search_errors(db_path=self.db_path, **kwargs)

    def test_database_connection_is_read_only(self):
        with self.assertRaises(sqlite3.OperationalError):
            with _readonly_connection(self.db_path) as db:
                db.execute("DELETE FROM service_errors")

    def test_missing_database_and_table_are_reported_without_creating_files(self):
        missing = Path(self.directory.name) / "missing.sqlite3"
        with self.assertRaises(MCPDataError):
            search_errors(db_path=missing)
        self.assertFalse(missing.exists())

        empty = Path(self.directory.name) / "empty.sqlite3"
        with database.connect(empty) as db:
            db.execute("CREATE TABLE unrelated(value TEXT)")
        with self.assertRaises(MCPDataError):
            search_errors(db_path=empty)

    @unittest.skipIf(Client is None, "install requirements-mcp.txt to test MCP protocol tools")
    def test_mcp_client_exposes_only_read_only_error_tools(self):
        async def exercise():
            with patch("vidora.mcp_errors.store.DB_PATH", self.db_path):
                async with Client(mcp) as client:
                    tools = (await client.list_tools()).tools
                    self.assertEqual({tool.name for tool in tools}, {"search_errors", "get_error"})
                    result = await client.call_tool("search_errors", {"query": "provider", "limit": 1})
                    self.assertFalse(result.is_error)
                    self.assertEqual(result.structured_content["items"][0]["id"], "error-1")
                    self.assertNotIn("owner", result.structured_content["items"][0])

        asyncio.run(exercise())


if __name__ == "__main__":
    unittest.main()
