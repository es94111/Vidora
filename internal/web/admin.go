package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/alerts"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/costs"
	"github.com/es94111/vidora/internal/db"

	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
)

const (
	adminJSONLimit      = 65536
	adminLimitsDocLimit = 1048576
	adminAuthMessage    = "管理後台需要使用已授權的 Google 帳號登入；本機免登入模式不開放後台。"
	adminRoleMessage    = "此帳號未獲授權管理角色，請聯絡部署者。"
	adminDeniedMessage  = "目前管理角色無權執行此操作。"
	adminPathMessage    = "找不到後台路徑。"
	adminBodyMessage    = "後台要求格式不正確。"
	adminJSONMessage    = "後台修改操作只接受 application/json。"

	adminActivityMessage      = "只有完整管理員可以檢視使用者活動紀錄。"
	adminUploadMessage        = "上傳備份檔必須是二進位檔案 (application/octet-stream)。"
	adminCoolifyBackupMessage = "PostgreSQL 請在 Coolify 專案的 Backups 管理資料庫與影片資料卷備份。舊 .vdb 可還原到獨立的 SQLite 環境。"
	adminAudioMessage         = "音訊樣本必須以 application/octet-stream 上傳。"
	adminNotReadyMessage      = "管理資料庫尚未就緒。"
	adminReadingTTSSuffix     = "reading-tts"

	// activityPageSize is the page ceiling for the record views; the CSV
	// exports raise it to 10000 themselves.
	activityPageSize = 100
)

var (
	adminUserPattern           = regexp.MustCompile(`^users/([^/]+)$`)
	adminUserSessionsPattern   = regexp.MustCompile(`^users/([^/]+)/revoke-sessions$`)
	adminServicePattern        = regexp.MustCompile(`^services/([^/]+)$`)
	adminServiceTestPattern    = regexp.MustCompile(`^services/([^/]+)/test$`)
	adminKeyPattern            = regexp.MustCompile(`^keys/([^/]+)$`)
	adminErrorPattern          = regexp.MustCompile(`^errors/([^/]+)$`)
	adminJobLogsPattern        = regexp.MustCompile(`^jobs/([^/]+)/logs$`)
	adminExportPattern         = regexp.MustCompile(`^export/(usage|errors|audit|activity)$`)
	adminWatchEventsPattern    = regexp.MustCompile(`^activity/watch/([^/]+)/events$`)
	adminUserSharesPattern     = regexp.MustCompile(`^users/([^/]+)/shares$`)
	adminShareRevokePattern    = regexp.MustCompile(`^users/([^/]+)/shares/([^/]+)/revoke$`)
	adminTranscriptionUpload   = regexp.MustCompile(`^services/[^/]+/test-transcription$`)
	adminBackupItemPattern     = regexp.MustCompile(`^backups/([^/]+)$`)
	adminBackupActionPattern   = regexp.MustCompile(`^backups/([^/]+)/(restore|validate)$`)
	adminBackupDownloadPattern = regexp.MustCompile(`^backups/([^/]+)/download$`)
	adminBackupSecretsPattern  = regexp.MustCompile(`^backups/secrets-manifest$`)
	adminBackupCheckPattern    = regexp.MustCompile(`^backups/secrets-manifest/check$`)
	adminJobActionPattern      = regexp.MustCompile(`^jobs/([^/]+)/(retry|cancel)$`)
	adminAlertPattern          = regexp.MustCompile(`^alerts/([^/]+)$`)
	adminPricePattern          = regexp.MustCompile(`^pricing/([^/]+)$`)
)

