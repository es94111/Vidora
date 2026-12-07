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
	if got := client.Providers(context.Background()); !reflect.DeepEqual(got, []string{OpenAI, ElevenLabs}) {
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

func TestElevenLabsUsesOnlyExplicitOrConfiguredVoice(t *testing.T) {
	for _, tc := range []struct {
		name, server, selected, wantVoice, wantCode string
	}{
		{name: "configured fallback", server: "BackupVoice", wantVoice: "BackupVoice"},
		{name: "reported ID keeps its case", server: "BackupVoice", selected: " 1AKkSX7KMPHIWuz76m0n ", wantVoice: "1AKkSX7KMPHIWuz76m0n"},
		{name: "bad fallback permits explicit voice", server: "../bad", selected: "SharedVoice42", wantVoice: "SharedVoice42"},
		{name: "bad fallback without a choice", server: "../bad", wantCode: CodeVoiceRequired},
		{name: "empty fallback without a choice", wantCode: CodeVoiceRequired},
		{name: "bad explicit ID cannot use fallback", server: "BackupVoice", selected: "a/b", wantCode: CodeVoiceIDInvalid},
		{name: "whitespace-only is not an omitted ID", server: "BackupVoice", selected: "  ", wantCode: CodeVoiceIDInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{
				"VIDORA_ELEVENLABS_TTS_API_KEY":  "fixture",
				"VIDORA_ELEVENLABS_TTS_VOICE_ID": tc.server,
			}
			client := New(func(name string) string { return env[name] }, nil)
			calls := 0
			client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if tc.wantVoice == "" || r.Method != http.MethodPost ||
					r.URL.Path != "/v1/text-to-speech/"+tc.wantVoice {
					t.Fatalf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ID3-audio"))}, nil
			})
			if got := client.Providers(t.Context()); !reflect.DeepEqual(got, []string{ElevenLabs}) {
				t.Fatalf("providers = %v", got)
			}
			options, err := client.Voices(t.Context(), ElevenLabs)
			if err != nil || calls != 0 || options.Voices == nil {
				t.Fatalf("local options = %+v (%v), upstream calls %d", options, err, calls)
			}
			validDefault := ValidElevenLabsVoiceID(tc.server)
			if validDefault && (options.DefaultVoiceID != tc.server ||
				len(options.Voices) != 1 || options.Voices[0].ID != tc.server) {
				t.Fatalf("unexpected fallback: %+v", options)
			}
			if !validDefault && (options.DefaultVoiceID != "" || len(options.Voices) != 0) {
				t.Fatalf("invalid fallback is visible: %+v", options)
			}
			result, err := client.Synthesize(t.Context(), ElevenLabs, tc.selected, "你好")
			if tc.wantCode == "" {
				if err != nil || result.Voice != tc.wantVoice || calls != 1 {
					t.Fatalf("synthesis = %v (%v), upstream calls %d", result, err, calls)
				}
				return
			}
			var failure *Failure
			if !errors.As(err, &failure) || failure.Code != tc.wantCode || calls != 0 {
				t.Fatalf("synthesis = %v (%v), want %s and zero calls, got %d calls", result, err, tc.wantCode, calls)
			}
		})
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

func TestElevenLabsKeepsReportedCostForInvalidAudio(t *testing.T) {
	client := New(func(name string) string {
		if name == "VIDORA_ELEVENLABS_TTS_API_KEY" {
			return "test-key"
		}
		return ""
	}, nil)
	client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		header := make(http.Header)
		header.Set("character-cost", "43")
		header.Set("request-id", "provider-123")
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader("invalid audio"))}, nil
	})
	result, err := client.Synthesize(t.Context(), ElevenLabs, "saved-voice", "測試")
	var failure *Failure
	if result != nil || !errors.As(err, &failure) || failure.Code != CodeInvalidAudio ||
		failure.ProviderRequestID != "provider-123" || failure.ReportedChars == nil || *failure.ReportedChars != 43 {
		t.Fatalf("invalid audio lost provider attribution: result=%v failure=%+v", result != nil, failure)
	}
}
