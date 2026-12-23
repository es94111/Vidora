package ai

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// liveTestModel is the model a Live transcription job selects.
var liveTestModel = GeminiLiveTranscriptionModel("")

// liveRecord is what the fake Live API saw, so a test can assert the client
// spoke the protocol the provider documents.
type liveRecord struct {
	mutex   sync.Mutex
	paths   []string
	key     string
	setup   map[string]any
	chunks  [][]byte
	mime    string
	endSeen bool
}

func (r *liveRecord) addPath(path string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.paths = append(r.paths, path)
}

func (r *liveRecord) recordSetup(setup map[string]any, key string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.setup = setup
	r.key = key
}

func (r *liveRecord) addChunk(chunk []byte, mime string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.chunks = append(r.chunks, chunk)
	r.mime = mime
}

func (r *liveRecord) markEnd() {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.endSeen = true
}

// startLiveServer runs a fake Live API whose session is scripted by handler.
func startLiveServer(t *testing.T, handler func(ctx context.Context, conn *websocket.Conn, record *liveRecord) error) (*httptest.Server, *liveRecord) {
	t.Helper()
	record := &liveRecord{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		record.addPath(request.URL.Path)
		conn, err := websocket.Accept(w, request, nil)
		if err != nil {
			t.Logf("accept %s %s: %v", request.Method, request.URL.Path, err)
			return
		}
		defer func() { _ = conn.CloseNow() }()
		ctx, cancel := context.WithTimeout(request.Context(), 20*time.Second)
		defer cancel()
		if err := handler(ctx, conn, record); err != nil {
			t.Logf("fake Live API: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	return server, record
}

// liveScript is the stock session: accept the setup, drain the clip until
// audioStreamEnd, then answer with finalized turns and close cleanly.
func liveScript(utterances ...map[string]any) func(ctx context.Context, conn *websocket.Conn, record *liveRecord) error {
	return func(ctx context.Context, conn *websocket.Conn, record *liveRecord) error {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		record.recordSetup(LiveMessage(data), "")
		if err := sendLive(ctx, conn, map[string]any{"setupComplete": map[string]any{}}); err != nil {
			return err
		}
		for {
			_, frame, err := conn.Read(ctx)
			if err != nil {
				return err
			}
			message := LiveMessage(frame)
			realtime, ok := LiveField(message, "realtimeInput").(map[string]any)
			if !ok {
				return nil
			}
			if audio, ok := LiveField(realtime, "audio").(map[string]any); ok {
				encoded := pyTextOrEmpty(LiveField(audio, "data"))
				chunk, err := base64.StdEncoding.DecodeString(encoded)
				if err != nil {
					return err
				}
				record.addChunk(chunk, pyTextOrEmpty(LiveField(audio, "mimeType")))
				continue
			}
			if LiveField(realtime, "audioStreamEnd") != nil {
				record.markEnd()
				break
			}
		}
		for _, utterance := range utterances {
			if err := sendLive(ctx, conn, map[string]any{"serverContent": map[string]any{
				"inputTranscription": utterance,
			}}); err != nil {
				return err
			}
		}
		return conn.Close(websocket.StatusNormalClosure, "")
	}
}

func sendLive(ctx context.Context, conn *websocket.Conn, payload map[string]any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, encoded)
}

// liveWAV writes a 16 kHz mono 16-bit clip of samples/2 zero bytes and returns
// its path.
func liveWAV(t *testing.T, samples int) string {
	t.Helper()
	audio := make([]byte, samples*2)
	header := make([]byte, 44)
	copy(header[0:4], "RIFF")
	binary.LittleEndian.PutUint32(header[4:8], uint32(36+len(audio)))
	copy(header[8:12], "WAVE")
	copy(header[12:16], "fmt ")
	binary.LittleEndian.PutUint32(header[16:20], 16)
	binary.LittleEndian.PutUint16(header[20:22], 1)
	binary.LittleEndian.PutUint16(header[22:24], 1)
	binary.LittleEndian.PutUint32(header[24:28], livePCMRate)
	binary.LittleEndian.PutUint32(header[28:32], livePCMRate*2)
	binary.LittleEndian.PutUint16(header[32:34], 2)
	binary.LittleEndian.PutUint16(header[34:36], 16)
	copy(header[36:40], "data")
	binary.LittleEndian.PutUint32(header[40:44], uint32(len(audio)))
	path := t.TempDir() + "/clip.wav"
	if err := os.WriteFile(path, append(header, audio...), 0o600); err != nil {
		t.Fatalf("write clip: %v", err)
	}
	return path
}

func liveProvider(baseURL string) Provider {
	return Provider{
		APIKey:          "live-test-key",
		BaseURL:         baseURL + "/v1beta",
		Model:           liveTestModel,
		ModelIsExplicit: true,
		Protocol:        "gemini",
	}
}

// TestLiveTranscriptionStreamsClip drives the whole transport the way
// TranscribeAudio does for a Live model: setup, 100 ms chunks, stream end, then
// the finalized turns.
func TestLiveTranscriptionStreamsClip(t *testing.T) {
	first := map[string]any{
		"text":         "第一句。",
		"startOffset":  "0s",
		"endOffset":    "0.2s",
		"languageCode": "cmn-Hans-CN",
	}
	second := map[string]any{"text": "第二句。", "startOffset": "0.2s", "endOffset": "0.4s", "languageCode": "cmn-Hans-CN"}
	server, record := startLiveServer(t, liveScript(first, second))

	// 6400 samples is 12.8 kB, exactly four 3200-byte chunks.
	path := liveWAV(t, 6400)
	reply, err := TranscribeAudio(context.Background(), http.DefaultClient, liveProvider(server.URL), path, "zh-TW")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}

	if text := pyTextOrEmpty(reply["text"]); text != "第一句。\n第二句。" {
		t.Fatalf("text = %q", text)
	}
	if language := pyTextOrEmpty(reply["language"]); language != "zh" {
		t.Fatalf("language = %q", language)
	}
	segments, ok := reply["segments"].([]map[string]any)
	if !ok || len(segments) != 2 {
		t.Fatalf("segments = %#v", reply["segments"])
	}
	if start, ok := segments[0]["start"].(float64); !ok || start != 0 {
		t.Fatalf("first segment start = %#v", segments[0]["start"])
	}
	if finish, ok := segments[1]["end"].(float64); !ok || finish <= 0 {
		t.Fatalf("last segment end = %#v", segments[1]["end"])
	}

	setup, ok := LiveField(record.setup, "setup").(map[string]any)
	if !ok {
		t.Fatalf("setup frame = %#v", record.setup)
	}
	if model := pyTextOrEmpty(LiveField(setup, "model")); model != "models/"+liveTestModel {
		t.Fatalf("setup model = %q", model)
	}
	modalities, _ := LiveField(LiveField(setup, "generationConfig"), "responseModalities").([]any)
	if len(modalities) != 1 || modalities[0] != "TEXT" {
		t.Fatalf("responseModalities = %#v", modalities)
	}
	codes, _ := LiveField(LiveField(setup, "inputAudioTranscription"), "languageCodes").([]any)
	// A BCP-47 tag passes through; only a bare name is mapped.
	if len(codes) != 1 || codes[0] != "zh-TW" {
		t.Fatalf("languageCodes = %#v", codes)
	}

	if len(record.chunks) != 4 {
		t.Fatalf("chunks = %d, want 4", len(record.chunks))
	}
	total := 0
	for index, chunk := range record.chunks {
		if len(chunk) != GeminiLiveChunkBytes {
			t.Fatalf("chunk %d = %d bytes", index, len(chunk))
		}
		total += len(chunk)
	}
	if total != 6400*2 {
		t.Fatalf("streamed %d bytes, want 12800", total)
	}
	if record.mime != "audio/pcm;rate=16000" {
		t.Fatalf("mimeType = %q", record.mime)
	}
	if !record.endSeen {
		t.Fatal("audioStreamEnd was never sent")
	}
	if !strings.HasPrefix(record.paths[0], "/") || !strings.HasSuffix(record.paths[0], GeminiLivePath) {
		t.Fatalf("live path = %q", record.paths[0])
	}
}

// TestLiveTranscriptionWithoutLanguage keeps the transcription block but sends
// no language, which is how a clip with no detected language reaches the API.
func TestLiveTranscriptionWithoutLanguage(t *testing.T) {
	server, record := startLiveServer(t, liveScript(map[string]any{"text": "只有一句。"}))
	reply, err := TranscribeAudio(context.Background(), http.DefaultClient, liveProvider(server.URL), liveWAV(t, 3200), "")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text := pyTextOrEmpty(reply["text"]); text != "只有一句。" {
		t.Fatalf("text = %q", text)
	}
	setup, _ := LiveField(record.setup, "setup").(map[string]any)
	transcription, ok := LiveField(setup, "inputAudioTranscription").(map[string]any)
	if !ok || len(transcription) != 0 {
		t.Fatalf("inputAudioTranscription = %#v", transcription)
	}
}

// TestLiveTranscriptionRetriesPrefixMount checks the handshake retry: a proxy
// that mounts the native API under a prefix answers 404 on the first candidate,
// and the next one is used.
func TestLiveTranscriptionRetriesPrefixMount(t *testing.T) {
	missing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		http.NotFound(w, request)
	}))
	t.Cleanup(missing.Close)
	server, record := startLiveServer(t, liveScript(map[string]any{"text": "前綴重試。"}))

	provider := Provider{APIKey: "live-test-key", Model: liveTestModel}
	reply, err := geminiLiveTranscribe(context.Background(), provider, liveWAV(t, 3200), "", []string{missing.URL, server.URL})
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text := pyTextOrEmpty(reply["text"]); text != "前綴重試。" {
		t.Fatalf("text = %q", text)
	}
	if len(record.paths) != 1 {
		t.Fatalf("accepted server saw %d sessions", len(record.paths))
	}
}

