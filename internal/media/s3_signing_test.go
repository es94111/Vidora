package media

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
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
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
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
