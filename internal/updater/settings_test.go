package updater

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/updateauth"
)

func TestHealthProbeReadsProvisionedToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	t.Setenv(updateauth.TokenEnv, "")
	t.Setenv(updateauth.FileEnv, path)
	if _, err := FromEnvironment(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("probe before provisioning = %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("probe created a credential: %v", err)
	}
	prepared, err := PrepareFromEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	probe, err := FromEnvironment()
	if err != nil || probe.Token != prepared.Token {
		t.Fatalf("probe credential mismatch: %v", err)
	}

	explicit := strings.Repeat("a", 32)
	t.Setenv(updateauth.TokenEnv, explicit)
	t.Setenv(updateauth.FileEnv, filepath.Join(t.TempDir(), "not-created"))
	legacy, err := PrepareFromEnvironment()
	if err != nil || legacy.Token != explicit {
		t.Fatalf("explicit token precedence: %v", err)
	}
}
