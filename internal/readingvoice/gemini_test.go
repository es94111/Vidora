package readingvoice

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func geminiAnswer(pcm []byte) string {
	body, _ := json.Marshal(map[string]any{
		"candidates": []any{map[string]any{
			"content": map[string]any{
				"parts": []any{map[string]any{
					"inlineData": map[string]any{"mimeType": "audio/L16;rate=24000", "data": base64.StdEncoding.EncodeToString(pcm)},
				}},
			},
		}},
	})
	return string(body)
}

func TestGeminiSpeechSynthesisAndCatalog(t *testing.T) {
	ctx := context.Background()
	env := map[string]string{"VIDORA_GEMINI_TTS_API_KEY": "gemini-fixture"}
	client := New(func(name string) string { return env[name] }, nil)
	if got := client.Providers(ctx); !reflect.DeepEqual(got, []string{Gemini}) {
		t.Fatalf("providers = %v", got)
	}
	client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("the static Gemini catalog must not use the network")
		return nil, nil
	})
	options, err := client.Voices(ctx, Gemini)
	if err != nil || len(options.Voices) != len(geminiVoices) || options.Notice != "" {
		t.Fatalf("Gemini catalog = %v, %v", options, err)
	}
	if !containsVoice(options.Voices, "Kore") || !containsVoice(options.Voices, "Sulafat") {
		t.Fatalf("Gemini catalog is missing expected voices: %v", options.Voices)
	}

	pcm := []byte{0x01, 0x00, 0xfe, 0xff}
	var requested []string
	client.pcmToMP3 = func(_ context.Context, raw []byte) ([]byte, error) {
		if !reflect.DeepEqual(raw, pcm) {
			t.Fatalf("converter received %v, want the decoded PCM %v", raw, pcm)
		}
		return []byte("ID3-gemini"), nil
	}
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		const endpoint = "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash-preview-tts:generateContent"
		if r.Method != http.MethodPost || r.URL.String() != endpoint || r.Header.Get("x-goog-api-key") != "gemini-fixture" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
		}
		var body geminiSpeechRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if len(body.Contents) != 1 || len(body.Contents[0].Parts) != 1 || body.Contents[0].Parts[0].Text != "你好！" ||
			!reflect.DeepEqual(body.GenerationConfig.ResponseModalities, []string{"AUDIO"}) {
			t.Fatalf("unexpected request body: %+v", body)
		}
		requested = append(requested,
			body.GenerationConfig.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(geminiAnswer(pcm)))}, nil
	})
	for _, selection := range []string{"", "Puck"} {
		result, err := client.Synthesize(ctx, Gemini, selection, "你好！")
		if err != nil || string(result.Audio) != "ID3-gemini" {
			t.Fatalf("synthesize %q: %v, %v", selection, result, err)
		}
	}
	if !reflect.DeepEqual(requested, []string{"Kore", "Puck"}) {
		t.Fatalf("requested voices = %v, want the default then the selected voice", requested)
	}
	if _, err := client.Synthesize(ctx, Gemini, "NoSuchVoice", "你好"); !errors.Is(err, ErrVoice) {
		t.Fatalf("unlisted Gemini voice should be rejected locally: %v", err)
	}
	if len(requested) != 2 {
		t.Fatal("an unlisted Gemini voice reached the provider")
	}
}

func TestGeminiSpeechFailures(t *testing.T) {
	ctx := context.Background()
	env := map[string]string{"VIDORA_GEMINI_TTS_API_KEY": "gemini-fixture"}
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		convert func(context.Context, []byte) ([]byte, error)
		want    error
	}{
		{"rate limited", http.StatusTooManyRequests, "", nil, ErrBusy},
		{"provider error", http.StatusInternalServerError, "confidential", nil, ErrGeneration},
		{"no audio part", http.StatusOK, `{"candidates":[{"content":{"parts":[{"text":"no"}]}}]}`, nil, ErrGeneration},
		{"bad base64", http.StatusOK, `{"candidates":[{"content":{"parts":[{"inlineData":{"data":"%%%"}}]}}]}`, nil, ErrGeneration},
		{"converter failure", http.StatusOK, geminiAnswer([]byte{1, 2}), func(context.Context, []byte) ([]byte, error) {
			return nil, errors.New("ffmpeg missing")
		}, ErrGeneration},
		{"converter output is not mp3", http.StatusOK, geminiAnswer([]byte{1, 2}), func(context.Context, []byte) ([]byte, error) {
			return []byte("RIFF-not-mp3"), nil
		}, ErrGeneration},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := New(func(name string) string { return env[name] }, nil)
			client.pcmToMP3 = tc.convert
			if client.pcmToMP3 == nil {
				client.pcmToMP3 = func(context.Context, []byte) ([]byte, error) { return []byte("ID3-x"), nil }
			}
			client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			result, err := client.Synthesize(ctx, Gemini, "", "你好")
			if !errors.Is(err, tc.want) || result != nil {
				t.Fatalf("result %v, error %v, want %v", result, err, tc.want)
			}
		})
	}
}

