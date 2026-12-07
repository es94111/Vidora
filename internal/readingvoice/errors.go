package readingvoice

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Stable failure codes for reading TTS. They are what the admin log stores
// and filters on, so they must never embed provider wording: a provider can
// rename its messages at any time without breaking the classification.
const (
	CodeVoiceIDInvalid   = "voice_id_invalid"
	CodeVoiceUnavailable = "voice_unavailable"
	CodeModelParameter   = "model_or_parameter"
	CodeAuthPermission   = "auth_or_permission"
	CodeQuotaExceeded    = "quota_exceeded"
	CodeRateLimited      = "rate_limited"
	CodeUpstream5xx      = "upstream_5xx"
	CodeTimeout          = "timeout"
	CodeNetwork          = "network_error"
	CodeInvalidAudio     = "invalid_audio"
	CodeStorageFailed    = "storage_failed"
	CodeServiceBusy      = "service_busy"
	CodeUnavailable      = "provider_unavailable"
	CodeVoiceRequired    = "voice_required"
	CodeUnknown          = "unknown"
)

// codeText is the safe Traditional-Chinese summary and next step per code.
// These strings are the only failure text ever stored or shown: provider
// error bodies, which routinely echo credentials, signed URLs and the
// submitted text, are classified and then discarded.
var codeText = map[string][2]string{
	CodeVoiceIDInvalid:   {"音色代碼格式不正確。", "請確認音色代碼只含英文字母、數字、底線或連字號，最長 80 個字元。"},
	CodeVoiceUnavailable: {"所選音色無法使用，可能已被移除或未分享給此帳號。", "請改選其他音色，或確認音色代碼正確且已分享給此帳號。"},
	CodeModelParameter:   {"語音模型或參數不被接受。", "請管理員檢查模型與語音設定。"},
	CodeAuthPermission:   {"語音服務金鑰無效或權限不足。", "請管理員檢查 API 金鑰設定與權限。"},
	CodeQuotaExceeded:    {"語音服務額度或餘額不足。", "請管理員檢查方案用量與餘額。"},
	CodeRateLimited:      {"語音服務請求過於頻繁。", "請稍後再試。"},
	CodeUpstream5xx:      {"語音服務暫時發生錯誤。", "請稍後再試；若持續發生，請管理員檢查服務狀態。"},
	CodeTimeout:          {"語音服務回應逾時。", "請稍後再試。"},
	CodeNetwork:          {"無法連線到語音服務。", "請稍後再試，或請管理員檢查伺服器網路。"},
	CodeInvalidAudio:     {"語音服務回傳的音訊不合法。", "請重試；若持續發生，請管理員檢查服務狀態。"},
	CodeStorageFailed:    {"音訊處理失敗，無法完成轉檔。", "請重試；若持續發生，請管理員檢查伺服器設定。"},
	CodeServiceBusy:      {"語音服務忙碌中。", "請稍後再試。"},
	CodeUnavailable:      {"語音服務尚未設定完成。", "請管理員先設定 API 金鑰。"},
	CodeVoiceRequired:    {"請先選擇 ElevenLabs 音色。", "可到「設定 → 朗讀語音」新增音色或設為預設。"},
	CodeUnknown:          {"語音生成失敗。", "請稍後再試。"},
}

// Failure is one classified synthesis failure. It wraps one of the package's
// sentinel errors so existing errors.Is handling keeps working, and carries
// only fields that are safe to store and display: the stable code, the safe
// summary, the upstream HTTP status and the provider's request id after
// shape validation. It never carries the provider's error body.
type Failure struct {
	Code              string
	Message           string
	NextStep          string
	HTTPStatus        int
	ProviderRequestID string
	ReportedChars     *int64
	Model             string
	Err               error
}

func (f *Failure) Error() string {
	if f == nil {
		return ""
	}
	if f.Message != "" {
		return f.Message
	}
	return codeTextFor(f.Code)[0]
}

