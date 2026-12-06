package usage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// TestTrackRecordsAttemptWithoutCharging proves the non-charging tracker
// writes a complete attempt row — grouping, provider attribution, character
// counts kept apart — while the monthly question quota and the account's
// usage counters stay untouched (TTS must never draw on the 問答配額).
func TestTrackRecordsAttemptWithoutCharging(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, nil)
	reported := int64(120)
	estimated := int64(118)
	upstream := 200
	id, err := h.usage.Track(h.ctx, TrackEvent{
		Owner: scenarioOwner, Operation: "reading_tts", Kind: "tts",
		ServiceID: "reading-tts-elevenlabs", ServiceName: "朗讀 TTS / ElevenLabs",
		Model: "eleven_multilingual_v2", VideoID: "video-1", RequestID: "playback-0001",
		SegmentRef: "part:3", Status: StatusSuccess, DurationMS: 842,
		ProviderRequestID: "el-req-1", UpstreamStatus: &upstream,
		ReportedChars: &reported, EstimatedChars: &estimated,
		ErrorSource: "reading-tts",
	})
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	var status, requestID, providerRequestID, segmentRef string
	var gotReported, gotEstimated sql.NullInt64
	var gotUpstream sql.NullInt64
	if err := h.db.QueryRowContext(h.ctx,
		"SELECT status, request_id, provider_request_id, segment_ref, reported_chars, estimated_chars, upstream_status "+
			"FROM ai_usage WHERE id = ?", id).Scan(
		&status, &requestID, &providerRequestID, &segmentRef, &gotReported, &gotEstimated, &gotUpstream); err != nil {
		t.Fatalf("read tracked row: %v", err)
	}
	if status != "success" || requestID != "playback-0001" || providerRequestID != "el-req-1" || segmentRef != "part:3" {
		t.Fatalf("row = %q %q %q %q", status, requestID, providerRequestID, segmentRef)
	}
	if !gotReported.Valid || gotReported.Int64 != 120 || !gotEstimated.Valid || gotEstimated.Int64 != 118 {
		t.Fatalf("chars = %v / %v, want the reported and estimated counts kept apart", gotReported, gotEstimated)
	}
	if !gotUpstream.Valid || gotUpstream.Int64 != 200 {
		t.Fatalf("upstream status = %v, want 200", gotUpstream)
	}
	var monthly int
	if err := h.db.QueryRowContext(h.ctx,
		"SELECT COUNT(*) FROM ai_monthly_usage WHERE owner = ?", scenarioOwner).Scan(&monthly); err != nil || monthly != 0 {
		t.Fatalf("monthly quota rows = %d (%v), want none: tracking must not charge", monthly, err)
	}
	var errorRows int
	if err := h.db.QueryRowContext(h.ctx,
		"SELECT COUNT(*) FROM service_errors WHERE id = ?", id).Scan(&errorRows); err != nil || errorRows != 0 {
		t.Fatalf("service error rows = %d (%v), want none for a success", errorRows, err)
	}
}

// TestTrackFailureSharesOneEventID proves a failed attempt lands in both
// admin logs under the same id, so the event code a user quotes finds both.
func TestTrackFailureSharesOneEventID(t *testing.T) {
	h := newHarness(t)
	upstream := 404
	id, err := h.usage.Track(h.ctx, TrackEvent{
		Owner: scenarioOwner, Operation: "reading_tts", Kind: "tts",
		ServiceID: "reading-tts-elevenlabs", Model: "eleven_multilingual_v2",
		VideoID: "video-1", RequestID: "playback-0002", SegmentRef: "part:0",
		Status: StatusError, ErrorCode: "voice_unavailable",
		ErrorMessage:   "所選音色無法使用，可能已被移除或未分享給此帳號。",
		UpstreamStatus: &upstream, ErrorSource: "reading-tts",
	})
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	var source, message string
	if err := h.db.QueryRowContext(h.ctx,
		"SELECT source, message FROM service_errors WHERE id = ?", id).Scan(&source, &message); err != nil {
		t.Fatalf("read service error: %v", err)
	}
	if source != "reading-tts" || message != "所選音色無法使用，可能已被移除或未分享給此帳號。" {
		t.Fatalf("service error = %q %q", source, message)
	}
	// A local failure (no upstream call) is a distinct status and also
	// writes its error row.
	localID, err := h.usage.Track(h.ctx, TrackEvent{
		Owner: scenarioOwner, Operation: "reading_tts", Kind: "tts",
		ServiceID: "reading-tts-elevenlabs", Status: StatusLocalError,
		ErrorCode: "voice_id_invalid", ErrorMessage: "音色代碼格式不正確。",
		ErrorSource: "reading-tts",
	})
	if err != nil {
		t.Fatalf("track local: %v", err)
	}
	var status string
	var upstreamStatus sql.NullInt64
	if err := h.db.QueryRowContext(h.ctx,
		"SELECT status, upstream_status FROM ai_usage WHERE id = ?", localID).Scan(&status, &upstreamStatus); err != nil {
		t.Fatalf("read local row: %v", err)
	}
	if status != "local_error" || upstreamStatus.Valid {
		t.Fatalf("local row = %q %v, want local_error with no upstream status", status, upstreamStatus)
	}
}

