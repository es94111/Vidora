package transport_test

import (
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/transport"
)

const (
	policyCFOrigin = "https://app.example.com"
	policyCFHost   = "app.example.com"
	policyCFEdgeV4 = "173.245.48.10"
	policyCFEdgeV6 = "2606:4700::1111"
	policyCFStatic = "192.0.2.10"
	policyCFOther  = "198.51.100.5"
	policyCFClient = "198.51.100.7"
	policyCFJA4    = "t13d1516h2_8daaf6152771_b186095e22b6"
)

func policyCF(t *testing.T, trustClientIP bool, proxies ...string) transport.Policy {
	t.Helper()
	policy := transport.Policy{
		Origin:        policyCFOrigin,
		TrustClientIP: trustClientIP,
		Cloudflare:    transport.NewCloudflareRanges(),
	}
	for _, cidr := range proxies {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatalf("ParseCIDR(%q): %v", cidr, err)
		}
		policy.Proxies = append(policy.Proxies, *network)
	}
	return policy
}

func policyCFBase(extra ...[]string) [][]string {
	return append([][]string{{"Host", policyCFHost}, {"X-Forwarded-Proto", "https"}}, extra...)
}

func policyCFEnv(t *testing.T, values map[string]string) (transport.Policy, error) {
	t.Helper()
	withEnv(t, values)
	return transport.FromEnv()
}

