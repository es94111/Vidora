package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// TimeoutSeconds is the ceiling one provider request may take. A search that
// runs longer is treated as unreachable rather than left to hold Ask AI open.
const TimeoutSeconds = 12

// SearchError is a search that did not produce usable results. The message is
// shown to the viewer, so it says what to do next instead of naming internals.
type SearchError struct {
	Message string
	// Unavailable reports that no request was made because no key is
	// configured, which the viewer sees as a settings problem rather than a
	// transient failure.
	Unavailable bool
}

func (e *SearchError) Error() string { return e.Message }

func searchErrorf(format string, args ...any) *SearchError {
	return &SearchError{Message: fmt.Sprintf(format, args...)}
}

// Doer sends one HTTP request; tests substitute their own so no test reaches a
// provider.
type Doer interface {
	Do(request *http.Request) (*http.Response, error)
}

// Search runs one query, using the other provider only when backup is enabled.
func (s *Service) Search(ctx context.Context, query string, limit int) ([]map[string]any, error) {
	text := strings.TrimSpace(query)
	if text == "" {
		return nil, searchErrorf("搜尋關鍵字不可為空。")
	}
	if limit <= 0 {
		limit = 5
	}
	current := s.state(ctx)
	order := []string{current.provider}
	if current.fallback {
		order = append(order, otherProviders(current)...)
	}
	type usable struct {
		name   string
		secret string
	}
	candidates := make([]usable, 0, len(order))
	for _, name := range order {
		if secret := current.keys[name].secret; secret != "" {
			candidates = append(candidates, usable{name: name, secret: secret})
		}
	}
	if len(candidates) == 0 {
		return nil, &SearchError{Message: notice(current), Unavailable: true}
	}
	failures := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		definition := providerByID[candidate.name]
		var (
			results []map[string]any
			err     error
		)
		if candidate.name == "exa" {
			results, err = s.exaSearch(ctx, text, limit, candidate.secret, definition.Label)
		} else {
			results, err = s.serpkiteSearch(ctx, text, limit, candidate.secret, definition.Label)
		}
		if err == nil {
			for _, result := range results {
				if _, ok := result["provider"]; !ok {
					result["provider"] = candidate.name
				}
				if _, ok := result["retrieved_at"]; !ok {
					result["retrieved_at"] = s.now()
				}
			}
			return results, nil
		}
		failures = append(failures, err.Error())
	}
	if len(failures) == 1 {
		return nil, &SearchError{Message: failures[0]}
	}
	return nil, searchErrorf("主要搜尋與備援都無法使用：%s（備援：%s）", failures[0], failures[1])
}

// readJSON fetches one JSON document, turning every failure into a notice the
// viewer can act on.
func (s *Service) readJSON(ctx context.Context, method, target string, body []byte, headers map[string]string, label string) (map[string]any, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, searchErrorf("無法建立搜尋請求：%v", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "Vidora/1.0")
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	client := s.doer()
	response, err := client.Do(request)
	if err != nil {
		return nil, searchErrorf("無法連線至搜尋服務：%v", err)
	}
	defer func() { _ = response.Body.Close() }()
	payload, readErr := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if response.StatusCode >= 400 {
		return nil, searchErrorf("%s", providerFailure(label, response.StatusCode))
	}
	if readErr != nil {
		return nil, searchErrorf("搜尋服務逾時：%v", readErr)
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return nil, searchErrorf("搜尋服務回應無法解析：%v", err)
	}
	return decoded, nil
}

// providerFailure explains a rejected request by status, without quoting the
// provider's body.
func providerFailure(label string, status int) string {
	switch status {
	case 401, 403:
		return label + " API 金鑰無效或權限不足，請管理員在後台「網路搜尋」更新金鑰。"
	case 402:
		return label + " 帳戶額度不足，請儲值或改用其他搜尋供應商。"
	case 429:
		return label + " 的流量已用完，請稍後再試。"
	case 503:
		return label + " 暫時無法使用（HTTP 503），請稍後再試。"
	}
	return fmt.Sprintf("%s 回應 HTTP %d。", label, status)
}

