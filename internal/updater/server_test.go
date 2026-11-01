package updater

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func newServerFixture(t *testing.T) (*Updater, *fakeEngine, http.Handler) {
	t.Helper()
	engine, _, _ := newFakeEngine(t)
	instance := newTestUpdater(t, engine)
	return instance, engine, NewHandler(instance)
}

func authorized(method, target, body string, token string) *http.Request {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Host = "example.com"
	request.RequestURI = target
	request.Header.Set("Authorization", "Bearer "+token)
	if body != "" || method == http.MethodPost {
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Content-Length", strconv.Itoa(len(body)))
	}
	return request
}

func decodeResponse(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("body %q: %v", recorder.Body.String(), err)
	}
	return payload
}

func TestStatusRequiresBearer(t *testing.T) {
	instance, _, handler := newServerFixture(t)
	token := instance.settings.Token
	request := httptest.NewRequest(http.MethodGet, "/status", nil)
	request.Host = "example.com"
	request.RequestURI = "/status"
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != 401 || decodeResponse(t, recorder)["error"] != "更新服務驗證失敗。" {
		t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
	}
	request = authorized(http.MethodGet, "/status", "", token)
	request.Header.Add("Authorization", "Bearer "+token)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != 401 {
		t.Fatalf("duplicate authorization accepted: %d", recorder.Code)
	}
	request = authorized(http.MethodGet, "/status", "", token)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != 200 || decodeResponse(t, recorder)["phase"] != "idle" {
		t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("content type = %q", got)
	}
}

func TestRejectsBrowserAndMalformedHost(t *testing.T) {
	instance, _, handler := newServerFixture(t)
	token := instance.settings.Token
	cases := []struct {
		name   string
		host   string
		origin string
		status int
	}{
		{"origin", "example.com", "https://evil.test", 403},
		{"host slash", "bad/host", "", 400},
		{"host space", "bad host", "", 400},
		{"host userinfo", "user@host", "", 400},
		{"host port", "example.com:99999", "", 400},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			request := authorized(http.MethodGet, "/status", "", token)
			request.Host = test.host
			if test.origin != "" {
				request.Header.Set("Origin", test.origin)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != test.status {
				t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestDispatchValidation(t *testing.T) {
	instance, _, handler := newServerFixture(t)
	token := instance.settings.Token
	cases := []struct {
		name    string
		request *http.Request
		status  int
		error   string
	}{
		{"unknown endpoint", authorized(http.MethodGet, "/nope", "", token), 404, "找不到更新服務端點。"},
		{"wrong method", authorized(http.MethodPut, "/status", "", token), 405, "此更新服務端點不接受該方法。"},
		{"head status", authorized(http.MethodHead, "/status", "", token), 405, "此更新服務端點不接受該方法。"},
		{"get for check", authorized(http.MethodGet, "/check", "", token), 405, "此更新服務端點不接受該方法。"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, test.request)
			if recorder.Code != test.status {
				t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
			}
			if test.request.Method != http.MethodHead {
				if decodeResponse(t, recorder)["error"] != test.error {
					t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
				}
			}
		})
	}

	getWithBody := authorized(http.MethodGet, "/status", "{}", token)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, getWithBody)
	if recorder.Code != 400 || decodeResponse(t, recorder)["error"] != "狀態查詢不可包含請求內容。" {
		t.Fatalf("get body: %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestBodyValidation(t *testing.T) {
	instance, _, handler := newServerFixture(t)
	token := instance.settings.Token
	cases := []struct {
		name   string
		mutate func(*http.Request)
		body   string
		status int
		error  string
	}{
		{"missing length", func(r *http.Request) { r.ContentLength = -1; r.Header.Del("Content-Length") }, "{}", 411, "更新服務需要明確的請求長度。"},
		{"bad length", func(r *http.Request) { r.Header.Set("Content-Length", "abc"); r.ContentLength = 2 }, "{}", 400, "無效的請求長度。"},
		{"duplicate length", func(r *http.Request) { r.Header["Content-Length"] = []string{"2", "2"} }, "{}", 400, "無效的請求長度。"},
		{"content type", func(r *http.Request) { r.Header.Del("Content-Type") }, "{}", 415, "更新服務僅接受 JSON 請求。"},
		{"bad content type", func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, "{}", 415, "更新服務僅接受 JSON 請求。"},
		{"too large", func(r *http.Request) {}, strings.Repeat(" ", MaxBody+1), 413, "更新服務請求過大。"},
		{"invalid json", func(r *http.Request) {}, "{", 400, "無效的 JSON 請求。"},
		{"empty json", func(r *http.Request) {}, "", 400, "無效的 JSON 請求。"},
		{"array", func(r *http.Request) {}, "[]", 400, "無效的 JSON 請求。"},
		{"duplicate key", func(r *http.Request) {}, `{"a":1,"a":2}`, 400, "無效的 JSON 請求。"},
		{"nested duplicate", func(r *http.Request) {}, `{"a":{"b":1,"b":2}}`, 400, "無效的 JSON 請求。"},
		{"nan", func(r *http.Request) {}, `{"a":NaN}`, 400, "無效的 JSON 請求。"},
		{"encoding", func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") }, "{}", 400, "更新服務不接受編碼或串流請求。"},
		{"transfer", func(r *http.Request) { r.TransferEncoding = []string{"chunked"} }, "{}", 400, "更新服務不接受編碼或串流請求。"},
		{"check non empty", func(r *http.Request) {}, `{"x":1}`, 400, "檢查更新請求不可包含其他設定。"},
		{"update missing confirm", func(r *http.Request) {}, `{}`, 400, "更新需要明確確認及已檢查的映像檔識別碼。"},
		{"update bad image", func(r *http.Request) {}, `{"confirm":"UPDATE","expected_image_id":"nope"}`, 400, "更新需要明確確認及已檢查的映像檔識別碼。"},
		{"update extra key", func(r *http.Request) {}, `{"confirm":"UPDATE","expected_image_id":"sha256:` + strings.Repeat("a", 64) + `","x":1}`, 400, "更新需要明確確認及已檢查的映像檔識別碼。"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			path := "/check"
			if strings.HasPrefix(test.name, "update") {
				path = "/update"
			}
			request := authorized(http.MethodPost, path, test.body, token)
			test.mutate(request)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != test.status || decodeResponse(t, recorder)["error"] != test.error {
				t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestCheckAcceptedAndUpdateRejectedBeforeCheck(t *testing.T) {
	instance, _, handler := newServerFixture(t)
	token := instance.settings.Token
	request := authorized(http.MethodPost, "/check", "{}", token)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != 202 {
		t.Fatalf("check response = %d %s", recorder.Code, recorder.Body.String())
	}
	instance.wait()
	request = authorized(http.MethodPost, "/update", `{"confirm":"UPDATE","expected_image_id":"sha256:`+strings.Repeat("a", 64)+`"}`, token)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != 409 {
		t.Fatalf("update response = %d %s", recorder.Code, recorder.Body.String())
	}
}