// adminAPI is the adapter between net/http and the admin service. Every route
// is default-deny: a request without a verified session, a management role or
// the mapped capability never reaches the service.
func (s *Server) adminAPI(w http.ResponseWriter, r *http.Request) {
	suffix := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/admin/"), "/")
	var user *auth.Session
	if principal := principalOf(r); principal != nil {
		// /api/v1/admin: a verified admin-scoped API credential. The checks
		// below (deployment role, capability, full-admin gates) still apply.
		user = principal.session()
	} else if s.sessions != nil && s.sessions.Enabled() {
		if cookie, err := r.Cookie(auth.CookieName); err == nil {
			verified, err := s.sessions.ReadSession(r.Context(), cookie.Value)
			if err != nil {
				s.logger.Error("讀取管理階段失敗", "error", err)
				s.writeError(w, http.StatusInternalServerError, MessageInternal)
				return
			}
			user = verified
		}
	}

	_, loginIP, _, _ := RequestInfo(r)
	key := "ip:" + loginIP
	if user != nil {
		key = user.Email
	}
	decision, admitted := s.admitRequest(w, r, "admin", key)
	if !admitted {
		return
	}
	// 並發槽必須等請求處理完才釋放；立即釋放等於沒限。
	defer decision.Release()

	if user == nil {
		s.writeError(w, http.StatusUnauthorized, adminAuthMessage)
		return
	}
	if askPromptAdminSuffix(suffix) || suffix == adminReadingTTSSuffix {
		w.Header().Set("Cache-Control", "no-store")
	}
	activityEndpoint := r.Method == http.MethodGet && (suffix == "activity" || suffix == "export/activity" ||
		adminWatchEventsPattern.MatchString(suffix))
	capability := access.EndpointCapability(r.Method, suffix)
	if activityEndpoint {
		capability = "exports.read"
	}
	actor := user.Email
	if access.Role(actor) == "" {
		s.writeError(w, http.StatusForbidden, adminRoleMessage)
		return
	}
	if activityEndpoint && s.admin != nil && s.admin.Store != nil &&
		!account.IsFullAdmin(r.Context(), s.admin.Store, actor) {
		s.writeError(w, http.StatusForbidden, adminActivityMessage)
		return
	}
	if capability != "" && !access.Can(actor, capability) {
		s.writeError(w, http.StatusForbidden, adminDeniedMessage)
		return
	}
	if r.Method != http.MethodGet {
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			s.writeError(w, http.StatusForbidden, MessageCrossOrigin)
			return
		}
		contentType := strings.ToLower(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]))
		switch {
		case suffix == "backups/upload":
			if contentType != "application/octet-stream" && contentType != "application/x-tar" &&
				contentType != "application/vnd.vidora.backup" {
				s.writeError(w, http.StatusUnsupportedMediaType, adminUploadMessage)
				return
			}
		case adminTranscriptionUpload.MatchString(suffix):
			if contentType != "application/octet-stream" {
				s.writeError(w, http.StatusUnsupportedMediaType, adminAudioMessage)
				return
			}
		case contentType != "application/json":
			s.writeError(w, http.StatusUnsupportedMediaType, adminJSONMessage)
			return
		}
	}
	if capability == "" {
		s.writeError(w, http.StatusNotFound, adminPathMessage)
		return
	}

	if s.db != nil && db.IsPostgres(s.db) {
		backup := suffix == "backups" || strings.HasPrefix(suffix, "backups/")
		drive := suffix == "gdrive" || strings.HasPrefix(suffix, "gdrive/")
		if (backup || drive) && !(r.Method == http.MethodGet && suffix == "backups") {
			s.writeError(w, http.StatusConflict, adminCoolifyBackupMessage)
			return
		}
	}

	query := map[string]string{}
	for name, values := range r.URL.Query() {
		if len(values) > 0 {
			query[name] = values[0]
		}
	}

	var status int
	var result any
	var err error
	switch {
	case r.Method == http.MethodGet && suffix == "restic",
		r.Method == http.MethodPut && suffix == "restic/schedule",
		r.Method == http.MethodPost && suffix == "restic/run":
		w.Header().Set("Cache-Control", "no-store")
		status, result, err = s.adminRestic(w, r, actor)
	case suffix == "gdrive/callback" && r.Method == http.MethodGet:
		s.adminGDriveCallback(w, r)
		return
	case suffix == "gdrive" || strings.HasPrefix(suffix, "gdrive/"):
		status, result, err = s.adminGDrive(r, r.Method, suffix)
	case suffix == "megas4" || strings.HasPrefix(suffix, "megas4/"):
		status, result, err = s.adminMegaS4(r, r.Method, suffix)
	case suffix == "tunnel" || strings.HasPrefix(suffix, "tunnel/"):
		status, result, err = s.adminTunnel(r, r.Method, suffix)
	case r.Method == http.MethodGet:
		status, result, err = s.dispatchAdmin(r, r.Method, suffix, query, nil, actor)
	case r.Method == http.MethodPost && suffix == "backups/upload":
		status, result, err = s.adminUploadBackup(r, actor)
	case r.Method == http.MethodPost && adminTranscriptionUpload.MatchString(suffix):
		service, _ := strings.CutPrefix(suffix, "services/")
		service = strings.TrimSuffix(service, "/test-transcription")
		status, result, err = s.adminTestTranscription(r, actor, service)
	case askPromptAdminSuffix(suffix):
		payload, ok := readJSONObject(w, r, adminJSONLimit, true)
		if !ok {
			return
		}
		status, result, err = s.dispatchAdmin(r, r.Method, suffix, query, payload, actor)
	default:
		payload, readErr := readAdminPayload(r, adminPayloadLimit(suffix))
		if readErr != nil {
			s.writeError(w, http.StatusBadRequest, adminBodyMessage)
			return
		}
		status, result, err = s.dispatchAdmin(r, r.Method, suffix, query, payload, actor)
	}
	if err != nil {
		var typed *admin.Error
		if errors.As(err, &typed) {
			s.writeError(w, typed.Status, typed.Message)
			return
		}
		var rejected *auth.SettingsError
		if errors.As(err, &rejected) {
			s.writeError(w, http.StatusBadRequest, rejected.Message)
			return
		}
		var denied *share.Error
		if errors.As(err, &denied) {
			s.writeError(w, denied.Status, denied.Message)
			return
		}
		s.logger.Error("後台操作失敗", "method", r.Method, "suffix", suffix, "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if status == 0 {
		status = http.StatusOK
	}
	if export, ok := result.(adminCSV); ok {
		writeAdminCSV(w, export)
		return
	}
	if file, ok := result.(adminFile); ok {
		writeAdminFile(w, file)
		return
	}
	if manifest, ok := result.(adminManifest); ok {
		writeAdminManifest(w, manifest)
		return
	}
	writeJSON(w, status, result)
}

