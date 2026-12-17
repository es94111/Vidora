package web

import (
	"context"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/speech"
	"github.com/es94111/vidora/internal/store"
)

func useProjectTestScratch(t *testing.T) {
	t.Helper()
	root, err := filepath.Abs("../../.build/audio-export-tests")
	if err != nil {
		t.Fatalf("resolve project test scratch: %v", err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("create project test scratch: %v", err)
	}
	t.Setenv("TMPDIR", root)
}

func audioExportTestServer(t *testing.T, storage media.Storage, withJobs bool) (*Server, *auth.Manager) {
	t.Helper()
	useProjectTestScratch(t)
	directory := t.TempDir()
	if storage == nil {
		local, err := media.NewLocalStorage(filepath.Join(directory, "media"))
		if err != nil {
			t.Fatalf("create media storage: %v", err)
		}
		storage = local
	}
	server, manager, _ := adminTestServerWith(t, func(options *Options) {
		options.Store = store.New(options.DB)
		options.DataDir = filepath.Join(directory, "data")
		options.Media = storage
		if withJobs {
			options.Jobs = jobs.NewService(options.Store, 1, 120, 0.1, nil)
		}
	})
	return server, manager
}

func audioExportFixture(t *testing.T, withAudio bool) []byte {
	t.Helper()
	if !speech.HasFFmpeg() || !speech.HasFFprobe() {
		t.Skip("audio export integration requires ffmpeg and ffprobe")
	}
	path := filepath.Join(t.TempDir(), "source.mp4")
	args := []string{
		"-v", "error", "-f", "lavfi", "-i", "color=c=black:s=64x64:r=10:d=1",
	}
	if withAudio {
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=1")
	}
	args = append(args, "-c:v", "mpeg4", "-pix_fmt", "yuv420p")
	if withAudio {
		args = append(args, "-c:a", "aac", "-b:a", "96k", "-shortest")
	}
	args = append(args, "-y", path)
	if output, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot render a synthetic fixture: %v (%s)", err, output)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read synthetic fixture: %v", err)
	}
	return data
}

func setAudioExportSource(t *testing.T, server *Server, videoID string, fixture []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.mp4")
	if err := os.WriteFile(path, fixture, 0o600); err != nil {
		t.Fatalf("write synthetic media: %v", err)
	}
	key := "media/" + videoID + ".mp4"
	if _, err := server.mediaStorage().Save(key, path, "video/mp4"); err != nil {
		t.Fatalf("save synthetic media: %v", err)
	}
	if _, err := server.db.ExecContext(context.Background(),
		"UPDATE videos SET filename = ?, media_key = ?, media_type = ?, media_size_bytes = ?, duration_ms = ? WHERE id = ?",
		"source.mp4", key, "video/mp4", len(fixture), 1000, videoID); err != nil {
		t.Fatalf("attach synthetic media: %v", err)
	}
}

func createAudioExportJob(t *testing.T, server *Server, manager *auth.Manager, videoID, format string) (map[string]any, *http.Cookie) {
	t.Helper()
	cookie := signedIn(t, manager, adminTestStaff)
	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/jobs?kind=audio-export", cookie,
		"application/json", map[string]any{"format": format})
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("create %s export: status = %d, body = %s", format, recorder.Code, recorder.Body)
	}
	job, ok := decodeJSON(t, recorder)["job"].(map[string]any)
	if !ok {
		t.Fatalf("create %s export returned no job: %s", format, recorder.Body)
	}
	return job, cookie
}

