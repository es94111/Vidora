package access

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// The fixture was captured from vidora/access.py during the port: that module
// answered every question first and this package has to answer it the same way.
// The file lives beside the auth goldens because both packages read the same
// snapshot.

type accessFixture struct {
	StaffEmails  []string            `json:"staff_emails"`
	Roles        map[string]string   `json:"roles"`
	Capabilities map[string][]string `json:"capabilities"`
	Matrix       map[string]map[string]bool
	Samples      []string `json:"samples"`
	Endpoints    []struct {
		Method     string `json:"method"`
		Suffix     string `json:"suffix"`
		Capability string `json:"capability"`
	} `json:"endpoints"`
	MaskedEmails map[string]string `json:"masked_emails"`
}

func loadAccessFixture(t *testing.T) accessFixture {
	t.Helper()
	path := filepath.Join("..", "auth", "testdata", "auth.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var document struct {
		Capabilities json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	var fixture accessFixture
	if err := json.Unmarshal(document.Capabilities, &fixture); err != nil {
		t.Fatalf("decode capabilities: %v", err)
	}
	return fixture
}

func setStaffEnv(t *testing.T) {
	t.Helper()
	values := map[string]string{
		"VIDORA_ADMIN_EMAILS":    " Admin@Example.com , second-admin@example.com",
		"VIDORA_OPERATOR_EMAILS": "operator@example.com",
		"VIDORA_VIEWER_EMAILS":   "viewer@example.com",
	}
	for name, value := range values {
		t.Setenv(name, value)
	}
}

// TestStaffEmailsMatchPython pins the union of the three role allowlists,
// including that addresses are lower-cased and blanks dropped.
func TestStaffEmailsMatchPython(t *testing.T) {
	setStaffEnv(t)
	got := StaffEmails()
	want := map[string]bool{
		"admin@example.com":        true,
		"second-admin@example.com": true,
		"operator@example.com":     true,
		"viewer@example.com":       true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("StaffEmails() = %v, want %v", got, want)
	}
}

// TestRolesMatchPython checks role resolution: admin wins over operator, an
// address in no list is a member, and matching ignores case and padding.
func TestRolesMatchPython(t *testing.T) {
	setStaffEnv(t)
	cases := map[string]string{
		"admin@example.com":        "admin",
		"ADMIN@example.com":        "admin",
		"  admin@example.com  ":    "admin",
		"operator@example.com":     "operator",
		"viewer@example.com":       "viewer",
		"member@example.com":       "",
		"":                         "",
		"nobody@example.com":       "",
		"second-admin@example.com": "admin",
	}
	for email, want := range cases {
		if got := Role(email); got != want {
			t.Errorf("Role(%q) = %q, want %q", email, got, want)
		}
	}
}

// TestCapabilitiesMatchPython compares the sorted grant list for every role in
// the fixture plus the unsorted member case.
func TestCapabilitiesMatchPython(t *testing.T) {
	setStaffEnv(t)
	fixture := loadAccessFixture(t)
	addresses := map[string]string{
		"admin":    "admin@example.com",
		"operator": "operator@example.com",
		"viewer":   "viewer@example.com",
		"member":   "member@example.com",
		"unknown":  "nobody@example.com",
	}
	for role, want := range fixture.Capabilities {
		email, ok := addresses[role]
		if !ok {
			t.Fatalf("fixture role %q has no address in the test", role)
		}
		got := Capabilities(email)
		if got == nil {
			t.Fatalf("Capabilities(%q) is nil; Python returns an empty list", email)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Capabilities(%q) = %v, want %v", email, got, want)
		}
		if !sort.StringsAreSorted(got) {
			t.Errorf("Capabilities(%q) is not sorted: %v", email, got)
		}
	}
}

// TestCapabilityMatrixMatchPython walks the full role x capability grid,
// including one capability no role holds.
func TestCapabilityMatrixMatchPython(t *testing.T) {
	setStaffEnv(t)
	fixture := loadAccessFixture(t)
	addresses := map[string]string{
		"admin":    "admin@example.com",
		"operator": "operator@example.com",
		"viewer":   "viewer@example.com",
		"member":   "member@example.com",
		"unknown":  "nobody@example.com",
	}
	samples := fixture.Samples
	if len(samples) == 0 {
		t.Fatal("fixture has no capability samples")
	}
	for role, row := range fixture.Matrix {
		email, ok := addresses[role]
		if !ok {
			t.Fatalf("fixture role %q has no address in the test", role)
		}
		if len(row) != len(samples) {
			t.Fatalf("matrix row %q covers %d capabilities, %d sampled", role, len(row), len(samples))
		}
		for capability, want := range row {
			if got := Can(email, capability); got != want {
				t.Errorf("Can(%q, %q) = %v, want %v", email, capability, got, want)
			}
		}
	}
}

// TestEndpointCapabilitiesMatchPython covers all 61 method/suffix pairs, which
// are the default-deny guard rails behind every admin route.
func TestEndpointCapabilitiesMatchPython(t *testing.T) {
	fixture := loadAccessFixture(t)
	if len(fixture.Endpoints) == 0 {
		t.Fatal("fixture has no endpoint cases")
	}
	for _, item := range fixture.Endpoints {
		if got := EndpointCapability(item.Method, item.Suffix); got != item.Capability {
			t.Errorf("EndpointCapability(%q, %q) = %q, want %q",
				item.Method, item.Suffix, got, item.Capability)
		}
	}
}

// TestMaskedEmailsMatchPython pins the audit-log rendering of an address.
func TestMaskedEmailsMatchPython(t *testing.T) {
	fixture := loadAccessFixture(t)
	if len(fixture.MaskedEmails) == 0 {
		t.Fatal("fixture has no masked email cases")
	}
	for email, want := range fixture.MaskedEmails {
		if got := MaskedEmail(email); got != want {
			t.Errorf("MaskedEmail(%q) = %q, want %q", email, got, want)
		}
	}
}
