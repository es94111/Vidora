package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/speech"
	"github.com/es94111/vidora/internal/store"
)

// tinyVideo renders one second of black so the duration probe and the media
// swap see a real recording instead of arbitrary bytes.
func tinyVideo(t *testing.T) []byte {
	t.Helper()
	if !speech.HasFFmpeg() || !speech.HasFFprobe() {
		t.Skip("the completion step needs ffmpeg and ffprobe")
	}
	path := filepath.Join(t.TempDir(), "clip.mp4")
	command := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi",
		"-i", "color=c=black:s=64x64:d=1", "-pix_fmt", "yuv420p", "-y", path)
	if output, err := command.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot render a fixture: %v (%s)", err, output)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

// sparseLongVideo has two frames far apart, so it probes as >7 days without
// making the upload test transfer days of video data.
func sparseLongVideo(t *testing.T) []byte {
	t.Helper()
	if !speech.HasFFmpeg() || !speech.HasFFprobe() {
		t.Skip("the duration probe needs ffmpeg and ffprobe")
	}
	path := filepath.Join(t.TempDir(), "long.mp4")
	command := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi",
		"-i", "color=c=black:s=64x64:r=1:d=2",
		"-vf", `setpts=if(eq(N\,0)\,0\,691201/TB)`,
		"-fps_mode", "vfr", "-frames:v", "2", "-c:v", "libx264", "-preset", "ultrafast",
		"-video_track_timescale", "1000", "-y", path)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg cannot render a long-duration fixture: %v (%s)", err, output)
	}
	durationMS, ok := speech.ProbeDurationMS(context.Background(), path)
	if !ok || durationMS <= 7*24*3600*1000 {
		t.Fatalf("fixture duration = %dms (probed: %v), want >7 days", durationMS, ok)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

// uploadTestServer wires a resumable-upload registry and a data directory so
// the whole chunked protocol is reachable, exactly as main.go wires it.
func uploadTestServer(t *testing.T) (*Server, *auth.Manager) {
	t.Helper()
	directory := t.TempDir()
	storage, err := media.NewLocalStorage(directory)
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	server, manager, _ := adminTestServerWith(t, func(options *Options) {
		options.Store = store.New(options.DB)
		options.DataDir = directory
		options.Media = storage
		options.Uploads = media.NewUploadRegistry(options.Store, 0, 0)
	})
	return server, manager
}

// uploadRequest sends a body with an explicit Content-Length, which the chunk
// protocol requires.
func uploadRequest(t *testing.T, server *Server, method, target string, cookie *http.Cookie,
	contentType string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	headers := map[string]string{"Content-Length": fmt.Sprint(len(body))}
	if contentType != "" {
		headers["Content-Type"] = contentType
	}
	return adminRequestWithHeaders(t, server, method, target, cookie, headers, body, int64(len(body)))
}

func TestValidateUploadAtConfiguredLimit(t *testing.T) {
	t.Setenv("VIDORA_MAX_UPLOAD_BYTES", "8_388_608")
	got, err := validateUpload("clip.mp4", "video/mp4", 8<<20)
	if err != nil || got != "video/mp4" {
		t.Fatalf("at configured limit = %q, %v", got, err)
	}
}

func TestUploadMediaNeedsASizedBody(t *testing.T) {
	server, manager := uploadTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID, _ := seedVideo(t, server)

	// A replacement upload is sized from Content-Length, so a request without
	// one looks like an empty file rather than a streamed body.
	recorder := adminRequestWithHeaders(t, server, http.MethodPut,
		"/api/videos/"+videoID+"/media?filename=clip.mp4", cookie,
		map[string]string{"Content-Type": "video/mp4"}, nil, -1)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", recorder.Code, recorder.Body)
	}
	if message := textValue(decodeJSON(t, recorder)["error"]); message != "影片檔案是空的。" {
		t.Fatalf("error = %q", message)
	}
}

func TestUploadMediaRefusesUnknownVideo(t *testing.T) {
	server, manager := uploadTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	missing := "00000000-0000-4000-8000-000000000000"

	recorder := uploadRequest(t, server, http.MethodPut,
		"/api/videos/"+missing+"/media?filename=clip.mp4", cookie, "video/mp4", []byte("data"))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", recorder.Code, recorder.Body)
	}
	if message := textValue(decodeJSON(t, recorder)["error"]); message != "找不到這部影片。" {
		t.Fatalf("error = %q", message)
	}
}

