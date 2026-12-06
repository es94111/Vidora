package readingvoice

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCloudSpeechProviderRequests(t *testing.T) {
	env := map[string]string{
		"VIDORA_OPENAI_TTS_API_KEY":      "openai-fixture",
		"VIDORA_OPENAI_TTS_VOICE":        "cedar",
		"VIDORA_ELEVENLABS_TTS_API_KEY":  "eleven-fixture",
		"VIDORA_ELEVENLABS_TTS_VOICE_ID": "TestVoice22",
	}
	ctx := context.Background()
	client := New(func(name string) string { return env[name] }, nil)
	if got := client.Providers(ctx); !reflect.DeepEqual(got, []string{OpenAI, ElevenLabs}) {
		t.Fatalf("providers = %v", got)
	}
	for _, tc := range []struct {
		name, url, header, key string
		body                   map[string]string
	}{
		{OpenAI, "https://api.openai.com/v1/audio/speech", "Authorization", "Bearer openai-fixture",
			map[string]string{"input": "你好！", "model": "gpt-4o-mini-tts", "voice": "cedar", "response_format": "mp3"}},
		{ElevenLabs, "https://api.elevenlabs.io/v1/text-to-speech/TestVoice22?output_format=mp3_44100_128",
			"xi-api-key", "eleven-fixture", map[string]string{"text": "你好！", "model_id": "eleven_multilingual_v2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodPost || r.URL.String() != tc.url || r.Header.Get(tc.header) != tc.key {
					t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
				}
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !reflect.DeepEqual(body, tc.body) {
					t.Fatalf("unexpected request body: %v, %v", body, err)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ID3-audio"))}, nil
			})
			result, err := client.Synthesize(ctx, tc.name, "", "你好！")
			if err != nil || string(result.Audio) != "ID3-audio" {
				t.Fatalf("unexpected audio: %v, %v", result, err)
			}
		})
	}
}

func TestCloudSpeechRejectsRedirectsAndProviderErrors(t *testing.T) {
	env := map[string]string{"VIDORA_OPENAI_TTS_API_KEY": "fixture", "VIDORA_ELEVENLABS_TTS_API_KEY": "fixture",
		"VIDORA_ELEVENLABS_TTS_VOICE_ID": "../../bad"}
	client := New(func(name string) string { return env[name] }, nil)
	if got := client.Providers(context.Background()); !reflect.DeepEqual(got, []string{OpenAI}) {
		t.Fatalf("providers = %v", got)
	}
	for _, tc := range []struct {
		status int
		want   error
	}{
		{http.StatusFound, ErrGeneration},
		{http.StatusTooManyRequests, ErrBusy},
		{http.StatusUnauthorized, ErrGeneration},
		{http.StatusOK, ErrGeneration},
	} {
		calls := 0
		client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://invalid.example/"}},
				Body: io.NopCloser(strings.NewReader("unexpected confidential error response"))}, nil
		})
		result, err := client.Synthesize(context.Background(), OpenAI, "", "Text")
		if !errors.Is(err, tc.want) || result != nil || calls != 1 {
			t.Fatalf("status %d: result %v, error %v, calls %d", tc.status, result, err, calls)
		}
	}
}