func TestAudioExportJobRequestValidationAndOwnership(t *testing.T) {
	server, manager := audioExportTestServer(t, nil, false)
	videoID, _ := seedVideo(t, server)
	setAudioExportSource(t, server, videoID, []byte("synthetic"))
	cookie := signedIn(t, manager, adminTestStaff)

	cases := []struct {
		name   string
		target string
		body   map[string]any
		want   string
	}{
		{name: "missing format", target: "?kind=audio-export", body: map[string]any{}, want: messageAudioExportFormatMissing},
		{name: "unsupported format", target: "?kind=audio-export", body: map[string]any{"format": "wav"}, want: messageAudioExportBadFormat},
		{name: "case-sensitive format", target: "?kind=audio-export", body: map[string]any{"format": "MP3"}, want: messageAudioExportBadFormat},
		{name: "unknown body field", target: "?kind=audio-export", body: map[string]any{"format": "mp3", "quality": "high"}, want: messageAudioExportBadFields},
		{name: "unsupported review rounds", target: "?kind=audio-export", body: map[string]any{"format": "mp3", "review_rounds": 3}, want: messageAudioExportBadFields},
		{name: "query format", target: "?kind=audio-export&format=mp3", body: map[string]any{}, want: messageAudioExportBadFields},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			recorder := adminRequest(t, server, http.MethodPost,
				"/api/videos/"+videoID+"/jobs"+test.target, cookie, "application/json", test.body)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (%s)", recorder.Code, recorder.Body)
			}
			if got := textValue(decodeJSON(t, recorder)["error"]); got != test.want {
				t.Fatalf("error = %q, want %q", got, test.want)
			}
		})
	}

	viewer := signedIn(t, manager, adminTestViewer)
	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/jobs?kind=audio-export", viewer,
		"application/json", map[string]any{"format": "mp3"})
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("non-owner status = %d, want 404 (%s)", recorder.Code, recorder.Body)
	}
}

func TestAudioExportFormatsCreateAndServeLocalAssets(t *testing.T) {
	fixture := audioExportFixture(t, true)
	server, manager := audioExportTestServer(t, nil, true)
	videoID, _ := seedVideo(t, server)
	setAudioExportSource(t, server, videoID, fixture)

	for _, test := range []struct {
		format, extension, mimeType string
	}{
		{format: "mp3", extension: ".mp3", mimeType: "audio/mpeg"},
		{format: "m4a", extension: ".m4a", mimeType: "audio/mp4"},
	} {
		t.Run(test.format, func(t *testing.T) {
			job, cookie := createAudioExportJob(t, server, manager, videoID, test.format)
			jobID := textValue(job["id"])
			finished, err := server.jobs.RunJob(context.Background(), jobID)
			if err != nil {
				t.Fatalf("run %s export: %v", test.format, err)
			}
			if finished == nil || textValue(finished["status"]) != "completed" {
				t.Fatalf("%s export job = %v", test.format, finished)
			}
			assetID := textValue(finished["result_asset_id"])
			if assetID == "" {
				t.Fatalf("%s export has no result asset: %v", test.format, finished)
			}
			recorder := adminRequest(t, server, http.MethodGet,
				"/api/videos/"+videoID+"/exports/"+assetID, cookie, "", nil)
			if recorder.Code != http.StatusOK {
				t.Fatalf("serve %s export: status = %d, body = %s", test.format, recorder.Code, recorder.Body)
			}
			if got := recorder.Header().Get("Content-Type"); got != test.mimeType {
				t.Errorf("Content-Type = %q, want %q", got, test.mimeType)
			}
			_, dispositionParams, err := mime.ParseMediaType(recorder.Header().Get("Content-Disposition"))
			if err != nil {
				t.Fatalf("parse Content-Disposition: %v", err)
			}
			filename := dispositionParams["filename"]
			if !strings.HasSuffix(filename, test.extension) || !strings.Contains(filename, "音訊") {
				t.Errorf("download filename = %q, want audio filename ending %s", filename, test.extension)
			}
			if recorder.Body.Len() == 0 {
				t.Errorf("%s export response body is empty", test.format)
			}
		})
	}
}

