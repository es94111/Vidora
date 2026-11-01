package media

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// stubStorage serves one in-memory object so range handling can be tested
// without touching the filesystem.
type stubStorage struct {
	content []byte
	sizeErr error
	openErr error
}

func (s *stubStorage) Save(key, sourcePath, contentType string) (string, error) { return key, nil }
func (s *stubStorage) Size(key string) (int64, error) {
	if s.sizeErr != nil {
		return 0, s.sizeErr
	}
	return int64(len(s.content)), nil
}
func (s *stubStorage) OpenRange(key string, start, end int64) (io.ReadCloser, int64, error) {
	if s.openErr != nil {
		return nil, 0, s.openErr
	}
	if start < 0 || start > int64(len(s.content)) {
		start = int64(len(s.content))
	}
	return io.NopCloser(bytes.NewReader(s.content[start:])), int64(len(s.content)), nil
}
func (s *stubStorage) DownloadTo(key, destination string) error { return nil }
func (s *stubStorage) Delete(key string) error                  { return nil }

func TestParseRangeMatchesPython(t *testing.T) {
	const size = 100
	cases := []struct {
		header  string
		start   int64
		end     int64
		partial bool
		ok      bool
	}{
		{"", 0, 99, false, true},
		{"bytes=0-9", 0, 9, true, true},
		{"bytes=10-", 10, 99, true, true},
		{"bytes=-10", 90, 99, true, true},
		{"bytes=-200", 0, 99, true, true},
		{"bytes=90-200", 90, 99, true, true},
		{"bytes=99-99", 99, 99, true, true},
		{"bytes=0-0", 0, 0, true, true},
		{"bytes=100-", 0, 0, true, false},
		{"bytes=50-10", 0, 0, true, false},
		{"bytes=-0", 0, 0, true, false},
		{"bytes=-", 0, 0, true, false},
		{"bytes=abc-def", 0, 0, true, false},
		{"bytes=0-9,20-29", 0, 0, true, false},
		{"items=0-9", 0, 0, true, false},
		{"bytes=0 -9", 0, 0, true, false},
	}
	for _, testCase := range cases {
		resolved, ok := ParseRange(testCase.header, size)
		if ok != testCase.ok {
			t.Errorf("ParseRange(%q) ok = %v, want %v", testCase.header, ok, testCase.ok)
			continue
		}
		if !ok {
			continue
		}
		if resolved.Start != testCase.start || resolved.End != testCase.end {
			t.Errorf("ParseRange(%q) = %d-%d, want %d-%d",
				testCase.header, resolved.Start, resolved.End, testCase.start, testCase.end)
		}
		if resolved.Partial != testCase.partial {
			t.Errorf("ParseRange(%q) partial = %v, want %v", testCase.header, resolved.Partial, testCase.partial)
		}
	}
}

func TestParseRangeOnEmptyObject(t *testing.T) {
	if resolved, ok := ParseRange("", 0); !ok || resolved.End != -1 {
		t.Fatalf("empty object without Range = %+v, %v", resolved, ok)
	}
	for _, header := range []string{"bytes=0-", "bytes=-1", "bytes=0-0"} {
		if _, ok := ParseRange(header, 0); ok {
			t.Fatalf("ParseRange(%q) on an empty object should be unsatisfiable", header)
		}
	}
}

func serveRange(t *testing.T, content string, header string, opts ServeOptions) *httptest.ResponseRecorder {
	t.Helper()
	storage := &stubStorage{content: []byte(content)}
	request := httptest.NewRequest(http.MethodGet, "/api/videos/v/stream", nil)
	if header != "" {
		request.Header.Set("Range", header)
	}
	recorder := httptest.NewRecorder()
	ServeObject(recorder, request, storage, opts)
	return recorder
}

func TestServeObjectWholeObject(t *testing.T) {
	recorder := serveRange(t, "0123456789", "", ServeOptions{
		Key: "clip.webm", MimeType: PlaybackMimeType, Filename: "影片 一.webm",
	})
	result := recorder.Result()
	defer result.Body.Close()
	if result.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", result.StatusCode)
	}
	if got := result.Header.Get("Accept-Ranges"); got != "bytes" {
		t.Fatalf("Accept-Ranges = %q", got)
	}
	if got := result.Header.Get("Content-Length"); got != "10" {
		t.Fatalf("Content-Length = %q", got)
	}
	if got := result.Header.Get("Content-Range"); got != "" {
		t.Fatalf("Content-Range = %q, want empty", got)
	}
	if got := result.Header.Get("Content-Type"); got != PlaybackMimeType {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := result.Header.Get("Cache-Control"); got != "private, max-age=0, must-revalidate" {
		t.Fatalf("Cache-Control = %q", got)
	}
	wantDisposition := "attachment; filename*=UTF-8''%E5%BD%B1%E7%89%87%20%E4%B8%80.webm"
	if got := result.Header.Get("Content-Disposition"); got != wantDisposition {
		t.Fatalf("Content-Disposition = %q", got)
	}
	body, _ := io.ReadAll(result.Body)
	if string(body) != "0123456789" {
		t.Fatalf("body = %q", body)
	}
}

