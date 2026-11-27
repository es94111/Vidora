package auth

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

// The fixture was captured from the Python implementation during the port and is
// frozen from v1.46.0 on: the reference answered every question first and Go has
// to answer it the same way. A changed default, a reordered cookie payload or a
// dropped check then shows up as a diff naming the case that moved.

type authFixture struct {
	Session struct {
		Secret        string         `json:"secret"`
		CookieName    string         `json:"cookie_name"`
		StateName     string         `json:"state_cookie_name"`
		SessionTTL    int            `json:"session_ttl_seconds"`
		OAuthStateTTL int            `json:"state_ttl_seconds"`
		AllowedEmails []string       `json:"allowed_emails"`
		Enabled       bool           `json:"enabled"`
		Validate      bool           `json:"validate_config"`
		Fingerprint   string         `json:"fingerprint"`
		Token         string         `json:"token"`
		Payload       map[string]any `json:"payload"`
		Authorization []struct {
			State         string `json:"state"`
			SelectAccount bool   `json:"select_account"`
			URL           string `json:"url"`
		} `json:"authorization"`
		SignIn struct {
			Cases []struct {
				Name     string         `json:"name"`
				Identity map[string]any `json:"identity"`
				SignedIn bool           `json:"signed_in"`
				Email    string         `json:"email"`
			} `json:"cases"`
		} `json:"sign_in"`
		Cases []sessionCase `json:"cases"`
	} `json:"session"`

	Capabilities struct {
		StaffEmails  []string                   `json:"staff_emails"`
		Roles        map[string]string          `json:"roles"`
		Capabilities map[string][]string        `json:"capabilities"`
		Matrix       map[string]map[string]bool `json:"matrix"`
		Endpoints    []struct {
			Method     string `json:"method"`
			Suffix     string `json:"suffix"`
			Capability string `json:"capability"`
		} `json:"endpoints"`
		MaskedEmails map[string]string `json:"masked_emails"`
	} `json:"capabilities"`

	Devices struct {
		Agents []struct {
			Clean     string         `json:"clean"`
			UserAgent string         `json:"user_agent"`
			Hash      string         `json:"hash"`
			Describe  map[string]any `json:"describe"`
		} `json:"agents"`
		Addresses []struct {
			IP      string `json:"ip"`
			Clean   string `json:"clean"`
			Network string `json:"network"`
		} `json:"addresses"`
	} `json:"devices"`

	Redact []struct {
		Text     string `json:"text"`
		Redacted string `json:"redacted"`
	} `json:"redact"`

	LoginLimits struct {
		Cases []struct {
			Name     string `json:"name"`
			Settings []int  `json:"settings"`
			Steps    []struct {
				Now   float64 `json:"now"`
				Peer  string  `json:"peer"`
				Phase string  `json:"phase"`
			} `json:"steps"`
			Results []struct {
				OK         bool   `json:"ok"`
				RetryAfter int    `json:"retry_after"`
				Error      string `json:"error"`
			} `json:"results"`
		} `json:"cases"`
	} `json:"login_limits"`

	RateLimits struct {
		Defaults map[string]RatePolicy `json:"defaults"`
		Policies map[string]struct {
			Title       string `json:"title"`
			Description string `json:"description"`
			Concurrency bool   `json:"concurrency"`
		} `json:"policies"`
		Cases []struct {
			Name     string                       `json:"name"`
			Settings map[string]map[string]any    `json:"settings"`
			Steps    []map[string]json.RawMessage `json:"steps"`
			Results  []struct {
				Category   string `json:"category"`
				Concurrent bool   `json:"concurrent"`
				RetryAfter int    `json:"retry_after"`
			} `json:"results"`
		} `json:"cases"`
	} `json:"rate_limits"`
}

type sessionCase struct {
	Name            string   `json:"name"`
	Token           string   `json:"token"`
	Now             int64    `json:"now"`
	RevokedSessions []string `json:"revoked_sessions"`
	RevokedAccounts [][2]any `json:"revoked_accounts"`
	Expect          struct {
		Valid     bool   `json:"valid"`
		Email     string `json:"email"`
		Sub       string `json:"sub"`
		JTI       string `json:"jti"`
		IssuedAt  int64  `json:"issued_at"`
		ExpiresAt int64  `json:"expires_at"`
	} `json:"expect"`
}