// adminCSV carries an export body through the same dispatch path as JSON.
type adminCSV struct {
	kind  string
	body  []byte
	total int
}

// adminPayloadLimit is the body ceiling for one route. The limits catalog PUT
// carries a whole structured document, so it gets a roomier ceiling than the
// 64 KiB every other mutation uses.
func adminPayloadLimit(suffix string) int {
	if suffix == "model-limits" {
		return adminLimitsDocLimit
	}
	// A secrets-manifest check uploads a whole manifest document; the same
	// roomy ceiling as the limits document applies.
	if adminBackupCheckPattern.MatchString(suffix) {
		return adminLimitsDocLimit
	}
	return adminJSONLimit
}

// readAdminPayload mirrors server._body(limit=65536): an absent body is an
// empty object, any non-object JSON is rejected, and oversized bodies fail
// before they are buffered in full.
func readAdminPayload(r *http.Request, limit int) (map[string]any, error) {
	if r.ContentLength > int64(limit) {
		return nil, errors.New("body too large")
	}
	var body []byte
	if r.Body != nil {
		read, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
		if err != nil {
			return nil, err
		}
		if len(read) > limit {
			return nil, errors.New("body too large")
		}
		body = read
	}
	if len(body) == 0 {
		return map[string]any{}, nil
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if payload == nil {
		return nil, errors.New("body must be an object")
	}
	return payload, nil
}

func (s *Server) dispatchAdmin(r *http.Request, method, suffix string,
	query map[string]string, payload map[string]any, actor string) (int, any, error) {
	if s.admin == nil {
		return 0, nil, admin.New(http.StatusServiceUnavailable, "管理資料庫尚未就緒。")
	}
	if askPromptAdminSuffix(suffix) {
		return s.adminAskPrompt(r.Context(), method, suffix, payload, actor)
	}
	if method == http.MethodGet {
		return s.adminGet(r, suffix, query, actor)
	}
	return s.adminWrite(r.Context(), method, suffix, payload, actor)
}

func (s *Server) adminGet(r *http.Request, suffix string, query map[string]string, actor string) (int, any, error) {
	ctx := r.Context()
	service := s.admin
	switch suffix {
	case "overview":
		result, err := service.Overview(ctx)
		if err != nil {
			return 0, nil, err
		}
		result["services"] = access.PublicServices(
			map[string]any{"items": result["services"]}, actor)["items"]
		return http.StatusOK, result, nil
	case "health":
		return adminResult(service.Health(ctx, admin.HealthOptions{}))
	case "feedback":
		if s.admin == nil || s.admin.Store == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		limit, offset := 25, 0
		if raw, exists := query["limit"]; exists {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 || parsed > 100 {
				return 0, nil, admin.New(http.StatusBadRequest, "limit 必須介於 1 到 100。")
			}
			limit = parsed
		}
		if raw, exists := query["offset"]; exists {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 0 {
				return 0, nil, admin.New(http.StatusBadRequest, "offset 必須是非負整數。")
			}
			offset = parsed
		}
		items, total, err := s.admin.Store.ListProblemReports(ctx, limit, offset)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset}, nil
	case "retention":
		return adminResult(service.Retention(ctx))
	case "login-rate-limit":
		result, err := s.loginSettings(ctx)
		return http.StatusOK, result, err
	case "api-rate-limits":
		result, err := s.rateLimitSettings(ctx)
		return http.StatusOK, result, err
	case "membership/settings":
		return adminResult(service.MembershipSettings(ctx, actor))
	case "alerts/settings":
		result, err := s.alertSettings(ctx)
		return http.StatusOK, result, err
	case "budgets":
		result, err := s.costService().GetBudgets(ctx)
		return http.StatusOK, result, err
	case "alerts":
		if s.admin == nil {
			return 0, nil, admin.New(503, "管理資料庫尚未就緒。")
		}
		result, err := alerts.List(ctx, s.admin.Store.DB(), anyQuery(query))
		return http.StatusOK, result, err
	case "pricing":
		result, err := s.costService().ListPricing(ctx, anyQuery(query))
		return http.StatusOK, result, err
	case "pricing/catalog":
		if s.pricing == nil {
			return 0, nil, admin.New(503, "價格目錄尚未就緒。")
		}
		result, err := s.pricing.ListCatalog(ctx, anyQuery(query))
		return http.StatusOK, result, err
	case "costs":
		result, err := s.costService().Report(ctx, anyQuery(query))
		if err != nil {
			return 0, nil, err
		}
		if access.Role(actor) == "viewer" {
			if owners, ok := result["owners"].([]map[string]any); ok {
				for _, owner := range owners {
					if value, ok := owner["owner"].(string); ok {
						owner["owner"] = access.MaskedEmail(value)
					}
				}
			}
		}
		if access.Role(actor) != "admin" {
			delete(result, "budgets")
		}
		return http.StatusOK, result, nil
	case "quality":
		if s.quality == nil {
			return 0, nil, admin.New(503, "品質報告尚未就緒。")
		}
		result, err := s.quality.Report(ctx, anyQuery(query))
		return http.StatusOK, result, err
	case "transcription-retries":
		return adminResult(service.TranscriptionRetrySettings(ctx))
	case "updates":
		return http.StatusOK, service.UpdatesStatus(ctx), nil
	case "activity":
		if s.activity == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		result, err := s.activity.ListRecords(ctx, actor, query, activityPageSize)
		return http.StatusOK, result, err
	case "web-search":
		if s.search == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		result, err := s.search.Settings(ctx)
		return http.StatusOK, result, err
	case adminReadingTTSSuffix:
		result, err := s.readingSpeech.Settings(ctx)
		return http.StatusOK, result, err
	case "backups/settings":
		if s.backups == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		result, err := s.backups.Settings(ctx)
		return http.StatusOK, result, err
	case "backups":
		if s.backups == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		result, err := s.backups.ListBackups(ctx, anyQuery(query))
		if err != nil {
			return 0, nil, err
		}
		record, err := recordMap(result)
		if err != nil {
			return 0, nil, err
		}
		if s.db != nil && db.IsPostgres(s.db) {
			record["managed_by"] = "coolify"
			record["running"] = false
		}
		return http.StatusOK, access.RedactRecords(record, suffix, actor), nil
	case "users":
		result, err := service.ListUsers(ctx, query)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, access.RedactRecords(result, suffix, actor), nil
	case "services":
		result, err := service.ListServices(ctx, query)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, access.RedactRecords(access.PublicServices(result, actor), suffix, actor), nil
	case "model-limits":
		return adminResult(service.ModelLimitsDocument(ctx))
	case "keys":
		result, err := service.ListKeys(ctx, query)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, access.RedactRecords(result, suffix, actor), nil
	case "usage", "errors", "audit", "jobs":
		result, err := service.ListRecords(ctx, suffix, query, activityPageSize)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, access.RedactRecords(result, suffix, actor), nil
	}
	if match := adminWatchEventsPattern.FindStringSubmatch(suffix); match != nil {
		if s.activity == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		result, err := s.activity.ListWatchEvents(ctx, actor, match[1], query)
		return http.StatusOK, result, err
	}
	if match := adminUserSharesPattern.FindStringSubmatch(suffix); match != nil {
		if s.shares == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		result, err := s.shares.AdminList(ctx, actor, match[1])
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, map[string]any{"shares": result}, nil
	}
	if match := adminBackupDownloadPattern.FindStringSubmatch(suffix); match != nil {
		result, err := s.adminDownloadBackup(r, actor, match[1])
		return http.StatusOK, result, err
	}
	if match := adminJobLogsPattern.FindStringSubmatch(suffix); match != nil {
		result, err := service.JobLogs(ctx, match[1], query)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, access.RedactRecords(result, "logs", actor), nil
	}
	if match := adminExportPattern.FindStringSubmatch(suffix); match != nil {
		if match[1] == "activity" {
			if s.activity == nil {
				return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
			}
			body, total, err := s.activity.ExportCSV(ctx, actor, query)
			if err != nil {
				return 0, nil, err
			}
			return http.StatusOK, adminCSV{kind: match[1], body: body, total: total}, nil
		}
		body, total, err := service.ExportCSV(ctx, actor, match[1], query)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, adminCSV{kind: match[1], body: body, total: total}, nil
	}
	return 0, nil, admin.New(http.StatusNotFound, adminPathMessage)
}

