// Package transport is the canonical-origin transport policy: which request
// origins are acceptable, when forwarding headers may be believed, and how the
// peer address becomes a rate-limit key. It is a port of vidora/transport.py.
//
// The policy is deliberately strict. A misconfigured deployment must fail at
// startup rather than silently trusting a header an attacker controls.
package transport

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// LoopbackHosts may be used over plain HTTP for local development.
var LoopbackHosts = map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}

// ErrInvalidOrigin reports an origin that is not exactly scheme://host[:port].
var ErrInvalidOrigin = errors.New("origin must contain only scheme, host and optional port")

// Origin canonicalises a scheme://host[:port] string the way transport._origin
// does, including dropping the scheme's default port.
func Origin(value string) (string, error) {
	for _, char := range value {
		if char <= 0x20 || char == 0x7f || char == '\\' {
			return "", errors.New("invalid origin characters")
		}
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return "", ErrInvalidOrigin
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", ErrInvalidOrigin
	}
	if parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", ErrInvalidOrigin
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", ErrInvalidOrigin
	}
	port := parsed.Port()
	if port == "0" {
		return "", errors.New("invalid origin port")
	}
	hostname := strings.ToLower(parsed.Hostname())
	host := hostname
	if strings.Contains(hostname, ":") {
		host = "[" + hostname + "]"
	}
	if port != "" && port != defaultPort(parsed.Scheme) {
		host += ":" + port
	}
	return parsed.Scheme + "://" + host, nil
}

func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}

// Policy is the resolved transport configuration.
type Policy struct {
	Origin        string
	Proxies       []net.IPNet
	TrustClientIP bool
	Cloudflare    *CloudflareRanges
}

// Secure reports whether the deployment terminates TLS at the trusted proxy.
func (p Policy) Secure() bool { return strings.HasPrefix(p.Origin, "https://") }

// ClientIP resolves the rate-limit key. Forwarding is only consulted when the
// operator explicitly opted in; otherwise a spoofed header cannot move the key.
func (p Policy) ClientIP(headers http.Header, peer string) (string, error) {
	address, err := parsePeer(peer)
	if err != nil {
		return "", err
	}
	if p.TrustClientIP {
		address, err = p.forwardedIP(headers, address)
		if err != nil {
			return "", err
		}
	}
	return canonicalIP(address), nil
}

// ActivityIP resolves sign-in and device metadata, which is recorded whenever a
// trustworthy address is available. Older proxies need not forward a client IP
// unless strict mode is on, so a bad header is ignored instead of rejected.
func (p Policy) ActivityIP(headers http.Header, peer string) (string, error) {
	address, err := parsePeer(peer)
	if err != nil {
		return "", err
	}
	if forwarded, err := p.forwardedIP(headers, address); err == nil {
		address = forwarded
	}
	return canonicalIP(address), nil
}

func (p Policy) forwardedIP(headers http.Header, peer net.IP) (net.IP, error) {
	if !p.Secure() || !p.trustedPeer(peer) {
		return nil, errors.New("client IP forwarding requires a trusted HTTPS proxy")
	}
	values := headers.Values("X-Forwarded-For")
	if p.Cloudflare.Contains(peer) {
		// Cloudflare appends to a client-supplied X-Forwarded-For, so that
		// header can be a chain; CF-Connecting-IP is always the one visitor.
		if connecting := headers.Values("Cf-Connecting-Ip"); len(connecting) > 0 {
			values = connecting
		}
	}
	return singleHeaderIP(values)
}

func singleHeaderIP(values []string) (net.IP, error) {
	if len(values) != 1 || values[0] == "" || values[0] != strings.TrimSpace(values[0]) ||
		strings.Contains(values[0], "%") {
		return nil, errors.New("exactly one canonical client IP header is required")
	}
	address := net.ParseIP(values[0])
	if address == nil {
		return nil, errors.New("invalid client IP")
	}
	return address, nil
}

