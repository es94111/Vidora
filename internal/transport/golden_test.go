package transport_test

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/transport"
)

// The fixture was captured from vidora/transport.py during the port and is frozen
// from v1.46.0 on, when that module was removed. Replaying it here is the whole
// point: every case, including the rejected ones, must keep the answer the
// reference policy gave.
type fixture struct {
	Origin []struct {
		Input  string `json:"input"`
		OK     bool   `json:"ok"`
		Origin string `json:"origin"`
	} `json:"origin"`
	RequestOrigin []struct {
		Origin  string      `json:"origin"`
		Proxies string      `json:"proxies"`
		Cases   []headerSet `json:"cases"`
		Results []struct {
			OK     bool   `json:"ok"`
			Origin string `json:"origin"`
		} `json:"results"`
	} `json:"request_origin"`
	Policy []struct {
		Env     map[string]string `json:"env"`
		OK      bool              `json:"ok"`
		Origin  string            `json:"origin"`
		Proxies []string          `json:"proxies"`
		Trust   bool              `json:"trust_client_ip"`
	} `json:"policy"`
	SameOrigin []struct {
		Headers [][]string `json:"headers"`
		Origin  string     `json:"origin"`
		Allowed bool       `json:"allowed"`
	} `json:"same_origin"`
	ClientIP []clientCase `json:"client_ip"`
	Activity []clientCase `json:"activity_ip"`
	Validate []struct {
		Env  map[string]string `json:"env"`
		Host string            `json:"host"`
		Auth bool              `json:"auth"`
		OK   bool              `json:"ok"`
	} `json:"validate"`
}

type headerSet struct {
	Peer    string     `json:"peer"`
	Headers [][]string `json:"headers"`
}

type clientCase struct {
	Origin  string     `json:"origin"`
	Proxies string     `json:"proxies"`
	Trust   bool       `json:"trust"`
	Peer    string     `json:"peer"`
	Headers [][]string `json:"headers"`
	OK      bool       `json:"ok"`
	Value   string     `json:"value"`
}

func load(t *testing.T) fixture {
	t.Helper()
	path := filepath.Join("testdata", "transport.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (the fixture is a frozen golden; restore it from version control)", path, err)
	}
	var parsed fixture
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return parsed
}

func headers(pairs [][]string) http.Header {
	result := http.Header{}
	for _, pair := range pairs {
		if len(pair) == 2 {
			result.Add(pair[0], pair[1])
		}
	}
	return result
}

// policyFor mirrors the exporter: an empty origin means "no public origin".
func policyFor(t *testing.T, origin, proxies string, trust bool) transport.Policy {
	t.Helper()
	policy := transport.Policy{TrustClientIP: trust}
	if origin != "" {
		canonical, err := transport.Origin(origin)
		if err != nil {
			t.Fatalf("Origin(%q): %v", origin, err)
		}
		policy.Origin = canonical
	}
	if proxies != "" {
		policy.Proxies = mustNetworks(t, proxies)
	}
	return policy
}

func mustNetworks(t *testing.T, proxies string) []net.IPNet {
	t.Helper()
	networks := []net.IPNet{}
	for _, value := range strings.Split(proxies, ",") {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			t.Fatalf("ParseCIDR(%q): %v", value, err)
		}
		networks = append(networks, *network)
	}
	return networks
}

func TestOriginMatchesPython(t *testing.T) {
	for _, testCase := range load(t).Origin {
		got, err := transport.Origin(testCase.Input)
		switch {
		case !testCase.OK && err == nil:
			t.Errorf("Origin(%q) = %q, want an error", testCase.Input, got)
		case testCase.OK && err != nil:
			t.Errorf("Origin(%q) failed: %v", testCase.Input, err)
		case testCase.OK && got != testCase.Origin:
			t.Errorf("Origin(%q) = %q, want %q", testCase.Input, got, testCase.Origin)
		}
	}
}

func TestRequestOriginMatchesPython(t *testing.T) {
	for _, group := range load(t).RequestOrigin {
		policy := policyFor(t, group.Origin, group.Proxies, false)
		for index, testCase := range group.Cases {
			got, err := policy.RequestOrigin(headers(testCase.Headers), testCase.Peer)
			want := group.Results[index]
			if want.OK != (err == nil) {
				t.Errorf("RequestOrigin(origin=%q proxies=%q peer=%s headers=%v) err=%v, want ok=%v",
					group.Origin, group.Proxies, testCase.Peer, testCase.Headers, err, want.OK)
				continue
			}
			if want.OK && got != want.Origin {
				t.Errorf("RequestOrigin(origin=%q peer=%s headers=%v) = %q, want %q",
					group.Origin, testCase.Peer, testCase.Headers, got, want.Origin)
			}
		}
	}
}