func TestAudioExportFailsClearlyWithoutAudioAndCleansUp(t *testing.T) {
	fixture := audioExportFixture(t, false)
	server, manager := audioExportTestServer(t, nil, true)
	videoID, _ := seedVideo(t, server)
	setAudioExportSource(t, server, videoID, fixture)
	job, _ := createAudioExportJob(t, server, manager, videoID, "mp3")

	finished, err := server.jobs.RunJob(context.Background(), textValue(job["id"]))
	if err != nil {
		t.Fatalf("run no-audio export: %v", err)
	}
	if finished == nil || textValue(finished["status"]) != "failed" {
		t.Fatalf("no-audio job = %v", finished)
	}
	if got := textValue(finished["error"]); !strings.Contains(got, messageAudioExportNoAudio) {
		t.Fatalf("failure = %q, want %q", got, messageAudioExportNoAudio)
	}
	var assets int
	if err := server.db.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM media_assets WHERE video_id = ? AND mime_type IN ('audio/mpeg', 'audio/mp4')", videoID).Scan(&assets); err != nil {
		t.Fatalf("count audio assets: %v", err)
	}
	if assets != 0 {
		t.Fatalf("failed export left %d audio assets", assets)
	}
}

type cancelOnDownloadStorage struct {
	media.Storage
	cancel func()
}

func (s *cancelOnDownloadStorage) DownloadTo(key, destination string) error {
	if err := s.Storage.DownloadTo(key, destination); err != nil {
		return err
	}
	if s.cancel != nil {
		s.cancel()
	}
	return nil
}

func TestAudioExportStopsOnCancellationBeforeEncoding(t *testing.T) {
	if !speech.HasFFmpeg() || !speech.HasFFprobe() {
		t.Skip("audio export integration requires ffmpeg and ffprobe")
	}
	useProjectTestScratch(t)
	directory := t.TempDir()
	local, err := media.NewLocalStorage(filepath.Join(directory, "media"))
	if err != nil {
		t.Fatalf("create media storage: %v", err)
	}
	storage := &cancelOnDownloadStorage{Storage: local}
	server, manager := audioExportTestServer(t, storage, true)
	videoID, _ := seedVideo(t, server)
	setAudioExportSource(t, server, videoID, []byte("synthetic source"))
	job, _ := createAudioExportJob(t, server, manager, videoID, "mp3")
	jobID := textValue(job["id"])
	owner := adminTestStaff
	storage.cancel = func() {
		if _, cancelErr := server.store.RequestJobCancel(context.Background(), jobID, &owner); cancelErr != nil {
			t.Errorf("request cancellation: %v", cancelErr)
		}
	}

	finished, err := server.jobs.RunJob(context.Background(), jobID)
	if err != nil {
		t.Fatalf("run cancelled export: %v", err)
	}
	if finished == nil || textValue(finished["status"]) != "cancelled" {
		t.Fatalf("cancelled export job = %v", finished)
	}
	assertNoAudioExportAssets(t, server, videoID)
}

type cancelOnExportSaveStorage struct {
	media.Storage
	cancel   func()
	savedKey string
}

func (s *cancelOnExportSaveStorage) Save(key, sourcePath, contentType string) (string, error) {
	storedKey, err := s.Storage.Save(key, sourcePath, contentType)
	if err != nil {
		return storedKey, err
	}
	if strings.HasPrefix(key, "export/") {
		s.savedKey = storedKey
		if s.cancel != nil {
			s.cancel()
		}
	}
	return storedKey, nil
}

