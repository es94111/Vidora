"""Single-process login admission using transport-validated IPs, not guest buckets."""
import ipaddress
import math
import threading
import time

from . import admin, backups, store

BOUNDS = {"attempts": (1, 100), "window_seconds": (60, 3600), "cooldown_seconds": (30, 86400)}
MAX_BUCKETS = 8192
_lock = threading.Lock()
_buckets = {}


def settings():
    with store.connect() as db:
        return dict(db.execute("SELECT attempts, window_seconds, cooldown_seconds FROM login_rate_limit_settings WHERE id = 1").fetchone())


def save_settings(actor, payload):
    if not isinstance(payload, dict) or set(payload) != set(BOUNDS):
        raise ValueError("必須提供完整登入限流設定。")
    for key, (low, high) in BOUNDS.items():
        if type(payload[key]) is not int or not low <= payload[key] <= high:
            raise ValueError(f"{key} 必須是 {low}–{high} 的整數。")
    with backups.mutation_guard(), _lock, store.connect() as db:
        db.execute("UPDATE login_rate_limit_settings SET attempts=?, window_seconds=?, cooldown_seconds=? WHERE id=1",
                   tuple(payload[key] for key in BOUNDS))
        admin._audit(db, actor, "login_rate_limit.update", "settings", str(payload))
    return settings()


def _peer(value):
    address = ipaddress.ip_address(value)
    return str(getattr(address, "ipv4_mapped", None) or address)


def admit(peer, phase, *, now=None):
    """Count all admitted attempts; rejected requests never extend a cooldown."""
    now = time.monotonic() if now is None else now
    key = (_peer(peer), phase)
    with backups.mutation_guard(), _lock:
        policy = settings()
        bucket = _buckets.get(key)
        if bucket and bucket[2] > now:
            return max(1, math.ceil(bucket[2] - now))
        if bucket and (bucket[2] or now - bucket[0] >= policy["window_seconds"]):
            del _buckets[key]
            bucket = None
        if bucket is None:
            if len(_buckets) >= MAX_BUCKETS:
                for old_key, (start, count, until) in list(_buckets.items()):
                    if (until and until <= now) or (not until and now - start >= policy["window_seconds"]):
                        del _buckets[old_key]
            if len(_buckets) >= MAX_BUCKETS:
                return policy["cooldown_seconds"]
            bucket = _buckets[key] = [now, 0, 0]
        if bucket[1] >= policy["attempts"]:
            bucket[2] = now + policy["cooldown_seconds"]
            return policy["cooldown_seconds"]
        bucket[1] += 1
        return 0
