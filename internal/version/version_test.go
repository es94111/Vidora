package version

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The root VERSION file drives release tags and image tags; drift between it
// and the compiled fallback would ship a binary that reports the wrong version.
func TestMatchesVersionFile(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "VERSION"))
	if err != nil {
		t.Fatalf("read VERSION: %v", err)
	}
	if got := string(trim(raw)); got != Version {
		t.Fatalf("VERSION file says %q, internal/version.Version is %q", got, Version)
	}
}

func TestComposeUsesReleaseVersion(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	image, _, _ := strings.Cut(string(raw), "\n")
	if !strings.Contains(image, "${VIDORA_DOCKER_IMAGE:-es94111/vidora:v"+Version+"}") {
		t.Fatalf("expected default Compose image v%s, got %s", Version, image)
	}
}

func trim(raw []byte) []byte {
	for len(raw) > 0 && (raw[len(raw)-1] == '\n' || raw[len(raw)-1] == '\r' || raw[len(raw)-1] == ' ') {
		raw = raw[:len(raw)-1]
	}
	return raw
}
