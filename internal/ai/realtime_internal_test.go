package ai

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// maiTestModel is the deployment name a MAI transcription job selects.
const maiTestModel = "MAI-Transcribe-2-Streaming"

// maiRecord is what the fake MAI Realtime API saw, so a test can assert the
// client spoke the protocol the provider documents.
type maiRecord struct {
	mutex   sync.Mutex
	path    string
	query   string
	apiKey  string
	setup   map[string]any
	chunks  [][]byte
	commits int
}

func (r *maiRecord) recordRequest(request *http.Request) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.path = request.URL.Path
	r.query = request.URL.RawQuery
	r.apiKey = request.Header.Get("api-key")
}

func (r *maiRecord) recordSetup(setup map[string]any) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.setup = setup
}

func (r *maiRecord) addChunk(chunk []byte) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.chunks = append(r.chunks, chunk)
}

func (r *maiRecord) markCommit() {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.commits++
}

// startMAIServer runs a fake MAI Realtime API whose session is scripted by
// handler.
func startMAIServer(t *testing.T, handler func(ctx context.Context, conn *websocket.Conn, record *maiRecord) error) (*httptest.Server, *maiRecord) {
	t.Helper()
	record := &maiRecord{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		record.recordRequest(request)
		conn, err := websocket.Accept(w, request, nil)
		if err != nil {
			t.Logf("accept %s %s: %v", request.Method, request.URL.Path, err)
			return
		}
		defer func() { _ = conn.CloseNow() }()
		ctx, cancel := context.WithTimeout(request.Context(), 20*time.Second)
		defer cancel()
		if err := handler(ctx, conn, record); err != nil {
			t.Logf("fake MAI API: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	return server, record
}

// maiScript is the stock session: the handshake, then one completed transcript
// per commit, closing cleanly once the script is spent.
func maiScript(transcripts ...string) func(ctx context.Context, conn *websocket.Conn, record *maiRecord) error {
	return func(ctx context.Context, conn *websocket.Conn, record *maiRecord) error {
		if err := sendLive(ctx, conn, map[string]any{"type": "session.created"}); err != nil {
			return err
		}
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		record.recordSetup(LiveMessage(data))
		if err := sendLive(ctx, conn, map[string]any{"type": "session.updated"}); err != nil {
			return err
		}
		next := 0
		for {
			_, frame, err := conn.Read(ctx)
			if err != nil {
				return err
			}
			message := LiveMessage(frame)
			event := pyTextOrEmpty(LiveField(message, "type"))
			switch {
			case event == "input_audio_buffer.append":
				chunk, err := base64.StdEncoding.DecodeString(pyTextOrEmpty(LiveField(message, "audio")))
				if err != nil {
					return err
				}
				record.addChunk(chunk)
			case event == "input_audio_buffer.commit":
				record.markCommit()
				if err := sendLive(ctx, conn, map[string]any{"type": "input_audio_buffer.committed"}); err != nil {
					return err
				}
				if next < len(transcripts) {
					if err := sendLive(ctx, conn, map[string]any{
						"type":       "conversation.item.input_audio_transcription.completed",
						"transcript": transcripts[next],
					}); err != nil {
						return err
					}
					next++
				}
				if next >= len(transcripts) {
					return conn.Close(websocket.StatusNormalClosure, "")
				}
			}
		}
	}
}

// maiWAV writes a 16 kHz mono 16-bit clip of 100 ms frames; a voiced frame
// carries a tone over the silence floor and a silent one is zero.
func maiWAV(t *testing.T, layout []bool) string {
	t.Helper()
	audio := make([]byte, 0, len(layout)*MAIChunkBytes)
	for _, voiced := range layout {
		frame := make([]byte, MAIChunkBytes)
		if voiced {
			for index := 0; index < MAIChunkBytes; index += 2 {
				binary.LittleEndian.PutUint16(frame[index:index+2], uint16(3000))
			}
		}
		audio = append(audio, frame...)
	}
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
	path := t.TempDir() + "/mai-clip.wav"
	if err := os.WriteFile(path, append(header, audio...), 0o600); err != nil {
		t.Fatalf("write clip: %v", err)
	}
	return path
}

func maiFrames(count int, voiced bool) []bool {
	layout := make([]bool, count)
	for index := range layout {
		layout[index] = voiced
	}
	return layout
}

func maiProvider(baseURL string) Provider {
	return Provider{
		APIKey:          "mai-test-key",
		BaseURL:         baseURL,
		Model:           maiTestModel,
		ModelIsExplicit: true,
	}
}

// TestMAIRealtimeStreamsClip drives the whole transport the way TranscribeAudio
// does for an MAI model: handshake, 100 ms frames, a commit at the pause and at
// the end, then the completed transcripts.
func TestMAIRealtimeStreamsClip(t *testing.T) {
	server, record := startMAIServer(t, maiScript("第一句。", "第二句。"))

	// 1.0 s of speech, a 0.5 s pause and 1.0 s more: the pause commits the
	// first utterance and the end commits the second.
	layout := append(append(maiFrames(10, true), maiFrames(5, false)...), maiFrames(10, true)...)
	var observed map[string]any
	reply, err := TranscribeAudioWithObserver(context.Background(), http.DefaultClient, maiProvider(server.URL),
		maiWAV(t, layout), "zh-TW", func(response map[string]any) { observed = response })
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}

	if text := pyTextOrEmpty(reply["text"]); text != "第一句。\n第二句。" {
		t.Fatalf("text = %q", text)
	}
	if text := pyTextOrEmpty(observed["text"]); text != "第一句。\n第二句。" {
		t.Fatalf("observed response text = %q", text)
	}
	if language := pyTextOrEmpty(reply["language"]); language != "zh" {
		t.Fatalf("language = %q", language)
	}
	segments, ok := reply["segments"].([]map[string]any)
	if !ok || len(segments) != 2 {
		t.Fatalf("segments = %#v", reply["segments"])
	}
	if start := segments[0]["start"]; start != 0.0 {
		t.Fatalf("first segment start = %#v", start)
	}
	if finish := segments[0]["end"]; finish != 1.0 {
		t.Fatalf("first segment end = %#v", finish)
	}
	if start := segments[1]["start"]; start != 1.5 {
		t.Fatalf("second segment start = %#v", start)
	}
	if finish := segments[1]["end"]; finish != 2.5 {
		t.Fatalf("second segment end = %#v", finish)
	}

	if record.path != MAIRealtimePath {
		t.Fatalf("path = %q", record.path)
	}
	if record.query != "intent=transcription" {
		t.Fatalf("query = %q", record.query)
	}
	if record.apiKey != "mai-test-key" {
		t.Fatalf("api-key header = %q", record.apiKey)
	}
	session, ok := LiveField(record.setup, "session").(map[string]any)
	if !ok || pyTextOrEmpty(LiveField(record.setup, "type")) != "session.update" {
		t.Fatalf("setup frame = %#v", record.setup)
	}
	if kind := pyTextOrEmpty(LiveField(session, "type")); kind != "transcription" {
		t.Fatalf("session type = %q", kind)
	}
	input, _ := LiveField(LiveField(session, "audio"), "input").(map[string]any)
	format, _ := LiveField(input, "format").(map[string]any)
	if kind := pyTextOrEmpty(LiveField(format, "type")); kind != "audio/pcm" {
		t.Fatalf("format type = %q", kind)
	}
	if rate, _ := floatOrZero(LiveField(format, "rate")); rate != livePCMRate {
		t.Fatalf("format rate = %v", rate)
	}
	transcription, _ := LiveField(input, "transcription").(map[string]any)
	if model := pyTextOrEmpty(LiveField(transcription, "model")); model != maiTestModel {
		t.Fatalf("transcription model = %q", model)
	}
	// A BCP-47 tag collapses to the code the MAI model accepts.
	if code := pyTextOrEmpty(LiveField(transcription, "language")); code != "zh" {
		t.Fatalf("transcription language = %q", code)
	}
	for _, name := range []string{"turn_detection", "noise_reduction"} {
		value, present := input[name]
		if !present || value != nil {
			t.Fatalf("%s = %#v (present %v)", name, value, present)
		}
	}

	if len(record.chunks) != 25 {
		t.Fatalf("chunks = %d, want 25", len(record.chunks))
	}
	for index, chunk := range record.chunks {
		if len(chunk) != MAIChunkBytes {
			t.Fatalf("chunk %d = %d bytes", index, len(chunk))
		}
	}
	if record.commits != 2 {
		t.Fatalf("commits = %d, want 2", record.commits)
	}
}

// TestMAIRealtimeAutoLanguage keeps the model but sends no language, which is
// how a clip with no detected language reaches the API.
func TestMAIRealtimeAutoLanguage(t *testing.T) {
	server, record := startMAIServer(t, maiScript("只有一句。"))
	reply, err := TranscribeAudio(context.Background(), http.DefaultClient, maiProvider(server.URL), maiWAV(t, maiFrames(2, true)), "")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text := pyTextOrEmpty(reply["text"]); text != "只有一句。" {
		t.Fatalf("text = %q", text)
	}
	if language := pyTextOrEmpty(reply["language"]); language != "" {
		t.Fatalf("language = %q", language)
	}
	session, _ := LiveField(record.setup, "session").(map[string]any)
	input, _ := LiveField(LiveField(session, "audio"), "input").(map[string]any)
	transcription, ok := LiveField(input, "transcription").(map[string]any)
	if !ok {
		t.Fatalf("transcription = %#v", input)
	}
	if value, present := transcription["language"]; present {
		t.Fatalf("language = %#v, want absent", value)
	}
	if model := pyTextOrEmpty(LiveField(transcription, "model")); model != maiTestModel {
		t.Fatalf("model = %q", model)
	}
}

// TestMAIRealtimeDeltaFallback keeps the delta events verbatim and falls back
// to them when a completed transcript arrives empty; an intermediate suffix is
// a partial hypothesis and never lands in the text.
func TestMAIRealtimeDeltaFallback(t *testing.T) {
	server, record := startMAIServer(t, func(ctx context.Context, conn *websocket.Conn, record *maiRecord) error {
		if err := sendLive(ctx, conn, map[string]any{"type": "session.created"}); err != nil {
			return err
		}
		if _, _, err := conn.Read(ctx); err != nil {
			return err
		}
		if err := sendLive(ctx, conn, map[string]any{"type": "session.updated"}); err != nil {
			return err
		}
		appends, commits := 0, 0
		for {
			_, frame, err := conn.Read(ctx)
			if err != nil {
				return err
			}
			message := LiveMessage(frame)
			event := pyTextOrEmpty(LiveField(message, "type"))
			switch {
			case event == "input_audio_buffer.append":
				appends++
				switch appends {
				case 1:
					err = sendLive(ctx, conn, map[string]any{
						"type": "conversation.item.input_audio_transcription.delta", "delta": "Hello"})
				case 2:
					if err = sendLive(ctx, conn, map[string]any{
						"type": "conversation.item.input_audio_transcription.intermediate", "intermediate": " world"}); err == nil {
						err = sendLive(ctx, conn, map[string]any{
							"type": "conversation.item.input_audio_transcription.delta", "delta": " there!"})
					}
				}
				if err != nil {
					return err
				}
			case event == "input_audio_buffer.commit":
				record.markCommit()
				commits++
				if err := sendLive(ctx, conn, map[string]any{"type": "input_audio_buffer.committed"}); err != nil {
					return err
				}
				if commits == 1 {
					err = sendLive(ctx, conn, map[string]any{
						"type": "conversation.item.input_audio_transcription.completed", "transcript": "Hello there!"})
				} else {
					if err = sendLive(ctx, conn, map[string]any{
						"type": "conversation.item.input_audio_transcription.delta", "delta": "Tail text"}); err == nil {
						err = sendLive(ctx, conn, map[string]any{
							"type": "conversation.item.input_audio_transcription.completed", "transcript": ""})
					}
					if err == nil {
						err = conn.Close(websocket.StatusNormalClosure, "")
					}
					return err
				}
				if err != nil {
					return err
				}
			}
		}
	})

	layout := append(append(maiFrames(2, true), maiFrames(5, false)...), maiFrames(2, true)...)
	reply, err := TranscribeAudio(context.Background(), http.DefaultClient, maiProvider(server.URL), maiWAV(t, layout), "")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text := pyTextOrEmpty(reply["text"]); text != "Hello there!\nTail text" {
		t.Fatalf("text = %q", text)
	}
	if record.commits != 2 {
		t.Fatalf("commits = %d, want 2", record.commits)
	}
}

// TestMAIRealtimeForcedCommit bounds a run without pauses: eight seconds of
// continuous speech commit on the span bound and the times split there.
func TestMAIRealtimeForcedCommit(t *testing.T) {
	server, record := startMAIServer(t, maiScript("一二三四五六七八九十十一二三四五六七八九十", "後段。"))

	reply, err := TranscribeAudio(context.Background(), http.DefaultClient, maiProvider(server.URL), maiWAV(t, maiFrames(90, true)), "")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text := pyTextOrEmpty(reply["text"]); text != "一二三四五六七八九十十一二三四五六七八九十\n後段。" {
		t.Fatalf("text = %q", text)
	}
	segments, ok := reply["segments"].([]map[string]any)
	if !ok || len(segments) != 3 {
		t.Fatalf("segments = %#v", reply["segments"])
	}
	// The first utterance fills the eight-second span in bounded cues and the
	// second starts exactly at the forced commit.
	if start := segments[0]["start"]; start != 0.0 {
		t.Fatalf("first segment start = %#v", start)
	}
	if finish := segments[1]["end"]; finish != 8.0 {
		t.Fatalf("span boundary end = %#v", finish)
	}
	if start := segments[2]["start"]; start != 8.0 {
		t.Fatalf("second segment start = %#v", start)
	}
	if finish := segments[2]["end"]; finish != 9.0 {
		t.Fatalf("second segment end = %#v", finish)
	}
	if record.commits != 2 {
		t.Fatalf("commits = %d, want 2", record.commits)
	}
}

// TestMAIRealtimeRetriesRootPath checks the handshake retry: a proxy mounted
// under a prefix answers 404 on the mounted candidate and the documented root
// path is used next.
func TestMAIRealtimeRetriesRootPath(t *testing.T) {
	record := &maiRecord{}
	script := maiScript("前綴重試。")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path != MAIRealtimePath {
			http.NotFound(w, request)
			return
		}
		record.recordRequest(request)
		conn, err := websocket.Accept(w, request, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		ctx, cancel := context.WithTimeout(request.Context(), 20*time.Second)
		defer cancel()
		if err := script(ctx, conn, record); err != nil {
			t.Logf("fake MAI API: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	reply, err := TranscribeAudio(context.Background(), http.DefaultClient, maiProvider(server.URL+"/mount"), maiWAV(t, maiFrames(2, true)), "")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text := pyTextOrEmpty(reply["text"]); text != "前綴重試。" {
		t.Fatalf("text = %q", text)
	}
	if record.path != MAIRealtimePath {
		t.Fatalf("path = %q", record.path)
	}
}

// TestMAIRealtimeHandshakeStatus keeps a provider status readable and the key
// out of the message.
func TestMAIRealtimeHandshakeStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("API key not valid: mai-test-key"))
	}))
	t.Cleanup(server.Close)

	_, err := TranscribeAudio(context.Background(), http.DefaultClient, maiProvider(server.URL), maiWAV(t, maiFrames(2, true)), "")
	if err == nil {
		t.Fatal("expected a handshake failure")
	}
	message := err.Error()
	if !strings.Contains(message, "401") {
		t.Fatalf("message = %q", message)
	}
	if !strings.Contains(message, "API Key") {
		t.Fatalf("message = %q", message)
	}
	if strings.Contains(message, "mai-test-key") {
		t.Fatalf("message leaks the key: %q", message)
	}
}

