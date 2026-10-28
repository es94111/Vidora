import os
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from cryptography.hazmat.primitives.ciphers import Cipher, algorithms, modes

from vidora import archive_crypto


class ArchiveFramesTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(dir=Path.cwd())
        self.addCleanup(self.temp.cleanup)
        self.path = Path(self.temp.name) / "archive.vdb"
        key = mock.patch.dict(os.environ, {"VIDORA_DATABASE_KEY": "17" * 32})
        key.start()
        self.addCleanup(key.stop)

    def write(self, data):
        with archive_crypto.encrypted_writer(self.path) as writer:
            for offset in range(0, len(data), 17):
                self.assertEqual(writer.write(data[offset:offset + 17]), len(data[offset:offset + 17]))
                self.assertLess(len(writer.buffer), archive_crypto.CHUNK)

    def test_multiple_frames_and_empty_archive_roundtrip(self):
        with mock.patch.object(archive_crypto, "CHUNK", 64):
            for data in (b"", bytes(range(256)) * 4):
                self.write(data)
                with archive_crypto.decrypted_reader(self.path, 10000) as reader:
                    self.assertEqual(reader.read(7) + reader.read(), data)
                self.assertEqual(self.path.stat().st_mode & 0o777, 0o600)
                self.path.unlink()

    def test_legacy_v2_archive_remains_readable(self):
        header = archive_crypto.LEGACY_MAGIC + os.urandom(16) + os.urandom(12)
        cipher = Cipher(algorithms.AES(archive_crypto._key(header[8:24])), modes.GCM(header[24:])).encryptor()
        cipher.authenticate_additional_data(header)
        data = b"legacy encrypted archive" * 100
        content = cipher.update(data) + cipher.finalize()
        self.path.write_bytes(header + content + cipher.tag)
        with archive_crypto.decrypted_reader(self.path, 10000) as reader:
            self.assertEqual(reader.read(), data)

    def test_frame_authentication_rejects_reordering_truncation_and_appending_before_yield(self):
        with mock.patch.object(archive_crypto, "CHUNK", 64):
            self.write(bytes(range(256)))
            content = self.path.read_bytes()
            start, frame = archive_crypto.HEADER_SIZE, 64 + 4 + 16
            first, second = content[start:start + frame], content[start + frame:start + 2 * frame]
            corruptions = (
                content[:start] + second + first + content[start + 2 * frame:],
                content[:-20], content[:-1], content + b"extra",
                content[:start + 5] + bytes([content[start + 5] ^ 1]) + content[start + 6:],
                content[:start] + (65).to_bytes(4, "big") + content[start + 4:],
                content[:start] + first + first + content[start + 2 * frame:],
            )
            for damaged in corruptions:
                self.path.write_bytes(damaged)
                with self.assertRaises(ValueError):
                    with archive_crypto.decrypted_reader(self.path, 10000):
                        self.fail("damaged archive yielded before full authentication")
            self.path.write_bytes(content)
            with mock.patch.dict(os.environ, {"VIDORA_DATABASE_KEY": "19" * 32}):
                with self.assertRaisesRegex(ValueError, "authentication failed"):
                    with archive_crypto.decrypted_reader(self.path, 10000):
                        self.fail("wrong key yielded")

    def test_archive_limit_checked_before_decryption_and_failure_cleans_file(self):
        self.write(b"hello")
        with self.assertRaisesRegex(ValueError, "size limit"):
            with archive_crypto.decrypted_reader(self.path, 1):
                self.fail("oversized archive yielded")
        self.path.unlink()
        with self.assertRaises(RuntimeError):
            with archive_crypto.encrypted_writer(self.path) as writer:
                writer.write(b"unfinished")
                raise RuntimeError("interrupted")
        self.assertFalse(self.path.exists())
