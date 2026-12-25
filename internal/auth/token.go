package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/store"
)

// Cookie and lifetime constants, matching vidora/auth.py.
const (
	CookieName      = "vidora_session"
	StateCookieName = "vidora_oauth_state"
	SessionTTL      = 8 * time.Hour
	OAuthStateTTL   = 10 * time.Minute
)

// Config is the Google sign-in configuration read from the environment.
type Config struct {
	ClientID      string
	ClientSecret  string
	RedirectURI   string
	SessionSecret string
	// AllowedEmails is the lower-cased union of VIDORA_AUTH_ALLOWED_EMAILS and
	// the deployed staff roles.
	AllowedEmails map[string]bool
}

// Load reads the configuration exactly like auth._config().
func Load() Config {
	allowed := map[string]bool{}
	for _, value := range strings.Split(os.Getenv("VIDORA_AUTH_ALLOWED_EMAILS"), ",") {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			allowed[strings.ToLower(trimmed)] = true
		}
	}
	for email := range access.StaffEmails() {
		allowed[strings.ToLower(email)] = true
	}
	return Config{
		ClientID:      strings.TrimSpace(os.Getenv("VIDORA_GOOGLE_CLIENT_ID")),
		ClientSecret:  strings.TrimSpace(os.Getenv("VIDORA_GOOGLE_CLIENT_SECRET")),
		RedirectURI:   strings.TrimSpace(os.Getenv("VIDORA_GOOGLE_REDIRECT_URI")),
		SessionSecret: strings.TrimSpace(os.Getenv("VIDORA_SESSION_SECRET")),
		AllowedEmails: allowed,
	}
}

