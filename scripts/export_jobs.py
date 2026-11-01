"""Baseline for the Go port of the job queue (PR-10).

Emits one JSON document describing how Python drives processing_jobs: the payload
shape, the lease transitions, the cancel/requeue/retry rules, the event log and its
truncation, and the exact Chinese rule messages.

The Go golden test replays the same script through internal/store, so a divergence
in lease accounting, a stale worker overwriting a newer result, or a changed rule
message fails before it can strand a job.

    PATH=/opt/homebrew/bin:$PATH .venv/bin/python scripts/export_jobs.py
"""
import json
import os
import sys
import tempfile
import uuid
from datetime import datetime, timedelta, timezone

os.environ.setdefault("VIDORA_DATA_DIR", tempfile.mkdtemp(prefix="vidora-jobs-export-"))
os.environ.setdefault("VIDORA_DATABASE_KEY", "0" * 63 + "1")

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

from unittest import mock  # noqa: E402

from vidora import store  # noqa: E402

FIXED = datetime(2024, 5, 1, 12, 0, 0, tzinfo=timezone.utc)
TS = "<ts>"
JOB = "<job>"
VIDEO = "<video>"
EVENT = "<event>"
TIMESTAMP_FIELDS = ("created_at", "updated_at", "finished_at", "started_at", "lease_expires_at")


class FrozenClock:
    """Freezes store._now() and store.lease_expiry() at one instant."""

    def __init__(self):
        self.value = FIXED

    def advance(self, seconds):
        self.value = self.value + timedelta(seconds=seconds)

    def now(self):
        return self.value

    def _now(self):
        return self.value.isoformat()

    def __enter__(self):
        frozen = self

        class StubDateTime(datetime):
            @classmethod
            def now(cls, tz=None):
                return frozen.value

        self._patches = [
            mock.patch.object(store, "_now", self._now),
            mock.patch.object(store, "datetime", StubDateTime),
        ]
        for patch in self._patches:
            patch.start()
        return self

    def __exit__(self, *exc):
        for patch in reversed(self._patches):
            patch.stop()
        return False


SCRUB = {}


def scrub(text):
    for value, placeholder in SCRUB.items():
        text = text.replace(value, placeholder)
    return text


def normalise(value):
    if isinstance(value, dict):
        cleaned = {}
        for key, item in value.items():
            if key in TIMESTAMP_FIELDS and item:
                cleaned[key] = TS
            elif key in {"id", "job_id"} and isinstance(item, str):
                cleaned[key] = SCRUB.get(item, EVENT if key == "id" else "<id>")
            elif key == "id":
                cleaned[key] = EVENT
            else:
                cleaned[key] = normalise(item)
        return cleaned
    if isinstance(value, list):
        return [normalise(item) for item in value]
    if isinstance(value, str):
        return scrub(value)
    return value


def remember(**ids):
    for placeholder, value in ids.items():
        if value:
            SCRUB[value] = {"job": JOB, "video": VIDEO}.get(placeholder, "<" + placeholder + ">")


def payload(*rows):
    """Normalises job/event payloads through the id scrub table."""
    return normalise(list(rows)) if len(rows) > 1 else normalise(rows[0])


def make_video(title="測試影片"):
    video = store.create_video(title, owner="owner@example.com")
    remember(video=video["id"])
    return video["id"]


def scenario_create():
    video_id = make_video()
    job = store.create_processing_job(
        video_id, language="zh-TW", auto_process=True, owner="owner@example.com",
        kind="pipeline", params={"model": "small", "translate": True},
        corrections={"seg-1": "校正"},
    )
    remember(job=job["id"])
    latest = store.latest_processing_job(video_id)
    listed = store.list_processing_jobs(active_only=True)
    active = store.list_processing_jobs(active_only=False)
    return {
        "created": payload(job),
        "latest": payload(latest),
        "active_ids": [JOB for _ in listed],
        "all_count": len(active),
        "event": payload(store.list_job_events(job["id"])[0]),
    }


def scenario_language_limits():
    video_id = make_video("長語言代碼")
    job = store.create_processing_job(
        video_id, language="x" * 40, owner="owner@example.com", kind="k" * 60,
        attempt=-5,
    )
    remember(job=job["id"])
    return payload(job)


def scenario_glossary():
    video_id = make_video("詞彙")
    store.save_lexicon("owner@example.com", [
        {"source": "Vidora", "target": "維多拉", "note": "品牌"},
        {"source": "GPU", "target": "圖形處理器", "note": ""},
    ])
    store.update_settings(video_id, {"glossary": [{"source": "gpu", "target": "顯示卡"}]})
    job = store.create_processing_job(video_id, owner="owner@example.com")
    remember(job=job["id"])
    return payload(job)


def scenario_conflict():
    video_id = make_video("重複")
    store.create_processing_job(video_id, owner="owner@example.com")
    try:
        store.create_processing_job(video_id, owner="owner@example.com")
    except ValueError as error:
        return str(error)
    return ""


