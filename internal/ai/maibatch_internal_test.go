package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// maiBatchRecord is what the fake Fast Transcription API saw, so a test can
// assert the client spoke the protocol the provider documents.
type maiBatchRecord struct {
	mutex      sync.Mutex
	path       string
	query      string
	key        string
	definition map[string]any
	audio      []byte
	audioName  string
	requests   int
}

func (r *maiBatchRecord) recordRequest(request *http.Request) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.requests++
	r.path = request.URL.Path
	r.query = request.URL.RawQuery
	r.key = request.Header.Get("Ocp-Apim-Subscription-Key")
}

// startMAIBatchServer runs a fake Fast Transcription API answering with reply.
func startMAIBatchServer(t *testing.T, reply any) (*httptest.Server, *maiBatchRecord) {
	t.Helper()
	record := &maiBatchRecord{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		record.recordRequest(request)
		if err := request.ParseMultipartForm(64 << 20); err != nil {
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		if definition := request.FormValue("definition"); definition != "" {
			var fields map[string]any
			if err := json.Unmarshal([]byte(definition), &fields); err == nil {
				record.mutex.Lock()
				record.definition = fields
				record.mutex.Unlock()
			}
		}
		if file, header, err := request.FormFile("audio"); err == nil {
			body, _ := io.ReadAll(file)
			_ = file.Close()
			record.mutex.Lock()
			record.audio = body
			record.audioName = header.Filename
			record.mutex.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(reply)
	}))
	t.Cleanup(server.Close)
	return server, record
}

func maiBatchProvider(baseURL, model string) Provider {
	return Provider{
		APIKey:          "mai-batch-key",
		BaseURL:         baseURL,
		Model:           model,
		ModelIsExplicit: true,
	}
}

// TestMAIBatchWordTimestamps drives the whole transport the way TranscribeAudio
// does for an MAI batch model: the definition asks for word-level timestamps
// and diarization, and the phrases keep their real word times and speakers.
func TestMAIBatchWordTimestamps(t *testing.T) {
	reply := map[string]any{
		"durationMilliseconds": 2000,
		"combinedPhrases":      []any{map[string]any{"text": "Hello there world"}},
		"phrases": []any{
			map[string]any{
				"offsetMilliseconds": 250, "durationMilliseconds": 750, "text": "Hello there",
				"words": []any{
					map[string]any{"text": "Hello", "offsetMilliseconds": 250, "durationMilliseconds": 250},
					map[string]any{"text": "there", "offsetMilliseconds": 500, "durationMilliseconds": 500},
				},
				"locale": "en-US", "confidence": 0.9, "speaker": 1,
			},
			map[string]any{
				"offsetMilliseconds": 1250, "durationMilliseconds": 750, "text": "world",
				"words": []any{
					map[string]any{"text": "world", "offsetMilliseconds": 1250, "durationMilliseconds": 750},
				},
				"locale": "en-US", "speaker": 2,
			},
		},
	}
	server, record := startMAIBatchServer(t, reply)

	result, err := TranscribeAudio(context.Background(), http.DefaultClient,
		maiBatchProvider(server.URL, "MAI-Transcribe-2"), maiWAV(t, maiFrames(2, true)), "")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}

	if text := pyTextOrEmpty(result["text"]); text != "Hello there world" {
		t.Fatalf("text = %q", text)
	}
	if language := pyTextOrEmpty(result["language"]); language != "en" {
		t.Fatalf("language = %q", language)
	}
	segments, ok := result["segments"].([]map[string]any)
	if !ok || len(segments) != 2 {
		t.Fatalf("segments = %#v", result["segments"])
	}
	first, second := segments[0], segments[1]
	if first["start"] != 0.25 || first["end"] != 1.0 || first["text"] != "Hello there" {
		t.Fatalf("first = %#v", first)
	}
	if first["speaker"] != "1" || second["speaker"] != "2" {
		t.Fatalf("speakers = %#v %#v", first["speaker"], second["speaker"])
	}
	if second["start"] != 1.25 || second["end"] != 2.0 {
		t.Fatalf("second = %#v", second)
	}
	words, ok := first["words"].([]map[string]any)
	if !ok || len(words) != 2 {
		t.Fatalf("words = %#v", first["words"])
	}
	if words[0]["text"] != "Hello" || words[0]["start"] != 0.25 || words[0]["end"] != 0.5 {
		t.Fatalf("word 0 = %#v", words[0])
	}
	if words[1]["text"] != "there" || words[1]["start"] != 0.5 || words[1]["end"] != 1.0 {
		t.Fatalf("word 1 = %#v", words[1])
	}

	if record.path != MAIBatchPath {
		t.Fatalf("path = %q", record.path)
	}
	if record.query != "api-version=2025-10-15" {
		t.Fatalf("query = %q", record.query)
	}
	if record.key != "mai-batch-key" {
		t.Fatalf("key header = %q", record.key)
	}
	definition := record.definition
	enhanced, _ := definition["enhancedMode"].(map[string]any)
	if enhanced["enabled"] != true || enhanced["model"] != "MAI-Transcribe-2" {
		t.Fatalf("enhancedMode = %#v", enhanced)
	}
	options, _ := enhanced["modelOptions"].(map[string]any)
	if options["timestamps"] != "word" {
		t.Fatalf("modelOptions = %#v", options)
	}
	diarization, _ := definition["diarization"].(map[string]any)
	if diarization["enabled"] != true {
		t.Fatalf("diarization = %#v", diarization)
	}
	if definition["profanityFilterMode"] != "None" {
		t.Fatalf("the service hides words behind asterisks: %#v", definition["profanityFilterMode"])
	}
	if value, present := definition["locales"]; present {
		t.Fatalf("locales = %#v, want absent", value)
	}
	if record.audioName != "speech.wav" {
		t.Fatalf("audio filename = %q", record.audioName)
	}
	if len(record.audio) < 4 || string(record.audio[0:4]) != "RIFF" {
		t.Fatalf("audio = %d bytes", len(record.audio))
	}
}

