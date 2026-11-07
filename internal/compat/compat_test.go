package compat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/version"
)

// TestCurrentDescribesTheBuiltSchema pins the manifest to the real migration
// ceiling: a deploy controller compares this window before touching data, so
// drift here would gate the wrong versions.
func TestCurrentDescribesTheBuiltSchema(t *testing.T) {
	manifest := Current("9.9.9")
	latest := store.LatestVersion()
	if manifest.AppVersion != "9.9.9" {
		t.Fatalf("app version = %q", manifest.AppVersion)
	}
	if manifest.Schema.Min != latest || manifest.Schema.Max != latest {
		t.Fatalf("schema window = %+v, want [%d %d]", manifest.Schema, latest, latest)
	}
	if manifest.APIContract != APIContractVersion || manifest.Checkpoint != CheckpointVersion {
		t.Fatalf("contract versions = %d/%d", manifest.APIContract, manifest.Checkpoint)
	}
	if got := Current("").AppVersion; got != version.Version {
		t.Fatalf("fallback version = %q, want %q", got, version.Version)
	}
}

// TestMarshalIsCompactAndParsable pins the wire shape: scripts extract fields
// from the compact JSON by exact keys.
func TestMarshalIsCompactAndParsable(t *testing.T) {
	encoded, err := Current("9.9.9").Marshal()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(encoded), " ") {
		t.Fatalf("manifest must be compact: %s", encoded)
	}
	var decoded Manifest
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if decoded.AppVersion != "9.9.9" {
		t.Fatalf("roundtrip = %+v", decoded)
	}
}

// TestDeployInfoIsOptionalRuntimeState pins the two manifest shapes: the
// build-time file never carries deployment facts, the live endpoint does.
func TestDeployInfoIsOptionalRuntimeState(t *testing.T) {
	encoded, err := Current("9.9.9").Marshal()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(encoded), "deploy") {
		t.Fatalf("build manifest must not carry deployment state: %s", encoded)
	}
	encoded, err = Current("9.9.9").WithDeploy("bluegreen", "candidate").Marshal()
	if err != nil {
		t.Fatalf("marshal with deploy: %v", err)
	}
	if !strings.Contains(string(encoded), `"deploy":{"mode":"bluegreen","role":"candidate"}`) {
		t.Fatalf("deploy block = %s", encoded)
	}
}