// Unwrap exposes the sentinel so errors.Is(err, ErrVoice) and friends keep
// working for callers that map outcomes by category.
func (f *Failure) Unwrap() error { return f.Err }

func codeTextFor(code string) [2]string {
	if text, ok := codeText[code]; ok {
		return text
	}
	return codeText[CodeUnknown]
}

// newFailure builds a Failure for code with its canned safe text.
func newFailure(code string, err error) *Failure {
	text := codeTextFor(code)
	return &Failure{Code: code, Message: text[0], NextStep: text[1], Err: err}
}

// SavedFailure restores a stable code without persisting provider messages.
func SavedFailure(code string) *Failure {
	return newFailure(code, sentinelFor(code))
}

// sentinelFor maps a code back to the sentinel the web layer switches on.
func sentinelFor(code string) error {
	switch code {
	case CodeVoiceIDInvalid, CodeVoiceUnavailable, CodeVoiceRequired:
		return ErrVoice
	case CodeRateLimited, CodeServiceBusy:
		return ErrBusy
	case CodeUnavailable:
		return ErrUnavailable
	default:
		return ErrGeneration
	}
}

// providerRequestIDPattern is the only shape a stored provider request id
// may take: an opaque token, never a URL or free text.
var providerRequestIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// validProviderRequestID keeps a provider-supplied request id only when it
// is a short opaque token; anything else (URLs, messages, oversized values)
// is dropped rather than stored.
func validProviderRequestID(value string) string {
	value = strings.TrimSpace(value)
	if providerRequestIDPattern.MatchString(value) {
		return value
	}
	return ""
}

// requestIDHeader names the response header a provider reports its
// request id in: ElevenLabs uses request-id, OpenAI and Gemini use
// x-request-id. Success and failure paths must agree on this, or a
// failure loses the id the provider actually sent.
func requestIDHeader(providerName string) string {
	if providerName == ElevenLabs {
		return "request-id"
	}
	return "x-request-id"
}

// headerRequestID reads and validates one request-id response header.
func headerRequestID(header http.Header, name string) string {
	if header == nil {
		return ""
	}
	return validProviderRequestID(header.Get(name))
}

// characterCost reads ElevenLabs' character-cost success header: the
// provider-reported character count of this synthesis. An absent or
// unparseable header leaves the count unknown (nil), never zero.
func characterCost(header http.Header) *int64 {
	if header == nil {
		return nil
	}
	value, err := strconv.ParseInt(strings.TrimSpace(header.Get("character-cost")), 10, 64)
	if err != nil || value < 0 {
		return nil
	}
	return &value
}

// maxErrorBodyBytes bounds how much of a provider error body is read for
// classification; the body is parsed for codes only and then discarded.
const maxErrorBodyBytes = 8192

// elevenLabsDetail is the allowlisted part of an ElevenLabs error body.
type elevenLabsDetail struct {
	code      string
	status    string
	requestID string
}

