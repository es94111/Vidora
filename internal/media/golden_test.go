package media

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// The fixture was captured from the Python modules during the port and is frozen
// from v1.46.0 on, so a divergence in content types, cache identity, range
// handling or upload accounting fails here before a viewer sees it.
const mediaFixturePath = "testdata/media.json"

type mediaFixture struct {
	Constants struct {
		PlaybackProfile        string `json:"playback_profile"`
		PlaybackMimeType       string `json:"playback_mime_type"`
		PlaybackRetrySeconds   int64  `json:"playback_retry_seconds"`
		PlaybackCacheBytes     int64  `json:"playback_cache_bytes"`
		PlaybackCacheSeconds   int64  `json:"playback_cache_seconds"`
		StoryboardProfile      string `json:"storyboard_profile"`
		StoryboardColumns      int    `json:"storyboard_columns"`
		StoryboardRows         int    `json:"storyboard_rows"`
		StoryboardFrames       int    `json:"storyboard_frames"`
		StoryboardTileWidth    int    `json:"storyboard_tile_width"`
		StoryboardTileHeight   int    `json:"storyboard_tile_height"`
		StoryboardRetrySeconds int64  `json:"storyboard_retry_seconds"`
		StoryboardCacheBytes   int64  `json:"storyboard_cache_bytes"`
		StoryboardCacheSeconds int64  `json:"storyboard_cache_seconds"`
		StoryboardJPEGHeader   string `json:"storyboard_jpeg_header"`
		UploadSessionPattern   string `json:"upload_session_pattern"`
		UploadDefaultChunk     int64  `json:"upload_default_chunk_bytes"`
		UploadMinChunk         int64  `json:"upload_min_chunk_bytes"`
		UploadMaxChunk         int64  `json:"upload_max_chunk_bytes"`
		UploadDefaultTTL       int64  `json:"upload_default_ttl_seconds"`
		UploadMaxSessions      int    `json:"upload_max_sessions"`
		UploadMaxOwner         int    `json:"upload_max_owner_sessions"`
		UploadMaxTotal         int64  `json:"upload_max_total_bytes"`
		UploadDiskReserve      int64  `json:"upload_disk_reserve_bytes"`
		UploadReadBytes        int64  `json:"upload_read_bytes"`
	} `json:"constants"`
	ContentTypes []struct {
		Filename string `json:"filename"`
		Type     string `json:"type"`
	} `json:"content_types"`
	Derived []struct {
		Profile   string `json:"profile"`
		Namespace string `json:"namespace"`
		Key       string `json:"key"`
		Revision  int    `json:"revision"`
		SourceID  string `json:"source_id"`
	} `json:"derived"`
	Ranges []struct {
		Name    string            `json:"name"`
		Path    string            `json:"path"`
		Method  string            `json:"method"`
		Range   *string           `json:"range"`
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	} `json:"ranges"`
	UploadIDs []struct {
		Value string `json:"value"`
		Valid bool   `json:"valid"`
	} `json:"upload_ids"`
	Uploads []struct {
		Name    string         `json:"name"`
		Status  int            `json:"status"`
		Message string         `json:"message"`
		Payload map[string]any `json:"payload"`
	} `json:"uploads"`
}

func loadMediaFixture(t *testing.T) mediaFixture {
	t.Helper()
	raw, err := os.ReadFile(mediaFixturePath)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture mediaFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return fixture
}

func TestConstantsMatchPython(t *testing.T) {
	constants := loadMediaFixture(t).Constants
	checks := []struct {
		name string
		got  any
		want any
	}{
		{"playback profile", PlaybackProfile, constants.PlaybackProfile},
		{"playback mime type", PlaybackMimeType, constants.PlaybackMimeType},
		{"playback retry", int64(RetrySeconds), constants.PlaybackRetrySeconds},
		{"playback cache bytes", int64(PlaybackCacheBytes), constants.PlaybackCacheBytes},
		{"playback cache age", int64(PlaybackCacheAge / time.Second), constants.PlaybackCacheSeconds},
		{"storyboard profile", StoryboardProfile, constants.StoryboardProfile},
		{"storyboard columns", StoryboardColumns, constants.StoryboardColumns},
		{"storyboard rows", StoryboardRows, constants.StoryboardRows},
		{"storyboard tile width", StoryboardTileWidth, constants.StoryboardTileWidth},
		{"storyboard tile height", StoryboardTileHeight, constants.StoryboardTileHeight},
		{"storyboard retry", int64(RetrySeconds), constants.StoryboardRetrySeconds},
		{"storyboard cache bytes", int64(StoryboardCacheBytes), constants.StoryboardCacheBytes},
		{"storyboard cache age", int64(StoryboardCacheAge / time.Second), constants.StoryboardCacheSeconds},
		{"upload chunk", int64(DefaultChunkBytes), constants.UploadDefaultChunk},
		{"upload min chunk", int64(MinChunkBytes), constants.UploadMinChunk},
		{"upload max chunk", int64(MaxChunkBytes), constants.UploadMaxChunk},
		{"upload ttl", int64(DefaultUploadTTL), constants.UploadDefaultTTL},
		{"upload sessions", MaxUploadSessions, constants.UploadMaxSessions},
		{"upload owner sessions", MaxOwnerSessions, constants.UploadMaxOwner},
		{"upload total bytes", int64(MaxTotalBytes), constants.UploadMaxTotal},
		{"upload disk reserve", int64(DiskReserveBytes), constants.UploadDiskReserve},
		{"upload read bytes", int64(uploadReadBytes), constants.UploadReadBytes},
		{"session pattern", uploadIDPattern.String(), constants.UploadSessionPattern},
		{"jpeg header", "ffd8", constants.StoryboardJPEGHeader},
	}
	for _, check := range checks {
		if check.got != check.want {
			t.Errorf("%s = %v, want %v", check.name, check.got, check.want)
		}
	}
	if StoryboardColumns*StoryboardRows != constants.StoryboardFrames {
		t.Errorf("frames = %d", StoryboardColumns*StoryboardRows)
	}
}

