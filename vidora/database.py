"""SQLCipher-only connections. No implicit plaintext compatibility or key generation."""
import os
import re
from pathlib import Path

try:
    from sqlcipher3 import dbapi2 as sqlite3
except ImportError as error:
    raise RuntimeError("SQLCipher is required; install requirements.txt (sqlcipher3 binary wheel).") from error


class StorageEncryptionError(RuntimeError):
    """Safe operator-facing error; never includes SQL, key material or row data."""


def key_bytes():
    value = os.environ.get("VIDORA_DATABASE_KEY", "")
    if not re.fullmatch(r"[0-9a-fA-F]{64}", value):
        raise StorageEncryptionError("VIDORA_DATABASE_KEY must contain exactly 64 hexadecimal characters. Supply the original external database key; no plaintext fallback is available.")
    return bytes.fromhex(value)


def configure(db, key):
    version = db.execute("PRAGMA cipher_version").fetchone()
    if not version or not version[0].startswith("4."):
        raise StorageEncryptionError("SQLCipher 4 is unavailable; refusing database access.")
    # PRAGMA does not accept bound parameters. Only a validated raw 256-bit key
    # is interpolated; SQL tracing must never be enabled on keyed connections.
    db.execute(f'''PRAGMA key = "x'{key.hex()}'"''')
    db.execute("PRAGMA cipher_memory_security = ON")
    db.execute("PRAGMA temp_store = MEMORY")
    if db.execute("PRAGMA temp_store").fetchone()[0] != 2:
        raise StorageEncryptionError("SQLCipher memory-only temporary storage is unavailable.")
    options = {row[0] for row in db.execute("PRAGMA compile_options")}
    if "ENABLE_FTS5" not in options:
        raise StorageEncryptionError("SQLCipher build lacks required FTS5 support.")


def connect(path, *, readonly=False, isolation_level="", timeout=15):
    key = key_bytes()  # Fail before creating a file when configuration is absent.
    path = Path(path).resolve() if not Path(path).is_symlink() else Path(path)
    if path.is_symlink():
        raise StorageEncryptionError("Database path must not be a symlink.")
    created = False
    db = None
    try:
        if not readonly:
            try:
                fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
            except FileExistsError:
                pass
            else:
                os.close(fd)
                created = True
        if path.exists() and not created:
            with path.open("rb") as stream:
                header = stream.read(16)
            if header == b"SQLite format 3\x00":
                raise StorageEncryptionError("Legacy plaintext database refused. Stop Vidora and explicitly convert it with python -m vidora.encrypt_storage database.")
            if not header:
                raise StorageEncryptionError("Existing empty database refused; recover it explicitly before starting Vidora.")
        db = sqlite3.connect(f"{path.as_uri()}?mode={'ro' if readonly else 'rw'}", uri=True,
                             timeout=timeout, isolation_level=isolation_level)
        configure(db, key)
        db.execute("SELECT count(*) FROM sqlite_master").fetchone()
        db.row_factory = sqlite3.Row
        db.execute("PRAGMA foreign_keys = ON")
        if readonly:
            db.execute("PRAGMA query_only = ON")
        return db
    except (sqlite3.Error, OSError) as error:
        if db is not None:
            db.close()
        if created:
            path.unlink(missing_ok=True)
        raise StorageEncryptionError("Encrypted database unavailable: wrong key, damaged file, missing path or inaccessible storage. No data was replaced.") from None
    except BaseException:
        if db is not None:
            db.close()
        if created:
            path.unlink(missing_ok=True)
        raise


def check(db):
    try:
        if db.execute("PRAGMA quick_check").fetchone()[0] != "ok":
            raise StorageEncryptionError("Database integrity check failed.")
        if db.execute("PRAGMA cipher_integrity_check").fetchall():
            raise StorageEncryptionError("Encrypted database authentication check failed.")
    except sqlite3.Error:
        raise StorageEncryptionError("Encrypted database integrity/authentication check failed.") from None
