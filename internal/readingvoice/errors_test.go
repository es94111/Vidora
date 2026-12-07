package readingvoice

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestElevenLabsErrorClassification pins the allowlist parsing: detail.code
// wins over the legacy detail.status, only the two fields and a validated
// request_id are read, and unknown shapes fall back to the status mapping.
func TestElevenLabsErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		wantCode  string
		wantReqID string
		wantErr   error
	}{
		{"code wins over status", 400,
			`{"detail":{"code":"voice_not_found","status":"quota_exceeded","request_id":"req-123_AB"}}`,
			CodeVoiceUnavailable, "req-123_AB", ErrVoice},
		{"status only legacy", 400,
			`{"detail":{"status":"voice_access_denied"}}`,
			CodeVoiceUnavailable, "", ErrVoice},
		{"detail as bare string", 400,
			`{"detail":"voice_not_found"}`,
			CodeVoiceUnavailable, "", ErrVoice},
		{"quota code", 400,
			`{"detail":{"code":"quota_exceeded","message":"You have 0 credits"}}`,
			CodeQuotaExceeded, "", ErrGeneration},
		{"insufficient balance status", 402,
			`{"detail":{"status":"insufficient_balance"}}`,
			CodeQuotaExceeded, "", ErrGeneration},
		{"unknown code falls back to status", 400,
			`{"detail":{"code":"some_new_model_error","status":"also_unknown"}}`,
			CodeUnknown, "", ErrGeneration},
		{"non JSON body falls back to status", 404,
			`<html>not found</html>`,
			CodeUnknown, "", ErrGeneration},
		{"request id with URL shape is dropped", 400,
			`{"detail":{"code":"voice_not_found","request_id":"https://evil.example/x?sig=secret"}}`,
			CodeVoiceUnavailable, "", ErrVoice},
		{"auth by status", 401, `{"detail":{"code":"unrecognised"}}`,
			CodeAuthPermission, "", ErrGeneration},
		{"server error by status", 503, ``,
			CodeUpstream5xx, "", ErrGeneration},
		{"valid legacy status follows unknown code", 400, `{"detail":{"code":"future_error","status":"voice_not_found"}}`,
			CodeVoiceUnavailable, "", ErrVoice},
		{"invalid voice ID", 400, `{"detail":{"code":"invalid_voice_id"}}`,
			CodeVoiceIDInvalid, "", ErrVoice},
		{"invalid voice settings is a parameter error", 400, `{"detail":{"code":"invalid_voice_settings"}}`,
			CodeModelParameter, "", ErrGeneration},
		{"workspace permission is distinct from quota", 403, `{"detail":{"code":"insufficient_permissions"}}`,
			CodeAuthPermission, "", ErrGeneration},
		{"workspace not found", 404, `{"detail":{"code":"workspace_not_found"}}`,
			CodeAuthPermission, "", ErrGeneration},
		{"model access denied", 403, `{"detail":{"code":"model_access_denied"}}`,
			CodeModelParameter, "", ErrGeneration},
		{"validation error response", 422, `{"detail":[{"loc":["body","model_id"],"msg":"invalid"}]}`,
			CodeModelParameter, "", ErrGeneration},
		{"payment required", 402, `{"detail":{"code":"insufficient_credits"}}`,
			CodeQuotaExceeded, "", ErrGeneration},
		{"concurrency limit", 429, `{"detail":{"code":"concurrent_limit_exceeded"}}`,
			CodeRateLimited, "", ErrBusy},
		{"upstream timeout", 504, ``, CodeTimeout, "", ErrGeneration},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := failureForStatus(ElevenLabs, tc.status, []byte(tc.body), nil)
			if failure.Code != tc.wantCode {
				t.Fatalf("code = %q, want %q", failure.Code, tc.wantCode)
			}
			if failure.ProviderRequestID != tc.wantReqID {
				t.Fatalf("request id = %q, want %q", failure.ProviderRequestID, tc.wantReqID)
			}
			if failure.HTTPStatus != tc.status {
				t.Fatalf("http status = %d, want %d", failure.HTTPStatus, tc.status)
			}
			if !errors.Is(failure, tc.wantErr) {
				t.Fatalf("sentinel = %v, want %v", failure.Err, tc.wantErr)
			}
		})
	}
}

