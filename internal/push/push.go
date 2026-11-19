// Package push delivers iPhone notifications through Apple Push Notification
// service (APNs) when a transcription finishes.
//
// It speaks the token-based HTTP/2 provider API directly: an ES256 JWT signed
// with the team's .p8 key authorizes each request, and nothing is retried — a
// missed alert is only a convenience lost, never a job outcome changed.
package push

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// APNs hosts. A device token is only valid on the host matching the
// environment it was issued for.
const (
	ProductionHost = "https://api.push.apple.com"
	SandboxHost    = "https://api.sandbox.push.apple.com"
)

// Environments a device registers with.
const (
	EnvironmentProduction  = "production"
	EnvironmentDevelopment = "development"
)

// Environment variables that configure APNs. All four or none.
const (
	EnvKeyID     = "VIDORA_APNS_KEY_ID"
	EnvTeamID    = "VIDORA_APNS_TEAM_ID"
	EnvTopic     = "VIDORA_APNS_TOPIC"
	EnvKeyBase64 = "VIDORA_APNS_KEY_BASE64"
)

// tokenLifetime is how long one provider JWT is reused. Apple rejects tokens
// older than an hour and throttles refreshes faster than every 20 minutes.
const tokenLifetime = 50 * time.Minute

// SendTimeout bounds one device delivery.
const SendTimeout = 10 * time.Second

var (
	appleIDPattern = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	topicPattern   = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	// TokenPattern is the device-token shape the registration endpoint accepts.
	TokenPattern = regexp.MustCompile(`^[0-9a-fA-F]{64,200}$`)
)

// Config is the provider identity: the key id and team that signed the .p8
// key, the app's bundle id as the topic, and the P-256 key itself.
type Config struct {
	KeyID  string
	TeamID string
	Topic  string
	Key    *ecdsa.PrivateKey
}

// ConfigFromEnv reads the APNs settings. It returns nil when push is not
// configured at all, and an error when it is only partly configured or the key
// cannot be used — a half-configured deployment must not start and silently
// never notify anyone.
func ConfigFromEnv(getenv func(string) string) (*Config, error) {
	values := map[string]string{}
	set := 0
	for _, name := range []string{EnvKeyID, EnvTeamID, EnvTopic, EnvKeyBase64} {
		values[name] = strings.TrimSpace(getenv(name))
		if values[name] != "" {
			set++
		}
	}
	if set == 0 {
		return nil, nil
	}
	if set != 4 {
		missing := []string{}
		for _, name := range []string{EnvKeyID, EnvTeamID, EnvTopic, EnvKeyBase64} {
			if values[name] == "" {
				missing = append(missing, name)
			}
		}
		return nil, fmt.Errorf("APNs 推播設定不完整，缺少 %s", strings.Join(missing, "、"))
	}
	if !appleIDPattern.MatchString(values[EnvKeyID]) {
		return nil, fmt.Errorf("%s 必須是 10 碼大寫英數字", EnvKeyID)
	}
	if !appleIDPattern.MatchString(values[EnvTeamID]) {
		return nil, fmt.Errorf("%s 必須是 10 碼大寫英數字", EnvTeamID)
	}
	if !topicPattern.MatchString(values[EnvTopic]) {
		return nil, fmt.Errorf("%s 必須是 App 的 Bundle ID", EnvTopic)
	}
	key, err := ParseKey(values[EnvKeyBase64])
	if err != nil {
		return nil, fmt.Errorf("%s：%w", EnvKeyBase64, err)
	}
	return &Config{KeyID: values[EnvKeyID], TeamID: values[EnvTeamID], Topic: values[EnvTopic], Key: key}, nil
}

// ParseKey decodes the base64 of a .p8 file (PEM) — or of its DER body — into
// the P-256 signing key.
func ParseKey(encoded string) (*ecdsa.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(encoded), ""))
	if err != nil {
		return nil, errors.New("不是有效的 base64")
	}
	der := raw
	if block, _ := pem.Decode(raw); block != nil {
		der = block.Bytes
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, errors.New("無法解析 APNs .p8 金鑰")
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("APNs 金鑰必須是 P-256 EC 金鑰")
	}
	return key, nil
}

// Notification is one alert.
type Notification struct {
	Title    string
	Body     string
	ThreadID string
	Data     map[string]string
}

// Payload renders the APNs JSON body.
func (n Notification) Payload() ([]byte, error) {
	body := map[string]any{
		"aps": map[string]any{
			"alert":     map[string]string{"title": n.Title, "body": n.Body},
			"sound":     "default",
			"thread-id": n.ThreadID,
		},
	}
	for key, value := range n.Data {
		body[key] = value
	}
	return json.Marshal(body)
}

// Result is APNs' verdict on one delivery.
type Result struct {
	Status int
	Reason string
}

