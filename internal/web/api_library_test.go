package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/apitoken"
)

func TestAPIV1LibraryRegistryMatchesSpecAndRouting(t *testing.T) {
	paths := oadDocument(t)["paths"].(map[string]any)
	seen := map[string]bool{}
	slot := regexp.MustCompile(`\{[^}]+\}`)
	for _, route := range v1Routes {
		path := "/api/v1" + strings.TrimPrefix(route.path, "/api")
		name := route.method + " " + path
		if seen[name] {
			t.Errorf("duplicate %s", name)
		}
		seen[name] = true
		concrete := slot.ReplaceAllStringFunc(path, func(key string) string {
			switch key {
			case "{kind}":
				return "transcription"
			case "{view}", "{action}":
				if strings.HasPrefix(path, "/api/v1/jobs/") {
					return "retry"
				}
				if route.method == "GET" {
					return "active"
				}
				return "preview"
			default:
				return "00000000-0000-4000-8000-000000000001"
			}
		})
		got, ok := matchV1Operation(route.method, concrete)
		if !ok || got.path != route.path || got.scope != route.scope {
			t.Errorf("routing %s got %+v", name, got)
		}
		item, _ := paths[path].(map[string]any)
		op, _ := item[strings.ToLower(route.method)].(map[string]any)
		if op["x-vidora-scope"] != route.scope || op["x-vidora-mcp"] != route.mcp || (route.scope == apitoken.ScopeAI && op["x-vidora-paid"] != true) {
			t.Errorf("spec mismatch %s", name)
		}
	}
}

func TestAPIV1DictionaryAndLibraryAccess(t *testing.T) {
	s, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	reader, _ := createPAT(t, s, cookie, `{"name":"reader"}`)
	writer, _ := createPAT(t, s, cookie, `{"name":"writer","scopes":["vidora.write"]}`)
	const path = "/api/v1/dictionaries/transcription"
	if got := apiCall(t, s, "GET", path, nil, cookie, ""); got.Code != 401 {
		t.Errorf("cookie-only returned %d", got.Code)
	}
	for _, test := range []struct {
		token, method, path, body string
		status                    int
	}{
		{reader, "GET", "/api/v1/config", "", 200},
		{reader, "POST", path, `{"add":"A > A1"}`, 403},
		{writer, "PUT", path, `{"text":""}`, 400},
		{writer, "PUT", path, `{"text":"","revision":false}`, 400},
		{writer, "POST", path, `{"add":[{"wrong":["A\nB"],"right":"A1"}]}`, 400},
		{writer, "POST", path, `{"add":"A,B,C > A1","revision":0}`, 200},
		{writer, "PUT", path, `{"text":"","revision":0}`, 409},
		{writer, "POST", "/api/v1/folders", `{"name":"研究"}`, 201},
	} {
		h := bearer(test.token)
		h["Content-Type"] = "application/json"
		res := apiCall(t, s, test.method, test.path, h, nil, test.body)
		if res.Code != test.status {
			t.Errorf("%s %s got %d want %d: %.160s", test.method, test.path, res.Code, test.status, res.Body.String())
		}
	}
	res := apiCall(t, s, "GET", path, bearer(reader), nil, "")
	got := decodeObject(t, res)
	if got["text"] != "A,B,C > A1" || got["count"] != float64(3) || got["revision"] != float64(1) || res.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("dictionary %v", got)
	}
}

