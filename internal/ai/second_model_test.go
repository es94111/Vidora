package ai

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSecondTranscriptionModel(t *testing.T) {
	const (
		gemini = "https://generativelanguage.googleapis.com/v1beta/openai"
		azure  = "https://studio.cognitiveservices.azure.com"
	)
	for _, tc := range []struct{ name, base, model, want string }{
		{"OpenAI's default", DefaultBaseURL, DefaultTranscriptionModel, OpenAITextTranscriptionModel},
		{"another OpenAI model", DefaultBaseURL, "gpt-4o-transcribe-diarize", OpenAITextTranscriptionModel},
		{"already OpenAI's text model", DefaultBaseURL, OpenAITextTranscriptionModel, ""},
		{"a service that only speaks OpenAI's format", "https://speech.example.com/v1", DefaultTranscriptionModel, ""},
		{"a host that merely starts like OpenAI's", "https://api.openai.com.example.com/v1", DefaultTranscriptionModel, ""},
		{"Gemini's speech model", gemini, GeminiTranscriptionModel, GeminiChatModel},
		{"Gemini's general model", gemini, GeminiChatModel, GeminiTranscriptionModel},
		{"a Gemini model named by path", gemini, "models/" + GeminiTranscriptionModel, GeminiChatModel},
		{"Azure's default model", azure, MAIBatchTranscriptionModel, MAINewerTranscriptionModel},
		{"Azure's newer model", azure, MAINewerTranscriptionModel, MAIBatchTranscriptionModel},
		{"an Azure model that is no longer offered", azure, "MAI-Transcribe-1.5", MAINewerTranscriptionModel},
	} {
		if got := SecondTranscriptionModel(Provider{BaseURL: tc.base, Model: tc.model}); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// gpt-transcribe refuses what whisper-1 is asked for: timing, one language code
// and a sample of the writing style.
func TestTranscriptionRequestFields(t *testing.T) {
	clip := filepath.Join(t.TempDir(), "clip.wav")
	if err := os.WriteFile(clip, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		model, language string
		want            url.Values
	}{
		{OpenAITextTranscriptionModel, "zh-TW", url.Values{"model": {"gpt-transcribe"}, "response_format": {"json"}, "languages[]": {"zh-tw"}}},
		{OpenAITextTranscriptionModel, "zh", url.Values{"model": {"gpt-transcribe"}, "response_format": {"json"}, "languages[]": {"zh-tw"}}},
		{OpenAITextTranscriptionModel, "en_US", url.Values{"model": {"gpt-transcribe"}, "response_format": {"json"}, "languages[]": {"en"}}},
		{OpenAITextTranscriptionModel, "", url.Values{"model": {"gpt-transcribe"}, "response_format": {"json"}}},
		{"gpt-4o-transcribe", "ja", url.Values{"model": {"gpt-4o-transcribe"}, "response_format": {"json"}, "language": {"ja"}}},
		{"gpt-4o-transcribe-diarize", "ja", url.Values{"model": {"gpt-4o-transcribe-diarize"}, "response_format": {"verbose_json"},
			"timestamp_granularities[]": {"segment"}, "language": {"ja"}}},
		{"whisper-large-v3", "ja", url.Values{"model": {"whisper-large-v3"}, "response_format": {"verbose_json"},
			"timestamp_granularities[]": {"segment"}, "language": {"ja"}}},
	} {
		var sent url.Values
		do := captureSTT(func(r *http.Request) (*http.Response, error) {
			if err := r.ParseMultipartForm(1 << 16); err != nil {
				t.Fatal(err)
			}
			sent = url.Values(r.MultipartForm.Value)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"text":"ok"}`)), Header: http.Header{}}, nil
		})
		if _, err := openAITranscribe(context.Background(), do, Provider{Model: tc.model}, DefaultBaseURL, clip, tc.language); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(sent, tc.want) {
			t.Errorf("%s in %q sent %v, want %v", tc.model, tc.language, sent, tc.want)
		}
	}
}
