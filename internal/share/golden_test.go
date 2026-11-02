package share

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// now is the instant the exporter froze its fixtures at.
const now int64 = 1700000000

// The fixture was captured from the Python module during the port and is frozen
// from v1.46.0 on, so a divergence in validation, status, hashing or token
// derivation fails here before it can reach a viewer.
const fixturePath = "testdata/share.json"

type shareFixture struct {
	Constants struct {
		TokenPattern       string   `json:"token_pattern"`
		ViewCookie         string   `json:"view_cookie"`
		GoogleCookie       string   `json:"google_cookie"`
		ViewTTL            int64    `json:"view_ttl"`
		HistoryDays        int64    `json:"history_days"`
		PasswordIterations int      `json:"password_iterations"`
		DefaultWatermark   string   `json:"default_watermark"`
		SettingsFields     []string `json:"settings_fields"`
	} `json:"constants"`
	Emails []struct {
		Value   string `json:"value"`
		Email   string `json:"email"`
		Status  int    `json:"status"`
		Message string `json:"message"`
	} `json:"emails"`
	Masks []struct {
		Value  string `json:"value"`
		Masked string `json:"masked"`
	} `json:"masks"`
	Password struct {
		Encoded  string `json:"encoded"`
		Attempts []struct {
			Password string `json:"password"`
			Encoded  string `json:"encoded"`
			Matches  bool   `json:"matches"`
		} `json:"attempts"`
	} `json:"password"`
	Tokens []struct {
		ShareID string `json:"share_id"`
		Token   string `json:"token"`
	} `json:"tokens"`
	Settings []struct {
		Name    string         `json:"name"`
		Payload map[string]any `json:"payload"`
		Current map[string]any `json:"current"`
		Result  map[string]any `json:"settings"`
		Status  int            `json:"status"`
		Message string         `json:"message"`
	} `json:"settings"`
	Status []struct {
		Name     string         `json:"name"`
		Row      map[string]any `json:"row"`
		Now      int64          `json:"now"`
		Capacity bool           `json:"capacity"`
		Result   string         `json:"status"`
	} `json:"status"`
}

func loadFixture(t *testing.T) shareFixture {
	t.Helper()
	raw, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture shareFixture
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return fixture
}

// fixtureRow turns one fixture object into a row the way the SQLite driver would
// hand it over: integers arrive as int64, not as json.Number.
func fixtureRow(t *testing.T, value map[string]any) row {
	t.Helper()
	entry := make(row, len(value))
	for key, item := range value {
		if number, ok := item.(json.Number); ok {
			parsed, err := number.Int64()
			if err != nil {
				t.Fatalf("fixture %s: %v", key, err)
			}
			entry[key] = parsed
			continue
		}
		entry[key] = item
	}
	return entry
}

// canonical renders a mixed map so a fixture value and a computed value can be
// compared without caring which numeric type either side used.
func canonical(t *testing.T, value map[string]any) string {
	t.Helper()
	normalised := make(map[string]any, len(value))
	for key, item := range value {
		switch typed := item.(type) {
		case json.Number:
			number, err := typed.Int64()
			if err != nil {
				normalised[key] = typed.String()
				continue
			}
			normalised[key] = number
		default:
			normalised[key] = item
		}
	}
	encoded, err := json.Marshal(normalised)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(encoded)
}

func settingsMap(settings Settings) map[string]any {
	optional := func(value *int64) any {
		if value == nil {
			return nil
		}
		return *value
	}
	flag := func(value bool) int64 {
		if value {
			return 1
		}
		return 0
	}
	return map[string]any{
		"label":               settings.Label,
		"password_hash":       settings.PasswordHash,
		"expires_at":          optional(settings.ExpiresAt),
		"max_views":           optional(settings.MaxViews),
		"allowed_emails_json": settings.AllowedEmailsJSON,
		"watermark_enabled":   flag(settings.WatermarkEnabled),
		"watermark_text":      settings.WatermarkText,
		"subtitles_enabled":   flag(settings.SubtitlesEnabled),
		"allow_chapters":      flag(settings.AllowChapters),
	}
}

func TestConstantsMatchPython(t *testing.T) {
	fixture := loadFixture(t)
	if ViewTTL != fixture.Constants.ViewTTL {
		t.Errorf("ViewTTL = %d, want %d", ViewTTL, fixture.Constants.ViewTTL)
	}
	if HistoryDays != fixture.Constants.HistoryDays {
		t.Errorf("HistoryDays = %d, want %d", HistoryDays, fixture.Constants.HistoryDays)
	}
	if PasswordIterations != fixture.Constants.PasswordIterations {
		t.Errorf("PasswordIterations = %d, want %d", PasswordIterations, fixture.Constants.PasswordIterations)
	}
	if ViewCookie != fixture.Constants.ViewCookie {
		t.Errorf("ViewCookie = %q, want %q", ViewCookie, fixture.Constants.ViewCookie)
	}
	if GoogleCookie != fixture.Constants.GoogleCookie {
		t.Errorf("GoogleCookie = %q, want %q", GoogleCookie, fixture.Constants.GoogleCookie)
	}
	if DefaultWatermark != fixture.Constants.DefaultWatermark {
		t.Errorf("DefaultWatermark = %q, want %q", DefaultWatermark, fixture.Constants.DefaultWatermark)
	}
	if TokenPattern != fixture.Constants.TokenPattern {
		t.Errorf("TokenPattern = %q, want %q", TokenPattern, fixture.Constants.TokenPattern)
	}
	for _, field := range fixture.Constants.SettingsFields {
		if !settingFields[field] {
			t.Errorf("settingFields is missing %q", field)
		}
	}
	if len(settingFields) != len(fixture.Constants.SettingsFields) {
		t.Errorf("settingFields has %d entries, want %d", len(settingFields),
			len(fixture.Constants.SettingsFields))
	}
}

