"""有限併發的背景工作服務。

每個工作以執行權租約（lease）claim，執行中由 heartbeat 續約，寫回結果前
一律檢查租約與取消旗標；租約過期的工作由 reclaim 重新排入佇列，因此程序
重啟或 worker 卡住都不會讓工作永遠停在 running，過期的 worker 也無法覆寫
接手者的結果。
"""
import collections
import os
import socket
import threading
import traceback
import uuid

from . import admin, backups, store, usage
from .store import redact

ERROR_DETAIL_STAGE = "錯誤詳細資料"
ERROR_DETAIL_LEVEL = "detail"
ERROR_DETAIL_MESSAGE_LIMIT = 1500
ERROR_DETAIL_EXTRA_LIMIT = 9000
ERROR_DETAIL_TRACE_LIMIT = 4000


class JobCancelled(Exception):
    """The user asked the job to stop."""


class JobLeaseLost(Exception):
    """Another worker took over; this worker must stop writing."""


def _error_detail(error):
    """Full failure report: type and message, optional ``detail``, traceback tail.

    The store keeps only the head of an oversized event, so each part is capped
    here to keep the traceback's end (the actual failure site) within budget.
    """
    lines = [f"{type(error).__name__}: {str(error).strip()}"[:ERROR_DETAIL_MESSAGE_LIMIT]]
    extra = str(getattr(error, "detail", "") or "").strip()
    if extra:
        lines.append(extra[:ERROR_DETAIL_EXTRA_LIMIT])
    trace = "".join(traceback.format_exception(type(error), error, error.__traceback__)).strip()
    if len(trace) > ERROR_DETAIL_TRACE_LIMIT:
        trace = "…" + trace[-ERROR_DETAIL_TRACE_LIMIT:]
    lines.append(f"Traceback：\n{trace}")
    return "\n\n".join(lines)


def _int_env(name, default, minimum=1):
    try:
        return max(minimum, int(os.environ.get(name, default)))
    except (TypeError, ValueError):
        return default


def _lease_owner_alive(lease_owner):
    """True when the recorded worker may still be running.

    A lease owner looks like ``host:pid:token``. On this host we can check the
    process directly, which lets a restarted server reclaim its own orphaned
    jobs without waiting for the lease to expire.
    """
    parts = str(lease_owner or "").split(":")
    if len(parts) < 2 or not parts[1].isdigit():
        return False
    if parts[0] != socket.gethostname():
        return True  # another host may still be working; wait for the lease to expire
    pid = int(parts[1])
    if os.name == "nt":
        # os.kill(pid, 0) sends a console event on Windows instead of probing.
        import ctypes
        from ctypes import wintypes
        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        kernel.OpenProcess.argtypes = (wintypes.DWORD, wintypes.BOOL, wintypes.DWORD)
        kernel.OpenProcess.restype = wintypes.HANDLE
        kernel.GetExitCodeProcess.argtypes = (wintypes.HANDLE, ctypes.POINTER(wintypes.DWORD))
        kernel.GetExitCodeProcess.restype = wintypes.BOOL
        kernel.CloseHandle.argtypes = (wintypes.HANDLE,)
        handle = kernel.OpenProcess(0x1000, False, pid)
        if not handle:
            return ctypes.get_last_error() == 5  # access denied: conservatively alive
        try:
            code = wintypes.DWORD()
            return not kernel.GetExitCodeProcess(handle, ctypes.byref(code)) or code.value == 259
        finally:
            kernel.CloseHandle(handle)
    try:
        os.kill(pid, 0)
    except PermissionError:
        return True
    except (OSError, ValueError):
        return False
    return True