def scenario_lease(clock):
    video_id = make_video("租約")
    job = store.create_processing_job(video_id, owner="owner@example.com")
    job_id = job["id"]
    remember(job=job_id)
    claimed = store.claim_processing_job(job_id, "worker-a", 120)
    second = store.claim_processing_job(job_id, "worker-b", 120)
    alive = store.heartbeat_processing_job(job_id, "worker-a", 120)
    stale_heartbeat = store.heartbeat_processing_job(job_id, "worker-b", 120)
    reported = store.update_leased_job(job_id, "worker-a", {"step": "轉錄", "progress": 40})
    stale_update = store.update_leased_job(job_id, "worker-b", {"step": "接管"})
    checkpoint = store.save_job_checkpoint(job_id, "worker-a", {"transcript": "第一段"})
    stale_checkpoint = store.save_job_checkpoint(job_id, "worker-b", {"transcript": "接管"})
    marked = store.update_leased_job(job_id, "worker-a", {"result_asset_id": "asset-1"})
    leases = store.running_job_leases()
    clock.advance(121)
    requeued = store.reclaim_expired_jobs()
    after = store.get_processing_job(job_id)
    return {
        "claimed": payload(claimed),
        "second_claim": second,
        "heartbeat": alive,
        "stale_heartbeat": stale_heartbeat,
        "reported": payload(reported),
        "stale_update": stale_update,
        "checkpoint": payload(checkpoint),
        "stale_checkpoint": stale_checkpoint,
        "marked": payload(marked),
        "leases": [[JOB, "worker-a"] for _ in leases],
        "reclaimed": [JOB for _ in requeued],
        "after_reclaim": payload(after),
    }


def scenario_finish(clock):
    video_id = make_video("完成")
    job = store.create_processing_job(video_id, owner="owner@example.com")
    job_id = job["id"]
    remember(job=job_id)
    store.claim_processing_job(job_id, "worker-a", 120)
    finished = store.finish_processing_job(job_id, "worker-a", "completed", "處理完成")
    stale = store.finish_processing_job(job_id, "worker-b", "completed", "舊結果")
    events = store.list_job_events(job_id, limit=10)
    return {
        "finished": payload(finished),
        "stale": stale,
        "events": payload(events),
    }


def scenario_cancel(clock):
    video_id = make_video("取消")
    job = store.create_processing_job(video_id, owner="owner@example.com")
    job_id = job["id"]
    remember(job=job_id)
    requested = store.request_job_cancel(job_id)
    flag = store.job_cancel_requested(job_id)
    claimed = store.claim_processing_job(job_id, "worker-a", 120)
    cancelled = store.finish_processing_job(job_id, "worker-a", "cancelled", "已取消", "使用者取消工作。")
    return {
        "requested": payload(requested),
        "flag": flag,
        "claimed": payload(claimed),
        "cancelled": payload(cancelled),
    }


def scenario_requeue(clock):
    video_id = make_video("重新排入")
    job = store.create_processing_job(video_id, owner="owner@example.com")
    job_id = job["id"]
    remember(job=job_id)
    store.claim_processing_job(job_id, "worker-a", 120)
    ids = store.requeue_jobs([job_id, job_id, ""], "原 worker 已結束，工作由新的 worker 接續。")
    after = store.get_processing_job(job_id)

    other_video = make_video("會員降級")
    other = store.create_processing_job(other_video, owner="owner@example.com")
    other_id = other["id"]
    remember(job=other_id)
    store.claim_processing_job(other_id, "worker-b", 120)
    with store.connect() as db:
        db.execute("UPDATE processing_jobs SET membership_cancel_on_requeue = 1 WHERE id = ?", (other_id,))
    cancelled_ids = store.requeue_jobs([other_id], "會員資格變更，工作已取消。")
    other_after = store.get_processing_job(other_id)
    return {
        "requeued": [JOB for _ in ids],
        "after": payload(after),
        "cancelled": [JOB for _ in cancelled_ids],
        "cancelled_after": payload(other_after),
    }


def scenario_retry():
    video_id = make_video("重試")
    job = store.create_processing_job(
        video_id, owner="owner@example.com", params={"model": "small"},
        checkpoint={"transcript": "已完成"}, kind="pipeline", input_revision=3,
    )
    job_id = job["id"]
    remember(job=job_id)
    store.claim_processing_job(job_id, "worker-a", 120)
    store.finish_processing_job(job_id, "worker-a", "failed", "處理失敗", "模型逾時")
    retried = store.retry_processing_job(job_id)
    remember(source=retried["id"])
    events = store.list_job_events(retried["id"])
    return {
        "retried": payload(retried),
        "events": payload(events),
    }


def outcome(action):
    try:
        return {"raised": str(action()) if False else None, "returned": action() is not None}
    except ValueError as error:
        return {"raised": str(error)}


def scenario_retry_rules():
    video_id = make_video("重試規則")
    job = store.create_processing_job(video_id, owner="owner@example.com")
    remember(job=job["id"])
    return {
        "queued_job": rule_error(lambda: store.retry_processing_job(job["id"])),
        "missing_job": rule_error(lambda: store.retry_processing_job(str(uuid.uuid4()))),
        "bad_finish_status": rule_error(
            lambda: store.finish_processing_job(job["id"], "worker-a", "running", "")),
        "missing_video": rule_error(lambda: store.create_processing_job(str(uuid.uuid4()))),
    }