// Gone reports whether the token is permanently unusable and should be
// forgotten.
func (r Result) Gone() bool {
	if r.Status == http.StatusGone {
		return true
	}
	switch r.Reason {
	case "BadDeviceToken", "Unregistered", "DeviceTokenNotForTopic":
		return true
	}
	return false
}

// Client sends notifications for one provider identity.
type Client struct {
	config Config
	http   *http.Client
	hosts  map[string]string
	now    func() time.Time

	mu     sync.Mutex
	token  string
	issued time.Time
}

// Option customises a Client.
type Option func(*Client)

// WithHTTPClient replaces the HTTP client (tests point it at a TLS stub).
func WithHTTPClient(client *http.Client) Option {
	return func(c *Client) { c.http = client }
}

// WithHosts replaces the production and sandbox base URLs.
func WithHosts(production, sandbox string) Option {
	return func(c *Client) {
		c.hosts = map[string]string{EnvironmentProduction: production, EnvironmentDevelopment: sandbox}
	}
}

// WithClock replaces the clock used for the JWT.
func WithClock(now func() time.Time) Option {
	return func(c *Client) { c.now = now }
}

// NewClient builds a client. The default transport negotiates HTTP/2, which
// APNs requires.
func NewClient(config Config, options ...Option) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ForceAttemptHTTP2 = true
	client := &Client{
		config: config,
		http:   &http.Client{Transport: transport, Timeout: SendTimeout},
		hosts:  map[string]string{EnvironmentProduction: ProductionHost, EnvironmentDevelopment: SandboxHost},
		now:    time.Now,
	}
	for _, option := range options {
		option(client)
	}
	return client
}

// providerToken returns the cached JWT, minting a new one when it is older
// than tokenLifetime.
func (c *Client) providerToken() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.token != "" && now.Sub(c.issued) < tokenLifetime {
		return c.token, nil
	}
	token, err := SignToken(c.config, now)
	if err != nil {
		return "", err
	}
	c.token, c.issued = token, now
	return token, nil
}

// dropProviderToken forces a fresh JWT for the next delivery after APNs
// rejected the current one.
func (c *Client) dropProviderToken() {
	c.mu.Lock()
	c.token = ""
	c.mu.Unlock()
}

// SignToken mints the ES256 provider JWT: header {alg, kid}, claims {iss, iat}.
func SignToken(config Config, now time.Time) (string, error) {
	if config.Key == nil {
		return "", errors.New("APNs 金鑰未設定")
	}
	header, err := json.Marshal(map[string]string{"alg": "ES256", "kid": config.KeyID})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{"iss": config.TeamID, "iat": now.Unix()})
	if err != nil {
		return "", err
	}
	signing := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, config.Key, digest[:])
	if err != nil {
		return "", err
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return signing + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// Send delivers one notification to one device. A transport failure is an
// error; an APNs rejection is a Result with its status and reason.
func (c *Client) Send(ctx context.Context, deviceToken, environment string, notification Notification) (Result, error) {
	host, ok := c.hosts[environment]
	if !ok {
		return Result{}, fmt.Errorf("unknown push environment %q", environment)
	}
	if !TokenPattern.MatchString(deviceToken) {
		return Result{Status: http.StatusBadRequest, Reason: "BadDeviceToken"}, nil
	}
	payload, err := notification.Payload()
	if err != nil {
		return Result{}, err
	}
	jwt, err := c.providerToken()
	if err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, SendTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		host+"/3/device/"+strings.ToLower(deviceToken), bytes.NewReader(payload))
	if err != nil {
		return Result{}, err
	}
	request.Header.Set("authorization", "bearer "+jwt)
	request.Header.Set("apns-topic", c.config.Topic)
	request.Header.Set("apns-push-type", "alert")
	request.Header.Set("apns-priority", "10")
	request.Header.Set("apns-expiration", fmt.Sprint(c.now().Add(24*time.Hour).Unix()))
	if notification.ThreadID != "" {
		request.Header.Set("apns-collapse-id", collapseID(notification))
	}
	request.Header.Set("content-type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return Result{}, err
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	result := Result{Status: response.StatusCode}
	if response.StatusCode != http.StatusOK {
		var reason struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(body, &reason)
		result.Reason = reason.Reason
		if result.Reason == "ExpiredProviderToken" || result.Reason == "InvalidProviderToken" {
			c.dropProviderToken()
		}
	}
	return result, nil
}

// collapseID keeps one alert per job, so a retried job does not stack up
// duplicate banners. APNs caps the id at 64 bytes.
func collapseID(notification Notification) string {
	id := notification.Data["job_id"]
	if id == "" {
		id = notification.ThreadID
	}
	if len(id) > 64 {
		id = id[:64]
	}
	return id
}
