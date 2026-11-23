package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/usage"
)

// fakeProvider is a provider endpoint that answers with a fixed status and
// body and counts the requests it received, so a test can prove which service
// answered.
type fakeProvider struct {
	server *httptest.Server
	hits   atomic.Int64
}

const fakeCompletion = `{"choices":[{"message":{"content":"HI"}}]}`

func newFakeProvider(t *testing.T, status int, body string) *fakeProvider {
	t.Helper()
	fake := &fakeProvider{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeProvider) provider() ai.Provider {
	return ai.Provider{
		APIKey:  "sk-test",
		BaseURL: f.server.URL,
		Model:   "test-model",
		Retry:   &ai.RetryPolicy{Retries: 0, WaitSeconds: 1},
	}
}

func testMessages() []ai.Message {
	return []ai.Message{{Role: "user", Content: "hi"}}
}

// A 主服務 that cannot serve the call hands it to its 備援 service.
func TestCompleteRecordsJobResponseAsAdminDiagnostic(t *testing.T) {
	ctx := context.Background()
	records := openTestStore(t)
	owner := "owner@example.com"
	video, err := records.CreateVideo(ctx, "測試影片", nil, nil, owner, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	videoID := textValue(video["id"])
	job, err := records.CreateJob(ctx, store.JobOptions{VideoID: videoID, Owner: &owner, Kind: "pipeline"})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	jobID := textValue(job["id"])
	attribution, err := usage.NewContext(owner, "translate", videoID, jobID, "", "", false)
	if err != nil {
		t.Fatalf("create attribution: %v", err)
	}
	provider := newFakeProvider(t, http.StatusOK, fakeCompletion)
	server := &Server{store: records}
	if reply, err := server.complete(ctx, attribution, provider.provider(), testMessages(), false); err != nil || reply != "HI" {
		t.Fatalf("complete = %q, %v", reply, err)
	}

	adminEvents, err := records.ListJobEvents(ctx, jobID, nil, 10)
	if err != nil {
		t.Fatalf("list admin events: %v", err)
	}
	last := adminEvents[len(adminEvents)-1]
	if last["level"] != store.JobEventLevelDiagnostic || !strings.Contains(textValue(last["message"]), `"content":"HI"`) {
		t.Fatalf("last admin event = %#v, want model response diagnostic", last)
	}
	ownerEvents, err := records.ListJobEvents(ctx, jobID, &owner, 10)
	if err != nil {
		t.Fatalf("list owner events: %v", err)
	}
	for _, event := range ownerEvents {
		if event["level"] == store.JobEventLevelDiagnostic {
			t.Fatalf("owner events exposed diagnostic: %#v", ownerEvents)
		}
	}
}

func TestCompleteFailsOverToBackupService(t *testing.T) {
	primary := newFakeProvider(t, http.StatusServiceUnavailable, `{"error":"down"}`)
	backup := newFakeProvider(t, http.StatusOK, fakeCompletion)
	provider := primary.provider()
	provider.Fallbacks = []ai.Provider{backup.provider()}

	reply, err := (&Server{}).complete(context.Background(), nil, provider, testMessages(), false)
	if err != nil || reply != "HI" {
		t.Fatalf("reply = %q, %v", reply, err)
	}
	if primary.hits.Load() != 1 || backup.hits.Load() != 1 {
		t.Fatalf("hits = primary %d, backup %d; want 1 and 1", primary.hits.Load(), backup.hits.Load())
	}
}

func TestTranslationProviderErrorsSurviveFailoverAndFullLogDownload(t *testing.T) {
	const secret = "provider-test-credential"
	primary := newFakeProvider(t, http.StatusServiceUnavailable,
		`{"error":{"message":"Upstream overloaded; credential provider-test-credential","type":"temporary","code":"busy"},"request_id":"primary-42"}`)
	embedded := newFakeProvider(t, http.StatusOK,
		`{"error":{"message":"Backup upstream timed out","code":504,"request_id":"backup-43"}}`)
	backup := newFakeProvider(t, http.StatusOK, fakeCompletion)
	chain := primary.provider()
	chain.ServiceName = "primary"
	chain.APIKey = secret
	chain.Retry = &ai.RetryPolicy{Retries: 1}
	chain.Fallbacks = []ai.Provider{embedded.provider(), backup.provider()}

	f := newTranslateJobFixture(t, plainSegments("cue"))
	finished, _ := f.run("translate", nil, func(ctx context.Context, job *jobs.Context) error {
		reply, err := f.server.jobCompleteForJob(ctx, chain, job, "translate")(testMessages(), true)
		if err == nil && reply != "HI" {
			t.Errorf("unexpected backup reply %q", reply)
		}
		return err
	})
	if finished["status"] != "completed" || primary.hits.Load() != 2 || embedded.hits.Load() != 1 || backup.hits.Load() != 1 {
		t.Fatalf("job = %v, provider hits = %d, %d, %d", finished, primary.hits.Load(), embedded.hits.Load(), backup.hits.Load())
	}
	jobID := textValue(finished["id"])
	ctx := context.Background()
	for i := range 1002 {
		message := fmt.Sprintf("retained log line %04d", i)
		if _, err := f.server.store.AddJobEvent(ctx, jobID, message, "info", "test", store.MaxJobEventBytes); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.server.store.AddJobEvent(ctx, jobID, "admin-only raw payload",
		store.JobEventLevelDiagnostic, "test", store.MaxJobDetailBytes); err != nil {
		t.Fatal(err)
	}

	path := "/api/jobs/" + jobID + "/logs"
	owner := signedIn(t, f.server.sessions, f.owner)
	file := adminRequest(t, f.server, http.MethodGet, path+"?download=1", owner, "", nil)
	log := file.Body.String()
	if file.Code != http.StatusOK || !strings.HasSuffix(file.Header().Get("Content-Disposition"), `.log"`) {
		t.Fatalf("download = %d, headers = %v", file.Code, file.Header())
	}
	for _, want := range []string{
		"HTTP 503", "服務：primary", "模型：test-model", "請求 ID：primary-42", "錯誤代碼：busy",
		"錯誤類型：temporary", "Upstream overloaded; credential [已隱藏金鑰]",
		"HTTP 200", "請求 ID：backup-43", "錯誤代碼：504", "Backup upstream timed out",
		"retained log line 0000", "retained log line 1001",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("download missing %q", want)
		}
	}
	if strings.Count(log, "請求 ID：primary-42") != 2 ||
		strings.Index(log, "請求 ID：primary-42") > strings.Index(log, "請求 ID：backup-43") ||
		strings.Index(log, "請求 ID：backup-43") > strings.Index(log, "retained log line 0000") ||
		strings.Contains(log, secret) || strings.Contains(log, "admin-only raw payload") {
		t.Fatal("download has incorrect ordering, retries, or diagnostic redaction")
	}
	recent := adminRequest(t, f.server, http.MethodGet, path, owner, "", nil)
	if events, _ := decodeJSON(t, recent)["events"].([]any); len(events) != 200 || strings.Contains(recent.Body.String(), "primary-42") {
		t.Fatalf("JSON returned %d events, want the most recent 200", len(events))
	}
	limited := adminRequest(t, f.server, http.MethodGet, path+"?download=1&limit=1", owner, "", nil)
	if !strings.Contains(limited.Body.String(), "retained log line 1001") || strings.Contains(limited.Body.String(), "retained log line 1000") {
		t.Fatal("download ignored the explicit limit")
	}
	foreign := signedIn(t, f.server.sessions, adminTestViewer)
	denied := adminRequest(t, f.server, http.MethodGet, path+"?download=1", foreign, "", nil)
	if denied.Code != http.StatusNotFound || strings.Contains(denied.Body.String(), "primary-42") {
		t.Fatalf("foreign download = %d", denied.Code)
	}
}

func TestTranslationProviderRefusalAppearsInJobLog(t *testing.T) {
	refusal := newFakeProvider(t, http.StatusOK,
		`{"choices":[{"finish_reason":"content_filter","message":{"refusal":"provider refused this request"}}],"usage":{"prompt_tokens":13,"completion_tokens":2}}`)
	f := newTranslateJobFixture(t, plainSegments("cue"))
	f.server.usage = usage.New(f.server.store.DB(), nil, nil)
	finished, messages := f.run("translate", nil, func(ctx context.Context, job *jobs.Context) error {
		_, err := f.server.jobCompleteForJob(ctx, refusal.provider(), job, "translate")(testMessages(), true)
		return err
	})
	if finished["status"] != "failed" || refusal.hits.Load() != 1 ||
		!containsMessage(messages, "錯誤代碼：content_filter") || !containsMessage(messages, "provider refused this request") {
		t.Fatalf("job = %v, hits = %d, log = %v", finished["status"], refusal.hits.Load(), messages)
	}
	var input, output int
	var status string
	err := f.server.store.DB().QueryRow("SELECT input_tokens, output_tokens, status FROM ai_usage WHERE job_id = ?", finished["id"]).
		Scan(&input, &output, &status)
	if err != nil || input != 13 || output != 2 || status != "error" {
		t.Fatalf("usage = %d / %d, status = %s, query = %v", input, output, status, err)
	}
}

func TestTranslationProviderReportsMalformedAndTopLevelFailures(t *testing.T) {
	for _, test := range []struct {
		body, contentType, message string
		unreadable                 bool
	}{
		{"Unstructured proxy body with echoed input", "text/plain", "invalid_json", true},
		{`{"status":502,"message":"Upstream unavailable"}`, "application/json", "Upstream unavailable", false},
		{`{"choices":[{"message":{}}]}`, "application/json", "invalid_chat_response", true},
	} {
		t.Run(test.message, func(t *testing.T) {
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Request-Id", "report-42")
				w.Header().Set("Content-Type", test.contentType)
				_, _ = w.Write([]byte(test.body))
			}))
			t.Cleanup(primary.Close)
			f := newTranslateJobFixture(t, plainSegments("cue"))
			backup := newFakeProvider(t, http.StatusOK, fakeCompletion)
			provider := ai.Provider{BaseURL: primary.URL, Model: "primary", APIKey: "test-key", Fallbacks: []ai.Provider{backup.provider()}}
			finished, messages := f.run("translate", nil, func(ctx context.Context, job *jobs.Context) error {
				_, err := f.server.jobCompleteForJob(ctx, provider, job, "translate")(testMessages(), true)
				if err != nil {
					return err
				}
				if test.unreadable {
					provider.Fallbacks = nil
					_, err = f.server.jobCompleteForJob(ctx, provider, job, "translate")(testMessages(), true)
					var format *ai.TranslationFormatError
					if !errors.As(err, &format) {
						t.Errorf("unreadable response returned %v, want TranslationFormatError", err)
					}
				}
				return nil
			})
			if finished["status"] != "completed" || backup.hits.Load() != 1 || !containsMessage(messages, test.message) ||
				!containsMessage(messages, "請求 ID：report-42") {
				t.Fatalf("job = %v (%v), backup hits = %d, log = %v", finished["status"], finished["error"], backup.hits.Load(), messages)
			}
			if test.contentType == "text/plain" && containsMessage(messages, test.body) {
				t.Error("the owner log contains the unstructured upstream body")
			}
		})
	}
}

