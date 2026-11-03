package store

import (
	"net/http"
	"strings"
	"testing"
)

// desktopChrome is a real desktop Chrome request's worth of evidence.
var desktopChrome = DeviceSignals{
	UserAgent:       "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/120.0 Safari/537.36",
	UA:              `"Chromium";v="120", "Google Chrome";v="120"`,
	Mobile:          "?0",
	Platform:        `"macOS"`,
	PlatformVersion: `"14.2.1"`,
	Arch:            "arm",
	Bitness:         "64",
	TLSFingerprint:  "0304/1301",
}

func TestDeviceFingerprintIsKeyedAndStable(t *testing.T) {
	pepper := DevicePepper("session-secret-a")
	base := desktopChrome.Fingerprint(pepper)
	if base == "" || len(base) != 64 {
		t.Fatalf("fingerprint = %q, want 64 hex characters", base)
	}
	if again := desktopChrome.Fingerprint(pepper); again != base {
		t.Fatalf("fingerprint not stable: %q vs %q", base, again)
	}
	if other := desktopChrome.Fingerprint(DevicePepper("session-secret-b")); other == base {
		t.Fatal("a different pepper must yield a different fingerprint")
	}
	// Routine updates stay the same device: browser version, brand-list
	// version, OS patch level and UA build numbers are version-stripped before
	// hashing.
	updated := desktopChrome
	updated.UserAgent = strings.Replace(desktopChrome.UserAgent, "120.0", "126.0.6478.127", 1)
	updated.UA = `"Chromium";v="126", "Google Chrome";v="126"`
	updated.PlatformVersion = `"14.5"`
	if got := updated.Fingerprint(pepper); got != base {
		t.Fatalf("version-only change altered fingerprint: %q vs %q", got, base)
	}
	// Hardware changes are a different device.
	for name, mutate := range map[string]func(*DeviceSignals){
		"model":  func(s *DeviceSignals) { s.Model = "Mac15,7" },
		"arch":   func(s *DeviceSignals) { s.Arch = "x86" },
		"memory": func(s *DeviceSignals) { s.DeviceMemory = "4" },
		"mobile": func(s *DeviceSignals) { s.Mobile = "?1" },
		"tls":    func(s *DeviceSignals) { s.TLSFingerprint = "0303/002f" },
	} {
		changed := desktopChrome
		mutate(&changed)
		if got := changed.Fingerprint(pepper); got == base {
			t.Errorf("%s change must alter the fingerprint", name)
		}
	}
	empty := DeviceSignals{}.Fingerprint(pepper)
	if empty != "" {
		t.Fatalf("no signals at all must hash to empty, got %q", empty)
	}
}

func TestDeviceSignalsFromHeaderReadsHints(t *testing.T) {
	header := http.Header{}
	header.Set("User-Agent", desktopChrome.UserAgent)
	header.Set("Sec-CH-UA-Mobile", "?0")
	header.Set("Sec-CH-UA-Model", "Mac15,7")
	header.Set("Sec-CH-UA-Platform", `"macOS"`)
	signals := DeviceSignalsFromHeader(header)
	if signals.UserAgent != desktopChrome.UserAgent || signals.Mobile != "?0" ||
		signals.Model != "Mac15,7" || signals.Platform != `"macOS"` {
		t.Fatalf("signals = %+v", signals)
	}
}

func TestDeviceClassificationUsesHardwareHints(t *testing.T) {
	cases := []struct {
		name    string
		signals DeviceSignals
		device  string
	}{
		{"desktop", desktopChrome, "電腦"},
		{"iphone", DeviceSignals{UserAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0) Safari/605.1"}, "手機"},
		{"android phone", DeviceSignals{UserAgent: "Mozilla/5.0 (Linux; Android 14) Chrome/120 Mobile", Mobile: "?1"}, "手機"},
		{"android tablet by model", DeviceSignals{
			UserAgent: "Mozilla/5.0 (Linux; Android 13) Chrome/120",
			Mobile:    "?0", Model: "SM-X710", Platform: `"android"`}, "平板"},
		{"ipad by model", DeviceSignals{
			UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Safari/605.1",
			Model:     "iPad", Platform: `"iPadOS"`}, "平板"},
		{"hint outranks ua", DeviceSignals{
			UserAgent: desktopChrome.UserAgent, Mobile: "?1"}, "手機"},
	}
	for _, testCase := range cases {
		if got := testCase.signals.Classify().Device; got != testCase.device {
			t.Errorf("%s: device = %q, want %q", testCase.name, got, testCase.device)
		}
	}
	if got := desktopChrome.Classify().OS; got != "macOS" {
		t.Errorf("platform hint should label the OS, got %q", got)
	}
}

func TestDeviceMismatchesCatchHeaderSpoofing(t *testing.T) {
	spoofed := desktopChrome
	spoofed.Mobile = "?1" // claims a phone while the UA is desktop macOS
	if reasons := spoofed.Mismatches(); len(reasons) != 1 || reasons[0] != "mobile_hint_vs_ua" {
		t.Fatalf("spoofed reasons = %v", reasons)
	}
	spoofedIPhone := DeviceSignals{UserAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0) Safari/605.1", Mobile: "?0"}
	if reasons := spoofedIPhone.Mismatches(); len(reasons) != 1 || reasons[0] != "desktop_hint_vs_ua" {
		t.Fatalf("iphone reasons = %v", reasons)
	}
	spoofedModel := desktopChrome
	spoofedModel.Model = "iPad"
	if reasons := spoofedModel.Mismatches(); len(reasons) != 1 || reasons[0] != "model_vs_platform" {
		t.Fatalf("model reasons = %v", reasons)
	}
	if reasons := desktopChrome.Mismatches(); len(reasons) != 0 {
		t.Fatalf("clean signals flagged: %v", reasons)
	}
}

func TestDeviceEvidenceRecordsAuditTrail(t *testing.T) {
	evidence := desktopChrome.Evidence()
	if evidence["model"] != "" || evidence["platform"] != "macOS" ||
		evidence["arch"] != "arm" || evidence["mobile"] != "?0" {
		t.Fatalf("evidence = %v", evidence)
	}
	if evidence["hint_count"] != 6 || evidence["tls"] != "0304/1301" {
		t.Fatalf("evidence counts = %v", evidence)
	}
	if mismatch, _ := evidence["mismatch"].([]string); len(mismatch) != 0 {
		t.Fatalf("mismatch = %v", mismatch)
	}
}

// TestDeviceEvidenceStripsStructuredHeaderQuotes pins the display contract for
// raw Client Hints: real browsers send `"arm"`/`"64"`, and an unreported model
// is the literal `""`, which screens must read as empty (瀏覽器未回報) rather
// than as a two-character value.
func TestDeviceEvidenceStripsStructuredHeaderQuotes(t *testing.T) {
	quoted := desktopChrome
	quoted.Model = `""`
	quoted.Arch = `"arm"`
	quoted.Bitness = `"64"`
	quoted.PlatformVersion = `"27.2.0"`
	evidence := quoted.Evidence()
	if evidence["model"] != "" || evidence["arch"] != "arm" || evidence["bitness"] != "64" ||
		evidence["platform"] != "macOS" || evidence["platform_version"] != "27.2.0" {
		t.Fatalf("evidence = %v", evidence)
	}
}
