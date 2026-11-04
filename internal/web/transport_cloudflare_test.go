package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/transport"
)

const (
	cloudflareTestJA4  = "t13d1516h2_8daaf6152771_b186095e22b6"
	cloudflareEdgePeer = "173.245.48.10:443"
)

type cloudflareProbe struct {
	JA4        string `json:"ja4"`
	SignalJA4  string `json:"signal_ja4"`
	LoginIP    string `json:"login_ip"`
	ActivityIP string `json:"activity_ip"`
}

func cloudflarePolicy() transport.Policy {
	return transport.Policy{
		Origin:        "https://app.example.com",
		TrustClientIP: true,
		Cloudflare:    transport.NewCloudflareRanges(),
	}
}

func cloudflareServer(t *testing.T, policy transport.Policy) *Server {
	t.Helper()
	server := policyServer(t, policy)
	server.mux.HandleFunc("GET /test-cf-info", func(w http.ResponseWriter, r *http.Request) {
		_, loginIP, activityIP, _ := RequestInfo(r)
		writeJSON(w, http.StatusOK, map[string]any{
			"ja4":         requestJA4(r),
			"signal_ja4":  server.deviceSignals(r).JA4,
			"login_ip":    loginIP,
			"activity_ip": activityIP,
		})
	})
	return server
}

func cloudflareEdgeHeaders() http.Header {
	header := http.Header{}
	header.Set("X-Forwarded-Proto", "https")
	header.Set("CF-Connecting-IP", "198.51.100.7")
	header.Set("Cf-Ja4", cloudflareTestJA4)
	return header
}

func cloudflareRequest(server *Server, peer string, header http.Header) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/test-cf-info", nil)
	request.Host = "app.example.com"
	request.RemoteAddr = peer
	for key, values := range header {
		for _, value := range values {
			request.Header.Add(key, value)
		}
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func decodeCloudflareProbe(t *testing.T, recorder *httptest.ResponseRecorder) cloudflareProbe {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var probe cloudflareProbe
	if err := json.Unmarshal(recorder.Body.Bytes(), &probe); err != nil {
		t.Fatalf("decode probe: %v", err)
	}
	return probe
}

func assertCloudflareRefused(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusForbidden, recorder.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode refusal: %v", err)
	}
	if payload["error"] != MessageInvalidTransport {
		t.Fatalf("error = %v, want %q", payload["error"], MessageInvalidTransport)
	}
}

func TestCloudflareEdgeForwardsJA4AndClientIP(t *testing.T) {
	cases := []struct {
		name     string
		peer     string
		clientIP string
	}{
		{"ipv4 edge", cloudflareEdgePeer, "198.51.100.7"},
		{"ipv6 edge", "[2606:4700::1]:443", "2001:db8::7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := cloudflareServer(t, cloudflarePolicy())
			header := cloudflareEdgeHeaders()
			header.Set("CF-Connecting-IP", tc.clientIP)

			recorder := cloudflareRequest(server, tc.peer, header)
			probe := decodeCloudflareProbe(t, recorder)

			if probe.JA4 != cloudflareTestJA4 || probe.SignalJA4 != cloudflareTestJA4 {
				t.Fatalf("ja4 = %q / signal %q, want %q", probe.JA4, probe.SignalJA4, cloudflareTestJA4)
			}
			if probe.LoginIP != tc.clientIP || probe.ActivityIP != tc.clientIP {
				t.Fatalf("login %q / activity %q, want %q", probe.LoginIP, probe.ActivityIP, tc.clientIP)
			}
			if recorder.Header().Get("Strict-Transport-Security") == "" {
				t.Fatal("trusted HTTPS transport must send Strict-Transport-Security")
			}
		})
	}
}

func TestCloudflareEdgeWithoutJA4HeaderStillServes(t *testing.T) {
	server := cloudflareServer(t, cloudflarePolicy())
	header := cloudflareEdgeHeaders()
	header.Del("Cf-Ja4")

	probe := decodeCloudflareProbe(t, cloudflareRequest(server, cloudflareEdgePeer, header))

	if probe.JA4 != "" || probe.SignalJA4 != "" {
		t.Fatalf("ja4 = %q / signal %q, want empty", probe.JA4, probe.SignalJA4)
	}
	if probe.LoginIP != "198.51.100.7" {
		t.Fatalf("login ip = %q, want 198.51.100.7", probe.LoginIP)
	}
}

func TestCloudflareEdgeIgnoresUnusableJA4(t *testing.T) {
	cases := map[string][]string{
		"markup":     {"<script>alert(1)</script>"},
		"whitespace": {"t13d1516h2 8daaf6152771"},
		"too long":   {strings.Repeat("a", 65)},
		"empty":      {""},
		"duplicated": {cloudflareTestJA4, cloudflareTestJA4},
	}
	for name, values := range cases {
		t.Run(name, func(t *testing.T) {
			server := cloudflareServer(t, cloudflarePolicy())
			header := cloudflareEdgeHeaders()
			header.Del("Cf-Ja4")
			for _, value := range values {
				header.Add("Cf-Ja4", value)
			}

			probe := decodeCloudflareProbe(t, cloudflareRequest(server, cloudflareEdgePeer, header))

			if probe.JA4 != "" || probe.SignalJA4 != "" {
				t.Fatalf("ja4 = %q / signal %q, want empty", probe.JA4, probe.SignalJA4)
			}
			if probe.LoginIP != "198.51.100.7" {
				t.Fatalf("login ip = %q, want 198.51.100.7", probe.LoginIP)
			}
		})
	}
}

