package store

import "testing"

func TestURLImportReviewDefault(t *testing.T) {
	if got := urlImportParams("https://example.test/v", "", nil)["review_rounds"]; got != 2 {
		t.Fatal(got)
	}
	for _, n := range []int{0, 1, 2} {
		if got := urlImportParams("https://example.test/v", "", &n)["review_rounds"]; got != n {
			t.Fatal(got)
		}
	}
}