func adminResult(result map[string]any, err error) (int, any, error) {
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, result, nil
}

func (s *Server) adminJobAction(ctx context.Context, jobID, action, actor string) (int, any, error) {
	if s.admin == nil || s.admin.Store == nil {
		return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
	}
	job, err := s.admin.Store.GetJob(ctx, jobID, nil)
	if err != nil {
		return 0, nil, err
	}
	if job == nil {
		return 0, nil, admin.New(http.StatusNotFound, "找不到工作。")
	}
	if action == "cancel" {
		status, _ := job["status"].(string)
		if status != "queued" && status != "running" {
			return 0, nil, admin.New(http.StatusConflict, "只有等待或執行中的工作可取消。")
		}
	}
	owner, _ := job["owner"].(string)
	var scope *string
	if owner != "" {
		scope = &owner
	}
	status := http.StatusOK
	var updated map[string]any
	if action == "retry" {
		updated, err = s.admin.Store.RetryJob(ctx, jobID, scope)
		if err != nil {
			if rule, ok := err.(*store.JobRuleError); ok {
				return 0, nil, admin.New(http.StatusConflict, rule.Message)
			}
			return 0, nil, err
		}
		status = http.StatusAccepted
	} else {
		updated, err = s.admin.Store.RequestJobCancel(ctx, jobID, scope)
		if err != nil {
			if rule, ok := err.(*store.JobRuleError); ok {
				return 0, nil, admin.New(http.StatusConflict, rule.Message)
			}
			return 0, nil, err
		}
	}
	if action == "retry" && s.jobs != nil {
		if retried := textOf(updated["id"]); retried != "" {
			s.jobs.Submit(retried)
		}
	}
	if err := admin.Audit(ctx, s.admin.Store.DB(), actor, "job."+action, jobID, "owner="+owner); err != nil {
		return 0, nil, err
	}
	safe := make(map[string]any, 8)
	for _, key := range []string{"id", "owner", "video_id", "kind", "status", "step", "progress", "attempt"} {
		safe[key] = updated[key]
	}
	return status, map[string]any{"job": safe}, nil
}