// TestTrackGroupsRetriesUnderOneRequest proves each retry is its own
// attempt row while the logical action keeps one request id.
func TestTrackGroupsRetriesUnderOneRequest(t *testing.T) {
	h := newHarness(t)
	for _, status := range []string{StatusError, StatusError, StatusSuccess} {
		if _, err := h.usage.Track(h.ctx, TrackEvent{
			Owner: scenarioOwner, Operation: "transcribe", Kind: "transcription",
			ServiceID: "svc-1", VideoID: "video-1", JobID: "job-9",
			Status: status, SegmentRef: "clip:2",
		}); err != nil {
			t.Fatalf("track: %v", err)
		}
	}
	var rows int
	if err := h.db.QueryRowContext(h.ctx,
		"SELECT COUNT(*) FROM ai_usage WHERE request_id = 'job-9'").Scan(&rows); err != nil || rows != 3 {
		t.Fatalf("attempts under the job request = %d (%v), want 3", rows, err)
	}
}

// TestTrackRedactsSecretsInMessages is defence in depth: even if a caller
// hands Track a message containing a credential, the stored copy is
// redacted before it lands.
func TestTrackRedactsSecretsInMessages(t *testing.T) {
	h := newHarness(t)
	id, err := h.usage.Track(h.ctx, TrackEvent{
		Owner: scenarioOwner, Operation: "reading_tts", Kind: "tts",
		Status: StatusError, ErrorCode: "unknown",
		ErrorMessage: "failed with key sk-live-SECRETKEY and https://cdn.example/a.mp3?sig=SIGNED",
		ErrorSource:  "reading-tts",
	})
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	for _, table := range []string{"ai_usage", "service_errors"} {
		column := "error"
		if table == "service_errors" {
			column = "message"
		}
		var stored string
		if err := h.db.QueryRowContext(h.ctx,
			"SELECT "+column+" FROM "+table+" WHERE id = ?", id).Scan(&stored); err != nil {
			t.Fatalf("read %s: %v", table, err)
		}
		if strings.Contains(stored, "SECRETKEY") || strings.Contains(stored, "SIGNED") {
			t.Fatalf("%s stored an unredacted secret: %q", table, stored)
		}
	}
}

// TestCallSettlesAfterCallerCancellation proves the settle no longer
// depends on the request context: when the browser disconnects mid-answer
// (the context is cancelled inside the callback), the row still reaches its
// final state instead of stranding in "running".
func TestCallSettlesAfterCallerCancellation(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, nil)
	ctx, cancel := context.WithCancel(h.ctx)
	attribution := &Context{Owner: scenarioOwner, Operation: "ask"}
	provider := Provider{APIKey: "fixture-key", Model: scenarioModel}
	_, failure := h.usage.Call(ctx, attribution, provider, "chat", func() (any, error) {
		cancel() // the browser hangs up while the provider is answering
		return nil, errors.New("provider stopped")
	})
	if failure == nil {
		t.Fatal("call must surface the callback failure")
	}
	var status string
	var finished sql.NullString
	if err := h.db.QueryRowContext(h.ctx,
		"SELECT status, finished_at FROM ai_usage WHERE owner = ? ORDER BY created_at DESC LIMIT 1",
		scenarioOwner).Scan(&status, &finished); err != nil {
		t.Fatalf("read settled row: %v", err)
	}
	if status != "error" || !finished.Valid {
		t.Fatalf("row = %q finished %v, want a settled error row", status, finished)
	}
}
