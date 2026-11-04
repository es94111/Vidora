package store

import (
	"net/http"
	"testing"
)

const testJA4 = "t13d1516h2_8daaf6152771_b186095e22b6"

func TestDeviceEvidenceRecordsForwardedJA4(t *testing.T) {
	if got := desktopChrome.Evidence()["ja4"]; got != "" {
		t.Fatalf("a device without a forwarded JA4 must record an empty value, got %q", got)
	}

	withJA4 := desktopChrome.WithJA4("  " + testJA4 + "\n")
	evidence := withJA4.Evidence()
	if evidence["ja4"] != testJA4 {
		t.Fatalf("ja4 = %q, want the trimmed fingerprint %q", evidence["ja4"], testJA4)
	}
	if desktopChrome.JA4 != "" {
		t.Fatalf("WithJA4 must not mutate its receiver, got %q", desktopChrome.JA4)
	}
	if evidence["hint_count"] != 6 {
		t.Fatalf("a JA4 is not a Client Hint and must not change hint_count, got %v", evidence["hint_count"])
	}
	if evidence["tls"] != "0304/1301" {
		t.Fatalf("the negotiated TLS summary must survive WithJA4, got %v", evidence["tls"])
	}
}

func TestDeviceJA4NeverChangesTheDeviceIdentity(t *testing.T) {
	pepper := DevicePepper("session-secret-a")
	base := desktopChrome.Fingerprint(pepper)
	if base == "" {
		t.Fatal("the reference device must have a fingerprint")
	}

	// A browser upgrade changes its ClientHello, so JA4 must stay out of the
	// hash or every upgrade would look like a new device.
	for _, ja4 := range []string{
		testJA4,
		"t13d1517h2_8daaf6152771_02713d6af862",
		"q13d0310h3_55b375c5d22e_cd85d2d88918",
		"",
	} {
		signals := desktopChrome.WithJA4(ja4)
		if got := signals.Fingerprint(pepper); got != base {
			t.Errorf("JA4 %q changed the device fingerprint: %s != %s", ja4, got, base)
		}
		if mismatches := signals.Mismatches(); len(mismatches) != 0 {
			t.Errorf("JA4 %q produced mismatches %v", ja4, mismatches)
		}
	}

	if got := (DeviceSignals{}).WithJA4(testJA4).Fingerprint(pepper); got != "" {
		t.Fatalf("a JA4 alone must not create a device identity, got %q", got)
	}
}

func TestDeviceSignalsFromHeaderLeavesJA4ToTheTransportLayer(t *testing.T) {
	header := http.Header{}
	header.Set("Cf-Ja4", testJA4)
	header.Set("User-Agent", desktopChrome.UserAgent)

	signals := DeviceSignalsFromHeader(header)
	if signals.JA4 != "" {
		t.Fatalf("a client-supplied Cf-Ja4 header must not be believed here, got %q", signals.JA4)
	}
	if signals.Evidence()["ja4"] != "" {
		t.Fatalf("evidence must not carry an unverified JA4, got %v", signals.Evidence()["ja4"])
	}
}