func loadAuthFixture(t *testing.T) *authFixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "auth.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	fixture := &authFixture{}
	if err := json.Unmarshal(data, fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return fixture
}

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("3c", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := testpg.OpenForParity(t, context.Background(), filepath.Join(t.TempDir(), "vidora.sqlite3"), key)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	return store.New(handle)
}

func setAuthEnv(t *testing.T) {
	t.Helper()
	values := map[string]string{
		"VIDORA_GOOGLE_CLIENT_ID":     "client-id.apps.googleusercontent.com",
		"VIDORA_GOOGLE_CLIENT_SECRET": "client-secret",
		"VIDORA_GOOGLE_REDIRECT_URI":  "https://app.example.com/auth/google/callback",
		"VIDORA_SESSION_SECRET":       "0123456789abcdef0123456789abcdef",
		"VIDORA_AUTH_ALLOWED_EMAILS":  "member@example.com",
		"VIDORA_ADMIN_EMAILS":         "admin@example.com",
		"VIDORA_OPERATOR_EMAILS":      "operator@example.com",
		"VIDORA_VIEWER_EMAILS":        "viewer@example.com",
	}
	for name, value := range values {
		t.Setenv(name, value)
	}
}

func frozen(second int64) (func() time.Time, func() time.Time) {
	moment := time.Unix(second, 0).UTC()
	return func() time.Time { return moment }, func() time.Time { return moment }
}

func TestSessionConfigurationMatchesPython(t *testing.T) {
	setAuthEnv(t)
	fixture := loadAuthFixture(t)
	config := Load()
	valid, err := config.Validate()
	if err != nil {
		t.Fatalf("validate config: %v", err)
	}
	if valid != fixture.Session.Validate {
		t.Fatalf("Validate() = %v, want %v", valid, fixture.Session.Validate)
	}
	if enabled := config.Enabled(); enabled != fixture.Session.Enabled {
		t.Fatalf("Enabled() = %v, want %v", enabled, fixture.Session.Enabled)
	}
	if CookieName != fixture.Session.CookieName {
		t.Fatalf("cookie name = %q, want %q", CookieName, fixture.Session.CookieName)
	}
	if StateCookieName != fixture.Session.StateName {
		t.Fatalf("state cookie name = %q, want %q", StateCookieName, fixture.Session.StateName)
	}
	if int(SessionTTL/time.Second) != fixture.Session.SessionTTL {
		t.Fatalf("session TTL = %v, want %ds", SessionTTL, fixture.Session.SessionTTL)
	}
	if int(OAuthStateTTL/time.Second) != fixture.Session.OAuthStateTTL {
		t.Fatalf("state TTL = %v, want %ds", OAuthStateTTL, fixture.Session.OAuthStateTTL)
	}
	if got := config.AllowedEmailList(); !reflect.DeepEqual(got, fixture.Session.AllowedEmails) {
		t.Fatalf("allowed emails = %v, want %v", got, fixture.Session.AllowedEmails)
	}
	if got := Fingerprint(fixture.Session.Token); got != fixture.Session.Fingerprint {
		t.Fatalf("fingerprint = %q, want %q", got, fixture.Session.Fingerprint)
	}
}

func TestSessionCookiesMatchPython(t *testing.T) {
	setAuthEnv(t)
	fixture := loadAuthFixture(t)
	for _, testCase := range fixture.Session.Cases {
		t.Run(testCase.Name, func(t *testing.T) {
			handle := openTestStore(t)
			ctx := context.Background()
			for _, fingerprint := range testCase.RevokedSessions {
				if _, err := handle.RevokeSession(ctx, fingerprint, "member@example.com",
					"2999-01-01T00:00:00.000000+00:00"); err != nil {
					t.Fatalf("revoke session: %v", err)
				}
			}
			for _, pair := range testCase.RevokedAccounts {
				email, _ := pair[0].(string)
				before, _ := pair[1].(float64)
				moment := int64(before)
				if _, err := handle.RevokeAccountSessions(ctx, email, &moment); err != nil {
					t.Fatalf("revoke account: %v", err)
				}
			}
			now, monotonic := frozen(testCase.Now)
			manager := NewManager(handle, WithClock(now, monotonic))
			session, err := manager.ReadSession(ctx, testCase.Token)
			if err != nil {
				t.Fatalf("read session: %v", err)
			}
			if !testCase.Expect.Valid {
				if session != nil {
					t.Fatalf("session accepted, want rejected: %+v", *session)
				}
				return
			}
			if session == nil {
				t.Fatal("session rejected, want accepted")
			}
			want := Session{
				Email:     testCase.Expect.Email,
				Subject:   testCase.Expect.Sub,
				JTI:       testCase.Expect.JTI,
				IssuedAt:  testCase.Expect.IssuedAt,
				ExpiresAt: testCase.Expect.ExpiresAt,
			}
			if *session != want {
				t.Fatalf("session = %+v, want %+v", *session, want)
			}
		})
	}
}

