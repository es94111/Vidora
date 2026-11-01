package share

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// DefaultWatermark is the text burned into a shared player when the owner does
// not choose one.
const DefaultWatermark = "僅供授權觀看"

// Settings is the editable part of a share link, after validation. It mirrors
// the dict share._settings returns, including the stored JSON form of the
// allowlist so "did anything change" can be decided byte for byte.
type Settings struct {
	Label             string
	PasswordHash      string
	ExpiresAt         *int64
	MaxViews          *int64
	AllowedEmailsJSON string
	AllowedEmails     []string
	WatermarkEnabled  bool
	WatermarkText     string
	SubtitlesEnabled  bool
	AllowChapters     bool
}

// SettingsFromPayload validates a create (current == nil) or edit payload.
//
// Update semantics match Python: a field that is absent inherits from current,
// except the password, where absence means "keep the stored hash" and an empty
// string means "remove the password".
func SettingsFromPayload(payload map[string]any, now int64, current *Share) (Settings, error) {
	if payload == nil {
		return Settings{}, newError(StatusBadRequest, "分享設定必須是物件。")
	}
	settings := Settings{
		Label:             "",
		WatermarkEnabled:  true,
		WatermarkText:     DefaultWatermark,
		SubtitlesEnabled:  true,
		AllowedEmailsJSON: "[]",
	}
	if current != nil {
		settings.Label = current.Label
		settings.MaxViews = current.MaxViews
		settings.WatermarkText = current.WatermarkText
		settings.WatermarkEnabled = current.WatermarkEnabled
		settings.SubtitlesEnabled = current.SubtitlesEnabled
		settings.AllowChapters = current.AllowChaptersFlag
		settings.AllowedEmailsJSON = current.AllowedEmailsJSON
		if recipients, ok := decodeEmails(current.AllowedEmailsJSON); ok {
			settings.AllowedEmails = recipients
		}
	}

	label, err := text(valueOr(payload, "label", settings.Label), "分享名稱", 80)
	if err != nil {
		return Settings{}, err
	}
	settings.Label = label

	password := ""
	if raw, present := payload["password"]; present {
		typed, ok := raw.(string)
		if !ok || (typed != "" && (len([]rune(typed)) < 8 || len([]rune(typed)) > 128)) {
			return Settings{}, newError(StatusBadRequest, "分享密碼需為 8–128 個字元。")
		}
		password = typed
	}

	switch {
	case current != nil && !has(payload, "password"):
		settings.PasswordHash = current.PasswordHash
	case password != "":
		hash, err := NewPasswordHash(password)
		if err != nil {
			return Settings{}, err
		}
		settings.PasswordHash = hash
	}

	if current != nil && !has(payload, "expires_at") {
		settings.ExpiresAt = current.ExpiresAt
	} else {
		expires, err := parseExpiry(payload["expires_at"], now)
		if err != nil {
			return Settings{}, err
		}
		settings.ExpiresAt = expires
	}

	maxViews := settings.MaxViews
	if raw, present := payload["max_views"]; present {
		if raw != nil {
			value, ok := integer(raw)
			if !ok || value < 1 || value > 1_000_000 {
				return Settings{}, newError(StatusBadRequest, "觀看上限需為 1–1000000 的整數，或留空表示不限。")
			}
			maxViews = &value
		} else {
			maxViews = nil
		}
	}
	settings.MaxViews = maxViews

	recipients := anyList(settings.AllowedEmails)
	if raw, present := payload["allowed_emails"]; present {
		list, err := emailList(raw)
		if err != nil {
			return Settings{}, err
		}
		recipients = list
	}
	sorted, err := normaliseEmails(recipients)
	if err != nil {
		return Settings{}, err
	}
	settings.AllowedEmails = sorted
	settings.AllowedEmailsJSON = encodeEmails(sorted)

	watermark, err := booleanValue(valueOr(payload, "watermark_enabled", settings.WatermarkEnabled),
		"watermark_enabled")
	if err != nil {
		return Settings{}, err
	}
	settings.WatermarkEnabled = watermark

	watermarkText, err := text(valueOr(payload, "watermark_text", settings.WatermarkText), "浮水印文字", 80)
	if err != nil {
		return Settings{}, err
	}
	settings.WatermarkText = watermarkText

	subtitles, err := booleanValue(valueOr(payload, "subtitles_enabled", settings.SubtitlesEnabled),
		"subtitles_enabled")
	if err != nil {
		return Settings{}, err
	}
	settings.SubtitlesEnabled = subtitles

	chapters, err := booleanValue(valueOr(payload, "allow_chapters", settings.AllowChapters), "allow_chapters")
	if err != nil {
		return Settings{}, err
	}
	settings.AllowChapters = chapters
	return settings, nil
}

