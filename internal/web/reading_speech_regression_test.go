package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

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

func TestSavedReadingSpeechLegacyRetriesDefiniteRejectionAndCanSwitchVoice(t *testing.T) {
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
	f.request(http.MethodPost, path, payload, http.StatusOK)
	if f.provider.calls.Load() != 3 {
		t.Fatalf("legacy retry or voice change sent unexpected calls: %d", f.provider.calls.Load())
	}
}
