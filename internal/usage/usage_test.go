package usage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/admin"
)

// TestRequestHashKeepsTheClientIDStable proves a resend maps to the same
// fingerprint, which is what makes a duplicate charge detectable.
func TestRequestHashKeepsTheClientIDStable(t *testing.T) {
	for _, value := range []string{
		"abcdefgh",
		"A1b2C3d4",
		strings.Repeat("x", 128),
		"request_id-1234",
	} {
		sum := sha256.Sum256([]byte(value))
		got, err := RequestHash(value)
		if err != nil {
			t.Fatalf("%q: unexpected error %v", value, err)
		}
		if want := hex.EncodeToString(sum[:]); got != want {
			t.Fatalf("%q: wanted %q, got %q", value, want, got)
		}
		if again, _ := RequestHash(value); again != got {
			t.Fatalf("%q: fingerprint is not stable", value)
		}
	}
}

// TestRequestHashRejectsAnythingElse keeps a client from choosing its own
// quota key.
func TestRequestHashRejectsAnythingElse(t *testing.T) {
	cases := map[string]string{
		"empty":         "",
		"too short":     "abcdefg",
		"too long":      strings.Repeat("x", 129),
		"space":         "abcdefg h",
		"dot":           "abcdefg.h",
		"slash":         "abcdefg/h",
		"newline":       "abcdefgh\n",
		"unicode":       "請求識別碼一二三",
		"leading space": " abcdefgh",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := RequestHash(value)
			status, message := statusOf(err)
			if status != 400 || message != "請求識別碼格式不正確。" {
				t.Fatalf("wanted the format refusal, got %d %q", status, message)
			}
		})
	}
}

