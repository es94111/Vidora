package pricing

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// samplePayload builds a catalog just above MIN_ROWS; parse() refuses a tiny
// payload so a truncated download cannot wipe the installed prices.
func samplePayload() string {
	var builder strings.Builder
	builder.WriteString(`{"providers":{"openai":{"id":"openai","name":"OpenAI","models":{`)
	for index := 0; index < MinRows+4; index++ {
		if index != 0 {
			builder.WriteString(",")
		}
		if index == 0 {
			builder.WriteString(`"gpt-5.4":{"id":"gpt-5.4","name":"GPT-5.4",` +
				`"cost":{"input":1.25,"output":10,"cache_read":0.125}}`)
			continue
		}
		fmt.Fprintf(&builder, `"model-%d":{"id":"model-%d","name":"Model %d",`+
			`"cost":{"input":%d.5,"output":%d.5}}`, index, index, index, index, index)
	}
	builder.WriteString(`}}}}`)
	return builder.String()
}

const catalogRows = MinRows + 4

// syncFixture serves one catalog response and records what the client asked for.
type syncFixture struct {
	server   *httptest.Server
	requests int
	etags    []string
	status   int
	body     string
	etag     string
	headers  http.Header
}

func newSyncFixture(t *testing.T, body string) *syncFixture {
	t.Helper()
	fixture := &syncFixture{status: http.StatusOK, body: body, etag: `"v1"`}
	fixture.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		fixture.requests++
		fixture.etags = append(fixture.etags, request.Header.Get("If-None-Match"))
		if fixture.headers != nil {
			for name, values := range fixture.headers {
				for _, value := range values {
					writer.Header().Add(name, value)
				}
			}
		}
		if fixture.etag != "" {
			writer.Header().Set("ETag", fixture.etag)
		}
		if fixture.status == http.StatusNotModified {
			writer.WriteHeader(http.StatusNotModified)
			return
		}
		writer.WriteHeader(fixture.status)
		_, _ = writer.Write([]byte(fixture.body))
	}))
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (f *syncFixture) service(t *testing.T, now time.Time) *Service {
	t.Helper()
	service := openTestService(t)
	service.Getenv = func(name string) string {
		switch name {
		case "VIDORA_PRICING_URL":
			return f.server.URL + "/api.json"
		case "VIDORA_PRICING_SYNC_HOURS":
			return "0"
		}
		return ""
	}
	service.Now = func() time.Time { return now }
	return service
}

func TestSyncInstallsCatalog(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	fixture := newSyncFixture(t, samplePayload())
	service := fixture.service(t, now)
	result, err := service.Sync(context.Background(), true)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if result["status"] != "updated" || result["row_count"] != catalogRows || result["added"] != catalogRows {
		t.Fatalf("unexpected result %#v", result)
	}
	if result["fetched_at"] != formatTime(now) || result["checked_at"] != formatTime(now) {
		t.Fatalf("timestamps not stamped with now: %#v", result)
	}
	price, err := Lookup(context.Background(), service.DB, "openai/gpt-5.4")
	if err != nil || price == nil || price.Input != "1.250000" || price.Output != "10.000000" {
		t.Fatalf("lookup after sync = %#v, %v", price, err)
	}
	state, err := service.State(context.Background())
	if err != nil || state == nil {
		t.Fatalf("state after sync = %#v, %v", state, err)
	}
	if state.Status != "current" || state.RowCount != catalogRows || state.ETag == nil || *state.ETag != `"v1"` {
		t.Fatalf("state = %#v", state)
	}
	status, err := service.Status(context.Background())
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status["status"] != "current" || status["row_count"] != catalogRows || status["stale"] != false {
		t.Fatalf("status = %#v", status)
	}
	if status["auto_sync_hours"] != 0 {
		t.Fatalf("auto sync should be disabled: %#v", status)
	}
}

func TestSyncSkipsWithinInterval(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	fixture := newSyncFixture(t, samplePayload())
	service := fixture.service(t, now)
	service.Getenv = func(name string) string {
		if name == "VIDORA_PRICING_URL" {
			return fixture.server.URL + "/api.json"
		}
		return ""
	}
	if _, err := service.Sync(context.Background(), true); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	result, err := service.Sync(context.Background(), false)
	if err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if result["status"] != "skipped" || result["row_count"] != catalogRows {
		t.Fatalf("unexpected result %#v", result)
	}
	if result["fetched_at"] != formatTime(now) {
		t.Fatalf("skipped sync should report the stored fetch: %#v", result)
	}
	if fixture.requests != 1 {
		t.Fatalf("skipped sync contacted the source (%d requests)", fixture.requests)
	}
}

func TestSyncNotModified(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	fixture := newSyncFixture(t, samplePayload())
	service := fixture.service(t, now)
	if _, err := service.Sync(context.Background(), true); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	fixture.status = http.StatusNotModified
	later := now.Add(2 * time.Hour)
	service.Now = func() time.Time { return later }
	result, err := service.Sync(context.Background(), true)
	if err != nil {
		t.Fatalf("conditional sync: %v", err)
	}
	if result["status"] != "not_modified" || result["row_count"] != catalogRows || result["unchanged"] != catalogRows {
		t.Fatalf("unexpected result %#v", result)
	}
	if result["fetched_at"] != formatTime(now) || result["checked_at"] != formatTime(later) {
		t.Fatalf("conditional sync timestamps: %#v", result)
	}
	if fixture.etags[len(fixture.etags)-1] != `"v1"` {
		t.Fatalf("conditional headers were not sent: %#v", fixture.etags)
	}
	state, err := service.State(context.Background())
	if err != nil || state.FetchedAt == nil || *state.FetchedAt != formatTime(now) {
		t.Fatalf("state after 304 = %#v, %v", state, err)
	}
}