func TestPolicyCloudflareClientIP(t *testing.T) {
	forwarding := policyCF(t, true)
	edgeOnly := policyCF(t, false)
	mixed := policyCF(t, true, "192.0.2.0/24")
	disabled := transport.Policy{Origin: policyCFOrigin, TrustClientIP: true}
	emptySet := transport.Policy{Origin: policyCFOrigin, TrustClientIP: true, Cloudflare: &transport.CloudflareRanges{}}
	noOrigin := transport.Policy{TrustClientIP: true, Cloudflare: transport.NewCloudflareRanges()}
	connecting := [][]string{{"CF-Connecting-IP", policyCFClient}}

	type testCase struct {
		name    string
		policy  transport.Policy
		peer    string
		pairs   [][]string
		want    string
		refused bool
	}
	cases := []testCase{
		{name: "connecting IP identifies the visitor", policy: forwarding, peer: policyCFEdgeV4, pairs: connecting, want: policyCFClient},
		{name: "IPv6 edge peer", policy: forwarding, peer: policyCFEdgeV6, pairs: connecting, want: policyCFClient},
		{name: "IPv4-mapped edge peer", policy: forwarding, peer: "::ffff:" + policyCFEdgeV4, pairs: connecting, want: policyCFClient},
		{
			name: "connecting IP wins over a forwarded chain", policy: forwarding, peer: policyCFEdgeV4, want: policyCFClient,
			pairs: [][]string{{"CF-Connecting-IP", policyCFClient}, {"X-Forwarded-For", "203.0.113.1, 198.51.100.7"}},
		},
		{
			name: "connecting IP wins over a single forwarded value", policy: forwarding, peer: policyCFEdgeV4, want: policyCFClient,
			pairs: [][]string{{"CF-Connecting-IP", policyCFClient}, {"X-Forwarded-For", "203.0.113.99"}},
		},
		{name: "IPv6 visitor", policy: forwarding, peer: policyCFEdgeV4, pairs: [][]string{{"CF-Connecting-IP", "2001:db8::7"}}, want: "2001:db8::7"},
		{
			name: "IPv4-mapped visitor is canonicalised", policy: forwarding, peer: policyCFEdgeV4, want: policyCFClient,
			pairs: [][]string{{"CF-Connecting-IP", "::ffff:" + policyCFClient}},
		},
		{name: "forwarded-for is used without a connecting IP", policy: forwarding, peer: policyCFEdgeV4, pairs: [][]string{{"X-Forwarded-For", policyCFClient}}, want: policyCFClient},
		{
			name: "forwarded chain without a connecting IP is refused", policy: forwarding, peer: policyCFEdgeV4, refused: true,
			pairs: [][]string{{"X-Forwarded-For", "203.0.113.1, 198.51.100.7"}},
		},
		{name: "no client header is refused", policy: forwarding, peer: policyCFEdgeV4, refused: true},
		{
			name: "duplicate connecting IP is refused", policy: forwarding, peer: policyCFEdgeV4, refused: true,
			pairs: [][]string{{"CF-Connecting-IP", policyCFClient}, {"CF-Connecting-IP", "203.0.113.9"}},
		},
		{
			name: "duplicate connecting IP is refused despite a valid forwarded-for", policy: forwarding, peer: policyCFEdgeV4, refused: true,
			pairs: [][]string{{"CF-Connecting-IP", policyCFClient}, {"CF-Connecting-IP", "203.0.113.9"}, {"X-Forwarded-For", policyCFClient}},
		},
		{name: "forwarding disabled returns the edge address", policy: edgeOnly, peer: policyCFEdgeV4, pairs: connecting, want: policyCFEdgeV4},
		{name: "untrusted peer is refused", policy: forwarding, peer: policyCFOther, pairs: connecting, refused: true},
		{name: "peer with a port is refused", policy: forwarding, peer: policyCFEdgeV4 + ":443", pairs: connecting, refused: true},
		{
			name: "static proxy ignores the connecting IP", policy: mixed, peer: policyCFStatic, want: "203.0.113.9",
			pairs: [][]string{{"CF-Connecting-IP", policyCFClient}, {"X-Forwarded-For", "203.0.113.9"}},
		},
		{name: "static proxy cannot rely on the connecting IP alone", policy: mixed, peer: policyCFStatic, pairs: connecting, refused: true},
		{name: "Cloudflare trust disabled", policy: disabled, peer: policyCFEdgeV4, pairs: connecting, refused: true},
		{name: "empty range set trusts nothing", policy: emptySet, peer: policyCFEdgeV4, pairs: connecting, refused: true},
		{name: "no public origin", policy: noOrigin, peer: policyCFEdgeV4, pairs: connecting, refused: true},
	}
	for _, bad := range []string{"not-an-ip", " " + policyCFClient, policyCFClient + " ", "fe80::1%eth0", ""} {
		cases = append(cases, testCase{
			name:    fmt.Sprintf("malformed connecting IP %q is refused despite a valid forwarded-for", bad),
			policy:  forwarding,
			peer:    policyCFEdgeV4,
			pairs:   [][]string{{"CF-Connecting-IP", bad}, {"X-Forwarded-For", "203.0.113.9"}},
			refused: true,
		})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.policy.ClientIP(headers(tc.pairs), tc.peer)
			if tc.refused {
				if err == nil {
					t.Fatalf("ClientIP = %q, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ClientIP: %v", err)
			}
			if got != tc.want {
				t.Fatalf("ClientIP = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPolicyCloudflareActivityIP(t *testing.T) {
	forwarding := policyCF(t, true)
	edgeOnly := policyCF(t, false)
	mixed := policyCF(t, false, "192.0.2.0/24")
	connecting := [][]string{{"CF-Connecting-IP", policyCFClient}}

	cases := []struct {
		name   string
		policy transport.Policy
		peer   string
		pairs  [][]string
		want   string
	}{
		{"visitor from the connecting IP", edgeOnly, policyCFEdgeV4, connecting, policyCFClient},
		{"visitor with client IP forwarding on", forwarding, policyCFEdgeV4, connecting, policyCFClient},
		{"visitor behind an IPv6 edge", edgeOnly, policyCFEdgeV6, connecting, policyCFClient},
		{"edge address without a connecting IP", edgeOnly, policyCFEdgeV4, nil, policyCFEdgeV4},
		{"IPv6 edge address without a connecting IP", edgeOnly, policyCFEdgeV6, nil, policyCFEdgeV6},
		{"edge address for a malformed connecting IP", edgeOnly, policyCFEdgeV4, [][]string{{"CF-Connecting-IP", "not-an-ip"}}, policyCFEdgeV4},
		{
			"edge address for a repeated connecting IP", edgeOnly, policyCFEdgeV4,
			[][]string{{"CF-Connecting-IP", policyCFClient}, {"CF-Connecting-IP", "203.0.113.9"}}, policyCFEdgeV4,
		},
		{
			"edge address for an unusable forwarded chain", edgeOnly, policyCFEdgeV4,
			[][]string{{"X-Forwarded-For", "203.0.113.1, 198.51.100.7"}}, policyCFEdgeV4,
		},
		{"untrusted peer keeps its own address", edgeOnly, policyCFOther, connecting, policyCFOther},
		{"static proxy uses forwarded-for", mixed, policyCFStatic, [][]string{{"X-Forwarded-For", policyCFClient}}, policyCFClient},
		{"static proxy ignores the connecting IP", mixed, policyCFStatic, connecting, policyCFStatic},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.policy.ActivityIP(headers(tc.pairs), tc.peer)
			if err != nil {
				t.Fatalf("ActivityIP: %v", err)
			}
			if got != tc.want {
				t.Fatalf("ActivityIP = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPolicyCloudflareRequestOrigin(t *testing.T) {
	edgeOnly := policyCF(t, false)
	forwarding := policyCF(t, true)
	mixed := policyCF(t, false, "192.0.2.0/24")
	disabled := transport.Policy{Origin: policyCFOrigin}
	connecting := []string{"CF-Connecting-IP", policyCFClient}

	cases := []struct {
		name    string
		policy  transport.Policy
		peer    string
		pairs   [][]string
		refused bool
	}{
		{name: "Cloudflare edge over IPv4", policy: edgeOnly, peer: policyCFEdgeV4, pairs: policyCFBase()},
		{name: "Cloudflare edge over IPv6", policy: edgeOnly, peer: policyCFEdgeV6, pairs: policyCFBase()},
		{name: "IPv4-mapped Cloudflare edge", policy: edgeOnly, peer: "::ffff:" + policyCFEdgeV4, pairs: policyCFBase()},
		{name: "connecting IP is not a forwarding header", policy: edgeOnly, peer: policyCFEdgeV4, pairs: policyCFBase(connecting)},
		{name: "forwarding with a connecting IP", policy: forwarding, peer: policyCFEdgeV4, pairs: policyCFBase(connecting)},
		{name: "forwarding with a single forwarded-for", policy: forwarding, peer: policyCFEdgeV4, pairs: policyCFBase([]string{"X-Forwarded-For", policyCFClient})},
		{name: "static proxy next to Cloudflare", policy: mixed, peer: policyCFStatic, pairs: policyCFBase()},
		{name: "Cloudflare next to a static proxy", policy: mixed, peer: policyCFEdgeV4, pairs: policyCFBase()},
		{name: "forwarding without any client header", policy: forwarding, peer: policyCFEdgeV4, pairs: policyCFBase(), refused: true},
		{name: "forwarding with a malformed connecting IP", policy: forwarding, peer: policyCFEdgeV4, pairs: policyCFBase([]string{"CF-Connecting-IP", "not-an-ip"}), refused: true},
		{name: "plain HTTP", policy: edgeOnly, peer: policyCFEdgeV4, pairs: [][]string{{"Host", policyCFHost}, {"X-Forwarded-Proto", "http"}}, refused: true},
		{name: "missing forwarded proto", policy: edgeOnly, peer: policyCFEdgeV4, pairs: [][]string{{"Host", policyCFHost}}, refused: true},
		{name: "untrusted peer", policy: edgeOnly, peer: policyCFOther, pairs: policyCFBase(), refused: true},
		{name: "wrong host", policy: edgeOnly, peer: policyCFEdgeV4, pairs: [][]string{{"Host", "other.example.com"}, {"X-Forwarded-Proto", "https"}}, refused: true},
		{name: "empty Forwarded header", policy: edgeOnly, peer: policyCFEdgeV4, pairs: policyCFBase([]string{"Forwarded", ""}), refused: true},
		{name: "multiple Forwarded headers", policy: edgeOnly, peer: policyCFEdgeV4, pairs: policyCFBase([]string{"Forwarded", ""}, []string{"Forwarded", "proto=https"}), refused: true},
		{name: "Forwarded header", policy: edgeOnly, peer: policyCFEdgeV4, pairs: policyCFBase([]string{"Forwarded", "for=198.51.100.7;proto=https"}), refused: true},
		{name: "conflicting forwarded host", policy: edgeOnly, peer: policyCFEdgeV4, pairs: policyCFBase([]string{"X-Forwarded-Host", "evil.example.net"}), refused: true},
		{name: "Cloudflare trust disabled", policy: disabled, peer: policyCFEdgeV4, pairs: policyCFBase(), refused: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.policy.RequestOrigin(headers(tc.pairs), tc.peer)
			if tc.refused {
				if err == nil {
					t.Fatalf("RequestOrigin = %q, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("RequestOrigin: %v", err)
			}
			if got != policyCFOrigin {
				t.Fatalf("RequestOrigin = %q, want %q", got, policyCFOrigin)
			}
		})
	}
}

func TestPolicyCloudflareTrustedJA4(t *testing.T) {
	edgeOnly := policyCF(t, false)
	mixed := policyCF(t, false, "192.0.2.0/24")
	disabled := transport.Policy{Origin: policyCFOrigin}
	noOrigin := transport.Policy{Cloudflare: transport.NewCloudflareRanges()}
	ja4 := func(values ...string) [][]string {
		pairs := make([][]string, 0, len(values))
		for _, value := range values {
			pairs = append(pairs, []string{"cf-ja4", value})
		}
		return pairs
	}
	longest := strings.Repeat("a", 64)

	cases := []struct {
		name   string
		policy transport.Policy
		peer   string
		pairs  [][]string
		want   string
	}{
		{"Cloudflare edge over IPv4", edgeOnly, policyCFEdgeV4, ja4(policyCFJA4), policyCFJA4},
		{"Cloudflare edge over IPv6", edgeOnly, policyCFEdgeV6, ja4(policyCFJA4), policyCFJA4},
		{"static proxy", mixed, policyCFStatic, ja4(policyCFJA4), policyCFJA4},
		{"longest accepted value", edgeOnly, policyCFEdgeV4, ja4(longest), longest},
		{"untrusted peer", edgeOnly, policyCFOther, ja4(policyCFJA4), ""},
		{"Cloudflare trust disabled", disabled, policyCFEdgeV4, ja4(policyCFJA4), ""},
		{"no public origin", noOrigin, policyCFEdgeV4, ja4(policyCFJA4), ""},
		{"missing header", edgeOnly, policyCFEdgeV4, nil, ""},
		{"duplicate header", edgeOnly, policyCFEdgeV4, ja4(policyCFJA4, "t13d1516h2_8daaf6152771_000000000000"), ""},
		{"empty value", edgeOnly, policyCFEdgeV4, ja4(""), ""},
		{"markup", edgeOnly, policyCFEdgeV4, ja4("<script>alert(1)</script>"), ""},
		{"whitespace", edgeOnly, policyCFEdgeV4, ja4("t13d1516h2 8daaf6152771"), ""},
		{"hyphen", edgeOnly, policyCFEdgeV4, ja4("t13d1516h2-8daaf6152771"), ""},
		{"one character too long", edgeOnly, policyCFEdgeV4, ja4(longest + "a"), ""},
		{"unparsable peer", edgeOnly, "not-an-ip", ja4(policyCFJA4), ""},
		{"peer with a port", edgeOnly, policyCFEdgeV4 + ":443", ja4(policyCFJA4), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.policy.TrustedJA4(headers(tc.pairs), tc.peer); got != tc.want {
				t.Fatalf("TrustedJA4 = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPolicyCloudflareFromEnvTrustsTheEdgeWithoutStaticProxies(t *testing.T) {
	policy, err := policyCFEnv(t, map[string]string{
		"VIDORA_PUBLIC_ORIGIN":        policyCFOrigin,
		"VIDORA_TRUST_CLOUDFLARE_IPS": "1",
	})
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if policy.Cloudflare == nil {
		t.Fatal("Cloudflare ranges were not enabled")
	}
	if !policy.Secure() || policy.Origin != policyCFOrigin {
		t.Fatalf("origin = %q, secure = %v", policy.Origin, policy.Secure())
	}
	if len(policy.Proxies) != 0 || policy.TrustClientIP {
		t.Fatalf("proxies = %v, trust client IP = %v; want none and false", policy.Proxies, policy.TrustClientIP)
	}
	if !policy.Cloudflare.Contains(net.ParseIP(policyCFEdgeV4)) || policy.Cloudflare.Contains(net.ParseIP(policyCFOther)) {
		t.Fatal("the embedded snapshot must trust Cloudflare's edge and nothing else")
	}
	if _, err := policy.RequestOrigin(headers(policyCFBase()), policyCFEdgeV4); err != nil {
		t.Fatalf("RequestOrigin via the Cloudflare edge: %v", err)
	}
}

func TestPolicyCloudflareFromEnvForwardsTheVisitorAddress(t *testing.T) {
	policy, err := policyCFEnv(t, map[string]string{
		"VIDORA_PUBLIC_ORIGIN":         policyCFOrigin,
		"VIDORA_TRUST_CLOUDFLARE_IPS":  "1",
		"VIDORA_TRUST_PROXY_CLIENT_IP": "1",
	})
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if !policy.TrustClientIP {
		t.Fatal("client IP forwarding was not enabled")
	}
	got, err := policy.ClientIP(headers([][]string{{"CF-Connecting-IP", policyCFClient}}), policyCFEdgeV4)
	if err != nil || got != policyCFClient {
		t.Fatalf("ClientIP = %q, %v; want %q", got, err, policyCFClient)
	}
}

func TestPolicyCloudflareFromEnvKeepsStaticProxies(t *testing.T) {
	policy, err := policyCFEnv(t, map[string]string{
		"VIDORA_PUBLIC_ORIGIN":        policyCFOrigin,
		"VIDORA_TRUSTED_PROXIES":      "192.0.2.0/24",
		"VIDORA_TRUST_CLOUDFLARE_IPS": "1",
	})
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if len(policy.Proxies) != 1 || policy.Cloudflare == nil {
		t.Fatalf("proxies = %v, cloudflare = %v; want one proxy and Cloudflare", policy.Proxies, policy.Cloudflare)
	}
	for _, peer := range []string{policyCFStatic, policyCFEdgeV4} {
		if _, err := policy.RequestOrigin(headers(policyCFBase()), peer); err != nil {
			t.Fatalf("RequestOrigin from %s: %v", peer, err)
		}
	}
	if _, err := policy.RequestOrigin(headers(policyCFBase()), policyCFOther); err == nil {
		t.Fatal("an address outside both trust sources was accepted")
	}
}

func TestPolicyCloudflareFromEnvIsOptIn(t *testing.T) {
	cases := map[string]map[string]string{
		"unset": nil,
		"zero":  {"VIDORA_TRUST_CLOUDFLARE_IPS": "0"},
		"blank": {"VIDORA_TRUST_CLOUDFLARE_IPS": ""},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			values := map[string]string{
				"VIDORA_PUBLIC_ORIGIN":   policyCFOrigin,
				"VIDORA_TRUSTED_PROXIES": "192.0.2.0/24",
			}
			for key, value := range extra {
				values[key] = value
			}
			policy, err := policyCFEnv(t, values)
			if err != nil {
				t.Fatalf("FromEnv: %v", err)
			}
			if policy.Cloudflare != nil {
				t.Fatal("Cloudflare ranges were enabled without opting in")
			}
			if _, err := policy.RequestOrigin(headers(policyCFBase()), policyCFStatic); err != nil {
				t.Fatalf("static proxy refused: %v", err)
			}
			if _, err := policy.RequestOrigin(headers(policyCFBase()), policyCFEdgeV4); err == nil {
				t.Fatal("a Cloudflare address was trusted without opting in")
			}
		})
	}
}

func TestPolicyCloudflareFromEnvRequiresAPublicOrigin(t *testing.T) {
	cases := map[string]map[string]string{
		"flag only": {"VIDORA_TRUST_CLOUDFLARE_IPS": "1"},
		"with static proxies": {
			"VIDORA_TRUST_CLOUDFLARE_IPS": "1",
			"VIDORA_TRUSTED_PROXIES":      "192.0.2.0/24",
		},
	}
	for name, values := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := policyCFEnv(t, values)
			if err == nil || !strings.Contains(err.Error(), "VIDORA_TRUST_CLOUDFLARE_IPS requires VIDORA_PUBLIC_ORIGIN") {
				t.Fatalf("FromEnv error = %v", err)
			}
		})
	}
}

func TestPolicyCloudflareFromEnvStillNeedsATrustSourceForAnOrigin(t *testing.T) {
	cases := map[string]map[string]string{
		"unset": {"VIDORA_PUBLIC_ORIGIN": policyCFOrigin},
		"zero":  {"VIDORA_PUBLIC_ORIGIN": policyCFOrigin, "VIDORA_TRUST_CLOUDFLARE_IPS": "0"},
		"blank": {"VIDORA_PUBLIC_ORIGIN": policyCFOrigin, "VIDORA_TRUST_CLOUDFLARE_IPS": ""},
	}
	for name, values := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := policyCFEnv(t, values)
			if err == nil || !strings.Contains(err.Error(), "configured together") {
				t.Fatalf("FromEnv error = %v", err)
			}
		})
	}
}

func TestPolicyCloudflareFromEnvRejectsAmbiguousValues(t *testing.T) {
	for _, value := range []string{"2", "true", "yes", " 1", "1 "} {
		t.Run(fmt.Sprintf("%q", value), func(t *testing.T) {
			_, err := policyCFEnv(t, map[string]string{
				"VIDORA_PUBLIC_ORIGIN":        policyCFOrigin,
				"VIDORA_TRUST_CLOUDFLARE_IPS": value,
			})
			if err == nil || !strings.Contains(err.Error(), "VIDORA_TRUST_CLOUDFLARE_IPS must be 0 or 1") {
				t.Fatalf("FromEnv error = %v", err)
			}
		})
	}
}

func TestPolicyCloudflareValidateConfigAcceptsCloudflareOnlyDeployments(t *testing.T) {
	withEnv(t, map[string]string{
		"VIDORA_PUBLIC_ORIGIN":        policyCFOrigin,
		"VIDORA_TRUST_CLOUDFLARE_IPS": "1",
		"VIDORA_GOOGLE_REDIRECT_URI":  policyCFOrigin + "/auth/callback",
	})
	policy, err := transport.ValidateConfig("0.0.0.0", true, false)
	if err != nil {
		t.Fatalf("ValidateConfig: %v", err)
	}
	if policy.Cloudflare == nil || !policy.Secure() {
		t.Fatalf("cloudflare = %v, secure = %v", policy.Cloudflare, policy.Secure())
	}
}
