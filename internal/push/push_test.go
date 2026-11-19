package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

const testDeviceToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func testKey(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	p8 := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	return key, base64.StdEncoding.EncodeToString(p8)
}

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestConfigFromEnv(t *testing.T) {
	_, encoded := testKey(t)
	if config, err := ConfigFromEnv(env(nil)); config != nil || err != nil {
		t.Fatalf("unset = %v, %v; want disabled without error", config, err)
	}
	partial := map[string]string{EnvKeyID: "ABC123DEFG", EnvTeamID: "3J24GFN36S"}
	if _, err := ConfigFromEnv(env(partial)); err == nil || !strings.Contains(err.Error(), EnvTopic) {
		t.Fatalf("partial config err = %v, want it to name the missing settings", err)
	}
	full := map[string]string{
		EnvKeyID: "ABC123DEFG", EnvTeamID: "3J24GFN36S",
		EnvTopic: "one.shao.vidora", EnvKeyBase64: encoded,
	}
	config, err := ConfigFromEnv(env(full))
	if err != nil || config == nil || config.Topic != "one.shao.vidora" || config.Key == nil {
		t.Fatalf("full config = %+v, %v", config, err)
	}
	broken := map[string]string{}
	for k, v := range full {
		broken[k] = v
	}
	broken[EnvKeyBase64] = base64.StdEncoding.EncodeToString([]byte("not a key"))
	if _, err := ConfigFromEnv(env(broken)); err == nil {
		t.Fatal("an unusable key must refuse to start")
	}
	broken[EnvKeyBase64] = encoded
	broken[EnvKeyID] = "short"
	if _, err := ConfigFromEnv(env(broken)); err == nil {
		t.Fatal("a malformed key id must refuse to start")
	}
}

func TestSignTokenIsVerifiableES256(t *testing.T) {
	key, _ := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	token, err := SignToken(Config{KeyID: "ABC123DEFG", TeamID: "3J24GFN36S", Key: key}, now)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token %q is not a JWT", token)
	}
	var header, claims map[string]any
	decodePart(t, parts[0], &header)
	decodePart(t, parts[1], &claims)
	if header["alg"] != "ES256" || header["kid"] != "ABC123DEFG" {
		t.Fatalf("header = %v", header)
	}
	if claims["iss"] != "3J24GFN36S" || claims["iat"] != float64(now.Unix()) {
		t.Fatalf("claims = %v", claims)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != 64 {
		t.Fatalf("signature length %d (%v), want raw r||s", len(signature), err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r := new(big.Int).SetBytes(signature[:32])
	s := new(big.Int).SetBytes(signature[32:])
	if !ecdsa.Verify(&key.PublicKey, digest[:], r, s) {
		t.Fatal("signature does not verify with the public key")
	}
}

func decodePart(t *testing.T, part string, target any) {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		t.Fatalf("decode %q: %v", part, err)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatalf("unmarshal %q: %v", raw, err)
	}
}

type apnsCall struct {
	host    string
	path    string
	proto   int
	headers http.Header
	body    map[string]any
}

type apnsStub struct {
	mu     sync.Mutex
	calls  []apnsCall
	status int
	reason string
}

func (s *apnsStub) handler(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		s.calls = append(s.calls, apnsCall{host: name, path: r.URL.Path, proto: r.ProtoMajor, headers: r.Header.Clone(), body: body})
		status, reason := s.status, s.reason
		s.mu.Unlock()
		if status == 0 {
			status = http.StatusOK
		}
		w.WriteHeader(status)
		if reason != "" {
			_, _ = w.Write([]byte(`{"reason":"` + reason + `"}`))
		}
	}
}

func newStubClient(t *testing.T, stub *apnsStub, now func() time.Time) (*Client, *ecdsa.PrivateKey) {
	t.Helper()
	production := httptest.NewUnstartedServer(stub.handler("production"))
	production.EnableHTTP2 = true
	production.StartTLS()
	t.Cleanup(production.Close)
	sandbox := httptest.NewUnstartedServer(stub.handler("sandbox"))
	sandbox.EnableHTTP2 = true
	sandbox.StartTLS()
	t.Cleanup(sandbox.Close)
	key, _ := testKey(t)
	client := NewClient(Config{KeyID: "ABC123DEFG", TeamID: "3J24GFN36S", Topic: "one.shao.vidora", Key: key},
		WithHTTPClient(production.Client()), WithHosts(production.URL, sandbox.URL), WithClock(now))
	// Both stubs share httptest's certificate pool via the production client.
	return client, key
}

