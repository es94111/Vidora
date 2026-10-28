"""Authenticated archive streams, with bounded-memory frames for large backups.

V3 uses independent AES-GCM frames and an authenticated end marker, avoiding
GCM's per-nonce 64 GiB limit. V2 archives remain readable. Both formats are
fully authenticated before extraction, then authenticated again while read.
"""
import io
import os
from contextlib import contextmanager

from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.ciphers import Cipher, algorithms, modes
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.hazmat.primitives.kdf.hkdf import HKDF

from . import database

LEGACY_MAGIC = b"VIDORA\x00\x02"
MAGIC = b"VIDORA\x00\x03"
HEADER_SIZE = len(MAGIC) + 16 + 12
CHUNK = 1024 * 1024


def _key(salt):
    return HKDF(algorithm=hashes.SHA256(), length=32, salt=salt,
                info=b"Vidora database backup archive v2").derive(database.key_bytes())


def _frame_cipher(header):
    key = HKDF(algorithm=hashes.SHA256(), length=32, salt=header[8:24],
               info=b"Vidora database backup archive v3").derive(database.key_bytes())
    return AESGCM(key)


class _Writer:
    def __init__(self, stream, header):
        self.stream, self.header = stream, header
        self.cipher, self.index, self.buffer = _frame_cipher(header), 0, bytearray()

    def _frame(self, data):
        sequence = self.index.to_bytes(4, "big")
        length = len(data).to_bytes(4, "big")
        nonce = self.header[24:32] + sequence
        self.stream.write(length)
        self.stream.write(self.cipher.encrypt(nonce, bytes(data), self.header + sequence + length))
        self.index += 1

    def write(self, data):
        remaining = memoryview(data)
        while remaining:
            count = min(CHUNK - len(self.buffer), len(remaining))
            self.buffer.extend(remaining[:count])
            remaining = remaining[count:]
            if len(self.buffer) == CHUNK:
                self._frame(self.buffer)
                self.buffer.clear()
        return len(data)

    def flush(self):
        self.stream.flush()

    def finish(self):
        if self.buffer:
            self._frame(self.buffer)
            self.buffer.clear()
        self._frame(b"")


def _frames(stream, header):
    cipher, index = _frame_cipher(header), 0
    while True:
        length = stream.read(4)
        if len(length) != 4:
            raise ValueError("Truncated encrypted archive")
        size = int.from_bytes(length, "big")
        if size > CHUNK:
            raise ValueError("Invalid encrypted frame size")
        body = stream.read(size + 16)
        if len(body) != size + 16:
            raise ValueError("Truncated encrypted archive")
        sequence = index.to_bytes(4, "big")
        data = cipher.decrypt(header[24:32] + sequence, body, header + sequence + length)
        if not size:
            if stream.read(1):
                raise ValueError("Trailing encrypted archive content")
            return
        yield data
        index += 1


class _FrameReader(io.RawIOBase):
    def __init__(self, stream, header):
        self.frames, self.buffer = _frames(stream, header), memoryview(b"")

    def readable(self):
        return True

    def readinto(self, buffer):
        if not self.buffer:
            self.buffer = memoryview(next(self.frames, b""))
        count = min(len(buffer), len(self.buffer))
        buffer[:count] = self.buffer[:count]
        self.buffer = self.buffer[count:]
        return count


@contextmanager
def encrypted_writer(path):
    salt, nonce = os.urandom(16), os.urandom(12)
    header = MAGIC + salt + nonce
    created = False
    try:
        with path.open("xb") as stream:
            created = True
            os.chmod(path, 0o600)
            stream.write(header)
            writer = _Writer(stream, header)
            yield writer
            writer.finish()
            stream.flush()
            os.fsync(stream.fileno())
    except BaseException:
        if created:
            path.unlink(missing_ok=True)
        raise


def _decryptor(stream, size):
    stream.seek(0)
    header = stream.read(HEADER_SIZE)
    if len(header) != HEADER_SIZE or header[:len(LEGACY_MAGIC)] != LEGACY_MAGIC:
        raise ValueError("Legacy/plaintext or unsupported backup refused; explicitly convert it offline first.")
    if size < HEADER_SIZE + 16:
        raise ValueError("Truncated encrypted archive")
    stream.seek(size - 16)
    tag = stream.read(16)
    stream.seek(HEADER_SIZE)
    cipher = Cipher(algorithms.AES(_key(header[8:24])), modes.GCM(header[24:], tag)).decryptor()
    cipher.authenticate_additional_data(header)
    return cipher


class _Reader(io.RawIOBase):
    def __init__(self, stream, cipher, remaining):
        self.stream, self.cipher, self.remaining = stream, cipher, remaining
        self.finished = False

    def readable(self):
        return True

    def readinto(self, buffer):
        if self.finished:
            return 0
        data = self.stream.read(min(len(buffer), self.remaining))
        self.remaining -= len(data)
        if not data:
            if self.remaining:
                raise ValueError("Truncated encrypted archive")
            self.cipher.finalize()
            self.finished = True
            return 0
        plain = self.cipher.update(data)
        buffer[:len(plain)] = plain
        return len(plain)


@contextmanager
def decrypted_reader(path, limit):
    # Keep the same open descriptor through both passes, rather than reopening a
    # path an operator could replace between authentication and extraction.
    with path.open("rb") as stream:
        size = os.fstat(stream.fileno()).st_size
        if size > limit:
            raise ValueError("Encrypted archive exceeds size limit")
        try:
            header = stream.read(HEADER_SIZE)
            if len(header) == HEADER_SIZE and header[:8] == MAGIC:
                for _ in _frames(stream, header):
                    pass
                stream.seek(HEADER_SIZE)
                raw = _FrameReader(stream, header)
            else:
                cipher = _decryptor(stream, size)
                remaining = size - HEADER_SIZE - 16
                while remaining:
                    chunk = stream.read(min(CHUNK, remaining))
                    if not chunk:
                        raise ValueError("Truncated encrypted archive")
                    remaining -= len(chunk)
                    cipher.update(chunk)
                cipher.finalize()
                cipher = _decryptor(stream, size)
                raw = _Reader(stream, cipher, size - HEADER_SIZE - 16)
            with io.BufferedReader(raw) as reader:
                yield reader
                # tar may stop at its end marker; still authenticate all bytes.
                while reader.read(CHUNK):
                    pass
        except InvalidTag:
            raise ValueError("Encrypted archive authentication failed: wrong key or damaged archive.") from None
