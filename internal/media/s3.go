package media

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// S3Storage stores originals in an S3 bucket, mirroring S3MediaStorage in
// vidora/storage.py: upload moves the source out of the temporary directory,
// range reads pass through as an HTTP Range request, and delete is idempotent.
type S3Storage struct {
	Bucket      string
	Region      string
	Endpoint    string
	Credentials Credentials
	Client      *http.Client

	// now overrides the clock presigning reads; tests pin or age it to
	// prove expiry handling. Nil means time.Now.
	now func() time.Time
}

// ErrS3NotConfigured reports an S3 bucket without usable credentials.
var ErrS3NotConfigured = errors.New("S3 storage requires AWS credentials")

// Credentials are the long-lived AWS keys used to sign requests.
type Credentials struct {
	AccessKey    string
	SecretKey    string
	SessionToken string
}

// CredentialsFromEnv reads the standard AWS environment variables.
func CredentialsFromEnv() Credentials {
	return Credentials{
		AccessKey:    strings.TrimSpace(os.Getenv("AWS_ACCESS_KEY_ID")),
		SecretKey:    strings.TrimSpace(os.Getenv("AWS_SECRET_ACCESS_KEY")),
		SessionToken: strings.TrimSpace(os.Getenv("AWS_SESSION_TOKEN")),
	}
}

// NewS3Storage builds a bucket client. An empty endpoint means real AWS;
// a non-empty endpoint is used for tests and path-style compatible servers.
func NewS3Storage(bucket, region, endpoint string) (*S3Storage, error) {
	return NewS3StorageWithCredentials(bucket, region, endpoint, CredentialsFromEnv())
}

// NewS3StorageWithCredentials builds a bucket client with explicit
// credentials instead of the AWS environment variables, for S3-compatible
// services whose keys live elsewhere (MEGA S4 keeps its keys sealed in the
// settings database). The not-configured rule is unchanged: real AWS
// (empty endpoint) requires a full key pair, while a custom endpoint may
// run unauthenticated in tests.
func NewS3StorageWithCredentials(bucket, region, endpoint string, credentials Credentials) (*S3Storage, error) {
	if strings.TrimSpace(bucket) == "" {
		return nil, errors.New("S3 儲存需要 VIDORA_S3_BUCKET。")
	}
	if strings.TrimSpace(region) == "" {
		region = "us-east-1"
	}
	if endpoint == "" && (credentials.AccessKey == "" || credentials.SecretKey == "") {
		return nil, ErrS3NotConfigured
	}
	return &S3Storage{
		Bucket:      bucket,
		Region:      region,
		Endpoint:    strings.TrimRight(endpoint, "/"),
		Credentials: credentials,
		Client:      &http.Client{Transport: s3Transport()},
	}, nil
}

// Namespace identifies the bucket in a derived-artifact cache key.
func (s *S3Storage) Namespace() string { return "s3:" + s.Bucket }

func (s *S3Storage) objectURL(key string) string {
	encoded := encodePath(key)
	if s.Endpoint != "" {
		return s.Endpoint + "/" + s.Bucket + "/" + encoded
	}
	return fmt.Sprintf("https://%s.s3.%s.amazonaws.com/%s", s.Bucket, s.Region, encoded)
}

// bucketURL addresses the bucket itself (list and probe requests), matching
// the addressing style objectURL uses for objects.
func (s *S3Storage) bucketURL() string {
	if s.Endpoint != "" {
		return s.Endpoint + "/" + s.Bucket
	}
	return fmt.Sprintf("https://%s.s3.%s.amazonaws.com", s.Bucket, s.Region)
}

// encodePath percent-encodes every byte outside the RFC 3986 unreserved set,
// keeping the path separators. Signing uses URL.EscapedPath, so the encoding
// has to be stable rather than merely legal.
func encodePath(key string) string {
	var builder strings.Builder
	builder.Grow(len(key))
	for index := 0; index < len(key); index++ {
		character := key[index]
		switch {
		case character >= 'A' && character <= 'Z',
			character >= 'a' && character <= 'z',
			character >= '0' && character <= '9',
			character == '-', character == '_', character == '.', character == '~',
			character == '/':
			builder.WriteByte(character)
		default:
			builder.WriteString(fmt.Sprintf("%%%02X", character))
		}
	}
	return builder.String()
}

func (s *S3Storage) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return http.DefaultClient
}

