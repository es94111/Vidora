package web

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/apitoken"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/store"
)

// Bearer authentication for programmatic clients: /api/v1 and /mcp.
//
// The verified credential becomes an apiPrincipal on the request context.
// sessionOf and the admin console read it in place of the session cookie, so
// every existing handler keeps doing its own object-level authorization
// (owner scoping, admin capabilities) for API callers exactly as it does for
// browser sessions (OWASP API1:2023 BOLA, API5:2023 BFLA). The principal can
// only ever be set by authenticateBearer: no header, cookie or query value
// reaches the context directly.

const (
	messageAPIDisabled     = "API 存取需要先啟用 Google 登入。"
	messageAPITokenMissing = "需要以 Authorization: Bearer 提供 API 金鑰或存取權杖。"
	messageAPITokenInvalid = "API 金鑰或存取權杖無效、已過期或已撤銷。"
	messageAPIScope        = "這把金鑰沒有執行此操作所需的權限範圍。"
	messageAPIThrottled    = "API 請求過於頻繁，請稍後再試。"
	messageAPIGuest        = "訪客帳號無法使用 API。"
	messageAPINotFound     = "找不到這個 API 端點。"
	messageAPIAdminRole    = "此帳號沒有管理員角色，無法使用管理員權限範圍。"
	apiFailureLimit        = 20
	apiTouchInterval       = time.Minute
	// apiPruneGrace keeps expired credentials a day before deleting them, so
	// a client still sending one takes the per-row 401 path, not the shared
	// per-address failure budget.
	apiPruneGrace            = 24 * time.Hour
	apiLimiterCapacity       = 10000
	apiFailureLimiterEntries = 10000
)

type apiPrincipalKey struct{}

// hasBearerHeader reports an Authorization header with the Bearer scheme, even
// a malformed one. Other schemes (a proxy's Basic login) are not API
// credentials and do not block cookie-only pages.
func hasBearerHeader(r *http.Request) bool {
	scheme, _, _ := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	return strings.EqualFold(scheme, "Bearer")
}

// apiPrincipal is one verified bearer credential.
type apiPrincipal struct {
	Email     string
	Scopes    string
	TokenID   string
	Kind      string
	ClientID  string
	ExpiresAt time.Time
}

// session presents the principal in the shape handlers already understand.
// The JTI stays empty: cookie-only operations (device revocation, sign-out)
// are never routed to API callers.
func (p *apiPrincipal) session() *auth.Session {
	return &auth.Session{
		Email:     p.Email,
		Subject:   "api:" + p.TokenID,
		IssuedAt:  0,
		ExpiresAt: p.ExpiresAt.Unix(),
	}
}

func (p *apiPrincipal) has(scope string) bool { return apitoken.HasScope(p.Scopes, scope) }

func principalOf(r *http.Request) *apiPrincipal {
	principal, _ := r.Context().Value(apiPrincipalKey{}).(*apiPrincipal)
	return principal
}

func withPrincipal(r *http.Request, principal *apiPrincipal) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), apiPrincipalKey{}, principal))
}

// apiAccess holds the in-process admission state for API callers.
type apiAccess struct {
	perToken *apitoken.Limiter
	failures *apitoken.Limiter
	oauth    *apitoken.Limiter
	// tokenIP is a loose per-address cap on /oauth/token. Hosted AI clients
	// refresh for many users from a few shared addresses, so the tight budget
	// (oauth) is keyed by client and grant instead.
	tokenIP  *apitoken.Limiter
	register *apitoken.Limiter
	now      func() time.Time
}

func newAPIAccess() *apiAccess {
	return &apiAccess{
		perToken: apitoken.NewLimiter(apitoken.RequestsPerMinute, time.Minute, apiLimiterCapacity, nil),
		failures: apitoken.NewLimiter(apiFailureLimit, time.Minute, apiFailureLimiterEntries, nil),
		oauth:    apitoken.NewLimiter(30, time.Minute, apiLimiterCapacity, nil),
		tokenIP:  apitoken.NewLimiter(600, time.Minute, apiLimiterCapacity, nil),
		register: apitoken.NewLimiter(60, time.Hour, apiLimiterCapacity, nil),
		now:      time.Now,
	}
}

