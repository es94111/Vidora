package admin

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/textlayout"
)

// serviceErrorOwnerLimit mirrors the owner column's practical bound.
const (
	serviceErrorOwnerLimit     = 254
	serviceErrorOperationLimit = 200
	serviceErrorMessageLimit   = 2000
)

// Text validates a short label the way admin._text does: a string without
// control characters, stripped, non-empty and at most maximum code points.
func Text(value any, label string, maximum int) (string, error) {
	return textOf(value, label, maximum, true)
}

// OptionalText is Text with required=false, for fields an empty string clears.
func OptionalText(value any, label string, maximum int) (string, error) {
	return textOf(value, label, maximum, false)
}

func textOf(value any, label string, maximum int, required bool) (string, error) {
	text, ok := value.(string)
	if !ok || hasControl(text) {
		return "", New(400, label+"格式不正確。")
	}
	text = strings.TrimFunc(text, textlayout.IsSpace)
	if required && text == "" {
		return "", Errorf(400, "%s不可空白且最多 %d 個字元。", label, maximum)
	}
	if utf8.RuneCountInString(text) > maximum {
		if required {
			return "", Errorf(400, "%s不可空白且最多 %d 個字元。", label, maximum)
		}
		return "", Errorf(400, "%s最多 %d 個字元。", label, maximum)
	}
	return text, nil
}

func hasControl(text string) bool {
	for _, character := range text {
		if character < 32 {
			return true
		}
	}
	return false
}

// ServiceError names the request a service error belongs to.
type ServiceError struct {
	Owner     string
	Operation string
	ServiceID string
	JobID     string
	VideoID   string
}

// RecordError appends one operator-visible failure to service_errors and
// returns its id. The message is redacted before truncation, so a secret near
// the cut cannot survive.
func RecordError(ctx context.Context, exec Execer, source, message string, fields ServiceError) (string, error) {
	id := store.NewUUID()
	_, err := exec.ExecContext(ctx,
		"INSERT INTO service_errors(id, owner, source, operation, service_id, job_id, video_id, message, created_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		id, truncateRunes(fields.Owner, serviceErrorOwnerLimit), source,
		truncateRunes(fields.Operation, serviceErrorOperationLimit),
		fields.ServiceID, fields.JobID, fields.VideoID,
		truncateRunes(store.Redact(message), serviceErrorMessageLimit), store.Now())
	if err != nil {
		return "", err
	}
	return id, nil
}

func truncateRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit])
}
