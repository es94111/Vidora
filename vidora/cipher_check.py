"""Isolated native-library deployment smoke test: python -m vidora.cipher_check."""
import os
import secrets
import sqlite3
import tempfile
from contextlib import closing
from pathlib import Path

from . import database


def main():
    # This command never opens application storage or uses a deployment key.
    os.environ["VIDORA_DATABASE_KEY"] = secrets.token_hex(32)
    sentinel = "vidora-cipher-smoke-" + secrets.token_hex(16)
    with tempfile.TemporaryDirectory(prefix="vidora-cipher-check-") as temporary:
        path = Path(temporary) / "check.sqlite3"
        with closing(database.connect(path)) as db:
            version = db.execute("PRAGMA cipher_version").fetchone()[0]
            db.execute("PRAGMA journal_mode = WAL")
            db.execute("CREATE VIRTUAL TABLE search USING fts5(body)")
            db.execute("INSERT INTO search VALUES (?)", (sentinel,))
            db.commit()
            assert db.execute("SELECT json_extract('{\"ok\":1}', '$.ok')").fetchone()[0] == 1
            assert db.execute("SELECT count(*) FROM search WHERE search MATCH ?", ('"' + sentinel + '"',)).fetchone()[0] == 1
            database.check(db)
            for file in Path(temporary).iterdir():
                assert sentinel.encode() not in file.read_bytes(), file.name
        with closing(database.connect(path, readonly=True)) as db:
            assert db.execute("SELECT body FROM search").fetchone()[0] == sentinel
        with closing(sqlite3.connect(path)) as plain:
            try:
                plain.execute("SELECT * FROM sqlite_master").fetchall()
            except sqlite3.DatabaseError:
                pass
            else:
                raise RuntimeError("Stock SQLite unexpectedly read encrypted storage")
        os.environ["VIDORA_DATABASE_KEY"] = secrets.token_hex(32)
        try:
            database.connect(path, readonly=True)
        except database.StorageEncryptionError:
            pass
        else:
            raise RuntimeError("Wrong database key unexpectedly succeeded")
    print("SQLCipher " + version + ": encrypted roundtrip, FTS5, JSON, WAL, stock/wrong-key refusal OK")


if __name__ == "__main__":
    main()
