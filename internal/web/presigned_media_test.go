package web

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/share"
)

// presignFakeStorage wraps a real storage and adds the presign surface of
// an S3 backend, so route tests can watch the media routes choose between
// the direct URL and the proxy fallback without a bucket.
type presignFakeStorage struct {
	media.Storage
	direct string
	origin string
	err    error
}

func (f presignFakeStorage) PresignedGetURL(string, time.Duration) (string, error) {
	return f.direct, f.err
}

func (f presignFakeStorage) StreamOrigin() string { return f.origin }

const presignFakeURL = "https://s4.example.test/bucket/clip.mp4?X-Amz-Signature=fake"

// seedPresignFixture builds the share-server fixture with a presign-capable
// storage over one seeded video whose object really exists locally, so the
// proxy fallback can be observed serving it.
func seedPresignFixture(t *testing.T) (*shareServer, string) {
	t.Helper()
	fixture := newShareServer(t)
	fixture.server.playback.SetFFmpeg(func() (string, error) { return "/bin/false", nil })
	videoID := fixture.seedVideo()
	base, ok := fixture.server.storage.(*media.LocalStorage)
	if !ok {
		t.Fatalf("fixture storage = %T, want *media.LocalStorage", fixture.server.storage)
	}
	key := shareTestOwner + "/clip.mp4"
	path := filepath.Join(base.Root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("0123456789abcdef"), 0o644); err != nil {
		t.Fatalf("seed object: %v", err)
	}
	fixture.server.storage = presignFakeStorage{
		Storage: base, direct: presignFakeURL, origin: "https://s4.example.test",
	}
	return fixture, videoID
}

func TestMediaRouteRedirectsToPresignedURL(t *testing.T) {
	fixture, videoID := seedPresignFixture(t)
	cookies := fixture.cookie()

	response := fixture.do(http.MethodGet, "/media/"+videoID, "", cookies)
	if response.Code != http.StatusTemporaryRedirect {
		t.Fatalf("media status = %d, want 307 (body %s)", response.Code, response.Body.String())
	}
	if location := response.Header().Get("Location"); location != presignFakeURL {
		t.Fatalf("Location = %q, want the presigned URL", location)
	}

	// Without the owner's session the route must not hand out the URL.
	anonymous := fixture.do(http.MethodGet, "/media/"+videoID, "", nil)
	if anonymous.Code == http.StatusTemporaryRedirect || anonymous.Header().Get("Location") == presignFakeURL {
		t.Fatalf("an unauthenticated request got the presigned URL: %d %q", anonymous.Code, anonymous.Header().Get("Location"))
	}

	// Downloads keep the proxy path (it owns the attachment filename).
	download := fixture.do(http.MethodGet, "/media/"+videoID+"?download=1", "", cookies)
	if download.Code != http.StatusOK || !strings.Contains(download.Body.String(), "0123456789") {
		t.Fatalf("download = %d %q, want the proxied bytes", download.Code, download.Body.String())
	}
	if disposition := download.Header().Get("Content-Disposition"); !strings.HasPrefix(disposition, "attachment") {
		t.Fatalf("download Content-Disposition = %q", disposition)
	}

	// The playback payload advertises the direct origin for preconnect.
	payload := fixture.do(http.MethodGet, "/api/videos/"+videoID+"/playback", "", cookies)
	if payload.Code != http.StatusOK {
		t.Fatalf("playback status = %d", payload.Code)
	}
	if playback := playbackOf(t, payload.Body.Bytes()); playback["stream_origin"] != "https://s4.example.test" {
		t.Fatalf("stream_origin = %v, want the fake origin", playback["stream_origin"])
	}
}

func TestMediaRouteFallsBackToProxyWhenPresignFails(t *testing.T) {
	fixture, videoID := seedPresignFixture(t)
	base := fixture.server.storage.(presignFakeStorage).Storage
	fixture.server.storage = presignFakeStorage{Storage: base, err: errors.New("no credentials")}
	response := fixture.do(http.MethodGet, "/media/"+videoID, "", fixture.cookie())
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "0123456789") {
		t.Fatalf("fallback = %d %q, want the proxied bytes", response.Code, response.Body.String())
	}
}

func TestMediaHeadAndProxyForcedRequestsStayOnTheProxy(t *testing.T) {
	fixture, videoID := seedPresignFixture(t)
	cookies := fixture.cookie()

	// HEAD must not redirect: the presigned signature covers GET, and a
	// 307 would preserve the HEAD method into a signature mismatch at
	// the store. The proxy answers HEAD itself.
	head := fixture.do(http.MethodHead, "/media/"+videoID, "", cookies)
	if head.Code == http.StatusTemporaryRedirect {
		t.Fatalf("HEAD must not redirect, got Location %q", head.Header().Get("Location"))
	}
	if head.Code != http.StatusOK {
		t.Fatalf("HEAD status = %d, want the proxied 200", head.Code)
	}

	// ?proxy=1 is the players' escape hatch (the CORS fallback reloads
	// through it): authorized, but never redirected.
	forced := fixture.do(http.MethodGet, "/media/"+videoID+"?proxy=1", "", cookies)
	if forced.Code != http.StatusOK || !strings.Contains(forced.Body.String(), "0123456789") {
		t.Fatalf("proxy-forced GET = %d %q, want the proxied bytes", forced.Code, forced.Body.String())
	}
	if location := forced.Header().Get("Location"); location != "" {
		t.Fatalf("proxy-forced GET redirected to %q", location)
	}
}