// TestMintedSessionMatchesPython checks the cookie payload Go writes: same
// keys, same visible values and a 32-hex jti, so a Python process reading the
// cookie built here agrees with the fixture.
func TestMintedSessionMatchesPython(t *testing.T) {
	setAuthEnv(t)
	fixture := loadAuthFixture(t)
	issued := int64(fixture.Session.Payload["iat"].(float64))
	expires := int64(fixture.Session.Payload["exp"].(float64))
	now, monotonic := frozen(issued)
	manager := NewManager(openTestStore(t), WithClock(now, monotonic))
	token := manager.CreateSession(context.Background(), "Member@Example.com",
		"google-subject-1", "", "")
	payload, err := decodePayload(strings.SplitN(token, ".", 2)[0])
	if err != nil {
		t.Fatalf("decode minted payload: %v", err)
	}
	keys := make([]string, 0, len(payload))
	for key := range payload {
		keys = append(keys, key)
	}
	want := make([]string, 0, len(fixture.Session.Payload))
	for key := range fixture.Session.Payload {
		want = append(want, key)
	}
	sort.Strings(keys)
	sort.Strings(want)
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("payload keys = %v, want %v", keys, want)
	}
	if got := textOf(payload["email"]); got != "member@example.com" {
		t.Fatalf("payload email = %q, want member@example.com", got)
	}
	if got := textOf(payload["sub"]); got != "google-subject-1" {
		t.Fatalf("payload sub = %q, want google-subject-1", got)
	}
	if got, _ := intOf(payload["iat"]); got != issued {
		t.Fatalf("payload iat = %d, want %d", got, issued)
	}
	if got, _ := intOf(payload["exp"]); got != expires {
		t.Fatalf("payload exp = %d, want %d", got, expires)
	}
	if jti := textOf(payload["jti"]); len(jti) != 32 || strings.Contains(jti, "-") {
		t.Fatalf("payload jti = %q, want 32 hex characters", jti)
	}
}

func TestAuthorizationURLMatchesPython(t *testing.T) {
	setAuthEnv(t)
	fixture := loadAuthFixture(t)
	handle := openTestStore(t)
	sign := NewSignIn(NewManager(handle), handle)
	for _, entry := range fixture.Session.Authorization {
		got := sign.AuthorizationURL(entry.State, entry.SelectAccount)
		if got != entry.URL {
			t.Fatalf("state %q select_account=%v:\n got %s\nwant %s",
				entry.State, entry.SelectAccount, got, entry.URL)
		}
	}
}