class JobContext:
    """Everything a job handler may touch while it holds the lease."""

    def __init__(self, service, job, lease_owner):
        self.service = service
        self.job = job
        self.job_id = job["id"]
        self.video_id = job["video_id"]
        self.kind = job.get("kind") or "pipeline"
        self.language = job.get("language") or ""
        self.auto_process = bool(job.get("auto_process"))
        self.glossary = list(job.get("glossary") or [])
        self.params = dict(job.get("params") or {})
        self.checkpoint = dict(job.get("checkpoint") or {})
        self.lease_owner = lease_owner
        self.step = str(job.get("step") or "")
        self.progress_value = int(job.get("progress") or 0)
        self.result_asset_id = job.get("result_asset_id")
        self.completed_job = None
        self.logger = service.logger
        self.heartbeat_stop = threading.Event()
        self._cancelled = False
        self._lease_lost = False
        self._checkpoint_lock = threading.Lock()

    @property
    def video(self):
        return store.get_video(self.video_id)

    def check(self):
        """Raise once the user cancelled the job or the lease moved on."""
        if self._lease_lost:
            raise JobLeaseLost("執行權已失效。")
        if self._cancelled or store.job_cancel_requested(self.job_id):
            self._cancelled = True
            raise JobCancelled("使用者取消工作。")

    def note(self, message, level="info"):
        text = redact(message)
        try:
            return store.add_job_event(self.job_id, text, level=level, stage=self.step)
        except Exception as error:  # logging must never break a job
            self.logger(f"Vidora job {self.job_id} log failed: {error}")
            return None

    def report(self, step=None, progress=None, message=None, level="info"):
        """Publish progress. Losing the lease here stops the job immediately."""
        self.check()
        if step is not None:
            self.step = str(step)[:200]
        if progress is not None:
            self.progress_value = min(100, max(0, int(progress)))
        updated = store.update_leased_job(self.job_id, self.lease_owner, {
            "step": self.step, "progress": self.progress_value,
        })
        if updated is None:
            self._lease_lost = True
            raise JobLeaseLost("執行權已失效。")
        if message:
            self.note(message, level=level)
        return updated

    def save_checkpoint(self, **values):
        """Persist stage results so a restart resumes instead of redoing work."""
        with self._checkpoint_lock:
            self.checkpoint.update(values)
            payload = dict(self.checkpoint)
        updated = store.save_job_checkpoint(self.job_id, self.lease_owner, payload)
        if updated is None:
            self._lease_lost = True
            raise JobLeaseLost("執行權已失效，停止保存進度。")
        return payload

    def drop_checkpoint(self, *names):
        """Forget the named stage results so they run again."""
        with self._checkpoint_lock:
            for name in names:
                self.checkpoint.pop(name, None)
            payload = dict(self.checkpoint)
        updated = store.save_job_checkpoint(self.job_id, self.lease_owner, payload)
        if updated is None:
            self._lease_lost = True
            raise JobLeaseLost("執行權已失效，停止保存進度。")
        return payload

    def mark_result(self, asset_id):
        self.result_asset_id = asset_id
        updated = store.update_leased_job(self.job_id, self.lease_owner, {
            "result_asset_id": asset_id,
        })
        if updated is None:
            self._lease_lost = True
            raise JobLeaseLost("執行權已失效。")
        return updated


