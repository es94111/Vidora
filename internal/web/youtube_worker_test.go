package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/downloader"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/speech"
)

func TestYouTubeWorkerImport(t *testing.T) {
	if !speech.HasFFmpeg() || !speech.HasFFprobe() {
		t.Skip("requires ffmpeg and ffprobe")
	}
	server, manager := uploadTestServer(t)
	server.importGuardOverride = &downloader.Guard{Resolve: func(context.Context, string) ([]string, error) { return []string{"93.184.216.34"}, nil }}
	cookie := signedIn(t, manager, adminTestStaff)
	url := "https://youtu.be/DTi8wZ1a1TA?si=private"
	if server.workerTarget(url) != "" {
		t.Fatal("worker must be opt in")
	}
	aiStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("download-only should never reach the AI service")
		w.WriteHeader(400)
	}))
	defer aiStub.Close()
	server.environment = map[string]string{"VIDORA_YOUTUBE_WORKER": "1", "VIDORA_CHAT_API_KEY": "unit-test-placeholder", "VIDORA_CHAT_BASE_URL": aiStub.URL}
	if !server.autoProcessReady(t.Context()) {
		t.Fatal("test must simulate an AI-enabled workspace")
	}
	if server.workerTarget("https://example.org/watch?v=DTi8wZ1a1TA") != "" {
		t.Fatal("unexpected source")
	}
	clip := filepath.Join(t.TempDir(), "clip.mp4")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=black:s=1280x720:d=0.2", "-pix_fmt", "yuv420p", "-c:v", "libx264", clip).CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, out)
	}
	content, err := os.ReadFile(clip)
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	server.youtubeTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var in struct {
			URL   string
			Edge  int
			Limit int64
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			return nil, err
		}
		if in.URL != "https://www.youtube.com/watch?v=DTi8wZ1a1TA" || r.URL.Host != "vidora-youtube:17644" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			return nil, errors.New("untrusted worker input")
		}
		calls = append(calls, r.URL.Path)
		if r.URL.Path == "/v1/resolutions" {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"resolutions":[720]}`))}, nil
		}
		if in.Edge != 720 || in.Limit <= 0 || r.URL.Path != "/v1/download" {
			return nil, errors.New("invalid selection")
		}
		return &http.Response{StatusCode: 200, ContentLength: int64(len(content)), Header: http.Header{"Content-Type": {"video/mp4"}, "X-Vidora-Filename": {"Lesson.mp4"}}, Body: io.NopCloser(bytes.NewReader(content))}, nil
	})
	const path = "/api/videos/import-url"
	post := func(route string, body map[string]any) map[string]any {
		w := adminRequest(t, server, http.MethodPost, path+route, cookie, "application/json", body)
		if w.Code != 200 && w.Code != 202 {
			t.Fatalf("import %d %s", w.Code, w.Body)
		}
		return decodeJSON(t, w)
	}
	lookup := post("/resolutions", map[string]any{"url": url})
	if numberOf(lookup["resolutions"].([]any)[0]) != 720 {
		t.Fatal("wrong resolution")
	}
	response := post("", map[string]any{"url": url, "download_short_edge": 720, "auto_process": false})
	job := response["job"].(map[string]any)
	if job["auto_process"] != false {
		t.Fatal("AI must stay disabled")
	}
	service := jobs.NewService(server.store, 1, 30, 1, nil)
	service.Register("pipeline", server.runVideoJob)
	finished, err := service.RunJob(t.Context(), textOf(job["id"]))
	if err != nil || finished["status"] != "completed" || strings.Join(calls, ",") != "/v1/resolutions,/v1/download" {
		t.Fatalf("worker import: %v, %v %v", err, finished, calls)
	}
	video, err := server.store.GetVideo(t.Context(), textOf(response["video"].(map[string]any)["id"]), nil)
	if err != nil || textOf(video["title"]) != "Lesson" || textOf(video["media_key"]) == "" {
		t.Fatalf("missing imported video: %v", err)
	}
}

func TestYouTubeWorkerResponseChecks(t *testing.T) {
	for _, tc := range []struct {
		code   int
		name   string
		length int64
		want   error
	}{
		{302, "test.mp4", 1, errWorkerUnavailable}, {409, "test.mp4", 1, errWorkerBusy}, {422, "test.mp4", 1, downloader.ErrYouTubeVerification},
		{200, "..%2fclip.mp4", 1, errWorkerResponse}, {200, "test.mp4", 2, errWorkerResponse}, {200, "test.mp4", -1, errWorkerResponse}, {200, "test.exe", 1, errWorkerResponse},
	} {
		s := &Server{youtubeTransport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.code, ContentLength: tc.length, Header: http.Header{"Content-Type": {"video/mp4"}, "X-Vidora-Filename": {tc.name}, "X-Vidora-Error": {"verification"}}, Body: io.NopCloser(strings.NewReader("a"))}, nil
		})}
		if _, err := s.workerDownload(t.Context(), "https://youtu.be/DTi8wZ1a1TA", t.TempDir(), 10, 720, ""); !errors.Is(err, tc.want) {
			t.Errorf("response %d %q: %v", tc.code, tc.name, err)
		}
	}
}
