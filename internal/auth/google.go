package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/store"
)

// Google OAuth endpoints. Tests point these at stub servers; production uses
// the documented defaults.
const (
	GoogleAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	GoogleTokenURL    = "https://oauth2.googleapis.com/token"
	GoogleUserInfoURL = "https://openidconnect.googleapis.com/v1/userinfo"

	googleScope = "openid email"
)

// Errors the sign-in flow distinguishes. The messages are shown to the viewer.
var (
	ErrNotAllowed      = errors.New("此 Google 帳號尚未獲准加入 Vidora，已關閉新帳號註冊，或帳號已停用。")
	ErrNoToken         = errors.New("Google 沒有回傳存取權杖。")
	ErrUnverifiedEmail = errors.New("無法驗證 Google 帳號的電子郵件地址。")
)

// Identity is a Google account proven by the userinfo endpoint.
type Identity struct {
	Email         string
	Subject       string
	EmailVerified bool
}

// Endpoints lets tests replace the three Google URLs.
type Endpoints struct {
	Authorization string
	Token         string
	UserInfo      string
}

// DefaultEndpoints returns the production URLs.
func DefaultEndpoints() Endpoints {
	return Endpoints{Authorization: GoogleAuthURL, Token: GoogleTokenURL, UserInfo: GoogleUserInfoURL}
}

// SignIn runs the Google sign-in flow and mints Vidora session cookies.
type SignIn struct {
	manager   *Manager
	handle    *store.Store
	activity  *account.ActivityStore
	config    func() Config
	client    *http.Client
	endpoints Endpoints
	now       func() time.Time
}

// SignInOption customises a SignIn.
type SignInOption func(*SignIn)

// WithSignInConfig replaces the configuration source.
func WithSignInConfig(load func() Config) SignInOption {
	return func(s *SignIn) { s.config = load }
}

// WithSignInHTTP injects the HTTP client used for the token and userinfo calls.
func WithSignInHTTP(client *http.Client) SignInOption {
	return func(s *SignIn) { s.client = client }
}

// WithSignInActivity injects the sign-in history recorder; nil disables it.
func WithSignInActivity(recorder *account.ActivityStore) SignInOption {
	return func(s *SignIn) { s.activity = recorder }
}

// WithSignInEndpoints replaces the Google URLs.
func WithSignInEndpoints(endpoints Endpoints) SignInOption {
	return func(s *SignIn) { s.endpoints = endpoints }
}

// WithSignInClock freezes the clock used for the activity payloads.
func WithSignInClock(now func() time.Time) SignInOption {
	return func(s *SignIn) { s.now = now }
}

// NewSignIn builds the sign-in service around an existing session manager.
func NewSignIn(manager *Manager, handle *store.Store, options ...SignInOption) *SignIn {
	sign := &SignIn{
		manager: manager, handle: handle,
		config: Load, client: &http.Client{Timeout: 15 * time.Second},
		endpoints: DefaultEndpoints(), now: time.Now,
	}
	for _, option := range options {
		option(sign)
	}
	return sign
}

// Manager exposes the session manager for the handlers that sign users out.
func (s *SignIn) Manager() *Manager { return s.manager }

// AllowedEmailList flattens the allowlist for account.EnsureAccount, which takes
// the deployment emails as a list.
func (c Config) AllowedEmailList() []string {
	emails := make([]string, 0, len(c.AllowedEmails))
	for email := range c.AllowedEmails {
		emails = append(emails, email)
	}
	sort.Strings(emails)
	return emails
}

// AuthorizationURL builds the Google consent URL. The parameter order matches
// urllib.parse.urlencode so the URL is byte-identical to Python's.
func (s *SignIn) AuthorizationURL(state string, selectAccount bool) string {
	config := s.config()
	pairs := [][2]string{
		{"client_id", config.ClientID},
		{"redirect_uri", config.RedirectURI},
		{"response_type", "code"},
		{"scope", googleScope},
		{"state", state},
		{"access_type", "online"},
	}
	if selectAccount {
		pairs = append(pairs, [2]string{"prompt", "select_account"})
	}
	encoded := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		encoded = append(encoded, url.QueryEscape(pair[0])+"="+url.QueryEscape(pair[1]))
	}
	return s.endpoints.Authorization + "?" + strings.Join(encoded, "&")
}

