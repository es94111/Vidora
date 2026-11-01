#!/usr/bin/env python3
"""Export the archive layer's expected values for the Go port.

`internal/archive` reimplements `vidora/archive_crypto.py`, the packing and
verification half of `vidora/backups.py` and `vidora/restore.py`. Two things are
easy to get subtly wrong and impossible to spot by reading the Go code:

  * the byte layout of an archive (header, frame prefix, AAD, HKDF info string),
    which must match exactly or a Python-written backup cannot be restored;
  * the operator-facing messages and name/limit rules, which tests and runbooks
    quote verbatim.

The vectors below are produced by the real Python implementation with a fixed
salt and nonce, so the Go tests can compare ciphertext bytes instead of trusting
a re-derivation.

    .venv/bin/python scripts/export_archive.py           # write
    .venv/bin/python scripts/export_archive.py --check    # fail if stale
"""

from __future__ import annotations

import argparse
import base64
import io
import json
import os
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

KEY = bytes(range(32))
SALT = bytes(range(16))
NONCE = bytes(range(0x40, 0x4C))
os.environ["VIDORA_DATABASE_KEY"] = KEY.hex()

from vidora import archive_crypto, backups, restore  # noqa: E402

OUTPUT = ROOT / "internal" / "archive" / "testdata" / "archive.json"


def v3(plaintext):
    """A v3 archive exactly as encrypted_writer would write it with our salt."""
    header = archive_crypto.MAGIC + SALT + NONCE
    stream = io.BytesIO()
    stream.write(header)
    writer = archive_crypto._Writer(stream, header)
    if plaintext:
        writer.write(plaintext)
    writer.finish()
    return stream.getvalue()


def v2(plaintext):
    """A legacy v2 archive: one AES-GCM frame with the tag at the end."""
    from cryptography.hazmat.primitives.ciphers.aead import AESGCM

    header = archive_crypto.LEGACY_MAGIC + SALT + NONCE
    sealed = AESGCM(archive_crypto._key(SALT)).encrypt(NONCE, plaintext, header)
    return header + sealed


def decode(blob):
    """What decrypted_reader yields, or the message it refuses with."""
    import tempfile

    try:
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "archive.bin"
            path.write_bytes(blob)
            os.chmod(path, 0o600)
            with archive_crypto.decrypted_reader(path, 10**12) as reader:
                return {"plaintext": base64.b64encode(reader.read()).decode("ascii")}
    except ValueError as error:
        return {"error": str(error)}


def crypto_section():
    text = "Vidora archive interop\n第二行\n"
    plaintexts = {"v3-single": text.encode("utf-8"), "v3-empty": b"",
                  "v2-legacy": text.encode("utf-8")}
    blobs = {
        "v3-single": v3(plaintexts["v3-single"]),
        "v3-empty": v3(plaintexts["v3-empty"]),
        "v2-legacy": v2(plaintexts["v2-legacy"]),
    }
    header_length = archive_crypto.HEADER_SIZE
    broken = bytearray(blobs["v3-single"])
    broken[header_length + 5] ^= 0xFF
    oversize = bytearray(blobs["v3-single"])
    oversize[header_length:header_length + 4] = (archive_crypto.CHUNK + 1).to_bytes(4, "big")
    blobs.update({
        "v3-bad-tag": bytes(broken),
        "v3-trailing": blobs["v3-single"] + b"\x00",
        "v3-truncated": blobs["v3-single"][:-5],
        "v3-frame-too-large": bytes(oversize),
        "v3-header-only": blobs["v3-single"][:header_length],
        "plaintext": b"not an archive at all, definitely not one" * 2,
        "short": blobs["v3-single"][:10],
        "v2-truncated": blobs["v2-legacy"][:-1],
    })
    cases = {}
    for name, blob in sorted(blobs.items()):
        case = {"python": decode(blob), "size": len(blob),
                "ciphertext": base64.b64encode(blob).decode("ascii")}
        if name in plaintexts:
            case["plaintext"] = base64.b64encode(plaintexts[name]).decode("ascii")
        cases[name] = case
    return {
        "key": KEY.hex(),
        "salt": SALT.hex(),
        "nonce": NONCE.hex(),
        "magic": archive_crypto.MAGIC.hex(),
        "legacy_magic": archive_crypto.LEGACY_MAGIC.hex(),
        "header_size": header_length,
        "chunk": archive_crypto.CHUNK,
        "cases": cases,
    }


def safe_name_section():
    candidates = [
        "database.sqlite3",
        "media/abc.mp4",
        "media/sub/dir/file.mp4",
        "media/中文 檔名.mp4",
        "media/x.",
        "media/x ",
        "CON",
        "media/con.txt",
        "media/aux",
        "media/com1.mp4",
        "media/lpt9",
        "media/console",
        "media/com0",
        "media/COM1.tar.gz",
        "",
        "media/",
        "media//x",
        "./media/x",
        "../x",
        "/absolute",
        "media\\x",
        "media:x",
        "media/\x00x",
        "media/./x",
        "media/..",
        "manifest.json",
        "other/file",
    ]
    table = {}
    for name in candidates:
        try:
            table[name] = {"value": str(backups._safe_name(name))}
        except ValueError as error:
            table[name] = {"error": str(error)}
    return table


def messages_section():
    return {
        "busy": backups.BUSY,
        "limit": {str(size): backups._limit_message(size) for size in
                  (1024 * 1024, 1500 * 1024 * 1024, 100 * 1024**3)},
        "human": {str(size): backups._human(size) for size in
                  (0, 1023, 1024 * 1024, 1536 * 1024 * 1024, 100 * 1024**3)},
        "member": {
            "unsafe": "Unsafe archive member",
            "unsupported": "Unsupported archive member",
            "duplicate": "Duplicate or excessive archive members",
            "manifest": "Invalid manifest size",
            "unexpected": "Unexpected archive member",
            "limit": "Archive size limit exceeded",
            "expanded": "Expanded file size mismatch",
            "checksum": "Invalid manifest or archive checksum mismatch",
            "missing_media": "Missing media reference",
            "too_many": "Too many archive files",
            "collision": "Colliding or excessive archive names",
            "changed": "Archive source changed size",
            "schema": "Unsupported database schema",
        },
        "manifest": {
            "format": 2,
            "database_encryption": "sqlcipher4",
        },
    }


def limits_section():
    return {
        "chunk": backups.CHUNK,
        "max_files": backups.MAX_FILES,
        "hard_bytes": backups.HARD_BYTES,
        "defaults": backups.DEFAULTS,
        "barrier_timeout": backups.BARRIER_TIMEOUT,
        "restore_journal": restore.JOURNAL,
        "restore_barrier_timeout": restore.BARRIER_TIMEOUT,
    }


def build():
    return {
        "crypto": crypto_section(),
        "safe_names": safe_name_section(),
        "messages": messages_section(),
        "limits": limits_section(),
    }


def render(payload):
    return json.dumps(payload, ensure_ascii=False, indent=2, sort_keys=True) + "\n"


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="fail instead of writing when stale")
    args = parser.parse_args(argv)
    text = render(build())
    if args.check:
        if not OUTPUT.exists() or OUTPUT.read_text(encoding="utf-8") != text:
            print(f"stale: {OUTPUT.relative_to(ROOT)}")
            return 1
        print(f"fixtures current: {OUTPUT.relative_to(ROOT)}")
        return 0
    OUTPUT.parent.mkdir(parents=True, exist_ok=True)
    OUTPUT.write_text(text, encoding="utf-8")
    print(f"wrote {OUTPUT.relative_to(ROOT)}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
