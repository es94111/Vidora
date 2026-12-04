package media

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeS3 is a path-style object store: /<bucket>/<key>. It records the requests
// it saw so the signing headers can be asserted.
type fakeS3 struct {
	mu       sync.Mutex
	objects  map[string][]byte
	requests []*http.Request
	failWith int
	failBody string
	server   *httptest.Server
}

func newFakeS3(t *testing.T) (*fakeS3, *S3Storage) {
	t.Helper()
	store := &fakeS3{objects: map[string][]byte{}}
	server := httptest.NewServer(store)
	t.Cleanup(server.Close)
	storage := &S3Storage{
		Bucket:   "vidora-test",
		Region:   "ap-northeast-1",
		Endpoint: server.URL,
		Credentials: Credentials{
			AccessKey: "AKIAIOSFODNN7EXAMPLE",
			SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		},
		Client: server.Client(),
	}
	store.server = server
	return store, storage
}

func (f *fakeS3) record(request *http.Request) string {
	f.mu.Lock()
	f.requests = append(f.requests, request.Clone(request.Context()))
	f.mu.Unlock()
	return strings.TrimPrefix(request.URL.Path, "/vidora-test/")
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	failWith := f.failWith
	failBody := f.failBody
	f.mu.Unlock()
	if failWith != 0 {
		w.WriteHeader(failWith)
		_, _ = w.Write([]byte(failBody))
		return
	}
	if r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2" {
		// Bucket listing (the CheckBucket probe): the path is the bucket
		// itself, with no object key.
		f.record(r)
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></ListBucketResult>`))
		return
	}
	key := f.record(r)
	f.mu.Lock()
	content, found := f.objects[key]
	f.mu.Unlock()
	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.objects[key] = body
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	case http.MethodHead, http.MethodGet:
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		start, end, partial := 0, len(content)-1, false
		if header := r.Header.Get("Range"); header != "" {
			resolved, ok := ParseRange(header, int64(len(content)))
			if !ok {
				w.Header().Set("Content-Range", "bytes */"+itoa(int64(len(content))))
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			start, end, partial = int(resolved.Start), int(resolved.End), resolved.Partial
		}
		w.Header().Set("Content-Length", itoa(int64(end-start+1)))
		if partial {
			w.Header().Set("Content-Range", "bytes "+itoa(int64(start))+"-"+itoa(int64(end))+"/"+itoa(int64(len(content))))
			w.WriteHeader(http.StatusPartialContent)
		}
		if r.Method == http.MethodGet {
			w.Write(content[start : end+1])
		}
	case http.MethodDelete:
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.mu.Lock()
		delete(f.objects, key)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *fakeS3) lastRequest(t *testing.T, method string) *http.Request {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for index := len(f.requests) - 1; index >= 0; index-- {
		if f.requests[index].Method == method {
			return f.requests[index]
		}
	}
	t.Fatalf("no %s request was recorded", method)
	return nil
}

func TestS3SaveUploadsAndConsumesSource(t *testing.T) {
	store, storage := newFakeS3(t)
	source := filepath.Join(t.TempDir(), "clip.mp4")
	writeFile(t, source, "video-bytes")

	key, err := storage.Save("video-1/abc.mp4", source, "video/mp4")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if key != "video-1/abc.mp4" {
		t.Fatalf("key = %q", key)
	}
	store.mu.Lock()
	stored := string(store.objects["video-1/abc.mp4"])
	store.mu.Unlock()
	if stored != "video-bytes" {
		t.Fatalf("stored = %q", stored)
	}
	if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source should have been removed: %v", err)
	}
	request := store.lastRequest(t, http.MethodPut)
	if got := request.Header.Get("Content-Type"); got != "video/mp4" {
		t.Fatalf("Content-Type = %q", got)
	}
	authorization := request.Header.Get("Authorization")
	if !strings.HasPrefix(authorization, "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/") {
		t.Fatalf("Authorization = %q", authorization)
	}
	if !strings.Contains(authorization, "/ap-northeast-1/s3/aws4_request") {
		t.Fatalf("scope missing from %q", authorization)
	}
	// The signature must cover the payload hash and date headers.
	for _, header := range []string{"host", "x-amz-content-sha256", "x-amz-date", "content-type"} {
		if !strings.Contains(authorization, header) {
			t.Fatalf("SignedHeaders is missing %q: %q", header, authorization)
		}
	}
	if got := request.Header.Get("x-amz-content-sha256"); got != "UNSIGNED-PAYLOAD" {
		t.Fatalf("x-amz-content-sha256 = %q", got)
	}
}

func TestS3SaveKeepsSourceOnFailure(t *testing.T) {
	store, storage := newFakeS3(t)
	store.failWith = http.StatusForbidden
	source := filepath.Join(t.TempDir(), "clip.mp4")
	writeFile(t, source, "video-bytes")
	if _, err := storage.Save("video-1/abc.mp4", source, "video/mp4"); err == nil {
		t.Fatalf("save should fail")
	}
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("source should survive a failed upload: %v", err)
	}
}

func TestS3SizeUsesHead(t *testing.T) {
	store, storage := newFakeS3(t)
	store.objects["video-1/abc.mp4"] = []byte("0123456789")
	size, err := storage.Size("video-1/abc.mp4")
	if err != nil || size != 10 {
		t.Fatalf("size = %d, %v", size, err)
	}
	if _, err := storage.Size("video-1/missing.mp4"); err == nil {
		t.Fatalf("missing object should fail")
	}
}

func TestS3OpenRangePassesRangeHeader(t *testing.T) {
	store, storage := newFakeS3(t)
	store.objects["video-1/abc.mp4"] = []byte("0123456789")
	reader, size, err := storage.OpenRange("video-1/abc.mp4", 2, 4)
	if err != nil {
		t.Fatalf("open range: %v", err)
	}
	defer reader.Close()
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(body) != "234" {
		t.Fatalf("body = %q", body)
	}
	if size != 10 {
		t.Fatalf("size = %d, want 10 from Content-Range", size)
	}
	if got := store.lastRequest(t, http.MethodGet).Header.Get("Range"); got != "bytes=2-4" {
		t.Fatalf("Range = %q", got)
	}
}

func TestS3OpenRangeFallsBackToHead(t *testing.T) {
	store, storage := newFakeS3(t)
	store.objects["video-1/abc.mp4"] = []byte("0123456789")
	reader, size, err := storage.OpenRange("video-1/abc.mp4", 0, -1)
	if err != nil {
		t.Fatalf("open range: %v", err)
	}
	defer reader.Close()
	if size != 10 {
		t.Fatalf("size = %d", size)
	}
	body, _ := io.ReadAll(reader)
	if string(body) != "0123456789" {
		t.Fatalf("body = %q", body)
	}
}

func TestS3DownloadTo(t *testing.T) {
	store, storage := newFakeS3(t)
	store.objects["video-1/abc.mp4"] = []byte("payload")
	destination := filepath.Join(t.TempDir(), "copy.mp4")
	if err := storage.DownloadTo("video-1/abc.mp4", destination); err != nil {
		t.Fatalf("download: %v", err)
	}
	content, err := os.ReadFile(destination)
	if err != nil || string(content) != "payload" {
		t.Fatalf("content = %q, %v", content, err)
	}
}

func TestS3DeleteIsIdempotent(t *testing.T) {
	store, storage := newFakeS3(t)
	store.objects["video-1/abc.mp4"] = []byte("payload")
	if err := storage.Delete("video-1/abc.mp4"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := storage.Delete("video-1/abc.mp4"); err != nil {
		t.Fatalf("delete twice: %v", err)
	}
	store.mu.Lock()
	remaining := len(store.objects)
	store.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("object survived delete")
	}
}

func TestS3EncodePathEscapesSegments(t *testing.T) {
	if got := encodePath("video 1/a+b/c.mp4"); got != "video%201/a%2Bb/c.mp4" {
		t.Fatalf("encodePath = %q", got)
	}
}

func TestNewS3StorageRequiresConfiguration(t *testing.T) {
	if _, err := NewS3Storage("", "us-east-1", ""); err == nil {
		t.Fatalf("empty bucket should fail")
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	if _, err := NewS3Storage("bucket", "us-east-1", ""); !errors.Is(err, ErrS3NotConfigured) {
		t.Fatalf("missing credentials = %v", err)
	}
	// A custom endpoint is trusted to handle its own auth (used by tests and
	// S3-compatible servers), so it does not require AWS keys.
	if _, err := NewS3Storage("bucket", "", "http://127.0.0.1:9000"); err != nil {
		t.Fatalf("custom endpoint = %v", err)
	}
}

func TestS3SessionTokenIsSigned(t *testing.T) {
	store, storage := newFakeS3(t)
	storage.Credentials.SessionToken = "session-token"
	store.objects["video-1/abc.mp4"] = []byte("payload")
	if _, err := storage.Size("video-1/abc.mp4"); err != nil {
		t.Fatalf("size: %v", err)
	}
	request := store.lastRequest(t, http.MethodHead)
	if got := request.Header.Get("x-amz-security-token"); got != "session-token" {
		t.Fatalf("x-amz-security-token = %q", got)
	}
	if !strings.Contains(request.Header.Get("Authorization"), "x-amz-security-token") {
		t.Fatalf("token header was not signed: %q", request.Header.Get("Authorization"))
	}
}

func TestS3StorageWithCredentialsUsesGivenKeys(t *testing.T) {
	storage, err := NewS3StorageWithCredentials("bucket", "", "https://example.megas4.com",
		Credentials{AccessKey: "given-access", SecretKey: "given-secret"})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if storage.Credentials.AccessKey != "given-access" || storage.Credentials.SecretKey != "given-secret" {
		t.Fatalf("credentials = %+v", storage.Credentials)
	}
	if storage.Region != "us-east-1" {
		t.Fatalf("region = %q, want the us-east-1 default", storage.Region)
	}
	if _, err := NewS3StorageWithCredentials("bucket", "", "", Credentials{}); !errors.Is(err, ErrS3NotConfigured) {
		t.Fatalf("real AWS without keys = %v, want ErrS3NotConfigured", err)
	}
}

func TestS3UploadStreamsWithoutLocalFile(t *testing.T) {
	store, storage := newFakeS3(t)
	body := strings.NewReader("archive-bytes")
	if err := storage.Upload(context.Background(), "backups/a.vdb", body, int64(len("archive-bytes")), "application/octet-stream"); err != nil {
		t.Fatalf("upload: %v", err)
	}
	store.mu.Lock()
	stored := string(store.objects["backups/a.vdb"])
	store.mu.Unlock()
	if stored != "archive-bytes" {
		t.Fatalf("stored = %q", stored)
	}
	request := store.lastRequest(t, http.MethodPut)
	if request.Header.Get("Authorization") == "" {
		t.Fatal("upload request was not signed")
	}
}

func TestS3CheckBucket(t *testing.T) {
	store, storage := newFakeS3(t)
	if err := storage.CheckBucket(context.Background()); err != nil {
		t.Fatalf("check bucket: %v", err)
	}
	request := store.lastRequest(t, http.MethodGet)
	if request.URL.Query().Get("list-type") != "2" {
		t.Fatalf("probe query = %q", request.URL.RawQuery)
	}
	store.mu.Lock()
	store.failWith = http.StatusForbidden
	store.mu.Unlock()
	if err := storage.CheckBucket(context.Background()); err == nil {
		t.Fatal("check bucket against a rejecting server succeeded")
	}
}

func TestS3ErrorSurfacesXMLCodeAndMessage(t *testing.T) {
	store, storage := newFakeS3(t)
	store.mu.Lock()
	store.failWith = http.StatusForbidden
	store.failBody = `<?xml version="1.0" encoding="UTF-8"?>` +
		`<Error><Code>SignatureDoesNotMatch</Code>` +
		`<Message>The request signature we calculated does not match</Message></Error>`
	store.mu.Unlock()
	err := storage.CheckBucket(context.Background())
	if err == nil {
		t.Fatal("check bucket against a rejecting server succeeded")
	}
	for _, want := range []string{"403", "SignatureDoesNotMatch", "The request signature we calculated does not match"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err, want)
		}
	}

	// Without an XML error document the bare status format is unchanged.
	store.mu.Lock()
	store.failBody = "<html>proxy error</html>"
	store.mu.Unlock()
	err = storage.CheckBucket(context.Background())
	if err == nil || err.Error() != "S3 GET 失敗：403" {
		t.Fatalf("error = %v, want the bare status format", err)
	}

	// A DELETE answered 404 stays idempotent even on the failure path.
	store.mu.Lock()
	store.failWith = http.StatusNotFound
	store.failBody = ""
	store.mu.Unlock()
	if err := storage.Delete("video-1/missing.mp4"); err != nil {
		t.Fatalf("delete of a missing object: %v", err)
	}
}