func TestUploadMediaRefusesActiveJob(t *testing.T) {
	server, manager := uploadTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID, _ := seedVideo(t, server)
	ctx := context.Background()

	job, err := server.store.CreateJob(ctx, store.JobOptions{
		VideoID: videoID, Kind: "pipeline", Owner: pointerTo(adminTestStaff),
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if job == nil {
		t.Fatal("job was not created")
	}

	recorder := uploadRequest(t, server, http.MethodPut,
		"/api/videos/"+videoID+"/media?filename=clip.mp4", cookie, "video/mp4", []byte("data"))
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (%s)", recorder.Code, recorder.Body)
	}
	want := "這部影片正在背景處理，請等待完成後再替換檔案。"
	if message := textValue(decodeJSON(t, recorder)["error"]); message != want {
		t.Fatalf("error = %q, want %q", message, want)
	}
}

func TestUploadMediaRejectsUnsupportedExtension(t *testing.T) {
	server, manager := uploadTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID, _ := seedVideo(t, server)

	recorder := uploadRequest(t, server, http.MethodPut,
		"/api/videos/"+videoID+"/media?filename=notes.txt&unused=%ZZ", cookie, "text/plain", []byte("hello"))
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want 415 (%s)", recorder.Code, recorder.Body)
	}
	if message := textValue(decodeJSON(t, recorder)["error"]); message != "支援 MP4、MOV、WebM、MKV、AVI、MPG 格式。" {
		t.Fatalf("error = %q", message)
	}
}

func TestUploadMediaAcceptsVideoOverSevenDays(t *testing.T) {
	t.Setenv("VIDORA_MAX_DURATION_SECONDS", "1") // An old deployment setting must not cap uploads.
	server, manager := uploadTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID, _ := seedVideo(t, server)
	payload := sparseLongVideo(t)

	recorder := uploadRequest(t, server, http.MethodPut,
		"/api/videos/"+videoID+"/media?filename=long.mp4", cookie, "video/mp4", payload)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", recorder.Code, recorder.Body)
	}
	video := decodeJSON(t, recorder)["video"].(map[string]any)
	if durationMS := numberOf(video["duration_ms"]); durationMS <= 7*24*3600*1000 {
		t.Fatalf("saved duration = %dms, want >7 days", durationMS)
	}

	config := adminRequest(t, server, http.MethodGet, "/api/config", cookie, "", nil)
	if config.Code != http.StatusOK {
		t.Fatalf("config status = %d (%s)", config.Code, config.Body)
	}
	if durationLimit := numberOf(decodeJSON(t, config)["max_duration_seconds"]); durationLimit != 0 {
		t.Fatalf("config max_duration_seconds = %d, want 0 (unlimited)", durationLimit)
	}
}

func TestResumableUploadAcceptsVideoOverSevenDays(t *testing.T) {
	server, manager := uploadTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID, _ := seedVideo(t, server)
	payload := sparseLongVideo(t)
	create := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/uploads", cookie,
		"application/json", map[string]any{
			"filename": "long.mp4", "size": int64(len(payload)), "content_type": "video/mp4",
		})
	if create.Code != http.StatusCreated {
		t.Fatalf("create status = %d (%s)", create.Code, create.Body)
	}
	uploadID := textValue(decodeJSON(t, create)["upload"].(map[string]any)["upload_id"])
	chunk := uploadRequest(t, server, http.MethodPut,
		"/api/videos/"+videoID+"/uploads/"+uploadID+"?offset=0", cookie,
		"application/octet-stream", payload)
	if chunk.Code != http.StatusOK {
		t.Fatalf("chunk status = %d (%s)", chunk.Code, chunk.Body)
	}
	complete := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/uploads/"+uploadID+"/complete", cookie, "application/json", map[string]any{})
	if complete.Code != http.StatusCreated {
		t.Fatalf("complete status = %d (%s)", complete.Code, complete.Body)
	}
	video := decodeJSON(t, complete)["video"].(map[string]any)
	if durationMS := numberOf(video["duration_ms"]); durationMS <= 7*24*3600*1000 {
		t.Fatalf("saved duration = %dms, want >7 days", durationMS)
	}
}

