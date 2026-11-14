package ai

import (
	"math/rand"
	"testing"
	"time"
)

func TestJitteredDelayBounds(t *testing.T) {
	original := jitterSource
	defer func() { jitterSource = original }()

	jitterSource = rand.Float64
	for i := 0; i < 200; i++ {
		got := jitteredDelay(10)
		if got < 5*time.Second || got >= 10*time.Second {
			t.Fatalf("jitteredDelay(10) = %v, want [5s, 10s)", got)
		}
	}

	cases := []struct {
		name string
		f    float64
		want time.Duration
	}{
		{"low end", 0, 5 * time.Second},
		{"mid", 0.5, 7500 * time.Millisecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jitterSource = func() float64 { return tc.f }
			if got := jitteredDelay(10); got != tc.want {
				t.Fatalf("jitteredDelay(10) = %v, want %v", got, tc.want)
			}
		})
	}
	// The high end is exclusive, so assert the bound rather than a float-exact value.
	jitterSource = func() float64 { return 0.999999 }
	if got := jitteredDelay(10); got >= 10*time.Second || got < 9999*time.Millisecond {
		t.Fatalf("jitteredDelay(10) = %v, want [9999ms, 10s)", got)
	}

	if got := jitteredDelay(0); got != 0 {
		t.Fatalf("jitteredDelay(0) = %v, want 0", got)
	}
	if got := jitteredDelay(-3); got != 0 {
		t.Fatalf("jitteredDelay(-3) = %v, want 0", got)
	}
}
