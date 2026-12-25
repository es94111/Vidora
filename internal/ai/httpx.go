package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/rand"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var retryDelayFieldRe = regexp.MustCompile(`"retryDelay"\s*:\s*"?([0-9]+(?:\.[0-9]+)?)s`)

// Doer sends one HTTP request. *http.Client satisfies it, and tests substitute
// their own so no test reaches a provider.
type Doer interface {
	Do(request *http.Request) (*http.Response, error)
}

// Sleep waits between retries unless the request context is canceled. Tests
// replace it to keep the retry ladder quick.
var Sleep = func(ctx context.Context, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

// jitterSource is swappable in tests; production uses math/rand.
var jitterSource = rand.Float64

// jitteredDelay spreads a scheduled wait over [base/2, base) so a burst of
// clients throttled at the same time does not retry in lockstep and re-trigger
// the limit. A Retry-After the provider names explicitly is never jittered.
func jitteredDelay(seconds float64) time.Duration {
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds * (0.5 + 0.5*jitterSource()) * float64(time.Second))
}

// RetryPolicy is one service's configured retry behaviour: at most Retries
// extra attempts after a refused or never-sent request, waiting up to
// WaitSeconds between attempts with jitter applied (the provider-supplied
// Retry-After still wins, capped at RetryAfterLimitSeconds). The two failure
// kinds share one count, so "retry 3 times" means at most three extra
// requests however they fail.
type RetryPolicy struct {
	Retries     int
	WaitSeconds int
}

// HTTPResponse is the part of a response this package keeps: the status, the
// headers a retry looks at, and the body.
type HTTPResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

// RetryAfter is the wait the provider asked for, or nil when it did not name
// one. The header may carry a number of seconds or an HTTP-date (RFC 7231); a
// date in the past is treated as absent. Only the duration is read from the
// response; the provider's message is still discarded, as everywhere else.
func RetryAfter(header, body string) *float64 {
	var seconds *float64
	if trimmed := strings.TrimSpace(header); trimmed != "" {
		if parsed, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			seconds = &parsed
		} else if when, err := http.ParseTime(trimmed); err == nil {
			// A past date is absent: the planned wait applies instead.
			if delta := time.Until(when).Seconds(); delta >= 0 {
				seconds = &delta
			}
		}
	}
	if seconds == nil {
		if len(body) > 4096 {
			body = body[:4096]
		}
		if match := retryDelayFieldRe.FindStringSubmatch(body); match != nil {
			if parsed, err := strconv.ParseFloat(match[1], 64); err == nil {
				seconds = &parsed
			}
		}
	}
	if seconds == nil || *seconds < 0 {
		return nil
	}
	limited := math.Min(*seconds, RetryAfterLimitSeconds)
	return &limited
}

// contextOverflowMarkers are the provider phrases that mean the request was
// longer than the model's window.
var contextOverflowMarkers = []string{
	"context_length_exceeded",
	"context length",
	"context window",
	"too many tokens",
	"token limit",
	"prompt is too long",
	"prompt too long",
	"input is too long",
	"reduce the length",
	"maximum number of tokens",
	"input token count",
	"exceeds the maximum",
	"request too large",
	"payload too large",
}

// looksLikeContextOverflow scans a refused response for the phrases that mean
// the request was too long for the model. Only the answer matters; the body is
// not kept.
func looksLikeContextOverflow(body []byte) bool {
	if len(body) > 8192 {
		body = body[:8192]
	}
	text := strings.ToLower(string(body))
	for _, marker := range contextOverflowMarkers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// refusesTemperature reports an answer that names the temperature as what is
// wrong with the request.
func refusesTemperature(response HTTPResponse) bool {
	var reply struct {
		Error struct {
			Message string `json:"message"`
			Param   string `json:"param"`
		} `json:"error"`
	}
	if response.Status != http.StatusBadRequest || json.Unmarshal(response.Body, &reply) != nil {
		return false
	}
	return reply.Error.Param == "temperature" || strings.Contains(strings.ToLower(reply.Error.Message), "temperature")
}

// refusal is the error for an answer that ends the attempts. The body only
// tells what a caller can do about it, then is discarded like every provider
// body.
func refusal(response HTTPResponse) *PlainError {
	return &PlainError{
		Message:     HTTPErrorText(response.Status),
		Status:      response.Status,
		Overflow:    response.Status == http.StatusRequestEntityTooLarge || looksLikeContextOverflow(response.Body),
		Temperature: refusesTemperature(response),
	}
}

// HTTPErrorText explains a rejected request without repeating the provider
// body, which is never kept.
func HTTPErrorText(code int) string {
	switch code {
	case 429:
		return "AI 服務回應 429；" + RateLimitHint
	case 408:
		return "AI 服務回應 408；" + UnavailableHint
	case 500, 502, 503, 504, 529:
		return "AI 服務回應 " + strconv.Itoa(code) + "；" + UnavailableHint
	}
	message := "AI 服務回應 " + strconv.Itoa(code) + "；供應商回應內容未保存。"
	if code == 401 || code == 403 {
		message += AuthFailureHint
	}
	return message
}

// Open sends a request and replays the provider's own retry ladder: transport
// failures first, then the throttling and unavailability statuses.
func Open(client Doer, request *http.Request, timeoutSeconds float64, retry bool) (HTTPResponse, error) {
	return open(client, request, timeoutSeconds, retry, nil)
}

func open(client Doer, request *http.Request, timeoutSeconds float64, retry bool, onFailure func(HTTPResponse)) (HTTPResponse, error) {
	defer closeRequestBody(request.Body)
	networkDelays := []int{}
	httpDelays := []int{}
	if retry && requestBodyReplayable(request) {
		networkDelays = NetworkRetryDelays
		httpDelays = HTTPRetryDelays
	}
	nextNetwork := 0
	nextHTTP := 0
	for {
		response, err := send(client, request, timeoutSeconds)
		if err != nil {
			if neverSent(err) && nextNetwork < len(networkDelays) {
				if err := Sleep(request.Context(), jitteredDelay(float64(networkDelays[nextNetwork]))); err != nil {
					return HTTPResponse{}, err
				}
				nextNetwork++
				continue
			}
			return HTTPResponse{}, &PlainError{Message: transportMessage(request.URL.String(), err, timeoutSeconds)}
		}
		if response.Status >= 400 {
			if onFailure != nil {
				onFailure(response)
			}
			retryable := retry && containsInt(HTTPRetryCodes, response.Status)
			var wait *float64
			if retryable {
				wait = RetryAfter(response.Header.Get("Retry-After"), string(response.Body))
			}
			if !retryable || nextHTTP >= len(httpDelays) {
				return HTTPResponse{}, refusal(response)
			}
			delay := httpDelays[nextHTTP]
			nextHTTP++
			if wait != nil {
				if err := Sleep(request.Context(), time.Duration(*wait*float64(time.Second))); err != nil {
					return HTTPResponse{}, err
				}
			} else if err := Sleep(request.Context(), jitteredDelay(float64(delay))); err != nil {
				return HTTPResponse{}, err
			}
			continue
		}
		return response, nil
	}
}

// OpenRetry sends a request under a service's configured retry policy: the flat
// wait the administrator set, at most policy.Retries extra attempts, with the
// provider's own Retry-After still winning when it names one. Transport
// failures where no byte left and the throttling statuses share one count.
func OpenRetry(client Doer, request *http.Request, timeoutSeconds float64, policy RetryPolicy) (HTTPResponse, error) {
	return openRetry(client, request, timeoutSeconds, policy, nil)
}

func openRetry(client Doer, request *http.Request, timeoutSeconds float64, policy RetryPolicy, onFailure func(HTTPResponse)) (HTTPResponse, error) {
	defer closeRequestBody(request.Body)
	retryLimit := policy.Retries
	if !requestBodyReplayable(request) {
		retryLimit = 0
	}
	for retries := 0; ; retries++ {
		response, err := send(client, request, timeoutSeconds)
		wait := jitteredDelay(float64(policy.WaitSeconds))
		if err != nil {
			if !neverSent(err) || retries >= retryLimit {
				return HTTPResponse{}, &PlainError{Message: transportMessage(request.URL.String(), err, timeoutSeconds)}
			}
		} else if response.Status >= 400 {
			if onFailure != nil {
				onFailure(response)
			}
			if !containsInt(HTTPRetryCodes, response.Status) || retries >= retryLimit {
				return HTTPResponse{}, refusal(response)
			}
			if after := RetryAfter(response.Header.Get("Retry-After"), string(response.Body)); after != nil {
				wait = time.Duration(*after * float64(time.Second))
			}
		} else {
			return response, nil
		}
		if err := Sleep(request.Context(), wait); err != nil {
			return HTTPResponse{}, err
		}
	}
}

// openWithRetry picks the retry behaviour for one provider request: the
// service's configured policy when it has one, the built-in ladder otherwise.
func openWithRetry(client Doer, request *http.Request, timeoutSeconds float64, policy *RetryPolicy) (HTTPResponse, error) {
	return openWithObservedRetry(client, request, timeoutSeconds, policy, nil)
}

func openWithObservedRetry(client Doer, request *http.Request, timeoutSeconds float64, policy *RetryPolicy, onFailure func(HTTPResponse)) (HTTPResponse, error) {
	if policy == nil {
		return open(client, request, timeoutSeconds, true, onFailure)
	}
	return openRetry(client, request, timeoutSeconds, *policy, onFailure)
}

func requestBodyReplayable(request *http.Request) bool {
	return request.Body == nil || request.Body == http.NoBody || request.GetBody != nil
}

func closeRequestBody(body io.ReadCloser) {
	if body != nil && body != http.NoBody {
		_ = body.Close()
	}
}

// send performs one attempt, with the timeout applied the way urllib applied
// it: to the whole exchange, not just to the dial.
func send(client Doer, request *http.Request, timeoutSeconds float64) (HTTPResponse, error) {
	ctx := request.Context()
	cancel := context.CancelFunc(func() {})
	if timeoutSeconds > 0 {
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeoutSeconds*float64(time.Second)))
	}
	defer cancel()
	attempt := request.WithContext(ctx)
	if request.Body != nil && request.Body != http.NoBody && request.GetBody != nil {
		body, err := request.GetBody()
		if err != nil {
			return HTTPResponse{}, err
		}
		attempt.Body = body
	}
	response, err := client.Do(attempt)
	if err != nil {
		return HTTPResponse{}, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 32<<20))
	if err != nil {
		return HTTPResponse{}, err
	}
	return HTTPResponse{Status: response.StatusCode, Header: response.Header, Body: body}, nil
}

// neverSent is true for failures that happen before any byte leaves, so a retry
// cannot repeat a call the provider already billed for.
func neverSent(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var dns *net.DNSError
	return errors.As(err, &dns)
}

// transportMessage explains a failure that was not a provider answer.
func transportMessage(rawURL string, err error, timeoutSeconds float64) string {
	if isTimeout(err) {
		return "AI 服務在 " + strconv.FormatFloat(timeoutSeconds, 'g', -1, 64) + " 秒內未回應；請稍後再試。"
	}
	message := "無法連線至 AI 服務：" + err.Error()
	var dns *net.DNSError
	if errors.As(err, &dns) {
		message += "（無法解析 " + SplitURL(rawURL).Hostname() + "，請檢查伺服器或容器的 DNS 與對外網路設定）"
	}
	return message
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var timeout interface{ Timeout() bool }
	return errors.As(err, &timeout) && timeout.Timeout()
}

func containsInt(values []int, want int) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