// resourceMetadataURL is the RFC 9728 document a 401 points clients at.
func resourceMetadataURL(r *http.Request, mcp bool) string {
	origin, _, _, _ := RequestInfo(r)
	if mcp {
		return origin + "/.well-known/oauth-protected-resource/mcp"
	}
	return origin + "/.well-known/oauth-protected-resource"
}

// writeBearerError answers 401/403 with an RFC 6750 §3 challenge.
func writeBearerError(w http.ResponseWriter, r *http.Request, status int, code, message, scope string, mcp bool) {
	parts := []string{`Bearer realm="vidora"`, `resource_metadata="` + resourceMetadataURL(r, mcp) + `"`}
	if code != "" {
		parts = append(parts, `error="`+code+`"`)
	}
	if scope == "" && status == http.StatusUnauthorized {
		// MCP clients ask for the challenge's scope first, else every scope
		// the metadata lists. Name read-only, so a staff member's tool only
		// gets admin rights when it asks for them on purpose.
		scope = apitoken.ScopeRead
	}
	if scope != "" {
		parts = append(parts, `scope="`+scope+`"`)
	}
	w.Header().Set("WWW-Authenticate", strings.Join(parts, ", "))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]any{"error": message})
}

// apiResourceAllowed checks the audience an OAuth access token was issued for
// (RFC 8707). Personal tokens carry no audience and are valid on the whole
// API; an access token is valid on the resource it names or on the origin.
func apiResourceAllowed(r *http.Request, resource string, mcp bool) bool {
	if resource == "" {
		return true
	}
	origin, _, _, _ := RequestInfo(r)
	switch resource {
	case origin, origin + "/":
		return true
	case origin + "/mcp":
		return mcp
	case origin + "/api/v1":
		return !mcp
	}
	return false
}