// TestMAIRealtimeEmptySession reports a session that closes without any text,
// which is what a silent clip looks like.
func TestMAIRealtimeEmptySession(t *testing.T) {
	server, _ := startMAIServer(t, maiScript())
	var observed map[string]any
	reply, err := TranscribeAudioWithObserver(context.Background(), http.DefaultClient, maiProvider(server.URL),
		maiWAV(t, maiFrames(2, true)), "", func(response map[string]any) { observed = response })
	if err != nil || textOf(reply["text"]) != "" {
		t.Fatalf("a clip of silence must be an empty transcript, got %v, %v", reply, err)
	}
	if observed == nil || pyTextOrEmpty(observed["text"]) != "" || len(observed) == 0 {
		t.Fatalf("observed empty-session response = %#v, want an explicit empty transcript", observed)
	}
}

// TestMAIRealtimeProviderErrorFrame surfaces a provider error frame sent
// mid-session.
func TestMAIRealtimeProviderErrorFrame(t *testing.T) {
	server, _ := startMAIServer(t, func(ctx context.Context, conn *websocket.Conn, _ *maiRecord) error {
		if err := sendLive(ctx, conn, map[string]any{"type": "session.created"}); err != nil {
			return err
		}
		if _, _, err := conn.Read(ctx); err != nil {
			return err
		}
		if err := sendLive(ctx, conn, map[string]any{"type": "session.updated"}); err != nil {
			return err
		}
		if _, _, err := conn.Read(ctx); err != nil {
			return err
		}
		if err := sendLive(ctx, conn, map[string]any{"type": "error", "error": map[string]any{
			"message": "quota exceeded for mai-test-key",
		}}); err != nil {
			return err
		}
		return conn.Close(websocket.StatusNormalClosure, "")
	})
	_, err := TranscribeAudio(context.Background(), http.DefaultClient, maiProvider(server.URL), maiWAV(t, maiFrames(2, true)), "")
	if err == nil || !strings.Contains(err.Error(), "quota exceeded") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "mai-test-key") {
		t.Fatalf("err leaks the key: %v", err)
	}
}

