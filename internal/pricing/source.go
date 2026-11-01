package pricing

import (
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/textlayout"
)

// Getenv reads one environment variable; tests inject their own lookup.
type Getenv func(string) string

func lookupEnv(getenv Getenv) Getenv {
	if getenv != nil {
		return getenv
	}
	return os.Getenv
}

func envValue(getenv Getenv, name string) string {
	return strings.TrimFunc(lookupEnv(getenv)(name), textlayout.IsSpace)
}

// SourceURL resolves VIDORA_PRICING_URL, rejecting anything that is not a
// credential-free HTTP(S) URL.
func SourceURL(getenv Getenv) (string, error) {
	value := envValue(getenv, "VIDORA_PRICING_URL")
	if value == "" {
		return DefaultSourceURL, nil
	}
	if len([]rune(value)) > MaxURLLength {
		return "", admin.New(502, "VIDORA_PRICING_URL 過長。")
	}
	parsed, err := url.Parse(value)
	if err != nil || !validSourceURL(parsed) {
		return "", admin.New(502, "VIDORA_PRICING_URL 必須是沒有帳密的 HTTP(S) 網址。")
	}
	return value, nil
}

func validSourceURL(parsed *url.URL) bool {
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	if parsed.Hostname() == "" {
		return false
	}
	if parsed.User != nil {
		_, hasPassword := parsed.User.Password()
		if parsed.User.Username() != "" || hasPassword {
			return false
		}
	}
	return true
}

// SyncHours resolves VIDORA_PRICING_SYNC_HOURS; 0 disables automatic syncs.
func SyncHours(getenv Getenv) int {
	raw := envValue(getenv, "VIDORA_PRICING_SYNC_HOURS")
	if raw == "" {
		return DefaultSyncHours
	}
	hours, err := strconv.Atoi(raw)
	if err != nil {
		return DefaultSyncHours
	}
	if hours < 0 || hours > MaxSyncHours {
		return DefaultSyncHours
	}
	return hours
}

// parseTime reads the timestamps stored in the state row. An unparseable value
// reads as unknown so the caller schedules a sync instead of trusting it.
func parseTime(value *string) *time.Time {
	if value == nil || *value == "" {
		return nil
	}
	text := *value
	layouts := []string{
		time.RFC3339Nano,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, text); err == nil {
			parsed = parsed.UTC()
			return &parsed
		}
	}
	return nil
}

// formatTime writes the timestamp the way datetime.isoformat() does for a UTC
// value with microseconds: "2026-01-01T00:00:00.000000+00:00".
func formatTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000000+00:00")
}

// Due reports whether the source must be checked now.
func Due(state *State, now time.Time, url string, getenv Getenv) bool {
	hours := SyncHours(getenv)
	if hours == 0 {
		return false
	}
	if state == nil || state.SourceURL != url || state.FetchedAt == nil || *state.FetchedAt == "" {
		return true
	}
	if state.Status == "error" {
		checked := parseTime(state.CheckedAt)
		return checked == nil || now.Sub(*checked) >= RetryAfterError*time.Second
	}
	checked := parseTime(state.CheckedAt)
	if checked == nil {
		checked = parseTime(state.FetchedAt)
	}
	return checked == nil || now.Sub(*checked) >= time.Duration(hours)*time.Hour
}

// sanitizeError strips control characters and caps the failure text stored in
// the state row.
func sanitizeError(message string) string {
	cleaned := controlRe.ReplaceAllString(message, " ")
	runes := []rune(cleaned)
	if len(runes) > MaxErrorLength {
		cleaned = string(runes[:MaxErrorLength])
	}
	return cleaned
}
