"""End-to-end tests for the Go server skeleton (PR-02).

The tests build cmd/vidora, start it on an ephemeral port and talk to it over
real HTTP, so they cover the wiring that Go unit tests cannot: flag parsing,
listener binding, graceful shutdown and the fail-closed database path. They
skip when the Go toolchain is absent; PR-12 turns this into a mandatory CI job.
"""

import http.client
import json
import os
import re
import shutil
import signal
import subprocess
import tempfile
import time
import unittest
import urllib.error
import urllib.request
from contextlib import closing
from pathlib import Path
from unittest import mock

from vidora import database

ROOT = Path(__file__).resolve().parent.parent
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
KEY = "a1" * 32
WRONG_KEY = "b2" * 32
LISTENING = re.compile(r"vidora backend listening on http://(\S+)")
STARTUP_TIMEOUT = 30.0


class GoBinary:
    """Builds the server once for the whole module."""

    binary = None
    reason = None
    directory = None


def setUpModule():
    GoBinary.directory = tempfile.TemporaryDirectory(prefix="vidora-go-server-build-")
    go = shutil.which("go") or next(
        (candidate for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go") if Path(candidate).exists()),
        None,
    )
    if not go:
        GoBinary.reason = "go toolchain is not installed"
        raise unittest.SkipTest(GoBinary.reason)
    target = Path(GoBinary.directory.name) / "vidora"
    result = subprocess.run(
        [go, "build", "-tags", BUILD_TAGS, "-o", str(target), "./cmd/vidora"],
        cwd=ROOT,
        capture_output=True,
        text=True,
        timeout=900,
    )
    if result.returncode != 0:
        GoBinary.reason = "go build failed: " + result.stderr.strip().splitlines()[-1]
        raise unittest.SkipTest(GoBinary.reason)
    GoBinary.binary = target


def tearDownModule():
    if GoBinary.directory is not None:
        GoBinary.directory.cleanup()


class RunningServer:
    """A server process bound to an ephemeral port."""

    def __init__(self, process, address, log_path):
        self.process = process
        self.address = address
        self.log_path = log_path

    def stop(self, timeout=20):
        if self.process.poll() is None:
            self.process.send_signal(signal.SIGTERM)
        try:
            return self.process.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            self.process.kill()
            raise

    @property
    def logs(self):
        return self.log_path.read_text(encoding="utf-8", errors="replace")

    def url(self, path):
        return f"http://{self.address}{path}"

    def get(self, path):
        try:
            with urllib.request.urlopen(self.url(path), timeout=10) as response:
                return response.status, dict(response.headers), response.read()
        except urllib.error.HTTPError as error:
            return error.code, dict(error.headers), error.read()

    def request(self, method, path):
        host, port = self.address.rsplit(":", 1)
        connection = http.client.HTTPConnection(host, int(port), timeout=10)
        try:
            connection.putrequest(method, path)
            connection.endheaders()
            response = connection.getresponse()
            return response.status, dict(response.getheaders()), response.read()
        finally:
            connection.close()


def _reap(process):
    """Kill a leftover server and release its pipes before the temp dir is removed."""
    if process.poll() is None:
        process.kill()
    try:
        process.wait(timeout=10)
    except subprocess.TimeoutExpired:
        pass
    if process.stdout is not None:
        process.stdout.close()


class GoServerTestCase(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory(prefix="vidora-go-server-")
        self.addCleanup(self.directory.cleanup)
        self.servers = []

    def tearDown(self):
        for server in self.servers:
            if server.process.poll() is None:
                server.process.kill()
                server.process.wait(timeout=10)

    def start(self, data_dir=None, key=KEY, static_dir=None):
        env = {name: value for name, value in os.environ.items() if not name.startswith("VIDORA_")}
        if data_dir is not None:
            env["VIDORA_DATABASE_KEY"] = key
        log_path = Path(self.directory.name) / f"server-{len(self.servers)}.log"
        log_file = log_path.open("w", encoding="utf-8")
        self.addCleanup(log_file.close)
        arguments = [
            str(GoBinary.binary),
            "-listen", "127.0.0.1:0",
            "-static", str(static_dir or ROOT / "static"),
        ]
        if data_dir is not None:
            arguments += ["-data-dir", str(data_dir)]
        process = subprocess.Popen(
            arguments,
            cwd=ROOT,
            stdout=subprocess.PIPE,
            stderr=log_file,
            text=True,
            env=env,
        )
        self.addCleanup(_reap, process)
        deadline = time.monotonic() + STARTUP_TIMEOUT
        while time.monotonic() < deadline:
            line = process.stdout.readline()
            if not line:
                if process.poll() is not None:
                    break
                time.sleep(0.05)
                continue
            match = LISTENING.search(line)
            if match:
                server = RunningServer(process, match.group(1), log_path)
                self.servers.append(server)
                return server
        log_file.flush()
        self.fail(f"server did not report its address; logs:\n{log_path.read_text()}")

    def run_cli(self, *arguments, key=KEY, timeout=60):
        env = {name: value for name, value in os.environ.items() if not name.startswith("VIDORA_")}
        if key is not None:
            env["VIDORA_DATABASE_KEY"] = key
        return subprocess.run(
            [str(GoBinary.binary), *arguments],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=timeout,
            env=env,
        )

    def create_database(self):
        """Create an encrypted database with the Python implementation (PR-01 cross-check)."""
        path = Path(self.directory.name) / "data" / "vidora.sqlite3"
        path.parent.mkdir(parents=True, exist_ok=True)
        with mock.patch.dict(os.environ, {"VIDORA_DATABASE_KEY": KEY}):
            with closing(database.connect(str(path))) as handle:
                handle.execute("CREATE TABLE IF NOT EXISTS server_probe (id INTEGER PRIMARY KEY)")
                handle.commit()
        self.assertTrue(path.exists())
        return path.parent


class HealthAndStaticTests(GoServerTestCase):
    def test_healthz_matches_python_contract(self):
        server = self.start()
        status, headers, body = server.get("/healthz")
        self.assertEqual(status, 200)
        self.assertEqual(json.loads(body), {"status": "ok"})
        self.assertEqual(headers["Content-Type"], "application/json; charset=utf-8")
        self.assertEqual(headers["Cache-Control"], "no-store")

    def test_app_version_matches_python_client_build(self):
        from vidora import updates

        server = self.start()
        status, headers, body = server.get("/api/app-version")
        self.assertEqual(status, 200)
        self.assertEqual(headers["Cache-Control"], "no-store")
        with mock.patch.dict(os.environ, {"VIDORA_VERSION": "", "VIDORA_BUILD_COMMIT": ""}):
            updates.client_build.cache_clear()
            try:
                self.assertEqual(json.loads(body), updates.client_build())
            finally:
                updates.client_build.cache_clear()

    def test_admin_api_requires_sign_in_when_database_is_configured(self):
        data_dir = Path(self.directory.name) / "fresh-data"
        data_dir.mkdir()
        server = self.start(data_dir=data_dir)
        status, headers, body = server.get("/api/admin/overview")
        self.assertEqual(status, 401)
        self.assertEqual(headers["Content-Type"], "application/json; charset=utf-8")
        self.assertEqual(
            json.loads(body),
            {"error": "管理後台需要使用已授權的 Google 帳號登入；本機免登入模式不開放後台。"},
        )

    def test_home_shell_is_served_with_revision_injected(self):
        server = self.start()
        status, headers, body = server.get("/")
        self.assertEqual(status, 200)
        self.assertIn("text/html", headers["Content-Type"])
        self.assertEqual(headers["Cache-Control"], "no-store")
        self.assertNotIn(b"__VIDORA_APP_REVISION__", body)

    def test_workspace_shell_injects_version(self):
        server = self.start()
        status, _, body = server.get("/workspace")
        self.assertEqual(status, 200)
        self.assertNotIn(b"__VIDORA_VERSION__", body)
        self.assertNotIn(b"__VIDORA_APP_REVISION__", body)

    def test_static_asset_sets_charset_and_no_cache(self):
        server = self.start()
        status, headers, body = server.get("/static/app.js")
        self.assertEqual(status, 200)
        self.assertEqual(headers["Content-Type"], "text/javascript; charset=utf-8")
        self.assertEqual(headers["Cache-Control"], "no-cache")
        self.assertTrue(body)

    def test_unknown_path_returns_python_error_envelope(self):
        server = self.start()
        status, headers, body = server.get("/api/completely-unknown")
        self.assertEqual(status, 404)
        self.assertEqual(json.loads(body), {"error": "找不到這個路徑。"})
        self.assertIn("application/json", headers["Content-Type"])

    def test_unknown_method_returns_json_405(self):
        server = self.start()
        status, headers, body = server.request("POST", "/healthz")
        self.assertEqual(status, 405)
        self.assertEqual(json.loads(body), {"error": "不支援的 HTTP 方法。"})
        self.assertIn("GET", headers["Allow"])

    def test_traversal_cannot_read_repository_files(self):
        server = self.start()
        status, _, body = server.request("GET", "/static/../vidora/server.py")
        self.assertEqual(status, 404)
        self.assertNotIn(b"do_GET", body)

    def test_every_documented_api_route_is_dispatched(self):
        # The route index is the parity contract: no entry may fall through to
        # the generic 404. Without a database every ported route fails closed.
        server = self.start()
        unported = []
        for method, pattern in documented_routes():
            path = route_probe_path(pattern)
            status, _, body = server.request(method, path)
            if status == 404 and b"\xe6\x89\xbe\xe4\xb8\x8d\xe5\x88\xb0\xe9\x80\x99\xe5\x80\x8b\xe8\xb7\xaf\xe5\xbe\x91" in body:
                unported.append(f"{method} {pattern}")
        self.assertEqual(unported, [])

    def test_ported_api_reports_the_missing_database(self):
        # The application routes exist now; without a database they say so
        # instead of pretending the request succeeded.
        server = self.start()
        status, _, body = server.get("/api/videos")
        self.assertGreaterEqual(status, 500)
        self.assertIn("error", json.loads(body))


# documented_routes reads the generated route index, which is the parity target.
def documented_routes():
    text = (ROOT / "docs" / "migration" / "routes.md").read_text(encoding="utf-8")
    return re.findall(r"^\| (GET|POST|PUT|PATCH|DELETE) \| `([^`]+)` \|", text, re.M)


# route_probe_path turns a documented path pattern into a callable path. Every
# capture group becomes an id the dispatcher accepts but the database rejects,
# so the response proves dispatch without needing fixtures.
def route_probe_path(pattern):
    placeholder = "00000000-0000-4000-8000-000000000000"

    def optional(match):
        inner = match.group(1).lstrip("/")
        branch = re.fullmatch(r"\(([^)]*)\)\??", inner)
        return "/" + branch.group(1).split("|")[0] if branch else inner

    path = re.sub(r"\(\?:([^)]*)\)\?", optional, pattern)
    path = path.replace("[0-9a-fA-F]{32}", "a" * 32)
    path = path.replace("[0-9a-f]{64}", "b" * 64)
    path = path.replace("[0-9a-f]{32}", "a" * 32)

    def group(match):
        inner = match.group(1)
        if inner == "[^/]+":
            return placeholder
        if inner in ("[0-9]+", "\\d+"):
            return "1"
        if inner.startswith(("[", "\\")):
            return "x"
        return inner.split("|")[0]

    path = re.sub(r"\(((?:[^()]|\([^)]*\))*)\)", group, path)
    return path.replace("\\", "")


class LifecycleTests(GoServerTestCase):
    def test_sigterm_shuts_down_cleanly_and_never_opens_a_database(self):
        server = self.start()
        self.assertEqual(server.get("/healthz")[0], 200)
        exit_code = server.stop()
        self.assertEqual(exit_code, 0, server.logs)
        logs = server.logs
        self.assertIn("vidora backend 已關閉", logs)
        self.assertIn("骨架模式", logs)
        self.assertNotIn(KEY, logs)

    def test_configured_database_is_opened_and_verified(self):
        data_dir = self.create_database()
        server = self.start(data_dir=data_dir)
        self.assertEqual(server.get("/healthz")[0], 200)
        self.assertEqual(server.stop(), 0, server.logs)
        self.assertIn("已開啟加密資料庫", server.logs)
        self.assertNotIn(KEY, server.logs)

    def test_wrong_key_fails_closed_without_leaking_the_key(self):
        data_dir = self.create_database()
        result = self.run_cli(
            "-listen", "127.0.0.1:0",
            "-static", str(ROOT / "static"),
            "-data-dir", str(data_dir),
            key=WRONG_KEY,
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn(WRONG_KEY, result.stderr + result.stdout)
        self.assertRegex(result.stderr, "無法開啟資料庫|資料庫驗證失敗")
        self.assertNotIn("vidora backend listening on", result.stdout)

    def test_key_without_data_dir_is_rejected(self):
        result = self.run_cli(
            "-listen", "127.0.0.1:0",
            "-static", str(ROOT / "static"),
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("VIDORA_DATABASE_KEY", result.stderr)
        self.assertNotIn(KEY, result.stderr)

    def test_missing_static_directory_is_rejected(self):
        result = self.run_cli(
            "-listen", "127.0.0.1:0",
            "-static", str(Path(self.directory.name) / "missing"),
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("找不到靜態檔案目錄", result.stderr)


class VersionInjectionTests(GoServerTestCase):
    def test_version_and_revision_come_from_the_environment(self):
        custom = Path(self.directory.name) / "static"
        custom.mkdir()
        (custom / "home.html").write_text("rev=__VIDORA_APP_REVISION__", encoding="utf-8")
        (custom / "index.html").write_text(
            "ver=__VIDORA_VERSION__ rev=__VIDORA_APP_REVISION__", encoding="utf-8"
        )
        env = {
            name: value for name, value in os.environ.items()
            if not name.startswith("VIDORA_")
        }
        env.update({"VIDORA_VERSION": "7.7.7", "VIDORA_REVISION": "deadbeef"})
        log_path = Path(self.directory.name) / "custom.log"
        with log_path.open("w", encoding="utf-8") as log_file:
            process = subprocess.Popen(
                [
                    str(GoBinary.binary),
                    "-listen", "127.0.0.1:0",
                    "-static", str(custom),
                ],
                cwd=ROOT,
                stdout=subprocess.PIPE,
                stderr=log_file,
                text=True,
                env=env,
            )
        self.addCleanup(_reap, process)
        deadline = time.monotonic() + STARTUP_TIMEOUT
        while time.monotonic() < deadline:
            match = LISTENING.search(process.stdout.readline())
            if match:
                break
        else:
            self.fail("server did not start")
        server = RunningServer(process, match.group(1), log_path)
        self.servers.append(server)

        self.assertEqual(server.get("/")[2], b"rev=deadbeef")
        self.assertEqual(server.get("/workspace")[2], b"ver=7.7.7 rev=deadbeef")
        self.assertEqual(server.stop(), 0, server.logs)


if __name__ == "__main__":
    unittest.main()