func TestResumableUploadRoundTrip(t *testing.T) {
	server, manager := uploadTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID, _ := seedVideo(t, server)
	ctx := context.Background()

	payload := tinyVideo(t)
	create := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/uploads", cookie,
		"application/json", map[string]any{
			"filename":     "clip.mp4",
			"size":         int64(len(payload)),
			"content_type": "video/mp4",
		})
	if create.Code != http.StatusCreated {
		t.Fatalf("create status = %d (%s)", create.Code, create.Body)
	}
	session := decodeJSON(t, create)["upload"].(map[string]any)
	uploadID := textValue(session["upload_id"])
	if textValue(session["filename"]) != "clip.mp4" {
		t.Fatalf("filename = %v", session["filename"])
	}

	half := len(payload) / 2
	first := uploadRequest(t, server, http.MethodPut,
		"/api/videos/"+videoID+"/uploads/"+uploadID+"?offset=0", cookie,
		"application/octet-stream", payload[:half])
	if first.Code != http.StatusOK {
		t.Fatalf("first chunk status = %d (%s)", first.Code, first.Body)
	}
	if offset := numberOf(decodeJSON(t, first)["upload"].(map[string]any)["offset"]); offset != int64(half) {
		t.Fatalf("offset = %d, want %d", offset, half)
	}

	// Status reports the same offset without consuming the session.
	status := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/uploads/"+uploadID, cookie, "", nil)
	if status.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", status.Code, status.Body)
	}

	second := uploadRequest(t, server, http.MethodPut,
		"/api/videos/"+videoID+"/uploads/"+uploadID+"?offset="+fmt.Sprint(half), cookie,
		"application/octet-stream", payload[half:])
	if second.Code != http.StatusOK {
		t.Fatalf("second chunk status = %d (%s)", second.Code, second.Body)
	}

	for _, bad := range []string{"3", "", "1&review_rounds=2"} {
		rejected := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/uploads/"+uploadID+"/complete?review_rounds="+bad, cookie, "application/json", map[string]any{})
		if rejected.Code != http.StatusBadRequest || textValue(decodeJSON(t, rejected)["error"]) != errReviewRounds.Error() {
			t.Fatalf("invalid review rounds: %d %s", rejected.Code, rejected.Body)
		}
	}
	for _, rejected := range []*httptest.ResponseRecorder{
		adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/uploads/"+uploadID+"/complete?review_rounds=2&review_rounds=%ZZ", cookie, "application/json", map[string]any{}),
		uploadRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/media?filename=clip.mp4&review_rounds=2&review_rounds=%ZZ", cookie, "video/mp4", payload),
	} {
		if rejected.Code != http.StatusBadRequest || textValue(decodeJSON(t, rejected)["error"]) != errReviewRounds.Error() {
			t.Fatalf("malformed query: %d %s", rejected.Code, rejected.Body)
		}
	}
	for _, bad := range []string{"language=not-a-language", "language_selection=bad", "language_selection=%ZZ", "language_selection=[]"} {
		rejected := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/uploads/"+uploadID+"/complete?auto_process=1&"+bad, cookie, "application/json", map[string]any{})
		if rejected.Code != http.StatusBadRequest {
			t.Fatalf("invalid %s consumed upload: %d", bad, rejected.Code)
		}
	}
	// An unrelated malformed field is still ignored on retry.
	complete := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/uploads/"+uploadID+"/complete?unused=%ZZ", cookie, "application/json", map[string]any{})
	if complete.Code != http.StatusCreated {
		t.Fatalf("complete status = %d (%s)", complete.Code, complete.Body)
	}
	updated, _ := decodeJSON(t, complete)["video"].(map[string]any)
	if textValue(updated["id"]) != videoID {
		t.Fatalf("video = %v", updated["id"])
	}

	assetID, err := server.store.LatestMediaAssetID(ctx, videoID)
	if err != nil || assetID == "" {
		t.Fatalf("latest asset = %q (%v)", assetID, err)
	}
	owner := adminTestStaff
	asset, err := server.store.GetMediaAsset(ctx, videoID, assetID, &owner)
	if err != nil {
		t.Fatalf("media asset: %v", err)
	}
	if asset == nil {
		t.Fatal("media asset was not stored")
	}
	if key := textValue(asset["storage_key"]); key == "" {
		t.Fatalf("storage_key = %q", key)
	}
	if textValue(asset["mime_type"]) == "" {
		t.Fatal("the asset was recorded without a media type")
	}

	// The session is single-use: completing again reports it is gone.
	again := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/uploads/"+uploadID+"/complete", cookie, "application/json", map[string]any{})
	if again.Code != http.StatusNotFound {
		t.Fatalf("second complete status = %d (%s)", again.Code, again.Body)
	}
}