class JobService:
    """A small in-process worker pool that drains the processing_jobs table."""

    def __init__(self, concurrency=None, lease_seconds=None, poll_seconds=None,
                 handlers=None, logger=print, name=None):
        self.concurrency = _int_env("VIDORA_JOB_CONCURRENCY", 2) if concurrency is None else max(1, int(concurrency))
        self.lease_seconds = (
            float(os.environ.get("VIDORA_JOB_LEASE_SECONDS", "120")) if lease_seconds is None else float(lease_seconds)
        )
        self.heartbeat_seconds = max(0.5, self.lease_seconds / 3.0)
        self.poll_seconds = (
            float(os.environ.get("VIDORA_JOB_POLL_SECONDS", "1.5")) if poll_seconds is None else float(poll_seconds)
        )
        self.handlers = dict(handlers or {})
        self.logger = logger
        self.lease_owner = f"{socket.gethostname()}:{os.getpid()}:{(name or uuid.uuid4().hex)[:12]}"
        self._pending = collections.deque()
        self._queued = set()
        self._lock = threading.Lock()
        self._wake = threading.Event()
        self._stop = threading.Event()
        self._threads = []
        self.started = False

    def register(self, kind, handler):
        self.handlers[str(kind)] = handler
        return handler

    def submit(self, job_id):
        with self._lock:
            if job_id in self._queued:
                return False
            self._queued.add(job_id)
            self._pending.append(job_id)
        self._wake.set()
        return True

    def _take_pending(self):
        with self._lock:
            if not self._pending:
                return None
            job_id = self._pending.popleft()
            self._queued.discard(job_id)
            return job_id

    def start(self, adopt_queued=True):
        if self.started:
            return self
        self.started = True
        self._stop.clear()
        if adopt_queued:
            self.reclaim()
            for job_id in store.queued_job_ids():
                self.submit(job_id)
        for index in range(self.concurrency):
            thread = threading.Thread(target=self._worker, name=f"vidora-worker-{index}", daemon=True)
            self._threads.append(thread)
            thread.start()
        reclaimer = threading.Thread(target=self._reclaimer, name="vidora-job-reclaimer", daemon=True)
        self._threads.append(reclaimer)
        reclaimer.start()
        return self

    def stop(self, timeout=5.0):
        self._stop.set()
        self._wake.set()
        for thread in self._threads:
            thread.join(timeout=timeout)
        self._threads = []
        self.started = False

    def reclaim(self, include_dead_workers=True):
        """Resubmit abandoned jobs; returns the ids that were requeued."""
        try:
            ids = list(store.reclaim_expired_jobs())
            if include_dead_workers:
                stale = [
                    job_id for job_id, owner in store.running_job_leases()
                    if not _lease_owner_alive(owner)
                ]
                if stale:
                    ids.extend(store.requeue_jobs(
                        stale, "原 worker 已結束，工作由新的 worker 接續。",
                    ))
        except Exception as error:
            self.logger(f"Vidora job reclaim failed: {redact(error)}")
            return []
        for job_id in ids:
            self.submit(job_id)
        return ids

    def pending_count(self):
        with self._lock:
            return len(self._pending)

    def _reclaimer(self):
        while not self._stop.wait(max(2.0, self.poll_seconds * 4)):
            self.reclaim()

    def _worker(self):
        while not self._stop.is_set():
            job_id = self._take_pending()
            if job_id is None:
                self._wake.wait(self.poll_seconds)
                self._wake.clear()
                continue
            if self._stop.is_set():
                break
            try:
                self.run_job(job_id)
            except Exception as error:
                self.logger(f"Vidora job {job_id} crashed: {redact(error)}")

    @backups.mutation_guard()
    def run_job(self, job_id):
        """Claim and run one job. Returns the final job row, or None if not claimable."""
        if backups.restore_intent():
            # An online restore is waiting for the snapshot barrier. Leave the job
            # queued so it survives the swap instead of racing the database swap.
            return None
        job = store.claim_processing_job(job_id, self.lease_owner, self.lease_seconds)
        if job is None:
            return None
        context = JobContext(self, job, self.lease_owner)
        heartbeat = threading.Thread(
            target=self._heartbeat, args=(context,), name=f"vidora-heartbeat-{job_id[:8]}", daemon=True,
        )
        heartbeat.start()
        try:
            handler = self.handlers.get(context.kind)
            if handler is None:
                raise RuntimeError(f"不支援的工作類型：{context.kind}")
            with usage.context(job["owner"], context.kind, context.video_id, job_id):
                handler(context)
            if context.completed_job is not None:
                finished = context.completed_job
            else:
                context.check()
                finished = store.finish_processing_job(
                    job_id, self.lease_owner, "completed", context.step or "處理完成",
                )
            if finished is not None:
                context.step = finished.get("step") or "處理完成"
                context.note("工作完成。")
        except JobCancelled:
            finished = store.finish_processing_job(job_id, self.lease_owner, "cancelled", "已取消", "使用者取消工作。")
            store.add_job_event(job_id, "工作已取消。", level="warn")
        except JobLeaseLost:
            finished = None
            store.add_job_event(job_id, "執行權已失效，停止寫回結果。", level="warn")
        except Exception as error:
            try:
                redact_failure = admin.credential_redactor()
            except Exception:
                redact_failure = lambda value: "無法安全產生錯誤詳細資料；請檢查資料庫與金鑰加密設定。"
            message = redact_failure(str(error).strip() or "背景工作失敗。")[:2000]
            if store.job_cancel_requested(job_id):
                finished = store.finish_processing_job(
                    job_id, self.lease_owner, "cancelled", "已取消", "使用者取消工作。",
                )
                store.add_job_event(job_id, f"已取消；停止前的訊息：{message}", level="warn")
            else:
                finished = store.finish_processing_job(job_id, self.lease_owner, "failed", "處理失敗", message)
                store.add_job_event(job_id, message, level="error")
                store.add_job_event(
                    job_id, redact_failure(_error_detail(error)), level=ERROR_DETAIL_LEVEL,
                    stage=ERROR_DETAIL_STAGE, max_bytes=store.MAX_JOB_DETAIL_BYTES,
                )
                try:
                    admin.record_error("job", f"背景工作失敗（{type(error).__name__}）；詳細資料請查看該工作的日誌。",
                                       owner=job["owner"], operation=context.kind, job_id=job_id, video_id=context.video_id)
                except Exception:
                    self.logger(f"Vidora job {job_id}: unable to record service error.")
                self.logger(f"Vidora processing job {job_id} failed: {message}")
        finally:
            context._lease_lost = True
            context.heartbeat_stop.set()
            heartbeat.join()
        return finished

    def _heartbeat(self, context):
        while not context._lease_lost:
            if context.heartbeat_stop.wait(self.heartbeat_seconds) or self._stop.is_set():
                return
            if context._lease_lost:
                return
            try:
                alive = store.heartbeat_processing_job(context.job_id, self.lease_owner, self.lease_seconds)
                if not alive:
                    context._lease_lost = True
                    return
                if store.job_cancel_requested(context.job_id):
                    context._cancelled = True
                    return
            except Exception as error:
                self.logger(f"Vidora job {context.job_id} heartbeat failed: {redact(error)}")