// sign adds a SigV4 Authorization header to the request. Payloads are signed as
// UNSIGNED-PAYLOAD, which S3 accepts for streaming uploads over TLS.
func (s *S3Storage) sign(request *http.Request, payloadHash string) {
	if payloadHash == "" {
		payloadHash = "UNSIGNED-PAYLOAD"
	}
	now := time.Now().UTC()
	stamp := now.Format("20060102T150405Z")
	date := now.Format("20060102")
	request.Header.Set("x-amz-date", stamp)
	request.Header.Set("x-amz-content-sha256", payloadHash)
	if s.Credentials.SessionToken != "" {
		request.Header.Set("x-amz-security-token", s.Credentials.SessionToken)
	}

	headers := map[string]string{"host": request.Host}
	if headers["host"] == "" {
		headers["host"] = request.URL.Host
	}
	for name, values := range request.Header {
		lower := strings.ToLower(name)
		if lower == "content-length" || lower == "user-agent" || lower == "authorization" {
			continue
		}
		if lower == "x-amz-date" || lower == "x-amz-content-sha256" || lower == "x-amz-security-token" ||
			lower == "content-type" || lower == "range" {
			headers[lower] = strings.TrimSpace(strings.Join(values, ","))
		}
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, name := range names {
		canonicalHeaders.WriteString(name)
		canonicalHeaders.WriteString(":")
		canonicalHeaders.WriteString(headers[name])
		canonicalHeaders.WriteString("\n")
	}
	signedHeaders := strings.Join(names, ";")

	canonicalURI := request.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalQuery := canonicalQueryString(request.URL.Query())
	canonicalRequest := strings.Join([]string{
		request.Method, canonicalURI, canonicalQuery,
		canonicalHeaders.String(), signedHeaders, payloadHash,
	}, "\n")
	scope := strings.Join([]string{date, s.Region, "s3", "aws4_request"}, "/")
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256", stamp, scope, hexDigest([]byte(canonicalRequest)),
	}, "\n")
	signingKey := deriveSigningKey(s.Credentials.SecretKey, date, s.Region, "s3")
	signature := hex.EncodeToString(hmacSHA256(signingKey, []byte(stringToSign)))
	request.Header.Set("Authorization", fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.Credentials.AccessKey, scope, signedHeaders, signature,
	))
}

// deriveSigningKey walks the SigV4 key derivation chain: the secret is
// successively scoped to the date, the region and the service before it may
// sign anything. Signing the string-to-sign with the raw "AWS4"+secret key
// instead is the classic SigV4 mistake — every real verifier (AWS, MEGA S4)
// answers it with SignatureDoesNotMatch.
func deriveSigningKey(secret, date, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secret), []byte(date))
	kRegion := hmacSHA256(kDate, []byte(region))
	kService := hmacSHA256(kRegion, []byte(service))
	return hmacSHA256(kService, []byte("aws4_request"))
}

func hmacSHA256(key, payload []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	return mac.Sum(nil)
}

func hexDigest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func canonicalQueryString(values url.Values) string {
	escaped := make([][2]string, 0, len(values))
	for name, list := range values {
		encoded := url.QueryEscape(name)
		for _, value := range list {
			escaped = append(escaped, [2]string{encoded, url.QueryEscape(value)})
		}
	}
	sort.Slice(escaped, func(i, j int) bool {
		if escaped[i][0] != escaped[j][0] {
			return escaped[i][0] < escaped[j][0]
		}
		return escaped[i][1] < escaped[j][1]
	})
	parts := make([]string, 0, len(escaped))
	for _, pair := range escaped {
		parts = append(parts, pair[0]+"="+pair[1])
	}
	return strings.Join(parts, "&")
}

// maxPresignTTL is the SigV4 ceiling for a query-string signature: seven
// days. Playback URLs are minted for minutes, so the ceiling only guards
// against a caller asking for something the protocol cannot express.
const maxPresignTTL = 7 * 24 * time.Hour