// TestNewContextAttributesTheRequest keeps the attribution the record needs.
func TestNewContextAttributesTheRequest(t *testing.T) {
	c, err := NewContext("owner@example.com", "ask", "video-1", "job-1", "share-1", "abcdefgh", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	if c.Owner != "owner@example.com" || c.Operation != "ask" || c.VideoID != "video-1" || c.JobID != "job-1" {
		t.Fatalf("wanted the attribution, got %+v", c)
	}
	if c.ShareID != "share-1" || c.Anonymous || c.RequestHash == "" {
		t.Fatalf("wanted a claimed share request, got %+v", c)
	}
	if c.ActivityRecorded {
		t.Fatalf("a new request has not recorded activity yet")
	}
}

// TestNewContextRejectsAnAnonymousRequestWithoutAShare checks the one shape that
// has no allowance to spend.
func TestNewContextRejectsAnAnonymousRequestWithoutAShare(t *testing.T) {
	_, err := NewContext("", "ask", "", "", "", "abcdefgh", true)
	status, message := statusOf(err)
	if status != 400 || message != "匿名 AI 請求必須指定分享連結。" {
		t.Fatalf("wanted the share refusal, got %d %q", status, message)
	}
}

// TestNewContextIgnoresTheRequestIDWithoutAShare keeps a background job from
// having to invent a question id.
func TestNewContextIgnoresTheRequestIDWithoutAShare(t *testing.T) {
	c, err := NewContext("owner@example.com", "ask", "", "", "", "not a valid id", false)
	if err != nil {
		t.Fatalf("unexpected error %v", err)
	}
	if c.RequestHash != "" {
		t.Fatalf("wanted no fingerprint, got %q", c.RequestHash)
	}
}

// TestNewContextBoundsTheOperation keeps a long label from widening the row.
func TestNewContextBoundsTheOperation(t *testing.T) {
	c, err := NewContext("owner@example.com", strings.Repeat("長", 250), "", "", "", "", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	if runes := []rune(c.Operation); len(runes) != 200 {
		t.Fatalf("wanted 200 characters, got %d", len(runes))
	}
	if !strings.HasPrefix(c.Operation, "長") {
		t.Fatalf("wanted the label kept from the start, got %q", c.Operation)
	}
}

// TestLastUsageFillsTheMissingTotal keeps the shared shape complete without
// inventing counts the provider never reported.
func TestLastUsageFillsTheMissingTotal(t *testing.T) {
	c, err := NewContext("owner@example.com", "ask", "", "", "", "", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	c.lastUsage = map[string]int64{"input_tokens": 10, "output_tokens": 5}
	if got := c.LastUsage(); got["total_tokens"] != 15 {
		t.Fatalf("wanted the total filled, got %v", got)
	}
	c.lastUsage = map[string]int64{"input_tokens": 10, "output_tokens": 5, "total_tokens": 99}
	if got := c.LastUsage(); got["total_tokens"] != 99 {
		t.Fatalf("wanted the reported total kept, got %v", got)
	}
	c.lastUsage = map[string]int64{"output_tokens": 5}
	if got := c.LastUsage(); len(got) != 1 {
		t.Fatalf("wanted no invented total, got %v", got)
	}
	c.lastUsage = nil
	if got := c.LastUsage(); len(got) != 0 {
		t.Fatalf("wanted an empty usage, got %v", got)
	}
}

// TestLastUsageIsACopy keeps a caller from editing the record.
func TestLastUsageIsACopy(t *testing.T) {
	c, err := NewContext("owner@example.com", "ask", "", "", "", "", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	c.lastUsage = map[string]int64{"input_tokens": 1, "output_tokens": 2}
	c.LastUsage()["input_tokens"] = 100
	if c.lastUsage["input_tokens"] != 1 {
		t.Fatalf("wanted the record unchanged, got %v", c.lastUsage)
	}
	c.ClearLast()
	if len(c.LastUsage()) != 0 || len(c.LastMetadata()) != 0 {
		t.Fatalf("wanted the previous request dropped")
	}
}

// TestCaptureReadsEveryProviderSpelling covers the names the three provider
// families use for the same counters.
func TestCaptureReadsEveryProviderSpelling(t *testing.T) {
	cases := []struct {
		name     string
		response map[string]any
		want     map[string]int64
	}{
		{
			name: "openai",
			response: map[string]any{"usage": map[string]any{
				"prompt_tokens":               10,
				"completion_tokens":           20,
				"total_tokens":                30,
				"cached_tokens":               4,
				"cache_creation_input_tokens": 3,
				"reasoning_tokens":            2,
			}},
			want: map[string]int64{
				"input_tokens": 10, "output_tokens": 20, "total_tokens": 30,
				"cached_read_tokens": 4, "cache_write_tokens": 3, "reasoning_tokens": 2,
			},
		},
		{
			name: "gemini",
			response: map[string]any{"usageMetadata": map[string]any{
				"promptTokenCount":        7,
				"candidatesTokenCount":    8,
				"totalTokenCount":         15,
				"cachedContentTokenCount": 1,
				"thoughts_token_count":    6,
			}},
			want: map[string]int64{
				"input_tokens": 7, "output_tokens": 8, "total_tokens": 15,
				"cached_read_tokens": 1, "reasoning_tokens": 6,
			},
		},
		{
			name: "anthropic",
			response: map[string]any{"usage_metadata": map[string]any{
				"input_tokens":                11,
				"output_tokens":               12,
				"cache_read_input_tokens":     5,
				"cache_creation_input_tokens": 6,
			}},
			want: map[string]int64{
				"input_tokens": 11, "output_tokens": 12,
				"cached_read_tokens": 5, "cache_write_tokens": 6,
			},
		},
		{
			name: "alias after canonical",
			response: map[string]any{"usage": map[string]any{
				"total_input_tokens":   13,
				"total_output_tokens":  14,
				"cache_write_tokens":   2,
				"thoughts_token_count": 1,
			}},
			want: map[string]int64{
				"input_tokens": 13, "output_tokens": 14,
				"cache_write_tokens": 2, "reasoning_tokens": 1,
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			tracker := &Tracker{}
			tracker.Capture(testCase.response)
			if fmt.Sprint(tracker.details()) != fmt.Sprint(testCase.want) {
				t.Fatalf("wanted %v, got %v", testCase.want, tracker.details())
			}
			input, output := tracker.tokens()
			if input == nil || *input != testCase.want["input_tokens"] {
				t.Fatalf("wanted the input count, got %v", input)
			}
			if output == nil || *output != testCase.want["output_tokens"] {
				t.Fatalf("wanted the output count, got %v", output)
			}
		})
	}
}

// TestCaptureIgnoresNonCounts keeps a provider's prose or a negative number out
// of the spend figures.
func TestCaptureIgnoresNonCounts(t *testing.T) {
	tracker := &Tracker{}
	tracker.Capture(map[string]any{"usage": map[string]any{
		"prompt_tokens":     "lots",
		"completion_tokens": -5,
		"total_tokens":      true,
	}})
	if input, output := tracker.tokens(); input != nil || output != nil {
		t.Fatalf("wanted no counts, got %v/%v", input, output)
	}
	if details := tracker.details(); len(details) != 0 {
		t.Fatalf("wanted no details, got %v", details)
	}
}

// TestCaptureKeepsAReportedZero keeps an empty answer distinguishable from an
// unreported one.
func TestCaptureKeepsAReportedZero(t *testing.T) {
	tracker := &Tracker{}
	tracker.Capture(map[string]any{"usage": map[string]any{"prompt_tokens": 0, "completion_tokens": 0}})
	input, output := tracker.tokens()
	if input == nil || *input != 0 || output == nil || *output != 0 {
		t.Fatalf("wanted reported zeros, got %v/%v", input, output)
	}
}

// TestCaptureLeavesAnUnmeasuredResponseAlone is the rule that keeps a
// normalised answer from erasing counts an earlier step already reported.
func TestCaptureLeavesAnUnmeasuredResponseAlone(t *testing.T) {
	tracker := &Tracker{}
	tracker.Capture(map[string]any{"usage": map[string]any{"prompt_tokens": 5, "completion_tokens": 6}})
	for _, response := range []any{
		"not a map",
		map[string]any{"text": "answer"},
		map[string]any{"usage": map[string]any{}},
		map[string]any{"usage": nil},
		map[string]any{"usage": "nope"},
		nil,
	} {
		tracker.Capture(response)
	}
	input, output := tracker.tokens()
	if input == nil || *input != 5 || output == nil || *output != 6 {
		t.Fatalf("wanted the earlier counts kept, got %v/%v", input, output)
	}
}

// TestCapturePrefersTheFirstPresentSpelling keeps a provider that reports both
// an alias and the canonical name from being counted twice.
func TestCapturePrefersTheFirstPresentSpelling(t *testing.T) {
	tracker := &Tracker{}
	tracker.Capture(map[string]any{"usage": map[string]any{
		"prompt_tokens":      10,
		"input_tokens":       99,
		"total_input_tokens": 999,
	}})
	if input, _ := tracker.tokens(); input == nil || *input != 10 {
		t.Fatalf("wanted the first spelling, got %v", input)
	}
}

// TestCaptureReadsOnlyTheFirstUsageBlock keeps a response that carries two
// usage shapes from mixing them.
func TestCaptureReadsOnlyTheFirstUsageBlock(t *testing.T) {
	tracker := &Tracker{}
	tracker.Capture(map[string]any{
		"usage":         map[string]any{"prompt_tokens": 3},
		"usageMetadata": map[string]any{"promptTokenCount": 99},
	})
	if input, _ := tracker.tokens(); input == nil || *input != 3 {
		t.Fatalf("wanted the first block, got %v", input)
	}
}

func TestCaptureSkipsAnEmptyBlock(t *testing.T) {
	tracker := &Tracker{}
	tracker.Capture(map[string]any{
		"usage":          map[string]any{},
		"usage_metadata": map[string]any{"input_tokens": 7, "output_tokens": 2},
	})
	input, output := tracker.tokens()
	if input == nil || *input != 7 || output == nil || *output != 2 {
		t.Fatalf("wanted the second block, got %v/%v", input, output)
	}
}

func TestCaptureStopsAtATruthyNonObject(t *testing.T) {
	tracker := &Tracker{}
	tracker.Capture(map[string]any{
		"usage":         5,
		"usageMetadata": map[string]any{"promptTokenCount": 99},
	})
	if input, output := tracker.tokens(); input != nil || output != nil {
		t.Fatalf("wanted no counts, got %v/%v", input, output)
	}
	if details := tracker.details(); details != nil {
		t.Fatalf("wanted no details, got %v", details)
	}
}

// TestSafeErrorNamesTheFailureWithoutQuoting keeps provider text, which carries
// user content, out of the record.
func TestSafeErrorNamesTheFailureWithoutQuoting(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "http status",
			err:  &httpFailure{status: 429},
			want: "AI 供應商回應 HTTP 429；未保存供應商回應內容。",
		},
		{
			name: "http status behind a wrapper",
			err:  &wrappedFailure{cause: &httpFailure{status: 503}},
			want: "AI 供應商回應 HTTP 503；未保存供應商回應內容。",
		},
		{
			name: "admin message",
			err:  admin.New(400, "輸入內容不正確。"),
			want: "輸入內容不正確。",
		},
		{
			name: "type name only",
			err:  errors.New("secret prompt"),
			want: "AI 請求失敗（errorString）；未保存請求或回應內容。",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := SafeError(testCase.err); got != testCase.want {
				t.Fatalf("wanted %q, got %q", testCase.want, got)
			}
		})
	}
}

// TestSafeErrorIgnoresAStatuslessFailure keeps a zero status from claiming an
// HTTP response that never arrived.
func TestSafeErrorIgnoresAStatuslessFailure(t *testing.T) {
	got := SafeError(&httpFailure{status: 0})
	if got != "AI 請求失敗（httpFailure）；未保存請求或回應內容。" {
		t.Fatalf("wanted the generic description, got %q", got)
	}
}

// TestProviderNamesFallBack keeps an unconfigured service labelled the way the
// record and the panel agree on.
func TestProviderNamesFallBack(t *testing.T) {
	service := "svc-1"
	name := "設定值"
	empty := ""
	if got := (Provider{}).ServiceIDFor("chat"); got != "env-chat" {
		t.Fatalf("wanted the generated id, got %q", got)
	}
	if got := (Provider{}).ServiceNameFor("chat"); got != "環境預設 / chat" {
		t.Fatalf("wanted the generated name, got %q", got)
	}
	if got := (Provider{ServiceID: &service}).DisplayName("chat"); got != "svc-1" {
		t.Fatalf("wanted the id as the display name, got %q", got)
	}
	if got := (Provider{ServiceID: &service, ServiceName: &name}).DisplayName("chat"); got != "設定值" {
		t.Fatalf("wanted the configured name, got %q", got)
	}
	if got := (Provider{ServiceID: &service, ServiceName: &empty}).DisplayName("chat"); got != "svc-1" {
		t.Fatalf("wanted the empty name skipped, got %q", got)
	}
	if got := (Provider{}).DisplayName("chat"); got != "env-chat" {
		t.Fatalf("wanted the generated display name, got %q", got)
	}
}