// TestFailureNeverCarriesProviderBody feeds the classifier a body stuffed
// with an API key, a signed URL and transcript text and proves none of it
// reaches the stored message.
func TestFailureNeverCarriesProviderBody(t *testing.T) {
	body := `{"detail":{"code":"voice_not_found","status":"x","message":"key sk-live-SECRETKEY https://cdn.example/a.mp3?sig=SIGNEDSECRET 逐字稿原文片段","request_id":"ok-1"}}`
	failure := failureForStatus(ElevenLabs, http.StatusBadRequest, []byte(body), nil)
	for _, secret := range []string{"sk-live-SECRETKEY", "SIGNEDSECRET", "逐字稿原文片段", "cdn.example"} {
		if strings.Contains(failure.Message, secret) || strings.Contains(failure.Error(), secret) {
			t.Fatalf("failure message leaked %q: %q", secret, failure.Message)
		}
	}
	if failure.ProviderRequestID != "ok-1" {
		t.Fatalf("request id = %q, want the validated one kept", failure.ProviderRequestID)
	}
}

// TestSynthesizeClassifiesUpstreamStatuses drives the whole client against
// a fake transport for the status matrix the issue requires.
func TestSynthesizeClassifiesUpstreamStatuses(t *testing.T) {
	env := map[string]string{
		"VIDORA_OPENAI_TTS_API_KEY":     "openai-fixture",
		"VIDORA_ELEVENLABS_TTS_API_KEY": "eleven-fixture",
	}
	for _, tc := range []struct {
		provider string
		status   int
		body     string
		wantCode string
		wantErr  error
	}{
		{OpenAI, 400, `{"error":{"message":"bad voice"}}`, CodeModelParameter, ErrGeneration},
		{OpenAI, 401, ``, CodeAuthPermission, ErrGeneration},
		{OpenAI, 403, ``, CodeAuthPermission, ErrGeneration},
		{OpenAI, 402, ``, CodeQuotaExceeded, ErrGeneration},
		{OpenAI, 429, ``, CodeRateLimited, ErrBusy},
		{OpenAI, 500, ``, CodeUpstream5xx, ErrGeneration},
		{ElevenLabs, 400, `{"detail":{"code":"model_not_allowed"}}`, CodeModelParameter, ErrGeneration},
		{ElevenLabs, 404, ``, CodeUnknown, ErrGeneration},
		{ElevenLabs, 429, `{"detail":{"status":"rate_limit_reached"}}`, CodeRateLimited, ErrBusy},
	} {
		t.Run(tc.provider+"/"+http.StatusText(tc.status), func(t *testing.T) {
			client := New(func(name string) string { return env[name] }, nil)
			client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Header: http.Header{},
					Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			voice := ""
			switch tc.provider {
			case OpenAI:
				voice = "marin" // default voice, skips the catalog
			case ElevenLabs:
				voice = "1AKkSX7KMPHIWuz76m0n"
			}
			_, err := client.Synthesize(context.Background(), tc.provider, voice, "你好")
			var failure *Failure
			if !errors.As(err, &failure) {
				t.Fatalf("error = %v, want a *Failure", err)
			}
			if failure.Code != tc.wantCode || failure.HTTPStatus != tc.status {
				t.Fatalf("failure = %+v, want code %q status %d", failure, tc.wantCode, tc.status)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("sentinel = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

// TestSynthesizeTimeoutClassification shrinks the client deadline so a
// hanging provider surfaces as a timeout, not a generic failure.
func TestSynthesizeTimeoutClassification(t *testing.T) {
	original := speechTimeout
	speechTimeout = 50 * time.Millisecond
	defer func() { speechTimeout = original }()
	env := map[string]string{"VIDORA_OPENAI_TTS_API_KEY": "fixture"}
	client := New(func(name string) string { return env[name] }, nil)
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	_, err := client.Synthesize(context.Background(), OpenAI, "marin", "你好")
	var failure *Failure
	if !errors.As(err, &failure) || failure.Code != CodeTimeout {
		t.Fatalf("error = %v, want a timeout failure", err)
	}
}

// TestSynthesizeCapturesSuccessAttribution proves the provider-reported
// values land on the Result: ElevenLabs' request-id and character-cost
// headers (the reported character count, not the text length) and OpenAI's
// x-request-id.
func TestSynthesizeCapturesSuccessAttribution(t *testing.T) {
	env := map[string]string{
		"VIDORA_OPENAI_TTS_API_KEY":     "openai-fixture",
		"VIDORA_ELEVENLABS_TTS_API_KEY": "eleven-fixture",
	}
	client := New(func(name string) string { return env[name] }, nil)
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Host, "elevenlabs") {
			return &http.Response{StatusCode: 200, Header: http.Header{
				"Request-Id": {"el-req-42"}, "Character-Cost": {"17"},
			}, Body: io.NopCloser(strings.NewReader("ID3-audio"))}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{
			"X-Request-Id": {"oai-req-7"},
		}, Body: io.NopCloser(strings.NewReader("ID3-audio"))}, nil
	})
	result, err := client.Synthesize(context.Background(), ElevenLabs, "SomeVoice9", "你好，世界！這是測試。")
	if err != nil {
		t.Fatalf("elevenlabs: %v", err)
	}
	if result.ProviderRequestID != "el-req-42" || result.ReportedChars == nil || *result.ReportedChars != 17 {
		t.Fatalf("elevenlabs attribution = %+v", result)
	}
	if result.UpstreamStatus != 200 || result.Voice != "SomeVoice9" || result.Model == "" {
		t.Fatalf("elevenlabs result = %+v", result)
	}
	result, err = client.Synthesize(context.Background(), OpenAI, "marin", "hello")
	if err != nil {
		t.Fatalf("openai: %v", err)
	}
	if result.ProviderRequestID != "oai-req-7" || result.ReportedChars != nil {
		t.Fatalf("openai attribution = %+v, want request id only", result)
	}
}

// TestFailureForStatusRequestIDHeaders pins the per-provider request-id
// header on the failure path: OpenAI and Gemini report theirs in
// x-request-id, ElevenLabs in request-id. Reading only request-id (as the
// failure path once did) silently drops every OpenAI failure's id.
func TestFailureForStatusRequestIDHeaders(t *testing.T) {
	openAI := failureForStatus(OpenAI, http.StatusInternalServerError,
		[]byte(`{"error":{"message":"boom"}}`), http.Header{"X-Request-Id": {"oai-req-fail-1"}})
	if openAI.ProviderRequestID != "oai-req-fail-1" {
		t.Fatalf("openai failure request id = %q, want the x-request-id value", openAI.ProviderRequestID)
	}
	gemini := failureForStatus(Gemini, http.StatusInternalServerError, nil,
		http.Header{"X-Request-Id": {"gem-req-2"}})
	if gemini.ProviderRequestID != "gem-req-2" {
		t.Fatalf("gemini failure request id = %q, want the x-request-id value", gemini.ProviderRequestID)
	}
	eleven := failureForStatus(ElevenLabs, http.StatusBadRequest,
		[]byte(`{"detail":{"code":"voice_not_found"}}`), http.Header{"Request-Id": {"el-req-3"}})
	if eleven.ProviderRequestID != "el-req-3" {
		t.Fatalf("elevenlabs failure request id = %q, want the request-id value", eleven.ProviderRequestID)
	}

	env := map[string]string{"VIDORA_OPENAI_TTS_API_KEY": "openai-fixture"}
	client := New(func(name string) string { return env[name] }, nil)
	client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusInternalServerError,
			Header: http.Header{"X-Request-Id": {"oai-req-fail-9"}},
			Body:   io.NopCloser(strings.NewReader(`{"error":{"message":"boom"}}`))}, nil
	})
	_, err := client.Synthesize(context.Background(), OpenAI, "marin", "你好")
	var failure *Failure
	if !errors.As(err, &failure) {
		t.Fatalf("error = %v, want a *Failure", err)
	}
	if failure.ProviderRequestID != "oai-req-fail-9" {
		t.Fatalf("synthesized failure request id = %q, want the x-request-id value", failure.ProviderRequestID)
	}
}