func TestServeObjectPartialContent(t *testing.T) {
	for _, testCase := range []struct {
		header  string
		status  int
		content string
		cr      string
	}{
		{"bytes=2-5", 206, "2345", "bytes 2-5/10"},
		{"bytes=8-", 206, "89", "bytes 8-9/10"},
		{"bytes=-3", 206, "789", "bytes 7-9/10"},
		{"bytes=5-999", 206, "56789", "bytes 5-9/10"},
	} {
		recorder := serveRange(t, "0123456789", testCase.header, ServeOptions{Key: "clip.webm"})
		result := recorder.Result()
		body, _ := io.ReadAll(result.Body)
		result.Body.Close()
		if result.StatusCode != testCase.status {
			t.Errorf("%s status = %d", testCase.header, result.StatusCode)
		}
		if got := result.Header.Get("Content-Range"); got != testCase.cr {
			t.Errorf("%s Content-Range = %q, want %q", testCase.header, got, testCase.cr)
		}
		if string(body) != testCase.content {
			t.Errorf("%s body = %q, want %q", testCase.header, body, testCase.content)
		}
		if got := result.Header.Get("Content-Length"); got != strconv.Itoa(len(testCase.content)) {
			t.Errorf("%s Content-Length = %q", testCase.header, got)
		}
	}
}

func TestServeObjectUnsatisfiable(t *testing.T) {
	for _, header := range []string{"bytes=99-", "bytes=5-1", "bytes=-0", "bytes=-", "bytes=abc"} {
		recorder := serveRange(t, "0123456789", header, ServeOptions{Key: "clip.webm"})
		result := recorder.Result()
		result.Body.Close()
		if result.StatusCode != http.StatusRequestedRangeNotSatisfiable {
			t.Errorf("%s status = %d", header, result.StatusCode)
		}
		if got := result.Header.Get("Content-Range"); got != "bytes */10" {
			t.Errorf("%s Content-Range = %q", header, got)
		}
		if got := result.Header.Get("Content-Length"); got != "0" {
			t.Errorf("%s Content-Length = %q", header, got)
		}
	}
}

func TestServeObjectForbidden(t *testing.T) {
	recorder := serveRange(t, "0123456789", "", ServeOptions{
		Key:     "clip.webm",
		Allowed: func() bool { return false },
	})
	result := recorder.Result()
	result.Body.Close()
	if result.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d", result.StatusCode)
	}
	if got := result.Header.Get("Content-Range"); got != "" {
		t.Fatalf("Content-Range should not be set: %q", got)
	}
	var payload map[string]any
	if err := decodeJSON(recorder.Body, &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload["error"] != "影片觀看授權已失效。" {
		t.Fatalf("error = %v", payload["error"])
	}
}

func TestServeObjectStopsWhenAuthorizationIsRevokedMidStream(t *testing.T) {
	content := bytes.Repeat([]byte("a"), 3<<20)
	storage := &stubStorage{content: content}
	calls := 0
	allowed := func() bool {
		calls++
		return calls == 1
	}
	clock := time.Unix(0, 0)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/videos/v/stream", nil)
	ServeObject(recorder, request, storage, ServeOptions{
		Key:             "clip.webm",
		Allowed:         allowed,
		RecheckInterval: time.Second,
		Now: func() time.Time {
			clock = clock.Add(2 * time.Second)
			return clock
		},
	})
	body := recorder.Body.Bytes()
	if len(body) >= len(content) {
		t.Fatalf("stream should have been cut short, wrote %d of %d bytes", len(body), len(content))
	}
	if calls < 2 {
		t.Fatalf("authorization was only checked %d time(s)", calls)
	}
}

func TestServeObjectMissingObject(t *testing.T) {
	storage := &stubStorage{sizeErr: os.ErrNotExist}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/videos/v/stream", nil)
	ServeObject(recorder, request, storage, ServeOptions{Key: "nope.webm"})
	result := recorder.Result()
	result.Body.Close()
	if result.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d", result.StatusCode)
	}
	var payload map[string]any
	if err := decodeJSON(recorder.Body, &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload["error"] != "無法讀取影片檔案。" {
		t.Fatalf("error = %v", payload["error"])
	}
}

func TestServeObjectUsesCustomErrorWriter(t *testing.T) {
	storage := &stubStorage{sizeErr: errors.New("boom")}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/videos/v/stream", nil)
	called := 0
	ServeObject(recorder, request, storage, ServeOptions{
		Key: "clip.webm",
		ErrorWriter: func(w http.ResponseWriter, status int, message string) {
			called++
			w.WriteHeader(status)
		},
	})
	if called != 1 {
		t.Fatalf("custom writer called %d times", called)
	}
}

func TestServeObjectWithLocalStorage(t *testing.T) {
	storage, _ := newTestStorage(t)
	source := filepath.Join(t.TempDir(), "clip.webm")
	writeFile(t, source, "abcdefghij")
	if _, err := storage.Save("clip.webm", source, "video/webm"); err != nil {
		t.Fatalf("save: %v", err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/videos/v/stream", nil)
	request.Header.Set("Range", "bytes=3-5")
	recorder := httptest.NewRecorder()
	ServeObject(recorder, request, storage, ServeOptions{Key: "clip.webm", MimeType: "video/webm"})
	result := recorder.Result()
	body, _ := io.ReadAll(result.Body)
	result.Body.Close()
	if result.StatusCode != http.StatusPartialContent || string(body) != "def" {
		t.Fatalf("status = %d body = %q", result.StatusCode, body)
	}
}