// TestLiveTranscriptionHandshakeStatus keeps a provider status readable and the
// key out of the message.
func TestLiveTranscriptionHandshakeStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("API key not valid: live-test-key"))
	}))
	t.Cleanup(server.Close)

	_, err := TranscribeAudio(context.Background(), http.DefaultClient, liveProvider(server.URL), liveWAV(t, 3200), "")
	if err == nil {
		t.Fatal("expected a handshake failure")
	}
	message := err.Error()
	if !strings.Contains(message, "401") {
		t.Fatalf("message = %q", message)
	}
	if strings.Contains(message, "live-test-key") {
		t.Fatalf("message leaks the key: %q", message)
	}
}

// TestLiveTranscriptionEmptySession reports a session that closes without any
// text, which is what a silent clip looks like.
func TestLiveTranscriptionEmptySession(t *testing.T) {
	server, _ := startLiveServer(t, liveScript())
	reply, err := TranscribeAudio(context.Background(), http.DefaultClient, liveProvider(server.URL), liveWAV(t, 3200), "")
	if err != nil || textOf(reply["text"]) != "" {
		t.Fatalf("a clip of silence must be an empty transcript, got %v, %v", reply, err)
	}
}

// TestLiveTranscriptionDroppedConnection reports an unclean close mid-session.
func TestLiveTranscriptionDroppedConnection(t *testing.T) {
	server, _ := startLiveServer(t, func(ctx context.Context, conn *websocket.Conn, _ *liveRecord) error {
		if _, _, err := conn.Read(ctx); err != nil {
			return err
		}
		if err := sendLive(ctx, conn, map[string]any{"setupComplete": map[string]any{}}); err != nil {
			return err
		}
		_, _, err := conn.Read(ctx)
		conn.CloseNow()
		return err
	})
	_, err := TranscribeAudio(context.Background(), http.DefaultClient, liveProvider(server.URL), liveWAV(t, 3200), "")
	if err == nil || !strings.Contains(err.Error(), "連線中斷") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "live-test-key") {
		t.Fatalf("err leaks the key: %v", err)
	}
}