func (s *Service) doer() Doer {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: TimeoutSeconds * time.Second}
}

func (s *Service) serpkiteSearch(ctx context.Context, query string, limit int, key, label string) ([]map[string]any, error) {
	amount := limit
	if amount > 10 {
		amount = 10
	}
	if amount < 1 {
		amount = 1
	}
	body, err := json.Marshal(map[string]any{"q": headRunes(query, 500), "num": amount})
	if err != nil {
		return nil, searchErrorf("無法編碼搜尋請求：%v", err)
	}
	payload, err := s.readJSON(ctx, http.MethodPost, "https://api.serpkite.com/v1/search", body,
		map[string]string{"Authorization": "Bearer " + key}, label)
	if err != nil {
		return nil, err
	}
	items, _ := payload["results"].([]any)
	results := make([]map[string]any, 0, len(items))
	for _, raw := range items {
		if len(results) >= limit {
			break
		}
		item, _ := raw.(map[string]any)
		url := safeURL(firstText(item, "link", "url"))
		if url == "" {
			continue
		}
		results = append(results, map[string]any{
			"source_id":    fmt.Sprintf("web-%d", len(results)+1),
			"title":        cleanOr(firstText(item, "title"), url, 300),
			"url":          url,
			"snippet":      clean(firstText(item, "snippet", "description"), 1200),
			"provider":     "serpkite",
			"retrieved_at": s.now(),
		})
	}
	return results, nil
}

func (s *Service) exaSearch(ctx context.Context, query string, limit int, key, label string) ([]map[string]any, error) {
	amount := limit
	if amount > 20 {
		amount = 20
	}
	if amount < 1 {
		amount = 1
	}
	body, err := json.Marshal(map[string]any{
		"query":      headRunes(query, 500),
		"type":       "auto",
		"numResults": amount,
		"contents":   map[string]any{"highlights": true},
	})
	if err != nil {
		return nil, searchErrorf("無法編碼搜尋請求：%v", err)
	}
	payload, err := s.readJSON(ctx, http.MethodPost, "https://api.exa.ai/search", body,
		map[string]string{"x-api-key": key}, label)
	if err != nil {
		return nil, err
	}
	items, _ := payload["results"].([]any)
	results := make([]map[string]any, 0, len(items))
	for _, raw := range items {
		if len(results) >= limit {
			break
		}
		item, _ := raw.(map[string]any)
		url := safeURL(textOf(item["url"]))
		if url == "" {
			continue
		}
		snippet := ""
		if highlights, ok := item["highlights"].([]any); ok {
			parts := make([]string, 0, len(highlights))
			for _, value := range highlights {
				if text := textOf(value); text != "" {
					parts = append(parts, text)
				}
			}
			snippet = strings.Join(parts, " ")
		} else {
			snippet = textOf(item["highlights"])
		}
		results = append(results, map[string]any{
			"source_id":    fmt.Sprintf("web-%d", len(results)+1),
			"title":        cleanOr(textOf(item["title"]), url, 300),
			"url":          url,
			"snippet":      clean(firstText(item, "summary", "text", "snippet"), 1200),
			"provider":     "exa",
			"retrieved_at": s.now(),
		})
		if snippetText := clean(snippet, 1200); snippetText != "" {
			results[len(results)-1]["snippet"] = snippetText
		}
	}
	return results, nil
}

// firstText is the first non-empty value among the names, matching Python's
// `item.get(a) or item.get(b)`.
func firstText(item map[string]any, names ...string) string {
	for _, name := range names {
		if text := textOf(item[name]); text != "" {
			return text
		}
	}
	return ""
}

func clean(value string, limit int) string {
	return headRunes(strings.TrimSpace(value), limit)
}

// cleanOr trims the value and falls back to the alternative when it is empty.
func cleanOr(value, fallback string, limit int) string {
	if trimmed := clean(value, limit); trimmed != "" {
		return trimmed
	}
	return clean(fallback, limit)
}

// safeURL keeps only an http(s) address, which is all the interface may show.
func safeURL(value string) string {
	text := clean(value, 2048)
	lower := strings.ToLower(text)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return text
	}
	return ""
}

func headRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