// authenticateBearer verifies the bearer credential and enforces the required
// scope and the per-credential request budget. It writes the failure response
// and returns nil when the caller must stop.
func (s *Server) authenticateBearer(w http.ResponseWriter, r *http.Request, scope string, mcp bool) *apiPrincipal {
	if !s.authEnabled() || s.store == nil {
		s.writeError(w, http.StatusNotFound, messageAPIDisabled)
		return nil
	}
	_, loginIP, _, _ := RequestInfo(r)
	failKey := "ip:" + loginIP
	headers := r.Header.Values("Authorization")
	if len(headers) == 0 {
		writeBearerError(w, r, http.StatusUnauthorized, "", messageAPITokenMissing, "", mcp)
		return nil
	}
	// The per-IP failure budget is charged and enforced only on failures, so
	// another caller's bad tokens from a shared address (NAT, VPN, proxy)
	// never lock out a valid credential. Credentials are high-entropy, so the
	// budget slows abuse rather than guarding against guessing.
	rejectKey := func(key string) *apiPrincipal {
		if retry := s.apiAccess.failures.Peek(key); retry > 0 {
			w.Header().Set("Cache-Control", "no-store")
			writeThrottled(w, messageAPIThrottled, retry)
			return nil
		}
		s.apiAccess.failures.Allow(key)
		writeBearerError(w, r, http.StatusUnauthorized, "invalid_token", messageAPITokenInvalid, "", mcp)
		return nil
	}
	// Malformed and unknown tokens share the per-address budget.
	reject := func() *apiPrincipal { return rejectKey(failKey) }
	// A real credential that is expired, revoked or out of scope is budgeted
	// on its own row: many users' tokens expiring behind one address must
	// each still get the 401 that tells their tool to refresh.
	rejectRow := func(id string) *apiPrincipal { return rejectKey("row:" + id) }
	if len(headers) != 1 {
		return reject()
	}
	token := apitoken.FromAuthorization(headers[0])
	prefix, err := apitoken.Kind(token)
	if err != nil || prefix == apitoken.PrefixRefresh {
		return reject()
	}
	digest := apitoken.Hash(token)
	row, found, err := s.store.APITokenByHash(r.Context(), digest)
	if err != nil {
		s.logger.Error("讀取 API 權杖失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return nil
	}
	now := s.apiAccess.now()
	wantKind := store.APITokenKindPersonal
	if prefix == apitoken.PrefixAccess {
		wantKind = store.APITokenKindAccess
	}
	if !found || !apitoken.HashesEqual(row.TokenHash, digest) || row.Kind != wantKind {
		return reject()
	}
	if row.RevokedAt != "" {
		return rejectRow(row.ID)
	}
	expires, err := store.ParseTimestamp(row.ExpiresAt)
	if err != nil || !now.Before(expires) {
		return rejectRow(row.ID)
	}
	if !apiResourceAllowed(r, row.Resource, mcp) {
		return rejectRow(row.ID)
	}
	active, err := s.sessions.AccountActive(r.Context(), row.Owner)
	if err != nil {
		s.logger.Error("確認 API 權杖帳號失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return nil
	}
	if !active {
		return rejectRow(row.ID)
	}
	if revoked, err := s.credentialRevoked(r.Context(), row.Owner, row.CreatedAt); err != nil {
		s.logger.Error("確認 API 權杖撤銷狀態失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return nil
	} else if revoked {
		return rejectRow(row.ID)
	}
	// Charge the per-key budget before the guest and scope checks, so a valid
	// key cannot hammer endpoints it may not use without being limited.
	// Access tokens of one OAuth grant share one budget, so refreshing for a
	// fresh access token does not reset the per-minute limit.
	budget := "token:" + row.ID
	if row.Kind == store.APITokenKindAccess && row.FamilyID != "" {
		budget = "family:" + row.FamilyID
	}
	principal := &apiPrincipal{
		Email:     row.Owner,
		Scopes:    row.Scopes,
		TokenID:   row.ID,
		Kind:      row.Kind,
		ClientID:  row.ClientID,
		ExpiresAt: expires,
	}
	recordDenied := func(status int) {
		source := store.UserActivityAPI
		if mcp {
			source = store.UserActivityMCP
		}
		s.recordAPIActivity(r.Context(), r, principal, source, r.Method+" "+activityRoute(r.URL.Path), r.Method, r.URL.Path, status)
	}
	if retry := s.apiAccess.perToken.Allow(budget); retry > 0 {
		w.Header().Set("Cache-Control", "no-store")
		recordDenied(http.StatusTooManyRequests)
		writeThrottled(w, messageAPIThrottled, retry)
		return nil
	}
	if account.Role(r.Context(), s.store, row.Owner) == account.RoleGuest {
		recordDenied(http.StatusForbidden)
		writeBearerError(w, r, http.StatusForbidden, "insufficient_scope", messageAPIGuest, "", mcp)
		return nil
	}
	if scope != "" && !apitoken.HasScope(row.Scopes, scope) {
		recordDenied(http.StatusForbidden)
		writeBearerError(w, r, http.StatusForbidden, "insufficient_scope", messageAPIScope, scope, mcp)
		return nil
	}
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(apitoken.RequestsPerMinute))
	if last, err := store.ParseTimestamp(row.LastUsedAt); err != nil || now.Sub(last) >= apiTouchInterval {
		if err := s.store.TouchAPIToken(r.Context(), row.ID, now); err != nil {
			s.logger.Warn("無法更新 API 權杖使用時間", "error", err)
		}
		if row.Kind == store.APITokenKindAccess {
			if err := s.store.TouchOAuthFamily(r.Context(), row.FamilyID, now); err != nil {
				s.logger.Warn("無法更新 OAuth 授權使用時間", "error", err)
			}
		}
	}
	return principal
}

// credentialRevoked reports whether an API credential was issued at or before
// the account's last account-wide sign-out (user "sign out everywhere", the
// console's "revoke sessions", or disabling the account). Those actions also
// revoke the rows themselves; this check keeps a credential dead even if a row
// was missed. An unreadable timestamp counts as revoked.
func (s *Server) credentialRevoked(ctx context.Context, owner, createdAt string) (bool, error) {
	return s.store.CredentialRevoked(ctx, owner, createdAt)
}

// staffRole reports whether the account holds a deployment role that opens
// the administration console (admin, operator or viewer).
func staffRole(email string) bool { return access.Role(email) != "" }

// auditAPI records one security-relevant API event. Failures are logged,
// never surfaced: an audit outage must not leak into the caller's answer.
func (s *Server) auditAPI(ctx context.Context, actor, action, target, detail string) {
	if s.store == nil {
		return
	}
	err := s.store.Transaction(ctx, func(tx *sql.Tx) error {
		return account.Audit(ctx, tx, actor, action, target, detail)
	})
	if err != nil {
		s.logger.Warn("無法寫入 API 稽核紀錄", "action", action, "error", err)
	}
}
