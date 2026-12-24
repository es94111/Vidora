package media

import (
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPosterIsMadeOnceAndSurvivesAFailedSeek(t *testing.T) {
	storage, root := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	// The first position fails, so the frame comes from the start of the file.
	binary, calls := scriptedEncoder(t, `case "$*" in *"-ss 6 "*) exit 1;; esac
printf '\377\330poster' > "$last"
exit 0`)
	cache := NewPosterCache(storage, t.TempDir())
	defer cache.Close()
	cache.ffmpeg = func() (string, error) { return binary, nil }

	if status := cache.Describe("video-1/a.mp4", 1, 0); status.State != StateUnsupported {
		t.Fatalf("no duration = %+v", status)
	}
	if status := cache.Describe("video-1/a.mp4", 1, 60); status.State != StateBusy || status.RetryAfter <= 0 {
		t.Fatalf("first look = %+v", status)
	}
	describe := func() DerivedStatus { return cache.Describe("video-1/a.mp4", 1, 60) }
	ready := waitForState(t, describe)
	if ready.State != StateReady {
		t.Fatalf("settled = %+v", ready)
	}
	content, err := os.ReadFile(filepath.Join(cache.Root(), cache.Name(ready)))
	if err != nil || string(content) != "\xff\xd8poster" {
		t.Fatalf("poster = %q, %v", content, err)
	}
	describe()
	lines := encoderCalls(t, calls)
	if len(lines) != 2 || !strings.Contains(lines[0], "-ss 6 ") || !strings.Contains(lines[1], "-ss 0 ") {
		t.Fatalf("ffmpeg ran %q, want one try at a tenth and one at the start", lines)
	}
	if !strings.Contains(lines[0], "-i "+filepath.Join(root, "video-1", "a.mp4")) ||
		!strings.Contains(lines[0], "-protocol_whitelist file,pipe ") {
		t.Fatalf("a stored file must be read in place: %q", lines[0])
	}
	if newer := cache.Describe("video-1/a.mp4", 2, 60); newer.SourceID == ready.SourceID || newer.State != StateBusy {
		t.Fatalf("a replaced file needs its own poster: %+v", newer)
	}
	// It is still being made, in the folder that is removed after the test.
	waitForState(t, func() DerivedStatus { return cache.Describe("video-1/a.mp4", 2, 60) })
}

func TestPosterFailureIsRemembered(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	binary, calls := scriptedEncoder(t, "exit 1")
	cache := NewPosterCache(storage, t.TempDir())
	defer cache.Close()
	cache.ffmpeg = func() (string, error) { return binary, nil }
	describe := func() DerivedStatus { return cache.Describe("video-1/a.mp4", 1, 60) }
	describe()
	if status := waitForState(t, describe); status.State != StateFailed {
		t.Fatalf("settled = %+v", status)
	}
	describe()
	if lines := encoderCalls(t, calls); len(lines) != 2 {
		t.Fatalf("a failed poster was tried again at once: %q", lines)
	}
}

// remoteOriginals is an object store reached over HTTP.
type remoteOriginals struct {
	*LocalStorage
	base string
}

func (r remoteOriginals) LocalPath(string) (string, error) { panic("not a local file") }
func (r remoteOriginals) PresignedGetURL(key string, _ time.Duration) (string, error) {
	return r.base + "/" + key, nil
}

// presignedOnly hides LocalPath, as a real object store has none.
type presignedOnly struct {
	Storage
	Presigner
}

func makeClip(t *testing.T, path string, arguments ...string) {
	t.Helper()
	binary, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	command := exec.Command(binary, append(append([]string{"-hide_banner", "-loglevel", "error", "-y"}, arguments...), path)...)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("make clip: %v\n%s", err, output)
	}
}

func TestPosterFromARealRecording(t *testing.T) {
	storage, root := newTestStorage(t)
	if err := os.MkdirAll(filepath.Join(root, "video-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	makeClip(t, filepath.Join(root, "video-1", "a.mp4"),
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=10:duration=6", "-pix_fmt", "yuv420p")
	served := httptest.NewServer(http.FileServer(http.Dir(root)))
	defer served.Close()
	remote := remoteOriginals{LocalStorage: storage, base: served.URL}
	for name, originals := range map[string]Storage{
		"local":  storage,
		"remote": presignedOnly{Storage: storage, Presigner: remote},
	} {
		t.Run(name, func(t *testing.T) {
			cache := NewPosterCache(originals, t.TempDir())
			defer cache.Close()
			describe := func() DerivedStatus { return cache.Describe("video-1/a.mp4", 1, 6) }
			describe()
			ready := waitForState(t, describe)
			if ready.State != StateReady {
				t.Fatalf("settled = %+v", ready)
			}
			file, err := os.Open(filepath.Join(cache.Root(), cache.Name(ready)))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			picture, err := jpeg.DecodeConfig(file)
			if err != nil || picture.Width != PosterWidth || picture.Height != PosterHeight {
				t.Fatalf("poster = %+v, %v", picture, err)
			}
		})
	}
}

// A playlist stored as a video must not make the server fetch what it lists.
func TestPosterNeverFollowsAPlaylist(t *testing.T) {
	storage, root := newTestStorage(t)
	reached := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer other.Close()
	if err := os.MkdirAll(filepath.Join(root, "video-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	writeFile(t, filepath.Join(root, "video-1", "a.m3u8"),
		"#EXTM3U\n#EXT-X-TARGETDURATION:5\n#EXTINF:5,\n"+other.URL+"/secret.ts\n#EXT-X-ENDLIST\n")
	served := httptest.NewServer(http.FileServer(http.Dir(root)))
	defer served.Close()
	remote := remoteOriginals{LocalStorage: storage, base: served.URL}
	cache := NewPosterCache(presignedOnly{Storage: storage, Presigner: remote}, t.TempDir())
	defer cache.Close()
	describe := func() DerivedStatus { return cache.Describe("video-1/a.m3u8", 1, 6) }
	describe()
	if status := waitForState(t, describe); status.State != StateFailed || reached {
		t.Fatalf("settled = %+v, reached the listed address: %v", status, reached)
	}
}
