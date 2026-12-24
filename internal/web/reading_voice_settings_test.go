package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/store"
)

const (
	readingVoicePresetsPath = "/api/user/reading-voice-presets"
	readingVoiceDefaultPath = "/api/user/reading-voice-default"
	readingVoicePreviewPath = "/api/user/reading-voice-preview"
)

type readingProviderTransport func(*http.Request) (*http.Response, error)

func (f readingProviderTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestElevenLabsAccountVoicesAndPreview(t *testing.T) {
	fixture := newTranslateJobFixture(t, plainSegments("これは動画の字幕です。"))
	server := fixture.server
	wireUsageTracking(fixture)
	owner := signedIn(t, server.sessions, fixture.owner)
	anotherBrowser := signedIn(t, server.sessions, fixture.owner)
	other := signedIn(t, server.sessions, adminTestViewer)
	configure := func(defaultID, key string) {
		options := map[string]string{
			"VIDORA_ELEVENLABS_TTS_API_KEY": key, "VIDORA_ELEVENLABS_TTS_VOICE_ID": defaultID,
		}
		server.readingSpeech = readingvoice.New(func(name string) string { return options[name] }, nil)
	}
	configure("SiteVoice", "fixture-key")

	// The actual speech client uses the fake transport. Every method and path
	// except an expected synthesis POST fails the test immediately.
	var wantVoice, wantText string
	var calls, upstreamStatus int
	var upstreamBody string
	originalTransport := http.DefaultTransport
	http.DefaultTransport = readingProviderTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if wantVoice == "" || r.Method != http.MethodPost || r.URL.Host != "api.elevenlabs.io" ||
			r.URL.Path != "/v1/text-to-speech/"+wantVoice || r.Header.Get("xi-api-key") != "fixture-key" {
			t.Fatalf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["text"] != wantText {
			t.Fatalf("TTS payload = %v (%v), want text %q", body, err, wantText)
		}
		if upstreamStatus != 0 {
			return &http.Response{StatusCode: upstreamStatus, Body: io.NopCloser(strings.NewReader(upstreamBody))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ID3-fixture")),
			Header: http.Header{"Character-Cost": {"12"}, "Request-Id": {"test-request-1"}}}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = originalTransport })

	request := func(method, route string, cookie *http.Cookie, payload any, code int) *httptest.ResponseRecorder {
		t.Helper()
		rec := adminRequest(t, server, method, route, cookie, "application/json", payload)
		if rec.Code != code {
			t.Fatalf("%s %s = %d %s, want %d", method, route, rec.Code, rec.Body.String(), code)
		}
		return rec
	}
	preset := func(id, label string) map[string]string { return map[string]string{"voice_id": id, "label": label} }
	choice := func(id string) map[string]string { return map[string]string{"voice_id": id} }

	request("GET", readingVoicePresetsPath, nil, nil, http.StatusUnauthorized)
	request("POST", readingVoicePreviewPath, nil, choice("CaseVoice"), http.StatusUnauthorized)
	request("POST", readingVoicePresetsPath, owner, preset("a/b", "無效"), http.StatusBadRequest)
	request("POST", readingVoicePresetsPath, owner, preset("CaseVoice", strings.Repeat("很", 81)), http.StatusBadRequest)
	request("POST", readingVoicePresetsPath, owner, map[string]string{
		"voice_id": "CaseVoice", "label": "自己的音色", "owner": adminTestViewer,
	}, http.StatusBadRequest)
	request("POST", readingVoicePresetsPath, owner, preset(" CaseVoice ", " 私人音色 "), http.StatusOK)
	request("POST", readingVoicePresetsPath, owner, preset("casevoice", "小寫音色"), http.StatusOK)
	request("POST", readingVoicePresetsPath, owner, preset("CaseVoice", "重複"), http.StatusConflict)
	if got := decodeJSON(t, request("GET", readingVoicePresetsPath, other, nil, http.StatusOK)); len(got["presets"].([]any)) != 0 {
		t.Fatalf("another account can see a preset: %v", got)
	}
	request("PUT", readingVoicePresetsPath+"/CaseVoice", other, preset("ChangedVoice", "他人的音色"), http.StatusNotFound)
	request("DELETE", readingVoicePresetsPath+"/CaseVoice", other, nil, http.StatusNotFound)
	request("PUT", readingVoiceDefaultPath, other, choice("CaseVoice"), http.StatusNotFound)
	request("POST", readingVoicePreviewPath, other, choice("CaseVoice"), http.StatusNotFound)
	request("POST", readingVoicePresetsPath, other, preset("CaseVoice", "另一個帳號的音色"), http.StatusOK)

	request("PUT", readingVoiceDefaultPath, owner, choice("CaseVoice"), http.StatusOK)
	request("PUT", readingVoicePresetsPath+"/CaseVoice", owner, preset("EditedVoice", "改名後"), http.StatusOK)
	rec := request("GET", readingVoicePresetsPath, anotherBrowser, nil, http.StatusOK)
	var prefs store.ReadingVoicePreferences
	if err := json.Unmarshal(rec.Body.Bytes(), &prefs); err != nil || len(prefs.Presets) != 2 || prefs.DefaultVoiceID != "EditedVoice" {
		t.Fatalf("presets in a new session = %+v (%v)", prefs, err)
	}

	path := "/api/videos/" + fixture.videoID + "/reading"
	assertVoiceOptions := func(defaultID, firstName string, size int) {
		t.Helper()
		rec := request("GET", path+"/voices?provider=elevenlabs", anotherBrowser, nil, http.StatusOK)
		// This is the two-field shape decoded by installed iOS versions.
		var legacy struct {
			Voices []readingvoice.Voice `json:"voices"`
			Notice *string              `json:"notice"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &legacy); err != nil || len(legacy.Voices) != size || legacy.Voices[0].Name != firstName {
			t.Fatalf("legacy voice options = %+v (%v)", legacy, err)
		}
		if got := decodeJSON(t, rec)["default_voice_id"]; got != defaultID {
			t.Fatalf("default voice = %q, want %q", got, defaultID)
		}
		if !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("account voice options can be cached: %v", rec.Header())
		}
	}
	assertVoiceOptions("EditedVoice", "改名後", 3)
	if calls != 0 {
		t.Fatalf("settings and voice list reached ElevenLabs %d times", calls)
	}

	wantVoice, wantText = "EditedVoice", readingVoicePreviewText
	preview := request("POST", readingVoicePreviewPath, owner, choice("EditedVoice"), http.StatusOK)
	wantVoice = ""
	if calls != 1 || preview.Body.String() != "ID3-fixture" || preview.Header().Get("Content-Type") != "audio/mpeg" ||
		preview.Header().Get("X-Reading-Speech-Parts") != "" || !strings.HasPrefix(preview.Header().Get("X-Reading-Event-Id"), "EVT-") {
		t.Fatalf("preview = %s (%v), %d upstream calls", preview.Body, preview.Header(), calls)
	}
	var operation, videoID, recordedOwner string
	var reportedChars int64
	if err := server.db.QueryRowContext(t.Context(),
		"SELECT operation, video_id, owner, reported_chars FROM ai_usage WHERE status = 'success'").
		Scan(&operation, &videoID, &recordedOwner, &reportedChars); err != nil ||
		operation != "reading_tts_preview" || videoID != "" || recordedOwner != fixture.owner || reportedChars != 12 {
		t.Fatalf("preview usage = %s %s %s %d (%v)", operation, videoID, recordedOwner, reportedChars, err)
	}

	revision := readingRevision(t, fixture, owner)
	speech := map[string]any{"kind": "transcript_original", "provider": "elevenlabs", "revision": revision, "part": 0}
	wantText = "これは動画の字幕です。"
	wantVoice = "EditedVoice"
	firstPart := request("POST", path+"/speech", owner, speech, http.StatusOK)
	if firstPart.Header().Get("X-Reading-Voice-Id") != "EditedVoice" {
		t.Fatalf("first speech response lacks the resolved voice: %v", firstPart.Header())
	}
	speech["voice"] = " casevoice "
	wantVoice = "casevoice"
	request("POST", path+"/speech", owner, speech, http.StatusOK)
	wantVoice = ""
	speech["voice"] = "a/b"
	bad := request("POST", path+"/speech", owner, speech, http.StatusBadRequest)
	if got := decodeJSON(t, bad)["error_code"]; got != readingvoice.CodeVoiceIDInvalid {
		t.Fatalf("invalid choice = %s", bad.Body)
	}
	delete(speech, "voice")
	request("DELETE", readingVoicePresetsPath+"/EditedVoice", owner, nil, http.StatusOK)
	assertVoiceOptions("SiteVoice", "小寫音色", 2)
	wantVoice = "SiteVoice"
	request("POST", path+"/speech", owner, speech, http.StatusOK)
	wantVoice = ""

	for _, invalidDefault := range []string{"", "invalid/default"} {
		configure(invalidDefault, "fixture-key")
		noDefault := request("POST", path+"/speech", owner, speech, http.StatusBadRequest)
		if got := decodeJSON(t, noDefault)["error_code"]; got != readingvoice.CodeVoiceRequired {
			t.Fatalf("missing default = %s", noDefault.Body)
		}
	}
	request("PUT", readingVoiceDefaultPath, owner, choice("casevoice"), http.StatusOK)
	wantVoice = "casevoice"
	request("POST", path+"/speech", owner, speech, http.StatusOK)
	wantVoice = ""
	configure("", "")
	assertVoiceOptions("casevoice", "小寫音色", 1)
	if calls != 5 {
		t.Fatalf("got %d upstream calls, want five explicit preview/generate requests", calls)
	}
	configure("", "fixture-key")
	wantVoice, wantText = "casevoice", readingVoicePreviewText
	for _, failure := range []struct {
		upstream, status int
		code, wantCode   string
	}{
		{404, 400, "resource_not_found", readingvoice.CodeUnknown},
		{403, 502, "model_access_denied", readingvoice.CodeModelParameter},
		{404, 502, "workspace_not_found", readingvoice.CodeAuthPermission},
	} {
		upstreamStatus = failure.upstream
		upstreamBody = `{"detail":{"code":"` + failure.code + `","message":"private provider data"}}`
		rec := request("POST", readingVoicePreviewPath, owner, choice("casevoice"), failure.status)
		body := decodeJSON(t, rec)
		event, _ := body["event_id"].(string)
		if body["error_code"] != failure.wantCode || !strings.HasPrefix(event, "EVT-") ||
			strings.Contains(rec.Body.String(), "private provider data") {
			t.Fatalf("error response for %s = %s", failure.code, rec.Body)
		}
		if failure.status >= 500 {
			recordID := textOf(body["error_id"])
			var source string
			err := server.db.QueryRowContext(t.Context(), "SELECT source FROM service_errors WHERE id = ?", recordID).Scan(&source)
			if err != nil || source != "reading-tts" || admin.EventCode(recordID) != event {
				t.Fatalf("error_id for %s = %q (%v), event %q", failure.code, recordID, err, event)
			}
		}
	}
	server.usage = nil
	upstreamStatus, upstreamBody = 404, `{"detail":{"code":"resource_not_found"}}`
	untracked := request("POST", readingVoicePreviewPath, owner, choice("casevoice"), http.StatusBadRequest)
	if body := decodeJSON(t, untracked); !strings.HasPrefix(textOf(body["event_id"]), "EVT-") ||
		body["error_code"] != readingvoice.CodeUnknown {
		t.Fatalf("untracked failure lacks its diagnostic identifier: %s", untracked.Body)
	}

	rec = request("GET", readingVoicePresetsPath, other, nil, http.StatusOK)
	var otherPrefs store.ReadingVoicePreferences
	if err := json.Unmarshal(rec.Body.Bytes(), &otherPrefs); err != nil ||
		otherPrefs.DefaultVoiceID != "" || len(otherPrefs.Presets) != 1 ||
		otherPrefs.Presets[0].Label != "另一個帳號的音色" {
		t.Fatalf("other account changed: %+v (%v)", otherPrefs, err)
	}
}
