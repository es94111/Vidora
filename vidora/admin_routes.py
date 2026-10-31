"""HTTP adapter for the administrator API; every endpoint checks the signed session."""
import json
import os
import re
import tempfile
import urllib.parse

from . import access, activity, admin, alerts, auth, backups, costs, login_limits, membership, pricing_catalog, quality, rate_limits, search, sharing, store, updates

DEFAULT_MAX_UPLOAD_BYTES = 2 * 1024**3


def _size_label(value):
    for unit, factor in (("GiB", 1024**3), ("MiB", 1024**2), ("KiB", 1024)):
        if value >= factor:
            amount = value / factor
            return f"{amount:.0f} {unit}" if amount == int(amount) else f"{amount:.1f} {unit}"
    return f"{value} bytes"


def _max_upload_bytes():
    """Upload ceiling in bytes; a malformed override is a configuration error, not a bad request."""
    raw = os.environ.get("VIDORA_MAX_UPLOAD_BYTES", "").strip()
    if not raw:
        return DEFAULT_MAX_UPLOAD_BYTES
    try:
        value = int(raw)
    except ValueError:
        raise admin.AdminError(500, "VIDORA_MAX_UPLOAD_BYTES 設定無效，必須是整數字元數。") from None
    if value <= 0:
        raise admin.AdminError(500, "VIDORA_MAX_UPLOAD_BYTES 設定無效，必須大於 0。")
    return value


