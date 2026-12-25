package apitoken

import (
	"strings"
	"testing"
	"time"
)

func TestMintKindAndHash(t *testing.T) {
	seen := map[string]bool{}
	for _, prefix := range []string{PrefixPersonal, PrefixAccess, PrefixRefresh} {
		token, err := Mint(prefix)
		if err != nil {
			t.Fatalf("mint: %v", err)
		}
		if seen[token] {
			t.Fatal("duplicate token")
		}
		seen[token] = true
		if kind, err := Kind(token); err != nil || kind != prefix {
			t.Fatalf("Kind(%q) = %q, %v", token, kind, err)
		}
		hash := Hash(token)
		if len(hash) != 64 || strings.Contains(hash, token) || hash != Hash(token) {
			t.Fatalf("hash = %q", hash)
		}
		if !HashesEqual(hash, Hash(token)) || HashesEqual(hash, Hash(token+"x")) {
			t.Fatal("HashesEqual")
		}
		if Hint(token) != token[len(token)-4:] {
			t.Fatal("hint")
		}
	}
	for _, bad := range []string{"", "vdr_pat_", "vdr_pat_short", "vdr_xx_" + strings.Repeat("a", 43),
		"vdr_pat_" + strings.Repeat("a", 42) + "!", "vdr_pat_" + strings.Repeat("a", 44)} {
		if _, err := Kind(bad); err == nil {
			t.Errorf("Kind(%q) accepted", bad)
		}
	}
}

func TestScopes(t *testing.T) {
	scopes, ok := ParseScopes("vidora.admin  vidora.read vidora.admin")
	if !ok || JoinScopes(scopes) != "vidora.read vidora.admin" {
		t.Fatalf("ParseScopes = %v, %v", scopes, ok)
	}
	if got, ok := ParseScopes("vidora.ai vidora.write vidora.read"); !ok || JoinScopes(got) != "vidora.read vidora.write vidora.ai" {
		t.Fatalf("paid and write scopes = %v, %v", got, ok)
	}
	if _, ok := ParseScopes("vidora.read openid"); ok {
		t.Fatal("unknown scope accepted")
	}
	if !HasScope("vidora.read vidora.admin", ScopeAdmin) || HasScope("vidora.reader", ScopeRead) {
		t.Fatal("HasScope")
	}
	if MaxLifetime([]string{ScopeRead}) != 365*24*time.Hour || MaxLifetime([]string{ScopeRead, ScopeAdmin}) != 30*24*time.Hour {
		t.Fatal("MaxLifetime")
	}
	if DefaultLifetime([]string{ScopeRead}) != 90*24*time.Hour || DefaultLifetime([]string{ScopeAdmin}) != 30*24*time.Hour {
		t.Fatal("DefaultLifetime")
	}
}

func TestFromAuthorization(t *testing.T) {
	cases := map[string]string{
		"Bearer abc":   "abc",
		"bearer  abc ": "abc",
		"Basic abc":    "",
		"Bearer":       "",
		"Bearer a b":   "",
		"Bearer\tabc":  "",
		"BearerX abc":  "",
		"":             "",
	}
	for header, want := range cases {
		if got := FromAuthorization(header); got != want {
			t.Errorf("FromAuthorization(%q) = %q, want %q", header, got, want)
		}
	}
}

func TestLimiterWindowAndCapacity(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := NewLimiter(3, time.Minute, 2, func() time.Time { return now })
	for i := 0; i < 3; i++ {
		if wait := limiter.Allow("a"); wait != 0 {
			t.Fatalf("request %d wait = %d", i, wait)
		}
	}
	if wait := limiter.Allow("a"); wait != 60 {
		t.Fatalf("over budget wait = %d", wait)
	}
	if limiter.Peek("a") == 0 || limiter.Peek("b") != 0 {
		t.Fatal("Peek")
	}
	now = now.Add(61 * time.Second)
	if wait := limiter.Allow("a"); wait != 0 {
		t.Fatalf("after window wait = %d", wait)
	}
	limiter.Allow("b")
	limiter.Allow("c")
	if len(limiter.buckets) > 2 {
		t.Fatalf("capacity exceeded: %d buckets", len(limiter.buckets))
	}
}

func TestLimiterKeepsThrottledKeyWhenFull(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := NewLimiter(2, time.Minute, 2, func() time.Time { return now })
	limiter.Allow("throttled")
	limiter.Allow("throttled")
	now = now.Add(time.Second)
	limiter.Allow("other")
	for i := 0; i < 5; i++ {
		now = now.Add(time.Second)
		limiter.Allow("new" + string(rune('a'+i)))
	}
	if limiter.Allow("throttled") == 0 {
		t.Fatal("a flood of new keys reset a throttled key's budget")
	}
}