func TestCloudflareHeadersFromUntrustedPeerAreRefused(t *testing.T) {
	server := cloudflareServer(t, cloudflarePolicy())

	assertCloudflareRefused(t, cloudflareRequest(server, "198.51.100.5:5555", cloudflareEdgeHeaders()))
}

func TestCloudflareEdgeIsRefusedUnlessPolicyTrustsIt(t *testing.T) {
	cases := map[string]*transport.CloudflareRanges{
		"not configured": nil,
		"empty list":     {},
	}
	for name, ranges := range cases {
		t.Run(name, func(t *testing.T) {
			policy := cloudflarePolicy()
			policy.Cloudflare = ranges
			server := cloudflareServer(t, policy)

			assertCloudflareRefused(t, cloudflareRequest(server, cloudflareEdgePeer, cloudflareEdgeHeaders()))
		})
	}
}

func TestCloudflareEdgeRefusesUnusableConnectingIP(t *testing.T) {
	cases := map[string][]string{
		"malformed":  {"not-an-ip"},
		"padded":     {" 198.51.100.7"},
		"list":       {"198.51.100.7, 203.0.113.9"},
		"empty":      {""},
		"duplicated": {"198.51.100.7", "203.0.113.9"},
	}
	for name, values := range cases {
		t.Run(name, func(t *testing.T) {
			server := cloudflareServer(t, cloudflarePolicy())
			header := cloudflareEdgeHeaders()
			header.Del("Cf-Connecting-Ip")
			for _, value := range values {
				header.Add("Cf-Connecting-Ip", value)
			}
			// A usable X-Forwarded-For must not rescue a broken CF-Connecting-IP.
			header.Set("X-Forwarded-For", "203.0.113.9")

			assertCloudflareRefused(t, cloudflareRequest(server, cloudflareEdgePeer, header))
		})
	}
}

func TestCloudflareEdgeFallsBackToForwardedForWhenConnectingIPIsAbsent(t *testing.T) {
	server := cloudflareServer(t, cloudflarePolicy())
	header := cloudflareEdgeHeaders()
	header.Del("Cf-Connecting-Ip")
	header.Set("X-Forwarded-For", "203.0.113.9")

	probe := decodeCloudflareProbe(t, cloudflareRequest(server, cloudflareEdgePeer, header))

	if probe.LoginIP != "203.0.113.9" || probe.ActivityIP != "203.0.113.9" {
		t.Fatalf("login %q / activity %q, want 203.0.113.9", probe.LoginIP, probe.ActivityIP)
	}
}

func TestCloudflareEdgeToleratesForwardedForChains(t *testing.T) {
	server := cloudflareServer(t, cloudflarePolicy())
	header := cloudflareEdgeHeaders()
	header.Set("X-Forwarded-For", "203.0.113.50, 198.51.100.7")

	probe := decodeCloudflareProbe(t, cloudflareRequest(server, cloudflareEdgePeer, header))

	if probe.LoginIP != "198.51.100.7" || probe.ActivityIP != "198.51.100.7" {
		t.Fatalf("login %q / activity %q, want 198.51.100.7", probe.LoginIP, probe.ActivityIP)
	}
}

func TestCloudflareEdgeLoginIPNeedsTrustClientIP(t *testing.T) {
	policy := cloudflarePolicy()
	policy.TrustClientIP = false
	server := cloudflareServer(t, policy)

	probe := decodeCloudflareProbe(t, cloudflareRequest(server, cloudflareEdgePeer, cloudflareEdgeHeaders()))

	if probe.LoginIP != "173.245.48.10" {
		t.Fatalf("login ip = %q, want the Cloudflare edge address", probe.LoginIP)
	}
	if probe.ActivityIP != "198.51.100.7" {
		t.Fatalf("activity ip = %q, want 198.51.100.7", probe.ActivityIP)
	}
	if probe.JA4 != cloudflareTestJA4 {
		t.Fatalf("ja4 = %q, want %q", probe.JA4, cloudflareTestJA4)
	}
}

func TestStaticProxyIgnoresConnectingIPButAcceptsJA4(t *testing.T) {
	policy := proxyPolicy(t)
	policy.Cloudflare = transport.NewCloudflareRanges()
	server := cloudflareServer(t, policy)
	header := cloudflareEdgeHeaders()
	header.Set("X-Forwarded-For", "203.0.113.9")

	probe := decodeCloudflareProbe(t, cloudflareRequest(server, "192.0.2.10:5555", header))

	if probe.LoginIP != "203.0.113.9" || probe.ActivityIP != "203.0.113.9" {
		t.Fatalf("login %q / activity %q, want the X-Forwarded-For address 203.0.113.9", probe.LoginIP, probe.ActivityIP)
	}
	if probe.JA4 != cloudflareTestJA4 || probe.SignalJA4 != cloudflareTestJA4 {
		t.Fatalf("ja4 = %q / signal %q, want %q", probe.JA4, probe.SignalJA4, cloudflareTestJA4)
	}
}
