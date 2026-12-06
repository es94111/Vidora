// Package usage attributes one AI request: it records the request, charges the
// monthly quota atomically, reserves its cost ledger row and captures the token
// counts the provider reported.
//
// The reference implementation kept the attribution in contextvars. A Go call
// chain has no such ambient slot that survives a goroutine boundary, so the
// caller builds a *Context and passes it down explicitly; a nil *Context means
// "untracked" and Call runs the callback without recording anything.
package usage

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/share"
)

// operationLimit matches the ai_usage.operation column's practical bound.
const operationLimit = 200

// requestPattern is what the client may send as a question id: the fingerprint
// must be stable across resends, so only an opaque token is accepted.
var requestPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)

// Context is one request's attribution.
type Context struct {
	// Owner is the signed-in account the request is attributed to; for a share
	// request the share's owner is billed instead.
	Owner     string
	Operation string
	VideoID   string
	JobID     string
	ShareID   string
	// RequestHash fingerprints the client's question id so a resend is charged
	// once. It is empty when the request does not belong to a share.
	RequestHash string
	// RequestID is the client's logical-action id, kept when it matches the
	// opaque-token pattern, so every attempt of one action can be grouped in
	// the admin log. It is attribution only — never a quota key.
	RequestID string
	Anonymous bool
	// AskActivityID is the accepted question this inference merges into instead
	// of adding a second activity row.
	AskActivityID string
	// ActivityRecorded reports whether this request already wrote activity.
	ActivityRecorded bool

	// anonymousCharged belongs to this request context and is set only after
	// the share claim and the anonymous charge commit together.
	anonymousCharged bool
	lastUsage        map[string]int64
	lastMetadata     map[string]any
}

// NewContext validates one request's attribution, replacing usage.context().
// A share request carries the share, the client's question id and, for a
// signed-out viewer, the anonymous flag that spends the link's allowance.
func NewContext(owner, operation, videoID, jobID, shareID, requestID string, anonymous bool) (*Context, error) {
	if anonymous && shareID == "" {
		return nil, &share.Error{Status: share.StatusBadRequest, Message: "匿名 AI 請求必須指定分享連結。"}
	}
	hash := ""
	if shareID != "" {
		computed, err := RequestHash(requestID)
		if err != nil {
			return nil, err
		}
		hash = computed
	}
	logicalID := ""
	if requestPattern.MatchString(requestID) {
		logicalID = requestID
	}
	operation = truncateRunes(operation, operationLimit)
	return &Context{
		Owner:       owner,
		Operation:   operation,
		VideoID:     videoID,
		JobID:       jobID,
		ShareID:     shareID,
		RequestHash: hash,
		RequestID:   logicalID,
		Anonymous:   anonymous,
	}, nil
}

// truncateRunes cuts on a rune boundary, so a 200-character operation can never
// be split into invalid UTF-8.
func truncateRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return string([]rune(text)[:limit])
}

// ValidRequestID reports whether a client-supplied logical-action id has
// the opaque-token shape NewContext accepts, for handlers that group
// attempts without building a full Context.
func ValidRequestID(value string) bool {
	return requestPattern.MatchString(value)
}

// RequestHash is the stable fingerprint of one logical question.
func RequestHash(value string) (string, error) {
	if !requestPattern.MatchString(value) {
		return "", &share.Error{Status: share.StatusBadRequest, Message: "請求識別碼格式不正確。"}
	}
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:]), nil
}

// LastUsage is the usage of the request that just finished, in the shared
// shape. A request that reported nothing leaves it empty rather than filling it
// with zeros.
func (c *Context) LastUsage() map[string]int64 {
	details := make(map[string]int64, len(c.lastUsage)+1)
	for name, value := range c.lastUsage {
		details[name] = value
	}
	input, hasInput := details["input_tokens"]
	output, hasOutput := details["output_tokens"]
	if _, reported := details["total_tokens"]; !reported && hasInput && hasOutput {
		details["total_tokens"] = input + output
	}
	return details
}

// LastMetadata is the provider and model of the request that just finished.
func (c *Context) LastMetadata() map[string]any {
	metadata := make(map[string]any, len(c.lastMetadata))
	for name, value := range c.lastMetadata {
		metadata[name] = value
	}
	return metadata
}

// ClearLast drops the previous request's result, so a retrieval-only question
// cannot inherit the metadata of an inference that ran before it.
func (c *Context) ClearLast() {
	c.lastUsage = nil
	c.lastMetadata = nil
}

// Provider is the AI configuration one call runs against.
type Provider struct {
	// ServiceID, ServiceName and KeyID are pointers because a provider that
	// does not configure them falls back to a generated name.
	ServiceID   *string
	ServiceName *string
	KeyID       *string
	// APIKey is the resolved secret; an empty key means the service is not
	// configured and inference is refused rather than failing later.
	APIKey string
	Model  string
}

// ServiceIDFor is provider.get("service_id", "env-" + kind).
func (p Provider) ServiceIDFor(kind string) string {
	if p.ServiceID != nil {
		return *p.ServiceID
	}
	return "env-" + kind
}

// ServiceNameFor is provider.get("service_name", "環境預設 / " + kind).
func (p Provider) ServiceNameFor(kind string) string {
	if p.ServiceName != nil {
		return *p.ServiceName
	}
	return "環境預設 / " + kind
}

// DisplayName names the provider the way the activity log does.
func (p Provider) DisplayName(kind string) string {
	if p.ServiceName != nil && *p.ServiceName != "" {
		return *p.ServiceName
	}
	if p.ServiceID != nil && *p.ServiceID != "" {
		return *p.ServiceID
	}
	return "env-" + kind
}

// keyID reports the key to stamp as used, if the provider has one.
func (p Provider) keyID() string {
	if p.KeyID == nil {
		return ""
	}
	return strings.TrimSpace(*p.KeyID)
}