func TestAPIV1ApprovalBeforeWork(t *testing.T) {
	s, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	paid, _ := createPAT(t, s, cookie, `{"name":"mock","scopes":["vidora.write","vidora.ai"]}`)
	writer, _ := createPAT(t, s, cookie, `{"name":"writer","scopes":["vidora.write"]}`)
	const video = "/api/v1/videos/00000000-0000-4000-8000-000000000001"
	for _, test := range []struct {
		token, path, qty, reason, body string
		status                         int
	}{
		{writer, video + "/ask", "1", "測試", "{}", 403},
		{paid, video + "/ask", "", "", "{}", 428},
		{paid, video + "/transcribe", "0", "測試", "{}", 428},
		{paid, video + "/translate", "1", " ", "{}", 428},
		{paid, video + "/process", "1.1", "測試", "{}", 428},
		{paid, video + "/chapters/generate", "10001", "測試", "{}", 428},
		{paid, video + "/uploads/abc/complete?auto_process=true", "", "", "{}", 428},
		{paid, "/api/v1/jobs/abc/retry", "", "", "{}", 428},
		{paid, "/api/v1/videos/import-url/confirm", "1", "測試", `{"preview_id":"mock","selected_ids":["a","b"]}`, 428},
		{paid, video + "/ask", "1", "測試", `{"question":"測試"}`, 404},
	} {
		h := bearer(test.token)
		h["Content-Type"] = "application/json"
		if test.qty != "" {
			h["X-Vidora-AI-Confirmed"] = "true"
			h["X-Vidora-AI-Quantity"] = test.qty
			h["X-Vidora-AI-Reason"] = url.QueryEscape(test.reason)
		}
		got := apiCall(t, s, http.MethodPost, test.path, h, nil, test.body)
		if got.Code != test.status {
			t.Errorf("%s: got %d want %d: %.160s", test.path, got.Code, test.status, got.Body.String())
		}
	}
	if scope, _ := v1OperationScope("POST", "/api/v1/jobs/abc/cancel"); scope != apitoken.ScopeWrite {
		t.Fatal("cancel should not require AI")
	}
}

func TestAPIV1SettingsAndMetadataCommitTogether(t *testing.T) {
	s, manager, _ := apiTestServer(t)
	key, _ := createPAT(t, s, signedIn(t, manager, apiTestUser), `{"name":"library","scopes":["vidora.write"]}`)
	video, err := s.store.CreateVideo(t.Context(), "影片", nil, nil, apiTestUser, "")
	if err != nil {
		t.Fatal(err)
	}
	h := bearer(key)
	h["Content-Type"] = "application/json"
	id := video["id"].(string)
	for _, test := range []struct {
		body       string
		code, size int
	}{
		{`{"settings":{"font_size":34},"title":"編輯後"}`, 200, 34},
		{`{"settings":{"font_size":40},"title":" "}`, 400, 34},
	} {
		res := apiCall(t, s, "PUT", "/api/v1/videos/"+id, h, nil, test.body)
		v, err := s.store.GetVideo(t.Context(), id, nil)
		if res.Code != test.code || err != nil || v["title"] != "編輯後" || numberOf(v["settings"].(map[string]any)["font_size"]) != int64(test.size) {
			t.Fatalf("metadata status=%d err=%v title=%v font=%v", res.Code, err, v["title"], v["settings"].(map[string]any)["font_size"])
		}
	}
}

func TestAPIV1ShareAIRequiresPermission(t *testing.T) {
	f := newShareServer(t)
	cookie := signedIn(t, f.auth, shareTestOwner)
	writer, _ := createPAT(t, f.server, cookie, `{"name":"writer","scopes":["vidora.write"]}`)
	ai, _ := createPAT(t, f.server, cookie, `{"name":"share settings","scopes":["vidora.write","vidora.ai"]}`)
	folder, err := f.store.CreateFolder(t.Context(), "課程", shareTestOwner)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/videos/" + f.seedVideo() + "/shares", "/api/v1/folders/" + textOf(folder["id"]) + "/shares"} {
		call := func(key, method, url, body string, want int) map[string]any {
			t.Helper()
			headers := bearer(key)
			headers["Content-Type"] = "application/json"
			res := apiCall(t, f.server, method, url, headers, nil, body)
			if res.Code != want {
				t.Fatalf("%s %s returned %d, want %d", method, url, res.Code, want)
			}
			return decodeObject(t, res)
		}
		call(writer, "POST", path, `{"allow_ai":true}`, 403)
		created := call(writer, "POST", path, `{"allow_ai":false}`, 201)
		link := path + "/" + textOf(created["share"].(map[string]any)["id"])
		call(writer, "PUT", link, `{"ai_anonymous_limit":5}`, 403)
		call(writer, "PUT", link, `{"allow_ai":true}`, 403)
		call(ai, "PUT", link, `{"allow_ai":true}`, 200)
		call(writer, "PUT", link, `{"allow_ai":false,"ai_anonymous_limit":null}`, 200)
	}
}
