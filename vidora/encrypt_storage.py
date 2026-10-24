"""Explicit offline conversion. Sources are preserved; only encrypted outputs are created."""
import argparse
import hashlib
import json
import os
import sqlite3 as plaintext_sqlite
import stat
import sys
import tempfile
import zipfile
from contextlib import closing
from pathlib import Path

from . import backups, database, migrations

# Legacy ZIP databases must fit in memory: never spill decrypted SQLite to disk.
MAX_LEGACY_DATABASE = 512 * 1024**2
SOURCE_WARNING = ("Original sources remain PLAINTEXT. Isolate them and matching WAL/SHM/old backups; "
                  "clean up only after verified cutover and restore. Software cannot guarantee "
                  "erasing historic disk/snapshot blocks.")


def _source(path):
    path = Path(path)
    if path.is_symlink() or not path.is_file():
        raise ValueError("Source must be a regular local file")
    return path.resolve()


def _destination(path):
    path = Path(path)
    if path.exists() or path.is_symlink() or not path.parent.is_dir():
        raise ValueError("Destination must not exist and its parent must exist")
    return path.absolute()


def _publish(staged, destination):
    with staged.open("rb") as stream:
        os.fsync(stream.fileno())
    # Unlike replace(), link() atomically refuses a concurrently created target.
    os.link(staged, destination)
    try:
        fd = os.open(destination.parent, os.O_RDONLY)
        try:
            os.fsync(fd)
        finally:
            os.close(fd)
    except OSError:
        # Directory fsync is not supported on all platforms; the file is synced.
        pass