func TestSameOriginMatchesPython(t *testing.T) {
	for _, testCase := range load(t).SameOrigin {
		origin := testCase.Origin
		if allowed := transport.SameOrigin(headers(testCase.Headers), origin); allowed != testCase.Allowed {
			t.Errorf("SameOrigin(%v, %q) = %v, want %v",
				testCase.Headers, origin, allowed, testCase.Allowed)
		}
	}
}

func TestClientIPMatchesPython(t *testing.T) {
	fixture := load(t)
	for _, testCase := range fixture.ClientIP {
		policy := policyFor(t, testCase.Origin, testCase.Proxies, testCase.Trust)
		got, err := policy.ClientIP(headers(testCase.Headers), testCase.Peer)
		assertClientIP(t, "ClientIP", testCase, got, err)
	}
	for _, testCase := range fixture.Activity {
		policy := policyFor(t, testCase.Origin, testCase.Proxies, testCase.Trust)
		got, err := policy.ActivityIP(headers(testCase.Headers), testCase.Peer)
		assertClientIP(t, "ActivityIP", testCase, got, err)
	}
}

func assertClientIP(t *testing.T, name string, testCase clientCase, got string, err error) {
	t.Helper()
	if testCase.OK != (err == nil) {
		t.Errorf("%s(peer=%s headers=%v) err=%v, want ok=%v",
			name, testCase.Peer, testCase.Headers, err, testCase.OK)
		return
	}
	if testCase.OK && got != testCase.Value {
		t.Errorf("%s(peer=%s headers=%v) = %q, want %q",
			name, testCase.Peer, testCase.Headers, got, testCase.Value)
	}
}

func TestPolicyFromEnvMatchesPython(t *testing.T) {
	for _, testCase := range load(t).Policy {
		withEnv(t, testCase.Env)
		policy, err := transport.FromEnv()
		if testCase.OK != (err == nil) {
			t.Errorf("FromEnv(%v) err=%v, want ok=%v", testCase.Env, err, testCase.OK)
			continue
		}
		if !testCase.OK {
			continue
		}
		if policy.Origin != testCase.Origin || policy.TrustClientIP != testCase.Trust {
			t.Errorf("FromEnv(%v) = {origin:%q trust:%v}, want {origin:%q trust:%v}",
				testCase.Env, policy.Origin, policy.TrustClientIP, testCase.Origin, testCase.Trust)
		}
		rendered := make([]string, 0, len(policy.Proxies))
		for index := range policy.Proxies {
			rendered = append(rendered, policy.Proxies[index].String())
		}
		if len(rendered) != len(testCase.Proxies) {
			t.Errorf("FromEnv(%v) proxies = %v, want %v", testCase.Env, rendered, testCase.Proxies)
			continue
		}
		for index := range rendered {
			if rendered[index] != testCase.Proxies[index] {
				t.Errorf("FromEnv(%v) proxies = %v, want %v", testCase.Env, rendered, testCase.Proxies)
				break
			}
		}
	}
}

func TestValidateConfigMatchesPython(t *testing.T) {
	for _, testCase := range load(t).Validate {
		withEnv(t, testCase.Env)
		_, err := transport.ValidateConfig(testCase.Host, testCase.Auth, false)
		if testCase.OK != (err == nil) {
			t.Errorf("ValidateConfig(host=%q auth=%v env=%v) err=%v, want ok=%v",
				testCase.Host, testCase.Auth, testCase.Env, err, testCase.OK)
		}
	}
}

// withEnv applies a case's environment and restores it afterwards. Every key the
// policy reads is cleared first so one case cannot leak into the next.
func withEnv(t *testing.T, values map[string]string) {
	t.Helper()
	keys := []string{
		"VIDORA_PUBLIC_ORIGIN", "VIDORA_TRUSTED_PROXIES", "VIDORA_TRUST_CLOUDFLARE_IPS",
		"VIDORA_TRUST_PROXY_CLIENT_IP", "VIDORA_GOOGLE_REDIRECT_URI",
	}
	for _, key := range keys {
		key := key
		prior, had := os.LookupEnv(key)
		t.Cleanup(func() {
			if had {
				os.Setenv(key, prior)
			} else {
				os.Unsetenv(key)
			}
		})
		if value, ok := values[key]; ok {
			os.Setenv(key, value)
		} else {
			os.Unsetenv(key)
		}
	}
}
