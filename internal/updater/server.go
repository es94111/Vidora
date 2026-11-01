package updater

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var contentTypePattern = regexp.MustCompile(`(?i)^application/json(?:\s*;\s*charset=utf-8)?$`)

// Handler serves the private updater API. net/http owns the listener; the
// handler keeps the same strict header and body contract as the Python
// BaseHTTPRequestHandler implementation.
type Handler struct {
	Updater *Updater
}

func NewHandler(updater *Updater) http.Handler {
	return &Handler{Updater: updater}
}

func (h *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if failure := h.authorize(request); failure != nil {
		h.writeJSON(writer, request, failure.Status, map[string]any{"error": failure.Message})
		return
	}
	path := request.RequestURI
	if path == "" {
		path = request.URL.RequestURI()
	}
	if path != "/status" && path != "/check" && path != "/update" {
		h.fail(writer, request, 404, "找不到更新服務端點。")
		return
	}
	expected := http.MethodPost
	if path == "/status" {
		expected = http.MethodGet
	}
	if request.Method != expected {
		h.fail(writer, request, 405, "此更新服務端點不接受該方法。")
		return
	}
	if expected == http.MethodGet {
		if request.ContentLength > 0 {
			h.fail(writer, request, 400, "狀態查詢不可包含請求內容。")
			return
		}
		h.writeJSON(writer, request, 200, h.Updater.Status())
		return
	}
	data, failure := readBody(request)
	if failure != nil {
		h.fail(writer, request, failure.Status, failure.Message)
		return
	}
	if path == "/check" {
		if len(data) != 0 {
			h.fail(writer, request, 400, "檢查更新請求不可包含其他設定。")
			return
		}
		status, err := h.Updater.BeginCheck()
		h.respond(writer, request, status, err)
		return
	}
	confirm, confirmOK := data["confirm"].(string)
	expectedID, idOK := data["expected_image_id"].(string)
	if len(data) != 2 || !confirmOK || confirm != "UPDATE" || !idOK || !imageIDPattern.MatchString(expectedID) {
		h.fail(writer, request, 400, "更新需要明確確認及已檢查的映像檔識別碼。")
		return
	}
	status, err := h.Updater.BeginUpdate(expectedID)
	h.respond(writer, request, status, err)
}

func (h *Handler) respond(writer http.ResponseWriter, request *http.Request, status map[string]any, err error) {
	if err != nil {
		var failure *RequestFailure
		if errors.As(err, &failure) {
			h.fail(writer, request, failure.Status, failure.Message)
			return
		}
		h.fail(writer, request, 500, "更新服務暫時無法處理請求。")
		return
	}
	h.writeJSON(writer, request, 202, status)
}

func (h *Handler) fail(writer http.ResponseWriter, request *http.Request, status int, message string) {
	h.writeJSON(writer, request, status, map[string]any{"error": message})
}

func (h *Handler) writeJSON(writer http.ResponseWriter, request *http.Request, status int, payload any) {
	encoded, err := marshalUnicode(payload)
	if err != nil {
		encoded = []byte(`{"error":"更新服務暫時無法處理請求。"}`)
		status = 500
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Content-Length", strconv.Itoa(len(encoded)))
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("Connection", "close")
	writer.WriteHeader(status)
	if request.Method != http.MethodHead {
		_, _ = writer.Write(encoded)
	}
}

func (h *Handler) authorize(request *http.Request) *RequestFailure {
	values := request.Header.Values("Authorization")
	expected := "Bearer " + h.Updater.settings.Token
	if len(values) != 1 || subtle.ConstantTimeCompare([]byte(values[0]), []byte(expected)) != 1 {
		return &RequestFailure{Status: 401, Message: "更新服務驗證失敗。"}
	}
	host := request.Host
	if host == "" || len(host) > 255 || strings.ContainsAny(host, " \t\r\n/@?#\\") {
		return &RequestFailure{Status: 400, Message: "無效的更新服務請求。"}
	}
	parsed, err := url.Parse("//" + host)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return &RequestFailure{Status: 400, Message: "無效的更新服務請求。"}
	}
	if port := parsed.Port(); port != "" {
		number, convErr := strconv.Atoi(port)
		if convErr != nil || number < 1 || number > 65535 {
			return &RequestFailure{Status: 400, Message: "無效的更新服務請求。"}
		}
	}
	if len(request.Header.Values("Origin")) > 0 {
		return &RequestFailure{Status: 403, Message: "更新服務不接受瀏覽器跨來源請求。"}
	}
	if len(request.TransferEncoding) > 0 || len(request.Header.Values("Transfer-Encoding")) > 0 ||
		len(request.Header.Values("Content-Encoding")) > 0 {
		return &RequestFailure{Status: 400, Message: "更新服務不接受編碼或串流請求。"}
	}
	return nil
}