// TestLiveProviderErrorFrame surfaces a provider error frame sent mid-session.
func TestLiveProviderErrorFrame(t *testing.T) {
	server, _ := startLiveServer(t, func(ctx context.Context, conn *websocket.Conn, _ *liveRecord) error {
		if _, _, err := conn.Read(ctx); err != nil {
			return err
		}
		if err := sendLive(ctx, conn, map[string]any{"setupComplete": map[string]any{}}); err != nil {
			return err
		}
		if _, _, err := conn.Read(ctx); err != nil {
			return err
		}
		if err := sendLive(ctx, conn, map[string]any{"error": map[string]any{
			"message": "quota exceeded for live-test-key",
		}}); err != nil {
			return err
		}
		return conn.Close(websocket.StatusNormalClosure, "")
	})
	_, err := TranscribeAudio(context.Background(), http.DefaultClient, liveProvider(server.URL), liveWAV(t, 3200), "")
	if err == nil || !strings.Contains(err.Error(), "quota exceeded") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "live-test-key") {
		t.Fatalf("err leaks the key: %v", err)
	}
}

// TestReadLiveWAV accepts only the format the Live API takes without FFmpeg.
func TestReadLiveWAV(t *testing.T) {
	accepted := liveWAV(t, 800)
	pcm, ok := readLiveWAV(accepted)
	if !ok || len(pcm) != 1600 {
		t.Fatalf("16 kHz mono = %d bytes, ok = %v", len(pcm), ok)
	}

	rejected := map[string]func(header []byte){
		"stereo": func(header []byte) { binary.LittleEndian.PutUint16(header[22:24], 2) },
		"8 kHz":  func(header []byte) { binary.LittleEndian.PutUint32(header[24:28], 8000) },
		"24-bit": func(header []byte) { binary.LittleEndian.PutUint16(header[34:36], 24) },
		"float":  func(header []byte) { binary.LittleEndian.PutUint16(header[20:22], 3) },
		"not RIFF": func(header []byte) {
			copy(header[0:4], "OggS")
		},
	}
	base, err := os.ReadFile(accepted)
	if err != nil {
		t.Fatalf("read clip: %v", err)
	}
	for name, mutate := range rejected {
		header := append([]byte(nil), base...)
		mutate(header)
		path := t.TempDir() + "/clip.wav"
		if err := os.WriteFile(path, header, 0o600); err != nil {
			t.Fatalf("write %s clip: %v", name, err)
		}
		if _, ok := readLiveWAV(path); ok {
			t.Fatalf("%s clip was accepted", name)
		}
	}

	if _, ok := readLiveWAV(t.TempDir() + "/missing.wav"); ok {
		t.Fatal("missing file was accepted")
	}
}