// TestMAIBatchFixedLanguage pins one forced language in locales with the
// catalogue alias translated to the code the model accepts.
func TestMAIBatchFixedLanguage(t *testing.T) {
	server, record := startMAIBatchServer(t, map[string]any{
		"combinedPhrases": []any{map[string]any{"text": "Kumusta"}},
		"phrases":         []any{map[string]any{"offsetMilliseconds": 0, "durationMilliseconds": 500, "text": "Kumusta", "locale": "fil-PH"}},
	})
	result, err := TranscribeAudio(context.Background(), http.DefaultClient,
		maiBatchProvider(server.URL, "MAI-Transcribe-1.5"), maiWAV(t, maiFrames(2, true)), "tl")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if language := pyTextOrEmpty(result["language"]); language != "tl" {
		t.Fatalf("language = %q", language)
	}
	enhanced, _ := record.definition["enhancedMode"].(map[string]any)
	if enhanced["model"] != "MAI-Transcribe-1.5" {
		t.Fatalf("model = %#v", enhanced["model"])
	}
	locales, _ := record.definition["locales"].([]any)
	if len(locales) != 1 || locales[0] != "fil" {
		t.Fatalf("locales = %#v", record.definition["locales"])
	}
}

// TestMAIBatchUnsupportedLanguage rejects a language outside the model's list
// before anything is sent.
func TestMAIBatchUnsupportedLanguage(t *testing.T) {
	server, record := startMAIBatchServer(t, map[string]any{})
	_, err := TranscribeAudio(context.Background(), http.DefaultClient,
		maiBatchProvider(server.URL, "MAI-Transcribe-2"), maiWAV(t, maiFrames(2, true)), "xx")
	if err == nil || !strings.Contains(err.Error(), "不支援語言") {
		t.Fatalf("err = %v", err)
	}
	if record.requests != 0 {
		t.Fatalf("requests = %d, want 0", record.requests)
	}
}

// TestMAIBatchEmptyReply treats explicit empty phrase lists as a successful
// no-speech result, so a quiet clip does not fail the whole pipeline.
func TestMAIBatchEmptyReply(t *testing.T) {
	server, _ := startMAIBatchServer(t, map[string]any{
		"durationMilliseconds": 200, "combinedPhrases": []any{}, "phrases": []any{},
	})
	var observed map[string]any
	result, err := TranscribeAudioWithObserver(context.Background(), http.DefaultClient,
		maiBatchProvider(server.URL, "MAI-Transcribe-2"), maiWAV(t, maiFrames(2, true)), "",
		func(response map[string]any) { observed = response })
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text := pyTextOrEmpty(result["text"]); text != "" {
		t.Fatalf("text = %q, want empty", text)
	}
	segments, ok := result["segments"].([]map[string]any)
	if !ok || len(segments) != 0 {
		t.Fatalf("segments = %#v, want empty", result["segments"])
	}
	phrases, ok := observed["phrases"].([]any)
	if !ok || len(phrases) != 0 || observed["durationMilliseconds"] != float64(200) {
		t.Fatalf("observed MAI reply = %#v", observed)
	}
}

func TestMAIBatchEmptyCombinedPhraseText(t *testing.T) {
	server, _ := startMAIBatchServer(t, map[string]any{
		"durationMilliseconds": 840,
		"combinedPhrases":      []any{map[string]any{"text": ""}},
		"phrases":              []any{},
	})
	result, err := TranscribeAudio(context.Background(), http.DefaultClient,
		maiBatchProvider(server.URL, "MAI-Transcribe-2"), maiWAV(t, maiFrames(2, true)), "")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text := pyTextOrEmpty(result["text"]); text != "" {
		t.Fatalf("text = %q, want empty", text)
	}
	segments, ok := result["segments"].([]map[string]any)
	if !ok || len(segments) != 0 {
		t.Fatalf("segments = %#v, want empty", result["segments"])
	}
}

