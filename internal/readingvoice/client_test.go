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
	client := New(func(name string) string { return env[name] })
	if got := client.Providers(); !reflect.DeepEqual(got, []string{OpenAI, ElevenLabs}) {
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
			data, err := client.Synthesize(context.Background(), tc.name, "你好！")
			if err != nil || string(data) != "ID3-audio" {
				t.Fatalf("unexpected audio: %q, %v", data, err)
			}
		})
	}
}

func TestCloudSpeechRejectsRedirectsAndProviderErrors(t *testing.T) {
	env := map[string]string{"VIDORA_OPENAI_TTS_API_KEY": "fixture", "VIDORA_ELEVENLABS_TTS_API_KEY": "fixture",
		"VIDORA_ELEVENLABS_TTS_VOICE_ID": "../../bad"}
	client := New(func(name string) string { return env[name] })
	if got := client.Providers(); !reflect.DeepEqual(got, []string{OpenAI}) {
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
		audio, err := client.Synthesize(context.Background(), OpenAI, "Text")
		if !errors.Is(err, tc.want) || len(audio) != 0 || calls != 1 {
			t.Fatalf("status %d: audio %q, error %v, calls %d", tc.status, audio, err, calls)
		}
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