// presignNow reads the storage's clock (time.Now unless a test overrode it).
func (s *S3Storage) presignNow() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// PresignedGetURL returns a GET URL for key whose SigV4 signature travels
// in the query string, valid for ttl. It lets an authorized browser fetch
// the object — range requests included — straight from the bucket instead
// of through the Vidora server, while the bucket itself stays private:
// the signature is the authorization, and it expires. The signing key goes
// through the same deriveSigningKey chain as header signing, and the
// payload is UNSIGNED-PAYLOAD, exactly like the header form. A storage
// without credentials (the unauthenticated custom-endpoint test mode) has
// nothing to sign with and reports ErrS3NotConfigured, so callers fall
// back to proxying.
func (s *S3Storage) PresignedGetURL(key string, ttl time.Duration) (string, error) {
	if s.Credentials.AccessKey == "" || s.Credentials.SecretKey == "" {
		return "", ErrS3NotConfigured
	}
	if ttl <= 0 {
		return "", errors.New("presigned URL requires a positive lifetime")
	}
	if ttl > maxPresignTTL {
		ttl = maxPresignTTL
	}
	object, err := url.Parse(s.objectURL(key))
	if err != nil {
		return "", err
	}
	now := s.presignNow().UTC()
	stamp := now.Format("20060102T150405Z")
	date := now.Format("20060102")
	scope := strings.Join([]string{date, s.Region, "s3", "aws4_request"}, "/")
	query := url.Values{}
	query.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	query.Set("X-Amz-Credential", s.Credentials.AccessKey+"/"+scope)
	query.Set("X-Amz-Date", stamp)
	query.Set("X-Amz-Expires", strconv.FormatInt(int64(ttl/time.Second), 10))
	query.Set("X-Amz-SignedHeaders", "host")
	if s.Credentials.SessionToken != "" {
		query.Set("X-Amz-Security-Token", s.Credentials.SessionToken)
	}
	canonicalURI := object.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalRequest := strings.Join([]string{
		http.MethodGet, canonicalURI, canonicalQueryString(query),
		"host:" + object.Host + "\n", "host", "UNSIGNED-PAYLOAD",
	}, "\n")
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256", stamp, scope, hexDigest([]byte(canonicalRequest)),
	}, "\n")
	signingKey := deriveSigningKey(s.Credentials.SecretKey, date, s.Region, "s3")
	signature := hex.EncodeToString(hmacSHA256(signingKey, []byte(stringToSign)))
	return s.objectURL(key) + "?" + canonicalQueryString(query) + "&X-Amz-Signature=" + signature, nil
}

// StreamOrigin is the scheme://host browsers talk to when they follow a
// presigned URL for this storage — the origin a player page preconnects
// to so the first direct fetch skips DNS and TLS setup.
func (s *S3Storage) StreamOrigin() string {
	object, err := url.Parse(s.objectURL(""))
	if err != nil || object.Scheme == "" || object.Host == "" {
		return ""
	}
	return object.Scheme + "://" + object.Host
}

func (s *S3Storage) do(request *http.Request) (*http.Response, error) {
	s.sign(request, "UNSIGNED-PAYLOAD")
	response, err := s.client().Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 300 {
		// S3 answers DELETE for a missing key with 404, and deleting an object
		// that is already gone must stay idempotent.
		if request.Method == http.MethodDelete && response.StatusCode == http.StatusNotFound {
			return response, nil
		}
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		response.Body.Close()
		err := s3StatusError(request.Method, response.StatusCode, body)
		if response.StatusCode == http.StatusNotFound {
			return nil, s3NotFound{err}
		}
		return nil, err
	}
	return response, nil
}

type s3NotFound struct{ error }

// s3StatusError renders one failed S3 response. S3 answers errors with an
// XML document carrying a stable Code and a human-readable Message; both
// are worth surfacing verbatim, because a bare status code cannot tell a
// signature mismatch from a missing bucket. A body that is not that
// document (a proxy's error page, an empty HEAD answer) falls back to
// the status alone.
func s3StatusError(method string, status int, body []byte) error {
	var document struct {
		XMLName xml.Name `xml:"Error"`
		Code    string   `xml:"Code"`
		Message string   `xml:"Message"`
	}
	if err := xml.Unmarshal(body, &document); err == nil {
		code := strings.TrimSpace(document.Code)
		message := strings.TrimSpace(document.Message)
		switch {
		case code != "" && message != "":
			return fmt.Errorf("S3 %s 失敗：%d（%s：%s）", method, status, code, message)
		case code != "":
			return fmt.Errorf("S3 %s 失敗：%d（%s）", method, status, code)
		case message != "":
			return fmt.Errorf("S3 %s 失敗：%d（%s）", method, status, message)
		}
	}
	return fmt.Errorf("S3 %s 失敗：%d", method, status)
}

// Save uploads the source file and then removes it locally.
func (s *S3Storage) Save(key, sourcePath, contentType string) (string, error) {
	file, err := os.Open(sourcePath)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	request, err := http.NewRequest(http.MethodPut, s.objectURL(key), file)
	if err != nil {
		return "", err
	}
	request.ContentLength = info.Size()
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	request.Header.Set("Content-Type", contentType)
	response, err := s.do(request)
	if err != nil {
		return "", err
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if err := os.Remove(sourcePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return key, nil
}

// Upload streams body to the object at key without touching any local
// file, unlike Save (which moves a source file into the bucket). Callers
// that keep their source — backups above all — use this path.
func (s *S3Storage) Upload(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, s.objectURL(key), body)
	if err != nil {
		return err
	}
	request.ContentLength = size
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	request.Header.Set("Content-Type", contentType)
	response, err := s.do(request)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	return nil
}

// CheckBucket probes the bucket with a one-object listing: it proves the
// endpoint answers, the signature verifies and the credentials may read
// the bucket, without creating or modifying anything.
func (s *S3Storage) CheckBucket(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		s.bucketURL()+"?list-type=2&max-keys=1", nil)
	if err != nil {
		return err
	}
	response, err := s.do(request)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	response.Body.Close()
	return nil
}