func TestMAIBatchMissingTranscriptFields(t *testing.T) {
	server, _ := startMAIBatchServer(t, map[string]any{})
	_, err := TranscribeAudio(context.Background(), http.DefaultClient,
		maiBatchProvider(server.URL, "MAI-Transcribe-2"), maiWAV(t, maiFrames(2, true)), "")
	if err == nil || !strings.Contains(err.Error(), "沒有回傳文字") {
		t.Fatalf("err = %v", err)
	}
}

func TestMAIBatchRejectsMalformedEmptyPhrase(t *testing.T) {
	server, _ := startMAIBatchServer(t, map[string]any{
		"combinedPhrases": []any{map[string]any{}},
		"phrases":         []any{},
	})
	_, err := TranscribeAudio(context.Background(), http.DefaultClient,
		maiBatchProvider(server.URL, "MAI-Transcribe-2"), maiWAV(t, maiFrames(2, true)), "")
	if err == nil || !strings.Contains(err.Error(), "沒有回傳文字") {
		t.Fatalf("err = %v, want missing-text failure", err)
	}
}

// TestMAIBatchRejectStatus keeps a provider status readable and the key out of
// the message.
func TestMAIBatchRejectStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("API key not valid: mai-batch-key"))
	}))
	t.Cleanup(server.Close)

	_, err := TranscribeAudio(context.Background(), http.DefaultClient,
		maiBatchProvider(server.URL, "MAI-Transcribe-2"), maiWAV(t, maiFrames(2, true)), "")
	if err == nil {
		t.Fatal("expected a failure")
	}
	message := err.Error()
	if !strings.Contains(message, "401") || !strings.Contains(message, "API Key") {
		t.Fatalf("message = %q", message)
	}
	if strings.Contains(message, "mai-batch-key") {
		t.Fatalf("message leaks the key: %q", message)
	}
}

// TestMAIBatchDefinitionShape pins the multipart body the API documents: a JSON
// definition part beside the audio part.
func TestMAIBatchDefinitionShape(t *testing.T) {
	server, record := startMAIBatchServer(t, map[string]any{
		"combinedPhrases": []any{map[string]any{"text": "你好。"}},
		"phrases":         []any{map[string]any{"offsetMilliseconds": 0, "durationMilliseconds": 500, "text": "你好。"}},
	})
	_, err := TranscribeAudio(context.Background(), http.DefaultClient,
		maiBatchProvider(server.URL+"/speechtotext", "MAI-Transcribe-2"), maiWAV(t, maiFrames(2, true)), "zh")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	// A base that already carries the /speechtotext prefix still lands on the
	// documented endpoint.
	if record.path != MAIBatchPath {
		t.Fatalf("path = %q", record.path)
	}
	locales, _ := record.definition["locales"].([]any)
	if len(locales) != 1 || locales[0] != "zh" {
		t.Fatalf("locales = %#v", record.definition["locales"])
	}
}

// forwardingDoer sends the request to a fake API instead of the provider host,
// so a test can pin the request built for a real endpoint family without
// touching the network.
type forwardingDoer struct {
	scheme string
	host   string
	client Doer
}

func (d forwardingDoer) Do(request *http.Request) (*http.Response, error) {
	clone := request.Clone(request.Context())
	clone.URL.Scheme = d.scheme
	clone.URL.Host = d.host
	return d.client.Do(clone)
}

// TestMAIBatchDefaultModelOnSpeechEndpoint pins the regional Azure speech
// endpoint the portal and the speech quickstarts show
// (https://{region}.api.cognitive.microsoft.com/): a service saved without a
// model must reach the Fast Transcription API with the batch model named,
// instead of falling to the OpenAI audio endpoint that answers 404 there.
func TestMAIBatchDefaultModelOnSpeechEndpoint(t *testing.T) {
	server, record := startMAIBatchServer(t, map[string]any{
		"combinedPhrases": []any{map[string]any{"text": "Hello there world"}},
		"phrases": []any{
			map[string]any{"offsetMilliseconds": 0, "durationMilliseconds": 2000, "text": "Hello there world"},
		},
	})
	parts := SplitURL(server.URL)
	client := forwardingDoer{scheme: parts.Scheme, host: parts.Netloc, client: http.DefaultClient}

	result, err := TranscribeAudio(context.Background(), client,
		Provider{APIKey: "speech-key", BaseURL: "https://eastus.api.cognitive.microsoft.com/"},
		maiWAV(t, maiFrames(2, true)), "")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text := pyTextOrEmpty(result["text"]); text != "Hello there world" {
		t.Fatalf("text = %q", text)
	}
	if record.path != MAIBatchPath {
		t.Fatalf("path = %q", record.path)
	}
	if record.query != "api-version=2025-10-15" {
		t.Fatalf("query = %q", record.query)
	}
	if record.key != "speech-key" {
		t.Fatalf("key header = %q", record.key)
	}
	enhanced, _ := record.definition["enhancedMode"].(map[string]any)
	if enhanced["enabled"] != true || enhanced["model"] != "MAI-Transcribe-2" {
		t.Fatalf("enhancedMode = %#v", enhanced)
	}
	options, _ := enhanced["modelOptions"].(map[string]any)
	if options["timestamps"] != "word" {
		t.Fatalf("modelOptions = %#v", options)
	}
}
