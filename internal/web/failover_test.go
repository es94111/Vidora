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
