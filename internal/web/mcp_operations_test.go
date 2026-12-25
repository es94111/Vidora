package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestMCPFindAPISearchesVersionedOperations(t *testing.T) {
	text, problem := mcpFindAPI(map[string]any{"query": "筆記", "limit": float64(10)}, false)
	if problem != "" {
		t.Fatal(problem)
	}
	var result struct {
		Count      int `json:"count"`
		Operations []struct {
			Method string `json:"method"`
			Path   string `json:"path"`
			Scope  string `json:"scope"`
		} `json:"operations"`
	}
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatal(err)
	}
	if result.Count == 0 || result.Count > 10 {
		t.Fatalf("matches = %d: %s", result.Count, text)
	}
	if !strings.Contains(text, `"created_at"`) || !strings.Contains(text, `"timestamp_ms"`) {
		t.Fatalf("response schema references were not expanded: %s", text)
	}
	for _, operation := range result.Operations {
		if !strings.HasPrefix(operation.Path, "/api/v1/") || operation.Method == "" || operation.Scope == "" {
			t.Fatalf("incomplete or non-v1 operation: %+v", operation)
		}
	}
}

func TestMCPFindAPIHonorsMethodAndLimit(t *testing.T) {
	text, problem := mcpFindAPI(map[string]any{"query": "video", "method": "GET", "limit": float64(2)}, false)
	if problem != "" {
		t.Fatal(problem)
	}
	var result struct {
		Operations []struct {
			Method string `json:"method"`
		} `json:"operations"`
	}
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Operations) > 2 {
		t.Fatalf("limit ignored: %s", text)
	}
	for _, operation := range result.Operations {
		if operation.Method != "GET" {
			t.Fatalf("method filter ignored: %s", text)
		}
	}
	if _, problem := mcpFindAPI(map[string]any{"query": "   "}, false); problem == "" {
		t.Fatal("blank query accepted")
	}
}

func TestMCPNewToolsHaveSafetyAnnotations(t *testing.T) {
	byName := map[string]mcpTool{}
	for _, tool := range mcpTools {
		byName[tool.Name] = tool
	}
	for _, name := range []string{"find_api", "api_request", "get_dictionary", "change_dictionary"} {
		if byName[name].Name == "" {
			t.Fatalf("missing tool %q", name)
		}
	}
	api := byName["api_request"]
	if api.scope != "" || api.Annotations["destructiveHint"] != true || api.Annotations["openWorldHint"] != true {
		t.Fatalf("api_request must check operation scopes dynamically and disclose broad write/egress ability: %+v", api)
	}
	if !strings.Contains(api.Description, "vidora.write") || !strings.Contains(api.Description, "vidora.ai") || !strings.Contains(api.Description, "數量與原因") {
		t.Fatalf("paid scope and confirmation requirements are missing: %s", api.Description)
	}
	if byName["change_dictionary"].scope != "vidora.write" {
		t.Fatalf("dictionary write scope = %q", byName["change_dictionary"].scope)
	}
}

func TestMCPDictionaryWriteOnlyKeyAndPaidApprovalBoundary(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	writeKey, _ := createPAT(t, server, cookie, `{"name":"dictionary writer","scopes":["vidora.write"]}`)
	listed := mcpCall(t, server, writeKey, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	names := []string{}
	for _, raw := range listed["result"].(map[string]any)["tools"].([]any) {
		names = append(names, raw.(map[string]any)["name"].(string))
	}
	if !strings.Contains(strings.Join(names, ","), "change_dictionary") || strings.Contains(strings.Join(names, ","), "get_dictionary") {
		t.Fatalf("write-only tool list = %v", names)
	}
	changed := mcpCall(t, server, writeKey, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"change_dictionary","arguments":{"kind":"transcription","add":"扣八 > Kubernetes","revision":0}}}`)
	if changed["error"] != nil || changed["result"].(map[string]any)["isError"] != false {
		t.Fatalf("dictionary change = %v", changed)
	}
	rules, _, err := server.store.Dictionary(context.Background(), apiTestUser, "transcription")
	if err != nil || len(rules) != 1 || rules[0].Source != "扣八" || rules[0].Target != "Kubernetes" {
		t.Fatalf("saved dictionary = %+v (%v)", rules, err)
	}

	paidKey, _ := createPAT(t, server, cookie, `{"name":"paid writer","scopes":["vidora.read","vidora.write","vidora.ai"]}`)
	spoofed := apiCall(t, server, http.MethodPost, "/mcp", map[string]string{
		"Authorization":         "Bearer " + paidKey,
		"Content-Type":          "application/json",
		"X-Vidora-AI-Confirmed": "true",
		"X-Vidora-AI-Quantity":  "1",
		"X-Vidora-AI-Reason":    "外層 header 不代表同意",
	}, nil, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"api_request","arguments":{"method":"POST","path":"/api/v1/videos/import-url","body":{}}}}`)
	if spoofed.Code != http.StatusOK {
		t.Fatalf("MCP status = %d: %s", spoofed.Code, spoofed.Body)
	}
	var reply map[string]any
	if err := json.Unmarshal(spoofed.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	result, _ := reply["result"].(map[string]any)
	content, _ := result["content"].([]any)
	if result["isError"] != true || len(content) == 0 || !strings.Contains(content[0].(map[string]any)["text"].(string), "同意") {
		t.Fatalf("outer header bypassed explicit confirmation: %v", reply)
	}

	staffCookie := signedIn(t, manager, adminTestStaff)
	adminKey, _ := createPAT(t, server, staffCookie, `{"name":"paid admin","scopes":["vidora.admin","vidora.read","vidora.write","vidora.ai"]}`)
	adminPaid := apiCall(t, server, http.MethodPost, "/mcp", map[string]string{
		"Authorization":         "Bearer " + adminKey,
		"Content-Type":          "application/json",
		"X-Vidora-AI-Confirmed": "true",
		"X-Vidora-AI-Quantity":  "1",
		"X-Vidora-AI-Reason":    "外層 header 不代表同意",
	}, nil, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"admin_api_request","arguments":{"method":"POST","path":"/api/admin/services/00000000-0000-4000-8000-000000000001/test"}}}`)
	if adminPaid.Code != http.StatusOK {
		t.Fatalf("admin MCP status = %d: %s", adminPaid.Code, adminPaid.Body)
	}
	var adminReply map[string]any
	if err := json.Unmarshal(adminPaid.Body.Bytes(), &adminReply); err != nil {
		t.Fatal(err)
	}
	adminResult, _ := adminReply["result"].(map[string]any)
	adminContent, _ := adminResult["content"].([]any)
	if adminResult["isError"] != true || len(adminContent) == 0 || !strings.Contains(adminContent[0].(map[string]any)["text"].(string), "同意") {
		t.Fatalf("outer header bypassed admin confirmation: %v", adminReply)
	}
}

func TestMCPFindAPIAdminDiscovery(t *testing.T) {
	for _, include := range []bool{false, true} {
		text, problem := mcpFindAPI(map[string]any{"query": "/api/admin/services/", "method": "POST"}, include)
		if problem != "" || strings.Contains(text, `"tool":"admin_api_request"`) != include || include && !strings.Contains(text, `"path":"/api/admin/services/`) {
			t.Fatalf("admin %v: %.160s %s", include, text, problem)
		}
	}
}
