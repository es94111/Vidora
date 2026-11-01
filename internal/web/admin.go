package web

import (
	"context"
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
	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/alerts"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/costs"
)

const (
	adminJSONLimit     = 65536
	adminAuthMessage   = "管理後台需要使用已授權的 Google 帳號登入；本機免登入模式不開放後台。"
	adminRoleMessage   = "此帳號未獲授權管理角色，請聯絡部署者。"
	adminDeniedMessage = "目前管理角色無權執行此操作。"
	adminPathMessage   = "找不到後台路徑。"
	adminBodyMessage   = "後台要求格式不正確。"
	adminJSONMessage   = "後台修改操作只接受 application/json。"
)

var (
	adminUserPattern         = regexp.MustCompile(`^users/([^/]+)$`)
	adminUserSessionsPattern = regexp.MustCompile(`^users/([^/]+)/revoke-sessions$`)
	adminServicePattern      = regexp.MustCompile(`^services/([^/]+)$`)
	adminServiceTestPattern  = regexp.MustCompile(`^services/([^/]+)/test$`)
	adminKeyPattern          = regexp.MustCompile(`^keys/([^/]+)$`)
	adminErrorPattern        = regexp.MustCompile(`^errors/([^/]+)$`)
	adminJobLogsPattern      = regexp.MustCompile(`^jobs/([^/]+)/logs$`)
	adminExportPattern       = regexp.MustCompile(`^export/(usage|errors|audit)$`)
	adminAlertPattern        = regexp.MustCompile(`^alerts/([^/]+)$`)
	adminPricePattern        = regexp.MustCompile(`^pricing/([^/]+)$`)
)

// adminAPI is the adapter between net/http and the admin service. Every route
// is default-deny: a request without a verified session, a management role or
// the mapped capability never reaches the service.
func (s *Server) adminAPI(w http.ResponseWriter, r *http.Request) {
	suffix := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/admin/"), "/")
	var user *auth.Session
	if s.sessions != nil && s.sessions.Enabled() {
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
	decision.Release()

	if user == nil {
		s.writeError(w, http.StatusUnauthorized, adminAuthMessage)
		return
	}
	capability := access.EndpointCapability(r.Method, suffix)
	actor := user.Email
	if access.Role(actor) == "" {
		s.writeError(w, http.StatusForbidden, adminRoleMessage)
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
		if contentType != "application/json" {
			s.writeError(w, http.StatusUnsupportedMediaType, adminJSONMessage)
			return
		}
	}
	if capability == "" {
		s.writeError(w, http.StatusNotFound, adminPathMessage)
		return
	}

	query := map[string]string{}
	for name, values := range r.URL.Query() {
		if len(values) > 0 {
			query[name] = values[0]
		}
	}

	var payload map[string]any
	var err error
	if r.Method != http.MethodGet {
		payload, err = readAdminPayload(r)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, adminBodyMessage)
			return
		}
	}
	status, result, err := s.dispatchAdmin(r.Context(), r.Method, suffix, query, payload, actor)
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
	writeJSON(w, status, result)
}

// adminCSV carries an export body through the same dispatch path as JSON.
type adminCSV struct {
	kind  string
	body  []byte
	total int
}

// readAdminPayload mirrors server._body(limit=65536): an absent body is an
// empty object, any non-object JSON is rejected, and oversized bodies fail
// before they are buffered in full.
func readAdminPayload(r *http.Request) (map[string]any, error) {
	if r.ContentLength > adminJSONLimit {
		return nil, errors.New("body too large")
	}
	var body []byte
	if r.Body != nil {
		read, err := io.ReadAll(io.LimitReader(r.Body, adminJSONLimit+1))
		if err != nil {
			return nil, err
		}
		if len(read) > adminJSONLimit {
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

func (s *Server) dispatchAdmin(ctx context.Context, method, suffix string,
	query map[string]string, payload map[string]any, actor string) (int, any, error) {
	if s.admin == nil {
		return 0, nil, admin.New(http.StatusServiceUnavailable, "管理資料庫尚未就緒。")
	}
	if method == http.MethodGet {
		return s.adminGet(ctx, suffix, query, actor)
	}
	return s.adminWrite(ctx, method, suffix, payload, actor)
}

func (s *Server) adminGet(ctx context.Context, suffix string, query map[string]string, actor string) (int, any, error) {
	service := s.admin
	switch suffix {
	case "overview":
		result, err := service.Overview(ctx)
		if err != nil {
			return 0, nil, err
		}
		services, _ := result["services"].([]any)
		result["services"] = access.PublicServices(map[string]any{"items": services}, actor)["items"]
		return http.StatusOK, result, nil
	case "health":
		return adminResult(service.Health(ctx, admin.HealthOptions{}))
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
	case "keys":
		result, err := service.ListKeys(ctx, query)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, access.RedactRecords(result, suffix, actor), nil
	case "usage", "errors", "audit", "jobs":
		result, err := service.ListRecords(ctx, suffix, query, 0)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, access.RedactRecords(result, suffix, actor), nil
	}
	if match := adminJobLogsPattern.FindStringSubmatch(suffix); match != nil {
		result, err := service.JobLogs(ctx, match[1], query)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, access.RedactRecords(result, "logs", actor), nil
	}
	if match := adminExportPattern.FindStringSubmatch(suffix); match != nil {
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
	case method == http.MethodPut && suffix == "retention":
		return adminResult(service.SaveRetention(ctx, actor, payload))
	case method == http.MethodPut && suffix == "transcription-retries":
		return adminResult(service.SaveTranscriptionRetrySettings(ctx, actor, payload))
	case method == http.MethodPost && suffix == "retention/cleanup":
		return adminResult(service.Cleanup(ctx, actor, false))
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
