"""Test-only external key; production has no default encryption key."""
import os

os.environ.setdefault("VIDORA_DATABASE_KEY", "17" * 32)