// A request the provider refuses (400) is the request's problem; the backup is
// not charged for the same refusal.
func TestCompleteKeepsRequestErrorsOnPrimary(t *testing.T) {
	primary := newFakeProvider(t, http.StatusBadRequest, `{"error":"bad request"}`)
	backup := newFakeProvider(t, http.StatusOK, fakeCompletion)
	provider := primary.provider()
	provider.Fallbacks = []ai.Provider{backup.provider()}

	_, err := (&Server{}).complete(context.Background(), nil, provider, testMessages(), false)
	if err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("error = %v, want the primary's 400", err)
	}
	if backup.hits.Load() != 0 {
		t.Fatalf("backup hits = %d, want 0", backup.hits.Load())
	}
}

// A primary without a key cannot serve at all, so the keyed backup answers
// without the primary being contacted.
func TestCompleteSkipsKeylessPrimary(t *testing.T) {
	primary := newFakeProvider(t, http.StatusOK, fakeCompletion)
	backup := newFakeProvider(t, http.StatusOK, fakeCompletion)
	provider := primary.provider()
	provider.APIKey = ""
	provider.Fallbacks = []ai.Provider{backup.provider()}

	reply, err := (&Server{}).complete(context.Background(), nil, provider, testMessages(), false)
	if err != nil || reply != "HI" {
		t.Fatalf("reply = %q, %v", reply, err)
	}
	if primary.hits.Load() != 0 || backup.hits.Load() != 1 {
		t.Fatalf("hits = primary %d, backup %d; want 0 and 1", primary.hits.Load(), backup.hits.Load())
	}
}

