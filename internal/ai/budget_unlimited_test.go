package ai_test

import (
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// An unbounded budget keeps every part whole; only an explicit cap trims.
func TestBudgetUnlimitedKeepsEverything(t *testing.T) {
	t.Setenv(ai.BudgetEnv, "")
	budget := ai.NewBudget(nil)
	if !budget.Unlimited || budget.Total != 0 || budget.ContextLimit != 0 {
		t.Fatalf("unlimited = %v total = %d limit = %d", budget.Unlimited, budget.Total, budget.ContextLimit)
	}
	transcript := strings.Repeat("字", 40000)
	budget.Add("question", "這部影片在說什麼？", true)
	budget.Add("transcript", transcript, false)
	budget.Add("web", "", false)
	kept := budget.Allocate()
	if kept["transcript"] != transcript {
		t.Fatalf("transcript kept %d runes", len([]rune(kept["transcript"])))
	}
	if len(budget.Dropped) != 0 || budget.Report() != "" {
		t.Fatalf("dropped = %+v report = %q", budget.Dropped, budget.Report())
	}
	if _, present := kept["web"]; present {
		t.Fatal("an empty optional part travels as absent")
	}
	want := ai.EstimateTokens(transcript) + ai.EstimateTokens("這部影片在說什麼？")
	if budget.UsedTokens() != want {
		t.Fatalf("used = %d, want %d", budget.UsedTokens(), want)
	}
}

// The environment caps the budget again; zero and junk read as unbounded.
func TestBudgetTokensReadsTheEnvironment(t *testing.T) {
	cases := []struct {
		env  string
		want int
	}{
		{"", 0}, {"0", 0}, {"not-a-number", 0},
		{"5000", 5000}, {"1234", ai.ReservedOutputTokens + 500},
	}
	for _, test := range cases {
		t.Setenv(ai.BudgetEnv, test.env)
		if got := ai.BudgetTokens(nil); got != test.want {
			t.Fatalf("env %q = %d, want %d", test.env, got, test.want)
		}
	}
	zero, fallback := 0, ai.FallbackBudgetTokens
	if got := ai.BudgetTokens(&zero); got != 0 {
		t.Fatalf("explicit zero = %d, want unbounded", got)
	}
	short := ai.NewBudget(&fallback)
	if short.Unlimited || short.Total != ai.FallbackBudgetTokens {
		t.Fatalf("fallback budget = %+v", short)
	}
}
