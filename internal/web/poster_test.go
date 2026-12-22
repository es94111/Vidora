package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/media"
)

func TestLibraryPosters(t *testing.T) {
	fixture := newShareServer(t)
	fixture.server.posters = media.NewPosterCache(fixture.server.mediaStorage(), filepath.Join(fixture.root, "posters"))
	cookies := fixture.cookie()
	videoID := fixture.seedVideo()
	fixture.storeOriginal(shareTestOwner + "/clip.mp4")
	list := func() map[string]any {
		t.Helper()
		var body struct{ Videos []map[string]any }
		response := fixture.do(http.MethodGet, "/api/videos", "", cookies)
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || len(body.Videos) != 1 {
			t.Fatalf("videos = %s (%v)", response.Body, err)
		}
		return body.Videos[0]
	}

	// Nothing is known about the picture until the length is.
	if got := list()["poster_url"]; got != "" {
		t.Fatalf("poster before probing = %v", got)
	}
	if got := fixture.do(http.MethodGet, "/media/"+videoID+"/poster.jpg", "", cookies); got.Code != http.StatusNotFound {
		t.Fatalf("poster before probing = %d", got.Code)
	}
	if _, err := fixture.handle.Exec("UPDATE videos SET duration_ms = 60000 WHERE id = ?", videoID); err != nil {
		t.Fatal(err)
	}
	address, _ := list()["poster_url"].(string)
	if !strings.HasPrefix(address, "/media/"+videoID+"/poster.jpg?v=") {
		t.Fatalf("poster_url = %q", address)
	}
	if got := fixture.do(http.MethodGet, address, "", nil); got.Code == http.StatusOK || got.Code == http.StatusAccepted {
		t.Fatalf("a signed-out reader got %d", got.Code)
	}

	// The stored bytes are not a real recording, so put the frame in place.
	video, err := fixture.store.GetVideo(t.Context(), videoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	status := fixture.server.posters.Describe(textOf(video["media_key"]), sourceVersion(video), 60)
	if err := os.MkdirAll(fixture.server.posters.Root(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture.server.posters.Root(), fixture.server.posters.Name(status)), []byte("\xff\xd8frame"), 0o644); err != nil {
		t.Fatal(err)
	}
	ready := fixture.do(http.MethodGet, address, "", cookies)
	if ready.Code != http.StatusOK || ready.Body.String() != "\xff\xd8frame" ||
		ready.Header().Get("Content-Type") != "image/jpeg" || !strings.Contains(ready.Header().Get("Cache-Control"), "max-age=604800") {
		t.Fatalf("poster = %d %v %q", ready.Code, ready.Header(), ready.Body)
	}

	if _, err := fixture.handle.Exec("UPDATE videos SET media_kind = 'audio' WHERE id = ?", videoID); err != nil {
		t.Fatal(err)
	}
	if got := list()["poster_url"]; got != "" {
		t.Fatalf("a sound recording has no poster, got %v", got)
	}
	if got := fixture.do(http.MethodGet, address, "", cookies); got.Code != http.StatusNotFound {
		t.Fatalf("sound recording poster = %d", got.Code)
	}
}

func TestPosterBeingMadeAsksToComeBack(t *testing.T) {
	fixture := newShareServer(t)
	fixture.server.posters = media.NewPosterCache(fixture.server.mediaStorage(), filepath.Join(fixture.root, "posters"))
	videoID := fixture.seedVideo()
	if _, err := fixture.handle.Exec("UPDATE videos SET duration_ms = 60000 WHERE id = ?", videoID); err != nil {
		t.Fatal(err)
	}
	response := fixture.do(http.MethodGet, "/media/"+videoID+"/poster.jpg", "", fixture.cookie())
	if response.Code != http.StatusAccepted || response.Header().Get("Retry-After") == "" || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("pending poster = %d %v", response.Code, response.Header())
	}
	// The recording is missing, so the attempt has to settle before the
	// temporary directory goes away.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fixture.do(http.MethodGet, "/media/"+videoID+"/poster.jpg", "", fixture.cookie()).Code == http.StatusNotFound {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the failed poster never settled")
}