func readBody(request *http.Request) (map[string]any, *RequestFailure) {
	if request.ContentLength < 0 {
		return nil, &RequestFailure{Status: 411, Message: "更新服務需要明確的請求長度。"}
	}
	lengths := request.Header.Values("Content-Length")
	if len(lengths) == 0 {
		if request.ContentLength > 0 {
			lengths = []string{strconv.FormatInt(request.ContentLength, 10)}
		} else {
			return nil, &RequestFailure{Status: 411, Message: "更新服務需要明確的請求長度。"}
		}
	}
	if len(lengths) != 1 {
		return nil, &RequestFailure{Status: 400, Message: "無效的請求長度。"}
	}
	rawLength := lengths[0]
	if !regexp.MustCompile(`^[0-9]{1,10}$`).MatchString(rawLength) {
		return nil, &RequestFailure{Status: 400, Message: "無效的請求長度。"}
	}
	length, err := strconv.Atoi(rawLength)
	if err != nil || length != int(request.ContentLength) {
		return nil, &RequestFailure{Status: 400, Message: "無效的請求長度。"}
	}
	if length > MaxBody {
		return nil, &RequestFailure{Status: 413, Message: "更新服務請求過大。"}
	}
	types := request.Header.Values("Content-Type")
	if len(types) != 1 || !contentTypePattern.MatchString(types[0]) {
		return nil, &RequestFailure{Status: 415, Message: "更新服務僅接受 JSON 請求。"}
	}
	raw, readErr := io.ReadAll(io.LimitReader(request.Body, int64(length)+1))
	if readErr != nil || len(raw) != length {
		return nil, &RequestFailure{Status: 400, Message: "無效的 JSON 請求。"}
	}
	data, ok := decodeUniqueObject(raw)
	if !ok {
		return nil, &RequestFailure{Status: 400, Message: "無效的 JSON 請求。"}
	}
	return data, nil
}

func decodeUniqueObject(raw []byte) (map[string]any, bool) {
	if !utf8.Valid(raw) {
		return nil, false
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	value, ok := readJSONValue(decoder)
	if !ok {
		return nil, false
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, false
	}
	result, ok := value.(map[string]any)
	return result, ok
}

func readJSONValue(decoder *json.Decoder) (any, bool) {
	token, err := decoder.Token()
	if err != nil {
		return nil, false
	}
	delimiter, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		switch token.(type) {
		case string, json.Number, bool, nil:
			return token, true
		default:
			return nil, false
		}
	}
	switch delimiter {
	case '{':
		result := map[string]any{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, false
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, false
			}
			if _, duplicate := result[key]; duplicate {
				return nil, false
			}
			value, ok := readJSONValue(decoder)
			if !ok {
				return nil, false
			}
			result[key] = value
		}
		end, err := decoder.Token()
		if err != nil || end != json.Delim('}') {
			return nil, false
		}
		return result, true
	case '[':
		result := []any{}
		for decoder.More() {
			value, ok := readJSONValue(decoder)
			if !ok {
				return nil, false
			}
			result = append(result, value)
		}
		end, err := decoder.Token()
		if err != nil || end != json.Delim(']') {
			return nil, false
		}
		return result, true
	default:
		return nil, false
	}
}

// ValidateHost is exported for tests that exercise the Python urlsplit rules
// without constructing a server.
func ValidateHost(host string) bool {
	if host == "" || len(host) > 255 || strings.ContainsAny(host, " \t\r\n/@?#\\") {
		return false
	}
	parsed, err := url.Parse("//" + host)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return false
	}
	if port := parsed.Port(); port != "" {
		number, convErr := strconv.Atoi(port)
		if convErr != nil || number < 1 || number > 65535 {
			return false
		}
	}
	return true
}
