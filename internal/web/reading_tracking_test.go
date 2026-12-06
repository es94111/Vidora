package web

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/usage"
)

// wireUsageTracking gives the fixture server the real usage service, the
// way production wires it, so the reading endpoints record attempts.
func wireUsageTracking(fixture *translateJobFixture) {
	fixture.server.usage = usage.New(fixture.server.db, share.New(fixture.server.store), nil)
}

func readingRevision(t *testing.T, fixture *translateJobFixture, cookie *http.Cookie) string {
	t.Helper()
	resp := adminRequest(t, fixture.server, http.MethodGet, "/api/videos/"+fixture.videoID+"/reading", cookie, "", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("reading = %d %s", resp.Code, resp.Body)
	}
	for _, document := range mapsOf(decodeJSON(t, resp)["documents"].([]any)) {
		if document["kind"] == "transcript_original" {
			if revision := textOf(document["speech_revision"]); len(revision) == 64 {
				return revision
			}
		}
	}
	t.Fatal("missing transcript revision")
	return ""
}

// TestReadingSpeechTracking proves the TTS chain lands in the admin usage
// log without charging the question quota: a success is one tracked row
// with its event code on the response, and a classified failure is one
// error row plus a service-error row sharing the same id, findable by the
// event code the listener was shown.
func TestReadingSpeechTracking(t *testing.T) {
	source := strings.Repeat("這是原文", 170)
	fixture := newTranslateJobFixture(t, []map[string]any{englishSource(1, 0, 1000, source)})
	wireUsageTracking(fixture)
	voice := &readingSpeechStub{}
	fixture.server.readingSpeech = voice
	cookie := signedIn(t, fixture.server.sessions, fixture.owner)
	path := "/api/videos/" + fixture.videoID + "/reading"
	revision := readingRevision(t, fixture, cookie)
	ctx := context.Background()
	db := fixture.server.db

	post := adminRequest(t, fixture.server, http.MethodPost, path+"/speech", cookie, "application/json",
		map[string]any{"kind": "transcript_original", "provider": "openai", "revision": revision, "part": 0,
			"request_id": "playback-test-1"})
	if post.Code != http.StatusOK {
		t.Fatalf("speech = %d %s", post.Code, post.Body)
	}
	eventCode := post.Header().Get("X-Reading-Event-Id")
	if !strings.HasPrefix(eventCode, "EVT-") {
		t.Fatalf("success response event header = %q", eventCode)
	}
	var rowID, status, requestID, segmentRef string
	var estimated sql.NullInt64
	if err := db.QueryRowContext(ctx,
		"SELECT id, status, request_id, segment_ref, estimated_chars FROM ai_usage WHERE kind = 'tts'").
		Scan(&rowID, &status, &requestID, &segmentRef, &estimated); err != nil {
		t.Fatalf("read tracked row: %v", err)
	}
	if status != "success" || requestID != "playback-test-1" || segmentRef != "part:0" {
		t.Fatalf("row = %q %q %q", status, requestID, segmentRef)
	}
	if admin.EventCode(rowID) != eventCode {
		t.Fatalf("event code %q does not match row %q", eventCode, rowID)
	}
	partText := readingvoice.Parts(source, true)[0]
	if !estimated.Valid || estimated.Int64 != int64(utf8.RuneCountInString(partText)) {
		t.Fatalf("estimated chars = %v, want the part rune count", estimated)
	}
	var monthly int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ai_monthly_usage").Scan(&monthly); err != nil || monthly != 0 {
		t.Fatalf("monthly quota rows = %d (%v): TTS must not charge the question quota", monthly, err)
	}

	// A classified provider failure: the response carries the event code,
	// and both admin logs hold the failure under that same id.
	upstream := 404
	voice.failure = &readingvoice.Failure{
		Code: readingvoice.CodeVoiceUnavailable, Message: "所選音色無法使用，可能已被移除或未分享給此帳號。",
		NextStep: "請改選其他音色。", HTTPStatus: upstream, ProviderRequestID: "el-req-9",
		Model: "eleven_multilingual_v2", Err: readingvoice.ErrVoice,
	}
	post = adminRequest(t, fixture.server, http.MethodPost, path+"/speech", cookie, "application/json",
		map[string]any{"kind": "transcript_original", "provider": "elevenlabs", "revision": revision, "part": 1,
			"request_id": "playback-test-1", "voice": "Voice123"})
	if post.Code != http.StatusBadRequest {
		t.Fatalf("failed speech = %d %s", post.Code, post.Body)
	}
	body := decodeJSON(t, post)
	failureCode, _ := body["event_id"].(string)
	if !strings.HasPrefix(failureCode, "EVT-") || body["error_code"] != "voice_unavailable" {
		t.Fatalf("failure body = %v", body)
	}
	var failureID, failureStatus, errorCode string
	var gotUpstream sql.NullInt64
	if err := db.QueryRowContext(ctx,
		"SELECT id, status, error_code, upstream_status FROM ai_usage WHERE kind = 'tts' AND status = 'error'").
		Scan(&failureID, &failureStatus, &errorCode, &gotUpstream); err != nil {
		t.Fatalf("read failure row: %v", err)
	}
	if admin.EventCode(failureID) != failureCode || errorCode != "voice_unavailable" ||
		!gotUpstream.Valid || gotUpstream.Int64 != 404 {
		t.Fatalf("failure row = %q %q %v", failureID, errorCode, gotUpstream)
	}
	var errorSource string
	if err := db.QueryRowContext(ctx,
		"SELECT source FROM service_errors WHERE id = ?", failureID).Scan(&errorSource); err != nil || errorSource != "reading-tts" {
		t.Fatalf("service error = %q (%v), want the same id under reading-tts", errorSource, err)
	}
	// The retry of the same action reuses the request id: two attempts,
	// one logical request, no duplicate logical charge anywhere.
	var attempts int
	if err := db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM ai_usage WHERE request_id = 'playback-test-1'").Scan(&attempts); err != nil || attempts != 2 {
		t.Fatalf("attempts = %d (%v), want 2", attempts, err)
	}
}

