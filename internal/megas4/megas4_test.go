package megas4

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// fakeSeal is a reversible stand-in for the deployment-key cipher: the
// stored value is visibly not the plaintext, which is all these tests
// assert about the seal.
func fakeSeal(plain string) (string, error) {
	return "sealed:" + base64.StdEncoding.EncodeToString([]byte(plain)), nil
}

func fakeOpen(ciphertext string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ciphertext, "sealed:"))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func testService(t *testing.T) *Service {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("3c", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	return New(handle, fakeSeal, fakeOpen)
}

// fakeS4 is a path-style S3 stub: PUT/GET/HEAD on /<bucket>/<key>, plus
// the bucket listing the connection probe uses. failKeys forces a status
// for one object's PUT (the migration failure tests).
type fakeS4 struct {
	mu       sync.Mutex
	objects  map[string][]byte
	requests []*http.Request
	failWith int
	failBody string
	failKeys map[string]int
	server   *httptest.Server
}

func newFakeS4(t *testing.T) *fakeS4 {
	t.Helper()
	fake := &fakeS4{objects: map[string][]byte{}, failKeys: map[string]int{}}
	fake.server = httptest.NewServer(fake)
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeS4) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Clone(r.Context()))
	failWith := f.failWith
	failBody := f.failBody
	f.mu.Unlock()
	if failWith != 0 {
		w.WriteHeader(failWith)
		_, _ = w.Write([]byte(failBody))
		return
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
	if len(parts) == 1 {
		// Bucket-level request: the connection probe's listing.
		if r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2" {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></ListBucketResult>`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	key := parts[1]
	switch r.Method {
	case http.MethodGet:
		f.mu.Lock()
		content, ok := f.objects[key]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(content)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(content)
	case http.MethodPut:
		f.mu.Lock()
		failStatus := f.failKeys[key]
		f.mu.Unlock()
		if failStatus != 0 {
			w.WriteHeader(failStatus)
			return
		}
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.objects[key] = body
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	case http.MethodHead:
		f.mu.Lock()
		content, ok := f.objects[key]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(content)))
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *fakeS4) lastRequest(method string) *http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	for index := len(f.requests) - 1; index >= 0; index-- {
		if f.requests[index].Method == method {
			return f.requests[index]
		}
	}
	return nil
}

func (f *fakeS4) object(key string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	content, ok := f.objects[key]
	return content, ok
}

// seedSettings writes a complete settings row pointing at the fake,
// bypassing Update's https rule (the stub serves plain http).
func seedSettings(t *testing.T, service *Service, fake *fakeS4) {
	t.Helper()
	sealed, err := fakeSeal("test-secret-key")
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	err = service.updateSettings(context.Background(), func(st *settings) error {
		st.Enabled = true
		st.Endpoint = fake.server.URL
		st.Bucket = "vidora-media"
		st.AccessKeyID = "AKIA-TEST"
		st.SecretKey = sealed
		return nil
	})
	if err != nil {
		t.Fatalf("seed settings: %v", err)
	}
}

