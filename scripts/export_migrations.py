"""Export the Python migration steps as a statement manifest for the Go runner.

The Go server (PR-06) must apply exactly the same DDL, in exactly the same
order, with exactly the same backfills as ``vidora.migrations``.  Hand-porting
1,200 lines of migration code would be both large and drift-prone, so the
manifest is *generated* from the Python source, which stays the single source
of truth until PR-13 removes it.

How it works
------------
Each step of ``vidora.migrations.MIGRATIONS`` is replayed against a fresh
temporary SQLCipher database while every statement the step issues is recorded.
The runner's own bookkeeping (``BEGIN IMMEDIATE``/``COMMIT``/``ROLLBACK`` and
``schema_migrations``) is not recorded: the Go runner performs it itself.

Non-deterministic values are replaced by placeholders:

* ``datetime.now(...).isoformat()`` -> ``{{now}}``
* ``uuid.uuid4()``                   -> ``{{uuid}}``

The Go runner substitutes both at apply time, so a fresh install still gets its
own timestamps and identifiers.

Scope note
----------
A recorded trace only contains the statements that *ran*.  Branches gated on
existing rows (for example the "未分類" folder backfill in step 1) are not
taken on an empty database, so the manifest describes a **fresh install**
faithfully but is not a complete description of an upgrade from an arbitrary
older version.  ``internal/store`` therefore applies the manifest only from
version 0 and refuses to upgrade an existing older database in place; see
``docs/migration/store.md``.
"""
from __future__ import annotations

import argparse
import json
import os
import sys
import tempfile
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))

TARGET = ROOT / "internal" / "store" / "migrations.json"
NOW_PLACEHOLDER = "{{now}}"
UUID_PLACEHOLDER = "{{uuid}}"

# Issued by ``migrations.upgrade`` itself rather than by a step; the Go runner
# has its own copy of this bookkeeping.
RUNNER_STATEMENTS = frozenset({"BEGIN IMMEDIATE", "COMMIT", "ROLLBACK"})


class _Recorder:
    """Proxy a DBAPI connection and record the statements a step issues."""

    def __init__(self, connection, sink):
        self._connection = connection
        self._sink = sink
        self._recording = False

    def record(self, statement, params):
        if self._recording and statement.strip().upper() not in RUNNER_STATEMENTS:
            self._sink.append({"sql": statement, "params": _encode_params(params)})

    def execute(self, statement, params=()):
        self.record(statement, params)
        return self._connection.execute(statement, params)

    def executescript(self, statement):
        self.record(statement, ())
        return self._connection.executescript(statement)

    def __getattr__(self, name):
        return getattr(self._connection, name)


def _encode_params(params):
    """Make DBAPI parameters JSON-safe, keeping their SQLite affinity."""
    if params is None:
        return []
    if isinstance(params, dict):
        return {"__named__": {key: _encode_value(value) for key, value in params.items()}}
    return [_encode_value(value) for value in params]


def _encode_value(value):
    if isinstance(value, (bytes, bytearray, memoryview)):
        return {"__bytes_hex__": bytes(value).hex()}
    if isinstance(value, bool):
        return int(value)
    if isinstance(value, (int, float, str)) or value is None:
        return value
    return str(value)


class _FixedUUID:
    """Stand-in for ``uuid.uuid4()`` that compares and formats as a placeholder."""

    def __init__(self):
        self.hex = UUID_PLACEHOLDER
        self.int = 0
        self.bytes = UUID_PLACEHOLDER.encode()

    def __str__(self):
        return UUID_PLACEHOLDER


def _patch_nondeterminism(module):
    original_uuid4 = uuid.uuid4
    module._now = lambda: NOW_PLACEHOLDER
    uuid.uuid4 = _FixedUUID
    return original_uuid4


def build_manifest():
    os.environ.setdefault("VIDORA_DATABASE_KEY", "00" * 32)
    # A stray data directory must never influence the exported trace.
    os.environ.setdefault("VIDORA_DATA_DIR", tempfile.mkdtemp(prefix="vidora-export-"))

    from vidora import database, migrations

    original_uuid4 = _patch_nondeterminism(migrations)
    steps = []
    try:
        with tempfile.TemporaryDirectory(prefix="vidora-migrate-") as temporary:
            connection = database.connect(os.path.join(temporary, "manifest.sqlite3"))
            try:
                for version, name, step in migrations.MIGRATIONS:
                    sink = []
                    recorder = _Recorder(connection, sink)
                    connection.execute("BEGIN IMMEDIATE")
                    try:
                        connection.execute(
                            "CREATE TABLE IF NOT EXISTS schema_migrations ("
                            "version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)"
                        )
                        recorder._recording = True
                        try:
                            step(recorder, migrations._now())
                        finally:
                            recorder._recording = False
                        connection.execute(
                            "INSERT INTO schema_migrations(version, name, applied_at) "
                            "VALUES (?, ?, ?)",
                            (version, name, migrations._now()),
                        )
                        connection.execute("COMMIT")
                    except Exception:
                        if connection.in_transaction:
                            connection.execute("ROLLBACK")
                        raise
                    steps.append({"version": version, "name": name, "statements": sink})
            finally:
                connection.close()
    finally:
        uuid.uuid4 = original_uuid4

    return {
        "generated_by": "scripts/export_migrations.py",
        "latest_version": migrations.LATEST_VERSION,
        "placeholders": {"now": NOW_PLACEHOLDER, "uuid": UUID_PLACEHOLDER},
        "steps": steps,
    }


def render(manifest):
    return json.dumps(manifest, ensure_ascii=False, indent=1) + "\n"


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument(
        "--check",
        action="store_true",
        help="只檢查 migrations.json 是否與 Python 的 migration 一致，不寫入檔案",
    )
    arguments = parser.parse_args(argv)
    rendered = render(build_manifest())
    relative = TARGET.relative_to(ROOT)
    if arguments.check:
        if not TARGET.exists():
            print(f"{relative} 不存在，請執行 scripts/export_migrations.py")
            return 1
        if TARGET.read_text(encoding="utf-8") != rendered:
            print(f"{relative} 與 vidora/migrations.py 不一致，請執行 scripts/export_migrations.py")
            return 1
        print(f"{relative} 與 Python 的 migration 一致")
        return 0
    TARGET.parent.mkdir(parents=True, exist_ok=True)
    TARGET.write_text(rendered, encoding="utf-8")
    print(f"已寫入 {relative}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
