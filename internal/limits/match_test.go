package limits

import "testing"

func TestMatchPattern(t *testing.T) {
	cases := []struct {
		pattern, name string
		want          bool
	}{
		{"gpt-5.5", "gpt-5.5", true},
		{"gpt-5.5", "GPT-5.5", true},
		{"gpt-5.5", "gpt-5.5-pro", false},
		{"gpt-5.5*", "gpt-5.5-pro", true},
		{"gpt-5*", "gpt-5.5-pro", true},
		{"gpt-5*", "agpt-5", false},
		{"*-mini", "gpt-4.1-mini", true},
		{"*-mini", "gpt-4.1", false},
		{"*", "anything", true},
		{"claude-opus-5-*", "claude-opus-5-5-20260101", true},
		{"claude-opus-5", "claude-opus-5-5", false},
		{"", "gpt-5.5", false},
		{"a*b*c", "axxbyyc", true},
		{"a*b*c", "axxc", false},
		// The trailing literal may also occur earlier in the name: the
		// pattern still has to anchor at the end.
		{"*3", "llama-3.3", true},
		{"*mini", "mini-mini", true},
		{"a*a", "aXaa", true},
		{"a*a", "aXab", false},
		{"x*", "", false},
		{"**", "anything", true},
	}
	for _, item := range cases {
		if got := matchPattern(item.pattern, item.name); got != item.want {
			t.Errorf("matchPattern(%q, %q) = %v, want %v", item.pattern, item.name, got, item.want)
		}
	}
}

func TestFindModelPrefersExactThenSpecificity(t *testing.T) {
	models := []Model{
		{ID: "gpt-5.5", Match: []string{"gpt-5.5*"}},
		{ID: "gpt-5.5-pro", Match: []string{"gpt-5.5-pro*"}},
		{ID: "mini", Kind: "transcription", Match: []string{"gpt*"}},
		{ID: "general", Match: []string{"gpt*"}},
	}
	cases := []struct {
		name, kind string
		want       string
		found      bool
	}{
		{"gpt-5.5", "chat", "gpt-5.5", true},
		{"gpt-5.5-pro", "chat", "gpt-5.5-pro", true},
		{"GPT-5.5-PRO-20260101", "chat", "gpt-5.5-pro", true},
		{"gpt-5.5-20260101", "chat", "gpt-5.5", true},
		{"gpt-audio", "transcription", "mini", true},
		{"gpt-audio", "chat", "general", true},
		{"claude-x", "chat", "", false},
	}
	for _, item := range cases {
		model, found := findModel(models, item.name, item.kind)
		if found != item.found {
			t.Fatalf("findModel(%q, %q) found = %v, want %v", item.name, item.kind, found, item.found)
		}
		if found && model.ID != item.want {
			t.Errorf("findModel(%q, %q) = %q, want %q", item.name, item.kind, model.ID, item.want)
		}
	}
}
