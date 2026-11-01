package pricing

import (
	"context"
	"io"
	"net/http"
	"time"
	"unicode/utf8"
)

// userAgent identifies the catalog reader; the Python service sends the same.
const userAgent = "Vidora-pricing-catalog/2.0"

// HTTPClient is the slice of http.Client the sync needs; tests serve fixtures
// from an in-memory transport.
type HTTPClient interface {
	Do(request *http.Request) (*http.Response, error)
}

// FetchResult is one conditional download.
type FetchResult struct {
	Text         string
	ETag         *string
	LastModified *string
	NotModified  bool
}

func (s *Service) client() HTTPClient {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func headerValue(response *http.Response, name string) *string {
	value := response.Header.Get(name)
	if value == "" {
		return nil
	}
	return &value
}

// Fetch downloads the catalog with the conditional headers the state row
// provides. Every failure is an operator-visible AdminError with a generic
// message: the source may echo request details back, so its body goes nowhere.
func (s *Service) Fetch(ctx context.Context, url string, etag, lastModified *string) (FetchResult, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return FetchResult{}, invalid("無法連線價格來源，請確認網路後重試。")
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Accept", "application/json,text/json;q=0.9,*/*;q=0.1")
	if etag != nil && *etag != "" {
		request.Header.Set("If-None-Match", *etag)
	}
	if lastModified != nil && *lastModified != "" {
		request.Header.Set("If-Modified-Since", *lastModified)
	}
	response, err := s.client().Do(request)
	if err != nil {
		return FetchResult{}, invalid("無法連線價格來源，請確認網路後重試。")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotModified {
		return FetchResult{ETag: etag, LastModified: lastModified, NotModified: true}, nil
	}
	if response.StatusCode >= 400 || response.StatusCode < 200 {
		return FetchResult{}, invalid("價格來源回應 HTTP " + itoa(response.StatusCode) + "。")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, MaxBytes+1))
	if err != nil {
		return FetchResult{}, invalid("無法連線價格來源，請確認網路後重試。")
	}
	if len(data) > MaxBytes {
		return FetchResult{}, invalid("價格來源檔案過大，已取消更新。")
	}
	text, ok := decodeUTF8BOM(data)
	if !ok {
		return FetchResult{}, invalid("價格來源不是 UTF-8 文字。")
	}
	return FetchResult{
		Text:         text,
		ETag:         headerValue(response, "ETag"),
		LastModified: headerValue(response, "Last-Modified"),
	}, nil
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := [12]byte{}
	index := len(digits)
	for value > 0 {
		index--
		digits[index] = byte('0' + value%10)
		value /= 10
	}
	return string(digits[index:])
}

// decodeUTF8BOM is bytes.decode("utf-8-sig"): an optional BOM, then strict
// UTF-8.
func decodeUTF8BOM(data []byte) (string, bool) {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	if !utf8.Valid(data) {
		return "", false
	}
	return string(data), true
}