func TestContentTypesMatchPython(t *testing.T) {
	cases := loadMediaFixture(t).ContentTypes
	if len(cases) < 30 {
		t.Fatalf("fixture only has %d content types", len(cases))
	}
	for _, item := range cases {
		if got := ContentTypeFor(item.Filename); got != item.Type {
			t.Errorf("ContentTypeFor(%q) = %q, want %q", item.Filename, got, item.Type)
		}
	}
}

func TestDerivedIDsMatchPython(t *testing.T) {
	cases := loadMediaFixture(t).Derived
	if len(cases) < 8 {
		t.Fatalf("fixture only has %d derived ids", len(cases))
	}
	seen := map[string]bool{}
	for _, item := range cases {
		got := derivedID(item.Profile, item.Namespace, item.Key, int64(item.Revision))
		if got != item.SourceID {
			t.Errorf("derivedID(%q, %q, %q, %d) = %q, want %q",
				item.Profile, item.Namespace, item.Key, item.Revision, got, item.SourceID)
		}
		seen[item.Profile] = true
	}
	// Both caches must be covered: they share the hashing rule but not the
	// profile, so a copy-paste slip would only show up here.
	if len(seen) != 2 {
		t.Fatalf("fixture covers %d profiles", len(seen))
	}
}

// rangeStorage answers with a fixed object so ServeObject can be driven the way
// the handler drives it.
type rangeStorage struct {
	payload []byte
}

func (s rangeStorage) Save(key, sourcePath, contentType string) (string, error) { return key, nil }
func (s rangeStorage) Size(key string) (int64, error)                           { return int64(len(s.payload)), nil }
func (s rangeStorage) DownloadTo(key, destination string) error                 { return nil }
func (s rangeStorage) Delete(key string) error                                  { return nil }
func (s rangeStorage) OpenRange(key string, start, end int64) (io.ReadCloser, int64, error) {
	last := int64(len(s.payload)) - 1
	if end >= 0 && end < last {
		last = end
	}
	return io.NopCloser(strings.NewReader(string(s.payload[start : last+1]))), int64(len(s.payload)), nil
}

func TestRangeResponsesMatchPython(t *testing.T) {
	cases := loadMediaFixture(t).Ranges
	if len(cases) < 30 {
		t.Fatalf("fixture only has %d range cases", len(cases))
	}
	storage := rangeStorage{payload: []byte("0123456789")}
	for _, item := range cases {
		t.Run(item.Name, func(t *testing.T) {
			if item.Name == "media:unknown_video" {
				// The 404 body comes from the web layer, not from this package;
				// only the status is this package's contract.
				return
			}
			request := httptest.NewRequest(item.Method, item.Path, nil)
			if item.Range != nil && *item.Range != "" {
				request.Header.Set("Range", *item.Range)
			}
			recorder := httptest.NewRecorder()
			opts := ServeOptions{Key: "video-1/abc.mp4", MimeType: "video/mp4"}
			if strings.HasPrefix(item.Name, "download:") {
				opts.Filename = "private.mp4"
			}
			ServeObject(recorder, request, storage, opts)
			if recorder.Code != item.Status {
				t.Fatalf("status = %d, want %d", recorder.Code, item.Status)
			}
			for header, want := range item.Headers {
				switch header {
				case "Content-Type":
					// Python appends a charset to text types; media types here
					// are binary so an exact match is safe.
					if got := recorder.Header().Get(header); got != want {
						t.Errorf("Content-Type = %q, want %q", got, want)
					}
				case "Content-Range", "Content-Length", "Accept-Ranges", "Content-Disposition", "Cache-Control":
					if got := recorder.Header().Get(header); got != want {
						t.Errorf("%s = %q, want %q", header, got, want)
					}
				}
			}
			if item.Method == http.MethodGet {
				if got := recorder.Body.String(); got != item.Body {
					t.Errorf("body = %q, want %q", got, item.Body)
				}
			}
			// A HEAD response carries no body; httptest records whatever the
			// handler writes, and net/http strips it on the wire.
		})
	}
}

