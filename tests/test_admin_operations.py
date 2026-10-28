"""Integrated operations routes, permissions and backup/application boundaries."""
import io
import json
import os
import threading
import uuid
import zipfile
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

from vidora import admin, admin_routes, alerts, backups, jobs, media, server, storage, store, usage
from vidora.admin_routes import AdminRoutes

from .test_admin import ADMIN, OWNER, AdminApiTestCase, AdminStoreTestCase
from .test_admin_roles import OPERATOR, ROLES, VIEWER
from .test_admin_usage import PROVIDER


class OperationsApiTests(AdminApiTestCase):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, ROLES)
        patcher.start()
        self.addCleanup(patcher.stop)

    def seed_alert(self):
        self.seed_usage(status="error")
        alerts.save_settings(ADMIN, {"failure_min_samples": 1})
        alerts.evaluate()
        return alerts.list_alerts()["items"][0]

    def test_new_routes_revalidate_authentication_and_capabilities(self):
        reads = ["alerts", "alerts/settings", "backups", "backups/settings", "backups/missing/download",
                 "costs", "quality", "pricing", "budgets"]
        writes = [("PUT", "alerts/settings"), ("PUT", "alerts/missing"),
                  ("PUT", "backups/settings"), ("POST", "backups"),
                  ("POST", "backups/upload"),
                  ("POST", "backups/missing/validate"), ("POST", "backups/missing/restore"),
                  ("DELETE", "backups/missing"),
                  ("POST", "pricing"), ("PUT", "pricing/missing"),
                  ("DELETE", "pricing/missing"), ("PUT", "budgets")]
        for email, expected in ((None, 401), (OWNER, 403)):
            for suffix in reads:
                self.assertEqual(self.api("GET", "/api/admin/" + suffix, email=email)[0], expected, suffix)
            for method, suffix in writes:
                self.assertEqual(self.api(method, "/api/admin/" + suffix, {}, email=email)[0], expected, suffix)
        for email in (OPERATOR, VIEWER):
            for suffix in ("alerts", "costs", "quality"):
                self.assertEqual(self.api("GET", "/api/admin/" + suffix, email=email)[0], 200, suffix)
            for suffix in reads:
                if suffix not in {"alerts", "costs", "quality"}:
                    self.assertEqual(self.api("GET", "/api/admin/" + suffix, email=email)[0], 403, suffix)
            for method, suffix in writes:
                if suffix != "alerts/missing" or email == VIEWER:
                    self.assertEqual(self.api(method, "/api/admin/" + suffix, {}, email=email)[0], 403, suffix)
        self.assertEqual(self.api("POST", "/api/admin/backups/restore", {})[0], 404)

    def test_new_mutations_keep_origin_json_and_body_validation(self):
        for method, suffix in (("PUT", "alerts/settings"), ("POST", "backups"), ("PUT", "budgets"),
                               ("POST", "pricing"), ("DELETE", "backups/missing")):
            path = "/api/admin/" + suffix
            self.assertEqual(self.api(method, path, {}, headers={"Origin": "https://foreign.example"})[0], 403)
            self.assertEqual(self.api(method, path, {}, headers={"Sec-Fetch-Site": "cross-site"})[0], 403)
            self.assertEqual(self.api(method, path, {}, headers={"Content-Type": "text/plain"})[0], 415)
            self.assertEqual(self.api(method, path, [])[0], 400)
            self.assertEqual(self.api(method, path, raw=b"{" + b" " * 65536)[0], 400)
        self.assertEqual(backups.list_backups()["total"], 0)

    def test_backup_creation_errors_are_not_reported_as_invalid_requests(self):
        for error in (ValueError("archive configuration failed"), TypeError("invalid archive state")):
            with self.subTest(error=type(error).__name__), mock.patch.object(backups, "start_backup", side_effect=error):
                status, result = self.api("POST", "/api/admin/backups", {})
            self.assertEqual(status, 500, result)
            self.assertNotEqual(result.get("error"), "後台要求格式不正確。")
            self.assertEqual(result.get("error"), str(error))
            self.assertTrue(result.get("error_id"))

    def test_alert_secrets_acknowledgement_and_viewer_projection(self):
        url = "https://hooks.example.test/private-receiver"
        self.assertEqual(self.api("PUT", "/api/admin/alerts/settings", {"webhook_url": url})[0], 200)
        status, settings = self.api("PUT", "/api/admin/alerts/settings", {"cooldown_minutes": 15})
        self.assertEqual(status, 200)
        self.assertTrue(settings["webhook_url_configured"])
        for data in (settings, self.api("GET", "/api/admin/alerts/settings")[1]):
            self.assertNotIn(url, json.dumps(data))
            self.assertNotIn("webhook_url", data)
        with store.connect() as db:
            self.assertEqual(json.loads(db.execute("SELECT payload FROM alert_settings").fetchone()[0])["webhook_url"], url)
        row = self.seed_alert()
        self.assertEqual(self.api("PUT", "/api/admin/alerts/" + row["id"], {}, email=OPERATOR)[0], 200)
        self.assertEqual(self.api("PUT", "/api/admin/alerts/" + row["id"], {}, email=VIEWER)[0], 403)
        with store.connect() as db:
            db.execute("UPDATE admin_alerts SET title=?,message=?,metadata=?,dedup_key=? WHERE id=?",
                       (OWNER, OWNER, json.dumps({"owner": OWNER}), OWNER, row["id"]))
        status, result = self.api("GET", "/api/admin/alerts?acknowledged=1&active=1", email=VIEWER)
        self.assertEqual(status, 200)
        self.assertEqual(result["total"], 1)
        self.assertNotIn(OWNER, json.dumps(result))
        self.assertNotIn(OPERATOR, json.dumps(result))
        self.assertNotIn("metadata", result["items"][0])
        self.assertNotIn("dedup_key", result["items"][0])

    def test_prices_budgets_cost_snapshots_quality_and_redaction(self):
        payload = {"service_id": PROVIDER["service_id"], "model": PROVIDER["model"],
                   "input_usd_per_million": "1.25", "output_usd_per_million": "2"}
        status, result = self.api("POST", "/api/admin/pricing", payload)
        self.assertEqual(status, 201, result)
        identifier = result["price"]["id"]
        self.assertEqual(self.api("GET", "/api/admin/pricing?limit=1&offset=0")[1]["total"], 1)
        budget = {"global_usd": "0.5", "per_owner_usd": {OWNER: "0.25"}, "warn_percent": "80"}
        self.assertEqual(self.api("PUT", "/api/admin/budgets", budget)[0], 200)
        with usage.context(OWNER):
            usage.call(PROVIDER, "chat", lambda: {"usage": {"input_tokens": 1000000, "output_tokens": 0}})
        self.assertEqual(self.api("PUT", "/api/admin/pricing/" + identifier, {"input_usd_per_million": "9"})[0], 200)
        self.assertEqual(self.api("DELETE", "/api/admin/pricing/" + identifier)[0], 200)
        report = self.api("GET", "/api/admin/costs")[1]
        self.assertEqual(report["totals"]["estimated_usd"], "1.250000")
        self.assertTrue(report["totals"]["budget"]["exceeded"])
        self.assertEqual(report["budgets"]["enforcement"], "warn_only")
        for email in (VIEWER, OPERATOR):
            result = self.api("GET", "/api/admin/costs", email=email)[1]
            self.assertNotIn("budgets", result)
            if email == VIEWER:
                self.assertNotIn(OWNER, json.dumps(result))
        quality = self.api("GET", "/api/admin/quality")[1]
        self.assertEqual(quality["items"][0]["success_rate"], 1)
        self.assertEqual(quality["timezone"], "UTC")
        for query in ("start=2026-01-01&end=2026-05-01", "start=not-a-date", "kind=unknown"):
            self.assertEqual(self.api("GET", "/api/admin/quality?" + query)[0], 400)
        self.assertEqual(self.api("GET", "/api/admin/costs?month=2026-13")[0], 400)

    def test_backup_http_roundtrip_and_all_backup_writes_bypass_outer_activity(self):
        (self.data_dir / "media").mkdir()
        (self.data_dir / "media" / "sample.bin").write_bytes(b"private media")
        original = AdminRoutes._admin_write
        seen = []

        def dispatch(handler, method, suffix, payload, actor):
            if suffix == "backups" or suffix.startswith("backups/"):
                key = str(store.DATA_DIR.resolve())
                self.assertNotIn(key, getattr(backups._LOCAL, "activity", {}))
                seen.append((method, suffix))
            return original(handler, method, suffix, payload, actor)

        with mock.patch.object(AdminRoutes, "_admin_write", dispatch):
            self.assertEqual(self.api("PUT", "/api/admin/backups/settings", {"retain_count": 2})[0], 200)
            status, result = self.api("POST", "/api/admin/backups", {})
            self.assertEqual(status, 202, result)
            identifier = result["backup"]["id"]
            backups.wait_for_worker()
            status, result = self.api("POST", f"/api/admin/backups/{identifier}/validate", {})
            self.assertEqual(status, 200, result)
            self.assertEqual(result["backup"]["status"], "complete")
            status, headers, body = self.raw_request("GET", f"/api/admin/backups/{identifier}/download")
            self.assertEqual(status, 200)
            self.assertEqual(headers["Content-Type"], "application/octet-stream")
            self.assertEqual(int(headers["Content-Length"]), len(body))
            self.assertEqual(headers["Cache-Control"], "no-store")
            self.assertEqual(headers["X-Content-Type-Options"], "nosniff")
            self.assertIn(identifier + ".vdb", headers["Content-Disposition"])
            from vidora import archive_crypto
            import tarfile
            downloaded = self.data_dir / "downloaded.vdb"
            downloaded.write_bytes(body)
            with archive_crypto.decrypted_reader(downloaded, backups.HARD_BYTES) as stream, tarfile.open(fileobj=stream, mode="r|gz") as archive:
                members = {info.name: archive.extractfile(info).read() for info in archive}
            self.assertEqual(members["media/sample.bin"], b"private media")
            self.assertEqual(self.api("DELETE", f"/api/admin/backups/{identifier}")[0], 200)
        self.assertEqual(len(seen), 4)
        self.assertEqual(self.api("GET", "/api/admin/backups?limit=1&offset=0")[1]["total"], 0)

    def test_backup_upload_and_restore_http_flow(self):
        (self.data_dir / "media").mkdir(parents=True, exist_ok=True)
        sample_path = self.data_dir / "media" / "sample.bin"
        sample_path.write_bytes(b"private media")

        # 1. Create a baseline backup and download it
        status, result = self.api("POST", "/api/admin/backups", {})
        self.assertEqual(status, 202)
        original_id = result["backup"]["id"]
        backups.wait_for_worker()
        status, headers, body = self.raw_request("GET", f"/api/admin/backups/{original_id}/download")
        self.assertEqual(status, 200)

        # 2. Upload invalid content types
        status, result = self.api("POST", "/api/admin/backups/upload", {}, headers={"Content-Type": "application/json"})
        self.assertEqual(status, 415)

        # 3. Upload empty body
        status, result = self.api("POST", "/api/admin/backups/upload", raw=b"", headers={"Content-Type": "application/octet-stream"})
        self.assertEqual(status, 400)

        # 4. Upload corrupt archive
        status, result = self.api("POST", "/api/admin/backups/upload", raw=b"corrupt-vdb", headers={"Content-Type": "application/octet-stream"})
        self.assertEqual(status, 400)

        # 5. Upload valid archive
        status, result = self.api("POST", "/api/admin/backups/upload", raw=body, headers={"Content-Type": "application/octet-stream"})
        self.assertEqual(status, 201)
        uploaded_id = result["backup"]["id"]
        self.assertEqual(result["backup"]["status"], "complete")

        # 6. Change database and media
        sample_path.write_bytes(b"tampered-media-content")
        with store.connect() as db:
            db.execute("INSERT INTO videos(id,title,settings_json,created_at,media_key,owner) VALUES('temp-vid','T','{}','now','temp-key','local')")

        # 7. Restore validation errors
        status, result = self.api("POST", f"/api/admin/backups/{uploaded_id}/restore", {})
        self.assertEqual(status, 400)
        status, result = self.api("POST", f"/api/admin/backups/{uploaded_id}/restore", {"confirm": "WRONG", "acknowledge_separate_secrets": True})
        self.assertEqual(status, 400)
        status, result = self.api("POST", f"/api/admin/backups/{uploaded_id}/restore", {"confirm": "RESTORE", "acknowledge_separate_secrets": False})
        self.assertEqual(status, 400)
        status, result = self.api("POST", "/api/admin/backups/invalid-id/restore", {"confirm": "RESTORE", "acknowledge_separate_secrets": True})
        self.assertEqual(status, 400)
        status, result = self.api("POST", f"/api/admin/backups/{uuid.uuid4()}/restore", {"confirm": "RESTORE", "acknowledge_separate_secrets": True})
        self.assertEqual(status, 404)

        # 8. Restore active processing jobs guard (409)
        with mock.patch.object(store, "list_processing_jobs", return_value=[{"id": "active-job-1", "status": "running"}]):
            status, result = self.api("POST", f"/api/admin/backups/{uploaded_id}/restore", {"confirm": "RESTORE", "acknowledge_separate_secrets": True})
            self.assertEqual(status, 409)

        # 9. Successful online restore
        status, result = self.api("POST", f"/api/admin/backups/{uploaded_id}/restore", {"confirm": "RESTORE", "acknowledge_separate_secrets": True})
        self.assertEqual(status, 200)
        self.assertTrue(result["restored"])
        self.assertIn("rollback_directory", result)

        # Verify media and database are restored
        self.assertEqual(sample_path.read_bytes(), b"private media")
        with store.connect() as db:
            self.assertIsNone(db.execute("SELECT id FROM videos WHERE id='temp-vid'").fetchone())

    def test_backup_upload_limit_configuration_and_messages(self):
        self.assertEqual(admin_routes._max_upload_bytes(), 2 * 1024**3)
        for value, expected in ((2 * 1024**3, "2 GiB"), (3 * 512 * 1024**2, "1.5 GiB"),
                                (1024**2, "1 MiB"), (512, "512 bytes")):
            self.assertEqual(admin_routes._size_label(value), expected)
        with mock.patch.dict(os.environ, {"VIDORA_MAX_UPLOAD_BYTES": "   "}):
            self.assertEqual(admin_routes._max_upload_bytes(), 2 * 1024**3)
        for value in ("not-a-number", "0", "-5"):
            with mock.patch.dict(os.environ, {"VIDORA_MAX_UPLOAD_BYTES": value}):
                with self.assertRaises(admin.AdminError) as ctx:
                    admin_routes._max_upload_bytes()
                self.assertEqual(ctx.exception.status, 500)

        headers = {"Content-Type": "application/octet-stream"}
        with mock.patch.dict(os.environ, {"VIDORA_MAX_UPLOAD_BYTES": "not-a-number"}):
            status, result = self.api("POST", "/api/admin/backups/upload", raw=b"VDBA-payload", headers=headers)
        self.assertEqual(status, 500)
        self.assertIn("VIDORA_MAX_UPLOAD_BYTES", result["error"])
        with mock.patch.dict(os.environ, {"VIDORA_MAX_UPLOAD_BYTES": "1024"}):
            status, result = self.api("POST", "/api/admin/backups/upload", raw=b"VDBA" * 1024, headers=headers)
        self.assertEqual(status, 413)
        self.assertIn("1 KiB", result["error"])
        self.assertNotIn("0 GB", result["error"])
        self.assertFalse(list((self.data_dir / "admin-backups").glob(".partial-*")))