func TestSpeechVoiceCatalogAndExplicitVoice(t *testing.T) {
	ctx := context.Background()
	env := map[string]string{"VIDORA_OPENAI_TTS_API_KEY": "openai-fixture", "VIDORA_ELEVENLABS_TTS_API_KEY": "eleven-fixture"}
	client := New(func(name string) string { return env[name] }, nil)
	openAI, err := client.Voices(ctx, OpenAI)
	if err != nil || len(openAI.Voices) != 13 {
		t.Fatalf("OpenAI catalog = %v, %v", openAI, err)
	}
	var lists, speeches int
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		status := http.StatusOK
		response := "ID3-valid"
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/voices" && r.Header.Get("xi-api-key") == "eleven-fixture":
			lists++
			if r.URL.Query().Get("next_page_token") == "" {
				response = `{"voices":[{"voice_id":"voice-1","name":"第一個"}],"has_more":true,"next_page_token":"two +/= other"}`
			} else if r.URL.Query().Get("next_page_token") == "two +/= other" {
				response = `{"voices":[{"voice_id":"voice-1","name":"重複"},{"voice_id":"voice-2","name":"第二個"}],"has_more":false}`
			} else {
				t.Fatal("pagination token was not preserved")
			}
		case r.Method == http.MethodPost && r.URL.Path == "/v1/text-to-speech/voice-2" && r.Header.Get("xi-api-key") == "eleven-fixture":
			speeches++
		case r.Method == http.MethodPost && r.URL.Path == "/v1/audio/speech" && r.Header.Get("Authorization") == "Bearer openai-fixture":
			var request map[string]string
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request["voice"] != "alloy" {
				t.Fatalf("selected OpenAI voice was not used: %v", err)
			}
			speeches++
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(response))}, nil
	})
	eleven, err := client.Voices(ctx, ElevenLabs)
	if err != nil || !reflect.DeepEqual(eleven.Voices, []Voice{{"voice-1", "第一個"}, {"voice-2", "第二個"}}) {
		t.Fatalf("ElevenLabs catalog = %v, %v", eleven, err)
	}
	for _, selection := range [][2]string{{OpenAI, "alloy"}, {ElevenLabs, "voice-2"}} {
		if _, err := client.Synthesize(ctx, selection[0], selection[1], "你好"); err != nil {
			t.Fatalf("synthesize %v: %v", selection, err)
		}
	}
	// An unlisted but well-formed ElevenLabs voice ID is no longer rejected
	// here: custom voice IDs are tried directly (see
	// TestElevenLabsCustomVoiceSkipsCatalog). Malformed IDs still fail.
	for _, selection := range [][2]string{{OpenAI, "other"}, {ElevenLabs, "../voice-2"}} {
		if _, err := client.Synthesize(ctx, selection[0], selection[1], "你好"); !errors.Is(err, ErrVoice) {
			t.Fatalf("unlisted voice %v should be rejected: %v", selection, err)
		}
	}
	if lists != 2 || speeches != 2 {
		t.Fatalf("unexpected catalog/speech request counts: %d, %d", lists, speeches)
	}
}

func TestLegacyOpenAISpeechVoices(t *testing.T) {
	for _, model := range []string{"tts-1", "tts-1-hd"} {
		t.Run(model, func(t *testing.T) {
			env := map[string]string{
				"VIDORA_OPENAI_TTS_API_KEY": "fixture",
				"VIDORA_OPENAI_TTS_MODEL":   model,
				"VIDORA_OPENAI_TTS_VOICE":   "marin",
			}
			client := New(func(name string) string { return env[name] }, nil)
			options, err := client.Voices(t.Context(), OpenAI)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, voice := range options.Voices {
				ids = append(ids, voice.ID)
			}
			want := []string{"alloy", "ash", "coral", "echo", "fable", "onyx", "nova", "sage", "shimmer"}
			if !reflect.DeepEqual(ids, want) {
				t.Fatalf("%s voice IDs = %v, want %v", model, ids, want)
			}
			var requested []string
			client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["model"] != model {
					t.Fatalf("unexpected speech request: %v, %v", body, err)
				}
				requested = append(requested, body["voice"])
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ID3-audio"))}, nil
			})
			for _, selected := range []string{"", "coral"} {
				if _, err := client.Synthesize(t.Context(), OpenAI, selected, "你好"); err != nil {
					t.Fatal(err)
				}
			}
			if !reflect.DeepEqual(requested, []string{"alloy", "coral"}) {
				t.Fatalf("requested voices = %v, want fallback and selected voices", requested)
			}
		})
	}
}

func TestElevenLabsCallerDeadlineDoesNotCacheFailure(t *testing.T) {
	env := map[string]string{"VIDORA_ELEVENLABS_TTS_API_KEY": "fixture"}
	client := New(func(name string) string { return env[name] }, nil)
	calls := 0
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
			`{"voices":[{"voice_id":"voice-1","name":"First"}]}`))}, nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if options, err := client.Voices(ctx, ElevenLabs); err != nil || options.Notice == "" {
		t.Fatalf("expired caller did not get catalog fallback: %v, %v", options, err)
	}
	if options, err := client.Voices(t.Context(), ElevenLabs); err != nil ||
		!reflect.DeepEqual(options.Voices, []Voice{{"voice-1", "First"}}) || options.Notice != "" {
		t.Fatalf("new caller did not get a fresh catalog: %v, %v", options, err)
	}
}

