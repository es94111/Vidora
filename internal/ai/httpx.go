package ai

import (
	"context"
	"errors"
	"io"
	"math"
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

// Sleep waits between retries; tests replace it to keep the retry ladder quick.
var Sleep = func(delay time.Duration) { time.Sleep(delay) }

// RetryPolicy is one service's configured retry behaviour: at most Retries
// extra attempts after a refused or never-sent request, waiting WaitSeconds
// between attempts. A provider-supplied Retry-After still wins, capped at
// RetryAfterLimitSeconds. The two failure kinds share one count, so "retry 3
// times" means at most three extra requests however they fail.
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
// one. Only the duration is read from the response; the provider's message is
// still discarded, as everywhere else.
func RetryAfter(header, body string) *float64 {
	var seconds *float64
	if strings.TrimSpace(header) != "" {
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(header), 64); err == nil {
			seconds = &parsed
		}
		// An HTTP date is not converted; the planned wait applies instead.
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

// HTTPErrorText explains a rejected request without repeating the provider
// body, which is never kept.
func HTTPErrorText(code int) string {
	switch code {
	case 429:
		return "AI 服務回應 429；" + RateLimitHint
	case 503:
		return "AI 服務回應 503；" + UnavailableHint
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
	networkDelays := []int{}
	httpDelays := []int{}
	if retry {
		networkDelays = NetworkRetryDelays
		httpDelays = HTTPRetryDelays
	}
	nextNetwork := 0
	nextHTTP := 0
	for {
		response, err := send(client, request, timeoutSeconds)
		if err != nil {
			if neverSent(err) && nextNetwork < len(networkDelays) {
				Sleep(time.Duration(networkDelays[nextNetwork]) * time.Second)
				nextNetwork++
				continue
			}
			return HTTPResponse{}, &PlainError{Message: transportMessage(request.URL.String(), err, timeoutSeconds)}
		}
		if response.Status >= 400 {
			retryable := retry && containsInt(HTTPRetryCodes, response.Status)
			var wait *float64
			if retryable {
				wait = RetryAfter(response.Header.Get("Retry-After"), string(response.Body))
			}
			if !retryable || nextHTTP >= len(httpDelays) {
				failure := &PlainError{Message: HTTPErrorText(response.Status), Status: response.Status}
				if response.Status == http.StatusRequestEntityTooLarge || looksLikeContextOverflow(response.Body) {
					// The body only tells a request past the model's window apart,
					// then is discarded like every provider body.
					failure.Overflow = true
				}
				return HTTPResponse{}, failure
			}
			delay := httpDelays[nextHTTP]
			nextHTTP++
			if wait != nil {
				Sleep(time.Duration(*wait * float64(time.Second)))
			} else {
				Sleep(time.Duration(delay) * time.Second)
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
	for retries := 0; ; retries++ {
		response, err := send(client, request, timeoutSeconds)
		wait := time.Duration(policy.WaitSeconds) * time.Second
		if err != nil {
			if !neverSent(err) || retries >= policy.Retries {
				return HTTPResponse{}, &PlainError{Message: transportMessage(request.URL.String(), err, timeoutSeconds)}
			}
		} else if response.Status >= 400 {
			if !containsInt(HTTPRetryCodes, response.Status) || retries >= policy.Retries {
				failure := &PlainError{Message: HTTPErrorText(response.Status), Status: response.Status}
				if response.Status == http.StatusRequestEntityTooLarge || looksLikeContextOverflow(response.Body) {
					failure.Overflow = true
				}
				return HTTPResponse{}, failure
			}
			if after := RetryAfter(response.Header.Get("Retry-After"), string(response.Body)); after != nil {
				wait = time.Duration(*after * float64(time.Second))
			}
		} else {
			return response, nil
		}
		if wait > 0 {
			Sleep(wait)
		}
	}
}

// openWithRetry picks the retry behaviour for one provider request: the
// service's configured policy when it has one, the built-in ladder otherwise.
func openWithRetry(client Doer, request *http.Request, timeoutSeconds float64, policy *RetryPolicy) (HTTPResponse, error) {
	if policy == nil {
		return Open(client, request, timeoutSeconds, true)
	}
	return OpenRetry(client, request, timeoutSeconds, *policy)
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
	response, err := client.Do(request.WithContext(ctx))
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
