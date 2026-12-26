package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/downloader"
)

func TestLocalVideoURL(t *testing.T) {
	for _, raw := range []string{"https://youtu.be/DTi8wZ1a1TA?si=test", "https://www.youtube.com/watch?v=DTi8wZ1a1TA&list=123", "https://m.youtube.com/shorts/DTi8wZ1a1TA", "https://www.youtube.com/live/DTi8wZ1a1TA?t=15"} {
		if got := videoURL(raw); got != "https://www.youtube.com/watch?v=DTi8wZ1a1TA" {
			t.Errorf("canonical: %s", got)
		}
	}
	for _, raw := range []string{"https://other.example/watch?v=DTi8wZ1a1TA", "https://youtube.com.evil.test/watch?v=DTi8wZ1a1TA", "file:///etc/passwd", "http://127.0.0.1:1234", "https://youtube.com/watch?v=bad", "https://www.youtube.com/playlist?list=123", "https://user@youtube.com/watch?v=DTi8wZ1a1TA", "https://youtube.com:444/watch?v=DTi8wZ1a1TA"} {
		if videoURL(raw) != "" {
			t.Errorf("accepted %s", raw)
		}
	}
}

// Real source test is opt-in. It never signs in, uploads, or creates a job.
func TestLocalYouTubeLive(t *testing.T) {
	if os.Getenv("VIDORA_TEST_PUBLIC_VIDEO") != "1" {
		t.Skip("manual smoke test")
	}
	fetcher := &downloader.Fetcher{Logf: t.Logf}
	target := videoURL("https://youtu.be/DTi8wZ1a1TA")
	edges, err := fetcher.SourceResolutions(t.Context(), target)
	if err != nil || len(edges) == 0 {
		t.Fatalf("resolutions=%v err=%v", edges, err)
	}
	t.Log("resolutions", edges)
	result, err := download(t.Context(), fetcher, target, t.TempDir(), edges[0], 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	info, err := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-show_entries", "stream=codec_name,width,height:format=duration,size", "-of", "compact", result.Path).CombinedOutput()
	t.Log(string(info))
	if err != nil || !strings.Contains(string(info), "width=") {
		t.Fatal("probe failed")
	}
	if err := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-xerror", "-i", result.Path, "-map", "0:v", "-map", "0:a", "-f", "null", "-").Run(); err != nil {
		t.Fatal(err)
	}
}

type fakeVideo struct {
	extractor
	calls int
	path  string
	limit int64
	edge  int
	fail  error
}

func (f *fakeVideo) SourceResolutions(context.Context, string) ([]int, error) {
	f.calls++
	return []int{1080, 360}, f.fail
}

func (f *fakeVideo) DownloadAtShortEdge(_ context.Context, _ string, dir string, limit, _ int64, edge int) (*downloader.Result, error) {
	f.calls++
	f.limit, f.edge = limit, edge
	f.path = filepath.Join(dir, "clip.mp4")
	return &downloader.Result{Title: "課程", Path: f.path}, os.WriteFile(f.path, []byte("video"), 0600)
}

func TestBridge(t *testing.T) {
	const origin = "https://vidora.example"
	const video = `{"url":"https://youtu.be/DTi8wZ1a1TA","edge":1080,"limit":1234}`
	fake := &fakeVideo{}
	handler := newBridge(origin, fake)
	send := func(method, host, site, path, body, contentType string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		r.Header.Set("Origin", site)
		r.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	const action = "/v1/download"
	const jsonType = "application/json"
	for _, w := range []*httptest.ResponseRecorder{
		send("POST", address, "https://other.example", action, video, jsonType),
		send("POST", address, "", action, video, jsonType),
		send("POST", "other.example", origin, action, video, jsonType),
		send("GET", address, origin, action, video, jsonType),
		send("POST", address, origin, action, video, "text/plain"),
		send("POST", address, origin, action, video+video, jsonType),
		send("POST", address, origin, action, `{"url":"https://other.example/"}`, jsonType),
		send("POST", address, origin, action, strings.Repeat(" ", 4200)+video, jsonType),
	} {
		if w.Code < 400 || fake.calls != 0 {
			t.Fatalf("unexpected result %d, calls %d", w.Code, fake.calls)
		}
	}
	preflight := send("OPTIONS", address, origin, action, "", "")
	if preflight.Code != 204 || preflight.Header().Get("Access-Control-Allow-Origin") != origin || fake.calls != 0 {
		t.Fatal("bad CORS preflight")
	}
	q := send("POST", address, origin, "/v1/resolutions", video, jsonType)
	if q.Code != 200 || !strings.Contains(q.Body.String(), "[1080,360]") {
		t.Fatal("bad resolution response")
	}
	w := send("POST", address, origin, action, video, jsonType)
	if w.Code != http.StatusOK || w.Body.String() != "video" || fake.limit != 1234 || fake.edge != 1080 || w.Header().Get("Content-Type") != "video/mp4" || w.Header().Get("X-Vidora-Filename") != "%E8%AA%B2%E7%A8%8B.mp4" {
		t.Fatalf("bad response: %v", w)
	}
	if _, err := os.Stat(fake.path); !os.IsNotExist(err) {
		t.Fatal("temporary file left behind")
	}
	fake.fail = downloader.ErrYouTubeVerification
	q = send("POST", address, origin, "/v1/resolutions", video, jsonType)
	if q.Code != 422 || q.Header().Get("X-Vidora-Error") != "verification" {
		t.Fatal("expected challenge")
	}
}

func TestOrigin(t *testing.T) {
	for _, v := range []string{"*", "http://example.com", "https://name@example.com", "https://example.com/workspace", "https://example.com?key=value", "null", "https://"} {
		if validOrigin(v) {
			t.Errorf("accepted %s", v)
		}
	}
	if !validOrigin("https://vidora.example:8443") {
		t.Error("expected HTTPS origin")
	}
}