// TestMAIRealtimeDroppedConnection reports an unclean close mid-session.
func TestMAIRealtimeDroppedConnection(t *testing.T) {
	server, _ := startMAIServer(t, func(ctx context.Context, conn *websocket.Conn, _ *maiRecord) error {
		if err := sendLive(ctx, conn, map[string]any{"type": "session.created"}); err != nil {
			return err
		}
		if _, _, err := conn.Read(ctx); err != nil {
			return err
		}
		if err := sendLive(ctx, conn, map[string]any{"type": "session.updated"}); err != nil {
			return err
		}
		_, _, err := conn.Read(ctx)
		conn.CloseNow()
		return err
	})
	_, err := TranscribeAudio(context.Background(), http.DefaultClient, maiProvider(server.URL), maiWAV(t, maiFrames(2, true)), "")
	if err == nil || !strings.Contains(err.Error(), "連線中斷") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "mai-test-key") {
		t.Fatalf("err leaks the key: %v", err)
	}
}

// TestMAIRealtimeUnsupportedLanguage rejects a language outside the model's
// list before anything is sent.
func TestMAIRealtimeUnsupportedLanguage(t *testing.T) {
	_, err := TranscribeAudio(context.Background(), http.DefaultClient,
		maiProvider("http://unused.test"), maiWAV(t, maiFrames(2, true)), "xx")
	if err == nil || !strings.Contains(err.Error(), "不支援語言") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "xx") {
		t.Fatalf("err = %v", err)
	}
}