class OperationsBoundaryTests(AdminStoreTestCase):
    def test_download_context_spans_headers_audit_and_every_stream_chunk(self):
        content = b"x" * (256 * 1024 + 10)
        archive = self.data_dir / "download.zip"
        archive.write_bytes(content)
        active, writes = [], []

        @contextmanager
        def download(identifier):
            active.append(identifier)
            try:
                yield archive, "download.zip"
            finally:
                active.clear()

        def check(*_args):
            self.assertEqual(active, ["backup-id"])

        def write(chunk):
            check()
            writes.append(chunk)

        handler = SimpleNamespace(send_response=check, send_header=check, end_headers=check,
                                  wfile=SimpleNamespace(write=write))
        with mock.patch.object(backups, "download_backup", download), mock.patch.object(admin, "audit", side_effect=check):
            AdminRoutes._admin_download_backup(handler, ADMIN, "backup-id")
        self.assertEqual(active, [])
        self.assertEqual([len(chunk) for chunk in writes], [256 * 1024, 10])
        self.assertEqual(b"".join(writes), content)

    def test_backup_waits_across_media_file_and_database_reference_switch(self):
        root = self.data_dir / "media"
        backend = storage.LocalMediaStorage(root)
        video = store.create_video("switch", owner=OWNER)
        source = self.make_source(b"new media")
        saved, release, snapshot_started = threading.Event(), threading.Event(), threading.Event()
        original_save, original_activity = backend.save, backups._activity

        def save(*args):
            result = original_save(*args)
            saved.set()
            if not release.wait(5):
                raise TimeoutError("test media writer did not resume")
            return result

        @contextmanager
        def activity(exclusive=False, timeout=None):
            if exclusive:
                snapshot_started.set()
            with original_activity(exclusive, timeout=timeout):
                yield

        with mock.patch.object(backend, "save", save), mock.patch.object(backups, "_activity", activity):
            with ThreadPoolExecutor(max_workers=2) as pool:
                writer = pool.submit(media.switch_media, backend, video["id"], source, "clip.mp4", "video/mp4")
                snapshot = None
                try:
                    self.assertTrue(saved.wait(3))
                    snapshot = pool.submit(backups.create_backup, ADMIN)
                    self.assertTrue(snapshot_started.wait(3))
                    self.assertFalse(snapshot.done(), "snapshot must wait beyond the individual file save")
                finally:
                    release.set()
                updated = writer.result(timeout=5)
                row = snapshot.result(timeout=10)
        from vidora import archive_crypto
        import tarfile
        with backups.download_backup(row["id"]) as (path, _name), archive_crypto.decrypted_reader(path, backups.HARD_BYTES) as stream, tarfile.open(fileobj=stream, mode="r|gz") as archive:
            members = {info.name: archive.extractfile(info).read() for info in archive}
            self.assertEqual(members["media/" + updated["media_key"]], b"new media")
        self.assertEqual(backups.validate_backup(ADMIN, row["id"])["status"], "complete")

    def test_job_guard_allows_heartbeat_while_snapshot_waits_and_drains_worker(self):
        video = store.create_video("job", owner=OWNER)
        job = store.create_processing_job(video["id"], owner=OWNER)
        started, release, heartbeat, snapshot_started = (threading.Event() for _ in range(4))
        original_heartbeat, original_activity = store.heartbeat_processing_job, backups._activity

        def handle(context):
            started.set()
            if not release.wait(6):
                raise TimeoutError("test job did not resume")
            context.note("drained")

        def beat(*args):
            result = original_heartbeat(*args)
            heartbeat.set()
            return result

        @contextmanager
        def activity(exclusive=False, timeout=None):
            if exclusive:
                snapshot_started.set()
            with original_activity(exclusive, timeout=timeout):
                yield

        service = jobs.JobService(concurrency=1, lease_seconds=1.5, handlers={job["kind"]: handle})
        with mock.patch.object(store, "heartbeat_processing_job", beat), mock.patch.object(backups, "_activity", activity):
            with ThreadPoolExecutor(max_workers=2) as pool:
                writer = pool.submit(service.run_job, job["id"])
                snapshot = None
                try:
                    self.assertTrue(started.wait(3))
                    snapshot = pool.submit(backups.create_backup, ADMIN)
                    self.assertTrue(snapshot_started.wait(3))
                    self.assertTrue(heartbeat.wait(3), "heartbeat must not deadlock behind pending snapshot")
                    self.assertFalse(snapshot.done())
                finally:
                    release.set()
                self.assertEqual(writer.result(timeout=5)["status"], "completed")
                self.assertEqual(snapshot.result(timeout=10)["status"], "complete")
        self.assertFalse(any(thread.name == "vidora-heartbeat-" + job["id"][:8] for thread in threading.enumerate()))

    def test_maintenance_failures_are_isolated_and_backup_has_no_outer_activity(self):
        def tick():
            self.assertNotIn(str(store.DATA_DIR.resolve()), getattr(backups._LOCAL, "activity", {}))
        with mock.patch.object(admin, "cleanup", side_effect=RuntimeError), \
                mock.patch.object(alerts, "tick", side_effect=RuntimeError) as alert, \
                mock.patch.object(backups, "tick", side_effect=tick) as backup, mock.patch("builtins.print"):
            admin.maintenance_tick()
        alert.assert_called_once_with()
        backup.assert_called_once_with()

    def test_server_lifecycle_lock_remains_held_until_all_cleanup_and_on_start_failure(self):
        for failure in ("start", "maintenance", "serve", None):
            events = []
            httpd, service = mock.Mock(), mock.Mock()
            stop, thread = threading.Event(), mock.Mock()
            service.concurrency, service.lease_seconds = 1, 60

            def locked(label):
                self.assertGreater(getattr(backups._LOCAL, "held", {}).get(str(store.DATA_DIR.resolve()) + "server", 0), 0)
                events.append(label)

            def start():
                locked("start")
                if failure == "start":
                    raise RuntimeError("startup")

            def maintenance():
                locked("maintenance")
                if failure == "maintenance":
                    raise RuntimeError("maintenance startup")
                return stop, thread

            def serve():
                locked("serve")
                if failure == "serve":
                    raise RuntimeError("serve failure")

            service.start.side_effect = start
            service.stop.side_effect = lambda **kwargs: (self.assertIsNone(kwargs["timeout"]), locked("jobs-drained"))
            httpd.serve_forever.side_effect = serve
            httpd.server_close.side_effect = lambda: locked("requests-drained")
            thread.join.side_effect = lambda: (self.assertTrue(stop.is_set()), locked("maintenance-drained"))
            with mock.patch.dict(os.environ, {"VIDORA_TURNSTILE_ENABLED": "0"}), \
                    mock.patch.object(server, "VidoraHTTPServer", return_value=httpd), \
                    mock.patch.object(server, "job_service", return_value=service), \
                    mock.patch.object(admin, "start_maintenance", side_effect=maintenance), mock.patch("builtins.print"):
                if failure:
                    with self.assertRaises(RuntimeError):
                        server.main()
                else:
                    server.main()
            with backups.server_guard():
                pass
            self.assertLess(events.index("requests-drained"), events.index("jobs-drained"))
            if failure not in {"start", "maintenance"}:
                self.assertLess(events.index("jobs-drained"), events.index("maintenance-drained"))
        self.assertFalse(server.VidoraHTTPServer.daemon_threads)
        self.assertTrue(server.VidoraHTTPServer.block_on_close)

    def test_server_startup_recovers_an_interrupted_restore_before_initializing(self):
        events = []
        httpd, service, stop, thread = mock.Mock(), mock.Mock(), threading.Event(), mock.Mock()
        service.concurrency, service.lease_seconds = 1, 60
        thread.join.side_effect = lambda: None
        initialize = server.store.initialize

        def recover(**kwargs):
            events.append(("recover", kwargs["actor"]))
            return {"recovered": True, "restored": ["media"], "rollback_directory": "restore-rollback-1"}

        def initialize_and_record():
            events.append(("initialize", None))
            initialize()

        with mock.patch.dict(os.environ, {"VIDORA_TURNSTILE_ENABLED": "0"}), \
                mock.patch.object(server, "VidoraHTTPServer", return_value=httpd), \
                mock.patch.object(server, "job_service", return_value=service), \
                mock.patch.object(server.restore, "recover_pending", side_effect=recover), \
                mock.patch.object(server.store, "initialize", side_effect=initialize_and_record), \
                mock.patch.object(admin, "sync_users"), \
                mock.patch.object(admin, "start_maintenance", return_value=(stop, thread)), \
                mock.patch("builtins.print") as printer:
            server.main()
        self.assertLess(events.index(("recover", "server-startup")), events.index(("initialize", None)))
        self.assertTrue(any("Recovered an interrupted restore: media." in str(call) for call in printer.call_args_list))