func TestDirectPlaybackOriginJoinsCSPPolicies(t *testing.T) {
	if got := defaultCSP(""); got != cspDefault {
		t.Fatalf("defaultCSP(\"\") changed the historical policy:\n%s", got)
	}
	policy := defaultCSP("https://s4.example.test")
	if !strings.Contains(policy, "media-src 'self' blob: https://s4.example.test;") {
		t.Fatalf("media-src missing the stream origin:\n%s", policy)
	}
	if !strings.Contains(policy, "connect-src 'self' https://s4.example.test;") {
		t.Fatalf("connect-src missing the stream origin:\n%s", policy)
	}

	// End to end: a real page response carries the widened policy when
	// the active backend can presign.
	fixture, _ := seedPresignFixture(t)
	page := fixture.do(http.MethodGet, "/", "", fixture.cookie())
	if csp := page.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "https://s4.example.test") {
		t.Fatalf("page CSP missing the stream origin, got %q (status %d)", csp, page.Code)
	}
}

func TestShareMediaRedirectsOnlyAfterShareAccess(t *testing.T) {
	fixture, videoID := seedPresignFixture(t)
	link := fixture.shareLink(share.VideoScope(videoID), map[string]any{})
	token := link

	// No share session yet: no redirect, no URL.
	denied := fixture.do(http.MethodGet, "/s/"+token+"/media", "", nil)
	if denied.Code == http.StatusTemporaryRedirect || denied.Header().Get("Location") == presignFakeURL {
		t.Fatalf("an unopened share got the presigned URL: %d", denied.Code)
	}

	opened := fixture.do(http.MethodPost, "/s/"+token+"/open", `{}`, nil)
	if opened.Code != http.StatusOK {
		t.Fatalf("open status = %d, body %s", opened.Code, opened.Body.String())
	}
	guest := map[string]string{}
	for _, header := range opened.Result().Header.Values("Set-Cookie") {
		if strings.HasPrefix(header, share.ViewCookie+"=") {
			guest[share.ViewCookie] = strings.SplitN(strings.SplitN(header, ";", 2)[0], "=", 2)[1]
		}
	}
	if guest[share.ViewCookie] == "" {
		t.Fatal("open did not set a view cookie")
	}
	response := fixture.do(http.MethodGet, "/s/"+token+"/media", "", guest)
	if response.Code != http.StatusTemporaryRedirect || response.Header().Get("Location") != presignFakeURL {
		t.Fatalf("share media = %d Location %q, want a 307 to the presigned URL", response.Code, response.Header().Get("Location"))
	}
}

// TestPreparePlaybackCopyUsesTheBackgroundPath pins the upload-time
// pre-generation: it must start the copy through StartBackground (which
// refuses to compete with a running encode), not through the eager
// viewer path, and it must start it once nothing else is encoding.
func TestPreparePlaybackCopyUsesTheBackgroundPath(t *testing.T) {
	storage, err := media.NewLocalStorage(filepath.Join(t.TempDir(), "media"))
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	root := t.TempDir()
	for _, key := range []string{"video-1/a.webm", "video-1/b.webm"} {
		path := filepath.Join(storage.Root, filepath.FromSlash(key))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte("webm"), 0o644); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}
	cache := media.NewPlaybackCache(storage, root)
	defer cache.Close()
	gate := filepath.Join(t.TempDir(), "finish")
	script := filepath.Join(t.TempDir(), "ffmpeg")
	stub := "#!/bin/sh\nwhile [ ! -f '" + gate + "' ]; do sleep 0.02; done\nexit 1\n"
	if err := os.WriteFile(script, []byte(stub), 0o755); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	cache.SetFFmpeg(func() (string, error) { return script, nil })
	cache.SetProbe(func(context.Context, string) (media.SourceInfo, error) {
		return media.SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p"}, nil
	})

	server := &Server{playback: cache}
	video := map[string]any{"media_key": "video-1/b.webm", "current_source_version": float64(1)}

	// Occupy the encoder with a viewer-triggered encode: the upload-time
	// start must decline instead of queueing a second encode.
	if status := cache.Describe("video-1/a.webm", 1, true); status.State != media.StatePreparing {
		t.Fatalf("viewer encode state = %v, want preparing", status.State)
	}
	server.preparePlaybackCopy(video)
	if status := cache.Describe("video-1/b.webm", 1, false); status.State != media.StateIdle {
		t.Fatalf("copy state while busy = %v, want idle (the background start must have declined)", status.State)
	}

	// Release the encoder; the failed viewer encode settles, and now the
	// upload-time start must go through.
	if err := os.WriteFile(gate, []byte("go"), 0o644); err != nil {
		t.Fatalf("open gate: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for cache.Busy() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	server.preparePlaybackCopy(video)
	settled := cache.Describe("video-1/b.webm", 1, false)
	for settled.State == media.StateIdle && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		settled = cache.Describe("video-1/b.webm", 1, false)
	}
	if settled.State == media.StateIdle {
		t.Fatal("the upload-time background start never engaged for an idle cache")
	}
	// Let the background encode settle before the temp dirs are removed.
	for cache.Busy() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
}
