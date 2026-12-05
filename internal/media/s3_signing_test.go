package media

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDeriveSigningKeyMatchesAWSVector(t *testing.T) {
	// The worked example from the AWS SigV4 documentation ("Examples of how
	// to derive a signing key for Signature Version 4"): for this secret,
	// date, region and service, the final signing key is a published
	// constant, so the derivation chain is pinned to an external reference
	// rather than to the implementation itself. Mind the secret's exact
	// characters: the documented example key contains a "+" (…K7MDENG+bPx…),
	// not the "/" of the similar example key used elsewhere in these tests;
	// with the "/" variant the same chain yields a different key.
	key := deriveSigningKey("wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "20150830", "us-east-1", "iam")
	const want = "c4afb1cc5771d871763a393e44b703571b55cc28424d1a5e86da6ed3c154a4b9"
	if got := hex.EncodeToString(key); got != want {
		t.Fatalf("deriveSigningKey = %s, want the AWS-published %s", got, want)
	}
}

// verifyingS3 is a path-style S3 stub that, unlike fakeS3, verifies the
// SigV4 signature of every request the way a real verifier (AWS, MEGA S4)
// does, and answers mismatches with a 403 SignatureDoesNotMatch document.
// The verification below is an independent server-side implementation: it
// re-derives the signing key and rebuilds the canonical request from the
// received headers instead of calling the client's signing code, so a
// signing bug cannot pass by being wrong the same way twice.
type verifyingS3 struct {
	mu        sync.Mutex
	objects   map[string][]byte
	accessKey string
	secretKey string
	region    string
}

func newVerifyingS3(t *testing.T) (*verifyingS3, *S3Storage) {
	t.Helper()
	store := &verifyingS3{
		objects:   map[string][]byte{},
		accessKey: "AKIAIOSFODNN7EXAMPLE",
		secretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		region:    "ap-northeast-1",
	}
	server := httptest.NewServer(store)
	t.Cleanup(server.Close)
	storage := &S3Storage{
		Bucket:   "vidora-test",
		Region:   store.region,
		Endpoint: server.URL,
		Credentials: Credentials{
			AccessKey: store.accessKey,
			SecretKey: store.secretKey,
		},
		Client: server.Client(),
	}
	return store, storage
}

func (v *verifyingS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("X-Amz-Signature") != "" {
		v.servePresigned(w, r)
		return
	}
	if !v.verified(r) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>` +
			`<Error><Code>SignatureDoesNotMatch</Code>` +
			`<Message>The request signature we calculated does not match the signature you provided.</Message></Error>`))
		return
	}
	if r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2" {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></ListBucketResult>`))
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/vidora-test/")
	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		v.mu.Lock()
		v.objects[key] = body
		v.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	case http.MethodHead:
		v.mu.Lock()
		body, ok := v.objects[key]
		v.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		v.mu.Lock()
		body, ok := v.objects[key]
		v.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	case http.MethodDelete:
		v.mu.Lock()
		delete(v.objects, key)
		v.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// hasObject reports whether the stub currently holds key.
func (v *verifyingS3) hasObject(key string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, ok := v.objects[key]
	return ok
}