func TestResumableUploadRefusesWrongOffset(t *testing.T) {
	server, manager := uploadTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID, _ := seedVideo(t, server)

	create := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/uploads", cookie,
		"application/json", map[string]any{
			"filename": "clip.mp4", "size": int64(8), "content_type": "video/mp4",
		})
	if create.Code != http.StatusCreated {
		t.Fatalf("create status = %d (%s)", create.Code, create.Body)
	}
	uploadID := textValue(decodeJSON(t, create)["upload"].(map[string]any)["upload_id"])

	recorder := uploadRequest(t, server, http.MethodPut,
		"/api/videos/"+videoID+"/uploads/"+uploadID+"?offset=4", cookie,
		"application/octet-stream", []byte("abcd"))
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (%s)", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	if message := textValue(payload["error"]); message != "上傳位置已變更，請從目前位置續傳。" {
		t.Fatalf("error = %q", message)
	}
	// The client resumes from wherever the server actually is.
	if offset := numberOf(payload["offset"]); offset != 0 {
		t.Fatalf("offset = %d, want 0", offset)
	}

	// A missing or negative offset is a bad request, not a conflict.
	for _, target := range []string{"", "?offset=-1", "?offset=abc"} {
		bad := uploadRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/uploads/"+uploadID+target,
			cookie, "application/octet-stream", []byte("abcd"))
		if bad.Code != http.StatusBadRequest {
			t.Fatalf("%q: status = %d, want 400 (%s)", target, bad.Code, bad.Body)
		}
	}
}

func TestResumableUploadUnknownSession(t *testing.T) {
	server, manager := uploadTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID, _ := seedVideo(t, server)
	missing := "00000000-0000-4000-8000-000000000000"

	cases := []struct {
		method string
		target string
		status int
	}{
		{http.MethodGet, "/api/videos/" + videoID + "/uploads/" + missing, http.StatusNotFound},
		{
			http.MethodPut, "/api/videos/" + videoID + "/uploads/" + missing + "?offset=0",
			http.StatusNotFound,
		},
		{http.MethodPost, "/api/videos/" + videoID + "/uploads/" + missing + "/complete", http.StatusNotFound},
		{http.MethodDelete, "/api/videos/" + videoID + "/uploads/" + missing, http.StatusNotFound},
	}
	for _, testCase := range cases {
		recorder := uploadRequest(t, server, testCase.method, testCase.target, cookie,
			"application/octet-stream", []byte("data"))
		if recorder.Code != testCase.status {
			t.Fatalf("%s %s: status = %d, want %d (%s)", testCase.method, testCase.target,
				recorder.Code, testCase.status, recorder.Body)
		}
	}
}

func TestCancelUploadRemovesTheSession(t *testing.T) {
	server, manager := uploadTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID, _ := seedVideo(t, server)

	create := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/uploads", cookie,
		"application/json", map[string]any{
			"filename": "clip.mp4", "size": int64(16), "content_type": "video/mp4",
		})
	if create.Code != http.StatusCreated {
		t.Fatalf("create status = %d (%s)", create.Code, create.Body)
	}
	uploadID := textValue(decodeJSON(t, create)["upload"].(map[string]any)["upload_id"])

	cancel := adminRequest(t, server, http.MethodDelete,
		"/api/videos/"+videoID+"/uploads/"+uploadID, cookie, "", nil)
	if cancel.Code != http.StatusOK {
		t.Fatalf("cancel status = %d (%s)", cancel.Code, cancel.Body)
	}
	status := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/uploads/"+uploadID, cookie, "", nil)
	if status.Code != http.StatusNotFound {
		t.Fatalf("status after cancel = %d (%s)", status.Code, status.Body)
	}

	// Cancelling twice reports the session as gone, with the cancel wording
	// rather than the append one.
	again := adminRequest(t, server, http.MethodDelete,
		"/api/videos/"+videoID+"/uploads/"+uploadID, cookie, "", nil)
	if again.Code != http.StatusNotFound {
		t.Fatalf("second cancel status = %d (%s)", again.Code, again.Body)
	}
	if message := textValue(decodeJSON(t, again)["error"]); message != "找不到這個上傳工作。" {
		t.Fatalf("error = %q", message)
	}
}

func pointerTo(value string) *string { return &value }