func TestAudioExportRemovesPublishedAssetWhenCancelled(t *testing.T) {
	fixture := audioExportFixture(t, true)
	useProjectTestScratch(t)
	directory := t.TempDir()
	local, err := media.NewLocalStorage(filepath.Join(directory, "media"))
	if err != nil {
		t.Fatalf("create media storage: %v", err)
	}
	storage := &cancelOnExportSaveStorage{Storage: local}
	server, manager := audioExportTestServer(t, storage, true)
	videoID, _ := seedVideo(t, server)
	setAudioExportSource(t, server, videoID, fixture)
	job, _ := createAudioExportJob(t, server, manager, videoID, "mp3")
	jobID := textValue(job["id"])
	owner := adminTestStaff
	storage.cancel = func() {
		if _, cancelErr := server.store.RequestJobCancel(context.Background(), jobID, &owner); cancelErr != nil {
			t.Errorf("request cancellation after save: %v", cancelErr)
		}
	}

	finished, err := server.jobs.RunJob(context.Background(), jobID)
	if err != nil {
		t.Fatalf("run cancelled export: %v", err)
	}
	if finished == nil || textValue(finished["status"]) != "cancelled" {
		t.Fatalf("cancelled export job = %v", finished)
	}
	if storage.savedKey == "" {
		t.Fatal("export storage was not reached before cancellation")
	}
	if _, err := storage.Size(storage.savedKey); err == nil {
		t.Fatalf("cancelled export object %q was not deleted", storage.savedKey)
	}
	assertNoAudioExportAssets(t, server, videoID)
}

func assertNoAudioExportAssets(t *testing.T, server *Server, videoID string) {
	t.Helper()
	var assets int
	if err := server.db.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM media_assets WHERE video_id = ? AND mime_type IN ('audio/mpeg', 'audio/mp4')", videoID).Scan(&assets); err != nil {
		t.Fatalf("count audio assets: %v", err)
	}
	if assets != 0 {
		t.Fatalf("cancelled or failed export left %d audio assets", assets)
	}
}

func TestAudioExportProgressAndTimeoutHelpers(t *testing.T) {
	if progress, ok := audioProgress("out_time_us=500000", 1000); !ok || progress != 50 {
		t.Errorf("audioProgress halfway = (%d, %v), want (50, true)", progress, ok)
	}
	if progress, ok := audioProgress("out_time_ms=9000000", 1000); !ok || progress != 85 {
		t.Errorf("audioProgress clamp = (%d, %v), want (85, true)", progress, ok)
	}
	if _, ok := audioProgress("out_time_us=1", 0); ok {
		t.Error("audioProgress accepted an unknown duration")
	}
	if got := audioExportTimeout(0); got != 2*time.Minute {
		t.Errorf("audioExportTimeout(0) = %s, want 2m", got)
	}
	if got := audioExportTimeout(int64(^uint64(0) >> 1)); got != 6*time.Hour {
		t.Errorf("audioExportTimeout(huge) = %s, want 6h", got)
	}
}

func argIndex(args []string, want string) int {
	for index, arg := range args {
		if arg == want {
			return index
		}
	}
	return -1
}

func requireWhitelistBefore(t *testing.T, args []string, input string, inputIndex int) {
	t.Helper()
	flag := argIndex(args, "-protocol_whitelist")
	if flag < 0 || flag+1 >= len(args) || args[flag+1] != "file,pipe" {
		t.Fatalf("args = %v, want -protocol_whitelist file,pipe", args)
	}
	if inputIndex < 0 || args[inputIndex] != input || flag+1 >= inputIndex {
		t.Fatalf("whitelist must come before input %q: %v", input, args)
	}
}

func TestAudioExportArgsRestrictProtocols(t *testing.T) {
	probe := audioProbeArgs("/media/source.mp4")
	requireWhitelistBefore(t, probe, "/media/source.mp4", len(probe)-1)

	for _, format := range []audioExportFormat{{extension: ".mp3"}, {extension: ".m4a"}} {
		args := audioEncodeArgs("/media/source.mp4", "/out/audio"+format.extension, format)
		requireWhitelistBefore(t, args, "/media/source.mp4", argIndex(args, "-i")+1)
		if i := argIndex(args, "-progress"); i < 0 || args[i+1] != "pipe:1" {
			t.Fatalf("args = %v, want -progress pipe:1", args)
		}
		if args[len(args)-1] != "/out/audio"+format.extension {
			t.Fatalf("output must be last: %v", args)
		}
	}
}

func TestAudioExportFilenameSharedLabel(t *testing.T) {
	if got := audioExportFilename("課程", ".mp3"); got != "課程-音訊.mp3" {
		t.Fatalf("filename = %q", got)
	}
}