func TestElevenLabsCustomVoiceSkipsCatalog(t *testing.T) {
	ctx := context.Background()
	env := map[string]string{"VIDORA_ELEVENLABS_TTS_API_KEY": "eleven-fixture"}
	client := New(func(name string) string { return env[name] }, nil)
	catalogs, speeches := 0, 0
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/voices":
			catalogs++
			return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(""))}, nil
		case r.Method == http.MethodPost && r.URL.Path == "/v1/text-to-speech/SharedVoice42" &&
			r.Header.Get("xi-api-key") == "eleven-fixture":
			speeches++
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ID3-custom"))}, nil
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
			return nil, nil
		}
	})
	result, err := client.Synthesize(ctx, ElevenLabs, "SharedVoice42", "你好")
	if err != nil || string(result.Audio) != "ID3-custom" {
		t.Fatalf("custom voice synthesis: %v, %v", result, err)
	}
	if catalogs != 0 || speeches != 1 {
		t.Fatalf("a custom voice ID must not consult the catalog: catalogs %d, speeches %d", catalogs, speeches)
	}
}

func TestElevenLabsCustomVoiceErrors(t *testing.T) {
	ctx := context.Background()
	env := map[string]string{"VIDORA_ELEVENLABS_TTS_API_KEY": "eleven-fixture"}
	for _, tc := range []struct {
		name   string
		status int
		want   error
	}{
		{"unknown voice", http.StatusNotFound, ErrVoice},
		{"rejected voice", http.StatusBadRequest, ErrVoice},
		{"provider error", http.StatusInternalServerError, ErrGeneration},
		{"rate limited", http.StatusTooManyRequests, ErrBusy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := New(func(name string) string { return env[name] }, nil)
			client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader("confidential"))}, nil
			})
			if _, err := client.Synthesize(ctx, ElevenLabs, "SharedVoice42", "你好"); !errors.Is(err, tc.want) {
				t.Fatalf("status %d: error %v, want %v", tc.status, err, tc.want)
			}
		})
	}
	client := New(func(name string) string { return env[name] }, nil)
	calls := 0
	client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ID3-x"))}, nil
	})
	if _, err := client.Synthesize(ctx, ElevenLabs, "../SharedVoice42", "你好"); !errors.Is(err, ErrVoice) || calls != 0 {
		t.Fatalf("malformed custom voice ID: error %v, calls %d", err, calls)
	}
}

func TestOpenAISelectedCatalogVoices(t *testing.T) {
	ctx := context.Background()
	env := map[string]string{"VIDORA_OPENAI_TTS_API_KEY": "openai-fixture"}
	client := New(func(name string) string { return env[name] }, nil)
	var requested []string
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		requested = append(requested, body["voice"])
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ID3-audio"))}, nil
	})
	// One voice from each part of the catalog: a legacy-shared voice, a
	// current-model-only voice, and the remaining current voices.
	for _, voice := range []string{"shimmer", "ballad", "verse", "cedar"} {
		if _, err := client.Synthesize(ctx, OpenAI, voice, "你好"); err != nil {
			t.Fatalf("selected voice %q: %v", voice, err)
		}
	}
	if !reflect.DeepEqual(requested, []string{"shimmer", "ballad", "verse", "cedar"}) {
		t.Fatalf("requested voices = %v", requested)
	}
	if _, err := client.Synthesize(ctx, OpenAI, "not-a-voice", "你好"); !errors.Is(err, ErrVoice) {
		t.Fatalf("unlisted OpenAI voice should be rejected: %v", err)
	}
	if len(requested) != 4 {
		t.Fatal("an unlisted OpenAI voice reached the provider")
	}
}