// recordMap converts a JSON-tagged struct into the generic map shape the shared
// redaction helpers expect.
func recordMap(value any) (map[string]any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var record map[string]any
	if err := json.Unmarshal(encoded, &record); err != nil {
		return nil, err
	}
	return record, nil
}

func (s *Server) adminWrite(ctx context.Context, method, suffix string,
	payload map[string]any, actor string) (int, any, error) {
	service := s.admin
	if method == http.MethodPost && (suffix == "updates/check" || suffix == "updates/install") {
		result, err := service.RequestUpdateOperation(ctx, actor, strings.TrimPrefix(suffix, "updates/"), payload)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusAccepted, result, nil
	}
	switch {
	case method == http.MethodPost && suffix == "users":
		result, err := service.SaveUser(ctx, actor, payload, nil)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusCreated, map[string]any{"user": result}, nil
	case method == http.MethodPost && suffix == "services":
		result, err := service.SaveService(ctx, actor, payload, nil)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusCreated, map[string]any{"service": result}, nil
	case method == http.MethodPost && suffix == "keys":
		result, err := service.SaveKey(ctx, actor, payload, nil)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusCreated, map[string]any{"key": result}, nil
	case method == http.MethodPut && suffix == "model-limits":
		return adminResult(service.SaveModelLimits(ctx, actor, payload))
	case method == http.MethodPut && suffix == "retention":
		return adminResult(service.SaveRetention(ctx, actor, payload))
	case method == http.MethodPut && suffix == "transcription-retries":
		return adminResult(service.SaveTranscriptionRetrySettings(ctx, actor, payload))
	case method == http.MethodPost && suffix == "retention/cleanup":
		// The dashboard button is an explicit operator act: force it instead
		// of silently answering "skipped" within the scheduler's 24h window.
		return adminResult(service.Cleanup(ctx, actor, true))
	case method == http.MethodPost && suffix == "services/models":
		return adminResult(service.ListModels(ctx, actor, payload))
	case method == http.MethodPost && suffix == "membership/settings":
		return adminResult(service.SaveMembershipSettings(ctx, actor, payload))
	case method == http.MethodPut && suffix == "login-rate-limit":
		if s.loginLimits == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, "登入限流尚未就緒。")
		}
		result, err := s.loginLimits.SaveLoginSettings(ctx, actor, payload)
		return http.StatusOK, result, err
	case method == http.MethodPut && suffix == "api-rate-limits":
		if s.rateLimits == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, "API 限流尚未就緒。")
		}
		if _, err := s.rateLimits.SavePolicies(ctx, actor, payload); err != nil {
			return 0, nil, err
		}
		result, err := s.rateLimitSettings(ctx)
		return http.StatusOK, result, err
	case method == http.MethodPut && suffix == "alerts/settings":
		if s.alerts == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, "告警設定尚未就緒。")
		}
		settings, err := alerts.Save(ctx, service.Store.DB(), actor, payload)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, alerts.Public(settings, os.Getenv), nil
	case method == http.MethodPut && suffix == "budgets":
		result, err := s.costService().SaveBudgets(ctx, actor, payload)
		return http.StatusOK, result, err
	case method == http.MethodPost && suffix == "pricing":
		result, err := s.costService().SavePricing(ctx, actor, payload, nil)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusCreated, map[string]any{"price": result}, nil
	case method == http.MethodPut && suffix == "web-search":
		if s.search == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		result, err := s.search.SaveSettings(ctx, actor, payload)
		return http.StatusOK, result, err
	case method == http.MethodPut && suffix == adminReadingTTSSuffix:
		result, err := s.readingSpeech.SaveSettings(ctx, actor, payload)
		return http.StatusOK, result, err
	case method == http.MethodPut && suffix == "backups/settings":
		if s.backups == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		result, err := s.backups.SaveSettings(ctx, actor, payload)
		return http.StatusOK, result, err
	case method == http.MethodPost && suffix == "backups":
		if s.backups == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		result, err := s.backups.StartBackup(ctx, actor)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusAccepted, map[string]any{"backup": result}, nil
	case method == http.MethodPost && adminBackupSecretsPattern.MatchString(suffix):
		return s.adminExportSecretsManifest(ctx, actor, payload)
	case method == http.MethodPost && adminBackupCheckPattern.MatchString(suffix):
		return s.adminCheckSecretsManifest(ctx, actor, payload)
	case method == http.MethodPost && suffix == "pricing/sync":
		if s.pricing == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, "價格目錄尚未就緒。")
		}
		result, err := s.pricing.Sync(ctx, true)
		if err != nil {
			return 0, nil, err
		}
		detail := fmt.Sprintf("status=%v rows=%v", result["status"], result["row_count"])
		if err := admin.Audit(ctx, service.Store.DB(), actor, "pricing.sync", "catalog", detail); err != nil {
			return 0, nil, err
		}
		return http.StatusOK, map[string]any{"sync": result}, nil
	}
	if match := adminShareRevokePattern.FindStringSubmatch(suffix); match != nil && method == http.MethodPost {
		if s.shares == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		result, err := s.shares.AdminRevoke(ctx, actor, match[1], match[2])
		return http.StatusOK, result, err
	}
	if match := adminBackupActionPattern.FindStringSubmatch(suffix); match != nil && method == http.MethodPost {
		if s.backups == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		if match[2] == "restore" {
			result, err := s.backups.RestoreBackup(ctx, actor, match[1], payload)
			return http.StatusOK, result, err
		}
		result, err := s.backups.Validate(ctx, actor, match[1])
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, map[string]any{"backup": result}, nil
	}
	if match := adminBackupItemPattern.FindStringSubmatch(suffix); match != nil && method == http.MethodDelete {
		if s.backups == nil {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		if err := s.backups.Delete(ctx, actor, match[1]); err != nil {
			return 0, nil, err
		}
		return http.StatusOK, map[string]any{"deleted": true}, nil
	}
	if match := adminJobActionPattern.FindStringSubmatch(suffix); match != nil && method == http.MethodPost {
		return s.adminJobAction(ctx, match[1], match[2], actor)
	}
	if target, ok := access.ReadingSpeechClearAccount(suffix); ok && method == http.MethodDelete {
		email := strings.ToLower(strings.TrimSpace(target))
		if access.Role(actor) == "operator" && access.Role(email) != "" {
			return 0, nil, admin.New(http.StatusForbidden, "營運角色只能管理一般使用者。")
		}
		if s.store == nil || email == "" {
			return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
		}
		err := s.store.Transaction(ctx, func(tx *sql.Tx) error {
			if err := s.store.RetireReadingSpeech(ctx, tx, email, "", ""); err != nil {
				return err
			}
			return admin.Audit(ctx, tx, actor, "user.reading_speech.clear", email, "{}")
		})
		return http.StatusOK, map[string]any{"cleared": true}, err
	}

	if match := adminUserPattern.FindStringSubmatch(suffix); match != nil && method == http.MethodPut {
		result, err := service.SaveUser(ctx, actor, payload, &match[1])
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, map[string]any{"user": result}, nil
	}
	if match := adminServicePattern.FindStringSubmatch(suffix); match != nil {
		switch method {
		case http.MethodPut:
			result, err := service.SaveService(ctx, actor, payload, &match[1])
			if err != nil {
				return 0, nil, err
			}
			return http.StatusOK, map[string]any{"service": result}, nil
		case http.MethodDelete:
			return adminResult(service.DeleteService(ctx, actor, match[1]))
		}
	}
	if match := adminKeyPattern.FindStringSubmatch(suffix); match != nil {
		switch method {
		case http.MethodPut:
			result, err := service.SaveKey(ctx, actor, payload, &match[1])
			if err != nil {
				return 0, nil, err
			}
			return http.StatusOK, map[string]any{"key": result}, nil
		case http.MethodDelete:
			return adminResult(service.DeleteKey(ctx, actor, match[1]))
		}
	}
	if match := adminErrorPattern.FindStringSubmatch(suffix); match != nil && method == http.MethodPut {
		return adminResult(service.ResolveError(ctx, actor, match[1], payload["resolved"]))
	}
	if match := adminUserSessionsPattern.FindStringSubmatch(suffix); match != nil && method == http.MethodPost {
		return adminResult(service.RevokeUser(ctx, actor, match[1]))
	}
	if match := adminServiceTestPattern.FindStringSubmatch(suffix); match != nil && method == http.MethodPost {
		return adminResult(service.TestService(ctx, actor, match[1]))
	}
	if match := adminAlertPattern.FindStringSubmatch(suffix); match != nil && method == http.MethodPut {
		result, err := alerts.Acknowledge(ctx, service.Store.DB(), actor, match[1], payload)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, map[string]any{"alert": result}, nil
	}
	if match := adminPricePattern.FindStringSubmatch(suffix); match != nil {
		switch method {
		case http.MethodPut:
			result, err := s.costService().SavePricing(ctx, actor, payload, &match[1])
			if err != nil {
				return 0, nil, err
			}
			return http.StatusOK, map[string]any{"price": result}, nil
		case http.MethodDelete:
			return adminResult(s.costService().DeletePricing(ctx, actor, match[1]))
		}
	}
	return 0, nil, admin.New(http.StatusNotFound, adminPathMessage)
}