// TestReadingClientEvents covers the browser-event endpoint: login and
// video ownership are enforced (another account cannot forge an event),
// the kind allowlist is closed, repeats of one event key deduplicate, and
// the recorded owner always comes from the session.
func TestReadingClientEvents(t *testing.T) {
	fixture := newTranslateJobFixture(t, []map[string]any{englishSource(1, 0, 1000, strings.Repeat("這是原文", 40))})
	cookie := signedIn(t, fixture.server.sessions, fixture.owner)
	other := signedIn(t, fixture.server.sessions, adminTestViewer)
	path := "/api/videos/" + fixture.videoID + "/reading/client-events"
	ctx := context.Background()
	db := fixture.server.db

	payload := map[string]any{"kind": "network_error", "event_key": "evt-key-1234",
		"request_id": "playback-test-1", "provider": "openai", "owner": "victim@example.test"}
	resp := adminRequest(t, fixture.server, http.MethodPost, path, nil, "application/json", payload)
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated = %d %s", resp.Code, resp.Body)
	}
	resp = adminRequest(t, fixture.server, http.MethodPost, path, other, "application/json", payload)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("other account = %d %s", resp.Code, resp.Body)
	}
	resp = adminRequest(t, fixture.server, http.MethodPost, path, cookie, "application/json",
		map[string]any{"kind": "user_paused", "event_key": "evt-key-1234"})
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("unlisted kind = %d %s", resp.Code, resp.Body)
	}
	resp = adminRequest(t, fixture.server, http.MethodPost, path, cookie, "application/json",
		map[string]any{"kind": "network_error", "event_key": "bad key!"})
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("bad event key = %d %s", resp.Code, resp.Body)
	}
	resp = adminRequest(t, fixture.server, http.MethodPost, path, cookie, "application/json", payload)
	if resp.Code != http.StatusCreated {
		t.Fatalf("report = %d %s", resp.Code, resp.Body)
	}
	eventCode, _ := decodeJSON(t, resp)["event_id"].(string)
	if !strings.HasPrefix(eventCode, "EVT-") {
		t.Fatalf("event code = %q", eventCode)
	}
	var owner, source string
	if err := db.QueryRowContext(ctx,
		"SELECT owner, source FROM service_errors WHERE source = 'reading-client'").Scan(&owner, &source); err != nil {
		t.Fatalf("read client event: %v", err)
	}
	if owner != fixture.owner {
		t.Fatalf("recorded owner = %q, want the session owner %q (the body's owner must be ignored)", owner, fixture.owner)
	}
	// The same event key reported again (the client's retry) returns the
	// same event code and adds no row.
	resp = adminRequest(t, fixture.server, http.MethodPost, path, cookie, "application/json", payload)
	again := decodeJSON(t, resp)
	if resp.Code != http.StatusOK || again["event_id"] != eventCode || again["deduplicated"] != true {
		t.Fatalf("repeat = %d %v", resp.Code, again)
	}
	var rows int
	if err := db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM service_errors WHERE source = 'reading-client'").Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("client event rows = %d (%v), want 1", rows, err)
	}
}