// blockingBody stands in for a provider that sent its headers and then
// stalled: Read waits for the request context to end and reports its
// error, exactly what a real body read does when the caller cancels or
// the synthesis deadline hits mid-stream.
type blockingBody struct{ ctx context.Context }

func (b blockingBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (b blockingBody) Close() error { return nil }

// TestSynthesizeBodyReadCancellation proves a listener going away while
// the audio is still streaming back surfaces as their cancellation, not
// as an invalid-audio provider failure (which would also write a
// service-error row for a manual cancel).
func TestSynthesizeBodyReadCancellation(t *testing.T) {
	env := map[string]string{
		"VIDORA_OPENAI_TTS_API_KEY": "openai-fixture",
		"VIDORA_GEMINI_TTS_API_KEY": "gemini-fixture",
	}
	for _, provider := range []string{OpenAI, Gemini} {
		t.Run(provider, func(t *testing.T) {
			client := New(func(name string) string { return env[name] }, nil)
			served := make(chan struct{})
			client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				close(served)
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{},
					Body: blockingBody{ctx: r.Context()}}, nil
			})
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				_, err := client.Synthesize(ctx, provider, "", "你好")
				done <- err
			}()
			<-served
			cancel()
			err := <-done
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want the caller's cancellation", err)
			}
			var failure *Failure
			if errors.As(err, &failure) {
				t.Fatalf("cancellation misclassified as %+v", failure)
			}
		})
	}
}