class AdminRoutes:
    def _admin_api(self, method, path, raw_query):
        suffix = path[len("/api/admin/"):].rstrip("/")
        transcription_upload = method == "POST" and re.fullmatch(r"services/[^/]+/test-transcription", suffix)
        keep_alive_after_upload = not self.close_connection
        if transcription_upload:
            self.close_connection = True
        user = auth.read_session(self._cookie(auth.COOKIE_NAME)) if auth.enabled() else None
        decision = self._rate_limit("admin", user["email"] if user else "ip:" + self._login_client_ip)
        if decision is None:
            return
        decision.release()
        if not user:
            return self._error(401, "管理後台需要使用已授權的 Google 帳號登入；本機免登入模式不開放後台。")
        suffix = path[len("/api/admin/"):].rstrip("/")
        activity_endpoint = method == "GET" and (suffix in {"activity", "export/activity"}
                                                 or re.fullmatch(r"activity/watch/[^/]+/events", suffix))
        capability = "exports.read" if activity_endpoint else access.endpoint_capability(method, suffix)
        if not access.role(user["email"]):
            return self._error(403, "此帳號未獲授權管理角色，請聯絡部署者。")
        if activity_endpoint and not membership.is_full_admin(user["email"]):
            return self._error(403, "只有完整管理員可以檢視使用者活動紀錄。")
        if capability and not access.can(user["email"], capability):
            return self._error(403, "目前管理角色無權執行此操作。")
        if method != "GET":
            if not self._require_same_origin():
                return
            if self.headers.get("Sec-Fetch-Site", "") not in {"", "same-origin", "none"}:
                return self._error(403, "跨來源修改要求已拒絕。")
            content_type = self.headers.get("Content-Type", "").split(";", 1)[0].strip().lower()
            if suffix == "backups/upload":
                if content_type not in {"application/octet-stream", "application/x-tar", "application/vnd.vidora.backup"}:
                    return self._error(415, "上傳備份檔必須是二進位檔案 (application/octet-stream)。")
            elif re.fullmatch(r"services/[^/]+/test-transcription", suffix):
                if content_type != "application/octet-stream":
                    self.close_connection = True
                    return self._error(415, "音訊樣本必須以 application/octet-stream 上傳。")
            elif content_type != "application/json":
                return self._error(415, "後台修改操作只接受 application/json。")
        if not capability:
            return self._error(404, "找不到後台路徑。")
        query = {key: values[0] for key, values in raw_query.items()}
        actor = user["email"]
        suffix = path[len("/api/admin/"):].rstrip("/")
        try:
            if method == "GET":
                return self._admin_get(suffix, query, actor)
            if method == "POST" and suffix == "backups/upload":
                return self._admin_upload_backup(actor)
            match = re.fullmatch(r"services/([^/]+)/test-transcription", suffix)
            if method == "POST" and match:
                return self._admin_test_transcription(
                    actor, urllib.parse.unquote(match[1]), keep_alive_after_upload
                )
            try:
                payload = self._body(limit=65536)
            except (ValueError, TypeError, json.JSONDecodeError):
                return self._error(400, "後台要求格式不正確。")
            return self._admin_write(method, suffix, payload, actor)
        except admin.AdminError as error:
            return self._error(error.status, error)
        except Exception as error:
            return self._error(500, error, internal=True)

    def _admin_get(self, suffix, query, actor):
        if suffix == "activity":
            return self._json(200, activity.list_records(actor, query))
        match = re.fullmatch(r"activity/watch/([^/]+)/events", suffix)
        if match:
            return self._json(200, activity.list_watch_events(actor, match[1], query))
        if suffix == "membership/settings":
            if not membership.is_full_admin(actor):
                raise admin.AdminError(403, "只有完整管理員可以檢視會員政策。")
            return self._json(200, membership.settings())
        match = re.fullmatch(r"users/([^/]+)/shares", suffix)
        if match:
            return self._json(200, {"shares": sharing.admin_list_shares(urllib.parse.unquote(match[1]), actor)})
        single = {"overview": admin.overview, "health": admin.health, "retention": admin.retention,
                  "login-rate-limit": login_limits.settings,
                  "api-rate-limits": rate_limits.settings, "updates": updates.status,
                  "transcription-retries": admin.transcription_retry_settings,
                  "web-search": search.settings}
        single.update({"alerts/settings": alerts.get_settings, "backups/settings": backups.get_settings, "budgets": costs.get_budgets})
        lists = {"users": admin.list_users, "services": admin.list_services, "keys": admin.list_keys,
                 "alerts": alerts.list_alerts, "backups": backups.list_backups, "pricing": costs.list_pricing}
        if suffix in single:
            result = single[suffix]()
            if suffix == "overview":
                result["services"] = access.public_services({"items": result.get("services", [])}, actor)["items"]
            return self._json(200, result)
        if suffix in lists:
            result = lists[suffix](query)
            if suffix == "services":
                result = access.public_services(result, actor)
            return self._json(200, access.redact_records(result, suffix, actor))
        if suffix == "pricing/catalog":
            return self._json(200, pricing_catalog.list_catalog(query))
        if suffix in {"usage", "errors", "audit", "jobs"}:
            return self._json(200, access.redact_records(admin.list_records(suffix, query), suffix, actor))
        if suffix == "costs":
            result = costs.report(query)
            if access.role(actor) == "viewer":
                for owner in result["owners"]:
                    owner["owner"] = access.masked_email(owner["owner"])
            if access.role(actor) != "admin":
                result.pop("budgets", None)
            return self._json(200, result)
        if suffix == "quality":
            return self._json(200, quality.report(query))
        match = re.fullmatch(r"backups/([^/]+)/download", suffix)
        if match:
            return self._admin_download_backup(actor, match[1])
        match = re.fullmatch(r"jobs/([^/]+)/logs", suffix)
        if match:
            return self._json(200, access.redact_records(admin.job_logs(match[1], query), "logs", actor))
        match = re.fullmatch(r"export/(usage|errors|audit|activity)", suffix)
        if match:
            body, total = (activity.export_csv(actor, query) if match[1] == "activity"
                           else admin.export_csv(actor, match[1], query))
            self.send_response(200)
            self.send_header("Content-Type", "text/csv; charset=utf-8")
            self.send_header("Content-Disposition", f'attachment; filename="vidora-{match[1]}.csv"')
            self.send_header("Cache-Control", "no-store")
            self.send_header("X-Content-Type-Options", "nosniff")
            self.send_header("X-Total-Count", str(total))
            self.send_header("X-Export-Limit", "10000")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        raise admin.AdminError(404, "找不到後台路徑。")

    def _admin_download_backup(self, actor, backup_id):
        with backups.download_backup(backup_id) as (path, filename):
            admin.audit(actor, "backup.download", backup_id)
            with path.open("rb") as stream:
                self.send_response(200)
                self.send_header("Content-Type", "application/octet-stream")
                self.send_header("Content-Disposition", f'attachment; filename="{filename}"')
                self.send_header("Content-Length", str(path.stat().st_size))
                self.send_header("Cache-Control", "no-store")
                self.send_header("X-Content-Type-Options", "nosniff")
                self.end_headers()
                try:
                    while chunk := stream.read(256 * 1024):
                        self.wfile.write(chunk)
                except (BrokenPipeError, ConnectionResetError, ConnectionAbortedError):
                    self.close_connection = True

    def _admin_upload_backup(self, actor):
        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            return self._error(400, "上傳要求缺少有效的 Content-Length。")
        if length <= 0:
            return self._error(400, "上傳備份檔案不可為空。")
        max_upload = _max_upload_bytes()
        if length > max_upload:
            return self._error(413, f"檔案超過上傳上限（{_size_label(max_upload)}）。")
        backup = backups.upload_backup(actor, self.rfile, length)
        return self._json(201, {"backup": backup})

    def _admin_test_transcription(self, actor, service_id, keep_alive_after_upload):
        from . import ai

        def reject(status, message):
            self.close_connection = True
            return self._error(status, message)

        extension = self.headers.get("X-Audio-Extension", "").strip().lower()
        if extension not in ai.GEMINI_AUDIO_TYPES:
            return reject(415, "不支援此音訊格式；請選擇 WAV、MP3、AIFF、AAC、OGG、FLAC、M4A、OPUS 或 WEBM。")
        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            return reject(400, "音訊上傳要求缺少有效的 Content-Length。")
        if length <= 0:
            return reject(400, "音訊樣本不可為空。")
        try:
            max_upload = _max_upload_bytes()
        except admin.AdminError:
            self.close_connection = True
            raise
        if length > max_upload:
            return reject(413, f"音訊樣本超過上傳上限（{_size_label(max_upload)}）。")
        audio_path = None
        body_complete = False
        try:
            store.DATA_DIR.mkdir(parents=True, exist_ok=True)
            with tempfile.NamedTemporaryFile(dir=store.DATA_DIR, suffix=extension, delete=False) as audio:
                audio_path = audio.name
                remaining = length
                while remaining:
                    chunk = self.rfile.read(min(256 * 1024, remaining))
                    if not chunk:
                        raise admin.AdminError(400, "音訊上傳資料不完整。")
                    audio.write(chunk)
                    remaining -= len(chunk)
            body_complete = True
            self.close_connection = not keep_alive_after_upload
            result = admin.test_transcription(actor, service_id, audio_path)
            return self._json(200, result)
        except Exception:
            if not body_complete:
                self.close_connection = True
            raise
        finally:
            if audio_path is not None:
                from pathlib import Path
                Path(audio_path).unlink(missing_ok=True)

    def _admin_write(self, method, suffix, payload, actor):
        if method == "POST" and suffix == "membership/settings":
            return self._json(200, membership.update_settings(actor, payload))
        match = re.fullmatch(r"users/([^/]+)/shares/([^/]+)/revoke", suffix)
        if method == "POST" and match:
            return self._json(200, sharing.admin_revoke_share(
                actor, urllib.parse.unquote(match[1]), urllib.parse.unquote(match[2]),
            ))
        if method == "POST" and suffix in {"updates/check", "updates/install"}:
            return self._json(202, updates.request_operation(actor, suffix.split("/")[1], payload))
        if method == "PUT" and suffix == "login-rate-limit":
            return self._json(200, login_limits.save_settings(actor, payload))
        if method == "PUT" and suffix == "api-rate-limits":
            return self._json(200, rate_limits.save_settings(actor, payload))
        if method == "PUT" and suffix == "web-search":
            return self._json(200, search.save_settings(actor, payload))
        if method == "PUT" and suffix == "transcription-retries":
            return self._json(200, admin.save_transcription_retry_settings(actor, payload))
        if method == "PUT" and suffix in {"alerts/settings", "backups/settings", "budgets"}:
            function = {"alerts/settings": alerts.save_settings, "backups/settings": backups.save_settings,
                        "budgets": costs.save_budgets}[suffix]
            return self._json(200, function(actor, payload))
        if method == "POST" and suffix == "backups":
            return self._json(202, {"backup": backups.start_backup(actor)})
        match = re.fullmatch(r"backups/([^/]+)/restore", suffix)
        if method == "POST" and match:
            return self._json(200, backups.restore_backup(actor, match[1], payload))
        if method == "POST" and suffix == "pricing":
            return self._json(201, {"price": costs.save_pricing(actor, payload)})
        if method == "POST" and suffix == "pricing/sync":
            result = pricing_catalog.sync(force=True)
            admin.audit(actor, "pricing.sync", "catalog",
                        f"status={result['status']} rows={result['row_count']}")
            return self._json(200, {"sync": result})
        match = re.fullmatch(r"(alerts|pricing|backups)/([^/]+)(/validate)?", suffix)
        if match:
            resource, identifier, action = match.groups()
            if method == "PUT" and resource == "alerts" and not action:
                return self._json(200, {"alert": alerts.acknowledge(actor, identifier, payload)})
            if method == "PUT" and resource == "pricing" and not action:
                return self._json(200, {"price": costs.save_pricing(actor, payload, identifier)})
            if method == "DELETE" and resource in {"backups", "pricing"} and not action:
                function = backups.delete_backup if resource == "backups" else costs.delete_pricing
                return self._json(200, function(actor, identifier))
            if method == "POST" and resource == "backups" and action:
                return self._json(200, {"backup": backups.validate_backup(actor, identifier)})
        if method == "POST" and suffix in {"users", "services", "keys"}:
            singular, function = {"users": ("user", admin.save_user), "services": ("service", admin.save_service), "keys": ("key", admin.save_key)}[suffix]
            return self._json(201, {singular: function(actor, payload)})
        if method == "PUT" and suffix == "retention":
            return self._json(200, admin.save_retention(actor, payload))
        if method == "PUT" and suffix == "transcription-retries":
            return self._json(200, admin.save_transcription_retry_settings(actor, payload))
        if method == "POST" and suffix == "retention/cleanup":
            return self._json(200, admin.cleanup(actor))
        match = re.fullmatch(r"(users|services|keys|errors)/([^/]+)", suffix)
        if method == "PUT" and match:
            resource, identifier = match.groups()
            identifier = urllib.parse.unquote(identifier)
            if resource == "errors":
                return self._json(200, admin.resolve_error(actor, identifier, payload.get("resolved")))
            singular, function = {"users": ("user", admin.save_user), "services": ("service", admin.save_service), "keys": ("key", admin.save_key)}[resource]
            return self._json(200, {singular: function(actor, payload, identifier)})
        if method == "DELETE" and match and match[1] in {"services", "keys"}:
            function = admin.delete_service if match[1] == "services" else admin.delete_key
            return self._json(200, function(actor, urllib.parse.unquote(match[2])))
        match = re.fullmatch(r"users/([^/]+)/revoke-sessions", suffix)
        if method == "POST" and match:
            return self._json(200, admin.revoke_user(actor, urllib.parse.unquote(match[1])))
        match = re.fullmatch(r"services/([^/]+)/test", suffix)
        if method == "POST" and match:
            return self._json(200, admin.test_service(actor, match[1]))
        if method == "POST" and suffix == "services/models":
            return self._json(200, admin.list_models(actor, payload))
        match = re.fullmatch(r"jobs/([^/]+)/(retry|cancel)", suffix)
        if method == "POST" and match:
            job_id, action = match.groups()
            job = store.get_processing_job(job_id)
            if not job:
                raise admin.AdminError(404, "找不到工作。")
            try:
                if action == "cancel":
                    if job["status"] not in {"queued", "running"}:
                        raise admin.AdminError(409, "只有等待或執行中的工作可取消。")
                    updated = store.request_job_cancel(job_id, owner=job["owner"])
                else:
                    updated = store.retry_processing_job(job_id, owner=job["owner"])
            except admin.AdminError:
                raise
            except ValueError as error:
                raise admin.AdminError(409, str(error)) from None
            admin.audit(actor, "job." + action, job_id, "owner=" + job["owner"])
            if action == "retry":
                from .server import _start_processing_job
                _start_processing_job(updated)
            # Never return params, checkpoints or a glossary from a different user's job.
            safe = {key: updated.get(key) for key in ("id", "owner", "video_id", "kind", "status", "step", "progress", "attempt")}
            return self._json(202 if action == "retry" else 200, {"job": safe})
        raise admin.AdminError(404, "找不到後台路徑。")
