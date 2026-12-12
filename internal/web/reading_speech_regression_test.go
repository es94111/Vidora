package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/store"
)

func TestSavedReadingSpeechRechecksTextVoiceAndModel(t *testing.T) {
	f := makeSavedSpeechFixture(t, savedLocalStorage(t))
	id := f.complete()
	lookup := f.base + "?kind=transcript_original&provider=openai"
	if reply := decodeJSON(t, f.request(http.MethodGet, lookup+"&voice=different", nil, 200)); reply["status"] != "needs_update" {
		t.Fatalf("incorrect voice cache lookup: %v", reply)
	}
	f.provider.model = "updated-model"
	if reply := f.lookup(); reply["status"] != "needs_update" {
		t.Fatalf("incorrect model cache lookup: %v", reply)
	}
	if _, err := f.server.store.ReplaceSegments(context.Background(), f.videoID,
		[]map[string]any{englishSource(1, 0, 1000, strings.Repeat("b", 1900))}, &f.owner, nil); err != nil {
		t.Fatal(err)
	}
	f.request(http.MethodPost, f.base, map[string]any{"kind": "transcript_original", "provider": "openai",
		"revision": f.revision, "request_id": "outdated-reading-request", "mode": "reuse"}, 409)
	f.request(http.MethodGet, f.base+"/"+id+"/parts/0", nil, 200)
	if f.provider.calls.Load() != int32(f.version(id).Total) {
		t.Fatal("lookup or previous-version playback called the provider")
	}
}

func TestSavedReadingSpeechExpiredLeaseWithoutReceiptNeedsConsent(t *testing.T) {
	f := makeSavedSpeechFixture(t, savedLocalStorage(t))
	id := textOf(f.start("worker-crashed", "reuse", "", false, 202)["id"])
	ctx := context.Background()
	work, err := f.server.store.ClaimReadingSpeechPart(ctx, id, 0)
	if err != nil || work == nil {
		t.Fatalf("claim: %v, %v", work, err)
	}
	if err := f.server.store.MarkReadingSpeechDispatched(ctx, work); err != nil {
		t.Fatal(err)
	}
	f.server.store.SetClock(func() time.Time { return time.Now().Add(store.ReadingSpeechPartLease + time.Second) })
	f.server.tickReadingSpeech(ctx)
	f.server.tickReadingSpeech(ctx)
	updated := f.version(id)
	if updated.Problem != readingvoice.CodeTimeout || !updated.NeedsNewAttempt || f.provider.calls.Load() != 0 {
		t.Fatalf("past attempt was repeated without consent: %+v", updated)
	}
	f.request(http.MethodPost, f.base+"/"+id+"/retry", map[string]any{
		"request_id": "retry-unknown-outcome", "confirmed": false,
	}, 409)
	if calls, chars := f.costs(); calls != 1 || chars != 0 {
		t.Fatalf("uncertain cost report: calls=%d chars=%d", calls, chars)
	}
}

func TestSavedReadingSpeechLegacyRetriesDefiniteRejectionButRequiresConfirmationToReplace(t *testing.T) {
	f := makeSavedSpeechFixture(t, savedLocalStorage(t))
	f.provider.onCall = func(count int32) error {
		if count == 1 {
			failure := readingvoice.SavedFailure(readingvoice.CodeRateLimited)
			failure.HTTPStatus = http.StatusTooManyRequests
			return failure
		}
		return nil
	}
	path := strings.TrimSuffix(f.base, "/generations")
	payload := map[string]any{"kind": "transcript_original", "provider": "openai", "revision": f.revision,
		"part": 0, "request_id": "legacy-action"}
	f.request(http.MethodPost, path, payload, http.StatusTooManyRequests)
	f.request(http.MethodPost, path, payload, http.StatusOK)
	payload["voice"], payload["request_id"] = "other-voice", "legacy-new-voice"
	f.request(http.MethodPost, path, payload, http.StatusConflict)
	if f.provider.calls.Load() != 2 {
		t.Fatalf("legacy retry or voice change sent unexpected calls: %d", f.provider.calls.Load())
	}
}