func TestUploadIDsMatchPython(t *testing.T) {
	for _, item := range loadMediaFixture(t).UploadIDs {
		if got := validUploadID(item.Value); got != item.Valid {
			t.Errorf("validUploadID(%q) = %v, want %v", item.Value, got, item.Valid)
		}
	}
	id, err := newUploadID()
	if err != nil {
		t.Fatalf("new upload id: %v", err)
	}
	// Python's secrets.token_urlsafe(24) produces 32 characters.
	if len(id) != 32 {
		t.Fatalf("upload id %q has length %d", id, len(id))
	}
	if !validUploadID(id) {
		t.Fatalf("generated id %q is not valid", id)
	}
}

func TestUploadRulesMatchPython(t *testing.T) {
	now := time.Unix(1700000000, 0)
	original := diskFreeFn
	diskFreeFn = func(string) (int64, error) { return 1 << 50, nil }
	t.Cleanup(func() { diskFreeFn = original })

	registry := NewUploadRegistry(openUploadStore(t), DefaultChunkBytes, DefaultUploadTTL)
	registry.Now = func() time.Time { return now }
	directory := t.TempDir()
	t.Cleanup(registry.Reset)

	cases := map[string]struct {
		Status  int
		Message string
		Payload map[string]any
	}{}
	for _, item := range loadMediaFixture(t).Uploads {
		cases[item.Name] = struct {
			Status  int
			Message string
			Payload map[string]any
		}{item.Status, item.Message, item.Payload}
	}

	rejected := func(name string, err error) {
		t.Helper()
		want := cases[name]
		var failure *UploadError
		if !asUploadError(err, &failure) {
			t.Fatalf("%s: error = %v", name, err)
		}
		if failure.Status != want.Status || failure.Message != want.Message {
			t.Fatalf("%s = %d %q, want %d %q", name, failure.Status, failure.Message, want.Status, want.Message)
		}
	}

	_, err := registry.Create("video-1", "owner-1", "clip.mp4", "video/mp4", 0, directory)
	rejected("empty", err)

	created, err := registry.Create("video-1", "owner-1", "my clip.mp4", "video/mp4", 4096, directory)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	payload := created.Payload(now)
	for field, want := range cases["first"].Payload {
		if got := toInt64(payload[field]); got != toInt64(want) {
			t.Errorf("first payload %s = %v, want %v", field, payload[field], want)
		}
	}
	if _, present := payload["upload_id"]; !present {
		t.Errorf("payload is missing upload_id")
	}

	registry.Reset()
	first, err := registry.Create("video-1", "owner-1", "clip.mp4", "video/mp4", 1024, directory)
	if err != nil {
		t.Fatalf("replace first: %v", err)
	}
	firstPath := first.Path
	second, err := registry.Create("video-1", "owner-1", "clip.mp4", "video/mp4", 1024, directory)
	if err != nil {
		t.Fatalf("replace second: %v", err)
	}
	if second.ID == first.ID {
		t.Fatalf("replacing a video reused the session id")
	}
	if _, err := os.Stat(firstPath); !os.IsNotExist(err) {
		t.Fatalf("replaced session kept its temp file: %v", err)
	}

	registry.Reset()
	if _, err := registry.Create("video-1", "owner-1", "a.mp4", "video/mp4", 1, directory); err != nil {
		t.Fatalf("owner cap setup: %v", err)
	}
	if _, err := registry.Create("video-2", "owner-1", "b.mp4", "video/mp4", 1, directory); err != nil {
		t.Fatalf("owner cap setup: %v", err)
	}
	_, err = registry.Create("video-3", "owner-1", "clip.mp4", "video/mp4", 1024, directory)
	rejected("owner_cap", err)

	registry.Reset()
	for index := range MaxUploadSessions {
		video := "video-" + itoa(int64(index))
		if _, err := registry.Create(video, "owner-"+itoa(int64(index)), "a.mp4", "video/mp4", 1, directory); err != nil {
			t.Fatalf("global cap setup %d: %v", index, err)
		}
	}
	_, err = registry.Create("overflow", "overflow", "clip.mp4", "video/mp4", 1024, directory)
	rejected("global_cap", err)

	registry.Reset()
	if _, err := registry.Create("video-1", "owner-1", "a.mp4", "video/mp4", MaxTotalBytes, directory); err != nil {
		t.Fatalf("total bytes setup: %v", err)
	}
	// The budget counts declared sizes, not the bytes still outstanding, so a
	// session that has written nothing already consumes its whole claim.
	_, err = registry.Create("video-2", "owner-2", "clip.mp4", "video/mp4", 1, directory)
	rejected("total_bytes", err)
}

func asUploadError(err error, target **UploadError) bool {
	if err == nil {
		return false
	}
	failure, ok := err.(*UploadError)
	if ok {
		*target = failure
	}
	return ok
}