func TestSignInMemberMatchesPython(t *testing.T) {
	setAuthEnv(t)
	fixture := loadAuthFixture(t)
	issued := int64(fixture.Session.Payload["iat"].(float64))
	for _, testCase := range fixture.Session.SignIn.Cases {
		t.Run(testCase.Name, func(t *testing.T) {
			handle := openTestStore(t)
			now, monotonic := frozen(issued)
			manager := NewManager(handle, WithClock(now, monotonic))
			sign := NewSignIn(manager, handle)
			identity := Identity{Email: stringValue(testCase.Identity["email"])}
			identity.Subject, _ = testCase.Identity["sub"].(string)
			// Only a JSON boolean is accepted, exactly like `is True`.
			identity.EmailVerified, _ = testCase.Identity["email_verified"].(bool)
			token, err := sign.SignInMember(context.Background(), identity, store.DeviceSignals{}, "", true)
			if err != nil {
				t.Fatalf("sign in: %v", err)
			}
			if (token != "") != testCase.SignedIn {
				t.Fatalf("signed in = %v, want %v", token != "", testCase.SignedIn)
			}
			if !testCase.SignedIn {
				return
			}
			read, err := manager.ReadSession(context.Background(), token)
			if err != nil || read == nil {
				t.Fatalf("freshly minted session rejected: %v", err)
			}
			if read.Email != testCase.Email {
				t.Fatalf("session email = %q, want %q", read.Email, testCase.Email)
			}
		})
	}
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func TestDevicesMatchPython(t *testing.T) {
	fixture := loadAuthFixture(t)
	for _, agent := range fixture.Devices.Agents {
		if got := store.CleanUserAgent(agent.UserAgent); got != agent.Clean {
			t.Fatalf("CleanUserAgent(%q) = %q, want %q", agent.UserAgent, got, agent.Clean)
		}
		if got := store.AgentHash(agent.UserAgent); got != agent.Hash {
			t.Fatalf("AgentHash(%q) = %q, want %q", agent.UserAgent, got, agent.Hash)
		}
		got := jsonValue(t, store.DescribeAgent(agent.UserAgent).Payload())
		if !reflect.DeepEqual(got, normalize(agent.Describe)) {
			t.Fatalf("DescribeAgent(%q) = %v, want %v", agent.UserAgent, got, agent.Describe)
		}
	}
	for _, address := range fixture.Devices.Addresses {
		if got := store.CleanIP(address.IP); got != address.Clean {
			t.Fatalf("CleanIP(%q) = %q, want %q", address.IP, got, address.Clean)
		}
		if got := store.Network(address.IP); got != address.Network {
			t.Fatalf("Network(%q) = %q, want %q", address.IP, got, address.Network)
		}
	}
}

func TestRedactMatchesPython(t *testing.T) {
	fixture := loadAuthFixture(t)
	for _, entry := range fixture.Redact {
		if got := store.Redact(entry.Text); got != entry.Redacted {
			t.Fatalf("Redact(%q) = %q, want %q", entry.Text, got, entry.Redacted)
		}
	}
}

func jsonValue(t *testing.T, value any) any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return normalize(decoded)
}

// normalize converts every number to float64 so a Go int and a Python int
// compare equal after a JSON round trip.
func normalize(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			typed[key] = normalize(item)
		}
		return typed
	case []any:
		for index, item := range typed {
			typed[index] = normalize(item)
		}
		return typed
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	default:
		return value
	}
}

func TestLoginLimitsMatchPython(t *testing.T) {
	setAuthEnv(t)
	fixture := loadAuthFixture(t)
	for _, testCase := range fixture.LoginLimits.Cases {
		t.Run(testCase.Name, func(t *testing.T) {
			handle := openTestStore(t)
			ctx := context.Background()
			if _, err := handle.DB().ExecContext(ctx,
				"UPDATE login_rate_limit_settings SET attempts=?, window_seconds=?, cooldown_seconds=? WHERE id=1",
				testCase.Settings[0], testCase.Settings[1], testCase.Settings[2]); err != nil {
				t.Fatalf("seed settings: %v", err)
			}
			var clock time.Time
			limiter := NewLoginLimits(handle, func() time.Time { return clock })
			for index, step := range testCase.Steps {
				clock = seconds(step.Now)
				retry, err := limiter.Admit(ctx, step.Peer, step.Phase)
				want := testCase.Results[index]
				if !want.OK {
					if err == nil {
						t.Fatalf("step %d: admitted %q, want an error", index, step.Peer)
					}
					continue
				}
				if err != nil {
					t.Fatalf("step %d: admit: %v", index, err)
				}
				if retry != want.RetryAfter {
					t.Fatalf("step %d (t=%.0f): retry_after = %d, want %d",
						index, step.Now, retry, want.RetryAfter)
				}
			}
		})
	}
}