func TestSavedReadingSpeechRequiresConfirmationAndPinsLegacyPlayback(t *testing.T) {
	f := makeSavedSpeechFixture(t, savedLocalStorage(t))
	old := f.complete()
	legacy := strings.TrimSuffix(f.base, "/generations")
	payload := map[string]any{"kind": "transcript_original", "provider": "openai", "revision": f.revision, "part": 0}
	f.request(http.MethodPost, legacy, payload, 200)
	payload["request_id"] = "explicit-playback"
	f.request(http.MethodPost, legacy, payload, 200)

	f.request(http.MethodPost, f.base, map[string]any{"kind": "transcript_original", "provider": "openai",
		"voice": "different", "revision": f.revision, "mode": "reuse", "request_id": "missing-paid-consent"}, 409)
	if int(f.provider.calls.Load()) != f.version(old).Total {
		t.Fatal("reuse created a replacement without consent")
	}
	newID := textOf(f.start("replace-during-old-playback", "regenerate", old, true, 202)["id"])
	for range f.version(newID).Total {
		f.server.tickReadingSpeech(context.Background())
	}
	payload["part"] = 1
	f.request(http.MethodPost, legacy, payload, 409)
	delete(payload, "request_id")
	f.request(http.MethodPost, legacy, payload, 409)
	payload["part"] = 0
	f.request(http.MethodPost, legacy, payload, 200)
	f.server.store.SetClock(func() time.Time { return time.Now().Add(25 * time.Hour) })
	f.server.cleanReadingSpeech(context.Background())
	payload["part"], payload["request_id"] = 1, "explicit-playback"
	f.request(http.MethodPost, legacy, payload, 409)
}

func TestSavedReadingSpeechKeepsLegacyErrorAndEventOnRepeat(t *testing.T) {
	f := makeSavedSpeechFixture(t, savedLocalStorage(t))
	f.provider.onCall = func(_ int32) error {
		failure := readingvoice.SavedFailure(readingvoice.CodeUnknown)
		failure.HTTPStatus = http.StatusBadRequest
		return failure
	}
	path := strings.TrimSuffix(f.base, "/generations")
	payload := map[string]any{"kind": "transcript_original", "provider": "elevenlabs", "revision": f.revision,
		"part": 0, "request_id": "repeat-elevenlabs"}
	first := decodeJSON(t, f.request(http.MethodPost, path, payload, 400))
	repeat := decodeJSON(t, f.request(http.MethodPost, path, payload, 400))
	if first["event_id"] == "" || first["event_id"] != repeat["event_id"] || f.provider.calls.Load() != 1 {
		t.Fatalf("first and repeated failures: %v and %v", first, repeat)
	}
}

func TestSavedReadingSpeechRejectsUnplayableReplacementAndReconcilesCost(t *testing.T) {
	f := makeSavedSpeechFixture(t, savedLocalStorage(t))
	old := f.complete()
	callsBefore, costBefore := f.costs()
	id := textOf(f.start("replace-with-invalid-audio", "regenerate", old, true, 202)["id"])
	f.provider.audio = []byte("ID3-truncated")
	ctx := context.Background()
	statement := `CREATE TRIGGER vidora_test_failed_metering BEFORE INSERT ON ai_usage
		BEGIN SELECT RAISE(ABORT, 'simulated metering failure'); END`
	remove := "DROP TRIGGER vidora_test_failed_metering"
	if db.IsPostgres(f.server.db) {
		if _, err := f.server.db.ExecContext(ctx, `CREATE FUNCTION vidora_test_reading_metering() RETURNS trigger
			LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'simulated metering failure'; END; $$`); err != nil {
			t.Fatal(err)
		}
		statement = "CREATE TRIGGER vidora_test_failed_metering BEFORE INSERT ON ai_usage FOR EACH ROW EXECUTE FUNCTION vidora_test_reading_metering()"
		remove += " ON ai_usage"
	}
	if _, err := f.server.db.ExecContext(ctx, statement); err != nil {
		t.Fatal(err)
	}
	f.server.tickReadingSpeech(ctx)
	version := f.version(id)
	if version.Ready != 0 || version.Problem != readingvoice.CodeInvalidAudio {
		t.Fatalf("unplayable replacement was accepted: %+v", version)
	}
	f.request(http.MethodGet, f.base+"/"+old+"/parts/0", nil, 200)
	if count, _ := f.costs(); count != callsBefore {
		t.Fatalf("unexpected amount before recovery: %d", count)
	}
	if _, _, err := f.server.store.DeleteVideo(ctx, f.videoID, &f.owner); err != nil {
		t.Fatal(err)
	}
	f.server.store.SetClock(func() time.Time { return time.Now().Add(25 * time.Hour) })
	f.server.cleanReadingSpeech(ctx)
	if _, err := f.server.db.ExecContext(ctx, remove); err != nil {
		t.Fatal(err)
	}
	f.server.store.SetClock(func() time.Time { return time.Now().Add(25*time.Hour + 2*time.Minute) })
	f.server.reconcileReadingReceipts(ctx)
	f.server.reconcileReadingReceipts(ctx)
	if count, cost := f.costs(); count != callsBefore+1 || cost != costBefore+44 {
		t.Fatalf("reconciled usage = %d calls, %d chars", count, cost)
	}
}
