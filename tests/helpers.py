import shutil
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from vidora import store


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
        raise NotImplementedError

    def delete(self, key):
        self.deleted.append(key)
        self.objects.pop(key, None)


class StoreTestCase(unittest.TestCase):
    """Runs each test against a fresh SQLite database in a temporary directory."""

    def setUp(self):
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