def _export_plaintext(source, target):
    with source.open("rb") as stream:
        if stream.read(16) != b"SQLite format 3\x00":
            raise ValueError("Expected an existing plaintext SQLite database")
    # Check the cipher and required features before exporting any legacy data.
    with closing(database.sqlite3.connect(":memory:")) as probe:
        database.configure(probe, database.key_bytes())
    fd = os.open(target, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    os.close(fd)
    # SQLCipher's documented export path preserves virtual tables, indexes and
    # triggers. The source is read-only (including any committed WAL content).
    with closing(database.sqlite3.connect(f"{source.as_uri()}?mode=ro", uri=True, isolation_level=None)) as db:
        db.execute("PRAGMA temp_store = MEMORY")
        db.execute("PRAGMA query_only = ON")
        if db.execute("PRAGMA quick_check").fetchone()[0] != "ok":
            raise ValueError("Legacy database integrity failure")
        version = db.execute("PRAGMA user_version").fetchone()[0]
        db.execute("PRAGMA query_only = OFF")
        db.execute("ATTACH DATABASE ? AS encrypted KEY ?", (str(target), "x'" + database.key_bytes().hex() + "'"))
        try:
            db.execute("SELECT sqlcipher_export('encrypted')").fetchone()
            db.execute(f"PRAGMA encrypted.user_version = {int(version)}")
        finally:
            db.execute("DETACH DATABASE encrypted")
    os.chmod(target, 0o600)
    with closing(database.connect(target, readonly=True)) as db:
        database.check(db)


def convert_database(source, destination, *, confirm=False):
    if confirm is not True:
        raise ValueError("Explicit ENCRYPT confirmation is required")
    database.key_bytes()
    source, destination = _source(source), _destination(destination)
    with backups.server_guard(), backups._lock("operations", blocking=False), backups._activity(exclusive=True):
        with tempfile.TemporaryDirectory(prefix=".encrypt-stage-", dir=destination.parent) as temporary:
            staged = Path(temporary) / "database.sqlite3"
            _export_plaintext(source, staged)
            _publish(staged, destination)
    return {"encrypted": str(destination), "source_preserved": True, "warning": SOURCE_WARNING}


def _import_archive_database(payload, target):
    """A one-time plaintext legacy import, not a runtime persistence layer."""
    if not payload.startswith(b"SQLite format 3\x00"):
        raise ValueError("Expected a legacy plaintext database member")
    with closing(plaintext_sqlite.connect(":memory:")) as source:
        source.deserialize(payload)
        source.execute("PRAGMA temp_store = MEMORY")
        if source.execute("PRAGMA quick_check").fetchone()[0] != "ok":
            raise ValueError("Legacy database integrity failure")
        version = source.execute("PRAGMA user_version").fetchone()[0]
        # SQLite's dump includes both virtual rows and their shadow storage.
        # Import only the shadow rows, avoiding duplicate indexing and tables
        # that are not registered until the writable_schema import is reopened.
        virtual_inserts = tuple('INSERT INTO "' + row[0].replace('"', '""') + '" VALUES('
                                for row in source.execute("SELECT name FROM sqlite_master WHERE sql LIKE 'CREATE VIRTUAL TABLE%'").fetchall())
        with closing(database.connect(target, isolation_level=None)) as db:
            db.execute("PRAGMA foreign_keys = OFF")
            for statement in source.iterdump():
                if not statement.startswith(virtual_inserts):
                    db.execute(statement)
            db.execute(f"PRAGMA user_version = {int(version)}")
    with closing(database.connect(target, readonly=True)) as db:
        database.check(db)


def convert_archive(source, destination, *, confirm=False):
    if confirm is not True:
        raise ValueError("Explicit ENCRYPT confirmation is required")
    database.key_bytes()
    source, destination = _source(source), _destination(destination)
    with backups.server_guard(), backups._lock("operations", blocking=False), backups._activity(exclusive=True):
        with tempfile.TemporaryDirectory(prefix=".encrypt-stage-", dir=destination.parent) as temporary, zipfile.ZipFile(source) as archive:
            stage = Path(temporary)
            infos = archive.infolist()
            if (len(infos) > backups.MAX_FILES + 1
                    or len({i.filename.casefold() for i in infos}) != len(infos)):
                raise ValueError("Duplicate or excessive archive members")
            for info in infos:
                backups._safe_name(info.filename)
                if info.is_dir() or stat.S_ISLNK(info.external_attr >> 16) or info.flag_bits & 1:
                    raise ValueError("Unsupported legacy archive member")
            if archive.getinfo("manifest.json").file_size > 16 * backups.CHUNK:
                raise ValueError("Oversized manifest")
            manifest = json.loads(archive.read("manifest.json"))
            if (not isinstance(manifest, dict) or manifest.get("format") != 1
                    or type(manifest.get("schema_version")) is not int
                    or manifest.get("storage_mode") not in {"local", "s3"}
                    or not isinstance(manifest.get("files"), dict)):
                raise ValueError("Invalid legacy manifest")
            entries = manifest["files"]
            if "database.sqlite3" not in entries or set(entries) | {"manifest.json"} != {i.filename for i in infos}:
                raise ValueError("Invalid legacy manifest members")
            total = 0
            for name, expected in entries.items():
                p = backups._safe_name(name)
                if name != "database.sqlite3" and not (len(p.parts) > 1 and p.parts[0] == "media" and manifest["storage_mode"] == "local"):
                    raise ValueError("Unexpected legacy archive member")
                if (not isinstance(expected, dict) or type(expected.get("size")) is not int
                        or expected["size"] < 0 or expected["size"] != archive.getinfo(name).file_size):
                    raise ValueError("Invalid legacy file size")
                total += expected["size"]
                if total > backups.HARD_BYTES:
                    raise ValueError("Legacy archive size limit exceeded")
                digest = hashlib.sha256()
                with archive.open(name) as stream:
                    for chunk in iter(lambda: stream.read(backups.CHUNK), b""):
                        digest.update(chunk)
                if digest.hexdigest() != expected.get("sha256"):
                    raise ValueError("Legacy archive checksum mismatch")
            if entries["database.sqlite3"]["size"] > MAX_LEGACY_DATABASE:
                raise ValueError("Legacy ZIP database exceeds the 512 MiB memory-only import limit; convert a stopped original database instead")
            snapshot = stage / "database.sqlite3"
            _import_archive_database(archive.read("database.sqlite3"), snapshot)
            schema, refs = backups._check_db(snapshot, manifest["schema_version"])
            if manifest["storage_mode"] == "local":
                for ref in refs:
                    backups._safe_name(ref)
                    if "media/" + ref not in entries:
                        raise ValueError("Missing legacy media reference")
            sources = [("database.sqlite3", snapshot.stat().st_size, lambda: snapshot.open("rb"))]
            sources.extend((name, expected["size"], lambda n=name: archive.open(n))
                           for name, expected in entries.items() if name != "database.sqlite3")
            encrypted = stage / "archive.vdb"
            backups._pack_archive(encrypted, sources, schema, manifest["storage_mode"], backups.HARD_BYTES)
            _publish(encrypted, destination)
    return {"encrypted": str(destination), "source_preserved": True, "warning": SOURCE_WARNING}


def main(argv=None):
    parser = argparse.ArgumentParser(description="Stop Vidora first. Explicitly convert plaintext SQLite or legacy ZIP backups without overwriting sources. Keep the external database key separately. " + SOURCE_WARNING)
    parser.add_argument("kind", choices=["database", "archive"])
    parser.add_argument("source", type=Path)
    parser.add_argument("destination", type=Path, help="New encrypted output; must not exist")
    parser.add_argument("--confirm", choices=["ENCRYPT"], required=True)
    args = parser.parse_args(argv)
    try:
        result = (convert_database if args.kind == "database" else convert_archive)(args.source, args.destination, confirm=True)
    except Exception:
        print("Encryption conversion refused/failed; source preserved. Check key, source integrity/format, destination and available space.", file=sys.stderr)
        return 1
    print(json.dumps(result))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
