package web

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/es94111/vidora/internal/jobs"
)

func TestNewJobReviewDefault(t *testing.T) {
	for _, rounds := range []string{"", "0", "1", "2"} {
		opts := map[string]any{}
		body := map[string]any{}
		if rounds != "" {
			body["review_rounds"] = json.Number(rounds)
		}
		want := 2
		if rounds != "" {
			want = int(rounds[0] - '0')
		}
		if err := pinBodyReviewRounds(opts, body); err != nil || opts["review_rounds"] != want {
			t.Errorf("%q: %v %v", rounds, opts, err)
		}
	}
}

func TestLegacyJobAndUploadReviewSettings(t *testing.T) {
	for _, n := range []int{0, 1, 2} {
		if got := reviewRounds(&jobs.Context{Params: map[string]any{"review_rounds": n}}); got != n {
			t.Fatal(got)
		}
	}
	if got := reviewRounds(&jobs.Context{Params: map[string]any{}}); got != 0 {
		t.Fatalf("legacy retry gained %d rounds", got)
	}
	s := &Server{}
	for query, want := range map[string]int{"": 2, "&review_rounds=0": 0, "&review_rounds=1": 1, "&review_rounds=2": 2} {
		req := httptest.NewRequest("POST", "/complete?auto_process=1"+query, nil)
		opts, ok := s.readProcessingOptions(httptest.NewRecorder(), req)
		if !ok || opts.jobParams["review_rounds"] != want {
			t.Fatal(query, opts)
		}
	}
}