// Validate reports whether sign-in is configured, and what is wrong when it is
// configured badly. A fully empty configuration is "not enabled", not an error.
func (c Config) Validate() (bool, error) {
	values := []string{c.ClientID, c.ClientSecret, c.RedirectURI, c.SessionSecret}
	configured := 0
	for _, value := range values {
		if value != "" {
			configured++
		}
	}
	if configured == 0 {
		return false, nil
	}
	if configured != len(values) {
		return false, errors.New(
			"Google 登入設定不完整。請設定 VIDORA_GOOGLE_CLIENT_ID、" +
				"VIDORA_GOOGLE_CLIENT_SECRET、VIDORA_GOOGLE_REDIRECT_URI 及 VIDORA_SESSION_SECRET。")
	}
	if len(c.SessionSecret) < 32 {
		return false, errors.New("VIDORA_SESSION_SECRET 至少需要 32 個字元。")
	}
	parsed, err := url.Parse(c.RedirectURI)
	if err != nil {
		parsed = &url.URL{}
	}
	hostname := parsed.Hostname()
	if parsed.Scheme != "https" && !loopbackHost(hostname) {
		return false, errors.New("正式環境的 VIDORA_GOOGLE_REDIRECT_URI 必須使用 HTTPS。")
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || hostname == "" {
		return false, errors.New("VIDORA_GOOGLE_REDIRECT_URI 格式不正確。")
	}
	return true, nil
}

// Enabled reports whether Google sign-in is switched on: the client id alone
// decides it, exactly like auth.enabled().
func (c Config) Enabled() bool { return c.ClientID != "" }

// Session is a verified session cookie payload.
type Session struct {
	Email     string
	Subject   string
	IssuedAt  int64
	ExpiresAt int64
	JTI       string
}

func loopbackHost(hostname string) bool {
	switch hostname {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func encodeSegment(value []byte) string {
	return base64.RawURLEncoding.EncodeToString(value)
}

func decodeSegment(value string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(value)
}

// Fingerprint is a stable, non-reversible handle for one session cookie.
//
// Python hashes the cookie with encode("ascii", "ignore"), so non-ASCII
// characters are dropped rather than rejected; do the same.
func Fingerprint(token string) string {
	ascii := make([]byte, 0, len(token))
	for i := 0; i < len(token); i++ {
		if token[i] < 0x80 {
			ascii = append(ascii, token[i])
		}
	}
	sum := sha256.Sum256(ascii)
	return hex.EncodeToString(sum[:])
}

// newJTI returns a 32-character hex identifier, like uuid.uuid4().hex.
func newJTI() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%032x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer)
}

// Manager mints, verifies and revokes session cookies.
type Manager struct {
	store     *store.Store
	config    func() Config
	now       func() time.Time
	monotonic func() time.Time
	allow     func(ctx context.Context, email string, allowed map[string]bool) (bool, error)

	mu        sync.Mutex
	lastTouch map[string]time.Time
}

// ManagerOption customises a Manager; tests use it to freeze time and swap the
// account source.
type ManagerOption func(*Manager)

// WithConfig replaces the configuration source (default: Load from the
// environment). The function is called on every operation, like _config().
func WithConfig(load func() Config) ManagerOption {
	return func(m *Manager) { m.config = load }
}

// WithClock replaces both the wall clock and the monotonic clock used by the
// last-seen throttle.
func WithClock(now, monotonic func() time.Time) ManagerOption {
	return func(m *Manager) { m.now, m.monotonic = now, monotonic }
}

// WithAllow overrides the account admission check.
func WithAllow(fn func(ctx context.Context, email string, allowed map[string]bool) (bool, error)) ManagerOption {
	return func(m *Manager) { m.allow = fn }
}

// NewManager builds a session manager on an open store.
func NewManager(handle *store.Store, options ...ManagerOption) *Manager {
	manager := &Manager{
		store:     handle,
		config:    Load,
		now:       time.Now,
		monotonic: time.Now,
		allow: func(ctx context.Context, email string, allowed map[string]bool) (bool, error) {
			return account.Allowed(ctx, handle, email, allowed)
		},
		lastTouch: map[string]time.Time{},
	}
	for _, option := range options {
		option(manager)
	}
	return manager
}

// minimumSecretLength is the shortest VIDORA_SESSION_SECRET allowed to sign
// cookies: a weak HMAC key is brute-forceable offline and a forged cookie for
// an allowlisted operator is full admin access.
const minimumSecretLength = 32

func strongSecret(secret string) bool { return len(secret) >= minimumSecretLength }

// CreateSession mints a cookie and records the device. Device bookkeeping never
// blocks signing in, mirroring Python's broad except. A weak secret mints
// nothing: the caller sees an empty token and the user stays signed out.
func (m *Manager) CreateSession(ctx context.Context, email, subject, userAgent, ipAddress string) string {
	return m.createSession(ctx, email, subject, userAgent, ipAddress, SessionTTL)
}

func (m *Manager) createSession(ctx context.Context, email, subject, userAgent, ipAddress string, lifetime time.Duration) string {
	config := m.config()
	if !strongSecret(config.SessionSecret) {
		return ""
	}
	issued := m.now().Unix()
	body := struct {
		Email string `json:"email"`
		Sub   string `json:"sub"`
		Iat   int64  `json:"iat"`
		Exp   int64  `json:"exp"`
		JTI   string `json:"jti"`
	}{strings.ToLower(email), subject, issued, issued + int64(lifetime/time.Second), newJTI()}
	encoded := encodeSegment(marshalCompact(body))
	token := encoded + "." + encodeSegment(sign(config.SessionSecret, encoded))
	_, _ = m.store.RegisterDevice(ctx, store.DeviceSession{
		JTI: body.JTI, Email: body.Email, Fingerprint: Fingerprint(token),
		UserAgent: userAgent, IPAddress: ipAddress,
		CreatedAt: pythonExpiry(issued), LastActiveAt: pythonExpiry(issued),
		ExpiresAt: pythonExpiry(body.Exp),
	})
	return token
}

// Enabled reports whether Google sign-in is configured, like auth.enabled().
func (m *Manager) Enabled() bool { return m != nil && m.config().Enabled() }

// ReadSession verifies a cookie. Any structural, cryptographic, expiry,
// admission or revocation problem yields (nil, nil): callers treat an
// unverifiable cookie as signed out.
func (m *Manager) ReadSession(ctx context.Context, token string) (*Session, error) {
	if token == "" || !strings.Contains(token, ".") {
		return nil, nil
	}
	encoded, supplied, found := strings.Cut(token, ".")
	if !found {
		return nil, nil
	}
	config := m.config()
	expected := sign(config.SessionSecret, encoded)
	// Revocation fingerprints the exact cookie text. Compare the signature
	// in the same canonical encoding used when issuing the cookie.
	if len(expected) == 0 || !hmac.Equal([]byte(encodeSegment(expected)), []byte(supplied)) {
		return nil, nil
	}
	payload, err := decodePayload(encoded)
	if err != nil {
		return nil, nil
	}
	now := m.now().Unix()
	expires, ok := intOf(payload["exp"])
	if !ok || expires <= now {
		return nil, nil
	}
	email := strings.ToLower(textOf(payload["email"]))
	subject, _ := payload["sub"].(string)
	if !truthy(payload["sub"]) {
		return nil, nil
	}
	permitted, err := m.accountAllowed(ctx, email, config.AllowedEmails)
	if err != nil {
		return nil, err
	}
	if !permitted {
		return nil, nil
	}
	fingerprint := Fingerprint(token)
	issuedAt, _ := intOf(payload["iat"])
	revoked, err := m.store.SessionRevocation(ctx, fingerprint, email, issuedAt)
	if err != nil {
		return nil, err
	}
	if revoked {
		return nil, nil
	}
	jti := textOf(payload["jti"])
	m.touchSession(ctx, jti, email, fingerprint, issuedAt, expires)
	return &Session{
		Email: email, Subject: subject, IssuedAt: issuedAt,
		ExpiresAt: expires, JTI: jti,
	}, nil
}

func (m *Manager) accountAllowed(ctx context.Context, email string, allowed map[string]bool) (bool, error) {
	if m.allow == nil {
		return account.Allowed(ctx, m.store, email, allowed)
	}
	return m.allow(ctx, email, allowed)
}

// touchSession refreshes last-seen metadata at most once a minute per session.
func (m *Manager) touchSession(ctx context.Context, jti, email, fingerprint string, issuedAt, expiresAt int64) {
	if jti == "" || email == "" {
		return
	}
	now := m.monotonic()
	m.mu.Lock()
	if previous, seen := m.lastTouch[jti]; seen && now.Sub(previous) < time.Minute {
		m.mu.Unlock()
		return
	}
	if len(m.lastTouch) >= 10000 {
		cutoff := now.Add(-time.Hour)
		for key, seen := range m.lastTouch {
			if seen.Before(cutoff) {
				delete(m.lastTouch, key)
			}
		}
		if len(m.lastTouch) >= 10000 {
			clear(m.lastTouch)
		}
	}
	m.lastTouch[jti] = now
	m.mu.Unlock()
	_, _ = m.store.EnsureDevice(ctx, store.DeviceSession{
		JTI: jti, Email: email, Fingerprint: fingerprint,
		CreatedAt: pythonExpiry(issuedAt), ExpiresAt: pythonExpiry(expiresAt),
	}, pythonExpiry(issuedAt))
	_, _ = m.store.TouchDevice(ctx, jti, email)
}

// RevokeSession makes one cookie stop working; safe to call twice.
func (m *Manager) RevokeSession(ctx context.Context, token string) (bool, error) {
	if token == "" || !strings.Contains(token, ".") {
		return false, nil
	}
	payload := payloadWithoutVerifying(token)
	expires, ok := intOf(payload["exp"])
	if !ok {
		expires = m.now().Unix() + int64(SessionTTL/time.Second)
	}
	email := strings.ToLower(textOf(payload["email"]))
	changed, err := m.store.RevokeSession(ctx, Fingerprint(token), email, pythonExpiry(expires))
	if err != nil {
		return false, err
	}
	m.forgetDevice(ctx, textOf(payload["jti"]), email)
	return changed, nil
}

// RevokeAccountSessions signs every browser of one account out.
func (m *Manager) RevokeAccountSessions(ctx context.Context, email string) (bool, error) {
	email = strings.ToLower(email)
	if _, err := m.store.RevokeAccountSessions(ctx, email, nil); err != nil {
		return false, err
	}
	_, _ = m.store.MarkAccountDevicesRevoked(ctx, email)
	// Signing out everywhere must also silence every phone of the account.
	_, _ = m.store.ForgetAccountPushDevices(ctx, email)
	return true, nil
}

// forgetDevice marks one session's device revoked and drops the push
// registrations that session made, so a signed-out phone stops being notified.
func (m *Manager) forgetDevice(ctx context.Context, jti, email string) {
	_, _ = m.store.MarkDeviceRevoked(ctx, jti, email)
	_, _ = m.store.ForgetSessionPushDevices(ctx, jti, email)
}

// RevokeOtherSessions revokes every session of the account except the caller's.
// A nil count means the caller's cookie was not valid.
func (m *Manager) RevokeOtherSessions(ctx context.Context, token string) (*int, error) {
	current, err := m.ReadSession(ctx, token)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, nil
	}
	rows, err := m.store.ListDevices(ctx, current.Email)
	if err != nil {
		return nil, err
	}
	removed := 0
	for _, row := range rows {
		if row.JTI == current.JTI {
			continue
		}
		stored, err := m.store.GetDevice(ctx, current.Email, row.JTI)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if _, err := m.store.RevokeSession(ctx, stored.Fingerprint, current.Email, row.ExpiresAt); err != nil {
			return nil, err
		}
		m.forgetDevice(ctx, row.JTI, current.Email)
		removed++
	}
	return &removed, nil
}