// When every service fails, the message names the switch so the operator can
// see both the primary's and the backup's failure.
func TestCompleteReportsBothServicesWhenAllFail(t *testing.T) {
	primary := newFakeProvider(t, http.StatusServiceUnavailable, `{"error":"down"}`)
	backup := newFakeProvider(t, http.StatusBadGateway, `{"error":"also down"}`)
	provider := primary.provider()
	provider.Fallbacks = []ai.Provider{backup.provider()}

	_, err := (&Server{}).complete(context.Background(), nil, provider, testMessages(), false)
	if err == nil || !strings.Contains(err.Error(), "主服務與備援服務都無法使用") || !strings.Contains(err.Error(), "（備援：") {
		t.Fatalf("error = %v, want both services named", err)
	}
}

// A chain without any key fails with the setting the operator must fix, before
// any request leaves.
func TestCompleteWithoutAnyKeyNamesTheMissingSetting(t *testing.T) {
	primary := newFakeProvider(t, http.StatusOK, fakeCompletion)
	backup := newFakeProvider(t, http.StatusOK, fakeCompletion)
	provider := primary.provider()
	provider.APIKey = ""
	backupProvider := backup.provider()
	backupProvider.APIKey = ""
	provider.Fallbacks = []ai.Provider{backupProvider}

	_, err := (&Server{}).complete(context.Background(), nil, provider, testMessages(), false)
	if err == nil || !strings.HasPrefix(err.Error(), "尚未設定") {
		t.Fatalf("error = %v, want the missing-key message", err)
	}
	if primary.hits.Load() != 0 {
		t.Fatalf("primary hits = %d, want 0", primary.hits.Load())
	}
}

// A ledger refusal of the question itself (quota, disabled account, share
// dedup) answers the whole question: the walk stops and the refusal reaches
// the caller with its own message instead of a misleading failover verdict.
func TestWithFailoverStopsOnReservationRefusal(t *testing.T) {
	provider := ai.Provider{APIKey: "sk-primary",
		Fallbacks: []ai.Provider{{APIKey: "sk-backup"}}}
	calls := 0
	_, err := withFailover(context.Background(), provider, errMissing,
		func(ai.Provider) (any, error) {
			calls++
			return nil, reservationRefused{fmt.Errorf("已達本月 AI 請求配額，請聯絡管理員或等待下個月（UTC）重置。")}
		})
	if calls != 1 {
		t.Fatalf("attempts = %d, want the walk stopped after one", calls)
	}
	if err == nil || !strings.Contains(err.Error(), "已達本月 AI 請求配額") {
		t.Fatalf("error = %v, want the refusal preserved", err)
	}
	if isReservationRefusal(fmt.Errorf("plain")) {
		t.Fatal("a plain error must not read as a reservation refusal")
	}
}

var errMissing = errors.New("尚未設定金鑰")
