package web

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/readingvoice"
)

type readingSpeechStub struct {
	*readingvoice.Client
	requests []string
	voices   []string
	failure  error
}

func (s *readingSpeechStub) Providers(context.Context) []string { return []string{"openai"} }

func (s *readingSpeechStub) Voices(_ context.Context, provider string) (readingvoice.VoiceOptions, error) {
	if provider != "openai" && provider != "gemini" {
		return readingvoice.VoiceOptions{}, readingvoice.ErrUnavailable
	}
	return readingvoice.VoiceOptions{Voices: []readingvoice.Voice{{ID: "marin", Name: "Marin"}}}, nil
}

func (s *readingSpeechStub) ResolveSynthesis(_ string, voice string) (readingvoice.SynthesisSettings, error) {
	return readingvoice.SynthesisSettings{Model: "stub-model", Voice: voice, VoiceLabel: voice, OutputProfile: "stub"}, nil
}

func (s *readingSpeechStub) Synthesize(_ context.Context, provider, voice, text string) (*readingvoice.Result, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	if provider != "openai" && provider != "gemini" {
		return nil, readingvoice.ErrUnavailable
	}
	s.requests = append(s.requests, provider+":"+text)
	s.voices = append(s.voices, voice)
	return &readingvoice.Result{Audio: []byte("ID3-fixture"), Voice: voice, Model: "stub-model", UpstreamStatus: 200}, nil
}

func TestReadingSpeechUsesOnlyTheOwnersCurrentDocument(t *testing.T) {
	source := strings.Repeat("これは原文", 136)
	fixture := newTranslateJobFixture(t, []map[string]any{englishSource(1, 0, 1000, source)})
	voice := &readingSpeechStub{}
	fixture.server.readingSpeech = voice
	cookie := signedIn(t, fixture.server.sessions, fixture.owner)
	other := signedIn(t, fixture.server.sessions, adminTestViewer)
	path := "/api/videos/" + fixture.videoID + "/reading"
	resp := adminRequest(t, fixture.server, http.MethodGet, path, cookie, "", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("reading = %d %s", resp.Code, resp.Body)
	}
	reading := decodeJSON(t, resp)
	providers := reading["speech_providers"].([]any)
	if len(providers) != 1 || providers[0] != "openai" {
		t.Fatalf("unexpected providers: %v", providers)
	}
	if reading["speech_voice_choices"] != true {
		t.Fatalf("reading did not advertise the voice picker")
	}
	options := adminRequest(t, fixture.server, http.MethodGet, path+"/voices?provider=openai", cookie, "", nil)
	if options.Code != http.StatusOK || !strings.Contains(options.Body.String(), `"name":"Marin"`) {
		t.Fatalf("owner's voice options = %d %s", options.Code, options.Body)
	}
	options = adminRequest(t, fixture.server, http.MethodGet, path+"/voices?provider=openai", other, "", nil)
	if options.Code != http.StatusNotFound {
		t.Fatalf("other account's voice options = %d %s", options.Code, options.Body)
	}
	var revision string
	for _, document := range mapsOf(reading["documents"].([]any)) {
		if document["kind"] == "transcript_original" {
			revision = textOf(document["speech_revision"])
		}
		if document["kind"] == "transcript_zh" && document["speech_revision"] != nil {
			t.Fatalf("placeholder-only translation should remain readable without speech: %v", document)
		}
	}
	if len(revision) != 64 {
		t.Fatalf("missing transcript revision: %q", revision)
	}
	for _, tc := range []struct {
		name, provider, revision, contentType string
		cookie                                *http.Cookie
		part                                  int
		status                                int
	}{
		{"unauthenticated", "openai", revision, "application/json", nil, 0, http.StatusUnauthorized},
		{"other account", "openai", revision, "application/json", other, 0, http.StatusNotFound},
		{"cross origin form type", "openai", revision, "text/plain", cookie, 0, http.StatusUnsupportedMediaType},
		{"stale", "openai", strings.Repeat("0", 64), "application/json", cookie, 0, http.StatusConflict},
		{"unconfigured", "elevenlabs", revision, "application/json", cookie, 0, http.StatusServiceUnavailable},
		{"missing part", "openai", revision, "application/json", cookie, 2, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			post := adminRequest(t, fixture.server, http.MethodPost, path+"/speech", tc.cookie, tc.contentType,
				map[string]any{"kind": "transcript_original", "provider": tc.provider, "revision": tc.revision, "part": tc.part})
			if post.Code != tc.status || len(voice.requests) != 0 {
				t.Fatalf("status %d, want %d, provider calls %d: %s",
					post.Code, tc.status, len(voice.requests), post.Body)
			}
		})
	}
	for part := range 2 {
		body := map[string]any{"kind": "transcript_original", "provider": "openai", "revision": revision, "part": part,
			"text": "this client-supplied text must not reach the provider"}
		if part == 1 {
			body["voice"] = "marin"
		}
		post := adminRequest(t, fixture.server, http.MethodPost, path+"/speech", cookie, "application/json", body)
		if post.Code != http.StatusOK || post.Body.String() != "ID3-fixture" ||
			post.Header().Get("Content-Type") != "audio/mpeg" ||
			post.Header().Get("Cache-Control") != "private, no-store" || post.Header().Get("X-Reading-Speech-Parts") != "2" {
			t.Fatalf("part %d: %d %s %s", part, post.Code, post.Header(), post.Body)
		}
	}
	if len(voice.requests) != 2 ||
		strings.TrimPrefix(voice.requests[0], "openai:")+strings.TrimPrefix(voice.requests[1], "openai:") != source {
		t.Fatalf("synthesized %d parts with the wrong text", len(voice.requests))
	}
	if strings.Join(voice.voices, ",") != ",marin" {
		t.Fatalf("speech did not preserve the default or explicit voice: %v", voice.voices)
	}
}

