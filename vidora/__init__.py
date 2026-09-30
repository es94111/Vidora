"""Vidora: transcript-first video learning tools."""

import os
from pathlib import Path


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