// TestSynthesizeBodyReadTimeout proves the same stall, ended by the
// synthesis deadline instead of the caller, classifies as a timeout.
func TestSynthesizeBodyReadTimeout(t *testing.T) {
	original := speechTimeout
	speechTimeout = 50 * time.Millisecond
	defer func() { speechTimeout = original }()
	env := map[string]string{
		"VIDORA_OPENAI_TTS_API_KEY": "openai-fixture",
		"VIDORA_GEMINI_TTS_API_KEY": "gemini-fixture",
	}
	for _, provider := range []string{OpenAI, Gemini} {
		t.Run(provider, func(t *testing.T) {
			client := New(func(name string) string { return env[name] }, nil)
			client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{},
					Body: blockingBody{ctx: r.Context()}}, nil
			})
			_, err := client.Synthesize(context.Background(), provider, "", "你好")
			var failure *Failure
			if !errors.As(err, &failure) || failure.Code != CodeTimeout {
				t.Fatalf("error = %v, want a timeout failure, not invalid audio", err)
			}
		})
	}
}

// TestCharacterCostParsing keeps an absent or malformed header unknown.
func TestCharacterCostParsing(t *testing.T) {
	if got := characterCost(http.Header{}); got != nil {
		t.Fatalf("absent header = %v, want nil", *got)
	}
	if got := characterCost(http.Header{"Character-Cost": {"not-a-number"}}); got != nil {
		t.Fatalf("malformed header = %v, want nil", *got)
	}
	if got := characterCost(http.Header{"Character-Cost": {"-3"}}); got != nil {
		t.Fatalf("negative header = %v, want nil", *got)
	}
	if got := characterCost(http.Header{"Character-Cost": {"0"}}); got == nil || *got != 0 {
		t.Fatalf("zero header = %v, want a real zero", got)
	}
}