// OpenRange reads the requested range and reports the object size. The size
// comes from the response's Content-Range when the server sent a partial body,
// and from a HEAD request otherwise.
func (s *S3Storage) OpenRange(key string, start, end int64) (io.ReadCloser, int64, error) {
	size := int64(-1)
	request, err := http.NewRequest(http.MethodGet, s.objectURL(key), nil)
	if err != nil {
		return nil, 0, err
	}
	if end >= 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	} else if start > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", start))
	}
	response, err := s.do(request)
	if err != nil {
		return nil, 0, err
	}
	if contentRange := response.Header.Get("Content-Range"); contentRange != "" {
		if index := strings.LastIndexByte(contentRange, '/'); index >= 0 {
			if parsed, err := strconv.ParseInt(contentRange[index+1:], 10, 64); err == nil {
				size = parsed
			}
		}
	}
	if size < 0 {
		// Without a Content-Range the server answered with the whole object, so
		// its Content-Length is the object size. Skipping the bytes before start
		// keeps the body readable instead of re-issuing the request.
		if response.StatusCode == http.StatusOK && response.ContentLength >= 0 {
			size = response.ContentLength
			if start > 0 {
				if _, err := io.CopyN(io.Discard, response.Body, start); err != nil {
					response.Body.Close()
					return nil, 0, err
				}
			}
		} else {
			response.Body.Close()
			if size, err = s.Size(key); err != nil {
				return nil, 0, err
			}
			return io.NopCloser(strings.NewReader("")), size, nil
		}
	}
	return response.Body, size, nil
}

// Size reports the object size through a HEAD request.
func (s *S3Storage) Size(key string) (int64, error) {
	request, err := http.NewRequest(http.MethodHead, s.objectURL(key), nil)
	if err != nil {
		return 0, err
	}
	response, err := s.do(request)
	if err != nil {
		return 0, err
	}
	response.Body.Close()
	length, err := strconv.ParseInt(response.Header.Get("Content-Length"), 10, 64)
	if err != nil {
		return 0, err
	}
	return length, nil
}

// DownloadTo copies the object to a local path.
func (s *S3Storage) DownloadTo(key, destination string) error {
	request, err := http.NewRequest(http.MethodGet, s.objectURL(key), nil)
	if err != nil {
		return err
	}
	response, err := s.do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	target, err := os.Create(destination)
	if err != nil {
		return err
	}
	if _, err := io.Copy(target, response.Body); err != nil {
		target.Close()
		return err
	}
	return target.Close()
}

// List enumerates every object under prefix with ListObjectsV2, following
// continuation tokens until the listing is complete. A token that fails
// to advance aborts the listing instead of looping forever against a
// broken endpoint.
func (s *S3Storage) List(ctx context.Context, prefix string) ([]ListedObject, error) {
	var objects []ListedObject
	token := ""
	for {
		query := url.Values{
			"list-type": {"2"},
			"prefix":    {prefix},
		}
		if token != "" {
			query.Set("continuation-token", token)
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet,
			s.bucketURL()+"?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		response, err := s.do(request)
		if err != nil {
			return nil, err
		}
		var document struct {
			XMLName               xml.Name `xml:"ListBucketResult"`
			IsTruncated           bool     `xml:"IsTruncated"`
			NextContinuationToken string   `xml:"NextContinuationToken"`
			Contents              []struct {
				Key          string    `xml:"Key"`
				LastModified time.Time `xml:"LastModified"`
			} `xml:"Contents"`
		}
		decodeErr := xml.NewDecoder(io.LimitReader(response.Body, 32<<20)).Decode(&document)
		response.Body.Close()
		if decodeErr != nil {
			return nil, fmt.Errorf("S3 列出物件失敗：%w", decodeErr)
		}
		for _, entry := range document.Contents {
			objects = append(objects, ListedObject{Key: entry.Key, Modified: entry.LastModified})
		}
		if !document.IsTruncated {
			return objects, nil
		}
		if document.NextContinuationToken == "" || document.NextContinuationToken == token {
			return nil, errors.New("S3 列出物件失敗：分頁標記未前進")
		}
		token = document.NextContinuationToken
	}
}

// Delete removes the object; a missing object is not an error.
func (s *S3Storage) Delete(key string) error {
	request, err := http.NewRequest(http.MethodDelete, s.objectURL(key), nil)
	if err != nil {
		return err
	}
	response, err := s.do(request)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	return nil
}

// s3Transport keeps whole-transfer patience for large ranged reads but bounds
// how long a half-dead endpoint may hold a goroutine before answering headers.
func s3Transport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.TLSHandshakeTimeout = 10 * time.Second
	return transport
}