func TestRateLimitPoliciesMatchPython(t *testing.T) {
	fixture := loadAuthFixture(t)
	policies, err := NewRateLimits(openTestStore(t), nil).Policies(context.Background())
	if err != nil {
		t.Fatalf("policies: %v", err)
	}
	if len(policies) != len(fixture.RateLimits.Defaults) {
		t.Fatalf("policy count = %d, want %d", len(policies), len(fixture.RateLimits.Defaults))
	}
	for category, want := range fixture.RateLimits.Defaults {
		got, known := policies[category]
		if !known {
			t.Fatalf("policy %q missing", category)
		}
		if got != want {
			t.Fatalf("policy %q = %+v, want %+v", category, got, want)
		}
	}
	for _, entry := range RatePolicies {
		want, known := fixture.RateLimits.Policies[entry.ID]
		if !known {
			t.Fatalf("policy metadata for %q missing from fixture", entry.ID)
		}
		if entry.Info.Title != want.Title || entry.Info.Description != want.Description ||
			entry.Info.Concurrency != want.Concurrency {
			t.Fatalf("policy metadata %q = %+v, want %+v", entry.ID, entry.Info, want)
		}
	}
}

func TestRateLimitsMatchPython(t *testing.T) {
	fixture := loadAuthFixture(t)
	for _, testCase := range fixture.RateLimits.Cases {
		t.Run(testCase.Name, func(t *testing.T) {
			handle := openTestStore(t)
			ctx := context.Background()
			settings := map[string]RatePolicy{}
			for category, policy := range fixture.RateLimits.Defaults {
				settings[category] = policy
			}
			for category, overrides := range testCase.Settings {
				policy := settings[category]
				applyPolicy(&policy, overrides)
				settings[category] = policy
			}
			encoded, err := json.Marshal(settings)
			if err != nil {
				t.Fatalf("encode settings: %v", err)
			}
			if _, err := handle.DB().ExecContext(ctx,
				"UPDATE api_rate_limit_settings SET payload = ? WHERE id = 1", string(encoded)); err != nil {
				t.Fatalf("seed settings: %v", err)
			}
			var clock time.Time
			limiter := NewRateLimits(handle, func() time.Time { return clock })
			decisions := map[int]Decision{}
			step := 0
			for index, want := range testCase.Results {
				if raw, present := testCase.Steps[step]["release"]; present {
					var slot int
					if err := json.Unmarshal(raw, &slot); err != nil {
						t.Fatalf("step %d: decode release: %v", step, err)
					}
					decision := decisions[slot]
					decision.Release()
					decisions[slot] = decision
					step++
				}
				var admit map[string]any
				if err := json.Unmarshal(testCase.Steps[step]["admit"], &admit); err != nil {
					t.Fatalf("step %d: decode admit: %v", step, err)
				}
				clock = seconds(admit["now"].(float64))
				decision, err := limiter.Admit(ctx, text(admit["category"]), text(admit["key"]),
					text(admit["peer"]), text(admit["path"]))
				if err != nil {
					t.Fatalf("step %d: admit: %v", step, err)
				}
				decisions[index] = decision
				step++
				if decision.RetryAfter != want.RetryAfter {
					t.Fatalf("step %d: retry_after = %d, want %d",
						index, decision.RetryAfter, want.RetryAfter)
				}
				if decision.Category != want.Category {
					t.Fatalf("step %d: category = %q, want %q",
						index, decision.Category, want.Category)
				}
				if decision.Concurrent != want.Concurrent {
					t.Fatalf("step %d: concurrent = %v, want %v",
						index, decision.Concurrent, want.Concurrent)
				}
			}
		})
	}
}

func applyPolicy(policy *RatePolicy, overrides map[string]any) {
	for name, value := range overrides {
		switch name {
		case "enabled":
			policy.Enabled, _ = value.(bool)
		case "attempts":
			policy.Attempts = int(value.(float64))
		case "window_seconds":
			policy.WindowSeconds = int(value.(float64))
		case "cooldown_seconds":
			policy.CooldownSeconds = int(value.(float64))
		case "concurrency":
			policy.Concurrency = int(value.(float64))
		}
	}
}

func text(value any) string {
	encoded, _ := value.(string)
	return encoded
}

func seconds(value float64) time.Time {
	whole := math.Floor(value)
	return time.Unix(int64(whole), int64(math.Round((value-whole)*1e9))).UTC()
}