// parseElevenLabsError extracts only detail.code, detail.status and a
// shape-validated detail.request_id from an error body. The detail message
// and the rest of the body are never returned, so they cannot be stored.
func parseElevenLabsError(body []byte) (elevenLabsDetail, bool) {
	var envelope struct {
		Detail json.RawMessage `json:"detail"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || len(envelope.Detail) == 0 {
		return elevenLabsDetail{}, false
	}
	var object struct {
		Code      string `json:"code"`
		Status    string `json:"status"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(envelope.Detail, &object); err == nil {
		return elevenLabsDetail{
			code:      clipField(object.Code),
			status:    clipField(object.Status),
			requestID: validProviderRequestID(object.RequestID),
		}, true
	}
	// The legacy shape carries the status as the whole detail string.
	var text string
	if err := json.Unmarshal(envelope.Detail, &text); err == nil {
		return elevenLabsDetail{status: clipField(text)}, true
	}
	return elevenLabsDetail{}, false
}

func clipField(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 128 {
		value = value[:128]
	}
	return value
}

// elevenLabsCode maps one ElevenLabs error code (or legacy status) onto a
// stable classification. Matching is deliberately narrow: only the shapes
// the classification tests pin down are recognised, everything else falls
// through to the HTTP status mapping.
func elevenLabsCode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "invalid_voice_id":
		return CodeVoiceIDInvalid, true
	case "voice_not_found", "voice_access_denied":
		return CodeVoiceUnavailable, true
	case "quota_exceeded", "insufficient_credits", "insufficient_balance", "payment_required",
		"subscription_required", "plan_limit_reached", "paid_plan_required":
		return CodeQuotaExceeded, true
	case "rate_limit_exceeded", "concurrent_limit_exceeded", "rate_limit_reached",
		"too_many_requests", "too_many_concurrent_requests", "system_busy":
		return CodeRateLimited, true
	case "invalid_api_key", "missing_api_key", "invalid_authorization_header", "unauthorized",
		"sign_in_required", "forbidden", "insufficient_permissions", "workspace_access_denied",
		"workspace_not_found", "missing_permissions", "permission_denied", "authentication_error", "authorization_error":
		return CodeAuthPermission, true
	case "model_not_found", "model_not_allowed", "model_access_denied", "invalid_model_id", "unsupported_model", "invalid_model",
		"invalid_parameters", "missing_required_field", "invalid_voice_settings", "invalid_output_format",
		"invalid_text", "empty_text", "text_too_short", "text_too_long", "max_character_limit_exceeded":
		return CodeModelParameter, true
	}
	return "", false
}

// classifyStatus maps an upstream HTTP status onto a stable code for the
// providers whose error bodies carry no usable code.
func classifyStatus(providerName string, status int) string {
	switch {
	case status == http.StatusTooManyRequests:
		return CodeRateLimited
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return CodeAuthPermission
	case status == http.StatusPaymentRequired:
		return CodeQuotaExceeded
	case providerName == ElevenLabs && (status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout):
		return CodeTimeout
	case providerName == ElevenLabs && status == http.StatusUnprocessableEntity:
		return CodeModelParameter
	case providerName != ElevenLabs && (status == http.StatusBadRequest || status == http.StatusNotFound):
		return CodeModelParameter
	case status >= 500 && status <= 599:
		return CodeUpstream5xx
	}
	return CodeUnknown
}

// failureForStatus classifies one non-200 provider response. For ElevenLabs
// the body's detail.code wins over the legacy detail.status, which wins over
// the bare status mapping; for Gemini the documented error status strings
// get the same treatment. The body is used for classification only.
func failureForStatus(providerName string, status int, body []byte, header http.Header) *Failure {
	code := ""
	requestID := headerRequestID(header, requestIDHeader(providerName))
	if providerName == ElevenLabs {
		if detail, ok := parseElevenLabsError(body); ok {
			if detail.requestID != "" {
				requestID = detail.requestID
			}
			if mapped, found := elevenLabsCode(detail.code); found {
				code = mapped
			} else if mapped, found := elevenLabsCode(detail.status); found {
				code = mapped
			}
		}
	}
	if code == "" && providerName == Gemini {
		switch text := string(body); {
		case strings.Contains(text, "RESOURCE_EXHAUSTED"):
			code = CodeQuotaExceeded
		case strings.Contains(text, "API_KEY_INVALID"), strings.Contains(text, "PERMISSION_DENIED"):
			code = CodeAuthPermission
		}
	}
	if code == "" {
		code = classifyStatus(providerName, status)
	}
	failure := newFailure(code, sentinelFor(code))
	if providerName == ElevenLabs {
		switch code {
		case CodeVoiceUnavailable:
			failure.Message = "ElevenLabs 無法使用所選音色。"
			failure.NextStep = "請確認音色代碼，並在 Vidora 金鑰所屬工作區的 My Voices 確認可用，或改選其他音色。"
		case CodeAuthPermission:
			failure.NextStep = "請管理員確認 Vidora 使用的金鑰、所屬工作區與 Text to Speech 權限。"
		}
	}
	failure.HTTPStatus = status
	failure.ProviderRequestID = requestID
	return failure
}