// ErrOwnSession is returned when a caller tries to revoke the cookie it is
// currently using.
var ErrOwnSession = errors.New("不能從目前裝置登出目前的工作階段。")

// RevokeSessionByJTI revokes one listed device. A nil result means the caller was
// not signed in; ErrOwnSession refuses to sign the caller out this way.
func (m *Manager) RevokeSessionByJTI(ctx context.Context, token, jti string) (*bool, error) {
	current, err := m.ReadSession(ctx, token)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, nil
	}
	if jti == "" || jti == current.JTI {
		return nil, ErrOwnSession
	}
	row, err := m.store.GetDevice(ctx, current.Email, jti)
	if errors.Is(err, store.ErrNotFound) {
		missing := false
		return &missing, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := m.store.RevokeSession(ctx, row.Fingerprint, current.Email, row.ExpiresAt); err != nil {
		return nil, err
	}
	m.forgetDevice(ctx, jti, current.Email)
	revoked := true
	return &revoked, nil
}

func payloadWithoutVerifying(token string) map[string]any {
	encoded, _, _ := strings.Cut(token, ".")
	payload, err := decodePayload(encoded)
	if err != nil {
		return map[string]any{}
	}
	return payload
}

func decodePayload(encoded string) (map[string]any, error) {
	raw, err := decodeSegment(encoded)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var payload map[string]any
	if err := decoder.Decode(&payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func marshalCompact(value any) []byte {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil
	}
	return bytes.TrimRight(buffer.Bytes(), "\n")
}

func sign(secret, encoded string) []byte {
	if !strongSecret(secret) {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(encoded))
	return mac.Sum(nil)
}

// pythonExpiry renders a unix second the way auth._expiry_text does:
// datetime.fromtimestamp(..., timezone.utc).isoformat(), with no fraction.
func pythonExpiry(seconds int64) string {
	return time.Unix(seconds, 0).UTC().Format("2006-01-02T15:04:05+00:00")
}

// intOf mirrors Python's int() for the JSON scalars a payload can hold.
func intOf(value any) (int64, bool) {
	switch typed := value.(type) {
	case nil:
		return 0, false
	case bool:
		if typed {
			return 1, true
		}
		return 0, true
	case json.Number:
		if parsed, err := typed.Int64(); err == nil {
			return parsed, true
		}
		if float, err := typed.Float64(); err == nil && !math.IsInf(float, 0) && !math.IsNaN(float) {
			return int64(math.Trunc(float)), true
		}
		return 0, false
	case float64:
		if math.IsInf(typed, 0) || math.IsNaN(typed) {
			return 0, false
		}
		return int64(math.Trunc(typed)), true
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	}
	return 0, false
}

// textOf mirrors Python's str() for the JSON scalars a payload can hold.
func textOf(value any) string {
	switch typed := value.(type) {
	case nil:
		return "None"
	case string:
		return typed
	case bool:
		if typed {
			return "True"
		}
		return "False"
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	}
	return fmt.Sprint(value)
}

// truthy mirrors Python truthiness for the payload values that gate admission.
func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return typed != ""
	case bool:
		return typed
	case json.Number:
		parsed, err := typed.Float64()
		return err != nil || parsed != 0
	case float64:
		return typed != 0
	}
	return true
}

// AccountActive reports whether the account may still sign in (still allowed,
// still enabled). API credentials re-check it on every request, so removing or
// disabling an account stops its tokens too. It does not read the account-wide
// sign-out mark; callers check that with store.SessionRevocation.
func (m *Manager) AccountActive(ctx context.Context, email string) (bool, error) {
	if m == nil {
		return false, nil
	}
	return m.accountAllowed(ctx, strings.ToLower(strings.TrimSpace(email)), m.config().AllowedEmails)
}
