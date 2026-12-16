package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/share"
)

// directCopyStorage wraps the fixture's local storage with the upload and
// presign surface of an S3 backend, so copy-route tests can watch the
// playback routes choose between the mirrored copy's direct URL and the
// local fallback without a bucket. Uploaded objects land under the same
// root at their key, like objects in a bucket.
type directCopyStorage struct {
	*media.LocalStorage
	uploadErr  error
	presignErr error
}

func (s directCopyStorage) Upload(_ context.Context, key string, body io.Reader, _ int64, _ string) error {
	if s.uploadErr != nil {
		return s.uploadErr
	}
	path := filepath.Join(s.Root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := io.Copy(file, body); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func (s directCopyStorage) PresignedGetURL(key string, _ time.Duration) (string, error) {
	if s.presignErr != nil {
		return "", s.presignErr
	}
	return "https://s4.example.test/bucket/" + key + "?X-Amz-Signature=fake", nil
}

func (s directCopyStorage) StreamOrigin() string { return "https://s4.example.test" }

// seedDirectCopyFixture rebuilds the fixture's storage and playback cache
// over a presign-capable backend and writes a ready local copy. tweak may
// arm the storage's failure knobs before the cache is built over it.
func seedDirectCopyFixture(t *testing.T, tweak func(*directCopyStorage)) (*shareServer, string, directCopyStorage, string) {
	t.Helper()
	fixture := newShareServer(t)
	base, ok := fixture.server.storage.(*media.LocalStorage)
	if !ok {
		t.Fatalf("fixture storage = %T, want *media.LocalStorage", fixture.server.storage)
	}
	storage := directCopyStorage{LocalStorage: base}
	if tweak != nil {
		tweak(&storage)
	}
	videoID := fixture.seedVideo()
	root := fixture.server.playback.Root()
	fixture.server.storage = storage
	cache := media.NewPlaybackCache(storage, root)
	cache.SetFFmpeg(func() (string, error) { return "/bin/false", nil })
	fixture.server.playback = cache
	sourceID := fixture.writeCopy(videoID)
	return fixture, videoID, storage, sourceID
}

// waitForCopyRedirect polls the copy URL until it answers with the 307 to
// the mirror's presigned URL (the first requests serve the local copy
// while the mirror upload runs in the background).
func waitForCopyRedirect(t *testing.T, fixture *shareServer, url string, cookies map[string]string, wantLocation string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		response := fixture.do(http.MethodGet, url, "", cookies)
		if response.Code == http.StatusTemporaryRedirect {
			if location := response.Header().Get("Location"); location != wantLocation {
				t.Fatalf("Location = %q, want %q", location, wantLocation)
			}
			return
		}
		if response.Code != http.StatusOK {
			t.Fatalf("copy while mirroring = %d, want 200 or the eventual 307", response.Code)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("copy URL %s never redirected to the mirror", url)
}

func TestPlaybackCopyRedirectsToPresignedMirror(t *testing.T) {
	fixture, videoID, _, sourceID := seedDirectCopyFixture(t, nil)
	cookies := fixture.cookie()
	copyURL := "/media/" + videoID + "/playback/" + sourceID + ".mp4"
	wantLocation := "https://s4.example.test/bucket/" + media.CopyObjectKey(sourceID) + "?X-Amz-Signature=fake"

	waitForCopyRedirect(t, fixture, copyURL, cookies, wantLocation)

	// HEAD must not redirect (the signature covers GET); the proxy answers.
	head := fixture.do(http.MethodHead, copyURL, "", cookies)
	if head.Code == http.StatusTemporaryRedirect || head.Code != http.StatusOK {
		t.Fatalf("HEAD copy = %d, want the proxied 200", head.Code)
	}
	// ?proxy=1 is the players' escape hatch and stays on the proxy.
	forced := fixture.do(http.MethodGet, copyURL+"?proxy=1", "", cookies)
	if forced.Code != http.StatusOK || forced.Body.String() != copyHeader {
		t.Fatalf("?proxy=1 copy = %d %q, want the local bytes", forced.Code, forced.Body.String())
	}
	// Without the owner's session the route must not hand out the URL.
	anonymous := fixture.do(http.MethodGet, copyURL, "", nil)
	if anonymous.Code == http.StatusTemporaryRedirect {
		t.Fatalf("an unauthenticated request got the presigned URL")
	}
}

func TestSharePlaybackCopyRedirectsToPresignedMirror(t *testing.T) {
	fixture, videoID, _, sourceID := seedDirectCopyFixture(t, nil)
	token := fixture.shareLink(share.VideoScope(videoID), map[string]any{})
	guest := fixture.guestCookies(token)
	copyURL := "/s/" + token + "/playback/" + sourceID + ".mp4"
	wantLocation := "https://s4.example.test/bucket/" + media.CopyObjectKey(sourceID) + "?X-Amz-Signature=fake"

	waitForCopyRedirect(t, fixture, copyURL, guest, wantLocation)
}

func TestPlaybackCopyFallsBackToLocalWhenMirrorUploadFails(t *testing.T) {
	fixture, videoID, _, sourceID := seedDirectCopyFixture(t, func(storage *directCopyStorage) {
		storage.uploadErr = errors.New("bucket unavailable")
	})
	copyURL := "/media/" + videoID + "/playback/" + sourceID + ".mp4"

	response := fixture.do(http.MethodGet, copyURL, "", fixture.cookie())
	if response.Code != http.StatusOK || response.Body.String() != copyHeader {
		t.Fatalf("copy with a failing mirror upload = %d %q, want the local bytes", response.Code, response.Body.String())
	}
}

func TestPlaybackCopyFallsBackToLocalWhenPresignFails(t *testing.T) {
	fixture, videoID, storage, sourceID := seedDirectCopyFixture(t, func(storage *directCopyStorage) {
		storage.presignErr = errors.New("no credentials")
	})
	// The mirror object already exists, but minting its URL fails.
	if err := storage.Upload(context.Background(), media.CopyObjectKey(sourceID),
		strings.NewReader(copyHeader), int64(len(copyHeader)), "video/mp4"); err != nil {
		t.Fatalf("seed mirror: %v", err)
	}
	copyURL := "/media/" + videoID + "/playback/" + sourceID + ".mp4"

	response := fixture.do(http.MethodGet, copyURL, "", fixture.cookie())
	if response.Code != http.StatusOK || response.Body.String() != copyHeader {
		t.Fatalf("copy with a failing presign = %d %q, want the local bytes", response.Code, response.Body.String())
	}
}

// A ready copy that lives only as its mirror (local copy evicted, or a
// standby that never encoded it) still plays: GET redirects to the
// presigned mirror, and the proxy paths (HEAD, ?proxy=1) stream the
// mirror object instead of a missing local file.
func TestPlaybackCopyServesMirrorWhenLocalCopyEvicted(t *testing.T) {
	fixture, videoID, storage, sourceID := seedDirectCopyFixture(t, nil)
	if err := storage.Upload(context.Background(), media.CopyObjectKey(sourceID),
		strings.NewReader(copyHeader), int64(len(copyHeader)), "video/mp4"); err != nil {
		t.Fatalf("seed mirror: %v", err)
	}
	if err := os.Remove(filepath.Join(fixture.server.playback.Root(), sourceID+media.PlaybackExtension)); err != nil {
		t.Fatalf("evict local copy: %v", err)
	}
	cookies := fixture.cookie()
	copyURL := "/media/" + videoID + "/playback/" + sourceID + ".mp4"

	// The first requests report preparing while the mirror is probed;
	// once confirmed, the proxy serves the mirror bytes.
	deadline := time.Now().Add(10 * time.Second)
	for {
		forced := fixture.do(http.MethodGet, copyURL+"?proxy=1", "", cookies)
		if forced.Code == http.StatusOK {
			if forced.Body.String() != copyHeader {
				t.Fatalf("?proxy=1 mirror copy = %q, want the mirror bytes", forced.Body.String())
			}
			break
		}
		if forced.Code != http.StatusAccepted || time.Now().After(deadline) {
			t.Fatalf("?proxy=1 mirror copy = %d, want 202 while probing then 200", forced.Code)
		}
		time.Sleep(20 * time.Millisecond)
	}
	head := fixture.do(http.MethodHead, copyURL, "", cookies)
	if head.Code != http.StatusOK {
		t.Fatalf("HEAD mirror copy = %d, want the proxied 200", head.Code)
	}
	direct := fixture.do(http.MethodGet, copyURL, "", cookies)
	if direct.Code != http.StatusTemporaryRedirect {
		t.Fatalf("GET mirror copy = %d, want the 307 to the presigned mirror", direct.Code)
	}
}
