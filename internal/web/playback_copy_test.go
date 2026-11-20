package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/share"
)

// copyHeader is an MP4 "ftyp" header followed by a few payload bytes.
const copyHeader = "\x00\x00\x00\x18ftypisom-copy-bytes"

// fakeCopyEncoder is an ffmpeg stand-in that runs body, then writes an MP4
// header to its last argument (the output path).
func fakeCopyEncoder(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffmpeg")
	script := "#!/bin/sh\nfor last; do :; done\n" + body +
		"\nprintf '\\000\\000\\000\\030ftypisom' > \"$last\"\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake encoder: %v", err)
	}
	return path
}

// storeOriginal saves bytes as the stored original of key.
func (f *shareServer) storeOriginal(key string) {
	f.t.Helper()
	source := filepath.Join(f.t.TempDir(), "source")
	if err := os.WriteFile(source, []byte("original"), 0o644); err != nil {
		f.t.Fatalf("write source: %v", err)
	}
	if _, err := f.server.mediaStorage().Save(key, source, "video/webm"); err != nil {
		f.t.Fatalf("save original: %v", err)
	}
}

// guestCookies opens a share link and returns the viewer cookie it sets.
func (f *shareServer) guestCookies(token string) map[string]string {
	f.t.Helper()
	opened := f.do(http.MethodPost, "/s/"+token+"/open", `{}`, nil)
	if opened.Code != http.StatusOK {
		f.t.Fatalf("open status = %d, body %s", opened.Code, opened.Body.String())
	}
	guest := map[string]string{}
	for _, header := range opened.Result().Header.Values("Set-Cookie") {
		if strings.HasPrefix(header, share.ViewCookie+"=") {
			guest[share.ViewCookie] = strings.SplitN(strings.SplitN(header, ";", 2)[0], "=", 2)[1]
		}
	}
	return guest
}

// doRange sends a GET with a Range header.
func (f *shareServer) doRange(target, byteRange string, cookies map[string]string) *httptest.ResponseRecorder {
	f.t.Helper()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	request.Host = "localhost"
	request.RemoteAddr = "127.0.0.1:43210"
	request.Header.Set("Range", byteRange)
	for name, value := range cookies {
		request.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	recorder := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(recorder, request)
	return recorder
}

// writeCopy places a finished MP4 copy for a video in the playback cache.
func (f *shareServer) writeCopy(videoID string) string {
	f.t.Helper()
	video, err := f.store.GetVideo(context.Background(), videoID, nil)
	if err != nil {
		f.t.Fatalf("get video: %v", err)
	}
	sourceID := f.server.playback.SourceID(textOf(video["media_key"]), sourceVersion(video))
	root := f.server.playback.Root()
	if err := os.MkdirAll(root, 0o755); err != nil {
		f.t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, sourceID+media.PlaybackExtension), []byte(copyHeader), 0o644); err != nil {
		f.t.Fatalf("write copy: %v", err)
	}
	return sourceID
}

