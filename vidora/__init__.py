"""Vidora: transcript-first video learning tools."""

import os
from pathlib import Path

# One place to read the running version, so the page footer, the service
# information and a release tag can be compared without guessing (G01).
VERSION = "1.24.12"


def app_version():
    """Return the version embedded by CI, or the local development fallback."""
    return os.environ.get("VIDORA_VERSION", "").strip() or VERSION


def build_commit():
    """The commit this checkout was built from, when the image records it."""
    return os.environ.get("VIDORA_BUILD_COMMIT", "").strip()[:40]


def _load_environment():
    env_file = Path(__file__).resolve().parent.parent / ".env"
    if not env_file.is_file():
        return
    for line in env_file.read_text(encoding="utf-8").splitlines():
        value = line.strip()
        if not value or value.startswith("#") or "=" not in value:
            continue
        name, setting = value.split("=", 1)
        name = name.strip()
        setting = setting.strip().strip("\"'")
        if name and name.replace("_", "").isalnum():
            os.environ.setdefault(name, setting)


_load_environment()