// ExchangeIdentity verifies Google ownership without admitting the account to
// the application.
func (s *SignIn) ExchangeIdentity(ctx context.Context, code string, device store.DeviceSignals, ipAddress string) (Identity, error) {
	config := s.config()
	form := url.Values{
		"code":          {code},
		"client_id":     {config.ClientID},
		"client_secret": {config.ClientSecret},
		"redirect_uri":  {config.RedirectURI},
		"grant_type":    {"authorization_code"},
	}
	var tokenPayload map[string]any
	if err := s.postForm(ctx, s.endpoints.Token, form, &tokenPayload); err != nil {
		return Identity{}, err
	}
	accessToken, _ := tokenPayload["access_token"].(string)
	if accessToken == "" {
		return Identity{}, ErrNoToken
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoints.UserInfo, nil)
	if err != nil {
		return Identity{}, err
	}
	request.Header.Set("Authorization", "Bearer "+accessToken)
	var identity map[string]any
	if err := s.do(request, &identity); err != nil {
		return Identity{}, err
	}
	email := strings.ToLower(strings.TrimSpace(textOf(identity["email"])))
	verified, _ := identity["email_verified"].(bool)
	subject := textOf(identity["sub"])
	if email == "" || !verified || !truthy(identity["sub"]) {
		s.recordActivity(ctx, account.StatusFailed, email, "unverified_email", ipAddress, device)
		return Identity{}, ErrUnverifiedEmail
	}
	return Identity{Email: email, Subject: subject, EmailVerified: true}, nil
}

// ExchangeCode completes a sign-in: the account must already be admitted, so a
// new Google account cannot register through the callback.
func (s *SignIn) ExchangeCode(ctx context.Context, code string, device store.DeviceSignals, ipAddress string) (string, error) {
	return s.exchangeCode(ctx, code, device, ipAddress, SessionTTL)
}

// ExchangeCodeForMobile signs in through the app's validated Google callback.
func (s *SignIn) ExchangeCodeForMobile(ctx context.Context, code string, device store.DeviceSignals, ipAddress string) (string, error) {
	return s.exchangeCode(ctx, code, device, ipAddress, MobileSessionTTL)
}

func (s *SignIn) exchangeCode(ctx context.Context, code string, device store.DeviceSignals, ipAddress string, lifetime time.Duration) (string, error) {
	identity, err := s.ExchangeIdentity(ctx, code, device, ipAddress)
	if err != nil {
		return "", err
	}
	config := s.config()
	admitted, err := account.EnsureAccount(ctx, s.handle, identity.Email, config.AllowedEmailList())
	if err != nil {
		return "", err
	}
	if !admitted {
		s.recordActivity(ctx, account.StatusFailed, identity.Email, "not_allowed", ipAddress, device)
		return "", ErrNotAllowed
	}
	_ = account.RecordLogin(ctx, s.handle, identity.Email)
	// Record the event before the cookie exists so the brand-new session does not
	// make this browser look like a device the account already knows.
	s.recordActivity(ctx, account.StatusSuccess, identity.Email, "", ipAddress, device)
	return s.manager.createSession(ctx, identity.Email, identity.Subject, device.UserAgent, ipAddress, lifetime), nil
}

// SignInMember starts a session for an identity proven on a share page. A share
// verifies ownership without admitting anybody, so this only signs in accounts
// the allowlist already knows; it never creates one.
func (s *SignIn) SignInMember(ctx context.Context, identity Identity, device store.DeviceSignals, ipAddress string,
	recordActivity bool) (string, error) {
	email := strings.ToLower(textOf(identity.Email))
	if email == "" || !identity.EmailVerified || identity.Subject == "" {
		return "", nil
	}
	config := s.config()
	admitted, err := account.Allowed(ctx, s.handle, email, config.AllowedEmails)
	if err != nil {
		return "", err
	}
	if !admitted {
		return "", nil
	}
	// Account metadata is a convenience; it must never block signing in.
	_ = account.RecordLogin(ctx, s.handle, email)
	if recordActivity {
		s.recordActivity(ctx, account.StatusSuccess, email, "", ipAddress, device)
	}
	return s.manager.CreateSession(ctx, email, identity.Subject, device.UserAgent, ipAddress), nil
}

// RecordActivity writes one sign-in event, dropping failures the way Python's
// broad except does: history must never block signing in.
func (s *SignIn) RecordActivity(ctx context.Context, status, email, reason, ipAddress string, device store.DeviceSignals) {
	s.recordActivity(ctx, status, email, reason, ipAddress, device)
}

func (s *SignIn) recordActivity(ctx context.Context, status, email, reason, ipAddress string, device store.DeviceSignals) {
	if s.activity == nil || email == "" {
		return
	}
	var err error
	if status == account.StatusSuccess {
		_, err = s.activity.RecordSuccess(ctx, email, ipAddress, device, nil, s.now())
	} else {
		_, err = s.activity.RecordFailure(ctx, email, reason, ipAddress, device, nil, s.now())
	}
	_ = err
}

func (s *SignIn) postForm(ctx context.Context, endpoint string, form url.Values, target *map[string]any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return s.do(request, target)
}

// do performs one JSON request, treating a non-2xx status as a failure the way
// urllib.request.urlopen raises HTTPError.
func (s *SignIn) do(request *http.Request, target *map[string]any) error {
	response, err := s.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Google 回應 %d：%s", response.StatusCode, store.Redact(string(body)))
	}
	if err := json.Unmarshal(body, target); err != nil {
		return fmt.Errorf("Google 回應格式不正確：%w", err)
	}
	return nil
}