func TestElevenLabsSpeechDefaultUsesAccountVoice(t *testing.T) {
	for _, test := range []struct {
		name, catalog string
		status        int
		want          error
	}{
		{"account voice", `{"voices":[{"voice_id":"AccountVoice","name":"My Voice"}]}`, http.StatusOK, nil},
		{"no voice", `{"voices":[]}`, http.StatusOK, ErrEmptyCatalog},
		{"catalog unavailable", "", http.StatusForbidden, ErrCatalog},
	} {
		t.Run(test.name, func(t *testing.T) {
			env := map[string]string{"VIDORA_ELEVENLABS_TTS_API_KEY": "fixture"}
			client := New(func(name string) string { return env[name] }, nil)
			sent := false
			client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/v2/voices":
					return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.catalog))}, nil
				case r.Method == http.MethodPost && r.URL.Path == "/v1/text-to-speech/AccountVoice":
					sent = true
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ID3-audio"))}, nil
				default:
					t.Fatalf("unexpected default speech request: %s %s", r.Method, r.URL.Path)
					return nil, ErrGeneration
				}
			})
			options, err := client.Voices(t.Context(), ElevenLabs)
			if err != nil || (options.Notice != "") != (test.want != nil) {
				t.Fatalf("unexpected voice catalog: %v, %v", options, err)
			}
			_, err = client.Synthesize(t.Context(), ElevenLabs, "", "你好")
			if !errors.Is(err, test.want) || sent != (test.want == nil) {
				t.Fatalf("default voice synthesis = %v, sent = %v, want %v", err, sent, test.want)
			}
		})
	}
}

func TestElevenLabsCatalogWaitCancelsWithoutHoldingSpeechSlot(t *testing.T) {
	env := map[string]string{"VIDORA_ELEVENLABS_TTS_API_KEY": "fixture"}
	client := New(func(name string) string { return env[name] }, nil)
	catalogStarted := make(chan struct{})
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		close(catalogStarted)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	refreshCtx, stopRefresh := context.WithCancel(t.Context())
	defer stopRefresh()
	refreshDone := make(chan error, 1)
	go func() {
		// An empty voice takes the catalog path; a custom voice ID would
		// skip the catalog entirely and never exercise this wait.
		_, err := client.Synthesize(refreshCtx, ElevenLabs, "", "你好")
		refreshDone <- err
	}()
	select {
	case <-catalogStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first request did not start the catalog refresh")
	}
	if len(client.slots) != 0 {
		t.Fatal("catalog refresh is holding a speech generation slot")
	}
	waitCtx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	waitDone := make(chan error, 1)
	go func() {
		_, err := client.Synthesize(waitCtx, ElevenLabs, "", "你好")
		waitDone <- err
	}()
	select {
	case err := <-waitDone:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiting synthesis = %v, want deadline exceeded", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expired request is still waiting for the catalog refresh")
	}
	stopRefresh()
	if err := <-refreshDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("first synthesis = %v, want context canceled", err)
	}
}

func TestReadingSpeechPartsPreserveLongCJKAndSkipTimestamps(t *testing.T) {
	text := strings.Repeat("繁體中文逐字稿", 400)
	body := "[00:01:02.300] " + text + "\n（尚未翻譯）"
	parts := Parts(body, true)
	if len(parts) <= 1 || strings.Join(parts, "") != text {
		t.Fatalf("long transcript changed across %d parts", len(parts))
	}
	for _, part := range parts {
		if len(part) > maxPartBytes || !utf8.ValidString(part) {
			t.Fatalf("invalid speech part: %d bytes", len(part))
		}
	}
	summary := Parts("## **重點**\n- 參考[標題](https://example.test)", false)
	if !reflect.DeepEqual(summary, []string{"重點\n參考標題"}) {
		t.Fatalf("summary parts = %q", summary)
	}
	links := Parts("[相對位置](relative/path) ![題名](https://example.test)", false)
	if !reflect.DeepEqual(links, []string{"[相對位置](relative/path) !題名"}) {
		t.Fatalf("links changed in speech: %q", links)
	}
	code := "標題 `foo__bar`\n---\n```txt\n- foo__bar\n```"
	if got := Parts(code, false); !reflect.DeepEqual(got, []string{"標題 foo__bar\n\n\n- foo__bar"}) {
		t.Fatalf("code changed in speech: %q", got)
	}
	if len(Parts("[00:00:00.000] （尚未翻譯）", true)) != 0 {
		t.Fatal("empty translation should not be sent to a provider")
	}
}