// maiTone is 16-bit audio in which every tenth of a second has its own peak.
func maiTone(peaks ...int) []byte {
	pcm := make([]byte, 0, len(peaks)*MAIChunkBytes)
	for _, peak := range peaks {
		for index := 0; index < MAIChunkBytes/2; index++ {
			sample := int16(peak)
			if index%2 == 1 {
				sample = -sample
			}
			pcm = binary.LittleEndian.AppendUint16(pcm, uint16(sample))
		}
	}
	return pcm
}

// The room noise has negative samples too, and a quiet recording has pauses and
// speech like a loud one.
func TestMAIPausesFollowTheRecording(t *testing.T) {
	for name, tc := range map[string]struct{ room, voice int }{
		"loud":            {room: 60, voice: 9000},
		"quiet":           {room: 12, voice: 300},
		"noisy":           {room: 500, voice: 9000},
		"digital silence": {room: 0, voice: 120},
	} {
		peaks := []int{}
		for second := range 12 {
			for range 10 {
				if second%3 == 2 {
					peaks = append(peaks, tc.room)
				} else {
					peaks = append(peaks, tc.voice)
				}
			}
		}
		pcm := maiTone(peaks...)
		silence := maiSilencePeak(pcm)
		if maiPeak(maiTone(tc.room)) > silence {
			t.Errorf("%s: a pause at %d counts as a voice above %d", name, tc.room, silence)
		}
		if maiPeak(maiTone(tc.voice)) <= silence {
			t.Errorf("%s: a voice at %d counts as a pause below %d", name, tc.voice, silence)
		}
	}
	if silence := maiSilencePeak(maiTone(9000, 9000, 9000)); silence != MAISilencePeak {
		t.Errorf("without a pause the limit is %d", silence)
	}
}
