package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/mcperrors"
)

type fakeData struct {
	search     mcperrors.SearchResult
	get        mcperrors.GetResult
	err        error
	gotQuery   string
	gotSource  *string
	gotResolve *bool
	gotLimit   int
	gotID      string
}

func (f *fakeData) Search(_ context.Context, query string, source *string, resolved *bool, limit int) (mcperrors.SearchResult, error) {
	f.gotQuery, f.gotSource, f.gotResolve, f.gotLimit = query, source, resolved, limit
	return f.search, f.err
}

func (f *fakeData) Get(_ context.Context, errorID string) (mcperrors.GetResult, error) {
	f.gotID = errorID
	return f.get, f.err
}

func run(t *testing.T, data dataSource, lines []string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	s := &server{version: "9.9.9", data: data, out: &out}
	if err := s.serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n")); err != nil {
		t.Fatalf("serve: %v", err)
	}
	if out.Len() == 0 {
		return nil
	}
	var got []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var value map[string]any
		if err := json.Unmarshal([]byte(line), &value); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		got = append(got, value)
	}
	return got
}

func TestInitializeHandshakeAndNotification(t *testing.T) {
	got := run(t, &fakeData{}, []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"probe","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
	})
	if len(got) != 2 {
		t.Fatalf("got %d responses, want 2 (notifications must stay silent): %v", len(got), got)
	}
	result, _ := got[0]["result"].(map[string]any)
	if result["protocolVersion"] != protocolVersion {
		t.Errorf("protocolVersion = %v", result["protocolVersion"])
	}
	if _, ok := result["capabilities"].(map[string]any)["tools"]; !ok {
		t.Errorf("capabilities.tools missing: %v", result["capabilities"])
	}
	info, _ := result["serverInfo"].(map[string]any)
	if info["name"] != "Vidora Error Lookup" || info["version"] != "9.9.9" {
		t.Errorf("serverInfo = %v", info)
	}
	if got[1]["result"] == nil || got[1]["error"] != nil {
		t.Errorf("ping result = %v", got[1])
	}
}

func TestToolsListIsReadOnly(t *testing.T) {
	got := run(t, &fakeData{}, []string{`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`})
	if len(got) != 1 {
		t.Fatalf("got %d responses", len(got))
	}
	list := got[0]["result"].(map[string]any)["tools"].([]any)
	names := map[string]bool{}
	for _, entry := range list {
		tool := entry.(map[string]any)
		names[tool["name"].(string)] = true
		annotations := tool["annotations"].(map[string]any)
		if annotations["readOnlyHint"] != true {
			t.Errorf("%s must be read-only: %v", tool["name"], annotations)
		}
		schema := tool["inputSchema"].(map[string]any)
		if schema["additionalProperties"] != false {
			t.Errorf("%s must reject unknown arguments", tool["name"])
		}
	}
	if !names["search_errors"] || !names["get_error"] || len(names) != 2 {
		t.Errorf("tools = %v", names)
	}
}

func TestSearchErrorsDefaultsAndPassThrough(t *testing.T) {
	data := &fakeData{search: mcperrors.SearchResult{
		Items:         []mcperrors.ErrorRecord{{ID: "err-1", Message: "boom"}},
		ReturnedCount: 1, Limit: 20, HasMore: false,
	}}
	got := run(t, data, []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_errors","arguments":{"query":"boom"}}}`,
	})
	if data.gotQuery != "boom" || data.gotLimit != mcperrors.DefaultResults {
		t.Errorf("search args = %q/%d", data.gotQuery, data.gotLimit)
	}
	content := got[0]["result"].(map[string]any)["content"].([]any)
	text := content[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, `"err-1"`) {
		t.Errorf("payload = %s", text)
	}
	if _, isErr := got[0]["result"].(map[string]any)["isError"]; isErr {
		t.Errorf("successful call marked as error: %v", got[0])
	}
}

func TestSearchErrorsHonoursExplicitLimit(t *testing.T) {
	data := &fakeData{search: mcperrors.SearchResult{Limit: 3}}
	run(t, data, []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_errors","arguments":{"limit":3,"resolved":false,"source":"jobs"}}}`,
	})
	if data.gotLimit != 3 || data.gotSource == nil || *data.gotSource != "jobs" {
		t.Errorf("args = limit %d source %v", data.gotLimit, data.gotSource)
	}
	if data.gotResolve == nil || *data.gotResolve {
		t.Errorf("resolved filter = %v", data.gotResolve)
	}
}

func TestDataErrorBecomesToolError(t *testing.T) {
	got := run(t, &fakeData{err: &mcperrors.DataError{Message: "database unavailable"}}, []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_errors","arguments":{}}}`,
	})
	result := got[0]["result"].(map[string]any)
	if result["isError"] != true {
		t.Fatalf("isError missing: %v", result)
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if text != "database unavailable" {
		t.Errorf("text = %q", text)
	}
}

func TestGetErrorRoundTrip(t *testing.T) {
	data := &fakeData{get: mcperrors.GetResult{Error: &mcperrors.ErrorRecord{ID: "err-9"}}}
	got := run(t, data, []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_error","arguments":{"error_id":"err-9"}}}`,
	})
	if data.gotID != "err-9" {
		t.Errorf("id = %q", data.gotID)
	}
	if got[0]["error"] != nil {
		t.Errorf("unexpected rpc error: %v", got[0])
	}
}

func TestProtocolErrors(t *testing.T) {
	cases := []struct {
		line string
		code float64
	}{
		{`{"jsonrpc":"2.0","id":1,"method":"nope"}`, -32601},
		{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"drop_tables","arguments":{}}}`, -32602},
		{`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_error","arguments":{}}}`, -32602},
		{`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":"oops"}`, -32602},
		{`not json`, -32700},
	}
	for _, test := range cases {
		got := run(t, &fakeData{}, []string{test.line})
		if len(got) != 1 {
			t.Fatalf("%s: got %d responses", test.line, len(got))
		}
		rpcErr, _ := got[0]["error"].(map[string]any)
		if rpcErr == nil || rpcErr["code"] != test.code {
			t.Errorf("%s: error = %v, want code %v", test.line, got[0]["error"], test.code)
		}
	}
}

func TestBlankLinesIgnored(t *testing.T) {
	got := run(t, &fakeData{}, []string{"", "   ", `{"jsonrpc":"2.0","id":1,"method":"ping"}`})
	if len(got) != 1 {
		t.Fatalf("got %d responses", len(got))
	}
}