func TestSyncRejectsInvalidPayload(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	fixture := newSyncFixture(t, samplePayload())
	service := fixture.service(t, now)
	if _, err := service.Sync(context.Background(), true); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	fixture.body = `{"providers":{}}`
	if _, err := service.Sync(context.Background(), true); err == nil {
		t.Fatal("expected the empty provider map to fail")
	} else if err.Error() != "價格來源沒有可用的供應商資料。" {
		t.Fatalf("error = %q", err.Error())
	}
	count, err := service.RowCount(context.Background())
	if err != nil || count != catalogRows {
		t.Fatalf("rows after a failed sync = %d, %v", count, err)
	}
	status, err := service.Status(context.Background())
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status["status"] != "error" || status["error"] != "價格來源沒有可用的供應商資料。" {
		t.Fatalf("status = %#v", status)
	}
	if status["row_count"] != catalogRows {
		t.Fatalf("status lost the installed rows: %#v", status)
	}
}

func TestSyncReportsHTTPAndTransportFailures(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	for _, item := range []struct {
		name    string
		status  int
		body    string
		message string
	}{
		{"server-error", http.StatusInternalServerError, "", "價格來源回應 HTTP 500。"},
		{"not-found", http.StatusNotFound, "", "價格來源回應 HTTP 404。"},
		{"bad-utf8", http.StatusOK, "\xff", "價格來源不是 UTF-8 文字。"},
		{"invalid-json", http.StatusOK, "{", "價格來源不是有效的 JSON。"},
	} {
		fixture := newSyncFixture(t, item.body)
		fixture.status = item.status
		service := fixture.service(t, now)
		_, err := service.Sync(context.Background(), true)
		if err == nil {
			t.Fatalf("%s: expected a failure", item.name)
		}
		if err.Error() != item.message {
			t.Fatalf("%s: error = %q, want %q", item.name, err.Error(), item.message)
		}
		state, stateErr := service.State(context.Background())
		if stateErr != nil || state == nil || state.Status != "error" {
			t.Fatalf("%s: state = %#v, %v", item.name, state, stateErr)
		}
		if state.Error == nil || *state.Error != item.message {
			t.Fatalf("%s: recorded error = %#v", item.name, state.Error)
		}
	}
}

func TestSyncRejectsOversizeBody(t *testing.T) {
	fixture := newSyncFixture(t, strings.Repeat("x", MaxBytes+1))
	service := fixture.service(t, time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC))
	_, err := service.Sync(context.Background(), true)
	if err == nil || err.Error() != "價格來源檔案過大，已取消更新。" {
		t.Fatalf("error = %v", err)
	}
}

func TestSyncAcceptsBOMAndRecordsSanitizedError(t *testing.T) {
	fixture := newSyncFixture(t, "\ufeff"+samplePayload())
	service := fixture.service(t, time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC))
	if _, err := service.Sync(context.Background(), true); err != nil {
		t.Fatalf("sync with BOM: %v", err)
	}
	count, err := service.RowCount(context.Background())
	if err != nil || count != catalogRows {
		t.Fatalf("rows = %d, %v", count, err)
	}
}

func TestSyncRejectsBadSourceURL(t *testing.T) {
	service := openTestService(t)
	service.Getenv = func(name string) string {
		if name == "VIDORA_PRICING_URL" {
			return "ftp://example.test/api.json"
		}
		return ""
	}
	_, err := service.Sync(context.Background(), true)
	if err == nil || err.Error() != "VIDORA_PRICING_URL 必須是沒有帳密的 HTTP(S) 網址。" {
		t.Fatalf("error = %v", err)
	}
}

func TestTickSwallowsFailures(t *testing.T) {
	fixture := newSyncFixture(t, "")
	fixture.status = http.StatusBadGateway
	service := fixture.service(t, time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC))
	service.Getenv = func(name string) string {
		if name == "VIDORA_PRICING_URL" {
			return fixture.server.URL + "/api.json"
		}
		return ""
	}
	if result := service.Tick(context.Background()); result != nil {
		t.Fatalf("tick = %#v, want nil", result)
	}
	fixture.status = http.StatusOK
	fixture.body = samplePayload()
	result := service.Tick(context.Background())
	if result == nil || result["status"] != "updated" {
		t.Fatalf("tick after recovery = %#v", result)
	}
}

func TestRecordFailureKeepsCatalogState(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	fixture := newSyncFixture(t, samplePayload())
	service := fixture.service(t, now)
	if _, err := service.Sync(context.Background(), true); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	service.RecordFailure(context.Background(), "https://models.dev/api.json", now.Add(time.Hour), "boom\x00\nboom")
	state, err := service.State(context.Background())
	if err != nil || state == nil {
		t.Fatalf("state = %#v, %v", state, err)
	}
	if state.Status != "error" || state.Error == nil || *state.Error != "boom  boom" {
		t.Fatalf("state = %#v", state)
	}
	if state.ETag == nil || *state.ETag != `"v1"` || state.RowCount != catalogRows {
		t.Fatalf("failure dropped cached metadata: %#v", state)
	}
}