def rule_error(action):
    """Records a rule call as the message it raised, or null when it returned."""
    try:
        return {"raised": None, "returned": action() is not None}
    except ValueError as error:
        return {"raised": scrub(str(error))}


def scenario_events(clock):
    video_id = make_video("事件")
    job = store.create_processing_job(video_id, owner="owner@example.com")
    job_id = job["id"]
    remember(job=job_id)
    store.add_job_event(job_id, "  第一行  ")
    store.add_job_event(job_id, "", level="warn")
    store.add_job_event(job_id, "sk-" + "a" * 24, level="warn")
    store.add_job_event(job_id, "/s/" + "A" * 43, level="info")
    long_message = "字" * 1500
    store.add_job_event(job_id, long_message, level="error")
    detail = store.add_job_event(job_id, "詳" * 9000, level="detail", stage="錯誤詳細資料",
                                 max_bytes=store.MAX_JOB_DETAIL_BYTES)
    listed = store.list_job_events(job_id, limit=50)
    ordered = [{"length": len(event["message"]), "level": event["level"],
                "stage": event["stage"]} for event in listed]
    return {
        "count": len(listed),
        "ordered": ordered,
        "detail_length": len(detail["message"]),
        "event_lengths": [len(event["message"]) for event in listed],
        "detail_stage": detail["stage"],
        "limits": {"event": store.MAX_JOB_EVENT_BYTES, "detail": store.MAX_JOB_DETAIL_BYTES},
        "limit_clamp": [len(store.list_job_events(job_id, limit=0)),
                        len(store.list_job_events(job_id, limit=5000))],
        "missing_job": store.add_job_event(str(uuid.uuid4()), "孤立訊息"),
    }


def scenario_lease_expiry(clock):
    """Lease deadlines as offsets from the instant they were taken.

    Earlier scenarios advance the frozen clock, so the base has to be read here
    rather than assumed to be FIXED. Python's isoformat drops the microseconds of
    a whole second while Go always writes six digits, so the fixture compares
    instants instead of spellings. ``None`` is the "use the default" spelling;
    Go models that as a zero float.
    """
    base = clock.now()
    return [
        (datetime.fromisoformat(store.lease_expiry(seconds)) - base).total_seconds()
        for seconds in (None, 1, 120, 0.5)
    ]


def scenario_release(clock):
    video_id = make_video("釋放")
    job = store.create_processing_job(video_id, owner="owner@example.com")
    job_id = job["id"]
    remember(job=job_id)
    store.claim_processing_job(job_id, "worker-a", 120)
    released = store.release_processing_job(job_id, "worker-a", "等待處理")
    stale = store.release_processing_job(job_id, "worker-b", "等待處理")
    return {"released": released, "stale": stale,
            "job": payload(store.get_processing_job(job_id))}


def build():
    with FrozenClock() as clock:
        document = {
            "constants": {
                "statuses": list(store.JOB_STATUSES),
                "max_job_event_bytes": store.MAX_JOB_EVENT_BYTES,
                "max_job_detail_bytes": store.MAX_JOB_DETAIL_BYTES,
                "lease_seconds": store.LEASE_SECONDS,
                "max_lexicon_entries": store.MAX_LEXICON_ENTRIES,
                "max_lexicon_source": store.MAX_LEXICON_SOURCE,
            },
            "create": scenario_create(),
            "language_limits": scenario_language_limits(),
            "glossary": scenario_glossary(),
            "conflict": scenario_conflict(),
            "lease": scenario_lease(clock),
            "finish": scenario_finish(clock),
            "cancel": scenario_cancel(clock),
            "requeue": scenario_requeue(clock),
            "retry": scenario_retry(),
            "retry_rules": scenario_retry_rules(),
            "events": scenario_events(clock),
            "lease_expiry": scenario_lease_expiry(clock),
            "release": scenario_release(clock),
        }
    return document


FIXTURE = os.path.join(ROOT, "internal", "store", "testdata", "jobs.json")


def render():
    return json.dumps(build(), ensure_ascii=False, indent=1, sort_keys=True) + "\n"


def main(argv):
    store.initialize()
    document = render()
    if "--check" in argv:
        try:
            with open(FIXTURE, encoding="utf-8") as handle:
                current = handle.read()
        except OSError as error:
            print(f"missing fixture: {error}", file=sys.stderr)
            return 1
        if current != document:
            print(f"{FIXTURE} is stale; rerun scripts/export_jobs.py", file=sys.stderr)
            return 1
        print(f"{FIXTURE} is current")
        return 0
    os.makedirs(os.path.dirname(FIXTURE), exist_ok=True)
    with open(FIXTURE, "w", encoding="utf-8") as handle:
        handle.write(document)
    print(f"wrote {FIXTURE} ({len(document)} bytes)")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
