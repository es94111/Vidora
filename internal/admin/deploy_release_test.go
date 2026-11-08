package admin

import (
	"strings"
	"testing"
)

// TestImageVersionParsesReleaseForms pins the version extraction across the
// reference forms the panel accepts: tags, bare versions and digest pins.
func TestImageVersionParsesReleaseForms(t *testing.T) {
	cases := map[string]string{
		"es94111/vidora:v1.2.3":               "1.2.3",
		"es94111/vidora:1.2.3":                "1.2.3",
		"v1.2.3":                              "1.2.3",
		"1.2.3":                               "1.2.3",
		"registry.example:5000/vidora:v1.2.3": "1.2.3",
		"es94111/vidora:latest":               "",
		"es94111/vidora@sha256:" + strings.Repeat("b", 64): "",
		"sha256:" + strings.Repeat("c", 64):                "",
	}
	for reference, want := range cases {
		if got := imageVersion(reference); got != want {
			t.Fatalf("imageVersion(%q) = %q, want %q", reference, got, want)
		}
	}
}

// TestTargetAvailablePrefersVersions: versioned references compare by release
// version regardless of tag/digest form; unversioned ones fall back to
// reference identity against the deployed image.
func TestTargetAvailablePrefersVersions(t *testing.T) {
	running := "1.45.0"
	if !targetAvailable(updateTarget{Image: "es94111/vidora:v1.46.0", Version: "1.46.0"}, running, "es94111/vidora:v1.45.0") {
		t.Fatal("a newer release must read as available")
	}
	if targetAvailable(updateTarget{Image: "es94111/vidora:v1.45.0", Version: "1.45.0"}, running, "img-id") {
		t.Fatal("the running release must read as current even across reference forms")
	}
	if !targetAvailable(updateTarget{Image: "es94111/vidora:latest"}, "dev", "img-id") {
		t.Fatal("an unversioned target differs from the deployed image")
	}
	if targetAvailable(updateTarget{Image: "es94111/vidora:latest"}, "dev", "es94111/vidora:latest") {
		t.Fatal("the deployed unversioned target must read as current")
	}
}
