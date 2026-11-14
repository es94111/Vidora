package ai

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

// dialWebSocketWithRetry retries only handshake failures that cannot have sent
// setup or audio to the provider. Once the connection is established, the
// session is never replayed by this helper.
func dialWebSocketWithRetry(ctx context.Context, url string, options *websocket.DialOptions, timeout time.Duration,
	policy *RetryPolicy) (*websocket.Conn, *http.Response, error) {
	var networkRetries, httpRetries, configuredRetries int
	for {
		dialCtx, cancel := context.WithTimeout(ctx, timeout)
		conn, response, err := websocket.Dial(dialCtx, url, options)
		if err == nil {
			cancel()
			return conn, response, nil
		}

		var wait time.Duration
		retryableStatus := response != nil && containsInt(HTTPRetryCodes, response.StatusCode)
		neverSentFailure := response == nil && neverSent(err)
		if policy != nil {
			if configuredRetries >= policy.Retries || (!retryableStatus && !neverSentFailure) {
				cancel()
				closeDialResponse(response)
				return nil, response, err
			}
			wait = jitteredDelay(float64(policy.WaitSeconds))
			configuredRetries++
		} else if response != nil && retryableStatus {
			if httpRetries >= len(HTTPRetryDelays) {
				cancel()
				closeDialResponse(response)
				return nil, response, err
			}
			wait = jitteredDelay(float64(HTTPRetryDelays[httpRetries]))
			httpRetries++
		} else if neverSentFailure {
			if networkRetries >= len(NetworkRetryDelays) {
				cancel()
				closeDialResponse(response)
				return nil, response, err
			}
			wait = jitteredDelay(float64(NetworkRetryDelays[networkRetries]))
			networkRetries++
		} else {
			cancel()
			closeDialResponse(response)
			return nil, response, err
		}

		var retryAfter *float64
		if response != nil {
			retryAfter = RetryAfter(response.Header.Get("Retry-After"), "")
			if retryAfter == nil && response.Body != nil {
				body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
				retryAfter = RetryAfter("", string(body))
			}
		}
		cancel()
		if retryAfter != nil {
			wait = time.Duration(*retryAfter * float64(time.Second))
		}
		closeDialResponse(response)
		if err := Sleep(ctx, wait); err != nil {
			return nil, nil, err
		}
	}
}

func closeDialResponse(response *http.Response) {
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
}
