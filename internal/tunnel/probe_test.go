package tunnel

import "testing"

// TestReadinessURL pins the probe-address normalization: wildcard binds
// become the matching loopback, specific binds pass through untouched.
func TestReadinessURL(t *testing.T) {
	cases := []struct{ addr, want string }{
		{"0.0.0.0:8080", "http://127.0.0.1:8080/readyz"},
		{"[::]:8080", "http://[::1]:8080/readyz"},
		{"127.0.0.1:9000", "http://127.0.0.1:9000/readyz"},
		{"[::1]:9000", "http://[::1]:9000/readyz"},
		{"192.168.1.5:8080", "http://192.168.1.5:8080/readyz"},
		{"localhost:8080", "http://localhost:8080/readyz"},
	}
	for _, tc := range cases {
		if got := ReadinessURL(tc.addr); got != tc.want {
			t.Errorf("ReadinessURL(%q) = %q, want %q", tc.addr, got, tc.want)
		}
	}
}