func TestEmailMatchesPython(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.Emails {
		address, err := Email(item.Value)
		if item.Status != 0 {
			status, message := StatusOf(err)
			if status != item.Status || message != item.Message {
				t.Errorf("Email(%q) = %d %q, want %d %q", item.Value, status, message,
					item.Status, item.Message)
			}
			continue
		}
		if err != nil {
			t.Errorf("Email(%q) = %v, want %q", item.Value, err, item.Email)
			continue
		}
		if address != item.Email {
			t.Errorf("Email(%q) = %q, want %q", item.Value, address, item.Email)
		}
	}
}

func TestMaskedEmailMatchesPython(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.Masks {
		if masked := MaskedEmail(item.Value); masked != item.Masked {
			t.Errorf("MaskedEmail(%q) = %q, want %q", item.Value, masked, item.Masked)
		}
	}
}

func TestPasswordFixtures(t *testing.T) {
	fixture := loadFixture(t)
	for _, attempt := range fixture.Password.Attempts {
		if matches := PasswordMatches(attempt.Password, attempt.Encoded); matches != attempt.Matches {
			t.Errorf("PasswordMatches(%q, %q) = %v, want %v", attempt.Password, attempt.Encoded,
				matches, attempt.Matches)
		}
	}
	salt, err := saltOf(fixture.Password.Encoded)
	if err != nil {
		t.Fatalf("salt: %v", err)
	}
	if encoded := passwordHash("correct horse battery", salt); encoded != fixture.Password.Encoded {
		t.Errorf("passwordHash = %q, want %q", encoded, fixture.Password.Encoded)
	}
}

func saltOf(encoded string) (string, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 {
		return "", fmt.Errorf("%q is not a pbkdf2 string", encoded)
	}
	return parts[2], nil
}

// fixtureSecret is the VIDORA_SESSION_SECRET the exporter froze the MACs with.
var fixtureSecret = strings.Repeat("s", 40)

func TestTokenDerivationMatchesPython(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.Tokens {
		token := Token(fixtureSecret, item.ShareID)
		if token != item.Token {
			t.Errorf("Token(%q) = %q, want %q", item.ShareID, token, item.Token)
		}
		if !ValidToken(token) {
			t.Errorf("ValidToken(%q) = false", token)
		}
		if shareID, ok := tokenShareID(fixtureSecret, token); !ok || shareID != item.ShareID {
			t.Errorf("tokenShareID(%q) = %q, %v, want %q", token, shareID, ok, item.ShareID)
		}
		// The last URL-safe character can be a different value's alias: flipping
		// the MAC must not resolve.
		tampered := token[:len(token)-1] + string(flipURLSafe(token[len(token)-1]))
		if _, ok := tokenShareID(fixtureSecret, tampered); ok {
			t.Errorf("tokenShareID accepted a tampered token %q", tampered)
		}
	}
}

func flipURLSafe(char byte) byte {
	if char == 'A' {
		return 'B'
	}
	return 'A'
}

func TestSettingsMatchPython(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.Settings {
		var current *Share
		if item.Current != nil {
			scanned := scanShare(fixtureRow(t, item.Current))
			current = &scanned
		}
		// The payload is re-marshalled so json.Number survives; a float-valued
		// max_views must stay a float so the integer-only rule is exercised.
		settings, err := SettingsFromPayload(item.Payload, now, current)
		if item.Status != 0 || item.Result == nil {
			status, message := StatusOf(err)
			if status != item.Status || message != item.Message {
				t.Errorf("%s: = %d %q, want %d %q", item.Name, status, message,
					item.Status, item.Message)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", item.Name, err)
			continue
		}
		// A newly typed password is salted randomly, so its hash can never equal
		// the frozen fixture byte for byte. Prove the same password verifies
		// instead, then compare every other field exactly.
		if typed, ok := item.Payload["password"].(string); ok && typed != "" {
			if !PasswordMatches(typed, settings.PasswordHash) {
				t.Errorf("%s: generated hash does not verify the typed password", item.Name)
			}
			settings.PasswordHash, _ = item.Result["password_hash"].(string)
		}
		got, want := canonical(t, settingsMap(settings)), canonical(t, item.Result)
		if got != want {
			t.Errorf("%s: settings = %s, want %s", item.Name, got, want)
		}
	}
}

func TestStatusMatchesPython(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.Status {
		scanned := scanShare(fixtureRow(t, item.Row))
		if status := Status(&scanned, item.Now, item.Capacity); status != item.Result {
			t.Errorf("%s: status = %q, want %q", item.Name, status, item.Result)
		}
	}
}

func TestStatusMessages(t *testing.T) {
	wanted := map[string]string{
		StateExpired:       "這個分享連結已到期。",
		StateExhausted:     "這個分享連結已達觀看次數上限。",
		StateRevoked:       "這個分享連結已取消。",
		StateSourceChanged: "影片來源已變更，請向分享者索取新連結。",
		StateUnavailable:   "這個分享連結已無法使用。",
	}
	for status, message := range wanted {
		if got := statusMessage(status); got != message {
			t.Errorf("statusMessage(%q) = %q, want %q", status, got, message)
		}
	}
}
