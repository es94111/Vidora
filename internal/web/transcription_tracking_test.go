package web

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/usage"
)

// transcriptionTrackingFixture wires the real usage service onto a fixture
// server and hands back the attribution a transcription job would carry.
func transcriptionTrackingFixture(t *testing.T) (*translateJobFixture, *usage.Context, string) {
	t.Helper()
	fixture := newTranslateJobFixture(t, plainSegments("cue"))
	wireUsageTracking(fixture)
	clip := filepath.Join(t.TempDir(), "clip-0.wav")
	if err := os.WriteFile(clip, []byte("fake clip audio"), 0o600); err != nil {
		t.Fatalf("write clip: %v", err)
	}
	attribution := &usage.Context{
		Owner: fixture.owner, VideoID: fixture.videoID,
		JobID: "job-track-1", RequestID: "req-track-1",
	}
	return fixture, attribution, clip
}

func transcriptionProvider(stub *httptest.Server) ai.Provider {
	return ai.Provider{
		APIKey: "test-key", BaseURL: stub.URL, Model: "whisper-1", Protocol: "openai",
		ServiceID: "svc-transcribe", ServiceName: "轉錄測試服務",
	}
}

type transcriptionRow struct {
	status    string
	errorCode string
	input     sql.NullInt64
	output    sql.NullInt64
	upstream  sql.NullInt64
}

func readTranscriptionRow(t *testing.T, fixture *translateJobFixture) transcriptionRow {
	t.Helper()
	var row transcriptionRow
	err := fixture.server.db.QueryRowContext(context.Background(),
		"SELECT status, error_code, input_tokens, output_tokens, upstream_status "+
			"FROM ai_usage WHERE kind = 'transcription'").
		Scan(&row.status, &row.errorCode, &row.input, &row.output, &row.upstream)
	if err != nil {
		t.Fatalf("read transcription row: %v", err)
	}
	return row
}

func serviceErrorCount(t *testing.T, fixture *translateJobFixture, source string) int {
	t.Helper()
	var count int
	err := fixture.server.db.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM service_errors WHERE source = ?", source).Scan(&count)
	if err != nil {
		t.Fatalf("count service errors: %v", err)
	}
	return count
}

// TestTranscriptionTrackingReportsProviderTokens proves the token pair a
// transcription provider reports in its usage block lands on the tracked
// row, and that a provider reporting no usage block leaves both counters
// NULL — unknown, never a fabricated zero.
func TestTranscriptionTrackingReportsProviderTokens(t *testing.T) {
	t.Run("reported usage is recorded", func(t *testing.T) {
		fixture, attribution, clip := transcriptionTrackingFixture(t)
		stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"hello","segments":[],` +
				`"usage":{"prompt_tokens":321,"completion_tokens":45,"total_tokens":366}}`))
		}))
		defer stub.Close()
		if _, err := fixture.server.transcribeAudioTracked(context.Background(), attribution,
			transcriptionProvider(stub), clip, "", nil); err != nil {
			t.Fatalf("transcribe: %v", err)
		}
		row := readTranscriptionRow(t, fixture)
		if row.status != "success" {
			t.Fatalf("status = %q, want success", row.status)
		}
		if !row.input.Valid || row.input.Int64 != 321 || !row.output.Valid || row.output.Int64 != 45 {
			t.Fatalf("tokens = %v/%v, want the provider-reported 321/45", row.input, row.output)
		}
	})

	t.Run("unreported usage stays unknown", func(t *testing.T) {
		fixture, attribution, clip := transcriptionTrackingFixture(t)
		stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"hello","segments":[]}`))
		}))
		defer stub.Close()
		if _, err := fixture.server.transcribeAudioTracked(context.Background(), attribution,
			transcriptionProvider(stub), clip, "", nil); err != nil {
			t.Fatalf("transcribe: %v", err)
		}
		row := readTranscriptionRow(t, fixture)
		if row.status != "success" {
			t.Fatalf("status = %q, want success", row.status)
		}
		if row.input.Valid || row.output.Valid {
			t.Fatalf("tokens = %v/%v, want both NULL when the provider reports none", row.input, row.output)
		}
	})
}

// TestTranscriptionTrackingCancelled proves an attempt cut short by the
// caller's cancellation is recorded as cancelled — not as a provider
// failure — and writes no service-error row.
func TestTranscriptionTrackingCancelled(t *testing.T) {
	fixture, attribution, clip := transcriptionTrackingFixture(t)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"hello","segments":[]}`))
	}))
	defer stub.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fixture.server.transcribeAudioTracked(ctx, attribution,
		transcriptionProvider(stub), clip, "", nil); err == nil {
		t.Fatal("transcribe with a cancelled context should fail")
	}
	row := readTranscriptionRow(t, fixture)
	if row.status != "cancelled" || row.errorCode != "cancelled" {
		t.Fatalf("row = %q/%q, want cancelled/cancelled", row.status, row.errorCode)
	}
	if row.upstream.Valid {
		t.Fatalf("upstream status = %v, want NULL for a cancelled attempt", row.upstream)
	}
	if count := serviceErrorCount(t, fixture, "ai"); count != 0 {
		t.Fatalf("service_errors rows = %d, want 0 for a cancelled attempt", count)
	}
}

// TestTranscriptionTrackingUpstreamFailure pins the pre-existing behaviour
// the cancellation split must not disturb: a genuine provider answer of
// failure is an error row plus one service-error row.
func TestTranscriptionTrackingUpstreamFailure(t *testing.T) {
	fixture, attribution, clip := transcriptionTrackingFixture(t)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad audio"}}`))
	}))
	defer stub.Close()
	if _, err := fixture.server.transcribeAudioTracked(context.Background(), attribution,
		transcriptionProvider(stub), clip, "", nil); err == nil {
		t.Fatal("transcribe against a failing provider should fail")
	}
	row := readTranscriptionRow(t, fixture)
	if row.status != "error" || row.errorCode != "transcription_failed" {
		t.Fatalf("row = %q/%q, want error/transcription_failed", row.status, row.errorCode)
	}
	if !row.upstream.Valid || row.upstream.Int64 != 400 {
		t.Fatalf("upstream status = %v, want 400", row.upstream)
	}
	if count := serviceErrorCount(t, fixture, "ai"); count != 1 {
		t.Fatalf("service_errors rows = %d, want 1 for a genuine provider failure", count)
	}
}

// TestAskSearchTrackingCancelled proves the same split for the Ask web
// search: a caller cancellation is a cancelled row with no service-error
// row, while a real search failure keeps the error classification.
func TestAskSearchTrackingCancelled(t *testing.T) {
	fixture, attribution, _ := transcriptionTrackingFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fixture.server.trackAskSearch(ctx, attribution, fixture.videoID, 0, context.Canceled)
	var status, errorCode string
	err := fixture.server.db.QueryRowContext(context.Background(),
		"SELECT status, error_code FROM ai_usage WHERE kind = 'search'").Scan(&status, &errorCode)
	if err != nil {
		t.Fatalf("read search row: %v", err)
	}
	if status != "cancelled" || errorCode != "cancelled" {
		t.Fatalf("row = %q/%q, want cancelled/cancelled", status, errorCode)
	}
	if count := serviceErrorCount(t, fixture, "ai"); count != 0 {
		t.Fatalf("service_errors rows = %d, want 0 for a cancelled search", count)
	}
}