// writeAdminCSV streams the export with the headers the admin UI reads.
func writeAdminCSV(w http.ResponseWriter, export adminCSV) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"vidora-%s.csv\"", export.kind))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Total-Count", strconv.Itoa(export.total))
	w.Header().Set("X-Export-Limit", "10000")
	w.Header().Set("Content-Length", strconv.Itoa(len(export.body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(export.body)
}

// anyQuery adapts the first-value query map to the service filter contract.
func anyQuery(query map[string]string) map[string]any {
	filters := make(map[string]any, len(query))
	for key, value := range query {
		filters[key] = value
	}
	return filters
}

// costService lazily builds the cost ledger when main did not wire it.
func (s *Server) costService() *costs.Service {
	if s.costs != nil {
		return s.costs
	}
	if s.admin == nil {
		return nil
	}
	var catalog costs.Catalog
	if s.pricing != nil {
		catalog = s.pricing
	}
	return costs.New(s.admin.Store.DB(), catalog)
}

func (s *Server) loginSettings(ctx context.Context) (auth.LoginSettings, error) {
	if s.loginLimits == nil {
		return auth.LoginSettings{}, admin.New(http.StatusServiceUnavailable, "登入限流尚未就緒。")
	}
	return s.loginLimits.Settings(ctx)
}

// rateLimitSettings mirrors rate_limits._public: declaration-order policies,
// the 24-hour blocked count and the supported concurrency flag.
func (s *Server) rateLimitSettings(ctx context.Context) (map[string]any, error) {
	if s.rateLimits == nil {
		return nil, admin.New(http.StatusServiceUnavailable, "API 限流尚未就緒。")
	}
	policies, err := s.rateLimits.Policies(ctx)
	if err != nil {
		return nil, err
	}
	summary, err := s.rateLimits.RecentBlocks(ctx, 24*60)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(auth.RatePolicies))
	for _, entry := range auth.RatePolicies {
		policy := policies[entry.ID]
		items = append(items, map[string]any{
			"id":                    entry.ID,
			"title":                 entry.Info.Title,
			"description":           entry.Info.Description,
			"concurrency_supported": entry.Info.Concurrency,
			"enabled":               policy.Enabled,
			"attempts":              policy.Attempts,
			"window_seconds":        policy.WindowSeconds,
			"cooldown_seconds":      policy.CooldownSeconds,
			"concurrency":           policy.Concurrency,
		})
	}
	return map[string]any{
		"policies":      items,
		"recent_blocks": summary.Blocked,
		"window_hours":  24,
	}, nil
}

func (s *Server) alertSettings(ctx context.Context) (map[string]any, error) {
	if s.admin == nil {
		return nil, admin.New(http.StatusServiceUnavailable, "管理資料庫尚未就緒。")
	}
	settings, err := alerts.Load(ctx, s.admin.Store.DB())
	if err != nil {
		return nil, err
	}
	getenv := os.Getenv
	if s.alerts != nil && s.alerts.Getenv != nil {
		getenv = s.alerts.Getenv
	}
	return alerts.Public(settings, getenv), nil
}