// RequestOrigin validates the request's transport and returns the origin it
// actually arrived on. Every failure is a rejection: the caller treats an error
// as "refuse to serve".
func (p Policy) RequestOrigin(headers http.Header, peer string) (string, error) {
	forwarded := false
	for _, name := range []string{
		"Forwarded", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Forwarded-For", "X-Real-IP",
	} {
		if len(headers.Values(name)) > 0 {
			forwarded = true
			break
		}
	}
	hosts := headers.Values("Host")
	if len(hosts) == 0 {
		// net/http promotes Host into the request struct rather than the header
		// map, so an absent header here is "no Host" and must be rejected.
		hosts = []string{""}
	}
	if len(hosts) != 1 || hosts[0] == "" {
		return "", errors.New("exactly one Host header is required")
	}
	host := hosts[0]
	if strings.ContainsAny(host, "/?#") {
		return "", errors.New("invalid Host authority")
	}
	if p.Origin != "" {
		address, err := parsePeer(peer)
		if err != nil {
			return "", err
		}
		if !p.trustedPeer(address) {
			return "", errors.New("requests must arrive through the trusted TLS proxy")
		}
		proto := headers.Values("X-Forwarded-Proto")
		if len(proto) != 1 || proto[0] != "https" {
			return "", errors.New("invalid proxy protocol or public host")
		}
		if len(headers.Values("Forwarded")) != 0 {
			return "", errors.New("invalid proxy protocol or public host")
		}
		forwardedHost := headers.Values("X-Forwarded-Host")
		if len(forwardedHost) > 1 || (len(forwardedHost) == 1 && forwardedHost[0] != host) {
			return "", errors.New("invalid proxy protocol or public host")
		}
		candidate, err := Origin("https://" + host)
		if err != nil || candidate != p.Origin {
			return "", errors.New("invalid proxy protocol or public host")
		}
		if _, err := p.ClientIP(headers, peer); err != nil {
			return "", err
		}
		return p.Origin, nil
	}
	if forwarded {
		return "", errors.New("forwarded headers from an untrusted peer are forbidden")
	}
	address, err := parsePeer(peer)
	if err != nil {
		return "", err
	}
	if !address.IsLoopback() {
		return "", errors.New("HTTP development access is limited to loopback")
	}
	origin, err := Origin("http://" + host)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(origin)
	if err != nil || !LoopbackHosts[parsed.Hostname()] {
		return "", errors.New("HTTP development Host must be localhost or a loopback literal")
	}
	return origin, nil
}

// SameOrigin implements the browser-mutation check: Fetch Metadata must not say
// "cross-site", and a supplied Origin must canonicalise to the served origin.
func SameOrigin(headers http.Header, origin string) bool {
	site := headers.Get("Sec-Fetch-Site")
	if site != "" && site != "same-origin" && site != "none" {
		return false
	}
	supplied := headers.Values("Origin")
	if len(supplied) == 0 {
		// Non-browser clients; browser mutations always send Origin or Fetch Metadata.
		return true
	}
	if len(supplied) != 1 {
		return false
	}
	candidate, err := Origin(supplied[0])
	if err != nil {
		return false
	}
	return candidate == origin
}

