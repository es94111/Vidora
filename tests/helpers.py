import io
import json
import os
import shutil
import tempfile
import threading
import unittest
import urllib.error
import urllib.request
from http.server import ThreadingHTTPServer
from pathlib import Path
from unittest import mock

from vidora import login_limits, rate_limits, server, store, uploads


class FakeStorage:
    """In-memory storage that consumes its source file, like the real backends."""

    def __init__(self):
        self.objects = {}
        self.deleted = []
        self.fail_save = False

    def save(self, key, source_path, content_type):
        if self.fail_save:
            raise OSError("save failed")
        source = Path(source_path)
        self.objects[key] = source.read_bytes()
        source.unlink()
        return key

    def size(self, key):
        return len(self.objects[key])

    def download_to(self, key, destination):
        Path(destination).write_bytes(self.objects[key])

    def open_range(self, key, start, end, size=None):
        payload = self.objects[key]
        size = len(payload) if size is None else size
        last = size - 1 if end is None else end
        return io.BytesIO(payload[start:last + 1]), size

    def delete(self, key):
        self.deleted.append(key)
        self.objects.pop(key, None)


class StoreTestCase(unittest.TestCase):
    """Runs each test against a fresh SQLite database in a temporary directory."""

    def setUp(self):
        key = mock.patch.dict(os.environ, {"VIDORA_DATABASE_KEY": "17" * 32})
        key.start()
        self.addCleanup(key.stop)
        self.data_dir = Path(tempfile.mkdtemp(prefix="vidora-test-")).resolve()
        self.addCleanup(shutil.rmtree, self.data_dir, ignore_errors=True)
        patcher = mock.patch.multiple(
            store,
            DATA_DIR=self.data_dir,
            DB_PATH=self.data_dir / "vidora.sqlite3",
        )
        patcher.start()
        self.addCleanup(patcher.stop)
        store.initialize()

    def make_source(self, content=b"video-bytes", name="source.mp4"):
        path = self.data_dir / name
        path.write_bytes(content)
        return path


def quiet(*args, **kwargs):
    return None


class ApiTestCase(StoreTestCase):
    """Runs each test against a fresh database and a loopback HTTP handler."""

    def setUp(self):
        super().setUp()
        login_limits._buckets.clear()
        self.addCleanup(login_limits._buckets.clear)
        rate_limits.reset()
        self.addCleanup(rate_limits.reset)
        uploads.reset()
        self.addCleanup(uploads.reset)
        self.storage = FakeStorage()
        patcher = mock.patch.object(server, "storage_instance", self.storage)
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(server, "job_service_instance", None)
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(server.ai, "has_api_key", return_value=True)
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(server.ai, "has_transcription_key", return_value=True)
        patcher.start()
        self.addCleanup(patcher.stop)
        # Title translation is optional; individual tests opt in with their own reply.
        patcher = mock.patch.object(server.ai, "translate_title", return_value="")
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(server.VidoraHandler, "log_message", quiet)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.httpd = ThreadingHTTPServer(("127.0.0.1", 0), server.VidoraHandler)
        self.thread = threading.Thread(
            target=self.httpd.serve_forever, kwargs={"poll_interval": 0.02}, daemon=True,
        )
        self.thread.start()
        self.addCleanup(self.shutdown)
        self.base_url = f"http://127.0.0.1:{self.httpd.server_address[1]}"

    def shutdown(self):
        service = server.job_service_instance
        if service is not None:
            service.stop()
        self.httpd.shutdown()
        self.httpd.server_close()
        self.thread.join(timeout=5)

    def get_bytes(self, path):
        request = urllib.request.Request(self.base_url + path, method="GET")
        try:
            with urllib.request.urlopen(request, timeout=10) as response:
                return response.status, response.headers.get("Content-Type", ""), response.read()
        except urllib.error.HTTPError as error:
            return error.code, error.headers.get("Content-Type", ""), error.read()

    def get_text(self, path):
        request = urllib.request.Request(self.base_url + path, method="GET")
        try:
            with urllib.request.urlopen(request, timeout=10) as response:
                return response.status, response.headers.get("Content-Type", ""), response.read().decode("utf-8")
        except urllib.error.HTTPError as error:
            return error.code, error.headers.get("Content-Type", ""), error.read().decode("utf-8", "replace")

    def request(self, method, path, payload=None):
        data = None if payload is None else json.dumps(payload).encode("utf-8")
        request = urllib.request.Request(
            self.base_url + path, data=data, method=method,
            headers={"Content-Type": "application/json"},
        )
        try:
            with urllib.request.urlopen(request, timeout=10) as response:
                body = response.read()
                return response.status, json.loads(body) if body else {}
        except urllib.error.HTTPError as error:
            body = error.read()
            try:
                return error.code, json.loads(body) if body else {}
            except ValueError:
                return error.code, {"raw": body.decode("utf-8", "replace")}

    def request_bytes(self, method, path, data, content_type="application/octet-stream"):
        request = urllib.request.Request(
            self.base_url + path, data=data, method=method,
            headers={"Content-Type": content_type},
        )
        try:
            with urllib.request.urlopen(request, timeout=10) as response:
                body = response.read()
                return response.status, json.loads(body) if body else {}
        except urllib.error.HTTPError as error:
            body = error.read()
            try:
                return error.code, json.loads(body) if body else {}
            except ValueError:
                return error.code, {"raw": body.decode("utf-8", "replace")}
