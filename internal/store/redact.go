package store

import (
	"regexp"
	"strings"
)

// secretPatterns mirrors store.SECRET_PATTERNS. The share-link rule is applied
// separately because Python uses a lookahead and Go's RE2 has none.
var secretPatterns = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`(?i)\b(sk-[a-z0-9][a-z0-9._-]{6,})`), "[已隱藏金鑰]"},
	{regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`), "[已隱藏金鑰]"},
	{regexp.MustCompile(`(?i)\b(bearer)\s+[a-z0-9._~+/=-]{8,}`), `${1} [已隱藏]`},
	{regexp.MustCompile(`(?i)\b(authorization|x-api-key|api[-_]?key|access[-_]?token|refresh[-_]?token|` +
		`client[-_]?secret|password|passwd|secret|signature)\b(\s*[:=]\s*)([^\s,;&"']+)`), `${1}${2}[已隱藏]`},
	{regexp.MustCompile(`(?i)\b(set-cookie|cookie)\b\s*:\s*[^\n\r]+`), `${1}: [已隱藏]`},
	{regexp.MustCompile(`(?i)([?&](?:key|token|sig|signature|api_key|access_token|password|expires)=)[^&\s]+`), `${1}[已隱藏]`},
	{regexp.MustCompile(`(?i)\b(OPENAI_API_KEY|GOOGLE_CLIENT_SECRET|SERPKITE_API_KEY|EXA_API_KEY|` +
		`VIDORA_[A-Z_]*(?:KEY|SECRET|TOKEN))\b(\s*[:=]\s*)([^\s,;]+)`), `${1}${2}[已隱藏]`},
	{regexp.MustCompile(`(?i)(https?://)[^/\s:@]+:[^/\s@]+@`), `${1}[已隱藏]@`},
}

var shareToken = regexp.MustCompile(`(/s/)([A-Za-z0-9_-]{43})`)

// Redact strips credentials, cookies and signed query parameters from a log
// line. It never fails: over-redacting is always preferable to leaking.
func Redact(text string) string {
	value := replaceShareTokens(text)
	for _, rule := range secretPatterns {
		value = rule.pattern.ReplaceAllString(value, rule.replacement)
	}
	return value
}

// replaceShareTokens redacts a share token only when it is complete: Python
// requires the following character to be a separator or end of input, and RE2
// cannot express that lookahead, so the scan is done by hand.
func replaceShareTokens(value string) string {
	if !strings.Contains(value, "/s/") {
		return value
	}
	matches := shareToken.FindAllStringSubmatchIndex(value, -1)
	if len(matches) == 0 {
		return value
	}
	var builder strings.Builder
	last := 0
	for _, match := range matches {
		end := match[1]
		if end < len(value) && !isTokenBoundary(value[end]) {
			continue
		}
		builder.WriteString(value[last:match[0]])
		builder.WriteString(value[match[2]:match[3]])
		builder.WriteString("[已隱藏分享連結]")
		last = end
	}
	builder.WriteString(value[last:])
	return builder.String()
}

func isTokenBoundary(at byte) bool {
	switch at {
	case '/', '?', ' ', '\t', '\n', '\r', '\f', '\v', '"', '\'':
		return true
	}
	return false
}