func TestSendSpeaksTheAPNsProtocol(t *testing.T) {
	stub := &apnsStub{}
	now := time.Unix(1_800_000_000, 0)
	client, _ := newStubClient(t, stub, func() time.Time { return now })
	notification, ok := ForJob(FinishedJob{Kind: "transcribe", Status: "completed", VideoID: "video-1", JobID: "job-1"}, "期末簡報")
	if !ok {
		t.Fatal("a completed transcription must notify")
	}
	result, err := client.Send(context.Background(), testDeviceToken, EnvironmentProduction, notification)
	if err != nil || result.Status != http.StatusOK {
		t.Fatalf("send = %+v, %v", result, err)
	}
	if _, err := client.Send(context.Background(), testDeviceToken, EnvironmentDevelopment, notification); err != nil {
		t.Fatalf("sandbox send: %v", err)
	}
	if len(stub.calls) != 2 || stub.calls[0].host != "production" || stub.calls[1].host != "sandbox" {
		t.Fatalf("calls = %+v, want production then sandbox", stub.calls)
	}
	call := stub.calls[0]
	if call.proto != 2 {
		t.Fatalf("APNs requires HTTP/2, got HTTP/%d", call.proto)
	}
	if call.path != "/3/device/"+testDeviceToken {
		t.Fatalf("path = %q", call.path)
	}
	if !strings.HasPrefix(call.headers.Get("authorization"), "bearer ") ||
		call.headers.Get("apns-topic") != "one.shao.vidora" ||
		call.headers.Get("apns-push-type") != "alert" ||
		call.headers.Get("apns-collapse-id") != "job-1" {
		t.Fatalf("headers = %v", call.headers)
	}
	aps, _ := call.body["aps"].(map[string]any)
	alert, _ := aps["alert"].(map[string]any)
	if alert["title"] != "轉錄完成" || alert["body"] != "《期末簡報》的字幕已可查看" ||
		aps["thread-id"] != "video-1" || aps["sound"] != "default" ||
		call.body["video_id"] != "video-1" || call.body["job_id"] != "job-1" {
		t.Fatalf("payload = %v", call.body)
	}
	// The provider JWT is reused within its lifetime and refreshed after.
	if stub.calls[1].headers.Get("authorization") != call.headers.Get("authorization") {
		t.Fatal("the provider token must be cached between deliveries")
	}
	now = now.Add(tokenLifetime + time.Minute)
	if _, err := client.Send(context.Background(), testDeviceToken, EnvironmentProduction, notification); err != nil {
		t.Fatalf("send after refresh: %v", err)
	}
	if stub.calls[2].headers.Get("authorization") == call.headers.Get("authorization") {
		t.Fatal("the provider token must be refreshed after 50 minutes")
	}
}

func TestResultGone(t *testing.T) {
	for _, gone := range []Result{{Status: 410, Reason: "Unregistered"}, {Status: 400, Reason: "BadDeviceToken"},
		{Status: 400, Reason: "DeviceTokenNotForTopic"}, {Status: 410}} {
		if !gone.Gone() {
			t.Fatalf("%+v must be gone", gone)
		}
	}
	for _, kept := range []Result{{Status: 200}, {Status: 429, Reason: "TooManyRequests"}, {Status: 500, Reason: "InternalServerError"}} {
		if kept.Gone() {
			t.Fatalf("%+v must not be gone", kept)
		}
	}
}

func TestForJobOnlyTranscriptionsNotify(t *testing.T) {
	failed, ok := ForJob(FinishedJob{Kind: "pipeline", Status: "failed", VideoID: "video-1", JobID: "job-1", AutoProcess: true}, "訪談")
	if !ok || failed.Title != "轉錄失敗" || failed.Body != "《訪談》處理失敗，請開啟 Vidora 查看" {
		t.Fatalf("failed pipeline = %+v, %v", failed, ok)
	}
	for _, skipped := range []FinishedJob{
		{Kind: "transcribe", Status: "cancelled"}, {Kind: "transcribe", Status: "running"},
		{Kind: "translate_preview", Status: "completed"}, {Kind: "chapters", Status: "failed"},
		{Kind: "summarize", Status: "completed"},
		// A download-only import never transcribed anything.
		{Kind: "pipeline", Status: "completed", AutoProcess: false},
	} {
		skipped.VideoID, skipped.JobID = "video-1", "job-1"
		if _, ok := ForJob(skipped, "x"); ok {
			t.Fatalf("%+v must not notify", skipped)
		}
	}
	untitled, _ := ForJob(FinishedJob{Kind: "transcribe", Status: "completed", VideoID: "video-1"}, "  ")
	if untitled.Body != "《未命名影片》的字幕已可查看" {
		t.Fatalf("untitled body = %q", untitled.Body)
	}
	long, _ := ForJob(FinishedJob{Kind: "transcribe", Status: "completed", VideoID: "video-1", JobID: "job-1"}, strings.Repeat("長", 100))
	if strings.Count(long.Body, "長") != maxTitleRunes-1 || !strings.Contains(long.Body, "…") {
		t.Fatalf("long title not clipped to %d runes: %q", maxTitleRunes, long.Body)
	}
}

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	key, _ := hex.DecodeString(strings.Repeat("4d", 32))
	handle, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store.New(handle)
}

func TestNotifierForgetsGoneTokens(t *testing.T) {
	ctx := context.Background()
	records := openTestStore(t)
	gone := strings.Repeat("ab", 32)
	_ = records.RegisterPushDevice(ctx, testDeviceToken, "owner@example.com", "jti", EnvironmentProduction)
	_ = records.RegisterPushDevice(ctx, gone, "owner@example.com", "jti", EnvironmentDevelopment)
	_ = records.RegisterPushDevice(ctx, strings.Repeat("cd", 32), "someone@example.com", "jti", EnvironmentProduction)
	sender := &fakeSender{gone: gone}
	notifier := &Notifier{Sender: sender, Store: records}
	notification, _ := ForJob(FinishedJob{Kind: "transcribe", Status: "completed", VideoID: "video-1", JobID: "job-1"}, "x")
	notifier.Notify(ctx, "owner@example.com", notification)
	if len(sender.sent) != 2 {
		t.Fatalf("sent to %v, want only the owner's two phones", sender.sent)
	}
	devices, _ := records.PushDevicesFor(ctx, "owner@example.com")
	if len(devices) != 1 || devices[0].Token != testDeviceToken {
		t.Fatalf("remaining = %v, want the gone token forgotten", devices)
	}
}

type fakeSender struct {
	gone string
	sent []string
}

func (f *fakeSender) Send(_ context.Context, token, environment string, _ Notification) (Result, error) {
	f.sent = append(f.sent, environment+":"+token)
	if token == f.gone {
		return Result{Status: http.StatusGone, Reason: "Unregistered"}, nil
	}
	return Result{Status: http.StatusOK}, nil
}