// TestPlaybackCopyStreamsAsMP4 serves the ready copy under .mp4 on the owner
// and share routes, with Range support, and no longer answers .webm.
func TestPlaybackCopyStreamsAsMP4(t *testing.T) {
	fixture := newShareServer(t)
	fixture.server.playback.SetFFmpeg(func() (string, error) { return "/bin/false", nil })
	cookies := fixture.cookie()
	videoID := fixture.seedVideo()
	sourceID := fixture.writeCopy(videoID)

	playback := playbackOf(t, fixture.do(http.MethodGet, "/api/videos/"+videoID+"/playback", "", cookies).Body.Bytes())
	copyURL := "/media/" + videoID + "/playback/" + sourceID + ".mp4"
	if playback["state"] != media.StateReady || playback["webm_url"] != copyURL ||
		playback["mime_type"] != media.PlaybackMimeType || playback["direct"] != false {
		t.Fatalf("ready payload = %v", playback)
	}
	if _, present := playback["progress"]; present {
		t.Fatalf("a ready copy must not report progress: %v", playback)
	}

	full := fixture.do(http.MethodGet, copyURL, "", cookies)
	if full.Code != http.StatusOK || full.Body.String() != copyHeader ||
		!strings.HasPrefix(full.Header().Get("Content-Type"), "video/mp4") {
		t.Fatalf("copy = %d %q %q", full.Code, full.Header().Get("Content-Type"), full.Body.String())
	}
	partial := fixture.doRange(copyURL, "bytes=4-7", cookies)
	if partial.Code != http.StatusPartialContent || partial.Body.String() != "ftyp" {
		t.Fatalf("range = %d %q", partial.Code, partial.Body.String())
	}
	if legacy := fixture.do(http.MethodGet, "/media/"+videoID+"/playback/"+sourceID+".webm", "", cookies); legacy.Code != http.StatusNotFound {
		t.Fatalf("legacy .webm status = %d, want 404", legacy.Code)
	}

	token := fixture.shareLink(share.VideoScope(videoID), map[string]any{})
	guest := fixture.guestCookies(token)
	shared := playbackOf(t, fixture.do(http.MethodGet, "/s/"+token+"/playback", "", guest).Body.Bytes())
	if shared["webm_url"] != "/s/"+token+"/playback/"+sourceID+".mp4" || shared["state"] != media.StateReady {
		t.Fatalf("share payload = %v", shared)
	}
	guestRange := fixture.doRange("/s/"+token+"/playback/"+sourceID+".mp4", "bytes=0-3", guest)
	if guestRange.Code != http.StatusPartialContent || guestRange.Body.String() != copyHeader[:4] {
		t.Fatalf("share range = %d %q", guestRange.Code, guestRange.Body.String())
	}
	if legacy := fixture.do(http.MethodGet, "/s/"+token+"/playback/"+sourceID+".webm", "", guest); legacy.Code != http.StatusNotFound {
		t.Fatalf("legacy share .webm status = %d, want 404", legacy.Code)
	}
}

// TestPlaybackPayloadReportsEncodeProgress passes the encoder's percentage on
// while the copy is preparing.
func TestPlaybackPayloadReportsEncodeProgress(t *testing.T) {
	fixture := newShareServer(t)
	gate := filepath.Join(t.TempDir(), "finish")
	binary := fakeCopyEncoder(t, "echo out_time_us=15000000\nwhile [ ! -f '"+gate+"' ]; do sleep 0.02; done")
	fixture.server.playback.SetFFmpeg(func() (string, error) { return binary, nil })
	fixture.server.playback.SetProbe(func(context.Context, string) (media.SourceInfo, error) {
		return media.SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus", Duration: 60}, nil
	})
	t.Cleanup(func() { _ = os.WriteFile(gate, nil, 0o644) })
	cookies := fixture.cookie()
	videoID := fixture.seedVideo()
	fixture.storeOriginal(shareTestOwner + "/clip.mp4")

	deadline := time.Now().Add(5 * time.Second)
	for {
		playback := playbackOf(t, fixture.do(http.MethodGet, "/api/videos/"+videoID+"/playback", "", cookies).Body.Bytes())
		if playback["state"] == media.StatePreparing && playback["progress"] == float64(25) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("progress never reached 25%%: %v", playback)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatalf("release encoder: %v", err)
	}
	for {
		if fixture.copyState(videoID) == media.StateReady {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the copy never became ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestSwitchStartsThePlaybackCopy prepares the copy as soon as a file that
// cannot play as it is replaces the original, and never for one that can.
func TestSwitchStartsThePlaybackCopy(t *testing.T) {
	fixture := newShareServer(t)
	binary := fakeCopyEncoder(t, "")
	fixture.server.playback.SetFFmpeg(func() (string, error) { return binary, nil })
	fixture.server.playback.SetProbe(func(context.Context, string) (media.SourceInfo, error) {
		return media.SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus", Duration: 1}, nil
	})
	ctx := context.Background()
	owner := shareTestOwner

	switchTo := func(name string, playable bool) string {
		videoID := fixture.seedVideo()
		source := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(source, []byte("video"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		switcher := fixture.server.mediaSwitcher()
		switcher.Probe = func(context.Context, string, string) bool { return playable }
		if _, err := switcher.Switch(ctx, videoID, source, name, "video/mp4", nil, &owner); err != nil {
			t.Fatalf("switch %s: %v", name, err)
		}
		return videoID
	}
	encoded := switchTo("clip.mkv", false)
	direct := switchTo("clip.mp4", true)

	deadline := time.Now().Add(5 * time.Second)
	for fixture.copyState(encoded) != media.StateReady {
		if time.Now().After(deadline) {
			t.Fatalf("the copy of a new MKV never became ready: %s", fixture.copyState(encoded))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if state := fixture.copyState(direct); state != media.StateIdle {
		t.Fatalf("a directly playable file got a copy: %s", state)
	}
}