// servePresigned answers a query-string signed GET the way a real
// verifier does: expiry first, then an independent recomputation of the
// signature over the query parameters, then the object bytes with Range
// support so tests can prove a browser could really stream through the
// minted URL.
func (v *verifyingS3) servePresigned(w http.ResponseWriter, r *http.Request) {
	reject := func(code string) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>` +
			`<Error><Code>` + code + `</Code><Message>rejected by the verifying stub</Message></Error>`))
	}
	query := r.URL.Query()
	signedAt, err := time.Parse("20060102T150405Z", query.Get("X-Amz-Date"))
	if err != nil {
		reject("AuthorizationQueryParametersError")
		return
	}
	expires, err := strconv.ParseInt(query.Get("X-Amz-Expires"), 10, 64)
	if err != nil || expires <= 0 {
		reject("AuthorizationQueryParametersError")
		return
	}
	if time.Now().UTC().After(signedAt.Add(time.Duration(expires) * time.Second)) {
		reject("RequestExpired")
		return
	}
	if !v.verifiedPresign(r) {
		reject("SignatureDoesNotMatch")
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/vidora-test/")
	v.mu.Lock()
	body, ok := v.objects[key]
	v.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	start, end := 0, len(body)-1
	if header := r.Header.Get("Range"); header != "" {
		var first string
		if _, err := fmt.Sscanf(header, "bytes=%s", &first); err == nil {
			pair := strings.SplitN(first, "-", 2)
			if parsed, err := strconv.Atoi(pair[0]); err == nil {
				start = parsed
			}
			if len(pair) == 2 && pair[1] != "" {
				if parsed, err := strconv.Atoi(pair[1]); err == nil {
					end = parsed
				}
			}
		}
		if start > len(body)-1 || end > len(body)-1 || start > end {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(body)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(body[start : end+1])
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// verifiedPresign recomputes a query-string (presigned) SigV4 signature
// independently of the client's implementation: the signed parameters are
// every X-Amz-* parameter except the signature itself, the only signed
// header is host, and the payload hash is UNSIGNED-PAYLOAD.
func (v *verifyingS3) verifiedPresign(r *http.Request) bool {
	query := r.URL.Query()
	signature := query.Get("X-Amz-Signature")
	if signature == "" || query.Get("X-Amz-Algorithm") != "AWS4-HMAC-SHA256" {
		return false
	}
	credential := strings.Split(query.Get("X-Amz-Credential"), "/")
	if len(credential) != 5 || credential[0] != v.accessKey || credential[2] != v.region ||
		credential[3] != "s3" || credential[4] != "aws4_request" {
		return false
	}
	date := credential[1]
	scope := strings.Join(credential[1:], "/")
	signedHeaders := query.Get("X-Amz-SignedHeaders")
	if signedHeaders != "host" {
		return false
	}
	canonical := url.Values{}
	for name, values := range query {
		if name == "X-Amz-Signature" {
			continue
		}
		for _, value := range values {
			canonical.Add(name, value)
		}
	}
	canonicalURI := r.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalRequest := strings.Join([]string{
		http.MethodGet, canonicalURI, serverCanonicalQueryValues(canonical),
		"host:" + r.Host + "\n", signedHeaders, "UNSIGNED-PAYLOAD",
	}, "\n")
	digest := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256", query.Get("X-Amz-Date"), scope, hex.EncodeToString(digest[:]),
	}, "\n")
	key := []byte("AWS4" + v.secretKey)
	for _, part := range []string{date, v.region, "s3", "aws4_request"} {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(part))
		key = mac.Sum(nil)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(stringToSign))
	return hex.EncodeToString(mac.Sum(nil)) == signature
}

// serverCanonicalQueryValues is serverCanonicalQuery over a value set
// (the presign verifier starts from decoded parameters, not the request).
func serverCanonicalQueryValues(values url.Values) string {
	encode := func(value string) string {
		var builder strings.Builder
		for index := 0; index < len(value); index++ {
			character := value[index]
			switch {
			case character >= 'A' && character <= 'Z',
				character >= 'a' && character <= 'z',
				character >= '0' && character <= '9',
				character == '-', character == '_', character == '.', character == '~':
				builder.WriteByte(character)
			default:
				fmt.Fprintf(&builder, "%%%02X", character)
			}
		}
		return builder.String()
	}
	pairs := make([][2]string, 0)
	for name, list := range values {
		for _, value := range list {
			pairs = append(pairs, [2]string{encode(name), encode(value)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i][0] != pairs[j][0] {
			return pairs[i][0] < pairs[j][0]
		}
		return pairs[i][1] < pairs[j][1]
	})
	parts := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		parts = append(parts, pair[0]+"="+pair[1])
	}
	return strings.Join(parts, "&")
}

// verified recomputes the request's SigV4 signature from the received
// headers and compares it with the one the client sent.
func (v *verifyingS3) verified(r *http.Request) bool {
	const prefix = "AWS4-HMAC-SHA256 "
	authorization := r.Header.Get("Authorization")
	if !strings.HasPrefix(authorization, prefix) {
		return false
	}
	fields := map[string]string{}
	for _, part := range strings.Split(strings.TrimPrefix(authorization, prefix), ", ") {
		name, value, ok := strings.Cut(part, "=")
		if !ok {
			return false
		}
		fields[name] = value
	}
	credential := strings.Split(fields["Credential"], "/")
	if len(credential) != 5 || credential[0] != v.accessKey || credential[2] != v.region ||
		credential[3] != "s3" || credential[4] != "aws4_request" {
		return false
	}
	date := credential[1]
	scope := strings.Join(credential[1:], "/")

	var canonicalHeaders strings.Builder
	for _, name := range strings.Split(fields["SignedHeaders"], ";") {
		value := r.Host
		if name != "host" {
			value = strings.TrimSpace(strings.Join(r.Header.Values(name), ","))
		}
		canonicalHeaders.WriteString(name + ":" + value + "\n")
	}
	canonicalURI := r.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalRequest := strings.Join([]string{
		r.Method, canonicalURI, serverCanonicalQuery(r),
		canonicalHeaders.String(), fields["SignedHeaders"],
		r.Header.Get("x-amz-content-sha256"),
	}, "\n")
	digest := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256", r.Header.Get("x-amz-date"), scope, hex.EncodeToString(digest[:]),
	}, "\n")

	// The derivation chain, rewritten here on purpose: the production
	// deriveSigningKey is pinned to the AWS-published vector by the test
	// above, and this independent copy keeps the two from drifting together.
	key := []byte("AWS4" + v.secretKey)
	for _, part := range []string{date, v.region, "s3", "aws4_request"} {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(part))
		key = mac.Sum(nil)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(stringToSign))
	return hex.EncodeToString(mac.Sum(nil)) == fields["Signature"]
}

// serverCanonicalQuery encodes the query the way the SigV4 specification
// prescribes (RFC 3986 encoding, sorted by encoded name then value), not
// the way the client happens to build it.
func serverCanonicalQuery(r *http.Request) string {
	encode := func(value string) string {
		var builder strings.Builder
		for index := 0; index < len(value); index++ {
			character := value[index]
			switch {
			case character >= 'A' && character <= 'Z',
				character >= 'a' && character <= 'z',
				character >= '0' && character <= '9',
				character == '-', character == '_', character == '.', character == '~':
				builder.WriteByte(character)
			default:
				fmt.Fprintf(&builder, "%%%02X", character)
			}
		}
		return builder.String()
	}
	pairs := make([][2]string, 0)
	for name, values := range r.URL.Query() {
		for _, value := range values {
			pairs = append(pairs, [2]string{encode(name), encode(value)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i][0] != pairs[j][0] {
			return pairs[i][0] < pairs[j][0]
		}
		return pairs[i][1] < pairs[j][1]
	})
	parts := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		parts = append(parts, pair[0]+"="+pair[1])
	}
	return strings.Join(parts, "&")
}

func TestS3VerifyingServerAcceptsSignedRequests(t *testing.T) {
	store, storage := newVerifyingS3(t)
	if err := storage.CheckBucket(context.Background()); err != nil {
		t.Fatalf("check bucket against a verifying server: %v", err)
	}
	body := "archive-bytes"
	if err := storage.Upload(context.Background(), "backups/a.vdb", strings.NewReader(body), int64(len(body)), "application/octet-stream"); err != nil {
		t.Fatalf("upload against a verifying server: %v", err)
	}
	store.mu.Lock()
	stored := string(store.objects["backups/a.vdb"])
	store.mu.Unlock()
	if stored != body {
		t.Fatalf("stored = %q", stored)
	}
}

func TestS3VerifyingServerRejectsWrongSecret(t *testing.T) {
	_, storage := newVerifyingS3(t)
	storage.Credentials.SecretKey = "the-wrong-secret"
	err := storage.CheckBucket(context.Background())
	if err == nil {
		t.Fatal("check bucket with a wrong secret succeeded against a verifying server")
	}
	if !strings.Contains(err.Error(), "SignatureDoesNotMatch") {
		t.Fatalf("error = %q, want it to surface SignatureDoesNotMatch", err)
	}
}

func TestPresignedGetURLStreamsFromVerifyingServer(t *testing.T) {
	_, storage := newVerifyingS3(t)
	body := "0123456789abcdef"
	if err := storage.Upload(context.Background(), "video-1/a.mp4", strings.NewReader(body), int64(len(body)), "video/mp4"); err != nil {
		t.Fatalf("upload: %v", err)
	}
	direct, err := storage.PresignedGetURL("video-1/a.mp4", 10*time.Minute)
	if err != nil {
		t.Fatalf("presign: %v", err)
	}
	response, err := http.Get(direct)
	if err != nil {
		t.Fatalf("get presigned: %v", err)
	}
	got, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || string(got) != body {
		t.Fatalf("presigned get = %d %q, want 200 with the object bytes", response.StatusCode, got)
	}

	// A range request against the same URL — what a browser sends when
	// playback starts and on every seek — must be honoured too.
	request, err := http.NewRequest(http.MethodGet, direct, nil)
	if err != nil {
		t.Fatalf("range request: %v", err)
	}
	request.Header.Set("Range", "bytes=4-7")
	ranged, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("ranged get: %v", err)
	}
	got, _ = io.ReadAll(ranged.Body)
	ranged.Body.Close()
	if ranged.StatusCode != http.StatusPartialContent || string(got) != "4567" {
		t.Fatalf("ranged get = %d %q, want 206 with the requested slice", ranged.StatusCode, got)
	}
}

func TestPresignedGetURLRejectsTamperingAndExpiry(t *testing.T) {
	_, storage := newVerifyingS3(t)
	body := "0123456789abcdef"
	if err := storage.Upload(context.Background(), "video-1/a.mp4", strings.NewReader(body), int64(len(body)), "video/mp4"); err != nil {
		t.Fatalf("upload: %v", err)
	}
	direct, err := storage.PresignedGetURL("video-1/a.mp4", 10*time.Minute)
	if err != nil {
		t.Fatalf("presign: %v", err)
	}
	status := func(rawURL string) int {
		response, err := http.Get(rawURL)
		if err != nil {
			t.Fatalf("get %q: %v", rawURL, err)
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		return response.StatusCode
	}
	// Flipping the last signature character must break verification.
	tampered := direct[:len(direct)-1] + "0"
	if direct[len(direct)-1] == '0' {
		tampered = direct[:len(direct)-1] + "1"
	}
	if code := status(tampered); code != http.StatusForbidden {
		t.Fatalf("tampered signature got %d, want 403", code)
	}
	// Pointing the same signature at a different object must fail too:
	// the path is part of the canonical request.
	other, err := storage.PresignedGetURL("video-1/b.mp4", 10*time.Minute)
	if err != nil {
		t.Fatalf("presign other: %v", err)
	}
	swapped := strings.Replace(direct, "/video-1/a.mp4?", "/video-1/b.mp4?", 1)
	if swapped == direct || swapped == other {
		t.Fatalf("could not build the swapped URL from %q", direct)
	}
	if code := status(swapped); code != http.StatusForbidden {
		t.Fatalf("signature reused for another object got %d, want 403", code)
	}
	// A URL minted two hours ago with a ten-minute lifetime is expired,
	// even though its signature is genuine.
	storage.now = func() time.Time { return time.Now().Add(-2 * time.Hour) }
	expired, err := storage.PresignedGetURL("video-1/a.mp4", 10*time.Minute)
	if err != nil {
		t.Fatalf("presign expired: %v", err)
	}
	if code := status(expired); code != http.StatusForbidden {
		t.Fatalf("expired URL got %d, want 403", code)
	}
}

func TestPresignedGetURLRequiresCredentialsAndPositiveTTL(t *testing.T) {
	anonymous := &S3Storage{Bucket: "vidora-test", Region: "us-east-1", Endpoint: "https://s4.example.test"}
	if _, err := anonymous.PresignedGetURL("video-1/a.mp4", time.Minute); !errors.Is(err, ErrS3NotConfigured) {
		t.Fatalf("anonymous presign error = %v, want ErrS3NotConfigured", err)
	}
	_, storage := newVerifyingS3(t)
	if _, err := storage.PresignedGetURL("video-1/a.mp4", 0); err == nil {
		t.Fatal("a zero lifetime must be refused")
	}
	direct, err := storage.PresignedGetURL("video-1/a.mp4", time.Minute)
	if err != nil {
		t.Fatalf("presign: %v", err)
	}
	for _, want := range []string{"X-Amz-Algorithm=AWS4-HMAC-SHA256", "X-Amz-Expires=60", "X-Amz-SignedHeaders=host", "X-Amz-Signature="} {
		if !strings.Contains(direct, want) {
			t.Fatalf("presigned URL %q is missing %q", direct, want)
		}
	}
	if origin := storage.StreamOrigin(); !strings.HasPrefix(origin, "http://127.0.0.1") {
		t.Fatalf("StreamOrigin = %q, want the test server origin", origin)
	}
}