// parseExpiry reads an ISO-8601 timestamp that must carry a timezone, and
// rejects anything that is not strictly in the future.
func parseExpiry(value any, now int64) (*int64, error) {
	if value == nil {
		return nil, nil
	}
	if typed, ok := value.(string); ok && typed == "" {
		return nil, nil
	}
	raw, ok := value.(string)
	if !ok || len(raw) > 80 {
		return nil, newError(StatusBadRequest, "到期時間格式不正確。")
	}
	normalised := strings.ReplaceAll(raw, "Z", "+00:00")
	parsed, err := parseISO(normalised)
	if err != nil {
		return nil, newError(StatusBadRequest, "到期時間必須包含時區。")
	}
	timestamp := parsed.Unix()
	if timestamp <= now {
		return nil, newError(StatusBadRequest, "到期時間必須晚於現在。")
	}
	return &timestamp, nil
}

// parseISO accepts the shapes datetime.fromisoformat accepts for the timestamps
// this API sees: a "T" or space separator, optional fractional seconds, and an
// explicit offset. A naive timestamp is rejected by omission.
func parseISO(value string) (time.Time, error) {
	layouts := []string{
		"2006-01-02T15:04:05.999999999Z07:00",
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04Z07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04Z07:00",
	}
	var firstErr error
	for _, layout := range layouts {
		parsed, err := time.Parse(layout, value)
		if err == nil {
			return parsed, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return time.Time{}, firstErr
}

// integer accepts only a JSON integer, mirroring Python's `type(value) is int`.
// A float such as 5.0 is rejected because Python would reject it too.
func integer(value any) (int64, bool) {
	switch typed := value.(type) {
	case json.Number:
		if strings.ContainsAny(string(typed), ".eE") {
			return 0, false
		}
		parsed, err := strconv.ParseInt(string(typed), 10, 64)
		return parsed, err == nil
	case int:
		return int64(typed), true
	case int32:
		return int64(typed), true
	case int64:
		return typed, true
	}
	return 0, false
}

func booleanValue(value any, key string) (bool, error) {
	typed, ok := value.(bool)
	if !ok {
		return false, errorf(StatusBadRequest, "%s 必須是布林值。", key)
	}
	return typed, nil
}

func valueOr(payload map[string]any, key string, fallback any) any {
	if value, ok := payload[key]; ok {
		return value
	}
	return fallback
}

func has(payload map[string]any, key string) bool {
	_, ok := payload[key]
	return ok
}

// emailList validates the allowlist container before any address is parsed.
func emailList(value any) ([]any, error) {
	var raw []any
	switch typed := value.(type) {
	case []any:
		raw = typed
	case []string:
		raw = make([]any, len(typed))
		for index, item := range typed {
			raw[index] = item
		}
	default:
		return nil, newError(StatusBadRequest, "指定觀看者最多 20 個 Google 帳號電子郵件。")
	}
	if len(raw) > 20 {
		return nil, newError(StatusBadRequest, "指定觀看者最多 20 個 Google 帳號電子郵件。")
	}
	return raw, nil
}

// normaliseEmails lower-cases, deduplicates and sorts the allowlist.
func normaliseEmails(values []any) ([]string, error) {
	seen := map[string]bool{}
	for _, value := range values {
		vetted, err := Email(value)
		if err != nil {
			return nil, err
		}
		seen[vetted] = true
	}
	return sortedKeys(seen), nil
}

func sortedKeys(values map[string]bool) []string {
	result := make([]string, 0, len(values))
	for key := range values {
		result = append(result, key)
	}
	for i := 1; i < len(result); i++ {
		for j := i; j > 0 && result[j] < result[j-1]; j-- {
			result[j], result[j-1] = result[j-1], result[j]
		}
	}
	return result
}

// encodeEmails writes the allowlist exactly like Python's json.dumps: a space
// after each comma. Byte equality matters because update_share decides whether
// anything changed by comparing the stored text.
func encodeEmails(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	parts := make([]string, len(values))
	for index, value := range values {
		encoded, err := json.Marshal(value)
		if err != nil {
			parts[index] = strconv.Quote(value)
			continue
		}
		parts[index] = string(encoded)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func decodeEmails(value string) ([]string, bool) {
	var decoded []string
	if err := json.Unmarshal([]byte(value), &decoded); err != nil {
		return nil, false
	}
	return decoded, true
}

// anyList widens a string slice for the shared validators above.
func anyList(values []string) []any {
	result := make([]any, len(values))
	for index, value := range values {
		result[index] = value
	}
	return result
}