func TestReadingSpeechAcceptsGeminiProvider(t *testing.T) {
	source := strings.Repeat("これは原文", 136)
	fixture := newTranslateJobFixture(t, []map[string]any{englishSource(1, 0, 1000, source)})
	voice := &readingSpeechStub{}
	fixture.server.readingSpeech = voice
	cookie := signedIn(t, fixture.server.sessions, fixture.owner)
	path := "/api/videos/" + fixture.videoID + "/reading"
	resp := adminRequest(t, fixture.server, http.MethodGet, path, cookie, "", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("reading = %d %s", resp.Code, resp.Body)
	}
	var revision string
	for _, document := range mapsOf(decodeJSON(t, resp)["documents"].([]any)) {
		if document["kind"] == "transcript_original" {
			revision = textOf(document["speech_revision"])
		}
	}
	if len(revision) != 64 {
		t.Fatalf("missing transcript revision: %q", revision)
	}
	options := adminRequest(t, fixture.server, http.MethodGet, path+"/voices?provider=gemini", cookie, "", nil)
	if options.Code != http.StatusOK || !strings.Contains(options.Body.String(), `"name":"Marin"`) {
		t.Fatalf("gemini voice options = %d %s", options.Code, options.Body)
	}
	options = adminRequest(t, fixture.server, http.MethodGet, path+"/voices?provider=bogus", cookie, "", nil)
	if options.Code != http.StatusBadRequest {
		t.Fatalf("unknown provider voice options = %d %s", options.Code, options.Body)
	}
	post := adminRequest(t, fixture.server, http.MethodPost, path+"/speech", cookie, "application/json",
		map[string]any{"kind": "transcript_original", "provider": "gemini", "revision": revision, "part": 0})
	if post.Code != http.StatusOK || post.Body.String() != "ID3-fixture" ||
		post.Header().Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("gemini speech = %d %s", post.Code, post.Body)
	}
	post = adminRequest(t, fixture.server, http.MethodPost, path+"/speech", cookie, "application/json",
		map[string]any{"kind": "transcript_original", "provider": "bogus", "revision": revision, "part": 0})
	if post.Code != http.StatusBadRequest || len(voice.requests) != 1 {
		t.Fatalf("unknown provider speech = %d, provider calls %d", post.Code, len(voice.requests))
	}
	if len(voice.requests) != 1 || !strings.HasPrefix(voice.requests[0], "gemini:") {
		t.Fatalf("synthesized requests = %v", voice.requests)
	}
}