// FromEnv reads and validates VIDORA_PUBLIC_ORIGIN, VIDORA_TRUSTED_PROXIES,
// VIDORA_TRUST_CLOUDFLARE_IPS and VIDORA_TRUST_PROXY_CLIENT_IP.
func FromEnv() (Policy, error) {
	raw := strings.TrimSpace(os.Getenv("VIDORA_PUBLIC_ORIGIN"))
	rawProxies := strings.TrimSpace(os.Getenv("VIDORA_TRUSTED_PROXIES"))
	origin := ""
	if raw != "" {
		canonical, err := Origin(raw)
		if err != nil {
			return Policy{}, err
		}
		if !strings.HasPrefix(canonical, "https://") {
			return Policy{}, errors.New("VIDORA_PUBLIC_ORIGIN must use HTTPS; omit it for localhost HTTP")
		}
		origin = canonical
	}
	networks := []net.IPNet{}
	for _, value := range strings.Split(rawProxies, ",") {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			return Policy{}, fmt.Errorf("VIDORA_TRUSTED_PROXIES: %w", err)
		}
		if ones, _ := network.Mask.Size(); ones == 0 {
			return Policy{}, errors.New("trust specific proxy addresses, never all peers")
		}
		networks = append(networks, *network)
	}
	cloudflare, err := cloudflareFromEnv()
	if err != nil {
		return Policy{}, err
	}
	if cloudflare && origin == "" {
		return Policy{}, errors.New("VIDORA_TRUST_CLOUDFLARE_IPS requires VIDORA_PUBLIC_ORIGIN")
	}
	if (origin != "") != (len(networks) > 0 || cloudflare) {
		return Policy{}, errors.New("VIDORA_PUBLIC_ORIGIN and VIDORA_TRUSTED_PROXIES must be configured together")
	}
	// Python reads os.environ.get(..., "0"), so an unset key means "0" while a
	// present-but-blank key is rejected. LookupEnv keeps both behaviours.
	trust, present := os.LookupEnv("VIDORA_TRUST_PROXY_CLIENT_IP")
	if !present {
		trust = "0"
	}
	if trust != "0" && trust != "1" {
		return Policy{}, errors.New("VIDORA_TRUST_PROXY_CLIENT_IP must be 0 or 1")
	}
	if trust == "1" && origin == "" {
		return Policy{}, errors.New("client IP forwarding requires the trusted HTTPS proxy deployment configuration")
	}
	policy := Policy{Origin: origin, Proxies: networks, TrustClientIP: trust == "1"}
	if cloudflare {
		policy.Cloudflare = NewCloudflareRanges()
	}
	return policy, nil
}

// ValidateConfig rejects deployments whose bind address, OAuth callback and
// transport policy disagree.
func ValidateConfig(host string, authEnabled, turnstileEnabled bool) (Policy, error) {
	configured, err := FromEnv()
	if err != nil {
		return Policy{}, err
	}
	redirectURI := strings.TrimSpace(os.Getenv("VIDORA_GOOGLE_REDIRECT_URI"))
	if configured.Origin != "" {
		if err := configured.ValidatePublicOAuth(authEnabled, redirectURI); err != nil {
			return Policy{}, err
		}
		return configured, nil
	}
	if !LoopbackHosts[host] {
		return Policy{}, errors.New("non-loopback binds require the trusted HTTPS proxy deployment configuration")
	}
	callback, err := url.Parse(redirectURI)
	if err != nil {
		return Policy{}, errors.New("VIDORA_GOOGLE_REDIRECT_URI 格式不正確。")
	}
	if authEnabled && (callback.Scheme != "http" || !LoopbackHosts[callback.Hostname()]) {
		return Policy{}, errors.New("external or HTTPS callbacks require the trusted HTTPS proxy deployment configuration")
	}
	return configured, nil
}

// ValidatePublicOAuth requires Google sign-in and its canonical callback when a
// public origin is configured.
func (p Policy) ValidatePublicOAuth(authEnabled bool, redirectURI string) error {
	if p.Origin == "" {
		return nil
	}
	if !authEnabled {
		return errors.New("public deployment requires Google OAuth")
	}
	callback, err := url.Parse(redirectURI)
	if err != nil {
		return errors.New("VIDORA_GOOGLE_REDIRECT_URI 格式不正確。")
	}
	callbackOrigin, err := Origin(callback.Scheme + "://" + callback.Host)
	if err != nil || callbackOrigin != p.Origin || callback.User != nil ||
		callback.EscapedPath() != "/auth/callback" || strings.ContainsAny(redirectURI, "?#") {
		return errors.New("Google callback must be VIDORA_PUBLIC_ORIGIN/auth/callback")
	}
	return nil
}

func (p Policy) trustedPeer(peer net.IP) bool {
	for index := range p.Proxies {
		if p.Proxies[index].Contains(peer) {
			return true
		}
	}
	return p.Cloudflare.Contains(peer)
}

func parsePeer(peer string) (net.IP, error) {
	address := net.ParseIP(strings.TrimSpace(peer))
	if address == nil {
		return nil, fmt.Errorf("invalid peer address %q", peer)
	}
	return address, nil
}

// canonicalIP renders an IPv4-mapped IPv6 address as plain IPv4, so
// "::ffff:203.0.113.5" and "203.0.113.5" share one rate-limit bucket.
func canonicalIP(address net.IP) string {
	if ipv4 := address.To4(); ipv4 != nil {
		return ipv4.String()
	}
	return address.String()
}
