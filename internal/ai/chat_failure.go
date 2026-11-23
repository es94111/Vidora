package ai

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// ProviderFailure contains the selected diagnostic fields of a rejected chat
// request. A caller must redact them before storage or display.
type ProviderFailure struct {
	HTTPStatus int
	RequestID  string
	Code       string
	Type       string
	Message    string
}

func providerFailureWithRequestID(response HTTPResponse, fields map[string]any) ProviderFailure {
	failure := ProviderFailure{HTTPStatus: response.Status}
	for _, header := range []string{"X-Request-Id", "Request-Id", "X-Goog-Request-Id", "X-Ms-Request-Id", "X-Amzn-RequestId"} {
		if value := strings.TrimSpace(response.Header.Get(header)); value != "" {
			failure.RequestID = value
			break
		}
	}
	if failure.RequestID == "" {
		failure.RequestID = providerFailureField(fields["request_id"])
	}
	return failure
}

func chatProviderFailure(response HTTPResponse, fields map[string]any) (ProviderFailure, error) {
	failure := providerFailureWithRequestID(response, fields)
	status := 0
	explicit := false
	switch reported := fields["error"].(type) {
	case map[string]any:
		explicit = true
		failure.Code = providerFailureField(reported["code"])
		failure.Type = providerFailureField(reported["type"])
		failure.Message = providerFailureField(reported["message"])
		if failure.RequestID == "" {
			failure.RequestID = providerFailureField(reported["request_id"])
		}
		status = firstProviderStatus(reported["status"], reported["code"])
	case string:
		failure.Message = strings.TrimSpace(reported)
		explicit = failure.Message != ""
	}

	choice, message := firstChatChoice(fields)
	if !explicit && (response.Status >= 400 || choice == nil) {
		failure.Code = providerFailureField(fields["code"])
		failure.Type = providerFailureField(fields["type"])
		failure.Message = providerFailureField(fields["message"])
		status = firstProviderStatus(fields["status"], fields["code"])
		explicit = status != 0 || failure.Message != ""
	}
	if response.Status >= 400 {
		return failure, nil // The HTTP retry layer classifies the status.
	}

	if explicit {
		if status == 0 {
			status = firstProviderStatus(fields["status"])
		}
		if status == 0 {
			status = http.StatusBadGateway
		}
		return failure, &PlainError{
			Message:  fmt.Sprintf("AI 服務在 HTTP %d 回覆中回報錯誤。", response.Status),
			Status:   status,
			Overflow: status == http.StatusRequestEntityTooLarge || looksLikeContextOverflow([]byte(failure.Code+" "+failure.Type+" "+failure.Message)),
		}
	}

	reason := providerFailureField(choice["finish_reason"])
	refusal := providerFailureField(message["refusal"])
	if reason == "content_filter" || refusal != "" {
		failure.Code = reason
		failure.Type = "refusal"
		failure.Message = refusal
		return failure, &PlainError{
			Message: "AI 服務拒絕翻譯這批字幕。", Status: http.StatusBadRequest, RequestSide: true,
		}
	}
	if _, ok := message["content"].(string); !ok {
		failure.Type = "invalid_chat_response"
		return failure, &TranslationFormatError{Message: "AI 服務沒有回傳可解析的字幕回答。"}
	}
	return failure, nil
}

func malformedTranslationResponse(response HTTPResponse) (ProviderFailure, error) {
	failure := providerFailureWithRequestID(response, nil)
	failure.Type = "invalid_json"
	failure.Message = "供應商回傳的內容無法解析為 JSON。"
	return failure, &TranslationFormatError{Message: "AI 翻譯服務回應不是有效的 JSON。"}
}

func providerFailureField(value any) string {
	switch value := value.(type) {
	case string:
		return strings.TrimSpace(value)
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	default:
		return ""
	}
}

func firstProviderStatus(values ...any) int {
	for _, value := range values {
		if number, err := strconv.Atoi(providerFailureField(value)); err == nil && number >= 400 && number <= 599 {
			return number
		}
	}
	return 0
}
