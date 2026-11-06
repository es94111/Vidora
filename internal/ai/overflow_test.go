package ai_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// refusedDoer answers every request with one fixed refusal, so no test reaches
// a provider.
type refusedDoer struct {
	status int
	body   string
}

func (d refusedDoer) Do(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: d.status,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(d.body)),
	}, nil
}

// The overflow marker travels with a refusal so a caller may retry shorter;
// the provider's body, which may echo user content, never does.
func TestOpenMarksContextOverflowWithoutKeepingTheBody(t *testing.T) {
	request, err := http.NewRequest(http.MethodPost, "https://ai.example.test/v1/chat/completions", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	cases := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"openai context code", 400,
			`{"error":{"code":"context_length_exceeded","message":"This model's maximum context length is 8192 tokens"}}`, true},
		{"gemini token count", 400,
			`{"error":{"message":"The input token count exceeds the maximum number of tokens allowed"}}`, true},
		{"payload too large", 413, `{"error":{"message":"too large"}}`, true},
		{"plain bad request", 400, `{"error":{"message":"invalid model"}}`, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := ai.Open(refusedDoer{status: test.status, body: test.body}, request, 0, false)
			if err == nil {
				t.Fatal("expected a failure")
			}
			if got := ai.IsContextOverflow(err); got != test.want {
				t.Fatalf("IsContextOverflow = %v, want %v (%v)", got, test.want, err)
			}
			if strings.Contains(err.Error(), "maximum context length") {
				t.Fatalf("the refusal repeats the provider body: %v", err)
			}
		})
	}
}

// Wrapped flags and marker text both classify; unrelated failures never do.
func TestIsContextOverflowReadsFlagsAndMarkers(t *testing.T) {
	wrapped := fmt.Errorf("outer: %w", &ai.PlainError{Message: "AI 服務回應 400", Overflow: true})
	if !ai.IsContextOverflow(wrapped) {
		t.Fatal("a wrapped overflow flag must be found")
	}
	if !ai.IsContextOverflow(errors.New("This model's maximum context length is 128000 tokens")) {
		t.Fatal("marker text must be recognised")
	}
	if ai.IsContextOverflow(nil) || ai.IsContextOverflow(errors.New("配額已用盡")) {
		t.Fatal("unrelated failures are not overflow")
	}
}
