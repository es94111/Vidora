// Package apitoken mints and checks the bearer credentials programmatic
// clients (AI tools, scripts, MCP connectors) use against /api/v1 and /mcp.
//
// Design rules (OWASP API Security Top 10, API2:2023 Broken Authentication):
//   - credentials are 256-bit random values with a recognisable prefix, so
//     secret scanners can find a leaked one;
//   - only the SHA-256 digest is stored, and the stored digest is compared in
//     constant time after the indexed lookup;
//   - every credential has an absolute expiry and can be revoked at once;
//   - scopes are explicit and least privilege: read access never implies
//     admin access, and admin access is only ever granted on request.
package apitoken

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Credential prefixes. They are public and only identify the credential type.
const (
	PrefixPersonal = "vdr_pat_"
	PrefixAccess   = "vdr_at_"
	PrefixRefresh  = "vdr_rt_"
)

// Scopes separate reading, no-cost changes, metered AI operations and the admin
// console. ScopeAdmin still requires the account's deployment role.
const (
	ScopeRead  = "vidora.read"
	ScopeWrite = "vidora.write"
	ScopeAI    = "vidora.ai"
	ScopeAdmin = "vidora.admin"
)

// AllScopes lists every scope in canonical order.
var AllScopes = []string{ScopeRead, ScopeWrite, ScopeAI, ScopeAdmin}

// Lifetimes chosen with the project owner (2026-12-15).
const (
	DefaultPersonalLifetime = 90 * 24 * time.Hour
	MaxPersonalLifetime     = 365 * 24 * time.Hour
	MaxAdminLifetime        = 30 * 24 * time.Hour
	AccessTokenLifetime     = time.Hour
	MaxPersonalTokens       = 10
	// RequestsPerMinute is the per-credential request budget.
	RequestsPerMinute = 60
)

// ErrMalformed reports a credential that is not shaped like one of ours.
var ErrMalformed = errors.New("malformed credential")

var secretPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// Mint returns a fresh credential with the given prefix.
func Mint(prefix string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// Hash is the stored digest of a credential.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// HashesEqual compares two digests in constant time.
func HashesEqual(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Hint is the short, non-secret tail shown in listings ("…a1B2").
func Hint(token string) string {
	if len(token) < 4 {
		return ""
	}
	return token[len(token)-4:]
}

// Kind classifies a presented credential by prefix and validates its shape
// before any database work happens.
func Kind(token string) (string, error) {
	for _, prefix := range []string{PrefixPersonal, PrefixAccess, PrefixRefresh} {
		if rest, ok := strings.CutPrefix(token, prefix); ok {
			if !secretPattern.MatchString(rest) {
				return "", ErrMalformed
			}
			return prefix, nil
		}
	}
	return "", ErrMalformed
}

// ParseScopes splits a space-delimited scope string (RFC 6749 §3.3), rejects
// unknown scopes and returns the canonical, de-duplicated list.
func ParseScopes(raw string) ([]string, bool) {
	seen := map[string]bool{}
	for _, field := range strings.Fields(raw) {
		if !slices.Contains(AllScopes, field) {
			return nil, false
		}
		seen[field] = true
	}
	scopes := []string{}
	for _, scope := range AllScopes {
		if seen[scope] {
			scopes = append(scopes, scope)
		}
	}
	return scopes, true
}

// JoinScopes renders scopes in canonical order.
func JoinScopes(scopes []string) string {
	canonical, _ := ParseScopes(strings.Join(scopes, " "))
	return strings.Join(canonical, " ")
}

// HasScope reports whether a stored scope string grants scope.
func HasScope(stored, scope string) bool {
	return slices.Contains(strings.Fields(stored), scope)
}

// MaxLifetime is the longest lifetime a credential with these scopes may have.
func MaxLifetime(scopes []string) time.Duration {
	if slices.Contains(scopes, ScopeAdmin) {
		return MaxAdminLifetime
	}
	return MaxPersonalLifetime
}

// DefaultLifetime is the lifetime used when the caller does not ask for one.
func DefaultLifetime(scopes []string) time.Duration {
	if slices.Contains(scopes, ScopeAdmin) {
		return MaxAdminLifetime
	}
	return DefaultPersonalLifetime
}

// FromAuthorization extracts a bearer credential from an Authorization header
// (RFC 6750 §2.1). The scheme is case-insensitive; anything else is "".
func FromAuthorization(header string) string {
	scheme, value, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value, " \t") {
		return ""
	}
	return value
}
