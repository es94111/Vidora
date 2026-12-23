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
		{"gpt-4o-transcribe-diarize", "ja", url.Values{"model": {"gpt-4o-transcribe-diarize"}, "response_format": {"diarized_json"},
			"chunking_strategy": {"auto"}, "language": {"ja"}}},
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

// Only a service that says when words were spoken can be sent long clips.
func TestReportsTimes(t *testing.T) {
	for model, want := range map[string]bool{
		"whisper-1": true, "gpt-transcribe": false, "gpt-4o-transcribe": false, "gpt-4o-transcribe-diarize": true,
		"MAI-Transcribe-2": true, "MAI-Transcribe-2-Streaming": true, "muse-voice-transcribe-1.0": true, "whisper-large-v3": true,
		"gemini-3.5-transcribe": true, "gemini-3.8-flash": false, "gemini-3.5-transcribe-live": false,
	} {
		if got := ReportsTimes(Provider{Model: model, BaseURL: "https://example.com/v1", ModelIsExplicit: true}); got != want {
			t.Errorf("%s: %v", model, got)
		}
	}
}

// A clip of silence is an answer. A reply without any field for text is not.
func TestAnswersWithoutText(t *testing.T) {
	for name, tc := range map[string]struct {
		reply map[string]any
		fails bool
	}{
		"nothing said":      {reply: map[string]any{"status": "completed", "outputs": []any{}}},
		"the agreed answer": {reply: map[string]any{"output_text": "[無語音]"}},
		"not finished":      {reply: map[string]any{"status": "incomplete", "outputs": []any{}}, fails: true},
		"no answer":         {reply: map[string]any{"id": "x"}, fails: true},
	} {
		transcript, err := GeminiTranscript(tc.reply)
		if (err != nil) != tc.fails || err == nil && textOf(transcript["text"]) != "" {
			t.Errorf("%s: %v, %v", name, transcript, err)
		}
	}
	if transcript, err := GeminiTranscript(map[string]any{"output_text": "這段沒有無語音的問題"}); err != nil || textOf(transcript["text"]) == "" {
		t.Errorf("a sentence with these words is speech: %v, %v", transcript, err)
	}
}
