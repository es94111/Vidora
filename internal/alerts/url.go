package alerts

import (
	"net/netip"
	"net/url"
	"strings"
	"unicode/utf8"
)

// webhookURLMax is the longest webhook URL the settings form may store.
const webhookURLMax = 2048

// blockedV4 are the IPv4 ranges Python's ipaddress marks non-global.
var blockedV4 = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),   // shared address space
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // documentation
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // documentation
	netip.MustParsePrefix("203.0.113.0/24"),  // documentation
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved
}

// blockedV6 are the IPv6 ranges Python's ipaddress marks non-global or
// otherwise reserved; site-local fec0::/10 stays global there, so is omitted.
var blockedV6 = []netip.Prefix{
	netip.MustParsePrefix("64:ff9b::/96"),  // NAT64 well-known prefix
	netip.MustParsePrefix("100::/64"),      // discard-only
	netip.MustParsePrefix("2001::/23"),     // IETF protocol assignments
	netip.MustParsePrefix("2001:db8::/32"), // documentation
	netip.MustParsePrefix("2002::/16"),     // 6to4
	netip.MustParsePrefix("3fff::/20"),     // documentation
}

// IsGlobal reports whether an address is a public internet destination. It is
// the guard both the URL validator and the pinned dialer consult, so a webhook
// can never reach loopback, a private network or the metadata service.
func IsGlobal(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	if addr.Is4In6() {
		addr = addr.Unmap()
	}
	if addr.Is4() {
		switch {
		case addr.IsLoopback(), addr.IsPrivate(), addr.IsLinkLocalUnicast(),
			addr.IsMulticast(), addr.IsUnspecified():
			return false
		}
		for _, prefix := range blockedV4 {
			if prefix.Contains(addr) {
				return false
			}
		}
		return true
	}
	switch {
	case addr.IsLoopback(), addr.IsUnspecified(), addr.IsLinkLocalUnicast(),
		addr.IsMulticast(), addr.IsPrivate():
		return false
	}
	for _, prefix := range blockedV6 {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

// ValidateURL applies the webhook guard: HTTPS only, port 443 only, no
// userinfo, query or fragment, and a globally reachable IP literal. Names are
// resolved and re-checked at send time, which is where DNS rebinding fails.
func ValidateURL(value string) error {
	if _, _, err := parseWebhook(value); err != nil {
		return err
	}
	return nil
}

// parseWebhook returns the host and request path the pinned sender dials.
func parseWebhook(value string) (string, string, error) {
	if utf8.RuneCountInString(value) > webhookURLMax {
		return "", "", ErrWebhookURL
	}
	for _, character := range value {
		if character <= 32 || character == 127 {
			return "", "", ErrWebhookURL
		}
	}
	if strings.ContainsAny(value, "?#\\") {
		return "", "", ErrWebhookURL
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return "", "", ErrWebhookURL
	}
	if parsed.Scheme != "https" || parsed.Opaque != "" || parsed.User != nil {
		return "", "", ErrWebhookURL
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", "", ErrWebhookURL
	}
	host := parsed.Hostname()
	if host == "" {
		return "", "", ErrWebhookURL
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return "", "", ErrWebhookURL
	}
	lowered := strings.ToLower(host)
	if lowered == "localhost" || lowered == "metadata.google.internal" ||
		strings.HasSuffix(lowered, ".localhost") {
		return "", "", ErrWebhookURL
	}
	if address, err := netip.ParseAddr(host); err == nil && !IsGlobal(address) {
		return "", "", ErrWebhookURL
	}
	path := parsed.Path
	if path == "" {
		path = "/"
	}
	return host, path, nil
}
