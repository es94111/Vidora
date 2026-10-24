"""Streaming AES-256-GCM archive envelope using cryptography's authenticated cipher.

Format: magic/version (8 bytes), HKDF salt (16), GCM nonce (12), ciphertext,
GCM tag (16). The entire header is authenticated; keys are domain-separated
from the raw SQLCipher key. Authentication completes before archive extraction.
"""
import io
import os
from contextlib import contextmanager

from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.ciphers import Cipher, algorithms, modes
from cryptography.hazmat.primitives.kdf.hkdf import HKDF

from . import database

MAGIC = b"VIDORA\x00\x02"
HEADER_SIZE = len(MAGIC) + 16 + 12
CHUNK = 1024 * 1024


def _key(salt):
    return HKDF(algorithm=hashes.SHA256(), length=32, salt=salt,
                info=b"Vidora database backup archive v2").derive(database.key_bytes())


class _Writer:
    def __init__(self, stream, cipher):
        self.stream, self.cipher = stream, cipher

    def write(self, data):
        self.stream.write(self.cipher.update(data))
        return len(data)

    def flush(self):
        self.stream.flush()


@contextmanager
def encrypted_writer(path):
    salt, nonce = os.urandom(16), os.urandom(12)
    header = MAGIC + salt + nonce
    cipher = Cipher(algorithms.AES(_key(salt)), modes.GCM(nonce)).encryptor()
    cipher.authenticate_additional_data(header)
    created = False
    try:
        with path.open("xb") as stream:
            created = True
            os.chmod(path, 0o600)
            stream.write(header)
            yield _Writer(stream, cipher)
            stream.write(cipher.finalize())
            stream.write(cipher.tag)
            stream.flush()
            os.fsync(stream.fileno())
    except BaseException:
        if created:
            path.unlink(missing_ok=True)
        raise


def _decryptor(stream, size):
    stream.seek(0)
    header = stream.read(HEADER_SIZE)
    if len(header) != HEADER_SIZE or header[:len(MAGIC)] != MAGIC:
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
            with io.BufferedReader(_Reader(stream, cipher, size - HEADER_SIZE - 16)) as reader:
                yield reader
                # tar may stop at its end marker; still authenticate all bytes.
                while reader.read(CHUNK):
                    pass
        except InvalidTag:
            raise ValueError("Encrypted archive authentication failed: wrong key or damaged archive.") from None
