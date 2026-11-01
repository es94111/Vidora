package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Turnstile endpoint, overridable in tests.
const turnstileSiteVerify = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

// TurnstileConfig is the browser-facing half plus the secret used server-side.
type TurnstileConfig struct {
	Enabled  bool
	SiteKey  string
	Action   string
	Hostname string
	Secret   string
}

// TurnstileEnabled reports whether the challenge is active.
//
// A blank setting falls back to "on when any key is configured": a partial key
// pair must fail validation instead of silently dropping the protection.
func TurnstileEnabled() (bool, error) {
	value := strings.TrimSpace(os.Getenv("VIDORA_TURNSTILE_ENABLED"))
	if value == "" {
		configured := strings.TrimSpace(os.Getenv("VIDORA_TURNSTILE_SITE_KEY")) != "" ||
			strings.TrimSpace(os.Getenv("VIDORA_TURNSTILE_SECRET_KEY")) != ""
		value = "0"
		if configured {
			value = "1"
		}
	}
	if value != "0" && value != "1" {
		return false, errors.New("VIDORA_TURNSTILE_ENABLED must be 0 or 1.")
	}
	return value == "1", nil
}

// TurnstileConfigFromEnv resolves the challenge configuration.
func TurnstileConfigFromEnv(config Config) (TurnstileConfig, error) {
	active, err := TurnstileEnabled()
	if err != nil {
		return TurnstileConfig{}, err
	}
	siteKey := strings.TrimSpace(os.Getenv("VIDORA_TURNSTILE_SITE_KEY"))
	secret := strings.TrimSpace(os.Getenv("VIDORA_TURNSTILE_SECRET_KEY"))
	hostname := ""
	if parsed, err := url.Parse(config.RedirectURI); err == nil {
		hostname = parsed.Hostname()
	}
	if active && (!config.Enabled() || siteKey == "" || secret == "" || hostname == "") {
		return TurnstileConfig{}, errors.New(
			"Turnstile requires Google OAuth, VIDORA_TURNSTILE_SITE_KEY and VIDORA_TURNSTILE_SECRET_KEY.")
	}
	if !active {
		siteKey = ""
	}
	return TurnstileConfig{Enabled: active, SiteKey: siteKey, Action: "login", Hostname: hostname, Secret: secret}, nil
}

// Verifier checks Turnstile responses.
type Verifier struct {
	states   *StateStore
	client   *http.Client
	endpoint string
	config   func() (TurnstileConfig, error)
	now      func() time.Time
}

// VerifierOption customises a Verifier.
type VerifierOption func(*Verifier)

// WithVerifierHTTP replaces the HTTP client and endpoint (tests only).
func WithVerifierHTTP(client *http.Client, endpoint string) VerifierOption {
	return func(v *Verifier) {
		if client != nil {
			v.client = client
		}
		if endpoint != "" {
			v.endpoint = endpoint
		}
	}
}

// WithVerifierClock replaces the clock used for the challenge age check.
func WithVerifierClock(now func() time.Time) VerifierOption {
	return func(v *Verifier) { v.now = now }
}

// NewVerifier builds a Turnstile verifier on a shared state store.
func NewVerifier(states *StateStore, config func() (TurnstileConfig, error), options ...VerifierOption) *Verifier {
	verifier := &Verifier{
		states:   states,
		client:   &http.Client{Timeout: 10 * time.Second},
		endpoint: turnstileSiteVerify,
		config:   config,
		now:      time.Now,
	}
	for _, option := range options {
		option(verifier)
	}
	return verifier
}

// Verify admits one Turnstile response. A nil error means the visitor proved
// they are human.
func (v *Verifier) Verify(ctx context.Context, token string) error {
	config, err := v.config()
	if err != nil {
		return err
	}
	if !config.Enabled {
		return nil
	}
	if token == "" || len(token) > 2048 {
		return errors.New("請先完成登入驗證。")
	}
	if err := v.states.ReserveChallenge(token); err != nil {
		return err
	}
	form := url.Values{"secret": {config.Secret}, "response": {token}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, v.endpoint,
		strings.NewReader(form.Encode()))
	if err != nil {
		return errors.New("登入驗證失敗或服務暫時無法使用，請重新驗證。")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	invalid := errors.New("登入驗證失敗或服務暫時無法使用，請重新驗證。")
	response, err := v.client.Do(request)
	if err != nil {
		return invalid
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 64*1024))
	if err != nil {
		return invalid
	}
	var result struct {
		Success     bool   `json:"success"`
		Hostname    string `json:"hostname"`
		Action      string `json:"action"`
		ChallengeTS string `json:"challenge_ts"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return invalid
	}
	issued, err := time.Parse(time.RFC3339, strings.Replace(result.ChallengeTS, "Z", "+00:00", 1))
	if err != nil {
		return invalid
	}
	age := v.now().Sub(issued).Seconds()
	if !result.Success || result.Hostname != config.Hostname || result.Action != config.Action ||
		age < 0 || age > 300 {
		return invalid
	}
	return nil
}

// String renders the config for logs without the secret.
func (c TurnstileConfig) String() string {
	return fmt.Sprintf("turnstile(enabled=%t, action=%s, hostname=%s)", c.Enabled, c.Action, c.Hostname)
}