func TestUpdateGetRoundTripKeepsSecretSealed(t *testing.T) {
	service := testService(t)
	ctx := context.Background()
	status, err := service.Update(ctx, Update{
		Enabled: true, Endpoint: "https://ap-tokyo-1.megas4.com", Bucket: "vidora-media",
		Region: "", AccessKeyID: "AKIA-TEST", SecretKey: "super-secret-value",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if !status.HasSecret || !status.Configured || !status.Enabled {
		t.Fatalf("status = %+v", status)
	}
	if status.Region != DefaultRegion {
		t.Fatalf("region = %q, want default %q", status.Region, DefaultRegion)
	}
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatalf("marshal status: %v", err)
	}
	if strings.Contains(string(encoded), "super-secret-value") || strings.Contains(string(encoded), "sealed:") {
		t.Fatalf("status leaks the secret: %s", encoded)
	}
	// The database payload holds the sealed value, never the plaintext.
	var payload string
	if err := service.Handle.QueryRowContext(ctx,
		"SELECT payload FROM megas4_settings WHERE id = 1").Scan(&payload); err != nil {
		t.Fatalf("read payload: %v", err)
	}
	if strings.Contains(payload, "super-secret-value") {
		t.Fatalf("payload stores the plaintext secret: %s", payload)
	}
	if !strings.Contains(payload, "sealed:") {
		t.Fatalf("payload does not hold a sealed secret: %s", payload)
	}
	// An edit with an empty secret keeps the stored key.
	status, err = service.Update(ctx, Update{
		Enabled: true, Endpoint: "https://ap-tokyo-1.megas4.com", Bucket: "other-bucket",
		AccessKeyID: "AKIA-TEST",
	})
	if err != nil {
		t.Fatalf("second update: %v", err)
	}
	if !status.HasSecret || status.Bucket != "other-bucket" {
		t.Fatalf("status after second update = %+v", status)
	}
}

func TestUpdateValidation(t *testing.T) {
	service := testService(t)
	ctx := context.Background()
	for _, input := range []Update{
		{Endpoint: "http://ap-tokyo-1.megas4.com", Bucket: "b"},                          // not https
		{Endpoint: "not-a-url", Bucket: "b"},                                             // not a URL
		{Enabled: true, Endpoint: "", Bucket: "b", AccessKeyID: "a"},                     // enabled without endpoint
		{Enabled: true, Endpoint: "https://x.megas4.com", AccessKeyID: "a"},              // enabled without bucket
		{Enabled: true, Endpoint: "https://x.megas4.com", Bucket: "b"},                   // enabled without access key
		{Enabled: true, Endpoint: "https://x.megas4.com", Bucket: "b", AccessKeyID: "a"}, // enabled without any secret
	} {
		if _, err := service.Update(ctx, input); err == nil {
			t.Fatalf("update %+v succeeded, want a validation error", input)
		} else {
			var invalid *InvalidError
			if !errors.As(err, &invalid) {
				t.Fatalf("update %+v error = %v, want InvalidError", input, err)
			}
		}
	}
}

// A rejected Update must leave the stored row byte-for-byte untouched:
// enabling without any secret (neither supplied nor stored) used to write
// Enabled=true first and only then fail, so the next start would try an
// incomplete backend.
func TestFailedUpdateLeavesStoredSettingsUntouched(t *testing.T) {
	service := testService(t)
	ctx := context.Background()
	readPayload := func() string {
		t.Helper()
		var payload string
		err := service.Handle.QueryRowContext(ctx,
			"SELECT payload FROM megas4_settings WHERE id = 1").Scan(&payload)
		if errors.Is(err, sql.ErrNoRows) {
			return ""
		}
		if err != nil {
			t.Fatalf("read payload: %v", err)
		}
		return payload
	}

	enabling := Update{
		Enabled: true, Endpoint: "https://ap-tokyo-1.megas4.com", Bucket: "vidora-media",
		AccessKeyID: "AKIA-TEST",
	}
	// On a fresh service the rejected edit must not even create the row.
	if _, err := service.Update(ctx, enabling); err == nil {
		t.Fatal("enabling without a secret succeeded")
	} else {
		var invalid *InvalidError
		if !errors.As(err, &invalid) {
			t.Fatalf("error = %v, want InvalidError", err)
		}
	}
	if payload := readPayload(); payload != "" {
		t.Fatalf("rejected update created a settings row: %s", payload)
	}

	// Store a disabled, secret-less row, then retry the same rejected
	// edit: the payload must stay exactly as it was.
	if _, err := service.Update(ctx, Update{
		Enabled: false, Endpoint: "https://ap-tokyo-1.megas4.com", Bucket: "vidora-media",
		AccessKeyID: "AKIA-TEST",
	}); err != nil {
		t.Fatalf("store disabled settings: %v", err)
	}
	before := readPayload()
	if before == "" {
		t.Fatal("disabled settings were not stored")
	}
	if _, err := service.Update(ctx, enabling); err == nil {
		t.Fatal("enabling without a secret succeeded")
	}
	if after := readPayload(); after != before {
		t.Fatalf("rejected update changed the stored payload:\nbefore: %s\nafter:  %s", before, after)
	}
	status, err := service.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if status.Enabled || status.HasSecret {
		t.Fatalf("status after rejected update = %+v, want disabled without secret", status)
	}
}

func TestStorageSelection(t *testing.T) {
	service := testService(t)
	ctx := context.Background()
	storage, wanted, err := service.Storage(ctx)
	if err != nil || wanted || storage != nil {
		t.Fatalf("disabled storage = (%v, %v, %v), want (nil, false, nil)", storage, wanted, err)
	}
	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	storage, wanted, err = service.Storage(ctx)
	if err != nil || !wanted || storage == nil {
		t.Fatalf("enabled storage = (%v, %v, %v)", storage, wanted, err)
	}
	if namer, ok := storage.(interface{ Namespace() string }); !ok || namer.Namespace() != "s3:vidora-media" {
		t.Fatalf("storage namespace = %v, want s3:vidora-media", storage)
	}
}

func TestConnectionProbe(t *testing.T) {
	service := testService(t)
	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	ctx := context.Background()
	if _, err := service.Test(ctx, nil); err != nil {
		t.Fatalf("test with stored settings: %v", err)
	}
	// A candidate from the form (no secret typed) reuses the stored key;
	// fields left empty keep the stored values.
	if _, err := service.Test(ctx, &Update{Bucket: "vidora-media", AccessKeyID: "AKIA-TEST"}); err != nil {
		t.Fatalf("test with form candidate: %v", err)
	}
	// The stub does not verify signatures, but the probe's Authorization
	// header must still be a well-formed SigV4 header scoped to the stored
	// access key, the default signing region and the s3 service.
	probe := fake.lastRequest(http.MethodGet)
	if probe == nil {
		t.Fatal("the connection probe sent no request")
	}
	authorization := probe.Header.Get("Authorization")
	if !strings.HasPrefix(authorization, "AWS4-HMAC-SHA256 Credential=AKIA-TEST/") {
		t.Fatalf("Authorization = %q", authorization)
	}
	if !strings.Contains(authorization, "/us-east-1/s3/aws4_request") {
		t.Fatalf("credential scope missing from %q", authorization)
	}
	if !strings.Contains(authorization, "SignedHeaders=") || !strings.Contains(authorization, "Signature=") {
		t.Fatalf("Authorization is incomplete: %q", authorization)
	}
	fake.mu.Lock()
	fake.failWith = http.StatusForbidden
	fake.mu.Unlock()
	_, err := service.Test(ctx, nil)
	if err == nil {
		t.Fatal("test against a rejecting bucket succeeded")
	}
	if strings.Contains(err.Error(), "test-secret-key") {
		t.Fatalf("test error leaks the secret: %v", err)
	}
}

func TestConnectionProbeFailureIsInvalidWithS3Cause(t *testing.T) {
	service := testService(t)
	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	fake.mu.Lock()
	fake.failWith = http.StatusForbidden
	fake.failBody = `<?xml version="1.0" encoding="UTF-8"?>` +
		`<Error><Code>SignatureDoesNotMatch</Code>` +
		`<Message>The request signature we calculated does not match</Message></Error>`
	fake.mu.Unlock()
	_, err := service.Test(context.Background(), nil)
	if err == nil {
		t.Fatal("test against a rejecting bucket succeeded")
	}
	// The route maps InvalidError to a 400 carrying the message, so the
	// administrator sees the S3 cause instead of a generic failure.
	var invalidErr *InvalidError
	if !errors.As(err, &invalidErr) {
		t.Fatalf("test error = %T (%v), want InvalidError", err, err)
	}
	for _, want := range []string{"連線測試失敗", "403", "SignatureDoesNotMatch"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "test-secret-key") {
		t.Fatalf("test error leaks the secret: %v", err)
	}
}

func TestUploadBackupRecordsOutcome(t *testing.T) {
	service := testService(t)
	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	ctx := context.Background()

	source := filepath.Join(t.TempDir(), "backup-2026.vdb")
	content := []byte("fake archive bytes")
	if err := os.WriteFile(source, content, 0o600); err != nil {
		t.Fatalf("write backup: %v", err)
	}
	result, err := service.UploadBackup(ctx, source)
	if err != nil {
		t.Fatalf("upload backup: %v", err)
	}
	if result.Key != "backups/backup-2026.vdb" || result.SizeBytes != int64(len(content)) {
		t.Fatalf("result = %+v", result)
	}
	got, ok := fake.object("backups/backup-2026.vdb")
	if !ok || string(got) != string(content) {
		t.Fatalf("bucket object = %q, %v", got, ok)
	}
	// The local archive is untouched.
	after, err := os.ReadFile(source)
	if err != nil || string(after) != string(content) {
		t.Fatalf("local backup changed: %v %q", err, after)
	}
	status, err := service.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if status.LastBackupKey != result.Key || status.LastBackupAt == "" || status.LastBackupError != "" {
		t.Fatalf("status after upload = %+v", status)
	}
	// A failed upload records the error instead of the success fields.
	fake.mu.Lock()
	fake.failWith = http.StatusInternalServerError
	fake.mu.Unlock()
	if _, err := service.UploadBackup(ctx, source); err == nil {
		t.Fatal("upload against a failing bucket succeeded")
	}
	status, err = service.Get(ctx)
	if err != nil {
		t.Fatalf("get after failure: %v", err)
	}
	if status.LastBackupError == "" {
		t.Fatalf("status after failed upload = %+v", status)
	}
}

func TestEndpointRegion(t *testing.T) {
	cases := map[string]string{
		"https://ap-tokyo-1.megas4.com":        "ap-tokyo-1",
		"https://ap-tokyo-1.megas4.com/":       "ap-tokyo-1",
		"https://eu-central-1.megas4.com:443":  "eu-central-1",
		"https://s3.example.test":              "",
		"https://megas4.com":                   "",
		"not a url":                            "",
		"":                                     "",
		"https://ap-tokyo-1.megas4.com.evil.x": "",
	}
	for endpoint, want := range cases {
		if got := EndpointRegion(endpoint); got != want {
			t.Fatalf("EndpointRegion(%q) = %q, want %q", endpoint, got, want)
		}
	}
}

func TestStatusReportsEndpointRegion(t *testing.T) {
	service := testService(t)
	ctx := context.Background()
	status, err := service.Update(ctx, Update{
		Enabled: true, Endpoint: "https://ap-tokyo-1.megas4.com", Bucket: "vidora-media",
		AccessKeyID: "AKIA-TEST", SecretKey: "super-secret-value",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if status.EndpointRegion != "ap-tokyo-1" {
		t.Fatalf("EndpointRegion = %q, want ap-tokyo-1", status.EndpointRegion)
	}
}
